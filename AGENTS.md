# emptio

Marketplace platform (willhaben/Njuškalo-style classifieds), grown bottom-up: one
working vertical slice at a time, no stubs. Backend: 8 Go microservices behind a
thin REST gateway (Go 1.23, Postgres 16 with per-service DBs, Redpanda + Schema
Registry, Redis, MinIO, Meilisearch, Prometheus/Grafana). `frontend/` is a pnpm
monorepo (Next.js web + Expo mobile) consuming the gateway.

**`infrastructure.md` is an aspirational target (Apollo GraphQL, Elasticsearch),
NOT what is built** — the real stack is a REST gateway + Meilisearch. Trust code
and README over that doc. `docs/plans/` holds the working design documents and is
deliberately untracked (they are local notes, deleted once the work lands); the
README lists the ones that exist.

## Repo layout

```
services/              # 8 Go services, each its own go.mod + tests/
├── api-gateway/       # :8080 single public entry: JWT auth, rate limit, reverse proxy
├── auth-service/      # :8091 register/login/refresh/me, OAuth (Google/FB), users.created|updated
│                      #       + the phone-verification PROCESS: the 6-digit code, its bcrypt
│                      #       hash, its 10-minute life, its 5-attempt limit (the SMS itself
│                      #       belongs to notification-service, like every other message)
├── listings/          # :8092 CRUD + the six-state lifecycle (expire/sold/pause/suspend/remove), taxonomy + attributes, listings.*
├── search-service/    # :8093 consumes listings.* → Meilisearch; GET /api/v1/search (filters+geo)
├── media-service/     # :8094 multipart upload → FFmpeg WebP thumb/web/hd (720p/30s mp4 video) → MinIO
├── messaging-service/ # :8095 buyer↔seller chat: REST + WebSocket, Redis pub/sub fanout
├── trust-service/     # :8097 fraud score + live category suggest (trust.flagged, trust.category_suggested)
│                      #       + the OPTIONAL local vision model client (VISION_URL; see vision/)
└── notification-service/ # :8096 every letter, push and SMS: templates, channels, delivery log,
                         #       preferences, saved-search alerts, one-click unsubscribe. It
                         #       publishes NOTHING — the delivery log is the record
                       # every service ALSO has migrations/ — its schema, written once
internal/go/           # shared module github.com/fv-fer/emptio/internal
├── cmd/migrate/       # the one-shot schema migration tool (goose); MAKE MIGRATE runs it
└── pkg/{avro,config,health,middleware,httphelper,errors,dbutil,idgen,serverutil,auth,kafka,redis,storage,search,media,migrate}/
schemas/               # canonical *.avsc event schemas (gen-schemas source)
seed/                  # encrypted seed data — categories/attributes, locations, per-category brand/model catalogs (*.enc only; plaintext never committed)
vision/                # the model-side half of category suggestion: the HTTP server that
                       # runs on the machine with the GPU (NOT in compose — that machine
                       # provides a model and hardware, not a service)
frontend/              # pnpm monorepo: apps/web (Next.js App Router, dev :3000), apps/mobile (Expo),
                       # packages/api (@emptio/api typed GatewayClient), packages/tokens, packages/i18n
docker/                # compose fragments: infrastructure.yml · services.yml · monitoring.yml
                       # (root docker-compose.yml only includes them)
monitoring/            # prometheus :9090 + grafana :3001 (admin/admin), dashboards provisioned as code
```

Payments are deliberately deferred and **not scaffolded**: there is no payments
service, no Stripe keys, no `payments.*` topics and no placeholder database. The
product's payment-shaped fields (a hold's `price_cents`, a listing's tier) exist
and are 0/free until that work starts.

## Dev environment

```bash
make setup   # first boot: infra -> dbs/topics -> migrations -> services -> seed-taxonomy + seed-vehicles (idempotent; needs SEED_PASSPHRASE in .env)
make up      # rebuild + start everything (--wait), create dbs/topics, migrate, start services
make down | make ps | make logs | make clean   # clean also wipes volumes
make migrate | migrate-status | migrate-new SVC=listings NAME=add_foo | migrate-down SVC=listings
make db-reset  # DROP every volume, rebuild the databases from migrations + seeds (dev only)
```

- Ports: gateway :8080, auth :8091, listings :8092, search :8093, media :8094,
  messaging :8095, trust :8097, notification :8096, postgres :5432, kafka :9092, schema registry :8081,
  Console :8082, redis :6379, minio :9000/:9001, meili :7700, prometheus :9090, grafana :3001.
  Two development stand-ins run on the HOST rather than in compose, because each
  replaces a third party: the mail server is `mailpit` (in compose, :8025), and
  the SMS simulator is `make sms-dev` (:4001 API, :4000 web inbox). A service
  reaches them at `host.docker.internal` — see `SMS_URL` / `VISION_URL`.
- Host needs no Go toolchain for runtime — everything builds/runs in containers.
- Env defaults in `internal/go/pkg/config/config.go` work against localhost;
  `.env.example` documents all vars. `PG_PASSWORD` only applies on first volume init.
- If postgres isn't running, service startup fails hard (`repository:` error in logs).
- Metrics: every service exposes `/metrics` auto-registered by `serverutil.Run`.

## Build & test

```bash
make test       # go test ./tests/... -count=1 in internal/go (./...) + every service — NO infra needed
make test-repo  # repository tests — requires make up (real PG, MIGRATED); one database per service.
                # They self-skip without TEST_DATABASE_URL, which this target sets per service.
make build      # docker compose build
make tidy       # go mod tidy in internal/go + every service
make gen-schemas  # rm + cp schemas/*.avsc internal/go/pkg/avro/schemas/ (the rm matters: a renamed
                  # schema would otherwise stay embedded from the stale copy)
make sms-dev    # run the local SMS simulator on the HOST (web inbox :4000, API :4001); see below
make seed-taxonomy  # decrypt seed/category_attributes.json.enc + locations.json.enc -> PG, publish taxonomy.changed
make seed-vehicles  # decrypt seed/catalogs/**/*.enc -> manufacturers/models[/engines] + category_manufacturers
make seed-encrypt / seed-decrypt  # seal ALL of seed/ (json->*.enc) / unseal ALL (*.enc->json) with SEED_PASSPHRASE
```

- Single module: `cd services/listings && go test ./tests/... -count=1`.
- Full sanity: `go build ./... && go vet ./...` per module (`internal/go` + each service).
- **CI (`.github/workflows/ci.yml`, runs on every push/PR): `make gen-schemas`,
  then `gofmt -l internal/go services` must be empty**, plus build/vet/test matrix
  over all 8 modules. Run `gofmt -w` before committing.
- Frontend has its own lifecycle (`pnpm install && pnpm dev:web|dev:mobile` inside
  `frontend/`) and is NOT covered by Make targets or Go CI. Android emulator uses
  `http://10.0.2.2:8080`.

## Gateway routing (services/api-gateway/internal/router/router.go)

Full-path forwarding, no rewrite — upstreams register their own `/api/v1/...`.
Everything is rate-limited per IP (`RATE_LIMIT_PER_MINUTE`, default 600;
`RATE_LIMIT_BURST`, default 60 — sized for a browser, where one page load is
eight or so requests). Auth split:
- Public: auth login/register, GET listings, GET search, categories/locations taxonomy,
  media reads (`GET /api/v1/media/{id}[/{size}]` serves image/video bytes; `/meta` stays JWT).
- JWT: listing writes, media upload, conversations REST, recommendations, me/viewed.
- JWT + ADMIN: trust scores (`GET /api/v1/trust/listings/{id}`); trust suggest is any-authed
  (as is `POST /api/v1/trust/suggest/{id}/accepted`, the seller saying "I kept it").
- JWT: `me/saved-searches` (+ `/{id}`), `me/recent-searches` (+ `/forget`), `me/devices`
  (+ `/{token}`), `me/notification-prefs`.
- `/api/v1/auth/` is a PUBLIC gateway catch-all on purpose: auth-service applies
  its own middleware, and the routes that act on the caller's account (`me`,
  `password`, `verify-email/resend`, `email`, `providers/*`, and the two phone
  routes `phone/request` + `phone/verify`) each gate themselves. A new authed
  auth route therefore needs the middleware in `services/auth-service/cmd/main.go`,
  not a gateway pattern.
- Public: `GET /api/v1/search/similar?id=` (the listing page's row) and
  `GET|POST /api/v1/notifications/unsubscribe?token=` — the second is followed from an
  inbox, so the signed token in the query IS the credential.
- WebSocket exception: `GET /api/v1/ws?token=` proxies WITHOUT gateway auth
  (WS can't set headers); messaging-service validates the token itself.

## Taxonomy & attributes

- Listings reference `category_id` + `location_id`, never free text. `locations`:
  unified table, type `country|county|city|neighbourhood` (country → 21
  Croatian counties → 128 cities → neighbourhoods); neighbourhoods are children
  of cities (small cities have none); lat/lon live on the location row, coords
  resolved by JOIN.
- Category attribute schemas are DATA, not code: `seed/category_attributes.json.enc`
  (AES-256-GCM; passphrase in gitignored `.env` as `SEED_PASSPHRASE`) is the source
  of truth; the `seed-taxonomy` container (compose profile `seed`, built from
  `services/listings/Dockerfile` target `seed-taxonomy`) decrypts + upserts them and
  publishes a full-snapshot `taxonomy.changed`. Listings Create/Update validate
  attributes against the resolved inherited schema (required present, no unknown
  keys, type-checked); `GET /api/v1/categories/{id}/attributes` exposes it.
  Re-running converges: attribute keys and whole categories missing from the
  seed file are pruned (a category is kept while listings or model catalogs
  still reference it). **The snapshot it publishes is read back from the
  DATABASE, not from the file**: a kept category the file no longer defines must
  still reach the search consumer, or its listings cannot be routed and land
  silently in the legacy fallback index (found via `make verify-search`).
- Manufacturer/model catalogs (`manufacturers` → `models` [+ `engines`] tables +
  the `category_manufacturers` join) are seeded by the SEPARATE `seed-vehicles`
  command from `seed/catalogs/<categoryId>/*.json.enc` — per-category model
  catalogs (only cars, phones and laptops ship models today). The file's
  DIRECTORY pins the category, so a manufacturer spanning several categories
  (Apple → phones + laptops, Honda → cars + lawn-mowers) ships one model file
  per category. Car files carry generations/engines (trimmed
  vehicle-makes-models data, ODbL — see `seed/README.md`; honda/samsung/xiaomi
  are curated in-house because those brands also span other categories);
  phones/laptops catalogs are curated in-house and models only; the `engines`
  table stays vehicle-only.
  Categories that only need a brand picker (televisions, tools, white goods,
  watches, motorcycles, boats, the commercial-vehicle leaves
  vans-transporters/trucks/buses/trailers, ...) ship NO model files — the
  curated category_manufacturers mapping is
  their only source: `UpsertCategoryManufacturers` registers listed brands
  that have no model file anywhere as manufacturer-only rows (brands with
  model files keep their file's group). Every `models` row carries its
  `category_id`; model lists are always resolved per category. Engine column
  names mirror the category_attributes keys (`fuel`, `gearbox`,
  `drive_type`, `engine_size_cm3`, `power_hp`, `cylinders_count`,
  `consumption_l100`, `torque_nm`) with values normalized to the Croatian
  enums at seed time. Sell-page auto-fill: picking a make fills `brand`
  immediately when the category has no models; picking a model fills
  `brand`/`model` (phones, laptops); picking an engine adds the spec
  columns (cars). Public read API:
  `GET /api/v1/categories/{id}/manufacturers`,
  `GET /api/v1/categories/{categoryId}/manufacturers/{manufacturerId}/models`,
  `GET /api/v1/models/{id}/engines`.
- Search: ONE Meilisearch index per top-level category; the consumer types
  attributes and routes docs to their root-category index; global search fans out
  via federated MultiSearch, sending attr filters only to indexes exposing that key.

## Conventions

- **Module split:** services import shared code as `github.com/fv-fer/emptio/internal/...`
  via a `replace` directive; never copy shared code into a service. Deps go in the
  correct module's `go.mod` (they are separate; `internal/go` carries avro/pgx/kafka/jwt/redis/minio/meili).
- **One file per noun, and the noun is the same at every layer.** `model/saved.go`
  ↔ `repository/saved.go` ↔ `service/saved.go` ↔ `tests/service/saved_test.go`. An
  area is a *thing* (a listing, a taxonomy, a saved listing, a reservation, a
  report, a sale), never a *kind* — there is no `model.go`, `crud.go`,
  `service.go`, `types.go`, `helpers.go` or `utils.go`, because "everything else"
  is the file that grows: `crud.go` reached 1,402 lines that way, and the old
  "postgres.go + crud.go" rule is why every new area had to either grow it or
  break the rule. Four names are load-bearing and stay: `repository/postgres.go`
  (struct, constructor, `Close`), `repository/sql.go` (the canonical select column
  list, its scan order, the `*Param` helpers — every read that returns the entity
  goes through it), `model/<noun>.go`, and `handler/http.go` (one per service: the
  HTTP layer is a translation table, not a domain). `make check-nouns` fails when a
  file under `internal/` is named for a kind, and `make check-layers` fails when a
  layer imports across a boundary it must not.
- **Two services that must produce the same bytes share the code AND an
  anti-drift test on both sides** (`internal/pkg/listingstate`, `cardattrs`). Two
  services with merely similar-looking code keep their own copy: sharing code that
  does not have to agree is a coupling, not a deduplication.
- **Repository:** `postgres.go` is the struct, the constructor and `Close` —
  **no DDL**. The schema lives in `services/<svc>/migrations/`, applied by the
  one-shot migrate tool (`make migrate`); the constructor only *checks* that the
  database is up to date and refuses to start when it is behind
  (`internal/pkg/migrate`). See `docs/adr/0006-schema-migrations.md`.
- **Schema change = a migration file**, never an edit to Go and never an `ALTER`
  added to a slice: `make migrate-new SVC=listings NAME=add_foo`, write the
  `-- +goose Up` half, `make migrate`. An applied migration is immutable — the
  tool records a checksum per applied file and refuses to run when one changed.
  Forward-only in production (the `Down` half is for dev).
- **Layer interfaces:** handler defines its own `Service`; service defines
  `Repository`/`Publisher`/`Storage`/`Processor`; publisher abstracts `kafka.Writer`
  as `MessageWriter`. Mocks live next to tests, not in prod packages.
- **Errors:** service returns `*AppError{Code, Message, Status}`; handler maps via
  `errors.As` → `HTTPStatus()`. `ErrInvalidInput` is a constructor — match with
  `errors.As`, never `errors.Is`. Fixed-message errors (`ErrNotFound`, `ErrConflict`)
  are sentinels.
- **Events:** one Kafka topic per event type, 3 partitions, key = entity id with
  hash balancer. Payload is **Avro in Confluent wire format**
  `[0x00][4-byte schema ID][binary]` via `sharedavro`; publisher registers
  `{topic}-value` / `{topic}-key` subjects at startup. **New schema fields go at
  the END of the record only** (consumers decode with their own embedded copy),
  and the payload builder in `internal/publisher` must name every one of them —
  a field left out does not error, Avro fills the schema default and the
  consumer silently sees the default instead of the value.
- **HTTP:** JSON `{"code","message"}` errors, 400/404/405/409/500; no trailing-slash
  handlers; Go 1.22 method-qualified mux patterns. **Listing lifecycle** (details in
  README): six stored
  states `active | sold | expired | paused | suspended | removed` (`archived` is
  retired; a *seller's* holiday is `paused`, a *moderator's* review is
  `suspended` — never the same word). Visibility is decided by a stored deadline
  compared at query time (`visible_until`), in Postgres and in Meilisearch, so an
  expired ad disappears with every worker down; a 60 s sweeper in the listings
  daemon (`LISTINGS_SWEEP_INTERVAL`, 0 = off) only makes the stored status agree
  with it and republishes the change. `PATCH /listings/{id}` is a **partial**
  update and a published listing accepts only `price_cents` + `description`
  (anything else → 409); `POST /listings/{id}/renew` republishes an expired one;
  `PATCH /listings/{id}/moderation` is admin-only and has no UI yet. Selling:
`POST /listings/{id}/sale` marks it sold and may name the buyer the seller picked
from their own conversations, `POST /listings/{id}/confirm-sale` is that buyer's
confirmation (403 for anybody else) and publishes `sales.confirmed`, which
auth-service turns into one verified sale per DISTINCT buyer; a sold listing is
**not** manually removable (it expires off the board via the retention pass) and a
seller may take down at most **5 listings per 30 days**.
- **Brand vs project:** the PRODUCT has a name (`BRAND_NAME` in
  `frontend/packages/i18n/src/index.ts`) and a mark (`apps/web/lib/brand.ts`,
  `app/icon.svg` + the generated `app/icon.tsx` / `app/apple-icon.tsx` /
  `app/opengraph-image.tsx`, and `frontend/scripts/brand_assets.py` for Expo).
  The PROJECT is `emptio`: repo, Go module paths, `@emptio/*` packages, Docker
  image names, compose services, database names, Kafka topics and Prometheus jobs
  are never renamed after the brand. Every user-facing string builds the name from
  `BRAND_NAME` — a hardcoded "© emptio" survived one rename already and had to be
  hunted down. There are exactly TWO spellings to keep in step, because the web
  app is TypeScript and the letters are Go: `BRAND_NAME` in
  `frontend/packages/i18n` and the `BRAND_NAME` env var (same default, used for the
  letters' copy and their From display name, which falls back to it unless
  `MAIL_FROM_NAME` overrides it).
- **UI copy:** no raw ids, hashes or ISO timestamps in anything a person reads. A
  value with no human form — a listing id, a conversation id, a `created_at` — does
  not belong on the screen; dates go through `formatDate` / `formatDateShort` /
  `formatTime` in `@emptio/i18n`, which is also why every date in the app looks the
  same. Two separate "there are random letters here" reports came from exactly this
  (a truncated listing id after *objavljeno*, a truncated conversation id in the chat
  list), so if a new screen needs an identifier to explain itself, it needs a better
  label instead.
- **A session carries claims, not lookups.** The access token holds `ev` (address
  confirmed) and `ver` (token version) and the services gate on the CLAIM, so
  anything that changes the account behind a live session has to trade the token
  in: `/verify-email` calls `refreshSession()` after the link succeeds, or the
  person confirms their address and is still refused a publish for fifteen
  minutes. `refreshOnce` in `apps/web/lib/gateway.ts` is that exchange — it also
  runs after a 401, so several components expiring together cost one call.
  **The client now repairs this by itself**, which matters because the letter's
  link is often opened somewhere else: the two gated writes (publish a listing,
  message a seller) answer with the code **`email_unverified`**
  (`sharederrors.ErrEmailUnverified` — a 403 deliberately NOT the generic
  `forbidden`), and `client.request` reads that code as "trade the token in and
  try the same call once more". So somebody who confirms their address while
  signed in can publish or send straight away, with no sign-out. If the retry is
  refused as well the address really is unconfirmed, and the service's own
  sentence is shown: the listing's message box and the chat composer both print
  `err.serverMessage` rather than a generic line, because a 403 whose reason never
  reaches the screen is indistinguishable from a broken site.
- **The letters' copy lives in files, not in Go, and one service owns them.**
  `services/notification-service/internal/templates/<purpose>/{subject.txt,body.txt,body.html}`
  (+ optional `push.txt`) — one directory per letter (`verify_email`,
  `reset_password`, `change_email`, `wrong_provider`, `search_alert`, `verify_phone`),
  embedded with `//go:embed` and filled by `templates.Render`. **`body.txt` is the
  only required file**: a subject is an inbox line and the HTML half is the rich
  body, so `verify_phone` — an SMS, one short line — ships neither, and inventing a
  fake `subject.txt` for a text message would be three files pretending to be one.
  The strictness that matters moved into a test, which asserts the e-mail purposes
  still have both.
  **A page is not a letter, and the same package holds both.**
  `internal/templates/pages/*.html` (today one file, `unsubscribe`) is HTML the
  service SERVES rather than sends: an HTTP response to a click, read by a browser,
  which is why it does NOT go through `layout.html` (that shell is tables and inline
  styles because Outlook strips `<style>` — everything a browser page must not do)
  and why it carries its own `<style>` block with both colour schemes. What the two
  halves share is the rule that puts them in one package: **the files decide what is
  said, the code decides only which one to say.** The handler passes a
  `templates.Outcome` and never a sentence — the empty-looking copy in `http.go` came
  from the version that passed strings — and `templates.Page`/`HasPage` are the
  letter loader's counterpart (`Has("pages")` is false: a page has no `body.txt`, so
  it can never be sent as a letter).
  The FILES decide what a letter says;
  the caller decides who gets it and which link it carries, and for the auth letters
  that is auth-service (`internal/publisher/notifier.go`), which mints the token,
  builds the link and publishes `notifications.requested`. auth-service has no SMTP
  dependency at all any more — `internal/notify/` is gone, and
  `notification-service/internal/mail` has exactly one caller. The HTML half is
  `html/template`, so
  escaping is contextual and a name containing `<` cannot break the markup; the
  text half is `text/template` and escapes nothing, correctly. Three rules that are
  easy to break: the subject is **trimmed** before it becomes a header (a stray
  newline would be Q-encoded and show as `=?utf-8?q?…`); the shell is
  tables-plus-inline-styles because Outlook has no layout engine and most clients
  strip `<style>` — the small `<style>` block only adds mobile padding and a dark
  theme for clients that honour it; and **SMS copy stays ASCII and short**, because
  one Croatian diacritic (č, ć, ž, š, đ) switches the whole message from GSM-7
  (160 characters per segment) to UCS-2 (70) and doubles the bill. Phrase the SMS so
  no diacritic is needed rather than misspelling the word: `verify_phone` says
  "Ako niste vi, zanemarite ovu poruku", which is correct Croatian *and* pure ASCII.
- **Anything that sends must be idempotent.** Kafka is at-least-once, so a consumer
  restart re-delivers; notification-service claims the request's `dedupe_key` in
  `notification_log` (UNIQUE) BEFORE sending, and a conflict means "already handled".
  A new letter must therefore arrive with a key that identifies the logical message —
  the auth letters use the token's hash, which makes even a duplicated publish
  harmless. **A 6-digit phone code is the exception, and for the opposite reason**:
  its key is the request id, because a code REPEATS across people by design (a
  million possibilities, thousands of codes a day) and a key built from it would make
  the second person's code look like a redelivery of the first and DROP the message.
  The request id still makes a redelivered event harmless; it just does not pretend
  two people's codes are the same message.
- **Preferences and rate limits are the service's rules, not the caller's.**
  `kind` is derived from the template (`model.KindFor`), never sent by the producer: a
  caller that could label a verification letter "search_alert" could bypass the switch
  that turns alerts off. Transactional mail has no switch and no quiet hours.
- **Windows and rate limits are different columns.** `last_checked_at` is what "new"
  means for a saved search (and the promise that setting a reminder does not mail the
  backlog), `last_alerted_at` is the one-letter-per-five-minutes limit. Serving both
  with one column made a brand-new reminder wait five minutes before its first look —
  the exact window somebody sets a reminder to watch.
- **Logging:** `log/slog` JSON handler; publish failures logged, not fatal
  (publish-after-commit; outbox deferred deliberately).

## Pitfalls

- **Meilisearch geo:** `_geoRadius` needs a `_geo` object (`{"lat":..,"lng":..}`) in
  documents AND `_geo` in the index's filterable attributes — plain lat/lon fields don't match.
- **Generated avsc copies:** `internal/go/pkg/avro/schemas/*.avsc` are gitignored —
  edit `schemas/` and run `make gen-schemas` (Dockerfiles and CI regenerate them too).
- **Topics are not auto-created** (Redpanda auto-create off). Add new/DLQ topics to
  `TOPICS` in the Makefile and run `make up`/`make topics`. After a redpanda restart
  you may see transient `topic partition has no leader` — restart the service container.
- **Publisher startup fails** (main exits) if the schema registry is unreachable —
  redpanda must be healthy before services start.
- **Redpanda SR registration needs `/versions`:** POST `/subjects/{subject}` alone
  404s; `EnsureSubject` uses `/subjects/{subject}/versions`.
- **pgx nil slices insert as NULL** — normalize nil `[]string`/maps to empty before
  persisting into NOT NULL columns.
- **Taxonomy FK violations:** unknown category_id/location_id → Postgres 23503,
  mapped to ErrInvalidInput "unknown category_id or location_id".
- **MinIO presigned URLs** carry the configured endpoint host (`minio:9000` inside
  compose) — valid on the docker network, not from the host browser.
- **Consumers at FirstOffset** replay topic history on first start (including legacy
  non-Avro messages) — they land in DLQ once, then the group commits past them.
- **The search index is a projection, and Meilisearch excludes documents whose
  filtered field is missing.** Every listing document carries `hidden`,
  `hidden_until` and `visible_until` with 0-defaults for exactly that reason, so
  after any change to the projection run `make republish` (one document per
  non-removed listing) and check with `make verify-search` (counts rows vs
  documents per root category, exits non-zero on drift). `make republish` and
  `make sweep` build their image first on purpose — a stale one-shot publishes
  the previous record shape.
- **A filter needs the field to be FILTERABLE, and the field to be filtered on
  needs to exist in the document.** Meilisearch answers "Attribute `x` is not
  filterable" and drops the whole query — a 500 with no clue in the service log,
  which is how `GET /api/v1/search/similar?id=…` first failed: `id IN [...]` against
  an index that never declared `id` returned a 500, not an empty row. `baseFilterable` in
  `services/search-service/internal/consumer/consumer.go` is the list; adding to it
  takes effect on the next service start (the client re-applies index settings) and
  needs no republish when the documents already carry the value.
  **Deleting an index by hand leaves it WITHOUT those settings**: the consumer
  configures them only when it applies a taxonomy snapshot (`EnsureIndex` on
  `taxonomy.changed` and at startup), so the next `AddDocuments` recreates the
  index bare and every search answers 500 (Meilisearch rejects the filter) until
  they come back. After wiping the projection, restart search-service — or re-run
  `make seed-taxonomy`, which republishes the snapshot.
- **A title is not a query: in Meilisearch a query is a FILTER.** Relevance can
  only rank documents the query already matched, and a document matching NONE of
  its terms is never returned — so `GET /api/v1/search/similar` sending the
  listing's own title as `q` produced an EMPTY row in a category with three cars
  ("Renault Megane, 2019." beside a Mercedes-Benz and a Ford), because the words
  that make a title unique are exactly the words no other listing has. It looked
  healthy only while the test listings shared a word ("EmailGate listing" beside
  "EmailGate probe 2"). `Similar` now runs a LADDER of passes — leaf+band with the
  title, leaf+band, leaf alone, the root's index with the band, the root alone —
  merging each BEHIND the ones before it and stopping as soon as the row is full,
  and the row's floor is 2 rather than a rail's four: a category with three
  listings has two similar ones, and the band is a preference, not a promise (a
  pass with no query orders by `created_at:desc` — with nothing to rank by,
  newest first is the marketplace's own default).
- **The vision model is a SECOND MACHINE, and it is optional.** Everything about
  the feature has to be true when it is off: `VISION_URL` empty ⇒ a nil client ⇒ the
  title heuristic answers. A timeout, a 503 from a busy GPU and an unreachable host
  are all the same thing to a seller (a slightly worse suggestion), and an answer
  naming a category the server was not offered is DISCARDED, not trusted. `vision/`
  holds the half that runs there; `--backend stub` is how the platform side is
  tested without a GPU.
- **The model server takes the token two ways.** `X-Vision-Token` (its own client
  and docs) and `Authorization: Bearer` (what the Go client and every HTTP library
  default to) — a mismatch here is a 401 that looks like a broken model.
- **A metric family with no samples is not exported.** That is deliberate (a
  `metric{} 0` line makes a panel look like it has data), which also means
  `trust_category_suggestions_total` only appears after the first suggestion —
  and `trust_vision_up`/`trust_vision_configured` together are what distinguish
  "the feature is off" from "the model machine is down".
- **coder/websocket rejects cross-origin by default** — a browser WS client sends
  `Origin`, which must match the request Host or a pattern in `AcceptOptions.OriginPatterns`,
  else 403. messaging-service's `GET /api/v1/ws` uses `InsecureSkipVerify` (handshake is
  JWT-gated before Accept; stack CORS is allow-all) — keep that in mind if the endpoint
  is ever exposed unauthenticated.
- **Multiple `go.mod` files** (one per service + `internal/go`) — `make tidy` touches all.
- **A 6-digit code needs a slow hash, and a pepper is not it.** `auth_tokens.token_hash`
  is a SHA-256 for the link flows (256 bits of entropy: nothing to brute-force) and
  **bcrypt for `verify_phone`**, because a million possibilities makes a digest of the
  code reversible in under a second from a database dump. The consequence to remember:
  **a bcrypt hash cannot be looked up**, so the phone flow finds its row by
  `(user_id, phone, purpose)` — `LivePhoneToken` — instead of by hash, and compares
  with `bcrypt.CompareHashAndPassword`.
- **`model.NormalizePhone("")` returns `("", true)`** — empty means "clear the number"
  on a settings screen, which is right there and catastrophic anywhere a code is sent.
  Both phone endpoints therefore refuse an empty normalized number explicitly; do not
  drop that check when copying the pattern.
- **A CHECK constraint cannot be altered in place.** A `CHECK` is part of the
  table definition, so widening it (adding `verify_phone` to the `auth_tokens`
  purpose set) needs `DROP CONSTRAINT` + `ADD CONSTRAINT` in a migration — the
  one change that is not `ADD COLUMN`. Without the drop, an existing database
  accepts the new column and rejects the row (Postgres 23514, "violates check
  constraint"). `0001_init` writes the constraint once, so this is what a FUTURE
  change to it looks like.
- **A service refuses to start when it is behind, and that is not a bug.** The
  error names `make migrate`. `make up` runs the one-shot migrate container before
  any service starts (`depends_on: service_completed_successfully`), so this is
  usually a sign that the schema was changed while the stack was up.
- **An applied migration is immutable.** Editing `0001_init.sql` after it has run
  anywhere makes the tool refuse to continue (it records a checksum per applied
  file): add `0002_...` instead. This is also why a database that predates the
  migrations has to be rebuilt once — `make db-reset` — rather than migrated.
- **One live code per ACCOUNT, not per number.** `CreateToken` retires the unused
  tokens of the same purpose for that user, so asking for a code for a second number
  kills the first number's code. That is deliberate (one live secret per account at a
  time) and it is why "verify the old number" after asking about a new one fails.
- **Everything about the SMS is optional, including the phone field.** `SMS_URL` empty
  ⇒ `Unconfigured{Kind:"sms"}` ⇒ a permanent "sms not configured" in the delivery log
  and no request retried three times. The rest of the platform is unchanged: a
  verified phone gates nothing today, so a deployment without a gateway loses a badge,
  not a feature.
- **The SMS channel speaks ONE HTTP contract**, not a vendor SDK:
  `POST {SMS_URL}` with `{"to","from","body"}` and `Authorization: Bearer` when a token
  is set, reading an optional `{"id"}` back. The development simulator
  (`make sms-dev`, `@relay-works/sms-dev`) implements exactly that, which is the point
  — the path a code takes locally is the path it takes in production. Twilio (form
  encoding + Basic auth) or Infobip (nested JSON) need an adapter behind
  `channels.SMSSender`, and nothing else changes. 4xx is permanent EXCEPT 408 and 429,
  which mean "later" — retrying a rejected number three times is waste, dropping a
  rate-limited one is a code nobody receives.
- **The site and the API are two origins, and `APP_BASE_URL` is only the first.**
  The site (`APP_BASE_URL`, :3000) renders pages; the gateway (`API_BASE_URL`,
  :8080) answers `/api/v1`. The one-click unsubscribe link points at a **page the
  API serves**, and it used to be built from `APP_BASE_URL` — so every alert letter
  carried `http://localhost:3000/api/v1/notifications/unsubscribe?token=…`, which
  Next.js answers with its own 404 (the web app has no `/api` rewrite, and the
  browser reaches the gateway directly through `NEXT_PUBLIC_GATEWAY_URL`). Nothing
  logs that: the link is in a letter, and the person who clicks it is the only one
  who sees it. The same rule is why that page's link back to the account settings is
  absolute (`APP_BASE_URL/account`): served from the API's origin, a relative
  `/account` resolves to the API, where no such route exists.
- **A newline in a header is header injection, not an encoding detail.** Go's
  `net/smtp` guards the ENVELOPE (`validateLine` on MAIL/RCPT); the headers are
  written by hand in notification-service's `internal/mail`, where `To: %s` with an
  address containing `\r\n`
  ends the line and starts a new header — a probe produced a real `Bcc:` nobody
  wrote. Fixed twice over: `mail.buildMessage` now refuses a recipient
  `net/mail.ParseAddress` rejects, and `encodeHeader` Q-encodes any value that is
  not printable ASCII (`headerSafe`), because "7-bit" and "safe" are different
  tests. The source of such an address was registration accepting anything with
  an `@`; `service.validEmail` is now the parser plus an equality check against
  the parsed address.
- **`color-mix` in oklch rotates the hue** when the second colour is an opaque
  neutral, because oklch interpolates hue along the shorter arc: `--danger` (hue 27)
  45% + `--border` (hue 255) comes out **magenta** (314), `--sun` (95) 55% +
  `--border` → **teal** (167), and `--success` (152) 9% + `--surface` (0) → **pink**
  (14). The old `color-mix(in oklch, var(--danger) 35%, var(--border))` on
  `.form-error` painted a purple border, and the verify banner's yellow had a cyan
  one. Tint toward white or a neutral in **`srgb`**, which keeps the hue; mixing
  with `transparent` in oklch is safe (alpha only). Verified in Chromium —
  the note in `frontend/packages/tokens/css/tokens.css` has the numbers.

- **A deadline is compared where it is READ, and a derived state is never
  stored.** `reserved_until`, `visible_until` and `paused_until` are all the same
  idea: the column is the fact, every reader (Postgres, the listing payload, the
  search hit, the chat freeze) compares it against its own clock, and a job only
  makes the stored row AGREE. Two consequences worth keeping: a search document
  carries raw deadlines and `internal/pkg/search.DecorateHits` derives `state`
  on every hit at read time (a `state` word baked in at projection time goes
  stale the second a hold ends), and `internal/pkg/listingstate` is the ONE
  derivation both services call.
- **Adding a derived state breaks every guard that asked `state == "active"`.**
  When `reserved` joined the union, a seller could no longer mark a held listing
  sold (the transition asked for `active`) — the kind of bug a union type catches
  at compile time in TypeScript and does not in Go. `service.onOffer(state)` is
  the answer for "is this still on the board": it means `active` **or**
  `reserved`.
- **A producer that knows an account and not an address asks for a letter with an
  empty `to`.** The notification service resolves the address AND the recipient's
  name from `user_contacts`, and `subject_user_id` becomes `SubjectName` (the
  other party) — no service keeps its own copy of people's addresses, and no
  letter ever prints an id.
- **`model.KindFor` defaults to `auth`**, so a purpose nobody mapped is silently
  transactional: no switch, no cap, no unsubscribe link. Every letter on disk is
  named in `tests/model/kind_test.go` with the kind it is supposed to have; a new
  letter without an entry fails that test rather than shipping unseen.
- **A saved listing is a reference to a listing, not a query.** The rows live in
  listings-service beside the listings they point at (a saved *search* is a query
  and belongs to search-service), the page reads them through the ordinary JOIN,
  and the index keeps its visibility filter — which is why the saved page needs
  no snapshot table and never touches Meilisearch. `card_attrs` exists on the
  listing payload for the same reason: a card must look the same whichever
  service answered it, and `internal/pkg/cardattrs` is the one implementation
  (the anti-drift test runs on BOTH sides, asserting the same three pairs).
- **A heart count is COUNTED, and it is the one saved read that is public.**
  `saved_listings` is the only place a save exists, so `SaveCounts` counts ROWS
  for the ids a page is rendering (one grouped query, served by
  `idx_saved_listings_listing`) and answers 0 for an id nobody saved rather than
  omitting it — which is what lets a client zip the answer onto its cards. WHO
  saved a listing stays private (`GET /me/saved-listings/ids`, behind auth); HOW
  MANY did is the listing's own standing, identical for every reader, which is
  why `GET /api/v1/listings/save-counts` carries no token and a signed-out
  visitor's cards show it too. It deliberately does NOT ride into the search
  document the way `views` does: a counter pushed through `listings.updated`
  would be a second copy of the number (able to disagree with the listing page
  after any lost publish, which this repo accepts by design) and would re-score
  the listing in trust-service on every heart click. The price is one extra
  batched request per page of cards — `SavedListingsProvider` coalesces every
  card's announcement into ONE call, for counts always and for hearts only when
  signed in — and "sort by most saved" is impossible by construction instead of
  wrong.
- **A projection that can only ever be too permissive is a design choice.** The
  messaging freeze reads listings.reservation_changed into one row per listing,
  the row's meaning is its deadline, and a read that FAILS allows the write and
  logs it: a listings outage must not become a chat outage.

## Agent tooling

Shared, secret-free MCP config for every major agent tool — all reference the
same servers (context7 docs lookup, playwright/chrome-devtools browser control,
github):
- `opencode.jsonc` — OpenCode (GitHub server uses `{env:GITHUB_PERSONAL_ACCESS_TOKEN}`)
- `.mcp.json` — Claude Code project scope (`${GITHUB_PERSONAL_ACCESS_TOKEN}` expansion)
- `.cursor/mcp.json` — Cursor (`${env:GITHUB_PERSONAL_ACCESS_TOKEN}` interpolation)
- `CLAUDE.md` / `.cursor/rules/agents.mdc` — pointers so those tools discover AGENTS.md

No token is committed: export `GITHUB_PERSONAL_ACCESS_TOKEN` in your shell
(documented in `.env.example`; `.env` holds the real value and is gitignored).

## graphify

This project has a knowledge graph at graphify-out/ with god nodes, community structure, and cross-file relationships.

When the user types `/graphify`, use the installed graphify skill or instructions before doing anything else.

Rules:
- For codebase questions, first run `graphify query "<question>"` when graphify-out/graph.json exists. Use `graphify path "<A>" "<B>"` for relationships and `graphify explain "<concept>"` for focused concepts. These return a scoped subgraph, usually much smaller than GRAPH_REPORT.md or raw grep output.
- Dirty graphify-out/ files are expected after hooks or incremental updates; dirty graph files are not a reason to skip graphify. Only skip graphify if the task is about stale or incorrect graph output, or the user explicitly says not to use it.
- If graphify-out/wiki/index.md exists, use it for broad navigation instead of raw source browsing.
- Read graphify-out/GRAPH_REPORT.md only for broad architecture review or when query/path/explain do not surface enough context.
- After modifying code, run `graphify update .` to keep the graph current (AST-only, no API cost).
