// Package search wraps the Meilisearch client: index config, document
// upsert/delete, and filtered search (text, city, category, price range, geo
// radius). Isolates the engine behind one package so Elasticsearch can be
// swapped in later without touching services.
package search

import (
	"context"
	"fmt"
	"strings"

	"github.com/meilisearch/meilisearch-go"
)

type Filters struct {
	LocationID string
	CategoryID string
	// LocationIDs is an explicit ID list (city expanded to its neighbourhoods
	// by the client). When set it takes precedence over LocationID and
	// renders as a Meilisearch IN filter.
	LocationIDs []string
	CategoryIDs []string
	PriceMin    *int64
	PriceMax    *int64
	Lat         *float64
	Lon         *float64
	RadiusKm    float64
	Page        int
	PerPage     int
}

type Client struct {
	mc meilisearch.ServiceManager
}

func New(host, apiKey string) *Client {
	return &Client{mc: meilisearch.New(host, meilisearch.WithAPIKey(apiKey))}
}

func (c *Client) EnsureIndex(ctx context.Context, name string, filterable, sortable []string) error {
	idx := c.mc.Index(name)
	if _, err := idx.UpdateFilterableAttributesWithContext(ctx, &filterable); err != nil {
		return fmt.Errorf("filterable attrs %s: %w", name, err)
	}
	if len(sortable) > 0 {
		if _, err := idx.UpdateSortableAttributesWithContext(ctx, &sortable); err != nil {
			return fmt.Errorf("sortable attrs %s: %w", name, err)
		}
	}
	return nil
}

func (c *Client) Upsert(ctx context.Context, index string, docs []map[string]any) error {
	if _, err := c.mc.Index(index).AddDocumentsWithContext(ctx, docs); err != nil {
		return fmt.Errorf("upsert %s: %w", index, err)
	}
	return nil
}

func (c *Client) Delete(ctx context.Context, index string, ids []string) error {
	if _, err := c.mc.Index(index).DeleteDocumentsWithContext(ctx, ids); err != nil {
		return fmt.Errorf("delete %s: %w", index, err)
	}
	return nil
}

func (c *Client) Search(ctx context.Context, index, query string, f Filters) (hits []map[string]any, total int64, err error) {
	page, perPage := f.Page, f.PerPage
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}
	req := &meilisearch.SearchRequest{
		Filter: BuildFilter(f),
		Limit:  int64(perPage),
		Offset: int64((page - 1) * perPage),
	}
	resp, err := c.mc.Index(index).SearchWithContext(ctx, query, req)
	if err != nil {
		return nil, 0, fmt.Errorf("search %s: %w", index, err)
	}
	for _, h := range resp.Hits {
		if m, ok := h.(map[string]any); ok {
			hits = append(hits, m)
		}
	}
	total = resp.EstimatedTotalHits
	if total == 0 {
		total = resp.TotalHits
	}
	return hits, total, nil
}

// BuildFilter renders the Meilisearch filter string (exported for tests).
func BuildFilter(f Filters) string {
	var parts []string
	if f.LocationID != "" {
		parts = append(parts, fmt.Sprintf("location_id = %q", f.LocationID))
	}
	if len(f.LocationIDs) > 0 {
		quoted := make([]string, 0, len(f.LocationIDs))
		for _, id := range f.LocationIDs {
			quoted = append(quoted, fmt.Sprintf("%q", id))
		}
		parts = append(parts, "location_id IN ["+strings.Join(quoted, ", ")+"]")
	}
	if f.CategoryID != "" {
		parts = append(parts, fmt.Sprintf("category_id = %q", f.CategoryID))
	}
	if len(f.CategoryIDs) > 0 {
		quoted := make([]string, 0, len(f.CategoryIDs))
		for _, id := range f.CategoryIDs {
			quoted = append(quoted, fmt.Sprintf("%q", id))
		}
		parts = append(parts, "category_id IN ["+strings.Join(quoted, ", ")+"]")
	}
	if f.PriceMin != nil {
		parts = append(parts, fmt.Sprintf("price_cents >= %d", *f.PriceMin))
	}
	if f.PriceMax != nil {
		parts = append(parts, fmt.Sprintf("price_cents <= %d", *f.PriceMax))
	}
	if f.Lat != nil && f.Lon != nil && f.RadiusKm > 0 {
		parts = append(parts, fmt.Sprintf("_geoRadius(%f, %f, %d)", *f.Lat, *f.Lon, int(f.RadiusKm*1000)))
	}
	return strings.Join(parts, " AND ")
}
