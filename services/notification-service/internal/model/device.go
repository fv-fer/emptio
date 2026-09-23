package model

import "time"

// Device is one registered push token.
type Device struct {
	Token     string    `json:"token"`
	UserID    string    `json:"-"`
	Platform  string    `json:"platform"`
	CreatedAt time.Time `json:"created_at"`
	LastSeen  time.Time `json:"last_seen"`
}
