import { gw } from "@/lib/gateway";
import { ListingCard } from "@/components/listing-card";
import {
  NEXT_PAGE, NO_MATCHES, PREVIOUS_PAGE, RESULTS_FOUND_SUFFIX, RESULTS_FOR_PREFIX,
  RESULTS_HEADING, RESULTS_QUOTE_END,
} from "@emptio/i18n";

export const dynamic = "force-dynamic";

const PER_PAGE = 24;

interface Params { q?: string; category_id?: string; page?: string }

export default async function SearchPage({ searchParams }: { searchParams: Promise<Params> }) {
  const sp = await searchParams;
  // The search endpoint is page-based (page/per_page); keep page>=1.
  const pageNum = Math.max(1, Number(sp.page) || 1);
  const page = await gw()
    .search({ q: sp.q, category_id: sp.category_id, page: pageNum, per_page: PER_PAGE })
    .catch(() => ({ items: [], total: 0 }));

  const hasMore = page.total > pageNum * PER_PAGE;
  const href = (extra: Record<string, string>) => {
    const all = { ...(sp as Record<string, string>), ...extra };
    for (const k of Object.keys(all)) if (all[k] === undefined || all[k] === "") delete all[k];
    return "/search?" + new URLSearchParams(all).toString();
  };

  return (
    <div className="space-y-6">
      <h1 className="font-display text-2xl font-extrabold">
        {RESULTS_HEADING}{sp.q ? <>{RESULTS_FOR_PREFIX}<span className="hl">{sp.q}</span>{RESULTS_QUOTE_END}</> : null}
        {page.total > 0 ? <span className="ml-2 font-mono text-xs font-normal uppercase tracking-wide text-muted">{page.total}{RESULTS_FOUND_SUFFIX}</span> : null}
      </h1>
      {page.items.length === 0 ? (
        <p className="rounded-lg border border-dashed border-bdr p-10 text-center text-muted">{NO_MATCHES}</p>
      ) : (
        <div className="grid grid-cols-1 gap-5 sm:grid-cols-2 lg:grid-cols-4">
          {page.items.map((l) => <ListingCard key={l.id} listing={l} />)}
        </div>
      )}
      {(pageNum > 1 || hasMore) && (
        <nav className="flex items-center justify-center gap-4 text-sm font-semibold">
          {pageNum > 1 ? (
            <a className="rounded-full border border-bdr bg-white px-6 py-3 hover:border-accent"
               href={href({ page: String(pageNum - 1) })}>{PREVIOUS_PAGE}</a>
          ) : null}
          {hasMore ? (
            <a className="rounded-full border border-bdr bg-white px-6 py-3 hover:border-accent"
               href={href({ page: String(pageNum + 1) })}>{NEXT_PAGE}</a>
          ) : null}
        </nav>
      )}
    </div>
  );
}
