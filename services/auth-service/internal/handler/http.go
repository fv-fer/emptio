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

// Me handles GET /api/v1/auth/me (auth middleware injects the user ID).
func (h *Handler) Me(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if userID == "" {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}
	user, err := h.svc.GetUserByID(r.Context(), userID)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, user)
}

func (h *Handler) writeError(w http.ResponseWriter, err error) {
	var appErr *sharederrors.AppError
	if errors.As(err, &appErr) {
		httphelper.ErrorJSON(w, string(appErr.Code), appErr.Message, appErr.HTTPStatus())
		return
	}
	httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInternal), "internal", http.StatusInternalServerError)
}
