package oauth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/fv-fer/emptio/services/auth-service/internal/oauth"
)

// rewriteTransport rewrites any request to the configured target, letting the
// verifier (whose endpoints are hardcoded provider URLs) hit an httptest
// server instead of the real Google/Facebook APIs.
type rewriteTransport struct {
	target *url.URL
}

func (t *rewriteTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r2 := r.Clone(r.Context())
	r2.URL.Scheme = t.target.Scheme
	r2.URL.Host = t.target.Host
	return http.DefaultTransport.RoundTrip(r2)
}

func newTestVerifier(t *testing.T, cfg oauth.Config, handler http.Handler) *oauth.Verifier {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse test server url: %v", err)
	}
	return oauth.NewVerifierWithClient(cfg, &http.Client{Transport: &rewriteTransport{target: u}})
}

// --- google ---

func googleHandler(t *testing.T, aud, email string) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tokeninfo" {
			t.Errorf("path = %q, want /tokeninfo", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sub": "google-sub-1", "email": email, "email_verified": "true",
			"name": "Alice", "aud": aud,
		})
	}
}

func TestVerifyGoogleAcceptsMatchingAudience(t *testing.T) {
	v := newTestVerifier(t, oauth.Config{GoogleClientID: "app-1"}, googleHandler(t, "app-1", "alice@gmail.com"))
	ident, err := v.Verify(context.Background(), "google", "tok")
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if ident.ProviderID != "google-sub-1" || ident.Email != "alice@gmail.com" || ident.Provider != "google" {
		t.Errorf("unexpected identity: %+v", ident)
	}
}

func TestVerifyGoogleRejectsForeignAudience(t *testing.T) {
	v := newTestVerifier(t, oauth.Config{GoogleClientID: "app-1"}, googleHandler(t, "evil-app", "alice@gmail.com"))
	if _, err := v.Verify(context.Background(), "google", "tok"); err != oauth.ErrInvalidToken {
		t.Fatalf("expected ErrInvalidToken for foreign aud, got %v", err)
	}
}

func TestVerifyGoogleNoClientIDAcceptsAnyAudience(t *testing.T) {
	// Dev mode: no client ID configured → audience not checked.
	v := newTestVerifier(t, oauth.Config{}, googleHandler(t, "anything", "alice@gmail.com"))
	if _, err := v.Verify(context.Background(), "google", "tok"); err != nil {
		t.Fatalf("verify without client id: %v", err)
	}
}

func TestVerifyGoogleUnverifiedEmailRejected(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sub": "google-sub-1", "email": "alice@gmail.com", "email_verified": "false",
			"name": "Alice", "aud": "app-1",
		})
	})
	v := newTestVerifier(t, oauth.Config{GoogleClientID: "app-1"}, h)
	if _, err := v.Verify(context.Background(), "google", "tok"); err != oauth.ErrInvalidToken {
		t.Fatalf("expected ErrInvalidToken for unverified email, got %v", err)
	}
}

// --- facebook ---

func facebookHandler(t *testing.T, appID string, valid bool) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/debug_token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{"is_valid": valid, "app_id": appID},
			})
		case "/me":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "fb-1", "name": "Bob", "email": "bob@example.com",
			})
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func TestVerifyFacebookAcceptsMatchingApp(t *testing.T) {
	v := newTestVerifier(t, oauth.Config{FacebookAppID: "app-1", FacebookAppSecret: "secret"},
		facebookHandler(t, "app-1", true))
	ident, err := v.Verify(context.Background(), "facebook", "tok")
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if ident.ProviderID != "fb-1" || ident.Email != "bob@example.com" || ident.Provider != "facebook" {
		t.Errorf("unexpected identity: %+v", ident)
	}
}

func TestVerifyFacebookRejectsForeignApp(t *testing.T) {
	v := newTestVerifier(t, oauth.Config{FacebookAppID: "app-1", FacebookAppSecret: "secret"},
		facebookHandler(t, "evil-app", true))
	if _, err := v.Verify(context.Background(), "facebook", "tok"); err != oauth.ErrInvalidToken {
		t.Fatalf("expected ErrInvalidToken for foreign app, got %v", err)
	}
}

func TestVerifyFacebookRejectsInvalidToken(t *testing.T) {
	v := newTestVerifier(t, oauth.Config{FacebookAppID: "app-1", FacebookAppSecret: "secret"},
		facebookHandler(t, "app-1", false))
	if _, err := v.Verify(context.Background(), "facebook", "tok"); err != oauth.ErrInvalidToken {
		t.Fatalf("expected ErrInvalidToken for invalid token, got %v", err)
	}
}

func TestVerifyFacebookNoCredentialsSkipsDebugToken(t *testing.T) {
	// Dev mode: no app credentials → debug_token not called, /me only.
	meOnly := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/me" {
			t.Errorf("path = %q, want /me only", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "fb-1", "name": "Bob", "email": "bob@example.com"})
	})
	v := newTestVerifier(t, oauth.Config{}, meOnly)
	if _, err := v.Verify(context.Background(), "facebook", "tok"); err != nil {
		t.Fatalf("verify without credentials: %v", err)
	}
}

// --- provider errors ---

func TestVerifyUnknownProvider(t *testing.T) {
	v := newTestVerifier(t, oauth.Config{}, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	if _, err := v.Verify(context.Background(), "twitter", "tok"); err != oauth.ErrUnknownProvider {
		t.Fatalf("expected ErrUnknownProvider, got %v", err)
	}
}

func TestVerifyProviderNon200IsInvalidToken(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_token"}`))
	})
	v := newTestVerifier(t, oauth.Config{}, h)
	if _, err := v.Verify(context.Background(), "google", "tok"); err != oauth.ErrInvalidToken {
		t.Fatalf("expected ErrInvalidToken on non-200, got %v", err)
	}
}

func TestVerifyMalformedBodyIsError(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`not-json`))
	})
	v := newTestVerifier(t, oauth.Config{}, h)
	_, err := v.Verify(context.Background(), "google", "tok")
	if err == nil || err == oauth.ErrInvalidToken || err == oauth.ErrUnknownProvider {
		t.Fatalf("expected decode error, got %v", err)
	}
	if !strings.Contains(err.Error(), "decode") {
		t.Fatalf("expected decode error mentioning decode, got %v", err)
	}
}
