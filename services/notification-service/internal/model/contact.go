package model

// Contact is the minimal address book the alert path needs: an alert event
// names a user_id, and a letter needs an address. It is fed by users.created /
// users.updated (which carry both) and holds nothing else.
type Contact struct {
	UserID string
	Email  string
	Name   string
}
