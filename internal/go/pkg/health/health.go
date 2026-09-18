// Package health provides liveness/readiness handlers and a Prometheus-text
// metrics endpoint: Go runtime gauges plus per-service HTTP request counters
// (recorded by the middleware.Metrics wrapper).
package health

import (
	"fmt"
	"math"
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

// Counter is a named monotonic counter registered in the shared text-format
// registry, so a service can expose domain metrics (e.g. how many listings the
// sweeper expired) next to the Go runtime and HTTP ones without pulling in a
// metrics client library. Register counters at package scope — a Counter is
// registered exactly once per process and every sample is exported on /metrics.
type Counter struct {
	name string
	help string
	v    atomic.Int64
}

var (
	countersMu  sync.Mutex
	counters    []*Counter
	counterVecs []*CounterVec
	gauges      []*Gauge
	histograms  []*Histogram
)

// NewCounter registers a counter under a Prometheus-style name (prefix it with
// the service, e.g. "emptio_listings_expired_total") and returns the handle.
func NewCounter(name, help string) *Counter {
	c := &Counter{name: name, help: help}
	countersMu.Lock()
	counters = append(counters, c)
	countersMu.Unlock()
	return c
}

// Add increments the counter by n (n < 0 is ignored: these counters are
// monotonic, which is what makes "the value stopped moving" a usable signal).
func (c *Counter) Add(n int64) {
	if n <= 0 {
		return
	}
	c.v.Add(n)
}

// Value is the counter's current value.
func (c *Counter) Value() int64 { return c.v.Load() }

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
	seen := requestsSeen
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
	if seen {
		fmt.Fprintf(w, "# HELP emptio_http_requests_total HTTP requests by service, method and status code\n# TYPE emptio_http_requests_total counter\n")
		for _, k := range keys {
			fmt.Fprintf(w, "emptio_http_requests_total{service=%q,method=%q,status=%q} %d\n", k.service, k.method, k.status, requests[k].Load())
		}
	}
	requestsMu.Unlock()

	writeCounters(w)
}

// writeCounters exports every registered domain counter, sorted by name so the
// output is stable between scrapes.
func writeCounters(w http.ResponseWriter) {
	countersMu.Lock()
	cs := append([]*Counter{}, counters...)
	vecs := append([]*CounterVec{}, counterVecs...)
	gs := append([]*Gauge{}, gauges...)
	hs := append([]*Histogram{}, histograms...)
	countersMu.Unlock()

	sort.Slice(cs, func(i, j int) bool { return cs[i].name < cs[j].name })
	for _, c := range cs {
		fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s counter\n%s %d\n", c.name, c.help, c.name, c.name, c.v.Load())
	}
	sort.Slice(vecs, func(i, j int) bool { return vecs[i].name < vecs[j].name })
	for _, c := range vecs {
		c.write(w)
	}
	sort.Slice(gs, func(i, j int) bool { return gs[i].name < gs[j].name })
	for _, g := range gs {
		g.write(w)
	}
	sort.Slice(hs, func(i, j int) bool { return hs[i].name < hs[j].name })
	for _, h := range hs {
		h.write(w)
	}
}

// ── labelled counters, gauges and histograms ────────────────────────────────
//
// The plain Counter above is enough for "how many did we expire"; a metric that
// answers "how many, split by where it came from" needs a label, and one that
// answers "how slow" needs a distribution. Both are here rather than in a
// metrics client library, because the text format is already the contract this
// repository's dashboards read and a dependency for three types would be the
// tail wagging the dog.

// CounterVec is a family of counters distinguished by ONE label (the only
// shape any service here needs). Register it at package scope.
type CounterVec struct {
	name  string
	help  string
	label string

	mu sync.Mutex
	v  map[string]*atomic.Int64
}

// NewCounterVec registers a labelled family, e.g.
// NewCounterVec("trust_vision_calls_total", "…", "outcome").
func NewCounterVec(name, help, label string) *CounterVec {
	c := &CounterVec{name: name, help: help, label: label, v: map[string]*atomic.Int64{}}
	countersMu.Lock()
	counterVecs = append(counterVecs, c)
	countersMu.Unlock()
	return c
}

// Add increments the counter for one label value (n < 0 is ignored, as above).
func (c *CounterVec) Add(labelValue string, n int64) {
	if c == nil || n <= 0 {
		return
	}
	c.mu.Lock()
	v, ok := c.v[labelValue]
	if !ok {
		v = &atomic.Int64{}
		c.v[labelValue] = v
	}
	c.mu.Unlock()
	v.Add(n)
}

// Value is one label's current value (0 when it has never been incremented).
func (c *CounterVec) Value(labelValue string) int64 {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if v, ok := c.v[labelValue]; ok {
		return v.Load()
	}
	return 0
}

func (c *CounterVec) write(w http.ResponseWriter) {
	c.mu.Lock()
	labels := make([]string, 0, len(c.v))
	for k := range c.v {
		labels = append(labels, k)
	}
	c.mu.Unlock()
	if len(labels) == 0 {
		return
	}
	sort.Strings(labels)
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s counter\n", c.name, c.help, c.name)
	for _, l := range labels {
		fmt.Fprintf(w, "%s{%s=%q} %d\n", c.name, c.label, l, c.Value(l))
	}
}

// Gauge is a value that goes up and down (a health probe's answer, a queue
// depth). Atomic float64 through math.Float64bits, so no lock on the hot path.
type Gauge struct {
	name string
	help string
	v    atomic.Uint64
}

// NewGauge registers a gauge.
func NewGauge(name, help string) *Gauge {
	g := &Gauge{name: name, help: help}
	countersMu.Lock()
	gauges = append(gauges, g)
	countersMu.Unlock()
	return g
}

// Set stores the gauge's value.
func (g *Gauge) Set(v float64) {
	if g == nil {
		return
	}
	g.v.Store(math.Float64bits(v))
}

// Value is the gauge's current value.
func (g *Gauge) Value() float64 {
	if g == nil {
		return 0
	}
	return math.Float64frombits(g.v.Load())
}

func (g *Gauge) write(w http.ResponseWriter) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s gauge\n%s %g\n", g.name, g.help, g.name, g.name, g.Value())
}

// Histogram is a fixed-bucket histogram: the shape Grafana's
// histogram_quantile() reads, which is what turns "vision latency" into a p95
// on a panel.
type Histogram struct {
	name   string
	help   string
	bounds []float64
	counts []*atomic.Int64
	sum    atomic.Uint64 // float64 bits
	count  atomic.Int64
}

// NewHistogram registers a histogram with the given upper bounds (seconds).
func NewHistogram(name, help string, bounds []float64) *Histogram {
	sorted := append([]float64{}, bounds...)
	sort.Float64s(sorted)
	h := &Histogram{name: name, help: help, bounds: sorted}
	h.counts = make([]*atomic.Int64, len(sorted))
	for i := range h.counts {
		h.counts[i] = &atomic.Int64{}
	}
	countersMu.Lock()
	histograms = append(histograms, h)
	countersMu.Unlock()
	return h
}

// Observe records one measurement.
func (h *Histogram) Observe(v float64) {
	if h == nil {
		return
	}
	for i, b := range h.bounds {
		if v <= b {
			h.counts[i].Add(1)
		}
	}
	h.count.Add(1)
	for {
		old := h.sum.Load()
		next := math.Float64bits(math.Float64frombits(old) + v)
		if h.sum.CompareAndSwap(old, next) {
			break
		}
	}
}

// Count is how many observations were recorded.
func (h *Histogram) Count() int64 {
	if h == nil {
		return 0
	}
	return h.count.Load()
}

func (h *Histogram) write(w http.ResponseWriter) {
	if h.Count() == 0 {
		return
	}
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s histogram\n", h.name, h.help, h.name)
	for i, b := range h.bounds {
		fmt.Fprintf(w, "%s_bucket{le=%q} %d\n", h.name, strconv.FormatFloat(b, 'g', -1, 64), h.counts[i].Load())
	}
	fmt.Fprintf(w, "%s_bucket{le=\"+Inf\"} %d\n", h.name, h.Count())
	fmt.Fprintf(w, "%s_sum %g\n", h.name, math.Float64frombits(h.sum.Load()))
	fmt.Fprintf(w, "%s_count %d\n", h.name, h.Count())
}
