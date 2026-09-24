package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/fv-fer/emptio/internal/pkg/idgen"
)

// RecordRemoval writes one manual take-down into the quota's ledger. It is
// written after the removal actually happened (the service re-reads the row to
// be sure), so a refused or raced removal never burns a slot.
func (r *PostgresRepository) RecordRemoval(ctx context.Context, sellerID, listingID string) error {
	_, err := r.pool.Exec(ctx,
		`INSERT INTO listing_removals (id, seller_id, listing_id, removed_at) VALUES ($1, $2, $3, NOW())`,
		idgen.NewID(), sellerID, listingID)
	if err != nil {
		return fmt.Errorf("record removal: %w", err)
	}
	return nil
}

// CountRemovalsSince counts a seller's manual take-downs inside the quota
// window.
func (r *PostgresRepository) CountRemovalsSince(ctx context.Context, sellerID string, since time.Time) (int, error) {
	var n int
	if err := r.pool.QueryRow(ctx,
		`SELECT count(*) FROM listing_removals WHERE seller_id = $1 AND removed_at >= $2`,
		sellerID, since).Scan(&n); err != nil {
		return 0, fmt.Errorf("count removals: %w", err)
	}
	return n, nil
}
