package service

import (
	"context"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/idgen"
	"github.com/fv-fer/emptio/internal/pkg/listingstate"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

// Reserving a listing: a buyer asks the seller to hold it for 1, 2 or 3 days,
// the seller accepts, and a DEADLINE does the rest.
//
// The rules are all here rather than in the handler, and all of them are
// enforced on the server: the client's disabled buttons are a courtesy, and a
// POST that arrives anyway has to be refused for the same reason. The list, in
// the order somebody would hit it:
//
//	a seller      cannot reserve their own listing           → 400
//	anyone        cannot reserve a listing that is not active → 409, state named
//	a buyer       cannot ask twice while one ask is pending   → 409
//	the 11th ask  on one listing                              → 409
//	days          outside 1–3                                 → 400
//	accept/decline by anybody but the seller                  → 404, not 403
//	accept        while another hold is running               → 409
//
// The last one is worth its own sentence: a stranger gets 404 because somebody
// else's reservation id is not theirs to confirm, while the seller gets 409
// because the state of their own listing is theirs to know.

// ReservationOptions returns the hold lengths the API accepts (public: the day
// picker renders the server's answer instead of hard-coding its own list, which
// is what keeps "Besplatno" honest when the coin price arrives).
func (s *Service) ReservationOptions() []model.ReservationOption {
	return model.ReservationOptions
}

// RequestReservation is a buyer asking for a hold.
func (s *Service) RequestReservation(ctx context.Context, buyerID, listingID string, days int) (*model.Reservation, error) {
	if buyerID == "" {
		return nil, sharederrors.ErrInvalidInput("buyer required")
	}
	if !model.ValidReservationDays(days) {
		return nil, sharederrors.ErrInvalidInput("days must be 1, 2 or 3")
	}
	l, err := s.repo.GetByID(ctx, listingID)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, sharederrors.ErrNotFound
	}
	if l.SellerID == buyerID {
		return nil, sharederrors.ErrInvalidInput("ne možete rezervirati vlastiti oglas")
	}
	l.Derive(time.Now())
	// Only an active listing can be reserved, and the answer names the state it
	// is in: "rezervirati se može samo aktivan oglas" is a sentence the screen
	// can show, and a bare conflict is not.
	if l.State != model.StatusActive {
		return nil, stateConflict(l.State, "rezervirati se može samo aktivan oglas")
	}
	// The buyer's own outstanding ask, before the general count: "you already
	// asked" is the more useful of the two refusals.
	existing, err := s.repo.ReservationForBuyer(ctx, listingID, buyerID)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, sharederrors.ErrConflictMsg("već imate zahtjev za ovaj oglas")
	}
	pending, err := s.repo.CountPendingReservations(ctx, listingID)
	if err != nil {
		return nil, err
	}
	if pending >= model.MaxPendingReservations() {
		return nil, sharederrors.ErrConflictMsg(
			"prodavatelj trenutno ima previše zahtjeva za ovaj oglas; pokušajte kasnije")
	}
	now := time.Now().UTC()
	res := &model.Reservation{
		ID:          idgen.NewID(),
		ListingID:   listingID,
		SellerID:    l.SellerID,
		BuyerID:     buyerID,
		Days:        days,
		Status:      model.ReservationRequested,
		Source:      model.ReservationSourceRequest,
		RequestedAt: now,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	// The insert is where the two partial unique indexes live: "one pending ask
	// per buyer per listing" and "one hold per listing". Both were checked
	// above, and a 23505 here is the race that lost — reported as the conflict
	// it is rather than as a server error.
	if err := s.repo.CreateReservation(ctx, res); err != nil {
		return nil, err
	}
	s.publishReservation(ctx, res)
	s.logger.Info("reservation requested", "listing_id", listingID, "reservation_id", res.ID, "days", days)
	// The seller is asked. The letter carries the BUYER's id and not their name:
	// the notification service resolves it from its address book, which is how
	// "Ana traži rezervaciju" is sayable without this service calling
	// auth-service on a user-facing write.
	s.notifyReservationRequested(ctx, l, res)
	return res, nil
}

// ReservationState answers the listing page's reservation panel: the listing's
// derived state, when a running hold ends, whether the caller holds it, and the
// caller's own outstanding ask. It is viewer-aware, which is why its route sits
// behind OPTIONAL auth — the same reason ReportedBy has a route of its own, the
// listing page being a server component with no viewer token.
func (s *Service) ReservationState(ctx context.Context, viewerID, listingID string) (*model.ReservationState, error) {
	l, err := s.repo.GetByID(ctx, listingID)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, sharederrors.ErrNotFound
	}
	now := time.Now()
	l.Derive(now)
	out := &model.ReservationState{State: l.State}
	// A deadline in the past is not a hold (the derived state already agrees),
	// so the panel never shows "Rezervirano do <jučer>".
	if listingstate.Reserved(l.ReservedUntil, now) {
		out.ReservedUntil = l.ReservedUntil
	}
	active, err := s.repo.ActiveReservation(ctx, listingID)
	if err != nil {
		return nil, err
	}
	if active != nil && viewerID != "" && active.BuyerID == viewerID {
		out.Mine = true
	}
	if viewerID != "" {
		own, err := s.repo.ReservationForBuyer(ctx, listingID, viewerID)
		if err != nil {
			return nil, err
		}
		if own != nil {
			out.MyRequest = &model.ReservationRequest{
				ID: own.ID, Status: own.Status, Days: own.Days, EndsAt: own.EndsAt,
			}
		}
	}
	return out, nil
}

// ReservationInbox is the seller's read: the hold that is running and the
// requests waiting for an answer. Anybody else gets 404 — including a buyer
// looking at their own request through it, because this is the seller's list and
// the buyer already has their own row in ReservationState.
func (s *Service) ReservationInbox(ctx context.Context, sellerID, listingID string) (*model.ReservationInbox, error) {
	if _, err := s.owned(ctx, sellerID, listingID); err != nil {
		return nil, err
	}
	rows, err := s.repo.ListReservations(ctx, listingID)
	if err != nil {
		return nil, err
	}
	inbox := &model.ReservationInbox{Requests: []model.Reservation{}}
	for _, r := range rows {
		if r.Status == model.ReservationActive {
			held := r
			inbox.Active = &held
			continue
		}
		inbox.Requests = append(inbox.Requests, r)
	}
	return inbox, nil
}

// AcceptReservation is the seller saying yes. The clock starts HERE: the
// deadline is now + the days the buyer asked for, so a request that sat
// unanswered for a day and a half does not eat the hold.
//
// Everything else waited on this listing is declined in the same call — many
// requests, one hold — and both sides hear about it (the letters are published
// by the notification hooks at the end of this file's callers).
func (s *Service) AcceptReservation(ctx context.Context, sellerID, listingID, reservationID string) (*model.Reservation, error) {
	res, err := s.sellerReservation(ctx, sellerID, listingID, reservationID)
	if err != nil {
		return nil, err
	}
	if res.Status != model.ReservationRequested {
		return nil, sharederrors.ErrConflictMsg("zahtjev je već riješen")
	}
	// The listing is needed twice below: once for the guards inside the write,
	// and once for the letters, which carry its card.
	l, err := s.repo.GetByID(ctx, listingID)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, sharederrors.ErrNotFound
	}
	endsAt := time.Now().UTC().AddDate(0, 0, res.Days)
	// One statement: the row becomes active AND the listing carries the
	// deadline, or neither happens. The guard inside it re-checks that the
	// listing is still on offer, so an acceptance racing a sale cannot freeze an
	// ad nobody can buy, and the partial unique index refuses a second hold.
	activated, ok, err := s.repo.AcceptReservation(ctx, res.ID, endsAt, nil)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, sharederrors.ErrConflictMsg("oglas više nije dostupan ili je već rezerviran")
	}
	declined, err := s.repo.ClosePendingReservations(ctx, listingID, res.ID,
		model.ReservationDeclined, model.ReasonDeclined)
	if err != nil {
		// The hold IS running; failing to tidy the other requests must not turn
		// the seller's yes into an error. The unique index refuses a second hold
		// regardless, so the leftovers cannot become a hold of their own.
		s.logger.Error("auto-decline other requests", "listing_id", listingID, "error", err)
	}
	for i := range declined {
		s.publishReservation(ctx, &declined[i])
		// Everybody else is told no. It is the same sentence as an explicit
		// decline, because to the person reading it that is what it is.
		s.notifyReservationDeclined(ctx, l, &declined[i])
	}
	s.publishReservation(ctx, activated)
	s.notifyReservationAccepted(ctx, l, activated)
	// The listing itself changed (reserved_until), so the search document has to
	// follow: the badge on a card comes from that projection.
	s.republish(ctx, listingID)
	s.logger.Info("reservation accepted", "listing_id", listingID, "reservation_id", res.ID,
		"days", res.Days, "ends_at", endsAt.Format(time.RFC3339))
	return activated, nil
}

// DeclineReservation is the seller's "no" on one request. Nothing was frozen, so
// nothing has to be unfrozen: a request never set the listing's deadline.
func (s *Service) DeclineReservation(ctx context.Context, sellerID, listingID, reservationID string) (*model.Reservation, error) {
	res, err := s.sellerReservation(ctx, sellerID, listingID, reservationID)
	if err != nil {
		return nil, err
	}
	if res.Status != model.ReservationRequested {
		return nil, sharederrors.ErrConflictMsg("zahtjev je već riješen")
	}
	closed, ok, err := s.repo.CloseReservation(ctx, res.ID, model.ReservationDeclined,
		model.ReasonDeclined, []string{model.ReservationRequested}, false)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, sharederrors.ErrConflict
	}
	s.publishReservation(ctx, closed)
	// The buyer is told no. Silence for 48 hours would be worse than the news,
	// and the same letter covers the seller's explicit "no" and the automatic
	// one when somebody else was accepted first.
	if l, err := s.repo.GetByID(ctx, listingID); err != nil {
		s.logger.Error("listing for the decline letter", "listing_id", listingID, "error", err)
	} else if l != nil {
		s.notifyReservationDeclined(ctx, l, closed)
	}
	return closed, nil
}

// WithdrawReservation is the one DELETE on this resource, and it means three
// different things depending on who calls it:
//
//	the buyer   takes back an unanswered ask    → cancelled / withdrawn
//	the seller  refuses a pending ask outright  → declined  / declined
//	the seller  ends their own running hold     → cancelled / seller_cancelled
//
// Anybody else gets 404: the reservation exists, but not for them.
func (s *Service) WithdrawReservation(ctx context.Context, userID, listingID, reservationID string) (*model.Reservation, error) {
	res, err := s.repo.GetReservation(ctx, reservationID)
	if err != nil {
		return nil, err
	}
	if res == nil || res.ListingID != listingID {
		return nil, sharederrors.ErrNotFound
	}
	var (
		from      []string
		status    string
		reason    string
		wasActive bool
	)
	switch {
	case res.BuyerID == userID && res.Status == model.ReservationRequested:
		from, status, reason = []string{model.ReservationRequested}, model.ReservationCancelled, model.ReasonWithdrawn
	case res.SellerID == userID && res.Status == model.ReservationRequested:
		from, status, reason = []string{model.ReservationRequested}, model.ReservationDeclined, model.ReasonDeclined
	case res.SellerID == userID && res.Status == model.ReservationActive:
		from, status, reason = []string{model.ReservationActive}, model.ReservationCancelled, model.ReasonSellerCancelled
		wasActive = true
	default:
		return nil, sharederrors.ErrNotFound
	}
	closed, ok, err := s.repo.CloseReservation(ctx, res.ID, status, reason, from, wasActive)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, sharederrors.ErrConflictMsg("zahtjev je već riješen")
	}
	s.publishReservation(ctx, closed)
	if wasActive {
		// The listing is free again: the card has to stop saying "Rezervirano".
		// The savers are deliberately NOT told — only a hold that ran its full
		// length is the news they were waiting for, and a seller changing their
		// mind is not "it is available again".
		s.republish(ctx, listingID)
	}
	return closed, nil
}

// sellerReservation loads a reservation and checks the caller is the seller of
// the listing it belongs to. A wrong listing id, a wrong seller and a
// reservation that does not exist are all the same 404: confirming that somebody
// else's reservation id exists is already a leak.
func (s *Service) sellerReservation(ctx context.Context, sellerID, listingID, reservationID string) (*model.Reservation, error) {
	res, err := s.repo.GetReservation(ctx, reservationID)
	if err != nil {
		return nil, err
	}
	if res == nil || res.ListingID != listingID || res.SellerID != sellerID {
		return nil, sharederrors.ErrNotFound
	}
	return res, nil
}

// publishReservation emits the state change every other service reads: messaging
// freezes a listing's threads from it, and the search projection's badge ends on
// time without it. Publish-after-commit, failures logged — the deadline is the
// truth, and a lost event costs a grey card until the next one.
func (s *Service) publishReservation(ctx context.Context, res *model.Reservation) {
	evt := model.ListingReservationEvent{
		ListingID:     res.ListingID,
		ReservationID: res.ID,
		SellerID:      res.SellerID,
		BuyerID:       res.BuyerID,
		Status:        res.Status,
		Days:          res.Days,
		Reason:        res.Reason,
		At:            time.Now().UTC(),
	}
	if res.EndsAt != nil {
		evt.EndsAt = *res.EndsAt
	}
	if err := s.pub.PublishReservationChanged(ctx, evt); err != nil {
		s.logger.Error("publish listings.reservation_changed", "reservation_id", res.ID, "error", err)
	}
}

// endHold closes any live hold on a listing that is no longer on offer — sold,
// expired, paused, suspended or removed. It is called by the transitions that
// can do that, so the row agrees with the listing the moment it changes rather
// than at the next sweep, and the buyer waiting on that hold hears about it.
func (s *Service) endHold(ctx context.Context, listingID, reason string) {
	ended, err := s.repo.EndHoldsForListing(ctx, listingID, reason)
	if err != nil {
		s.logger.Error("end reservation holds", "listing_id", listingID, "error", err)
		return
	}
	for i := range ended {
		s.publishReservation(ctx, &ended[i])
	}
}

// republish re-reads a listing and emits it as an update, because something
// about it changed that the search document mirrors (the hold's deadline). The
// failure is logged rather than returned: the write it follows has already
// committed, and reporting a 500 for it would be a lie.
func (s *Service) republish(ctx context.Context, listingID string) {
	if _, err := s.reload(ctx, "updated", listingID); err != nil {
		s.logger.Error("republish listing", "listing_id", listingID, "error", err)
	}
}
