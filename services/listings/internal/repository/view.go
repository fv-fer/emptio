package repository

import (
	"context"
	"fmt"
)

// RecordView counts a listing view at most once per person: the listing_views
// row is inserted once and the counter is bumped only when that insert lands, so
// repeat visits never inflate it. Returns whether this was a first view.
func (r *PostgresRepository) RecordView(ctx context.Context, listingID, userID string) (bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin view: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx,
		`INSERT INTO listing_views (listing_id, user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
		listingID, userID)
	if err != nil {
		return false, fmt.Errorf("record listing view: %w", err)
	}
	if tag.RowsAffected() == 0 {
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("commit view: %w", err)
		}
		return false, nil // repeat viewer — counter untouched
	}
	if _, err := tx.Exec(ctx, `UPDATE listings SET views = views + 1 WHERE id = $1`, listingID); err != nil {
		return false, fmt.Errorf("increment listing views: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit view: %w", err)
	}
	return true, nil
}
