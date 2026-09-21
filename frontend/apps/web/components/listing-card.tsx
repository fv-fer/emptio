"use client";

import { useState } from "react";
import Link from "next/link";
import { price } from "@emptio/api";
import type { Listing, ListingState } from "@emptio/api";
import { AttrIcon } from "@/components/attr-icon";
import { SaveHeart } from "@/components/save-heart";
import {
  CURRENCY_SYMBOL, EXPIRED_LINE, GALLERY_NEXT, GALLERY_PREV, NO_PHOTO_YET, RESERVED_BADGE,
  RESERVED_UNTIL, REMOVED_ON, SOLD_BADGE, SOLD_ON,
  formatDateShort,
} from "@emptio/i18n";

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

/** How a card wears a state that is not simply "for sale".
 *
 * It is driven by the SERVER's `state`, not by the stored status: `reserved` is
 * a deadline the reader compares against its own clock, so a card stops saying
 * "Rezervirano" at the right second with no job running, and the grid, the home
 * rows, the map and the saved page cannot disagree.
 *
 * ONE treatment with five reasons (a class each), because "not for sale any
 * more" is one idea: the media desaturates and the price loses its emphasis.
 * Only `removed` also loses its photo — the server strips the content of a
 * taken-down ad for everybody but its seller, and this inherits that rule.
 */
function cardStateOf(listing: Listing): { state: ListingState; cls: string; badge: string; line: string } {
  const state = (listing.state ?? listing.status ?? "active") as ListingState;
  const date = (iso?: string | null) => formatDateShort(iso);
  switch (state) {
    case "reserved":
      // A card says WHAT the listing is, not whose hold it is: the payload a
      // grid receives carries no viewer, and "rezervirano vama" is answered
      // where the server does know — the panel on the listing page.
      return { state, cls: " is-reserved", badge: RESERVED_BADGE, line: `${RESERVED_UNTIL} ${date(listing.reserved_until)}`.trim() };
    case "sold":
      return { state, cls: " is-sold", badge: SOLD_BADGE, line: `${SOLD_ON} ${date(listing.sold_at)}`.trim() };
    case "expired":
      return { state, cls: " is-expired", badge: "", line: `${EXPIRED_LINE} ${date(listing.expires_at)}`.trim() };
    case "paused":
      return { state, cls: " is-muted", badge: "", line: "" };
    case "suspended":
      return { state, cls: " is-muted", badge: "", line: "" };
    case "removed":
      return { state, cls: " is-removed", badge: REMOVED_ON, line: REMOVED_ON };
    default:
      return { state, cls: "", badge: "", line: "" };
  }
}

export function ListingCard({
  listing,
  variant = "grid",
  onUnsaved,
}: {
  listing: Listing;
  variant?: "grid" | "list";
  /** Passed straight to the heart: the saved page drops the row when its listing
   *  is un-saved from the card. */
  onUnsaved?: (listingId: string) => void;
}) {
  const [preview, setPreview] = useState(0);
  const st = cardStateOf(listing);
  const list = variant === "list";
  const images = listing.image_urls ?? [];
  const last = Math.min(images.length, 4) - 1;
  // The heart announces this card's id to the saved-listings provider (see
  // SaveHeart): forty cards on a page become ONE request for forty ids.

  const step = (d: number) => () => setPreview((p) => Math.min(last, Math.max(0, p + d)));

  // View counts are private to the owner (shown only on the account page in
  // "Moji oglasi"), so public cards never render them.
  const metaRight = listing.condition ?? "";

  // Grid cards show the first two curated attributes; list rows show all
  // three (bigger, one per line).
  const cardAttrs = (listing.card_attrs ?? []).slice(0, list ? undefined : 2);

  return (
    <div className={"lcard" + (list ? " lcard-list" : "") + st.cls}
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
        {st.badge ? (
          <span className={st.state === "reserved" ? "badge-reserved" : st.state === "removed" ? "badge-removed" : "badge-sold"}>
            {st.badge}
          </span>
        ) : null}
        {!images[0] && !st.badge ? <span className="ph-cap">{NO_PHOTO_YET}</span> : null}
        {/* The heart stays on sold and reserved cards: saving a reserved listing
            is exactly how somebody says "tell me when it is free". */}
        <SaveHeart listing={listing} onUnsaved={onUnsaved} />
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
        {st.line ? <div className="lcard-state">{st.line}</div> : null}
        <div className="lcard-meta">
          <span>{listing.location_name ?? listing.category_name}</span>
          <span className="num">{metaRight}</span>
        </div>
      </div>
    </div>
  );
}
