// Command seed-taxonomy loads the canonical category + attribute schema
// definitions (schemas/category_attributes.json) and the canonical location
// hierarchy (locations.json) into the listings database, and publishes a
// taxonomy.changed event so downstream consumers (search) learn the
// per-category attribute schemas.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/fv-fer/emptio/services/listings/internal/seed-taxonomy"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	jsonPath := flag.String("schemas", "../../schemas/category_attributes.json", "canonical category attributes JSON")
	locationsPath := flag.String("locations", "", "canonical locations JSON (optional; e.g. ../../schemas/locations.json)")
	dsn := flag.String("dsn", envOr("DATABASE_URL", "postgres://emptio:emptio@localhost:5432/listings?sslmode=disable"), "postgres DSN")
	brokers := flag.String("brokers", envOr("KAFKA_BROKERS", "localhost:9092"), "kafka brokers (csv)")
	srURL := flag.String("schema-registry", envOr("SCHEMA_REGISTRY_URL", "http://localhost:8081"), "schema registry URL")
	flag.Parse()

	cats, err := seedtaxonomy.Load(*jsonPath)
	if err != nil {
		log.Fatal(err)
	}

	var locs []seedtaxonomy.LocationDef
	if *locationsPath != "" {
		locs, err = seedtaxonomy.LoadLocations(*locationsPath)
		if err != nil {
			log.Fatal(err)
		}
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, *dsn)
	if err != nil {
		log.Fatalf("pool: %v", err)
	}
	defer pool.Close()

	if err := seedtaxonomy.Upsert(ctx, pool, cats); err != nil {
		log.Fatalf("upsert: %v", err)
	}
	fmt.Printf("seeded %d categories\n", len(cats))

	if len(locs) > 0 {
		if err := seedtaxonomy.UpsertLocations(ctx, pool, locs); err != nil {
			log.Fatalf("upsert locations: %v", err)
		}
		fmt.Printf("seeded %d locations\n", len(locs))
	}

	if err := seedtaxonomy.Publish(ctx, *brokers, *srURL, cats); err != nil {
		log.Fatalf("publish taxonomy.changed: %v", err)
	}
	fmt.Println("published taxonomy.changed")
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
