"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useRef, useState } from "react";
import { ApiError } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import { AUTH_EVENT, sessionValid } from "@/lib/auth";
import {
  MESSAGE_CUSTOM_PLACEHOLDER, MESSAGE_OPEN_CONVERSATION, MESSAGE_SELLER_BUTTON,
  LISTING_MESSAGE_DISABLED, LISTING_RESERVED_MESSAGE, MESSAGE_SELLER_OPTIONS, MESSAGE_SIGN_IN_FIRST,
  OPENING_STATUS, SOMETHING_WENT_WRONG,
} from "@emptio/i18n";

/**
 * Message-seller flow: quick questions or a custom note, then the thread.
 *
 * `disabledReason` is set by the detail page when the listing is not on offer
 * any more (expired, paused, under review, removed): writing to a seller about
 * an ad that cannot be bought wastes both sides' time, so the button is
 * disabled AND says why. Threads that already exist keep working — the
 * conversations list is a separate screen and is not gated by this.
 */
export function MessageSeller({ listingId, sellerId, disabledReason }: { listingId: string; sellerId?: string; disabledReason?: string }) {
  const router = useRouter();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [option, setOption] = useState<string>(MESSAGE_SELLER_OPTIONS[0]);
  const [custom, setCustom] = useState("");
  const [signedIn, setSignedIn] = useState(false);
  // Somebody else holds this listing: the box is disabled and says so.
  //
  // It is its own request because the answer is VIEWER-shaped ("is the hold
  // mine?") and this page is a server component with no token to offer — the
  // same reason the report button has a route of its own. The server refuses the
  // write regardless of what is rendered here; this is the courtesy on top.
  const [frozenByOther, setFrozenByOther] = useState(false);
  const modalRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    let alive = true;
    gwClient().listingReservation(listingId)
      .then((st) => { if (alive) setFrozenByOther(st.state === "reserved" && !st.mine); })
      .catch(() => { /* unknown: let the send answer, which it does with a sentence */ });
    return () => { alive = false; };
  }, [listingId]);

  // Signed in = a token exists AND is not expired (a stale/expired token
  // must not enable the send button — the access JWT lives 15 minutes).
  useEffect(() => {
    const sync = () => setSignedIn(sessionValid());
    sync();
    window.addEventListener(AUTH_EVENT, sync);
    return () => window.removeEventListener(AUTH_EVENT, sync);
  }, []);

  // Modal keyboard support: move focus in on open, trap Tab, close on Escape.
  useEffect(() => {
    if (!open) return;
    const el = modalRef.current;
    if (!el) return;
    const focusables = () => Array.from(
      el.querySelectorAll<HTMLElement>('button, [href], input, select, textarea, [tabindex]:not([tabindex="-1"])'),
    ).filter((n) => !n.hasAttribute("disabled"));
    focusables()[0]?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") { setOpen(false); return; }
      if (e.key !== "Tab") return;
      const f = focusables();
      if (f.length === 0) return;
      const first = f[0];
      const last = f[f.length - 1];
      if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
      else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [open]);

  async function start() {
    // Belt and braces: never reach the API without a valid session, even if
    // the button state is somehow bypassed.
    if (!sessionValid()) { router.push("/auth"); return; }
    setBusy(true);
    setError(null);
    try {
      const body = custom.trim() || option;
      const gw = gwClient();
      let conv;
      try {
        conv = await gw.createConversation({ listing_id: listingId, seller_id: sellerId ?? "" });
      } catch (err) {
        // 409: conversation already exists for this listing — reuse it.
        // 401: session died between render and click — send the user to log in.
        if (err instanceof ApiError && err.status === 401) { router.push("/auth"); return; }
        if (!(err instanceof ApiError) || err.status !== 409) throw err;
        const existing = (await gw.conversations()).find((c) => c.listing_id === listingId);
        if (!existing) throw err;
        conv = existing;
      }
      if (body) await gw.sendMessage(conv.id, body);
      router.push("/messages?c=" + conv.id);
    } catch (e) {
      // The service's own sentence when there is one: "potvrdite e-poštu prije
      // slanja poruka" is the difference between a person confirming their
      // address and a person concluding the site is broken. The client has
      // already tried a token trade-in for exactly that refusal, so if it is
      // still here, the address really is unconfirmed.
      setError((e instanceof ApiError && e.serverMessage) || SOMETHING_WENT_WRONG);
    } finally {
      setBusy(false);
    }
  }

  if (disabledReason || frozenByOther) {
    return (
      <>
        <button className="btn btn-flat" type="button" disabled aria-disabled="true">
          {MESSAGE_SELLER_BUTTON}
        </button>
        <p className="meta" style={{ marginTop: 8 }}>
          {frozenByOther ? LISTING_RESERVED_MESSAGE : LISTING_MESSAGE_DISABLED}
        </p>
      </>
    );
  }

  return (
    <>
      <button className="btn btn-flat" onClick={() => setOpen(true)} disabled={busy}>
        {busy ? OPENING_STATUS : MESSAGE_SELLER_BUTTON}
      </button>
      <div className={"modal-backdrop" + (open ? " open" : "")} onClick={() => setOpen(false)}>
        <div className="modal" ref={modalRef} role="dialog" aria-modal="true" aria-label={MESSAGE_SELLER_BUTTON} onClick={(e) => e.stopPropagation()}>
          <h3 style={{ marginBottom: 14 }}>{MESSAGE_SELLER_BUTTON}</h3>
          <div style={{ display: "grid", gap: 10, marginBottom: 14 }}>
            {MESSAGE_SELLER_OPTIONS.map((o) => (
              <label key={o} className="radio-line">
                <input type="radio" name="q" checked={option === o} onChange={() => { setOption(o); setCustom(""); }} />
                {o}
              </label>
            ))}
          </div>
          <textarea
            value={custom}
            onChange={(e) => { setCustom(e.target.value); if (e.target.value) setOption(""); }}
            placeholder={MESSAGE_CUSTOM_PLACEHOLDER}
            rows={3}
            className="textarea"
            style={{ minHeight: 76 }}
          />
          <button className="btn btn-flat btn-block" style={{ marginTop: 14 }} onClick={() => void start()} disabled={busy || !signedIn || (!custom.trim() && !option)}>
            {MESSAGE_OPEN_CONVERSATION}
          </button>
          {error && <p className="err-msg show" role="alert" style={{ marginTop: 10, textAlign: "center" }}>{error}</p>}
          {!signedIn && (
            <Link href="/auth" className="meta underline" style={{ display: "block", marginTop: 10, textAlign: "center" }}>
              {MESSAGE_SIGN_IN_FIRST}
            </Link>
          )}
        </div>
      </div>
    </>
  );
}


