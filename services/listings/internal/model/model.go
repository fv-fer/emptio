package model

import "time"

const (
	StatusActive   = "active"
	StatusSold     = "sold"
	StatusArchived = "archived"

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
}

// ListingEvent mirrors the listing_event.avsc record: taxonomy IDs plus
// lat/lon carrying the PIN resolved for the listing at publish time (see
// Listing.Lat/Lon and PinSource), so the search index and its geo filters agree
// with what the maps draw.
type ListingEvent struct {
	Type        string            `json:"type"`
	ID          string            `json:"id"`
	SellerID    string            `json:"seller_id"`
	Title       string            `json:"title"`
	Description string            `json:"description"`
	PriceCents  int64             `json:"price_cents"`
	Condition   string            `json:"condition"`
	CategoryID  string            `json:"category_id"`
	LocationID  string            `json:"location_id"`
	Lat         *float64          `json:"lat"`
	Lon         *float64          `json:"lon"`
	PinSource   string            `json:"pin_source"`
	Attributes  map[string]string `json:"attributes"`
	ImageURLs   []string          `json:"image_urls"`
	Status      string            `json:"status"`
	CreatedAt   time.Time         `json:"created_at"`
	UpdatedAt   time.Time         `json:"updated_at"`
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
type Report struct {
	ID          string    `json:"id"`
	ListingID   string    `json:"listing_id"`
	ReporterID  string    `json:"reporter_id"`
	Reason      string    `json:"reason"`
	ReportCount int       `json:"report_count"`
	CreatedAt   time.Time `json:"created_at"`
}

// ListingReportEvent is the listings.reported Avro payload. ReportCount is
// the TOTAL count for the listing after this report (computed at publish
// time in listings — trust-service just compares it to its threshold).
type ListingReportEvent struct {
	ListingID   string
	ReporterID  string
	Reason      string
	ReportCount int
	CreatedAt   time.Time
}
