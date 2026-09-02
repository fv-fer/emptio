# emptio — Phase B frontend monorepo

Real product clients consuming the Go backend through `api-gateway :8080` (`/api/v1`).
Design language comes from the approved prototype (plan §9): one cobalt accent,
sun highlighter marks, Bricolage Grotesque / Inter / JetBrains Mono, neutral photo slots.

## Layout

```
packages/
  tokens   @emptio/tokens — OKLch tokens + Tailwind preset (shared by web & mobile)
  api      @emptio/api    — typed GatewayClient for every /api/v1 route
apps/
  web      @emptio/web    — Next.js App Router + Tailwind v4
  mobile   @emptio/mobile — Expo + expo-router + NativeWind v4
```

## Run

```bash
# backend already serving on :8080
pnpm install
pnpm dev:web        # http://localhost:3000
pnpm dev:mobile     # Expo dev server
```

## Environment

| Var | Where | Default |
|---|---|---|
| `GATEWAY_URL` | web (server components) | `http://localhost:8080` |
| `NEXT_PUBLIC_GATEWAY_URL` | web (client components) | `http://localhost:8080` |
| `EXPO_PUBLIC_GATEWAY_URL` | mobile | `http://localhost:8080` |

Android emulators must use `http://10.0.2.2:8080`.

## Wired vs intentionally open

Wired: auth (login/register/oauth/me), categories + attribute schemas, location
cascade, listings CRUD + status, reports, views, trust suggest, search with cursor,
recommendations pool, viewed history, media upload + variants, conversations +
messages, WebSocket thread updates (`GET /api/v1/ws?token=`).

Open (tracked in plan doc): push notifications, secure token storage on mobile,
seller_id filter for “My ads” (blocked upstream), image-picker UX polish.

## Design reference

The visual source of truth lives in
[`reference/designs/`](reference/designs/) (open the `.html` files in a
browser). Read `reference/DESIGNS.md` first; `reference/emptio-marketplace-plan.md`
holds the full decision log.
