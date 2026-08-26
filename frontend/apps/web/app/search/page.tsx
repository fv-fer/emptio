import { gw } from "@/lib/gateway";
import { SearchView } from "@/components/search-view";
import {
  RESULTS_FOR_PREFIX, RESULTS_FOUND_SUFFIX, RESULTS_HEADING, RESULTS_QUOTE_END,
} from "@emptio/i18n";
import type { AttributeField, Category } from "@emptio/api";

export const dynamic = "force-dynamic";

const PER_PAGE = 24;

interface Params {
  q?: string; category_id?: string; page?: string;
  price_min?: string; price_max?: string;
  [key: string]: string | undefined;
}

export default async function SearchPage({ searchParams }: { searchParams: Promise<Params> }) {
  const sp = await searchParams;
  const pageNum = Math.max(1, Number(sp.page) || 1);
  const api = gw();
  const [page, categories, attrDefs, cities] = await Promise.all([
    api.search({ q: sp.q, category_id: sp.category_id, page: pageNum, per_page: PER_PAGE })
      .catch(() => ({ items: [], total: 0 })),
    api.categories().catch(() => [] as Category[]),
    sp.category_id
      ? api.categoryAttributes(sp.category_id).catch(() => [] as AttributeField[])
      : Promise.resolve([] as AttributeField[]),
    api.locations().catch(() => []),
  ]);

  const roots = categories.filter((c) => !c.parent_id);
  const active = categories.find((c) => c.id === sp.category_id);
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
    active ? chip(active.name, "category_id") : null,
    sp.price_min ? chip("≥ " + sp.price_min + " €", "price_min") : null,
    sp.price_max ? chip("≤ " + sp.price_max + " €", "price_max") : null,
    sp.condition ? chip(sp.condition, "condition") : null,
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
      categoryId={sp.category_id ?? ""}
      activeName={active?.name}
      total={page.total}
      items={page.items}
      pageNum={pageNum}
      hasMore={hasMore}
      roots={roots}
      attrDefs={attrDefs}
      cities={cities}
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
