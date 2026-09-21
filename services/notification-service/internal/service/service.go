// Package service is the notification service's decision layer: it decides
// whether something may be sent, renders the letter, retries what is worth
// retrying, and records what happened.
//
// The flow for one request is deliberately boring: validate, check
// preferences, claim the dedupe key, render, send, record. Everything that can
// be skipped is skipped with a row that says why, because a delivery log that
// only contains the successes answers none of the questions anybody asks it.
//
// The log IS the record: there is no notifications.sent topic. One row per
// attempt, written before the attempt is reported, is what the service would
// have published anyway — and unlike an event it can be read back by whoever
// asks "did my letter go out".
package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/fv-fer/emptio/internal/pkg/idgen"
	"github.com/fv-fer/emptio/services/notification-service/internal/channels"
	"github.com/fv-fer/emptio/services/notification-service/internal/model"
	"github.com/fv-fer/emptio/services/notification-service/internal/templates"
)

// Repository is the service's view of persistence.
type Repository interface {
	Claim(ctx context.Context, e model.LogEntry) (bool, error)
	Finish(ctx context.Context, id, status string, attempts int, errMsg, providerID string, sentAt *time.Time) error
	CountSince(ctx context.Context, userID, kind, channel string, since time.Time) (int, error)
	Enabled(ctx context.Context, userID, kind, channel string) (bool, error)
	Prefs(ctx context.Context, userID string) ([]model.Pref, error)
	SetPref(ctx context.Context, userID, kind, channel string, enabled bool) error
	Devices(ctx context.Context, userID string) ([]model.Device, error)
	UpsertDevice(ctx context.Context, d model.Device) error
	DeleteDevice(ctx context.Context, userID, token string) (bool, error)
	DeleteDeadToken(ctx context.Context, token string) error
	CreateUnsubscribe(ctx context.Context, hash, userID, kind string) error
	UnsubscribeFor(ctx context.Context, hash string) (string, string, error)
	Contact(ctx context.Context, userID string) (*model.Contact, error)
	UpsertContact(ctx context.Context, c model.Contact) error
}

// Config is the service's settings, read from the environment by cmd.
type Config struct {
	// Brand is the product name the letters are signed with (BRAND_NAME). It
	// fills Data.Brand whenever the caller did not, so a letter can never go out
	// signed by nobody.
	Brand string
	// BaseURL is the public site (APP_BASE_URL): listing links and the search
	// link point at it, because the web app owns those routes.
	BaseURL string
	// APIBaseURL is the public origin that serves /api/v1 (API_BASE_URL, the
	// gateway). It is separate from BaseURL because the unsubscribe link points
	// at a PAGE THE API SERVES, not at the site: built from the site's origin it
	// was http://localhost:3000/api/v1/... — a Next.js 404 for the one reader who
	// was trying to stop the letters.
	APIBaseURL string
	// UnsubscribeSecret signs the unsubscribe token (UNSUBSCRIBE_SECRET,
	// falling back to JWT_SECRET). Rotating it invalidates the unsubscribe links
	// already sitting in people's inboxes, which is why it is its own setting.
	UnsubscribeSecret string
	// DailyCap is the most alerts one person may get per day per channel
	// (NOTIFICATION_DAILY_CAP, default 20). Transactional letters are exempt.
	DailyCap int
	// Attempts is how many times a transient failure is retried
	// (NOTIFICATION_ATTEMPTS, default 3).
	Attempts int
	// Backoff is the first retry delay, doubled per attempt.
	Backoff time.Duration
	// DeferTick is how often deferred (not_before) requests are looked for
	// (NOTIFICATION_DEFER_TICK, default 20s). Coarse on purpose: the field is
	// used for "after 07:00", not for cron precision.
	DeferTick time.Duration
}

// Service renders and delivers notifications.
type Service struct {
	repo     Repository
	channels map[string]channels.Channel
	cfg      Config
	logger   *slog.Logger
	// now is a seam for tests (quiet-hour arithmetic and dedupe windows are
	// otherwise untestable without sleeping).
	now func() time.Time
	// deferred holds the requests whose not_before is in the future.
	deferred *deferral
}

// New builds the service. A nil channel is not allowed to be registered: an
// unknown channel is a failure the caller sees in the log, not a silent no-op.
func New(repo Repository, chans []channels.Channel, cfg Config, logger *slog.Logger) *Service {
	if cfg.Attempts <= 0 {
		cfg.Attempts = 3
	}
	if cfg.Backoff <= 0 {
		cfg.Backoff = 200 * time.Millisecond
	}
	if cfg.DailyCap <= 0 {
		cfg.DailyCap = 20
	}
	set := make(map[string]channels.Channel, len(chans))
	for _, c := range chans {
		if c != nil {
			set[c.Name()] = c
		}
	}
	if cfg.DeferTick <= 0 {
		cfg.DeferTick = 20 * time.Second
	}
	return &Service{
		repo: repo, channels: set, cfg: cfg, logger: logger,
		now:      func() time.Time { return time.Now().UTC() },
		deferred: newDeferral(cfg.DeferTick),
	}
}

// Process handles one notifications.requested event (or one alert fanned out
// into per-channel requests). It returns an error only when the message should
// be parked on the DLQ: a permanent failure — a bad address, a template that
// does not exist — is recorded and swallowed, because retrying it changes
// nothing and failing the consumer would stop everything behind it.
func (s *Service) Process(ctx context.Context, req model.Request) error {
	if req.ID == "" {
		req.ID = idgen.NewID()
	}
	if req.Channel == "" {
		req.Channel = model.ChannelEmail
	}
	if req.CreatedAt.IsZero() {
		req.CreatedAt = s.now()
	}
	entry := model.LogEntry{
		ID:        req.ID,
		RequestID: req.ID,
		UserID:    req.UserID,
		Channel:   req.Channel,
		Kind:      req.Kind(),
		Template:  req.Template,
		To:        req.To,
		DedupeKey: req.EffectiveDedupeKey(),
		Status:    model.StatusQueued,
		CreatedAt: req.CreatedAt,
	}

	// Both resolutions happen BEFORE the log row is built, because both change
	// what the row records: the address the letter actually went to, and the
	// name in its first sentence. A producer that knows a user_id and nothing
	// else is the normal case for anything that starts in another service.
	if err := s.resolveRequest(ctx, &req); err != nil {
		return err
	}
	entry.UserID, entry.To = req.UserID, req.To
	// An e-mail with no address after the lookup is a permanent failure, not a
	// delivery problem: there is nothing to retry, and the log has to say why
	// rather than pretend a letter nobody can receive went out.
	if req.Channel == model.ChannelEmail && strings.TrimSpace(req.To) == "" {
		return s.terminal(ctx, entry, model.StatusFailed, "no e-mail address on file")
	}

	ch := s.channels[req.Channel]
	if ch == nil {
		return s.terminal(ctx, entry, model.StatusFailed, "unknown channel "+req.Channel)
	}
	purpose := templates.Purpose(req.Template)
	if !templates.Has(purpose) {
		return s.terminal(ctx, entry, model.StatusFailed, "unknown template "+req.Template)
	}

	// Preferences and the daily cap gate everything except transactional mail.
	// A verification letter is not a newsletter: there is no switch for it, and
	// nobody may turn it off for somebody else.
	if entry.Kind != model.KindAuth && req.UserID != "" {
		enabled, err := s.repo.Enabled(ctx, req.UserID, entry.Kind, req.Channel)
		if err != nil {
			return fmt.Errorf("read preferences: %w", err)
		}
		if !enabled {
			return s.terminal(ctx, entry, model.StatusSkipped, "turned off in preferences")
		}
		sent, err := s.repo.CountSince(ctx, req.UserID, entry.Kind, req.Channel, s.now().Add(-24*time.Hour))
		if err != nil {
			return fmt.Errorf("count today's notifications: %w", err)
		}
		if sent >= s.cfg.DailyCap {
			return s.terminal(ctx, entry, model.StatusSkipped,
				fmt.Sprintf("daily cap reached (%d)", s.cfg.DailyCap))
		}
	}

	claimed, err := s.repo.Claim(ctx, entry)
	if err != nil {
		return err
	}
	if !claimed {
		// The same request again: Kafka is at-least-once, so this is the normal
		// case after a consumer restart, not an error.
		s.logger.Info("notification already handled, not sent twice",
			"dedupe_key", entry.DedupeKey, "template", entry.Template, "to", entry.To)
		return nil
	}

	if due := req.NotBefore; !due.IsZero() && due.After(s.now()) {
		if s.deferred.add(entry.ID, req, due) {
			s.logger.Info("notification deferred", "template", entry.Template,
				"to", entry.To, "not_before", due.UTC().Format(time.RFC3339))
			return nil
		}
		// The deferral queue is full or the service is shutting down: send it
		// now rather than lose it. Late is better than never.
		s.logger.Warn("deferral queue full, sending now", "template", entry.Template, "to", entry.To)
	}
	return s.send(ctx, entry, req, ch)
}

// Run drains the deferral queue until ctx is cancelled. It is the second half
// of not_before: the consumer cannot wait, so waiting happens here.
func (s *Service) Run(ctx context.Context) {
	s.deferred.run(ctx, func(ctx context.Context, entry model.LogEntry, req model.Request) {
		ch := s.channels[req.Channel]
		if ch == nil {
			return
		}
		if err := s.send(ctx, entry, req, ch); err != nil {
			s.logger.Error("deferred notification failed", "error", err, "template", req.Template, "to", req.To)
		}
	})
}

// Stop ends the deferral loop.
func (s *Service) Stop() { s.deferred.stop() }

// send is deliver's body: render, then send with retries.
func (s *Service) send(ctx context.Context, entry model.LogEntry, req model.Request, ch channels.Channel) error {
	data := req.Data
	if data.Brand == "" {
		data.Brand = s.cfg.Brand
	}
	headers := map[string]string{}
	if entry.Kind != model.KindAuth && req.UserID != "" {
		link, err := s.unsubscribeLink(ctx, req)
		if err != nil {
			// A letter without a way out is worse than a letter that is late,
			// but it is still better than no letter: the preference is what has
			// to be written, and it is written first.
			s.logger.Error("unsubscribe link", "error", err, "user_id", req.UserID)
		} else {
			data.UnsubscribeLink = link
			headers["List-Unsubscribe"] = "<" + link + ">"
			headers["List-Unsubscribe-Post"] = "List-Unsubscribe=One-Click"
		}
	}

	letter, err := templates.Render(templates.Purpose(entry.Template), data)
	if err != nil {
		// A letter that cannot be rendered is a bug in the template, not a
		// delivery problem: record it and move on.
		s.logger.Error("render letter", "error", err, "template", entry.Template)
		return s.finish(ctx, entry, model.StatusFailed, 0, err.Error(), "", nil)
	}

	msg := channels.Message{
		To:      entry.To,
		Subject: letter.Subject,
		Text:    letter.Text,
		HTML:    letter.HTML,
		Push:    letter.Push,
		Headers: headers,
	}

	var (
		lastErr  error
		attempts int
	)
	// attempts counts the sends actually made, which is what the log and the
	// event report: a permanent refusal is ONE attempt, not the three the
	// configuration allows.
	for attempts < s.cfg.Attempts {
		attempts++
		providerID, err := ch.Send(ctx, msg)
		if err == nil {
			s.logger.Info("notification sent", "channel", entry.Channel, "template", entry.Template,
				"to", entry.To, "attempts", attempts)
			sentAt := s.now()
			return s.finish(ctx, entry, model.StatusSent, attempts, "", providerID, &sentAt)
		}
		lastErr = err
		if errors.Is(err, channels.ErrDeadDevice) {
			if err := s.repo.DeleteDeadToken(ctx, entry.To); err != nil {
				s.logger.Error("delete dead device token", "error", err)
			} else {
				s.logger.Info("removed dead device token", "user_id", entry.UserID)
			}
			break
		}
		if channels.IsPermanent(err) {
			break
		}
		if attempts < s.cfg.Attempts {
			delay := s.cfg.Backoff << (attempts - 1)
			s.logger.Warn("notification failed, retrying", "attempt", attempts, "in", delay.String(),
				"template", entry.Template, "to", entry.To, "error", err)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
		}
	}

	s.logger.Error("notification failed", "channel", entry.Channel, "template", entry.Template,
		"to", entry.To, "attempts", attempts, "error", lastErr)
	permanent := channels.IsPermanent(lastErr)
	if err := s.finish(ctx, entry, model.StatusFailed, attempts, lastErr.Error(), "", nil); err != nil {
		return err
	}
	if !permanent {
		// Transient and still failing after every attempt: the message belongs
		// on the DLQ, where an operator can see it. The row is already `failed`.
		return fmt.Errorf("deliver %s to %s: %w", entry.Template, entry.To, lastErr)
	}
	return nil
}

// finish writes the outcome to the delivery log — the last thing that happens
// for a request and the only record of it. The row carries the status, the
// attempts, the provider's id and the reason, which is everything the retired
// notifications.sent event carried; the caller has already logged the one line
// an operator reads.
func (s *Service) finish(ctx context.Context, entry model.LogEntry, status string, attempts int, errMsg, providerID string, sentAt *time.Time) error {
	return s.repo.Finish(ctx, entry.ID, status, attempts, errMsg, providerID, sentAt)
}

// terminal records an outcome for a request that never reached a channel
// (unknown channel, unknown template, preferences, the cap). The row is claimed
// first, so the same request cannot be recorded — or sent — twice.
func (s *Service) terminal(ctx context.Context, entry model.LogEntry, status, reason string) error {
	claimed, err := s.repo.Claim(ctx, entry)
	if err != nil {
		return err
	}
	if !claimed {
		s.logger.Info("notification already handled, not sent twice",
			"dedupe_key", entry.DedupeKey, "template", entry.Template, "to", entry.To)
		return nil
	}
	if status == model.StatusFailed {
		s.logger.Error("notification not sent", "reason", reason, "template", entry.Template, "to", entry.To)
	} else {
		s.logger.Info("notification skipped", "reason", reason, "template", entry.Template, "to", entry.To)
	}
	return s.finish(ctx, entry, status, 0, reason, "", nil)
}

// resolveRequest fills in what a producer could not know: an address, and the
// other party's display name.
//
//   - An EMPTY `to` is resolved from the contact directory. That directory
//     exists for exactly this ("an event that names only a user_id"), and the
//     alternative — every producer keeping its own copy of people's addresses —
//     is worse in every way.
//   - `subject_user_id` becomes SubjectName. It is how "Ana traži rezervaciju"
//     can be said at all when the service that knows about the reservation
//     knows an id and not a name. An id that cannot be resolved leaves the
//     sentence phrased to survive it; nothing here ever puts an id in a letter.
//
// Push and SMS addresses are NOT resolved: a device token and a phone number
// are not in the address book, so an empty one there is a real error rather
// than a lookup.
func (s *Service) resolveRequest(ctx context.Context, req *model.Request) error {
	if req.UserID == "" {
		return nil
	}
	if req.Channel == model.ChannelEmail && (strings.TrimSpace(req.To) == "" || req.Data.Name == "") {
		contact, err := s.repo.Contact(ctx, req.UserID)
		if err != nil {
			return fmt.Errorf("resolve address: %w", err)
		}
		if contact != nil {
			if req.To == "" {
				req.To = contact.Email
			}
			// The greeting, too: a producer that knows the account and not the
			// person should not produce "Bok," — the directory has the name for
			// exactly the same reason it has the address.
			if req.Data.Name == "" {
				req.Data.Name = contact.Name
			}
		}
	}
	if subjectID := strings.TrimSpace(req.Data.SubjectUserID); subjectID != "" && req.Data.SubjectName == "" {
		contact, err := s.repo.Contact(ctx, subjectID)
		if err != nil {
			return fmt.Errorf("resolve subject name: %w", err)
		}
		if contact != nil {
			req.Data.SubjectName = contact.Name
		}
		if req.Data.SubjectName == "" {
			s.logger.Info("subject name not on file, using the neutral phrasing",
				"subject_user_id", subjectID, "template", req.Template)
		}
	}
	return nil
}

// unsubscribeLink returns the URL that turns this kind off without a sign-in,
// creating the stored (hashed) token the first time.
//
// The token is derived from (user, kind) rather than drawn at random, so every
// letter carries the SAME link: mail clients cache List-Unsubscribe values, and
// a fresh token per letter would grow the table by one row per alert for no
// benefit. The table stores only the hash — the value that travelled in a mail
// is never in the database, the same rule auth_tokens follows.
func (s *Service) unsubscribeLink(ctx context.Context, req model.Request) (string, error) {
	kind := req.Kind()
	token := s.unsubscribeToken(req.UserID, kind)
	if err := s.repo.CreateUnsubscribe(ctx, hashToken(token), req.UserID, kind); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/api/v1/notifications/unsubscribe?token=%s", strings.TrimSuffix(s.cfg.APIBaseURL, "/"), token), nil
}

// unsubscribeToken is HMAC(secret, "unsubscribe|user|kind") in hex.
func (s *Service) unsubscribeToken(userID, kind string) string {
	mac := hmac.New(sha256.New, []byte(s.cfg.UnsubscribeSecret))
	mac.Write([]byte("unsubscribe|" + userID + "|" + kind))
	return hex.EncodeToString(mac.Sum(nil))
}

// hashToken is the SHA-256 of the token as presented, which is what the
// database stores.
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
