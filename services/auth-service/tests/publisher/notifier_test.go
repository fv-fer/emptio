package publisher_test

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	"github.com/fv-fer/emptio/services/auth-service/internal/publisher"
)

// The wiring, as opposed to the wording: which link each letter carries, which
// template it names, that the brand travels with it, and that the dedupe key
// cannot contain the token itself.
//
// The letters' copy is no longer this service's business — it lives in
// services/notification-service/internal/templates — so these tests stop at the
// request, and decode it with the schema the consumer will use, which is also
// what catches a payload builder that forgot to name a field (Avro fills the
// schema default silently, and the consumer then sees the default).

func newNotifier(w *fakeWriter) *publisher.Notifier {
	return publisher.NewNotifier(
		publisher.NewWithWriter(w), "emptio", "https://emptio.test",
		slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// request decodes the n-th published notification request.
func request(t *testing.T, w *fakeWriter, n int) map[string]interface{} {
	t.Helper()
	if len(w.messages) <= n {
		t.Fatalf("published %d messages, want at least %d", len(w.messages), n+1)
	}
	msg := w.messages[n]
	if msg.Topic != "notifications.requested" {
		t.Fatalf("topic = %q, want notifications.requested", msg.Topic)
	}
	raw, err := sharedavro.DecodeKafka(sharedavro.NotificationRequestedEventSchema(), msg.Value)
	if err != nil {
		t.Fatalf("decode request: %v", err)
	}
	return raw
}

func TestEachLetterCarriesItsOwnTemplateAndLink(t *testing.T) {
	w := &fakeWriter{}
	n := newNotifier(w)
	ctx := context.Background()

	if err := n.VerifyEmail(ctx, "usr-1", "ana@example.com", "Ana", "tok-verify"); err != nil {
		t.Fatalf("verify: %v", err)
	}
	if err := n.ResetPassword(ctx, "usr-1", "ana@example.com", "Ana", "tok-reset"); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if err := n.ChangeEmail(ctx, "usr-1", "nova@example.com", "Ana", "tok-change"); err != nil {
		t.Fatalf("change: %v", err)
	}
	if err := n.WrongProvider(ctx, "usr-1", "ana@example.com", "Ana", "Google"); err != nil {
		t.Fatalf("wrong provider: %v", err)
	}
	if len(w.messages) != 4 {
		t.Fatalf("published %d requests, want 4", len(w.messages))
	}

	verify := request(t, w, 0)
	if got := sharedavro.GetString(verify, "template"); got != "verify_email" {
		t.Errorf("template = %q, want verify_email", got)
	}
	if got := sharedavro.GetString(verify, "channel"); got != "email" {
		t.Errorf("channel = %q, want email", got)
	}
	if got := sharedavro.GetString(verify, "to"); got != "ana@example.com" {
		t.Errorf("to = %q", got)
	}
	if got := sharedavro.GetString(verify, "user_id"); got != "usr-1" {
		t.Errorf("user_id = %q, want usr-1", got)
	}
	data := sharedavro.GetStringMap(verify, "data")
	if data["link"] != "https://emptio.test/verify-email?token=tok-verify" {
		t.Errorf("link = %q", data["link"])
	}
	if data["name"] != "Ana" {
		t.Errorf("name = %q", data["name"])
	}
	// The brand travels with the request so the letter keeps saying what this
	// deployment says.
	if data["brand"] != "emptio" {
		t.Errorf("brand = %q, want emptio", data["brand"])
	}
	if sharedavro.GetInt64(verify, "created_at") == 0 {
		t.Error("created_at must be set: the delivery log orders by it")
	}

	reset := sharedavro.GetStringMap(request(t, w, 1), "data")
	if reset["link"] != "https://emptio.test/reset-password?token=tok-reset" {
		t.Errorf("reset link = %q", reset["link"])
	}

	// The address change goes to the NEW address, names it, and its link is the
	// verify page with the marker the web app reads.
	change := request(t, w, 2)
	if got := sharedavro.GetString(change, "to"); got != "nova@example.com" {
		t.Errorf("change to = %q, want the new address", got)
	}
	changeData := sharedavro.GetStringMap(change, "data")
	if changeData["email"] != "nova@example.com" {
		t.Errorf("the change letter must name the new address, got %q", changeData["email"])
	}
	if !strings.Contains(changeData["link"], "token=tok-change&change=1") {
		t.Errorf("the change link is missing its marker: %q", changeData["link"])
	}

	wrong := request(t, w, 3)
	if got := sharedavro.GetString(wrong, "template"); got != "wrong_provider" {
		t.Errorf("template = %q, want wrong_provider", got)
	}
	if got := sharedavro.GetStringMap(wrong, "data")["provider"]; got != "Google" {
		t.Errorf("provider = %q, want Google", got)
	}
}

// TestDedupeKeyIsTheTokensHashNotTheToken: the key ends up in a database column.
// A verification link is a bearer secret, and the plaintext of one has no
// business being there — while the hash still makes a redelivered event
// harmless, which is the whole point.
func TestDedupeKeyIsTheTokensHashNotTheToken(t *testing.T) {
	w := &fakeWriter{}
	if err := newNotifier(w).VerifyEmail(context.Background(), "usr-1", "ana@example.com", "Ana", "tok-verify"); err != nil {
		t.Fatalf("verify: %v", err)
	}
	key := sharedavro.GetString(request(t, w, 0), "dedupe_key")
	if key == "" {
		t.Fatal("a verification request without a dedupe key can mail twice")
	}
	if strings.Contains(key, "tok-verify") {
		t.Fatalf("the dedupe key contains the token: %q", key)
	}
	if !strings.HasPrefix(key, "verify_email:") {
		t.Fatalf("dedupe key = %q, want the template as its prefix", key)
	}

	// The same token twice produces the same key; a different token does not.
	w2 := &fakeWriter{}
	n := newNotifier(w2)
	if err := n.VerifyEmail(context.Background(), "usr-1", "ana@example.com", "Ana", "tok-verify"); err != nil {
		t.Fatalf("verify: %v", err)
	}
	if err := n.VerifyEmail(context.Background(), "usr-1", "ana@example.com", "Ana", "tok-other"); err != nil {
		t.Fatalf("verify: %v", err)
	}
	first := sharedavro.GetString(request(t, w2, 0), "dedupe_key")
	second := sharedavro.GetString(request(t, w2, 1), "dedupe_key")
	if first != key {
		t.Errorf("the same token produced two keys: %q and %q", key, first)
	}
	if first == second {
		t.Error("a fresh token must produce a fresh key, or the second letter is suppressed")
	}
}

// TestNoPublisherFailsInsteadOfPretending: a service that cannot publish must
// say so, not report a letter that nobody will ever send.
func TestNoPublisherFailsInsteadOfPretending(t *testing.T) {
	n := publisher.NewNotifier(nil, "emptio", "https://emptio.test",
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := n.VerifyEmail(context.Background(), "usr-1", "ana@example.com", "Ana", "tok"); err == nil {
		t.Fatal("a notifier without a publisher must return an error, not report success")
	}
}

// TestThePhoneCodeTravelsAsAnSMSWithNoDedupeKey is the wiring for a code rather
// than a link, and the difference that matters: the letters carry the token's
// hash as their dedupe key, which is unique per letter, while a six-digit code
// repeats across people by design. A key built from the code would make the
// second person's code look like a redelivery of the first and silently drop the
// message — so this one carries no key at all, and the consumer falls back to
// the request id (which still makes a redelivered EVENT harmless).
func TestThePhoneCodeTravelsAsAnSMSWithNoDedupeKey(t *testing.T) {
	w := &fakeWriter{}
	n := newNotifier(w)

	if err := n.VerifyPhone(context.Background(), "usr-1", "+385912345678", "Ana", "483920"); err != nil {
		t.Fatalf("verify phone: %v", err)
	}
	if len(w.messages) != 1 {
		t.Fatalf("published %d requests, want 1", len(w.messages))
	}

	req := request(t, w, 0)
	if got := sharedavro.GetString(req, "channel"); got != "sms" {
		t.Errorf("channel = %q, want sms", got)
	}
	if got := sharedavro.GetString(req, "template"); got != "verify_phone" {
		t.Errorf("template = %q, want verify_phone", got)
	}
	if got := sharedavro.GetString(req, "to"); got != "+385912345678" {
		t.Errorf("to = %q, want the number being verified", got)
	}
	if got := sharedavro.GetString(req, "dedupe_key"); got != "" {
		t.Errorf("dedupe_key = %q — a key built from the code would drop the next person's SMS", got)
	}
	data, _ := req["data"].(map[string]interface{})
	if data["code"] != "483920" {
		t.Errorf("data[code] = %v, want the code the service minted", data["code"])
	}
	if data["brand"] != "emptio" {
		t.Errorf("data[brand] = %v, want the deployment's name", data["brand"])
	}
	// The code must not be recoverable from the key either: the payload builder
	// names every field, and the key is the request id, not the secret.
	if got := sharedavro.GetString(req, "id"); got == "" {
		t.Error("the request needs an id: it is the fallback dedupe key")
	}
}
