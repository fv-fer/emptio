import Link from "next/link";
import { notFound } from "next/navigation";
import { gw } from "@/lib/gateway";
import { ListingCard } from "@/components/listing-card";
import {
  BREADCRUMB_HOME, SELLER_LABEL, SELLER_LISTINGS_COUNT,
  SELLER_LISTINGS_COUNT_ONE, SELLER_LISTINGS_HEADING, SELLER_MEMBER_SINCE,
  SELLER_NO_LISTINGS, verifiedSalesLabel,
} from "@emptio/i18n";

export const dynamic = "force-dynamic";

/** A seller's public page: who they are, and everything they have on offer.
 *
 * It reads exactly two public endpoints — the seller card and the ordinary
 * browse narrowed to that person — so it can only ever show what any visitor
 * could already see: advertised listings (active, plus sold inside its grace
 * window), the seller's display name, when they joined, their confirmed-sale
 * count and the phone they chose to publish. Their e-mail is in neither payload.
 *
 * The page's owner sees the same thing here; managing ads stays in
 * "Moji oglasi", where the actions and the countdowns live. */
export default async function SellerPage({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  const [profile, listings] = await Promise.all([
    gw().sellerProfile(id).catch(() => null),
    gw().sellerListings(id).catch(() => []),
  ]);
  if (!profile) notFound();

  const name = profile.name || SELLER_LABEL;
  const verified = profile.verified_sales ?? 0;
  const count = listings.length;
  const memberSince = profile.member_since ? new Date(profile.member_since).getFullYear() : null;

  return (
    <div className="section">
      <nav className="breadcrumb" aria-label="Putanja">
        <Link href="/">{BREADCRUMB_HOME}</Link><span className="sep">/</span>
        <span>{name}</span>
      </nav>

      <header className="seller-hero">
        <span className="big-avatar">{name.slice(0, 2).toUpperCase()}</span>
        <div style={{ minWidth: 0 }}>
          <h1 style={{ fontSize: "clamp(21px, 2.6vw, 28px)" }}>{name}</h1>
          <p className="meta">
            {memberSince ? `${SELLER_MEMBER_SINCE} ${memberSince}.` : ""}
            {verified > 0 ? (
              <>
                {memberSince ? " · " : ""}
                <span className="verified-sales">{verified} {verifiedSalesLabel(verified)}</span>
              </>
            ) : null}
            {` · ${count} ${count === 1 ? SELLER_LISTINGS_COUNT_ONE : SELLER_LISTINGS_COUNT}`}
          </p>
          {profile.phone ? (
            <p className="seller-phone">
              <a href={"tel:" + profile.phone.replace(/\s+/g, "")}>{profile.phone}</a>
            </p>
          ) : null}
        </div>
      </header>

      <section aria-label={SELLER_LISTINGS_HEADING}>
        <h2 style={{ marginBottom: 14 }}>{SELLER_LISTINGS_HEADING}</h2>
        {count === 0 ? (
          <p className="rounded-xl border border-dashed border-bdr p-8 text-center text-muted">{SELLER_NO_LISTINGS}</p>
        ) : (
          <div className="grid-rail">
            {listings.map((l) => <ListingCard key={l.id} listing={l} />)}
          </div>
        )}
      </section>
    </div>
  );
}
