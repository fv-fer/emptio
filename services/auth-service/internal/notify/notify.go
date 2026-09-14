// Package notify writes auth-service's transactional e-mail: the four letters
// this service sends, in Croatian, with the links that make them work.
//
// It sits next to the service rather than in the shared mail package because the
// copy is THIS service's business: what a verification letter says is not a
// transport concern, and the shared package stays a transport.
//
// The words themselves live in ./templates — one directory per letter, with its
// subject, its plain text and its HTML. This file is the part that is code: who
// gets a letter, which link it carries, and what happens when the transport
// refuses.
package notify

import (
	"context"
	"fmt"
	"log/slog"

	sharedmail "github.com/fv-fer/emptio/internal/pkg/mail"
	"github.com/fv-fer/emptio/services/auth-service/internal/notify/templates"
)

// Sender is the transport (internal/pkg/mail), narrowed to what this package
// needs.
type Sender interface {
	Send(ctx context.Context, m sharedmail.Message) error
}

// Notifier renders and sends. Brand is the product's display name (the
// conclusion of the branding work; "emptio" until the name lands) and BaseURL is
// the public site the links point at.
type Notifier struct {
	Sender  Sender
	Brand   string
	BaseURL string
	Logger  *slog.Logger
}

// New builds a Notifier. A nil sender is allowed and makes every send fail
// loudly — which is what a deployment without MAIL_HOST should look like.
func New(sender Sender, brand, baseURL string, logger *slog.Logger) *Notifier {
	return &Notifier{Sender: sender, Brand: brand, BaseURL: baseURL, Logger: logger}
}

// VerifyEmail asks a new account to confirm its address.
func (n *Notifier) VerifyEmail(ctx context.Context, to, name, token string) error {
	return n.send(ctx, to, templates.VerifyEmail, templates.Data{
		Name: name,
		Link: n.link("/verify-email", token),
	})
}

// ResetPassword sends the one link that can set a new password.
func (n *Notifier) ResetPassword(ctx context.Context, to, name, token string) error {
	return n.send(ctx, to, templates.ResetPassword, templates.Data{
		Name: name,
		Link: n.link("/reset-password", token),
	})
}

// ChangeEmail confirms a NEW address. It goes to the new one on purpose: the
// whole point is to prove that address exists and belongs to this person.
func (n *Notifier) ChangeEmail(ctx context.Context, to, name, token string) error {
	return n.send(ctx, to, templates.ChangeEmail, templates.Data{
		Name: name,
		// The address being confirmed, so the letter can name it: the reader has
		// to be able to see that the typo they fear is not in there.
		Email: to,
		Link:  n.link("/verify-email", token+"&change=1"),
	})
}

// WrongProvider explains a reset request for an account that has no password:
// a reset link for a Google-only account would be a dead end, and saying why is
// friendlier than saying nothing.
func (n *Notifier) WrongProvider(ctx context.Context, to, name, provider string) error {
	return n.send(ctx, to, templates.WrongProvider, templates.Data{
		Name:     name,
		Provider: provider,
	})
}

// send renders one letter from its templates and hands it to the transport.
//
// The brand is filled in HERE rather than by each caller: a letter that forgot
// it would go out signed by nobody, and the signature is the one line every
// letter has. The log line carries the purpose (which letter) and never the
// token.
func (n *Notifier) send(ctx context.Context, to string, purpose templates.Purpose, data templates.Data) error {
	data.Brand = n.Brand
	letter, err := templates.Render(purpose, data)
	if err != nil {
		// A letter that cannot be built is a bug (a missing file, a renamed
		// field), and swallowing it would leave somebody waiting for a link
		// that was never going to arrive.
		n.Logger.Error("render letter", "purpose", string(purpose), "to", to, "error", err)
		return err
	}
	if n.Sender == nil {
		n.Logger.Warn("no mail transport configured — letter not sent",
			"to", to, "subject", letter.Subject, "purpose", string(purpose))
		return fmt.Errorf("notify: no mail transport")
	}
	if err := n.Sender.Send(ctx, sharedmail.Message{
		To:      to,
		Subject: letter.Subject,
		Text:    letter.Text,
		HTML:    letter.HTML,
	}); err != nil {
		n.Logger.Error("send letter", "to", to, "subject", letter.Subject, "purpose", string(purpose), "error", err)
		return err
	}
	n.Logger.Info("letter sent", "to", to, "subject", letter.Subject, "purpose", string(purpose))
	return nil
}

// link builds an absolute URL into the web app. It never logs or returns a
// token anywhere else.
func (n *Notifier) link(path, token string) string {
	return fmt.Sprintf("%s%s?token=%s", n.BaseURL, path, token)
}
