"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { sessionValid } from "@/lib/session";
import {
  BRAND_NAME, NAV_ACCOUNT_ARIA_LABEL, NAV_MESSAGES, NAV_SELL,
  SEARCH_ARIA_LABEL, SEARCH_PLACEHOLDER, SIGN_IN,
  TAB_ACCOUNT, TAB_CHATS, TAB_HOME, TAB_SEARCH, TAB_SELL,
} from "@emptio/i18n";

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

  // A token that exists but is expired (the access JWT lives 15 minutes)
  // counts as signed out: the avatar shows "?" and routes to /auth. Re-syncs
  // on auth events and every minute, so an open page tracks expiry too.
  useEffect(() => {
    const sync = () => {
      const valid = sessionValid();
      setSignedIn(valid);
      setName(valid ? localStorage.getItem("emptio.name") ?? "" : null);
    };
    sync();
    window.addEventListener("emptio:auth", sync);
    const timer = window.setInterval(sync, 60_000);
    return () => {
      window.removeEventListener("emptio:auth", sync);
      window.clearInterval(timer);
    };
  }, []);

  const current = (p: string) => pathname === p || pathname.startsWith(p + "/") ? "page" : undefined;

  return (
    <>
      <header className="topnav">
        <div className="container topnav-inner">
          <Link href="/" className="logo">emptio<em>.</em></Link>
          <form className="nav-search" action="/search" role="search">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8"><circle cx="11" cy="11" r="7" /><path d="m20 20-3.5-3.5" /></svg>
            <input type="search" name="q" placeholder={SEARCH_PLACEHOLDER} aria-label={SEARCH_ARIA_LABEL} />
          </form>
          <nav className="nav-links">
            <Link href={signedIn ? "/messages" : "/auth"} className="nav-item hide-m" aria-current={signedIn ? current("/messages") : undefined}>{NAV_MESSAGES}</Link>
            <Link href={signedIn ? "/sell" : "/auth"} className="btn btn-secondary" style={{ minHeight: 38, padding: "7px 15px" }}>{NAV_SELL}</Link>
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
