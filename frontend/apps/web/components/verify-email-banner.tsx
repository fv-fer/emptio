"use client";

import { useEffect, useState } from "react";
import { gwClient } from "@/lib/gateway";
import { AUTH_EVENT, sessionValid } from "@/lib/auth";
import {
  EMAIL_RESEND, EMAIL_RESENT, VERIFY_BANNER_BODY, VERIFY_BANNER_TITLE,
} from "@emptio/i18n";

/** "Potvrdite svoju e-poštu" — on every page, until it is done.
 *
 * It renders nothing for a signed-out visitor, for a verified account, and for
 * an account created through Google or Facebook (the provider already proved the
 * address). What is left is an e-mail signup that has not opened its link, which
 * is exactly who needs to see this: publishing a listing and messaging a seller
 * are refused until they do.
 *
 * The resend button is rate-limited on the server (once a minute, five a day);
 * a refusal is shown as the service's own sentence rather than a generic error,
 * because the sentence is what tells them to wait.
 */
export function VerifyEmailBanner() {
  const [state, setState] = useState<"hidden" | "shown" | "sent">("hidden");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // Re-checked on every auth event, not only on mount: the root layout does NOT
  // remount between client-side navigations, so a banner that asked once would
  // keep whatever answer it got while the visitor was still signed out — which is
  // exactly how this was found (sign in, no banner; reload, banner).
  useEffect(() => {
    if (typeof window === "undefined") return;
    let alive = true;
    const check = () => {
      if (!sessionValid()) {
        setState("hidden");
        return;
      }
      gwClient()
        .me()
        .then((u) => { if (alive) setState(u.email_verified === false ? "shown" : "hidden"); })
        .catch(() => { if (alive) setState("hidden"); });
    };
    check();
    window.addEventListener(AUTH_EVENT, check);
    return () => { alive = false; window.removeEventListener(AUTH_EVENT, check); };
  }, []);

  if (state === "hidden") return null;

  async function resend() {
    setBusy(true);
    setError(null);
    try {
      await gwClient().resendVerification();
      setState("sent");
    } catch (e) {
      setError((e as { serverMessage?: string }).serverMessage ?? VERIFY_BANNER_BODY);
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="verify-banner" role="status">
      <div>
        <strong>{VERIFY_BANNER_TITLE}</strong>
        <span className="meta">{state === "sent" ? EMAIL_RESENT : VERIFY_BANNER_BODY}</span>
      </div>
      {state === "sent" ? null : (
        <button type="button" className="btn btn-xs btn-primary" disabled={busy} onClick={() => void resend()}>
          {busy ? "…" : EMAIL_RESEND}
        </button>
      )}
      {error ? <span className="meta">{error}</span> : null}
    </div>
  );
}
