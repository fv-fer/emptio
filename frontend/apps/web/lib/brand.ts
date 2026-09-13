/**
 * The brand's colours, as plain hex.
 *
 * The app styles itself with OKLCH custom properties (packages/tokens), which is
 * right for CSS and useless for the places a mark has to live outside it: an SVG
 * file the browser draws as a favicon, a PNG generated at build time by
 * `next/og`, and the Expo assets. These are those same colours converted once, so
 * the icon cannot drift away from the palette it sits in.
 */
export const BRAND_COLORS = {
  /** The warm yellow the mark is built on. */
  sun: "#F2D76C",
  /** The deep warm brown used for type on the yellow. */
  sunDeep: "#834D00",
  /** The primary blue: links, buttons, the badge. */
  accent: "#0C72CB",
  accentStrong: "#0058B6",
  /** Near-black blue-grey for text and the mark's outline. */
  ink: "#171F2E",
  /** Page background, for the social card. */
  paper: "#F7F9FC",
  white: "#FFFFFF",
} as const;
