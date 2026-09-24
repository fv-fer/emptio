// Package service holds messaging business logic: conversation creation,
// ownership checks, message persistence + event publishing + Redis fanout.
package service

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/idgen"
	sharedmedia "github.com/fv-fer/emptio/internal/pkg/media"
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
	ListConversationsPage(ctx context.Context, userID string, limit int, before *time.Time, beforeID string) ([]*model.Conversation, error)
	LastMessages(ctx context.Context, conversationIDs []string) (map[string]*model.Message, error)
	IsParticipant(ctx context.Context, id, userID string) (bool, error)
	MarkRead(ctx context.Context, conversationID, userID string, at time.Time) error
	UnreadCounts(ctx context.Context, userID string) (map[string]int, error)
	LastMessage(ctx context.Context, conversationID string) (*model.Message, error)
	CreateMessage(ctx context.Context, m *model.Message) error
	ListMessages(ctx context.Context, conversationID string, limit, offset int) ([]*model.Message, error)
	CreateAttachment(ctx context.Context, a *model.Attachment, conversationID string) error
	GetAttachment(ctx context.Context, id string) (*model.Attachment, error)
	IsAttachmentInConversation(ctx context.Context, attID, conversationID string) (bool, error)
	// The reservation projection: which listing is held, by whom, until when.
	// It is written only by this service's consumer of
	// listings.reservation_changed, and read on the two write paths.
	UpsertReservation(ctx context.Context, listingID, reservationID, buyerID, sellerID string, endsAt time.Time) error
	DeleteReservation(ctx context.Context, listingID string) (bool, error)
	ActiveHold(ctx context.Context, listingID string) (string, bool, error)
	PruneExpiredReservations(ctx context.Context, olderThan time.Time) (int, error)
}

type Publisher interface {
	PublishCreated(ctx context.Context, evt model.MessageCreatedEvent) error
}

// Storage is the MinIO surface for attachment objects.
type Storage interface {
	EnsureBucket(ctx context.Context, bucket string) error
	Put(ctx context.Context, bucket, key string, r io.Reader, size int64, contentType string) error
	Get(ctx context.Context, bucket, key string) ([]byte, error)
	PresignedURL(ctx context.Context, bucket, key string, ttl time.Duration) (string, error)
}

type Service struct {
	repo      Repository
	pub       Publisher
	redis     RedisPubSub
	storage   Storage
	processor sharedmedia.Processor
	logger    *slog.Logger
}

const (
	bucketChat = "chat"
	presignTTL = 24 * time.Hour
)

func New(repo Repository, pub Publisher, rds RedisPubSub, storage Storage, processor sharedmedia.Processor, logger *slog.Logger) *Service {
	return &Service{repo: repo, pub: pub, redis: rds, storage: storage, processor: processor, logger: logger}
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
	// An accepted hold closes the listing to every other buyer, threads that
	// already exist included — the composer's disabled state is a courtesy, and a
	// POST that arrives anyway must be refused.
	if err := s.freezeRefusal(ctx, listingID, buyerID, sellerID); err != nil {
		return nil, err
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

// The conversation list's page: 50 fits a phone screen twice over, and 200 is the
// ceiling a client may ask for, so one request cannot drag a long-running seller's
// whole history through the gateway.
const (
	defaultConversationPage = 50
	maxConversationPage     = 200
)

// ListConversations returns one page of the caller's conversations, newest first,
// each with its last message and its unread count. A fixed number of queries —
// this is the screen a seller opens most, see docs/flows/chat-and-reservations.md.
func (s *Service) ListConversations(ctx context.Context, userID string, limit int, before *time.Time, beforeID string) ([]*model.ConversationSummary, error) {
	if limit <= 0 || limit > maxConversationPage {
		limit = defaultConversationPage
	}
	convs, err := s.repo.ListConversationsPage(ctx, userID, limit, before, beforeID)
	if err != nil {
		return nil, err
	}
	return s.summaries(ctx, userID, convs)
}

// summaries decorates conversations with their last message and unread count.
func (s *Service) summaries(ctx context.Context, userID string, convs []*model.Conversation) ([]*model.ConversationSummary, error) {
	ids := make([]string, 0, len(convs))
	for _, c := range convs {
		ids = append(ids, c.ID)
	}
	unread, err := s.repo.UnreadCounts(ctx, userID)
	if err != nil {
		return nil, err
	}
	last, err := s.repo.LastMessages(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]*model.ConversationSummary, 0, len(convs))
	for _, c := range convs {
		out = append(out, &model.ConversationSummary{
			Conversation:  *c,
			LastMessage:   last[c.ID],
			LastMessageAt: activityAt(c, last[c.ID]),
			UnreadCount:   unread[c.ID],
		})
	}
	return out, nil
}

// activityAt is when a conversation last moved — the expression the list is
// ordered and paged by, computed from the row rather than taken from SQL so the
// two cannot drift: a thread nobody wrote in moved when it was created.
func activityAt(c *model.Conversation, last *model.Message) time.Time {
	if last != nil {
		return last.CreatedAt
	}
	return c.CreatedAt
}

// MarkRead records that the caller has read a conversation. Participants only —
// anybody else gets a not-found, never a 403, the same rule as every read here.
// Idempotent by construction: the marker only ever moves forward.
func (s *Service) MarkRead(ctx context.Context, userID, conversationID string) error {
	ok, err := s.repo.IsParticipant(ctx, conversationID, userID)
	if err != nil {
		return err
	}
	if !ok {
		return sharederrors.ErrNotFound
	}
	return s.repo.MarkRead(ctx, conversationID, userID, time.Now().UTC())
}

// Unread is what the nav badge polls: one total, plus the per-conversation
// breakdown so the messages page can render its list from the same answer if it
// wants to.
func (s *Service) Unread(ctx context.Context, userID string) (*model.UnreadTotal, error) {
	counts, err := s.repo.UnreadCounts(ctx, userID)
	if err != nil {
		return nil, err
	}
	total := 0
	for _, n := range counts {
		total += n
	}
	return &model.UnreadTotal{Total: total, ByConversation: counts}, nil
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

// ── the reservation freeze: an accepted hold closes the listing to every other
// buyer, the check is on the thread's LISTING, and it fails open — see
// docs/flows/chat-and-reservations.md.

// freezeMessage is what a blocked buyer is told: one sentence, in Croatian,
// naming the reason rather than the mechanism.
const freezeMessage = "oglas je rezerviran; kontakt je moguć samo kupcu koji je rezervirao"
