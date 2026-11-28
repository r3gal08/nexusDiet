package api

import (
	"encoding/json"
	"log"
	"net/http"
	"strconv"

	"nexusdiet-proxy/internal/classifier"
	"nexusdiet-proxy/internal/storage"
)

// DashboardHandler handles read requests for the React dashboard.
type DashboardHandler struct {
	store  *storage.Store
	worker *classifier.OllamaWorker
}

// VisitsResponse defines the JSON structure sent to the React dashboard.
type VisitsResponse struct {
	Total  int             `json:"total"`
	Visits []storage.Visit `json:"visits"`
}

// HealthResponse reports service & Ollama worker status.
type HealthResponse struct {
	Status        string `json:"status"`
	OllamaEnabled bool   `json:"ollama_enabled"`
	OllamaModel   string `json:"ollama_model,omitempty"`
}

// NewDashboardHandler creates a new handler injected with the database store and Ollama worker.
func NewDashboardHandler(store *storage.Store, worker *classifier.OllamaWorker) *DashboardHandler {
	return &DashboardHandler{store: store, worker: worker}
}

// GetRecentVisits returns enriched visits with optional ?days=<n>&limit=<n> query params.
func (h *DashboardHandler) GetRecentVisits(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	days := 0
	if rawDays := r.URL.Query().Get("days"); rawDays != "" {
		if parsed, err := strconv.Atoi(rawDays); err == nil && parsed > 0 {
			days = parsed
		}
	}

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

	w.Header().Set("Content-Type", "application/json")
	response := VisitsResponse{
		Total:  total,
		Visits: visits,
	}

	if err := json.NewEncoder(w).Encode(response); err != nil {
		log.Printf("[Dashboard API] JSON encode error: %v", err)
	}
}

// GetHealth returns backend health and Ollama worker configuration.
func (h *DashboardHandler) GetHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(HealthResponse{
		Status:        "ok",
		OllamaEnabled: h.worker != nil && h.worker.Enabled(),
		OllamaModel:   h.worker.Model(),
	})
}
