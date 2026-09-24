package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/auth-service/internal/model"
	"github.com/jackc/pgx/v5/pgconn"
)

// insertUserColumns are the columns CreateUser writes. show_phone is NOT among
// them on purpose: the column's DEFAULT TRUE has to decide the initial value
// (the phone is published by default), and an explicit Go zero value would
// quietly insert FALSE for every new account.
const insertUserColumns = `id, email, password_hash, name, google_id, google_email,
	google_linked_at, facebook_id, facebook_email, facebook_linked_at, account_type, created_at`

// CreateUser inserts a user row. A unique-violation on email yields
// sharederrors.ErrConflict.
func (r *PostgresRepository) CreateUser(ctx context.Context, u *model.User) error {
	// Empty OAuth ids must insert as NULL: Postgres UNIQUE treats '' as a
	// value, so two non-OAuth users would collide on google_id/facebook_id.
	googleID, facebookID := nilString(u.GoogleID), nilString(u.FacebookID)
	// A provider id without its display pair gets the values the schema backfill uses for the
	// rows that predate those columns: the account e-mail and created_at. That keeps "a linked
	// provider always has an address in the settings page" true for every caller.
	googleEmail, googleLinkedAt := u.GoogleEmail, u.GoogleLinkedAt
	if u.GoogleID != "" {
		if googleEmail == "" {
			googleEmail = u.Email
		}
		if googleLinkedAt == nil {
			googleLinkedAt = &u.CreatedAt
		}
	}
	facebookEmail, facebookLinkedAt := u.FacebookEmail, u.FacebookLinkedAt
	if u.FacebookID != "" {
		if facebookEmail == "" {
			facebookEmail = u.Email
		}
		if facebookLinkedAt == nil {
			facebookLinkedAt = &u.CreatedAt
		}
	}
	// Empty account_type gets the person default (matches the DB default so
	// old callers that don't set it still land on person).
	accountType := u.AccountType
	if accountType == "" {
		accountType = "person"
	}
	_, err := r.pool.Exec(ctx,
		`INSERT INTO users (`+insertUserColumns+`) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		u.ID, u.Email, u.PasswordHash, u.Name, googleID, nilString(googleEmail), googleLinkedAt,
		facebookID, nilString(facebookEmail), facebookLinkedAt, accountType, u.CreatedAt,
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

// nilString converts an empty string to NULL, because an empty string is a value
// to Postgres rather than an absent one.
func nilString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// GetUserByEmail returns the user for an address, or (nil, nil) when unknown.
func (r *PostgresRepository) GetUserByEmail(ctx context.Context, email string) (*model.User, error) {
	return r.scanUserBy(ctx, `SELECT `+userColumns+` FROM users WHERE email = $1`, email)
}

// GetUserByID returns the user for an id, or (nil, nil) when unknown.
func (r *PostgresRepository) GetUserByID(ctx context.Context, id string) (*model.User, error) {
	return r.scanUserBy(ctx, `SELECT `+userColumns+` FROM users WHERE id = $1`, id)
}

// GetUserByGoogleID returns the user owning this provider identity, or (nil, nil).
func (r *PostgresRepository) GetUserByGoogleID(ctx context.Context, googleID string) (*model.User, error) {
	return r.scanUserBy(ctx, `SELECT `+userColumns+` FROM users WHERE google_id = $1`, googleID)
}

// GetUserByFacebookID returns the user owning this provider identity, or (nil, nil).
func (r *PostgresRepository) GetUserByFacebookID(ctx context.Context, facebookID string) (*model.User, error) {
	return r.scanUserBy(ctx, `SELECT `+userColumns+` FROM users WHERE facebook_id = $1`, facebookID)
}

// providerColumns maps a provider to its three columns (identity, display e-mail, linked-at).
// The identity column is the login authority and is UNIQUE; unknown providers are rejected
// rather than defaulted, because the column names are built into the SQL.
func providerColumns(provider string) (idCol, emailCol, atCol string, ok bool) {
	switch provider {
	case "google":
		return "google_id", "google_email", "google_linked_at", true
	case "facebook":
		return "facebook_id", "facebook_email", "facebook_linked_at", true
	default:
		return "", "", "", false
	}
}

// LinkProvider attaches a provider account to an existing user by email — how an OAuth login
// joins an account already registered with a password or the other provider. Implicit linking
// is intended there and only there; the settings page links by user id (ErrNotFound if none).
func (r *PostgresRepository) LinkProvider(ctx context.Context, email, provider, providerID string, linkedAt time.Time) error {
	idCol, emailCol, atCol, ok := providerColumns(provider)
	if !ok {
		return sharederrors.ErrInvalidInput("provider must be google or facebook")
	}
	tag, err := r.pool.Exec(ctx,
		`UPDATE users SET `+idCol+` = $1, `+emailCol+` = $2, `+atCol+` = $3 WHERE email = $4`,
		providerID, nilString(email), linkedAt, email,
	)
	if err != nil {
		return fmt.Errorf("link provider: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return sharederrors.ErrNotFound
	}
	return nil
}

// UpdateProfile applies a partial edit of the settings page's contact fields: a nil argument
// means "not sent, leave it alone", "" for phone means "clear it". It returns the row as it
// now stands, or (nil, nil) when the user disappeared between the read and this write.
func (r *PostgresRepository) UpdateProfile(ctx context.Context, id string, name, phone *string, showPhone *bool) (*model.User, error) {
	sets := []string{}
	args := []any{id}
	if name != nil {
		args = append(args, *name)
		sets = append(sets, fmt.Sprintf("name = $%d", len(args)))
	}
	if phone != nil {
		args = append(args, nilString(*phone))
		// Setting the number and retiring its verification are one statement, and
		// the comparison reads the OLD row: a DIFFERENT number clears
		// phone_verified_at, re-saving the same one keeps it. Otherwise editing
		// the phone would leave a "verified" badge on a number nobody confirmed.
		sets = append(sets,
			fmt.Sprintf("phone = $%d", len(args)),
			fmt.Sprintf("phone_verified_at = CASE WHEN phone IS DISTINCT FROM $%d THEN NULL ELSE phone_verified_at END", len(args)))
	}
	if showPhone != nil {
		args = append(args, *showPhone)
		sets = append(sets, fmt.Sprintf("show_phone = $%d", len(args)))
	}
	if len(sets) == 0 {
		// The service rejects an empty edit before reaching here; this keeps the
		// statement from ever being built with an empty SET list.
		return r.GetUserByID(ctx, id)
	}
	query := `UPDATE users SET ` + strings.Join(sets, ", ") + ` WHERE id = $1 RETURNING ` + userColumns
	return r.scanUserBy(ctx, query, args...)
}

// UpdatePassword replaces the stored bcrypt hash. Whether the caller was
// allowed to (the current-password proof) is the service's decision — the
// repository only writes.
func (r *PostgresRepository) UpdatePassword(ctx context.Context, id, passwordHash string) error {
	tag, err := r.pool.Exec(ctx, `UPDATE users SET password_hash = $2 WHERE id = $1`, id, passwordHash)
	if err != nil {
		return fmt.Errorf("update password: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return sharederrors.ErrNotFound
	}
	return nil
}

// SetProviderLink stores a verified identity with its display e-mail and the moment it was
// linked, so settings can say WHICH account is connected. A unique-violation on the identity
// column means it belongs to another user (ErrConflict) — what makes concurrent links safe.
func (r *PostgresRepository) SetProviderLink(ctx context.Context, id, provider, providerID, email string, linkedAt time.Time) (*model.User, error) {
	idCol, emailCol, atCol, ok := providerColumns(provider)
	if !ok {
		return nil, sharederrors.ErrInvalidInput("provider must be google or facebook")
	}
	query := `UPDATE users SET ` + idCol + ` = $2, ` + emailCol + ` = $3, ` + atCol + ` = $4` +
		` WHERE id = $1 RETURNING ` + userColumns
	u, err := r.scanUserBy(ctx, query, id, providerID, nilString(email), linkedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, sharederrors.ErrConflict
		}
		return nil, err
	}
	return u, nil
}

// ClearProviderLink detaches a provider: identity, display e-mail and timestamp
// go together, so no stale address survives an unlink.
func (r *PostgresRepository) ClearProviderLink(ctx context.Context, id, provider string) (*model.User, error) {
	idCol, emailCol, atCol, ok := providerColumns(provider)
	if !ok {
		return nil, sharederrors.ErrInvalidInput("provider must be google or facebook")
	}
	query := `UPDATE users SET ` + idCol + ` = NULL, ` + emailCol + ` = NULL, ` + atCol + ` = NULL` +
		` WHERE id = $1 RETURNING ` + userColumns
	return r.scanUserBy(ctx, query, id)
}

// SetPasswordHash writes a new password AND bumps token_version: access tokens already issued
// keep working until they expire (15 minutes) and every refresh is refused — the deliberate
// trade. Why: docs/flows/accounts-and-sessions.md.
func (r *PostgresRepository) SetPasswordHash(ctx context.Context, userID, hash string) (*model.User, error) {
	return r.scanUserBy(ctx,
		`UPDATE users SET password_hash = $2, token_version = token_version + 1
		  WHERE id = $1 RETURNING `+userColumns, userID, hash)
}
