// Package service provides the search query layer over Meilisearch and the
// view-profile recording for recommendations.
package service

import (
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"sort"
	"time"

	sharedsearch "github.com/fv-fer/emptio/internal/pkg/search"
	"github.com/fv-fer/emptio/services/search-service/internal/consumer"
	"github.com/fv-fer/emptio/services/search-service/internal/history"
	"github.com/fv-fer/emptio/services/search-service/internal/repository"
	"github.com/fv-fer/emptio/services/search-service/internal/taxonomy"
	goredis "github.com/redis/go-redis/v9"
)

const legacyIndex = "listings"

// ProfileRepository is the service's view of the durable view-profile store.
type ProfileRepository interface {
	IncrementCategoryView(ctx context.Context, userID, categoryID string) error
	IncrementLocationView(ctx context.Context, userID, locationID string) error
	IncrementAttrView(ctx context.Context, userID, categoryID, key, value string) error
	IsFirstListingView(ctx context.Context, listingID, userID string) (bool, error)
	TopCategories(ctx context.Context, userID string, n int) ([]string, error)
	TopLocations(ctx context.Context, userID string, n int) ([]string, error)
	TopAttrs(ctx context.Context, userID, categoryID string, n int) ([]repository.AttrCount, error)
}

// Searcher is the service's view of the search client (interface so unit
// tests can fake Meilisearch).
type Searcher interface {
	SearchIndexes(ctx context.Context, indexes []string, query string, f sharedsearch.Filters, allowedAttr map[string][]string) ([]map[string]any, int64, error)
}

// ViewsIndexer bumps a document's views counter. The search client implements
// it; the views consumer path uses it to keep the "most views" sort fresh.
type ViewsIndexer interface {
	IncrementViews(ctx context.Context, index, id string) error
}

// SearchService answers search queries against the per-category indexes and
// records view events into the durable profile + dedup cache.
type SearchService struct {
	client   Searcher
	taxonomy *taxonomy.Store
	repo     ProfileRepository
	rdb      *goredis.Client
	indexer  ViewsIndexer
}

// RecommendationPage is one page of an infinite-scroll stream.
type RecommendationPage struct {
	Items      []map[string]any `json:"items"`
	NextCursor string           `json:"next_cursor"`
	Pool       string           `json:"pool"`
}

const (
	poolPersonalized = "personalized"
	poolAttrs        = "attrs"
	poolTrending     = "trending"
)

// maxRecommendationLimit caps ?limit= (infinite scroll defaults to 20).
const maxRecommendationLimit = 50

func New(client Searcher, store *taxonomy.Store, repo ProfileRepository, rdb *goredis.Client) *SearchService {
	s := &SearchService{client: client, taxonomy: store, repo: repo, rdb: rdb}
	if idx, ok := client.(ViewsIndexer); ok {
		s.indexer = idx
	}
	return s
}

// RecordView upserts the durable category/location counts and pushes the
// listing id into the recent-views dedup cache. Best-effort per source: the
// cache push failure is logged only by the consumer; the counts are the
// signal. The Meilisearch views counter is bumped last — and only for the
// viewer's FIRST view of the listing (listing_views dedupe, so the counter
// counts each person at most once); its failure is logged only, never fatal.
func (s *SearchService) RecordView(ctx context.Context, userID, listingID, categoryID, locationID string, attrs map[string]string, viewedAt time.Time) error {
	if s.repo != nil {
		if err := s.repo.IncrementCategoryView(ctx, userID, categoryID); err != nil {
			return err
		}
		if err := s.repo.IncrementLocationView(ctx, userID, locationID); err != nil {
			return err
		}
		for k, v := range attrs {
			if err := s.repo.IncrementAttrView(ctx, userID, categoryID, k, v); err != nil {
				return err
			}
		}
	}
	if s.rdb != nil && listingID != "" {
		if err := history.PushView(ctx, s.rdb, userID, listingID); err != nil {
			return err
		}
	}
	if s.indexer != nil && s.taxonomy != nil && listingID != "" {
		first := true // repo-less tests keep bumping every event
		if s.repo != nil {
			claimed, err := s.repo.IsFirstListingView(ctx, listingID, userID)
			if err != nil {
				return err
			}
			first = claimed
		}
		if !first {
			return nil // repeat viewer — the counters already counted them
		}
		root := s.taxonomy.RootOf(categoryID)
		index := legacyIndex
		if root != "" {
			index = consumer.IndexPrefix + root
		}
		if err := s.indexer.IncrementViews(ctx, index, listingID); err != nil {
			slog.Warn("increment listing views", "listing_id", listingID, "index", index, "error", err)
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
// user's view profile: the attribute tier first (top attr value within the
// top category, e.g. make=BMW), then the category/location pool, falling back
// to trending (all active listings) so the scroll never visibly ends. Recently
// viewed ids are dropped. The cursor carries the raw Meilisearch offset, so
// pages advance without gaps or repeats even when viewed ids are dropped from
// the fetched window.
func (s *SearchService) Recommendations(ctx context.Context, userID string, limit int, cursor string) (RecommendationPage, error) {
	if limit < 1 || limit > maxRecommendationLimit {
		limit = 20
	}
	offset := 0
	if cursor != "" {
		if o, err := decodeCursor(cursor); err == nil && o >= 0 {
			offset = o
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

	// Attribute tier: the top attribute value within the user's top category
	// (e.g. make=BMW beats make=Renault when BMWs are viewed more). The fetch
	// window is widened so dropping viewed ids can't starve the page; the
	// cursor advances by the number of raw items consumed, never by a fixed
	// page stride, so no BMW is skipped on the next page.
	items := []map[string]any{}
	served := map[string]bool{}
	if pool == poolPersonalized && len(cats) > 0 && s.repo != nil {
		if top, err := s.repo.TopAttrs(ctx, userID, cats[0], 1); err == nil && len(top) > 0 {
			fa := sharedsearch.Filters{
				CategoryIDs: cats[:1],
				LocationIDs: locs,
				AttrEq:      map[string]string{top[0].Key: top[0].Value},
				Offset:      offset,
				PerPage:     limit * 3,
			}
			attrItems, _, err := s.Search(ctx, "", fa)
			if err != nil {
				return RecommendationPage{}, err
			}
			attrItems, consumed := consume(attrItems, viewed, nil, limit)
			if len(attrItems) == limit {
				return RecommendationPage{Items: attrItems, NextCursor: encodeCursor(offset + consumed), Pool: poolAttrs}, nil
			}
			items = append(items, attrItems...)
			for _, it := range attrItems {
				if id, _ := it["id"].(string); id != "" {
					served[id] = true
				}
			}
		}
	}

	f := sharedsearch.Filters{CategoryIDs: cats, LocationIDs: locs, Offset: offset, PerPage: limit}
	poolItems, _, err := s.Search(ctx, "", f)
	if err != nil {
		return RecommendationPage{}, err
	}
	poolItems, _ = consume(poolItems, viewed, served, limit)
	items = append(items, poolItems...)

	// Personalized pool can't fill the page (after dropping viewed ids):
	// top up with trending so the scroll never visibly ends. A fresh search
	// without category filters spans every index — trending = newest active.
	// The cursor stays alive while more trending exists beyond this window.
	if pool == poolPersonalized && len(items) < limit {
		pool = poolTrending
		f2 := sharedsearch.Filters{Offset: offset, PerPage: limit}
		trend, trendTotal, err := s.Search(ctx, "", f2)
		if err != nil {
			return RecommendationPage{}, err
		}
		for _, it := range items {
			if id, _ := it["id"].(string); id != "" {
				served[id] = true
			}
		}
		trend, _ = consume(trend, viewed, served, limit)
		items = append(items, trend...)
		if len(items) > limit {
			items = items[:limit]
		}
		// Keep scrolling when the trending window is full or more trending
		// exists beyond it.
		next := ""
		if len(items) == limit || trendTotal > int64(offset+limit) {
			next = encodeCursor(offset + limit)
		}
		return RecommendationPage{Items: items, NextCursor: next, Pool: pool}, nil
	}

	if len(items) > limit {
		items = items[:limit]
	}

	next := ""
	if len(items) == limit {
		next = encodeCursor(offset + limit)
	}
	return RecommendationPage{Items: items, NextCursor: next, Pool: pool}, nil
}

// consume walks fetched raw items in order, skipping viewed and already-served
// ids, until it has up to limit items (or the window is exhausted). It returns
// the served items and the number of raw positions consumed — the next cursor
// must advance by the latter so unserved items deeper in the pool are reached
// and nothing is served twice.
func consume(raw []map[string]any, viewed, served map[string]bool, limit int) ([]map[string]any, int) {
	out := []map[string]any{}
	consumed := 0
	for _, it := range raw {
		consumed++
		id, _ := it["id"].(string)
		if viewed[id] || served[id] {
			continue
		}
		out = append(out, it)
		if len(out) == limit {
			break
		}
	}
	return out, consumed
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

// encodeCursor packs a raw Meilisearch offset into a URL-safe cursor.
func encodeCursor(offset int) string {
	return base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf("off:%d", offset)))
}

// decodeCursor parses a cursor produced by encodeCursor; errors yield 0.
func decodeCursor(cursor string) (int, error) {
	raw, err := base64.StdEncoding.DecodeString(cursor)
	if err != nil {
		return 0, err
	}
	var off int
	if _, err := fmt.Sscanf(string(raw), "off:%d", &off); err != nil {
		return 0, err
	}
	return off, nil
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
