"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import type { AttributeField, Category, LocationNode } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import { CategoryPicker, LocationPicker } from "@/components/drill-picker";
import { PRICE_PRESETS, presetsFor } from "@/components/num-presets";
import {
  FILTERS_ANY_OPTION, FILTERS_CATEGORY_LABEL,
  FILTERS_CLEAR, FILTERS_CONDITION_LABEL, FILTERS_FROM, FILTERS_HEADING,
  FILTERS_KM_SUFFIX, FILTERS_LOCATION_LABEL, FILTERS_MAPS_TO, FILTERS_NO,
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

export function SearchFilters({ q, categoryId, categories, defs: initialDefs, current, cities, counties, open, onToggle }: Props) {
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
    if (cur !== next) router.push(url);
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
  const [extraBools, setExtraBools] = useState<string[]>(() => {
    const inTpl = new Set(defs.filter((d) => d.in_search !== false).map((d) => d.key));
    return defs
      .filter((d) => d.type === "boolean" && d.searchable !== false && !inTpl.has(d.key))
      .map((d) => d.key)
      .filter((k) => current["attr_" + k + "_eq"] === "true");
  });
  const [poolOpen, setPoolOpen] = useState(false);
  const [locNode, setLocNode] = useState<LocationNode | null>(() => locationFromUrl(current, cities, counties));
  // Neighbourhoods of the selected city (for city → city+hoods expansion).
  const [locHoods, setLocHoods] = useState<LocationNode[] | undefined>(undefined);

  const byParent = useMemo(() => {
    const m = new Map<string, Category[]>();
    for (const c of categories) {
      const k = c.parent_id ?? "";
      m.set(k, [...(m.get(k) ?? []), c]);
    }
    return m;
  }, [categories]);

  // The search backend matches category ids exactly — a parent category
  // filters its whole subtree via category_ids (the home widget contract).
  const subtreeIds = (id: string): string[] => {
    const out = [id];
    let frontier = [id];
    while (frontier.length) {
      const next: string[] = [];
      for (const f of frontier) {
        for (const c of byParent.get(f) ?? []) {
          out.push(c.id);
          next.push(c.id);
        }
      }
      frontier = next;
    }
    return out;
  };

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

  function pickCategory(id: string) {
    setCatId(id);
    setExtraBools([]);
    setPoolOpen(false);
    // Wait a beat so the old category's attribute fields unmount before the
    // form is serialized (their values must not leak into the new URL).
    scheduleApply(250);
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

    // A chosen category with children filters its whole subtree; leaves use
    // the plain category_id param.
    const picked = params.get("category_id") ?? "";
    if (picked) {
      const ids = subtreeIds(picked);
      if (ids.length > 1) {
        params.delete("category_id");
        params.set("category_ids", ids.join(","));
      }
    }

    // Location: neighbourhood → city → county. A county selection expands to
    // its cities via location_ids; a city expands to city + its
    // neighbourhoods (listings attach to either). The selects' ids stay in
    // the URL so the drill restores after a refresh.
    if (locNode) {
      if (locNode.type === "city") {
        params.set("city_id", locNode.id);
        if (locNode.parent_id) params.set("county_id", locNode.parent_id);
      } else if (locNode.type === "county") {
        params.set("county_id", locNode.id);
      }
      if (locNode.lat != null && locNode.lon != null && Number(radius) > 0) {
        // A radius defines the scope — the geo filter replaces the exact
        // location (an exact city filter would exclude neighbourhood-level
        // listings and fight the radius).
        params.set("lat", String(locNode.lat));
        params.set("lon", String(locNode.lon));
        params.set("radius_km", radius);
      } else if (locNode.type === "neighbourhood") {
        params.set("location_id", locNode.id);
      } else if (locNode.type === "city") {
        const ids = [locNode.id, ...(locHoods ?? []).map((h) => h.id)];
        if (ids.length > 1) params.set("location_ids", ids.join(","));
        else params.set("location_id", locNode.id);
      } else if (locNode.type === "county") {
        const ids = cities.filter((c) => c.parent_id === locNode.id).map((c) => c.id);
        if (ids.length > 0) params.set("location_ids", ids.join(","));
      }
    }
    return "/search?" + params.toString();
  }

  const num = (s: string | undefined) => s ?? "";
  // The sidebar shows the category's curated search template (in_search) —
  // the same attribute set as the home widget, never everything.
  const templateDefs = defs.filter((d) => d.searchable !== false && d.in_search !== false);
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

            {strings.map((d) => (
              <div key={d.key} className="f-group">
                <h3>{d.label}</h3>
                <input className="input" type="text" name={"attr_" + d.key + "_eq"}
                       defaultValue={current["attr_" + d.key + "_eq"] ?? ""} placeholder={FILTERS_ANY_OPTION}
                       onChange={() => scheduleApply()} />
              </div>
            ))}

            {valued.map((d) => (
              <div key={d.key} className="f-group">
                <h3>{d.label}</h3>
                <select className="input" name={"attr_" + d.key + "_eq"} defaultValue={current["attr_" + d.key + "_eq"] ?? ""}
                        onChange={() => scheduleApply(150)}>
                  <option value="">{FILTERS_ANY_OPTION}</option>
                  {d.values!.map((v) => <option key={v} value={v}>{v}</option>)}
                </select>
              </div>
            ))}

            {numeric.map((d) => {
              const presets = presetsFor(d.key);
              return (
                <div key={d.key} className="f-group">
                  <h3>{d.label}</h3>
                  <div className="price-pair">
                    <span className="num-combo">
                      <input className="input num" type="text" inputMode="numeric" name={"attr_" + d.key + "_min"} placeholder={FILTERS_FROM} defaultValue={num(current["attr_" + d.key + "_min"])}
                             list={presets ? "preset-" + d.key + "-min" : undefined} onChange={() => scheduleApply()} />
                      {presets && (
                        <svg className="combo-chev" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" aria-hidden="true"><path d="m6 9.5 6 6 6-6" /></svg>
                      )}
                    </span>
                    <span style={{ color: "var(--muted)" }}>-</span>
                    <span className="num-combo">
                      <input className="input num" type="text" inputMode="numeric" name={"attr_" + d.key + "_max"} placeholder={FILTERS_TO} defaultValue={num(current["attr_" + d.key + "_max"])}
                             list={presets ? "preset-" + d.key + "-max" : undefined} onChange={() => scheduleApply()} />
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
                </div>
              );
            })}

            {booleans.map((d) => (
              <div key={d.key} className="f-group">
                <h3>{d.label}</h3>
                <select className="input" name={"attr_" + d.key + "_eq"} defaultValue={current["attr_" + d.key + "_eq"] ?? ""}
                        onChange={() => scheduleApply(150)}>
                  <option value="">{FILTERS_ANY_OPTION}</option>
                  <option value="true">{FILTERS_YES}</option>
                  <option value="false">{FILTERS_NO}</option>
                </select>
              </div>
            ))}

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
                  <div className="attr-pool" role="listbox" aria-label={HOME_ATTRS_ADD}>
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
          {["new", "used"].map((c) => (
            <label key={c} className="f-check">
              <input type="checkbox" className="cond" name="condition" value={c}
                     defaultChecked={current["condition"] === c}
                     onChange={(e) => { if (e.target.checked) formRef.current?.querySelectorAll<HTMLInputElement>('input.cond:not([value="' + c + '"])').forEach((i) => { i.checked = false; }); scheduleApply(100); }} />
              {CONDITION_LABELS[c]}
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
          <a href={filterClearHref(q, catId, current["category_ids"])} className="text-xs font-medium text-muted underline hover:text-fg">{FILTERS_CLEAR}</a>
        )}
      </form>
      <div className={"sheet-backdrop" + (open ? " open" : "")} onClick={() => onToggle(false)} aria-hidden="true" />
    </>
  );
}

function filterClearHref(q: string, categoryId: string, categoryIds?: string): string {
  const params = new URLSearchParams();
  if (q) params.set("q", q);
  if (categoryIds) params.set("category_ids", categoryIds);
  else if (categoryId) params.set("category_id", categoryId);
  const qs = params.toString();
  return "/search" + (qs ? "?" + qs : "");
}
