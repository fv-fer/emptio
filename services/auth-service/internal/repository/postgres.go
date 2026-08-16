// Package repository persists auth-service users in Postgres.
package repository

import (
	"context"
	"fmt"

	"github.com/fv-fer/emptio/internal/pkg/dbutil"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresRepository is the users table store.
type PostgresRepository struct {
	pool *pgxpool.Pool
}

// NewPostgresRepository opens a pool and applies the idempotent schema init.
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

// Close releases the underlying connection pool.
func (r *PostgresRepository) Close() { r.pool.Close() }

func (r *PostgresRepository) initSchema(ctx context.Context) error {
	queries := []string{
		`CREATE TABLE IF NOT EXISTS users (
			id TEXT PRIMARY KEY,
			email TEXT UNIQUE NOT NULL,
			password_hash TEXT,
			name TEXT NOT NULL,
			google_id TEXT UNIQUE,
			facebook_id TEXT UNIQUE,
			account_type TEXT NOT NULL DEFAULT 'person',
			created_at TIMESTAMPTZ NOT NULL
		)`,
		// Evolve existing deployments (no migration tool).
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS account_type TEXT NOT NULL DEFAULT 'person'`,
	}
	return dbutil.InitSchema(ctx, r.pool, queries)
}
