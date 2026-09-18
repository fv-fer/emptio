# emptio overview dashboard

One dashboard for the whole platform: service health + HTTP traffic + Go runtime.

## Prerequisites

- Prometheus + Grafana containers running: `docker compose up -d` (see `docker/monitoring.yml`).
- Every service exposes `/metrics` (auto-registered by `serverutil.Run`) with:
  - `emptio_http_requests_total{service,method,status}` — HTTP request counter (recorded by the shared `middleware.Metrics` wrapper).
  - `go_goroutines`, `go_mem_*` — Go runtime gauges from `health.MetricsHandler`.

## Panels

| Panel | Type | Query | Purpose |
|---|---|---|---|
| Services Up | stat | `count(up{job!="prometheus"} == 1)` | All 7 service targets scraped (red <6, yellow 6, green 7) |
| Request Rate (5m) | stat | `sum(rate(emptio_http_requests_total[5m]))` | Total request throughput |
| Error Rate (5m) | stat | `sum(rate(emptio_http_requests_total{status=~"5.."}[5m]))` | 5xx rate — red above 0.01/s |
| Total Requests | stat | `sum(emptio_http_requests_total)` | Cumulative request count |
| Request Rate by Service | timeseries | `sum by (service)(rate(emptio_http_requests_total[5m]))` | Per-service throughput |
| Error Rate by Service | timeseries | `sum by (service)(rate(emptio_http_requests_total{status=~"5.."}[5m]))` | Which service is failing |
| Goroutines by Service | timeseries | `sum by (job)(go_goroutines)` | Goroutine count per service |
| Heap In Use by Service | timeseries | `sum by (job)(go_mem_heap_inuse_bytes)` | Memory usage per service |
| Vision model up | stat | `trust_vision_up` | 1 = the model PC answers `/healthz`. Read it together with the next panel: OFF and DOWN both look like "no suggestions" |
| Vision configured | stat | `trust_vision_configured` | 1 = `VISION_URL` is set. 0 means the feature is off and the title heuristic answers |
| Suggestion acceptance (1h) | stat | `increase(trust_category_suggestions_accepted_total[1h]) / increase(trust_category_suggestions_total[1h])` | The share of suggestions a seller KEPT — the only honest measure of whether the model helps |
| Suggestions by source | timeseries | `sum by (source)(rate(trust_category_suggestions_total[5m]))` | heuristic (title keywords) vs vision (the photograph) |
| Accepted by source | timeseries | `sum by (source)(rate(trust_category_suggestions_accepted_total[5m]))` | Which suggester people actually keep |
| Vision latency p50/p95 | timeseries | `histogram_quantile(0.5\|0.95, sum by (le)(rate(trust_vision_latency_seconds_bucket[5m])))` | The model's latency; a slow machine shows here before suggestions time out |
| Vision calls by outcome | timeseries | `sum by (outcome)(rate(trust_vision_calls_total[5m]))` | ok / timeout / error / low_confidence / no_answer / unknown_category / cached — anything else means the heuristic answered |

## When to look

- A service shows DOWN in Services Up → the container is dead or not scrapping (`docker compose ps`, check `docker compose logs <svc>`).
- Error Rate by Service spikes → read the failing service's logs; the gateway will show 5xx for upstream failures, so correlate gateway errors with the upstream's own error rate.
- Heap In Use grows monotonically → memory leak candidate; compare against goroutines (leaked goroutines often accompany leaked heap).

## Notes

- `job` labels come from the prometheus scrape config (compose service names); `service` labels come from `middleware.Metrics` (serverutil `ServiceName`). They match by convention.
- **The vision panels are only meaningful with `VISION_URL` set** (see `vision/README.md`). With the feature off, `trust_vision_configured` is 0, `trust_vision_up` is 0, and every suggestion is a heuristic one — which is exactly what the first two panels are there to make obvious.
- No alert rules, no Kafka/Postgres exporters — deliberately skipped per plan T7.1 (YAGNI; add `kafka-exporter` later if consumer lag needs tracking).
