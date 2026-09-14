"use client";

import { useState } from "react";
import Link from "next/link";
import { gwClient } from "@/lib/gateway";
import {
  BREADCRUMB_HOME, EMAIL_PLACEHOLDER, FORGOT_HINT, FORGOT_LINK, FORGOT_SENT,
  FORGOT_SUBMIT, FORGOT_TITLE, SIGN_IN,
} from "@emptio/i18n";

/** "I forgot my password."
 *
 * The answer looks the same whether or not the address has an account — the
 * wording says so ("ako ta adresa postoji…"), because that is exactly true: the
 * endpoint always answers 202 and never tells the browser which case it was.
 * Sending the request twice is harmless and honest; the service rate-limits it.
 */
export default function ForgotPasswordPage() {
  const [email, setEmail] = useState("");
  const [busy, setBusy] = useState(false);
  const [sent, setSent] = useState(false);

  async function submit() {
    setBusy(true);
    try {
      await gwClient().forgotPassword(email.trim());
    } catch {
      // Even a transport failure is answered with the same sentence: a different
      // one for a failure and a success would leak which addresses exist.
    } finally {
      // Then the form is replaced by the same sentence either way.
      setSent(true);
      setBusy(false);
    }
  }

  return (
    <div className="section" style={{ maxWidth: 520 }}>
      <nav className="breadcrumb" aria-label="Putanja">
        <Link href="/">{BREADCRUMB_HOME}</Link><span className="sep">/</span>
        <Link href="/auth">{SIGN_IN}</Link>
      </nav>
      <h1 style={{ marginBottom: 8 }}>{FORGOT_TITLE}</h1>

      {sent ? (
        <p className="sale-banner" role="status">{FORGOT_SENT}</p>
      ) : (
        <>
          <p className="meta" style={{ marginBottom: 18 }}>{FORGOT_HINT}</p>
          <form
            onSubmit={(e) => { e.preventDefault(); if (email.trim()) void submit(); }}
            style={{ display: "grid", gap: 12 }}
          >
            <label htmlFor="fp-email" className="meta">{FORGOT_LINK.replace("?", "")}</label>
            <input id="fp-email" type="email" className="input" autoComplete="email" required
                   placeholder={EMAIL_PLACEHOLDER} value={email}
                   onChange={(e) => setEmail(e.target.value)} />
            <button type="submit" className="btn btn-primary" disabled={busy || !email.trim()}>
              {busy ? "…" : FORGOT_SUBMIT}
            </button>
          </form>
        </>
      )}

      <p className="meta" style={{ marginTop: 18 }}>
        <Link href="/auth" className="underline">{SIGN_IN}</Link>
      </p>
    </div>
  );
}
