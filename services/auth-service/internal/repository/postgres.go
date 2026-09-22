// Package repository persists auth-service users in Postgres.
package repository

import (
	"context"
	"fmt"

	"github.com/fv-fer/emptio/internal/pkg/dbutil"
	sharedmigrate "github.com/fv-fer/emptio/internal/pkg/migrate"
	"github.com/fv-fer/emptio/services/auth-service/migrations"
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
	// The schema is not this process to change: it must already be migrated (`make migrate`,
	// a one-shot container before any service starts). A service that starts against a schema
	// it does not understand is worse than one that refuses to start. Why: migrations/embed.go.
	if err := sharedmigrate.Verify(ctx, pool, migrations.FS); err != nil {
		pool.Close()
		return nil, err
	}
	return repo, nil
}

// Close releases the underlying connection pool.
func (r *PostgresRepository) Close() { r.pool.Close() }
