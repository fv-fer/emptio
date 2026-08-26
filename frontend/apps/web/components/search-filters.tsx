"use client";

import { useEffect, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import type { AttributeField, Category, LocationNode } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import {
  FILTERS_ANY_OPTION, FILTERS_APPLY, FILTERS_CATEGORY_LABEL, FILTERS_CITY_LABEL,
  FILTERS_CLEAR, FILTERS_CONDITION_LABEL, FILTERS_FROM, FILTERS_HEADING,
  FILTERS_KM_SUFFIX, FILTERS_LOCATION_LABEL, FILTERS_MAPS_TO, FILTERS_NO,
  FILTERS_PRICE_LABEL, FILTERS_RADIUS_LABEL, FILTERS_TO, FILTERS_YES,
  HOME_ALL_CATEGORIES, NEIGHBOURHOOD_LABEL, SELECT_CITY_PLACEHOLDER,
  CONDITION_LABELS,
} from "@emptio/i18n";

interface Props {
  q: string;
  categoryId: string;
  roots: Category[];
  defs: AttributeField[];
  current: Record<string, string>;
  cities: LocationNode[];
  open: boolean;
  onToggle: (open: boolean) => void;
}

export function SearchFilters({ q, categoryId, roots, defs, current, cities, open, onToggle }: Props) {
  const router = useRouter();
  const formRef = useRef<HTMLFormElement>(null);
  const [hoods, setHoods] = useState<LocationNode[]>([]);
  const [hoodSel, setHoodSel] = useState<string>(current["location_id"] ?? "");
  const [radius, setRadius] = useState(current["radius_km"] ?? "15");
  const gw = useRef(gwClient());

  useEffect(() => {
    const cityId = formRef.current ? (new FormData(formRef.current).get("city_id") as string) : "";
    const sel = current["location_id"] ?? "";
    if (sel && sel !== cityId) {
      gw.current.locations(sel).then((hs) => setHoods(hs)).catch(() => setHoods([]));
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  async function pickCity(id: string) {
    setHoodSel("");
    try { setHoods(await gw.current.locations(id)); } catch { setHoods([]); }
  }

  function apply(e: React.FormEvent) {
    e.preventDefault();
    onToggle(false);
    router.push(buildUrl());
  }

  function buildUrl(): string {
    const params = new URLSearchParams();
    if (q) params.set("q", q);
    const form = formRef.current;
    let cityId = "";
    if (form) {
      for (const el of Array.from(form.elements)) {
        if (!(el instanceof HTMLInputElement) && !(el instanceof HTMLSelectElement)) continue;
        const value = el.value.trim();
        if (el.name === "city_id") { cityId = value; continue; }
        if (el.name && value !== "") params.set(el.name, value);
      }
    }
    const locId = params.get("location_id") ?? cityId;
    if (locId) params.set("location_id", locId);
    // Radius is only meaningful with a coordinate anchor (city/neighbourhood).
    const anchor = [...cities, ...hoods].find((l) => l.id === locId);
    if (anchor?.lat != null && anchor.lon != null && Number(radius) > 0) {
      params.set("lat", String(anchor.lat));
      params.set("lon", String(anchor.lon));
      params.set("radius_km", radius);
    }
    return "/search?" + params.toString();
  }

  const num = (s: string | undefined) => s ?? "";
  const numeric = defs.filter((d) => d.type === "number");
  const valued = defs.filter((d) => d.values?.length);
  const booleans = defs.filter((d) => d.type === "boolean");
  const applied: string[] = [
    "price_min", "price_max", "condition", "location_id", "radius_km",
    ...valued.map((d) => "attr_" + d.key + "_eq"),
    ...numeric.flatMap((d) => ["attr_" + d.key + "_min", "attr_" + d.key + "_max"]),
    ...booleans.map((d) => "attr_" + d.key + "_eq"),
  ].filter((k) => current[k]);

  return (
    <>
      <form ref={formRef} onSubmit={apply} className={"filters" + (open ? " open" : "")} aria-label={FILTERS_HEADING}>
        <div className="f-group">
          <h3>{FILTERS_CATEGORY_LABEL}</h3>
          <label className="f-check">
            <input type="radio" name="category_id" value="" defaultChecked={!categoryId} />
            {HOME_ALL_CATEGORIES}
          </label>
          {roots.map((c) => (
            <label key={c.id} className="f-check">
              <input type="radio" name="category_id" value={c.id} defaultChecked={categoryId === c.id} />
              {c.name}
            </label>
          ))}
        </div>

        <div className="f-group">
          <h3>{FILTERS_PRICE_LABEL}</h3>
          <div className="price-pair">
            <input className="input num" type="number" name="price_min" min="0" placeholder={FILTERS_FROM} defaultValue={num(current["price_min"])} aria-label="Cijena od" />
            <span style={{ color: "var(--muted)" }}>-</span>
            <input className="input num" type="number" name="price_max" min="0" placeholder={FILTERS_TO} defaultValue={num(current["price_max"])} aria-label="Cijena do" />
          </div>
        </div>

        <div className="f-group">
          <h3>{FILTERS_CONDITION_LABEL}</h3>
          {["new", "used"].map((c) => (
            <label key={c} className="f-check">
              <input type="checkbox" className="cond" value={c}
                     defaultChecked={current["condition"] === c}
                     onChange={(e) => { if (e.target.checked) formRef.current?.querySelectorAll<HTMLInputElement>('input.cond:not([value="' + c + '"])').forEach((i) => { i.checked = false; }); }} />
              {CONDITION_LABELS[c]}
            </label>
          ))}
        </div>

        {valued.map((d) => (
          <div className="f-group" key={d.key}>
            <h3>{d.label}</h3>
            <select className="input" name={"attr_" + d.key + "_eq"} defaultValue={current["attr_" + d.key + "_eq"] ?? ""}>
              <option value="">{FILTERS_ANY_OPTION}</option>
              {d.values!.map((v) => <option key={v} value={v}>{v}</option>)}
            </select>
          </div>
        ))}

        {numeric.map((d) => (
          <div className="f-group" key={d.key}>
            <h3>{d.label}</h3>
            <div className="price-pair">
              <input className="input num" type="number" name={"attr_" + d.key + "_min"} placeholder={FILTERS_FROM} defaultValue={num(current["attr_" + d.key + "_min"])} />
              <span style={{ color: "var(--muted)" }}>-</span>
              <input className="input num" type="number" name={"attr_" + d.key + "_max"} placeholder={FILTERS_TO} defaultValue={num(current["attr_" + d.key + "_max"])} />
            </div>
          </div>
        ))}

        {booleans.map((d) => (
          <div className="f-group" key={d.key}>
            <h3>{d.label}</h3>
            <select className="input" name={"attr_" + d.key + "_eq"} defaultValue={current["attr_" + d.key + "_eq"] ?? ""}>
              <option value="">{FILTERS_ANY_OPTION}</option>
              <option value="true">{FILTERS_YES}</option>
              <option value="false">{FILTERS_NO}</option>
            </select>
          </div>
        ))}

        <div className="f-group">
          <h3>{FILTERS_LOCATION_LABEL}</h3>
          <select className="input" name="city_id" defaultValue={current["city_id"] ?? ""} onChange={(e) => void pickCity(e.target.value)}>
            <option value="">{SELECT_CITY_PLACEHOLDER}</option>
            {cities.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
          </select>
          {hoods.length > 0 && hoods.map((h) => (
            <label key={h.id} className="f-check">
              <input type="checkbox" className="hood" value={h.id} checked={hoodSel === h.id}
                     onChange={(e) => setHoodSel(e.target.checked ? h.id : "")} />
              {h.name}
            </label>
          ))}
        </div>

        <div className="f-group">
          <h3>{FILTERS_RADIUS_LABEL} <output className="num">{radius}</output>{FILTERS_KM_SUFFIX}</h3>
          <input type="range" min="1" max="50" value={radius} onChange={(e) => setRadius(e.target.value)} aria-label="Radijus u kilometrima" />
        </div>

        <p className="meta" style={{ lineHeight: 1.7, borderTop: "1px solid var(--border)", paddingTop: 14 }}>
          {FILTERS_MAPS_TO} <span style={{ color: "var(--fg)" }}>GET /api/v1/search</span><br />
          q · category_id · price_min · price_max<br />
          condition · location_id · radius_km
        </p>

        <button type="submit" className="btn btn-search btn-block">{FILTERS_APPLY}</button>
        {applied.length > 0 && (
          <a href={filterClearHref(q, categoryId)} className="text-xs font-medium text-muted underline hover:text-fg">{FILTERS_CLEAR}</a>
        )}
      </form>
      <div className={"sheet-backdrop" + (open ? " open" : "")} onClick={() => onToggle(false)} aria-hidden="true" />
    </>
  );
}

function filterClearHref(q: string, categoryId: string): string {
  const params = new URLSearchParams();
  if (q) params.set("q", q);
  if (categoryId) params.set("category_id", categoryId);
  const qs = params.toString();
  return "/search" + (qs ? "?" + qs : "");
}
