package service_test

import (
	"context"
	"encoding/base64"
	"testing"

	sharedsearch "github.com/fv-fer/emptio/internal/pkg/search"
	"github.com/fv-fer/emptio/services/search-service/internal/service"
	"github.com/fv-fer/emptio/services/search-service/internal/taxonomy"
)

// fakeSearcher returns canned hits for personalized searches (with category
// filters) and trending searches (without).
type fakeSearcher struct {
	personalized      []map[string]any
	trending          []map[string]any
	personalizedCalls int
	trendingCalls     int
}

func (f *fakeSearcher) SearchIndexes(_ context.Context, _ []string, _ string, flt sharedsearch.Filters, _ map[string][]string) ([]map[string]any, int64, error) {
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
}

func (f *fakeRepo) IncrementCategoryView(context.Context, string, string) error { return nil }
func (f *fakeRepo) IncrementLocationView(context.Context, string, string) error { return nil }
func (f *fakeRepo) TopCategories(_ context.Context, _ string, _ int) ([]string, error) {
	return f.cats, nil
}
func (f *fakeRepo) TopLocations(_ context.Context, _ string, _ int) ([]string, error) {
	return f.locs, nil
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

	cursor := base64.StdEncoding.EncodeToString([]byte("page:2"))
	if _, err := svc.Recommendations(context.Background(), "user-1", 20, cursor); err != nil {
		t.Fatalf("recommendations: %v", err)
	}
	if fs.trendingCalls != 1 {
		t.Fatalf("trendingCalls = %d, want 1", fs.trendingCalls)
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
