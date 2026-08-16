package scorer_test

import (
	"testing"

	"github.com/fv-fer/emptio/services/trust-service/internal/model"
	"github.com/fv-fer/emptio/services/trust-service/internal/scorer"
)

func newScorer() *scorer.Heuristic { return scorer.New() }

func listing(title string) model.Listing {
	return model.Listing{
		ID: "lst-1", SellerID: "user-1", Title: title, Description: "",
		PriceCents: 50000, CategoryID: "electronics", Status: "active",
		ImageURLs: []string{"http://minio/1.webp"},
	}
}

func TestPriceBelowMedianAdds40(t *testing.T) {
	res := newScorer().Score(listing("Canon camera"), scorer.Stats{
		MedianPriceCents: 200000, SampleCount: 10,
	})
	// 50000 < 30% of 200000 → rule fires; 100 - 50000/200000*100 = 75%.
	if res.Score != 40 {
		t.Fatalf("score = %d, want 40", res.Score)
	}
	if len(res.Reasons) != 1 || res.Reasons[0] != "price 75% below category median" {
		t.Fatalf("reasons = %v", res.Reasons)
	}
}

func TestPriceAtMedianBoundaryNoPenalty(t *testing.T) {
	// Exactly 30% of the median is NOT below 30%: no price rule.
	l := listing("Canon camera")
	l.PriceCents = 30000
	res := newScorer().Score(l, scorer.Stats{MedianPriceCents: 100000, SampleCount: 5})
	if res.Score != 0 {
		t.Fatalf("score = %d, want 0 (price at 30%% boundary)", res.Score)
	}
}

func TestNoSamplesSkipsPriceRule(t *testing.T) {
	l := listing("Canon camera")
	l.PriceCents = 100 // absurdly low but no median exists yet
	res := newScorer().Score(l, scorer.Stats{})
	if res.Score != 0 {
		t.Fatalf("score = %d, want 0 without samples", res.Score)
	}
}

func TestForbiddenKeywordAdds30(t *testing.T) {
	l := listing("Best camera ever, no bank transfer")
	res := newScorer().Score(l, scorer.Stats{})
	if res.Score != 30 {
		t.Fatalf("score = %d, want 30", res.Score)
	}
	if len(res.Reasons) != 1 || res.Reasons[0] != "forbidden keyword 'bank transfer'" {
		t.Fatalf("reasons = %v", res.Reasons)
	}
}

func TestKeywordMatchIsCaseInsensitive(t *testing.T) {
	l := listing("Pay With BITCOIN only")
	res := newScorer().Score(l, scorer.Stats{})
	if res.Score != 30 {
		t.Fatalf("score = %d, want 30", res.Score)
	}
}

func TestHighVelocityAdds20(t *testing.T) {
	res := newScorer().Score(listing("camera"), scorer.Stats{SellerHourly: 6})
	if res.Score != 20 {
		t.Fatalf("score = %d, want 20", res.Score)
	}
	if res.Reasons[0] != "seller posted 6 listings in the last hour" {
		t.Fatalf("reasons = %v", res.Reasons)
	}
}

func TestVelocityFiveNoPenalty(t *testing.T) {
	res := newScorer().Score(listing("camera"), scorer.Stats{SellerHourly: 5})
	if res.Score != 0 {
		t.Fatalf("score = %d, want 0", res.Score)
	}
}

func TestNoImagesAdds10(t *testing.T) {
	l := listing("camera")
	l.ImageURLs = nil
	res := newScorer().Score(l, scorer.Stats{})
	if res.Score != 10 {
		t.Fatalf("score = %d, want 10", res.Score)
	}
	if res.Reasons[0] != "listing has no images" {
		t.Fatalf("reasons = %v", res.Reasons)
	}
}

func TestWithImagesNoPenalty(t *testing.T) {
	l := listing("camera")
	l.ImageURLs = []string{"http://minio/media/1.webp"}
	res := newScorer().Score(l, scorer.Stats{})
	if res.Score != 0 {
		t.Fatalf("score = %d, want 0", res.Score)
	}
}

func TestScammyListingCombined(t *testing.T) {
	l := listing("iphone 15 brand new 99 eur, bank transfer only")
	l.PriceCents = 9900
	l.ImageURLs = nil
	res := newScorer().Score(l, scorer.Stats{MedianPriceCents: 60000, SampleCount: 20})
	// price 40 + keyword 30 + no images 10 = 80
	if res.Score != 80 {
		t.Fatalf("score = %d, want 80 (reasons %v)", res.Score, res.Reasons)
	}
	if len(res.Reasons) != 3 {
		t.Fatalf("reasons = %v, want 3", res.Reasons)
	}
}

func TestSuggestFurniture(t *testing.T) {
	l := listing("ikea sofa for sale")
	cat, conf := newScorer().Suggest(l)
	if cat != "furniture" || conf != 0.85 {
		t.Fatalf("suggest = (%q, %v), want (furniture, 0.85)", cat, conf)
	}
}

func TestSuggestElectronicsBeforePhones(t *testing.T) {
	// "iphone" is in the electronics rule, which is checked before the generic
	// phones rule — the specific brand wins.
	l := listing("iphone 15 sealed")
	cat, _ := newScorer().Suggest(l)
	if cat != "electronics" {
		t.Fatalf("suggest = %q, want electronics", cat)
	}
}

func TestSuggestPhonesFallback(t *testing.T) {
	l := listing("old nokia phone")
	cat, conf := newScorer().Suggest(l)
	if cat != "phones" || conf != 0.9 {
		t.Fatalf("suggest = (%q, %v), want (phones, 0.9)", cat, conf)
	}
}

func TestSuggestCaseInsensitive(t *testing.T) {
	l := listing("SOFA TABLE from IKEA")
	cat, _ := newScorer().Suggest(l)
	if cat != "furniture" {
		t.Fatalf("suggest = %q, want furniture", cat)
	}
}

func TestSuggestNoMatch(t *testing.T) {
	l := listing("miscellaneous box of stuff")
	cat, conf := newScorer().Suggest(l)
	if cat != "" || conf != 0 {
		t.Fatalf("suggest = (%q, %v), want empty", cat, conf)
	}
}
