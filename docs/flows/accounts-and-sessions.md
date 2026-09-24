# Accounts, sessions and the tokens behind them

This document is the reasoning behind `services/auth-service`: who a user is, what a
session is worth, and what each one-time token — a link in a letter or a six-digit code
in an SMS — is allowed to prove. It is the long half of the comments in
`services/auth-service/` — the code keeps the invariant, this document keeps the
reasoning.

Everything here is about one service. auth-service owns `users`, `auth_tokens` and
`verified_sales`, mints every token, and decides who gets which letter; it neither
renders a letter nor speaks SMTP.

## The flow at a glance

The picture below follows one session from sign-in to a publish: the token carries the
claims `ev` and `ver`, a gated write reads the claim, and the refusal code
`email_unverified` is what makes the client trade the token in and retry once.

```mermaid
sequenceDiagram
    autonumber
    participant C as client
    participant G as gateway
    participant A as auth-service
    participant P as Postgres
    participant W as a gated write
    C->>G: sign in
    G->>A: the public catch-all forwards to auth-service
    A-->>C: a token carrying the claims ev and ver
    C->>W: publish a listing, message a seller
    W-->>C: 403 with the code email_unverified
    Note over C: the address was confirmed after issuance
    C->>A: refreshOnce trades the token in
    A->>P: re-read the role and account_type
    P-->>A: the user row
    A-->>C: a new pair carrying the new claims
    C->>W: retry the same call once
    W-->>C: the write goes through
    Note over G,A: ver is checked at refresh, not in the gateway
```

---

## 1. The account row

`model.User` is the row, and three of its columns are load-bearing in ways that are easy
to undo by accident.

**Nothing about the phone is on the public shape.** `Phone`, `show_phone` and the
per-provider e-mail/timestamp pairs are deliberately absent from `User`'s JSON and reach
a response only through the two explicit views: `NewProfile` for the owner and
`NewSellerProfile` for a buyer. Keeping them off `User` is what makes the phone safe by
default — a login or register response cannot carry it by accident, and publishing it has
to be a deliberate act in one of the two views. `NewSellerProfile` is where the
`show_phone` switch is honoured, and its `Phone` is a pointer with `omitempty` so that a
hidden number is *absent* from the JSON rather than present as a zero value a client
could render.

**`email_verified_at` is NULL only for an e-mail signup that has not clicked its link.**
A provider signup is verified by the provider (see §3), and accounts that predate
verification were backfilled as verified. The banner in the app reads exactly this
column, so the flag is a fact about the row and not a UI convention.

**`pending_email` is a change waiting for its own confirmation.** The account keeps using
the current address until the link mailed to the *new* one is opened, so a typo can never
lock somebody out. The profile carries `pending_email` so settings can say "waiting:
novi@adresa.hr" instead of pretending the change happened.

`provider_links` in the owner's profile carries the provider's e-mail and when it was
linked, and deliberately not the provider ID: that ID is a login authority, not something
a client gets to see or send back.

### The public seller card

`GET /api/v1/sellers/{id}` is the only cross-user read in the product, and it needs no
session: a stranger looking at an ad must be able to call about it. It answers with
`SellerProfile`, which never carries an e-mail and omits the phone unless the seller
published it.

`verified_sales` sits next to the name because that is where a buyer reads it ("5 sales
to 2 people is 2"), and it is a plain `int` with no `omitempty`: the key is always
present, so a seller with no confirmed sale reports `0` rather than a missing key. A
badge that renders only sometimes is how a number disappears from a screen.

`verified_sales` is **not** on `Profile`, and that is a decision rather than an
oversight. `Profile` is the echo of every settings write — name, phone, provider link —
and is derived from the `users` row alone. A counter that changes through a Kafka
projection would arrive in the answer to a *phone-number save*, making each of those
responses a snapshot of a number the write never touched: a second place the same figure
is published from, with different freshness than the seller card. The owner who wants
their own count reads it from the public card, which they can fetch for their own id.
For the same reason `model.NewSellerProfile` leaves `VerifiedSales` at 0 — the builder is
handed a user row and cannot see the projection, so the caller that can reach it fills
the number in rather than the builder inventing a zero.

---

## 2. Sessions: claims, not lookups

An access token is short-lived (15 minutes) and a refresh token trades for a new pair.
The access token carries three claims that matter:

| Claim | What it holds | Why it is a claim |
|---|---|---|
| `role` | `admin` when the address is in `ADMIN_EMAILS` | The role is *derived at issuance*, never stored. Re-login or refresh promotes and demotes, so a deployment can add an admin address without a migration |
| `ev` | the address is confirmed | Gated writes read the CLAIM, so no authenticated request pays for a database read |
| `ver` | the account's `token_version` | A password reset bumps `token_version`, which retires every token issued before it |

**The trade in one sentence:** `ver` is checked when a token is *refreshed*, not in the
gateway and not in each service, so a stolen access token survives at most its 15-minute
life and no authenticated request costs a database read. `account_type` and the role are
re-read from the user row at refresh time, which is also why a newly added admin e-mail
promotes on the next refresh rather than immediately.

The consequence to remember on the client side: **anything that changes the account
behind a live session has to trade the token in.** `/verify-email` refreshes the session
after the link succeeds, or a person confirms their address and is still refused a
publish for fifteen minutes. The two gated writes answer a 403 with the code
`email_unverified` (not the generic `forbidden`) precisely so the client can trade the
token in and retry the same call once — a 403 whose reason never reaches the screen is
indistinguishable from a broken site.

`Refresh` re-derives the role from the user's e-mail, which is why an admin promotion
lands on the next refresh; `UpdatePassword` deliberately publishes **no** `users.updated`
event, because a password is not seller data and every consumer would rewrite a
projection over a change none of them can see.

---

## 3. The e-mail token flows

Three flows share one table and one shape: mint a one-time token, mail a link, spend the
token when the link comes back. The token itself never touches the database — only its
SHA-256 — and issuing a new token invalidates the unused ones of the same purpose for
that user, so "send it again" cannot leave two live links in two inboxes.

The picture below is the whole e-mail flow, from the request that mints the token to the
click that spends it.

```mermaid
sequenceDiagram
    autonumber
    participant C as client
    participant A as auth-service
    participant P as Postgres
    participant R as Redpanda
    participant N as notification-service
    participant M as the mail server
    C->>A: register, or ask for the link again
    A->>P: store its SHA-256 in auth_tokens
    A->>P: retire the unused tokens of the same purpose
    A-->>C: the account works, the letter is best-effort
    A->>R: publish notifications.requested
    R-->>N: the request, with the letter and its link
    N->>M: send the letter carrying the link
    C->>A: open the link from the inbox
    A->>P: spendToken, a guarded UPDATE on used_at
    P-->>A: one row, so two clicks cannot both succeed
    A->>R: publish users.updated
    A-->>C: verify-email refreshes the session
    Note over A: unknown, used and expired share one sentence
```

A SHA-256 is the right digest here: 32 random bytes are 256 bits of entropy, so there is
nothing to brute-force and the plaintext has no business being anywhere but in the mail
and in the recipient's link. (The phone code is the exception — see §4.)

### Lifetimes and rate limits

| Purpose | Lifetime | Why |
|---|---|---|
| `verify_email` | 24 hours | Confirming an address is a "when you get to it" action |
| `change_email` | 24 hours | Same, and the letter goes to the new address |
| `reset_password` | 30 minutes | A reset link is a live credential, so it is minutes, not a day |

The limits on top of them are counted from the token rows themselves — no extra table, and
an expired window is just a `WHERE created_at >= $3` clause:

- resend a verification link: **1 per minute, 5 per day** per address. Both are checked
  *before* anything is minted, so a refused request costs nothing.
- forgot-password: **3 per hour** per address.

### Verify e-mail

`Register` stores `EmailVerifiedAt = NULL`: an e-mail signup has proved nothing about the
address yet. The account works immediately — browsing and reading — and the two writes
that attract abuse, publishing a listing and messaging a seller, are gated until the link
is opened.

The letter is best-effort by design: the account exists either way, and a failed send is
a letter the person can ask for again (the banner's "send again" is one click) rather than
a registration that half-happened. `ResendVerification` refuses with a 409 when the
address is already confirmed — nothing to do, and saying so is kinder than sending a
pointless letter — and while rate-limited it answers "a link was already sent", so a
refused request never mints a token.

`VerifyEmail` publishes `users.updated` because the account's state genuinely changed.

### Reset password

`ForgotPassword` **never reports whether the address exists.** The handler answers 202
whatever happens, so the only thing an outsider can measure is whether a letter arrives.
Three consequences follow, and each is deliberate:

1. An unknown address returns silently — same 202, no letter.
2. A Google-only (or Facebook-only) account gets a `wrong_provider` letter instead of a
   reset link: a reset link for a passwordless account would be a dead end, and saying why
   is useful to its owner and useless to a guesser.
3. A rate-limited request is *also* silent and still 202 — otherwise the limit itself
   becomes the oracle that says the address exists.

`ResetPassword` sets the new password and bumps `token_version`, which is what ends every
other session (checked at refresh, §2). A reset also proves control of the mailbox, so it
is accepted as a verification: an account that resets its password ends up
`email_verified_at` set too.

### Change address

`RequestEmailChange` records the new address as **pending** and mails the NEW address —
the whole point is to prove that address exists and belongs to this person. The account
keeps using the old one until that link is opened, so a typo cannot lock anybody out. The
current password is required when the account has one, an address already in use is a 409,
and re-entering the current address is refused rather than silently accepted. The letter
carries the address being confirmed so the reader can see that the typo they fear is not
in there, and its link adds `change=1`, which is what tells the verify-email page that
this token confirms an address change rather than an account's first address.

`ConfirmEmailChange` re-checks that the address is still free — between the request and
the click somebody else may have taken it, and the UNIQUE constraint would otherwise fail
deep inside a driver error — and then swaps it in, clears `pending_email` and marks it
verified, because opening the link *is* the proof that the address exists. The UPDATE is
guarded on `pending_email` still being the expected one, so a link for an address the
account has since changed its mind about is simply stale: it gets the same sentence as any
other unusable link.

### One sentence for every unusable link

Unknown, already used and expired all answer `errBadToken` ("poveznica je istekala ili je
već iskorištena"). Saying which part failed tells an attacker which guess was closest and
tells a legitimate visitor nothing they can act on. The same rule governs the code flow
(`errBadCode`) and the phone endpoints.

Two more guards worth naming:

- **`spendToken` marks the token used with a guarded UPDATE** (`WHERE used_at IS NULL`),
  so two clicks on one link cannot both succeed.
- **`validEmail` is a parser, not a substring search.** A check for "contains an `@`"
  accepted `ana@example.com\r\nBcc: victim@x.com`, which is header injection waiting for a
  letter to be written; the mailer now refuses such a recipient, so the account would
  simply never receive its link — with nothing on screen to explain why. The parsed
  address is also compared against the input, so a display form such as
  `Ana <ana@example.com>` is rejected, and surrounding whitespace is already gone because
  `normalizeEmail` trims.

---

## 4. The phone-code ledger and its limits

A phone number is proved by a **6-digit code sent by SMS**, because the message arrives on
the device it is proving. The number only becomes the account's number when the code comes
back, so a typo cannot leave a wrong number on a profile — and, through `show_phone`, on
every listing that person has.

The picture below is the phone ledger, from the request that mints the code to the lookup
that has to find it without a hash.

```mermaid
sequenceDiagram
    autonumber
    participant C as client
    participant A as auth-service
    participant P as Postgres
    participant R as Redpanda
    participant N as notification-service
    participant S as the SMS gateway
    C->>A: request a code for a number
    A-->>C: 409 if the number is verified or a code was sent
    A->>P: CreateToken retires the account's unused codes
    A->>P: store a bcrypt hash of the 6-digit code
    Note over A,P: a bcrypt hash cannot be looked up
    A->>R: publish notifications.requested
    R-->>N: the code, and no dedupe key
    N->>S: send the 6-digit code by SMS
    C->>A: send the 6-digit code back
    A->>P: LivePhoneToken, by user_id, phone and purpose
    P-->>A: the newest unused and unexpired row
    A->>P: attempts = attempts + 1, RETURNING attempts
    Note over P: five wrong guesses burn the code
    A-->>C: phone and phone_verified_at, written together
```

### Why bcrypt, and why that changes the lookup

`auth_tokens.token_hash` is a SHA-256 for the link flows and **bcrypt for `verify_phone`**.
The difference is the size of the secret: a link token carries 256 bits of entropy and has
nothing to brute-force, while six digits is a million possibilities — a plain digest of a
code is reversible in under a second from a database dump.

The price is that **a bcrypt hash cannot be looked up**: it carries its own salt, so the
same six digits hash differently every time. The phone flow therefore finds its row by
`(user_id, phone, purpose)` — `LivePhoneToken`, newest unused and unexpired — and compares
with `bcrypt.CompareHashAndPassword`.

### The limits

| Rule | Value | Why |
|---|---|---|
| Lifetime | 10 minutes | Six digits with unlimited time is not a secret |
| Wrong guesses | 5, then the code is burned | Six digits with unlimited guesses is not a secret either |
| Messages | 1 per minute, 5 per hour, **per number** | Every message costs money |
| Shape | 6 digits, left-padded to six | Unguessable in five tries, still readable off a lock screen ("004821" is a six-digit code) |

Both halves of the burn matter. The attempt counter is incremented in SQL
(`attempts = attempts + 1 ... RETURNING attempts`) because two guesses racing in two
requests must not both read the same number — a lost update would hand out a free guess —
and when the count reaches five the row is consumed, so the next attempt needs a new
message.

The rate limit is counted **per number** and from the token rows themselves, with no extra
table. The number is what costs money: an unthrottled "send me a code" is how an attacker
turns somebody else's SMS account into their own revenue. The limits are checked before
anything is minted.

### What the request half refuses, and why it is honest about it

These two routes are JWT-only, and different from the e-mail flows in two ways that both
follow from the caller being the account's owner:

- There is no address to be an oracle about, and the number is not a lookup key — the
  answer is the same whether or not it is on file.
- The request half refuses honestly with a 409: "the number is already verified" and "a
  code was already sent" are both useful to the person asking, and a stranger cannot use
  them for anything.

`RequestPhoneCode` deliberately does not store the number, and explicitly refuses an empty
normalized number: `model.NormalizePhone("")` returns `("", true)` because on a settings
screen empty means "clear the number" — right there, and catastrophic anywhere a code is
sent. `VerifyPhoneCode` refuses it for the same reason.

Two more details that look like fussiness and are not:

- **A nil notifier is an error, not a silent success.** A deployment with no notifier would
  otherwise report a code sent to a message nobody will ever receive.
- **A failed send is returned and still consumes the rate-limit slot.** The person is
  waiting for a message that did not go out, so a silent success is worse than an error —
  and a gateway that is broken must not be pumpable either.

### One live code per ACCOUNT, not per number

`CreateToken` retires the unused tokens of the same purpose for that user before inserting,
so asking for a code for a second number kills the first number's code. That is deliberate
— one live secret per account at a time — and it is why "now verify the old number" after
asking about a new one fails. It is also what makes the *second* message the one that
works: the message that arrives last is the one the account will accept.

The code is drawn with `crypto/rand`, never `math/rand`: the latter is seeded predictably
enough that a few observed codes narrow the next one, which for a six-digit secret is most
of the security gone. The plaintext exists from the generator to the SMS and nowhere else
— not in the response (202 with no body), not in this service's log, and not in the event.

Success writes **both halves in one statement** (`phone = $2, phone_verified_at = NOW()`),
because a phone that is stored but not verified, or verified but not stored, is a state
nothing else in the platform expects. It then publishes `users.updated` — the same contract
a profile edit follows — and logs the fact without the number: the delivery log is where a
phone number belongs, and it already has it.

### Normalizing a number

`model.NormalizePhone` canonicalizes an input to `+<country><number>` with every separator
removed, and that stored form is what becomes a `tel:` link and what keeps two writings of
one number from looking like two sellers. The rules, and why each exists:

- **Separators** (whitespace, `(`, `)`, `-`, `.`) are stripped: they are typing habits, not
  part of the number. Dots are in the set because Croatian numbers are commonly written
  `091.234.5678`, and rejecting a save over a dot would be a bug report nobody can act on.
- **The international prefix is required**, written either `+385…` or `00385…`; the second
  is rewritten to the first because it is the same number in its other common spelling. A
  national form such as `091…` is *rejected* rather than guessed: the country cannot be
  inferred from an account, and a wrong guess means a buyer dialling a stranger.
- **The digits after `+` must be 8–15 and must not start with `0`** — that digit is the
  country code, and no country code starts with 0, which is also what stops `+00385…` from
  sneaking through as valid once the `00` rewrite has happened. (E.164 allows at most 15
  digits; 8 is the shortest number this marketplace can plausibly be given — a Croatian
  number is 9 national digits, 11 with its `+385`.)
- **An empty** (or separator-only) input means "no number": `("", true)`, so one call serves
  both "set it" and "clear it". Every caller that sends a code must therefore refuse an
  empty result explicitly.

Changing the number clears `phone_verified_at` in the same statement that sets it, and the
comparison reads the OLD row (every SET expression sees the row as it was): saving a
*different* number clears the timestamp, re-saving the same one keeps it. Without that,
editing the phone on the settings page would leave a "verified" badge on a number nobody
ever confirmed.

---

## 5. Providers (Google and Facebook)

`internal/oauth` verifies an access token server-side against the provider and returns the
identity. The service never trusts a client's claims about who it is: Google's `tokeninfo`
must return a non-empty `sub` and an address the provider marks verified, and a token
minted for another app is rejected when `GOOGLE_CLIENT_ID` is configured. Facebook's
Graph `/me` may legitimately return no e-mail (some accounts are phone-only), so a missing
e-mail is not fatal — the account links by `facebook_id` — and `debug_token` runs first
when app credentials are configured.

Two different paths use that identity, and they behave differently on purpose:

- **Login** (`createOAuthUser`) may *join* an existing account: if the e-mail already
  belongs to a password-registered account (or the other provider), the provider ID is
  linked to it instead of creating a duplicate. Joining an account you can already sign
  into is the intent here.
- **The settings page** (`LinkProvider`) never merges accounts. The identity must be free
  (otherwise `providerTaken`, a 409), and replacing an identity already linked for the
  same provider is refused (`providerDifferent`), because replacing it silently would
  change which account signs in. An empty provider ID is rejected before it can reach the
  UNIQUE column: `''` is a value to Postgres, so the second such link would collide with
  the first instead of failing obviously.

A new OAuth signup writes the display e-mail and the link timestamp with the identity —
those are what the settings page shows for a connected account — and sets
`email_verified_at`, because the verifier refuses any identity the provider does not mark
verified. That is what makes "no verification needed with Google" true in the data and not
only in the UI.

One extra rule on link: **a provider whose verified address is the account's own address is
proof of that mailbox.** Google or Facebook saying "this person controls ana@example.com"
answers exactly the question a verification link asks, so linking such a provider marks
the address verified. Without it, somebody who signed up by e-mail and then connected
Google would keep being nagged to confirm an address they demonstrably control.

Unlinking clears the identity, its display e-mail and its timestamp together, so no stale
address survives. Removing the **last** sign-in method is refused with a 409: a misclick
there locks somebody out of their own account, and no support tool in this stack could
undo it.

The database is the authority on all of this. `providerColumns` builds the column names
into the SQL, so an unknown provider is rejected rather than defaulted, and the UNIQUE
constraint on `google_id` / `facebook_id` — not the service's prior check — is what makes
two concurrent links safe: the loser gets a 23505 mapped to `ErrConflict`.

---

## 6. The letters belong to notification-service

auth-service mints the token and builds the link, because it owns `auth_tokens`; it decides
*who* gets *which* letter and *what link* it carries. The words, the HTML, the SMTP
transport, the retries and the delivery log belong to `notification-service`, which never
calls back here to ask for a token — which is what keeps a consumer restart from becoming a
letter that never arrives. auth-service no longer has an SMTP dependency at all.

A `NotificationRequest` therefore carries the letter, the address, the link, the data
values, the brand, and a `dedupe_key`. The template names are duplicated in this service on
purpose: this service names a letter, and a typo has to fail loudly at the far end rather
than render nothing. The five are `verify_email`, `reset_password`, `change_email`,
`wrong_provider` and `verify_phone`.

The brand travels **inside each request** rather than being assumed by the far end, so the
letters say whatever this deployment says (`BRAND_NAME`, the same value the web app keeps
in `frontend/packages/i18n`); `MAIL_FROM_NAME`, the From display name, is
notification-service's own setting. The log line names the message and the recipient and
never the secret: a link or a code is in the event and in the recipient's inbox, and
nowhere else.

### Dedupe keys, and the one letter that has none

Kafka is at-least-once, so notification-service claims the `dedupe_key` in
`notification_log` (UNIQUE) *before* sending, and a conflict means "already handled". The
auth letters build their key from the **token's hash**, not the token: the key lands in a
database column, and the plaintext of a verification link has no business being there.

`verify_phone` carries **no** dedupe key, and that is the point of the difference. A
six-digit code repeats across people by design — a million possibilities and thousands of
codes a day means collisions are routine — so a key built from the code would make the
second person's code look like a redelivery of the first and *drop the message*. The
request id is the honest identity of "this SMS" (the delivery log falls back to it), and it
still makes a redelivered Kafka event harmless; it just does not pretend two people's codes
are the same message.

### The events

| Topic | Payload | Notes |
|---|---|---|
| `users.created` | `user_event` (`type = created`) | Publish-after-commit; a failed publish is logged, never fatal |
| `users.updated` | `user_event` (`type = updated`) | Carries a committed profile, phone or provider change, so a consumer that needs seller data (the search index is the next one) has the stream already flowing instead of polling |
| `notifications.requested` | `notification_requested_event` | The letter request; a failure is returned to the caller, which is usually a registration that would rather log it than pretend somebody was e-mailed |

Both user events share one schema and one payload builder — only the `type` symbol differs.
The payload builder must name every field: a field left out does not error, Avro fills the
schema default, and the consumer silently sees the default instead of the value.

---

## 7. The verified-sale projection

`POST /api/v1/listings/{id}/confirm-sale` (the buyer's confirmation) publishes
`sales.confirmed`, and this service turns it into **one verified sale per DISTINCT buyer**.
The number on the seller card is how many distinct people have confirmed buying from them,
which is why "5 sales to 2 people is 2".

The picture below is the whole projection, from the buyer's confirmation to the number on
the seller card.

```mermaid
sequenceDiagram
    autonumber
    participant B as buyer
    participant L as listings
    participant R as Redpanda
    participant A as auth-service
    participant P as Postgres
    B->>L: confirm-sale, the buyer's confirmation
    L->>R: publish sales.confirmed
    R-->>A: the confirmation, at-least-once
    Note over A,R: this consumer starts at the first offset
    A->>P: ON CONFLICT (seller_id, buyer_id) DO NOTHING
    P-->>A: one row per distinct buyer, first row kept
    B->>A: read the public seller card
    A-->>B: verified_sales, where 5 sales to 2 people is 2
```

The whole DISTINCT rule is the database's primary key. `RecordVerifiedSale` inserts with
`ON CONFLICT (seller_id, buyer_id) DO NOTHING`, so:

- five sales to the same person are **one** row;
- a redelivered event, or a second confirmation between the same two people, is a silent
  no-op rather than a second row or an error;
- `DO NOTHING` (rather than `DO UPDATE`) also keeps the **first** `listing_id` and
  `confirmed_at`, so the row answers "these two have completed a sale" and a later event
  cannot rewrite the pair's history — the audit trail does not move.

The consumer holds the repository directly rather than going through the service, because
there is no business decision left between decoding the event and writing the row: the rule
*is* the constraint. It consumes from the **first offset**, so a fresh deployment counts the
confirmations that already happened instead of starting every seller at 0; replaying topic
history is expected to park any pre-Avro legacy message in the DLQ once, after which the
group commits past it, which is why the loop treats a poison message as a delay and not as
a reason to stop. One unreadable event must never stop the counter: a consumer that exits
on a poison message would silently freeze every seller's number until a restart.

An event missing an id is rejected instead of stored — an empty string is a value to
Postgres, so an empty `buyer_id` would make every such event the *same* buyer, the one way
a bad producer could inflate or collapse the number this table exists to get right. A
missing `listing_id` is accepted: it is audit detail, not part of the key.

**The counter is a projection, so it is eventually consistent, deliberately.** listings is
the authority on which sales are confirmed, and this service only mirrors the confirmations
it has seen. A missed event under-counts until the next confirmation — and because the row
is keyed by the pair, *any* later confirmation between the same two people repairs the
count whole rather than gaining a second row for the same buyer.

`VerifiedSaleCount` reads the pair index's leading column, so no extra index or cache is
needed. It answers 0 when there are none, which is the honest answer for a new seller — but
a **failed** count is an error, never a zero: that number is a seller's reputation, and
answering 0 because a query broke would quietly call an established seller brand new.

The DLQ for this consumer is `auth-service-dlq`, created by the Makefile's `TOPICS`
(topics are not auto-created), and its subject is registered under the *sale-confirmed*
schema so a re-wrapped poison message stays decodable by console tooling.

---

## 8. Rows, migrations and startup

- The schema is a **deployment step**, not the service's job: it must already be migrated
  (`make migrate`, run by the one-shot container before any service starts). The constructor
  *verifies* the database is at the expected version and refuses to start if it is behind,
  which is what stops a replica from racing DDL on boot and what keeps the application free
  of DDL rights. See [ADR 0006](../adr/0006-schema-migrations.md).
- `userColumns` in `repository/sql.go` is the canonical select list, in the exact order its
  scan maps it, so a new column cannot be added to one read and forgotten in the next. Every
  nullable column is scanned through a pointer and normalized to its zero value;
  `password_hash` is NULL for an OAuth-only account, the provider ids and their display
  pairs are NULL when that provider is not linked, and the pending-address and phone columns
  stay NULL until the settings page fills them.
- `CreateUser` does not write `show_phone`: the column's `DEFAULT TRUE` has to decide the
  initial value (the phone is published by default), and an explicit Go zero value would
  quietly insert FALSE for every new account. Empty OAuth ids insert as NULL for the
  mirror-image reason — Postgres UNIQUE treats `''` as a value, so two non-OAuth users would
  collide on `google_id` / `facebook_id`. A provider id arriving without its display pair is
  given what the schema backfill uses: the account e-mail and `created_at`, so "a linked
  provider always has an address in the settings page" is true for every caller.
- `UpdateProfile` applies a partial edit: `nil` means "not sent, leave it alone" and `""` for
  the phone means "clear it", which is why every field is a pointer. An all-unknown body is
  a client bug and is refused, because answering 200 would hide it behind a save that
  silently did nothing.
- `SetProviderLink` and `ClearProviderLink` write identity, display e-mail and timestamp
  together, and `SetPasswordHash` bumps `token_version` in the same statement as the new
  hash.

## 9. Where the routes gate themselves

`/api/v1/auth/` is a **public catch-all in the gateway on purpose**: auth-service applies
its own middleware, and the routes that act on the caller's account (`me`, `password`,
`verify-email/resend`, `email`, `providers/*`, and the two phone routes) each gate
themselves. A new authenticated auth route therefore needs the middleware in
`cmd/main.go`, not a gateway pattern.

Public, because the mailed link *is* the credential: `verify-email`, `password/forgot`,
`password/reset`, `email/confirm`, plus `GET /api/v1/sellers/{id}`. `password/reset`
deliberately does not sign the person in — they land on the sign-in form with their new
password, which is also how they get a token carrying the new token version. And
`verify-email/resend` is authenticated rather than address-based: this service only ever
mails an address whose owner is asking.

Two shapes return often enough to be worth stating once. A settings write answers with the
**full profile**, the same shape `GET /api/v1/auth/me` returns, so a client can replace its
state with the response instead of re-fetching. And `RequestEmailChange` answers **202**,
not 200, because the address is pending and not changed — the response says so through
`pending_email`.
