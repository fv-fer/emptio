// Package service holds messaging business logic: conversation creation,
// ownership checks, message persistence + event publishing + Redis fanout.
package service

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/idgen"
	"github.com/fv-fer/emptio/services/messaging-service/internal/model"
	"github.com/redis/go-redis/v9"
)

// RedisPubSub is the go-redis surface the service needs for the chat fanout.
// Publish mirrors *redis.Client.Publish (returns *IntCmd).
type RedisPubSub interface {
	Publish(ctx context.Context, channel string, message any) *redis.IntCmd
}

type Repository interface {
	CreateConversation(ctx context.Context, c *model.Conversation) error
	GetConversation(ctx context.Context, id string) (*model.Conversation, error)
	ListConversations(ctx context.Context, userID string) ([]*model.Conversation, error)
	IsParticipant(ctx context.Context, id, userID string) (bool, error)
	LastMessage(ctx context.Context, conversationID string) (*model.Message, error)
	CreateMessage(ctx context.Context, m *model.Message) error
	ListMessages(ctx context.Context, conversationID string, limit, offset int) ([]*model.Message, error)
}

type Publisher interface {
	PublishCreated(ctx context.Context, evt model.MessageCreatedEvent) error
}

type Service struct {
	repo    Repository
	pub     Publisher
	redis   RedisPubSub
	logger  *slog.Logger
	chatTTL time.Duration
}

func New(repo Repository, pub Publisher, rds RedisPubSub, logger *slog.Logger) *Service {
	return &Service{repo: repo, pub: pub, redis: rds, logger: logger}
}

// ChatChannel is the Redis pub/sub channel for a conversation's live messages.
func ChatChannel(conversationID string) string { return "chat:" + conversationID }

// TypingChannel is the Redis pub/sub channel for typing indicators.
func TypingChannel(conversationID string) string { return "chat:" + conversationID + ":typing" }

// CreateConversation opens a buyer↔seller thread on a listing.
func (s *Service) CreateConversation(ctx context.Context, listingID, buyerID, sellerID string) (*model.Conversation, error) {
	if listingID == "" || sellerID == "" {
		return nil, sharederrors.ErrInvalidInput("listing_id and seller_id are required")
	}
	if buyerID == "" {
		return nil, sharederrors.ErrInvalidInput("buyer required")
	}
	if buyerID == sellerID {
		return nil, sharederrors.ErrInvalidInput("buyer and seller must differ")
	}
	c := &model.Conversation{
		ID:        idgen.NewID(),
		ListingID: listingID,
		BuyerID:   buyerID,
		SellerID:  sellerID,
		CreatedAt: time.Now().UTC(),
	}
	if err := s.repo.CreateConversation(ctx, c); err != nil {
		return nil, err
	}
	return c, nil
}

// ListConversations returns the user's conversations (buyer or seller) with
// their last message.
func (s *Service) ListConversations(ctx context.Context, userID string) ([]*model.ConversationSummary, error) {
	convs, err := s.repo.ListConversations(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]*model.ConversationSummary, 0, len(convs))
	for _, c := range convs {
		last, err := s.repo.LastMessage(ctx, c.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, &model.ConversationSummary{Conversation: *c, LastMessage: last})
	}
	return out, nil
}

// ListMessages returns a page of messages, but only to conversation
// participants (non-participants get a not-found).
func (s *Service) ListMessages(ctx context.Context, userID, conversationID string, limit, offset int) ([]*model.Message, error) {
	ok, err := s.repo.IsParticipant(ctx, conversationID, userID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, sharederrors.ErrNotFound
	}
	return s.repo.ListMessages(ctx, conversationID, limit, offset)
}

// ConversationIDs returns the IDs of all conversations the user participates
// in (used by the WS handler to subscribe to chat channels).
func (s *Service) ConversationIDs(ctx context.Context, userID string) ([]string, error) {
	convs, err := s.repo.ListConversations(ctx, userID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(convs))
	for _, c := range convs {
		ids = append(ids, c.ID)
	}
	return ids, nil
}

// SendMessage persists a message, publishes messages.created (logged, not
// fatal), and fans it out to the conversation's Redis chat channel.
func (s *Service) SendMessage(ctx context.Context, userID, conversationID, text string) (*model.Message, error) {
	if text == "" || strings.TrimSpace(text) == "" {
		return nil, sharederrors.ErrInvalidInput("text is required")
	}
	ok, err := s.repo.IsParticipant(ctx, conversationID, userID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, sharederrors.ErrNotFound
	}
	m := &model.Message{
		ID:             idgen.NewID(),
		ConversationID: conversationID,
		SenderID:       userID,
		Text:           text,
		CreatedAt:      time.Now().UTC(),
	}
	if err := s.repo.CreateMessage(ctx, m); err != nil {
		return nil, err
	}
	// Durable log: publish-after-commit, failures logged not fatal.
	if err := s.pub.PublishCreated(ctx, model.MessageCreatedEvent{
		ID:             m.ID,
		ConversationID: conversationID,
		SenderID:       userID,
		Text:           text,
		CreatedAt:      m.CreatedAt,
	}); err != nil {
		s.logger.Error("publish messages.created", "error", err, "id", m.ID)
	}
	// Live fanout: Redis pub/sub carries the message to both participants.
	payload, err := json.Marshal(map[string]any{
		"type":            "message",
		"id":              m.ID,
		"conversation_id": conversationID,
		"sender_id":       userID,
		"text":            text,
		"created_at":      m.CreatedAt.Unix(),
	})
	if err != nil {
		s.logger.Error("marshal chat payload", "error", err, "id", m.ID)
	} else if err := s.redis.Publish(ctx, ChatChannel(conversationID), string(payload)).Err(); err != nil {
		s.logger.Error("redis publish message", "error", err, "id", m.ID)
	}
	return m, nil
}

// RelayTyping forwards a typing indicator to the conversation's typing
// channel. Failures are logged, not fatal (typing is best-effort).
func (s *Service) RelayTyping(ctx context.Context, conversationID, senderID string) {
	payload, err := json.Marshal(map[string]any{
		"type":            "typing",
		"conversation_id": conversationID,
		"sender_id":       senderID,
	})
	if err != nil {
		s.logger.Error("marshal typing payload", "error", err)
		return
	}
	if err := s.redis.Publish(ctx, TypingChannel(conversationID), string(payload)).Err(); err != nil {
		s.logger.Error("redis publish typing", "error", err, "conversation_id", conversationID)
	}
}
