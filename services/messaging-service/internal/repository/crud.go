package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/messaging-service/internal/model"
	"github.com/jackc/pgx/v5"
)

const conversationCols = `id, listing_id, buyer_id, seller_id, created_at`

// CreateConversation inserts a conversation. Returns ErrConflict when a
// conversation for the (listing_id, buyer_id) pair already exists.
func (r *PostgresRepository) CreateConversation(ctx context.Context, c *model.Conversation) error {
	_, err := r.pool.Exec(ctx,
		`INSERT INTO conversations (`+conversationCols+`) VALUES ($1,$2,$3,$4,$5)
		 ON CONFLICT (listing_id, buyer_id) DO NOTHING`,
		c.ID, c.ListingID, c.BuyerID, c.SellerID, c.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert conversation: %w", err)
	}
	// ON CONFLICT DO NOTHING loses the rows-affected signal, so verify.
	existing, err := r.GetConversationByPair(ctx, c.ListingID, c.BuyerID)
	if err != nil {
		return err
	}
	if existing != nil && existing.ID != c.ID {
		return sharederrors.ErrConflict
	}
	return nil
}

func (r *PostgresRepository) GetConversationByPair(ctx context.Context, listingID, buyerID string) (*model.Conversation, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT `+conversationCols+` FROM conversations WHERE listing_id=$1 AND buyer_id=$2`,
		listingID, buyerID)
	return scanConversation(row)
}

func (r *PostgresRepository) GetConversation(ctx context.Context, id string) (*model.Conversation, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+conversationCols+` FROM conversations WHERE id=$1`, id)
	return scanConversation(row)
}

// ListConversations returns the user's conversations (as buyer or seller),
// newest first.
func (r *PostgresRepository) ListConversations(ctx context.Context, userID string) ([]*model.Conversation, error) {
	return r.listConversations(ctx, userID, 0, nil, "")
}

// ListConversationsPage is the same read with a page: most RECENT ACTIVITY
// first, keyset-paged on (activity, id) so the cursor advances even when two
// conversations share a timestamp (which bulk-created ones do).
//
// Activity, not creation: a thread somebody created last week and answered this
// morning belongs at the top, and ordering by `created_at` put it below every
// conversation started since — the list was a history of first contacts rather
// than a list of what is happening. An empty thread falls back to its own
// creation time, which is also what makes the cursor comparable: the value the
// next page is asked for is this same expression.
//
// `limit` <= 0 means "all of them", which is what the WebSocket fan-out needs:
// it subscribes to every conversation the caller is part of, and a page would
// silently stop delivering live messages past the hundredth thread.
func (r *PostgresRepository) ListConversationsPage(ctx context.Context, userID string, limit int, before *time.Time, beforeID string) ([]*model.Conversation, error) {
	return r.listConversations(ctx, userID, limit, before, beforeID)
}

func (r *PostgresRepository) listConversations(ctx context.Context, userID string, limit int, before *time.Time, beforeID string) ([]*model.Conversation, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+conversationCols+` FROM conversations c
		  LEFT JOIN LATERAL (
		    SELECT max(m.created_at) AS at FROM messages m WHERE m.conversation_id = c.id
		  ) act ON TRUE
		  WHERE (c.buyer_id=$1 OR c.seller_id=$1)
		    AND ($2::timestamptz IS NULL OR (COALESCE(act.at, c.created_at), c.id) < ($2::timestamptz, $3::text))
		  ORDER BY COALESCE(act.at, c.created_at) DESC, c.id DESC
		  LIMIT COALESCE(NULLIF($4, 0), 2147483647)`,
		userID, before, beforeID, limit)
	if err != nil {
		return nil, fmt.Errorf("list conversations: %w", err)
	}
	defer rows.Close()
	var out []*model.Conversation
	for rows.Next() {
		c, err := scanConversation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// LastMessages returns the newest message of each conversation in ONE query.
//
// The service used to call LastMessage per conversation, which is N+1 round trips
// for a screen that is opened constantly (a seller with 200 threads paid 201
// queries for one page). DISTINCT ON is the natural "latest row per group" in
// Postgres and rides idx_messages_conversation(conversation_id, created_at).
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

// MarkRead records that a person has read a conversation up to `at`. It is
// MONOTONIC: GREATEST keeps the later of the two markers, so a duplicate call, a
// retry or a message that arrives out of order can never un-read something that
// has already been read.
func (r *PostgresRepository) MarkRead(ctx context.Context, conversationID, userID string, at time.Time) error {
	_, err := r.pool.Exec(ctx,
		`INSERT INTO conversation_reads (conversation_id, user_id, last_read_at)
		 VALUES ($1, $2, $3)
		 ON CONFLICT (conversation_id, user_id)
		 DO UPDATE SET last_read_at = GREATEST(conversation_reads.last_read_at, EXCLUDED.last_read_at)`,
		conversationID, userID, at)
	if err != nil {
		return fmt.Errorf("mark read: %w", err)
	}
	return nil
}

// UnreadCounts returns, for every conversation the user is part of, how many of
// the OTHER person's messages are newer than their read marker. A conversation
// with no marker counts all of them — a badge on a thread you have never opened
// should say so.
//
// One query rather than one per conversation: the nav polls this on every page,
// and the two leading-column indexes (buyer_id, seller_id) plus
// idx_messages_conversation(conversation_id, created_at) carry it.
func (r *PostgresRepository) UnreadCounts(ctx context.Context, userID string) (map[string]int, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT c.id, count(m.id)
		   FROM conversations c
		   LEFT JOIN conversation_reads r
		          ON r.conversation_id = c.id AND r.user_id = $1
		   LEFT JOIN messages m
		          ON m.conversation_id = c.id
		         AND m.sender_id <> $1
		         AND m.created_at > COALESCE(r.last_read_at, '-infinity'::timestamptz)
		  WHERE c.buyer_id = $1 OR c.seller_id = $1
		  GROUP BY c.id`, userID)
	if err != nil {
		return nil, fmt.Errorf("unread counts: %w", err)
	}
	defer rows.Close()

	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, fmt.Errorf("scan unread count: %w", err)
		}
		out[id] = n
	}
	return out, rows.Err()
}

// IsParticipant reports whether userID is buyer or seller of the conversation.
func (r *PostgresRepository) IsParticipant(ctx context.Context, id, userID string) (bool, error) {
	var one int
	err := r.pool.QueryRow(ctx,
		`SELECT 1 FROM conversations WHERE id=$1 AND (buyer_id=$2 OR seller_id=$2)`,
		id, userID).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("is participant: %w", err)
	}
	return true, nil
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

type scanner interface {
	Scan(dest ...any) error
}

func scanConversation(s scanner) (*model.Conversation, error) {
	var c model.Conversation
	err := s.Scan(&c.ID, &c.ListingID, &c.BuyerID, &c.SellerID, &c.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("scan conversation: %w", err)
	}
	return &c, nil
}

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
