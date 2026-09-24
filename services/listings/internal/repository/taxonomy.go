package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/jackc/pgx/v5"
)

func (r *PostgresRepository) ListCategories(ctx context.Context) ([]model.Category, error) {
	rows, err := r.pool.Query(ctx, `SELECT id, name, parent_id FROM categories ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list categories: %w", err)
	}
	defer rows.Close()

	var out []model.Category
	for rows.Next() {
		var c model.Category
		if err := rows.Scan(&c.ID, &c.Name, &c.ParentID); err != nil {
			return nil, fmt.Errorf("scan category: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CategoryExists reports whether the category id is known.
func (r *PostgresRepository) CategoryExists(ctx context.Context, id string) (bool, error) {
	var ok bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM categories WHERE id=$1)`, id).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("category exists: %w", err)
	}
	return ok, nil
}

// CategoryRoot returns the top-level ancestor (root) of the category. The
// category itself is returned when it has no parent. Unknown categories yield
// "", nil.
func (r *PostgresRepository) CategoryRoot(ctx context.Context, id string) (string, error) {
	var root string
	err := r.pool.QueryRow(ctx, `
		WITH RECURSIVE chain(id, parent_id) AS (
			SELECT id, parent_id FROM categories WHERE id = $1
			UNION ALL
			SELECT c.id, c.parent_id FROM categories c JOIN chain ch ON c.id = ch.parent_id
		)
		SELECT id FROM chain WHERE parent_id IS NULL`, id).Scan(&root)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		return "", fmt.Errorf("category root: %w", err)
	}
	return root, nil
}

// GetCategoryAttributes returns the attribute schema for the category, resolving
// inheritance: a category inherits all ancestors' attributes, and a child
// definition with the same key overrides the ancestor's. Unknown ids yield nil, nil.
func (r *PostgresRepository) GetCategoryAttributes(ctx context.Context, categoryID string) ([]model.AttributeDef, error) {
	rows, err := r.pool.Query(ctx, `
		WITH RECURSIVE chain(id, parent_id, depth) AS (
			SELECT id, parent_id, 0 FROM categories WHERE id = $1
			UNION ALL
			SELECT c.id, c.parent_id, ch.depth + 1 FROM categories c JOIN chain ch ON c.id = ch.parent_id
		)
		SELECT DISTINCT ON (key) key, label, type, required, searchable, values, unit
		FROM category_attributes ca
		JOIN chain ON chain.id = ca.category_id
		ORDER BY key, depth ASC`, categoryID)
	if err != nil {
		return nil, fmt.Errorf("category attributes: %w", err)
	}
	defer rows.Close()

	var out []model.AttributeDef
	for rows.Next() {
		var a model.AttributeDef
		if err := rows.Scan(&a.Key, &a.Label, &a.Type, &a.Required, &a.Searchable, &a.Values, &a.Unit); err != nil {
			return nil, fmt.Errorf("scan attribute: %w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, nil
	}

	// Curated search template: a category with a non-empty search_template
	// only exposes the listed attribute keys to search UIs (in_search=true);
	// every other category exposes all its searchable attributes.
	var template []string
	err = r.pool.QueryRow(ctx,
		`SELECT search_template FROM categories WHERE id = $1`, categoryID).Scan(&template)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("category search template: %w", err)
	}
	inTemplate := make(map[string]bool, len(template))
	for _, k := range template {
		inTemplate[k] = true
	}
	for i := range out {
		if len(template) > 0 {
			out[i].InSearch = inTemplate[out[i].Key]
		} else {
			out[i].InSearch = out[i].Searchable
		}
	}
	return out, nil
}

// CategoryCardAttrs returns the CURATED card attribute keys of a category, which
// the taxonomy seed fills and `taxonomy.changed` publishes. An empty list is a real
// answer — most categories have none, and the shared cardattrs package then derives
// up to three keys from the schema.
func (r *PostgresRepository) CategoryCardAttrs(ctx context.Context, categoryID string) ([]string, error) {
	var keys []string
	err := r.pool.QueryRow(ctx,
		`SELECT card_attrs FROM categories WHERE id = $1`, categoryID).Scan(&keys)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("category card attrs: %w", err)
	}
	return keys, nil
}
