package model

import "github.com/fv-fer/emptio/services/notification-service/internal/templates"

// Kinds group letters for preferences and rate limits. A kind is derived from the
// template (KindFor), never sent by the caller.
const (
	// KindAuth is transactional and cannot be unsubscribed from: a verification link
	// is not a newsletter.
	KindAuth = "auth"
	// KindSearchAlert is a saved search's alert.
	KindSearchAlert = "search_alert"
	// KindReservation covers the three letters one hold produces (the seller is asked,
	// the buyer is answered, the buyer is told no). One switch for the whole flow,
	// because three switches for one feature is a settings screen nobody reads.
	KindReservation = "reservation"
	// KindSavedListing is "a listing you saved is available again" — the one
	// letter in this product that a person opted into by pressing a heart.
	KindSavedListing = "saved_listing"
	// KindMarketing is reserved for the day there is a newsletter.
	KindMarketing = "marketing"
)

// KindFor maps a template to its kind. It lives here rather than in the event because
// a caller that could claim "search_alert" for a verification letter could bypass
// preferences. The default is `auth`, so a purpose nobody mapped becomes
// TRANSACTIONAL: right for a verification letter, a trap for anything else — which is
// why tests/model/kind_test.go walks every purpose.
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

// Pref is one (kind, channel) switch. Absent means enabled — a person who has
// never opened the settings page wants their alerts.
type Pref struct {
	Kind    string `json:"kind"`
	Channel string `json:"channel"`
	Enabled bool   `json:"enabled"`
}
