"use client";

/**
 * The ids of the listings THIS browser has looked at, kept only for the
 * recently-viewed row shown to visitors who are not signed in.
 *
 * It is deliberately separate from the signed-in history (which lives in Redis
 * on the server, keyed by the account): an anonymous visitor's browsing is
 * theirs, stays in their browser, and is never uploaded. The same storage
 * pattern the recent searches use, and for the same reason.
 */

const KEY = "emptio.viewedIds";
const MAX = 12;

export function readViewedIds(): string[] {
  if (typeof window === "undefined") return [];
  try {
    const raw = window.localStorage.getItem(KEY);
    const parsed = raw ? (JSON.parse(raw) as string[]) : [];
    return Array.isArray(parsed) ? parsed.filter((v) => typeof v === "string") : [];
  } catch {
    return [];
  }
}

/** Prepends an id, dedupes, trims. Newest first. */
export function rememberViewedId(id: string): void {
  if (typeof window === "undefined" || !id) return;
  try {
    const next = [id, ...readViewedIds().filter((v) => v !== id)].slice(0, MAX);
    window.localStorage.setItem(KEY, JSON.stringify(next));
  } catch {
    /* private mode or quota: the row simply stays empty */
  }
}

export function clearViewedIds(): void {
  if (typeof window === "undefined") return;
  try {
    window.localStorage.removeItem(KEY);
  } catch {
    /* nothing to do */
  }
}
