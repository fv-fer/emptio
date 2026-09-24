# Events and the shared module

What `internal/go` is for: the event contract every service produces and consumes,
the consumer contract each one implements, and the packages that exist because two
services have to agree on the same bytes or the same word.

This is the companion to `docs/architecture.md`, one level down. Where that
document says which service owns what, this one says what the shared module
guarantees on their behalf — and what it deliberately does not.

> **The decisions are in `docs/adr/`.** The wire format is
> [0002](../adr/0002-kafka-avro-confluent-wire-format.md), the index is a
> projection is [0003](../adr/0003-search-index-is-a-projection.md), the
> deadline-compared-where-it-is-read rule is
> [0004](../adr/0004-deadlines-compared-where-they-are-read.md), `reserved` as a
> derived state is [0005](../adr/0005-reserved-is-a-derived-state.md) and the
> schema-as-a-migration-series is
> [0006](../adr/0006-schema-migrations.md). This document records what those
> decisions cost the code; it does not re-argue them.

## The flow at a glance

The picture below is the path of one event, from the transaction that produced it to the group that could not read it.

```mermaid
sequenceDiagram
    autonumber
    participant P as producing service
    participant R as Schema Registry
    participant K as Redpanda topic
    participant C as each consumer group
    participant D as that group DLQ
    P->>P: commit the write first
    P->>R: register the topic-value and topic-key subjects
    R-->>P: the four-byte schema id
    P->>K: publish in Avro Confluent wire format
    Note over P,K: a zero byte, the id, then binary
    K->>C: deliver at least once, in key order
    C-->>C: decode with its own embedded schema
    C->>D: a record that will not decode
    Note over D: it lands there once
```

---

## 1. The event contract

One Kafka topic per event type, named `<entity>.<event>` — `listings.created`,
`listings.status_changed`, `sales.confirmed`, `notifications.requested`. Three
partitions, key = the entity id with the hash balancer, so every event about one
listing lands on one partition and is ordered with respect to the others about it.
The topic list is `TOPICS` in the Makefile, because Redpanda auto-create is off: a
topic nobody added there does not exist.

The picture below is how one more field gets onto an event record.

```mermaid
flowchart TB
    A["one more field on an event record"] --> B["append it at the END of the record"]
    A --> C["never insert it in the middle"]
    C --> D["every field after it shifts"]
    D --> E["a consumer decodes with its own embedded copy"]
    B --> F["name it in the payload builder"]
    F --> G["edit schemas at the repository root"]
    G --> H["run make gen-schemas to embed the copy"]
    B --> I["a field the builder omits does not error"]
    I --> J["Avro fills the schema default"]
    J --> K["the consumer sees the default"]
```

### The payload

Avro in Confluent wire format — `[0x00][4-byte schema id][binary]` — on the value
**and** on the key. `internal/pkg/avro` owns both halves of that:

- `Encode`/`Decode` are raw Avro with no header — the layer the two below are built
  on, and the reason a call site has to say which one it means.
- `EncodeKafka`/`EncodeKafkaPrefix` prepend the five header bytes; `DecodeKafka`
  strips them and refuses a payload whose magic byte is not `0x00`, which is how a
  legacy non-Avro message becomes a decode error (and so a DLQ entry) rather than a
  misparse.
- `EncodeStringKey` wraps a plain entity id using the `{"type":"string"}` key
  schema, and `StringKeySchema()` is the document registered under
  `{topic}-key`. `NewPublisher` registers `{topic}-value` and `{topic}-key` in the
  registry at startup, through `/subjects/{subject}/versions` — POSTing to
  `/subjects/{subject}` alone 404s — and a process whose registry is unreachable
  fails to start rather than publishing bytes nobody can resolve.

`EnsureSubject` reads the subject's latest version first and re-registers when it
differs, so a producer always writes its current schema while older writers stay
resolvable through the registry. The comparison is **verbatim**: the registry hands
the schema back as a stringified JSON document, so a whitespace difference counts as
a difference. Re-registering an identical schema is harmless (the registry dedupes
by fingerprint), it is skipped only to avoid churn. `FetchSchemaID` is the call that
retries — 30 times, two seconds apart, for registry readiness — and `EnsureSubject`
is not; a caller that needs to tolerate a slow registry uses the former.

The `.avsc` files under `pkg/avro/schemas/` are **copies**, and they are gitignored.
Edit `schemas/` at the repository root and run `make gen-schemas`; the copy is what
gets embedded, so editing it directly is work that disappears.

**New fields go at the END of the record only, and the payload builder must name
every one of them.** Both halves are in
[ADR 0002](../adr/0002-kafka-avro-confluent-wire-format.md) and both are silent
failures when broken: a consumer decodes with its own embedded copy, so an inserted
field shifts every field after it, and a field the builder forgets does not error —
Avro fills the schema default and the consumer sees the default instead of the
value.

### The events themselves

Each schema accessor in `pkg/avro` carries the contract of its topic. The ones whose
reasoning is too long for the code:

- **`sale_confirmed_event`** (listings → auth-service) is the buyer's confirmation
  of a transaction. One `(seller, buyer)` pair is at most one verified sale, so a
  consumer must treat it as idempotent rather than as a counter bump.
- **`listing_reservation_event`** (listings → messaging) is a hold beginning, being
  answered or ending. Consumers key it by `listing_id` and treat it as a
  *projection*: the deadline it carries IS the fact, so a missed event can only ever
  be too permissive. See §3.
- **`listing_available_event`** is a **batch**: one hold ended on one listing and the
  people who saved it are told. It is its own topic rather than a bigger
  `listings.reservation_changed` because it is a different fact to a different
  audience — and because notification-service fans one event out into one e-mail
  plus one push per device, which is not something a state-change topic should
  carry. It has its own DLQ for the same reason.
- **`notification_requested_event`** is the one way anything asks for a letter, a
  push or an SMS: a typed envelope (channel, template, address, when, `dedupe_key`)
  around an **untyped map** of the letter's own fields. Untyped on purpose — a new
  letter then needs no schema-registry change, which is what makes letters cheap to
  add.
- **`search_alert_matched_event`** (search-service → notification-service) is a
  saved search's sweep result, batched so three new matches are one letter rather
  than three. **There is no `notifications.sent` event**: the delivery log already
  holds one row per attempt, and nothing consumed the topic.

### Publishing

`kafka.Publisher` writes one event type to one topic. The `kafka.Writer` it builds
deliberately has **no topic of its own** — the per-message `Topic` routes it, and
kafka-go rejects a topic set on both the writer and the message.

Its `BatchTimeout` is **25 ms**, not kafka-go's one-second default, and the reason is
that a publish here is *synchronous and inside somebody's request*. The default is a
throughput setting for producers that write in bulk; on this stack it made every
write that publishes wait a full second for a batch of one. Measured: `POST
/api/v1/listings` took 1.26 s, of which 1 s was this timer, and the reservation
writes — which publish two or three events — took two. `BatchSize` is unchanged, so
a burst still batches; it just flushes what it has instead of counting to a second.

**Publish after commit, and a failed publish is logged, not fatal.** There is no
transactional outbox; the cost is accepted by design and is why a counter pushed
through an event can disagree with the row.

---

## 2. The consumer contract

`kafka.ConsumerBase` is the shared half of every consumer: logger, DLQ writer, DLQ
schema id, consumer group and service name. `kafka.Run` is the simple loop — read →
decode (Confluent) → handle — for consumers that need nothing else.

The picture below is that shared loop, and the one rule that makes a second delivery harmless.

```mermaid
sequenceDiagram
    autonumber
    participant G as a fresh consumer group
    participant K as Redpanda topic
    participant H as the handler
    participant D as its own DLQ
    G->>K: read from FirstOffset
    K->>G: replay the topic, legacy non-Avro included
    G->>D: a record that will not decode
    Note over G,D: it lands there once
    G->>K: commit past it and carry on
    Note over G,K: delivery is at least once
    K->>G: the same record arrives a second time
    G->>H: handle it
    H-->>G: claim the key before acting
    Note over H: a redelivery is then harmless
```

- **A group that starts fresh replays history.** Consumers start at `FirstOffset`,
  so the first start of a group re-reads the topic from the beginning, *including
  legacy non-Avro messages*. Those fail to decode, land in the DLQ once, and the
  group then commits past them. This is expected, not corruption.
- **Delivery is at-least-once, so handlers must be idempotent.** Anything that sends
  or writes claims a key before acting.
- **A DLQ per consumer group**, never one shared topic: a message that poisons the
  indexer is not necessarily poison for the notifier. Names follow the group
  (`search-service-dlq`, `notification-service-alerts-dlq`,
  `messaging-service-reservations-dlq`, …) and every one of them is in `TOPICS` in
  the Makefile.
- **`WriteDLQ` re-wraps the poison value with a Confluent header** using the DLQ
  topic's own schema id, so console tooling can still decode what it finds there,
  and keeps the original key.
- **`Run` logs a failed handle and skips the message without committing the failing
  offset.** A service that wants a DLQ or a manual commit embeds `ConsumerBase` and
  writes its own loop rather than using `Run`.

---

## 3. Packages that exist because two services must agree

The rule from `AGENTS.md`: *two services that must produce the same bytes share the
code AND an anti-drift test on both sides.* Two services with merely similar-looking
code keep their own copy. `listingstate` and `cardattrs` are the two precedents;
`errors` is here for a related reason — it is a contract, and the party on the other
side of it is a client rather than another service.

The picture below is the decision that puts code in the shared module at all.

```mermaid
flowchart TB
    A["two services look alike"] --> B["do they have to produce the same bytes"]
    B --> C["yes - share the code"]
    B --> D["no - keep their own copy"]
    C --> E["carry an anti-drift test on BOTH sides"]
    E --> F["pkg/listingstate, the one derivation"]
    E --> G["pkg/cardattrs, the chips on a card"]
    D --> H["sharing code that need not agree is coupling"]
```

### `pkg/listingstate` — the one derivation

`StateOf(status, expiresAt, pausedUntil, reservedUntil, now)` is the single rule that
turns a stored status plus deadlines into the word a reader sees. Two services call
it: listings-service serves the listing payload and the saved page, search-service
badges a card that came out of the index. If they drifted, a card would say
"Rezervirano" in the grid and nothing on the listing page.

The derivation is **pure** — nothing in the package reads a clock, the caller passes
`now` — which is both what makes it testable against a pinned instant and what makes
the whole lifecycle correct with every worker down. That rule and the `reserved`
state are ADRs ([0004](../adr/0004-deadlines-compared-where-they-are-read.md),
[0005](../adr/0005-reserved-is-a-derived-state.md)); what matters here:

- Only three rows differ from their stored status. `active` past its deadline reads
  as `expired`; a `paused` listing whose holiday has ended reads as `active` again;
  an otherwise-active listing with a live hold reads as `reserved`.
- **Precedence is deliberate: expiry, then the hold.** And everything that is not
  active already — `sold`, `suspended`, `removed`, and a pause that has not ended —
  wins over the hold, because a hold on an ad that has since been sold is not a hold
  either.
- The recursion through `StatusActive` when a pause ends is there for the reader's
  sake: a seller cannot pause a listing that is reserved today, so the combination of
  a surviving hold and an ended pause is not reachable through the API.
- `StatusReserved` is the one **derived-only** state; no row is ever stored with it.
  `archived` is retired in favour of `removed` and has no constant at all — the
  database `CHECK` rejects it, and only the search consumer still understands the
  word, because it reads it in replayed topic history and deletes the document
  exactly as it does for `removed`.
- `Reserved(reservedUntil, now)` is the test the three readers of a reservation
  share: the derived state above, the messaging projection's freeze, and the search
  projection's badge. It is written the way `visible_until` is — the deadline IS the
  fact — so a missed event can only ever be too permissive, never freeze something
  forever.

### `pkg/cardattrs` — the chips on a card

`Keys` decides **which** attributes a card shows, `Pairs` decides **how** a value is
rendered. Everything else about a card belongs to the client.

It is shared because two writers produce those chips: search-service projects them
into the Meilisearch document (where the grid, the home rows, the map popups and the
similar rail read them) and listings-service renders them onto its own listing
payload (where the saved page, the recently-viewed row and the listing page read
them). **A card that says "2019 · 132.000 km" in the grid and nothing at all on the
saved page is the bug this package exists to prevent** — and it was a real one: the
recently-viewed row showed chips when you were signed in (it came from the index) and
none when you were not (it came from listings-service). `Pair` is one shape for both,
which is also what the `card_attrs` field means in the payload and in the document.

- **The curated list wins outright, unfiltered.** It is a human's decision about what
  matters in that category ("godina · kilometraža" for a car); a key in it that the
  schema does not define is simply one the listing never carries.
- Without a curated list, `Keys` falls back to up to three **searchable
  non-booleans** from the resolved schema, with booleans only as padding.
- **Rendering is deliberately the boring one.** A number keeps its raw form (the
  client formats it for the locale) and a boolean is `"true"`/`"false"`. `render`
  accepts both shapes a caller may hold — a typed value (float64/bool, from the
  consumer's typed attributes) and the raw string (from listings' `attributes`
  column) — and produces the SAME text for both, which is what makes the anti-drift
  test in listings-service meaningful: the same assertion runs on both sides, over the
  same three pairs.
- A value that cannot be rendered is dropped, not shown: a number that does not parse
  never becomes a chip that contradicts the filter it feeds, and `"km: "` on a card is
  worse than one chip fewer. No pairs is `nil` rather than an empty slice, so the
  field is absent from the payload and the document instead of present and empty.

### `pkg/errors` — the refusal contract

`AppError{Code, Message, Status}` is what a service returns and the handler maps to
a status via `errors.As`. `ErrInvalidInput` is a **constructor** (match with
`errors.As`, never `errors.Is`); `ErrNotFound` and `ErrConflict` are fixed-message
sentinels; `ErrConflictMsg`, `ErrForbidden`, `ErrEmailUnverified` and
`ErrListingReserved` carry a sentence.

Two codes exist so that a client never has to match on message text, and both are
worth their own paragraph:

- **`email_unverified`** is the verification gate (publishing a listing, sending a
  message) as a code of its own. It is a 403 like any other, but it is the ONE
  refusal a client can fix by itself: the address may have been confirmed since the
  access token was minted, and the token is what carries the `ev` claim — so the
  answer is to trade the token in and try the same call again, which is exactly what
  the web client does when it sees this code. The message text is Croatian and may be
  reworded.
- **`listing_reserved`** is the freeze: somebody else holds this listing, so no other
  buyer may open a thread about it or write in one that already exists. The seller is
  never refused — they own the ad and may owe the other buyers a sentence — and
  neither is the person holding it. The server refuses regardless of what the client
  renders; the client's own disabled compose box is a courtesy on top of a rule, never
  the rule.

`ErrForbidden` is the one 403 this product uses on purpose, because the caller is
identifiable and the action is theirs alone to take (only the named buyer of a listing
may confirm that sale). Ownership failures on somebody else's listing stay **404s**,
because those must not confirm that an id exists.

---

## 4. The search projection, from the shared side

`pkg/search` wraps Meilisearch behind one package so the engine can be replaced
without touching services. The index is a projection and never a source of truth
([ADR 0003](../adr/0003-search-index-is-a-projection.md)); two things the shared
code does are worth writing down, because both are silent when wrong.

**Visibility is a filter, and it is in every query.** `BuildFilterFor` puts it first
because it is the one term a new caller must never forget — recommendations, maps and
any future feed all go through here. The index keeps one document per non-removed
listing, so a hidden listing is *filtered*, not deleted:

| field | meaning |
|---|---|
| `hidden` | true for expired / paused / suspended — present in the index but not advertised |
| `hidden_until` | when a pause ends and the listing returns **by itself**; `0` means no auto-return exists (a suspension, or an expiry), and only a decision or a renewal brings those back |
| `visible_until` | when advertising stops for a listing that IS listed; `0` means "until the seller acts" (unlimited duration) |

A document written before those fields existed has neither, which is why
`make republish` is a required step of the release that introduced them: Meilisearch
excludes a document whose filtered field is *missing*.

**`state` is stamped at read time.** `DecorateHits` computes it on every hit from the
raw deadlines via `listingstate.StateOf` — never written into the document, because a
word baked in at projection time goes stale the second a hold ends, a pause runs out
or a deadline passes, leaving a card badged "Rezervirano" until the next event
happened to rewrite it. It rides on every hit anyway, for the cards' sake: the grey
treatment and the corner badge are drawn from it everywhere in the product, so a card
from the index has to look like a card from listings-service.

Three smaller facts the code carries:

- `allowedAttr` exists because a filter needs the field to be FILTERABLE *and* to
  exist in the document. An attribute filter is only sent to indexes that declare that
  key, so filtering by mileage on a global search does not fail the realestate index,
  which does not expose `attrs.mileage_km`. Nil means send every attr filter
  everywhere.
- `created_at` is a FILTERABLE numeric attribute on every index because a saved
  search's sweep asks "what is new since I last looked". Without it the sweep would
  have to fetch and sort a window and compare in Go, which silently misses listings
  whenever the window is smaller than a burst of publishes.
- `IncrementViews` reads the document before writing and skips a listing that is no
  longer in the index (archived and deleted since the view was recorded); an
  unconditional write would recreate a phantom document with no listing fields. The
  write goes through the update (merge) endpoint so the rest of the document survives,
  and a failure is the caller's to log — the view profile itself is unaffected.

---

## 5. The packages that are just infrastructure

None of these is the kind of contract §3 is about; they are small wrappers that keep
every service's `main` short and identical. Listed so nobody goes looking for a
deeper reason — and, where a piece of reasoning did not fit in the code, so it is not
lost.

- **`pkg/config`** loads everything from the environment, with defaults that work
  against the local compose stack. `GetenvInt`/`GetenvFloat` fall back to the default
  when a value is unparseable, because a typo in `MAIL_PORT` must not take a service
  down at boot. Two settings deserve their length: **`APIBaseURL` is a second setting
  rather than a reuse of `AppBaseURL`**, because the site (`emptio.hr`) renders pages
  and the API (`api.emptio.hr`) answers them, so a link that mixes the two is a link
  that 404s — the one place it is needed today is the unsubscribe link, which points
  at a page only the API can serve. And **`BrandName` is the product's name** while
  the project is `emptio`: the web app keeps the same value in front of the browser
  (`frontend/packages/i18n`, `BRAND_NAME`), the two must agree, and each side spells
  it once.
- **`pkg/serverutil`** bootstraps a service: config, the one log sink, signals, mux,
  `/healthz` `/ready` `/metrics`, the middleware chain in order (Metrics outermost, so
  it sees the final status that inner middleware, reverse proxies and the app wrote),
  and graceful shutdown. `newLogger` is the process's one log sink, named for the
  service so a line from a mixed-up container is still attributable: a service does
  not import a logger, it calls `Run`.
- **`pkg/health`** exports the Prometheus text format by hand — Go runtime gauges,
  HTTP request counters, plus `Counter`/`CounterVec`/`Gauge`/`Histogram` for domain
  metrics. There is no client library because the text format is already the contract
  the dashboards read. **A metric family with no samples is not exported**, which is
  deliberate (a `metric{} 0` line makes a panel look like it has data) and which is
  why a histogram with no observations writes nothing.
- **`pkg/middleware`** is CORS, request id, JSON content type, the request logger and
  the per-IP token bucket. Two details are load-bearing: the metrics wrapper must be
  the outermost handler, and **the rate limiter keys on the host, not on
  `RemoteAddr`** — the port differs for every new TCP connection, so keying on it as-is
  is not a per-IP limit at all. Each fresh connection was handed its own full bucket
  while the one connection a browser keeps alive drained alone, which is how ten
  reloads of a page that fires eight requests each ended in 429s.
- **`pkg/auth`** signs and validates the JWT pair and injects the identity into the
  request context. The claims are a *snapshot*: `ev` (address confirmed) and `ver`
  (token version) travel with the token so the gated writes do not call auth-service,
  which is why a person who verifies mid-session keeps the old claim until the access
  token refreshes — and why a password reset, which bumps `users.token_version`,
  makes every token issued before it stop being refreshable. `VerifiedFromContext`
  answers `present=false` for an unauthenticated request, which internal callers and
  tests legitimately are: the gate is about a KNOWN unverified person, not about the
  absence of a token.
- **`pkg/httphelper`** is the `{"code","message"}` error writer, the method guard,
  and the parse-your-query helpers. Nothing more.
- **`pkg/dbutil`**, **`pkg/redis`**, **`pkg/idgen`**, **`pkg/storage`** are
  constructors with a startup ping or a bucket check. `dbutil.InitSchema` is a
  leftover from the era when services built their own schema at start — the schema is
  a migration series now ([ADR 0006](../adr/0006-schema-migrations.md)) and nothing
  calls it; `dbutil.NewPool` is what every service uses.
- **`pkg/media`** is the ffmpeg pipeline: `image/*` becomes thumb (200) / web (800) /
  hd (1600) WebP, `video/*` becomes a poster frame plus an H.264 MP4 capped at 30 s,
  720p, 30 fps. `ProcessUpload` materializes the upload to a temp dir and hands back a
  cleanup func, and **callers must copy their outputs into storage before cleanup**.
- **`pkg/seedencrypt`** is the seed-file format: the `"emptio-seed-v1\n"` magic
  followed by `salt(16) || nonce(12) || AES-256-GCM`, keyed from a passphrase by
  PBKDF2-HMAC-SHA256 at 600k iterations. Only ciphertext is ever committed; the
  passphrase lives in the gitignored `.env` as `SEED_PASSPHRASE`. The format is
  deliberately tiny (stdlib plus `x/crypto/pbkdf2`) so the seeding containers and the
  host-side seed-crypt CLI share one code path.

---

## 6. `cmd/migrate` and `pkg/migrate`

The split, and the rules, are [ADR 0006](../adr/0006-schema-migrations.md).
`cmd/migrate` is the ONLY thing that changes a schema; `pkg/migrate` is what a
service calls at start to check it is not behind, and a service that cannot have the
shape it needs refuses to boot and names `make migrate` — the alternative is a
process serving 500s because a column is missing.

What the code adds to the ADR:

- **goose's own version table carries no checksum**, so `cmd/migrate` keeps
  `schema_migration_checksums` beside it. Without that table, editing a migration that
  already ran anywhere is invisible. A checksum is recorded for everything applied —
  including what was applied before this tool existed — because the row's meaning is
  "this is the file that produced the current schema", and from that point a change is
  detectable. The comparison runs **before** anything is applied: a mismatch means the
  file on disk is not what built this database, and applying what follows would build
  on a shape nobody has.
- A version that is recorded but no longer applied (rolled back outside the tool, or
  reverted by hand) is skipped rather than fatal; the next Up re-applies and re-records
  it.
- **A session advisory lock through goose's Postgres session locker**, with the pool
  pinned to **one connection** — the locker holds its lock on a specific session, and
  DDL concurrent with itself is the thing being prevented.
- **Every service is attempted even after one fails**, so a broken migration in one
  database does not hide the state of the others; the process exits non-zero at the
  end.
- Two directory layouts are supported on purpose: `<root>/<service>/*.sql` (the
  container, where each service's migrations were copied to its own directory) and
  `<root>/<service>/migrations/*.sql` (the repository, so `-dir services` works from
  the repo root).
- `ensureDatabase` creates the service's database when it is missing, because a
  migration step that needs a human to run `make db` first is a step that fails on a
  fresh volume — exactly when it matters. The maintenance connection is the same server
  with the database name swapped for `postgres`, which always exists.
  `CREATE DATABASE` takes no parameters and cannot run inside a transaction, which is
  why the name is concatenated — it comes from the hardcoded table in `main.go`, never
  from user input.
- Usage (see the Makefile): `make migrate` for every service, `make migrate
  SVC=listings` for one, `make migrate-status` to apply nothing and print applied vs
  pending, `make migrate-down` to roll one back in development.
