package cardattrs_test

import (
	"reflect"
	"testing"

	"github.com/fv-fer/emptio/internal/pkg/cardattrs"
)

// carSchema is a car category as the taxonomy resolves it: the curated keys are
// the two a human picked, and the schema carries several more that a derived
// card would have to choose between.
var carSchema = []cardattrs.Def{
	{Key: "brand", Label: "Marka", Type: cardattrs.TypeString, Searchable: true},
	{Key: "fuel", Label: "Gorivo", Type: cardattrs.TypeString, Searchable: true},
	{Key: "gearbox", Label: "Mjenjač", Type: cardattrs.TypeString, Searchable: true},
	{Key: "mileage_km", Label: "Kilometraža", Unit: "km", Type: cardattrs.TypeNumber, Searchable: true},
	{Key: "registered", Label: "Registriran", Type: cardattrs.TypeBoolean, Searchable: true},
	{Key: "year", Label: "Godina", Type: cardattrs.TypeNumber, Searchable: true},
	{Key: "vin", Label: "VIN", Type: cardattrs.TypeString, Searchable: false},
}

func TestKeys(t *testing.T) {
	curated := cardattrs.Keys(carSchema, []string{"year", "mileage_km"})
	if !reflect.DeepEqual(curated, []string{"year", "mileage_km"}) {
		t.Fatalf("curated keys = %v, want the curated list untouched", curated)
	}

	// No curated list: the searchable non-booleans first, in schema order, and
	// the non-searchable `vin` never — a card does not show a chassis number.
	derived := cardattrs.Keys(carSchema, nil)
	if want := []string{"brand", "fuel", "gearbox"}; !reflect.DeepEqual(derived, want) {
		t.Fatalf("derived keys = %v, want %v", derived, want)
	}
}

func TestKeysPadsWithBooleans(t *testing.T) {
	// Only one searchable non-boolean: the boolean fills the second slot, which
	// is what "booleans as padding" means.
	defs := []cardattrs.Def{
		{Key: "brand", Type: cardattrs.TypeString, Searchable: true},
		{Key: "registered", Type: cardattrs.TypeBoolean, Searchable: true},
		{Key: "negotiable", Type: cardattrs.TypeBoolean, Searchable: true},
	}
	got := cardattrs.Keys(defs, nil)
	if want := []string{"brand", "registered", "negotiable"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("keys = %v, want %v", got, want)
	}
}

func TestKeysCapsAtThree(t *testing.T) {
	defs := []cardattrs.Def{
		{Key: "a", Type: cardattrs.TypeString, Searchable: true},
		{Key: "b", Type: cardattrs.TypeString, Searchable: true},
		{Key: "c", Type: cardattrs.TypeString, Searchable: true},
		{Key: "d", Type: cardattrs.TypeString, Searchable: true},
	}
	if got := cardattrs.Keys(defs, nil); len(got) != 3 {
		t.Fatalf("keys = %v, want at most three", got)
	}
}

// TestPairsRendersBothShapes is the anti-drift rule in one test: the SAME
// listing, held once the way listings-service holds it (a map of strings out of
// the JSONB column) and once the way the index consumer holds it (values already
// typed from the schema), must render byte-identically. If this fails, the grid
// and the saved page disagree about a chip.
func TestPairsRendersBothShapes(t *testing.T) {
	stored := map[string]string{
		"year":       "2019",
		"mileage_km": "132000.50",
		"fuel":       "Dizel",
		"registered": "true",
	}
	typed := map[string]any{
		"year":       float64(2019),
		"mileage_km": 132000.5,
		"fuel":       "Dizel",
		"registered": true,
	}
	fromStrings := cardattrs.Pairs(func(k string) (any, bool) { v, ok := stored[k]; return v, ok }, carSchema, nil)
	fromTyped := cardattrs.Pairs(func(k string) (any, bool) { v, ok := typed[k]; return v, ok }, carSchema, nil)

	if !reflect.DeepEqual(fromStrings, fromTyped) {
		t.Fatalf("the two callers disagree:\n strings: %+v\n typed:   %+v", fromStrings, fromTyped)
	}
}

func TestPairsShapeAndOrder(t *testing.T) {
	at := func(m map[string]string) cardattrs.Value {
		return func(k string) (any, bool) { v, ok := m[k]; return v, ok }
	}
	got := cardattrs.Pairs(at(map[string]string{"year": "2019", "mileage_km": "132000"}), carSchema,
		[]string{"year", "mileage_km"})
	want := []cardattrs.Pair{
		{Key: "year", Label: "Godina", Value: "2019", Unit: ""},
		{Key: "mileage_km", Label: "Kilometraža", Value: "132000", Unit: "km"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("pairs = %+v, want %+v", got, want)
	}
}

func TestPairsSkipsWhatTheListingDoesNotCarry(t *testing.T) {
	// Only one of the two curated keys is set: the card shows one chip, not an
	// empty one — and the curated ORDER is kept for what is there.
	got := cardattrs.Pairs(func(k string) (any, bool) {
		if k == "mileage_km" {
			return "132000", true
		}
		return nil, false
	}, carSchema, []string{"year", "mileage_km"})
	if len(got) != 1 || got[0].Key != "mileage_km" {
		t.Fatalf("pairs = %+v, want only the mileage chip", got)
	}
}

func TestPairsIsNilRatherThanEmpty(t *testing.T) {
	// No values at all, and — the other case — no keys to show: both are nil, so
	// the field is ABSENT from the payload instead of present and empty.
	none := cardattrs.Pairs(func(string) (any, bool) { return nil, false }, carSchema, []string{"year"})
	if none != nil {
		t.Fatalf("pairs = %+v, want nil", none)
	}
	noKeys := cardattrs.Pairs(func(string) (any, bool) { return "x", true }, nil, nil)
	if noKeys != nil {
		t.Fatalf("pairs with no schema = %+v, want nil", noKeys)
	}
}

func TestPairsDropsAnUnparseableNumber(t *testing.T) {
	// "132.000 km" typed into a number field is a seller's typo, not a chip: a
	// card that shows it would contradict the filter the same value feeds.
	got := cardattrs.Pairs(func(k string) (any, bool) {
		if k == "mileage_km" {
			return "132.000 km", true
		}
		return nil, false
	}, carSchema, []string{"mileage_km"})
	if got != nil {
		t.Fatalf("pairs = %+v, want nil for an unparseable number", got)
	}
}

func TestPairsBooleanIsLiteralTrue(t *testing.T) {
	// The rule the typed projection already uses: only the literal "true" is
	// true, so a stray "1" or "yes" reads as false rather than as a truthy
	// accident.
	at := func(v string) cardattrs.Value {
		return func(string) (any, bool) { return v, true }
	}
	defs := []cardattrs.Def{{Key: "registered", Label: "Registriran", Type: cardattrs.TypeBoolean, Searchable: true}}
	if got := cardattrs.Pairs(at("true"), defs, nil); len(got) != 1 || got[0].Value != "true" {
		t.Fatalf("true = %+v", got)
	}
	if got := cardattrs.Pairs(at("yes"), defs, nil); len(got) != 1 || got[0].Value != "false" {
		t.Fatalf("yes = %+v, want false", got)
	}
}
