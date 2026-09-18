// Package repository persists trust state: seen listings, per-category price
// medians, and per-listing scores.
package repository

import (
	"context"
	"fmt"

	"github.com/fv-fer/emptio/internal/pkg/dbutil"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresRepository struct {
	pool *pgxpool.Pool
}

func NewPostgresRepository(ctx context.Context, dsn string) (*PostgresRepository, error) {
	pool, err := dbutil.NewPool(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("new repository: %w", err)
	}
	repo := &PostgresRepository{pool: pool}
	if err := repo.initSchema(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return repo, nil
}

func (r *PostgresRepository) Close() { r.pool.Close() }

func (r *PostgresRepository) initSchema(ctx context.Context) error {
	queries := []string{
		`CREATE TABLE IF NOT EXISTS seen_listings (
			id          TEXT PRIMARY KEY,
			category_id TEXT NOT NULL,
			price_cents BIGINT NOT NULL,
			seller_id   TEXT NOT NULL,
			created_at  TIMESTAMPTZ NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS category_stats (
			category_id        TEXT PRIMARY KEY,
			median_price_cents BIGINT NOT NULL DEFAULT 0,
			sample_count       INT NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS scores (
			listing_id         TEXT PRIMARY KEY,
			score              INT NOT NULL,
			reasons            JSONB NOT NULL,
			suggested_category TEXT NOT NULL DEFAULT '',
			confidence         DOUBLE PRECISION NOT NULL DEFAULT 0,
			created_at         TIMESTAMPTZ NOT NULL
		)`,
		// One row per (photo, taxonomy version): two photos of the same item, or
		// reopening the wizard, cost nothing. The version is a hash of the leaf
		// list the answer was made against, so a taxonomy change invalidates the
		// row by construction rather than by anybody remembering to bump it.
		`CREATE TABLE IF NOT EXISTS category_suggestion_cache (
			media_id         TEXT NOT NULL,
			taxonomy_version TEXT NOT NULL,
			category_id      TEXT NOT NULL DEFAULT '',
			confidence       DOUBLE PRECISION NOT NULL DEFAULT 0,
			source           TEXT NOT NULL DEFAULT '',
			model            TEXT NOT NULL DEFAULT '',
			alternatives     JSONB NOT NULL DEFAULT '[]',
			created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (media_id, taxonomy_version)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_suggestion_cache_media ON category_suggestion_cache(media_id, created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_seen_listings_category ON seen_listings(category_id)`,
		`CREATE INDEX IF NOT EXISTS idx_seen_listings_seller_time ON seen_listings(seller_id, created_at)`,
	}
	return dbutil.InitSchema(ctx, r.pool, queries)
}
