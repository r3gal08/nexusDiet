-- nexusDiet GPU-First Schema (PostgreSQL 17 + pgvector)
-- Stores per-item & per-card media consumption, nutritional quality, multimodal captions,
-- and 768-dim embeddings for cross-platform story clustering & novelty scoring.

CREATE EXTENSION IF NOT EXISTS vector;

CREATE TABLE IF NOT EXISTS visits (
    id               SERIAL PRIMARY KEY,

    -- Client-generated per-item/per-card key so dwell updates upsert cleanly
    visit_key        TEXT UNIQUE,

    -- Source URL and extracted content
    url              TEXT NOT NULL,
    title            TEXT,
    byline           TEXT,
    snippet          TEXT,
    content          TEXT,
    discussion_text  TEXT NOT NULL DEFAULT '',
    image_caption    TEXT NOT NULL DEFAULT '',
    word_count       INTEGER NOT NULL DEFAULT 0,
    site_name        TEXT,
    published_at     TIMESTAMPTZ,

    -- Information-diet dimensions
    platform         TEXT NOT NULL DEFAULT 'Web',
    medium           TEXT NOT NULL DEFAULT 'article',
    depth            TEXT NOT NULL DEFAULT 'deep',      -- skim (3-9s) | deep (>=10s or full page)
    source           TEXT NOT NULL DEFAULT '',
    primary_subject  TEXT NOT NULL DEFAULT '',
    category         TEXT NOT NULL DEFAULT 'uncategorized',
    tone             TEXT NOT NULL DEFAULT 'neutral',   -- positive | neutral | negative
    discussion_tone  TEXT NOT NULL DEFAULT 'n/a',       -- positive | neutral | negative | toxic | n/a
    content_quality  TEXT NOT NULL DEFAULT 'reporting', -- deep_analysis | reporting | tutorial | discussion | opinion | entertainment | meme | clickbait | rage_bait
    lean             TEXT NOT NULL DEFAULT 'n/a',       -- left | center | right | n/a
    nutrition_score  INTEGER NOT NULL DEFAULT 5,        -- 1 (junk/rage-bait) to 10 (deep constructive learning)

    -- Semantic clustering & diminishing-returns tracking (nomic-embed-text = 768 dims)
    embedding        vector(768),
    story_cluster_id INTEGER,
    novelty_score    REAL NOT NULL DEFAULT 1.0,         -- 0.0 (duplicate re-read) to 1.0 (brand new topic)

    -- Engagement metrics
    dwell_seconds    INTEGER NOT NULL DEFAULT 0,
    scroll_depth     INTEGER NOT NULL DEFAULT 0,

    -- Async GPU pipeline status: pending | completed | fallback | failed
    analysis_status  TEXT NOT NULL DEFAULT 'pending',

    captured_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_visits_captured_at ON visits(captured_at DESC);
CREATE INDEX IF NOT EXISTS idx_visits_url ON visits(url);
CREATE INDEX IF NOT EXISTS idx_visits_analysis_status ON visits(analysis_status);
CREATE INDEX IF NOT EXISTS idx_visits_story_cluster ON visits(story_cluster_id);
CREATE INDEX IF NOT EXISTS idx_visits_embedding_hnsw ON visits USING hnsw (embedding vector_cosine_ops);

-- Cached LLM narrative coaching insights keyed by time-window days
CREATE TABLE IF NOT EXISTS ai_insights_cache (
    days            INTEGER PRIMARY KEY,
    visit_signature TEXT NOT NULL,
    insights_json   JSONB NOT NULL,
    generated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Mobile Assist payload
CREATE TABLE IF NOT EXISTS mobile_snippets (
    id          SERIAL PRIMARY KEY,
    device_id   TEXT NOT NULL,
    context_app TEXT NOT NULL,
    summary     TEXT,
    raw_text    TEXT,
    captured_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
