// Package handler exposes the search HTTP API.
package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/httphelper"
	sharedsearch "github.com/fv-fer/emptio/internal/pkg/search"
	"github.com/fv-fer/emptio/services/search-service/internal/model"
	"github.com/fv-fer/emptio/services/search-service/internal/service"
)

// Service is the handler's view of the query layer.
type Service interface {
	Search(ctx context.Context, query string, f sharedsearch.Filters) ([]map[string]any, int64, error)
	Recommendations(ctx context.Context, userID string, limit int, cursor string) (service.RecommendationPage, error)
	Viewed(ctx context.Context, userID string) ([]string, error)
	ViewedCards(ctx context.Context, userID string, limit int) ([]map[string]any, error)
	Similar(ctx context.Context, listingID string, limit int) ([]map[string]any, error)
}

// PersonalService is the handler's view of a user's own search state: the
// reminders they set and the searches the box remembers for them.
type PersonalService interface {
	CreateSavedSearch(ctx context.Context, userID, name, q string, f model.Filters) (*model.SavedSearch, error)
	ListSavedSearches(ctx context.Context, userID string) ([]model.SavedSearch, error)
	UpdateSavedSearch(ctx context.Context, id, userID string, name *string, paused *bool) (*model.SavedSearch, error)
	DeleteSavedSearch(ctx context.Context, id, userID string) (bool, error)
	RecentSearches(ctx context.Context, userID string) ([]model.RecentSearch, error)
	RecordRecentSearch(ctx context.Context, userID string, r model.RecentSearch) error
	ForgetRecentSearch(ctx context.Context, userID, q string, f model.Filters) error
	ClearRecentSearches(ctx context.Context, userID string) error
}

type Handler struct {
	svc      Service
	personal PersonalService
}

// New builds the handler. personal may be nil in a test that only exercises the
// query routes; every route that needs it refuses cleanly when it is missing.
func New(svc Service, personal PersonalService) *Handler {
	return &Handler{svc: svc, personal: personal}
}

// sortRules maps the public ?sort= values to Meilisearch sort expressions.
// Every value has a matching i18n label in the UI; unknown values are 400s.
var sortRules = map[string][]string{
	"views_desc": {"views:desc"},
	"price_asc":  {"price_cents:asc"},
	"price_desc": {"price_cents:desc"},
	"date_asc":   {"created_at:asc"},
	"date_desc":  {"created_at:desc"},
}

// defaultSort is applied when ?sort= is absent: the results page defaults to
// most views. With a text query the engine's relevance rules still rank first
// (the sort rule sits after words/typo/proximity/attribute), so this only
// orders equally-relevant matches and query-less browsing.
const defaultSort = "views_desc"

// Search handles GET /api/v1/search?q=&city_id=&category_id=&price_min=
// &price_max=&lat=&lon=&radius_km=&sort=&page=&per_page= and returns
// {"total","hits"}. price_min/price_max are in EUR.
func (h *Handler) Search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := sharedsearch.Filters{
		LocationID: q.Get("location_id"),
		CategoryID: q.Get("category_id"),
		Condition:  q.Get("condition"),
		Page:       1,
		PerPage:    20,
		// The instant visibility is decided at. Every query carries the two
		// visibility terms (BuildFilterFor always emits them), so an expired or
		// paused listing is excluded here even if no worker ever ran.
		Now: time.Now().Unix(),
	}

	if s := q.Get("sort"); s != "" {
		rules, ok := sortRules[s]
		if !ok {
			h.writeError(w, sharederrors.ErrInvalidInput("invalid sort"))
			return
		}
		f.Sort = rules
	} else {
		f.Sort = sortRules[defaultSort]
	}

	if err := parseOptionalInt64(q.Get("price_min"), &f.PriceMin); err != nil {
		h.writeError(w, sharederrors.ErrInvalidInput("invalid price_min"))
		return
	}
	if err := parseOptionalInt64(q.Get("price_max"), &f.PriceMax); err != nil {
		h.writeError(w, sharederrors.ErrInvalidInput("invalid price_max"))
		return
	}
	// price_min/price_max are in EUR (the UI contract); listings store
	// price_cents, so scale by 100 before filtering.
	if f.PriceMin != nil {
		*f.PriceMin *= 100
	}
	if f.PriceMax != nil {
		*f.PriceMax *= 100
	}
	if err := parseOptionalFloat64(q.Get("lat"), &f.Lat); err != nil {
		h.writeError(w, sharederrors.ErrInvalidInput("invalid lat"))
		return
	}
	if err := parseOptionalFloat64(q.Get("lon"), &f.Lon); err != nil {
		h.writeError(w, sharederrors.ErrInvalidInput("invalid lon"))
		return
	}
	if s := q.Get("location_ids"); s != "" {
		ids := strings.Split(s, ",")
		for i := range ids {
			ids[i] = strings.TrimSpace(ids[i])
		}
		f.LocationIDs = ids
	}
	if s := q.Get("category_ids"); s != "" {
		ids := strings.Split(s, ",")
		for i := range ids {
			ids[i] = strings.TrimSpace(ids[i])
		}
		f.CategoryIDs = ids
	}
	if s := q.Get("radius_km"); s != "" {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			h.writeError(w, sharederrors.ErrInvalidInput("invalid radius_km"))
			return
		}
		f.RadiusKm = v
	}
	if s := q.Get("page"); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil {
			h.writeError(w, sharederrors.ErrInvalidInput("invalid page"))
			return
		}
		f.Page = v
	}
	if s := q.Get("per_page"); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil {
			h.writeError(w, sharederrors.ErrInvalidInput("invalid per_page"))
			return
		}
		f.PerPage = v
	}

	// Category attribute filters: attr_<key>_min / attr_<key>_max for numbers,
	// attr_<key>_eq for exact string/boolean match. Unknown params are ignored
	// (the index rejects filters on non-filterable attrs, which is the desired
	// per-category behavior).
	for k, vs := range q {
		if !strings.HasPrefix(k, "attr_") {
			continue
		}
		if len(vs) == 0 {
			continue
		}
		key, op := splitAttrParam(k)
		if key == "" {
			continue
		}
		switch op {
		case "min":
			v, err := strconv.ParseFloat(vs[0], 64)
			if err != nil {
				h.writeError(w, sharederrors.ErrInvalidInput("invalid "+k))
				return
			}
			if f.AttrMin == nil {
				f.AttrMin = map[string]float64{}
			}
			f.AttrMin[key] = v
		case "max":
			v, err := strconv.ParseFloat(vs[0], 64)
			if err != nil {
				h.writeError(w, sharederrors.ErrInvalidInput("invalid "+k))
				return
			}
			if f.AttrMax == nil {
				f.AttrMax = map[string]float64{}
			}
			f.AttrMax[key] = v
		case "eq":
			if f.AttrEq == nil {
				f.AttrEq = map[string]string{}
			}
			f.AttrEq[key] = vs[0]
		}
	}

	hits, total, err := h.svc.Search(r.Context(), q.Get("q"), f)
	if err != nil {
		h.writeError(w, err)
		return
	}
	if hits == nil {
		hits = []map[string]any{}
	}
	_ = httphelper.EncodeJSON(w, map[string]any{"total": total, "hits": hits})
}

// splitAttrParam splits "attr_mileage_km_min" into ("mileage_km", "min") and
// "attr_fuel_eq" into ("fuel", "eq").
func splitAttrParam(k string) (string, string) {
	for _, op := range []string{"_min", "_max", "_eq"} {
		if rest, ok := strings.CutSuffix(k, op); ok && strings.HasPrefix(rest, "attr_") {
			return rest[len("attr_"):], op[1:]
		}
	}
	if rest, ok := strings.CutPrefix(k, "attr_"); ok {
		return rest, "eq"
	}
	return "", ""
}

// parseOptionalInt64 parses s into *out; an empty s leaves *out untouched
// (nil for pointer fields).
func parseOptionalInt64(s string, out **int64) error {
	if s == "" {
		return nil
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return err
	}
	*out = &v
	return nil
}

// parseOptionalFloat64 parses s into *out; an empty s leaves *out untouched
// (nil for pointer fields).
func parseOptionalFloat64(s string, out **float64) error {
	if s == "" {
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return err
	}
	*out = &v
	return nil
}

func (h *Handler) writeError(w http.ResponseWriter, err error) {
	var appErr *sharederrors.AppError
	if errors.As(err, &appErr) {
		httphelper.ErrorJSON(w, string(appErr.Code), appErr.Message, appErr.HTTPStatus())
		return
	}
	httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInternal), "internal", http.StatusInternalServerError)
}

// Recommendations handles GET /api/v1/recommendations?limit=&cursor= (optional
// JWT). Returns {items, next_cursor, pool} for infinite scroll. Anonymous
// requests get the trending pool (the home page is browsable without login);
// a valid token personalizes the stream from the user's view profile.
func (h *Handler) Recommendations(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	q := r.URL.Query()
	limit := 20
	if s := q.Get("limit"); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil || v < 1 {
			h.writeError(w, sharederrors.ErrInvalidInput("invalid limit"))
			return
		}
		limit = v
	}
	page, err := h.svc.Recommendations(r.Context(), userID, limit, q.Get("cursor"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	if page.Items == nil {
		page.Items = []map[string]any{}
	}
	_ = httphelper.EncodeJSON(w, page)
}

// Viewed handles GET /api/v1/me/viewed (JWT). Without ?full=1 it returns
// {views: [ids]}; with it, {items: [cards]} — the listing page's "Nedavno
// pregledano" row needs the card fields, and resolving them here is one bounded
// index query instead of one request per id from the browser.
func (h *Handler) Viewed(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.URL.Query().Get("full") == "1" {
		limit := 12
		if s := r.URL.Query().Get("limit"); s != "" {
			v, err := strconv.Atoi(s)
			if err != nil || v < 1 {
				h.writeError(w, sharederrors.ErrInvalidInput("invalid limit"))
				return
			}
			limit = v
		}
		items, err := h.svc.ViewedCards(r.Context(), userID, limit)
		if err != nil {
			h.writeError(w, err)
			return
		}
		if items == nil {
			items = []map[string]any{}
		}
		_ = httphelper.EncodeJSON(w, map[string]any{"items": items})
		return
	}
	ids, err := h.svc.Viewed(r.Context(), userID)
	if err != nil {
		h.writeError(w, err)
		return
	}
	if ids == nil {
		ids = []string{}
	}
	_ = httphelper.EncodeJSON(w, map[string]any{"views": ids})
}

// Similar handles GET /api/v1/search/similar?id=&limit= (public): the "Slični
// oglasi" row on a listing page. Fewer than SimilarRowMin hits is an empty
// list, and the page then renders no row at all — one card is a stray rather
// than a carousel.
func (h *Handler) Similar(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		h.writeError(w, sharederrors.ErrInvalidInput("id is required"))
		return
	}
	limit := 12
	if s := r.URL.Query().Get("limit"); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil || v < 1 {
			h.writeError(w, sharederrors.ErrInvalidInput("invalid limit"))
			return
		}
		limit = v
	}
	items, err := h.svc.Similar(r.Context(), id, limit)
	if err != nil {
		h.writeError(w, err)
		return
	}
	if len(items) < service.SimilarRowMin {
		items = []map[string]any{}
	}
	_ = httphelper.EncodeJSON(w, map[string]any{"items": items})
}

// savedSearchRequest is the body of POST /api/v1/me/saved-searches: the search
// the person had on screen, plus the name the UI generated for it.
type savedSearchRequest struct {
	Name    string        `json:"name"`
	Q       string        `json:"q"`
	Filters model.Filters `json:"filters"`
}

// savedSearchPatch is the body of PATCH: both fields optional, so pausing does
// not require sending the name back.
type savedSearchPatch struct {
	Name         *string `json:"name"`
	AlertsPaused *bool   `json:"alerts_paused"`
}

// SavedSearches handles GET/POST /api/v1/me/saved-searches (JWT).
func (h *Handler) SavedSearches(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	if h.personal == nil {
		h.writeError(w, sharederrors.ErrNotFound)
		return
	}
	switch r.Method {
	case http.MethodGet:
		list, err := h.personal.ListSavedSearches(r.Context(), userID)
		if err != nil {
			h.writeError(w, err)
			return
		}
		if list == nil {
			list = []model.SavedSearch{}
		}
		_ = httphelper.EncodeJSON(w, map[string]any{"searches": list})
	case http.MethodPost:
		var req savedSearchRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			h.writeError(w, sharederrors.ErrInvalidInput("invalid request body"))
			return
		}
		saved, err := h.personal.CreateSavedSearch(r.Context(), userID, req.Name, req.Q, req.Filters)
		if err != nil {
			h.writeError(w, err)
			return
		}
		_ = httphelper.EncodeJSONStatus(w, saved, http.StatusCreated)
	default:
		httphelper.MethodNotAllowed(w, http.MethodGet, http.MethodPost)
	}
}

// SavedSearch handles PATCH/DELETE /api/v1/me/saved-searches/{id} (JWT).
func (h *Handler) SavedSearch(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	if h.personal == nil {
		h.writeError(w, sharederrors.ErrNotFound)
		return
	}
	id := r.PathValue("id")
	if id == "" {
		h.writeError(w, sharederrors.ErrInvalidInput("missing id"))
		return
	}
	switch r.Method {
	case http.MethodPatch:
		var req savedSearchPatch
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			h.writeError(w, sharederrors.ErrInvalidInput("invalid request body"))
			return
		}
		updated, err := h.personal.UpdateSavedSearch(r.Context(), id, userID, req.Name, req.AlertsPaused)
		if err != nil {
			h.writeError(w, err)
			return
		}
		_ = httphelper.EncodeJSON(w, updated)
	case http.MethodDelete:
		ok, err := h.personal.DeleteSavedSearch(r.Context(), id, userID)
		if err != nil {
			h.writeError(w, err)
			return
		}
		if !ok {
			h.writeError(w, sharederrors.ErrNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		httphelper.MethodNotAllowed(w, http.MethodPatch, http.MethodDelete)
	}
}

// ForgetRecentSearch handles POST /api/v1/me/recent-searches/forget (JWT): one
// row's "×". The whole search travels in the body rather than a hash in the
// path, so the client never has to reproduce the server's fingerprint — it
// sends back exactly what it was given.
func (h *Handler) ForgetRecentSearch(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	if h.personal == nil {
		h.writeError(w, sharederrors.ErrNotFound)
		return
	}
	var req model.RecentSearch
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, sharederrors.ErrInvalidInput("invalid request body"))
		return
	}
	if err := h.personal.ForgetRecentSearch(r.Context(), userID, req.Q, req.Filters); err != nil {
		h.writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// RecentSearches handles GET/POST/DELETE /api/v1/me/recent-searches (JWT).
// Anonymous visitors never reach this: their list lives in localStorage.
func (h *Handler) RecentSearches(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	if h.personal == nil {
		h.writeError(w, sharederrors.ErrNotFound)
		return
	}
	switch r.Method {
	case http.MethodGet:
		list, err := h.personal.RecentSearches(r.Context(), userID)
		if err != nil {
			h.writeError(w, err)
			return
		}
		if list == nil {
			list = []model.RecentSearch{}
		}
		_ = httphelper.EncodeJSON(w, map[string]any{"searches": list})
	case http.MethodPost:
		var req model.RecentSearch
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			h.writeError(w, sharederrors.ErrInvalidInput("invalid request body"))
			return
		}
		if err := h.personal.RecordRecentSearch(r.Context(), userID, req); err != nil {
			h.writeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case http.MethodDelete:
		if err := h.personal.ClearRecentSearches(r.Context(), userID); err != nil {
			h.writeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		httphelper.MethodNotAllowed(w, http.MethodGet, http.MethodPost, http.MethodDelete)
	}
}
