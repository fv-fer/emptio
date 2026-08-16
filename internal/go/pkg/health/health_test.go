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

func TestMetricsHandlerEmitsRequestCounters(t *testing.T) {
	sharedhealth.RecordRequest("svc-a", "GET", 200)
	sharedhealth.RecordRequest("svc-a", "GET", 200)
	sharedhealth.RecordRequest("svc-a", "POST", 500)
	sharedhealth.RecordRequest("svc-b", "GET", 404)

	rr := httptest.NewRecorder()
	sharedhealth.MetricsHandler(rr, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := rr.Body.String()

	if !strings.Contains(body, `emptio_http_requests_total{service="svc-a",method="GET",status="200"} 2`) {
		t.Errorf("missing svc-a GET 200 counter: %s", body)
	}
	if !strings.Contains(body, `emptio_http_requests_total{service="svc-a",method="POST",status="500"} 1`) {
		t.Errorf("missing svc-a POST 500 counter: %s", body)
	}
	if !strings.Contains(body, `emptio_http_requests_total{service="svc-b",method="GET",status="404"} 1`) {
		t.Errorf("missing svc-b GET 404 counter: %s", body)
	}
}
