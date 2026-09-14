import { ImageResponse } from "next/og";
import { BRAND_COLORS } from "@/lib/brand";

/** The favicon/PNG icon, generated at build time.
 *
 * Same shape as app/icon.svg and the nav mark, so there is one drawing in three
 * places rather than three drawings: an SVG the browser scales, this raster for
 * the sizes that want one, and the Expo assets. Nothing binary is committed for
 * the web app — `next/og` renders it. */
export const size = { width: 192, height: 192 };
export const contentType = "image/png";

export default function Icon() {
  return new ImageResponse(
    (
      <div style={{
        width: "100%", height: "100%", display: "flex", alignItems: "center",
        justifyContent: "center", background: BRAND_COLORS.sun, borderRadius: 42,
      }}>
        <svg width="150" height="150" viewBox="0 0 64 64">
          <path d="M35.6 13.5H49a1.5 1.5 0 0 1 1.5 1.5v13.4a3 3 0 0 1-.88 2.12L33.4 46.74a3 3 0 0 1-4.24 0L16.26 33.84a3 3 0 0 1 0-4.24L32.5 13.38a3 3 0 0 1 2.12-.88Z"
                fill={BRAND_COLORS.white} stroke={BRAND_COLORS.ink} strokeWidth="3.2" strokeLinejoin="round" />
          <circle cx="41.4" cy="22.6" r="4.1" fill={BRAND_COLORS.ink} />
        </svg>
      </div>
    ),
    size,
  );
}
