# Chat and reservations

How messaging-service works: what a conversation is, how a listing under an
accepted hold closes to everybody else, how a message travels to the other
participant, and where an attachment's bytes live.

This is the detail behind the comments in `services/messaging-service/`. It says
what is true and why; the code says what it does.

## The flow at a glance

This one picture is the whole reservation arc: the ask, the accepted hold, the event that carries the hold into messaging-service, the projection it is written to, the freeze that falls on everybody else, and the moment the hold ends.

```mermaid
sequenceDiagram
    autonumber
    participant B as buyer
    participant S as seller
    participant L as listings-service
    participant K as Redpanda
    participant M as messaging-service
    participant PG as Postgres
    B->>L: ask the seller to hold the listing
    Note over L: requested freezes nothing yet
    S->>L: accept, and the listing is held
    L->>K: publish listings.reservation_changed
    K-->>M: the active event reaches the consumer
    M->>PG: upsert one row for that listing
    Note over M: the row's meaning is its deadline
    B->>M: try to write about the held listing
    M->>PG: compare the deadline against NOW()
    PG-->>M: the hold is still live
    M-->>B: refused, so the thread is frozen
    S->>M: the seller writes to another buyer
    M-->>S: allowed, the seller is never frozen
    S->>M: mark it sold, naming this buyer
    M-->>B: a frame carrying kind and listing_id
    Note over B,L: the confirmation is recorded by listings-service
    L->>K: publish listings.reservation_changed (ended)
    K-->>M: the hold is over
    M->>PG: delete the row
    Note over M: the deadline ends a hold anyway
```

---

## 1. What a conversation is

A conversation is a **buyer↔seller thread bound to exactly one listing**. It has
four facts — `listing_id`, `buyer_id`, `seller_id`, `created_at` — and the pair
`(listing_id, buyer_id)` is UNIQUE, so a buyer opens one thread per ad and a
second attempt at the same ad is a **409**, not a duplicate row. The seller is
supplied by the client when the thread is opened, which is why the service
refuses an empty seller, refuses an empty buyer, and refuses a buyer equal to
the seller: three shapes of request that would otherwise create a thread nobody
can answer.

Ownership is checked on **every** read and write, and the answer is always the
same: a non-participant gets `not found`, never `403`. A 403 would confirm that
the conversation exists, and the existence of a thread between two other people
is not something a stranger is entitled to learn.

`ON CONFLICT DO NOTHING` loses the rows-affected signal, so `CreateConversation`
re-reads the pair and reports a conflict when it finds a row with a different
id — the conflict is detected rather than inferred.

### The list

`GET /api/v1/conversations` is the screen a seller opens most, so it is answered
in a **fixed number of queries**: one for the page, one for the unread counts,
one for the last messages. The earlier shape asked per conversation, which made a
200-thread inbox cost 201 round trips for one page of it.

The list is ordered and paged by **activity**, not by creation: a thread created
last week and answered this morning belongs at the top, and ordering by
`created_at` turned the list into a history of first contacts. An empty thread
falls back to its own creation time, so every row has an activity value and the
cursor is comparable.

That same value is the keyset cursor — `?before_activity_at=&before_id=` — which
is why `ConversationSummary.last_message_at` exists and why the service computes
it from the row (`activityAt`) rather than reading it back from SQL: the value a
client passes back for the next page has to be the value the previous page was
ordered by, or paging skips the conversations that were quiet while the page was
being read and have been answered since. The id breaks ties, because bulk-created
conversations share a timestamp.

The page size is **50 default, 200 ceiling**: 50 fits a phone screen twice over,
and the ceiling means one request cannot drag the whole history of a long-running
seller account through the gateway. `limit <= 0` means "all of them" at the
repository layer — that is what the WebSocket fan-out needs, because it subscribes
to every conversation the caller is part of and a page would silently stop
delivering live messages past the hundredth thread.

### Unread, and reading

A conversation's unread count is **the other person's messages newer than the
caller's read marker**; with no marker, all of them — a badge on a thread you have
never opened should say so. It is one grouped query over the caller's
conversations, riding the two leading-column indexes and
`idx_messages_conversation`, because the nav polls it on every page.

`MarkRead` is **monotonic**: the write is a `GREATEST` against the stored marker,
so a duplicate call, a retry or a message arriving out of order can never un-read
something that has already been read. Anything that can only move forward does not
need a lock.

The count is answered as one total plus a per-conversation breakdown
(`UnreadTotal`), so the nav badge and the messages page can render from the same
answer rather than from two.

---

## 2. The reservation freeze, and why it fails open

While a seller has **accepted** a hold on a listing, no other buyer may write
about that listing — neither by opening a thread nor by adding to one that
already exists. The seller keeps writing (they own the ad and may owe the others
a sentence), and so does the person holding it.

The freeze is a read of one row on the write path, and this picture shows the two ways that read can answer and why a failed one lets the write through.

```mermaid
flowchart TB
    A["a buyer writes about a listing"]
    B["read the one hold row for that listing"]
    C["compare its deadline against NOW() in SQL"]
    D["the row is live, so the listing is held"]
    E["no live row, so nothing is frozen"]
    F["that buyer is refused"]
    G["the seller and the holder keep writing"]
    H["the read FAILS"]
    I["the write is ALLOWED and the failure is logged"]
    J["so a listings outage is not a chat outage"]
    K["the conversation lookup fails open the same way"]
    L["the projection is read instead of calling listings-service"]
    A --> B
    B --> C
    C --> D
    D --> F
    C --> E
    E --> G
    B --> H
    H --> I
    I --> J
    A --> K
    K --> I
    L --> B
```

This is the first server-side gate `CreateConversation` has ever had: it used to
take a `seller_id` from the client on trust. It lives in the service, not in the
handler, for exactly that reason — the composer's disabled state is a courtesy
drawn on top of a rule the server enforces regardless, and a POST that arrives
anyway must be refused.

**The freeze is on the thread's listing, not on the conversation.** A hold
accepted after a buyer and a seller had been talking stops that buyer
mid-conversation, which is the whole point of promising the reserver that nobody
else can reach the seller about this ad. The seller is never affected, and
neither is the holder. The blocked buyer is told one sentence in Croatian
(`freezeMessage`) that names the reason rather than the mechanism, carried on
`ErrListingReserved`.

### Two rules matter more than the check itself

- **It fails open.** If the projection cannot be read, the message goes and the
  service logs it loudly. The alternative — refusing every write whose listing we
  cannot look up — turns a database hiccup into a chat outage for the whole
  platform. A hold is a courtesy, not a payment. The same is true of the
  conversation lookup that precedes the thread check on the send path.
- **It is never a client's job.** See above.

### The projection

Messaging knows about holds from **one row per listing**, written only by this
service's consumer of `listings.reservation_changed` and read on the two write
paths. It holds exactly one fact: which listing is held, by whom, until when.
Every read compares the row's deadline against `NOW()` in SQL, the same way every
other visibility decision in this platform works — which is what makes the freeze
self-healing. The row's meaning **is** its deadline.

How the statuses map:

| status | projection |
| --- | --- |
| `active` (`accepted`) | upsert the row and its deadline |
| `ended`, `cancelled`, `declined` | delete the row (deleting a row that was never there is the normal case for a declined request) |
| `requested` | ignored — an unanswered ask freezes nothing, and writing a row for it would freeze a listing on the strength of somebody's question |

An `active` event with **no deadline** is dropped and logged: a hold with no
deadline would freeze the thread forever, which is the one outcome this
projection is designed never to produce.

### Why an event rather than a call

Messaging learns about a hold from an event, never from a synchronous call to
listings-service. A phone call on the path of writing a message would put a second
service's availability inside this one's latency and failure modes; a projection
that can only ever be **too permissive** is a much smaller thing to own.

"Too permissive" is exact. A missed event leaves a buyer able to write during a
hold — annoying, bounded by the hold itself, healed by the next event for that
listing or by a consumer restart (the group starts at `FirstOffset` and replays,
which is safe because the projection is an upsert keyed by the listing). The
opposite mistake — a missed END — cannot freeze a thread at all, because the
deadline unfreezes it.

The consumer reads that one topic on its own group
(`messaging-service-reservations`), so a poison message about reservations can
never stall anything else this service reads later. A record that cannot be
decoded or projected goes to `messaging-service-reservations-dlq` and the offset
moves on regardless: an event that cannot be projected must not block the ones
behind it, and the deadline bounds what a lost event costs.

`ends_at` travels as unix seconds with **0 meaning "unset"** — a request nobody
has answered has no deadline yet — so `0` decodes to the zero time rather than to
1970.

### Pruning has a grace window

Finished rows are deleted on a timer (`MESSAGING_RESERVATION_RETENTION_HOURS`,
default 24; 0 disables the loop) so the projection does not grow one row per hold
ever accepted. The window is the point: a row is still **read** for a while after
it stops mattering, and deleting it the second it expires would make an in-flight
decision flip. The freeze itself does not depend on the consumer or the pruner
being alive — the deadline comparison does all the work.

---

## 3. Message kinds and the sale-confirmation marker

An ordinary message is chat text. The exception is
`MessageKindSaleConfirmation`: the seller marked the listing sold and named this
buyer, so the chat draws a "confirm this sale" button on the message. Messaging
only carries the marker that makes the button appear — the confirmation itself is
recorded by listings-service (`POST /listings/{id}/confirm-sale`).

`messageKindFor` is the one place the two fields are validated together, and the
rules exist to keep each field with exactly one meaning:

- an **empty kind** is ordinary text, matching the column default;
- a **sale_confirmation without a `listing_id`** is refused — it would render a
  button that cannot record anything;
- a **`listing_id` on ordinary text** is refused rather than ignored, so the
  field never drifts into a second meaning;
- anything else is refused by name.

The column default only covers INSERTs that omit `kind`, so the repository maps
the zero value to `text` as well: nothing outside the allowlist may reach the
table.

---

## 4. Writing needs a confirmed address

`SendMessage` refuses an unverified caller with `email_unverified`. Writing to a
stranger is the other half of the abuse the verification gate exists for
(publishing a listing is the first). **Reading everything stays open to the
account**; only this write is refused.

It has its own error code rather than a plain `403` for a client-side reason: the
caller has a move — trade the access token in, because the claim rides in the
token, and send again — and the client has to be able to tell this refusal from
"that conversation is not yours". The web client reads the code as "refresh and
retry once" (`apps/web/lib/gateway.ts`).

---

## 5. How a message travels

This picture follows one message from the POST through the row it becomes, the Kafka record, and the Redis fan-out that carries the live frame to the other participant.

```mermaid
sequenceDiagram
    autonumber
    participant B as buyer
    participant G as gateway
    participant M as messaging-service
    participant PG as Postgres
    participant K as Redpanda
    participant R as Redis
    participant W as WebSocket
    participant S as seller
    B->>G: POST a message on the conversation
    G->>M: forward the full path without rewriting
    Note over M: the route is JWT-protected
    M->>PG: insert the message row
    M->>PG: join it to its attachment, if any
    M->>K: publish messages.created after the commit
    Note over M,K: a publish failure is logged, not fatal
    M->>R: fan out on the conversation chat channel
    R-->>W: the frame arrives on every instance
    W-->>S: the live message with kind and listing_id
    M-->>B: 201 with the message
```

One `SendMessage` call does three things, in this order:

1. **Persist** the message (and join it to its attachment, if any).
2. **Publish `messages.created`** to Kafka — the durable log other services read.
   Publish is after commit and a failure is logged, not fatal (the outbox is
   deferred deliberately).
3. **Fan out on Redis pub/sub** to `chat:{conversationID}`, so both participants
   see it live.

Kafka and Redis are not alternatives here: Kafka is the durable record, Redis is
the live path, and the WebSocket relays whatever arrives on the Redis channel.
There is no per-message WebSocket bookkeeping in Kafka — a frame is not replayed
on reconnect.

The live frame carries `kind` and `listing_id` as well as the text, because the
chat draws the "confirm this sale" button from them: a frame without them would
be the same message minus its button for whoever happens to be reading live.

### The typing relay

Typing is **best-effort by construction**. A typing indicator is forwarded to
`chat:{conversationID}:typing`, and a failure to publish is logged and dropped —
nobody loses a message because an indicator did not arrive, so nothing about it
may fail a request or be retried. Frames are subscribed to alongside the chat
channel, so a client has one socket for both.

Typing is its own path, drawn here end to end: an inbound frame that is forwarded to a second channel and delivered best-effort, with nothing on it able to fail a request.

```mermaid
sequenceDiagram
    autonumber
    participant B as buyer
    participant W as WebSocket
    participant M as messaging-service
    participant R as Redis
    participant S as seller
    B->>W: send a typing frame
    W->>M: the inbound frame type is typing
    M->>R: forward it to the conversation typing channel
    R-->>W: the indicator reaches the subscribed sockets
    W-->>S: the typing indicator
    Note over M,R: best effort, a failed publish is logged and dropped
    Note over M: nothing here may fail a request or be retried
```

### The WebSocket

`GET /api/v1/ws?token=<access JWT>` validates the token **itself**, because a
browser cannot set headers on a WS handshake — which is also why the gateway
proxies that one path without its own auth check. The connection then

- subscribes to the caller's chat and typing channels (every conversation they are
  a participant in), and
- reads inbound frames: `message` goes through the ordinary `SendMessage` path
  (persist + Kafka + Redis), `typing` goes through the relay.

Sockets carry **plain chat text**: a sale-confirmation request is posted over REST
by the seller's client, and reaches the buyer here as a fan-out frame carrying
`kind`/`listing_id`. An unknown frame type is logged and ignored.

`coder/websocket` rejects a cross-origin handshake by default (`Origin` must match
`Host`), and every browser client sends an `Origin` while the gateway proxies the
path from a third host — so `AcceptOptions.InsecureSkipVerify` is set. That is safe
here and only here: the handshake is already gated by a valid access token above
it, the stack's CORS policy is allow-all, and the gateway is the single public
entry point. If this endpoint is ever exposed unauthenticated, that reasoning
disappears with it.

---

## 6. Attachments

An attachment is uploaded **into a conversation** by a participant, transcoded by
the shared FFmpeg processor, and stored in the `chat` bucket under
`chat/{conversationID}/{attachmentID}/{size}.{ext}`.

- The **original is not kept** for chat (privacy and space); only the processed
  sizes are.
- Only the **object keys** are persisted — never URLs. A URL is presigned on
  demand for 24 hours, so nothing in history expires and nothing has to be
  rewritten when the endpoint changes.
- A message may only reference an attachment from **the same conversation**, and
  reads are participant-only: a stranger, or a valid attachment id from somebody
  else's thread, gets `not found`.
- The same ownership checks gate both reads. `GET …/{size}` returns a presigned
  URL; `GET …/{size}/raw` streams the bytes, because a browser cannot attach a JWT
  to a presigned MinIO URL (and `minio:9000` is docker-network only anyway), so the
  web UI fetches image bytes through the gateway.
- The upload cap is 200 MB, the same as media-service, and an unsupported content
  type is `invalid_input` rather than a half-written attachment.

---

## 7. Events and endpoints

**Reads from Kafka**

- `listings.reservation_changed` — the hold projection above. This is the only
  topic messaging consumes.

**Writes to Kafka**

- `messages.created` (`message_event`) — one record per persisted message, keyed
  by message id. The attachment travels as the `MessageAttachment` union keyed by
  its full Avro name (`emptio.events.MessageAttachment`), because hamba/avro
  encodes a union as a single-entry map keyed by the branch's full name.

**Routes** (all JWT-protected, and all registered by the service itself — the
gateway forwards full paths without rewriting)

| method | path |
| --- | --- |
| POST | `/api/v1/conversations` |
| GET | `/api/v1/conversations` |
| GET | `/api/v1/conversations/unread` |
| POST | `/api/v1/conversations/{id}/read` |
| GET, POST | `/api/v1/conversations/{id}/messages` |
| POST | `/api/v1/conversations/{id}/attachments` |
| GET | `/api/v1/conversations/{id}/attachments/{attID}/{size}` |
| GET | `/api/v1/conversations/{id}/attachments/{attID}/{size}/raw` |
| GET | `/api/v1/ws` (token in the query, not a header) |

`/unread` is a literal path and wins over the `{id}` patterns by Go 1.22 mux
precedence — the ordering of the registrations does not matter, the specificity
does.
