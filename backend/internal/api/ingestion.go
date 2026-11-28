package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"nexusdiet-proxy/internal/classifier"
	"nexusdiet-proxy/internal/parser"
	"nexusdiet-proxy/internal/storage"
)

const maxIngestBodyBytes = 2 << 20 // 2 MiB

// WebhookPayload defines the expected JSON structure from the browser extension.
type WebhookPayload struct {
	VisitKey      string `json:"visitKey"`
	URL           string `json:"url"`
	Title         string `json:"title"`
	Text          string `json:"text"`
	Snippet       string `json:"snippet"`
	SiteName      string `json:"siteName"`
	Byline        string `json:"byline"`
	PublishedTime string `json:"publishedTime"`
	WordCount     int    `json:"wordCount"`

	// Enriched diet & engagement metadata
	Platform     string `json:"platform"`
	Medium       string `json:"medium"`
	Source       string `json:"source"`
	DwellSeconds int    `json:"dwellSeconds"`
	ScrollDepth  int    `json:"scrollDepth"`
}

// IngestionResponse returns the stored visit ID and analysis state.
type IngestionResponse struct {
	ID             int64  `json:"id"`
	Status         string `json:"status"`
	AnalysisStatus string `json:"analysis_status"`
}

// IngestionHandler holds dependencies for web ingestion logic.
type IngestionHandler struct {
	store  *storage.Store
	worker *classifier.OllamaWorker
}

// NewIngestionHandler creates a new ingestion handler with DB store and optional Ollama worker.
func NewIngestionHandler(store *storage.Store, worker *classifier.OllamaWorker) *IngestionHandler {
	return &IngestionHandler{store: store, worker: worker}
}

// Post handles POST /ingest requests from the browser extension.
func (h *IngestionHandler) Post(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxIngestBodyBytes)
	var payload WebhookPayload
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "Request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "Bad request body", http.StatusBadRequest)
		return
	}

	payload.URL = strings.TrimSpace(payload.URL)
	if payload.URL == "" {
		http.Error(w, "Missing URL", http.StatusBadRequest)
		return
	}

	contentClean := strings.TrimSpace(payload.Text)
	if contentClean == "" && payload.VisitKey == "" {
		http.Error(w, "Missing text content", http.StatusBadRequest)
		return
	}

	wordCount := payload.WordCount
	if wordCount == 0 && contentClean != "" {
		wordCount = len(strings.Fields(contentClean))
	}

	dwellSeconds := payload.DwellSeconds
	if dwellSeconds < 0 {
		dwellSeconds = 0
	}
	scrollDepth := payload.ScrollDepth
	if scrollDepth < 0 {
		scrollDepth = 0
	} else if scrollDepth > 100 {
		scrollDepth = 100
	}

	sourceMeta := classifier.InferSourceMetadata(
		payload.URL,
		payload.Platform,
		payload.Medium,
		payload.Source,
		payload.SiteName,
	)

	// Fast zero-latency heuristic classification (upgraded asynchronously by Ollama when enabled)
	fallbackCategory := classifier.Categorize(payload.Title, "", payload.Snippet, contentClean)
	fallbackTone := classifier.EstimateTone(payload.Title, payload.Snippet)
	fallbackSubject := classifier.FallbackSubject(payload.Title)
	fallbackLean := "n/a"
	if fallbackCategory == "news" || fallbackCategory == "climate" || fallbackCategory == "finance" {
		fallbackLean = sourceMeta.Lean
	}

	analysisStatus := "fallback"
	if h.worker != nil && h.worker.Enabled() {
		analysisStatus = "pending"
	}

	result := &parser.ArticleResult{
		VisitKey:       strings.TrimSpace(payload.VisitKey),
		Title:          strings.TrimSpace(payload.Title),
		Byline:         strings.TrimSpace(payload.Byline),
		ContentSnippet: strings.TrimSpace(payload.Snippet),
		ContentClean:   contentClean,
		WordCount:      wordCount,
		SiteName:       strings.TrimSpace(payload.SiteName),
		PublishedTime:  strings.TrimSpace(payload.PublishedTime),
		Timestamp:      time.Now().UTC().Format(time.RFC3339),
		Platform:       sourceMeta.Platform,
		Medium:         sourceMeta.Medium,
		Source:         sourceMeta.Source,
		PrimarySubject: fallbackSubject,
		Tone:           fallbackTone,
		Lean:           fallbackLean,
		DwellSeconds:   dwellSeconds,
		ScrollDepth:    scrollDepth,
	}

	if result.WordCount == 0 && result.Title == "" && result.VisitKey == "" {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("Skipped empty item\n"))
		return
	}

	visitID, isNew, err := h.store.UpsertVisit(context.Background(), payload.URL, result, fallbackCategory, analysisStatus)
	if err != nil {
		log.Printf("[Ingestion] DB upsert failed: %v", err)
		http.Error(w, "Failed to store visit", http.StatusInternalServerError)
		return
	}

	if isNew {
		log.Printf("[Ingestion] New visit #%d (%s | %s | %ds | %s): %s",
			visitID, result.Platform, result.Source, result.DwellSeconds, fallbackCategory, result.Title)

		if h.worker != nil && h.worker.Enabled() {
			h.worker.Enqueue(classifier.AnalysisJob{
				VisitID:   visitID,
				URL:       payload.URL,
				Title:     result.Title,
				Source:    result.Source,
				Platform:  result.Platform,
				Snippet:   result.ContentSnippet,
				Content:   result.ContentClean,
				KnownLean: sourceMeta.Lean,
			})
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(IngestionResponse{
			ID:             visitID,
			Status:         "accepted",
			AnalysisStatus: analysisStatus,
		})
		return
	}

	log.Printf("[Ingestion] Updated engagement for visit #%d: dwell=%ds scroll=%d%%",
		visitID, result.DwellSeconds, result.ScrollDepth)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(IngestionResponse{
		ID:             visitID,
		Status:         "updated",
		AnalysisStatus: "unchanged",
	})
}
