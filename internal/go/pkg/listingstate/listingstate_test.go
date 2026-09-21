package listingstate_test

import (
	"testing"
	"time"

	"github.com/fv-fer/emptio/internal/pkg/listingstate"
)

func ptr(t time.Time) *time.Time { return &t }

// TestStateOf is the whole lifecycle rule in one table: every stored status
// against every deadline that can move it. The two derived states (`expired`,
// `reserved`) and the pause that ends by itself are the only rows that differ
// from their stored status, and each of them is here with the instant BEFORE and
// AFTER its deadline — a deadline compared with `After` is one character away
// from being off by an instant at the boundary.
func TestStateOf(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	past := now.Add(-time.Minute)
	future := now.Add(time.Minute)

	tests := []struct {
		name                      string
		status                    string
		expires, paused, reserved *time.Time
		want                      string
	}{
		{name: "active with no deadlines", status: listingstate.StatusActive, want: listingstate.StatusActive},
		{name: "active before its deadline", status: listingstate.StatusActive, expires: ptr(future), want: listingstate.StatusActive},
		{name: "active past its deadline reads expired", status: listingstate.StatusActive, expires: ptr(past), want: listingstate.StatusExpired},
		{name: "active at the exact deadline is expired", status: listingstate.StatusActive, expires: ptr(now), want: listingstate.StatusExpired},

		{name: "a live hold reads reserved", status: listingstate.StatusActive, reserved: ptr(future), want: listingstate.StatusReserved},
		{name: "a hold that ended is not a hold", status: listingstate.StatusActive, reserved: ptr(past), want: listingstate.StatusActive},
		{name: "a hold ending exactly now is over", status: listingstate.StatusActive, reserved: ptr(now), want: listingstate.StatusActive},

		// Precedence: the deadline wins over the hold, and so does every state
		// that is not active. A hold on an ad that ran out or sold is not a hold.
		{name: "expiry beats a hold", status: listingstate.StatusActive, expires: ptr(past), reserved: ptr(future), want: listingstate.StatusExpired},
		{name: "sold beats a hold", status: listingstate.StatusSold, reserved: ptr(future), want: listingstate.StatusSold},
		{name: "suspended beats a hold", status: listingstate.StatusSuspended, reserved: ptr(future), want: listingstate.StatusSuspended},
		{name: "removed beats a hold", status: listingstate.StatusRemoved, reserved: ptr(future), want: listingstate.StatusRemoved},

		{name: "paused with time left", status: listingstate.StatusPaused, paused: ptr(future), want: listingstate.StatusPaused},
		{name: "a holiday that ended returns active", status: listingstate.StatusPaused, paused: ptr(past), want: listingstate.StatusActive},
		{name: "a holiday that ended with a live hold is reserved", status: listingstate.StatusPaused, paused: ptr(past), reserved: ptr(future), want: listingstate.StatusReserved},
		{name: "paused with no deadline at all stays paused", status: listingstate.StatusPaused, want: listingstate.StatusPaused},

		{name: "sold is sold", status: listingstate.StatusSold, want: listingstate.StatusSold},
		{name: "expired is expired", status: listingstate.StatusExpired, want: listingstate.StatusExpired},
		{name: "removed is removed", status: listingstate.StatusRemoved, want: listingstate.StatusRemoved},
		{name: "an unknown status is reported as it is", status: "something-else", want: "something-else"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := listingstate.StateOf(tc.status, tc.expires, tc.paused, tc.reserved, now); got != tc.want {
				t.Fatalf("StateOf(%q, exp=%v, pause=%v, reserved=%v) = %q, want %q",
					tc.status, tc.expires, tc.paused, tc.reserved, got, tc.want)
			}
		})
	}
}

func TestReserved(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	if listingstate.Reserved(nil, now) {
		t.Fatal("no deadline is not a hold")
	}
	if !listingstate.Reserved(ptr(now.Add(time.Second)), now) {
		t.Fatal("a future deadline is a hold")
	}
	if listingstate.Reserved(ptr(now), now) {
		t.Fatal("the deadline instant itself is already over")
	}
}
