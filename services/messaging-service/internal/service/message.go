package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/idgen"
	sharedmedia "github.com/fv-fer/emptio/internal/pkg/media"
	"github.com/fv-fer/emptio/services/messaging-service/internal/model"
)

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

// SendMessage persists a message (optionally joined to an attachment), publishes
// messages.created (logged, not fatal) and fans it out on the conversation's
// Redis channel. `kind` + `listingID` are the sale marker; see messageKindFor.
func (s *Service) SendMessage(ctx context.Context, userID, conversationID, text, attachmentID, kind string, listingID *string) (*model.Message, error) {
	// Writing to a stranger is the other half of the abuse the verification gate
	// exists for (publishing a listing is the first); reading stays open to the
	// account. Its own code, not a plain 403: the client's move is to trade the
	// token in (the claim rides in it) and resend, and this is not "not yours".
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
	// accepted after the two had been talking stops that buyer mid-conversation,
	// which is the point of promising the reserver nobody else can reach the seller.
	// The seller is never affected — they are the one who accepted it.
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
	// Live fanout on Redis. kind/listing_id ride along because the chat draws the
	// "confirm this sale" button from them — a frame without them is the same
	// message minus its button for whoever is reading it live.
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

// messageKindFor validates a kind and its listing: empty is ordinary text
// (matching the column default), a sale_confirmation without its listing would
// render a button that cannot record anything, and a listing_id on ordinary text
// is refused rather than ignored so the field keeps exactly one meaning.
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

// UploadAttachment transcodes the upload and stores the produced sizes in MinIO
// under chat/{conversationID}/{attachmentID}/{size}.{ext}. Only object keys are
// returned — URLs are never persisted, they are presigned on demand.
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

// AttachmentBytes streams one attachment size as raw bytes, because a browser
// cannot attach a JWT to a presigned MinIO URL (docker-network only anyway).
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
