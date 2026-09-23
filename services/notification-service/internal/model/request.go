// Package model defines the notification domain: what arrives (a Request), what
// happens to it (a LogEntry), and the address book, switches, devices and
// unsubscribe tokens around them.
package model

import (
	"time"

	"github.com/fv-fer/emptio/services/notification-service/internal/templates"
)

// Channels: one per delivery mechanism; the value is what the event carries and what
// the log records.
const (
	ChannelEmail = "email"
	ChannelPush  = "push"
	ChannelSMS   = "sms"
)

// Request is one thing to deliver: the template to render, where it goes, and the
// fields the letter reads. Data is typed rather than a map because the search alert
// carries a list of listings; templates.FromMap builds it from the event's map.
type Request struct {
	// ID is the event's message id and the log row's primary key.
	ID string
	// UserID is the account the notification belongs to; empty for a message with no
	// account behind it (the unsubscribe page).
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
	// NotBefore defers delivery until this instant (zero = now); the sweep that
	// produces alerts does its own quiet-hours arithmetic.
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
