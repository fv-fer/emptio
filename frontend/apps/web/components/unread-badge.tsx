"use client";

import { useEffect, useState } from "react";
import { gwClient } from "@/lib/gateway";
import { sessionValid } from "@/lib/auth";
import { unreadLabel } from "@emptio/i18n";

/** The unread count, wherever the app wants to show it.
 *
 * The chat's socket is per conversation and only open on the messages page, so
 * this polls instead: one small indexed query every 30 s, plus a refresh whenever
 * the tab becomes visible (a poll in a hidden tab is a request nobody reads), on
 * window focus, and on the `emptio:read` event the messages page dispatches after
 * reading a thread.
 *
 * It does not render anything itself — the caller decides where the number goes,
 * because the nav badge and the messages heading want it in different shapes.
 * What it does own is the TAB TITLE: "(2) Poruke · emptio" is the only way a
 * background tab can say it has news without asking for a notification
 * permission. The page's own title is kept and only prefixed, never replaced.
 */
export function useUnreadTotal(): number {
  const [total, setTotal] = useState(0);

  useEffect(() => {
    if (typeof window === "undefined") return;
    let alive = true;

    const load = async () => {
      if (!sessionValid()) return; // signed out: nothing to count
      try {
        const { total: n } = await gwClient().unreadCounts();
        if (alive) setTotal(n);
      } catch {
        /* a hiccup: keep the last number rather than flashing 0 */
      }
    };

    void load();
    const id = window.setInterval(() => void load(), 30_000);
    // Coming back to the tab is when the number matters most, and when a stale
    // badge is most obvious.
    const onVisible = () => { if (document.visibilityState === "visible") void load(); };
    document.addEventListener("visibilitychange", onVisible);
    window.addEventListener("focus", onVisible);
    window.addEventListener("emptio:read", onVisible);
    return () => {
      alive = false;
      window.clearInterval(id);
      document.removeEventListener("visibilitychange", onVisible);
      window.removeEventListener("focus", onVisible);
      window.removeEventListener("emptio:read", onVisible);
    };
  }, []);

  useEffect(() => {
    if (typeof document === "undefined") return;
    // Whatever the route called itself, with the count in front of it.
    const want = () => {
      const current = document.title.replace(/^\(\d+\)\s*/, "");
      return total > 0 ? `(${total}) ${current}` : current;
    };
    const apply = () => { if (document.title !== want()) document.title = want(); };
    apply();
    // React owns the <title> it hoists from the route's metadata and re-applies
    // it on any later render, which silently drops a prefix written once. So the
    // prefix is re-asserted whenever the title changes underneath us — and the
    // write is guarded by an equality check, so this cannot loop.
    const el = document.querySelector("title");
    if (!el) return;
    const observer = new MutationObserver(apply);
    observer.observe(el, { childList: true, characterData: true, subtree: true });
    return () => observer.disconnect();
  }, [total]);

  return total;
}

/** The count as a nav badge: a number, and nothing at all when it is zero. */
export function UnreadBadge() {
  const total = useUnreadTotal();
  if (total === 0) return null;
  return <span className="nav-badge num" aria-label={unreadLabel(total)}>{total}</span>;
}

/** Tell the badge that something was just read, so it does not wait up to half a
 *  minute to agree. */
export function announceRead() {
  if (typeof window !== "undefined") window.dispatchEvent(new Event("emptio:read"));
}
