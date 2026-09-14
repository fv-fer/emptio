"use client";

import { Suspense, useEffect, useState } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { gwClient } from "@/lib/gateway";
import {
  BREADCRUMB_HOME, FORGOT_LINK, PASSWORD_NEW, PASSWORD_TOO_SHORT, RESET_DONE,
  RESET_FAILED, RESET_HINT, RESET_SUBMIT, RESET_TITLE, SIGN_IN,
} from "@emptio/i18n";

/** The other half of "I forgot my password": the page the reset link opens.
 *
 * It does NOT sign the person in. They set a password and then sign in with it,
 * which is how they end up with a token that carries the new token version — the
 * thing that keeps every session issued before the reset out.
 */
function ResetInner() {
  const token = useSearchParams().get("token") ?? "";
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [state, setState] = useState<"form" | "done" | "failed">("form");
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!token) setState("failed");
  }, [token]);

  async function submit() {
    setBusy(true);
    setError(null);
    try {
      await gwClient().resetPassword(token, password);
      setState("done");
    } catch (e) {
      setError((e as { serverMessage?: string }).serverMessage ?? RESET_FAILED);
    } finally {
      setBusy(false);
    }
  }

  const tooShort = password.length > 0 && password.length < 8;

  return (
    <div className="section" style={{ maxWidth: 520 }}>
      <nav className="breadcrumb" aria-label="Putanja">
        <Link href="/">{BREADCRUMB_HOME}</Link><span className="sep">/</span>
        <Link href="/auth">{SIGN_IN}</Link>
      </nav>
      <h1 style={{ marginBottom: 8 }}>{RESET_TITLE}</h1>

      {state === "done" ? (
        <>
          <p className="sale-banner" role="status">{RESET_DONE}</p>
          <Link href="/auth" className="btn btn-primary">{SIGN_IN}</Link>
        </>
      ) : state === "failed" ? (
        <>
          <p className="form-error show" role="alert">{RESET_FAILED}</p>
          <Link href="/forgot-password" className="btn btn-secondary">{FORGOT_LINK}</Link>
        </>
      ) : (
        <>
          <p className="meta" style={{ marginBottom: 18 }}>{RESET_HINT}</p>
          <form onSubmit={(e) => { e.preventDefault(); if (!tooShort && password) void submit(); }}
                style={{ display: "grid", gap: 12 }}>
            <label htmlFor="rp-new" className="meta">{PASSWORD_NEW}</label>
            <input id="rp-new" type="password" className="input" autoComplete="new-password" required
                   minLength={8} value={password} onChange={(e) => setPassword(e.target.value)} />
            {tooShort ? <span className="meta">{PASSWORD_TOO_SHORT}</span> : null}
            <button type="submit" className="btn btn-primary" disabled={busy || password.length < 8}>
              {busy ? "…" : RESET_SUBMIT}
            </button>
          </form>
        </>
      )}

      {error ? <p className="form-error show" role="alert" style={{ marginTop: 12 }}>{error}</p> : null}
    </div>
  );
}

export default function ResetPasswordPage() {
  return <Suspense><ResetInner /></Suspense>;
}
