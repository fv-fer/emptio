// Package repository persists notification state: the delivery log, per-user
// preferences, device tokens, unsubscribe tokens, and the minimal contact
// directory the alert path needs.
package repository

import (
	"context"
	"fmt"

	"github.com/fv-fer/emptio/internal/pkg/dbutil"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresRepository is the notification service's storage.
type PostgresRepository struct {
	pool *pgxpool.Pool
}

// NewPostgresRepository connects to Postgres and applies the idempotent schema.
// Fails hard if the DB is unreachable (same convention as every other service).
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

// Close closes the underlying pool.
func (r *PostgresRepository) Close() {
	if r.pool != nil {
		r.pool.Close()
	}
}

// initSchema is idempotent DDL — safe to run on every start. No migration tool
// in this repo: evolve tables with ALTER TABLE ... ADD COLUMN IF NOT EXISTS in
// this same slice.
func (r *PostgresRepository) initSchema(ctx context.Context) error {
	queries := []string{
		// The delivery log is a record of what happened, not an archive: rows
		// are pruned after 90 days (Prune), and it is also what makes a
		// redelivered Kafka message safe — the UNIQUE dedupe_key is claimed
		// BEFORE anything is sent.
		`CREATE TABLE IF NOT EXISTS notification_log (
			id           TEXT PRIMARY KEY,
			request_id   TEXT NOT NULL DEFAULT '',
			user_id      TEXT NOT NULL DEFAULT '',
			channel      TEXT NOT NULL,
			kind         TEXT NOT NULL DEFAULT '',
			template     TEXT NOT NULL,
			to_addr      TEXT NOT NULL,
			dedupe_key   TEXT NOT NULL UNIQUE,
			status       TEXT NOT NULL,
			attempts     INT  NOT NULL DEFAULT 0,
			error        TEXT NOT NULL DEFAULT '',
			provider_id  TEXT NOT NULL DEFAULT '',
			created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			sent_at      TIMESTAMPTZ
		)`,
		`CREATE INDEX IF NOT EXISTS idx_notification_log_user_kind_time
			ON notification_log(user_id, kind, created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_notification_log_created ON notification_log(created_at)`,
		// Absent row means enabled: a person who has never opened the settings
		// page wants their alerts.
		`CREATE TABLE IF NOT EXISTS notification_prefs (
			user_id   TEXT NOT NULL,
			kind      TEXT NOT NULL,
			channel   TEXT NOT NULL,
			enabled   BOOLEAN NOT NULL DEFAULT TRUE,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (user_id, kind, channel)
		)`,
		// Expo push tokens. Personal data: deletable by the owner
		// (DELETE /api/v1/me/devices/{token}) and deleted automatically when
		// Expo answers DeviceNotRegistered.
		`CREATE TABLE IF NOT EXISTS device_tokens (
			token      TEXT PRIMARY KEY,
			user_id    TEXT NOT NULL,
			platform   TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			last_seen  TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_device_tokens_user ON device_tokens(user_id)`,
		// One-click unsubscribe: the token in the List-Unsubscribe header is
		// stored as a SHA-256 hash, never as the value that travelled in the
		// mail — the same rule auth_tokens follows.
		`CREATE TABLE IF NOT EXISTS unsubscribe_tokens (
			token      TEXT PRIMARY KEY,
			user_id    TEXT NOT NULL,
			kind       TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		// The alert path's address book: a search_alert_matched event names a
		// user_id and a letter needs an address. Fed by users.created /
		// users.updated (which carry both), and holding nothing but those two.
		`CREATE TABLE IF NOT EXISTS user_contacts (
			user_id    TEXT PRIMARY KEY,
			email      TEXT NOT NULL DEFAULT '',
			name       TEXT NOT NULL DEFAULT '',
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
	}
	return dbutil.InitSchema(ctx, r.pool, queries)
}
