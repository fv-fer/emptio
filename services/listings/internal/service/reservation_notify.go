package service

import (
	"context"
	"fmt"
	"time"

	"github.com/fv-fer/emptio/internal/pkg/idgen"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

// The letters a reservation produces.
//
// listings-service is the only place that knows BOTH facts these letters need —
// that something happened to a hold, and who the people are — so all of them
// start here, and none of them is a synchronous call to the notification
// service: each one is a `notifications.requested` event (the pattern
// auth-service already uses for its own letters), published after the write
// commits and never able to fail it.
//
// The four letters, and who gets them:
//
//	reservation_requested   → the seller, when a buyer asks
//	reservation_accepted    → the buyer,  when the seller says yes
//	reservation_declined    → the buyer,  when the answer is no (or somebody
//	                          else was accepted first)
//	listing_available       → every SAVER, when a hold ends and the listing is
//	                          back on the board — the one letter in the product
//	                          somebody asked for by pressing a heart
//
// The last one is a BATCH and rides its own topic (see publishListingAvailable),
// because "the thing you saved is free again" is a different statement to a
// different audience than "this reservation changed".

// notify publishes one notifications.requested event.
//
// `to` is deliberately left empty for e-mail: the notification service resolves
// the address from its own contact directory, which is the whole reason a
// producer that knows an account and not an address can send a letter at all.
// The alternative — every service keeping a copy of people's addresses — is
// worse in every way.
func (s *Service) notify(ctx context.Context, req model.NotificationRequest) {
	req.At = time.Now().UTC()
	if err := s.pub.PublishNotificationRequested(ctx, req); err != nil {
		// Publish-after-commit, failures logged: a lost letter is a person who
		// does not hear about a hold, which the interface still shows them.
		s.logger.Error("publish notifications.requested", "template", req.Template,
			"user_id", req.UserID, "error", err)
	}
}

// notifyReservationRequested tells the seller somebody wants their listing held.
func (s *Service) notifyReservationRequested(ctx context.Context, l *model.Listing, res *model.Reservation) {
	// The request carries the BUYER's id and not their name: the notification
	// service resolves it into a display name from its address book, which is
	// how "Ana traži rezervaciju" can be said at all without this service
	// calling auth-service on a user-facing write.
	s.notify(ctx, model.NotificationRequest{
		ID:       idgen.NewID(),
		UserID:   res.SellerID,
		Template: model.TemplateReservationRequested,
		Data:     s.reservationData(l, res),
		// The key identifies the LOGICAL message, so a redelivered event is
		// harmless: one request, one letter.
		DedupeKey: "reservation_requested:" + res.ID,
	})
}

// notifyReservationAccepted tells the buyer the hold is theirs, until when.
func (s *Service) notifyReservationAccepted(ctx context.Context, l *model.Listing, res *model.Reservation) {
	s.notify(ctx, model.NotificationRequest{
		ID:        idgen.NewID(),
		UserID:    res.BuyerID,
		Template:  model.TemplateReservationAccepted,
		Data:      s.reservationData(l, res),
		DedupeKey: "reservation_accepted:" + res.ID,
	})
}

// notifyReservationDeclined is the "no" — the seller's, or the automatic one
// when another request on the same listing was accepted first. Both are the same
// sentence to the person reading it.
func (s *Service) notifyReservationDeclined(ctx context.Context, l *model.Listing, res *model.Reservation) {
	s.notify(ctx, model.NotificationRequest{
		ID:        idgen.NewID(),
		UserID:    res.BuyerID,
		Template:  model.TemplateReservationDeclined,
		Data:      s.reservationData(l, res),
		DedupeKey: "reservation_declined:" + res.ID,
	})
}

// reservationData is the letter's own fields: the card, the length asked for,
// and the deadline a person can read.
func (s *Service) reservationData(l *model.Listing, res *model.Reservation) map[string]string {
	data := map[string]string{
		"subject_user_id": subjectUserID(res),
		"listing_title":   l.Title,
		"price_cents":     fmt.Sprintf("%d", l.PriceCents),
		"location_name":   l.Location,
		"listing_url":     s.listingURL(l.ID),
		"days":            fmt.Sprintf("%d", res.Days),
	}
	if len(l.ImageURLs) > 0 {
		data["image_url"] = l.ImageURLs[0]
	}
	if res.EndsAt != nil {
		// Formatted HERE and not in the letter: the templates are text files,
		// and "3. 3. 2026." is a sentence in them rather than a number three
		// layers of code each format slightly differently.
		data["until"] = FormatDateHR(*res.EndsAt)
	}
	return data
}

// subjectUserID is the OTHER party: the buyer in the seller's letter, the seller
// in the buyer's.
func subjectUserID(res *model.Reservation) string {
	switch res.Status {
	case model.ReservationRequested:
		return res.BuyerID
	default:
		return res.SellerID
	}
}

// FormatDateHR renders a deadline the Croatian way: "3. 3. 2026.".
//
// It exists because a letter is read by a person: an ISO timestamp in an inbox
// is the same mistake as a truncated id on a screen, and this service is where
// the deadline is known. The time is deliberately NOT included — "do 3. 3. 2026."
// is the promise a seller makes, and the hour a hold ends at is a detail the
// interface shows and a letter does not need.
func FormatDateHR(t time.Time) string {
	t = t.UTC()
	return fmt.Sprintf("%d. %d. %d.", t.Day(), int(t.Month()), t.Year())
}

// ── the savers ─────────────────────────────────────────────────────────────

// maxSavedNotify bounds how many savers one ended hold tells. A listing saved by
// thousands of people would otherwise turn one deadline into thousands of
// letters; the cap is one constant, and hitting it is logged rather than
// silent.
const maxSavedNotify = 500

// notifySavers tells everybody who saved a listing that its hold has ended and
// it is free again.
//
// It is a BATCH on its own topic (`listing_available`) rather than one
// notifications.requested per saver, because it is one fact about one listing
// delivered to a list of people: the notification service then fans it out
// exactly as it fans out an alert — one e-mail to the contact on file, one push
// per registered device — and this service does not have to know how many
// devices anybody has.
//
// Two rules, both from the plan:
//
//   - only a hold that ran its FULL length is good news. A hold that ended
//     because the listing sold, expired or was taken down is not "available
//     again", and mailing that would be a lie;
//   - only when the listing really is back on the board as `active`.
func (s *Service) notifySavers(ctx context.Context, l *model.Listing, res *model.Reservation) {
	l.Derive(time.Now())
	if l.State != model.StatusActive {
		return
	}
	userIDs, err := s.repo.SavedUserIDs(ctx, l.ID, maxSavedNotify, res.BuyerID)
	if err != nil {
		s.logger.Error("savers of a listing", "listing_id", l.ID, "error", err)
		return
	}
	if len(userIDs) == 0 {
		return
	}
	evt := model.ListingAvailableEvent{
		ListingID:     l.ID,
		ReservationID: res.ID,
		Title:         l.Title,
		PriceCents:    l.PriceCents,
		LocationName:  l.Location,
		UserIDs:       userIDs,
		At:            time.Now().UTC(),
	}
	if len(l.ImageURLs) > 0 {
		evt.ImageURL = l.ImageURLs[0]
	}
	if res.EndsAt != nil {
		evt.EndsAt = *res.EndsAt
	}
	if err := s.pub.PublishListingAvailable(ctx, evt); err != nil {
		s.logger.Error("publish listing_available", "listing_id", l.ID, "error", err)
	}
}

// notifySaversOfEndedHolds is the sweeper's half of the fan-out: for every hold
// that just ran its FULL length, tell the people who saved the listing.
//
// It re-reads each listing for two reasons: the letter carries its card, and the
// one question that matters — is it really back on the board? — is answered by
// the row as it stands NOW, not as it stood when the hold was accepted.
func (s *Service) notifySaversOfEndedHolds(ctx context.Context, ended []model.Reservation) {
	for i := range ended {
		res := &ended[i]
		if res.Reason != model.ReasonExpired {
			// Sold, withdrawn, cancelled or listing_gone: none of those is good
			// news, and "it is available again" about a sold listing is a lie.
			continue
		}
		l, err := s.repo.GetByID(ctx, res.ListingID)
		if err != nil {
			s.logger.Error("listing for the availability letter", "listing_id", res.ListingID, "error", err)
			continue
		}
		if l == nil {
			continue
		}
		s.notifySavers(ctx, l, res)
	}
}
