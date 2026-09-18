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
		// A saved search ("remind me"): the free text plus the filters the
		// person had on screen. The UNIQUE on (user_id, fingerprint) is what
		// makes the button idempotent — pressing it twice converges on one row
		// instead of creating a twin that mails twice.
		`CREATE TABLE IF NOT EXISTS saved_searches (
			id              TEXT PRIMARY KEY,
			user_id         TEXT NOT NULL,
			name            TEXT NOT NULL,
			q               TEXT NOT NULL DEFAULT '',
			filters         JSONB NOT NULL DEFAULT '{}',
			fingerprint     TEXT NOT NULL,
			alerts_paused   BOOLEAN NOT NULL DEFAULT FALSE,
			last_checked_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			alerts_today    INT NOT NULL DEFAULT 0,
			alerts_day      DATE NOT NULL DEFAULT CURRENT_DATE,
			created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (user_id, fingerprint)
		)`,
		// last_alerted_at is the RATE LIMIT (one letter per search per five
		// minutes); last_checked_at is the WINDOW (what "new" means, and the
		// promise that setting a reminder does not mail the backlog). They are
		// separate columns because one gate serving both purposes delays a
		// brand-new reminder by the full rate limit before its first check.
		`ALTER TABLE saved_searches ADD COLUMN IF NOT EXISTS last_alerted_at TIMESTAMPTZ`,
		`CREATE INDEX IF NOT EXISTS idx_saved_searches_due
			ON saved_searches(last_checked_at) WHERE alerts_paused = FALSE`,
		// One row per (search, listing) already reported, so a sweep that runs
		// twice — or a listing that is updated and matches again — does not
		// mail twice.
		`CREATE TABLE IF NOT EXISTS search_alert_sent (
			saved_search_id TEXT NOT NULL,
			listing_id      TEXT NOT NULL,
			sent_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (saved_search_id, listing_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_search_alert_sent_time ON search_alert_sent(sent_at)`,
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
