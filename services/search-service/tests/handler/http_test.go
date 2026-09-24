package handler_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	sharedsearch "github.com/fv-fer/emptio/internal/pkg/search"
	"github.com/fv-fer/emptio/services/search-service/internal/handler"
	"github.com/fv-fer/emptio/services/search-service/internal/model"
	"github.com/fv-fer/emptio/services/search-service/internal/service"
)

// mockService implements handler.Service and records the parsed query/filter.
type mockService struct {
	hits      []map[string]any
	total     int64
	err       error
	gotQuery  string
	gotFilter sharedsearch.Filters
	recPage   service.RecommendationPage
	recViews  []string
	viewCards []map[string]any
	similar   []map[string]any
}

func (m *mockService) Recommendations(_ context.Context, _ string, _ int, _ string) (service.RecommendationPage, error) {
	if m.err != nil {
		return service.RecommendationPage{}, m.err
	}
	return m.recPage, nil
}

func (m *mockService) Viewed(_ context.Context, _ string) ([]string, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.recViews, nil
}

func (m *mockService) Search(_ context.Context, query string, f sharedsearch.Filters) ([]map[string]any, int64, error) {
	m.gotQuery = query
	m.gotFilter = f
	if m.err != nil {
		return nil, 0, m.err
	}
	return m.hits, m.total, nil
}

func (m *mockService) ViewedCards(_ context.Context, _ string, _ int) ([]map[string]any, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.viewCards, nil
}

func (m *mockService) Similar(_ context.Context, _ string, _ int) ([]map[string]any, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.similar, nil
}

// newMux wires the handler exactly like cmd/main.go.
func newMux(h *handler.Handler) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/search", h.Search)
	mux.HandleFunc("GET /api/v1/recommendations", h.Recommendations)
	mux.HandleFunc("GET /api/v1/me/viewed", h.Viewed)
	return mux
}

// doUserRequest runs a request with user-1 in the context (the auth
// middleware normally injects it).
func doUserRequest(t *testing.T, h *handler.Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req = sharedauth.WithUserID(req, "user-1")
	rec := httptest.NewRecorder()
	newMux(h).ServeHTTP(rec, req)
	return rec
}

func doSearch(t *testing.T, h *handler.Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	var body *strings.Reader
	if method == http.MethodPost {
		body = strings.NewReader(`{}`)
	} else {
		body = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, body)
	rec := httptest.NewRecorder()
	newMux(h).ServeHTTP(rec, req)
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

func TestSearchParsesAllParams(t *testing.T) {
	svc := &mockService{hits: []map[string]any{{"id": "lst-1"}}, total: 42}
	rec := doSearch(t, handler.New(svc, nil), http.MethodGet,
		"/api/v1/search?q=road+bike&location_id=loc-vienna&category_id=cat-vehicles&condition=new&price_min=100&price_max=1000&lat=48.2&lon=16.3&radius_km=10&page=2&per_page=25")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if svc.gotQuery != "road bike" {
		t.Fatalf("query = %q, want %q", svc.gotQuery, "road bike")
	}
	f := svc.gotFilter
	if f.LocationID != "loc-vienna" || f.CategoryID != "cat-vehicles" {
		t.Fatalf("location_id/category_id = %q/%q", f.LocationID, f.CategoryID)
	}
	if f.Condition != "new" {
		t.Fatalf("condition = %q, want new", f.Condition)
	}
	// price_min/price_max are EUR at the HTTP boundary and scale to cents.
	if f.PriceMin == nil || *f.PriceMin != 10000 {
		t.Fatalf("price_min = %v, want 10000 (100 EUR)", f.PriceMin)
	}
	if f.PriceMax == nil || *f.PriceMax != 100000 {
		t.Fatalf("price_max = %v, want 100000 (1000 EUR)", f.PriceMax)
	}
	if f.Lat == nil || *f.Lat != 48.2 {
		t.Fatalf("lat = %v, want 48.2", f.Lat)
	}
	if f.Lon == nil || *f.Lon != 16.3 {
		t.Fatalf("lon = %v, want 16.3", f.Lon)
	}
	if f.RadiusKm != 10 {
		t.Fatalf("radius_km = %v, want 10", f.RadiusKm)
	}
	if f.Page != 2 || f.PerPage != 25 {
		t.Fatalf("page/per_page = %d/%d, want 2/25", f.Page, f.PerPage)
	}
	var out struct {
		Total int64            `json:"total"`
		Hits  []map[string]any `json:"hits"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if out.Total != 42 || len(out.Hits) != 1 || out.Hits[0]["id"] != "lst-1" {
		t.Fatalf("unexpected response: %+v", out)
	}
}

func TestSearchDefaults(t *testing.T) {
	svc := &mockService{hits: []map[string]any{}}
	rec := doSearch(t, handler.New(svc, nil), http.MethodGet, "/api/v1/search")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	f := svc.gotFilter
	if f.PriceMin != nil || f.PriceMax != nil {
		t.Fatalf("empty price params must parse to nil, got %v/%v", f.PriceMin, f.PriceMax)
	}
	if f.Lat != nil || f.Lon != nil {
		t.Fatalf("empty lat/lon must parse to nil, got %v/%v", f.Lat, f.Lon)
	}
	if f.RadiusKm != 0 {
		t.Fatalf("radius_km = %v, want 0", f.RadiusKm)
	}
	if f.Page != 1 || f.PerPage != 20 {
		t.Fatalf("page/per_page = %d/%d, want 1/20", f.Page, f.PerPage)
	}
	var out struct {
		Total int64 `json:"total"`
		Hits  []any `json:"hits"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if out.Hits == nil || len(out.Hits) != 0 {
		t.Fatalf("hits must be an empty array, got %#v", out.Hits)
	}
}

func TestSearchInvalidParams(t *testing.T) {
	cases := []struct {
		name  string
		query string
	}{
		{"price_min", "/api/v1/search?price_min=abc"},
		{"price_max", "/api/v1/search?price_max=1.5"},
		{"lat", "/api/v1/search?lat=abc"},
		{"lon", "/api/v1/search?lon=north"},
		{"radius_km", "/api/v1/search?radius_km=far"},
		{"page", "/api/v1/search?page=two"},
		{"per_page", "/api/v1/search?per_page=x"},
		{"attr_min", "/api/v1/search?attr_mileage_km_min=abc"},
		{"attr_max", "/api/v1/search?attr_area_m2_max=x"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doSearch(t, handler.New(&mockService{}, nil), http.MethodGet, tc.query)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
			}
			if out := decodeError(t, rec); out["code"] != "invalid_input" {
				t.Fatalf("code = %q, want invalid_input", out["code"])
			}
		})
	}
}

func TestSearchParsesAttributeFilters(t *testing.T) {
	svc := &mockService{hits: []map[string]any{}, total: 0}
	rec := doSearch(t, handler.New(svc, nil), http.MethodGet,
		"/api/v1/search?attr_mileage_km_min=5000&attr_mileage_km_max=100000&attr_fuel_eq=diesel&attr_furnished_eq=true")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	f := svc.gotFilter
	if f.AttrMin == nil || f.AttrMin["mileage_km"] != 5000 {
		t.Fatalf("attr_min = %v, want mileage_km=5000", f.AttrMin)
	}
	if f.AttrMax == nil || f.AttrMax["mileage_km"] != 100000 {
		t.Fatalf("attr_max = %v, want mileage_km=100000", f.AttrMax)
	}
	if f.AttrEq == nil || f.AttrEq["fuel"] != "diesel" || f.AttrEq["furnished"] != "true" {
		t.Fatalf("attr_eq = %v", f.AttrEq)
	}
}

func TestSearchInternalError(t *testing.T) {
	rec := doSearch(t, handler.New(&mockService{err: errors.New("boom")}, nil), http.MethodGet, "/api/v1/search")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if out := decodeError(t, rec); out["code"] != "internal" {
		t.Fatalf("code = %q, want internal", out["code"])
	}
}

func TestSearchServiceAppError(t *testing.T) {
	rec := doSearch(t, handler.New(&mockService{err: sharederrors.ErrInvalidInput("bad query")}, nil), http.MethodGet, "/api/v1/search")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if out := decodeError(t, rec); out["code"] != "invalid_input" {
		t.Fatalf("code = %q, want invalid_input", out["code"])
	}
}

func TestMethodNotAllowed(t *testing.T) {
	rec := doSearch(t, handler.New(&mockService{}, nil), http.MethodPost, "/api/v1/search")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}

func TestRecommendationsReturnsPage(t *testing.T) {
	svc := &mockService{recPage: service.RecommendationPage{
		Items:      []map[string]any{{"id": "lst-1"}},
		NextCursor: "c2VjcmV0",
		Pool:       "personalized",
	}}
	rec := doUserRequest(t, handler.New(svc, nil), http.MethodGet, "/api/v1/recommendations?limit=5")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var out service.RecommendationPage
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Items) != 1 || out.Items[0]["id"] != "lst-1" {
		t.Fatalf("items = %v", out.Items)
	}
	if out.NextCursor != "c2VjcmV0" || out.Pool != "personalized" {
		t.Fatalf("page = %+v", out)
	}
}

func TestRecommendationsInvalidLimit(t *testing.T) {
	rec := doUserRequest(t, handler.New(&mockService{}, nil), http.MethodGet, "/api/v1/recommendations?limit=0")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestRecommendationsAnonymous(t *testing.T) {
	svc := &mockService{recPage: service.RecommendationPage{
		Items:      []map[string]any{{"id": "lst-9"}},
		NextCursor: "",
		Pool:       "trending",
	}}
	rec := doSearch(t, handler.New(svc, nil), http.MethodGet, "/api/v1/recommendations")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (anonymous trending)", rec.Code)
	}
	var out service.RecommendationPage
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Items) != 1 || out.Pool != "trending" {
		t.Fatalf("page = %+v", out)
	}
}

func TestViewedReturnsIds(t *testing.T) {
	svc := &mockService{recViews: []string{"lst-2", "lst-1"}}
	rec := doUserRequest(t, handler.New(svc, nil), http.MethodGet, "/api/v1/me/viewed")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		Views []string `json:"views"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Views) != 2 || out.Views[0] != "lst-2" {
		t.Fatalf("views = %v", out.Views)
	}
}

// ── saved searches, recent searches, similar ─────────────────────────────────

// mockPersonal implements handler.PersonalService and records the calls.
type mockPersonal struct {
	saved     []model.SavedSearch
	recent    []model.RecentSearch
	created   []model.SavedSearch
	patched   []string
	deleted   []string
	forgotten []string
	cleared   int
	recorded  []model.RecentSearch
	createErr error
}

func (m *mockPersonal) CreateSavedSearch(_ context.Context, userID, name, q string, f model.Filters) (*model.SavedSearch, error) {
	if m.createErr != nil {
		return nil, m.createErr
	}
	s := model.SavedSearch{ID: "srch-new", UserID: userID, Name: name, Q: q, Filters: f}
	m.created = append(m.created, s)
	return &s, nil
}

func (m *mockPersonal) ListSavedSearches(context.Context, string) ([]model.SavedSearch, error) {
	return m.saved, nil
}

func (m *mockPersonal) UpdateSavedSearch(_ context.Context, id, _ string, name *string, paused *bool) (*model.SavedSearch, error) {
	m.patched = append(m.patched, id)
	s := model.SavedSearch{ID: id}
	if name != nil {
		s.Name = *name
	}
	if paused != nil {
		s.AlertsPaused = *paused
	}
	return &s, nil
}

func (m *mockPersonal) DeleteSavedSearch(_ context.Context, id, _ string) (bool, error) {
	m.deleted = append(m.deleted, id)
	return true, nil
}

func (m *mockPersonal) RecentSearches(context.Context, string) ([]model.RecentSearch, error) {
	return m.recent, nil
}

func (m *mockPersonal) RecordRecentSearch(_ context.Context, _ string, r model.RecentSearch) error {
	m.recorded = append(m.recorded, r)
	return nil
}

func (m *mockPersonal) ForgetRecentSearch(_ context.Context, _, q string, _ model.Filters) error {
	m.forgotten = append(m.forgotten, q)
	return nil
}

func (m *mockPersonal) ClearRecentSearches(context.Context, string) error {
	m.cleared++
	return nil
}

// personalMux wires the personal routes exactly like cmd/main.go.
func personalMux(h *handler.Handler) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/search/similar", h.Similar)
	mux.HandleFunc("GET /api/v1/me/saved-searches", h.SavedSearches)
	mux.HandleFunc("POST /api/v1/me/saved-searches", h.SavedSearches)
	mux.HandleFunc("PATCH /api/v1/me/saved-searches/{id}", h.SavedSearch)
	mux.HandleFunc("DELETE /api/v1/me/saved-searches/{id}", h.SavedSearch)
	mux.HandleFunc("GET /api/v1/me/recent-searches", h.RecentSearches)
	mux.HandleFunc("POST /api/v1/me/recent-searches", h.RecentSearches)
	mux.HandleFunc("DELETE /api/v1/me/recent-searches", h.RecentSearches)
	mux.HandleFunc("POST /api/v1/me/recent-searches/forget", h.ForgetRecentSearch)
	return mux
}

func personalRequest(t *testing.T, h *handler.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
	}
	r = sharedauth.WithUserID(r, "user-1")
	rec := httptest.NewRecorder()
	personalMux(h).ServeHTTP(rec, r)
	return rec
}

// TestSavedSearchRoundTrip: POST stores the search the person had on screen
// (idempotently), GET lists it, PATCH pauses it, DELETE forgets it.
func TestSavedSearchRoundTrip(t *testing.T) {
	personal := &mockPersonal{}
	h := handler.New(&mockService{}, personal)

	rec := personalRequest(t, h, http.MethodPost, "/api/v1/me/saved-searches",
		`{"name":"Bicikl · do 300 €","q":"bicikl","filters":{"category_id":"bicycles","price_max":300}}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	if len(personal.created) != 1 {
		t.Fatalf("created %d", len(personal.created))
	}
	got := personal.created[0]
	if got.Q != "bicikl" || got.Name != "Bicikl · do 300 €" {
		t.Fatalf("saved = %+v", got)
	}
	if got.Filters.CategoryID != "bicycles" || got.Filters.PriceMax == nil || *got.Filters.PriceMax != 300 {
		t.Fatalf("filters = %+v", got.Filters)
	}

	personal.saved = []model.SavedSearch{got}
	rec = personalRequest(t, h, http.MethodGet, "/api/v1/me/saved-searches", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var list struct {
		Searches []model.SavedSearch `json:"searches"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list.Searches) != 1 || list.Searches[0].ID != "srch-new" {
		t.Fatalf("list = %s", rec.Body.String())
	}

	rec = personalRequest(t, h, http.MethodPatch, "/api/v1/me/saved-searches/srch-new", `{"alerts_paused":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if len(personal.patched) != 1 || personal.patched[0] != "srch-new" {
		t.Fatalf("patched = %v", personal.patched)
	}

	rec = personalRequest(t, h, http.MethodDelete, "/api/v1/me/saved-searches/srch-new", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", rec.Code)
	}
}

// TestSavedSearchConflictExplainsItself: the 11th reminder has to say why.
func TestSavedSearchConflictExplainsItself(t *testing.T) {
	h := handler.New(&mockService{}, &mockPersonal{
		createErr: sharederrors.ErrConflictMsg("možete pratiti najviše 10 pretraga"),
	})
	rec := personalRequest(t, h, http.MethodPost, "/api/v1/me/saved-searches", `{"q":"bicikl","filters":{"category_id":"bicycles"}}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", rec.Code)
	}
	if out := decodeError(t, rec); !strings.Contains(out["message"], "10") {
		t.Fatalf("message = %q, want the limit in it", out["message"])
	}
}

// TestRecentSearchesRoundTrip.
func TestRecentSearchesRoundTrip(t *testing.T) {
	personal := &mockPersonal{recent: []model.RecentSearch{
		{Q: "bicikl", Label: "Bicikli · Zagreb", At: time.Now().UTC()},
	}}
	h := handler.New(&mockService{}, personal)

	rec := personalRequest(t, h, http.MethodGet, "/api/v1/me/recent-searches", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Bicikli · Zagreb") {
		t.Fatalf("the label is missing: %s", rec.Body.String())
	}

	rec = personalRequest(t, h, http.MethodPost, "/api/v1/me/recent-searches",
		`{"q":"stan","label":"Nekretnine · do 500 €","filters":{"price_max":500}}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("record status = %d, want 204: %s", rec.Code, rec.Body.String())
	}
	if len(personal.recorded) != 1 || personal.recorded[0].Label != "Nekretnine · do 500 €" {
		t.Fatalf("recorded = %+v", personal.recorded)
	}

	// "×" on one row: the search travels back, so the client never has to
	// reproduce the server's fingerprint.
	rec = personalRequest(t, h, http.MethodPost, "/api/v1/me/recent-searches/forget",
		`{"q":"stan","filters":{"price_max":500}}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("forget status = %d, want 204: %s", rec.Code, rec.Body.String())
	}
	if len(personal.forgotten) != 1 || personal.forgotten[0] != "stan" {
		t.Fatalf("forgotten = %v", personal.forgotten)
	}

	rec = personalRequest(t, h, http.MethodDelete, "/api/v1/me/recent-searches", "")
	if rec.Code != http.StatusNoContent || personal.cleared != 1 {
		t.Fatalf("clear: status %d, cleared %d", rec.Code, personal.cleared)
	}
}

// TestSimilarHidesAOneCardRow: ONE card is a stray rather than a carousel, so
// the endpoint returns an empty list for it — and two cards are already a row,
// which is what a category with three listings has to offer.
func TestSimilarHidesAOneCardRow(t *testing.T) {
	svc := &mockService{similar: []map[string]any{{"id": "lst-2"}}}
	h := handler.New(svc, nil)

	rec := personalRequest(t, h, http.MethodGet, "/api/v1/search/similar?id=lst-1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var out struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Items) != 0 {
		t.Fatalf("items = %v, want an empty row", out.Items)
	}

	// Two hits come back as the same card shape /search uses.
	svc.similar = []map[string]any{{"id": "lst-2"}, {"id": "lst-3"}}
	rec = personalRequest(t, h, http.MethodGet, "/api/v1/search/similar?id=lst-1&limit=3", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Items) != 2 {
		t.Fatalf("items = %v", out.Items)
	}
}

// TestSimilarRequiresAnId.
func TestSimilarRequiresAnId(t *testing.T) {
	h := handler.New(&mockService{}, nil)
	rec := personalRequest(t, h, http.MethodGet, "/api/v1/search/similar", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

// TestPersonalRoutesRequireAUser: every one of them is somebody's own data.
func TestPersonalRoutesRequireAUser(t *testing.T) {
	h := handler.New(&mockService{}, &mockPersonal{})
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/me/saved-searches"},
		{http.MethodPost, "/api/v1/me/saved-searches"},
		{http.MethodPatch, "/api/v1/me/saved-searches/srch-1"},
		{http.MethodDelete, "/api/v1/me/saved-searches/srch-1"},
		{http.MethodGet, "/api/v1/me/recent-searches"},
		{http.MethodPost, "/api/v1/me/recent-searches"},
		{http.MethodDelete, "/api/v1/me/recent-searches"},
		{http.MethodPost, "/api/v1/me/recent-searches/forget"},
	} {
		rec := httptest.NewRecorder()
		personalMux(h).ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s → %d, want 401", c.method, c.path, rec.Code)
		}
	}
}

// TestViewedFullReturnsCards.
func TestViewedFullReturnsCards(t *testing.T) {
	svc := &mockService{viewCards: []map[string]any{{"id": "lst-1", "title": "Trek Marlin 5"}}}
	h := handler.New(svc, nil)
	rec := doUserRequest(t, h, http.MethodGet, "/api/v1/me/viewed?full=1&limit=5")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Items) != 1 || out.Items[0]["title"] != "Trek Marlin 5" {
		t.Fatalf("items = %v", out.Items)
	}
}
