-- nexusDiet Schema
-- Stores enriched web/media visits and mobile snippets for information diet analysis.

CREATE TABLE IF NOT EXISTS visits (
    id              SERIAL PRIMARY KEY,

    -- Client-generated per-page-view key so dwell-time updates upsert cleanly
    visit_key       TEXT UNIQUE,

    -- Source URL and page metadata
    url             TEXT NOT NULL,
    title           TEXT,
    byline          TEXT,
    snippet         TEXT,
    content         TEXT,
    word_count      INTEGER NOT NULL DEFAULT 0,
    site_name       TEXT,
    published_at    TIMESTAMPTZ,

    -- Enriched information-diet dimensions (aligned with dashboard & Ollama classifier)
    platform        TEXT NOT NULL DEFAULT 'Web',
    medium          TEXT NOT NULL DEFAULT 'article',
    source          TEXT NOT NULL DEFAULT '',
    primary_subject TEXT NOT NULL DEFAULT '',
    category        TEXT NOT NULL DEFAULT 'uncategorized',
    tone            TEXT NOT NULL DEFAULT 'neutral',
    lean            TEXT NOT NULL DEFAULT 'n/a',

    -- Engagement metrics
    dwell_seconds   INTEGER NOT NULL DEFAULT 0,
    scroll_depth    INTEGER NOT NULL DEFAULT 0,

    -- Async LLM analysis status: pending | completed | fallback | failed
    analysis_status TEXT NOT NULL DEFAULT 'pending',

    captured_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_visits_captured_at ON visits(captured_at DESC);
CREATE INDEX IF NOT EXISTS idx_visits_url ON visits(url);
CREATE INDEX IF NOT EXISTS idx_visits_analysis_status ON visits(analysis_status);

-- App Assist payload
CREATE TABLE IF NOT EXISTS mobile_snippets (
    id          SERIAL PRIMARY KEY,
    device_id   TEXT NOT NULL,
    context_app TEXT NOT NULL,
    summary     TEXT,
    raw_text    TEXT,
    captured_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
