package service_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"strings"
	"testing"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/fv-fer/emptio/services/listings/internal/service"
)

func ptr[T any](v T) *T { return &v }

// mockRepo implements service.Repository. GetByID and Update COPY structs so
// that service-side mutations never alias the mock's stored state (mirrors the
// real repo's fresh-row semantics).
type mockRepo struct {
	listing            *model.Listing
	listings           []model.Listing
	categories         []model.Category
	cities             []model.Location
	counties           []model.Location
	neighbourhoods     []model.Location
	locExists          bool
	catExists          *bool
	catRoot            string
	attrDefs           []model.AttributeDef
	manufacturers      []model.Manufacturer
	manufacturerExists *bool
	vehicleModels      []model.VehicleModel
	modelExists        *bool
	vehicleEngines     []model.VehicleEngine
	gotCategoryID      string
	gotManufacturerID  int64
	createErr          error
	getErr             error
	listErr            error
	updateErr          error
	setStatusErr       error
	createCount        int
	updateCount        int
	setCount           int
	updated            *model.Listing
	statusSet          []string
	reportErr          error
	reportCount        int
	reportCountErr     error
	reportedBy         bool
	reportedByErr      error
	reports            []model.Report
	reportsErr         error
	viewFirst          bool
	viewErr            error
	reindexErr         error
	reindexDone        bool
	reindexCalls       int
	location           *model.Location
	locationErr        error
	noLocation         bool
	streets            []model.Street
	streetErr          error
	streetQuery        string
	streetCity         string
	streetLimit        int
	// lifecycle recording
	transitions       []string
	sweeps            []string
	expireIDs         []string
	resumeIDs         []string
	docCounts         map[string]int
	gotDays           int
	gotReason         string
	gotBrowse         model.BrowseQuery
	transitionErr     error
	transitionRefused bool
	sweepErr          error
	lockBusy          bool
	lockErr           error
	lockReleased      bool
	sweepNow          *time.Time
	gotBuyer          string
	sales             []model.ConfirmedSale
	salesErr          error
	retireIDs         []string
	removals          []string
	removalCount      *int
	removalErr        error
	// Reservations and saved listings. Their methods live in reservation_test.go
	// and saved_test.go: the mock is one type across this package's files, and
	// splitting the methods by the feature they serve is what keeps each file
	// about the thing its tests are about.
	reservations   []model.Reservation
	reservationErr error
	saved          map[string]map[string]time.Time
	savedErr       error
	cardAttrs      []string
}

func (m *mockRepo) CreateListing(_ context.Context, l *model.Listing) error {
	m.createCount++
	m.listing = l
	return m.createErr
}

func (m *mockRepo) GetByID(_ context.Context, id string) (*model.Listing, error) {
	if m.getErr != nil {
		return nil, m.getErr
	}
	if m.listing == nil || m.listing.ID != id {
		return nil, nil
	}
	cp := *m.listing
	return &cp, nil
}

func (m *mockRepo) List(_ context.Context, q model.BrowseQuery) ([]model.Listing, error) {
	m.gotBrowse = q
	return m.listings, m.listErr
}

// mutate applies a transition to the stored listing the way the real
// single-statement update does, so the service's read-back observes the new
// state. returning false mirrors "the row was not in the expected state".
func (m *mockRepo) mutate(f func(l *model.Listing)) bool {
	if m.listing == nil {
		return false
	}
	cp := *m.listing
	f(&cp)
	m.listing = &cp
	return true
}

func (m *mockRepo) UpdateEditable(_ context.Context, _ string, priceCents int64, description string, now time.Time) (bool, error) {
	m.transitions = append(m.transitions, "edit")
	if m.transitionErr != nil {
		return false, m.transitionErr
	}
	if m.transitionRefused {
		return false, nil
	}
	return m.mutate(func(l *model.Listing) {
		l.PriceCents, l.Description, l.UpdatedAt = priceCents, description, now
	}), nil
}

func (m *mockRepo) SetSold(_ context.Context, _, buyerID string) (bool, error) {
	m.transitions = append(m.transitions, "sold")
	m.gotBuyer = buyerID
	if m.transitionErr != nil {
		return false, m.transitionErr
	}
	if m.transitionRefused {
		return false, nil
	}
	now := time.Now()
	grace := now.Add(model.SoldSearchGrace)
	return m.mutate(func(l *model.Listing) {
		l.Status, l.SoldAt, l.VisibleUntil, l.PausedUntil = model.StatusSold, &now, &grace, nil
		if buyerID == "" {
			l.SoldToUserID = nil
		} else {
			buyer := buyerID
			l.SoldToUserID = &buyer
		}
	}), nil
}

func (m *mockRepo) ConfirmSale(_ context.Context, listingID, buyerID string) (bool, error) {
	m.transitions = append(m.transitions, "confirm")
	if m.transitionErr != nil {
		return false, m.transitionErr
	}
	// Mirror the statement's guards: only the named buyer, and only once
	// (the SQL has `AND sale_confirmed_at IS NULL`).
	if m.listing == nil || m.listing.SoldToUserID == nil || *m.listing.SoldToUserID != buyerID {
		return false, nil
	}
	if m.listing.SaleConfirmedAt != nil {
		return false, nil
	}
	now := time.Now()
	applied := m.mutate(func(l *model.Listing) { l.SaleConfirmedAt = &now })
	return applied, nil
}

func (m *mockRepo) ConfirmedSalesSince(_ context.Context, _ string, since time.Time) ([]model.ConfirmedSale, error) {
	var out []model.ConfirmedSale
	for _, s := range m.sales {
		if s.ConfirmedAt.After(since) {
			out = append(out, s)
		}
	}
	return out, m.salesErr
}

func (m *mockRepo) RecordRemoval(_ context.Context, sellerID, listingID string) error {
	m.removals = append(m.removals, listingID)
	return m.removalErr
}

func (m *mockRepo) CountRemovalsSince(_ context.Context, _ string, _ time.Time) (int, error) {
	if m.removalCount != nil {
		return *m.removalCount, m.removalErr
	}
	return len(m.removals), m.removalErr
}

func (m *mockRepo) RemoveStaleSold(_ context.Context, _ *time.Time, _ time.Duration, _ int) ([]string, error) {
	m.sweeps = append(m.sweeps, "retire")
	return m.retireIDs, m.sweepErr
}

func (m *mockRepo) SetPaused(_ context.Context, _ string, days int) (bool, error) {
	m.transitions = append(m.transitions, "paused")
	m.gotDays = days
	if m.transitionErr != nil {
		return false, m.transitionErr
	}
	if m.transitionRefused {
		return false, nil
	}
	now := time.Now()
	until := now.AddDate(0, 0, days)
	return m.mutate(func(l *model.Listing) {
		l.Status, l.PausedUntil = model.StatusPaused, &until
		if l.ExpiresAt != nil {
			extended := l.ExpiresAt.AddDate(0, 0, days)
			l.ExpiresAt, l.VisibleUntil = &extended, &extended
		}
	}), nil
}

func (m *mockRepo) Resume(_ context.Context, _ string) (bool, error) {
	m.transitions = append(m.transitions, "resume")
	if m.transitionErr != nil {
		return false, m.transitionErr
	}
	if m.transitionRefused {
		return false, nil
	}
	return m.mutate(func(l *model.Listing) {
		l.Status, l.PausedUntil = model.StatusActive, nil
	}), nil
}

func (m *mockRepo) SetRemoved(_ context.Context, _ string) (bool, error) {
	m.transitions = append(m.transitions, "removed")
	if m.transitionErr != nil {
		return false, m.transitionErr
	}
	if m.transitionRefused {
		return false, nil
	}
	return m.mutate(func(l *model.Listing) { l.Status, l.PausedUntil = model.StatusRemoved, nil }), nil
}

func (m *mockRepo) Renew(_ context.Context, _ string, durationDays int) (bool, error) {
	m.transitions = append(m.transitions, "renew")
	m.gotDays = durationDays
	if m.transitionErr != nil {
		return false, m.transitionErr
	}
	if m.transitionRefused {
		return false, nil
	}
	now := time.Now()
	return m.mutate(func(l *model.Listing) {
		l.Status, l.DurationDays, l.PausedUntil, l.SoldAt = model.StatusActive, durationDays, nil, nil
		if durationDays == model.DurationUnlimited {
			l.ExpiresAt, l.VisibleUntil = nil, nil
			return
		}
		until := now.AddDate(0, 0, durationDays)
		l.ExpiresAt, l.VisibleUntil = &until, &until
	}), nil
}

func (m *mockRepo) Suspend(_ context.Context, _, reason string) (bool, error) {
	m.transitions = append(m.transitions, "suspend")
	m.gotReason = reason
	if m.transitionErr != nil {
		return false, m.transitionErr
	}
	if m.transitionRefused {
		return false, nil
	}
	now := time.Now()
	return m.mutate(func(l *model.Listing) {
		l.Status, l.SuspendedAt, l.SuspensionReason, l.PausedUntil = model.StatusSuspended, &now, reason, nil
	}), nil
}

func (m *mockRepo) Approve(_ context.Context, _ string) (bool, error) {
	m.transitions = append(m.transitions, "approve")
	if m.transitionErr != nil {
		return false, m.transitionErr
	}
	if m.transitionRefused {
		return false, nil
	}
	now := time.Now()
	return m.mutate(func(l *model.Listing) {
		// The real statement restores the remaining duration as
		// NOW() + (expires_at - suspended_at).
		if l.ExpiresAt != nil && l.SuspendedAt != nil {
			restored := now.Add(l.ExpiresAt.Sub(*l.SuspendedAt))
			l.ExpiresAt, l.VisibleUntil = &restored, &restored
		}
		l.Status, l.SuspendedAt, l.SuspensionReason = model.StatusActive, nil, ""
	}), nil
}

func (m *mockRepo) Reject(_ context.Context, _, reason string) (bool, error) {
	m.transitions = append(m.transitions, "reject")
	m.gotReason = reason
	if m.transitionErr != nil {
		return false, m.transitionErr
	}
	if m.transitionRefused {
		return false, nil
	}
	return m.mutate(func(l *model.Listing) {
		l.Status, l.SuspendedAt = model.StatusRemoved, nil
		if reason != "" {
			l.SuspensionReason = reason
		}
	}), nil
}

func (m *mockRepo) ExpireDue(_ context.Context, now *time.Time, _ int) ([]string, error) {
	m.sweeps = append(m.sweeps, "expire")
	m.sweepNow = now
	if m.sweepErr != nil {
		return nil, m.sweepErr
	}
	// Mirror the statement: the sweeper MATERIALISES what time already did, so
	// a listing whose duration has run out flips to `expired` here too. Without
	// this the mock would keep reporting a listing as active after its deadline
	// passed, and every rule that reads the derived state after a sweep (the
	// savers' "it is available again", above all) would be tested against a
	// listing that cannot exist.
	at := time.Now()
	if now != nil {
		at = *now
	}
	if m.listing != nil && m.listing.Status == model.StatusActive &&
		m.listing.ExpiresAt != nil && !m.listing.ExpiresAt.After(at) {
		id := m.listing.ID
		m.mutate(func(l *model.Listing) { l.Status = model.StatusExpired })
		return append([]string{id}, m.expireIDs...), nil
	}
	return m.expireIDs, nil
}

func (m *mockRepo) ResumeDue(_ context.Context, now *time.Time, _ int) ([]string, error) {
	m.sweeps = append(m.sweeps, "resume")
	m.sweepNow = now
	return m.resumeIDs, m.sweepErr
}

func (m *mockRepo) TrySweepLock(_ context.Context) (func(context.Context), bool, error) {
	if m.lockErr != nil {
		return nil, false, m.lockErr
	}
	if m.lockBusy {
		return nil, false, nil
	}
	return func(context.Context) { m.lockReleased = true }, true, nil
}

func (m *mockRepo) DocCounts(_ context.Context) (map[string]int, error) {
	return m.docCounts, nil
}

func (m *mockRepo) ListByIDs(_ context.Context, ids []string) ([]model.Listing, error) {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var out []model.Listing
	for _, l := range m.listings {
		if want[l.ID] {
			out = append(out, l)
		}
	}
	return out, nil
}

func (m *mockRepo) ListCategories(_ context.Context) ([]model.Category, error) {
	return m.categories, nil
}

func (m *mockRepo) CategoryExists(_ context.Context, _ string) (bool, error) {
	if m.catExists == nil {
		return true, nil // default: known category (legacy behavior)
	}
	return *m.catExists, nil
}

func (m *mockRepo) CategoryRoot(_ context.Context, _ string) (string, error) {
	return m.catRoot, nil
}

func (m *mockRepo) GetCategoryAttributes(_ context.Context, _ string) ([]model.AttributeDef, error) {
	return m.attrDefs, nil
}

func (m *mockRepo) ListCategoryManufacturers(_ context.Context, _ string) ([]model.Manufacturer, error) {
	return m.manufacturers, nil
}

func (m *mockRepo) ManufacturerExists(_ context.Context, id int64) (bool, error) {
	if m.manufacturerExists == nil {
		return true, nil // default: known manufacturer
	}
	return *m.manufacturerExists, nil
}

func (m *mockRepo) ListManufacturerModels(_ context.Context, categoryID string, manufacturerID int64) ([]model.VehicleModel, error) {
	m.gotCategoryID = categoryID
	m.gotManufacturerID = manufacturerID
	return m.vehicleModels, nil
}

func (m *mockRepo) ModelExists(_ context.Context, id int64) (bool, error) {
	if m.modelExists == nil {
		return true, nil // default: known model
	}
	return *m.modelExists, nil
}

func (m *mockRepo) ListModelEngines(_ context.Context, _ int64) ([]model.VehicleEngine, error) {
	return m.vehicleEngines, nil
}

func (m *mockRepo) ListCities(_ context.Context) ([]model.Location, error) {
	return m.cities, nil
}

func (m *mockRepo) ListCounties(_ context.Context) ([]model.Location, error) {
	return m.counties, nil
}

func (m *mockRepo) ListNeighbourhoods(_ context.Context, parentID string) ([]model.Location, error) {
	return m.neighbourhoods, nil
}

func (m *mockRepo) LocationExists(_ context.Context, _ string) (bool, error) {
	return m.locExists, nil
}

// LocationByID serves the pin sanity check and the street scope: tests that
// submit a pin or look up streets either set m.location explicitly or fall back
// to the Osijek fixture the others use.
func (m *mockRepo) LocationByID(_ context.Context, id string) (*model.Location, error) {
	if m.locationErr != nil {
		return nil, m.locationErr
	}
	if m.noLocation {
		return nil, nil
	}
	if m.location != nil {
		return m.location, nil
	}
	lat, lon := 45.5549, 18.6955
	return &model.Location{ID: id, Type: model.LocationTypeCity, Name: "Osijek", Lat: &lat, Lon: &lon}, nil
}

func (m *mockRepo) SearchStreets(_ context.Context, cityID, q string, limit int) ([]model.Street, error) {
	m.streetQuery = q
	m.streetCity = cityID
	m.streetLimit = limit
	return m.streets, m.streetErr
}

func (m *mockRepo) CreateReport(_ context.Context, _ *model.Report) error {
	return m.reportErr
}

func (m *mockRepo) CountReports(_ context.Context, _ string) (int, error) {
	return m.reportCount, m.reportCountErr
}

func (m *mockRepo) ReportedBy(_ context.Context, _, _ string) (bool, error) {
	return m.reportedBy, m.reportedByErr
}

func (m *mockRepo) ListReports(_ context.Context, _ string) ([]model.Report, error) {
	return m.reports, m.reportsErr
}

func (m *mockRepo) RecordView(_ context.Context, _, _ string) (bool, error) {
	return m.viewFirst, m.viewErr
}

func (m *mockRepo) ListBySeller(_ context.Context, _ string) ([]model.Listing, error) {
	return m.listings, m.listErr
}

// ListForReindex hands out the stored listings as one page and then an empty
// one: enough to exercise Republish's publish loop and its termination without
// a real keyset cursor.
func (m *mockRepo) ListForReindex(_ context.Context, _ time.Time, _ string, _ int) ([]model.Listing, error) {
	m.reindexCalls++
	if m.reindexErr != nil {
		return nil, m.reindexErr
	}
	if m.reindexDone || len(m.listings) == 0 {
		return nil, nil
	}
	m.reindexDone = true
	return m.listings, nil
}

type mockPub struct {
	err           error
	createdEvents []model.ListingEvent
	updatedEvents []model.ListingEvent
	statusEvents  []model.ListingEvent
	reportEvents  []model.ListingReportEvent
	viewedEvents  []model.UserViewedEvent
	saleEvents    []model.SaleConfirmedEvent
	// The letters this service asks for, and the saver batch.
	notificationEvents []model.NotificationRequest
	availableEvents    []model.ListingAvailableEvent
	// reservationEvents is what messaging freezes from: one event per state
	// change of a hold.
	reservationEvents []model.ListingReservationEvent
}

func (m *mockPub) PublishCreated(_ context.Context, evt model.ListingEvent) error {
	m.createdEvents = append(m.createdEvents, evt)
	return m.err
}

func (m *mockPub) PublishUpdated(_ context.Context, evt model.ListingEvent) error {
	m.updatedEvents = append(m.updatedEvents, evt)
	return m.err
}

func (m *mockPub) PublishStatusChanged(_ context.Context, evt model.ListingEvent) error {
	m.statusEvents = append(m.statusEvents, evt)
	return m.err
}

func (m *mockPub) PublishSaleConfirmed(_ context.Context, evt model.SaleConfirmedEvent) error {
	m.saleEvents = append(m.saleEvents, evt)
	return m.err
}

func (m *mockPub) PublishReported(_ context.Context, evt model.ListingReportEvent) error {
	m.reportEvents = append(m.reportEvents, evt)
	return m.err
}

func (m *mockPub) PublishViewed(_ context.Context, evt model.UserViewedEvent) error {
	m.viewedEvents = append(m.viewedEvents, evt)
	return m.err
}

func (m *mockPub) PublishReservationChanged(_ context.Context, evt model.ListingReservationEvent) error {
	m.reservationEvents = append(m.reservationEvents, evt)
	return m.err
}

func (m *mockPub) PublishNotificationRequested(_ context.Context, req model.NotificationRequest) error {
	m.notificationEvents = append(m.notificationEvents, req)
	return m.err
}

func (m *mockPub) PublishListingAvailable(_ context.Context, evt model.ListingAvailableEvent) error {
	m.availableEvents = append(m.availableEvents, evt)
	return m.err
}

func newSvc(repo *mockRepo, pub *mockPub) *service.Service {
	return service.New(repo, pub, slog.New(slog.NewTextHandler(io.Discard, nil)),
		// A distinct site origin on purpose: the letters this service asks for
		// link to pages the WEB app serves, and a harness that left the two
		// origins equal could not tell a link built from the wrong one.
		service.Config{SiteURL: "https://emptio.test"})
}

func withLocation(listing *model.Listing) *model.Listing {
	lat, lon := 45.5, 18.6
	listing.Lat = &lat
	listing.Lon = &lon
	return listing
}

func TestCreateSuccess(t *testing.T) {
	repo := &mockRepo{locExists: true}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	l, err := svc.Create(context.Background(), "user-1", "Road bike", "Lightweight", "used", 150000, "vehicles", "gornji-grad", "", nil, map[string]string{"brand": "cannondale"}, nil, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if l.ID == "" {
		t.Fatal("expected generated ID")
	}
	if l.SellerID != "user-1" || l.Title != "Road bike" || l.PriceCents != 150000 {
		t.Fatalf("unexpected listing: %+v", l)
	}
	if l.CategoryID != "vehicles" || l.LocationID != "gornji-grad" {
		t.Fatalf("unexpected listing: %+v", l)
	}
	if l.Status != model.StatusActive {
		t.Fatalf("status = %q, want active", l.Status)
	}
	if l.CreatedAt.IsZero() || l.UpdatedAt.IsZero() {
		t.Fatal("timestamps not set")
	}
	if repo.createCount != 1 {
		t.Fatalf("createCount = %d, want 1", repo.createCount)
	}
	if len(pub.createdEvents) != 1 {
		t.Fatalf("expected 1 created event, got %d", len(pub.createdEvents))
	}
	evt := pub.createdEvents[0]
	if evt.Type != "created" || evt.ID != l.ID || evt.PriceCents != 150000 || evt.Status != model.StatusActive {
		t.Fatalf("unexpected event: %+v", evt)
	}
	if evt.SellerID != "user-1" || evt.CategoryID != "vehicles" || evt.LocationID != "gornji-grad" {
		t.Fatalf("unexpected event: %+v", evt)
	}
}

func TestCreateUnknownLocation(t *testing.T) {
	repo := &mockRepo{locExists: false}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	_, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100, "vehicles", "no-such-location", "", nil, nil, nil, nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
	if appErr.Message != "unknown location_id" {
		t.Fatalf("message = %q", appErr.Message)
	}
	if repo.createCount != 0 {
		t.Fatalf("repo.CreateListing called with unknown location: %d", repo.createCount)
	}
	if len(pub.createdEvents) != 0 {
		t.Fatal("published with unknown location")
	}
}

// street is optional free text: trimmed on store, empty when unset.
func TestCreateStreetTrimmedAndStored(t *testing.T) {
	repo := &mockRepo{locExists: true}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	l, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100, "vehicles", "osijek", "  Ulica grada 12  ", nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if l.Street != "Ulica grada 12" {
		t.Fatalf("street = %q, want trimmed value", l.Street)
	}
	if repo.listing == nil || repo.listing.Street != "Ulica grada 12" {
		t.Fatalf("repo did not receive the trimmed street: %+v", repo.listing)
	}
}

func TestCreateStreetWhitespaceBecomesEmpty(t *testing.T) {
	repo := &mockRepo{locExists: true}
	svc := newSvc(repo, &mockPub{})

	l, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100, "vehicles", "osijek", "   ", nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if l.Street != "" {
		t.Fatalf("street = %q, want empty", l.Street)
	}
}

func TestCreateStreetTooLongRejected(t *testing.T) {
	repo := &mockRepo{locExists: true}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	long := strings.Repeat("a", 121)
	_, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100, "vehicles", "osijek", long, nil, nil, nil, nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
	if repo.createCount != 0 {
		t.Fatal("repo.CreateListing called with overlong street")
	}
	if len(pub.createdEvents) != 0 {
		t.Fatal("published with overlong street")
	}
}

func TestCreateValidationFailures(t *testing.T) {
	cases := []struct {
		name       string
		title      string
		priceCents int64
		categoryID string
		locationID string
	}{
		{"empty title", "", 100, "vehicles", "osijek"},
		{"zero price", "Bike", 0, "vehicles", "osijek"},
		{"negative price", "Bike", -5, "vehicles", "osijek"},
		{"empty category", "Bike", 100, "", "osijek"},
		{"empty location", "Bike", 100, "vehicles", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &mockRepo{locExists: true}
			pub := &mockPub{}
			svc := newSvc(repo, pub)
			_, err := svc.Create(context.Background(), "user-1", tc.title, "desc", "used", tc.priceCents, tc.categoryID, tc.locationID, "", nil, nil, nil, nil)
			var appErr *sharederrors.AppError
			if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
				t.Fatalf("expected invalid input, got %v", err)
			}
			if repo.createCount != 0 {
				t.Fatalf("repo.CreateListing called on invalid input: %d", repo.createCount)
			}
			if len(pub.createdEvents) != 0 {
				t.Fatal("published on invalid input")
			}
		})
	}
}

func TestCreateNilAttributesPersistedAsEmptyMap(t *testing.T) {
	repo := &mockRepo{locExists: true}
	pub := &mockPub{}
	svc := newSvc(repo, pub)
	if _, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100, "vehicles", "osijek", "", nil, nil, nil, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	if repo.listing == nil {
		t.Fatal("repo.CreateListing not called")
	}
	if repo.listing.Attributes == nil {
		t.Fatal("attributes must be a non-nil empty map, got nil")
	}
	if len(repo.listing.Attributes) != 0 {
		t.Fatalf("attributes = %v, want empty", repo.listing.Attributes)
	}
}

func TestCreatePublishFailureLoggedNotFatal(t *testing.T) {
	repo := &mockRepo{locExists: true}
	pub := &mockPub{err: errors.New("kafka down")}
	svc := newSvc(repo, pub)
	if _, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100, "vehicles", "osijek", "", nil, nil, nil, nil); err != nil {
		t.Fatalf("create must succeed despite publish failure, got %v", err)
	}
	if repo.createCount != 1 {
		t.Fatalf("createCount = %d, want 1", repo.createCount)
	}
}

func TestListCategories(t *testing.T) {
	repo := &mockRepo{categories: []model.Category{{ID: "vehicles", Name: "Vehicles"}, {ID: "bikes", Name: "Bikes", ParentID: ptr("vehicles")}}}
	svc := newSvc(repo, &mockPub{})
	got, err := svc.ListCategories(context.Background())
	if err != nil {
		t.Fatalf("list categories: %v", err)
	}
	if len(got) != 2 || got[0].ID != "vehicles" {
		t.Fatalf("got %+v", got)
	}
}

func TestListCities(t *testing.T) {
	lat, lon := 45.5549, 18.6955
	repo := &mockRepo{cities: []model.Location{{ID: "osijek", Type: model.LocationTypeCity, Name: "Osijek", Lat: &lat, Lon: &lon}}}
	svc := newSvc(repo, &mockPub{})
	got, err := svc.ListCities(context.Background())
	if err != nil {
		t.Fatalf("list cities: %v", err)
	}
	if len(got) != 1 || got[0].ID != "osijek" {
		t.Fatalf("got %+v", got)
	}
}

func TestListCounties(t *testing.T) {
	lat, lon := 45.70176, 16.23471
	parent := "hr"
	repo := &mockRepo{counties: []model.Location{{ID: "hr-01", Type: model.LocationTypeCounty, Name: "Zagrebačka županija", ParentID: &parent, Lat: &lat, Lon: &lon}}}
	svc := newSvc(repo, &mockPub{})
	got, err := svc.ListCounties(context.Background())
	if err != nil {
		t.Fatalf("list counties: %v", err)
	}
	if len(got) != 1 || got[0].ID != "hr-01" || got[0].Type != model.LocationTypeCounty {
		t.Fatalf("got %+v", got)
	}
}

func TestListNeighbourhoods(t *testing.T) {
	parent := "osijek"
	repo := &mockRepo{locExists: true, neighbourhoods: []model.Location{{ID: "gornji-grad", Type: model.LocationTypeNeighbourhood, ParentID: &parent, Name: "Gornji grad"}}}
	svc := newSvc(repo, &mockPub{})
	got, err := svc.ListNeighbourhoods(context.Background(), "osijek")
	if err != nil {
		t.Fatalf("list neighbourhoods: %v", err)
	}
	if len(got) != 1 || got[0].ID != "gornji-grad" {
		t.Fatalf("got %+v", got)
	}
}

func TestListNeighbourhoodsUnknownLocation(t *testing.T) {
	svc := newSvc(&mockRepo{locExists: false}, &mockPub{})
	_, err := svc.ListNeighbourhoods(context.Background(), "no-such-location")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("expected not found, got %v", err)
	}
}

func TestCreateNilImageURLsPersistedAsEmptySlice(t *testing.T) {
	repo := &mockRepo{locExists: true}
	pub := &mockPub{}
	svc := newSvc(repo, pub)
	if _, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100, "vehicles", "osijek", "", nil, nil, nil, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	if repo.listing == nil {
		t.Fatal("repo.CreateListing not called")
	}
	if repo.listing.ImageURLs == nil {
		t.Fatal("image_urls must be a non-nil empty slice, got nil")
	}
	if len(repo.listing.ImageURLs) != 0 {
		t.Fatalf("image_urls = %v, want empty", repo.listing.ImageURLs)
	}
}

func TestCreateInvalidImageURLs(t *testing.T) {
	bad := [][]string{
		{"not-a-url"},
		{"ftp://example.com/img.jpg"},
		{"https://"},
		{"http://"},
		{"javascript:alert(1)"},
	}
	for _, urls := range bad {
		repo := &mockRepo{locExists: true}
		pub := &mockPub{}
		svc := newSvc(repo, pub)
		_, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100, "vehicles", "osijek", "", nil, nil, urls, nil)
		var appErr *sharederrors.AppError
		if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
			t.Fatalf("urls %v: expected invalid input, got %v", urls, err)
		}
		if appErr.Message != "image_urls must be valid http(s) URLs" {
			t.Fatalf("urls %v: message = %q", urls, appErr.Message)
		}
		if repo.createCount != 0 {
			t.Fatalf("urls %v: repo.CreateListing called on invalid input", urls)
		}
		if len(pub.createdEvents) != 0 {
			t.Fatalf("urls %v: published on invalid input", urls)
		}
	}
}

func TestCreateValidImageURLsPassThrough(t *testing.T) {
	repo := &mockRepo{locExists: true}
	pub := &mockPub{}
	svc := newSvc(repo, pub)
	urls := []string{"https://example.com/a.jpg", "http://localhost:8080/b.png"}
	l, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100, "vehicles", "osijek", "", nil, nil, urls, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(l.ImageURLs) != 2 || l.ImageURLs[0] != urls[0] || l.ImageURLs[1] != urls[1] {
		t.Fatalf("image_urls = %v, want %v", l.ImageURLs, urls)
	}
	if repo.listing == nil || len(repo.listing.ImageURLs) != 2 || repo.listing.ImageURLs[0] != urls[0] {
		t.Fatalf("repo did not receive image_urls: %+v", repo.listing)
	}
}

// --- attribute schema validation ---

func carsSchema() []model.AttributeDef {
	return []model.AttributeDef{
		{Key: "mileage_km", Label: "Mileage (km)", Type: model.AttrTypeNumber, Required: true, Searchable: true},
		{Key: "fuel", Label: "Fuel", Type: model.AttrTypeString, Required: true, Searchable: true,
			Values: []string{"diesel", "petrol", "electric", "hybrid"}},
		{Key: "furnished", Label: "Furnished", Type: model.AttrTypeBoolean, Required: false, Searchable: true},
	}
}

func TestCreateValidAttributesPassSchema(t *testing.T) {
	repo := &mockRepo{locExists: true, catExists: ptr(true), attrDefs: carsSchema()}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	l, err := svc.Create(context.Background(), "user-1", "Car", "", "used", 100000, "cars", "osijek", "", nil,
		map[string]string{"mileage_km": "45000", "fuel": "diesel", "furnished": "true"}, nil, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if l == nil {
		t.Fatal("expected listing")
	}
	if repo.createCount != 1 {
		t.Fatalf("createCount = %d, want 1", repo.createCount)
	}
	if len(pub.createdEvents) != 1 {
		t.Fatalf("expected 1 created event, got %d", len(pub.createdEvents))
	}
}

func TestCreateMissingRequiredAttribute(t *testing.T) {
	repo := &mockRepo{locExists: true, catExists: ptr(true), attrDefs: carsSchema()}
	svc := newSvc(repo, &mockPub{})

	_, err := svc.Create(context.Background(), "user-1", "Car", "", "used", 100000, "cars", "osijek", "", nil,
		map[string]string{"fuel": "diesel"}, nil, nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
	if !strings.Contains(appErr.Message, "mileage_km") {
		t.Fatalf("error must name the missing attribute: %q", appErr.Message)
	}
	if repo.createCount != 0 {
		t.Fatal("repo.Create called with missing required attribute")
	}
}

func TestCreateUnknownAttributeRejected(t *testing.T) {
	repo := &mockRepo{locExists: true, catExists: ptr(true), attrDefs: carsSchema()}
	svc := newSvc(repo, &mockPub{})

	_, err := svc.Create(context.Background(), "user-1", "Car", "", "used", 100000, "cars", "osijek", "", nil,
		map[string]string{"mileage_km": "45000", "fuel": "diesel", "horsepower": "300"}, nil, nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
	if !strings.Contains(appErr.Message, "horsepower") {
		t.Fatalf("error must name the unknown attribute: %q", appErr.Message)
	}
	if repo.createCount != 0 {
		t.Fatal("repo.Create called with unknown attribute")
	}
}

func TestCreateInvalidAttributeType(t *testing.T) {
	repo := &mockRepo{locExists: true, catExists: ptr(true), attrDefs: carsSchema()}
	svc := newSvc(repo, &mockPub{})

	// mileage_km is a number; a non-numeric value must be rejected.
	_, err := svc.Create(context.Background(), "user-1", "Car", "", "used", 100000, "cars", "osijek", "", nil,
		map[string]string{"mileage_km": "lots", "fuel": "diesel"}, nil, nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
	if !strings.Contains(appErr.Message, "mileage_km") {
		t.Fatalf("error must name the offending attribute: %q", appErr.Message)
	}

	// Boolean attribute with a non-boolean value must be rejected.
	_, err = svc.Create(context.Background(), "user-1", "Car", "", "used", 100000, "cars", "osijek", "", nil,
		map[string]string{"mileage_km": "45000", "fuel": "diesel", "furnished": "yes"}, nil, nil)
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input for boolean attr, got %v", err)
	}
	if repo.createCount != 0 {
		t.Fatal("repo.Create called with type-invalid attribute")
	}
}

func TestCreateUnknownCategoryRejected(t *testing.T) {
	repo := &mockRepo{locExists: true, catExists: ptr(false)}
	svc := newSvc(repo, &mockPub{})

	_, err := svc.Create(context.Background(), "user-1", "Car", "", "used", 100000, "nope", "osijek", "", nil, nil, nil, nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
	if !strings.Contains(appErr.Message, "category") {
		t.Fatalf("error must mention category: %q", appErr.Message)
	}
	if repo.createCount != 0 {
		t.Fatal("repo.Create called with unknown category")
	}
}

func TestReportSuccess(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive}, reportCount: 3}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	rep, err := svc.Report(context.Background(), "user-9", "lst-1", model.ReportReasonFraud, "  prodaje se ukradeni bicikl  ")
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	if rep.ListingID != "lst-1" || rep.ReporterID != "user-9" || rep.Reason != "fraud" {
		t.Fatalf("report = %+v", rep)
	}
	// The note is trimmed on the way in: it is free text from a stranger and it
	// ends up on a moderator's screen.
	if rep.Note != "prodaje se ukradeni bicikl" {
		t.Fatalf("note = %q, want the trimmed text", rep.Note)
	}
	if rep.ReportCount != 3 {
		t.Fatalf("report_count = %d, want 3", rep.ReportCount)
	}
	if rep.ID == "" {
		t.Fatal("report id must be generated")
	}
	if len(pub.reportEvents) != 1 {
		t.Fatalf("published %d events, want 1", len(pub.reportEvents))
	}
	evt := pub.reportEvents[0]
	if evt.ListingID != "lst-1" || evt.ReportCount != 3 || evt.Reason != "fraud" {
		t.Fatalf("event = %+v", evt)
	}
	// The note has to reach the event too, and the publisher names it there
	// explicitly — a field it forgets does not error, Avro fills the default and
	// trust-service sees nothing. See TestPublishReportNoteRoundTrip.
	if evt.Note != "prodaje se ukradeni bicikl" {
		t.Fatalf("event note = %q, want the reporter's words", evt.Note)
	}
}

func TestReportUnknownListing(t *testing.T) {
	repo := &mockRepo{} // no listing → GetByID nil
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	_, err := svc.Report(context.Background(), "user-9", "nope", "fraud", "")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("expected not found, got %v", err)
	}
	if len(pub.reportEvents) != 0 {
		t.Fatal("published for unknown listing")
	}
}

func TestReportInvalidReason(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive}}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	_, err := svc.Report(context.Background(), "user-9", "lst-1", "spammy", "")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
	if len(pub.reportEvents) != 0 {
		t.Fatal("published with invalid reason")
	}
}

func TestReportDuplicateIsConflict(t *testing.T) {
	repo := &mockRepo{
		listing:     &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive},
		reportErr:   sharederrors.ErrConflict,
		reportCount: 1,
	}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	_, err := svc.Report(context.Background(), "user-9", "lst-1", "fraud", "")
	if !errors.Is(err, sharederrors.ErrConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
	if len(pub.reportEvents) != 0 {
		t.Fatal("published on duplicate report")
	}
}

func TestReportPublishFailureLoggedNotFatal(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive}, reportCount: 2}
	pub := &mockPub{err: errors.New("kafka down")}
	svc := newSvc(repo, pub)

	rep, err := svc.Report(context.Background(), "user-9", "lst-1", "other", "")
	if err != nil {
		t.Fatalf("report must succeed despite publish failure, got %v", err)
	}
	if rep == nil || rep.ReportCount != 2 {
		t.Fatalf("report = %+v", rep)
	}
}

// TestReportOwnListingRefused: the seller of a listing cannot report it. The
// count is the number a moderator sorts by, and a seller inflating their own
// would be noise in exactly the signal that matters.
func TestReportOwnListingRefused(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive}}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	_, err := svc.Report(context.Background(), "user-1", "lst-1", "fraud", "")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
	if len(pub.reportEvents) != 0 {
		t.Fatal("published a self-report")
	}
}

// TestReportNoteCapped: the note is capped in RUNES. Croatian diacritics are two
// bytes each, so a byte limit would cut a word in half halfway through.
func TestReportNoteCapped(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive}}
	svc := newSvc(repo, &mockPub{})

	long := strings.Repeat("č", model.ReportNoteMaxLen+1)
	_, err := svc.Report(context.Background(), "user-9", "lst-1", "fraud", long)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input for a %d-rune note, got %v", len([]rune(long)), err)
	}
	// Exactly at the cap is fine: the limit is a limit, not an off-by-one.
	if _, err := svc.Report(context.Background(), "user-9", "lst-1", "fraud",
		strings.Repeat("č", model.ReportNoteMaxLen)); err != nil {
		t.Fatalf("a note of exactly %d runes must be accepted: %v", model.ReportNoteMaxLen, err)
	}
}

// TestReportedByIsItsOwnRead: the page asks "have I reported this?" through a
// dedicated route, because the listing read runs on the server without a viewer
// token — a flag on that payload could never reach the browser.
func TestReportedByIsItsOwnRead(t *testing.T) {
	repo := &mockRepo{
		listing:    &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive},
		reportedBy: true,
	}
	svc := newSvc(repo, &mockPub{})

	reported, err := svc.ReportedBy(context.Background(), "user-9", "lst-1")
	if err != nil {
		t.Fatalf("reported by: %v", err)
	}
	if !reported {
		t.Fatal("the repository said this person reported it")
	}

	// Nobody signed in: no report to have made, and no read either.
	repo.reportedBy = false
	if reported, err := svc.ReportedBy(context.Background(), "", "lst-1"); err != nil || reported {
		t.Fatalf("anonymous = %v (%v), want false", reported, err)
	}

	// An unknown listing is a 404, not a quiet false: the caller asked about
	// something that does not exist.
	if _, err := newSvc(&mockRepo{}, &mockPub{}).ReportedBy(context.Background(), "user-9", "nope"); err == nil {
		t.Fatal("expected not found for an unknown listing")
	}
}

// TestReportsIsTheModeratorRead: the reports come back as the repository ordered
// them, and an empty answer is an empty list, never nil — a JSON null would make
// the admin screen distinguish "none" from "not loaded".
func TestReportsIsTheModeratorRead(t *testing.T) {
	repo := &mockRepo{reports: []model.Report{
		{ID: "rep-2", ListingID: "lst-1", Reason: "fraud", Note: "druga prijava"},
		{ID: "rep-1", ListingID: "lst-1", Reason: "other"},
	}}
	svc := newSvc(repo, &mockPub{})

	reports, err := svc.Reports(context.Background(), "lst-1")
	if err != nil {
		t.Fatalf("reports: %v", err)
	}
	if len(reports) != 2 || reports[0].ID != "rep-2" {
		t.Fatalf("reports = %+v, want the repository's order", reports)
	}

	// A listing nobody reported: the repository returns nil and the service
	// turns it into an empty list, because a JSON null would make the admin
	// screen unable to tell "no reports" from "not loaded".
	empty, err := newSvc(&mockRepo{}, &mockPub{}).Reports(context.Background(), "lst-none")
	if err != nil {
		t.Fatalf("reports: %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("reports = %#v, want an empty list", empty)
	}
}

func TestCreateConditionRoundTrip(t *testing.T) {
	for _, cond := range []string{model.ConditionNew, model.ConditionUsed} {
		t.Run(cond, func(t *testing.T) {
			repo := &mockRepo{locExists: true}
			pub := &mockPub{}
			svc := newSvc(repo, pub)
			l, err := svc.Create(context.Background(), "user-1", "Bike", "", cond, 100, "vehicles", "osijek", "", nil, nil, nil, nil)
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			if l.Condition != cond {
				t.Fatalf("condition = %q, want %q", l.Condition, cond)
			}
		})
	}
}

func TestCreateConditionDefaultsToUsed(t *testing.T) {
	repo := &mockRepo{locExists: true}
	pub := &mockPub{}
	svc := newSvc(repo, pub)
	l, err := svc.Create(context.Background(), "user-1", "Bike", "", "", 100, "vehicles", "osijek", "", nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if l.Condition != model.ConditionUsed {
		t.Fatalf("condition = %q, want used (default)", l.Condition)
	}
}

func TestCreateInvalidCondition(t *testing.T) {
	repo := &mockRepo{locExists: true}
	pub := &mockPub{}
	svc := newSvc(repo, pub)
	_, err := svc.Create(context.Background(), "user-1", "Bike", "", "refurbished", 100, "vehicles", "osijek", "", nil, nil, nil, nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
}

func TestViewPublishesEvent(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{
		ID: "lst-1", SellerID: "user-1", Status: model.StatusActive,
		CategoryID: "vehicles", LocationID: "osijek",
	}}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	if err := svc.View(context.Background(), "viewer-1", "lst-1"); err != nil {
		t.Fatalf("view: %v", err)
	}
	if len(pub.viewedEvents) != 1 {
		t.Fatalf("viewed events = %d, want 1", len(pub.viewedEvents))
	}
	evt := pub.viewedEvents[0]
	if evt.UserID != "viewer-1" || evt.ListingID != "lst-1" || evt.CategoryID != "vehicles" || evt.LocationID != "osijek" {
		t.Fatalf("event = %+v", evt)
	}
	if evt.ViewedAt.IsZero() {
		t.Fatal("viewed_at must be set")
	}
}

func TestViewUnknownListing(t *testing.T) {
	repo := &mockRepo{} // nil listing → ErrNotFound
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	if err := svc.View(context.Background(), "viewer-1", "nope"); !errors.Is(err, sharederrors.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if len(pub.viewedEvents) != 0 {
		t.Fatal("no event must be published for an unknown listing")
	}
}

func TestViewPublishFailureLoggedNotFatal(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive, CategoryID: "vehicles", LocationID: "osijek"}}
	pub := &mockPub{err: errors.New("kafka down")}
	svc := newSvc(repo, pub)

	if err := svc.View(context.Background(), "viewer-1", "lst-1"); err != nil {
		t.Fatalf("view must succeed despite publish failure, got %v", err)
	}
}

// ── vehicle catalog ─────────────────────────────────────────────────────────

func TestManufacturerModelsScopedToCategory(t *testing.T) {
	repo := &mockRepo{
		vehicleModels: []model.VehicleModel{
			{ID: 1, CategoryID: "cars", ManufacturerID: 9, Name: "Corolla"},
			{ID: 2, CategoryID: "cars", ManufacturerID: 9, Name: "Yaris"},
		},
	}
	svc := newSvc(repo, &mockPub{})

	ms, err := svc.ManufacturerModels(context.Background(), "cars", 9)
	if err != nil {
		t.Fatalf("manufacturer models: %v", err)
	}
	if len(ms) != 2 || ms[0].Name != "Corolla" {
		t.Fatalf("models = %+v", ms)
	}
	if repo.gotCategoryID != "cars" || repo.gotManufacturerID != 9 {
		t.Fatalf("repo called with category=%q manufacturer=%d", repo.gotCategoryID, repo.gotManufacturerID)
	}
}

func TestManufacturerModelsUnknownCategoryOrManufacturer(t *testing.T) {
	svc := newSvc(&mockRepo{catExists: ptr(false)}, &mockPub{})
	if _, err := svc.ManufacturerModels(context.Background(), "nope", 1); !errors.Is(err, sharederrors.ErrNotFound) {
		t.Fatalf("unknown category: expected ErrNotFound, got %v", err)
	}

	svc = newSvc(&mockRepo{manufacturerExists: ptr(false)}, &mockPub{})
	if _, err := svc.ManufacturerModels(context.Background(), "cars", 999); !errors.Is(err, sharederrors.ErrNotFound) {
		t.Fatalf("unknown manufacturer: expected ErrNotFound, got %v", err)
	}
}

func TestManufacturerModelsEmptyListNotNil(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{}) // known category/manufacturer, no rows
	ms, err := svc.ManufacturerModels(context.Background(), "cars", 1)
	if err != nil {
		t.Fatalf("manufacturer models: %v", err)
	}
	if ms == nil {
		t.Fatal("models must be an empty slice, not nil")
	}
}

func TestRepublishPublishesEveryListingAsUpdated(t *testing.T) {
	repo := &mockRepo{listings: []model.Listing{
		{ID: "lst-1", Title: "Bike", Status: model.StatusActive},
		{ID: "lst-2", Title: "Lamp", Status: model.StatusSold},
	}}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	// batch 0 → the service falls back to its default page size.
	n, err := svc.Republish(context.Background(), 0)
	if err != nil {
		t.Fatalf("republish: %v", err)
	}
	if n != 2 {
		t.Fatalf("republished %d listings, want 2", n)
	}
	if len(pub.updatedEvents) != 2 {
		t.Fatalf("published %d updated events, want 2", len(pub.updatedEvents))
	}
	if pub.updatedEvents[0].Type != "updated" || pub.updatedEvents[0].ID != "lst-1" {
		t.Fatalf("unexpected first event: %+v", pub.updatedEvents[0])
	}
	if pub.updatedEvents[1].ID != "lst-2" {
		t.Fatalf("unexpected second event: %+v", pub.updatedEvents[1])
	}
	if len(pub.createdEvents) != 0 || len(pub.statusEvents) != 0 {
		t.Fatalf("republish must only emit updated events (created=%d status=%d)",
			len(pub.createdEvents), len(pub.statusEvents))
	}
	if repo.reindexCalls < 2 {
		t.Fatalf("expected the loop to ask for another page, got %d call(s)", repo.reindexCalls)
	}
}

func TestRepublishReturnsPublishError(t *testing.T) {
	repo := &mockRepo{listings: []model.Listing{{ID: "lst-1", Title: "Bike"}}}
	pub := &mockPub{err: errors.New("kafka down")}
	svc := newSvc(repo, pub)

	n, err := svc.Republish(context.Background(), 1)
	if err == nil {
		t.Fatal("a one-shot tool must not report success after a failed publish")
	}
	if n != 0 {
		t.Fatalf("republished %d listings before failing, want 0", n)
	}
}

func TestRepublishEmptyDatabaseIsANoOp(t *testing.T) {
	repo := &mockRepo{}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	n, err := svc.Republish(context.Background(), 10)
	if err != nil || n != 0 {
		t.Fatalf("republish on an empty database: n=%d err=%v", n, err)
	}
	if len(pub.updatedEvents) != 0 {
		t.Fatalf("unexpected events: %+v", pub.updatedEvents)
	}
}

// pinNearOsijek builds a pin near the Osijek fixture the mock's LocationByID
// returns (45.5549, 18.6955). A 0.001° nudge is ~110 m — well inside the cap.
func pinNearOsijek(dLat, dLon float64, source string) *model.Pin {
	return &model.Pin{Lat: 45.5549 + dLat, Lon: 18.6955 + dLon, Source: source}
}

func TestCreateStoresTheSubmittedPin(t *testing.T) {
	repo := &mockRepo{locExists: true}
	svc := newSvc(repo, &mockPub{})
	pin := pinNearOsijek(0.001, -0.002, model.PinSourceSeller)

	if _, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100,
		"vehicles", "osijek", "", pin, nil, nil, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	got := repo.listing
	if got.PinLat == nil || got.PinLon == nil {
		t.Fatalf("pin columns not set: %+v", got)
	}
	if *got.PinLat != pin.Lat || *got.PinLon != pin.Lon {
		t.Fatalf("stored pin = %v, %v want %v, %v", *got.PinLat, *got.PinLon, pin.Lat, pin.Lon)
	}
	if got.PinSourceStored != model.PinSourceSeller {
		t.Fatalf("PinSourceStored = %q, want seller", got.PinSourceStored)
	}
}

func TestCreateWithoutPinLeavesTheColumnsUnset(t *testing.T) {
	repo := &mockRepo{locExists: true}
	svc := newSvc(repo, &mockPub{})

	if _, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100,
		"vehicles", "osijek", "", nil, nil, nil, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	got := repo.listing
	if got.PinLat != nil || got.PinLon != nil || got.PinSourceStored != "" {
		t.Fatalf("an unpinned listing must keep the pin columns NULL: %+v", got)
	}
}

func TestPinValidation(t *testing.T) {
	cases := []struct {
		name    string
		pin     *model.Pin
		wantErr bool
	}{
		{"no pin", nil, false},
		{"seller pin next to the location", pinNearOsijek(0.002, 0.002, model.PinSourceSeller), false},
		{"street pin on the location itself", pinNearOsijek(0, 0, model.PinSourceStreet), false},
		{"NaN latitude", &model.Pin{Lat: math.NaN(), Lon: 18.6955, Source: model.PinSourceSeller}, true},
		{"infinite longitude", &model.Pin{Lat: 45.5549, Lon: math.Inf(1), Source: model.PinSourceSeller}, true},
		{"unset pin sent as 0,0", &model.Pin{Lat: 0, Lon: 0, Source: model.PinSourceSeller}, true},
		{"outside the sanity box", &model.Pin{Lat: 48.2082, Lon: 16.3738, Source: model.PinSourceSeller}, true},
		{"lat/lon swapped", &model.Pin{Lat: 18.6955, Lon: 45.5549, Source: model.PinSourceSeller}, true},
		{"empty source", pinNearOsijek(0.001, 0.001, ""), true},
		{"invented source", pinNearOsijek(0.001, 0.001, "guess"), true},
		{"a Zagreb pin on an Osijek listing (>50 km)", &model.Pin{Lat: 45.8131, Lon: 15.9775, Source: model.PinSourceSeller}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &mockRepo{locExists: true}
			svc := newSvc(repo, &mockPub{})
			_, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100,
				"vehicles", "osijek", "", tc.pin, nil, nil, nil)
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			var appErr *sharederrors.AppError
			if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
				t.Fatalf("want invalid input, got %v", err)
			}
		})
	}
}

func TestStreetsScopesANeighbourhoodToItsCity(t *testing.T) {
	parent := "hr-21-zagreb"
	repo := &mockRepo{
		location: &model.Location{ID: "hr-21-zagreb-centar", Type: model.LocationTypeNeighbourhood, ParentID: &parent},
		streets:  []model.Street{{ID: "st-1", CityID: parent, Name: "Ilica", Lat: 45.81, Lon: 15.92}},
	}
	svc := newSvc(repo, &mockPub{})

	got, err := svc.Streets(context.Background(), "hr-21-zagreb-centar", "  ilic  ", 5)
	if err != nil {
		t.Fatalf("streets: %v", err)
	}
	if len(got) != 1 || got[0].Name != "Ilica" {
		t.Fatalf("unexpected streets: %+v", got)
	}
	// Streets are bucketed by city, so a neighbourhood pick must resolve upward.
	if repo.streetCity != parent {
		t.Fatalf("searched city %q, want %q", repo.streetCity, parent)
	}
	if repo.streetQuery != "ilic" {
		t.Fatalf("query %q, want the trimmed %q", repo.streetQuery, "ilic")
	}
	if repo.streetLimit != 5 {
		t.Fatalf("limit %d, want 5", repo.streetLimit)
	}
}

// A one-letter query matches hundreds of streets and helps nobody, so it never
// reaches the database.
func TestStreetsShortQuerySkipsTheLookup(t *testing.T) {
	repo := &mockRepo{}
	svc := newSvc(repo, &mockPub{})

	got, err := svc.Streets(context.Background(), "hr-21-zagreb", "i", 8)
	if err != nil {
		t.Fatalf("streets: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected no suggestions, got %+v", got)
	}
	if repo.streetQuery != "" {
		t.Fatal("a too-short query must not reach the repository")
	}
}

// Counties and the country have no streets bucketed to them: empty, not an error.
func TestStreetsCountyHasNoScope(t *testing.T) {
	repo := &mockRepo{location: &model.Location{ID: "hr-21", Type: model.LocationTypeCounty}}
	svc := newSvc(repo, &mockPub{})

	got, err := svc.Streets(context.Background(), "hr-21", "ilic", 8)
	if err != nil {
		t.Fatalf("streets: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("county should have no streets, got %+v", got)
	}
}

func TestStreetsUnknownLocationIsInvalidInput(t *testing.T) {
	repo := &mockRepo{noLocation: true}
	svc := newSvc(repo, &mockPub{})

	_, err := svc.Streets(context.Background(), "no-such-place", "ilic", 8)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("want invalid input, got %v", err)
	}
}

func TestStreetsPropagatesRepositoryErrors(t *testing.T) {
	repo := &mockRepo{streetErr: errors.New("db down")}
	svc := newSvc(repo, &mockPub{})

	if _, err := svc.Streets(context.Background(), "hr-21-zagreb", "ilic", 8); err == nil {
		t.Fatal("expected the repository error to surface")
	}
}

// ── the lifecycle contract ────────────────────────────────────────────────
//
// These tests pin the SERVICE side of the state machine: which transition a
// request dispatches to, which states it refuses and with what status, and
// what the payload it returns says. The deadline arithmetic itself lives in
// SQL (repository/crud.go) and is asserted against a real Postgres in
// tests/repository.

func TestGetNotFound(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{})
	_, err := svc.Get(context.Background(), "", "nope")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("expected not found, got %v", err)
	}
}

func TestGetDerivesStateAndDaysLeft(t *testing.T) {
	deadline := time.Now().Add(12 * time.Hour)
	repo := &mockRepo{listing: &model.Listing{
		ID: "lst-1", SellerID: "user-1", Status: model.StatusActive,
		DurationDays: 30, ExpiresAt: &deadline, VisibleUntil: &deadline,
	}}
	svc := newSvc(repo, &mockPub{})
	got, err := svc.Get(context.Background(), "", "lst-1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.State != model.StatusActive {
		t.Fatalf("state = %q, want active", got.State)
	}
	if got.DaysLeft == nil || *got.DaysLeft != 1 {
		t.Fatalf("days_left = %v, want 1 (12 h rounds up to a day)", got.DaysLeft)
	}
}

// TestGetRemovedHidesContentFromStrangers: a removed listing stays reachable so
// a dead link explains itself, but its content is the owner's. Nobody else gets
// the description, the photos, the attributes or the exact street.
func TestGetRemovedHidesContentFromStrangers(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{
		ID: "lst-1", SellerID: "user-1", Status: model.StatusRemoved,
		Title: "Road bike", Description: "secret text", Street: "Ulica 12",
		ImageURLs: []string{"http://img/1"}, Attributes: map[string]string{"brand": "x"},
		Lat: ptr(45.5), Lon: ptr(18.6),
	}}
	svc := newSvc(repo, &mockPub{})

	stranger, err := svc.Get(context.Background(), "user-2", "lst-1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if stranger.State != model.StatusRemoved {
		t.Fatalf("state = %q, want removed (a dead link must explain itself)", stranger.State)
	}
	if stranger.Description != "" || stranger.Street != "" || len(stranger.ImageURLs) != 0 || len(stranger.Attributes) != 0 {
		t.Fatalf("content leaked to a stranger: %+v", stranger)
	}
	if stranger.Lat != nil || stranger.Lon != nil {
		t.Fatalf("exact pin leaked to a stranger: %v,%v", stranger.Lat, stranger.Lon)
	}
	if stranger.Title != "Road bike" {
		t.Fatalf("title should survive (it is the ad's identity): %q", stranger.Title)
	}

	owner, err := svc.Get(context.Background(), "user-1", "lst-1")
	if err != nil {
		t.Fatalf("get as owner: %v", err)
	}
	if owner.Description != "secret text" || owner.Street != "Ulica 12" {
		t.Fatalf("owner must still see their own listing: %+v", owner)
	}
}

func TestListPassesTheSellerFilterThrough(t *testing.T) {
	repo := &mockRepo{}
	svc := newSvc(repo, &mockPub{})
	if _, err := svc.List(context.Background(), model.BrowseQuery{SellerID: "seller-7"}); err != nil {
		t.Fatalf("list: %v", err)
	}
	if repo.gotBrowse.SellerID != "seller-7" {
		t.Fatalf("seller filter lost on the way to the repository: %q", repo.gotBrowse.SellerID)
	}
}

func TestListFillsPagingAndDerives(t *testing.T) {
	deadline := time.Now().Add(-time.Hour)
	repo := &mockRepo{listings: []model.Listing{{ID: "a", Status: model.StatusActive, ExpiresAt: &deadline}}}
	svc := newSvc(repo, &mockPub{})
	got, err := svc.List(context.Background(), model.BrowseQuery{LocationID: "osijek"})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if repo.gotBrowse.Limit <= 0 || repo.gotBrowse.Limit > 100 {
		t.Fatalf("limit = %d, want a bounded default", repo.gotBrowse.Limit)
	}
	if repo.gotBrowse.Now.IsZero() {
		t.Fatal("the visibility instant must be filled in")
	}
	if got[0].State != model.StatusExpired {
		t.Fatalf("state = %q, want expired (the deadline has passed)", got[0].State)
	}
}

func TestListMineDerivesEveryRow(t *testing.T) {
	deadline := time.Now().Add(48 * time.Hour)
	pauseEnd := time.Now().Add(time.Hour)
	repo := &mockRepo{listings: []model.Listing{
		{ID: "a", Status: model.StatusActive, ExpiresAt: &deadline, VisibleUntil: &deadline},
		{ID: "b", Status: model.StatusPaused, PausedUntil: &pauseEnd},
		{ID: "c", Status: model.StatusRemoved},
	}}
	svc := newSvc(repo, &mockPub{})
	got, err := svc.ListMine(context.Background(), "user-1")
	if err != nil {
		t.Fatalf("list mine: %v", err)
	}
	if got[0].State != model.StatusActive || got[1].State != model.StatusPaused || got[2].State != model.StatusRemoved {
		t.Fatalf("states = %q/%q/%q", got[0].State, got[1].State, got[2].State)
	}
	if got[0].DaysLeft == nil || *got[0].DaysLeft != 2 {
		t.Fatalf("days_left = %v, want 2", got[0].DaysLeft)
	}
}

func TestDurationsAreTheServersTiers(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{})
	got := svc.Durations()
	want := []int{30, 60, 90, 0}
	if len(got) != len(want) {
		t.Fatalf("durations = %+v", got)
	}
	for i := range want {
		if got[i].Days != want[i] || got[i].PriceCents != 0 {
			t.Fatalf("durations[%d] = %+v, want days %d free", i, got[i], want[i])
		}
	}
}

func TestCreateRejectsUnknownDuration(t *testing.T) {
	repo := &mockRepo{locExists: true}
	svc := newSvc(repo, &mockPub{})
	_, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100, "vehicles", "osijek", "", nil, nil, nil, ptr(45))
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
	if repo.createCount != 0 {
		t.Fatal("created a listing with an unknown duration tier")
	}
}

func TestCreateDefaultsToThirtyDays(t *testing.T) {
	repo := &mockRepo{locExists: true}
	svc := newSvc(repo, &mockPub{})
	if _, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100, "vehicles", "osijek", "", nil, nil, nil, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	if repo.listing.DurationDays != 30 {
		t.Fatalf("duration_days = %d, want the 30-day default", repo.listing.DurationDays)
	}
}

func TestCreateUnlimitedDurationIsZero(t *testing.T) {
	repo := &mockRepo{locExists: true}
	svc := newSvc(repo, &mockPub{})
	if _, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100, "vehicles", "osijek", "", nil, nil, nil, ptr(0)); err != nil {
		t.Fatalf("create: %v", err)
	}
	if repo.listing.DurationDays != 0 {
		t.Fatalf("duration_days = %d, want 0 (unlimited)", repo.listing.DurationDays)
	}
}

// ── the partial edit (D5) ─────────────────────────────────────────────────

func editFixture() *mockRepo {
	return &mockRepo{listing: &model.Listing{
		ID: "lst-1", SellerID: "user-1", Status: model.StatusActive,
		Title: "Road bike", Description: "old text", PriceCents: 10000,
		Condition: "used", CategoryID: "vehicles", LocationID: "osijek",
		Attributes: map[string]string{"brand": "cannondale"},
		ImageURLs:  []string{"http://img/1"},
	}}
}

func TestEditPriceAndDescription(t *testing.T) {
	repo := editFixture()
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	l, err := svc.Edit(context.Background(), "user-1", "lst-1", model.EditRequest{
		PriceCents: ptr(int64(99900)), Description: ptr("new text"),
	})
	if err != nil {
		t.Fatalf("edit: %v", err)
	}
	if l.PriceCents != 99900 || l.Description != "new text" {
		t.Fatalf("edit not applied: %+v", l)
	}
	if l.Title != "Road bike" || l.CategoryID != "vehicles" {
		t.Fatalf("untouched fields changed: %+v", l)
	}
	if len(repo.transitions) != 1 || repo.transitions[0] != "edit" {
		t.Fatalf("transitions = %v, want one edit", repo.transitions)
	}
	if len(pub.updatedEvents) != 1 || pub.updatedEvents[0].PriceCents != 99900 {
		t.Fatalf("expected one updated event carrying the new price, got %+v", pub.updatedEvents)
	}
}

// TestEditLockedFieldsConflict is the ask's second half: after publishing, only
// price and description may change. A title that differs is bait-and-switch on
// someone who already viewed the ad, so it is a 409 with a sentence the dialog
// shows verbatim.
func TestEditLockedFieldsConflict(t *testing.T) {
	cases := []struct {
		name string
		req  model.EditRequest
	}{
		{"title", model.EditRequest{PriceCents: ptr(int64(500)), Title: ptr("Something else")}},
		{"condition", model.EditRequest{PriceCents: ptr(int64(500)), Condition: ptr("new")}},
		{"category", model.EditRequest{PriceCents: ptr(int64(500)), CategoryID: ptr("bikes")}},
		{"location", model.EditRequest{PriceCents: ptr(int64(500)), LocationID: ptr("split")}},
		{"street", model.EditRequest{PriceCents: ptr(int64(500)), Street: ptr("Ulica 9")}},
		{"photos", model.EditRequest{PriceCents: ptr(int64(500)), ImageURLs: ptr([]string{"http://img/2"})}},
		{"attributes", model.EditRequest{PriceCents: ptr(int64(500)), Attributes: ptr(map[string]string{"brand": "trek"})}},
		{"pin", model.EditRequest{PriceCents: ptr(int64(500)), PinLat: ptr(45.1), PinLon: ptr(18.1)}},
		{"duration", model.EditRequest{PriceCents: ptr(int64(500)), DurationDays: ptr(90)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := editFixture()
			pub := &mockPub{}
			svc := newSvc(repo, pub)
			_, err := svc.Edit(context.Background(), "user-1", "lst-1", tc.req)
			var appErr *sharederrors.AppError
			if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeConflict {
				t.Fatalf("expected a conflict, got %v", err)
			}
			if !strings.Contains(appErr.Message, "cijena i opis") {
				t.Fatalf("the conflict must explain itself to the seller, got %q", appErr.Message)
			}
			if len(repo.transitions) != 0 {
				t.Fatalf("a locked change must not reach the database: %v", repo.transitions)
			}
			if len(pub.updatedEvents) != 0 {
				t.Fatal("published a rejected edit")
			}
		})
	}
}

// TestEditIdenticalValueIsANoOp: re-sending what is already stored is accepted,
// so a client retry after a timeout cannot turn into a spurious conflict.
func TestEditIdenticalValueIsANoOp(t *testing.T) {
	repo := editFixture()
	svc := newSvc(repo, &mockPub{})
	l, err := svc.Edit(context.Background(), "user-1", "lst-1", model.EditRequest{
		Title: ptr("Road bike"), Condition: ptr("used"), CategoryID: ptr("vehicles"),
		LocationID: ptr("osijek"), Attributes: ptr(map[string]string{"brand": "cannondale"}),
		ImageURLs: ptr([]string{"http://img/1"}),
	})
	if err != nil {
		t.Fatalf("re-sending the stored values must be accepted, got %v", err)
	}
	if l.ID != "lst-1" {
		t.Fatalf("unexpected listing: %+v", l)
	}
	if len(repo.transitions) != 0 {
		t.Fatalf("a no-op must not write: %v", repo.transitions)
	}
}

func TestEditEmptyBodyIsInvalid(t *testing.T) {
	repo := editFixture()
	svc := newSvc(repo, &mockPub{})
	_, err := svc.Edit(context.Background(), "user-1", "lst-1", model.EditRequest{})
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
}

func TestEditNonPositivePriceRejected(t *testing.T) {
	repo := editFixture()
	svc := newSvc(repo, &mockPub{})
	_, err := svc.Edit(context.Background(), "user-1", "lst-1", model.EditRequest{PriceCents: ptr(int64(0))})
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
	if len(repo.transitions) != 0 {
		t.Fatal("wrote a non-positive price")
	}
}

func TestEditNotFoundAndNotOwner(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{})
	if _, err := svc.Edit(context.Background(), "user-1", "nope", model.EditRequest{PriceCents: ptr(int64(1))}); err == nil {
		t.Fatal("missing listing: want not found")
	}
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "other-user", Status: model.StatusActive}}
	svc = newSvc(repo, &mockPub{})
	_, err := svc.Edit(context.Background(), "user-1", "lst-1", model.EditRequest{PriceCents: ptr(int64(1))})
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("another seller's listing must be 404 (never 403), got %v", err)
	}
}

// TestEditWhileSuspendedIsRefused: while a moderator is deciding, the seller
// has no move — not even a price edit.
func TestEditWhileSuspendedIsRefused(t *testing.T) {
	repo := editFixture()
	repo.listing.Status = model.StatusSuspended
	svc := newSvc(repo, &mockPub{})
	_, err := svc.Edit(context.Background(), "user-1", "lst-1", model.EditRequest{PriceCents: ptr(int64(500))})
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeConflict {
		t.Fatalf("expected a conflict, got %v", err)
	}
	if len(repo.transitions) != 0 {
		t.Fatal("a suspended listing accepted a write")
	}
}

// ── the seller's state changes ────────────────────────────────────────────

func TestSetStatusTransitions(t *testing.T) {
	deadline := time.Now().Add(24 * time.Hour)
	past := time.Now().Add(-time.Hour)
	cases := []struct {
		name    string
		current string
		expires *time.Time
		target  string
		days    *int
		want    string // "sold", "paused", "resume", "removed" or an error code
	}{
		{name: "active to sold", current: model.StatusActive, expires: &deadline, target: model.StatusSold, want: "sold"},
		{name: "paused to sold", current: model.StatusPaused, expires: &deadline, target: model.StatusSold, want: "sold"},
		{name: "expired to sold conflict", current: model.StatusExpired, expires: &past, target: model.StatusSold, want: string(sharederrors.ErrCodeConflict)},
		{name: "sold to sold conflict", current: model.StatusSold, expires: &deadline, target: model.StatusSold, want: string(sharederrors.ErrCodeConflict)},
		{name: "active to paused", current: model.StatusActive, expires: &deadline, target: model.StatusPaused, days: ptr(3), want: "paused"},
		{name: "paused to paused conflict", current: model.StatusPaused, expires: &deadline, target: model.StatusPaused, days: ptr(3), want: string(sharederrors.ErrCodeConflict)},
		{name: "pause without days", current: model.StatusActive, expires: &deadline, target: model.StatusPaused, want: string(sharederrors.ErrCodeInvalidInput)},
		{name: "pause with an odd length", current: model.StatusActive, expires: &deadline, target: model.StatusPaused, days: ptr(2), want: string(sharederrors.ErrCodeInvalidInput)},
		{name: "paused to active resumes", current: model.StatusPaused, expires: &deadline, target: model.StatusActive, want: "resume"},
		{name: "active to active conflict", current: model.StatusActive, expires: &deadline, target: model.StatusActive, want: string(sharederrors.ErrCodeConflict)},
		{name: "active to removed", current: model.StatusActive, expires: &deadline, target: model.StatusRemoved, want: "removed"},
		// A sold listing is NOT the seller's to erase: it leaves the board by
		// itself (the retention pass), and the record of the sale stays.
		{name: "sold cannot be removed", current: model.StatusSold, expires: &deadline, target: model.StatusRemoved, want: string(sharederrors.ErrCodeConflict)},
		{name: "expired to removed", current: model.StatusExpired, expires: &past, target: model.StatusRemoved, want: "removed"},
		{name: "paused to removed", current: model.StatusPaused, expires: &deadline, target: model.StatusRemoved, want: "removed"},
		{name: "removed is terminal", current: model.StatusRemoved, target: model.StatusRemoved, want: string(sharederrors.ErrCodeConflict)},
		{name: "clients cannot expire", current: model.StatusActive, expires: &deadline, target: model.StatusExpired, want: string(sharederrors.ErrCodeInvalidInput)},
		{name: "clients cannot suspend", current: model.StatusActive, expires: &deadline, target: model.StatusSuspended, want: string(sharederrors.ErrCodeInvalidInput)},
		{name: "unknown status", current: model.StatusActive, expires: &deadline, target: "pending", want: string(sharederrors.ErrCodeInvalidInput)},
		{name: "suspended refuses everything", current: model.StatusSuspended, expires: &deadline, target: model.StatusSold, want: string(sharederrors.ErrCodeConflict)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &mockRepo{listing: &model.Listing{
				ID: "lst-1", SellerID: "user-1", Status: tc.current, ExpiresAt: tc.expires,
			}}
			pub := &mockPub{}
			svc := newSvc(repo, pub)

			got, err := svc.SetStatus(context.Background(), "user-1", "lst-1", tc.target, tc.days)
			if tc.want == "sold" || tc.want == "paused" || tc.want == "resume" || tc.want == "removed" {
				if err != nil {
					t.Fatalf("set status: %v", err)
				}
				if len(repo.transitions) != 1 || repo.transitions[0] != tc.want {
					t.Fatalf("transitions = %v, want [%s]", repo.transitions, tc.want)
				}
				if len(pub.statusEvents) != 1 {
					t.Fatalf("expected one status event, got %d", len(pub.statusEvents))
				}
				if pub.statusEvents[0].Type != "status_changed" || pub.statusEvents[0].ID != "lst-1" {
					t.Fatalf("unexpected event: %+v", pub.statusEvents[0])
				}
				if got == nil {
					t.Fatal("expected the updated listing")
				}
				return
			}
			var appErr *sharederrors.AppError
			if !errors.As(err, &appErr) || string(appErr.Code) != tc.want {
				t.Fatalf("expected %s, got %v", tc.want, err)
			}
			if len(repo.transitions) != 0 {
				t.Fatalf("a refused transition reached the database: %v", repo.transitions)
			}
			if len(pub.statusEvents) != 0 {
				t.Fatal("published a refused transition")
			}
		})
	}
}

func TestSetStatusPausePassesTheChosenLength(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive}}
	svc := newSvc(repo, &mockPub{})
	if _, err := svc.SetStatus(context.Background(), "user-1", "lst-1", model.StatusPaused, ptr(7)); err != nil {
		t.Fatalf("pause: %v", err)
	}
	if repo.gotDays != 7 {
		t.Fatalf("days passed to the repository = %d, want 7", repo.gotDays)
	}
}

// TestSetStatusLosingTheRaceIsAConflict: the guarded statement reports
// "applied=false" when the row moved between the read and the write; that must
// surface as a conflict rather than as a silent success.
func TestSetStatusLosingTheRaceIsAConflict(t *testing.T) {
	repo := &mockRepo{
		listing:           &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive},
		transitionRefused: true,
	}
	svc := newSvc(repo, &mockPub{})
	_, err := svc.SetStatus(context.Background(), "user-1", "lst-1", model.StatusSold, nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeConflict {
		t.Fatalf("expected a conflict, got %v", err)
	}
}

func TestSetStatusNotOwner(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "other-user", Status: model.StatusActive}}
	pub := &mockPub{}
	svc := newSvc(repo, pub)
	_, err := svc.SetStatus(context.Background(), "user-1", "lst-1", model.StatusSold, nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("expected not found, got %v", err)
	}
	if len(repo.transitions) != 0 || len(pub.statusEvents) != 0 {
		t.Fatal("another seller's listing was modified")
	}
}

func TestSetStatusNotFound(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{})
	_, err := svc.SetStatus(context.Background(), "user-1", "nope", model.StatusSold, nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("expected not found, got %v", err)
	}
}

// ── publish again ─────────────────────────────────────────────────────────

func TestRenewUsesTheStoredDurationByDefault(t *testing.T) {
	past := time.Now().Add(-time.Hour)
	repo := &mockRepo{listing: &model.Listing{
		ID: "lst-1", SellerID: "user-1", Status: model.StatusExpired,
		DurationDays: 60, ExpiresAt: &past, VisibleUntil: &past,
	}}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	l, err := svc.Renew(context.Background(), "user-1", "lst-1", nil)
	if err != nil {
		t.Fatalf("renew: %v", err)
	}
	if repo.gotDays != 60 {
		t.Fatalf("duration = %d, want the listing's own 60 days", repo.gotDays)
	}
	if l.State != model.StatusActive || l.Status != model.StatusActive {
		t.Fatalf("renewed listing = %+v, want active", l)
	}
	if l.SoldAt != nil || l.PausedUntil != nil {
		t.Fatalf("renewal must clear the sale and the pause: %+v", l)
	}
	if len(pub.updatedEvents) != 1 {
		t.Fatalf("expected one updated event (the document is rewritten), got %d", len(pub.updatedEvents))
	}
}

func TestRenewAcceptsANewDuration(t *testing.T) {
	past := time.Now().Add(-time.Hour)
	repo := &mockRepo{listing: &model.Listing{
		ID: "lst-1", SellerID: "user-1", Status: model.StatusExpired, DurationDays: 30,
		ExpiresAt: &past, VisibleUntil: &past,
	}}
	svc := newSvc(repo, &mockPub{})
	l, err := svc.Renew(context.Background(), "user-1", "lst-1", ptr(0))
	if err != nil {
		t.Fatalf("renew: %v", err)
	}
	if repo.gotDays != model.DurationUnlimited {
		t.Fatalf("duration = %d, want unlimited", repo.gotDays)
	}
	if l.ExpiresAt != nil || l.VisibleUntil != nil {
		t.Fatalf("an unlimited listing has no deadline: %+v", l)
	}
	if l.DaysLeft != nil {
		t.Fatalf("days_left = %v, want null for an unlimited listing", *l.DaysLeft)
	}
}

func TestRenewRejectsUnknownDuration(t *testing.T) {
	past := time.Now().Add(-time.Hour)
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusExpired, ExpiresAt: &past}}
	svc := newSvc(repo, &mockPub{})
	_, err := svc.Renew(context.Background(), "user-1", "lst-1", ptr(45))
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
	if len(repo.transitions) != 0 {
		t.Fatal("renewed with an unknown tier")
	}
}

// TestRenewOnlyFromExpired: `removed` is final, and everything else is already
// live — republishing is not a status flip (D7).
func TestRenewOnlyFromExpired(t *testing.T) {
	for _, current := range []string{model.StatusActive, model.StatusSold, model.StatusPaused, model.StatusSuspended, model.StatusRemoved} {
		t.Run(current, func(t *testing.T) {
			deadline := time.Now().Add(24 * time.Hour)
			repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: current, ExpiresAt: &deadline}}
			svc := newSvc(repo, &mockPub{})
			_, err := svc.Renew(context.Background(), "user-1", "lst-1", nil)
			var appErr *sharederrors.AppError
			if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeConflict {
				t.Fatalf("renew from %s: got %v, want a conflict", current, err)
			}
			if len(repo.transitions) != 0 {
				t.Fatalf("renew from %s reached the database", current)
			}
		})
	}
}

// TestRenewActiveButPastItsDeadline: between the deadline and the next sweeper
// tick the row is still stored as `active` while its seller already sees
// "istekao". The button they are looking at must work.
func TestRenewActiveButPastItsDeadline(t *testing.T) {
	past := time.Now().Add(-time.Minute)
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive, ExpiresAt: &past}}
	svc := newSvc(repo, &mockPub{})
	if _, err := svc.Renew(context.Background(), "user-1", "lst-1", nil); err != nil {
		t.Fatalf("renew: %v", err)
	}
	if len(repo.transitions) != 1 || repo.transitions[0] != "renew" {
		t.Fatalf("transitions = %v", repo.transitions)
	}
}

// ── moderation (admin) ────────────────────────────────────────────────────

func TestModerateSuspendApproveReject(t *testing.T) {
	deadline := time.Now().Add(5 * 24 * time.Hour)

	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive, ExpiresAt: &deadline}}
	pub := &mockPub{}
	svc := newSvc(repo, pub)
	got, err := svc.Moderate(context.Background(), "lst-1", "suspend", "sumnja na prevaru")
	if err != nil {
		t.Fatalf("suspend: %v", err)
	}
	if got.Status != model.StatusSuspended || got.State != model.StatusSuspended {
		t.Fatalf("suspended listing = %+v", got)
	}
	if got.SuspensionReason != "sumnja na prevaru" {
		t.Fatalf("reason = %q, want it stored and shown to the seller", got.SuspensionReason)
	}
	if got.SuspendedAt == nil {
		t.Fatal("suspended_at must record when the review started")
	}
	if !got.ExpiresAt.Equal(deadline) {
		t.Fatalf("suspension must not move the deadline: %v, want %v", got.ExpiresAt, deadline)
	}
	if repo.gotReason != "sumnja na prevaru" {
		t.Fatalf("reason not passed through: %q", repo.gotReason)
	}

	// Approve restores exactly the days the listing had.
	got, err = svc.Moderate(context.Background(), "lst-1", "approve", "")
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if got.Status != model.StatusActive || got.SuspendedAt != nil || got.SuspensionReason != "" {
		t.Fatalf("approved listing = %+v", got)
	}
	remaining := time.Until(*got.ExpiresAt)
	if remaining < 4*24*time.Hour || remaining > 6*24*time.Hour {
		t.Fatalf("remaining duration = %v, want about 5 days back", remaining)
	}

	// Reject removes it for good, keeping the reason for the seller.
	repo2 := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusSuspended, ExpiresAt: &deadline}}
	svc2 := newSvc(repo2, &mockPub{})
	got, err = svc2.Moderate(context.Background(), "lst-1", "reject", "zabranjeni predmet")
	if err != nil {
		t.Fatalf("reject: %v", err)
	}
	if got.Status != model.StatusRemoved || got.SuspendedAt != nil {
		t.Fatalf("rejected listing = %+v", got)
	}
	if got.SuspensionReason != "zabranjeni predmet" {
		t.Fatalf("rejection reason = %q, want it kept", got.SuspensionReason)
	}
}

func TestModerateRejectsWrongStatesAndActions(t *testing.T) {
	deadline := time.Now().Add(time.Hour)
	cases := []struct {
		name    string
		current string
		action  string
		want    sharederrors.Code
	}{
		{"suspend a sold listing", model.StatusSold, "suspend", sharederrors.ErrCodeConflict},
		{"suspend an expired listing", model.StatusExpired, "suspend", sharederrors.ErrCodeConflict},
		{"approve an active listing", model.StatusActive, "approve", sharederrors.ErrCodeConflict},
		{"approve a removed listing", model.StatusRemoved, "approve", sharederrors.ErrCodeConflict},
		{"reject an active listing", model.StatusActive, "reject", sharederrors.ErrCodeConflict},
		{"unknown action", model.StatusActive, "delete", sharederrors.ErrCodeInvalidInput},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: tc.current, ExpiresAt: &deadline}}
			svc := newSvc(repo, &mockPub{})
			_, err := svc.Moderate(context.Background(), "lst-1", tc.action, "")
			var appErr *sharederrors.AppError
			if !errors.As(err, &appErr) || appErr.Code != tc.want {
				t.Fatalf("got %v, want %s", err, tc.want)
			}
			if len(repo.transitions) != 0 {
				t.Fatalf("a refused moderation reached the database: %v", repo.transitions)
			}
		})
	}
}

func TestModerateNotFound(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{})
	_, err := svc.Moderate(context.Background(), "nope", "suspend", "")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("expected not found, got %v", err)
	}
}

// TestModerateSuspensionIsRecordedInTheEvent: the index learns about a review
// from the event's STATUS (that is what makes it hidden with no auto-return);
// the suspension's start time stays a column on the listing, which is where the
// API reads it for "na pregledu od …".
func TestModerateSuspensionIsRecordedInTheEvent(t *testing.T) {
	deadline := time.Now().Add(time.Hour)
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive, ExpiresAt: &deadline}}
	pub := &mockPub{}
	svc := newSvc(repo, pub)
	if _, err := svc.Moderate(context.Background(), "lst-1", "suspend", "review"); err != nil {
		t.Fatalf("suspend: %v", err)
	}
	if len(pub.statusEvents) != 1 {
		t.Fatalf("expected one status_changed event, got %d", len(pub.statusEvents))
	}
	evt := pub.statusEvents[0]
	if evt.Status != model.StatusSuspended {
		t.Fatalf("event status = %q", evt.Status)
	}
	if evt.ExpiresAt != deadline.Unix() {
		t.Fatalf("event expires_at = %d, want the frozen %d", evt.ExpiresAt, deadline.Unix())
	}
	// The suspension's own start time is a listing column, not an event field:
	// the index derives "hidden, no auto-return" from the status alone.
	if repo.listing.SuspendedAt == nil {
		t.Fatal("suspended_at must be recorded on the listing")
	}
}

// ── the sweeper ───────────────────────────────────────────────────────────

func TestSweepDueFlipsBothWaysAndPublishes(t *testing.T) {
	repo := &mockRepo{
		expireIDs: []string{"a"},
		resumeIDs: []string{"b"},
		listings: []model.Listing{
			{ID: "a", Status: model.StatusExpired},
			{ID: "b", Status: model.StatusActive},
		},
	}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	expired, resumed, err := svc.SweepDue(context.Background(), time.Now())
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if expired != 1 || resumed != 1 {
		t.Fatalf("sweep counts = %d/%d, want 1/1", expired, resumed)
	}
	// Three flips, in this order: expire, resume, and the retention pass that
	// retires sold listings whose window has passed.
	if len(repo.sweeps) != 3 || repo.sweeps[0] != "expire" || repo.sweeps[1] != "resume" || repo.sweeps[2] != "retire" {
		t.Fatalf("sweeps = %v, want expire, resume, retire", repo.sweeps)
	}
	if repo.sweepNow == nil {
		t.Fatal("a pinned clock must be passed through to the statements")
	}
	if !repo.lockReleased {
		t.Fatal("the advisory lock must be released after the pass")
	}
	if len(pub.statusEvents) != 2 {
		t.Fatalf("expected one event per flipped row, got %d", len(pub.statusEvents))
	}
}

// TestSweepDueUsesTheDatabaseClockInProduction: the zero instant means "let
// Postgres decide", so production never introduces a second clock (D3).
func TestSweepDueUsesTheDatabaseClockInProduction(t *testing.T) {
	repo := &mockRepo{}
	svc := newSvc(repo, &mockPub{})
	if _, _, err := svc.SweepDue(context.Background(), time.Time{}); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if repo.sweepNow != nil {
		t.Fatalf("expected no pinned clock, got %v", *repo.sweepNow)
	}
}

func TestSweepDueSkipsWhenAnotherReplicaHoldsTheLock(t *testing.T) {
	repo := &mockRepo{lockBusy: true}
	svc := newSvc(repo, &mockPub{})
	expired, resumed, err := svc.SweepDue(context.Background(), time.Now())
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if expired != 0 || resumed != 0 {
		t.Fatalf("a skipped tick must do nothing, got %d/%d", expired, resumed)
	}
	if len(repo.sweeps) != 0 {
		t.Fatalf("another replica's pass was raced: %v", repo.sweeps)
	}
}

func TestSweepDuePropagatesRepositoryErrors(t *testing.T) {
	repo := &mockRepo{sweepErr: errors.New("db down")}
	svc := newSvc(repo, &mockPub{})
	if _, _, err := svc.SweepDue(context.Background(), time.Now()); err == nil {
		t.Fatal("expected the failure to surface")
	}
}
