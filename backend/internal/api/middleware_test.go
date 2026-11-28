package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequireAPIKey(t *testing.T) {
	okHandler := func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}

	t.Run("no key configured allows request", func(t *testing.T) {
		h := RequireAPIKey("", okHandler)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/visits", nil)
		h(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
	})

	t.Run("missing or wrong key rejected", func(t *testing.T) {
		h := RequireAPIKey("super-secret-token", okHandler)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/visits", nil)
		h(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", rec.Code)
		}

		rec2 := httptest.NewRecorder()
		req2 := httptest.NewRequest(http.MethodGet, "/api/visits", nil)
		req2.Header.Set("Authorization", "Bearer wrong-token")
		h(rec2, req2)
		if rec2.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 for wrong token, got %d", rec2.Code)
		}
	})

	t.Run("valid bearer or X-API-Key accepted", func(t *testing.T) {
		h := RequireAPIKey("super-secret-token", okHandler)

		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/visits", nil)
		req.Header.Set("Authorization", "Bearer super-secret-token")
		h(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 for bearer token, got %d", rec.Code)
		}

		rec2 := httptest.NewRecorder()
		req2 := httptest.NewRequest(http.MethodPost, "/ingest", nil)
		req2.Header.Set("X-API-Key", "super-secret-token")
		h(rec2, req2)
		if rec2.Code != http.StatusOK {
			t.Fatalf("expected 200 for X-API-Key, got %d", rec2.Code)
		}
	})

	t.Run("CORS preflight bypasses auth", func(t *testing.T) {
		h := WithCORS(http.HandlerFunc(RequireAPIKey("super-secret-token", okHandler)))
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodOptions, "/ingest", nil)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("expected 204 for OPTIONS, got %d", rec.Code)
		}
		if got := rec.Header().Get("Access-Control-Allow-Headers"); got == "" {
			t.Fatalf("expected Access-Control-Allow-Headers to be set")
		}
	})
}
