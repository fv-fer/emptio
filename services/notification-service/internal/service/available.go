package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/fv-fer/emptio/internal/pkg/idgen"
	"github.com/fv-fer/emptio/services/notification-service/internal/model"
	"github.com/fv-fer/emptio/services/notification-service/internal/templates"
)

// ListingAvailable delivers one batch: a hold ended on a listing, and these
// people saved it.
//
// It fans out exactly like an alert — one e-mail to the contact on file, one
// push per registered device — because it IS the same job. What differs is only
// where the event comes from and what the letter says: saving a listing is the
// one promise in this product a person made by pressing a heart, and this is the
// letter that keeps it.
//
// Preferences and the daily cap are applied per request by Process, so somebody
// who turned saved-listing notices off gets neither the e-mail nor the push, and
// the log records a `skipped` row saying so.
func (s *Service) ListingAvailable(ctx context.Context, a model.ListingAvailable) error {
	data := templates.Data{
		Listing: templates.Listing{
			ID:           a.ListingID,
			Title:        a.Title,
			PriceCents:   a.PriceCents,
			ImageURL:     a.ImageURL,
			LocationName: a.LocationName,
			URL:          s.cfg.BaseURL + "/listing/" + a.ListingID,
		},
	}

	var firstErr error
	record := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}

	for _, userID := range a.UserIDs {
		if userID == "" {
			continue
		}
		d := data
		// The address and the greeting both come from the directory, which is
		// what lets a producer name accounts and nothing else.
		if contact, err := s.repo.Contact(ctx, userID); err != nil {
			record(fmt.Errorf("contact lookup: %w", err))
		} else if contact == nil || contact.Email == "" {
			s.logger.Warn("no contact on file for a saved listing", "user_id", userID, "listing_id", a.ListingID)
		} else {
			d.Name = contact.Name
			record(s.Process(ctx, model.Request{
				ID:        idgen.NewID(),
				UserID:    userID,
				Channel:   model.ChannelEmail,
				Template:  string(templates.ListingAvailable),
				To:        contact.Email,
				Data:      d,
				DedupeKey: availableDedupeKey(a, model.ChannelEmail, contact.Email),
				CreatedAt: availableCreatedAt(a),
			}))
		}

		devices, err := s.repo.Devices(ctx, userID)
		if err != nil {
			record(fmt.Errorf("device lookup: %w", err))
		}
		for _, dev := range devices {
			record(s.Process(ctx, model.Request{
				ID:        idgen.NewID(),
				UserID:    userID,
				Channel:   model.ChannelPush,
				Template:  string(templates.ListingAvailable),
				To:        dev.Token,
				Data:      d,
				DedupeKey: availableDedupeKey(a, model.ChannelPush, dev.Token),
				CreatedAt: availableCreatedAt(a),
			}))
		}
	}
	return firstErr
}

// availableDedupeKey identifies one delivery of one availability notice to one
// recipient. The RESERVATION is in the key, not the listing: the same listing
// can be held, freed, held and freed again, and each of those is a different
// piece of news. The recipient is in it because a person with two phones gets
// two pushes.
func availableDedupeKey(a model.ListingAvailable, channel, to string) string {
	sum := sha256.Sum256([]byte(to))
	return fmt.Sprintf("listing_available:%s:%s:%s:%s",
		a.ListingID, a.ReservationID, channel, hex.EncodeToString(sum[:8]))
}

// availableCreatedAt is the event's publication time, falling back to the
// deadline it is about: a producer that leaves `at` at zero must not make every
// availability notice share one dedupe key.
func availableCreatedAt(a model.ListingAvailable) time.Time {
	if !a.At.IsZero() {
		return a.At
	}
	return a.EndsAt
}
