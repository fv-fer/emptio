import Link from "next/link";
import { price } from "@emptio/api";
import type { Listing } from "@emptio/api";
import { CURRENCY_SYMBOL, NO_PHOTO_YET } from "@emptio/i18n";

export function ListingCard({ listing }: { listing: Listing }) {
  return (
    <Link
      href={"/listing/" + listing.id}
      className="group flex flex-col overflow-hidden rounded-lg border border-bdr bg-white transition hover:-translate-y-1 hover:border-accent/40 hover:shadow-xl"
    >
      <div className="aspect-[4/3] bg-fg/[0.04] p-4">
        {listing.image_urls?.[0] ? (
          // eslint-disable-next-line @next/next/no-img-element
          <img src={listing.image_urls[0]} alt="" className="h-full w-full rounded object-cover" />
        ) : (
          <div className="grid h-full place-items-center text-xs uppercase tracking-widest text-muted">{NO_PHOTO_YET}</div>
        )}
      </div>
      <div className="flex flex-col gap-1 p-4">
        <span className="font-display text-lg font-extrabold tabular-nums">{price(listing.price_cents, CURRENCY_SYMBOL)}</span>
        <span className="text-sm leading-snug">{listing.title}</span>
        <span className="mt-1 flex justify-between text-xs text-muted">
          <span>{listing.location_name ?? listing.category_name}</span>
          <span>{listing.condition}</span>
        </span>
      </div>
    </Link>
  );
}
