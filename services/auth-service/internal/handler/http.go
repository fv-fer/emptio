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
	// E-mail you can trust: verify an address, ask for another link, recover a
	// forgotten password, or move the account to a new address.
	VerifyEmail(ctx context.Context, token string) (*model.User, error)
	ResendVerification(ctx context.Context, userID string) error
	ForgotPassword(ctx context.Context, email string) error
	ResetPassword(ctx context.Context, token, password string) error
	RequestEmailChange(ctx context.Context, userID, newEmail, password string) (*model.User, error)
	ConfirmEmailChange(ctx context.Context, token string) (*model.User, error)
	// Phone you can trust: ask for a code, then hand it back. The number becomes
	// the account's only when the code comes back, which is why the request half
	// returns nothing to store.
	RequestPhoneCode(ctx context.Context, userID, phone string) error
	VerifyPhoneCode(ctx context.Context, userID, phone, code string) (*model.User, error)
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

// --- e-mail verification, password resets, address changes ------------------
//
// Two rules every one of these handlers follows:
//   - a request that could reveal whether an address has an account answers the
//     same thing either way (202, same body);
//   - a link that cannot be spent answers ONE sentence, whatever is wrong with
//     it (see the service's errBadToken).

// VerifyEmail handles POST /api/v1/auth/verify-email (public: the link in the
// letter is the credential).
func (h *Handler) VerifyEmail(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInvalidInput), "invalid request body", http.StatusBadRequest)
		return
	}
	user, err := h.svc.VerifyEmail(r.Context(), req.Token)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeProfile(w, user)
}

// ResendVerification handles POST /api/v1/auth/verify-email/resend (JWT).
// Authenticated, not address-based: we only ever mail an address whose owner is
// asking, and 202 answers whether or not a letter went out.
func (h *Handler) ResendVerification(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.authUserID(w, r)
	if !ok {
		return
	}
	if err := h.svc.ResendVerification(r.Context(), userID); err != nil {
		h.writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// ForgotPassword handles POST /api/v1/auth/password/forgot (public).
//
// ALWAYS 202 with the same body: whether the address exists, is verified, or
// belongs to a Google-only account is not something an unauthenticated caller
// gets to learn — and the service's own rate limit is silent for the same
// reason, or the limit itself would be the oracle.
func (h *Handler) ForgotPassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInvalidInput), "invalid request body", http.StatusBadRequest)
		return
	}
	// The error is dropped on purpose: a 500 for one address and a 202 for
	// another is exactly the oracle this endpoint refuses to be. The service
	// logs what went wrong (including a failed send), where it has a logger.
	_ = h.svc.ForgotPassword(r.Context(), req.Email)
	w.WriteHeader(http.StatusAccepted)
}

// ResetPassword handles POST /api/v1/auth/password/reset (public). It does NOT
// sign the person in: they land on the sign-in form with their new password,
// which is also how they get a token carrying the new token version.
func (h *Handler) ResetPassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInvalidInput), "invalid request body", http.StatusBadRequest)
		return
	}
	if err := h.svc.ResetPassword(r.Context(), req.Token, req.Password); err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, map[string]bool{"ok": true})
}

// RequestEmailChange handles PATCH /api/v1/auth/email (JWT): records the new
// address as pending and mails it. 202, because nothing has changed yet.
func (h *Handler) RequestEmailChange(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.authUserID(w, r)
	if !ok {
		return
	}
	var req struct {
		NewEmail string `json:"new_email"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInvalidInput), "invalid request body", http.StatusBadRequest)
		return
	}
	user, err := h.svc.RequestEmailChange(r.Context(), userID, req.NewEmail, req.Password)
	if err != nil {
		h.writeError(w, err)
		return
	}
	// 202: the address is PENDING, not changed — the response says so through
	// `pending_email`, and the profile shape is the same as everywhere else so a
	// client can replace its state with it.
	_ = httphelper.EncodeJSONStatus(w, model.NewProfile(user), http.StatusAccepted)
}

// ConfirmEmailChange handles POST /api/v1/auth/email/confirm (public): the link
// mailed to the NEW address is the credential.
func (h *Handler) ConfirmEmailChange(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInvalidInput), "invalid request body", http.StatusBadRequest)
		return
	}
	user, err := h.svc.ConfirmEmailChange(r.Context(), req.Token)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeProfile(w, user)
}

// --- the phone code ----------------------------------------------------------
//
// Two differences from the e-mail flows above, and both are on purpose. These
// routes are JWT-only: a code is asked for by somebody who is already signed in,
// so there is no address to be an oracle about, and the number is not a lookup
// key — the answer is the same whether or not it is on file. And the request
// half is honest about its refusals (409 when the number is verified already or
// the rate limit is spent), because the only caller is the account's owner.

// RequestPhoneCode handles POST /api/v1/auth/phone/request (JWT): "text me a
// code". It answers 202 — the code itself is in the message, never in the
// response, and never in this service's log.
func (h *Handler) RequestPhoneCode(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.authUserID(w, r)
	if !ok {
		return
	}
	var req struct {
		Phone string `json:"phone"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInvalidInput), "invalid request body", http.StatusBadRequest)
		return
	}
	if err := h.svc.RequestPhoneCode(r.Context(), userID, req.Phone); err != nil {
		h.writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// VerifyPhoneCode handles POST /api/v1/auth/phone/verify (JWT). It answers with
// the fresh profile, the same shape every settings write returns, so the page
// can show the number as verified without a second request.
func (h *Handler) VerifyPhoneCode(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.authUserID(w, r)
	if !ok {
		return
	}
	var req struct {
		Phone string `json:"phone"`
		Code  string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInvalidInput), "invalid request body", http.StatusBadRequest)
		return
	}
	user, err := h.svc.VerifyPhoneCode(r.Context(), userID, req.Phone, req.Code)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeProfile(w, user)
}
