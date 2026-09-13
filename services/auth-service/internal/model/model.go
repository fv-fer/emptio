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
}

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
