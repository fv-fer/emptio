package service

import (
	"context"
	"fmt"

	"github.com/fv-fer/emptio/services/notification-service/internal/model"
)

// Prefs returns a user's switches. Kinds the person never touched are absent —
// absent means enabled, which is what the settings screen shows as "on".
func (s *Service) Prefs(ctx context.Context, userID string) ([]model.Pref, error) {
	return s.repo.Prefs(ctx, userID)
}

// SetPref stores one switch.
func (s *Service) SetPref(ctx context.Context, userID, kind, channel string, enabled bool) error {
	return s.repo.SetPref(ctx, userID, kind, channel, enabled)
}

// Unsubscribe spends a one-click token: it turns the kind's e-mail off and
// reports which kind it was, so the page can say what just happened.
//
// The token is looked up by hash and is idempotent: a mail client that follows
// the same link twice, or a person who clicks it again next month, gets the
// same answer rather than an error.
func (s *Service) Unsubscribe(ctx context.Context, token string) (string, bool, error) {
	userID, kind, err := s.repo.UnsubscribeFor(ctx, hashToken(token))
	if err != nil {
		return "", false, err
	}
	if userID == "" {
		return "", false, nil
	}
	if err := s.repo.SetPref(ctx, userID, kind, model.ChannelEmail, false); err != nil {
		return "", false, err
	}
	s.logger.Info("unsubscribed", "user_id", userID, "kind", kind)
	return kind, true, nil
}

// RegisterDevice stores a push token for a user.
func (s *Service) RegisterDevice(ctx context.Context, userID, token, platform string) error {
	if userID == "" || token == "" {
		return fmt.Errorf("register device: user and token are required")
	}
	return s.repo.UpsertDevice(ctx, model.Device{Token: token, UserID: userID, Platform: platform})
}

// Devices lists a user's registered push tokens.
func (s *Service) Devices(ctx context.Context, userID string) ([]model.Device, error) {
	return s.repo.Devices(ctx, userID)
}

// RemoveDevice forgets one of the user's own tokens (sign-out, or a phone
// somebody sold).
func (s *Service) RemoveDevice(ctx context.Context, userID, token string) (bool, error) {
	return s.repo.DeleteDevice(ctx, userID, token)
}

// Contact keeps the minimal address book in step with users.created and
// users.updated, which is what lets an alert — an event that names only a
// user_id — reach an inbox.
//
// An `updated` event whose email is empty (a profile edit, a phone change)
// keeps the stored address rather than clearing it: the events are about the
// account, not only about the address, and blanking the directory on a name
// change would quietly stop somebody's alerts.
func (s *Service) Contact(ctx context.Context, c model.Contact) error {
	if c.UserID == "" {
		return nil
	}
	if c.Email == "" {
		existing, err := s.repo.Contact(ctx, c.UserID)
		if err != nil {
			return err
		}
		if existing == nil {
			return nil
		}
		c.Email = existing.Email
		name := c.Name
		c = *existing
		if name != "" {
			c.Name = name
		}
	}
	return s.repo.UpsertContact(ctx, c)
}
