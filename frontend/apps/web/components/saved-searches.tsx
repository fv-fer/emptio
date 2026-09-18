"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import type { SavedSearch } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import { searchHref } from "@/lib/search-filters";
import {
  SAVED_SEARCHES_EMPTY, SAVED_SEARCHES_ERROR, SAVED_SEARCHES_HEADING, SAVED_SEARCHES_HINT,
  SAVED_SEARCHES_LOADING, SAVED_SEARCH_DELETE, SAVED_SEARCH_DELETE_CONFIRM, SAVED_SEARCH_PAUSED,
} from "@emptio/i18n";

/**
 * "Obavijesti me za": the reminders somebody set, on the account page rather
 * than a page of its own — it is a handful of rows, and a separate route would
 * need its own navigation for four lines of UI.
 *
 * A row is the search's NAME (which reopens it — the URL is rebuilt from the
 * stored filters) and one action: delete. Opening had its own button and
 * pausing had another, and three buttons per row made a list of reminders look
 * like a control panel; the one thing somebody comes here to do is stop one.
 * Pausing still exists, in the results page's "Uredi" popover, next to the
 * search it applies to — and a row paused from there still says so here.
 */
export function SavedSearches() {
  const [searches, setSearches] = useState<SavedSearch[] | null>(null);
  const [failed, setFailed] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);

  useEffect(() => {
    let alive = true;
    gwClient()
      .savedSearches()
      .then((list) => { if (alive) setSearches(list); })
      .catch(() => { if (alive) setFailed(true); });
    return () => { alive = false; };
  }, []);

  const remove = async (s: SavedSearch) => {
    if (!window.confirm(SAVED_SEARCH_DELETE_CONFIRM)) return;
    setBusy(s.id);
    try {
      await gwClient().deleteSavedSearch(s.id);
      setSearches((list) => (list ?? []).filter((x) => x.id !== s.id));
    } catch {
      setFailed(true);
    } finally {
      setBusy(null);
    }
  };

  return (
    <section aria-label={SAVED_SEARCHES_HEADING}>
      <h2 style={{ marginBottom: 6 }}>{SAVED_SEARCHES_HEADING}</h2>
      <p className="meta" style={{ marginBottom: 14 }}>{SAVED_SEARCHES_HINT}</p>

      {failed ? (
        <p className="rounded-xl border border-dashed border-bdr p-6 text-center text-muted">{SAVED_SEARCHES_ERROR}</p>
      ) : searches === null ? (
        <p className="text-muted">{SAVED_SEARCHES_LOADING}</p>
      ) : searches.length === 0 ? (
        <p className="rounded-xl border border-dashed border-bdr p-8 text-center text-muted">{SAVED_SEARCHES_EMPTY}</p>
      ) : (
        <ul className="saved-list">
          {searches.map((s) => (
            <li key={s.id} className={"saved-row" + (s.alerts_paused ? " is-paused" : "")}>
              <div className="saved-main">
                <Link className="saved-name" href={searchHref(s.q, s.filters)}>{s.name}</Link>
                <span className="meta saved-meta">
                  {s.alerts_paused ? SAVED_SEARCH_PAUSED : null}
                </span>
              </div>
              <div className="saved-actions">
                <button
                  type="button"
                  className="btn btn-danger-ghost btn-sm"
                  disabled={busy === s.id}
                  onClick={() => remove(s)}
                >
                  {SAVED_SEARCH_DELETE}
                </button>
              </div>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
