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
		// Account settings: the number a seller publishes, the switch that
		// decides whether buyers see it (D9: on by default, because a
		// classifieds seller who types a number wants to be called), and the
		// display/audit half of each provider link. PhoneVerifiedAt stays NULL —
		// there is no SMS provider in this stack, so the settings page says
		// "nije potvrđen" instead of showing a checkmark nothing earned.
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS phone TEXT`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS phone_verified_at TIMESTAMPTZ`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS show_phone BOOLEAN NOT NULL DEFAULT TRUE`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS google_email TEXT`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS google_linked_at TIMESTAMPTZ`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS facebook_email TEXT`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS facebook_linked_at TIMESTAMPTZ`,
		// One-time, idempotent backfill for accounts linked before those columns
		// existed. It invents nothing: a provider link is only ever created for
		// the account whose e-mail is the provider's own (createOAuthUser and
		// LinkProvider both match on it), so the account e-mail IS the provider
		// e-mail and created_at is when the link happened. Without it the
		// settings page would show a connected account with no address.
		`UPDATE users SET google_email = email, google_linked_at = created_at
			WHERE google_id IS NOT NULL AND google_linked_at IS NULL`,
		`UPDATE users SET facebook_email = email, facebook_linked_at = created_at
			WHERE facebook_id IS NOT NULL AND facebook_linked_at IS NULL`,
		// Verified sales: the number of DISTINCT people a seller has confirmed
		// a sale with ("5 sales to 2 people is 2, not 5"). The rule lives in
		// the PRIMARY KEY, not in Go: a redelivered or duplicated
		// sales.confirmed event is a signal, and the conflict clause turns it
		// into the no-op it has to be. Counting events instead would make the
		// number depend on Kafka's delivery, which is exactly what the seller
		// asked us not to show.
		//
		// No index on seller_id: the only read is "count the rows of one
		// seller" (VerifiedSaleCount), and the primary key's leading column
		// already answers it — a second index would be a redundant copy of the
		// same btree. Revisit only if a read path ever queries by listing_id or
		// confirmed_at alone; nothing does.
		`CREATE TABLE IF NOT EXISTS verified_sales (
			seller_id TEXT NOT NULL,
			buyer_id TEXT NOT NULL,
			listing_id TEXT NOT NULL,
			confirmed_at TIMESTAMPTZ NOT NULL,
			PRIMARY KEY (seller_id, buyer_id)
		)`,
	}
	return dbutil.InitSchema(ctx, r.pool, queries)
}
