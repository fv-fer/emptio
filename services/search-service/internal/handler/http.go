// Package handler exposes the search HTTP API.
package handler

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/httphelper"
	sharedsearch "github.com/fv-fer/emptio/internal/pkg/search"
)

// Service is the handler's view of the search service.
type Service interface {
	Search(ctx context.Context, query string, f sharedsearch.Filters) ([]map[string]any, int64, error)
}

type Handler struct {
	svc Service
}

func New(svc Service) *Handler {
	return &Handler{svc: svc}
}

// Search handles GET /api/v1/search?q=&city_id=&category_id=&price_min=
// &price_max=&lat=&lon=&radius_km=&page=&per_page= and returns
// {"total","hits"}.
func (h *Handler) Search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := sharedsearch.Filters{
		LocationID: q.Get("location_id"),
		CategoryID: q.Get("category_id"),
		Page:       1,
		PerPage:    20,
	}

	if err := parseOptionalInt64(q.Get("price_min"), &f.PriceMin); err != nil {
		h.writeError(w, sharederrors.ErrInvalidInput("invalid price_min"))
		return
	}
	if err := parseOptionalInt64(q.Get("price_max"), &f.PriceMax); err != nil {
		h.writeError(w, sharederrors.ErrInvalidInput("invalid price_max"))
		return
	}
	if err := parseOptionalFloat64(q.Get("lat"), &f.Lat); err != nil {
		h.writeError(w, sharederrors.ErrInvalidInput("invalid lat"))
		return
	}
	if err := parseOptionalFloat64(q.Get("lon"), &f.Lon); err != nil {
		h.writeError(w, sharederrors.ErrInvalidInput("invalid lon"))
		return
	}
	if s := q.Get("location_ids"); s != "" {
		ids := strings.Split(s, ",")
		for i := range ids {
			ids[i] = strings.TrimSpace(ids[i])
		}
		f.LocationIDs = ids
	}
	if s := q.Get("category_ids"); s != "" {
		ids := strings.Split(s, ",")
		for i := range ids {
			ids[i] = strings.TrimSpace(ids[i])
		}
		f.CategoryIDs = ids
	}
	if s := q.Get("radius_km"); s != "" {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			h.writeError(w, sharederrors.ErrInvalidInput("invalid radius_km"))
			return
		}
		f.RadiusKm = v
	}
	if s := q.Get("page"); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil {
			h.writeError(w, sharederrors.ErrInvalidInput("invalid page"))
			return
		}
		f.Page = v
	}
	if s := q.Get("per_page"); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil {
			h.writeError(w, sharederrors.ErrInvalidInput("invalid per_page"))
			return
		}
		f.PerPage = v
	}

	hits, total, err := h.svc.Search(r.Context(), q.Get("q"), f)
	if err != nil {
		h.writeError(w, err)
		return
	}
	if hits == nil {
		hits = []map[string]any{}
	}
	_ = httphelper.EncodeJSON(w, map[string]any{"total": total, "hits": hits})
}

// parseOptionalInt64 parses s into *out; an empty s leaves *out untouched
// (nil for pointer fields).
func parseOptionalInt64(s string, out **int64) error {
	if s == "" {
		return nil
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return err
	}
	*out = &v
	return nil
}

// parseOptionalFloat64 parses s into *out; an empty s leaves *out untouched
// (nil for pointer fields).
func parseOptionalFloat64(s string, out **float64) error {
	if s == "" {
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return err
	}
	*out = &v
	return nil
}

func (h *Handler) writeError(w http.ResponseWriter, err error) {
	var appErr *sharederrors.AppError
	if errors.As(err, &appErr) {
		httphelper.ErrorJSON(w, string(appErr.Code), appErr.Message, appErr.HTTPStatus())
		return
	}
	httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInternal), "internal", http.StatusInternalServerError)
}
