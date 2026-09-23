package service

import (
	"context"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

// View records that a user viewed a listing. The unique view is persisted in the
// listings DB (at most once per person) and the user.viewed event is always
// published: search-service keeps its recency and recommendation profile on every
// event while deduplicating its own counter.
func (s *Service) View(ctx context.Context, userID, listingID string) error {
	l, err := s.repo.GetByID(ctx, listingID)
	if err != nil {
		return err
	}
	if l == nil {
		return sharederrors.ErrNotFound
	}
	if _, err := s.repo.RecordView(ctx, listingID, userID); err != nil {
		return err
	}
	if err := s.pub.PublishViewed(ctx, model.UserViewedEvent{
		UserID:     userID,
		ListingID:  listingID,
		CategoryID: l.CategoryID,
		LocationID: l.LocationID,
		ViewedAt:   time.Now().UTC(),
		Attributes: l.Attributes,
	}); err != nil {
		s.logger.Error("publish user viewed", "listing_id", listingID, "user_id", userID, "error", err)
	}
	return nil
}
