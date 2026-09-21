package handler_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/handler"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

// validImages mirrors the real service's image_urls validation so handler
// tests can exercise the 400 path end-to-end.
func validImages(imageURLs []string) bool {
	for _, u := range imageURLs {
		parsed, err := url.Parse(u)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return false
		}
	}
	return true
}

type mockService struct {
	listing        *model.Listing
	listings       []model.Listing
	categories     []model.Category
	attrDefs       []model.AttributeDef
	manufacturers  []model.Manufacturer
	vehicleModels  []model.VehicleModel
	vehicleEngines []model.VehicleEngine
	cities         []model.Location
	counties       []model.Location
	neighbourhoods []model.Location
	err            error
	gotUserID      string
	gotID          string
	gotInt64       int64
	gotLocationID  string
	gotCategoryID  string
	gotStatus      string
	gotTitle       string
	gotPrice       int64
	gotAttrs       map[string]string
	gotImages      []string
	gotPin         *model.Pin
	gotQuery       string
	gotLimit       int
	streets        []model.Street
	report         *model.Report
	reports        []model.Report
	gotNote        string
	reportedBy     bool
	gotDuration    *int
	gotDays        *int
	gotEdit        model.EditRequest
	gotBrowse      model.BrowseQuery
	gotAction      string
	gotReason      string
	gotBuyer       string
	sales          []model.ConfirmedSale
	quota          *model.RemovalQuota
	// reservations and saved listings
	reservation      *model.Reservation
	reservationState *model.ReservationState
	inbox            *model.ReservationInbox
	savedPage        *model.SavedPage
	savedIDs         []model.SavedID
	saveCounts       []model.SaveCount
	gotReservationID string
	gotListingID     string
}

// Streets serves the sell-page autocomplete; the handler only forwards the path
// id, the query and the limit.
func (m *mockService) Streets(_ context.Context, locationID, q string, limit int) ([]model.Street, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotLocationID = locationID
	m.gotQuery = q
	m.gotLimit = limit
	return m.streets, nil
}

func (m *mockService) Report(_ context.Context, _, _, _, note string) (*model.Report, error) {
	m.gotNote = note
	if m.err != nil {
		return nil, m.err
	}
	return m.report, nil
}

func (m *mockService) ReportedBy(_ context.Context, _, _ string) (bool, error) {
	return m.reportedBy, m.err
}

func (m *mockService) Reports(_ context.Context, _ string) ([]model.Report, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.reports, nil
}

func (m *mockService) View(_ context.Context, _, _ string) error {
	return m.err
}

func (m *mockService) ListMine(_ context.Context, sellerID string) ([]model.Listing, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID = sellerID
	return m.listings, nil
}

func (m *mockService) Create(_ context.Context, sellerID, title, description, condition string, priceCents int64, categoryID, locationID, street string, pin *model.Pin, attributes map[string]string, imageURLs []string, durationDays *int) (*model.Listing, error) {
	if m.err != nil {
		return nil, m.err
	}
	if !validImages(imageURLs) {
		return nil, sharederrors.ErrInvalidInput("image_urls must be valid http(s) URLs")
	}
	m.gotUserID = sellerID
	m.gotTitle = title
	m.gotPrice = priceCents
	m.gotLocationID = locationID
	m.gotCategoryID = categoryID
	m.gotAttrs = attributes
	m.gotImages = imageURLs
	m.gotPin = pin
	m.gotDuration = durationDays
	if m.listing == nil {
		m.listing = &model.Listing{ID: "lst-1", SellerID: sellerID, Status: model.StatusActive}
	}
	return m.listing, nil
}

func (m *mockService) Get(_ context.Context, viewerID, id string) (*model.Listing, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID = viewerID
	m.gotID = id
	return m.listing, nil
}

func (m *mockService) List(_ context.Context, q model.BrowseQuery) ([]model.Listing, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotLocationID = q.LocationID
	m.gotCategoryID = q.CategoryID
	m.gotBrowse = q
	return m.listings, nil
}

func (m *mockService) Edit(_ context.Context, userID, id string, e model.EditRequest) (*model.Listing, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID = userID
	m.gotID = id
	m.gotEdit = e
	if m.listing == nil {
		m.listing = &model.Listing{ID: "lst-1", SellerID: userID, Status: model.StatusActive}
	}
	return m.listing, nil
}

func (m *mockService) SetStatus(_ context.Context, userID, id, status string, days *int) (*model.Listing, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID = userID
	m.gotID = id
	m.gotStatus = status
	m.gotDays = days
	return m.listing, nil
}

func (m *mockService) Renew(_ context.Context, userID, id string, durationDays *int) (*model.Listing, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID = userID
	m.gotID = id
	m.gotDuration = durationDays
	return m.listing, nil
}

func (m *mockService) Moderate(_ context.Context, id, action, reason string) (*model.Listing, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotID = id
	m.gotAction = action
	m.gotReason = reason
	return m.listing, nil
}

func (m *mockService) Sale(_ context.Context, sellerID, listingID, buyerID string) (*model.Listing, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID, m.gotID, m.gotBuyer = sellerID, listingID, buyerID
	return m.listing, nil
}

func (m *mockService) ConfirmSale(_ context.Context, buyerID, listingID string) (*model.Listing, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID, m.gotID = buyerID, listingID
	return m.listing, nil
}

func (m *mockService) MySales(_ context.Context, sellerID string, _ time.Time) ([]model.ConfirmedSale, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID = sellerID
	return m.sales, nil
}

func (m *mockService) RemovalQuota(_ context.Context, sellerID string) (*model.RemovalQuota, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID = sellerID
	return m.quota, nil
}

func (m *mockService) Durations() []model.DurationOption {
	return model.DurationOptions
}

func (m *mockService) ListCategories(_ context.Context) ([]model.Category, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.categories, nil
}

func (m *mockService) CategoryAttributes(_ context.Context, categoryID string) ([]model.AttributeDef, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotID = categoryID
	if m.attrDefs == nil {
		return []model.AttributeDef{}, nil
	}
	return m.attrDefs, nil
}

func (m *mockService) CategoryManufacturers(_ context.Context, categoryID string) ([]model.Manufacturer, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotID = categoryID
	if m.manufacturers == nil {
		return []model.Manufacturer{}, nil
	}
	return m.manufacturers, nil
}

func (m *mockService) ManufacturerModels(_ context.Context, categoryID string, manufacturerID int64) ([]model.VehicleModel, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotCategoryID = categoryID
	m.gotInt64 = manufacturerID
	if m.vehicleModels == nil {
		return []model.VehicleModel{}, nil
	}
	return m.vehicleModels, nil
}

func (m *mockService) ModelEngines(_ context.Context, modelID int64) ([]model.VehicleEngine, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotInt64 = modelID
	if m.vehicleEngines == nil {
		return []model.VehicleEngine{}, nil
	}
	return m.vehicleEngines, nil
}

func (m *mockService) ListCities(_ context.Context) ([]model.Location, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.cities, nil
}

func (m *mockService) ListCounties(_ context.Context) ([]model.Location, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.counties, nil
}

func (m *mockService) ListNeighbourhoods(_ context.Context, parentID string) ([]model.Location, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotID = parentID
	return m.neighbourhoods, nil
}

func (m *mockService) ReservationOptions() []model.ReservationOption {
	return model.ReservationOptions
}

func (m *mockService) ReservationState(_ context.Context, viewerID, listingID string) (*model.ReservationState, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID, m.gotID = viewerID, listingID
	return m.reservationState, nil
}

func (m *mockService) ReservationInbox(_ context.Context, sellerID, listingID string) (*model.ReservationInbox, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID, m.gotID = sellerID, listingID
	return m.inbox, nil
}

func (m *mockService) RequestReservation(_ context.Context, buyerID, listingID string, days int) (*model.Reservation, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID, m.gotID, m.gotDays = buyerID, listingID, &days
	return m.reservation, nil
}

func (m *mockService) AcceptReservation(_ context.Context, sellerID, listingID, reservationID string) (*model.Reservation, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID, m.gotID, m.gotReservationID = sellerID, listingID, reservationID
	return m.reservation, nil
}

func (m *mockService) DeclineReservation(_ context.Context, sellerID, listingID, reservationID string) (*model.Reservation, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID, m.gotID, m.gotReservationID = sellerID, listingID, reservationID
	return m.reservation, nil
}

func (m *mockService) WithdrawReservation(_ context.Context, userID, listingID, reservationID string) (*model.Reservation, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID, m.gotID, m.gotReservationID = userID, listingID, reservationID
	return m.reservation, nil
}

func (m *mockService) SaveListing(_ context.Context, userID, listingID string) error {
	m.gotUserID, m.gotListingID = userID, listingID
	return m.err
}

func (m *mockService) UnsaveListing(_ context.Context, userID, listingID string) error {
	m.gotUserID, m.gotListingID = userID, listingID
	return m.err
}

func (m *mockService) SavedListings(_ context.Context, userID string, limit int, cursor string) (*model.SavedPage, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID, m.gotLimit, m.gotQuery = userID, limit, cursor
	return m.savedPage, nil
}

func (m *mockService) SavedIDs(_ context.Context, userID string, listingIDs []string) ([]model.SavedID, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID, m.gotImages = userID, listingIDs
	return m.savedIDs, nil
}

// SaveCounts is the public one: it takes no user id, and the mock records only
// the ids — there is nowhere for an account to be smuggled through, which is the
// property the endpoint is supposed to have.
func (m *mockService) SaveCounts(_ context.Context, listingIDs []string) ([]model.SaveCount, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotImages = listingIDs
	return m.saveCounts, nil
}

func newMux(h *handler.Handler) *http.ServeMux {
	mux := http.NewServeMux()
	protected := sharedauth.AuthMiddleware("test-secret")
	mux.Handle("GET /api/v1/listings", http.HandlerFunc(h.List))
	mux.Handle("GET /api/v1/listings/durations", http.HandlerFunc(h.Durations))
	mux.Handle("GET /api/v1/listings/reservation-options", http.HandlerFunc(h.ReservationOptions))
	mux.Handle("GET /api/v1/listings/{id}", sharedauth.OptionalAuthMiddleware("test-secret")(http.HandlerFunc(h.Get)))
	mux.Handle("POST /api/v1/listings", protected(http.HandlerFunc(h.Create)))
	mux.Handle("PATCH /api/v1/listings/{id}", protected(http.HandlerFunc(h.Update)))
	mux.Handle("PATCH /api/v1/listings/{id}/status", protected(http.HandlerFunc(h.SetStatus)))
	mux.Handle("POST /api/v1/listings/{id}/renew", protected(http.HandlerFunc(h.Renew)))
	mux.Handle("POST /api/v1/listings/{id}/sale", protected(http.HandlerFunc(h.Sale)))
	mux.Handle("POST /api/v1/listings/{id}/confirm-sale", protected(http.HandlerFunc(h.ConfirmSale)))
	mux.Handle("GET /api/v1/listings/{id}/reservation", sharedauth.OptionalAuthMiddleware("test-secret")(http.HandlerFunc(h.Reservation)))
	mux.Handle("POST /api/v1/listings/{id}/reservations", protected(http.HandlerFunc(h.RequestReservation)))
	mux.Handle("GET /api/v1/listings/{id}/reservations", protected(http.HandlerFunc(h.Reservations)))
	mux.Handle("POST /api/v1/listings/{id}/reservations/{rid}/accept", protected(http.HandlerFunc(h.AcceptReservation)))
	mux.Handle("POST /api/v1/listings/{id}/reservations/{rid}/decline", protected(http.HandlerFunc(h.DeclineReservation)))
	mux.Handle("DELETE /api/v1/listings/{id}/reservations/{rid}", protected(http.HandlerFunc(h.WithdrawReservation)))
	mux.Handle("GET /api/v1/me/saved-listings", protected(http.HandlerFunc(h.SavedListings)))
	mux.Handle("GET /api/v1/me/saved-listings/ids", protected(http.HandlerFunc(h.SavedIDs)))
	// Public, like cmd/main.go registers it: no middleware, because the answer
	// is the same for everybody.
	mux.HandleFunc("GET /api/v1/listings/save-counts", h.SaveCounts)
	mux.Handle("PUT /api/v1/me/saved-listings/{listingId}", protected(http.HandlerFunc(h.SaveListing)))
	mux.Handle("DELETE /api/v1/me/saved-listings/{listingId}", protected(http.HandlerFunc(h.UnsaveListing)))
	mux.Handle("GET /api/v1/me/sales", protected(http.HandlerFunc(h.MySales)))
	mux.Handle("GET /api/v1/me/removal-quota", protected(http.HandlerFunc(h.RemovalQuota)))
	mux.Handle("PATCH /api/v1/listings/{id}/moderation", protected(http.HandlerFunc(h.Moderate)))
	mux.Handle("POST /api/v1/listings/{id}/reports", protected(http.HandlerFunc(h.Report)))
	// The moderator's read of them; `protected` here, because the ADMIN gate is
	// middleware in cmd/main.go and the handler itself does not re-check a role.
	mux.Handle("GET /api/v1/listings/{id}/reports", protected(http.HandlerFunc(h.Reports)))
	mux.Handle("GET /api/v1/listings/{id}/report", protected(http.HandlerFunc(h.MyReport)))
	mux.Handle("POST /api/v1/listings/{id}/view", protected(http.HandlerFunc(h.View)))
	mux.Handle("GET /api/v1/categories", http.HandlerFunc(h.ListCategories))
	mux.Handle("GET /api/v1/categories/{id}/attributes", http.HandlerFunc(h.CategoryAttributes))
	mux.Handle("GET /api/v1/categories/{id}/manufacturers", http.HandlerFunc(h.CategoryManufacturers))
	mux.Handle("GET /api/v1/categories/{categoryId}/manufacturers/{manufacturerId}/models", http.HandlerFunc(h.ManufacturerModels))
	mux.Handle("GET /api/v1/models/{id}/engines", http.HandlerFunc(h.ModelEngines))
	mux.Handle("GET /api/v1/locations", http.HandlerFunc(h.ListCities))
	mux.Handle("GET /api/v1/locations/counties", http.HandlerFunc(h.ListCounties))
	mux.Handle("GET /api/v1/locations/{id}/children", http.HandlerFunc(h.ListNeighbourhoods))
	mux.Handle("GET /api/v1/locations/{id}/streets", http.HandlerFunc(h.Streets))
	return mux
}

// doJSON runs method/path through the mux. userID == "" means no Authorization
// header is sent. body == "" means no body.
func doJSON(t *testing.T, mux *http.ServeMux, method, path, userID, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	if userID != "" {
		access, _, err := sharedauth.GenerateTokensBasic("test-secret", userID)
		if err != nil {
			t.Fatalf("generate tokens: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+access)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) map[string]string {
	t.Helper()
	var out map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode error body %q: %v", rec.Body.String(), err)
	}
	return out
}

func TestCreateListing(t *testing.T) {
	svc := &mockService{}
	h := handler.New(svc)
	body := `{"title":"Road bike","description":"Lightweight","price_cents":150000,"category_id":"vehicles","location_id":"gornji-grad","attributes":{"brand":"cannondale"}}`
	rec := doJSON(t, newMux(h), http.MethodPost, "/api/v1/listings", "user-1", body)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("content type = %q, want application/json", ct)
	}
	if svc.gotUserID != "user-1" {
		t.Fatalf("seller id = %q, want user-1", svc.gotUserID)
	}
	if svc.gotTitle != "Road bike" || svc.gotPrice != 150000 || svc.gotCategoryID != "vehicles" || svc.gotLocationID != "gornji-grad" {
		t.Fatalf("decoded args: title=%q price=%d category_id=%q location_id=%q", svc.gotTitle, svc.gotPrice, svc.gotCategoryID, svc.gotLocationID)
	}
	if svc.gotAttrs == nil || svc.gotAttrs["brand"] != "cannondale" {
		t.Fatalf("attributes = %v", svc.gotAttrs)
	}
	var out model.Listing
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if out.ID != "lst-1" || out.SellerID != "user-1" || out.Status != model.StatusActive {
		t.Fatalf("unexpected listing: %+v", out)
	}
}

func TestCreateWithoutUserContext(t *testing.T) {
	h := handler.New(&mockService{})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/listings", strings.NewReader(`{"title":"x","price_cents":100,"category_id":"c","city_id":"v"}`))
	rec := httptest.NewRecorder()
	h.Create(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestCreateInvalidBody(t *testing.T) {
	h := handler.New(&mockService{})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/listings", strings.NewReader(`{not json`))
	req = sharedauth.WithUserID(req, "user-1")
	rec := httptest.NewRecorder()
	h.Create(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if out := decodeError(t, rec); out["code"] != "invalid_input" {
		t.Fatalf("code = %q, want invalid_input", out["code"])
	}
}

func TestGetListing(t *testing.T) {
	svc := &mockService{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Title: "Road bike", Status: model.StatusActive}}
	h := handler.New(svc)
	rec := doJSON(t, newMux(h), http.MethodGet, "/api/v1/listings/lst-1", "", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if svc.gotID != "lst-1" {
		t.Fatalf("id = %q, want lst-1", svc.gotID)
	}
	var out model.Listing
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if out.ID != "lst-1" || out.Title != "Road bike" {
		t.Fatalf("unexpected listing: %+v", out)
	}
}

func TestGetListingNotFound(t *testing.T) {
	svc := &mockService{err: sharederrors.ErrNotFound}
	h := handler.New(svc)
	rec := doJSON(t, newMux(h), http.MethodGet, "/api/v1/listings/nope", "", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if out := decodeError(t, rec); out["code"] != "not_found" {
		t.Fatalf("code = %q, want not_found", out["code"])
	}
}

func TestListListings(t *testing.T) {
	svc := &mockService{listings: []model.Listing{{ID: "a", Title: "A"}, {ID: "b", Title: "B"}}}
	h := handler.New(svc)
	rec := doJSON(t, newMux(h), http.MethodGet, "/api/v1/listings?location_id=gornji-grad&category_id=vehicles", "", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if svc.gotLocationID != "gornji-grad" || svc.gotCategoryID != "vehicles" {
		t.Fatalf("query params: location_id=%q category_id=%q", svc.gotLocationID, svc.gotCategoryID)
	}
	var out []model.Listing
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("got %d listings, want 2", len(out))
	}
}

// TestPatchIsPartialAndTyped: the PATCH body is decoded into pointers, so the
// service can tell "field not sent" from "field sent as zero" — the difference
// between a partial edit and wiping a value.
func TestPatchIsPartialAndTyped(t *testing.T) {
	svc := &mockService{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive}}
	h := handler.New(svc)
	body := `{"description":"hardtail","price_cents":99900,"title":"Mountain bike"}`
	rec := doJSON(t, newMux(h), http.MethodPatch, "/api/v1/listings/lst-1", "user-1", body)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if svc.gotUserID != "user-1" || svc.gotID != "lst-1" {
		t.Fatalf("user=%q id=%q", svc.gotUserID, svc.gotID)
	}
	if svc.gotEdit.PriceCents == nil || *svc.gotEdit.PriceCents != 99900 {
		t.Fatalf("price_cents = %v, want 99900", svc.gotEdit.PriceCents)
	}
	if svc.gotEdit.Description == nil || *svc.gotEdit.Description != "hardtail" {
		t.Fatalf("description = %v", svc.gotEdit.Description)
	}
	if svc.gotEdit.Title == nil || *svc.gotEdit.Title != "Mountain bike" {
		t.Fatalf("title = %v", svc.gotEdit.Title)
	}
	// Omitted fields stay nil: the handler must not invent values for them.
	if svc.gotEdit.CategoryID != nil || svc.gotEdit.LocationID != nil || svc.gotEdit.ImageURLs != nil {
		t.Fatalf("omitted fields became non-nil: %+v", svc.gotEdit)
	}
	var out model.Listing
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if out.ID != "lst-1" {
		t.Fatalf("unexpected listing: %+v", out)
	}
}

func TestPatchConflictIsPassedThrough(t *testing.T) {
	svc := &mockService{err: sharederrors.ErrConflictMsg("nakon objave mogu se mijenjati samo cijena i opis")}
	h := handler.New(svc)
	rec := doJSON(t, newMux(h), http.MethodPatch, "/api/v1/listings/lst-1", "user-1", `{"price_cents":100,"title":"x"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", rec.Code)
	}
	if out := decodeError(t, rec); out["message"] != "nakon objave mogu se mijenjati samo cijena i opis" {
		t.Fatalf("the server's sentence must reach the client verbatim: %v", out)
	}
}

func TestSetStatus(t *testing.T) {
	svc := &mockService{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusSold}}
	h := handler.New(svc)
	rec := doJSON(t, newMux(h), http.MethodPatch, "/api/v1/listings/lst-1/status", "user-1", `{"status":"sold"}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if svc.gotUserID != "user-1" || svc.gotID != "lst-1" || svc.gotStatus != "sold" {
		t.Fatalf("user=%q id=%q status=%q", svc.gotUserID, svc.gotID, svc.gotStatus)
	}
	var out model.Listing
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if out.Status != model.StatusSold {
		t.Fatalf("unexpected listing: %+v", out)
	}
}

func TestListCategories(t *testing.T) {
	parent := "electronics"
	svc := &mockService{categories: []model.Category{
		{ID: "electronics", Name: "Electronics"},
		{ID: "phones", Name: "Phones", ParentID: &parent},
	}}
	h := handler.New(svc)
	rec := doJSON(t, newMux(h), http.MethodGet, "/api/v1/categories", "", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		Categories []model.Category `json:"categories"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(out.Categories) != 2 || out.Categories[0].ID != "electronics" {
		t.Fatalf("unexpected categories: %+v", out.Categories)
	}
	if out.Categories[1].ParentID == nil || *out.Categories[1].ParentID != "electronics" {
		t.Fatalf("unexpected categories: %+v", out.Categories)
	}
}

func TestCategoryAttributes(t *testing.T) {
	svc := &mockService{attrDefs: []model.AttributeDef{
		{Key: "mileage_km", Label: "Mileage (km)", Type: model.AttrTypeNumber, Required: true, Searchable: true, InSearch: true},
		{Key: "ventilated_seats", Label: "Ventilated seats", Type: model.AttrTypeBoolean, Searchable: false, InSearch: false},
	}}
	h := handler.New(svc)
	rec := doJSON(t, newMux(h), http.MethodGet, "/api/v1/categories/cars/attributes", "", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		Attributes []model.AttributeDef `json:"attributes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(out.Attributes) != 2 || out.Attributes[0].Key != "mileage_km" {
		t.Fatalf("unexpected attributes: %+v", out.Attributes)
	}
	if out.Attributes[0].Type != model.AttrTypeNumber || !out.Attributes[0].Required {
		t.Fatalf("unexpected attributes: %+v", out.Attributes)
	}
	if !out.Attributes[0].InSearch || out.Attributes[1].InSearch {
		t.Fatalf("in_search flags = %v, want mileage_km true / ventilated_seats false", out.Attributes)
	}
	if svc.gotID != "cars" {
		t.Fatalf("category id = %q, want cars", svc.gotID)
	}
}

func TestCategoryAttributesEmpty(t *testing.T) {
	svc := &mockService{}
	h := handler.New(svc)
	rec := doJSON(t, newMux(h), http.MethodGet, "/api/v1/categories/electronics/attributes", "", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		Attributes []model.AttributeDef `json:"attributes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(out.Attributes) != 0 {
		t.Fatalf("expected empty attributes, got %+v", out.Attributes)
	}
}

func TestCategoryAttributesNotFound(t *testing.T) {
	svc := &mockService{err: sharederrors.ErrNotFound}
	h := handler.New(svc)
	rec := doJSON(t, newMux(h), http.MethodGet, "/api/v1/categories/nope/attributes", "", "")

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404; body=%s", rec.Code, rec.Body.String())
	}
}

func TestListCities(t *testing.T) {
	lat, lon := 45.5549, 18.6955
	svc := &mockService{cities: []model.Location{{ID: "osijek", Type: model.LocationTypeCity, Name: "Osijek", Lat: &lat, Lon: &lon}}}
	h := handler.New(svc)
	rec := doJSON(t, newMux(h), http.MethodGet, "/api/v1/locations", "", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		Cities []model.Location `json:"cities"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(out.Cities) != 1 || out.Cities[0].ID != "osijek" || out.Cities[0].Type != model.LocationTypeCity || out.Cities[0].Lat == nil || *out.Cities[0].Lat != 45.5549 {
		t.Fatalf("unexpected cities: %+v", out.Cities)
	}
}

func TestListCounties(t *testing.T) {
	lat, lon := 45.70176, 16.23471
	parent := "hr"
	svc := &mockService{counties: []model.Location{{ID: "hr-01", Type: model.LocationTypeCounty, Name: "Zagrebačka županija", ParentID: &parent, Lat: &lat, Lon: &lon}}}
	h := handler.New(svc)
	rec := doJSON(t, newMux(h), http.MethodGet, "/api/v1/locations/counties", "", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		Counties []model.Location `json:"counties"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(out.Counties) != 1 || out.Counties[0].ID != "hr-01" || out.Counties[0].Type != model.LocationTypeCounty || out.Counties[0].Lat == nil || *out.Counties[0].Lat != 45.70176 {
		t.Fatalf("unexpected counties: %+v", out.Counties)
	}
}

func TestListNeighbourhoods(t *testing.T) {
	lat, lon := 45.562, 18.684
	parent := "osijek"
	svc := &mockService{neighbourhoods: []model.Location{{ID: "gornji-grad", Type: model.LocationTypeNeighbourhood, Name: "Gornji grad", ParentID: &parent, Lat: &lat, Lon: &lon}}}
	h := handler.New(svc)
	rec := doJSON(t, newMux(h), http.MethodGet, "/api/v1/locations/osijek/children", "", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if svc.gotID != "osijek" {
		t.Fatalf("parent id = %q, want osijek", svc.gotID)
	}
	var out struct {
		Neighbourhoods []model.Location `json:"neighbourhoods"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(out.Neighbourhoods) != 1 || out.Neighbourhoods[0].ID != "gornji-grad" || out.Neighbourhoods[0].Type != model.LocationTypeNeighbourhood {
		t.Fatalf("unexpected neighbourhoods: %+v", out.Neighbourhoods)
	}
}

func TestListNeighbourhoodsUnknownCity(t *testing.T) {
	svc := &mockService{err: sharederrors.ErrNotFound}
	h := handler.New(svc)
	rec := doJSON(t, newMux(h), http.MethodGet, "/api/v1/locations/nope/children", "", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if out := decodeError(t, rec); out["code"] != "not_found" {
		t.Fatalf("code = %q, want not_found", out["code"])
	}
}

func TestProtectedRoutesRequireAuth(t *testing.T) {
	mux := newMux(handler.New(&mockService{}))
	rec := doJSON(t, mux, http.MethodPost, "/api/v1/listings", "", `{"title":"x","price_cents":100,"category_id":"c","location_id":"v"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestTaxonomyRoutesArePublic(t *testing.T) {
	mux := newMux(handler.New(&mockService{}))
	for _, path := range []string{"/api/v1/categories", "/api/v1/locations", "/api/v1/locations/osijek/children"} {
		rec := doJSON(t, mux, http.MethodGet, path, "", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200", path, rec.Code)
		}
	}
}

func TestMethodNotAllowed(t *testing.T) {
	mux := newMux(handler.New(&mockService{}))
	// POST on the {id} path: pattern exists but method not allowed → 405 from the mux
	rec := doJSON(t, mux, http.MethodPost, "/api/v1/listings/lst-1", "user-1", `{}`)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}

func TestErrorMapping(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
		code string
	}{
		{"not found", sharederrors.ErrNotFound, http.StatusNotFound, "not_found"},
		{"conflict", sharederrors.ErrConflict, http.StatusConflict, "conflict"},
		{"invalid input", sharederrors.ErrInvalidInput("bad"), http.StatusBadRequest, "invalid_input"},
		{"internal", errors.New("boom"), http.StatusInternalServerError, "internal"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := handler.New(&mockService{err: tc.err})
			req := httptest.NewRequest(http.MethodGet, "/api/v1/listings/x", nil)
			rec := httptest.NewRecorder()
			h.Get(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
			if out := decodeError(t, rec); out["code"] != tc.code {
				t.Fatalf("code = %q, want %q", out["code"], tc.code)
			}
		})
	}
}

func TestCreateWithImageURLs(t *testing.T) {
	svc := &mockService{}
	h := handler.New(svc)
	body := `{"title":"Road bike","price_cents":150000,"category_id":"vehicles","location_id":"gornji-grad","image_urls":["https://example.com/a.jpg","https://example.com/b.jpg"]}`
	rec := doJSON(t, newMux(h), http.MethodPost, "/api/v1/listings", "user-1", body)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", rec.Code, rec.Body.String())
	}
	if len(svc.gotImages) != 2 || svc.gotImages[0] != "https://example.com/a.jpg" || svc.gotImages[1] != "https://example.com/b.jpg" {
		t.Fatalf("image_urls = %v", svc.gotImages)
	}
	var out model.Listing
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if out.ID != "lst-1" {
		t.Fatalf("unexpected listing: %+v", out)
	}
}

func TestCreateInvalidImageURLs(t *testing.T) {
	svc := &mockService{}
	h := handler.New(svc)
	body := `{"title":"Road bike","price_cents":150000,"category_id":"vehicles","location_id":"gornji-grad","image_urls":["not-a-url"]}`
	rec := doJSON(t, newMux(h), http.MethodPost, "/api/v1/listings", "user-1", body)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
	if out := decodeError(t, rec); out["code"] != "invalid_input" {
		t.Fatalf("code = %q, want invalid_input", out["code"])
	}
	if svc.gotImages != nil {
		t.Fatalf("service should not receive invalid image_urls, got %v", svc.gotImages)
	}
}

func TestCreateWithPin(t *testing.T) {
	svc := &mockService{}
	h := handler.New(svc)
	body := `{"title":"Road bike","price_cents":150000,"category_id":"vehicles","location_id":"osijek",` +
		`"pin_lat":45.5561,"pin_lon":18.6932,"pin_source":"street"}`
	rec := doJSON(t, newMux(h), http.MethodPost, "/api/v1/listings", "user-1", body)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", rec.Code, rec.Body.String())
	}
	if svc.gotPin == nil {
		t.Fatal("service did not receive the pin")
	}
	if svc.gotPin.Lat != 45.5561 || svc.gotPin.Lon != 18.6932 || svc.gotPin.Source != model.PinSourceStreet {
		t.Fatalf("pin = %+v", svc.gotPin)
	}
}

// A point placed on the map is the seller's own location; clients only name a
// source when it came from somewhere else (a street suggestion).
func TestCreatePinDefaultsToSellerSource(t *testing.T) {
	svc := &mockService{}
	h := handler.New(svc)
	body := `{"title":"Road bike","price_cents":150000,"category_id":"vehicles","location_id":"osijek",` +
		`"pin_lat":45.5561,"pin_lon":18.6932}`
	rec := doJSON(t, newMux(h), http.MethodPost, "/api/v1/listings", "user-1", body)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", rec.Code, rec.Body.String())
	}
	if svc.gotPin == nil || svc.gotPin.Source != model.PinSourceSeller {
		t.Fatalf("pin = %+v, want source seller", svc.gotPin)
	}
}

func TestCreateWithoutPinSendsNoPin(t *testing.T) {
	svc := &mockService{}
	h := handler.New(svc)
	body := `{"title":"Road bike","price_cents":150000,"category_id":"vehicles","location_id":"osijek"}`
	rec := doJSON(t, newMux(h), http.MethodPost, "/api/v1/listings", "user-1", body)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", rec.Code, rec.Body.String())
	}
	if svc.gotPin != nil {
		t.Fatalf("unexpected pin: %+v", svc.gotPin)
	}
}

// A half-sent pin is rejected in the handler: defaulting the missing half to 0
// would silently plot the listing in the Atlantic.
func TestCreateRejectsHalfPin(t *testing.T) {
	svc := &mockService{}
	h := handler.New(svc)
	body := `{"title":"Road bike","price_cents":150000,"category_id":"vehicles","location_id":"osijek","pin_lat":45.5561}`
	rec := doJSON(t, newMux(h), http.MethodPost, "/api/v1/listings", "user-1", body)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
	if out := decodeError(t, rec); out["code"] != "invalid_input" {
		t.Fatalf("code = %q, want invalid_input", out["code"])
	}
	if svc.gotPin != nil {
		t.Fatalf("service should not receive a half pin, got %+v", svc.gotPin)
	}
}

// An explicitly null pin pair means "no pin", which is how a cleared pin is sent.
func TestUpdateWithNullPinClearsIt(t *testing.T) {
	svc := &mockService{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive}}
	h := handler.New(svc)
	body := `{"price_cents":150000,"pin_lat":null,"pin_lon":null}`
	rec := doJSON(t, newMux(h), http.MethodPatch, "/api/v1/listings/lst-1", "user-1", body)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if svc.gotEdit.PinLat != nil || svc.gotEdit.PinLon != nil {
		t.Fatalf("explicit nulls must stay nil in the request: %+v", svc.gotEdit)
	}
}

func TestUpdateWithImageURLs(t *testing.T) {
	svc := &mockService{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive}}
	h := handler.New(svc)
	body := `{"price_cents":99900,"image_urls":["https://example.com/c.jpg"]}`
	rec := doJSON(t, newMux(h), http.MethodPatch, "/api/v1/listings/lst-1", "user-1", body)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if svc.gotEdit.ImageURLs == nil || len(*svc.gotEdit.ImageURLs) != 1 || (*svc.gotEdit.ImageURLs)[0] != "https://example.com/c.jpg" {
		t.Fatalf("image_urls = %v", svc.gotEdit.ImageURLs)
	}
}

func TestReportCreated(t *testing.T) {
	svc := &mockService{report: &model.Report{ID: "rep-1", ListingID: "lst-1", ReporterID: "user-1", Reason: "fraud", ReportCount: 1}}
	h := handler.New(svc)
	rec := doJSON(t, newMux(h), http.MethodPost, "/api/v1/listings/lst-1/reports", "user-1",
		`{"reason":"fraud","note":"prodaje se ukradeni bicikl"}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", rec.Code, rec.Body.String())
	}
	var out model.Report
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.ID != "rep-1" || out.Reason != "fraud" || out.ReportCount != 1 {
		t.Fatalf("report = %+v", out)
	}
	// The note travels with the reason; the service decides what to do with it.
	if svc.gotNote != "prodaje se ukradeni bicikl" {
		t.Fatalf("note = %q, want the body's text", svc.gotNote)
	}
}

// TestReportWithoutNoteIsFine: the note is optional. Requiring it would turn a
// two-second safety action into homework, and most reports are one of the four
// reasons with nothing to add.
func TestReportWithoutNoteIsFine(t *testing.T) {
	svc := &mockService{report: &model.Report{ID: "rep-1", ListingID: "lst-1", Reason: "prohibited"}}
	h := handler.New(svc)
	rec := doJSON(t, newMux(h), http.MethodPost, "/api/v1/listings/lst-1/reports", "user-1", `{"reason":"prohibited"}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", rec.Code, rec.Body.String())
	}
	if svc.gotNote != "" {
		t.Fatalf("note = %q, want empty", svc.gotNote)
	}
}

// TestMyReportAnswersTheButtonState: one boolean, and it is what keeps a page
// from offering a button whose only answer would be 409.
func TestMyReportAnswersTheButtonState(t *testing.T) {
	for _, want := range []bool{true, false} {
		svc := &mockService{reportedBy: want}
		h := handler.New(svc)
		rec := doJSON(t, newMux(h), http.MethodGet, "/api/v1/listings/lst-1/report", "user-1", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		var out map[string]bool
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if out["reported"] != want {
			t.Fatalf("reported = %v, want %v", out["reported"], want)
		}
	}
}

// TestListingReportsAreListedForAModerator: the read the moderation loop needs —
// without it a report reaches nobody, because the Kafka event carries a count,
// not the reasons people gave.
func TestListingReportsAreListedForAModerator(t *testing.T) {
	svc := &mockService{reports: []model.Report{
		{ID: "rep-2", ListingID: "lst-1", ReporterID: "user-7", Reason: "fraud", Note: "ista slika, drugi grad"},
		{ID: "rep-1", ListingID: "lst-1", ReporterID: "user-8", Reason: "other"},
	}}
	h := handler.New(svc)
	rec := doJSON(t, newMux(h), http.MethodGet, "/api/v1/listings/lst-1/reports", "admin-1", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var out []model.Report
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out) != 2 || out[0].ID != "rep-2" || out[0].Note == "" {
		t.Fatalf("reports = %+v", out)
	}
}

func TestReportInvalidBody(t *testing.T) {
	svc := &mockService{}
	h := handler.New(svc)
	rec := doJSON(t, newMux(h), http.MethodPost, "/api/v1/listings/lst-1/reports", "user-1", `{"reason":`)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
}

func TestReportErrorMapping(t *testing.T) {
	cases := []struct {
		name string
		err  error
		code int
	}{
		{"not found", sharederrors.ErrNotFound, http.StatusNotFound},
		{"conflict", sharederrors.ErrConflict, http.StatusConflict},
		{"invalid input", sharederrors.ErrInvalidInput("bad"), http.StatusBadRequest},
		{"internal", errors.New("boom"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &mockService{err: tc.err}
			h := handler.New(svc)
			rec := doJSON(t, newMux(h), http.MethodPost, "/api/v1/listings/lst-1/reports", "user-1", `{"reason":"fraud"}`)
			if rec.Code != tc.code {
				t.Fatalf("status = %d, want %d", rec.Code, tc.code)
			}
		})
	}
}

func TestViewNoContent(t *testing.T) {
	h := handler.New(&mockService{})
	rec := doJSON(t, newMux(h), http.MethodPost, "/api/v1/listings/lst-1/view", "user-1", `{}`)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204; body=%s", rec.Code, rec.Body.String())
	}
}

func TestViewErrorMapping(t *testing.T) {
	cases := []struct {
		name string
		err  error
		code int
	}{
		{"not found", sharederrors.ErrNotFound, http.StatusNotFound},
		{"internal", errors.New("boom"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &mockService{err: tc.err}
			h := handler.New(svc)
			rec := doJSON(t, newMux(h), http.MethodPost, "/api/v1/listings/lst-1/view", "user-1", `{}`)
			if rec.Code != tc.code {
				t.Fatalf("status = %d, want %d", rec.Code, tc.code)
			}
		})
	}
}

// ── vehicle catalog routes ──────────────────────────────────────────────────

func TestManufacturerModelsRoute(t *testing.T) {
	m := &mockService{vehicleModels: []model.VehicleModel{
		{ID: 1, CategoryID: "cars", ManufacturerID: 9, Name: "Corolla"},
	}}
	mux := newMux(handler.New(m))

	rec := doJSON(t, mux, "GET", "/api/v1/categories/cars/manufacturers/9/models", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Models []model.VehicleModel `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Models) != 1 || body.Models[0].Name != "Corolla" {
		t.Fatalf("models = %+v", body.Models)
	}
	if m.gotCategoryID != "cars" || m.gotInt64 != 9 {
		t.Fatalf("service got category=%q manufacturer=%d", m.gotCategoryID, m.gotInt64)
	}
}

func TestManufacturerModelsRouteInvalidID(t *testing.T) {
	mux := newMux(handler.New(&mockService{}))
	rec := doJSON(t, mux, "GET", "/api/v1/categories/cars/manufacturers/abc/models", "", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
}

func TestManufacturerModelsRouteNotFound(t *testing.T) {
	mux := newMux(handler.New(&mockService{err: sharederrors.ErrNotFound}))
	rec := doJSON(t, mux, "GET", "/api/v1/categories/cars/manufacturers/9/models", "", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
}

func TestStreetsEndpointForwardsQuery(t *testing.T) {
	svc := &mockService{streets: []model.Street{
		{ID: "st-1", CityID: "hr-21-zagreb", Name: "Ilica", Lat: 45.81276, Lon: 15.91618, SegmentCount: 45},
	}}
	h := handler.New(svc)
	rec := doJSON(t, newMux(h), http.MethodGet, "/api/v1/locations/hr-21-zagreb/streets?q=ilic&limit=5", "", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if svc.gotLocationID != "hr-21-zagreb" || svc.gotQuery != "ilic" || svc.gotLimit != 5 {
		t.Fatalf("forwarded: location=%q q=%q limit=%d", svc.gotLocationID, svc.gotQuery, svc.gotLimit)
	}
	var out struct{ Streets []model.Street }
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Streets) != 1 || out.Streets[0].Name != "Ilica" || out.Streets[0].SegmentCount != 45 {
		t.Fatalf("unexpected payload: %+v", out.Streets)
	}
}

// No matches is a normal answer ("which street is this?"): the client gets an
// empty array, never a 404, and the limit defaults to 8 when unspecified.
func TestStreetsEndpointEmptyAndDefaultLimit(t *testing.T) {
	svc := &mockService{}
	h := handler.New(svc)
	rec := doJSON(t, newMux(h), http.MethodGet, "/api/v1/locations/hr-21-zagreb/streets?q=zz", "", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); body != "{\"streets\":[]}\n" && body != "{\"streets\":[]}" {
		t.Fatalf("body = %q, want an empty streets array", body)
	}
	if svc.gotLimit != 8 {
		t.Fatalf("default limit = %d, want 8", svc.gotLimit)
	}
}

// TestListByIDsKeepsTheCallerOrder: the ids come from a view history, so the
// row shows most-recently-viewed first — the database's IN-list order would be
// whatever the planner felt like.
func TestListByIDsKeepsTheCallerOrder(t *testing.T) {
	svc := &mockService{listings: []model.Listing{{ID: "c"}, {ID: "a"}, {ID: "b"}}}
	h := handler.New(svc)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/listings", h.List)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/listings?ids=a,b,c", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if len(svc.gotBrowse.IDs) != 3 || svc.gotBrowse.IDs[0] != "a" {
		t.Fatalf("ids = %v", svc.gotBrowse.IDs)
	}
	var out []model.Listing
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out) != 3 || out[0].ID != "a" || out[2].ID != "c" {
		t.Fatalf("order = %v, want the order the caller asked for", out)
	}
}

// TestListByIDsIsBounded: a public endpoint that walks the catalogue by id is a
// public endpoint that dumps the catalogue.
func TestListByIDsIsBounded(t *testing.T) {
	svc := &mockService{}
	h := handler.New(svc)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/listings", h.List)

	ids := make([]string, 21)
	for i := range ids {
		ids[i] = fmt.Sprintf("lst-%d", i)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/listings?ids="+strings.Join(ids, ","), nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for 21 ids", rec.Code)
	}
	if len(svc.gotBrowse.IDs) != 0 {
		t.Fatal("an over-long id list reached the service")
	}
}

// ── reservations and saved listings ────────────────────────────────────────

// TestReservationOptionsArePublic: the day picker renders the server's answer,
// including the price it will show for a hold ("Besplatno" today), so the client
// never hard-codes a tier list of its own.
func TestReservationOptionsArePublic(t *testing.T) {
	rec := doJSON(t, newMux(handler.New(&mockService{})), http.MethodGet, "/api/v1/listings/reservation-options", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var out struct {
		Options []model.ReservationOption `json:"options"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Options) != 3 || out.Options[0].Days != 1 || out.Options[2].Days != 3 {
		t.Fatalf("options = %+v", out.Options)
	}
	if out.Options[0].PriceCents != 0 {
		t.Fatal("every hold is free until payments exist, and the field says so")
	}
}

// TestReservationReadIsViewerAware: the route sits behind OPTIONAL auth, and it
// has to pass an EMPTY viewer through rather than refusing — the listing page is
// a server component with no token.
func TestReservationReadIsViewerAware(t *testing.T) {
	svc := &mockService{reservationState: &model.ReservationState{State: model.StatusReserved}}
	rec := doJSON(t, newMux(handler.New(svc)), http.MethodGet, "/api/v1/listings/listing-1/reservation", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if svc.gotUserID != "" || svc.gotID != "listing-1" {
		t.Fatalf("forwarded viewer=%q id=%q", svc.gotUserID, svc.gotID)
	}
}

// TestStrangersAcceptIs404: the seller's decision route must not confirm that a
// reservation exists, whichever 4xx the service chose — the handler's job is to
// carry the code through unchanged, not to invent a 403.
func TestStrangersAcceptIs404(t *testing.T) {
	svc := &mockService{err: sharederrors.ErrNotFound}
	rec := doJSON(t, newMux(handler.New(svc)), http.MethodPost,
		"/api/v1/listings/listing-1/reservations/res-1/accept", "user-1", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404; body=%s", rec.Code, rec.Body.String())
	}
	if body := decodeError(t, rec); body["code"] != "not_found" {
		t.Fatalf("code = %q", body["code"])
	}
}

func TestRequestReservationPassesDaysThrough(t *testing.T) {
	svc := &mockService{reservation: &model.Reservation{ID: "res-1", Status: model.ReservationRequested, Days: 2}}
	rec := doJSON(t, newMux(handler.New(svc)), http.MethodPost,
		"/api/v1/listings/listing-1/reservations", "buyer-1", `{"days":2}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", rec.Code, rec.Body.String())
	}
	if svc.gotUserID != "buyer-1" || svc.gotID != "listing-1" {
		t.Fatalf("forwarded buyer=%q listing=%q", svc.gotUserID, svc.gotID)
	}
	if svc.gotDays == nil || *svc.gotDays != 2 {
		t.Fatalf("days = %v, want 2", svc.gotDays)
	}
}

func TestReservationRoutesRequireAuth(t *testing.T) {
	h := handler.New(&mockService{})
	mux := newMux(h)
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/listings/listing-1/reservations"},
		{http.MethodGet, "/api/v1/listings/listing-1/reservations"},
		{http.MethodPost, "/api/v1/listings/listing-1/reservations/res-1/accept"},
		{http.MethodPost, "/api/v1/listings/listing-1/reservations/res-1/decline"},
		{http.MethodDelete, "/api/v1/listings/listing-1/reservations/res-1"},
		{http.MethodGet, "/api/v1/me/saved-listings"},
		{http.MethodGet, "/api/v1/me/saved-listings/ids"},
		{http.MethodPut, "/api/v1/me/saved-listings/listing-1"},
		{http.MethodDelete, "/api/v1/me/saved-listings/listing-1"},
	} {
		rec := doJSON(t, mux, tc.method, tc.path, "", "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without a token: status = %d, want 401", tc.method, tc.path, rec.Code)
		}
	}
}

// TestSaveAndUnsaveAnswer204: no body at all. The heart is optimistic, so the
// client has nothing to read and must not be made to parse one.
func TestSaveAndUnsaveAnswer204(t *testing.T) {
	svc := &mockService{}
	mux := newMux(handler.New(svc))
	rec := doJSON(t, mux, http.MethodPut, "/api/v1/me/saved-listings/listing-1", "user-1", "")
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("save: status = %d body = %q, want 204 and nothing", rec.Code, rec.Body.String())
	}
	if svc.gotUserID != "user-1" || svc.gotListingID != "listing-1" {
		t.Fatalf("forwarded user=%q listing=%q", svc.gotUserID, svc.gotListingID)
	}
	rec = doJSON(t, mux, http.MethodDelete, "/api/v1/me/saved-listings/listing-1", "user-1", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("unsave: status = %d, want 204", rec.Code)
	}
}

// TestSavedListingsForwardsTheCursor: the cursor is opaque to the client and the
// handler must not interpret it — including a cursor that looks like a timestamp.
func TestSavedListingsForwardsTheCursor(t *testing.T) {
	svc := &mockService{savedPage: &model.SavedPage{Items: []model.SavedListing{}}}
	rec := doJSON(t, newMux(handler.New(svc)), http.MethodGet,
		"/api/v1/me/saved-listings?limit=10&cursor=2026-03-01T10:00:00Z%7Clisting-9", "user-1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if svc.gotLimit != 10 || svc.gotQuery != "2026-03-01T10:00:00Z|listing-9" {
		t.Fatalf("forwarded limit=%d cursor=%q", svc.gotLimit, svc.gotQuery)
	}
}

func TestSavedListingsRejectsABadLimit(t *testing.T) {
	rec := doJSON(t, newMux(handler.New(&mockService{})), http.MethodGet,
		"/api/v1/me/saved-listings?limit=0", "user-1", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

// TestSavedIDsSplitsTheQueryList: ?ids=a,b,c is one request instead of three,
// and the handler is what turns it into the slice the service validates.
func TestSavedIDsSplitsTheQueryList(t *testing.T) {
	svc := &mockService{savedIDs: []model.SavedID{{ID: "listing-1", State: model.StatusActive}}}
	rec := doJSON(t, newMux(handler.New(svc)), http.MethodGet,
		"/api/v1/me/saved-listings/ids?ids=listing-1,%20listing-2,,", "user-1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if len(svc.gotImages) != 2 || svc.gotImages[0] != "listing-1" || svc.gotImages[1] != "listing-2" {
		t.Fatalf("ids = %v, want the two named, blanks dropped", svc.gotImages)
	}
	var out struct {
		IDs []model.SavedID `json:"ids"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.IDs) != 1 || out.IDs[0].State != model.StatusActive {
		t.Fatalf("ids = %+v", out.IDs)
	}
}

// TestSavedIDsIsEmptyNotMissing: a grid with nothing saved gets an empty array
// rather than a null, so the client can map over it without a guard.
func TestSavedIDsIsEmptyNotMissing(t *testing.T) {
	rec := doJSON(t, newMux(handler.New(&mockService{})), http.MethodGet,
		"/api/v1/me/saved-listings/ids", "user-1", "")
	if !strings.Contains(rec.Body.String(), `"ids":[]`) {
		t.Fatalf("body = %s, want an empty array", rec.Body.String())
	}
}

// TestSaveCountsIsPublicAndSplitsTheList: the heart counts are the visitor's too
// — no token, one request for a row of cards, blanks dropped.
func TestSaveCountsIsPublicAndSplitsTheList(t *testing.T) {
	svc := &mockService{saveCounts: []model.SaveCount{{ID: "listing-1", Saves: 7}}}
	rec := doJSON(t, newMux(handler.New(svc)), http.MethodGet,
		"/api/v1/listings/save-counts?ids=listing-1,%20listing-2,,", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 with no token; body=%s", rec.Code, rec.Body.String())
	}
	if len(svc.gotImages) != 2 || svc.gotImages[0] != "listing-1" || svc.gotImages[1] != "listing-2" {
		t.Fatalf("ids = %v, want the two named, blanks dropped", svc.gotImages)
	}
	var out struct {
		Counts []model.SaveCount `json:"counts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Counts) != 1 || out.Counts[0].Saves != 7 {
		t.Fatalf("counts = %+v", out.Counts)
	}
}

// TestSaveCountsIsEmptyNotMissing: the same array-not-null rule as the hearts,
// for the same reason — the client maps over it.
func TestSaveCountsIsEmptyNotMissing(t *testing.T) {
	rec := doJSON(t, newMux(handler.New(&mockService{})), http.MethodGet,
		"/api/v1/listings/save-counts?ids=", "", "")
	if !strings.Contains(rec.Body.String(), `"counts":[]`) {
		t.Fatalf("body = %s, want an empty array", rec.Body.String())
	}
}
