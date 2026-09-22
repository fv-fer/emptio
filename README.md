# emptio

A classified marketplace backend: 8 Go microservices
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
| trust-service | 8097 | Fraud score + live category suggestion (`trust.flagged`, `trust.category_suggested`) — the heuristic always, plus a local vision model when `VISION_URL` is set (`vision/`) |
| notification-service | 8096 | Every letter, push and SMS: templates, channels, delivery log, preferences, saved-search alerts, phone-verification codes, one-click unsubscribe. `notifications.requested` in; the delivery log is the record of what happened |

Infrastructure: postgres :5432, redpanda (Kafka :9092, schema registry :8081, Console :8082),
redis :6379, minio :9000 (console :9001), meilisearch :7700, prometheus :9090, grafana :3001,
mailpit (:1025 SMTP, inbox at :8025 — the development mail server). Two development
stand-ins run on the HOST instead of in compose, because each one replaces a third
party: `make sms-dev` (:4001 API, :4000 web inbox) for SMS, and `vision/server.py`
for the optional category model.

**The mail server is the inbox for everything this platform sends.** auth-service no
longer speaks SMTP at all: it mints the token, builds the link and publishes
`notifications.requested`; notification-service renders the letter from
`internal/templates/<purpose>/` and sends it. Nothing reaches a real inbox in
development — the letters are in Mailpit, and `bin/scratch/verify_email.py` (the
30-check harness) reads them from there. **An SMS is the same shape with a different
channel**: `bin/scratch/verify_phone.py` asks for a verification code, reads it out
of the SMS simulator's inbox, hands it back, and checks the account ends up with a
verified number (`make sms-dev` first).

## Repo layout

```
services/            # 8 Go services, each with its own go.mod + tests/
internal/go/         # shared module (module github.com/fv-fer/emptio/internal)
  pkg/{avro,config,logging,health,middleware,httphelper,errors,dbutil,idgen,
       serverutil,auth,kafka,redis,storage,search,media}/
schemas/             # canonical *.avsc event schemas (single source of truth)
seed/                # encrypted seed data: categories/attributes + locations + per-category brand/model catalogs (*.enc, AES-256-GCM — see seed/README.md)
docker/              # compose fragments: infrastructure.yml · services.yml · monitoring.yml
monitoring/          # prometheus.yml + grafana provisioning + emptio-overview dashboard
vision/              # the model-side half of category suggestion: the HTTP server that
                     # runs on the machine with the GPU (deliberately NOT in compose)
docs/                # architecture.md, adr/ (tracked docs); plans/ is gitignored — local
                     # working notes, one per piece of work, deleted when it lands
```

## Prerequisites

- Docker + Docker Compose v2 (`docker compose`; the host needs **no Go toolchain** — everything runs in containers).
- ~4 GB free RAM for the full stack.
- FFmpeg: baked into the media-service and messaging-service images (no host install).
- Stripe/payments: **deferred** — no payments service, no Stripe keys needed.

## Quick start

```bash
make setup     # infra → dbs/topics → migrations → services → taxonomy seed (first boot, idempotent)
make up        # (re)start everything + create dbs/topics + apply migrations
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
| `MAIL_*` / `APP_BASE_URL` | Mailpit / `http://localhost:3000` | The letters: SMTP transport and where their links point. Read by notification-service |
| `UNSUBSCRIBE_SECRET` | falls back to `JWT_SECRET` | Signs the one-click unsubscribe links. Rotating it does **not** invalidate the links already in inboxes — a clicked token is resolved by a hash lookup, so the secret only matters when a link is minted |
| `NOTIFICATION_DAILY_CAP` / `NOTIFICATION_ATTEMPTS` / `NOTIFICATION_RETENTION_DAYS` | `20` / `3` / `90` | Alerts per person per channel per day, sends per message before the DLQ, and how long the delivery log is kept |
| `EXPO_PUSH_URL` / `EXPO_ACCESS_TOKEN` | Expo's push service / empty | Push transport. A public project needs no token |
| `SMS_URL` | empty (feature off) | The SMS gateway, `POST`ed `{"to","from","body"}`. Empty = the `sms` channel refuses loudly, so phone verification is off and nothing else changes. `make sms-dev` then `SMS_URL=http://host.docker.internal:4001/v1/messages` is the development setup |
| `SMS_TOKEN` / `SMS_FROM` / `SMS_TIMEOUT_MS` | empty / `BRAND_NAME` / `5000` | Bearer token, the sender ID a recipient sees (most providers cap it at 11 characters), and how long one attempt gets |
| `SEARCH_ALERT_INTERVAL` | `5m` | How often saved searches are swept. `0` disables alerts (the searches themselves keep working) |
| `SEARCH_ALERT_QUIET_HOURS` / `SEARCH_ALERT_TIMEZONE` | `22-7` / `Europe/Zagreb` | When no alert is published. The tz database is embedded in the binary, so the container needs no tzdata |
| `VISION_URL` | empty (feature off) | The local model server (`vision/`). Empty = the title heuristic answers |
| `VISION_TOKEN` / `VISION_TIMEOUT_MS` / `VISION_MIN_CONFIDENCE` | empty / `2500` / `0.55` | The model's shared secret, how long to wait for it, and the bar its answer must clear to beat the heuristic |

## Make targets

| Target | What it does |
|---|---|
| `setup` | First-boot bootstrap: infra → dbs/topics → migrations → services → taxonomy + street lookup seeds |
| `up` / `down` / `ps` / `logs` / `clean` | Stack lifecycle (includes the `maps-tiles` tile server the maps fetch from) |
| `db` / `topics` | Create per-service databases + Kafka topics (idempotent, auto-create is off) |
| `migrate` / `migrate-status` | Apply each service's schema migrations / show applied vs pending (applies nothing) |
| `migrate-new SVC=listings NAME=add_foo` | Create the next migration file for one service |
| `migrate-down SVC=listings` | Roll back that service's last migration (development only) |
| `db-reset` | **Drops every volume** and rebuilds the databases from migrations + seeds (dev only) |
| `seed-taxonomy` | Decrypt + load `seed/*.enc` categories/attributes/locations, publish `taxonomy.changed` (docker) |
| `seed-vehicles` | Decrypt + load the model catalogs (`seed/catalogs/**/*.enc`) into listings |
| `republish` | Re-emit `listings.updated` for every listing that owns a search document — refreshes the index after pin coordinates or the schema change (idempotent) |
| `sweep` | Run one expiry pass now: expire what is due + end seller pauses that are over (the daemon also runs it every `LISTINGS_SWEEP_INTERVAL`) |
| `verify-search` | Count listings per root category vs Meilisearch documents and exit non-zero on drift |
| `load-streets` | Load `maps/data/streets.jsonl.gz` into PG: the sell page's street autocomplete (requires `make maps-streets`) |
| `maps-*` | Map tile pipeline (`make maps` lists them): `download` / `tools` / `fonts` / `style` / `build` / `streets` / `up` / `down` / `logs` |
| `seed-encrypt` / `seed-decrypt` | Seal/unseal EVERYTHING under `seed/` (plaintext `*.json` ⇄ `*.enc`; `SEED_PASSPHRASE`) |
| `test` | `go test` in `internal/go` + every service's `tests/` (no infra needed) |
| `test-repo` | Repository tests against real postgres — one **migrated** database per service, so `make up` (or `make migrate`) has to have run |
| `build` | `docker compose build` |
| `tidy` / `gen-schemas` | Module housekeeping / regenerate Avro schemas from `schemas/` |
| `sms-dev` | Run the local SMS simulator on the host (web inbox :4000, API :4001) — the Mailpit of SMS. Installs `@relay-works/sms-dev` into the gitignored `bin/` on first use |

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
- Letters are **files**, not Go string literals:
  `services/notification-service/internal/templates/<purpose>/{subject.txt,body.txt,body.html}`
  (plus an optional `push.txt` for the notification-drawer line), embedded and
  rendered by `templates.Render`. A wording fix is a text edit.
- They go out over SMTP from **notification-service**, configured by `MAIL_*` and
  `APP_BASE_URL`. In development that is Mailpit (`make up`, then open
  http://localhost:8025); in production it is any provider. `MAIL_HOST` empty means
  "not configured", and the mailer then **refuses loudly** instead of silently
  dropping letters. auth-service publishes a request and never touches SMTP.

### The phone number

A number can be proved too, and by the same split: **auth-service owns the process,
notification-service owns the message.** Save the number on
`/account/settings` and press *Potvrdi broj*:

- `POST /api/v1/auth/phone/request` (JWT) sends a **6-digit code by SMS**. It is
  stored as a **bcrypt** hash — a million possibilities is nothing to brute-force a
  digest of — it lives **10 minutes**, and it is bound to the number it was sent to:
  the digits the person types only become `users.phone` when they come back.
- `POST /api/v1/auth/phone/verify` (JWT) checks it and answers with the fresh
  profile, `phone_verified` included. The code is spent once; **five wrong guesses
  burn it**; a wrong, an expired and an already-spent code get the SAME sentence, so
  a guesser learns nothing from the refusal. Asking again retires the previous code.
- The **per-number** limits (one message a minute, five an hour) are checked before
  anything is minted: this endpoint spends money, and an unthrottled "send me a code"
  is how somebody else's SMS account becomes an attacker's revenue.
- Editing the number **clears the verification**. A verified badge always belongs to
  the number that was verified, so re-saving the same number keeps it and a new one
  loses it until that number is proved too.
- The SMS itself is rendered from `templates/verify_phone/body.txt` and handed to
  `SMS_URL` by notification-service — see `make sms-dev` and `SMS_*` above. With no
  gateway configured the channel refuses loudly and **nothing else changes**: a
  verified phone gates no feature today, so a deployment without SMS loses a badge,
  not a capability.
- Every letter is **deduplicated before it is sent**: the request's `dedupe_key`
  (for the auth letters, the token's hash) is claimed in `notification_log` with a
  UNIQUE index, so a redelivered Kafka message — the normal case after a consumer
  restart, because consumers are at-least-once — cannot mail a second letter. The
  same log is the delivery record: one row per attempt with its outcome, pruned
  after 90 days.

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
GET  /api/v1/conversations?limit=&before_activity_at=&before_id=  # one page, newest ACTIVITY first
GET  /api/v1/conversations/unread                                 # {"total":2,"by_conversation":{…}}
POST /api/v1/conversations/{id}/read                              # monotonic, participants only
```

The list is ordered by **recent activity**, not by creation: a thread started
last week and answered this morning belongs at the top, and ordering by
`created_at` made the list a history of first contacts. The keyset cursor is that
same activity time — `last_message_at` on each row, which the server computes as
the newest message or the thread's own creation for one nobody has written in —
because a cursor on creation would skip conversations that were quiet at the top
of the previous page and have been answered since. Client-side, a message
arriving in a thread you are **not** reading moves that row to the top on the
spot (with the row's snippet, its time and a +1 on its unread pill), animated
with FLIP so the move is visible rather than teleporting; the socket stays open
for every conversation, so nothing needs a refresh.

The nav badge polls the unread total and puts it in the tab title
(`(2) Poruke · emptio`); a thread is marked read only while the tab is visible, and
a message that arrives while it is open is marked as it lands. The list itself is
one query for the page, one for the counts and one for the last messages — it used
to be a lookup per conversation.

## Saved searches ("Obavijesti me"), recent searches, and the listing-page rows

A search can be saved from `/search` with one button (only when something is
filtered or a query is present), and the account page lists them. Saving is
idempotent — the same query plus the same filters converges on one row, keyed by
a `fingerprint` — and capped at ten per person.

Matching is a **sweep in search-service**, not a fan-out on `listings.created`:
every `SEARCH_ALERT_INTERVAL` (default 5m, `0` = off) each due reminder asks the
index for listings published after its own watermark (`created_at > last_checked_at`,
which is why `created_at` is a filterable attribute). Three new listings in one
window are ONE letter with three cards; the same window is never mailed twice
(`search_alert_sent`); a reminder set now never mails the backlog, because its
watermark starts at the moment it was set. Nothing is published between 22:00 and
07:00 Europe/Zagreb — a listing published at 03:00 is reported by the 07:00 sweep.

Two timestamps, and the difference matters: `last_checked_at` is the WINDOW and
`last_alerted_at` is the RATE LIMIT (one letter per search per five minutes).
Serving both with one column made a brand-new reminder wait the full five minutes
before its first look, which silently skipped the listings it was set to watch.

The letter carries `List-Unsubscribe` + `List-Unsubscribe-Post: One-Click` with a
signed token (HMAC of user+kind, stored hashed), and the public route behind it
turns the kind off without a sign-in. Preferences are per (kind, channel), with a
daily cap of 20 per channel per person in notification-service on top of the
sweep's own five-per-search ceiling.

Recent searches ride in the same panel under both search boxes: a Redis list per
signed-in user (last 8, `recent_searches:{user}`, 90-day TTL) and `localStorage`
for everybody else — an anonymous visitor's typing is never uploaded.

The listing page grows two rows: **Slični oglasi** (the same leaf category, ±40 %
price band, falling back to the root category when the leaf is thin, hidden below
four hits) and **Nedavno pregledano** (one bounded id lookup, never one request
per card). Both are hidden on an expired, suspended or removed listing, both load
**up to twelve** cards, and both are a **slider showing four at a time** (two on a
phone) rather than a wrapping grid — twelve cards in a grid were three rows of
postage stamps, and the row stopped being a row. The arrows appear only on the
side there is still something to see, so a row of four looks finished.

The account page's **Obavijesti me za** (formerly "Moje pretrage") lists the
reminders somebody set: each row is the search's name — which reopens it — and a
single **Obriši**. Pausing a reminder lives where the reminder was created, in the
results page's "Obavijesti me" → *Uredi* popover, and a row paused there still
says *Pauzirano* on the account page.

## The local vision model (optional)

`POST /api/v1/trust/suggest` answers with a category, a confidence and a `source`
(`heuristic` — title keywords — or `vision` — a model looked at the photograph).
Vision is **optional infrastructure**: `VISION_URL` empty means the client is nil,
the feature is off and the heuristic answers exactly as it did before.

The model half lives in `vision/` and runs on whatever machine has the GPU:

```bash
python3 vision/server.py --backend stub                    # no model, proves the link
python3 vision/server.py --backend hf --model Qwen/Qwen2.5-VL-7B-Instruct --quantize --warmup
```

and the platform side is four settings (`VISION_URL`, `VISION_TOKEN`,
`VISION_TIMEOUT_MS`, `VISION_MIN_CONFIDENCE`). Vision wins only when it is
confident and names a category that exists in the leaf list sent with the request
(a model that invents an id is discarded); everything else — a timeout, a 503 from
a busy GPU, an unreachable machine — is a heuristic answer, never an error a
seller sees. Answers are cached per `(media_id, taxonomy_version)` in the trust
database, so two photos of the same item cost one model call. The Grafana
dashboard has the panels (`trust_vision_up`, suggestions/accepted by source,
latency p50/p95); see `monitoring/grafana/dashboards/README.md`.

## Monitoring

Prometheus scrapes `/metrics` from every service (auto-registered by
`serverutil.Run`): Go runtime gauges, `emptio_http_requests_total{service,method,status}`
HTTP counters, and per-service domain counters (e.g. the listings sweeper's
`emptio_listings_expired_total` / `emptio_listings_resumed_total`, and
trust-service's suggestion/vision counters). One Grafana dashboard, `emptio overview` (admin/admin):
Services Up, request rate, error rate (5xx), per-service request/error rates,
goroutines, heap usage — plus the category-suggestion row: how many suggestions
came from a photograph, how many a seller KEPT, the model's latency p50/p95, and
whether the model machine is up (`trust_vision_up`, read together with
`trust_vision_configured`, because OFF and DOWN look identical otherwise). Provisioned as code in `monitoring/` — edit files,
`docker compose restart prometheus grafana`.

## Events

One topic per event type, 3 partitions, key = entity id (hash balancer), Avro
in Confluent wire format. Canonical schemas live in `schemas/*.avsc` (edit
there, run `make gen-schemas`). Topics: `listings.created/updated/status_changed`,
`users.created/updated`, `media.processed`, `messages.created`, `trust.flagged`,
`trust.category_suggested`, `taxonomy.changed`, `sales.confirmed` (a buyer
confirmed a sale; auth-service turns it into the verified-sale record),
`notifications.requested` (anything that wants a message sent),
`search_alert_matched` (a saved search's sweep result), plus per-service DLQs.
There is deliberately no `notifications.sent`: the delivery log holds one row per
attempt with the status, the attempt count, the provider's id and the reason,
nothing consumed the topic, and a log row can be read back by whoever asks what
happened. `listings.reported` carries the reason and the reporter's note —
and, like every event field, it has to be named in the publisher: a field left out
does not error, Avro fills the schema default and the consumer silently sees the
default instead of the value.

A listing's map coordinates are resolved by the API (per-listing so that
listings sharing a location do not stack on one marker), and the search
document's `_geo` only changes when a listing is published — so after any change
to how pins are resolved (today: the spread radius/algorithm in
`services/listings/internal/model/pin.go`), run `make republish` to refresh the
index.

## Tests

```bash
make test        # unit/black-box suites — no infra, fully offline
make test-repo   # repository tests — requires `make up` (real postgres)
```

`make test-repo` gives each suite the database its own service owns, migrated, and
`TEST_DATABASE_URL` on its own picks one database for all of them. The repository
suites are written to pass on **either** — they build their own fixtures and assert
on those, never on whatever the seed happens to contain — because a test that goes
red when the seed is translated or the table grows is a test nobody trusts. They do
need the schema to exist: services no longer create their tables at start, so run
`make migrate` (or `make up`) first. The frontend has its own lifecycle
(`cd frontend && pnpm typecheck`, `pnpm build:web`), and the e-mail flows are
exercised end to end against Mailpit rather than a mock.

CI (`.github/workflows/ci.yml`) runs `gofmt -l`, `go build`, `go vet`, and
`go test` in every module on push/PR — no infra needed (repo tests self-skip
without `TEST_DATABASE_URL`).

## Docs

Start with `AGENTS.md` (conventions and pitfalls — read before touching code) and
`docs/architecture.md` (the map). Then, by question:

| Question | Document |
|---|---|
| What does the API do, and what comes back? | `docs/api/` — one OpenAPI 3.1 file per service, checked against the gateway's routes by a drift test |
| Which event goes where, and who reads it? | `docs/events.md` — the topic catalogue, DLQs included |
| What is in each database? | `docs/data.md` — ERDs generated from the migrations |
| How does a flow work end to end? | `docs/flows/` — listing lifecycle, reservations and chat, search projection, notifications, trust and media, events |
| Why is it built this way? | `docs/adr/` — one file per decision that would otherwise be re-argued |
| Something is broken | `docs/runbooks/` — migrations, incidents, secrets |
| How do I add a thing? | `CONTRIBUTING.md` — the recipes (endpoint, event, letter, migration, noun, service) |
| What changed, and what is promised? | `CHANGELOG.md`, including the API versioning rules |
| What is being worked on? | `docs/plans/` — **untracked local notes**, deleted when the work lands |

`docs/plans/` is the only part of `docs/` that is not in git (gitignored): working
notes that carry a status line and are deleted once the work is in the code. A
tracked file must therefore never link into them — the code path is the reference.

`infrastructure.md` at the repository root is the aspirational target (Apollo
GraphQL, Elasticsearch), not a description of what is built.

## Production migration path (deferred, not promised)

- Hosting: Cloudflare (DNS/CDN) → AWS S3 for MinIO → managed Postgres/Redis/Meilisearch
- Payments: Stripe live keys + escrow service (Phase 5, deliberately skipped in dev)
- Ops: K8s/Terraform, Sentry, per-env secrets, Prometheus alerting rules

