"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { RecentSearchesPanel, useCloseOnOutside, useSearchSuggest } from "@/components/search-suggest";
import { rememberSearch } from "@/lib/recent-searches";
import { SEARCH_ARIA_LABEL, SEARCH_PLACEHOLDER } from "@emptio/i18n";

/**
 * The search box in the nav: a form, plus the recent-search panel.
 *
 * It stays a real form (Enter submits, the query travels as `?q=`) because that
 * is what a search box IS — the panel only replaces the value when a row is
 * picked, and even then it navigates to that search's own URL, filters and all.
 */
export function NavSearch() {
  const router = useRouter();
  const [q, setQ] = useState("");
  const suggest = useSearchSuggest(q);
  const boxRef = useCloseOnOutside<HTMLFormElement>(() => suggest.setOpen(false));

  const go = () => {
    const text = q.trim();
    if (!text) return;
    // Recorded on SUBMIT (never per keystroke): a history of half-typed words
    // is not a history of searches.
    void rememberSearch(text, {}, "");
    router.push("/search?q=" + encodeURIComponent(text));
  };

  return (
    <form
      className="nav-search"
      role="search"
      ref={boxRef}
      onSubmit={(e) => {
        e.preventDefault();
        suggest.setOpen(false);
        go();
      }}
    >
      <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden="true"><circle cx="11" cy="11" r="7" /><path d="m20 20-3.5-3.5" /></svg>
      <input
        type="search"
        name="q"
        value={q}
        onChange={(e) => setQ(e.target.value)}
        onFocus={() => {
          suggest.setOpen(true);
          suggest.ensure();
        }}
        onKeyDown={(e) => suggest.onKeyDown(e)}
        placeholder={SEARCH_PLACEHOLDER}
        aria-label={SEARCH_ARIA_LABEL}
        role="combobox"
        aria-expanded={suggest.open}
        aria-controls="nav-suggest"
        aria-autocomplete="list"
        aria-activedescendant={suggest.active >= 0 ? `nav-suggest-opt-${suggest.active}` : undefined}
      />
      <RecentSearchesPanel id="nav-suggest" suggest={suggest} />
    </form>
  );
}
