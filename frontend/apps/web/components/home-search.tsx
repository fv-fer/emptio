"use client";

// Home search: the classic hero pill (category · query · location · search)
// plus an options widget that appears BELOW the pill once a category is
// chosen — default params (price, condition, radius) and the category's own
// attribute fields. Everything maps onto GET /api/v1/search params.
import { useEffect, useMemo, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import type { AttributeField, Category, LocationNode, VehicleManufacturer, VehicleModel } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import { useDismiss } from "@/lib/use-dismiss";
import { CHEVRON_GLYPH, categoryGlyph } from "@/components/category-glyph";
import { CategoryPicker, LocationPicker } from "@/components/drill-picker";
import { AttrFields } from "@/components/attr-fields";
import { PRICE_PRESETS } from "@/components/num-presets";
import { childrenMap, subtreeIds } from "@/lib/taxonomy";
import { applyLocation } from "@/lib/search-params";
import { RecentSearchesPanel, useCloseOnOutside, useSearchSuggest } from "@/components/search-suggest";
import { filtersFromParams, filterLabel } from "@/lib/search-filters";
import { rememberSearch } from "@/lib/recent-searches";
import {
  CONDITION_LABELS, FILTERS_ANY_OPTION, FILTERS_FROM, FILTERS_PRICE_LABEL, FILTERS_TO,
  FILTERS_REMOVE_ARIA, FILTERS_YES, HOME_ATTRS_ADD,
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

  // The hero box suggests recent searches too — the same panel, the same keys
  // (components/search-suggest.tsx). Declared after `q`: the panel filters on
  // what has been typed.
  const suggest = useSearchSuggest(q);
  const suggestRef = useCloseOnOutside<HTMLDivElement>(() => suggest.setOpen(false));

  // category selection (the drill lives in the shared CategoryPicker)
  const [catId, setCatId] = useState("");
  const [catName, setCatName] = useState("");

  // location selection (the drill lives in the shared LocationPicker)
  const [locId, setLocId] = useState("");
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
  // Vehicle-catalog cascade (manufacturer → model): when the chosen category
  // has a catalog (leaf vehicle categories such as cars), the free-text
  // brand/model filters become selects fed by the catalog. Values land in
  // attr_brand_eq / attr_model_eq — the exact-match listing attributes.
  const [vehMakes, setVehMakes] = useState<VehicleManufacturer[]>([]);
  const [vehModels, setVehModels] = useState<VehicleModel[]>([]);

  const childrenOf = useMemo(() => childrenMap(categories), [categories]);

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

  // Manufacturers mapped to the chosen category (empty for categories
  // without a catalog — the plain brand/model text inputs stay then).
  useEffect(() => {
    setVehMakes([]);
    setVehModels([]);
    if (!catId) return;
    let alive = true;
    gw.current.categoryManufacturers(catId)
      .then((ms) => { if (alive) setVehMakes(ms); })
      .catch(() => { if (alive) setVehMakes([]); });
    return () => { alive = false; };
  }, [catId]);

  // close the radius picker on outside click / Escape
  useDismiss(pop !== null, () => setPop(null), rootRef);

  function selectCat(id: string, name: string) {
    setCatId(id);
    setCatName(name);
    setAttrVals({});
    setExtraBools([]);
    setPoolOpen(false);
  }

  function selectLoc(node: LocationNode, cityHoods?: LocationNode[]) {
    setLocId(node.id);
    setLocNode(node);
    setLocHoods(cityHoods);
  }

  // The model select follows the selected manufacturer. Matching is by name:
  // the URL stores the listing attribute values (attr_brand_eq = "Volvo"),
  // which are the catalog's manufacturer/model names.
  const brandSel = attrVals["attr_brand_eq"] ?? "";
  useEffect(() => {
    setVehModels([]);
    if (!catId || !brandSel) return;
    const man = vehMakes.find((m) => m.name === brandSel);
    if (!man) return; // brand restored before makes loaded
    let alive = true;
    gw.current.manufacturerModels(catId, man.id)
      .then((ms) => { if (alive) setVehModels(ms); })
      .catch(() => { if (alive) setVehModels([]); });
    return () => { alive = false; };
  }, [catId, brandSel, vehMakes]);

  // Cascade handlers: values land in attr_<key>_eq params. Picking a new
  // manufacturer clears the model (it belonged to the old one).
  function pickFilterBrand(v: string) {
    setAttrVals((prev) => {
      const next = { ...prev };
      if (v) next["attr_brand_eq"] = v;
      else delete next["attr_brand_eq"];
      delete next["attr_model_eq"];
      return next;
    });
  }

  function pickFilterModel(v: string) {
    setAttrVals((prev) => {
      const next = { ...prev };
      if (v) next["attr_model_eq"] = v;
      else delete next["attr_model_eq"];
      return next;
    });
  }

  // The widget shows the category's curated search template (in_search), not
  // every searchable attribute; the backend can only filter searchable ones.
  const template = attrs.filter((a) => a.in_search !== false);
  const brandDef = template.find((a) => a.key === "brand");
  const modelDef = template.find((a) => a.key === "model");
  // When the category has a vehicle catalog, the brand/model free-text fields
  // are replaced by the manufacturer → model cascade below (the catalog
  // values are exactly what listings carry in those attributes).
  const cascade = vehMakes.length > 0 && !!brandDef && !!modelDef;
  const fieldDefs = cascade
    ? template.filter((a) => a.key !== "brand" && a.key !== "model")
    : template;
  const strings = fieldDefs.filter((a) => a.type === "string" && !a.values?.length);
  const valued = fieldDefs.filter((a) => a.values?.length);
  const booleans = fieldDefs.filter((a) => a.type === "boolean");
  const numbers = fieldDefs.filter((a) => a.type === "number");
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
  const subtree = (id: string) => subtreeIds(id, childrenOf);

  function submit(e: React.FormEvent) {
    e.preventDefault();
    suggest.setOpen(false);
    const p = new URLSearchParams();
    if (q.trim()) p.set("q", q.trim());
    if (catId) {
      const ids = subtree(catId);
      if (ids.length > 1) p.set("category_ids", ids.join(","));
      else p.set("category_id", catId);
    }
    if (priceMin) p.set("price_min", priceMin);
    if (priceMax) p.set("price_max", priceMax);
    if (condition) p.set("condition", condition);
    // Location contract shared with the search sidebar: radius → geo filter,
    // city → city + neighbourhoods, county → its cities, neighbourhood exact.
    applyLocation(p, locNode, radius, cities, locHoods);
    for (const [k, v] of Object.entries(attrVals)) {
      if (!v) continue;
      // A model filter without its manufacturer makes no sense (model names
      // repeat across manufacturers) — drop it.
      if (k === "attr_model_eq" && !attrVals["attr_brand_eq"]) continue;
      p.set(k, v);
    }
    for (const k of extraBools) p.set("attr_" + k + "_eq", "true");
    // Recorded on submit, with the filters this box actually set — the panel
    // offers back what the person searched for, not just the words.
    const params = Object.fromEntries(p) as Record<string, string>;
    void rememberSearch(params.q ?? "", filtersFromParams(params), filterLabel(params, {
      categoryName: (id) => categories.find((c) => c.id === id)?.name,
      locationName: (id) => [...cities, ...counties].find((l) => l.id === id)?.name,
    }));
    router.push("/search?" + p.toString());
  }

  return (
    <div ref={rootRef}>
      <form className="big-search" onSubmit={submit} role="search" aria-label="Pretraživanje">
        <div className="cat">
          <CategoryPicker categories={categories} value={catId} onSelect={selectCat} variant="hero" />
        </div>

        <div className="q" ref={suggestRef}>
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden="true"><circle cx="11" cy="11" r="7" /><path d="m20 20-3.5-3.5" /></svg>
          <input
            type="search"
            value={q}
            onChange={(e) => setQ(e.target.value)}
            onFocus={() => {
              suggest.setOpen(true);
              suggest.ensure();
            }}
            onKeyDown={(e) => suggest.onKeyDown(e)}
            placeholder={HOME_HERO_PLACEHOLDER}
            aria-label="Upit za pretragu"
            role="combobox"
            aria-expanded={suggest.open}
            aria-controls="hero-suggest"
            aria-autocomplete="list"
            aria-activedescendant={suggest.active >= 0 ? `hero-suggest-opt-${suggest.active}` : undefined}
          />
          <RecentSearchesPanel id="hero-suggest" suggest={suggest} />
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
            <div className="picker-pop" role="group" aria-label={HOME_RADIUS_LABEL}>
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
        // The options card is its own form: both the hero pill and this
        // card submit the same handler (state-driven URL building).
        <form className="search-card hs-card" onSubmit={submit}>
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
            {!attrsLoading && attrCount === 0 && !cascade && (
              <p className="hint" style={{ padding: 12 }}>{catHasChildren ? HOME_ATTRS_SUBCAT_HINT : HOME_ATTRS_NONE}</p>
            )}
            {!attrsLoading && (attrCount > 0 || cascade) && (
              <>
                <div className="attr-grid">
                  {cascade && brandDef && modelDef && (
                    <>
                      <label className="attr-field">
                        <span className="sc-label">{brandDef.label}</span>
                        <select className="input" value={brandSel} aria-label={brandDef.label}
                                onChange={(e) => pickFilterBrand(e.target.value)}>
                          <option value="">{FILTERS_ANY_OPTION}</option>
                          {vehMakes.map((m) => <option key={m.id} value={m.name}>{m.name}</option>)}
                        </select>
                      </label>
                      <label className="attr-field">
                        <span className="sc-label">{modelDef.label}</span>
                        <select className="input" value={brandSel ? (attrVals["attr_model_eq"] ?? "") : ""}
                                aria-label={modelDef.label} disabled={!brandSel}
                                onChange={(e) => pickFilterModel(e.target.value)}>
                          <option value="">{FILTERS_ANY_OPTION}</option>
                          {vehModels.map((m) => <option key={m.id} value={m.name}>{m.name}</option>)}
                        </select>
                      </label>
                    </>
                  )}
                  {attrCount > 0 && (
                    <AttrFields defs={fieldDefs} values={attrVals} idPrefix="hs" layout="home" onChange={setAttr} />
                  )}
                </div>
                {attrCount > 0 && (
                  <p className="meta" style={{ marginTop: 10 }}>{HOME_ATTRS_COUNT(attrCount)}</p>
                )}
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
            <button type="submit" className="btn btn-search">{HOME_SEARCH_SUBMIT}</button>
          </div>
        </form>
      )}
    </div>
  );
}
