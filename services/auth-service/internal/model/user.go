// Package model defines the auth-service domain types.
package model

import "time"

// User is a registered marketplace user: GoogleID/FacebookID are set when the account was
// created or linked via an OAuth provider, password_hash is NULL for OAuth-only accounts,
// AccountType is person|business (default person). Phone, show_phone and the provider pairs
// are off this shape — they reach a response only through NewProfile and NewSellerProfile.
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
	// EmailVerifiedAt is when the address was confirmed. NULL for an account created by
	// e-mail that has not clicked its link yet — and nobody else: a provider signup is
	// verified by the provider, and accounts predating verification were backfilled.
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

// Token purposes. One table, one lifetime per flow, and a CHECK constraint that
// keeps the set closed.
const (
	TokenPurposeVerifyEmail   = "verify_email"
	TokenPurposeResetPassword = "reset_password"
	TokenPurposeChangeEmail   = "change_email"
	// TokenPurposeVerifyPhone is the one purpose that is a CODE rather than a
	// link: six digits, sent by SMS, and only meaningful for ten minutes.
	TokenPurposeVerifyPhone = "verify_phone"
)

// AuthToken is one one-time token: the table holds the SHA-256 of the value that
// went into the letter, never the value itself. The phone flow stores bcrypt
// instead, because six digits is a million possibilities and a digest of it is
// reversible from a database dump in under a second; its destination is Phone.
type AuthToken struct {
	ID        string `json:"id"`
	UserID    string `json:"user_id"`
	Purpose   string `json:"purpose"`
	TokenHash string `json:"-"`
	// Email is the address the token was issued for — the account's own for a
	// verification or a reset, the NEW address for a change. Empty for a phone
	// code, whose destination is Phone.
	Email string `json:"email"`
	// Phone is the number a verify_phone code was sent to. It is the destination
	// AND half of what the code proves: the account's number only becomes this
	// number once the code comes back.
	Phone string `json:"phone,omitempty"`
	// Attempts is how many wrong codes have been tried against this one. The
	// last failure burns it (see the service): six digits with unlimited guesses
	// is not a secret.
	Attempts  int        `json:"-"`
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

// PhoneVerified reports whether the account's phone number has been confirmed. No stronger a
// claim than the row it reads: UpdateProfile clears the timestamp when a DIFFERENT number is
// saved, so a verified flag always belongs to the number that was verified.
func (u *User) PhoneVerified() bool { return u != nil && u.PhoneVerifiedAt != nil }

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
