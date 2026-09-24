package repository

import (
	"context"

	"github.com/fv-fer/emptio/services/auth-service/internal/model"
)

// MarkPhoneVerified makes the verified number the account's number. Both halves
// are one statement on purpose: a phone that is stored but not verified, or
// verified but not stored, is a state nothing else in the platform expects.
func (r *PostgresRepository) MarkPhoneVerified(ctx context.Context, userID, phone string) (*model.User, error) {
	return r.scanUserBy(ctx,
		`UPDATE users SET phone = $2, phone_verified_at = NOW()
		  WHERE id = $1 RETURNING `+userColumns, userID, phone)
}
