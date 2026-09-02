// Package handler exposes the media HTTP API: multipart upload + metadata.
package handler

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/httphelper"
	"github.com/fv-fer/emptio/services/media-service/internal/model"
)

const maxUploadBytes = 200 << 20 // 200MB multipart body limit (videos)

// Service is the handler's view of the media service.
type Service interface {
	ProcessUpload(ctx context.Context, listingID string, src io.Reader, size int64, contentType string) (*model.Media, map[string]string, error)
	Get(ctx context.Context, id string) (*model.Media, error)
	Content(ctx context.Context, id, size string) ([]byte, string, error)
}

type Handler struct {
	svc Service
}

func New(svc Service) *Handler {
	return &Handler{svc: svc}
}

// Upload handles POST /api/v1/media: multipart form with the file in the
// "file" field and the target listing in the optional "listing_id" field
// (pre-creation uploads have no listing yet; the client attaches the URLs to
// the listing when it is created).
func (h *Handler) Upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		httphelper.ErrorJSON(w, "invalid_input", "invalid multipart form", http.StatusBadRequest)
		return
	}
	listingID := r.FormValue("listing_id") // may be ""
	file, header, err := r.FormFile("file")
	if err != nil {
		httphelper.ErrorJSON(w, "invalid_input", "file is required", http.StatusBadRequest)
		return
	}
	defer file.Close()

	media, urls, err := h.svc.ProcessUpload(r.Context(), listingID, file, header.Size, header.Header.Get("Content-Type"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSONStatus(w, uploadResponse{Media: media, URLs: urls}, http.StatusCreated)
}

func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	m, err := h.svc.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, m)
}

// Content handles GET /api/v1/media/{id}[/{size}]: public byte-serving of the
// processed variants. Empty size serves the "web" variant, which is what
// listing image_urls point at.
func (h *Handler) Content(w http.ResponseWriter, r *http.Request) {
	data, contentType, err := h.svc.Content(r.Context(), r.PathValue("id"), r.PathValue("size"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	_, _ = w.Write(data)
}

type uploadResponse struct {
	Media *model.Media      `json:"media"`
	URLs  map[string]string `json:"urls"`
}

func (h *Handler) writeError(w http.ResponseWriter, err error) {
	var appErr *sharederrors.AppError
	if errors.As(err, &appErr) {
		httphelper.ErrorJSON(w, string(appErr.Code), appErr.Message, appErr.HTTPStatus())
		return
	}
	httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInternal), "internal", http.StatusInternalServerError)
}
