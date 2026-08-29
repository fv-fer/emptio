package repository_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/fv-fer/emptio/services/listings/internal/repository"
	"github.com/jackc/pgx/v5/pgxpool"
)

func newTestRepo(t *testing.T) *repository.PostgresRepository {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	cleanupTestListings(t)
	ctx := context.Background()
	// Create the repo first: its constructor runs initSchema, so a fresh DB
	// (no service has ever started) has all tables before seedTaxonomy writes.
	repo, err := repository.NewPostgresRepository(ctx, dsn)
	if err != nil {
		t.Fatalf("new postgres repository: %v", err)
	}
	t.Cleanup(repo.Close)

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("seed pool: %v", err)
	}
	seedTaxonomy(t, pool)
	pool.Close()
	return repo
}

// cleanupTestListings removes rows created by the repo tests before the test
// starts (so leftovers from earlier tests in the same run or previous runs
// cannot skew List assertions) and again after it finishes.
func cleanupTestListings(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		return
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("cleanup pool: %v", err)
	}
	_, _ = pool.Exec(context.Background(), `DELETE FROM listings WHERE id LIKE 'test-lst-%'`)
	_, _ = pool.Exec(context.Background(), `DELETE FROM reports WHERE id LIKE 'test-rep-%'`)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM listings WHERE id LIKE 'test-lst-%'`)
		_, _ = pool.Exec(context.Background(), `DELETE FROM reports WHERE id LIKE 'test-rep-%'`)
		pool.Close()
	})
}

// seedTaxonomy inserts the taxonomy fixtures the repo tests rely on. The
// schema no longer seeds it (fresh-DB friendly); tests provision their own.
func seedTaxonomy(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	queries := []string{
		`INSERT INTO categories (id, name, parent_id) VALUES
			('electronics', 'Electronics', NULL),
			('phones', 'Phones', 'electronics'),
			('cameras', 'Cameras', 'electronics'),
			('furniture', 'Furniture', NULL),
			('sofas', 'Sofas', 'furniture'),
			('tables', 'Tables', 'furniture'),
			('vehicles', 'Vehicles', NULL),
			('cars', 'Cars', 'vehicles'),
			('bikes', 'Bikes', 'vehicles')
			ON CONFLICT (id) DO NOTHING`,
		`INSERT INTO locations (id, type, name, parent_id, lat, lon) VALUES
			('zagreb', 'city', 'Zagreb', NULL, 45.815, 15.9819),
			('osijek', 'city', 'Osijek', NULL, 45.5549, 18.6955),
			('split', 'city', 'Split', NULL, 43.5081, 16.4402),
			('rijeka', 'city', 'Rijeka', NULL, 45.3271, 14.4422),
			('gornji-grad', 'neighbourhood', 'Gornji grad', 'osijek', 45.562, 18.684),
			('donji-grad', 'neighbourhood', 'Donji grad', 'osijek', 45.548, 18.702),
			('centar', 'neighbourhood', 'Centar', 'zagreb', 45.8131, 15.9775)
			ON CONFLICT (id) DO NOTHING`,
		`INSERT INTO category_attributes (category_id, key, label, type, required, searchable) VALUES
			('vehicles', 'brand', 'Brand', 'string', false, true),
			('cars', 'mileage_km', 'Mileage (km)', 'number', true, true),
			('cars', 'fuel', 'Fuel', 'string', true, true)
			ON CONFLICT (category_id, key) DO NOTHING`,
	}
	for _, q := range queries {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("seed taxonomy: %v", err)
		}
	}
}

func newListing(suffix int64) *model.Listing {
	now := time.Now().UTC()
	return &model.Listing{
		ID:          fmt.Sprintf("test-lst-%d", suffix),
		SellerID:    "seller-1",
		Title:       "Road bike",
		Description: "Lightweight",
		CategoryID:  "vehicles",
		LocationID:  "gornji-grad",
		PriceCents:  150000,
		Attributes:  map[string]string{"brand": "cannondale"},
		ImageURLs:   []string{"https://example.com/a.jpg", "https://example.com/b.jpg"},
		Status:      model.StatusActive,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
}

func TestCreateAndGetRoundTrip(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	l := newListing(time.Now().UnixNano())

	if err := repo.CreateListing(ctx, l); err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := repo.GetByID(ctx, l.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got == nil {
		t.Fatal("expected listing, got nil")
	}
	if got.ID != l.ID || got.SellerID != l.SellerID || got.Title != l.Title || got.Description != l.Description {
		t.Fatalf("round-trip mismatch: %+v", got)
	}
	if got.PriceCents != l.PriceCents || got.CategoryID != l.CategoryID || got.LocationID != l.LocationID {
		t.Fatalf("round-trip mismatch: %+v", got)
	}
	if got.Status != model.StatusActive {
		t.Fatalf("status = %q, want active", got.Status)
	}
	// Display fields resolved from the taxonomy JOINs (neighbourhood row).
	if got.Category != "Vehicles" || got.Location != "Gornji grad" {
		t.Fatalf("resolved names mismatch: %+v", got)
	}
	if got.Lat == nil || *got.Lat != 45.562 || got.Lon == nil || *got.Lon != 18.684 {
		t.Fatalf("resolved lat/lon (neighbourhood) mismatch: %+v", got)
	}
	if len(got.Attributes) != 1 || got.Attributes["brand"] != "cannondale" {
		t.Fatalf("attributes = %v", got.Attributes)
	}
	if len(got.ImageURLs) != 2 || got.ImageURLs[0] != "https://example.com/a.jpg" || got.ImageURLs[1] != "https://example.com/b.jpg" {
		t.Fatalf("image_urls = %v", got.ImageURLs)
	}
	if got.CreatedAt.IsZero() || got.UpdatedAt.IsZero() {
		t.Fatalf("timestamps zero: %+v", got)
	}
}

func TestGetByIDNotFoundReturnsNil(t *testing.T) {
	repo := newTestRepo(t)
	got, err := repo.GetByID(context.Background(), "no-such-id")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got != nil {
		t.Fatalf("expected nil, got %+v", got)
	}
}

func TestListExcludesArchivedAndFilters(t *testing.T) {
	repo := newTestRepo(t)
	cleanupTestListings(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()

	active := newListing(suffix)
	if err := repo.CreateListing(ctx, active); err != nil {
		t.Fatalf("create active: %v", err)
	}
	archived := newListing(suffix + 1)
	if err := repo.CreateListing(ctx, archived); err != nil {
		t.Fatalf("create archived: %v", err)
	}
	otherCity := newListing(suffix + 2) // same category, different location
	otherCity.LocationID = "split"
	if err := repo.CreateListing(ctx, otherCity); err != nil {
		t.Fatalf("create other location: %v", err)
	}
	if err := repo.SetStatus(ctx, archived.ID, model.StatusArchived); err != nil {
		t.Fatalf("set status: %v", err)
	}

	got, err := repo.List(ctx, "gornji-grad", "")
	if err != nil {
		t.Fatalf("list by location: %v", err)
	}
	got = onlyTestRows(got)
	if len(got) != 1 {
		t.Fatalf("expected 1 listing for location (archived excluded), got %d: %+v", len(got), got)
	}
	if got[0].ID != active.ID {
		t.Fatalf("expected %s, got %s", active.ID, got[0].ID)
	}

	byCat, err := repo.List(ctx, "", "vehicles")
	if err != nil {
		t.Fatalf("list by category: %v", err)
	}
	byCat = onlyTestRows(byCat)
	if len(byCat) != 2 {
		t.Fatalf("expected 2 listings for category (archived excluded), got %d", len(byCat))
	}

	both, err := repo.List(ctx, "gornji-grad", "vehicles")
	if err != nil {
		t.Fatalf("list by location+category: %v", err)
	}
	both = onlyTestRows(both)
	if len(both) != 1 || both[0].ID != active.ID {
		t.Fatalf("expected 1 listing for location+category, got %d: %+v", len(both), both)
	}
}

// onlyTestRows filters out listings not created by the test suite (e.g. rows
// inserted by live E2E calls sharing the seeded taxonomy), so count
// assertions are deterministic.
func onlyTestRows(in []model.Listing) []model.Listing {
	var out []model.Listing
	for _, l := range in {
		if len(l.ID) >= 9 && l.ID[:9] == "test-lst-" {
			out = append(out, l)
		}
	}
	return out
}

func TestUpdateFullRow(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	l := newListing(time.Now().UnixNano())
	if err := repo.CreateListing(ctx, l); err != nil {
		t.Fatalf("create: %v", err)
	}
	l.Title = "Mountain bike"
	l.PriceCents = 99900
	l.CategoryID = "bikes"
	l.LocationID = "centar"
	l.Status = model.StatusSold
	l.UpdatedAt = time.Now().UTC()
	if err := repo.Update(ctx, l); err != nil {
		t.Fatalf("update: %v", err)
	}
	got, err := repo.GetByID(ctx, l.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Title != "Mountain bike" || got.PriceCents != 99900 || got.Status != model.StatusSold {
		t.Fatalf("update not applied: %+v", got)
	}
	if got.CategoryID != "bikes" || got.LocationID != "centar" {
		t.Fatalf("taxonomy not applied: %+v", got)
	}
	if got.Category != "Bikes" || got.Location != "Centar" {
		t.Fatalf("resolved names not refreshed: %+v", got)
	}
	// Centar is a neighbourhood of Zagreb → its own coords.
	if got.Lat == nil || *got.Lat != 45.8131 || got.Lon == nil || *got.Lon != 15.9775 {
		t.Fatalf("resolved lat/lon (neighbourhood) mismatch: %+v", got)
	}
}

func TestSetStatusUnknownIDReturnsNotFound(t *testing.T) {
	repo := newTestRepo(t)
	err := repo.SetStatus(context.Background(), "no-such-id", model.StatusSold)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("expected not found, got %v", err)
	}
}

func TestListCategories(t *testing.T) {
	repo := newTestRepo(t)
	cats, err := repo.ListCategories(context.Background())
	if err != nil {
		t.Fatalf("list categories: %v", err)
	}
	byID := map[string]model.Category{}
	for _, c := range cats {
		byID[c.ID] = c
	}
	top, ok := byID["electronics"]
	if !ok {
		t.Fatalf("seeded category electronics missing: %+v", cats)
	}
	if top.Name != "Electronics" || top.ParentID != nil {
		t.Fatalf("unexpected electronics: %+v", top)
	}
	child, ok := byID["phones"]
	if !ok {
		t.Fatalf("seeded category phones missing: %+v", cats)
	}
	if child.ParentID == nil || *child.ParentID != "electronics" {
		t.Fatalf("phones parent = %v, want electronics", child.ParentID)
	}
}

func TestListCities(t *testing.T) {
	repo := newTestRepo(t)
	cities, err := repo.ListCities(context.Background())
	if err != nil {
		t.Fatalf("list cities: %v", err)
	}
	var osijek *model.Location
	for i := range cities {
		if cities[i].ID == "osijek" {
			osijek = &cities[i]
			break
		}
	}
	if osijek == nil {
		t.Fatalf("seeded city osijek missing: %+v", cities)
	}
	if osijek.Type != model.LocationTypeCity || osijek.Name != "Osijek" || osijek.Lat == nil || *osijek.Lat != 45.5549 || osijek.Lon == nil || *osijek.Lon != 18.6955 {
		t.Fatalf("unexpected osijek: %+v", osijek)
	}
}

func TestListNeighbourhoods(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	ns, err := repo.ListNeighbourhoods(ctx, "osijek")
	if err != nil {
		t.Fatalf("list neighbourhoods: %v", err)
	}
	byID := map[string]model.Location{}
	for _, n := range ns {
		byID[n.ID] = n
	}
	gg, ok := byID["gornji-grad"]
	if !ok {
		t.Fatalf("seeded neighbourhood gornji-grad missing: %+v", ns)
	}
	if gg.Type != model.LocationTypeNeighbourhood || gg.ParentID == nil || *gg.ParentID != "osijek" {
		t.Fatalf("unexpected gornji-grad: %+v", gg)
	}
	if _, ok := byID["donji-grad"]; !ok {
		t.Fatalf("seeded neighbourhood donji-grad missing: %+v", ns)
	}
	// Small city with no neighbourhoods → empty, no error.
	split, err := repo.ListNeighbourhoods(ctx, "split")
	if err != nil {
		t.Fatalf("list neighbourhoods split: %v", err)
	}
	if len(split) != 0 {
		t.Fatalf("split should have no neighbourhoods, got %+v", split)
	}
}

func TestLocationExists(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	for _, id := range []string{"osijek", "gornji-grad", "split", "centar"} {
		ok, err := repo.LocationExists(ctx, id)
		if err != nil {
			t.Fatalf("location exists %s: %v", id, err)
		}
		if !ok {
			t.Fatalf("seeded location %s should exist", id)
		}
	}
	missing, err := repo.LocationExists(ctx, "no-such-location")
	if err != nil {
		t.Fatalf("location exists: %v", err)
	}
	if missing {
		t.Fatal("no-such-location should not exist")
	}
}

func TestCategoryExists(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	ok, err := repo.CategoryExists(ctx, "cars")
	if err != nil {
		t.Fatalf("category exists: %v", err)
	}
	if !ok {
		t.Fatal("seeded category cars should exist")
	}
	missing, err := repo.CategoryExists(ctx, "no-such-category")
	if err != nil {
		t.Fatalf("category exists: %v", err)
	}
	if missing {
		t.Fatal("no-such-category should not exist")
	}
}

func TestCategoryRoot(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	root, err := repo.CategoryRoot(ctx, "cars")
	if err != nil {
		t.Fatalf("category root: %v", err)
	}
	if root != "vehicles" {
		t.Fatalf("root of cars = %q, want vehicles", root)
	}
	root, err = repo.CategoryRoot(ctx, "vehicles")
	if err != nil {
		t.Fatalf("category root: %v", err)
	}
	if root != "vehicles" {
		t.Fatalf("root of vehicles = %q, want vehicles", root)
	}
	root, err = repo.CategoryRoot(ctx, "no-such-category")
	if err != nil {
		t.Fatalf("category root: %v", err)
	}
	if root != "" {
		t.Fatalf("root of unknown = %q, want empty", root)
	}
}

func TestGetCategoryAttributesInheritsFromAncestors(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	// cars inherits vehicles' 'brand' plus its own mileage_km + fuel.
	// (Assert containment — other packages may add attrs to the shared DB.)
	defs, err := repo.GetCategoryAttributes(ctx, "cars")
	if err != nil {
		t.Fatalf("category attributes: %v", err)
	}
	if defs == nil {
		t.Fatal("cars should have a schema")
	}
	byKey := map[string]model.AttributeDef{}
	for _, d := range defs {
		byKey[d.Key] = d
	}
	for _, k := range []string{"brand", "mileage_km", "fuel"} {
		if _, ok := byKey[k]; !ok {
			t.Fatalf("cars schema missing %s: %+v", k, defs)
		}
	}
	if byKey["mileage_km"].Type != model.AttrTypeNumber || !byKey["mileage_km"].Required {
		t.Fatalf("mileage_km def = %+v", byKey["mileage_km"])
	}

	// vehicles keeps its own brand.
	veh, err := repo.GetCategoryAttributes(ctx, "vehicles")
	if err != nil {
		t.Fatalf("category attributes: %v", err)
	}
	vehByKey := map[string]model.AttributeDef{}
	for _, d := range veh {
		vehByKey[d.Key] = d
	}
	if _, ok := vehByKey["brand"]; !ok {
		t.Fatalf("vehicles schema missing brand: %+v", veh)
	}

	// Unknown category → nil, nil.
	none, err := repo.GetCategoryAttributes(ctx, "no-such-category")
	if err != nil {
		t.Fatalf("category attributes: %v", err)
	}
	if none != nil {
		t.Fatalf("unknown category schema = %+v, want nil", none)
	}
}

func TestGetCategoryAttributesChildOverridesAncestor(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	// initSchema must run before the raw insert below touches
	// category_attributes on a fresh DB.
	repo := newTestRepo(t)
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("override pool: %v", err)
	}
	// Add a parent attr and an overriding child attr, then verify the child wins.
	if _, err := pool.Exec(ctx, `
		INSERT INTO category_attributes (category_id, key, label, type, required, searchable) VALUES
			('vehicles', 'brand', 'Brand (parent)', 'string', false, true),
			('bikes', 'brand', 'Bike brand', 'string', true, true)
		ON CONFLICT (category_id, key) DO UPDATE SET label = EXCLUDED.label`); err != nil {
		pool.Close()
		t.Fatalf("seed override: %v", err)
	}
	pool.Close()

	defs, err := repo.GetCategoryAttributes(ctx, "bikes")
	if err != nil {
		t.Fatalf("category attributes: %v", err)
	}
	var brand *model.AttributeDef
	for i := range defs {
		if defs[i].Key == "brand" {
			brand = &defs[i]
		}
	}
	if brand == nil || brand.Label != "Bike brand" || !brand.Required {
		t.Fatalf("bikes schema must override parent brand: %+v", defs)
	}
}

func TestGetCategoryAttributesSearchTemplate(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	repo := newTestRepo(t)
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("template pool: %v", err)
	}
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	curated := "tpl-curated-" + suffix
	plain := "tpl-plain-" + suffix
	defer func() {
		for _, id := range []string{curated, plain} {
			_, _ = pool.Exec(ctx, `DELETE FROM category_attributes WHERE category_id = $1`, id)
			_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE id = $1`, id)
		}
		pool.Close()
	}()

	// A curated category with a search_template and a plain one without.
	if _, err := pool.Exec(ctx, `
		INSERT INTO categories (id, name, search_template) VALUES ($1, 'Curated', $2::text[])`,
		curated, []string{"keep", "also_keep"}); err != nil {
		t.Fatalf("insert curated category: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO categories (id, name) VALUES ($1, 'Plain')`, plain); err != nil {
		t.Fatalf("insert plain category: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO category_attributes (category_id, key, label, type, required, searchable) VALUES
			($1, 'keep', 'Keep', 'string', false, true),
			($1, 'drop', 'Drop', 'string', false, true),
			($1, 'hidden', 'Hidden', 'boolean', false, false),
			($2, 'keep', 'Keep', 'string', false, true),
			($2, 'drop', 'Drop', 'string', false, true)`,
		curated, plain); err != nil {
		t.Fatalf("insert attributes: %v", err)
	}

	byKey := func(cat string) map[string]model.AttributeDef {
		defs, err := repo.GetCategoryAttributes(ctx, cat)
		if err != nil {
			t.Fatalf("category attributes %s: %v", cat, err)
		}
		m := map[string]model.AttributeDef{}
		for _, d := range defs {
			m[d.Key] = d
		}
		return m
	}

	// Curated: only the listed keys are exposed in search, and non-searchable
	// attrs outside the template stay hidden.
	cur := byKey(curated)
	if !cur["keep"].InSearch || !cur["also_keep"].InSearch || cur["drop"].InSearch || cur["hidden"].InSearch {
		t.Fatalf("curated in_search flags wrong: %+v", cur)
	}

	// Plain category without a template: every searchable attribute is exposed.
	pl := byKey(plain)
	if !pl["keep"].InSearch || !pl["drop"].InSearch {
		t.Fatalf("plain in_search flags wrong: %+v", pl)
	}
}

func TestCreateReportAndCount(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	l := newListing(suffix)
	if err := repo.CreateListing(ctx, l); err != nil {
		t.Fatalf("create listing: %v", err)
	}

	rep := &model.Report{
		ID:         fmt.Sprintf("test-rep-%d", suffix),
		ListingID:  l.ID,
		ReporterID: "user-9",
		Reason:     "fraud",
		CreatedAt:  time.Now().UTC(),
	}
	if err := repo.CreateReport(ctx, rep); err != nil {
		t.Fatalf("create report: %v", err)
	}
	n, err := repo.CountReports(ctx, l.ID)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 1 {
		t.Fatalf("count = %d, want 1", n)
	}
	// Second reporter increments.
	if err := repo.CreateReport(ctx, &model.Report{
		ID: fmt.Sprintf("test-rep-%d-b", suffix), ListingID: l.ID, ReporterID: "user-8",
		Reason: "other", CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("create second report: %v", err)
	}
	n, err = repo.CountReports(ctx, l.ID)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 2 {
		t.Fatalf("count = %d, want 2", n)
	}
}

func TestCreateReportDuplicateIsConflict(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	l := newListing(suffix)
	if err := repo.CreateListing(ctx, l); err != nil {
		t.Fatalf("create listing: %v", err)
	}
	rep := &model.Report{
		ID: fmt.Sprintf("test-rep-%d", suffix), ListingID: l.ID, ReporterID: "user-9",
		Reason: "fraud", CreatedAt: time.Now().UTC(),
	}
	if err := repo.CreateReport(ctx, rep); err != nil {
		t.Fatalf("create first: %v", err)
	}
	dup := &model.Report{
		ID: fmt.Sprintf("test-rep-%d-dup", suffix), ListingID: l.ID, ReporterID: "user-9",
		Reason: "other", CreatedAt: time.Now().UTC(),
	}
	if err := repo.CreateReport(ctx, dup); !errors.Is(err, sharederrors.ErrConflict) {
		t.Fatalf("expected ErrConflict, got %v", err)
	}
}
