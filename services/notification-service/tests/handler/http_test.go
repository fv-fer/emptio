package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	"github.com/fv-fer/emptio/services/notification-service/internal/handler"
	"github.com/fv-fer/emptio/services/notification-service/internal/model"
	"github.com/fv-fer/emptio/services/notification-service/internal/templates"
)

// fakeService records what the handler asked for.
type fakeService struct {
	requests  []model.Request
	prefs     []model.Pref
	setPrefs  []model.Pref
	devices   []model.Device
	removed   []string
	removeOK  bool
	unsubKind string
	unsubOK   bool
	err       error
}

func (f *fakeService) Process(_ context.Context, r model.Request) error {
	if f.err != nil {
		return f.err
	}
	f.requests = append(f.requests, r)
	return nil
}

func (f *fakeService) Prefs(_ context.Context, _ string) ([]model.Pref, error) {
	// The real repository returns what was stored, so the fake does too: a
	// handler that returned a stale list would go unnoticed otherwise.
	return append(append([]model.Pref{}, f.prefs...), f.setPrefs...), f.err
}

func (f *fakeService) SetPref(_ context.Context, _, kind, channel string, enabled bool) error {
	if f.err != nil {
		return f.err
	}
	f.setPrefs = append(f.setPrefs, model.Pref{Kind: kind, Channel: channel, Enabled: enabled})
	return nil
}

func (f *fakeService) Devices(_ context.Context, _ string) ([]model.Device, error) {
	return f.devices, f.err
}

func (f *fakeService) RegisterDevice(_ context.Context, _, token, platform string) error {
	if f.err != nil {
		return f.err
	}
	f.devices = append(f.devices, model.Device{Token: token, Platform: platform})
	return nil
}

func (f *fakeService) RemoveDevice(_ context.Context, _, token string) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	f.removed = append(f.removed, token)
	return f.removeOK, nil
}

func (f *fakeService) Unsubscribe(_ context.Context, token string) (string, bool, error) {
	if f.err != nil {
		return "", false, f.err
	}
	f.removed = append(f.removed, token)
	return f.unsubKind, f.unsubOK, nil
}

// authed wraps a request with the user the gateway would have authenticated.
func authed(r *http.Request, userID string) *http.Request {
	return sharedauth.WithUserID(r, userID)
}

func TestInternalNotifyAcceptsARequest(t *testing.T) {
	svc := &fakeService{}
	h := handler.New(svc, handler.Meta{Brand: "emptio", SiteURL: "https://emptio.test"})

	body := `{"user_id":"usr-1","template":"verify_email","to":"ana@example.com",
	          "data":{"name":"Ana","link":"https://emptio.test/v?token=t"},"dedupe_key":"k1"}`
	rec := httptest.NewRecorder()
	h.InternalNotify(rec, httptest.NewRequest(http.MethodPost, "/internal/notify", strings.NewReader(body)))

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202: %s", rec.Code, rec.Body.String())
	}
	if len(svc.requests) != 1 {
		t.Fatalf("processed %d requests, want 1", len(svc.requests))
	}
	got := svc.requests[0]
	if got.Template != "verify_email" || got.To != "ana@example.com" || got.DedupeKey != "k1" {
		t.Fatalf("request = %+v", got)
	}
	// The escape hatch defaults to e-mail and maps the string data onto the
	// letter's fields, exactly as the event consumer does.
	if got.Channel != model.ChannelEmail {
		t.Fatalf("channel = %q, want email", got.Channel)
	}
	if got.Data.Name != "Ana" || got.Data.Link != "https://emptio.test/v?token=t" {
		t.Fatalf("data = %+v", got.Data)
	}
}

func TestInternalNotifyRejectsAnUnknownTemplate(t *testing.T) {
	svc := &fakeService{}
	h := handler.New(svc, handler.Meta{Brand: "emptio", SiteURL: "https://emptio.test"})

	rec := httptest.NewRecorder()
	h.InternalNotify(rec, httptest.NewRequest(http.MethodPost, "/internal/notify",
		strings.NewReader(`{"to":"ana@example.com","template":"nema_ovog_pisma"}`)))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if len(svc.requests) != 0 {
		t.Fatal("a template that does not exist reached the service")
	}
}

func TestUnsubscribePageAnswersBothWays(t *testing.T) {
	svc := &fakeService{unsubKind: model.KindSearchAlert, unsubOK: true}
	h := handler.New(svc, handler.Meta{Brand: "emptio", SiteURL: "https://emptio.test"})

	rec := httptest.NewRecorder()
	h.Unsubscribe(rec, httptest.NewRequest(http.MethodGet, "/api/v1/notifications/unsubscribe?token=abc", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("content type = %q, want an HTML page (the reader clicked a link in their inbox)", ct)
	}
	if !strings.Contains(rec.Body.String(), "isključene") {
		t.Fatalf("the page does not confirm the unsubscribe:\n%s", rec.Body.String())
	}
	// The page is served by the API, so the link back to the app is absolute: a
	// relative "/account" would resolve against the API's origin and 404.
	if !strings.Contains(rec.Body.String(), `href="https://emptio.test/account"`) {
		t.Fatalf("the page does not link back to the site:\n%s", rec.Body.String())
	}

	// A token that was never issued says so, and does not pretend.
	svc.unsubOK = false
	rec = httptest.NewRecorder()
	h.Unsubscribe(rec, httptest.NewRequest(http.MethodGet, "/api/v1/notifications/unsubscribe?token=bogus", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for an unknown token", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "nije važeća") {
		t.Fatalf("the page does not explain itself:\n%s", rec.Body.String())
	}

	// A missing token is not a crash either.
	rec = httptest.NewRecorder()
	h.Unsubscribe(rec, httptest.NewRequest(http.MethodGet, "/api/v1/notifications/unsubscribe", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for a missing token", rec.Code)
	}
}

func TestSetPrefsRefusesToSilenceTransactionalMail(t *testing.T) {
	svc := &fakeService{}
	h := handler.New(svc, handler.Meta{Brand: "emptio", SiteURL: "https://emptio.test"})

	rec := httptest.NewRecorder()
	req := authed(httptest.NewRequest(http.MethodPut, "/api/v1/me/notification-prefs",
		strings.NewReader(`{"kind":"auth","channel":"email","enabled":false}`)), "usr-1")
	h.SetPrefs(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if len(svc.setPrefs) != 0 {
		t.Fatal("a transactional letter was silenced")
	}
}

func TestSetPrefsStoresAChoiceAndReturnsTheList(t *testing.T) {
	svc := &fakeService{}
	h := handler.New(svc, handler.Meta{Brand: "emptio", SiteURL: "https://emptio.test"})

	rec := httptest.NewRecorder()
	req := authed(httptest.NewRequest(http.MethodPut, "/api/v1/me/notification-prefs",
		strings.NewReader(`{"kind":"search_alert","channel":"email","enabled":false}`)), "usr-1")
	h.SetPrefs(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if len(svc.setPrefs) != 1 || svc.setPrefs[0].Enabled {
		t.Fatalf("stored %+v, want one disabled search_alert pref", svc.setPrefs)
	}
	var body struct {
		Prefs []model.Pref `json:"prefs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(body.Prefs) != 1 {
		t.Fatalf("response = %s", rec.Body.String())
	}

	// An unknown kind or channel is refused rather than stored.
	for _, bad := range []string{
		`{"kind":"newsletter","channel":"email","enabled":true}`,
		`{"kind":"search_alert","channel":"carrier_pigeon","enabled":true}`,
		`{"kind":"search_alert","channel":"email"}`,
	} {
		rec = httptest.NewRecorder()
		h.SetPrefs(rec, authed(httptest.NewRequest(http.MethodPut, "/api/v1/me/notification-prefs", strings.NewReader(bad)), "usr-1"))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s → status %d, want 400", bad, rec.Code)
		}
	}
}

func TestPersonalEndpointsRequireAUser(t *testing.T) {
	svc := &fakeService{}
	h := handler.New(svc, handler.Meta{Brand: "emptio", SiteURL: "https://emptio.test"})

	cases := []struct {
		name string
		call func(w http.ResponseWriter, r *http.Request)
		req  *http.Request
	}{
		{"prefs", h.Prefs, httptest.NewRequest(http.MethodGet, "/api/v1/me/notification-prefs", nil)},
		{"set-prefs", h.SetPrefs, httptest.NewRequest(http.MethodPut, "/api/v1/me/notification-prefs", strings.NewReader(`{"kind":"search_alert","channel":"email","enabled":true}`))},
		{"devices", h.Devices, httptest.NewRequest(http.MethodGet, "/api/v1/me/devices", nil)},
		{"register", h.RegisterDevice, httptest.NewRequest(http.MethodPost, "/api/v1/me/devices", strings.NewReader(`{"token":"ExponentPushToken[aaaaaaaaaaaaaaaaaaaa]","platform":"ios"}`))},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c.call(rec, c.req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", rec.Code)
			}
		})
	}
}

func TestRegisterDeviceValidatesItsInput(t *testing.T) {
	svc := &fakeService{}
	h := handler.New(svc, handler.Meta{Brand: "emptio", SiteURL: "https://emptio.test"})

	rec := httptest.NewRecorder()
	h.RegisterDevice(rec, authed(httptest.NewRequest(http.MethodPost, "/api/v1/me/devices",
		strings.NewReader(`{"token":"ExponentPushToken[aaaaaaaaaaaaaaaaaaaa]","platform":"ios"}`)), "usr-1"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	if len(svc.devices) != 1 || svc.devices[0].Platform != "ios" {
		t.Fatalf("registered %+v", svc.devices)
	}

	for _, bad := range []string{
		`{"token":"","platform":"ios"}`,
		`{"token":"ExponentPushToken[x]","platform":"windows"}`,
		`{"token":"ExponentPushToken[aaaaaaaaaaaaaaaaaaaa]"}`,
	} {
		rec = httptest.NewRecorder()
		h.RegisterDevice(rec, authed(httptest.NewRequest(http.MethodPost, "/api/v1/me/devices", strings.NewReader(bad)), "usr-1"))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s → status %d, want 400", bad, rec.Code)
		}
	}
}

func TestRemoveDeviceTellsTheTruthAboutUnknownTokens(t *testing.T) {
	svc := &fakeService{removeOK: true}
	h := handler.New(svc, handler.Meta{Brand: "emptio", SiteURL: "https://emptio.test"})

	rec := httptest.NewRecorder()
	req := authed(httptest.NewRequest(http.MethodDelete, "/api/v1/me/devices/tok-1", nil), "usr-1")
	req.SetPathValue("token", "tok-1")
	h.RemoveDevice(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}

	svc.removeOK = false
	rec = httptest.NewRecorder()
	req = authed(httptest.NewRequest(http.MethodDelete, "/api/v1/me/devices/tok-2", nil), "usr-1")
	req.SetPathValue("token", "tok-2")
	h.RemoveDevice(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 for a token this account does not have", rec.Code)
	}
}

// TestTheEscapeHatchRendersThroughTheRealTemplates: the internal endpoint is
// the one place a caller names a template directly, so its validation is what
// keeps a typo out of the delivery log.
func TestTheEscapeHatchRendersThroughTheRealTemplates(t *testing.T) {
	if !templates.Has(templates.VerifyEmail) || !templates.Has(templates.SearchAlert) {
		t.Fatal("the hand-written purposes must exist; the endpoint validates against them")
	}
	svc := &fakeService{}
	h := handler.New(svc, handler.Meta{Brand: "emptio", SiteURL: "https://emptio.test"})
	rec := httptest.NewRecorder()
	h.InternalNotify(rec, httptest.NewRequest(http.MethodPost, "/internal/notify",
		strings.NewReader(`{"to":"ana@example.com","template":"search_alert","not_before":4102444800}`)))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202: %s", rec.Code, rec.Body.String())
	}
	if got := svc.requests[0].NotBefore.Unix(); got != 4102444800 {
		t.Fatalf("not_before = %d, want 4102444800", got)
	}
}
