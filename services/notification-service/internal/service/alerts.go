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

// Alert turns one search_alert_matched event into the messages a person
// actually gets: one e-mail to the address on file, and one push per live
// device. It is the only place that reads the contact directory, and the only
// caller that fans one event out into several requests.
//
// Preferences and the daily cap are applied per request by Process, so a person
// who turned alerts off gets neither (each request is recorded as `skipped`,
// which is how the log answers "why did nothing arrive?").
func (s *Service) Alert(ctx context.Context, a model.SearchAlert) error {
	data := templates.Data{
		Name:       "",
		SearchName: a.Title,
		SearchURL:  a.QueryURL,
		Total:      a.Total,
		Listings:   make([]templates.Listing, 0, len(a.Listings)),
	}
	for _, l := range a.Listings {
		data.Listings = append(data.Listings, templates.Listing{
			ID:           l.ID,
			Title:        l.Title,
			PriceCents:   l.PriceCents,
			ImageURL:     l.ImageURL,
			LocationName: l.LocationName,
			URL:          s.cfg.BaseURL + "/listing/" + l.ID,
		})
	}

	var firstErr error
	record := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}

	if contact, err := s.repo.Contact(ctx, a.UserID); err != nil {
		record(fmt.Errorf("contact lookup: %w", err))
	} else if contact == nil || contact.Email == "" {
		// A pre-existing account whose users.updated never reached this service.
		// The push (if the person has a device) still goes out, and the log says
		// what happened rather than pretending the alert was delivered.
		s.logger.Warn("no contact on file for alert", "user_id", a.UserID, "search_id", a.SearchID)
	} else {
		d := data
		d.Name = contact.Name
		record(s.Process(ctx, model.Request{
			ID:        idgen.NewID(),
			UserID:    a.UserID,
			Channel:   model.ChannelEmail,
			Template:  string(templates.SearchAlert),
			To:        contact.Email,
			Data:      d,
			DedupeKey: alertDedupeKey(a, model.ChannelEmail, contact.Email),
			CreatedAt: alertCreatedAt(a),
		}))
	}

	devices, err := s.repo.Devices(ctx, a.UserID)
	if err != nil {
		record(fmt.Errorf("device lookup: %w", err))
	}
	for _, dev := range devices {
		record(s.Process(ctx, model.Request{
			ID:        idgen.NewID(),
			UserID:    a.UserID,
			Channel:   model.ChannelPush,
			Template:  string(templates.SearchAlert),
			To:        dev.Token,
			Data:      data,
			DedupeKey: alertDedupeKey(a, model.ChannelPush, dev.Token),
			CreatedAt: alertCreatedAt(a),
		}))
	}
	return firstErr
}

// alertDedupeKey identifies one delivery of one window to one recipient. The
// recipient is in the key because a person with two phones gets two pushes, and
// the window is in it because a later sweep with the same search is a different
// letter.
func alertDedupeKey(a model.SearchAlert, channel, to string) string {
	sum := sha256.Sum256([]byte(to))
	return fmt.Sprintf("search_alert:%s:%d:%s:%s", a.SearchID, alertCreatedAt(a).Unix(), channel, hex.EncodeToString(sum[:8]))
}

// alertCreatedAt is the event's publication time, falling back to its window
// start: a producer that leaves created_at at zero must not make every alert
// for a search share one dedupe key.
func alertCreatedAt(a model.SearchAlert) time.Time {
	if !a.CreatedAt.IsZero() {
		return a.CreatedAt
	}
	return a.WindowStart
}
