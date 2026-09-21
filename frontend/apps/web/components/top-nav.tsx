"use client";

import { BrandMark } from "@/components/brand-mark";
import { UnreadBadge } from "@/components/unread-badge";
import { useEffect, useState } from "react";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { ApiError } from "@emptio/api";
import { AUTH_EVENT, NAME_KEY, clearTokens, sessionValid } from "@/lib/auth";
import { gwClient } from "@/lib/gateway";
import {
  BRAND_NAME,
  NAV_ACCOUNT_ARIA_LABEL,
  NAV_MESSAGES,
  NAV_SAVED,
  NAV_SELL,
  SIGN_IN,
  TAB_ACCOUNT,
  TAB_CHATS,
  TAB_HOME,
  TAB_SEARCH,
  TAB_SELL,
} from "@emptio/i18n";
import { NavSearch } from "@/components/nav-search";

function initials(name: string): string {
  const parts = name.trim().split(/\s+/).filter(Boolean);
  if (parts.length === 0) return "?";
  const first = parts[0].match(/\p{L}/u)?.[0] ?? "";
  const second = parts[1]?.match(/\p{L}/u)?.[0] ?? "";
  return (first + second).toUpperCase() || "?";
}

const TAB_ICONS: Record<string, React.ReactNode> = {
  home: <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7"><path d="m4 11 8-7 8 7" /><path d="M6 9.5V20h12V9.5" /></svg>,
  search: <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7"><circle cx="11" cy="11" r="7" /><path d="m20 20-3.5-3.5" /></svg>,
  sell: <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7"><circle cx="12" cy="12" r="9" /><path d="M12 8v8M8 12h8" /></svg>,
  chats: <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7"><path d="M4 6h16v11H9l-5 4z" /><path d="M8 10h8M8 13h5" /></svg>,
  account: <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7"><circle cx="12" cy="8" r="4" /><path d="M4.5 20c1.5-3.5 4-5 7.5-5s6 1.5 7.5 5" /></svg>,
};

export function TopNav() {
  const [name, setName] = useState<string | null>(null);
  const [signedIn, setSignedIn] = useState(false);
  const pathname = usePathname();

  // The avatar must show real initials whenever a session exists. A stored
  // name (NAME_KEY) is the fast path; when it is missing (old session, token
  // injected from another device, access JWT expired while the refresh token
  // is alive) the profile is fetched once from /me — the client's refresh
  // callback rolls the tokens first, so a live session always resolves.
  // Only a session the backend actually rejects (401 even after refresh)
  // drops the tokens: a dead session signs out instead of leaving a "?" on a
  // logged-in navbar. Re-syncs on auth events and every minute, so an open
  // page tracks expiry too.
  useEffect(() => {
    let alive = true;
    let fetching = false;

    const applyProfile = (u: { name?: string; email?: string; id?: string }) => {
      const n = u.name || u.email || u.id || "";
      if (alive && n) {
        window.localStorage.setItem(NAME_KEY, n);
        setName(n);
      }
      return Boolean(n);
    };

    const fetchProfile = async () => {
      if (fetching) return; // one /me in flight is enough
      fetching = true;
      try {
        const u = await gwClient().me();
        if (!alive) return;
        if (applyProfile(u)) setSignedIn(true);
      } catch (err) {
        if (!alive) return;
        if (err instanceof ApiError && err.status === 401) {
          // The access token was rejected and the refresh token could not
          // roll it — the session is really dead. Drop it so the navbar
          // routes to /auth instead of wearing a "?" forever.
          clearTokens();
          setSignedIn(false);
          setName(null);
        }
        // Network/backend hiccup: keep the current UI; the next sync retries.
      } finally {
        fetching = false;
      }
    };

    const sync = () => {
      if (!sessionValid()) {
        setSignedIn(false);
        setName(null);
        return;
      }
      const stored = window.localStorage.getItem(NAME_KEY) ?? "";
      if (stored) {
        // Fast path: a display name is already known for this session.
        setSignedIn(true);
        setName(stored);
        return;
      }
      // A session exists but its display name was never stored locally —
      // resolve it from the profile (revives expired access tokens too).
      setSignedIn(true);
      setName(null);
      void fetchProfile();
    };
    sync();
    window.addEventListener(AUTH_EVENT, sync);
    const timer = window.setInterval(sync, 60_000);
    return () => {
      alive = false;
      window.removeEventListener(AUTH_EVENT, sync);
      window.clearInterval(timer);
    };
  }, []);

  const current = (p: string) => pathname === p || pathname.startsWith(p + "/") ? "page" : undefined;

  return (
    <>
      <header className="topnav">
        <div className="container topnav-inner">
          {/* The mark and the name, from the one place the name lives. */}
          <Link href="/" className="logo">
            <BrandMark />
            {BRAND_NAME}<em>.</em>
          </Link>
          {/* The box and its recent-search panel (components/nav-search.tsx).
              It is still a form that submits `?q=`; the panel only replaces the
              value when somebody picks a row. */}
          <NavSearch />
          <nav className="nav-links">
            <Link href={signedIn ? "/messages" : "/auth"} className="nav-item hide-m" aria-current={signedIn ? current("/messages") : undefined}>
              {NAV_MESSAGES}
              {signedIn ? <UnreadBadge /> : null}
            </Link>
            <Link href={signedIn ? "/sell" : "/auth"} className="btn btn-secondary" style={{ minHeight: 38, padding: "7px 15px" }}>{NAV_SELL}</Link>
            {/* The saved listings, as a button of the same weight as "Prodaj"
                and right beside it: it is a place of its own, not a section of
                the account page (where it used to be, and where nobody looked
                for it). */}
            <Link href={signedIn ? "/account/saved" : "/auth"} className="btn btn-secondary nav-saved"
                  style={{ minHeight: 38, padding: "7px 15px" }} aria-current={signedIn ? current("/account/saved") : undefined}>
              <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" aria-hidden="true">
                <path d="M12 20.3 4.6 13a4.6 4.6 0 0 1 6.5-6.5l.9.9.9-.9A4.6 4.6 0 0 1 19.4 13z" />
              </svg>
              {NAV_SAVED}
            </Link>
            <Link
              href={signedIn ? "/account" : "/auth"}
              aria-label={signedIn ? NAV_ACCOUNT_ARIA_LABEL : SIGN_IN}
              className="avatar"
              aria-current={signedIn ? current("/account") : current("/auth")}
            >
              {initials(name ?? "")}
            </Link>
          </nav>
        </div>
      </header>

      <nav className="tabbar" aria-label="Primarna navigacija">
        <Link href="/" aria-current={current("/")} aria-label={TAB_HOME}>{TAB_ICONS.home}{TAB_HOME}</Link>
        <Link href="/search" aria-current={current("/search")} aria-label={TAB_SEARCH}>{TAB_ICONS.search}{TAB_SEARCH}</Link>
        <Link href={signedIn ? "/sell" : "/auth"} aria-current={signedIn ? current("/sell") : undefined} aria-label={TAB_SELL}>{TAB_ICONS.sell}{TAB_SELL}</Link>
        <Link href={signedIn ? "/messages" : "/auth"} aria-current={signedIn ? current("/messages") : undefined} aria-label={TAB_CHATS}>{TAB_ICONS.chats}{TAB_CHATS}</Link>
        <Link href={signedIn ? "/account" : "/auth"} aria-current={signedIn ? current("/account") : current("/auth")}
              aria-label={signedIn ? TAB_ACCOUNT : SIGN_IN}>
          {TAB_ICONS.account}{signedIn ? TAB_ACCOUNT : "?"}
        </Link>
      </nav>
    </>
  );
}
