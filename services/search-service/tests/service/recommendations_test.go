package service_test

import (
	"context"
	"encoding/base64"
	"testing"

	sharedsearch "github.com/fv-fer/emptio/internal/pkg/search"
	"github.com/fv-fer/emptio/services/search-service/internal/repository"
	"github.com/fv-fer/emptio/services/search-service/internal/service"
	"github.com/fv-fer/emptio/services/search-service/internal/taxonomy"
)

// fakeSearcher returns canned hits for personalized searches (with category
// filters), attr searches (with AttrEq), and trending searches (without);
// records the offsets requested.
type fakeSearcher struct {
	personalized      []map[string]any
	attrs             []map[string]any
	trending          []map[string]any
	personalizedCalls int
	attrCalls         int
	trendingCalls     int
	lastOffset        int
}

func (f *fakeSearcher) SearchIndexes(_ context.Context, _ []string, _ string, flt sharedsearch.Filters, _ map[string][]string) ([]map[string]any, int64, error) {
	f.lastOffset = flt.Offset
	if len(flt.AttrEq) > 0 {
		f.attrCalls++
		return f.attrs, int64(len(f.attrs)), nil
	}
	if len(flt.CategoryIDs) > 0 {
		f.personalizedCalls++
		return f.personalized, int64(len(f.personalized)), nil
	}
	f.trendingCalls++
	return f.trending, int64(len(f.trending)), nil
}

// fakeRepo returns a canned profile.
type fakeRepo struct {
	cats []string
	locs []string
	top  []repository.AttrCount
}

func (f *fakeRepo) IncrementCategoryView(context.Context, string, string) error { return nil }
func (f *fakeRepo) IncrementLocationView(context.Context, string, string) error { return nil }
func (f *fakeRepo) IncrementAttrView(context.Context, string, string, string, string) error {
	return nil
}
func (f *fakeRepo) IsFirstListingView(context.Context, string, string) (bool, error) {
	return true, nil
}
func (f *fakeRepo) TopCategories(_ context.Context, _ string, _ int) ([]string, error) {
	return f.cats, nil
}
func (f *fakeRepo) TopLocations(_ context.Context, _ string, _ int) ([]string, error) {
	return f.locs, nil
}
func (f *fakeRepo) TopAttrs(_ context.Context, _, _ string, _ int) ([]repository.AttrCount, error) {
	return f.top, nil
}

func TestRecommendationsPersonalized(t *testing.T) {
	personalized := make([]map[string]any, 0, 20)
	for i := 0; i < 20; i++ {
		personalized = append(personalized, map[string]any{"id": "a"})
	}
	fs := &fakeSearcher{
		personalized: personalized,
		trending:     []map[string]any{{"id": "z"}},
	}
	svc := service.New(fs, taxonomy.NewStore(), &fakeRepo{cats: []string{"vehicles"}, locs: []string{"osijek"}}, nil)

	page, err := svc.Recommendations(context.Background(), "user-1", 20, "")
	if err != nil {
		t.Fatalf("recommendations: %v", err)
	}
	if page.Pool != "personalized" {
		t.Fatalf("pool = %q, want personalized", page.Pool)
	}
	if len(page.Items) != 20 || page.Items[0]["id"] != "a" {
		t.Fatalf("items = %v", page.Items)
	}
	if page.NextCursor == "" {
		t.Fatal("expected next_cursor for a full page")
	}
	if fs.personalizedCalls != 1 || fs.trendingCalls != 0 {
		t.Fatalf("calls = %d/%d, want 1/0", fs.personalizedCalls, fs.trendingCalls)
	}
}

func TestRecommendationsPersonalizedExhaustedFallsBackToTrending(t *testing.T) {
	fs := &fakeSearcher{
		personalized: []map[string]any{{"id": "a"}}, // fewer than limit
		trending:     []map[string]any{{"id": "z1"}, {"id": "z2"}},
	}
	svc := service.New(fs, taxonomy.NewStore(), &fakeRepo{cats: []string{"vehicles"}}, nil)

	page, err := svc.Recommendations(context.Background(), "user-1", 20, "")
	if err != nil {
		t.Fatalf("recommendations: %v", err)
	}
	if page.Pool != "trending" {
		t.Fatalf("pool = %q, want trending (fallback)", page.Pool)
	}
	if len(page.Items) != 3 { // a + z1 + z2
		t.Fatalf("items = %v, want 3", page.Items)
	}
	if fs.personalizedCalls != 1 || fs.trendingCalls != 1 {
		t.Fatalf("calls = %d/%d, want 1/1", fs.personalizedCalls, fs.trendingCalls)
	}
}

func TestRecommendationsTrendingTopUpSkipsServed(t *testing.T) {
	// The trending pool overlaps the personalized pool; the duplicate must
	// not be served twice.
	fs := &fakeSearcher{
		personalized: []map[string]any{{"id": "a"}},
		trending:     []map[string]any{{"id": "a"}, {"id": "z1"}},
	}
	svc := service.New(fs, taxonomy.NewStore(), &fakeRepo{cats: []string{"vehicles"}}, nil)

	page, err := svc.Recommendations(context.Background(), "user-1", 20, "")
	if err != nil {
		t.Fatalf("recommendations: %v", err)
	}
	if len(page.Items) != 2 { // a + z1 (a not repeated)
		t.Fatalf("items = %v, want 2 (no duplicate)", page.Items)
	}
	seen := map[string]bool{}
	for _, it := range page.Items {
		id, _ := it["id"].(string)
		if seen[id] {
			t.Fatalf("duplicate id %q in items %v", id, page.Items)
		}
		seen[id] = true
	}
}

func TestRecommendationsAttrTier(t *testing.T) {
	// The user viewed BMWs; the attr tier must serve the full page from
	// attrs.make=BMW hits and label the pool "attrs".
	attrs := make([]map[string]any, 0, 20)
	for i := 0; i < 20; i++ {
		attrs = append(attrs, map[string]any{"id": "bmw"})
	}
	fs := &fakeSearcher{
		attrs:        attrs,
		personalized: []map[string]any{{"id": "p"}},
	}
	svc := service.New(fs, taxonomy.NewStore(), &fakeRepo{
		cats: []string{"vehicles"},
		locs: []string{"osijek"},
		top:  []repository.AttrCount{{Key: "make", Value: "BMW", Count: 5}},
	}, nil)

	page, err := svc.Recommendations(context.Background(), "user-1", 20, "")
	if err != nil {
		t.Fatalf("recommendations: %v", err)
	}
	if page.Pool != "attrs" {
		t.Fatalf("pool = %q, want attrs", page.Pool)
	}
	if len(page.Items) != 20 {
		t.Fatalf("items = %d, want 20", len(page.Items))
	}
	if fs.attrCalls != 1 || fs.personalizedCalls != 0 {
		t.Fatalf("calls = attr:%d/personalized:%d, want 1/0", fs.attrCalls, fs.personalizedCalls)
	}
}

func TestRecommendationsAttrTierFallsThrough(t *testing.T) {
	// Only 1 BMW hit → the attr tier can't fill the page; falls through to
	// the category pool.
	fs := &fakeSearcher{
		attrs:        []map[string]any{{"id": "bmw-1"}},
		personalized: []map[string]any{{"id": "p-1"}},
	}
	svc := service.New(fs, taxonomy.NewStore(), &fakeRepo{
		cats: []string{"vehicles"},
		top:  []repository.AttrCount{{Key: "make", Value: "BMW", Count: 5}},
	}, nil)

	page, err := svc.Recommendations(context.Background(), "user-1", 20, "")
	if err != nil {
		t.Fatalf("recommendations: %v", err)
	}
	if page.Pool != "trending" {
		t.Fatalf("pool = %q, want trending (attr 1 + personalized 1 both short)", page.Pool)
	}
	if len(page.Items) != 2 { // bmw-1 + p-1
		t.Fatalf("items = %d, want 2", len(page.Items))
	}
	if fs.attrCalls != 1 || fs.personalizedCalls != 1 {
		t.Fatalf("calls = attr:%d/personalized:%d, want 1/1", fs.attrCalls, fs.personalizedCalls)
	}
}

func TestRecommendationsTrendingForColdUser(t *testing.T) {
	fs := &fakeSearcher{trending: []map[string]any{{"id": "z"}}}
	svc := service.New(fs, taxonomy.NewStore(), &fakeRepo{}, nil) // no profile

	page, err := svc.Recommendations(context.Background(), "user-1", 20, "")
	if err != nil {
		t.Fatalf("recommendations: %v", err)
	}
	if page.Pool != "trending" {
		t.Fatalf("pool = %q, want trending for cold user", page.Pool)
	}
	if len(page.Items) != 1 {
		t.Fatalf("items = %v", page.Items)
	}
	if fs.trendingCalls != 1 {
		t.Fatalf("trendingCalls = %d, want 1", fs.trendingCalls)
	}
}

func TestRecommendationsCursorStaysAliveWithMoreTrending(t *testing.T) {
	// Personalized pool is tiny (1 item), trending has 25 — the cursor must
	// stay alive so the client keeps scrolling instead of terminating at a
	// short page.
	trending := make([]map[string]any, 0, 25)
	for i := 0; i < 25; i++ {
		trending = append(trending, map[string]any{"id": "t"})
	}
	fs := &fakeSearcher{
		personalized: []map[string]any{{"id": "a"}},
		trending:     trending,
	}
	svc := service.New(fs, taxonomy.NewStore(), &fakeRepo{cats: []string{"vehicles"}}, nil)

	page, err := svc.Recommendations(context.Background(), "user-1", 20, "")
	if err != nil {
		t.Fatalf("recommendations: %v", err)
	}
	if page.Pool != "trending" {
		t.Fatalf("pool = %q, want trending", page.Pool)
	}
	if len(page.Items) != 20 {
		t.Fatalf("items = %d, want 20 (page filled by trending top-up)", len(page.Items))
	}
	if page.NextCursor == "" {
		t.Fatal("expected next_cursor while more trending exists")
	}
}

func TestRecommendationsCursorDiesWhenPoolExhausted(t *testing.T) {
	// 3 total items, limit 20 → page has 3, nothing left, no cursor.
	fs := &fakeSearcher{
		personalized: []map[string]any{{"id": "a"}},
		trending:     []map[string]any{{"id": "z1"}, {"id": "z2"}},
	}
	svc := service.New(fs, taxonomy.NewStore(), &fakeRepo{cats: []string{"vehicles"}}, nil)

	page, err := svc.Recommendations(context.Background(), "user-1", 20, "")
	if err != nil {
		t.Fatalf("recommendations: %v", err)
	}
	if page.NextCursor != "" {
		t.Fatalf("next_cursor = %q, want empty (pool exhausted)", page.NextCursor)
	}
	if len(page.Items) != 3 {
		t.Fatalf("items = %d, want 3", len(page.Items))
	}
}

func TestRecommendationsCursorAdvancesPage(t *testing.T) {
	fs := &fakeSearcher{trending: []map[string]any{{"id": "z"}}}
	svc := service.New(fs, taxonomy.NewStore(), &fakeRepo{}, nil)

	cursor := base64.StdEncoding.EncodeToString([]byte("off:7"))
	if _, err := svc.Recommendations(context.Background(), "user-1", 20, cursor); err != nil {
		t.Fatalf("recommendations: %v", err)
	}
	if fs.lastOffset != 7 {
		t.Fatalf("offset = %d, want 7 (cursor payload)", fs.lastOffset)
	}
}

func TestRecommendationsAttrMultiPageOffset(t *testing.T) {
	// 7 BMWs at offsets 0..6, limit 5: the attr tier fetches a widened
	// window, serves 5, and the next cursor must be off:5 (raw items
	// consumed), not off:15 (the window stride) — so the tail (bmw-5,
	// bmw-6) is reachable on the next page without gaps.
	attrs := []map[string]any{
		{"id": "bmw-0"}, {"id": "bmw-1"}, {"id": "bmw-2"}, {"id": "bmw-3"},
		{"id": "bmw-4"}, {"id": "bmw-5"}, {"id": "bmw-6"},
	}
	fs := &fakeSearcher{attrs: attrs}
	svc := service.New(fs, taxonomy.NewStore(), &fakeRepo{
		cats: []string{"vehicles"},
		top:  []repository.AttrCount{{Key: "make", Value: "BMW", Count: 7}},
	}, nil)

	page, err := svc.Recommendations(context.Background(), "user-1", 5, "")
	if err != nil {
		t.Fatalf("recommendations: %v", err)
	}
	if page.Pool != "attrs" {
		t.Fatalf("pool = %q, want attrs", page.Pool)
	}
	if len(page.Items) != 5 {
		t.Fatalf("items = %d, want 5", len(page.Items))
	}
	if id, _ := page.Items[0]["id"].(string); id != "bmw-0" {
		t.Fatalf("items[0] = %s, want bmw-0", id)
	}
	decoded, err := base64.StdEncoding.DecodeString(page.NextCursor)
	if err != nil {
		t.Fatalf("decode cursor: %v", err)
	}
	if string(decoded) != "off:5" {
		t.Fatalf("next_cursor = %s, want off:5 (5 raw items consumed)", decoded)
	}
}

func TestRecommendationsInvalidLimitDefaults(t *testing.T) {
	fs := &fakeSearcher{trending: []map[string]any{}}
	svc := service.New(fs, taxonomy.NewStore(), &fakeRepo{}, nil)
	page, err := svc.Recommendations(context.Background(), "user-1", 0, "")
	if err != nil {
		t.Fatalf("recommendations: %v", err)
	}
	if page.NextCursor != "" {
		t.Fatalf("empty page must have no next_cursor, got %q", page.NextCursor)
	}
}

func TestRecommendationsDropsViewed(t *testing.T) {
	// No redis → nothing is dropped (viewed set empty).
	fs := &fakeSearcher{personalized: []map[string]any{{"id": "a"}}}
	svc := service.New(fs, taxonomy.NewStore(), &fakeRepo{cats: []string{"vehicles"}}, nil)
	page, err := svc.Recommendations(context.Background(), "user-1", 20, "")
	if err != nil {
		t.Fatalf("recommendations: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0]["id"] != "a" {
		t.Fatalf("items = %v", page.Items)
	}
}
