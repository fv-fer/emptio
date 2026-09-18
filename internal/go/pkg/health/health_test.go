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

// TestLabelledCountersGaugesAndHistograms: these three types are the contract
// the Grafana panels read, so their exact text format is pinned here. A metric
// that stops being exported is a panel that silently goes blank.
func TestLabelledCountersGaugesAndHistograms(t *testing.T) {
	// Registered at package scope in a real service; here the names are ones no
	// other test uses, because the registry is process-wide and permanent.
	vector := sharedhealth.NewCounterVec("emptio_test_calls_total", "Calls by outcome.", "outcome")
	gauge := sharedhealth.NewGauge("emptio_test_up", "1 when up.")
	hist := sharedhealth.NewHistogram("emptio_test_seconds", "How long.", []float64{0.5, 1})

	vector.Add("ok", 2)
	vector.Add("timeout", 1)
	// A second increment must add to the same label, not replace it.
	vector.Add("ok", 3)
	gauge.Set(1)
	hist.Observe(0.25)
	hist.Observe(2)

	body := renderMetrics(t)
	for _, want := range []string{
		`emptio_test_calls_total{outcome="ok"} 5`,
		`emptio_test_calls_total{outcome="timeout"} 1`,
		"# TYPE emptio_test_calls_total counter",
		"emptio_test_up 1",
		"# TYPE emptio_test_up gauge",
		`emptio_test_seconds_bucket{le="0.5"} 1`,
		`emptio_test_seconds_bucket{le="1"} 1`,
		`emptio_test_seconds_bucket{le="+Inf"} 2`,
		"emptio_test_seconds_sum 2.25",
		"emptio_test_seconds_count 2",
		"# TYPE emptio_test_seconds histogram",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics are missing %q:\n%s", want, body)
		}
	}

	// A label with no samples must not be invented, and an empty family must
	// not be exported at all: `metric{} 0` lines make a panel look like it has
	// data when it has none.
	if vector.Value("error") != 0 {
		t.Fatalf("an unrecorded label = %d, want 0", vector.Value("error"))
	}
	empty := sharedhealth.NewCounterVec("emptio_test_empty_total", "Never incremented.", "kind")
	if strings.Contains(renderMetrics(t), "emptio_test_empty_total{") {
		t.Fatal("an empty counter family was exported")
	}
	_ = empty
}

// TestGaugeGoesDown: a gauge is the only one of the three that may decrease,
// which is what makes it right for a health probe.
func TestGaugeGoesDown(t *testing.T) {
	g := sharedhealth.NewGauge("emptio_test_probe", "1 when the probe answers.")
	g.Set(1)
	if !strings.Contains(renderMetrics(t), "emptio_test_probe 1") {
		t.Fatal("the gauge did not go up")
	}
	g.Set(0)
	if !strings.Contains(renderMetrics(t), "emptio_test_probe 0") {
		t.Fatal("the gauge did not go down — a gauge that only counts up is a counter")
	}
}

// renderMetrics runs the handler and returns its body.
func renderMetrics(t *testing.T) string {
	t.Helper()
	rec := httptest.NewRecorder()
	sharedhealth.MetricsHandler(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return rec.Body.String()
}
