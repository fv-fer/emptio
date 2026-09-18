package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/trust-service/internal/handler"
	"github.com/fv-fer/emptio/services/trust-service/internal/model"
)

type mockService struct {
	score    *model.Score
	err      error
	accepted []string
}

func (m *mockService) GetScore(_ context.Context, _ string) (*model.Score, error) {
	return m.score, m.err
}

func (m *mockService) Suggest(_ context.Context, _, _ string) (model.Suggestion, error) {
	return model.Suggestion{Source: model.SourceHeuristic}, nil
}

func (m *mockService) AcceptSuggestion(_ context.Context, mediaID string) {
	m.accepted = append(m.accepted, mediaID)
}

func TestGetScoreOK(t *testing.T) {
	svc := &mockService{score: &model.Score{
		ListingID: "lst-1", Score: 70, Reasons: []string{"forbidden keyword 'bitcoin'"},
		SuggestedCategory: "electronics", Confidence: 0.9,
	}}
	h := handler.New(svc)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/trust/listings/lst-1", nil)
	req.SetPathValue("id", "lst-1")
	rr := httptest.NewRecorder()
	h.GetScore(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", rr.Code, rr.Body.String())
	}
	var got model.Score
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("body not json: %v (%s)", err, rr.Body.String())
	}
	if got.ListingID != "lst-1" || got.Score != 70 || got.SuggestedCategory != "electronics" {
		t.Fatalf("body = %+v", got)
	}
	if len(got.Reasons) != 1 || got.Reasons[0] != "forbidden keyword 'bitcoin'" {
		t.Fatalf("reasons = %v", got.Reasons)
	}
}

func TestGetScoreNotFound(t *testing.T) {
	svc := &mockService{err: sharederrors.ErrNotFound}
	h := handler.New(svc)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/trust/listings/missing", nil)
	req.SetPathValue("id", "missing")
	rr := httptest.NewRecorder()
	h.GetScore(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rr.Code)
	}
	var body map[string]string
	_ = json.Unmarshal(rr.Body.Bytes(), &body)
	if body["code"] != string(sharederrors.ErrCodeNotFound) {
		t.Fatalf("body = %v", body)
	}
}

func TestGetScoreInternalError(t *testing.T) {
	svc := &mockService{err: context.DeadlineExceeded}
	h := handler.New(svc)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/trust/listings/lst-1", nil)
	req.SetPathValue("id", "lst-1")
	rr := httptest.NewRecorder()
	h.GetScore(rr, req)

	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rr.Code)
	}
}

// --- live category suggestion ---

type mockSuggestService struct {
	cat        string
	conf       float64
	err        error
	gotMediaID string
	// source/model/alternatives/path ride along in the response: the UI says
	// where a suggestion came from, so the handler has to carry it.
	source       string
	model        string
	alternatives []model.Alternative
	path         string
	accepted     []string
}

func (m *mockSuggestService) GetScore(_ context.Context, _ string) (*model.Score, error) {
	return nil, sharederrors.ErrNotFound
}

func (m *mockSuggestService) Suggest(_ context.Context, _ string, mediaID string) (model.Suggestion, error) {
	m.gotMediaID = mediaID
	if m.err != nil {
		return model.Suggestion{}, m.err
	}
	source := m.source
	if source == "" {
		source = model.SourceHeuristic
	}
	return model.Suggestion{
		ID: mediaID, CategoryID: m.cat, Confidence: m.conf, Source: source,
		Model: m.model, Alternatives: m.alternatives, Path: m.path,
	}, nil
}

func (m *mockSuggestService) AcceptSuggestion(_ context.Context, mediaID string) {
	m.accepted = append(m.accepted, mediaID)
}

func TestSuggestOK(t *testing.T) {
	h := handler.New(&mockSuggestService{cat: "furniture", conf: 0.85})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/trust/suggest",
		strings.NewReader(`{"title":"ikea sofa"}`))
	rr := httptest.NewRecorder()
	h.Suggest(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", rr.Code, rr.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("body not json: %v", err)
	}
	if got["suggested_category"] != "furniture" || got["confidence"] != 0.85 {
		t.Fatalf("body = %v", got)
	}
}

func TestSuggestWithMediaIDPassesThrough(t *testing.T) {
	svc := &mockSuggestService{cat: "electronics", conf: 0.9}
	h := handler.New(svc)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/trust/suggest",
		strings.NewReader(`{"title":"iphone 15","media_id":"med-123"}`))
	rr := httptest.NewRecorder()
	h.Suggest(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", rr.Code, rr.Body.String())
	}
	if svc.gotMediaID != "med-123" {
		t.Fatalf("media id = %q, want med-123", svc.gotMediaID)
	}
}

func TestSuggestNoMatch(t *testing.T) {
	h := handler.New(&mockSuggestService{cat: "", conf: 0})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/trust/suggest",
		strings.NewReader(`{"title":"miscellaneous box of stuff"}`))
	rr := httptest.NewRecorder()
	h.Suggest(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rr.Code)
	}
	if !strings.Contains(rr.Body.String(), `"suggested_category":""`) {
		t.Fatalf("body = %s", rr.Body.String())
	}
	// The source is always present, even for an empty answer: the UI must not
	// attribute a keyword miss to a photograph.
	if !strings.Contains(rr.Body.String(), `"source":"heuristic"`) {
		t.Fatalf("body = %s", rr.Body.String())
	}
}

// TestSuggestReportsWhereTheAnswerCameFrom: "vision" is a claim about the
// seller's photograph, so it has to survive the handler.
func TestSuggestReportsWhereTheAnswerCameFrom(t *testing.T) {
	svc := &mockSuggestService{
		cat: "bicycles", conf: 0.82, source: model.SourceVision, model: "qwen2.5-vl-7b",
		alternatives: []model.Alternative{{ID: "bicycle-parts", Score: 0.11}},
		path:         "Sport, hobi i slobodno vrijeme > Bicikli",
	}
	h := handler.New(svc)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/trust/suggest",
		strings.NewReader(`{"title":"Trek Marlin 5","media_id":"med-1"}`))
	rr := httptest.NewRecorder()
	h.Suggest(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rr.Code)
	}
	var body struct {
		ID           string              `json:"id"`
		Category     string              `json:"suggested_category"`
		Confidence   float64             `json:"confidence"`
		Source       string              `json:"source"`
		Model        string              `json:"model"`
		Alternatives []model.Alternative `json:"alternatives"`
		Path         string              `json:"path"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v (%s)", err, rr.Body.String())
	}
	if body.Source != model.SourceVision || body.Model != "qwen2.5-vl-7b" {
		t.Fatalf("source/model = %q/%q", body.Source, body.Model)
	}
	if body.ID != "med-1" || len(body.Alternatives) != 1 || body.Path == "" {
		t.Fatalf("body = %s", rr.Body.String())
	}
}

// TestAcceptedSuggestionCountsWithoutAnswering: the counter endpoint is 204
// whatever happens — a metric is never worth an error on a seller's screen.
func TestAcceptedSuggestionCountsWithoutAnswering(t *testing.T) {
	svc := &mockSuggestService{}
	h := handler.New(svc)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/trust/suggest/med-1/accepted", nil)
	req.SetPathValue("id", "med-1")
	rr := httptest.NewRecorder()
	h.AcceptedSuggestion(rr, req)

	if rr.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rr.Code)
	}
	if len(svc.accepted) != 1 || svc.accepted[0] != "med-1" {
		t.Fatalf("accepted = %v", svc.accepted)
	}
}

func TestSuggestWithoutATitleOrAPhoto(t *testing.T) {
	h := handler.New(&mockSuggestService{})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/trust/suggest",
		strings.NewReader(`{"title":"  "}`))
	rr := httptest.NewRecorder()
	h.Suggest(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rr.Code)
	}
}

// TestSuggestWithAPhotoAndNoTitle: the wizard uploads the photo first and the
// seller types the title second, so a photo-only request is the NORMAL one —
// the model can look at pixels without any words.
func TestSuggestWithAPhotoAndNoTitle(t *testing.T) {
	svc := &mockSuggestService{cat: "bicycles", conf: 0.8, source: model.SourceVision}
	h := handler.New(svc)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/trust/suggest",
		strings.NewReader(`{"title":"","media_id":"med-7"}`))
	rr := httptest.NewRecorder()
	h.Suggest(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rr.Code, rr.Body.String())
	}
	if svc.gotMediaID != "med-7" {
		t.Fatalf("media id = %q", svc.gotMediaID)
	}
}

func TestSuggestBadBody(t *testing.T) {
	h := handler.New(&mockSuggestService{})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/trust/suggest",
		strings.NewReader(`not json`))
	rr := httptest.NewRecorder()
	h.Suggest(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rr.Code)
	}
}
