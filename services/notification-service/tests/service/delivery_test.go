package service_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fv-fer/emptio/services/notification-service/internal/channels"
	"github.com/fv-fer/emptio/services/notification-service/internal/model"
	"github.com/fv-fer/emptio/services/notification-service/internal/service"
	"github.com/fv-fer/emptio/services/notification-service/internal/templates"
)

// ── fakes ────────────────────────────────────────────────────────────────────

// fakeRepo is the delivery log plus the settings tables, in memory. It exists
// so the rules under test (dedupe, prefs, the daily cap) are tested where they
// live: the repository's UNIQUE index is what makes dedupe work in production,
// and Claim reproduces exactly that.
type fakeRepo struct {
	mu         sync.Mutex
	rows       map[string]model.LogEntry // by dedupe key
	order      []string
	prefs      map[string]bool // "user|kind|channel" → enabled
	devices    []model.Device
	contacts   map[string]model.Contact
	unsubs     map[string][2]string // hash → (user, kind)
	claimErr   error
	finishErr  error
	contactErr error
}

func newRepo() *fakeRepo {
	return &fakeRepo{
		rows:     map[string]model.LogEntry{},
		prefs:    map[string]bool{},
		contacts: map[string]model.Contact{},
		unsubs:   map[string][2]string{},
	}
}

func (r *fakeRepo) Claim(_ context.Context, e model.LogEntry) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.claimErr != nil {
		return false, r.claimErr
	}
	if _, ok := r.rows[e.DedupeKey]; ok {
		return false, nil
	}
	r.rows[e.DedupeKey] = e
	r.order = append(r.order, e.DedupeKey)
	return true, nil
}

func (r *fakeRepo) Finish(_ context.Context, id, status string, attempts int, errMsg, providerID string, sentAt *time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finishErr != nil {
		return r.finishErr
	}
	for k, e := range r.rows {
		if e.ID == id {
			e.Status, e.Attempts, e.Error, e.ProviderID, e.SentAt = status, attempts, errMsg, providerID, sentAt
			r.rows[k] = e
			return nil
		}
	}
	return nil
}

func (r *fakeRepo) CountSince(_ context.Context, userID, kind, channel string, since time.Time) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, e := range r.rows {
		if e.UserID == userID && e.Kind == kind && e.Channel == channel &&
			!e.CreatedAt.Before(since) && e.Status != model.StatusSkipped {
			n++
		}
	}
	return n, nil
}

func (r *fakeRepo) Enabled(_ context.Context, userID, kind, channel string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if enabled, ok := r.prefs[userID+"|"+kind+"|"+channel]; ok {
		return enabled, nil
	}
	return true, nil
}

func (r *fakeRepo) Prefs(_ context.Context, userID string) ([]model.Pref, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []model.Pref{}
	for k, enabled := range r.prefs {
		parts := strings.Split(k, "|")
		if parts[0] != userID {
			continue
		}
		out = append(out, model.Pref{Kind: parts[1], Channel: parts[2], Enabled: enabled})
	}
	return out, nil
}

func (r *fakeRepo) SetPref(_ context.Context, userID, kind, channel string, enabled bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.prefs[userID+"|"+kind+"|"+channel] = enabled
	return nil
}

func (r *fakeRepo) Devices(_ context.Context, userID string) ([]model.Device, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []model.Device{}
	for _, d := range r.devices {
		if d.UserID == userID {
			out = append(out, d)
		}
	}
	return out, nil
}

func (r *fakeRepo) UpsertDevice(_ context.Context, d model.Device) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.devices {
		if r.devices[i].Token == d.Token {
			r.devices[i] = d
			return nil
		}
	}
	r.devices = append(r.devices, d)
	return nil
}

func (r *fakeRepo) DeleteDevice(_ context.Context, userID, token string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, d := range r.devices {
		if d.Token == token && d.UserID == userID {
			r.devices = append(r.devices[:i], r.devices[i+1:]...)
			return true, nil
		}
	}
	return false, nil
}

func (r *fakeRepo) DeleteDeadToken(_ context.Context, token string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, d := range r.devices {
		if d.Token == token {
			r.devices = append(r.devices[:i], r.devices[i+1:]...)
			return nil
		}
	}
	return nil
}

func (r *fakeRepo) CreateUnsubscribe(_ context.Context, hash, userID, kind string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.unsubs[hash] = [2]string{userID, kind}
	return nil
}

func (r *fakeRepo) UnsubscribeFor(_ context.Context, hash string) (string, string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if v, ok := r.unsubs[hash]; ok {
		return v[0], v[1], nil
	}
	return "", "", nil
}

func (r *fakeRepo) Contact(_ context.Context, userID string) (*model.Contact, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.contactErr != nil {
		return nil, r.contactErr
	}
	if c, ok := r.contacts[userID]; ok {
		return &c, nil
	}
	return nil, nil
}

func (r *fakeRepo) UpsertContact(_ context.Context, c model.Contact) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.contacts[c.UserID] = c
	return nil
}

// row returns the log entry for a dedupe key.
func (r *fakeRepo) row(t *testing.T, dedupe string) model.LogEntry {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.rows[dedupe]
	if !ok {
		t.Fatalf("no log row for dedupe key %q (have %d rows)", dedupe, len(r.rows))
	}
	return e
}

func (r *fakeRepo) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.rows)
}

// fakeChannel records what it was asked to deliver and can fail on demand.
type fakeChannel struct {
	name     string
	mu       sync.Mutex
	sent     []channels.Message
	failures int // how many more times to fail (0 = never)
	err      error
}

func (c *fakeChannel) Name() string { return c.name }

func (c *fakeChannel) Send(_ context.Context, m channels.Message) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failures > 0 {
		c.failures--
		return "", c.err
	}
	c.sent = append(c.sent, m)
	return "provider-1", nil
}

func (c *fakeChannel) messages() []channels.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]channels.Message(nil), c.sent...)
}

// harness bundles the fakes with a service built over them.
type harness struct {
	repo *fakeRepo
	mail *fakeChannel
	push *fakeChannel
	sms  channels.Channel
	svc  *service.Service
}

func newHarness(t *testing.T, cfg service.Config) *harness {
	t.Helper()
	h := &harness{
		repo: newRepo(),
		mail: &fakeChannel{name: model.ChannelEmail},
		push: &fakeChannel{name: model.ChannelPush},
		sms:  channels.NewSMS(channels.SMSConfig{}, nil),
	}
	if cfg.Brand == "" {
		cfg.Brand = "emptio"
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://emptio.test"
	}
	// A DIFFERENT origin from the site on purpose: the unsubscribe link points at
	// a page only the API serves, so a harness that left the two equal could not
	// tell a link built from the wrong one.
	if cfg.APIBaseURL == "" {
		cfg.APIBaseURL = "https://api.emptio.test"
	}
	if cfg.UnsubscribeSecret == "" {
		cfg.UnsubscribeSecret = "test-secret"
	}
	h.svc = service.New(h.repo,
		[]channels.Channel{h.mail, h.push, h.sms}, cfg,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	return h
}

// verification is a typical transactional request.
func verification(id string) model.Request {
	return model.Request{
		ID:       id,
		UserID:   "usr-1",
		Channel:  model.ChannelEmail,
		Template: string(templates.VerifyEmail),
		To:       "ana@example.com",
		Data: templates.Data{
			Name: "Ana",
			Link: "https://emptio.test/verify-email?token=" + id,
		},
		DedupeKey: "verify_email:" + id,
		CreatedAt: time.Now().UTC(),
	}
}

// ── tests ────────────────────────────────────────────────────────────────────

// TestRedeliverySendsOnce: Kafka is at-least-once. Without the dedupe row a
// consumer restart mails a second verification letter, which is the failure
// this whole design exists to prevent.
func TestRedeliverySendsOnce(t *testing.T) {
	h := newHarness(t, service.Config{})
	req := verification("tok-1")

	if err := h.svc.Process(context.Background(), req); err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := h.svc.Process(context.Background(), req); err != nil {
		t.Fatalf("second: %v", err)
	}
	if got := len(h.mail.messages()); got != 1 {
		t.Fatalf("sent %d letters, want 1", got)
	}
	if got := h.repo.count(); got != 1 {
		t.Fatalf("log rows = %d, want 1", got)
	}
	row := h.repo.row(t, req.DedupeKey)
	if row.Status != model.StatusSent || row.Attempts != 1 {
		t.Fatalf("row = %+v, want sent after one attempt", row)
	}
}

// TestAPermanentFailureIsRecordedAndNotRetried: a bad address is the same
// answer every time, so retrying it three times only delays the log row that
// says so. And it must NOT go to the DLQ: nothing about a retry will change.
func TestAPermanentFailureIsRecordedAndNotRetried(t *testing.T) {
	h := newHarness(t, service.Config{})
	h.mail.failures = 99
	h.mail.err = channels.Permanent{Err: errors.New("550 no such user")}

	if err := h.svc.Process(context.Background(), verification("tok-1")); err != nil {
		t.Fatalf("a permanent failure must not fail the consumer: %v", err)
	}
	row := h.repo.row(t, "verify_email:tok-1")
	if row.Status != model.StatusFailed || row.Attempts != 1 {
		t.Fatalf("row = %+v, want failed after 1 attempt", row)
	}
	if !strings.Contains(row.Error, "550") {
		t.Fatalf("the reason is not in the log: %q", row.Error)
	}
}

// TestATransientFailureIsRetriedAndThenParked: a network failure is worth
// retrying, and a message that still fails belongs on the DLQ where somebody
// can see it. The log row ends failed either way.
func TestATransientFailureIsRetriedAndThenParked(t *testing.T) {
	h := newHarness(t, service.Config{Attempts: 3, Backoff: time.Millisecond})
	h.mail.failures = 99
	h.mail.err = errors.New("dial tcp: connection refused")

	err := h.svc.Process(context.Background(), verification("tok-1"))
	if err == nil {
		t.Fatal("a transient failure that keeps failing must return an error so the consumer parks it")
	}
	row := h.repo.row(t, "verify_email:tok-1")
	if row.Status != model.StatusFailed || row.Attempts != 3 {
		t.Fatalf("row = %+v, want failed after 3 attempts", row)
	}
}

// TestARecoveredAttemptSendsOnce: retrying is what turns a Mailpit restart into
// a letter that arrives slightly late.
func TestARecoveredAttemptSendsOnce(t *testing.T) {
	h := newHarness(t, service.Config{Attempts: 3, Backoff: time.Millisecond})
	h.mail.failures = 1
	h.mail.err = errors.New("dial tcp: connection refused")

	if err := h.svc.Process(context.Background(), verification("tok-1")); err != nil {
		t.Fatalf("process: %v", err)
	}
	if got := len(h.mail.messages()); got != 1 {
		t.Fatalf("sent %d letters, want 1", got)
	}
	row := h.repo.row(t, "verify_email:tok-1")
	if row.Status != model.StatusSent || row.Attempts != 2 {
		t.Fatalf("row = %+v, want sent on the second attempt", row)
	}
}

// TestAnUnknownTemplateFailsWithoutSending: a template name nobody wrote is a
// bug in the producer. It is recorded, not retried, and never rendered into a
// blank letter.
func TestAnUnknownTemplateFailsWithoutSending(t *testing.T) {
	h := newHarness(t, service.Config{})
	req := verification("tok-1")
	req.Template = "nema_ovog_pisma"

	if err := h.svc.Process(context.Background(), req); err != nil {
		t.Fatalf("unknown template must not fail the consumer: %v", err)
	}
	if got := len(h.mail.messages()); got != 0 {
		t.Fatalf("sent %d letters, want none", got)
	}
	row := h.repo.row(t, req.DedupeKey)
	if row.Status != model.StatusFailed || !strings.Contains(row.Error, "unknown template") {
		t.Fatalf("row = %+v, want a failed row naming the template", row)
	}
}

// TestSmsRefusesLoudly: the sms channel exists for phone verification, which
// has no provider yet. It must not look like it worked.
func TestSmsRefusesLoudly(t *testing.T) {
	h := newHarness(t, service.Config{})
	req := verification("tok-1")
	req.Channel = model.ChannelSMS
	req.To = "+385911234567"

	if err := h.svc.Process(context.Background(), req); err != nil {
		t.Fatalf("an unconfigured channel is permanent, not a DLQ message: %v", err)
	}
	row := h.repo.row(t, req.DedupeKey)
	if row.Status != model.StatusFailed || !strings.Contains(row.Error, "not configured") {
		t.Fatalf("row = %+v, want a failed row saying nothing is configured", row)
	}
}

// TestPreferencesCannotSilenceTransactionalMail: there is no switch for a
// verification link, and a stored preference must not create one.
func TestPreferencesCannotSilenceTransactionalMail(t *testing.T) {
	h := newHarness(t, service.Config{})
	h.repo.prefs["usr-1|auth|email"] = false

	if err := h.svc.Process(context.Background(), verification("tok-1")); err != nil {
		t.Fatalf("process: %v", err)
	}
	if got := len(h.mail.messages()); got != 1 {
		t.Fatalf("sent %d letters, want 1 — transactional mail has no switch", got)
	}
}

// TestPreferencesSilenceAlerts: the alert is the first letter a person did not
// ask for one by one, so it is the first one that can be switched off.
func TestPreferencesSilenceAlerts(t *testing.T) {
	h := newHarness(t, service.Config{})
	h.repo.prefs["usr-1|search_alert|email"] = false

	req := verification("tok-1")
	req.Template = "search_alert"
	req.DedupeKey = ""

	if err := h.svc.Process(context.Background(), req); err != nil {
		t.Fatalf("process: %v", err)
	}
	if got := len(h.mail.messages()); got != 0 {
		t.Fatalf("sent %d letters, want none", got)
	}
	row := h.repo.row(t, req.ID)
	if row.Status != model.StatusSkipped || !strings.Contains(row.Error, "preferences") {
		t.Fatalf("row = %+v, want a skipped row naming preferences", row)
	}
}

// TestTheDailyCapHolds: twenty alerts a day per channel is the ceiling that
// keeps one enthusiastic saved search from owning somebody's inbox.
func TestTheDailyCapHolds(t *testing.T) {
	h := newHarness(t, service.Config{DailyCap: 2})
	for i, id := range []string{"tok-1", "tok-2"} {
		req := verification(id)
		req.Template = "search_alert"
		req.DedupeKey = ""
		if err := h.svc.Process(context.Background(), req); err != nil {
			t.Fatalf("alert %d: %v", i, err)
		}
	}
	third := verification("tok-3")
	third.Template = "search_alert"
	third.DedupeKey = ""

	if err := h.svc.Process(context.Background(), third); err != nil {
		t.Fatalf("third: %v", err)
	}
	if got := len(h.mail.messages()); got != 2 {
		t.Fatalf("sent %d letters, want 2 (the cap)", got)
	}
	row := h.repo.row(t, third.ID)
	if row.Status != model.StatusSkipped || !strings.Contains(row.Error, "daily cap") {
		t.Fatalf("row = %+v, want a skipped row naming the cap", row)
	}
}

// TestAlertsCarryOneClickUnsubscribe: an alert mail without a way out is spam
// with a friendly name, and Gmail says so too.
func TestAlertsCarryOneClickUnsubscribe(t *testing.T) {
	h := newHarness(t, service.Config{})
	req := verification("tok-1")
	req.Template = "search_alert"
	req.Data = templates.Data{Name: "Ana", SearchName: "Bicikl · Zagreb"}

	if err := h.svc.Process(context.Background(), req); err != nil {
		t.Fatalf("process: %v", err)
	}
	sent := h.mail.messages()
	if len(sent) != 1 {
		t.Fatalf("sent %d letters, want 1", len(sent))
	}
	unsub := sent[0].Headers["List-Unsubscribe"]
	if !strings.HasPrefix(unsub, "<https://api.emptio.test/api/v1/notifications/unsubscribe?token=") {
		t.Fatalf("List-Unsubscribe = %q, want the API's origin — the page it opens is served by the API, not by the site", unsub)
	}
	if got := sent[0].Headers["List-Unsubscribe-Post"]; got != "List-Unsubscribe=One-Click" {
		t.Fatalf("List-Unsubscribe-Post = %q", got)
	}
	// The link is also in the letter itself: a header is for the mail client,
	// and the person reading the HTML needs the same escape hatch.
	if !strings.Contains(sent[0].Text, unsub[1:len(unsub)-1]) {
		t.Fatal("the unsubscribe link is not in the letter body")
	}

	// Transactional letters carry neither: there is nothing to unsubscribe from.
	h2 := newHarness(t, service.Config{})
	if err := h2.svc.Process(context.Background(), verification("tok-9")); err != nil {
		t.Fatalf("process: %v", err)
	}
	if got := h2.mail.messages()[0].Headers; len(got) != 0 {
		t.Fatalf("a verification letter carries %v, want no extra headers", got)
	}
}

// TestUnsubscribeRoundTrip: the link turns the kind off, and a tampered token
// turns nothing off.
func TestUnsubscribeRoundTrip(t *testing.T) {
	h := newHarness(t, service.Config{UnsubscribeSecret: "test-secret"})
	req := verification("tok-1")
	req.Template = "search_alert"
	req.Data = templates.Data{Name: "Ana", SearchName: "Bicikl"}

	if err := h.svc.Process(context.Background(), req); err != nil {
		t.Fatalf("process: %v", err)
	}
	header := h.mail.messages()[0].Headers["List-Unsubscribe"]
	link := strings.TrimSuffix(strings.TrimPrefix(header, "<"), ">")
	token := link[strings.Index(link, "token=")+len("token="):]

	kind, ok, err := h.svc.Unsubscribe(context.Background(), token)
	if err != nil {
		t.Fatalf("unsubscribe: %v", err)
	}
	if !ok || kind != model.KindSearchAlert {
		t.Fatalf("unsubscribe = (%q, %v), want (search_alert, true)", kind, ok)
	}
	enabled, err := h.repo.Enabled(context.Background(), "usr-1", model.KindSearchAlert, model.ChannelEmail)
	if err != nil {
		t.Fatalf("enabled: %v", err)
	}
	if enabled {
		t.Fatal("the preference is still on after unsubscribing")
	}

	// A token that was never issued turns nothing off.
	if _, ok, err := h.svc.Unsubscribe(context.Background(), token+"x"); err != nil || ok {
		t.Fatalf("a tampered token was accepted (ok=%v, err=%v)", ok, err)
	}
}

// TestAnAlertBecomesOneMailAndOnePushPerDevice: the sweep publishes one event,
// and a person with two phones gets two pushes — not two letters, and not one
// push to whichever device happened to be first.
func TestAnAlertBecomesOneMailAndOnePushPerDevice(t *testing.T) {
	h := newHarness(t, service.Config{})
	h.repo.contacts["usr-1"] = model.Contact{UserID: "usr-1", Email: "ana@example.com", Name: "Ana"}
	h.repo.devices = []model.Device{
		{Token: "ExponentPushToken[aaaaaaaaaaaaaaaaaaaa]", UserID: "usr-1", Platform: "ios"},
		{Token: "ExponentPushToken[bbbbbbbbbbbbbbbbbbbb]", UserID: "usr-1", Platform: "android"},
	}
	h.repo.devices = append(h.repo.devices, model.Device{Token: "ExponentPushToken[cccccccccccccccccccc]", UserID: "usr-2", Platform: "ios"})

	alert := model.SearchAlert{
		SearchID:    "srch-1",
		UserID:      "usr-1",
		Title:       "Bicikl · Zagreb · do 300 €",
		QueryURL:    "https://emptio.test/search?q=bicikl",
		Listings:    []model.AlertListing{{ID: "lst-1", Title: "Trek Marlin 5", PriceCents: 30000, LocationName: "Zagreb"}},
		Total:       3,
		WindowStart: time.Now().UTC().Add(-5 * time.Minute),
		CreatedAt:   time.Now().UTC(),
	}
	if err := h.svc.Alert(context.Background(), alert); err != nil {
		t.Fatalf("alert: %v", err)
	}
	mail := h.mail.messages()
	if len(mail) != 1 {
		t.Fatalf("sent %d e-mails, want 1", len(mail))
	}
	if mail[0].To != "ana@example.com" {
		t.Fatalf("the letter went to %q", mail[0].To)
	}
	// The link in the letter points at the listing on the public site.
	if !strings.Contains(mail[0].Text, "https://emptio.test/listing/lst-1") {
		t.Fatalf("the letter does not link the listing:\n%s", mail[0].Text)
	}
	if !strings.Contains(mail[0].Text, "300 €") {
		t.Fatalf("the price is not in the letter:\n%s", mail[0].Text)
	}
	push := h.push.messages()
	if len(push) != 2 {
		t.Fatalf("sent %d pushes, want 2 (one per device of THIS user)", len(push))
	}
	if strings.TrimSpace(push[0].Push) == "" {
		t.Fatal("a push with an empty body buzzes a phone and says nothing")
	}

	// Delivering the same window again is one letter and two pushes, not twice
	// that: the sweep may republish after a restart.
	if err := h.svc.Alert(context.Background(), alert); err != nil {
		t.Fatalf("re-alert: %v", err)
	}
	if len(h.mail.messages()) != 1 || len(h.push.messages()) != 2 {
		t.Fatalf("the same window was delivered twice: %d mails, %d pushes",
			len(h.mail.messages()), len(h.push.messages()))
	}
}

// TestAnAlertWithoutAContactStillPushes: a pre-existing account whose
// users.updated never reached this service has no address on file. The e-mail
// cannot be sent; the phone still buzzes, and the log says what happened.
func TestAnAlertWithoutAContactStillPushes(t *testing.T) {
	h := newHarness(t, service.Config{})
	h.repo.devices = []model.Device{{Token: "ExponentPushToken[aaaaaaaaaaaaaaaaaaaa]", UserID: "usr-1", Platform: "ios"}}

	err := h.svc.Alert(context.Background(), model.SearchAlert{
		SearchID: "srch-1", UserID: "usr-1", Title: "Bicikl", CreatedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("alert: %v", err)
	}
	if got := len(h.mail.messages()); got != 0 {
		t.Fatalf("sent %d e-mails with no address on file", got)
	}
	if got := len(h.push.messages()); got != 1 {
		t.Fatalf("sent %d pushes, want 1", got)
	}
}

// TestADeadDeviceTokenIsForgotten: Expo answers DeviceNotRegistered for an
// uninstalled app. Retrying it forever is how a push list rots.
func TestADeadDeviceTokenIsForgotten(t *testing.T) {
	h := newHarness(t, service.Config{Attempts: 3, Backoff: time.Millisecond})
	h.push.failures = 99
	h.push.err = channels.Permanent{Err: channels.ErrDeadDevice}
	h.repo.devices = []model.Device{{Token: "ExponentPushToken[aaaaaaaaaaaaaaaaaaaa]", UserID: "usr-1", Platform: "ios"}}

	if err := h.svc.Alert(context.Background(), model.SearchAlert{
		SearchID: "srch-1", UserID: "usr-1", Title: "Bicikl", CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("a dead token is not a DLQ message: %v", err)
	}
	devices, err := h.repo.Devices(context.Background(), "usr-1")
	if err != nil {
		t.Fatalf("devices: %v", err)
	}
	if len(devices) != 0 {
		t.Fatalf("the dead token is still registered: %+v", devices)
	}
}

// TestNotBeforeDefersDelivery: the field is in the event, so it has to mean
// something — the consumer cannot sleep, so the wait happens in the service.
func TestNotBeforeDefersDelivery(t *testing.T) {
	h := newHarness(t, service.Config{DeferTick: 5 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.svc.Run(ctx)

	req := verification("tok-1")
	req.NotBefore = time.Now().UTC().Add(30 * time.Millisecond)
	if err := h.svc.Process(ctx, req); err != nil {
		t.Fatalf("process: %v", err)
	}
	if got := len(h.mail.messages()); got != 0 {
		t.Fatalf("sent %d letters before not_before", got)
	}
	row := h.repo.row(t, req.DedupeKey)
	if row.Status != model.StatusQueued {
		t.Fatalf("row = %+v, want queued until the deferral fires", row)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(h.mail.messages()) == 1 {
			h.svc.Stop()
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the deferred letter never went out")
}

// TestTheContactDirectoryKeepsTheAddressOnANameChange: users.updated arrives for
// profile edits too, and blanking the address would quietly stop somebody's
// alerts.
func TestTheContactDirectoryKeepsTheAddressOnANameChange(t *testing.T) {
	h := newHarness(t, service.Config{})
	ctx := context.Background()
	if err := h.svc.Contact(ctx, model.Contact{UserID: "usr-1", Email: "ana@example.com", Name: "Ana"}); err != nil {
		t.Fatalf("contact: %v", err)
	}
	if err := h.svc.Contact(ctx, model.Contact{UserID: "usr-1", Email: "", Name: "Ana Horvat"}); err != nil {
		t.Fatalf("contact: %v", err)
	}
	c, err := h.repo.Contact(ctx, "usr-1")
	if err != nil || c == nil {
		t.Fatalf("contact = %v, %v", c, err)
	}
	if c.Email != "ana@example.com" {
		t.Fatalf("the address was cleared: %+v", c)
	}
	if c.Name != "Ana Horvat" {
		t.Fatalf("the name was not updated: %+v", c)
	}
}
