package channels_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fv-fer/emptio/services/notification-service/internal/channels"
)

// The sms channel's contract is small enough to test whole: one POST, one
// bearer token, one JSON body, and a status code that decides whether the
// message is worth retrying. These tests pin that contract against a real HTTP
// server rather than a fake, because the thing most likely to break is the
// request itself — a header name, a field name, a status classification.
//
// The development simulator (bin/smsdev) speaks exactly this contract, so what
// is asserted here is what happens in development too.

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func newChannel(t *testing.T, cfg channels.SMSConfig, logger *slog.Logger) channels.Channel {
	t.Helper()
	return channels.NewSMS(cfg, logger)
}

// TestTheGatewayGetsTheContractItExpects: the request is the integration.
func TestTheGatewayGetsTheContractItExpects(t *testing.T) {
	var got struct {
		method, path, ctype, auth string
		body                      map[string]string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.method, got.path = r.Method, r.URL.Path
		got.ctype, got.auth = r.Header.Get("Content-Type"), r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got.body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_abc123","status":"queued"}`))
	}))
	defer srv.Close()

	ch := newChannel(t, channels.SMSConfig{
		URL: srv.URL + "/v1/messages", Token: "secret-token", From: "emptio", Timeout: time.Second,
	}, discard())

	id, err := ch.Send(context.Background(), channels.Message{
		To: "+385911234567", Text: "emptio: kod za potvrdu broja je 483920",
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if id != "msg_abc123" {
		t.Fatalf("provider id = %q, want the gateway's id", id)
	}
	if got.method != http.MethodPost || got.path != "/v1/messages" {
		t.Fatalf("%s %s, want POST /v1/messages", got.method, got.path)
	}
	if got.ctype != "application/json" {
		t.Fatalf("Content-Type = %q", got.ctype)
	}
	if got.auth != "Bearer secret-token" {
		t.Fatalf("Authorization = %q, want the bearer token", got.auth)
	}
	if got.body["to"] != "+385911234567" || got.body["from"] != "emptio" {
		t.Fatalf("to/from = %+v", got.body)
	}
	if !strings.Contains(got.body["body"], "483920") {
		t.Fatalf("the body did not travel: %+v", got.body)
	}
}

// TestNoTokenMeansNoAuthorizationHeader: a self-hosted bridge on a private
// network has no token, and an empty "Bearer " is a header some gateways
// reject.
func TestNoTokenMeansNoAuthorizationHeader(t *testing.T) {
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	ch := newChannel(t, channels.SMSConfig{URL: srv.URL, From: "emptio", Timeout: time.Second}, discard())
	if _, err := ch.Send(context.Background(), channels.Message{To: "+385911234567", Text: "kod 1"}); err != nil {
		t.Fatalf("send: %v", err)
	}
	if auth != "" {
		t.Fatalf("Authorization = %q, want no header at all", auth)
	}
}

// TestARefusalIsPermanentAndAServerErrorIsNot: the classification decides
// whether the platform tries the same thing three times. A rejected number will
// be rejected identically on the second attempt; a gateway having a bad minute
// will not.
func TestARefusalIsPermanentAndAServerErrorIsNot(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		permanent bool
	}{
		{"a rejected number", http.StatusBadRequest, true},
		{"a wrong token", http.StatusUnauthorized, true},
		{"an unknown sender id", http.StatusForbidden, true},
		{"that number is not a number", http.StatusUnprocessableEntity, true},
		{"too many requests", http.StatusTooManyRequests, false},
		{"a slow gateway", http.StatusRequestTimeout, false},
		{"the gateway is down", http.StatusInternalServerError, false},
		{"the gateway is overloaded", http.StatusServiceUnavailable, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(`{"message":"nope"}`))
			}))
			defer srv.Close()

			ch := newChannel(t, channels.SMSConfig{URL: srv.URL, From: "emptio", Timeout: time.Second}, discard())
			_, err := ch.Send(context.Background(), channels.Message{To: "+385911234567", Text: "kod 1"})
			if err == nil {
				t.Fatalf("a %d response must be an error", c.status)
			}
			if got := channels.IsPermanent(err); got != c.permanent {
				t.Fatalf("IsPermanent = %v, want %v (err: %v)", got, c.permanent, err)
			}
			if !strings.Contains(err.Error(), "nope") {
				t.Fatalf("the gateway's own words belong in the log: %v", err)
			}
		})
	}
}

// TestAnUnreachableGatewayIsTransient: the message is fine; the network is not.
func TestAnUnreachableGatewayIsTransient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close() // nothing is listening any more

	ch := newChannel(t, channels.SMSConfig{URL: url, From: "emptio", Timeout: time.Second}, discard())
	_, err := ch.Send(context.Background(), channels.Message{To: "+385911234567", Text: "kod 1"})
	if err == nil {
		t.Fatal("send to a closed port must fail")
	}
	if channels.IsPermanent(err) {
		t.Fatalf("an unreachable gateway is worth retrying: %v", err)
	}
}

// TestAnUnconfiguredChannelRefusesLoudly: SMS_URL empty is the default, and it
// has to look like a refusal rather than a delivery.
func TestAnUnconfiguredChannelRefusesLoudly(t *testing.T) {
	ch := channels.NewSMS(channels.SMSConfig{}, discard())
	if ch.Name() != "sms" {
		t.Fatalf("Name() = %q, want sms — the channel still has to be registered", ch.Name())
	}
	_, err := ch.Send(context.Background(), channels.Message{To: "+385911234567", Text: "kod 1"})
	if !errors.Is(err, channels.ErrNotConfigured) {
		t.Fatalf("err = %v, want ErrNotConfigured", err)
	}
	if !channels.IsPermanent(err) {
		t.Fatal("retrying an unconfigured channel three times helps nobody")
	}
}

// TestAnEmptyRecipientOrBodyIsRefusedBeforeTheNetwork: a request the gateway
// would reject anyway should not cost a round trip.
func TestAnEmptyRecipientOrBodyIsRefusedBeforeTheNetwork(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer srv.Close()
	ch := newChannel(t, channels.SMSConfig{URL: srv.URL, From: "emptio", Timeout: time.Second}, discard())

	for _, m := range []channels.Message{{To: "  ", Text: "kod 1"}, {To: "+385911234567", Text: " "}} {
		_, err := ch.Send(context.Background(), m)
		if err == nil || !channels.IsPermanent(err) {
			t.Fatalf("message %+v: err = %v, want a permanent refusal", m, err)
		}
	}
	if called {
		t.Fatal("a message that cannot be sent must not reach the gateway")
	}
}

// TestTheLogSaysWhatTheMessageCosts: one Croatian diacritic switches the whole
// message from GSM-7 (160 characters per segment) to UCS-2 (70), and a
// two-segment message is two messages on the bill. The count is logged so a
// copy change that doubles the cost is visible immediately.
func TestTheLogSaysWhatTheMessageCosts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":"msg_1"}`))
	}))
	defer srv.Close()

	cases := []struct {
		name string
		body string
		want string
	}{
		{"a short ascii code", "emptio: kod za potvrdu broja je 483920", "segments=1 encoding=gsm-7"},
		{"a diacritic", "emptio: kod je 483920, provjerite e-poštu", "encoding=ucs-2"},
		{"a long ascii body", strings.Repeat("a", 200), "segments=2 encoding=gsm-7"},
		{"a long body with a diacritic", strings.Repeat("č", 80), "segments=2 encoding=ucs-2"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out bytes.Buffer
			ch := newChannel(t, channels.SMSConfig{URL: srv.URL, From: "emptio", Timeout: time.Second},
				slog.New(slog.NewTextHandler(&out, nil)))
			if _, err := ch.Send(context.Background(), channels.Message{To: "+385911234567", Text: c.body}); err != nil {
				t.Fatalf("send: %v", err)
			}
			if !strings.Contains(out.String(), c.want) {
				t.Fatalf("log = %q, want it to contain %q", out.String(), c.want)
			}
		})
	}
}
