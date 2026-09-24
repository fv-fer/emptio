package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// The reservation projection: one fact per listing — held by whom, until when —
// written only by this service's consumer of listings.reservation_changed. Every
// read is a deadline compared against NOW(), which is what makes it self-healing.

// UpsertReservation records a hold (or refreshes its deadline). Called on
// `accepted`.
func (r *PostgresRepository) UpsertReservation(ctx context.Context, listingID, reservationID, buyerID, sellerID string, endsAt time.Time) error {
	_, err := r.pool.Exec(ctx,
		`INSERT INTO listing_reservations (listing_id, reservation_id, buyer_id, seller_id, ends_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,NOW())
		 ON CONFLICT (listing_id) DO UPDATE
		    SET reservation_id = EXCLUDED.reservation_id,
		        buyer_id       = EXCLUDED.buyer_id,
		        seller_id      = EXCLUDED.seller_id,
		        ends_at        = EXCLUDED.ends_at,
		        updated_at     = NOW()`,
		listingID, reservationID, buyerID, sellerID, endsAt)
	if err != nil {
		return fmt.Errorf("upsert reservation: %w", err)
	}
	return nil
}

// DeleteReservation drops the hold. Called on `ended`, `cancelled` and
// `declined` — including when a row was never there, which is the normal case
// for a declined request (a request freezes nothing).
func (r *PostgresRepository) DeleteReservation(ctx context.Context, listingID string) (bool, error) {
	tag, err := r.pool.Exec(ctx, `DELETE FROM listing_reservations WHERE listing_id = $1`, listingID)
	if err != nil {
		return false, fmt.Errorf("delete reservation: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// ActiveHold returns the buyer holding a listing right now (false when there is
// none, or when the one on record has run out). The deadline is compared in SQL
// against the database clock: a hold ends when its deadline passes, not when a job
// says so.
func (r *PostgresRepository) ActiveHold(ctx context.Context, listingID string) (buyerID string, held bool, err error) {
	err = r.pool.QueryRow(ctx,
		`SELECT buyer_id FROM listing_reservations
		  WHERE listing_id = $1 AND ends_at > NOW()`, listingID).Scan(&buyerID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("active hold: %w", err)
	}
	return buyerID, true, nil
}

// PruneExpiredReservations deletes the rows whose deadline is long past, so the
// projection does not grow one row per hold ever accepted. The grace window
// matters: a row is still READ for a while after it stops mattering, and deleting
// it the second it expires would make an in-flight decision flip.
func (r *PostgresRepository) PruneExpiredReservations(ctx context.Context, olderThan time.Time) (int, error) {
	tag, err := r.pool.Exec(ctx, `DELETE FROM listing_reservations WHERE ends_at < $1`, olderThan)
	if err != nil {
		return 0, fmt.Errorf("prune reservations: %w", err)
	}
	return int(tag.RowsAffected()), nil
}
