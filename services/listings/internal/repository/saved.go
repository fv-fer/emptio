package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/listingstate"
	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The saved-listing queries; the struct, constructor and schema live in postgres.go.
//
// There is no visibility predicate anywhere below, deliberately: the caller's own
// saved ids ARE the filter, and nothing here is reachable with somebody else's id.
// The saved page renders `state` rather than pretending a removed listing is for sale.
// See docs/flows/listing-lifecycle.md.

// InsertSaved records one bookmark, idempotently, answering whether this call created it
// — the caller must tell "already saved" (a 204) from "refused" (the account is at its
// cap). The cap is applied INSIDE the statement, since two taps in flight would otherwise
// both pass a separate check. A listing that does not exist is a 23503, reported as
// not-found: a bookmark pointing at nothing is a broken row. `limit <= 0` means no cap.
func (r *PostgresRepository) InsertSaved(ctx context.Context, userID, listingID string, limit int) (bool, error) {
	var out string
	err := r.pool.QueryRow(ctx,
		`INSERT INTO saved_listings (listing_id, user_id, saved_at)
		 SELECT $2, $1, NOW()
		  WHERE $3 <= 0
		     OR (SELECT count(*) FROM saved_listings WHERE user_id = $1) < $3
		 ON CONFLICT (user_id, listing_id) DO NOTHING
		 RETURNING listing_id`, userID, listingID, limit).Scan(&out)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			return false, sharederrors.ErrNotFound
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("save listing: %w", err)
	}
	return true, nil
}

// DeleteSaved removes one bookmark and reports whether it was there. Unsaving
// something that is not saved is a no-op, which is what makes the button safe to
// press twice.
func (r *PostgresRepository) DeleteSaved(ctx context.Context, userID, listingID string) (bool, error) {
	tag, err := r.pool.Exec(ctx,
		`DELETE FROM saved_listings WHERE user_id = $1 AND listing_id = $2`, userID, listingID)
	if err != nil {
		return false, fmt.Errorf("unsave listing: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// SavedByUser reports whether one listing is in this account's bookmarks. It is
// the second half of InsertSaved's answer (cap, or already saved) and the caller
// only reaches for it where the insert did nothing.
func (r *PostgresRepository) SavedByUser(ctx context.Context, userID, listingID string) (bool, error) {
	var exists bool
	if err := r.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM saved_listings WHERE user_id = $1 AND listing_id = $2)`,
		userID, listingID).Scan(&exists); err != nil {
		return false, fmt.Errorf("saved by user: %w", err)
	}
	return exists, nil
}

// ListSaved returns one keyset page of an account's saved listings, most recently saved
// first. The read is the ordinary JOIN read — same column list, same scanListing, same
// resolved pins — so a saved card carries what any other listing payload carries; the
// cursor is (saved_at, listing_id) because that is this page's order.
//
// One extra column rides at the FRONT of the select list, which is why the rows go
// through savedRow: the listing's own column order must not move for this.
func (r *PostgresRepository) ListSaved(ctx context.Context, userID string, limit int, before *time.Time, beforeID string) ([]model.SavedListing, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT s.saved_at, `+listingSelectCols+`
		   FROM saved_listings s
		   JOIN listings l ON l.id = s.listing_id
		   `+listingJoinClauses+`
		  WHERE s.user_id = $1
		    AND ($2::timestamptz IS NULL OR (s.saved_at, l.id) < ($2, $3))
		  ORDER BY s.saved_at DESC, l.id DESC
		  LIMIT $4`, userID, before, beforeID, limit)
	if err != nil {
		return nil, fmt.Errorf("list saved listings: %w", err)
	}
	defer rows.Close()

	var out []model.SavedListing
	for rows.Next() {
		var savedAt time.Time
		l, err := scanListing(&savedRow{rows: rows, savedAt: &savedAt})
		if err != nil {
			return nil, err
		}
		out = append(out, model.SavedListing{Listing: *l, SavedAt: savedAt})
	}
	return out, rows.Err()
}

// savedRow adapts one row of the saved page to scanListing: saved_at comes first
// in the select list and is read before the listing's own columns, so the shared
// column list and its scan order stay exactly as they are everywhere else.
type savedRow struct {
	rows    scanner
	savedAt *time.Time
}

func (s *savedRow) Scan(dest ...any) error {
	return s.rows.Scan(append([]any{s.savedAt}, dest...)...)
}

// SaveCounts answers the one question about bookmarks that is NOT the account's own: how
// many people have saved each of these listings.
//
// It counts ROWS rather than reading a counter column, and that is the design: a heart
// count is a public number a card, a listing page and the search index would each hold a
// copy of, and copies drift. The ids are the ORDER and the universe, not a filter — a
// listing nobody has saved answers 0 rather than being missing.
func (r *PostgresRepository) SaveCounts(ctx context.Context, listingIDs []string) (map[string]int64, error) {
	if len(listingIDs) == 0 {
		return map[string]int64{}, nil
	}
	rows, err := r.pool.Query(ctx,
		`SELECT u.id, COALESCE(c.n, 0)
		   FROM unnest($1::text[]) AS u(id)
		   LEFT JOIN (
		        SELECT listing_id, count(*) AS n
		          FROM saved_listings
		         WHERE listing_id = ANY($1)
		         GROUP BY listing_id
		   ) c ON c.listing_id = u.id`,
		idFilter(listingIDs))
	if err != nil {
		return nil, fmt.Errorf("save counts: %w", err)
	}
	defer rows.Close()

	out := make(map[string]int64, len(listingIDs))
	for rows.Next() {
		var (
			id string
			n  int64
		)
		if err := rows.Scan(&id, &n); err != nil {
			return nil, fmt.Errorf("scan save count: %w", err)
		}
		out[id] = n
	}
	return out, rows.Err()
}

// SavedIDs answers "which of these listings are saved, and what state is each in"
// for the ids a grid is already rendering. It never returns a row that is not the
// caller's, which is the point: the ids come from the client.
func (r *PostgresRepository) SavedIDs(ctx context.Context, userID string, listingIDs []string) (map[string]string, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT s.listing_id, l.status, l.expires_at, l.paused_until, l.reserved_until
		   FROM saved_listings s
		   JOIN listings l ON l.id = s.listing_id
		  WHERE s.user_id = $1 AND ($2::text[] IS NULL OR s.listing_id = ANY($2))`,
		userID, idFilter(listingIDs))
	if err != nil {
		return nil, fmt.Errorf("saved ids: %w", err)
	}
	defer rows.Close()

	now := time.Now()
	out := map[string]string{}
	for rows.Next() {
		var (
			id                                    string
			status                                string
			expiresAt, pausedUntil, reservedUntil *time.Time
		)
		if err := rows.Scan(&id, &status, &expiresAt, &pausedUntil, &reservedUntil); err != nil {
			return nil, fmt.Errorf("scan saved id: %w", err)
		}
		out[id] = listingstate.StateOf(status, expiresAt, pausedUntil, reservedUntil, now)
	}
	return out, rows.Err()
}

// SavedUserIDs answers the fan-out's one question: who saved this listing?
//
// It is why the saved-listing rows live in this database: this service is the only
// one that knows both that a hold ended AND who was waiting for the listing to come
// back. Newest save first, so a truncated batch reaches the people who cared most
// recently. The person who HELD the listing is left out. limit <= 0 means no cap.
func (r *PostgresRepository) SavedUserIDs(ctx context.Context, listingID string, limit int, excludeUserID string) ([]string, error) {
	if limit <= 0 {
		limit = 1000
	}
	rows, err := r.pool.Query(ctx,
		`SELECT user_id FROM saved_listings
		  WHERE listing_id = $1 AND ($2 = '' OR user_id <> $2)
		  ORDER BY saved_at DESC, user_id
		  LIMIT $3`, listingID, excludeUserID, limit)
	if err != nil {
		return nil, fmt.Errorf("saved user ids: %w", err)
	}
	defer rows.Close()

	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan saved user id: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
