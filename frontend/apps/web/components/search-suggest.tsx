"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import type { RecentSearch } from "@emptio/api";
import { clearRecents, forgetSearch, loadRecents } from "@/lib/recent-searches";
import { searchHref } from "@/lib/search-filters";
import { RECENT_SEARCHES_CLEAR, RECENT_SEARCHES_HEADING, RECENT_SEARCH_FORGET } from "@emptio/i18n";

/**
 * The recent-searches panel that opens under a search box.
 *
 * It is the app's first combobox, so it follows the pattern rather than a
 * shortcut: the input keeps `role="combobox"`, `aria-expanded`,
 * `aria-controls`, `aria-activedescendant`, and the panel is a real
 * `role="listbox"` of `role="option"` rows. The panel never takes focus — the
 * arrows move `aria-activedescendant` while the caret stays in the input, which
 * is what makes typing-through-the-list work at all.
 *
 * Both search boxes (the nav one and the home hero) render it with the same
 * hook, because a suggestion list that behaves differently in two places is two
 * features.
 */
export function useSearchSuggest(query: string) {
  const router = useRouter();
  const [items, setItems] = useState<RecentSearch[]>([]);
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(-1);
  const loaded = useRef(false);

  const refresh = useCallback(() => {
    loadRecents().then((list) => {
      setItems(list);
      loaded.current = true;
    });
  }, []);

  // Fetch once, on first focus — not on mount: the panel is not on the screen
  // until somebody reaches for the box, and eight entries are not worth a
  // request per page load.
  const ensure = useCallback(() => {
    if (!loaded.current) refresh();
  }, [refresh]);

  // Typing filters by the query or the label, so "zagreb" finds "Bicikli ·
  // Zagreb" as well as a search for the word itself.
  const matches = useMemo(() => {
    const q = query.trim().toLocaleLowerCase("hr");
    if (!q) return items;
    return items.filter(
      (r) => r.q.toLocaleLowerCase("hr").includes(q) || (r.label ?? "").toLocaleLowerCase("hr").includes(q),
    );
  }, [items, query]);

  const pick = useCallback(
    (r: RecentSearch) => {
      setOpen(false);
      setActive(-1);
      router.push(searchHref(r.q, r.filters));
    },
    [router],
  );

  const forget = useCallback(
    (r: RecentSearch) => {
      setItems((list) => list.filter((x) => !(x.q === r.q && searchHref(x.q, x.filters) === searchHref(r.q, r.filters))));
      void forgetSearch(r.q, r.filters);
    },
    [],
  );

  const clear = useCallback(() => {
    setItems([]);
    void clearRecents();
  }, []);

  /** Key handling for the input. Returns true when the key was consumed. */
  const onKeyDown = useCallback(
    (e: React.KeyboardEvent<HTMLInputElement>, onFallbackEnter?: () => void): boolean => {
      if (e.key === "Escape") {
        setOpen(false);
        setActive(-1);
        return true;
      }
      if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        if (!open) {
          setOpen(true);
          ensure();
        }
        if (matches.length > 0) {
          e.preventDefault();
          setActive((i) => {
            const next = e.key === "ArrowDown" ? i + 1 : i - 1;
            if (next < 0) return matches.length - 1;
            if (next >= matches.length) return 0;
            return next;
          });
        }
        return true;
      }
      if (e.key === "Enter" && open && active >= 0 && active < matches.length) {
        e.preventDefault();
        pick(matches[active]);
        return true;
      }
      if (e.key === "Enter") {
        // No row selected: let the form submit (the box's own behaviour).
        setOpen(false);
        onFallbackEnter?.();
        return false;
      }
      return false;
    },
    [active, ensure, matches, open, pick],
  );

  return {
    items: matches,
    hasItems: matches.length > 0,
    open: open && (matches.length > 0 || items.length > 0),
    active,
    setOpen,
    setActive,
    ensure,
    refresh,
    pick,
    forget,
    clear,
    onKeyDown,
  };
}

/** The panel itself. `id` must match the input's `aria-controls`. */
export function RecentSearchesPanel({
  id,
  suggest,
  onPick,
}: {
  id: string;
  suggest: ReturnType<typeof useSearchSuggest>;
  onPick?: (r: RecentSearch) => void;
}) {
  if (!suggest.open) return null;
  return (
    <div className="suggest" id={id} role="listbox" aria-label={RECENT_SEARCHES_HEADING}>
      <p className="suggest-head">{RECENT_SEARCHES_HEADING}</p>
      {suggest.hasItems ? (
        suggest.items.map((r, i) => (
          <div
            key={r.q + "|" + i}
            id={`${id}-opt-${i}`}
            role="option"
            aria-selected={i === suggest.active}
            className={"suggest-row" + (i === suggest.active ? " is-active" : "")}
            // mousedown, not click: the input must not blur before the pick.
            onMouseDown={(e) => {
              e.preventDefault();
              (onPick ?? suggest.pick)(r);
            }}
            onMouseEnter={() => suggest.setActive(i)}
          >
            <ClockIcon />
            <span className="suggest-q">{r.q || RECENT_SEARCHES_HEADING}</span>
            {r.label ? <span className="suggest-label">{r.label}</span> : null}
            <button
              type="button"
              className="suggest-forget"
              aria-label={RECENT_SEARCH_FORGET + ": " + (r.q || r.label)}
              title={RECENT_SEARCH_FORGET}
              onMouseDown={(e) => {
                e.preventDefault();
                e.stopPropagation();
                suggest.forget(r);
              }}
            >
              <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true"><path d="m6 6 12 12M18 6 6 18" /></svg>
            </button>
          </div>
        ))
      ) : (
        <p className="suggest-empty">{RECENT_SEARCHES_HEADING}: —</p>
      )}
      {suggest.items.length > 0 ? (
        <button
          type="button"
          className="suggest-clear"
          onMouseDown={(e) => {
            e.preventDefault();
            suggest.clear();
          }}
        >
          {RECENT_SEARCHES_CLEAR}
        </button>
      ) : null}
    </div>
  );
}

function ClockIcon() {
  return (
    <svg className="suggest-clock" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" aria-hidden="true">
      <circle cx="12" cy="12" r="8.5" />
      <path d="M12 7.5V12l3 2" />
    </svg>
  );
}

/** Outside-click / blur closing, shared by both boxes: a panel that stays open
 *  after somebody has clicked somewhere else is a panel in the way. */
export function useCloseOnOutside<T extends HTMLElement>(onClose: () => void) {
  const ref = useRef<T | null>(null);
  useEffect(() => {
    const onDown = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) onClose();
    };
    document.addEventListener("mousedown", onDown);
    return () => document.removeEventListener("mousedown", onDown);
  }, [onClose]);
  return ref;
}
