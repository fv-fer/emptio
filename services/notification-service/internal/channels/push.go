package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DefaultPushURL is Expo's push service. It is overridable (EXPO_PUSH_URL) for
// tests and for the day the app ships a development build against a proxy.
const DefaultPushURL = "https://exp.host/--/api/v2/push/send"

// Push delivers through Expo's push service, because the mobile app is Expo:
// the alternative is running FCM and APNs credentials ourselves before there is
// anything worth sending.
type Push struct {
	URL string
	// AccessToken is the optional Expo access token (EXPO_ACCESS_TOKEN); empty
	// sends without an Authorization header, which is what a public project
	// uses.
	AccessToken string
	Client      *http.Client
}

// NewPush returns the push channel.
func NewPush(url, accessToken string) *Push {
	if url == "" {
		url = DefaultPushURL
	}
	return &Push{URL: url, AccessToken: accessToken, Client: &http.Client{Timeout: 10 * time.Second}}
}

func (p *Push) Name() string { return "push" }

type expoRequest struct {
	To    string            `json:"to"`
	Title string            `json:"title"`
	Body  string            `json:"body"`
	Sound string            `json:"sound,omitempty"`
	Data  map[string]string `json:"data,omitempty"`
}

// expoResponse covers both shapes Expo answers with: an object for one message
// and an array when a batch was sent. Reading both means a change on their side
// does not look like a successful send.
type expoResponse struct {
	Data json.RawMessage `json:"data"`
}

type expoTicket struct {
	Status  string `json:"status"`
	ID      string `json:"id"`
	Message string `json:"message"`
	Details struct {
		Error string `json:"error"`
	} `json:"details"`
}

// Send delivers one push to one device token.
func (p *Push) Send(ctx context.Context, m Message) (string, error) {
	if !looksLikeExpoToken(m.To) {
		// Not a token Expo would accept: permanent, and worth saying so plainly
		// instead of retrying a string that will never work.
		return "", permanent(fmt.Errorf("invalid push token %q", truncate(m.To, 24)))
	}
	body := m.Push
	if body == "" {
		body = pushBody(m.Text)
	}
	body = truncate(body, 180)
	payload, err := json.Marshal(expoRequest{
		To:    m.To,
		Title: m.Subject,
		Body:  body,
		Sound: "default",
	})
	if err != nil {
		return "", permanent(fmt.Errorf("encode push: %w", err))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.URL, bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if p.AccessToken != "" {
		req.Header.Set("Authorization", "Bearer "+p.AccessToken)
	}
	client := p.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("expo push: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))

	if res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500 {
		return "", fmt.Errorf("expo push: http %d", res.StatusCode)
	}
	if res.StatusCode >= 400 {
		return "", permanent(fmt.Errorf("expo push: http %d: %s", res.StatusCode, truncate(string(raw), 200)))
	}

	ticket, err := firstTicket(raw)
	if err != nil {
		// A reply we cannot read is not proof of delivery.
		return "", fmt.Errorf("expo push: %w", err)
	}
	if ticket.Status == "error" {
		switch ticket.Details.Error {
		case "DeviceNotRegistered":
			return "", permanent(fmt.Errorf("%w (%s)", ErrDeadDevice, truncate(ticket.Message, 120)))
		case "MessageRateExceeded":
			return "", fmt.Errorf("expo push: rate exceeded")
		default:
			return "", permanent(fmt.Errorf("expo push: %s %s", ticket.Details.Error, truncate(ticket.Message, 120)))
		}
	}
	return ticket.ID, nil
}

// firstTicket reads the first ticket out of either response shape.
func firstTicket(raw []byte) (expoTicket, error) {
	var env expoResponse
	if err := json.Unmarshal(raw, &env); err != nil {
		return expoTicket{}, fmt.Errorf("decode response: %w", err)
	}
	if len(env.Data) == 0 {
		return expoTicket{}, fmt.Errorf("decode response: no data")
	}
	if env.Data[0] == '[' {
		var tickets []expoTicket
		if err := json.Unmarshal(env.Data, &tickets); err != nil {
			return expoTicket{}, fmt.Errorf("decode tickets: %w", err)
		}
		if len(tickets) == 0 {
			return expoTicket{}, fmt.Errorf("decode tickets: empty")
		}
		return tickets[0], nil
	}
	var ticket expoTicket
	if err := json.Unmarshal(env.Data, &ticket); err != nil {
		return expoTicket{}, fmt.Errorf("decode ticket: %w", err)
	}
	return ticket, nil
}

// looksLikeExpoToken accepts the two shapes Expo issues: the classic
// "ExponentPushToken[...]" and the newer "ExpoPushToken[...]".
func looksLikeExpoToken(tok string) bool {
	t := strings.TrimSpace(tok)
	return (strings.HasPrefix(t, "ExponentPushToken[") || strings.HasPrefix(t, "ExpoPushToken[")) &&
		strings.HasSuffix(t, "]") && len(t) > 20
}

// pushBody is the notification's second line: the letter's first non-empty
// paragraph, clipped — a notification drawer is not a letterbox.
func pushBody(text string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "--") {
			continue
		}
		return truncate(line, 160)
	}
	return ""
}

// truncate shortens s to n bytes, marking that it was cut. It never splits a
// UTF-8 rune, because the result goes into a JSON body and a log line.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// utf8Start reports whether b begins a UTF-8 sequence.
func utf8Start(b byte) bool { return b&0xC0 != 0x80 }
