"use client";

import { Suspense, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { gwClient, refreshSession } from "@/lib/gateway";
import { announceAuth } from "@/lib/auth";
import {
  BREADCRUMB_HOME, VERIFY_PAGE_CTA, VERIFY_PAGE_DONE, VERIFY_PAGE_FAILED,
  VERIFY_PAGE_TITLE, VERIFY_PAGE_WORKING,
} from "@emptio/i18n";

/** Where a mailed link lands.
 *
 * Two letters arrive here: the one that verifies a new address, and the one that
 * confirms a CHANGE of address (same endpoint, same result — opening the link is
 * what proves the address exists). It fires exactly once: a re-render or a
 * back-navigation must not spend the token twice, and the second attempt could
 * only ever answer "already used".
 */
function VerifyInner() {
  const token = useSearchParams().get("token") ?? "";
  const [state, setState] = useState<"working" | "done" | "failed">("working");
  const fired = useRef(false);

  useEffect(() => {
    if (fired.current) return;
    fired.current = true;
    if (!token) {
      setState("failed");
      return;
    }
    gwClient()
      .verifyEmail(token)
      .then(async () => {
        setState("done");
        // The access token in this browser still carries "address NOT
        // confirmed": that claim was minted before this click, and nothing else
        // re-reads it. Trading it in is what makes the next publish work —
        // without it the app congratulates the person and then refuses them for
        // up to fifteen minutes.
        await refreshSession();
        // The layout stays mounted across this navigation, so the banner above
        // has to be TOLD that the account changed — otherwise it keeps asking
        // for a confirmation that just happened.
        announceAuth();
      })
      .catch(() => setState("failed"));
  }, [token]);

  return (
    <div className="section" style={{ maxWidth: 620 }}>
      <nav className="breadcrumb" aria-label="Putanja">
        <Link href="/">{BREADCRUMB_HOME}</Link>
      </nav>
      <h1 style={{ marginBottom: 14 }}>{VERIFY_PAGE_TITLE}</h1>
      {state === "working" ? <p className="meta">{VERIFY_PAGE_WORKING}</p> : null}
      {state === "done" ? (
        <>
          <p className="sale-banner" role="status"><strong>{VERIFY_PAGE_DONE}</strong></p>
          <Link href="/" className="btn btn-primary">{VERIFY_PAGE_CTA}</Link>
        </>
      ) : null}
      {state === "failed" ? (
        <>
          <p className="form-error show" role="alert">{VERIFY_PAGE_FAILED}</p>
          {/* The way out of an expired link is a new one, and that lives in
              settings (or under the banner, which stays until it is done). */}
          <Link href="/account/settings" className="btn btn-secondary">{VERIFY_PAGE_CTA}</Link>
        </>
      ) : null}
    </div>
  );
}

export default function VerifyEmailPage() {
  return <Suspense><VerifyInner /></Suspense>;
}
