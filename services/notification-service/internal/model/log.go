package model

import "time"

// Delivery outcomes, mirrored by the log's status column.
const (
	StatusQueued  = "queued"
	StatusSent    = "sent"
	StatusFailed  = "failed"
	StatusSkipped = "skipped"
)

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
