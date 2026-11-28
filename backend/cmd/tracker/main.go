package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"nexusdiet-proxy/internal/api"
	"nexusdiet-proxy/internal/classifier"
	"nexusdiet-proxy/internal/storage"
)

func main() {
	// 1. Connect to PostgreSQL
	dbConnStr := os.Getenv("DATABASE_URL")
	if dbConnStr == "" {
		dbConnStr = "postgres://nexus:nexus@localhost:5433/nexusdiet"
	}

	store, err := storage.NewStore(dbConnStr)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}
	defer store.Close()

	log.Println("Connected to PostgreSQL")

	// 2. Start optional async Ollama classifier worker
	ollamaURL := os.Getenv("OLLAMA_URL")
	ollamaModel := os.Getenv("OLLAMA_MODEL")
	workerCtx, cancelWorker := context.WithCancel(context.Background())
	defer cancelWorker()

	ollamaWorker := classifier.NewOllamaWorker(ollamaURL, ollamaModel, store)
	ollamaWorker.Start(workerCtx, 2)

	// Re-enqueue any pending visits left from before a restart
	if ollamaWorker.Enabled() {
		if pending, err := store.GetPendingVisits(context.Background(), 100); err != nil {
			log.Printf("[Startup] Failed to load pending visits: %v", err)
		} else if len(pending) > 0 {
			log.Printf("[Startup] Re-enqueueing %d pending visit(s) for Ollama analysis", len(pending))
			for _, p := range pending {
				ollamaWorker.Enqueue(classifier.AnalysisJob{
					VisitID:   p.ID,
					URL:       p.URL,
					Title:     p.Title,
					Source:    p.Source,
					Platform:  p.Platform,
					Snippet:   p.Snippet,
					Content:   p.Content,
					KnownLean: p.Lean,
				})
			}
		}
	}

	// 3. Configure API key auth (enabled whenever API_KEY is set)
	apiKey := os.Getenv("API_KEY")
	if apiKey == "" {
		log.Println("[Security] WARNING: API_KEY is not set; endpoints are unauthenticated")
	} else {
		log.Println("[Security] API_KEY authentication enabled")
	}

	// 4. Register routes with CORS and optional API key middleware
	ingestHandler := api.NewIngestionHandler(store, ollamaWorker)
	dashHandler := api.NewDashboardHandler(store, ollamaWorker)
	mobileHandler := api.NewMobileHandler(store)

	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", dashHandler.GetHealth)
	mux.HandleFunc("/ingest", api.RequireAPIKey(apiKey, ingestHandler.Post))
	mux.HandleFunc("/api/ingest-frame", api.RequireAPIKey(apiKey, api.IngestFrame))
	mux.HandleFunc("/api/ingest-mobile", api.RequireAPIKey(apiKey, mobileHandler.Post))
	mux.HandleFunc("/api/visits", api.RequireAPIKey(apiKey, dashHandler.GetRecentVisits))

	port := os.Getenv("PORT")
	if port == "" {
		port = "3000"
	}

	server := &http.Server{
		Addr:              ":" + port,
		Handler:           api.WithCORS(mux),
		ReadHeaderTimeout: 10 * time.Second,
	}

	// 5. Graceful shutdown on SIGINT/SIGTERM
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		log.Printf("Nexus Tracker Server listening on :%s", port)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("Server failed: %v", err)
		}
	}()

	<-stop
	log.Println("Shutting down Nexus Tracker Server...")

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("HTTP shutdown error: %v", err)
	}

	cancelWorker()
	ollamaWorker.Wait()
	log.Println("Shutdown complete")
}
