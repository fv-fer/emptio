package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/jackc/pgx/v5/pgconn"
)

// The listings queries, in four sections: listings and taxonomy CRUD; the
// lifecycle transitions and the sweep; confirmed sales and the take-down quota;
// and streets. The struct, the constructor and the schema live in postgres.go,
// and the rules these statements follow are in docs/flows/listing-lifecycle.md.

// CreateListing inserts a listing, deriving its deadlines from the duration tier
// in the same statement: `duration_days = 0` (unlimited) leaves both expires_at
// and visible_until NULL, and any other tier sets them to the same instant — the
// invariant the whole read path relies on. Postgres computes them (NOW()) rather
// than the caller, so created_at and the deadline come from one clock.
func (r *PostgresRepository) CreateListing(ctx context.Context, l *model.Listing) error {
	attrs, err := json.Marshal(l.Attributes)
	if err != nil {
		return fmt.Errorf("marshal attributes: %w", err)
	}
	// The last four lifecycle columns are literals: a fresh row is always visible
	// (or unlimited) and in none of the hidden states.
	_, err = r.pool.Exec(ctx,
		`INSERT INTO listings (`+listingCols+`) VALUES (
			$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,
			CASE WHEN $18::int = 0 THEN NULL ELSE NOW() + make_interval(days => $18::int) END,
			CASE WHEN $18::int = 0 THEN NULL ELSE NOW() + make_interval(days => $18::int) END,
			NULL, NULL, NULL, NULL)`,
		l.ID, l.SellerID, l.Title, l.Description, l.PriceCents, l.Condition, l.CategoryID, l.LocationID,
		attrs, l.ImageURLs, l.Status, streetParam(l.Street), l.CreatedAt, l.UpdatedAt,
		l.PinLat, l.PinLon, pinSourceParam(l.PinSourceStored), l.DurationDays)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return sharederrors.ErrConflict
		}
		// FK violation on category_id/location_id → invalid taxonomy input.
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			return sharederrors.ErrInvalidInput("unknown category_id or location_id")
		}
		return fmt.Errorf("insert listing: %w", err)
	}
	return nil
}

func (r *PostgresRepository) GetByID(ctx context.Context, id string) (*model.Listing, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+listingSelectCols+` `+listingJoins+` WHERE l.id=$1`, id)
	return scanListing(row)
}

// List returns the ADVERTISED listings for the browse endpoint: only the states on
// offer (active, and sold inside its grace window), newest first. Visibility is
// decided by the stored deadline against the caller's instant inside this statement,
// not by a status alone, so a listing nobody has swept yet still disappears.
//
// Paging is keyset, not OFFSET: pass the previous page's last (created_at, id) as the
// cursor and page 500 costs what page 1 costs.
func (r *PostgresRepository) List(ctx context.Context, q model.BrowseQuery) ([]model.Listing, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+listingSelectCols+` `+listingJoins+`
		 WHERE `+model.VisibleSQL("$3")+`
		   AND ($1 = '' OR l.location_id = $1)
		   AND ($2 = '' OR l.category_id = $2)
		   AND ($6 = '' OR l.seller_id = $6)
		   AND ($8::text[] IS NULL OR l.id = ANY($8))
		   AND ($4::timestamptz IS NULL OR (l.created_at, l.id) < ($4, $5))
		 ORDER BY l.created_at DESC, l.id DESC
		 LIMIT $7`,
		q.LocationID, q.CategoryID, q.Now, q.BeforeCreatedAt, q.BeforeID, q.SellerID, q.Limit, idFilter(q.IDs))
	if err != nil {
		return nil, fmt.Errorf("list listings: %w", err)
	}
	defer rows.Close()

	var out []model.Listing
	for rows.Next() {
		l, err := scanListing(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, rows.Err()
}

// ListBySeller returns every listing of one seller (all statuses, newest
// first) including the unique-view counter — the "moji oglasi" read used by
// GET /api/v1/me/listings.
func (r *PostgresRepository) ListBySeller(ctx context.Context, sellerID string) ([]model.Listing, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+listingSelectCols+` `+listingJoins+`
		 WHERE l.seller_id = $1
		 ORDER BY l.created_at DESC`, sellerID)
	if err != nil {
		return nil, fmt.Errorf("list seller listings: %w", err)
	}
	defer rows.Close()

	var out []model.Listing
	for rows.Next() {
		l, err := scanListing(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, rows.Err()
}

// ListByIDs returns the given listings through the normal JOIN read (so they
// carry resolved pins and display names), skipping ids that no longer exist. The
// sweeper publishes the rows it just flipped with it, without one query per row.
func (r *PostgresRepository) ListByIDs(ctx context.Context, ids []string) ([]model.Listing, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := r.pool.Query(ctx,
		`SELECT `+listingSelectCols+` `+listingJoins+`
		 WHERE l.id = ANY($1)
		 ORDER BY l.created_at, l.id`, ids)
	if err != nil {
		return nil, fmt.Errorf("list listings by ids: %w", err)
	}
	defer rows.Close()

	var out []model.Listing
	for rows.Next() {
		l, err := scanListing(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, rows.Err()
}

// ListForReindex keyset-pages the listings that own a search document for
// `make republish`. Rows come back through scanListing, so each carries its
// resolved pin — which is what makes the search index agree with the API after a
// pin change. It selects EVERY listing that is not removed, hidden states
// included: the index keeps one document per non-removed listing.
func (r *PostgresRepository) ListForReindex(ctx context.Context, afterCreatedAt time.Time, afterID string, limit int) ([]model.Listing, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+listingSelectCols+` `+listingJoins+`
		 WHERE l.status <> 'removed' AND (l.created_at, l.id) > ($1, $2)
		 ORDER BY l.created_at, l.id
		 LIMIT $3`, afterCreatedAt, afterID, limit)
	if err != nil {
		return nil, fmt.Errorf("list listings for reindex: %w", err)
	}
	defer rows.Close()

	var out []model.Listing
	for rows.Next() {
		l, err := scanListing(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, rows.Err()
}

// --- lifecycle transitions ---

// Every state change is ONE statement whose WHERE clause names the state it expects to
// find: two writers on the same row then serialise instead of losing an update, and a
// retry is harmless. false from one of these means "somebody else moved this row first"
// and becomes a 409. See docs/flows/listing-lifecycle.md.

// UpdateEditable writes the only two fields a published listing still accepts.
// Suspended rows refuse every seller write, so the service's guard is repeated
// here: the state it read a moment ago and the state this statement sees cannot
// disagree.
func (r *PostgresRepository) UpdateEditable(ctx context.Context, id string, priceCents int64, description string, now time.Time) (bool, error) {
	tag, err := r.pool.Exec(ctx,
		`UPDATE listings SET price_cents = $2, description = $3, updated_at = $4
		 WHERE id = $1 AND status <> 'suspended'`,
		id, priceCents, description, now)
	if err != nil {
		return false, fmt.Errorf("update listing: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// ── the sweeper ────────────────────────────────────────────────────────────
//
// Both statements key on the semantic deadline (expires_at, paused_until) rather than
// visible_until: the sweep expresses "the duration ended", not "stop advertising". What
// time does and deliberately does NOT touch is in docs/flows/listing-lifecycle.md.

// --- confirmed sales and the take-down quota ---

// The sale flow is two statements, and the confirmation is the one that counts: the seller
// names a buyer, then that buyer confirms in the chat. A seller's verified sales are the
// DISTINCT buyers they confirmed with — counted in auth-service, not here.
// See docs/flows/listing-lifecycle.md.

// --- streets ---
