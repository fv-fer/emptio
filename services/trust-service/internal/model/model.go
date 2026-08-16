// Package model defines the trust domain types.
package model

import "time"

const (
	// EventFlagged is the trust.flagged event type.
	EventFlagged = "flagged"
	// EventCategorySuggested is the trust.category_suggested event type.
	EventCategorySuggested = "category_suggested"

	// FlagThreshold is the score at or above which a listing is flagged.
	FlagThreshold = 60
)

// Listing is the trust service's view of a listing, decoded from
// listings.created events. ImageData/ImageContentType are populated only on
// the live suggest path when a media_id was provided (image-aware scoring).
type Listing struct {
	ID               string
	SellerID         string
	Title            string
	Description      string
	PriceCents       int64
	CategoryID       string
	LocationID       string
	Status           string
	ImageURLs        []string
	ImageData        []byte
	ImageContentType string
	CreatedAt        time.Time
}

// ScoreResult is the output of a Scorer.
type ScoreResult struct {
	Score   int
	Reasons []string
}

// Score is a persisted trust score for one listing.
type Score struct {
	ListingID         string    `json:"listing_id"`
	Score             int       `json:"score"`
	Reasons           []string  `json:"reasons"`
	SuggestedCategory string    `json:"suggested_category"`
	Confidence        float64   `json:"confidence"`
	CreatedAt         time.Time `json:"created_at"`
}

// TrustEvent mirrors the trust_event.avsc record.
type TrustEvent struct {
	Type              string
	ListingID         string
	Score             int
	Reasons           []string
	SuggestedCategory string
	Confidence        float64
	CreatedAt         time.Time
}

// ListingReport is the trust service's view of a listings.reported event.
// ReportCount is the total count computed by listings at publish time; the
// consumer compares it against the threshold locally.
type ListingReport struct {
	ListingID   string
	ReporterID  string
	Reason      string
	ReportCount int
	CreatedAt   time.Time
}
