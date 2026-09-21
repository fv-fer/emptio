"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { price } from "@emptio/api";
import type { ConfirmedSale, Listing, ListingState, RemovalQuota } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import { sessionValid } from "@/lib/auth";
import { EditListingDialog } from "@/components/edit-listing-dialog";
import { ListingActions } from "@/components/listing-actions";
import { SaleCelebration } from "@/components/sale-celebration";
import { SoldDialog } from "@/components/sold-dialog";
import {
  CURRENCY_SYMBOL, daysLabel, EXPIRED_ON, EXPIRES_TODAY, MY_ADS_EMPTY, MY_ADS_EMPTY_CTA,
  MY_ADS_HEADING, NEVER_EXPIRES, PAUSED_UNTIL, REMOVED_ON, RENEW_LISTING, RESERVED_UNTIL,
  RESERVATIONS_HEADING,
  SALE_AWAITING_CONFIRM, SALE_VERIFIED_ON, SOLD_GRACE_HINT, SOLD_ON, STATE_ACTIVE, STATE_EXPIRED,
  STATE_FILTER_ALL, STATE_PAUSED, STATE_REMOVED, STATE_RESERVED, STATE_SOLD, STATE_SUSPENDED,
  SUSPENDED_REASON, SUSPENDED_SINCE, VIEWS_COUNT, VIEWS_COUNT_ONE, formatDateShort,
} from "@emptio/i18n";

/** Every state a row can be in, in the order the filter chips show them.
 *  `reserved` is here because it is a state a SELLER sees on their own ad — the
 *  ad is on the board and somebody holds it — and a chip that cannot be reached
 *  would leave those rows under "Svi" only. */
const STATE_LABELS: Record<ListingState, string> = {
  active: STATE_ACTIVE,
  reserved: STATE_RESERVED,
  sold: STATE_SOLD,
  expired: STATE_EXPIRED,
  paused: STATE_PAUSED,
  suspended: STATE_SUSPENDED,
  removed: STATE_REMOVED,
};
const FILTER_ORDER: ListingState[] =
  ["active", "reserved", "sold", "paused", "suspended", "expired", "removed"];

// Dates in these rows are all "day + month" — the year is implied by the ad
// being on this screen at all — so they share one helper with every other date
// in the app instead of formatting themselves.
const hr = (iso?: string | null) => formatDateShort(iso);

/** The most recent confirmation in a page of them. */
function newestOf(sales: ConfirmedSale[]): ConfirmedSale {
  return sales.reduce((a, b) => (a.confirmed_at > b.confirmed_at ? a : b));
}

/** The countdown line under a listing title — the whole point of the ask
 *  ("show how much time is left on each listing").
 *
 *  The number is the SERVER's (`days_left`, rounded up) and the wording only
 *  formats it: a device with a wrong clock cannot make an expired ad look
 *  live, and an unlimited listing says so instead of showing a fake date. */
function countdown(l: Listing): { text: string; tone: "calm" | "soon" | "done" } {
  const state = l.state ?? l.status ?? "active";
  switch (state) {
    case "active": {
      if (l.days_left == null) return { text: NEVER_EXPIRES, tone: "calm" };
      if (l.days_left <= 0) return { text: daysLabel(0), tone: "done" };
      // Inside the last day the exact number stops being useful: "istječe
      // danas" is what the seller needs to know.
      if (l.days_left === 1) return { text: EXPIRES_TODAY, tone: "soon" };
      return { text: "još " + daysLabel(l.days_left), tone: l.days_left <= 7 ? "soon" : "calm" };
    }
    case "reserved":
      // The seller has accepted a hold: the ad is still theirs and still on the
      // board, and the line says until when.
      return { text: `${RESERVED_UNTIL} ${hr(l.reserved_until)}`, tone: "calm" };
    case "paused":
      return { text: `${PAUSED_UNTIL} ${hr(l.paused_until)}`, tone: "calm" };
    case "suspended":
      return { text: `${SUSPENDED_SINCE} ${hr(l.suspended_at)}`, tone: "done" };
    case "sold":
      // While the 24 h grace runs the ad is still in the search index, and the
      // line says so: "Prodano 3. rujna · u oglasniku još 24 h".
      return {
        text: [SOLD_ON + " " + hr(l.sold_at), l.visible_until && new Date(l.visible_until) > new Date() ? SOLD_GRACE_HINT : ""]
          .filter(Boolean).join(" · "),
        tone: "calm",
      };
    case "expired":
      return { text: `${EXPIRED_ON} ${hr(l.expires_at)}`, tone: "done" };
    case "removed":
      return { text: `${REMOVED_ON} ${hr(l.updated_at)}`, tone: "done" };
    default:
      return { text: "", tone: "calm" };
  }
}

/** "Moji oglasi" (account page): the signed-in seller's own listings, newest
 * first, each with its unique-view count (the backend counts each person once —
 * only the owner ever sees these counters), its state, the countdown on its
 * duration, and the actions the server would actually accept.
 *
 *  A confirmed sale is shown ON the sold listing it belongs to — "Potvrđena
 *  prodaja · 3. rujna" — rather than as a second list of its own: it is a fact
 *  about that ad, and a separate section made the page show the same listing
 *  twice.
 *
 * The chips default to "Svi" on purpose: nothing hides behind a tab, and the
 * countdown is the first thing the seller sees. */
export function MyAds() {
  const [listings, setListings] = useState<Listing[] | null>(null);
  const [filter, setFilter] = useState<ListingState | "all">("all");
  const [editing, setEditing] = useState<Listing | null>(null);
  const [selling, setSelling] = useState<Listing | null>(null);
  const [quota, setQuota] = useState<RemovalQuota | null>(null);
  const [celebrating, setCelebrating] = useState<ConfirmedSale | null>(null);
  // The newest confirmation this page has already accounted for, in a ref so the
  // interval closure always reads the current value without restarting, plus
  // whether the baseline poll has happened at all.
  const seenAt = useRef("");
  const primed = useRef(false);

  useEffect(() => {
    if (typeof window === "undefined") return;
    if (!sessionValid()) {
      return; // no session — keep null so nothing renders
    }
    let alive = true;
    gwClient()
      .myListings()
      .then((l) => { if (alive) setListings(l); })
      .catch(() => { if (alive) setListings(null); }); // dead/expired session or backend hiccup → hide
    // The take-down quota is read here rather than per row: it is one number for
    // the seller, and the remove button shows it so the limit is a fact rather
    // than a surprise conflict.
    gwClient()
      .removalQuota()
      .then((q) => { if (alive) setQuota(q); })
      .catch(() => { /* the remove button simply omits the count */ });
    return () => { alive = false; };
  }, []);

  // The buyer confirms in the chat, usually while the seller is sitting on this
  // page: so it polls for confirmations it has not seen yet, refreshes the rows
  // when one lands (the badge on the sold row IS the record of it — there is no
  // second list to keep in step), and pops the confetti once.
  //
  // The FIRST successful poll is history, not news — that is what stops a reload
  // from celebrating sales confirmed while the seller was away. An empty history
  // is the case that has to be handled separately: it leaves no timestamp to
  // compare against, so the next confirmation is news by definition rather than
  // being mistaken for the baseline (which is how the very first sale of a new
  // seller used to be swallowed).
  useEffect(() => {
    if (typeof window === "undefined") return;
    if (!sessionValid()) return;
    let alive = true;
    const poll = async () => {
      try {
        const sales = await gwClient().mySales(primed.current && seenAt.current ? seenAt.current : undefined);
        if (!alive) return;
        if (!primed.current) {
          primed.current = true;
          if (sales.length > 0) seenAt.current = newestOf(sales).confirmed_at;
          return;
        }
        if (sales.length === 0) return;
        const newest = newestOf(sales);
        seenAt.current = newest.confirmed_at;
        setCelebrating(newest);
        window.setTimeout(() => { if (alive) setCelebrating(null); }, 4000);
        const fresh = await gwClient().myListings();
        if (alive) setListings(fresh);
      } catch {
        /* signed out or a hiccup: try again on the next tick */
      }
    };
    void poll();
    const id = window.setInterval(() => void poll(), 8000);
    return () => { alive = false; window.clearInterval(id); };
  }, []);

  const counts = useMemo(() => {
    const out: Record<string, number> = {};
    for (const l of listings ?? []) {
      const s = l.state ?? l.status ?? "active";
      out[s] = (out[s] ?? 0) + 1;
    }
    return out;
  }, [listings]);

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

  const visible = filter === "all" ? listings : listings.filter((l) => (l.state ?? l.status) === filter);

  /** Apply a transition's response in place: the server's payload is the
   *  truth about the row, so no refetch and no optimistic guessing. */
  const replace = (updated: Listing) =>
    setListings((cur) => (cur ?? []).map((l) => (l.id === updated.id ? updated : l)));

  return (
    <section aria-label={MY_ADS_HEADING}>
      <SaleCelebration sale={celebrating} />

      <div className="row-between" style={{ marginBottom: 12 }}>
        <h2>{MY_ADS_HEADING}</h2>
        <span className="meta num">{listings.length}</span>
      </div>

      <div className="myad-filters" role="tablist" aria-label={MY_ADS_HEADING}>
        <button type="button" role="tab" aria-selected={filter === "all"}
          className={"chip pick" + (filter === "all" ? " sel" : "")} onClick={() => setFilter("all")}>
          {STATE_FILTER_ALL} <span className="num">{listings.length}</span>
        </button>
        {FILTER_ORDER.filter((s) => counts[s]).map((s) => (
          <button key={s} type="button" role="tab" aria-selected={filter === s}
            className={"chip pick" + (filter === s ? " sel" : "")} onClick={() => setFilter(s)}>
            {STATE_LABELS[s]} <span className="num">{counts[s]}</span>
          </button>
        ))}
      </div>

      <div className="myads">
        {visible.map((l) => {
          const state = (l.state ?? l.status ?? "active") as ListingState;
          const views = typeof l.views === "number" ? l.views : 0;
          const viewsTxt = `${views} ${views === 1 ? VIEWS_COUNT_ONE : VIEWS_COUNT}`;
          const cd = countdown(l);
          return (
            <article key={l.id} className={"myad-row st-" + state}>
              <Link href={"/listing/" + l.id} className="myad-thumb" aria-label={l.title}>
                {l.image_urls?.[0] ? (
                  // eslint-disable-next-line @next/next/no-img-element
                  <img src={l.image_urls[0]} alt="" />
                ) : (
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.4" aria-hidden="true">
                    <rect x="3.5" y="7" width="17" height="12" rx="2.5" /><path d="M9 7l1.2-2h3.6L15 7" /><circle cx="12" cy="13" r="3.2" />
                  </svg>
                )}
              </Link>
              <div className="myad-main">
                <Link href={"/listing/" + l.id} className="myad-title">{l.title}</Link>
                <span className="myad-meta">
                  <span className={"myad-status st-" + state}>{STATE_LABELS[state] ?? state}</span>
                  <span className={"myad-countdown tone-" + cd.tone}>{cd.text}</span>
                </span>
                {state === "suspended" && l.suspension_reason ? (
                  <span className="myad-reason">{SUSPENDED_REASON}: {l.suspension_reason}</span>
                ) : null}
                {state === "sold" && l.sold_to_user_id && !l.sale_confirmed_at ? (
                  // The seller is waiting on somebody: saying so is kinder than
                  // leaving them wondering whether the message went out.
                  <span className="myad-pending">{SALE_AWAITING_CONFIRM}</span>
                ) : null}
                {state === "sold" && l.sale_confirmed_at ? (
                  // The verified sale, on the listing it belongs to.
                  <span className="myad-pending ok">
                    {SALE_VERIFIED_ON} · {hr(l.sale_confirmed_at)}
                  </span>
                ) : null}
                {state === "expired" ? (
                  <span className="myad-meta">{RENEW_LISTING} →</span>
                ) : null}
                {/* Something is waiting for an answer. The count comes from the
                    seller's OWN read (/me/listings) — a public payload never
                    carries it — and the link is the listing page, where the
                    panel answers what to do about it. */}
                {l.reservation_count ? (
                  // The count comes from the seller's OWN read (/me/listings) — a
                  // public payload never carries it. The link goes to the
                  // MESSAGES, not to the listing: a reservation is answered in
                  // the thread it was asked in, and that is where the strip is.
                  <Link href="/messages" className="myad-pending">
                    {RESERVATIONS_HEADING} ({l.reservation_count}) →
                  </Link>
                ) : null}
              </div>
              <div className="myad-side">
                <span className="myad-price">{price(l.price_cents, CURRENCY_SYMBOL, true)}</span>
                <span className="myad-meta"><span className="num">{viewsTxt}</span></span>
                {l.duration_days === 0 ? <span className="myad-meta">{NEVER_EXPIRES}</span> : null}
              </div>
              <ListingActions
                listing={l}
                onChanged={replace}
                onEdit={() => setEditing(l)}
                onSold={() => setSelling(l)}
                quota={quota}
              />
            </article>
          );
        })}
      </div>

      {editing ? (
        <EditListingDialog
          listing={editing}
          onClose={() => setEditing(null)}
          onSaved={(updated) => { replace(updated); setEditing(null); }}
        />
      ) : null}

      {selling ? (
        <SoldDialog
          listing={selling}
          onClose={() => setSelling(null)}
          onSold={(updated) => { replace(updated); setSelling(null); }}
        />
      ) : null}
    </section>
  );
}
