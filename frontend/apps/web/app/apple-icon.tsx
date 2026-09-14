import { ImageResponse } from "next/og";
import { BRAND_COLORS } from "@/lib/brand";

/** The iOS home-screen icon: the same mark, at the size Apple asks for. */
export const size = { width: 180, height: 180 };
export const contentType = "image/png";

export default function AppleIcon() {
  return new ImageResponse(
    (
      <div style={{
        width: "100%", height: "100%", display: "flex", alignItems: "center",
        justifyContent: "center", background: BRAND_COLORS.sun,
      }}>
        <svg width="140" height="140" viewBox="0 0 64 64">
          <path d="M35.6 13.5H49a1.5 1.5 0 0 1 1.5 1.5v13.4a3 3 0 0 1-.88 2.12L33.4 46.74a3 3 0 0 1-4.24 0L16.26 33.84a3 3 0 0 1 0-4.24L32.5 13.38a3 3 0 0 1 2.12-.88Z"
                fill={BRAND_COLORS.white} stroke={BRAND_COLORS.ink} strokeWidth="3.2" strokeLinejoin="round" />
          <circle cx="41.4" cy="22.6" r="4.1" fill={BRAND_COLORS.ink} />
        </svg>
      </div>
    ),
    size,
  );
}
