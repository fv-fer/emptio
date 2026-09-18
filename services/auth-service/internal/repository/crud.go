package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/auth-service/internal/model"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// userColumns is the canonical select list, in the exact order scanUserBy maps
// it. Every read path goes through it, so a new column cannot be added to one
// query and forgotten in the next.
const userColumns = `id, email, password_hash, name, google_id, facebook_id, ` +
	`google_email, google_linked_at, facebook_email, facebook_linked_at, ` +
	`phone, phone_verified_at, show_phone, account_type, created_at, ` +
	`email_verified_at, pending_email, token_version`

// insertUserColumns are the columns CreateUser writes. show_phone is NOT among
// them on purpose: the column's DEFAULT TRUE has to decide the initial value
// (D9 publishes the phone by default), and an explicit Go zero value would
// quietly insert FALSE for every new account.
const insertUserColumns = `id, email, password_hash, name, google_id, google_email,
	google_linked_at, facebook_id, facebook_email, facebook_linked_at, account_type, created_at`

// CreateUser inserts a user row. A unique-violation on email yields
// sharederrors.ErrConflict.
func (r *PostgresRepository) CreateUser(ctx context.Context, u *model.User) error {
	// Empty OAuth ids must insert as NULL: Postgres UNIQUE treats '' as a
	// value, so two non-OAuth users would collide on google_id/facebook_id.
	googleID, facebookID := nilString(u.GoogleID), nilString(u.FacebookID)
	// A provider id without its display pair gets the values the schema
	// backfill uses for the rows that predate those columns: the account e-mail
	// is the provider's e-mail and created_at is when the link happened. That
	// keeps "a linked provider always has an address in the settings page" true
	// for every caller, not only for the one that remembers to fill them.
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

// scanUserBy runs a single-row query that returns userColumns and maps it into
// a User, returning (nil, nil) when the statement matched no row — which is how
// the UPDATE ... RETURNING writes report "this user no longer exists".
//
// Every nullable column is scanned through a pointer and normalized to its zero
// value: password_hash is NULL for an OAuth-only account, the provider ids are
// NULL when that provider is not linked, and the phone/provider display columns
// are NULL until the settings page fills them.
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

// RecordVerifiedSale notes that buyerID has confirmed buying from sellerID.
// This is the write half of the verified-sales counter and the whole DISTINCT
// rule is the ON CONFLICT clause: the PRIMARY KEY (seller_id, buyer_id) means a
// seller who sold five items to the same person has ONE verified sale with
// them, so a redelivered event — or a second confirmation between the same two
// people — is a silent no-op rather than a second row or an error. DO NOTHING
// (rather than DO UPDATE) also keeps the FIRST confirmation's listing_id and
// confirmed_at: the row answers "these two have completed a sale", and letting
// a later event rewrite the pair's history would make the audit trail move.
func (r *PostgresRepository) RecordVerifiedSale(ctx context.Context, sellerID, buyerID, listingID string, confirmedAt time.Time) error {
	_, err := r.pool.Exec(ctx,
		`INSERT INTO verified_sales (seller_id, buyer_id, listing_id, confirmed_at)
		 VALUES ($1, $2, $3, $4)
		 ON CONFLICT (seller_id, buyer_id) DO NOTHING`,
		sellerID, buyerID, listingID, confirmedAt,
	)
	if err != nil {
		return fmt.Errorf("record verified sale: %w", err)
	}
	return nil
}

// VerifiedSaleCount returns how many distinct buyers have confirmed a sale with
// sellerID — 0 when there are none, which is the answer the public seller card
// publishes as verified_sales. The primary key's leading column serves it, so
// this stays a count over the pair index and needs no extra column or cache.
func (r *PostgresRepository) VerifiedSaleCount(ctx context.Context, sellerID string) (int, error) {
	var n int
	if err := r.pool.QueryRow(ctx,
		`SELECT count(*) FROM verified_sales WHERE seller_id = $1`, sellerID,
	).Scan(&n); err != nil {
		return 0, fmt.Errorf("verified sale count: %w", err)
	}
	return n, nil
}

// providerColumns maps a provider to its three columns (identity, display
// e-mail, linked-at). The identity column is the login authority and is UNIQUE;
// the other two are display/audit only. Unknown providers are rejected rather
// than defaulted: the column names are built into the SQL, and a silent default
// is how a caller links the wrong provider.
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

// LinkProvider attaches a provider account to an existing user by email. This
// is how an OAuth login joins an account that was already registered with a
// password (or via the other provider) — implicit linking is intended there,
// and only there: the settings page links by user id so it can never merge two
// accounts (D10). Returns sharederrors.ErrNotFound when no user with that email
// exists.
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

// UpdateProfile applies a partial edit of the settings page's contact/profile
// fields: a nil argument means "not sent, leave it alone", "" for phone means
// "clear it". It returns the row as it now stands, or (nil, nil) when the user
// disappeared between the service's read and this write.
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
		// the comparison reads the OLD row (every SET expression sees the row as
		// it was): saving a DIFFERENT number clears phone_verified_at, re-saving
		// the same one keeps it. Without this, editing the phone on the settings
		// page would leave a "verified" badge on a number nobody ever confirmed.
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

// SetProviderLink stores a verified provider identity together with its display
// e-mail and the moment it was linked (D10: e-mail and timestamp so the
// settings page can say WHICH account is connected). A unique-violation on the
// identity column means the identity is already attached to another user and
// yields sharederrors.ErrConflict — that constraint, not the service's prior
// check, is what makes concurrent links safe.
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

// ClearProviderLink detaches a provider from the user: identity, display e-mail
// and timestamp go together, so no stale address survives an unlink.
func (r *PostgresRepository) ClearProviderLink(ctx context.Context, id, provider string) (*model.User, error) {
	idCol, emailCol, atCol, ok := providerColumns(provider)
	if !ok {
		return nil, sharederrors.ErrInvalidInput("provider must be google or facebook")
	}
	query := `UPDATE users SET ` + idCol + ` = NULL, ` + emailCol + ` = NULL, ` + atCol + ` = NULL` +
		` WHERE id = $1 RETURNING ` + userColumns
	return r.scanUserBy(ctx, query, id)
}

// --- e-mail verification, password resets, address changes and phone codes ---
//
// The token table holds hashes, never tokens. Everything below works on a hash,
// so nothing in this service can print a working link by accident.
//
// The phone code is the one flow that cannot be looked up by its hash: a bcrypt
// hash carries its own salt, so the same six digits hash differently every time.
// That row is found by (user, phone, purpose) instead, and the code is compared
// against the stored hash.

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

// CreateToken stores a new one-time token, first invalidating the unused tokens
// of the same purpose for that user: "send it again" must not leave two live
// links in two inboxes — or two live codes for one number, which would make the
// one the person read first stop working.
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
// unused and unexpired, or nothing. It is the lookup the phone flow needs in
// place of a hash lookup — see the note at the top of this section.
func (r *PostgresRepository) LivePhoneToken(ctx context.Context, userID, phone string) (*model.AuthToken, error) {
	return scanToken(r.pool.QueryRow(ctx,
		`SELECT `+tokenColumns+` FROM auth_tokens
		  WHERE user_id = $1 AND phone = $2 AND purpose = $3
		    AND used_at IS NULL AND expires_at > NOW()
		  ORDER BY created_at DESC LIMIT 1`,
		userID, phone, model.TokenPurposeVerifyPhone))
}

// FailPhoneToken counts one wrong guess and reports the new total. The
// increment is in SQL because two guesses racing in two requests must not both
// read the same number: the caller burns the code when the count reaches its
// limit, and a lost update would hand out a free guess.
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

// MarkPhoneVerified makes the verified number the account's number. Both halves
// are one statement on purpose: a phone that is stored but not verified, or
// verified but not stored, is a state nothing else in the platform expects.
func (r *PostgresRepository) MarkPhoneVerified(ctx context.Context, userID, phone string) (*model.User, error) {
	return r.scanUserBy(ctx,
		`UPDATE users SET phone = $2, phone_verified_at = NOW()
		  WHERE id = $1 RETURNING `+userColumns, userID, phone)
}

// ConsumeToken marks a token used, but only if it is still unused — the UPDATE
// is the guard, so two clicks on the same link cannot both succeed.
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

// MarkEmailVerified sets email_verified_at once (a second call changes nothing),
// and bumps token_version when asked — which is how a reset ends other sessions.
func (r *PostgresRepository) MarkEmailVerified(ctx context.Context, userID string) (*model.User, error) {
	return r.scanUserBy(ctx,
		`UPDATE users SET email_verified_at = COALESCE(email_verified_at, NOW())
		  WHERE id = $1 RETURNING `+userColumns, userID)
}

// SetPasswordHash writes a new password AND bumps token_version: every access
// token already issued keeps working until it expires (15 minutes) and every
// refresh is refused, which is the deliberate trade documented in the plan.
func (r *PostgresRepository) SetPasswordHash(ctx context.Context, userID, hash string) (*model.User, error) {
	return r.scanUserBy(ctx,
		`UPDATE users SET password_hash = $2, token_version = token_version + 1
		  WHERE id = $1 RETURNING `+userColumns, userID, hash)
}

// SetPendingEmail records an address change that is waiting for its own
// confirmation.
func (r *PostgresRepository) SetPendingEmail(ctx context.Context, userID, email string) (*model.User, error) {
	return r.scanUserBy(ctx,
		`UPDATE users SET pending_email = $2 WHERE id = $1 RETURNING `+userColumns, userID, email)
}

// ApplyPendingEmail swaps the address in, clears the pending one and marks it
// verified — opening the link IS the proof that the address exists. Guarded on
// the pending address still being the expected one, so a stale link cannot apply
// an address the account has since changed its mind about.
func (r *PostgresRepository) ApplyPendingEmail(ctx context.Context, userID, email string) (*model.User, error) {
	return r.scanUserBy(ctx,
		`UPDATE users SET email = $2, pending_email = NULL,
		        email_verified_at = COALESCE(email_verified_at, NOW())
		  WHERE id = $1 AND pending_email = $2 RETURNING `+userColumns, userID, email)
}

// TokenVersion returns the account's current token version, for the refresh
// path: a mismatch means a password was reset after this token was issued.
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
