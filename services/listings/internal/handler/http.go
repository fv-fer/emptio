// Package handler exposes the listings HTTP API.
package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/httphelper"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

// Service is the handler's view of the listings service.
type Service interface {
	Create(ctx context.Context, sellerID, title, description, condition string, priceCents int64, categoryID, locationID, street string, pin *model.Pin, attributes map[string]string, imageURLs []string) (*model.Listing, error)
	Get(ctx context.Context, id string) (*model.Listing, error)
	List(ctx context.Context, locationID, categoryID string) ([]model.Listing, error)
	Update(ctx context.Context, userID, id, title, description, condition string, priceCents int64, categoryID, locationID, street string, pin *model.Pin, attributes map[string]string, imageURLs []string) (*model.Listing, error)
	SetStatus(ctx context.Context, userID, id, status string) (*model.Listing, error)
	Report(ctx context.Context, userID, listingID, reason string) (*model.Report, error)
	View(ctx context.Context, userID, listingID string) error
	ListMine(ctx context.Context, sellerID string) ([]model.Listing, error)
	ListCategories(ctx context.Context) ([]model.Category, error)
	CategoryAttributes(ctx context.Context, categoryID string) ([]model.AttributeDef, error)
	CategoryManufacturers(ctx context.Context, categoryID string) ([]model.Manufacturer, error)
	ManufacturerModels(ctx context.Context, categoryID string, manufacturerID int64) ([]model.VehicleModel, error)
	ModelEngines(ctx context.Context, modelID int64) ([]model.VehicleEngine, error)
	ListCities(ctx context.Context) ([]model.Location, error)
	ListCounties(ctx context.Context) ([]model.Location, error)
	ListNeighbourhoods(ctx context.Context, parentID string) ([]model.Location, error)
	Streets(ctx context.Context, locationID, q string, limit int) ([]model.Street, error)
}

type Handler struct {
	svc Service
}

func New(svc Service) *Handler {
	return &Handler{svc: svc}
}

type listingBody struct {
	Title       string            `json:"title"`
	Description string            `json:"description"`
	Condition   string            `json:"condition"`
	PriceCents  int64             `json:"price_cents"`
	CategoryID  string            `json:"category_id"`
	LocationID  string            `json:"location_id"`
	Street      string            `json:"street"`
	Attributes  map[string]string `json:"attributes"`
	ImageURLs   []string          `json:"image_urls"`
	// Optional seller-placed point (docs/plans/listing-pins.md). Absent or null
	// on both coordinates = no pin: the listing's marker falls back to the
	// deterministic spread around its location centroid.
	PinLat    *float64 `json:"pin_lat"`
	PinLon    *float64 `json:"pin_lon"`
	PinSource string   `json:"pin_source"`
}

// pin builds the optional point from the request body. Both coordinates must
// arrive together: a half-sent pin is rejected rather than defaulting the missing
// half to 0, which would plot the listing in the Atlantic.
func (b listingBody) pin() (*model.Pin, error) {
	if b.PinLat == nil && b.PinLon == nil {
		return nil, nil
	}
	if b.PinLat == nil || b.PinLon == nil {
		return nil, sharederrors.ErrInvalidInput("pin_lat and pin_lon must be sent together")
	}
	source := b.PinSource
	if source == "" {
		// A point chosen on the map is the seller's own; the street-level source
		// is set by clients that accepted a suggestion from the street table.
		source = model.PinSourceSeller
	}
	return &model.Pin{Lat: *b.PinLat, Lon: *b.PinLon, Source: source}, nil
}

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	var b listingBody
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		httphelper.ErrorJSON(w, "invalid_input", "invalid request body", http.StatusBadRequest)
		return
	}
	pin, err := b.pin()
	if err != nil {
		h.writeError(w, err)
		return
	}
	l, err := h.svc.Create(r.Context(), userID, b.Title, b.Description, b.Condition, b.PriceCents, b.CategoryID, b.LocationID, b.Street, pin, b.Attributes, b.ImageURLs)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSONStatus(w, l, http.StatusCreated)
}

func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	l, err := h.svc.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, l)
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, err := h.svc.List(r.Context(), q.Get("location_id"), q.Get("category_id"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	if list == nil {
		list = []model.Listing{}
	}
	_ = httphelper.EncodeJSON(w, list)
}

func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	var b listingBody
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		httphelper.ErrorJSON(w, "invalid_input", "invalid request body", http.StatusBadRequest)
		return
	}
	pin, err := b.pin()
	if err != nil {
		h.writeError(w, err)
		return
	}
	l, err := h.svc.Update(r.Context(), userID, r.PathValue("id"), b.Title, b.Description, b.Condition, b.PriceCents, b.CategoryID, b.LocationID, b.Street, pin, b.Attributes, b.ImageURLs)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, l)
}

func (h *Handler) SetStatus(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	var b struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		httphelper.ErrorJSON(w, "invalid_input", "invalid request body", http.StatusBadRequest)
		return
	}
	l, err := h.svc.SetStatus(r.Context(), userID, r.PathValue("id"), b.Status)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, l)
}

// Report handles POST /api/v1/listings/{id}/reports (JWT, any logged-in
// user). One report per user per listing; duplicate → 409; unknown listing →
// 404; unknown reason → 400.
func (h *Handler) Report(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	var b struct {
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		httphelper.ErrorJSON(w, "invalid_input", "invalid request body", http.StatusBadRequest)
		return
	}
	rep, err := h.svc.Report(r.Context(), userID, r.PathValue("id"), b.Reason)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSONStatus(w, rep, http.StatusCreated)
}

// View handles POST /api/v1/listings/{id}/view (JWT). Records the view via a
// user.viewed event; returns 204 with no body.
func (h *Handler) View(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	if err := h.svc.View(r.Context(), userID, r.PathValue("id")); err != nil {
		h.writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Mine handles GET /api/v1/me/listings (JWT): the caller's own listings
// (every status, newest first) with their unique-view counters.
func (h *Handler) Mine(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	list, err := h.svc.ListMine(r.Context(), userID)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, list)
}

// ListCategories is a public taxonomy endpoint.
func (h *Handler) ListCategories(w http.ResponseWriter, r *http.Request) {
	cats, err := h.svc.ListCategories(r.Context())
	if err != nil {
		h.writeError(w, err)
		return
	}
	if cats == nil {
		cats = []model.Category{}
	}
	_ = httphelper.EncodeJSON(w, map[string][]model.Category{"categories": cats})
}

// CategoryAttributes is a public taxonomy endpoint returning the resolved
// (inherited) attribute schema for one category.
func (h *Handler) CategoryAttributes(w http.ResponseWriter, r *http.Request) {
	defs, err := h.svc.CategoryAttributes(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, map[string][]model.AttributeDef{"attributes": defs})
}

// CategoryManufacturers is a public vehicle-catalog endpoint: the
// manufacturers offered for one category (via category_manufacturers).
// Unknown categories → 404; known categories without a mapping → empty list.
func (h *Handler) CategoryManufacturers(w http.ResponseWriter, r *http.Request) {
	ms, err := h.svc.CategoryManufacturers(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, map[string][]model.Manufacturer{"manufacturers": ms})
}

// ManufacturerModels is a public vehicle-catalog endpoint: the models of one
// manufacturer inside one category (GET
// /api/v1/categories/{categoryId}/manufacturers/{manufacturerId}/models). A
// manufacturer can span several categories, so the category is part of the
// route. Unknown categories/manufacturers → 404.
func (h *Handler) ManufacturerModels(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("manufacturerId"), 10, 64)
	if err != nil {
		httphelper.ErrorJSON(w, "invalid_input", "manufacturer id must be an integer", http.StatusBadRequest)
		return
	}
	ms, err := h.svc.ManufacturerModels(r.Context(), r.PathValue("categoryId"), id)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, map[string][]model.VehicleModel{"models": ms})
}

// ModelEngines is a public vehicle-catalog endpoint: the engine variants of
// one model. Unknown models → 404.
func (h *Handler) ModelEngines(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httphelper.ErrorJSON(w, "invalid_input", "model id must be an integer", http.StatusBadRequest)
		return
	}
	es, err := h.svc.ModelEngines(r.Context(), id)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, map[string][]model.VehicleEngine{"engines": es})
}

// ListCounties is a public taxonomy endpoint (first level of the location
// drill: county → city → neighbourhood).
func (h *Handler) ListCounties(w http.ResponseWriter, r *http.Request) {
	counties, err := h.svc.ListCounties(r.Context())
	if err != nil {
		h.writeError(w, err)
		return
	}
	if counties == nil {
		counties = []model.Location{}
	}
	_ = httphelper.EncodeJSON(w, map[string][]model.Location{"counties": counties})
}

// ListCities is a public taxonomy endpoint (top-level locations).
func (h *Handler) ListCities(w http.ResponseWriter, r *http.Request) {
	cities, err := h.svc.ListCities(r.Context())
	if err != nil {
		h.writeError(w, err)
		return
	}
	if cities == nil {
		cities = []model.Location{}
	}
	_ = httphelper.EncodeJSON(w, map[string][]model.Location{"cities": cities})
}

// ListNeighbourhoods is a public taxonomy endpoint; unknown locations yield 404.
func (h *Handler) ListNeighbourhoods(w http.ResponseWriter, r *http.Request) {
	ns, err := h.svc.ListNeighbourhoods(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	if ns == nil {
		ns = []model.Location{}
	}
	_ = httphelper.EncodeJSON(w, map[string][]model.Location{"neighbourhoods": ns})
}

// Streets suggests street names for the sell page's autocomplete, scoped to the
// location in the path (?q= is the typed prefix, ?limit= caps the list).
func (h *Handler) Streets(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 8
	if raw := q.Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			limit = n
		}
	}
	streets, err := h.svc.Streets(r.Context(), r.PathValue("id"), q.Get("q"), limit)
	if err != nil {
		h.writeError(w, err)
		return
	}
	if streets == nil {
		streets = []model.Street{}
	}
	_ = httphelper.EncodeJSON(w, map[string][]model.Street{"streets": streets})
}

func (h *Handler) writeError(w http.ResponseWriter, err error) {
	var appErr *sharederrors.AppError
	if errors.As(err, &appErr) {
		httphelper.ErrorJSON(w, string(appErr.Code), appErr.Message, appErr.HTTPStatus())
		return
	}
	httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInternal), "internal", http.StatusInternalServerError)
}
