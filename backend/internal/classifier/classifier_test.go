package classifier

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestInferSourceMetadata(t *testing.T) {
	tests := []struct {
		name     string
		url      string
		siteName string
		wantPlat string
		wantMed  string
		wantSrc  string
		wantLean string
	}{
		{
			name:     "Reddit subreddit",
			url:      "https://www.reddit.com/r/selfhosted/comments/abc123/home_server/",
			wantPlat: "Reddit",
			wantMed:  "forum",
			wantSrc:  "r/selfhosted",
			wantLean: "n/a",
		},
		{
			name:     "YouTube video",
			url:      "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
			siteName: "Systems Hour",
			wantPlat: "YouTube",
			wantMed:  "video",
			wantSrc:  "Systems Hour",
			wantLean: "n/a",
		},
		{
			name:     "Known center wire service",
			url:      "https://www.reuters.com/world/privacy-law-changes-2026/",
			siteName: "Reuters",
			wantPlat: "Web",
			wantMed:  "article",
			wantSrc:  "Reuters",
			wantLean: "center",
		},
		{
			name:     "Known left outlet subdomain",
			url:      "https://opinion.nytimes.com/2026/10/29/energy-policy.html",
			siteName: "The New York Times",
			wantPlat: "Web",
			wantMed:  "article",
			wantSrc:  "The New York Times",
			wantLean: "left",
		},
		{
			name:     "Hacker News forum",
			url:      "https://news.ycombinator.com/item?id=123456",
			wantPlat: "Web",
			wantMed:  "forum",
			wantSrc:  "Hacker News",
			wantLean: "n/a",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := InferSourceMetadata(tc.url, "", "", "", tc.siteName)
			if got.Platform != tc.wantPlat || got.Medium != tc.wantMed || got.Source != tc.wantSrc || got.Lean != tc.wantLean {
				t.Fatalf("InferSourceMetadata(%q) = %+v, want platform=%q medium=%q source=%q lean=%q",
					tc.url, got, tc.wantPlat, tc.wantMed, tc.wantSrc, tc.wantLean)
			}
		})
	}
}

func TestCategorizeAndNormalize(t *testing.T) {
	if got := Categorize("Go Concurrency Patterns with Kubernetes", "", "", "Using golang channels and docker"); got != "tech" {
		t.Fatalf("expected tech, got %q", got)
	}
	if got := Categorize("Rate hike fears and layoff warnings", "", "", "Recession odds climbing as inflation hits housing"); got != "finance" {
		t.Fatalf("expected finance, got %q", got)
	}
	if got := EstimateTone("Escalation fears as crisis warning triggers panic", "disaster and collapse"); got != "negative" {
		t.Fatalf("expected negative tone, got %q", got)
	}
	if got := NormalizeCategory("Technology"); got != "tech" {
		t.Fatalf("expected normalized tech, got %q", got)
	}
	if got := NormalizeLean("center-left"); got != "left" {
		t.Fatalf("expected normalized left, got %q", got)
	}
}

func TestOllamaWorkerClassify(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]string{
				"role":    "assistant",
				"content": `{"category":"tech","primary_subject":"Local LLM inference on laptops","tone":"positive","lean":"n/a"}`,
			},
		})
	}))
	defer srv.Close()

	worker := NewOllamaWorker(srv.URL, "qwen2.5:3b", nil)
	res, err := worker.Classify(context.Background(), AnalysisJob{
		VisitID:  42,
		URL:      "https://example.com/local-llm",
		Title:    "Running Qwen 2.5 locally on laptops",
		Platform: "Web",
		Source:   "StackNotes",
		Content:  "Benchmarking quantized local LLM inference with Ollama on consumer laptops.",
	})
	if err != nil {
		t.Fatalf("Classify failed: %v", err)
	}
	if res.Category != "tech" || res.Tone != "positive" || res.Lean != "n/a" || res.PrimarySubject != "Local LLM inference on laptops" {
		t.Fatalf("unexpected classification result: %+v", res)
	}
}
