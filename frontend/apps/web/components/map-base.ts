/**
 * Shared web-map plumbing for the two MapLibre GL surfaces (/map browse +
 * the listing-detail location card). No runtime maplibre import happens
 * here — the components import maplibre-gl lazily inside their effects —
 * so this module is safe to import from anywhere.
 *
 * Tiles: SELF-HOSTED by default — Martin (maps-tiles container, :3005,
 * see docs/plans/maps-selfhost.md) serves the "bright" style + vector
 * tiles built with `make maps-download && make maps-build` from OSM data.
 * The OpenFreeMap public CDN endpoint stays available as a one-line dev
 * fallback (NEXT_PUBLIC_MAP_STYLE_URL=https://tiles.openfreemap.org/styles/bright
 * at build time). Data © OpenStreetMap contributors (ODbL), schema
 * © OpenMapTiles — every surface adds an AttributionControl.
 *
 * The palette, pin glyph and the map's GeoJSON payload builders live in
 * `@emptio/geo` so the mobile app draws the identical icons and geometry
 * (docs/plans/maps-mobile-parity.md); this module only holds what is
 * web-specific: the style URL, the worker shim and canvas rasterization.
 */

import { MAP_COLORS, PIN_SIZE, PIN_VARIANT, pinSvg } from "@emptio/geo";

export { circleFeature, emptyFeatureCollection, locationMapFeatures } from "@emptio/geo";
export type { AreaFeature, MapFeature, MapFeatureCollection, PinFeature } from "@emptio/geo";

/**
 * Where the map style JSON lives. Defaults to the self-hosted Martin
 * instance (dev, own port — tiles must NOT ride the rate-limited
 * api-gateway). Override at build time for prod (a reverse-proxied /tiles
 * path or the OpenFreeMap fallback).
 */
export const MAP_STYLE_URL =
  // `||`, not `??`: a set-but-empty value (a blank line copied into .env, a
  // blank --build-arg) must fall back to the self-hosted default instead of
  // producing an empty style URL and a silently blank map.
  process.env.NEXT_PUBLIC_MAP_STYLE_URL || "http://localhost:3005/style/bright";

export const MAP_ATTRIBUTION =
  '&copy; <a href="https://www.openmaptiles.org/" target="_blank" rel="noreferrer">OpenMapTiles</a> ' +
  '&copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a> contributors';

/**
 * MapLibre parses vector tiles in a worker it spawns from a URL derived via
 * `new URL("./maplibre-gl-worker.mjs", import.meta.url)` — a relative asset
 * bundlers never emit, so the map silently never paints. The worker files
 * are vendored under /public/maplibre-gl (see the README there) and pointed
 * at explicitly before any Map is constructed.
 */
export const MAP_WORKER_URL = "/maplibre-gl/maplibre-gl-worker.js";

export function initMapWorker(ml: { setWorkerUrl(value: string): void }): void {
  ml.setWorkerUrl(MAP_WORKER_URL);
}

/**
 * Brand palette as hex — re-exported from `@emptio/geo` (MapLibre paint/icon
 * values are data, not CSS, so they cannot read the oklch CSS variables).
 */
export const COLORS = MAP_COLORS;

type AnyMap = { addImage(id: string, image: ImageBitmap, options?: { pixelRatio?: number }): void };

/** Rasterize an SVG string onto a 2× canvas and register it as a map image.
 *  pixelRatio: 2 keeps the icon crisp on HiDPI screens while it renders at
 *  its logical CSS size (icon-size 1). */
export async function addSvgIcon(
  map: AnyMap,
  id: string,
  svg: string,
  logicalW: number,
  logicalH: number,
): Promise<void> {
  const ratio = 2;
  const img = new Image();
  img.src = "data:image/svg+xml;charset=utf-8," + encodeURIComponent(svg);
  await new Promise<void>((resolve, reject) => {
    img.onload = () => resolve();
    img.onerror = () => reject(new Error("pin SVG failed to rasterize"));
  });
  const canvas = document.createElement("canvas");
  canvas.width = Math.round(logicalW * ratio);
  canvas.height = Math.round(logicalH * ratio);
  const ctx = canvas.getContext("2d");
  if (ctx) {
    ctx.scale(ratio, ratio);
    ctx.drawImage(img, 0, 0);
  }
  map.addImage(id, await createImageBitmap(canvas), { pixelRatio: ratio });
}

/** Register the pin icon once the map style is loaded — layers referencing it
 *  must be added afterwards. The id, colour and glyph come from `@emptio/geo`,
 *  shared with the mobile app, which ships the same pin as a PNG (`<Images>`
 *  instead of `addImage`). */
export async function addPinIcons(map: AnyMap): Promise<void> {
  await addSvgIcon(map, PIN_VARIANT.id, pinSvg(PIN_VARIANT.fill), PIN_SIZE.width, PIN_SIZE.height);
}

type StyleMap = { isStyleLoaded(): boolean | void; once(type: string, listener: () => void): unknown };

/** Resolve once the style (and its glyphs/sprites) finished loading —
 *  required before addImage/addLayer. */
export function waitForStyleLoad(map: StyleMap): Promise<void> {
  if (map.isStyleLoaded()) return Promise.resolve();
  return new Promise((resolve) => {
    map.once("load", () => resolve());
  });
}

/* The GeoJSON payload builders (`circleFeature`, `emptyFeatureCollection`,
 * `locationMapFeatures`) are re-exported from `@emptio/geo` at the top of
 * this file — they are deliberately not web-specific: the mobile app feeds
 * the same features into its own `<ShapeSource>`. */
