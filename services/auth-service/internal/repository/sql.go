package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/fv-fer/emptio/services/auth-service/internal/model"
	"github.com/jackc/pgx/v5"
)

// userColumns is the canonical select list, in the exact order scanUserBy maps
// it. Every read path goes through it, so a new column cannot be added to one
// query and forgotten in the next.
const userColumns = `id, email, password_hash, name, google_id, facebook_id, ` +
	`google_email, google_linked_at, facebook_email, facebook_linked_at, ` +
	`phone, phone_verified_at, show_phone, account_type, created_at, ` +
	`email_verified_at, pending_email, token_version`

// scanUserBy runs a single-row query returning userColumns and maps it into a User,
// returning (nil, nil) when no row matched — how the UPDATE ... RETURNING writes report
// "this user no longer exists". Nullable columns are scanned via pointers.
func (r *PostgresRepository) scanUserBy(ctx context.Context, query string, args ...any) (*model.User, error) {
	var (
		u             model.User
		passwordHash  *string
		googleID      *string
		facebookID    *string
		googleEmail   *string
		googleLinkAt  *time.Time
		facebookEmail *string
		facebookLink  *time.Time
		phone         *string
		phoneVerified *time.Time
		emailVerified *time.Time
		pendingEmail  *string
	)
	err := r.pool.QueryRow(ctx, query, args...).Scan(
		&u.ID, &u.Email, &passwordHash, &u.Name, &googleID, &facebookID,
		&googleEmail, &googleLinkAt, &facebookEmail, &facebookLink,
		&phone, &phoneVerified, &u.ShowPhone, &u.AccountType, &u.CreatedAt,
		&emailVerified, &pendingEmail, &u.TokenVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan user: %w", err)
	}
	if passwordHash != nil {
		u.PasswordHash = *passwordHash
	}
	if googleID != nil {
		u.GoogleID = *googleID
	}
	if facebookID != nil {
		u.FacebookID = *facebookID
	}
	if googleEmail != nil {
		u.GoogleEmail = *googleEmail
	}
	if facebookEmail != nil {
		u.FacebookEmail = *facebookEmail
	}
	if phone != nil {
		u.Phone = *phone
	}
	if pendingEmail != nil {
		u.PendingEmail = *pendingEmail
	}
	u.GoogleLinkedAt, u.FacebookLinkedAt, u.PhoneVerifiedAt = googleLinkAt, facebookLink, phoneVerified
	u.EmailVerifiedAt = emailVerified
	return &u, nil
}
