// Package service holds the listings business logic: validation, the six-state
// lifecycle (including selling and the sweeper that materialises what time does),
// and event publishing (publish-after-commit, failures logged not fatal).
package service

import (
	"context"
	"log/slog"
	"net/url"
	"strings"
	"time"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/health"
	"github.com/fv-fer/emptio/internal/pkg/idgen"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

// The service body, in three sections, plus the Repository interface it needs:
// listings and taxonomy; the seller-facing lifecycle (edit, sold, pause, remove,
// renew, moderation) and the sweeper; and selling, including the take-down quota.

type Repository interface {
	CreateListing(ctx context.Context, l *model.Listing) error
	GetByID(ctx context.Context, id string) (*model.Listing, error)
	List(ctx context.Context, q model.BrowseQuery) ([]model.Listing, error)
	ListByIDs(ctx context.Context, ids []string) ([]model.Listing, error)
	// Lifecycle transitions. Each is one guarded statement (see the lifecycle
	// section in repository/listing.go) and reports whether it applied; false means
	// the row had already moved on, which the service answers with 409.
	UpdateEditable(ctx context.Context, id string, priceCents int64, description string, now time.Time) (bool, error)
	SetSold(ctx context.Context, id, buyerID string) (bool, error)
	SetPaused(ctx context.Context, id string, days int) (bool, error)
	Resume(ctx context.Context, id string) (bool, error)
	SetRemoved(ctx context.Context, id string) (bool, error)
	Renew(ctx context.Context, id string, durationDays int) (bool, error)
	Suspend(ctx context.Context, id, reason string) (bool, error)
	// Selling: the buyer the seller named, that buyer's confirmation, the
	// seller's confirmed-sale list, and the take-down quota's ledger.
	ConfirmSale(ctx context.Context, listingID, buyerID string) (bool, error)
	ConfirmedSalesSince(ctx context.Context, sellerID string, since time.Time) ([]model.ConfirmedSale, error)
	RecordRemoval(ctx context.Context, sellerID, listingID string) error
	CountRemovalsSince(ctx context.Context, sellerID string, since time.Time) (int, error)
	Approve(ctx context.Context, id string) (bool, error)
	Reject(ctx context.Context, id, reason string) (bool, error)
	// Sweeper plumbing: the two time-driven flips, the cross-replica lock that
	// keeps one pass at a time, and the per-root document counts that
	// `make verify-search` compares with the index.
	ExpireDue(ctx context.Context, now *time.Time, limit int) ([]string, error)
	ResumeDue(ctx context.Context, now *time.Time, limit int) ([]string, error)
	RemoveStaleSold(ctx context.Context, now *time.Time, after time.Duration, limit int) ([]string, error)
	TrySweepLock(ctx context.Context) (func(context.Context), bool, error)
	DocCounts(ctx context.Context) (map[string]int, error)
	// Reservations. The row is the truth for WHO, listings.reserved_until is the
	// truth for WHEN, and the two are written in the same statement.
	CreateReservation(ctx context.Context, res *model.Reservation) error
	GetReservation(ctx context.Context, id string) (*model.Reservation, error)
	ActiveReservation(ctx context.Context, listingID string) (*model.Reservation, error)
	ReservationForBuyer(ctx context.Context, listingID, buyerID string) (*model.Reservation, error)
	ListReservations(ctx context.Context, listingID string) ([]model.Reservation, error)
	CountPendingReservations(ctx context.Context, listingID string) (int, error)
	ReservationCounts(ctx context.Context, listingIDs []string) (map[string]int, error)
	AcceptReservation(ctx context.Context, id string, endsAt time.Time, now *time.Time) (*model.Reservation, bool, error)
	CloseReservation(ctx context.Context, id, status, reason string, from []string, clearHold bool) (*model.Reservation, bool, error)
	ClosePendingReservations(ctx context.Context, listingID, keepID, status, reason string) ([]model.Reservation, error)
	EndHoldsForListing(ctx context.Context, listingID, reason string) ([]model.Reservation, error)
	EndDueReservations(ctx context.Context, now *time.Time, limit int) ([]model.Reservation, error)
	ExpireDueRequests(ctx context.Context, now *time.Time, ttl time.Duration, limit int) ([]model.Reservation, error)
	EndOrphanedReservations(ctx context.Context, now *time.Time, limit int) ([]model.Reservation, error)
	ClearStaleReservedUntil(ctx context.Context) (int, error)
	// Saving a listing: a person's own bookmarks, and the reads the page and the
	// hearts need. The saved page never touches Meilisearch — these rows are read
	// through the same JOIN as every other listing read, so nothing gains a way
	// past the index's visibility filter.
	InsertSaved(ctx context.Context, userID, listingID string, limit int) (bool, error)
	DeleteSaved(ctx context.Context, userID, listingID string) (bool, error)
	SavedByUser(ctx context.Context, userID, listingID string) (bool, error)
	ListSaved(ctx context.Context, userID string, limit int, before *time.Time, beforeID string) ([]model.SavedListing, error)
	SavedIDs(ctx context.Context, userID string, listingIDs []string) (map[string]string, error)
	// SaveCounts is the PUBLIC half of the same question: how many people have
	// saved each of these listings. It takes no user id on purpose — the number
	// beside a heart belongs to the listing, not to the reader.
	SaveCounts(ctx context.Context, listingIDs []string) (map[string]int64, error)
	// SavedUserIDs is the other direction — "who saved THIS listing?" — which is
	// a question only the fan-out asks, once per ended hold.
	SavedUserIDs(ctx context.Context, listingID string, limit int, excludeUserID string) ([]string, error)
	ListCategories(ctx context.Context) ([]model.Category, error)
	CategoryExists(ctx context.Context, id string) (bool, error)
	CategoryRoot(ctx context.Context, id string) (string, error)
	GetCategoryAttributes(ctx context.Context, categoryID string) ([]model.AttributeDef, error)
	CategoryCardAttrs(ctx context.Context, categoryID string) ([]string, error)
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
	ReportedBy(ctx context.Context, listingID, reporterID string) (bool, error)
	ListReports(ctx context.Context, listingID string) ([]model.Report, error)
	RecordView(ctx context.Context, listingID, userID string) (bool, error)
	ListBySeller(ctx context.Context, sellerID string) ([]model.Listing, error)
	ListForReindex(ctx context.Context, afterCreatedAt time.Time, afterID string, limit int) ([]model.Listing, error)
}

type Publisher interface {
	PublishCreated(ctx context.Context, evt model.ListingEvent) error
	// PublishSaleConfirmed announces a buyer's confirmation so auth-service can
	// count the seller's verified sales (one per distinct buyer).
	PublishSaleConfirmed(ctx context.Context, evt model.SaleConfirmedEvent) error
	PublishUpdated(ctx context.Context, evt model.ListingEvent) error
	PublishStatusChanged(ctx context.Context, evt model.ListingEvent) error
	PublishReported(ctx context.Context, evt model.ListingReportEvent) error
	PublishViewed(ctx context.Context, evt model.UserViewedEvent) error
	// PublishReservationChanged announces a hold beginning, being answered or
	// ending. messaging-service freezes a listing's threads from this event and
	// never asks listings-service whether a listing is held.
	PublishReservationChanged(ctx context.Context, evt model.ListingReservationEvent) error
	// PublishNotificationRequested asks the notification service for one letter.
	// This service does not send anything: it names the letter and the account, and
	// the service that owns the addresses and the switches does the rest.
	PublishNotificationRequested(ctx context.Context, req model.NotificationRequest) error
	// PublishListingAvailable is the BATCH: one hold ended, and these people
	// saved the listing. A different fact to a different audience, which is why
	// it is a topic of its own rather than a bigger reservation event.
	PublishListingAvailable(ctx context.Context, evt model.ListingAvailableEvent) error
}

// Config is this service's own settings.
type Config struct {
	// SiteURL is the public SITE (APP_BASE_URL), not the API. The letters this
	// service asks for link to listings, and a listing's address is the site's route:
	// the gateway serves /api/v1 and no pages at all. Mixing the two up is what put a
	// Next.js 404 in the unsubscribe link.
	SiteURL string
}

type Service struct {
	repo   Repository
	pub    Publisher
	logger *slog.Logger
	cfg    Config
}

func New(repo Repository, pub Publisher, logger *slog.Logger, cfg Config) *Service {
	if cfg.SiteURL == "" {
		// A dev default rather than an empty link: a letter that cannot be clicked is
		// worse than one pointing at localhost, and the value is configured in one
		// place (APP_BASE_URL, by cmd/main.go).
		cfg.SiteURL = "http://localhost:3000"
	}
	return &Service{repo: repo, pub: pub, logger: logger, cfg: cfg}
}

// listingURL is the absolute address of a listing, for a letter or an event.
func (s *Service) listingURL(listingID string) string {
	return strings.TrimSuffix(s.cfg.SiteURL, "/") + "/listing/" + listingID
}

func (s *Service) Create(ctx context.Context, sellerID, title, description, condition string, priceCents int64, categoryID, locationID, street string, pin *model.Pin, attributes map[string]string, imageURLs []string, durationDays *int) (*model.Listing, error) {
	// Publishing is one of the two writes an unconfirmed address may not make
	// (messaging a seller is the other): it is the abuse vector, and everything
	// read-only stays open. The claim rides in the access token, so this costs no
	// round trip; an absent identity (an internal caller, a test) is not the gate.
	if present, verified := sharedauth.VerifiedFromContext(ctx); present && !verified {
		// ErrEmailUnverified, not ErrForbidden: a client whose token predates the
		// confirmation can fix this itself by trading the token in, and can only know
		// to do that if the refusal is distinguishable from every other 403.
		return nil, sharederrors.ErrEmailUnverified("potvrdite e-poštu prije objave oglasa")
	}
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
	// The duration tier is the server's to decide: absent means the default, and
	// anything outside the published tiers is a 400 rather than a silently-accepted
	// number the sell page could never have offered.
	duration := model.DurationDefault
	if durationDays != nil {
		duration = *durationDays
	}
	if !model.ValidDuration(duration) {
		return nil, sharederrors.ErrInvalidInput("duration_days must be 30, 60, 90 or 0")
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
		ID:           idgen.NewID(),
		SellerID:     sellerID,
		Title:        title,
		Description:  description,
		PriceCents:   priceCents,
		Condition:    condition,
		CategoryID:   categoryID,
		LocationID:   locationID,
		Street:       street,
		Attributes:   attributes,
		ImageURLs:    imageURLs,
		Status:       model.StatusActive,
		DurationDays: duration,
		CreatedAt:    now,
		UpdatedAt:    now,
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
	created.Derive(time.Now())
	if err := s.enrichCardAttrs(ctx, []*model.Listing{created}); err != nil {
		return nil, err
	}
	s.publish(ctx, "created", created)
	return created, nil
}

// Get returns one listing for a reader. A `removed` listing is only readable in
// full by the person who removed it: anybody else gets the same state — so a dead
// link explains itself instead of looking like a typo — with the content stripped.
func (s *Service) Get(ctx context.Context, viewerID, id string) (*model.Listing, error) {
	l, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, sharederrors.ErrNotFound
	}
	now := time.Now()
	l.Derive(now)
	if l.State == model.StatusRemoved && viewerID != l.SellerID {
		stripContent(l)
	}
	if err := s.enrichCardAttrs(ctx, []*model.Listing{l}); err != nil {
		return nil, err
	}
	return l, nil
}

// List returns one page of the advertised listings. Visibility is decided by
// the repository's SQL predicate (the deadline, not the stored status), so a
// listing whose duration ran out is already gone before any sweeper has run.
func (s *Service) List(ctx context.Context, q model.BrowseQuery) ([]model.Listing, error) {
	if q.Limit <= 0 || q.Limit > maxBrowseLimit {
		q.Limit = defaultBrowseLimit
	}
	if q.Now.IsZero() {
		q.Now = time.Now()
	}
	list, err := s.repo.List(ctx, q)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	for i := range list {
		list[i].Derive(now)
	}
	if err := s.enrichAll(ctx, list); err != nil {
		return nil, err
	}
	return list, nil
}

// Browse paging bounds. The endpoint is public and unauthenticated, so it must
// never be able to ask for the whole catalogue in one request.
const (
	defaultBrowseLimit = 40
	maxBrowseLimit     = 100
)

// stripContent removes everything that is the ad's content rather than its
// identity, for a listing whose owner took it down (see Get).
func stripContent(l *model.Listing) {
	l.Description = ""
	l.ImageURLs = []string{}
	l.Attributes = map[string]string{}
	l.Street = ""
	l.Lat, l.Lon, l.PinLat, l.PinLon = nil, nil, nil, nil
	l.PinSource, l.PinSourceStored = "", ""
}

// minStreetQueryLen is the shortest prefix worth suggesting for: a single letter
// matches hundreds of streets in a city and helps nobody.
const minStreetQueryLen = 2

// ListMine returns the caller's own listings (every status, newest first) with
// their unique-view counters. Every row carries its derived `state` and `days_left`
// as well as the raw deadlines, so "Moji oglasi" shows a countdown without deciding
// anything itself: the server is the authority on what is still on offer.
func (s *Service) ListMine(ctx context.Context, sellerID string) ([]model.Listing, error) {
	list, err := s.repo.ListBySeller(ctx, sellerID)
	if err != nil {
		return nil, err
	}
	if list == nil {
		list = []model.Listing{}
	}
	now := time.Now()
	ids := make([]string, 0, len(list))
	for i := range list {
		list[i].Derive(now)
		ids = append(ids, list[i].ID)
	}
	if err := s.enrichAll(ctx, list); err != nil {
		return nil, err
	}
	// The reservation badge, in ONE extra query for the whole page: the seller has
	// to see that something is waiting without opening every ad. A failure here is
	// not worth failing the page over — the panel on the listing page is the truth.
	counts, err := s.repo.ReservationCounts(ctx, ids)
	if err != nil {
		s.logger.Error("reservation counts", "error", err, "rows", len(ids))
	} else {
		for i := range list {
			list[i].ReservationCount = counts[list[i].ID]
		}
	}
	return list, nil
}

// publish emits the event. Publish failures are logged, not fatal; lat/lon on the
// event come from the listing read-back (resolved via the JOIN).
// defaultRepublishBatch is the page size of Republish when the caller passes
// nothing sensible.
const defaultRepublishBatch = 200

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

// maxPinDistanceM is the coarse sanity cap between a submitted pin and the
// listing's own location row. Deliberately NOT the curated per-city radius table
// (@emptio/geo owns that one, in TypeScript — duplicating it here is the
// cross-language drift the maps parity contract warns about): the client draws the
// approximate-area circle and warns when a drag leaves it, while the server only
// refuses the impossible, i.e. a "Zagreb" listing pinned in Split.
const maxPinDistanceM = 50_000.0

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
		// Deadlines travel as unix seconds with 0 = "none", which is exactly
		// how the Avro record carries them: the search consumer's projection
		// reads them and nothing else.
		ExpiresAt:    unixOrZero(l.ExpiresAt),
		VisibleUntil: unixOrZero(l.VisibleUntil),
		SoldAt:       unixOrZero(l.SoldAt),
		PausedUntil:  unixOrZero(l.PausedUntil),
		// The hold's deadline rides on EVERY listing event, read from the row at
		// publish time — so a price edit an hour after an acceptance cannot blank
		// the card's badge, and the document's reserved_until is always the row's.
		ReservedUntil: unixOrZero(l.ReservedUntil),
	}
}

// unixOrZero keeps "no deadline" distinct from 1970 in the event payload.
func unixOrZero(t *time.Time) int64 {
	if t == nil {
		return 0
	}
	return t.Unix()
}

// --- the seller-facing lifecycle ---

// The seller's own moves: edit a published listing, mark it sold, pause it for a
// holiday, take it down, publish it again — plus the admin moderation route and the
// sweeper. Transitions are checked against the DERIVED state, because that is the state
// the seller is looking at, and ownership failures are 404, never 403.

// Counters exposed at /metrics. They are the reason a stuck sweeper is visible: if
// `emptio_listings_expired_total` stops moving while listings keep being published,
// the goroutine is off (or LISTINGS_SWEEP_INTERVAL is 0).
var (
	expiredCounter = health.NewCounter("emptio_listings_expired_total",
		"Listings the sweeper moved from active to expired")
	resumedCounter = health.NewCounter("emptio_listings_resumed_total",
		"Listings the sweeper returned from a seller pause to active")
	retiredCounter = health.NewCounter("emptio_listings_retired_total",
		"Sold listings the sweeper removed once their retention window passed")
)

// Edit applies a partial update to a seller's own listing. Only the fields the
// request carries are considered; anything a published listing no longer accepts is
// a 409, unless the value sent is the one already stored, in which case it is a
// no-op and a retry stays idempotent.
func (s *Service) Edit(ctx context.Context, userID, id string, e model.EditRequest) (*model.Listing, error) {
	l, err := s.owned(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	l.Derive(now)
	if l.State == model.StatusSuspended {
		return nil, sharederrors.ErrConflictMsg("oglas je na pregledu i ne može se mijenjati")
	}
	if e.Empty() {
		return nil, sharederrors.ErrInvalidInput("no fields to update")
	}
	if locked := e.LockedChanges(l); len(locked) > 0 {
		return nil, sharederrors.ErrConflictMsg(
			"nakon objave mogu se mijenjati samo cijena i opis (poslano: " + strings.Join(locked, ", ") + ")")
	}
	if e.PriceCents != nil && *e.PriceCents <= 0 {
		return nil, sharederrors.ErrInvalidInput("price_cents must be positive")
	}
	if e.PriceCents == nil && e.Description == nil {
		// Everything sent was a no-op (an identical title, say). Report success
		// with the row as it stands instead of writing a pointless UPDATE.
		return l, nil
	}
	price, description := l.PriceCents, l.Description
	if e.PriceCents != nil {
		price = *e.PriceCents
	}
	if e.Description != nil {
		description = *e.Description
	}
	if _, err := s.repo.UpdateEditable(ctx, id, price, description, now.UTC()); err != nil {
		return nil, err
	}
	updated, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, sharederrors.ErrNotFound
	}
	updated.Derive(time.Now())
	s.publish(ctx, "updated", updated)
	return updated, nil
}

// sweepBatch caps how many rows one statement of a pass flips; the ticker
// simply runs again 60 seconds later if there were more.
const sweepBatch = 500

// owned loads a listing and enforces that the caller is its seller. A missing
// listing and somebody else's listing are both 404: telling a stranger that an
// id exists is already a leak.
func (s *Service) owned(ctx context.Context, userID, id string) (*model.Listing, error) {
	l, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if l == nil || l.SellerID != userID {
		return nil, sharederrors.ErrNotFound
	}
	return l, nil
}

// reload reads a listing back after a transition (through the JOIN, so the
// payload is complete), derives its display state and publishes the event.
func (s *Service) reload(ctx context.Context, eventType, id string) (*model.Listing, error) {
	l, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, sharederrors.ErrNotFound
	}
	l.Derive(time.Now())
	if err := s.enrichCardAttrs(ctx, []*model.Listing{l}); err != nil {
		return nil, err
	}
	s.publish(ctx, eventType, l)
	return l, nil
}

// --- selling ---

// Marking a listing sold, naming the buyer, and the buyer's confirmation —
// plus the take-down quota that nudges sellers towards "prodano" instead of
// "ukloni".

// removalQuota is how many listings one seller may take down by hand inside removalWindow.
// A removed listing is final and invisible everywhere, while a sold one keeps its history
// and tells buyers the item is gone — so the quota makes the honest action the cheap one.
// It rations manual removals only: the cleanup of stale sold listings never touches it.
const (
	removalQuota  = 5
	removalWindow = 30 * 24 * time.Hour
)

// soldRetention is how long a sold listing stays in the working set before the
// sweeper removes it for good: a finished ad has done its job, and leaving it (and
// its search document) around forever is what makes the catalogue grow without
// bound. 0 disables the pass.
const soldRetention = 30 * 24 * time.Hour
