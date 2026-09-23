package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/jackc/pgx/v5"
)

// listingCols are the writable listings columns (used by INSERT/UPDATE). New
// columns go at the END so INSERT/UPDATE placeholder numbering only grows. The last
// seven are the lifecycle columns, written only by the lifecycle transitions —
// never by the seller's edit, which touches price and description alone.
const listingCols = `id, seller_id, title, description, price_cents, condition, category_id, location_id, attributes, image_urls, status, street, created_at, updated_at, pin_lat, pin_lon, pin_source, duration_days, expires_at, visible_until, paused_until, sold_at, suspended_at, suspension_reason`

// listingSelectCols adds the JOIN-resolved display fields: category name, location
// name, the location row's centroid and type, plus the listing's own stored pin
// columns. lat/lon are the raw centroid here — scanListing turns them into the
// listing's resolved PIN. COALESCE keeps pre-street/pre-pin NULL columns reading
// back as "". The scan order in scanListing must match this list exactly.
const listingSelectCols = `l.id, l.seller_id, l.title, l.description, l.price_cents, l.condition, l.category_id, l.location_id, l.attributes, l.image_urls, l.status, l.views, l.created_at, l.updated_at, c.name, loc.name, loc.lat, loc.lon, loc.type, COALESCE(l.street, ''), l.pin_lat, l.pin_lon, COALESCE(l.pin_source, ''), l.duration_days, l.expires_at, l.visible_until, l.paused_until, l.sold_at, l.suspended_at, COALESCE(l.suspension_reason, ''), l.sold_to_user_id, l.sale_confirmed_at, l.reserved_until`

// listingJoinClauses are the two joins every listing read needs, split out from
// listingJoins because the saved page's read starts FROM saved_listings and joins
// listings onto it: one spelling of the joins, two FROM clauses.
const listingJoinClauses = `JOIN categories c ON l.category_id = c.id
	JOIN locations loc ON l.location_id = loc.id`

const listingJoins = `FROM listings l
	` + listingJoinClauses

// idFilter turns an id list into a value pgx can compare against a text[]:
// nil (no filter) must stay NULL rather than an empty array, because "no ids
// asked for" and "asked for nothing" are different questions.
func idFilter(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	return ids
}

type scanner interface {
	Scan(dest ...any) error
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
	// Pin resolution — the single place lat/lon become the pinpoint every consumer
	// draws: REST reads, and the events published off them (which is what the
	// Meilisearch _geo that map geo-filters use is built from). A stored pin wins
	// outright and is never spread — it is the truth. Everything else gets the
	// centroid spread deterministically per listing. Rows without coords stay nil.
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

// streetParam turns an empty street into NULL: "not set" should read back as ""
// via COALESCE, not as a literal empty row.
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

// noteParam turns "no note" into NULL: a report that says nothing reads back as ""
// through COALESCE, and `note IS NULL` stays the unambiguous test for "the reporter
// wrote nothing".
func noteParam(note string) any {
	if note == "" {
		return nil
	}
	return note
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

// buyerParam turns "no buyer named" into NULL: "sold to somebody else" and "the
// seller skipped the question" must not look like two different rows.
func buyerParam(buyerID string) any {
	if buyerID == "" {
		return nil
	}
	return buyerID
}
