package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/trust-service/internal/model"
	"github.com/jackc/pgx/v5"
)

// RecordListing inserts a seen listing and refreshes the category median in
// one transaction. Re-delivery of the same listing id skips the seen-row
// insert (ON CONFLICT DO NOTHING), so stats are never double-counted; the
// median recomputes over the same rows and stays stable.
func (r *PostgresRepository) RecordListing(ctx context.Context, l model.Listing) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		INSERT INTO seen_listings (id, category_id, price_cents, seller_id, created_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (id) DO NOTHING`,
		l.ID, l.CategoryID, l.PriceCents, l.SellerID, l.CreatedAt); err != nil {
		return fmt.Errorf("insert seen listing: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO category_stats (category_id, median_price_cents, sample_count)
		SELECT category_id,
		       COALESCE(percentile_cont(0.5) WITHIN GROUP (ORDER BY price_cents), 0)::bigint,
		       COUNT(*)
		FROM seen_listings
		WHERE category_id = $1
		GROUP BY category_id
		ON CONFLICT (category_id) DO UPDATE SET
			median_price_cents = EXCLUDED.median_price_cents,
			sample_count = EXCLUDED.sample_count`,
		l.CategoryID); err != nil {
		return fmt.Errorf("refresh category stats: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// CategoryMedian returns the stored median price and sample count for a
// category (0, 0 when no sample exists yet).
func (r *PostgresRepository) CategoryMedian(ctx context.Context, categoryID string) (int64, int, error) {
	var (
		median int64
		count  int
	)
	err := r.pool.QueryRow(ctx,
		`SELECT median_price_cents, sample_count FROM category_stats WHERE category_id = $1`,
		categoryID).Scan(&median, &count)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, fmt.Errorf("category median: %w", err)
	}
	return median, count, nil
}

// SellerHourlyCount counts listings a seller posted in the last hour
// (including the current one).
func (r *PostgresRepository) SellerHourlyCount(ctx context.Context, sellerID string) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM seen_listings WHERE seller_id = $1 AND created_at > now() - interval '1 hour'`,
		sellerID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("seller hourly count: %w", err)
	}
	return n, nil
}

// UpsertScore stores the latest score for a listing.
func (r *PostgresRepository) UpsertScore(ctx context.Context, s model.Score) error {
	reasons, err := json.Marshal(s.Reasons)
	if err != nil {
		return fmt.Errorf("marshal reasons: %w", err)
	}
	if reasons == nil {
		reasons = []byte("[]")
	}
	_, err = r.pool.Exec(ctx, `
		INSERT INTO scores (listing_id, score, reasons, suggested_category, confidence, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (listing_id) DO UPDATE SET
			score = EXCLUDED.score,
			reasons = EXCLUDED.reasons,
			suggested_category = EXCLUDED.suggested_category,
			confidence = EXCLUDED.confidence,
			created_at = EXCLUDED.created_at`,
		s.ListingID, s.Score, reasons, s.SuggestedCategory, s.Confidence, s.CreatedAt)
	if err != nil {
		return fmt.Errorf("upsert score: %w", err)
	}
	return nil
}

// GetScore returns the stored score for a listing, or ErrNotFound.
func (r *PostgresRepository) GetScore(ctx context.Context, listingID string) (*model.Score, error) {
	var (
		s       model.Score
		reasons []byte
	)
	err := r.pool.QueryRow(ctx, `
		SELECT listing_id, score, reasons, suggested_category, confidence, created_at
		FROM scores WHERE listing_id = $1`,
		listingID).Scan(&s.ListingID, &s.Score, &reasons, &s.SuggestedCategory, &s.Confidence, &s.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, sharederrors.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get score: %w", err)
	}
	if err := json.Unmarshal(reasons, &s.Reasons); err != nil {
		return nil, fmt.Errorf("unmarshal reasons: %w", err)
	}
	return &s, nil
}

// CacheSuggestion stores one answer for (media, taxonomy version).
func (r *PostgresRepository) CacheSuggestion(ctx context.Context, c model.SuggestionCache, alternatives []model.Alternative) error {
	blob, err := json.Marshal(alternatives)
	if err != nil {
		return fmt.Errorf("marshal alternatives: %w", err)
	}
	if blob == nil {
		blob = []byte("[]")
	}
	_, err = r.pool.Exec(ctx, `
		INSERT INTO category_suggestion_cache
			(media_id, taxonomy_version, category_id, confidence, source, model, alternatives, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NOW())
		ON CONFLICT (media_id, taxonomy_version) DO UPDATE SET
			category_id = EXCLUDED.category_id,
			confidence = EXCLUDED.confidence,
			source = EXCLUDED.source,
			model = EXCLUDED.model,
			alternatives = EXCLUDED.alternatives,
			created_at = NOW()`,
		c.MediaID, c.TaxonomyVersion, c.CategoryID, c.Confidence, c.Source, c.Model, blob)
	if err != nil {
		return fmt.Errorf("cache suggestion: %w", err)
	}
	return nil
}

// CachedSuggestion returns a stored answer for (media, taxonomy version), or
// nil when there is none — which is the common case, not an error.
func (r *PostgresRepository) CachedSuggestion(ctx context.Context, mediaID, version string) (*model.Suggestion, error) {
	var (
		s            model.Suggestion
		confidence   float64
		alternatives []byte
	)
	err := r.pool.QueryRow(ctx, `
		SELECT category_id, confidence, source, model, alternatives
		FROM category_suggestion_cache
		WHERE media_id = $1 AND taxonomy_version = $2`, mediaID, version).
		Scan(&s.CategoryID, &confidence, &s.Source, &s.Model, &alternatives)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cached suggestion: %w", err)
	}
	s.ID = mediaID
	s.Confidence = confidence
	if len(alternatives) > 0 {
		_ = json.Unmarshal(alternatives, &s.Alternatives)
	}
	return &s, nil
}

// SuggestionSource answers "where did the suggestion for this photo come
// from?" for the accepted-counter. It reads the newest row for the media, so a
// taxonomy change between suggesting and accepting still finds the answer the
// seller actually saw.
func (r *PostgresRepository) SuggestionSource(ctx context.Context, mediaID string) (string, error) {
	var source string
	err := r.pool.QueryRow(ctx, `
		SELECT source FROM category_suggestion_cache
		WHERE media_id = $1 ORDER BY created_at DESC LIMIT 1`, mediaID).Scan(&source)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("suggestion source: %w", err)
	}
	return source, nil
}
