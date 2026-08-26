// Command server runs the media service.
package main

import (
	"context"
	"log"
	"log/slog"
	"net/http"
	"os"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharedconfig "github.com/fv-fer/emptio/internal/pkg/config"
	sharedmedia "github.com/fv-fer/emptio/internal/pkg/media"
	"github.com/fv-fer/emptio/internal/pkg/serverutil"
	sharedstorage "github.com/fv-fer/emptio/internal/pkg/storage"
	"github.com/fv-fer/emptio/services/media-service/internal/handler"
	"github.com/fv-fer/emptio/services/media-service/internal/publisher"
	"github.com/fv-fer/emptio/services/media-service/internal/repository"
	"github.com/fv-fer/emptio/services/media-service/internal/service"
)

var (
	repo *repository.PostgresRepository
	pub  *publisher.Publisher
)

func main() {
	if err := serverutil.Run(serverutil.Options{
		ServiceName: "media-service",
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
	repo, err = repository.NewPostgresRepository(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("repository", "error", err)
		os.Exit(1)
	}
	st, err := sharedstorage.New(cfg.MinioEndpoint, cfg.MinioAccessKey, cfg.MinioSecretKey, false)
	if err != nil {
		logger.Error("storage", "error", err)
		os.Exit(1)
	}
	pub, err = publisher.New(cfg.KafkaBrokers, cfg.SchemaRegistryURL)
	if err != nil {
		logger.Error("publisher", "error", err)
		os.Exit(1)
	}
	proc := sharedmedia.NewFFmpegProcessor()
	svc := service.New(repo, st, proc, pub, logger)
	h := handler.New(svc)
	protected := sharedauth.AuthMiddleware(cfg.JWTSecret)

	mux.Handle("POST /api/v1/media", protected(http.HandlerFunc(h.Upload)))
	mux.HandleFunc("GET /api/v1/media/{id}", h.Content)
	mux.HandleFunc("GET /api/v1/media/{id}/{size}", h.Content)
	mux.Handle("GET /api/v1/media/{id}/meta", protected(http.HandlerFunc(h.Get)))
}
