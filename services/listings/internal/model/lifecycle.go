package model

import (
	"math"
	"reflect"
	"slices"
	"time"

	"github.com/fv-fer/emptio/internal/pkg/listingstate"
)

// The stored states, plus the one derived one.
//
// These are ALIASES of the shared package's constants rather than a second set of
// string literals: two spellings of "suspended" is exactly the drift the shared
// derivation exists to prevent. `archived` is retired — see
// docs/flows/listing-lifecycle.md.
const (
	StatusActive    = listingstate.StatusActive
	StatusSold      = listingstate.StatusSold
	StatusExpired   = listingstate.StatusExpired
	StatusPaused    = listingstate.StatusPaused    // seller's holiday — returns by itself
	StatusSuspended = listingstate.StatusSuspended // moderator's review — returns by decision
	StatusRemoved   = listingstate.StatusRemoved   // final
	// StatusReserved is derived, never stored: an accepted hold is running on
	// an otherwise active listing. See model.StateOf.
	StatusReserved = listingstate.StatusReserved
)

// SoldSearchGrace is how long a sold listing stays advertised (and badged
// "Prodano") after it is marked sold. One constant, not a per-category setting.
const SoldSearchGrace = 24 * time.Hour

// Duration tiers. `0` means unlimited and is deliberately not `null` on the
// wire: the same body shape serves create and a later paid renewal, and Go's
// *int cannot tell an explicit null from a missing key. Every tier is free until
// the payments phase exists, so every price_cents is 0.
const (
	DurationUnlimited = 0
	DurationDefault   = 30
)

// DurationOption is one tier of GET /api/v1/listings/durations.
type DurationOption struct {
	Days       int   `json:"days"`
	PriceCents int64 `json:"price_cents"`
}

// DurationOptions is the server's authority on the durations it accepts — the
// sell page renders these instead of hard-coding its own list, so the two
// cannot drift.
var DurationOptions = []DurationOption{
	{Days: 30, PriceCents: 0},
	{Days: 60, PriceCents: 0},
	{Days: 90, PriceCents: 0},
	{Days: DurationUnlimited, PriceCents: 0},
}

// ValidDuration reports whether days is one of the tiers above.
func ValidDuration(days int) bool {
	for _, o := range DurationOptions {
		if o.Days == days {
			return true
		}
	}
	return false
}

// PauseDayOptions are the holiday lengths a seller may choose: long enough to
// cover a trip, short enough that a forgotten ad is not hidden for months.
var PauseDayOptions = []int{1, 3, 7}

// ValidPauseDays reports whether days is one of the pause options above.
func ValidPauseDays(days int) bool {
	for _, d := range PauseDayOptions {
		if d == days {
			return true
		}
	}
	return false
}

// ReservationOption is one hold length a buyer may ask for. PriceCents is 0 for
// everything today (the coin price arrives with payments, an INSTANT reservation
// nobody has to accept) and the client renders "Besplatno" from this same field
// rather than hard-coding a tier list of its own.
type ReservationOption struct {
	Days       int   `json:"days"`
	PriceCents int64 `json:"price_cents"`
}

// ReservationOptions is the server's authority on the hold lengths it accepts.
var ReservationOptions = []ReservationOption{
	{Days: 1, PriceCents: 0},
	{Days: 2, PriceCents: 0},
	{Days: 3, PriceCents: 0},
}

// ValidReservationDays reports whether days is one of the tiers above.
func ValidReservationDays(days int) bool {
	for _, o := range ReservationOptions {
		if o.Days == days {
			return true
		}
	}
	return false
}

// ReservationRequestTTL is how long an unanswered request waits before it
// answers itself: 48 hours. The seller is not obliged to reply, and a request
// open forever would keep a buyer waiting on a listing somebody else has since
// bought. The sweeper is what keeps the promise.
const ReservationRequestTTL = 48 * time.Hour

// maxPendingReservations caps how many unanswered requests one listing may
// carry, so a seller who has been away a week opens a readable list rather than
// a hundred rows. It bounds the panel, not the demand: the eleventh request is
// refused and may be made again once some of the first ten are answered.
const maxPendingReservations = 10

// MaxPendingReservations exposes the cap for the service's own use and for the
// tests that assert it.
func MaxPendingReservations() int { return maxPendingReservations }

// SellerStatuses are the statuses a seller may set through
// PATCH /api/v1/listings/{id}/status. `expired` is missing on purpose (a
// deadline expires a listing, a client does not) and so is `suspended` (a
// moderator's state, set through the admin moderation route).
var SellerStatuses = map[string]bool{
	StatusActive:  true,
	StatusSold:    true,
	StatusPaused:  true,
	StatusRemoved: true,
}

// StateOf derives the state a reader should see from the stored status and the
// deadlines, over the SHARED derivation the search consumer calls too: one
// implementation, two callers, tested once. Only `active`, `paused` and a live
// hold can differ from the stored status — see docs/flows/listing-lifecycle.md.
func StateOf(status string, expiresAt, pausedUntil, reservedUntil *time.Time, now time.Time) string {
	return listingstate.StateOf(status, expiresAt, pausedUntil, reservedUntil, now)
}

// VisibleSQL is the Postgres twin of the search index's visibility filter: the
// predicate every public read uses, with the reference instant passed as a query
// parameter (never NOW() inside the fragment) so repository tests can pin the
// clock. nowParam is the placeholder to compare against, e.g. "$3".
//
// It must answer exactly the same question as model.Visible and
// search.BuildFilterFor — see docs/flows/listing-lifecycle.md.
func VisibleSQL(nowParam string) string {
	return `l.status IN ('active', 'sold') AND (l.visible_until IS NULL OR l.visible_until > ` + nowParam + `)`
}

// Visible reports whether the listing is advertised at now — the same question
// VisibleSQL and the index filter answer: a `sold` listing until its 24 h grace
// window ends, every other hidden state never.
func (l *Listing) Visible(now time.Time) bool {
	if !advertisedStatus(l.Status) {
		return false
	}
	if l.ExpiresAt != nil && !l.ExpiresAt.After(now) {
		return false
	}
	return l.VisibleUntil == nil || l.VisibleUntil.After(now)
}

// advertisedStatus is the status half of the visibility rule (the SQL's first
// line): only these two states are ever advertised.
func advertisedStatus(status string) bool {
	return status == StatusActive || status == StatusSold
}

// Derive fills the read-only display fields (State, DaysLeft) from the stored
// status and deadlines. Go's clock is used only to REPORT state for display —
// never to decide a write, which always compares deadlines inside the database.
func (l *Listing) Derive(now time.Time) {
	l.State = StateOf(l.Status, l.ExpiresAt, l.PausedUntil, l.ReservedUntil, now)
	l.DaysLeft = DaysLeft(l.ExpiresAt, now)
}

// DaysLeft is the whole number of days (rounded up) until the listing's own
// duration ends, or nil with no deadline at all. It reports the seller's
// duration, not the advertising window: a sold listing's grace window is not
// "how much time is left on this listing".
func DaysLeft(expiresAt *time.Time, now time.Time) *int {
	if expiresAt == nil {
		return nil
	}
	days := int(math.Ceil(expiresAt.Sub(now).Hours() / 24))
	if days < 0 {
		days = 0
	}
	return &days
}

// BrowseQuery is one page of the public list read: an optional taxonomy
// filter, a page size, the instant visibility is decided at, and an optional
// keyset cursor (the last row of the previous page — keyset rather than OFFSET,
// so page 500 costs what page 1 costs).
type BrowseQuery struct {
	LocationID string
	CategoryID string
	// SellerID narrows the board to one seller's ads — what a seller's public
	// page reads. Not a privilege: the same visibility rule applies.
	SellerID string
	// IDs narrows the board to specific listings — how "Nedavno pregledano"
	// resolves the ids an anonymous browser kept into cards, in one request.
	// Bounded by the handler; the visibility rule still applies.
	IDs   []string
	Limit int
	Now   time.Time
	// BeforeCreatedAt / BeforeID are the cursor. A nil BeforeCreatedAt means
	// "first page".
	BeforeCreatedAt *time.Time
	BeforeID        string
}

// EditRequest is the body of a partial PATCH: a nil field was not sent and is
// left alone.
type EditRequest struct {
	Title        *string
	Description  *string
	Condition    *string
	PriceCents   *int64
	CategoryID   *string
	LocationID   *string
	Street       *string
	Attributes   *map[string]string
	ImageURLs    *[]string
	PinLat       *float64
	PinLon       *float64
	PinSource    *string
	DurationDays *int
}

// Empty reports whether the request carries no field at all (→ 400: a PATCH
// with an empty body is a client bug, not a no-op).
func (e EditRequest) Empty() bool {
	return e.Title == nil && e.Description == nil && e.Condition == nil && e.PriceCents == nil &&
		e.CategoryID == nil && e.LocationID == nil && e.Street == nil && e.Attributes == nil &&
		e.ImageURLs == nil && e.PinLat == nil && e.PinLon == nil && e.PinSource == nil && e.DurationDays == nil
}

// LockedChanges lists the fields the request tries to change that a published
// listing no longer accepts. Re-sending a field with its stored value is a no-op
// rather than a change, which keeps retries idempotent; `duration_days` is
// rejected outright because it is a create/renew decision, not an edit.
func (e EditRequest) LockedChanges(l *Listing) []string {
	var out []string
	if e.DurationDays != nil {
		out = append(out, "duration_days")
	}
	if e.Title != nil && *e.Title != l.Title {
		out = append(out, "title")
	}
	if e.Condition != nil && *e.Condition != l.Condition {
		out = append(out, "condition")
	}
	if e.CategoryID != nil && *e.CategoryID != l.CategoryID {
		out = append(out, "category_id")
	}
	if e.LocationID != nil && *e.LocationID != l.LocationID {
		out = append(out, "location_id")
	}
	if e.Street != nil && *e.Street != l.Street {
		out = append(out, "street")
	}
	if e.Attributes != nil && !reflect.DeepEqual(*e.Attributes, l.Attributes) {
		out = append(out, "attributes")
	}
	if e.ImageURLs != nil && !slices.Equal(*e.ImageURLs, l.ImageURLs) {
		out = append(out, "image_urls")
	}
	// The pin is compared against the STORED columns: an edit that re-sends
	// the resolved point it was shown is a no-op, not a change.
	if e.pinChanged(l) {
		out = append(out, "pin")
	}
	return out
}

// pinChanged reports whether the request tries to move the listing's pin. It is
// a method rather than a free helper because it compares THIS request with the
// listing it edits, and both are service-internal types the shared module cannot
// import.
func (e EditRequest) pinChanged(l *Listing) bool {
	if e.PinLat == nil && e.PinLon == nil && e.PinSource == nil {
		return false
	}
	if l.PinLat == nil || l.PinLon == nil {
		return e.PinLat != nil || e.PinLon != nil
	}
	if e.PinLat == nil || e.PinLon == nil {
		return true
	}
	if *e.PinLat != *l.PinLat || *e.PinLon != *l.PinLon {
		return true
	}
	return e.PinSource != nil && *e.PinSource != "" && *e.PinSource != l.PinSourceStored
}
