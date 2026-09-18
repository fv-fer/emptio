package service

import (
	"context"

	sharedsearch "github.com/fv-fer/emptio/internal/pkg/search"
)

// SimilarRowMin is the fewest similar listings a row is worth rendering. ONE
// card is a stray rather than a row, so the handler returns an empty list below
// this and the listing page renders no row at all. It is deliberately not four
// (a rail's width): a category with three listings has two similar ones, and
// hiding them because they do not fill a rail helps nobody.
const SimilarRowMin = 2

// similarLimit bounds what one call asks for.
const similarLimit = 12

// similarSort orders the passes that carry no query — with nothing to rank by,
// newest first is the marketplace's own default. In the pass that DOES carry
// the title it is only a tiebreaker: `sort` sits below words/typo/proximity/
// attribute in the index's ranking rules, so the better textual match still
// wins.
const similarSort = "created_at:desc"

// maxViewed is how many ids the recently-viewed row resolves at once. It is a
// bounded IN filter, not a loop of single lookups.
const maxViewed = 20

// Similar returns listings like the given one, excluding the listing itself.
//
// The row is assembled from a LADDER of passes, each looser than the last,
// merged behind the ones before it and stopped as soon as the row is full:
//
//  1. the leaf category, the ±40 % price band, the title as the QUERY
//  2. the leaf and the band, with no query
//  3. the leaf, with no band
//  4. the root category's index, with the band
//  5. the root category's index, with no band
//
// Pass 2 exists because of what pass 1 cannot do. Meilisearch never returns a
// document that matches NONE of the query's terms, so a title used as a query
// is a filter wearing a ranking signal's clothes: "Renault Megane, 2019." next
// to a Mercedes-Benz and a Ford returns the Renault and nothing else, and the
// row comes out empty in a category that is not. The words that make a title
// unique are exactly the words no other listing has — which is why the fallback
// is a pass with NO query rather than a cleverer query.
//
// Passes 3 and 5 exist for the same reason at a coarser grain: a category (and
// a price band) can be empty of neighbours while the catalogue is not, and the
// row is worth showing to somebody who is looking at the only listing of its
// kind. Rung 5 is a genuine last resort — it runs only when NOTHING else in the
// section is within ±40 % — but it is what makes the difference between a row
// and a hole in a thin catalogue.
//
// The listing's own facts come from the index rather than from a call to
// listings-service: the search service already holds everything a row of cards
// shows, and a synchronous hop to another service is a dependency this endpoint
// does not need. The caller only needs the id.
func (s *SearchService) Similar(ctx context.Context, listingID string, limit int) ([]map[string]any, error) {
	if limit < 1 || limit > similarLimit {
		limit = similarLimit
	}
	base, err := s.document(ctx, listingID)
	if err != nil {
		return nil, err
	}
	if base == nil {
		// Unknown, removed or currently hidden: an empty row, not an error. The
		// listing page has just rendered this listing, so the usual cause is a
		// race with the index rather than a bug.
		return []map[string]any{}, nil
	}

	title, _ := base["title"].(string)
	categoryID, _ := base["category_id"].(string)

	banded := sharedsearch.Filters{
		CategoryID: categoryID,
		PerPage:    limit + 1, // room for the listing itself
		Sort:       []string{similarSort},
	}
	// The band is what stops "iPhone 15 Pro" from returning chargers. A listing
	// with no price ("dogovor") has nothing to band around, so it stays
	// unbounded rather than matching only other free listings.
	if price := priceOf(base); price > 0 {
		min := price * 6 / 10
		max := price * 14 / 10
		banded.PriceMin = &min
		banded.PriceMax = &max
	}
	// The same leaf with the band dropped. It is the pass that fills the row of
	// a category whose prices are spread wide (three cars: €26,720, €20,140,
	// €5,535 — only the middle one is inside the band), where the alternative is
	// not a tighter row but no row.
	bare := banded
	bare.PriceMin, bare.PriceMax = nil, nil

	passes := []similarPass{
		{filter: banded, query: title}, // relevance order: the engine's own rules
		{filter: banded},
		{filter: bare},
	}
	// Nothing else in the leaf: the root's index holds the whole subtree, so it
	// is asked as well — first inside the band, because a moped at a car's price
	// is still not a car.
	if root := s.taxonomy.RootOf(categoryID); root != "" && root != categoryID {
		wide := banded
		wide.CategoryID = ""
		all := wide
		all.PriceMin, all.PriceMax = nil, nil
		passes = append(passes,
			similarPass{filter: wide, index: consumerIndex(root), root: root},
			// The last resort, reached only when the leaf holds nothing else AND
			// the section holds nothing at a comparable price: the section at any
			// price. A row of loosely related listings is the price of never
			// leaving the space under a listing empty for a reason the reader
			// cannot see — the band is a preference, not a promise.
			similarPass{filter: all, index: consumerIndex(root), root: root},
		)
	}

	var hits []map[string]any
	for _, p := range passes {
		if len(hits) >= limit {
			break // the row is full: no looser pass is asked for
		}
		var more []map[string]any
		if p.index == "" {
			more, err = s.similarSearch(ctx, p.filter, p.query, listingID)
		} else {
			more, err = s.similarInIndex(ctx, p.index, p.root, p.filter, p.query, listingID)
		}
		if err != nil {
			return nil, err
		}
		hits = mergeHits(hits, more, limit)
	}
	return trimSimilar(hits, limit), nil
}

// similarPass is one rung of the ladder: the filter to send, the query that
// ranks it (empty for every pass after the first), and the index to ask. An
// empty index means "resolve the leaf the normal way" — only the root pass
// names an index, because only it has to step outside the leaf's own.
type similarPass struct {
	filter sharedsearch.Filters
	query  string
	index  string
	root   string
}

// mergeHits puts one pass's hits behind the ones already collected, skipping
// the ids that are already there — a looser pass re-finds the tighter pass's
// listings — and stopping at limit. The row's order is therefore the order of
// the passes: the best answers first, the fillers after.
func mergeHits(hits, more []map[string]any, limit int) []map[string]any {
	seen := make(map[string]bool, len(hits)+len(more))
	for _, h := range hits {
		if id, _ := h["id"].(string); id != "" {
			seen[id] = true
		}
	}
	for _, h := range more {
		if len(hits) >= limit {
			break
		}
		id, _ := h["id"].(string)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		hits = append(hits, h)
	}
	return hits
}

// priceOf reads a listing's price out of an index document, whatever numeric
// type the JSON decoder produced.
func priceOf(doc map[string]any) int64 {
	switch v := doc["price_cents"].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	case int:
		return int64(v)
	}
	return 0
}

// ViewedCards resolves the user's recently viewed ids into the same card shape
// the search page returns, in the order they were viewed. It is what keeps the
// listing page's "Nedavno pregledano" row from fetching twelve listings one by
// one.
func (s *SearchService) ViewedCards(ctx context.Context, userID string, limit int) ([]map[string]any, error) {
	if limit < 1 || limit > maxViewed {
		limit = maxViewed
	}
	ids, err := s.Viewed(ctx, userID)
	if err != nil {
		return nil, err
	}
	if len(ids) > limit {
		ids = ids[:limit]
	}
	if len(ids) == 0 {
		return []map[string]any{}, nil
	}
	hits, _, err := s.Search(ctx, "", sharedsearch.Filters{IDs: ids, PerPage: len(ids)})
	if err != nil {
		return nil, err
	}
	byID := make(map[string]map[string]any, len(hits))
	for _, h := range hits {
		if id, _ := h["id"].(string); id != "" {
			byID[id] = h
		}
	}
	// The index returns its own order; the row shows most-recently-viewed first,
	// and a viewed listing that has since left the index simply drops out.
	out := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		if h, ok := byID[id]; ok {
			out = append(out, h)
		}
	}
	return out, nil
}

// document fetches one listing document by id, searching every index because
// the caller does not know which root category it belongs to.
func (s *SearchService) document(ctx context.Context, id string) (map[string]any, error) {
	if id == "" {
		return nil, nil
	}
	hits, _, err := s.Search(ctx, "", sharedsearch.Filters{IDs: []string{id}, PerPage: 1})
	if err != nil {
		return nil, err
	}
	if len(hits) == 0 {
		return nil, nil
	}
	return hits[0], nil
}

// similarSearch runs the query through the normal index resolution (the leaf's
// root index, filtered to the leaf) and drops the listing itself.
func (s *SearchService) similarSearch(ctx context.Context, f sharedsearch.Filters, title, excludeID string) ([]map[string]any, error) {
	hits, _, err := s.Search(ctx, title, f)
	if err != nil {
		return nil, err
	}
	return dropID(hits, excludeID), nil
}

// similarInIndex queries one index directly, which is what the root-wide
// fallback needs: the root's index holds its whole subtree, so no category
// filter is sent at all.
func (s *SearchService) similarInIndex(ctx context.Context, index, root string, f sharedsearch.Filters, title, excludeID string) ([]map[string]any, error) {
	hits, _, err := s.client.SearchIndexes(ctx, []string{index}, title, f,
		map[string][]string{index: s.taxonomy.AllKeys(root)})
	if err != nil {
		return nil, err
	}
	return dropID(hits, excludeID), nil
}

// dropID removes one listing id from a hit list.
func dropID(hits []map[string]any, id string) []map[string]any {
	out := hits[:0]
	for _, h := range hits {
		if got, _ := h["id"].(string); got != id {
			out = append(out, h)
		}
	}
	return out
}

// trimSimilar caps the row at limit.
func trimSimilar(hits []map[string]any, limit int) []map[string]any {
	if hits == nil {
		return []map[string]any{}
	}
	if len(hits) > limit {
		return hits[:limit]
	}
	return hits
}
