"use client";

import { useState } from "react";
import Link from "next/link";
import { price } from "@emptio/api";
import type { Listing } from "@emptio/api";
import { AttrIcon } from "@/components/attr-icon";
import { CURRENCY_SYMBOL, GALLERY_NEXT, GALLERY_PREV, NO_PHOTO_YET, SOLD_BADGE, VIEWS_COUNT, VIEWS_COUNT_ONE } from "@emptio/i18n";

/** Format a card attribute value: booleans become Da/Ne, plain integers get
 * a thousands separator (years stay untouched — they never reach 5 digits). */
function fmtCardValue(v: string): string {
  if (v === "true") return "Da";
  if (v === "false") return "Ne";
  if (/^\d+$/.test(v) && Number(v) >= 10000) return Number(v).toLocaleString("hr-HR");
  return v;
}

/** Formatted value with its unit appended, e.g. "132.000 km" or "64 GB". */
function cardValueWithUnit(a: { value: string; unit?: string }): string {
  const v = fmtCardValue(a.value);
  return a.unit ? v + " " + a.unit : v;
}

export function ListingCard({ listing, variant = "grid" }: { listing: Listing; variant?: "grid" | "list" }) {
  const [preview, setPreview] = useState(0);
  const sold = listing.status === "sold";
  const list = variant === "list";
  const images = listing.image_urls ?? [];
  const last = Math.min(images.length, 4) - 1;

  const step = (d: number) => () => setPreview((p) => Math.min(last, Math.max(0, p + d)));

  const metaRight = [
    typeof listing.views === "number" && listing.views > 0
      ? `${listing.views} ${listing.views === 1 ? VIEWS_COUNT_ONE : VIEWS_COUNT}`
      : "",
    listing.condition ?? "",
  ]
    .filter(Boolean)
    .join(" · ");

  // Grid cards show the first two curated attributes; list rows show all
  // three (bigger, one per line).
  const cardAttrs = (listing.card_attrs ?? []).slice(0, list ? undefined : 2);

  return (
    <div className={"lcard" + (list ? " lcard-list" : "") + (sold ? " is-sold" : "")}
         onMouseLeave={() => setPreview(0)}>
      {/* Stretched-link overlay: the whole card navigates, while the gallery
          arrows below stay real sibling buttons (no interactive-in-interactive). */}
      <Link href={"/listing/" + listing.id} className="lcard-link" aria-label={listing.title} />
      <div className="lcard-media ph">
        {images[preview] ? (
          // eslint-disable-next-line @next/next/no-img-element
          <img src={images[preview]} alt="" />
        ) : (
          <svg className="ph-glyph" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.2" aria-hidden="true">
            <rect x="3.5" y="7" width="17" height="12" rx="2.5" /><path d="M9 7l1.2-2h3.6L15 7" /><circle cx="12" cy="13" r="3.2" />
          </svg>
        )}
        {sold && <span className="badge-sold">{SOLD_BADGE}</span>}
        {!images[0] && <span className="ph-cap">{NO_PHOTO_YET}</span>}
        {images.length > 1 && (
          <>
            <button type="button" className="card-arrow prev" aria-label={GALLERY_PREV} onClick={step(-1)} disabled={preview === 0}>
              <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" aria-hidden="true"><path d="m14.5 6-6 6 6 6" /></svg>
            </button>
            <button type="button" className="card-arrow next" aria-label={GALLERY_NEXT} onClick={step(1)} disabled={preview === last}>
              <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" aria-hidden="true"><path d="m9.5 6 6 6-6 6" /></svg>
            </button>
          </>
        )}
      </div>
      <div className="lcard-body">
        {list ? (
          <div className="lcard-list-head">
            <div className="lcard-title">{listing.title}</div>
            <div className="price">{price(listing.price_cents, CURRENCY_SYMBOL, true)}</div>
          </div>
        ) : (
          <>
            <div className="price">{price(listing.price_cents, CURRENCY_SYMBOL)}</div>
            <div className="lcard-title">{listing.title}</div>
          </>
        )}
        {cardAttrs.length ? (
          <div className={"lcard-attrs" + (list ? " lcard-attrs-list" : "")}>
            {cardAttrs.map((a) => (
              <span key={a.key} className="lcard-attr"><AttrIcon k={a.key} />{cardValueWithUnit(a)}</span>
            ))}
          </div>
        ) : null}
        <div className="lcard-meta">
          <span>{listing.location_name ?? listing.category_name}</span>
          <span className="num">{metaRight}</span>
        </div>
      </div>
    </div>
  );
}
