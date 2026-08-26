"use client";

import Link from "next/link";
import { useState } from "react";
import { gwClient } from "@/lib/gateway";
import type { AuthUser } from "@emptio/api";
import {
  ACCOUNT_TYPE_LABELS, ACCOUNT_TYPE_PREFIX, AUTH_DEBUG_ENDPOINT_PREFIX,
  AUTH_DEBUG_REGISTER_RESULT, AUTH_LOGIN_TITLE_ACCENT, AUTH_LOGIN_TITLE_LEAD,
  AUTH_REGISTER_TITLE_ACCENT, AUTH_REGISTER_TITLE_LEAD, CONTINUE_BROWSING,
  CREATE_ACCOUNT_BUTTON, DISPLAY_NAME_PLACEHOLDER, EMAIL_PLACEHOLDER,
  MIN_PASSWORD_PLACEHOLDER, PASSWORD_PLACEHOLDER, REGISTER_TAB, SIGN_IN,
  SOMETHING_WENT_WRONG, SIGNED_IN_AS_PREFIX,
} from "@emptio/i18n";

export default function AuthPage() {
  const [mode, setMode] = useState<"login" | "register">("login");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [name, setName] = useState("");
  const [accountType, setAccountType] = useState<"person" | "business">("person");
  const [error, setError] = useState<string | null>(null);
  const [user, setUser] = useState<AuthUser | null>(null);

  function store(tokens: { access_token: string; refresh_token: string }) {
    localStorage.setItem("emptio.access", tokens.access_token);
    localStorage.setItem("emptio.refresh", tokens.refresh_token);
  }

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    try {
      const res = mode === "login"
        ? await gwClient().login(email, password)
        : await gwClient().register({ email, password, name, account_type: accountType });
      store(res.tokens);
      setUser(res.user);
    } catch (err) {
      setError(err instanceof Error ? err.message : SOMETHING_WENT_WRONG);
    }
  }

  if (user) {
    return (
      <div className="mx-auto max-w-md rounded-lg border border-bdr bg-white p-8 text-center">
        <h1 className="font-display text-2xl font-extrabold">{SIGNED_IN_AS_PREFIX}{user.name ?? user.email}</h1>
        <p className="mt-2 font-mono text-xs text-muted">{ACCOUNT_TYPE_PREFIX}{user.account_type}</p>
        <Link href="/" className="mt-6 inline-block rounded-full bg-accent px-6 py-3 font-semibold text-white hover:bg-accent-strong">{CONTINUE_BROWSING}</Link>
      </div>
    );
  }

  return (
    <div className="mx-auto max-w-md">
      <h1 className="font-display text-3xl font-extrabold">
        {mode === "login"
          ? <>{AUTH_LOGIN_TITLE_LEAD} <span className="hl">{AUTH_LOGIN_TITLE_ACCENT}</span>.</>
          : <>{AUTH_REGISTER_TITLE_LEAD} <span className="hl">{AUTH_REGISTER_TITLE_ACCENT}</span>.</>}
      </h1>
      <form onSubmit={submit} className="mt-6 space-y-4 rounded-lg border border-bdr bg-white p-6">
        <div className="grid grid-cols-2 gap-1 rounded-full border border-bdr p-1 text-center text-sm font-medium">
          {(["login", "register"] as const).map((m) => (
            <button type="button" key={m} onClick={() => setMode(m)}
                    className={"rounded-full py-2 " + (mode === m ? "bg-fg text-white" : "text-muted")}>
              {m === "login" ? SIGN_IN : REGISTER_TAB}
            </button>
          ))}
        </div>
        {mode === "register" && (
          <input value={name} onChange={(e) => setName(e.target.value)} required placeholder={DISPLAY_NAME_PLACEHOLDER}
                 className="w-full rounded border border-bdr px-4 py-3 outline-none focus:border-accent" />
        )}
        <input type="email" value={email} onChange={(e) => setEmail(e.target.value)} required placeholder={EMAIL_PLACEHOLDER}
               className="w-full rounded border border-bdr px-4 py-3 outline-none focus:border-accent" autoComplete="email" />
        <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} required
               minLength={mode === "register" ? 8 : 1} placeholder={mode === "register" ? MIN_PASSWORD_PLACEHOLDER : PASSWORD_PLACEHOLDER}
               className="w-full rounded border border-bdr px-4 py-3 outline-none focus:border-accent" autoComplete={mode === "register" ? "new-password" : "current-password"} />
        {mode === "register" && (
          <fieldset className="flex gap-2 text-sm">
            {(["person", "business"] as const).map((t) => (
              <label key={t} className={"flex-1 cursor-pointer rounded-full border px-4 py-2 text-center " + (accountType === t ? "border-fg bg-fg text-white" : "border-bdr text-muted")}>
                <input type="radio" name="at" checked={accountType === t} onChange={() => setAccountType(t)} className="sr-only" />
                {ACCOUNT_TYPE_LABELS[t]}
              </label>
            ))}
          </fieldset>
        )}
        {error && <p role="alert" className="rounded border border-danger/40 bg-danger/5 px-3 py-2 text-sm text-danger">{error}</p>}
        <button className="w-full rounded-full bg-accent py-3 font-semibold text-white hover:bg-accent-strong">
          {mode === "login" ? SIGN_IN : CREATE_ACCOUNT_BUTTON}
        </button>
        <p className="text-center font-mono text-[11px] text-muted">
          {AUTH_DEBUG_ENDPOINT_PREFIX}{mode}{mode === "register" ? AUTH_DEBUG_REGISTER_RESULT : ""}
        </p>
      </form>
    </div>
  );
}
