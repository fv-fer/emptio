# API documentation

One OpenAPI 3.1 file per service, describing exactly what the gateway serves:

| File | Service | What it covers |
|---|---|---|
| `listings.yaml` | listings | listings and their lifecycle, taxonomy, catalogues, saves, holds, sales |
| `auth.yaml` | auth-service | registration, sign-in, sessions, e-mail and phone verification, the public seller card |
| `search.yaml` | search-service | search and its filters, similar listings, recommendations, saved and recent searches |
| `messaging.yaml` | messaging-service | conversations, messages, attachments, the WebSocket |
| `notification.yaml` | notification-service | devices, preferences, one-click unsubscribe |
| `trust.yaml` | trust-service | fraud scores, live category suggestion |
| `media.yaml` | media-service | uploads and the image/video variants |

## How these stay true

`services/api-gateway/tests/router/openapi_test.go` parses the gateway's
registered patterns out of `internal/router/router.go` and compares them with the
paths and methods in these files, **in both directions**:

- a route the gateway serves and no spec describes fails the build — that is how
  clients end up reverse-engineering;
- a path a spec describes and the gateway does not serve fails the build too, so
  a removed route cannot keep looking alive in the docs.

Two conventions make the comparison exact:

- **Paths and parameter names are the Go mux patterns, character for character**:
  `{id}`, `{listingId}`, `{attID}`, `{rid}`. Renaming a parameter here without
  renaming it in the router is a failing test, which is the point — a client
  generated from this file has to call the real URL.
- **`/api/v1/auth/` and `/api/v1/media/` are prefixes**, not paths. The gateway
  registers them as catch-alls (auth-service gates its own routes; media serves
  bytes beneath the prefix), so the specs list the concrete paths underneath and
  the test treats them as covered.

## What is documented where

Each operation carries its **auth level** (`public`, optional token, bearer token,
bearer token + admin) and the statuses it can actually answer. Errors are always
`{"code","message"}`; `code` is the stable identifier a client branches on
(`not_found`, `listing_reserved`, `email_unverified`, …) and `message` is the
service's own sentence, which is safe to show to a person.

The reasoning behind a response — why a state is derived, why a hold freezes a
chat, why an expired ad disappears with every worker down — lives in
`docs/flows/` and `docs/adr/`, not in these files. A spec says what comes back;
the flows say why.

## Running them

There is no hosted documentation site on purpose (a site is a deployment to
maintain, and GitHub renders Markdown and Mermaid already). To browse a spec
locally, any OpenAPI viewer works — for example:

```bash
npx @redocly/cli preview-docs docs/api/listings.yaml
```

## Changing the API

`/api/v1` is additive-only: a new endpoint, a new optional request field, a new
response field. A breaking change means `/api/v2`, served side by side — see the
versioning rules at the bottom of `CHANGELOG.md`.
