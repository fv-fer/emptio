import Link from "next/link";
import { gw } from "@/lib/gateway";
import { ListingCard } from "@/components/listing-card";
import {
  HOME_CATEGORIES_HEADING, HOME_HERO_ACCENT, HOME_HERO_LEAD, HOME_SEARCH_BUTTON,
  HOME_SEARCH_PLACEHOLDER, HOME_SUBTITLE, RECOMMENDATIONS_EMPTY, RECOMMENDED_HEADING,
  POOL_LABEL,
} from "@emptio/i18n";

export const dynamic = "force-dynamic";

export default async function HomePage() {
  const gwApi = gw();
  const [categories, recs] = await Promise.all([
    gwApi.categories().catch(() => []),
    gwApi.recommendations({ limit: 8 }).catch(() => ({ items: [], next_cursor: "", pool: "empty" })),
  ]);

  return (
    <div className="space-y-12">
      <section className="text-center">
        <h1 className="font-display text-4xl font-extrabold tracking-tight">
          {HOME_HERO_LEAD} <span className="hl">{HOME_HERO_ACCENT}</span>.
        </h1>
        <p className="mx-auto mt-3 max-w-md text-muted">
          {HOME_SUBTITLE}
        </p>
        <form action="/search" className="mx-auto mt-6 flex max-w-md overflow-hidden rounded-full border border-bdr bg-white shadow-sm">
          <input name="q" placeholder={HOME_SEARCH_PLACEHOLDER} className="w-full px-5 py-3 outline-none" />
          <button className="bg-accent px-6 font-semibold text-white hover:bg-accent-strong">{HOME_SEARCH_BUTTON}</button>
        </form>
      </section>

      <section>
        <h2 className="mb-4 font-display text-xl font-bold">{HOME_CATEGORIES_HEADING}</h2>
        <div className="flex flex-wrap gap-2">
          {categories.map((c) => (
            <Link key={c.id} href={"/search?category_id=" + c.id} className="rounded-full border border-bdr bg-white px-4 py-2 text-sm font-medium hover:border-accent">
              {c.name}
            </Link>
          ))}
        </div>
      </section>

      <section>
        <div className="mb-4 flex items-baseline justify-between">
          <h2 className="font-display text-xl font-bold">{RECOMMENDED_HEADING}</h2>
          <span className="font-mono text-xs uppercase tracking-wide text-muted">{POOL_LABEL}{recs.pool}</span>
        </div>
        {recs.items.length === 0 ? (
          <p className="rounded-lg border border-dashed border-bdr p-8 text-center text-muted">
            {RECOMMENDATIONS_EMPTY}
          </p>
        ) : (
          <div className="grid grid-cols-1 gap-5 sm:grid-cols-2 lg:grid-cols-4">
            {recs.items.map((l) => <ListingCard key={l.id} listing={l} />)}
          </div>
        )}
      </section>
    </div>
  );
}
