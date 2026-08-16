// Package health provides liveness/readiness handlers and a Prometheus-text
// metrics endpoint: Go runtime gauges plus per-service HTTP request counters
// (recorded by the middleware.Metrics wrapper).
package health

import (
	"fmt"
	"net/http"
	"runtime"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
)

func Handler(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

func ReadyHandler(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ready"))
}

// requestKey identifies one counter: service + method + status code.
type requestKey struct {
	service string
	method  string
	status  string
}

var (
	requestsMu   sync.Mutex
	requests     = map[requestKey]*atomic.Int64{}
	requestsSeen bool // distinguishes "no requests yet" from an empty map
)

// RecordRequest increments the HTTP request counter for the given service,
// method and status code. Called by middleware.Metrics.
func RecordRequest(service, method string, status int) {
	key := requestKey{service: service, method: method, status: strconv.Itoa(status)}
	requestsMu.Lock()
	defer requestsMu.Unlock()
	requestsSeen = true
	c, ok := requests[key]
	if !ok {
		c = &atomic.Int64{}
		requests[key] = c
	}
	c.Add(1)
}

// MetricsHandler exports Go runtime metrics and HTTP request counters in
// Prometheus text format (no client library dependency).
func MetricsHandler(w http.ResponseWriter, _ *http.Request) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	fmt.Fprintf(w, "# HELP go_goroutines Number of goroutines\n# TYPE go_goroutines gauge\ngo_goroutines %d\n", runtime.NumGoroutine())
	fmt.Fprintf(w, "# HELP go_mem_alloc_bytes Bytes allocated and still in use\n# TYPE go_mem_alloc_bytes gauge\ngo_mem_alloc_bytes %d\n", m.Alloc)
	fmt.Fprintf(w, "# HELP go_mem_heap_inuse_bytes Bytes in heap in use\n# TYPE go_mem_heap_inuse_bytes gauge\ngo_mem_heap_inuse_bytes %d\n", m.HeapInuse)
	fmt.Fprintf(w, "# HELP go_gc_cpu_fraction Fraction of CPU used by GC\n# TYPE go_gc_cpu_fraction gauge\ngo_gc_cpu_fraction %g\n", m.GCCPUFraction)
	fmt.Fprintf(w, "# HELP go_mem_stack_inuse_bytes Bytes in stack in use\n# TYPE go_mem_stack_inuse_bytes gauge\ngo_mem_stack_inuse_bytes %d\n", m.StackInuse)

	requestsMu.Lock()
	defer requestsMu.Unlock()
	if !requestsSeen {
		return
	}
	keys := make([]requestKey, 0, len(requests))
	for k := range requests {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].service != keys[j].service {
			return keys[i].service < keys[j].service
		}
		if keys[i].method != keys[j].method {
			return keys[i].method < keys[j].method
		}
		return keys[i].status < keys[j].status
	})
	fmt.Fprintf(w, "# HELP emptio_http_requests_total HTTP requests by service, method and status code\n# TYPE emptio_http_requests_total counter\n")
	for _, k := range keys {
		fmt.Fprintf(w, "emptio_http_requests_total{service=%q,method=%q,status=%q} %d\n", k.service, k.method, k.status, requests[k].Load())
	}
}
