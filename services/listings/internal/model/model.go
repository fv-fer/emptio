package model

import (
	"time"

	"github.com/fv-fer/emptio/internal/pkg/cardattrs"
)

const (
	LocationTypeCountry       = "country"
	LocationTypeCounty        = "county"
	LocationTypeCity          = "city"
	LocationTypeNeighbourhood = "neighbourhood"

	ConditionNew  = "new"
	ConditionUsed = "used"
)

// Report reasons accepted by POST /api/v1/listings/{id}/reports.
const (
	ReportReasonFraud       = "fraud"
	ReportReasonCounterfeit = "counterfeit"
	ReportReasonProhibited  = "prohibited"
	ReportReasonOther       = "other"
)

// ValidReportReasons is the allowlist for the report reason field.
var ValidReportReasons = map[string]bool{
	ReportReasonFraud:       true,
	ReportReasonCounterfeit: true,
	ReportReasonProhibited:  true,
	ReportReasonOther:       true,
}

// Listing carries normalized taxonomy IDs (category_id/location_id) plus
// display-only fields resolved by the repository JOINs: Category/Location are
// the lookup names, LocationType is the location row's type
// (country|county|city|neighbourhood) — map views size the "approximate area"
// circle from it. Lat/Lon are the resolved PIN rather than the location row's
// raw centroid: scanListing prefers a seller-placed or street-level pin and
// otherwise spreads the centroid deterministically per listing, so listings
// sharing one location do not stack on a single marker. PinSource records which
// of those it was. Street is seller-entered free text (display-only, never
// geocoded); empty when unset. See docs/plans/listing-pins.md.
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
	// PinLat/PinLon are the STORED pin columns (nil when the listing has no
	// seller-placeable pin) and PinSourceStored is the raw pin_source column.
	// scanListing deliberately leaves them untouched while deriving the
	// effective point into Lat/Lon/PinSource, because Update writes them back
	// verbatim — otherwise an unrelated edit would overwrite a seller's pin with
	// the spread's "location" label. Not part of the API payload: when a pin
	// exists, Lat/Lon/PinSource already describe it.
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
	// ExpiresAt is the deadline that tier bought — NULL means "no deadline",
	// and NULL is the ONLY authority for unlimited (never duration_days = 0 on
	// its own). VisibleUntil is when the listing stops being advertised; it
	// equals ExpiresAt while active and becomes SoldAt + SoldSearchGrace once
	// the listing sells. See model.Visible and model.VisibleSQL.
	DurationDays int        `json:"duration_days"`
	ExpiresAt    *time.Time `json:"expires_at"`
	VisibleUntil *time.Time `json:"visible_until"`
	// PausedUntil is the end of a seller's holiday pause (the listing returns
	// to active by itself), SuspendedAt the start of a moderator's review (it
	// has no end — only a decision). Two hidden states, two mechanisms.
	PausedUntil *time.Time `json:"paused_until"`
	// ReservedUntil is when an accepted hold on this listing ends, or NULL when
	// nobody holds it. It is a denormalised copy of the active
	// listing_reservations row's ends_at: the ROW is the truth for who, this
	// column is the truth for when — and it is what every read compares against
	// its own clock, so a hold ends on time with every worker down, exactly like
	// an expiry. A hold on a listing that is no longer active is not a hold, so
	// every transition off `active` clears this column.
	ReservedUntil    *time.Time `json:"reserved_until"`
	SoldAt           *time.Time `json:"sold_at"`
	SuspendedAt      *time.Time `json:"suspended_at"`
	SuspensionReason string     `json:"suspension_reason"`
	// SoldToUserID is the buyer the SELLER named when marking the listing sold
	// (picked from the people who messaged them about it), or NULL for "sold to
	// someone else / not saying". Naming somebody is not proof: only that buyer
	// can CONFIRM the sale, and only confirmations count (see SaleConfirmedAt),
	// so a made-up id inflates nothing.
	SoldToUserID *string `json:"sold_to_user_id"`
	// SaleConfirmedAt is set when the named buyer confirmed the transaction in
	// the chat — that is what earns the seller a verified sale, counted once
	// per distinct buyer.
	SaleConfirmedAt *time.Time `json:"sale_confirmed_at"`
	// State and DaysLeft are derived per read (never stored): State is what a
	// reader should see — an `active` row past its deadline reads as `expired`
	// before the sweeper has flipped it — and DaysLeft is the whole days
	// remaining on the listing's own duration, null for an unlimited one.
	State    string `json:"state"`
	DaysLeft *int   `json:"days_left"`
	// ReservationCount is how many holds and asks this listing carries, and it
	// is filled ONLY by the seller's own read (/me/listings): "Moji oglasi"
	// shows a "Rezervacije (2)" badge so a seller with something to answer
	// knows where to look. A public payload leaves it 0 and the field is
	// omitted, which also keeps it out of the search index entirely.
	ReservationCount int `json:"reservation_count,omitempty"`
	// CardAttrs are the little chips a card shows ("2019 · 132.000 km"),
	// rendered from the curated categories.card_attrs and this listing's own
	// values by the shared cardattrs package — the same one the search consumer
	// uses, so a card looks identical whether it came from the index or from
	// here. Enriched per read (never stored); nil when the listing has nothing
	// to show.
	CardAttrs []cardattrs.Pair `json:"card_attrs,omitempty"`
}

// ListingEvent mirrors the listing_event.avsc record: taxonomy IDs plus
// lat/lon carrying the PIN resolved for the listing at publish time (see
// Listing.Lat/Lon and PinSource), so the search index and its geo filters agree
// with what the maps draw. The deadline fields are unix seconds with 0 meaning
// "none", which is exactly how the Avro record carries them — the search
// consumer projects them into the document's hidden/hidden_until/visible_until
// terms, and that projection is the ONLY thing filters read.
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
	// a consumer running the previous build decode a document written by this
	// one — and the publisher must name it, because a field left out of the
	// payload does not error: Avro fills the schema default and the consumer
	// silently reads "not reserved".
	ReservedUntil int64 `json:"reserved_until"`
}

// Category is a taxonomy entry; ParentID links into the same table (hierarchy).
type Category struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	ParentID *string `json:"parent_id"`
}

// AttributeType is the JSON value type of a category attribute.
type AttributeType string

const (
	AttrTypeNumber  AttributeType = "number"
	AttrTypeString  AttributeType = "string"
	AttrTypeBoolean AttributeType = "boolean"
)

// AttributeDef describes one attribute of a category (inherited from
// ancestors unless overridden). Key is the JSON key in listing.attributes.
// Values, when non-empty, restricts string attributes to an allowed set
// (e.g. gearbox ∈ {Ručni, Automatski, Poluautomatski}).
type AttributeDef struct {
	Key        string        `json:"key"`
	Label      string        `json:"label"`
	Type       AttributeType `json:"type"`
	Required   bool          `json:"required"`
	Searchable bool          `json:"searchable"`
	// InSearch marks attributes exposed in search UIs. For a category with a
	// curated search_template only the listed keys are true; every other
	// category exposes all its searchable attributes.
	InSearch bool     `json:"in_search"`
	Values   []string `json:"values,omitempty"`
	// Unit is the display unit appended to the value on cards, e.g. "km"
	// for mileage_km or "GB" for storage_gb. Empty means no unit.
	Unit string `json:"unit"`
}

// Location is a single row of the unified locations table. The hierarchy is
// country -> county (županija) -> city -> neighbourhood; a row's ParentID
// points at its parent in the same table. All rows carry their own lat/lon
// (small cities simply have no neighbourhood rows).
type Location struct {
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	Name     string   `json:"name"`
	ParentID *string  `json:"parent_id"`
	Lat      *float64 `json:"lat"`
	Lon      *float64 `json:"lon"`
}

// Manufacturer is one vehicle make in the seeded vehicle catalog (e.g.
// "Toyota"). GroupName is the upstream dataset's grouping key (e.g.
// "toyota"), kept for provenance and refresh runs. category_manufacturers
// decides which manufacturers apply to which marketplace category.
// HasModels tells whether this make ships a curated model list in THIS
// category (false for brand-only picker categories such as televisions).
type Manufacturer struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	GroupName string `json:"group_name"`
	HasModels bool   `json:"has_models"`
}

// VehicleModel is one model of a manufacturer within one marketplace
// category (e.g. "Corolla" under cars). CategoryID pins the model to its
// category because a manufacturer can span several categories (Apple makes
// phones AND laptops) — model lists are always resolved per category.
// YearStart/YearEnd come from the catalog (nil when unknown).
type VehicleModel struct {
	ID             int64  `json:"id"`
	CategoryID     string `json:"category_id"`
	ManufacturerID int64  `json:"manufacturer_id"`
	Name           string `json:"name"`
	YearStart      *int   `json:"year_start"`
	YearEnd        *int   `json:"year_end"`
}

// VehicleEngine is one engine variant of a model. Column names mirror the
// category_attributes keys where an attribute exists (fuel, gearbox,
// drive_type, engine_size_cm3, power_hp, cylinders_count, consumption_l100,
// torque_nm) so the sell flow can copy a row straight into listing
// attributes; fuel/gearbox/drive_type hold the normalized Croatian enum
// values (nil when unmappable). Label/Generation are display fields — the
// "line" (e.g. "Corolla Sedan (2022)") is flattened onto the engine row
// instead of being a separate table.
type VehicleEngine struct {
	ID              int64    `json:"id"`
	ModelID         int64    `json:"model_id"`
	Label           string   `json:"label"`
	Generation      string   `json:"generation"`
	Fuel            *string  `json:"fuel"`
	Gearbox         *string  `json:"gearbox"`
	DriveType       *string  `json:"drive_type"`
	EngineSizeCm3   *int     `json:"engine_size_cm3"`
	PowerHp         *int     `json:"power_hp"`
	CylindersCount  *int     `json:"cylinders_count"`
	ConsumptionL100 *float64 `json:"consumption_l100"`
	TorqueNm        *int     `json:"torque_nm"`
}

// UserViewedEvent is the user.viewed Kafka event payload (no DB write in
// listings — history/profile lives in search-service). Attributes are the
// listing's category attributes (make/model/property_type/...), used by the
// recommendation profile for listing-level personalization.
type UserViewedEvent struct {
	UserID     string
	ListingID  string
	CategoryID string
	LocationID string
	ViewedAt   time.Time
	Attributes map[string]string
}

// Report is one user's report on a listing (UNIQUE per listing+reporter).
//
// Note is the reporter's own words and is optional: the four reasons cover most
// of it, and somebody who has just decided an ad is a scam should not be stopped
// by a required text box — but "Nešto drugo" with no explanation is worth very
// little to the moderator reading it.
type Report struct {
	ID          string    `json:"id"`
	ListingID   string    `json:"listing_id"`
	ReporterID  string    `json:"reporter_id"`
	Reason      string    `json:"reason"`
	Note        string    `json:"note"`
	ReportCount int       `json:"report_count"`
	CreatedAt   time.Time `json:"created_at"`
}

// ReportNoteMaxLen caps Report.Note in RUNES: Croatian diacritics are two bytes
// each, so a byte limit would cut a word in half.
const ReportNoteMaxLen = 500

// ListingReportEvent is the listings.reported Avro payload. ReportCount is
// the TOTAL count for the listing after this report (computed at publish
// time in listings — trust-service just compares it to its threshold).
type ListingReportEvent struct {
	ListingID   string
	ReporterID  string
	Reason      string
	Note        string
	ReportCount int
	CreatedAt   time.Time
}

// SaleConfirmedEvent is the sales.confirmed Kafka payload (listings →
// auth-service): one buyer confirmed one transaction. Consumers must treat it as
// idempotent — a seller's verified sales are the number of DISTINCT buyers they
// have confirmed sales with, so the same pair confirming twice is still one.
type SaleConfirmedEvent struct {
	ListingID   string
	SellerID    string
	BuyerID     string
	ConfirmedAt time.Time
}

// ConfirmedSale is one confirmed sale as its seller sees it: the ad, the buyer
// and when it was confirmed — no buyer name or e-mail, because a sales list has
// no business carrying profile data (the chat already knows who they are).
type ConfirmedSale struct {
	ListingID   string    `json:"listing_id"`
	Title       string    `json:"title"`
	BuyerID     string    `json:"buyer_id"`
	ConfirmedAt time.Time `json:"confirmed_at"`
}

// RemovalQuota is how many listings a seller may still take down by hand this
// month. The interface shows it beside the remove button, so the rule is a fact
// the seller can see rather than a surprise conflict.
type RemovalQuota struct {
	Limit      int       `json:"limit"`
	Used       int       `json:"used"`
	Remaining  int       `json:"remaining"`
	WindowDays int       `json:"window_days"`
	ResetsAt   time.Time `json:"resets_at"`
}
