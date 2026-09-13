"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import type { SellerProfile } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import { SELLER_LABEL, SELLER_MEMBER_SINCE, verifiedSalesLabel } from "@emptio/i18n";

/**
 * The seller card on a listing: WHO they are, how long they have been here,
 *  how many people have confirmed buying from them, and their phone if they
 *  publish one.
 *
 * The profile is read as soon as the card renders — the seller's name belongs to
 * the ad, it is not something to unlock — and the number simply appears when the
 * seller publishes it. There is no "Prikaži broj" button any more: the endpoint
 * is public by design (a stranger must be able to call about the ad), so a click
 * that revealed what the server was already willing to send protected nothing.
 *
 * The number still never reaches the listing payload, the search index or the
 * initial HTML: it arrives from GET /sellers/{id} when this card mounts, so it
 * cannot be harvested from a cached page or a dump of search results. */
export function SellerContact({ sellerId, fallbackName }: { sellerId: string; fallbackName?: string }) {
  const [profile, setProfile] = useState<SellerProfile | null>(null);

  useEffect(() => {
    let alive = true;
    gwClient()
      .sellerProfile(sellerId)
      .then((p) => { if (alive) setProfile(p); })
      .catch(() => { /* a missing profile must not break the page */ });
    return () => { alive = false; };
  }, [sellerId]);

  const name = profile?.name || fallbackName || SELLER_LABEL;
  const verified = profile?.verified_sales ?? 0;

  // The avatar and the name are links to the seller's page; the phone is NOT
  // inside them — a tel: link nested in a navigation link is invalid HTML and
  // would make "call" and "see their other ads" fight over the same tap.
  const href = "/seller/" + sellerId;
  return (
    <div className="seller-row seller-contact">
      <Link href={href} className="avatar" aria-label={name}>{name.slice(0, 2).toUpperCase()}</Link>
      <div style={{ minWidth: 0 }}>
        <Link href={href} className="seller-name"><strong style={{ fontSize: 14 }}>{name}</strong></Link>
        <p className="meta">
          {profile?.member_since ? `${SELLER_MEMBER_SINCE} ${new Date(profile.member_since).getFullYear()}.` : ""}
          {verified > 0 ? (
            <>
              {profile?.member_since ? " · " : ""}
              <span className="verified-sales">{verified} {verifiedSalesLabel(verified)}</span>
            </>
          ) : null}
        </p>

        {profile?.phone ? (
          // A real tel: link, so a phone or a laptop with a dialer can call
          // straight from the page.
          <p className="seller-phone">
            <a href={"tel:" + profile.phone.replace(/\s+/g, "")}>{profile.phone}</a>
          </p>
        ) : null}
      </div>
    </div>
  );
}
