package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/idgen"
	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The listings queries, in four sections:
//
//   - listings and taxonomy CRUD: create, read, browse, reports, views, lookups
//   - the lifecycle transitions and the sweep (the D1/D3 rules below)
//   - confirmed sales and the take-down quota
//   - streets: ingest through a temp table, then normalized lookup
//
// The struct, the constructor and the schema live in postgres.go.

// listingCols are the writable listings columns (used by INSERT/UPDATE). New
// columns go at the END so INSERT/UPDATE placeholder numbering only grows.
// The last seven are the lifecycle columns (see docs/plans/account-settings-and-listing-lifecycle.md):
// duration_days + expires_at are the duration the seller has, visible_until is
// when the listing stops being advertised, and paused_until / sold_at /
// suspended_at / suspension_reason belong to the two hidden states and to a
// sale. They are written only by the lifecycle transitions below — never by the
// seller's edit, which touches price and description alone.
const listingCols = `id, seller_id, title, description, price_cents, condition, category_id, location_id, attributes, image_urls, status, street, created_at, updated_at, pin_lat, pin_lon, pin_source, duration_days, expires_at, visible_until, paused_until, sold_at, suspended_at, suspension_reason`

// listingSelectCols adds the JOIN-resolved display fields: category name,
// location name, the location row's centroid and type, plus the listing's own
// stored pin columns. lat/lon are the raw centroid here — scanListing turns them
// into the listing's resolved PIN (a seller-placed point when there is one,
// otherwise a deterministic per-listing spread; see docs/plans/listing-pins.md).
// COALESCE keeps pre-street / pre-pin rows (NULL columns) reading back as "".
// The scan order in scanListing must match this list exactly.
const listingSelectCols = `l.id, l.seller_id, l.title, l.description, l.price_cents, l.condition, l.category_id, l.location_id, l.attributes, l.image_urls, l.status, l.views, l.created_at, l.updated_at, c.name, loc.name, loc.lat, loc.lon, loc.type, COALESCE(l.street, ''), l.pin_lat, l.pin_lon, COALESCE(l.pin_source, ''), l.duration_days, l.expires_at, l.visible_until, l.paused_until, l.sold_at, l.suspended_at, COALESCE(l.suspension_reason, ''), l.sold_to_user_id, l.sale_confirmed_at, l.reserved_until`

// listingJoinClauses are the two joins every listing read needs. They are split
// out from listingJoins because the saved page's read starts FROM saved_listings
// and joins listings onto it, and it must resolve the same display fields the
// same way — one spelling of the joins, two FROM clauses.
const listingJoinClauses = `JOIN categories c ON l.category_id = c.id
	JOIN locations loc ON l.location_id = loc.id`

const listingJoins = `FROM listings l
	` + listingJoinClauses

// CreateReport inserts a report row. A duplicate (listing_id, reporter_id)
// surfaces as sharederrors.ErrConflict.
func (r *PostgresRepository) CreateReport(ctx context.Context, rep *model.Report) error {
	_, err := r.pool.Exec(ctx,
		`INSERT INTO reports (id, listing_id, reporter_id, reason, note, created_at) VALUES ($1, $2, $3, $4, $5, $6)`,
		rep.ID, rep.ListingID, rep.ReporterID, rep.Reason, noteParam(rep.Note), rep.CreatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return sharederrors.ErrConflict
		}
		return fmt.Errorf("create report: %w", err)
	}
	return nil
}

// CountReports returns the number of reports on a listing.
func (r *PostgresRepository) CountReports(ctx context.Context, listingID string) (int, error) {
	var n int
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM reports WHERE listing_id = $1`, listingID).Scan(&n); err != nil {
		return 0, fmt.Errorf("count reports: %w", err)
	}
	return n, nil
}

// ReportedBy answers "has this person already reported this listing?", which is
// what lets the listing page render the button as already-used instead of
// letting somebody press it and collect a 409. Served by the UNIQUE
// (listing_id, reporter_id) index, and only ever called when there IS a viewer.
func (r *PostgresRepository) ReportedBy(ctx context.Context, listingID, reporterID string) (bool, error) {
	var exists bool
	if err := r.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM reports WHERE listing_id = $1 AND reporter_id = $2)`,
		listingID, reporterID).Scan(&exists); err != nil {
		return false, fmt.Errorf("reported by: %w", err)
	}
	return exists, nil
}

// ListReports returns a listing's reports, newest first — the moderator's read.
// It is the only way a report ever reaches a human: the event carries a count
// for the fraud score, not the reasons people gave.
func (r *PostgresRepository) ListReports(ctx context.Context, listingID string) ([]model.Report, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT id, listing_id, reporter_id, reason, COALESCE(note, ''), created_at
		   FROM reports WHERE listing_id = $1 ORDER BY created_at DESC`, listingID)
	if err != nil {
		return nil, fmt.Errorf("list reports: %w", err)
	}
	defer rows.Close()

	var out []model.Report
	for rows.Next() {
		var rep model.Report
		if err := rows.Scan(&rep.ID, &rep.ListingID, &rep.ReporterID, &rep.Reason, &rep.Note, &rep.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan report: %w", err)
		}
		out = append(out, rep)
	}
	return out, rows.Err()
}

// CreateListing inserts a listing, deriving its deadlines from the duration
// tier in the same statement: `duration_days = 0` (unlimited) leaves both
// expires_at and visible_until NULL, and any other tier sets them to the same
// instant, which is the D4b invariant the whole read path relies on. The
// deadlines are computed by Postgres (NOW()) rather than by the caller so a
// listing's created_at and its deadline come from one clock.
func (r *PostgresRepository) CreateListing(ctx context.Context, l *model.Listing) error {
	attrs, err := json.Marshal(l.Attributes)
	if err != nil {
		return fmt.Errorf("marshal attributes: %w", err)
	}
	// Values 18-24 are the lifecycle columns: duration_days, expires_at,
	// visible_until, paused_until, sold_at, suspended_at, suspension_reason. A
	// fresh row is always visible (or unlimited) and in none of the hidden
	// states, so the last four are literals.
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

// List returns the ADVERTISED listings for the browse endpoint: only the
// states that are on offer (active, and sold inside its 24 h grace window),
// newest first. Visibility is decided by the stored deadline compared to the
// caller's instant inside this statement (model.VisibleSQL) rather than by a
// status alone, so a listing nobody has swept yet still disappears the moment
// its duration ends — the same rule the search index applies.
//
// Paging is keyset, not OFFSET: pass the previous page's last (created_at, id)
// as the cursor and the cost of page 500 is the cost of page 1 (the partial
// index listings_visible_created_idx serves exactly this shape).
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

// idFilter turns an id list into a value pgx can compare against a text[]:
// nil (no filter) must stay NULL rather than an empty array, because "no ids
// asked for" and "asked for nothing" are different questions.
func idFilter(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	return ids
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

// RecordView counts a listing view at most once per person. The listing_views
// row (listing_id, user_id) is inserted once; the listings.views counter is
// bumped only when that insert actually lands, so repeat visits by the same
// user never inflate the count. Returns whether this was the viewer's first
// view of the listing.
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

// ListByIDs returns the given listings through the normal JOIN read (so they
// carry resolved pins and display names), skipping ids that no longer exist.
// The sweeper uses it to publish the rows it just flipped without one query per
// row.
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

// ListForReindex keyset-pages the listings that own a search document for the
// one-shot republish tool behind `make republish`. Paging on (created_at, id)
// keeps a full run off one giant query: pass the previous page's last row, or
// the zero values for the first page. Rows come back through scanListing, so
// each one carries its resolved pin — which is what makes the search index
// agree with the API after a pin change.
//
// It deliberately selects EVERY listing that is not removed, hidden states
// included: the index keeps one document per non-removed listing (a paused or
// suspended listing is filtered out, not deleted), and a document written
// before the visibility terms existed would be excluded by the new filter
// until something rewrote it. Republishing is what rewrites it.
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

func (r *PostgresRepository) ListCategories(ctx context.Context) ([]model.Category, error) {
	rows, err := r.pool.Query(ctx, `SELECT id, name, parent_id FROM categories ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list categories: %w", err)
	}
	defer rows.Close()

	var out []model.Category
	for rows.Next() {
		var c model.Category
		if err := rows.Scan(&c.ID, &c.Name, &c.ParentID); err != nil {
			return nil, fmt.Errorf("scan category: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CategoryExists reports whether the category id is known.
func (r *PostgresRepository) CategoryExists(ctx context.Context, id string) (bool, error) {
	var ok bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM categories WHERE id=$1)`, id).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("category exists: %w", err)
	}
	return ok, nil
}

// CategoryRoot returns the top-level ancestor (root) of the category. The
// category itself is returned when it has no parent. Unknown categories yield
// "", nil.
func (r *PostgresRepository) CategoryRoot(ctx context.Context, id string) (string, error) {
	var root string
	err := r.pool.QueryRow(ctx, `
		WITH RECURSIVE chain(id, parent_id) AS (
			SELECT id, parent_id FROM categories WHERE id = $1
			UNION ALL
			SELECT c.id, c.parent_id FROM categories c JOIN chain ch ON c.id = ch.parent_id
		)
		SELECT id FROM chain WHERE parent_id IS NULL`, id).Scan(&root)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		return "", fmt.Errorf("category root: %w", err)
	}
	return root, nil
}

// GetCategoryAttributes returns the attribute schema for the category,
// resolving inheritance: a category inherits the attributes of all ancestors;
// a child definition with the same key overrides the ancestor's. Unknown
// categories yield nil, nil.
func (r *PostgresRepository) GetCategoryAttributes(ctx context.Context, categoryID string) ([]model.AttributeDef, error) {
	rows, err := r.pool.Query(ctx, `
		WITH RECURSIVE chain(id, parent_id, depth) AS (
			SELECT id, parent_id, 0 FROM categories WHERE id = $1
			UNION ALL
			SELECT c.id, c.parent_id, ch.depth + 1 FROM categories c JOIN chain ch ON c.id = ch.parent_id
		)
		SELECT DISTINCT ON (key) key, label, type, required, searchable, values, unit
		FROM category_attributes ca
		JOIN chain ON chain.id = ca.category_id
		ORDER BY key, depth ASC`, categoryID)
	if err != nil {
		return nil, fmt.Errorf("category attributes: %w", err)
	}
	defer rows.Close()

	var out []model.AttributeDef
	for rows.Next() {
		var a model.AttributeDef
		if err := rows.Scan(&a.Key, &a.Label, &a.Type, &a.Required, &a.Searchable, &a.Values, &a.Unit); err != nil {
			return nil, fmt.Errorf("scan attribute: %w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, nil
	}

	// Curated search template: a category with a non-empty search_template
	// only exposes the listed attribute keys to search UIs (in_search=true);
	// every other category exposes all its searchable attributes.
	var template []string
	err = r.pool.QueryRow(ctx,
		`SELECT search_template FROM categories WHERE id = $1`, categoryID).Scan(&template)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("category search template: %w", err)
	}
	inTemplate := make(map[string]bool, len(template))
	for _, k := range template {
		inTemplate[k] = true
	}
	for i := range out {
		if len(template) > 0 {
			out[i].InSearch = inTemplate[out[i].Key]
		} else {
			out[i].InSearch = out[i].Searchable
		}
	}
	return out, nil
}

// CategoryCardAttrs returns the CURATED card attribute keys of a category:
// `categories.card_attrs`, which the taxonomy seed fills and `taxonomy.changed`
// publishes. An empty list is a real answer — most categories have none, and the
// shared cardattrs package then derives up to three keys from the schema.
func (r *PostgresRepository) CategoryCardAttrs(ctx context.Context, categoryID string) ([]string, error) {
	var keys []string
	err := r.pool.QueryRow(ctx,
		`SELECT card_attrs FROM categories WHERE id = $1`, categoryID).Scan(&keys)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("category card attrs: %w", err)
	}
	return keys, nil
}

// ListCounties returns the county rows (first level of the location drill).
func (r *PostgresRepository) ListCounties(ctx context.Context) ([]model.Location, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT id, type, name, parent_id, lat, lon FROM locations
		 WHERE type = 'county' ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list counties: %w", err)
	}
	defer rows.Close()

	var out []model.Location
	for rows.Next() {
		var l model.Location
		if err := rows.Scan(&l.ID, &l.Type, &l.Name, &l.ParentID, &l.Lat, &l.Lon); err != nil {
			return nil, fmt.Errorf("scan county: %w", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// ListCities returns the top-level location rows (cities).
func (r *PostgresRepository) ListCities(ctx context.Context) ([]model.Location, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT id, type, name, parent_id, lat, lon FROM locations
		 WHERE type = 'city' ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list cities: %w", err)
	}
	defer rows.Close()

	var out []model.Location
	for rows.Next() {
		var l model.Location
		if err := rows.Scan(&l.ID, &l.Type, &l.Name, &l.ParentID, &l.Lat, &l.Lon); err != nil {
			return nil, fmt.Errorf("scan city: %w", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// ListNeighbourhoods returns the children of a location (a city's
// neighbourhoods). Unknown parents yield nil,nil.
func (r *PostgresRepository) ListNeighbourhoods(ctx context.Context, parentID string) ([]model.Location, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT id, type, name, parent_id, lat, lon FROM locations
		 WHERE parent_id = $1 ORDER BY name`, parentID)
	if err != nil {
		return nil, fmt.Errorf("list neighbourhoods: %w", err)
	}
	defer rows.Close()

	var out []model.Location
	for rows.Next() {
		var l model.Location
		if err := rows.Scan(&l.ID, &l.Type, &l.Name, &l.ParentID, &l.Lat, &l.Lon); err != nil {
			return nil, fmt.Errorf("scan neighbourhood: %w", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// LocationExists reports whether the location id is known (covers both cities
// and neighbourhoods in the unified table).
func (r *PostgresRepository) LocationExists(ctx context.Context, id string) (bool, error) {
	var ok bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM locations WHERE id=$1)`, id).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("location exists: %w", err)
	}
	return ok, nil
}

// AllLocations returns every taxonomy row that has coordinates (the country,
// counties, cities and neighbourhoods). The street loader needs the whole set at
// once to assign each street to its nearest seeded location — the vocabulary the
// sell page actually offers — rather than walking cities and their children
// one query at a time.
func (r *PostgresRepository) AllLocations(ctx context.Context) ([]model.Location, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT id, type, name, parent_id, lat, lon FROM locations
		 WHERE lat IS NOT NULL AND lon IS NOT NULL
		 ORDER BY type, id`)
	if err != nil {
		return nil, fmt.Errorf("all locations: %w", err)
	}
	defer rows.Close()

	var out []model.Location
	for rows.Next() {
		var loc model.Location
		if err := rows.Scan(&loc.ID, &loc.Type, &loc.Name, &loc.ParentID, &loc.Lat, &loc.Lon); err != nil {
			return nil, fmt.Errorf("scan location: %w", err)
		}
		out = append(out, loc)
	}
	return out, rows.Err()
}

// LocationByID returns one taxonomy row, or nil when the id is unknown. The
// service uses it to sanity-check a submitted pin against the listing's own
// location (a pin 300 km away from the chosen city is a client bug or a
// tampered request, not a real listing).
func (r *PostgresRepository) LocationByID(ctx context.Context, id string) (*model.Location, error) {
	var loc model.Location
	err := r.pool.QueryRow(ctx,
		`SELECT id, type, name, parent_id, lat, lon FROM locations WHERE id=$1`, id).
		Scan(&loc.ID, &loc.Type, &loc.Name, &loc.ParentID, &loc.Lat, &loc.Lon)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("location by id: %w", err)
	}
	return &loc, nil
}

type scanner interface {
	Scan(dest ...any) error
}

// ListCategoryManufacturers returns the vehicle-catalog manufacturers mapped
// to a category (ordered by name). Categories with no mapping yield an empty
// (non-nil) list — the sell page treats that as "no catalog for this
// category".
func (r *PostgresRepository) ListCategoryManufacturers(ctx context.Context, categoryID string) ([]model.Manufacturer, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT m.id, m.name, m.group_name,
		       EXISTS(SELECT 1 FROM models mo
		              WHERE mo.manufacturer_id = m.id
		                AND mo.category_id = cm.category_id)
		FROM manufacturers m
		JOIN category_manufacturers cm ON cm.manufacturer_id = m.id
		WHERE cm.category_id = $1
		ORDER BY m.name`, categoryID)
	if err != nil {
		return nil, fmt.Errorf("list category manufacturers: %w", err)
	}
	defer rows.Close()

	var out []model.Manufacturer
	for rows.Next() {
		var m model.Manufacturer
		if err := rows.Scan(&m.ID, &m.Name, &m.GroupName, &m.HasModels); err != nil {
			return nil, fmt.Errorf("scan manufacturer: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ManufacturerExists reports whether the manufacturer id is known.
func (r *PostgresRepository) ManufacturerExists(ctx context.Context, id int64) (bool, error) {
	var ok bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM manufacturers WHERE id=$1)`, id).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("manufacturer exists: %w", err)
	}
	return ok, nil
}

// ListManufacturerModels returns the models of a manufacturer inside ONE
// category (ordered by name, then start year). The category scoping matters
// because a manufacturer can span several categories (Apple → phones +
// laptops); the sell/search cascades always resolve models per category.
func (r *PostgresRepository) ListManufacturerModels(ctx context.Context, categoryID string, manufacturerID int64) ([]model.VehicleModel, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, category_id, manufacturer_id, name, year_start, year_end
		FROM models
		WHERE category_id = $1 AND manufacturer_id = $2
		ORDER BY name, year_start`, categoryID, manufacturerID)
	if err != nil {
		return nil, fmt.Errorf("list manufacturer models: %w", err)
	}
	defer rows.Close()

	var out []model.VehicleModel
	for rows.Next() {
		var m model.VehicleModel
		if err := rows.Scan(&m.ID, &m.CategoryID, &m.ManufacturerID, &m.Name, &m.YearStart, &m.YearEnd); err != nil {
			return nil, fmt.Errorf("scan model: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ModelExists reports whether the model id is known.
func (r *PostgresRepository) ModelExists(ctx context.Context, id int64) (bool, error) {
	var ok bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM models WHERE id=$1)`, id).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("model exists: %w", err)
	}
	return ok, nil
}

// ListModelEngines returns the engine variants of a model, grouped by their
// flattened generation line.
func (r *PostgresRepository) ListModelEngines(ctx context.Context, modelID int64) ([]model.VehicleEngine, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, model_id, label, generation, fuel, gearbox, drive_type,
		       engine_size_cm3, power_hp, cylinders_count, consumption_l100, torque_nm
		FROM engines
		WHERE model_id = $1
		ORDER BY generation, id`, modelID)
	if err != nil {
		return nil, fmt.Errorf("list model engines: %w", err)
	}
	defer rows.Close()

	var out []model.VehicleEngine
	for rows.Next() {
		var e model.VehicleEngine
		if err := rows.Scan(&e.ID, &e.ModelID, &e.Label, &e.Generation, &e.Fuel, &e.Gearbox,
			&e.DriveType, &e.EngineSizeCm3, &e.PowerHp, &e.CylindersCount, &e.ConsumptionL100, &e.TorqueNm); err != nil {
			return nil, fmt.Errorf("scan engine: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func scanListing(s scanner) (*model.Listing, error) {
	var l model.Listing
	var attrs []byte
	var categoryName, locationName string
	err := s.Scan(&l.ID, &l.SellerID, &l.Title, &l.Description, &l.PriceCents, &l.Condition, &l.CategoryID,
		&l.LocationID, &attrs, &l.ImageURLs, &l.Status, &l.Views, &l.CreatedAt, &l.UpdatedAt,
		&categoryName, &locationName, &l.Lat, &l.Lon, &l.LocationType, &l.Street,
		&l.PinLat, &l.PinLon, &l.PinSourceStored,
		&l.DurationDays, &l.ExpiresAt, &l.VisibleUntil, &l.PausedUntil, &l.SoldAt, &l.SuspendedAt,
		&l.SuspensionReason, &l.SoldToUserID, &l.SaleConfirmedAt, &l.ReservedUntil)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("scan listing: %w", err)
	}
	l.Category = categoryName
	l.Location = locationName
	// Pin resolution — the single place lat/lon become the pinpoint every
	// consumer draws: REST reads, and the events published off them (which is
	// what the Meilisearch _geo that map geo-filters use is built from). A
	// stored pin (the seller's own, or a street-level one) wins outright and is
	// never spread — it is the truth. Everything else gets the location centroid
	// spread deterministically per listing so listings sharing a location stop
	// stacking on one marker; rows without coords stay nil (no pin). See
	// docs/plans/listing-pins.md.
	switch {
	case l.PinLat != nil && l.PinLon != nil:
		lat, lon := *l.PinLat, *l.PinLon
		l.Lat, l.Lon = &lat, &lon
		l.PinSource = l.PinSourceStored
		if l.PinSource == "" {
			// Defensive: a pinned row must carry its provenance, and "seller" is
			// the only source that needs no help from the street table.
			l.PinSource = model.PinSourceSeller
		}
	case l.Lat != nil && l.Lon != nil:
		lat, lon := model.ApproximatePin(l.ID, *l.Lat, *l.Lon, l.LocationType)
		l.Lat, l.Lon = &lat, &lon
		l.PinSource = model.PinSourceLocation
	default:
		l.PinSource = model.PinSourceLocation
	}
	if len(attrs) > 0 {
		if err := json.Unmarshal(attrs, &l.Attributes); err != nil {
			return nil, fmt.Errorf("unmarshal attributes: %w", err)
		}
	}
	if l.Attributes == nil {
		l.Attributes = map[string]string{}
	}
	return &l, nil
}

// streetParam turns an empty street into NULL (the column is nullable and
// "not set" should read back as "" via COALESCE, not as a literal empty row).
func streetParam(street string) any {
	if street == "" {
		return nil
	}
	return street
}

// pinSourceParam does the same for pin_source: "no pin" is NULL, so
// `pin_source IS NULL` stays the single unambiguous test for "this listing has
// no stored pin".
func pinSourceParam(source string) any {
	if source == "" {
		return nil
	}
	return source
}

// noteParam turns "no note" into NULL: a report that says nothing reads back as
// "" through COALESCE, and `note IS NULL` stays the unambiguous test for "the
// reporter wrote nothing", which a moderator may well want to filter on.
func noteParam(note string) any {
	if note == "" {
		return nil
	}
	return note
}

// --- lifecycle transitions ---

// Every state change is ONE statement whose WHERE clause names the state it
// expects to find. That single rule buys three things: two writers on the same
// row (a seller action and the sweeper) serialise instead of losing an update —
// the loser is a no-op, not a corrupted row; a retry is harmless; and the
// deadlines of a state change are computed by the same database clock that
// compares them (D3), never by an app clock on a possibly-different machine.
//
// The transitions return whether they applied. Callers treat false as
// "somebody else moved this row first" and answer 409, so a lost race is
// visible instead of silent.

// SetSold marks a listing sold. From the seller's point of view this ends the
// offer but not the advertising: visible_until becomes sold_at + the grace
// window, which is what keeps a sold ad in search (and badged "Prodano") for a
// day and then takes it out with no job involved (D1). A pause is cleared: a
// sold listing is not coming back.
// buyerID is the person the seller says bought it ("" = not saying, i.e. sold
// to somebody else). It is recorded, not trusted: see SaleConfirmedAt.
//
// reserved_until is cleared in the same statement: a hold on an ad that has just
// been sold is not a hold, and the derived state says so anyway (sold wins over
// reserved) — this is what stops the deadline coming back to life if the listing
// is ever renewed. The reservation ROW is ended separately, by the service,
// because that is where the event and the buyer's letter come from.
func (r *PostgresRepository) SetSold(ctx context.Context, id, buyerID string) (bool, error) {
	return r.exec1(ctx, `sold`,
		`UPDATE listings SET status = 'sold',
		   sold_at = NOW(),
		   visible_until = NOW() + make_interval(secs => $2),
		   paused_until = NULL,
		   reserved_until = NULL,
		   sold_to_user_id = $3,
		   sale_confirmed_at = NULL,
		   updated_at = NOW()
		 WHERE id = $1 AND status IN ('active', 'paused')`,
		id, int(model.SoldSearchGrace/time.Second), buyerParam(buyerID))
}

// SetPaused hides a listing for a seller's holiday of the given number of days
// (1/3/7, validated by the service). The pause FREEZES the remaining duration
// (D4): because its length is known up front, the deadline is extended by
// exactly the pause at pause time — a seller who takes a week off does not lose
// a week of their 30 days. An unlimited listing (expires_at IS NULL) stays
// unlimited.
func (r *PostgresRepository) SetPaused(ctx context.Context, id string, days int) (bool, error) {
	return r.exec1(ctx, `pause`,
		`UPDATE listings SET status = 'paused',
		   paused_until = NOW() + make_interval(days => $2),
		   expires_at = CASE WHEN expires_at IS NULL THEN NULL
		                     ELSE expires_at + make_interval(days => $2) END,
		   visible_until = CASE WHEN expires_at IS NULL THEN NULL
		                        ELSE expires_at + make_interval(days => $2) END,
		   reserved_until = NULL,
		   updated_at = NOW()
		 WHERE id = $1 AND status = 'active'`,
		id, days)
}

// Resume returns a paused listing to active before its holiday ends, handing
// back the days the seller did not use: expires_at loses exactly the remainder
// of the pause (GREATEST(...) so a sweep that has not run yet cannot ADD time),
// which puts the deadline back within a second of where it was. The automatic
// resume in ResumeDue deliberately does NOT do this — the extension was already
// applied when the pause started.
func (r *PostgresRepository) Resume(ctx context.Context, id string) (bool, error) {
	return r.exec1(ctx, `resume`,
		`UPDATE listings SET status = 'active',
		   expires_at = CASE WHEN expires_at IS NULL THEN NULL
		                     ELSE expires_at - GREATEST(paused_until - NOW(), INTERVAL '0') END,
		   visible_until = CASE WHEN expires_at IS NULL THEN NULL
		                        ELSE expires_at - GREATEST(paused_until - NOW(), INTERVAL '0') END,
		   paused_until = NULL,
		   updated_at = NOW()
		 WHERE id = $1 AND status = 'paused'`,
		id)
}

// SetRemoved takes a listing off the board for good. `removed` is terminal: it
// is the only state that leaves the search index, and it cannot be published
// again (D7) — the seller publishes a new listing instead, which is what keeps
// "ukljoneno" honest.
//
// `sold` is deliberately NOT accepted: a sold listing goes away on its own
// (RemoveStaleSold), and letting a seller delete the ad a buyer just confirmed
// would turn the confirmation into decoration. Any row that is not in one of
// these states reports "not applied", which the service answers with a 409.
func (r *PostgresRepository) SetRemoved(ctx context.Context, id string) (bool, error) {
	return r.exec1(ctx, `remove`,
		`UPDATE listings SET status = 'removed', paused_until = NULL, reserved_until = NULL, updated_at = NOW()
		 WHERE id = $1 AND status IN ('active', 'expired', 'paused')`,
		id)
}

// Renew publishes an expired listing again with a fresh duration (D7), in one
// statement: status, the new deadline, the advertising deadline that follows it
// and the cleared sale/pause bookkeeping. `duration_days = 0` means unlimited,
// which is why both deadlines are written from the same CASE — the D4b
// invariant ("visible_until equals expires_at while active") holds on the way
// out of this statement as well.
//
// Only an expired listing renews. `removed` is final, and everything else is
// already live: the service answers 409 for those. The WHERE also accepts an
// `active` row whose deadline has already passed — between the deadline and the
// next sweeper tick such a listing reads as "istekao" to its seller, and
// refusing the button they are looking at would be a lie about what the API
// already told them.
func (r *PostgresRepository) Renew(ctx context.Context, id string, durationDays int) (bool, error) {
	return r.exec1(ctx, `renew`,
		`UPDATE listings SET status = 'active',
		   duration_days = $2,
		   expires_at = CASE WHEN $2::int = 0 THEN NULL
		                     ELSE NOW() + make_interval(days => $2::int) END,
		   visible_until = CASE WHEN $2::int = 0 THEN NULL
		                        ELSE NOW() + make_interval(days => $2::int) END,
		   paused_until = NULL,
		   sold_at = NULL,
		   reserved_until = NULL,
		   updated_at = NOW()
		 WHERE id = $1 AND (status = 'expired'
		   OR (status = 'active' AND expires_at IS NOT NULL AND expires_at <= NOW()))`,
		id, durationDays)
}

// Suspend puts a listing under moderation (D4c): it disappears from every read
// and its clock STOPS. suspended_at records when the review started and
// expires_at is left exactly as it was, because the length of a review is not
// known in advance — the remaining duration is restored on approval instead.
// Only an active listing can be suspended: a paused or sold one is not on offer
// and an expired one has nothing left to freeze.
func (r *PostgresRepository) Suspend(ctx context.Context, id, reason string) (bool, error) {
	return r.exec1(ctx, `suspend`,
		`UPDATE listings SET status = 'suspended',
		   suspended_at = NOW(),
		   suspension_reason = $2,
		   paused_until = NULL,
		   reserved_until = NULL,
		   updated_at = NOW()
		 WHERE id = $1 AND status = 'active'`,
		id, reasonParam(reason))
}

// Approve restores a suspended listing to active with exactly the days it had
// when the review started: expires_at = NOW() + (expires_at - suspended_at).
// Nothing was ticking while it was hidden, so a listing suspended with five
// days left comes back with five days left however long the review took. An
// unlimited listing (expires_at IS NULL) stays unlimited.
func (r *PostgresRepository) Approve(ctx context.Context, id string) (bool, error) {
	return r.exec1(ctx, `approve`,
		`UPDATE listings SET status = 'active',
		   expires_at = CASE WHEN expires_at IS NULL THEN NULL
		                     ELSE NOW() + (expires_at - suspended_at) END,
		   visible_until = CASE WHEN expires_at IS NULL THEN NULL
		                        ELSE NOW() + (expires_at - suspended_at) END,
		   suspended_at = NULL,
		   suspension_reason = NULL,
		   updated_at = NOW()
		 WHERE id = $1 AND status = 'suspended' AND suspended_at IS NOT NULL`,
		id)
}

// Reject ends a review by removing the listing. The moderator's reason is kept
// (the seller should be told why, once, rather than left with a bare
// "uklonjeno") while suspended_at is cleared: the row is no longer under
// review, it is gone.
func (r *PostgresRepository) Reject(ctx context.Context, id, reason string) (bool, error) {
	return r.exec1(ctx, `reject`,
		`UPDATE listings SET status = 'removed',
		   suspended_at = NULL,
		   suspension_reason = COALESCE($2, suspension_reason),
		   reserved_until = NULL,
		   updated_at = NOW()
		 WHERE id = $1 AND status = 'suspended'`,
		id, reasonParam(reason))
}

// UpdateEditable writes the only two fields a published listing still accepts
// (D5). Suspended rows refuse every seller write, so the guard that the service
// checks is repeated here: the state a service read a moment ago and the state
// this statement sees cannot disagree.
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
// The sweeper materialises the two state changes that time performs, so the
// stored status agrees with what every read already reports: `active →
// expired` when the duration runs out, and `paused → active` when a holiday
// ends. Nothing else: `sold` needs no sweep (leaving search is a deadline, not
// a state change), `removed` is a seller action, and `suspended` is NEVER
// touched — a review has no deadline, which is what "a suspended listing cannot
// expire" means in code (the query below only looks at `active` rows).
//
// Both statements are idempotent and batched, and both key on the semantic
// deadline (expires_at, paused_until) rather than on visible_until: the sweep
// expresses "the duration ended", not "stop advertising". Partial indexes make
// each a plain index scan whose cost is proportional to the rows DUE, not to
// the size of the table. A second pass with the same clock changes nothing.

// defaultSweepBatch caps how many rows one statement flips.
const defaultSweepBatch = 500

// ExpireDue flips up to limit due `active` listings to `expired` and returns
// their ids. A nil now means "the database decides" (production: one clock); a
// pinned now is how tests run a sweep weeks into the future without waiting.
func (r *PostgresRepository) ExpireDue(ctx context.Context, now *time.Time, limit int) ([]string, error) {
	if limit <= 0 {
		limit = defaultSweepBatch
	}
	rows, err := r.pool.Query(ctx,
		`WITH due AS (
		   SELECT id FROM listings
		    WHERE status = 'active' AND expires_at IS NOT NULL
		      AND expires_at <= COALESCE($1::timestamptz, NOW())
		    ORDER BY expires_at
		    LIMIT $2
		    FOR UPDATE SKIP LOCKED
		 )
		 UPDATE listings l SET status = 'expired', reserved_until = NULL, updated_at = NOW()
		   FROM due WHERE l.id = due.id
		 RETURNING l.id`, now, limit)
	if err != nil {
		return nil, fmt.Errorf("expire due listings: %w", err)
	}
	return collectIDs(rows)
}

// ResumeDue ends holidays that are over: up to limit `paused` listings go back
// to `active` with paused_until cleared. It deliberately does NOT touch
// expires_at — the pause extension was applied when the pause started (D4), and
// touching it here would extend the listing twice.
func (r *PostgresRepository) ResumeDue(ctx context.Context, now *time.Time, limit int) ([]string, error) {
	if limit <= 0 {
		limit = defaultSweepBatch
	}
	rows, err := r.pool.Query(ctx,
		`WITH due AS (
		   SELECT id FROM listings
		    WHERE status = 'paused' AND paused_until IS NOT NULL
		      AND paused_until <= COALESCE($1::timestamptz, NOW())
		    ORDER BY paused_until
		    LIMIT $2
		    FOR UPDATE SKIP LOCKED
		 )
		 UPDATE listings l SET status = 'active', paused_until = NULL, updated_at = NOW()
		   FROM due WHERE l.id = due.id
		 RETURNING l.id`, now, limit)
	if err != nil {
		return nil, fmt.Errorf("resume due listings: %w", err)
	}
	return collectIDs(rows)
}

// sweepLockKey is this service's advisory-lock key (an arbitrary constant that
// must never change while an old replica could still hold it).
const sweepLockKey int64 = 0x656d7074696f

// TrySweepLock takes a session-level advisory lock so that only one replica
// sweeps at a time. It returns a release function and whether the lock was
// acquired — (nil, false, nil) means another replica is already sweeping and
// this tick should simply be skipped, which is not an error.
//
// The lock is held on one pooled connection for the duration of the pass and
// released explicitly; a crashed sweeper drops the connection with it, so a
// dead process can never block the next tick.
func (r *PostgresRepository) TrySweepLock(ctx context.Context) (func(context.Context), bool, error) {
	conn, err := r.pool.Acquire(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("acquire sweep connection: %w", err)
	}
	var got bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, sweepLockKey).Scan(&got); err != nil {
		conn.Release()
		return nil, false, fmt.Errorf("try advisory lock: %w", err)
	}
	if !got {
		conn.Release()
		return nil, false, nil
	}
	release := func(ctx context.Context) {
		// Unlock on the SAME connection, then hand it back to the pool. A
		// failure here is not fatal: releasing the connection ends the session
		// lock anyway once the pool closes it.
		_, _ = conn.Exec(ctx, `SELECT pg_advisory_unlock($1)`, sweepLockKey)
		conn.Release()
	}
	return release, true, nil
}

// DocCounts counts, per root category, the listings that own a search document
// (every row that is not removed — D6 mirrors hidden states rather than
// deleting them). `make verify-search` compares these numbers with the index's
// document count; that check is possible only because the projection keeps one
// document per non-removed listing.
func (r *PostgresRepository) DocCounts(ctx context.Context) (map[string]int, error) {
	rows, err := r.pool.Query(ctx, `
		WITH RECURSIVE roots(id, parent_id, root) AS (
			SELECT id, parent_id, id FROM categories WHERE parent_id IS NULL
			UNION ALL
			SELECT c.id, c.parent_id, r.root FROM categories c JOIN roots r ON c.parent_id = r.id
		)
		SELECT roots.root, count(*)
		FROM listings l
		JOIN roots ON roots.id = l.category_id
		WHERE l.status <> 'removed'
		GROUP BY roots.root
		ORDER BY roots.root`)
	if err != nil {
		return nil, fmt.Errorf("doc counts: %w", err)
	}
	defer rows.Close()

	out := map[string]int{}
	for rows.Next() {
		var root string
		var n int
		if err := rows.Scan(&root, &n); err != nil {
			return nil, fmt.Errorf("scan doc count: %w", err)
		}
		out[root] = n
	}
	return out, rows.Err()
}

// exec1 runs a single-statement transition and reports whether it changed a row
// (false = the expected state was not there any more).
func (r *PostgresRepository) exec1(ctx context.Context, name, query string, args ...any) (bool, error) {
	tag, err := r.pool.Exec(ctx, query, args...)
	if err != nil {
		return false, fmt.Errorf("%s listing: %w", name, err)
	}
	return tag.RowsAffected() == 1, nil
}

// reasonParam turns an empty moderation reason into NULL: "no reason given" and
// "the moderator wrote nothing" should not be two different rows.
func reasonParam(reason string) any {
	if reason == "" {
		return nil
	}
	return reason
}

// collectIDs drains an id-returning query.
func collectIDs(rows pgx.Rows) ([]string, error) {
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan id: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// --- confirmed sales and the take-down quota ---

// The shape of the sale flow, and why it is two statements and not one:
//
//  1. The seller marks the listing sold and may pick WHICH of the people who
//     messaged them bought it (`sold_to_user_id`). That alone proves nothing —
//     the seller could name anyone.
//  2. That buyer confirms the transaction in the chat (`sale_confirmed_at`).
//     The confirmation is what counts, and it is the buyer's own authenticated
//     action, so no seller can inflate their own record.
//
// A seller's verified sales are then the number of DISTINCT buyers they have
// confirmed sales with: five sales to two people is two verified sales, not
// five. That count is deliberately NOT computed here. Every confirmation is
// published as sales.confirmed and auth-service projects it into its own
// verified_sales table, whose PRIMARY KEY (seller_id, buyer_id) makes the
// distinctness a property of storage; a COUNT(DISTINCT …) on this side was the
// same rule implemented a second time, with no caller to keep it honest.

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

// RemoveStaleSold takes sold listings off the board once they have been sold for
// `after` — the cleanup the user asked for ("there is no logic to remove the sold
// listing"). A sold ad has done its job: the 24 h grace is long over, the chat
// has settled, and leaving it in the working set forever is what makes the
// catalogue grow without bound. Removal is the state that also deletes the
// search document, so this is the one pass that keeps the INDEX from growing
// with finished ads.
//
// It writes nothing into listing_removals: that ledger exists to ration what the
// SELLER does, and a system cleanup must not spend the seller's allowance.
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

// buyerParam turns "no buyer named" into NULL: "sold to somebody else" and "the
// seller skipped the question" must not look like two different rows.
func buyerParam(buyerID string) any {
	if buyerID == "" {
		return nil
	}
	return buyerID
}

// --- streets ---

// streetNormExpr normalizes a street name for matching — ONE definition, used
// both when streets are loaded and when they are looked up, so the two sides
// can never disagree. Postgres does the work (not Go) because `unaccent` knows
// far more characters than a hand-written table would, and Croatian sellers
// type diacritics inconsistently ("crnomerec" for "Črnomerec").
//
// The %s is the SQL expression holding the raw name.
const streetNormExpr = `regexp_replace(unaccent(lower(%s)), '\s+', ' ', 'g')`

// streetIngestDDL is the scratch table ReplaceStreets loads through: a temp
// table keeps ~80k rows out of a single parameter list (Postgres has a limit on
// bind parameters) and makes the prune a set operation instead of an ANY(...)
// over tens of thousands of literals.
const streetIngestDDL = `CREATE TEMP TABLE street_ingest (
	id            TEXT PRIMARY KEY,
	city_id       TEXT NOT NULL,
	name          TEXT NOT NULL,
	lat           DOUBLE PRECISION NOT NULL,
	lon           DOUBLE PRECISION NOT NULL,
	segment_count INT NOT NULL
) ON COMMIT DROP`

// ReplaceStreets converges the streets table to exactly the given rows: new
// rows are inserted, existing ids are updated, and anything not in the input is
// deleted — the same upsert-and-prune contract the seeders follow, so re-running
// the loader can never leave stale streets behind.
//
// Ids are deterministic (see the loader), so a re-load of the same extract
// updates rows in place and a listing's `street_id` keeps pointing at the same
// street. Returns how many rows were loaded and how many were pruned.
func (r *PostgresRepository) ReplaceStreets(ctx context.Context, rows []model.Street) (loaded, pruned int, err error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("begin streets load: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, streetIngestDDL); err != nil {
		return 0, 0, fmt.Errorf("create street_ingest: %w", err)
	}
	copied, err := tx.CopyFrom(ctx,
		pgx.Identifier{"street_ingest"},
		[]string{"id", "city_id", "name", "lat", "lon", "segment_count"},
		pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
			s := rows[i]
			return []any{s.ID, s.CityID, s.Name, s.Lat, s.Lon, s.SegmentCount}, nil
		}))
	if err != nil {
		return 0, 0, fmt.Errorf("copy streets: %w", err)
	}

	// name_norm is computed here, by the database, through the same expression
	// the lookup uses.
	if _, err := tx.Exec(ctx, `
		INSERT INTO streets (id, city_id, name, name_norm, lat, lon, segment_count)
		SELECT k.id, k.city_id, k.name, `+fmt.Sprintf(streetNormExpr, "k.name")+`, k.lat, k.lon, k.segment_count
		FROM street_ingest k
		ON CONFLICT (id) DO UPDATE SET
			city_id = EXCLUDED.city_id, name = EXCLUDED.name, name_norm = EXCLUDED.name_norm,
			lat = EXCLUDED.lat, lon = EXCLUDED.lon, segment_count = EXCLUDED.segment_count`); err != nil {
		return 0, 0, fmt.Errorf("upsert streets: %w", err)
	}

	tag, err := tx.Exec(ctx, `DELETE FROM streets WHERE id NOT IN (SELECT id FROM street_ingest)`)
	if err != nil {
		return 0, 0, fmt.Errorf("prune streets: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, 0, fmt.Errorf("commit streets load: %w", err)
	}
	return int(copied), int(tag.RowsAffected()), nil
}

// SearchStreets suggests street names within one city, best match first.
//
// The scope is the city **plus its neighbourhoods**: a street is assigned to the
// seeded row it is nearest to, and inside a city that has neighbourhood rows
// nearly everything lands on a neighbourhood (Zagreb: 236 streets on the city
// row, 5 077 across its ten neighbourhoods) — so a seller who picked only
// "Zagreb" would otherwise see almost nothing.
//
// One row per street NAME: a street mapped in disconnected stretches (Ilica in
// Zagreb exists as three, separated by gaps larger than the loader's merge
// radius) would otherwise fill the dropdown with three identical-looking
// entries. The longest stretch wins, and the seller places the exact pin by
// dragging — which is the whole point of the picker.
//
// Ranking (all on the normalized form, so diacritics are optional): exact name,
// then name-prefix, then trigram similarity, then the number of OSM segments
// merged into the street, then alphabetical — so "ilica" ranks "Ilica" above
// "Ulica Ilice", and a street mapped in many pieces beats a one-segment namesake.
func (r *PostgresRepository) SearchStreets(ctx context.Context, cityID, q string, limit int) ([]model.Street, error) {
	if limit <= 0 || limit > 50 {
		limit = 8
	}
	rows, err := r.pool.Query(ctx, `
		WITH norm AS (SELECT `+fmt.Sprintf(streetNormExpr, "$2::text")+` AS q),
		scope AS (
			SELECT $1::text AS id
			UNION ALL
			SELECT id FROM locations WHERE parent_id = $1
		),
		candidates AS (
			SELECT s.id, s.city_id, s.name, s.name_norm, s.lat, s.lon, s.segment_count,
			       row_number() OVER (PARTITION BY s.name_norm ORDER BY s.segment_count DESC, s.name) AS rn
			FROM streets s, norm
			WHERE s.city_id IN (SELECT id FROM scope) AND s.name_norm LIKE '%' || norm.q || '%'
		)
		SELECT c.id, c.city_id, c.name, c.name_norm, c.lat, c.lon, c.segment_count
		FROM candidates c, norm
		WHERE c.rn = 1
		ORDER BY
			(c.name_norm = norm.q) DESC,
			(c.name_norm LIKE norm.q || '%') DESC,
			similarity(c.name_norm, norm.q) DESC,
			c.segment_count DESC,
			c.name
		LIMIT $3`, cityID, q, limit)
	if err != nil {
		return nil, fmt.Errorf("search streets: %w", err)
	}
	defer rows.Close()

	var out []model.Street
	for rows.Next() {
		var s model.Street
		if err := rows.Scan(&s.ID, &s.CityID, &s.Name, &s.NameNorm, &s.Lat, &s.Lon, &s.SegmentCount); err != nil {
			return nil, fmt.Errorf("scan street: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// CountStreets reports how many streets are loaded (used by the loader's
// summary and by tests).
func (r *PostgresRepository) CountStreets(ctx context.Context) (int, error) {
	var n int
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM streets`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count streets: %w", err)
	}
	return n, nil
}
