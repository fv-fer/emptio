// Package handler exposes the notification service's HTTP surface: the two
// personal endpoints (preferences, devices), the public one-click unsubscribe
// page, and the internal escape hatch.
package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/httphelper"
	"github.com/fv-fer/emptio/services/notification-service/internal/model"
	"github.com/fv-fer/emptio/services/notification-service/internal/templates"
)

// Service is the handler's view of the service.
type Service interface {
	Process(ctx context.Context, req model.Request) error
	Prefs(ctx context.Context, userID string) ([]model.Pref, error)
	SetPref(ctx context.Context, userID, kind, channel string, enabled bool) error
	Devices(ctx context.Context, userID string) ([]model.Device, error)
	RegisterDevice(ctx context.Context, userID, token, platform string) error
	RemoveDevice(ctx context.Context, userID, token string) (bool, error)
	Unsubscribe(ctx context.Context, token string) (string, bool, error)
}

// Handler serves the notification API.
type Handler struct {
	svc  Service
	meta Meta
}

// Meta is how the service introduces itself on a page it serves: the name it is
// signed with, and where the site lives.
//
// SiteURL is here — rather than being read from the request — because the page
// is served by the API while the routes it links back to belong to the web app.
// A relative "/account" would resolve against the API's origin, where nothing
// answers it, and the reader who just turned their alerts off would land on a
// 404 on the way to turning them back on.
type Meta struct {
	Brand   string
	SiteURL string
}

// New builds the handler.
func New(svc Service, meta Meta) *Handler {
	return &Handler{svc: svc, meta: meta}
}

// prefsResponse is the list shape: the UI replaces its state with it.
type prefsResponse struct {
	Prefs []model.Pref `json:"prefs"`
}

// Prefs handles GET /api/v1/me/notification-prefs (JWT).
func (h *Handler) Prefs(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	prefs, err := h.svc.Prefs(r.Context(), userID)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, prefsResponse{Prefs: emptyIfNil(prefs)})
}

// emptyIfNil keeps a list response an array: `"prefs": null` makes every client
// write a null check for a case that means exactly the same thing as [].
func emptyIfNil(prefs []model.Pref) []model.Pref {
	if prefs == nil {
		return []model.Pref{}
	}
	return prefs
}

// prefsRequest is one switch. Only search_alert and marketing can be turned
// off: transactional letters have no switch, because they are the only way to
// confirm an address or set a password.
type prefsRequest struct {
	Kind    string `json:"kind"`
	Channel string `json:"channel"`
	Enabled *bool  `json:"enabled"`
}

// SetPrefs handles PUT /api/v1/me/notification-prefs (JWT).
func (h *Handler) SetPrefs(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	var req prefsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, sharederrors.ErrInvalidInput("invalid request body"))
		return
	}
	if req.Enabled == nil {
		h.writeError(w, sharederrors.ErrInvalidInput("enabled is required"))
		return
	}
	if req.Kind == model.KindAuth {
		h.writeError(w, sharederrors.ErrInvalidInput("transactional e-mail cannot be turned off"))
		return
	}
	if !knownKind(req.Kind) {
		h.writeError(w, sharederrors.ErrInvalidInput("unknown kind"))
		return
	}
	if !knownChannel(req.Channel) {
		h.writeError(w, sharederrors.ErrInvalidInput("unknown channel"))
		return
	}
	if err := h.svc.SetPref(r.Context(), userID, req.Kind, req.Channel, *req.Enabled); err != nil {
		h.writeError(w, err)
		return
	}
	prefs, err := h.svc.Prefs(r.Context(), userID)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, prefsResponse{Prefs: emptyIfNil(prefs)})
}

// deviceRequest is a push token registration.
type deviceRequest struct {
	Token    string `json:"token"`
	Platform string `json:"platform"`
}

// RegisterDevice handles POST /api/v1/me/devices (JWT).
func (h *Handler) RegisterDevice(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	var req deviceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, sharederrors.ErrInvalidInput("invalid request body"))
		return
	}
	req.Token = strings.TrimSpace(req.Token)
	if req.Token == "" || len(req.Token) > 512 {
		h.writeError(w, sharederrors.ErrInvalidInput("token is required"))
		return
	}
	req.Platform = strings.ToLower(strings.TrimSpace(req.Platform))
	if req.Platform != "ios" && req.Platform != "android" {
		h.writeError(w, sharederrors.ErrInvalidInput("platform must be ios or android"))
		return
	}
	if err := h.svc.RegisterDevice(r.Context(), userID, req.Token, req.Platform); err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSONStatus(w, map[string]string{
		"token": req.Token, "platform": req.Platform,
	}, http.StatusCreated)
}

// Devices handles GET /api/v1/me/devices (JWT): what this account has
// registered, so a sign-out or a settings screen knows what it is talking
// about. The tokens themselves are not secret to their owner.
func (h *Handler) Devices(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	devices, err := h.svc.Devices(r.Context(), userID)
	if err != nil {
		h.writeError(w, err)
		return
	}
	for i := range devices {
		devices[i].UserID = ""
	}
	_ = httphelper.EncodeJSON(w, map[string]any{"devices": devices})
}

// RemoveDevice handles DELETE /api/v1/me/devices/{token} (JWT). The path is
// used rather than a body because a DELETE with a body is a thing proxies
// disagree about.
func (h *Handler) RemoveDevice(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	token := r.PathValue("token")
	if token == "" {
		h.writeError(w, sharederrors.ErrInvalidInput("missing token"))
		return
	}
	ok, err := h.svc.RemoveDevice(r.Context(), userID, token)
	if err != nil {
		h.writeError(w, err)
		return
	}
	if !ok {
		h.writeError(w, sharederrors.ErrNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Unsubscribe handles GET/POST /api/v1/notifications/unsubscribe?token= — the
// public one-click route from the List-Unsubscribe header. It renders a page
// rather than JSON: the reader is a person who clicked a link in their inbox.
//
// The handler chooses an OUTCOME and the file in internal/templates/pages says
// what it means — including which of them reads as a success. Nothing here is a
// sentence, which is the rule the letters already follow (see templates.Data).
func (h *Handler) Unsubscribe(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if token == "" {
		h.renderUnsubscribe(w, http.StatusBadRequest, templates.OutcomeInvalid)
		return
	}
	kind, ok, err := h.svc.Unsubscribe(r.Context(), token)
	if err != nil {
		h.renderUnsubscribe(w, http.StatusInternalServerError, templates.OutcomeFailed)
		return
	}
	if !ok {
		h.renderUnsubscribe(w, http.StatusBadRequest, templates.OutcomeExpired)
		return
	}
	// Which switch was flipped is the file's business; the code only knows that
	// an alert link turns alerts off and anything else turns the letters off.
	outcome := templates.OutcomeOffAll
	if kind == model.KindSearchAlert {
		outcome = templates.OutcomeOffAlerts
	}
	h.renderUnsubscribe(w, http.StatusOK, outcome)
}

func (h *Handler) renderUnsubscribe(w http.ResponseWriter, status int, outcome templates.Outcome) {
	page, err := templates.Page(templates.UnsubscribePage, templates.PageData{
		Brand:      h.meta.Brand,
		AccountURL: strings.TrimSuffix(h.meta.SiteURL, "/") + "/account",
		Outcome:    outcome,
	})
	if err != nil {
		// A page that cannot be rendered is a 500, not half a page: the reader
		// can act on neither, and a blank tab is the one answer worth ruling
		// out. It cannot happen without a missing file — a test renders every
		// outcome — but it is one line to make impossible.
		h.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(page))
}

// internalRequest is the synchronous escape hatch's body. It exists so that
// "we need it synchronously" does not become "we add a second mailer"; it is
// reachable only from inside the compose network (the gateway does not route
// /internal).
type internalRequest struct {
	UserID    string            `json:"user_id"`
	Channel   string            `json:"channel"`
	Template  string            `json:"template"`
	To        string            `json:"to"`
	Data      map[string]string `json:"data"`
	DedupeKey string            `json:"dedupe_key"`
	NotBefore int64             `json:"not_before"`
}

// InternalNotify handles POST /internal/notify.
func (h *Handler) InternalNotify(w http.ResponseWriter, r *http.Request) {
	var req internalRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, sharederrors.ErrInvalidInput("invalid request body"))
		return
	}
	if req.To == "" || req.Template == "" {
		h.writeError(w, sharederrors.ErrInvalidInput("to and template are required"))
		return
	}
	if req.Channel == "" {
		req.Channel = model.ChannelEmail
	}
	if !templates.Has(templates.Purpose(req.Template)) {
		h.writeError(w, sharederrors.ErrInvalidInput("unknown template"))
		return
	}
	var notBefore time.Time
	if req.NotBefore > 0 {
		notBefore = time.Unix(req.NotBefore, 0).UTC()
	}
	if err := h.svc.Process(r.Context(), model.Request{
		UserID:    req.UserID,
		Channel:   req.Channel,
		Template:  req.Template,
		To:        req.To,
		Data:      templates.FromMap(req.Data),
		DedupeKey: req.DedupeKey,
		NotBefore: notBefore,
	}); err != nil {
		h.writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// writeError maps an AppError to its status, as every handler in this repo
// does.
func (h *Handler) writeError(w http.ResponseWriter, err error) {
	var appErr *sharederrors.AppError
	if errors.As(err, &appErr) {
		httphelper.ErrorJSON(w, string(appErr.Code), appErr.Message, appErr.HTTPStatus())
		return
	}
	httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInternal), "internal", http.StatusInternalServerError)
}

// knownKind and knownChannel validate the preference vocabulary.
func knownKind(kind string) bool {
	switch kind {
	case model.KindSearchAlert, model.KindReservation, model.KindSavedListing, model.KindMarketing:
		return true
	}
	return false
}

func knownChannel(channel string) bool {
	switch channel {
	case model.ChannelEmail, model.ChannelPush, model.ChannelSMS:
		return true
	}
	return false
}
