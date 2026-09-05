// Command seed-vehicles loads the encrypted manufacturer/model catalogs into
// the listings database: manufacturers → models → engines from
// seed/catalogs/<categoryId>/*.json.enc (cars, phones, laptops), plus the
// curated category_manufacturers mapping
// (seed/category_manufacturers.json.enc). Run via `make seed-vehicles`
// (requires make up + SEED_PASSPHRASE in .env). Idempotent — safe to re-run.
//
// A catalog file's DIRECTORY pins its category, so a manufacturer spanning
// several categories (Apple → phones + laptops) ships one model file per
// category; engine rows are created whenever a file carries generations —
// today only cars files do. Brand-only categories (no model files at all)
// are covered by the mapping file alone — UpsertCategoryManufacturers
// registers their manufacturers. Databases created before models.category_id
// existed get backfilled on the first run and the column is finally set NOT
// NULL once every row carries a category.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"

	"github.com/fv-fer/emptio/internal/pkg/seedencrypt"
	"github.com/fv-fer/emptio/services/listings/internal/seed-vehicles"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	catalogs := flag.String("catalogs", "/seed/catalogs", "directory of per-category catalog files (subdir = category id)")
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

	// The mapping file (category → manufacturer names) drives the brand-only
	// categories and the legacy backfill below.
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

	// Legacy databases (models existed before category_id): backfill every
	// NULL row from its make's single mapped category, then require a clean
	// slate — leftover NULLs mean a make dropped from the mapping.
	catsOf := map[string][]string{}
	for categoryID, names := range cm.Categories {
		for _, name := range names {
			catsOf[name] = append(catsOf[name], categoryID)
		}
	}
	if err := backfillModelCategories(ctx, pool, catsOf); err != nil {
		log.Fatalf("backfill model categories: %v", err)
	}

	// Categories that currently have model files — rows outside this set are
	// stale (a category demoted to brand-only, a dropped make) and pruned at
	// the end so re-runs converge to the seed files' content.
	modelCategories := map[string]bool{}

	// ── per-category model catalogs: subdir name = category id ───────────
	if stat, err := os.Stat(*catalogs); err != nil || !stat.IsDir() {
		log.Fatalf("catalogs dir %s not found (seed layout: seed/catalogs/<categoryId>/*.json.enc)", *catalogs)
	}
	catDirs, err := os.ReadDir(*catalogs)
	if err != nil {
		log.Fatalf("read %s: %v", *catalogs, err)
	}
	var catNames []string
	for _, e := range catDirs {
		if !e.IsDir() {
			log.Printf("catalogs: ignoring non-directory %s/%s", *catalogs, e.Name())
			continue
		}
		catNames = append(catNames, e.Name())
	}
	sort.Strings(catNames)

	var total seedvehicles.Stats
	var nCats int
	for _, cat := range catNames {
		var known bool
		if err := pool.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM categories WHERE id = $1)`, cat).Scan(&known); err != nil {
			log.Fatalf("check category %s: %v", cat, err)
		}
		if !known {
			log.Fatalf("catalog dir %q is not a known category (run `make seed-taxonomy` first)", cat)
		}
		catPaths, err := seedvehicles.SeedPaths(filepath.Join(*catalogs, cat))
		if err != nil {
			log.Fatalf("read %s: %v", filepath.Join(*catalogs, cat), err)
		}
		if len(catPaths) == 0 {
			continue
		}
		for _, p := range catPaths {
			data, err := seedencrypt.ReadFile(p, passphrase)
			if err != nil {
				log.Fatalf("read %s: %v", p, err)
			}
			file, err := seedvehicles.ParseFile(data)
			if err != nil {
				log.Fatalf("parse %s: %v", p, err)
			}
			stats, err := seedvehicles.UpsertForCategory(ctx, pool, file, cat)
			if err != nil {
				log.Fatalf("upsert %s: %v", p, err)
			}
			total.Manufacturers += stats.Manufacturers
			total.Models += stats.Models
			total.Engines += stats.Engines
		}
		modelCategories[cat] = true
		nCats++
	}
	if len(modelCategories) == 0 {
		log.Fatalf("no model catalog files found under %s — nothing to seed", *catalogs)
	}
	fmt.Printf("seeded %d category catalogs: %d manufacturers, %d models, %d engines\n",
		nCats, total.Manufacturers, total.Models, total.Engines)

	prunedEng, prunedModels, err := pruneStaleModels(ctx, pool, modelCategories)
	if err != nil {
		log.Fatalf("prune stale models: %v", err)
	}
	if prunedEng+prunedModels > 0 {
		fmt.Printf("pruned stale catalog rows: %d engines, %d models (no model file for their category)\n", prunedEng, prunedModels)
	}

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

// pruneStaleModels converges models/engines to the seed files: rows whose
// category currently ships no model file (demoted to brand-only, dropped
// from a catalog) are deleted. Manufacturers are kept — the curated mapping
// may still reference them.
func pruneStaleModels(ctx context.Context, pool *pgxpool.Pool, keep map[string]bool) (engines, models int64, err error) {
	keepIDs := make([]string, 0, len(keep))
	for id := range keep {
		keepIDs = append(keepIDs, id)
	}
	sort.Strings(keepIDs)
	if len(keepIDs) == 0 {
		return 0, 0, fmt.Errorf("no category has model files — refusing to prune the whole catalog")
	}
	// Engines first: they FK to models.
	ct, err := pool.Exec(ctx,
		`DELETE FROM engines WHERE model_id IN
		   (SELECT id FROM models WHERE NOT (category_id = ANY($1)))`, keepIDs)
	if err != nil {
		return 0, 0, fmt.Errorf("prune engines: %w", err)
	}
	engines = ct.RowsAffected()
	ct, err = pool.Exec(ctx,
		`DELETE FROM models WHERE NOT (category_id = ANY($1))`, keepIDs)
	if err != nil {
		return 0, 0, fmt.Errorf("prune models: %w", err)
	}
	models = ct.RowsAffected()
	return engines, models, nil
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
