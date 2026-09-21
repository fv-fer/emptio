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
	// Per-IP token bucket, sized for what a browser actually does: one page load
	// is eight or so requests and prefetching adds more, so a person reloading a
	// page must not read as a denial of service. Tighten per deployment with
	// RATE_LIMIT_PER_MINUTE / RATE_LIMIT_BURST — the numbers are per IP, and
	// behind compose every host request arrives from the same one.
	rl := sharedmiddleware.NewRateLimiter(
		sharedconfig.GetenvInt("RATE_LIMIT_PER_MINUTE", 600),
		sharedconfig.GetenvInt("RATE_LIMIT_BURST", 60),
	)
	authMw := sharedauth.AuthMiddleware(cfg.JWTSecret)
	adminMw := sharedauth.AdminMiddleware(cfg.JWTSecret)

	// Public auth routes (login/register): rate-limited only, no JWT.
	mux.Handle("/api/v1/auth/", rl.Middleware(
		newProxy(parseURL(cfg.AuthServiceURL))))
	// The public seller card behind "Prikaži broj" on a listing page — the one
	// cross-user read the product has (a buyer without an account must be able
	// to call about an ad), and therefore public and rate-limited only. Its own
	// proxy instance, like every other pattern here: a shared handler value can
	// silently drop one of two registrations.
	mux.Handle("GET /api/v1/sellers/{id}", rl.Middleware(
		newProxy(parseURL(cfg.AuthServiceURL))))

	// Public listing reads. Each pattern gets its own proxy instance (the
	// same-handler-value dual registration can silently drop one pattern).
	mux.Handle("GET /api/v1/listings", rl.Middleware(
		newProxy(parseURL(cfg.ListingsServiceURL))))
	// The duration tiers the sell page offers (public: they are part of the
	// product, not of someone's account), and the hold lengths the reservation
	// day picker offers — including the price it will show, which is why the
	// client renders this list rather than its own.
	mux.Handle("GET /api/v1/listings/durations", rl.Middleware(
		newProxy(parseURL(cfg.ListingsServiceURL))))
	mux.Handle("GET /api/v1/listings/reservation-options", rl.Middleware(
		newProxy(parseURL(cfg.ListingsServiceURL))))
	// How many people saved each of a row of listings. Public for the same
	// reason the two lists above are: the number is part of the listing, not of
	// somebody's account, and a signed-out visitor's cards show it too.
	mux.Handle("GET /api/v1/listings/save-counts", rl.Middleware(
		newProxy(parseURL(cfg.ListingsServiceURL))))
	// One listing is public, but behind OPTIONAL auth: a token, when present,
	// is what tells the service whether the reader is the seller — a removed
	// listing shows its content to nobody else. Anonymous visitors keep
	// working exactly as before.
	mux.Handle("GET /api/v1/listings/{id}", rl.Middleware(sharedauth.OptionalAuthMiddleware(cfg.JWTSecret)(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	// The listing's hold, as the CALLER sees it ("is it mine?"), so optional
	// auth again: a signed-out visitor still sees that the listing is reserved
	// and until when.
	mux.Handle("GET /api/v1/listings/{id}/reservation", rl.Middleware(sharedauth.OptionalAuthMiddleware(cfg.JWTSecret)(
		newProxy(parseURL(cfg.ListingsServiceURL)))))

	// Protected listing writes (JWT + rate-limited).
	mux.Handle("POST /api/v1/listings", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	mux.Handle("PATCH /api/v1/listings/{id}", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	mux.Handle("PATCH /api/v1/listings/{id}/status", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	// "Objavi ponovno": republishing an expired listing, with a fresh duration.
	mux.Handle("POST /api/v1/listings/{id}/renew", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	// Selling and its confirmation: the seller marks the ad sold and may name
	// the buyer; that buyer confirms in the chat, which is what earns the
	// seller a verified sale.
	mux.Handle("POST /api/v1/listings/{id}/sale", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	mux.Handle("POST /api/v1/listings/{id}/confirm-sale", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	// Reserving: the buyer asks, the seller answers. The seller's inbox is the
	// listing's own route; the service refuses everybody else with a 404.
	mux.Handle("POST /api/v1/listings/{id}/reservations", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	mux.Handle("GET /api/v1/listings/{id}/reservations", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	mux.Handle("POST /api/v1/listings/{id}/reservations/{rid}/accept", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	mux.Handle("POST /api/v1/listings/{id}/reservations/{rid}/decline", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	mux.Handle("DELETE /api/v1/listings/{id}/reservations/{rid}", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	mux.Handle("GET /api/v1/me/sales", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	mux.Handle("GET /api/v1/me/removal-quota", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	// Moderation is ADMIN-ONLY and is the one listing route a seller cannot
	// call: suspending, approving and rejecting are a moderator's decisions
	// (the service checks the role again on its own port).
	mux.Handle("PATCH /api/v1/listings/{id}/moderation", rl.Middleware(authMw(adminMw(
		newProxy(parseURL(cfg.ListingsServiceURL))))))
	mux.Handle("POST /api/v1/listings/{id}/reports", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	// Reading a listing's reports is a moderator's job too — the rows quote the
	// people who filed them.
	mux.Handle("GET /api/v1/listings/{id}/reports", rl.Middleware(authMw(adminMw(
		newProxy(parseURL(cfg.ListingsServiceURL))))))
	// The caller's own report on a listing — one boolean, for the report button.
	mux.Handle("GET /api/v1/listings/{id}/report", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	mux.Handle("POST /api/v1/listings/{id}/view", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	// The seller's own listings (every status + unique-view counters) — JWT.
	mux.Handle("GET /api/v1/me/listings", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	// Saving a listing: the caller's own bookmarks. The ids route is listed
	// before the {listingId} patterns because a literal path wins in the mux
	// anyway — being explicit here keeps the read that takes a LIST of ids from
	// ever being mistaken for the one that takes a single id.
	mux.Handle("GET /api/v1/me/saved-listings", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	mux.Handle("GET /api/v1/me/saved-listings/ids", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	mux.Handle("PUT /api/v1/me/saved-listings/{listingId}", rl.Middleware(authMw(
		newProxy(parseURL(cfg.ListingsServiceURL)))))
	mux.Handle("DELETE /api/v1/me/saved-listings/{listingId}", rl.Middleware(authMw(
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
	// "Slični oglasi" on a listing page: the same public search, keyed by id.
	mux.Handle("GET /api/v1/search/similar", rl.Middleware(
		newProxy(parseURL(cfg.SearchServiceURL))))
	// "Remind me" and the search box's memory: the caller's own rows, JWT.
	mux.Handle("GET /api/v1/me/saved-searches", rl.Middleware(authMw(
		newProxy(parseURL(cfg.SearchServiceURL)))))
	mux.Handle("POST /api/v1/me/saved-searches", rl.Middleware(authMw(
		newProxy(parseURL(cfg.SearchServiceURL)))))
	mux.Handle("PATCH /api/v1/me/saved-searches/{id}", rl.Middleware(authMw(
		newProxy(parseURL(cfg.SearchServiceURL)))))
	mux.Handle("DELETE /api/v1/me/saved-searches/{id}", rl.Middleware(authMw(
		newProxy(parseURL(cfg.SearchServiceURL)))))
	mux.Handle("GET /api/v1/me/recent-searches", rl.Middleware(authMw(
		newProxy(parseURL(cfg.SearchServiceURL)))))
	mux.Handle("POST /api/v1/me/recent-searches", rl.Middleware(authMw(
		newProxy(parseURL(cfg.SearchServiceURL)))))
	mux.Handle("DELETE /api/v1/me/recent-searches", rl.Middleware(authMw(
		newProxy(parseURL(cfg.SearchServiceURL)))))
	mux.Handle("POST /api/v1/me/recent-searches/forget", rl.Middleware(authMw(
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
	// Reading state: the number the nav badge polls, and "I have read this
	// thread". Both are the caller's own; neither can name another person.
	mux.Handle("GET /api/v1/conversations/unread", rl.Middleware(authMw(
		newProxy(parseURL(cfg.MessagingServiceURL)))))
	mux.Handle("POST /api/v1/conversations/{id}/read", rl.Middleware(authMw(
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
	// "I kept the suggestion": a counter, any-authenticated like the suggestion
	// itself (it is the same person saying yes).
	mux.Handle("POST /api/v1/trust/suggest/{id}/accepted", rl.Middleware(authMw(
		newProxy(parseURL(cfg.TrustServiceURL)))))

	// Notifications: the settings a person owns are JWT-protected, and the
	// unsubscribe route is public because the reader follows it from an inbox —
	// the signed token in the query is the credential there (the same reason
	// the WebSocket route below validates its own token).
	mux.Handle("GET /api/v1/me/notification-prefs", rl.Middleware(authMw(
		newProxy(parseURL(cfg.NotificationServiceURL)))))
	mux.Handle("PUT /api/v1/me/notification-prefs", rl.Middleware(authMw(
		newProxy(parseURL(cfg.NotificationServiceURL)))))
	mux.Handle("GET /api/v1/me/devices", rl.Middleware(authMw(
		newProxy(parseURL(cfg.NotificationServiceURL)))))
	mux.Handle("POST /api/v1/me/devices", rl.Middleware(authMw(
		newProxy(parseURL(cfg.NotificationServiceURL)))))
	mux.Handle("DELETE /api/v1/me/devices/{token}", rl.Middleware(authMw(
		newProxy(parseURL(cfg.NotificationServiceURL)))))
	mux.Handle("GET /api/v1/notifications/unsubscribe", rl.Middleware(
		newProxy(parseURL(cfg.NotificationServiceURL))))
	mux.Handle("POST /api/v1/notifications/unsubscribe", rl.Middleware(
		newProxy(parseURL(cfg.NotificationServiceURL))))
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
