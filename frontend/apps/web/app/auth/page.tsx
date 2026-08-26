"use client";

import Link from "next/link";
import { useState } from "react";
import { gwClient } from "@/lib/gateway";
import type { AuthUser } from "@emptio/api";
import {
  ACCOUNT_TYPE_LABELS, AUTH_BAD_CREDENTIALS, AUTH_DEBUG_ENDPOINT_PREFIX,
  AUTH_DEBUG_REGISTER_RESULT, AUTH_DISPLAY_NAME_LABEL, AUTH_EMAIL_ERROR,
  AUTH_EMAIL_LABEL, AUTH_EYEBROW, AUTH_GOOGLE, AUTH_GOOGLE_UNAVAILABLE,
  AUTH_LOGIN_LEAD, AUTH_LOGIN_TITLE_ACCENT, AUTH_LOGIN_TITLE_LEAD, AUTH_NAME_ERROR,
  AUTH_OR, AUTH_PASSWORD_ERROR, AUTH_PASSWORD_LABEL, AUTH_REGISTER_LEAD,
  AUTH_REGISTER_TITLE_ACCENT, AUTH_REGISTER_TITLE_LEAD, AUTH_SHOW_PASSWORD,
  CONTINUE_BROWSING, CREATE_ACCOUNT_BUTTON, DISPLAY_NAME_PLACEHOLDER,
  EMAIL_PLACEHOLDER, MIN_PASSWORD_PLACEHOLDER, PASSWORD_PLACEHOLDER, REGISTER_TAB,
  SIGN_IN, SIGNED_IN_AS_PREFIX, SOMETHING_WENT_WRONG,
} from "@emptio/i18n";

const EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

export default function AuthPage() {
  const [mode, setMode] = useState<"login" | "register">("login");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [name, setName] = useState("");
  const [accountType, setAccountType] = useState<"person" | "business">("person");
  const [showPw, setShowPw] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [user, setUser] = useState<AuthUser | null>(null);
  const [touched, setTouched] = useState({ email: false, password: false, name: false });

  const emailOk = EMAIL_RE.test(email);
  const pwOk = mode === "register" ? password.length >= 8 : password.length > 0;
  const nameOk = mode === "register" ? name.trim().length > 0 : true;
  const formOk = emailOk && pwOk && nameOk;

  function store(tokens: { access_token: string; refresh_token: string }) {
    localStorage.setItem("emptio.access", tokens.access_token);
    localStorage.setItem("emptio.refresh", tokens.refresh_token);
  }

  function announce() {
    window.dispatchEvent(new Event("emptio:auth"));
  }

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    if (!formOk) return;
    setError(null);
    try {
      const res = mode === "login"
        ? await gwClient().login(email, password)
        : await gwClient().register({ email, password, name, account_type: accountType });
      store(res.tokens);
      localStorage.setItem("emptio.name", res.user.name || res.user.email || res.user.id);
      announce();
      setUser(res.user);
    } catch (err) {
      const msg = err instanceof Error ? err.message : SOMETHING_WENT_WRONG;
      setError(msg.includes("401") ? AUTH_BAD_CREDENTIALS : msg);
    }
  }

  if (user) {
    return (
      <div className="mx-auto max-w-md rounded-xl border border-bdr bg-white p-8 text-center" style={{ marginTop: 40 }}>
        <h1 className="text-2xl font-extrabold">{SIGNED_IN_AS_PREFIX}{user.name ?? user.email}</h1>
        <p className="mt-2 meta">{ACCOUNT_TYPE_LABELS[user.account_type]}</p>
        <Link href="/" className="btn btn-primary mt-6 inline-block">{CONTINUE_BROWSING}</Link>
      </div>
    );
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
          <p className="meta fineprint">{AUTH_DEBUG_ENDPOINT_PREFIX}{mode}{mode === "register" ? AUTH_DEBUG_REGISTER_RESULT : ""}</p>

          <div className="divider">{AUTH_OR}</div>
          <button type="button" className="btn btn-secondary btn-block" onClick={() => setError(AUTH_GOOGLE_UNAVAILABLE)}>
            <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6"><circle cx="12" cy="12" r="8.5" /><path d="M21 12h-8.5M15.5 8.2A7 7 0 1 0 15.5 15.8" /></svg>
            {AUTH_GOOGLE}
          </button>
        </form>
      </div>
    </div>
  );
}
