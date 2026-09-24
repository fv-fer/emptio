# Security

How the platform decides who you are, what it keeps about you, and what it does
not do yet.

This is written for a reviewer or a future auditor as much as for a new engineer:
every claim below is anchored to a file, and the gaps are named rather than
implied. The platform **is not deployed** — there is no environment, no
certificate, no key management and no account deletion — and the document says so
wherever it matters instead of describing an aspiration.

The short version: authentication is a symmetric JWT with a claims-based session,
authorisation is a role claim plus per-route middleware, the abuse model is one
per-IP bucket plus a handful of per-address limits, and **the only implemented
data right is unsubscribe**.

---

## 1. The auth model

### 1.1 The tokens

One JWT, HS256, signed with a single symmetric secret (`JWT_SECRET`) that every
service holds. There is no asymmetric key and no key id: **whoever has
`JWT_SECRET` can mint any token, including an admin one.**

| Claim | Meaning |
|---|---|
| `uid` (and `sub`) | the account id |
| `ttp` | token type, `access` or `refresh` — validated against what the caller expects |
| `role` | `user` or `admin`, derived at issue time (see §1.4) |
| `act` | `person` or `business` |
| `ev` | **e-mail verified**, the claim the gated writes read |
| `ver` | `users.token_version` at issue time |
| `iat`, `exp` | issued at, expiry |

`AccessTTL` is **15 minutes**, `RefreshTTL` is **7 days**
(`internal/go/pkg/auth/auth.go:17-20`). Defaults for `role`/`act` are filled in on
validation when the claim is absent, so a token minted before roles existed still
authenticates as a `person`/`user`.

### 1.2 Why a claim and not a lookup

`ev` travels **in the token** rather than being looked up per request, and that
is a deliberate trade: publishing a listing and messaging a seller are the two
gated writes, they are hot paths, and neither should cost an auth-service round
trip or a database read.

The consequence is that a claim is a **snapshot**: confirming an address or
changing a role does not change a token that was already issued. A session that
predates the change keeps the old answer until the token is exchanged.

Two mechanisms exist because of that, and both are needed:

**(a) The client trades the token in.** The gated writes refuse with the error
code **`email_unverified`** — `sharederrors.ErrEmailUnverified`, a 403 that is
deliberately not the generic `forbidden` — and the client reads that code as
"the claim is stale, refresh and retry once"
(`frontend/packages/api/src/client.ts`, `gateway.ts`). A 403 whose reason never
reaches the screen is indistinguishable from a broken site, so the listing's
message box and the chat composer print the service's own sentence when the
retry is refused as well: at that point the address really is unconfirmed.

**(b) The token exchange is coalesced.** `refreshOnce()` in
`frontend/apps/web/lib/gateway.ts` is one shared promise: the first caller starts
the exchange and everybody else awaits it, and the next expiry starts a new one.
It runs both after an explicit account change (`refreshSession()`, called by
`/verify-email` when the link succeeds) and after a 401 — so a page load that
fires the badge, the owner bar and the listing at once, all with an expired
token, makes **one** call to `/auth/refresh` rather than four.

### 1.3 `ver`, and what a password reset really ends

`ver` is checked in exactly one place: `auth-service`'s `Refresh`
(`services/auth-service/internal/service/user.go:405-430`). The refresh token is
validated, the account is re-read, and `fromToken.TokenVersion != u.TokenVersion`
is a 401.

The trade is stated in the code: **no authenticated request pays for a database
read**, and a stolen *access* token survives at most its 15-minute life.

What actually bumps `token_version`:

| Action | Bumps? | Effect |
|---|---|---|
| `POST /api/v1/auth/password/reset` (from a mailed link) | **yes** — `repo.SetPasswordHash` | Every token issued before it stops being refreshable. "I reset my password" means "nobody else is still signed in." |
| `POST /api/v1/auth/password` (signed in, with the current password) | **no** — `repo.UpdatePassword` writes `password_hash` only | Other live sessions keep working, up to seven days. Change your password on a laptop and a session on a phone is not ended. |

Refresh tokens are **not rotated** and there is no denylist: a refresh token is
valid until it expires, unless a password reset moves `ver` past it. `refreshOnce`'s
own comment anticipates the day that changes ("wrong the moment refresh tokens
rotate").

### 1.4 The admin surface

**Admin is a derived claim, not a stored flag.** `auth-service` holds the
comma-separated `ADMIN_EMAILS` (lower-cased into a set at construction,
`internal/service/user.go:113-135`) and `roleFor(email)` returns `admin` or
`user`. The role is stamped into the token pair in `Register`, `Login`,
`OAuthLogin` and **re-derived on every `Refresh`** — so adding an address to
`ADMIN_EMAILS` promotes that person on their next refresh or sign-in, and
removing it demotes them. Nothing is written to the database, and no admin can
grant admin to anybody.

Admin-only, with where the check lives:

| Route | Gateway | Service |
|---|---|---|
| `PATCH /api/v1/listings/{id}/moderation` | `authMw(adminMw(...))` | `listings`: `protectedAdmin` = `AuthMiddleware` + `AdminMiddleware` |
| `GET /api/v1/listings/{id}/reports` | `authMw(adminMw(...))` | `listings`: `protectedAdmin` |
| `GET /api/v1/trust/listings/{id}` | `authMw(adminMw(...))` | **nothing** — see below |

The two `listings` routes are gated **inside the service as well as at the
gateway**, on purpose: every service port is published on the host
(`docker/services.yml` maps 8091–8097), so "the gateway checks it" is not a
security boundary. The comment above `protectedAdmin` says exactly this.

**`trust-service` does not do that.** `cmd/main.go:153-158` registers
`GET /api/v1/trust/listings/{id}` plus the two suggestion routes with
`mux.HandleFunc` and no middleware at all, and `POST /api/v1/trust/suggest` is the
route that spends GPU time on the vision model. The gateway does gate the score
route as admin-only, so the administrative intent holds for traffic that comes
through :8080 — and does not hold for anything that can reach :8097. Untrusted
access to `trust-service` yields moderation data (scores and their `reasons`),
unauthenticated suggestions, and free rein over the acceptance counter. If the
ports stop being published or a network policy lands in front, the gap closes;
until then it is real, and the fix is the three lines `listings` already has.

Moderation itself is an API with **no UI yet** — the one route in the product a
seller cannot call.

### 1.5 What else the model does not have

- **No roles beyond user/admin**, no scopes, no per-object permissions. Every
  ownership decision is an explicit comparison in the service (`owned()`,
  participant checks), and the deliberate answer to "not yours" is usually
  **404, not 403**.
- **No session list, no "sign out everywhere"**, no device management for
  sessions (only for push tokens).
- **No MFA, no login notifications**, and no lockout on repeated failed logins —
  the gateway's per-IP bucket (§5) is the only brake.
- **No token revocation list.** The only lever is `ver`.
- **No anti-enumeration on registration**: a duplicate address is a 409
  `ErrConflict`. `POST /api/v1/auth/password/forgot` is silent on purpose — it
  returns the same 202 whether or not the address exists, and stays silent even
  when it is rate-limited, "otherwise the limit itself becomes the oracle".
  The two halves disagree, and only one of them was designed.

### 1.6 Where the client keeps the tokens

Worth stating because it decides the impact of any XSS:

- **Web**: `localStorage` (`emptio.access`, `emptio.refresh`) — readable by any
  script on the origin, and it is where the 7-day refresh token lives.
- **Mobile**: module-level variables in memory — tokens do not survive an app
  restart. The code says so itself: "Tokens are kept in memory for the scaffold;
  secure storage is a tracked TODO" (`frontend/apps/mobile/src/api.ts:6`).

---

## 2. The gateway's public / JWT / optional split

`services/api-gateway/internal/router/router.go` registers **74 patterns**, full
path, no rewrite. Every one of them is wrapped in the per-IP rate limiter first;
the auth level is the second wrapper. There are four levels.

**Public (no token at all).**

- `POST /api/v1/auth/register`, `/login`, `/oauth`, `/refresh`
- `POST /api/v1/auth/verify-email`, `/password/forgot`, `/password/reset`, `/email/confirm`
- `GET /api/v1/sellers/{id}`
- `GET /api/v1/listings`, `/durations`, `/reservation-options`, `/save-counts`
- `GET /api/v1/search`, `GET /api/v1/search/similar`
- `GET /api/v1/categories…`, `GET /api/v1/locations…`, `GET /api/v1/models/{id}/engines`
- `GET /api/v1/media/…` (all reads; the service re-checks `/meta` itself)
- `GET|POST /api/v1/notifications/unsubscribe?token=…`

**JWT** (`sharedauth.AuthMiddleware`, 401 without a valid access token).
Everything that writes or that belongs to a person: listing writes, renew, sale
and confirm-sale, the reservation routes under `/listings/{id}/reservations`, the
whole of `/me/…` (listings, sales, saved listings, viewed, saved searches,
recent searches, devices, notification prefs, removal quota), media upload,
all conversation REST, and `POST /api/v1/trust/suggest` with
`POST /api/v1/trust/suggest/{id}/accepted`. The nine `/api/v1/auth/` routes that
act on the caller's own account are JWT too, but the gateway does not wrap them —
see exception 1 below.

**Optional** (`OptionalAuthMiddleware` — a valid token narrows the answer, no
token still gets a public one). Used where the listing page is a server
component with no token to offer but the reader might be the owner:

- `GET /api/v1/listings/{id}` — a removed listing's content is for its owner only
- `GET /api/v1/listings/{id}/reservation` — the answer says whether the hold is *yours*
- `GET /api/v1/recommendations` — anonymous visitors get the trending pool

**JWT + admin**: §1.4.

### The two deliberate exceptions

**1. `/api/v1/auth/` is a public catch-all.** The gateway proxies the whole
prefix without checking anything, and `auth-service` applies its own middleware
route by route (`services/auth-service/cmd/main.go:140-177`). The routes that act
on the caller's account — `me`, `password`, `verify-email/resend`, `email`,
`providers/*`, `phone/request`, `phone/verify` — each carry
`sharedauth.AuthMiddleware` themselves; the ones that spend a mailed link are
public because the link *is* the credential and the person following it may well
be signed out (that is the whole point of a reset). The phone routes are JWT-only
unlike the e-mail flows: a code is asked for by somebody already signed in, and
there is no address here to be an oracle about.

The consequence to remember: **a new authed auth route needs the middleware in
`services/auth-service/cmd/main.go`, not a gateway pattern.** Adding a pattern at
the gateway would not tighten the service, and the service's own port is
published anyway.

**2. `GET /api/v1/ws?token=<access JWT>` proxies WITHOUT gateway auth.** A browser
cannot set headers on a WebSocket handshake, so the token travels in the query
string and `messaging-service` validates it itself before accepting the socket
(`services/messaging-service/internal/ws/ws.go:68-78`) — a bad token is a 401
before the upgrade. The handler passes `InsecureSkipVerify: true` to
`websocket.Accept`, deliberately: `coder/websocket` rejects a cross-origin
handshake by default and a browser always sends `Origin`, so every browser client
was denied. It is safe *because the handshake is already JWT-gated*, and the note
that goes with it is that this endpoint must never be exposed unauthenticated —
the origin check is off.

Two supporting facts:

- **A token in a query string is a token in a log**, in a browser history and in
  a proxy's access log. It is not in *ours* only because the shared request
  logger records `r.URL.Path` and not the query (§3.3).
- The **one-click unsubscribe** makes the same trade for the same reason: the
  reader arrives from an inbox, so the signed token in the query is the whole
  credential, and the route is public at both the gateway and the service.

---

## 3. PII inventory

Read out of `services/*/migrations/0001_init.sql` (all seven, plus the Redis
keys the search service writes). "Retention" means what the code actually does,
not what a policy would like.

### 3.1 auth-service — database `auth`

| Data | Where | Why it exists | Retention |
|---|---|---|---|
| E-mail address | `users.email` (UNIQUE, lower-cased on write) | the login identity; the address every letter goes to; the `ADMIN_EMAILS` match | forever — no deletion exists (§6) |
| Address in flight | `users.pending_email` | an address change that has been requested and mailed but not confirmed | until the link is confirmed or another change replaces it |
| Password hash | `users.password_hash` | **bcrypt, `bcrypt.DefaultCost`**; NULL for OAuth-only accounts; minimum 8 characters | forever |
| Display name | `users.name` | shown on listings and on the public seller card | forever |
| Phone number | `users.phone`, `phone_verified_at`, `show_phone` (default **true**) | the verified badge and the "Prikaži broj" button | forever; published through `GET /api/v1/sellers/{id}` whenever `show_phone` is on and the number is non-empty |
| Provider identity | `users.google_id` / `facebook_id` (+ `google_email`, `facebook_email`, `*_linked_at`) | which external account signs in | forever |
| Links and codes sent | `auth_tokens.email`, `.phone`, `.token_hash`, `.attempts`, `.expires_at`, `.used_at` | proves control of an address or a number | **no pruning** — used and expired rows accumulate indefinitely |
| Verified sales | `verified_sales(seller_id, buyer_id, listing_id, confirmed_at)` | the "N sold to N people" badge | forever |

**The two hash algorithms, and why they differ.** `auth_tokens.token_hash` is a
**SHA-256** for the three link flows and **bcrypt** for `verify_phone`. The link
token is 256 bits of entropy, so a digest of it is not reversible in any
meaningful sense. A six-digit code is a million possibilities: as a digest it is
reversible from a database dump in under a second, so it gets a slow hash. The
consequence is documented in the code and worth repeating — **a bcrypt hash
cannot be looked up**, so the phone flow finds its row by
`(user_id, phone, purpose)` rather than by hash, and compares with
`bcrypt.CompareHashAndPassword`.

Token lifetimes: verify-email 24 h, password reset **30 min**, address change
24 h, phone code **10 min** with 5 wrong attempts burning it. Every one is
single-use, and issuing a new one retires the previous one for that purpose.

### 3.2 listings — database `listings`

| Data | Where | Why | Retention |
|---|---|---|---|
| Title, description | `listings.title`, `.description` | the ad itself | public while visible; kept after it stops being visible |
| Street name | `listings.street` (free text, optional) | sell-page autocomplete | as above |
| Pin | `listings.pin_lat`, `.pin_lon`, `.pin_source` | the map marker | as above |
| Reading history | `listing_views(listing_id, user_id, viewed_at)` — one row per person per listing — plus the `listings.views` counter | "N views" and the unique-viewer count | forever |
| Bookmarks | `saved_listings(user_id, listing_id, saved_at)` | the heart, and the public count | until unsaved, or the listing is deleted |
| Reports | `reports.reporter_id`, `.reason`, `.note` | moderation; the note is the reporter's own words | forever; readable by moderators only |
| Take-down ledger | `listing_removals(seller_id, listing_id, removed_at)` | the 5-per-30-days quota is counted from it | forever |
| Reservation parties | `listing_reservations(seller_id, buyer_id, reason, …)` | who asked whom, for what | forever |
| Sold to | `listings.sold_to_user_id`, `.sale_confirmed_at` | the buyer's confirmation, and the verified-sale trigger | forever |

**A listing's coordinates are approximate on purpose, and only sometimes.** For
a listing with no submitted pin, every read derives the point *server-side* from
the location row's centroid by a deterministic offset keyed on the listing id
(`model.ApproximatePin`, FNV-1a, radius 120 m for a neighbourhood up to 800 m for
a county; a country row is returned unchanged). Deterministic means a pin never
jitters between requests or platforms, and co-located listings separate instead
of stacking. A pin the seller placed themselves (`pin_source` = `seller` or
`street`) is the listing's exact location and always wins; it is
sanity-boxed to Croatia and distance-capped against the listing's own location
row, and it is public. There is no UI switch that says "publish an approximate
point instead of mine" — the choice is "place a pin" or "don't".

### 3.3 media and messaging — content, and what is public

| Data | Where | Why | Retention |
|---|---|---|---|
| Uploaded photos and video | MinIO bucket `media`; keys and status in the `media` table | the ad's images | forever; **served publicly** by `GET /api/v1/media/{id}[/{size}]` with `Cache-Control: public, max-age=31536000, immutable` |
| Message text | `messages.text` (database `messaging`) | the chat | forever — **there is no delete route**, and a message is the other party's record too |
| Attachments | MinIO bucket `chat`; keys in `attachments.keys` | photos sent in chat | forever; bytes are participant-gated and streamed with `Cache-Control: private, max-age=86400` |
| Read state | `conversation_reads.last_read_at` | the unread badge | forever |
| Participants | `conversations(buyer_id, seller_id, listing_id)` | who is in the thread | forever |

Note the asymmetry: **a listing photo is public content by design** (a marketplace
needs it), while a chat attachment is private to two people. Both live in the
same MinIO instance with the same credentials and the same plaintext-on-disk
story (§7).

### 3.4 search-service — a behavioural profile

| Data | Where | Why | Retention |
|---|---|---|---|
| View profile | `listing_views`, `user_attr_views`, `user_category_views`, `user_location_views` | recommendations; counters only, no timestamps | forever |
| Saved searches | `saved_searches(name, q, filters, last_checked_at, last_alerted_at, alerts_today)` | the standing query and the letter's contents | until deleted by the person |
| Alert log | `search_alert_sent(saved_search_id, listing_id, sent_at)` | "this listing was already reported" | pruned after **90 days** (`alertedRetention`) |
| Recent views | Redis list `views:<user_id>`, max 100 ids | "recently viewed" | Redis TTL **30 days** |
| Recent searches | Redis list `recent_searches:<user_id>`, max 8 | the search box's memory | Redis TTL **90 days** |

Redis has a data volume in compose, so these survive a container restart and are
plaintext on it.

### 3.5 notification-service — the second copy of every address

| Data | Where | Why | Retention |
|---|---|---|---|
| Address + name | `user_contacts(user_id, email, name)` | so any service can ask for a letter **by account id** and the letter is still addressed and personalised — no service keeps its own copy of people's addresses | **none** — this is the second copy of every address, kept forever |
| Delivery log | `notification_log(to_addr, user_id, channel, kind, template, status, attempts, error, provider_id, created_at, sent_at)` | the record of what was sent to whom, and the dedupe key that makes sending idempotent | pruned daily after `NOTIFICATION_RETENTION_DAYS` (**default 90**) |
| Push tokens | `device_tokens(token, user_id, platform, created_at, last_seen)` | push delivery | removed when the person forgets the device (`DELETE /me/devices/{token}`) and when Expo reports the token dead; no age-based pruning |
| Unsubscribe tokens | `unsubscribe_tokens(token, user_id, kind)` | the one-click link | **no expiry** — the token is `HMAC(secret, "unsubscribe\|user\|kind")` and the stored value is its SHA-256, so a years-old letter's link still works |
| Preferences | `notification_prefs(user_id, kind, channel, enabled)` | the switches | until changed |

`to_addr` holds an e-mail address for the e-mail channel and **a phone number for
the SMS channel** — the delivery log is the one place a number is recorded
outside `users.phone`.

### 3.6 trust-service

| Data | Where | Why | Retention |
|---|---|---|---|
| Fraud score | `scores(listing_id, score, reasons, suggested_category, confidence, created_at)` | moderation; `reasons` is the explanation | forever |
| Seller listing history | `seen_listings(id, category_id, price_cents, seller_id, created_at)` | duplicate and price statistics behind a score | forever |
| Suggestion cache | `category_suggestion_cache(media_id, taxonomy_version, category_id, confidence, source, model, alternatives)` | one model call per photo, not two | forever |
| Category statistics | `category_stats(category_id, median_price_cents, sample_count)` | aggregate; **no personal data** | forever |

### 3.7 PII in the logs

Logs are the fourth copy, and the least controlled:

- The recipient is logged as `"to"` on `notification requested`,
  `notification sent` (**success** lines too), `notification failed`,
  `notification skipped`, `notification not sent`, the deferral path, and
  `sms accepted by gateway`. For SMS that `"to"` is the phone number.
- `user_id` is logged on many lines, including `phone verified` and
  `removed dead device token`.
- `"path"` is logged **without the query string**, which is why the WS token and
  the unsubscribe token do not appear.
- Request bodies are never logged.

Logs live on container stdout with no collection, no retention and no access
control beyond "whoever can run `docker compose logs`". See
[docs/observability.md](observability.md) §5.

### 3.8 What is *not* personal data here

`locations` and `streets` (both with lat/lon) are public geographic reference
data — a country, 21 counties, 128 cities and neighbourhoods, plus street names
from an OSM extract. `categories`, `manufacturers`, `models` and `engines` are a
catalogue. The encrypted seed files hold it, and the encryption is about the
curated catalogue being an asset, not about privacy.

---

## 4. Secrets

**Only `.env.example` is committed.** `.env` is the first line of `.gitignore`,
and it is the file every secret is read from — compose interpolates it
(`docker/services.yml`, `${VAR:-default}`). There is no Docker secret, no Vault,
no SOPS, no KMS and no per-environment store anywhere in this repository; the
closest thing is that `SEED_PASSPHRASE` is only ever passed as an environment
variable to a one-shot container.

| Secret | Read by | Dev default | If it leaks |
|---|---|---|---|
| `JWT_SECRET` | all eight services | `dev-secret-change-me` | Total. Anyone can mint an access token for any account, **including `role: admin`** — the signature is symmetric and the role is a claim. |
| `UNSUBSCRIBE_SECRET` | notification-service | falls back to `JWT_SECRET` **with a logged warning** | Anyone can forge an unsubscribe link and turn off another person's alerts. Rotating it invalidates every link already in an inbox; so does rotating `JWT_SECRET` while the fallback is in use. |
| `SEED_PASSPHRASE` | `seed-taxonomy`, `seed-vehicles`, `seed-encrypt`, `seed-decrypt` | none — required | The curated taxonomy and catalogues become plaintext. Not personal data (§3.8). |
| `PG_PASSWORD`, `DATABASE_URL` | every DB-owning service | `emptio` / `emptio` | Every database, read and write. No TLS (§7), so it is also sniffable on the wire. |
| `MINIO_ACCESS_KEY` / `MINIO_SECRET_KEY` | media, messaging, trust | `emptio` / `emptio12345` — also the MinIO **root** user in compose | Every uploaded photo and chat attachment, plus the buckets. Note these are root credentials, not a scoped service account. |
| `MEILI_API_KEY` | search-service | `emptio` | The search index: every visible listing's full text and `_geo`, and the ability to delete it. |
| `MAIL_USER` / `MAIL_PASSWORD` | notification-service | empty (Mailpit in dev) | Send as the platform's From address. |
| `SMS_TOKEN` | notification-service | empty (feature off) | Send SMS on the platform's account — the spend is the damage. |
| `EXPO_ACCESS_TOKEN` | notification-service | empty | Send push to the project's devices. |
| `VISION_TOKEN` | trust-service → the model machine | empty | Ask the model machine (and, on the model side, be answered). The client sends it both as `X-Vision-Token` and as `Authorization: Bearer`. |
| `FACEBOOK_APP_SECRET` | auth-service | empty | Only used for `debug_token` validation; empty means the check is skipped, which in dev means **any Facebook app's token is accepted**. Same for an empty `GOOGLE_CLIENT_ID` / `FACEBOOK_APP_ID` (audience validation off). |
| `GITHUB_PERSONAL_ACCESS_TOKEN` | agent tooling (`.mcp.json`, `opencode.jsonc`) | empty | Repository access for whatever the agent runs as. The application never reads it. |

Two structural points:

- **`JWT_SECRET` is the whole castle.** A symmetric secret shared by eight
  processes, no rotation story and no key id means rotating it invalidates every
  live session *and* (through the fallback) every unsubscribe link in every inbox.
- **Dev defaults are real credentials in this file.** `emptio` / `emptio12345`
  are the MinIO root user, the Meilisearch API key and the Postgres password in
  `docker/infrastructure.yml`. They are fine for a laptop and are the first thing
  that must not ship.

**Rotation is a runbook, not a paragraph here:** `docs/runbooks/secrets.md`.
That file is **listed in `README.md` but not written yet** — `docs/runbooks/`
currently contains only `migrations.md`. Until it exists, the per-secret
consequences above are the reference, `.env.example` documents what each variable
does, and `seed/README.md` covers the seed format.

---

## 5. Rate limits and abuse

### 5.1 The per-IP bucket

`middleware.NewRateLimiter(RATE_LIMIT_PER_MINUTE, RATE_LIMIT_BURST)` — defaults
**600/min, burst 60** — wraps **every** pattern the gateway registers,
public and authenticated alike (`services/api-gateway/internal/router/router.go:25-33`).
A refusal is `429` with `Retry-After: 1` and the stack's error contract:

```json
{"code":"rate_limited","message":"previše zahtjeva — pokušajte ponovno za koju sekundu"}
```

Details that matter:

- **It is a token bucket, per IP, and only at the gateway.** No service rate-limits
  HTTP; a request that reaches `listings` on :8092 directly is not limited at all.
- **The key is `RemoteAddr` with the port stripped**, and there is no
  `X-Forwarded-For` handling anywhere in the repository. Behind a load balancer
  or an ingress, **every user arrives from the same address and shares one
  bucket** — `.env.example` says so and tells you to lower the numbers and limit
  at the edge instead.
- **The bucket map is in memory and never evicted**, per process. It resets on
  every restart and every replica keeps its own, so the effective limit is
  `configured × replicas`.
- **IP addresses are not stored and not logged.** The map key is an IP, the
  bucket is two floats and a timestamp, and the shared request logger records
  method, path and duration — no client IP. Nothing persists an IP anywhere:
  greeting the next request from the same address is the entire purpose.
- The client treats a 429 on `GET`/`HEAD` as "not an answer" and retries up to
  four times with backoff, honouring `Retry-After`. Writes are never retried.

### 5.2 Per-account and per-address limits

All of these are enforced in the service, and all are **counted from the rows
themselves** — there is no separate counter table, so an expired window is a
`WHERE` clause.

| Limit | Value | Where | Counted per |
|---|---|---|---|
| Verification letter | 1/min and 5/day | `auth-service` (`resendPerMinute`, `resendPerDay`) | e-mail address |
| Password reset letter | 3/hour | `auth-service` (`forgotPerHour`) | e-mail address |
| Phone code | 1/min and 5/hour | `auth-service` (`phoneCodePerMinute`, `phoneCodePerHour`) | **number** |
| Phone code guesses | 5 wrong codes burn it; 10-minute life | `auth-service` (`phoneCodeAttempts`, `phoneCodeTTL`) | the code row |
| Live secrets per account | one live code/link per purpose — a new one retires the old | `auth-service` (`CreateToken`) | account + purpose |
| Manual listing take-downs | **5 per 30 days** | `listings` (`removalQuota`, `removalWindow`), surfaced by `GET /api/v1/me/removal-quota` | seller |
| Saved-search alert letters | one letter per search per **5 minutes**; **5 per search per day**; none inside `SEARCH_ALERT_QUIET_HOURS` (22–07, `SEARCH_ALERT_TIMEZONE`, default `Europe/Zagreb`) | `search-service` (`AlertMinInterval`, `AlertDailyCap`) | saved search |
| All alert letters and pushes | `NOTIFICATION_DAILY_CAP`, default **20** per 24 h | `notification-service` (`delivery.go:170-190`) | person × kind × channel; **transactional mail is exempt** — a verification letter has no switch and nobody may turn it off for somebody else |
| Saved listings | **500** per account | `listings` (`maxSavedListings`) | account |

The two limits on the *same* action are deliberately different columns:
`last_checked_at` is what "new" means for a saved search, `last_alerted_at` is the
letter rate. Serving both from one column made a brand-new reminder wait five
minutes before its first look — the exact window somebody sets a reminder to
watch.

### 5.3 What is NOT limited

Beyond the per-IP bucket, none of the following has any per-account or
per-object cap:

- **Publishing listings.** An account may publish without limit.
- **Sending messages.** No throttle on `POST /conversations/{id}/messages` or on
  the WebSocket's `message` frame — the only brake is the gateway bucket, and a
  socket already open is not re-checked per frame.
- **Uploading media.** No count, no byte quota, no per-account cap; the limit is
  what FFmpeg and MinIO will absorb.
- **Creating conversations** (only `UNIQUE (listing_id, buyer_id)` prevents exact
  duplicates), **filing reports** (only `UNIQUE (listing_id, reporter_id)`),
  **saving searches**, **registering devices**, **viewing listings**.
- **Registering accounts.** No captcha, no invitation, no proof of the address
  before the account works — the only gates are the per-IP bucket and the 409 on
  a duplicate address.
- **Search, recommendations, taxonomy reads and media reads** — anything public
  is bounded only by the per-IP bucket, which is itself defeated by a
  distributed client.
- **Login attempts.** Nothing locks an account, and nothing counts failures;
  brute-forcing a password is bounded only by bcrypt's cost and the IP bucket.

The pattern is worth naming: **the limits that exist all protect something that
costs money or reputation** — SMS, mail deliverability, the public board's
integrity — and nothing limits volume of content, because there is no quota model
and no billing.

---

## 6. The GDPR-shaped answers

The platform is **not deployed**: there is no controller, no processor
agreement, no data-processing record beyond `docs/data.md`, no retention schedule
and no supervisory-authority story. What follows is what the code can and cannot
do today, which is the honest starting point for that work.

### Export — **not implemented**

Nothing produces a copy of a person's data. What exists is a set of per-area
reads, every one of them scoped to the caller's own token: `GET /api/v1/auth/me`,
`/me/listings`, `/me/sales`, `/me/saved-listings`, `/me/saved-searches`,
`/me/recent-searches`, `/me/viewed`, `/me/devices`, `/me/notification-prefs`,
`/me/removal-quota`, and `GET /api/v1/conversations`.

What a person **cannot** get today, because no route returns it: the reports they
filed, their `listing_views` rows, the `user_attr_views` / `user_category_views` /
`user_location_views` profile built from their browsing, their rows in
`notification_log`, their `trust` score rows about their own listings, and the
messages in a conversation they are no longer shown. A real export is "every
table in §3 that carries this account id", which no service can currently answer
for another service's database — a per-service export endpoint assembled by the
gateway, or a job, is the shape of the work.

### Deletion — **not implemented**

There is **no `DELETE /api/v1/auth/me`, no "delete account" button, and no
`DELETE FROM users` anywhere in the repository.** A person can take their
listings down (5 per 30 days by hand), unsave, unsubscribe, delete a saved search,
forget a recent search and remove a device token — and that is the whole list.

A deletion cascade is not a one-line feature, because the data is deliberately
spread and some of it belongs to somebody else:

| Service | What must be decided |
|---|---|
| `auth` | `users`, `auth_tokens`, `verified_sales` (as both seller and buyer) |
| `listings` | the listings themselves — and the buyer's `sold_to_user_id`, the counterparties in `listing_reservations`, the reporters' rows, `listing_views`, `saved_listings`, `listing_removals` (the quota ledger is evidence of an abuse control) |
| `messaging` | **a message is the other person's record too.** Deleting it damages the counterparty's history; keeping it keeps the author's data. Pseudonymising the author is the usual answer, and it changes what a thread renders |
| `search` | the whole behavioural profile, including the Redis keys |
| `notification` | `user_contacts` and `notification_log` (a legal record of what was sent), `device_tokens`, `unsubscribe_tokens` |
| `trust` | `seen_listings` and `scores` about their listings — moderation data, which is the strongest argument for pseudonymisation over deletion |
| `media` | the objects in MinIO, including photos referenced by listings that are being kept for a counterparty |
| `listings` (public) | the **public seller card** (`GET /api/v1/sellers/{id}`) becomes a 404, and any client that cached it must not resurrect it |

**The first step is not a delete endpoint — it is an inventory test.** Every
table that carries an account id should be enumerable from the migrations, with a
test that fails when a new one appears without a decision recorded for it. That
is the same anti-drift trick this repository already uses for `cardattrs` and
`listingstate`, and it is the only thing that stops the cascade from being
wrong the first time somebody adds a table. The second step is the decision per
row above (delete, pseudonymise, or keep with a lawful basis), because the
answers differ: a chat message and a delivery-log row are not the same kind of
data.

### Unsubscribe — **implemented, and the only data right that is**

This one works end to end and is worth reading as the model for the others.

A letter carries `List-Unsubscribe: <link>`, where the link is
`{API_BASE_URL}/api/v1/notifications/unsubscribe?token=…`. The token is
`HMAC-SHA256(UNSUBSCRIBE_SECRET, "unsubscribe|userID|kind")` in hex, stored as its
SHA-256 (so a database dump does not yield working links), one per (person, kind),
created on first use. The route is public at both the gateway and the service —
the reader comes from an inbox — and it serves an HTML **page**, not JSON, because
a person clicks it. Following it turns that kind of e-mail off
(`GET` and `POST` both work, so a mail client's one-click POST behaves the same as
a browser click).

Its honest limits:

- It flips a **preference**, not data — nothing is erased.
- It writes exactly one row: `notification_prefs(user_id, kind, **email**) = false`
  (`service/prefs.go:24-36`). **Push and SMS for the same kind keep going**, and
  those switches only exist behind a session (`PUT /api/v1/me/notification-prefs`).
- Transactional mail (verification, password reset, address change, phone code)
  has no switch at all by design and is exempt from the daily cap and the
  preferences lookup alike.
- The token never expires and is not rotated, so an old letter's link works
  forever — which is the intended convenience and also means the link in a
  forwarded letter works for whoever holds it.
- Because `UNSUBSCRIBE_SECRET` falls back to `JWT_SECRET`, an unconfigured
  deployment ties every unsubscribe link in every inbox to the session secret.

---

## 7. Transport and storage

### 7.1 There is no TLS in this repository

Not "TLS is terminated upstream" — there is no TLS code, configuration or
certificate anywhere, and every hop is plaintext:

- **The HTTP servers have no TLS.** `serverutil.Run` builds
  `&http.Server{Addr, Handler, ReadHeaderTimeout: 5s}` and calls
  `ListenAndServe()` — not `ListenAndServeTLS`. No cert, no key, no HSTS, no
  HTTP→HTTPS redirect. Every service, the gateway included, speaks `http`.
- **The gateway proxies to `http://`.** `AUTH_SERVICE_URL`,
  `LISTINGS_SERVICE_URL`, … default to `http://<compose-name>:8080`.
- **Postgres is `sslmode=disable`** — in the code default
  (`internal/go/pkg/config/config.go`) and in every `DATABASE_URL` in
  `docker/services.yml`.
- **Redis, MinIO and Meilisearch are plain.** `redis://redis:6379`, MinIO built
  with `useSSL=false` (`sharedstorage.New(..., false)` in every caller, a
  hard-coded argument, not a setting), `http://meilisearch:7700`.
- **CORS is `Access-Control-Allow-Origin: *`**, set by every service and again by
  the gateway — which strips the upstream's copy first so the header is never
  duplicated (a duplicated `*, *` makes a browser reject the whole response). No
  origin allowlist, and no `Allow-Credentials` (there are no cookies).

So: **in a deployment, TLS termination is an unsolved deployment concern**, and
the `X-Forwarded-For` gap in §5.1 is the same gap seen from the other side — this
stack assumes something in front of it that does not exist yet.

### 7.2 MinIO presigned URLs are host-bound

`storage.Client.PresignedURL` wraps `minio.Client.PresignedGetObject` with a
**24-hour TTL** (`presignTTL` in both `media-service` and `messaging-service`).
The signature covers the **host** as configured — `MINIO_ENDPOINT`, which inside
compose is `minio:9000`. So a presigned URL is valid on the docker network and
**not from a host browser**: `localhost:9000` and `minio:9000` produce different
signatures, and neither works from the other side.

That is why both services hand out URLs *and* stream bytes:

- `media-service` returns presigned URLs in the upload response and on
  `GET /api/v1/media/{id}/meta`, and serves the bytes through
  `GET /api/v1/media/{id}[/{size}]` (public, `Cache-Control: public, max-age=31536000, immutable`).
- `messaging-service` returns a presigned URL from
  `GET /api/v1/conversations/{id}/attachments/{attID}/{size}` and serves the bytes
  from `…/raw` (JWT + participant check, `Cache-Control: private, max-age=86400`).

The operational consequence: **changing `MINIO_ENDPOINT` invalidates every URL
already handed out** (a 24-hour window, so it is a nuisance rather than an
outage), and putting MinIO behind a public hostname changes the signature the
browsers will check. The security consequence: a presigned URL is a **bearer
credential in a URL for 24 hours** — it lands in a browser's history, in a
screenshot, in a `Referer` header if it is ever navigated to, and it cannot be
revoked before it expires.

### 7.3 What is encrypted at rest

**Exactly one thing: the seed files.** `seed/**/*.json.enc` are AES-256-GCM with a
key derived from `SEED_PASSPHRASE` by **PBKDF2-HMAC-SHA256, 600 000 iterations**,
a fresh 16-byte salt per file, a 12-byte nonce and an `emptio-seed-v1` magic
header; the GCM tag is what makes a wrong passphrase an error rather than
garbage. The plaintext `*.json` is gitignored, so **plaintext seed data never
reaches the repository**. That protects the curated taxonomy and catalogues —
an asset — and contains no personal data (§3.8).

**The database is not.** Postgres 16 on a Docker volume, no TDE, no column
encryption, no `pgcrypto` for the columns that hold addresses or numbers. Every
table in §3 is readable by anyone who can read the volume or connect to :5432
with the `emptio` / `emptio` defaults from `.env.example`. The same is true of
MinIO objects (photos, chat attachments) and Redis (recent views, recent
searches, the unread state).

What *is* protected cryptographically, and the reason it matters:

| Data | Protection |
|---|---|
| Passwords | bcrypt, `DefaultCost` |
| Phone codes | bcrypt (a six-digit code is otherwise reversible) |
| `auth_tokens` link tokens, `unsubscribe_tokens` | SHA-256 of the value — the plaintext only ever exists in the letter |
| Tokens in a URL | HMAC-signed, so a token cannot be forged, only stolen |
| Seed files | AES-256-GCM + PBKDF2 |
| Everything else | **nothing** |

Finally, **there are no backups** (`docs/runbooks/migrations.md` says so
explicitly), so there is also nothing encrypted to restore — which is the point
at which encryption at rest stops being theoretical: a `pg_dump` of every
database is step one, and it has to be encrypted wherever it lands, because it
contains every address, number and password hash above.

---

## Where to look next

| Question | Document |
|---|---|
| Who owns which table, and why one database per service? | [docs/data.md](data.md) · [ADR 0001](adr/0001-one-database-per-service.md) |
| Which service may write what, and which flows cross them? | [docs/architecture.md](architecture.md) · [docs/flows/](flows/) |
| What does each endpoint require? | [docs/api/](api/) — the auth level per operation |
| What is logged, and how do I read it? | [docs/observability.md](observability.md) |
| How do letters and the unsubscribe flow work? | [docs/flows/notifications.md](flows/notifications.md) |
| How are schemas changed safely? | [docs/runbooks/migrations.md](runbooks/migrations.md) |
