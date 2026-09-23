package model

import "time"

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

// TrustEvent mirrors the trust_event.avsc record. Source and Model are the two
// additive fields at the END of it (see the schema's comment): which suggester
// answered, and which model it ran.
type TrustEvent struct {
	Type              string
	ListingID         string
	Score             int
	Reasons           []string
	SuggestedCategory string
	Confidence        float64
	CreatedAt         time.Time
	Source            string
	Model             string
}

const (
	// EventFlagged is the trust.flagged event type.
	EventFlagged = "flagged"

	// FlagThreshold is the score at or above which a listing is flagged.
	FlagThreshold = 60
)
