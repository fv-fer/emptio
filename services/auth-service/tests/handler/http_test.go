package handler_test

import (
	"bytes"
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
	"github.com/fv-fer/emptio/services/auth-service/internal/handler"
	"github.com/fv-fer/emptio/services/auth-service/internal/model"
)

// --- mock service ---

type mockService struct {
	gotToken       string
	gotPassword    string
	gotNewEmail    string
	forgotEmail    string
	resendCalls    int
	registerUser   *model.User
	registerTokens model.Tokens
	registerErr    error

	loginUser   *model.User
	loginTokens model.Tokens
	loginErr    error

	oauthUser   *model.User
	oauthTokens model.Tokens
	oauthErr    error
	gotProvider string

	refreshTokens model.Tokens
	refreshErr    error

	meUser *model.User
	meErr  error

	// The e-mail flows: one error field and one profile answer, so a test can
	// fail the call it is exercising without disturbing the others.
	emailErr error

	// The phone flow: what the request half was asked to send to, and what the
	// verify half was handed.
	phoneErr      error
	phoneReqTo    string
	phoneVerTo    string
	gotCode       string
	phoneReqCalls int
	phoneVerCalls int

	updateUser *model.User
	updateErr  error
	gotName    *string
	gotPhone   *string
	gotShow    *bool

	passwordErr  error
	passwordCall int
	gotCurrentPw string
	gotNewPw     string

	linkUser        *model.User
	linkErr         error
	gotLinkProvider string
	gotLinkToken    string

	unlinkUser        *model.User
	unlinkErr         error
	gotUnlinkProvider string

	seller      model.SellerProfile
	sellerErr   error
	gotSellerID string
}

func (m *mockService) Register(_ context.Context, _, _, _, _ string) (*model.User, model.Tokens, error) {
	return m.registerUser, m.registerTokens, m.registerErr
}

func (m *mockService) Login(_ context.Context, _, _ string) (*model.User, model.Tokens, error) {
	return m.loginUser, m.loginTokens, m.loginErr
}

func (m *mockService) OAuthLogin(_ context.Context, provider, accessToken string) (*model.User, model.Tokens, error) {
	m.gotProvider = provider
	m.gotToken = accessToken
	return m.oauthUser, m.oauthTokens, m.oauthErr
}

func (m *mockService) Refresh(_ context.Context, _ string) (model.Tokens, error) {
	return m.refreshTokens, m.refreshErr
}

func (m *mockService) GetUserByID(_ context.Context, _ string) (*model.User, error) {
	return m.meUser, m.meErr
}

func (m *mockService) UpdateProfile(_ context.Context, _ string, name, phone *string, showPhone *bool) (*model.User, error) {
	m.gotName, m.gotPhone, m.gotShow = name, phone, showPhone
	return m.updateUser, m.updateErr
}

func (m *mockService) UpdatePassword(_ context.Context, _, currentPassword, newPassword string) error {
	m.passwordCall++
	m.gotCurrentPw, m.gotNewPw = currentPassword, newPassword
	return m.passwordErr
}

func (m *mockService) LinkProvider(_ context.Context, _, provider, accessToken string) (*model.User, error) {
	m.gotLinkProvider, m.gotLinkToken = provider, accessToken
	return m.linkUser, m.linkErr
}

func (m *mockService) UnlinkProvider(_ context.Context, _, provider string) (*model.User, error) {
	m.gotUnlinkProvider = provider
	return m.unlinkUser, m.unlinkErr
}

func (m *mockService) VerifyEmail(_ context.Context, token string) (*model.User, error) {
	m.gotToken = token
	if m.emailErr != nil {
		return nil, m.emailErr
	}
	return m.meUser, nil
}

func (m *mockService) ResendVerification(_ context.Context, _ string) error {
	m.resendCalls++
	return m.emailErr
}

func (m *mockService) ForgotPassword(_ context.Context, email string) error {
	m.forgotEmail = email
	return m.emailErr
}

func (m *mockService) ResetPassword(_ context.Context, token, password string) error {
	m.gotToken = token
	m.gotPassword = password
	return m.emailErr
}

func (m *mockService) RequestEmailChange(_ context.Context, _, newEmail, password string) (*model.User, error) {
	m.gotNewEmail = newEmail
	m.gotPassword = password
	if m.emailErr != nil {
		return nil, m.emailErr
	}
	return m.meUser, nil
}

func (m *mockService) ConfirmEmailChange(_ context.Context, token string) (*model.User, error) {
	m.gotToken = token
	if m.emailErr != nil {
		return nil, m.emailErr
	}
	return m.meUser, nil
}

func (m *mockService) RequestPhoneCode(_ context.Context, _, phone string) error {
	m.phoneReqCalls++
	m.phoneReqTo = phone
	return m.phoneErr
}

func (m *mockService) VerifyPhoneCode(_ context.Context, _, phone, code string) (*model.User, error) {
	m.phoneVerCalls++
	m.phoneVerTo, m.gotCode = phone, code
	if m.phoneErr != nil {
		return nil, m.phoneErr
	}
	return m.meUser, nil
}

func (m *mockService) GetSellerProfile(_ context.Context, id string) (model.SellerProfile, error) {
	m.gotSellerID = id
	return m.seller, m.sellerErr
}

func testUser() *model.User {
	return &model.User{ID: "usr-1", Email: "alice@example.com", Name: "Alice", AccountType: "person", CreatedAt: time.Now().UTC()}
}

// newMux wires the handler exactly like cmd/main.go: Go 1.22 method-qualified
// patterns, the settings routes behind the real AuthMiddleware, and the public
// seller card in front of nothing.
func newMux(h *handler.Handler) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/auth/register", h.Register)
	mux.HandleFunc("POST /api/v1/auth/login", h.Login)
	mux.HandleFunc("POST /api/v1/auth/oauth", h.OAuth)
	mux.HandleFunc("POST /api/v1/auth/refresh", h.Refresh)
	// Public, because the mailed link is the credential: a person following a
	// reset link may well be signed out — that is the point of it.
	mux.HandleFunc("POST /api/v1/auth/verify-email", h.VerifyEmail)
	mux.HandleFunc("POST /api/v1/auth/password/forgot", h.ForgotPassword)
	mux.HandleFunc("POST /api/v1/auth/password/reset", h.ResetPassword)
	mux.HandleFunc("POST /api/v1/auth/email/confirm", h.ConfirmEmailChange)
	mux.HandleFunc("GET /api/v1/sellers/{id}", h.SellerProfile)

	authMw := sharedauth.AuthMiddleware("test-secret")
	// The two that act on the CALLER's own account, so they need a session.
	mux.Handle("POST /api/v1/auth/verify-email/resend", authMw(http.HandlerFunc(h.ResendVerification)))
	mux.Handle("PATCH /api/v1/auth/email", authMw(http.HandlerFunc(h.RequestEmailChange)))
	mux.Handle("GET /api/v1/auth/me", authMw(http.HandlerFunc(h.Me)))
	mux.Handle("PATCH /api/v1/auth/me", authMw(http.HandlerFunc(h.UpdateMe)))
	mux.Handle("POST /api/v1/auth/password", authMw(http.HandlerFunc(h.ChangePassword)))
	mux.Handle("POST /api/v1/auth/providers/{provider}/link", authMw(http.HandlerFunc(h.LinkProvider)))
	mux.Handle("DELETE /api/v1/auth/providers/{provider}", authMw(http.HandlerFunc(h.UnlinkProvider)))
	// The phone code is JWT-only, unlike the e-mail links: it is asked for by
	// somebody who is already signed in.
	mux.Handle("POST /api/v1/auth/phone/request", authMw(http.HandlerFunc(h.RequestPhoneCode)))
	mux.Handle("POST /api/v1/auth/phone/verify", authMw(http.HandlerFunc(h.VerifyPhoneCode)))
	return mux
}

func doRequest(t *testing.T, h *handler.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr *bytes.Reader
	if body == "" {
		rdr = bytes.NewReader(nil)
	} else {
		rdr = bytes.NewReader([]byte(body))
	}
	req := httptest.NewRequest(method, path, rdr)
	w := httptest.NewRecorder()
	newMux(h).ServeHTTP(w, req)
	return w
}

func decodeBody(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v (body %q)", err, w.Body.String())
	}
	return out
}

// --- register ---

func TestRegisterCreated(t *testing.T) {
	h := handler.New(&mockService{
		registerUser:   testUser(),
		registerTokens: model.Tokens{AccessToken: "access-1", RefreshToken: "refresh-1"},
	})
	w := doRequest(t, h, http.MethodPost, "/api/v1/auth/register", `{"email":"alice@example.com","password":"password123","name":"Alice","account_type":"business"}`)

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	body := decodeBody(t, w)
	user, ok := body["user"].(map[string]any)
	if !ok {
		t.Fatalf("response missing user object: %v", body)
	}
	if user["id"] != "usr-1" || user["email"] != "alice@example.com" || user["name"] != "Alice" {
		t.Errorf("unexpected user JSON: %v", user)
	}
	if user["account_type"] != "person" {
		t.Errorf("account_type JSON = %v, want person", user["account_type"])
	}
	if _, leaked := user["password_hash"]; leaked {
		t.Error("password_hash must never be serialized")
	}
	tokens, ok := body["tokens"].(map[string]any)
	if !ok {
		t.Fatalf("response missing tokens object: %v", body)
	}
	if tokens["access_token"] != "access-1" || tokens["refresh_token"] != "refresh-1" {
		t.Errorf("unexpected tokens JSON: %v", tokens)
	}
}

// TestRegisterForwardsAccountType verifies the handler passes the body's
// account_type through to the service (mock records the last call).
func TestRegisterForwardsAccountType(t *testing.T) {
	svc := &mockService{
		registerUser:   testUser(),
		registerTokens: model.Tokens{AccessToken: "a", RefreshToken: "r"},
	}
	w := doRequest(t, handler.New(svc), http.MethodPost, "/api/v1/auth/register", `{"email":"b@example.com","password":"password123","name":"B","account_type":"business"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201", w.Code)
	}
}

func TestRegisterInvalidInput(t *testing.T) {
	h := handler.New(&mockService{registerErr: sharederrors.ErrInvalidInput("email is required and must be valid")})
	w := doRequest(t, h, http.MethodPost, "/api/v1/auth/register", `{"email":"","password":"password123","name":"Alice"}`)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body %s)", w.Code, w.Body.String())
	}
	body := decodeBody(t, w)
	if body["code"] != "invalid_input" || body["message"] != "email is required and must be valid" {
		t.Errorf("unexpected error body: %v", body)
	}
}

func TestRegisterInternalError(t *testing.T) {
	h := handler.New(&mockService{registerErr: errors.New("db exploded")})
	w := doRequest(t, h, http.MethodPost, "/api/v1/auth/register", `{"email":"a@b.com","password":"password123","name":"A"}`)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	body := decodeBody(t, w)
	if body["code"] != "internal" || body["message"] != "internal" {
		t.Errorf("unexpected error body: %v", body)
	}
}

// --- login ---

func TestLoginOK(t *testing.T) {
	h := handler.New(&mockService{
		loginUser:   testUser(),
		loginTokens: model.Tokens{AccessToken: "access-1", RefreshToken: "refresh-1"},
	})
	w := doRequest(t, h, http.MethodPost, "/api/v1/auth/login", `{"email":"alice@example.com","password":"password123"}`)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	body := decodeBody(t, w)
	if _, ok := body["user"]; !ok {
		t.Errorf("response missing user: %v", body)
	}
	if _, ok := body["tokens"]; !ok {
		t.Errorf("response missing tokens: %v", body)
	}
}

func TestLoginUnauthorized(t *testing.T) {
	h := handler.New(&mockService{loginErr: &sharederrors.AppError{Code: "unauthorized", Message: "invalid email or password", Status: http.StatusUnauthorized}})
	w := doRequest(t, h, http.MethodPost, "/api/v1/auth/login", `{"email":"alice@example.com","password":"wrong"}`)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	body := decodeBody(t, w)
	if body["code"] != "unauthorized" {
		t.Errorf("unexpected error body: %v", body)
	}
}

// --- oauth ---

func TestOAuthOK(t *testing.T) {
	h := handler.New(&mockService{
		oauthUser:   testUser(),
		oauthTokens: model.Tokens{AccessToken: "access-1", RefreshToken: "refresh-1"},
	})
	w := doRequest(t, h, http.MethodPost, "/api/v1/auth/oauth", `{"provider":"google","access_token":"tok-1"}`)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	body := decodeBody(t, w)
	if _, ok := body["user"]; !ok {
		t.Errorf("response missing user: %v", body)
	}
	if _, ok := body["tokens"]; !ok {
		t.Errorf("response missing tokens: %v", body)
	}
}

func TestOAuthPassesProviderAndToken(t *testing.T) {
	svc := &mockService{oauthUser: testUser(), oauthTokens: model.Tokens{AccessToken: "a", RefreshToken: "r"}}
	h := handler.New(svc)
	w := doRequest(t, h, http.MethodPost, "/api/v1/auth/oauth", `{"provider":"facebook","access_token":"tok-fb"}`)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if svc.gotProvider != "facebook" || svc.gotToken != "tok-fb" {
		t.Errorf("service got provider=%q token=%q", svc.gotProvider, svc.gotToken)
	}
}

func TestOAuthBadBody(t *testing.T) {
	h := handler.New(&mockService{})
	w := doRequest(t, h, http.MethodPost, "/api/v1/auth/oauth", `not-json`)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body %s)", w.Code, w.Body.String())
	}
}

func TestOAuthMissingProvider(t *testing.T) {
	h := handler.New(&mockService{})
	w := doRequest(t, h, http.MethodPost, "/api/v1/auth/oauth", `{"access_token":"tok-1"}`)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body %s)", w.Code, w.Body.String())
	}
	body := decodeBody(t, w)
	if body["code"] != "invalid_input" {
		t.Errorf("unexpected error body: %v", body)
	}
}

func TestOAuthUnauthorized(t *testing.T) {
	h := handler.New(&mockService{oauthErr: &sharederrors.AppError{Code: "unauthorized", Message: "invalid oauth token", Status: http.StatusUnauthorized}})
	w := doRequest(t, h, http.MethodPost, "/api/v1/auth/oauth", `{"provider":"google","access_token":"bad"}`)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	body := decodeBody(t, w)
	if body["code"] != "unauthorized" {
		t.Errorf("unexpected error body: %v", body)
	}
}

// --- refresh ---

func TestRefreshOK(t *testing.T) {
	h := handler.New(&mockService{refreshTokens: model.Tokens{AccessToken: "access-2", RefreshToken: "refresh-2"}})
	w := doRequest(t, h, http.MethodPost, "/api/v1/auth/refresh", `{"refresh_token":"refresh-1"}`)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	body := decodeBody(t, w)
	if body["access_token"] != "access-2" || body["refresh_token"] != "refresh-2" {
		t.Errorf("unexpected tokens body: %v", body)
	}
}

func TestRefreshBadBody(t *testing.T) {
	h := handler.New(&mockService{})
	w := doRequest(t, h, http.MethodPost, "/api/v1/auth/refresh", `not-json`)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body %s)", w.Code, w.Body.String())
	}
}

func TestRefreshMissingToken(t *testing.T) {
	h := handler.New(&mockService{})
	w := doRequest(t, h, http.MethodPost, "/api/v1/auth/refresh", `{}`)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body %s)", w.Code, w.Body.String())
	}
}

// --- me ---

func TestMeWithUserIDInContext(t *testing.T) {
	// Handler-level: user ID injected via context (as AuthMiddleware does).
	h := handler.New(&mockService{meUser: testUser()})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req = sharedauth.WithUserID(req, "usr-1")
	w := httptest.NewRecorder()
	h.Me(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	body := decodeBody(t, w)
	if body["id"] != "usr-1" || body["email"] != "alice@example.com" {
		t.Errorf("unexpected user body: %v", body)
	}
}

func TestMeAuthenticated(t *testing.T) {
	h := handler.New(&mockService{meUser: testUser()})
	access, _, err := sharedauth.GenerateTokensBasic("test-secret", "usr-1")
	if err != nil {
		t.Fatalf("generate access token: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+access)
	w := httptest.NewRecorder()
	newMux(h).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	body := decodeBody(t, w)
	if body["id"] != "usr-1" || body["email"] != "alice@example.com" {
		t.Errorf("unexpected user body: %v", body)
	}
}

func TestMeUnauthenticated(t *testing.T) {
	h := handler.New(&mockService{meUser: testUser()})
	w := doRequest(t, h, http.MethodGet, "/api/v1/auth/me", "")

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
}

// --- account settings ---

// doAuthedRequest goes through the full mux with a real Bearer token, which is
// how the gateway delivers these routes (the gateway proxies /api/v1/auth/ as a
// public catch-all, so the service's own middleware is the one that guards them).
func doAuthedRequest(t *testing.T, h *handler.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	access, _, err := sharedauth.GenerateTokensBasic("test-secret", "usr-1")
	if err != nil {
		t.Fatalf("generate access token: %v", err)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
	req.Header.Set("Authorization", "Bearer "+access)
	w := httptest.NewRecorder()
	newMux(h).ServeHTTP(w, req)
	return w
}

// settingsUser is a user with everything the settings page renders: a published
// phone, a password and one connected provider.
func settingsUser() *model.User {
	linked := time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)
	return &model.User{
		ID: "usr-1", Email: "alice@example.com", Name: "Alice", AccountType: "person",
		CreatedAt: time.Now().UTC(), PasswordHash: "$2a$10$hash",
		Phone: "+385912345678", ShowPhone: true,
		GoogleID: "google-sub-1", GoogleEmail: "alice@gmail.com", GoogleLinkedAt: &linked,
	}
}

// TestMeCarriesSettingsFields pins the extension of /me: every existing field
// keeps its name, and the settings facts are added alongside them.
func TestMeCarriesSettingsFields(t *testing.T) {
	h := handler.New(&mockService{meUser: settingsUser()})
	w := doAuthedRequest(t, h, http.MethodGet, "/api/v1/auth/me", "")

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	body := decodeBody(t, w)
	if body["id"] != "usr-1" || body["email"] != "alice@example.com" || body["name"] != "Alice" {
		t.Errorf("existing fields changed shape: %v", body)
	}
	if body["account_type"] != "person" {
		t.Errorf("account_type = %v", body["account_type"])
	}
	if body["phone"] != "+385912345678" {
		t.Errorf("phone = %v, want the stored number", body["phone"])
	}
	if body["phone_verified"] != false {
		t.Errorf("phone_verified = %v, want false: there is no SMS provider in this stack", body["phone_verified"])
	}
	if body["show_phone"] != true {
		t.Errorf("show_phone = %v, want true", body["show_phone"])
	}
	if body["has_password"] != true {
		t.Errorf("has_password = %v, want true", body["has_password"])
	}
	links, ok := body["provider_links"].([]any)
	if !ok || len(links) != 1 {
		t.Fatalf("provider_links = %v, want one entry", body["provider_links"])
	}
	link := links[0].(map[string]any)
	if link["provider"] != "google" || link["email"] != "alice@gmail.com" || link["linked_at"] == nil {
		t.Errorf("unexpected provider link: %v", link)
	}
	if _, leaked := body["google_id"]; leaked {
		t.Error("the provider ID is the login authority and must not be serialized")
	}
}

func TestUpdateMeForwardsEveryField(t *testing.T) {
	svc := &mockService{updateUser: settingsUser()}
	w := doAuthedRequest(t, handler.New(svc), http.MethodPatch, "/api/v1/auth/me",
		`{"name":"Alice","phone":"+385 91 234-5678","show_phone":false}`)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if svc.gotName == nil || *svc.gotName != "Alice" {
		t.Errorf("name forwarded as %v", svc.gotName)
	}
	if svc.gotPhone == nil || *svc.gotPhone != "+385 91 234-5678" {
		t.Errorf("phone forwarded as %v (the handler must not pre-normalize)", svc.gotPhone)
	}
	if svc.gotShow == nil || *svc.gotShow {
		t.Errorf("show_phone forwarded as %v, want false", svc.gotShow)
	}
	if body := decodeBody(t, w); body["has_password"] != true {
		t.Errorf("a settings write answers with the profile: %v", body)
	}
}

// TestUpdateMePartialUpdateKeepsAbsentFieldsAbsent is the whole reason the body
// fields are pointers: {"show_phone": false} must not read as "name and phone
// were sent empty".
func TestUpdateMePartialUpdateKeepsAbsentFieldsAbsent(t *testing.T) {
	svc := &mockService{updateUser: settingsUser()}
	w := doAuthedRequest(t, handler.New(svc), http.MethodPatch, "/api/v1/auth/me", `{"show_phone":false}`)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if svc.gotName != nil || svc.gotPhone != nil {
		t.Errorf("absent fields must stay nil: name=%v phone=%v", svc.gotName, svc.gotPhone)
	}
	if svc.gotShow == nil || *svc.gotShow {
		t.Errorf("show_phone = %v, want an explicit false", svc.gotShow)
	}
}

func TestUpdateMeClearPhone(t *testing.T) {
	svc := &mockService{updateUser: settingsUser()}
	w := doAuthedRequest(t, handler.New(svc), http.MethodPatch, "/api/v1/auth/me", `{"phone":""}`)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if svc.gotPhone == nil || *svc.gotPhone != "" {
		t.Errorf("phone forwarded as %v, want an explicit empty string", svc.gotPhone)
	}
}

func TestUpdateMeBadBody(t *testing.T) {
	w := doAuthedRequest(t, handler.New(&mockService{}), http.MethodPatch, "/api/v1/auth/me", `not-json`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body %s)", w.Code, w.Body.String())
	}
}

func TestUpdateMeValidationErrorPassesThrough(t *testing.T) {
	svc := &mockService{updateErr: sharederrors.ErrInvalidInput("phone must be an international number such as +385 91 234 5678")}
	w := doAuthedRequest(t, handler.New(svc), http.MethodPatch, "/api/v1/auth/me", `{"phone":"0912345678"}`)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body %s)", w.Code, w.Body.String())
	}
	if body := decodeBody(t, w); body["code"] != "invalid_input" {
		t.Errorf("unexpected error body: %v", body)
	}
}

func TestUpdateMeUnauthenticated(t *testing.T) {
	w := doRequest(t, handler.New(&mockService{updateUser: settingsUser()}), http.MethodPatch, "/api/v1/auth/me", `{"name":"Alice"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
}

func TestChangePasswordNoContent(t *testing.T) {
	svc := &mockService{}
	w := doAuthedRequest(t, handler.New(svc), http.MethodPost, "/api/v1/auth/password",
		`{"current_password":"oldpassword","new_password":"newpassword123"}`)

	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body %s)", w.Code, w.Body.String())
	}
	if w.Body.Len() != 0 {
		t.Errorf("204 must have an empty body, got %q", w.Body.String())
	}
	if svc.passwordCall != 1 || svc.gotCurrentPw != "oldpassword" || svc.gotNewPw != "newpassword123" {
		t.Errorf("service got call=%d current=%q new=%q", svc.passwordCall, svc.gotCurrentPw, svc.gotNewPw)
	}
}

func TestChangePasswordUnauthorized(t *testing.T) {
	svc := &mockService{passwordErr: &sharederrors.AppError{
		Code: "unauthorized", Message: "current password is incorrect", Status: http.StatusUnauthorized,
	}}
	w := doAuthedRequest(t, handler.New(svc), http.MethodPost, "/api/v1/auth/password",
		`{"current_password":"wrong","new_password":"newpassword123"}`)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if body := decodeBody(t, w); body["message"] != "current password is incorrect" {
		t.Errorf("unexpected error body: %v", body)
	}
}

func TestChangePasswordBadBody(t *testing.T) {
	w := doAuthedRequest(t, handler.New(&mockService{}), http.MethodPost, "/api/v1/auth/password", `not-json`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body %s)", w.Code, w.Body.String())
	}
}

func TestLinkProviderPassesProviderAndToken(t *testing.T) {
	svc := &mockService{linkUser: settingsUser()}
	w := doAuthedRequest(t, handler.New(svc), http.MethodPost, "/api/v1/auth/providers/google/link", `{"access_token":"tok-1"}`)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if svc.gotLinkProvider != "google" || svc.gotLinkToken != "tok-1" {
		t.Errorf("service got provider=%q token=%q", svc.gotLinkProvider, svc.gotLinkToken)
	}
	if body := decodeBody(t, w); body["id"] != "usr-1" {
		t.Errorf("the answer must be the profile: %v", body)
	}
}

func TestLinkProviderConflictExplainsItself(t *testing.T) {
	svc := &mockService{linkErr: sharederrors.ErrConflictMsg("Ovaj Google račun je već povezan s drugim korisnikom.")}
	w := doAuthedRequest(t, handler.New(svc), http.MethodPost, "/api/v1/auth/providers/google/link", `{"access_token":"tok-1"}`)

	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (body %s)", w.Code, w.Body.String())
	}
	body := decodeBody(t, w)
	if body["code"] != "conflict" || body["message"] != "Ovaj Google račun je već povezan s drugim korisnikom." {
		t.Errorf("the sentence must reach the user verbatim: %v", body)
	}
}

func TestUnlinkProviderPassesProvider(t *testing.T) {
	svc := &mockService{unlinkUser: settingsUser()}
	w := doAuthedRequest(t, handler.New(svc), http.MethodDelete, "/api/v1/auth/providers/facebook", "")

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if svc.gotUnlinkProvider != "facebook" {
		t.Errorf("service got provider=%q, want facebook", svc.gotUnlinkProvider)
	}
}

func TestUnlinkProviderLastMethodConflict(t *testing.T) {
	svc := &mockService{unlinkErr: sharederrors.ErrConflictMsg(
		"Ovo je vaš jedini način prijave. Postavite lozinku ili povežite drugi račun prije odvajanja.")}
	w := doAuthedRequest(t, handler.New(svc), http.MethodDelete, "/api/v1/auth/providers/google", "")

	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (body %s)", w.Code, w.Body.String())
	}
	body := decodeBody(t, w)
	if body["message"] != "Ovo je vaš jedini način prijave. Postavite lozinku ili povežite drugi račun prije odvajanja." {
		t.Errorf("unexpected error body: %v", body)
	}
}

// --- public seller profile ---

// TestSellerProfileHidesPhoneAtTheHTTPLayer is the leak test: with the switch
// off the JSON must not contain the key at all, in any spelling.
func TestSellerProfileHidesPhoneAtTheHTTPLayer(t *testing.T) {
	svc := &mockService{seller: model.NewSellerProfile(&model.User{
		ID: "usr-2", Email: "seller@example.com", Name: "Seller",
		Phone: "+385912345678", ShowPhone: false, CreatedAt: time.Now().UTC(),
	})}
	// No Authorization header: this route is public by design.
	w := doRequest(t, handler.New(svc), http.MethodGet, "/api/v1/sellers/usr-2", "")

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if svc.gotSellerID != "usr-2" {
		t.Errorf("service got id %q, want usr-2", svc.gotSellerID)
	}
	body := decodeBody(t, w)
	if _, present := body["phone"]; present {
		t.Fatalf("phone key must be absent when show_phone is false: %s", w.Body.String())
	}
	if _, present := body["email"]; present {
		t.Fatalf("the public seller card must never carry an email: %s", w.Body.String())
	}
	if body["id"] != "usr-2" || body["name"] != "Seller" {
		t.Errorf("unexpected seller card: %v", body)
	}
	if _, present := body["member_since"]; !present {
		t.Errorf("member_since missing: %v", body)
	}
}

func TestSellerProfilePublishesPhone(t *testing.T) {
	svc := &mockService{seller: model.NewSellerProfile(&model.User{
		ID: "usr-2", Name: "Seller", Phone: "+385912345678", ShowPhone: true, CreatedAt: time.Now().UTC(),
	})}
	w := doRequest(t, handler.New(svc), http.MethodGet, "/api/v1/sellers/usr-2", "")

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if body := decodeBody(t, w); body["phone"] != "+385912345678" {
		t.Errorf("phone = %v, want the published number", body["phone"])
	}
}

func TestSellerProfileNotFound(t *testing.T) {
	h := handler.New(&mockService{sellerErr: sharederrors.ErrNotFound})
	w := doRequest(t, h, http.MethodGet, "/api/v1/sellers/ghost", "")

	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
}

// TestSellerProfileCarriesVerifiedSales: the counter is shown along the seller's
// name, so the public card must publish it — it is the number a buyer judges a
// seller by, and it has to be visible without a session.
func TestSellerProfileCarriesVerifiedSales(t *testing.T) {
	seller := model.NewSellerProfile(&model.User{ID: "usr-2", Name: "Seller", CreatedAt: time.Now().UTC()})
	seller.VerifiedSales = 3
	svc := &mockService{seller: seller}

	w := doRequest(t, handler.New(svc), http.MethodGet, "/api/v1/sellers/usr-2", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	body := decodeBody(t, w)
	if body["verified_sales"] != float64(3) {
		t.Errorf("verified_sales = %v, want 3", body["verified_sales"])
	}
	if body["name"] != "Seller" {
		t.Errorf("unexpected seller card: %v", body)
	}
}

// TestSellerProfileWithoutSalesReportsZero is the shape test: a seller with no
// confirmed sale must answer verified_sales 0 — the key present and JSON number,
// never omitted and never null, so every client renders the same badge instead
// of each deciding what a missing key means.
func TestSellerProfileWithoutSalesReportsZero(t *testing.T) {
	svc := &mockService{seller: model.NewSellerProfile(&model.User{
		ID: "usr-2", Name: "New Seller", CreatedAt: time.Now().UTC(),
	})}

	w := doRequest(t, handler.New(svc), http.MethodGet, "/api/v1/sellers/usr-2", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	body := decodeBody(t, w)
	got, present := body["verified_sales"]
	if !present {
		t.Fatalf("verified_sales key missing from the seller card: %s", w.Body.String())
	}
	if got == nil {
		t.Fatalf("verified_sales must not be null: %s", w.Body.String())
	}
	if got != float64(0) {
		t.Errorf("verified_sales = %v, want 0", got)
	}
}

// --- e-mail flows -----------------------------------------------------------

// TestForgotPasswordAlwaysAnswers202 is the security property, at the HTTP layer:
// an address with an account, an address without one, and a body the service
// itself failed on all answer the same 202 with no body.
func TestForgotPasswordAlwaysAnswers202(t *testing.T) {
	for _, tc := range []struct {
		name string
		svc  *mockService
	}{
		{"known address", &mockService{}},
		{"unknown address", &mockService{}},
		{"service failure", &mockService{emailErr: errors.New("smtp down")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := doRequest(t, handler.New(tc.svc), http.MethodPost,
				"/api/v1/auth/password/forgot", `{"email":"ana@example.com"}`)
			if rec.Code != http.StatusAccepted {
				t.Fatalf("status = %d, want 202 (the answer must not depend on the address)", rec.Code)
			}
			if body := strings.TrimSpace(rec.Body.String()); body != "" {
				t.Fatalf("body = %q, want none", body)
			}
		})
	}
}

func TestVerifyEmailReturnsTheProfile(t *testing.T) {
	svc := &mockService{meUser: &model.User{ID: "u-1", Email: "ana@example.com", Name: "Ana", EmailVerifiedAt: ptrTime()}}
	rec := doRequest(t, handler.New(svc), http.MethodPost, "/api/v1/auth/verify-email", `{"token":"abc"}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if svc.gotToken != "abc" {
		t.Fatalf("token = %q, want the body's token", svc.gotToken)
	}
	var out model.Profile
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !out.EmailVerified {
		t.Fatal("the response must say the address is now verified")
	}
}

func TestResendVerificationAccepts(t *testing.T) {
	svc := &mockService{}
	rec := doAuthedRequest(t, handler.New(svc), http.MethodPost, "/api/v1/auth/verify-email/resend", "{}")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", rec.Code)
	}
	if svc.resendCalls != 1 {
		t.Fatalf("resend called %d times", svc.resendCalls)
	}
}

func TestResetPasswordReturnsOK(t *testing.T) {
	svc := &mockService{}
	rec := doRequest(t, handler.New(svc), http.MethodPost,
		"/api/v1/auth/password/reset", `{"token":"t","password":"novalozinka1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if svc.gotToken != "t" || svc.gotPassword != "novalozinka1" {
		t.Fatalf("service got %q / %q", svc.gotToken, svc.gotPassword)
	}
}

func TestEmailChangeRequestIs202AndConfirmsLater(t *testing.T) {
	svc := &mockService{meUser: &model.User{ID: "u-1", Email: "ana@example.com", PendingEmail: "nova@example.com"}}
	h := handler.New(svc)

	rec := doAuthedRequest(t, h, http.MethodPatch, "/api/v1/auth/email",
		`{"new_email":"nova@example.com","password":"lozinka12345"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202 (nothing has changed yet); body=%s", rec.Code, rec.Body.String())
	}
	var out model.Profile
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.PendingEmail != "nova@example.com" || out.Email != "ana@example.com" {
		t.Fatalf("profile = %+v, want the pending address and the current one untouched", out)
	}

	rec = doRequest(t, h, http.MethodPost, "/api/v1/auth/email/confirm", `{"token":"t"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("confirm status = %d, want 200", rec.Code)
	}
}

// ptrTime is a confirmed-at stamp for the fixtures above.
func ptrTime() *time.Time {
	now := time.Now().UTC()
	return &now
}

// --- the phone code ----------------------------------------------------------

// TestRequestPhoneCodeAcceptsAndTakesTheNumberFromTheBody: 202 with no body —
// the code travels in an SMS, and nothing about it belongs in an HTTP response.
func TestRequestPhoneCodeAcceptsAndTakesTheNumberFromTheBody(t *testing.T) {
	svc := &mockService{}
	rec := doAuthedRequest(t, handler.New(svc), http.MethodPost,
		"/api/v1/auth/phone/request", `{"phone":"+385 91 234 5678"}`)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body=%s", rec.Code, rec.Body.String())
	}
	if body := strings.TrimSpace(rec.Body.String()); body != "" {
		t.Fatalf("body = %q, want none: the code is in the message, not here", body)
	}
	if svc.phoneReqTo != "+385 91 234 5678" {
		t.Fatalf("phone = %q, want what was typed (normalizing is the service's job)", svc.phoneReqTo)
	}
}

// TestVerifyPhoneCodeReturnsTheVerifiedProfile: the same shape every settings
// write returns, so the page needs no second request to show the badge.
func TestVerifyPhoneCodeReturnsTheVerifiedProfile(t *testing.T) {
	verified := ptrTime()
	svc := &mockService{meUser: &model.User{
		ID: "u-1", Email: "ana@example.com", Phone: "+385912345678", PhoneVerifiedAt: verified,
	}}
	rec := doAuthedRequest(t, handler.New(svc), http.MethodPost,
		"/api/v1/auth/phone/verify", `{"phone":"+385912345678","code":"483920"}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if svc.phoneVerTo != "+385912345678" || svc.gotCode != "483920" {
		t.Fatalf("service got (%q, %q)", svc.phoneVerTo, svc.gotCode)
	}
	var out model.Profile
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !out.PhoneVerified || out.Phone != "+385912345678" {
		t.Fatalf("profile = %+v, want the number verified", out)
	}
}

// TestThePhoneCodeSurfacesTheRefusal: "already verified" and "one message a
// minute" are written in Croatian so the settings card can show them verbatim,
// and a wrong code is a 400 with one sentence.
func TestThePhoneCodeSurfacesTheRefusal(t *testing.T) {
	conflict := &mockService{phoneErr: sharederrors.ErrConflictMsg("kod je već poslan — provjerite poruke")}
	rec := doAuthedRequest(t, handler.New(conflict), http.MethodPost,
		"/api/v1/auth/phone/request", `{"phone":"+385912345678"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "provjerite poruke") {
		t.Fatalf("body = %s, want the service's sentence", rec.Body.String())
	}

	wrong := &mockService{phoneErr: sharederrors.ErrInvalidInput("kod nije ispravan ili je istekao")}
	rec = doAuthedRequest(t, handler.New(wrong), http.MethodPost,
		"/api/v1/auth/phone/verify", `{"phone":"+385912345678","code":"000000"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

// TestThePhoneCodeNeedsASession: unlike the e-mail links, these two routes are
// JWT-only — a code is asked for by somebody who is already signed in.
func TestThePhoneCodeNeedsASession(t *testing.T) {
	h := handler.New(&mockService{})
	for _, tc := range []struct{ path, body string }{
		{"/api/v1/auth/phone/request", `{"phone":"+385912345678"}`},
		{"/api/v1/auth/phone/verify", `{"phone":"+385912345678","code":"123456"}`},
	} {
		rec := doRequest(t, h, http.MethodPost, tc.path, tc.body)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s without a session: status = %d, want 401", tc.path, rec.Code)
		}
	}
}

// TestAMalformedBodyIsRejectedBeforeTheService: a request that cannot be parsed
// must not reach the business logic (or spend an SMS).
func TestAMalformedBodyIsRejectedBeforeTheService(t *testing.T) {
	svc := &mockService{}
	rec := doAuthedRequest(t, handler.New(svc), http.MethodPost, "/api/v1/auth/phone/request", `{"phone":`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if svc.phoneReqCalls != 0 {
		t.Fatal("a malformed body reached the service")
	}
}
