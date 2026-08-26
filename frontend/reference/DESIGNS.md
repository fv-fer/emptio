# Emptio frontend — design reference (Phase A prototypes)

These static prototypes are the **visual source of truth** for the frontend.
Every screen in code should match its prototype before anything else is polished.

## How to use this folder

- Open any `.html` in a browser to see the target screen.
- Read the source for the exact tokens, radii, type scale, spacing, and interaction states.
- The `:root` token block at the top of each file is the palette contract.

## Palette (verbatim from the prototypes)

| Token | Value | Role |
|---|---|---|
| `--bg` | `oklch(0.982 0.008 245)` | page background, cool paper white |
| `--surface` | `oklch(1 0 0)` | cards, panes |
| `--fg` | `oklch(0.24 0.03 260)` | primary text |
| `--muted` | `oklch(0.50 0.02 255)` | secondary text |
| `--border` | `oklch(0.912 0.01 255)` | hairlines |
| `--accent` | `oklch(0.55 0.16 252)` | cobalt — the **only** action color |
| `--accent-strong` | `oklch(0.47 0.17 253)` | cobalt hover/pressed |
| `--sun` | `oklch(0.88 0.13 95)` | light yellow marks (chips, highlights) |
| `--sun-deep` | `oklch(0.47 0.12 72)` | amber, text-safe on white |
| `--success` / `--danger` | green / red | states only |
| soft mixes | `color-mix(in oklch, …)` | accent-soft, sun-soft, fg-soft, glass-surface |

## Type

- **Display:** Bricolage Grotesque, weight 800 — headlines, prices, big numerals.
  Loaded via Google Fonts link in the prototypes; in Next.js use `next/font/google`
  `Bricolage_Grotesque`, in Expo a fontsource package.
- **Body:** system sans. **Mono:** small labels, counts, meta.

## Layout system

- Radius 12 / 18; frosted glass surfaces (backdrop blur) on nav, panels, filters.
- Max content width ≈ 1120px; 4-col card grid desktop → 2-col tablet → 1-col mobile.
- Under 920px the topnav collapses to a tab bar.

## Screen map

| Prototype | Web route | Implementation | Mobile screen |
|---|---|---|---|
| `home-market.html` | `/` | `apps/web/app/page.tsx` | `apps/mobile/app/index.tsx` |
| `search.html` | `/search` | `apps/web/app/search/page.tsx` | `apps/mobile/app/search.tsx` |
| `listing.html` | `/listing/[id]` | `apps/web/app/listing/[id]/page.tsx` | `apps/mobile/app/listing/[id].tsx` |
| `sell.html` | `/sell` | `apps/web/app/sell/page.tsx` | `apps/mobile/app/sell.tsx` |
| `messages.html` | `/messages` | `apps/web/app/messages/page.tsx` | `apps/mobile/app/chats.tsx` |
| `account.html` | `/account` | `apps/web/app/account/page.tsx` | `apps/mobile/app/account.tsx` |
| `auth.html` | `/auth` | `apps/web/app/auth/page.tsx` | not built yet |
| `mobile-app.html` | concept only | — | all four native frames |

## Non-negotiables

1. **Topnav is one component, identical on every page:** `emptio.` logo (→ `/`) ·
   search pill · Messages · Sell button · avatar. No per-page variants.
2. **One action color (cobalt).** Amber/yellow marks states only: chips, badges,
   unread counts, highlighter marks. Never buttons, never links.
3. **Sell wizard = 5 steps:** Basics (title + photos) → Category (3-level tree) →
   Details (per-category attributes + description) → Location (city→neighbourhood,
   price, negotiable, condition) → Review (the real listing card). Continue is
   gated with a visible reason until the step validates.
4. **Mobile home = recommended-only, two-column grid** (the first native frame).
5. **Honest empty states; zero em-dashes** in UI copy (R7 purge — keep it clean).

## Known gaps between prototype and code (check these first)

- **Fonts:** if the app falls back to a generic serif/sans, Bricolage Grotesque
  is not loaded. Wire `next/font/google` (web) / fontsource (Expo).
- **Colors in React Native:** RN cannot resolve `oklch(color-mix())`; mobile
  tokens ship hex fallbacks in `packages/tokens/css`. Keep them in sync with the
  prototypes manually when the palette changes.
- **Glass:** RN needs `expo-blur` to reproduce the frosted panels.
- **Photo placeholders:** prototypes use neutral tiles; real uploads arrive via
  `POST /media` (thumb/web/hd variants).
- **Full decision log, backend route mapping, and open items:** see
  `emptio-marketplace-plan.md` at `frontend/reference/`.
