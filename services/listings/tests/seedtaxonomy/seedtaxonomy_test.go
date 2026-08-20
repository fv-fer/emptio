package seedtaxonomy_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/fv-fer/emptio/services/listings/internal/repository"
	"github.com/fv-fer/emptio/services/listings/internal/seedtaxonomy"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestSplitCSV(t *testing.T) {
	got := seedtaxonomy.SplitCSV("localhost:9092, localhost:9093 ,,localhost:9094")
	want := []string{"localhost:9092", "localhost:9093", "localhost:9094"}
	if len(got) != len(want) {
		t.Fatalf("SplitCSV = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("SplitCSV = %v, want %v", got, want)
		}
	}
	if empty := seedtaxonomy.SplitCSV(""); len(empty) != 0 {
		t.Fatalf("SplitCSV(\"\") = %v, want empty", empty)
	}
}

// loadCanonical parses the canonical file, rewriting ids into the test
// namespace so these tests never touch the shared canonical categories the
// repo tests seed (self-FK deletions would corrupt that state).
func loadCanonical(t *testing.T) []seedtaxonomy.CategoryDef {
	t.Helper()
	path := filepath.Join("..", "..", "..", "..", "schemas", "category_attributes.json")
	cats, err := seedtaxonomy.Load(path)
	if err != nil {
		t.Fatalf("load canonical: %v", err)
	}
	for i := range cats {
		cats[i].ID = "seedtest-" + cats[i].ID
		if cats[i].ParentID != nil {
			p := "seedtest-" + *cats[i].ParentID
			cats[i].ParentID = &p
		}
	}
	return cats
}

func testPool(t *testing.T) (*pgxpool.Pool, string) {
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
	return pool, dsn
}

// cleanupCanonical removes the seedtest-* categories and attributes. Children
// are deleted before parents (self-FK), bottom-up.
func cleanupCanonical(t *testing.T, pool *pgxpool.Pool, cats []seedtaxonomy.CategoryDef) {
	t.Helper()
	t.Cleanup(func() {
		ctx := context.Background()
		for _, c := range cats {
			_, _ = pool.Exec(ctx, `DELETE FROM category_attributes WHERE category_id = $1`, c.ID)
		}
		for i := len(cats) - 1; i >= 0; i-- {
			_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE id = $1`, cats[i].ID)
		}
	})
}

// catID returns the test-namespace id for a canonical category.
func catID(name string) string { return "seedtest-" + name }

func TestUpsertCanonicalThenReadBack(t *testing.T) {
	pool, dsn := testPool(t)
	ctx := context.Background()
	// initSchema first (fresh-DB friendly), exactly like the real command flow
	// assumes a service has created the tables.
	repo, err := repository.NewPostgresRepository(ctx, dsn)
	if err != nil {
		t.Fatalf("new repo: %v", err)
	}
	defer repo.Close()

	cats := loadCanonical(t)
	cleanupCanonical(t, pool, cats)
	if err := seedtaxonomy.Upsert(ctx, pool, cats); err != nil {
		t.Fatalf("upsert canonical: %v", err)
	}

	// cars: own mileage_km + fuel + year (vehicles may also carry attrs from
	// other test runs, so assert containment not exact count).
	defs, err := repo.GetCategoryAttributes(ctx, catID("cars"))
	if err != nil {
		t.Fatalf("cars attributes: %v", err)
	}
	byKey := map[string]model.AttributeDef{}
	for _, d := range defs {
		byKey[d.Key] = d
	}
	for _, k := range []string{"mileage_km", "fuel", "year"} {
		if _, ok := byKey[k]; !ok {
			t.Fatalf("cars schema missing %s: %+v", k, defs)
		}
	}
	if byKey["mileage_km"].Type != model.AttrTypeNumber || !byKey["mileage_km"].Required {
		t.Fatalf("mileage_km def = %+v", byKey["mileage_km"])
	}
	wantFuel := []string{"diesel", "petrol", "electric", "hybrid"}
	if len(byKey["fuel"].Values) != len(wantFuel) {
		t.Fatalf("fuel values = %v, want %v", byKey["fuel"].Values, wantFuel)
	}
	for i := range wantFuel {
		if byKey["fuel"].Values[i] != wantFuel[i] {
			t.Fatalf("fuel values = %v, want %v", byKey["fuel"].Values, wantFuel)
		}
	}

	// flats: area_m2 + rooms + furnished.
	flats, err := repo.GetCategoryAttributes(ctx, catID("flats"))
	if err != nil {
		t.Fatalf("flats attributes: %v", err)
	}
	flatByKey := map[string]model.AttributeDef{}
	for _, d := range flats {
		flatByKey[d.Key] = d
	}
	for _, k := range []string{"area_m2", "rooms", "furnished"} {
		if _, ok := flatByKey[k]; !ok {
			t.Fatalf("flats schema missing %s: %+v", k, flats)
		}
	}
	if furnished := flatByKey["furnished"]; furnished.Type != model.AttrTypeBoolean || furnished.Required {
		t.Fatalf("furnished def = %+v", furnished)
	}

	// Root categories carry no attributes of their own but exist.
	exists, err := repo.CategoryExists(ctx, catID("realestate"))
	if err != nil {
		t.Fatalf("category exists: %v", err)
	}
	if !exists {
		t.Fatal("realestate should exist after upsert")
	}
}

func TestUpsertIdempotent(t *testing.T) {
	pool, dsn := testPool(t)
	ctx := context.Background()
	repo, err := repository.NewPostgresRepository(ctx, dsn)
	if err != nil {
		t.Fatalf("new repo: %v", err)
	}
	defer repo.Close()

	cats := loadCanonical(t)
	cleanupCanonical(t, pool, cats)
	if err := seedtaxonomy.Upsert(ctx, pool, cats); err != nil {
		t.Fatalf("first upsert: %v", err)
	}
	if err := seedtaxonomy.Upsert(ctx, pool, cats); err != nil {
		t.Fatalf("second upsert: %v", err)
	}
	defs, err := repo.GetCategoryAttributes(ctx, catID("cars"))
	if err != nil {
		t.Fatalf("cars attributes: %v", err)
	}
	byKey := map[string]model.AttributeDef{}
	for _, d := range defs {
		byKey[d.Key] = d
	}
	// Re-running the upsert must not duplicate or drop the canonical attrs.
	if _, ok := byKey["mileage_km"]; !ok {
		t.Fatalf("cars schema after re-run missing mileage_km: %+v", defs)
	}
	if _, ok := byKey["year"]; !ok {
		t.Fatalf("cars schema after re-run missing year: %+v", defs)
	}
}

// TestUpsertRequiresKnownCategory verifies the upsert rejects categories whose
// attributes reference an unknown parent (FK enforcement at the DB).
func TestUpsertRejectsUnknownParent(t *testing.T) {
	pool, _ := testPool(t)
	ctx := context.Background()
	cats := []seedtaxonomy.CategoryDef{
		{ID: fmt.Sprintf("orphan-%d", os.Getpid()), Name: "Orphan", ParentID: ptr("no-such-parent")},
	}
	if err := seedtaxonomy.Upsert(ctx, pool, cats); err == nil {
		t.Fatal("expected error upserting a category with an unknown parent")
	}
}

func ptr[T any](v T) *T { return &v }
