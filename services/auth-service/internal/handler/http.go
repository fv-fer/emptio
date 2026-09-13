// Package handler exposes the auth HTTP API.
package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/httphelper"
	"github.com/fv-fer/emptio/services/auth-service/internal/model"
)

// Service is the business-logic surface the handler needs.
type Service interface {
	Register(ctx context.Context, email, password, name, accountType string) (*model.User, model.Tokens, error)
	Login(ctx context.Context, email, password string) (*model.User, model.Tokens, error)
	OAuthLogin(ctx context.Context, provider, accessToken string) (*model.User, model.Tokens, error)
	Refresh(ctx context.Context, refreshToken string) (model.Tokens, error)
	GetUserByID(ctx context.Context, id string) (*model.User, error)
	UpdateProfile(ctx context.Context, id string, name, phone *string, showPhone *bool) (*model.User, error)
	UpdatePassword(ctx context.Context, id, currentPassword, newPassword string) error
	LinkProvider(ctx context.Context, id, provider, accessToken string) (*model.User, error)
	UnlinkProvider(ctx context.Context, id, provider string) (*model.User, error)
	GetSellerProfile(ctx context.Context, id string) (model.SellerProfile, error)
}

// Handler is the HTTP adapter for the auth service.
type Handler struct {
	svc Service
}

// New builds the handler.
func New(svc Service) *Handler { return &Handler{svc: svc} }

// Register handles POST /api/v1/auth/register.
func (h *Handler) Register(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email       string `json:"email"`
		Password    string `json:"password"`
		Name        string `json:"name"`
		AccountType string `json:"account_type"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInvalidInput), "invalid request body", http.StatusBadRequest)
		return
	}
	user, tokens, err := h.svc.Register(r.Context(), req.Email, req.Password, req.Name, req.AccountType)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSONStatus(w, map[string]any{"user": user, "tokens": tokens}, http.StatusCreated)
}

// Login handles POST /api/v1/auth/login.
func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInvalidInput), "invalid request body", http.StatusBadRequest)
		return
	}
	user, tokens, err := h.svc.Login(r.Context(), req.Email, req.Password)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, map[string]any{"user": user, "tokens": tokens})
}

// Refresh handles POST /api/v1/auth/refresh.
func (h *Handler) Refresh(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.RefreshToken == "" {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInvalidInput), "refresh_token is required", http.StatusBadRequest)
		return
	}
	tokens, err := h.svc.Refresh(r.Context(), req.RefreshToken)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, tokens)
}

// OAuth handles POST /api/v1/auth/oauth: exchange a provider access token for
// a session. The provider verifies the token server-side; the service finds or
// creates the linked user.
func (h *Handler) OAuth(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider    string `json:"provider"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInvalidInput), "invalid request body", http.StatusBadRequest)
		return
	}
	if req.Provider == "" {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInvalidInput), "provider is required", http.StatusBadRequest)
		return
	}
	user, tokens, err := h.svc.OAuthLogin(r.Context(), req.Provider, req.AccessToken)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, map[string]any{"user": user, "tokens": tokens})
}

// Me handles GET /api/v1/auth/me (auth middleware injects the user ID). The
// answer is the settings view of the user, so one call is enough to render the
// whole settings page.
func (h *Handler) Me(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.authUserID(w, r)
	if !ok {
		return
	}
	user, err := h.svc.GetUserByID(r.Context(), userID)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeProfile(w, user)
}

// UpdateMe handles PATCH /api/v1/auth/me. Every field is a pointer because the
// settings page saves one section at a time: an absent key must stay untouched,
// and only an explicit "" clears the phone.
func (h *Handler) UpdateMe(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.authUserID(w, r)
	if !ok {
		return
	}
	var req struct {
		Name      *string `json:"name"`
		Phone     *string `json:"phone"`
		ShowPhone *bool   `json:"show_phone"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInvalidInput), "invalid request body", http.StatusBadRequest)
		return
	}
	user, err := h.svc.UpdateProfile(r.Context(), userID, req.Name, req.Phone, req.ShowPhone)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeProfile(w, user)
}

// ChangePassword handles POST /api/v1/auth/password. It answers 204: the new
// password is never echoed, and the caller's existing session stays valid.
func (h *Handler) ChangePassword(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.authUserID(w, r)
	if !ok {
		return
	}
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInvalidInput), "invalid request body", http.StatusBadRequest)
		return
	}
	if err := h.svc.UpdatePassword(r.Context(), userID, req.CurrentPassword, req.NewPassword); err != nil {
		h.writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// LinkProvider handles POST /api/v1/auth/providers/{provider}/link: the access
// token comes from the provider's own JS SDK and is verified server-side before
// anything is stored.
func (h *Handler) LinkProvider(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.authUserID(w, r)
	if !ok {
		return
	}
	var req struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInvalidInput), "invalid request body", http.StatusBadRequest)
		return
	}
	user, err := h.svc.LinkProvider(r.Context(), userID, r.PathValue("provider"), req.AccessToken)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeProfile(w, user)
}

// UnlinkProvider handles DELETE /api/v1/auth/providers/{provider}. The service
// refuses the last remaining sign-in method with a 409.
func (h *Handler) UnlinkProvider(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.authUserID(w, r)
	if !ok {
		return
	}
	user, err := h.svc.UnlinkProvider(r.Context(), userID, r.PathValue("provider"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeProfile(w, user)
}

// SellerProfile handles GET /api/v1/sellers/{id} — the public seller card on a
// listing page, and the one route here that needs no session: a stranger must be
// able to call about an ad. The service returns the buyer-facing view, which
// omits the phone unless the seller published it and never carries an e-mail.
func (h *Handler) SellerProfile(w http.ResponseWriter, r *http.Request) {
	profile, err := h.svc.GetSellerProfile(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, profile)
}

// authUserID returns the user id the auth middleware injected, answering 401
// itself when the handler was reached without it — every protected route starts
// with this line, so it lives in one place.
func (h *Handler) authUserID(w http.ResponseWriter, r *http.Request) (string, bool) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return "", false
	}
	return userID, true
}

// writeProfile answers with the owner's view of the user — the same shape GET
// /api/v1/auth/me returns, so a client can replace its state with the response
// of any settings write instead of re-fetching.
func (h *Handler) writeProfile(w http.ResponseWriter, user *model.User) {
	_ = httphelper.EncodeJSON(w, model.NewProfile(user))
}

func (h *Handler) writeError(w http.ResponseWriter, err error) {
	var appErr *sharederrors.AppError
	if errors.As(err, &appErr) {
		httphelper.ErrorJSON(w, string(appErr.Code), appErr.Message, appErr.HTTPStatus())
		return
	}
	httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInternal), "internal", http.StatusInternalServerError)
}
