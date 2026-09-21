"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import type { SavedListing } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import { sessionValid } from "@/lib/auth";
import { ListingCard } from "@/components/listing-card";
import {
  LOAD_MORE, SAVED_COUNT_MANY, SAVED_COUNT_ONE, SAVED_EMPTY, SAVED_EMPTY_HINT, SAVED_ERROR,
  SAVED_HEADING, SIGN_IN,
} from "@emptio/i18n";

/** "Sačuvani oglasi" — the page a person keeps listings on.
 *
 * It is the ORDINARY results grid, on purpose: the rows are ordinary listing
 * payloads that came through listings-service's own JOIN read, so the cards look
 * exactly like the cards everywhere else, and a row that has since been
 * reserved, sold, expired or removed GREYS OUT instead of disappearing. That is
 * the whole point of keeping a listing: the person decided to hold on to it, and
 * dropping it silently would be the page losing their decision.
 *
 * The page carries ONE action: the heart on each card. Pressing a filled heart
 * removes the row, because that is what the heart means — a second "Ukloni"
 * button under every card was the same action twice, and it sat where the eye
 * reads it as part of the card BELOW it. */
export function SavedListings() {
  const [items, setItems] = useState<SavedListing[] | null>(null);
  const [cursor, setCursor] = useState<string | undefined>(undefined);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [signedIn, setSignedIn] = useState(false);

  const page = useCallback(async (next?: string) => {
    setLoading(true);
    setError("");
    try {
      const res = await gwClient().savedListings(48, next);
      setItems((cur) => (next ? [...(cur ?? []), ...res.items] : res.items));
      setCursor(res.next_cursor);
    } catch {
      setError(SAVED_ERROR);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (typeof window === "undefined") return;
    setSignedIn(sessionValid());
    if (!sessionValid()) {
      setItems([]);
      return;
    }
    void page();
  }, [page]);

  /** The heart did the API call and it succeeded; the row goes. */
  const drop = useCallback((listingId: string) => {
    setItems((cur) => (cur ?? []).filter((l) => l.id !== listingId));
  }, []);

  if (!signedIn) {
    return (
      <section aria-label={SAVED_HEADING}>
        <h2>{SAVED_HEADING}</h2>
        <div className="rounded-xl border border-dashed border-bdr p-8 text-center">
          <p className="text-muted">{SAVED_EMPTY_HINT}</p>
          <Link href="/auth?next=%2Faccount%2Fsaved" className="btn btn-primary mt-6 inline-block">{SIGN_IN}</Link>
        </div>
      </section>
    );
  }

  return (
    <section aria-label={SAVED_HEADING}>
      <div className="row-between" style={{ marginBottom: 16 }}>
        <h2>{SAVED_HEADING}</h2>
        {items && items.length > 0 ? (
          <span className="meta num">
            {items.length} {items.length === 1 ? SAVED_COUNT_ONE : SAVED_COUNT_MANY}
          </span>
        ) : null}
      </div>

      {error ? <p className="form-error show" role="alert">{error}</p> : null}

      {items && items.length === 0 ? (
        <div className="rounded-xl border border-dashed border-bdr p-10 text-center">
          <p className="text-muted">{SAVED_EMPTY}</p>
          <p className="meta" style={{ marginTop: 6 }}>{SAVED_EMPTY_HINT}</p>
        </div>
      ) : (
        <div className="results-grid">
          {(items ?? []).map((l) => (
            // The row disappears when its heart is pressed: `onUnsaved` fires
            // only AFTER the call succeeded, so a refusal leaves the card where
            // it is with the heart rolled back and the reason under it.
            <ListingCard key={l.id} listing={l} onUnsaved={drop} />
          ))}
        </div>
      )}

      {cursor ? (
        <div className="row" style={{ justifyContent: "center", marginTop: 28 }}>
          <button type="button" className="btn btn-secondary" disabled={loading} onClick={() => void page(cursor)}>
            {loading ? "…" : LOAD_MORE}
          </button>
        </div>
      ) : null}
    </section>
  );
}
