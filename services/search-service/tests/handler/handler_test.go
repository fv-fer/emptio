package handler_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	sharedsearch "github.com/fv-fer/emptio/internal/pkg/search"
	"github.com/fv-fer/emptio/services/search-service/internal/handler"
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
	rec := doSearch(t, handler.New(svc), http.MethodGet,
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
	rec := doSearch(t, handler.New(svc), http.MethodGet, "/api/v1/search")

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
			rec := doSearch(t, handler.New(&mockService{}), http.MethodGet, tc.query)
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
	rec := doSearch(t, handler.New(svc), http.MethodGet,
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
	rec := doSearch(t, handler.New(&mockService{err: errors.New("boom")}), http.MethodGet, "/api/v1/search")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if out := decodeError(t, rec); out["code"] != "internal" {
		t.Fatalf("code = %q, want internal", out["code"])
	}
}

func TestSearchServiceAppError(t *testing.T) {
	rec := doSearch(t, handler.New(&mockService{err: sharederrors.ErrInvalidInput("bad query")}), http.MethodGet, "/api/v1/search")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if out := decodeError(t, rec); out["code"] != "invalid_input" {
		t.Fatalf("code = %q, want invalid_input", out["code"])
	}
}

func TestMethodNotAllowed(t *testing.T) {
	rec := doSearch(t, handler.New(&mockService{}), http.MethodPost, "/api/v1/search")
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
	rec := doUserRequest(t, handler.New(svc), http.MethodGet, "/api/v1/recommendations?limit=5")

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
	rec := doUserRequest(t, handler.New(&mockService{}), http.MethodGet, "/api/v1/recommendations?limit=0")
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
	rec := doSearch(t, handler.New(svc), http.MethodGet, "/api/v1/recommendations")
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
	rec := doUserRequest(t, handler.New(svc), http.MethodGet, "/api/v1/me/viewed")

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
