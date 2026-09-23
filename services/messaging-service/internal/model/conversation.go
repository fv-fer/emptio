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
	// three have to be the same value, or paging skips conversations.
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
