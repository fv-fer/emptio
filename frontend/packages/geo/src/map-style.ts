/**
 * @emptio/geo — map *presentation* vocabulary shared by the web (MapLibre GL)
 * and mobile (MapLibre React Native) surfaces.
 *
 * MapLibre paint/layout values are data, not CSS: they cannot read the oklch
 * CSS variables, so the brand palette is duplicated here as sRGB hex — once,
 * for both platforms. Same for the pin glyph: the web rasterizes `pinSvg()`
 * onto a canvas at runtime, and the mobile app ships the PNGs that
 * `apps/mobile/scripts/build-pin-assets.mjs` renders from that same markup —
 * so both platforms draw the identical icon.
 *
 * There is exactly ONE pin glyph. It marks a listing, and nothing else: not the
 * listing's status and not how precise its coordinate is (that is what the card,
 * the detail page and the sell-page caption are for). Anything a marker would
 * have to encode with a second colour loses its meaning the moment two pins of
 * that colour sit next to each other.
 *
 * Rendering stays platform-specific (gl-js vs gl-native); everything in this
 * file is plain data + string building, safe to import anywhere.
 */

/**
 * Brand palette as hex. Token values converted from the design tokens:
 * `#0c72cb` = `--accent`, `#0058b6` = `--accent-strong`,
 * `#ffffff` = `--surface`, `#f2d76c` = `--sun`, `#171f2e` = `--fg`.
 */
export const MAP_COLORS = {
  accent: "#0c72cb",
  accentStrong: "#0058b6",
  surface: "#ffffff",
  /** Location pins wear the brand sun (`--sun`): a map marker wants to be gold,
   *  and gold is the one hue that never competes with the blues of the UI. */
  gold: "#f2d76c",
  /** `--fg` — the pin's outline and head dot. Ink rather than white because the
   *  fill is pale gold, where white would be an invisible 1.4:1. */
  ink: "#171f2e",
} as const;

/** Logical pin size in CSS/dp pixels (SVG viewBox is 24×26, drawn 36×40). */
export const PIN_SIZE = { width: 36, height: 40 } as const;

/** Pin viewBox — the glyph is authored in a 24×26 box and scaled up. */
export const PIN_VIEWBOX = "0 0 24 26";

/**
 * Teardrop pin markup, filled inline (a data-URI image cannot use classes or
 * outer CSS). A contrasting outline plus a drop shadow keep it readable on any
 * basemap; the tip (bottom-center) sits on the exact coordinate, and the dot in
 * the head is the click target's visual centre.
 *
 * @param fill  head colour (a `MAP_COLORS` value)
 */
export function pinSvg(fill: string): string {
  return (
    `<svg xmlns="http://www.w3.org/2000/svg" width="${PIN_SIZE.width}" height="${PIN_SIZE.height}" viewBox="${PIN_VIEWBOX}" fill="none">` +
    `<defs><filter id="s" x="-60%" y="-60%" width="220%" height="220%">` +
    `<feDropShadow dx="0" dy="1" stdDeviation="1.6" flood-color="#000" flood-opacity="0.35"/></filter></defs>` +
    `<g filter="url(#s)">` +
    `<path d="M12 25s7-5.5 7-11a7 7 0 1 0-14 0c0 5.5 7 11 7 11z" fill="${fill}" stroke="${MAP_COLORS.ink}" stroke-width="1.5"/>` +
    `<circle cx="12" cy="14" r="2.7" fill="${MAP_COLORS.ink}"/>` +
    `</g></svg>`
  );
}

/**
 * The pin every map surface draws: a gold teardrop with a dot in its head.
 * Web registers it with `map.addImage(PIN_VARIANT.id, …)` and mobile with
 * `<Images images={{ [PIN_VARIANT.id]: … }}>`, so a layer spec — or the sell
 * page's draggable DOM marker — names the same icon on both platforms.
 */
export const PIN_VARIANT = { id: "pin", fill: MAP_COLORS.gold } as const;

/** The registered pin icon id (mobile guards its asset map with this). */
export type PinVariantId = typeof PIN_VARIANT.id;
