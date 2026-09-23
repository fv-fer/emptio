package model

import "time"

// MaxSavedSearches is the per-user cap. The 11th explains itself and links to
// the list rather than silently failing.
const MaxSavedSearches = 10

// SavedSearch is one "remind me" row.
type SavedSearch struct {
	ID           string  `json:"id"`
	UserID       string  `json:"-"`
	Name         string  `json:"name"`
	Q            string  `json:"q"`
	Filters      Filters `json:"filters"`
	Fingerprint  string  `json:"-"`
	AlertsPaused bool    `json:"alerts_paused"`
	// LastCheckedAt is the sweep's watermark AND the promise: a reminder set
	// now never mails the backlog, because the first sweep looks for listings
	// published after this instant.
	LastCheckedAt time.Time `json:"last_checked_at"`
	// LastAlertedAt is when this search last produced a letter. It is the rate
	// limit (one per five minutes); LastCheckedAt is the window. Zero means it
	// has never alerted.
	LastAlertedAt time.Time `json:"last_alerted_at,omitzero"`
	AlertsToday   int       `json:"alerts_today"`
	// AlertsDay is the day AlertsToday belongs to. It is carried, not compared — the
	// reset happens in SQL (CURRENT_DATE) — and it is a date column: scanning it as
	// a string is how "cannot scan date into *string" becomes a 500 on save.
	AlertsDay time.Time `json:"-"`
	CreatedAt time.Time `json:"created_at"`
}
