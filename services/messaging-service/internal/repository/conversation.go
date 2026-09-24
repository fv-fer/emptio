package repository

import (
	"context"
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

// ListConversationsPage is the same read with a page: most RECENT ACTIVITY first,
// keyset-paged on (activity, id) so the cursor advances even when two conversations
// share a timestamp. An empty thread falls back to its creation time, and
// `limit` <= 0 means "all", which is what the WS fan-out needs.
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

// MarkRead records that a person has read a conversation up to `at`. It is
// MONOTONIC: GREATEST keeps the later of the two markers, so a duplicate call, a
// retry or an out-of-order message can never un-read something already read.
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

// UnreadCounts returns, per conversation the user is part of, how many of the
// OTHER person's messages are newer than their read marker; a conversation with no
// marker counts all of them. One query, because the nav polls this on every page.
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
