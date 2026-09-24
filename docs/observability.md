# Observability

What the platform tells you about itself, and what it stays silent about.

Read this with [docs/architecture.md](architecture.md) open: the process shape it
describes — `serverutil.Run` — is what decides which probes and which metrics
exist. Everything below is read out of the code; a metric name that is not
registered anywhere is not listed, because a metric nobody exports is a panel
nobody can fill.

The honest summary first: there is **one HTTP counter family and five Go runtime
gauges on every service, three counters on `listings` and six families on
`trust-service`, one dashboard, and no alerting, no SLOs, no tracing and no log
aggregation**. Consumers — the parts most likely to be quietly broken — export
nothing at all.

---

## 1. The three probes

`serverutil.Run` registers these three paths on every service's mux, including
the gateway (`internal/go/pkg/serverutil/serverutil.go:50-52`). They are plain
handlers in `internal/go/pkg/health/`, not framework integrations.

| Path | Handler | Answers | What it actually checks |
|---|---|---|---|
| `/healthz` | `health.Handler` | `200 ok` | **Nothing but "this process is serving HTTP."** No database ping, no Kafka, no Redis, no MinIO. |
| `/ready` | `health.ReadyHandler` | `200 ready` | **Nothing at all.** It is a constant response. |
| `/metrics` | `health.MetricsHandler` | Prometheus text (`text/plain; version=0.0.4`) | Renders the in-process registry. It reads no dependency either. |

Three consequences worth stating plainly, because each one has misled somebody:

1. **`/ready` is not a readiness gate.** It is byte-for-byte as informative as
   `/healthz`, with a different word in the body. If you need "is this service
   usable", ask `/healthz` for the first question (is it up) and a real endpoint
   for the second — a service whose Postgres died mid-flight still answers
   `ready` `200` forever.
2. **A dependency outage at startup is a crash, not a probe failure.** Every
   service opens its repository in `Routes`/`registerRoutes` and calls
   `os.Exit(1)` on failure (`logger.Error("repository", …)`), and the Kafka
   publisher fails the same way when the schema registry is unreachable. So
   "Postgres is down" shows up as a restart loop, not as a red probe.
3. **Nothing in this repository probes them.** No compose service defines a
   `healthcheck` on a Go service — `docker/services.yml:477` says so explicitly
   ("App services define no healthchecks in this repo"), which is why the web
   client waits on `api-gateway` with `condition: service_started`. Prometheus
   is the only thing that touches `/metrics`, and `up{job=…}` is therefore the
   only automated liveness signal that exists (see §4).

One wart: `middleware.JSONContentType` wraps the whole mux
(`serverutil.go:57-61`), so `/healthz` and `/ready` send
`Content-Type: application/json` with the bodies `ok` and `ready`, which are not
JSON. Nothing parses them as JSON today; do not start.

`/healthz` is also the contract the *optional* dependencies speak back:
`trust-service` polls the vision model server's `/healthz`
(`services/trust-service/internal/vision/vision.go:187`,
`cmd/main.go:174-191`), and the vision server in `vision/` implements it.

---

## 2. The metric families

### 2.1 What every service exports

Registered by the shared handler, so all eight services have these, the gateway
included.

| Metric | Type | Labels | Where it comes from |
|---|---|---|---|
| `go_goroutines` | gauge | — | `runtime.NumGoroutine()` |
| `go_mem_alloc_bytes` | gauge | — | `runtime.MemStats.Alloc` |
| `go_mem_heap_inuse_bytes` | gauge | — | `runtime.MemStats.HeapInuse` |
| `go_mem_stack_inuse_bytes` | gauge | — | `runtime.MemStats.StackInuse` |
| `go_gc_cpu_fraction` | gauge | — | `runtime.MemStats.GCCPUFraction` |
| `emptio_http_requests_total` | counter | `service`, `method`, `status` | `middleware.Metrics` (`internal/go/pkg/middleware/middleware.go:50-58`) |

**What a change means.**

- `go_goroutines` climbing and not coming back down is a leak, and the usual
  suspects here are the long-lived loops: the listings sweeper, the search alert
  sweeper, the vision health probe, the four notification consumers. A sawtooth
  that returns to a floor after a burst is normal.
- `go_mem_heap_inuse_bytes` climbing monotonically *together with*
  `go_goroutines` is the leak signature worth acting on. Heap alone can climb
  for a long time and then be collected.
- `go_gc_cpu_fraction` above roughly 0.1 means the process is spending a tenth of
  its CPU collecting garbage — usually a symptom of an unbounded in-memory
  structure, not of "Go being slow".
- `emptio_http_requests_total` is the only traffic signal there is. `service` is
  the `ServiceName` the process passed to `serverutil.Run` — `api-gateway`,
  `auth-service`, `listings`, `search-service`, `media-service`,
  `messaging-service`, `notification-service`, `trust-service` (note `listings`,
  not `listings-service`). `status` is the numeric code as a **string label**,
  which is why the dashboard matches it with `status=~"5.."`.

Two things about that counter that surprise people:

- **It counts `/metrics` itself.** `Metrics` is the outermost wrapper and the
  probe paths live on the same mux, so Prometheus scraping every 15 s leaves a
  permanent floor of about `0.067` requests/second per service in
  `rate(emptio_http_requests_total[5m])` — about `0.53/s` summed over the eight
  jobs. An idle stack is not a flat-zero stack, and a service genuinely serving
  no users still looks "up" on the throughput panel.
- **It appears only after the first request.** The family is emitted only once
  something has been recorded (`requestsSeen`), so the very first scrape of a
  freshly started container will not contain it. The second one will.

### 2.2 HTTP — requests, latency, status

Per service the platform gives you **counts by method and status, and no
latency at all.**

- Requests: `emptio_http_requests_total{service,method,status}`.
- Error rate: the same family filtered to `status=~"5.."`. This is the only
  error signal; there is no separate error counter and 4xx is not separated from
  2xx except by the label.
- Latency: **nothing.** `middleware.Logger` measures `dur_ms` per request and
  writes it to the log line only — it is never aggregated, and
  `health.Histogram` is registered by exactly one package in this repository
  (`trust-service`, for the vision call). There is no HTTP latency histogram, so
  no p95 on any endpoint, anywhere.

Because the gateway proxies the request itself, a 5xx from an upstream appears
**twice**: once under `service="api-gateway"` (the proxied response) and once
under the upstream's own `service` label. Correlating the two is how you tell
"the gateway is broken" from "listings is broken".

### 2.3 Consumer — processed, DLQ, lag

**None of it exists.** There is no metric for messages consumed, messages
processed, consumer errors, DLQ depth, DLR writes, or lag — for any of the ten
consumer groups. `health.NewCounter*` is called in exactly two packages:
`services/trust-service/internal/metrics/` and
`services/listings/internal/service/listing.go`. That is the complete set.

What a consumer does instead is log, and the log lines are the whole story:

- a decoded message that fails to handle is written to the group's DLQ topic and
  logged as `message moved to dlq` (`internal/go/pkg/kafka/kafka.go:104-116`);
- a decode failure is the same path, which is how the legacy non-Avro history
  gets out of the way;
- a consumer loop that dies logs `consumer stopped` with the error — and then
  nothing retries it, because the goroutine is gone.

So the only ways to see consumer health are the logs (§5) and Redpanda
Console's own view of the groups (§6). `monitoring/grafana/dashboards/README.md`
records the decision: "No alert rules, no Kafka/Postgres exporters —
deliberately skipped per plan T7.1".

### 2.4 Domain — listings

Registered at package scope in `services/listings/internal/service/listing.go:727-735`,
incremented inside the sweeper pass (`listing.go:1010-1024`).

| Metric | Type | Labels | What a change means |
|---|---|---|---|
| `emptio_listings_expired_total` | counter | — | Listings the sweeper flipped `active → expired`. Climbing is normal and expected: it tracks `visible_until` passing. |
| `emptio_listings_resumed_total` | counter | — | Listings returned from a seller's holiday pause to `active` **by the sweeper**. A seller ending a pause early is not counted here — the counter is the sweeper's, not the seller's. |
| `emptio_listings_retired_total` | counter | — | Sold listings the sweeper deleted from the working set once `soldRetention` (30 days) passed. Deliberately does not spend the seller's take-down quota. |

**The value that matters is not the number, it is whether it moves.** All three
are plain counters, so they are exported from process start and read `0` on a
fresh container: `0` cannot be told from "the sweeper is off" by looking at it.
The diagnostic is a pair: if `emptio_listings_expired_total` stays flat while
listings keep being published, look for `sweeper disabled` in the log
(`LISTINGS_SWEEP_INTERVAL` is `0` or unparseable), then for the goroutine being
gone. The default interval is `60s` in the code and in `docker/services.yml`,
but `.env.example` ships `1800s` — a stack created from the example moves these
counters every half hour, which is not a fault.

`emptio_listings_retired_total` is the one of the three whose interval is not
configurable at all: `soldRetention` is a `const` of 30 days
(`listing.go:1158-1162`), guarded by an `if soldRetention > 0` that can only be
satisfied, so the pass always runs and the counter always moves once anything has
been sold and then aged out.

Note the asymmetry with the *effect* it is a proxy for: a listing disappears from
every read at its deadline whether or not the sweeper has ever run, because
visibility is a stored deadline compared at query time
([ADR 0004](adr/0004-deadlines-compared-where-they-are-read.md)). These counters
measure the sweeper making the stored state agree — not whether the board is
correct.

### 2.5 Domain — trust-service, and the "off" versus "down" pair

All registered in `services/trust-service/internal/metrics/metrics.go`, which is
the only place a `Histogram` or a `Gauge` is created in this repository.

| Metric | Type | Labels | Values / what a change means |
|---|---|---|---|
| `trust_category_suggestions_total` | counter vec | `source` | `heuristic` \| `vision`. Incremented once per suggestion answer handed to a client (`handler/http.go:100`). The denominator of "did it help". |
| `trust_category_suggestions_accepted_total` | counter vec | `source` | `heuristic` \| `vision` \| `unknown`. A **self-report**: the client posted `POST /api/v1/trust/suggest/{id}/accepted`. Nothing verifies the published listing actually used the category. `unknown` means the media id had no cache row to read the source from. |
| `trust_vision_calls_total` | counter vec | `outcome` | `ok`, `timeout`, `error`, `low_confidence`, `no_answer`, `unknown_category`, `cached`. See below. |
| `trust_vision_latency_seconds` | histogram | bucket `le` | Bounds `0.05 0.1 0.25 0.5 1 1.5 2.5 5` (seconds). One observation per vision attempt **except** `cached`, which records no duration on purpose. |
| `trust_vision_up` | gauge | — | `1` when the model server answered `/healthz` on the last 30-second probe, `0` otherwise. |
| `trust_vision_configured` | gauge | — | `1` when `VISION_URL` is set, `0` when the feature is off. |

`outcome` is emitted from `services/trust-service/internal/service/suggestion.go:62-100`:

- `ok` — the model answered, cleared `VISION_MIN_CONFIDENCE`, and named a leaf
  that was actually offered to it.
- `timeout` / `error` — the model was unreachable, slow or refused. The seller
  still got a heuristic answer; nothing errored.
- `low_confidence` — answered below the bar. Deliberate: a wrong suggestion is
  one click to accept.
- `no_answer` — a legitimate "I don't know".
- `unknown_category` — the model invented an id that was not in the list it was
  given; the answer is discarded, not trusted.
- `cached` — the model was not asked, because a row for
  `(media_id, taxonomy_version)` already existed. This is why the latency
  histogram's rate is lower than the calls rate: cached answers are calls with no
  duration. Note that a cached row with source `heuristic` means "the model
  looked once and had nothing to add", so it is also counted as a call.

The comment above `trust_vision_calls_total` in `metrics.go` lists six outcomes
and omits `unknown_category`, which the service does emit. The code is right; the
comment is short.

The ratio the dashboard shows —
`increase(accepted) / increase(suggestions)` — is a **click-through rate on the
accept button**, not a measure of listing quality. A seller can accept a
suggestion and then change the category before publishing; nothing records that.

### 2.6 How a family is exported, and why an empty panel is ambiguous

`health` has five registration kinds and they do **not** share export behaviour
(`internal/go/pkg/health/health.go:135-159, 216-231, 266-268, 325-336`):

| Kind | Exported when | So an absent family means |
|---|---|---|
| `Counter` | always, including `0` | the process is not being scraped |
| `Gauge` | always | the process is not being scraped |
| `CounterVec` | only once one label value has been seen | **this has never happened** |
| `Histogram` | only once `count > 0` | **this has never happened** |
| `emptio_http_requests_total` | only once any request has been recorded | no request has been served yet |

That is deliberate — a `metric{} 0` line makes a panel look like it has data —
and it produces the ambiguity every dashboard reader hits once: **a blank panel
can mean "never happened" and it can mean "the process is dead", and the metric
name does not tell you which.**

The procedure:

1. **Check `up{job="<service>"}`** (the "Services Up" panel, or query it
   directly). `0` means the scrape target is gone — a dead container, a wrong
   port, the wrong compose network. Nothing else in this section applies until
   it is `1`.
2. **Check `go_goroutines{job="<service>"}`.** A live process always exports it,
   always. If `up == 1` and `go_goroutines` is present, the process is alive and
   reaching Prometheus.
3. Only then read the missing family as "this has never happened in this
   process's lifetime". `trust_category_suggestions_total` being absent means no
   suggestion has been served since the container started — which is exactly what
   a freshly restarted, unused `trust-service` looks like.
4. **Remember that a restart resets the evidence.** Counters are in-process
   `atomic.Int64`s with no persistence, so every counter family reads `0` after
   every deploy. A panel showing `increase(...[1h])` is blank or wrong for the
   first hour after a restart, and `rate()` over a counter that restarted gets a
   reset in the middle of the window.

For the plain counters and the gauges the rule inverts: their **absence** is a
process-level problem, and their presence at `0` is real information.

---

## 3. "Off" versus "down": the vision pair

The worked example, and the reason it exists.

| `trust_vision_configured` | `trust_vision_up` | Meaning |
|---|---|---|
| `0` | `0` | **The feature is off by configuration.** `VISION_URL` is empty, `vision.New` returned `nil`, no client exists, no probe runs (`cmd/main.go:115-123`), so `trust_vision_up` is never set and stays `0`. The title heuristic answers everything. This is the default and a perfectly good deployment. |
| `1` | `1` | Configured and the model machine answered its last health probe. Suggestions may be vision-sourced. |
| `1` | `0` | **The model machine is unreachable.** `VISION_URL` is set, the probe goroutine is running and its last `/healthz` failed (`cmd/main.go:174-191`), logging `vision health probe failed`. Sellers still get heuristic answers, so nothing looks broken from outside — which is precisely why the pair is on the dashboard. |
| `0` | `1` | Should not happen. `trust_vision_up` is only written by the probe, and the probe only runs when a client exists. Treat it as "the scrape is mixing two processes" or a `VISION_URL` that changed without a restart. |

Two details that make the pair honest:

- **`trust_vision_configured` is set once, at startup**, from
  `visionClient != nil` (`cmd/main.go:117`). It does not follow a config change
  at runtime, and it is not re-read.
- **`trust_vision_up` is a 30-second poll with a 3-second timeout**, and the poll
  runs before the first wait, so the gauge is written within a few seconds of
  startup. A `0` is therefore up to 30 seconds stale, and it can also mean a
  machine that was momentarily too slow to answer `/healthz` inside those 3
  seconds — not only one that is off. The probe logs every failure, so a single
  flapping `0` is visible next to the metric (`logger.Warn("vision health probe
  failed", …)`).

The generalisation: **whenever a feature can be switched off, export both
"is it on" and "is it working", or the absence of its metrics reads as an
outage.** The vision pair is currently the only place that rule is followed.
The SMS channel is the counter-example: `SMS_URL` empty means the channel exists
and refuses, which surfaces only as a `not configured` row in the delivery log
(see [docs/flows/notifications.md](flows/notifications.md)), with no gauge
saying so.

---

## 4. The dashboards

### What `monitoring/` provisions

Everything is code, mounted read-only, with no clicking required:

- `monitoring/prometheus/prometheus.yml` — `scrape_interval` and
  `evaluation_interval` of 15 s, and **nine jobs**: `prometheus` itself plus one
  per service (`api-gateway`, `auth-service`, `listings`, `search-service`,
  `media-service`, `messaging-service`, `trust-service`,
  `notification-service`), each scraping `<compose-name>:8080/metrics` over the
  compose network.
- `monitoring/grafana/provisioning/datasources/prometheus.yml` — one default
  Prometheus datasource at `http://prometheus:9090`, `uid: prometheus`.
- `monitoring/grafana/provisioning/dashboards/dashboard-provider.yml` — a file
  provider reading `/var/lib/grafana/dashboards`.
- `docker/monitoring.yml` — the two containers; Prometheus on host `:9090`,
  Grafana on host **`:3001`** (`:3000` belongs to the web client), `admin`/`admin`,
  with `emptio-overview.json` as the home dashboard.

There is **no `rule_files:` in the Prometheus config and no Alertmanager
container**. The Prometheus at `:9090` evaluates nothing but the scrape.

A wrong comment to ignore: the block above the `notification-service` job in
`prometheus.yml` says its metrics are "what the dashboard's category-suggestion
row reads". They are not — those families are registered in `trust-service`. The
scrape target is right; the comment is wrong.

### What exists, and what each panel answers

Exactly **one** dashboard: `emptio overview` (`uid: emptio-overview`), sixteen
entries in two rows — eight platform panels, a row header, and seven panels for
category suggestion and the vision model — defined in
`monitoring/grafana/dashboards/emptio-overview.json` and documented panel-by-panel
in the README beside it.

| Panel | Type | Query | The question it answers |
|---|---|---|---|
| Services Up | stat | `count(up{job!="prometheus"} == 1)` | How many of the eight service targets are reachable. **The thresholds are stale**: green at 7+, yellow at 6, red below — so with eight jobs registered the panel is already green with one service completely down. Read the number, not the colour. |
| Request Rate (5m) | stat | `sum(rate(emptio_http_requests_total[5m]))` | Total throughput — including scrape traffic, see §2.1. |
| Error Rate (5m) | stat | `sum(rate(emptio_http_requests_total{status=~"5.."}[5m]))` | Is anything 5xx-ing right now. Red above 0.01/s. |
| Total Requests | stat | `sum(emptio_http_requests_total)` | Cumulative since each process started. Resets on deploy. |
| Request Rate by Service | timeseries | `sum by (service)(rate(...[5m]))` | Which service is carrying the traffic. |
| Error Rate by Service | timeseries | `sum by (service)(rate(...{status=~"5.."}[5m]))` | Which service is failing (gateway and upstream both appear). |
| Goroutines by Service | timeseries | `sum by (job)(go_goroutines)` | Leak hunting. |
| Heap In Use by Service | timeseries | `sum by (job)(go_mem_heap_inuse_bytes)` | Memory per service. |
| Vision model up | stat | `trust_vision_up` | Is the model machine answering. Green at 1. |
| Vision configured | stat | `trust_vision_configured` | Is the feature on at all. Blue at 1. |
| Suggestion acceptance (1h) | stat | `sum(increase(accepted[1h])) / clamp_min(sum(increase(suggestions[1h])), 1)` | The share of suggestions a client accepted in the last hour. |
| Suggestions by source | timeseries | `sum by (source)(rate(suggestions[5m]))` | Photograph versus title keyword. |
| Accepted by source | timeseries | `sum by (source)(rate(accepted[5m]))` — **and a stray second target**, `histogram_quantile(0.95, …)` | Which suggester people actually keep. The panel carries the p95 latency as target B as well; see the note below. |
| Vision latency p50/p95 | timeseries | `histogram_quantile(0.5, sum by (le)(rate(trust_vision_latency_seconds_bucket[5m])))` | The model's own latency; a slow machine shows here before suggestions start timing out. Despite its title it holds **only the p50** (target A). |
| Vision calls by outcome | timeseries | `sum by (outcome)(rate(trust_vision_calls_total[5m]))` | Why vision did or did not answer (§2.5). |

Two defects in the provisioned JSON, both verified against
`emptio-overview.json`:

- **The p95 latency is on the wrong panel.** It is target `B` of "Accepted by
  source" (id 105), while "Vision latency p50/p95" (id 106) holds only the p50.
  The panel README documents `p50 | p95` on the latency panel; the JSON does not
  match it. Nothing breaks — both queries are valid — but the chart titled
  "Accepted by source" carries a second latency line.
- **The "Services Up" thresholds are one job behind** (see the table above):
  green at 7 while eight jobs are registered.

Note the unit mismatch between the two label families on one dashboard: the
service panels group by `job` (the Prometheus scrape job) and the traffic panels
group by `service` (the label the process stamps on its own counter). They agree
by convention today — `prometheus.yml` job names and `serverutil` `ServiceName`
values are the same strings — but nothing enforces it, and a rename on one side
splits the dashboard silently.

### What does **not** exist

Name these when somebody asks for a panel, because all four are real gaps:

- **No per-service dashboard.** One platform-wide board, so a CPU problem in
  `media-service` and a Go leak in `listings` share a panel.
- **No latency dashboard**, because there is no latency metric (§2.2).
- **No consumer or Kafka dashboard**, because there are no consumer metrics and
  no exporter (§2.3).
- **No database, Redis, MinIO or Meilisearch dashboard**, and no exporter for any
  of them. Meilisearch drift has `make verify-search` instead — a command, not a
  panel.

---

## 5. Logs

### The schema

One JSON handler per process, stdout, built by `serverutil.newLogger`
(`internal/go/pkg/serverutil/serverutil.go:23-26`): `slog.NewJSONHandler` at
`LevelInfo`, with `With("service", <ServiceName>)`.

Every line therefore carries `time`, `level`, `msg` and **`service`** — the same
string as the metric label, which is what makes a stray line attributable when
several containers write into one terminal. Nothing below `Info` is ever
emitted: `Debug` calls exist (the search alert sweep logs its quiet-hours skip at
`Debug`) and are silently discarded.

### The lines that matter

```json
{"time":"…","level":"INFO","msg":"http","service":"listings","method":"GET","path":"/api/v1/listings","dur_ms":12}
```

`middleware.Logger` writes one of these per request with the method, the **path
only**, and the duration. The query string is deliberately not logged, which is
why the two credentials that travel in query strings — the WebSocket
`?token=` and the one-click unsubscribe `?token=` — never reach the log.

Startup and shutdown: `listening` (with `addr`), `stopped`, `sweeper started`
(with `interval`), `onstart failed`.

**Publish failures are logged and are not fatal.** Every producer follows
publish-after-commit with no outbox ([ADR 0002](adr/0002-kafka-avro-confluent-wire-format.md)),
so the write has already committed when the publish fails and the process
carries on:

```
{"msg":"publish listings.updated","service":"listings","error":"…"}
{"msg":"publish notifications.requested","service":"auth-service","error":"…"}
```

Grep for `"msg":"publish ` to see all of them. **Nothing retries them and
nothing counts them** — a lost event is a log line, and the only repair for the
search index is `make republish` / `make verify-search`, and for the catalogue
`make seed-taxonomy`.

### What to grep for

```bash
docker compose logs -f listings                 # follow one service
docker compose logs --since 30m | grep 'moved to dlq'
docker compose logs --since 30m | grep 'publish '        # lost events
docker compose logs --since 30m | grep 'consumer stopped'
docker compose logs --since 30m | grep -i 'fail'
```

| String | Where it comes from | What it means |
|---|---|---|
| `moved to dlq` | `kafka.ConsumerBase.WriteDLQ` | A message was decoded-but-unhandleable or undecodable and parked. The usual cause on a fresh group is legacy non-Avro history; see §6. |
| `dlq write failed` / `dlq skipped (no writer)` | same | The DLQ write itself failed. The group may then commit past a message nobody kept. |
| `publish ` | every publisher | The event was not announced after the write committed. |
| `consumer stopped` | every consumer's `OnStart` goroutine | The read loop returned. With `ctx.Err() == nil` this is a real failure and nothing restarts it. |
| `kafka decode` / `kafka handle` | consumer loops | Per-message failures before they become DLQ entries. |
| `sweeper started` / `sweeper disabled` | `listings/cmd/main.go` | Which of the two this process chose. |
| `sweep` (`Error`) | `listings/cmd/main.go` | A pass failed mid-way — usually the database. |
| `vision suggestion disabled` / `vision suggestion enabled` | `trust-service/cmd/main.go` | Resolves the "off versus down" question from §3 without a metric. |
| `vision health probe failed` | `trust-service/cmd/main.go` | The model machine is not answering. |
| `vision: … using the heuristic` | `trust-service/internal/service/suggestion.go` | Why a suggestion came from the title rather than the photo. |
| `notification sent` / `notification failed, retrying` / `notification not sent` / `notification skipped` | `notification-service/internal/service/delivery.go` | Per-letter outcome; `skipped` carries the reason (preference off, daily cap). |
| `notification already handled, not sent twice` | same | A redelivered Kafka message hit the dedupe key. **This is normal and expected**, not an error. |
| `mail not configured (MAIL_HOST is empty)` | `internal/mail` | Every letter is being refused. |
| `phone code burned after too many attempts` | `auth-service/internal/service/phone.go` | Five wrong codes; the code is dead. |
| `reservation check failed, allowing the write` | `messaging-service` | The chat-freeze projection could not be read, so the write was allowed (fail-open by design). |
| `paired`/`retrying` on push: `removed dead device token` | `delivery.go` | Expo said the token is gone; the row was deleted. |

Two things the log **does** carry that you may not expect, and should treat as
sensitive: recipient addresses (`"to"` on `notification requested`,
`notification sent`, `notification failed`, and the SMS channel's
`sms accepted by gateway`) and `user_id` on many lines. The phone number is
recorded in the delivery log rather than in the service log by design; the
address is in both. See [docs/security.md](security.md).

### Reading them

There is **no log aggregation** — no Loki, no promtail, no shipper, no central
store. Logs live in the container's stdout and are gone when the container is
recreated (`make down`) and are wiped with the volumes on `make clean`.

```bash
docker compose logs -f <service>      # auth-service, listings, search-service, …
docker compose logs --since 10m --no-log-prefix listings | grep publish
```

`make logs` and `make ps` are listed in `.PHONY` and referenced by `README.md`
and `AGENTS.md`, but the Makefile defines **no recipe for either** — `make logs`
prints "Nothing to be done". Use `docker compose logs` / `docker compose ps`
until that changes.

There is no correlation id between services: `middleware.RequestID` accepts or
generates `X-Request-ID` and echoes it in the response header, but it is not put
into the log line, so a request's journey across the gateway and an upstream
cannot be reconstructed from logs alone.

---

## 6. Consumer lag

### Where to see it

**Redpanda Console, http://localhost:8082** (`docker/infrastructure.yml:62-74`;
the container listens on 8080 and is published on 8082, with the schema registry
wired in). It is the only place consumer group offsets are visible: Prometheus
has no Kafka exporter, and no service exports a lag metric (§2.3). Its
consumer-groups view is where a group's members, committed offsets and
per-partition lag live; the panel naming is the Console's own and moves with its
version, so read it there rather than trusting a screenshot in this file.

The groups and what they read:

| Consumer group | Service | Topics |
|---|---|---|
| `search-service` | search-service | `listings.created`, `listings.updated`, `listings.status_changed`, `taxonomy.changed` |
| `search-service-views` | search-service | `user.viewed` |
| `trust-service` | trust-service | `listings.created`, `listings.updated` |
| `trust-service-reports` | trust-service | `listings.reported` |
| `auth-service` | auth-service | `sales.confirmed` |
| `messaging-service-reservations` | messaging-service | `listings.reservation_changed` |
| `notification-service` | notification-service | `notifications.requested` |
| `notification-service-alerts` | notification-service | `search_alert_matched` |
| `notification-service-users` | notification-service | `users.created`, `users.updated` |
| `notification-service-listing-available` | notification-service | `listing_available` |

(`listings`, `media-service` and `api-gateway` consume nothing. search-service
additionally reads `taxonomy.changed` from the beginning with **no group id** at
startup, to rebuild its in-memory taxonomy store — that read never appears as a
group and is logged as `warm taxonomy done`.)

### What lag means here

Lag is `end offset − committed offset`. On this platform every consumer is
started with `StartOffset: kafka.FirstOffset`, exactly as
[ADR 0002](adr/0002-kafka-avro-confluent-wire-format.md) requires, so **a group
starts at the beginning of the retained topic, not at the end.**

### When lag is normal

- **A group you have never seen before has lag equal to the whole topic.**
  First start, a `make clean`, or a renamed group: the consumer deliberately
  replays history. A brand-new group on a long-lived topic can take a while, and
  it will land legacy non-Avro records in its DLQ once on the way (one
  `moved to dlq` per undecodable record) before committing past them. For
  `notification-service` this replay is *safe* because it claims `dedupe_key`
  before sending, so replaying old requests does not re-send letters.
- **A short-lived spike while a bulk operation runs.** `make republish`
  publishes one document per non-removed listing, `make seed-taxonomy` publishes
  a full taxonomy snapshot and `make seed-vehicles` a whole catalogue; a
  consumer chewing through that is doing its job. `search-service` rebuilding its
  index (or creating it for the first time) legitimately shows large lag.
- **non-zero but stable.** Lag that rises and falls around a constant while the
  input rate matches the processing rate is a healthy consumer, not a backlog.

### When it is not

| Symptom in Console | Likely cause | What to do |
|---|---|---|
| Lag grows monotonically, group shows **no members** | the consumer's process is dead or its loop returned | `docker compose logs <service> | grep 'consumer stopped'`; restart the container. Nothing else notices. |
| Lag grows with members present, one partition only | a poison message blocking that partition, or one slow handler | look for `moved to dlq` / `kafka handle` on that offset, and for a hot partition key (keys are entity ids) |
| Lag is flat at a high number and the topic keeps growing | the consumer is alive but stuck on a single message | check the group's committed offset against the DLQ topics; a message that cannot be decoded without being written to the DLQ is the classic stall |
| A DLQ topic has records at all | something was parked, permanently | decode the payload through the schema registry (each DLQ registers its own `-value` subject for exactly this reason) — see [docs/events.md](events.md) for the catalogue |
| `topic partition has no leader` in the logs | transient after a Redpanda restart | restart the affected service container (this is a known, documented transient) |

Because a replayed event can be delivered more than once, the question "did the
consumer miss something" is usually answered better by the consumer's own
idempotence than by the offset: `notification-service` dedupes on
`dedupe_key`, and the search index is a projection that `make republish` rebuilds
from the database whenever you stop trusting it.

---

## 7. What is missing

Stated plainly, so nobody assumes otherwise. Each item names what would have to
be built, not just what is absent.

1. **No alerting rules.** `monitoring/prometheus/prometheus.yml` has no
   `rule_files:`, and there is no Alertmanager container in
   `docker/monitoring.yml`. Nothing pages anyone; every signal in this document
   is pull-only and needs a human to be looking at the dashboard. The README
   lists "Prometheus alerting rules" under the deferred production path.
   **The first thing to add is a rules file with one rule — `up{job=~"…"} == 0`
   for two minutes** — because it needs no new exporter and it catches the most
   common failure (a container that died or was never rebuilt). Everything else
   needs the exporters below first.
2. **No SLOs, and nothing to compute them from.** There is no error
   classification (4xx and 5xx share one family), no latency measurement on any
   HTTP path, and no recorded request volume objective. A "99.9% of reads under
   300 ms" objective is not expressible today.
3. **No distributed tracing.** No OpenTelemetry, no Jaeger, no Zipkin, no
   `trace_id` in the log line; `middleware.RequestID` carries a correlation id in
   a response header only. A slow publish path (gateway → listings → Postgres →
   Kafka → search → Meilisearch) cannot be broken down without reading logs from
   four containers side by side.
4. **No log aggregation.** Logs are container stdout, no shipper, no retention.
   `make clean` destroys the only copy. Anything you want to keep past a restart,
   you have to collect yourself.
5. **No exporters for the infrastructure.** No `postgres_exporter`, no
   `redis_exporter`, no Kafka exporter, no MinIO or Meilisearch exporter. So
   there is nothing on connection-pool saturation, slow queries, disk, memory
   pressure, Redis evictions, MinIO capacity or Meilisearch indexing failures —
   and, because of the Kafka exporter in particular, **no lag history**: Console
   shows the present, and the past is gone.
6. **No per-consumer metrics of any kind** (§2.3), and **no HTTP latency
   histogram** (§2.2). Both are one file of registrations and one middleware
   wrapper away, using the `health.CounterVec`/`Histogram` types that already
   exist — the first domain metric to add would be a per-consumer processed
   counter and a DLQ-write counter in `kafka.ConsumerBase`, since that is the
   only shared code every consumer already runs.
7. **No dashboard for anything but the platform as a whole** (§4), and no
   synthetic or black-box check of the product's own flows — `make verify-search`
   is the closest thing that exists, and it is a command, not a monitor.

---

## Where to look next

| Question | Document |
|---|---|
| Which service owns what, and on which port? | [docs/architecture.md](architecture.md) |
| Which topic goes where, and what a DLQ means? | [docs/events.md](events.md) |
| What is each table, and who writes it? | [docs/data.md](data.md) |
| How does a flow cross services? | [docs/flows/](flows/) |
| Why is the index a projection with no drift check but a command? | [ADR 0003](adr/0003-search-index-is-a-projection.md) |
| What may I log, and what may I not? | [docs/security.md](security.md) |
