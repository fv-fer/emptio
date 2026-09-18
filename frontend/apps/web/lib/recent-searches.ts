"use client";

import type { RecentSearch, SearchFilters } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import { sessionValid } from "@/lib/auth";
import { fingerprintOf } from "@/lib/search-filters";

/**
 * The search box's memory, in the two places it lives.
 *
 * Signed in: a Redis list on the server (`recent_searches:{user}`), so the same
 * eight searches follow the person to another browser. Signed out: this
 * browser's `localStorage`, and nothing is ever sent anywhere — a history of
 * what somebody typed is not something to collect from people who have not even
 * made an account.
 *
 * Both paths keep the same shape and the same rules (last eight, deduped by
 * fingerprint, most recent first), which is why every caller goes through this
 * module rather than talking to one storage directly.
 */

const KEY = "emptio.recentSearches";
const MAX = 8;

/** Signed-out entries: same shape as the server's, never uploaded. */
export function localRecents(): RecentSearch[] {
  if (typeof window === "undefined") return [];
  try {
    const raw = window.localStorage.getItem(KEY);
    const parsed = raw ? (JSON.parse(raw) as RecentSearch[]) : [];
    return Array.isArray(parsed) ? parsed : [];
  } catch {
    // A corrupted entry costs a suggestion, not data.
    return [];
  }
}

function writeLocal(items: RecentSearch[]): void {
  try {
    window.localStorage.setItem(KEY, JSON.stringify(items.slice(0, MAX)));
  } catch {
    /* private mode, quota — the list is a convenience */
  }
}

/** The list to offer, from wherever it lives. */
export async function loadRecents(): Promise<RecentSearch[]> {
  if (!sessionValid()) return localRecents();
  try {
    return await gwClient().recentSearches();
  } catch {
    // The server list is the better one, but a failure here must not empty the
    // panel for somebody who has a local list from a previous session.
    return localRecents();
  }
}

/** Records a search a person actually ran (submitted, or the filters changed) —
 *  never a keystroke. The same search moves instead of duplicating. */
export async function rememberSearch(q: string, filters: SearchFilters, label: string): Promise<void> {
  const text = q.trim();
  if (!text && Object.keys(filters).length === 0) return;
  const at = new Date().toISOString();
  const fp = fingerprintOf(text, filters);

  const local = localRecents().filter((r) => fingerprintOf(r.q, r.filters) !== fp);
  writeLocal([{ q: text, filters, label, at }, ...local]);

  if (sessionValid()) {
    try {
      await gwClient().recordRecentSearch({ q: text, filters, label });
    } catch {
      /* the local copy above already covers this browser */
    }
  }
}

/** Forgets one entry ("×"): both storages, so a forgotten row stays forgotten
 *  whichever way the panel was populated. */
export async function forgetSearch(q: string, filters: SearchFilters): Promise<void> {
  const fp = fingerprintOf(q, filters);
  writeLocal(localRecents().filter((r) => fingerprintOf(r.q, r.filters) !== fp));
  if (sessionValid()) {
    try {
      await gwClient().forgetRecentSearch({ q, filters });
    } catch {
      /* the local list is already correct for this browser */
    }
  }
}

/** "Obriši povijest". */
export async function clearRecents(): Promise<void> {
  writeLocal([]);
  if (sessionValid()) {
    try {
      await gwClient().clearRecentSearches();
    } catch {
      /* see above */
    }
  }
}
