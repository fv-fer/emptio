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
