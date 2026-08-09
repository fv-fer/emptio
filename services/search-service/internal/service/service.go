// Package service provides the search query layer over Meilisearch.
package service

import (
	"context"
	"sort"

	sharedsearch "github.com/fv-fer/emptio/internal/pkg/search"
	"github.com/fv-fer/emptio/services/search-service/internal/consumer"
	"github.com/fv-fer/emptio/services/search-service/internal/taxonomy"
)

const legacyIndex = "listings"

// SearchService answers search queries against the per-category indexes.
type SearchService struct {
	client   *sharedsearch.Client
	taxonomy *taxonomy.Store
}

func New(client *sharedsearch.Client, store *taxonomy.Store) *SearchService {
	return &SearchService{client: client, taxonomy: store}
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
