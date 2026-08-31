"use client";

// Home search: the classic hero pill (category · query · location · search)
// plus an options widget that appears BELOW the pill once a category is
// chosen — default params (price, condition, radius) and the category's own
// attribute fields. Everything maps onto GET /api/v1/search params.
import { useEffect, useMemo, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import type { AttributeField, Category, LocationNode } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import { CHEVRON_GLYPH, categoryGlyph } from "@/components/category-glyph";
import { CategoryPicker, LocationPicker } from "@/components/drill-picker";
import { PRICE_PRESETS, presetsFor } from "@/components/num-presets";
import {
  CONDITION_LABELS, FILTERS_ANY_OPTION, FILTERS_FROM, FILTERS_NO, FILTERS_PRICE_LABEL,
  FILTERS_REMOVE_ARIA, FILTERS_TO, FILTERS_YES, HOME_ATTRS_ADD,
  HOME_ATTRS_ADD_POOL, HOME_ATTRS_COUNT, HOME_ATTRS_HEADING,
  HOME_ATTRS_NONE, HOME_ATTRS_SUBCAT_HINT,
  HOME_DEFAULTS_HEADING, HOME_HERO_PLACEHOLDER, HOME_KM, HOME_RADIUS_HINT, HOME_RADIUS_LABEL,
  HOME_RADIUS_SHORT, HOME_SEARCH_BUTTON,
  HOME_SEARCH_MAPS_TO, HOME_SEARCH_SUBMIT,
} from "@emptio/i18n";

const RADII = ["10", "25", "50", "100", "250"];

interface Props {
  categories: Category[];
  cities: LocationNode[];
  counties: LocationNode[];
}

export function HomeSearch({ categories, cities, counties }: Props) {
  const router = useRouter();
  const gw = useRef(gwClient());
  const rootRef = useRef<HTMLDivElement>(null);

  const [q, setQ] = useState("");
  const [pop, setPop] = useState<null | "radius">(null);

  // category selection (the drill lives in the shared CategoryPicker)
  const [catId, setCatId] = useState("");
  const [catName, setCatName] = useState("");

  // location selection (the drill lives in the shared LocationPicker)
  const [locId, setLocId] = useState("");
  const [locName, setLocName] = useState("");
  const [locNode, setLocNode] = useState<LocationNode | null>(null);
  // Neighbourhoods of the selected city — lets a city selection expand to
  // city + its neighbourhoods (listings attach to either).
  const [locHoods, setLocHoods] = useState<LocationNode[] | undefined>(undefined);

  // default params + category attributes (the widget below the pill)
  const [radius, setRadius] = useState("");
  const [priceMin, setPriceMin] = useState("");
  const [priceMax, setPriceMax] = useState("");
  const [condition, setCondition] = useState("");
  const [attrVals, setAttrVals] = useState<Record<string, string>>({});
  const [attrs, setAttrs] = useState<AttributeField[]>([]);
  const [attrsLoading, setAttrsLoading] = useState(false);
  // "+" boolean extras: curated template + additional booleans the user adds.
  // Extras always filter on true — there is no value picker for them.
  const [extraBools, setExtraBools] = useState<string[]>([]);
  const [poolOpen, setPoolOpen] = useState(false);

  const childrenOf = useMemo(() => {
    const m = new Map<string, Category[]>();
    for (const c of categories) {
      const k = c.parent_id ?? "";
      m.set(k, [...(m.get(k) ?? []), c]);
    }
    return m;
  }, [categories]);

  // The search backend can only filter searchable attributes — no dead fields.
  useEffect(() => {
    if (!catId) { setAttrs([]); return; }
    let alive = true;
    setAttrsLoading(true);
    gw.current.categoryAttributes(catId)
      .then((a) => { if (alive) { setAttrs(a.filter((f) => f.searchable !== false)); setAttrsLoading(false); } })
      .catch(() => { if (alive) { setAttrs([]); setAttrsLoading(false); } });
    return () => { alive = false; };
  }, [catId]);

  // close the radius picker on outside click / Escape
  useEffect(() => {
    if (!pop) return;
    const onDown = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) setPop(null);
    };
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") setPop(null); };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [pop]);

  function selectCat(id: string, name: string) {
    setCatId(id);
    setCatName(name);
    setAttrVals({});
    setExtraBools([]);
    setPoolOpen(false);
  }

  function selectLoc(node: LocationNode, cityHoods?: LocationNode[]) {
    setLocId(node.id);
    setLocName(node.name);
    setLocNode(node);
    setLocHoods(cityHoods);
  }

  // The widget shows the category's curated search template (in_search), not
  // every searchable attribute; the backend can only filter searchable ones.
  const template = attrs.filter((a) => a.in_search !== false);
  const strings = template.filter((a) => a.type === "string" && !a.values?.length);
  const valued = template.filter((a) => a.values?.length);
  const booleans = template.filter((a) => a.type === "boolean");
  const numbers = template.filter((a) => a.type === "number");
  const attrCount = strings.length + valued.length + booleans.length + numbers.length;
  // "+" pool: searchable booleans the template omits.
  const extraPool = attrs.filter((a) => a.type === "boolean" && a.in_search === false);
  const attrByKey = useMemo(() => new Map(attrs.map((a) => [a.key, a])), [attrs]);
  const catHasChildren = catId ? (childrenOf.get(catId)?.length ?? 0) > 0 : false;

  const setAttr = (key: string, v: string) => setAttrVals((prev) => ({ ...prev, [key]: v }));

  const toggleExtra = (key: string) =>
    setExtraBools((prev) => (prev.includes(key) ? prev.filter((k) => k !== key) : [...prev, key]));

  // A selected category with children filters its whole subtree: the search
  // backend matches category ids exactly, so send the id list explicitly.
  // Leaves use the plain category_id param (what other pages emit).
  function subtreeIds(id: string): string[] {
    const out = [id];
    let frontier = [id];
    while (frontier.length) {
      const next: string[] = [];
      for (const f of frontier) {
        for (const c of childrenOf.get(f) ?? []) {
          out.push(c.id);
          next.push(c.id);
        }
      }
      frontier = next;
    }
    return out;
  }

  function submit(e: React.SyntheticEvent) {
    e.preventDefault();
    const p = new URLSearchParams();
    if (q.trim()) p.set("q", q.trim());
    if (catId) {
      const ids = subtreeIds(catId);
      if (ids.length > 1) p.set("category_ids", ids.join(","));
      else p.set("category_id", catId);
    }
    if (priceMin) p.set("price_min", priceMin);
    if (priceMax) p.set("price_max", priceMax);
    if (condition) p.set("condition", condition);
    // A radius defines the scope — the geo filter replaces the exact
    // location (an exact city filter would exclude neighbourhood-level
    // listings and fight the radius). Without a radius, a city selection
    // expands to city + its neighbourhoods; a county expands to its cities;
    // a neighbourhood filters exactly.
    if (locId) {
      if (locNode?.lat != null && locNode.lon != null && radius) {
        p.set("lat", String(locNode.lat));
        p.set("lon", String(locNode.lon));
        p.set("radius_km", radius);
      } else if (locNode?.type === "city" && locHoods && locHoods.length > 0) {
        p.set("location_ids", [locId, ...locHoods.map((h) => h.id)].join(","));
      } else if (locNode?.type === "county") {
        const ids = cities.filter((c) => c.parent_id === locId).map((c) => c.id);
        if (ids.length > 0) p.set("location_ids", ids.join(","));
        else p.set("location_id", locId);
      } else {
        p.set("location_id", locId);
      }
    }
    for (const [k, v] of Object.entries(attrVals)) if (v) p.set(k, v);
    for (const k of extraBools) p.set("attr_" + k + "_eq", "true");
    router.push("/search?" + p.toString());
  }

  return (
    <div ref={rootRef}>
      <form className="big-search" onSubmit={submit} role="search" aria-label="Pretraživanje">
        <div className="cat">
          <CategoryPicker categories={categories} value={catId} onSelect={selectCat} variant="hero" />
        </div>

        <div className="q">
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8"><circle cx="11" cy="11" r="7" /><path d="m20 20-3.5-3.5" /></svg>
          <input type="search" value={q} onChange={(e) => setQ(e.target.value)} placeholder={HOME_HERO_PLACEHOLDER} aria-label="Upit za pretragu" />
        </div>

        <div className="loc">
          <LocationPicker counties={counties} cities={cities} client={gw.current}
                          value={locId} onSelect={selectLoc} variant="hero" />
        </div>

        <div className="radius">
          <button type="button" className={"hs-seg" + (radius ? " has" : "")}
                  onClick={() => setPop(pop === "radius" ? null : "radius")} aria-expanded={pop === "radius"}>
            <span className="hs-label">{radius ? radius + " " + HOME_KM : HOME_RADIUS_SHORT}</span>
            <span className="hs-chev">{CHEVRON_GLYPH}</span>
          </button>
          {pop === "radius" && (
            <div className="picker-pop" role="listbox" aria-label={HOME_RADIUS_LABEL}>
              {!locId && <p className="hint" style={{ padding: "9px 12px 4px" }}>{HOME_RADIUS_HINT}</p>}
              {RADII.map((r) => (
                <div key={r} className="picker-row">
                  <button type="button" className="pkr-row-main"
                          onClick={() => { setRadius(radius === r ? "" : r); setPop(null); }}>
                    <span className="pkr-name">{r} {HOME_KM}</span>
                    {radius === r && (
                      <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" style={{ color: "var(--accent-strong)", flex: "none" }}><path d="m5 12.5 4.5 4.5L19 7.5" /></svg>
                    )}
                  </button>
                </div>
              ))}
            </div>
          )}
        </div>

        <button className="btn btn-search" type="submit">{HOME_SEARCH_BUTTON}</button>
      </form>

      {catId && (
        <div className="search-card hs-card">
          <div className="sc-defaults">
            <p className="sc-heading">{HOME_DEFAULTS_HEADING}</p>
            <div className="sc-defaults-grid">
              <label className="attr-field">
                <span className="sc-label">{FILTERS_PRICE_LABEL}</span>
                <div className="price-pair">
                  <span className="num-combo">
                    <input className="input num" type="text" inputMode="numeric" list="preset-price-min" placeholder={FILTERS_FROM} value={priceMin}
                           onChange={(e) => setPriceMin(e.target.value)} aria-label="Cijena od" />
                    <svg className="combo-chev" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" aria-hidden="true"><path d="m6 9.5 6 6 6-6" /></svg>
                  </span>
                  <span className="meta">–</span>
                  <span className="num-combo">
                    <input className="input num" type="text" inputMode="numeric" list="preset-price-max" placeholder={FILTERS_TO} value={priceMax}
                           onChange={(e) => setPriceMax(e.target.value)} aria-label="Cijena do" />
                    <svg className="combo-chev" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" aria-hidden="true"><path d="m6 9.5 6 6 6-6" /></svg>
                  </span>
                </div>
                <datalist id="preset-price-min">
                  {PRICE_PRESETS.map((v) => <option key={v} value={v} />)}
                </datalist>
                <datalist id="preset-price-max">
                  {PRICE_PRESETS.map((v) => <option key={v} value={v} />)}
                </datalist>
              </label>
              <div className="attr-field">
                <span className="sc-label">Stanje</span>
                <div className="cond-chips" role="group" aria-label="Stanje">
                  {Object.entries(CONDITION_LABELS).map(([k, label]) => (
                    <button key={k} type="button" className={"chip pick" + (condition === k ? " sel" : "")}
                            onClick={() => setCondition(condition === k ? "" : k)}>
                      {label}
                    </button>
                  ))}
                </div>
              </div>
            </div>
          </div>

          <div className="sc-attrs">
            <div className="sc-attrs-head">
              <span className="pk-glyph">{categoryGlyph(catId)}</span>
              <strong>{HOME_ATTRS_HEADING} · {catName}</strong>
            </div>
            {attrsLoading && <p className="hint" style={{ padding: 12 }}>…</p>}
            {!attrsLoading && attrCount === 0 && (
              <p className="hint" style={{ padding: 12 }}>{catHasChildren ? HOME_ATTRS_SUBCAT_HINT : HOME_ATTRS_NONE}</p>
            )}
            {!attrsLoading && attrCount > 0 && (
              <>
                <div className="attr-grid">
                  {strings.map((d) => (
                    <label key={d.key} className="attr-field">
                      <span className="sc-label">{d.label}</span>
                      <input className="input" type="text" placeholder={FILTERS_ANY_OPTION}
                             value={attrVals["attr_" + d.key + "_eq"] ?? ""}
                             onChange={(e) => setAttr("attr_" + d.key + "_eq", e.target.value)} />
                    </label>
                  ))}
                  {valued.map((d) => (
                    <label key={d.key} className="attr-field">
                      <span className="sc-label">{d.label}</span>
                      <select className="input" value={attrVals["attr_" + d.key + "_eq"] ?? ""}
                              onChange={(e) => setAttr("attr_" + d.key + "_eq", e.target.value)}>
                        <option value="">{FILTERS_ANY_OPTION}</option>
                        {d.values!.map((v) => <option key={v} value={v}>{v}</option>)}
                      </select>
                    </label>
                  ))}
                  {numbers.map((d) => {
                    const presets = presetsFor(d.key);
                    return (
                      <label key={d.key} className="attr-field">
                        <span className="sc-label">{d.label}</span>
                        <div className="price-pair">
                          <span className="num-combo">
                            <input className="input num" type="text" inputMode="numeric" placeholder={FILTERS_FROM} value={attrVals["attr_" + d.key + "_min"] ?? ""}
                                   list={presets ? "preset-" + d.key + "-min" : undefined}
                                   onChange={(e) => setAttr("attr_" + d.key + "_min", e.target.value)} />
                            {presets && (
                              <svg className="combo-chev" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" aria-hidden="true"><path d="m6 9.5 6 6 6-6" /></svg>
                            )}
                          </span>
                          <span className="meta">–</span>
                          <span className="num-combo">
                            <input className="input num" type="text" inputMode="numeric" placeholder={FILTERS_TO} value={attrVals["attr_" + d.key + "_max"] ?? ""}
                                   list={presets ? "preset-" + d.key + "-max" : undefined}
                                   onChange={(e) => setAttr("attr_" + d.key + "_max", e.target.value)} />
                            {presets && (
                              <svg className="combo-chev" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" aria-hidden="true"><path d="m6 9.5 6 6 6-6" /></svg>
                            )}
                          </span>
                        </div>
                        {presets && (
                          <>
                            <datalist id={"preset-" + d.key + "-min"}>
                              {presets.map((v) => <option key={v} value={v} />)}
                            </datalist>
                            <datalist id={"preset-" + d.key + "-max"}>
                              {presets.map((v) => <option key={v} value={v} />)}
                            </datalist>
                          </>
                        )}
                      </label>
                    );
                  })}
                  {booleans.map((d) => (
                    <label key={d.key} className="attr-field">
                      <span className="sc-label">{d.label}</span>
                      <select className="input" value={attrVals["attr_" + d.key + "_eq"] ?? ""}
                              onChange={(e) => setAttr("attr_" + d.key + "_eq", e.target.value)}>
                        <option value="">{FILTERS_ANY_OPTION}</option>
                        <option value="true">{FILTERS_YES}</option>
                        <option value="false">{FILTERS_NO}</option>
                      </select>
                    </label>
                  ))}
                </div>
                <p className="meta" style={{ marginTop: 10 }}>{HOME_ATTRS_COUNT(attrCount)}</p>
              </>
            )}

            {!attrsLoading && (extraPool.length > 0 || extraBools.length > 0) && (
              <div className="attr-extras">
                {extraBools.map((k) => {
                  const d = attrByKey.get(k);
                  if (!d) return null;
                  return (
                    <div key={k} className="attr-extra">
                      <span className="sc-label">{d.label}</span>
                      <span className="chip pick sel">{FILTERS_YES}</span>
                      <button type="button" className="extra-x" aria-label={FILTERS_REMOVE_ARIA + ": " + d.label}
                              onClick={() => toggleExtra(k)}>×</button>
                    </div>
                  );
                })}
                {extraPool.length > 0 && (
                  <div className="attr-add-wrap">
                    <button type="button" className="attr-add" aria-expanded={poolOpen}
                            onClick={() => setPoolOpen((o) => !o)}>
                      <span className="plus">+</span>{HOME_ATTRS_ADD}
                    </button>
                    {poolOpen && (
                      <div className="attr-pool" role="listbox" aria-label={HOME_ATTRS_ADD}>
                        <p className="hint" style={{ padding: "9px 12px 2px" }}>{HOME_ATTRS_ADD_POOL}</p>
                        {extraPool.map((d) => {
                          const on = extraBools.includes(d.key);
                          return (
                            <button key={d.key} type="button" className={"attr-pool-item" + (on ? " on" : "")}
                                    onClick={() => toggleExtra(d.key)}>
                              <span className="pkr-name">{d.label}</span>
                              {on && (
                                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" style={{ color: "var(--accent-strong)", flex: "none" }}><path d="m5 12.5 4.5 4.5L19 7.5" /></svg>
                              )}
                            </button>
                          );
                        })}
                      </div>
                    )}
                  </div>
                )}
              </div>
            )}
          </div>

          <div className="sc-actions">
            <span className="meta">{HOME_SEARCH_MAPS_TO}</span>
            <button type="button" className="btn btn-search" onClick={submit}>{HOME_SEARCH_SUBMIT}</button>
          </div>
        </div>
      )}
    </div>
  );
}
