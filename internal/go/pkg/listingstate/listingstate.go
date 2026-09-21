// Package listingstate derives what a reader should see from a listing's stored
// status and its deadlines.
//
// It lives in the shared module because TWO services have to answer the same
// question: listings-service, which serves the listing payload and the saved
// page, and search-service, which badges a card that came out of the index. The
// rule is one function so the two cannot drift — a card that says "Rezervirano"
// in the grid and nothing on the listing page is exactly the bug this prevents.
//
// The derivation is PURE: a stored status plus deadlines against a `now` the
// caller passes. Nothing here reads a clock, because the whole point of the
// lifecycle is that a deadline is compared where it is read (an expired listing
// disappears with every worker down), and a function that called time.Now()
// itself could not be tested against a pinned instant.
package listingstate

import "time"

// The six STORED states. `archived` was retired in favour of `removed` and has
// no constant: the database CHECK rejects it, and the only code that still
// understands the word is the search consumer, which sees it in replayed topic
// history and deletes the document exactly as it does for `removed`.
const (
	StatusActive    = "active"
	StatusSold      = "sold"
	StatusExpired   = "expired"
	StatusPaused    = "paused"    // seller's holiday — returns by itself
	StatusSuspended = "suspended" // moderator's review — returns by decision
	StatusRemoved   = "removed"   // final
)

// StatusReserved is the one DERIVED-only state: no row is ever stored with it.
// It means "an accepted hold is running on an otherwise active listing", which
// is a deadline (reserved_until) and not a status — the same way `expired` is a
// deadline and not a status.
const StatusReserved = "reserved"

// StateOf derives the state a reader should see from the stored status and the
// deadlines. Only three rows can differ from their stored status:
//
//   - an `active` listing whose deadline has passed reads as `expired` even
//     before the sweeper has flipped the row — this is what makes an expired ad
//     disappear at its deadline with every worker down;
//   - a `paused` listing whose holiday has ended reads as `active` again;
//   - an otherwise-active listing with a live hold reads as `reserved`.
//
// Precedence is deliberate. Expiry, then the hold: a hold on an ad whose
// duration ran out is not a hold. And everything that is not active already —
// sold, suspended, removed, and a pause that has not ended — wins over the
// hold, because a hold on an ad that has since been sold is not a hold either.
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
			// The holiday is over: the listing is on offer again, and if a hold
			// survived the pause it is running again too. (A seller cannot pause
			// a listing that is reserved — the pause needs an active listing —
			// so this recursion is here for the reader's sake, not because the
			// combination is reachable today.)
			return StateOf(StatusActive, expiresAt, nil, reservedUntil, now)
		}
		return StatusPaused
	default:
		return status
	}
}

// Reserved reports whether a hold is running at `now`. It is the test the three
// readers of a reservation share (the derived state above, the messaging
// projection's freeze, the search projection's badge) and it is written the same
// way `visible_until` is: the deadline IS the fact, so a missed event can only
// ever be too permissive, never freeze something forever.
func Reserved(reservedUntil *time.Time, now time.Time) bool {
	return reservedUntil != nil && reservedUntil.After(now)
}
