import { gw } from "@/lib/gateway";
import { SearchView } from "@/components/search-view";
import {
  RESULTS_FOR_PREFIX, RESULTS_FOUND_SUFFIX, RESULTS_HEADING, RESULTS_QUOTE_END,
} from "@emptio/i18n";
import type { AttributeField, Category, SearchQuery } from "@emptio/api";
import { CONDITION_LABELS } from "@emptio/i18n";

export const dynamic = "force-dynamic";

const PER_PAGE = 24;

interface Params {
  q?: string; category_id?: string; category_ids?: string; page?: string;
  price_min?: string; price_max?: string;
  [key: string]: string | undefined;
}

export default async function SearchPage({ searchParams }: { searchParams: Promise<Params> }) {
  const sp = await searchParams;
  const pageNum = Math.max(1, Number(sp.page) || 1);
  // The home widget sends category_ids (a whole subtree) for categories with
  // children; category_id is the exact-match form used elsewhere.
  const selId = sp.category_id ?? sp.category_ids?.split(",")[0];
  const api = gw();
  // Forward every filter from the URL: q/category plus price, condition,
  // location, radius and attr_* params (the chips above the results must
  // reflect filters that are actually applied, not just displayed).
  const query: SearchQuery = {
    q: sp.q,
    ...(sp.category_ids ? { category_ids: sp.category_ids } : sp.category_id ? { category_id: sp.category_id } : {}),
    page: pageNum,
    per_page: PER_PAGE,
  };
  for (const [k, v] of Object.entries(sp)) {
    if (v === undefined || v === "") continue;
    if (k in query) continue;
    query[k] = v;
  }
  const [page, categories, attrDefs, cities, counties] = await Promise.all([
    api.search(query).catch(() => ({ items: [], total: 0 })),
    api.categories().catch(() => [] as Category[]),
    selId
      ? api.categoryAttributes(selId).catch(() => [] as AttributeField[])
      : Promise.resolve([] as AttributeField[]),
    api.locations().catch(() => []),
    api.counties().catch(() => []),
  ]);

  const active = categories.find((c) => c.id === selId);
  const hasMore = page.total > pageNum * PER_PAGE;

  const href = (extra: Record<string, string>) => {
    const all = { ...(sp as Record<string, string>), ...extra };
    for (const k of Object.keys(all)) if (all[k] === undefined || all[k] === "") delete all[k];
    return "/search?" + new URLSearchParams(all).toString();
  };

  const chip = (label: string, key: string) => ({
    label,
    href: href({ [key]: "", page: "" }),
  });

  const chips = [
    sp.q ? chip(sp.q, "q") : null,
    sp.category_ids
      ? chip(active?.name ?? "kategorija", "category_ids")
      : active
        ? chip(active.name, "category_id")
        : null,
    sp.price_min ? chip("≥ " + sp.price_min + " €", "price_min") : null,
    sp.price_max ? chip("≤ " + sp.price_max + " €", "price_max") : null,
    sp.condition ? chip(CONDITION_LABELS[sp.condition] ?? sp.condition, "condition") : null,
    ...attrDefs.flatMap((d) => {
      const eq = sp["attr_" + d.key + "_eq"];
      const lo = sp["attr_" + d.key + "_min"];
      const hi = sp["attr_" + d.key + "_max"];
      return [
        eq ? chip(d.label + ": " + eq, "attr_" + d.key + "_eq") : null,
        lo ? chip(d.label + " ≥ " + lo, "attr_" + d.key + "_min") : null,
        hi ? chip(d.label + " ≤ " + hi, "attr_" + d.key + "_max") : null,
      ];
    }),
  ].filter((c): c is { label: string; href: string } => c !== null);

  return (
    <SearchView
      q={sp.q ?? ""}
      categoryId={selId ?? ""}
      activeName={active?.name}
      total={page.total}
      items={page.items}
      pageNum={pageNum}
      hasMore={hasMore}
      categories={categories}
      attrDefs={attrDefs}
      cities={cities}
      counties={counties}
      current={sp as Record<string, string>}
      chips={chips}
      heading={
        <>
          {RESULTS_HEADING}{sp.q ? <>{RESULTS_FOR_PREFIX}<span className="hl">{sp.q}</span>{RESULTS_QUOTE_END}</> : null}
          {active ? <span className="hl"> {active.name}</span> : null}
          {page.total > 0 ? <span className="meta" style={{ marginLeft: 8 }}>{page.total}{RESULTS_FOUND_SUFFIX}</span> : null}
        </>
      }
    />
  );
}
