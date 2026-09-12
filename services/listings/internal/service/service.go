// Package service holds the listings business logic: validation, status flow,
// and event publishing (publish-after-commit, failures logged not fatal).
package service

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/idgen"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

type Repository interface {
	CreateListing(ctx context.Context, l *model.Listing) error
	GetByID(ctx context.Context, id string) (*model.Listing, error)
	List(ctx context.Context, locationID, categoryID string) ([]model.Listing, error)
	Update(ctx context.Context, l *model.Listing) error
	SetStatus(ctx context.Context, id, status string) error
	ListCategories(ctx context.Context) ([]model.Category, error)
	CategoryExists(ctx context.Context, id string) (bool, error)
	CategoryRoot(ctx context.Context, id string) (string, error)
	GetCategoryAttributes(ctx context.Context, categoryID string) ([]model.AttributeDef, error)
	ListCategoryManufacturers(ctx context.Context, categoryID string) ([]model.Manufacturer, error)
	ManufacturerExists(ctx context.Context, id int64) (bool, error)
	ListManufacturerModels(ctx context.Context, categoryID string, manufacturerID int64) ([]model.VehicleModel, error)
	ModelExists(ctx context.Context, id int64) (bool, error)
	ListModelEngines(ctx context.Context, modelID int64) ([]model.VehicleEngine, error)
	ListCities(ctx context.Context) ([]model.Location, error)
	ListCounties(ctx context.Context) ([]model.Location, error)
	ListNeighbourhoods(ctx context.Context, parentID string) ([]model.Location, error)
	SearchStreets(ctx context.Context, cityID, q string, limit int) ([]model.Street, error)
	LocationExists(ctx context.Context, id string) (bool, error)
	LocationByID(ctx context.Context, id string) (*model.Location, error)
	CreateReport(ctx context.Context, rep *model.Report) error
	CountReports(ctx context.Context, listingID string) (int, error)
	RecordView(ctx context.Context, listingID, userID string) (bool, error)
	ListBySeller(ctx context.Context, sellerID string) ([]model.Listing, error)
	ListForReindex(ctx context.Context, afterCreatedAt time.Time, afterID string, limit int) ([]model.Listing, error)
}

type Publisher interface {
	PublishCreated(ctx context.Context, evt model.ListingEvent) error
	PublishUpdated(ctx context.Context, evt model.ListingEvent) error
	PublishStatusChanged(ctx context.Context, evt model.ListingEvent) error
	PublishReported(ctx context.Context, evt model.ListingReportEvent) error
	PublishViewed(ctx context.Context, evt model.UserViewedEvent) error
}

type Service struct {
	repo   Repository
	pub    Publisher
	logger *slog.Logger
}

func New(repo Repository, pub Publisher, logger *slog.Logger) *Service {
	return &Service{repo: repo, pub: pub, logger: logger}
}

func (s *Service) Create(ctx context.Context, sellerID, title, description, condition string, priceCents int64, categoryID, locationID, street string, pin *model.Pin, attributes map[string]string, imageURLs []string) (*model.Listing, error) {
	if err := validate(title, priceCents, categoryID, locationID); err != nil {
		return nil, err
	}
	if err := validateStreet(street); err != nil {
		return nil, err
	}
	street = strings.TrimSpace(street)
	if condition == "" {
		condition = model.ConditionUsed
	}
	if err := validateCondition(condition); err != nil {
		return nil, err
	}
	if err := s.validateLocation(ctx, locationID); err != nil {
		return nil, err
	}
	if err := s.validatePin(ctx, pin, locationID); err != nil {
		return nil, err
	}
	if err := s.validateCategory(ctx, categoryID, attributes); err != nil {
		return nil, err
	}
	if err := validateImageURLs(imageURLs); err != nil {
		return nil, err
	}
	if attributes == nil {
		attributes = map[string]string{}
	}
	if imageURLs == nil {
		imageURLs = []string{}
	}
	now := time.Now().UTC()
	l := &model.Listing{
		ID:          idgen.NewID(),
		SellerID:    sellerID,
		Title:       title,
		Description: description,
		PriceCents:  priceCents,
		Condition:   condition,
		CategoryID:  categoryID,
		LocationID:  locationID,
		Street:      street,
		Attributes:  attributes,
		ImageURLs:   imageURLs,
		Status:      model.StatusActive,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	applyPin(l, pin)
	if err := s.repo.CreateListing(ctx, l); err != nil {
		return nil, err
	}
	// Display fields (category_name/location_name/lat/lon) come from the JOIN read-back.
	created, err := s.repo.GetByID(ctx, l.ID)
	if err != nil {
		return nil, err
	}
	if created == nil {
		return nil, sharederrors.ErrNotFound
	}
	s.publish(ctx, "created", created)
	return created, nil
}

func (s *Service) Get(ctx context.Context, id string) (*model.Listing, error) {
	l, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, sharederrors.ErrNotFound
	}
	return l, nil
}

func (s *Service) List(ctx context.Context, locationID, categoryID string) ([]model.Listing, error) {
	return s.repo.List(ctx, locationID, categoryID)
}

func (s *Service) Update(ctx context.Context, userID, id, title, description, condition string, priceCents int64, categoryID, locationID, street string, pin *model.Pin, attributes map[string]string, imageURLs []string) (*model.Listing, error) {
	l, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, sharederrors.ErrNotFound
	}
	if l.SellerID != userID {
		return nil, sharederrors.ErrNotFound
	}
	if err := validate(title, priceCents, categoryID, locationID); err != nil {
		return nil, err
	}
	if err := validateStreet(street); err != nil {
		return nil, err
	}
	street = strings.TrimSpace(street)
	if err := validateCondition(condition); err != nil {
		return nil, err
	}
	if err := s.validateLocation(ctx, locationID); err != nil {
		return nil, err
	}
	if err := s.validatePin(ctx, pin, locationID); err != nil {
		return nil, err
	}
	if err := s.validateCategory(ctx, categoryID, attributes); err != nil {
		return nil, err
	}
	if err := validateImageURLs(imageURLs); err != nil {
		return nil, err
	}
	if attributes == nil {
		attributes = map[string]string{}
	}
	if imageURLs == nil {
		imageURLs = []string{}
	}
	l.Title, l.Description = title, description
	l.PriceCents, l.Condition, l.CategoryID, l.LocationID = priceCents, condition, categoryID, locationID
	l.Street = street
	l.Attributes = attributes
	l.ImageURLs = imageURLs
	// The pin is replaced wholesale, like every other field here: a request
	// without one clears the listing's pin (the sell page's "back to the
	// suggested location" action), it is not a partial update.
	applyPin(l, pin)
	l.UpdatedAt = time.Now().UTC()
	if err := s.repo.Update(ctx, l); err != nil {
		return nil, err
	}
	updated, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, sharederrors.ErrNotFound
	}
	s.publish(ctx, "updated", updated)
	return updated, nil
}

// minStreetQueryLen is the shortest prefix worth suggesting for: a single letter
// matches hundreds of streets in a city and helps nobody.
const minStreetQueryLen = 2

// Streets suggests street names for the sell page's autocomplete, scoped to the
// location the seller picked. A neighbourhood resolves to its parent city (the
// streets are bucketed by city, and the query already widens to the city's
// neighbourhoods), while a county or the country has no street scope at all —
// both return an empty list rather than an error: nothing matching is a normal
// answer to "which street is this?", and the seller can always just type their
// own text and drag the pin (docs/plans/listing-pins.md).
func (s *Service) Streets(ctx context.Context, locationID, q string, limit int) ([]model.Street, error) {
	q = strings.TrimSpace(q)
	if len([]rune(q)) < minStreetQueryLen {
		return []model.Street{}, nil
	}
	loc, err := s.repo.LocationByID(ctx, locationID)
	if err != nil {
		return nil, err
	}
	if loc == nil {
		return nil, sharederrors.ErrInvalidInput("unknown location_id")
	}
	cityID := loc.ID
	if loc.Type == model.LocationTypeNeighbourhood {
		if loc.ParentID == nil {
			return []model.Street{}, nil
		}
		cityID = *loc.ParentID
	} else if loc.Type != model.LocationTypeCity {
		// County/country: no streets are bucketed there.
		return []model.Street{}, nil
	}
	streets, err := s.repo.SearchStreets(ctx, cityID, q, limit)
	if err != nil {
		return nil, err
	}
	if streets == nil {
		streets = []model.Street{}
	}
	return streets, nil
}

func (s *Service) SetStatus(ctx context.Context, userID, id, status string) (*model.Listing, error) {
	l, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, sharederrors.ErrNotFound
	}
	if l.SellerID != userID {
		return nil, sharederrors.ErrNotFound
	}
	if status != model.StatusSold && status != model.StatusArchived {
		return nil, sharederrors.ErrInvalidInput("status must be sold or archived")
	}
	if !validTransition(l.Status, status) {
		return nil, sharederrors.ErrConflict
	}
	if err := s.repo.SetStatus(ctx, id, status); err != nil {
		return nil, err
	}
	updated, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, sharederrors.ErrNotFound
	}
	s.publish(ctx, "status_changed", updated)
	return updated, nil
}

// Report records a user's report on a listing and publishes listings.reported
// (best-effort). The listing must exist; a duplicate report from the same
// user surfaces as ErrConflict. Returns the report with the new total count.
func (s *Service) Report(ctx context.Context, userID, listingID, reason string) (*model.Report, error) {
	l, err := s.repo.GetByID(ctx, listingID)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, sharederrors.ErrNotFound
	}
	if !model.ValidReportReasons[reason] {
		return nil, sharederrors.ErrInvalidInput("reason must be one of fraud, counterfeit, prohibited, other")
	}
	rep := &model.Report{
		ID:         idgen.NewID(),
		ListingID:  listingID,
		ReporterID: userID,
		Reason:     reason,
		CreatedAt:  time.Now().UTC(),
	}
	if err := s.repo.CreateReport(ctx, rep); err != nil {
		return nil, err
	}
	count, err := s.repo.CountReports(ctx, listingID)
	if err != nil {
		return nil, err
	}
	rep.ReportCount = count

	// Publish-after-commit: a failed publish is logged, never fatal.
	if err := s.pub.PublishReported(ctx, model.ListingReportEvent{
		ListingID:   listingID,
		ReporterID:  userID,
		Reason:      reason,
		ReportCount: count,
		CreatedAt:   rep.CreatedAt,
	}); err != nil {
		s.logger.Error("publish listing reported", "listing_id", listingID, "error", err)
	}
	return rep, nil
}

// View records that a user viewed a listing. The unique view is persisted in
// the listings DB (listing_views, at most once per person — see
// repository.RecordView) and the user.viewed event is always published
// (publish failures logged, not fatal): search-service keeps its recency +
// recommendation profile on every event while deduplicating its own counter.
func (s *Service) View(ctx context.Context, userID, listingID string) error {
	l, err := s.repo.GetByID(ctx, listingID)
	if err != nil {
		return err
	}
	if l == nil {
		return sharederrors.ErrNotFound
	}
	if _, err := s.repo.RecordView(ctx, listingID, userID); err != nil {
		return err
	}
	if err := s.pub.PublishViewed(ctx, model.UserViewedEvent{
		UserID:     userID,
		ListingID:  listingID,
		CategoryID: l.CategoryID,
		LocationID: l.LocationID,
		ViewedAt:   time.Now().UTC(),
		Attributes: l.Attributes,
	}); err != nil {
		s.logger.Error("publish user viewed", "listing_id", listingID, "user_id", userID, "error", err)
	}
	return nil
}

// ListMine returns the caller's own listings (every status, newest first)
// with their unique-view counters — the /api/v1/me/listings read.
func (s *Service) ListMine(ctx context.Context, sellerID string) ([]model.Listing, error) {
	list, err := s.repo.ListBySeller(ctx, sellerID)
	if err != nil {
		return nil, err
	}
	if list == nil {
		list = []model.Listing{}
	}
	return list, nil
}

func (s *Service) ListCategories(ctx context.Context) ([]model.Category, error) {
	return s.repo.ListCategories(ctx)
}

func (s *Service) ListCities(ctx context.Context) ([]model.Location, error) {
	return s.repo.ListCities(ctx)
}

// ListCounties returns the county rows (first level of the location drill).
func (s *Service) ListCounties(ctx context.Context) ([]model.Location, error) {
	return s.repo.ListCounties(ctx)
}

// ListNeighbourhoods returns the children of a location (a city's
// neighbourhoods); unknown parents yield ErrNotFound so the API can answer 404.
func (s *Service) ListNeighbourhoods(ctx context.Context, parentID string) ([]model.Location, error) {
	exists, err := s.repo.LocationExists(ctx, parentID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, sharederrors.ErrNotFound
	}
	return s.repo.ListNeighbourhoods(ctx, parentID)
}

// validateLocation rejects an unknown location_id (neither a city nor a
// neighbourhood in the unified locations table).
func (s *Service) validateLocation(ctx context.Context, locationID string) error {
	exists, err := s.repo.LocationExists(ctx, locationID)
	if err != nil {
		return err
	}
	if !exists {
		return sharederrors.ErrInvalidInput("unknown location_id")
	}
	return nil
}

// validateCategory rejects an unknown category_id and validates the listing's
// attributes against the category's resolved (inherited) schema: required
// attributes must be present, unknown keys are rejected, and values must match
// the declared type. Categories with no registered schema accept any
// attributes (backwards compatible with pre-schema listings).
func (s *Service) validateCategory(ctx context.Context, categoryID string, attributes map[string]string) error {
	exists, err := s.repo.CategoryExists(ctx, categoryID)
	if err != nil {
		return err
	}
	if !exists {
		return sharederrors.ErrInvalidInput("unknown category_id")
	}
	defs, err := s.repo.GetCategoryAttributes(ctx, categoryID)
	if err != nil {
		return err
	}
	if len(defs) == 0 {
		return nil // no schema registered for this category
	}

	if attributes == nil {
		attributes = map[string]string{}
	}
	byKey := make(map[string]model.AttributeDef, len(defs))
	for _, d := range defs {
		byKey[d.Key] = d
	}

	var missing []string
	for _, d := range defs {
		if !d.Required {
			continue
		}
		if v, ok := attributes[d.Key]; !ok || v == "" {
			missing = append(missing, d.Key)
		}
	}
	if len(missing) > 0 {
		return sharederrors.ErrInvalidInput("missing required attributes: " + strings.Join(missing, ", "))
	}

	var unknown []string
	for k := range attributes {
		if _, ok := byKey[k]; !ok {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		return sharederrors.ErrInvalidInput("unknown attributes: " + strings.Join(unknown, ", "))
	}

	for k, v := range attributes {
		if err := validateAttrValue(byKey[k].Type, v, byKey[k].Values); err != nil {
			return sharederrors.ErrInvalidInput(fmt.Sprintf("attribute %q: %v", k, err))
		}
	}
	return nil
}

// validateAttrValue checks a string value against the declared attribute type.
// When values is non-empty the value must be one of the allowed set (e.g.
// gearbox ∈ {Ručni, Automatski, Poluautomatski}).
func validateAttrValue(t model.AttributeType, v string, values []string) error {
	switch t {
	case model.AttrTypeNumber:
		if _, err := strconv.ParseFloat(v, 64); err != nil {
			return fmt.Errorf("must be a number")
		}
	case model.AttrTypeBoolean:
		if v != "true" && v != "false" {
			return fmt.Errorf("must be true or false")
		}
	case model.AttrTypeString:
		if len(values) > 0 {
			for _, allowed := range values {
				if v == allowed {
					return nil
				}
			}
			return fmt.Errorf("must be one of: %s", strings.Join(values, ", "))
		}
		// any non-empty string is fine
	default:
		return fmt.Errorf("unknown attribute type %q", t)
	}
	return nil
}

// CategoryAttributes returns the resolved (inherited) attribute schema for a
// category. Unknown categories yield ErrNotFound.
func (s *Service) CategoryAttributes(ctx context.Context, categoryID string) ([]model.AttributeDef, error) {
	exists, err := s.repo.CategoryExists(ctx, categoryID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, sharederrors.ErrNotFound
	}
	defs, err := s.repo.GetCategoryAttributes(ctx, categoryID)
	if err != nil {
		return nil, err
	}
	if defs == nil {
		defs = []model.AttributeDef{}
	}
	return defs, nil
}

// CategoryManufacturers returns the vehicle-catalog manufacturers offered for
// a category. Unknown categories yield ErrNotFound; a known category without
// a mapping yields an empty list.
func (s *Service) CategoryManufacturers(ctx context.Context, categoryID string) ([]model.Manufacturer, error) {
	exists, err := s.repo.CategoryExists(ctx, categoryID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, sharederrors.ErrNotFound
	}
	ms, err := s.repo.ListCategoryManufacturers(ctx, categoryID)
	if err != nil {
		return nil, err
	}
	if ms == nil {
		ms = []model.Manufacturer{}
	}
	return ms, nil
}

// ManufacturerModels returns the models of a manufacturer within one
// category (a manufacturer can span several categories — Apple makes phones
// AND laptops — so model lists are scoped by category). Unknown categories
// or manufacturers yield ErrNotFound.
func (s *Service) ManufacturerModels(ctx context.Context, categoryID string, manufacturerID int64) ([]model.VehicleModel, error) {
	exists, err := s.repo.CategoryExists(ctx, categoryID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, sharederrors.ErrNotFound
	}
	exists, err = s.repo.ManufacturerExists(ctx, manufacturerID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, sharederrors.ErrNotFound
	}
	ms, err := s.repo.ListManufacturerModels(ctx, categoryID, manufacturerID)
	if err != nil {
		return nil, err
	}
	if ms == nil {
		ms = []model.VehicleModel{}
	}
	return ms, nil
}

// ModelEngines returns the engine variants of a model. Unknown models yield
// ErrNotFound.
func (s *Service) ModelEngines(ctx context.Context, modelID int64) ([]model.VehicleEngine, error) {
	exists, err := s.repo.ModelExists(ctx, modelID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, sharederrors.ErrNotFound
	}
	es, err := s.repo.ListModelEngines(ctx, modelID)
	if err != nil {
		return nil, err
	}
	if es == nil {
		es = []model.VehicleEngine{}
	}
	return es, nil
}

// publish emits the event. Publish failures are logged, not fatal. lat/lon on
// the event come from the listing read-back (resolved via the JOIN).
// defaultRepublishBatch is the page size of Republish when the caller passes
// nothing sensible.
const defaultRepublishBatch = 200

// Republish re-emits every live listing as a listings.updated event so the
// search index picks up coordinates the API has since re-resolved — the
// per-listing pin spread today, a seller-placed or street-level pin later (see
// docs/plans/listing-pins.md). Search documents only change when a listing is
// (re-)published, so this is what makes /map and geo filters agree with the
// listing endpoints after a pin change. One-shot and idempotent (the consumer
// upserts); returns how many listings were re-published.
//
// Unlike publish(), failures here are returned rather than logged: a one-shot
// tool must not report success after a partial run.
func (s *Service) Republish(ctx context.Context, batch int) (int, error) {
	if batch <= 0 {
		batch = defaultRepublishBatch
	}
	var afterCreated time.Time
	var afterID string
	total := 0
	for {
		page, err := s.repo.ListForReindex(ctx, afterCreated, afterID, batch)
		if err != nil {
			return total, err
		}
		if len(page) == 0 {
			return total, nil
		}
		for i := range page {
			if err := s.pub.PublishUpdated(ctx, toEvent("updated", page[i])); err != nil {
				return total, fmt.Errorf("publish listing %s: %w", page[i].ID, err)
			}
			total++
		}
		last := page[len(page)-1]
		afterCreated, afterID = last.CreatedAt, last.ID
	}
}

func (s *Service) publish(ctx context.Context, typ string, l *model.Listing) {
	evt := toEvent(typ, *l)
	var err error
	switch typ {
	case "created":
		err = s.pub.PublishCreated(ctx, evt)
	case "updated":
		err = s.pub.PublishUpdated(ctx, evt)
	case "status_changed":
		err = s.pub.PublishStatusChanged(ctx, evt)
	}
	if err != nil {
		s.logger.Error("publish listings."+typ, "error", err, "id", l.ID)
	}
}

// validTransition enforces active→sold→archived; archived is terminal.
func validTransition(from, to string) bool {
	switch from {
	case model.StatusActive:
		return to == model.StatusSold || to == model.StatusArchived
	case model.StatusSold:
		return to == model.StatusArchived
	default: // archived is terminal
		return false
	}
}

func validate(title string, priceCents int64, categoryID, locationID string) error {
	if title == "" {
		return sharederrors.ErrInvalidInput("title is required")
	}
	if priceCents <= 0 {
		return sharederrors.ErrInvalidInput("price_cents must be positive")
	}
	if categoryID == "" {
		return sharederrors.ErrInvalidInput("category_id is required")
	}
	if locationID == "" {
		return sharederrors.ErrInvalidInput("location_id is required")
	}
	return nil
}

// validateCondition rejects anything outside {new, used}.
func validateCondition(condition string) error {
	if condition != model.ConditionNew && condition != model.ConditionUsed {
		return sharederrors.ErrInvalidInput("condition must be new or used")
	}
	return nil
}

// maxStreetLen caps the optional seller-entered street line (free text,
// display-only — a street name plus number fits comfortably; anything longer
// is almost certainly a paste of a whole address block).
const maxStreetLen = 120

// validateStreet trims the optional street and rejects overlong input. Empty
// (missing or whitespace-only) is valid and means "not set".
func validateStreet(street string) error {
	street = strings.TrimSpace(street)
	if len(street) > maxStreetLen {
		return sharederrors.ErrInvalidInput("street must be at most 120 characters")
	}
	return nil
}

// maxPinDistanceM is the coarse sanity cap between a submitted pin and the
// listing's own location row. It is deliberately NOT the curated per-city radius
// table (@emptio/geo owns that one, in TypeScript — duplicating it here is
// exactly the cross-language drift the maps parity contract warns about): the
// client draws the approximate-area circle and warns when a drag leaves it,
// while the server only refuses the impossible, i.e. a "Zagreb" listing pinned
// in Split. Nil pins (no pin at all) are always valid.
const maxPinDistanceM = 50_000.0

// validatePin checks a submitted pin: finite, inside Croatia's sanity box,
// carrying a known source, and not absurdly far from the listing's location.
func (s *Service) validatePin(ctx context.Context, pin *model.Pin, locationID string) error {
	if pin == nil {
		return nil
	}
	if math.IsNaN(pin.Lat) || math.IsInf(pin.Lat, 0) || math.IsNaN(pin.Lon) || math.IsInf(pin.Lon, 0) {
		return sharederrors.ErrInvalidInput("pin_lat/pin_lon must be finite numbers")
	}
	if !model.PinInSanityBox(pin.Lat, pin.Lon) {
		return sharederrors.ErrInvalidInput("pin_lat/pin_lon are outside the supported area")
	}
	if pin.Source != model.PinSourceSeller && pin.Source != model.PinSourceStreet {
		return sharederrors.ErrInvalidInput("pin_source must be seller or street")
	}
	loc, err := s.repo.LocationByID(ctx, locationID)
	if err != nil {
		return err
	}
	if loc == nil || loc.Lat == nil || loc.Lon == nil {
		return nil
	}
	if model.DistanceM(*loc.Lat, *loc.Lon, pin.Lat, pin.Lon) > maxPinDistanceM {
		return sharederrors.ErrInvalidInput("pin is too far from the listing's location")
	}
	return nil
}

// applyPin copies a validated pin onto the writable listing fields. A nil pin
// clears them, which is how the sell page's "back to the suggested location"
// works: the stored columns go back to NULL, so `pin_source IS NULL` stays the
// one unambiguous test for "this listing has no pin".
func applyPin(l *model.Listing, pin *model.Pin) {
	if pin == nil {
		l.PinLat, l.PinLon, l.PinSourceStored = nil, nil, ""
		return
	}
	lat, lon := pin.Lat, pin.Lon
	l.PinLat, l.PinLon, l.PinSourceStored = &lat, &lon, pin.Source
}

// validateImageURLs rejects entries that are not absolute http(s) URLs.
func validateImageURLs(imageURLs []string) error {
	for _, u := range imageURLs {
		parsed, err := url.Parse(u)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return sharederrors.ErrInvalidInput("image_urls must be valid http(s) URLs")
		}
	}
	return nil
}

func toEvent(typ string, l model.Listing) model.ListingEvent {
	condition := l.Condition
	if condition == "" {
		condition = model.ConditionUsed
	}
	return model.ListingEvent{
		Type: typ, ID: l.ID, SellerID: l.SellerID, Title: l.Title, Description: l.Description,
		PriceCents: l.PriceCents, Condition: condition, CategoryID: l.CategoryID, LocationID: l.LocationID,
		Lat: l.Lat, Lon: l.Lon, PinSource: l.PinSource, Attributes: l.Attributes, ImageURLs: l.ImageURLs, Status: l.Status,
		CreatedAt: l.CreatedAt, UpdatedAt: l.UpdatedAt,
	}
}
