package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The reservation queries; saved.go holds the saved-listing ones and postgres.go the
// struct, constructor and schema.
//
// Three rules shape every statement here: one statement per transition, its WHERE
// naming the state it expects; the deadline computed by the DATABASE clock wherever it
// is compared; and the row written together with `listings.reserved_until` in the SAME
// statement, or a listing reads as available while nobody may write on it.
// See docs/flows/listing-lifecycle.md.
const reservationCols = `id, listing_id, seller_id, buyer_id, days, status, reason, source, price_cents,
	requested_at, decided_at, ends_at, created_at, updated_at`

// reservationColsQ is the same list qualified with the alias `res`, for an
// UPDATE ... FROM another table: there an unqualified `id` is ambiguous between
// the row and its CTE, and Postgres refuses the whole statement.
const reservationColsQ = `res.id, res.listing_id, res.seller_id, res.buyer_id, res.days, res.status, res.reason, res.source, res.price_cents,
	res.requested_at, res.decided_at, res.ends_at, res.created_at, res.updated_at`

// scanReservation reads one row of the column list above.
func scanReservation(row pgx.Row) (*model.Reservation, error) {
	var r model.Reservation
	err := row.Scan(&r.ID, &r.ListingID, &r.SellerID, &r.BuyerID, &r.Days, &r.Status, &r.Reason,
		&r.Source, &r.PriceCents, &r.RequestedAt, &r.DecidedAt, &r.EndsAt, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("scan reservation: %w", err)
	}
	return &r, nil
}

// CreateReservation inserts one ask. The two partial unique indexes are the
// database's own answer to "one hold per listing, one pending ask per buyer per
// listing": the service checks first, so a 23505 here is the race it lost.
func (r *PostgresRepository) CreateReservation(ctx context.Context, res *model.Reservation) error {
	_, err := r.pool.Exec(ctx,
		`INSERT INTO listing_reservations
		   (id, listing_id, seller_id, buyer_id, days, status, reason, source, price_cents,
		    requested_at, decided_at, ends_at, created_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		res.ID, res.ListingID, res.SellerID, res.BuyerID, res.Days, res.Status, res.Reason,
		res.Source, res.PriceCents, res.RequestedAt, res.DecidedAt, res.EndsAt, res.CreatedAt, res.UpdatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return sharederrors.ErrConflict
		}
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			return sharederrors.ErrNotFound
		}
		return fmt.Errorf("create reservation: %w", err)
	}
	return nil
}

// GetReservation loads one row by id (nil when it does not exist).
func (r *PostgresRepository) GetReservation(ctx context.Context, id string) (*model.Reservation, error) {
	return scanReservation(r.pool.QueryRow(ctx,
		`SELECT `+reservationCols+` FROM listing_reservations WHERE id = $1`, id))
}

// ActiveReservation returns the one hold running on a listing, or nil. At most one
// row can match — that is what the partial unique index is for — and the ORDER BY
// only makes the query deterministic.
func (r *PostgresRepository) ActiveReservation(ctx context.Context, listingID string) (*model.Reservation, error) {
	return scanReservation(r.pool.QueryRow(ctx,
		`SELECT `+reservationCols+` FROM listing_reservations
		  WHERE listing_id = $1 AND status = 'active'
		  ORDER BY ends_at DESC LIMIT 1`, listingID))
}

// ReservationForBuyer returns this buyer's outstanding row on a listing — the
// one they are waiting on, or the one they hold. It is what the listing page
// reads to say "zahtjev čeka odgovor" instead of offering the button again.
func (r *PostgresRepository) ReservationForBuyer(ctx context.Context, listingID, buyerID string) (*model.Reservation, error) {
	return scanReservation(r.pool.QueryRow(ctx,
		`SELECT `+reservationCols+` FROM listing_reservations
		  WHERE listing_id = $1 AND buyer_id = $2 AND status IN ('requested', 'active')
		  ORDER BY requested_at DESC LIMIT 1`, listingID, buyerID))
}

// ListReservations returns a listing's OUTSTANDING rows: the running hold first,
// then the unanswered requests oldest first. Terminal rows are deliberately not
// returned — the seller's panel is a to-do list, not an archive.
func (r *PostgresRepository) ListReservations(ctx context.Context, listingID string) ([]model.Reservation, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+reservationCols+` FROM listing_reservations
		  WHERE listing_id = $1 AND status IN ('requested', 'active')
		  ORDER BY (status = 'active') DESC, requested_at ASC`, listingID)
	if err != nil {
		return nil, fmt.Errorf("list reservations: %w", err)
	}
	defer rows.Close()

	var out []model.Reservation
	for rows.Next() {
		res, err := scanReservation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *res)
	}
	return out, rows.Err()
}

// CountPendingReservations counts the unanswered requests on a listing, which is
// what the cap is applied to: a seller who has been away a week should open a
// readable list, not a hundred rows.
func (r *PostgresRepository) CountPendingReservations(ctx context.Context, listingID string) (int, error) {
	var n int
	if err := r.pool.QueryRow(ctx,
		`SELECT count(*) FROM listing_reservations WHERE listing_id = $1 AND status = 'requested'`,
		listingID).Scan(&n); err != nil {
		return 0, fmt.Errorf("count pending reservations: %w", err)
	}
	return n, nil
}

// AcceptReservation turns one request into the running hold, and writes the
// deadline onto the listing, in ONE statement. The `candidate` CTE is the guard:
// the request must still be pending AND the listing still on offer at that instant,
// so an acceptance arriving a moment after the ad sold or expired changes nothing.
//
// now is nil in production (the database clock decides) and pinned by tests.
func (r *PostgresRepository) AcceptReservation(ctx context.Context, id string, endsAt time.Time, now *time.Time) (*model.Reservation, bool, error) {
	row := r.pool.QueryRow(ctx,
		`WITH candidate AS (
		   SELECT res.id FROM listing_reservations res
		     JOIN listings l ON l.id = res.listing_id
		    WHERE res.id = $1 AND res.status = 'requested'
		      AND l.status = 'active'
		      AND (l.expires_at IS NULL OR l.expires_at > COALESCE($3::timestamptz, NOW()))
		    FOR UPDATE OF res
		 ), activated AS (
		   UPDATE listing_reservations res
		      SET status = 'active', decided_at = NOW(), ends_at = $2, updated_at = NOW()
		     FROM candidate c WHERE res.id = c.id
		    RETURNING `+reservationColsQ+`
		 ), held AS (
		   UPDATE listings l SET reserved_until = $2, updated_at = NOW()
		     FROM activated a WHERE l.id = a.listing_id AND l.status = 'active'
		    RETURNING l.id
		 )
		 SELECT `+reservationCols+` FROM activated`, id, endsAt, now)
	res, err := scanReservation(row)
	if err != nil {
		var pgErr *pgconn.PgError
		// The partial unique index refused a second hold on the same listing:
		// somebody else's acceptance won the race, which is a conflict and not
		// a server error.
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, false, nil
		}
		return nil, false, err
	}
	if res == nil {
		return nil, false, nil
	}
	return res, true, nil
}

// CloseReservation closes one live row: the seller declining an ask, the buyer
// withdrawing one, or the seller ending their own hold. WHICH of those it was is
// the caller's decision (status, reason, allowed source statuses) — this is a
// guarded statement.
//
// When the row may have been the running hold, the listing's deadline is cleared in
// the SAME statement: the two must never disagree.
func (r *PostgresRepository) CloseReservation(ctx context.Context, id, status, reason string, from []string, clearHold bool) (*model.Reservation, bool, error) {
	query := `WITH closed AS (
		   UPDATE listing_reservations
		      SET status = $2, reason = $3, decided_at = NOW(), updated_at = NOW()
		    WHERE id = $1 AND status = ANY($4)
		    RETURNING ` + reservationCols + `
		 )`
	if clearHold {
		query += `, cleared AS (
		   UPDATE listings l SET reserved_until = NULL, updated_at = NOW()
		     FROM closed c WHERE l.id = c.listing_id AND l.reserved_until IS NOT NULL
		    RETURNING l.id
		 )`
	}
	query += ` SELECT ` + reservationCols + ` FROM closed`

	res, err := scanReservation(r.pool.QueryRow(ctx, query, id, status, reason, from))
	if err != nil {
		return nil, false, err
	}
	if res == nil {
		return nil, false, nil
	}
	return res, true, nil
}

// ClosePendingReservations auto-declines every OTHER unanswered request on a
// listing once one of them has been accepted: many requests, one hold. It returns
// the rows it closed, because each is a buyer waiting for an answer about to get one.
func (r *PostgresRepository) ClosePendingReservations(ctx context.Context, listingID, keepID, status, reason string) ([]model.Reservation, error) {
	rows, err := r.pool.Query(ctx,
		`UPDATE listing_reservations
		    SET status = $3, reason = $4, decided_at = NOW(), updated_at = NOW()
		  WHERE listing_id = $1 AND status = 'requested' AND id <> $2
		  RETURNING `+reservationCols, listingID, keepID, status, reason)
	if err != nil {
		return nil, fmt.Errorf("close pending reservations: %w", err)
	}
	return collectReservations(rows)
}

// EndHoldsForListing ends every live row of one listing, for a listing that has
// left the board (sold, expired, paused, suspended or removed). A hold on an ad
// nobody can buy is not a hold. This is what callers use to say so the moment it
// happens, rather than when the next sweep notices.
func (r *PostgresRepository) EndHoldsForListing(ctx context.Context, listingID, reason string) ([]model.Reservation, error) {
	rows, err := r.pool.Query(ctx,
		`WITH ended AS (
		   UPDATE listing_reservations
		      SET status = 'ended', reason = $2, decided_at = NOW(), updated_at = NOW()
		    WHERE listing_id = $1 AND status IN ('requested', 'active')
		    RETURNING `+reservationCols+`
		 ), cleared AS (
		   UPDATE listings l SET reserved_until = NULL, updated_at = NOW()
		     FROM ended e WHERE l.id = e.listing_id AND l.reserved_until IS NOT NULL
		    RETURNING l.id
		 )
		 SELECT `+reservationCols+` FROM ended`, listingID, reason)
	if err != nil {
		return nil, fmt.Errorf("end holds for listing: %w", err)
	}
	return collectReservations(rows)
}

// ── the sweeper's three reservation passes ─────────────────────────────────
//
// The sweeper does NOT end a hold: every reader compares ends_at against its own
// clock. What it does is make the ROW agree and publish the fact, which is what
// the letters and the messaging projection are built on.

// EndDueReservations closes the holds whose deadline has passed, clearing the
// listing column in the same statement. A nil now means "the database decides";
// a pinned one lets a test run weeks into the future without waiting.
func (r *PostgresRepository) EndDueReservations(ctx context.Context, now *time.Time, limit int) ([]model.Reservation, error) {
	if limit <= 0 {
		limit = defaultSweepBatch
	}
	rows, err := r.pool.Query(ctx,
		`WITH due AS (
		   SELECT id FROM listing_reservations
		    WHERE status = 'active' AND ends_at IS NOT NULL
		      AND ends_at <= COALESCE($1::timestamptz, NOW())
		    ORDER BY ends_at
		    LIMIT $2
		    FOR UPDATE SKIP LOCKED
		 ), ended AS (
		   UPDATE listing_reservations res
		      SET status = 'ended', reason = $3, decided_at = NOW(), updated_at = NOW()
		     FROM due WHERE res.id = due.id
		    RETURNING `+reservationColsQ+`
		 ), cleared AS (
		   UPDATE listings l SET reserved_until = NULL, updated_at = NOW()
		     FROM ended e WHERE l.id = e.listing_id AND l.reserved_until IS NOT NULL
		    RETURNING l.id
		 )
		 SELECT `+reservationCols+` FROM ended`, now, limit, model.ReasonExpired)
	if err != nil {
		return nil, fmt.Errorf("end due reservations: %w", err)
	}
	return collectReservations(rows)
}

// ExpireDueRequests closes the requests nobody answered within the TTL. A
// request is not a hold: the listing was never frozen and the column was never
// set, so this statement touches one table.
func (r *PostgresRepository) ExpireDueRequests(ctx context.Context, now *time.Time, ttl time.Duration, limit int) ([]model.Reservation, error) {
	if limit <= 0 {
		limit = defaultSweepBatch
	}
	rows, err := r.pool.Query(ctx,
		`WITH due AS (
		   SELECT id FROM listing_reservations
		    WHERE status = 'requested'
		      AND requested_at <= COALESCE($1::timestamptz, NOW()) - make_interval(secs => $2)
		    ORDER BY requested_at
		    LIMIT $3
		    FOR UPDATE SKIP LOCKED
		 )
		 UPDATE listing_reservations res
		    SET status = 'ended', reason = $4, decided_at = NOW(), updated_at = NOW()
		   FROM due WHERE res.id = due.id
		  RETURNING `+reservationColsQ, now, int(ttl/time.Second), limit, model.ReasonRequestExpired)
	if err != nil {
		return nil, fmt.Errorf("expire due reservation requests: %w", err)
	}
	return collectReservations(rows)
}

// EndOrphanedReservations ends live rows whose listing is no longer on offer. The
// paths that take a listing off the board end their holds directly, so this is the
// net under the ones that do not — a crash mid-request, or a future transition
// somebody forgets to wire up.
func (r *PostgresRepository) EndOrphanedReservations(ctx context.Context, now *time.Time, limit int) ([]model.Reservation, error) {
	if limit <= 0 {
		limit = defaultSweepBatch
	}
	rows, err := r.pool.Query(ctx,
		`WITH orphaned AS (
		   SELECT res.id FROM listing_reservations res
		     JOIN listings l ON l.id = res.listing_id
		    WHERE res.status IN ('requested', 'active')
		      AND (l.status <> 'active'
		           OR (l.expires_at IS NOT NULL AND l.expires_at <= COALESCE($1::timestamptz, NOW())))
		    ORDER BY res.requested_at
		    LIMIT $2
		    FOR UPDATE OF res SKIP LOCKED
		 ), ended AS (
		   UPDATE listing_reservations res
		      SET status = 'ended', reason = $3, decided_at = NOW(), updated_at = NOW()
		     FROM orphaned o WHERE res.id = o.id
		    RETURNING `+reservationColsQ+`
		 ), cleared AS (
		   UPDATE listings l SET reserved_until = NULL, updated_at = NOW()
		     FROM ended e WHERE l.id = e.listing_id AND l.reserved_until IS NOT NULL
		    RETURNING l.id
		 )
		 SELECT `+reservationCols+` FROM ended`, now, limit, model.ReasonListingGone)
	if err != nil {
		return nil, fmt.Errorf("end orphaned reservations: %w", err)
	}
	return collectReservations(rows)
}

// ClearStaleReservedUntil enforces the invariant the whole feature leans on:
// `listings.reserved_until` is set exactly while an `active` reservation exists. One
// idempotent statement, cheap because the partial index covers only the rows that
// carry a deadline, and what makes a half-finished write heal by itself instead of
// leaving a card badged "Rezervirano" for good.
func (r *PostgresRepository) ClearStaleReservedUntil(ctx context.Context) (int, error) {
	tag, err := r.pool.Exec(ctx,
		`UPDATE listings l SET reserved_until = NULL, updated_at = l.updated_at
		  WHERE l.reserved_until IS NOT NULL
		    AND NOT EXISTS (
		      SELECT 1 FROM listing_reservations res
		       WHERE res.listing_id = l.id AND res.status = 'active')`)
	if err != nil {
		return 0, fmt.Errorf("clear stale reserved_until: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

// collectReservations drains a rows cursor of the shared column list.
func collectReservations(rows pgx.Rows) ([]model.Reservation, error) {
	defer rows.Close()
	var out []model.Reservation
	for rows.Next() {
		res, err := scanReservation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *res)
	}
	return out, rows.Err()
}

// ReservationCounts is how many OUTSTANDING rows each of these listings carries.
//
// One query for a whole page rather than a subquery in the listing read: the public
// browse endpoint returns a hundred cards and has no business counting other
// people's requests, while "Moji oglasi" is one seller's own rows and wants exactly
// this. A listing with nothing outstanding is absent from the map.
func (r *PostgresRepository) ReservationCounts(ctx context.Context, listingIDs []string) (map[string]int, error) {
	if len(listingIDs) == 0 {
		return map[string]int{}, nil
	}
	rows, err := r.pool.Query(ctx,
		`SELECT listing_id, count(*) FROM listing_reservations
		  WHERE listing_id = ANY($1) AND status IN ('requested', 'active')
		  GROUP BY listing_id`, listingIDs)
	if err != nil {
		return nil, fmt.Errorf("reservation counts: %w", err)
	}
	defer rows.Close()

	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, fmt.Errorf("scan reservation count: %w", err)
		}
		out[id] = n
	}
	return out, rows.Err()
}
