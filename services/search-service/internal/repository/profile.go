package repository

import (
	"context"
	"fmt"
)

// IncrementCategoryView upserts (+1) a category view for a user.
func (r *PostgresRepository) IncrementCategoryView(ctx context.Context, userID, categoryID string) error {
	_, err := r.pool.Exec(ctx,
		`INSERT INTO user_category_views (user_id, category_id, count) VALUES ($1, $2, 1)
		 ON CONFLICT (user_id, category_id) DO UPDATE SET count = user_category_views.count + 1`,
		userID, categoryID)
	if err != nil {
		return fmt.Errorf("increment category view: %w", err)
	}
	return nil
}

// IncrementLocationView upserts (+1) a location view for a user.
func (r *PostgresRepository) IncrementLocationView(ctx context.Context, userID, locationID string) error {
	_, err := r.pool.Exec(ctx,
		`INSERT INTO user_location_views (user_id, location_id, count) VALUES ($1, $2, 1)
		 ON CONFLICT (user_id, location_id) DO UPDATE SET count = user_location_views.count + 1`,
		userID, locationID)
	if err != nil {
		return fmt.Errorf("increment location view: %w", err)
	}
	return nil
}

// IncrementAttrView upserts (+1) an attribute-value view for a user within a
// category (e.g. user + vehicles + make + BMW).
func (r *PostgresRepository) IncrementAttrView(ctx context.Context, userID, categoryID, key, value string) error {
	_, err := r.pool.Exec(ctx,
		`INSERT INTO user_attr_views (user_id, category_id, attr_key, attr_value, count) VALUES ($1, $2, $3, $4, 1)
		 ON CONFLICT (user_id, category_id, attr_key, attr_value) DO UPDATE SET count = user_attr_views.count + 1`,
		userID, categoryID, key, value)
	if err != nil {
		return fmt.Errorf("increment attr view: %w", err)
	}
	return nil
}

// IsFirstListingView claims the (listing, user) row for the first time and
// reports whether this claim landed. Repeat view events return false, which
// lets the caller skip the counter bump — views are max 1 per person.
func (r *PostgresRepository) IsFirstListingView(ctx context.Context, listingID, userID string) (bool, error) {
	tag, err := r.pool.Exec(ctx,
		`INSERT INTO listing_views (listing_id, user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
		listingID, userID)
	if err != nil {
		return false, fmt.Errorf("claim listing view: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// AttrCount is one (key, value) attribute with its accumulated view count.
type AttrCount struct {
	Key   string
	Value string
	Count int64
}

// TopAttrs returns the user's top n attribute values within a category,
// most-viewed first (e.g. make=BMW beats make=Renault when BMWs are viewed
// more). Empty slice when the user has no attr views in that category.
func (r *PostgresRepository) TopAttrs(ctx context.Context, userID, categoryID string, n int) ([]AttrCount, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT attr_key, attr_value, count FROM user_attr_views
		 WHERE user_id = $1 AND category_id = $2
		 ORDER BY count DESC, attr_key, attr_value LIMIT $3`,
		userID, categoryID, n)
	if err != nil {
		return nil, fmt.Errorf("top attrs: %w", err)
	}
	defer rows.Close()
	var out []AttrCount
	for rows.Next() {
		var ac AttrCount
		if err := rows.Scan(&ac.Key, &ac.Value, &ac.Count); err != nil {
			return nil, fmt.Errorf("scan top attrs: %w", err)
		}
		out = append(out, ac)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("top attrs rows: %w", err)
	}
	if out == nil {
		out = []AttrCount{}
	}
	return out, nil
}

// TopCategories returns the user's top n categories by view count, most-viewed
// first. Empty slice when the user has no views.
func (r *PostgresRepository) TopCategories(ctx context.Context, userID string, n int) ([]string, error) {
	return r.topIDs(ctx, userID, n, "user_category_views", "category_id")
}

// TopLocations returns the user's top n locations by view count, most-viewed
// first. Empty slice when the user has no views.
func (r *PostgresRepository) TopLocations(ctx context.Context, userID string, n int) ([]string, error) {
	return r.topIDs(ctx, userID, n, "user_location_views", "location_id")
}

func (r *PostgresRepository) topIDs(ctx context.Context, userID string, n int, table, idCol string) ([]string, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+idCol+` FROM `+table+` WHERE user_id = $1 ORDER BY count DESC, `+idCol+` LIMIT $2`,
		userID, n)
	if err != nil {
		return nil, fmt.Errorf("top ids %s: %w", table, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan top ids: %w", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("top ids rows: %w", err)
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}
