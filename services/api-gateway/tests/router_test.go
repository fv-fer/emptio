// Package router_test contains black-box tests for the api-gateway router.
// Tests never reach the proxy targets (container DNS does not resolve in
// tests), so proxied requests are expected to fail upstream with 502 — the
// assertions target routing/auth behavior, not upstream responses.
package router_test

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharedconfig "github.com/fv-fer/emptio/internal/pkg/config"
	"github.com/fv-fer/emptio/services/api-gateway/internal/router"
)

// newMux builds a mux with the gateway routes registered, mirroring the
// production config wiring (container hostnames, which do not resolve in
// tests — fine, because no test depends on a successful proxy round-trip).
func newMux(t *testing.T) *http.ServeMux {
	t.Helper()
	cfg := &sharedconfig.Config{
		JWTSecret:           "test-secret",
		AuthServiceURL:      "http://auth-service:8080",
		ListingsServiceURL:  "http://listings:8080",
		SearchServiceURL:    "http://search-service:8080",
		MediaServiceURL:     "http://media-service:8080",
		MessagingServiceURL: "http://messaging-service:8080",
		TrustServiceURL:     "http://trust-service:8080",
	}
	mux := http.NewServeMux()
	router.RegisterRoutes(mux, cfg, slog.Default())
	return mux
}

// TestPublicAuthRouteNot401 verifies /api/v1/auth/ is PUBLIC: without any
// Authorization header it must NOT be rejected with 401. The proxy then fails
// upstream (502 is expected in tests).
func TestPublicAuthRouteNot401(t *testing.T) {
	mux := newMux(t)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code == http.StatusUnauthorized {
		t.Fatal("auth routes should be public, got 401")
	}
}

// TestPublicListingsReads verifies listing reads are PUBLIC (browse without
// login): without a token they must NOT return 401 (proxy fails upstream →
// 502 in tests, which is fine).
func TestPublicListingsReads(t *testing.T) {
	mux := newMux(t)

	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/listings"},
		{http.MethodGet, "/api/v1/listings/some-id"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code == http.StatusUnauthorized {
			t.Errorf("public read %s %s returned 401", tc.method, tc.path)
		}
		if rec.Code == http.StatusNotFound {
			t.Errorf("route %s %s not registered (404)", tc.method, tc.path)
		}
	}
}

// TestProtectedListingsWritesRequireAuth verifies listing writes are
// protected: without a Bearer token they must return 401.
func TestProtectedListingsWritesRequireAuth(t *testing.T) {
	mux := newMux(t)

	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/listings"},
		{http.MethodPatch, "/api/v1/listings/some-id"},
		{http.MethodPatch, "/api/v1/listings/some-id/status"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Errorf("expected 401 for %s %s without token, got %d", tc.method, tc.path, rec.Code)
		}
	}
}

// TestRouteCoverage verifies every registered route is actually reachable
// (not 404) and that public routes are not auth-protected. With a valid JWT,
// protected routes pass the middleware and hit the proxy, which fails
// upstream with 502 — both 502 (proxied) and 401 (public assertion) are
// acceptable outcomes as long as the route is registered.
func TestRouteCoverage(t *testing.T) {
	mux := newMux(t)

	access, _, err := sharedauth.GenerateTokensBasic("test-secret", "u1")
	if err != nil {
		t.Fatalf("generate access token: %v", err)
	}

	cases := []struct {
		method string
		path   string
		public bool
	}{
		{method: http.MethodPost, path: "/api/v1/auth/login", public: true},
		{method: http.MethodGet, path: "/api/v1/listings", public: true},
		{method: http.MethodGet, path: "/api/v1/listings/some-id", public: true},
		{method: http.MethodPost, path: "/api/v1/listings", public: false},
		{method: http.MethodPatch, path: "/api/v1/listings/some-id", public: false},
		{method: http.MethodPatch, path: "/api/v1/listings/some-id/status", public: false},
		{method: http.MethodPost, path: "/api/v1/listings/some-id/reports", public: false},
		{method: http.MethodPost, path: "/api/v1/listings/some-id/view", public: false},
		{method: http.MethodGet, path: "/api/v1/search", public: true},
		{method: http.MethodGet, path: "/api/v1/recommendations", public: true},
		{method: http.MethodGet, path: "/api/v1/me/viewed", public: false},
		{method: http.MethodPost, path: "/api/v1/media", public: false},
		{method: http.MethodGet, path: "/api/v1/media/some-id", public: false},
		{method: http.MethodGet, path: "/api/v1/categories", public: true},
		{method: http.MethodGet, path: "/api/v1/locations", public: true},
		{method: http.MethodGet, path: "/api/v1/locations/some-id/children", public: true},
		{method: http.MethodPost, path: "/api/v1/conversations", public: false},
		{method: http.MethodGet, path: "/api/v1/conversations", public: false},
		{method: http.MethodPost, path: "/api/v1/conversations/c1/messages", public: false},
		{method: http.MethodGet, path: "/api/v1/conversations/c1/messages", public: false},
		{method: http.MethodPost, path: "/api/v1/conversations/c1/attachments", public: false},
		{method: http.MethodGet, path: "/api/v1/conversations/c1/attachments/a1/thumb", public: false},
		{method: http.MethodGet, path: "/api/v1/ws?token=abc", public: true},
		{method: http.MethodGet, path: "/api/v1/trust/listings/lst-1", public: false},
		{method: http.MethodPost, path: "/api/v1/trust/suggest", public: false},
	}

	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		if !tc.public {
			req.Header.Set("Authorization", "Bearer "+access)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code == http.StatusNotFound {
			t.Errorf("route %s %s not registered (404)", tc.method, tc.path)
		}
		if tc.public && rec.Code == http.StatusUnauthorized {
			t.Errorf("public route %s %s returned 401", tc.method, tc.path)
		}
	}
}

// TestTrustScoreAdminOnly verifies GET /api/v1/trust/listings/{id} requires an
// admin token: a normal user gets 403, an admin passes the middleware (then
// the proxy fails upstream with 502 in tests — acceptable).
func TestTrustScoreAdminOnly(t *testing.T) {
	mux := newMux(t)

	userTok, _, err := sharedauth.GenerateTokensBasic("test-secret", "u1")
	if err != nil {
		t.Fatalf("user token: %v", err)
	}
	adminTok, _, err := sharedauth.GenerateTokens("test-secret", "admin-1", sharedauth.RoleAdmin, sharedauth.AccountTypePerson, true)
	if err != nil {
		t.Fatalf("admin token: %v", err)
	}

	t.Run("normal user forbidden", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/trust/listings/lst-1", nil)
		req.Header.Set("Authorization", "Bearer "+userTok)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("code = %d, want 403", rec.Code)
		}
	})

	t.Run("admin passes middleware", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/trust/listings/lst-1", nil)
		req.Header.Set("Authorization", "Bearer "+adminTok)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code == http.StatusForbidden || rec.Code == http.StatusUnauthorized {
			t.Fatalf("admin rejected with %d", rec.Code)
		}
		// 502 (proxy failure in tests) proves the middleware let it through.
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("code = %d, want 502 (proxied)", rec.Code)
		}
	})
}

// TestTrustSuggestAnyAuthenticated verifies POST /api/v1/trust/suggest stays
// accessible to normal authenticated users (not admin-gated).
func TestTrustSuggestAnyAuthenticated(t *testing.T) {
	mux := newMux(t)
	userTok, _, err := sharedauth.GenerateTokensBasic("test-secret", "u1")
	if err != nil {
		t.Fatalf("user token: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/trust/suggest", nil)
	req.Header.Set("Authorization", "Bearer "+userTok)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code == http.StatusForbidden || rec.Code == http.StatusUnauthorized {
		t.Fatalf("suggest rejected for normal user: %d", rec.Code)
	}
}
