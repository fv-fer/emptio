package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/media-service/internal/handler"
	"github.com/fv-fer/emptio/services/media-service/internal/model"
)

type mockService struct {
	media          *model.Media
	urls           map[string]string
	err            error
	gotListingID   string
	gotSize        int64
	gotContentType string
	gotID          string
}

func (m *mockService) ProcessUpload(_ context.Context, listingID string, _ io.Reader, size int64, contentType string) (*model.Media, map[string]string, error) {
	if m.err != nil {
		return nil, nil, m.err
	}
	m.gotListingID = listingID
	m.gotSize = size
	m.gotContentType = contentType
	if m.media == nil {
		m.media = &model.Media{ID: "med-1", ListingID: listingID, Status: model.StatusProcessed}
	}
	if m.urls == nil {
		m.urls = map[string]string{"thumb": "http://s3/thumb.webp", "web": "http://s3/web.webp", "hd": "http://s3/hd.webp"}
	}
	return m.media, m.urls, nil
}

func (m *mockService) Get(_ context.Context, id string) (*model.Media, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotID = id
	return m.media, nil
}

func (m *mockService) Content(_ context.Context, id, size string) ([]byte, string, error) {
	if m.err != nil {
		return nil, "", m.err
	}
	m.gotID = id
	m.gotSize = int64(len(size))
	return []byte("webp-bytes-" + id), "image/webp", nil
}

func newMux(h *handler.Handler) *http.ServeMux {
	mux := http.NewServeMux()
	protected := sharedauth.AuthMiddleware("test-secret")
	mux.Handle("POST /api/v1/media", protected(http.HandlerFunc(h.Upload)))
	mux.HandleFunc("GET /api/v1/media/{id}", h.Content)
	mux.HandleFunc("GET /api/v1/media/{id}/{size}", h.Content)
	mux.Handle("GET /api/v1/media/{id}/meta", protected(http.HandlerFunc(h.Get)))
	return mux
}

// doMultipart runs a POST /api/v1/media with the given form fields.
// userID == "" means no Authorization header is sent.
func doMultipart(t *testing.T, mux *http.ServeMux, userID, listingID, field, filename string, content []byte) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if listingID != "" {
		if err := mw.WriteField("listing_id", listingID); err != nil {
			t.Fatalf("write field: %v", err)
		}
	}
	if field != "" {
		fw, err := mw.CreateFormFile(field, filename)
		if err != nil {
			t.Fatalf("create form file: %v", err)
		}
		if _, err := fw.Write(content); err != nil {
			t.Fatalf("write file: %v", err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/media", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if userID != "" {
		access, _, err := sharedauth.GenerateTokensBasic("test-secret", userID)
		if err != nil {
			t.Fatalf("generate tokens: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+access)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func doGet(t *testing.T, mux *http.ServeMux, id string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/media/"+id, nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func mustToken(t *testing.T) string {
	t.Helper()
	access, _, err := sharedauth.GenerateTokensBasic("test-secret", "user-1")
	if err != nil {
		t.Fatalf("generate tokens: %v", err)
	}
	return access
}

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) map[string]string {
	t.Helper()
	var out map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode error body %q: %v", rec.Body.String(), err)
	}
	return out
}

func TestUploadSuccess(t *testing.T) {
	svc := &mockService{}
	h := handler.New(svc)
	rec := doMultipart(t, newMux(h), "user-1", "lst-1", "file", "photo.jpg", []byte("fake-jpeg"))

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("content type = %q, want application/json", ct)
	}
	if svc.gotListingID != "lst-1" {
		t.Fatalf("listing id = %q, want lst-1", svc.gotListingID)
	}
	if svc.gotSize != int64(len("fake-jpeg")) {
		t.Fatalf("size = %d, want %d", svc.gotSize, len("fake-jpeg"))
	}
	var out struct {
		Media model.Media       `json:"media"`
		URLs  map[string]string `json:"urls"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if out.Media.ID != "med-1" || out.Media.ListingID != "lst-1" {
		t.Fatalf("unexpected media: %+v", out.Media)
	}
	if len(out.URLs) != 3 || out.URLs["thumb"] == "" {
		t.Fatalf("unexpected urls: %v", out.URLs)
	}
}

func TestUploadMissingFile(t *testing.T) {
	h := handler.New(&mockService{})
	rec := doMultipart(t, newMux(h), "user-1", "lst-1", "", "", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if out := decodeError(t, rec); out["code"] != "invalid_input" {
		t.Fatalf("code = %q, want invalid_input", out["code"])
	}
}

func TestUploadWithoutListingID(t *testing.T) {
	// Pre-creation uploads have no listing yet: listing_id is optional and
	// must pass through as empty instead of being rejected.
	svc := &mockService{media: &model.Media{ID: "med-1", Status: model.StatusProcessed}}
	h := handler.New(svc)
	rec := doMultipart(t, newMux(h), "user-1", "", "file", "photo.jpg", []byte("fake-jpeg"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", rec.Code, rec.Body.String())
	}
	if svc.gotListingID != "" {
		t.Fatalf("listing id = %q, want empty", svc.gotListingID)
	}
}

func TestUploadInvalidMultipart(t *testing.T) {
	h := handler.New(&mockService{})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/media", strings.NewReader("not multipart at all"))
	req = sharedauth.WithUserID(req, "user-1")
	rec := httptest.NewRecorder()
	h.Upload(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if out := decodeError(t, rec); out["code"] != "invalid_input" {
		t.Fatalf("code = %q, want invalid_input", out["code"])
	}
}

func TestUploadOverSizeLimit(t *testing.T) {
	h := handler.New(&mockService{})
	big := bytes.Repeat([]byte("a"), 200<<20+1) // 200MB + 1
	rec := doMultipart(t, newMux(h), "user-1", "lst-1", "file", "big.mp4", big)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if out := decodeError(t, rec); out["code"] != "invalid_input" {
		t.Fatalf("code = %q, want invalid_input", out["code"])
	}
}

func TestUploadRequiresAuth(t *testing.T) {
	h := handler.New(&mockService{})
	rec := doMultipart(t, newMux(h), "", "lst-1", "file", "photo.jpg", []byte("fake-jpeg"))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestUploadServiceError(t *testing.T) {
	svc := &mockService{err: sharederrors.ErrInvalidInput("boom")}
	h := handler.New(svc)
	rec := doMultipart(t, newMux(h), "user-1", "lst-1", "file", "photo.jpg", []byte("fake-jpeg"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if out := decodeError(t, rec); out["code"] != "invalid_input" {
		t.Fatalf("code = %q, want invalid_input", out["code"])
	}
}

func TestGetMedia(t *testing.T) {
	svc := &mockService{media: &model.Media{ID: "med-1", ListingID: "lst-1", OrigKey: "orig/med-1", Status: model.StatusProcessed}}
	h := handler.New(svc)
	mux := newMux(h)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/media/med-1/meta", nil)
	req.Header.Set("Authorization", "Bearer "+mustToken(t))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if svc.gotID != "med-1" {
		t.Fatalf("id = %q, want med-1", svc.gotID)
	}
	var out model.Media
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if out.ID != "med-1" || out.Status != model.StatusProcessed {
		t.Fatalf("unexpected media: %+v", out)
	}
}

func TestGetMediaMetaRequiresAuth(t *testing.T) {
	svc := &mockService{media: &model.Media{ID: "med-1", Status: model.StatusProcessed}}
	h := handler.New(svc)
	rec := doGet(t, newMux(h), "med-1/meta")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestContentServesDefaultVariant(t *testing.T) {
	h := handler.New(&mockService{})
	rec := doGet(t, newMux(h), "med-9")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/webp" {
		t.Fatalf("content type = %q, want image/webp", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc == "" {
		t.Fatal("missing Cache-Control header")
	}
	if body := rec.Body.String(); body != "webp-bytes-med-9" {
		t.Fatalf("body = %q", body)
	}
}

func TestContentNamedVariant(t *testing.T) {
	svc := &mockService{}
	h := handler.New(svc)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/media/med-9/thumb", nil)
	rec := httptest.NewRecorder()
	newMux(h).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if svc.gotSize != int64(len("thumb")) {
		t.Fatalf("size passthrough = %d, want %d", svc.gotSize, len("thumb"))
	}
}

func TestContentInvalidSize(t *testing.T) {
	h := handler.New(&mockService{err: sharederrors.ErrInvalidInput("bad size")})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/media/med-9/huge", nil)
	rec := httptest.NewRecorder()
	newMux(h).ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if out := decodeError(t, rec); out["code"] != "invalid_input" {
		t.Fatalf("code = %q, want invalid_input", out["code"])
	}
}

func TestContentNotFound(t *testing.T) {
	h := handler.New(&mockService{err: sharederrors.ErrNotFound})
	rec := doGet(t, newMux(h), "nope")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if out := decodeError(t, rec); out["code"] != "not_found" {
		t.Fatalf("code = %q, want not_found", out["code"])
	}
}

func TestGetMediaNotFound(t *testing.T) {
	svc := &mockService{err: sharederrors.ErrNotFound}
	h := handler.New(svc)
	rec := doGet(t, newMux(h), "nope")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if out := decodeError(t, rec); out["code"] != "not_found" {
		t.Fatalf("code = %q, want not_found", out["code"])
	}
}

func TestErrorMapping(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
		code string
	}{
		{"not found", sharederrors.ErrNotFound, http.StatusNotFound, "not_found"},
		{"conflict", sharederrors.ErrConflict, http.StatusConflict, "conflict"},
		{"invalid input", sharederrors.ErrInvalidInput("bad"), http.StatusBadRequest, "invalid_input"},
		{"internal", errors.New("boom"), http.StatusInternalServerError, "internal"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := handler.New(&mockService{err: tc.err})
			req := httptest.NewRequest(http.MethodGet, "/api/v1/media/x", nil)
			rec := httptest.NewRecorder()
			h.Get(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
			if out := decodeError(t, rec); out["code"] != tc.code {
				t.Fatalf("code = %q, want %q", out["code"], tc.code)
			}
		})
	}
}
