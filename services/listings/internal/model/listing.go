package model

import (
	"time"

	"github.com/fv-fer/emptio/internal/pkg/cardattrs"
)

// ConditionNew/Used is the one attribute that is not category data: every
// category has it, so it is a column rather than an attribute.
const (
	ConditionNew  = "new"
	ConditionUsed = "used"
)

// Listing carries normalized taxonomy IDs (category_id/location_id) plus
// display-only fields resolved by the repository JOINs. Lat/Lon are the resolved
// PIN, never the location row's raw centroid, and PinSource records which rung of
// the ladder produced it: see docs/flows/listing-lifecycle.md.
type Listing struct {
	ID           string            `json:"id"`
	SellerID     string            `json:"seller_id"`
	Title        string            `json:"title"`
	Description  string            `json:"description"`
	PriceCents   int64             `json:"price_cents"`
	Condition    string            `json:"condition"`
	CategoryID   string            `json:"category_id"`
	LocationID   string            `json:"location_id"`
	Category     string            `json:"category_name"`
	Location     string            `json:"location_name"`
	LocationType string            `json:"location_type"`
	Lat          *float64          `json:"lat"`
	Lon          *float64          `json:"lon"`
	PinSource    string            `json:"pin_source"`
	Street       string            `json:"street"`
	Attributes   map[string]string `json:"attributes"`
	ImageURLs    []string          `json:"image_urls"`
	Status       string            `json:"status"`
	// The STORED pin columns, left untouched by scanListing while it derives the
	// effective point into Lat/Lon/PinSource: Update writes these back verbatim, so
	// mixing the two would overwrite a seller's pin with the spread's label.
	// Not in the payload — Lat/Lon/PinSource already describe any pin that exists.
	PinLat          *float64 `json:"-"`
	PinLon          *float64 `json:"-"`
	PinSourceStored string   `json:"-"`
	// Views counts unique viewers only: a (listing_id, user_id) row is
	// inserted once in listing_views (see RecordView); the counter is bumped
	// exactly when that insert actually lands.
	Views     int64     `json:"views"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// DurationDays is the tier the seller chose (30|60|90, 0 = unlimited).
	// ExpiresAt is the deadline that tier bought: NULL means no deadline, and NULL
	// is the ONLY authority for unlimited. VisibleUntil is when advertising stops
	// (ExpiresAt while active, SoldAt + SoldSearchGrace once sold).
	DurationDays int        `json:"duration_days"`
	ExpiresAt    *time.Time `json:"expires_at"`
	VisibleUntil *time.Time `json:"visible_until"`
	// PausedUntil is the end of a seller's holiday pause (the listing returns
	// to active by itself), SuspendedAt the start of a moderator's review (it
	// has no end — only a decision). Two hidden states, two mechanisms.
	PausedUntil *time.Time `json:"paused_until"`
	// ReservedUntil is when an accepted hold ends, or NULL when nobody holds it.
	// A denormalised copy of the active row's ends_at: the ROW is the truth for
	// who, this column for when, and every read compares it against its own clock.
	// A hold on a listing that is no longer active is not a hold, so every
	// transition off `active` clears this column.
	ReservedUntil    *time.Time `json:"reserved_until"`
	SoldAt           *time.Time `json:"sold_at"`
	SuspendedAt      *time.Time `json:"suspended_at"`
	SuspensionReason string     `json:"suspension_reason"`
	// SoldToUserID is the buyer the SELLER named (picked from the people who
	// messaged them), or NULL for "sold to someone else". Naming somebody is not
	// proof: only that buyer can CONFIRM the sale, so a made-up id inflates nothing.
	SoldToUserID *string `json:"sold_to_user_id"`
	// SaleConfirmedAt is set when the named buyer confirmed the transaction in
	// the chat — that is what earns the seller a verified sale, counted once
	// per distinct buyer.
	SaleConfirmedAt *time.Time `json:"sale_confirmed_at"`
	// State and DaysLeft are derived per read, never stored: State is what a
	// reader should see — an `active` row past its deadline reads as `expired`
	// before the sweeper has flipped it.
	State    string `json:"state"`
	DaysLeft *int   `json:"days_left"`
	// ReservationCount is filled ONLY by the seller's own read (/me/listings); a
	// public payload leaves it 0 and the field is omitted, which also keeps it out
	// of the search index entirely.
	ReservationCount int `json:"reservation_count,omitempty"`
	// CardAttrs are the little chips a card shows ("2019 · 132.000 km"), rendered
	// by the shared cardattrs package — the same one the search consumer uses, so a
	// card looks identical from here or from the index. Enriched per read.
	CardAttrs []cardattrs.Pair `json:"card_attrs,omitempty"`
}

// ListingEvent mirrors the listing_event.avsc record: taxonomy IDs plus
// lat/lon carrying the PIN resolved at publish time, so the search index and its
// geo filters agree with what the maps draw. Deadlines are unix seconds with 0
// meaning "none", exactly as the Avro record carries them.
type ListingEvent struct {
	Type         string            `json:"type"`
	ID           string            `json:"id"`
	SellerID     string            `json:"seller_id"`
	Title        string            `json:"title"`
	Description  string            `json:"description"`
	PriceCents   int64             `json:"price_cents"`
	Condition    string            `json:"condition"`
	CategoryID   string            `json:"category_id"`
	LocationID   string            `json:"location_id"`
	Lat          *float64          `json:"lat"`
	Lon          *float64          `json:"lon"`
	PinSource    string            `json:"pin_source"`
	Attributes   map[string]string `json:"attributes"`
	ImageURLs    []string          `json:"image_urls"`
	Status       string            `json:"status"`
	CreatedAt    time.Time         `json:"created_at"`
	UpdatedAt    time.Time         `json:"updated_at"`
	DurationDays int               `json:"duration_days"`
	ExpiresAt    int64             `json:"expires_at"`
	VisibleUntil int64             `json:"visible_until"`
	SoldAt       int64             `json:"sold_at"`
	PausedUntil  int64             `json:"paused_until"`
	SuspendedAt  int64             `json:"suspended_at"`
	// ReservedUntil is the end of a live hold, in unix seconds with 0 = "none".
	// It is at the END of this struct and of the Avro record — the rule that lets
	// a consumer running the previous build decode a document written by this one.
	ReservedUntil int64 `json:"reserved_until"`
}
