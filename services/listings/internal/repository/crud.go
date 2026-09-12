package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// listingCols are the writable listings columns (used by INSERT/UPDATE). New
// columns go at the END so INSERT/UPDATE placeholder numbering only grows.
const listingCols = `id, seller_id, title, description, price_cents, condition, category_id, location_id, attributes, image_urls, status, street, created_at, updated_at, pin_lat, pin_lon, pin_source`

// listingSelectCols adds the JOIN-resolved display fields: category name,
// location name, the location row's centroid and type, plus the listing's own
// stored pin columns. lat/lon are the raw centroid here — scanListing turns them
// into the listing's resolved PIN (a seller-placed point when there is one,
// otherwise a deterministic per-listing spread; see docs/plans/listing-pins.md).
// COALESCE keeps pre-street / pre-pin rows (NULL columns) reading back as "".
const listingSelectCols = `l.id, l.seller_id, l.title, l.description, l.price_cents, l.condition, l.category_id, l.location_id, l.attributes, l.image_urls, l.status, l.views, l.created_at, l.updated_at, c.name, loc.name, loc.lat, loc.lon, loc.type, COALESCE(l.street, ''), l.pin_lat, l.pin_lon, COALESCE(l.pin_source, '')`

const listingJoins = `FROM listings l
	JOIN categories c ON l.category_id = c.id
	JOIN locations loc ON l.location_id = loc.id`

// CreateReport inserts a report row. A duplicate (listing_id, reporter_id)
// surfaces as sharederrors.ErrConflict.
func (r *PostgresRepository) CreateReport(ctx context.Context, rep *model.Report) error {
	_, err := r.pool.Exec(ctx,
		`INSERT INTO reports (id, listing_id, reporter_id, reason, created_at) VALUES ($1, $2, $3, $4, $5)`,
		rep.ID, rep.ListingID, rep.ReporterID, rep.Reason, rep.CreatedAt,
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

func (r *PostgresRepository) CreateListing(ctx context.Context, l *model.Listing) error {
	attrs, err := json.Marshal(l.Attributes)
	if err != nil {
		return fmt.Errorf("marshal attributes: %w", err)
	}
	_, err = r.pool.Exec(ctx,
		`INSERT INTO listings (`+listingCols+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`,
		l.ID, l.SellerID, l.Title, l.Description, l.PriceCents, l.Condition, l.CategoryID, l.LocationID,
		attrs, l.ImageURLs, l.Status, streetParam(l.Street), l.CreatedAt, l.UpdatedAt,
		l.PinLat, l.PinLon, pinSourceParam(l.PinSourceStored))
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

func (r *PostgresRepository) List(ctx context.Context, locationID, categoryID string) ([]model.Listing, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+listingSelectCols+` `+listingJoins+`
		 WHERE l.status <> 'archived' AND ($1 = '' OR l.location_id = $1) AND ($2 = '' OR l.category_id = $2)
		 ORDER BY l.created_at DESC`, locationID, categoryID)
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

func (r *PostgresRepository) Update(ctx context.Context, l *model.Listing) error {
	attrs, err := json.Marshal(l.Attributes)
	if err != nil {
		return fmt.Errorf("marshal attributes: %w", err)
	}
	_, err = r.pool.Exec(ctx,
		`UPDATE listings SET title=$2, description=$3, price_cents=$4, condition=$5, category_id=$6, location_id=$7,
		 attributes=$8, image_urls=$9, status=$10, street=$11, pin_lat=$12, pin_lon=$13, pin_source=$14,
		 updated_at=$15 WHERE id=$1`,
		l.ID, l.Title, l.Description, l.PriceCents, l.Condition, l.CategoryID, l.LocationID,
		attrs, l.ImageURLs, l.Status, streetParam(l.Street),
		l.PinLat, l.PinLon, pinSourceParam(l.PinSourceStored), l.UpdatedAt)
	if err != nil {
		return fmt.Errorf("update listing: %w", err)
	}
	return nil
}

// ListForReindex keyset-pages the listings that own a search document
// (archived listings are deleted from the index, so they are skipped) for the
// one-shot republish tool behind `make republish`. Paging on (created_at, id)
// keeps a full run off one giant query: pass the previous page's last row, or
// the zero values for the first page. Rows come back through scanListing, so
// each one carries its resolved pin — which is what makes the search index
// agree with the API after a pin change.
func (r *PostgresRepository) ListForReindex(ctx context.Context, afterCreatedAt time.Time, afterID string, limit int) ([]model.Listing, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+listingSelectCols+` `+listingJoins+`
		 WHERE l.status <> 'archived' AND (l.created_at, l.id) > ($1, $2)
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

func (r *PostgresRepository) SetStatus(ctx context.Context, id, status string) error {
	tag, err := r.pool.Exec(ctx, `UPDATE listings SET status=$2, updated_at=NOW() WHERE id=$1`, id, status)
	if err != nil {
		return fmt.Errorf("set status: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return sharederrors.ErrNotFound
	}
	return nil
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
		&l.PinLat, &l.PinLon, &l.PinSourceStored)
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
