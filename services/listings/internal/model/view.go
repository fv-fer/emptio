package model

import "time"

// UserViewedEvent is the user.viewed Kafka event payload (no DB write in
// listings — history/profile lives in search-service). Attributes feed the
// recommendation profile's listing-level personalization.
type UserViewedEvent struct {
	UserID     string
	ListingID  string
	CategoryID string
	LocationID string
	ViewedAt   time.Time
	Attributes map[string]string
}
