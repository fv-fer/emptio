"use client";

import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import Link from "next/link";
import type { Listing } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import { sessionValid } from "@/lib/auth";
import { hrefFor } from "@/lib/search-params";
import { ListingCard } from "@/components/listing-card";
import { readViewedIds } from "@/lib/viewed-local";
import {
  LISTING_ROW_NEXT, LISTING_ROW_PREV, RECENTLY_VIEWED_HEADING, SIMILAR_HEADING, SIMILAR_SEE_MORE,
} from "@emptio/i18n";

/**
 * CardRail is a row's slider: four cards across, the rest a scroll away.
 *
 * Both rows are capped at twelve by the endpoints they call, and the wrapping
 * grid they used to sit in turned those twelve into three rows of postage
 * stamps — the row stopped being a row. The arrows are buttons rather than a
 * bare scrollbar because a rail whose only affordance is a scrollbar is one
 * nobody scrolls with a mouse; each appears only on the side there is still
 * something to see, which is also what keeps a row of four looking finished.
 */
function CardRail({ label, children }: { label: string; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  // Both true until the first measurement: no arrows on a row that fits.
  const [atStart, setAtStart] = useState(true);
  const [atEnd, setAtEnd] = useState(true);

  const sync = useCallback(() => {
    const el = ref.current;
    if (!el) return;
    const max = el.scrollWidth - el.clientWidth;
    setAtStart(el.scrollLeft <= 1);
    setAtEnd(el.scrollLeft >= max - 1);
  }, []);

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    sync();
    // The rail's own width is what decides whether there is overflow, and it
    // changes with the window — so this is watched rather than measured once.
    const ro = new ResizeObserver(sync);
    ro.observe(el);
    return () => ro.disconnect();
  }, [sync]);

  // One "page" is one rail width, which is exactly four cards (see .card-rail),
  // so a click lands on a snap point instead of between two cards.
  const page = (dir: -1 | 1) => {
    const el = ref.current;
    if (el) el.scrollBy({ left: dir * el.clientWidth, behavior: "smooth" });
  };

  return (
    <div className="rail-wrap">
      {atStart ? null : (
        <button type="button" className="rail-btn rail-prev" aria-label={LISTING_ROW_PREV} onClick={() => page(-1)}>
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" aria-hidden="true">
            <path d="m14.5 5.5-7 6.5 7 6.5" />
          </svg>
        </button>
      )}
      {atEnd ? null : (
        <button type="button" className="rail-btn rail-next" aria-label={LISTING_ROW_NEXT} onClick={() => page(1)}>
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" aria-hidden="true">
            <path d="m9.5 5.5 7 6.5-7 6.5" />
          </svg>
        </button>
      )}
      <div className="card-rail" ref={ref} onScroll={sync} role="group" aria-label={label}>
        {children}
      </div>
    </div>
  );
}

/**
 * The two rows under a listing: "Slični oglasi" and "Nedavno pregledano".
 *
 * One component renders both because they arrive together and must not pop in
 * one after the other — and because both hide themselves when they would be
 * empty, which is a decision better made in one place than twice.
 *
 * The similar row is a public read (the same index the search page uses). The
 * recently-viewed row is the viewer's own: signed in it comes from
 * `/me/viewed?full=1`, signed out from the ids this browser kept in
 * localStorage, resolved in ONE bounded request rather than one per card.
 */
export function ListingRows({
  listingId,
  categoryId,
  filtersForMore,
}: {
  listingId: string;
  categoryId: string;
  /** The "vidi više" target: the same category, so the person lands on a page
   *  they can narrow further (and set a reminder on). */
  filtersForMore?: Record<string, string>;
}) {
  const [similar, setSimilar] = useState<Listing[] | null>(null);
  const [viewed, setViewed] = useState<Listing[]>([]);

  useEffect(() => {
    let alive = true;
    const gw = gwClient();

    gw.similarListings(listingId)
      .then((items) => { if (alive) setSimilar(items); })
      .catch(() => { if (alive) setSimilar([]); });

    (async () => {
      try {
        if (sessionValid()) {
          const items = await gw.viewedFull(12);
          if (alive) setViewed(items);
          return;
        }
        // Anonymous: the ids are this browser's own, and the cards come from
        // the public browse endpoint in one call.
        const ids = readViewedIds().filter((id) => id !== listingId).slice(0, 12);
        const items = ids.length > 0 ? await gw.listingsByIds(ids) : [];
        if (alive) setViewed(items);
      } catch {
        if (alive) setViewed([]);
      }
    })();

    return () => { alive = false; };
  }, [listingId]);

  // The current listing is never in its own rows.
  const recent = viewed.filter((l) => l.id !== listingId);
  const similarRow = (similar ?? []).filter((l) => l.id !== listingId);

  if (similarRow.length === 0 && recent.length === 0) return null;

  return (
    <>
      {similarRow.length > 0 ? (
        <section className="listing-row" aria-label={SIMILAR_HEADING}>
          <div className="row-head">
            <h2>{SIMILAR_HEADING}</h2>
            <Link className="row-more" href={hrefFor({ ...(filtersForMore ?? { category_id: categoryId }) }, {})}>
              {SIMILAR_SEE_MORE}
            </Link>
          </div>
          <CardRail label={SIMILAR_HEADING}>
            {similarRow.map((l) => <ListingCard key={l.id} listing={l} />)}
          </CardRail>
        </section>
      ) : null}

      {recent.length > 0 ? (
        <section className="listing-row" aria-label={RECENTLY_VIEWED_HEADING}>
          {/* No "vidi više": the full history is a profile page's job, and
              nobody wants a page of their own browsing. */}
          <div className="row-head">
            <h2>{RECENTLY_VIEWED_HEADING}</h2>
          </div>
          <CardRail label={RECENTLY_VIEWED_HEADING}>
            {recent.map((l) => <ListingCard key={l.id} listing={l} />)}
          </CardRail>
        </section>
      ) : null}
    </>
  );
}
