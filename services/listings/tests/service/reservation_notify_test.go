package service_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/fv-fer/emptio/services/listings/internal/service"
)

// The letters: WHO is told WHAT, and — just as important — who is NOT.
//
// listings-service is the only place that knows both facts these letters need
// (that something happened to a hold, and who the people are), so all of them
// start here. Nothing in this file sends anything: each one is an event asking
// the notification service for a letter, published after the write committed.

func TestRequestingAHoldAsksTheSeller(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	res := newReservation(t, repo, pub, svc, "buyer-1", 2)
	_ = res

	if len(pub.notificationEvents) != 1 {
		t.Fatalf("requests = %+v, want one", pub.notificationEvents)
	}
	req := pub.notificationEvents[0]
	if req.Template != model.TemplateReservationRequested {
		t.Fatalf("template = %q", req.Template)
	}
	if req.UserID != "seller-1" {
		t.Fatalf("user_id = %q, want the SELLER — the buyer did the asking", req.UserID)
	}
	if req.To != "" {
		t.Fatal("an e-mail request carries no address: the notification service resolves it")
	}
	// The buyer's ID travels so the letter can name them; the letter never
	// prints an ID.
	if req.Data["subject_user_id"] != "buyer-1" {
		t.Fatalf("data = %+v", req.Data)
	}
	if req.Data["days"] != "2" || req.Data["listing_url"] != "https://emptio.test/listing/listing-1" {
		t.Fatalf("data = %+v", req.Data)
	}
	if req.DedupeKey == "" {
		t.Fatal("every letter needs a key that identifies the logical message, or a redelivery sends it twice")
	}
}

func TestAcceptingAnswersTheBuyer(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	res := newReservation(t, repo, pub, svc, "buyer-1", 2)
	pub.notificationEvents = nil

	activated, err := svc.AcceptReservation(context.Background(), "seller-1", "listing-1", res.ID)
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	if len(pub.notificationEvents) != 1 {
		t.Fatalf("requests = %+v, want one", pub.notificationEvents)
	}
	req := pub.notificationEvents[0]
	if req.Template != model.TemplateReservationAccepted || req.UserID != "buyer-1" {
		t.Fatalf("request = %+v", req)
	}
	// The deadline a person reads, formatted here: a letter never shows an ISO
	// timestamp (the UI-copy rule applies to letters too).
	want := letterDate(*activated.EndsAt)
	if req.Data["until"] != want {
		t.Fatalf("until = %q, want %q", req.Data["until"], want)
	}
	if req.Data["subject_user_id"] != "seller-1" {
		t.Fatalf("the buyer's letter names the SELLER: %+v", req.Data)
	}
}

// TestAcceptingTellsEverybodyElseNo: many requests, one hold — and the people
// who lost are told rather than left waiting.
func TestAcceptingTellsEverybodyElseNo(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	first := newReservation(t, repo, pub, svc, "buyer-1", 1)
	second := newReservation(t, repo, pub, svc, "buyer-2", 1)
	pub.notificationEvents = nil

	if _, err := svc.AcceptReservation(context.Background(), "seller-1", "listing-1", first.ID); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if len(pub.notificationEvents) != 2 {
		t.Fatalf("requests = %+v, want the yes and the no", pub.notificationEvents)
	}
	var sawAccepted, sawDeclined bool
	for _, req := range pub.notificationEvents {
		switch req.Template {
		case model.TemplateReservationAccepted:
			sawAccepted = req.UserID == "buyer-1"
		case model.TemplateReservationDeclined:
			sawDeclined = req.UserID == "buyer-2"
		}
	}
	if !sawAccepted || !sawDeclined {
		t.Fatalf("the accepted buyer and the declined buyer must each get one: %+v", pub.notificationEvents)
	}
	_ = second
}

// TestTheHolderIsNotToldItIsAvailable: the person who held the listing acted;
// the savers were waiting. It is exactly what the user asked for.
func TestTheHolderIsNotToldItIsAvailable(t *testing.T) {
	repo, pub, svc := savedFixture(t)
	ctx := context.Background()
	// Two savers: one is the person who will hold it, one is not.
	if err := svc.SaveListing(ctx, "buyer-1", "listing-1"); err != nil {
		t.Fatalf("save: %v", err)
	}
	repo.saved["buyer-9"] = map[string]time.Time{"listing-1": time.Now()}

	res := newReservation(t, repo, pub, svc, "buyer-1", 1)
	if _, err := svc.AcceptReservation(ctx, "seller-1", "listing-1", res.ID); err != nil {
		t.Fatalf("accept: %v", err)
	}
	pub.availableEvents = nil

	// The deadline passes.
	if _, _, err := svc.SweepDue(ctx, time.Now().Add(48*time.Hour)); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if len(pub.availableEvents) != 1 {
		t.Fatalf("batches = %+v, want one", pub.availableEvents)
	}
	evt := pub.availableEvents[0]
	if len(evt.UserIDs) != 1 || evt.UserIDs[0] != "buyer-9" {
		t.Fatalf("user_ids = %v, want only the saver who is not the holder", evt.UserIDs)
	}
	if evt.Title == "" || evt.ListingID != "listing-1" || evt.ReservationID != res.ID {
		t.Fatalf("event = %+v", evt)
	}
}

// TestASoldListingIsNeverCalledAvailable: a hold that ended because the thing
// was sold is not good news, and the letter would be a lie.
func TestASoldListingIsNeverCalledAvailable(t *testing.T) {
	repo, pub, svc := savedFixture(t)
	ctx := context.Background()
	if err := svc.SaveListing(ctx, "buyer-2", "listing-1"); err != nil {
		t.Fatalf("save: %v", err)
	}
	res := newReservation(t, repo, pub, svc, "buyer-1", 1)
	if _, err := svc.AcceptReservation(ctx, "seller-1", "listing-1", res.ID); err != nil {
		t.Fatalf("accept: %v", err)
	}
	// Sold while the hold ran: the row ends as `sold`, and the savers hear
	// nothing.
	repo.listing.Status = model.StatusSold
	pub.availableEvents = nil
	if _, _, err := svc.SweepDue(ctx, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if len(pub.availableEvents) != 0 {
		t.Fatalf("batches = %+v, want none for a sold listing", pub.availableEvents)
	}
}

// TestAnExpiredListingIsNeverCalledAvailable: same rule, and the one a saver
// would most easily be misled by — "available" pointing at an ad past its
// deadline.
func TestAnExpiredListingIsNeverCalledAvailable(t *testing.T) {
	repo, pub, svc := savedFixture(t)
	ctx := context.Background()
	if err := svc.SaveListing(ctx, "buyer-2", "listing-1"); err != nil {
		t.Fatalf("save: %v", err)
	}
	res := newReservation(t, repo, pub, svc, "buyer-1", 1)
	if _, err := svc.AcceptReservation(ctx, "seller-1", "listing-1", res.ID); err != nil {
		t.Fatalf("accept: %v", err)
	}
	pub.availableEvents = nil
	// Far enough in the future that the LISTING's own duration has run out too.
	if _, _, err := svc.SweepDue(ctx, time.Now().Add(40*24*time.Hour)); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if len(pub.availableEvents) != 0 {
		t.Fatalf("batches = %+v, want none for a listing that is no longer on the board", pub.availableEvents)
	}
}

// TestTheSaverBatchIsBounded: a popular listing must not turn one deadline into
// thousands of letters, and the cap is a constant rather than a discovery.
func TestTheSaverBatchIsBounded(t *testing.T) {
	repo, pub, svc := savedFixture(t)
	ctx := context.Background()
	// Saved through the service, so the account's own cap and the listing's
	// existence are exercised rather than bypassed.
	for i := 0; i < maxSavedNotifyProbe+10; i++ {
		if err := svc.SaveListing(ctx, fmt.Sprintf("saver-%d", i), "listing-1"); err != nil {
			t.Fatalf("save %d: %v", i, err)
		}
	}
	res := newReservation(t, repo, pub, svc, "buyer-1", 1)
	if _, err := svc.AcceptReservation(ctx, "seller-1", "listing-1", res.ID); err != nil {
		t.Fatalf("accept: %v", err)
	}
	pub.availableEvents = nil
	if _, _, err := svc.SweepDue(ctx, time.Now().Add(48*time.Hour)); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if len(pub.availableEvents) != 1 {
		t.Fatalf("batches = %+v", pub.availableEvents)
	}
	if got := len(pub.availableEvents[0].UserIDs); got > maxSavedNotifyProbe {
		t.Fatalf("user_ids = %d, want at most %d", got, maxSavedNotifyProbe)
	}
}

// maxSavedNotifyProbe mirrors the service's own bound.
const maxSavedNotifyProbe = 500

// letterDate is the letters' date format, reached through the exported helper
// so the test and the service cannot disagree about it.
func letterDate(at time.Time) string { return service.FormatDateHR(at) }
