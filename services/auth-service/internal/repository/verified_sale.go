package repository

import (
	"context"
	"fmt"
	"time"
)

// RecordVerifiedSale notes that buyerID has confirmed buying from sellerID. The DISTINCT
// rule is the ON CONFLICT clause: the PRIMARY KEY (seller_id, buyer_id) makes five sales
// to one person ONE sale, so a redelivery is a silent no-op, and DO NOTHING (not
// DO UPDATE) keeps the FIRST listing_id and confirmed_at, so the audit trail cannot move.
func (r *PostgresRepository) RecordVerifiedSale(ctx context.Context, sellerID, buyerID, listingID string, confirmedAt time.Time) error {
	_, err := r.pool.Exec(ctx,
		`INSERT INTO verified_sales (seller_id, buyer_id, listing_id, confirmed_at)
		 VALUES ($1, $2, $3, $4)
		 ON CONFLICT (seller_id, buyer_id) DO NOTHING`,
		sellerID, buyerID, listingID, confirmedAt,
	)
	if err != nil {
		return fmt.Errorf("record verified sale: %w", err)
	}
	return nil
}

// VerifiedSaleCount returns how many distinct buyers have confirmed a sale with sellerID — 0
// when there are none, which is what the public seller card publishes as verified_sales. The
// primary key's leading column serves it, so no extra index or cache is needed.
func (r *PostgresRepository) VerifiedSaleCount(ctx context.Context, sellerID string) (int, error) {
	var n int
	if err := r.pool.QueryRow(ctx,
		`SELECT count(*) FROM verified_sales WHERE seller_id = $1`, sellerID,
	).Scan(&n); err != nil {
		return 0, fmt.Errorf("verified sale count: %w", err)
	}
	return n, nil
}
