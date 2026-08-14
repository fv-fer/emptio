package health_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sharedhealth "github.com/fv-fer/emptio/internal/pkg/health"
)

func TestHandler(t *testing.T) {
	rr := httptest.NewRecorder()
	sharedhealth.Handler(rr, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
	}
	if rr.Body.String() != "ok" {
		t.Fatalf("body = %q, want %q", rr.Body.String(), "ok")
	}
}

func TestReadyHandler(t *testing.T) {
	rr := httptest.NewRecorder()
	sharedhealth.ReadyHandler(rr, httptest.NewRequest(http.MethodGet, "/ready", nil))

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
	}
	if rr.Body.String() != "ready" {
		t.Fatalf("body = %q, want %q", rr.Body.String(), "ready")
	}
}

func TestMetricsHandler(t *testing.T) {
	rr := httptest.NewRecorder()
	sharedhealth.MetricsHandler(rr, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
	}
	if ct := rr.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("Content-Type = %q, want text/plain", ct)
	}
	for _, want := range []string{
		"# HELP go_goroutines",
		"go_goroutines ",
		"# HELP go_mem_alloc_bytes",
		"go_mem_alloc_bytes ",
		"# HELP go_mem_heap_inuse_bytes",
		"go_mem_heap_inuse_bytes ",
		"# HELP go_gc_cpu_fraction",
		"go_gc_cpu_fraction ",
		"# HELP go_mem_stack_inuse_bytes",
		"go_mem_stack_inuse_bytes ",
	} {
		if !strings.Contains(rr.Body.String(), want) {
			t.Errorf("metrics body missing %q", want)
		}
	}
}
