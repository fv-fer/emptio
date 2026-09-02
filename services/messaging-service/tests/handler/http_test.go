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
	"net/textproto"
	"strings"
	"testing"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/messaging-service/internal/handler"
	"github.com/fv-fer/emptio/services/messaging-service/internal/model"
)

// mockService implements handler.Service.
type mockService struct {
	conv        *model.Conversation
	convs       []*model.ConversationSummary
	msgs        []*model.Message
	att         *model.Attachment
	attURL      string
	attBytes    []byte
	attCT       string
	err         error
	gotUserID   string
	gotConvID   string
	gotText     string
	gotAttID    string
	gotListing  string
	gotSeller   string
	gotSize     string
	gotUploadCT string
}

func (m *mockService) CreateConversation(_ context.Context, listingID, buyerID, sellerID string) (*model.Conversation, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotListing = listingID
	m.gotSeller = sellerID
	if m.conv == nil {
		m.conv = &model.Conversation{ID: "c-1", ListingID: listingID, BuyerID: buyerID, SellerID: sellerID}
	}
	return m.conv, nil
}

func (m *mockService) ListConversations(_ context.Context, userID string) ([]*model.ConversationSummary, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID = userID
	return m.convs, nil
}

func (m *mockService) ListMessages(_ context.Context, userID, conversationID string, _ int, _ int) ([]*model.Message, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID = userID
	m.gotConvID = conversationID
	return m.msgs, nil
}

func (m *mockService) SendMessage(_ context.Context, userID, conversationID, text, attachmentID string) (*model.Message, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID = userID
	m.gotConvID = conversationID
	m.gotText = text
	m.gotAttID = attachmentID
	if len(m.msgs) == 0 {
		m.msgs = []*model.Message{{ID: "m-1", ConversationID: conversationID, SenderID: userID, Text: text}}
	}
	return m.msgs[0], nil
}

func (m *mockService) UploadAttachment(_ context.Context, userID, conversationID string, _ io.Reader, contentType string) (*model.Attachment, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID = userID
	m.gotConvID = conversationID
	m.gotUploadCT = contentType
	if m.att == nil {
		m.att = &model.Attachment{ID: "att-1", Type: "image", Keys: map[string]string{"thumb": "chat/c-1/att-1/thumb.webp"}, ContentType: contentType}
	}
	return m.att, nil
}

func (m *mockService) AttachmentURL(_ context.Context, userID, conversationID, attID, size string) (string, error) {
	if m.err != nil {
		return "", m.err
	}
	m.gotUserID = userID
	m.gotConvID = conversationID
	m.gotAttID = attID
	m.gotSize = size
	return m.attURL, nil
}

func (m *mockService) AttachmentBytes(_ context.Context, userID, conversationID, attID, size string) ([]byte, string, error) {
	if m.err != nil {
		return nil, "", m.err
	}
	m.gotUserID = userID
	m.gotConvID = conversationID
	m.gotAttID = attID
	m.gotSize = size
	return m.attBytes, m.attCT, nil
}

func newMux(h *handler.Handler) *http.ServeMux {
	mux := http.NewServeMux()
	protected := sharedauth.AuthMiddleware("test-secret")
	mux.Handle("POST /api/v1/conversations", protected(http.HandlerFunc(h.CreateConversation)))
	mux.Handle("GET /api/v1/conversations", protected(http.HandlerFunc(h.ListConversations)))
	mux.Handle("POST /api/v1/conversations/{id}/messages", protected(http.HandlerFunc(h.SendMessage)))
	mux.Handle("GET /api/v1/conversations/{id}/messages", protected(http.HandlerFunc(h.ListMessages)))
	mux.Handle("POST /api/v1/conversations/{id}/attachments", protected(http.HandlerFunc(h.UploadAttachment)))
	mux.Handle("GET /api/v1/conversations/{id}/attachments/{attID}/{size}", protected(http.HandlerFunc(h.AttachmentURL)))
	mux.Handle("GET /api/v1/conversations/{id}/attachments/{attID}/{size}/raw", protected(http.HandlerFunc(h.AttachmentBytes)))
	return mux
}

func doJSON(t *testing.T, mux *http.ServeMux, method, path, body string, withUser bool) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != "" {
		buf.WriteString(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if withUser {
		access, _, err := sharedauth.GenerateTokensBasic("test-secret", "user-1")
		if err != nil {
			t.Fatalf("token: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+access)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestCreateConversationSuccess(t *testing.T) {
	svc := &mockService{}
	mux := newMux(handler.New(svc))

	rec := doJSON(t, mux, "POST", "/api/v1/conversations", `{"listing_id":"lst-1","seller_id":"seller-1"}`, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body %s", rec.Code, rec.Body.String())
	}
	if svc.gotListing != "lst-1" || svc.gotSeller != "seller-1" {
		t.Fatalf("got listing=%q seller=%q", svc.gotListing, svc.gotSeller)
	}
	var resp model.Conversation
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.BuyerID != "user-1" {
		t.Fatalf("buyer = %q, want user-1 (from JWT)", resp.BuyerID)
	}
}

func TestCreateConversationRequiresAuth(t *testing.T) {
	svc := &mockService{}
	mux := newMux(handler.New(svc))
	rec := doJSON(t, mux, "POST", "/api/v1/conversations", `{"listing_id":"l","seller_id":"s"}`, false)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestCreateConversationBadJSON(t *testing.T) {
	svc := &mockService{}
	mux := newMux(handler.New(svc))
	rec := doJSON(t, mux, "POST", "/api/v1/conversations", `{not-json`, true)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestCreateConversationConflict(t *testing.T) {
	svc := &mockService{err: sharederrors.ErrConflict}
	mux := newMux(handler.New(svc))
	rec := doJSON(t, mux, "POST", "/api/v1/conversations", `{"listing_id":"l","seller_id":"s"}`, true)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", rec.Code)
	}
}

func TestListConversations(t *testing.T) {
	svc := &mockService{convs: []*model.ConversationSummary{
		{Conversation: model.Conversation{ID: "c-1", ListingID: "l-1", BuyerID: "user-1", SellerID: "s"}},
	}}
	mux := newMux(handler.New(svc))
	rec := doJSON(t, mux, "GET", "/api/v1/conversations", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var list []*model.ConversationSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list) != 1 || list[0].ID != "c-1" {
		t.Fatalf("list = %+v", list)
	}
}

func TestSendMessageSuccess(t *testing.T) {
	svc := &mockService{}
	mux := newMux(handler.New(svc))
	rec := doJSON(t, mux, "POST", "/api/v1/conversations/c-1/messages", `{"text":"hi"}`, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body %s", rec.Code, rec.Body.String())
	}
	if svc.gotConvID != "c-1" || svc.gotText != "hi" || svc.gotUserID != "user-1" {
		t.Fatalf("got conv=%q text=%q user=%q", svc.gotConvID, svc.gotText, svc.gotUserID)
	}
}

func TestSendMessageNotFound(t *testing.T) {
	svc := &mockService{err: sharederrors.ErrNotFound}
	mux := newMux(handler.New(svc))
	rec := doJSON(t, mux, "POST", "/api/v1/conversations/nope/messages", `{"text":"hi"}`, true)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestListMessages(t *testing.T) {
	svc := &mockService{msgs: []*model.Message{{ID: "m-1", ConversationID: "c-1", SenderID: "user-1", Text: "hi"}}}
	mux := newMux(handler.New(svc))
	rec := doJSON(t, mux, "GET", "/api/v1/conversations/c-1/messages", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if svc.gotConvID != "c-1" || svc.gotUserID != "user-1" {
		t.Fatalf("got conv=%q user=%q", svc.gotConvID, svc.gotUserID)
	}
}

func TestInternalErrorMapping(t *testing.T) {
	svc := &mockService{err: errors.New("boom")}
	mux := newMux(handler.New(svc))
	rec := doJSON(t, mux, "GET", "/api/v1/conversations", "", true)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
}

// doMultipartUpload builds a multipart request with a file field.
func doMultipartUpload(t *testing.T, mux *http.ServeMux, path string, withUser bool) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	hdr := make(textproto.MIMEHeader)
	hdr.Set("Content-Disposition", `form-data; name="file"; filename="photo.jpg"`)
	hdr.Set("Content-Type", "image/jpeg")
	fw, err := mw.CreatePart(hdr)
	if err != nil {
		t.Fatalf("form part: %v", err)
	}
	if _, err := io.Copy(fw, strings.NewReader("fake-jpeg")); err != nil {
		t.Fatalf("copy: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if withUser {
		access, _, err := sharedauth.GenerateTokensBasic("test-secret", "user-1")
		if err != nil {
			t.Fatalf("token: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+access)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestUploadAttachmentSuccess(t *testing.T) {
	svc := &mockService{}
	mux := newMux(handler.New(svc))
	rec := doMultipartUpload(t, mux, "/api/v1/conversations/c-1/attachments", true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body %s", rec.Code, rec.Body.String())
	}
	if svc.gotConvID != "c-1" || svc.gotUserID != "user-1" {
		t.Fatalf("got conv=%q user=%q", svc.gotConvID, svc.gotUserID)
	}
	if !strings.HasPrefix(svc.gotUploadCT, "image/") {
		t.Fatalf("content type = %q, want image/*", svc.gotUploadCT)
	}
	var resp model.Attachment
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.ID != "att-1" || len(resp.Keys) == 0 {
		t.Fatalf("attachment = %+v", resp)
	}
}

func TestUploadAttachmentRequiresFile(t *testing.T) {
	svc := &mockService{}
	mux := newMux(handler.New(svc))
	rec := doJSON(t, mux, "POST", "/api/v1/conversations/c-1/attachments", `{}`, true)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (no multipart file)", rec.Code)
	}
}

func TestUploadAttachmentNotFound(t *testing.T) {
	svc := &mockService{err: sharederrors.ErrNotFound}
	mux := newMux(handler.New(svc))
	rec := doMultipartUpload(t, mux, "/api/v1/conversations/nope/attachments", true)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestAttachmentURLPresign(t *testing.T) {
	svc := &mockService{attURL: "https://minio.example/chat/..."}
	mux := newMux(handler.New(svc))
	rec := doJSON(t, mux, "GET", "/api/v1/conversations/c-1/attachments/att-1/thumb", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if svc.gotAttID != "att-1" || svc.gotSize != "thumb" || svc.gotConvID != "c-1" {
		t.Fatalf("got att=%q size=%q conv=%q", svc.gotAttID, svc.gotSize, svc.gotConvID)
	}
	var resp map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !strings.HasPrefix(resp["url"], "https://") {
		t.Fatalf("url = %q", resp["url"])
	}
}

func TestAttachmentURLNotFound(t *testing.T) {
	svc := &mockService{err: sharederrors.ErrNotFound}
	mux := newMux(handler.New(svc))
	rec := doJSON(t, mux, "GET", "/api/v1/conversations/c-1/attachments/nope/thumb", "", true)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestAttachmentBytesRaw(t *testing.T) {
	svc := &mockService{attBytes: []byte("WEBPBYTES"), attCT: "image/webp"}
	mux := newMux(handler.New(svc))
	rec := doJSON(t, mux, "GET", "/api/v1/conversations/c-1/attachments/att-1/thumb/raw", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if svc.gotAttID != "att-1" || svc.gotSize != "thumb" || svc.gotConvID != "c-1" {
		t.Fatalf("got att=%q size=%q conv=%q", svc.gotAttID, svc.gotSize, svc.gotConvID)
	}
	if rec.Body.String() != "WEBPBYTES" {
		t.Fatalf("body = %q", rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/webp" {
		t.Fatalf("content-type = %q", ct)
	}
}

func TestSendMessageWithAttachmentID(t *testing.T) {
	svc := &mockService{}
	mux := newMux(handler.New(svc))
	rec := doJSON(t, mux, "POST", "/api/v1/conversations/c-1/messages", `{"text":"photo","attachment_id":"att-1"}`, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201", rec.Code)
	}
	if svc.gotAttID != "att-1" || svc.gotText != "photo" {
		t.Fatalf("got att=%q text=%q", svc.gotAttID, svc.gotText)
	}
}
