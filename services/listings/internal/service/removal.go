package service

import (
	"context"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

// RemovalQuota returns how many take-downs the caller has left this month.
func (s *Service) RemovalQuota(ctx context.Context, sellerID string) (*model.RemovalQuota, error) {
	now := time.Now()
	windowStart := now.Add(-removalWindow)
	used, err := s.repo.CountRemovalsSince(ctx, sellerID, windowStart)
	if err != nil {
		return nil, err
	}
	remaining := removalQuota - used
	if remaining < 0 {
		remaining = 0
	}
	return &model.RemovalQuota{
		Limit: removalQuota, Used: used, Remaining: remaining,
		WindowDays: int(removalWindow.Hours() / 24),
		// The oldest removal in the window is the one that frees a slot.
		ResetsAt: now.Add(removalWindow),
	}, nil
}

// checkRemovalQuota refuses a take-down once the seller has used their five. The
// sentence names the alternative, because the rule exists to push sellers towards it.
func (s *Service) checkRemovalQuota(ctx context.Context, sellerID string) error {
	used, err := s.repo.CountRemovalsSince(ctx, sellerID, time.Now().Add(-removalWindow))
	if err != nil {
		return err
	}
	if used >= removalQuota {
		return sharederrors.ErrConflictMsg(
			"dosegnut je mjesečni limit od 5 uklanjanja. Označite oglas kao prodano ili pokušajte sljedeći mjesec.")
	}
	return nil
}
