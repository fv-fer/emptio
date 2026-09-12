# Pin glyph (mobile)

`pin.png` (36×40) and its `@2x` sibling (72×80) — the map pin at two densities.
There is exactly one pin: a gold teardrop with a dot in its head, the same on
every surface whatever the listing's status or how precise its coordinate is.
The teardrop body, outline, drop shadow and tip are what make it point at
exactly the coordinate under the tip; the outline and the dot are ink
(`#171f2e`), not white, because white on `--sun` is an invisible 1.4:1.

**Both densities must be shipped.** `lib/map/pins.ts` requires the base name
(`require("../../assets/pins/pin.png")`) and Metro picks the `@2x` file on a 2×
device — that is what the suffix is for. Requiring `pin@2x.png` directly does
not resolve and the bundle fails with "None of these files exist" (found the
hard way: `expo export --platform android`).

**Generated — do not hand-edit.** They are rendered from the single glyph
definition in `frontend/packages/geo/src/map-style.ts` (`pinSvg`), the same
one the web rasterizes onto a canvas at runtime, so the two platforms draw an
identical pin:

```bash
pnpm --filter @emptio/mobile pins:build     # node scripts/build-pin-assets.mjs
```

The script imports the TypeScript module directly (Node 22 strips the types),
renders `PIN_VARIANT` at both densities with
[resvg](https://github.com/thx/resvg-js) — the renderer Martin uses for the
basemap sprites — and asserts the 72×80 size before writing. Regenerate whenever
the glyph or the palette changes, then check the images in.

At runtime `lib/map/pins.ts` registers it through MapLibre's `<Images>`
component under `PIN_VARIANT.id`, and React Native's asset resolution reports
`scale: 2` for the `@2x` file, so `iconSize: 1` draws it at exactly the web's
CSS size.

The pin id, colour and layer specs must stay in step with the web surfaces
(`apps/web/components/map-base.ts`, `map-search-view.tsx`,
`listing-location-map.tsx`) — see `docs/plans/maps-mobile-parity.md`.
