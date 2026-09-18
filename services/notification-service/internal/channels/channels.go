// Package channels delivers a rendered letter: e-mail over SMTP, push through
// Expo, SMS not yet.
//
// A channel's only job is transport. It does not decide whether something
// should be sent (that is the service's rules), and it does not know what a
// template is — it receives text and an address and reports what happened.
package channels

import (
	"context"
	"errors"
	"fmt"
)

// Message is one delivery.
type Message struct {
	// To is the address, the device token, or the phone number.
	To string
	// Subject is the e-mail subject and the push notification's title.
	Subject string
	// Text is the plain-text body; for a push it is the body (first paragraph).
	Text string
	// HTML is the optional rich body. Empty for anything that is not e-mail.
	HTML string
	// Push is the one-line version for a notification drawer (the letter's
	// push.txt). Empty means "use the first line of Text".
	Push string
	// Headers are extra e-mail headers (List-Unsubscribe and its one-click
	// companion). Ignored by channels that have no headers.
	Headers map[string]string
}

// Channel delivers messages of one kind.
type Channel interface {
	// Send delivers one message. It returns the provider's id when there is
	// one, and an error classified as permanent or transient.
	Send(ctx context.Context, m Message) (providerID string, err error)
	// Name is email|push|sms.
	Name() string
}

// ErrNotConfigured is returned by a channel that exists but has no provider
// behind it. It is permanent: retrying will not conjure an SMS gateway.
var ErrNotConfigured = errors.New("channel not configured")

// ErrDeadDevice marks a push token the provider says no longer exists. The
// service deletes the token instead of retrying it forever.
var ErrDeadDevice = errors.New("device token is no longer registered")

// Permanent wraps an error a retry cannot fix (a malformed address, a rejected
// recipient, a 4xx from a provider that means "no"). The service records the
// failure and does not try again.
type Permanent struct{ Err error }

func (p Permanent) Error() string { return p.Err.Error() }
func (p Permanent) Unwrap() error { return p.Err }

// permanent marks err as permanent.
func permanent(err error) error {
	if err == nil {
		return nil
	}
	return Permanent{Err: err}
}

// IsPermanent reports whether an error should not be retried.
func IsPermanent(err error) bool {
	var p Permanent
	return errors.As(err, &p)
}

// Unconfigured is the channel returned when a provider is missing. It exists so
// that a deployment without SMS still has an sms channel that refuses loudly,
// rather than a nil the caller has to remember to check.
type Unconfigured struct{ Kind string }

func (u Unconfigured) Name() string { return u.Kind }
func (u Unconfigured) Send(_ context.Context, m Message) (string, error) {
	return "", permanent(fmt.Errorf("%w: %s not configured (to %s)", ErrNotConfigured, u.Kind, m.To))
}
