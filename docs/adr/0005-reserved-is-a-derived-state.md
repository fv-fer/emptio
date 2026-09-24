# 5. `reserved` is a derived state, and `onOffer` is the question to ask

- **Status:** Accepted
- **Date:** 2026-09-21
- **Related:** [0004](0004-deadlines-compared-where-they-are-read.md), [0003](0003-search-index-is-a-projection.md)

## Context

A reservation is a hold a buyer asks for and a seller accepts: "keep this for me
until Saturday". While it is live, the listing is still the seller's and still on
the board, but it is not simply *active* — a second buyer should see that it is
held, and the two parties should be able to talk about it without someone else
walking in and buying it.

The stored status is a union of six words — `active | sold | expired | paused |
suspended | removed` — chosen by the product's intent. A hold is not an intent;
it is a clock. But every guard in the service was written as
`if state != "active" { refuse }`, which quietly assumed the union was closed.

## Decision

- **`reserved` is never written to `listings.status`.** It is derived by
  `listingstate.StateOf` from `reserved_until`, exactly like `expired` and
  `paused` ([0004](0004-deadlines-compared-where-they-are-read.md)).
- **A hold is one row** in `listing_reservations`, guarded by two partial unique
  indexes `uq_reservations_active` and `uq_reservations_pending`, so the database
  — not a service check-then-write — is what makes "at most one live hold per
  listing" true. Accepting is **one CTE statement** that writes the row and
  `listings.reserved_until` together.
- **The question "is this listing still on the board?" is asked as
  `service.onOffer(state)`**, which means `active` **or** `reserved`. A refused
  write on a held listing answers `sharederrors.ErrCodeListingReserved` → 409.
- **The union lives in `internal/go/pkg/listingstate` with a table test**, and
  every service derives from it rather than switching on strings.

## Consequences

- **This decision was paid for by a bug.** When `reserved` joined the union, a
  seller could no longer mark a held listing as sold — the transition asked for
  `active`, and a held listing is not `active`. Nothing failed to compile: the
  states are strings, so a closed union in Go is a convention, not a type. The
  fix was `onOffer`, and the lesson is that a new state requires **grepping for
  every equality test on the old one**.
- **Consumers must ask the derived question.** The search projection, the chat
  freeze and the seller's own card all care about "on the board", not about the
  literal word `active`.
- **`archived` is retired.** It survived only so that replayed history could be
  read; nothing produces it. A reader that meets it treats it as gone.
- **What the chat freeze does with it is deliberately permissive**: the freeze is
  fed by `listings.reservation_changed` and fails open. A hold that ends slightly
  late in the projection is a chat that stays open a minute too long, which is a
  far better failure than a chat that closes because listings-service was
  restarting.

## Alternatives considered

- **A seventh stored status, `reserved`.** Rejected: it would need a writer to
  clear it at the deadline — the design [0004](0004-deadlines-compared-where-they-are-read.md)
  rejects — and it would make a hold indistinguishable from a decision.
- **A boolean `is_reserved` on the listing.** Rejected: two sources for one fact,
  and a boolean cannot say *until when*, which is the only thing the UI shows.
- **Enforce one live hold in the service with a check-then-write.** Rejected: the
  race between two buyers tapping accept is exactly what a partial unique index
  settles for free, in one round trip.
- **A typed state union in Go** (a named type with constants and no untyped
  strings). Not rejected on merit — it is the better long-term fix and the
  strings-only convention is what let the bug through. It is not in this
  workstream because it touches every service, and the table test plus `onOffer`
  covers the failure that actually happened.
