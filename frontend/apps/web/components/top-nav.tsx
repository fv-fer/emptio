import Link from "next/link";
import {
  AVATAR_INITIALS, BRAND_NAME, NAV_ACCOUNT_ARIA_LABEL, NAV_MESSAGES, NAV_SELL,
  SEARCH_ARIA_LABEL, SEARCH_PLACEHOLDER,
} from "@emptio/i18n";

export function TopNav() {
  return (
    <header className="sticky top-0 z-30 border-b border-[var(--glass-border)] bg-[var(--glass-surface)] backdrop-blur-xl">
      <div className="mx-auto flex max-w-6xl items-center gap-5 px-6 py-3">
        <Link href="/" className="font-display text-xl font-extrabold tracking-tight">
          {BRAND_NAME}<span className="text-accent">.</span>
        </Link>
        <form action="/search" role="search" className="flex flex-1 max-w-md items-center gap-2 rounded-full border border-bdr bg-white/70 px-4 py-2 text-muted">
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8"><circle cx="11" cy="11" r="7" /><path d="m20 20-3.5-3.5" /></svg>
          <input name="q" placeholder={SEARCH_PLACEHOLDER} aria-label={SEARCH_ARIA_LABEL} className="w-full border-0 bg-transparent text-sm text-fg outline-none placeholder:text-muted" />
        </form>
        <nav className="ml-auto flex items-center gap-3 text-sm font-medium">
          <Link href="/messages" className="rounded-full px-3 py-2 text-muted hover:bg-fg/5 hover:text-fg">{NAV_MESSAGES}</Link>
          <Link href="/sell" className="rounded-full border border-bdr bg-white/70 px-4 py-2 font-semibold hover:border-muted">{NAV_SELL}</Link>
          <Link href="/account" aria-label={NAV_ACCOUNT_ARIA_LABEL} className="grid h-9 w-9 place-items-center rounded-full bg-gradient-to-br from-accent to-sun text-xs font-bold text-white">{AVATAR_INITIALS}</Link>
        </nav>
      </div>
    </header>
  );
}
