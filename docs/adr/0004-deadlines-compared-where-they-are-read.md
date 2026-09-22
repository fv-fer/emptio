# 4. A deadline is compared where it is read; a derived state is never stored

- **Status:** Accepted
- **Date:** 2026-09-21
- **Related:** [0003](0003-search-index-is-a-projection.md), [0005](0005-reserved-is-a-derived-state.md)

## Context

A listing stops being on the board for several different reasons, and most of
them are *time*: it expires at the end of its paid duration, the seller pauses it
while on holiday, a moderator suspends it, a hold runs out. The obvious design is
a column `status` plus a job that flips it at the deadline — and its failure mode
is the one that matters: **with the worker down, the board keeps showing ads that
should have been gone**, and nobody notices until a person complains.

The same shape appears in three places (Postgres, the listing payload, the search
hit) and in two services (listings owns the facts, search renders them).

## Decision

**The deadline is the fact; the state is derived at read time.**

- The columns are the deadlines: `expires_at`, `paused_until`, `reserved_until`
  (and, in the index, `hidden` / `hidden_until` / `visible_until`).
- **Every reader compares the deadline against its own clock.** Postgres does it
  in the query, the payload builder in the service, `search.DecorateHits` on
  every hit, the messaging freeze in its own read.
- **A derived state is never stored.** `listingstate.StateOf(status, expiresAt,
  pausedUntil, reservedUntil, now)` in `internal/go/pkg/listingstate` is the ONE
  derivation, and it is the package every service calls.
- **The 60-second sweeper only makes the stored row agree** with the deadline —
  it republishes the change so consumers notice — and it is optional:
  `LISTINGS_SWEEP_INTERVAL=0` turns it off and the product stays correct.
- The stored status is still the authority for **intent**: `sold`, `removed` and
  `suspended` are decisions, not clocks. A reader combines the two.

## Consequences

- **The board is correct with every worker down.** This is the entire reason for
  the design, and it is what makes the sweeper safe to disable.
- **`status` alone is not trustworthy**, so no guard may test it in isolation —
  see [0005](0005-reserved-is-a-derived-state.md) for what that cost once.
- **Storing `state` anywhere is a bug, not an optimisation.** A `state` field
  written into a search document goes stale the second a hold ends, and a
  materialized "visible" boolean needs a writer at every deadline — which is the
  design being rejected, reintroduced through the back door.
- **Every reader needs a clock**, including tests. A repository test that expires
  a listing has to age *its own* row: a test that ages every row in the table
  wipes a developer's data, which has happened.
- **The derivation is shared, so it can be tested once.** `listingstate`'s table
  test is the whole lifecycle rule in one place, and both services fail the build
  if they drift from it.

## Alternatives considered

- **The sweeper as the mechanism** (status is flipped at the deadline and readers
  trust it). Rejected: correctness would depend on a background job being alive,
  and a slow sweep would be indistinguishable from a bug.
- **A materialized `is_visible` column or a `state` word in the search document.**
  Rejected: it is the same design with a cache in front, and the cache needs the
  same writer.
- **Database triggers** keeping a derived column in step. Rejected: the derived
  value would still need a clock (a trigger fires on write, not on time), and the
  logic would live where neither the code nor the events can see it.
- **Compute the state in each service.** Rejected: two derivations of one rule is
  the drift this repository already refuses everywhere else (`cardattrs`,
  `listingstate`).
