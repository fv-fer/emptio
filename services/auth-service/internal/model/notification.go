package model

import "time"

// NotificationRequest is what auth-service asks the notification service to send: the
// letter, the address, the link, and the key that makes a redelivery harmless. The words
// are the far end's business — this service decides only WHO gets which letter and WHAT
// link it carries, and mints the token itself because it owns auth_tokens.
type NotificationRequest struct {
	ID        string
	UserID    string
	Channel   string
	Template  string
	To        string
	Data      map[string]string
	DedupeKey string
	CreatedAt time.Time
}
