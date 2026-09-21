package model_test

import (
	"testing"

	"github.com/fv-fer/emptio/services/notification-service/internal/model"
	"github.com/fv-fer/emptio/services/notification-service/internal/templates"
)

// TestEveryPurposeMapsToTheIntendedKind is the test that closes the trap in
// model.KindFor: its default is `auth`, which means a purpose nobody mapped is
// silently TRANSACTIONAL — no switch, no daily cap, no unsubscribe link. That
// default is right (a verification letter must never be silenceable) and
// dangerous, so every purpose is named here with the kind it is supposed to
// have. Adding a letter without deciding its kind fails this test rather than
// shipping a letter nobody can turn off.
func TestEveryPurposeMapsToTheIntendedKind(t *testing.T) {
	// The list is spelled out rather than read from the embed FS on purpose: a
	// test that walked the directories would agree with whatever is on disk,
	// including a letter somebody added by accident. This one has to be edited,
	// which is the point.
	want := map[templates.Purpose]string{
		templates.VerifyEmail:          model.KindAuth,
		templates.ResetPassword:        model.KindAuth,
		templates.ChangeEmail:          model.KindAuth,
		templates.WrongProvider:        model.KindAuth,
		templates.VerifyPhone:          model.KindAuth,
		templates.SearchAlert:          model.KindSearchAlert,
		templates.ReservationRequested: model.KindReservation,
		templates.ReservationAccepted:  model.KindReservation,
		templates.ReservationDeclined:  model.KindReservation,
		templates.ListingAvailable:     model.KindSavedListing,
	}
	for purpose, kind := range want {
		if got := model.KindFor(string(purpose)); got != kind {
			t.Errorf("KindFor(%q) = %q, want %q", purpose, got, kind)
		}
	}
}

// TestEveryDeliveryKindIsSwitchableExceptTheTransactionalOnes: `auth` is the one
// answer a person cannot turn off, so it has to be a deliberate choice for each
// of the five transactional letters and never a fallthrough.
func TestEveryDeliveryKindIsSwitchableExceptTheTransactionalOnes(t *testing.T) {
	for _, p := range []templates.Purpose{
		templates.VerifyEmail, templates.ResetPassword, templates.ChangeEmail,
		templates.WrongProvider, templates.VerifyPhone, templates.SearchAlert,
		templates.ReservationRequested, templates.ReservationAccepted,
		templates.ReservationDeclined, templates.ListingAvailable,
	} {
		if !templates.Has(p) {
			t.Errorf("%s has no templates on disk", p)
		}
		if kind := model.KindFor(string(p)); kind == model.KindAuth {
			switch p {
			case templates.VerifyEmail, templates.ResetPassword, templates.ChangeEmail,
				templates.WrongProvider, templates.VerifyPhone:
				// Intended: transactional, and deliberately not switchable.
			default:
				t.Errorf("%s falls through to the transactional kind", p)
			}
		}
	}
}

// TestTheMarketingKindIsStillUnused: it validates on the preferences route (a
// switch nobody can turn on yet is worse than no switch), but no letter maps to
// it before there is a newsletter to send.
func TestTheMarketingKindIsStillUnused(t *testing.T) {
	for _, p := range []templates.Purpose{
		templates.VerifyEmail, templates.ResetPassword, templates.ChangeEmail,
		templates.WrongProvider, templates.VerifyPhone, templates.SearchAlert,
		templates.ReservationRequested, templates.ReservationAccepted,
		templates.ReservationDeclined, templates.ListingAvailable,
	} {
		if model.KindFor(string(p)) == model.KindMarketing {
			t.Errorf("%s claims the marketing kind", p)
		}
	}
}
