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
	// LastMessageAt is when the thread last MOVED: the newest message, or the
	// conversation's own creation for one nobody has written in yet. It is the
	// list's sort key, the pagination cursor AND the timestamp on the row — all
	// three have to be the same value, or paging skips conversations that were
	// quiet when the previous page was read and have been answered since.
	LastMessageAt time.Time `json:"last_message_at"`
	// UnreadCount is how many messages in this conversation the CALLER has not
	// read: the other person's messages, newer than the caller's read marker. 0
	// when they have read everything (and for a conversation nobody wrote in).
	UnreadCount int `json:"unread_count"`
}

// UnreadTotal is the answer GET /api/v1/conversations/unread gives the nav
// badge: one number to show, and the per-conversation breakdown the list uses to
// avoid a second round trip.
type UnreadTotal struct {
	Total          int            `json:"total"`
	ByConversation map[string]int `json:"by_conversation"`
}

// Message kinds. A message is ordinary chat text unless it is a
// sale-confirmation request: the seller marked the listing sold and named this
// buyer, so the chat draws a "confirm this sale" button on the message. The
// confirmation itself is recorded by the listings service — messaging only
// carries the marker that makes the button appear.
const (
	MessageKindText             = "text"
	MessageKindSaleConfirmation = "sale_confirmation"
)

// Message is a single chat message inside a conversation.
type Message struct {
	ID             string `json:"id"`
	ConversationID string `json:"conversation_id"`
	SenderID       string `json:"sender_id"`
	Text           string `json:"text"`
	// Kind is MessageKindText or MessageKindSaleConfirmation (never empty:
	// rows predating the column read as text).
	Kind string `json:"kind"`
	// ListingID is the listing a MessageKindSaleConfirmation message asks
	// about — without it the button would have nothing to confirm. NULL on
	// every ordinary message, so the field cannot drift into a second meaning.
	ListingID  *string     `json:"listing_id,omitempty"`
	Attachment *Attachment `json:"attachment,omitempty"`
	CreatedAt  time.Time   `json:"created_at"`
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
