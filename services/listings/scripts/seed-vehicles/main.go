// Command seed-vehicles loads the encrypted vehicle catalog into the
// listings database: manufacturers → models → engines (from
// seed/vehicle-makes/*.json.enc) plus the curated category_manufacturers
// mapping (seed/category_manufacturers.json.enc). Run via `make seed-vehicles`
// (requires make up + SEED_PASSPHRASE in .env). Idempotent — safe to re-run.
//
// The mapping file is also the source of each model's category: a model row
// is pinned to the (single) category its make is mapped to, so databases
// created before models.category_id existed get backfilled on the first run
// and the column is finally set NOT NULL once every row carries a category.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/fv-fer/emptio/internal/pkg/seedencrypt"
	"github.com/fv-fer/emptio/services/listings/internal/seed-vehicles"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	dir := flag.String("dir", "/seed/vehicle-makes", "directory of encrypted per-make JSON files")
	categoryMap := flag.String("category-map", "/seed/category_manufacturers.json.enc", "encrypted category → manufacturers mapping")
	dsn := flag.String("dsn", envOr("DATABASE_URL", "postgres://emptio:emptio@localhost:5432/listings?sslmode=disable"), "postgres DSN")
	flag.Parse()

	passphrase := os.Getenv("SEED_PASSPHRASE")
	if passphrase == "" {
		log.Fatal("SEED_PASSPHRASE is not set (add it to .env — see .env.example)")
	}

	pool, err := pgxpool.New(context.Background(), *dsn)
	if err != nil {
		log.Fatalf("pool: %v", err)
	}
	defer pool.Close()
	ctx := context.Background()

	// The mapping file (category → manufacturer names) is required: it
	// resolves each model's category and drives the backfill below.
	mappingData, err := seedencrypt.ReadFile(*categoryMap, passphrase)
	if err != nil {
		log.Fatalf("read %s: %v", *categoryMap, err)
	}
	cm, err := seedvehicles.ParseCategoryManufacturers(mappingData)
	if err != nil {
		log.Fatalf("parse %s: %v", *categoryMap, err)
	}
	if len(cm.Categories) == 0 {
		log.Fatalf("%s lists no categories", *categoryMap)
	}
	for categoryID := range cm.Categories {
		var known bool
		if err := pool.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM categories WHERE id = $1)`, categoryID).Scan(&known); err != nil {
			log.Fatalf("check category %s: %v", categoryID, err)
		}
		if !known {
			log.Fatalf("category_manufacturers: unknown category %q (run `make seed-taxonomy` first)", categoryID)
		}
	}

	// Invert the mapping (make → its categories). A make mapped to several
	// categories cannot be resolved per model without per-category model
	// files — refuse loudly instead of guessing.
	catsOf := map[string][]string{}
	for categoryID, names := range cm.Categories {
		for _, name := range names {
			catsOf[name] = append(catsOf[name], categoryID)
		}
	}
	var multi []string
	for name, cats := range catsOf {
		if len(cats) > 1 {
			multi = append(multi, name)
		}
	}
	if len(multi) > 0 {
		sort.Strings(multi)
		log.Fatalf("makes mapped to multiple categories (%s) need per-category model files", strings.Join(multi, ", "))
	}

	// Legacy databases (models existed before category_id): backfill every
	// NULL row from its make's single mapped category, then require a clean
	// slate — leftover NULLs mean a make dropped from the mapping.
	if err := backfillModelCategories(ctx, pool, catsOf); err != nil {
		log.Fatalf("backfill model categories: %v", err)
	}

	entries, err := os.ReadDir(*dir)
	if err != nil {
		log.Fatalf("read %s: %v", *dir, err)
	}
	// Pick one file per catalog entry: the encrypted *.json.enc is canonical;
	// a plaintext *.json next to it is only an editing leftover and must not
	// be processed twice (decrypting it would double every stat and could
	// diverge from the committed ciphertext).
	pathsByBase := map[string]string{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		switch {
		case strings.HasSuffix(name, ".json.enc"):
			pathsByBase[strings.TrimSuffix(name, ".enc")] = filepath.Join(*dir, name)
		case strings.HasSuffix(name, ".json"):
			if _, ok := pathsByBase[name]; !ok {
				pathsByBase[name] = filepath.Join(*dir, name)
			}
		}
	}
	paths := make([]string, 0, len(pathsByBase))
	for base := range pathsByBase {
		paths = append(paths, pathsByBase[base])
	}
	sort.Strings(paths)
	if len(paths) == 0 {
		log.Fatalf("no *.json files in %s", *dir)
	}

	// Every make in every file must resolve to exactly one category.
	fileCategories := func(file seedvehicles.EngineFile) (map[string]string, error) {
		out := map[string]string{}
		for _, mk := range file.Makes {
			if mk.Name == "" {
				continue
			}
			cats := catsOf[mk.Name]
			if len(cats) != 1 {
				return nil, fmt.Errorf("make %q maps to %d categories (want exactly 1)", mk.Name, len(cats))
			}
			out[mk.Name] = cats[0]
		}
		return out, nil
	}

	var total seedvehicles.Stats
	for _, p := range paths {
		data, err := seedencrypt.ReadFile(p, passphrase)
		if err != nil {
			log.Fatalf("read %s: %v", p, err)
		}
		file, err := seedvehicles.ParseFile(data)
		if err != nil {
			log.Fatalf("parse %s: %v", p, err)
		}
		makeCategories, err := fileCategories(file)
		if err != nil {
			log.Fatalf("categorize %s: %v", p, err)
		}
		stats, err := seedvehicles.Upsert(ctx, pool, file, makeCategories)
		if err != nil {
			log.Fatalf("upsert %s: %v", p, err)
		}
		total.Manufacturers += stats.Manufacturers
		total.Models += stats.Models
		total.Engines += stats.Engines
	}
	fmt.Printf("seeded vehicle catalog: %d manufacturers, %d models, %d engines\n",
		total.Manufacturers, total.Models, total.Engines)

	if err := seedvehicles.UpsertCategoryManufacturers(ctx, pool, cm); err != nil {
		log.Fatalf("upsert category manufacturers: %v", err)
	}
	fmt.Printf("seeded category_manufacturers: %d categories\n", len(cm.Categories))

	// From here on every model row carries a category — enforce it.
	if _, err := pool.Exec(ctx, `ALTER TABLE models ALTER COLUMN category_id SET NOT NULL`); err != nil {
		log.Fatalf("set models.category_id NOT NULL: %v", err)
	}
	fmt.Println("models.category_id: NOT NULL enforced")
}

// backfillModelCategories assigns category_id to legacy model rows (NULL)
// from their make's single mapped category, then verifies no NULLs remain.
func backfillModelCategories(ctx context.Context, pool *pgxpool.Pool, catsOf map[string][]string) error {
	var nulls int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM models WHERE category_id IS NULL`).Scan(&nulls); err != nil {
		return fmt.Errorf("count uncategorized models: %w", err)
	}
	if nulls == 0 {
		return nil
	}
	for makeName, cats := range catsOf {
		if len(cats) != 1 {
			continue // ambiguous legacy rows fail the NULL check below
		}
		if _, err := pool.Exec(ctx,
			`UPDATE models SET category_id = $1
			 WHERE category_id IS NULL AND manufacturer_id IN
			   (SELECT id FROM manufacturers WHERE name = $2)`,
			cats[0], makeName); err != nil {
			return fmt.Errorf("backfill %s: %w", makeName, err)
		}
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM models WHERE category_id IS NULL`).Scan(&nulls); err != nil {
		return fmt.Errorf("recount uncategorized models: %w", err)
	}
	if nulls > 0 {
		return fmt.Errorf("%d model(s) still have no category (their make is missing from category_manufacturers.json)", nulls)
	}
	return nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
