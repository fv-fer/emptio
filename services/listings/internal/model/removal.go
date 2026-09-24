package model

import "time"

// RemovalQuota is how many listings a seller may still take down by hand this
// month. The interface shows it beside the remove button, so the rule is a fact
// the seller can see rather than a surprise conflict.
type RemovalQuota struct {
	Limit      int       `json:"limit"`
	Used       int       `json:"used"`
	Remaining  int       `json:"remaining"`
	WindowDays int       `json:"window_days"`
	ResetsAt   time.Time `json:"resets_at"`
}
