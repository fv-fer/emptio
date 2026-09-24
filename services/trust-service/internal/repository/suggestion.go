package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/fv-fer/emptio/services/trust-service/internal/model"
	"github.com/jackc/pgx/v5"
)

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

// SuggestionSource answers "where did the suggestion for this photo come from?" for
// the accepted-counter. It reads the NEWEST row for the media, so a taxonomy change
// between suggesting and accepting still finds the answer the seller actually saw.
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
