package channels

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"strings"

	sharedmail "github.com/fv-fer/emptio/internal/pkg/mail"
)

// Email delivers over SMTP (pkg/mail), which is the transport the platform
// already had. The channel adds the two things a service needs from it: a
// recipient check that happens BEFORE a letter is built, and error
// classification, because "550 no such user" is not retried and "421 try again
// later" is.
type Email struct {
	Sender sharedmail.Sender
}

// NewEmail returns the e-mail channel.
func NewEmail(s sharedmail.Sender) *Email { return &Email{Sender: s} }

func (e *Email) Name() string { return "email" }

// Send delivers one letter. A recipient the parser rejects is permanent: it is
// the same answer every time, and retrying it three times only delays the log
// row that says so.
func (e *Email) Send(ctx context.Context, m Message) (string, error) {
	if _, err := mail.ParseAddress(m.To); err != nil {
		return "", permanent(fmt.Errorf("invalid recipient %q: %w", m.To, err))
	}
	if e.Sender == nil {
		return "", permanent(fmt.Errorf("%w: email (no MAIL_HOST)", ErrNotConfigured))
	}
	if err := e.Sender.Send(ctx, sharedmail.Message{
		To:      m.To,
		Subject: m.Subject,
		Text:    m.Text,
		HTML:    m.HTML,
		Headers: m.Headers,
	}); err != nil {
		// A refused or malformed address is the server's final answer; a
		// connect failure is not.
		if isPermanentSMTP(err) {
			return "", permanent(err)
		}
		return "", err
	}
	return "", nil
}

// isPermanentSMTP separates "the server said no" from "we could not ask".
// net/smtp reports a server reply as a plain error whose text starts with the
// reply code, so a 5yz is read from the message; anything that failed before a
// reply (dial, handshake, timeout) is transient and worth retrying.
func isPermanentSMTP(err error) bool {
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return false
	}
	msg := err.Error()
	for _, prefix := range []string{
		"mail: no MAIL_HOST",
		"mail: invalid recipient",
		"mail: no recipient",
	} {
		if strings.Contains(msg, prefix) {
			return true
		}
	}
	return permanentReply(msg)
}

// permanentReply reports whether the text contains a 5yz SMTP reply code at the
// start of a word (": 550 5.1.1 ..." or "550 ..."), which RFC 5321 defines as a
// permanent failure.
func permanentReply(msg string) bool {
	for i := 0; i+3 <= len(msg); i++ {
		if i > 0 && msg[i-1] != ' ' && msg[i-1] != ':' {
			continue
		}
		if msg[i] == '5' && isDigit(msg[i+1]) && isDigit(msg[i+2]) {
			return true
		}
	}
	return false
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
