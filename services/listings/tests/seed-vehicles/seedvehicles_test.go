package seedvehicles_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/fv-fer/emptio/services/listings/internal/repository"
	seedtaxonomy "github.com/fv-fer/emptio/services/listings/internal/seed-taxonomy"
	seedvehicles "github.com/fv-fer/emptio/services/listings/internal/seed-vehicles"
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
		for _, name := range []string{"TestBrand", "BrandOnly"} {
			_, _ = pool.Exec(ctx, `DELETE FROM engines WHERE model_id IN (SELECT id FROM models WHERE manufacturer_id IN (SELECT id FROM manufacturers WHERE name = $1))`, name)
			_, _ = pool.Exec(ctx, `DELETE FROM models WHERE manufacturer_id IN (SELECT id FROM manufacturers WHERE name = $1)`, name)
			_, _ = pool.Exec(ctx, `DELETE FROM category_manufacturers WHERE manufacturer_id IN (SELECT id FROM manufacturers WHERE name = $1)`, name)
			_, _ = pool.Exec(ctx, `DELETE FROM manufacturers WHERE name = $1`, name)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE id IN ('seedtest-moto-cat', 'seedtest-other-cat')`)
		_, _ = pool.Exec(ctx, `DELETE FROM category_attributes WHERE category_id IN ('seedtest-moto-cat', 'seedtest-other-cat')`)
	})
}

func TestUpsertForCategoryIdempotentAndEngines(t *testing.T) {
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
	for i := 0; i < 2; i++ { // twice: idempotent upsert
		if _, err := seedvehicles.UpsertForCategory(ctx, pool, file, "seedtest-moto-cat"); err != nil {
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

func TestUpsertForCategoryRejectsUnknownCategory(t *testing.T) {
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
	// A category that does not exist must fail (FK), nothing seeded.
	if _, err := seedvehicles.UpsertForCategory(ctx, pool, file, "no-such-cat"); err == nil {
		t.Fatal("unknown category must fail")
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM manufacturers WHERE name='TestBrand'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("failed upsert left %d manufacturer rows behind", n)
	}
}

func TestUpsertCategoryManufacturersRegistersBrandOnlyRows(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	cleanupCatalog(t, pool)

	// Unknown category id must fail.
	badCat := seedvehicles.CategoryManufacturers{Categories: map[string][]string{"no-such-cat": {"TestBrand"}}}
	if err := seedvehicles.UpsertCategoryManufacturers(ctx, pool, badCat); err == nil {
		t.Fatal("unknown category must fail")
	}
	if err := seedtaxonomy.Upsert(ctx, pool, []seedtaxonomy.CategoryDef{{ID: "seedtest-moto-cat", Name: "Test moto cat"}}); err != nil {
		t.Fatal(err)
	}

	// A brand with NO model file anywhere (brand-only category) must be
	// registered as a manufacturers row by the mapping itself.
	cm := seedvehicles.CategoryManufacturers{Categories: map[string][]string{"seedtest-moto-cat": {"BrandOnly"}}}
	if err := seedvehicles.UpsertCategoryManufacturers(ctx, pool, cm); err != nil {
		t.Fatalf("upsert brand-only mapping: %v", err)
	}
	var groupName string
	if err := pool.QueryRow(ctx, `SELECT group_name FROM manufacturers WHERE name='BrandOnly'`).Scan(&groupName); err != nil {
		t.Fatalf("BrandOnly row missing: %v", err)
	}
	if groupName != "seedtest-moto-cat" {
		t.Fatalf("BrandOnly group_name = %q, want seedtest-moto-cat", groupName)
	}
	mapped, err := repoFor(t, pool).ListCategoryManufacturers(ctx, "seedtest-moto-cat")
	if err != nil {
		t.Fatal(err)
	}
	if len(mapped) != 1 || mapped[0].Name != "BrandOnly" {
		t.Fatalf("mapped manufacturers = %+v", mapped)
	}
	// A brand already seeded from a model file keeps its file's group_name.
	vehFile, err := seedvehicles.ParseFile([]byte(sampleFile))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seedvehicles.UpsertForCategory(ctx, pool, vehFile, "seedtest-moto-cat"); err != nil {
		t.Fatalf("upsert model file: %v", err)
	}
	cm2 := seedvehicles.CategoryManufacturers{Categories: map[string][]string{"seedtest-moto-cat": {"BrandOnly", "TestBrand"}}}
	if err := seedvehicles.UpsertCategoryManufacturers(ctx, pool, cm2); err != nil {
		t.Fatalf("re-upsert mapping: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT group_name FROM manufacturers WHERE name='TestBrand'`).Scan(&groupName); err != nil {
		t.Fatal(err)
	}
	if groupName != "seedtest" {
		t.Fatalf("TestBrand group_name clobbered to %q, want seedtest", groupName)
	}
}

func repoFor(t *testing.T, pool *pgxpool.Pool) *repository.PostgresRepository {
	t.Helper()
	repo, err := repository.NewPostgresRepository(context.Background(), os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatalf("new repo: %v", err)
	}
	t.Cleanup(repo.Close)
	return repo
}

// ── per-category catalog files (seed/catalogs/<category>/*.json) ────────────

// Catalog files carry models only — no generations/engines — and are pinned
// to the category their seed directory names.
const catalogFile = `{
  "group": "seedtest",
  "makes": [
    {
      "name": "TestBrand",
      "models": [
        { "name": "Foldable" },
        { "name": "Slider" }
      ]
    }
  ]
}`

func TestSeedPathsPrefersEncrypted(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("bmw.json", `{"group":"bmw"}`)    // editing leftover plaintext
	write("bmw.json.enc", "ciphertext")     // canonical
	write("notes.txt", "stray, not a seed") // ignored
	write("solo.json", `{"group":"solo"}`)  // plaintext-only entry

	paths, err := seedvehicles.SeedPaths(dir)
	if err != nil {
		t.Fatalf("SeedPaths: %v", err)
	}
	if len(paths) != 2 {
		t.Fatalf("SeedPaths = %v, want 2 entries", paths)
	}
	// The ciphertext wins over its plaintext sibling; a plaintext-only file
	// is still listed (pre-encryption editing flow); stray files are not.
	want := []string{"bmw.json.enc", "solo.json"}
	for i, p := range paths {
		if filepath.Base(p) != want[i] {
			t.Fatalf("SeedPaths[%d] = %s, want %s", i, filepath.Base(p), want[i])
		}
	}
}

func TestUpsertForCategoryPinsCategoryAndSkipsEngines(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	repo, err := repository.NewPostgresRepository(ctx, os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatalf("new repo: %v", err)
	}
	defer repo.Close()
	cleanupCatalog(t, pool)

	if err := seedtaxonomy.Upsert(ctx, pool, []seedtaxonomy.CategoryDef{
		{ID: "seedtest-moto-cat", Name: "Test moto cat"},
		{ID: "seedtest-other-cat", Name: "Test other cat"},
	}); err != nil {
		t.Fatalf("upsert categories: %v", err)
	}

	file, err := seedvehicles.ParseFile([]byte(catalogFile))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // twice: idempotent upsert
		if _, err := seedvehicles.UpsertForCategory(ctx, pool, file, "seedtest-other-cat"); err != nil {
			t.Fatalf("upsert run %d: %v", i+1, err)
		}
	}

	var makes, models, engines int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM manufacturers WHERE name='TestBrand'`).Scan(&makes); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM models WHERE manufacturer_id = (SELECT id FROM manufacturers WHERE name='TestBrand') AND category_id='seedtest-other-cat'`).Scan(&models); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM engines WHERE model_id IN (SELECT id FROM models WHERE manufacturer_id = (SELECT id FROM manufacturers WHERE name='TestBrand'))`).Scan(&engines); err != nil {
		t.Fatal(err)
	}
	if makes != 1 || models != 2 || engines != 0 {
		t.Fatalf("after double upsert: makes=%d models=%d engines=%d, want 1/2/0", makes, models, engines)
	}

	// Every model row is pinned to the file's category, never another one.
	var manID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM manufacturers WHERE name='TestBrand'`).Scan(&manID); err != nil {
		t.Fatal(err)
	}
	inCat, err := repo.ListManufacturerModels(ctx, "seedtest-other-cat", manID)
	if err != nil {
		t.Fatal(err)
	}
	if len(inCat) != 2 || inCat[0].Name != "Foldable" || inCat[1].Name != "Slider" {
		t.Fatalf("models in pinned category = %+v", inCat)
	}
	other, err := repo.ListManufacturerModels(ctx, "seedtest-moto-cat", manID)
	if err != nil {
		t.Fatal(err)
	}
	if len(other) != 0 {
		t.Fatalf("models leaked into another category: %+v", other)
	}

	// The same manufacturer can carry engine-style models (cars files) in
	// another category via UpsertForCategory with that category — rows stay
	// separate per category (this is what lets Apple span phones + laptops).
	vehFile, err := seedvehicles.ParseFile([]byte(sampleFile))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seedvehicles.UpsertForCategory(ctx, pool, vehFile, "seedtest-moto-cat"); err != nil {
		t.Fatalf("upsert engine-carrying file: %v", err)
	}
	inMoto, err := repo.ListManufacturerModels(ctx, "seedtest-moto-cat", manID)
	if err != nil {
		t.Fatal(err)
	}
	if len(inMoto) != 1 || inMoto[0].Name != "Fastback" {
		t.Fatalf("models in vehicle category = %+v", inMoto)
	}
	inCat, err = repo.ListManufacturerModels(ctx, "seedtest-other-cat", manID)
	if err != nil {
		t.Fatal(err)
	}
	if len(inCat) != 2 {
		t.Fatalf("catalog models clobbered by vehicle upsert: %+v", inCat)
	}
}
