package publisher

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"time"

	"github.com/fv-fer/emptio/internal/pkg/idgen"
	"github.com/fv-fer/emptio/services/auth-service/internal/model"
)

// Notifier asks the notification service for auth-service's four letters.
//
// It used to BE the mailer — it rendered templates and spoke SMTP inside a
// request handler. It is now a request: the token is still minted here (this
// service owns auth_tokens), the link is still built here, and everything from
// rendering to retrying to the delivery log belongs to
// services/notification-service. See docs/plans/notifications-saved-searches-
// and-vision.md §1.
//
// It lives in the publisher package because that is what it does: publishes
// notifications.requested.
type Notifier struct {
	Pub   RequestPublisher
	Brand string
	// BaseURL is the public site the links point at (APP_BASE_URL): the
	// browser's address for the web app, not the compose-internal one.
	BaseURL string
	Logger  *slog.Logger
}

// RequestPublisher is the one method a notifier needs.
type RequestPublisher interface {
	PublishNotificationRequested(ctx context.Context, req model.NotificationRequest) error
}

// NewNotifier builds the notifier.
func NewNotifier(pub RequestPublisher, brand, baseURL string, logger *slog.Logger) *Notifier {
	return &Notifier{Pub: pub, Brand: brand, BaseURL: baseURL, Logger: logger}
}

// VerifyEmail asks a new account to confirm its address.
func (n *Notifier) VerifyEmail(ctx context.Context, userID, to, name, token string) error {
	return n.request(ctx, "email", userID, to, TemplateVerifyEmail, map[string]string{
		"name": name,
		"link": n.link("/verify-email", token),
	}, dedupe(TemplateVerifyEmail, token))
}

// ResetPassword sends the one link that can set a new password.
func (n *Notifier) ResetPassword(ctx context.Context, userID, to, name, token string) error {
	return n.request(ctx, "email", userID, to, TemplateResetPassword, map[string]string{
		"name": name,
		"link": n.link("/reset-password", token),
	}, dedupe(TemplateResetPassword, token))
}

// ChangeEmail confirms a NEW address. It goes to the new one on purpose: the
// whole point is to prove that address exists and belongs to this person.
func (n *Notifier) ChangeEmail(ctx context.Context, userID, to, name, token string) error {
	return n.request(ctx, "email", userID, to, TemplateChangeEmail, map[string]string{
		"name": name,
		// The address being confirmed, so the letter can name it: the reader
		// has to be able to see that the typo they fear is not in there.
		"email": to,
		// `change=1` is what tells the verify-email page that this token
		// confirms an address change rather than the account's first address.
		"link": n.link("/verify-email", token+"&change=1"),
	}, dedupe(TemplateChangeEmail, token))
}

// WrongProvider explains a reset request for an account that has no password:
// a reset link for a Google-only account would be a dead end, and saying why is
// friendlier than saying nothing.
func (n *Notifier) WrongProvider(ctx context.Context, userID, to, name, provider string) error {
	return n.request(ctx, "email", userID, to, TemplateWrongProvider, map[string]string{
		"name":     name,
		"provider": provider,
	}, "")
}

// VerifyPhone sends the 6-digit code that proves a phone number. It goes by SMS
// rather than e-mail because the device that receives it is the thing being
// proved.
//
// It carries NO explicit dedupe key, unlike the letters, and that is the whole
// point of the difference: their key is the token's hash, which is unique per
// letter, while a six-digit code repeats across people by design — a million
// possibilities and thousands of codes a day means collisions are routine. A key
// built from the code would make the second person's code look like a
// redelivery of the first and DROP the message. The request id is the honest
// identity of "this SMS" (the log falls back to it), and it still makes a
// redelivered Kafka event harmless.
func (n *Notifier) VerifyPhone(ctx context.Context, userID, to, name, code string) error {
	return n.request(ctx, "sms", userID, to, TemplateVerifyPhone, map[string]string{
		"name": name,
		"code": code,
	}, "")
}

// Template names, which are also the notification service's template
// directories. They are duplicated here on purpose: this service names a
// letter, and a typo has to fail loudly at the far end rather than render
// nothing.
const (
	TemplateVerifyEmail   = "verify_email"
	TemplateResetPassword = "reset_password"
	TemplateChangeEmail   = "change_email"
	TemplateWrongProvider = "wrong_provider"
	TemplateVerifyPhone   = "verify_phone"
)

// request publishes one notification request. The brand goes in the data rather
// than being assumed by the far end, so the letters keep saying whatever this
// deployment says (and the notification service fills it in anyway if a caller
// forgets).
func (n *Notifier) request(ctx context.Context, channel, userID, to, template string, data map[string]string, dedupeKey string) error {
	if n.Pub == nil {
		n.Logger.Warn("no notification publisher — message not requested",
			"to", to, "template", template)
		return fmt.Errorf("notifier: no publisher")
	}
	data["brand"] = n.Brand
	req := model.NotificationRequest{
		ID:        idgen.NewID(),
		UserID:    userID,
		Channel:   channel,
		Template:  template,
		To:        to,
		Data:      data,
		DedupeKey: dedupeKey,
		CreatedAt: time.Now().UTC(),
	}
	if err := n.Pub.PublishNotificationRequested(ctx, req); err != nil {
		n.Logger.Error("request notification", "to", to, "template", template, "error", err)
		return err
	}
	// The log line carries the message and the recipient, never the secret: a
	// link or a code is in the event and in the recipient's inbox, and nowhere
	// else.
	n.Logger.Info("notification requested", "to", to, "channel", channel, "template", template)
	return nil
}

// dedupe builds the key that makes a redelivered event harmless. The token's
// HASH is used rather than the token: the key ends up in a database column, and
// the plaintext of a verification link has no business being there.
func dedupe(template, token string) string {
	if token == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(token))
	return template + ":" + hex.EncodeToString(sum[:])
}

// link builds an absolute URL into the web app.
func (n *Notifier) link(path, token string) string {
	return fmt.Sprintf("%s%s?token=%s", n.BaseURL, path, token)
}
