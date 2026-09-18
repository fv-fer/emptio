// Package service orchestrates scoring: persist the listing + category stats,
// run the pluggable scorer, store the result, and publish trust events.
package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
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
	// there are no categories to choose from, and in both cases the heuristic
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
	// The event consumer path is title-only (a listing event has no photo
	// bytes and fetching them per listing would put object storage in the
	// scoring path), so this is the heuristic answer. The live suggest endpoint
	// is where vision runs, and its answers carry their own source.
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

// Suggest answers "which category is this?" for the create flow.
//
// Two suggesters run, in this order and with this rule:
//
//	heuristic := scorer.Suggest(title)        always, ~0 ms, matches keywords
//	vision    := the model on the photo       only when configured and there is
//	                                          a photo to look at
//
// Vision WINS only when it is confident (VISION_MIN_CONFIDENCE) and names a
// category that exists in the taxonomy it was given. A keyword hit with high
// confidence ("iphone 13") beats a low-confidence guess from a blurry photo,
// and a model that invents an id is discarded rather than trusted.
//
// Nothing here blocks on the model: a timeout, a 503 from a busy GPU or an
// unreachable machine all fall back to the heuristic answer, which is what the
// product did before vision existed.
func (s *Service) Suggest(ctx context.Context, title, mediaID string) (model.Suggestion, error) {
	heuristicCategory, heuristicConfidence := s.scorer.Suggest(model.Listing{Title: title})
	answer := model.Suggestion{
		CategoryID: heuristicCategory,
		Confidence: heuristicConfidence,
		Source:     model.SourceHeuristic,
	}
	if s.vision == nil || s.catalog == nil || mediaID == "" {
		return answer, nil
	}

	leaves, version, err := s.catalog.Leaves(ctx)
	if err != nil {
		s.logger.Warn("vision: no leaf categories, using the heuristic", "error", err)
		return answer, nil
	}
	answer.ID = mediaID

	// The cache is why two photos of the same item, or reopening the wizard,
	// cost nothing: a row for (media, taxonomy version) means the model has
	// ALREADY looked at this photo. A cached vision answer is returned as it
	// was; a cached row that says "heuristic" means the model had nothing to
	// add, and asking it again would burn GPU time to say the same thing.
	if cached, err := s.repo.CachedSuggestion(ctx, mediaID, version); err == nil && cached != nil {
		s.visionObserver("cached", 0)
		if cached.Source == model.SourceVision && cached.Confidence >= s.minConfidence &&
			hasLeaf(leaves, cached.CategoryID) {
			s.logger.Info("category suggestion from cache", "media_id", mediaID,
				"category_id", cached.CategoryID, "confidence", cached.Confidence)
			return withPath(*cached, leaves), nil
		}
		return answer, nil
	} else if err != nil {
		s.logger.Warn("vision: suggestion cache read failed, asking the model", "error", err)
	}

	if s.media == nil {
		return answer, nil
	}
	img, contentType, err := s.media.Fetch(ctx, mediaID)
	if err != nil {
		// The photo is not in object storage yet (or the fetcher is
		// misconfigured): the heuristic answer is still a real answer.
		s.logger.Warn("vision: media fetch failed, using the heuristic", "media_id", mediaID, "error", err)
		return answer, nil
	}

	started := time.Now()
	result, err := s.vision.Suggest(ctx, img, contentType, leaves)
	elapsed := time.Since(started).Seconds()
	switch {
	case err != nil:
		outcome := "error"
		if errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "deadline exceeded") ||
			strings.Contains(err.Error(), "Client.Timeout") {
			outcome = "timeout"
		}
		s.visionObserver(outcome, elapsed)
		s.logger.Warn("vision: suggest failed, using the heuristic",
			"media_id", mediaID, "bytes", len(img), "seconds", elapsed, "error", err)
		return answer, nil
	case result.CategoryID == "":
		// A legitimate answer: "I have no idea", which is not an error.
		s.visionObserver("no_answer", elapsed)
		s.cacheQuietly(ctx, mediaID, version, model.Suggestion{Source: model.SourceHeuristic}, nil)
		return answer, nil
	case result.Confidence < s.minConfidence:
		// A wrong suggestion is worse than none: accepting it is one click.
		s.visionObserver("low_confidence", elapsed)
		s.logger.Info("vision: suggestion below the bar, using the heuristic",
			"media_id", mediaID, "category_id", result.CategoryID,
			"confidence", result.Confidence, "min", s.minConfidence)
		s.cacheQuietly(ctx, mediaID, version, model.Suggestion{Source: model.SourceHeuristic}, nil)
		return answer, nil
	case !hasLeaf(leaves, result.CategoryID):
		// The model named something that is not in the list it was given. The
		// client discards this too; the check is repeated here because THIS is
		// the layer that knows the list, and an invented id must never reach a
		// seller's listing.
		s.visionObserver("unknown_category", elapsed)
		s.logger.Warn("vision: answer is not one of the categories sent, using the heuristic",
			"media_id", mediaID, "category_id", result.CategoryID, "leaves", len(leaves))
		s.cacheQuietly(ctx, mediaID, version, model.Suggestion{Source: model.SourceHeuristic}, nil)
		return answer, nil
	}

	s.visionObserver("ok", elapsed)
	visionAnswer := model.Suggestion{
		ID:         mediaID,
		CategoryID: result.CategoryID,
		Confidence: result.Confidence,
		Source:     model.SourceVision,
		Model:      result.Model,
	}
	for _, a := range result.Alternatives {
		visionAnswer.Alternatives = append(visionAnswer.Alternatives, model.Alternative{ID: a.ID, Score: a.Score})
	}
	s.logger.Info("category suggestion from vision", "media_id", mediaID,
		"category_id", result.CategoryID, "confidence", result.Confidence,
		"model", result.Model, "seconds", elapsed)
	s.cacheQuietly(ctx, mediaID, version, visionAnswer, visionAnswer.Alternatives)
	return withPath(visionAnswer, leaves), nil
}

// AcceptSuggestion counts an accepted suggestion — the only honest measure of
// whether the model helps. It is deliberately silent about failures: a metric
// is never worth an error on a screen.
func (s *Service) AcceptSuggestion(ctx context.Context, mediaID string) {
	source, err := s.repo.SuggestionSource(ctx, mediaID)
	if err != nil {
		s.logger.Warn("accepted suggestion: source lookup failed", "media_id", mediaID, "error", err)
		return
	}
	if source == "" {
		source = "unknown"
	}
	s.visionObserver("accepted:"+source, 0)
}

// cacheQuietly stores an answer; a failure only costs the next ask the same
// work again.
//
// It is called ONLY on paths where the model was actually asked. The cache
// exists to keep a photo away from the GPU twice, so a row saying "heuristic"
// must mean "the model looked and had nothing to add" — writing one when vision
// is off would freeze a title-less answer and hand it back after the seller has
// typed a perfectly good title.
func (s *Service) cacheQuietly(ctx context.Context, mediaID, version string, answer model.Suggestion, alternatives []model.Alternative) {
	if version == "" || mediaID == "" {
		return
	}
	if err := s.repo.CacheSuggestion(ctx, model.SuggestionCache{
		MediaID:         mediaID,
		TaxonomyVersion: version,
		CategoryID:      answer.CategoryID,
		Confidence:      answer.Confidence,
		Source:          answer.Source,
		Model:           answer.Model,
	}, alternatives); err != nil {
		s.logger.Warn("cache suggestion", "media_id", mediaID, "error", err)
	}
}

// hasLeaf reports whether an id is one of the leaves the model was given: an
// answer outside that list is not a category, it is a hallucination.
func hasLeaf(leaves []vision.Category, id string) bool {
	for _, c := range leaves {
		if c.ID == id {
			return true
		}
	}
	return false
}

// withPath fills the human path of the chosen category ("Sport, hobi i slobodno
// vrijeme > Bicikli") so the UI can show where the suggestion lands without
// asking the taxonomy again.
func withPath(s model.Suggestion, leaves []vision.Category) model.Suggestion {
	for _, c := range leaves {
		if c.ID == s.CategoryID {
			s.Path = c.Path
			break
		}
	}
	return s
}
