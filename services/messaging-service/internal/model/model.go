// Package model defines the messaging domain: conversations and messages.
package model

import "time"

// Conversation is a buyer↔seller thread bound to one listing.
type Conversation struct {
	ID        string    `json:"id"`
	ListingID string    `json:"listing_id"`
	BuyerID   string    `json:"buyer_id"`
	SellerID  string    `json:"seller_id"`
	CreatedAt time.Time `json:"created_at"`
}

// ConversationSummary is a conversation plus its last message (if any), used
// by GET /api/v1/conversations.
type ConversationSummary struct {
	Conversation
	LastMessage *Message `json:"last_message,omitempty"`
}

// Message is a single chat message inside a conversation.
type Message struct {
	ID             string      `json:"id"`
	ConversationID string      `json:"conversation_id"`
	SenderID       string      `json:"sender_id"`
	Text           string      `json:"text"`
	Attachment     *Attachment `json:"attachment,omitempty"`
	CreatedAt      time.Time   `json:"created_at"`
}

// Attachment is a photo/video attached to a message. Keys are MinIO object
// keys (NOT URLs) so history never expires; URLs are presigned on demand.
type Attachment struct {
	ID          string            `json:"id"`
	Type        string            `json:"type"` // image | video
	Keys        map[string]string `json:"keys"` // thumb/web/hd or thumb/video
	ContentType string            `json:"content_type"`
}

// MessageCreatedEvent is published on messages.created (Avro message_event).
type MessageCreatedEvent struct {
	ID             string
	ConversationID string
	SenderID       string
	Text           string
	Attachment     *Attachment
	CreatedAt      time.Time
}
