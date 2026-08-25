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
		LocationID: "osijek", CategoryID: "electronics", Condition: "new",
		PriceMin: &min, PriceMax: &max,
		Lat: &lat, Lon: &lon, RadiusKm: 10,
	}
	got := sharedsearch.BuildFilter(f)
	for _, want := range []string{
		`location_id = "osijek"`,
		`category_id = "electronics"`,
		`condition = "new"`,
		"price_cents >= 100",
		"price_cents <= 1000",
		"_geoRadius(45.550000, 18.690000, 10000)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("filter %q missing %q", got, want)
		}
	}
}

func TestBuildFilterConditionEmptyOmitted(t *testing.T) {
	f := sharedsearch.Filters{CategoryID: "cars", Condition: ""}
	got := sharedsearch.BuildFilter(f)
	if strings.Contains(got, "condition") {
		t.Fatalf("filter %q must not contain condition when empty", got)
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

func TestBuildFilterAttributes(t *testing.T) {
	f := sharedsearch.Filters{
		AttrMin: map[string]float64{"mileage_km": 5000},
		AttrMax: map[string]float64{"mileage_km": 100000},
		AttrEq:  map[string]string{"fuel": "diesel"},
	}
	got := sharedsearch.BuildFilter(f)
	for _, want := range []string{
		"attrs.mileage_km >= 5000",
		"attrs.mileage_km <= 100000",
		`attrs.fuel = "diesel"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("filter %q missing %q", got, want)
		}
	}
}

func TestBuildFilterForFiltersAttrsByAllowedKeys(t *testing.T) {
	f := sharedsearch.Filters{
		AttrMin: map[string]float64{"mileage_km": 5000, "area_m2": 50},
		AttrEq:  map[string]string{"fuel": "diesel"},
	}
	// Only mileage_km + fuel are allowed on this index: area_m2 must be
	// dropped so the filter does not fail on an index without that attr.
	got := sharedsearch.BuildFilterFor(f, []string{"mileage_km", "fuel"})
	if strings.Contains(got, "area_m2") {
		t.Fatalf("filter %q must drop disallowed attr area_m2", got)
	}
	for _, want := range []string{
		"attrs.mileage_km >= 5000",
		`attrs.fuel = "diesel"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("filter %q missing %q", got, want)
		}
	}
}

func TestBuildFilterForNilAllowedKeepsAllAttrs(t *testing.T) {
	f := sharedsearch.Filters{
		AttrMin: map[string]float64{"mileage_km": 5000},
		AttrEq:  map[string]string{"fuel": "diesel"},
	}
	got := sharedsearch.BuildFilterFor(f, nil)
	for _, want := range []string{"attrs.mileage_km >= 5000", `attrs.fuel = "diesel"`} {
		if !strings.Contains(got, want) {
			t.Errorf("filter %q missing %q", got, want)
		}
	}
}

func TestBuildFilterForBaseFiltersAlwaysIncluded(t *testing.T) {
	min := int64(100)
	f := sharedsearch.Filters{PriceMin: &min, AttrMin: map[string]float64{"mileage_km": 5000}}
	got := sharedsearch.BuildFilterFor(f, []string{}) // no attr allowed
	if !strings.Contains(got, "price_cents >= 100") {
		t.Fatalf("base filter must survive empty allowed list, got %q", got)
	}
	if strings.Contains(got, "attrs.") {
		t.Fatalf("attr filter must be dropped, got %q", got)
	}
}
