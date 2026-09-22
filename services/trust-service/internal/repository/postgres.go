// Package repository persists trust state: seen listings, per-category price
// medians, and per-listing scores.
package repository

import (
	"context"
	"fmt"

	"github.com/fv-fer/emptio/internal/pkg/dbutil"
	sharedmigrate "github.com/fv-fer/emptio/internal/pkg/migrate"
	"github.com/fv-fer/emptio/services/trust-service/migrations"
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
	// The schema is not this process to change: it must already be migrated, and a
	// service that starts against a schema it does not understand is worse than one
	// that refuses to start. See docs/adr/0006-schema-migrations.md.
	if err := sharedmigrate.Verify(ctx, pool, migrations.FS); err != nil {
		pool.Close()
		return nil, err
	}
	return repo, nil
}

func (r *PostgresRepository) Close() { r.pool.Close() }
