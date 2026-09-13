// Package notify writes auth-service's transactional e-mail: the four letters
// this service sends, in Croatian, with the links that make them work.
//
// It sits next to the service rather than in the shared mail package because the
// copy is THIS service's business: what a verification letter says is not a
// transport concern, and the shared package stays a transport.
package notify

import (
	"context"
	"fmt"
	"html"
	"log/slog"

	sharedmail "github.com/fv-fer/emptio/internal/pkg/mail"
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

// Send is the one entry point: it logs what it did (never the token), and a
// failure is returned to the caller, which decides whether the request can
// continue without it.
func (n *Notifier) Send(ctx context.Context, to, subject, text, html string) error {
	if n.Sender == nil {
		n.Logger.Warn("no mail transport configured — letter not sent", "to", to, "subject", subject)
		return fmt.Errorf("notify: no mail transport")
	}
	if err := n.Sender.Send(ctx, sharedmail.Message{To: to, Subject: subject, Text: text, HTML: html}); err != nil {
		n.Logger.Error("send letter", "to", to, "subject", subject, "error", err)
		return err
	}
	n.Logger.Info("letter sent", "to", to, "subject", subject)
	return nil
}

// VerifyEmail asks a new account to confirm its address.
func (n *Notifier) VerifyEmail(ctx context.Context, to, name, token string) error {
	link := n.link("/verify-email", token)
	subject := "Potvrdite svoju e-poštu"
	text := fmt.Sprintf(`Bok %s,

hvala na registraciji na %s.

Potvrdite svoju adresu e-pošte na ovoj poveznici:
%s

Poveznica vrijedi 24 sata i može se iskoristiti samo jednom. Ako se niste
registrirali, slobodno zanemarite ovu poruku — bez potvrde račun ne može
objavljivati oglase ni slati poruke prodavateljima.

%s`, name, n.Brand, link, n.Brand)
	html := n.wrap(subject, fmt.Sprintf(`
		<p>Bok %s,</p>
		<p>hvala na registraciji na <strong>%s</strong>.</p>
		<p><a href="%s">Potvrdite svoju adresu e-pošte</a></p>
		<p class="meta">Poveznica vrijedi 24 sata i može se iskoristiti samo jednom.
		Ako se niste registrirali, slobodno zanemarite ovu poruku.</p>`,
		html.EscapeString(name), html.EscapeString(n.Brand), link))
	return n.Send(ctx, to, subject, text, html)
}

// ResetPassword sends the one link that can set a new password.
func (n *Notifier) ResetPassword(ctx context.Context, to, name, token string) error {
	link := n.link("/reset-password", token)
	subject := "Nova lozinka"
	text := fmt.Sprintf(`Bok %s,

netko je zatražio novu lozinku za svoj račun na %s.

Postavite novu lozinku ovdje:
%s

Poveznica vrijedi 30 minuta i može se iskoristiti samo jednom. Postavljanjem
nove lozinke odjavljujete sve ostale uređaje. Ako to niste zatražili, ne morate
ništa učiniti — vaša lozinka ostaje nepromijenjena.

%s`, name, n.Brand, link, n.Brand)
	html := n.wrap(subject, fmt.Sprintf(`
		<p>Bok %s,</p>
		<p>netko je zatražio novu lozinku za svoj račun na <strong>%s</strong>.</p>
		<p><a href="%s">Postavite novu lozinku</a></p>
		<p class="meta">Poveznica vrijedi 30 minuta i može se iskoristiti samo jednom.
		Postavljanjem nove lozinke odjavljujete sve ostale uređaje.</p>`,
		html.EscapeString(name), html.EscapeString(n.Brand), link))
	return n.Send(ctx, to, subject, text, html)
}

// ChangeEmail confirms a NEW address. It goes to the new one on purpose: the
// whole point is to prove that address exists and belongs to this person.
func (n *Notifier) ChangeEmail(ctx context.Context, to, name, token string) error {
	link := n.link("/verify-email", token+"&change=1")
	subject := "Potvrdite novu adresu"
	text := fmt.Sprintf(`Bok %s,

zatražili ste promjenu adrese e-pošte na svom računu na %s.

Potvrdite novu adresu (%s) ovdje:
%s

Poveznica vrijedi 24 sata. Do tada se račun i dalje služi starom adresom, pa
pogrešno upisana adresa ne može zaključati vaš račun.

%s`, name, n.Brand, to, link, n.Brand)
	html := n.wrap(subject, fmt.Sprintf(`
		<p>Bok %s,</p>
		<p>zatražili ste promjenu adrese e-pošte na svom računu na <strong>%s</strong>.</p>
		<p><a href="%s">Potvrdite novu adresu</a> (%s)</p>
		<p class="meta">Do potvrde se račun i dalje služi starom adresom, pa pogrešno
		upisana adresa ne može zaključati vaš račun.</p>`,
		html.EscapeString(name), html.EscapeString(n.Brand), link, html.EscapeString(to)))
	return n.Send(ctx, to, subject, text, html)
}

// WrongProvider explains a reset request for an account that has no password:
// a reset link for a Google-only account would be a dead end, and saying why is
// friendlier than saying nothing.
func (n *Notifier) WrongProvider(ctx context.Context, to, name, provider string) error {
	subject := "Račun se prijavljuje putem " + provider
	text := fmt.Sprintf(`Bok %s,

za ovaj račun na %s nema lozinke — prijavljujete se putem %s.

Ako se želite prijavljivati lozinkom, postavite je u postavkama računa nakon
prijave putem %s. Ako niste vi zatražili ovu poruku, slobodno je zanemarite.

%s`, name, n.Brand, provider, provider, n.Brand)
	return n.Send(ctx, to, subject, text, n.wrap(subject, fmt.Sprintf(
		`<p>Bok %s,</p><p>za ovaj račun na <strong>%s</strong> nema lozinke — prijavljujete se putem %s.</p>
		 <p class="meta">Lozinku možete postaviti u postavkama računa nakon prijave.</p>`,
		html.EscapeString(name), html.EscapeString(n.Brand), html.EscapeString(provider))))
}

// link builds an absolute URL into the web app. It never logs or returns a
// token anywhere else.
func (n *Notifier) link(path, token string) string {
	return fmt.Sprintf("%s%s?token=%s", n.BaseURL, path, token)
}

// wrap is the one HTML shell every letter shares: the name at the top, the
// content, and a footer that says who sent it.
func (n *Notifier) wrap(title, body string) string {
	return fmt.Sprintf(`<!doctype html><html lang="hr"><head><meta charset="utf-8">
<title>%s</title>
<style>
  body { font-family: system-ui, -apple-system, "Segoe UI", sans-serif; color: #1c1b19; line-height: 1.55; }
  .wrap { max-width: 520px; margin: 0 auto; padding: 28px 22px; }
  .brand { font-weight: 700; font-size: 18px; letter-spacing: -.01em; }
  a { color: #1c6b4b; }
  .meta { color: #6b6a66; font-size: 13px; }
  hr { border: none; border-top: 1px solid #e6e3dd; margin: 22px 0; }
</style></head>
<body><div class="wrap">
  <div class="brand">%s</div>
  <hr>
  %s
  <hr>
  <p class="meta">Ovu poruku šalje %s. Ako vam nešto nije jasno, odgovorite na nju.</p>
</div></body></html>`, html.EscapeString(title), html.EscapeString(n.Brand), body, html.EscapeString(n.Brand))
}
