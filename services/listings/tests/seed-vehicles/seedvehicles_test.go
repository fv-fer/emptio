package seedvehicles_test

import (
	"context"
	"os"
	"testing"

	"github.com/fv-fer/emptio/services/listings/internal/repository"
	"github.com/fv-fer/emptio/services/listings/internal/seed-taxonomy"
	"github.com/fv-fer/emptio/services/listings/internal/seed-vehicles"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ── normalization ───────────────────────────────────────────────────────────

func TestNormalizeFuel(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Gasoline", "Benzin"},
		{"Petrol", "Benzin"},
		{"Diesel", "Dizel"},
		{"Mild Hybrid Diesel", "Dizel"},
		{"Hybrid Gasoline", "Hibridni pogon"},
		{"Hybrid", "Hibridni pogon"},
		{"Mild Hybrid", "Hibridni pogon"},
		{"Plug-in Hybrid", "Plug-in hibrid"},
		{"Electric", "Elektro"},
		{"Natural Gas", "Benzin + CNG"},
		{"CNG", "Benzin + CNG"},
		{"Liquefied Petroleum Gas (LPG)", "Benzin + Plin (LPG)"},
		{"Ethanol", "Etanol (E85)"},
		{"Hydrogen Fuel Cell", ""},
		{"", ""},
		{"  Gasoline  ", "Benzin"}, // trimmed by caller (clean)
	}
	for _, c := range cases {
		if got := seedvehicles.NormalizeFuel(c.in); got != c.want {
			t.Errorf("NormalizeFuel(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestNormalizeGearbox(t *testing.T) {
	cases := []struct{ in, want string }{
		{"5-speed manual", "Ručni"},
		{"Manual, 6 Speed", "Ručni"},
		{"6-speed automatic", "Automatski"},
		{"7-speed automatic DSG", "Automatski"},
		{"CVT", "Automatski"},
		{"8-speed automatic (Steptronic)", "Automatski"},
		{"Semi-automatic", "Poluautomatski"},
		{"", ""},
		{"some weird gearbox", ""},
	}
	for _, c := range cases {
		if got := seedvehicles.NormalizeGearbox(c.in); got != c.want {
			t.Errorf("NormalizeGearbox(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestNormalizeDriveType(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Front Wheel Drive", "Prednji"},
		{"FWD", "Prednji"},
		{"Rear Wheel Drive", "Zadnji"},
		{"RWD", "Zadnji"},
		{"All Wheel Drive", "4x4 / AWD"},
		{"AWD", "4x4 / AWD"},
		{"4WD", "4x4 / AWD"},
		{"4MATIC", "4x4 / AWD"},
		{"", ""},
		{"", ""},
	}
	for _, c := range cases {
		if got := seedvehicles.NormalizeDriveType(c.in); got != c.want {
			t.Errorf("NormalizeDriveType(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// ── parsing ─────────────────────────────────────────────────────────────────

const sampleFile = `{
  "group": "seedtest",
  "makes": [
    {
      "name": "TestBrand",
      "models": [
        {
          "name": "Fastback",
          "yearStart": 2010,
          "yearEnd": null,
          "generations": [
            {
              "name": "Fastback 2010",
              "engines": [
                {
                  "label": "1.8L Manual RWD (140 HP)",
                  "fuelType": "Gasoline",
                  "cylinders": 4,
                  "displacementCc": 1798.0,
                  "powerHp": 140.0,
                  "torqueNm": 167,
                  "transmission": "5-speed manual",
                  "drivetrain": "Rear Wheel Drive",
                  "fuelEconomyCombinedL100": 7.4
                },
                {
                  "label": "Electric single-speed",
                  "fuelType": "Electric",
                  "cylinders": null,
                  "displacementCc": null,
                  "powerHp": 204,
                  "torqueNm": 310,
                  "transmission": "1-speed automatic",
                  "drivetrain": "All Wheel Drive",
                  "fuelEconomyCombinedL100": null
                }
              ]
            }
          ]
        }
      ]
    }
  ]
}`

func TestParseFile(t *testing.T) {
	f, err := seedvehicles.ParseFile([]byte(sampleFile))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if f.Group != "seedtest" || len(f.Makes) != 1 || f.Makes[0].Name != "TestBrand" {
		t.Fatalf("file = %+v", f)
	}
	mo := f.Makes[0].Models[0]
	if mo.Name != "Fastback" || mo.YearStart == nil || *mo.YearStart != 2010 || mo.YearEnd != nil {
		t.Fatalf("model = %+v", mo)
	}
	eng := mo.Generations[0].Engines
	if len(eng) != 2 {
		t.Fatalf("engines = %+v", eng)
	}
	if eng[0].FuelType == nil || *eng[0].FuelType != "Gasoline" || eng[0].TorqueNm == nil || *eng[0].TorqueNm != 167 {
		t.Fatalf("engine[0] = %+v", eng[0])
	}
	if eng[1].Cylinders != nil || eng[1].DisplacementCc != nil || eng[1].FuelEconomyCombinedL100 != nil {
		t.Fatalf("engine[1] nulls lost: %+v", eng[1])
	}
}

func TestParseFileRejectsMissingGroup(t *testing.T) {
	if _, err := seedvehicles.ParseFile([]byte(`{"makes": []}`)); err == nil {
		t.Fatal("missing group must fail")
	}
	if _, err := seedvehicles.ParseFile([]byte(`not json`)); err == nil {
		t.Fatal("invalid json must fail")
	}
}

func TestParseCategoryManufacturers(t *testing.T) {
	cm, err := seedvehicles.ParseCategoryManufacturers([]byte(`{"categories":{"cars":["Toyota","Volvo"]}}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(cm.Categories) != 1 || len(cm.Categories["cars"]) != 2 {
		t.Fatalf("cm = %+v", cm)
	}
}

// ── DB-backed (TEST_DATABASE_URL; skipped without make up) ──────────────────

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func cleanupCatalog(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = pool.Exec(ctx, `DELETE FROM engines WHERE model_id IN (SELECT id FROM models WHERE manufacturer_id IN (SELECT id FROM manufacturers WHERE name = 'TestBrand'))`)
		_, _ = pool.Exec(ctx, `DELETE FROM models WHERE manufacturer_id IN (SELECT id FROM manufacturers WHERE name = 'TestBrand')`)
		_, _ = pool.Exec(ctx, `DELETE FROM category_manufacturers WHERE manufacturer_id IN (SELECT id FROM manufacturers WHERE name = 'TestBrand')`)
		_, _ = pool.Exec(ctx, `DELETE FROM manufacturers WHERE name = 'TestBrand'`)
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE id IN ('seedtest-moto-cat', 'seedtest-other-cat')`)
		_, _ = pool.Exec(ctx, `DELETE FROM category_attributes WHERE category_id IN ('seedtest-moto-cat', 'seedtest-other-cat')`)
	})
}

func TestUpsertCatalogIdempotentAndMapping(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	// initSchema first (fresh-DB friendly), exactly like the real command flow.
	repo, err := repository.NewPostgresRepository(ctx, os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatalf("new repo: %v", err)
	}
	defer repo.Close()
	cleanupCatalog(t, pool)

	// Models reference categories (FK) — they must exist before the file
	// upsert, mirroring the seed-taxonomy-before-seed-vehicles order.
	if err := seedtaxonomy.Upsert(ctx, pool, []seedtaxonomy.CategoryDef{
		{ID: "seedtest-moto-cat", Name: "Test moto cat"},
		{ID: "seedtest-other-cat", Name: "Test other cat"},
	}); err != nil {
		t.Fatalf("upsert categories: %v", err)
	}

	file, err := seedvehicles.ParseFile([]byte(sampleFile))
	if err != nil {
		t.Fatal(err)
	}
	makeCats := map[string]string{"TestBrand": "seedtest-moto-cat"}
	for i := 0; i < 2; i++ { // twice: idempotent upsert
		if _, err := seedvehicles.Upsert(ctx, pool, file, makeCats); err != nil {
			t.Fatalf("upsert run %d: %v", i+1, err)
		}
	}

	var makes, models, engines int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM manufacturers WHERE name='TestBrand'`).Scan(&makes); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM models WHERE name='Fastback'`).Scan(&models); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM engines WHERE model_id = (SELECT id FROM models WHERE name='Fastback')`).Scan(&engines); err != nil {
		t.Fatal(err)
	}
	if makes != 1 || models != 1 || engines != 2 {
		t.Fatalf("after double upsert: makes=%d models=%d engines=%d, want 1/1/2", makes, models, engines)
	}

	// The model row is pinned to its make's category.
	var modelCat string
	if err := pool.QueryRow(ctx, `SELECT category_id FROM models WHERE name='Fastback'`).Scan(&modelCat); err != nil {
		t.Fatal(err)
	}
	if modelCat != "seedtest-moto-cat" {
		t.Fatalf("model category = %q, want seedtest-moto-cat", modelCat)
	}

	// Normalized values land in the engine row (attribute-key columns).
	var fuel, gearbox, drive string
	var cm3, hp, torque int
	err = pool.QueryRow(ctx, `SELECT fuel, gearbox, drive_type, engine_size_cm3, power_hp, torque_nm FROM engines WHERE label=$1`,
		"1.8L Manual RWD (140 HP)").Scan(&fuel, &gearbox, &drive, &cm3, &hp, &torque)
	if err != nil {
		t.Fatalf("engine row: %v", err)
	}
	if fuel != "Benzin" || gearbox != "Ručni" || drive != "Zadnji" || cm3 != 1798 || hp != 140 || torque != 167 {
		t.Fatalf("engine row = %s/%s/%s/%d/%d/%d", fuel, gearbox, drive, cm3, hp, torque)
	}

	// Model lists resolve per (category, manufacturer).
	var manID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM manufacturers WHERE name='TestBrand'`).Scan(&manID); err != nil {
		t.Fatal(err)
	}
	ms, err := repo.ListManufacturerModels(ctx, "seedtest-moto-cat", manID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 1 || ms[0].Name != "Fastback" || ms[0].CategoryID != "seedtest-moto-cat" {
		t.Fatalf("models in mapped category = %+v", ms)
	}
	other, err := repo.ListManufacturerModels(ctx, "seedtest-other-cat", manID)
	if err != nil {
		t.Fatal(err)
	}
	if len(other) != 0 {
		t.Fatalf("models leaked into another category: %+v", other)
	}

	cm := seedvehicles.CategoryManufacturers{Categories: map[string][]string{"seedtest-moto-cat": {"TestBrand"}}}
	if err := seedvehicles.UpsertCategoryManufacturers(ctx, pool, cm); err != nil {
		t.Fatalf("upsert mapping: %v", err)
	}
	mapped, err := repo.ListCategoryManufacturers(ctx, "seedtest-moto-cat")
	if err != nil {
		t.Fatal(err)
	}
	if len(mapped) != 1 || mapped[0].Name != "TestBrand" {
		t.Fatalf("mapped manufacturers = %+v", mapped)
	}

	// Re-running the mapping replaces, not duplicates.
	if err := seedvehicles.UpsertCategoryManufacturers(ctx, pool, cm); err != nil {
		t.Fatalf("re-upsert mapping: %v", err)
	}
	mapped, err = repo.ListCategoryManufacturers(ctx, "seedtest-moto-cat")
	if err != nil {
		t.Fatal(err)
	}
	if len(mapped) != 1 {
		t.Fatalf("mapping duplicated on re-run: %+v", mapped)
	}
}

func TestUpsertRejectsUnmappedOrUnknownCategory(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	cleanupCatalog(t, pool)

	if err := seedtaxonomy.Upsert(ctx, pool, []seedtaxonomy.CategoryDef{{ID: "seedtest-moto-cat", Name: "Test moto cat"}}); err != nil {
		t.Fatalf("upsert category: %v", err)
	}
	file, err := seedvehicles.ParseFile([]byte(sampleFile))
	if err != nil {
		t.Fatal(err)
	}
	// A make missing from the category mapping must fail (nothing seeded).
	if _, err := seedvehicles.Upsert(ctx, pool, file, map[string]string{}); err == nil {
		t.Fatal("unmapped make must fail")
	}
	// A mapping pointing at a category that does not exist must fail (FK).
	if _, err := seedvehicles.Upsert(ctx, pool, file, map[string]string{"TestBrand": "no-such-cat"}); err == nil {
		t.Fatal("unknown category must fail")
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM manufacturers WHERE name='TestBrand'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("failed upserts left %d manufacturer rows behind", n)
	}
}

func TestUpsertCategoryManufacturersRejectsUnknown(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	cleanupCatalog(t, pool)

	// Unknown category id must fail.
	badCat := seedvehicles.CategoryManufacturers{Categories: map[string][]string{"no-such-cat": {"TestBrand"}}}
	if err := seedvehicles.UpsertCategoryManufacturers(ctx, pool, badCat); err == nil {
		t.Fatal("unknown category must fail")
	}
	// Unknown manufacturer name must fail even for a known category.
	if err := seedtaxonomy.Upsert(ctx, pool, []seedtaxonomy.CategoryDef{{ID: "seedtest-moto-cat", Name: "Test moto cat"}}); err != nil {
		t.Fatal(err)
	}
	badMan := seedvehicles.CategoryManufacturers{Categories: map[string][]string{"seedtest-moto-cat": {"No-Such-Manufacturer"}}}
	if err := seedvehicles.UpsertCategoryManufacturers(ctx, pool, badMan); err == nil {
		t.Fatal("unknown manufacturer must fail")
	}
}
