"use client";

import { useCallback, useEffect, useState } from "react";
import { ApiError } from "@emptio/api";
import type { ListingReservationState, Reservation, ReservationInbox, ReservationOption } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import { sessionValid } from "@/lib/auth";
import {
  RESERVATION_ACCEPT, RESERVATION_CANCEL, RESERVATION_DECLINE,
  RESERVATION_HELD_BY_OTHER, RESERVATION_IS_ASKING, RESERVATION_IS_HOLDING,
  RESERVATIONS_PENDING, RESERVE_ASK, RESERVE_CTA, RESERVE_DAYS_LABEL, RESERVE_ERROR, RESERVE_EXPLAIN,
  RESERVE_FREE, RESERVE_PICK_CANCEL, RESERVE_SIGNED_OUT, RESERVE_TTL_HINT, RESERVE_WITHDRAW,
  RESERVED_TO_YOU_UNTIL,
  RESERVED_UNTIL, dayWord, formatDate,
} from "@emptio/i18n";

/** The reservation strip in a chat thread, right under the other person's name.
 *
 * It is HERE, and not on the listing page, because a reservation IS a
 * negotiation: the buyer asks, the seller answers, and the two of them then
 * arrange the handover — all of which happens in the conversation. Putting the
 * button on the listing page asked somebody to make a promise in a room where
 * nobody could answer.
 *
 * What it shows depends on who is looking, and the two sides are asymmetric:
 *
 *   a buyer         the day picker → "Zatraži rezervaciju"
 *   a buyer waiting "Zahtjev čeka odgovor prodavatelja" + "Povuci zahtjev"
 *   the holder      "Rezervirano vama do <date>"
 *   another buyer   "Rezervirano do <date>" (they cannot even be in this thread
 *                   for that listing — the freeze refuses to open one — but a
 *                   thread from before the hold says so instead of nothing)
 *   the seller      the ask from THIS counterpart, with Prihvati / Odbij, or
 *                   "Otkaži rezervaciju" while they are the one holding it —
 *                   and NOTHING when this thread has neither
 *
 * The seller's strip is filtered to this conversation's counterpart on purpose:
 * the API's inbox is per listing, and a seller with three threads about one ad
 * must not see the same two strangers' asks in all three. */
export function ChatReservation({
  listingId,
  counterpartId,
  closed,
  viewerIsSeller,
}: {
  listingId: string;
  /** The OTHER participant: the buyer's asks are the seller's to answer and
   *  vice versa. */
  counterpartId?: string;
  /** A listing that is not on offer any more (sold, expired, removed): nothing
   *  can be asked for, and the banner on the listing page already says why. */
  closed?: boolean;
  /** The viewer owns the listing this thread is about.
   *
   *  The two halves are not two views of one thing. The picker is a BUYER asking
   *  the seller for a hold, so it must never reach the seller: the service
   *  refuses the write outright ("ne možete rezervirati vlastiti oglas"), and a
   *  button that is a guaranteed refusal on your own ad is the interface lying
   *  about what it can do. The copy agrees — every sentence in the buyer's half
   *  speaks about the seller in the third person, which reads as somebody else
   *  when the person reading it is the seller. */
  viewerIsSeller?: boolean;
}) {
  const [state, setState] = useState<ListingReservationState | null>(null);
  const [mine, setMine] = useState<Reservation | null>(null);
  const [options, setOptions] = useState<ReservationOption[]>([]);
  const [days, setDays] = useState<number | null>(null);
  const [picking, setPicking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [signedIn, setSignedIn] = useState(false);

  useEffect(() => {
    if (typeof window === "undefined") return;
    setSignedIn(sessionValid());
  }, []);

  /** The server's answer, read back. Two requests, so one retry: the gateway
   *  rate-limits per IP and a page that fires a burst can have one of them
   *  refused — a refusal is not an answer, and dropping it is what left the
   *  strip showing the ask it had just seen accepted. */
  const refresh = useCallback(async () => {
    for (let attempt = 0; attempt < 2; attempt++) {
      try {
        const st = await gwClient().listingReservation(listingId);
        setState(st);
        // The seller's half comes from the listing's inbox, narrowed to the
        // person on the other side of THIS thread: the inbox is per listing, and
        // a seller with three threads about one ad must not read the same two
        // strangers' asks in all three.
        //
        // Only the SELLER asks for it. It is the seller's list — the service
        // gates it on ownership — so a buyer calling it is a request that can
        // only be refused, once per refresh, on every thread they open.
        const box: ReservationInbox = !viewerIsSeller
          ? { active: null, requests: [] }
          : await gwClient().reservationInbox(listingId);
        const all = [box.active, ...box.requests].filter((r): r is Reservation => Boolean(r));
        setMine(all.find((r) => r.buyer_id === counterpartId) ?? null);
        return;
      } catch {
        if (attempt === 0) await new Promise((r) => setTimeout(r, 500));
      }
    }
  }, [listingId, counterpartId, viewerIsSeller]);

  useEffect(() => { void refresh(); }, [refresh]);

  useEffect(() => {
    if (!picking) return;
    void gwClient().reservationOptions().then(setOptions).catch(() => setOptions([]));
  }, [picking]);

  /** One action: call it, apply the SERVER's own payload, then reconcile.
   *
   * The immediate update comes from the response rather than from a follow-up
   * read, because the endpoint already returns the row it just wrote — and the
   * background `refresh()` is then a reconciliation instead of the only thing
   * standing between the person and a stale strip. */
  const act = async (fn: () => Promise<Reservation>, apply: (r: Reservation) => void) => {
    setBusy(true);
    setError("");
    try {
      const res = await fn();
      apply(res);
      setPicking(false);
      setDays(null);
      // The strip updates from the response itself, and a background
      // reconciliation follows. `router.refresh()` is deliberately NOT called:
      // this page shows nothing else that a reservation changes, and asking the
      // server to re-render the whole route re-mounts this component — which
      // threw the fresh state away and made a chat action take a second and a
      // half to show up.
      void refresh();
    } catch (err) {
      setError(messageFor(err));
    } finally {
      setBusy(false);
    }
  };

  const applyRequest = (r: Reservation) =>
    setState((cur) => (cur ? { ...cur, my_request: { id: r.id, status: r.status, days: r.days, ends_at: r.ends_at } } : cur));
  const clearRequest = () => setState((cur) => (cur ? { ...cur, my_request: null } : cur));

  if (!state) return null;

  const held = state.state === "reserved" && Boolean(state.reserved_until);
  const heldDate = formatDate(state.reserved_until);
  const holderIsMe = Boolean(state.mine);
  // The strip the SELLER sees: the ask or the hold that belongs to this thread.
  const sellerAsk = mine?.status === "requested" ? mine : null;
  const sellerHold = mine?.status === "active" ? mine : null;

  if (sellerAsk || sellerHold) {
    return (
      <div className="chat-resv" role="region" aria-label={RESERVATIONS_PENDING}>
        <span className="chat-resv-text">
          {sellerAsk
            ? RESERVATION_IS_ASKING.replace("{days}", `${sellerAsk.days} ${dayWord(sellerAsk.days)}`)
            : `${RESERVATION_IS_HOLDING} ${heldDate}`}
        </span>
        <span className="chat-resv-actions">
          {sellerAsk ? (
            <>
              <button type="button" className="btn btn-primary btn-sm" disabled={busy}
                onClick={() => void act(() => gwClient().acceptReservation(listingId, sellerAsk.id), setMine)}>
                {RESERVATION_ACCEPT}
              </button>
              <button type="button" className="btn btn-ghost btn-sm" disabled={busy}
                onClick={() => void act(() => gwClient().declineReservation(listingId, sellerAsk.id), () => setMine(null))}>
                {RESERVATION_DECLINE}
              </button>
            </>
          ) : null}
          {sellerHold ? (
            <button type="button" className="btn btn-ghost btn-sm" disabled={busy}
              onClick={() => void act(() => gwClient().cancelReservation(listingId, sellerHold.id), () => setMine(null))}>
              {RESERVATION_CANCEL}
            </button>
          ) : null}
        </span>
        {error ? <span className="chat-resv-err" role="alert">{error}</span> : null}
      </div>
    );
  }

  // The buyer's strip.
  const asked = state.my_request?.status === "requested";

  // A seller with nothing to answer in THIS thread gets no strip at all. Their
  // whole half is the answer strip above — the ask from this person, or the hold
  // this person is sitting on — so falling through to the buyer's half would
  // hand the owner of the listing a "Rezerviraj" button (a refusal, see the prop)
  // and a paragraph about what the seller does with a request.
  if (viewerIsSeller) return null;

  return (
    <div className="chat-resv" role="region" aria-label={RESERVED_UNTIL}>
      <span className="chat-resv-text">
        {held && holderIsMe ? (
          <><strong>{RESERVED_TO_YOU_UNTIL} {heldDate}</strong></>
        ) : held ? (
          <>{RESERVED_UNTIL} <strong>{heldDate}</strong> — {RESERVATION_HELD_BY_OTHER}</>
        ) : asked ? (
          <>{RESERVATIONS_PENDING}</>
        ) : (
          <>{RESERVE_EXPLAIN}</>
        )}
      </span>

      <span className="chat-resv-actions">
        {asked && state.my_request ? (
          <button type="button" className="btn btn-ghost btn-sm" disabled={busy}
            onClick={() => void act(() => gwClient().cancelReservation(listingId, state.my_request!.id), clearRequest)}>
            {RESERVE_WITHDRAW}
          </button>
        ) : null}

        {!held && !asked && !closed ? (
          !signedIn ? (
            <a className="btn btn-secondary btn-sm" href={"/auth?next=" + encodeURIComponent("/messages")}>
              {RESERVE_CTA}
            </a>
          ) : picking ? (
            <>
              <span className="chat-resv-days" role="radiogroup" aria-label={RESERVE_DAYS_LABEL}>
                {options.map((o) => (
                  <button key={o.days} type="button" role="radio" aria-checked={days === o.days}
                    className={"resv-day" + (days === o.days ? " sel" : "")}
                    onClick={() => setDays(o.days)}>
                    <span className="num">{o.days} {dayWord(o.days)}</span>
                    <span className="meta">{o.price_cents > 0 ? (o.price_cents / 100).toFixed(2) + " €" : RESERVE_FREE}</span>
                  </button>
                ))}
              </span>
              <button type="button" className="btn btn-primary btn-sm" disabled={busy || days === null}
                onClick={() => void act(() => gwClient().requestReservation(listingId, days ?? 1), applyRequest)}>
                {RESERVE_ASK}
              </button>
              <button type="button" className="btn btn-ghost btn-sm" onClick={() => { setPicking(false); setDays(null); }}>
                {RESERVE_PICK_CANCEL}
              </button>
            </>
          ) : (
            <button type="button" className="btn btn-secondary btn-sm" onClick={() => setPicking(true)}>
              {RESERVE_CTA}
            </button>
          )
        ) : null}

        {/* The 48-hour hint belongs to an ASK, not to a hold: once the seller
            has accepted, nothing is going to expire unanswered — the deadline is
            the promise, and it is already on screen. */}
        {asked ? <span className="meta">{RESERVE_TTL_HINT}</span> : null}
        {!signedIn ? <span className="meta">{RESERVE_SIGNED_OUT}</span> : null}
      </span>

      {error ? <span className="chat-resv-err" role="alert">{error}</span> : null}
    </div>
  );
}

/** The sentence to show for a refused action. The server's own words win: a 409
 *  about a listing that has just been sold, an ask that already exists and the
 *  pending cap each have a sentence written for the person reading it. */
function messageFor(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.serverCode === "listing_reserved") return RESERVATION_HELD_BY_OTHER;
    if (err.status === 409 && err.serverMessage) return err.serverMessage;
    if (err.status === 400 && err.serverMessage) return err.serverMessage;
  }
  return RESERVE_ERROR;
}
