// Package mail sends transactional e-mail over SMTP.
//
// It is deliberately the TRANSPORT and nothing else: no templates, no Croatian
// copy, no knowledge of verification tokens or password resets. Those belong to
// the service that owns them (auth-service/internal/notify), which builds a
// Message and hands it here.
//
// SMTP rather than a vendor SDK because every provider (Brevo, Resend, SES,
// Postmark) speaks it — so choosing a provider is configuration instead of code,
// and a local inbox (Mailpit in docker/infrastructure.yml) makes the whole flow
// testable without an account, an API key or an internet connection.
package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"sort"
	"strconv"
	"time"
)

// Message is one letter. Text is required (a mail a client refuses to render
// still has to say something); HTML is optional and, when present, is sent as
// the alternative a client prefers.
type Message struct {
	To      string
	Subject string
	Text    string
	HTML    string
	// Headers are extra headers, written after the standard ones. They exist
	// for List-Unsubscribe and its one-click companion, which Gmail and Yahoo
	// require of bulk senders — but this package does not know what they mean,
	// only that a header name is a token and a value is one line.
	Headers map[string]string
}

// Sender is what the services depend on. One method, so a vendor adapter or a
// test double is a small thing to write.
type Sender interface {
	Send(ctx context.Context, m Message) error
}

// Config is the SMTP connection: host, port, optional credentials, the envelope
// sender, and how the connection is secured.
type Config struct {
	Host     string
	Port     int
	User     string
	Password string
	// From is the envelope/header address ("no-reply@example.com"); FromName is
	// the display name the recipient sees, which is the product's name.
	From     string
	FromName string
	// TLS is "starttls" (595+, the default), "tls" (implicit, 465) or "none"
	// (a local inbox such as Mailpit).
	TLS string
	// Timeout bounds one send. A wedged SMTP server must not hold a request
	// handler open; the caller treats a failed send as "logged, not fatal".
	Timeout time.Duration
}

// New returns a Sender for cfg. An empty Host yields a sender that refuses
// every message with a clear error rather than silently doing nothing: a
// deployment without mail configured should say so in the logs, not look like it
// is sending letters.
func New(cfg Config, logger *slog.Logger) Sender {
	if cfg.Port == 0 {
		cfg.Port = 587
	}
	if cfg.TLS == "" {
		cfg.TLS = "starttls"
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 10 * time.Second
	}
	if cfg.Host == "" {
		return unconfigured{logger: logger}
	}
	return &smtpSender{cfg: cfg, logger: logger}
}

type unconfigured struct{ logger *slog.Logger }

func (u unconfigured) Send(_ context.Context, m Message) error {
	u.logger.Warn("mail not configured (MAIL_HOST is empty) — letter not sent",
		"to", m.To, "subject", m.Subject)
	return fmt.Errorf("mail: no MAIL_HOST configured")
}

type smtpSender struct {
	cfg    Config
	logger *slog.Logger
}

func (s *smtpSender) Send(ctx context.Context, m Message) error {
	if m.To == "" {
		return fmt.Errorf("mail: no recipient")
	}
	raw, err := buildMessage(s.cfg, m)
	if err != nil {
		return err
	}
	addr := net.JoinHostPort(s.cfg.Host, strconv.Itoa(s.cfg.Port))

	// The dial and the SMTP conversation both respect the deadline; a stuck
	// server must not pin a request.
	deadline := time.Now().Add(s.cfg.Timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	dialer := &net.Dialer{Timeout: s.cfg.Timeout}

	var conn net.Conn
	switch s.cfg.TLS {
	case "tls":
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{ServerName: s.cfg.Host, MinVersion: tls.VersionTLS12})
	default:
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("mail: dial %s: %w", addr, err)
	}
	_ = conn.SetDeadline(deadline)

	c, err := smtp.NewClient(conn, s.cfg.Host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("mail: smtp handshake: %w", err)
	}
	defer func() { _ = c.Close() }()

	// STARTTLS when the server offers it and we are not already encrypted. A
	// server that does not offer it (Mailpit) is fine — that is what "starttls"
	// means, as opposed to "tls", which requires encryption from the first byte.
	if s.cfg.TLS == "starttls" {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(&tls.Config{ServerName: s.cfg.Host, MinVersion: tls.VersionTLS12}); err != nil {
				return fmt.Errorf("mail: starttls: %w", err)
			}
		}
	}
	if s.cfg.User != "" {
		if ok, _ := c.Extension("AUTH"); ok {
			if err := c.Auth(smtp.PlainAuth("", s.cfg.User, s.cfg.Password, s.cfg.Host)); err != nil {
				return fmt.Errorf("mail: auth: %w", err)
			}
		}
	}
	if err := c.Mail(s.cfg.From); err != nil {
		return fmt.Errorf("mail: envelope from: %w", err)
	}
	if err := c.Rcpt(m.To); err != nil {
		return fmt.Errorf("mail: envelope to: %w", err)
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("mail: data: %w", err)
	}
	if _, err := w.Write(raw); err != nil {
		return fmt.Errorf("mail: write: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("mail: close: %w", err)
	}
	return c.Quit()
}

// Render produces the exact RFC 5322 bytes a send would put on the wire. It is
// exported because it is the only part worth testing without a server, and
// because a deployment that has no SMTP configured can still log the letter it
// would have sent.
func Render(cfg Config, m Message) ([]byte, error) {
	return buildMessage(cfg, m)
}

// buildMessage renders the RFC 5322 bytes: a UTF-8 multipart/alternative when
// there is HTML, a single quoted-printable text part otherwise.
//
// Kept separate from the SMTP conversation so it can be tested without a server
// — the Croatian copy is full of diacritics, and getting the encoding wrong is
// the difference between "Nastavite s Googleom" and mojibake in somebody's
// inbox.
func buildMessage(cfg Config, m Message) ([]byte, error) {
	// The recipient is checked before a single byte is written. Go's net/smtp
	// guards the ENVELOPE against a newline (validateLine on MAIL/RCPT), but the
	// headers are ours to write — and a "\r\n" inside an address does not stay
	// inside it: it ends the To line and starts another header, so a letter to
	// "ana@example.com\r\nBcc: someone@else.com" arrives with a Bcc nobody wrote.
	// Registration accepts the address as typed, so this is reachable input.
	if _, err := mail.ParseAddress(m.To); err != nil {
		return nil, fmt.Errorf("mail: invalid recipient %q: %w", m.To, err)
	}
	var buf bytes.Buffer
	fromName := cfg.FromName
	if fromName == "" {
		fromName = cfg.From
	}
	fmt.Fprintf(&buf, "From: %s <%s>\r\n", encodeHeader(fromName), cfg.From)
	fmt.Fprintf(&buf, "To: %s\r\n", m.To)
	fmt.Fprintf(&buf, "Subject: %s\r\n", encodeHeader(m.Subject))
	fmt.Fprintf(&buf, "Date: %s\r\n", time.Now().UTC().Format(time.RFC1123Z))
	fmt.Fprintf(&buf, "Message-ID: <%d.%s>\r\n", time.Now().UnixNano(), cfg.From)
	buf.WriteString("MIME-Version: 1.0\r\n")
	// Extra headers, in a fixed order so a test (and a mail archive) sees the
	// same bytes twice. The name is checked as a token and the value goes
	// through encodeHeader for the same reason every other value does: a
	// newline in a header is a header injection, not an encoding detail.
	for _, name := range sortedKeys(m.Headers) {
		if !headerToken(name) {
			return nil, fmt.Errorf("mail: invalid header name %q", name)
		}
		fmt.Fprintf(&buf, "%s: %s\r\n", name, encodeHeader(m.Headers[name]))
	}

	if m.HTML == "" {
		buf.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
		buf.WriteString("Content-Transfer-Encoding: quoted-printable\r\n\r\n")
		qp := quotedprintable.NewWriter(&buf)
		if _, err := qp.Write([]byte(m.Text)); err != nil {
			return nil, fmt.Errorf("mail: encode body: %w", err)
		}
		if err := qp.Close(); err != nil {
			return nil, fmt.Errorf("mail: encode body: %w", err)
		}
		return buf.Bytes(), nil
	}

	mw := multipart.NewWriter(&buf)
	fmt.Fprintf(&buf, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n", mw.Boundary())
	// The text part first: a client that cannot render HTML shows it, and it is
	// the part a person reading in a terminal sees.
	for _, part := range []struct{ ctype, body string }{
		{"text/plain; charset=UTF-8", m.Text},
		{"text/html; charset=UTF-8", m.HTML},
	} {
		h := make(map[string][]string)
		h["Content-Type"] = []string{part.ctype}
		h["Content-Transfer-Encoding"] = []string{"quoted-printable"}
		pw, err := mw.CreatePart(h)
		if err != nil {
			return nil, fmt.Errorf("mail: part: %w", err)
		}
		qp := quotedprintable.NewWriter(pw)
		if _, err := qp.Write([]byte(part.body)); err != nil {
			return nil, fmt.Errorf("mail: encode part: %w", err)
		}
		if err := qp.Close(); err != nil {
			return nil, fmt.Errorf("mail: encode part: %w", err)
		}
	}
	if err := mw.Close(); err != nil {
		return nil, fmt.Errorf("mail: close multipart: %w", err)
	}
	return buf.Bytes(), nil
}

// encodeHeader makes a header value safe to send. Croatian needs this —
// "Potvrdite svoju e-poštu" has no business travelling raw — and so does every
// header, for a reason that has nothing to do with alphabets: an encoded word
// cannot contain a raw CRLF, so encoding is also what keeps a value from ending
// its own header line and starting a new one.
func encodeHeader(v string) string {
	if headerSafe(v) {
		return v
	}
	return mime.QEncoding.Encode("utf-8", v)
}

// headerSafe reports whether v can travel as it is: printable ASCII, no control
// bytes. "7-bit" and "safe" are not the same test — a CR, a LF or a bare NUL is
// ASCII too, and any of them written into a header is header injection rather
// than an encoding question. Anything this rejects gets Q-encoded, which is a
// correct answer for a diacritic and for a newline alike.
func headerSafe(v string) bool {
	for i := 0; i < len(v); i++ {
		if c := v[i]; c < 0x20 || c >= 0x7f {
			return false
		}
	}
	return true
}

// headerToken reports whether a header NAME is an RFC 5322 field name: one or
// more printable ASCII characters that are not a colon or a space. Q-encoding
// cannot rescue a bad name (there is no encoded-word form for one), so a name
// that fails this is an error rather than something to escape.
func headerToken(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c <= 0x20 || c >= 0x7f || c == ':' {
			return false
		}
	}
	return true
}

// sortedKeys returns the map's keys in a stable order (Go randomises map
// iteration, and a letter's bytes should not shuffle for no reason).
func sortedKeys(headers map[string]string) []string {
	if len(headers) == 0 {
		return nil
	}
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
