package repository

import (
	"context"

	"github.com/fv-fer/emptio/services/auth-service/internal/model"
)

// MarkEmailVerified sets email_verified_at once (COALESCE: a second call changes
// nothing).
func (r *PostgresRepository) MarkEmailVerified(ctx context.Context, userID string) (*model.User, error) {
	return r.scanUserBy(ctx,
		`UPDATE users SET email_verified_at = COALESCE(email_verified_at, NOW())
		  WHERE id = $1 RETURNING `+userColumns, userID)
}

// SetPendingEmail records an address change that is waiting for its own
// confirmation.
func (r *PostgresRepository) SetPendingEmail(ctx context.Context, userID, email string) (*model.User, error) {
	return r.scanUserBy(ctx,
		`UPDATE users SET pending_email = $2 WHERE id = $1 RETURNING `+userColumns, userID, email)
}

// ApplyPendingEmail swaps the address in, clears the pending one and marks it verified —
// opening the link IS the proof that the address exists. Guarded on the pending address
// still being the expected one, so a stale link cannot apply an address since changed.
func (r *PostgresRepository) ApplyPendingEmail(ctx context.Context, userID, email string) (*model.User, error) {
	return r.scanUserBy(ctx,
		`UPDATE users SET email = $2, pending_email = NULL,
		        email_verified_at = COALESCE(email_verified_at, NOW())
		  WHERE id = $1 AND pending_email = $2 RETURNING `+userColumns, userID, email)
}
