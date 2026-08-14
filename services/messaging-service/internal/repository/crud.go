package repository

import (
	"context"
	"errors"
	"fmt"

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
	rows, err := r.pool.Query(ctx,
		`SELECT `+conversationCols+` FROM conversations
		 WHERE buyer_id=$1 OR seller_id=$1 ORDER BY created_at DESC`, userID)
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
		`SELECT `+messageCols+` FROM messages WHERE conversation_id=$1
		 ORDER BY created_at DESC LIMIT 1`, conversationID)
	return scanMessage(row)
}

func (r *PostgresRepository) CreateMessage(ctx context.Context, m *model.Message) error {
	_, err := r.pool.Exec(ctx,
		`INSERT INTO messages (`+messageCols+`) VALUES ($1,$2,$3,$4,$5)`,
		m.ID, m.ConversationID, m.SenderID, m.Text, m.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert message: %w", err)
	}
	return nil
}

// ListMessages returns a page of messages, oldest first.
func (r *PostgresRepository) ListMessages(ctx context.Context, conversationID string, limit, offset int) ([]*model.Message, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+messageCols+` FROM messages WHERE conversation_id=$1
		 ORDER BY created_at ASC LIMIT $2 OFFSET $3`,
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

const messageCols = `id, conversation_id, sender_id, text, created_at`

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
	var m model.Message
	err := s.Scan(&m.ID, &m.ConversationID, &m.SenderID, &m.Text, &m.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("scan message: %w", err)
	}
	return &m, nil
}
