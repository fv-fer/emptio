// Command search-service runs the search HTTP API, consumes listing events
// into Meilisearch, records user.viewed events into the durable view-profile
// (Postgres) + dedup cache (Redis), and sweeps saved searches into alerts.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	// The alert sweep decides quiet hours in Europe/Zagreb, and the runtime
	// image is alpine: without this the tz database is simply absent and every
	// hour would be UTC. Embedding it costs a few hundred kilobytes and makes
	// the service's behaviour identical everywhere.
	_ "time/tzdata"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedconfig "github.com/fv-fer/emptio/internal/pkg/config"
	sharedredis "github.com/fv-fer/emptio/internal/pkg/redis"
	sharedsearch "github.com/fv-fer/emptio/internal/pkg/search"
	"github.com/fv-fer/emptio/internal/pkg/serverutil"
	"github.com/fv-fer/emptio/services/search-service/internal/consumer"
	"github.com/fv-fer/emptio/services/search-service/internal/handler"
	"github.com/fv-fer/emptio/services/search-service/internal/publisher"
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
	pub     *publisher.Publisher
	sweeper *service.Sweeper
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
				if pub != nil {
					if err := pub.Close(); err != nil {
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
	personal := service.NewPersonal(repo, redisCl, logger)

	// The alert sweep publishes search_alert_matched; notification-service
	// turns it into one letter and one push per device.
	p, err := publisher.New(cfg.KafkaBrokers, cfg.SchemaRegistryURL)
	if err != nil {
		logger.Error("publisher", "error", err)
		os.Exit(1)
	}
	pub = p
	sweeper = service.NewSweeper(svc, repo, pub, cfg.AppBaseURL,
		alertInterval(logger), quietHours(logger), logger)

	h := handler.New(svc, personal)

	mux.HandleFunc("GET /api/v1/search", h.Search)
	// Personal endpoints re-validate the JWT (the gateway only validates at
	// the edge) so the handler can read the user id from context.
	protected := sharedauth.AuthMiddleware(cfg.JWTSecret)
	// Recommendations accept anonymous visitors too (optional auth): without a
	// user the service falls back to the trending pool for the home page.
	mux.Handle("GET /api/v1/recommendations", sharedauth.OptionalAuthMiddleware(cfg.JWTSecret)(http.HandlerFunc(h.Recommendations)))
	mux.Handle("GET /api/v1/me/viewed", protected(http.HandlerFunc(h.Viewed)))

	// The listing page's "Slični oglasi" row: public, like the search it runs.
	mux.HandleFunc("GET /api/v1/search/similar", h.Similar)

	// "Remind me" and the search box's memory. Both are the caller's own.
	mux.Handle("GET /api/v1/me/saved-searches", protected(http.HandlerFunc(h.SavedSearches)))
	mux.Handle("POST /api/v1/me/saved-searches", protected(http.HandlerFunc(h.SavedSearches)))
	mux.Handle("PATCH /api/v1/me/saved-searches/{id}", protected(http.HandlerFunc(h.SavedSearch)))
	mux.Handle("DELETE /api/v1/me/saved-searches/{id}", protected(http.HandlerFunc(h.SavedSearch)))
	mux.Handle("GET /api/v1/me/recent-searches", protected(http.HandlerFunc(h.RecentSearches)))
	mux.Handle("POST /api/v1/me/recent-searches", protected(http.HandlerFunc(h.RecentSearches)))
	mux.Handle("DELETE /api/v1/me/recent-searches", protected(http.HandlerFunc(h.RecentSearches)))
	mux.Handle("POST /api/v1/me/recent-searches/forget", protected(http.HandlerFunc(h.ForgetRecentSearch)))
}

// alertInterval reads SEARCH_ALERT_INTERVAL (default 5m, 0 = off).
func alertInterval(logger *slog.Logger) time.Duration {
	raw := sharedconfig.Getenv("SEARCH_ALERT_INTERVAL", "5m")
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		logger.Warn("invalid SEARCH_ALERT_INTERVAL, using 5m", "value", raw)
		return 5 * time.Minute
	}
	return d
}

// quietHours reads SEARCH_ALERT_QUIET_HOURS ("22-7" by default) and the zone
// they are in. No alerts are published inside the window: a listing published
// at 03:00 is reported by the 07:00 sweep, which is a decision about letters,
// not about matches.
func quietHours(logger *slog.Logger) service.QuietHours {
	from, to := 22, 7
	raw := sharedconfig.Getenv("SEARCH_ALERT_QUIET_HOURS", "22-7")
	if a, b, ok := strings.Cut(raw, "-"); ok {
		f, errF := strconv.Atoi(strings.TrimSpace(a))
		t, errT := strconv.Atoi(strings.TrimSpace(b))
		if errF == nil && errT == nil && f >= 0 && f <= 23 && t >= 0 && t <= 23 {
			from, to = f, t
		} else {
			logger.Warn("invalid SEARCH_ALERT_QUIET_HOURS, using 22-7", "value", raw)
		}
	}
	zone := sharedconfig.Getenv("SEARCH_ALERT_TIMEZONE", "Europe/Zagreb")
	loc, err := time.LoadLocation(zone)
	if err != nil {
		logger.Warn("unknown SEARCH_ALERT_TIMEZONE, quiet hours disabled", "value", zone, "error", err)
		return service.QuietHours{From: 0, To: 0}
	}
	return service.QuietHours{From: from, To: to, Loc: loc}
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
	if sweeper != nil {
		go sweeper.Run(ctx)
	}
	return nil
}
