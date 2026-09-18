// Package model defines the trust domain types.
package model

import "time"

const (
	// Suggestion sources: where a category suggestion came from. The response
	// and the event carry it so the UI can say "prema vašoj fotografiji" and
	// the dashboard can tell whether the model is pulling its weight.
	SourceHeuristic = "heuristic"
	SourceVision    = "vision"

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

// Alternative is one runner-up category a suggester offered.
type Alternative struct {
	ID    string  `json:"id"`
	Score float64 `json:"score"`
}

// Suggestion is the answer to "which category is this?" — the category, how
// sure the answer is, WHERE it came from, and what it just missed.
//
// Source is the interesting field: the two suggesters run in a fixed order
// (vision wins only when it is confident and names a real leaf), and a UI that
// shows the same chip for both would be telling the seller that a keyword match
// came from their photograph.
type Suggestion struct {
	// ID identifies the suggestion for the "accepted" counter. It is the media
	// id when there is a photo (the suggestion is about that photo) and empty
	// for a title-only one, which nothing can accept.
	ID           string        `json:"id"`
	CategoryID   string        `json:"suggested_category"`
	Confidence   float64       `json:"confidence"`
	Source       string        `json:"source"`
	Model        string        `json:"model,omitempty"`
	Alternatives []Alternative `json:"alternatives,omitempty"`
	Path         string        `json:"path,omitempty"`
}

// SuggestionCache is one stored (media, taxonomy version) answer.
type SuggestionCache struct {
	MediaID         string
	TaxonomyVersion string
	CategoryID      string
	Confidence      float64
	Source          string
	Model           string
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
