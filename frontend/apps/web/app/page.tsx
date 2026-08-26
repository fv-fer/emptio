import Link from "next/link";
import { gw } from "@/lib/gateway";
import { ListingCard } from "@/components/listing-card";
import {
  HOME_ALL_CATEGORIES, HOME_ALL_LOCATIONS, HOME_CATEGORIES_HEADING,
  HOME_EYEBROW, HOME_HERO_ACCENT, HOME_HERO_LEAD, HOME_HERO_PLACEHOLDER,
  HOME_POPULAR_LABEL, HOME_POPULAR_TERMS, HOME_SEARCH_BUTTON, HOME_SUBTITLE,
  RECOMMENDATIONS_EMPTY, RECOMMENDED_HEADING, POOL_LABEL,
} from "@emptio/i18n";

export const dynamic = "force-dynamic";

const CATEGORY_GLYPHS: Record<string, React.ReactNode> = {
  motors: <><path d="M4 15l1.6-4.5A2 2 0 0 1 7.5 9h9a2 2 0 0 1 1.9 1.5L20 15" /><rect x="3.5" y="15" width="17" height="4" rx="1.5" /><circle cx="7.5" cy="19" r="1.6" /><circle cx="16.5" cy="19" r="1.6" /></>,
  realestate: <><rect x="4" y="10" width="16" height="6" rx="2" /><path d="M6 10V8a2 2 0 0 1 2-2h8a2 2 0 0 1 2 2v2M5 16v2M19 16v2" /></>,
  electronics: <><rect x="8" y="3.5" width="8" height="17" rx="2" /><path d="M11 17.5h2" /></>,
  "house-garden-tools": <><path d="m3 11 9-7 9 7" /><path d="M5 9.5V20h14V9.5" /><path d="M10 20v-5h4v5" /></>,
  "fashion-beauty": <><path d="m8.5 4-4 2.5L6 10l2-1v10h8V9l2 1 1.5-3.5L15.5 4a3.5 3.5 0 0 1-7 0z" /></>,
  "kids-baby": <><circle cx="7.5" cy="17.5" r="2" /><circle cx="15.5" cy="17.5" r="2" /><path d="M5.5 13h8.5a3.5 3.5 0 0 0 3.5-3.5V9h1.5" /></>,
  "sports-hobby": <><circle cx="12" cy="12" r="8" /><path d="M12 4v16M4.8 8.5c4.5 2.6 9.9 2.6 14.4 0M4.8 15.5c4.5-2.6 9.9-2.6 14.4 0" /></>,
  "tickets-events": <><path d="M4 8a2 2 0 0 1 2-2h12a2 2 0 0 1 2 2v2a2 2 0 0 0 0 4v2a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2v-2a2 2 0 0 0 0-4z" /><path d="M14 6v12" /></>,
  "jobs-services": <><rect x="3.5" y="7.5" width="17" height="12" rx="2" /><path d="M9 7.5V6a2 2 0 0 1 2-2h2a2 2 0 0 1 2 2v1.5" /><path d="M3.5 12.5h17" /></>,
  "business-industrial": <><circle cx="12" cy="12" r="3.2" /><path d="M12 3.5v3M12 17.5v3M3.5 12h3M17.5 12h3M6 6l2.1 2.1M15.9 15.9 18 18M18 6l-2.1 2.1M8.1 15.9 6 18" /></>,
  pets: <><circle cx="12" cy="14.5" r="3.2" /><circle cx="7.2" cy="10.5" r="1.7" /><circle cx="12" cy="8" r="1.7" /><circle cx="16.8" cy="10.5" r="1.7" /></>,
  donations: <><path d="M12 20s-7.5-4.7-9.3-9A4.6 4.6 0 0 1 12 6.8 4.6 4.6 0 0 1 21.3 11c-1.8 4.3-9.3 9-9.3 9z" /></>,
};

function categoryGlyph(id: string): React.ReactNode {
  const inner = CATEGORY_GLYPHS[id] ?? <path d="M4 6h16M4 12h10M4 18h13" />;
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden="true">{inner}</svg>
  );
}

export default async function HomePage() {
  const gwApi = gw();
  const [categories, recs, cities] = await Promise.all([
    gwApi.categories().catch(() => []),
    gwApi.recommendations({ limit: 8 }).catch(() => ({ items: [], next_cursor: "", pool: "empty" })),
    gwApi.locations().catch(() => []),
  ]);
  const roots = categories.filter((c) => !c.parent_id).slice(0, 8);

  return (
    <div>
      <section className="search-hero">
        <div style={{ maxWidth: 880, marginInline: "auto" }}>
          <p className="eyebrow">{HOME_EYEBROW}</p>
          <h1>{HOME_HERO_LEAD} <span className="hl">{HOME_HERO_ACCENT}</span>.</h1>
          <p className="lead" style={{ margin: "10px auto 28px" }}>{HOME_SUBTITLE}</p>
          <form className="big-search" action="/search">
            <div className="cat">
              <select name="category_id" aria-label={HOME_CATEGORIES_HEADING}>
                <option value="">{HOME_ALL_CATEGORIES}</option>
                {roots.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
              </select>
            </div>
            <div className="q">
              <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8"><circle cx="11" cy="11" r="7" /><path d="m20 20-3.5-3.5" /></svg>
              <input type="search" name="q" placeholder={HOME_HERO_PLACEHOLDER} aria-label="Upit za pretragu" />
            </div>
            <div className="loc">
              <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8"><path d="M12 21s7-5.5 7-11a7 7 0 1 0-14 0c0 5.5 7 11 7 11z" /><circle cx="12" cy="10" r="2.5" /></svg>
              <select name="location_id" aria-label="Lokacija">
                <option value="">{HOME_ALL_LOCATIONS}</option>
                {cities.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
              </select>
            </div>
            <button className="btn btn-search" type="submit">{HOME_SEARCH_BUTTON}</button>
          </form>
          <div className="chip-row">
            <span className="chip-label">{HOME_POPULAR_LABEL}</span>
            {HOME_POPULAR_TERMS.map((t) => (
              <a key={t} className="tag" href={"/search?q=" + encodeURIComponent(t)}>{t}</a>
            ))}
          </div>
        </div>
      </section>

      <section className="section">
        <div className="row-between" style={{ marginBottom: "var(--gap-md)" }}>
          <h2>{HOME_CATEGORIES_HEADING}</h2>
          <Link className="btn btn-ghost" href="/search">{HOME_ALL_CATEGORIES} →</Link>
        </div>
        <div className="grid-4">
          {roots.map((c) => (
            <Link key={c.id} href={"/search?category_id=" + c.id} className="cat-tile">
              <span className="cat-mark">{categoryGlyph(c.id)}</span>
              <span>{c.name}</span>
            </Link>
          ))}
        </div>
      </section>

      <section className="section">
        <div className="row-between" style={{ marginBottom: "var(--gap-md)" }}>
          <div>
            <h2>{RECOMMENDED_HEADING}</h2>
            <p className="meta" style={{ marginTop: 4 }}>{POOL_LABEL}{recs.pool}</p>
          </div>
          <Link className="btn btn-ghost" href="/search">{HOME_ALL_CATEGORIES} →</Link>
        </div>
        {recs.items.length === 0 ? (
          <p className="rounded-xl border border-dashed border-bdr p-8 text-center text-muted">{RECOMMENDATIONS_EMPTY}</p>
        ) : (
          <div className="grid-4">{recs.items.map((l) => <ListingCard key={l.id} listing={l} />)}</div>
        )}
      </section>
    </div>
  );
}
