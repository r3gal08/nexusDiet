# Nexus Diet - Information Dashboard Architecture

Self-hosted personal **information diet** tracker. Rather than measuring only raw screen time, Nexus Diet captures *what* you consume—topics, emotional tone, ideological perspective, platform, dwell time, and time-of-day patterns—entirely on your own infrastructure.

## 1. Architecture Overview

```mermaid
graph TD
    Ext["Browser Extension (Readability + Dwell/SPA Tracker)"] -- "HTTPS + Bearer Token (POST /ingest)" --> Caddy["Caddy (Reverse Proxy + TLS)"]
    ReactApp["Unified React Dashboard (Live + Sample Data)"] -- "HTTPS + Bearer Token (GET /api/visits)" --> Caddy
    Caddy -- "HTTP (:3000)" --> Tracker["Go Tracker Service"]
    Tracker -- "SQL (pgxpool)" --> DB["PostgreSQL"]
    Tracker -- "Async Worker Pool (/api/chat)" --> Ollama["Local Ollama LLM"]

    subgraph "Docker Environment"
        Tracker
        DB
        Ollama
    end
```

### Key Design Decisions
1. **Client-Side Extraction & Engagement Tracking ([extension/src/content/content.js](extension/src/content/content.js)):**
   - Runs `@mozilla/readability` locally in the browser alongside platform-specific extractors for **YouTube**, **Reddit**, **X**, and **Instagram**. No raw HTML leaves the browser.
   - Tracks **active foreground dwell time** (pausing when hidden or idle, staying active while media plays), **max scroll depth**, and **SPA navigations** (`pushState` / `yt-navigate-finish`).
   - Sends a per-page-view `visitKey` so periodic dwell updates upsert cleanly into PostgreSQL instead of duplicating rows.
2. **Fast Heuristic + Async Local Ollama Classification ([backend/internal/classifier/](backend/internal/classifier/)):**
   - `POST /ingest` stores visits immediately with a fast lexical fallback and returns `202 Accepted`.
   - A background Go worker pool sends new visits to local **Ollama** (`OLLAMA_URL`, default model `qwen2.5:3b`) in JSON mode to extract `category`, `primary_subject`, `tone`, and `lean` (grounded with a curated domain-lean table for known news publishers).
3. **Self-Hosted Security ([backend/internal/api/middleware.go](backend/internal/api/middleware.go)):**
   - Setting `API_KEY` in `backend/.env` enforces `Authorization: Bearer <token>` (or `X-API-Key`) on all ingestion and read endpoints, with request body size limits (`http.MaxBytesReader`) and graceful shutdown on `SIGINT`/`SIGTERM`.

## 2. Environment Configuration (`backend/.env`)

```env
POSTGRES_USER=nexus
POSTGRES_PASSWORD=change_me
POSTGRES_DB=nexusdiet
DATABASE_URL=postgres://nexus:change_me@db:5432/nexusdiet

# GPU Ollama models (12GB VRAM friendly: text + multimodal vision + pgvector embeddings)
OLLAMA_URL=http://ollama:11434
OLLAMA_MODEL=qwen2.5:7b
OLLAMA_VISION_MODEL=qwen2.5vl:7b
OLLAMA_EMBED_MODEL=nomic-embed-text

# Optional (recommended when exposed via Caddy/DuckDNS): protects /ingest and /api/visits
API_KEY=generate-a-long-random-secret
```

Pull the three GPU models once inside the Ollama container:
```bash
podman exec -it ollama ollama pull qwen2.5:7b
podman exec -it ollama ollama pull qwen2.5vl:7b
podman exec -it ollama ollama pull nomic-embed-text
```

## 3. Data Schema (`visits` table)

Initialized via [schema.sql](backend/db/schema.sql):

| Field | Type | Description |
| :--- | :--- | :--- |
| **`id`** | `SERIAL` | Primary key. |
| **`visit_key`** | `TEXT` (unique) | Per-page-view UUID for clean dwell-time upserts. |
| **`url`**, **`title`**, **`byline`**, **`snippet`**, **`content`** | `TEXT` | Clean extracted article/video/post text and metadata. |
| **`platform`**, **`medium`**, **`source`** | `TEXT` | e.g., `Web`/`YouTube`/`Reddit`, `article`/`video`/`forum`, publisher or `r/subreddit`. |
| **`primary_subject`** | `TEXT` | Canonical 3–6 word topic/story name. |
| **`category`** | `TEXT` | `tech`, `news`, `finance`, `climate`, `science`, `lifestyle`, `entertainment`, `sports`, `history`, `uncategorized`. |
| **`tone`** | `TEXT` | `positive`, `neutral`, or `negative`. |
| **`lean`** | `TEXT` | `left`, `center`, `right`, or `n/a`. |
| **`dwell_seconds`**, **`scroll_depth`** | `INTEGER` | Active viewing duration and max scroll percentage (0–100). |
| **`analysis_status`** | `TEXT` | `pending`, `completed`, `fallback`, or `failed`. |
| **`captured_at`**, **`updated_at`** | `TIMESTAMPTZ` | Creation and latest engagement update timestamps (UTC). |
