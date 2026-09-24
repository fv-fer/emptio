# Runbook — secrets and rotation

What secrets this platform has, where each one lives, who reads it, and how to
replace it without restarting everything. The schema half of the same kind of
question is [migrations.md](migrations.md); the service map is
[docs/architecture.md](../architecture.md).

There is no secret manager. The store is a gitignored `.env` file next to the
compose files, plus a few literals inside `docker/infrastructure.yml` and
`docker/services.yml`, plus `seed/*.json.enc` for the seed data. That shape
decides most of what follows.

## The one rule about `.env`

`.env` is gitignored (`.gitignore`, first entry) and untracked; `.env.example`
is committed and documents every variable with its dev default:

```bash
git check-ignore -v .env      # .gitignore:2:.env
git ls-files .env.example     # tracked
```

Two consequences that surprise people:

- **A missing variable is not an error, it is a dev value.**
  `internal/go/pkg/config/config.go` carries the same defaults in code
  (`JWT_SECRET` → `dev-secret-change-me`, `MEILI_API_KEY` → `emptio`,
  `MINIO_ACCESS_KEY`/`MINIO_SECRET_KEY` → `emptio` / `emptio12345`), and compose
  interpolates `${VAR:-default}`. Only `SEED_PASSPHRASE` is required —
  `docker/services.yml` writes `${SEED_PASSPHRASE:?add SEED_PASSPHRASE to .env}`,
  so the seed one-shots refuse to start without it.
- **Compose substitutes `.env` at container creation.** After changing a value,
  `docker compose restart` keeps the old environment. Use
  `docker compose up -d --force-recreate <service>`; a value that is a *build
  arg* (the `NEXT_PUBLIC_*` pair) needs `docker compose build frontend` as well.

## The inventory

| Secret | Where it lives | Who reads it | Rotating it costs |
|---|---|---|---|
| `JWT_SECRET` | `.env` → 7 compose services | auth-service signs; api-gateway, listings, messaging, media, trust, notification verify. **Not search-service** — see below | every session everywhere, at once |
| `UNSUBSCRIBE_SECRET` | `.env` → notification-service | notification-service, at link generation only | nothing already sent (contra the comments) |
| `PG_PASSWORD` | `.env`, and `POSTGRES_PASSWORD` on first volume init | postgres, all 7 database-owning services, the `migrate` one-shot, host-side `make test-repo` | an `ALTER ROLE` plus a recreate of everything holding a connection |
| `SEED_PASSPHRASE` | `.env` | `seed-taxonomy`, `seed-vehicles`, `bin/seed-crypt` (no runtime service reads it) | re-encrypting all of `seed/` and a commit |
| `MEILI_API_KEY` | documented in `.env.example`, but compose hardcodes `emptio` | search-service, the `verify-search` one-shot | editing two compose files, not `.env` |
| MinIO credentials | literals in `docker/infrastructure.yml` and `docker/services.yml` | media-service, messaging-service, trust-service | editing compose, recreating minio and three services |
| `SMS_TOKEN` | `.env` → notification-service | notification-service (`Authorization: Bearer` on `POST {SMS_URL}`) | recreating one service |
| `VISION_TOKEN` | `.env` → trust-service, and `--token` on the model machine | trust-service, and `vision/server.py` | both ends in the same change |
| `GOOGLE_CLIENT_ID`, `FACEBOOK_APP_ID`, `FACEBOOK_APP_SECRET` | `.env` → auth-service | auth-service (OAuth audience validation) | recreating auth-service, plus the provider console |
| `NEXT_PUBLIC_GOOGLE_CLIENT_ID`, `NEXT_PUBLIC_FACEBOOK_APP_ID` | frontend **build args** | the browser | a frontend rebuild |
| `MAIL_USER`, `MAIL_PASSWORD` | `.env` → notification-service | notification-service | recreating one service |
| `EXPO_ACCESS_TOKEN` | `.env` → notification-service | notification-service (Expo push) | recreating one service |
| `GITHUB_PERSONAL_ACCESS_TOKEN` | your shell, never a file in the repo | the agent MCP configs only | nothing to redeploy |

## The general procedure

1. Change the value in `.env` (or in the compose file, for the literals below).
2. Recreate the readers — and only the readers:
   ```bash
   docker compose up -d --force-recreate notification-service
   ```
3. Confirm the service came up at all (`docker compose ps`, then
   `docker compose logs --tail=20 <service>`), and then exercise the path the
   secret protects rather than trusting the absence of errors: a search for
   `MEILI_API_KEY`, a letter for the SMTP credentials, and for `VISION_TOKEN`
   a `POST /api/v1/trust/suggest` with a `media_id`, whose `source` field must
   come back `vision` (a `heuristic` answer means the model call did not happen).
4. Rotate the provider side too. `.env` is the platform's half of a shared
   credential; a leaked SMTP password, SMS token or PAT stays valid at the
   provider until it is replaced there.

## `JWT_SECRET` — and what invalidating sessions costs

Read by seven services: auth-service signs access and refresh tokens with it;
the gateway and the other five verify them. It defaults to
`dev-secret-change-me`, so a deployment that forgets to set it is signing tokens
anyone can forge.

**Rotating it signs everybody out, immediately and completely.** Access tokens
live 15 minutes and refresh tokens 7 days and **both are signed with the same
secret** (`AccessTTL` / `RefreshTTL` in `internal/go/pkg/auth/auth.go`), so there
is no grace window and no way to rotate one of the two: every access token is
rejected at once, and the client's `refreshOnce` exchange fails as well, so the
person is returned to the sign-in screen rather than being transparently renewed.
Budget for it (a maintenance window, or a support answer ready) — this is not a
routine rotation.

**If you only need sessions to end, there is a cheaper instrument.** Bump the
account's token version in the `auth` database:

```bash
docker compose exec -T postgres psql -U emptio -d auth -c \
  "UPDATE users SET token_version = token_version + 1 WHERE id = '<user id>';"
```

The `ver` claim in every token is compared against `users.token_version` on the
**refresh** path, so this retires refreshes; live access tokens keep working for
up to their remaining 15 minutes because no service calls auth-service on a write
path to check it. That is exactly what a password reset does. It is per-account,
so it is the right tool for one compromised account and the wrong tool for
"somebody read the secret".

**`search-service` does not receive `JWT_SECRET`.** `docker/services.yml` passes
it to seven services and not to search-service, which re-validates tokens itself
for `/api/v1/me/saved-searches*`, `/api/v1/me/recent-searches*` and
`/api/v1/me/viewed` and uses optional auth for `/api/v1/recommendations`. With no
variable set it falls back to the **code default**, so the moment a real
`JWT_SECRET` is set, search-service starts rejecting genuine tokens on those
routes and silently treats every caller as anonymous on recommendations. Nothing
logs it — `OptionalAuthMiddleware` passes an unauthenticated request straight
through. Add `JWT_SECRET` to search-service's environment in
`docker/services.yml` in the same change that first sets a real value:

```bash
docker inspect emptio-search-service-1 --format '{{range .Config.Env}}{{println .}}{{end}}' | grep -c JWT_SECRET   # 0 today
```

**Set `UNSUBSCRIBE_SECRET` explicitly before rotating `JWT_SECRET`.**
notification-service falls back to `JWT_SECRET` with a warning
(`services/notification-service/cmd/main.go`), so an empty
`UNSUBSCRIBE_SECRET` silently ties the letters' opt-out links to the session
secret and makes every future rotation a two-way change.

## `PG_PASSWORD` — only on the first volume init

`POSTGRES_PASSWORD: ${PG_PASSWORD:-emptio}` in `docker/infrastructure.yml` is
read by the postgres image's entrypoint **only when the data directory is
empty**. The password is then written into the cluster, and nothing re-reads the
environment afterwards. So changing `.env` on an initialised volume changes what
the *services* send and not what Postgres accepts, and the result is
`password authentication failed for user "emptio"` in every service log at once.
This is what `.env.example` means by "change it there first, then here, or
host-side tools are rejected (TCP auth)".

Change the role inside Postgres, then the environment, then reconnect:

```bash
docker compose exec -T postgres psql -U emptio -d postgres -c "ALTER ROLE emptio WITH PASSWORD '<new>';"
# edit PG_PASSWORD in .env
docker compose up -d --force-recreate postgres auth-service listings search-service \
  media-service messaging-service trust-service notification-service
make migrate                       # the one-shot reads DATABASE_BASE_URL, built from PG_PASSWORD
```

Notes:

- The role is literally `emptio` (the same string as `POSTGRES_USER`), and the
  DSNs are built as `postgres://emptio:${PG_PASSWORD:-emptio}@postgres:5432/<db>`
  per service — 7 databases: `auth`, `listings`, `media`, `messaging`,
  `search`, `trust`, `notifications`.
- Host-side tools read the same `.env`: `make test-repo` builds each suite's
  `TEST_DATABASE_URL` from `PG_USER` / `PG_PASSWORD` / `PG_HOST` / `PG_PORT`. A
  host tool left on the old password fails while the containers are fine, which
  looks like a code problem and is not.
- In development the shortcut is a rebuild of the volume: `make clean` then
  `make up` re-initialises Postgres with the new password, and `make db-reset`
  does the same plus the seeds. That destroys the data, so it is a development
  answer only.

## `SEED_PASSPHRASE` — it decrypts files, not a service

It is read by three things and no others: `seed-taxonomy`, `seed-vehicles` and
`bin/seed-crypt` (the binary behind `make seed-encrypt` / `make seed-decrypt`).
Nothing at runtime touches it, so losing or rotating it does not take the
platform down — it makes `seed/*.json.enc` unreadable, which means a fresh
database cannot be seeded.

The ciphertext format is `internal/go/pkg/seedencrypt`: the magic
`emptio-seed-v1\n`, then a per-file salt and nonce, then AES-256-GCM, keyed from
the passphrase with PBKDF2-HMAC-SHA256 at 600 000 iterations. Only `*.enc` is
committed (`seed/**/*.json` is gitignored), so **a rotation is a commit**:

```bash
make seed-decrypt        # old passphrase in .env -> plaintext *.json next to each *.enc
# edit SEED_PASSPHRASE in .env
make seed-encrypt        # new ciphertext
git diff --stat seed/ && git add seed/ && git commit
make seed-taxonomy && make seed-vehicles    # reload with the new passphrase
```

Two traps:

- **`make seed-decrypt` writes plaintext files that git will not warn you
  about.** They match `seed/**/*.json` in `.gitignore`, so `git status` stays
  clean and the plaintext seed data sits on disk. Remove them when you are done:
  `git clean -Xdn seed/` shows exactly what would go, `git clean -Xf seed/`
  removes it.
- **There is no key id in the format.** Every file carries one passphrase's salt,
  not a version, so a half-rotated `seed/` fails on whichever files are still
  sealed with the old one and says nothing about which those are. Do the decrypt
  and the encrypt as one pass, and check `git diff --stat seed/` covers all of
  `seed/` before committing.

## `MEILI_API_KEY` and the MinIO credentials — the ones `.env` does not control

These are the two secrets where `.env.example` is misleading, and the honest
statement is that setting them in `.env` does nothing today.

**Meilisearch.** `MEILI_API_KEY` is documented in `.env.example` and read by
`internal/go/pkg/config/config.go`, but `docker/services.yml` hardcodes
`MEILI_API_KEY: emptio` for both search-service and the `verify-search` one-shot,
and `docker/infrastructure.yml` sets `MEILI_MASTER_KEY: emptio`. Compose's
explicit value wins over the `.env` interpolation, so a rotation means editing
all three places and then:

```bash
docker compose up -d --force-recreate meilisearch search-service
```

The one-shot tools default to `emptio` in code as well
(`services/listings/scripts/verify-search/main.go`), so a rotated key also needs
those defaults revisited, or the check reports a 401 rather than drift.

**MinIO.** `MINIO_ROOT_USER` / `MINIO_ROOT_PASSWORD` are literals in
`docker/infrastructure.yml`, and the three services that talk to MinIO —
media-service, messaging-service and trust-service — get literal
`MINIO_ACCESS_KEY` / `MINIO_SECRET_KEY` in `docker/services.yml`. The rotation is
an edit to both compose files plus a recreate of `minio` and the three services
together; the objects themselves live in the `minio-data` volume and are not part
of the change.

Rotate the service half without the server half and uploads start failing with
403 while the MinIO console still works — the signature is the failure, not the
connectivity. Do it in one pass. Unlike `POSTGRES_PASSWORD`, nothing here is
written into a data directory by this repository, so rehearse it once on a
scratch stack (`make clean` available) rather than assuming the server re-reads
its root credentials the way you expect.

## `SMS_TOKEN`

Read by notification-service only (`SMS_TOKEN`), and sent as
`Authorization: Bearer …` on `POST {SMS_URL}` with `{"to","from","body"}` —
one HTTP contract, not a vendor SDK, so a rotated token is just a new value for
the same header. Change `.env`, then
`docker compose up -d --force-recreate notification-service`. Nothing that has
already been accepted by the gateway is affected.

Remember that `SMS_URL` empty is a **permanent "not configured"**, not a retry:
the `sms` channel refuses loudly and the delivery log says so. A **wrong token is
permanent too** — the channel classifies 4xx as final except 408 and 429, because
a rejected sender ID or a bad credential is the same answer every time, so a
401/403 produces exactly one attempt and a `failed` row reading `sms: gateway
answered 401: ...`, with nothing sent to the DLQ. Both are single-attempt
failures, distinguishable only by the `error` text, and neither is a retry
problem: read `notification_log.error` before looking anywhere else.

## `VISION_TOKEN` — the model machine's shared secret

trust-service sends `Authorization: Bearer <token>` when `VISION_TOKEN` is set
and sends **no Authorization header at all when it is empty**
(`services/trust-service/internal/vision/vision.go`). That is fine on a trusted
LAN and wrong anywhere else, so a deployment with the model reachable from
outside must set it.

The model side is `vision/server.py`, whose `--token` requires the header on
`POST /v1/suggest-category`. It accepts either spelling — `X-Vision-Token` (what
its own `ask.py` sends) or `Authorization: Bearer` (what the Go client and every
HTTP library send), so a mismatch between the two spellings is not the failure
mode to expect any more; a **mismatched value** is. Rotate both ends in one
change: `VISION_TOKEN` in `.env` plus `--token` on the model machine.

The trap in the metrics: `GET /healthz` on the model server is **not**
token-gated, so `trust_vision_up` stays 1 with a wrong token. A half rotation
therefore shows up as `trust_vision_calls_total{outcome="error"}` climbing while
`trust_vision_up` looks healthy — and, to the seller, as a slightly worse
category suggestion, because a 401 and an unreachable GPU are the same thing to
the platform. `trust_vision_configured` distinguishes "the feature is off" from
"the model machine is down"; neither says "the token is wrong".

## OAuth client secrets

auth-service reads `GOOGLE_CLIENT_ID`, `FACEBOOK_APP_ID` and
`FACEBOOK_APP_SECRET`, and uses them for **audience validation only** —
rejecting provider tokens minted for somebody else's app. All three empty is the
development mode (`services/auth-service/internal/oauth/oauth.go` checks the
audience only when the config value is non-empty), and that is worth stating
plainly: **leaving them empty in production means accepting a Google or Facebook
token issued to any app.**

- `GOOGLE_CLIENT_ID` and `FACEBOOK_APP_ID` are identifiers, not secrets.
  `FACEBOOK_APP_SECRET` is a real one: it is sent to Facebook as
  `app_id|app_secret` on the `debug_token` call that validates a sign-in.
- Rotation: change `.env`, `docker compose up -d --force-recreate auth-service`,
  and update the value in the provider's console. A Facebook app secret can be
  rolled at Facebook, which is the step people forget — until they do, the old
  secret still works.

The browser half is a different mechanism and a different failure:

- `NEXT_PUBLIC_GOOGLE_CLIENT_ID` and `NEXT_PUBLIC_FACEBOOK_APP_ID` are **build
  args** of the frontend image (`docker/services.yml`, `args:` under
  `frontend`). Changing them needs `docker compose build frontend` (or plain
  `make up`, which builds) and a recreate; `--force-recreate` alone keeps the old
  value baked into the bundle.
- They are public by construction — `NEXT_PUBLIC_` puts them in the JavaScript
  the browser downloads. Anyone can read them out of the bundle, so nothing that
  must stay secret belongs behind that prefix. Empty means the sign-in buttons
  render disabled and say why, which is the correct look for a deployment with no
  provider.

## SMTP credentials

`MAIL_USER` and `MAIL_PASSWORD` are read through `config.go` by
notification-service, which is the only service that speaks SMTP. Development
uses Mailpit with no credentials (`MAIL_HOST=mailpit`, `MAIL_PORT=1025`, inbox at
http://localhost:8025); production points `MAIL_HOST` at a provider and sets
`MAIL_TLS` to `starttls` (587) or `tls` (465).

```bash
# edit MAIL_USER / MAIL_PASSWORD in .env
docker compose up -d --force-recreate notification-service
```

Verify with a real letter and then with the log, not with the absence of errors:
a `5yz` SMTP reply is permanent and stops immediately, a `4yz` reply is
transient and is retried before the message goes to
`notification-service-dlq`. `MAIL_HOST` empty is the third outcome — "not
configured", refused loudly rather than silently dropped — and it is a
configuration gap, not a credential problem. See
[incidents.md](incidents.md) §6 for reading `notification_log`.

## `GITHUB_PERSONAL_ACCESS_TOKEN` — agent tooling only

The platform never reads it. It reaches the `github` MCP server as an
environment substitution, never as a value in a file: `.mcp.json`
(`${GITHUB_PERSONAL_ACCESS_TOKEN}`) and `.cursor/mcp.json`
(`${env:GITHUB_PERSONAL_ACCESS_TOKEN}`) are committed and contain the variable
name only; `opencode.jsonc` uses OpenCode's `{env:…}` spelling. The only other
mention in the repository is the documented name in `.env.example`.

Export it in your shell profile (or with direnv) and keep it out of the repo. If
it leaks, revoke the PAT on GitHub first — that is the only place it can actually
be stopped — and nothing needs redeploying, because no container ever saw it.

## If a secret leaked

The order matters, and the part people get wrong is believing that rotating a
signing key un-sends the letters that were already sent. It does not. Work
through all four:

1. **Rotate the credential itself** at the provider or in the store where it is
   real, then recreate its readers. A signing secret is not "revoked" anywhere
   except by changing it.
2. **Retire the links that are already in inboxes.** Verification, password-reset
   and change-email tokens live in `auth_tokens` as SHA-256 hashes
   (`token_hash`) and stay valid until used or expired. Mark them used, which is
   exactly what "send me another link" does to the previous one:
   ```bash
   docker compose exec -T postgres psql -U emptio -d auth -c \
     "UPDATE auth_tokens SET used_at = NOW() WHERE used_at IS NULL;"
   ```
   For one account, add `AND user_id = '<id>'`; for one purpose,
   `AND purpose = 'reset_password'`.
3. **Retire the live sessions.** Rotating `JWT_SECRET` does this immediately and
   for everybody (see above); the targeted version is
   `UPDATE users SET token_version = token_version + 1;` in the `auth` database,
   which ends refreshes for those accounts.
4. **Kill the unsubscribe links, if they matter.** They are HMACs of
   `UNSUBSCRIBE_SECRET` (falling back to `JWT_SECRET`) resolved by a lookup of
   the token's SHA-256 in `unsubscribe_tokens`:
   ```bash
   docker compose exec -T postgres psql -U emptio -d notifications -c "DELETE FROM unsubscribe_tokens;"
   ```
   After that every opt-out link in an old letter renders the "expired" page.
   **Rotating `UNSUBSCRIBE_SECRET` alone does not do this**, even though
   `.env.example`, the comment in
   `services/notification-service/internal/service/delivery.go` and the README
   all say it invalidates the links already in inboxes: `Service.Unsubscribe`
   hashes the presented token and looks it up, and the secret is used only at
   generation, so an old link keeps working until its row is gone. Rotate the
   secret *and* delete the rows.

Then check what was actually sent while the secret was exposed: `notification_log`
in the `notifications` database records `channel`, `template`, `to_addr`,
`status`, `created_at` — `to_addr` is stored as sent, deliberately, because the
log is a record of what happened and not a directory. Push tokens are the fourth
artefact: `DELETE FROM device_tokens WHERE user_id = '<id>';` stops a leaked Expo
token for one person.

Finally, treat anything bearer-shaped as compromised until rotated at the
source. A signed link can be invalidated by the platform (steps 2–4); an SMTP
password, an SMS gateway token or a PAT cannot.

## What is not here yet

- **No secret manager.** `.env` on disk is the store. There is no Vault, no SOPS
  or age, no KMS, and nothing encrypts `.env` at rest.
- **No rotation schedule, no expiry tracking.** Nothing warns that a value is old
  or has been in place since the repository was created.
- **No audit trail.** Secrets are environment variables, visible to anybody who
  can read `.env` or run `docker inspect` on a container — which on this stack is
  anybody with docker access.
- **No per-environment separation.** One `.env` drives the whole compose stack
  and the dev defaults are compiled into the services, so a deployment that
  forgets a variable does not fail loudly; it runs on a development value. The
  `search-service` / `JWT_SECRET` gap above is that failure happening quietly.
- **No rotation rehearsal.** None of the procedures in this file has been run
  against a deployed environment, because there is no deployed environment yet.
  Run them once on a scratch stack before you need them.
