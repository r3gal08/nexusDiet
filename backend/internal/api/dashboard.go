package api

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"time"

	"nexusdiet-proxy/internal/classifier"
	"nexusdiet-proxy/internal/storage"
)

type DashboardHandler struct {
	store  *storage.Store
	worker *classifier.OllamaWorker
}

type VisitsResponse struct {
	Total         int                    `json:"total"`
	Visits        []storage.Visit        `json:"visits"`
	StoryClusters []storage.StoryCluster `json:"story_clusters"`
}

type InsightsResponse struct {
	Source   string                   `json:"source"` // "llm" | "cached_llm"
	Insights []classifier.InsightCard `json:"insights"`
}

type HealthResponse struct {
	Status            string `json:"status"`
	OllamaEnabled     bool   `json:"ollama_enabled"`
	OllamaModel       string `json:"ollama_model,omitempty"`
	OllamaVisionModel string `json:"ollama_vision_model,omitempty"`
	OllamaEmbedModel  string `json:"ollama_embed_model,omitempty"`
}

func NewDashboardHandler(store *storage.Store, worker *classifier.OllamaWorker) *DashboardHandler {
	return &DashboardHandler{store: store, worker: worker}
}

func parseDaysParam(r *http.Request) int {
	if raw := r.URL.Query().Get("days"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			return parsed
		}
	}
	return 0
}

// GetRecentVisits returns enriched visits + pgvector story clusters.
func (h *DashboardHandler) GetRecentVisits(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	days := parseDaysParam(r)
	limit := 500
	if rawLimit := r.URL.Query().Get("limit"); rawLimit != "" {
		if parsed, err := strconv.Atoi(rawLimit); err == nil && parsed > 0 && parsed <= 2000 {
			limit = parsed
		}
	}

	total, err := h.store.GetTotalVisits(r.Context())
	if err != nil {
		log.Printf("[Dashboard API] Error counting visits: %v", err)
		http.Error(w, "Failed to load stats", http.StatusInternalServerError)
		return
	}

	visits, err := h.store.GetVisits(r.Context(), days, limit)
	if err != nil {
		log.Printf("[Dashboard API] Error fetching visits: %v", err)
		http.Error(w, "Failed to load visit history", http.StatusInternalServerError)
		return
	}

	clusters, err := h.store.GetStoryClusters(r.Context(), days, 10)
	if err != nil {
		log.Printf("[Dashboard API] Story cluster query warning: %v", err)
		clusters = []storage.StoryCluster{}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(VisitsResponse{
		Total:         total,
		Visits:        visits,
		StoryClusters: clusters,
	})
}

// GetAIInsights synthesizes GPU-powered LLM behavioral insights over the selected window (cached in Postgres).
func (h *DashboardHandler) GetAIInsights(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if h.worker == nil || !h.worker.Enabled() {
		http.Error(w, "Ollama disabled", http.StatusServiceUnavailable)
		return
	}

	days := parseDaysParam(r)
	forceRefresh := r.URL.Query().Get("refresh") == "true"

	sig, err := h.store.GetWindowSignature(r.Context(), days)
	if err == nil && !forceRefresh {
		if cached, ok := h.store.GetCachedInsights(r.Context(), days, sig); ok {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(InsightsResponse{Source: "cached_llm", Insights: cached})
			return
		}
	}

	visits, err := h.store.GetVisits(r.Context(), days, 300)
	if err != nil || len(visits) == 0 {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(InsightsResponse{Source: "llm", Insights: []classifier.InsightCard{}})
		return
	}
	clusters, _ := h.store.GetStoryClusters(r.Context(), days, 8)

	summaryBytes := buildDietTelemetrySummary(days, visits, clusters)
	genCtx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()

	cards, err := h.worker.GenerateInsights(genCtx, string(summaryBytes))
	if err != nil {
		log.Printf("[AI Insights] Generation failed: %v", err)
		http.Error(w, "Insight generation failed", http.StatusBadGateway)
		return
	}

	if sig != "" && len(cards) > 0 {
		_ = h.store.SaveCachedInsights(context.Background(), days, sig, cards)
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(InsightsResponse{Source: "llm", Insights: cards})
}

func buildDietTelemetrySummary(days int, visits []storage.Visit, clusters []storage.StoryCluster) []byte {
	var totalSec, deepSec, skimSec, eveningSec, eveningNegSec, rageClickSec, toxicDiscCount int
	var weightedNutrition float64
	byCat := map[string]int{}
	byPlat := map[string]int{}
	byTone := map[string]int{}
	byQuality := map[string]int{}
	byLean := map[string]int{}

	for _, v := range visits {
		sec := max(1, v.Seconds)
		totalSec += sec
		if v.Depth == "skim" {
			skimSec += sec
		} else {
			deepSec += sec
		}
		weightedNutrition += float64(v.NutritionScore * sec)
		byCat[v.Category] += sec
		byPlat[v.Platform] += sec
		byTone[v.Tone] += sec
		byQuality[v.ContentQuality] += sec
		if v.Lean != "n/a" {
			byLean[v.Lean] += sec
		}
		if v.ContentQuality == "rage_bait" || v.ContentQuality == "clickbait" {
			rageClickSec += sec
		}
		if v.DiscussionTone == "toxic" {
			toxicDiscCount++
		}
		if t, err := time.Parse(time.RFC3339, v.Timestamp); err == nil {
			h := t.Local().Hour()
			if h >= 20 || h < 4 {
				eveningSec += sec
				if v.Tone == "negative" {
					eveningNegSec += sec
				}
			}
		}
	}

	avgNut := 0.0
	if totalSec > 0 {
		avgNut = weightedNutrition / float64(totalSec)
	}

	payload := map[string]any{
		"window_days":            days,
		"total_entries":          len(visits),
		"total_minutes":          totalSec / 60,
		"deep_read_minutes":      deepSec / 60,
		"skim_minutes":           skimSec / 60,
		"avg_nutrition_score_10": float64(int(avgNut*10)) / 10.0,
		"late_night_minutes":     eveningSec / 60,
		"late_night_neg_minutes": eveningNegSec / 60,
		"rage_or_clickbait_min":  rageClickSec / 60,
		"toxic_comment_threads":  toxicDiscCount,
		"seconds_by_category":    byCat,
		"seconds_by_platform":    byPlat,
		"seconds_by_tone":        byTone,
		"seconds_by_quality":     byQuality,
		"seconds_by_lean":        byLean,
		"top_story_clusters":     clusters,
	}
	b, _ := json.Marshal(payload)
	return b
}

func (h *DashboardHandler) GetHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(HealthResponse{
		Status:            "ok",
		OllamaEnabled:     h.worker != nil && h.worker.Enabled(),
		OllamaModel:       h.worker.Model(),
		OllamaVisionModel: h.worker.VisionModel(),
		OllamaEmbedModel:  h.worker.EmbedModel(),
	})
}
