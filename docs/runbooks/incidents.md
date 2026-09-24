# Runbook — incidents

The map is [docs/architecture.md](../architecture.md), the topic/consumer/DLQ
catalogue is [docs/events.md](../events.md), the schema half is
[migrations.md](migrations.md). This file is the operational half of the first
two: what to look at, in what order, and what the symptom usually means.

Two things to know before reading any of it:

- **Nothing here is deployed.** There is no alerting, no pager and no on-call
  rotation; somebody noticing is the detection mechanism. See the last section.
- **A service does not restart itself.** No service in `docker/services.yml` or
  `docker/infrastructure.yml` sets a `restart:` policy (only `maps-tiles` does,
  in `docker/maps.yml`), so a crashed service stays `Exited (1)` until somebody
  starts it. "Restart-looping" here means a `make up` that keeps failing.

## 1. The first five minutes

```bash
docker compose ps            # running services; `docker compose ps -a` includes the exited ones
for p in 8080 8091 8092 8093 8094 8095 8096 8097; do printf '%s -> ' $p; curl -s -m 2 localhost:$p/healthz; echo; done
```

`make ps` and `make logs` do **not** exist: both names are in the Makefile's
`.PHONY` list and in the README's target table, but neither has a recipe — `make
logs` prints `Nothing to be done for 'logs'` and does nothing. Use `docker
compose ps` and `docker compose logs <service>`.

Ports: gateway 8080, auth 8091, listings 8092, search 8093, media 8094,
messaging 8095, notification 8096, trust 8097. `serverutil.Run` registers
`/healthz`, `/ready` and `/metrics` on every one of them, so a port that answers
`ok` is a service that is listening.

Then, in this order:

1. **`docker compose ps -a`** — what is up, what is exited, and what the exit
   code was. A service that is not in the list at all was never created
   (`make up` failed early).
2. **`/healthz` on each port** — a service that is up but not answering has
   usually lost Postgres, not itself.
3. **`docker compose logs --tail=200 <service>`** — logs are one JSON object per
   line with a `service` field, so a pasted line is still attributable. The
   interesting levels are `ERROR` and `WARN`; the shared request logger writes
   only `method`, `path` and `dur_ms` — **no status code** — so the logs will
   not tell you that requests are failing. `/metrics` does.
4. **`/metrics` on the suspect service** — `emptio_http_requests_total` is
   labelled by `method` and `status`, which is the only per-status record in the
   system.
5. **Redpanda Console, http://localhost:8082** → Topics / Consumer Groups. A
   group's lag is the first thing to look at when something that should have
   happened asynchronously did not; nothing asynchronous is visible anywhere
   else.

The gateway is the only public entry (`:8080`). If the site is broken but every
service answers, the problem is the gateway or the route, not the service.

## 2. A service is down or restart-looping

```bash
docker compose ps -a
docker compose logs --tail=50 <service>     # the reason is the last line, not the first
docker compose up -d <service>              # start it again
```

Five causes, in the order they actually happen:

- **The schema is behind.** The service refuses to start on purpose and names
  the command:
  `database is behind: migration 0001 applied, 0002 is required — run make migrate`.
  `make up` runs the one-shot `migrate` container before any service
  (`depends_on: service_completed_successfully`), so seeing this means the
  schema changed while the stack was up, or the `migrate` container failed.
  `docker compose logs migrate`, then `make migrate`.
- **The schema registry was unreachable at startup.** Every service builds a
  Kafka publisher at boot and registers `{topic}-value` / `{topic}-key`
  subjects, and `publisher.New` returns an error when the registry does not
  answer — deliberately, because a service that cannot announce a write should
  not accept one. The service logs `publisher` with the error and exits. Fix
  Redpanda first (`docker compose ps redpanda`, `docker compose exec redpanda
  rpk cluster health`), then start the service. `make up` starts Redpanda with
  `--wait` so this should not happen, but a service started by hand while
  Redpanda was restarting hits it.
- **Postgres is down.** The failure is a `repository:` error in the service's
  own log line, and it is the Postgres connection, not the service.
- **A malformed interval.** `LISTINGS_SWEEP_INTERVAL` is parsed at startup and an
  unparseable value aborts the process rather than silently expiring nothing
  (`LISTINGS_SWEEP_INTERVAL "5min": ...`). Not every interval is that strict:
  `SEARCH_ALERT_INTERVAL` only logs `invalid SEARCH_ALERT_INTERVAL, using 5m` and
  carries on, and the `*_HOURS` / `*_DAYS` counters fall back to their defaults
  silently. So a typo in one of those is a setting that quietly did not apply.
- **A new topic nobody created.** Topics are not auto-created (auto-create is
  off on the broker), so a typo in a topic name is a parallel topic nothing
  consumes, and a genuinely new topic needs an entry in `TOPICS` in the Makefile
  followed by `make topics`. See [docs/events.md](../events.md).

Restarting, precisely:

- `docker compose up -d <service>` recreates the container when its definition
  changed.
- After editing `.env`, `docker compose restart` is **not** enough: environment
  variables are read at container creation. Use
  `docker compose up -d --force-recreate <service>`.
- After a Redpanda restart you may see transient `topic partition has no leader`
  in a consumer's log; starting the service container again clears it.

## 3. Consumer lag, a stuck consumer group, a poison message

```bash
docker compose exec redpanda rpk group list
docker compose exec redpanda rpk group describe search-service
```

`TOTAL-LAG` is the headline; the per-partition `LAG` column tells you whether it
is spread or one partition is stuck. `-` in `CURRENT-OFFSET` means the group has
never committed on that partition, which is normal for an empty topic. A group
that never reaches `STATE=Stable` while `LOG-END-OFFSET` climbs means the consumer
process is not running or is crash-looping — go back to section 2 and read its
log.

Which group reads which topic is the table in [docs/events.md](../events.md);
there is one group per consumer, each with its own DLQ, because a message that
poisons the indexer is not necessarily poison for the notifier.

**A DLQ is empty until something lands in it.** The ten DLQ topics are created by
`make topics` like every other topic, so their existence means nothing.

```bash
docker compose exec redpanda rpk topic consume search-service-dlq --offset start --num 5
```

That waits for messages rather than exiting, so on a quiet DLQ prefer the Console
(:8082 → Topics), which can read a topic without blocking.

**The reason a message is in the DLQ is in the service log, not in the DLQ.** The
shared helper writes one line, `message moved to dlq`, with `error` and `topic`
(`internal/go/pkg/kafka/kafka.go`), and the record it writes keeps the original
key — the entity id — with a fresh Confluent header prepended to the original
payload bytes. So the id survives, but you do not get a decoded record out of
the DLQ; read the log line next to it.

Triaging a poison message is three steps, and the middle one is the whole job:

1. **Read it.** Which topic, which group, which listing/user id, and what did the
   consumer say? The log line names all of it.
2. **Decide.** Three answers cover almost everything:
   - *Undecodable legacy message.* Groups start at `FirstOffset`, so the first
     start of a consumer replays the topic's whole history, including messages
     written before the current Avro schema. They land in the DLQ once and the
     group commits past them. **Do nothing**; the DLQ is the record of a
     migration, not an incident.
   - *A field the consumer needs is at its Avro default.* A field left out of the
     payload builder does not error — Avro fills the schema default and the
     consumer silently reads it. This is a code fix (schema field at the END of
     the record, plus the builder naming it), not an operator action.
   - *Something real.* Look up the entity in the owning service's database. If the
     row is fine, the event was bad and it will not get better by waiting.
3. **Skip it.** The group commits past a DLQ'd message; there is no retry loop,
   by design. Repair the consequence the way the projection is repaired:
   `make republish` for the index (section 4), a fresh `notifications.requested`
   with a new dedupe key for a letter (section 6).

**The rule that outranks all of this: a consumer group that starts fresh replays
history.** `kafka.NewReader` is configured with `StartOffset: FirstOffset`, and a
group only commits as it consumes. So a brand-new group on an existing topic
reprocesses everything, a restarted consumer re-delivers, and
`rpk group seek <group> --to start` deliberately hands you the entire topic
again. Everything a consumer does must therefore be idempotent. The precedent is
notification-service, which claims the request's `dedupe_key` in
`notification_log` (UNIQUE) *before* sending, so a duplicate publish is
harmless. If you are about to consume a topic for the first time, decide first
what a second delivery of every message does to your tables.

## 4. The search index has drifted

`make verify-search` is the detector. It prints one line per root category and
one per legacy index, and exits 1 on any mismatch:

```
index                            rows     docs
listings_motors                    38       38  ok
listings_electronics                4        3  MISMATCH
listings                            -        0  legacy fallback index
TOTAL                              42       41
```

and, on stderr when anything is out of step:

```
verify-search: 1 index(es) out of step — run `make republish` (a lost event), or investigate a delete that was too eager
```

- **rows** is `count(*)` of listings in that root's whole category subtree with
  `status <> 'removed'`, which is the same query the tool runs:
  ```sql
  WITH RECURSIVE roots(id, parent_id, root) AS (
      SELECT id, parent_id, id FROM categories WHERE parent_id IS NULL
      UNION ALL
      SELECT c.id, c.parent_id, r.root FROM categories c JOIN roots r ON c.parent_id = r.id
  )
  SELECT roots.root, count(*)
  FROM listings l JOIN roots ON roots.id = l.category_id
  WHERE l.status <> 'removed'
  GROUP BY roots.root ORDER BY roots.root;
  ```
  (`docker compose exec -T postgres psql -U emptio -d listings -c "<the above>"`)
- **docs** is Meilisearch's `numberOfDocuments`, one index per root category
  named `listings_<root category id>`:
  ```bash
  curl -s -H "Authorization: Bearer emptio" localhost:7700/indexes/listings_motors/stats
  ```
- The **legacy fallback index** `listings` holds documents whose category was
  unknown when the event arrived (bootstrap ordering). It is reported and never
  counted as a mismatch.

**The rebuild is `make republish`.** It walks every non-removed listing in pages
and re-emits `listings.updated`, so the consumer upserts one document per
listing. It is idempotent and it builds its image first on purpose — a stale
one-shot publishes the previous record shape and every event is rejected by
consumers that were not rebuilt.

**`make republish` only adds and updates. It never deletes.** That is the shape
of the two failure directions:

- *fewer docs than rows* → a lost publish or an eager delete. `make republish`
  repairs it.
- *more docs than rows* → documents for listings that no longer exist. Only a
  `removed`/`archived` status event deletes a document, so republish will not
  help. Find the extras by listing the index's ids
  (`curl -s -H "Authorization: Bearer emptio"
  'localhost:7700/indexes/listings_motors/documents?limit=100&fields=id'`) and
  comparing them with the query above, then work out what should have removed
  them — a `status_changed` event that was never published, or a category whose
  root moved and left the document behind in the previous index.

**The trap: deleting an index by hand.** The consumer configures filterable and
sortable attributes only when it applies a taxonomy snapshot — at startup
(`WarmTaxonomy` → `EnsureIndex`) and on every `taxonomy.changed`. Delete an index
and the next `AddDocuments` recreates it **bare**, with no filterable attributes
at all. Every search then fails, because the visibility term is a filter:
Meilisearch answers ``Attribute `hidden` is not filterable`` (HTTP 400,
`invalid_search_filter`), search-service does not translate that, and the caller
gets a 500 with the body `{"code":"internal","message":"internal"}`. The request
logger records no status code, so **nothing in the service log explains it**.

Recovery, either one:

```bash
docker compose up -d --force-recreate search-service   # EnsureIndex at startup
make seed-taxonomy                                     # republishes the taxonomy.changed snapshot
```

Confirm the settings came back before believing it:

```bash
curl -s -H "Authorization: Bearer emptio" localhost:7700/indexes/listings_motors/settings/filterable-attributes
```

`baseFilterable` in `services/search-service/internal/consumer/consumer.go` is
the list (plus `attrs.<key>` per category). Widening it needs no republish when
the documents already carry the value; it takes effect on the next service start.

## 5. Listings that should be gone are still visible, or the opposite

**Visibility is decided where it is read, not by a job.** `visible_until` is a
stored column and every reader compares it against its own clock:

- Postgres, `model.VisibleSQL` in `services/listings/internal/model/lifecycle.go`:
  `l.status IN ('active','sold') AND (l.visible_until IS NULL OR l.visible_until > <now>)`
- Meilisearch, `search.BuildFilterFor` in `internal/go/pkg/search/search.go`:
  `(hidden = false OR (hidden_until > 0 AND hidden_until <= <now>))` and
  `(visible_until = 0 OR visible_until > <now>)`

So an expired ad disappears with every worker down, and the 60 s sweeper in the
listings daemon only makes the **stored status agree** with the deadline it has
already passed.

Work through it in this order:

1. **Is the deadline itself right?** If an ad is past its deadline and still
   visible, the bug is in `expires_at` / `visible_until`, not in the sweeper —
   the read path does not consult the sweeper at all.
   ```bash
   docker compose exec -T postgres psql -U emptio -d listings -c \
     "SELECT id, status, expires_at, visible_until, paused_until, sold_at FROM listings WHERE id = '<id>';"
   ```
2. **Is the stored status stale?** That is what the sweeper fixes and the
   README's lifecycle section describes. One pass, now:
   ```bash
   make sweep
   ```
   The daemon runs the same pass every `LISTINGS_SWEEP_INTERVAL` (compose
   default `60s`; `.env.example` shows `1800s`; `0` disables it and logs
   `sweeper disabled`). It takes a Postgres advisory lock, so extra replicas skip
   the tick rather than double-sweeping, and it runs one pass at startup so a
   restart does not wait a minute to catch up.
3. **Did the index follow?** The pass publishes the change per affected listing;
   `emptio_listings_expired_total`, `emptio_listings_resumed_total` and
   `emptio_listings_retired_total` on `localhost:8092/metrics` are the counters
   that say it ran (they stay 0 when nothing was due). Use `make republish` if
   the database agrees and the index does not (section 4).
4. **"Or the opposite" — gone when it should be visible.** Check the status
   first: only `active` and `sold` are ever advertised. `expired`, `paused`,
   `suspended` and `removed` are hidden by definition, and a listing on a live
   hold is derived `reserved` at read time. Then check the deadline: a
   `visible_until` in the past hides an `active` listing with no help from
   anyone. A `sold` listing stays visible for its grace window
   (`visible_until = sold_at + 24 h`) and then leaves.
5. In the **index**, a hidden listing is filtered, never deleted — every document
   carries `hidden`, `hidden_until` and `visible_until` with 0-defaults precisely
   so no filter can exclude it for a missing field. A document that is missing
   one of those three is a document written before that field existed; rebuild
   with `make republish`.

## 6. Letters are not arriving

The delivery log is the record — notification-service publishes nothing, and
`notification_log` is the only place a message is accounted for.

```bash
docker compose exec -T postgres psql -U emptio -d notifications -c \
 "SELECT created_at, template, channel, status, attempts, error, to_addr
    FROM notification_log ORDER BY created_at DESC LIMIT 20;"
```

Read the `status` column against these five answers:

- **No row at all.** The request never reached the service. Check consumer lag on
  the `notification-service` group (section 3) and whether the producer published
  at all. One legitimate version of this: `NOTIFICATION_RETENTION_DAYS` (90)
  prunes old rows, so a request from three months ago has no row by design.
- **`queued`** — claimed but never finished, i.e. the service died between
  claiming and sending. On startup `AbandonQueued` flips those rows to `failed`
  with `error = 'interrupted: the service stopped before delivery'`, so a row
  that is still `queued` means you are looking at a crash in progress.
- **`failed` with `channel not configured: sms not configured`** — `SMS_URL` is
  empty. That is permanent and intentional: no retry, no DLQ, and the rest of the
  platform is unchanged, because a verified phone gates nothing today. Configure
  a gateway or accept the missing badge.
- **`skipped` with `turned off in preferences`** — the recipient turned this kind
  off, or clicked unsubscribe. Look at `notification_prefs`; a transactional
  letter has no switch and never lands here.
- **`failed` with an SMTP error** — read the `error` text. A `5yz` reply is
  permanent and stops there; a `4yz` reply is transient and is retried
  `NOTIFICATION_ATTEMPTS` times (3) with a doubling backoff, after which the row
  is `failed` and the message goes to `notification-service-dlq`.

**`sent` but nothing in the inbox** — in development the inbox is Mailpit, and
it is the whole transport, not a copy: SMTP on `:1025`, web UI and API on
`:8025`, and its mailbox is stored in the `mailpit-data` volume so a recreated
container does not lose unopened links.

```bash
curl -s "localhost:8025/api/v1/messages?limit=50"
```

If Mailpit is empty and the log says `sent`, the letter is not a platform
problem: check the links inside it. The letters' links point at `APP_BASE_URL`
(the site, `:3000`) and the one-click unsubscribe link at `API_BASE_URL` (the
gateway, `:8080`) — because that link is a **page the API serves**. Mixing the
two produces a 404 that only the recipient sees.

**A re-send needs a new dedupe key.** `notification_log.dedupe_key` is UNIQUE and
is claimed *before* the send, so re-publishing the same request produces
`notification already handled, not sent twice` and sends nothing. The
operational consequence: ask the flow for a new letter rather than replaying the
event — "send me another verification link" mints a new token, and the token's
hash is the key, so the second letter is genuinely new. Deleting the row for that
key is the manual equivalent, and it is only correct when the first letter
really did not arrive.

**SMS is optional infrastructure.** `SMS_URL` empty is a permanent "not
configured", not a retry: the `sms` channel refuses loudly so that a deployment
without a gateway looks like a deployment without a gateway. In development the
simulator is `make sms-dev` (host: web inbox `:4000`, API `:4001`), reached from
compose as `http://host.docker.internal:4001/v1/messages`. `SMS_TOKEN` is sent as
`Authorization: Bearer` when set.

**Push** is a third channel with the same log: a ticket error naming a dead
device deletes the token from `device_tokens`, so a device that stops receiving
stops being asked.

## 7. A sell-page street autocomplete returns nothing

The endpoint is public: `GET /api/v1/locations/{id}/streets?q=<prefix>` answers
`{"streets":[...]}` — `[]`, never `null`, when there is nothing to suggest.

Three answers are **by design** and are the first thing to rule out:

- `q` shorter than 2 characters → `[]` (`minStreetQueryLen`).
- `{id}` that is not a city → `[]`. A county or the country has no streets
  bucketed there at all, and a neighbourhood is resolved to its parent city, so
  the id in the path must be a city or one of its neighbourhoods.
- `{id}` that is not a location → 400 `invalid_input`, `unknown location_id`.

Then the data. `streets` lives in the **listings** database (it is the listings
service's table, not a separate service's) and it is loaded from a built
artifact, not from a migration:

```bash
docker compose exec -T postgres psql -U emptio -d listings -tAc "SELECT count(*) FROM streets;"
```

- **0 rows** — `make clean` and `make db-reset` drop the volumes, and this table
  comes back empty on the next boot because nothing seeds it automatically.
  Reload: `make load-streets` (idempotent: it upserts and prunes so the table
  converges on the artifact).
- **`make load-streets` printed `skipped`** — the artifact does not exist.
  `maps/data/` is gitignored, so a fresh clone has none, and the field silently
  stays a plain free-text input. Build it once:
  ```bash
  make maps-download && make maps-streets    # writes maps/data/streets.jsonl.gz
  make load-streets
  ```
  The skip is deliberate: a first boot without the tile pipeline still has to
  work.

Street rows are keyed to a city *or a neighbourhood* (`streets.city_id` →
`locations`), and the lookup scopes to the city plus its neighbourhoods and
matches anywhere inside the normalized name. So suggestions missing across a
whole large city means the table is empty, rather than the prefix being unusual:
check the row count before reading the endpoint.

## 8. Chat is frozen, or not frozen

Normal behaviour first, because both complaints are usually this:

- While a hold is live, a buyer who is not the holder cannot write to the seller.
  The refusal is **409 `listing_reserved`** with one sentence, `oglas je
  rezerviran; kontakt je moguć samo kupcu koji je rezervirao`. The seller is never
  refused (they own the ad) and neither is the holder. An unanswered
  `requested` hold freezes nothing.
- The freeze is a **projection**: messaging keeps one row per listing in its own
  `listing_reservations` table, fed by `listings.reservation_changed`, and the
  meaning of the row is its deadline. The second the deadline passes the freeze
  is over, with no job involved; `MESSAGING_RESERVATION_RETENTION_HOURS` (24,
  `0` = off) only prunes rows that stopped mattering.

**The projection fails OPEN by design.** A read that fails allows the write and
logs it — one `ERROR` line, in the same JSON shape as every other log line:

```json
{"level":"ERROR","msg":"reservation check failed, allowing the write","service":"messaging-service","error":"...","listing_id":"...","user_id":"..."}
```

So a listings outage must never become a chat outage, and the consequence to
keep in mind is the inverse of intuition: **a chat that will not freeze while
listings is down is the designed behaviour, not the incident.**

Triage:

- **Frozen when it should not be** — is the row's deadline actually in the past?
  `docker compose exec -T postgres psql -U emptio -d messaging -c "SELECT
  listing_id, reservation_id, ends_at, updated_at FROM listing_reservations;"`.
  A row whose `ends_at` has passed freezes nothing; if it does, that is a real
  bug.
- **Not frozen when it should be** — did the event arrive? Check the group
  `messaging-service-reservations` (section 3) and the same table. Then check the
  source of truth in listings: `listing_reservations` in the **listings**
  database holds the hold itself. The producer deliberately ignores a hold with
  no deadline (`reservation event with no deadline, ignoring`), because a hold
  with no deadline would freeze a thread forever.
- **Both tables disagree and the deadline is in the future** — the projection is
  allowed to be stale. It is repaired by the next event for that listing; there is
  no reconciliation job, so a lost `reservation_changed` stays lost until the hold
  changes again.

## 9. Where to look when nothing is obviously wrong

- **Grafana, http://localhost:3001** (`admin` / `admin`), dashboard
  `emptio-overview`: Services Up, request and error rate overall and per service,
  goroutines and heap per service, and one row for category suggestion and the
  vision model. `Services Up` is `count(up{job!="prometheus"} == 1)` — the green
  threshold is 7 while Prometheus scrapes **8** service jobs, so read the number
  and not the colour.
- **Prometheus, http://localhost:9090** — one job per compose service, named after
  it (`api-gateway`, `auth-service`, `listings`, …). `up{job="listings"}` answers
  "is the process listening", which is not the same question as `/healthz`.
- **Per-service `/metrics`** — `emptio_http_requests_total{service,method,status}`
  (the only per-status record, since the request logger logs no status),
  `emptio_listings_expired_total` / `_resumed_total` / `_retired_total` for the
  sweeper, `trust_vision_configured` / `trust_vision_up` for the optional model,
  and the Go runtime gauges.
- **A metric family with no samples is not exported.** `metric{} 0` is
  deliberately not written because it makes a panel look like it has data, so
  `trust_category_suggestions_total` simply does not exist until the first
  suggestion. An empty panel is not proof that nothing is wrong.

## What production still needs

Honest gaps, so nobody assumes they exist:

- **No alert rules and no pager.** `monitoring/prometheus/` contains
  `prometheus.yml` and nothing else; nothing fires on a 5xx rate, a dead service
  or a lagging group. Somebody refreshing Grafana is the entire detection story.
- **No Kafka or Postgres exporter**, so consumer lag is invisible to Prometheus
  and the Console at `:8082` is the only place to see it. `kafka-exporter` plus an
  alert on group lag is the first thing to add.
- **No backup or restore procedure.** See
  [migrations.md](migrations.md) — `pg_dump` per database is the starting point,
  and there is nothing to restore from today.
- **No log aggregation.** `docker compose logs` is per host and per container, and
  the logs go with the container. A crash that has been restarted has no history.
- **Single-node everything.** One Postgres, one Redpanda, one replica per
  partition and one replica per service: there is no failover, so "the node is
  lost" is not a scenario this platform survives yet.
