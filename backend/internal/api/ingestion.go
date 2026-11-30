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

const (
	maxSingleBodyBytes = 6 << 20  // 6 MiB (accommodates optional base64 meme/screenshot image)
	maxBatchBodyBytes  = 12 << 20 // 12 MiB for /ingest-batch
	maxBatchItems      = 50
)

// WebhookPayload defines a single item or feed card sent by the browser extension.
type WebhookPayload struct {
	VisitKey       string `json:"visitKey"`
	URL            string `json:"url"`
	Title          string `json:"title"`
	Text           string `json:"text"`
	DiscussionText string `json:"discussionText"`
	Snippet        string `json:"snippet"`
	SiteName       string `json:"siteName"`
	Byline         string `json:"byline"`
	PublishedTime  string `json:"publishedTime"`
	WordCount      int    `json:"wordCount"`
	ImageBase64    string `json:"imageBase64"`
	ImageURL       string `json:"imageUrl"`

	// Diet & engagement dimensions
	Platform     string `json:"platform"`
	Medium       string `json:"medium"`
	Depth        string `json:"depth"` // skim | deep
	Source       string `json:"source"`
	DwellSeconds int    `json:"dwellSeconds"`
	ScrollDepth  int    `json:"scrollDepth"`
	Reanalyze    bool   `json:"reanalyze"`
}

type BatchWebhookPayload struct {
	Items []WebhookPayload `json:"items"`
}

type IngestionResponse struct {
	ID             int64  `json:"id,omitempty"`
	AcceptedCount  int    `json:"accepted_count,omitempty"`
	Status         string `json:"status"`
	AnalysisStatus string `json:"analysis_status,omitempty"`
}

type IngestionHandler struct {
	store  *storage.Store
	worker *classifier.OllamaWorker
}

func NewIngestionHandler(store *storage.Store, worker *classifier.OllamaWorker) *IngestionHandler {
	return &IngestionHandler{store: store, worker: worker}
}

// Post handles single-item POST /ingest requests.
func (h *IngestionHandler) Post(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxSingleBodyBytes)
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

	id, isNew, job, status, err := h.persistOne(r.Context(), payload)
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}

	if job != nil && h.worker != nil && h.worker.Enabled() {
		h.worker.Enqueue(*job)
	}

	w.Header().Set("Content-Type", "application/json")
	if isNew {
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(IngestionResponse{ID: id, Status: "accepted", AnalysisStatus: "pending"})
		return
	}
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(IngestionResponse{ID: id, Status: "updated", AnalysisStatus: "unchanged"})
}

// PostBatch handles POST /ingest-batch for per-card feed skims & deep reads.
func (h *IngestionHandler) PostBatch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBatchBodyBytes)
	var batch BatchWebhookPayload
	if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "Batch body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "Bad batch request body", http.StatusBadRequest)
		return
	}

	if len(batch.Items) == 0 {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(IngestionResponse{AcceptedCount: 0, Status: "empty"})
		return
	}
	if len(batch.Items) > maxBatchItems {
		batch.Items = batch.Items[:maxBatchItems]
	}

	var jobs []classifier.AnalysisJob
	accepted := 0
	for _, item := range batch.Items {
		_, _, job, _, err := h.persistOne(r.Context(), item)
		if err != nil {
			continue
		}
		accepted++
		if job != nil {
			jobs = append(jobs, *job)
		}
	}

	if len(jobs) > 0 && h.worker != nil && h.worker.Enabled() {
		h.worker.EnqueueBatch(jobs)
	}

	log.Printf("[Batch Ingest] Processed %d card(s) (%d queued for GPU analysis)", accepted, len(jobs))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(IngestionResponse{
		AcceptedCount: accepted,
		Status:        "accepted",
	})
}

func (h *IngestionHandler) persistOne(ctx context.Context, payload WebhookPayload) (int64, bool, *classifier.AnalysisJob, int, error) {
	payload.URL = strings.TrimSpace(payload.URL)
	if payload.URL == "" {
		return 0, false, nil, http.StatusBadRequest, errors.New("missing URL")
	}

	contentClean := strings.TrimSpace(payload.Text)
	hasImage := strings.TrimSpace(payload.ImageBase64) != "" || strings.TrimSpace(payload.ImageURL) != ""
	if contentClean == "" && strings.TrimSpace(payload.Title) == "" && !hasImage && payload.VisitKey == "" {
		return 0, false, nil, http.StatusBadRequest, errors.New("missing content")
	}

	wordCount := payload.WordCount
	if wordCount == 0 && contentClean != "" {
		wordCount = len(strings.Fields(contentClean))
	}

	dwellSeconds := max(0, payload.DwellSeconds)
	scrollDepth := min(100, max(0, payload.ScrollDepth))
	depth := classifier.NormalizeDepth(payload.Depth, dwellSeconds)

	sourceMeta := classifier.InferSourceMetadata(
		payload.URL,
		payload.Platform,
		payload.Medium,
		payload.Source,
		payload.SiteName,
	)

	fallbackCategory := classifier.Categorize(payload.Title, "", payload.Snippet, contentClean)
	fallbackTone := classifier.EstimateTone(payload.Title, payload.Snippet)
	fallbackSubject := classifier.FallbackSubject(payload.Title)
	fallbackQuality := classifier.NormalizeQuality("", sourceMeta.Medium)
	if hasImage && wordCount < 15 {
		fallbackQuality = "meme"
	}
	fallbackLean := "n/a"
	if fallbackCategory == "news" || fallbackCategory == "climate" || fallbackCategory == "finance" {
		fallbackLean = sourceMeta.Lean
	}
	fallbackNutrition := classifier.ComputeNutritionScore(fallbackQuality, depth, fallbackTone, "n/a", dwellSeconds, 1.0)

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
		DiscussionText: strings.TrimSpace(payload.DiscussionText),
		ImageBase64:    strings.TrimSpace(payload.ImageBase64),
		ImageURL:       strings.TrimSpace(payload.ImageURL),
		WordCount:      wordCount,
		SiteName:       strings.TrimSpace(payload.SiteName),
		PublishedTime:  strings.TrimSpace(payload.PublishedTime),
		Timestamp:      time.Now().UTC().Format(time.RFC3339),
		Platform:       sourceMeta.Platform,
		Medium:         sourceMeta.Medium,
		Depth:          depth,
		Source:         sourceMeta.Source,
		PrimarySubject: fallbackSubject,
		Tone:           fallbackTone,
		DiscussionTone: "n/a",
		ContentQuality: fallbackQuality,
		Lean:           fallbackLean,
		NutritionScore: fallbackNutrition,
		DwellSeconds:   dwellSeconds,
		ScrollDepth:    scrollDepth,
	}

	visitID, isNew, err := h.store.UpsertVisit(context.Background(), payload.URL, result, fallbackCategory, analysisStatus)
	if err != nil {
		log.Printf("[Ingestion] DB upsert failed: %v", err)
		return 0, false, nil, http.StatusInternalServerError, errors.New("failed to store visit")
	}

	if isNew || payload.Reanalyze {
		if payload.Reanalyze && !isNew {
			_ = h.store.UpdateVisitRichAnalysis(context.Background(), visitID, classifier.RichAnalysisUpdate{Status: "pending"})
		}
		job := &classifier.AnalysisJob{
			VisitID:        visitID,
			URL:            payload.URL,
			Title:          result.Title,
			Source:         result.Source,
			Platform:       result.Platform,
			Medium:         result.Medium,
			Depth:          result.Depth,
			DwellSeconds:   result.DwellSeconds,
			WordCount:      result.WordCount,
			Snippet:        result.ContentSnippet,
			Content:        result.ContentClean,
			DiscussionText: result.DiscussionText,
			ImageBase64:    result.ImageBase64,
			ImageURL:       result.ImageURL,
			KnownLean:      sourceMeta.Lean,
		}
		return visitID, isNew, job, http.StatusAccepted, nil
	}

	return visitID, false, nil, http.StatusOK, nil
}
