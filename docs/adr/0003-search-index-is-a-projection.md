# 3. The search index is a projection, never a source of truth

- **Status:** Accepted
- **Date:** 2026-09-21
- **Related:** [0001](0001-one-database-per-service.md), [0002](0002-kafka-avro-confluent-wire-format.md), [0004](0004-deadlines-compared-where-they-are-read.md)

## Context

Meilisearch holds one document per listing and does the one job Postgres is bad
at: typo tolerance, attribute filters, `_geoRadius`, and a federated MultiSearch
that fans a global query out across one index per top-level category. Documents
arrive asynchronously from `listings.*` events.

That makes the index **derived state with an independent clock**. It can be
wiped, it can lag by seconds, it can be missing a whole category because one
event was consumed into a DLQ, and its index settings are re-applied by the
client on service start. Any feature that reads it as if it were the database
inherits all of that silently.

## Decision

**The index answers search. Nothing else reads it as truth.**

- Listing reads, the saved page, the save counts, the account's own data: all
  from Postgres. The index is not on the critical path of a page that must be
  right.
- **`make republish`** rebuilds the whole index from rows (one document per
  non-removed listing) and **`make verify-search`** counts rows against documents
  per root category, exiting non-zero on drift. Both build their image first, on
  purpose: a stale one-shot publishes the previous record shape.
- **A document carries raw deadlines, not a derived state.** `search.DecorateHits`
  computes `state` on every hit at read time, because a `state` word baked in at
  projection time goes stale the second a hold ends.
- **Every field a filter needs must be FILTERABLE and present in every
  document.** `baseFilterable` in `services/search-service/internal/consumer/consumer.go`
  is the list. Meilisearch excludes a document whose filtered field is *missing*,
  which is why every document carries `hidden`, `hidden_until` and
  `visible_until` with `0` defaults even when they mean nothing.
- **Where a number must be identical for every reader, it is counted, not
  projected.** The heart count is the precedent: `saved_listings` rows are
  `COUNT`ed for the ids a page is rendering, and answered public. Projecting it
  into the document would have created a second copy able to disagree after any
  lost publish, and re-scored the listing in trust-service on every heart click.
  The price is one batched request per page of cards, and "sort by most saved" is
  impossible by construction rather than wrong.

## Consequences

- **Drift is detectable and repairable**, which is the whole benefit: a bad
  consumer deploy costs a republish, not a data-loss incident.
- **A filterable field that is absent from a document silently hides a listing**
  from search. This has already happened once and is why the projection writes
  zero defaults instead of omitting keys.
- **Relevance can only rank what the query matched.** `GET /api/v1/search/similar`
  ran the listing's own title as `q` and returned an empty row in a category with
  three cars, because the words that make a title unique are exactly the words no
  other listing has. It now runs a ladder of passes (leaf+band with the title,
  leaf+band, leaf, root+band, root), merging each behind the ones before it and
  stopping as soon as the row is full.
- **Views have two counters and always will** — `listings.views` in Postgres is
  the number, the document's `views` is a ranking input refreshed by
  `user.viewed`. They can disagree. That is accepted for a sort order and would
  not be accepted for a displayed count.
- **A category removed from the taxonomy seed but still referenced by listings
  must still reach the consumer**, or its listings fall silently into the legacy
  fallback index. The snapshot published by `seed-taxonomy` is therefore read
  back from the database, not from the file.

## Alternatives considered

- **Read the index for the listing page too.** Rejected: a core page would fail
  whenever the index is rebuilding, and the index would stop being a cache.
- **Elasticsearch** (as `infrastructure.md` describes). Not built; the stack is
  Meilisearch, and this record exists partly so that document stops being read as
  a description.
- **Search inside Postgres** (`tsvector`, `earthdistance`). Rejected: federated
  per-category indexes, typo tolerance and the filter model are the product's
  search, and reimplementing them in SQL is a project, not a decision.
- **Make the index synchronous** (write the document in the request path).
  Rejected: it puts a second datastore in the write path of every listing change,
  and the projection's tolerance for lag is exactly what keeps publishing fast.
