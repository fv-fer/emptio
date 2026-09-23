// Package dbutil creates pgx pools. InitSchema survives from when services built
// their own schema at start; the schema is a migration series now — see
// docs/adr/0006-schema-migrations.md — and nothing calls it.
package dbutil

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

func NewPool(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("new pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping: %w", err)
	}
	return pool, nil
}

// InitSchema runs each query once. DDL must be idempotent (CREATE IF NOT EXISTS).
func InitSchema(ctx context.Context, pool *pgxpool.Pool, queries []string) error {
	for _, q := range queries {
		if _, err := pool.Exec(ctx, q); err != nil {
			return fmt.Errorf("init schema: %w", err)
		}
	}
	return nil
}
