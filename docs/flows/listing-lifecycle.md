# The listing lifecycle

One listing's whole life in listings-service: the six stored states and the seventh
derived one, the deadlines that decide visibility, the seller's moves and the
moderator's, the sweeper, the reservation domain, the pins and streets a listing is
placed by, and the events every one of those facts leaves behind. `docs/architecture.md`
is the map of the platform; this is the reasoning behind one service's decisions, and the
comments in `services/listings/` point here when a rule needs more room than a line or
three.

Every fact below used to live in a comment. Nothing here is a summary of the code — it is
what the code cannot say in the space a comment has.

## The flow at a glance

The whole life of one listing at a glance, from the write that creates it to the two
readers that decide whether a buyer can see it.

```mermaid
flowchart TB
    C["client"]
    G["gateway"]
    L["listings-service"]
    PG["Postgres"]
    K["Redpanda"]
    S["search-service"]
    ME["Meilisearch root-category index"]
    SW["the 60 s sweeper"]
    A["auth-service"]
    R["a reader"]
    C -->|publish a listing| G
    G -->|forward the write| L
    L -->|insert inside one transaction| PG
    PG -->|committed row| L
    L -->|listings.created, published AFTER the commit| K
    K -->|deliver to the consumer group| S
    S -->|one document in the root-category index| ME
    C -->|mark it sold, then confirm the sale| G
    G -->|the sale route and the buyer's confirmation| L
    L -->|sales.confirmed| K
    K -->|one verified sale per DISTINCT buyer| A
    PG -->|the listing read compares the deadline| R
    ME -->|the search filter compares the same deadline| R
    SW -->|makes the stored status agree, and never more| PG
```

---

## 1. The states

The six stored states and the seventh derived one, in one picture with what moves a
listing between them.

```mermaid
stateDiagram-v2
    [*] --> active: the seller publishes the listing
    active --> reserved: an accepted hold, derived per read, never stored
    reserved --> active: the hold deadline passes, compared at read time
    active --> sold: the seller marks it sold
    active --> paused: the seller takes a holiday of 1, 3 or 7 days
    active --> expired: the duration runs out
    active --> suspended: a moderator reviews it
    active --> removed: the seller or a moderator removes it
    reserved --> sold: sold ends a live hold on the spot
    reserved --> paused: pausing a reserved listing ends the hold
    reserved --> removed: removal ends a live hold
    reserved --> suspended: a suspension ends a live hold
    paused --> active: the holiday ends, or the seller returns early
    paused --> sold: the seller came back and sold it offline
    paused --> removed: the seller or a moderator removes it
    expired --> active: renew republishes it with a fresh duration
    suspended --> active: a moderator approves, the clock resumes
    suspended --> removed: a moderator rejects
    sold --> removed: the retention pass, 30 days after the sale
    removed --> [*]: final, and the only state that leaves the index
    state "archived - retired, nothing reads or writes it" as archived
```

Six states are stored in `listings.status`:

| state | who sets it | what it means |
|---|---|---|
| `active` | the seller publishing | on the board, deadline running |
| `sold` | the seller | the offer is over, the ad is still advertised for a day |
| `expired` | **time** — the sweeper | the duration ended |
| `paused` | the seller | a holiday, and it returns by itself |
| `suspended` | a moderator | under review, and it returns by decision |
| `removed` | the seller or a moderator | final; the only state that leaves the index |

A *seller's* holiday is `paused` and a *moderator's* review is `suspended` — never the
same word, because a buyer reading a card should not have to guess which one happened.

`reserved` is the seventh and is **derived, never stored**: an accepted hold is running on
an otherwise active listing. `archived` is retired. It described two very different things
at once — a seller taking an ad down and a moderator pulling it — and a buyer could not
tell which. Nothing in this service can read or write it (the database `CHECK` rejects
it), so it has no constant here; the only code that still understands the word is the
search consumer, which sees it in replayed topic history and deletes the document exactly
as it does for `removed`.

**The state constants are aliases of `internal/pkg/listingstate`, not a second set of
string literals.** Both this service and search-service badge a card from `state`, and two
spellings of "suspended" is precisely the drift the shared derivation exists to prevent.
`model.StateOf` is a thin wrapper over that shared function; the search consumer calls the
same one.

### What the clock can change

Only three rows can read differently from their stored status:

- an `active` listing whose deadline has passed reads as `expired` — **this is what makes
  an expired ad disappear at its deadline with every worker down** (D1), so the sweeper is
  never load-bearing for correctness;
- a `paused` listing whose holiday has ended reads as `active` again;
- an otherwise-active listing with a live hold reads as `reserved`.

`sold`, `suspended` and `removed` never change with the clock: a suspension has no deadline
at all, and a sale is undone by the seller, not by time. They win over a hold, and so does
an expiry — a hold on an ad that has since been sold or has run out is not a hold.

## 2. Deadlines, and where they are read

Four columns are the same idea: the column is the fact, every reader compares it against
its own clock, and a job only makes the stored row *agree*.

- `expires_at` — the duration the seller bought. `NULL` means unlimited, and **NULL is the
  only authority for unlimited**; `duration_days = 0` on its own is not.
- `visible_until` — when advertising stops. It equals `expires_at` while active, and
  becomes `sold_at + SoldSearchGrace` once the listing sells. A sold ad stays in search
  (badged "Prodano") for 24 hours and then leaves **with no job involved**. `sold` needs
  no sweep: leaving search is a deadline, not a state change.
- `paused_until` — the end of a seller's holiday. Returns by itself.
- `reserved_until` — the end of an accepted hold. A denormalised copy of the active
  `listing_reservations` row's `ends_at`: the ROW is the truth for **who**, this column is
  the truth for **when**. A hold on a listing that is no longer active is not a hold, so
  every transition off `active` clears it.

`model.VisibleSQL` is the Postgres twin of the search index's visibility filter, and
`model.Visible` is the in-Go form. `paused` and `suspended` rows never satisfy the first
line of the SQL at all, which is what makes both invisible everywhere regardless of their
deadlines; the second term is what a sold listing runs out of when its grace window ends.
The three implementations must answer exactly the same question, and the drift test in
`tests/repository` asserts all three against one fixture table.

Two consequences worth keeping in mind:

- **Deadlines are computed by the database clock wherever they are compared.** A state
  change's new deadline and the comparison that ends it come from one clock (D3), never
  from an app clock on a possibly-different machine. A caller may PIN that clock for a
  test; it may not set it.
- **A derived state is never stored.** A search document carries raw deadlines and
  `internal/pkg/search.DecorateHits` derives `state` on every hit at read time — a `state`
  word baked in at projection time goes stale the second a hold ends.

`days_left` deliberately reports the seller's own duration, not the advertising window:
"how much time is left on this listing" is the question the seller asks, and a sold
listing's grace window is not that.

## 3. Transitions are one guarded statement

Every state change is **one statement whose `WHERE` clause names the state it expects to
find**. That single rule buys three things: two writers on the same row (a seller action
and the sweeper) serialise instead of losing an update — the loser is a no-op, not a
corrupted row; a retry is harmless; and the deadlines are computed by the same database
clock that compares them.

Each transition returns whether it applied, and a `false` is reported as a 409 rather than
swallowed, so a lost race is visible instead of silent.

Two rules run through the seller's side:

- **Transitions are checked against the DERIVED state, not the stored status**, because
  that is the state the seller is looking at. A listing whose deadline passed a second ago
  already reads "istekao", so it must be renewable then and there, sweeper or no sweeper.
- **Ownership failures are 404, never 403.** Another seller's listing should not even be
  confirmed to exist. (The one deliberate exception is the buyer's sale confirmation —
  see §6 — because the listing is already public and hiding it would be theatre.)

Every seller status change is also refused with 409 while the listing is `suspended`: it is
under review, and the seller has no move.

### The seller's own moves

`PATCH /listings/{id}/status` accepts four target states:

- `sold` — from `active` or `paused`; a paused listing can be sold too (the seller came
  back and sold it offline), which is why that guard asks "on offer OR paused" rather than
  just `onOffer`. This route is the shortcut that marks the listing sold **without** naming
  a buyer; the full flow is §6.
- `paused` — from `active`, with `days ∈ {1,3,7}`. Pausing a RESERVED listing is allowed and
  it ENDS the hold: the seller is away, the buyer's promise cannot be kept, and the buyer is
  told rather than left holding a listing that is not on the board. Refusing the pause would
  trap the seller in a hold they can no longer honour.
- `active` — from `paused` only: an early return.
- `removed` — from anything except `removed`/`suspended`; final.

`expired` and `suspended` are rejected with 400 for everyone. A deadline expires a listing,
not a client, and suspension is a moderator's decision on its own admin-only route.

A **sold** listing is not the seller's to erase. Its record is what the buyer was asked to
confirm, and deleting the ad right after somebody put their name on it would make the
confirmation meaningless; it leaves the board by itself once the retention window passes
(§5). The API refuses for the same reason the interface stops offering the button.

### The hold ends with the offer

A listing that has left the board cannot be held: a hold on an ad nobody can buy is not a
hold. `sold` and `removed` end a live hold on the spot, and so does `paused` — the seller is
away, and the buyer who was holding it has to be told either way, which is what ending the
reservation row does. A moderator's `suspend` or `reject` does the same.

### What a published listing still accepts

A published listing accepts **only** `price_cents` and `description`. Re-sending a field
with the value already stored is a no-op rather than a change, which keeps retries
idempotent; `duration_days` is rejected outright because it is a create/renew decision, not
an edit.

The reason is that changing a title, category or photo set of an ad other people have
already viewed is bait-and-switch, and the ones who pay for it are buyers.

A `removed` listing is readable in full only by the person who removed it. Anybody else
gets the same state — so a dead link explains itself instead of looking like a typo — with
description, photos, attributes and street stripped. There is no session-less way to see a
taken-down ad's text, and the saved page (§8) applies exactly the same rule rather than
inventing one of its own.

## 4. Renew, pause, resume and moderation

**Renew** republishes a listing only from `expired`, with a fresh duration (its own tier
unless the body asks for another). `removed` is final — the seller publishes a new listing
instead, which is what keeps "ukljoneno" honest — and everything else is already live. The
statement's `WHERE` also accepts an `active` row whose deadline has already passed: between
the deadline and the next sweeper tick such a listing reads as "istekao" to its seller, and
refusing the button they are looking at would be a lie about what the API already told them.

**Pausing freezes the remaining duration.** A pause's length is known up front, so the
deadline is extended by exactly the pause at pause time: a seller who takes a week off does
not lose a week of their 30 days. An unlimited listing stays unlimited. **Resuming early
hands the unused days back** — `expires_at` loses exactly the remainder of the pause, with
`GREATEST(paused_until - NOW(), 0)` so a sweep that has not run yet cannot ADD time. The
automatic resume in the sweeper deliberately does neither: the extension was already
applied when the pause started, and touching it there would extend the listing twice.

**Suspension stops the clock.** A suspended listing disappears from every read and its
`expires_at` is left exactly as it was, because the length of a review is not known in
advance. Approving restores `NOW() + (expires_at - suspended_at)` — a listing suspended with
five days left comes back with five days left however long the review took. Rejecting ends
the review by removing the listing, keeping the moderator's reason so the seller is told
why, once, rather than left with a bare "uklonjeno".

## 5. The sweeper

One tick of the sweeper: what it makes agree, what it deliberately leaves alone, and
the readers that never wait for it.

```mermaid
sequenceDiagram
    autonumber
    participant SW as the sweeper
    participant PG as Postgres
    participant K as Redpanda
    participant ME as Meilisearch
    participant R as a reader
    SW->>PG: take the session advisory lock
    PG-->>SW: one sweeps, the other replicas skip the tick
    SW->>PG: active to expired, once the duration ran out
    SW->>PG: paused to active, once the holiday ended
    SW->>PG: pass 1, holds whose ends_at has passed
    SW->>PG: pass 2, asks nobody answered within 48 h
    SW->>PG: pass 3, reservations whose listing left the board
    SW->>PG: sold ads past 30 days of retention become removed
    SW->>PG: ClearStaleReservedUntil heals a half-finished write
    Note over SW,PG: suspended is never touched, a review has no deadline
    SW->>K: publish the change after the commit
    Note over SW,R: none of that is what ENDS a hold or an ad
    R->>PG: the listing read compares visible_until itself
    R->>ME: the search filter compares the same deadline
    Note over R,PG: so an expired ad disappears with every worker down
```

The sweeper materialises what time does, so the stored status agrees with what every read
already reports. It flips exactly two things: `active → expired` when the duration runs out,
and `paused → active` when a holiday ends.

**Nothing else.** `sold` needs no sweep — leaving search is a deadline, not a state change.
`removed` is a seller or moderator action. And `suspended` is NEVER touched: a review has no
deadline, which is what "a suspended listing cannot expire" means in code — the expire query
only looks at `active` rows.

A third pass is not a state change but a cleanup: **sold ads past `soldRetention` (30 days)
are removed for good.** A finished ad has done its job, the chat has settled, and leaving it
— and its search document — in the working set forever is what makes the catalogue grow
without bound. Removal is the state that also deletes the search document, so this is the one
pass that keeps the INDEX from growing with finished ads. It writes nothing into
`listing_removals`: that ledger rations what the SELLER does, and a system cleanup must not
spend the seller's allowance. (`0` disables the pass.)

Mechanically: both statements are batched (`sweepBatch`, 500) and idempotent, and both key on
the semantic deadline (`expires_at`, `paused_until`) rather than `visible_until` — the sweep
expresses "the duration ended", not "stop advertising". Partial indexes make each a plain
index scan whose cost is proportional to the rows DUE, not to the size of the table. A second
pass with the same clock changes nothing.

The whole pass is guarded by a **Postgres session-level advisory lock**, so running the
goroutine on every replica is safe: one sweeps, the others skip the tick, and skipping is not
an error. The lock is held on one pooled connection for the pass and released explicitly; a
crashed sweeper drops the connection with it, so a dead process can never block the next tick.

`LISTINGS_SWEEP_INTERVAL` defaults to 60 s and `0` disables the sweeper entirely — one-shot
tools and tests must never sweep as a side effect of starting a process, and a deployment
that wants the sweeper as a separate job can turn it off here and call `make sweep`. A
malformed interval is a hard startup error rather than a silent "expire nothing".

### The three reservation passes

The sweeper also closes reservation rows, in this order and in a single pass:

1. **holds whose deadline passed** — `active` rows past `ends_at`, ending the row and clearing
   `reserved_until` in the same statement;
2. **asks nobody answered** — `requested` rows older than `ReservationRequestTTL` (48 h). A
   request is not a hold: the listing was never frozen and the column was never set, so this
   touches one table;
3. **rows whose listing has left the board** — deliberately AFTER the expiry above, because a
   listing that just expired is exactly what it is looking for.

**None of that is what ENDS a hold.** Every reader compares `ends_at` against its own clock,
so the hold is over the second the deadline passes with every worker down. The sweeper makes
the ROW agree and publishes the fact the letters and the messaging projection are built on.

Pass 3 is the net under the paths that take a listing off the board. Those paths end their own
holds directly, so it exists for the ones that do not: a replica that crashed mid-request, or
a future transition somebody forgets to wire up.

Finally, `ClearStaleReservedUntil` enforces the invariant the whole feature leans on —
`listings.reserved_until` is set exactly while an `active` reservation exists. It is one
idempotent statement, cheap because the partial index only covers the rows that carry a
deadline, and it is what makes a half-finished write heal by itself instead of leaving a card
badged "Rezervirano" for good.

## 6. Selling

A sale from the seller's mark to the entry auth-service keeps for it.

```mermaid
sequenceDiagram
    autonumber
    participant SE as the seller
    participant B as the buyer
    participant L as listings-service
    participant PG as Postgres
    participant K as Redpanda
    participant A as auth-service
    SE->>L: mark the listing sold, naming the buyer if there is one
    L->>PG: one guarded statement, WHERE names the expected state
    PG-->>L: sold, and sold_to_user_id records the name
    L->>PG: visible_until becomes sold_at plus the 24 h grace
    Note over SE,L: that alone proves nothing, the seller could name anyone
    L-->>SE: sold, and still advertised for a day
    B->>L: the buyer confirms the transaction in the chat
    L->>PG: guard on the buyer, on sold, on no confirmation yet
    PG-->>L: sale_confirmed_at is set once
    Note over B,L: a caller who is not the buyer gets 403, not 404
    Note over L,K: a double click is a no-op, auth is told once
    L->>K: sales.confirmed
    K-->>A: deliver to the consumer group
    A->>A: project one verified sale per DISTINCT buyer
    Note over A: its key is the pair seller_id and buyer_id
    L-->>B: 200
```

The flow is two statements, and the asymmetry is the point:

1. The seller marks the listing sold and may pick WHICH of the people who messaged them
   bought it (`sold_to_user_id`). **That alone proves nothing** — the seller could name
   anyone.
2. That buyer confirms the transaction in the chat (`sale_confirmed_at`). The confirmation is
   what counts, and it is the buyer's own authenticated action, so no seller can inflate
   their own record.

A seller's verified sales are then the number of **DISTINCT buyers** they have confirmed with:
five sales to two people is two verified sales, not five. That count is deliberately NOT
computed in listings-service. Every confirmation is published as `sales.confirmed` and
auth-service projects it into its own `verified_sales` table, whose `PRIMARY KEY
(seller_id, buyer_id)` makes the distinctness a property of storage. A `COUNT(DISTINCT …)` on
this side was the same rule implemented a second time, with no caller to keep it honest.

The confirmation is idempotent by construction: the statement is guarded on the buyer's own
id, on the listing being `sold`, and on the sale not having been confirmed already, so a
double click is a no-op and auth-service is never told twice about the same pair. A caller
who is not the buyer gets **403, not 404**: the listing is already public, so hiding it
would be theatre, and "you are not the buyer of this ad" is a sentence the interface can
show.

`buyer_id == ""` means "sold to somebody else" and is a first-class answer — plenty of sales
happen over the phone or in person.

### The take-down quota

A seller may take down at most **5 listings per 30 days**. A removed listing is final and
invisible everywhere, while a sold one keeps its history and tells buyers the item is gone —
so the quota makes the honest action the cheap one. The sentence a refusal carries names the
alternative for exactly that reason.

The quota applies to the SELLER's manual removals only; the automatic cleanup of stale sold
listings never touches it. It is checked before the write and recorded after it, so a refused
or raced removal never burns a slot — and if the ledger write itself fails, the removal has
already happened and the error is logged rather than returned, because failing the request
now would be a lie.

`GET /me/removal-quota` exposes the same number beside the remove button, so the rule is a
fact the seller can see rather than a surprise conflict.

## 7. Reservations

A buyer asks a seller to hold a listing for 1, 2 or 3 days; the seller accepts; a deadline
does the rest. **A reservation is a DEADLINE, not a daemon**: every reader — the listing's
derived state, the search document's badge, the messaging freeze — compares `ends_at` against
its own clock, so a hold that runs out ends on time with every worker down. That is the same
promise `visible_until` makes for an expiry.

The one statement that turns a request into a hold writes BOTH the row and
`listings.reserved_until`. A row that says `active` on a listing whose column is empty is a
listing that reads as available while nobody may write on it.

The clock starts at ACCEPTANCE, not at the request: a request that sat unanswered for a day
and a half does not eat the hold.

### Statuses and reasons

`requested` and `active` are the two live ones — the partial unique indexes are written
against exactly those spellings — and `declined`, `cancelled` and `ended` are terminal. A
status says HOW a reservation finished; the reason says WHY, which is what a letter, a log
line and a moderator's question all need.

`ReservationSource` has a second value, `instant`, for a paid hold nobody has to accept. It
arrives with the coins/payments phase; the column exists now so that phase does not have to
migrate a live table to tell the two apart.

### The guards, in the order somebody hits them

| rule | answer |
|---|---|
| a seller cannot reserve their own listing | 400 |
| anyone cannot reserve a listing that is not `active` | 409, state named |
| a buyer cannot ask twice while one ask is pending | 409 |
| the 11th ask on one listing | 409 |
| `days` outside 1–3 | 400 |
| accept/decline by anybody but the seller | 404, not 403 |
| accept while another hold is running | 409 |

The last one is worth its own sentence: a stranger gets 404 because somebody else's
reservation id is not theirs to confirm, while the seller gets 409 because the state of their
own listing is theirs to know.

Two caps shape the panel rather than the demand: `maxPendingReservations` (10) unanswered
requests per listing, so a seller who has been away a week opens a readable list instead of a
hundred rows — the eleventh is refused with a sentence and may be made again once some of the
first ten are answered — and `ReservationRequestTTL` (48 h), after which an unanswered ask
answers itself, because a request open forever keeps a buyer waiting on a listing somebody
else has since bought.

An acceptance auto-declines every OTHER pending request on that listing — many requests, one
hold. Both sides hear about it, and the auto-decline is the same sentence as an explicit one,
because to the person reading it that is what it is.

`DELETE …/reservations/{rid}` means three different things depending on who calls it: the
buyer takes back an unanswered ask (`cancelled`/`withdrawn`), the seller refuses a pending ask
outright (`declined`/`declined`), or the seller ends their own running hold
(`cancelled`/`seller_cancelled`). Anybody else gets 404: the reservation exists, but not for
them.

### What the public read of a hold may contain

`ReservationState` is the public, viewer-aware view and has **no ids in it at all**: the
listing's derived state, when a running hold ends, whether the caller holds it, and the
caller's own outstanding ask. `buyer_id` reaches the seller (they have to know who is asking
before they can decide) and the buyer themselves (their own row), and the seller's inbox route
answers anybody else with a 404. The route sits behind OPTIONAL auth because the answer has a
viewer-shaped part and the listing page is a server component carrying no token.

A deadline in the past is not a hold, so the panel never shows "Rezervirano do <jučer>".

## 8. Saved listings and the hearts

The saved rows live in **listings-service**, beside the listings they point at, and that is
the decision the whole feature turns on. A saved SEARCH is a query — its vocabulary is
search-service's and its alerts can only come from the index sweep. A saved LISTING is a
reference to a listing, and everything the saved page must render (the six states, the derived
state, what a stranger may see of a removed row, the hold) is this service's knowledge.

The index is built not to answer "show me this listing anyway": it deletes removed documents
and filters the other hidden states out of every query. So the saved page reads the same JOIN
every other listing read uses — same column list, same `scanListing`, same resolved pins — and
**nothing gains a way to look past the filter**. That is also why there is no snapshot table
anywhere in the feature and why the page never touches Meilisearch.

There is deliberately no visibility predicate in the saved queries either: the caller's own
saved ids ARE the filter, and nothing there is reachable with somebody else's id.

### Counts are counted

`SaveCounts` counts ROWS rather than reading a counter column, and that is the design: a heart
count is a public number that a card, a listing page and the search index would each be showing
a copy of, and copies drift. `saved_listings` is the only place a save exists, so this is the
only place the number comes from, and `idx_saved_listings_listing` already serves exactly that
shape.

The ids a caller passes are the ORDER and the universe, not a filter: `unnest` gives back one
row per id asked about, LEFT JOINed to the grouped counts, so a listing nobody has saved
answers **0 instead of being missing** and a client can zip the answer straight onto its cards
with no map and no default.

**HOW MANY people saved a listing is public; WHO saved it is not.** That is why
`GET /listings/save-counts` carries no token and a signed-out visitor's cards show it too,
while `GET /me/saved-listings/ids` stays behind auth. The number is the listing's own standing
and is identical for every reader; the bookmarks are the account's.

Implementing it this way is the reason "sort by most saved" is impossible by construction
instead of subtly wrong, and why the count deliberately does NOT ride into the search document
the way `views` does: a counter pushed through `listings.updated` would be a second copy able
to disagree with the listing page after any lost publish, and would re-score the listing in
trust-service on every heart click. The price is one extra batched request per page of cards.

Saving is idempotent (`ON CONFLICT DO NOTHING`) and unsaving is too, which is what makes the
heart safe to press twice. The per-account cap (500) is applied INSIDE the insert statement,
because two taps in flight would otherwise both pass a separate check; a save beyond it is
refused with a sentence rather than silently dropping the oldest, since a bookmark that
disappears on its own is worse than a button that says no. A listing that does not exist is a
foreign-key violation reported as not-found: a bookmark pointing at nothing is a broken row.

## 9. Pins and streets

**A listing has no coordinates of its own.** It points at a `locations` row, and the pinpoint
every map surface reads is resolved on one short ladder, server-side, so REST reads AND the
Kafka event (and therefore the Meilisearch `_geo`) always agree:

| rung | source value | what it is |
|---|---|---|
| P1 | `seller` | dragged/tapped by the seller on the sell page |
| P2 | `street` | resolved from the street name |
| P0 | `location` | deterministic spread around the location centroid |

P0 is what ships. A stored pin wins outright and is never spread — it is the truth. Everything
else gets `ApproximatePin`, which is deterministic in `(listingID, locationType)`: the same
listing always lands on the same spot, so pins never jitter between requests, refetches,
restarts or platforms, while listings that share a location spread apart instead of stacking on
one marker.

The offset is a uniform point inside a disc: the angle and the distance come from two
independent halves of an FNV-1a hash of the listing id, and the distance is sqrt-distributed so
points do not clump at the centre. The location type only sets the radius — country rows return
the centroid unchanged, since they have no area circle and no pin worth spreading. The radii
stay well under the smallest "approximate area" circle (`neighbourhood ≈ 3 km`, owned by
`@emptio/geo` in TypeScript) so a spread pin never escapes the area drawn around it, while
still being wide enough that co-located listings visibly separate at street zoom.

`PinSpreadVersion` identifies the algorithm. Bumping it moves every already-published pin, so a
bump also requires `make republish` — hence the golden-vector test that pins this version's
output.

Pin resolution happens in exactly one place, `scanListing`, and the STORED columns are left
untouched there while the effective point is derived into `Lat`/`Lon`/`PinSource`. `Update`
writes the stored columns back verbatim, so mixing the two would overwrite a seller's own pin
with the spread's `location` label. `pin_source IS NULL` stays the single unambiguous test for
"this listing has no pin", which is why a nil pin clears the columns rather than writing
empty strings.

### Checking a submitted pin

Two guards, and they are deliberately different in kind:

- a **coarse sanity box** (Croatia plus a pad). It is NOT a border test — a rectangle that
  contains Istria necessarily contains Trieste — it only catches garbage: an unset pin sent as
  `(0, 0)`, a hemisphere/lat-lon swap, a scanned-in address.
- a **distance cap** against the listing's own location row (`maxPinDistanceM`, 50 km). This is
  the check that actually rejects nonsense, and it is deliberately NOT the curated per-city
  radius table: `@emptio/geo` owns that one, in TypeScript, and duplicating it here is exactly
  the cross-language drift the maps parity contract warns about. The client draws the
  approximate-area circle and warns when a drag leaves it; the server only refuses the
  impossible, i.e. a "Zagreb" listing pinned in Split.

### The street table

`streets` is the vocabulary the sell page suggests from and what a typed street resolves
against — **there is no geocoder in the stack**. It is derived from the OSM extract by
`make maps-streets` and loaded by `make load-streets`, which does two things the extract
deliberately does not, because both need the seeded taxonomy:

1. **Assignment** — every street way is attached to its nearest seeded city or neighbourhood.
   The sell page only offers seeded locations, so streets must be bucketed by the same
   vocabulary; ways farther than `-cap-km` from any seeded row are dropped.
2. **Clustering** — OSM splits one street into many ways. Ways sharing a name within
   `-cluster-m` of each other become ONE row whose point is the length-weighted mean of its
   pieces, so "Ilica" is one suggestion and not forty. The merge is a **union-find**, and that
   matters: greedy "attach to the nearest cluster so far" was tried first and fragmented long
   streets — a 2.3 km street mapped as 35 pieces came out as three suggestions, because whether
   two clusters merged depended on the order the ways happened to arrive in (measured on Ilica
   in Zagreb). Union-find is order-independent.

Ids are derived from the sorted position within the `(city, name)` group, so the same artifact
always produces the same rows: re-running the loader is a no-op and a listing's `street_id`
keeps pointing at the street it resolved to. The load goes through a temp table because
Postgres has a limit on bind parameters and ~80k rows will not fit in one statement — and
because it makes the prune a set operation instead of an `ANY(...)` over tens of thousands of
literals.

The matching form is computed by **Postgres**, through one expression used both when streets
are loaded and when they are looked up, so the two sides can never disagree. `unaccent` knows
far more characters than a hand-written table would, and Croatian sellers type diacritics
inconsistently ("crnomerec" for "Črnomerec"). The loader's `nameKey` is a *grouping* key only.

Suggestions are scoped to the city **plus its neighbourhoods**: a street is assigned to the
seeded row it is nearest to, and inside a city that has neighbourhood rows nearly everything
lands on a neighbourhood (Zagreb: 236 streets on the city row, 5 077 across its ten
neighbourhoods) — so a seller who picked only "Zagreb" would otherwise see almost nothing. One
row per street NAME, longest stretch winning, because a street mapped in disconnected stretches
(Ilica in Zagreb exists as three, separated by gaps larger than the loader's merge radius) would
otherwise fill the dropdown with three identical-looking entries. Ranking is exact name, then
name-prefix, then trigram similarity, then segment count, then alphabetical — so "ilica" ranks
"Ilica" above "Ulica Ilice", and a street mapped in many pieces beats a one-segment namesake.
A county or the country has no street scope at all and returns an empty list rather than an
error: nothing matching is a normal answer to "which street is this?", and the seller can
always type their own text and drag the pin.

The seller-entered `listing.street` is display-only free text and is never geocoded. It is
capped at 120 characters: a street name plus number fits comfortably, and anything longer is
almost certainly a paste of a whole address block.

## 10. Taxonomy and the vehicle catalog

Category attribute schemas are DATA, not code. `GET /categories/{id}/attributes` resolves
**inheritance at query time**: a category inherits all its ancestors' attributes, and a child
definition with the same key overrides the ancestor's. `Create`/`Update` validate a listing's
attributes against that resolved schema — required present, no unknown keys, values
type-checked — and a category with no registered schema accepts anything, which is what keeps
pre-schema listings valid.

`search_template` is the curated "show for search" key list: a category that has one exposes
only the listed keys to search UIs (`in_search`), and every other category exposes all its
searchable attributes. `card_attrs` is the curated set of chip keys; an empty list is a real
answer, and the shared `cardattrs` package then derives up to three keys from the schema.

The manufacturer/model catalogs are seeded by a **separate** command from the taxonomy seeder.
A catalog file's DIRECTORY pins its category, which is how a manufacturer spanning several
categories (Apple → phones + laptops, Honda → cars + lawn-mowers) ships one model file per
category; every `models` row carries its `category_id` and model lists always resolve per
category. Engine rows are created whenever a file carries generations — today only car files do
— and engine column names mirror the `category_attributes` keys so the sell flow can copy a row
straight into listing attributes, with `fuel`/`gearbox`/`drive_type` normalized to the Croatian
enums at seed time (empty when the source value cannot be mapped, and the seller then picks
manually). The "line" (e.g. "Corolla Sedan (2022)") is flattened onto the engine row rather
than being a separate table.

Categories that only need a brand picker (televisions, tools, white goods, watches, the
commercial-vehicle leaves, ...) ship NO model files: the curated mapping alone registers their
manufacturers, and a listed brand without a model file anywhere becomes a manufacturer-only row.

**The snapshot published on `taxonomy.changed` is read back from the DATABASE, not from the
file.** This is not academic: the seed command keeps a category the file no longer defines while
listings still reference it, and a category the search consumer has never heard of cannot route
a document — its listings silently land in the legacy fallback index and vanish from category
search (found exactly that way: one listing in a kept category, 35 rows against 34 documents).
The file stays the authority on attributes; the database is the authority on what exists.

## 11. Events and what other services rely on

Publishing is **after commit, and a failure is logged, never fatal**: a lost event costs
tidiness, not correctness, because the deadline is the truth and every read path derives from
it. The one exception is the one-shot republish tool, which returns its errors — a one-shot
tool must not report success after a partial run.

The two rules that bite:

- **Deadlines travel as unix seconds with `0` meaning "none"**, and the publisher must name
  every one of them explicitly. A field left out of the payload map does not error: Avro fills
  the schema default, the document then looks permanently visible, and the marketplace
  advertises expired ads. `TestPublishDeadlinesRoundTrip` asserts each one survives the wire.
- **New schema fields go at the END of the record only**, so a consumer running the previous
  build can still decode a document written by this one. `reserved_until` is the newest and
  sits last in both the struct and the schema.

`reserved_until` rides on EVERY listing event, read from the row at publish time — so a price
edit an hour after an acceptance cannot blank the card's badge. `listing_available` is the one
topic keyed by the listing for a fan-out: one fact about one listing, however many people it
reaches.

`listings.reservation_changed` is keyed by the **LISTING**, not the reservation, on purpose.
messaging-service keeps one row per listing, and two events about the same listing must land in
one partition in the order they happened — otherwise a redelivered `accepted` could arrive after
the `ended` that followed it and freeze a listing nobody holds. The row's deadline bounds the
damage anyway; the key is what stops it happening.

`notifications.requested` is keyed by the **ACCOUNT**: a person's letters are delivered in the
order they happened, which is the only ordering that matters to somebody reading "somebody wants
to hold your listing" and then "the hold was cancelled".

### The letters

listings-service is the only place that knows BOTH facts these letters need — that something
happened to a hold, and who the people are — so all of them start here. None is a synchronous
call: each is a `notifications.requested` event published after the write commits and never able
to fail it. This is the same pattern auth-service uses for its own letters.

| letter | who gets it |
|---|---|
| `reservation_requested` | the seller, when a buyer asks |
| `reservation_accepted` | the buyer, when the seller says yes |
| `reservation_declined` | the buyer, on a "no" — explicit, or automatic because somebody else was accepted first |
| `listing_available` | every SAVER, when a hold ends and the listing is back on the board |

`listing_available` is the one letter in the product somebody asked for by pressing a heart, and
it is a **BATCH on its own topic** rather than one request per saver: it is one fact about one
listing delivered to a list of people, the notification service fans it out exactly as it fans
out an alert (one e-mail to the contact on file, one push per registered device), and this
service never has to know how many devices anybody has. Two rules keep it honest: only a hold
that ran its FULL length is good news — one that ended because the listing sold or was taken
down is not "available again", and mailing that would be a lie — and only when the listing really
is back on the board as `active`. The person who HELD the listing is left out: they acted, the
savers were waiting, and "it is available again" addressed to somebody who just let it go is
noise. The batch is bounded (500), newest save first, so a truncated one reaches the people who
cared most recently.

The letter template names are **strings here and directories there**: the name crosses the wire
as its directory name, and that IS the contract. notification-service's purpose→kind test is what
stops a rename here from shipping a letter nobody can switch off.

**`to` is left EMPTY for e-mail.** That is how a producer that knows an account and not an address
asks for a letter at all: the notification service resolves the address — and the recipient's name
— from its own contact directory. Every service keeping its own copy of people's addresses would
be worse in every way, and it is why the request carries the other party's user id rather than
their name.

`until` is formatted HERE, not in the template: the templates are text files, and "3. 3. 2026." is
a sentence in them rather than a number three layers of code each format slightly differently.
The time is deliberately omitted — "do 3. 3. 2026." is the promise a seller makes, and the hour a
hold ends at is a detail the interface shows and a letter does not need.

## 12. Cross-service contracts worth naming

- **`emails_unverified` is a distinguishable 403.** Publishing a listing is one of the two writes
  an unconfirmed address may not make (messaging a seller is the other): it is the abuse vector,
  and everything read-only stays open. The refusal is `ErrEmailUnverified` and not the generic
  forbidden because the claim rides in the access token — a client whose token predates the
  confirmation can fix this itself by trading the token in, and can only know to do that if the
  refusal is distinguishable. An absent identity (an internal caller, a test) is not what the gate
  is about.
- **The letters link to the SITE, not the API.** `Config.SiteURL` is `APP_BASE_URL` (:3000); the
  gateway serves `/api/v1` and no pages at all. Getting these two mixed up is exactly what put a
  Next.js 404 in the unsubscribe link. The dev default is localhost rather than an empty link,
  because a letter that cannot be clicked is worse than one pointing at the wrong host.
- **The moderation route is gated inside the service as well as at the gateway**, on both
  `moderation` and the reports read — the service port is published on the host, and "the gateway
  checks it" is not a security boundary.
- **A report outlives its listing.** The admin read does not require the listing to exist: a report
  is a record of what somebody saw, and deleting the ad must not delete the evidence. The report
  event carries a COUNT for the fraud score, not the reasons people gave — those reach a human only
  through the admin read.
- **`ReportCount` means "how many reports this LISTING has"** everywhere: it is what the POST
  response carries and what the fraud score compares, so the admin list stamps the same total on
  every row rather than leaving zeroes that look like a bug.
- **Views are unique per person and published every time.** The `listing_views` row is inserted at
  most once; the `listings.views` counter is bumped only when that insert actually lands. The
  `user.viewed` event is published on every view regardless, because search-service keeps its
  recency and recommendation profile from it while deduplicating its own counter.
- **`GET /listings` with `?ids=` is bounded (20).** The endpoint is public and unauthenticated, so
  it must never be able to ask for the whole catalogue in one request; "give me these twenty" is a
  row on a listing page, not a way to walk the catalogue.
- **The `/me/listings` badge is a convenience, not the truth.** The reservation count is filled by
  ONE extra grouped query for the whole page, so a seller can see something is waiting without
  opening every ad; a failure there is logged rather than failing the page, because the panel on
  the listing page is the authoritative answer.
- **`card_attrs` is stamped on every read that hands listings to a client.** Not because the chips
  are always drawn, but because "some payloads have them and some do not" is the difference a
  person notices: the recently-viewed row showed chips when you were signed in (it came from the
  search index) and none when you were not (it came from here). The schema is resolved once per
  category per request — the query is a recursive CTE, and a page of 24 cars must not run it 24
  times — and the memo deliberately does not outlive the call: a cache would need invalidating on
  `taxonomy.changed`, and the seed is a command somebody runs by hand.

## 13. Keeping the projection honest

Three layers, in order of importance:

1. **The deadline decides visibility at query time.** Always right, even with every worker down.
2. **The sweeper makes the stored status agree**, and publishes the change.
3. **`make verify-search` says out loud when the index has drifted.**

The third is possible only because the projection is shaped for it: the index keeps exactly ONE
document per listing that is not `removed` — a paused, expired or suspended listing is hidden by
a filter, not deleted. So per root category the index document count must equal the non-removed
listings in that category's subtree. Fewer documents than rows means a publish was lost or a
delete was too eager; more means documents for listings that no longer exist. The tool exits 1 on
a mismatch so it can gate a release, and it reports the legacy fallback index separately — that
one holds documents whose category was unknown when the event arrived, and a listing which later
lands in its category index has a document in both until the fallback is pruned.

`make republish` rewrites every document, which is also what fixes documents written before the
visibility terms existed: the new filter would exclude them until something rewrote them.

## 14. Numbers, in one place

| name | value | what it bounds |
|---|---|---|
| `SoldSearchGrace` | 24 h | a sold ad stays advertised and badged "Prodano" |
| `soldRetention` | 30 d | a sold ad stays in the working set before removal (0 = off) |
| `ReservationRequestTTL` | 48 h | an unanswered ask waits before it answers itself |
| `maxPendingReservations` | 10 | unanswered asks one listing may carry |
| `removalQuota` / `removalWindow` | 5 / 30 d | a seller's manual take-downs |
| `maxSavedListings` | 500 | one account's bookmarks |
| `maxSavedNotify` | 500 | savers one `listing_available` batch reaches |
| `sweepBatch` | 500 | rows one sweeper statement flips |
| `maxPinDistanceM` | 50 km | a submitted pin vs the listing's location row |
| `maxStreetLen` | 120 | the display-only street line |
| `ReportNoteMaxLen` | 500 runes | a report's note — RUNES, because Croatian diacritics are two bytes each and a byte limit would cut a word in half |
| `PinMinLat`…`PinMaxLon` | 42.2–46.7, 13.3–19.6 | the coarse sanity box |
| browse limit | 40 default, 100 max | one page of the public board |
| `?ids=` on `/listings` | 20 | one row of cards, not a catalogue walk |
| `?ids=` on save-counts / saved-ids | 100 | the same bound for the hearts |
| saved page | 50 default, 100 max | one page of the saved list |
| duration tiers | 30 / 60 / 90 / 0 | `0` is unlimited, deliberately not `null` on the wire |
| pause lengths | 1 / 3 / 7 d | long enough for a trip, short enough not to hide an ad for months |
| hold lengths | 1 / 2 / 3 d | everything free until the payments phase |

The duration and hold tiers are the SERVER's authority, exposed at
`GET /listings/durations` and `GET /listings/reservation-options`: the sell page and the day
picker render the server's answer instead of hard-coding a list of their own, so the two cannot
drift. Every tier is free today, so `price_cents` is 0 and the client renders "Besplatno" from
that same field rather than inventing a currency or showing a fake price.

The duration tier sent on create is validated against the published list, so anything outside it
is a 400 rather than a silently-accepted number the sell page could never have offered. `0` is
deliberately not `null` on the wire: the same body shape serves create and a later paid renewal,
and Go's `*int` cannot tell an explicit `null` from a missing key.
