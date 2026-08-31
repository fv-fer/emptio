"use client";

// Shared drill-down pickers (category tree / location hierarchy) used by the
// home hero and the search-page sidebar, so both keep the same UX: a trigger
// showing the current selection, a popup that drills level by level with
// back + "select all in <parent>" rows, and outside-click / Escape to close.
import { useEffect, useMemo, useRef, useState } from "react";
import type { Category, LocationNode } from "@emptio/api";
import type { GatewayClient } from "@emptio/api";
import { BACK_GLYPH, CHEVRON_GLYPH, PIN_GLYPH, categoryGlyph } from "@/components/category-glyph";
import {
  HOME_ALL_CATEGORIES, HOME_ALL_LOCATIONS, HOME_BACK, HOME_SEARCH_FILTER_CITY,
  HOME_SEARCH_FILTER_NONE, HOME_SELECT_ALL_IN, HOME_SUBCATS_OF, LOCATION_SELECTED_FALLBACK,
} from "@emptio/i18n";

const norm = (s: string) => s.toLowerCase().normalize("NFD").replace(/\p{Diacritic}/gu, "");

function useDismiss(open: boolean, close: () => void, rootRef: React.RefObject<HTMLDivElement | null>) {
  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) close();
    };
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") close(); };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [open, close, rootRef]);
}

/** "hero" = big-search segment (home), "field" = sidebar input-like trigger. */
export type DrillVariant = "hero" | "field";

// ── category tree ────────────────────────────────────────────────────────────

interface CategoryPickerProps {
  categories: Category[];
  /** Selected category id ("" = all). */
  value: string;
  onSelect: (id: string, name: string) => void;
  variant?: DrillVariant;
}

export function CategoryPicker({ categories, value, onSelect, variant = "hero" }: CategoryPickerProps) {
  const rootRef = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);
  const [level, setLevel] = useState<Category[]>([]);
  const [path, setPath] = useState<Category[]>([]);

  const childrenOf = useMemo(() => {
    const m = new Map<string, Category[]>();
    for (const c of categories) {
      const k = c.parent_id ?? "";
      m.set(k, [...(m.get(k) ?? []), c]);
    }
    return m;
  }, [categories]);
  const roots = childrenOf.get("") ?? [];
  const selected = categories.find((c) => c.id === value);

  useDismiss(open, () => setOpen(false), rootRef);

  function toggle() {
    if (!open) {
      setLevel(roots);
      setPath([]);
    }
    setOpen(!open);
  }

  function drill(parent: Category) {
    setPath((p) => [...p, parent]);
    setLevel(childrenOf.get(parent.id) ?? []);
  }

  function back() {
    setPath((p) => {
      const rest = p.slice(0, -1);
      setLevel(rest.length ? childrenOf.get(rest[rest.length - 1].id) ?? [] : roots);
      return rest;
    });
  }

  function pick(c: Category) {
    onSelect(c.id, c.name);
    setOpen(false);
  }

  const parent = path[path.length - 1];
  return (
    <div ref={rootRef} className={"drill drill-cat" + (variant === "field" ? " drill-inline" : "")}>
      <button type="button" className={(variant === "field" ? "drill-field" : "hs-seg") + (value ? " has" : "")}
              onClick={toggle} aria-expanded={open} aria-haspopup="listbox">
        <span className="hs-glyph">{value ? categoryGlyph(value) : null}</span>
        <span className="hs-label">{selected?.name ?? HOME_ALL_CATEGORIES}</span>
        <span className="hs-chev">{CHEVRON_GLYPH}</span>
      </button>
      {open && (
        <div className="picker-pop" role="listbox" aria-label={HOME_ALL_CATEGORIES}>
          {parent && (
            <>
              <button type="button" className="pkr-back" onClick={back}>{BACK_GLYPH}<span>{HOME_BACK}</span></button>
              <button type="button" className="pkr-select-parent" onClick={() => pick(parent)}>
                <span className="pkr-glyph">{categoryGlyph(parent.id)}</span>
                <span>{HOME_SELECT_ALL_IN(parent.name)}</span>
              </button>
            </>
          )}
          {level.map((c) => (
            <div key={c.id} className="picker-row">
              <button type="button" className="pkr-row-main"
                      onClick={() => (childrenOf.get(c.id)?.length ? drill(c) : pick(c))}>
                <span className="pkr-glyph">{categoryGlyph(c.id)}</span>
                <span className="pkr-name">{c.name}</span>
              </button>
              {childrenOf.get(c.id)?.length ? (
                <button type="button" className="pkr-chev" aria-label={HOME_SUBCATS_OF(c.name)} onClick={() => drill(c)}>
                  {CHEVRON_GLYPH}
                </button>
              ) : null}
            </div>
          ))}
          {level.length === 0 && <p className="hint" style={{ padding: 14 }}>{HOME_SEARCH_FILTER_NONE}</p>}
        </div>
      )}
    </div>
  );
}

// ── location hierarchy: county → city → neighbourhood ───────────────────────

interface LocationPickerProps {
  counties: LocationNode[];
  cities: LocationNode[];
  client: GatewayClient;
  /** Selected location id ("" = all). */
  value: string;
  /** cityHoods carries the neighbourhoods when a city node was picked (used
   *  to expand city-level filters to city + its neighbourhoods). */
  onSelect: (node: LocationNode, cityHoods?: LocationNode[]) => void;
  variant?: DrillVariant;
}

export function LocationPicker({ counties, cities, client, value, onSelect, variant = "hero" }: LocationPickerProps) {
  const rootRef = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);
  const [level, setLevel] = useState<LocationNode[]>([]);
  const [path, setPath] = useState<LocationNode[]>([]);
  const [filter, setFilter] = useState("");
  const [loading, setLoading] = useState(false);
  const [hoodCache, setHoodCache] = useState<Record<string, LocationNode[]>>({});
  // The last node picked in this session — neighbourhoods are not part of the
  // counties/cities props, so their names resolve from here until a restore.
  const [picked, setPicked] = useState<LocationNode | null>(null);

  const selected = picked?.id === value ? picked
    : counties.find((l) => l.id === value) ?? cities.find((l) => l.id === value);

  useDismiss(open, () => setOpen(false), rootRef);

  const filteredCities = filter ? cities.filter((c) => norm(c.name).includes(norm(filter))) : [];

  function toggle() {
    if (!open) {
      setLevel(counties);
      setPath([]);
      setFilter("");
    }
    setOpen(!open);
  }

  async function drillLoc(city: LocationNode) {
    if (hoodCache[city.id]) {
      // Cached and empty → the city has no neighbourhoods: select it directly.
      if (hoodCache[city.id].length === 0) { pick(city); return; }
      setLevel(hoodCache[city.id]);
      setPath((p) => [...p, city]);
      return;
    }
    setLoading(true);
    try {
      const hs = await client.locations(city.id);
      setHoodCache((c) => ({ ...c, [city.id]: hs }));
      if (hs.length === 0) { pick(city); return; } // no sublocations → pick the city
      setLevel(hs);
    } catch {
      setLevel([]); // fetch failed — keep the back/select-parent view honest
    }
    setLoading(false);
    setPath((p) => [...p, city]);
  }

  // County → its cities (all city rows are already loaded — no fetch needed).
  function drillCounty(county: LocationNode) {
    setLevel(cities.filter((c) => c.parent_id === county.id));
    setPath((p) => [...p, county]);
  }

  function back() {
    setPath((p) => {
      const rest = p.slice(0, -1);
      if (!rest.length) {
        setLevel(filter ? filteredCities : counties);
      } else if (rest[rest.length - 1].type === "county") {
        setLevel(cities.filter((c) => c.parent_id === rest[rest.length - 1].id));
      } else {
        setLevel(hoodCache[rest[rest.length - 1].id] ?? []);
      }
      return rest;
    });
  }

  function pick(n: LocationNode) {
    setPicked(n);
    onSelect(n, n.type === "city" ? hoodCache[n.id] : undefined);
    setOpen(false);
  }

  const parent = path[path.length - 1];
  const locIsHoods = parent?.type === "city";
  const visible = parent ? level : filter ? filteredCities : counties;
  const label = selected?.name ?? (value ? LOCATION_SELECTED_FALLBACK : HOME_ALL_LOCATIONS);

  return (
    <div ref={rootRef} className={"drill drill-loc" + (variant === "field" ? " drill-inline" : "")}>
      <button type="button" className={(variant === "field" ? "drill-field" : "hs-seg") + (value ? " has" : "")}
              onClick={toggle} aria-expanded={open} aria-haspopup="listbox">
        <span className="hs-glyph">{PIN_GLYPH}</span>
        <span className="hs-label">{label}</span>
        <span className="hs-chev">{CHEVRON_GLYPH}</span>
      </button>
      {open && (
        <div className="picker-pop" role="listbox" aria-label={HOME_ALL_LOCATIONS}>
          {!parent && (
            <div className="pkr-search">
              <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8"><circle cx="11" cy="11" r="7" /><path d="m20 20-3.5-3.5" /></svg>
              <input value={filter} onChange={(e) => setFilter(e.target.value)} placeholder={HOME_SEARCH_FILTER_CITY} aria-label={HOME_SEARCH_FILTER_CITY} />
            </div>
          )}
          {parent && (
            <>
              <button type="button" className="pkr-back" onClick={back}>{BACK_GLYPH}<span>{HOME_BACK}</span></button>
              <button type="button" className="pkr-select-parent" onClick={() => pick(parent)}>
                <span className="pkr-glyph">{PIN_GLYPH}</span>
                <span>{HOME_SELECT_ALL_IN(parent.name)}</span>
              </button>
            </>
          )}
          {loading && <p className="hint" style={{ padding: 14 }}>…</p>}
          {!loading && visible.map((n) => (
            <div key={n.id} className="picker-row">
              {/* Counties drill into their cities, cities into
                  neighbourhoods; neighbourhoods are leaves. */}
              <button type="button" className="pkr-row-main"
                      onClick={() => (locIsHoods ? pick(n) : parent || filter ? drillLoc(n) : drillCounty(n))}>
                <span className="pkr-glyph">{PIN_GLYPH}</span>
                <span className="pkr-name">{n.name}</span>
              </button>
              {!locIsHoods && <span className="pkr-chev dim">{CHEVRON_GLYPH}</span>}
            </div>
          ))}
          {!loading && visible.length === 0 && <p className="hint" style={{ padding: 14 }}>{HOME_SEARCH_FILTER_NONE}</p>}
        </div>
      )}
    </div>
  );
}
