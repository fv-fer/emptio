// Package search wraps the Meilisearch client: index config, document
// upsert/delete and filtered search, behind one package so the engine can be
// replaced without touching services.
package search

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/fv-fer/emptio/internal/pkg/listingstate"
	"github.com/meilisearch/meilisearch-go"
)

type Filters struct {
	LocationID string
	CategoryID string
	// Condition filters on the listing condition (new | used); empty disables it.
	Condition string
	// LocationIDs is an explicit id list (city expanded to its neighbourhoods by
	// the client); when set it takes precedence over LocationID.
	LocationIDs []string
	CategoryIDs []string
	PriceMin    *int64
	PriceMax    *int64
	Lat         *float64
	Lon         *float64
	RadiusKm    float64
	Page        int
	PerPage     int
	// Offset overrides the page-derived Meilisearch offset (recommendation
	// cursors carry the raw offset). 0 keeps (Page-1)*PerPage semantics.
	Offset int
	// AttrMin/AttrMax filter on category attributes (attrs.<key> >=/<= v).
	AttrMin map[string]float64
	AttrMax map[string]float64
	// AttrEq filters on string/boolean attributes (attrs.<key> = "v").
	AttrEq map[string]string
	// Sort is the Meilisearch sort expression list (e.g. ["views:desc"]).
	// Empty means the engine's default ranking rules (relevance first).
	Sort []string
	// IDs restricts the query to an IN filter, which is how "resolve these ids to
	// cards" is answered without one request per id. The result keeps the index's
	// order, so a caller that needs its own re-sorts in Go (see ViewedCards).
	IDs []string
	// CreatedAfter filters to listings published after an instant (unix seconds)
	// — how a saved search's sweep asks "what is new since I last looked". 0 means
	// no bound; created_at is FILTERABLE on every index for exactly this.
	CreatedAfter int64
	// Now is the reference instant (unix seconds) the visibility terms are
	// compared against; 0 means this process's clock. Visibility is decided HERE,
	// at query time — an expired listing disappears with every worker down.
	Now int64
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
	// The primary key is declared explicitly: meili's inference rejects
	// documents carrying several *id fields (id, category_id, location_id).
	if _, err := c.mc.Index(index).AddDocumentsWithContext(ctx, docs, "id"); err != nil {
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

// IncrementViews bumps one document's views by one. The document is read first
// and a missing one skipped — an unconditional write would recreate a phantom
// document with no listing fields. Merges, so the rest of the doc survives.
func (c *Client) IncrementViews(ctx context.Context, index, id string) error {
	var doc map[string]any
	if err := c.mc.Index(index).GetDocumentWithContext(ctx, id, nil, &doc); err != nil {
		var me *meilisearch.Error
		if errors.As(err, &me) && me.StatusCode == http.StatusNotFound {
			return nil
		}
		return fmt.Errorf("get %s/%s: %w", index, id, err)
	}
	views := 0
	if v, ok := doc["views"].(float64); ok {
		views = int(v)
	}
	if _, err := c.mc.Index(index).UpdateDocumentsWithContext(ctx, []map[string]any{{"id": id, "views": views + 1}}, "id"); err != nil {
		return fmt.Errorf("increment views %s/%s: %w", index, id, err)
	}
	return nil
}

func (c *Client) Search(ctx context.Context, index, query string, f Filters) (hits []map[string]any, total int64, err error) {
	return c.SearchIndexes(ctx, []string{index}, query, f, nil)
}

// SearchIndexes searches one or several indexes (federated MultiSearch with the
// same pagination across the union). allowedAttr maps an index to the attribute
// keys filterable on it: an attr filter is only sent where that key exists, or
// mileage would fail the realestate index. Nil sends every attr filter everywhere.
func (c *Client) SearchIndexes(ctx context.Context, indexes []string, query string, f Filters, allowedAttr map[string][]string) (hits []map[string]any, total int64, err error) {
	if len(indexes) == 0 {
		return nil, 0, nil
	}
	page, perPage := f.Page, f.PerPage
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}
	offset := (page - 1) * perPage
	if f.Offset > 0 {
		offset = f.Offset
	}

	if len(indexes) == 1 {
		return c.searchOne(ctx, indexes[0], query, f, allowedAttr[indexes[0]], offset, perPage)
	}

	queries := make([]*meilisearch.SearchRequest, 0, len(indexes))
	for _, idx := range indexes {
		queries = append(queries, &meilisearch.SearchRequest{
			IndexUID: idx,
			Query:    query,
			Filter:   BuildFilterFor(f, allowedAttr[idx]),
			Sort:     f.Sort,
		})
	}
	req := &meilisearch.MultiSearchRequest{
		Federation: &meilisearch.MultiSearchFederation{Offset: int64(offset), Limit: int64(perPage)},
		Queries:    queries,
	}
	resp, err := c.mc.MultiSearchWithContext(ctx, req)
	if err != nil {
		return nil, 0, fmt.Errorf("multi-search: %w", err)
	}
	for _, h := range resp.Hits {
		if m, ok := h.(map[string]any); ok {
			hits = append(hits, m)
		}
	}
	DecorateHits(hits, f.now())
	total = resp.EstimatedTotalHits
	if total == 0 {
		// Fall back to summing per-index totals when federation omits the estimate.
		for _, r := range resp.Results {
			total += r.TotalHits
		}
	}
	return hits, total, nil
}

func (c *Client) searchOne(ctx context.Context, index, query string, f Filters, allowedAttr []string, offset, perPage int) ([]map[string]any, int64, error) {
	req := &meilisearch.SearchRequest{
		Filter: BuildFilterFor(f, allowedAttr),
		Limit:  int64(perPage),
		Offset: int64(offset),
		Sort:   f.Sort,
	}
	resp, err := c.mc.Index(index).SearchWithContext(ctx, query, req)
	if err != nil {
		return nil, 0, fmt.Errorf("search %s: %w", index, err)
	}
	var hits []map[string]any
	for _, h := range resp.Hits {
		if m, ok := h.(map[string]any); ok {
			hits = append(hits, m)
		}
	}
	DecorateHits(hits, f.now())
	total := resp.EstimatedTotalHits
	if total == 0 {
		total = resp.TotalHits
	}
	return hits, total, nil
}

// now is the reference instant a query's visibility terms are compared against:
// the caller's pinned clock when it set one, this process's otherwise.
func (f Filters) now() time.Time {
	if f.Now != 0 {
		return time.Unix(f.Now, 0).UTC()
	}
	return time.Now()
}

// DecorateHits stamps the DERIVED state onto every hit at READ time, never into
// the document: a state baked in at projection time goes stale the second a hold
// ends. The rule is listingstate's, and every card in the product draws its badge
// and grey treatment from this field. See docs/adr/0004-deadlines-compared-where-they-are-read.md.
func DecorateHits(hits []map[string]any, now time.Time) {
	for _, h := range hits {
		if h == nil {
			continue
		}
		h["state"] = listingstate.StateOf(
			stringOf(h["status"]),
			unixSeconds(h["expires_at"]),
			unixSeconds(h["paused_until"]),
			unixSeconds(h["reserved_until"]),
			now,
		)
	}
}

// stringOf reads a doc field that Meilisearch hands back as a string.
func stringOf(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// unixSeconds reads a doc field that carries unix seconds, with 0 (or a missing
// field, or a JSON float) meaning "no deadline" — the same convention the Avro
// record and the projection use.
func unixSeconds(v any) *time.Time {
	var sec int64
	switch n := v.(type) {
	case float64:
		sec = int64(n)
	case int64:
		sec = n
	case int:
		sec = int64(n)
	default:
		return nil
	}
	if sec == 0 {
		return nil
	}
	t := time.Unix(sec, 0).UTC()
	return &t
}

// BuildFilter renders the filter string with every attribute filter included
// (exported for tests).
func BuildFilter(f Filters) string {
	return BuildFilterFor(f, nil)
}

// BuildFilterFor renders the Meilisearch filter string, but only includes
// attribute filters (attrs.<key> ...) for keys listed in allowedAttr. Base
// filters (location/category/price/geo) are always included; nil allows all.
func BuildFilterFor(f Filters, allowedAttr []string) string {
	allowed := map[string]bool{}
	for _, k := range allowedAttr {
		allowed[k] = true
	}
	allowAll := allowedAttr == nil

	now := f.Now
	if now == 0 {
		now = time.Now().Unix()
	}

	var parts []string
	// Visibility first, and in every query: it is the one term a new caller must
	// never forget. The index keeps one document per non-removed listing, so a
	// hidden listing is FILTERED, not deleted — see
	// docs/flows/events-and-shared-packages.md for the three fields' meanings.
	parts = append(parts, fmt.Sprintf("(hidden = false OR (hidden_until > 0 AND hidden_until <= %d))", now))
	parts = append(parts, fmt.Sprintf("(visible_until = 0 OR visible_until > %d)", now))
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
	if f.Condition != "" {
		parts = append(parts, fmt.Sprintf("condition = %q", f.Condition))
	}
	if len(f.CategoryIDs) > 0 {
		quoted := make([]string, 0, len(f.CategoryIDs))
		for _, id := range f.CategoryIDs {
			quoted = append(quoted, fmt.Sprintf("%q", id))
		}
		parts = append(parts, "category_id IN ["+strings.Join(quoted, ", ")+"]")
	}
	if len(f.IDs) > 0 {
		quoted := make([]string, 0, len(f.IDs))
		for _, id := range f.IDs {
			quoted = append(quoted, fmt.Sprintf("%q", id))
		}
		parts = append(parts, "id IN ["+strings.Join(quoted, ", ")+"]")
	}
	if f.CreatedAfter > 0 {
		parts = append(parts, fmt.Sprintf("created_at > %d", f.CreatedAfter))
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
	attrKeys := make(map[string]bool)
	for k := range f.AttrMin {
		attrKeys[k] = true
	}
	for k := range f.AttrMax {
		attrKeys[k] = true
	}
	for k := range f.AttrEq {
		attrKeys[k] = true
	}
	keys := make([]string, 0, len(attrKeys))
	for k := range attrKeys {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !allowAll && !allowed[k] {
			continue
		}
		if v, ok := f.AttrMin[k]; ok {
			parts = append(parts, fmt.Sprintf("attrs.%s >= %v", k, v))
		}
		if v, ok := f.AttrMax[k]; ok {
			parts = append(parts, fmt.Sprintf("attrs.%s <= %v", k, v))
		}
		if v, ok := f.AttrEq[k]; ok {
			parts = append(parts, fmt.Sprintf("attrs.%s = %q", k, v))
		}
	}
	return strings.Join(parts, " AND ")
}
