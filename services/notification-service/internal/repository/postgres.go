// Package repository persists notification state: the delivery log, per-user
// preferences, device tokens, unsubscribe tokens, and the minimal contact
// directory the alert path needs.
package repository

import (
	"context"
	"fmt"

	"github.com/fv-fer/emptio/internal/pkg/dbutil"
	sharedmigrate "github.com/fv-fer/emptio/internal/pkg/migrate"
	"github.com/fv-fer/emptio/services/notification-service/migrations"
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
	// The schema is not this process to change: it must already be migrated
	// (`make migrate`, run before any service starts), because a replica that alters
	// tables on boot means every replica races the same DDL. See docs/adr/0006.
	if err := sharedmigrate.Verify(ctx, pool, migrations.FS); err != nil {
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
