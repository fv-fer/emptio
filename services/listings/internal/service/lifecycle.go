package service

import (
	"context"
	"fmt"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

// Republish re-emits every live listing as a listings.updated event so the search
// index picks up coordinates the API has since re-resolved. A search document only
// changes when a listing is (re-)published, so this is what makes /map and geo filters
// agree with the listing endpoints after a pin change. Idempotent; returns how many
// listings were re-published.
//
// Unlike publish(), failures here are returned rather than logged: a one-shot tool
// must not report success after a partial run.
func (s *Service) Republish(ctx context.Context, batch int) (int, error) {
	if batch <= 0 {
		batch = defaultRepublishBatch
	}
	var afterCreated time.Time
	var afterID string
	total := 0
	for {
		page, err := s.repo.ListForReindex(ctx, afterCreated, afterID, batch)
		if err != nil {
			return total, err
		}
		if len(page) == 0 {
			return total, nil
		}
		for i := range page {
			if err := s.pub.PublishUpdated(ctx, toEvent("updated", page[i])); err != nil {
				return total, fmt.Errorf("publish listing %s: %w", page[i].ID, err)
			}
			total++
		}
		last := page[len(page)-1]
		afterCreated, afterID = last.CreatedAt, last.ID
	}
}

// Durations returns the duration tiers the API accepts (public: the sell page
// renders these instead of hard-coding its own list).
func (s *Service) Durations() []model.DurationOption {
	return model.DurationOptions
}

// SetStatus applies a seller's own state change (PATCH …/{id}/status): sold from active
// or paused, paused from active with days ∈ {1,3,7}, active from paused (an early
// return, handing back the unused days), and removed from anything except
// removed/suspended — final.
//
// `expired` and `suspended` are rejected with 400 for everyone: a deadline expires a
// listing, not a client, and suspension is a moderator's decision on its own route.
func (s *Service) SetStatus(ctx context.Context, userID, id, status string, days *int) (*model.Listing, error) {
	if !model.SellerStatuses[status] {
		if status == model.StatusExpired {
			return nil, sharederrors.ErrInvalidInput("status cannot be expired: the deadline expires a listing")
		}
		if status == model.StatusSuspended {
			return nil, sharederrors.ErrInvalidInput("status cannot be suspended: that is a moderation decision")
		}
		return nil, sharederrors.ErrInvalidInput("status must be active, sold, paused or removed")
	}
	l, err := s.owned(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	l.Derive(time.Now())
	if l.Status == model.StatusSuspended {
		return nil, sharederrors.ErrConflictMsg("oglas je na pregledu")
	}

	var applied bool
	switch status {
	case model.StatusSold:
		// A paused listing can be sold too (the seller came back and sold it
		// offline), which is why this asks "on offer OR paused" rather than just
		// onOffer.
		if !onOffer(l.State) && l.State != model.StatusPaused {
			return nil, stateConflict(l.State, "prodati se može samo aktivan oglas")
		}
		// The status route is the shortcut: it marks the listing sold without naming
		// a buyer ("sold to somebody else"). The full flow is POST /listings/{id}/sale.
		applied, err = s.repo.SetSold(ctx, id, "")
	case model.StatusPaused:
		if !onOffer(l.State) {
			return nil, stateConflict(l.State, "pauzirati se može samo aktivan oglas")
		}
		if days == nil {
			return nil, sharederrors.ErrInvalidInput("days is required when pausing (1, 3 or 7)")
		}
		if !model.ValidPauseDays(*days) {
			return nil, sharederrors.ErrInvalidInput("days must be 1, 3 or 7")
		}
		// Pausing a RESERVED listing is allowed, and it ends the hold: the buyer is
		// told (endHold below) rather than left holding a listing that is not on the
		// board. Refusing the pause would trap the seller in a hold they can no
		// longer honour.
		applied, err = s.repo.SetPaused(ctx, id, *days)
	case model.StatusActive:
		if l.State != model.StatusPaused {
			return nil, stateConflict(l.State, "vratiti se može samo pauziran oglas")
		}
		applied, err = s.repo.Resume(ctx, id)
	case model.StatusRemoved:
		if l.State == model.StatusRemoved {
			return nil, stateConflict(l.State, "oglas je već uklonjen")
		}
		// A SOLD listing is not the seller's to erase: its record is what the buyer
		// was asked to confirm, and deleting the ad right after somebody put their
		// name on it would make the confirmation meaningless. It leaves the board by
		// itself once the retention window passes.
		if l.State == model.StatusSold {
			return nil, sharederrors.ErrConflictMsg(
				"prodani oglas se uklanja automatski i ne može se ručno ukloniti")
		}
		// The monthly quota is checked before the write and recorded after it:
		// a refused or raced removal must never burn one of the five.
		if err := s.checkRemovalQuota(ctx, userID); err != nil {
			return nil, err
		}
		applied, err = s.repo.SetRemoved(ctx, id)
		if err == nil && applied {
			if rerr := s.repo.RecordRemoval(ctx, userID, id); rerr != nil {
				// The listing IS removed; failing the request now would be a lie.
				// The ledger is what protects the quota, so a write failure here
				// is worth an error log rather than a 500 on a completed action.
				s.logger.Error("record removal", "listing_id", id, "seller_id", userID, "error", rerr)
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if !applied {
		// The row moved between the read above and the write: exactly the race
		// the guarded single statement exists to lose safely.
		return nil, sharederrors.ErrConflict
	}
	// A listing that has left the board cannot be held: a hold on an ad nobody can
	// buy is not a hold. `paused` ends it too — the seller is away, and the buyer who
	// was holding it has to be told either way, which is what ending the row does.
	switch status {
	case model.StatusSold:
		s.endHold(ctx, id, model.ReasonSold)
	case model.StatusPaused, model.StatusRemoved:
		s.endHold(ctx, id, model.ReasonListingGone)
	}
	return s.reload(ctx, "status_changed", id)
}

// Renew publishes an expired listing again with a fresh duration — the listing's
// own tier unless the body asks for another one. Only an expired listing renews:
// `removed` is final (publish a new listing instead) and everything else is live.
func (s *Service) Renew(ctx context.Context, userID, id string, durationDays *int) (*model.Listing, error) {
	l, err := s.owned(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	l.Derive(time.Now())
	if l.State != model.StatusExpired {
		return nil, stateConflict(l.State, "ponovno se može objaviti samo istekao oglas")
	}
	duration := l.DurationDays
	if durationDays != nil {
		duration = *durationDays
	}
	if !model.ValidDuration(duration) {
		return nil, sharederrors.ErrInvalidInput("duration_days must be 30, 60, 90 or 0")
	}
	applied, err := s.repo.Renew(ctx, id, duration)
	if err != nil {
		return nil, err
	}
	if !applied {
		return nil, sharederrors.ErrConflict
	}
	return s.reload(ctx, "updated", id)
}

// Moderation is the moderator's side of the same state machine, on its own
// admin-only route: a suspend hides a listing and stops its clock, an approve
// restores exactly the days it had, a reject removes it for good.
func (s *Service) Moderate(ctx context.Context, id, action, reason string) (*model.Listing, error) {
	l, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, sharederrors.ErrNotFound
	}
	l.Derive(time.Now())

	var applied bool
	switch action {
	case "suspend":
		// A reserved listing IS on offer, so a moderator can suspend it — the
		// hold ends below, and the reserver is told rather than left holding an
		// ad under review.
		if !onOffer(l.State) {
			return nil, stateConflict(l.State, "suspending needs an active listing")
		}
		applied, err = s.repo.Suspend(ctx, id, reason)
	case "approve":
		if l.Status != model.StatusSuspended {
			return nil, stateConflict(l.State, "approving needs a suspended listing")
		}
		applied, err = s.repo.Approve(ctx, id)
	case "reject":
		if l.Status != model.StatusSuspended {
			return nil, stateConflict(l.State, "rejecting needs a suspended listing")
		}
		applied, err = s.repo.Reject(ctx, id, reason)
	default:
		return nil, sharederrors.ErrInvalidInput("action must be suspend, approve or reject")
	}
	if err != nil {
		return nil, err
	}
	if !applied {
		return nil, sharederrors.ErrConflict
	}
	s.logger.Info("listing moderation", "listing_id", id, "action", action, "reason", reason)
	if action == "suspend" || action == "reject" {
		// A moderator taking a listing down ends any hold on it — the listing is
		// no longer on offer, and the person holding it is waiting on something
		// that has left the board.
		s.endHold(ctx, id, model.ReasonListingGone)
	}
	return s.reload(ctx, "status_changed", id)
}

// SweepDue runs one sweeper pass: expire what is due, end the holidays that are over,
// retire the sold ads past retention and close the reservation rows each of those
// implies — then publish the change for every affected row. A lost publish costs
// tidiness, never correctness: the read paths already decide by deadline.
//
// `now` pins the reference instant so tests can sweep weeks into the future in
// microseconds; the zero value means "the database clock decides". The whole pass is
// guarded by a Postgres advisory lock, so a second replica skips its tick, not races.
func (s *Service) SweepDue(ctx context.Context, now time.Time) (expired, resumed int, err error) {
	release, ok, err := s.repo.TrySweepLock(ctx)
	if err != nil {
		return 0, 0, err
	}
	if !ok {
		return 0, 0, nil
	}
	defer release(ctx)

	var pinned *time.Time
	if !now.IsZero() {
		pinned = &now
	}
	expiredIDs, err := s.repo.ExpireDue(ctx, pinned, sweepBatch)
	if err != nil {
		return 0, 0, err
	}
	resumedIDs, err := s.repo.ResumeDue(ctx, pinned, sweepBatch)
	if err != nil {
		return 0, 0, err
	}
	// The third — and last — thing time does to a listing: a sold ad that has been
	// sold for a month is finished, so it leaves the working set (and the index) for
	// good. It is deliberate that this does NOT spend the seller's take-down quota.
	var retiredIDs []string
	if soldRetention > 0 {
		retiredIDs, err = s.repo.RemoveStaleSold(ctx, pinned, soldRetention, sweepBatch)
		if err != nil {
			return 0, 0, err
		}
		retiredCounter.Add(int64(len(retiredIDs)))
	}
	expired, resumed = len(expiredIDs), len(resumedIDs)
	expiredCounter.Add(int64(expired))
	resumedCounter.Add(int64(resumed))

	// The reservations, in this order: the holds whose deadline passed, the asks nobody
	// answered, then the rows whose listing has left the board — the last one AFTER the
	// expiry above, because a listing that just expired is what it looks for.
	//
	// None of this is what ENDS a hold: every reader compares ends_at against its own
	// clock. This makes the row agree, and publishes what the letters are built on.
	endedHolds, herr := s.repo.EndDueReservations(ctx, pinned, sweepBatch)
	if herr != nil {
		return expired, resumed, herr
	}
	expiredAsks, aerr := s.repo.ExpireDueRequests(ctx, pinned, model.ReservationRequestTTL, sweepBatch)
	if aerr != nil {
		return expired, resumed, aerr
	}
	orphans, oerr := s.repo.EndOrphanedReservations(ctx, pinned, sweepBatch)
	if oerr != nil {
		return expired, resumed, oerr
	}
	// The invariant net: reserved_until is set exactly while an `active` row exists.
	// Cheap and idempotent, so a half-finished write heals instead of leaving a card
	// badged "Rezervirano" for good.
	if n, cerr := s.repo.ClearStaleReservedUntil(ctx); cerr != nil {
		s.logger.Error("clear stale reserved_until", "error", cerr)
	} else if n > 0 {
		s.logger.Warn("cleared stale reserved_until", "listings", n)
	}
	for _, group := range [][]model.Reservation{endedHolds, expiredAsks, orphans} {
		for i := range group {
			s.publishReservation(ctx, &group[i])
		}
	}
	// The savers are told about ONE of those three groups, and only when the listing
	// really is back on the board: a hold that ended because the thing was sold is
	// not "available again". Published after the rows are closed and the listing's
	// deadline is cleared, so the payload describes the listing as it is now.
	s.notifySaversOfEndedHolds(ctx, endedHolds)
	if len(endedHolds) > 0 || len(expiredAsks) > 0 || len(orphans) > 0 {
		s.logger.Info("sweep reservations", "ended_holds", len(endedHolds),
			"expired_requests", len(expiredAsks), "orphaned", len(orphans))
	}

	if expired > 0 || resumed > 0 || len(retiredIDs) > 0 {
		s.logger.Info("sweep", "expired", expired, "resumed", resumed, "retired", len(retiredIDs))
	}
	// The listings a hold just ended on need re-projecting too: their own status
	// did not move (they are still active), only their reserved_until did — and
	// that is what the card's badge is drawn from.
	holdEndedIDs := make([]string, 0, len(endedHolds)+len(orphans))
	for _, group := range [][]model.Reservation{endedHolds, orphans} {
		for i := range group {
			holdEndedIDs = append(holdEndedIDs, group[i].ListingID)
		}
	}
	// Publish after commit, one event per row, failures logged (never fatal):
	// the index is a projection, and the truth is the deadline.
	for _, ids := range [][]string{expiredIDs, resumedIDs, retiredIDs, holdEndedIDs} {
		rows, lerr := s.repo.ListByIDs(ctx, ids)
		if lerr != nil {
			s.logger.Error("sweep re-read", "error", lerr, "rows", len(ids))
			continue
		}
		for i := range rows {
			s.publish(ctx, "status_changed", &rows[i])
		}
	}
	return expired, resumed, nil
}

// onOffer reports whether a listing is still on the board as far as its seller is
// concerned: `active` or `reserved` — a hold does not take the listing away from its
// seller, it only stops OTHER buyers writing. Every guard that used to ask "is this
// active?" asks this instead, because the derived state grew a third answer.
func onOffer(state string) bool {
	return state == model.StatusActive || state == model.StatusReserved
}

// stateConflict explains a transition the current state does not allow, naming
// the state so a client log says what actually happened.
func stateConflict(state, want string) error {
	return sharederrors.ErrConflictMsg("cannot change a " + state + " listing: " + want)
}
