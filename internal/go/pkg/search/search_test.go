package search_test

import (
	"strings"
	"testing"

	sharedsearch "github.com/fv-fer/emptio/internal/pkg/search"
)

func TestBuildFilterAllParts(t *testing.T) {
	min, max := int64(100), int64(1000)
	lat, lon := 45.55, 18.69
	f := sharedsearch.Filters{
		LocationID: "osijek", CategoryID: "electronics",
		PriceMin: &min, PriceMax: &max,
		Lat: &lat, Lon: &lon, RadiusKm: 10,
	}
	got := sharedsearch.BuildFilter(f)
	for _, want := range []string{
		`location_id = "osijek"`,
		`category_id = "electronics"`,
		"price_cents >= 100",
		"price_cents <= 1000",
		"_geoRadius(45.550000, 18.690000, 10000)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("filter %q missing %q", got, want)
		}
	}
}

func TestBuildFilterEmpty(t *testing.T) {
	if got := sharedsearch.BuildFilter(sharedsearch.Filters{}); got != "" {
		t.Fatalf("expected empty filter, got %q", got)
	}
}

func TestBuildFilterGeoRequiresBoth(t *testing.T) {
	lat := 45.55
	f := sharedsearch.Filters{Lat: &lat, RadiusKm: 5}
	if got := sharedsearch.BuildFilter(f); got != "" {
		t.Fatalf("geo without lon should be dropped, got %q", got)
	}
}

func TestBuildFilterCategoryIDs(t *testing.T) {
	f := sharedsearch.Filters{CategoryIDs: []string{"electronics", "phones"}}
	got := sharedsearch.BuildFilter(f)
	if !strings.Contains(got, `category_id IN ["electronics", "phones"]`) {
		t.Fatalf("expected IN filter, got %q", got)
	}
}

func TestBuildFilterLocationIDs(t *testing.T) {
	f := sharedsearch.Filters{LocationIDs: []string{"osijek", "osijek-gornji-grad"}}
	got := sharedsearch.BuildFilter(f)
	if !strings.Contains(got, `location_id IN ["osijek", "osijek-gornji-grad"]`) {
		t.Fatalf("expected IN filter, got %q", got)
	}
}
