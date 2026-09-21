// Package handler exposes the listings HTTP API.
package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/httphelper"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

// Service is the handler's view of the listings service.
type Service interface {
	Create(ctx context.Context, sellerID, title, description, condition string, priceCents int64, categoryID, locationID, street string, pin *model.Pin, attributes map[string]string, imageURLs []string, durationDays *int) (*model.Listing, error)
	Get(ctx context.Context, viewerID, id string) (*model.Listing, error)
	List(ctx context.Context, q model.BrowseQuery) ([]model.Listing, error)
	Edit(ctx context.Context, userID, id string, e model.EditRequest) (*model.Listing, error)
	SetStatus(ctx context.Context, userID, id, status string, days *int) (*model.Listing, error)
	Renew(ctx context.Context, userID, id string, durationDays *int) (*model.Listing, error)
	Sale(ctx context.Context, sellerID, listingID, buyerID string) (*model.Listing, error)
	ConfirmSale(ctx context.Context, buyerID, listingID string) (*model.Listing, error)
	MySales(ctx context.Context, sellerID string, since time.Time) ([]model.ConfirmedSale, error)
	RemovalQuota(ctx context.Context, sellerID string) (*model.RemovalQuota, error)
	Moderate(ctx context.Context, id, action, reason string) (*model.Listing, error)
	Durations() []model.DurationOption
	ReservationOptions() []model.ReservationOption
	ReservationState(ctx context.Context, viewerID, listingID string) (*model.ReservationState, error)
	ReservationInbox(ctx context.Context, sellerID, listingID string) (*model.ReservationInbox, error)
	RequestReservation(ctx context.Context, buyerID, listingID string, days int) (*model.Reservation, error)
	AcceptReservation(ctx context.Context, sellerID, listingID, reservationID string) (*model.Reservation, error)
	DeclineReservation(ctx context.Context, sellerID, listingID, reservationID string) (*model.Reservation, error)
	WithdrawReservation(ctx context.Context, userID, listingID, reservationID string) (*model.Reservation, error)
	SaveListing(ctx context.Context, userID, listingID string) error
	UnsaveListing(ctx context.Context, userID, listingID string) error
	SavedListings(ctx context.Context, userID string, limit int, cursor string) (*model.SavedPage, error)
	SavedIDs(ctx context.Context, userID string, listingIDs []string) ([]model.SavedID, error)
	SaveCounts(ctx context.Context, listingIDs []string) ([]model.SaveCount, error)
	Report(ctx context.Context, userID, listingID, reason, note string) (*model.Report, error)
	ReportedBy(ctx context.Context, userID, listingID string) (bool, error)
	Reports(ctx context.Context, listingID string) ([]model.Report, error)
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
	// DurationDays is the tier from GET /api/v1/listings/durations: 30, 60, 90
	// or 0 for unlimited. Absent means the default (30 days), which is why it
	// is a pointer: an explicit 0 is a real choice, not a missing key.
	DurationDays *int `json:"duration_days"`
}

// patchBody is a TRUE partial update: every field is a pointer, so absent and
// zero are different things. A published listing only accepts price_cents and
// description (D5) — the rest are here so that re-sending one with its stored
// value is a recognised no-op rather than an unknown key.
type patchBody struct {
	Title        *string            `json:"title"`
	Description  *string            `json:"description"`
	Condition    *string            `json:"condition"`
	PriceCents   *int64             `json:"price_cents"`
	CategoryID   *string            `json:"category_id"`
	LocationID   *string            `json:"location_id"`
	Street       *string            `json:"street"`
	Attributes   *map[string]string `json:"attributes"`
	ImageURLs    *[]string          `json:"image_urls"`
	PinLat       *float64           `json:"pin_lat"`
	PinLon       *float64           `json:"pin_lon"`
	PinSource    *string            `json:"pin_source"`
	DurationDays *int               `json:"duration_days"`
}

func (b patchBody) edit() model.EditRequest {
	return model.EditRequest{
		Title: b.Title, Description: b.Description, Condition: b.Condition, PriceCents: b.PriceCents,
		CategoryID: b.CategoryID, LocationID: b.LocationID, Street: b.Street, Attributes: b.Attributes,
		ImageURLs: b.ImageURLs, PinLat: b.PinLat, PinLon: b.PinLon, PinSource: b.PinSource,
		DurationDays: b.DurationDays,
	}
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
	l, err := h.svc.Create(r.Context(), userID, b.Title, b.Description, b.Condition, b.PriceCents, b.CategoryID, b.LocationID, b.Street, pin, b.Attributes, b.ImageURLs, b.DurationDays)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSONStatus(w, l, http.StatusCreated)
}

// Get is public, but registered behind optional auth so the service can tell
// whether the reader is the listing's own seller — a removed listing shows its
// content to nobody else.
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	l, err := h.svc.Get(r.Context(), sharedauth.UserIDFromContext(r.Context()), r.PathValue("id"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, l)
}

// List is the public browse read: only the advertised listings (active, and
// sold inside its grace window), newest first. ?limit= caps the page and
// ?cursor_created_at=&cursor_id= walk to the next one (keyset paging, so the
// cost of page 500 is the cost of page 1).
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	bq := model.BrowseQuery{
		LocationID: q.Get("location_id"),
		CategoryID: q.Get("category_id"),
		// ?seller_id= is what a seller's public page reads: the same advertised
		// listings anybody sees, narrowed to one person.
		SellerID: q.Get("seller_id"),
		Now:      time.Now(),
	}
	if raw := q.Get("ids"); raw != "" {
		// Bounded on purpose: this is a public endpoint, and "give me these
		// twenty" is a row on a listing page, not a way to walk the catalogue.
		ids := []string{}
		for _, id := range strings.Split(raw, ",") {
			if id = strings.TrimSpace(id); id != "" {
				ids = append(ids, id)
			}
		}
		if len(ids) > maxIDLookup {
			httphelper.ErrorJSON(w, "invalid_input",
				fmt.Sprintf("at most %d ids per request", maxIDLookup), http.StatusBadRequest)
			return
		}
		bq.IDs = ids
		// The response order of an IN list is the database's; the caller asked
		// for specific ids (a view history, in order), so keep its order here
		// rather than making every caller re-sort.
		if bq.Limit < len(ids) {
			bq.Limit = len(ids)
		}
	}
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			httphelper.ErrorJSON(w, "invalid_input", "limit must be a positive integer", http.StatusBadRequest)
			return
		}
		bq.Limit = n
	}
	if raw := q.Get("cursor_created_at"); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			httphelper.ErrorJSON(w, "invalid_input", "cursor_created_at must be an RFC3339 timestamp", http.StatusBadRequest)
			return
		}
		bq.BeforeCreatedAt = &t
		bq.BeforeID = q.Get("cursor_id")
	}
	list, err := h.svc.List(r.Context(), bq)
	if err != nil {
		h.writeError(w, err)
		return
	}
	if list == nil {
		list = []model.Listing{}
	}
	if len(bq.IDs) > 0 {
		list = orderByIDs(list, bq.IDs)
	}
	_ = httphelper.EncodeJSON(w, list)
}

// maxIDLookup bounds ?ids= — one row of cards, not a catalogue walk.
const maxIDLookup = 20

// orderByIDs returns the listings in the order the ids were given, leaving out
// the ones that are gone (removed, or not visible to this viewer).
func orderByIDs(list []model.Listing, ids []string) []model.Listing {
	byID := make(map[string]model.Listing, len(list))
	for _, l := range list {
		byID[l.ID] = l
	}
	out := make([]model.Listing, 0, len(list))
	for _, id := range ids {
		if l, ok := byID[id]; ok {
			out = append(out, l)
		}
	}
	return out
}

// Update handles PATCH /api/v1/listings/{id}: a partial edit that a published
// listing only accepts for price_cents and description (D5). Anything else it
// tries to change is a 409 carrying the sentence the UI shows; an identical
// value is a no-op, so a retry is safe.
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	var b patchBody
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		httphelper.ErrorJSON(w, "invalid_input", "invalid request body", http.StatusBadRequest)
		return
	}
	l, err := h.svc.Edit(r.Context(), userID, r.PathValue("id"), b.edit())
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, l)
}

// SetStatus handles the seller's own state changes: sold, paused (with the
// holiday length), active (an early return) and removed. `expired` and
// `suspended` are rejected here for everyone — see the service.
func (h *Handler) SetStatus(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	var b struct {
		Status string `json:"status"`
		Days   *int   `json:"days"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		httphelper.ErrorJSON(w, "invalid_input", "invalid request body", http.StatusBadRequest)
		return
	}
	l, err := h.svc.SetStatus(r.Context(), userID, r.PathValue("id"), b.Status, b.Days)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, l)
}

// Renew handles POST /api/v1/listings/{id}/renew — "Objavi ponovno" for an
// expired listing, with a fresh duration (the listing's own tier when the body
// does not ask for another one).
func (h *Handler) Renew(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	var b struct {
		DurationDays *int `json:"duration_days"`
	}
	// An empty body is valid here: republishing with the same duration is the
	// common case, so a body-less POST must not be a 400.
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&b)
	}
	l, err := h.svc.Renew(r.Context(), userID, r.PathValue("id"), b.DurationDays)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, l)
}

// Moderate handles PATCH /api/v1/listings/{id}/moderation — the one route in
// the product a seller cannot call. It is mounted behind adminMiddleware inside
// this service as well as at the gateway, because the service port is reachable
// on the host network and "the gateway checks it" is not a security boundary
// (D7b).
func (h *Handler) Moderate(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Action string `json:"action"`
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		httphelper.ErrorJSON(w, "invalid_input", "invalid request body", http.StatusBadRequest)
		return
	}
	l, err := h.svc.Moderate(r.Context(), r.PathValue("id"), b.Action, b.Reason)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, l)
}

// Sale handles POST /api/v1/listings/{id}/sale — the seller marks the listing
// sold and, optionally, names the buyer they picked from the people who
// messaged them. An absent/empty buyer_id means "sold to somebody else", which
// is a first-class answer: plenty of sales happen over the phone.
func (h *Handler) Sale(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	var b struct {
		BuyerID string `json:"buyer_id"`
	}
	// An empty body is the "somebody else" case, so decoding may fail without
	// being an error.
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&b)
	}
	l, err := h.svc.Sale(r.Context(), userID, r.PathValue("id"), b.BuyerID)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, l)
}

// ConfirmSale handles POST /api/v1/listings/{id}/confirm-sale: the buyer the
// seller named confirms in the chat that the transaction happened. This is the
// only thing that earns a verified sale; anybody who is not the named buyer gets
// 403 (the listing is public, so a 404 would be theatre).
func (h *Handler) ConfirmSale(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	l, err := h.svc.ConfirmSale(r.Context(), userID, r.PathValue("id"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, l)
}

// MySales handles GET /api/v1/me/sales?since=<RFC3339>: the caller's confirmed
// sales newer than `since`, which is what the account page polls to pop the
// confetti when a buyer confirms.
func (h *Handler) MySales(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	var since time.Time
	if raw := r.URL.Query().Get("since"); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			httphelper.ErrorJSON(w, "invalid_input", "since must be an RFC3339 timestamp", http.StatusBadRequest)
			return
		}
		since = t
	}
	sales, err := h.svc.MySales(r.Context(), userID, since)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, map[string][]model.ConfirmedSale{"sales": sales})
}

// RemovalQuota handles GET /api/v1/me/removal-quota: how many take-downs the
// caller has left this month. The interface shows it beside the remove button,
// so the five-per-month rule is visible instead of a surprise conflict.
func (h *Handler) RemovalQuota(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	q, err := h.svc.RemovalQuota(r.Context(), userID)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, q)
}

// Durations is the public list of duration tiers the API accepts, so the sell
// page renders the server's answer instead of hard-coding its own.
func (h *Handler) Durations(w http.ResponseWriter, r *http.Request) {
	_ = httphelper.EncodeJSON(w, map[string][]model.DurationOption{"durations": h.svc.Durations()})
}

// ReservationOptions is the public list of hold lengths, for the same reason:
// the day picker shows what the server accepts, and the price it will show
// ("Besplatno" today) comes from the same field the paid tier will fill.
func (h *Handler) ReservationOptions(w http.ResponseWriter, r *http.Request) {
	_ = httphelper.EncodeJSON(w, map[string][]model.ReservationOption{"options": h.svc.ReservationOptions()})
}

// Reservation handles GET /api/v1/listings/{id}/reservation: the listing's
// hold as the CALLER sees it. It sits behind optional auth because the answer
// has a viewer-shaped part (`mine`, `my_request`) and the listing page is a
// server component that carries no token — the same reason MyReport exists.
func (h *Handler) Reservation(w http.ResponseWriter, r *http.Request) {
	st, err := h.svc.ReservationState(r.Context(), sharedauth.UserIDFromContext(r.Context()), r.PathValue("id"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, st)
}

// Reservations handles GET /api/v1/listings/{id}/reservations — the seller's
// inbox: the hold that is running and the requests waiting for an answer.
func (h *Handler) Reservations(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	inbox, err := h.svc.ReservationInbox(r.Context(), userID, r.PathValue("id"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, inbox)
}

// RequestReservation handles POST /api/v1/listings/{id}/reservations: a buyer
// asking the seller to hold the listing for 1, 2 or 3 days.
func (h *Handler) RequestReservation(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	var b struct {
		Days int `json:"days"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		httphelper.ErrorJSON(w, "invalid_input", "invalid request body", http.StatusBadRequest)
		return
	}
	res, err := h.svc.RequestReservation(r.Context(), userID, r.PathValue("id"), b.Days)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSONStatus(w, res, http.StatusCreated)
}

// AcceptReservation handles POST …/reservations/{rid}/accept — the seller saying
// yes, which is what starts the clock.
func (h *Handler) AcceptReservation(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	res, err := h.svc.AcceptReservation(r.Context(), userID, r.PathValue("id"), r.PathValue("rid"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, res)
}

// DeclineReservation handles POST …/reservations/{rid}/decline — the seller's
// no on one request. Nothing was frozen, so nothing has to be unfrozen.
func (h *Handler) DeclineReservation(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	res, err := h.svc.DeclineReservation(r.Context(), userID, r.PathValue("id"), r.PathValue("rid"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, res)
}

// WithdrawReservation handles DELETE …/reservations/{rid}: the buyer taking an
// unanswered request back, or the seller ending a hold they granted.
func (h *Handler) WithdrawReservation(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	res, err := h.svc.WithdrawReservation(r.Context(), userID, r.PathValue("id"), r.PathValue("rid"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, res)
}

// SaveListing handles PUT /api/v1/me/saved-listings/{listingId}: 204, no body,
// idempotent. The heart is optimistic, so pressing it twice must not look like a
// failure — and a listing that does not exist is a 404 rather than a bookmark to
// nothing.
func (h *Handler) SaveListing(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	if err := h.svc.SaveListing(r.Context(), userID, r.PathValue("listingId")); err != nil {
		h.writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// UnsaveListing handles DELETE /api/v1/me/saved-listings/{listingId}. Also 204
// and also idempotent: removing a bookmark that is not there is the state the
// caller asked for.
func (h *Handler) UnsaveListing(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	if err := h.svc.UnsaveListing(r.Context(), userID, r.PathValue("listingId")); err != nil {
		h.writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SavedListings handles GET /api/v1/me/saved-listings: the caller's own
// bookmarks, most recently saved first, one page at a time (?limit= and the
// opaque ?cursor= the previous page returned).
func (h *Handler) SavedListings(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	q := r.URL.Query()
	limit := 0
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			httphelper.ErrorJSON(w, "invalid_input", "limit must be a positive integer", http.StatusBadRequest)
			return
		}
		limit = n
	}
	page, err := h.svc.SavedListings(r.Context(), userID, limit, q.Get("cursor"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, page)
}

// SavedIDs handles GET /api/v1/me/saved-listings/ids?ids=a,b,c: which of these
// listings the caller has saved, and in what state each of them is. It is one
// small request for a grid of forty cards, which is why it carries no card
// fields.
func (h *Handler) SavedIDs(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	var ids []string
	if raw := r.URL.Query().Get("ids"); raw != "" {
		for _, id := range strings.Split(raw, ",") {
			if id = strings.TrimSpace(id); id != "" {
				ids = append(ids, id)
			}
		}
	}
	saved, err := h.svc.SavedIDs(r.Context(), userID, ids)
	if err != nil {
		h.writeError(w, err)
		return
	}
	if saved == nil {
		saved = []model.SavedID{}
	}
	_ = httphelper.EncodeJSON(w, map[string][]model.SavedID{"ids": saved})
}

// SaveCounts handles GET /api/v1/listings/save-counts?ids=a,b,c: how many people
// have saved each of these listings.
//
// It is the saved-listing feature's only PUBLIC read, and the difference is the
// whole point: SavedIDs above answers for the CALLER (their own bookmarks, behind
// auth), this one answers for the LISTING — the same number for every reader,
// which is what lets a grid of cards show how wanted an ad is without anyone
// learning who wants it.
func (h *Handler) SaveCounts(w http.ResponseWriter, r *http.Request) {
	var ids []string
	if raw := r.URL.Query().Get("ids"); raw != "" {
		for _, id := range strings.Split(raw, ",") {
			if id = strings.TrimSpace(id); id != "" {
				ids = append(ids, id)
			}
		}
	}
	counts, err := h.svc.SaveCounts(r.Context(), ids)
	if err != nil {
		h.writeError(w, err)
		return
	}
	if counts == nil {
		counts = []model.SaveCount{}
	}
	_ = httphelper.EncodeJSON(w, map[string][]model.SaveCount{"counts": counts})
}

// Report handles POST /api/v1/listings/{id}/reports (JWT, any logged-in
// user). One report per user per listing; duplicate → 409; unknown listing →
// 404; unknown reason → 400; your own listing → 400. `note` is optional.
func (h *Handler) Report(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	var b struct {
		Reason string `json:"reason"`
		Note   string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		httphelper.ErrorJSON(w, "invalid_input", "invalid request body", http.StatusBadRequest)
		return
	}
	rep, err := h.svc.Report(r.Context(), userID, r.PathValue("id"), b.Reason, b.Note)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSONStatus(w, rep, http.StatusCreated)
}

// MyReport handles GET /api/v1/listings/{id}/report (JWT): has THIS caller
// already reported this listing? It is what the page reads to render
// "Prijavljeno" instead of a button whose only possible answer is 409, and it is
// deliberately its own route — the listing read is a server-side call with no
// viewer token, so a flag there could never reach the browser.
func (h *Handler) MyReport(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	reported, err := h.svc.ReportedBy(r.Context(), userID, r.PathValue("id"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, map[string]bool{"reported": reported})
}

// Reports handles GET /api/v1/listings/{id}/reports (JWT + ADMIN at the route,
// see cmd/main.go). It is the moderator's read: the reasons people gave, in
// their own words, newest first. A report outlives its listing on purpose —
// deleting the ad must not delete the evidence.
func (h *Handler) Reports(w http.ResponseWriter, r *http.Request) {
	reports, err := h.svc.Reports(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, reports)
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
