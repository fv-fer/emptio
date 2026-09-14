"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useState } from "react";
import { gwClient } from "@/lib/gateway";
import { ApiError } from "@emptio/api";
import { announceAuth, storeTokens } from "@/lib/auth";
import { providerAccessToken, providerConfigured } from "@/lib/providers";
import {
  ACCOUNT_TYPE_LABELS, AUTH_BAD_CREDENTIALS, AUTH_DEBUG_ENDPOINT_PREFIX,
  AUTH_DEBUG_REGISTER_RESULT, AUTH_DISPLAY_NAME_LABEL, AUTH_EMAIL_ERROR,
  AUTH_EMAIL_LABEL, AUTH_EYEBROW, AUTH_GOOGLE, AUTH_GOOGLE_UNAVAILABLE,
  AUTH_LOGIN_LEAD, AUTH_LOGIN_TITLE_ACCENT, AUTH_LOGIN_TITLE_LEAD, AUTH_NAME_ERROR,
  AUTH_OR, AUTH_PASSWORD_ERROR, AUTH_PASSWORD_LABEL, AUTH_REGISTER_LEAD,
  AUTH_REGISTER_TITLE_ACCENT, AUTH_REGISTER_TITLE_LEAD, AUTH_SHOW_PASSWORD,
  CREATE_ACCOUNT_BUTTON, DISPLAY_NAME_PLACEHOLDER,
  EMAIL_PLACEHOLDER, MIN_PASSWORD_PLACEHOLDER, PASSWORD_PLACEHOLDER, REGISTER_TAB,
  SIGN_IN, SOMETHING_WENT_WRONG,
  FORGOT_LINK,
} from "@emptio/i18n";

const EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

export default function AuthPage() {
  const router = useRouter();
  const [mode, setMode] = useState<"login" | "register">("login");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [name, setName] = useState("");
  const [accountType, setAccountType] = useState<"person" | "business">("person");
  const [showPw, setShowPw] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [touched, setTouched] = useState({ email: false, password: false, name: false });

  // Read once: the id is baked into the bundle at build time.
  const googleReady = providerConfigured("google");
  const [googleBusy, setGoogleBusy] = useState(false);

  async function googleSignIn() {
    setError(null);
    setGoogleBusy(true);
    try {
      const token = await providerAccessToken("google");
      const { user, tokens } = await gwClient().oauthLogin("google", token);
      storeTokens(tokens, user.name ?? "");
      announceAuth();
      router.push("/account");
    } catch (e) {
      // The provider's own error (a cancelled dialog) or the backend's
      // sentence; either way the person needs to see something.
      setError(e instanceof ApiError ? (e.serverMessage ?? SOMETHING_WENT_WRONG) : SOMETHING_WENT_WRONG);
    } finally {
      setGoogleBusy(false);
    }
  }

  const emailOk = EMAIL_RE.test(email);
  const pwOk = mode === "register" ? password.length >= 8 : password.length > 0;
  const nameOk = mode === "register" ? name.trim().length > 0 : true;
  const formOk = emailOk && pwOk && nameOk;

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    if (!formOk) return;
    setError(null);
    try {
      const res = mode === "login"
        ? await gwClient().login(email, password)
        : await gwClient().register({ email, password, name, account_type: accountType });
      storeTokens(res.tokens, res.user.name || res.user.email || res.user.id);
      announceAuth();
      // Straight to the home page — no "prijavljeni ste" interstitial.
      router.replace("/");
    } catch (err) {
      // 401 = bad credentials; anything else is a server/network problem —
      // show the generic message instead of leaking the raw gateway error.
      setError(err instanceof ApiError && err.status === 401 ? AUTH_BAD_CREDENTIALS : SOMETHING_WENT_WRONG);
    }
  }

  const errCls = (ok: boolean, touchedFlag: boolean) => (touchedFlag && !ok ? " err" : "");

  return (
    <div>
      <div className="auth-head">
        <p className="eyebrow">{AUTH_EYEBROW}</p>
        <h1>{mode === "login"
          ? <>{AUTH_LOGIN_TITLE_LEAD} <span className="hl">{AUTH_LOGIN_TITLE_ACCENT}</span>.</>
          : <>{AUTH_REGISTER_TITLE_LEAD} <span className="hl">{AUTH_REGISTER_TITLE_ACCENT}</span>.</>}</h1>
        <p className="lead" style={{ margin: "10px 0 26px" }}>{mode === "login" ? AUTH_LOGIN_LEAD : AUTH_REGISTER_LEAD}</p>
      </div>

      <div className="panel auth-panel">
        <div className="seg seg-block" role="tablist" aria-label="Prijava ili registracija">
          {(["login", "register"] as const).map((m) => (
            <label key={m}>
              <input type="radio" name="authMode" checked={mode === m} onChange={() => { setMode(m); setError(null); setTouched({ email: false, password: false, name: false }); }} />
              {m === "login" ? SIGN_IN : REGISTER_TAB}
            </label>
          ))}
        </div>

        {error && (
          <div className={"form-error show"} role="alert">
            <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" style={{ flex: "none" }}><circle cx="12" cy="12" r="9" /><path d="M12 8v5M12 16.5v.5" /></svg>
            <span>{error}</span>
          </div>
        )}

        <form onSubmit={submit} noValidate>
          {mode === "register" && (
            <div className="field">
              <label htmlFor="rgName">{AUTH_DISPLAY_NAME_LABEL}</label>
              <input className={"input" + errCls(nameOk, touched.name)} id="rgName" type="text" value={name} autoComplete="name"
                     placeholder={DISPLAY_NAME_PLACEHOLDER} onBlur={() => setTouched((t) => ({ ...t, name: true }))}
                     onChange={(e) => setName(e.target.value)} />
              <span className={"err-msg" + (touched.name && !nameOk ? " show" : "")}>{AUTH_NAME_ERROR}</span>
            </div>
          )}
          <div className="field">
            <label htmlFor="rgEmail">{AUTH_EMAIL_LABEL}</label>
            <input className={"input" + errCls(emailOk, touched.email)} id="rgEmail" type="email" value={email} autoComplete="email"
                   placeholder={EMAIL_PLACEHOLDER} onBlur={() => setTouched((t) => ({ ...t, email: true }))}
                   onChange={(e) => setEmail(e.target.value)} />
            <span className={"err-msg" + (touched.email && !emailOk ? " show" : "")}>{AUTH_EMAIL_ERROR}</span>
          </div>
          <div className="field">
            <label htmlFor="rgPass">{AUTH_PASSWORD_LABEL}</label>
            <div className="pw-wrap">
              <input className={"input" + errCls(pwOk, touched.password)} id="rgPass" type={showPw ? "text" : "password"} value={password}
                     autoComplete={mode === "register" ? "new-password" : "current-password"}
                     placeholder={mode === "register" ? MIN_PASSWORD_PLACEHOLDER : PASSWORD_PLACEHOLDER}
                     onBlur={() => setTouched((t) => ({ ...t, password: true }))}
                     onChange={(e) => setPassword(e.target.value)} />
              <button type="button" className="pw-toggle" aria-label={AUTH_SHOW_PASSWORD} onClick={() => setShowPw((s) => !s)}>
                <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6"><path d="M2.5 12S6 5.5 12 5.5 21.5 12 21.5 12 18 18.5 12 18.5 2.5 12 2.5 12z" /><circle cx="12" cy="12" r="3" /></svg>
              </button>
            </div>
            <span className={"err-msg" + (touched.password && !pwOk ? " show" : "")}>{AUTH_PASSWORD_ERROR}</span>
          </div>

          {mode === "register" && (
            <div className="seg" style={{ marginBottom: 18 }}>
              {(["person", "business"] as const).map((t) => (
                <label key={t}>
                  <input type="radio" name="accountType" checked={accountType === t} onChange={() => setAccountType(t)} />
                  {ACCOUNT_TYPE_LABELS[t]}
                </label>
              ))}
            </div>
          )}

          <button type="submit" className="btn btn-primary btn-block" disabled={!formOk}>
            {mode === "login" ? SIGN_IN : CREATE_ACCOUNT_BUTTON}
          </button>
          {/* Only where it makes sense: there is no password to recover while
              registering, and the register form is the other tab. */}
          {mode === "login" ? (
            <p className="meta fineprint" style={{ marginTop: 10 }}>
              <Link href="/forgot-password" className="underline">{FORGOT_LINK}</Link>
            </p>
          ) : null}
          <p className="meta fineprint">{AUTH_DEBUG_ENDPOINT_PREFIX}{mode}{mode === "register" ? AUTH_DEBUG_REGISTER_RESULT : ""}</p>

          <div className="divider">{AUTH_OR}</div>
          {/* A REAL provider button, wired through lib/providers.ts (Google
              Identity Services with an access token — the ID-token/One Tap
              flow returns a credential the backend will not accept). When the
              deployment has no client id the button is disabled and says so:
              a button that looks live and does nothing is worse than none. */}
          <button type="button" className="btn btn-secondary btn-block"
                  disabled={!googleReady || googleBusy}
                  title={googleReady ? undefined : AUTH_GOOGLE_UNAVAILABLE}
                  onClick={() => void googleSignIn()}>
            <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6"><circle cx="12" cy="12" r="8.5" /><path d="M21 12h-8.5M15.5 8.2A7 7 0 1 0 15.5 15.8" /></svg>
            {AUTH_GOOGLE}
          </button>
          {!googleReady ? <p className="meta fineprint">{AUTH_GOOGLE_UNAVAILABLE}</p> : null}
        </form>
      </div>
    </div>
  );
}
