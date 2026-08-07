// Package service provides the search query layer over Meilisearch.
package service

import (
	"context"

	sharedsearch "github.com/fv-fer/emptio/internal/pkg/search"
)

// SearchService answers search queries against the listings index.
type SearchService struct {
	client *sharedsearch.Client
}

func New(client *sharedsearch.Client) *SearchService {
	return &SearchService{client: client}
}

// Search delegates to the search client, returning raw hits and the total
// number of matching documents.
func (s *SearchService) Search(ctx context.Context, query string, f sharedsearch.Filters) ([]map[string]any, int64, error) {
	return s.client.Search(ctx, "listings", query, f)
}
