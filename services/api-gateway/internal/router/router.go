// Package router registers the api-gateway reverse-proxy routes.
package router

import (
	"log"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharedconfig "github.com/fv-fer/emptio/internal/pkg/config"
	sharedmiddleware "github.com/fv-fer/emptio/internal/pkg/middleware"
)

// RegisterRoutes wires the gateway routes onto mux. Full-path forwarding with
// no rewrite: upstream services register their own /api/v1/... paths.
//
//	Listings reads are public (browse without login); writes are JWT-protected.
func RegisterRoutes(mux *http.ServeMux, cfg *sharedconfig.Config, _ *slog.Logger) {
	rl := sharedmiddleware.NewRateLimiter(100, 10)
	authMw := sharedauth.AuthMiddleware(cfg.JWTSecret)
	adminMw := sharedauth.AdminMiddleware(cfg.JWTSecret)

	// Public auth routes (login/register): rate-limited only, no JWT.
	mux.Handle("/api/v1/auth/", rl.Middleware(
		newProxy(parseURL(cfg.AuthServiceURL))))

	// Public listing reads. Each pattern gets its own proxy instance (the
	// same-handler-value dual registration can silently drop one pattern).
	mux.Handle("GET /api/v1/listings", rl.Middleware(
		newProxy(parseURL(cfg.ListingsServiceURL))))
	mux.Handle("GET /api/v1/listings/{id}", rl.Middleware(
		newProxy(parseURL(cfg.ListingsServiceURL))))

	// Protected listing writes (JWT + rate-limited).
	mux.Handle("POST /api/v1/listings", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	mux.Handle("PATCH /api/v1/listings/{id}", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	mux.Handle("PATCH /api/v1/listings/{id}/status", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	mux.Handle("POST /api/v1/listings/{id}/reports", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	mux.Handle("POST /api/v1/listings/{id}/view", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	// The seller's own listings (every status + unique-view counters) — JWT.
	mux.Handle("GET /api/v1/me/listings", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))

	// Search is public (browse without login); media uploads are JWT-protected.
	mux.Handle("GET /api/v1/search", rl.Middleware(
		newProxy(parseURL(cfg.SearchServiceURL))))
	// Recommendations are personal when a token is present (optional auth):
	// anonymous visitors fall back to the trending pool on the home page.
	mux.Handle("GET /api/v1/recommendations", rl.Middleware(sharedauth.OptionalAuthMiddleware(cfg.JWTSecret)(
		newProxy(parseURL(cfg.SearchServiceURL)))))
	// Viewed-history is personal → JWT.
	mux.Handle("GET /api/v1/me/viewed", rl.Middleware(authMw(
		newProxy(parseURL(cfg.SearchServiceURL)))))
	mux.Handle("POST /api/v1/media", rl.Middleware(authMw(
		newProxy(parseURL(cfg.MediaServiceURL)))))
	// Listing photos are public marketplace content: the media service serves
	// bytes at {id} (default web variant) and {id}/{size}; metadata stays JWT.
	mux.Handle("GET /api/v1/media/", rl.Middleware(
		newProxy(parseURL(cfg.MediaServiceURL))))

	// Public taxonomy (categories tree + location hierarchy) and the vehicle
	// catalog (manufacturers/models/engines) — all proxied to listings.
	mux.Handle("GET /api/v1/categories", rl.Middleware(
		newProxy(parseURL(cfg.ListingsServiceURL))))
	mux.Handle("GET /api/v1/categories/{id}/attributes", rl.Middleware(
		newProxy(parseURL(cfg.ListingsServiceURL))))
	mux.Handle("GET /api/v1/categories/{id}/manufacturers", rl.Middleware(
		newProxy(parseURL(cfg.ListingsServiceURL))))
	mux.Handle("GET /api/v1/categories/{categoryId}/manufacturers/{manufacturerId}/models", rl.Middleware(
		newProxy(parseURL(cfg.ListingsServiceURL))))
	mux.Handle("GET /api/v1/models/{id}/engines", rl.Middleware(
		newProxy(parseURL(cfg.ListingsServiceURL))))
	mux.Handle("GET /api/v1/locations", rl.Middleware(
		newProxy(parseURL(cfg.ListingsServiceURL))))
	mux.Handle("GET /api/v1/locations/counties", rl.Middleware(
		newProxy(parseURL(cfg.ListingsServiceURL))))
	mux.Handle("GET /api/v1/locations/{id}/children", rl.Middleware(
		newProxy(parseURL(cfg.ListingsServiceURL))))
	mux.Handle("GET /api/v1/locations/{id}/streets", rl.Middleware(
		newProxy(parseURL(cfg.ListingsServiceURL))))

	// Messaging: REST is JWT-protected; the WebSocket route passes the token
	// in ?token= (WS cannot set headers), so it proxies without gateway auth
	// and lets messaging-service validate the token itself.
	mux.Handle("POST /api/v1/conversations", rl.Middleware(authMw(
		newProxy(parseURL(cfg.MessagingServiceURL)))))
	mux.Handle("GET /api/v1/conversations", rl.Middleware(authMw(
		newProxy(parseURL(cfg.MessagingServiceURL)))))
	mux.Handle("POST /api/v1/conversations/{id}/messages", rl.Middleware(authMw(
		newProxy(parseURL(cfg.MessagingServiceURL)))))
	mux.Handle("GET /api/v1/conversations/{id}/messages", rl.Middleware(authMw(
		newProxy(parseURL(cfg.MessagingServiceURL)))))
	mux.Handle("POST /api/v1/conversations/{id}/attachments", rl.Middleware(authMw(
		newProxy(parseURL(cfg.MessagingServiceURL)))))
	mux.Handle("GET /api/v1/conversations/{id}/attachments/{attID}/{size}", rl.Middleware(authMw(
		newProxy(parseURL(cfg.MessagingServiceURL)))))
	mux.Handle("GET /api/v1/conversations/{id}/attachments/{attID}/{size}/raw", rl.Middleware(authMw(
		newProxy(parseURL(cfg.MessagingServiceURL)))))
	mux.Handle("GET /api/v1/ws", rl.Middleware(
		newProxy(parseURL(cfg.MessagingServiceURL))))

	// Trust scores are ADMIN-ONLY (moderation data); the live category
	// suggestion stays any-authenticated (used inside the create flow).
	mux.Handle("GET /api/v1/trust/listings/{id}", rl.Middleware(authMw(adminMw(
		newProxy(parseURL(cfg.TrustServiceURL))))))
	mux.Handle("POST /api/v1/trust/suggest", rl.Middleware(authMw(
		newProxy(parseURL(cfg.TrustServiceURL)))))
}

// newProxy builds the reverse proxy for an upstream. Upstream services run
// the shared CORS middleware themselves; their Access-Control-* headers are
// stripped here so the gateway's CORS layer stays the single source — a
// duplicated `Access-Control-Allow-Origin: *, *` makes browsers reject the
// whole response.
func newProxy(target *url.URL) *httputil.ReverseProxy {
	p := httputil.NewSingleHostReverseProxy(target)
	p.ModifyResponse = func(resp *http.Response) error {
		resp.Header.Del("Access-Control-Allow-Origin")
		resp.Header.Del("Access-Control-Allow-Methods")
		resp.Header.Del("Access-Control-Allow-Headers")
		resp.Header.Del("Access-Control-Expose-Headers")
		resp.Header.Del("Access-Control-Allow-Credentials")
		return nil
	}
	return p
}

// parseURL parses a proxy target URL, exiting on error: a malformed target
// is a fatal configuration error that can never succeed at runtime.
func parseURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil {
		log.Fatalf("api-gateway: invalid proxy target %q: %v", raw, err)
	}
	return u
}
