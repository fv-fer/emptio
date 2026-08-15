// Package service orchestrates scoring: persist the listing + category stats,
// run the pluggable scorer, store the result, and publish trust events.
package service

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/fv-fer/emptio/services/trust-service/internal/model"
	"github.com/fv-fer/emptio/services/trust-service/internal/scorer"
)

// Repository is the service's view of persistence.
type Repository interface {
	RecordListing(ctx context.Context, l model.Listing) error
	CategoryMedian(ctx context.Context, categoryID string) (int64, int, error)
	SellerHourlyCount(ctx context.Context, sellerID string) (int, error)
	UpsertScore(ctx context.Context, s model.Score) error
	GetScore(ctx context.Context, listingID string) (*model.Score, error)
}

// Publisher is the service's view of the event bus.
type Publisher interface {
	PublishFlagged(ctx context.Context, evt model.TrustEvent) error
	PublishCategorySuggested(ctx context.Context, evt model.TrustEvent) error
}

// Service processes listing events and serves stored scores.
type Service struct {
	repo   Repository
	pub    Publisher
	scorer scorer.Scorer
	logger *slog.Logger
}

func New(repo Repository, pub Publisher, sc scorer.Scorer, logger *slog.Logger) *Service {
	return &Service{repo: repo, pub: pub, scorer: sc, logger: logger}
}

// Process scores one listings.created event. The score is committed before
// events are published; publish failures are logged, not fatal (outbox
// deferred deliberately).
func (s *Service) Process(ctx context.Context, l model.Listing) error {
	if err := s.repo.RecordListing(ctx, l); err != nil {
		return fmt.Errorf("record listing: %w", err)
	}
	median, samples, err := s.repo.CategoryMedian(ctx, l.CategoryID)
	if err != nil {
		return fmt.Errorf("category median: %w", err)
	}
	hourly, err := s.repo.SellerHourlyCount(ctx, l.SellerID)
	if err != nil {
		return fmt.Errorf("seller hourly count: %w", err)
	}

	result := s.scorer.Score(l, scorer.Stats{
		MedianPriceCents: median,
		SampleCount:      samples,
		SellerHourly:     hourly,
	})
	suggested, confidence := s.scorer.Suggest(l)

	now := time.Now().UTC()
	if err := s.repo.UpsertScore(ctx, model.Score{
		ListingID:         l.ID,
		Score:             result.Score,
		Reasons:           result.Reasons,
		SuggestedCategory: suggested,
		Confidence:        confidence,
		CreatedAt:         now,
	}); err != nil {
		return fmt.Errorf("upsert score: %w", err)
	}

	if result.Score >= model.FlagThreshold {
		if err := s.pub.PublishFlagged(ctx, model.TrustEvent{
			Type:      model.EventFlagged,
			ListingID: l.ID,
			Score:     result.Score,
			Reasons:   result.Reasons,
			CreatedAt: now,
		}); err != nil {
			s.logger.Error("publish trust.flagged", "error", err, "listing_id", l.ID)
		}
	}
	if err := s.pub.PublishCategorySuggested(ctx, model.TrustEvent{
		Type:              model.EventCategorySuggested,
		ListingID:         l.ID,
		SuggestedCategory: suggested,
		Confidence:        confidence,
		CreatedAt:         now,
	}); err != nil {
		s.logger.Error("publish trust.category_suggested", "error", err, "listing_id", l.ID)
	}
	return nil
}

// GetScore returns the stored score for a listing.
func (s *Service) GetScore(ctx context.Context, listingID string) (*model.Score, error) {
	return s.repo.GetScore(ctx, listingID)
}

// Suggest runs the category-suggestion rules on the given title/description
// without touching the database (live suggestion during the create flow).
// Returns ("", 0) when no rule matches.
func (s *Service) Suggest(ctx context.Context, title, description string) (string, float64, error) {
	cat, conf := s.scorer.Suggest(model.Listing{Title: title, Description: description})
	return cat, conf, nil
}
