// Package model defines the auth-service domain types.
package model

import "time"

// User is a registered marketplace user. PasswordHash is never serialized.
// GoogleID/FacebookID are set when the account was created or linked via an
// OAuth provider; password_hash is NULL for OAuth-only accounts. AccountType
// is person|business (default person).
//
// The account-settings columns are not part of this shape either: Phone, the
// show_phone switch and the per-provider e-mail/timestamp pairs are exposed only
// through the two explicit views (NewProfile for the owner, NewSellerProfile for
// a buyer). Keeping them off User is what makes the phone safe by default — it
// cannot reach a login or register response by accident, and publishing it has
// to be a deliberate act in one of the two views.
type User struct {
	ID               string     `json:"id"`
	Email            string     `json:"email"`
	PasswordHash     string     `json:"-"`
	Name             string     `json:"name"`
	GoogleID         string     `json:"-"`
	FacebookID       string     `json:"-"`
	GoogleEmail      string     `json:"-"`
	GoogleLinkedAt   *time.Time `json:"-"`
	FacebookEmail    string     `json:"-"`
	FacebookLinkedAt *time.Time `json:"-"`
	Phone            string     `json:"-"`
	PhoneVerifiedAt  *time.Time `json:"-"`
	ShowPhone        bool       `json:"-"`
	AccountType      string     `json:"account_type"`
	CreatedAt        time.Time  `json:"created_at"`
	// EmailVerifiedAt is when the address was confirmed. NULL for an account
	// created by e-mail that has not clicked its link yet — and for nobody else:
	// a provider-signup is verified by the provider, and accounts that predate
	// verification were backfilled as verified.
	EmailVerifiedAt *time.Time `json:"-"`
	// PendingEmail is an address change waiting for its own confirmation. The
	// account keeps using the current address until that link is opened, so a
	// typo can never lock somebody out.
	PendingEmail string `json:"-"`
	// TokenVersion is bumped by a password reset. It travels in the token as
	// `ver` and is checked when a token is REFRESHED, which is what ends other
	// sessions without a database read on every authenticated request.
	TokenVersion int `json:"-"`
}

// Token purposes. One table, three flows, each with its own lifetime — and a
// CHECK constraint that keeps the set closed.
const (
	TokenPurposeVerifyEmail   = "verify_email"
	TokenPurposeResetPassword = "reset_password"
	TokenPurposeChangeEmail   = "change_email"
)

// AuthToken is one one-time token. TokenHash is the SHA-256 of the value that
// went into the letter: the plaintext exists in the mail and in the recipient's
// link, and nowhere in this database.
type AuthToken struct {
	ID        string `json:"id"`
	UserID    string `json:"user_id"`
	Purpose   string `json:"purpose"`
	TokenHash string `json:"-"`
	// Email is the address the token was issued for — the account's own for a
	// verification or a reset, the NEW address for a change.
	Email     string     `json:"email"`
	ExpiresAt time.Time  `json:"expires_at"`
	UsedAt    *time.Time `json:"used_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

// Usable reports whether the token can still be spent: unused and unexpired.
func (t *AuthToken) Usable(now time.Time) bool {
	return t != nil && t.UsedAt == nil && t.ExpiresAt.After(now)
}

// EmailVerified reports whether the account's e-mail has been confirmed.
func (u *User) EmailVerified() bool { return u != nil && u.EmailVerifiedAt != nil }

// Tokens is the token pair returned on register/login/refresh.
type Tokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
}

// UserEvent is the users.created Kafka event payload.
type UserEvent struct {
	ID          string
	Email       string
	Name        string
	AccountType string
	CreatedAt   time.Time
}
