// Command server runs the listings service.
package main

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"time"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharedconfig "github.com/fv-fer/emptio/internal/pkg/config"
	"github.com/fv-fer/emptio/internal/pkg/serverutil"
	"github.com/fv-fer/emptio/services/listings/internal/handler"
	"github.com/fv-fer/emptio/services/listings/internal/publisher"
	"github.com/fv-fer/emptio/services/listings/internal/repository"
	"github.com/fv-fer/emptio/services/listings/internal/service"
)

var (
	repo *repository.PostgresRepository
	pub  *publisher.Publisher
	svc  *service.Service
)

func main() {
	if err := serverutil.Run(serverutil.Options{
		ServiceName: "listings",
		Routes:      registerRoutes,
		OnStart:     startSweeper,
		ShutdownHooks: []serverutil.ShutdownHook{
			func(context.Context) error {
				if repo != nil {
					repo.Close()
				}
				return nil
			},
			func(context.Context) error {
				if pub != nil {
					return pub.Close()
				}
				return nil
			},
		},
	}); err != nil {
		log.Fatal(err)
	}
}

// startSweeper launches the expiry sweeper: one pass now (so a restart does not
// wait a minute to catch up), then every LISTINGS_SWEEP_INTERVAL. The default is
// 60 s and `0` disables it — one-shot tools and tests must never sweep as a side
// effect of starting a process, and a deployment that wants the sweeper as a
// separate job can simply turn it off here and call `make sweep`.
//
// The pass itself is guarded by a Postgres advisory lock, so running this
// goroutine on every replica is safe: one sweeps, the others skip the tick.
func startSweeper(ctx context.Context, _ *sharedconfig.Config, logger *slog.Logger) error {
	raw := sharedconfig.Getenv("LISTINGS_SWEEP_INTERVAL", "60s")
	interval, err := time.ParseDuration(raw)
	if err != nil {
		// A malformed interval is a configuration error that would otherwise
		// silently expire nothing: refuse to start instead.
		return fmt.Errorf("LISTINGS_SWEEP_INTERVAL %q: %w", raw, err)
	}
	if interval <= 0 {
		logger.Warn("sweeper disabled", "LISTINGS_SWEEP_INTERVAL", raw)
		return nil
	}
	go func() {
		logger.Info("sweeper started", "interval", interval.String())
		// The zero time means "the database clock decides" — the deadlines and
		// the comparison happen in one statement, on one clock (D3).
		sweep := func() {
			if _, _, err := svc.SweepDue(ctx, time.Time{}); err != nil && ctx.Err() == nil {
				// The service already logs what it flipped; this is the failure
				// path (the database went away mid-pass).
				logger.Error("sweep", "error", err)
			}
		}
		sweep()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				sweep()
			}
		}
	}()
	return nil
}

func registerRoutes(mux *http.ServeMux, cfg *sharedconfig.Config, logger *slog.Logger) {
	ctx := context.Background()
	var err error
	repo, err = repository.NewPostgresRepository(ctx, sharedconfig.Getenv("DATABASE_URL", "postgres://emptio:emptio@localhost:5432/listings?sslmode=disable"))
	if err != nil {
		logger.Error("repository", "error", err)
		os.Exit(1)
	}
	pub, err = publisher.New(cfg.KafkaBrokers, cfg.SchemaRegistryURL)
	if err != nil {
		logger.Error("publisher", "error", err)
		os.Exit(1)
	}
	// SiteURL is the SITE (APP_BASE_URL, :3000) and not the gateway: the letters
	// this service asks for link to listings, and listings are pages the web app
	// serves. API_BASE_URL is the other origin, and the two are one setting
	// apart on purpose.
	svc = service.New(repo, pub, logger, service.Config{SiteURL: cfg.AppBaseURL})
	h := handler.New(svc)
	protected := sharedauth.AuthMiddleware(cfg.JWTSecret)
	// The moderation route is gated INSIDE the service as well as at the
	// gateway: this port is published on the host, and "the gateway checks it"
	// is not a security boundary.
	protectedAdmin := func(next http.Handler) http.Handler {
		return sharedauth.AuthMiddleware(cfg.JWTSecret)(sharedauth.AdminMiddleware(cfg.JWTSecret)(next))
	}

	mux.HandleFunc("GET /api/v1/listings", h.List)
	// The duration tiers are a literal path, so it wins over the {id} pattern
	// below (Go 1.22 mux precedence: the most specific pattern matches). The
	// reservation tiers are the same kind of public list, one path up.
	mux.HandleFunc("GET /api/v1/listings/durations", h.Durations)
	mux.HandleFunc("GET /api/v1/listings/reservation-options", h.ReservationOptions)
	// How many people saved these listings — PUBLIC, unlike every other saved
	// read: the number beside a heart is a fact about the listing, not about the
	// reader, and it is what a grid of cards draws in one request. A literal path
	// again, so it wins over {id} below.
	mux.HandleFunc("GET /api/v1/listings/save-counts", h.SaveCounts)
	// Reading one listing is public, but behind OPTIONAL auth: a token, when
	// present, is what tells the service whether the reader is the seller (a
	// removed listing's content is for its owner only).
	mux.Handle("GET /api/v1/listings/{id}", sharedauth.OptionalAuthMiddleware(cfg.JWTSecret)(http.HandlerFunc(h.Get)))
	// The listing's hold, as the CALLER sees it — so also optional auth: the
	// answer says whether the hold is theirs, and the listing page is a server
	// component with no token to offer.
	mux.Handle("GET /api/v1/listings/{id}/reservation", sharedauth.OptionalAuthMiddleware(cfg.JWTSecret)(http.HandlerFunc(h.Reservation)))
	mux.Handle("POST /api/v1/listings", protected(http.HandlerFunc(h.Create)))
	mux.Handle("PATCH /api/v1/listings/{id}", protected(http.HandlerFunc(h.Update)))
	mux.Handle("PATCH /api/v1/listings/{id}/status", protected(http.HandlerFunc(h.SetStatus)))
	mux.Handle("POST /api/v1/listings/{id}/renew", protected(http.HandlerFunc(h.Renew)))
	// Selling: the seller names the buyer (or says "somebody else"), and that
	// buyer — and only that buyer — confirms it afterwards.
	mux.Handle("POST /api/v1/listings/{id}/sale", protected(http.HandlerFunc(h.Sale)))
	mux.Handle("POST /api/v1/listings/{id}/confirm-sale", protected(http.HandlerFunc(h.ConfirmSale)))
	// Reserving a listing: a buyer asks, the seller answers. The seller's inbox
	// is the listing's own route (only its seller may read it), and the two
	// decisions are POSTs on the request — the seller's move, so the service
	// answers 404 to anybody else rather than confirming the row exists.
	mux.Handle("POST /api/v1/listings/{id}/reservations", protected(http.HandlerFunc(h.RequestReservation)))
	mux.Handle("GET /api/v1/listings/{id}/reservations", protected(http.HandlerFunc(h.Reservations)))
	mux.Handle("POST /api/v1/listings/{id}/reservations/{rid}/accept", protected(http.HandlerFunc(h.AcceptReservation)))
	mux.Handle("POST /api/v1/listings/{id}/reservations/{rid}/decline", protected(http.HandlerFunc(h.DeclineReservation)))
	mux.Handle("DELETE /api/v1/listings/{id}/reservations/{rid}", protected(http.HandlerFunc(h.WithdrawReservation)))
	// Saving a listing: the caller's own bookmarks, all four behind auth. The
	// ids route is a literal path, so it wins over {listingId} below.
	mux.Handle("GET /api/v1/me/saved-listings", protected(http.HandlerFunc(h.SavedListings)))
	mux.Handle("GET /api/v1/me/saved-listings/ids", protected(http.HandlerFunc(h.SavedIDs)))
	mux.Handle("PUT /api/v1/me/saved-listings/{listingId}", protected(http.HandlerFunc(h.SaveListing)))
	mux.Handle("DELETE /api/v1/me/saved-listings/{listingId}", protected(http.HandlerFunc(h.UnsaveListing)))
	mux.Handle("GET /api/v1/me/sales", protected(http.HandlerFunc(h.MySales)))
	mux.Handle("GET /api/v1/me/removal-quota", protected(http.HandlerFunc(h.RemovalQuota)))
	mux.Handle("PATCH /api/v1/listings/{id}/moderation", protectedAdmin(http.HandlerFunc(h.Moderate)))
	mux.Handle("POST /api/v1/listings/{id}/reports", protected(http.HandlerFunc(h.Report)))
	// Reading the reports is a moderator's job and the rows carry the reporters'
	// own words: the same gate as moderation, inside the service as well as at
	// the gateway.
	mux.Handle("GET /api/v1/listings/{id}/reports", protectedAdmin(http.HandlerFunc(h.Reports)))
	// The caller's OWN report on a listing: one boolean, used by the page to
	// render the button as already used.
	mux.Handle("GET /api/v1/listings/{id}/report", protected(http.HandlerFunc(h.MyReport)))
	mux.Handle("POST /api/v1/listings/{id}/view", protected(http.HandlerFunc(h.View)))
	mux.Handle("GET /api/v1/me/listings", protected(http.HandlerFunc(h.Mine)))

	// Public taxonomy endpoints (no auth) + public vehicle catalog.
	mux.HandleFunc("GET /api/v1/categories", h.ListCategories)
	mux.HandleFunc("GET /api/v1/categories/{id}/attributes", h.CategoryAttributes)
	mux.HandleFunc("GET /api/v1/categories/{id}/manufacturers", h.CategoryManufacturers)
	mux.HandleFunc("GET /api/v1/categories/{categoryId}/manufacturers/{manufacturerId}/models", h.ManufacturerModels)
	mux.HandleFunc("GET /api/v1/models/{id}/engines", h.ModelEngines)
	mux.HandleFunc("GET /api/v1/locations", h.ListCities)
	mux.HandleFunc("GET /api/v1/locations/counties", h.ListCounties)
	mux.HandleFunc("GET /api/v1/locations/{id}/children", h.ListNeighbourhoods)
	mux.HandleFunc("GET /api/v1/locations/{id}/streets", h.Streets)
}
