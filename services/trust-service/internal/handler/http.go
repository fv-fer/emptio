// Package handler exposes the trust HTTP API.
package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/httphelper"
	"github.com/fv-fer/emptio/services/trust-service/internal/metrics"
	"github.com/fv-fer/emptio/services/trust-service/internal/model"
)

// Service is the handler's view of the service.
type Service interface {
	GetScore(ctx context.Context, listingID string) (*model.Score, error)
	Suggest(ctx context.Context, title, mediaID string) (model.Suggestion, error)
	AcceptSuggestion(ctx context.Context, mediaID string)
}

type Handler struct {
	svc Service
}

func New(svc Service) *Handler {
	return &Handler{svc: svc}
}

// GetScore returns the stored trust score for a listing.
func (h *Handler) GetScore(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInvalidInput), "missing listing id", http.StatusBadRequest)
		return
	}

	score, err := h.svc.GetScore(r.Context(), id)
	if err != nil {
		var appErr *sharederrors.AppError
		if errors.As(err, &appErr) {
			httphelper.ErrorJSON(w, string(appErr.Code), appErr.Message, appErr.HTTPStatus())
			return
		}
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInternal), "internal", http.StatusInternalServerError)
		return
	}
	httphelper.EncodeJSON(w, score)
}

// suggestReq is the body of POST /api/v1/trust/suggest: the listing name and
// an optional media_id. media_id is optional: when present, the uploaded
// image is fetched and included in the suggestion.
type suggestReq struct {
	Title   string `json:"title"`
	MediaID string `json:"media_id"`
}

// suggestResp is the live category-suggestion response. suggested_category is
// "" when neither suggester had an answer, which is a legitimate result: the
// seller then picks a category themselves, exactly as before.
//
// source is the field the UI needs to be honest about: "vision" means the model
// looked at the photograph, "heuristic" means this was a keyword match.
type suggestResp struct {
	ID                string              `json:"id,omitempty"`
	SuggestedCategory string              `json:"suggested_category"`
	Confidence        float64             `json:"confidence"`
	Source            string              `json:"source"`
	Model             string              `json:"model,omitempty"`
	Alternatives      []model.Alternative `json:"alternatives,omitempty"`
	Path              string              `json:"path,omitempty"`
}

// Suggest returns a category suggestion for the given title/description,
// intended to be called by the listing create form as the user types/upload.
func (h *Handler) Suggest(w http.ResponseWriter, r *http.Request) {
	var req suggestReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInvalidInput), "invalid request body", http.StatusBadRequest)
		return
	}
	// A title OR a photo: the heuristic needs words, the model needs pixels, and
	// a seller who uploads a photo before typing anything is the normal case (the
	// wizard uploads first). Requiring the title here would make the photo-only
	// request — the one vision exists for — impossible.
	if strings.TrimSpace(req.Title) == "" && strings.TrimSpace(req.MediaID) == "" {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInvalidInput),
			"title or media_id is required", http.StatusBadRequest)
		return
	}

	answer, err := h.svc.Suggest(r.Context(), req.Title, req.MediaID)
	if err != nil {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInternal), "internal", http.StatusInternalServerError)
		return
	}
	// The denominator of the acceptance ratio: every suggestion handed to a
	// seller, by which suggester produced it.
	metrics.RecordSuggestion(answer.Source)
	httphelper.EncodeJSON(w, suggestResp{
		ID:                answer.ID,
		SuggestedCategory: answer.CategoryID,
		Confidence:        answer.Confidence,
		Source:            answer.Source,
		Model:             answer.Model,
		Alternatives:      answer.Alternatives,
		Path:              answer.Path,
	})
}

// AcceptedSuggestion handles POST /api/v1/trust/suggest/{id}/accepted: the
// seller kept the suggested category instead of changing it.
//
// It exists because "did the suggestion help?" is not answerable from the
// suggestion itself — a model that is right 90% of the time and ignored is
// worth less than one that is right 60% of the time and used. The endpoint
// answers 204 whatever happens: a metric is never worth an error on a screen.
func (h *Handler) AcceptedSuggestion(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInvalidInput), "missing id", http.StatusBadRequest)
		return
	}
	h.svc.AcceptSuggestion(r.Context(), id)
	w.WriteHeader(http.StatusNoContent)
}
