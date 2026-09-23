package model

import "time"

// AlertListing is one card in an alert.
type AlertListing struct {
	ID           string
	Title        string
	PriceCents   int64
	ImageURL     string
	LocationName string
}

// SearchAlert is what one sweep run publishes for one saved search: the new
// matches in the window, batched, so three new listings are one letter with
// three cards and not three letters.
type SearchAlert struct {
	SearchID    string
	UserID      string
	Title       string
	QueryURL    string
	Listings    []AlertListing
	Total       int
	WindowStart time.Time
	CreatedAt   time.Time
}
