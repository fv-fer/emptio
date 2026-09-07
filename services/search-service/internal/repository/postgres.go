// Package repository persists the durable view-profile signal (per-user
// category/location counts). No TTL — a returning user keeps their profile.
package repository

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresRepository stores view-profile counts in the search DB.
type PostgresRepository struct {
	pool *pgxpool.Pool
}

// NewPostgresRepository connects to Postgres and applies the idempotent
// schema. Fails hard if the DB is unreachable (same convention as listings).
func NewPostgresRepository(ctx context.Context, dsn string) (*PostgresRepository, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping: %w", err)
	}
	r := &PostgresRepository{pool: pool}
	if err := r.initSchema(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return r, nil
}

// initSchema is idempotent DDL — safe to run on every start.
func (r *PostgresRepository) initSchema(ctx context.Context) error {
	queries := []string{
		`CREATE TABLE IF NOT EXISTS user_category_views (
			user_id TEXT NOT NULL,
			category_id TEXT NOT NULL,
			count BIGINT NOT NULL DEFAULT 1,
			PRIMARY KEY (user_id, category_id)
		)`,
		`CREATE TABLE IF NOT EXISTS user_location_views (
			user_id TEXT NOT NULL,
			location_id TEXT NOT NULL,
			count BIGINT NOT NULL DEFAULT 1,
			PRIMARY KEY (user_id, location_id)
		)`,
		`CREATE TABLE IF NOT EXISTS user_attr_views (
			user_id TEXT NOT NULL,
			category_id TEXT NOT NULL,
			attr_key TEXT NOT NULL,
			attr_value TEXT NOT NULL,
			count BIGINT NOT NULL DEFAULT 1,
			PRIMARY KEY (user_id, category_id, attr_key, attr_value)
		)`,
		// Listing-view dedupe: one row per (listing, user) so the Meilisearch
		// views counter counts each person at most once (max 1 per person).
		`CREATE TABLE IF NOT EXISTS listing_views (
			listing_id TEXT NOT NULL,
			user_id TEXT NOT NULL,
			viewed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (listing_id, user_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_listing_views_user ON listing_views(user_id)`,
	}
	for _, q := range queries {
		if _, err := r.pool.Exec(ctx, q); err != nil {
			return fmt.Errorf("init schema: %w", err)
		}
	}
	return nil
}

// Close closes the underlying pool.
func (r *PostgresRepository) Close() {
	if r.pool != nil {
		r.pool.Close()
	}
}
