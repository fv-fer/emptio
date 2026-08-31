"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useState } from "react";
import { gwClient } from "@/lib/gateway";
import { sessionValid } from "@/lib/session";
import {
  MESSAGE_CUSTOM_PLACEHOLDER, MESSAGE_OPEN_CONVERSATION, MESSAGE_SELLER_BUTTON,
  MESSAGE_SELLER_OPTIONS, MESSAGE_SIGN_IN_FIRST, OPENING_STATUS,
} from "@emptio/i18n";

/** Message-seller flow: quick questions or a custom note, then the thread. */
export function MessageSeller({ listingId, sellerId }: { listingId: string; sellerId?: string }) {
  const router = useRouter();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [option, setOption] = useState<string>(MESSAGE_SELLER_OPTIONS[0]);
  const [custom, setCustom] = useState("");
  const [signedIn, setSignedIn] = useState(false);

  // Signed in = a token exists AND is not expired (a stale/expired token
  // must not enable the send button — the access JWT lives 15 minutes).
  useEffect(() => {
    const sync = () => setSignedIn(sessionValid());
    sync();
    window.addEventListener("emptio:auth", sync);
    return () => window.removeEventListener("emptio:auth", sync);
  }, []);

  async function start() {
    // Belt and braces: never reach the API without a valid session, even if
    // the button state is somehow bypassed.
    if (!sessionValid()) { router.push("/auth"); return; }
    setBusy(true);
    try {
      const body = custom.trim() || option;
      const gw = gwClient();
      let conv;
      try {
        conv = await gw.createConversation({ listing_id: listingId, seller_id: sellerId ?? "" });
      } catch (err) {
        // 409: conversation already exists for this listing — reuse it.
        // 401: session died between render and click — send the user to log in.
        if (!(err instanceof Error)) throw err;
        if (err.message.includes("401")) { router.push("/auth"); return; }
        if (!err.message.includes("409")) throw err;
        const existing = (await gw.conversations()).find((c) => c.listing_id === listingId);
        if (!existing) throw err;
        conv = existing;
      }
      if (body) await gw.sendMessage(conv.id, body);
      router.push("/messages?c=" + conv.id);
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      <button className="btn btn-flat" onClick={() => setOpen(true)} disabled={busy}>
        {busy ? OPENING_STATUS : MESSAGE_SELLER_BUTTON}
      </button>
      <div className={"modal-backdrop" + (open ? " open" : "")} onClick={() => setOpen(false)}>
        <div className="modal" role="dialog" aria-modal="true" aria-label={MESSAGE_SELLER_BUTTON} onClick={(e) => e.stopPropagation()}>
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


