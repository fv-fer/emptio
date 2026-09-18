// Command trust-service runs the trust HTTP API and consumes listings.created
// events into fraud scores + category suggestions.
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
	"time"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedconfig "github.com/fv-fer/emptio/internal/pkg/config"
	"github.com/fv-fer/emptio/internal/pkg/serverutil"
	sharedstorage "github.com/fv-fer/emptio/internal/pkg/storage"
	"github.com/fv-fer/emptio/services/trust-service/internal/catalog"
	"github.com/fv-fer/emptio/services/trust-service/internal/consumer"
	"github.com/fv-fer/emptio/services/trust-service/internal/handler"
	"github.com/fv-fer/emptio/services/trust-service/internal/mediafetch"
	"github.com/fv-fer/emptio/services/trust-service/internal/metrics"
	"github.com/fv-fer/emptio/services/trust-service/internal/publisher"
	"github.com/fv-fer/emptio/services/trust-service/internal/repository"
	"github.com/fv-fer/emptio/services/trust-service/internal/scorer"
	"github.com/fv-fer/emptio/services/trust-service/internal/service"
	"github.com/fv-fer/emptio/services/trust-service/internal/vision"
	"github.com/segmentio/kafka-go"
)

// Package-level handles so the shutdown hooks can close them (Routes runs
// before the server starts; hooks run during graceful shutdown).
var (
	cons    *consumer.Consumer
	repCons *consumer.ReportConsumer
	pub     *publisher.Publisher
	repo    *repository.PostgresRepository
)

func main() {
	err := serverutil.Run(serverutil.Options{
		ServiceName: "trust-service",
		Routes:      registerRoutes,
		OnStart:     startConsumer,
		ShutdownHooks: []serverutil.ShutdownHook{
			func(context.Context) error {
				var errs []error
				if cons != nil {
					if err := cons.Close(); err != nil {
						errs = append(errs, err)
					}
				}
				if repCons != nil {
					if err := repCons.Close(); err != nil {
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
	repo = mustRepo(cfg, logger)
	pub = mustPublisher(cfg, logger)

	// DLQ writer: poison messages are listings, so register the DLQ subject
	// under the listing schema for decodable DLQ payloads.
	schemaJSON, err := sharedavro.SchemaJSON("listing_event")
	if err != nil {
		logger.Error("schema", "error", err)
		os.Exit(1)
	}
	dlqSchemaID, err := sharedavro.EnsureSubject(cfg.SchemaRegistryURL, "trust-service-dlq-value", schemaJSON)
	if err != nil {
		logger.Error("dlq subject", "error", err)
		os.Exit(1)
	}
	dlqWriter := &kafka.Writer{
		Addr:  kafka.TCP(cfg.KafkaBrokers...),
		Topic: "trust-service-dlq",
	}

	// Media fetcher: downloads the uploaded image for the live suggest call
	// (image-aware scoring). Not fatal if MinIO is misconfigured — suggestion
	// degrades to text-only rules.
	var media service.MediaFetcher
	if sc, err := sharedstorage.New(cfg.MinioEndpoint, cfg.MinioAccessKey, cfg.MinioSecretKey, false); err == nil {
		media = mediafetch.New(sc)
	} else {
		logger.Error("storage client", "error", err)
	}

	// The vision half of category suggestion. VISION_URL empty means the
	// feature is off: vision.New returns nil, the service keeps answering from
	// the title heuristic, and nothing else in this service changes. The model
	// runs on the machine with the GPU (vision/ in this repo is that half).
	visionClient := vision.New(cfg.VisionURL, cfg.VisionToken,
		time.Duration(cfg.VisionTimeoutMS)*time.Millisecond)
	metrics.SetVisionConfigured(visionClient != nil)
	if visionClient != nil {
		logger.Info("vision suggestion enabled", "url", cfg.VisionURL,
			"timeout_ms", cfg.VisionTimeoutMS, "min_confidence", cfg.VisionMinConfidence)
	} else {
		logger.Info("vision suggestion disabled (VISION_URL is empty): the title heuristic answers")
	}

	svc := service.New(repo, pub, scorer.New(), media, logger, service.Options{
		ReportThreshold: reportsThreshold(logger),
		Vision:          visionAdapter{visionClient},
		Catalog:         catalog.New(cfg.ListingsServiceURL),
		MinConfidence:   cfg.VisionMinConfidence,
		Observe:         metrics.Observe,
	})
	cons = consumer.New(logger, cfg.KafkaBrokers, dlqWriter, dlqSchemaID, svc)

	// Second consumer: listings.reported → threshold → trust.flagged. Its
	// DLQ payloads are report events, so the DLQ subject uses the report
	// schema.
	reportSchemaJSON, err := sharedavro.SchemaJSON("listing_report_event")
	if err != nil {
		logger.Error("report schema", "error", err)
		os.Exit(1)
	}
	repDLQSchemaID, err := sharedavro.EnsureSubject(cfg.SchemaRegistryURL, "trust-service-reports-dlq-value", reportSchemaJSON)
	if err != nil {
		logger.Error("report dlq subject", "error", err)
		os.Exit(1)
	}
	repDLQWriter := &kafka.Writer{
		Addr:  kafka.TCP(cfg.KafkaBrokers...),
		Topic: "trust-service-reports-dlq",
	}
	repCons = consumer.NewReportConsumer(logger, cfg.KafkaBrokers, repDLQWriter, repDLQSchemaID, svc)

	h := handler.New(svc)
	mux.HandleFunc("GET /api/v1/trust/listings/{id}", h.GetScore)
	mux.HandleFunc("POST /api/v1/trust/suggest", h.Suggest)
	// The seller kept the suggestion: the only honest measure of whether the
	// model helps (a good suggestion that is ignored is worth nothing).
	mux.HandleFunc("POST /api/v1/trust/suggest/{id}/accepted", h.AcceptedSuggestion)
}

// visionAdapter makes a possibly-nil *vision.Client satisfy service.Vision
// without the service having to know about nil-pointer method sets.
type visionAdapter struct{ c *vision.Client }

func (v visionAdapter) Suggest(ctx context.Context, image []byte, contentType string, leaves []vision.Category) (vision.Result, error) {
	if v.c == nil {
		return vision.Result{}, errors.New("vision: not configured")
	}
	return v.c.Suggest(ctx, image, contentType, leaves)
}

// probeVision polls the model server's /healthz so "the model PC is off" shows
// up on a dashboard instead of as a quiet drop in suggestions.
func probeVision(ctx context.Context, c *vision.Client, logger *slog.Logger) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := c.Health(probeCtx)
		cancel()
		metrics.SetVisionUp(err == nil)
		if err != nil {
			logger.Warn("vision health probe failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// reportsThreshold reads REPORTS_THRESHOLD (default 5); malformed values fall
// back to the default.
func reportsThreshold(logger *slog.Logger) int {
	raw := sharedconfig.Getenv("REPORTS_THRESHOLD", "5")
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		logger.Warn("invalid REPORTS_THRESHOLD, using 5", "value", raw)
		return 5
	}
	return n
}

// startConsumer runs the consumer loops in goroutines until shutdown.
func startConsumer(ctx context.Context, cfg *sharedconfig.Config, logger *slog.Logger) error {
	if cons == nil || repCons == nil {
		return errors.New("consumers not initialized")
	}
	go func() {
		if err := cons.Run(ctx); err != nil && ctx.Err() == nil {
			logger.Error("consumer stopped", "error", err)
		}
	}()
	go func() {
		if err := repCons.Run(ctx); err != nil && ctx.Err() == nil {
			logger.Error("report consumer stopped", "error", err)
		}
	}()
	// The vision health probe starts here rather than in registerRoutes: the
	// context that ends with the process lives here.
	if c := vision.New(cfg.VisionURL, cfg.VisionToken, time.Duration(cfg.VisionTimeoutMS)*time.Millisecond); c != nil {
		go probeVision(ctx, c, logger)
	}
	return nil
}

func mustRepo(cfg *sharedconfig.Config, logger *slog.Logger) *repository.PostgresRepository {
	r, err := repository.NewPostgresRepository(context.Background(), cfg.DatabaseURL)
	if err != nil {
		logger.Error("repository", "error", err)
		os.Exit(1)
	}
	return r
}

func mustPublisher(cfg *sharedconfig.Config, logger *slog.Logger) *publisher.Publisher {
	p, err := publisher.New(cfg.KafkaBrokers, cfg.SchemaRegistryURL)
	if err != nil {
		logger.Error("publisher", "error", err)
		os.Exit(1)
	}
	return p
}
