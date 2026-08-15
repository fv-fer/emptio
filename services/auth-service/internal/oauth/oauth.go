// Package oauth verifies Google/Facebook access tokens server-side and returns
// the provider identity (ID, email, name). The auth-service never trusts the
// client's claims about who they are — only the provider's response.
package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Identity is the verified provider account.
type Identity struct {
	Provider   string // "google" | "facebook"
	ProviderID string // Google "sub" / Facebook "id"
	Email      string
	Name       string
}

// ErrInvalidToken means the provider rejected or could not verify the token.
var ErrInvalidToken = errors.New("invalid oauth token")

// ErrUnknownProvider means the provider name is not supported.
var ErrUnknownProvider = errors.New("unknown oauth provider")

// Config carries the provider app credentials used for audience validation.
// Fields left empty disable the corresponding check (dev mode: any app's token
// is accepted). In production all three should be set.
type Config struct {
	GoogleClientID    string // reject Google tokens minted for other apps
	FacebookAppID     string // reject Facebook tokens from other apps
	FacebookAppSecret string // app secret for debug_token validation
}

// Verifier validates provider access tokens over HTTPS.
type Verifier struct {
	client *http.Client
	cfg    Config
}

// NewVerifier builds a verifier with a bounded HTTP client.
func NewVerifier(cfg Config) *Verifier {
	return &Verifier{client: &http.Client{Timeout: 10 * time.Second}, cfg: cfg}
}

// NewVerifierWithClient is the test-friendly constructor: callers inject their
// own HTTP client (e.g. one pointing at a stub provider server).
func NewVerifierWithClient(cfg Config, client *http.Client) *Verifier {
	return &Verifier{client: client, cfg: cfg}
}

// Verify checks the access token against the provider and returns the
// verified identity.
func (v *Verifier) Verify(ctx context.Context, provider, accessToken string) (Identity, error) {
	switch provider {
	case "google":
		return v.verifyGoogle(ctx, accessToken)
	case "facebook":
		return v.verifyFacebook(ctx, accessToken)
	default:
		return Identity{}, ErrUnknownProvider
	}
}

// verifyGoogle calls Google's tokeninfo endpoint, which validates the token
// and returns the profile. Requires a verified email for login. When a client
// ID is configured, tokens minted for a different app (aud mismatch) are
// rejected.
func (v *Verifier) verifyGoogle(ctx context.Context, accessToken string) (Identity, error) {
	u := "https://oauth2.googleapis.com/tokeninfo?" + url.Values{"access_token": {accessToken}}.Encode()
	var info struct {
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified string `json:"email_verified"`
		Name          string `json:"name"`
		Aud           string `json:"aud"`
	}
	if err := v.getJSON(ctx, u, &info); err != nil {
		return Identity{}, err
	}
	if info.Sub == "" || info.Email == "" || info.EmailVerified != "true" {
		return Identity{}, ErrInvalidToken
	}
	if v.cfg.GoogleClientID != "" && info.Aud != v.cfg.GoogleClientID {
		return Identity{}, ErrInvalidToken
	}
	return Identity{
		Provider:   "google",
		ProviderID: info.Sub,
		Email:      info.Email,
		Name:       info.Name,
	}, nil
}

// verifyFacebook calls the Graph API /me endpoint with the token. The email
// field is optional on Facebook (some accounts are phone-only), so a missing
// email is not fatal — the account links by facebook_id. When app credentials
// are configured, the token is first validated via debug_token so tokens from
// other apps are rejected.
func (v *Verifier) verifyFacebook(ctx context.Context, accessToken string) (Identity, error) {
	if v.cfg.FacebookAppID != "" && v.cfg.FacebookAppSecret != "" {
		if err := v.validateFacebookToken(ctx, accessToken); err != nil {
			return Identity{}, err
		}
	}
	u := "https://graph.facebook.com/me?" + url.Values{
		"access_token": {accessToken},
		"fields":       {"id,name,email"},
	}.Encode()
	var info struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	if err := v.getJSON(ctx, u, &info); err != nil {
		return Identity{}, err
	}
	if info.ID == "" {
		return Identity{}, ErrInvalidToken
	}
	return Identity{
		Provider:   "facebook",
		ProviderID: info.ID,
		Email:      info.Email,
		Name:       info.Name,
	}, nil
}

// validateFacebookToken checks via the debug_token endpoint that the token
// belongs to our app. The app access token is APP_ID|APP_SECRET.
func (v *Verifier) validateFacebookToken(ctx context.Context, accessToken string) error {
	u := "https://graph.facebook.com/debug_token?" + url.Values{
		"input_token":  {accessToken},
		"access_token": {v.cfg.FacebookAppID + "|" + v.cfg.FacebookAppSecret},
	}.Encode()
	var info struct {
		Data struct {
			IsValid bool   `json:"is_valid"`
			AppID   string `json:"app_id"`
		} `json:"data"`
	}
	if err := v.getJSON(ctx, u, &info); err != nil {
		return err
	}
	if !info.Data.IsValid || info.Data.AppID != v.cfg.FacebookAppID {
		return ErrInvalidToken
	}
	return nil
}

// getJSON GETs u and decodes the JSON body. A non-200 status is treated as an
// invalid token; a malformed response body is a hard error.
func (v *Verifier) getJSON(ctx context.Context, u string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fmt.Errorf("oauth request: %w", err)
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return fmt.Errorf("oauth provider: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ErrInvalidToken
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("oauth decode: %w", err)
	}
	return nil
}
