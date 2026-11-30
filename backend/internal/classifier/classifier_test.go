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
			name:     "Reddit subreddit thread",
			url:      "https://www.reddit.com/r/selfhosted/comments/abc123/home_server/",
			wantPlat: "Reddit",
			wantMed:  "forum",
			wantSrc:  "r/selfhosted",
			wantLean: "n/a",
		},
		{
			name:     "Reddit subreddit feed",
			url:      "https://www.reddit.com/r/selfhosted/",
			wantPlat: "Reddit",
			wantMed:  "feed",
			wantSrc:  "r/selfhosted",
			wantLean: "n/a",
		},
		{
			name:     "Facebook feed",
			url:      "https://www.facebook.com/",
			wantPlat: "Facebook",
			wantMed:  "feed",
			wantSrc:  "facebook.com",
			wantLean: "n/a",
		},
		{
			name:     "Facebook Reel video",
			url:      "https://www.facebook.com/reel/987654321",
			siteName: "Facebook",
			wantPlat: "Facebook",
			wantMed:  "video",
			wantSrc:  "Facebook",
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

func TestNutritionAndQuality(t *testing.T) {
	deepScore := ComputeNutritionScore("deep_analysis", "deep", "neutral", "neutral", 300, 0.95)
	if deepScore < 9 {
		t.Fatalf("expected high nutrition score (>=9) for deep analysis, got %d", deepScore)
	}

	rageLoopScore := ComputeNutritionScore("rage_bait", "skim", "negative", "toxic", 8, 0.05)
	if rageLoopScore != 1 {
		t.Fatalf("expected minimum nutrition score (1) for repetitive rage-bait, got %d", rageLoopScore)
	}
}

func TestOllamaGPUFeatures(t *testing.T) {
	vec := make([]float32, 768)
	vec[0] = 0.25

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/chat":
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			model, _ := req["model"].(string)
			if model == "qwen2.5vl:7b" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"message": map[string]string{
						"role":    "assistant",
						"content": `{"image_caption":"Screenshot of housing affordability chart","category":"finance","primary_subject":"Housing affordability crisis","tone":"negative","content_quality":"meme","lean":"n/a"}`,
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"message": map[string]string{
					"role":    "assistant",
					"content": `{"category":"tech","primary_subject":"Local LLM inference on GPUs","tone":"positive","discussion_tone":"toxic","content_quality":"deep_analysis","lean":"n/a"}`,
				},
			})
		case "/api/embed":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"embeddings": [][]float32{vec},
			})
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	worker := NewOllamaWorker(srv.URL, "qwen2.5:7b", "qwen2.5vl:7b", "nomic-embed-text", nil)

	res, err := worker.Classify(context.Background(), AnalysisJob{
		VisitID:        42,
		URL:            "https://example.com/gpu-llm",
		Title:          "Running Qwen 2.5 7B on ROCm",
		Platform:       "Reddit",
		Medium:         "forum",
		Source:         "r/LocalLLaMA",
		Content:        "Detailed benchmarks on RX 6700 XT.",
		DiscussionText: "Hostile argument in comments.",
	})
	if err != nil {
		t.Fatalf("Classify failed: %v", err)
	}
	if res.ContentQuality != "deep_analysis" || res.DiscussionTone != "toxic" {
		t.Fatalf("unexpected rich classify output: %+v", res)
	}

	vRes, err := worker.ClassifyVision(context.Background(), AnalysisJob{
		VisitID:     43,
		Platform:    "Reddit",
		Source:      "r/economics",
		Title:       "Wild chart",
		ImageBase64: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==",
	})
	if err != nil {
		t.Fatalf("ClassifyVision failed: %v", err)
	}
	if vRes.ImageCaption == "" || vRes.Category != "finance" {
		t.Fatalf("unexpected vision output: %+v", vRes)
	}

	gotVec, err := worker.Embed(context.Background(), "Local LLM inference")
	if err != nil || len(gotVec) != 768 {
		t.Fatalf("Embed failed: len=%d err=%v", len(gotVec), err)
	}
}
