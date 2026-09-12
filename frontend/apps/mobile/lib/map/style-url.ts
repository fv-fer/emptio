/**
 * URL fixing for the map style document — pure functions, no React Native
 * imports, so they can be exercised straight from Node:
 *
 *     node --experimental-strip-types … (or any ESM import of this file)
 *
 * The problem they solve: `maps/scripts/build-style.py` bakes
 * `MAP_BASE=http://localhost:3005` into `maps/style/bright.json` — correct for
 * the browser, useless on a phone, where `localhost` is the phone itself. The
 * four affected URLs are `glyphs`, `sprite` and the TileJSON URL of each
 * vector source; Martin then generates its tile URLs from the request Host
 * header, so rewriting the origins is enough to move the whole chain onto
 * whichever host the device actually reached.
 */

/** A style URL that only resolves on the machine that generated the style. */
export const LOOPBACK_ORIGIN = /^https?:\/\/(?:localhost|127\.0\.0\.1)(?::\d+)?/;

/** True when any string anywhere in `value` starts with a loopback origin. */
export function hasLoopbackOrigin(value: unknown): boolean {
  if (typeof value === "string") return LOOPBACK_ORIGIN.test(value);
  if (Array.isArray(value)) return value.some(hasLoopbackOrigin);
  if (value && typeof value === "object") {
    return Object.values(value as Record<string, unknown>).some(hasLoopbackOrigin);
  }
  return false;
}

/**
 * Deep-copy `value`, replacing every leading loopback origin with `origin`.
 * The test is anchored at the start of the string and requires an http(s)
 * scheme, so label text and other prose in the document are never touched.
 */
export function rewriteLoopbackOrigins<T>(value: T, origin: string): T {
  if (typeof value === "string") {
    return value.replace(LOOPBACK_ORIGIN, origin) as unknown as T;
  }
  if (Array.isArray(value)) {
    return value.map((entry) => rewriteLoopbackOrigins(entry, origin)) as unknown as T;
  }
  if (value && typeof value === "object") {
    return Object.fromEntries(
      Object.entries(value as Record<string, unknown>).map(([key, entry]) => [
        key,
        rewriteLoopbackOrigins(entry, origin),
      ]),
    ) as unknown as T;
  }
  return value;
}
