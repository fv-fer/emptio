// Package health provides liveness/readiness handlers and a Prometheus-text
// Go runtime metrics endpoint.
package health

import (
	"fmt"
	"net/http"
	"runtime"
)

func Handler(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

func ReadyHandler(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ready"))
}

// MetricsHandler exports a small set of Go runtime metrics in Prometheus text
// format (no client library dependency).
func MetricsHandler(w http.ResponseWriter, _ *http.Request) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	fmt.Fprintf(w, "# HELP go_goroutines Number of goroutines\n# TYPE go_goroutines gauge\ngo_goroutines %d\n", runtime.NumGoroutine())
	fmt.Fprintf(w, "# HELP go_mem_alloc_bytes Bytes allocated and still in use\n# TYPE go_mem_alloc_bytes gauge\ngo_mem_alloc_bytes %d\n", m.Alloc)
	fmt.Fprintf(w, "# HELP go_mem_heap_inuse_bytes Bytes in heap in use\n# TYPE go_mem_heap_inuse_bytes gauge\ngo_mem_heap_inuse_bytes %d\n", m.HeapInuse)
	fmt.Fprintf(w, "# HELP go_gc_cpu_fraction Fraction of CPU used by GC\n# TYPE go_gc_cpu_fraction gauge\ngo_gc_cpu_fraction %g\n", m.GCCPUFraction)
	fmt.Fprintf(w, "# HELP go_mem_stack_inuse_bytes Bytes in stack in use\n# TYPE go_mem_stack_inuse_bytes gauge\ngo_mem_stack_inuse_bytes %d\n", m.StackInuse)
}
