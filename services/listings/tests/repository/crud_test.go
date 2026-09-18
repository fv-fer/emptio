package repository_test

import (
	"context"
	"errors"
	"fmt"
	"math"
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
		// The 30-day default tier: CreateListing derives expires_at and
		// visible_until from it in SQL.
		DurationDays: model.DurationDefault,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
}

// assertSpreadPin checks that lat/lon came back as the listing's resolved PIN
// rather than the raw location centroid: never exactly the centroid, at most
// one spread radius away from it, and labelled as the approximate source.
func assertSpreadPin(t *testing.T, got *model.Listing, centroidLat, centroidLon, radiusM float64) {
	t.Helper()
	if got.Lat == nil || got.Lon == nil {
		t.Fatalf("no pin resolved: %+v", got)
	}
	if *got.Lat == centroidLat && *got.Lon == centroidLon {
		t.Fatalf("pin is still the raw centroid %v, %v — the spread was not applied", centroidLat, centroidLon)
	}
	if got.PinSource != model.PinSourceLocation {
		t.Fatalf("PinSource = %q, want %q", got.PinSource, model.PinSourceLocation)
	}
	if d := haversineM(centroidLat, centroidLon, *got.Lat, *got.Lon); d > radiusM {
		t.Fatalf("pin is %.2f m from the centroid, want <= %.0f m", d, radiusM)
	}
}

// haversineM is the great-circle distance in metres between two coordinates.
func haversineM(lat1, lon1, lat2, lon2 float64) float64 {
	const earthRadiusM = 6_371_000.0
	rad := math.Pi / 180
	dLat := (lat2 - lat1) * rad
	dLon := (lon2 - lon1) * rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return earthRadiusM * 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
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
	// Lat/lon come back as the RESOLVED PIN — the neighbourhood centroid
	// (45.562, 18.684) spread deterministically per listing, not the raw
	// centroid (docs/plans/listing-pins.md).
	assertSpreadPin(t, got, 45.562, 18.684, 120)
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

func TestListShowsOnlyAdvertisedListingsAndFilters(t *testing.T) {
	repo := newTestRepo(t)
	cleanupTestListings(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()

	active := newListing(suffix)
	if err := repo.CreateListing(ctx, active); err != nil {
		t.Fatalf("create active: %v", err)
	}
	removed := newListing(suffix + 1)
	if err := repo.CreateListing(ctx, removed); err != nil {
		t.Fatalf("create removed: %v", err)
	}
	otherCity := newListing(suffix + 2) // same category, different location
	otherCity.LocationID = "split"
	if err := repo.CreateListing(ctx, otherCity); err != nil {
		t.Fatalf("create other location: %v", err)
	}
	if applied, err := repo.SetRemoved(ctx, removed.ID); err != nil || !applied {
		t.Fatalf("remove: %v (applied %v)", err, applied)
	}

	got, err := repo.List(ctx, model.BrowseQuery{LocationID: "gornji-grad", Now: time.Now(), Limit: 100})
	if err != nil {
		t.Fatalf("list by location: %v", err)
	}
	got = onlyTestRows(got)
	if len(got) != 1 {
		t.Fatalf("expected 1 listing for location (removed excluded), got %d: %+v", len(got), got)
	}
	if got[0].ID != active.ID {
		t.Fatalf("expected %s, got %s", active.ID, got[0].ID)
	}

	byCat, err := repo.List(ctx, model.BrowseQuery{CategoryID: "vehicles", Now: time.Now(), Limit: 100})
	if err != nil {
		t.Fatalf("list by category: %v", err)
	}
	byCat = onlyTestRows(byCat)
	if len(byCat) != 2 {
		t.Fatalf("expected 2 listings for category (removed excluded), got %d", len(byCat))
	}

	both, err := repo.List(ctx, model.BrowseQuery{LocationID: "gornji-grad", CategoryID: "vehicles", Now: time.Now(), Limit: 100})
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

// TestUpdateEditableTouchesOnlyPriceAndDescription: the repository statement
// exists for exactly two columns (D5). Nothing else on a published listing is
// writable, so nothing else can be written by accident.
func TestUpdateEditableTouchesOnlyPriceAndDescription(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	l := newListing(time.Now().UnixNano())
	if err := repo.CreateListing(ctx, l); err != nil {
		t.Fatalf("create: %v", err)
	}
	applied, err := repo.UpdateEditable(ctx, l.ID, 99900, "hardtail", time.Now().UTC())
	if err != nil || !applied {
		t.Fatalf("update: %v (applied %v)", err, applied)
	}
	got, err := repo.GetByID(ctx, l.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.PriceCents != 99900 || got.Description != "hardtail" {
		t.Fatalf("edit not applied: %+v", got)
	}
	if got.Title != l.Title || got.CategoryID != l.CategoryID || got.LocationID != l.LocationID {
		t.Fatalf("an edit touched a locked field: %+v", got)
	}
	// The D4b invariant survives an edit: an active listing's visible_until is
	// still its expires_at, so the edit cannot have moved the advertising
	// deadline.
	if got.ExpiresAt == nil || got.VisibleUntil == nil || !got.VisibleUntil.Equal(*got.ExpiresAt) {
		t.Fatalf("the edit moved the advertising deadline: %v vs %v", got.VisibleUntil, got.ExpiresAt)
	}
}

// TestUpdateEditableRefusesSuspendedRows: the guard is in the WHERE, so the
// state a service read a moment ago and the state the write sees cannot
// disagree.
func TestUpdateEditableRefusesSuspendedRows(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	l := newListing(time.Now().UnixNano())
	if err := repo.CreateListing(ctx, l); err != nil {
		t.Fatalf("create: %v", err)
	}
	if applied, err := repo.Suspend(ctx, l.ID, "review"); err != nil || !applied {
		t.Fatalf("suspend: %v", err)
	}
	applied, err := repo.UpdateEditable(ctx, l.ID, 1, "nope", time.Now().UTC())
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if applied {
		t.Fatal("a suspended listing accepted a seller write")
	}
}

// TestTransitionsOnAnUnknownIDDoNothing: every transition is a guarded
// statement, so a row that is not there (or not in the expected state) reports
// "not applied" rather than inventing a row or failing.
func TestTransitionsOnAnUnknownIDDoNothing(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	for name, fn := range map[string]func() (bool, error){
		"sold":      func() (bool, error) { return repo.SetSold(ctx, "no-such-id", "") },
		"paused":    func() (bool, error) { return repo.SetPaused(ctx, "no-such-id", 3) },
		"resumed":   func() (bool, error) { return repo.Resume(ctx, "no-such-id") },
		"removed":   func() (bool, error) { return repo.SetRemoved(ctx, "no-such-id") },
		"renewed":   func() (bool, error) { return repo.Renew(ctx, "no-such-id", 30) },
		"confirmed": func() (bool, error) { return repo.ConfirmSale(ctx, "no-such-id", "buyer-1") },
		"suspended": func() (bool, error) { return repo.Suspend(ctx, "no-such-id", "") },
		"approved":  func() (bool, error) { return repo.Approve(ctx, "no-such-id") },
		"rejected":  func() (bool, error) { return repo.Reject(ctx, "no-such-id", "") },
		"edited":    func() (bool, error) { return repo.UpdateEditable(ctx, "no-such-id", 1, "x", time.Now()) },
	} {
		applied, err := fn()
		if err != nil {
			t.Fatalf("%s: unexpected error %v", name, err)
		}
		if applied {
			t.Fatalf("%s applied to a listing that does not exist", name)
		}
	}
}

// TestListCategories asserts on a tree the TEST creates rather than on the
// seeded one. The seed is data — names get translated, branches get moved — and a
// test that hardcodes today's snapshot goes red the day the seed changes while
// the code it covers is perfectly fine. It also makes this suite safe to run
// against a live database, which is what make test-repo points it at.
func TestListCategories(t *testing.T) {
	repo, pool := newTestRepo(t), testPool(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	top, child := fmt.Sprintf("test-cat-%d", suffix), fmt.Sprintf("test-cat-%d-child", suffix)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE id IN ($1, $2)`, child, top)
	})
	mkCategory(t, pool, top, "Test Electronics", "")
	mkCategory(t, pool, child, "Test Phones", top)

	cats, err := repo.ListCategories(ctx)
	if err != nil {
		t.Fatalf("list categories: %v", err)
	}
	byID := map[string]model.Category{}
	for _, c := range cats {
		byID[c.ID] = c
	}
	got, ok := byID[top]
	if !ok {
		t.Fatalf("the top-level fixture category is missing from ListCategories")
	}
	if got.Name != "Test Electronics" || got.ParentID != nil {
		t.Fatalf("unexpected top: %+v", got)
	}
	gotChild, ok := byID[child]
	if !ok {
		t.Fatalf("the child fixture category is missing from ListCategories")
	}
	if gotChild.ParentID == nil || *gotChild.ParentID != top {
		t.Fatalf("child parent = %v, want %s", gotChild.ParentID, top)
	}
}

// mkCategory inserts one category row: the test-side fixture writer, because the
// repository deliberately has no category write path (the taxonomy comes from the
// encrypted seed, not from the API).
func mkCategory(t *testing.T, pool *pgxpool.Pool, id, name, parent string) {
	t.Helper()
	var parentArg any
	if parent != "" {
		parentArg = parent
	}
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO categories (id, name, parent_id) VALUES ($1, $2, $3)`, id, name, parentArg); err != nil {
		t.Fatalf("insert category %s: %v", id, err)
	}
}

// TestCategoryRoot walks a three-level tree the test builds itself: the point of
// the method is "which index does this listing belong to", and that is a property
// of the shape, not of what today's seed happens to contain.
func TestCategoryRoot(t *testing.T) {
	repo, pool := newTestRepo(t), testPool(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	root := fmt.Sprintf("test-cat-%d-root", suffix)
	mid := fmt.Sprintf("test-cat-%d-mid", suffix)
	leaf := fmt.Sprintf("test-cat-%d-leaf", suffix)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE id IN ($1, $2, $3)`, leaf, mid, root)
	})
	mkCategory(t, pool, root, "Test Root", "")
	mkCategory(t, pool, mid, "Test Middle", root)
	mkCategory(t, pool, leaf, "Test Leaf", mid)

	for _, tc := range []struct{ id, want string }{
		{leaf, root}, // a leaf resolves to the index its listing belongs to
		{mid, root},
		{root, root}, // a root is its own root
		{"no-such-category", ""},
	} {
		got, err := repo.CategoryRoot(ctx, tc.id)
		if err != nil {
			t.Fatalf("category root %s: %v", tc.id, err)
		}
		if got != tc.want {
			t.Fatalf("root of %s = %q, want %q", tc.id, got, tc.want)
		}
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
			($1, 'also_keep', 'Also keep', 'string', false, true),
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
		Note:       "ista slika se vrti na tri oglasa",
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

// TestReportsAreReadableByAModerator: the note survives the round trip, an
// empty note reads back as "" (not as a row full of NULLs and not as the string
// "NULL"), and the list comes back newest first — the order a moderator triages
// in.
func TestReportsAreReadableByAModerator(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	l := newListing(suffix)
	if err := repo.CreateListing(ctx, l); err != nil {
		t.Fatalf("create listing: %v", err)
	}

	base := time.Now().UTC()
	for _, r := range []struct {
		who, reason, note string
		at                time.Time
	}{
		{"user-9", "fraud", "prodaje se ukradeni bicikl", base.Add(-2 * time.Minute)},
		{"user-8", "other", "", base.Add(-1 * time.Minute)},
		{"user-7", "prohibited", "oružje", base},
	} {
		if err := repo.CreateReport(ctx, &model.Report{
			ID:         fmt.Sprintf("test-rep-%d-%s", suffix, r.who),
			ListingID:  l.ID,
			ReporterID: r.who,
			Reason:     r.reason,
			Note:       r.note,
			CreatedAt:  r.at,
		}); err != nil {
			t.Fatalf("create report by %s: %v", r.who, err)
		}
	}

	reports, err := repo.ListReports(ctx, l.ID)
	if err != nil {
		t.Fatalf("list reports: %v", err)
	}
	if len(reports) != 3 {
		t.Fatalf("got %d reports, want 3", len(reports))
	}
	if reports[0].ReporterID != "user-7" || reports[2].ReporterID != "user-9" {
		t.Fatalf("order = %s…%s, want newest first", reports[0].ReporterID, reports[2].ReporterID)
	}
	if reports[2].Note != "prodaje se ukradeni bicikl" {
		t.Fatalf("note = %q, want the reporter's words", reports[2].Note)
	}
	if reports[1].Note != "" {
		t.Fatalf("a report without a note must read back as \"\", got %q", reports[1].Note)
	}
}

// TestReportedBy is what the listing page reads to render "Prijavljeno" instead
// of a button whose only answer is 409 — and it must be per person, not per
// listing.
func TestReportedBy(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	l := newListing(suffix)
	if err := repo.CreateListing(ctx, l); err != nil {
		t.Fatalf("create listing: %v", err)
	}

	mine, err := repo.ReportedBy(ctx, l.ID, "user-9")
	if err != nil {
		t.Fatalf("reported by: %v", err)
	}
	if mine {
		t.Fatal("nothing has been reported yet")
	}
	if err := repo.CreateReport(ctx, &model.Report{
		ID: fmt.Sprintf("test-rep-%d", suffix), ListingID: l.ID, ReporterID: "user-9",
		Reason: "fraud", CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("create report: %v", err)
	}
	if mine, err = repo.ReportedBy(ctx, l.ID, "user-9"); err != nil || !mine {
		t.Fatalf("reported by me = %v (%v), want true", mine, err)
	}
	if other, err := repo.ReportedBy(ctx, l.ID, "user-8"); err != nil || other {
		t.Fatalf("reported by somebody else = %v (%v), want false", other, err)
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

// TestPinIsStableAcrossReads guards the property the spread depends on: a
// listing's pin is a pure function of its id, so refetches, list calls and the
// owner's "moji oglasi" page all agree with each other.
func TestPinIsStableAcrossReads(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	l := newListing(time.Now().UnixNano())
	if err := repo.CreateListing(ctx, l); err != nil {
		t.Fatalf("create: %v", err)
	}
	first, err := repo.GetByID(ctx, l.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	second, err := repo.GetByID(ctx, l.ID)
	if err != nil {
		t.Fatalf("get again: %v", err)
	}
	if first.Lat == nil || second.Lat == nil || *first.Lat != *second.Lat || *first.Lon != *second.Lon {
		t.Fatalf("pin drifted between reads: %+v vs %+v", first, second)
	}
	// And a co-located listing gets its own point (this is the whole reason the
	// spread exists).
	colocated := newListing(time.Now().UnixNano() + 1)
	if err := repo.CreateListing(ctx, colocated); err != nil {
		t.Fatalf("create co-located: %v", err)
	}
	other, err := repo.GetByID(ctx, colocated.ID)
	if err != nil {
		t.Fatalf("get co-located: %v", err)
	}
	if other.Lat == nil || (*other.Lat == *first.Lat && *other.Lon == *first.Lon) {
		t.Fatalf("co-located listings share a pin: %+v vs %+v", first, other)
	}
}

// TestListForReindexPagesAndSkipsRemoved covers the one-shot backfill's read
// path: keyset paging must reach every listing that owns a document exactly
// once, and removed listings (whose document is deleted) must never be
// re-published. Hidden states ARE re-published on purpose — that is how a
// document written before the visibility terms existed gets repaired.
func TestListForReindexPagesAndSkipsRemoved(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	var ids []string
	for i := int64(0); i < 3; i++ {
		l := newListing(suffix + i)
		if err := repo.CreateListing(ctx, l); err != nil {
			t.Fatalf("create %d: %v", i, err)
		}
		ids = append(ids, l.ID)
	}
	if applied, err := repo.SetRemoved(ctx, ids[2]); err != nil || !applied {
		t.Fatalf("remove: %v (applied %v)", err, applied)
	}

	seen := map[string]bool{}
	pages := 0
	var afterCreated time.Time
	var afterID string
	for {
		page, err := repo.ListForReindex(ctx, afterCreated, afterID, 2)
		if err != nil {
			t.Fatalf("page %d: %v", pages, err)
		}
		pages++
		if len(page) == 0 {
			break
		}
		// The live database holds listings this suite did not create; only the
		// test rows are asserted on.
		for _, l := range onlyTestRows(page) {
			if seen[l.ID] {
				t.Fatalf("listing %s returned twice", l.ID)
			}
			seen[l.ID] = true
		}
		last := page[len(page)-1]
		// The guard that matters is that the CURSOR ADVANCES: a page count is a
		// measure of how many listings the database happens to hold (this suite
		// runs against a live one too), while a cursor that stops moving is the
		// bug worth catching — it would make `make republish` loop forever.
		if !last.CreatedAt.After(afterCreated) && last.ID <= afterID {
			t.Fatalf("page %d did not advance the cursor (%v/%s → %v/%s)",
				pages, afterCreated, afterID, last.CreatedAt, last.ID)
		}
		afterCreated, afterID = last.CreatedAt, last.ID
		if pages > 10000 {
			t.Fatal("paging did not terminate")
		}
	}

	if !seen[ids[0]] || !seen[ids[1]] {
		t.Fatalf("live listings missing from the republish pages: %v (seen %v)", ids[:2], seen)
	}
	if seen[ids[2]] {
		t.Fatalf("archived listing %s must not be re-published", ids[2])
	}
}

// TestSellerPinBeatsTheSpread is the point of P1: a stored pin is the listing's
// location verbatim — no spreading, no snapping to the neighbourhood centroid.
func TestSellerPinBeatsTheSpread(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	l := newListing(time.Now().UnixNano())
	pinLat, pinLon := 45.5611, 18.6832 // ~150 m from the gornji-grad centroid (45.562, 18.684)
	l.PinLat, l.PinLon, l.PinSourceStored = &pinLat, &pinLon, model.PinSourceSeller
	if err := repo.CreateListing(ctx, l); err != nil {
		t.Fatalf("create: %v", err)
	}

	got, err := repo.GetByID(ctx, l.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Lat == nil || got.Lon == nil || *got.Lat != pinLat || *got.Lon != pinLon {
		t.Fatalf("pin not returned verbatim: %+v", got)
	}
	if got.PinSource != model.PinSourceSeller {
		t.Fatalf("PinSource = %q, want seller", got.PinSource)
	}
	if got.PinLat == nil || *got.PinLat != pinLat {
		t.Fatalf("stored pin columns not read back: %+v", got)
	}
}

// TestClearingThePinRestoresTheSpread covers the sell page's "back to the
// suggested location": the columns go back to NULL and the deterministic spread
// takes over again, on the same stored location.
func TestClearingThePinRestoresTheSpread(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	l := newListing(time.Now().UnixNano())
	pinLat, pinLon := 45.5611, 18.6832
	l.PinLat, l.PinLon, l.PinSourceStored = &pinLat, &pinLon, model.PinSourceSeller
	if err := repo.CreateListing(ctx, l); err != nil {
		t.Fatalf("create: %v", err)
	}
	withPin, err := repo.GetByID(ctx, l.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}

	// There is no seller-facing way to clear a pin any more (the pin is a
	// create-time decision), so the columns are cleared directly: this is the
	// read path's fallback under test, not a supported flow.
	pool := testPool(t)
	if _, err := pool.Exec(ctx,
		`UPDATE listings SET pin_lat = NULL, pin_lon = NULL, pin_source = NULL WHERE id = $1`, withPin.ID); err != nil {
		t.Fatalf("clear the pin: %v", err)
	}

	cleared, err := repo.GetByID(ctx, l.ID)
	if err != nil {
		t.Fatalf("get cleared: %v", err)
	}
	if cleared.PinLat != nil || cleared.PinLon != nil || cleared.PinSourceStored != "" {
		t.Fatalf("pin columns not cleared: %+v", cleared)
	}
	if cleared.PinSource != model.PinSourceLocation {
		t.Fatalf("PinSource = %q, want location", cleared.PinSource)
	}
	// Back on the spread: near the neighbourhood centroid but not on the pin.
	assertSpreadPin(t, cleared, 45.562, 18.684, 120)
	if *cleared.Lat == pinLat && *cleared.Lon == pinLon {
		t.Fatal("clearing the pin left the old exact point in place")
	}
}

// TestPinSurvivesAnUnrelatedEdit guards the split between the stored pin
// columns and the effective point scanListing derives: editing a listing
// (title/price) without touching the pin must not smear "location" over the
// seller's own provenance.
func TestPinSurvivesAnUnrelatedEdit(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	l := newListing(time.Now().UnixNano())
	pinLat, pinLon := 45.5611, 18.6832
	l.PinLat, l.PinLon, l.PinSourceStored = &pinLat, &pinLon, model.PinSourceSeller
	if err := repo.CreateListing(ctx, l); err != nil {
		t.Fatalf("create: %v", err)
	}

	got, err := repo.GetByID(ctx, l.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	// A price edit is the only write a published listing accepts now.
	if applied, err := repo.UpdateEditable(ctx, l.ID, 4242, got.Description, time.Now().UTC()); err != nil || !applied {
		t.Fatalf("edit: %v", err)
	}

	after, err := repo.GetByID(ctx, l.ID)
	if err != nil {
		t.Fatalf("get after: %v", err)
	}
	if after.PriceCents != 4242 {
		t.Fatalf("edit not applied: %+v", after)
	}
	if after.PinSource != model.PinSourceSeller || after.PinLat == nil || *after.PinLat != pinLat {
		t.Fatalf("pin lost or relabelled by an unrelated edit: %+v", after)
	}
}

// TestLocationByID covers the lookup the pin sanity check depends on.
func TestLocationByID(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	loc, err := repo.LocationByID(ctx, "gornji-grad")
	if err != nil {
		t.Fatalf("location by id: %v", err)
	}
	if loc == nil || loc.Type != model.LocationTypeNeighbourhood || loc.Name != "Gornji grad" {
		t.Fatalf("unexpected location: %+v", loc)
	}
	if loc.Lat == nil || *loc.Lat != 45.562 || loc.Lon == nil || *loc.Lon != 18.684 {
		t.Fatalf("location coords: %+v", loc)
	}
	missing, err := repo.LocationByID(ctx, "no-such-location")
	if err != nil {
		t.Fatalf("missing location: %v", err)
	}
	if missing != nil {
		t.Fatalf("expected nil for an unknown location, got %+v", missing)
	}
}

// TestListByIDsIsABoundedLookup: ?ids= exists for the listing page's
// "Nedavno pregledano" row, so it must return exactly those listings — and
// still nothing that is not advertised to this viewer.
func TestListByIDsIsABoundedLookup(t *testing.T) {
	repo := newTestRepo(t)
	cleanupTestListings(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()

	first := newListing(suffix)
	second := newListing(suffix + 1)
	hidden := newListing(suffix + 2)
	for _, l := range []*model.Listing{first, second, hidden} {
		if err := repo.CreateListing(ctx, l); err != nil {
			t.Fatalf("create %s: %v", l.ID, err)
		}
	}
	if applied, err := repo.SetRemoved(ctx, hidden.ID); err != nil || !applied {
		t.Fatalf("remove: %v (applied %v)", err, applied)
	}

	got, err := repo.List(ctx, model.BrowseQuery{IDs: []string{first.ID, second.ID}, Now: time.Now(), Limit: 100})
	if err != nil {
		t.Fatalf("list by ids: %v", err)
	}
	got = onlyTestRows(got)
	if len(got) != 2 {
		t.Fatalf("expected 2 listings by id, got %d: %+v", len(got), got)
	}

	// A removed listing is not visible, even to somebody holding its id.
	got, err = repo.List(ctx, model.BrowseQuery{IDs: []string{hidden.ID}, Now: time.Now(), Limit: 100})
	if err != nil {
		t.Fatalf("list removed by id: %v", err)
	}
	if len(onlyTestRows(got)) != 0 {
		t.Fatal("a removed listing came back from an id lookup")
	}

	// No ids at all means no id filter (the ordinary board), not "nothing".
	all, err := repo.List(ctx, model.BrowseQuery{Now: time.Now(), Limit: 100})
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	if len(onlyTestRows(all)) < 2 {
		t.Fatalf("an empty id list filtered the board down to %d rows", len(onlyTestRows(all)))
	}
}
