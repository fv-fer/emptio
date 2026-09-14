import { BRAND_COLORS } from "@/lib/brand";

/** The mark, inline: the same shape as app/icon.svg, sized by CSS.
 *
 * `aria-hidden` on purpose — the wordmark next to it is the accessible name, and
 * a screen reader announcing "emptio" twice is worse than not announcing the
 * picture at all. */
export function BrandMark({ size = 22 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 64 64" aria-hidden="true" focusable="false" className="brand-mark">
      <rect width="64" height="64" rx="14" fill={BRAND_COLORS.sun} />
      <path d="M35.6 13.5H49a1.5 1.5 0 0 1 1.5 1.5v13.4a3 3 0 0 1-.88 2.12L33.4 46.74a3 3 0 0 1-4.24 0L16.26 33.84a3 3 0 0 1 0-4.24L32.5 13.38a3 3 0 0 1 2.12-.88Z"
            fill={BRAND_COLORS.white} stroke={BRAND_COLORS.ink} strokeWidth="3.2" strokeLinejoin="round" />
      <circle cx="41.4" cy="22.6" r="4.1" fill={BRAND_COLORS.ink} />
    </svg>
  );
}
