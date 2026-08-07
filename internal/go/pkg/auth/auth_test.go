package auth_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
)

func TestTokenRoundTrip(t *testing.T) {
	access, refresh, err := sharedauth.GenerateTokens("secret", "user-42")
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

func TestWrongTokenTypeRejected(t *testing.T) {
	access, _, _ := sharedauth.GenerateTokens("secret", "user-42")
	if _, err := sharedauth.ValidateToken("secret", access, sharedauth.TokenRefresh); err == nil {
		t.Fatal("access token accepted as refresh")
	}
}

func TestWrongSecretRejected(t *testing.T) {
	access, _, _ := sharedauth.GenerateTokens("secret", "user-42")
	if _, err := sharedauth.ValidateToken("other", access, sharedauth.TokenAccess); err == nil {
		t.Fatal("token accepted with wrong secret")
	}
}

func TestAuthMiddleware(t *testing.T) {
	access, _, _ := sharedauth.GenerateTokens("secret", "user-42")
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
