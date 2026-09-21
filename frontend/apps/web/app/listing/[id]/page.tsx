import Link from "next/link";
import { notFound } from "next/navigation";
import { gw } from "@/lib/gateway";
import { price } from "@emptio/api";
import type { ListingState } from "@emptio/api";
import { Gallery } from "@/components/gallery";
import { MessageSeller } from "@/components/message-seller";
import { RecordView } from "@/components/record-view";
import { AttrIcon } from "@/components/attr-icon";
import { ListingLocationMap } from "@/components/listing-location-map";
import { ListingRows } from "@/components/listing-rows";
import { ListingStateBanner } from "@/components/listing-state-banner";
import { OwnerListingBar } from "@/components/owner-listing-bar";
import { ReportListing } from "@/components/report-listing-dialog";
import { SaveHeart } from "@/components/save-heart";
import { SellerContact } from "@/components/seller-contact";
import {
  BREADCRUMB_HOME, CURRENCY_SYMBOL, DESCRIPTION_HEADING, DETAILS_HEADING,
  FILTERS_NO, FILTERS_YES, LISTING_POSTED_META, MAP_LOCATION_UNAVAILABLE,
  PICKUP_LOCATION_HEADING, SAFETY_NOTE, CONDITION_LABELS, SOLD_BADGE, formatDate,
} from "@emptio/i18n";

export const dynamic = "force-dynamic";

export default async function ListingPage({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  const l = await gw().listing(id).catch(() => null);
  if (!l) notFound();

  // Attribute labels + icons come from the resolved category schema.
  const defs = await gw().categoryAttributes(l.category_id).catch(() => []);
  const defByKey = new Map(defs.map((d) => [d.key, d]));

  const attrs = l.attributes ?? {};
  const fmtVal = (v: string) => (v === "true" ? FILTERS_YES : v === "false" ? FILTERS_NO : v);
  const condLabel = CONDITION_LABELS[l.condition ?? ""] ?? l.condition ?? "";
  const posted = formatDate(l.created_at);
  // The SERVER's state, not a client-side guess: it is derived per read, so an
  // ad whose deadline just passed is already "expired" here even if no sweeper
  // has run. Everything below keys off it.
  // `l.status` can still carry the retired "archived" symbol from an old
  // cached payload; it means exactly what "removed" means now.
  const state: ListingState = l.state ?? (l.status === "archived" ? "removed" : l.status) ?? "active";
  // `reserved` is NOT "off offer": the ad is on the board, the seller may still
  // sell it, and the one buyer holding it may still write. What it changes is
  // who may open a thread, which the panel and the message box answer for
  // themselves — with the server's own sentence.
  const offOffer = state === "expired" || state === "paused" || state === "suspended" || state === "removed";

  return (
    <div className="section">
      <RecordView listingId={l.id} />
      <nav className="breadcrumb" aria-label="Putanja">
        <Link href="/">{BREADCRUMB_HOME}</Link><span className="sep">/</span>
        {l.category_name ? <><Link href={"/search?category_id=" + l.category_id}>{l.category_name}</Link><span className="sep">/</span></> : null}
        <span>{l.title}</span>
      </nav>

      <OwnerListingBar sellerId={l.seller_id} state={state} />
      <ListingStateBanner
        state={state}
        since={state === "suspended" ? l.suspended_at : state === "reserved" ? l.reserved_until : l.expires_at}
        reason={l.suspension_reason}
      />

      <div className="grid-2-1">
        <div style={{ minWidth: 0 }}>
          {/* A sold listing keeps its photos readable during the grace window,
              but desaturated: the ad is no longer an offer, and nobody should
              have to read a badge to see that. */}
          <div className={state === "sold" ? "sold-dim" : undefined}>
            <Gallery images={l.image_urls ?? []} title={l.title} />
          </div>

          <h1 style={{ marginTop: 26 }}>{l.title}</h1>
          {/* Location, category, and when it went up — nothing else. This line
              used to end with the first eight characters of the listing id, a
              debugging leftover that read as random letters; an id has no
              human form, so it does not belong on the screen. */}
          <p className="meta" style={{ marginTop: 8 }}>
            {[l.location_name, l.category_name].filter(Boolean).join(" · ")}
            {posted ? <>{(l.location_name || l.category_name) ? " · " : ""}{LISTING_POSTED_META} {posted}</> : null}
          </p>

          {l.description ? (
            <div className="section" style={{ paddingBlock: "28px 0" }}>
              <h2>{DESCRIPTION_HEADING}</h2>
              <p style={{ maxWidth: "68ch", marginTop: 12, whiteSpace: "pre-line" }}>{l.description}</p>
            </div>
          ) : null}

          {Object.keys(attrs).length > 0 && (
            <div className="section" style={{ paddingBlock: "28px 0" }}>
              <h2 style={{ marginBottom: 12 }}>{DETAILS_HEADING}</h2>
              <table className="attrs">
                <tbody>
                  {Object.entries(attrs).map(([k, v]) => (
                    <tr key={k}>
                      <th scope="row"><AttrIcon k={k} />{defByKey.get(k)?.label ?? k.replace(/_/g, " ")}</th>
                      <td>{fmtVal(v)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}

          <div className="section" style={{ paddingBlock: "28px 0" }}>
            <h2 style={{ marginBottom: 14 }}>{PICKUP_LOCATION_HEADING}</h2>
            {l.lat != null && l.lon != null ? (
              <ListingLocationMap
                lat={l.lat}
                lon={l.lon}
                locationName={l.location_name ?? ""}
                street={l.street ?? ""}
                locationType={l.location_type ?? null}
                locationId={l.location_id ?? null}
                categoryId={l.category_id}
                pinSource={l.pin_source}
              />
            ) : (
              <div className="loc-card loc-card-static">
                <svg className="pin-glyph" width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden="true">
                  <path d="M12 21s7-5.5 7-11a7 7 0 1 0-14 0c0 5.5 7 11 7 11z" />
                  <circle cx="12" cy="10" r="2.5" />
                </svg>
                <div className="loc-static-text">
                  {l.street ? <strong>{l.street}</strong> : null}
                  {l.location_name ? <span>{l.location_name}</span> : null}
                  <p className="meta">{MAP_LOCATION_UNAVAILABLE}</p>
                </div>
              </div>
            )}
          </div>
        </div>

        <aside className="buy-card">
          <div className="price-xl">{price(l.price_cents, CURRENCY_SYMBOL)}</div>
          {state === "sold" ? <span className="pill-cond">{SOLD_BADGE}</span> : condLabel ? <span className="pill-cond">{condLabel}</span> : null}
          <MessageSeller listingId={l.id} sellerId={l.seller_id} disabledReason={offOffer ? state : undefined} />
          {/* The heart, right where the decision is made. It routes to /auth
              when signed out rather than doing nothing. */}
          <div className="listing-save">
            <SaveHeart listing={l} className="lcard-save save-inline" returnPath={"/listing/" + l.id} />
          </div>
          {l.seller_id ? <SellerContact sellerId={l.seller_id} fallbackName={undefined} /> : null}
          <p className="meta" style={{ fontSize: 11.5 }}>{SAFETY_NOTE}</p>
        </aside>
      </div>

      {/* Two rows under the listing: what else looks like this, and what this
          reader has already looked at. They are part of a LIVE listing page, so
          an expired, suspended or removed one shows neither — the page is a
          notice then, not a shop window. A sold listing keeps them: it is still
          readable during its grace window, and its neighbours are still useful. */}
      {state === "active" || state === "sold" ? (
        <ListingRows listingId={l.id} categoryId={l.category_id} />
      ) : null}

      {/* Reporting lives at the very bottom of the page, under the location
          card: it is the last thing here, and it should read that way. In the
          buy card it sat between "send a message" and the ad, where it looked
          like a second offer — and it wore the app's blue, so the one control
          about something being WRONG was painted like every normal action.
          The component knows who is looking (the session lives in the browser)
          and asks the service whether this person already reported the ad. */}
      <div className="listing-foot">
        <ReportListing listingId={l.id} sellerId={l.seller_id} />
      </div>
    </div>
  );
}
