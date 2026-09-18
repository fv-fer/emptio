import type { SearchFilters } from "@emptio/api";
import { CONDITION_LABELS, CURRENCY_SYMBOL } from "@emptio/i18n";

/**
 * The URL params of /search are the storage format of a saved search: saving a
 * search is saving the URL somebody was looking at, and reopening one rebuilds
 * that URL. Everything below is that one round trip, in both directions.
 *
 * Money crosses the boundary in EUR — the public API's unit and the unit the
 * price inputs show — and the sweep is what converts to cents.
 */

/** The params that mean "this is a filtered search", i.e. that a reminder is
 *  worth offering. A bare query is not enough: "Obavijesti me" about a word
 *  would mail every future listing containing it, which is a subscription to
 *  the whole catalogue with extra steps. */
const FILTER_KEYS = [
  "category_id", "category_ids", "location_id", "location_ids",
  "price_min", "price_max", "condition", "lat", "radius_km",
];

/** True when the URL has filters beyond the free text (the button's gate). */
export function hasFilters(sp: Record<string, string | undefined>): boolean {
  for (const [k, v] of Object.entries(sp)) {
    if (v === undefined || v === "") continue;
    if (FILTER_KEYS.includes(k)) return true;
    if (k.startsWith("attr_")) return true;
  }
  return false;
}

/** URL params → the filter set the server stores. `attr_<key>_eq|_min|_max`
 *  becomes the three maps the search handler reads back. */
export function filtersFromParams(sp: Record<string, string | undefined>): SearchFilters {
  const f: SearchFilters = {};
  const str = (v?: string) => (v && v !== "" ? v : undefined);
  const num = (v?: string) => {
    const n = Number(v);
    return v !== undefined && v !== "" && Number.isFinite(n) ? n : undefined;
  };
  const list = (v?: string) => {
    const ids = (v ?? "").split(",").map((s) => s.trim()).filter(Boolean);
    return ids.length > 0 ? ids : undefined;
  };

  f.category_id = str(sp.category_id);
  f.category_ids = list(sp.category_ids);
  f.location_id = str(sp.location_id);
  f.location_ids = list(sp.location_ids);
  f.condition = str(sp.condition);
  f.price_min = num(sp.price_min);
  f.price_max = num(sp.price_max);
  f.lat = num(sp.lat);
  f.lon = num(sp.lon);
  f.radius_km = num(sp.radius_km) ?? undefined;

  for (const [k, v] of Object.entries(sp)) {
    if (!k.startsWith("attr_") || v === undefined || v === "") continue;
    const eq = k.match(/^attr_(.+)_eq$/);
    const min = k.match(/^attr_(.+)_min$/);
    const max = k.match(/^attr_(.+)_max$/);
    const plain = eq ? null : min ? null : max ? null : k.match(/^attr_(.+)$/);
    if (eq) (f.attr_eq ??= {})[eq[1]] = v;
    else if (min) { const n = Number(v); if (Number.isFinite(n)) (f.attr_min ??= {})[min[1]] = n; }
    else if (max) { const n = Number(v); if (Number.isFinite(n)) (f.attr_max ??= {})[max[1]] = n; }
    else if (plain) (f.attr_eq ??= {})[plain[1]] = v;
  }
  // Drop the empty containers so the fingerprint of "no filters" is stable.
  for (const key of ["attr_eq", "attr_min", "attr_max"] as const) {
    if (f[key] && Object.keys(f[key]!).length === 0) delete f[key];
  }
  return f;
}

/** The filter set → URL params, for reopening a saved or recent search. */
export function paramsFromFilters(q: string, f: SearchFilters): Record<string, string> {
  const sp: Record<string, string> = {};
  if (q) sp.q = q;
  if (f.category_id) sp.category_id = f.category_id;
  if (f.category_ids?.length) sp.category_ids = f.category_ids.join(",");
  if (f.location_id) sp.location_id = f.location_id;
  if (f.location_ids?.length) sp.location_ids = f.location_ids.join(",");
  if (f.condition) sp.condition = f.condition;
  if (f.price_min !== undefined) sp.price_min = String(f.price_min);
  if (f.price_max !== undefined) sp.price_max = String(f.price_max);
  if (f.lat !== undefined) sp.lat = String(f.lat);
  if (f.lon !== undefined) sp.lon = String(f.lon);
  if (f.radius_km !== undefined) sp.radius_km = String(f.radius_km);
  for (const [k, v] of Object.entries(f.attr_eq ?? {})) sp["attr_" + k + "_eq"] = v;
  for (const [k, v] of Object.entries(f.attr_min ?? {})) sp["attr_" + k + "_min"] = String(v);
  for (const [k, v] of Object.entries(f.attr_max ?? {})) sp["attr_" + k + "_max"] = String(v);
  return sp;
}

/** The URL that reopens a stored search. */
export function searchHref(q: string, f: SearchFilters): string {
  const s = new URLSearchParams(paramsFromFilters(q, f)).toString();
  return "/search" + (s ? "?" + s : "");
}

/** How a filter is named on screen. The search page passes the taxonomy it
 *  already loaded; a caller without it simply gets ids left out rather than
 *  hashes or slugs on the screen. */
export interface LabelResolvers {
  categoryName?: (id: string) => string | undefined;
  locationName?: (id: string) => string | undefined;
  attrLabel?: (key: string) => string | undefined;
}

/** "do 300 €" / "od 100 €" / "100–300 €". */
export function priceRangeLabel(min?: string, max?: string): string {
  const lo = min && min !== "" ? min : undefined;
  const hi = max && max !== "" ? max : undefined;
  if (lo && hi) return `${lo}–${hi} ${CURRENCY_SYMBOL}`;
  if (hi) return `do ${hi} ${CURRENCY_SYMBOL}`;
  if (lo) return `od ${lo} ${CURRENCY_SYMBOL}`;
  return "";
}

/**
 * The label of a search: what the recent-search panel shows under the query,
 * and what a saved search is named. Filters only — the query is the line above
 * it in the panel and the first part of the name in the list.
 */
export function filterLabel(sp: Record<string, string | undefined>, r: LabelResolvers = {}): string {
  const parts: string[] = [];
  const categoryId = sp.category_id ?? sp.category_ids?.split(",")[0];
  if (categoryId) {
    const name = r.categoryName?.(categoryId);
    if (name) parts.push(name);
  }
  const locationId = sp.location_id ?? sp.location_ids?.split(",")[0];
  if (locationId) {
    const name = r.locationName?.(locationId);
    if (name) parts.push(name);
  }
  const price = priceRangeLabel(sp.price_min, sp.price_max);
  if (price) parts.push(price);
  if (sp.condition) parts.push(CONDITION_LABELS[sp.condition] ?? sp.condition);

  // At most two attribute filters: a label is a memory aid, not a form.
  const attrs: string[] = [];
  for (const [k, v] of Object.entries(sp)) {
    if (!k.startsWith("attr_") || v === undefined || v === "") continue;
    const key = k.replace(/^attr_/, "").replace(/_(eq|min|max)$/, "");
    const label = r.attrLabel?.(key) ?? key;
    attrs.push(`${label}: ${v}`);
    if (attrs.length === 2) break;
  }
  parts.push(...attrs);
  return parts.join(" · ");
}

/**
 * The name of a saved search: the query, then the filters — except when the
 * query already IS the category ("bicikl" + Bicikli), where repeating it would
 * make every saved bicycle search read "bicikl · Bicikli · …".
 */
export function searchName(q: string, sp: Record<string, string | undefined>, r: LabelResolvers = {}): string {
  const label = filterLabel(sp, r);
  const text = (q ?? "").trim();
  if (!text) return label;
  const firstFilter = label.split(" · ")[0] ?? "";
  if (firstFilter && firstFilter.toLocaleLowerCase("hr") === text.toLocaleLowerCase("hr")) {
    return label;
  }
  return label ? `${text} · ${label}` : text;
}

/**
 * The identity of a search, computed the way the server does it: the query plus
 * a canonical (key-sorted) rendering of the filters. It is what makes the
 * button idempotent on the client — "is this exact search already saved?" — and
 * what dedupes the recent list, so searching the same thing twice moves an
 * entry instead of adding a twin.
 */
export function fingerprintOf(q: string, f: SearchFilters): string {
  return (q ?? "").trim() + "|" + canonical(f as Record<string, unknown>);
}

function canonical(v: unknown): string {
  if (v === null || v === undefined) return "null";
  if (Array.isArray(v)) return "[" + v.map(canonical).join(",") + "]";
  if (typeof v === "object") {
    const o = v as Record<string, unknown>;
    const keys = Object.keys(o).filter((k) => o[k] !== undefined && o[k] !== "").sort();
    return "{" + keys.map((k) => JSON.stringify(k) + ":" + canonical(o[k])).join(",") + "}";
  }
  return JSON.stringify(v);
}
