// Package ws implements the chat WebSocket endpoint. Fanout is Redis-only:
// messages and typing indicators are published to per-conversation channels
// and every connected participant relays them. Kafka messages.created is the
// durable log, consumed by other services (not used for fanout here).
package ws

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/coder/websocket"
	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	"github.com/fv-fer/emptio/internal/pkg/httphelper"
	"github.com/fv-fer/emptio/services/messaging-service/internal/model"
	"github.com/fv-fer/emptio/services/messaging-service/internal/service"
	"github.com/redis/go-redis/v9"
)

// RedisPubSub is the go-redis surface the WS server needs.
type RedisPubSub interface {
	Publish(ctx context.Context, channel string, message any) *redis.IntCmd
	Subscribe(ctx context.Context, channels ...string) *Subscriber
}

// Subscriber wraps *redis.PubSub so the interface's Subscribe can return a
// type that is both mockable and satisfies the Channel/Close contract (Go
// does not allow covariant return types, hence the explicit adapter).
type Subscriber struct {
	ps *redis.PubSub
}

func (s *Subscriber) Channel() <-chan *redis.Message { return s.ps.Channel() }
func (s *Subscriber) Close() error                   { return s.ps.Close() }

// NewSubscriber wraps a live *redis.PubSub.
func NewSubscriber(ps *redis.PubSub) *Subscriber { return &Subscriber{ps: ps} }

// ChatService is the messaging service surface the WS handler needs.
type ChatService interface {
	ConversationIDs(ctx context.Context, userID string) ([]string, error)
	SendMessage(ctx context.Context, userID, conversationID, text, attachmentID, kind string, listingID *string) (*model.Message, error)
	RelayTyping(ctx context.Context, conversationID, senderID string)
}

// Handler serves GET /api/v1/ws?token=<access JWT>.
type Handler struct {
	secret string
	svc    ChatService
	redis  RedisPubSub
	logger *slog.Logger
}

func New(secret string, svc ChatService, rds RedisPubSub, logger *slog.Logger) *Handler {
	return &Handler{secret: secret, svc: svc, redis: rds, logger: logger}
}

// inboundFrame is what clients send over the socket.
type inboundFrame struct {
	Type           string `json:"type"` // "message" | "typing"
	ConversationID string `json:"conversation_id"`
	Text           string `json:"text,omitempty"`
	AttachmentID   string `json:"attachment_id,omitempty"`
}

// ServeHTTP validates the token, subscribes to the user's conversation
// channels, and relays messages/typing both ways.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	userID, err := sharedauth.ValidateToken(h.secret, token, sharedauth.TokenAccess)
	if err != nil {
		httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
		return
	}

	// coder/websocket rejects cross-origin handshakes by default (Origin !=
	// Host → 403). Browsers always send an Origin header and the gateway
	// proxies /api/v1/ws from a different host than the web app's origin,
	// so every browser client was rejected. Skipping the origin check is
	// safe here: the handshake is already gated by a valid access JWT above,
	// the stack's CORS policy is allow-all (internal/go/pkg/middleware), and
	// the gateway is the single public entry point.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.Close(websocket.StatusInternalError, "")

	ctx := r.Context()
	convIDs, err := h.svc.ConversationIDs(ctx, userID)
	if err != nil {
		h.logger.Error("ws conversation ids", "error", err, "user", userID)
		httphelper.ErrorJSON(w, "internal", "internal", http.StatusInternalServerError)
		return
	}
	channels := make([]string, 0, 2*len(convIDs))
	for _, cid := range convIDs {
		channels = append(channels, service.ChatChannel(cid), service.TypingChannel(cid))
	}
	sub := h.redis.Subscribe(ctx, channels...)
	defer sub.Close()

	// Relay: Redis → socket.
	go func() {
		for msg := range sub.Channel() {
			if err := conn.Write(ctx, websocket.MessageText, []byte(msg.Payload)); err != nil {
				return
			}
		}
	}()

	// Receive: socket → service (messages) / Redis (typing).
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return
			}
			// A normal close is not an error worth surfacing.
			var ce websocket.CloseError
			if errors.As(err, &ce) {
				return
			}
			return
		}
		var f inboundFrame
		if err := json.Unmarshal(data, &f); err != nil {
			h.logger.Warn("ws bad frame", "error", err)
			continue
		}
		switch f.Type {
		case "message":
			if f.ConversationID == "" || f.Text == "" {
				continue
			}
			// Persist + Kafka + Redis fanout all happen in the service; the
			// other participant receives it via their channel subscription.
			// Sockets carry plain chat text: a sale-confirmation request is
			// posted over REST by the seller's client, and reaches the buyer
			// here as a fanout frame carrying kind/listing_id.
			h.svc.SendMessage(ctx, userID, f.ConversationID, f.Text, f.AttachmentID, model.MessageKindText, nil)
		case "typing":
			if f.ConversationID == "" {
				continue
			}
			h.svc.RelayTyping(ctx, f.ConversationID, userID)
		default:
			h.logger.Warn("ws unknown frame type", "type", f.Type)
		}
	}
}
