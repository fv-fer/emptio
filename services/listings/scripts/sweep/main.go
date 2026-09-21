// Command sweep runs one expiry pass over the listings table and exits.
//
// The service sweeps on a ticker (LISTINGS_SWEEP_INTERVAL, default 60 s); this
// is the same pass, once, on demand — so verifying that expiry works never
// means waiting for a deadline or for the next tick. It flips what is due
// (`active` → `expired`, and holidays that ended `paused` → `active`), then
// publishes the change for each affected listing so the search index follows.
//
// Run via `make sweep` (requires `make up`).
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/fv-fer/emptio/services/listings/internal/publisher"
	"github.com/fv-fer/emptio/services/listings/internal/repository"
	"github.com/fv-fer/emptio/services/listings/internal/service"
)

func main() {
	dsn := flag.String("dsn", envOr("DATABASE_URL", "postgres://emptio:emptio@localhost:5432/listings?sslmode=disable"), "postgres DSN")
	brokers := flag.String("brokers", envOr("KAFKA_BROKERS", "localhost:9092"), "kafka brokers (comma-separated)")
	srURL := flag.String("schema-registry", envOr("SCHEMA_REGISTRY_URL", "http://localhost:8081"), "schema registry URL")
	flag.Parse()

	ctx := context.Background()
	repo, err := repository.NewPostgresRepository(ctx, *dsn)
	if err != nil {
		log.Fatalf("repository: %v", err)
	}
	defer repo.Close()

	pub, err := publisher.New(strings.Split(*brokers, ","), *srURL)
	if err != nil {
		log.Fatalf("publisher: %v", err)
	}
	defer pub.Close()

	svc := service.New(repo, pub, slog.New(slog.NewJSONHandler(os.Stdout, nil)),
		service.Config{SiteURL: envOr("APP_BASE_URL", "http://localhost:3000")})
	// The zero instant means "the database clock decides": the deadlines and the
	// comparison happen in one statement, on one clock. A one-shot run must not
	// introduce a second one.
	expired, resumed, err := svc.SweepDue(ctx, time.Time{})
	if err != nil {
		log.Fatalf("sweep failed: %v", err)
	}
	fmt.Printf("sweep: expired %d, resumed %d\n", expired, resumed)
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
