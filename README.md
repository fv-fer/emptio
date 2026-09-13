# emptio

A classified marketplace backend: 7 Go microservices
behind a thin REST gateway, communicating over Kafka (Avro, Confluent wire
format), with per-service Postgres databases, Meilisearch, Redis, MinIO, and a
rule-based trust/abuse layer. Built bottom-up — one verified vertical slice at
a time, no stubs.

```
                    ┌──────────────────────────────────────────────┐
                    │              api-gateway :8080                │
                    │   JWT auth · rate limit · reverse proxy      │
                    └───┬──────┬──────┬──────┬──────┬──────┬───────┘
                        │      │      │      │      │      │
                   auth 8091 listings 8092 search 8093 media 8094
                   messaging 8095         trust 8097
                        │      │      │      │      │      │
        ┌───────────────┴───┐  │      │      │      │      │
        │   Kafka/Redpanda  │  │      │      │      │      │
        │  (Avro + SR :8081)│◄─┘      │      │      │      │
        └──────────┬────────┘         │      │      │      │
                   │  events: listings.* users.* media.processed
                   │  messages.created trust.flagged trust.category_suggested
        ┌──────────▼──────────┐  ┌────▼─────┐ ┌───▼────┐ ┌───▼─────┐
        │ postgres (per-svc)  │  │ meilisearch│ │ redis  │ │ minio  │
        │ auth/listings/...   │  │  :7700    │ │ :6379  │ │ :9000  │
        └─────────────────────┘  └──────────┘ └────────┘ └─────────┘
                        monitoring: prometheus :9090 · grafana :3001
```

## Services

| Service | Port | Role |
|---|---|---|
| api-gateway | 8080 | Single public entry: JWT auth, rate limiting, reverse proxy to services |
| auth-service | 8091 | Users, register/login/refresh/me, OAuth (Google/Facebook), e-mail verification + password resets, public seller card, `users.created/updated` |
| listings | 8092 | Listing CRUD + the six-state lifecycle, reports, taxonomy (categories/locations), `listings.*` |
| search-service | 8093 | Consumes `listings.*` → Meilisearch; filters + geo + per-category attr indexes |
| media-service | 8094 | Multipart upload → FFmpeg WebP thumb/web/hd (and 720p/30s mp4 for video) → MinIO |
| messaging-service | 8095 | Buyer↔seller chat: REST + WebSocket, Redis pub/sub fanout, attachments |
| trust-service | 8097 | Fraud score + live category suggestion (`trust.flagged`, `trust.category_suggested`) |

Infrastructure: postgres :5432, redpanda (Kafka :9092, schema registry :8081, Console :8082),
redis :6379, minio :9000 (console :9001), meilisearch :7700, prometheus :9090, grafana :3001,
mailpit (:1025 SMTP, inbox at :8025 — the development mail server).

## Repo layout

```
services/            # 7 Go services, each with its own go.mod + tests/
internal/go/         # shared module (module github.com/fv-fer/emptio/internal)
  pkg/{avro,config,logging,health,middleware,httphelper,errors,dbutil,idgen,
       serverutil,auth,kafka,redis,storage,search,media}/
schemas/             # canonical *.avsc event schemas (single source of truth)
seed/                # encrypted seed data: categories/attributes + locations + per-category brand/model catalogs (*.enc, AES-256-GCM — see seed/README.md)
docker/              # compose fragments: infrastructure.yml · services.yml · monitoring.yml
monitoring/          # prometheus.yml + grafana provisioning + emptio-overview dashboard
docs/plans/          # implementation plan + deep-dive design docs
```

## Prerequisites

- Docker + Docker Compose v2 (`docker compose`; the host needs **no Go toolchain** — everything runs in containers).
- ~4 GB free RAM for the full stack.
- FFmpeg: baked into the media-service and messaging-service images (no host install).
- Stripe/payments: **deferred** — no payments service, no Stripe keys needed.

## Quick start

```bash
make setup     # infra → dbs/topics → services → taxonomy seed (first boot, idempotent)
make up        # (re)start everything + create dbs/topics
make ps | make logs
```

- API: http://localhost:8080 (`/healthz`, `/api/v1/*` proxied to services)
- Redpanda Console: http://localhost:8082 · MinIO console: http://localhost:9001 · Grafana: http://localhost:3001 (admin/admin)
- Teardown: `make down` (keep data) or `make clean` (wipe all volumes).

Seed once (`make setup` does this; requires `SEED_PASSPHRASE` from `.env`, which
decrypts the seed data in `seed/`):

```bash
make seed-taxonomy  # categories/attributes + locations, publishes taxonomy.changed
make seed-vehicles  # per-category catalogs: manufacturers → models (category-pinned) → engines + category_manufacturers
```

## Configuration

Copy `.env.example` to `.env` and adjust. Every value has a dev default in
`internal/go/pkg/config/config.go`; `KAFKA_BROKERS`/`SCHEMA_REGISTRY_URL` are
comma/space-separated lists. Key entries:

| Var | Default | Purpose |
|---|---|---|
| `JWT_SECRET` | `dev-secret-change-me` | HMAC secret for access/refresh tokens |
| `PG_PASSWORD` | `emptio` | Postgres password (only applied on first volume init) |
| `DATABASE_URL` | per-service DSN | Each service owns its DB (auth, listings, media, messaging, trust) |
| `KAFKA_BROKERS` | `localhost:9092` | Redpanda seed brokers |
| `SCHEMA_REGISTRY_URL` | `http://localhost:8081` | Avro schema registry (inside redpanda) |
| `MINIO_*` | `localhost:9000` / `emptio` / `emptio12345` | S3-compatible object storage |
| `MEILI_URL` / `MEILI_API_KEY` | `http://localhost:7700` / `emptio` | Search index |
| `*_SERVICE_URL` | container names | Gateway upstreams (override for host-side runs) |
| `GOOGLE_CLIENT_ID`, `FACEBOOK_APP_ID/SECRET` | empty | OAuth audience validation (recommended for prod) |
| `NEXT_PUBLIC_GOOGLE_CLIENT_ID`, `NEXT_PUBLIC_FACEBOOK_APP_ID` | empty | The same client ids, for the BROWSER — baked into the web bundle at build time (`make up`). Empty = the sign-in buttons render disabled and say why |
| `LISTINGS_SWEEP_INTERVAL` | `60s` | How often the listings daemon expires what is due. `0` disables it (drive the same pass with `make sweep`) |

## Make targets

| Target | What it does |
|---|---|
| `setup` | First-boot bootstrap: infra → dbs/topics → services → taxonomy + street lookup seeds |
| `up` / `down` / `ps` / `logs` / `clean` | Stack lifecycle (includes the `maps-tiles` tile server the maps fetch from) |
| `db` / `topics` | Create per-service databases + Kafka topics (idempotent, auto-create is off) |
| `seed-taxonomy` | Decrypt + load `seed/*.enc` categories/attributes/locations, publish `taxonomy.changed` (docker) |
| `seed-vehicles` | Decrypt + load the model catalogs (`seed/catalogs/**/*.enc`) into listings |
| `republish` | Re-emit `listings.updated` for every listing that owns a search document — refreshes the index after pin coordinates or the schema change (idempotent) |
| `sweep` | Run one expiry pass now: expire what is due + end seller pauses that are over (the daemon also runs it every `LISTINGS_SWEEP_INTERVAL`) |
| `verify-search` | Count listings per root category vs Meilisearch documents and exit non-zero on drift |
| `load-streets` | Load `maps/data/streets.jsonl.gz` into PG: the sell page's street autocomplete (requires `make maps-streets`) |
| `maps-*` | Map tile pipeline (`make maps` lists them): `download` / `tools` / `fonts` / `style` / `build` / `streets` / `up` / `down` / `logs` |
| `seed-encrypt` / `seed-decrypt` | Seal/unseal EVERYTHING under `seed/` (plaintext `*.json` ⇄ `*.enc`; `SEED_PASSPHRASE`) |
| `test` | `go test` in `internal/go` + every service's `tests/` (no infra needed) |
| `test-repo` | Repository tests against real postgres (`TEST_DATABASE_URL`) |
| `build` | `docker compose build` |
| `tidy` / `gen-schemas` | Module housekeeping / regenerate Avro schemas from `schemas/` |

## Listing lifecycle (expiry, pause, moderation)

A listing is advertised only while a stored deadline says so, and that deadline
is compared **inside the engine that answers the query** — Postgres for reads,
Meilisearch for search. An expired ad therefore disappears at its deadline even
if every worker is down; nothing is visible merely because a job has not run yet.

Six stored states, and two of them are easy to confuse:

| state | who sets it | visible | clock | how it ends |
|---|---|---|---|---|
| `active` | the seller | yes | runs | deadline, or a seller action |
| `sold` | the seller (naming the buyer, or "somebody else") | 24 h grace, then no | stopped | removes itself after the retention window (`SOLD_RETENTION_DAYS`, 30 by default) |
| `expired` | the sweeper / the deadline | no | ran out | **Objavi ponovno** (renew) |
| `paused` | the seller (1/3/7 days) | no | frozen | returns to `active` **by itself** at `paused_until` |
| `suspended` | an admin | no | frozen | a decision: approve → `active`, reject → `removed` |
| `removed` | seller or admin | no | irrelevant | final — the document leaves the index |

`paused` is the seller's holiday and `suspended` is a moderation review: the
first has a known length (so the deadline is extended up front), the second does
not (so `suspended_at` is recorded and the remaining days are restored on
approval — a suspended listing **cannot expire**, however long the review takes).

Two things keep this honest, and both are worth knowing before a release:

```bash
make republish     # REQUIRED after deploying a change to the event schema:
                   # a document written before the visibility fields existed is
                   # excluded by the new filter until something rewrites it
make sweep         # one expiry pass on demand (the daemon also does it every 60 s)
make verify-search # listings per root category vs index documents; non-zero on drift
```

Durations are tiers: 30 (default), 60, 90 days or unlimited (`duration_days: 0`,
i.e. `expires_at IS NULL`). All tiers are free until payments exist; the tier is
recorded now so a paid renewal needs no data migration.

Selling has its own flow: the seller marks a listing sold and picks the person who
bought it from the people who messaged them (or says "somebody else"), that buyer
confirms in the chat, and the confirmation — one per distinct buyer — is what puts
"N potvrđenih prodaja" next to the seller's name. A sold listing has **no
take-down button**: it leaves the board by itself, and the API refuses a manual
removal for the same reason. Manual removals of everything else are rationed to
**5 per 30 days** (`GET /api/v1/me/removal-quota`).

Moderation is an **admin API with no UI yet** (the only route in the product a
seller cannot call). With an admin token (`role: admin`, derived from
`ADMIN_EMAILS` at login — an existing session must log in again to gain it):

```bash
curl -X PATCH localhost:8080/api/v1/listings/$ID/moderation -H "Authorization: Bearer $ADMIN" \
  -H 'Content-Type: application/json' -d '{"action":"suspend","reason":"sumnja na prevaru"}'
# action: suspend | approve | reject
```

`make sweep`, `make verify-search` and the counters are also visible at
`/metrics` (`emptio_listings_expired_total`, `emptio_listings_resumed_total`): if
those stop moving while listings keep being published, the sweeper is off.

## Accounts, e-mail and the brand

Registering with e-mail gives you an account that **works immediately** and an
address that is **not yet confirmed**. Browsing, reading and reporting stay open;
publishing a listing and messaging a seller are refused (403) until the link in the
letter is opened. Signing up with Google or Facebook needs no confirmation — the
provider asserts the address, and the verifier refuses any identity it does not
mark verified, so the account is verified by construction.

- The links are one-time tokens in `auth_tokens`: **stored as a SHA-256, never in
  the clear**, expiring (24 h verify, 30 min reset, 24 h address change), and
  issuing a new one retires the previous, so "send it again" cannot leave two live
  links in two inboxes.
- `POST /api/v1/auth/password/forgot` answers **202 always** — an unknown address,
  a Google-only account, a rate-limited request and a real one are indistinguishable
  from outside. A passwordless account gets a letter explaining why there is no
  reset link instead of a dead end.
- A reset bumps `users.token_version`, which is checked when a token is refreshed:
  every other session dies, without a database read on ordinary requests. The
  reset link does not sign you in; you sign in with the new password.
- Changing the address writes `pending_email` and mails the **new** address;
  nothing moves until that link is opened, so a typo cannot lock anyone out.
  Addresses are stored lower-cased and looked up the same way (`normalizeEmail`);
  rows written before that are lowered at boot, and a pair differing only in case
  is skipped for a human to resolve rather than merged by a migration.
- Letters go out over SMTP, configured by `MAIL_*` and `APP_BASE_URL`. In
  development that is Mailpit (`make up`, then open http://localhost:8025); in
  production it is any provider. `MAIL_HOST` empty means "not configured", and the
  mailer then **refuses loudly** instead of silently dropping letters.

The **product's name lives in exactly two places** — `BRAND_NAME` in
`frontend/packages/i18n/src/index.ts` for everything the browser renders, and the
`BRAND_NAME` environment variable for the server-side letters (their copy and their
From display name) — and they must agree. The **project** is `emptio`: repo, Go
module paths, `@emptio/*` packages, image names, database and topic names are never
renamed after the brand. The mark (a price tag in the palette's yellow) is one
geometry drawn for the web by `app/icon.svg` + generated PNGs (`app/icon.tsx`,
`app/apple-icon.tsx`, `app/opengraph-image.tsx`) and for Expo by
`python3 frontend/scripts/brand_assets.py`; `app/manifest.ts` makes the site
installable.

## Reporting, and the messaging inbox

A buyer can report a listing from its page: one of four reasons plus an optional
note, one report per person per listing, and **not their own** listing. A report is
a request for a human to look — the dialog says so, and nothing is suspended
automatically, because a count would otherwise be a weapon. Reports reach
`GET /api/v1/listings/{id}/reports` (a **moderator's** read, admin-only, alongside
the moderation route) and feed trust-service's fraud score as `listings.reported`.

The chat carries a per-person read marker (`conversation_reads`), so:

```
GET  /api/v1/conversations?limit=&before_created_at=&before_id=   # one page, newest first
GET  /api/v1/conversations/unread                                 # {"total":2,"by_conversation":{…}}
POST /api/v1/conversations/{id}/read                              # monotonic, participants only
```

The nav badge polls the unread total and puts it in the tab title
(`(2) Poruke · emptio`); a thread is marked read only while the tab is visible, and
a message that arrives while it is open is marked as it lands. The list itself is
one query for the page, one for the counts and one for the last messages — it used
to be a lookup per conversation.

## Monitoring

Prometheus scrapes `/metrics` from every service (auto-registered by
`serverutil.Run`): Go runtime gauges, `emptio_http_requests_total{service,method,status}`
HTTP counters, and per-service domain counters (e.g. the listings sweeper's
`emptio_listings_expired_total` / `emptio_listings_resumed_total`). One Grafana dashboard, `emptio overview` (admin/admin):
Services Up, request rate, error rate (5xx), per-service request/error rates,
goroutines, heap usage. Provisioned as code in `monitoring/` — edit files,
`docker compose restart prometheus grafana`.

## Events

One topic per event type, 3 partitions, key = entity id (hash balancer), Avro
in Confluent wire format. Canonical schemas live in `schemas/*.avsc` (edit
there, run `make gen-schemas`). Topics: `listings.created/updated/status_changed`,
`users.created/updated`, `media.processed`, `messages.created`, `trust.flagged`,
`trust.category_suggested`, `taxonomy.changed`, `sales.confirmed` (a buyer
confirmed a sale; auth-service turns it into the verified-sale record), plus
per-service DLQs. `listings.reported` carries the reason and the reporter's note —
and, like every event field, it has to be named in the publisher: a field left out
does not error, Avro fills the schema default and the consumer silently sees the
default instead of the value.

A listing's map coordinates are resolved by the API (per-listing so that
listings sharing a location do not stack on one marker), and the search
document's `_geo` only changes when a listing is published — so after any change
to how pins are resolved (today: the spread radius/algorithm in
`services/listings/internal/model/pin.go`), run `make republish` to refresh the
index. See `docs/plans/listing-pins.md`.

## Tests

```bash
make test        # unit/black-box suites — no infra, fully offline
make test-repo   # repository tests — requires `make up` (real postgres)
```

`TEST_DATABASE_URL` decides which database they run against: the running stack, or
a scratch one. The repository suites are written to pass on **either** — they build
their own fixtures and assert on those, never on whatever the seed happens to
contain — because a test that goes red when the seed is translated or the table
grows is a test nobody trusts. The frontend has its own lifecycle
(`cd frontend && pnpm typecheck`, `pnpm build:web`), and the e-mail flows are
exercised end to end against Mailpit rather than a mock.

CI (`.github/workflows/ci.yml`) runs `gofmt -l`, `go build`, `go vet`, and
`go test` in every module on push/PR — no infra needed (repo tests self-skip
without `TEST_DATABASE_URL`).

## Docs

- `AGENTS.md` — conventions, architecture decisions, pitfalls (read before touching code)
- `docs/plans/2026-08-05-marketplace-infrastructure.md` — full implementation plan (phases 0–7)
- `infrastructure.md` — target architecture

## Production migration path (deferred, not promised)

- Hosting: Cloudflare (DNS/CDN) → AWS S3 for MinIO → managed Postgres/Redis/Meilisearch
- Payments: Stripe live keys + escrow service (Phase 5, deliberately skipped in dev)
- Ops: K8s/Terraform, Sentry, per-env secrets, Prometheus alerting rules

