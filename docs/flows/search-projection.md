# The search index is a projection

How a listing becomes a Meilisearch document, what that document says about a
listing's visibility, how a query reaches it, how the "Slični oglasi" row is
assembled, why there are two view counters, and what to run when the index has
drifted. It is the long half of the comments in `services/search-service/` — the
code keeps the invariant, this document keeps the reasoning.

`docs/adr/0003-search-index-is-a-projection.md` is the decision; this is how the
decision is implemented.

## The flow at a glance

The whole system in one picture: listings events project into one Meilisearch
index per root category, and a query fans out across those indexes with its
state derived at read time.

```mermaid
sequenceDiagram
    autonumber
    participant L as listings-service
    participant R as Redpanda
    participant S as search-service
    participant M as Meilisearch
    participant C as client
    participant G as gateway
    L->>R: listings.created, listings.updated, listings.status_changed
    R-->>S: the consumer group reads from the first offset
    R-->>S: taxonomy.changed names each category's root
    S->>S: buildDoc types the attributes of the event
    S->>M: one index per root category, listings is the fallback
    Note over S,M: every document carries hidden, hidden_until, visible_until
    C->>G: GET /api/v1/search with filters
    G->>S: the search request
    S->>M: federated MultiSearch over the root indexes
    Note over S: an attribute filter goes only to indexes exposing that key
    M-->>S: hits carrying raw deadlines, no state word
    S-->>S: DecorateHits derives the state at read time
    Note over S,M: a state word baked in at projection time goes stale
    S-->>G: hits a card can render
    G-->>C: the results
```

---

## 1. What the index is, and what it is not

**Search-service owns no listing.** It consumes `listings.created`,
`listings.updated` and `listings.status_changed` (consumer group
`search-service`, from the first offset) plus `taxonomy.changed`, and mirrors
each event into Meilisearch. The index is derived state with an independent
clock: it can be wiped, it can lag by seconds, it can be missing a whole category
because one event went to the DLQ, and its settings are re-applied by the client
rather than owned by the server.

Meilisearch does the two jobs Postgres is bad at — typo tolerance and
`_geoRadius` — and answers exactly one question: *which listings match this
query*. Nothing else reads it as truth. Listing reads, the saved page, the heart
counts and a person's own data all come from Postgres, so a page that must be
right never depends on a projection being current.

Two failure modes are accepted on that basis, and both are visible in this
service's code rather than hidden:

- **Drift.** A lost publish means a document that disagrees with its row. The
  answer is `make republish` (one document per non-removed listing) and
  `make verify-search` (counts rows against documents per root category, exits
  non-zero on drift) — §10.
- **Lag.** A listing is publishable before its document exists. Everything that
  reads the index tolerates a missing document: `Similar` returns an empty row
  rather than an error, and the recently-viewed row simply drops an id the index
  does not have.

## 2. One index per root category

Indexes are named `listings_<rootCategoryId>`; `listings` (the `LegacyIndex`) is
the fallback. A document is routed by the **root** of its
category, not the leaf: `vehicles/cars/bmw` and `vehicles/bikes` share
`listings_vehicles`, and a query for a parent category searches its whole
subtree. The consumer stores the mapping from the `taxonomy.changed` snapshot and
answers it with `taxonomy.RootOf`.

The legacy index exists for the ordering case: a listing event can arrive before
the snapshot that tells the consumer which root its category belongs to. Such a
document is written to `listings` with no attribute typing. **It is not
vestigial**, and it is not dead code kept out of politeness — `seed-taxonomy`
publishes the categories it read back from the database precisely so that a
category kept after being removed from the seed file still reaches the consumer.
Without that, its listings land in the fallback silently and are found by
`make verify-search` as a count mismatch, not by an error.

`EnsureIndex` therefore configures the legacy index plus one index per root, and
it runs at two moments only: at service start, and on every taxonomy snapshot
(so a newly created root gets its index). Each index declares

- **filterable**: `baseFilterable` plus `attrs.<key>` for every key in the
  root's subtree, curated and non-searchable ones included — a filter string on
  any *known* key has to be accepted, and the per-category narrowing is what
  makes an attribute filter meaningless in another category rather than wrong;
- **sortable**: `price_cents`, `created_at`, `views`.

**Deleting an index by hand leaves it without those settings.** The next
`AddDocuments` recreates it bare, and every search then answers 500 with no clue
in the service log, because Meilisearch rejects the filter. After wiping the
projection, restart search-service — or re-run `make seed-taxonomy`, which
republishes the snapshot and re-applies the settings.

## 3. How a document is built

One function, `buildDoc`, and **every event type writes the same full document**.
A status change is not a patch to a `status` field: it is a re-projection,
because the things that change about a sold or a paused listing are its
deadlines. Nothing about the document is incremental, and only one state deletes
it — `removed` — see §4.

The document carries `id`, `title`, `description`, `price_cents`, `condition`,
`category_id`, `location_id`, `status`, `created_at`, `image_urls`, the three
visibility terms, the raw deadlines, `_geo`, `pin_source`, `location_name` /
`location_type`, `attrs` and `card_attrs`.

**`attrs` is typed against the category's resolved schema** — the event carries
attributes as a JSON-encoded string of strings, and each value is turned into a
number, a boolean or a string according to its definition. A category with no
schema (an unknown category, i.e. the legacy path) produces no `attrs` object at
all rather than an untyped one.

**`card_attrs` is the same chips the listing page renders**, as label/value
pairs, and it is display-only (never filterable, never sortable). It is rendered
through `internal/pkg/cardattrs`, the shared rule listings-service also calls with
its own definitions — this half feeds it the typed values from `attrs`, that half
feeds it the raw strings its JSONB column stores, and both render identically
because the renderer types a value from its definition. The keys arrive already
resolved: curated for the category when the seed file curates them, otherwise
derived (`cardattrs.Keys` — up to three searchable non-booleans, booleans only as
padding). Nothing about a card may depend on which service answered it.

Two enrichments and one trap:

- **`location_name` / `location_type`** (neighbourhood vs city) come from the
  taxonomy snapshot, so map popups and cards can show "Osijek" without a join. A
  document written before the enrichment has neither field and renders without
  it until the listing is next published.
- **`pin_source`** records how the coordinates were resolved: `"location"` is the
  deterministic spread around the location row's centroid, `street`/`seller` are
  what the sell page will produce when it can place a pin
  (`docs/plans/listing-pins.md`). The maps label exactness with it, so it is
  display-only. A document written before the field existed reads as
  `"location"`, which is the safe value — never "exact".
- **`_geo` is the reserved object and the only thing `_geoRadius` matches.**
  Plain lat/lon fields do not. It is attached only when the event actually
  carries coordinates — Avro `null` decodes to Go `nil`, not to 0, so a listing
  without a pin must not get a `_geo` at 0/0 (the Gulf of Guinea).

## 4. The visibility terms

Expiry, pause and suspension are **projections of a deadline**, and every search
compares them at query time. That is what makes an expired listing disappear with
every worker down: the filter hides it, not a job. The sweepers in
listings-service only make the stored status agree with the deadline.

| term | meaning |
|---|---|
| `hidden` | `expired`, `paused` and `suspended` are present in the index but not advertised. `sold` is **not** hidden — its deadline takes it out of results. |
| `hidden_until` | when a PAUSE ends and the listing returns by itself. `0` for a suspension (a moderator decides, so there is no auto-return) and `0` for an expiry (only a renewal brings it back, and a renewal publishes). |
| `visible_until` | when advertising stops for a listing that *is* listed: the duration deadline while active, `sold_at + 24 h` once sold, `0` for an unlimited listing. |

**Every document carries all three, with `0` meaning "none".** This is not
tidiness: Meilisearch drops a document whose *filtered* field is missing, and
`BuildFilterFor` emits the visibility terms unconditionally, so a document
without them is invisible to every query — silently. The same rule governs
`id` and `created_at` in the filterable list.

The event's own deadline wins wherever it is present; the derivations in
`buildDoc` fill in only for an event that predates a field (`0` = "not sent").
That fallback exists because one missing value must not leave a sold listing
advertised forever, or an active one permanent. The sold grace window is
**duplicated** from listings-service as `soldSearchGraceSeconds` (24 h) rather
than imported, because that module is not importable across the service boundary,
and an anti-drift test on the listings side keeps the two equal.

Raw deadlines (`expires_at`, `paused_until`, `reserved_until`) ride along in the
document for one reason: a **reader** derives `state` against its own clock.
`search.DecorateHits` does exactly that on every hit, through the same
`internal/pkg/listingstate` rule listings-service uses. They are display-only —
never filterable, never sortable, no query reads them — because the alternative
is a `state` word baked in at projection time, which is stale the second a hold
ends. `reserved_until` reads as `0` ("nobody holds it") for a document written
before the field existed.

**`removed` is the only status that deletes a document** — it is the one state
that leaves the index. `archived` is its legacy spelling, kept in the Avro enum
and in the consumer's guard so that replaying topic history does not land in the
DLQ. Nothing has produced it since the status union was settled
(`docs/adr/0005`); it is the one branch kept for old data rather than live data,
and it can go once the *topics* are recreated from scratch — a `make clean`, not
a `make db-reset`, because dropping the databases leaves the broker's history
exactly where it is.

## 5. Why a query is a filter

**Relevance can only rank documents the query already matched.** A document
matching none of the query's terms is never returned, at any ranking rule, so
anything that must hold of *every* result belongs in the filter:

- the visibility terms, compared against the instant the query carries
  (`Filters.Now`, set by the handler to the wall clock) — §4;
- category, location, price, condition, `created_at`;
- `attrs.<key>`, only sent to indexes whose `allowedAttr` list exposes the key.

The public attribute grammar is `attr_<key>_min` / `attr_<key>_max` for numbers
and `attr_<key>_eq` for an exact string or boolean. An unknown parameter is
ignored rather than rejected: the index rejects a filter on a key it does not
declare, which is precisely the per-category behaviour wanted.

**Global search is a federated fan-out.** A query with no category filter is sent
to every root index *plus* the legacy one in a single Meilisearch MultiSearch,
with a per-index `allowedAttr` map so an attribute filter only reaches the
indexes that declare it. A query with a category filter resolves to that
category's root index and nothing else, which is what "a parent category searches
its whole subtree" means in practice. An unknown category resolves to the legacy
index.

Ordering is a public contract (`?sort=`, with an i18n label for every value):
`views_desc` is the default. A **text query still ranks by relevance first**,
because the sort rule sits below words/typo/proximity/attribute in the ranking
rules — so `views_desc` orders equally-relevant matches and query-less browsing,
and a bad sort can never bury the best textual match.

## 6. The similar-listings ladder

The row is filled by a ladder of passes, each looser than the last, merged
behind the ones before it:

```mermaid
flowchart TB
    T["a title is not a query"] --> T2["relevance ranks only documents the query already matched"]
    T2 --> L1["so the row is a ladder of passes, not the title as a query"]
    L1 --> P1["pass 1: the leaf, the price band, the title as q"]
    P1 --> P2["pass 2: the leaf and the band, no query, newest first"]
    P2 --> P3["pass 3: the leaf alone, no band"]
    P3 --> P4["pass 4: the root category index, with the band"]
    P4 --> P5["pass 5: the root category index, no band"]
    P5 --> M1["each pass merges behind the ones before it"]
    M1 --> M2["the walk stops as soon as the row is full"]
    M2 --> M3["below SimilarRowMin 2 the row is rendered empty"]
```

`GET /api/v1/search/similar?id=…` (public) fills the "Slični oglasi" row on a
listing page. It is the clearest case of the rule in §5: **a title is not a
query.**

The first version sent the listing's own title as `q`. "Renault Megane, 2019."
beside a Mercedes-Benz and a Ford returned the Renault and nothing else — an
empty row in a category that is not empty — because the words that make a title
unique are exactly the words no other listing has. It looked healthy only while
the fixtures shared a word. Relevance cannot fetch what the query did not match,
so the answer is not a cleverer query but a pass with **no query at all**.

`Similar` therefore walks a ladder of passes, each looser than the last, merging
each **behind** the ones before it and stopping as soon as the row is full:

1. the leaf category, the ±40 % price band, the title as the query (a real
   ranking signal when it works);
2. the leaf and the band, **no query** — ordered `created_at:desc`, because with
   nothing to rank by, newest first is the marketplace's own default;
3. the leaf, no band — the pass that fills the row of a category whose prices are
   spread wide (three cars at €26,720, €20,140 and €5,535: only the middle one is
   inside the band), where the alternative is not a tighter row but no row;
4. the root category's index with the band — the root's index holds the whole
   subtree, so a moped at a car's price is still asked for after the leaf's own
   listings;
5. the root's index with no band — a genuine last resort, reached only when
   nothing else is within ±40 %. A loosely related row is the price of never
   leaving an unexplained hole under a listing: the band is a preference, not a
   promise.

The band is `price × 0.6 … price × 1.4` — what stops "iPhone 15 Pro" from
returning chargers. A listing with **no price** ("dogovor") has nothing to band
around, so it stays unbounded rather than matching only other free listings. The
per-pass fetch asks for `limit + 1` hits, room for the listing itself, and the
listing is dropped from every pass.

A row's floor is `SimilarRowMin = 2`, not a rail's four: one card is a stray
rather than a row, so the handler returns an empty list below two and the page
renders no row at all — but a category with three listings has two similar ones,
and hiding them because they do not fill a rail helps nobody. `similarLimit = 12`
bounds what one call asks for.

The base listing's own facts (`title`, `category_id`, `price_cents`) come from
the index, not from a synchronous call to listings-service: everything a row of
cards shows is already here, and a hop to another service for one document is a
dependency this endpoint does not need. The caller only sends an id — and if the
document is unknown, removed or currently hidden, the answer is an **empty row,
not an error**: the page has just rendered that listing, so the usual cause is a
race with the index.

## 7. The two view counters

A single view touches two different counters, and they are allowed to disagree:

```mermaid
sequenceDiagram
    autonumber
    participant L as listings-service
    participant P as Postgres
    participant R as Redpanda
    participant V as the views consumer
    participant M as Meilisearch
    Note over L,P: listings.views in Postgres is the number, shown to people
    Note over V,M: views in the document is a ranking input only
    R-->>V: user.viewed, its own consumer group
    V->>P: listing_views claims the listing_id and user_id pair
    P-->>V: a repeat view of the same person returns false
    V->>M: read the document first, then bump views
    V->>P: user_category_views, user_location_views, user_attr_views
    Note over V: never pushed back through listings.updated
    Note over V,M: a failed bump is logged, never fatal
```

There are two, they mean different things, and they are allowed to disagree
(`docs/adr/0003`):

- **`listings.views` in Postgres is the number**, owned by listings-service and
  shown to people.
- **`views` in the document is a ranking input.** It exists for "most views"
  sorting and nothing else.

The index counter is bumped by the views consumer (`user.viewed`, its own
consumer group so offsets advance independently of listing scoring). Three rules
make it what it is:

- **At most once per person per listing.** `listing_views` claims the
  `(listing_id, user_id)` row with `ON CONFLICT DO NOTHING`, and repeat view
  events return false, which is what stops a reload loop from inflating the
  count. (Without a repository — a test — every event bumps, deliberately.)
- **It is never pushed back through `listings.updated`.** That would be a second
  copy of the number on the listing page, able to disagree after any lost
  publish, *and* would re-score the listing in trust-service on every view. The
  sort being slightly stale is accepted; a displayed count that is wrong is not.
- **A failed bump is logged, never fatal**, and the client reads the document
  before writing it — an unconditional write would recreate a phantom document
  for a listing that has since been removed.

The same `user.viewed` event also keeps the durable view profile:
`user_category_views`, `user_location_views` and `user_attr_views` are increment
counters in Postgres with **no TTL** — a returning visitor keeps their profile —
and they are what `TopCategories`, `TopLocations` and `TopAttrs` read. They are
the recommendation signal; the Redis list below is not.

Recommendations draw one infinite-scroll page from that profile: the **attribute
tier** first (the top attribute value inside the top category — `make=BMW` beats
`make=Renault` when BMWs are viewed more), then the category/location pool, then
a **trending** top-up so the scroll never visibly ends. Recently viewed ids are
dropped from all of it, so the fetch window is widened and the cursor advances by
the number of raw positions **consumed**, never by a fixed page stride — that is
what keeps a dropped id from skipping a listing on the next page.

## 8. Redis: the two convenience caches

Both are allowed to be lost. Nothing durable lives here.

- **Recently viewed** (`views:<userId>`): a list of listing ids, most recent
  first, deduped by removing an earlier occurrence before prepending, capped at
  100, TTL 30 days refreshed on every push. Losing it costs a re-recommendation.
  `ViewedCards` turns the ids into the same card shape the search page returns,
  in the order they were viewed, in **one bounded IN query** (20 ids) instead of
  one request per card from the browser; a viewed listing that has left the index
  simply drops out.
- **Recent searches** (`recent_searches:<userId>`): eight JSON entries, TTL 90
  days, deduped by the same fingerprint a saved search uses, so typing the same
  search twice moves it to the top instead of filling eight slots with one
  search. "Forget" is a read-drop-write rather than a Lua script: the list is
  eight entries, and the script would save a round trip while costing the
  readability of the only interesting line. One unreadable entry is skipped, not
  fatal — a convenience list must not be emptied by one bad row.

Signed-out visitors keep both lists in `localStorage` and never reach this code,
which is why nothing here is called anonymously.

## 9. Saved searches and the alert sweep

**A saved search is a query, and it belongs to search-service** (a saved
*listing* is a reference and lives in listings-service). It is exactly the fields
`/api/v1/search` accepts, so "the search I had on screen" is literally true:
money is stored in **euros**, the unit the API and the URL use, and scaled to
cents only when the sweep builds an index query.

Three consequences worth stating:

- **It is idempotent by fingerprint** — `sha256(q + canonical JSON of the
  filters)` — so pressing "remind me" twice converges on one row (its name is
  refreshed) instead of creating a twin that mails twice. The canonical form is
  stable because `encoding/json` sorts map keys.
- **A search with nothing to match on is refused.** A reminder for "everything"
  would mail the whole catalogue.
- **`last_checked_at` is the promise, and it is set at creation.** The first
  sweep looks for listings published *after* that instant, so setting a reminder
  never mails the backlog.

The cap is 10 per person. The 11th explains itself and points at the list rather
than failing silently — and a re-press of an existing search is not an 11th.

### The sweep, and why it is not a fan-out

Matching a new listing against every saved search is `O(listings × searches)`
with no index to help, and one burst of publishes would become one burst of
letters. Instead each search asks the index **"what appeared since I last
looked"**, which is a single numeric range filter on the `created_at` that
`baseFilterable` exists to make possible, and the answers for one search are
batched into **one letter**. The record is `search_alert_matched`, keyed by the
search id, so one search's letters stay in order.

The numbers are the feature's promises, not a deployment's taste:

| constant | promise |
|---|---|
| `AlertMinInterval` (5 min) | the least time between two *letters* for one search, whatever the tick rate |
| `AlertGrace` (30 s) | the ticker's slack, not a rate limit: a reminder set a second ago must be checked by the next tick, or "obavijesti me" waits five minutes before it starts watching |
| `AlertDailyCap` (5) | the most letters one saved search may produce in a day |
| `AlertMaxListings` (6) | cards in one letter. More than six is a page, and a page belongs in the browser |
| `alertFetchLimit` (20) | matches fetched per run; the letter's total comes from the index's own count, so a burst beyond it is still reported honestly ("6 od 37") |
| `alertWindowLimit` (200) | how many saved searches one run looks at |
| `alertedRetention` (90 d) | how long "already reported this listing" is kept |

`DueSavedSearches` takes **two instants** because the two gates are different
promises — `last_checked_at` is the sweep's own pace (nobody is checked twice
within a tick) and `last_alerted_at` is the letter rate limit — and one column
serving both would delay a brand-new reminder by the full rate limit. The daily
cap is read in the same statement that resets it, so a sweep running at midnight
cannot count yesterday's alerts against today's cap.

`AdvanceSavedSearch` is the only thing that moves a watermark, and a published
letter marks **every id in the window**, not just the six shown: the letter
counted them, so reporting them again next tick would be a second letter about
the same news. A publish failure does *not* advance the search — the next pass
tries again rather than losing the window. One broken search never stops the
sweep: nothing is advanced for it, so it is retried.

**Quiet hours** (22:00–07:00 Europe/Zagreb, `SEARCH_ALERT_QUIET_HOURS` /
`SEARCH_ALERT_TIMEZONE`, with `time/tzdata` embedded because the runtime image is
alpine and has no zoneinfo) move the **letter**, never the match. Nothing is
published at night and nothing is *checked* either: the watermarks stay where
they are, so the 07:00 pass reports the whole night in one letter instead of one
letter per listing. An unknown zone disables the window rather than guessing.

The alert's "vidi sve" link is built from the saved filter set in a fixed key
order, so the same search produces the same URL twice and the link opens the
results the reminder was set on.

## 10. Rebuild and verify

The repair and the detection, in the order they are run:

```mermaid
sequenceDiagram
    autonumber
    participant R as make republish
    participant P as Postgres
    participant M as Meilisearch
    participant V as make verify-search
    R->>P: read the rows
    P-->>R: one row per non-removed listing
    R->>M: write one document per listing
    Note over R,M: both build their image first, on purpose
    V->>P: count the rows per root category
    V->>M: count the documents per root category
    Note over V: exits non-zero when the counts drift
```

```bash
make republish      # one document per non-removed listing, from rows
make verify-search  # counts rows against documents per root category; non-zero exit on drift
```

Both build their image first **on purpose**: a stale one-shot would publish the
previous record shape. `make republish` is the repair for any suspicion that the
index disagrees with the database, including after a consumer deploy, and
`make verify-search` is the detection.

Two other startup facts belong here. The taxonomy snapshot lives in Kafka, so the
service **replays it from the first offset at start** (`WarmTaxonomy`, groupless —
offsets never matter): the group consumer resumes from its committed offset and
would never see the snapshot again after a restart, leaving the in-memory store
empty and routing every document to the legacy index. Empty partitions are
skipped, because a groupless reader would block forever waiting for a message
that never arrives, and a message from an older schema generation is logged and
skipped rather than fatal — each snapshot replaces the whole store, so the newest
decodable one wins.

And the schema is not this service's to change: `migrate.Verify` compares the
database against the embedded migrations and the service **refuses to start when
it is behind**. `make migrate` owns DDL (`docs/adr/0006`) — a replica that alters
tables on boot means every replica races the same DDL, and a service that starts
against a schema it does not understand is worse than one that refuses.

## 11. Where this lives in the code

| Question | File |
|---|---|
| The projection, routing, visibility terms, index settings | `services/search-service/internal/consumer/consumer.go` |
| View events, the ranking counter | `internal/consumer/views.go`, `internal/service/search.go` |
| The similar row and the ladder | `internal/service/similar.go` |
| Queries, index resolution, recommendations, the counters | `internal/service/search.go` |
| Reminders and recents | `internal/service/personal.go`, `internal/repository/saved_search.go` |
| The sweep | `internal/service/alerts.go` |
| The taxonomy snapshot | `internal/taxonomy/taxonomy.go` |
| Shared filter building, hit decoration | `internal/go/pkg/search/search.go` |
| The decision | `docs/adr/0003-search-index-is-a-projection.md` |
