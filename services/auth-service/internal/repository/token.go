package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/auth-service/internal/model"
	"github.com/jackc/pgx/v5"
)

// --- e-mail verification, password resets, address changes and phone codes ---
//
// The table holds hashes, never tokens. The phone code is the exception — bcrypt carries its own
// salt, so the same six digits hash differently — and is found by (user, phone, purpose).

// tokenColumns keeps the read paths in step with the table, like userColumns.
const tokenColumns = `id, user_id, purpose, token_hash, email, phone, attempts, expires_at, used_at, created_at`

func scanToken(row pgx.Row) (*model.AuthToken, error) {
	var t model.AuthToken
	var usedAt *time.Time
	err := row.Scan(&t.ID, &t.UserID, &t.Purpose, &t.TokenHash, &t.Email, &t.Phone, &t.Attempts,
		&t.ExpiresAt, &usedAt, &t.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan token: %w", err)
	}
	t.UsedAt = usedAt
	return &t, nil
}

// CreateToken stores a new one-time token, first invalidating the unused tokens of the same
// purpose for that user: "send it again" must not leave two live links — or two live codes
// for one number, which would make the one the person read first stop working.
func (r *PostgresRepository) CreateToken(ctx context.Context, t *model.AuthToken) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("create token: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx,
		`UPDATE auth_tokens SET used_at = NOW()
		  WHERE user_id = $1 AND purpose = $2 AND used_at IS NULL`, t.UserID, t.Purpose); err != nil {
		return fmt.Errorf("invalidate tokens: %w", err)
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO auth_tokens (`+tokenColumns+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		t.ID, t.UserID, t.Purpose, t.TokenHash, t.Email, t.Phone, t.Attempts,
		t.ExpiresAt, t.UsedAt, t.CreatedAt); err != nil {
		return fmt.Errorf("insert token: %w", err)
	}
	return tx.Commit(ctx)
}

// TokenByHash looks a token up by its hash, used or not: the caller decides what
// an expired or already-used one means (one sentence, always).
func (r *PostgresRepository) TokenByHash(ctx context.Context, hash string) (*model.AuthToken, error) {
	return scanToken(r.pool.QueryRow(ctx, `SELECT `+tokenColumns+` FROM auth_tokens WHERE token_hash = $1`, hash))
}

// LivePhoneToken returns the newest code still in play for one (user, number):
// unused and unexpired, or nothing. It is the lookup the phone flow needs in place
// of a hash lookup — see the note at the top of this section.
func (r *PostgresRepository) LivePhoneToken(ctx context.Context, userID, phone string) (*model.AuthToken, error) {
	return scanToken(r.pool.QueryRow(ctx,
		`SELECT `+tokenColumns+` FROM auth_tokens
		  WHERE user_id = $1 AND phone = $2 AND purpose = $3
		    AND used_at IS NULL AND expires_at > NOW()
		  ORDER BY created_at DESC LIMIT 1`,
		userID, phone, model.TokenPurposeVerifyPhone))
}

// FailPhoneToken counts one wrong guess and reports the new total. The increment
// is in SQL because two guesses racing in two requests must not both read the same
// number: a lost update would hand out a free guess.
func (r *PostgresRepository) FailPhoneToken(ctx context.Context, id string) (int, error) {
	var attempts int
	if err := r.pool.QueryRow(ctx,
		`UPDATE auth_tokens SET attempts = attempts + 1 WHERE id = $1 RETURNING attempts`,
		id).Scan(&attempts); err != nil {
		return 0, fmt.Errorf("count failed attempt: %w", err)
	}
	return attempts, nil
}

// CountPhoneCodesSince counts recent codes for one NUMBER, which is the rate
// limit that matters: the number is what costs money and what an attacker would
// use as a free SMS pump.
func (r *PostgresRepository) CountPhoneCodesSince(ctx context.Context, phone string, since time.Time) (int, error) {
	var n int
	if err := r.pool.QueryRow(ctx,
		`SELECT count(*) FROM auth_tokens
		  WHERE phone = $1 AND purpose = $2 AND created_at >= $3`,
		phone, model.TokenPurposeVerifyPhone, since).Scan(&n); err != nil {
		return 0, fmt.Errorf("count phone codes: %w", err)
	}
	return n, nil
}

// ConsumeToken marks a token used, but only if it is still unused — the guarded
// UPDATE is what stops two clicks on one link from both succeeding.
func (r *PostgresRepository) ConsumeToken(ctx context.Context, id string) (bool, error) {
	tag, err := r.pool.Exec(ctx,
		`UPDATE auth_tokens SET used_at = NOW() WHERE id = $1 AND used_at IS NULL`, id)
	if err != nil {
		return false, fmt.Errorf("consume token: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// CountTokensSince counts recent tokens of a purpose for one address: the
// per-address rate limit on "send me another link" and "I forgot my password".
func (r *PostgresRepository) CountTokensSince(ctx context.Context, email, purpose string, since time.Time) (int, error) {
	var n int
	if err := r.pool.QueryRow(ctx,
		`SELECT count(*) FROM auth_tokens WHERE email = $1 AND purpose = $2 AND created_at >= $3`,
		email, purpose, since).Scan(&n); err != nil {
		return 0, fmt.Errorf("count tokens: %w", err)
	}
	return n, nil
}

// TokenVersion returns the account's current token version, for the refresh path:
// a mismatch means a password was reset after this token was issued.
func (r *PostgresRepository) TokenVersion(ctx context.Context, userID string) (int, error) {
	var v int
	if err := r.pool.QueryRow(ctx, `SELECT token_version FROM users WHERE id = $1`, userID).Scan(&v); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, sharederrors.ErrNotFound
		}
		return 0, fmt.Errorf("token version: %w", err)
	}
	return v, nil
}
