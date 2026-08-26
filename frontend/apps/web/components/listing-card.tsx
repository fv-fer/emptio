import Link from "next/link";
import { price } from "@emptio/api";
import type { Listing } from "@emptio/api";
import { CURRENCY_SYMBOL, NO_PHOTO_YET, SOLD_BADGE } from "@emptio/i18n";

export function ListingCard({ listing }: { listing: Listing }) {
  const sold = listing.status === "sold";
  return (
    <Link
      href={"/listing/" + listing.id}
      className={"lcard" + (sold ? " is-sold" : "")}
      aria-label={listing.title}
    >
      <div className="lcard-media ph">
        {listing.image_urls?.[0] ? (
          // eslint-disable-next-line @next/next/no-img-element
          <img src={listing.image_urls[0]} alt="" />
        ) : (
          <svg className="ph-glyph" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.2" aria-hidden="true">
            <rect x="3.5" y="7" width="17" height="12" rx="2.5" /><path d="M9 7l1.2-2h3.6L15 7" /><circle cx="12" cy="13" r="3.2" />
          </svg>
        )}
        {sold && <span className="badge-sold">{SOLD_BADGE}</span>}
        {!listing.image_urls?.[0] && <span className="ph-cap">{NO_PHOTO_YET}</span>}
      </div>
      <div className="lcard-body">
        <div className="price">{price(listing.price_cents, CURRENCY_SYMBOL)}</div>
        <div className="lcard-title">{listing.title}</div>
        <div className="lcard-meta">
          <span>{listing.location_name ?? listing.category_name}</span>
          <span className="num">{listing.condition ?? ""}</span>
        </div>
      </div>
    </Link>
  );
}
