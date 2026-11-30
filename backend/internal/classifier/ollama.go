package classifier

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// AnalysisJob represents a single visit or card queued for GPU classification + embedding.
type AnalysisJob struct {
	VisitID        int64
	URL            string
	Title          string
	Source         string
	Platform       string
	Medium         string
	Depth          string
	DwellSeconds   int
	WordCount      int
	Snippet        string
	Content        string
	DiscussionText string
	ImageBase64    string
	ImageURL       string
	KnownLean      string
}

// RichAnalysisUpdate holds the full multi-dimensional output persisted to PostgreSQL.
type RichAnalysisUpdate struct {
	Category       string `json:"category"`
	PrimarySubject string `json:"primary_subject"`
	Tone           string `json:"tone"`
	DiscussionTone string `json:"discussion_tone"`
	ContentQuality string `json:"content_quality"`
	Lean           string `json:"lean"`
	ImageCaption   string `json:"image_caption"`
	NutritionScore int    `json:"nutrition_score"`
	Status         string `json:"status"`
}

// InsightCard represents a personalized LLM coaching card shown on the dashboard.
type InsightCard struct {
	Icon     string `json:"icon"`
	Headline string `json:"headline"`
	Body     string `json:"body"`
}

// ResultUpdater persists GPU LLM analysis and embeddings back to PostgreSQL.
type ResultUpdater interface {
	UpdateVisitRichAnalysis(ctx context.Context, visitID int64, upd RichAnalysisUpdate) error
	ClusterAndStoreEmbedding(ctx context.Context, visitID int64, vec []float32, quality, depth, tone, discTone string, dwellSec int) error
}

type workerBatch struct {
	jobs []AnalysisJob
}

// OllamaWorker orchestrates GPU text classification, multimodal meme/screenshot vision,
// batched skim classification, vector embeddings, and narrative insight synthesis.
type OllamaWorker struct {
	baseURL     string
	textModel   string
	visionModel string
	embedModel  string
	enabled     bool
	httpClient  *http.Client
	updater     ResultUpdater
	queue       chan workerBatch
	wg          sync.WaitGroup
}

func NewOllamaWorker(baseURL, textModel, visionModel, embedModel string, updater ResultUpdater) *OllamaWorker {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.TrimSpace(textModel) == "" {
		textModel = "qwen2.5:7b"
	}
	if strings.TrimSpace(visionModel) == "" {
		visionModel = "qwen2.5vl:7b"
	}
	if strings.TrimSpace(embedModel) == "" {
		embedModel = "nomic-embed-text"
	}

	return &OllamaWorker{
		baseURL:     baseURL,
		textModel:   strings.TrimSpace(textModel),
		visionModel: strings.TrimSpace(visionModel),
		embedModel:  strings.TrimSpace(embedModel),
		enabled:     baseURL != "",
		httpClient: &http.Client{
			Timeout: 90 * time.Second,
		},
		updater: updater,
		queue:   make(chan workerBatch, 256),
	}
}

func (w *OllamaWorker) Enabled() bool { return w != nil && w.enabled }
func (w *OllamaWorker) Model() string {
	if w == nil {
		return ""
	}
	return w.textModel
}
func (w *OllamaWorker) VisionModel() string {
	if w == nil {
		return ""
	}
	return w.visionModel
}
func (w *OllamaWorker) EmbedModel() string {
	if w == nil {
		return ""
	}
	return w.embedModel
}

func (w *OllamaWorker) Start(ctx context.Context, concurrency int) {
	if !w.Enabled() {
		log.Println("[Ollama GPU] Disabled (OLLAMA_URL not set)")
		return
	}
	if concurrency < 1 {
		concurrency = 1
	}
	log.Printf("[Ollama GPU] Starting %d worker(s) | text=%s vision=%s embed=%s at %s",
		concurrency, w.textModel, w.visionModel, w.embedModel, w.baseURL)
	for i := 0; i < concurrency; i++ {
		w.wg.Add(1)
		go func(id int) {
			defer w.wg.Done()
			w.runLoop(ctx, id)
		}(i + 1)
	}
}

func (w *OllamaWorker) Wait() { w.wg.Wait() }

func (w *OllamaWorker) Enqueue(job AnalysisJob) bool {
	return w.EnqueueBatch([]AnalysisJob{job})
}

// EnqueueBatch queues 1..N jobs. Multiple text-only skim cards are grouped into chunks of 8
// so a single GPU prompt classifies an entire skim burst at once.
func (w *OllamaWorker) EnqueueBatch(jobs []AnalysisJob) bool {
	if !w.Enabled() || len(jobs) == 0 {
		return false
	}

	var skimChunk []AnalysisJob
	flushSkims := func() {
		if len(skimChunk) == 0 {
			return
		}
		cp := make([]AnalysisJob, len(skimChunk))
		copy(cp, skimChunk)
		skimChunk = skimChunk[:0]
		select {
		case w.queue <- workerBatch{jobs: cp}:
		default:
			log.Printf("[Ollama GPU] Queue full; dropping batch of %d skim job(s)", len(cp))
		}
	}

	for _, j := range jobs {
		needsVision := (j.ImageBase64 != "" || j.ImageURL != "") && j.WordCount < 35
		if j.Depth == "skim" && !needsVision && j.DiscussionText == "" {
			skimChunk = append(skimChunk, j)
			if len(skimChunk) >= 8 {
				flushSkims()
			}
			continue
		}

		flushSkims()
		select {
		case w.queue <- workerBatch{jobs: []AnalysisJob{j}}:
		default:
			log.Printf("[Ollama GPU] Queue full; dropping visit %d", j.VisitID)
		}
	}
	flushSkims()
	return true
}

func (w *OllamaWorker) runLoop(ctx context.Context, workerID int) {
	for {
		select {
		case <-ctx.Done():
			return
		case b := <-w.queue:
			if len(b.jobs) == 1 {
				w.processSingle(ctx, workerID, b.jobs[0])
			} else if len(b.jobs) > 1 {
				w.processBatch(ctx, workerID, b.jobs)
			}
		}
	}
}

func (w *OllamaWorker) processSingle(ctx context.Context, workerID int, job AnalysisJob) {
	reqCtx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()

	var (
		upd *RichAnalysisUpdate
		err error
	)

	needsVision := (job.ImageBase64 != "" || job.ImageURL != "") && job.WordCount < 35
	if needsVision {
		upd, err = w.ClassifyVision(reqCtx, job)
		if err != nil {
			log.Printf("[Ollama GPU #%d] Vision fallback to text for visit %d: %v", workerID, job.VisitID, err)
			upd, err = w.Classify(reqCtx, job)
		}
	} else {
		upd, err = w.Classify(reqCtx, job)
	}

	if err != nil {
		log.Printf("[Ollama GPU #%d] Classification failed for visit %d: %v", workerID, job.VisitID, err)
		if w.updater != nil {
			_ = w.updater.UpdateVisitRichAnalysis(context.Background(), job.VisitID, RichAnalysisUpdate{Status: "fallback"})
		}
		return
	}

	finalUpd := w.finalizeUpdate(job, upd)
	if w.updater != nil {
		if err := w.updater.UpdateVisitRichAnalysis(context.Background(), job.VisitID, finalUpd); err != nil {
			log.Printf("[Ollama GPU #%d] DB update failed for visit %d: %v", workerID, job.VisitID, err)
			return
		}
	}

	w.embedAndClusterJob(reqCtx, workerID, job, finalUpd)

	log.Printf("[Ollama GPU #%d] Visit %d [%s/%s] -> cat=%s qual=%s tone=%s disc=%s lean=%s nut=%d subj=%q",
		workerID, job.VisitID, job.Platform, job.Depth, finalUpd.Category, finalUpd.ContentQuality,
		finalUpd.Tone, finalUpd.DiscussionTone, finalUpd.Lean, finalUpd.NutritionScore, finalUpd.PrimarySubject)
}

func (w *OllamaWorker) processBatch(ctx context.Context, workerID int, jobs []AnalysisJob) {
	reqCtx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()

	updates, err := w.ClassifyBatch(reqCtx, jobs)
	if err != nil || len(updates) != len(jobs) {
		log.Printf("[Ollama GPU #%d] Batch classify fallback to single (%d items): %v", workerID, len(jobs), err)
		for _, j := range jobs {
			w.processSingle(ctx, workerID, j)
		}
		return
	}

	for i, job := range jobs {
		finalUpd := w.finalizeUpdate(job, &updates[i])
		if w.updater != nil {
			_ = w.updater.UpdateVisitRichAnalysis(context.Background(), job.VisitID, finalUpd)
		}
		w.embedAndClusterJob(reqCtx, workerID, job, finalUpd)
	}
	log.Printf("[Ollama GPU #%d] Classified & embedded batch of %d skim cards", workerID, len(jobs))
}

func (w *OllamaWorker) finalizeUpdate(job AnalysisJob, raw *RichAnalysisUpdate) RichAnalysisUpdate {
	cat := NormalizeCategory(raw.Category)
	tone := NormalizeTone(raw.Tone)
	discTone := "n/a"
	if strings.TrimSpace(job.DiscussionText) != "" {
		discTone = NormalizeDiscussionTone(raw.DiscussionTone)
		if discTone == "n/a" {
			discTone = "neutral"
		}
	}

	qual := NormalizeQuality(raw.ContentQuality, job.Medium)
	lean := NormalizeLean(raw.Lean)
	// Restrict political lean to news, policy, climate, finance, or political commentary
	if cat != "news" && cat != "climate" && cat != "finance" && qual != "opinion" && qual != "rage_bait" {
		lean = "n/a"
	} else if lean == "n/a" && job.KnownLean != "" && job.KnownLean != "n/a" && qual == "reporting" {
		// Use publisher baseline only when LLM didn't detect explicit ideological slant on straight reporting
		lean = job.KnownLean
	}

	subj := strings.TrimSpace(raw.PrimarySubject)
	if subj == "" {
		subj = FallbackSubject(job.Title)
	}
	if len(subj) > 80 {
		subj = strings.TrimSpace(subj[:77]) + "..."
	}

	depth := NormalizeDepth(job.Depth, job.DwellSeconds)
	nutScore := ComputeNutritionScore(qual, depth, tone, discTone, job.DwellSeconds, 1.0)

	return RichAnalysisUpdate{
		Category:       cat,
		PrimarySubject: subj,
		Tone:           tone,
		DiscussionTone: discTone,
		ContentQuality: qual,
		Lean:           lean,
		ImageCaption:   strings.TrimSpace(raw.ImageCaption),
		NutritionScore: nutScore,
		Status:         "completed",
	}
}

func (w *OllamaWorker) embedAndClusterJob(ctx context.Context, workerID int, job AnalysisJob, upd RichAnalysisUpdate) {
	if w.updater == nil || w.embedModel == "" {
		return
	}
	summary := upd.PrimarySubject + " — " + job.Title
	if upd.ImageCaption != "" {
		summary += "\n" + upd.ImageCaption
	} else if job.Snippet != "" {
		summary += "\n" + job.Snippet
	}
	vec, err := w.Embed(ctx, summary)
	if err != nil {
		log.Printf("[Ollama GPU #%d] Embed skipped for visit %d: %v", workerID, job.VisitID, err)
		return
	}
	if err := w.updater.ClusterAndStoreEmbedding(
		context.Background(),
		job.VisitID,
		vec,
		upd.ContentQuality,
		NormalizeDepth(job.Depth, job.DwellSeconds),
		upd.Tone,
		upd.DiscussionTone,
		job.DwellSeconds,
	); err != nil {
		log.Printf("[Ollama GPU #%d] pgvector cluster update failed for visit %d: %v", workerID, job.VisitID, err)
	}
}

/* ── Ollama HTTP Wire Types ─────────────────────────────────────── */

type ollamaChatRequest struct {
	Model    string              `json:"model"`
	Stream   bool                `json:"stream"`
	Format   string              `json:"format,omitempty"`
	Messages []ollamaChatMessage `json:"messages"`
	Options  map[string]any      `json:"options,omitempty"`
}

type ollamaChatMessage struct {
	Role    string   `json:"role"`
	Content string   `json:"content"`
	Images  []string `json:"images,omitempty"`
}

type ollamaChatResponse struct {
	Message ollamaChatMessage `json:"message"`
}

type ollamaEmbedRequest struct {
	Model string `json:"model"`
	Input string `json:"input"`
}

type ollamaEmbedResponse struct {
	Embeddings [][]float32 `json:"embeddings"`
}

// Classify performs deep 7B/14B multi-dimensional classification (separating topic gravity from rage-bait,
// scoring comment toxicity separately from post tone, and judging article-level framing).
func (w *OllamaWorker) Classify(ctx context.Context, job AnalysisJob) (*RichAnalysisUpdate, error) {
	bodyText := strings.TrimSpace(job.Content)
	if len(bodyText) > 8000 {
		bodyText = bodyText[:8000]
	}
	if bodyText == "" {
		bodyText = strings.TrimSpace(job.Snippet)
	}

	discText := strings.TrimSpace(job.DiscussionText)
	if len(discText) > 3000 {
		discText = discText[:3000]
	}

	systemPrompt := `You analyze media items for a personal "information diet" nutrition tracker.
Distinguish sober reporting on serious/negative events from manipulative rage-bait or clickbait.
Return ONLY valid JSON with these exact keys:
- "category": one of ["tech", "news", "finance", "climate", "science", "lifestyle", "entertainment", "sports", "history", "uncategorized"]
- "primary_subject": concise 3 to 6 word canonical event/topic name so articles across different sites about the same story share a clear subject
- "tone": emotional valence of the primary article/video/post itself: ["positive", "neutral", "negative"]
- "discussion_tone": tone of the user comments section if comments are provided: ["positive", "neutral", "negative", "toxic", "n/a"] (use "n/a" when no comments are provided)
- "content_quality": one of ["deep_analysis", "reporting", "tutorial", "discussion", "opinion", "entertainment", "meme", "clickbait", "rage_bait"]
- "lean": article-level ideological framing for news/policy/commentary ("left", "center", "right"); use "n/a" for non-political tech, tutorials, lifestyle, sports, or entertainment.`

	priorNote := ""
	if job.KnownLean != "" && job.KnownLean != "n/a" {
		priorNote = fmt.Sprintf("\nPublisher baseline lean (override if this specific op-ed/article frames differently): %s", job.KnownLean)
	}

	userPrompt := fmt.Sprintf("Platform: %s | Medium: %s | Source: %s%s\nTitle: %s\nURL: %s\n\nPrimary Content:\n%s",
		job.Platform, job.Medium, job.Source, priorNote, job.Title, job.URL, bodyText)
	if discText != "" {
		userPrompt += "\n\nVisible User Comments:\n" + discText
	}

	rawJSON, err := w.chatJSON(ctx, w.textModel, systemPrompt, userPrompt, nil, 8192)
	if err != nil {
		return nil, err
	}

	var out RichAnalysisUpdate
	if err := json.Unmarshal([]byte(rawJSON), &out); err != nil {
		return nil, fmt.Errorf("parse classify JSON %q: %w", rawJSON, err)
	}
	return &out, nil
}

// ClassifyVision uses a multimodal VLM (e.g. qwen2.5vl:7b) to read text/memes/screenshots/charts inside images.
func (w *OllamaWorker) ClassifyVision(ctx context.Context, job AnalysisJob) (*RichAnalysisUpdate, error) {
	imgB64 := strings.TrimSpace(job.ImageBase64)
	if imgB64 == "" && job.ImageURL != "" {
		fetched, err := w.fetchImageAsBase64(ctx, job.ImageURL)
		if err != nil {
			return nil, err
		}
		imgB64 = fetched
	}
	if imgB64 == "" {
		return nil, fmt.Errorf("no image data available")
	}

	systemPrompt := `You are a multimodal media-diet analyzer inspecting a social feed image (meme, screenshot, infographic, chart, or photo) alongside its post caption.
Read all text visible inside the image and return ONLY valid JSON with these exact keys:
- "image_caption": 1-2 sentence objective description of what the image/screenshot shows or says
- "category": one of ["tech", "news", "finance", "climate", "science", "lifestyle", "entertainment", "sports", "history", "uncategorized"]
- "primary_subject": concise 3 to 6 word canonical topic/story name
- "tone": ["positive", "neutral", "negative"]
- "content_quality": one of ["deep_analysis", "reporting", "tutorial", "discussion", "opinion", "entertainment", "meme", "clickbait", "rage_bait"]
- "lean": ["left", "center", "right", "n/a"]`

	userPrompt := fmt.Sprintf("Platform: %s | Source: %s\nPost Title/Caption: %s",
		job.Platform, job.Source, strings.TrimSpace(job.Title+"\n"+job.Content))

	rawJSON, err := w.chatJSON(ctx, w.visionModel, systemPrompt, userPrompt, []string{imgB64}, 4096)
	if err != nil {
		return nil, err
	}

	var out RichAnalysisUpdate
	if err := json.Unmarshal([]byte(rawJSON), &out); err != nil {
		return nil, fmt.Errorf("parse vision JSON %q: %w", rawJSON, err)
	}
	return &out, nil
}

// ClassifyBatch classifies up to 8 skimmed feed cards in one single GPU JSON call while preserving per-card rows.
func (w *OllamaWorker) ClassifyBatch(ctx context.Context, jobs []AnalysisJob) ([]RichAnalysisUpdate, error) {
	type batchInput struct {
		Index    int    `json:"index"`
		Platform string `json:"platform"`
		Source   string `json:"source"`
		Title    string `json:"title"`
		Excerpt  string `json:"excerpt"`
	}
	inputs := make([]batchInput, len(jobs))
	for i, j := range jobs {
		ex := strings.TrimSpace(j.Content)
		if len(ex) > 500 {
			ex = ex[:500]
		}
		inputs[i] = batchInput{
			Index:    i,
			Platform: j.Platform,
			Source:   j.Source,
			Title:    j.Title,
			Excerpt:  ex,
		}
	}
	itemsBytes, _ := json.Marshal(inputs)

	systemPrompt := fmt.Sprintf(`Classify each of the %d feed cards individually for an information-diet tracker.
Return ONLY valid JSON of the form {"items": [ ... ]} containing exactly %d objects in the same order, each with:
- "category": one of ["tech", "news", "finance", "climate", "science", "lifestyle", "entertainment", "sports", "history", "uncategorized"]
- "primary_subject": concise 3 to 6 word topic/story
- "tone": ["positive", "neutral", "negative"]
- "content_quality": ["deep_analysis", "reporting", "tutorial", "discussion", "opinion", "entertainment", "meme", "clickbait", "rage_bait"]
- "lean": ["left", "center", "right", "n/a"]`, len(jobs), len(jobs))

	rawJSON, err := w.chatJSON(ctx, w.textModel, systemPrompt, string(itemsBytes), nil, 8192)
	if err != nil {
		return nil, err
	}

	var wrapper struct {
		Items []RichAnalysisUpdate `json:"items"`
	}
	if err := json.Unmarshal([]byte(rawJSON), &wrapper); err != nil {
		return nil, fmt.Errorf("parse batch JSON: %w", err)
	}
	if len(wrapper.Items) != len(jobs) {
		return nil, fmt.Errorf("batch length mismatch: got %d, want %d", len(wrapper.Items), len(jobs))
	}
	return wrapper.Items, nil
}

// Embed generates a 768-dim semantic vector using nomic-embed-text on GPU.
func (w *OllamaWorker) Embed(ctx context.Context, text string) ([]float32, error) {
	text = strings.TrimSpace(text)
	if len(text) > 2000 {
		text = text[:2000]
	}

	rawReq, err := json.Marshal(ollamaEmbedRequest{
		Model: w.embedModel,
		Input: text,
	})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.baseURL+"/api/embed", bytes.NewReader(rawReq))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := w.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return nil, fmt.Errorf("embed status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}

	var out ollamaEmbedResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if len(out.Embeddings) == 0 || len(out.Embeddings[0]) == 0 {
		return nil, fmt.Errorf("empty embedding returned")
	}
	return out.Embeddings[0], nil
}

// GenerateInsights synthesizes personalized narrative coaching cards from the user's diet summary JSON.
func (w *OllamaWorker) GenerateInsights(ctx context.Context, summaryJSON string) ([]InsightCard, error) {
	if !w.Enabled() {
		return nil, fmt.Errorf("ollama disabled")
	}

	systemPrompt := `You are a sharp, non-preachy "Information Diet Coach" analyzing a user's real media consumption telemetry.
Look for specific, concrete behavioral patterns: time-of-day mood/rage-bait shifts (e.g. calm mornings vs late-night doomscrolling), story rabbit holes with low novelty, comment-section toxicity vs article quality, skim-grazing vs deep reading, and perspective blindspots.
Return ONLY valid JSON of the form:
{"insights": [{"icon": "emoji", "headline": "concise punchy finding (<75 chars)", "body": "1-2 specific, actionable sentences referencing actual topics/platforms/times from the data"}]}
Produce 3 to 4 insights.`

	rawJSON, err := w.chatJSON(ctx, w.textModel, systemPrompt, summaryJSON, nil, 8192)
	if err != nil {
		return nil, err
	}

	var wrapper struct {
		Insights []InsightCard `json:"insights"`
	}
	if err := json.Unmarshal([]byte(rawJSON), &wrapper); err != nil {
		return nil, fmt.Errorf("parse insights JSON: %w", err)
	}
	return wrapper.Insights, nil
}

func (w *OllamaWorker) chatJSON(ctx context.Context, model, systemPrompt, userPrompt string, images []string, numCtx int) (string, error) {
	payload := ollamaChatRequest{
		Model:  model,
		Stream: false,
		Format: "json",
		Messages: []ollamaChatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userPrompt, Images: images},
		},
		Options: map[string]any{
			"temperature": 0.1,
			"num_ctx":     numCtx,
		},
	}

	rawReq, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.baseURL+"/api/chat", bytes.NewReader(rawReq))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := w.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("ollama (%s) status %d: %s", model, resp.StatusCode, strings.TrimSpace(string(errBody)))
	}

	var chatResp ollamaChatResponse
	if err := json.NewDecoder(resp.Body).Decode(&chatResp); err != nil {
		return "", err
	}

	content := strings.TrimSpace(chatResp.Message.Content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	return strings.TrimSpace(content), nil
}

func (w *OllamaWorker) fetchImageAsBase64(ctx context.Context, rawURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := w.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("image fetch status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20)) // 4 MiB cap
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(data), nil
}
