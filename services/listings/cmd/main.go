// Command server runs the listings service.
package main

import (
	"context"
	"log"
	"log/slog"
	"net/http"
	"os"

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
)

func main() {
	if err := serverutil.Run(serverutil.Options{
		ServiceName: "listings",
		Routes:      registerRoutes,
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
	svc := service.New(repo, pub, logger)
	h := handler.New(svc)
	protected := sharedauth.AuthMiddleware(cfg.JWTSecret)

	mux.HandleFunc("GET /api/v1/listings", h.List)
	mux.HandleFunc("GET /api/v1/listings/{id}", h.Get)
	mux.Handle("POST /api/v1/listings", protected(http.HandlerFunc(h.Create)))
	mux.Handle("PATCH /api/v1/listings/{id}", protected(http.HandlerFunc(h.Update)))
	mux.Handle("PATCH /api/v1/listings/{id}/status", protected(http.HandlerFunc(h.SetStatus)))
	mux.Handle("POST /api/v1/listings/{id}/reports", protected(http.HandlerFunc(h.Report)))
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
