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

	// Converge: drop categories the seed file no longer defines (removed or
	// renamed categories) so re-runs converge to the file's content. A
	// category is kept while data still references it (listings rows, model
	// catalogs, child categories — stale children are removed first).
	if err := pruneStaleCategories(ctx, pool, cats); err != nil {
		log.Fatalf("prune stale categories: %v", err)
	}

	if len(locs) > 0 {
		if err := seedtaxonomy.UpsertLocations(ctx, pool, locs); err != nil {
			log.Fatalf("upsert locations: %v", err)
		}
		fmt.Printf("seeded %d locations\n", len(locs))
	}

	// Publish the DATABASE's category list, not the file's. A category the file
	// no longer defines is kept while listings reference it — and if the
	// snapshot omitted it, the search consumer could not route its documents:
	// they would quietly land in the legacy fallback index and disappear from
	// category search (found exactly that way: one listing in a kept category,
	// 35 rows against 34 documents). The file stays the authority on attributes;
	// the database is the authority on what exists.
	snapshot, err := seedtaxonomy.ListCategories(ctx, pool)
	if err != nil {
		log.Fatalf("read categories for the snapshot: %v", err)
	}
	if len(snapshot) > len(cats) {
		fmt.Printf("snapshot covers %d categories (%d from the file, %d kept in the database)\n",
			len(snapshot), len(cats), len(snapshot)-len(cats))
	}
	if err := seedtaxonomy.Publish(ctx, *brokers, *srURL, snapshot, locs); err != nil {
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

// pruneStaleCategories deletes categories missing from the seed file,
// deepest-first (a stale parent goes only after its stale children), after
// cleaning their category_attributes and category_manufacturers rows (both
// FK to categories with no cascade). Categories still referenced by listing
// rows or model catalogs are kept and reported.
func pruneStaleCategories(ctx context.Context, pool *pgxpool.Pool, cats []seedtaxonomy.CategoryDef) error {
	keep := make([]string, 0, len(cats))
	for _, c := range cats {
		keep = append(keep, c.ID)
	}
	var pruned int
	for {
		ids := []string{}
		rows, err := pool.Query(ctx, `
			SELECT c.id FROM categories c
			WHERE NOT (c.id = ANY($1))
			  AND NOT EXISTS (SELECT 1 FROM categories child WHERE child.parent_id = c.id)
			  AND NOT EXISTS (SELECT 1 FROM listings l WHERE l.category_id = c.id)
			  AND NOT EXISTS (SELECT 1 FROM models m WHERE m.category_id = c.id)`, keep)
		if err != nil {
			return fmt.Errorf("find stale categories: %w", err)
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return fmt.Errorf("scan stale category: %w", err)
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("read stale categories: %w", err)
		}
		if len(ids) == 0 {
			break
		}
		tx, err := pool.Begin(ctx)
		if err != nil {
			return fmt.Errorf("begin tx: %w", err)
		}
		for _, q := range []string{
			`DELETE FROM category_manufacturers WHERE category_id = ANY($1)`,
			`DELETE FROM category_attributes WHERE category_id = ANY($1)`,
			`DELETE FROM categories WHERE id = ANY($1)`,
		} {
			if _, err := tx.Exec(ctx, q, ids); err != nil {
				tx.Rollback(ctx) //nolint:errcheck
				return fmt.Errorf("prune stale categories: %w", err)
			}
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit prune: %w", err)
		}
		pruned += len(ids)
	}
	if pruned > 0 {
		fmt.Printf("pruned stale categories: %d\n", pruned)
	}
	var left int64
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM categories WHERE NOT (id = ANY($1))`, keep).Scan(&left); err != nil {
		return fmt.Errorf("count kept stale categories: %w", err)
	}
	if left > 0 {
		fmt.Printf("kept %d stale categor(y/ies) still referenced by listings, models or children\n", left)
	}
	return nil
}
