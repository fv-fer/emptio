// Package handler exposes the messaging REST API: conversations + messages.
package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/httphelper"
	"github.com/fv-fer/emptio/services/messaging-service/internal/model"
)

const defaultPageSize = 50

// Service is the handler's view of the messaging service.
type Service interface {
	CreateConversation(ctx context.Context, listingID, buyerID, sellerID string) (*model.Conversation, error)
	ListConversations(ctx context.Context, userID string) ([]*model.ConversationSummary, error)
	ListMessages(ctx context.Context, userID, conversationID string, limit, offset int) ([]*model.Message, error)
	SendMessage(ctx context.Context, userID, conversationID, text string) (*model.Message, error)
}

type Handler struct {
	svc Service
}

func New(svc Service) *Handler {
	return &Handler{svc: svc}
}

type createConversationReq struct {
	ListingID string `json:"listing_id"`
	SellerID  string `json:"seller_id"`
}

// CreateConversation handles POST /api/v1/conversations. The buyer comes from
// the JWT; the seller is supplied by the client.
func (h *Handler) CreateConversation(w http.ResponseWriter, r *http.Request) {
	var req createConversationReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httphelper.ErrorJSON(w, "invalid_input", "invalid JSON body", http.StatusBadRequest)
		return
	}
	buyerID := sharedauth.UserIDFromContext(r.Context())
	c, err := h.svc.CreateConversation(r.Context(), req.ListingID, buyerID, req.SellerID)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSONStatus(w, c, http.StatusCreated)
}

// ListConversations handles GET /api/v1/conversations.
func (h *Handler) ListConversations(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	list, err := h.svc.ListConversations(r.Context(), userID)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, list)
}

type sendMessageReq struct {
	Text string `json:"text"`
}

// SendMessage handles POST /api/v1/conversations/{id}/messages.
func (h *Handler) SendMessage(w http.ResponseWriter, r *http.Request) {
	var req sendMessageReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httphelper.ErrorJSON(w, "invalid_input", "invalid JSON body", http.StatusBadRequest)
		return
	}
	convID := r.PathValue("id")
	userID := sharedauth.UserIDFromContext(r.Context())
	m, err := h.svc.SendMessage(r.Context(), userID, convID, req.Text)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSONStatus(w, m, http.StatusCreated)
}

// ListMessages handles GET /api/v1/conversations/{id}/messages.
func (h *Handler) ListMessages(w http.ResponseWriter, r *http.Request) {
	convID := r.PathValue("id")
	userID := sharedauth.UserIDFromContext(r.Context())
	limit, offset := pagination(r)
	list, err := h.svc.ListMessages(r.Context(), userID, convID, limit, offset)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, list)
}

func pagination(r *http.Request) (limit, offset int) {
	limit = defaultPageSize
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			offset = n
		}
	}
	return limit, offset
}

func (h *Handler) writeError(w http.ResponseWriter, err error) {
	var appErr *sharederrors.AppError
	if errors.As(err, &appErr) {
		httphelper.ErrorJSON(w, string(appErr.Code), appErr.Message, appErr.HTTPStatus())
		return
	}
	httphelper.ErrorJSON(w, string(sharederrors.ErrCodeInternal), "internal", http.StatusInternalServerError)
}
