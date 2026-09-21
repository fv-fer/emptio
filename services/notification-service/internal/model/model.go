// Package model defines the notification domain: what arrives (a Request),
// what happens to it (a LogEntry), and what leaves (a Sent).
package model

import (
	"time"

	"github.com/fv-fer/emptio/services/notification-service/internal/templates"
)

// Channels. One per delivery mechanism; the value is what the event carries
// and what the log records.
const (
	ChannelEmail = "email"
	ChannelPush  = "push"
	ChannelSMS   = "sms"
)

// Kinds group letters for preferences and rate limits. A kind is derived from
// the template (templateKind), never sent by the caller: whoever asks for a
// letter should not also get to decide whether the person may switch it off.
const (
	// KindAuth is transactional and cannot be unsubscribed from: a
	// verification link is not a newsletter.
	KindAuth = "auth"
	// KindSearchAlert is a saved search's alert — the first thing this
	// platform sends that a person did not ask for one by one.
	KindSearchAlert = "search_alert"
	// KindReservation covers the three letters one hold produces (the seller is
	// asked, the buyer is answered, the buyer is told no). One switch for the
	// whole flow rather than three: a person who does not want to hear about
	// reservations does not want to hear about any part of one, and three
	// switches for one feature is a settings screen nobody reads.
	KindReservation = "reservation"
	// KindSavedListing is "a listing you saved is available again" — the one
	// letter in this product that a person opted into by pressing a heart, and
	// the reason saving a listing is worth doing.
	KindSavedListing = "saved_listing"
	// KindMarketing is reserved for the day there is a newsletter.
	KindMarketing = "marketing"
)

// Delivery outcomes, mirrored by the log's status column.
const (
	StatusQueued  = "queued"
	StatusSent    = "sent"
	StatusFailed  = "failed"
	StatusSkipped = "skipped"
)

// Request is one thing to deliver: the template to render, where it goes, and
// the fields the letter reads. Data is typed rather than a map because the
// search alert carries a list of listings; the notifications.requested event
// carries a map and the consumer turns it into this with templates.FromMap.
type Request struct {
	// ID identifies this request (uuid). It is the event's message id and the
	// log row's primary key.
	ID string
	// UserID is the account the notification belongs to; empty for a message
	// with no account behind it (the unsubscribe page).
	UserID string
	// Channel is email|push|sms.
	Channel string
	// Template names a directory under internal/templates.
	Template string
	// To is the address, the device token or the phone number.
	To string
	// Data is everything the letter needs.
	Data templates.Data
	// DedupeKey makes redelivery safe: Kafka is at-least-once, so a
	// redelivered message must not send a second letter. Empty means "use ID".
	DedupeKey string
	// NotBefore defers delivery until this instant (zero = now). The sweep that
	// produces alerts does its own quiet-hours arithmetic; this is what makes
	// the field in the event mean something.
	NotBefore time.Time
	// CreatedAt is when the request was published.
	CreatedAt time.Time
}

// EffectiveDedupeKey is the key the log's UNIQUE index uses. A request with no
// explicit key still gets one — the request id — so a redelivered event is
// still deduplicated, only per event rather than per logical letter.
func (r Request) EffectiveDedupeKey() string {
	if r.DedupeKey != "" {
		return r.DedupeKey
	}
	return r.ID
}

// Kind is the preference/rate-limit group this request belongs to.
func (r Request) Kind() string { return KindFor(r.Template) }

// KindFor maps a template to its kind. The mapping lives here rather than in
// the event because it is a property of the letter, and a caller that could
// claim "search_alert" for a verification letter would be a caller that can
// bypass preferences.
// Every purpose is named here, and the default is `auth` — which means a
// purpose somebody forgets to map becomes TRANSACTIONAL: no switch, no daily
// cap, no unsubscribe link. That is the right default (a verification letter
// must never be silenced) and a trap at the same time, so the mapping is
// covered by a test that walks every templates.Purpose and asserts the kind it
// lands on is the intended one. A new letter cannot slip through silently.
func KindFor(template string) string {
	switch template {
	case string(templates.SearchAlert):
		return KindSearchAlert
	case string(templates.ReservationRequested),
		string(templates.ReservationAccepted),
		string(templates.ReservationDeclined):
		return KindReservation
	case string(templates.ListingAvailable):
		return KindSavedListing
	default:
		return KindAuth
	}
}

// LogEntry is one row of the delivery log: what was asked for, what happened,
// and how many times we tried. It is a record of what happened rather than a
// directory, which is why To is stored as sent.
type LogEntry struct {
	ID         string
	RequestID  string
	UserID     string
	Channel    string
	Kind       string
	Template   string
	To         string
	DedupeKey  string
	Status     string
	Attempts   int
	Error      string
	ProviderID string
	CreatedAt  time.Time
	SentAt     *time.Time
}

// Contact is the minimal address book the alert path needs: an alert event
// names a user_id, and a letter needs an address. It is fed by users.created /
// users.updated (which carry both) and holds nothing else.
type Contact struct {
	UserID string
	Email  string
	Name   string
}

// SearchAlert is a saved search's sweep result, decoded from
// search_alert_matched. One event per search per window, however many listings
// matched: three new matches are one letter with three cards, not three
// letters.
type SearchAlert struct {
	SearchID string
	UserID   string
	// Title is the search's own name ("Bicikl · Zagreb · do 300 €").
	Title    string
	QueryURL string
	Listings []AlertListing
	// Total is how many matched in the window, which may exceed len(Listings).
	Total int
	// WindowStart is the beginning of the window the sweep looked at. It is
	// part of the dedupe key: the same window delivered twice is one letter.
	WindowStart time.Time
	CreatedAt   time.Time
}

// AlertListing is one card in an alert letter.
type AlertListing struct {
	ID           string
	Title        string
	PriceCents   int64
	ImageURL     string
	LocationName string
}

// Device is one registered push token.
type Device struct {
	Token     string    `json:"token"`
	UserID    string    `json:"-"`
	Platform  string    `json:"platform"`
	CreatedAt time.Time `json:"created_at"`
	LastSeen  time.Time `json:"last_seen"`
}

// Pref is one (kind, channel) switch. Absent means enabled — a person who has
// never opened the settings page wants their alerts.
type Pref struct {
	Kind    string `json:"kind"`
	Channel string `json:"channel"`
	Enabled bool   `json:"enabled"`
}

// ListingAvailable is a hold ENDING on a listing somebody saved, decoded from
// listing_available. One event per hold however many savers there are: it is one
// fact about one listing, and the fan-out to people is this service's job.
type ListingAvailable struct {
	ListingID     string
	ReservationID string
	Title         string
	PriceCents    int64
	ImageURL      string
	LocationName  string
	// UserIDs are the people who saved the listing, already bounded and with the
	// person who held it left out by the producer.
	UserIDs []string
	EndsAt  time.Time
	At      time.Time
}
