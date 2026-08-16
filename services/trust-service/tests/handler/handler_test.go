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
	score *model.Score
	err   error
}

func (m *mockService) GetScore(_ context.Context, _ string) (*model.Score, error) {
	return m.score, m.err
}

func (m *mockService) Suggest(_ context.Context, _, _ string) (string, float64, error) {
	return "", 0, nil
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
}

func (m *mockSuggestService) GetScore(_ context.Context, _ string) (*model.Score, error) {
	return nil, sharederrors.ErrNotFound
}

func (m *mockSuggestService) Suggest(_ context.Context, _ string, mediaID string) (string, float64, error) {
	m.gotMediaID = mediaID
	return m.cat, m.conf, m.err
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
}

func TestSuggestEmptyTitle(t *testing.T) {
	h := handler.New(&mockSuggestService{})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/trust/suggest",
		strings.NewReader(`{"title":"  "}`))
	rr := httptest.NewRecorder()
	h.Suggest(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rr.Code)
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
