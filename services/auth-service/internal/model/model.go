// Package model defines the auth-service domain types.
package model

import "time"

// User is a registered marketplace user. PasswordHash is never serialized.
// GoogleID/FacebookID are set when the account was created or linked via an
// OAuth provider; password_hash is NULL for OAuth-only accounts.
type User struct {
	ID           string    `json:"id"`
	Email        string    `json:"email"`
	PasswordHash string    `json:"-"`
	Name         string    `json:"name"`
	GoogleID     string    `json:"-"`
	FacebookID   string    `json:"-"`
	CreatedAt    time.Time `json:"created_at"`
}

// Tokens is the token pair returned on register/login/refresh.
type Tokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
}

// UserEvent is the users.created Kafka event payload.
type UserEvent struct {
	ID        string
	Email     string
	Name      string
	CreatedAt time.Time
}
