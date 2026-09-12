/**
 * Pin glyph for the native maps.
 *
 * The web rasterizes `pinSvg()` from `@emptio/geo` onto a 2× canvas and calls
 * `map.addImage(...)`. Native has no canvas, so the app ships the PNG that
 * `scripts/build-pin-assets.mjs` renders from that **same** markup with resvg
 * (see assets/pins/README.md) and registers it through MapLibre's `<Images>`
 * component. The icon id is `@emptio/geo`'s `PIN_VARIANT.id`, so the layer
 * specs read identically on both platforms.
 *
 * Metro resolves `require()` statically, hence the literal path and the
 * `satisfies` guard: renaming the variant in `@emptio/geo` fails the build here
 * instead of silently drawing a missing icon at runtime.
 *
 * Assets are `@2x` (72×80 for the 36×40 logical pin): React Native reports
 * scale 2 for them, which MapLibre turns into a pixel ratio — `iconSize: 1`
 * then draws the pin at exactly the web's CSS size.
 */

import { PIN_VARIANT } from "@emptio/geo";

export type PinVariantId = typeof PIN_VARIANT.id;

export const MAP_PIN_IMAGES = {
  // The base (1×) name: Metro resolves this and picks the `@2x` sibling on a
  // 2× device, which is exactly the pixel ratio MapLibre turns into its icon
  // scale. Requiring the `@2x` file directly does not resolve.
  pin: require("../../assets/pins/pin.png"),
} satisfies Record<PinVariantId, number>;

/** The icon id as a named constant, so the layer specs are checked against
 *  `@emptio/geo`'s variant instead of repeating a bare string. */
export const PIN_ICON: PinVariantId = PIN_VARIANT.id;
