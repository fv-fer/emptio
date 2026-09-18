package service_test

import (
	"context"
	"strings"
	"testing"

	sharedsearch "github.com/fv-fer/emptio/internal/pkg/search"
	"github.com/fv-fer/emptio/services/search-service/internal/service"
	"github.com/fv-fer/emptio/services/search-service/internal/taxonomy"
)

// scriptedSearcher answers with a script keyed by the index names it is asked
// for, and records every query — the shape the "similar" tests need, because
// the interesting behaviour is WHICH index gets asked and with WHAT filter.
type scriptedSearcher struct {
	byIndex map[string][]map[string]any
	totals  map[string]int64
	queries []string // one line per call: "index|query|filter"
	reply   func(indexes []string, query string, f sharedsearch.Filters) ([]map[string]any, int64, error)
}

func (s *scriptedSearcher) SearchIndexes(_ context.Context, indexes []string, query string, f sharedsearch.Filters, _ map[string][]string) ([]map[string]any, int64, error) {
	s.queries = append(s.queries, indexes[0]+"|"+query+"|"+sharedsearch.BuildFilter(f))
	if s.reply != nil {
		return s.reply(indexes, query, f)
	}
	var hits []map[string]any
	var total int64
	for _, idx := range indexes {
		hits = append(hits, s.byIndex[idx]...)
		total += s.totals[idx]
	}
	return hits, total, nil
}

// bikeStore is a two-level taxonomy: vehicles > bicycles, plus furniture.
func bikeStore() *taxonomy.Store {
	store := taxonomy.NewStore()
	store.Apply([]taxonomy.Category{
		{ID: "vehicles", Name: "Vozila"},
		{ID: "bicycles", Name: "Bicikli", ParentID: ptr("vehicles")},
		{ID: "furniture", Name: "Namještaj"},
	}, nil)
	return store
}

func doc(id, title string, price int64, category string) map[string]any {
	return map[string]any{
		"id": id, "title": title, "price_cents": float64(price), "category_id": category,
	}
}

// TestSimilarNeverReturnsTheListingItself: the row sits under the listing; the
// listing is the one thing that must not appear in it.
func TestSimilarNeverReturnsTheListingItself(t *testing.T) {
	searcher := &scriptedSearcher{
		byIndex: map[string][]map[string]any{
			"listings_vehicles": {
				doc("lst-self", "Trek Marlin 5", 30000, "bicycles"),
				doc("lst-1", "Cube Aim", 31000, "bicycles"),
				doc("lst-2", "Giant Talon", 29000, "bicycles"),
				doc("lst-3", "Scott Aspect", 32000, "bicycles"),
				doc("lst-4", "Kona Lava Dome", 28000, "bicycles"),
			},
		},
	}
	svc := service.New(searcher, bikeStore(), nil, nil)

	hits, err := svc.Similar(context.Background(), "lst-self", 12)
	if err != nil {
		t.Fatalf("similar: %v", err)
	}
	if len(hits) != 4 {
		t.Fatalf("got %d similar listings, want 4 (itself excluded)", len(hits))
	}
	for _, h := range hits {
		if h["id"] == "lst-self" {
			t.Fatal("the listing appeared in its own similar row")
		}
	}
}

// TestSimilarSendsAPriceBand: ±40 % is what stops "iPhone 15 Pro" from
// returning chargers.
func TestSimilarSendsAPriceBand(t *testing.T) {
	searcher := &scriptedSearcher{
		byIndex: map[string][]map[string]any{
			"listings_vehicles": {doc("lst-self", "Trek Marlin 5", 30000, "bicycles")},
		},
	}
	svc := service.New(searcher, bikeStore(), nil, nil)

	if _, err := svc.Similar(context.Background(), "lst-self", 12); err != nil {
		t.Fatalf("similar: %v", err)
	}
	// queries[0] is the "find the listing itself" lookup; the price band is on
	// the similarity query that follows it.
	if len(searcher.queries) < 2 {
		t.Fatalf("queries = %v, want a lookup and then the similarity search", searcher.queries)
	}
	filter := searcher.queries[1]
	for _, want := range []string{"price_cents >= 18000", "price_cents <= 42000"} {
		if !strings.Contains(filter, want) {
			t.Fatalf("filter %q is missing %q", filter, want)
		}
	}
}

// TestSimilarFallsBackToTheRootCategory: a leaf with one hit is too thin for a
// row, so the root's index (which holds the whole subtree) is asked as well —
// and the leaf's own hits stay in front, because they are the better answer.
func TestSimilarFallsBackToTheRootCategory(t *testing.T) {
	searcher := &scriptedSearcher{
		byIndex: map[string][]map[string]any{
			"listings_vehicles": {
				// The leaf's own hits come first in the index reply; the root
				// query is answered by the same fake, so the test drives the
				// fallback through the "reply" hook instead.
			},
		},
		reply: func(_ []string, _ string, f sharedsearch.Filters) ([]map[string]any, int64, error) {
			if f.CategoryID == "bicycles" {
				return []map[string]any{
					doc("lst-self", "Trek Marlin 5", 30000, "bicycles"),
					doc("lst-1", "Cube Aim", 31000, "bicycles"),
				}, 2, nil
			}
			// The root fallback: another bicycle plus something from a sibling
			// leaf that shares the root index.
			return []map[string]any{
				doc("lst-1", "Cube Aim", 31000, "bicycles"),
				doc("lst-2", "Giant Talon", 29000, "bicycles"),
				doc("lst-3", "Scott Aspect", 32000, "bicycles"),
				doc("lst-4", "Kona Lava Dome", 28000, "bicycles"),
			}, 4, nil
		},
	}
	svc := service.New(searcher, bikeStore(), nil, nil)

	hits, err := svc.Similar(context.Background(), "lst-self", 12)
	if err != nil {
		t.Fatalf("similar: %v", err)
	}
	if len(hits) != 4 {
		t.Fatalf("got %d hits, want 4 (one from the leaf, then the root's)", len(hits))
	}
	if hits[0]["id"] != "lst-1" {
		t.Fatalf("the leaf's own hit is not first: %v", hits[0]["id"])
	}
	// A lookup for the listing itself, the three leaf passes, then the root's
	// two: every pass re-finds lst-1, and the merge is what stops it appearing
	// twice.
	if len(searcher.queries) != 6 {
		t.Fatalf("queries = %v, want the lookup, three leaf passes and two root ones", searcher.queries)
	}
	if !strings.Contains(searcher.queries[1], `category_id = "bicycles"`) {
		t.Fatalf("the leaf query is not filtered to the leaf: %q", searcher.queries[1])
	}
	// The root fallback queries the root's index without a category filter (the
	// index already IS the subtree).
	last := searcher.queries[len(searcher.queries)-1]
	if !strings.HasPrefix(last, "listings_vehicles|") {
		t.Fatalf("the last pass is not the root's index: %q", last)
	}
	if strings.Contains(last, "category_id") {
		t.Fatalf("the root fallback should not filter by category: %q", last)
	}
}

// TestSimilarSurvivesATitleNoOtherListingShares is the reported bug: a listing
// whose title shares no word with its neighbours came back with an empty row.
// Meilisearch answers a query with the documents matching its terms and no
// others, so "Nakon potvrde — bicikl" beside "Stari bicikl" matches only
// itself — the words that make a title unique are the words nobody else has.
// The row is filled by the pass that carries no query at all.
func TestSimilarSurvivesATitleNoOtherListingShares(t *testing.T) {
	unique := func() []map[string]any {
		return []map[string]any{doc("lst-self", "Nakon potvrde — bicikl", 15000, "bicycles")}
	}
	searcher := &scriptedSearcher{
		reply: func(_ []string, query string, f sharedsearch.Filters) ([]map[string]any, int64, error) {
			if len(f.IDs) > 0 || query != "" {
				// The lookup by id, and then the title used as a query: both
				// return the listing itself and nothing else.
				return unique(), 1, nil
			}
			return []map[string]any{
				doc("lst-1", "Stari bicikl", 16000, "bicycles"),
				doc("lst-2", "Novi bicikl", 14000, "bicycles"),
				doc("lst-3", "Bicikl dok je pauza", 15000, "bicycles"),
			}, 3, nil
		},
	}
	svc := service.New(searcher, bikeStore(), nil, nil)

	hits, err := svc.Similar(context.Background(), "lst-self", 12)
	if err != nil {
		t.Fatalf("similar: %v", err)
	}
	if len(hits) != 3 {
		t.Fatalf("got %d hits, want the 3 the query-less pass found", len(hits))
	}
	if len(searcher.queries) < 2 || !strings.Contains(searcher.queries[1], "Nakon potvrde") {
		t.Fatalf("the first pass should carry the title as its query: %v", searcher.queries)
	}
	if strings.Contains(searcher.queries[2], "Nakon potvrde") {
		t.Fatalf("the second pass should have dropped the title: %q", searcher.queries[2])
	}
}

// TestSimilarDropsThePriceBandBeforeWideningToTheRoot: a leaf that is thin
// because its prices are spread wide is filled from the leaf at ANY price —
// asked before the root, because another bicycle at a different price is a
// better answer than a sibling leaf's listing at the same one.
func TestSimilarDropsThePriceBandBeforeWideningToTheRoot(t *testing.T) {
	searcher := &scriptedSearcher{
		reply: func(_ []string, _ string, f sharedsearch.Filters) ([]map[string]any, int64, error) {
			if len(f.IDs) > 0 {
				return []map[string]any{doc("lst-self", "Trek Marlin 5", 500000, "bicycles")}, 1, nil
			}
			if f.CategoryID == "bicycles" && f.PriceMin == nil && f.PriceMax == nil {
				return []map[string]any{doc("lst-9", "Jeftin bicikl", 9000, "bicycles")}, 1, nil
			}
			return nil, 0, nil
		},
	}
	svc := service.New(searcher, bikeStore(), nil, nil)

	hits, err := svc.Similar(context.Background(), "lst-self", 12)
	if err != nil {
		t.Fatalf("similar: %v", err)
	}
	if len(hits) != 1 || hits[0]["id"] != "lst-9" {
		t.Fatalf("hits = %v, want the out-of-band bicycle", hits)
	}
	if len(searcher.queries) < 4 {
		t.Fatalf("queries = %v, want a third, band-less leaf pass", searcher.queries)
	}
	if strings.Contains(searcher.queries[3], "price_cents") {
		t.Fatalf("the third leaf pass still carries the band: %q", searcher.queries[3])
	}
	// The band stays on for the first two passes.
	if !strings.Contains(searcher.queries[1], "price_cents >= 300000") {
		t.Fatalf("the first pass lost its band: %q", searcher.queries[1])
	}
}

// TestSimilarRootLadderEndsWithoutTheBand: when the leaf holds nothing else AND
// the whole section holds nothing at a comparable price, the section at any
// price is still a row — the band is a preference, not a promise, and an empty
// space where listings should be has no explanation the reader can see.
func TestSimilarRootLadderEndsWithoutTheBand(t *testing.T) {
	searcher := &scriptedSearcher{
		reply: func(_ []string, _ string, f sharedsearch.Filters) ([]map[string]any, int64, error) {
			if len(f.IDs) > 0 {
				return []map[string]any{doc("lst-self", "Trek Marlin 5", 500000, "bicycles")}, 1, nil
			}
			if f.PriceMin != nil {
				return nil, 0, nil // nothing anywhere is within ±40 %
			}
			if f.CategoryID == "bicycles" {
				return []map[string]any{doc("lst-9", "Jeftin bicikl", 9000, "bicycles")}, 1, nil
			}
			// The section without the band: the only other listings there are.
			return []map[string]any{
				doc("lst-9", "Jeftin bicikl", 9000, "bicycles"),
				doc("lst-8", "Sofa", 8000, "furniture"),
			}, 2, nil
		},
	}
	svc := service.New(searcher, bikeStore(), nil, nil)

	hits, err := svc.Similar(context.Background(), "lst-self", 12)
	if err != nil {
		t.Fatalf("similar: %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("got %d hits, want the section's 2", len(hits))
	}
	last := searcher.queries[len(searcher.queries)-1]
	if strings.Contains(last, "price_cents") {
		t.Fatalf("the last rung still carries the band: %q", last)
	}
	// The rung before it is the same section WITH the band — the order is what
	// keeps the band a preference rather than dropping it too early.
	if !strings.Contains(searcher.queries[len(searcher.queries)-2], "price_cents") {
		t.Fatalf("the band was dropped two rungs too early: %q", searcher.queries[len(searcher.queries)-2])
	}
}

// TestSimilarOfAnUnknownListingIsAnEmptyRow: a race with the index is not an
// error the listing page should show.
func TestSimilarOfAnUnknownListingIsAnEmptyRow(t *testing.T) {
	svc := service.New(&scriptedSearcher{}, bikeStore(), nil, nil)
	hits, err := svc.Similar(context.Background(), "lst-gone", 12)
	if err != nil {
		t.Fatalf("similar: %v", err)
	}
	if len(hits) != 0 {
		t.Fatalf("got %d hits for an unknown listing", len(hits))
	}
}

// TestViewedCardsKeepsTheViewOrder: the row shows what was viewed most
// recently, so the index's own ordering must not decide it.
func TestViewedCardsKeepsTheViewOrder(t *testing.T) {
	searcher := &scriptedSearcher{
		reply: func(_ []string, _ string, f sharedsearch.Filters) ([]map[string]any, int64, error) {
			if len(f.IDs) == 0 {
				// The "find the listing by id" call (not used by ViewedCards).
				return nil, 0, nil
			}
			// Deliberately the wrong order, and one id that no longer exists.
			return []map[string]any{
				doc("lst-b", "Older view", 10000, "furniture"),
				doc("lst-a", "Newest view", 20000, "furniture"),
			}, 2, nil
		},
	}
	rdb := testRedis(t)
	svc := service.New(searcher, bikeStore(), nil, rdb)
	ctx := context.Background()
	user := uniqueUser("viewed")
	// Pushed in view order, so the last one pushed is the most recent: lst-a
	// was viewed after lst-gone, which was viewed after lst-b.
	if err := pushViews(ctx, rdb, user, "lst-b", "lst-gone", "lst-a"); err != nil {
		t.Fatalf("push views: %v", err)
	}

	items, err := svc.ViewedCards(ctx, user, 12)
	if err != nil {
		t.Fatalf("viewed cards: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("got %d cards, want 2 (the missing id drops out)", len(items))
	}
	if items[0]["id"] != "lst-a" || items[1]["id"] != "lst-b" {
		t.Fatalf("order = %v, %v; want the view order", items[0]["id"], items[1]["id"])
	}
	cleanupRedis(t, user)
}
