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
// repository resolves inheritance at query time).
type CategoryDef struct {
	ID         string               `json:"id"`
	Name       string               `json:"name"`
	ParentID   *string              `json:"parent_id"`
	Attributes []model.AttributeDef `json:"attributes"`
}

// Load reads and parses the canonical category attributes JSON.
func Load(path string) ([]CategoryDef, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var file struct {
		Categories []CategoryDef `json:"categories"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if len(file.Categories) == 0 {
		return nil, fmt.Errorf("no categories in %s", path)
	}
	return file.Categories, nil
}

// Upsert inserts/updates categories and their attribute definitions
// idempotently (safe to re-run after editing the canonical file).
func Upsert(ctx context.Context, pool *pgxpool.Pool, cats []CategoryDef) error {
	for _, c := range cats {
		if _, err := pool.Exec(ctx,
			`INSERT INTO categories (id, name, parent_id) VALUES ($1, $2, $3)
			 ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name, parent_id = EXCLUDED.parent_id`,
			c.ID, c.Name, c.ParentID); err != nil {
			return fmt.Errorf("upsert category %s: %w", c.ID, err)
		}
		for _, a := range c.Attributes {
			if _, err := pool.Exec(ctx,
				`INSERT INTO category_attributes (category_id, key, label, type, required, searchable, values)
				 VALUES ($1, $2, $3, $4, $5, $6, $7)
				 ON CONFLICT (category_id, key) DO UPDATE SET
				   label = EXCLUDED.label, type = EXCLUDED.type,
				   required = EXCLUDED.required, searchable = EXCLUDED.searchable,
				   values = EXCLUDED.values`,
				c.ID, a.Key, a.Label, string(a.Type), a.Required, a.Searchable, a.Values); err != nil {
				return fmt.Errorf("upsert attribute %s/%s: %w", c.ID, a.Key, err)
			}
		}
	}
	return nil
}

// Publish emits one taxonomy.changed snapshot event carrying the full category
// tree + attribute schemas (idempotent for consumers: they replace their state).
func Publish(ctx context.Context, brokers, srURL string, cats []CategoryDef) error {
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
				"values": vals,
			})
		}
		catMaps = append(catMaps, map[string]interface{}{
			"id": c.ID, "name": c.Name, "parent_id": c.ParentID, "attributes": attrs,
		})
	}
	evt := map[string]interface{}{
		"type":       "changed",
		"categories": catMaps,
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
