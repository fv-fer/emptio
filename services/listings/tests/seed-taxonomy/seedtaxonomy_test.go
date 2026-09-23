package seedtaxonomy_test

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/fv-fer/emptio/services/listings/internal/repository"
	seedtaxonomy "github.com/fv-fer/emptio/services/listings/internal/seed-taxonomy"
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

// str builds a *string (fixture helper).
func str(s string) *string { return &s }

// attrs builds a compact attribute definition.
func attrs(key, label, typ string, required, searchable bool, values []string) model.AttributeDef {
	return model.AttributeDef{Key: key, Label: label, Type: model.AttributeType(typ), Required: required, Searchable: searchable, Values: values}
}

// vehicleFixture is a small, self-contained stand-in for the (encrypted)
// canonical category_attributes.json: the motors branch with its vehicles
// subtree, the realestate branch, and auto-parts. It mirrors the properties
// the real canonical data asserts on (inheritance, enum values, curated
// search templates, card attrs).
func vehicleFixture() []seedtaxonomy.CategoryDef {
	def := func(categoryID, name string, parent *string, searchTemplate, cardAttrs []string, attributes []model.AttributeDef) seedtaxonomy.CategoryDef {
		return seedtaxonomy.CategoryDef{ID: categoryID, Name: name, ParentID: parent, SearchTemplate: searchTemplate, CardAttrs: cardAttrs, Attributes: attributes}
	}
	mvAttrs := []model.AttributeDef{
		attrs("year", "Godište", "number", false, true, nil),
		attrs("mileage_km", "Kilometraža (km)", "number", false, true, nil),
		attrs("fuel", "Gorivo", "string", false, true, []string{"Benzin", "Dizel", "Benzin + Plin (LPG)", "Benzin + CNG", "Etanol (E85)", "Hibridni pogon", "Plug-in hibrid", "Elektro"}),
		attrs("gearbox", "Mjenjač", "string", false, true, []string{"Ručni", "Automatski", "Poluautomatski"}),
		attrs("power_hp", "Snaga (KS)", "number", false, true, nil),
		attrs("torque_nm", "Okretni moment (Nm)", "number", false, false, nil),
		attrs("engine_size_cm3", "Radni obujam (cm³)", "number", false, true, nil),
		attrs("drive_type", "Pogon", "string", false, true, []string{"Prednji", "Zadnji", "4x4 / AWD"}),
		attrs("registration_until", "Registriran do", "string", false, false, nil),
		attrs("accident_free", "Bez havarije", "boolean", false, true, nil),
	}
	return []seedtaxonomy.CategoryDef{
		def("motors", "Auto Moto", nil, nil, []string{"brand", "model"}, []model.AttributeDef{
			attrs("brand", "Marka / Proizvođač", "string", false, true, nil),
			attrs("model", "Model", "string", false, true, nil),
		}),
		def("motor-vehicles", "Vozila i plovila", str("motors"), nil, []string{"year", "mileage_km", "fuel"}, mvAttrs),
		def("cars", "Automobili", str("motor-vehicles"),
			[]string{"brand", "model", "year", "mileage_km", "fuel", "gearbox", "power_hp", "drive_type", "body_type", "color", "owner_count", "accident_free"},
			[]string{"year", "mileage_km", "body_type"},
			[]model.AttributeDef{
				attrs("body_type", "Karoserija", "string", true, true, []string{"Limuzina", "Hatchback", "Karavan", "SUV", "Coupé", "Cabriolet", "Kombi (MPV)", "Pick-up", "VAN"}),
				attrs("seats_count", "Broj sjedala", "number", false, false, nil),
				attrs("emission_class", "Euro klasa", "string", false, true, []string{"Euro 5", "Euro 6", "Euro 6d"}),
				attrs("upholstery", "Presvlake", "string", false, false, []string{"Tkanina", "Kožna"}),
				attrs("owner_count", "Broj vlasnika", "number", false, true, nil),
				attrs("parking_sensors", "Parking senzori", "string", false, false, []string{"Bez", "Stražnji", "Kamera"}),
				attrs("towing_hitch", "Kuka", "boolean", false, false, nil),
				attrs("headlights", "Svjetla", "string", false, false, []string{"Halogenska", "LED"}),
				attrs("roof_type", "Krov", "string", false, false, []string{"Bez", "Panoramski"}),
				attrs("cruise_control", "Tempomat", "string", false, false, []string{"Bez", "Klasični"}),
				attrs("has_navigation", "Navigacija", "boolean", false, false, nil),
				attrs("isofix", "Isofix", "boolean", false, false, nil),
				attrs("seat_heating", "Grijanje sjedala", "boolean", false, false, nil),
				attrs("stability_control", "ESP", "boolean", false, false, nil),
				attrs("stand_heating", "Webasto", "boolean", false, false, nil),
				attrs("airbags_count", "Broj zračnih jastuka", "number", false, false, nil),
				attrs("blind_spot_monitor", "Blind spot", "boolean", false, false, nil),
				attrs("lane_assist", "Lane assist", "boolean", false, false, nil),
				attrs("electric_seats", "Električna sjedala", "boolean", false, false, nil),
				attrs("tires_included", "Gume", "string", false, false, []string{"Ljetne", "Zimske"}),
				attrs("has_warranty", "Jamstvo", "boolean", false, false, nil),
				attrs("used_as_taxi", "Taxi", "boolean", false, false, nil),
				attrs("accepts_exchange", "Zamjena", "boolean", false, false, nil),
				attrs("has_carplay", "CarPlay", "boolean", false, false, nil),
				attrs("alloy_wheels", "Alu felge", "boolean", false, false, nil),
				attrs("emergency_brake_assist", "Autonomno kočenje", "boolean", false, false, nil),
			}),
		def("motorcycles", "Motocikli", str("motor-vehicles"), nil, []string{"year", "mileage_km", "moto_type"},
			[]model.AttributeDef{
				attrs("moto_type", "Vrsta", "string", false, true, []string{"Skuter", "Naked bike", "Sport", "Turistički (Tourer)", "Moped do 45 km/h", "Quad / ATV"}),
				attrs("moto_drive", "Prijenos", "string", false, true, []string{"Lanac", "Kardan", "Zupčasti remen"}),
				attrs("seat_height_mm", "Visina sjedala (mm)", "number", false, false, nil),
				attrs("weight_kg", "Masa (kg)", "number", false, false, nil),
				attrs("abs_type", "ABS", "string", false, true, []string{"Bez ABS-a", "ABS", "Kurveni ABS"}),
				attrs("quickshifter", "Quickshifter", "boolean", false, false, nil),
				attrs("traction_control", "Traction control", "boolean", false, false, nil),
				attrs("luggage_included", "Prtljaga", "boolean", false, false, nil),
			}),
		def("trucks", "Kamioni", str("motor-vehicles"), nil, []string{"year", "mileage_km", "payload_kg"},
			[]model.AttributeDef{
				attrs("payload_kg", "Nosivost (kg)", "number", false, true, nil),
				attrs("brake_system", "Kočnice", "string", false, false, []string{"Pneumatske", "Hidraulične"}),
				attrs("sleeper_cab", "Spavaća kabina", "boolean", false, false, nil),
				attrs("fifth_wheel", "Sedlo", "boolean", false, false, nil),
			}),
		def("campers", "Kamp vozila", str("motor-vehicles"), nil, []string{"year", "mileage_km", "camper_type"},
			[]model.AttributeDef{
				attrs("camper_type", "Tip kamp vozila", "string", false, true, []string{"Kombi", "Integralni"}),
				attrs("berths_count", "Broj ležaja", "number", false, false, nil),
			}),
		def("auto-parts", "Auto dijelovi", str("motors"), nil, []string{"brand", "model"}, nil),
		def("realestate", "Nekretnine", nil, nil, []string{"price", "size_m2"}, nil),
		def("apartments", "Stanovi", str("realestate"), nil, []string{"price", "size_m2"},
			[]model.AttributeDef{
				attrs("rooms", "Broj soba", "number", true, true, nil),
				attrs("floor", "Kat", "number", false, true, nil),
				attrs("heating", "Grijanje", "string", false, true, []string{"Gradska toplana", "Etažno plinsko", "Struja", "Dizalica topline", "Drva/Peleti"}),
				attrs("has_elevator", "Lift", "boolean", false, true, nil),
				attrs("furnished", "Namješten", "boolean", false, false, nil),
				attrs("orientation", "Orijentacija", "string", false, false, []string{"Sjever", "Jug", "Istok", "Zapad"}),
				attrs("is_new_build", "Novogradnja", "boolean", false, false, nil),
			}),
		def("houses", "Kuće", str("realestate"), nil, []string{"price", "size_m2"},
			[]model.AttributeDef{
				attrs("house_type", "Tip kuće", "string", false, true, []string{"Samostojeća", "Dvojna", "U nizu"}),
			}),
	}
}

// loadFixture returns the fixture with ids rewritten into the test namespace
// (seedtest-*) so these tests never touch the real canonical categories the
// repo tests seed (self-FK deletions would corrupt that state).
func loadFixture(t *testing.T) []seedtaxonomy.CategoryDef {
	t.Helper()
	cats := vehicleFixture()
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

// cleanupFixture removes the seedtest-* categories and attributes. Children
// are deleted before parents (self-FK), bottom-up.
func cleanupFixture(t *testing.T, pool *pgxpool.Pool, cats []seedtaxonomy.CategoryDef) {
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

// catID returns the test-namespace id for a fixture category.
func catID(name string) string { return "seedtest-" + name }

func TestUpsertFixtureThenReadBack(t *testing.T) {
	pool, dsn := testPool(t)
	ctx := context.Background()
	// initSchema first (fresh-DB friendly), exactly like the real command flow
	// assumes a service has created the tables.
	repo, err := repository.NewPostgresRepository(ctx, dsn)
	if err != nil {
		t.Fatalf("new repo: %v", err)
	}
	defer repo.Close()

	cats := loadFixture(t)
	cleanupFixture(t, pool, cats)
	if err := seedtaxonomy.Upsert(ctx, pool, cats); err != nil {
		t.Fatalf("upsert fixture: %v", err)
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
	// torque_nm is a non-searchable number on motor-vehicles (engine
	// auto-fill target; not exposed in search UIs).
	if tn := carByKey["torque_nm"]; tn.Type != model.AttrTypeNumber || tn.Searchable {
		t.Fatalf("torque_nm def = %+v", tn)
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

	// campers resolves its own + inherited attrs like any other leaf.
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
	// motorcycles' moto_type covers the moped/quad branches.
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

	cats := loadFixture(t)
	cleanupFixture(t, pool, cats)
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

// TestUpsertRejectsUnknownParent verifies the upsert rejects categories whose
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

// TestListCategoriesCoversTheDatabase is the regression test for a silent
// disappearance: `seed-taxonomy` keeps a category the seed file no longer
// defines while listings still reference it, so a snapshot built from the FILE
// alone cannot route those listings — the search consumer files them under the
// legacy fallback index and they vanish from category search. The snapshot is
// therefore read back from the database; this asserts it contains a category the
// file never mentions.
func TestListCategoriesCoversTheDatabase(t *testing.T) {
	pool, dsn := testPool(t)
	ctx := context.Background()
	repo, err := repository.NewPostgresRepository(ctx, dsn)
	if err != nil {
		t.Fatalf("new repo: %v", err)
	}
	defer repo.Close()

	// A stale category: in the database, absent from any seed file.
	const staleID = "seedtest-stale-kept"
	parent := catID("motors") // a fixture root: the FK is real, so it must exist
	// The parent is a fixture category, so it has to exist first (the FK is real).
	if err := seedtaxonomy.Upsert(ctx, pool, loadFixture(t)); err != nil {
		t.Fatalf("upsert fixture: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO categories (id, name, parent_id) VALUES ($1, 'Stale kept', $2)
		 ON CONFLICT (id) DO NOTHING`, staleID, parent); err != nil {
		t.Fatalf("insert stale category: %v", err)
	}
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM category_attributes WHERE category_id = $1`, staleID)
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE id = $1`, staleID)
	}()
	if _, err := pool.Exec(ctx,
		`INSERT INTO category_attributes (category_id, key, label, type, required, searchable)
		 VALUES ($1, 'stale_key', 'Stale', 'string', false, true) ON CONFLICT DO NOTHING`,
		staleID); err != nil {
		t.Fatalf("insert stale attribute: %v", err)
	}

	got, err := seedtaxonomy.ListCategories(ctx, pool)
	if err != nil {
		t.Fatalf("ListCategories: %v", err)
	}
	var found bool
	for _, c := range got {
		if c.ID == staleID {
			found = true
			if c.ParentID == nil || *c.ParentID != parent {
				t.Fatalf("stale category lost its parent: %+v", c)
			}
			if len(c.Attributes) != 1 || c.Attributes[0].Key != "stale_key" {
				t.Fatalf("attributes missing from the snapshot entry: %+v", c.Attributes)
			}
		}
	}
	if !found {
		t.Fatalf("ListCategories did not cover a category the seed file does not define (%d categories read)", len(got))
	}
}
