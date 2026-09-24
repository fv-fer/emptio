// Package listingstate derives what a reader should see from a listing's stored
// status and its deadlines. It is shared because TWO services must answer the same
// question the same way; the derivation is PURE, so the caller passes `now` — see
// docs/adr/0004-deadlines-compared-where-they-are-read.md.
package listingstate

import "time"

// The six STORED states. `archived` was retired in favour of `removed` and has no
// constant: the database CHECK rejects it, and only the search consumer still
// understands the word, from replayed topic history.
const (
	StatusActive    = "active"
	StatusSold      = "sold"
	StatusExpired   = "expired"
	StatusPaused    = "paused"    // seller's holiday — returns by itself
	StatusSuspended = "suspended" // moderator's review — returns by decision
	StatusRemoved   = "removed"   // final
)

// StatusReserved is the one DERIVED-only state: no row is ever stored with it. It
// means "an accepted hold is running on an otherwise active listing", which is a
// deadline and not a status — the same way `expired` is.
const StatusReserved = "reserved"

// StateOf derives the state a reader should see. Only three rows differ from their
// stored status — `active` past its deadline reads as `expired` (an expired ad
// disappears with every worker down), an ended pause reads as `active`, a live hold
// reads as `reserved` — and precedence is expiry first, then the hold.
func StateOf(status string, expiresAt, pausedUntil, reservedUntil *time.Time, now time.Time) string {
	switch status {
	case StatusActive:
		if expiresAt != nil && !expiresAt.After(now) {
			return StatusExpired
		}
		if Reserved(reservedUntil, now) {
			return StatusReserved
		}
		return StatusActive
	case StatusPaused:
		if pausedUntil != nil && !pausedUntil.After(now) {
			// The holiday is over: on offer again, and if a hold survived the
			// pause it is running again. A seller cannot pause a reserved listing
			// today, so this recursion is for the reader's sake.
			return StateOf(StatusActive, expiresAt, nil, reservedUntil, now)
		}
		return StatusPaused
	default:
		return status
	}
}

// Reserved reports whether a hold is running at `now`: the test the three readers
// of a reservation share, written the way `visible_until` is — the deadline IS the
// fact, so a missed event is only ever too permissive, never a permanent freeze.
func Reserved(reservedUntil *time.Time, now time.Time) bool {
	return reservedUntil != nil && reservedUntil.After(now)
}
