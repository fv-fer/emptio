package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/fv-fer/emptio/services/trust-service/internal/model"
	"github.com/fv-fer/emptio/services/trust-service/internal/vision"
)

// Suggest answers "which category is this?" for the create flow: the heuristic
// first, always, and vision only when it is configured and has a photo. Vision WINS
// only when confident and naming a leaf it was offered, and nothing blocks on the
// model — docs/flows/trust-and-media.md.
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

	// The cache keeps a photo away from the GPU twice: a row for (media, taxonomy
	// version) means the model ALREADY looked. One that says "heuristic" means it
	// had nothing to add, and asking again would burn GPU time to say the same thing.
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
		// The model named something that is not in the list it was given, and an
		// invented id must never reach a seller's listing. The check is repeated here
		// because THIS is the layer that knows the list.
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

// AcceptSuggestion counts an accepted suggestion — see metrics.accepted for what the
// ratio means. Deliberately silent about failures: a metric is never worth an error
// on a screen.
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

// cacheQuietly stores an answer; a failure only costs the next ask the same work. It
// is called ONLY where the model was actually asked, so a cached "heuristic" row
// means "the model looked and had nothing to add" — writing one while vision is off
// would freeze a title-less answer and hand it back after the seller typed a title.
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
