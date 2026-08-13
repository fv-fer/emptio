// Command search-service runs the search HTTP API and consumes listing events
// into Meilisearch.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedconfig "github.com/fv-fer/emptio/internal/pkg/config"
	sharedsearch "github.com/fv-fer/emptio/internal/pkg/search"
	"github.com/fv-fer/emptio/internal/pkg/serverutil"
	"github.com/fv-fer/emptio/services/search-service/internal/consumer"
	"github.com/fv-fer/emptio/services/search-service/internal/handler"
	"github.com/fv-fer/emptio/services/search-service/internal/service"
	"github.com/fv-fer/emptio/services/search-service/internal/taxonomy"
	"github.com/segmentio/kafka-go"
)

// Package-level handle so the shutdown hooks can close it (Routes runs before
// the server starts; hooks run during graceful shutdown).
var cons *consumer.Consumer

func main() {
	err := serverutil.Run(serverutil.Options{
		ServiceName: "search-service",
		Routes:      registerRoutes,
		OnStart:     startConsumer,
		ShutdownHooks: []serverutil.ShutdownHook{
			func(context.Context) error {
				if cons != nil {
					return cons.Close()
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

	// DLQ writer: poison messages are re-wrapped with the listing schema, so
	// register the DLQ subject under that schema for decodable DLQ payloads.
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

	taxStore := taxonomy.NewStore()
	cons = consumer.New(logger, cfg.KafkaBrokers, dlqWriter, dlqSchemaID, sc, taxStore)

	svc := service.New(sc, taxStore)
	h := handler.New(svc)

	mux.HandleFunc("GET /api/v1/search", h.Search)
}

// startConsumer ensures the index configuration, then runs the consumer loop
// in a goroutine until the server shuts down.
func startConsumer(ctx context.Context, cfg *sharedconfig.Config, logger *slog.Logger) error {
	if cons == nil {
		return errors.New("consumer not initialized")
	}
	if err := cons.EnsureIndex(ctx); err != nil {
		return fmt.Errorf("ensure index: %w", err)
	}
	go func() {
		if err := cons.Run(ctx); err != nil && ctx.Err() == nil {
			logger.Error("consumer stopped", "error", err)
		}
	}()
	return nil
}
