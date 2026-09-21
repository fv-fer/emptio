package repository_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/fv-fer/emptio/services/listings/internal/repository"
)

// The reservation and saved-listing tables against a real Postgres. These tests
// self-skip without TEST_DATABASE_URL, like the other repository tests.
//
// What they are here for is the part the service tests CANNOT check: the two
// partial unique indexes, the one-statement guarantee that the row and
// `listings.reserved_until` never disagree, and the fact that a saved page
// returns the caller's rows and nobody else's. A service test with a mock can
// only assert which method was called; these assert what the database does.

// seedReservation creates an active listing and one pending ask on it.
func seedReservation(t *testing.T, repo *repository.PostgresRepository, suffix int64, buyer string, days int) *model.Reservation {
	t.Helper()
	ctx := context.Background()
	l := newListing(suffix)
	if err := repo.CreateListing(ctx, l); err != nil {
		t.Fatalf("create listing: %v", err)
	}
	now := time.Now().UTC()
	res := &model.Reservation{
		ID:          l.ID + "-res",
		ListingID:   l.ID,
		SellerID:    l.SellerID,
		BuyerID:     buyer,
		Days:        days,
		Status:      model.ReservationRequested,
		Source:      model.ReservationSourceRequest,
		RequestedAt: now,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := repo.CreateReservation(ctx, res); err != nil {
		t.Fatalf("create reservation: %v", err)
	}
	return res
}

// TestOnlyOneHoldPerListing is the database's own rule: a second `active` row on
// one listing is refused by uq_reservations_active, whatever the service does.
func TestOnlyOneHoldPerListing(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	first := seedReservation(t, repo, time.Now().UnixNano(), "buyer-1", 1)
	second := seedReservation(t, repo, time.Now().UnixNano()+1, "buyer-2", 1)

	if _, ok, err := repo.AcceptReservation(ctx, first.ID, time.Now().Add(24*time.Hour), nil); err != nil || !ok {
		t.Fatalf("accept first: ok=%v err=%v", ok, err)
	}
	// A second hold on the SAME listing: refused. (The second reservation is on
	// a different listing here, so the index is exercised by pointing it at the
	// first listing's row instead.)
	other := *second
	other.ID, other.ListingID = second.ID+"-x", first.ListingID
	if err := repo.CreateReservation(ctx, &other); err != nil {
		t.Fatalf("create second request on the same listing: %v", err)
	}
	if _, ok, err := repo.AcceptReservation(ctx, other.ID, time.Now().Add(24*time.Hour), nil); err != nil {
		t.Fatalf("accept second: %v", err)
	} else if ok {
		t.Fatal("a second hold was accepted on a listing that already has one")
	}
}

// TestOnePendingRequestPerBuyer is the other partial index: a buyer may not have
// two open asks on one listing, but a DECLINED one does not stop them asking
// again.
func TestOnePendingRequestPerBuyer(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	first := seedReservation(t, repo, time.Now().UnixNano(), "buyer-1", 1)

	dup := *first
	dup.ID = first.ID + "-dup"
	if err := repo.CreateReservation(ctx, &dup); !errors.Is(err, sharederrors.ErrConflict) {
		t.Fatalf("duplicate pending ask: err = %v, want conflict", err)
	}

	// Declined, then asked again: allowed.
	if _, ok, err := repo.CloseReservation(ctx, first.ID, model.ReservationDeclined,
		model.ReasonDeclined, []string{model.ReservationRequested}, false); err != nil || !ok {
		t.Fatalf("decline: ok=%v err=%v", ok, err)
	}
	again := *first
	again.ID = first.ID + "-again"
	if err := repo.CreateReservation(ctx, &again); err != nil {
		t.Fatalf("a declined buyer must be able to ask again: %v", err)
	}
}

// TestAcceptWritesBothTheRowAndTheListing: the one-statement rule. If these two
// could disagree, a listing would read as available while nobody may write on it.
func TestAcceptWritesBothTheRowAndTheListing(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	res := seedReservation(t, repo, time.Now().UnixNano(), "buyer-1", 2)

	endsAt := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Millisecond)
	activated, ok, err := repo.AcceptReservation(ctx, res.ID, endsAt, nil)
	if err != nil || !ok {
		t.Fatalf("accept: ok=%v err=%v", ok, err)
	}
	if activated.Status != model.ReservationActive || activated.EndsAt == nil {
		t.Fatalf("activated = %+v", activated)
	}
	l, err := repo.GetByID(ctx, res.ListingID)
	if err != nil {
		t.Fatalf("get listing: %v", err)
	}
	if l.ReservedUntil == nil || !l.ReservedUntil.Equal(endsAt) {
		t.Fatalf("listing reserved_until = %v, want %v", l.ReservedUntil, endsAt)
	}
	// And the derived state agrees, without a sweeper anywhere.
	l.Derive(time.Now())
	if l.State != model.StatusReserved {
		t.Fatalf("state = %q, want reserved", l.State)
	}
}

// TestAcceptRefusesAListingThatIsNoLongerOnOffer: the guard inside the statement,
// not a check the caller performed a moment earlier.
func TestAcceptRefusesAListingThatIsNoLongerOnOffer(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	res := seedReservation(t, repo, time.Now().UnixNano(), "buyer-1", 1)

	if ok, err := repo.SetSold(ctx, res.ListingID, ""); err != nil || !ok {
		t.Fatalf("sell: ok=%v err=%v", ok, err)
	}
	if _, ok, err := repo.AcceptReservation(ctx, res.ID, time.Now().Add(24*time.Hour), nil); err != nil {
		t.Fatalf("accept: %v", err)
	} else if ok {
		t.Fatal("a hold was accepted on a listing that has just been sold")
	}
	l, _ := repo.GetByID(ctx, res.ListingID)
	if l.ReservedUntil != nil {
		t.Fatal("nothing may be written onto a listing that is no longer on offer")
	}
}

// TestEndDueReservationsClearsTheListing: the sweeper's deadline pass, and the
// column it has to clear in the same statement.
func TestEndDueReservationsClearsTheListing(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	res := seedReservation(t, repo, time.Now().UnixNano(), "buyer-1", 1)
	if _, ok, err := repo.AcceptReservation(ctx, res.ID, time.Now().Add(time.Hour), nil); err != nil || !ok {
		t.Fatalf("accept: ok=%v err=%v", ok, err)
	}

	later := time.Now().Add(2 * time.Hour)
	ended, err := repo.EndDueReservations(ctx, &later, 10)
	if err != nil {
		t.Fatalf("end due: %v", err)
	}
	// The assertion is about THIS row: the pass deliberately takes everything
	// due, and a database other tests (and the E2E scripts) have written to
	// holds rows that are none of this test's business.
	mine := filterReservations(ended, res.ID)
	if len(mine) != 1 || mine[0].Reason != model.ReasonExpired {
		t.Fatalf("the hold was not ended as expired: %+v", ended)
	}
	l, _ := repo.GetByID(ctx, res.ListingID)
	if l.ReservedUntil != nil {
		t.Fatal("the listing must be free again in the same statement")
	}
	l.Derive(time.Now())
	if l.State != model.StatusActive {
		t.Fatalf("state = %q, want active", l.State)
	}
}

// TestExpireDueRequests: 48 hours of silence is an answer, and it never touched
// the listing.
func TestExpireDueRequests(t *testing.T) {
	repo := newTestRepo(t)
	pool := testPool(t)
	ctx := context.Background()
	res := seedReservation(t, repo, time.Now().UnixNano(), "buyer-1", 3)
	// The ask is aged by hand rather than expired with a tiny TTL: the TTL is a
	// PREDICATE over the whole table, so `time.Nanosecond` did not just fail this
	// test's row — it expired every pending request in the database, including
	// the developer's own (found the hard way, when an end-to-end fixture's ask
	// turned up as `request_expired` twenty hours early). Ageing the row and
	// sweeping with the real window is both faithful and contained.
	if _, err := pool.Exec(ctx,
		`UPDATE listing_reservations SET requested_at = NOW() - INTERVAL '49 hours' WHERE id = $1`,
		res.ID); err != nil {
		t.Fatalf("age the ask: %v", err)
	}

	ended, err := repo.ExpireDueRequests(ctx, nil, model.ReservationRequestTTL, 10)
	if err != nil {
		t.Fatalf("expire requests: %v", err)
	}
	mine := filterReservations(ended, res.ID)
	if len(mine) != 1 || mine[0].Reason != model.ReasonRequestExpired {
		t.Fatalf("the ask was not expired: %+v", ended)
	}
	l, _ := repo.GetByID(ctx, res.ListingID)
	if l.ReservedUntil != nil {
		t.Fatal("a request that was never accepted never set the listing's deadline")
	}
	// The TTL is respected: with the real 48 h window, a fresh ask survives.
	fresh := seedReservation(t, repo, time.Now().UnixNano()+7, "buyer-2", 1)
	kept, err := repo.ExpireDueRequests(ctx, nil, model.ReservationRequestTTL, 10)
	if err != nil {
		t.Fatalf("expire requests: %v", err)
	}
	for _, r := range kept {
		if r.ID == fresh.ID {
			t.Fatal("a request inside its 48 h window must not be expired")
		}
	}
}

// TestClearStaleReservedUntil is the invariant net: a listing left carrying a
// deadline with no active row behind it is put right, so a card cannot stay
// badged "Rezervirano" for good.
func TestClearStaleReservedUntil(t *testing.T) {
	repo := newTestRepo(t)
	pool := testPool(t)
	ctx := context.Background()
	res := seedReservation(t, repo, time.Now().UnixNano(), "buyer-1", 1)
	if _, ok, err := repo.AcceptReservation(ctx, res.ID, time.Now().Add(time.Hour), nil); err != nil || !ok {
		t.Fatalf("accept: ok=%v err=%v", ok, err)
	}
	// Simulate the half-finished write: the row is gone, the column is not.
	if _, err := pool.Exec(ctx, `DELETE FROM listing_reservations WHERE id = $1`, res.ID); err != nil {
		t.Fatalf("delete row: %v", err)
	}
	cleared, err := repo.ClearStaleReservedUntil(ctx)
	if err != nil {
		t.Fatalf("clear stale: %v", err)
	}
	if cleared < 1 {
		t.Fatalf("cleared = %d, want the stale listing", cleared)
	}
	l, _ := repo.GetByID(ctx, res.ListingID)
	if l.ReservedUntil != nil {
		t.Fatal("the stale deadline must be gone")
	}
}

// TestSavedPageIsTheCallersOwnRows: the read that has no visibility predicate at
// all, and must still never show somebody else's bookmark.
func TestSavedPageIsTheCallersOwnRows(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	mine := newListing(time.Now().UnixNano())
	if err := repo.CreateListing(ctx, mine); err != nil {
		t.Fatalf("create: %v", err)
	}
	theirs := newListing(time.Now().UnixNano() + 1)
	theirs.SellerID = "seller-2"
	if err := repo.CreateListing(ctx, theirs); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := repo.InsertSaved(ctx, "user-1", mine.ID, 0); err != nil {
		t.Fatalf("save mine: %v", err)
	}
	if _, err := repo.InsertSaved(ctx, "user-2", theirs.ID, 0); err != nil {
		t.Fatalf("save theirs: %v", err)
	}

	page, err := repo.ListSaved(ctx, "user-1", 10, nil, "")
	if err != nil {
		t.Fatalf("list saved: %v", err)
	}
	if len(page) != 1 || page[0].ID != mine.ID {
		t.Fatalf("page = %+v, want only this account's bookmark", page)
	}
	if page[0].SavedAt.IsZero() {
		t.Fatal("the row's saved_at is what the page is ordered and paged by")
	}
	// The card is the ordinary listing payload: display names resolved by the
	// same JOIN, attributes and deadlines present.
	if page[0].Category == "" || page[0].Location == "" {
		t.Fatalf("the saved row must come through the normal JOIN read: %+v", page[0])
	}
}

// TestSavedKeysetPagingWalksBackwards: the cursor is (saved_at, id), so page two
// continues where page one stopped and never repeats a row.
func TestSavedKeysetPagingWalksBackwards(t *testing.T) {
	repo := newTestRepo(t)
	pool := testPool(t)
	ctx := context.Background()

	first := newListing(time.Now().UnixNano())
	if err := repo.CreateListing(ctx, first); err != nil {
		t.Fatalf("create: %v", err)
	}
	second := newListing(time.Now().UnixNano() + 1)
	if err := repo.CreateListing(ctx, second); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := repo.InsertSaved(ctx, "user-1", first.ID, 0); err != nil {
		t.Fatalf("save: %v", err)
	}
	if _, err := repo.InsertSaved(ctx, "user-1", second.ID, 0); err != nil {
		t.Fatalf("save: %v", err)
	}
	// Make the order deterministic rather than dependent on two NOW() calls in
	// the same millisecond.
	if _, err := pool.Exec(ctx,
		`UPDATE saved_listings SET saved_at = $3 WHERE user_id = $1 AND listing_id = $2`,
		"user-1", first.ID, time.Now().Add(-time.Hour)); err != nil {
		t.Fatalf("age first save: %v", err)
	}

	pageOne, err := repo.ListSaved(ctx, "user-1", 1, nil, "")
	if err != nil {
		t.Fatalf("page one: %v", err)
	}
	if len(pageOne) != 1 || pageOne[0].ID != second.ID {
		t.Fatalf("page one = %+v, want the most recently saved first", pageOne)
	}
	pageTwo, err := repo.ListSaved(ctx, "user-1", 1, &pageOne[0].SavedAt, pageOne[0].ID)
	if err != nil {
		t.Fatalf("page two: %v", err)
	}
	if len(pageTwo) != 1 || pageTwo[0].ID != first.ID {
		t.Fatalf("page two = %+v, want the older save", pageTwo)
	}
}

// TestSavedIdsAreScopedToTheCaller: the ids come from the client, so the account
// is the only thing standing between somebody else's bookmark and the answer.
func TestSavedIdsAreScopedToTheCaller(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	l := newListing(time.Now().UnixNano())
	if err := repo.CreateListing(ctx, l); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := repo.InsertSaved(ctx, "user-1", l.ID, 0); err != nil {
		t.Fatalf("save: %v", err)
	}
	mine, err := repo.SavedIDs(ctx, "user-1", []string{l.ID})
	if err != nil {
		t.Fatalf("saved ids: %v", err)
	}
	if len(mine) != 1 || mine[l.ID] != model.StatusActive {
		t.Fatalf("ids = %+v", mine)
	}
	theirs, err := repo.SavedIDs(ctx, "user-2", []string{l.ID})
	if err != nil {
		t.Fatalf("saved ids: %v", err)
	}
	if len(theirs) != 0 {
		t.Fatalf("another account's ids = %+v, want none", theirs)
	}
}

// TestSaveCountsIsEverybodysAndAnswersEveryID: the heart count is the one saved
// read that is NOT scoped to a caller — it counts every account holding the
// listing, which is exactly what makes it fit to show to strangers — and an id
// nobody saved comes back as 0 rather than going missing, so a grid can zip the
// answer onto its cards.
func TestSaveCountsIsEverybodysAndAnswersEveryID(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	l := newListing(time.Now().UnixNano())
	if err := repo.CreateListing(ctx, l); err != nil {
		t.Fatalf("create: %v", err)
	}
	for _, u := range []string{"saver-1", "saver-2", "saver-3"} {
		if _, err := repo.InsertSaved(ctx, u, l.ID, 0); err != nil {
			t.Fatalf("save as %s: %v", u, err)
		}
	}
	// Pressing the heart twice is one save (the insert is idempotent), so the
	// number follows PEOPLE, not taps.
	if _, err := repo.InsertSaved(ctx, "saver-1", l.ID, 0); err != nil {
		t.Fatalf("save twice: %v", err)
	}
	// And one person changing their mind takes the number down with them.
	if _, err := repo.DeleteSaved(ctx, "saver-3", l.ID); err != nil {
		t.Fatalf("unsave: %v", err)
	}

	unknown := fmt.Sprintf("test-lst-nobody-%d", time.Now().UnixNano())
	counts, err := repo.SaveCounts(ctx, []string{l.ID, unknown})
	if err != nil {
		t.Fatalf("save counts: %v", err)
	}
	if counts[l.ID] != 2 {
		t.Fatalf("count = %d, want 2 (three savers, one of them twice, one gone)", counts[l.ID])
	}
	if n, ok := counts[unknown]; !ok || n != 0 {
		t.Fatalf("an id nobody saved = %d (present=%v), want 0", n, ok)
	}
	// No account is passed in at all: the same two ids answer the same way for
	// any reader, which is the property that makes this route public.
	if _, err := repo.SaveCounts(ctx, nil); err != nil {
		t.Fatalf("no ids must be an empty answer, not an error: %v", err)
	}
}

// TestStrippingARemovedListingIsTheOnlyRuleTheSavedPageNeeds: no snapshot table,
// because stripContent already says what a stranger may see.
func TestStrippingARemovedListingIsTheOnlyRuleTheSavedPageNeeds(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	l := newListing(time.Now().UnixNano())
	if err := repo.CreateListing(ctx, l); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := repo.InsertSaved(ctx, "user-1", l.ID, 0); err != nil {
		t.Fatalf("save: %v", err)
	}
	if ok, err := repo.SetRemoved(ctx, l.ID); err != nil || !ok {
		t.Fatalf("remove: ok=%v err=%v", ok, err)
	}
	page, err := repo.ListSaved(ctx, "user-1", 10, nil, "")
	if err != nil {
		t.Fatalf("list saved: %v", err)
	}
	if len(page) != 1 {
		t.Fatalf("page = %+v, want the removed listing to stay in the list", page)
	}
	// The row still carries its title and price; the photos and the description
	// are the caller's (the service's) business to strip.
	if page[0].Title == "" || page[0].PriceCents == 0 {
		t.Fatalf("a removed row must keep its identity: %+v", page[0])
	}
}

// TestEndHoldsForListingEndsRequestsToo: a listing leaving the board ends the
// asks waiting on it as well as the hold, because there is nothing left to wait
// for.
func TestEndHoldsForListingEndsRequestsToo(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	res := seedReservation(t, repo, time.Now().UnixNano(), "buyer-1", 1)
	ended, err := repo.EndHoldsForListing(ctx, res.ListingID, model.ReasonSold)
	if err != nil {
		t.Fatalf("end holds: %v", err)
	}
	if len(ended) != 1 || ended[0].Status != model.ReservationEnded || ended[0].Reason != model.ReasonSold {
		t.Fatalf("ended = %+v", ended)
	}
}

// filterReservations picks out the rows a test owns from a sweeper pass's
// answer. The passes are deliberately greedy (everything due, up to a batch),
// and this database carries rows written by earlier runs and by the end-to-end
// scripts — so a test asserts about ITS OWN row rather than about a count.
func filterReservations(rows []model.Reservation, ids ...string) []model.Reservation {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var out []model.Reservation
	for _, r := range rows {
		if want[r.ID] {
			out = append(out, r)
		}
	}
	return out
}
