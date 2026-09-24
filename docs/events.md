# Events

Everything asynchronous in emptio goes through Redpanda as **one topic per event
type**, with Avro payloads in Confluent wire format. This file is the catalogue:
who publishes what, who reads it, what the key is, and where a poison message
lands. The reasoning behind the contract — why one topic per type, why the wire
format is not negotiable, why there is no outbox — is in
[ADR 0002](adr/0002-kafka-avro-confluent-wire-format.md) and
[docs/flows/events-and-shared-packages.md](flows/events-and-shared-packages.md).

## The catalogue

Key is the entity id (hash-balanced across 3 partitions, so one entity's events
stay ordered). Every consumer group has its own DLQ, because a message that
poisons the indexer is not necessarily poison for the notifier.

| Topic | Producer | Consumers (group) | Key | Schema | DLQ |
|---|---|---|---|---|---|
| `listings.created` | listings | search-service (`search-service`), trust-service (`trust-service`) | listing id | `listing_event.avsc` | `search-service-dlq`, `trust-service-dlq` |
| `listings.updated` | listings | search-service, trust-service | listing id | `listing_event.avsc` | same two |
| `listings.status_changed` | listings | search-service | listing id | `listing_event.avsc` | `search-service-dlq` |
| `listings.reported` | listings | trust-service (`trust-service-reports`) | listing id | `listing_report_event.avsc` | `trust-service-reports-dlq` |
| `listings.reservation_changed` | listings | messaging-service (`messaging-service-reservations`) | listing id | `listing_reservation_event.avsc` | `messaging-service-reservations-dlq` |
| `sales.confirmed` | listings | auth-service (`auth-service`) | listing id | `sale_confirmed_event.avsc` | `auth-service-dlq` |
| `user.viewed` | listings | search-service (`search-service-views`) | listing id | `user_viewed_event.avsc` | `search-service-views-dlq` |
| `taxonomy.changed` | the `seed-taxonomy` one-shot (listings code) | search-service | snapshot (`taxonomy` key) | `taxonomy_event.avsc` | `search-service-dlq` |
| `users.created` | auth-service | notification-service (`notification-service-users`) | user id | `user_event.avsc` | `notification-service-users-dlq` |
| `users.updated` | auth-service | notification-service (`notification-service-users`) | user id | `user_event.avsc` | `notification-service-users-dlq` |
| `notifications.requested` | auth-service, listings | notification-service (`notification-service`) | the dedupe key | `notification_requested_event.avsc` | `notification-service-dlq` |
| `search_alert_matched` | search-service | notification-service (`notification-service-alerts`) | saved-search id | `search_alert_matched_event.avsc` | `notification-service-alerts-dlq` |
| `listing_available` | listings | notification-service (`notification-service-listing-available`) | listing id | `listing_available_event.avsc` | `notification-service-listing-available-dlq` |
| `media.processed` | media-service | *(nobody yet)* | media id | `media_event.avsc` | — |
| `messages.created` | messaging-service | *(nobody yet)* | message id | `message_event.avsc` | — |
| `trust.flagged` | trust-service | *(nobody yet)* | listing id | `trust_event.avsc` | — |
| `trust.category_suggested` | trust-service | *(nobody yet)* | media id | `trust_event.avsc` | — |

`notification-service` publishes **nothing**: the delivery log is the record, and
a service that both sends and announces would have to be idempotent against
itself.

Topics are not auto-created (auto-create is off on the broker): a new topic goes
in `TOPICS` in the Makefile and arrives with `make up` / `make topics`. A typo in
a topic name would otherwise create a parallel topic nothing consumes.

## The contract every event keeps

- **One topic per event type**, named `<entity>.<event>`. Never one topic per
  producer, never a single `events` topic with a type discriminator: the
  consumers of one change are not one audience, and each has its own tolerance
  for lag and its own DLQ.
- **Payload is Avro in Confluent wire format** — `[0x00][4-byte schema id][binary]`
  — through `sharedavro`. The publisher registers `{topic}-value` and
  `{topic}-key` subjects at startup (`/subjects/{subject}/versions`; POSTing to
  `/subjects/{subject}` alone 404s) and **startup fails hard if the registry is
  unreachable**: a service that cannot announce a write should not accept it.
- **New fields go at the END of the record**, with a default. Consumers decode
  with their own embedded copy of the schema (`make gen-schemas`), so an appended
  field is readable by an old consumer and an inserted one shifts every field
  after it.
- **The payload builder must name every field.** A field left out does not error:
  Avro fills the schema default and the consumer silently reads the default. This
  is the failure mode to fear in this repository, and it is why a field addition
  is a two-part change (schema + builder).
- **Consumers start at `FirstOffset`** and must therefore be idempotent: a group
  that starts fresh replays history, and a consumer restart re-delivers.
  `notification-service` claims the request's `dedupe_key` in `notification_log`
  (UNIQUE) *before* sending; a conflict means "already handled".
- **A phone code is the exception to the dedupe rule**, for the opposite reason:
  its key is the request id, because a code repeats across people by design. A
  key built from the code would make the second person's code look like a
  redelivery of the first and drop the message.
- **Publish after commit, and a failed publish is logged, not fatal.** There is
  no transactional outbox: the write is the truth, the event is an announcement.
  A lost announcement is repaired by `make republish`, and `make verify-search`
  is how drift is noticed.
- **A malformed message goes to that group's DLQ**, never into a retry loop. The
  DLQs are listed per group in the table above; triaging one means knowing which
  group it belongs to and what that group was doing.

## The projection this feeds

Three services keep a *projection* of another service's data, built from these
events, and each one is allowed to be stale rather than to be a second source of
truth:

| Projection | Built from | Repaired by |
|---|---|---|
| the Meilisearch index | `listings.created/updated/status_changed`, `taxonomy.changed` | `make republish` (rebuild), `make verify-search` (detect drift) |
| the chat freeze | `listings.reservation_changed` | the next event for that listing; a failed read allows the write (fails open) |
| the verified-sale count | `sales.confirmed` | replaying the topic; one row per distinct buyer |

## Seeing it

```bash
make topics                                   # create the topics (idempotent)
docker compose exec redpanda rpk topic list
docker compose exec redpanda rpk topic consume listings.created --num 1
```

Redpanda Console (:8082) shows topics, messages and consumer groups, including
each group's lag — which is the first thing to look at when something that should
have happened asynchronously did not.
