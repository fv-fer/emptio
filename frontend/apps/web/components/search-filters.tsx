"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import type { AttributeField, Category, LocationNode, VehicleManufacturer, VehicleModel } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import { CategoryPicker, LocationPicker } from "@/components/drill-picker";
import { AttrFields } from "@/components/attr-fields";
import { PRICE_PRESETS } from "@/components/num-presets";
import { childrenMap, subtreeIds } from "@/lib/taxonomy";
import { applyLocation } from "@/lib/search-params";
import {
  FILTERS_ANY_OPTION, FILTERS_CATEGORY_LABEL,
  FILTERS_CLEAR, FILTERS_CLOSE_ARIA, FILTERS_CONDITION_LABEL, FILTERS_FROM, FILTERS_HEADING,
  FILTERS_KM_SUFFIX, FILTERS_LOCATION_LABEL, FILTERS_MAPS_TO,
  FILTERS_PRICE_LABEL, FILTERS_RADIUS_LABEL, FILTERS_REMOVE_ARIA, FILTERS_TO,
  FILTERS_YES, HOME_ATTRS_ADD, HOME_ATTRS_HEADING,
  HOME_ATTRS_NONE, HOME_ATTRS_SUBCAT_HINT, CONDITION_LABELS,
} from "@emptio/i18n";

interface Props {
  q: string;
  categoryId: string;
  categories: Category[]; // full tree — the drill + subtree expansion need it
  defs: AttributeField[]; // server-resolved attrs for the URL category
  current: Record<string, string>;
  cities: LocationNode[];
  counties: LocationNode[];
  open: boolean;
  onToggle: (open: boolean) => void;
  /** Route the built filter URLs navigate to — /search (results page) and
   *  /map share one param contract, so the same form works as a sheet over
   *  the map view. Defaults to the results page. */
  path?: string;
}

// Resolve the location filter from the URL: exact location first, then the
// serialized city_id (a neighbourhood selection restores as its city), then
// the anchor of a location_ids list (county/city).
function locationFromUrl(current: Record<string, string>, cities: LocationNode[], counties: LocationNode[]): LocationNode | null {
  const loc = current["location_id"];
  if (loc) {
    return cities.find((c) => c.id === loc) ?? counties.find((c) => c.id === loc) ?? null;
  }
  const cityId = current["city_id"];
  if (cityId) {
    return cities.find((c) => c.id === cityId) ?? null;
  }
  const first = current["location_ids"]?.split(",")[0];
  if (first) {
    return cities.find((c) => c.id === first) ?? counties.find((c) => c.id === first) ?? null;
  }
  return null;
}

// The searchable booleans the category template omits, currently applied as
// attr_<key>_eq=true in the URL ("+" pool extras).
function extraBoolsOf(defs: AttributeField[], current: Record<string, string>): string[] {
  const inTpl = new Set(defs.filter((d) => d.in_search !== false).map((d) => d.key));
  return defs
    .filter((d) => d.type === "boolean" && d.searchable !== false && !inTpl.has(d.key))
    .map((d) => d.key)
    .filter((k) => current["attr_" + k + "_eq"] === "true");
}

/** The attr_* URL params as a values map (the scheme AttrFields uses). */
function attrValsFrom(current: Record<string, string>): Record<string, string> {
  return Object.fromEntries(Object.entries(current).filter(([k]) => k.startsWith("attr_")));
}

// URL keys the filter form + location logic own (plus every attr_*). All
// other params — sort, page, chip state — must survive a filter change.
const FORM_OWNED = new Set([
  "category_id", "category_ids", "price_min", "price_max", "condition",
  "location_id", "location_ids", "city_id", "county_id", "lat", "lon",
]);

export function SearchFilters({ q, categoryId, categories, defs: initialDefs, current, cities, counties, open, onToggle, path = "/search" }: Props) {
  const router = useRouter();
  const formRef = useRef<HTMLFormElement>(null);
  const gw = useRef(gwClient());
  // Filters apply live — a pending debounce navigates a moment after the
  // last change (text fields), instant changes navigate right away.
  const pushTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  // Timers scheduled from an old render must not run that render's stale
  // closure (it would read outdated locNode/radius state) — always fire the
  // latest applyNow via this ref.
  const applyRef = useRef<() => void>(() => {});
  useEffect(() => { applyRef.current = applyNow; });

  function applyNow() {
    if (pushTimer.current) { clearTimeout(pushTimer.current); pushTimer.current = null; }
    const url = buildUrl();
    // Skip redundant navigations (e.g. re-selecting the same option).
    const cur = [...new URLSearchParams(window.location.search).entries()]
      .map(([k, v]) => k + "=" + v).sort().join("&");
    const next = [...new URLSearchParams(url.split("?")[1] ?? "").entries()]
      .map(([k, v]) => k + "=" + v).sort().join("&");
    // replace, not push: live filter changes must not pile history entries
    // (back would undo a single keystroke).
    if (cur !== next) router.replace(url);
  }

  function scheduleApply(delay = 350) {
    if (pushTimer.current) clearTimeout(pushTimer.current);
    pushTimer.current = setTimeout(() => applyRef.current(), delay);
  }

  useEffect(() => () => { if (pushTimer.current) clearTimeout(pushTimer.current); }, []);
  const [radius, setRadius] = useState(() => {
    const v = Number(current["radius_km"]);
    return Number.isFinite(v) && v > 0 ? String(Math.min(v, 250)) : "15";
  });
  // The category drill drives both the URL and the attribute fields below it.
  const [catId, setCatId] = useState(categoryId);
  const [defs, setDefs] = useState<AttributeField[]>(initialDefs);
  const [defsLoading, setDefsLoading] = useState(false);
  // "+" boolean extras travel in the URL as attr_<key>_eq=true — restore any
  // the user already applied (refresh/share safe).
  const [extraBools, setExtraBools] = useState<string[]>(() => extraBoolsOf(initialDefs, current));
  // Attribute filters are controlled (AttrFields), seeded from the URL.
  const [attrVals, setAttrVals] = useState<Record<string, string>>(() => attrValsFrom(current));
  const [poolOpen, setPoolOpen] = useState(false);
  const [locNode, setLocNode] = useState<LocationNode | null>(() => locationFromUrl(current, cities, counties));
  // Neighbourhoods of the selected city (for city → city+hoods expansion).
  const [locHoods, setLocHoods] = useState<LocationNode[] | undefined>(undefined);
  // Vehicle-catalog cascade (manufacturer → model): the brand/model text
  // filters become selects fed by the catalog whenever the picked category
  // has one (leaf vehicle categories such as cars). Values land in the URL
  // as attr_brand_eq / attr_model_eq — the exact-match listing attributes.
  const [vehMakes, setVehMakes] = useState<VehicleManufacturer[]>([]);
  const [vehModels, setVehModels] = useState<VehicleModel[]>([]);

  // The sidebar stays mounted across router navigations (chips, sort, page,
  // back/forward) — re-derive the selection from the URL whenever it changes,
  // otherwise a removed chip would be re-injected by the hidden inputs below
  // and the drill would keep showing a stale category/location.
  useEffect(() => { setCatId(categoryId); }, [categoryId]);
  useEffect(() => { setLocNode(locationFromUrl(current, cities, counties)); }, [current, cities, counties]);
  useEffect(() => {
    const v = Number(current["radius_km"]);
    if (Number.isFinite(v) && v > 0) setRadius(String(Math.min(v, 250)));
  }, [current]);
  // Extras + attr values are re-derived once the URL category's schema has
  // loaded (defs may briefly belong to the previous category while a pick is
  // in flight).
  useEffect(() => {
    if (catId !== categoryId) return;
    setExtraBools(extraBoolsOf(defs, current));
    setAttrVals(attrValsFrom(current));
  }, [current, catId, categoryId, defs]);

  const byParent = useMemo(() => childrenMap(categories), [categories]);

  // The search backend matches category ids exactly — a parent category
  // filters its whole subtree via category_ids (the home widget contract).
  const subtree = (id: string) => subtreeIds(id, byParent);

  // Load the selected category's attribute schema on demand — picking a
  // category in the sidebar immediately shows its filterable fields.
  useEffect(() => {
    if (!catId) { setDefs([]); return; }
    let alive = true;
    setDefsLoading(true);
    gw.current.categoryAttributes(catId)
      .then((a) => { if (alive) { setDefs(a.filter((f) => f.searchable !== false)); setDefsLoading(false); } })
      .catch(() => { if (alive) { setDefs([]); setDefsLoading(false); } });
    return () => { alive = false; };
  }, [catId]);

  // Manufacturers mapped to the picked category (empty for categories
  // without a catalog — e.g. realestate — which keeps the plain text inputs).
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

  function pickCategory(id: string) {
    setCatId(id);
    setExtraBools([]);
    setAttrVals({});
    setPoolOpen(false);
    // Wait a beat so the old category's attribute fields unmount before the
    // form is serialized (their values must not leak into the new URL).
    scheduleApply(250);
  }

  // The model select follows the selected manufacturer. Matching is by name:
  // the URL stores the listing attribute values (attr_brand_eq = "Volvo"),
  // which are the catalog's manufacturer/model names.
  const brandSel = attrVals["attr_brand_eq"] ?? "";
  useEffect(() => {
    setVehModels([]);
    if (!catId || !brandSel) return;
    const man = vehMakes.find((m) => m.name === brandSel);
    if (!man) return; // brand restored from the URL before makes loaded
    let alive = true;
    gw.current.manufacturerModels(catId, man.id)
      .then((ms) => { if (alive) setVehModels(ms); })
      .catch(() => { if (alive) setVehModels([]); });
    return () => { alive = false; };
  }, [catId, brandSel, vehMakes]);

  // Catalog-driven brand/model cascade handlers: the values land in the URL
  // under the attr_<key>_eq scheme the backend filters on. Picking a new
  // manufacturer always clears the model (it belonged to the old one).
  function pickFilterManufacturer(v: string) {
    setAttrVals((prev) => {
      const next = { ...prev };
      if (v) next["attr_brand_eq"] = v;
      else delete next["attr_brand_eq"];
      delete next["attr_model_eq"];
      return next;
    });
    scheduleApply(80);
  }

  function pickFilterModel(v: string) {
    setAttrVals((prev) => {
      const next = { ...prev };
      if (v) next["attr_model_eq"] = v;
      else delete next["attr_model_eq"];
      return next;
    });
    scheduleApply(80);
  }

  function pickLocation(node: LocationNode, cityHoods?: LocationNode[]) {
    setLocNode(node);
    setLocHoods(cityHoods);
    scheduleApply(80);
  }

  function apply(e: React.FormEvent) {
    e.preventDefault();
    applyNow();
  }

  function buildUrl(): string {
    const params = new URLSearchParams();
    // Carry over URL params the form does not own — sort, page and chip
    // state must survive a filter change (previously they were dropped,
    // silently resetting the sort to the default).
    for (const [k, v] of Object.entries(current)) {
      if (k === "q" || FORM_OWNED.has(k) || k.startsWith("attr_")) continue;
      params.set(k, v);
    }
    if (q) params.set("q", q);
    const form = formRef.current;
    if (form) {
      for (const el of Array.from(form.elements)) {
        if (!(el instanceof HTMLInputElement) && !(el instanceof HTMLSelectElement)) continue;
        // Radio/checkbox groups serialize only their checked member.
        if (el instanceof HTMLInputElement && (el.type === "radio" || el.type === "checkbox") && !el.checked) continue;
        const value = el.value.trim();
        if (el.name && value !== "") params.set(el.name, value);
      }
    }
    // Attribute filters are controlled state (AttrFields), not form inputs.
    // A model filter without its manufacturer makes no sense (model names
    // repeat across manufacturers) — drop it.
    for (const [k, v] of Object.entries(attrVals)) {
      if (v === "") continue;
      if (k === "attr_model_eq" && !params.get("attr_brand_eq")) continue;
      params.set(k, v);
    }

    // A chosen category with children filters its whole subtree; leaves use
    // the plain category_id param.
    const picked = params.get("category_id") ?? "";
    if (picked) {
      const ids = subtree(picked);
      if (ids.length > 1) {
        params.delete("category_id");
        params.set("category_ids", ids.join(","));
      }
    }

    // Location: neighbourhood → city → county. The selects' ids stay in
    // the URL so the drill restores after a refresh; applyLocation adds the
    // actual filter (exact id, city+hoods, county cities, or geo radius).
    if (locNode) {
      if (locNode.type === "city") {
        params.set("city_id", locNode.id);
        if (locNode.parent_id) params.set("county_id", locNode.parent_id);
      } else if (locNode.type === "county") {
        params.set("county_id", locNode.id);
      }
    }
    applyLocation(params, locNode, radius, cities, locHoods);
    const qs = params.toString();
    return path + (qs ? "?" + qs : "");
  }

  const num = (s: string | undefined) => s ?? "";
  // The sidebar shows the category's curated search template (in_search) —
  // the same attribute set as the home widget, never everything.
  const templateDefs = defs.filter((d) => d.searchable !== false && d.in_search !== false);
  // When the picked category has a vehicle catalog, the brand/model free-text
  // fields are replaced by the manufacturer → model cascade below (the
  // catalog values are exactly what listings carry in those attributes).
  const brandDef = templateDefs.find((d) => d.key === "brand");
  const modelDef = templateDefs.find((d) => d.key === "model");
  const catalogCascade = vehMakes.length > 0 && !!brandDef && !!modelDef;
  const fieldDefs = catalogCascade
    ? templateDefs.filter((d) => d.key !== "brand" && d.key !== "model")
    : templateDefs;
  const strings = templateDefs.filter((d) => d.type === "string" && !d.values?.length);
  const numeric = templateDefs.filter((d) => d.type === "number");
  const valued = templateDefs.filter((d) => d.values?.length);
  const booleans = templateDefs.filter((d) => d.type === "boolean");
  // "+" pool: searchable booleans the template omits (added as attr_=true).
  const extraPool = defs.filter((d) => d.type === "boolean" && d.searchable !== false && d.in_search === false);
  const defOf = (key: string) => defs.find((d) => d.key === key);
  const catHasChildren = catId ? (byParent.get(catId)?.length ?? 0) > 0 : false;
  const applied: string[] = [
    "price_min", "price_max", "condition", "location_id", "location_ids", "radius_km",
    ...strings.map((d) => "attr_" + d.key + "_eq"),
    ...valued.map((d) => "attr_" + d.key + "_eq"),
    ...numeric.flatMap((d) => ["attr_" + d.key + "_min", "attr_" + d.key + "_max"]),
    ...booleans.map((d) => "attr_" + d.key + "_eq"),
    ...extraBools.map((k) => "attr_" + k + "_eq"),
  ].filter((k) => current[k]);

  return (
    <>
      <form ref={formRef} onSubmit={apply} className={"filters" + (open ? " open" : "")} aria-label={FILTERS_HEADING}>
        <div className="f-group">
          <h3>{FILTERS_CATEGORY_LABEL}</h3>
          <CategoryPicker categories={categories} value={catId} onSelect={pickCategory} variant="field" />
          <input type="hidden" name="category_id" value={catId} />
        </div>

        {catId && (
          <div className="f-group">
            <h3>{HOME_ATTRS_HEADING}</h3>
            {defsLoading && <p className="hint">…</p>}
            {!defsLoading && templateDefs.length === 0 && (
              <p className="hint">{catHasChildren ? HOME_ATTRS_SUBCAT_HINT : HOME_ATTRS_NONE}</p>
            )}

            {catalogCascade && brandDef && modelDef && (
              <div className="f-group" style={{ borderTop: "1px solid var(--border)", paddingTop: 10 }}>
                <h3>{brandDef.label}</h3>
                <select className="input" value={brandSel} aria-label={brandDef.label}
                        onChange={(e) => pickFilterManufacturer(e.target.value)}>
                  <option value="">{FILTERS_ANY_OPTION}</option>
                  {vehMakes.map((m) => <option key={m.id} value={m.name}>{m.name}</option>)}
                </select>
                <h3 style={{ marginTop: 12 }}>{modelDef.label}</h3>
                <select className="input" value={brandSel ? (attrVals["attr_model_eq"] ?? "") : ""}
                        aria-label={modelDef.label} disabled={!brandSel}
                        onChange={(e) => pickFilterModel(e.target.value)}>
                  <option value="">{FILTERS_ANY_OPTION}</option>
                  {vehModels.map((m) => <option key={m.id} value={m.name}>{m.name}</option>)}
                </select>
              </div>
            )}

            <AttrFields defs={fieldDefs} values={attrVals} idPrefix="preset"
                        onChange={(k, v) => { setAttrVals((prev) => ({ ...prev, [k]: v })); scheduleApply(); }} />

            {extraBools.map((k) => {
              const d = defOf(k);
              if (!d) return null;
              return (
                <div className="f-group" key={k}>
                  <h3>{d.label}</h3>
                  {/* Hidden input: extras always filter on true; serialized by the form. */}
                  <input type="hidden" name={"attr_" + k + "_eq"} value="true" />
                  <div className="row" style={{ gap: 10, alignItems: "center" }}>
                    <span className="chip pick sel">{FILTERS_YES}</span>
                    <button type="button" className="extra-x" aria-label={FILTERS_REMOVE_ARIA + ": " + d.label}
                            onClick={() => { setExtraBools((prev) => prev.filter((x) => x !== k)); scheduleApply(100); }}>×</button>
                  </div>
                </div>
              );
            })}

            {extraPool.length > 0 && (
              <div className="f-group">
                <button type="button" className="attr-add" aria-expanded={poolOpen}
                        onClick={() => setPoolOpen((o) => !o)}>
                  <span className="plus">+</span>{HOME_ATTRS_ADD}
                </button>
                {poolOpen && (
                  <div className="attr-pool" role="group" aria-label={HOME_ATTRS_ADD}>
                    {extraPool.map((d) => {
                      const on = extraBools.includes(d.key);
                      return (
                        <button key={d.key} type="button" className={"attr-pool-item" + (on ? " on" : "")}
                                onClick={() => { setExtraBools((prev) => (on ? prev.filter((x) => x !== d.key) : [...prev, d.key])); scheduleApply(100); }}>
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

        <div className="f-group">
          <h3>{FILTERS_PRICE_LABEL}</h3>
          <div className="price-pair">
            <span className="num-combo">
              <input className="input num" type="text" inputMode="numeric" name="price_min" list="preset-price-min" placeholder={FILTERS_FROM} defaultValue={num(current["price_min"])} aria-label="Cijena od" onChange={() => scheduleApply()} />
              <svg className="combo-chev" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" aria-hidden="true"><path d="m6 9.5 6 6 6-6" /></svg>
            </span>
            <span style={{ color: "var(--muted)" }}>-</span>
            <span className="num-combo">
              <input className="input num" type="text" inputMode="numeric" name="price_max" list="preset-price-max" placeholder={FILTERS_TO} defaultValue={num(current["price_max"])} aria-label="Cijena do" onChange={() => scheduleApply()} />
              <svg className="combo-chev" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" aria-hidden="true"><path d="m6 9.5 6 6 6-6" /></svg>
            </span>
          </div>
          <datalist id="preset-price-min">
            {PRICE_PRESETS.map((v) => <option key={v} value={v} />)}
          </datalist>
          <datalist id="preset-price-max">
            {PRICE_PRESETS.map((v) => <option key={v} value={v} />)}
          </datalist>
        </div>

        <div className="f-group">
          <h3>{FILTERS_CONDITION_LABEL}</h3>
          {/* Radios with an explicit "Svi" option — the checked one is
              serialized by the form ("" = any → no condition param). */}
          {["", "new", "used"].map((c) => (
            <label key={c || "any"} className="f-check">
              <input type="radio" name="condition" value={c} className="cond"
                     defaultChecked={c ? current["condition"] === c : !current["condition"]}
                     onChange={() => scheduleApply(100)} />
              {c ? CONDITION_LABELS[c] : FILTERS_ANY_OPTION}
            </label>
          ))}
        </div>

        <div className="f-group">
          <h3>{FILTERS_LOCATION_LABEL}</h3>
          <LocationPicker counties={counties} cities={cities} client={gw.current}
                          value={locNode?.id ?? ""} onSelect={pickLocation} variant="field" />
        </div>

        <div className="f-group">
          <h3>{FILTERS_RADIUS_LABEL} <output className="num">{radius}</output>{FILTERS_KM_SUFFIX}</h3>
          <input type="range" min="1" max="250" value={radius} onChange={(e) => { setRadius(e.target.value); scheduleApply(150); }} aria-label="Radijus u kilometrima" />
        </div>

        <p className="meta" style={{ lineHeight: 1.7, borderTop: "1px solid var(--border)", paddingTop: 14 }}>
          {FILTERS_MAPS_TO} <span style={{ color: "var(--fg)" }}>GET /api/v1/search</span><br />
          q · category_ids · price_min · price_max<br />
          condition · location_ids · radius_km
        </p>

        {applied.length > 0 && (
          <a href={filterClearHref(path, q, catId, current["category_ids"])} className="text-xs font-medium text-muted underline hover:text-fg">{FILTERS_CLEAR}</a>
        )}
      </form>
      <button type="button" className={"sheet-backdrop" + (open ? " open" : "")} aria-label={FILTERS_CLOSE_ARIA}
              onClick={() => onToggle(false)} />
    </>
  );
}

function filterClearHref(path: string, q: string, categoryId: string, categoryIds?: string): string {
  const params = new URLSearchParams();
  if (q) params.set("q", q);
  if (categoryIds) params.set("category_ids", categoryIds);
  else if (categoryId) params.set("category_id", categoryId);
  const qs = params.toString();
  return path + (qs ? "?" + qs : "");
}
