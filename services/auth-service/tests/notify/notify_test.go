package notify_test

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	sharedmail "github.com/fv-fer/emptio/internal/pkg/mail"
	"github.com/fv-fer/emptio/services/auth-service/internal/notify"
)

// The wiring, as opposed to the wording: which link each letter carries, that
// the brand is filled in without every caller remembering to, and that a
// deployment with no transport fails loudly instead of quietly dropping mail.

type capture struct{ sent []sharedmail.Message }

func (c *capture) Send(_ context.Context, m sharedmail.Message) error {
	c.sent = append(c.sent, m)
	return nil
}

func newNotifier(s notify.Sender) *notify.Notifier {
	return notify.New(s, "emptio", "https://emptio.test", slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestEachLetterCarriesItsOwnLink(t *testing.T) {
	c := &capture{}
	n := newNotifier(c)
	ctx := context.Background()

	if err := n.VerifyEmail(ctx, "ana@example.com", "Ana", "tok-verify"); err != nil {
		t.Fatalf("verify: %v", err)
	}
	if err := n.ResetPassword(ctx, "ana@example.com", "Ana", "tok-reset"); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if err := n.ChangeEmail(ctx, "nova@example.com", "Ana", "tok-change"); err != nil {
		t.Fatalf("change: %v", err)
	}
	if err := n.WrongProvider(ctx, "ana@example.com", "Ana", "Google"); err != nil {
		t.Fatalf("wrong provider: %v", err)
	}

	if len(c.sent) != 4 {
		t.Fatalf("sent %d letters, want 4", len(c.sent))
	}
	for i, m := range c.sent {
		if m.To == "" || strings.TrimSpace(m.Subject) == "" || m.Text == "" || m.HTML == "" {
			t.Fatalf("letter %d is incomplete: to=%q subject=%q text=%d html=%d bytes",
				i, m.To, m.Subject, len(m.Text), len(m.HTML))
		}
		// send() fills the brand, so no letter can be signed by nobody.
		if !strings.Contains(m.Text, "emptio") {
			t.Fatalf("letter %d is not signed:\n%s", i, m.Text)
		}
	}

	if !strings.Contains(c.sent[0].Text, "https://emptio.test/verify-email?token=tok-verify") {
		t.Fatalf("the verification letter lost its link:\n%s", c.sent[0].Text)
	}
	if !strings.Contains(c.sent[1].Text, "https://emptio.test/reset-password?token=tok-reset") {
		t.Fatalf("the reset letter lost its link:\n%s", c.sent[1].Text)
	}
	// The address change goes to the NEW address, names it, and its link is the
	// verify page with the marker the web app reads.
	if c.sent[2].To != "nova@example.com" {
		t.Fatalf("the change letter went to %q, want the new address", c.sent[2].To)
	}
	if !strings.Contains(c.sent[2].Text, "nova@example.com") {
		t.Fatalf("the change letter does not name the address:\n%s", c.sent[2].Text)
	}
	if !strings.Contains(c.sent[2].Text, "token=tok-change&change=1") {
		t.Fatalf("the change link is missing its marker:\n%s", c.sent[2].Text)
	}
}

func TestNoTransportFailsInsteadOfPretending(t *testing.T) {
	n := newNotifier(nil)
	if err := n.VerifyEmail(context.Background(), "ana@example.com", "Ana", "tok"); err == nil {
		t.Fatal("a notifier without a transport must return an error, not report success")
	}
}
