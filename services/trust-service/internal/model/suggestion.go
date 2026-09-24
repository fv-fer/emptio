package model

// Alternative is one runner-up category a suggester offered.
type Alternative struct {
	ID    string  `json:"id"`
	Score float64 `json:"score"`
}

// Suggestion is the answer to "which category is this?" — the category, how sure
// the answer is, WHERE it came from, and what it just missed. Source is the
// interesting field: a UI showing the same chip for both suggesters would be telling
// the seller that a keyword match came from their photograph.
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

const (
	// Suggestion sources: where a category suggestion came from. The response and
	// the event carry it, so the UI can say "prema vašoj fotografiji" and the
	// dashboard can tell whether the model pulls its weight.
	SourceHeuristic = "heuristic"
	SourceVision    = "vision"

	// EventCategorySuggested is the trust.category_suggested event type.
	EventCategorySuggested = "category_suggested"
)
