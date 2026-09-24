package model

import "time"

// SearchAlert is a saved search's sweep result, decoded from
// search_alert_matched. One event per search per window, however many listings
// matched: three new matches are one letter with three cards.
type SearchAlert struct {
	SearchID string
	UserID   string
	// Title is the search's own name ("Bicikl · Zagreb · do 300 €").
	Title    string
	QueryURL string
	Listings []AlertListing
	// Total is how many matched in the window, which may exceed len(Listings).
	Total int
	// WindowStart is the beginning of the window the sweep looked at. It is
	// part of the dedupe key: the same window delivered twice is one letter.
	WindowStart time.Time
	CreatedAt   time.Time
}

// AlertListing is one card in an alert letter.
type AlertListing struct {
	ID           string
	Title        string
	PriceCents   int64
	ImageURL     string
	LocationName string
}

// ListingAvailable is a hold ENDING on a listing somebody saved, decoded from
// listing_available. One event per hold however many savers there are: it is one
// fact about one listing, and the fan-out to people is this service's job.
type ListingAvailable struct {
	ListingID     string
	ReservationID string
	Title         string
	PriceCents    int64
	ImageURL      string
	LocationName  string
	// UserIDs are the people who saved the listing, already bounded and with the
	// person who held it left out by the producer.
	UserIDs []string
	EndsAt  time.Time
	At      time.Time
}
