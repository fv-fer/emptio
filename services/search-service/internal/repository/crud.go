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
