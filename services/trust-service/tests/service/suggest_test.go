package service_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/fv-fer/emptio/services/trust-service/internal/model"
	"github.com/fv-fer/emptio/services/trust-service/internal/scorer"
	"github.com/fv-fer/emptio/services/trust-service/internal/service"
	"github.com/fv-fer/emptio/services/trust-service/internal/vision"
)

// Which suggester answers, and when — the rule the whole feature hangs on:
// vision wins only when it is confident AND names a real leaf, and everything
// else falls back to the keyword heuristic the product had before.
//
// The model is faked here (and its HTTP client is tested against a stub server
// in tests/vision): what matters in these tests is the DECISION, plus the fact
// that a broken model is never an error a seller sees.

type fakeVision struct {
	result  vision.Result
	err     error
	calls   int
	gotCats []vision.Category
	block   time.Duration
}

func (f *fakeVision) Suggest(ctx context.Context, _ []byte, _ string, leaves []vision.Category) (vision.Result, error) {
	f.calls++
	f.gotCats = leaves
	if f.block > 0 {
		select {
		case <-time.After(f.block):
		case <-ctx.Done():
			return vision.Result{}, ctx.Err()
		}
	}
	return f.result, f.err
}

type fakeCatalog struct {
	leaves  []vision.Category
	version string
	err     error
}

func (f *fakeCatalog) Leaves(context.Context) ([]vision.Category, string, error) {
	if f.err != nil {
		return nil, "", f.err
	}
	return f.leaves, f.version, nil
}

// visionLeaves is the taxonomy the model chooses from in these tests.
func visionLeaves() []vision.Category {
	return []vision.Category{
		{ID: "furniture", Path: "Namještaj"},
		{ID: "bicycles", Path: "Sport, hobi i slobodno vrijeme > Bicikli"},
	}
}

func newVisionSvc(repo *mockRepo, v *fakeVision, c *fakeCatalog, min float64) *service.Service {
	// A nil *fakeVision in an interface is NOT nil: the service would try to
	// call it. Passing nil through explicitly is what "vision off" looks like.
	var visionClient service.Vision
	if v != nil {
		visionClient = v
	}
	return service.New(repo, &mockPub{}, scorer.New(), &fakeMediaFetcher{data: []byte("img"), ct: "image/webp"},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		service.Options{Vision: visionClient, Catalog: c, MinConfidence: min})
}

// TestVisionWinsWhenItIsConfident: a confident answer about a real leaf beats a
// keyword match, and the response says where it came from.
func TestVisionWinsWhenItIsConfident(t *testing.T) {
	repo := &mockRepo{}
	v := &fakeVision{result: vision.Result{
		CategoryID: "bicycles", Confidence: 0.82, Model: "qwen2.5-vl-7b",
		Alternatives: []vision.Alternative{{ID: "furniture", Score: 0.1}},
	}}
	svc := newVisionSvc(repo, v, &fakeCatalog{leaves: visionLeaves(), version: "v1"}, 0.55)

	answer, err := svc.Suggest(context.Background(), "prodajem bicikl", "med-1")
	if err != nil {
		t.Fatalf("suggest: %v", err)
	}
	if answer.CategoryID != "bicycles" || answer.Source != model.SourceVision {
		t.Fatalf("answer = %+v, want the vision answer", answer)
	}
	if answer.Model != "qwen2.5-vl-7b" || len(answer.Alternatives) != 1 {
		t.Fatalf("answer = %+v", answer)
	}
	// The path comes from the taxonomy the model was given, so the UI can show
	// where the suggestion lands without asking again.
	if answer.Path != "Sport, hobi i slobodno vrijeme > Bicikli" {
		t.Fatalf("path = %q", answer.Path)
	}
	if v.calls != 1 || len(v.gotCats) != 2 {
		t.Fatalf("vision calls = %d with %d categories", v.calls, len(v.gotCats))
	}
	// The answer is cached for the next ask.
	if len(repo.cached) != 1 || repo.cached[0].Source != model.SourceVision || repo.cached[0].TaxonomyVersion != "v1" {
		t.Fatalf("cached = %+v", repo.cached)
	}
}

// TestALowConfidenceAnswerLosesToTheHeuristic: a wrong suggestion is worse than
// none, because accepting it is one click. "ikea sofa" is a keyword hit at 0.85;
// a 0.3 guess from a dark photo must not override it.
func TestALowConfidenceAnswerLosesToTheHeuristic(t *testing.T) {
	repo := &mockRepo{}
	v := &fakeVision{result: vision.Result{CategoryID: "bicycles", Confidence: 0.3, Model: "stub"}}
	svc := newVisionSvc(repo, v, &fakeCatalog{leaves: visionLeaves(), version: "v1"}, 0.55)

	answer, err := svc.Suggest(context.Background(), "ikea sofa", "med-1")
	if err != nil {
		t.Fatalf("suggest: %v", err)
	}
	if answer.CategoryID != "furniture" || answer.Source != model.SourceHeuristic {
		t.Fatalf("answer = %+v, want the heuristic answer", answer)
	}
	if v.calls != 1 {
		t.Fatalf("the model was asked %d times, want 1", v.calls)
	}
}

// TestAVisionFailureIsTheHeuristicAnswer: the model machine will be off
// sometimes. Everything about the feature has to be true when it is.
func TestAVisionFailureIsTheHeuristicAnswer(t *testing.T) {
	repo := &mockRepo{}
	v := &fakeVision{err: errors.New("vision: http 503: busy")}
	svc := newVisionSvc(repo, v, &fakeCatalog{leaves: visionLeaves(), version: "v1"}, 0.55)

	answer, err := svc.Suggest(context.Background(), "ikea sofa", "med-1")
	if err != nil {
		t.Fatalf("a broken model must not fail the request: %v", err)
	}
	if answer.CategoryID != "furniture" || answer.Source != model.SourceHeuristic {
		t.Fatalf("answer = %+v", answer)
	}
	if answer.Model != "" {
		t.Fatalf("model = %q, want empty for a heuristic answer", answer.Model)
	}
}

// TestACategoryOutsideTheListIsDiscarded: an invented id never reaches a
// seller's listing.
func TestACategoryOutsideTheListIsDiscarded(t *testing.T) {
	repo := &mockRepo{}
	v := &fakeVision{result: vision.Result{CategoryID: "spaceships", Confidence: 0.99, Model: "stub"}}
	svc := newVisionSvc(repo, v, &fakeCatalog{leaves: visionLeaves(), version: "v1"}, 0.55)

	answer, err := svc.Suggest(context.Background(), "ikea sofa", "med-1")
	if err != nil {
		t.Fatalf("suggest: %v", err)
	}
	if answer.Source != model.SourceHeuristic {
		t.Fatalf("answer = %+v, want the heuristic answer", answer)
	}
}

// TestACachedAnswerIsReturnedWithoutAskingAgain: two photos of the same item, or
// reopening the wizard, cost nothing.
func TestACachedAnswerIsReturnedWithoutAskingAgain(t *testing.T) {
	repo := &mockRepo{cachedSuggestion: &model.Suggestion{
		ID: "med-1", CategoryID: "bicycles", Confidence: 0.8, Source: model.SourceVision, Model: "qwen2.5-vl-7b",
	}}
	v := &fakeVision{result: vision.Result{CategoryID: "furniture", Confidence: 0.9}}
	svc := newVisionSvc(repo, v, &fakeCatalog{leaves: visionLeaves(), version: "v1"}, 0.55)

	answer, err := svc.Suggest(context.Background(), "prodajem bicikl", "med-1")
	if err != nil {
		t.Fatalf("suggest: %v", err)
	}
	if answer.CategoryID != "bicycles" || answer.Source != model.SourceVision {
		t.Fatalf("answer = %+v, want the cached one", answer)
	}
	if v.calls != 0 {
		t.Fatalf("the model was asked %d times for a cached photo", v.calls)
	}
}

// TestACachedHeuristicAnswerStaysOne: a photo whose answer was "no idea" (or
// below the bar) must not send the model back to work on every keystroke.
func TestACachedHeuristicAnswerStaysOne(t *testing.T) {
	repo := &mockRepo{cachedSuggestion: &model.Suggestion{
		ID: "med-1", CategoryID: "", Confidence: 0, Source: model.SourceHeuristic,
	}}
	v := &fakeVision{result: vision.Result{CategoryID: "bicycles", Confidence: 0.9}}
	svc := newVisionSvc(repo, v, &fakeCatalog{leaves: visionLeaves(), version: "v1"}, 0.55)

	answer, err := svc.Suggest(context.Background(), "ikea sofa", "med-1")
	if err != nil {
		t.Fatalf("suggest: %v", err)
	}
	if answer.Source != model.SourceHeuristic {
		t.Fatalf("answer = %+v", answer)
	}
	if v.calls != 0 {
		t.Fatalf("the model was asked %d times, want 0 (the photo was already seen)", v.calls)
	}
}

// TestWithoutACatalogTheHeuristicAnswers: an unreachable listings service means
// no leaves, which means the model has nothing to choose from.
func TestWithoutACatalogTheHeuristicAnswers(t *testing.T) {
	repo := &mockRepo{}
	v := &fakeVision{result: vision.Result{CategoryID: "bicycles", Confidence: 0.9}}
	svc := newVisionSvc(repo, v, &fakeCatalog{err: errors.New("catalog: http 500")}, 0.55)

	answer, err := svc.Suggest(context.Background(), "ikea sofa", "med-1")
	if err != nil {
		t.Fatalf("suggest: %v", err)
	}
	if answer.CategoryID != "furniture" || answer.Source != model.SourceHeuristic {
		t.Fatalf("answer = %+v", answer)
	}
	if v.calls != 0 {
		t.Fatal("the model was asked without a category list")
	}
}

// TestSuggestionWithoutAVisionClientIsTheHeuristic: the feature off is the
// normal case (no GPU), and nothing about the response changes.
func TestSuggestionWithoutAVisionClientIsTheHeuristic(t *testing.T) {
	repo := &mockRepo{}
	svc := newVisionSvc(repo, nil, &fakeCatalog{leaves: visionLeaves(), version: "v1"}, 0.55)

	answer, err := svc.Suggest(context.Background(), "ikea sofa", "med-1")
	if err != nil {
		t.Fatalf("suggest: %v", err)
	}
	if answer.CategoryID != "furniture" || answer.Source != model.SourceHeuristic {
		t.Fatalf("answer = %+v", answer)
	}
	// No photo was looked at, so there is no id to accept.
	if answer.ID != "" {
		t.Fatalf("id = %q, want empty when vision is off", answer.ID)
	}
}

// TestAcceptSuggestionUsesTheStoredSource: the accepted-counter labels by where
// the suggestion came from, read from the cache row rather than trusted from
// the caller.
func TestAcceptSuggestionUsesTheStoredSource(t *testing.T) {
	var seen []string
	repo := &mockRepo{cachedSuggestion: &model.Suggestion{
		ID: "med-1", CategoryID: "bicycles", Confidence: 0.8, Source: model.SourceVision,
	}}
	svc := service.New(repo, &mockPub{}, scorer.New(), nil, slog.New(slog.NewTextHandler(io.Discard, nil)),
		service.Options{Observe: func(outcome string, _ float64) { seen = append(seen, outcome) }})

	svc.AcceptSuggestion(context.Background(), "med-1")
	if len(seen) != 1 || seen[0] != "accepted:vision" {
		t.Fatalf("observed = %v, want [accepted:vision]", seen)
	}

	// An unknown photo is counted as unknown rather than dropped: the total
	// accepted then still matches what the UI did.
	seen = nil
	svc.AcceptSuggestion(context.Background(), "med-unknown")
	if len(seen) != 1 || seen[0] != "accepted:unknown" {
		t.Fatalf("observed = %v, want [accepted:unknown]", seen)
	}
}

// TestACachedHeuristicRowDoesNotFreezeALaterTitle: the cache exists to keep a
// photo away from the GPU twice, so a row saying "heuristic" has to mean "the
// model looked and had nothing to add" — never "somebody asked before typing".
// Otherwise the first, title-less ask would poison every later one.
func TestACachedHeuristicRowDoesNotFreezeALaterTitle(t *testing.T) {
	repo := &mockRepo{cachedSuggestion: &model.Suggestion{
		ID: "med-1", CategoryID: "", Confidence: 0, Source: model.SourceHeuristic,
	}}
	v := &fakeVision{result: vision.Result{CategoryID: "bicycles", Confidence: 0.9, Model: "stub"}}
	svc := newVisionSvc(repo, v, &fakeCatalog{leaves: visionLeaves(), version: "v1"}, 0.55)

	// The title did not matter: a photo the model has already seen is answered
	// from the cache, and the keyword heuristic still runs on the words.
	answer, err := svc.Suggest(context.Background(), "ikea sofa", "med-1")
	if err != nil {
		t.Fatalf("suggest: %v", err)
	}
	if answer.CategoryID != "furniture" || answer.Source != model.SourceHeuristic {
		t.Fatalf("answer = %+v, want the heuristic for the words that were typed", answer)
	}
	if v.calls != 0 {
		t.Fatalf("the model was asked %d times for a cached photo", v.calls)
	}
}

// TestNothingIsCachedWithoutAVisionClient: with the feature off there is no GPU
// to protect, and a cache row would only go stale as the title changes.
func TestNothingIsCachedWithoutAVisionClient(t *testing.T) {
	repo := &mockRepo{}
	svc := newVisionSvc(repo, nil, &fakeCatalog{leaves: visionLeaves(), version: "v1"}, 0.55)

	if _, err := svc.Suggest(context.Background(), "ikea sofa", "med-1"); err != nil {
		t.Fatalf("suggest: %v", err)
	}
	if len(repo.cached) != 0 {
		t.Fatalf("cached %+v with vision off", repo.cached)
	}
}
