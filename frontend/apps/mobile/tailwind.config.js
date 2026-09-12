/**
 * NativeWind v4 preset — same tokens as web, hex fallbacks for RN above.
 *
 * `nativewind/preset` must come FIRST: NativeWind's Metro plugin walks the
 * preset chain looking for one carrying `nativewind: true` and throws
 * "Tailwind CSS has not been configured with the NativeWind preset" without it
 * (nativewind/src/metro/tailwind/v3/index.ts) — which fails at config load, so
 * Metro cannot start at all. Our token preset only carries `theme`, so it goes
 * after and overrides the palette.
 *
 * `content` must cover every directory that uses `className`: `app/` and
 * `lib/map/` today (there is no `src/`, but it is cheap to keep the glob).
 * Anything outside the globs compiles without its utility styles.
 */
const tokensPreset = require("@emptio/tokens/tailwind.preset");

module.exports = {
  presets: [require("nativewind/preset"), tokensPreset],
  content: ["./app/**/*.{ts,tsx}", "./lib/**/*.{ts,tsx}", "./src/**/*.{ts,tsx}"],
};
