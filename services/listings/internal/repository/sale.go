package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/fv-fer/emptio/services/listings/internal/model"
)

// ConfirmSale records the named buyer's confirmation. It is guarded on the
// buyer's own id, on the listing being sold, and on the sale not having been
// confirmed already, so a double click is a no-op rather than a second event.
// Returns whether this call is what confirmed it.
func (r *PostgresRepository) ConfirmSale(ctx context.Context, listingID, buyerID string) (bool, error) {
	tag, err := r.pool.Exec(ctx,
		`UPDATE listings SET sale_confirmed_at = NOW(), updated_at = NOW()
		 WHERE id = $1 AND status = 'sold' AND sold_to_user_id = $2
		   AND sale_confirmed_at IS NULL`,
		listingID, buyerID)
	if err != nil {
		return false, fmt.Errorf("confirm sale: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// ConfirmedSalesSince lists the caller's confirmed sales, newest first. `since`
// is what makes the "confetti" poll cheap and repeatable: the client passes the
// newest confirmation it has already celebrated, and only genuinely new ones
// come back. A zero `since` returns everything the seller has ever confirmed.
func (r *PostgresRepository) ConfirmedSalesSince(ctx context.Context, sellerID string, since time.Time) ([]model.ConfirmedSale, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT id, title, sold_to_user_id, sale_confirmed_at
		   FROM listings
		  WHERE seller_id = $1 AND sale_confirmed_at IS NOT NULL AND sale_confirmed_at > $2
		  ORDER BY sale_confirmed_at DESC
		  LIMIT 50`, sellerID, since)
	if err != nil {
		return nil, fmt.Errorf("confirmed sales: %w", err)
	}
	defer rows.Close()

	var out []model.ConfirmedSale
	for rows.Next() {
		var s model.ConfirmedSale
		var buyer *string
		if err := rows.Scan(&s.ListingID, &s.Title, &buyer, &s.ConfirmedAt); err != nil {
			return nil, fmt.Errorf("scan confirmed sale: %w", err)
		}
		if buyer != nil {
			s.BuyerID = *buyer
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// RemoveStaleSold takes sold listings off the board once they have been sold for
// `after`. A sold ad has done its job: the grace window is over, the chat has settled,
// and leaving it in the working set forever is what makes the catalogue grow without
// bound. Removal is the state that also deletes the search document, so this is the one
// pass that keeps the INDEX from growing with finished ads.
//
// It writes nothing into listing_removals: that ledger rations what the SELLER does,
// and a system cleanup must not spend the seller's allowance.
func (r *PostgresRepository) RemoveStaleSold(ctx context.Context, now *time.Time, after time.Duration, limit int) ([]string, error) {
	if limit <= 0 {
		limit = defaultSweepBatch
	}
	rows, err := r.pool.Query(ctx,
		`WITH due AS (
		   SELECT id FROM listings
		    WHERE status = 'sold' AND sold_at IS NOT NULL
		      AND sold_at <= COALESCE($1::timestamptz, NOW()) - $2::interval
		    ORDER BY sold_at
		    LIMIT $3
		    FOR UPDATE SKIP LOCKED
		 )
		 UPDATE listings l SET status = 'removed', updated_at = NOW()
		   FROM due WHERE l.id = due.id
		 RETURNING l.id`, now, after, limit)
	if err != nil {
		return nil, fmt.Errorf("remove stale sold listings: %w", err)
	}
	return collectIDs(rows)
}
