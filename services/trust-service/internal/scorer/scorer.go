// Package scorer implements the rule-based v1 trust heuristics behind the
// Scorer interface. A model-based scorer can replace it later without the
// service changing — the service only ever talks to the interface.
package scorer

import (
	"fmt"
	"strings"

	"github.com/fv-fer/emptio/services/trust-service/internal/model"
)

// Stats are the repository-derived signals a scorer may use. Fields are zero
// when there is no data yet (e.g. the first listing in a category).
type Stats struct {
	MedianPriceCents int64
	SampleCount      int
	SellerHourly     int
}

// Scorer is the pluggable trust intelligence interface.
type Scorer interface {
	// Score returns the fraud score (0–100) and human-readable reasons.
	Score(listing model.Listing, stats Stats) model.ScoreResult
	// Suggest returns a category id and confidence, or ("", 0) when no rule
	// matches.
	Suggest(listing model.Listing) (category string, confidence float64)
}

// Heuristic implements Scorer with v1 rules:
//   - price below 30% of the category median: +40
//   - forbidden keyword in title/description: +30
//   - seller posted more than 5 listings in the last hour: +20
//   - listing has no images: +10
type Heuristic struct{}

// New returns a Heuristic scorer.
func New() *Heuristic { return &Heuristic{} }

// forbiddenKeywords are phrases that strongly suggest a scam listing.
var forbiddenKeywords = []string{
	"western union", "moneygram", "bank transfer", "wire transfer",
	"bitcoin", "crypto", "gift card", "no shipping", "pay outside",
	"urgent sale", "counterfeit", "replica", "free phone", "free iphone",
}

// suggestionRules map keywords to taxonomy category ids (the seed taxonomy
// uses stable slugs: electronics, furniture, vehicles, realestate, ...).
// Rules are checked in order; the first keyword hit wins.
var suggestionRules = []struct {
	keywords   []string
	category   string
	confidence float64
}{
	{[]string{"iphone", "samsung", "canon", "nikon", "laptop", "playstation", "xbox", "macbook"}, "electronics", 0.9},
	{[]string{"sofa", "ikea", "table", "chair", "wardrobe", "desk", "lamp"}, "furniture", 0.85},
	{[]string{"car", "bmw", "audi", "mercedes", "vw", "bicycle", "motorbike"}, "vehicles", 0.85},
	{[]string{"apartment", "flat", "house", "rent", "room"}, "realestate", 0.8},
	{[]string{"phone", "smartphone", "tablet"}, "phones", 0.9},
}

// Score evaluates the heuristic rules and sums the weights.
func (h *Heuristic) Score(l model.Listing, s Stats) model.ScoreResult {
	var (
		res     model.ScoreResult
		reasons []string
	)

	if s.SampleCount > 0 && l.PriceCents > 0 && belowMedian(l.PriceCents, s.MedianPriceCents) {
		pct := 100 - int(float64(l.PriceCents)/float64(s.MedianPriceCents)*100)
		res.Score += 40
		reasons = append(reasons, fmt.Sprintf("price %d%% below category median", pct))
	}
	if kw := matchKeyword(l.Title + " " + l.Description); kw != "" {
		res.Score += 30
		reasons = append(reasons, "forbidden keyword '"+kw+"'")
	}
	if s.SellerHourly > 5 {
		res.Score += 20
		reasons = append(reasons, fmt.Sprintf("seller posted %d listings in the last hour", s.SellerHourly))
	}
	if len(l.ImageURLs) == 0 {
		res.Score += 10
		reasons = append(reasons, "listing has no images")
	}

	res.Reasons = reasons
	return res
}

// Suggest maps title keywords to a taxonomy category id. The description is
// deliberately NOT used — the live suggest endpoint sends only the name (and
// optionally an image), so the suggestion contract is name + photo only.
func (h *Heuristic) Suggest(l model.Listing) (string, float64) {
	text := strings.ToLower(l.Title)
	for _, r := range suggestionRules {
		for _, kw := range r.keywords {
			if strings.Contains(text, kw) {
				return r.category, r.confidence
			}
		}
	}
	return "", 0
}

// belowMedian reports whether price is below 30% of the median.
func belowMedian(price, median int64) bool {
	return price*100 < median*30
}

// matchKeyword returns the first forbidden keyword contained in text ("" when
// none), matching case-insensitively.
func matchKeyword(text string) string {
	t := strings.ToLower(text)
	for _, kw := range forbiddenKeywords {
		if strings.Contains(t, kw) {
			return kw
		}
	}
	return ""
}
