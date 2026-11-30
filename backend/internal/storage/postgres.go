package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"nexusdiet-proxy/internal/classifier"
	"nexusdiet-proxy/internal/parser"
)

const storyClusterSimilarityThreshold = 0.82

type Store struct {
	pool *pgxpool.Pool
}

// Visit represents a single media-diet entry returned to the dashboard.
type Visit struct {
	ID             int64   `json:"id"`
	VisitKey       string  `json:"visit_key,omitempty"`
	Title          string  `json:"title"`
	URL            string  `json:"url"`
	Timestamp      string  `json:"timestamp"`
	Platform       string  `json:"platform"`
	Medium         string  `json:"medium"`
	Depth          string  `json:"depth"`
	Source         string  `json:"source"`
	PrimarySubject string  `json:"primary_subject"`
	Category       string  `json:"category"`
	Tone           string  `json:"tone"`
	DiscussionTone string  `json:"discussion_tone"`
	ContentQuality string  `json:"content_quality"`
	Lean           string  `json:"lean"`
	NutritionScore int     `json:"nutrition_score"`
	ImageCaption   string  `json:"image_caption,omitempty"`
	StoryClusterID int64   `json:"story_cluster_id,omitempty"`
	NoveltyScore   float32 `json:"novelty_score"`
	Seconds        int     `json:"seconds"`
	ScrollDepth    int     `json:"scroll_depth"`
	WordCount      int     `json:"word_count"`
	AnalysisStatus string  `json:"analysis_status"`
}

// StoryCluster summarizes a group of semantically related visits linked via pgvector.
type StoryCluster struct {
	ClusterID    int64    `json:"cluster_id"`
	Subject      string   `json:"subject"`
	Category     string   `json:"category"`
	VisitCount   int      `json:"visit_count"`
	TotalSeconds int      `json:"total_seconds"`
	Platforms    []string `json:"platforms"`
	Sources      []string `json:"sources"`
	Leans        []string `json:"leans"`
	DominantTone string   `json:"dominant_tone"`
	AvgNovelty   float32  `json:"avg_novelty"`
}

// PendingVisit holds fields needed to resume GPU analysis after a server restart.
type PendingVisit struct {
	ID             int64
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
	Lean           string
}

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

func (s *Store) Close() { s.pool.Close() }

// UpsertVisit inserts a new visit/card or updates engagement + discussion text on an existing visit_key.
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
		var existingID int64
		err := s.pool.QueryRow(ctx, `
			UPDATE visits
			SET dwell_seconds   = GREATEST(dwell_seconds, $2),
			    scroll_depth    = GREATEST(scroll_depth, $3),
			    depth           = CASE WHEN GREATEST(dwell_seconds, $2) >= 10 OR depth = 'deep' OR $4 = 'deep' THEN 'deep' ELSE 'skim' END,
			    title           = COALESCE(NULLIF($5, ''), title),
			    source          = CASE WHEN $6 <> '' THEN $6 ELSE source END,
			    snippet         = CASE WHEN LENGTH($7) > LENGTH(COALESCE(snippet, '')) THEN $7 ELSE snippet END,
			    content         = CASE WHEN LENGTH($8) > LENGTH(COALESCE(content, '')) THEN $8 ELSE content END,
			    discussion_text = CASE WHEN LENGTH($9) > LENGTH(discussion_text) THEN $9 ELSE discussion_text END,
			    word_count      = GREATEST(word_count, $10),
			    updated_at      = NOW()
			WHERE visit_key = $1
			RETURNING id
		`,
			visitKey,
			result.DwellSeconds,
			result.ScrollDepth,
			result.Depth,
			result.Title,
			result.Source,
			result.ContentSnippet,
			result.ContentClean,
			result.DiscussionText,
			result.WordCount,
		).Scan(&existingID)
		if err == nil {
			return existingID, false, nil
		}
	}

	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO visits (
			visit_key, url, title, byline, snippet, content, discussion_text,
			word_count, site_name, published_at, platform, medium, depth, source,
			primary_subject, category, tone, discussion_tone, content_quality,
			lean, nutrition_score, dwell_seconds, scroll_depth, analysis_status
		)
		VALUES (
			$1, $2, $3, $4, $5, $6, $7,
			$8, $9, $10, $11, $12, $13, $14,
			$15, $16, $17, $18, $19,
			$20, $21, $22, $23, $24
		)
		RETURNING id
	`,
		visitKey,
		url,
		result.Title,
		result.Byline,
		result.ContentSnippet,
		result.ContentClean,
		result.DiscussionText,
		result.WordCount,
		result.SiteName,
		publishedAt,
		result.Platform,
		result.Medium,
		result.Depth,
		result.Source,
		result.PrimarySubject,
		category,
		result.Tone,
		result.DiscussionTone,
		result.ContentQuality,
		result.Lean,
		result.NutritionScore,
		result.DwellSeconds,
		result.ScrollDepth,
		analysisStatus,
	).Scan(&id)
	if err != nil {
		return 0, false, fmt.Errorf("UpsertVisit failed for %s: %w", url, err)
	}
	return id, true, nil
}

// UpdateVisitRichAnalysis saves the multi-dimensional GPU LLM output onto the visit row.
func (s *Store) UpdateVisitRichAnalysis(ctx context.Context, visitID int64, upd classifier.RichAnalysisUpdate) error {
	if upd.Status == "fallback" {
		_, err := s.pool.Exec(ctx, `UPDATE visits SET analysis_status = 'fallback', updated_at = NOW() WHERE id = $1`, visitID)
		return err
	}

	_, err := s.pool.Exec(ctx, `
		UPDATE visits
		SET category        = COALESCE(NULLIF($2, ''), category),
		    primary_subject = COALESCE(NULLIF($3, ''), primary_subject),
		    tone            = COALESCE(NULLIF($4, ''), tone),
		    discussion_tone = COALESCE(NULLIF($5, ''), discussion_tone),
		    content_quality = COALESCE(NULLIF($6, ''), content_quality),
		    lean            = COALESCE(NULLIF($7, ''), lean),
		    image_caption   = CASE WHEN $8 <> '' THEN $8 ELSE image_caption END,
		    nutrition_score = CASE WHEN $9 > 0 THEN $9 ELSE nutrition_score END,
		    analysis_status = $10,
		    updated_at      = NOW()
		WHERE id = $1
	`,
		visitID,
		upd.Category,
		upd.PrimarySubject,
		upd.Tone,
		upd.DiscussionTone,
		upd.ContentQuality,
		upd.Lean,
		upd.ImageCaption,
		upd.NutritionScore,
		upd.Status,
	)
	return err
}

// ClusterAndStoreEmbedding writes the 768-dim pgvector embedding, links semantically matching
// visits into story clusters, computes 48h novelty, and refines nutrition_score for duplicate loops.
func (s *Store) ClusterAndStoreEmbedding(
	ctx context.Context,
	visitID int64,
	vec []float32,
	quality, depth, tone, discTone string,
	dwellSec int,
) error {
	if len(vec) != 768 {
		return fmt.Errorf("expected 768-dim vector, got %d", len(vec))
	}
	vecLiteral, err := formatVectorLiteral(vec)
	if err != nil {
		return err
	}

	// Find closest semantic match over the past 7 days for story clustering,
	// and max similarity over the past 48h for diminishing-returns novelty scoring.
	var (
		neighborID      *int64
		neighborCluster *int64
		sim7d           *float64
		sim48h          *float64
	)

	err = s.pool.QueryRow(ctx, `
		WITH nearest_7d AS (
			SELECT id, story_cluster_id, (1.0 - (embedding <=> $2::vector)) AS sim
			FROM visits
			WHERE id <> $1
			  AND embedding IS NOT NULL
			  AND captured_at >= NOW() - INTERVAL '7 days'
			ORDER BY embedding <=> $2::vector
			LIMIT 1
		),
		nearest_48h AS (
			SELECT MAX(1.0 - (embedding <=> $2::vector)) AS max_sim
			FROM visits
			WHERE id <> $1
			  AND embedding IS NOT NULL
			  AND captured_at >= NOW() - INTERVAL '48 hours'
		)
		SELECT n7.id, n7.story_cluster_id, n7.sim, n48.max_sim
		FROM (SELECT 1) dummy
		LEFT JOIN nearest_7d n7 ON TRUE
		LEFT JOIN nearest_48h n48 ON TRUE
	`, visitID, vecLiteral).Scan(&neighborID, &neighborCluster, &sim7d, &sim48h)
	if err != nil {
		return fmt.Errorf("pgvector similarity query: %w", err)
	}

	clusterID := visitID
	if neighborID != nil && sim7d != nil && *sim7d >= storyClusterSimilarityThreshold {
		if neighborCluster != nil && *neighborCluster > 0 {
			clusterID = *neighborCluster
		} else {
			clusterID = *neighborID
			_, _ = s.pool.Exec(ctx, `UPDATE visits SET story_cluster_id = $1 WHERE id = $1 AND story_cluster_id IS NULL`, clusterID)
		}
	}

	novelty := float32(1.0)
	if sim48h != nil && *sim48h > 0 {
		n := 1.0 - *sim48h
		if n < 0 {
			n = 0
		} else if n > 1 {
			n = 1
		}
		novelty = float32(n)
	}

	adjustedNutrition := classifier.ComputeNutritionScore(quality, depth, tone, discTone, dwellSec, novelty)

	_, err = s.pool.Exec(ctx, `
		UPDATE visits
		SET embedding        = $2::vector,
		    story_cluster_id = $3,
		    novelty_score    = $4,
		    nutrition_score  = $5,
		    updated_at       = NOW()
		WHERE id = $1
	`, visitID, vecLiteral, clusterID, novelty, adjustedNutrition)
	return err
}

func formatVectorLiteral(vec []float32) (string, error) {
	var b strings.Builder
	b.Grow(len(vec) * 10)
	b.WriteByte('[')
	for i, v := range vec {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return "", fmt.Errorf("invalid float in embedding at %d", i)
		}
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(v), 'f', 6, 32))
	}
	b.WriteByte(']')
	return b.String(), nil
}

func (s *Store) GetPendingVisits(ctx context.Context, limit int) ([]PendingVisit, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, url, COALESCE(title, ''), source, platform, medium, depth,
		       dwell_seconds, word_count, COALESCE(snippet, ''), COALESCE(content, ''),
		       discussion_text, lean
		FROM visits
		WHERE analysis_status = 'pending'
		ORDER BY captured_at DESC
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []PendingVisit
	for rows.Next() {
		var p PendingVisit
		if err := rows.Scan(
			&p.ID, &p.URL, &p.Title, &p.Source, &p.Platform, &p.Medium, &p.Depth,
			&p.DwellSeconds, &p.WordCount, &p.Snippet, &p.Content, &p.DiscussionText, &p.Lean,
		); err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

func (s *Store) GetVisits(ctx context.Context, days int, limit int) ([]Visit, error) {
	if limit <= 0 || limit > 2000 {
		limit = 500
	}

	cols := `
		SELECT id, COALESCE(visit_key, ''), COALESCE(title, ''), url, captured_at,
		       platform, medium, depth, source, primary_subject, category,
		       tone, discussion_tone, content_quality, lean, nutrition_score,
		       image_caption, COALESCE(story_cluster_id, id), novelty_score,
		       dwell_seconds, scroll_depth, word_count, analysis_status
		FROM visits
	`

	var (
		query string
		args  []any
	)
	if days > 0 {
		query = cols + ` WHERE captured_at >= NOW() - ($1 * INTERVAL '1 day') ORDER BY captured_at DESC LIMIT $2`
		args = []any{days, limit}
	} else {
		query = cols + ` ORDER BY captured_at DESC LIMIT $1`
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
			&v.Platform, &v.Medium, &v.Depth, &v.Source, &v.PrimarySubject, &v.Category,
			&v.Tone, &v.DiscussionTone, &v.ContentQuality, &v.Lean, &v.NutritionScore,
			&v.ImageCaption, &v.StoryClusterID, &v.NoveltyScore,
			&v.Seconds, &v.ScrollDepth, &v.WordCount, &v.AnalysisStatus,
		); err != nil {
			return nil, fmt.Errorf("failed to scan visit row: %w", err)
		}
		v.Timestamp = t.Format(time.RFC3339)
		visits = append(visits, v)
	}
	return visits, rows.Err()
}

// GetStoryClusters aggregates multi-item semantic story clusters in the requested window.
func (s *Store) GetStoryClusters(ctx context.Context, days int, limit int) ([]StoryCluster, error) {
	if limit <= 0 {
		limit = 12
	}

	where := "WHERE story_cluster_id IS NOT NULL"
	var args []any
	if days > 0 {
		where += " AND captured_at >= NOW() - ($1 * INTERVAL '1 day')"
		args = append(args, days, limit)
	} else {
		args = append(args, limit)
	}
	limitParam := fmt.Sprintf("$%d", len(args))

	query := fmt.Sprintf(`
		SELECT story_cluster_id,
		       (ARRAY_AGG(primary_subject ORDER BY dwell_seconds DESC, id ASC))[1] AS subject,
		       (ARRAY_AGG(category ORDER BY dwell_seconds DESC))[1] AS category,
		       COUNT(*)::int AS visit_count,
		       COALESCE(SUM(dwell_seconds), 0)::int AS total_seconds,
		       ARRAY_AGG(DISTINCT platform) AS platforms,
		       ARRAY_AGG(DISTINCT source) FILTER (WHERE source <> '') AS sources,
		       ARRAY_AGG(DISTINCT lean) FILTER (WHERE lean <> 'n/a') AS leans,
		       (ARRAY_AGG(tone ORDER BY dwell_seconds DESC))[1] AS dominant_tone,
		       COALESCE(AVG(novelty_score), 1.0)::real AS avg_novelty
		FROM visits
		%s
		GROUP BY story_cluster_id
		HAVING COUNT(*) >= 2
		ORDER BY SUM(dwell_seconds) DESC, COUNT(*) DESC
		LIMIT %s
	`, where, limitParam)

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	clusters := []StoryCluster{}
	for rows.Next() {
		var c StoryCluster
		if err := rows.Scan(
			&c.ClusterID, &c.Subject, &c.Category, &c.VisitCount, &c.TotalSeconds,
			&c.Platforms, &c.Sources, &c.Leans, &c.DominantTone, &c.AvgNovelty,
		); err != nil {
			return nil, err
		}
		if c.Platforms == nil {
			c.Platforms = []string{}
		}
		if c.Sources == nil {
			c.Sources = []string{}
		}
		if c.Leans == nil {
			c.Leans = []string{}
		}
		clusters = append(clusters, c)
	}
	return clusters, rows.Err()
}

// GetWindowSignature builds a cache key reflecting the latest state of classified visits in a window.
func (s *Store) GetWindowSignature(ctx context.Context, days int) (string, error) {
	var count int
	var latest *time.Time
	var err error
	if days > 0 {
		err = s.pool.QueryRow(ctx,
			`SELECT COUNT(*), MAX(updated_at) FROM visits WHERE captured_at >= NOW() - ($1 * INTERVAL '1 day')`,
			days,
		).Scan(&count, &latest)
	} else {
		err = s.pool.QueryRow(ctx, `SELECT COUNT(*), MAX(updated_at) FROM visits`).Scan(&count, &latest)
	}
	if err != nil {
		return "", err
	}
	ts := "none"
	if latest != nil {
		ts = latest.UTC().Format(time.RFC3339Nano)
	}
	return fmt.Sprintf("n=%d:t=%s", count, ts), nil
}

func (s *Store) GetCachedInsights(ctx context.Context, days int, expectedSig string) ([]classifier.InsightCard, bool) {
	var sig string
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT visit_signature, insights_json FROM ai_insights_cache WHERE days = $1`, days).Scan(&sig, &raw)
	if err != nil || sig != expectedSig {
		return nil, false
	}
	var cards []classifier.InsightCard
	if err := json.Unmarshal(raw, &cards); err != nil || len(cards) == 0 {
		return nil, false
	}
	return cards, true
}

func (s *Store) SaveCachedInsights(ctx context.Context, days int, sig string, cards []classifier.InsightCard) error {
	raw, err := json.Marshal(cards)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO ai_insights_cache (days, visit_signature, insights_json, generated_at)
		VALUES ($1, $2, $3::jsonb, NOW())
		ON CONFLICT (days) DO UPDATE
		SET visit_signature = EXCLUDED.visit_signature,
		    insights_json   = EXCLUDED.insights_json,
		    generated_at    = NOW()
	`, days, sig, string(raw))
	return err
}

func (s *Store) GetTotalVisits(ctx context.Context) (int, error) {
	var count int
	err := s.pool.QueryRow(ctx, "SELECT COUNT(*) FROM visits").Scan(&count)
	return count, err
}

func (s *Store) InsertMobileSnippet(ctx context.Context, deviceID, contextApp, summary, rawText string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO mobile_snippets (device_id, context_app, summary, raw_text)
		VALUES ($1, $2, $3, $4)
	`, deviceID, contextApp, summary, rawText)
	return err
}
