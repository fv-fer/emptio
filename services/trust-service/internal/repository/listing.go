package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/fv-fer/emptio/services/trust-service/internal/model"
	"github.com/jackc/pgx/v5"
)

// RecordListing inserts a seen listing and refreshes the category median in one
// transaction. Re-delivery of the same listing id skips the seen-row insert, so stats
// are never double-counted and the median recomputes over the same rows, stable.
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
