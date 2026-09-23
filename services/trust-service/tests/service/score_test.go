package service_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/trust-service/internal/model"
	"github.com/fv-fer/emptio/services/trust-service/internal/scorer"
	"github.com/fv-fer/emptio/services/trust-service/internal/service"
)

type mockRepo struct {
	recorded  []model.Listing
	median    int64
	samples   int
	hourly    int
	scores    []model.Score
	scoreByID map[string]*model.Score
	recordErr error
	medianErr error
	// The suggestion cache: recorded writes, and one optional canned answer.
	cached           []model.SuggestionCache
	cachedSuggestion *model.Suggestion
	hourlyErr        error
	upsertErr        error
	getErr           error
}

func (m *mockRepo) RecordListing(_ context.Context, l model.Listing) error {
	if m.recordErr != nil {
		return m.recordErr
	}
	m.recorded = append(m.recorded, l)
	return nil
}

func (m *mockRepo) CategoryMedian(_ context.Context, _ string) (int64, int, error) {
	return m.median, m.samples, m.medianErr
}

func (m *mockRepo) SellerHourlyCount(_ context.Context, _ string) (int, error) {
	return m.hourly, m.hourlyErr
}

func (m *mockRepo) UpsertScore(_ context.Context, s model.Score) error {
	if m.upsertErr != nil {
		return m.upsertErr
	}
	m.scores = append(m.scores, s)
	if m.scoreByID == nil {
		m.scoreByID = map[string]*model.Score{}
	}
	cp := s
	m.scoreByID[s.ListingID] = &cp
	return nil
}

func (m *mockRepo) CacheSuggestion(_ context.Context, c model.SuggestionCache, _ []model.Alternative) error {
	m.cached = append(m.cached, c)
	return nil
}

func (m *mockRepo) CachedSuggestion(_ context.Context, mediaID, version string) (*model.Suggestion, error) {
	if m.cachedSuggestion != nil && m.cachedSuggestion.ID == mediaID {
		return m.cachedSuggestion, nil
	}
	_ = version
	return nil, nil
}

func (m *mockRepo) SuggestionSource(_ context.Context, mediaID string) (string, error) {
	if m.cachedSuggestion != nil && m.cachedSuggestion.ID == mediaID {
		return m.cachedSuggestion.Source, nil
	}
	return "", nil
}

func (m *mockRepo) GetScore(_ context.Context, listingID string) (*model.Score, error) {
	if m.getErr != nil {
		return nil, m.getErr
	}
	if s, ok := m.scoreByID[listingID]; ok {
		return s, nil
	}
	return nil, sharederrors.ErrNotFound
}

type mockPub struct {
	flagged []model.TrustEvent
	suggest []model.TrustEvent
	flagErr error
	sugErr  error
}

func (m *mockPub) PublishFlagged(_ context.Context, evt model.TrustEvent) error {
	if m.flagErr != nil {
		return m.flagErr
	}
	m.flagged = append(m.flagged, evt)
	return nil
}

func (m *mockPub) PublishCategorySuggested(_ context.Context, evt model.TrustEvent) error {
	if m.sugErr != nil {
		return m.sugErr
	}
	m.suggest = append(m.suggest, evt)
	return nil
}

func newSvc(repo *mockRepo, pub *mockPub) *service.Service {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return service.New(repo, pub, scorer.New(), nil, logger, service.Options{ReportThreshold: 5})
}

func newSvcWithMedia(repo *mockRepo, pub *mockPub, media *fakeMediaFetcher) *service.Service {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return service.New(repo, pub, scorer.New(), media, logger, service.Options{ReportThreshold: 5})
}

// fakeMediaFetcher records fetch calls and returns canned bytes.
type fakeMediaFetcher struct {
	gotIDs []string
	data   []byte
	ct     string
	err    error
}

func (f *fakeMediaFetcher) Fetch(_ context.Context, mediaID string) ([]byte, string, error) {
	f.gotIDs = append(f.gotIDs, mediaID)
	if f.err != nil {
		return nil, "", f.err
	}
	return f.data, f.ct, nil
}

func legitListing() model.Listing {
	return model.Listing{
		ID: "lst-legit", SellerID: "seller-1", Title: "Canon EOS R6",
		Description: "barely used", PriceCents: 120000, CategoryID: "electronics",
		ImageURLs: []string{"http://minio/1.webp"}, Status: "active",
	}
}

func TestProcessLegitListing(t *testing.T) {
	repo := &mockRepo{median: 120000, samples: 10, hourly: 1}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	if err := svc.Process(context.Background(), legitListing()); err != nil {
		t.Fatalf("Process: %v", err)
	}

	if len(repo.recorded) != 1 {
		t.Fatalf("recorded = %d, want 1", len(repo.recorded))
	}
	if len(repo.scores) != 1 {
		t.Fatalf("scores = %d, want 1", len(repo.scores))
	}
	score := repo.scores[0]
	if score.Score != 0 {
		t.Fatalf("score = %d, want 0", score.Score)
	}
	if score.ListingID != "lst-legit" {
		t.Fatalf("score listing = %q", score.ListingID)
	}

	if len(pub.flagged) != 0 {
		t.Fatalf("flagged = %v, want none", pub.flagged)
	}
	if len(pub.suggest) != 1 {
		t.Fatalf("suggested = %d, want always 1", len(pub.suggest))
	}
	if pub.suggest[0].SuggestedCategory != "electronics" || pub.suggest[0].Confidence != 0.9 {
		t.Fatalf("suggestion = %+v", pub.suggest[0])
	}
}

func TestProcessScammyListingFlags(t *testing.T) {
	l := legitListing()
	l.ID = "lst-scammy"
	l.Title = "iphone 15 brand new 99 eur, bank transfer only"
	l.PriceCents = 9900
	l.ImageURLs = nil

	repo := &mockRepo{median: 60000, samples: 20, hourly: 1}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	if err := svc.Process(context.Background(), l); err != nil {
		t.Fatalf("Process: %v", err)
	}

	if len(pub.flagged) != 1 {
		t.Fatalf("flagged = %d, want 1", len(pub.flagged))
	}
	evt := pub.flagged[0]
	if evt.Type != model.EventFlagged || evt.ListingID != "lst-scammy" {
		t.Fatalf("flagged event = %+v", evt)
	}
	if evt.Score < model.FlagThreshold {
		t.Fatalf("flagged score = %d, want >= %d", evt.Score, model.FlagThreshold)
	}
	if len(evt.Reasons) == 0 {
		t.Fatalf("flagged event has no reasons")
	}
	if len(pub.suggest) != 1 || pub.suggest[0].SuggestedCategory != "electronics" {
		t.Fatalf("suggested = %+v", pub.suggest)
	}
}

func TestProcessPublishFailureLoggedNotFatal(t *testing.T) {
	repo := &mockRepo{median: 100, samples: 2, hourly: 1}
	l := legitListing()
	l.PriceCents = 10 // below median → flagged path, which fails to publish
	pub := &mockPub{flagErr: errors.New("kafka down")}
	svc := newSvc(repo, pub)

	if err := svc.Process(context.Background(), l); err != nil {
		t.Fatalf("Process must not fail on publish error, got %v", err)
	}
	// The score was still committed.
	if len(repo.scores) != 1 {
		t.Fatalf("scores = %d, want 1", len(repo.scores))
	}
}

func TestProcessRecordFailure(t *testing.T) {
	repo := &mockRepo{recordErr: errors.New("db down")}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	if err := svc.Process(context.Background(), legitListing()); err == nil {
		t.Fatal("want error when RecordListing fails")
	}
	if len(pub.flagged) != 0 || len(pub.suggest) != 0 {
		t.Fatalf("no events may be published on failure")
	}
}

func TestGetScorePassthrough(t *testing.T) {
	repo := &mockRepo{}
	score := &model.Score{ListingID: "lst-1", Score: 70, Reasons: []string{"x"}}
	repo.scoreByID = map[string]*model.Score{"lst-1": score}
	svc := newSvc(repo, &mockPub{})

	got, err := svc.GetScore(context.Background(), "lst-1")
	if err != nil {
		t.Fatalf("GetScore: %v", err)
	}
	if got != score {
		t.Fatalf("GetScore = %+v, want %+v", got, score)
	}
}

func TestGetScoreNotFound(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{})
	if _, err := svc.GetScore(context.Background(), "missing"); !errors.Is(err, sharederrors.ErrNotFound) {
		t.Fatalf("GetScore err = %v, want ErrNotFound", err)
	}
}

func TestSuggestUsesScorerRules(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{})

	answer, err := svc.Suggest(context.Background(), "ikea sofa", "")
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if answer.CategoryID != "furniture" || answer.Confidence != 0.85 {
		t.Fatalf("Suggest = (%q, %v), want (furniture, 0.85)", answer.CategoryID, answer.Confidence)
	}
	if answer.Source != model.SourceHeuristic {
		t.Fatalf("source = %q, want heuristic", answer.Source)
	}
}

func TestSuggestNoMatch(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{})

	answer, err := svc.Suggest(context.Background(), "miscellaneous box", "")
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if answer.CategoryID != "" || answer.Confidence != 0 {
		t.Fatalf("Suggest = (%q, %v), want empty", answer.CategoryID, answer.Confidence)
	}
	// An empty answer is still an ANSWER, and it says where it came from: the
	// UI must not attribute a keyword miss to a photograph.
	if answer.Source != model.SourceHeuristic {
		t.Fatalf("source = %q, want heuristic", answer.Source)
	}
}

func TestSuggestWithMediaFetchesAndAttaches(t *testing.T) {
	media := &fakeMediaFetcher{data: []byte("webp-bytes"), ct: "image/webp"}
	svc := newSvcWithMedia(&mockRepo{}, &mockPub{}, media)

	// Without VISION_URL there is no model to send the bytes to, so the fetch
	// does not happen at all — the media fetcher exists FOR vision, and a
	// title-only suggestion has nothing to do with it.
	answer, err := svc.Suggest(context.Background(), "ikea sofa", "med-123")
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if len(media.gotIDs) != 0 {
		t.Fatalf("fetcher calls = %v, want none without vision", media.gotIDs)
	}
	if answer.CategoryID != "furniture" || answer.Confidence != 0.85 {
		t.Fatalf("Suggest = (%q, %v), want (furniture, 0.85)", answer.CategoryID, answer.Confidence)
	}
}

func TestSuggestMediaFetchFailureFallsBack(t *testing.T) {
	media := &fakeMediaFetcher{err: errors.New("object not found")}
	svc := newSvcWithMedia(&mockRepo{}, &mockPub{}, media)

	// A fetch failure must NOT fail the request — name-only suggestion.
	answer, err := svc.Suggest(context.Background(), "ikea sofa", "med-404")
	if err != nil {
		t.Fatalf("Suggest must not fail on fetch error, got %v", err)
	}
	if answer.CategoryID != "furniture" || answer.Confidence != 0.85 {
		t.Fatalf("Suggest = (%q, %v), want (furniture, 0.85)", answer.CategoryID, answer.Confidence)
	}
}

func TestSuggestWithoutMediaSkipsFetch(t *testing.T) {
	media := &fakeMediaFetcher{}
	svc := newSvcWithMedia(&mockRepo{}, &mockPub{}, media)

	if _, err := svc.Suggest(context.Background(), "ikea sofa", ""); err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if len(media.gotIDs) != 0 {
		t.Fatalf("fetcher must not be called without media_id, got %v", media.gotIDs)
	}
}

func TestOnReportBelowThresholdNoPublish(t *testing.T) {
	repo := &mockRepo{}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	err := svc.OnReport(context.Background(), model.ListingReport{ListingID: "lst-1", ReportCount: 4, Reason: "fraud"})
	if err != nil {
		t.Fatalf("OnReport: %v", err)
	}
	if len(pub.flagged) != 0 {
		t.Fatalf("flagged = %v, want none below threshold", pub.flagged)
	}
}

func TestOnReportAtThresholdPublishesFlagged(t *testing.T) {
	repo := &mockRepo{}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	err := svc.OnReport(context.Background(), model.ListingReport{ListingID: "lst-1", ReportCount: 5, Reason: "counterfeit"})
	if err != nil {
		t.Fatalf("OnReport: %v", err)
	}
	if len(pub.flagged) != 1 {
		t.Fatalf("flagged = %d, want 1", len(pub.flagged))
	}
	evt := pub.flagged[0]
	if evt.ListingID != "lst-1" || evt.Score != 0 {
		t.Fatalf("flagged event = %+v", evt)
	}
	found := false
	for _, r := range evt.Reasons {
		if r == "5 user reports (counterfeit)" {
			found = true
		}
	}
	if !found {
		t.Fatalf("reasons = %v, want report reason appended", evt.Reasons)
	}
}

func TestOnReportCarriesExistingScore(t *testing.T) {
	repo := &mockRepo{scoreByID: map[string]*model.Score{
		"lst-1": {ListingID: "lst-1", Score: 42, Reasons: []string{"price anomaly"}},
	}}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	err := svc.OnReport(context.Background(), model.ListingReport{ListingID: "lst-1", ReportCount: 10, Reason: "fraud"})
	if err != nil {
		t.Fatalf("OnReport: %v", err)
	}
	if len(pub.flagged) != 1 {
		t.Fatalf("flagged = %d, want 1", len(pub.flagged))
	}
	evt := pub.flagged[0]
	if evt.Score != 42 {
		t.Fatalf("score = %d, want 42 carried over", evt.Score)
	}
	if len(evt.Reasons) != 2 || evt.Reasons[0] != "price anomaly" {
		t.Fatalf("reasons = %v, want existing + report reason", evt.Reasons)
	}
}

func TestOnReportNoScoreYetStillPublishes(t *testing.T) {
	// GetScore returns ErrNotFound for an unknown listing — OnReport must
	// treat that as "no stored score" (score 0) and still flag.
	repo := &mockRepo{} // empty scoreByID → GetScore returns ErrNotFound
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	err := svc.OnReport(context.Background(), model.ListingReport{ListingID: "unknown", ReportCount: 5, Reason: "other"})
	if err != nil {
		t.Fatalf("OnReport: %v", err)
	}
	if len(pub.flagged) != 1 || pub.flagged[0].Score != 0 {
		t.Fatalf("flagged = %+v, want one event with score 0", pub.flagged)
	}
}

func TestOnReportNonMultipleOfThresholdNoPublish(t *testing.T) {
	repo := &mockRepo{}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	// 13 reports: multiples 5 and 10 fire; 13 itself does not.
	err := svc.OnReport(context.Background(), model.ListingReport{ListingID: "lst-1", ReportCount: 13, Reason: "fraud"})
	if err != nil {
		t.Fatalf("OnReport: %v", err)
	}
	if len(pub.flagged) != 0 {
		t.Fatalf("flagged = %v, want none at 13 (not a multiple of 5)", pub.flagged)
	}
}

func TestOnReportSecondThresholdMultiplePublishesAgain(t *testing.T) {
	repo := &mockRepo{}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	// 10 reports → second escalation (5 and 10 both fire).
	err := svc.OnReport(context.Background(), model.ListingReport{ListingID: "lst-1", ReportCount: 10, Reason: "fraud"})
	if err != nil {
		t.Fatalf("OnReport: %v", err)
	}
	if len(pub.flagged) != 1 {
		t.Fatalf("flagged = %d, want 1", len(pub.flagged))
	}
	if pub.flagged[0].Reasons[len(pub.flagged[0].Reasons)-1] != "10 user reports (fraud)" {
		t.Fatalf("reasons = %v, want 10 user reports", pub.flagged[0].Reasons)
	}
}
