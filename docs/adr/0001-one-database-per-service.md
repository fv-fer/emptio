# 1. One database per service, and projections instead of shared tables

- **Status:** Accepted
- **Date:** 2026-09-21
- **Related:** [0003](0003-search-index-is-a-projection.md)

## Context

The platform grew one vertical slice at a time, and the slices need each other's
facts almost immediately: chat has to know whether a listing is on hold, search
needs listings at all, notifications need people's addresses, the trust score
needs to know a listing changed. The cheapest thing to build is one database
everybody queries.

It is also the thing that makes the second service impossible to change alone.
With one shared database, every service is a writer of every table, a rename
becomes an eight-service release, and "who writes `listings.status`?" has no
answer — which is exactly the question that decides whether a schema change is
safe.

## Decision

**One Postgres database per service, and one writer per table.** A service may
read only its own database; `make db` creates the set
(`auth`, `listings`, `search`, `media`, `messaging`, `trust`, `notifications`);
the DSN arrives as `DATABASE_URL` per container. No cross-database JOINs, no
foreign keys reaching into another service's tables.

When a service needs another service's fact, it has exactly two options:

1. **Ask over HTTP** through the gateway when a person is waiting and the other
   service holds the authority — resolving a category's attribute schema,
   publishing a listing, `GET /api/v1/sellers/{id}`.
2. **Keep a projection** built from that service's Kafka events, when nobody is
   waiting and a stale answer is acceptable — search's documents, trust's
   statistics, messaging's view of a hold, notification's `user_contacts`.

A projection is not a copy to be kept in step. It is a local answer to a local
question with a declared tolerance for being wrong, and it must be rebuildable by
replaying the topic. Where the tolerance is zero — anything a person reads as a
number or a state — the answer comes from the owning service, which is why the
heart count on a card is counted from `saved_listings` rows in listings-service
rather than projected into the index.

## Consequences

- **A JOIN across services is impossible, and that is the point.** Saved listings
  live in listings-service beside the listings they point at, so the saved page
  reads them through an ordinary JOIN and needs no snapshot of its own. The
  alternative — keeping a saved-listing table in auth-service, where the account
  is — would have made the page an N+1 fan-out.
- **Two tables with the same name in two databases are a projection**, and the
  name collision is intentional: `listing_reservations` exists in `listings` (the
  row, with partial unique indexes) and in `messaging` (one row per listing whose
  meaning is the deadline). The projection may be stale, so the chat freeze
  **fails open**: a read that errors allows the write and logs it, because a
  listings outage must not become a chat outage.
- **A lost publish is a real loss.** Projections are updated after commit, so an
  event that never arrives leaves a projection wrong until it is rebuilt.
  `make republish` exists for exactly this, and `make verify-search` is how drift
  is noticed rather than suspected.
- **Backups and restores are per database.** Restoring one service's database
  does not restore the others' projections of it; the repair path is a replay.
- **The `payments` database exists with no owner** — `make db` creates it because
  the topic list and the deferred payments work needed a name. It is a
  placeholder, not a plan.

## Alternatives considered

- **One database, every service connected.** Rejected: no table has an owner, so
  no schema change is reviewable, and every service release is coupled to every
  other. It also removes the only cheap answer to "may I rename this?".
- **One database with a schema per service.** Rejected: the same coupling with
  more ceremony, and Postgres would happily let a query cross the boundary —
  a rule that cannot be enforced by the tool is a rule that will be broken.
- **Shared tables for genuinely common data (users, categories).** Rejected, and
  replaced by the projections above; the one shared thing today is code
  (`internal/go`), not data.
- **Read replicas or materialized views instead of projections.** Not now: both
  re-introduce a second writer and neither answers the latency question that made
  the projection attractive.
