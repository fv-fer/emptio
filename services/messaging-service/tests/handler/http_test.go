package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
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
	err         error
	gotUserID   string
	gotConvID   string
	gotText     string
	gotListing  string
	gotSeller   string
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

func (m *mockService) SendMessage(_ context.Context, userID, conversationID, text string) (*model.Message, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.gotUserID = userID
	m.gotConvID = conversationID
	m.gotText = text
	if len(m.msgs) == 0 {
		m.msgs = []*model.Message{{ID: "m-1", ConversationID: conversationID, SenderID: userID, Text: text}}
	}
	return m.msgs[0], nil
}

func newMux(h *handler.Handler) *http.ServeMux {
	mux := http.NewServeMux()
	protected := sharedauth.AuthMiddleware("test-secret")
	mux.Handle("POST /api/v1/conversations", protected(http.HandlerFunc(h.CreateConversation)))
	mux.Handle("GET /api/v1/conversations", protected(http.HandlerFunc(h.ListConversations)))
	mux.Handle("POST /api/v1/conversations/{id}/messages", protected(http.HandlerFunc(h.SendMessage)))
	mux.Handle("GET /api/v1/conversations/{id}/messages", protected(http.HandlerFunc(h.ListMessages)))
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
		access, _, err := sharedauth.GenerateTokens("test-secret", "user-1")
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
