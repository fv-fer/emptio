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

func (r *PostgresRepository) initSchema(ctx context.Context) error {
	queries := []string{
		`CREATE TABLE IF NOT EXISTS conversations (
			id         TEXT PRIMARY KEY,
			listing_id TEXT NOT NULL,
			buyer_id   TEXT NOT NULL,
			seller_id  TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL,
			UNIQUE (listing_id, buyer_id)
		)`,
		`CREATE TABLE IF NOT EXISTS messages (
			id              TEXT PRIMARY KEY,
			conversation_id TEXT NOT NULL REFERENCES conversations(id),
			sender_id       TEXT NOT NULL,
			text            TEXT NOT NULL,
			created_at      TIMESTAMPTZ NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_messages_conversation ON messages(conversation_id, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_conversations_participant ON conversations(buyer_id)`,
		`CREATE INDEX IF NOT EXISTS idx_conversations_seller ON conversations(seller_id)`,
	}
	return dbutil.InitSchema(ctx, r.pool, queries)
}
