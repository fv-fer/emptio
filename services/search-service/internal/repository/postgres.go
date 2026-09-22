// Package repository persists the durable view-profile signal (per-user
// category/location counts). No TTL — a returning user keeps their profile.
package repository

import (
	"context"
	"fmt"

	sharedmigrate "github.com/fv-fer/emptio/internal/pkg/migrate"
	"github.com/fv-fer/emptio/services/search-service/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresRepository stores view-profile counts in the search DB.
type PostgresRepository struct {
	pool *pgxpool.Pool
}

// NewPostgresRepository connects to Postgres and refuses to start unless the schema
// is already migrated (see the check below). Fails hard if the DB is unreachable.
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
	// The schema is not this process to change: it must already be migrated by the
	// one-shot migrate container (`make migrate`). A replica that alters tables on
	// boot means every replica races the same DDL, and a service that starts against
	// a schema it does not understand is worse than one that refuses to start.
	if err := sharedmigrate.Verify(ctx, pool, migrations.FS); err != nil {
		pool.Close()
		return nil, err
	}
	return r, nil
}

// Close closes the underlying pool.
func (r *PostgresRepository) Close() {
	if r.pool != nil {
		r.pool.Close()
	}
}
