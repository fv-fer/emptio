package repository

import (
	"context"
	"errors"
	"fmt"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/auth-service/internal/model"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const userColumns = `id, email, password_hash, name, google_id, facebook_id, account_type, created_at`

// CreateUser inserts a user row. A unique-violation on email yields
// sharederrors.ErrConflict.
func (r *PostgresRepository) CreateUser(ctx context.Context, u *model.User) error {
	// Empty OAuth ids must insert as NULL: Postgres UNIQUE treats '' as a
	// value, so two non-OAuth users would collide on google_id/facebook_id.
	googleID, facebookID := nilString(u.GoogleID), nilString(u.FacebookID)
	// Empty account_type gets the person default (matches the DB default so
	// old callers that don't set it still land on person).
	accountType := u.AccountType
	if accountType == "" {
		accountType = "person"
	}
	_, err := r.pool.Exec(ctx,
		`INSERT INTO users (`+userColumns+`) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		u.ID, u.Email, u.PasswordHash, u.Name, googleID, facebookID, accountType, u.CreatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return sharederrors.ErrConflict
		}
		return fmt.Errorf("create user: %w", err)
	}
	return nil
}

// nilString converts an empty string to nil (for nullable columns).
func nilString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// GetUserByEmail returns the user or (nil, nil) when not found.
func (r *PostgresRepository) GetUserByEmail(ctx context.Context, email string) (*model.User, error) {
	return r.scanUserBy(ctx, `SELECT `+userColumns+` FROM users WHERE email = $1`, email)
}

// GetUserByID returns the user or (nil, nil) when not found.
func (r *PostgresRepository) GetUserByID(ctx context.Context, id string) (*model.User, error) {
	return r.scanUserBy(ctx, `SELECT `+userColumns+` FROM users WHERE id = $1`, id)
}

// scanUserBy runs a single-row query and scans it into a User. google_id and
// facebook_id are nullable (NULL for password-only accounts), so they are
// scanned into *string and normalized to "".
func (r *PostgresRepository) scanUserBy(ctx context.Context, query string, args ...any) (*model.User, error) {
	var (
		u          model.User
		googleID   *string
		facebookID *string
	)
	err := r.pool.QueryRow(ctx, query, args...).Scan(
		&u.ID, &u.Email, &u.PasswordHash, &u.Name, &googleID, &facebookID, &u.AccountType, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan user: %w", err)
	}
	if googleID != nil {
		u.GoogleID = *googleID
	}
	if facebookID != nil {
		u.FacebookID = *facebookID
	}
	return &u, nil
}

// GetUserByGoogleID returns the user linked to the provider account, or
// (nil, nil) when not found.
func (r *PostgresRepository) GetUserByGoogleID(ctx context.Context, googleID string) (*model.User, error) {
	return r.scanUserBy(ctx, `SELECT `+userColumns+` FROM users WHERE google_id = $1`, googleID)
}

// GetUserByFacebookID returns the user linked to the provider account, or
// (nil, nil) when not found.
func (r *PostgresRepository) GetUserByFacebookID(ctx context.Context, facebookID string) (*model.User, error) {
	return r.scanUserBy(ctx, `SELECT `+userColumns+` FROM users WHERE facebook_id = $1`, facebookID)
}

// LinkProvider attaches a provider account to an existing user by email. This
// is how an OAuth login joins an account that was already registered with a
// password (or via the other provider). Returns sharederrors.ErrNotFound when
// no user with that email exists.
func (r *PostgresRepository) LinkProvider(ctx context.Context, email, provider, providerID string) error {
	col := "facebook_id"
	if provider == "google" {
		col = "google_id"
	}
	tag, err := r.pool.Exec(ctx,
		`UPDATE users SET `+col+` = $1 WHERE email = $2`, providerID, email,
	)
	if err != nil {
		return fmt.Errorf("link provider: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return sharederrors.ErrNotFound
	}
	return nil
}
