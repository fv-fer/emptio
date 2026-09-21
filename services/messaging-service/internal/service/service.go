// Package service holds messaging business logic: conversation creation,
// ownership checks, message persistence + event publishing + Redis fanout.
package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/idgen"
	sharedmedia "github.com/fv-fer/emptio/internal/pkg/media"
	"github.com/fv-fer/emptio/services/messaging-service/internal/consumer"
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
	// already exist included. This is the FIRST server-side gate this function
	// has ever had (it used to trust the client's seller_id entirely), and it is
	// here rather than in the handler for exactly that reason: the composer's
	// disabled state is a courtesy, and a POST that arrives anyway must be
	// refused.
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

// ListConversations returns the user's conversations (buyer or seller) with
// their last message.
// The conversation list's page. 50 is what fits on a phone screen twice over;
// 200 is the ceiling a client may ask for, so one request cannot drag the whole
// history of a long-running seller account through the gateway.
const (
	defaultConversationPage = 50
	maxConversationPage     = 200
)

// ListConversations returns one page of the caller's conversations, newest
// first, each with its last message and its unread count.
//
// Everything it needs is fetched in a fixed number of queries — the page, the
// counts and the last messages (one each) — because this is the screen a seller
// opens most: a per-conversation lookup made a 200-thread inbox cost 200 round
// trips for one page of it.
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

// activityAt is when a conversation last moved — the same expression the list is
// ordered and paged by (see the repository), computed from the row instead of
// taken from SQL so the two cannot drift: a thread nobody wrote in moved when it
// was created.
func activityAt(c *model.Conversation, last *model.Message) time.Time {
	if last != nil {
		return last.CreatedAt
	}
	return c.CreatedAt
}

// MarkRead records that the caller has read a conversation. Participants only —
// anybody else gets a not-found, never a 403, the same rule as every other read
// in this service. Idempotent by construction: the marker only ever moves
// forward.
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

// SendMessage persists a message (optionally joined to an uploaded
// attachment), publishes messages.created (logged, not fatal), and fans it
// out to the conversation's Redis chat channel.
//
// `kind` + `listingID` are the sale-confirmation marker: an ordinary message is
// text with no listing, a MessageKindSaleConfirmation message names the listing
// the recipient is asked to confirm. See messageKindFor.
func (s *Service) SendMessage(ctx context.Context, userID, conversationID, text, attachmentID, kind string, listingID *string) (*model.Message, error) {
	// Writing to a stranger is the other half of the abuse the verification gate
	// exists for (publishing a listing is the first). Reading everything stays
	// open to the account; only this write is refused, and the sentence says why.
	//
	// Its own error code, not a plain 403: the client that gets this one has a
	// move (trade the token in — the claim rides in it — and send again), and it
	// has to be able to tell this refusal from "that conversation is not yours".
	if present, verified := sharedauth.VerifiedFromContext(ctx); present && !verified {
		return nil, sharederrors.ErrEmailUnverified("potvrdite e-poštu prije slanja poruka")
	}
	if text == "" || strings.TrimSpace(text) == "" {
		return nil, sharederrors.ErrInvalidInput("text is required")
	}
	kind, err := messageKindFor(kind, listingID)
	if err != nil {
		return nil, err
	}
	ok, err := s.repo.IsParticipant(ctx, conversationID, userID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, sharederrors.ErrNotFound
	}
	// The freeze is on the THREAD's listing, not on the conversation: a hold
	// accepted after a buyer and a seller had been talking stops that buyer
	// mid-conversation, which is the whole point of promising the reserver that
	// nobody else can reach the seller about this ad. The seller is never
	// affected — they are the one who accepted.
	if conv, err := s.repo.GetConversation(ctx, conversationID); err != nil {
		// Fail open, like every other read of the projection.
		s.logger.Error("conversation lookup for the reservation check failed",
			"error", err, "conversation_id", conversationID)
	} else if conv != nil {
		if ferr := s.freezeRefusal(ctx, conv.ListingID, userID, conv.SellerID); ferr != nil {
			return nil, ferr
		}
	}
	m := &model.Message{
		ID:             idgen.NewID(),
		ConversationID: conversationID,
		SenderID:       userID,
		Text:           text,
		Kind:           kind,
		ListingID:      listingID,
		CreatedAt:      time.Now().UTC(),
	}
	if attachmentID != "" {
		att, err := s.loadAttachmentFor(ctx, conversationID, attachmentID)
		if err != nil {
			return nil, err
		}
		m.Attachment = att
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
		Attachment:     m.Attachment,
		CreatedAt:      m.CreatedAt,
	}); err != nil {
		s.logger.Error("publish messages.created", "error", err, "id", m.ID)
	}
	// Live fanout: Redis pub/sub carries the message to both participants.
	// kind/listing_id ride along because the chat draws the "confirm this
	// sale" button from them — a frame without them would be the same message
	// minus its button for whoever is reading it live.
	payload := map[string]any{
		"type":            "message",
		"id":              m.ID,
		"conversation_id": conversationID,
		"sender_id":       userID,
		"text":            text,
		"kind":            kind,
		"created_at":      m.CreatedAt.Unix(),
	}
	if listingID != nil {
		payload["listing_id"] = *listingID
	}
	if m.Attachment != nil {
		payload["attachment"] = m.Attachment
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		s.logger.Error("marshal chat payload", "error", err, "id", m.ID)
	} else if err := s.redis.Publish(ctx, ChatChannel(conversationID), string(raw)).Err(); err != nil {
		s.logger.Error("redis publish message", "error", err, "id", m.ID)
	}
	return m, nil
}

// messageKindFor validates and normalizes a message kind: an empty kind is an
// ordinary text message, matching the column default. A sale_confirmation
// without its listing would render a button that cannot record anything, and a
// listing_id on ordinary text is refused rather than ignored so the field keeps
// exactly one meaning.
func messageKindFor(kind string, listingID *string) (string, error) {
	if kind == "" {
		kind = model.MessageKindText
	}
	switch kind {
	case model.MessageKindText:
		if listingID != nil {
			return "", sharederrors.ErrInvalidInput("listing_id is only allowed on a sale_confirmation message")
		}
	case model.MessageKindSaleConfirmation:
		if listingID == nil || strings.TrimSpace(*listingID) == "" {
			return "", sharederrors.ErrInvalidInput("listing_id is required for a sale_confirmation message")
		}
	default:
		return "", sharederrors.ErrInvalidInput("kind must be text or sale_confirmation")
	}
	return kind, nil
}

// loadAttachmentFor verifies the attachment belongs to the conversation and
// returns it, so a message can only reference attachments uploaded into the
// same thread.
func (s *Service) loadAttachmentFor(ctx context.Context, conversationID, attachmentID string) (*model.Attachment, error) {
	owns, err := s.repo.IsAttachmentInConversation(ctx, attachmentID, conversationID)
	if err != nil {
		return nil, err
	}
	if !owns {
		return nil, sharederrors.ErrNotFound
	}
	att, err := s.repo.GetAttachment(ctx, attachmentID)
	if err != nil {
		return nil, err
	}
	if att == nil {
		return nil, sharederrors.ErrNotFound
	}
	return att, nil
}

// UploadAttachment transcodes the uploaded file and stores the produced
// sizes in MinIO under chat/{conversationID}/{attachmentID}/{size}.{ext}.
// Returns the attachment with object keys — URLs are never persisted, they
// are presigned on demand via AttachmentURL.
func (s *Service) UploadAttachment(ctx context.Context, userID, conversationID string, src io.Reader, contentType string) (*model.Attachment, error) {
	ok, err := s.repo.IsParticipant(ctx, conversationID, userID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, sharederrors.ErrNotFound
	}
	srcPath, sizes, cleanup, err := sharedmedia.ProcessUpload(ctx, s.processor, src, contentType)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	if len(sizes) == 0 {
		return nil, sharederrors.ErrInvalidInput("unsupported media type")
	}

	if err := s.storage.EnsureBucket(ctx, bucketChat); err != nil {
		return nil, err
	}
	attID := idgen.NewID()
	keys := make(map[string]string, len(sizes))
	prefix := "chat/" + conversationID + "/" + attID
	for name, path := range sizes {
		key := prefix + "/" + name + filepath.Ext(path)
		f, err := os.Open(path)
		if err != nil {
			return nil, fmt.Errorf("open %s: %w", name, err)
		}
		st, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, fmt.Errorf("stat %s: %w", name, err)
		}
		putErr := s.storage.Put(ctx, bucketChat, key, f, st.Size(), contentTypeFor(filepath.Ext(path)))
		f.Close()
		if putErr != nil {
			return nil, putErr
		}
		keys[name] = key
	}
	// The original is not stored for chat (privacy + space); only sizes.
	_ = srcPath

	attType := "image"
	if sharedmedia.IsVideoContentType(contentType) {
		attType = "video"
	}
	att := &model.Attachment{
		ID:          attID,
		Type:        attType,
		Keys:        keys,
		ContentType: contentType,
	}
	if err := s.repo.CreateAttachment(ctx, att, conversationID); err != nil {
		return nil, err
	}
	return att, nil
}

// AttachmentURL presigns one size of an attachment for 24h. Participant-only;
// strangers and cross-conversation attachments get a not-found.
func (s *Service) AttachmentURL(ctx context.Context, userID, conversationID, attID, size string) (string, error) {
	ok, err := s.repo.IsParticipant(ctx, conversationID, userID)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", sharederrors.ErrNotFound
	}
	att, err := s.loadAttachmentFor(ctx, conversationID, attID)
	if err != nil {
		return "", err
	}
	key, ok := att.Keys[size]
	if !ok {
		return "", sharederrors.ErrInvalidInput("unknown attachment size")
	}
	return s.storage.PresignedURL(ctx, bucketChat, key, presignTTL)
}

// AttachmentBytes streams one attachment size as raw bytes. Browsers cannot
// attach JWT headers to a presigned MinIO URL (minio:9000 is docker-network
// only anyway), so the web UI fetches bytes through the gateway instead.
// Same participant/ownership checks as AttachmentURL.
func (s *Service) AttachmentBytes(ctx context.Context, userID, conversationID, attID, size string) ([]byte, string, error) {
	ok, err := s.repo.IsParticipant(ctx, conversationID, userID)
	if err != nil {
		return nil, "", err
	}
	if !ok {
		return nil, "", sharederrors.ErrNotFound
	}
	att, err := s.loadAttachmentFor(ctx, conversationID, attID)
	if err != nil {
		return nil, "", err
	}
	key, ok := att.Keys[size]
	if !ok {
		return nil, "", sharederrors.ErrInvalidInput("unknown attachment size")
	}
	body, err := s.storage.Get(ctx, bucketChat, key)
	if err != nil {
		return nil, "", err
	}
	return body, att.ContentType, nil
}

// contentTypeFor maps a processed file extension to its MIME type.
func contentTypeFor(ext string) string {
	switch ext {
	case ".webp":
		return "image/webp"
	case ".mp4":
		return "video/mp4"
	default:
		return "application/octet-stream"
	}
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

// ── the reservation freeze ─────────────────────────────────────────────────
//
// While a seller has ACCEPTED a hold on a listing, no other buyer may write
// about it — neither by opening a thread nor by adding to one that already
// exists. The seller keeps writing (they own the ad and may owe the others a
// sentence), and so does the person holding it.
//
// Two rules shape how this is implemented, and both matter more than the check
// itself:
//
//   - It FAILS OPEN. If the projection cannot be read, the message goes and the
//     service logs it. A listings outage must not become a messaging outage,
//     and a hold is a courtesy rather than a payment.
//   - It is never a client's job. `CreateConversation` used to accept a POST
//     from anybody, and the composer's disabled state is a courtesy drawn on
//     top of a rule the server enforces regardless.

// ErrReservationFreeze is what a blocked buyer is told. One sentence, in
// Croatian, naming the reason rather than the mechanism.
const freezeMessage = "oglas je rezerviran; kontakt je moguć samo kupcu koji je rezervirao"

// freezeRefusal reports the refusal for a caller who may not write about a
// listing under an accepted hold, or nil when they may.
//
// `sellerID` is the listing's seller as THIS service knows it — from the
// conversation, or from the request that is opening one — because the seller is
// never frozen.
func (s *Service) freezeRefusal(ctx context.Context, listingID, userID, sellerID string) error {
	if listingID == "" {
		return nil
	}
	holder, held, err := s.repo.ActiveHold(ctx, listingID)
	if err != nil {
		// Fail open, loudly. The alternative — refusing every message whose
		// listing we cannot look up — turns a database hiccup into a chat
		// outage for the whole platform.
		s.logger.Error("reservation check failed, allowing the write",
			"error", err, "listing_id", listingID, "user_id", userID)
		return nil
	}
	if !held || holder == userID || sellerID == userID {
		return nil
	}
	return sharederrors.ErrListingReserved(freezeMessage)
}

// ReservationChanged applies one listings.reservation_changed event to the
// projection. It is the consumer's only entry point.
//
// `accepted` writes the row (and its deadline); `ended`, `cancelled` and
// `declined` delete it. `requested` is deliberately ignored: an unanswered ask
// freezes nothing, and writing a row for it would freeze a listing on the
// strength of somebody's question.
func (s *Service) ReservationChanged(ctx context.Context, evt consumer.ReservationEvent) error {
	switch evt.Status {
	case "active":
		if evt.EndsAt.IsZero() {
			// A hold with no deadline would freeze the thread forever, which is
			// the one outcome this projection is designed never to produce.
			s.logger.Error("reservation event with no deadline, ignoring",
				"listing_id", evt.ListingID, "reservation_id", evt.ReservationID)
			return nil
		}
		if err := s.repo.UpsertReservation(ctx, evt.ListingID, evt.ReservationID, evt.BuyerID, evt.SellerID, evt.EndsAt); err != nil {
			return err
		}
		s.logger.Info("listing held", "listing_id", evt.ListingID,
			"ends_at", evt.EndsAt.Format(time.RFC3339))
	case "ended", "cancelled", "declined":
		if _, err := s.repo.DeleteReservation(ctx, evt.ListingID); err != nil {
			return err
		}
	default:
		// `requested`: nothing to project.
	}
	return nil
}

// PruneReservations drops projection rows whose deadline is long past. The
// grace window is the point: a row is still read for a while after it stops
// mattering, and deleting it at the deadline would make an in-flight decision
// flip.
func (s *Service) PruneReservations(ctx context.Context, olderThan time.Time) (int, error) {
	return s.repo.PruneExpiredReservations(ctx, olderThan)
}
