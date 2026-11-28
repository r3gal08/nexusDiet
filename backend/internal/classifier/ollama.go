package classifier

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// AnalysisJob represents a queued visit waiting for local Ollama semantic classification.
type AnalysisJob struct {
	VisitID  int64
	URL      string
	Title    string
	Source   string
	Platform string
	Snippet  string
	Content  string
	KnownLean string
}

// AnalysisResult holds the structured output produced by Ollama.
type AnalysisResult struct {
	Category       string `json:"category"`
	PrimarySubject string `json:"primary_subject"`
	Tone           string `json:"tone"`
	Lean           string `json:"lean"`
}

// ResultUpdater persists completed LLM analysis back to storage.
type ResultUpdater interface {
	UpdateVisitAnalysis(ctx context.Context, visitID int64, category, primarySubject, tone, lean, status string) error
}

// OllamaWorker runs an asynchronous background worker pool calling local Ollama.
type OllamaWorker struct {
	baseURL    string
	model      string
	enabled    bool
	httpClient *http.Client
	updater    ResultUpdater
	queue      chan AnalysisJob
	wg         sync.WaitGroup
}

// NewOllamaWorker initializes a worker pool. If baseURL is empty, Ollama analysis is disabled cleanly.
func NewOllamaWorker(baseURL, model string, updater ResultUpdater) *OllamaWorker {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	model = strings.TrimSpace(model)
	if model == "" {
		model = "qwen2.5:3b"
	}

	return &OllamaWorker{
		baseURL: baseURL,
		model:   model,
		enabled: baseURL != "",
		httpClient: &http.Client{
			Timeout: 60 * time.Second,
		},
		updater: updater,
		queue:   make(chan AnalysisJob, 256),
	}
}

// Enabled reports whether Ollama classification is configured.
func (w *OllamaWorker) Enabled() bool {
	return w != nil && w.enabled
}

// Model returns the configured Ollama model name.
func (w *OllamaWorker) Model() string {
	if w == nil {
		return ""
	}
	return w.model
}

// Start launches background worker goroutines until ctx is cancelled.
func (w *OllamaWorker) Start(ctx context.Context, concurrency int) {
	if !w.Enabled() {
		log.Println("[Ollama] Disabled (OLLAMA_URL not set); using heuristic classifier only")
		return
	}
	if concurrency < 1 {
		concurrency = 1
	}

	log.Printf("[Ollama] Starting %d worker(s) using model=%s at %s", concurrency, w.model, w.baseURL)
	for i := 0; i < concurrency; i++ {
		w.wg.Add(1)
		go func(workerID int) {
			defer w.wg.Done()
			w.runLoop(ctx, workerID)
		}(i + 1)
	}
}

// Wait blocks until all workers have exited after context cancellation.
func (w *OllamaWorker) Wait() {
	w.wg.Wait()
}

// Enqueue adds a visit to the analysis queue without blocking the HTTP request path.
func (w *OllamaWorker) Enqueue(job AnalysisJob) bool {
	if !w.Enabled() {
		return false
	}
	select {
	case w.queue <- job:
		return true
	default:
		log.Printf("[Ollama] Queue full; skipping async analysis for visit %d", job.VisitID)
		return false
	}
}

func (w *OllamaWorker) runLoop(ctx context.Context, workerID int) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-w.queue:
			w.processJob(ctx, workerID, job)
		}
	}
}

func (w *OllamaWorker) processJob(ctx context.Context, workerID int, job AnalysisJob) {
	reqCtx, cancel := context.WithTimeout(ctx, 55*time.Second)
	defer cancel()

	res, err := w.Classify(reqCtx, job)
	if err != nil {
		log.Printf("[Ollama #%d] Classification failed for visit %d (%s): %v", workerID, job.VisitID, job.URL, err)
		if w.updater != nil {
			// Mark fallback so we don't spin forever while keeping the heuristic category/tone intact
			_ = w.updater.UpdateVisitAnalysis(context.Background(), job.VisitID, "", "", "", "", "fallback")
		}
		return
	}

	// Ground ideological lean:
	// 1. For non-political/non-news content, keep lean as "n/a".
	// 2. If we have a curated domain lean and the item is news/climate/finance, prefer the domain anchor.
	finalLean := NormalizeLean(res.Lean)
	finalCategory := NormalizeCategory(res.Category)
	if finalCategory != "news" && finalCategory != "climate" && finalCategory != "finance" {
		finalLean = "n/a"
	} else if job.KnownLean != "" && job.KnownLean != "n/a" {
		finalLean = job.KnownLean
	} else if parsed, err := url.Parse(job.URL); err == nil {
		if domainLean, ok := LookupDomainLean(parsed.Hostname()); ok {
			finalLean = domainLean
		}
	}

	finalTone := NormalizeTone(res.Tone)
	finalSubject := strings.TrimSpace(res.PrimarySubject)
	if finalSubject == "" {
		finalSubject = FallbackSubject(job.Title)
	}
	if len(finalSubject) > 80 {
		finalSubject = strings.TrimSpace(finalSubject[:77]) + "..."
	}

	if w.updater != nil {
		if err := w.updater.UpdateVisitAnalysis(context.Background(), job.VisitID, finalCategory, finalSubject, finalTone, finalLean, "completed"); err != nil {
			log.Printf("[Ollama #%d] Failed to save analysis for visit %d: %v", workerID, job.VisitID, err)
			return
		}
	}

	log.Printf("[Ollama #%d] Visit %d -> category=%s tone=%s lean=%s subject=%q",
		workerID, job.VisitID, finalCategory, finalTone, finalLean, finalSubject)
}

type ollamaChatRequest struct {
	Model    string              `json:"model"`
	Stream   bool                `json:"stream"`
	Format   string              `json:"format"`
	Messages []ollamaChatMessage `json:"messages"`
	Options  map[string]any      `json:"options,omitempty"`
}

type ollamaChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type ollamaChatResponse struct {
	Message ollamaChatMessage `json:"message"`
}

// Classify calls Ollama's /api/chat endpoint with JSON mode to extract diet metadata.
func (w *OllamaWorker) Classify(ctx context.Context, job AnalysisJob) (*AnalysisResult, error) {
	bodyText := strings.TrimSpace(job.Content)
	if len(bodyText) > 2500 {
		bodyText = bodyText[:2500]
	}
	if bodyText == "" {
		bodyText = strings.TrimSpace(job.Snippet)
	}

	systemPrompt := `You classify web pages and media items for a personal "information diet" tracker.
Return ONLY valid JSON with these exact keys:
- "category": one of ["tech", "news", "finance", "climate", "science", "lifestyle", "entertainment", "sports", "history", "uncategorized"]
- "primary_subject": concise 3 to 6 word canonical topic or story name (e.g. "Go concurrency patterns", "Energy policy fight", "Sleep tracking methods")
- "tone": overall emotional valence of the content, one of ["positive", "neutral", "negative"]
- "lean": political/ideological framing ONLY for news, politics, policy, or commentary ("left", "center", "right"); use "n/a" for technical docs, tutorials, entertainment, lifestyle, sports, or non-political topics.`

	userPrompt := fmt.Sprintf("Platform: %s\nSource: %s\nTitle: %s\nURL: %s\n\nContent excerpt:\n%s",
		job.Platform, job.Source, job.Title, job.URL, bodyText)

	payload := ollamaChatRequest{
		Model:  w.model,
		Stream: false,
		Format: "json",
		Messages: []ollamaChatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userPrompt},
		},
		Options: map[string]any{
			"temperature": 0.1,
		},
	}

	rawReq, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal ollama request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.baseURL+"/api/chat", bytes.NewReader(rawReq))
	if err != nil {
		return nil, fmt.Errorf("build ollama request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := w.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ollama http call: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("ollama status %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}

	var chatResp ollamaChatResponse
	if err := json.NewDecoder(resp.Body).Decode(&chatResp); err != nil {
		return nil, fmt.Errorf("decode ollama response: %w", err)
	}

	content := strings.TrimSpace(chatResp.Message.Content)
	// Strip markdown fences if a model wraps JSON despite format=json
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)

	var result AnalysisResult
	if err := json.Unmarshal([]byte(content), &result); err != nil {
		return nil, fmt.Errorf("parse classification JSON %q: %w", content, err)
	}

	return &result, nil
}
