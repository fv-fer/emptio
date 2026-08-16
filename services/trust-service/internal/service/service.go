// Package service orchestrates scoring: persist the listing + category stats,
// run the pluggable scorer, store the result, and publish trust events.
package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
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

// MediaFetcher downloads an uploaded media's bytes for image-aware scoring.
// nil-safe: a nil fetcher (or a fetch failure) degrades to text-only
// suggestion instead of failing the request.
type MediaFetcher interface {
	Fetch(ctx context.Context, mediaID string) ([]byte, string, error)
}

// Service processes listing events and serves stored scores.
type Service struct {
	repo            Repository
	pub             Publisher
	scorer          scorer.Scorer
	media           MediaFetcher
	logger          *slog.Logger
	reportThreshold int
}

func New(repo Repository, pub Publisher, sc scorer.Scorer, media MediaFetcher, logger *slog.Logger, reportThreshold int) *Service {
	return &Service{repo: repo, pub: pub, scorer: sc, media: media, logger: logger, reportThreshold: reportThreshold}
}

// Process scores one listing event (created or updated). An update re-runs
// the full flow: the new price/title/images are scored against the stored
// category stats and the score row is overwritten. The score is committed
// before events are published; publish failures are logged, not fatal
// (outbox deferred deliberately).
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

// OnReport escalates a listing at each threshold crossing: the event fires
// once per REPORTS_THRESHOLD reports (5, 10, 15, ...), not on every report
// past the threshold. So 13 reports → 2 trust.flagged events (at 5 and 10);
// 15 reports → 3 (at 5, 10, 15). The count is computed by listings at
// publish time (option b — trust stays stateless w.r.t. reports). The
// existing stored score is carried over (or 0 on first-ever flag) and the
// report reason is appended.
func (s *Service) OnReport(ctx context.Context, r model.ListingReport) error {
	if s.reportThreshold <= 0 || r.ReportCount < s.reportThreshold {
		return nil
	}
	if r.ReportCount%s.reportThreshold != 0 {
		return nil
	}
	score, err := s.repo.GetScore(ctx, r.ListingID)
	if err != nil && !errors.Is(err, sharederrors.ErrNotFound) {
		return err
	}
	sc := 0
	reasons := []string{}
	if score != nil {
		sc = score.Score
		reasons = append(reasons, score.Reasons...)
	}
	reasons = append(reasons, fmt.Sprintf("%d user reports (%s)", r.ReportCount, r.Reason))
	if err := s.pub.PublishFlagged(ctx, model.TrustEvent{
		Type:      model.EventFlagged,
		ListingID: r.ListingID,
		Score:     sc,
		Reasons:   reasons,
		CreatedAt: time.Now().UTC(),
	}); err != nil {
		s.logger.Error("publish trust.flagged", "error", err, "listing_id", r.ListingID)
	}
	return nil
}

// Suggest runs the category-suggestion rules on the listing name (title)
// without touching the database (live suggestion during the create flow).
// When mediaID is set, the uploaded image is fetched and attached to the
// listing so an image-aware scorer can use it; a fetch failure degrades to
// name-only suggestion (logged, not fatal). Returns ("", 0) when no rule
// matches.
func (s *Service) Suggest(ctx context.Context, title, mediaID string) (string, float64, error) {
	l := model.Listing{Title: title}
	if mediaID != "" && s.media != nil {
		if data, ct, err := s.media.Fetch(ctx, mediaID); err == nil {
			l.ImageData = data
			l.ImageContentType = ct
			s.logger.Info("media fetched for suggestion", "media_id", mediaID, "bytes", len(data), "content_type", ct)
		} else {
			s.logger.Warn("media fetch failed, falling back to text-only suggestion", "media_id", mediaID, "error", err)
		}
	}
	cat, conf := s.scorer.Suggest(l)
	return cat, conf, nil
}
