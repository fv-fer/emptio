# Architecture

emptio is a Croatian classifieds marketplace (willhaben / Njuškalo shaped),
built bottom-up: one working vertical slice at a time, with no stubs. Eight Go
services sit behind a single REST gateway, talk to each other over Kafka where
they can and over HTTP where they must, and keep **one Postgres database each**
so that no table has two writers.

This document is the map. It says what exists, who owns what, and why the
boundaries are where they are. It is deliberately short on detail: every section
ends with the file or document that carries the detail.

> **`infrastructure.md` (repository root) is an aspirational target, not a
> description.** It names Apollo GraphQL and Elasticsearch; the platform is a
> REST gateway and Meilisearch. Trust this document, the README and the code.

Two rules hold the whole thing together, and both are cheap to state:

- **A service owns its data.** One writer per table, one database per service.
  Everything else is either a synchronous HTTP call or a Kafka event.
- **Two services must agree on something → one shared implementation plus an
  anti-drift test on both sides.** Not a comment asking people to keep them in
  step. `internal/pkg/listingstate` and `internal/pkg/cardattrs` are the
  precedents.

---

## 1. Context (C4 level 1)

Who uses the platform, and what it depends on that is not ours.

```mermaid
flowchart LR
    buyer["Buyer<br/>(web, mobile)"]
    seller["Seller<br/>(web, mobile)"]
    mod["Moderator<br/>(admin surface)"]

    emptio["<b>emptio</b><br/>classifieds marketplace<br/>8 services + gateway"]

    mail["Mail server<br/>(SMTP / Mailpit in dev)"]
    sms["SMS gateway<br/>(optional, HTTP contract)"]
    vision["Vision model machine<br/>(optional, own GPU)"]
    maps["Map tiles<br/>(self-hosted)"]

    buyer --> emptio
    seller --> emptio
    mod --> emptio
    emptio --> mail
    emptio --> sms
    emptio -.-> vision
    buyer -.-> maps
    seller -.-> maps
```

The dotted lines are the optional halves: `SMS_URL` empty means a deployment
loses a badge, not a feature; `VISION_URL` empty means category suggestion falls
back to the title heuristic. Both are documented in `AGENTS.md` and in
`docs/runbooks/` (P5).

Applications authenticate against the gateway, never against a service. The one
exception is the WebSocket, which validates its own token because a browser
cannot set headers on a WS handshake.

---

## 2. Containers (C4 level 2)

```mermaid
flowchart TB
    subgraph clients["Clients"]
        web["apps/web<br/>Next.js App Router :3000"]
        mobile["apps/mobile<br/>Expo"]
    end

    subgraph edge["Edge"]
        gw["api-gateway :8080<br/>JWT · rate limit · reverse proxy<br/>74 registered patterns"]
    end

    subgraph services["Go services — one database each"]
        auth["auth-service :8091<br/>auth DB"]
        listings["listings :8092<br/>listings DB"]
        search["search-service :8093<br/>search DB"]
        media["media-service :8094<br/>media DB"]
        messaging["messaging-service :8095<br/>messaging DB"]
        notif["notification-service :8096<br/>notifications DB"]
        trust["trust-service :8097<br/>trust DB"]
    end

    subgraph infra["Infrastructure"]
        pg[("Postgres 16")]
        rp[("Redpanda<br/>+ Schema Registry")]
        redis[("Redis")]
        minio[("MinIO")]
        meili[("Meilisearch")]
    end

    web --> gw
    mobile --> gw
    gw --> auth & listings & search & media & messaging & notif & trust

    auth & listings & search & media & messaging & notif & trust --> pg
    auth & listings & search & media & messaging & notif & trust --> rp
    messaging <--> redis
    media --> minio
    search <--> meili
```

**Diagrams here are flowcharts rather than Mermaid's C4 shapes** — the shape set
renders inconsistently across viewers, and a diagram nobody can read is worse
than a plain one. The levels are C4's; the notation is not.

Every service process is the same shape (`serverutil.Run`): HTTP server,
`/metrics` and `/healthz` registered automatically, a Kafka publisher built at
startup (which fails hard if the schema registry is unreachable — that is
deliberate: a service that cannot publish should not accept writes it cannot
announce), and, where the service has asynchronous work, a consumer group.

---

## 3. The eight services

| Service | Port | Owns | Publishes | Consumes |
|---|---|---|---|---|
| `api-gateway` | 8080 | nothing — no database | — | — |
| `auth-service` | 8091 | accounts, tokens, phone verification, verified sales | `users.created`, `users.updated`, `notifications.requested` | `sales.confirmed` |
| `listings` | 8092 | listings and their lifecycle, taxonomy, catalogues, reports, saved listings, reservations | `listings.created/updated/status_changed/reported/reservation_changed`, `sales.confirmed`, `user.viewed`, `taxonomy.changed` | — |
| `search-service` | 8093 | saved searches, search alerts, recently-viewed, per-attribute affinities | `listing_available`, `search_alert_matched` | `listings.created/updated/status_changed`, `taxonomy.changed`, `user.viewed` |
| `media-service` | 8094 | media metadata and derivatives | `media.processed` | — |
| `messaging-service` | 8095 | conversations, messages, attachments, read state | `messages.created` | `listings.reservation_changed` |
| `notification-service` | 8096 | every letter, push and SMS; templates, delivery log, preferences | **nothing** | `notifications.requested`, `listing_available`, `search_alert_matched`, `users.created/updated` |
| `trust-service` | 8097 | fraud scores, category statistics, suggestion cache | `trust.flagged`, `trust.category_suggested` | `listings.created/updated/reported` |

`notification-service` publishing nothing is a rule, not an accident: **the
delivery log is the record**, and a service that both sends and announces would
have to be idempotent against itself. The full topic catalogue — key, Avro
schema, DLQ per consumer group — belongs in `docs/events.md` (P5); what matters
here is the shape: **one topic per event type, keyed by entity id, Avro in
Confluent wire format.**

---

## 4. Data ownership

**One writer per table.** A service may read only its own database; when it needs
another service's fact it either calls it over HTTP or keeps a *projection* built
from that service's events. A projection is not a copy to be kept in step — it is
a local answer to a local question, and it is allowed to be stale (see §5).

| Database | Service | Tables |
|---|---|---|
| `auth` | auth-service | `users`, `auth_tokens`, `verified_sales` |
| `listings` | listings | `listings`, `categories`, `category_attributes`, `category_manufacturers`, `manufacturers`, `models`, `engines`, `locations`, `streets`, `listing_removals`, `listing_reservations`, `listing_views`, `saved_listings`, `reports` |
| `search` | search-service | `saved_searches`, `search_alert_sent`, `listing_views`, `user_attr_views`, `user_category_views`, `user_location_views` |
| `media` | media-service | `media` |
| `messaging` | messaging-service | `conversations`, `messages`, `attachments`, `conversation_reads`, `listing_reservations` |
| `notifications` | notification-service | `notification_log`, `notification_prefs`, `user_contacts`, `device_tokens`, `unsubscribe_tokens` |
| `trust` | trust-service | `scores`, `category_stats`, `seen_listings`, `category_suggestion_cache` |
| `payments` | *(none)* | created by `make db`, owned by no service — payments are deferred |

Two table names appear in two databases. Both are projections, and both are the
same idea:

- **`listing_reservations`** — the row lives in `listings` (partial unique
  indexes, the one CTE that writes the hold and the listing deadline together).
  `messaging` keeps **one row per listing whose meaning is the deadline**, fed by
  `listings.reservation_changed`, and uses it to freeze chat between the parties
  while a hold is live. The projection is deliberately too permissive: **a read
  that fails allows the write and logs it**, because a listings outage must not
  become a chat outage.
- **`listing_views`** — `listings` owns the fact (one row per person per listing,
  and the `listings.views` counter it increments). `search` keeps its own dedupe
  cache fed by `user.viewed` so that "recently viewed" does not need a call.

The catalogue tables (`categories`, `locations`, `manufacturers`, `models`,
`engines`, `category_manufacturers`, `streets`) are written by **seed and load
commands**, not by request handlers: taxonomy comes from
`seed/category_attributes.json.enc` through the `seed-taxonomy` one-shot,
catalogues from `seed/catalogs/**` through `seed-vehicles`, and street names from
an OSM extract through `make load-streets`. Listings reference
`category_id` + `location_id` and never free text.

---

## 5. Sync or async: where the line is

The rule is about **who needs the answer**:

- **Synchronous (HTTP through the gateway)** when a person is waiting for the
  result and the other service holds the authority: publishing a listing,
  sending a message, resolving a category's attribute schema, asking
  `GET /api/v1/sellers/{id}`.
- **Asynchronous (Kafka)** when nobody is waiting and the consumer's copy may lag:
  indexing, fraud scoring, notifications, the chat freeze, saved-search alerts.
  A write commits first and publishes after; **a failed publish is logged, not
  fatal** (publish-after-commit, no outbox — deliberate).

Three consequences that show up as bugs when forgotten:

1. **The search index is a projection.** Meilisearch can be wiped and rebuilt
   with `make republish`; `make verify-search` counts rows against documents per
   root category and exits non-zero on drift. Nothing may read the index as a
   source of truth.
2. **A consumer replay is normal.** Groups start at `FirstOffset`, so history is
   replayed on first start; legacy non-Avro messages land in the DLQ once and the
   group commits past them. Anything that sends must therefore be idempotent —
   `notification-service` claims a `dedupe_key` before sending, and a conflict
   means "already handled".
3. **A deadline is compared where it is read, and a derived state is never
   stored.** `visible_until`, `paused_until` and `reserved_until` are columns;
   every reader compares them against its own clock; a sweeper only makes the
   stored status agree. This is why an expired ad disappears from the board with
   every worker down. See [ADR 0004](adr/0004-deadlines-compared-where-they-are-read.md)
   and [ADR 0005](adr/0005-reserved-is-a-derived-state.md).

---

## 6. Shared packages

`internal/go` is a Go module every service imports through a `replace`
directive. Shared code is never copied into a service.

| Package | What it is |
|---|---|
| `pkg/avro` | Avro codecs + the embedded `schemas/` copies (`make gen-schemas`) |
| `pkg/kafka` | publisher (25 ms flush), consumer groups, DLQ helper |
| `pkg/errors` | `AppError{Code, Message, Status}` — handler maps to HTTP |
| `pkg/listingstate` | **the one** derivation of a listing's state from its row |
| `pkg/cardattrs` | **the one** renderer of the attribute chips a card shows |
| `pkg/search` | the Meilisearch client and read-time hit decoration |
| `pkg/auth`, `pkg/middleware`, `pkg/httphelper` | JWT claims, rate limit, HTTP helpers |
| `pkg/config`, `pkg/health`, `pkg/serverutil` | env, probes, process shape — `serverutil` builds the process's one JSON logger |
| `pkg/dbutil`, `pkg/idgen`, `pkg/redis`, `pkg/storage`, `pkg/media` | DB helpers, ids, Redis, MinIO, FFmpeg |

Two of these exist specifically because two services must agree, and both carry
an **anti-drift test that runs on both sides**: `listingstate` (the union of
listing states and what each means) and `cardattrs` (the three attribute pairs a
card renders). A shared package plus a test that asserts the same answers on both
sides is the repository's answer to "keep them in step" — a comment is not.

---

## 7. The shape of a service

Every service is laid out the same way, and the layout is a rule rather than a
habit: **one file per noun, and the noun is the same at every layer** —
`model/saved.go` ↔ `repository/saved.go` ↔ `service/saved.go` ↔
`tests/service/saved_test.go`. A file named for a *kind* is the file that grows:
`repository/crud.go` reached 1,402 lines because the old rule ("`postgres.go` +
`crud.go`") gave every new area exactly two options — grow it, or break the rule.

Four names are load-bearing and keep their meaning:

| File | What it is |
|---|---|
| `repository/postgres.go` | the struct, the constructor, `Close`. **No DDL** — the schema is a migration ([ADR 0006](adr/0006-schema-migrations.md)) |
| `repository/sql.go` | the canonical select column list, its scan order, the `*Param` helpers; every read that returns the entity goes through it |
| `model/<noun>.go` | the entity and its own methods |
| `handler/http.go` | one per service — the HTTP layer is a translation table, not a domain |

`make check-nouns` fails when a file under `internal/` is named for a kind;
`make check-layers` fails when a layer imports across a boundary it must not
(`model` never imports `service`, a shared package never imports a service).

The nouns, as they stand (2026-09-22):

| Service | `model/` | `repository/` | `service/` |
|---|---|---|---|
| **listings** | catalog · lifecycle · listing · pin · removal · report · reservation · sale · saved · street · taxonomy | catalog · lifecycle · listing · location · postgres · removal · report · reservation · sale · saved · sql · street · taxonomy | listing · removal · reservation · reservation_notify · sale · saved · taxonomy |
| **auth** | notification · phone · profile · user | email · phone · postgres · sql · token · user · verified_sale | email · phone · user |
| **search** | alert · recent_search · saved_search · search | postgres · profile · saved_search | alerts · personal · search · similar |
| **notification** | alert · contact · device · log · pref · request | contact · device · log · postgres · pref | alerts · available · defer · delivery · prefs |
| **messaging** | conversation · message | conversation · message · postgres · reservation · sql | conversation · message · reservation |
| **trust** | listing · report · score · suggestion | listing · postgres · score · suggestion | score · suggestion |
| **media** | media | media · postgres | media |
| **api-gateway** | — (it owns no data: one router, one proxy per pattern) | | |

Two rules that go with it. **A noun with no queries does not get a file**: the
table lists what exists, and an empty `alert.go` in a service that has no alert
reads is a stub, not a noun. **When two services must produce the same bytes**,
the code moves to `internal/go/pkg/...` with an anti-drift test on both sides
(§6); when two services merely look alike, they keep their own copy — sharing
code that does not have to agree is a coupling, not a deduplication.

## 8. Where to look next

| Question | Document |
|---|---|
| How do I run it? | `README.md` |
| What are the rules of the codebase? | `AGENTS.md` — conventions and the pitfalls that already cost someone a day |
| Why is it built this way? | `docs/adr/` — one file per decision |
| Why is this file here? | §7 — the noun rule, and the noun table |
| What does each endpoint do? | `docs/api/` (P5) |
| Which event goes where? | `docs/events.md` (P5) |
| What is in each database? | `docs/data.md` (P5) |
| How do I deploy / migrate / recover? | `docs/runbooks/` (P5) |
| What is being worked on? | `docs/plans/` — **untracked local notes**, deleted when the work lands |

The `(P5)` markers are phases of the plan that produces this documentation set;
until they land, the README and `AGENTS.md` carry the detail.
