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
	"time"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/messaging-service/internal/handler"
	"github.com/fv-fer/emptio/services/messaging-service/internal/model"
)

// mockService implements handler.Service.
type mockService struct {
	conv          *model.Conversation
	convs         []*model.ConversationSummary
	msgs          []*model.Message
	att           *model.Attachment
	attURL        string
	attBytes      []byte
	attCT         string
	err           error
	gotUserID     string
	gotConvID     string
	gotText       string
	gotAttID      string
	gotKind       string
	gotListingID  *string
	gotListing    string
	gotSeller     string
	gotSize       string
	gotUploadCT   string
	unread        *model.UnreadTotal
	markReadCalls int
	// The conversation list's page, as the handler parsed it.
	gotLimit    int
	gotBefore   *time.Time
	gotBeforeID string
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

func (m *mockService) MarkRead(_ context.Context, _, _ string) error {
	m.markReadCalls++
	return m.err
}

func (m *mockService) Unread(_ context.Context, _ string) (*model.UnreadTotal, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.unread, nil
}

func (m *mockService) ListConversations(_ context.Context, userID string, limit int, before *time.Time, beforeID string) ([]*model.ConversationSummary, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID = userID
	m.gotLimit = limit
	m.gotBefore = before
	m.gotBeforeID = beforeID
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

func (m *mockService) SendMessage(_ context.Context, userID, conversationID, text, attachmentID, kind string, listingID *string) (*model.Message, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID = userID
	m.gotConvID = conversationID
	m.gotText = text
	m.gotAttID = attachmentID
	m.gotKind = kind
	m.gotListingID = listingID
	if len(m.msgs) == 0 {
		// Stand in for the service's default so the response assertions below
		// see the shape a real client gets.
		if kind == "" {
			kind = model.MessageKindText
		}
		m.msgs = []*model.Message{{ID: "m-1", ConversationID: conversationID, SenderID: userID, Text: text, Kind: kind, ListingID: listingID}}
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
	mux.Handle("GET /api/v1/conversations/unread", protected(http.HandlerFunc(h.Unread)))
	mux.Handle("POST /api/v1/conversations/{id}/read", protected(http.HandlerFunc(h.MarkRead)))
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

// messageBody decodes a response into a raw map, so a test can tell an absent
// field from an empty one.
func messageBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return body
}

// A POST without a kind is an ordinary message: the handler forwards the empty
// default and the payload says text with no listing attached.
func TestSendMessageDefaultsToTextKind(t *testing.T) {
	svc := &mockService{}
	mux := newMux(handler.New(svc))
	rec := doJSON(t, mux, "POST", "/api/v1/conversations/c-1/messages", `{"text":"hi"}`, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body %s", rec.Code, rec.Body.String())
	}
	if svc.gotKind != "" || svc.gotListingID != nil {
		t.Fatalf("forwarded kind=%q listing=%v, want the empty default", svc.gotKind, svc.gotListingID)
	}
	body := messageBody(t, rec)
	if body["kind"] != model.MessageKindText {
		t.Fatalf("kind = %v, want %q", body["kind"], model.MessageKindText)
	}
	if _, ok := body["listing_id"]; ok {
		t.Fatalf("ordinary message carries listing_id: %v", body)
	}
}

// A sale-confirmation request reaches the service with its kind and listing,
// and comes back on the created message — this pair is what the chat reads to
// draw the "confirm this sale" button.
func TestSendMessageSaleConfirmation(t *testing.T) {
	svc := &mockService{}
	mux := newMux(handler.New(svc))
	rec := doJSON(t, mux, "POST", "/api/v1/conversations/c-1/messages",
		`{"text":"potvrdite kupnju","kind":"sale_confirmation","listing_id":"lst-7"}`, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body %s", rec.Code, rec.Body.String())
	}
	if svc.gotKind != model.MessageKindSaleConfirmation {
		t.Fatalf("forwarded kind = %q", svc.gotKind)
	}
	if svc.gotListingID == nil || *svc.gotListingID != "lst-7" {
		t.Fatalf("forwarded listing_id = %v", svc.gotListingID)
	}
	body := messageBody(t, rec)
	if body["kind"] != model.MessageKindSaleConfirmation || body["listing_id"] != "lst-7" {
		t.Fatalf("created message = %v, want kind + listing_id", body)
	}
}

// The kind/listing_id rules themselves live in the service (tests/service);
// what the endpoint owes a client is the 400 invalid_input envelope for them.
func TestSendMessageKindErrorMapsTo400(t *testing.T) {
	svc := &mockService{err: sharederrors.ErrInvalidInput("listing_id is only allowed on a sale_confirmation message")}
	mux := newMux(handler.New(svc))
	rec := doJSON(t, mux, "POST", "/api/v1/conversations/c-1/messages",
		`{"text":"hi","listing_id":"lst-1"}`, true)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body %s", rec.Code, rec.Body.String())
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["code"] != string(sharederrors.ErrCodeInvalidInput) {
		t.Fatalf("code = %q, want invalid_input", body["code"])
	}
}

// TestUnreadRouteAnswersTheBadge: the nav polls this on every page, so the shape
// matters as much as the number — a total plus the per-conversation breakdown.
func TestUnreadRouteAnswersTheBadge(t *testing.T) {
	svc := &mockService{unread: &model.UnreadTotal{
		Total:          3,
		ByConversation: map[string]int{"conv-1": 2, "conv-2": 1},
	}}
	h := handler.New(svc)
	rec := doJSON(t, newMux(h), http.MethodGet, "/api/v1/conversations/unread", "", true)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var out model.UnreadTotal
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.Total != 3 || out.ByConversation["conv-1"] != 2 {
		t.Fatalf("unread = %+v", out)
	}
}

// TestMarkReadRouteClearsOneConversation: the answer is the count for THAT
// conversation (zero), so a client can clear its badge without guessing.
func TestMarkReadRouteClearsOneConversation(t *testing.T) {
	svc := &mockService{}
	h := handler.New(svc)
	rec := doJSON(t, newMux(h), http.MethodPost, "/api/v1/conversations/conv-1/read", "", true)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var out map[string]int
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out["unread_count"] != 0 {
		t.Fatalf("unread_count = %d, want 0", out["unread_count"])
	}
	if svc.markReadCalls != 1 {
		t.Fatalf("mark read called %d times, want 1", svc.markReadCalls)
	}
}
