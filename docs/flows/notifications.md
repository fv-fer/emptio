# Notifications

How one message becomes one letter, and why it arrives exactly once. This
document covers `services/notification-service` only: what a letter is, who
decides its copy, the dedupe key that makes a Kafka replay harmless, preferences
versus transactional mail, the SMS contract and its alphabet, and the delivery
log that replaces a `notifications.sent` event.

The service is the platform's only sender. It consumes `notifications.requested`
(anything that wants a message sent), `search_alert_matched` (a saved search's
sweep result), `listing_available` (a hold ended on a listing somebody saved) and
`users.created` / `users.updated` (the contact directory a letter needs), and it
**publishes nothing** — see §9. Its schema is one database of its own, applied by
the one-shot migrate tool ([ADR 0006](../adr/0006-schema-migrations.md)); the
service only checks on start that the database is the shape it expects, and
refuses to serve if it is not.

## The flow at a glance

One letter from end to end: the event a service publishes, the claim that makes a replay harmless, the lookup and the render, the handover to the channel, and the row that is the record because nothing is published back.

```mermaid
sequenceDiagram
    autonumber
    participant P as producing service
    participant K as Redpanda
    participant N as notification-service
    participant PG as Postgres
    participant T as template files
    participant M as mail server
    P->>K: notifications.requested names an account
    Note over P: the address is not in the request
    K-->>N: notifications.requested, at least once
    Note over N: nothing is sent before its dedupe key is claimed
    N->>PG: claim the dedupe_key, insert into notification_log
    PG-->>N: claimed, so this is the first delivery
    N->>PG: resolve the address and the name from user_contacts
    PG-->>N: the address, or nothing to send to
    N->>T: render body.txt, subject.txt and body.html
    T-->>N: the letter the files decided
    N->>M: send the rendered letter over SMTP
    M-->>N: the provider id, else a permanent or transient error
    N->>M: retry a transient failure, doubling the backoff
    M-->>N: accepted, with the provider id
    N->>PG: finish the row with sent, attempts, provider id
    Note over N,PG: the row IS the record, there is no notifications.sent topic
    N-->>P: nothing is published back
```

---

## 1. What a letter is

A letter is a **purpose** plus the fields it reads. A purpose is a directory under
`internal/templates/` — `verify_email`, `reset_password`, `change_email`,
`wrong_provider`, `search_alert`, `reservation_requested`,
`reservation_accepted`, `reservation_declined`, `listing_available`,
`verify_phone` — and it is also the `Purpose` string in Go. There is no enum of
purposes in code on purpose: **the directory IS the list**, and a purpose that
does not exist fails at `Render` with the name it looked for, rather than
producing a blank letter. A person waiting for a verification link is the last
reader who should receive an empty page.

Each purpose provides what its channel needs:

| File | Required | What it is |
|---|---|---|
| `body.txt` | **yes** | the message. A message with no text is not a message |
| `subject.txt` | no | an inbox line — e-mail only |
| `body.html` | no | the rich half, built into `layout.html` |
| `push.txt` | no | the notification-drawer line; without it the push uses the text's first line |

`verify_phone` ships `body.txt` alone, because an SMS is one short line: it has
no inbox line and no rich half, and inventing a `subject.txt` for a text message
would be three files pretending to be one. The strictness that matters — the
e-mail purposes must have both a subject and an HTML half — lives in a test, not
in the loader: the loader cannot tell which channel a purpose is for, and should
not guess.

Everything is embedded with `//go:embed layout.html */*.txt */*.html pages/*.html`.
The pattern is `*/*.txt` rather than the two file names because **`go:embed`
refuses a pattern that matches nothing** — an optional file has to be matched, not
required. `pages/*.html` is named separately even though `*/*.html` already
matches it, because the two halves of the package are separate contracts: a page
is *served*, a letter is *sent* (§9).

Rendering escapes according to the half. The HTML side is `html/template`, so
escaping is contextual and automatic — a name containing `<` cannot break the
markup, and a link inside an `href` is escaped as a URL rather than as text. The
text side is `text/template`, which escapes nothing, correctly: there is nothing
to escape in a text part.

Two formatting helpers are the letters', not the site's. `price` writes cents the
Croatian way (`1.234,56 €`, thousands separators as `.`), and zero renders as
**"Dogovor"** — a classified with no price is a negotiation, while `0,00 €` in an
inbox reads like a bug. `newListings` pluralises the way Croatian requires (1
novi oglas, 2–4 nova oglasa, 5+ novih oglasa, with the teens 11–14 taking the last
form): "1 novih oglasa" in a subject line is exactly what makes a letter look
automated.

Nothing about a letter is built in Go. `templates.Render` is load, fill, trim,
escape — and the subject is **trimmed** before it becomes a header, because a
subject IS one header line: the file ends with a newline, and a trailing one would
travel inside the header and be Q-encoded to keep it legal, turning a plain ASCII
subject into `=?utf-8?q?…` in every inbox.

Two traps live in the loader, both of them silent if broken:

- **Each template is created under its FILE's base name** (`body.txt`,
  `subject.txt`, `layout.html`). `ParseFS` replaces a template of the same name, so
  naming one anything else would leave the receiver pointing at an empty template
  while the parsed one sits in the namespace unused — an error that only shows up
  at send time.
- **The HTML body is parsed together with `layout.html`**, which defines `content`
  and may override `preheader` — the hidden line an inbox shows next to the
  subject. A purpose with a body but no layout would render an empty document.

Purposes are parsed once and cached. These are a handful of small files, so
parsing per letter would work, but a letter is sent by a consumer that may be
handling a burst and the parse is pure waste after the first one.

## 2. Who decides what a letter says

**The files decide what is said; the code decides only which one to say.** The
copy is files rather than Go string literals because it is the part of a letter
that changes — a wording fix, a new sentence about a deadline, a translation — and
none of that should mean editing a `fmt.Sprintf` with six arguments and hoping the
placeholders still line up.

The split across services is the same rule one level up:

- **auth-service** mints the token, builds the link, and publishes
  `notifications.requested` (`internal/publisher/notifier.go`). It has no SMTP
  dependency at all; `internal/mail` in this service has exactly one caller.
- **the caller** decides who gets a letter and which link it carries.
- **notification-service** decides whether it may be sent, renders it, retries it,
  and records it.
- **the files** decide every word, including which sentence a reader gets after a
  click (§8).

A new letter therefore needs no schema change. `notifications.requested` carries
its letter-specific fields as `data`, a `map<string,string>`, which the consumer
turns into `templates.Data` with `FromMap`. An unknown key is ignored rather than
an error — the map is the extension point, and a producer that adds a key this
version does not know is not wrong. A caller that needs more than strings (the
search alert's list of listings) builds `Data` directly instead of encoding a list
into a map; a number in the map arrives as text and is read with `parseInt64`,
which answers 0 for absent or unreadable.

`Data` carries one field per thing a letter can say, and three of them are rules:

- **`Code`** is the phone-verification code. It goes in an SMS and nowhere else,
  and it is never logged: the delivery log records that a code was sent, not what
  it was.
- **`Link`** is empty for a letter that carries no link, which is why no letter
  gets a button it did not write itself.
- **`SubjectUserID`** is an id and stays one: the service resolves it into
  `SubjectName` before rendering, and a letter that cannot resolve one uses a
  neutral sentence instead of printing the id. No letter ever prints an id — see
  §6.

`Data.Listing` is one struct rather than four fields because every letter that
shows a listing shows all of it (title, price, photo, location, and the absolute
URL the producer built). `Data.Until` arrives already formatted, because the
letters are text files and a date is a sentence in them, not a number to format in
three places. `Data.Listings` is already capped by the producer (six at most) and
`Data.Total` may exceed it. `Data.UnsubscribeLink` exists because Gmail and Yahoo
require it of bulk senders, and because it is the only honest way out of a letter
nobody asked for one by one.

## 3. What a producer may not decide

Two things about a letter are properties of the letter, not of the request:

- **`kind`** — the preference and rate-limit group — is derived from the template
  by `model.KindFor`, never sent by the producer. A caller that could label a
  verification letter `search_alert` could bypass the switch that turns alerts off.
- **the dedupe key** is built from what identifies the logical message (§4). The
  request id is the fallback, so a redelivered event is still deduplicated, just
  per event rather than per logical letter.

`KindFor`'s default is `auth`, and that default is both right and a trap: a
purpose somebody forgets to map becomes **transactional** — no switch, no daily
cap, no unsubscribe link. That is the correct answer for a verification letter
(which must never be silenced) and a silent wrong answer for anything else, so the
mapping is covered by a test (`tests/model/kind_test.go`) that walks every
`templates.Purpose` and asserts the kind it lands on is the intended one. A new
letter cannot slip through unseen.

Kinds group letters the way a person thinks about them, not the way the code is
organised: `KindReservation` covers all three letters one hold produces (the
seller is asked, the buyer is answered, the buyer is told no) because one switch
for a whole flow is a settings screen somebody reads, while three switches for one
feature is one nobody does. `KindSavedListing` is "a listing you saved is
available again" — the one letter in the product a person opted into by pressing a
heart, and the reason saving a listing is worth doing. `KindMarketing` is reserved
for the day there is a newsletter.

## 4. The dedupe key, and the phone code that is the exception

**Kafka is at-least-once, so anything that sends must be idempotent.** A consumer
group starts at `FirstOffset` (a request published while the service is being
rebuilt must not be skipped), and a restart re-delivers; reading history is safe
for exactly one reason — nothing is sent before its dedupe key is claimed.

An event is turned into a letter exactly once: the key names the logical message, the claim is the send's permission, and the phone code is the one case where the key has to be the request id.

```mermaid
flowchart TB
    A["an event arrives with a purpose and its data"] --> B["build the dedupe_key that names the logical message"]
    B --> C["claim it in notification_log, whose dedupe_key is UNIQUE"]
    C --> D{"INSERT ON CONFLICT (dedupe_key) DO NOTHING"}
    D --> E["a conflict means already handled, so the copy is dropped"]
    D --> F["claimed means this is the first delivery of the message"]
    F --> G["the row is written BEFORE the send, never after"]
    G --> H["AbandonQueued at startup turns a queued row into failed"]
    I["a 6-digit phone code is the deliberate exception"] --> J["its key is the request id, not the code"]
    J --> K["a code repeats across people by design"]
    K --> L["a key built from it would drop the second person's code"]
```

The claim is an `INSERT ... ON CONFLICT (dedupe_key) DO NOTHING` into
`notification_log`, whose `dedupe_key` is UNIQUE. A conflict means "already
handled": the second copy is not an error, it is the normal case after a restart,
and it is logged as such and dropped. **The row is written BEFORE the send**: the
alternative is a send followed by a failed insert, which is a letter nobody can
account for. The price is that a crash in between leaves a row marked `queued`
with no letter sent, which `AbandonQueued` at startup turns into `failed`
("interrupted") — a record of what happened, rather than a row claiming forever
that something is on its way.

There are three keys in the codebase, and each one is what a *logical message* is:

| Letter | Key | Why that is the logical message |
|---|---|---|
| the auth letters | the token's hash | a duplicated publish of the same link is harmless |
| `search_alert` | `search_alert:{search_id}:{created_at unix}:{channel}:{hash(to)}` | one window of one search, to one recipient |
| `listing_available` | `listing_available:{listing_id}:{reservation_id}:{channel}:{hash(to)}` | one hold ending, to one recipient |

The recipient is in an alert key because a person with two phones gets two
pushes, and the window is in it because a later sweep with the same search is a
different letter. The **reservation** is in the availability key rather than the
listing, because the same listing can be held, freed, held and freed again and
each of those is a different piece of news. The `created_at`/`at` that goes into
those keys falls back to the window start / the deadline when the producer left it
at zero: a zero there must not make every alert for a search share one key.

**A 6-digit phone code is the exception, and for the opposite reason.** Its key is
the **request id**, because a code REPEATS across people by design — a million
possibilities, thousands of codes a day — and a key built from it would make the
second person's code look like a redelivery of the first and **drop the message**.
The request id still makes a redelivered event harmless; it just does not pretend
that two people's codes are the same message.

## 5. Preferences, caps, and who may turn a letter off

Preferences and the daily cap gate everything **except transactional mail**. A
verification letter is not a newsletter: there is no switch for it, and nobody may
turn it off for somebody else. `Process` applies both to every other kind, per
request — which is why a person who turned alerts off gets neither the e-mail nor
the push of an alert, and why the log answers "why did nothing arrive?" with a
`skipped` row for each.

- **An absent (kind, channel) row is enabled.** A person who has never opened the
  settings page wants their alerts. A database error is reported rather than
  guessed at: guessing "enabled" sends mail somebody switched off, and guessing
  "disabled" silently drops letters.
- **The daily cap** (`NOTIFICATION_DAILY_CAP`, default 20) counts this user's
  notifications of one kind on one channel in the last 24 hours. Skipped rows do
  not count — a letter nobody received is not one of the twenty somebody may get
  today.
- **`transactional` is not a switch the API can flip**: the handler refuses
  `kind = auth` outright, and only `search_alert`, `reservation`, `saved_listing`
  and `marketing` are known kinds.
- **Quiet hours are the producer's arithmetic, not this service's.** The
  search-alert sweep decides when it is allowed to publish and sets the event's
  `not_before`; this service only honours the field (§10). Nothing in the platform
  sets it today.

Unsubscribing is a preference write with no sign-in. The token in a
`List-Unsubscribe` header is derived from `(user, kind)` rather than drawn at
random, so **every letter carries the SAME link**: mail clients cache
`List-Unsubscribe` values, and a fresh token per letter would grow the table by one
row per alert for no benefit. The table stores only the SHA-256 hash — the value
that travelled in a mail is never in the database, the same rule `auth_tokens`
follows. The handler is idempotent: a mail client that follows the same link
twice, or a person who clicks it again next month, gets the same answer rather
than an error.

## 6. Addresses, names, and the contact directory

A producer that knows an account and not an address asks for a letter with an
empty `to` — that is normal for anything that starts in another service.
`resolveRequest` fills in what the producer could not know, before the log row is
built, because both change what the row records: the address the letter actually
went to, and the name in its first sentence.

- **`to` comes from `user_contacts`**, the minimal address book this service keeps
  from `users.created` / `users.updated`. No service keeps its own copy of
  people's addresses, and no letter ever prints an id.
- **The recipient's name** comes from the same row: a producer that knows the
  account and not the person should not produce "Bok,".
- **`subject_user_id` becomes `SubjectName`** — the other party in a letter about
  two people ("Ana traži rezervaciju"). The producer knows an id; the directory
  has the name. A name that cannot be resolved leaves the sentence phrased to
  survive it ("Kupac traži rezervaciju"), because printing an id at somebody is
  not an option. That fallback is logged.
- **Push and SMS addresses are NOT resolved.** A device token and a phone number
  are not in the address book, so an empty one there is a real error rather than a
  lookup.
- **An `updated` event with an empty email keeps the stored address** rather than
  clearing it: the events are about the account, not only about the address, and
  blanking the directory on a name change would quietly stop somebody's alerts.
- **An e-mail with no address after the lookup is a permanent failure**, not a
  delivery problem: there is nothing to retry, and the log has to say why rather
  than pretend a letter nobody can receive went out. A pre-existing account whose
  `users.updated` never arrived is logged as a warning and the push (if there is a
  device) still goes.

## 7. Fan-out: one event, several messages, and windows

`search_alert_matched` and `listing_available` are **one event per fact**, not one
per person: three new matches are one letter with three cards, not three letters,
and one hold ending is one fact about one listing. Turning that into messages is
this service's job, and both paths fan out identically — one e-mail to the address
on file, one push per live device — because it is the same job. Each fan-out
produces one *request* per recipient-channel, and each of those goes through
`Process` on its own, so preferences and the cap are applied per request and the
log records each outcome separately.

One event is one fact, and the messages are this service's: the same fan-out gives one letter and one push per live device, each claimed and recorded on its own.

```mermaid
sequenceDiagram
    autonumber
    participant S as search-service
    participant K as Redpanda
    participant N as notification-service
    participant PG as Postgres
    participant M as mail server
    participant D as the push channel
    S->>K: search_alert_matched, one event for the whole window
    Note over S: the sweep also owns last_checked_at and last_alerted_at
    K-->>N: one event per fact, not one per person
    Note over N: turning it into messages is this service's job
    Note over K,N: listing_available fans out the same way
    N->>PG: read the preference for this kind and channel
    PG-->>N: an absent row means enabled
    N->>PG: one request per recipient and channel
    N->>PG: claim each dedupe_key before it sends
    N->>M: one letter to the address on file
    N->>D: one push per live device
    Note over N,PG: the window is in the key, the cap is a 24-hour count
    N->>PG: the log records each outcome separately
```

This is also why the alert's own window matters: **the window is part of the dedupe
key** (the same window delivered twice is one letter), while the *rolling* window
of the daily cap is a 24-hour count by `created_at`, and `sent_at` on the row is
the moment an attempt actually succeeded. Three different clocks on purpose: one
identifies the news, one limits the volume, one records the delivery. The alert
sweep's own pair of columns — `last_checked_at` (what "new" means) and
`last_alerted_at` (one letter per five minutes) — is the producer's half of the
same distinction and belongs to search-service, not here.

## 8. Pages: what the service serves rather than sends

`internal/templates/pages/*.html` is HTML the service **serves**: an HTTP response
to a click, read by a browser rather than an inbox. Today that is one page,
`unsubscribe`, reached from the one-click link in a letter.

A served page and a sent letter are two contracts, and the reason the page never enters the mail shell is that one is read by a browser and the other by an inbox.

```mermaid
flowchart LR
    A["a click on the one-click link in a letter"] --> B["the browser opens the page the API serves"]
    B --> C["the signed token in the query IS the credential"]
    C --> D["the handler passes a templates.Outcome, never a sentence"]
    D --> E["pages/unsubscribe.html decides the sentence"]
    E --> F["its own style block, with both colour schemes"]
    F --> G["served, so it does not go through layout.html"]
    G --> H["the link back to the account settings is absolute"]
    I["a letter instead"] --> J["addressed, down a channel, built into layout.html"]
    J --> K["tables and inline styles, because clients strip style"]
    K --> L["a page has no body.txt, so it can never be sent"]
```

A page is not a letter, and the difference is why they are two halves of one
package. A letter is addressed to somebody, travels down a channel and is built
into `layout.html` — the e-mail shell that is tables and inline styles because
Outlook has no layout engine and most clients strip `<style>`. A page has a status
code, a browser strips nothing, and a `<style>` block is exactly the right tool;
the mail shell would be exactly the wrong container. So the page carries its own
`<style>` with both colour schemes and does **not** go through `layout.html`.

What the two share is the rule that puts them in one package: **the files decide
what is said, and the code decides only which one to say.** The handler passes a
`templates.Outcome` and never a sentence — `off-alerts`, `off-all`, `expired`,
`invalid`, `failed` — because copy in Go is how a page drifts away from the
letters it belongs with, and how it ends up without the dark theme they were
given. One outcome covers a malformed token, an unknown token and an already-used
one on purpose: the reader can act on none of the differences, and a page that
explains them one by one tells a stranger whether a token they invented ever
existed. `templates.Outcomes` reads the outcome names back out of the file itself
so a test can fail when a constant has no branch — the drift that would silently
answer "something went wrong" to somebody whose alerts were in fact turned off. It
is a regex over our own embedded file rather than a parse-tree walk: the question
is textual ("which names does this file mention?").

The page's link back to the account settings is **absolute**
(`APP_BASE_URL/account`), because the page is served by the API origin: a relative
`/account` would resolve against the API, where no such route exists, and 404 for
somebody who only wanted to turn their alerts back on. The same reasoning chose
`API_BASE_URL` for the unsubscribe link itself: built from the site's origin it was
`http://localhost:3000/api/v1/…`, which is a Next.js 404 for the one reader who
was trying to stop the letters. See the two-origin note in `AGENTS.md`.

A missing file, or an outcome the page has no sentence for, is an error rather
than a blank page: a reader who clicked "unsubscribe" and got nothing cannot tell
whether their alerts stopped.

## 9. The delivery log is the record

There is no `notifications.sent` topic. One row per attempt in `notification_log`
— status, attempts, provider id, the address as sent, and the reason — is
everything an event would have carried, and unlike an event it can be read back by
whoever asks "did my letter go out". That is why this service publishes nothing:
publishing the outcome would make it announce what it just did, and it would have
to be idempotent against itself.

Four statuses, mirrored by the column: `queued`, `sent`, `failed`, `skipped`.
**Everything that can be skipped is skipped with a row that says why** — a
delivery log that only contains the successes answers none of the questions
anybody asks it. A letter that cannot be rendered (a bug in a template) and an
unknown channel or template are recorded as `failed` and the error is swallowed:
retrying changes nothing, and failing the consumer would stop everything behind
it. Only a *transient* failure that survived every attempt goes to the DLQ, where
an operator can see it; the row is already `failed`.

Rows are pruned once a day (`NOTIFICATION_RETENTION_DAYS`, default 90, 0 = off).
The log answers "what happened to my letter" for a while, not forever: it records
who was e-mailed, and that is not an archive to keep.

`finish` is the last write for a request and carries the status, the attempts, the
provider's id and the reason; the operator's line was already logged by the caller
that made the attempt, so the row adds the record rather than the narration.

## 10. Retries, deferral, and the channels

A send is attempted up to `NOTIFICATION_ATTEMPTS` times with a doubling backoff
(`NOTIFICATION_BACKOFF_MS`). Permanent failures break out early: a bad address, a
rejected recipient or a 4xx from a provider that means "no" is the same answer
every time, and retrying it three times only delays the log row that says so.
`attempts` on the row counts the sends actually made, which is what the log
reports — a permanent refusal is ONE attempt, not the three the configuration
allows. A dead push token is different again: the provider says the device is
gone, so the token is **deleted** rather than retried forever.

`not_before` is honoured by a small in-memory queue drained on a ticker
(`NOTIFICATION_DEFER_TICK_MS`, default 20s — coarse on purpose, because the field
means "after 07:00", not cron precision). The honest trade-off, in writing: the
queue is **in memory**, so a restart loses whatever was waiting. The log row stays
`queued` and the next start marks it `failed` ("interrupted"), which is true — no
letter went out. The alternative, persisting the request, would mean storing a
verification link in a database for as long as the deferral lasts, which is a
worse trade for the one letter that matters. Past 512 waiting requests, or during
shutdown, a deferred request is **sent now instead of lost**: being early is a
smaller failure than being lost.

A channel is transport and nothing else. It does not decide whether something
should be sent (that is the service's rules) and it does not know what a template
is — it receives text and an address, returns the provider's id, and classifies
its error as permanent or transient. `Unconfigured{Kind}` is what a missing
provider becomes: an SMS that silently does nothing is worse than one that says
"not configured", and it refuses *loudly* and permanently. `SMS_URL` empty is a
supported deployment — a verified phone gates nothing today, so it loses a badge,
not a feature.

- **E-mail** goes over SMTP (`internal/mail`), because every provider (Brevo,
  Resend, SES, Postmark) speaks it — choosing one is configuration instead of
  code, and Mailpit in compose makes the whole flow testable without an account,
  an API key or an internet connection. An empty `MAIL_HOST` yields a sender that
  refuses every message with a clear error rather than looking like it is sending
  letters.
- **Push** goes through Expo's service, because the mobile app is Expo: the
  alternative is running FCM and APNs credentials ourselves before there is
  anything worth sending. Both response shapes (one ticket, or an array) are read,
  and `DeviceNotRegistered` is the dead-token case above.
- **SMS** speaks one HTTP contract, below.

### The mail bytes

`buildMessage` produces the RFC 5322 bytes and is kept separate from the SMTP
conversation so it can be tested without a server: the Croatian copy is full of
diacritics, and getting the encoding wrong is the difference between "Nastavite s
Googleom" and mojibake in somebody's inbox. It writes a UTF-8
`multipart/alternative` when there is HTML (text part first — a client that cannot
render HTML shows it, and it is the part somebody reading in a terminal sees) and
a single quoted-printable text part otherwise. Extra headers are written in a
fixed order so a test and a mail archive see the same bytes twice.

**A newline in a header is header injection, not an encoding detail.** Go's
`net/smtp` guards the ENVELOPE (`validateLine` on MAIL/RCPT); the headers are ours
to write, and `To: %s` with an address containing `\r\n` ends the line and starts
another one — a probe produced a real `Bcc:` nobody wrote. Registration accepts
the address as typed, so this is reachable input. It is fixed twice over: the
recipient must survive `net/mail.ParseAddress`, and `encodeHeader` Q-encodes any
value that is not printable ASCII (`headerSafe`), because **"7-bit" and "safe" are
different tests** — a CR, a LF or a bare NUL is ASCII too. A header NAME cannot be
rescued by Q-encoding (there is no encoded-word form for one), so `headerToken`
rejects a bad name instead.

`Render` is exported because it is the only part worth testing without a server,
and because a deployment with no SMTP can still log the letter it would have sent.

### The SMS HTTP contract

The channel speaks one small HTTP contract, which is what most self-hosted bridges
and European aggregators implement:

```
POST {SMS_URL}       Authorization: Bearer {SMS_TOKEN}
{"to":"+385911234567","from":"emptio","body":"…"}
→ 2xx {"id":"…"}     (the id is optional; it is recorded when present)
```

The development simulator (`make sms-dev`, `@relay-works/sms-dev`) implements
exactly that, which is the point: **the path a code takes locally is the path it
takes in production**. Twilio (form encoding + Basic auth) or Infobip (nested
JSON) need an adapter behind `channels.SMSSender`, and nothing else in the
platform changes. Status classification is on the HTTP code: 4xx is permanent
**except 408 and 429**, which mean "later" — retrying a rejected number three
times is waste, while dropping a rate-limited one is a code nobody receives. An
unreachable or timed-out gateway says nothing about the message, so it is always
worth retrying.

The sender ID is an alphanumeric ID (`SMS_FROM`, most providers cap it at 11
characters) or a number the provider allocated; empty falls back to the product's
name, the same way the letters' From display name does. The gateway is the thing
that knows whether the name is acceptable, and it says so with a 4xx that the log
records.

**SMS copy stays ASCII and short.** GSM-7 fits 160 characters in one message (153
each once there is more than one, because the concatenation header takes space).
Any character outside it — **every Croatian diacritic (č, ć, ž, š, đ), and the €
sign** — switches the ENTIRE message to UCS-2, where a segment holds 70 (67 when
concatenated): the bill doubles and the message arrives in pieces. Phrase the SMS
so no diacritic is needed rather than misspelling the word: `verify_phone` says
"Ako niste vi, zanemarite ovu poruku", which is correct Croatian *and* pure ASCII.
Every accepted message is logged with its segment count and alphabet, because a
copy change that doubles the bill should be visible in the log rather than only on
the invoice.

---

## Where the detail lives

| Question | File |
|---|---|
| what a letter says | `internal/templates/<purpose>/*.txt` — the copy is the product |
| load, fill, escape | `internal/templates/templates.go` |
| the served page | `internal/templates/pages.go`, `pages/unsubscribe.html` |
| the decision layer | `internal/service/delivery.go` — validate, preferences, claim, render, send, record |
| fan-out | `internal/service/alerts.go`, `internal/service/available.go` |
| deferral | `internal/service/defer.go` |
| kinds and preferences | `internal/model/pref.go`, `internal/service/prefs.go` |
| the transport | `internal/mail/mail.go`, `internal/channels/*.go` |
| the record | `internal/repository/log.go`, `migrations/0001_init.sql` |
