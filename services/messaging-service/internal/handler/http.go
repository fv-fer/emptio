// Package handler exposes the messaging REST API: conversations + messages.
package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/httphelper"
	"github.com/fv-fer/emptio/services/messaging-service/internal/model"
)

const defaultPageSize = 50

// maxUploadBytes caps attachment uploads (same limit as media-service).
const maxUploadBytes = 200 << 20

// Service is the handler's view of the messaging service.
type Service interface {
	CreateConversation(ctx context.Context, listingID, buyerID, sellerID string) (*model.Conversation, error)
	ListConversations(ctx context.Context, userID string, limit int, before *time.Time, beforeID string) ([]*model.ConversationSummary, error)
	MarkRead(ctx context.Context, userID, conversationID string) error
	Unread(ctx context.Context, userID string) (*model.UnreadTotal, error)
	ListMessages(ctx context.Context, userID, conversationID string, limit, offset int) ([]*model.Message, error)
	SendMessage(ctx context.Context, userID, conversationID, text, attachmentID, kind string, listingID *string) (*model.Message, error)
	UploadAttachment(ctx context.Context, userID, conversationID string, src io.Reader, contentType string) (*model.Attachment, error)
	AttachmentURL(ctx context.Context, userID, conversationID, attID, size string) (string, error)
	AttachmentBytes(ctx context.Context, userID, conversationID, attID, size string) ([]byte, string, error)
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

// ListConversations handles GET /api/v1/conversations: one page, most recent
// activity first.
//
// ?limit= caps the page (default 50, max 200) and
// ?before_activity_at=&before_id= walk to the next one — the keyset cursor the
// listings browse already uses, so page 20 costs what page 1 costs and the order
// cannot shift under the reader while they scroll.
//
// The cursor is the row's ACTIVITY time (its newest message, or its creation for
// an empty thread), not its creation: the list is ordered by activity, so a
// cursor on creation would skip conversations that were quiet at the top of the
// previous page and then answered. `ConversationSummary.last_message_at` is that
// value, which is what a client passes back.
func (h *Handler) ListConversations(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	q := r.URL.Query()
	var limit int
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			httphelper.ErrorJSON(w, "invalid_input", "limit must be a positive integer", http.StatusBadRequest)
			return
		}
		limit = n
	}
	var before *time.Time
	if raw := q.Get("before_activity_at"); raw != "" {
		at, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			httphelper.ErrorJSON(w, "invalid_input", "before_activity_at must be an RFC3339 timestamp", http.StatusBadRequest)
			return
		}
		before = &at
	}
	list, err := h.svc.ListConversations(r.Context(), userID, limit, before, q.Get("before_id"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	if list == nil {
		list = []*model.ConversationSummary{}
	}
	_ = httphelper.EncodeJSON(w, list)
}

type sendMessageReq struct {
	Text         string `json:"text"`
	AttachmentID string `json:"attachment_id"`
	// Kind is "text" (default) or "sale_confirmation".
	Kind string `json:"kind"`
	// ListingID is a pointer so "absent/null" stays distinct from a listing:
	// only a sale_confirmation may carry one.
	ListingID *string `json:"listing_id"`
}

// MarkRead handles POST /api/v1/conversations/{id}/read: the caller has read the
// thread. Answers 200 with the (now zero) unread count for that conversation, so
// a client can clear its badge without guessing.
func (h *Handler) MarkRead(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	if err := h.svc.MarkRead(r.Context(), userID, r.PathValue("id")); err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, map[string]int{"unread_count": 0})
}

// Unread handles GET /api/v1/conversations/unread: the nav badge's one number,
// plus the per-conversation breakdown. Cheap enough to poll (one indexed query
// over the caller's conversations), which is what makes a badge on every page
// possible without a socket.
func (h *Handler) Unread(w http.ResponseWriter, r *http.Request) {
	userID := sharedauth.UserIDFromContext(r.Context())
	total, err := h.svc.Unread(r.Context(), userID)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, total)
}

// SendMessage handles POST /api/v1/conversations/{id}/messages. `kind` +
// `listing_id` post a sale-confirmation request: the chat draws a "confirm
// this sale" button on that message and the confirmation itself is recorded by
// the listings service.
func (h *Handler) SendMessage(w http.ResponseWriter, r *http.Request) {
	var req sendMessageReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httphelper.ErrorJSON(w, "invalid_input", "invalid JSON body", http.StatusBadRequest)
		return
	}
	convID := r.PathValue("id")
	userID := sharedauth.UserIDFromContext(r.Context())
	m, err := h.svc.SendMessage(r.Context(), userID, convID, req.Text, req.AttachmentID, req.Kind, req.ListingID)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSONStatus(w, m, http.StatusCreated)
}

// UploadAttachment handles POST /api/v1/conversations/{id}/attachments
// (multipart form with a "file" field).
func (h *Handler) UploadAttachment(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		httphelper.ErrorJSON(w, "invalid_input", "invalid multipart form", http.StatusBadRequest)
		return
	}
	convID := r.PathValue("id")
	userID := sharedauth.UserIDFromContext(r.Context())
	file, header, err := r.FormFile("file")
	if err != nil {
		httphelper.ErrorJSON(w, "invalid_input", "file is required", http.StatusBadRequest)
		return
	}
	defer file.Close()
	att, err := h.svc.UploadAttachment(r.Context(), userID, convID, file, header.Header.Get("Content-Type"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSONStatus(w, att, http.StatusCreated)
}

// AttachmentURL handles GET /api/v1/conversations/{id}/attachments/{attID}/{size}.
func (h *Handler) AttachmentURL(w http.ResponseWriter, r *http.Request) {
	convID, attID, size := r.PathValue("id"), r.PathValue("attID"), r.PathValue("size")
	userID := sharedauth.UserIDFromContext(r.Context())
	url, err := h.svc.AttachmentURL(r.Context(), userID, convID, attID, size)
	if err != nil {
		h.writeError(w, err)
		return
	}
	_ = httphelper.EncodeJSON(w, map[string]string{"url": url})
}

// AttachmentBytes handles GET /api/v1/conversations/{id}/attachments/{attID}/{size}/raw
// and streams the object bytes (JWT-protected; browsers fetch images through
// the gateway because presigned MinIO URLs are docker-network only).
func (h *Handler) AttachmentBytes(w http.ResponseWriter, r *http.Request) {
	convID, attID, size := r.PathValue("id"), r.PathValue("attID"), r.PathValue("size")
	userID := sharedauth.UserIDFromContext(r.Context())
	body, contentType, err := h.svc.AttachmentBytes(r.Context(), userID, convID, attID, size)
	if err != nil {
		h.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(body)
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
