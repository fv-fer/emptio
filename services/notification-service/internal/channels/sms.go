package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// DefaultSMSTimeout is how long a gateway gets before the attempt counts as a
// transient failure worth retrying.
const DefaultSMSTimeout = 5 * time.Second

// SMSConfig is where the gateway is and who we are to it. An empty URL means
// the channel is not configured at all (see NewSMS).
type SMSConfig struct {
	// URL is the gateway's send endpoint (SMS_URL). Empty turns the channel
	// into Unconfigured, which refuses loudly rather than dropping messages.
	URL string
	// Token is sent as "Authorization: Bearer …" when it is set (SMS_TOKEN).
	Token string
	// From is the sender: an alphanumeric sender ID ("emptio") or a number the
	// provider allocated (SMS_FROM). Most providers cap an alphanumeric ID at
	// 11 characters.
	From string
	// Timeout bounds one send attempt (SMS_TIMEOUT_MS, default 5s).
	Timeout time.Duration
}

// SMSSender is the provider seam: one method, so a test (or a provider with a
// different wire format) is a small type rather than a second channel.
//
// SMS is a Channel; this is the thing underneath it. The split matters because
// the HTTP shape below is the one this platform speaks, not the one every
// vendor speaks — Twilio's form encoding with Basic auth and Infobip's nested
// JSON each need an adapter here, and nothing else in the platform changes.
type SMSSender interface {
	Send(ctx context.Context, to, body string) (providerID string, err error)
}

// SMS delivers a short message: the channel phone verification uses, and the
// one to use for "your listing sold" once anybody wants that by text.
//
// It speaks one small HTTP contract, which is what most self-hosted bridges and
// European aggregators implement (and what the development simulator in
// bin/smsdev, @relay-works/sms-dev, implements exactly):
//
//	POST {SMS_URL}       Authorization: Bearer {SMS_TOKEN}
//	{"to":"+385911234567","from":"emptio","body":"…"}
//	→ 2xx {"id":"…"}     (the id is optional; it is recorded when present)
//
// The dev simulator is not a special case in this code: it is a gateway whose
// URL happens to be localhost, which is the point — the path a code takes in
// development is the path it takes in production.
type SMS struct {
	sender SMSSender
	logger *slog.Logger
}

// NewSMS builds the channel from its configuration. An empty URL (or a nil
// logger, which only happens in a test) yields the Unconfigured channel: an SMS
// that silently does nothing is worse than one that says "not configured".
func NewSMS(cfg SMSConfig, logger *slog.Logger) Channel {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if cfg.URL == "" {
		return Unconfigured{Kind: "sms"}
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultSMSTimeout
	}
	return &SMS{
		sender: &httpSender{
			url:    cfg.URL,
			token:  cfg.Token,
			from:   cfg.From,
			client: &http.Client{Timeout: cfg.Timeout},
			logger: logger,
		},
		logger: logger,
	}
}

// NewSMSWithSender is the seam tests use, and the one a deployment with a
// vendor SDK would use.
func NewSMSWithSender(sender SMSSender, logger *slog.Logger) *SMS {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &SMS{sender: sender, logger: logger}
}

func (s *SMS) Name() string { return "sms" }

// Send delivers one message. Subject and HTML are ignored on purpose: a text
// message has one body, and the letter's text part is it.
func (s *SMS) Send(ctx context.Context, m Message) (string, error) {
	if strings.TrimSpace(m.To) == "" {
		return "", permanent(fmt.Errorf("sms: no recipient"))
	}
	body := strings.TrimSpace(m.Text)
	if body == "" {
		return "", permanent(fmt.Errorf("sms: empty body for %s", m.To))
	}
	// The number is the credential for a verification code: it ends up in the
	// delivery log, and the code itself never does (see the service's logging).
	providerID, err := s.sender.Send(ctx, m.To, body)
	if err != nil {
		return "", err
	}
	return providerID, nil
}

// httpSender posts one message to a gateway.
type httpSender struct {
	url    string
	token  string
	from   string
	client *http.Client
	logger *slog.Logger
}

func (h *httpSender) Send(ctx context.Context, to, body string) (string, error) {
	payload, err := json.Marshal(map[string]string{"to": to, "from": h.from, "body": body})
	if err != nil {
		return "", fmt.Errorf("sms: encode: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.url, bytes.NewReader(payload))
	if err != nil {
		return "", permanent(fmt.Errorf("sms: request: %w", err))
	}
	req.Header.Set("Content-Type", "application/json")
	if h.token != "" {
		req.Header.Set("Authorization", "Bearer "+h.token)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		// Unreachable, refused, timed out: all worth retrying, because none of
		// them says anything about the message.
		return "", fmt.Errorf("sms: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		err := fmt.Errorf("sms: gateway answered %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
		switch resp.StatusCode {
		case http.StatusRequestTimeout, http.StatusTooManyRequests:
			// 408 and 429 are the two 4xx that mean "later", not "never".
			return "", err
		}
		if resp.StatusCode >= 400 && resp.StatusCode < 500 {
			// A bad number, a rejected sender ID, a wrong token: retrying sends
			// the same message to the same refusal three times.
			return "", permanent(err)
		}
		return "", err
	}
	var out struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &out)
	segments, encoding := segments(body)
	// Worth a log line because it is worth money: a two-segment message is two
	// messages on the bill.
	h.logger.Info("sms accepted by gateway", "to", to, "provider_id", out.ID,
		"segments", segments, "encoding", encoding)
	return out.ID, nil
}

// segments is how many SMS one body costs, and in which alphabet it will travel.
//
// GSM-7 fits 160 characters in a single message (153 each once there is more
// than one, because the concatenation header takes space). Any character
// outside it — every Croatian diacritic, and the € sign — switches the ENTIRE
// message to UCS-2, where a segment holds 70 (67 when concatenated). The count
// is reported so that a copy change which doubles the bill is visible in the log
// rather than only on the invoice.
func segments(body string) (int, string) {
	encoding := "gsm-7"
	limit, joined := 160, 153
	for _, r := range body {
		if r > 127 {
			encoding, limit, joined = "ucs-2", 70, 67
			break
		}
	}
	n := len([]rune(body))
	if n <= limit {
		return 1, encoding
	}
	return (n + joined - 1) / joined, encoding
}
