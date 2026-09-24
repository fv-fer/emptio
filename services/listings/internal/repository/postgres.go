package repository

import (
	"context"
	"fmt"

	"github.com/fv-fer/emptio/internal/pkg/dbutil"
	sharedmigrate "github.com/fv-fer/emptio/internal/pkg/migrate"
	"github.com/fv-fer/emptio/services/listings/migrations"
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
	// The schema is not this process to change: it must already be migrated. A
	// replica that alters tables on boot means every replica races the same DDL, and
	// a service that starts against a schema it does not understand is worse than one
	// that refuses to start.
	if err := sharedmigrate.Verify(ctx, pool, migrations.FS); err != nil {
		pool.Close()
		return nil, err
	}
	return repo, nil
}

func (r *PostgresRepository) Close() { r.pool.Close() }
