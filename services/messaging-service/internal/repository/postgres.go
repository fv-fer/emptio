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
		`CREATE TABLE IF NOT EXISTS attachments (
			id              TEXT PRIMARY KEY,
			conversation_id TEXT NOT NULL REFERENCES conversations(id),
			type            TEXT NOT NULL,
			keys            JSONB NOT NULL,
			content_type    TEXT NOT NULL,
			created_at      TIMESTAMPTZ NOT NULL
		)`,
		// kind/listing_id carry the sale-confirmation marker the chat turns
		// into a "confirm this sale" button; listing_id is NULL on every
		// ordinary message.
		`CREATE TABLE IF NOT EXISTS messages (
			id              TEXT PRIMARY KEY,
			conversation_id TEXT NOT NULL REFERENCES conversations(id),
			sender_id       TEXT NOT NULL,
			text            TEXT NOT NULL,
			kind            TEXT NOT NULL DEFAULT 'text',
			listing_id      TEXT,
			attachment_id   TEXT REFERENCES attachments(id),
			created_at      TIMESTAMPTZ NOT NULL
		)`,
		// Evolve existing deployments (no migration tool).
		`ALTER TABLE messages ADD COLUMN IF NOT EXISTS attachment_id TEXT REFERENCES attachments(id)`,
		`ALTER TABLE messages ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'text'`,
		`ALTER TABLE messages ADD COLUMN IF NOT EXISTS listing_id TEXT`,
		// Where each person stopped reading each conversation. A MARKER, not a
		// flag per message: one row per (conversation, person) cannot fall out of
		// sync with the message table, costs nothing to write, and answers "how
		// many are unread" with one indexed count.
		`CREATE TABLE IF NOT EXISTS conversation_reads (
			conversation_id TEXT NOT NULL REFERENCES conversations(id),
			user_id         TEXT NOT NULL,
			last_read_at    TIMESTAMPTZ NOT NULL,
			PRIMARY KEY (conversation_id, user_id)
		)`,
		// The reservation PROJECTION: one row per listing under an accepted
		// hold, kept in step by consuming listings.reservation_changed. It is a
		// copy on purpose — this service must never ask listings-service whether
		// a listing is held, because that would put a synchronous cross-service
		// call on the path of writing a message.
		//
		// `ends_at` is the whole mechanism: the row's MEANING is its deadline,
		// so a hold unfreezes by itself the second it passes and a missed
		// "ended" event can only ever leave the row too permissive for a
		// moment. Nothing here can freeze a thread forever.
		`CREATE TABLE IF NOT EXISTS listing_reservations (
			listing_id     TEXT PRIMARY KEY,
			reservation_id TEXT NOT NULL,
			buyer_id       TEXT NOT NULL,
			seller_id      TEXT NOT NULL,
			ends_at        TIMESTAMPTZ NOT NULL,
			updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_messaging_reservations_ends ON listing_reservations (ends_at)`,
		`CREATE INDEX IF NOT EXISTS idx_messages_conversation ON messages(conversation_id, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_attachments_conversation ON attachments(conversation_id)`,
		`CREATE INDEX IF NOT EXISTS idx_conversations_participant ON conversations(buyer_id)`,
		`CREATE INDEX IF NOT EXISTS idx_conversations_seller ON conversations(seller_id)`,
	}
	return dbutil.InitSchema(ctx, r.pool, queries)
}
