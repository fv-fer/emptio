// Package service provides the search query layer over Meilisearch and the
// view-profile recording for recommendations.
package service

import (
	"context"
	"encoding/base64"
	"fmt"
	"sort"
	"time"

	sharedsearch "github.com/fv-fer/emptio/internal/pkg/search"
	"github.com/fv-fer/emptio/services/search-service/internal/consumer"
	"github.com/fv-fer/emptio/services/search-service/internal/history"
	"github.com/fv-fer/emptio/services/search-service/internal/taxonomy"
	goredis "github.com/redis/go-redis/v9"
)

const legacyIndex = "listings"

// ProfileRepository is the service's view of the durable view-profile store.
type ProfileRepository interface {
	IncrementCategoryView(ctx context.Context, userID, categoryID string) error
	IncrementLocationView(ctx context.Context, userID, locationID string) error
	TopCategories(ctx context.Context, userID string, n int) ([]string, error)
	TopLocations(ctx context.Context, userID string, n int) ([]string, error)
}

// Searcher is the service's view of the search client (interface so unit
// tests can fake Meilisearch).
type Searcher interface {
	SearchIndexes(ctx context.Context, indexes []string, query string, f sharedsearch.Filters, allowedAttr map[string][]string) ([]map[string]any, int64, error)
}

// SearchService answers search queries against the per-category indexes and
// records view events into the durable profile + dedup cache.
type SearchService struct {
	client   Searcher
	taxonomy *taxonomy.Store
	repo     ProfileRepository
	rdb      *goredis.Client
}

// RecommendationPage is one page of an infinite-scroll stream.
type RecommendationPage struct {
	Items      []map[string]any `json:"items"`
	NextCursor string           `json:"next_cursor"`
	Pool       string           `json:"pool"`
}

const (
	poolPersonalized = "personalized"
	poolTrending     = "trending"
)

// maxRecommendationLimit caps ?limit= (infinite scroll defaults to 20).
const maxRecommendationLimit = 50

func New(client Searcher, store *taxonomy.Store, repo ProfileRepository, rdb *goredis.Client) *SearchService {
	return &SearchService{client: client, taxonomy: store, repo: repo, rdb: rdb}
}

// RecordView upserts the durable category/location counts and pushes the
// listing id into the recent-views dedup cache. Best-effort per source: the
// cache push failure is logged only by the consumer; the counts are the
// signal.
func (s *SearchService) RecordView(ctx context.Context, userID, listingID, categoryID, locationID string, viewedAt time.Time) error {
	if s.repo != nil {
		if err := s.repo.IncrementCategoryView(ctx, userID, categoryID); err != nil {
			return err
		}
		if err := s.repo.IncrementLocationView(ctx, userID, locationID); err != nil {
			return err
		}
	}
	if s.rdb != nil && listingID != "" {
		if err := history.PushView(ctx, s.rdb, userID, listingID); err != nil {
			return err
		}
	}
	_ = viewedAt // reserved for future recency weighting
	return nil
}

// Search delegates to the search client. The category filters resolve to the
// root category's index (a parent category searches its whole subtree);
// searches without a category filter fan out across every root index plus the
// legacy index. Attribute filters are only sent to indexes that expose the
// key (per-category filterable attrs). Returns raw hits and the total number
// of matching documents.
func (s *SearchService) Search(ctx context.Context, query string, f sharedsearch.Filters) ([]map[string]any, int64, error) {
	indexes, allowedAttr := s.resolveIndexes(f)
	if len(indexes) == 0 {
		return nil, 0, nil
	}
	return s.client.SearchIndexes(ctx, indexes, query, f, allowedAttr)
}

// Recommendations returns one infinite-scroll page of items related to the
// user's view profile: top categories/locations first ("personalized" pool),
// falling back to trending (all active listings) when the personalized pool
// is exhausted or the user has no profile yet. Recently viewed ids are
// dropped. The cursor is the Meilisearch page offset, base64-encoded.
func (s *SearchService) Recommendations(ctx context.Context, userID string, limit int, cursor string) (RecommendationPage, error) {
	if limit < 1 || limit > maxRecommendationLimit {
		limit = 20
	}
	page := 1
	if cursor != "" {
		if p, err := decodeCursor(cursor); err == nil && p > 0 {
			page = p
		}
	}

	viewed := map[string]bool{}
	if s.rdb != nil {
		if ids, err := history.RecentViews(ctx, s.rdb, userID); err == nil {
			for _, id := range ids {
				viewed[id] = true
			}
		}
	}

	pool := poolTrending
	var cats, locs []string
	if s.repo != nil {
		if c, err := s.repo.TopCategories(ctx, userID, 3); err == nil && len(c) > 0 {
			cats = c
			pool = poolPersonalized
		}
		if l, err := s.repo.TopLocations(ctx, userID, 2); err == nil {
			locs = l
		}
	}

	f := sharedsearch.Filters{CategoryIDs: cats, LocationIDs: locs, Page: page, PerPage: limit}
	items, _, err := s.Search(ctx, "", f)
	if err != nil {
		return RecommendationPage{}, err
	}
	items = dropViewed(items, viewed)

	// Personalized pool can't fill the page (after dropping viewed ids):
	// top up with trending so the scroll never visibly ends. A fresh search
	// without category filters spans every index — trending = newest active.
	// The cursor stays alive while more trending exists beyond this window,
	// so the client keeps scrolling into deeper pages (both pools advance in
	// lockstep; within-page duplicates and viewed ids are dropped).
	if pool == poolPersonalized && len(items) < limit {
		pool = poolTrending
		f2 := sharedsearch.Filters{Page: page, PerPage: limit}
		trend, trendTotal, err := s.Search(ctx, "", f2)
		if err != nil {
			return RecommendationPage{}, err
		}
		served := map[string]bool{}
		for _, it := range items {
			if id, _ := it["id"].(string); id != "" {
				served[id] = true
			}
		}
		trend = dropViewed(trend, viewed)
		trend = dropServed(trend, served)
		items = append(items, trend...)
		if len(items) > limit {
			items = items[:limit]
		}
		// Keep scrolling when the trending window is full or more trending
		// exists beyond it.
		next := ""
		if len(items) == limit || trendTotal > int64(page*limit) {
			next = encodeCursor(page + 1)
		}
		return RecommendationPage{Items: items, NextCursor: next, Pool: pool}, nil
	}

	if len(items) > limit {
		items = items[:limit]
	}

	next := ""
	if len(items) == limit {
		next = encodeCursor(page + 1)
	}
	return RecommendationPage{Items: items, NextCursor: next, Pool: pool}, nil
}

// Viewed returns the user's recently viewed listing ids (most recent first).
func (s *SearchService) Viewed(ctx context.Context, userID string) ([]string, error) {
	if s.rdb == nil {
		return []string{}, nil
	}
	return history.RecentViews(ctx, s.rdb, userID)
}

// dropViewed removes items whose id is in the viewed set (in place of the
// slice's backing array where possible).
func dropViewed(items []map[string]any, viewed map[string]bool) []map[string]any {
	out := items[:0]
	for _, it := range items {
		id, _ := it["id"].(string)
		if !viewed[id] {
			out = append(out, it)
		}
	}
	return out
}

// dropServed removes items whose id is already in the served set.
func dropServed(items []map[string]any, served map[string]bool) []map[string]any {
	out := items[:0]
	for _, it := range items {
		id, _ := it["id"].(string)
		if !served[id] {
			out = append(out, it)
		}
	}
	return out
}

// encodeCursor packs the page offset into a URL-safe cursor.
func encodeCursor(page int) string {
	return base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf("page:%d", page)))
}

// decodeCursor parses a cursor produced by encodeCursor; errors yield 0.
func decodeCursor(cursor string) (int, error) {
	raw, err := base64.StdEncoding.DecodeString(cursor)
	if err != nil {
		return 0, err
	}
	var page int
	if _, err := fmt.Sscanf(string(raw), "page:%d", &page); err != nil {
		return 0, err
	}
	return page, nil
}

// resolveIndexes maps the category filters to concrete index names and, for
// each index, the attribute keys its filterable attrs.* set exposes.
func (s *SearchService) resolveIndexes(f sharedsearch.Filters) ([]string, map[string][]string) {
	set := map[string]bool{}
	allowedAttr := map[string][]string{}
	addCategory := func(id string) {
		if root := s.taxonomy.RootOf(id); root != "" {
			set[consumerIndex(root)] = true
			allowedAttr[consumerIndex(root)] = s.taxonomy.AllKeys(root)
		} else {
			set[legacyIndex] = true
		}
	}

	if f.CategoryID != "" {
		addCategory(f.CategoryID)
	} else {
		for _, id := range f.CategoryIDs {
			addCategory(id)
		}
	}
	if len(set) == 0 {
		// No category filter: search every root index + the legacy fallback.
		for _, root := range s.taxonomy.Roots() {
			set[consumerIndex(root)] = true
			allowedAttr[consumerIndex(root)] = s.taxonomy.AllKeys(root)
		}
		set[legacyIndex] = true
	}
	indexes := make([]string, 0, len(set))
	for idx := range set {
		indexes = append(indexes, idx)
	}
	sort.Strings(indexes)
	return indexes, allowedAttr
}

// consumerIndex mirrors the consumer's index naming (listings_<root>).
func consumerIndex(root string) string {
	return consumer.IndexPrefix + root
}
