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
 */

/**
 * Where the map style JSON lives. Defaults to the self-hosted Martin
 * instance (dev, own port — tiles must NOT ride the rate-limited
 * api-gateway). Override at build time for prod (a reverse-proxied /tiles
 * path or the OpenFreeMap fallback).
 */
export const MAP_STYLE_URL =
  process.env.NEXT_PUBLIC_MAP_STYLE_URL ?? "http://localhost:3005/style/bright";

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
 * Brand palette as hex. MapLibre paint/icon values are data (not CSS), so
 * they cannot read the oklch CSS variables — these are the token values
 * converted to sRGB (#0c72cb = --accent, #0058b6 = --accent-strong,
 * #5c646f = --muted).
 */
export const COLORS = {
  accent: "#0c72cb",
  accentStrong: "#0058b6",
  muted: "#5c646f",
  surface: "#ffffff",
} as const;

/** Logical pin size in CSS pixels (SVG viewBox is 24×26, drawn 36×40). */
const PIN_W = 36;
const PIN_H = 40;

/** Teardrop pin markup, filled inline (a data-URI image cannot use classes
 *  or outer CSS). White outline + drop shadow keep it readable on any
 *  basemap; the tip (bottom-center) sits on the exact coordinate. */
function pinMarkup(fill: string): string {
  return (
    `<svg xmlns="http://www.w3.org/2000/svg" width="${PIN_W}" height="${PIN_H}" viewBox="0 0 24 26" fill="none">` +
    `<defs><filter id="s" x="-60%" y="-60%" width="220%" height="220%">` +
    `<feDropShadow dx="0" dy="1" stdDeviation="1.6" flood-color="#000" flood-opacity="0.35"/></filter></defs>` +
    `<g filter="url(#s)">` +
    `<path d="M12 25s7-5.5 7-11a7 7 0 1 0-14 0c0 5.5 7 11 7 11z" fill="${fill}" stroke="#fff" stroke-width="1.5"/>` +
    `<circle cx="12" cy="14" r="2.7" fill="#fff"/></g></svg>`
  );
}

const PIN_IMAGES: Array<[string, string]> = [
  ["pin", COLORS.accent],
  ["pin-sold", COLORS.muted],
  ["pin-selected", COLORS.accentStrong],
];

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

/** Register the three pin variants (active / sold / selected) once the map
 *  style is loaded — layers referencing them must be added afterwards. */
export async function addPinIcons(map: AnyMap): Promise<void> {
  for (const [id, fill] of PIN_IMAGES) {
    await addSvgIcon(map, id, pinMarkup(fill), PIN_W, PIN_H);
  }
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

/** Approximate circle around a center, as an equirectangular polygon
 *  (111.32 km per degree; longitude scaled by cos(lat)) — MapLibre has no
 *  geographic-radius circle fill, so the "approximate area" ring of the
 *  detail map is drawn as a 96-gon. Radius error stays < 0.1% at 25 km. */
export function circleFeature(
  lat: number,
  lon: number,
  radiusM: number,
  segments = 96,
): {
  type: "Feature";
  properties: { kind: "area" };
  geometry: { type: "Polygon"; coordinates: number[][][] };
} {
  const mPerDegLat = 111_320;
  const mPerDegLng = 111_320 * Math.cos((lat * Math.PI) / 180);
  const dLat = radiusM / mPerDegLat;
  const dLng = radiusM / mPerDegLng;
  const ring: number[][] = [];
  for (let i = 0; i < segments; i++) {
    const a = (i / segments) * Math.PI * 2;
    ring.push([lon + dLng * Math.sin(a), lat + dLat * Math.cos(a)]);
  }
  ring.push([...ring[0]]);
  return {
    type: "Feature",
    properties: { kind: "area" },
    geometry: { type: "Polygon", coordinates: [ring] },
  };
}

/** Empty feature collection for sources that start with nothing plotted. */
export function emptyFeatureCollection(): {
  type: "FeatureCollection";
  features: { type: "Feature"; geometry: { type: "Point" }; properties: Record<string, unknown> }[];
} {
  return { type: "FeatureCollection", features: [] };
}
