"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import Link from "next/link";
import type { AttributeField, Category, Listing, LocationNode } from "@emptio/api";
import { hrefFor, mapHref } from "@/lib/search-params";
import { ListingCard } from "@/components/listing-card";
import { SearchFilters } from "@/components/search-filters";
import { RemindMe } from "@/components/remind-me";
import { RecordSearch } from "@/components/record-search";
import { hasFilters } from "@/lib/search-filters";
import {
  FILTERS_REMOVE_ARIA, MAP_VIEW, NEXT_PAGE, NO_MATCHES, PREVIOUS_PAGE, FILTERS_HEADING,
  SORT_LABEL, SORT_OPTIONS, VIEW_TOGGLE_GRID, VIEW_TOGGLE_LIST,
} from "@emptio/i18n";

interface Chip {
  label: string;
  href: string;
}

interface Props {
  q: string;
  categoryId: string;
  activeName?: string;
  total: number;
  items: Listing[];
  pageNum: number;
  hasMore: boolean;
  categories: Category[];
  attrDefs: AttributeField[];
  cities: LocationNode[];
  counties: LocationNode[];
  current: Record<string, string>;
  chips: Chip[];
  heading: React.ReactNode;
  /** The generated name for a saved search ("bicikl · Bicikli · Zagreb"),
   *  built by the page that has the taxonomy loaded. */
  searchName: string;
}

const VIEW_KEY = "emptio.searchView";

export function SearchView({ q, categoryId, activeName, total, items, pageNum, hasMore, categories, attrDefs, cities, counties, current, chips, heading, searchName }: Props) {
  const router = useRouter();
  const [sheetOpen, setSheetOpen] = useState(false);
  const [view, setView] = useState<"grid" | "list">("grid");

  useEffect(() => {
    const saved = localStorage.getItem(VIEW_KEY);
    if (saved === "grid" || saved === "list") setView(saved);
  }, []);
  useEffect(() => {
    localStorage.setItem(VIEW_KEY, view);
  }, [view]);

  const sort = current.sort ?? "views_desc";

  // NOTE: hrefFor is built from the `current` params prop, not
  // window.location — the Next/Prev buttons render during SSR.
  // "Obavijesti me" belongs to a search somebody actually made. An empty
  // /search (no query, no filters) has nothing to be reminded about — and the
  // service refuses it as well, which is the same rule stated twice on purpose.
  const canRemind = hasFilters(current) || q.trim() !== "";

  return (
    <div className="search-layout">
      {/* Records this search for the box's memory (submitted = asked for). */}
      <RecordSearch q={q} current={current} label={searchName} />
      <aside>
        <SearchFilters
          q={q}
          categoryId={categoryId}
          categories={categories}
          defs={attrDefs}
          current={current}
          cities={cities}
          counties={counties}
          open={sheetOpen}
          onToggle={setSheetOpen}
        />
      </aside>

      <div style={{ minWidth: 0 }}>
        <h1 style={{ marginBottom: 18 }}>{heading}</h1>
        <div className="toolbar">
          <div className="chips" aria-live="polite">
            {chips.map((c) => (
              <span key={c.label} className="chip">
                {c.label}
                <Link href={c.href} aria-label={FILTERS_REMOVE_ARIA + ": " + c.label}><svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2"><path d="m6 6 12 12M18 6 6 18" /></svg></Link>
              </span>
            ))}
          </div>
          <div className="row" style={{ gap: 12 }}>
            {total > 0 && <span className="meta">{total} · {activeName ?? "svi"}</span>}
            <div className="view-toggle" role="group" aria-label={VIEW_TOGGLE_GRID + " / " + VIEW_TOGGLE_LIST}>
              <button
                type="button"
                className={view === "grid" ? "active" : ""}
                aria-label={VIEW_TOGGLE_GRID}
                aria-pressed={view === "grid"}
                title={VIEW_TOGGLE_GRID}
                onClick={() => setView("grid")}
              >
                <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden="true"><rect x="4" y="4" width="7" height="7" rx="1.5" /><rect x="13" y="4" width="7" height="7" rx="1.5" /><rect x="4" y="13" width="7" height="7" rx="1.5" /><rect x="13" y="13" width="7" height="7" rx="1.5" /></svg>
              </button>
              <button
                type="button"
                className={view === "list" ? "active" : ""}
                aria-label={VIEW_TOGGLE_LIST}
                aria-pressed={view === "list"}
                title={VIEW_TOGGLE_LIST}
                onClick={() => setView("list")}
              >
                <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden="true"><rect x="4" y="5" width="6" height="6" rx="1.2" /><rect x="4" y="13" width="6" height="6" rx="1.2" /><path d="M13 8h7M13 16h7" /></svg>
              </button>
            </div>
            {/* Swap to the map view — same URL params, so every active filter
                carries over (the /map page links back with LIST_VIEW). */}
            <Link className="btn btn-secondary" style={{ minHeight: 42 }} href={mapHref(current, {})}>{MAP_VIEW}</Link>
            <label className="sort-wrap">
              <span className="sort-label">{SORT_LABEL}</span>
              <select
                className="sort-select"
                value={sort}
                aria-label={SORT_LABEL}
                onChange={(e) => {
                  // Sort is part of the URL so the server-side fetch applies it.
                  router.push(hrefFor(current, { sort: e.target.value, page: "" }));
                }}
              >
                {SORT_OPTIONS.map((o) => (
                  <option key={o.value} value={o.value}>{o.label}</option>
                ))}
              </select>
              <svg className="sort-caret" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true"><path d="m7 10 5 5 5-5" /></svg>
            </label>
            {canRemind ? <RemindMe q={q} current={current} name={searchName} /> : null}
            <button className="btn btn-secondary btn-filter-toggle" style={{ minHeight: 42 }} onClick={() => setSheetOpen(true)}>
              <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7"><path d="M4 7h16M7 12h10M10 17h4" /></svg>
              {FILTERS_HEADING}
            </button>
          </div>
        </div>

        {items.length === 0 ? (
          <p className="rounded-xl border border-dashed border-bdr p-10 text-center text-muted">{NO_MATCHES}</p>
        ) : (
          <div className={view === "grid" ? "results-grid" : "results-list"}>
            {items.map((l) => <ListingCard key={l.id} listing={l} variant={view} />)}
          </div>
        )}

        {(pageNum > 1 || hasMore) && (
          <nav className="row" style={{ justifyContent: "center", marginTop: 28 }}>
            {pageNum > 1 ? (
              <Link className="btn btn-secondary" href={hrefFor(current, { page: String(pageNum - 1) })}>{PREVIOUS_PAGE}</Link>
            ) : null}
            {hasMore ? (
              <Link className="btn btn-secondary" href={hrefFor(current, { page: String(pageNum + 1) })}>{NEXT_PAGE}</Link>
            ) : null}
          </nav>
        )}
      </div>
    </div>
  );
}
