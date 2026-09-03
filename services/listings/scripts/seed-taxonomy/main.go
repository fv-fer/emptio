// Command seed-taxonomy loads the canonical category + attribute schema
// definitions (seed/category_attributes.json.enc) and the canonical location
// hierarchy (seed/locations.json.enc) into the listings database, and
// publishes a taxonomy.changed event so downstream consumers (search) learn
// the per-category attribute schemas.
//
// The seed files are AES-GCM encrypted at rest (seedencrypt); the passphrase
// comes from SEED_PASSPHRASE (root .env, never committed).
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/fv-fer/emptio/internal/pkg/seedencrypt"
	"github.com/fv-fer/emptio/services/listings/internal/seed-taxonomy"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	jsonPath := flag.String("schemas", "seed/category_attributes.json.enc", "canonical (encrypted) category attributes JSON")
	locationsPath := flag.String("locations", "seed/locations.json.enc", "canonical (encrypted) locations JSON (optional; -locations '')")
	dsn := flag.String("dsn", envOr("DATABASE_URL", "postgres://emptio:emptio@localhost:5432/listings?sslmode=disable"), "postgres DSN")
	brokers := flag.String("brokers", envOr("KAFKA_BROKERS", "localhost:9092"), "kafka brokers (csv)")
	srURL := flag.String("schema-registry", envOr("SCHEMA_REGISTRY_URL", "http://localhost:8081"), "schema registry URL")
	flag.Parse()

	passphrase := os.Getenv("SEED_PASSPHRASE")
	if passphrase == "" {
		log.Fatal("SEED_PASSPHRASE is not set (add it to .env — see .env.example)")
	}

	data, err := seedencrypt.ReadFile(*jsonPath, passphrase)
	if err != nil {
		log.Fatalf("read %s: %v", *jsonPath, err)
	}
	cats, err := seedtaxonomy.ParseCategories(data)
	if err != nil {
		log.Fatal(err)
	}

	var locs []seedtaxonomy.LocationDef
	if *locationsPath != "" {
		data, err := seedencrypt.ReadFile(*locationsPath, passphrase)
		if err != nil {
			log.Fatalf("read %s: %v", *locationsPath, err)
		}
		locs, err = seedtaxonomy.ParseLocations(data)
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
