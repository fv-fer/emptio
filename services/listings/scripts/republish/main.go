// Command republish re-emits every live listing as a listings.updated event so
// the search index picks up the coordinates the API currently resolves — today
// the deterministic per-listing pin spread (docs/plans/listing-pins.md), later
// a seller-placed or street-level pin.
//
// Why it is needed: a Meilisearch document (and the _geo the map pins and
// _geoRadius filters read) only changes when a listing is published. Every
// already-published listing therefore keeps its old point until it is
// re-published — which is this tool. Run it after any change to how pins are
// resolved (including a PinSpreadVersion bump). Idempotent: the consumer
// upserts, so re-running is safe.
//
// Run via `make republish` (requires `make up`).
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"os"
	"strings"

	"github.com/fv-fer/emptio/services/listings/internal/publisher"
	"github.com/fv-fer/emptio/services/listings/internal/repository"
	"github.com/fv-fer/emptio/services/listings/internal/service"
)

func main() {
	dsn := flag.String("dsn", envOr("DATABASE_URL", "postgres://emptio:emptio@localhost:5432/listings?sslmode=disable"), "postgres DSN")
	brokers := flag.String("brokers", envOr("KAFKA_BROKERS", "localhost:9092"), "kafka brokers (comma-separated)")
	srURL := flag.String("schema-registry", envOr("SCHEMA_REGISTRY_URL", "http://localhost:8081"), "schema registry URL")
	batch := flag.Int("batch", 200, "listings per page")
	flag.Parse()

	ctx := context.Background()
	repo, err := repository.NewPostgresRepository(ctx, *dsn)
	if err != nil {
		log.Fatalf("repository: %v", err)
	}
	defer repo.Close()

	// The real publisher: it registers the listing_event subjects at startup,
	// so a schema change is caught here rather than silently skipped.
	pub, err := publisher.New(strings.Split(*brokers, ","), *srURL)
	if err != nil {
		log.Fatalf("publisher: %v", err)
	}
	defer pub.Close()

	svc := service.New(repo, pub, slog.New(slog.NewJSONHandler(os.Stdout, nil)),
		service.Config{SiteURL: envOr("APP_BASE_URL", "http://localhost:3000")})
	n, err := svc.Republish(ctx, *batch)
	if err != nil {
		log.Fatalf("republish failed after %d listings: %v", n, err)
	}
	fmt.Printf("re-published %d listings\n", n)
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
