"use client";

import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from "react";
import type { ListingState } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import { sessionValid } from "@/lib/auth";

/** The saved ids, for every card on the page — and how many people saved each of
 *  them.
 *
 * A grid of forty cards must not make forty requests to draw forty hearts, so
 * the page asks ONCE — `GET /me/saved-listings/ids?ids=…`. Each card announces
 * its own id (`load([id])`) and the provider COALESCES the announcements of one
 * render into a single request, because cards mount in the same tick.
 *
 * The COUNT rides along in the same announcement and a second request
 * (`GET /listings/save-counts?ids=…`), because it is a different question with a
 * different audience: the hearts are the viewer's own bookmarks and need a
 * session, the counts belong to the listing and are the same for everybody —
 * including a signed-out visitor, whose cards show the numbers too.
 *
 * A toggle updates the set optimistically and puts it back if the call fails,
 * which is exactly what the heart's fill reflects. The count moves with it: a
 * save IS one more save, so the number is not guessed, it is the write.
 *
 * Signed out the set stays empty and the heart's click routes to /auth instead
 * (see SaveHeart): a control that silently does nothing is worse than no
 * control at all. */
interface SavedListingsValue {
  /** Whether the viewer is signed in — the heart decides between toggling and
   *  sending somebody to sign in. */
  signedIn: boolean;
  /** Whether this id is saved right now. */
  has: (listingId: string) => boolean;
  /** How many people have saved this listing, or undefined while the answer is
   *  still on its way — which is what keeps a card from printing a confident 0
   *  it has not been told yet. */
  count: (listingId: string) => number | undefined;
  /** Whether a toggle for this id is in flight (the heart's disabled state). */
  busy: (listingId: string) => boolean;
  /** Announce ids this page is rendering. Coalesced into one request per tick;
   *  asking again about an id already answered for is a no-op. */
  load: (ids: string[]) => void;
  /** Toggle one listing. Returns whether it is saved NOW, and throws for the
   *  caller to show a sentence. */
  toggle: (listingId: string, state?: ListingState) => Promise<boolean>;
}

const SavedListingsContext = createContext<SavedListingsValue | null>(null);

/** How long the provider waits before asking. 0 (a macrotask) is enough: the
 *  cards of one page mount in the same tick, and a longer window would only
 *  make the hearts arrive later. */
const COALESCE_MS = 0;

export function SavedListingsProvider({ children }: { children: React.ReactNode }) {
  const [saved, setSaved] = useState<Map<string, ListingState>>(() => new Map());
  const [counts, setCounts] = useState<Map<string, number>>(() => new Map());
  const [pending, setPending] = useState<Set<string>>(() => new Set());
  const [signedIn, setSignedIn] = useState(false);

  // The ids this provider already has an answer for — saved or not, counted or
  // not. Two sets and not one, because the two questions are answered by two
  // requests with two different audiences: a signed-out visitor gets counts and
  // no hearts, and a failed count must not make the heart look answered. They
  // are refs because they are bookkeeping for the batching, not something the UI
  // renders.
  const asked = useRef<Set<string>>(new Set());
  const counted = useRef<Set<string>>(new Set());
  const queue = useRef<Set<string>>(new Set());
  const timer = useRef<number | null>(null);

  useEffect(() => {
    if (typeof window === "undefined") return;
    setSignedIn(sessionValid());
  }, []);

  const flush = useCallback(() => {
    timer.current = null;
    const batch = Array.from(queue.current);
    queue.current.clear();
    if (batch.length === 0) return;

    // The counts first, and for EVERYBODY: this is the one saved read that needs
    // no session, so a visitor who is not signed in still sees how wanted an ad
    // is. A failure forgets that we asked, so a later render tries again instead
    // of leaving the numbers permanently blank.
    const fresh = batch.filter((id) => !counted.current.has(id));
    if (fresh.length > 0) {
      for (const id of fresh) counted.current.add(id);
      void gwClient()
        .saveCounts(fresh)
        .then((rows) => {
          setCounts((cur) => {
            const next = new Map(cur);
            for (const r of rows) next.set(r.id, r.saves);
            return next;
          });
        })
        .catch(() => {
          for (const id of fresh) counted.current.delete(id);
        });
    }

    // The hearts are the viewer's own bookmarks, so they need a session.
    if (!signedIn) return;
    const wanted = batch.filter((id) => !asked.current.has(id));
    if (wanted.length === 0) return;
    for (const id of wanted) asked.current.add(id);
    void gwClient()
      .savedIds(wanted)
      .then((rows) => {
        setSaved((cur) => {
          const next = new Map(cur);
          // The server answers per id it was given, so an id that did not come
          // back is not saved — which is how a page renders empty hearts.
          for (const id of wanted) next.delete(id);
          for (const r of rows) next.set(r.id, r.state);
          return next;
        });
      })
      .catch(() => {
        // A dead session or a hiccup: forget that we asked, so a later render
        // tries again instead of leaving the hearts permanently empty.
        for (const id of wanted) asked.current.delete(id);
      });
  }, [signedIn]);

  const load = useCallback((ids: string[]) => {
    if (ids.length === 0) return;
    let queued = false;
    for (const id of ids) {
      if (!counted.current.has(id) || (signedIn && !asked.current.has(id))) {
        queue.current.add(id);
        queued = true;
      }
    }
    if (!queued || timer.current !== null) return;
    timer.current = window.setTimeout(flush, COALESCE_MS);
  }, [signedIn, flush]);

  useEffect(() => () => {
    if (timer.current !== null) window.clearTimeout(timer.current);
  }, []);

  const toggle = useCallback(async (listingId: string, state?: ListingState) => {
    const wasSaved = saved.has(listingId);
    const step = wasSaved ? -1 : 1;
    // Whether this listing's number was known BEFORE the click. When it was, the
    // count moves with the heart — a save IS one more save, so the number is not
    // guessed, it is the write. When it was not (a click inside the first tick,
    // before the counts landed), nothing is invented: the answer already on its
    // way is the truth, and the branch below re-asks about exactly that id.
    const known = counts.has(listingId);
    // One step of the count, saturating at zero. The optimistic step and its
    // rollback are this same move with opposite signs, so they cannot disagree
    // about what they did.
    const stepCounts = (delta: number) => setCounts((cur) => {
      if (!cur.has(listingId)) return cur;
      const next = new Map(cur);
      next.set(listingId, Math.max(0, (next.get(listingId) ?? 0) + delta));
      return next;
    });
    setPending((cur) => new Set(cur).add(listingId));
    // Optimistic: the heart fills (or empties) before the server answers, and
    // the catch below is the only thing that can undo it.
    setSaved((cur) => {
      const next = new Map(cur);
      if (wasSaved) next.delete(listingId);
      else next.set(listingId, state ?? "active");
      return next;
    });
    if (known) stepCounts(step);
    try {
      if (wasSaved) await gwClient().unsaveListing(listingId);
      else await gwClient().saveListing(listingId);
      asked.current.add(listingId);
      // The one case the local step cannot cover: the number was not known when
      // the heart was pressed, so re-ask about this id alone. Rare by
      // construction — the batched counts are one tick behind the first render.
      if (!known) {
        counted.current.add(listingId);
        void gwClient().saveCounts([listingId])
          .then((rows) => {
            setCounts((cur) => {
              const next = new Map(cur);
              for (const r of rows) next.set(r.id, r.saves);
              return next;
            });
          })
          .catch(() => counted.current.delete(listingId));
      }
      return !wasSaved;
    } catch (err) {
      setSaved((cur) => {
        const next = new Map(cur);
        if (wasSaved) next.set(listingId, state ?? "active");
        else next.delete(listingId);
        return next;
      });
      if (known) stepCounts(-step);
      throw err;
    } finally {
      setPending((cur) => {
        const next = new Set(cur);
        next.delete(listingId);
        return next;
      });
    }
  }, [saved, counts]);

  const value = useMemo<SavedListingsValue>(() => ({
    signedIn,
    load,
    toggle,
    has: (id: string) => saved.has(id),
    count: (id: string) => counts.get(id),
    busy: (id: string) => pending.has(id),
  }), [saved, counts, signedIn, load, toggle, pending]);

  return <SavedListingsContext.Provider value={value}>{children}</SavedListingsContext.Provider>;
}

/** The hearts' context. Outside a provider (a page that renders no cards) it
 *  answers "nothing is saved" rather than throwing: a missing provider must not
 *  take a page down. */
export function useSavedListings(): SavedListingsValue {
  const ctx = useContext(SavedListingsContext);
  if (ctx) return ctx;
  return {
    signedIn: false,
    load: () => {},
    toggle: async () => false,
    has: () => false,
    count: () => undefined,
    busy: () => false,
  };
}
