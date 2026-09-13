// Package seedtaxonomy loads the canonical category + attribute schema
// definitions (schemas/category_attributes.json) into the listings database
// and publishes a taxonomy.changed event so downstream consumers (search)
// learn the per-category attribute schemas.
//
// It is the ONLY way the taxonomy schema is registered: the repository schema
// (postgres.go) creates the tables but never seeds them.
package seedtaxonomy

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedkafka "github.com/fv-fer/emptio/internal/pkg/kafka"
	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/jackc/pgx/v5/pgxpool"
)

// CategoryDef is one category in the canonical file. Attributes are the
// category's own definitions; children inherit ancestors' attributes (the
// repository resolves inheritance at query time). SearchTemplate, when
// non-empty, is the curated "show for search" attribute list for this
// category (search UIs only expose the listed keys). CardAttrs, when
// non-empty, is the curated pair of attribute keys shown on listing cards.
type CategoryDef struct {
	ID             string               `json:"id"`
	Name           string               `json:"name"`
	ParentID       *string              `json:"parent_id"`
	SearchTemplate []string             `json:"search_template"`
	CardAttrs      []string             `json:"card_attrs"`
	Attributes     []model.AttributeDef `json:"attributes"`
}

// LocationDef is one row of the canonical locations file: country → county →
// city → neighbourhood hierarchy, each with its own lat/lon.
type LocationDef struct {
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	Name     string   `json:"name"`
	ParentID *string  `json:"parent_id"`
	Lat      *float64 `json:"lat"`
	Lon      *float64 `json:"lon"`
}

// Load reads and parses a canonical category attributes file (plaintext).
func Load(path string) ([]CategoryDef, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return ParseCategories(data)
}

// ParseCategories parses the canonical category attributes JSON.
func ParseCategories(data []byte) ([]CategoryDef, error) {
	var file struct {
		Categories []CategoryDef `json:"categories"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parse category attributes: %w", err)
	}
	if len(file.Categories) == 0 {
		return nil, fmt.Errorf("no categories in file")
	}
	return file.Categories, nil
}

// LoadLocations reads and parses a canonical locations JSON (plaintext).
func LoadLocations(path string) ([]LocationDef, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return ParseLocations(data)
}

// ParseLocations parses the canonical locations JSON.
func ParseLocations(data []byte) ([]LocationDef, error) {
	var file struct {
		Locations []LocationDef `json:"locations"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parse locations: %w", err)
	}
	if len(file.Locations) == 0 {
		return nil, fmt.Errorf("no locations in file")
	}
	return file.Locations, nil
}

// Upsert inserts/updates categories and their attribute definitions
// idempotently (safe to re-run after editing the canonical file). The file is
// the single source of truth per category: attribute rows whose key is no
// longer listed (an attribute removed from the schema) are deleted, so
// re-runs converge to the file's content.
func Upsert(ctx context.Context, pool *pgxpool.Pool, cats []CategoryDef) error {
	for _, c := range cats {
		if _, err := pool.Exec(ctx,
			`INSERT INTO categories (id, name, parent_id, search_template, card_attrs) VALUES ($1, $2, $3, $4, $5)
			 ON CONFLICT (id) DO UPDATE SET
			   name = EXCLUDED.name, parent_id = EXCLUDED.parent_id,
			   search_template = EXCLUDED.search_template,
			   card_attrs = EXCLUDED.card_attrs`,
			c.ID, c.Name, c.ParentID, c.SearchTemplate, c.CardAttrs); err != nil {
			return fmt.Errorf("upsert category %s: %w", c.ID, err)
		}
		keys := make([]string, 0, len(c.Attributes))
		for _, a := range c.Attributes {
			keys = append(keys, a.Key)
			if _, err := pool.Exec(ctx,
				`INSERT INTO category_attributes (category_id, key, label, type, required, searchable, values, unit)
				 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
				 ON CONFLICT (category_id, key) DO UPDATE SET
				   label = EXCLUDED.label, type = EXCLUDED.type,
				   required = EXCLUDED.required, searchable = EXCLUDED.searchable,
				   values = EXCLUDED.values, unit = EXCLUDED.unit`,
				c.ID, a.Key, a.Label, string(a.Type), a.Required, a.Searchable, a.Values, a.Unit); err != nil {
				return fmt.Errorf("upsert attribute %s/%s: %w", c.ID, a.Key, err)
			}
		}
		// Converge: drop attribute rows the category no longer declares.
		// (keys is never empty in practice — every category defines at least
		// its own attributes — but a plain DELETE covers that edge too.)
		if _, err := pool.Exec(ctx,
			`DELETE FROM category_attributes
			 WHERE category_id = $1 AND (cardinality($2::text[]) = 0 OR NOT (key = ANY($2)))`,
			c.ID, keys); err != nil {
			return fmt.Errorf("prune attributes %s: %w", c.ID, err)
		}
	}
	return nil
}

// UpsertLocations inserts/updates the unified locations table idempotently.
// Parents (country/county) are written before their children so the self-FK
// always resolves regardless of file order.
func UpsertLocations(ctx context.Context, pool *pgxpool.Pool, locs []LocationDef) error {
	insert := func(l LocationDef) error {
		if _, err := pool.Exec(ctx,
			`INSERT INTO locations (id, type, name, parent_id, lat, lon)
			 VALUES ($1, $2, $3, $4, $5, $6)
			 ON CONFLICT (id) DO UPDATE SET
			   type = EXCLUDED.type, name = EXCLUDED.name,
			   parent_id = EXCLUDED.parent_id, lat = EXCLUDED.lat, lon = EXCLUDED.lon`,
			l.ID, l.Type, l.Name, l.ParentID, l.Lat, l.Lon); err != nil {
			return fmt.Errorf("upsert location %s: %w", l.ID, err)
		}
		return nil
	}
	for _, l := range locs {
		if l.ParentID == nil {
			if err := insert(l); err != nil {
				return err
			}
		}
	}
	for _, l := range locs {
		if l.ParentID != nil {
			if err := insert(l); err != nil {
				return err
			}
		}
	}
	return nil
}

// Publish emits one taxonomy.changed snapshot event carrying the full category
// tree + attribute schemas AND the full location hierarchy (country → county →
// city → neighbourhood, each with its own lat/lon). Both are idempotent for
// consumers: they replace their state wholesale on every snapshot.
// ListCategories reads every category row, so a caller can publish a snapshot
// that covers the DATABASE rather than only the seed file. That distinction is
// not academic: `seed-taxonomy` keeps a category the file no longer defines
// while listings still reference it, and a category the search consumer has
// never heard of cannot route a document — its listings silently land in the
// legacy fallback index and vanish from category search. The seed file is the
// authority on attributes; the database is the authority on what exists.
func ListCategories(ctx context.Context, pool *pgxpool.Pool) ([]CategoryDef, error) {
	rows, err := pool.Query(ctx,
		`SELECT c.id, c.name, c.parent_id, c.search_template, COALESCE(c.card_attrs, '{}')
		   FROM categories c ORDER BY c.id`)
	if err != nil {
		return nil, fmt.Errorf("list categories: %w", err)
	}
	defer rows.Close()

	// Attributes come from the file (the authority); a category the file does
	// not describe is published with none, which is exactly how the consumer
	// treats an unknown-schema category today.
	attrsByCat, err := listAttributes(ctx, pool)
	if err != nil {
		return nil, err
	}
	var out []CategoryDef
	for rows.Next() {
		var c CategoryDef
		if err := rows.Scan(&c.ID, &c.Name, &c.ParentID, &c.SearchTemplate, &c.CardAttrs); err != nil {
			return nil, fmt.Errorf("scan category: %w", err)
		}
		c.Attributes = attrsByCat[c.ID]
		out = append(out, c)
	}
	return out, rows.Err()
}

// listAttributes reads every category_attributes row, keyed by category.
func listAttributes(ctx context.Context, pool *pgxpool.Pool) (map[string][]model.AttributeDef, error) {
	rows, err := pool.Query(ctx,
		`SELECT category_id, key, label, type, required, searchable, values, unit
		   FROM category_attributes ORDER BY category_id, key`)
	if err != nil {
		return nil, fmt.Errorf("list attributes: %w", err)
	}
	defer rows.Close()

	out := map[string][]model.AttributeDef{}
	for rows.Next() {
		var catID string
		var a model.AttributeDef
		if err := rows.Scan(&catID, &a.Key, &a.Label, &a.Type, &a.Required, &a.Searchable, &a.Values, &a.Unit); err != nil {
			return nil, fmt.Errorf("scan attribute: %w", err)
		}
		out[catID] = append(out[catID], a)
	}
	return out, rows.Err()
}

func Publish(ctx context.Context, brokers, srURL string, cats []CategoryDef, locs []LocationDef) error {
	schemaJSON, err := sharedavro.SchemaJSON("taxonomy_event")
	if err != nil {
		return err
	}
	p, err := sharedkafka.NewPublisher(SplitCSV(brokers), "taxonomy.changed", srURL, schemaJSON)
	if err != nil {
		return err
	}
	defer p.Close()

	catMaps := make([]map[string]interface{}, 0, len(cats))
	for _, c := range cats {
		attrs := make([]map[string]interface{}, 0, len(c.Attributes))
		for _, a := range c.Attributes {
			// Union ["null", array<string>]: nil interface picks null, a
			// non-nil slice picks the array branch.
			var vals interface{}
			if len(a.Values) > 0 {
				vals = a.Values
			}
			attrs = append(attrs, map[string]interface{}{
				"key": a.Key, "label": a.Label, "type": string(a.Type),
				"required": a.Required, "searchable": a.Searchable,
				"values": vals, "unit": a.Unit,
			})
		}
		catMaps = append(catMaps, map[string]interface{}{
			"id": c.ID, "name": c.Name, "parent_id": c.ParentID, "attributes": attrs,
			"card_attrs": c.CardAttrs,
		})
	}
	// Display fields only: consumers need the row's name + type (doc
	// enrichment) and its parent link. Coordinates stay in Postgres — the
	// listing event already carries the centroid resolved by the JOIN, so
	// duplicating them here would be a second, unchecked source of truth.
	locMaps := make([]map[string]interface{}, 0, len(locs))
	for _, l := range locs {
		locMaps = append(locMaps, map[string]interface{}{
			"id": l.ID, "name": l.Name, "type": l.Type,
			"parent_id": l.ParentID,
		})
	}
	evt := map[string]interface{}{
		"type":       "changed",
		"categories": catMaps,
		"locations":  locMaps,
	}
	return p.Write(ctx, "taxonomy", sharedavro.TaxonomyEventSchema(), evt)
}

// SplitCSV splits a comma-separated broker list, trimming whitespace and
// dropping empty entries.
func SplitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
