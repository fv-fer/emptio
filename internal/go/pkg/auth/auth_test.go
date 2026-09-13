package auth_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
)

func TestTokenRoundTrip(t *testing.T) {
	access, refresh, err := sharedauth.GenerateTokens("secret", "user-42", sharedauth.RoleUser, sharedauth.AccountTypePerson, true)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	uid, err := sharedauth.ValidateToken("secret", access, sharedauth.TokenAccess)
	if err != nil || uid != "user-42" {
		t.Fatalf("validate access: uid=%q err=%v", uid, err)
	}
	uid, err = sharedauth.ValidateToken("secret", refresh, sharedauth.TokenRefresh)
	if err != nil || uid != "user-42" {
		t.Fatalf("validate refresh: uid=%q err=%v", uid, err)
	}
}

func TestValidateUserReturnsRoleAndAccountType(t *testing.T) {
	access, _, err := sharedauth.GenerateTokens("secret", "user-42", sharedauth.RoleAdmin, sharedauth.AccountTypeBusiness, true)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	u, err := sharedauth.ValidateUser("secret", access, sharedauth.TokenAccess)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if u.ID != "user-42" || u.Role != sharedauth.RoleAdmin || u.AccountType != sharedauth.AccountTypeBusiness {
		t.Fatalf("user = %+v", u)
	}
}

// Tokens minted before roles existed (no role/act claims) default to
// user/person — old refresh tokens stay valid.
func TestValidateUserDefaultsMissingClaims(t *testing.T) {
	access, _, err := sharedauth.GenerateTokensBasic("secret", "user-42")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	u, err := sharedauth.ValidateUser("secret", access, sharedauth.TokenAccess)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if u.Role != sharedauth.RoleUser || u.AccountType != sharedauth.AccountTypePerson {
		t.Fatalf("user = %+v, want user/person defaults", u)
	}
}

func TestWrongTokenTypeRejected(t *testing.T) {
	access, _, _ := sharedauth.GenerateTokensBasic("secret", "user-42")
	if _, err := sharedauth.ValidateToken("secret", access, sharedauth.TokenRefresh); err == nil {
		t.Fatal("access token accepted as refresh")
	}
}

func TestWrongSecretRejected(t *testing.T) {
	access, _, _ := sharedauth.GenerateTokensBasic("secret", "user-42")
	if _, err := sharedauth.ValidateToken("other", access, sharedauth.TokenAccess); err == nil {
		t.Fatal("token accepted with wrong secret")
	}
}

func TestAuthMiddleware(t *testing.T) {
	access, _, _ := sharedauth.GenerateTokensBasic("secret", "user-42")
	mw := sharedauth.AuthMiddleware("secret")
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(sharedauth.UserIDFromContext(r.Context())))
	}))

	t.Run("valid", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req.Header.Set("Authorization", "Bearer "+access)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.String() != "user-42" {
			t.Fatalf("code=%d body=%q", rec.Code, rec.Body.String())
		}
	})

	t.Run("missing", func(t *testing.T) {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("code=%d want 401", rec.Code)
		}
	})
}

func TestOptionalAuthMiddleware(t *testing.T) {
	access, _, _ := sharedauth.GenerateTokensBasic("secret", "user-42")
	mw := sharedauth.OptionalAuthMiddleware("secret")
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(sharedauth.UserIDFromContext(r.Context())))
	}))

	t.Run("valid token injects user", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req.Header.Set("Authorization", "Bearer "+access)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.String() != "user-42" {
			t.Fatalf("code=%d body=%q", rec.Code, rec.Body.String())
		}
	})

	t.Run("missing token passes through", func(t *testing.T) {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
		if rec.Code != http.StatusOK || rec.Body.String() != "" {
			t.Fatalf("code=%d body=%q, want 200 with empty user", rec.Code, rec.Body.String())
		}
	})

	t.Run("invalid token passes through", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req.Header.Set("Authorization", "Bearer not-a-jwt")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.String() != "" {
			t.Fatalf("code=%d body=%q, want 200 with empty user", rec.Code, rec.Body.String())
		}
	})
}

func TestAdminMiddleware(t *testing.T) {
	adminTok, _, _ := sharedauth.GenerateTokens("secret", "admin-1", sharedauth.RoleAdmin, sharedauth.AccountTypePerson, true)
	userTok, _, _ := sharedauth.GenerateTokensBasic("secret", "user-1")

	// AdminMiddleware alone has no user in context (AuthMiddleware injects it).
	// Compose both like the gateway does.
	stack := sharedauth.AuthMiddleware("secret")(sharedauth.AdminMiddleware("secret")(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}),
	))

	t.Run("admin allowed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req.Header.Set("Authorization", "Bearer "+adminTok)
		rec := httptest.NewRecorder()
		stack.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("code=%d want 200", rec.Code)
		}
	})

	t.Run("normal user forbidden", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req.Header.Set("Authorization", "Bearer "+userTok)
		rec := httptest.NewRecorder()
		stack.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("code=%d want 403", rec.Code)
		}
	})
}
