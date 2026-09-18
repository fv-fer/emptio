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
		// Addresses are compared byte for byte by a UNIQUE column, and the service
		// now stores (and looks up) them lower-cased. Rows that predate that are
		// lowered here, once.
		//
		// The NOT EXISTS is what makes this safe to run at boot: two accounts
		// differing only in case would violate the UNIQUE constraint and take the
		// whole statement — and with it initSchema — down, so the colliding pair is
		// deliberately skipped. A duplicate address is a human decision (which
		// account is real?), not something a migration should guess at.
		`UPDATE users SET email = lower(email)
		  WHERE email <> lower(email)
		    AND NOT EXISTS (
		      SELECT 1 FROM users u2
		       WHERE u2.id <> users.id AND lower(u2.email) = lower(users.email)
		    )`,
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
		// E-mail you can trust. email_verified_at is when the address was
		// confirmed (NULL = not yet, and the two writes that matter are gated on
		// it); pending_email is an address change waiting for its own
		// confirmation, so a typo cannot lock somebody out of their account;
		// token_version is bumped by a password reset and checked when a token is
		// refreshed, which is what ends other sessions without making every
		// service call this database.
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS email_verified_at TIMESTAMPTZ`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS pending_email TEXT`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS token_version INT NOT NULL DEFAULT 0`,
		// One-time tokens for e-mail verification, password resets, address
		// changes and phone codes. The token itself is NEVER stored: token_hash
		// is its SHA-256 — or, for a six-digit phone code, a bcrypt hash, because
		// a million possibilities is nothing to brute-force a digest of.
		`CREATE TABLE IF NOT EXISTS auth_tokens (
			id         TEXT PRIMARY KEY,
			user_id    TEXT NOT NULL,
			purpose    TEXT NOT NULL CHECK (purpose IN ('verify_email','reset_password','change_email','verify_phone')),
			token_hash TEXT NOT NULL UNIQUE,
			email      TEXT NOT NULL DEFAULT '',
			phone      TEXT NOT NULL DEFAULT '',
			attempts   INT NOT NULL DEFAULT 0,
			expires_at TIMESTAMPTZ NOT NULL,
			used_at    TIMESTAMPTZ,
			created_at TIMESTAMPTZ NOT NULL
		)`,
		// The set of purposes grows, and a table that already exists keeps the
		// constraint it was created with — so the closed set is re-stated as a
		// drop-then-add. A CHECK cannot be altered in place, which makes this the
		// one DDL change in this schema that is not an ADD COLUMN.
		`ALTER TABLE auth_tokens DROP CONSTRAINT IF EXISTS auth_tokens_purpose_check`,
		`ALTER TABLE auth_tokens ADD CONSTRAINT auth_tokens_purpose_check
			CHECK (purpose IN ('verify_email','reset_password','change_email','verify_phone'))`,
		// A phone code's destination and its wrong-guess counter. Both are empty
		// for the link flows, which is why the defaults are empty rather than
		// NULL: one flow reads these columns and the others ignore them.
		`ALTER TABLE auth_tokens ADD COLUMN IF NOT EXISTS phone TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE auth_tokens ADD COLUMN IF NOT EXISTS attempts INT NOT NULL DEFAULT 0`,
		// Issuing a token invalidates the unused ones of the same purpose for that
		// user, which needs this index; so does the per-address rate limit.
		`CREATE INDEX IF NOT EXISTS idx_auth_tokens_user ON auth_tokens(user_id, purpose)`,
		// The phone flow is rate-limited per NUMBER, not per account: the number
		// is what costs money, and it is what an attacker would burn through.
		`CREATE INDEX IF NOT EXISTS idx_auth_tokens_phone ON auth_tokens(phone, purpose)`,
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
