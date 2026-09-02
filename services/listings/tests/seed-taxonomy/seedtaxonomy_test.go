package seedtaxonomy_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/fv-fer/emptio/services/listings/internal/repository"
	"github.com/fv-fer/emptio/services/listings/internal/seed-taxonomy"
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

	// apartments (Stanovi): rooms + floor + heating (with allowed values).
	defs, err := repo.GetCategoryAttributes(ctx, catID("apartments"))
	if err != nil {
		t.Fatalf("apartments attributes: %v", err)
	}
	byKey := map[string]model.AttributeDef{}
	for _, d := range defs {
		byKey[d.Key] = d
	}
	for _, k := range []string{"rooms", "floor", "heating", "has_elevator"} {
		if _, ok := byKey[k]; !ok {
			t.Fatalf("apartments schema missing %s: %+v", k, defs)
		}
	}
	if byKey["rooms"].Type != model.AttrTypeNumber || !byKey["rooms"].Required {
		t.Fatalf("rooms def = %+v", byKey["rooms"])
	}
	wantHeating := []string{"Gradska toplana", "Etažno plinsko", "Struja", "Dizalica topline", "Drva/Peleti"}
	if len(byKey["heating"].Values) != len(wantHeating) {
		t.Fatalf("heating values = %v, want %v", byKey["heating"].Values, wantHeating)
	}
	for i := range wantHeating {
		if byKey["heating"].Values[i] != wantHeating[i] {
			t.Fatalf("heating values = %v, want %v", byKey["heating"].Values, wantHeating)
		}
	}

	// houses: house_type is an enum.
	houses, err := repo.GetCategoryAttributes(ctx, catID("houses"))
	if err != nil {
		t.Fatalf("houses attributes: %v", err)
	}
	houseByKey := map[string]model.AttributeDef{}
	for _, d := range houses {
		houseByKey[d.Key] = d
	}
	wantHouseType := []string{"Samostojeća", "Dvojna", "U nizu"}
	if len(houseByKey["house_type"].Values) != len(wantHouseType) {
		t.Fatalf("house_type values = %v, want %v", houseByKey["house_type"].Values, wantHouseType)
	}

	// cars: resolves its full inherited schema — own body_type plus the
	// shared vehicle attrs (mileage_km, fuel, accident_free from
	// motor-vehicles) and the motors-level attrs (brand) two levels up.
	carsDefs, err := repo.GetCategoryAttributes(ctx, catID("cars"))
	if err != nil {
		t.Fatalf("cars attributes: %v", err)
	}
	carByKey := map[string]model.AttributeDef{}
	for _, d := range carsDefs {
		carByKey[d.Key] = d
	}
	for _, k := range []string{"brand", "year", "mileage_km", "fuel", "gearbox", "accident_free",
		"body_type", "power_hp", "drive_type", "emission_class", "upholstery", "owner_count",
		"parking_sensors", "towing_hitch",
		"headlights", "roof_type", "cruise_control", "has_navigation", "isofix",
		"seat_heating", "stability_control", "stand_heating",
		"airbags_count", "blind_spot_monitor", "lane_assist", "electric_seats",
		"tires_included", "has_warranty", "used_as_taxi", "accepts_exchange"} {
		if _, ok := carByKey[k]; !ok {
			t.Fatalf("cars schema missing inherited/own %s: %+v", k, carsDefs)
		}
	}
	if bt := carByKey["body_type"]; !bt.Required || bt.Type != model.AttrTypeString || len(bt.Values) == 0 {
		t.Fatalf("body_type def = %+v", bt)
	}
	if ec := carByKey["emission_class"]; len(ec.Values) == 0 || !ec.Searchable {
		t.Fatalf("emission_class def = %+v", ec)
	}
	// cars has a curated search_template: in_search only for the listed keys
	// (mileage_km is in it, seats_count is not), regardless of searchability.
	if !carByKey["mileage_km"].InSearch || carByKey["seats_count"].InSearch ||
		!carByKey["brand"].InSearch {
		t.Fatalf("cars in_search flags = %+v", carsDefs)
	}

	// motorcycles: own moto_drive plus the shared vehicle attrs inherited
	// through motor-vehicles.
	motoDefs, err := repo.GetCategoryAttributes(ctx, catID("motorcycles"))
	if err != nil {
		t.Fatalf("motorcycles attributes: %v", err)
	}
	motoByKey := map[string]model.AttributeDef{}
	for _, d := range motoDefs {
		motoByKey[d.Key] = d
	}
	for _, k := range []string{"brand", "year", "engine_size_cm3", "power_hp",
		"moto_type", "moto_drive", "seat_height_mm", "weight_kg",
		"abs_type", "quickshifter", "traction_control", "luggage_included"} {
		if _, ok := motoByKey[k]; !ok {
			t.Fatalf("motorcycles schema missing %s: %+v", k, motoDefs)
		}
	}
	if md := motoByKey["moto_drive"]; len(md.Values) != 3 || !md.Searchable {
		t.Fatalf("moto_drive def = %+v", md)
	}
	// motorcycles has no search_template: searchable attrs are exposed,
	// non-searchable ones are not.
	if !motoByKey["abs_type"].InSearch || motoByKey["seat_height_mm"].InSearch {
		t.Fatalf("motorcycles in_search flags = %+v", motoDefs)
	}

	// auto-parts must NOT inherit driving attrs from the vehicle branch:
	// it hangs directly under motors, not motor-vehicles.
	partDefs, err := repo.GetCategoryAttributes(ctx, catID("auto-parts"))
	if err != nil {
		t.Fatalf("auto-parts attributes: %v", err)
	}
	for _, d := range partDefs {
		switch d.Key {
		case "fuel", "gearbox", "mileage_km", "year", "headlights", "abs_type":
			t.Fatalf("auto-parts should not inherit vehicle attr %s: %+v", d.Key, partDefs)
		}
	}

	// trucks: own commercial specifics (brake_system, sleeper_cab) on top of
	// the shared vehicle set inherited through motor-vehicles.
	truckDefs, err := repo.GetCategoryAttributes(ctx, catID("trucks"))
	if err != nil {
		t.Fatalf("trucks attributes: %v", err)
	}
	truckByKey := map[string]model.AttributeDef{}
	for _, d := range truckDefs {
		truckByKey[d.Key] = d
	}
	for _, k := range []string{"year", "mileage_km", "payload_kg", "brake_system", "sleeper_cab", "fifth_wheel"} {
		if _, ok := truckByKey[k]; !ok {
			t.Fatalf("trucks schema missing %s: %+v", k, truckDefs)
		}
	}

	// New reference-aligned categories (willhaben/Njuškalo/Kleinanzeigen):
	// campers resolves its own + inherited attrs like any other leaf, and the
	// attribute additions to existing categories are present.
	for _, tc := range []struct {
		id    string
		attrs []string
	}{
		{"campers", []string{"camper_type", "berths_count"}},
		{"apartments", []string{"furnished", "orientation", "is_new_build"}},
		{"cars", []string{"has_carplay", "alloy_wheels", "emergency_brake_assist"}},
	} {
		defs, err := repo.GetCategoryAttributes(ctx, catID(tc.id))
		if err != nil {
			t.Fatalf("%s attributes: %v", tc.id, err)
		}
		byKey := map[string]model.AttributeDef{}
		for _, d := range defs {
			byKey[d.Key] = d
		}
		for _, k := range tc.attrs {
			if _, ok := byKey[k]; !ok {
				t.Fatalf("%s schema missing %s: %+v", tc.id, k, defs)
			}
		}
	}
	// motorcycles' moto_type covers the Njuškalo moped/quad branches.
	contains := func(vals []string, want string) bool {
		for _, v := range vals {
			if v == want {
				return true
			}
		}
		return false
	}
	if !contains(motoByKey["moto_type"].Values, "Moped do 45 km/h") ||
		!contains(motoByKey["moto_type"].Values, "Quad / ATV") {
		t.Fatalf("moto_type values = %v, want moped+quad", motoByKey["moto_type"].Values)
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
