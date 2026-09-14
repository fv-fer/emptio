import { ImageResponse } from "next/og";
import { BRAND_COLORS } from "@/lib/brand";
import { BRAND_NAME, BRAND_TAGLINE } from "@emptio/i18n";

/** The card a shared link unfurls into: the mark, the name, what it is for. */
export const size = { width: 1200, height: 630 };
export const contentType = "image/png";

export default function OpengraphImage() {
  return new ImageResponse(
    (
      <div style={{
        width: "100%", height: "100%", display: "flex", flexDirection: "column",
        justifyContent: "space-between", padding: 74, background: BRAND_COLORS.paper,
      }}>
        <div style={{ display: "flex", alignItems: "center", gap: 22 }}>
          <svg width="96" height="96" viewBox="0 0 64 64">
            <rect width="64" height="64" rx="14" fill={BRAND_COLORS.sun} />
            <path d="M35.6 13.5H49a1.5 1.5 0 0 1 1.5 1.5v13.4a3 3 0 0 1-.88 2.12L33.4 46.74a3 3 0 0 1-4.24 0L16.26 33.84a3 3 0 0 1 0-4.24L32.5 13.38a3 3 0 0 1 2.12-.88Z"
                  fill={BRAND_COLORS.white} stroke={BRAND_COLORS.ink} strokeWidth="3.2" strokeLinejoin="round" />
            <circle cx="41.4" cy="22.6" r="4.1" fill={BRAND_COLORS.ink} />
          </svg>
          <div style={{ display: "flex", fontSize: 76, fontWeight: 700, color: BRAND_COLORS.ink, letterSpacing: -2 }}>
            {BRAND_NAME}
          </div>
        </div>
        <div style={{ display: "flex", flexDirection: "column", gap: 10 }}>
          <div style={{ fontSize: 58, fontWeight: 700, color: BRAND_COLORS.ink, letterSpacing: -1.5 }}>
            {BRAND_TAGLINE}
          </div>
          <div style={{ fontSize: 30, color: BRAND_COLORS.accentStrong }}>
            Bez plaćanja u aplikaciji · dogovorite se izravno
          </div>
        </div>
      </div>
    ),
    size,
  );
}
