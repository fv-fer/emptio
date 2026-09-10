package service_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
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
	viewFirst          bool
	viewErr            error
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

func (m *mockRepo) List(_ context.Context, locationID, categoryID string) ([]model.Listing, error) {
	return m.listings, m.listErr
}

func (m *mockRepo) Update(_ context.Context, l *model.Listing) error {
	m.updateCount++
	cp := *l
	m.updated = &cp
	m.listing = &cp
	return m.updateErr
}

func (m *mockRepo) SetStatus(_ context.Context, id, status string) error {
	m.setCount++
	m.statusSet = append(m.statusSet, status)
	if m.listing != nil && m.listing.ID == id {
		cp := *m.listing
		cp.Status = status
		m.listing = &cp
	}
	return m.setStatusErr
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

func (m *mockRepo) CreateReport(_ context.Context, _ *model.Report) error {
	return m.reportErr
}

func (m *mockRepo) CountReports(_ context.Context, _ string) (int, error) {
	return m.reportCount, m.reportCountErr
}

func (m *mockRepo) RecordView(_ context.Context, _, _ string) (bool, error) {
	return m.viewFirst, m.viewErr
}

func (m *mockRepo) ListBySeller(_ context.Context, _ string) ([]model.Listing, error) {
	return m.listings, m.listErr
}

type mockPub struct {
	err           error
	createdEvents []model.ListingEvent
	updatedEvents []model.ListingEvent
	statusEvents  []model.ListingEvent
	reportEvents  []model.ListingReportEvent
	viewedEvents  []model.UserViewedEvent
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

func (m *mockPub) PublishReported(_ context.Context, evt model.ListingReportEvent) error {
	m.reportEvents = append(m.reportEvents, evt)
	return m.err
}

func (m *mockPub) PublishViewed(_ context.Context, evt model.UserViewedEvent) error {
	m.viewedEvents = append(m.viewedEvents, evt)
	return m.err
}

func newSvc(repo *mockRepo, pub *mockPub) *service.Service {
	return service.New(repo, pub, slog.New(slog.NewTextHandler(io.Discard, nil)))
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

	l, err := svc.Create(context.Background(), "user-1", "Road bike", "Lightweight", "used", 150000, "vehicles", "gornji-grad", "", map[string]string{"brand": "cannondale"}, nil)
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

	_, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100, "vehicles", "no-such-location", "", nil, nil)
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

	l, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100, "vehicles", "osijek", "  Ulica grada 12  ", nil, nil)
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

	l, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100, "vehicles", "osijek", "   ", nil, nil)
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
	_, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100, "vehicles", "osijek", long, nil, nil)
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

func TestCreateUnknownLocationOnUpdate(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive}, locExists: false}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	_, err := svc.Update(context.Background(), "user-1", "lst-1", "Bike", "", "used", 100, "vehicles", "no-such-location", "", nil, nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
	if repo.updateCount != 0 {
		t.Fatalf("repo.Update called with unknown location: %d", repo.updateCount)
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
			_, err := svc.Create(context.Background(), "user-1", tc.title, "desc", "used", tc.priceCents, tc.categoryID, tc.locationID, "", nil, nil)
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
	if _, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100, "vehicles", "osijek", "", nil, nil); err != nil {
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
	if _, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100, "vehicles", "osijek", "", nil, nil); err != nil {
		t.Fatalf("create must succeed despite publish failure, got %v", err)
	}
	if repo.createCount != 1 {
		t.Fatalf("createCount = %d, want 1", repo.createCount)
	}
}

func TestGetNotFound(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{})
	_, err := svc.Get(context.Background(), "nope")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("expected not found, got %v", err)
	}
}

func TestGetSuccess(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive}}
	svc := newSvc(repo, &mockPub{})
	got, err := svc.Get(context.Background(), "lst-1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.ID != "lst-1" {
		t.Fatalf("got %+v", got)
	}
}

func TestList(t *testing.T) {
	repo := &mockRepo{listings: []model.Listing{{ID: "a"}, {ID: "b"}}}
	svc := newSvc(repo, &mockPub{})
	got, err := svc.List(context.Background(), "osijek", "vehicles")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d listings, want 2", len(got))
	}
}

func TestUpdateNotFound(t *testing.T) {
	repo := &mockRepo{}
	pub := &mockPub{}
	svc := newSvc(repo, pub)
	_, err := svc.Update(context.Background(), "user-1", "nope", "New title", "", "used", 100, "vehicles", "osijek", "", nil, nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("expected not found, got %v", err)
	}
	if repo.updateCount != 0 {
		t.Fatal("repo.Update called for missing listing")
	}
}

func TestUpdateNotOwner(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "other-user", Status: model.StatusActive}}
	pub := &mockPub{}
	svc := newSvc(repo, pub)
	_, err := svc.Update(context.Background(), "user-1", "lst-1", "New title", "", "used", 100, "vehicles", "osijek", "", nil, nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("expected not found, got %v", err)
	}
	if repo.updateCount != 0 {
		t.Fatal("repo.Update called for non-owner")
	}
	if len(pub.updatedEvents) != 0 {
		t.Fatal("published for non-owner")
	}
}

func TestUpdateValidationFailures(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive}}
	svc := newSvc(repo, &mockPub{})
	_, err := svc.Update(context.Background(), "user-1", "lst-1", "", "", "used", 100, "vehicles", "osijek", "", nil, nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
	if repo.updateCount != 0 {
		t.Fatal("repo.Update called with invalid input")
	}
}

func TestUpdateSuccess(t *testing.T) {
	now := time.Now().UTC()
	repo := &mockRepo{
		listing:   withLocation(&model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive, CreatedAt: now, UpdatedAt: now}),
		locExists: true,
	}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	l, err := svc.Update(context.Background(), "user-1", "lst-1", "Mountain bike", "hardtail", "used", 99900, "bikes", "centar", "", map[string]string{"size": "L"}, nil)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if l.Title != "Mountain bike" || l.Description != "hardtail" || l.PriceCents != 99900 {
		t.Fatalf("update not applied: %+v", l)
	}
	if l.CategoryID != "bikes" || l.LocationID != "centar" {
		t.Fatalf("update not applied: %+v", l)
	}
	if l.Attributes["size"] != "L" {
		t.Fatalf("attributes not applied: %+v", l.Attributes)
	}
	if !l.UpdatedAt.After(now) {
		t.Fatal("updated_at should be refreshed")
	}
	if l.Status != model.StatusActive {
		t.Fatalf("status changed on update: %+v", l)
	}
	if repo.updateCount != 1 {
		t.Fatalf("updateCount = %d, want 1", repo.updateCount)
	}
	if repo.updated == nil || repo.updated.Title != "Mountain bike" {
		t.Fatalf("repo did not receive updated listing: %+v", repo.updated)
	}
	if len(pub.updatedEvents) != 1 {
		t.Fatalf("expected 1 updated event, got %d", len(pub.updatedEvents))
	}
	evt := pub.updatedEvents[0]
	if evt.Type != "updated" || evt.ID != "lst-1" || evt.Title != "Mountain bike" || evt.PriceCents != 99900 {
		t.Fatalf("unexpected event: %+v", evt)
	}
	if evt.CategoryID != "bikes" || evt.LocationID != "centar" {
		t.Fatalf("unexpected event: %+v", evt)
	}
	if evt.Lat == nil || *evt.Lat != 45.5 || evt.Lon == nil || *evt.Lon != 18.6 {
		t.Fatalf("event lat/lon not resolved from read-back: %+v", evt)
	}
}

func TestSetStatusTransitions(t *testing.T) {
	cases := []struct {
		name    string
		current string
		target  string
		wantErr sharederrors.Code
	}{
		{"active to sold", model.StatusActive, model.StatusSold, ""},
		{"active to archived", model.StatusActive, model.StatusArchived, ""},
		{"sold to archived", model.StatusSold, model.StatusArchived, ""},
		{"sold to sold conflict", model.StatusSold, model.StatusSold, sharederrors.ErrCodeConflict},
		{"archived to sold conflict", model.StatusArchived, model.StatusSold, sharederrors.ErrCodeConflict},
		{"archived to archived conflict", model.StatusArchived, model.StatusArchived, sharederrors.ErrCodeConflict},
		{"unknown status invalid", model.StatusActive, "pending", sharederrors.ErrCodeInvalidInput},
		{"active to active invalid", model.StatusActive, model.StatusActive, sharederrors.ErrCodeInvalidInput},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &mockRepo{
				listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: tc.current},
			}
			pub := &mockPub{}
			svc := newSvc(repo, pub)

			got, err := svc.SetStatus(context.Background(), "user-1", "lst-1", tc.target)
			if tc.wantErr != "" {
				var appErr *sharederrors.AppError
				if !errors.As(err, &appErr) || appErr.Code != tc.wantErr {
					t.Fatalf("expected %s, got %v", tc.wantErr, err)
				}
				if repo.setCount != 0 {
					t.Fatalf("repo.SetStatus called on invalid transition: %d", repo.setCount)
				}
				if len(pub.statusEvents) != 0 {
					t.Fatal("published on invalid transition")
				}
				return
			}
			if err != nil {
				t.Fatalf("set status: %v", err)
			}
			if got.Status != tc.target {
				t.Fatalf("status = %q, want %q", got.Status, tc.target)
			}
			if repo.setCount != 1 {
				t.Fatalf("setCount = %d, want 1", repo.setCount)
			}
			if len(pub.statusEvents) != 1 {
				t.Fatalf("expected 1 status event, got %d", len(pub.statusEvents))
			}
			evt := pub.statusEvents[0]
			if evt.Type != "status_changed" || evt.ID != "lst-1" || evt.Status != tc.target {
				t.Fatalf("unexpected event: %+v", evt)
			}
		})
	}
}

func TestSetStatusNotOwner(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "other-user", Status: model.StatusActive}}
	pub := &mockPub{}
	svc := newSvc(repo, pub)
	_, err := svc.SetStatus(context.Background(), "user-1", "lst-1", model.StatusSold)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("expected not found, got %v", err)
	}
	if repo.setCount != 0 {
		t.Fatal("repo.SetStatus called for non-owner")
	}
	if len(pub.statusEvents) != 0 {
		t.Fatal("published for non-owner")
	}
}

func TestSetStatusNotFound(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{})
	_, err := svc.SetStatus(context.Background(), "user-1", "nope", model.StatusSold)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("expected not found, got %v", err)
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
	if _, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100, "vehicles", "osijek", "", nil, nil); err != nil {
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
		_, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100, "vehicles", "osijek", "", nil, urls)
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
	l, err := svc.Create(context.Background(), "user-1", "Bike", "", "used", 100, "vehicles", "osijek", "", nil, urls)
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

func TestUpdateInvalidImageURLs(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive}}
	pub := &mockPub{}
	svc := newSvc(repo, pub)
	_, err := svc.Update(context.Background(), "user-1", "lst-1", "Bike", "", "used", 100, "vehicles", "osijek", "", nil, []string{"not-a-url"})
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
	if repo.updateCount != 0 {
		t.Fatal("repo.Update called with invalid image_urls")
	}
	if len(pub.updatedEvents) != 0 {
		t.Fatal("published with invalid image_urls")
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

	l, err := svc.Create(context.Background(), "user-1", "Car", "", "used", 100000, "cars", "osijek", "",
		map[string]string{"mileage_km": "45000", "fuel": "diesel", "furnished": "true"}, nil)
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

	_, err := svc.Create(context.Background(), "user-1", "Car", "", "used", 100000, "cars", "osijek", "",
		map[string]string{"fuel": "diesel"}, nil)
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
	if len(repo.statusSet) != 0 {
		t.Fatal("no status transitions on validation failure")
	}
}

func TestCreateUnknownAttributeRejected(t *testing.T) {
	repo := &mockRepo{locExists: true, catExists: ptr(true), attrDefs: carsSchema()}
	svc := newSvc(repo, &mockPub{})

	_, err := svc.Create(context.Background(), "user-1", "Car", "", "used", 100000, "cars", "osijek", "",
		map[string]string{"mileage_km": "45000", "fuel": "diesel", "horsepower": "300"}, nil)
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
	_, err := svc.Create(context.Background(), "user-1", "Car", "", "used", 100000, "cars", "osijek", "",
		map[string]string{"mileage_km": "lots", "fuel": "diesel"}, nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
	if !strings.Contains(appErr.Message, "mileage_km") {
		t.Fatalf("error must name the offending attribute: %q", appErr.Message)
	}

	// Boolean attribute with a non-boolean value must be rejected.
	_, err = svc.Create(context.Background(), "user-1", "Car", "", "used", 100000, "cars", "osijek", "",
		map[string]string{"mileage_km": "45000", "fuel": "diesel", "furnished": "yes"}, nil)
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

	_, err := svc.Create(context.Background(), "user-1", "Car", "", "used", 100000, "nope", "osijek", "", nil, nil)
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

func TestUpdateValidAttributesPassSchema(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive},
		locExists: true, catExists: ptr(true), attrDefs: carsSchema()}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	l, err := svc.Update(context.Background(), "user-1", "lst-1", "Car", "", "used", 100000, "cars", "osijek", "",
		map[string]string{"mileage_km": "45000", "fuel": "diesel"}, nil)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if l == nil {
		t.Fatal("expected listing")
	}
	if repo.updateCount != 1 {
		t.Fatalf("updateCount = %d, want 1", repo.updateCount)
	}
	if len(pub.updatedEvents) != 1 {
		t.Fatalf("expected 1 updated event, got %d", len(pub.updatedEvents))
	}
}

func TestUpdateInvalidAttributesRejected(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive},
		locExists: true, catExists: ptr(true), attrDefs: carsSchema()}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	_, err := svc.Update(context.Background(), "user-1", "lst-1", "Car", "", "used", 100000, "cars", "osijek", "",
		map[string]string{"fuel": "diesel"}, nil) // missing required mileage_km
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
	if repo.updateCount != 0 {
		t.Fatal("repo.Update called with invalid attributes")
	}
	if len(pub.updatedEvents) != 0 {
		t.Fatal("published with invalid attributes")
	}
}

func TestUpdateInvalidEnumValueRejected(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive},
		locExists: true, catExists: ptr(true), attrDefs: carsSchema()}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	_, err := svc.Update(context.Background(), "user-1", "lst-1", "Car", "", "used", 100000, "cars", "osijek", "",
		map[string]string{"mileage_km": "45000", "fuel": "kerosene"}, nil) // not in allowed set
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
	if !strings.Contains(appErr.Message, "must be one of: diesel, petrol, electric, hybrid") {
		t.Fatalf("message = %q, want allowed-set hint", appErr.Message)
	}
	if repo.updateCount != 0 {
		t.Fatal("repo.Update called with invalid enum value")
	}
}

func TestReportSuccess(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive}, reportCount: 3}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	rep, err := svc.Report(context.Background(), "user-9", "lst-1", model.ReportReasonFraud)
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	if rep.ListingID != "lst-1" || rep.ReporterID != "user-9" || rep.Reason != "fraud" {
		t.Fatalf("report = %+v", rep)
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
}

func TestReportUnknownListing(t *testing.T) {
	repo := &mockRepo{} // no listing → GetByID nil
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	_, err := svc.Report(context.Background(), "user-9", "nope", "fraud")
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

	_, err := svc.Report(context.Background(), "user-9", "lst-1", "spammy")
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

	_, err := svc.Report(context.Background(), "user-9", "lst-1", "fraud")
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

	rep, err := svc.Report(context.Background(), "user-9", "lst-1", "other")
	if err != nil {
		t.Fatalf("report must succeed despite publish failure, got %v", err)
	}
	if rep == nil || rep.ReportCount != 2 {
		t.Fatalf("report = %+v", rep)
	}
}

func TestCreateConditionRoundTrip(t *testing.T) {
	for _, cond := range []string{model.ConditionNew, model.ConditionUsed} {
		t.Run(cond, func(t *testing.T) {
			repo := &mockRepo{locExists: true}
			pub := &mockPub{}
			svc := newSvc(repo, pub)
			l, err := svc.Create(context.Background(), "user-1", "Bike", "", cond, 100, "vehicles", "osijek", "", nil, nil)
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
	l, err := svc.Create(context.Background(), "user-1", "Bike", "", "", 100, "vehicles", "osijek", "", nil, nil)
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
	_, err := svc.Create(context.Background(), "user-1", "Bike", "", "refurbished", 100, "vehicles", "osijek", "", nil, nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
}

func TestUpdateCondition(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive, Condition: model.ConditionUsed}, locExists: true}
	pub := &mockPub{}
	svc := newSvc(repo, pub)
	l, err := svc.Update(context.Background(), "user-1", "lst-1", "Bike", "", model.ConditionNew, 100, "vehicles", "osijek", "", nil, nil)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if l.Condition != model.ConditionNew {
		t.Fatalf("condition = %q, want new", l.Condition)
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
