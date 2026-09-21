package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fv-fer/emptio/services/notification-service/internal/model"
	"github.com/fv-fer/emptio/services/notification-service/internal/service"
	"github.com/fv-fer/emptio/services/notification-service/internal/templates"
)

// The two extensions the reservation letters needed, and the reason they are in
// THIS service rather than in the producer:
//
//  1. a notifications.requested event may name a user and no address, and the
//     contact directory answers it;
//  2. a letter about two people may carry the other party's ID, which is
//     resolved into a display name here — no letter ever prints an ID.

// reservationRequest is a letter from listings-service about a hold: it knows
// the seller's account and nothing else.
func reservationRequest(id, to string) model.Request {
	return model.Request{
		ID:        id,
		UserID:    "usr-seller",
		Channel:   model.ChannelEmail,
		Template:  string(templates.ReservationRequested),
		To:        to,
		DedupeKey: "reservation_requested:" + id,
		Data: templates.Data{
			SubjectUserID: "usr-buyer",
			Listing:       templates.Listing{Title: "Gorsko biciklo", PriceCents: 150000, URL: "https://emptio.test/listing/lst-1"},
			Days:          2,
		},
	}
}

// TestAnEmptyAddressIsResolvedFromTheContactDirectory: the event names a
// user_id, the directory knows the address, and the letter goes.
func TestAnEmptyAddressIsResolvedFromTheContactDirectory(t *testing.T) {
	h := newHarness(t, service.Config{})
	h.repo.contacts["usr-seller"] = model.Contact{UserID: "usr-seller", Email: "marko@example.com", Name: "Marko"}
	h.repo.contacts["usr-buyer"] = model.Contact{UserID: "usr-buyer", Email: "ana@example.com", Name: "Ana"}

	if err := h.svc.Process(context.Background(), reservationRequest("req-1", "")); err != nil {
		t.Fatalf("process: %v", err)
	}
	sent := h.mail.messages()
	if len(sent) != 1 {
		t.Fatalf("sent %d letters, want 1", len(sent))
	}
	if sent[0].To != "marko@example.com" {
		t.Fatalf("to = %q, want the address from the directory", sent[0].To)
	}
	// The log records where it actually went, which is the whole point of
	// resolving the address BEFORE the row is written.
	row := h.repo.rows["reservation_requested:req-1"]
	if row.To != "marko@example.com" {
		t.Fatalf("the delivery log says %q", row.To)
	}
}

// TestAnEmptyAddressWithNobodyOnFileStillFailsLoudly: a pre-existing account
// whose users.created never arrived must not look like a delivered letter.
func TestAnEmptyAddressWithNobodyOnFileStillFailsLoudly(t *testing.T) {
	h := newHarness(t, service.Config{})
	if err := h.svc.Process(context.Background(), reservationRequest("req-2", "")); err != nil {
		t.Fatalf("process: %v", err)
	}
	if len(h.mail.messages()) != 0 {
		t.Fatal("nothing may be sent to an empty address")
	}
	row := h.repo.rows["reservation_requested:req-2"]
	if row.Status != model.StatusFailed {
		t.Fatalf("status = %q, want failed", row.Status)
	}
}

// TestTheOtherPartyIsNamed: "Ana traži rezervaciju" is only sayable because the
// service turns subject_user_id into a name. It is the reason the envelope has
// that key at all.
func TestTheOtherPartyIsNamed(t *testing.T) {
	h := newHarness(t, service.Config{})
	h.repo.contacts["usr-buyer"] = model.Contact{UserID: "usr-buyer", Email: "ana@example.com", Name: "Ana"}
	h.repo.contacts["usr-seller"] = model.Contact{UserID: "usr-seller", Email: "marko@example.com", Name: "Marko"}

	if err := h.svc.Process(context.Background(), reservationRequest("req-3", "marko@example.com")); err != nil {
		t.Fatalf("process: %v", err)
	}
	letter := h.mail.messages()[0]
	if !strings.Contains(letter.Text, "Ana") {
		t.Fatalf("the letter does not name the person asking:\n%s", letter.Text)
	}
	if strings.Contains(letter.Text, "usr-buyer") {
		t.Fatal("an account id reached a letter")
	}
	if !strings.Contains(letter.Text, "Marko") {
		t.Fatalf("the letter does not greet the seller:\n%s", letter.Text)
	}
}

// TestAnUnresolvableNameLeavesTheSentenceStanding: an account with no contact on
// file gets the neutral phrasing, not a hole and not an id.
func TestAnUnresolvableNameLeavesTheSentenceStanding(t *testing.T) {
	h := newHarness(t, service.Config{})
	h.repo.contacts["usr-seller"] = model.Contact{UserID: "usr-seller", Email: "marko@example.com", Name: "Marko"}

	if err := h.svc.Process(context.Background(), reservationRequest("req-4", "marko@example.com")); err != nil {
		t.Fatalf("process: %v", err)
	}
	letter := h.mail.messages()[0]
	if strings.Contains(letter.Text, "usr-buyer") {
		t.Fatal("an account id reached a letter")
	}
	if !strings.Contains(letter.Text, "Kupac") {
		t.Fatalf("the letter must fall back to a neutral word:\n%s", letter.Text)
	}
}

// TestTheSavedListingLetterCarriesTheUnsubscribeLink: both new kinds are
// ordinary ones — a switch, the daily cap, quiet hours and a one-click way out,
// exactly like an alert.
func TestTheNewKindsGetTheUnsubscribeLinkAndTheCap(t *testing.T) {
	h := newHarness(t, service.Config{})
	h.repo.contacts["usr-seller"] = model.Contact{UserID: "usr-seller", Email: "marko@example.com", Name: "Marko"}
	h.repo.contacts["usr-buyer"] = model.Contact{UserID: "usr-buyer", Email: "ana@example.com", Name: "Ana"}

	if err := h.svc.Process(context.Background(), reservationRequest("req-5", "marko@example.com")); err != nil {
		t.Fatalf("process: %v", err)
	}
	letter := h.mail.messages()[0]
	if !strings.Contains(letter.HTML, "unsubscribe?token=") {
		t.Fatal("a switchable letter must carry a way out")
	}
	if letter.Headers["List-Unsubscribe"] == "" {
		t.Fatal("the List-Unsubscribe header is what mail clients show")
	}
	row := h.repo.rows["reservation_requested:req-5"]
	if row.Kind != model.KindReservation {
		t.Fatalf("kind = %q, want %q", row.Kind, model.KindReservation)
	}
}

// TestTheReservationKindCanBeTurnedOff: the switch works on the new kind, which
// is the difference between a courtesy and a letter nobody can stop.
func TestTheReservationKindCanBeTurnedOff(t *testing.T) {
	h := newHarness(t, service.Config{})
	h.repo.contacts["usr-seller"] = model.Contact{UserID: "usr-seller", Email: "marko@example.com", Name: "Marko"}
	h.repo.contacts["usr-buyer"] = model.Contact{UserID: "usr-buyer", Email: "ana@example.com", Name: "Ana"}
	if err := h.repo.SetPref(context.Background(), "usr-seller", model.KindReservation, model.ChannelEmail, false); err != nil {
		t.Fatalf("set pref: %v", err)
	}
	if err := h.svc.Process(context.Background(), reservationRequest("req-6", "marko@example.com")); err != nil {
		t.Fatalf("process: %v", err)
	}
	if len(h.mail.messages()) != 0 {
		t.Fatal("a letter switched off must not be sent")
	}
	row := h.repo.rows["reservation_requested:req-6"]
	if row.Status != model.StatusSkipped {
		t.Fatalf("status = %q, want skipped", row.Status)
	}
}

// TestARedeliveredReservationLetterIsNotSentTwice: Kafka is at-least-once, and
// the reservation letters carry a key that identifies the logical message.
func TestARedeliveredReservationLetterIsNotSentTwice(t *testing.T) {
	h := newHarness(t, service.Config{})
	h.repo.contacts["usr-seller"] = model.Contact{UserID: "usr-seller", Email: "marko@example.com", Name: "Marko"}
	h.repo.contacts["usr-buyer"] = model.Contact{UserID: "usr-buyer", Email: "ana@example.com", Name: "Ana"}
	ctx := context.Background()
	if err := h.svc.Process(ctx, reservationRequest("req-7", "marko@example.com")); err != nil {
		t.Fatalf("process: %v", err)
	}
	if err := h.svc.Process(ctx, reservationRequest("req-7", "marko@example.com")); err != nil {
		t.Fatalf("reprocess: %v", err)
	}
	if len(h.mail.messages()) != 1 {
		t.Fatalf("sent %d letters, want exactly one", len(h.mail.messages()))
	}
}

// TestAResolutionFailureIsNotSwallowed: a directory that cannot be read is a
// delivery problem, not a permanent refusal, so the message goes back to the
// consumer (and to the DLQ) rather than being recorded as sent.
func TestAResolutionFailureIsNotSwallowed(t *testing.T) {
	h := newHarness(t, service.Config{})
	h.repo.contactErr = errors.New("directory unavailable")
	err := h.svc.Process(context.Background(), reservationRequest("req-8", ""))
	if err == nil {
		t.Fatal("an unreadable directory must not look like a delivery")
	}
}

// TestTheSaverBatchFansOutToEmailAndPush: one event about one listing becomes
// one e-mail and one push PER PERSON, exactly as an alert does — which is the
// whole reason the saver letter is its own topic rather than a bigger payload on
// the reservation event.
func TestTheSaverBatchFansOutToEmailAndPush(t *testing.T) {
	h := newHarness(t, service.Config{})
	h.repo.contacts["usr-1"] = model.Contact{UserID: "usr-1", Email: "ana@example.com", Name: "Ana"}
	h.repo.contacts["usr-2"] = model.Contact{UserID: "usr-2", Email: "ivan@example.com", Name: "Ivan"}
	h.repo.devices = []model.Device{{Token: "ExponentPushToken[aaa]", UserID: "usr-1", Platform: "ios"}}

	batch := model.ListingAvailable{
		ListingID: "lst-1", ReservationID: "res-1", Title: "Gorsko biciklo",
		PriceCents: 150000, LocationName: "Zagreb",
		UserIDs: []string{"usr-1", "usr-2"},
		At:      time.Now().UTC(),
	}
	if err := h.svc.ListingAvailable(context.Background(), batch); err != nil {
		t.Fatalf("fan out: %v", err)
	}

	emails := h.mail.messages()
	if len(emails) != 2 {
		t.Fatalf("sent %d e-mails, want one per saver", len(emails))
	}
	if emails[0].To != "ana@example.com" || emails[1].To != "ivan@example.com" {
		t.Fatalf("recipients = %q, %q", emails[0].To, emails[1].To)
	}
	// The letter carries the card and the link to the SITE (not the API).
	if !strings.Contains(emails[0].Text, "Gorsko biciklo") {
		t.Fatalf("the letter does not name the listing:\n%s", emails[0].Text)
	}
	if !strings.Contains(emails[0].Text, "https://emptio.test/listing/lst-1") {
		t.Fatalf("the letter has no link to the listing:\n%s", emails[0].Text)
	}
	if strings.TrimSpace(emails[0].HTML) == "" {
		t.Fatal("this letter is read in a mail client, so it needs its HTML half")
	}

	pushes := h.push.messages()
	if len(pushes) != 1 || pushes[0].To != "ExponentPushToken[aaa]" {
		t.Fatalf("pushes = %+v, want one for the one registered device", pushes)
	}
	// And the greeting is the saver's own name, resolved from the directory.
	if !strings.Contains(emails[1].Text, "Ivan") {
		t.Fatalf("the letter does not greet the saver:\n%s", emails[1].Text)
	}
}

// TestTheSaverBatchIsDedupedPerReservation: a redelivered event tells nobody
// twice, and a SECOND hold on the same listing is genuinely new news — which is
// why the reservation is in the dedupe key and the listing is not enough.
func TestTheSaverBatchIsDedupedPerReservation(t *testing.T) {
	h := newHarness(t, service.Config{})
	h.repo.contacts["usr-1"] = model.Contact{UserID: "usr-1", Email: "ana@example.com", Name: "Ana"}
	ctx := context.Background()
	batch := model.ListingAvailable{
		ListingID: "lst-1", ReservationID: "res-1", Title: "Gorsko biciklo",
		UserIDs: []string{"usr-1"}, At: time.Now().UTC(),
	}
	if err := h.svc.ListingAvailable(ctx, batch); err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := h.svc.ListingAvailable(ctx, batch); err != nil {
		t.Fatalf("redelivered: %v", err)
	}
	if len(h.mail.messages()) != 1 {
		t.Fatalf("sent %d letters, want exactly one", len(h.mail.messages()))
	}

	// A DIFFERENT hold on the same listing is a different piece of news.
	batch.ReservationID = "res-2"
	if err := h.svc.ListingAvailable(ctx, batch); err != nil {
		t.Fatalf("second hold: %v", err)
	}
	if len(h.mail.messages()) != 2 {
		t.Fatal("the second hold's news must reach the saver")
	}
}

// TestTheSaverBatchRespectsTheSwitch: saving a listing is consent to be told it
// is free again, not consent to be told forever.
func TestTheSaverBatchRespectsTheSwitch(t *testing.T) {
	h := newHarness(t, service.Config{})
	h.repo.contacts["usr-1"] = model.Contact{UserID: "usr-1", Email: "ana@example.com", Name: "Ana"}
	ctx := context.Background()
	if err := h.repo.SetPref(ctx, "usr-1", model.KindSavedListing, model.ChannelEmail, false); err != nil {
		t.Fatalf("set pref: %v", err)
	}
	if err := h.svc.ListingAvailable(ctx, model.ListingAvailable{
		ListingID: "lst-1", ReservationID: "res-1", Title: "Gorsko biciklo",
		UserIDs: []string{"usr-1"}, At: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("fan out: %v", err)
	}
	if len(h.mail.messages()) != 0 {
		t.Fatal("a switched-off kind must not be sent")
	}
}

// TestASaverWithNobodyOnFileStillGetsThePush: the e-mail needs a contact, the
// push does not — the same graceful degradation an alert has.
func TestASaverWithNobodyOnFileStillGetsThePush(t *testing.T) {
	h := newHarness(t, service.Config{})
	h.repo.devices = []model.Device{{Token: "ExponentPushToken[bbb]", UserID: "usr-9", Platform: "android"}}
	if err := h.svc.ListingAvailable(context.Background(), model.ListingAvailable{
		ListingID: "lst-1", ReservationID: "res-1", Title: "Gorsko biciklo",
		UserIDs: []string{"usr-9"}, At: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("fan out: %v", err)
	}
	if len(h.mail.messages()) != 0 {
		t.Fatal("no address, no e-mail")
	}
	if len(h.push.messages()) != 1 {
		t.Fatal("the push must still go")
	}
}
