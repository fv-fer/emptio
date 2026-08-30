// Command search-service runs the search HTTP API, consumes listing events
// into Meilisearch, and records user.viewed events into the durable
// view-profile (Postgres) + dedup cache (Redis).
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedconfig "github.com/fv-fer/emptio/internal/pkg/config"
	sharedredis "github.com/fv-fer/emptio/internal/pkg/redis"
	sharedsearch "github.com/fv-fer/emptio/internal/pkg/search"
	"github.com/fv-fer/emptio/internal/pkg/serverutil"
	"github.com/fv-fer/emptio/services/search-service/internal/consumer"
	"github.com/fv-fer/emptio/services/search-service/internal/handler"
	"github.com/fv-fer/emptio/services/search-service/internal/repository"
	"github.com/fv-fer/emptio/services/search-service/internal/service"
	"github.com/fv-fer/emptio/services/search-service/internal/taxonomy"
	goredis "github.com/redis/go-redis/v9"
	"github.com/segmentio/kafka-go"
)

// Package-level handles so the shutdown hooks can close them (Routes runs
// before the server starts; hooks run during graceful shutdown).
var (
	cons    *consumer.Consumer
	viewsC  *consumer.ViewsConsumer
	repo    *repository.PostgresRepository
	redisCl *goredis.Client
)

func main() {
	err := serverutil.Run(serverutil.Options{
		ServiceName: "search-service",
		Routes:      registerRoutes,
		OnStart:     startConsumers,
		ShutdownHooks: []serverutil.ShutdownHook{
			func(context.Context) error {
				var errs []error
				if cons != nil {
					if err := cons.Close(); err != nil {
						errs = append(errs, err)
					}
				}
				if viewsC != nil {
					if err := viewsC.Close(); err != nil {
						errs = append(errs, err)
					}
				}
				if repo != nil {
					repo.Close()
				}
				if redisCl != nil {
					_ = redisCl.Close()
				}
				if len(errs) > 0 {
					return fmt.Errorf("close: %v", errs)
				}
				return nil
			},
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}

func registerRoutes(mux *http.ServeMux, cfg *sharedconfig.Config, logger *slog.Logger) {
	sc := sharedsearch.New(cfg.MeiliURL, cfg.MeiliAPIKey)

	// DLQ writer for the listing-scoring consumer: poison messages are
	// re-wrapped with the listing schema, so register the DLQ subject under
	// that schema for decodable DLQ payloads.
	schemaJSON, err := sharedavro.SchemaJSON("listing_event")
	if err != nil {
		logger.Error("schema", "error", err)
		os.Exit(1)
	}
	dlqSchemaID, err := sharedavro.EnsureSubject(cfg.SchemaRegistryURL, "search-service-dlq-value", schemaJSON)
	if err != nil {
		logger.Error("dlq subject", "error", err)
		os.Exit(1)
	}
	dlqWriter := &kafka.Writer{
		Addr:  kafka.TCP(cfg.KafkaBrokers...),
		Topic: "search-service-dlq",
	}

	// Views DLQ writer: poison messages are re-wrapped with the user_viewed
	// schema.
	viewsSchemaJSON, err := sharedavro.SchemaJSON("user_viewed_event")
	if err != nil {
		logger.Error("views schema", "error", err)
		os.Exit(1)
	}
	viewsDlqSchemaID, err := sharedavro.EnsureSubject(cfg.SchemaRegistryURL, "search-service-views-dlq-value", viewsSchemaJSON)
	if err != nil {
		logger.Error("views dlq subject", "error", err)
		os.Exit(1)
	}
	viewsDlqWriter := &kafka.Writer{
		Addr:  kafka.TCP(cfg.KafkaBrokers...),
		Topic: "search-service-views-dlq",
	}

	taxStore := taxonomy.NewStore()
	cons = consumer.New(logger, cfg.KafkaBrokers, dlqWriter, dlqSchemaID, sc, taxStore)

	// Durable view-profile store + dedup cache. Fail hard: search now owns
	// the recommendation signal.
	ctx := context.Background()
	repo, err = repository.NewPostgresRepository(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("repository", "error", err)
		os.Exit(1)
	}
	redisCl, err = sharedredis.NewClient(cfg.RedisAddr, "")
	if err != nil {
		logger.Error("redis", "error", err)
		os.Exit(1)
	}
	viewsC = consumer.NewViewsConsumer(logger, cfg.KafkaBrokers, viewsDlqWriter, viewsDlqSchemaID, svcForViews(sc, taxStore))

	svc := service.New(sc, taxStore, repo, redisCl)
	h := handler.New(svc)

	mux.HandleFunc("GET /api/v1/search", h.Search)
	// Personal endpoints re-validate the JWT (the gateway only validates at
	// the edge) so the handler can read the user id from context.
	protected := sharedauth.AuthMiddleware(cfg.JWTSecret)
	// Recommendations accept anonymous visitors too (optional auth): without a
	// user the service falls back to the trending pool for the home page.
	mux.Handle("GET /api/v1/recommendations", sharedauth.OptionalAuthMiddleware(cfg.JWTSecret)(http.HandlerFunc(h.Recommendations)))
	mux.Handle("GET /api/v1/me/viewed", protected(http.HandlerFunc(h.Viewed)))
}

// svcForViews builds a minimal RecordView-only service for the views consumer
// (same backing store as the query service, without the query surface).
func svcForViews(sc *sharedsearch.Client, store *taxonomy.Store) *service.SearchService {
	return service.New(sc, store, repo, redisCl)
}

// startConsumers ensures the index configuration, then runs both consumer
// loops in goroutines until the server shuts down.
func startConsumers(ctx context.Context, cfg *sharedconfig.Config, logger *slog.Logger) error {
	if cons == nil || viewsC == nil {
		return errors.New("consumers not initialized")
	}
	// The taxonomy snapshot lives in Kafka; replay it from the beginning so
	// the in-memory store survives restarts (the group consumer resumes from
	// its committed offset and would never re-read it).
	if err := cons.WarmTaxonomy(ctx, cfg.KafkaBrokers); err != nil {
		return fmt.Errorf("warm taxonomy: %w", err)
	}
	if err := cons.EnsureIndex(ctx); err != nil {
		return fmt.Errorf("ensure index: %w", err)
	}
	go func() {
		if err := cons.Run(ctx); err != nil && ctx.Err() == nil {
			logger.Error("consumer stopped", "error", err)
		}
	}()
	go func() {
		if err := viewsC.Run(ctx); err != nil && ctx.Err() == nil {
			logger.Error("views consumer stopped", "error", err)
		}
	}()
	return nil
}
