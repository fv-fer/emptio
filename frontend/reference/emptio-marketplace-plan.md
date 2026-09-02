# Emptio Marketplace — Website & Mobile App Plan

**Status:** Phase A shipped — eight-screen clickable prototype (`index.html` launcher → `home-market / search / listing / sell / messages / account / auth`, plus `mobile-app.html` native app concept). **R2 executed:** the market/marker look (glassy cobalt, Bricolage Grotesque, one sun-highlighter mark) now runs across every page from `home-market.html` as the main homepage; old Sora/frost `home.html` retired after the link sweep; hero search button flattened to one quiet pill; photos neutral, yellow promoted to standing secondary accent (`--sun-deep`). App home frame is recommended-only in a two-column grid. **R3 executed (+ R3.1 restructure):** `sell.html` is a five-step wizard — Basics = title + photo management, then category tree, details (attributes with description last), location & price, and review as a real listing card; the native app concept gained frame D synced to that flow. Phase B scaffolded (see §13).
**Source of truth:** backend routes in `/home/vrby/Desktop/emptio` (7 Go microservices behind `api-gateway :8080`, everything under `/api/v1`)

## 1. Intent

Build the customer-facing layer for an existing classifieds marketplace backend: a responsive **web app** and a native-feeling **mobile app** (iOS + Android). Every page in this plan is derived from a real gateway route — no invented endpoints. The product model is **contact-to-buy classifieds** (Gumtree/Avito style): buyers browse, message sellers, sellers manage listings. Payments are deliberately deferred in the backend, so there is **no checkout UI in v1** — the primary conversion action everywhere is *“Contact seller”* → chat.

## 2. What the backend gives us today

| Domain | Endpoints (via gateway) | Auth | Notes |
|---|---|---|---|
| Auth | `POST /auth/register` · `POST /auth/login` · `POST /auth/oauth` · `POST /auth/refresh` · `GET /auth/me` | public / JWT | Google + Facebook OAuth; access + refresh tokens |
| Listings | `GET /listings` · `GET /listings/{id}` | public reads | List filters: `location_id`, `category_id` only |
| Listings writes | `POST /listings` · `PATCH /listings/{id}` · `PATCH /listings/{id}/status` · `POST /listings/{id}/reports` · `POST /listings/{id}/view` | JWT | Status machine: `active → sold → archived` |
| Search | `GET /search` | public | `q`, `category_id(s)`, `location_id(s)`, `price_min/max`, `condition`, `lat/lon/radius_km`, cursor pagination → `{items, next_cursor, pool}` (Meilisearch) |
| Personal feed | `GET /recommendations` · `GET /me/viewed` | JWT | Recommendation pool + viewed history |
| Taxonomy | `GET /categories` · `GET /categories/{id}/attributes` · `GET /locations` · `GET /locations/{id}/children` | public | Category tree + per-category attribute schema; city → neighbourhood hierarchy |
| Media | `POST /media` (multipart) · `GET /media/{id}` | JWT | Returns `{media:{id,status}, urls:{thumb,web,hd}}`; FFmpeg makes WebP variants + 720p/30s MP4 for video |
| Messaging | `POST/GET /conversations` (`{listing_id, seller_id}`) · `POST/GET /conversations/{id}/messages` (`{text, attachment_id}`) · attachments upload/serve · `GET /ws?token=` | JWT | REST + WebSocket, Redis fanout |
| Trust | `GET /trust/listings/{id}` (**admin only**) · `POST /trust/suggest` (any user) | JWT/admin | Fraud score for moderators; live category suggestion used inside the create flow |

**Entity shapes (from Avro schemas):**
- `Listing`: id, seller_id, title, description, **price_cents**, condition (default `used`), category_id, location_id, lat?, lon?, attributes (JSON), image_urls[], status `active|sold|archived`
- `User`: id, email, name, account_type (`person`, …)
- `Message`: id, conversation_id, sender_id, text, created_at, attachment? {id, type, keys, content_type}

> **Backend gap #1:** there is **no “my listings” endpoint** (no `seller_id=me` filter on `GET /listings`, no `GET /me/listings`). The seller dashboard (“My ads” with mark-sold/archive) cannot be built without it. Smallest fix: accept a JWT-aware `seller_id=me` param on `GET /listings`. Everything else ships without backend changes.

## 3. Tech stack recommendation

Your instincts are right — I'd keep all three choices, refined as follows:

| Layer | Choice | Why |
|---|---|---|
| Web framework | **Next.js (App Router) + TypeScript** ✅ keep | Listing/search pages need SEO (SSR + metadata + sitemaps); React Server Components fetch the gateway server-side so tokens never touch localStorage; `next/image` serves the pre-generated thumb/web/hd WebP variants cheaply. Alternatives (Remix, Astro+islands) don't beat it here. |
| Styling | **Tailwind CSS v4** ✅ keep | One `@theme` block holds the design tokens below; web and mobile share the same token names. |
| Mobile | **React Native + Expo (expo-router) + NativeWind v4** | True native app from one TypeScript codebase; NativeWind speaks Tailwind syntax so the visual contract carries over; Expo gives OTA updates and painless builds. Alternatives: Capacitor wrap (feels less native), Flutter (breaks your TS requirement). |
| Monorepo | pnpm workspaces: `apps/web` · `apps/mobile` · `packages/api-client` · `packages/ui-tokens` | `api-client` = typed fetch/WS client + zod schemas mirroring the gateway DTOs, consumed by both apps. Tokens package exports colors/type scales to both Tailwind and NativeWind configs. |

**Session strategy:** web keeps the refresh token in an httpOnly cookie set by a thin Next.js route-handler BFF; access token lives in memory. Mobile stores refresh in `expo-secure-store`. WebSocket connects with `?token=<access>` per the messaging service contract, with reconnect/backoff.

## 4. Visual direction

Keep blue — it's the right instinct for a marketplace (trust + transaction). I'd sharpen it from generic blue to a **cobalt “signal blue”**, and let typography/density do the differentiating instead of hue:

```css
/* packages/ui-tokens — consumed by Tailwind @theme and NativeWind */
--bg:        oklch(0.985 0.004 250);  /* near-white, cool */
--surface:   oklch(1 0 0);            /* cards */
--fg:        oklch(0.24 0.03 260);    /* deep navy ink */
--muted:     oklch(0.52 0.02 255);
--border:    oklch(0.91 0.01 255);
--accent:    oklch(0.55 0.16 252);    /* signal blue — CTAs, active states */
--accent-strong: oklch(0.48 0.17 252); /* hover/press */
--success:   oklch(0.60 0.13 150);    /* “Sold” badge, sent state */
--warning:   oklch(0.75 0.14 80);
--danger:    oklch(0.55 0.20 27);     /* report, destructive */
```

- **Type:** display *Sora* (or Space Grotesk) for headings/brand moments; body *Inter*; prices always tabular numerals. Mono (JetBrains Mono) only for IDs/codes.
- **Accent budget:** blue appears at most twice per view — primary CTA + active nav/logo. Price emphasis is ink-weight, not a second color.
- **Layout language:** dense card grid (marketplace convention), 8-pt spacing scale, radius 10–12px, one elevation level; listing photos dominate every surface.
- Mobile web gets a bottom tab bar mirroring the native app's tabs — same mental map across both products.
- If you want more distinctiveness than cobalt, shift hue to indigo (~265) or azure (~230) — decision needed before build, one-line change in the tokens file.

## 5. Route → page map (web)

| Page | Path | Backing API | Auth |
|---|---|---|---|
| Home | `/` | categories, locations, latest via `search`, `recommendations` when logged in | public |
| Search results | `/search?q&category_ids&location_ids&price_min&price_max&condition&lat&lon&radius_km&cursor` | `search` (+ `categories/{id}/attributes` for dynamic facets) | public |
| Category landing (SEO) | `/c/[slug]` | renders search preset by taxonomy | public |
| Listing detail | `/listing/[id]` | `GET /listings/{id}`, `POST /listings/{id}/view`, similar items via `search`/`recommendations`, report modal → `POST /listings/{id}/reports` | public (view ping/report = JWT) |
| Login / Register | `/login` · `/register` | auth endpoints + OAuth buttons | public |
| Sell wizard | `/sell` | `trust/suggest` (live category hint), taxonomy pickers, `POST /media`, dynamic attributes, `POST /listings` | JWT |
| Messages | `/messages`, `/messages/[conversationId]` | conversations CRUD-ish pair, messages, attachments, `WS /api/v1/ws` | JWT |
| Account | `/account` | `auth/me`, `me/viewed`, recommendations; My ads *(blocked on gap #1)* with `PATCH …/status` controls | JWT |
| Moderation panel | `/admin/listings/[id]` | `GET /trust/listings/{id}` score + signals | admin |

Contact-to-buy flow: listing detail → **“Message seller”** → `POST /conversations {listing_id, seller_id}` → redirect into thread. If a conversation already exists the API list dedupes client-side.

## 6. Key screens — composition notes

**Home.** Search bar front and center (query + location chip); category tile grid driven by the taxonomy tree; “Fresh near you” rail (geo-aware search when permission granted, else newest); personalized rail for signed-in users. Empty-state = seeded demo data question (see open questions).

**Search.** Left filter rail on desktop, bottom-sheet on mobile web/app: price range, condition pills, radius slider (needs geolocation consent), dynamic per-category attribute facets from the attributes endpoint. Cursor-based infinite scroll with skeleton cards; result count + applied-filter chips that dismiss individually; URL is fully shareable.

**Listing detail.** Gallery (thumb/web/hd variants, video support), price as the strongest element, condition + attribute table, location line, seller card with “Contact” CTA (sticky on mobile), safety tips footer, report link. Sold state overlays the gallery and disables contact.

**Sell wizard (4 steps).** ① Title/description → live `trust/suggest` hint (“Looks like *Bicycles*”) with one-tap apply · ② Photos/videos via `POST /media` with per-file progress and variant previews · ③ Location cascade (cities → neighbourhoods) + price + condition · ④ Review & publish. No draft endpoint exists — drafts persist to local storage until publish.

**Messages.** Two-pane desktop / stacked mobile. Thread = bubbles, day separators, attachment thumbnails served through the attachment endpoint sizes, optimistic send + WS delivery ticks. Unread badges come from the conversation list; live updates only while open (no push infra yet).

**Mobile app tabs:** Home · Search · **Sell** (center, visually promoted) · Chats · Account — mirroring the web IA screen-for-screen, plus native specifics: camera/gallery pickers, pull-to-refresh, keyboard-safe composers, haptic on send, 44pt targets, safe-area insets.

## 7. Acceptance checks

- [ ] Every gateway route is reachable from some UI surface (route table §5 audited against `router.go`)
- [ ] Auth: register → login → refresh rotation → logout works on web (httpOnly cookie) and app (secure store); OAuth buttons present
- [ ] Search: all documented params wired; URL round-trips; infinite scroll resumes from cursor
- [ ] Create listing end-to-end: suggest → upload (image + video) → publish → appears in search after event lag
- [ ] Chat: create conversation from listing, send text + attachment, WS receive in second session
- [ ] Seller can reach sold/archived states *(pending gap #1 resolution)*
- [ ] Report + admin trust panel functional with an admin account
- [ ] Responsive: no horizontal scroll at 360–1920px; touch targets ≥44px; focus-visible rings everywhere; contrast ≥4.5:1 including hover/disabled pairs
- [ ] No checkout/payment UI anywhere (matches deferred backend scope)

## 8. Open questions

- `TODO(open-currency):` prices are integer cents but the currency code isn't defined anywhere in the repo — which market/currency should formatting assume?
- `TODO(open-gap1):` OK to add `seller_id=me` support to `GET /listings` (tiny Go change)? Until then “My ads” is read-only stubbed.
- `TODO(open-brand):` working name “Emptio” — confirm, plus whether a logo/mark exists or we design a wordmark.
- `TODO(open-hue):` cobalt 252 vs indigo vs azure — any preference before tokens lock?
- `TODO(open-push):` push notifications need backend topics — defer to v2 and rely on in-app badges?
- `TODO(open-seed):` empty-launch home needs either seeded demo listings or an honest empty state — which?

## 9. Revision R2 — one home, one style (scope locked, awaiting approval)

**What “home-market” is:** the design shipped two turns ago as `home-marker.html` (frost-calm glass + Bricolage Grotesque + a single sun-highlighter mark on the hero keyword). You asked to keep it, make it the main homepage, spread it across all pages, and simplify its search button — the previous turn stalled before any of that landed, and the file itself vanished. R2 fixes all four things.

**What does NOT change:** every screen's content, IA, interactions, backend route mapping (§5), and honest-gap notes stay untouched. This revision is chrome + style + the three named changes only.

### Decisions (defaults below — override any of them in chat or inline)

- **D1 · Naming & consolidation.** The restored home ships as `home-market.html` — your name for it, so file list and mental model finally match. The old Sora/frost `home.html` is deleted *only after* all 16 inbound links (logos, nav items, breadcrumbs, tab bars, launcher card) are repointed. Nothing else gets removed.
- **D2 · Entry points.** `index.html` stays the prototype launcher; the product's main homepage is `home-market.html`. Launcher hero copy and Home card are updated to say so.
- **D3 · Search button (the explicit ask).** Today: cobalt pill with a glow shadow plus a hard 3px offset shadow that lifts on hover. Becomes **one flat, quiet pill** — solid `--accent`, white label “Search”, no glow, no offset shadow, darken-to-`--accent-strong` on hover, ≥44px target, visible focus ring. If you want it even quieter: icon-only round button — say so and I'll swap.
- **D4 · Sample-photo art (revised after R2 feedback).** Photos carry **no tint at all** — flat neutral surface, zero gradient, on every page including home. The yellow lives in the UI instead as a standing secondary accent: `--sun` (light fill) + new `--sun-deep oklch(0.47 0.12 72)` (text/icon-safe amber) applied to eyebrow pills, the hero highlighter mark (now also on the search results title), category marks, popular-chip hover, condition pill, unread badges (web + app tab), active category chips in the app frames, and Sold badge. Blue stays the only action color — buttons, focus rings, links, chat bubbles.

### Style system being propagated (single source: `home-market.html`)

- Tokens: `--bg oklch(0.982 0.008 245)`; glass surfaces (`surface 76% + blur 12px`, glass border); `--accent` cobalt 252 (+ strong for hover); `--sun oklch(0.88 0.13 95)` fills + `--sun-deep oklch(0.47 0.12 72)` for amber marks — yellow is the standing secondary accent on marks/badges/hovers, never on actions; photos stay neutral.
- Type: **Bricolage Grotesque** 600–800 display · Inter body · JetBrains Mono meta/prices-tabular.
- Components: `.card` glass panels, `.lcard` listing cards (hover lift + cobalt border tint), pill buttons, `.step-num` chips, sticky glass topnav with inline nav-search, glass mobile tabbar, quiet ambient blobs.
- Motion: `cubic-bezier(0.23, 1, 0.32, 1)`, enter ≈200ms / exit ≈140ms, hover lift −2…−4px.

### File-by-file work

| File | Action |
|---|---|
| `home-market.html` | Restore marker design from history verbatim; apply D3 + D4; retitle |
| `search.html` | Re-shell onto marker tokens/chrome; result grid → `.lcard`; filter rail → glass; hero search button per D3 |
| `listing.html` | Marker chrome; price set in Bricolage 800; glass seller card; contact CTA stays the one primary pill |
| `sell.html` | Marker chrome; wizard steps as `.step-num`; glass dropzone |
| `messages.html` | Marker chrome; glass panes; own vs. their bubbles = accent vs. glass |
| `account.html` | Marker chrome; glass profile header + section cards |
| `mobile-app.html` | Three device frames adopt marker tokens/type; native patterns unchanged |
| `index.html` | Launcher re-skinned to marker tokens; links point to `home-market.html`; copy updated (D2) |
| `home.html` | Deleted after the link sweep completes |

### Acceptance checks

- [x] `grep 'href="home.html"'` across Design Files returns zero; `home-market.html` exists and is linked from all pages + launcher
- [x] No page loads Sora; every page shares the exact marker token block + Bricolage/Inter/JetBrains stack
- [x] Hero search button: flat single pill, no glow/offset shadow, ≥44px, defined hover/focus/active states
- [x] One primary CTA per viewport; focus-visible rings intact; no horizontal scroll 360–1920px; tabbar below 920px
- [x] Placeholder art is fully neutral — no tint, no gradient wash on any photo slot
- [x] All §7 interaction behaviors still work after re-shell (tabs, modals, wizard, chat ticks)

### TODO(answer inline or keep defaults)

- `TODO(r2-search-btn):` flat labelled pill (default) or icon-only round button?
- `TODO(r2-art):` calm the yellow placeholder gradients everywhere (default: yes)?
- `TODO(r2-entry):` `index.html` stays launcher while `home-market.html` is the product home (default: yes)?

## 10. Next step

1. Review §9 above — tweak decisions D1–D4 or answer the `TODO(r2-…)` markers directly in this file.
2. Reply **“approved — generate”** (or just “go”) and I'll execute the file-by-file table exactly as written, run the acceptance checks, and report back with what changed.

## 11. Revision R3 — deep sell wizard + native Sell frame D (scope confirmed)

Confirmed via scoping form `r3-sell-scope`: **all five wizard upgrades** + **compact mobile frame D**.
Standing split unchanged: structure & states are designed here; plumbing waits for Phase B.

### 11.1 Wizard step map (`sell.html` full rebuild, marker system untouched)

**R3.1 revision (user):** photos folded into Basics; standalone Photos tab removed; Description moved to the end of Details.

| # | Step | Contents | Gate to continue |
|---|------|----------|------------------|
| 1 | Basics | Title (min 5 chars) **+ photo management**: dropzone, managed grid (cover star, reorder ‹ ›, remove ✕), uploading/ready/failed states, `POST /media` | title ≥ 5 chars **and** ≥ 1 ready photo |
| 2 | Category | 3-level tree browser with breadcrumb chips; trust-suggest chip pre-navigates ("Bike? Try Sports & Outdoors → Bicycles") | leaf level reached |
| 3 | Details | Attribute fields per leaf (`GET /categories/{id}/attributes`) + honest empty state for attribute-less leaves, then **Description at the end** (counter 0/2000) | required attributes chosen |
| 4 | Location | City → neighbourhood cascade (`GET /locations/{id}/children`), price $ + negotiable toggle, condition segmented control | city chosen + price > 0 |
| 5 | Review | Ad rendered as a real `.lcard`; Edit links: Title/Photos → 1, Category → 2, Description/Details → 3, Condition/Price → 4 | — |
| ✓ | Success | Listing id confirmation + "View listing" / "Post another" | — |

### 11.2 Interaction rules

- One JS state object drives all steps; Continue always shows *why* it is disabled in helper text under the button row.
- Inline errors appear on blur: danger border + message, never color-only.
- Changing category resets step-3 attributes; photo reorder/remove instantly re-renders review card.
- Five labelled stops; done/current/future styling keeps existing tokens.

### 11.3 Native Sell frame D (`mobile-app.html`, compact)

One device frame after Chat: mid-flow sell screen — progress bar (step 1 of 5), photo grid showing cover/uploading/failed states, warm dropzone tile, Back/Continue bar. Frames A–C untouched; intro copy updated to four core moments.

### 11.4 Acceptance checks — all verified

- [x] All five steps reachable; every gate blocks with a visible reason (Basics gate = title **and** a ready photo)
- [x] Uploading / ready / failed photo states visible on first view of step 1
- [x] Cover switch + reorder + remove reflect immediately in review card
- [x] Category change swaps attribute fields; empty state appears on an attribute-less leaf ("Kids' bikes", "Free stuff", Pets subs)
- [x] Description sits at the end of Details with its live counter
- [x] Review card mirrors final state; each Edit link lands on its source step under the new numbering
- [x] Marker system intact: OKLch tokens, Bricolage display, pill buttons, amber = marks only, cobalt = sole action color
- [x] `mobile-app.html` frame D synced to the five-step flow without breaking A–C layout or captions

**R3 + R3.1 executed.** Verified statically: script syntax (`node --check`), balanced section tags, token sweep, full `data-od-id` coverage, no orphan step references. Desktop renderer unavailable this session (daemon socket missing) — visual QA pending a renderer-enabled run.

Phase B leftovers (unchanged): real multipart retry/resume, server-side draft autosave, publish rollback, moderation polling.

## 12. Next step

R3 is live in Design Files — click through the wizard (`sell.html`) and the four app frames (`mobile-app.html`). Likely follow-ups:
1. Tune copy/labels in §11 directly and I'll patch the screens.
2. Start Phase B scaffolding (Next.js + Expo monorepo) from this plan.
3. Optional: mirror the deeper wizard as a second web breakpoint or add a review-step phone frame.

**R4 (done):** top navigation unified — every page runs the identical bar (`logo → home · nav search · Messages · Sell · avatar`); page-specific notes moved into page bodies (sell's drafts note → footer, messages' ws-live chip → beside the page title, mobile-app gained an "← All screens" escape since its logo now goes home). Search input pre-filled only where a query exists.

**R5 (done):** `auth.html` added — sign in / register wired to the real auth contract: `POST /api/v1/auth/register` `{email, password, name, account_type: person|business}`, `POST /api/v1/auth/login`, `POST /api/v1/auth/oauth`, session = access + refresh JWT with `GET /api/v1/auth/me`. Inline field validation, password visibility toggle, form-level error state, success hand-off to home/account. Launcher now lists eight screens.

**R6 (done):** decisions applied from the open-decisions form — (1) sign-in loop: auth.html persists a demo session (`emptio.session`) on success and restores it on return; account.html renders signed-in vs guest states with a working sign-out that clears the session. (2) Search rail completed: neighbourhood filter group (Riverside / Old Town / Harbor District / North Quarter), radius now actually filters against a per-listing distance, and the rail prints its real query-string mapping (`GET /api/v1/search · q · category_id · price_min · price_max · condition · location_id · radius_km`). (3) `@emptio/api` gained `SearchQuery` / `RecommendationQuery` typed from the Go handlers. (4) "My ads" upstream fix proposed as §14.

**R7 (done):** anti-AI-feel polish pass across all nine pages: every visible em/en-dash rewritten into natural punctuation (76 occurrences; six CSS-comment dashes intentionally kept as non-rendered text), metadata strips rationed to at most one middle dot per line with endpoint enumerations moved to comma lists, review-step placeholders replaced with honest empty states ("Not set", "Price pending"), and the demo avatar label softened to "(demo user)". No layout, token or interaction changes.


## 13. Phase B — frontend monorepo (scaffolded)

Target home (decided): `/home/vrby/Desktop/emptio/frontend/` inside the existing Go monorepo
(joins its git history; named `frontend` because the scaffold itself contains `apps/web`).
The agent sandbox cannot write outside Design Files and has no approval channel this session,
so the merge ships as `phase-b-move.sh`: run it once from a normal shell, review
`~/Desktop/emptio/frontend`, commit is made automatically, then delete `phase-b/` here.

```
phase-b/
  packages/tokens   @emptio/tokens — OKLch tokens + Tailwind preset shared by web & mobile
  packages/api      @emptio/api    — typed GatewayClient, all 30 /api/v1 routes, JWT refresh hook
  apps/web          @emptio/web    — Next.js 15 App Router + Tailwind v4
  apps/mobile       @emptio/mobile — Expo SDK 52 + expo-router + NativeWind v4
```

Wired to real backend behavior: auth register/login/oauth/me with token storage +
refresh-once-on-401; flat category taxonomy with parent_id walking + attribute
schemas per category; location cascade; listings create/detail/status/reports/views;
trust suggest; search + recommendations cursor pages (`pool` surfaced); media upload
with retry states; conversations + messages + `GET /ws?token=` live thread updates.

Design system carried over verbatim from the prototype: same OKLch values, cobalt =
only action color, sun highlighter for marks. NativeWind binds hex fallbacks (RN
cannot resolve oklch color-mix vars) — documented in mobile `global.css`.

Intentionally open (tracked):
1. Mobile photo picker (media pipeline already callable via @emptio/api).
2. Secure token storage on device (memory-only in scaffold).
3. "My ads" — still blocked on upstream `seller_id=me` filter.
4. Push notifications.

Next step: `pnpm install && pnpm dev:web` against a running gateway on :8080.


## 14. Proposal — seller-scoped listings ("My ads") upstream change

Status quo (verified in source):

- `services/listings/internal/handler/http.go:78` — `List` reads only
  `location_id` and `category_id`.
- `internal/service/service.go:22,121` — `List(ctx, locationID, categoryID)` passthrough.
- `internal/repository/crud.go:81` — `WHERE l.status <> 'archived'
  AND ($1 = '' OR l.location_id = $1) AND ($2 = '' OR l.category_id = $2)`.
- JWT identity is already available in handlers via `sharedauth.UserIDFromContext`
  (used by `Update`), and ownership precedent exists (`l.SellerID != userID`).

Proposed diff sketch (three small edits):

```go
// handler/http.go — List
sellerParam := q.Get("seller_id")
var sellerID string
if sellerParam != "" {
    if sellerParam != "me" {
        httphelper.ErrorJSON(w, "bad_request", "seller_id must be \"me\"", http.StatusBadRequest)
        return
    }
    sellerID = sharedauth.UserIDFromContext(r.Context())
    if sellerID == "" {
        httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
        return
    }
}
list, err := h.svc.List(r.Context(), ListFilter{
    LocationID: q.Get("location_id"), CategoryID: q.Get("category_id"), SellerID: sellerID,
})
```

```go
// service — replace the two-string signature with a filter struct so future
// params don't widen the signature again
type ListFilter struct{ LocationID, CategoryID, SellerID string }
func (s *Service) List(ctx context.Context, f ListFilter) ([]model.Listing, error) {
    return s.repo.List(ctx, f)
}

// repository/crud.go — List
WHERE l.status <> 'archived'
  AND ($1 = '' OR l.location_id = $1) AND ($2 = '' OR l.category_id = $2)
  AND ($3 = '' OR l.seller_id = $3)
```

Notes:

- Public callers are unaffected: empty `seller_id` keeps today's behavior.
- `seller_id=me` is deliberately the only accepted value — no enumeration of
  other users' listings through the public route.
- Unlocks account.html "My ads" (manage ads, then `PATCH /listings/{id}/status`
  for sold/archived, which already exists).
- Suggested test: seed two sellers, call with `seller_id=me` under each JWT →
  disjoint results; unauthenticated `?seller_id=me` → 401.
