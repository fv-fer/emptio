"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { price } from "@emptio/api";
import type { Listing } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import { ACCESS_TOKEN_KEY, REFRESH_TOKEN_KEY } from "@/lib/auth";
import {
  CURRENCY_SYMBOL, MY_ADS_EMPTY, MY_ADS_EMPTY_CTA, MY_ADS_HEADING,
  SOLD_BADGE, STATUS_ACTIVE, STATUS_ARCHIVED, VIEWS_COUNT, VIEWS_COUNT_ONE,
} from "@emptio/i18n";

const STATUS_LABELS: Record<string, string> = {
  active: STATUS_ACTIVE,
  sold: SOLD_BADGE,
  archived: STATUS_ARCHIVED,
};

/** "Moji oglasi" (account page): the signed-in seller's own listings, newest
 * first, each with its unique-view count (the backend counts each person
 * once — only the owner ever sees these counters). Renders nothing when no
 * session is present on this device; the account page gates signed-out
 * visitors before this component. */
export function MyAds() {
  const [listings, setListings] = useState<Listing[] | null>(null);

  useEffect(() => {
    if (typeof window === "undefined") return;
    if (!window.localStorage.getItem(ACCESS_TOKEN_KEY) && !window.localStorage.getItem(REFRESH_TOKEN_KEY)) {
      return; // no session — keep null so nothing renders
    }
    let alive = true;
    gwClient()
      .myListings()
      .then((l) => { if (alive) setListings(l); })
      .catch(() => { if (alive) setListings(null); }); // dead/expired session or backend hiccup → hide
    return () => { alive = false; };
  }, []);

  if (listings === null) return null;

  if (listings.length === 0) {
    return (
      <section aria-label={MY_ADS_HEADING}>
        <h2 style={{ marginBottom: 14 }}>{MY_ADS_HEADING}</h2>
        <div className="rounded-xl border border-dashed border-bdr p-8 text-center">
          <p className="text-muted">{MY_ADS_EMPTY}</p>
          <Link href="/sell" className="btn btn-primary mt-6 inline-block">{MY_ADS_EMPTY_CTA}</Link>
        </div>
      </section>
    );
  }

  return (
    <section aria-label={MY_ADS_HEADING}>
      <div className="row-between" style={{ marginBottom: 14 }}>
        <h2>{MY_ADS_HEADING}</h2>
        <span className="meta num">{listings.length}</span>
      </div>
      <div className="myads">
        {listings.map((l) => {
          const views = typeof l.views === "number" ? l.views : 0;
          const viewsTxt = `${views} ${views === 1 ? VIEWS_COUNT_ONE : VIEWS_COUNT}`;
          const posted = l.created_at ? new Date(l.created_at).toLocaleDateString("hr-HR") : "";
          return (
            <Link key={l.id} href={"/listing/" + l.id} className="myad-row">
              <span className="myad-thumb">
                {l.image_urls?.[0] ? (
                  // eslint-disable-next-line @next/next/no-img-element
                  <img src={l.image_urls[0]} alt="" />
                ) : (
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.4" aria-hidden="true">
                    <rect x="3.5" y="7" width="17" height="12" rx="2.5" /><path d="M9 7l1.2-2h3.6L15 7" /><circle cx="12" cy="13" r="3.2" />
                  </svg>
                )}
              </span>
              <span className="myad-main">
                <span className="myad-title">{l.title}</span>
                <span className="myad-meta">
                  {[l.location_name ?? l.category_name, posted].filter(Boolean).join(" · ")}
                </span>
              </span>
              <span className="myad-side">
                <span className="myad-price">{price(l.price_cents, CURRENCY_SYMBOL, true)}</span>
                <span className="myad-meta">
                  <span className="num">{viewsTxt}</span>
                  <span className={"myad-status st-" + (l.status ?? "active")}>
                    {STATUS_LABELS[l.status ?? "active"] ?? l.status}
                  </span>
                </span>
              </span>
            </Link>
          );
        })}
      </div>
    </section>
  );
}
