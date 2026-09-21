package model_test

import (
	"testing"
	"time"

	"github.com/fv-fer/emptio/services/listings/internal/model"
)

func tp(t time.Time) *time.Time { return &t }

// TestStateOfBoundaries walks all six states across the boundaries that matter.
// `state` is what a reader sees, and it is derived per read rather than stored
// — which is exactly why it needs a table test: the sweeper lagging behind must
// not change what anybody sees (D1).
func TestStateOfBoundaries(t *testing.T) {
	now := time.Date(2024, 5, 1, 12, 0, 0, 0, time.UTC)
	past := now.Add(-time.Second)
	future := now.Add(time.Second)

	cases := []struct {
		name     string
		status   string
		expires  *time.Time
		paused   *time.Time
		reserved *time.Time
		want     string
		why      string
	}{
		{
			name: "active, deadline in the future", status: model.StatusActive, expires: &future,
			want: model.StatusActive, why: "the duration is still running",
		},
		{
			name: "active, deadline exactly now", status: model.StatusActive, expires: &now,
			want: model.StatusExpired, why: "expires_at == now is already expired",
		},
		{
			name:   "active, deadline in the past (sweeper has not run)",
			status: model.StatusActive, expires: &past,
			want: model.StatusExpired, why: "the deadline decides, not the stored status",
		},
		{
			name: "active, no deadline at all", status: model.StatusActive, expires: nil,
			want: model.StatusActive, why: "an unlimited listing never expires",
		},
		{
			name: "sold, deadline long past", status: model.StatusSold, expires: &past,
			want: model.StatusSold, why: "a sale is undone by the seller, not by time",
		},
		{
			name: "expired stays expired", status: model.StatusExpired, expires: &past,
			want: model.StatusExpired, why: "only a renewal changes it",
		},
		{
			name: "paused, holiday still running", status: model.StatusPaused, paused: &future, expires: &future,
			want: model.StatusPaused, why: "the seller is away",
		},
		{
			name: "paused, holiday exactly over", status: model.StatusPaused, paused: &now, expires: &future,
			want: model.StatusActive, why: "paused_until == now means it is back",
		},
		{
			name: "paused, holiday over (sweeper has not run)", status: model.StatusPaused, paused: &past, expires: &future,
			want: model.StatusActive, why: "the pause end decides, not the stored status",
		},
		{
			name: "suspended", status: model.StatusSuspended, expires: &past,
			want: model.StatusSuspended, why: "a review has no deadline: only a decision ends it",
		},
		{
			name: "removed", status: model.StatusRemoved, expires: &past,
			want: model.StatusRemoved, why: "removed is final",
		},
		// The reservation is the third thing the read derives, and the wrapper
		// has to hand its deadline through: a state that ignores it would badge
		// nothing anywhere.
		{
			name: "active with a live hold", status: model.StatusActive, expires: &future, reserved: &future,
			want: model.StatusReserved, why: "an accepted hold is what the reader sees",
		},
		{
			name: "active with a hold that ran out", status: model.StatusActive, expires: &future, reserved: &past,
			want: model.StatusActive, why: "the deadline is the fact, not the row",
		},
		{
			name: "expired beats a hold", status: model.StatusActive, expires: &past, reserved: &future,
			want: model.StatusExpired, why: "a hold on an ad that ran out is not a hold",
		},
		{
			name: "sold beats a hold", status: model.StatusSold, reserved: &future,
			want: model.StatusSold, why: "a hold on an ad that sold is not a hold",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := model.StateOf(tc.status, tc.expires, tc.paused, tc.reserved, now); got != tc.want {
				t.Fatalf("StateOf = %q, want %q (%s)", got, tc.want, tc.why)
			}
		})
	}
}

// TestVisibleMatchesTheDeadlineRule: Visible is the Go half of the one rule the
// Postgres predicate and the search filter also express. The repository's drift
// test asserts all three against one fixture table; this covers the Go side
// without a database.
func TestVisibleMatchesTheDeadlineRule(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name    string
		listing model.Listing
		want    bool
	}{
		{
			name:    "active inside its duration",
			listing: model.Listing{Status: model.StatusActive, ExpiresAt: tp(now.Add(time.Hour)), VisibleUntil: tp(now.Add(time.Hour))},
			want:    true,
		},
		{
			name:    "active past its duration",
			listing: model.Listing{Status: model.StatusActive, ExpiresAt: tp(now.Add(-time.Hour)), VisibleUntil: tp(now.Add(-time.Hour))},
			want:    false,
		},
		{
			name:    "active unlimited",
			listing: model.Listing{Status: model.StatusActive},
			want:    true,
		},
		{
			name:    "sold inside the grace window",
			listing: model.Listing{Status: model.StatusSold, VisibleUntil: tp(now.Add(time.Minute))},
			want:    true,
		},
		{
			name:    "sold past the grace window",
			listing: model.Listing{Status: model.StatusSold, VisibleUntil: tp(now.Add(-time.Minute))},
			want:    false,
		},
		{name: "expired", listing: model.Listing{Status: model.StatusExpired, ExpiresAt: tp(now.Add(-time.Hour))}, want: false},
		{name: "paused", listing: model.Listing{Status: model.StatusPaused, PausedUntil: tp(now.Add(time.Hour))}, want: false},
		{name: "suspended", listing: model.Listing{Status: model.StatusSuspended}, want: false},
		{name: "removed", listing: model.Listing{Status: model.StatusRemoved}, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.listing.Visible(now); got != tc.want {
				t.Fatalf("Visible = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDaysLeft(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name    string
		expires *time.Time
		want    *int
	}{
		{name: "unlimited", expires: nil, want: nil},
		{name: "12 hours rounds up to a day", expires: tp(now.Add(12 * time.Hour)), want: ip(1)},
		{name: "exactly a day", expires: tp(now.Add(24 * time.Hour)), want: ip(1)},
		{name: "a day and a minute rounds up", expires: tp(now.Add(24*time.Hour + time.Minute)), want: ip(2)},
		{name: "30 days", expires: tp(now.Add(30 * 24 * time.Hour)), want: ip(30)},
		{name: "already past clamps to zero", expires: tp(now.Add(-time.Hour)), want: ip(0)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := model.DaysLeft(tc.expires, now)
			if tc.want == nil {
				if got != nil {
					t.Fatalf("DaysLeft = %d, want null", *got)
				}
				return
			}
			if got == nil {
				t.Fatalf("DaysLeft = null, want %d", *tc.want)
			}
			if *got != *tc.want {
				t.Fatalf("DaysLeft = %d, want %d", *got, *tc.want)
			}
		})
	}
}

func TestValidDurationAndPauseDays(t *testing.T) {
	for _, days := range []int{30, 60, 90, 0} {
		if !model.ValidDuration(days) {
			t.Errorf("ValidDuration(%d) = false", days)
		}
	}
	for _, days := range []int{1, 7, 45, -30, 365} {
		if model.ValidDuration(days) {
			t.Errorf("ValidDuration(%d) = true", days)
		}
	}
	for _, days := range []int{1, 3, 7} {
		if !model.ValidPauseDays(days) {
			t.Errorf("ValidPauseDays(%d) = false", days)
		}
	}
	for _, days := range []int{0, 2, 5, 30} {
		if model.ValidPauseDays(days) {
			t.Errorf("ValidPauseDays(%d) = true", days)
		}
	}
	// The seller's status endpoint must never accept the two states it does not
	// own: expired belongs to a deadline, suspended to a moderator.
	if model.SellerStatuses[model.StatusExpired] || model.SellerStatuses[model.StatusSuspended] {
		t.Fatal("expired/suspended must not be seller-settable")
	}
	for _, s := range []string{model.StatusActive, model.StatusSold, model.StatusPaused, model.StatusRemoved} {
		if !model.SellerStatuses[s] {
			t.Errorf("SellerStatuses[%s] = false", s)
		}
	}
}

// TestLockedChanges is D5 as a table: everything except price and description is
// locked, re-sending a stored value is not a change, and duration_days is
// rejected outright because it is a create/renew decision.
func TestLockedChanges(t *testing.T) {
	stored := &model.Listing{
		Title: "Road bike", Description: "old", Condition: "used",
		CategoryID: "vehicles", LocationID: "osijek", Street: "Ulica 1",
		PriceCents: 10000, Attributes: map[string]string{"brand": "cannondale"},
		ImageURLs: []string{"http://img/1"}, PinLat: fp(45.5), PinLon: fp(18.6),
		PinSourceStored: model.PinSourceSeller,
	}

	cases := []struct {
		name string
		req  model.EditRequest
		want []string
	}{
		{name: "price only", req: model.EditRequest{PriceCents: ip64(500)}, want: nil},
		{name: "description only", req: model.EditRequest{Description: sp("new")}, want: nil},
		{name: "identical title", req: model.EditRequest{Title: sp("Road bike")}, want: nil},
		{name: "identical attributes", req: model.EditRequest{Attributes: &map[string]string{"brand": "cannondale"}}, want: nil},
		{name: "identical photos", req: model.EditRequest{ImageURLs: &[]string{"http://img/1"}}, want: nil},
		{name: "same pin, no source", req: model.EditRequest{PinLat: fp(45.5), PinLon: fp(18.6)}, want: nil},
		{name: "same pin, same source", req: model.EditRequest{PinLat: fp(45.5), PinLon: fp(18.6), PinSource: sp(model.PinSourceSeller)}, want: nil},
		{name: "new title", req: model.EditRequest{Title: sp("Mountain bike")}, want: []string{"title"}},
		{name: "new condition", req: model.EditRequest{Condition: sp("new")}, want: []string{"condition"}},
		{name: "new category", req: model.EditRequest{CategoryID: sp("bikes")}, want: []string{"category_id"}},
		{name: "new location", req: model.EditRequest{LocationID: sp("split")}, want: []string{"location_id"}},
		{name: "new street", req: model.EditRequest{Street: sp("Ulica 2")}, want: []string{"street"}},
		{name: "new attributes", req: model.EditRequest{Attributes: &map[string]string{"brand": "trek"}}, want: []string{"attributes"}},
		{name: "new photos", req: model.EditRequest{ImageURLs: &[]string{"http://img/2"}}, want: []string{"image_urls"}},
		{name: "moved pin", req: model.EditRequest{PinLat: fp(45.6), PinLon: fp(18.7)}, want: []string{"pin"}},
		{name: "cleared pin", req: model.EditRequest{PinLat: nil, PinLon: nil, PinSource: sp(model.PinSourceStreet)}, want: []string{"pin"}},
		{name: "resending the whole row plus price", req: model.EditRequest{
			Title: sp("Road bike"), Condition: sp("used"), CategoryID: sp("vehicles"),
			LocationID: sp("osijek"), Street: sp("Ulica 1"), PriceCents: ip64(20000),
			Attributes: &map[string]string{"brand": "cannondale"}, ImageURLs: &[]string{"http://img/1"},
			PinLat: fp(45.5), PinLon: fp(18.6),
		}, want: nil},
		{name: "duration is not an edit", req: model.EditRequest{DurationDays: ip(90)}, want: []string{"duration_days"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.req.LockedChanges(stored)
			if len(got) != len(tc.want) {
				t.Fatalf("LockedChanges = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("LockedChanges = %v, want %v", got, tc.want)
				}
			}
		})
	}
}

func TestEditRequestEmpty(t *testing.T) {
	if !(model.EditRequest{}).Empty() {
		t.Fatal("an empty request must be recognisable (→ 400)")
	}
	if (model.EditRequest{PriceCents: ip64(1)}).Empty() {
		t.Fatal("a request with a price is not empty")
	}
	if (model.EditRequest{PriceCents: ip64(0)}).Empty() {
		t.Fatal("an explicit zero is a sent value, not an absent one")
	}
}

// TestVisibleSQLIsTheDocumentedFragment pins the exact predicate: it is the
// single place the Postgres half of the visibility rule lives, and the drift
// test compares it with the Go and Meilisearch halves.
func TestVisibleSQLIsTheDocumentedFragment(t *testing.T) {
	const want = `l.status IN ('active', 'sold') AND (l.visible_until IS NULL OR l.visible_until > $7)`
	if got := model.VisibleSQL("$7"); got != want {
		t.Fatalf("VisibleSQL = %q, want %q", got, want)
	}
	// Hidden states are excluded by the STATUS, which is why no paused_until
	// term is needed: `paused` and `suspended` never satisfy the first line.
	for _, hidden := range []string{"'paused'", "'suspended'", "'expired'"} {
		if got := model.VisibleSQL("$1"); contains(got, hidden) {
			t.Fatalf("the predicate must not list %s as advertised: %q", hidden, got)
		}
	}
}

func contains(haystack, needle string) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}

func ip(v int) *int         { return &v }
func ip64(v int64) *int64   { return &v }
func sp(v string) *string   { return &v }
func fp(v float64) *float64 { return &v }
