# MapLibre GL worker assets (vendored)

`maplibre-gl@6.7.0` spawns its tile-parsing worker from a URL it derives at
runtime with `new URL("./maplibre-gl-worker.mjs", import.meta.url)` — that
relative asset is never emitted by the Next.js/webpack bundler, so maps
silently never render their first frame unless the worker is served
explicitly.

These two files are copies of `dist/maplibre-gl-worker.mjs` /
`dist/maplibre-gl-shared.mjs` from the pinned maplibre-gl version, renamed to
`.js` (module workers need a JavaScript MIME type; Next serves `.mjs` as an
opaque binary) with the worker's single `./maplibre-gl-shared.mjs` import
rewritten to `.js`.

`components/map-base.ts` calls `setWorkerUrl("/maplibre-gl/maplibre-gl-worker.js")`
before constructing maps. Regenerate after upgrading maplibre-gl:
`cp node_modules/maplibre-gl/dist/maplibre-gl-worker.mjs apps/web/public/maplibre-gl/…`
(+ the sed rewrite, and keep the shared file in sync).
