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
		httputil.NewSingleHostReverseProxy(parseURL(cfg.AuthServiceURL))))

	// Public listing reads. Each pattern gets its own proxy instance (the
	// same-handler-value dual registration can silently drop one pattern).
	mux.Handle("GET /api/v1/listings", rl.Middleware(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.ListingsServiceURL))))
	mux.Handle("GET /api/v1/listings/{id}", rl.Middleware(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.ListingsServiceURL))))

	// Protected listing writes (JWT + rate-limited).
	mux.Handle("POST /api/v1/listings", rl.Middleware(authMw(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.ListingsServiceURL)))))
	mux.Handle("PATCH /api/v1/listings/{id}", rl.Middleware(authMw(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.ListingsServiceURL)))))
	mux.Handle("PATCH /api/v1/listings/{id}/status", rl.Middleware(authMw(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.ListingsServiceURL)))))
	mux.Handle("POST /api/v1/listings/{id}/reports", rl.Middleware(authMw(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.ListingsServiceURL)))))
	mux.Handle("POST /api/v1/listings/{id}/view", rl.Middleware(authMw(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.ListingsServiceURL)))))

	// Search is public (browse without login); media uploads are JWT-protected.
	mux.Handle("GET /api/v1/search", rl.Middleware(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.SearchServiceURL))))
	// Recommendations and viewed-history are personal → JWT.
	mux.Handle("GET /api/v1/recommendations", rl.Middleware(authMw(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.SearchServiceURL)))))
	mux.Handle("GET /api/v1/me/viewed", rl.Middleware(authMw(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.SearchServiceURL)))))
	mux.Handle("POST /api/v1/media", rl.Middleware(authMw(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.MediaServiceURL)))))
	// Listing photos are public marketplace content: the media service serves
	// bytes at {id} (default web variant) and {id}/{size}; metadata stays JWT.
	mux.Handle("GET /api/v1/media/", rl.Middleware(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.MediaServiceURL))))

	// Public taxonomy (categories tree + location hierarchy).
	mux.Handle("GET /api/v1/categories", rl.Middleware(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.ListingsServiceURL))))
	mux.Handle("GET /api/v1/categories/{id}/attributes", rl.Middleware(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.ListingsServiceURL))))
	mux.Handle("GET /api/v1/locations", rl.Middleware(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.ListingsServiceURL))))
	mux.Handle("GET /api/v1/locations/{id}/children", rl.Middleware(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.ListingsServiceURL))))

	// Messaging: REST is JWT-protected; the WebSocket route passes the token
	// in ?token= (WS cannot set headers), so it proxies without gateway auth
	// and lets messaging-service validate the token itself.
	mux.Handle("POST /api/v1/conversations", rl.Middleware(authMw(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.MessagingServiceURL)))))
	mux.Handle("GET /api/v1/conversations", rl.Middleware(authMw(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.MessagingServiceURL)))))
	mux.Handle("POST /api/v1/conversations/{id}/messages", rl.Middleware(authMw(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.MessagingServiceURL)))))
	mux.Handle("GET /api/v1/conversations/{id}/messages", rl.Middleware(authMw(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.MessagingServiceURL)))))
	mux.Handle("POST /api/v1/conversations/{id}/attachments", rl.Middleware(authMw(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.MessagingServiceURL)))))
	mux.Handle("GET /api/v1/conversations/{id}/attachments/{attID}/{size}", rl.Middleware(authMw(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.MessagingServiceURL)))))
	mux.Handle("GET /api/v1/ws", rl.Middleware(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.MessagingServiceURL))))

	// Trust scores are ADMIN-ONLY (moderation data); the live category
	// suggestion stays any-authenticated (used inside the create flow).
	mux.Handle("GET /api/v1/trust/listings/{id}", rl.Middleware(authMw(adminMw(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.TrustServiceURL))))))
	mux.Handle("POST /api/v1/trust/suggest", rl.Middleware(authMw(
		httputil.NewSingleHostReverseProxy(parseURL(cfg.TrustServiceURL)))))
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
