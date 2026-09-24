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
	"github.com/fv-fer/emptio/services/trust-service/internal/vision"
)

// Repository is the service's view of persistence.
type Repository interface {
	RecordListing(ctx context.Context, l model.Listing) error
	CategoryMedian(ctx context.Context, categoryID string) (int64, int, error)
	SellerHourlyCount(ctx context.Context, sellerID string) (int, error)
	UpsertScore(ctx context.Context, s model.Score) error
	GetScore(ctx context.Context, listingID string) (*model.Score, error)
	CacheSuggestion(ctx context.Context, c model.SuggestionCache, alternatives []model.Alternative) error
	CachedSuggestion(ctx context.Context, mediaID, version string) (*model.Suggestion, error)
	SuggestionSource(ctx context.Context, mediaID string) (string, error)
}

// Catalog supplies the leaf categories the model chooses from, with the version
// of the snapshot they came from (the cache key's second half).
type Catalog interface {
	Leaves(ctx context.Context) ([]vision.Category, string, error)
}

// Vision is the local model behind the second suggester. A nil Vision is the
// normal case: the feature is off and the title heuristic answers.
type Vision interface {
	Suggest(ctx context.Context, image []byte, contentType string, leaves []vision.Category) (vision.Result, error)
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
	// The vision half of category suggestion. All three are optional and
	// independent: without a URL there is no client, without a listing service
	// there are no categories to choose from, and in either case the heuristic
	// answers exactly as it did before this existed.
	vision         Vision
	catalog        Catalog
	minConfidence  float64
	visionObserver func(outcome string, seconds float64)
}

// Options are the suggestion-related settings, kept out of the constructor's
// parameter list because there are already five positional arguments and two
// more would be the kind of call nobody can read.
type Options struct {
	// ReportThreshold is the report count at which listings.reported escalates.
	ReportThreshold int
	// Vision is the model client (nil = off).
	Vision Vision
	// Catalog supplies the leaf categories (nil = vision cannot run).
	Catalog Catalog
	// MinConfidence is the bar a vision answer must clear to beat the heuristic.
	MinConfidence float64
	// Observe is called for every vision attempt ("ok", "timeout", "error",
	// "low_confidence", "cached") with how long it took — the metrics seam.
	Observe func(outcome string, seconds float64)
}

func New(repo Repository, pub Publisher, sc scorer.Scorer, media MediaFetcher, logger *slog.Logger, opts Options) *Service {
	if opts.MinConfidence <= 0 {
		opts.MinConfidence = 0.55
	}
	observe := opts.Observe
	if observe == nil {
		observe = func(string, float64) {}
	}
	return &Service{
		repo: repo, pub: pub, scorer: sc, media: media, logger: logger,
		reportThreshold: opts.ReportThreshold,
		vision:          opts.Vision, catalog: opts.Catalog,
		minConfidence: opts.MinConfidence, visionObserver: observe,
	}
}

// Process scores one listing event (created or updated). An update re-runs the
// full flow and overwrites the score row. The score is committed before events are
// published; publish failures are logged, not fatal (outbox deferred deliberately).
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
	// The event path is title-only: a listing event has no photo bytes, and fetching
	// them per listing would put object storage in the scoring path. The live suggest
	// endpoint is where vision runs, and its answers carry their own source.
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
		Source:            model.SourceHeuristic,
	}); err != nil {
		s.logger.Error("publish trust.category_suggested", "error", err, "listing_id", l.ID)
	}
	return nil
}

// GetScore returns the stored score for a listing.
func (s *Service) GetScore(ctx context.Context, listingID string) (*model.Score, error) {
	return s.repo.GetScore(ctx, listingID)
}

// OnReport escalates at each threshold crossing: one event per REPORTS_THRESHOLD
// reports (5, 10, 15, ...), so 13 reports give 2 and 15 give 3. The count arrives
// from listings at publish time, keeping trust stateless about reports; the stored
// score is carried over (0 on a first-ever flag) and the report reason appended.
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
