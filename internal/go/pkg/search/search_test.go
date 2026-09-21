package search_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sharedsearch "github.com/fv-fer/emptio/internal/pkg/search"
)

// TestIncrementViewsMergesNotReplaces is the regression test for the views
// counter: the write must use the update-documents endpoint (PUT with the
// primaryKey query param), not the add-or-replace endpoint (POST) — replace
// would wipe every other field of the listing document.
func TestIncrementViewsMergesNotReplaces(t *testing.T) {
	var gotMethod, gotPath, gotQuery string
	var gotBody []byte
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/indexes/idx/documents/lst-1":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"id":"lst-1","title":"Keep me","views":2}`)
		case r.Method == http.MethodPut && r.URL.Path == "/indexes/idx/documents":
			gotMethod, gotPath, gotQuery = r.Method, r.URL.Path, r.URL.RawQuery
			gotBody, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusAccepted)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"status":"enqueued","taskUid":1,"indexUid":"idx","type":"documentAdditionOrUpdate","enqueuedAt":"2024-01-01T00:00:00Z"}`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer ts.Close()

	c := sharedsearch.New(ts.URL, "test-key")
	if err := c.IncrementViews(context.Background(), "idx", "lst-1"); err != nil {
		t.Fatalf("increment views: %v", err)
	}
	if gotMethod != http.MethodPut {
		t.Fatalf("write method = %s, want PUT (update/merge, not POST replace)", gotMethod)
	}
	if gotPath != "/indexes/idx/documents" || gotQuery != "primaryKey=id" {
		t.Fatalf("write to %s?%s, want /indexes/idx/documents?primaryKey=id", gotPath, gotQuery)
	}
	var sent []map[string]any
	if err := json.Unmarshal(gotBody, &sent); err != nil {
		t.Fatalf("decode sent body: %v", err)
	}
	if len(sent) != 1 || sent[0]["id"] != "lst-1" || sent[0]["views"] != float64(3) {
		t.Fatalf("sent doc = %v, want id lst-1 views 3", sent)
	}
}

// TestIncrementViewsSkipsMissingDoc: a view on a listing that is no longer in
// the index (archived/deleted) must not recreate a phantom document.
func TestIncrementViewsSkipsMissingDoc(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"message":"document_not_found","code":"document_not_found","type":"invalid_request","link":"x"}`)
			return
		}
		t.Fatalf("unexpected write %s %s", r.Method, r.URL.Path)
	}))
	defer ts.Close()

	c := sharedsearch.New(ts.URL, "test-key")
	if err := c.IncrementViews(context.Background(), "idx", "gone"); err != nil {
		t.Fatalf("increment views on missing doc = %v, want nil", err)
	}
}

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

// visibilityFilter is the exact expression BuildFilterFor must emit for a given
// instant. It is asserted verbatim (not with Contains) because this string is
// the sole thing that hides an expired, paused or suspended listing from
// search: a silent change to it is a silent change to what the whole
// marketplace shows. The listings repository's drift test asserts the same
// fixture table against model.Visible and the Postgres predicate, so the three
// implementations cannot drift apart one at a time.
func visibilityFilter(now int64) string {
	return fmt.Sprintf("(hidden = false OR (hidden_until > 0 AND hidden_until <= %d)) AND (visible_until = 0 OR visible_until > %d)", now, now)
}

func TestBuildFilterVisibilityIsAlwaysFirst(t *testing.T) {
	f := sharedsearch.Filters{Now: 1700000000, LocationID: "osijek"}
	got := sharedsearch.BuildFilter(f)
	want := visibilityFilter(1700000000) + ` AND location_id = "osijek"`
	if got != want {
		t.Fatalf("filter = %q, want %q", got, want)
	}
}

func TestBuildFilterAlwaysCarriesVisibility(t *testing.T) {
	// Even a filter with nothing else in it — an empty browse, a
	// recommendation page, a map query — must still exclude what is not on
	// offer. This is the regression test for "somebody added a new caller and
	// forgot the visibility terms".
	if got := sharedsearch.BuildFilter(sharedsearch.Filters{Now: 1700000000}); got != visibilityFilter(1700000000) {
		t.Fatalf("empty filter = %q, want the visibility terms", got)
	}
}

func TestBuildFilterNowDefaultsToTheClock(t *testing.T) {
	got := sharedsearch.BuildFilter(sharedsearch.Filters{})
	if !strings.HasPrefix(got, "(hidden = false OR (hidden_until > 0 AND hidden_until <= ") {
		t.Fatalf("filter %q must carry the visibility terms with this process's clock", got)
	}
	if strings.Contains(got, "<= 0)") {
		t.Fatalf("filter %q used 0 as the reference instant", got)
	}
}

func TestBuildFilterGeometryNeedsBothCoordinates(t *testing.T) {
	// A radius without a longitude is dropped rather than sent as a
	// half-specified geo filter (which Meilisearch would reject outright).
	lat := 45.55
	f := sharedsearch.Filters{Lat: &lat, RadiusKm: 5, Now: 1700000000}
	got := sharedsearch.BuildFilter(f)
	if strings.Contains(got, "_geoRadius") {
		t.Fatalf("geo without lon should be dropped, got %q", got)
	}
	if got != visibilityFilter(1700000000) {
		t.Fatalf("filter = %q, want only the visibility terms", got)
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

// TestDecorateHitsDerivesStateAtReadTime: the state a card is badged with is
// derived from the document's raw deadlines against the READER's clock, never
// stored by the consumer.
//
// That distinction is the whole reason the field is derived here: a hold ends, a
// pause runs out and a duration expires at an instant, and a word baked into the
// document at projection time would stay wrong until something happened to
// rewrite it — with every worker down, forever.
func TestDecorateHitsDerivesStateAtReadTime(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	unix := func(d time.Duration) float64 { return float64(now.Add(d).Unix()) }

	cases := []struct {
		name string
		doc  map[string]any
		want string
	}{
		{
			name: "an active listing with nothing running",
			doc:  map[string]any{"status": "active"},
			want: "active",
		},
		{
			name: "a live hold",
			doc:  map[string]any{"status": "active", "reserved_until": unix(time.Hour)},
			want: "reserved",
		},
		{
			// The deadline is the fact: the second it passes, the card is a card
			// again, with no event and no job involved.
			name: "a hold whose deadline has passed",
			doc:  map[string]any{"status": "active", "reserved_until": unix(-time.Second)},
			want: "active",
		},
		{
			name: "a sold listing inside its grace window",
			doc:  map[string]any{"status": "sold", "visible_until": unix(20 * time.Hour)},
			want: "sold",
		},
		{
			// Sold wins over a hold: a hold on an ad that has been sold is not a
			// hold, and a card that said "Rezervirano" there would be a lie.
			name: "sold beats a hold",
			doc:  map[string]any{"status": "sold", "reserved_until": unix(time.Hour)},
			want: "sold",
		},
		{
			name: "an active listing past its duration",
			doc:  map[string]any{"status": "active", "expires_at": unix(-time.Minute)},
			want: "expired",
		},
		{
			name: "a pause that is still running",
			doc:  map[string]any{"status": "paused", "paused_until": unix(time.Hour)},
			want: "paused",
		},
		{
			name: "a pause that has run out",
			doc:  map[string]any{"status": "paused", "paused_until": unix(-time.Hour), "expires_at": unix(24 * time.Hour)},
			want: "active",
		},
		{
			name: "a suspension waits for a decision",
			doc:  map[string]any{"status": "suspended"},
			want: "suspended",
		},
		{
			// A document written before the deadline fields existed: absent
			// reads as "no deadline", which is the 0 convention the whole
			// projection already uses.
			name: "a document from before the fields existed",
			doc:  map[string]any{"status": "active", "reserved_until": float64(0)},
			want: "active",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hits := []map[string]any{tc.doc}
			sharedsearch.DecorateHits(hits, now)
			if got := hits[0]["state"]; got != tc.want {
				t.Fatalf("state = %v, want %q", got, tc.want)
			}
		})
	}
}

// TestDecorateHitsToleratesAMissingStatus keeps a malformed document from
// panicking a public read: an index that briefly disagrees with the service must
// answer, not 500.
func TestDecorateHitsToleratesAMissingStatus(t *testing.T) {
	hits := []map[string]any{nil, {}, {"status": 42}}
	sharedsearch.DecorateHits(hits, time.Now())
}
