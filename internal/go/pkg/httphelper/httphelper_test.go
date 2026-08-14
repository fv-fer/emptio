package httphelper_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sharedhttphelper "github.com/fv-fer/emptio/internal/pkg/httphelper"
)

func TestErrorJSON(t *testing.T) {
	rr := httptest.NewRecorder()
	sharedhttphelper.ErrorJSON(rr, "not_found", "nope", http.StatusNotFound)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusNotFound)
	}
	if ct := rr.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	var body map[string]string
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("body not json: %v (%s)", err, rr.Body.String())
	}
	if body["code"] != "not_found" || body["message"] != "nope" {
		t.Fatalf("body = %v", body)
	}
}

func TestEncodeJSON(t *testing.T) {
	rr := httptest.NewRecorder()
	payload := map[string]any{"id": "x", "n": 3}
	if err := sharedhttphelper.EncodeJSON(rr, payload); err != nil {
		t.Fatalf("EncodeJSON: %v", err)
	}
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
	}
	if ct := rr.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	var got map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("body not json: %v", err)
	}
	if got["id"] != "x" || got["n"] != float64(3) {
		t.Fatalf("body = %v", got)
	}
}

func TestEncodeJSONStatus(t *testing.T) {
	rr := httptest.NewRecorder()
	if err := sharedhttphelper.EncodeJSONStatus(rr, map[string]any{"ok": true}, http.StatusCreated); err != nil {
		t.Fatalf("EncodeJSONStatus: %v", err)
	}
	if rr.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusCreated)
	}
	if !strings.Contains(rr.Body.String(), `"ok":true`) {
		t.Fatalf("body = %s", rr.Body.String())
	}
}

func TestMethodNotAllowed(t *testing.T) {
	rr := httptest.NewRecorder()
	sharedhttphelper.MethodNotAllowed(rr, "GET", "POST")

	if rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusMethodNotAllowed)
	}
	if allow := rr.Header().Get("Allow"); allow != "GET, POST" {
		t.Fatalf("Allow = %q, want %q", allow, "GET, POST")
	}
	var body map[string]string
	_ = json.Unmarshal(rr.Body.Bytes(), &body)
	if body["code"] != "method_not_allowed" {
		t.Fatalf("body = %v", body)
	}
}

func TestAllowedMethods(t *testing.T) {
	var called bool
	h := sharedhttphelper.AllowedMethods(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	}), "GET", "POST")

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/", nil))
	if !called || rr.Code != http.StatusNoContent {
		t.Fatalf("allowed method: called=%v status=%d", called, rr.Code)
	}

	called = false
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodDelete, "/", nil))
	if called {
		t.Fatal("handler called for disallowed method")
	}
	if rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("disallowed status = %d, want %d", rr.Code, http.StatusMethodNotAllowed)
	}
	if allow := rr.Header().Get("Allow"); allow != "GET, POST" {
		t.Fatalf("Allow = %q, want %q", allow, "GET, POST")
	}
}

func TestPathSegment(t *testing.T) {
	cases := []struct {
		path, prefix string
		want         string
	}{
		{"/api/v1/listings/abc123", "/api/v1/listings/", "abc123"},
		{"/api/v1/listings/abc123/more", "/api/v1/listings/", "abc123"},
		{"/api/v1/listings/", "/api/v1/listings/", ""},
		{"/api/v1/other", "/api/v1/listings/", ""},
		{"", "/api/v1/listings/", ""},
	}
	for _, c := range cases {
		if got := sharedhttphelper.PathSegment(c.path, c.prefix); got != c.want {
			t.Errorf("PathSegment(%q, %q) = %q, want %q", c.path, c.prefix, got, c.want)
		}
	}
}

func TestParseTime(t *testing.T) {
	got, err := sharedhttphelper.ParseTime("2026-08-14T10:00:00Z")
	if err != nil {
		t.Fatalf("ParseTime valid: %v", err)
	}
	if want := time.Date(2026, 8, 14, 10, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("ParseTime = %v, want %v", got, want)
	}

	if _, err := sharedhttphelper.ParseTime("not-a-time"); err == nil {
		t.Fatal("ParseTime invalid: want error")
	}
}

func TestParseInt(t *testing.T) {
	cases := []struct {
		in   string
		want int64
	}{
		{"42", 42},
		{"-7", -7},
		{"", 0},
		{"abc", 0},
		{"12.5", 0},
	}
	for _, c := range cases {
		if got := sharedhttphelper.ParseInt(c.in); got != c.want {
			t.Errorf("ParseInt(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestParseFloat(t *testing.T) {
	cases := []struct {
		in   string
		want float64
	}{
		{"1.5", 1.5},
		{"-2", -2},
		{"", 0},
		{"abc", 0},
	}
	for _, c := range cases {
		if got := sharedhttphelper.ParseFloat(c.in); got != c.want {
			t.Errorf("ParseFloat(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}
