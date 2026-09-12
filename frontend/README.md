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
| `NEXT_PUBLIC_MAP_STYLE_URL` | web (build-time) | self-hosted Martin, `http://localhost:3005/style/bright` |
| `EXPO_PUBLIC_MAP_STYLE_URL` | mobile (build-time) | the Metro host + `:3005` (see below) |

Android emulators must use `http://10.0.2.2:8080`.

## Maps

Both clients render the same **self-hosted** style: Martin (`maps-tiles`
container, host port `:3005`) serves the "bright" style, its vector tiles,
glyphs and sprites, built from OSM data with `make maps-build` — see
[`../maps/README.md`](../maps/README.md) and `docs/plans/` (`maps-selfhost.md`,
`maps-mobile-parity.md`). `make up` / `make setup` start that container with
the rest of the stack; if it is not serving, both maps render blank — check
<http://localhost:3005/catalog> first.

- **Web** — `NEXT_PUBLIC_MAP_STYLE_URL` overrides at build time; one build arg
  swaps in the OpenFreeMap CDN fallback (`https://tiles.openfreemap.org/styles/bright`).
- **Mobile** — the style URL defaults to the Metro dev-server host with
  Martin's port (`lib/map/config.ts`), so a simulator, an emulator and a
  physical device all reach the same tiles without configuration. The style
  document is generated for `http://localhost:3005`, which is meaningless on a
  phone, so `lib/map/style-url.ts` rewrites those loopback origins to the host
  the document was actually fetched from. Set `EXPO_PUBLIC_MAP_STYLE_URL` for
  production (a public HTTPS URL).
- **Mobile needs a dev client**, not Expo Go: MapLibre is a native module.
  `npx expo prebuild` (the `@maplibre/maplibre-react-native` plugin in
  `app.json`) then `pnpm --filter @emptio/mobile ios` / `android`. No Google
  Maps API key is involved — the tiles come from our own Martin.
- **Check the JS bundle before blaming the device**: `pnpm --filter
  @emptio/mobile exec expo export --platform android` bundles without a native
  toolchain, and it is the only check that exercises Metro (module resolution,
  the Tailwind/NativeWind config, asset densities). It caught four configuration
  gaps and one asset bug that `tsc` and the device build cannot see — see
  `docs/plans/listing-pins.md`, "P1.5b / P2-mobile".
- **Pin glyphs** are shared: `@emptio/geo` owns the SVG, the web rasterizes it
  at runtime, and `pnpm --filter @emptio/mobile pins:build` regenerates the
  native PNGs **at both densities** (`apps/mobile/assets/pins/README.md`) —
  Metro resolves the base name and picks the `@2x` sibling, so requiring
  `pin@2x.png` directly does not bundle.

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
