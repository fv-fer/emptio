// Package service holds the listings business logic: validation, the six-state
// lifecycle (including selling and the sweeper that materialises what time does),
// and event publishing (publish-after-commit, failures logged not fatal).
package service

import (
	"context"
	"fmt"
	"log/slog"
	"math"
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

// ReportedBy answers "has this person already reported this listing?".
//
// Its own read rather than a flag on the listing payload: the listing page is a
// SERVER component whose read carries no viewer token, so a flag there would never
// reach the browser. The component that needs the answer runs in the session.
func (s *Service) ReportedBy(ctx context.Context, userID, listingID string) (bool, error) {
	if userID == "" {
		return false, nil
	}
	l, err := s.repo.GetByID(ctx, listingID)
	if err != nil {
		return false, err
	}
	if l == nil {
		return false, sharederrors.ErrNotFound
	}
	return s.repo.ReportedBy(ctx, listingID, userID)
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

// Streets suggests street names for the sell page's autocomplete, scoped to the
// location the seller picked. A neighbourhood resolves to its parent city, while a
// county or the country has no street scope at all — both return an empty list
// rather than an error, since the seller can always type their own text and drag
// the pin.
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

// Report records a user's report on a listing and publishes listings.reported
// (best-effort). A duplicate report from the same user surfaces as ErrConflict.
//
// Two rules the server owns: you cannot report your own listing (which used to inflate
// the one number a moderator sorts by), and the note is optional but trimmed and capped —
// it is free text from a stranger that ends up on a moderator's screen.
func (s *Service) Report(ctx context.Context, userID, listingID, reason, note string) (*model.Report, error) {
	l, err := s.repo.GetByID(ctx, listingID)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, sharederrors.ErrNotFound
	}
	if l.SellerID == userID {
		return nil, sharederrors.ErrInvalidInput("ne možete prijaviti vlastiti oglas")
	}
	if !model.ValidReportReasons[reason] {
		return nil, sharederrors.ErrInvalidInput("reason must be one of fraud, counterfeit, prohibited, other")
	}
	note = strings.TrimSpace(note)
	if runes := []rune(note); len(runes) > model.ReportNoteMaxLen {
		return nil, sharederrors.ErrInvalidInput("note is too long (max 500 characters)")
	}
	rep := &model.Report{
		ID:         idgen.NewID(),
		ListingID:  listingID,
		ReporterID: userID,
		Reason:     reason,
		Note:       note,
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
		Note:        note,
		ReportCount: count,
		CreatedAt:   rep.CreatedAt,
	}); err != nil {
		s.logger.Error("publish listing reported", "listing_id", listingID, "error", err)
	}
	return rep, nil
}

// Reports is the moderator's read of a listing's reports, newest first. Only the
// route's admin gate protects it: the reports of one listing are not something a
// seller, or the reported reporter, may enumerate.
//
// The listing does not have to exist any more — a report is a record of what
// somebody saw, and deleting the ad must not delete the evidence.
func (s *Service) Reports(ctx context.Context, listingID string) ([]model.Report, error) {
	reports, err := s.repo.ListReports(ctx, listingID)
	if err != nil {
		return nil, err
	}
	if reports == nil {
		// Never nil on the wire: an admin screen mapping over null is a crash,
		// and "no reports" is not the same answer as "not loaded".
		return []model.Report{}, nil
	}
	// ReportCount means "how many reports this LISTING has" everywhere else (it is
	// what the POST response carries and what the fraud score compares), so the list
	// stamps the same total on every row rather than leaving zeroes that look like a
	// bug. One indexed count, on an admin screen.
	count, err := s.repo.CountReports(ctx, listingID)
	if err != nil {
		return nil, err
	}
	for i := range reports {
		reports[i].ReportCount = count
	}
	return reports, nil
}

// View records that a user viewed a listing. The unique view is persisted in the
// listings DB (at most once per person) and the user.viewed event is always
// published: search-service keeps its recency and recommendation profile on every
// event while deduplicating its own counter.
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

// Republish re-emits every live listing as a listings.updated event so the search
// index picks up coordinates the API has since re-resolved. A search document only
// changes when a listing is (re-)published, so this is what makes /map and geo filters
// agree with the listing endpoints after a pin change. Idempotent; returns how many
// listings were re-published.
//
// Unlike publish(), failures here are returned rather than logged: a one-shot tool
// must not report success after a partial run.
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
// listing's own location row. Deliberately NOT the curated per-city radius table
// (@emptio/geo owns that one, in TypeScript — duplicating it here is the
// cross-language drift the maps parity contract warns about): the client draws the
// approximate-area circle and warns when a drag leaves it, while the server only
// refuses the impossible, i.e. a "Zagreb" listing pinned in Split.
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
// clears them, which is how "back to the suggested location" works: the stored
// columns go back to NULL, so `pin_source IS NULL` stays the one unambiguous test
// for "this listing has no pin".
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

// Durations returns the duration tiers the API accepts (public: the sell page
// renders these instead of hard-coding its own list).
func (s *Service) Durations() []model.DurationOption {
	return model.DurationOptions
}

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

// SetStatus applies a seller's own state change (PATCH …/{id}/status): sold from active
// or paused, paused from active with days ∈ {1,3,7}, active from paused (an early
// return, handing back the unused days), and removed from anything except
// removed/suspended — final.
//
// `expired` and `suspended` are rejected with 400 for everyone: a deadline expires a
// listing, not a client, and suspension is a moderator's decision on its own route.
func (s *Service) SetStatus(ctx context.Context, userID, id, status string, days *int) (*model.Listing, error) {
	if !model.SellerStatuses[status] {
		if status == model.StatusExpired {
			return nil, sharederrors.ErrInvalidInput("status cannot be expired: the deadline expires a listing")
		}
		if status == model.StatusSuspended {
			return nil, sharederrors.ErrInvalidInput("status cannot be suspended: that is a moderation decision")
		}
		return nil, sharederrors.ErrInvalidInput("status must be active, sold, paused or removed")
	}
	l, err := s.owned(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	l.Derive(time.Now())
	if l.Status == model.StatusSuspended {
		return nil, sharederrors.ErrConflictMsg("oglas je na pregledu")
	}

	var applied bool
	switch status {
	case model.StatusSold:
		// A paused listing can be sold too (the seller came back and sold it
		// offline), which is why this asks "on offer OR paused" rather than just
		// onOffer.
		if !onOffer(l.State) && l.State != model.StatusPaused {
			return nil, stateConflict(l.State, "prodati se može samo aktivan oglas")
		}
		// The status route is the shortcut: it marks the listing sold without naming
		// a buyer ("sold to somebody else"). The full flow is POST /listings/{id}/sale.
		applied, err = s.repo.SetSold(ctx, id, "")
	case model.StatusPaused:
		if !onOffer(l.State) {
			return nil, stateConflict(l.State, "pauzirati se može samo aktivan oglas")
		}
		if days == nil {
			return nil, sharederrors.ErrInvalidInput("days is required when pausing (1, 3 or 7)")
		}
		if !model.ValidPauseDays(*days) {
			return nil, sharederrors.ErrInvalidInput("days must be 1, 3 or 7")
		}
		// Pausing a RESERVED listing is allowed, and it ends the hold: the buyer is
		// told (endHold below) rather than left holding a listing that is not on the
		// board. Refusing the pause would trap the seller in a hold they can no
		// longer honour.
		applied, err = s.repo.SetPaused(ctx, id, *days)
	case model.StatusActive:
		if l.State != model.StatusPaused {
			return nil, stateConflict(l.State, "vratiti se može samo pauziran oglas")
		}
		applied, err = s.repo.Resume(ctx, id)
	case model.StatusRemoved:
		if l.State == model.StatusRemoved {
			return nil, stateConflict(l.State, "oglas je već uklonjen")
		}
		// A SOLD listing is not the seller's to erase: its record is what the buyer
		// was asked to confirm, and deleting the ad right after somebody put their
		// name on it would make the confirmation meaningless. It leaves the board by
		// itself once the retention window passes.
		if l.State == model.StatusSold {
			return nil, sharederrors.ErrConflictMsg(
				"prodani oglas se uklanja automatski i ne može se ručno ukloniti")
		}
		// The monthly quota is checked before the write and recorded after it:
		// a refused or raced removal must never burn one of the five.
		if err := s.checkRemovalQuota(ctx, userID); err != nil {
			return nil, err
		}
		applied, err = s.repo.SetRemoved(ctx, id)
		if err == nil && applied {
			if rerr := s.repo.RecordRemoval(ctx, userID, id); rerr != nil {
				// The listing IS removed; failing the request now would be a lie.
				// The ledger is what protects the quota, so a write failure here
				// is worth an error log rather than a 500 on a completed action.
				s.logger.Error("record removal", "listing_id", id, "seller_id", userID, "error", rerr)
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if !applied {
		// The row moved between the read above and the write: exactly the race
		// the guarded single statement exists to lose safely.
		return nil, sharederrors.ErrConflict
	}
	// A listing that has left the board cannot be held: a hold on an ad nobody can
	// buy is not a hold. `paused` ends it too — the seller is away, and the buyer who
	// was holding it has to be told either way, which is what ending the row does.
	switch status {
	case model.StatusSold:
		s.endHold(ctx, id, model.ReasonSold)
	case model.StatusPaused, model.StatusRemoved:
		s.endHold(ctx, id, model.ReasonListingGone)
	}
	return s.reload(ctx, "status_changed", id)
}

// Renew publishes an expired listing again with a fresh duration — the listing's
// own tier unless the body asks for another one. Only an expired listing renews:
// `removed` is final (publish a new listing instead) and everything else is live.
func (s *Service) Renew(ctx context.Context, userID, id string, durationDays *int) (*model.Listing, error) {
	l, err := s.owned(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	l.Derive(time.Now())
	if l.State != model.StatusExpired {
		return nil, stateConflict(l.State, "ponovno se može objaviti samo istekao oglas")
	}
	duration := l.DurationDays
	if durationDays != nil {
		duration = *durationDays
	}
	if !model.ValidDuration(duration) {
		return nil, sharederrors.ErrInvalidInput("duration_days must be 30, 60, 90 or 0")
	}
	applied, err := s.repo.Renew(ctx, id, duration)
	if err != nil {
		return nil, err
	}
	if !applied {
		return nil, sharederrors.ErrConflict
	}
	return s.reload(ctx, "updated", id)
}

// Moderation is the moderator's side of the same state machine, on its own
// admin-only route: a suspend hides a listing and stops its clock, an approve
// restores exactly the days it had, a reject removes it for good.
func (s *Service) Moderate(ctx context.Context, id, action, reason string) (*model.Listing, error) {
	l, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, sharederrors.ErrNotFound
	}
	l.Derive(time.Now())

	var applied bool
	switch action {
	case "suspend":
		// A reserved listing IS on offer, so a moderator can suspend it — the
		// hold ends below, and the reserver is told rather than left holding an
		// ad under review.
		if !onOffer(l.State) {
			return nil, stateConflict(l.State, "suspending needs an active listing")
		}
		applied, err = s.repo.Suspend(ctx, id, reason)
	case "approve":
		if l.Status != model.StatusSuspended {
			return nil, stateConflict(l.State, "approving needs a suspended listing")
		}
		applied, err = s.repo.Approve(ctx, id)
	case "reject":
		if l.Status != model.StatusSuspended {
			return nil, stateConflict(l.State, "rejecting needs a suspended listing")
		}
		applied, err = s.repo.Reject(ctx, id, reason)
	default:
		return nil, sharederrors.ErrInvalidInput("action must be suspend, approve or reject")
	}
	if err != nil {
		return nil, err
	}
	if !applied {
		return nil, sharederrors.ErrConflict
	}
	s.logger.Info("listing moderation", "listing_id", id, "action", action, "reason", reason)
	if action == "suspend" || action == "reject" {
		// A moderator taking a listing down ends any hold on it — the listing is
		// no longer on offer, and the person holding it is waiting on something
		// that has left the board.
		s.endHold(ctx, id, model.ReasonListingGone)
	}
	return s.reload(ctx, "status_changed", id)
}

// SweepDue runs one sweeper pass: expire what is due, end the holidays that are over,
// retire the sold ads past retention and close the reservation rows each of those
// implies — then publish the change for every affected row. A lost publish costs
// tidiness, never correctness: the read paths already decide by deadline.
//
// `now` pins the reference instant so tests can sweep weeks into the future in
// microseconds; the zero value means "the database clock decides". The whole pass is
// guarded by a Postgres advisory lock, so a second replica skips its tick, not races.
func (s *Service) SweepDue(ctx context.Context, now time.Time) (expired, resumed int, err error) {
	release, ok, err := s.repo.TrySweepLock(ctx)
	if err != nil {
		return 0, 0, err
	}
	if !ok {
		return 0, 0, nil
	}
	defer release(ctx)

	var pinned *time.Time
	if !now.IsZero() {
		pinned = &now
	}
	expiredIDs, err := s.repo.ExpireDue(ctx, pinned, sweepBatch)
	if err != nil {
		return 0, 0, err
	}
	resumedIDs, err := s.repo.ResumeDue(ctx, pinned, sweepBatch)
	if err != nil {
		return 0, 0, err
	}
	// The third — and last — thing time does to a listing: a sold ad that has been
	// sold for a month is finished, so it leaves the working set (and the index) for
	// good. It is deliberate that this does NOT spend the seller's take-down quota.
	var retiredIDs []string
	if soldRetention > 0 {
		retiredIDs, err = s.repo.RemoveStaleSold(ctx, pinned, soldRetention, sweepBatch)
		if err != nil {
			return 0, 0, err
		}
		retiredCounter.Add(int64(len(retiredIDs)))
	}
	expired, resumed = len(expiredIDs), len(resumedIDs)
	expiredCounter.Add(int64(expired))
	resumedCounter.Add(int64(resumed))

	// The reservations, in this order: the holds whose deadline passed, the asks nobody
	// answered, then the rows whose listing has left the board — the last one AFTER the
	// expiry above, because a listing that just expired is what it looks for.
	//
	// None of this is what ENDS a hold: every reader compares ends_at against its own
	// clock. This makes the row agree, and publishes what the letters are built on.
	endedHolds, herr := s.repo.EndDueReservations(ctx, pinned, sweepBatch)
	if herr != nil {
		return expired, resumed, herr
	}
	expiredAsks, aerr := s.repo.ExpireDueRequests(ctx, pinned, model.ReservationRequestTTL, sweepBatch)
	if aerr != nil {
		return expired, resumed, aerr
	}
	orphans, oerr := s.repo.EndOrphanedReservations(ctx, pinned, sweepBatch)
	if oerr != nil {
		return expired, resumed, oerr
	}
	// The invariant net: reserved_until is set exactly while an `active` row exists.
	// Cheap and idempotent, so a half-finished write heals instead of leaving a card
	// badged "Rezervirano" for good.
	if n, cerr := s.repo.ClearStaleReservedUntil(ctx); cerr != nil {
		s.logger.Error("clear stale reserved_until", "error", cerr)
	} else if n > 0 {
		s.logger.Warn("cleared stale reserved_until", "listings", n)
	}
	for _, group := range [][]model.Reservation{endedHolds, expiredAsks, orphans} {
		for i := range group {
			s.publishReservation(ctx, &group[i])
		}
	}
	// The savers are told about ONE of those three groups, and only when the listing
	// really is back on the board: a hold that ended because the thing was sold is
	// not "available again". Published after the rows are closed and the listing's
	// deadline is cleared, so the payload describes the listing as it is now.
	s.notifySaversOfEndedHolds(ctx, endedHolds)
	if len(endedHolds) > 0 || len(expiredAsks) > 0 || len(orphans) > 0 {
		s.logger.Info("sweep reservations", "ended_holds", len(endedHolds),
			"expired_requests", len(expiredAsks), "orphaned", len(orphans))
	}

	if expired > 0 || resumed > 0 || len(retiredIDs) > 0 {
		s.logger.Info("sweep", "expired", expired, "resumed", resumed, "retired", len(retiredIDs))
	}
	// The listings a hold just ended on need re-projecting too: their own status
	// did not move (they are still active), only their reserved_until did — and
	// that is what the card's badge is drawn from.
	holdEndedIDs := make([]string, 0, len(endedHolds)+len(orphans))
	for _, group := range [][]model.Reservation{endedHolds, orphans} {
		for i := range group {
			holdEndedIDs = append(holdEndedIDs, group[i].ListingID)
		}
	}
	// Publish after commit, one event per row, failures logged (never fatal):
	// the index is a projection, and the truth is the deadline.
	for _, ids := range [][]string{expiredIDs, resumedIDs, retiredIDs, holdEndedIDs} {
		rows, lerr := s.repo.ListByIDs(ctx, ids)
		if lerr != nil {
			s.logger.Error("sweep re-read", "error", lerr, "rows", len(ids))
			continue
		}
		for i := range rows {
			s.publish(ctx, "status_changed", &rows[i])
		}
	}
	return expired, resumed, nil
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

// onOffer reports whether a listing is still on the board as far as its seller is
// concerned: `active` or `reserved` — a hold does not take the listing away from its
// seller, it only stops OTHER buyers writing. Every guard that used to ask "is this
// active?" asks this instead, because the derived state grew a third answer.
func onOffer(state string) bool {
	return state == model.StatusActive || state == model.StatusReserved
}

// stateConflict explains a transition the current state does not allow, naming
// the state so a client log says what actually happened.
func stateConflict(state, want string) error {
	return sharederrors.ErrConflictMsg("cannot change a " + state + " listing: " + want)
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
