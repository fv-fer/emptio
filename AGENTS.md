# emptio

Marketplace platform (willhaben/Njuškalo-style classifieds), grown bottom-up: one
working vertical slice at a time, no stubs. Backend: 7 Go microservices behind a
thin REST gateway (Go 1.23, Postgres 16 with per-service DBs, Redpanda + Schema
Registry, Redis, MinIO, Meilisearch, Prometheus/Grafana). `frontend/` is a pnpm
monorepo (Next.js web + Expo mobile) consuming the gateway.

**`infrastructure.md` is an aspirational target (Apollo GraphQL, Elasticsearch),
NOT what is built** — the real stack is a REST gateway + Meilisearch. Trust code
and README over that doc. Note: README references `docs/plans/…`, which does not
exist in the repo.

## Repo layout

```
services/              # 7 Go services, each its own go.mod + tests/
├── api-gateway/       # :8080 single public entry: JWT auth, rate limit, reverse proxy
├── auth-service/      # :8091 register/login/refresh/me, OAuth (Google/FB), users.created|updated
├── listings/          # :8092 CRUD + the six-state lifecycle (expire/sold/pause/suspend/remove), taxonomy + attributes, listings.*
├── search-service/    # :8093 consumes listings.* → Meilisearch; GET /api/v1/search (filters+geo)
├── media-service/     # :8094 multipart upload → FFmpeg WebP thumb/web/hd (720p/30s mp4 video) → MinIO
├── messaging-service/ # :8095 buyer↔seller chat: REST + WebSocket, Redis pub/sub fanout
└── trust-service/     # :8097 fraud score + live category suggest (trust.flagged, trust.category_suggested)
internal/go/           # shared module github.com/fv-fer/emptio/internal
└── pkg/{avro,config,logging,health,middleware,httphelper,errors,dbutil,idgen,serverutil,auth,kafka,redis,storage,search,media}/
schemas/               # canonical *.avsc event schemas (gen-schemas source)
seed/                  # encrypted seed data — categories/attributes, locations, per-category brand/model catalogs (*.enc only; plaintext never committed)
frontend/              # pnpm monorepo: apps/web (Next.js App Router, dev :3000), apps/mobile (Expo),
                       # packages/api (@emptio/api typed GatewayClient), packages/tokens, packages/i18n
docker/                # compose fragments: infrastructure.yml · services.yml · monitoring.yml
                       # (root docker-compose.yml only includes them)
monitoring/            # prometheus :9090 + grafana :3001 (admin/admin), dashboards provisioned as code
```

Payments deliberately deferred: `payments.*` topics exist in the Makefile but
there is no payments service or Stripe keys.

## Dev environment

```bash
make setup   # first boot: infra -> dbs/topics -> services -> seed-taxonomy + seed-vehicles (idempotent; needs SEED_PASSPHRASE in .env)
make up      # rebuild + start everything (--wait), create dbs/topics
make down | make ps | make logs | make clean   # clean also wipes volumes
```

- Ports: gateway :8080, auth :8091, listings :8092, search :8093, media :8094,
  messaging :8095, trust :8097, postgres :5432, kafka :9092, schema registry :8081,
  Console :8082, redis :6379, minio :9000/:9001, meili :7700, prometheus :9090, grafana :3001.
- Host needs no Go toolchain for runtime — everything builds/runs in containers.
- Env defaults in `internal/go/pkg/config/config.go` work against localhost;
  `.env.example` documents all vars. `PG_PASSWORD` only applies on first volume init.
- If postgres isn't running, service startup fails hard (`repository:` error in logs).
- Metrics: every service exposes `/metrics` auto-registered by `serverutil.Run`.

## Build & test

```bash
make test       # go test ./tests/... -count=1 in internal/go (./...) + every service — NO infra needed
make test-repo  # repository tests only — requires make up (real PG); self-skip without TEST_DATABASE_URL
make build      # docker compose build
make tidy       # go mod tidy in internal/go + every service
make gen-schemas  # cp schemas/*.avsc internal/go/pkg/avro/schemas/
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
- JWT + ADMIN: trust scores (`GET /api/v1/trust/listings/{id}`); trust suggest is any-authed.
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
- **Repository:** `postgres.go` (struct + ctor + Close + idempotent `initSchema` DDL)
  + `crud.go`. No migration tool — evolve tables with
  `ALTER TABLE ... ADD COLUMN IF NOT EXISTS` in the queries slice.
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
  README + `docs/plans/account-settings-and-listing-lifecycle.md`): six stored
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
- **The letters' copy lives in files, not in Go.** auth-service's transactional
  e-mail is
  `internal/notify/templates/<purpose>/{subject.txt,body.txt,body.html}` — one
  directory per letter (`verify_email`, `reset_password`, `change_email`,
  `wrong_provider`), embedded with `//go:embed` and filled by `templates.Render`.
  `internal/notify/notify.go` decides who gets a letter and which link it
  carries; the files decide what it says, so a wording fix is a text edit and not
  a `fmt.Sprintf` with six arguments. The HTML half is `html/template`, so
  escaping is contextual and a name containing `<` cannot break the markup; the
  text half is `text/template` and escapes nothing, correctly. Two rules that are
  easy to break: the subject is **trimmed** before it becomes a header (a stray
  newline would be Q-encoded and show as `=?utf-8?q?…`), and the shell is
  tables-plus-inline-styles because Outlook has no layout engine and most clients
  strip `<style>` — the small `<style>` block only adds mobile padding and a dark
  theme for clients that honour it.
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
- **coder/websocket rejects cross-origin by default** — a browser WS client sends
  `Origin`, which must match the request Host or a pattern in `AcceptOptions.OriginPatterns`,
  else 403. messaging-service's `GET /api/v1/ws` uses `InsecureSkipVerify` (handshake is
  JWT-gated before Accept; stack CORS is allow-all) — keep that in mind if the endpoint
  is ever exposed unauthenticated.
- **Multiple `go.mod` files** (one per service + `internal/go`) — `make tidy` touches all.
- **A newline in a header is header injection, not an encoding detail.** Go's
  `net/smtp` guards the ENVELOPE (`validateLine` on MAIL/RCPT); the headers are
  written by hand in `pkg/mail`, where `To: %s` with an address containing `\r\n`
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
