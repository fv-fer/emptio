import Link from "next/link";
import { gw } from "@/lib/gateway";
import { ListingCard } from "@/components/listing-card";
import { HomeSearch } from "@/components/home-search";
import { categoryGlyph } from "@/components/category-glyph";
import type { Category } from "@emptio/api";
import {
  HOME_ALL_CATEGORIES, HOME_CATEGORIES_HEADING,
  HOME_EYEBROW, HOME_HERO_ACCENT, HOME_HERO_LEAD, HOME_POPULAR_LABEL,
  HOME_POPULAR_TERMS, HOME_SUBTITLE,
  RECOMMENDATIONS_EMPTY, RECOMMENDED_HEADING, POOL_LABEL, POOL_LABELS,
} from "@emptio/i18n";

export const dynamic = "force-dynamic";

// The search backend matches category ids exactly, so a parent category (a
// root tile on this page) must filter its whole subtree explicitly — the
// same category_ids contract the home widget emits.
function subtreeIds(rootId: string, categories: Category[]): string[] {
  const children = new Map<string, string[]>();
  for (const c of categories) {
    const k = c.parent_id ?? "";
    children.set(k, [...(children.get(k) ?? []), c.id]);
  }
  const out = [rootId];
  let frontier = [rootId];
  while (frontier.length) {
    const next: string[] = [];
    for (const f of frontier) {
      for (const c of children.get(f) ?? []) {
        out.push(c);
        next.push(c);
      }
    }
    frontier = next;
  }
  return out;
}

function categoryHref(id: string, categories: Category[]): string {
  const ids = subtreeIds(id, categories);
  return "/search?" + (ids.length > 1 ? "category_ids=" + ids.join(",") : "category_id=" + id);
}

export default async function HomePage() {
  const gwApi = gw();
  const [categories, recs, cities, counties] = await Promise.all([
    gwApi.categories().catch(() => []),
    gwApi.recommendations({ limit: 8 }).catch(() => ({ items: [], next_cursor: "", pool: "empty" })),
    gwApi.locations().catch(() => []),
    gwApi.counties().catch(() => []),
  ]);
  const roots = categories.filter((c) => !c.parent_id).slice(0, 8);

  return (
    <div>
      <section className="search-hero">
        <div style={{ maxWidth: 880, marginInline: "auto" }}>
          <p className="eyebrow">{HOME_EYEBROW}</p>
          <h1>{HOME_HERO_LEAD} <span className="hl">{HOME_HERO_ACCENT}</span>.</h1>
          <p className="lead" style={{ margin: "10px auto 28px" }}>{HOME_SUBTITLE}</p>
          <HomeSearch categories={categories} cities={cities} counties={counties} />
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
            <Link key={c.id} href={categoryHref(c.id, categories)} className="cat-tile">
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
            <p className="meta" style={{ marginTop: 4 }}>{POOL_LABEL}{POOL_LABELS[recs.pool] ?? recs.pool}</p>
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
