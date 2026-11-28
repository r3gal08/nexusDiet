package storage

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"nexusdiet-proxy/internal/parser"
)

// Store wraps a PostgreSQL connection pool.
type Store struct {
	pool *pgxpool.Pool
}

// Visit represents an enriched information-diet entry returned to the dashboard.
type Visit struct {
	ID             int64  `json:"id"`
	VisitKey       string `json:"visit_key,omitempty"`
	Title          string `json:"title"`
	URL            string `json:"url"`
	Timestamp      string `json:"timestamp"`
	Platform       string `json:"platform"`
	Medium         string `json:"medium"`
	Source         string `json:"source"`
	PrimarySubject string `json:"primary_subject"`
	Category       string `json:"category"`
	Tone           string `json:"tone"`
	Lean           string `json:"lean"`
	Seconds        int    `json:"seconds"`
	ScrollDepth    int    `json:"scroll_depth"`
	WordCount      int    `json:"word_count"`
	AnalysisStatus string `json:"analysis_status"`
}

// PendingVisit holds the minimal fields needed to run Ollama classification on a stored visit.
type PendingVisit struct {
	ID       int64
	URL      string
	Title    string
	Source   string
	Platform string
	Snippet  string
	Content  string
	Lean     string
}

// NewStore connects to PostgreSQL and verifies connectivity.
func NewStore(connStr string) (*Store, error) {
	pool, err := pgxpool.New(context.Background(), connStr)
	if err != nil {
		return nil, fmt.Errorf("failed to create connection pool: %w", err)
	}

	if err := pool.Ping(context.Background()); err != nil {
		pool.Close()
		return nil, fmt.Errorf("failed to connect to database: %w", err)
	}

	return &Store{pool: pool}, nil
}

// Close releases all connections in the pool.
func (s *Store) Close() {
	s.pool.Close()
}

// UpsertVisit inserts a new visit or updates engagement metrics (dwell_seconds, scroll_depth)
// when the same visit_key is sent again. Returns (visitID, isNew, error).
func (s *Store) UpsertVisit(ctx context.Context, url string, result *parser.ArticleResult, category, analysisStatus string) (int64, bool, error) {
	var publishedAt any
	if result.PublishedTime != "" {
		if parsed, err := time.Parse(time.RFC3339, result.PublishedTime); err == nil {
			publishedAt = parsed
		}
	}

	var visitKey any
	if result.VisitKey != "" {
		visitKey = result.VisitKey
	}

	if visitKey != nil {
		// Check if an existing visit with this visit_key already exists so we can update engagement cleanly
		var existingID int64
		err := s.pool.QueryRow(ctx, `
			UPDATE visits
			SET dwell_seconds = GREATEST(dwell_seconds, $2),
			    scroll_depth  = GREATEST(scroll_depth, $3),
			    title         = COALESCE(NULLIF($4, ''), title),
			    updated_at    = NOW()
			WHERE visit_key = $1
			RETURNING id
		`, visitKey, result.DwellSeconds, result.ScrollDepth, result.Title).Scan(&existingID)
		if err == nil {
			return existingID, false, nil
		}
	}

	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO visits (
			visit_key, url, title, byline, snippet, content, word_count, site_name,
			published_at, platform, medium, source, primary_subject, category, tone,
			lean, dwell_seconds, scroll_depth, analysis_status
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19)
		RETURNING id
	`,
		visitKey,
		url,
		result.Title,
		result.Byline,
		result.ContentSnippet,
		result.ContentClean,
		result.WordCount,
		result.SiteName,
		publishedAt,
		result.Platform,
		result.Medium,
		result.Source,
		result.PrimarySubject,
		category,
		result.Tone,
		result.Lean,
		result.DwellSeconds,
		result.ScrollDepth,
		analysisStatus,
	).Scan(&id)
	if err != nil {
		return 0, false, fmt.Errorf("UpsertVisit failed for %s: %w", url, err)
	}
	return id, true, nil
}

// UpdateVisitAnalysis updates a visit's LLM-derived classification fields.
// Empty string arguments preserve the existing column value.
func (s *Store) UpdateVisitAnalysis(ctx context.Context, visitID int64, category, primarySubject, tone, lean, status string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE visits
		SET category        = COALESCE(NULLIF($2, ''), category),
		    primary_subject = COALESCE(NULLIF($3, ''), primary_subject),
		    tone            = COALESCE(NULLIF($4, ''), tone),
		    lean            = COALESCE(NULLIF($5, ''), lean),
		    analysis_status = $6,
		    updated_at      = NOW()
		WHERE id = $1
	`, visitID, category, primarySubject, tone, lean, status)
	if err != nil {
		return fmt.Errorf("UpdateVisitAnalysis failed for id=%d: %w", visitID, err)
	}
	return nil
}

// GetPendingVisits returns visits awaiting Ollama analysis so restarts don't drop work.
func (s *Store) GetPendingVisits(ctx context.Context, limit int) ([]PendingVisit, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, url, COALESCE(title, ''), COALESCE(source, ''), COALESCE(platform, 'Web'),
		       COALESCE(snippet, ''), COALESCE(content, ''), COALESCE(lean, 'n/a')
		FROM visits
		WHERE analysis_status = 'pending'
		ORDER BY captured_at DESC
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to query pending visits: %w", err)
	}
	defer rows.Close()

	var list []PendingVisit
	for rows.Next() {
		var p PendingVisit
		if err := rows.Scan(&p.ID, &p.URL, &p.Title, &p.Source, &p.Platform, &p.Snippet, &p.Content, &p.Lean); err != nil {
			return nil, fmt.Errorf("failed to scan pending visit: %w", err)
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

// GetVisits fetches visits filtered by optional rolling window (days > 0) and limit.
func (s *Store) GetVisits(ctx context.Context, days int, limit int) ([]Visit, error) {
	if limit <= 0 || limit > 2000 {
		limit = 500
	}

	var (
		query string
		args  []any
	)

	if days > 0 {
		query = `
			SELECT id, COALESCE(visit_key, ''), COALESCE(title, ''), url, captured_at,
			       platform, medium, source, primary_subject, category, tone, lean,
			       dwell_seconds, scroll_depth, word_count, analysis_status
			FROM visits
			WHERE captured_at >= NOW() - ($1 * INTERVAL '1 day')
			ORDER BY captured_at DESC
			LIMIT $2
		`
		args = []any{days, limit}
	} else {
		query = `
			SELECT id, COALESCE(visit_key, ''), COALESCE(title, ''), url, captured_at,
			       platform, medium, source, primary_subject, category, tone, lean,
			       dwell_seconds, scroll_depth, word_count, analysis_status
			FROM visits
			ORDER BY captured_at DESC
			LIMIT $1
		`
		args = []any{limit}
	}

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query visits: %w", err)
	}
	defer rows.Close()

	visits := []Visit{}
	for rows.Next() {
		var v Visit
		var t time.Time
		if err := rows.Scan(
			&v.ID, &v.VisitKey, &v.Title, &v.URL, &t,
			&v.Platform, &v.Medium, &v.Source, &v.PrimarySubject,
			&v.Category, &v.Tone, &v.Lean,
			&v.Seconds, &v.ScrollDepth, &v.WordCount, &v.AnalysisStatus,
		); err != nil {
			return nil, fmt.Errorf("failed to scan visit row: %w", err)
		}
		v.Timestamp = t.Format(time.RFC3339)
		visits = append(visits, v)
	}

	if rows.Err() != nil {
		return nil, fmt.Errorf("row iteration error: %w", rows.Err())
	}

	return visits, nil
}

// GetTotalVisits returns the total count of rows in the visits table.
func (s *Store) GetTotalVisits(ctx context.Context) (int, error) {
	var count int
	err := s.pool.QueryRow(ctx, "SELECT COUNT(*) FROM visits").Scan(&count)
	return count, err
}

// InsertMobileSnippet inserts a new snippet from the Android app.
func (s *Store) InsertMobileSnippet(ctx context.Context, deviceID, contextApp, summary, rawText string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO mobile_snippets (device_id, context_app, summary, raw_text)
		VALUES ($1, $2, $3, $4)
	`, deviceID, contextApp, summary, rawText)
	if err != nil {
		return fmt.Errorf("InsertMobileSnippet failed for device %s: %w", deviceID, err)
	}
	return nil
}
