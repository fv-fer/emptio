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
	"github.com/fv-fer/emptio/services/trust-service/internal/model"
)

// Service is the handler's view of the service.
type Service interface {
	GetScore(ctx context.Context, listingID string) (*model.Score, error)
	Suggest(ctx context.Context, title, mediaID string) (string, float64, error)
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
// "" when no rule matched.
type suggestResp struct {
	SuggestedCategory string  `json:"suggested_category"`
	Confidence        float64 `json:"confidence"`
}

// Suggest returns a category suggestion for the given title/description,
// intended to be called by the listing create form as the user types/upload.
func (h *Handler) Suggest(w http.ResponseWriter, r *http.Request) {
	var req suggestReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInvalidInput), "invalid request body", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.Title) == "" {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInvalidInput), "title is required", http.StatusBadRequest)
		return
	}

	cat, conf, err := h.svc.Suggest(r.Context(), req.Title, req.MediaID)
	if err != nil {
		httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInternal), "internal", http.StatusInternalServerError)
		return
	}
	httphelper.EncodeJSON(w, suggestResp{SuggestedCategory: cat, Confidence: conf})
}
