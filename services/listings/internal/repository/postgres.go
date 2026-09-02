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

// initSchema creates the taxonomy lookup tables (categories + unified
// locations) and the listings table (ID-referenced taxonomy, no lat/lon).
func (r *PostgresRepository) initSchema(ctx context.Context) error {
	queries := []string{
		`CREATE TABLE IF NOT EXISTS categories (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			parent_id TEXT REFERENCES categories(id)
		)`,
		// Curated "show for search" templates: a non-null, non-empty list
		// restricts which attribute keys search UIs expose for this category
		// (in_search=true only for listed keys); NULL/empty = all searchable.
		`ALTER TABLE categories ADD COLUMN IF NOT EXISTS search_template TEXT[]`,
		// Curated "show on listing card" attribute keys (two per category).
		`ALTER TABLE categories ADD COLUMN IF NOT EXISTS card_attrs TEXT[] DEFAULT '{}'`,
		`CREATE TABLE IF NOT EXISTS locations (
			id TEXT PRIMARY KEY,
			type TEXT NOT NULL CHECK (type IN ('country', 'county', 'city', 'neighbourhood')),
			name TEXT NOT NULL,
			parent_id TEXT REFERENCES locations(id),
			lat DOUBLE PRECISION NOT NULL,
			lon DOUBLE PRECISION NOT NULL
		)`,
		// Widen the type check for databases created before country/county
		// seeding existed (CREATE TABLE IF NOT EXISTS never touches it).
		`ALTER TABLE locations DROP CONSTRAINT IF EXISTS locations_type_check,
			ADD CONSTRAINT locations_type_check
			CHECK (type IN ('country', 'county', 'city', 'neighbourhood'))`,
		`CREATE TABLE IF NOT EXISTS listings (
			id TEXT PRIMARY KEY,
			seller_id TEXT NOT NULL,
			title TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			price_cents BIGINT NOT NULL,
			condition TEXT NOT NULL DEFAULT 'used',
			category_id TEXT NOT NULL,
			location_id TEXT NOT NULL,
			attributes JSONB NOT NULL DEFAULT '{}',
			image_urls TEXT[] NOT NULL DEFAULT '{}',
			status TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL
		)`,
		`ALTER TABLE listings ADD COLUMN IF NOT EXISTS condition TEXT NOT NULL DEFAULT 'used'`,
		`CREATE TABLE IF NOT EXISTS category_attributes (
			category_id TEXT NOT NULL REFERENCES categories(id),
			key TEXT NOT NULL,
			label TEXT NOT NULL,
			type TEXT NOT NULL CHECK (type IN ('number', 'string', 'boolean')),
			required BOOLEAN NOT NULL DEFAULT false,
			searchable BOOLEAN NOT NULL DEFAULT true,
			PRIMARY KEY (category_id, key)
		)`,
		`ALTER TABLE category_attributes ADD COLUMN IF NOT EXISTS values TEXT[]`,
		`ALTER TABLE category_attributes ADD COLUMN IF NOT EXISTS unit TEXT NOT NULL DEFAULT ''`,
		`CREATE TABLE IF NOT EXISTS reports (
			id TEXT PRIMARY KEY,
			listing_id TEXT NOT NULL REFERENCES listings(id),
			reporter_id TEXT NOT NULL,
			reason TEXT NOT NULL CHECK (reason IN ('fraud', 'counterfeit', 'prohibited', 'other')),
			created_at TIMESTAMPTZ NOT NULL,
			UNIQUE (listing_id, reporter_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_reports_listing ON reports(listing_id)`,
		`CREATE INDEX IF NOT EXISTS idx_listings_location_category_status ON listings(location_id, category_id, status)`,
	}
	return dbutil.InitSchema(ctx, r.pool, queries)
}
