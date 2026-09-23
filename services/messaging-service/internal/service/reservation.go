package service

import (
	"context"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/messaging-service/internal/consumer"
)

// freezeRefusal reports the refusal for a caller who may not write about a
// listing under an accepted hold, or nil when they may. sellerID is the seller as
// THIS service knows it — from the conversation or from the opening request —
// because the seller is never frozen.
func (s *Service) freezeRefusal(ctx context.Context, listingID, userID, sellerID string) error {
	if listingID == "" {
		return nil
	}
	holder, held, err := s.repo.ActiveHold(ctx, listingID)
	if err != nil {
		// Fail open, loudly. The alternative — refusing every message whose
		// listing we cannot look up — turns a database hiccup into a chat
		// outage for the whole platform.
		s.logger.Error("reservation check failed, allowing the write",
			"error", err, "listing_id", listingID, "user_id", userID)
		return nil
	}
	if !held || holder == userID || sellerID == userID {
		return nil
	}
	return sharederrors.ErrListingReserved(freezeMessage)
}

// ReservationChanged applies one listings.reservation_changed event to the
// projection — the consumer's only entry point. `requested` is deliberately
// ignored: an unanswered ask freezes nothing.
func (s *Service) ReservationChanged(ctx context.Context, evt consumer.ReservationEvent) error {
	switch evt.Status {
	case "active":
		if evt.EndsAt.IsZero() {
			// A hold with no deadline would freeze the thread forever, which is
			// the one outcome this projection is designed never to produce.
			s.logger.Error("reservation event with no deadline, ignoring",
				"listing_id", evt.ListingID, "reservation_id", evt.ReservationID)
			return nil
		}
		if err := s.repo.UpsertReservation(ctx, evt.ListingID, evt.ReservationID, evt.BuyerID, evt.SellerID, evt.EndsAt); err != nil {
			return err
		}
		s.logger.Info("listing held", "listing_id", evt.ListingID,
			"ends_at", evt.EndsAt.Format(time.RFC3339))
	case "ended", "cancelled", "declined":
		if _, err := s.repo.DeleteReservation(ctx, evt.ListingID); err != nil {
			return err
		}
	default:
		// `requested`: nothing to project.
	}
	return nil
}

// PruneReservations drops projection rows whose deadline is long past; the grace
// window is justified in repository.PruneExpiredReservations.
func (s *Service) PruneReservations(ctx context.Context, olderThan time.Time) (int, error) {
	return s.repo.PruneExpiredReservations(ctx, olderThan)
}
