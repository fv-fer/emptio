"use client";

import { useState } from "react";
import Link from "next/link";
import type { AttributeField, Category, Listing, LocationNode } from "@emptio/api";
import { ListingCard } from "@/components/listing-card";
import { SearchFilters } from "@/components/search-filters";
import {
  FILTERS_REMOVE_ARIA, NEXT_PAGE, NO_MATCHES, PREVIOUS_PAGE, FILTERS_HEADING,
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
  roots: Category[];
  attrDefs: AttributeField[];
  cities: LocationNode[];
  current: Record<string, string>;
  chips: Chip[];
  heading: React.ReactNode;
}

export function SearchView({ q, categoryId, activeName, total, items, pageNum, hasMore, roots, attrDefs, cities, current, chips, heading }: Props) {
  const [sheetOpen, setSheetOpen] = useState(false);

  return (
    <div className="search-layout">
      <aside>
        <SearchFilters
          q={q}
          categoryId={categoryId}
          roots={roots}
          defs={attrDefs}
          current={current}
          cities={cities}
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
            <button className="btn btn-secondary btn-filter-toggle" style={{ minHeight: 42 }} onClick={() => setSheetOpen(true)}>
              <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7"><path d="M4 7h16M7 12h10M10 17h4" /></svg>
              {FILTERS_HEADING}
            </button>
          </div>
        </div>

        {items.length === 0 ? (
          <p className="rounded-xl border border-dashed border-bdr p-10 text-center text-muted">{NO_MATCHES}</p>
        ) : (
          <div className="results-grid">
            {items.map((l) => <ListingCard key={l.id} listing={l} />)}
          </div>
        )}

        {(pageNum > 1 || hasMore) && (
          <nav className="row" style={{ justifyContent: "center", marginTop: 28 }}>
            {pageNum > 1 ? (
              <Link className="btn btn-secondary" href={href({ page: String(pageNum - 1) })}>{PREVIOUS_PAGE}</Link>
            ) : null}
            {hasMore ? (
              <Link className="btn btn-secondary" href={href({ page: String(pageNum + 1) })}>{NEXT_PAGE}</Link>
            ) : null}
          </nav>
        )}
      </div>
    </div>
  );
}

function href(extra: Record<string, string>): string {
  const sp = new URLSearchParams(window.location.search);
  for (const [k, v] of Object.entries(extra)) {
    if (v === "") sp.delete(k); else sp.set(k, v);
  }
  const s = sp.toString();
  return "/search" + (s ? "?" + s : "");
}
