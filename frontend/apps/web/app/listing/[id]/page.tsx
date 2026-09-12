import Link from "next/link";
import { notFound } from "next/navigation";
import { gw } from "@/lib/gateway";
import { price } from "@emptio/api";
import { Gallery } from "@/components/gallery";
import { MessageSeller } from "@/components/message-seller";
import { RecordView } from "@/components/record-view";
import { AttrIcon } from "@/components/attr-icon";
import { ListingLocationMap } from "@/components/listing-location-map";
import {
  BREADCRUMB_HOME, CURRENCY_SYMBOL, DESCRIPTION_HEADING, DETAILS_HEADING,
  FILTERS_NO, FILTERS_YES, LISTING_POSTED_META, MAP_LOCATION_UNAVAILABLE,
  PICKUP_LOCATION_HEADING, SAFETY_NOTE, SELLER_LABEL, CONDITION_LABELS,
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
  const posted = l.created_at ? new Date(l.created_at).toLocaleDateString("hr-HR") : "";

  return (
    <div className="section">
      <RecordView listingId={l.id} />
      <nav className="breadcrumb" aria-label="Putanja">
        <Link href="/">{BREADCRUMB_HOME}</Link><span className="sep">/</span>
        {l.category_name ? <><Link href={"/search?category_id=" + l.category_id}>{l.category_name}</Link><span className="sep">/</span></> : null}
        <span>{l.title}</span>
      </nav>

      <div className="grid-2-1">
        <div style={{ minWidth: 0 }}>
          <Gallery images={l.image_urls ?? []} title={l.title} />

          <h1 style={{ marginTop: 26 }}>{l.title}</h1>
          <p className="meta" style={{ marginTop: 8 }}>
            {posted ? posted + " · " : ""}{l.location_name ?? ""} · {l.category_name ?? ""} · {LISTING_POSTED_META} <span className="num">{l.id.slice(0, 8)}</span>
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
          {condLabel && <span className="pill-cond">{condLabel}</span>}
          <MessageSeller listingId={l.id} sellerId={l.seller_id} />
          {l.seller_id ? (
            <div className="seller-row">
              <span className="avatar">{l.seller_id.slice(0, 2).toUpperCase()}</span>
              <div>
                <strong style={{ fontSize: 14 }}>{SELLER_LABEL}</strong>
                <p className="meta">{l.seller_id.slice(0, 12)}</p>
              </div>
            </div>
          ) : null}
          <p className="meta" style={{ fontSize: 11.5 }}>{SAFETY_NOTE}</p>
        </aside>
      </div>
    </div>
  );
}
