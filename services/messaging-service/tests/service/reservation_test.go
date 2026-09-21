package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/messaging-service/internal/consumer"
	"github.com/fv-fer/emptio/services/messaging-service/internal/model"
	"github.com/fv-fer/emptio/services/messaging-service/internal/service"
)

// The freeze: while a seller has accepted a hold on a listing, no OTHER buyer
// may write about it — neither by opening a thread nor by adding to one that
// already exists. The seller keeps writing, and so does the person holding it.
//
// The tests below are what makes the promise real rather than decorative, and
// two of them matter more than the rest:
//
//   - the seller is never frozen (they are the one who accepted);
//   - the hold ends on its DEADLINE, with nothing running and no event in
//     sight — which is the property the whole event-driven design is built to
//     preserve.

// withThread puts a conversation that existed BEFORE the hold into the mock —
// the case the stronger half of the rule is about.
func withThread(t *testing.T, repo *mockRepo, convID, listingID, buyerID, sellerID string) *mockRepo {
	t.Helper()
	repo.convs = append(repo.convs, &model.Conversation{
		ID: convID, ListingID: listingID, BuyerID: buyerID, SellerID: sellerID, CreatedAt: time.Now(),
	})
	repo.isParticipant = true
	return repo
}

// heldFixture is a service whose projection says listing-1 is held by buyer-1
// until `until`.
func heldFixture(t *testing.T, until time.Time) (*mockRepo, *mockPub, *service.Service) {
	t.Helper()
	repo, pub, _, _, svc := newTestSvc()
	if err := repo.UpsertReservation(context.Background(), "listing-1", "res-1", "buyer-1", "seller-1", until); err != nil {
		t.Fatalf("seed hold: %v", err)
	}
	return repo, pub, svc
}

// TestFreezeBlocksAnotherBuyerOpeningAThread: the gate CreateConversation never
// had. The client's disabled composer is a courtesy; this is the rule.
func TestFreezeBlocksAnotherBuyerOpeningAThread(t *testing.T) {
	repo, _, svc := heldFixture(t, time.Now().Add(2*time.Hour))
	_, err := svc.CreateConversation(context.Background(), "listing-1", "buyer-2", "seller-1")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeListingReserved {
		t.Fatalf("err = %v, want listing_reserved", err)
	}
	if len(repo.createdConvIDs) != 0 {
		t.Fatal("nothing may be written when the thread is refused")
	}
	if appErr.HTTPStatus() != 409 {
		t.Fatalf("status = %d, want 409", appErr.HTTPStatus())
	}
}

// TestFreezeLetsTheHolderAndTheSellerWrite: the two people the promise is not
// about.
func TestFreezeLetsTheHolderAndTheSellerWrite(t *testing.T) {
	_, _, svc := heldFixture(t, time.Now().Add(2*time.Hour))
	ctx := context.Background()
	if _, err := svc.CreateConversation(ctx, "listing-1", "buyer-1", "seller-1"); err != nil {
		t.Fatalf("the holder must be able to write: %v", err)
	}
	// The seller's side is tested in TestFreezeDoesNotTouchTheSellerInTheirOwnThread
	// below: a seller never OPENS a thread with themselves (the service refuses
	// buyer == seller), so their half of the rule lives on the message path.
}

// TestFreezeBlocksAnExistingThread is the stronger half of the rule: a hold
// accepted after two people had been talking stops the buyer mid-conversation.
// It is deliberately the stronger option — the promise to the person holding
// the listing is "nobody else can reach the seller about this".
func TestFreezeBlocksAnExistingThread(t *testing.T) {
	repo, _, svc := heldFixture(t, time.Now().Add(2*time.Hour))
	ctx := context.Background()

	repo = withThread(t, repo, "conv-1", "listing-1", "buyer-2", "seller-1")

	_, err := svc.SendMessage(ctx, "buyer-2", "conv-1", "je li još dostupno?", "", "", nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeListingReserved {
		t.Fatalf("err = %v, want listing_reserved", err)
	}
	if len(repo.createdMsgIDs) != 0 {
		t.Fatal("no message may be persisted when the write is refused")
	}
}

// TestFreezeDoesNotTouchTheSellerInTheirOwnThread: the seller answering the
// buyers they already had.
func TestFreezeDoesNotTouchTheSellerInTheirOwnThread(t *testing.T) {
	repo, _, svc := heldFixture(t, time.Now().Add(2*time.Hour))
	ctx := context.Background()
	repo = withThread(t, repo, "conv-1", "listing-1", "buyer-2", "seller-1")

	if _, err := svc.SendMessage(ctx, "seller-1", "conv-1", "prodano je u međuvremenu", "", "", nil); err != nil {
		t.Fatalf("the seller must keep writing: %v", err)
	}
	if len(repo.createdMsgIDs) != 1 {
		t.Fatal("the seller's message must be persisted")
	}
}

// TestFreezeEndsOnTheDeadlineWithNothingRunning is the property the whole design
// rests on: no sweeper, no event, no job — the row's meaning is its deadline and
// the deadline has passed.
func TestFreezeEndsOnTheDeadlineWithNothingRunning(t *testing.T) {
	// A hold that ended a second ago, still sitting in the projection because
	// nothing has cleaned it up and nothing needs to.
	_, _, svc := heldFixture(t, time.Now().Add(-time.Second))
	ctx := context.Background()
	if _, err := svc.CreateConversation(ctx, "listing-1", "buyer-2", "seller-1"); err != nil {
		t.Fatalf("a hold whose deadline passed freezes nothing: %v", err)
	}
}

// TestFreezeFailsOpen: a projection that cannot be read must not become a chat
// outage. A hold is a courtesy, not a payment.
func TestFreezeFailsOpen(t *testing.T) {
	repo, _, _, _, svc := newTestSvc()
	repo.holdsErr = errors.New("projection unavailable")
	if _, err := svc.CreateConversation(context.Background(), "listing-1", "buyer-2", "seller-1"); err != nil {
		t.Fatalf("the write must be allowed when the check cannot run: %v", err)
	}
}

// TestFreezeIgnoresAnUnheldListing: the ordinary case, and the one that must
// never regress.
func TestFreezeIgnoresAnUnheldListing(t *testing.T) {
	_, _, _, _, svc := newTestSvc()
	if _, err := svc.CreateConversation(context.Background(), "listing-1", "buyer-2", "seller-1"); err != nil {
		t.Fatalf("an unheld listing is open to everybody: %v", err)
	}
}

// ── the projection's own rules ─────────────────────────────────────────────

// TestReservationChangedProjectsOnlyRealHolds: `requested` writes nothing (an
// unanswered ask freezes nothing), `active` writes the row, and the three ways a
// hold can finish delete it.
func TestReservationChangedProjectsOnlyRealHolds(t *testing.T) {
	repo, _, _, _, svc := newTestSvc()
	ctx := context.Background()
	endsAt := time.Now().Add(48 * time.Hour)

	if err := svc.ReservationChanged(ctx, consumer.ReservationEvent{
		ListingID: "listing-1", ReservationID: "res-1", BuyerID: "buyer-1",
		SellerID: "seller-1", Status: "requested",
	}); err != nil {
		t.Fatalf("requested: %v", err)
	}
	if len(repo.holds) != 0 {
		t.Fatal("a request does not freeze a listing")
	}

	if err := svc.ReservationChanged(ctx, consumer.ReservationEvent{
		ListingID: "listing-1", ReservationID: "res-1", BuyerID: "buyer-1",
		SellerID: "seller-1", Status: "active", Days: 2, EndsAt: endsAt,
	}); err != nil {
		t.Fatalf("active: %v", err)
	}
	if got, held, _ := repo.ActiveHold(ctx, "listing-1"); !held || got != "buyer-1" {
		t.Fatalf("hold = %q held=%v, want buyer-1", got, held)
	}

	for _, status := range []string{"ended", "cancelled", "declined"} {
		if err := svc.ReservationChanged(ctx, consumer.ReservationEvent{
			ListingID: "listing-1", ReservationID: "res-1", BuyerID: "buyer-1",
			SellerID: "seller-1", Status: status, EndsAt: endsAt,
		}); err != nil {
			t.Fatalf("%s: %v", status, err)
		}
		if _, held, _ := repo.ActiveHold(ctx, "listing-1"); held {
			t.Fatalf("%s must drop the projection row", status)
		}
	}
}

// TestReservationWithoutADeadlineIsIgnored: a hold with no end would freeze a
// thread forever, which is the ONE outcome this projection must never produce.
func TestReservationWithoutADeadlineIsIgnored(t *testing.T) {
	repo, _, _, _, svc := newTestSvc()
	if err := svc.ReservationChanged(context.Background(), consumer.ReservationEvent{
		ListingID: "listing-1", ReservationID: "res-1", BuyerID: "buyer-1",
		SellerID: "seller-1", Status: "active",
	}); err != nil {
		t.Fatalf("active without a deadline: %v", err)
	}
	if len(repo.holds) != 0 {
		t.Fatal("a hold with no deadline must not be projected at all")
	}
}

// TestPruneKeepsTheGraceWindow: a row is still read for a while after it stops
// mattering, so pruning starts well past the deadline rather than at it.
func TestPruneKeepsTheGraceWindow(t *testing.T) {
	repo, _, _, _, svc := newTestSvc()
	ctx := context.Background()
	_ = repo.UpsertReservation(ctx, "listing-1", "res-1", "buyer-1", "seller-1", time.Now().Add(-time.Hour))
	_ = repo.UpsertReservation(ctx, "listing-2", "res-2", "buyer-2", "seller-1", time.Now().Add(-48*time.Hour))

	n, err := svc.PruneReservations(ctx, time.Now().Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if n != 1 {
		t.Fatalf("pruned %d rows, want only the one past the grace window", n)
	}
	if _, ok := repo.holds["listing-1"]; !ok {
		t.Fatal("a row inside the grace window must survive")
	}
}
