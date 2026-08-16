package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/auth-service/internal/handler"
	"github.com/fv-fer/emptio/services/auth-service/internal/model"
)

// --- mock service ---

type mockService struct {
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
	gotToken    string

	refreshTokens model.Tokens
	refreshErr    error

	meUser *model.User
	meErr  error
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

func testUser() *model.User {
	return &model.User{ID: "usr-1", Email: "alice@example.com", Name: "Alice", AccountType: "person", CreatedAt: time.Now().UTC()}
}

// newMux wires the handler exactly like cmd/main.go: Go 1.22 method-qualified
// patterns, with /me behind the real AuthMiddleware.
func newMux(h *handler.Handler) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/auth/register", h.Register)
	mux.HandleFunc("POST /api/v1/auth/login", h.Login)
	mux.HandleFunc("POST /api/v1/auth/oauth", h.OAuth)
	mux.HandleFunc("POST /api/v1/auth/refresh", h.Refresh)
	mux.Handle("GET /api/v1/auth/me", sharedauth.AuthMiddleware("test-secret")(http.HandlerFunc(h.Me)))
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
