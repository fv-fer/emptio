// Command auth-service runs the auth HTTP service.
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharedconfig "github.com/fv-fer/emptio/internal/pkg/config"
	"github.com/fv-fer/emptio/internal/pkg/serverutil"
	"github.com/fv-fer/emptio/services/auth-service/internal/handler"
	"github.com/fv-fer/emptio/services/auth-service/internal/oauth"
	"github.com/fv-fer/emptio/services/auth-service/internal/publisher"
	"github.com/fv-fer/emptio/services/auth-service/internal/repository"
	"github.com/fv-fer/emptio/services/auth-service/internal/service"
)

// Package-level handles so shutdown hooks can close them (Routes runs before
// the server starts; hooks run during graceful shutdown).
var (
	repo *repository.PostgresRepository
	pub  *publisher.Publisher
)

func main() {
	err := serverutil.Run(serverutil.Options{
		ServiceName: "auth-service",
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
					pub.Close()
				}
				return nil
			},
		},
	})
	if err != nil {
		os.Exit(1)
	}
}

func registerRoutes(mux *http.ServeMux, cfg *sharedconfig.Config, logger *slog.Logger) {
	ctx := context.Background()

	r, err := repository.NewPostgresRepository(ctx, sharedconfig.Getenv("DATABASE_URL", "postgres://emptio:emptio@localhost:5432/auth?sslmode=disable"))
	if err != nil {
		logger.Error("repository init", "error", err)
		os.Exit(1)
	}
	repo = r

	p, err := publisher.New(cfg.KafkaBrokers, cfg.SchemaRegistryURL)
	if err != nil {
		logger.Error("publisher init", "error", err)
		os.Exit(1)
	}
	pub = p

	svc := service.New(repo, pub, oauth.NewVerifier(oauth.Config{
		GoogleClientID:    sharedconfig.Getenv("GOOGLE_CLIENT_ID", ""),
		FacebookAppID:     sharedconfig.Getenv("FACEBOOK_APP_ID", ""),
		FacebookAppSecret: sharedconfig.Getenv("FACEBOOK_APP_SECRET", ""),
	}), logger, cfg.JWTSecret, sharedconfig.Getenv("ADMIN_EMAILS", ""))
	h := handler.New(svc)

	// Public routes.
	mux.HandleFunc("POST /api/v1/auth/register", h.Register)
	mux.HandleFunc("POST /api/v1/auth/login", h.Login)
	mux.HandleFunc("POST /api/v1/auth/oauth", h.OAuth)
	mux.HandleFunc("POST /api/v1/auth/refresh", h.Refresh)

	// Protected route (JWT access token required).
	mux.Handle("GET /api/v1/auth/me", sharedauth.AuthMiddleware(cfg.JWTSecret)(http.HandlerFunc(h.Me)))
}
