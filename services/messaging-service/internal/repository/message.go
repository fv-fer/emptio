package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/fv-fer/emptio/services/messaging-service/internal/model"
	"github.com/jackc/pgx/v5"
)

// LastMessages returns the newest message of each conversation in ONE query:
// DISTINCT ON is the natural "latest row per group" in Postgres and rides
// idx_messages_conversation(conversation_id, created_at). The per-conversation
// lookup it replaced cost a 200-thread seller 201 queries for one page.
func (r *PostgresRepository) LastMessages(ctx context.Context, conversationIDs []string) (map[string]*model.Message, error) {
	out := map[string]*model.Message{}
	if len(conversationIDs) == 0 {
		return out, nil
	}
	rows, err := r.pool.Query(ctx,
		`SELECT `+messageCols+`,
		        NULL::text, NULL::text, NULL::text, NULL::jsonb, NULL::text, NULL::timestamptz
		   FROM (
		     SELECT DISTINCT ON (m.conversation_id) m.*
		       FROM messages m
		      WHERE m.conversation_id = ANY($1)
		      ORDER BY m.conversation_id, m.created_at DESC, m.id DESC
		   ) m
		  ORDER BY m.created_at DESC`, conversationIDs)
	if err != nil {
		return nil, fmt.Errorf("last messages: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		if m != nil {
			out[m.ConversationID] = m
		}
	}
	return out, rows.Err()
}

// LastMessage returns the most recent message in a conversation, or nil.
func (r *PostgresRepository) LastMessage(ctx context.Context, conversationID string) (*model.Message, error) {
	row := r.pool.QueryRow(ctx,
		messageSelect+` WHERE m.conversation_id=$1
		 ORDER BY m.created_at DESC LIMIT 1`, conversationID)
	return scanMessage(row)
}

func (r *PostgresRepository) CreateMessage(ctx context.Context, m *model.Message) error {
	attID := nilString(m.Attachment)
	// The column default only covers INSERTs that omit kind, so the zero value
	// is mapped here: nothing outside the kind allowlist may reach the table.
	kind := m.Kind
	if kind == "" {
		kind = model.MessageKindText
	}
	_, err := r.pool.Exec(ctx,
		`INSERT INTO messages (`+messageInsertCols+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		m.ID, m.ConversationID, m.SenderID, m.Text, kind, m.ListingID, attID, m.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert message: %w", err)
	}
	return nil
}

// ListMessages returns a page of messages, oldest first.
func (r *PostgresRepository) ListMessages(ctx context.Context, conversationID string, limit, offset int) ([]*model.Message, error) {
	rows, err := r.pool.Query(ctx,
		messageSelect+` WHERE m.conversation_id=$1
		 ORDER BY m.created_at ASC LIMIT $2 OFFSET $3`,
		conversationID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
	}
	defer rows.Close()
	var out []*model.Message
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// CreateAttachment inserts an attachment row. Keys are JSON-marshaled.
func (r *PostgresRepository) CreateAttachment(ctx context.Context, a *model.Attachment, conversationID string) error {
	keys, err := json.Marshal(a.Keys)
	if err != nil {
		return fmt.Errorf("marshal attachment keys: %w", err)
	}
	_, err = r.pool.Exec(ctx,
		`INSERT INTO attachments (`+attachmentInsertCols+`) VALUES ($1,$2,$3,$4,$5,$6)`,
		a.ID, conversationID, a.Type, keys, a.ContentType, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("insert attachment: %w", err)
	}
	return nil
}

// GetAttachment returns the attachment or (nil, nil) when not found.
func (r *PostgresRepository) GetAttachment(ctx context.Context, id string) (*model.Attachment, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT `+attachmentCols+` FROM attachments a WHERE a.id=$1`, id)
	return scanAttachment(row)
}

// IsAttachmentInConversation reports whether the attachment belongs to the
// given conversation (ownership gate for presigning).
func (r *PostgresRepository) IsAttachmentInConversation(ctx context.Context, attID, conversationID string) (bool, error) {
	var one int
	err := r.pool.QueryRow(ctx,
		`SELECT 1 FROM attachments WHERE id=$1 AND conversation_id=$2`,
		attID, conversationID).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("is attachment in conversation: %w", err)
	}
	return true, nil
}

func scanAttachment(s scanner) (*model.Attachment, error) {
	var (
		a       model.Attachment
		convID  string
		keys    []byte
		created time.Time
	)
	err := s.Scan(&a.ID, &convID, &a.Type, &keys, &a.ContentType, &created)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("scan attachment: %w", err)
	}
	a.Keys = map[string]string{}
	if len(keys) > 0 {
		if err := json.Unmarshal(keys, &a.Keys); err != nil {
			return nil, fmt.Errorf("scan attachment keys: %w", err)
		}
	}
	return &a, nil
}

const messageCols = `m.id, m.conversation_id, m.sender_id, m.text, m.kind, m.listing_id, m.attachment_id, m.created_at`

// messageInsertCols is the same list without the table alias (for INSERT).
const messageInsertCols = `id, conversation_id, sender_id, text, kind, listing_id, attachment_id, created_at`

const attachmentCols = `a.id, a.conversation_id, a.type, a.keys, a.content_type, a.created_at`

// attachmentInsertCols is the same list without the table alias (for INSERT).
const attachmentInsertCols = `id, conversation_id, type, keys, content_type, created_at`

// messageSelect is the base SELECT with a LEFT JOIN to attachments, so a
// message's attachment (if any) is populated on every read.
const messageSelect = `SELECT ` + messageCols + `,
	` + attachmentCols + `
	FROM messages m
	LEFT JOIN attachments a ON a.id = m.attachment_id`

func scanMessage(s scanner) (*model.Message, error) {
	var (
		m       model.Message
		attFK   *string // m.attachment_id (presence marker)
		attID   *string // a.id
		attConv *string // a.conversation_id
		attType *string
		attKeys []byte
		attCT   *string
		attAt   *time.Time
	)
	err := s.Scan(&m.ID, &m.ConversationID, &m.SenderID, &m.Text, &m.Kind, &m.ListingID, &attFK, &m.CreatedAt,
		&attID, &attConv, &attType, &attKeys, &attCT, &attAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("scan message: %w", err)
	}
	if attID != nil {
		keys := map[string]string{}
		if len(attKeys) > 0 {
			if err := json.Unmarshal(attKeys, &keys); err != nil {
				return nil, fmt.Errorf("scan message attachment keys: %w", err)
			}
		}
		m.Attachment = &model.Attachment{
			ID:          *attID,
			Type:        deref(attType),
			Keys:        keys,
			ContentType: deref(attCT),
		}
	}
	return &m, nil
}

// nilString converts a nil attachment pointer to nil, or its id otherwise.
func nilString(a *model.Attachment) any {
	if a == nil {
		return nil
	}
	return a.ID
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
