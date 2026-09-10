"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import type { AttributeField, Category, Listing, LocationNode, SearchQuery } from "@emptio/api";
import { price } from "@emptio/api";
import { geoFrom } from "@emptio/geo";
import { gwClient } from "@/lib/gateway";
import { hrefFor, pathHref } from "@/lib/search-params";
import { SearchFilters } from "@/components/search-filters";
import {
  addPinIcons, COLORS, emptyFeatureCollection, initMapWorker, MAP_ATTRIBUTION,
  MAP_STYLE_URL, waitForStyleLoad,
} from "@/components/map-base";
import {
  CONDITION_LABELS, CURRENCY_SYMBOL, FILTERS_REMOVE_ARIA, LIST_VIEW,
  MAP_ARIA_LABEL, MAP_CAP_NOTE, MAP_CLOSE_CARD_ARIA, MAP_EMPTY,
  MAP_EMPTY_LIST_CTA, MAP_ERROR, MAP_FILTERS_BUTTON, MAP_LOADING, MAP_NO_COORDS,
  MAP_OPEN_LISTING, MSG_RETRY, RESULTS_FOUND_SUFFIX, SOLD_BADGE,
} from "@emptio/i18n";
// Types only — erased at build. The maplibre-gl runtime module is fetched
// lazily inside the map-init effect below (this file is SSR'd by the /map
// page shell and must never touch the DOM/window on the server).
import type { GeoJSONSource, Map as MlMap } from "maplibre-gl";

/** The map shows every match for the URL, capped (~10 pages × 100). */
const MAP_CAP = 1000;
const PER_PAGE = 100;
const CROATIA_VIEW: [number, number] = [16.4, 45.1];
const CROATIA_ZOOM = 7;
/** Cluster circle radius grows with the count inside. */
const CLUSTER_RADIUS: unknown[] = ["interpolate", ["exponential", 0.6], ["get", "point_count"], 1, 19, 10, 29, 100, 44];

interface Chip {
  label: string;
  href: string;
}

/** The mini listing card: hit plus the marker coordinate it anchors to
 *  (marker position in map space → card position on screen). `pinned` cards
 *  stay after the pointer leaves; hover cards are transient. */
interface CardState {
  hit: Listing;
  pinned: boolean;
  lat: number;
  lng: number;
}

/** GeoJSON-ish point feature for one hit (structural typing only — avoids
 *  pulling @types/geojson into the bundle). */
interface PinFeature {
  type: "Feature";
  properties: { id: string; status: string };
  geometry: { type: "Point"; coordinates: [number, number] };
}

interface Props {
  /** Raw URL params as read by the SSR page — seeds the first render so it
   *  matches the server; later URL changes are tracked via useSearchParams. */
  initialParams: Record<string, string>;
}

/** Mirrors the /search page's query building: forward every URL param the
 *  gateway reads (q/category/price/condition/location/radius, attr_* and
 *  sort), ignore `page` (the map fetches all pages itself). */
function queryFromParams(p: Record<string, string>): SearchQuery {
  const query: SearchQuery = { q: p.q ?? "" };
  if (p.category_ids) query.category_ids = p.category_ids;
  else if (p.category_id) query.category_id = p.category_id;
  for (const [k, v] of Object.entries(p)) {
    if (!v) continue;
    if (k === "q" || k === "page" || k === "category_id" || k === "category_ids") continue;
    if (k in query) continue;
    query[k] = v;
  }
  return query;
}

/** Loops paged searches until the result set is exhausted (or the cap hit). */
async function fetchAllMatches(
  gw: ReturnType<typeof gwClient>,
  base: SearchQuery,
): Promise<{ items: Listing[]; total: number }> {
  const items: Listing[] = [];
  let total = 0;
  for (let page = 1; page * PER_PAGE <= MAP_CAP; page++) {
    const res = await gw.search({ ...base, page, per_page: PER_PAGE });
    total = res.total;
    items.push(...res.items);
    if (items.length >= total || res.items.length < PER_PAGE) break;
  }
  return { items: items.slice(0, MAP_CAP), total };
}

export function MapSearchView({ initialParams }: Props) {
  const searchParams = useSearchParams();
  const [params, setParams] = useState<Record<string, string>>(initialParams);
  const [items, setItems] = useState<Listing[]>([]);
  const [total, setTotal] = useState(0);
  const [phase, setPhase] = useState<"loading" | "error" | "ok">("loading");
  const [retryTick, setRetryTick] = useState(0);
  const [sheetOpen, setSheetOpen] = useState(false);
  const [taxo, setTaxo] = useState<{ cats: Category[]; cities: LocationNode[]; counties: LocationNode[] } | null>(null);
  const [defs, setDefs] = useState<AttributeField[]>([]);
  const [pinnedCard, setPinnedCard] = useState<CardState | null>(null);
  const [hoveredCard, setHoveredCard] = useState<CardState | null>(null);
  const [cardPos, setCardPos] = useState<{ left: number; top: number } | null>(null);
  // Bumped after map move/zoom so a pinned card re-anchors to its marker.
  const [cardTick, setCardTick] = useState(0);
  const mapElRef = useRef<HTMLDivElement | null>(null);
  const mapRef = useRef<MlMap | null>(null);
  const cardElRef = useRef<HTMLDivElement | null>(null);
  // Pointer can travel marker → card; closing on marker mouseout would kill
  // the hover card before it is clickable, so closes are debounced and
  // cancelled while the pointer sits on the card itself.
  const closeTimer = useRef<number | null>(null);
  const itemsRef = useRef<Listing[]>([]);
  const pinnedRef = useRef<CardState | null>(null);
  const [mapReady, setMapReady] = useState(false);
  const gw = useMemo(gwClient, []);
  const seq = useRef(0);

  // URL → params state. The hook re-renders on every (client-side)
  // navigation — chips, filters, back/forward — so the map refetches.
  useEffect(() => {
    const p: Record<string, string> = {};
    for (const [k, v] of searchParams.entries()) p[k] = v;
    setParams((prev) => (JSON.stringify(prev) === JSON.stringify(p) ? prev : p));
  }, [searchParams]);
  const paramKey = useMemo(
    () => JSON.stringify(Object.entries(params).sort((a, b) => (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0))),
    [params],
  );

  // Taxonomy (categories/counties/cities) once per mount; the selected
  // category's attribute schema whenever it changes (chip labels).
  useEffect(() => {
    let alive = true;
    void Promise.all([
      gw.categories().catch(() => [] as Category[]),
      gw.counties().catch(() => [] as LocationNode[]),
      gw.locations().catch(() => [] as LocationNode[]),
    ]).then(([cats, counties, cities]) => {
      if (alive) setTaxo({ cats, cities, counties });
    });
    return () => { alive = false; };
  }, [gw]);

  const selId = params.category_id ?? params.category_ids?.split(",")[0] ?? "";
  useEffect(() => {
    if (!selId) { setDefs([]); return; }
    let alive = true;
    gw.categoryAttributes(selId)
      .then((a) => { if (alive) setDefs(a); })
      .catch(() => { if (alive) setDefs([]); });
    return () => { alive = false; };
  }, [gw, selId]);

  // Fetch all matches for the current filter URL.
  useEffect(() => {
    const run = ++seq.current;
    setPhase("loading");
    setPinnedCard(null);
    setHoveredCard(null);
    const q = queryFromParams(params);
    void (async () => {
      try {
        const { items: all, total: t } = await fetchAllMatches(gw, q);
        if (run !== seq.current) return;
        setItems(all);
        setTotal(t);
        setPhase("ok");
      } catch {
        if (run !== seq.current) return;
        setPhase("error");
      }
    })();
  }, [gw, paramKey, retryTick]);

  // One map per mount: MapLibre GL + the OpenFreeMap vector style load
  // lazily here (never during SSR). Clustering is the GeoJSON source's own
  // (cluster: true) — no plugin, so client-side back/forward remounts are
  // plain map rebuilds (the old Leaflet+markercluster stack had a module-
  // cache bug where a remounted page could lose the cluster factory).
  useEffect(() => {
    const el = mapElRef.current;
    if (!el) return;
    let alive = true;
    let map: MlMap | null = null;
    void (async () => {
      let ml: typeof import("maplibre-gl");
      try {
        ml = await import("maplibre-gl");
      } catch (err) {
        console.error("map init:", err);
        return;
      }
      if (!alive) return;
      initMapWorker(ml); // before any Map: point at the vendored worker
      map = new ml.Map({
        container: el,
        style: MAP_STYLE_URL,
        attributionControl: false,
        center: CROATIA_VIEW,
        zoom: CROATIA_ZOOM,
      });
      map.addControl(new ml.NavigationControl({ showCompass: false }), "bottom-right");
      map.addControl(new ml.AttributionControl({ compact: true, customAttribution: MAP_ATTRIBUTION }), "bottom-right");
      try {
        await waitForStyleLoad(map);
        await addPinIcons(map);
      } catch (err) {
        console.error("map style:", err);
        return;
      }
      if (!alive) return;

      // Sources: `listings` is the clustered pin set; `selected` carries the
      // one pinned card's marker so it can render above clusters and never
      // merge into them.
      map.addSource("listings", {
        type: "geojson",
        data: emptyFeatureCollection(),
        cluster: true,
        clusterMaxZoom: 15,
        clusterRadius: 48,
      });
      map.addSource("selected", { type: "geojson", data: emptyFeatureCollection() });

      map.addLayer({
        id: "clusters",
        type: "circle",
        source: "listings",
        filter: ["has", "point_count"],
        paint: {
          "circle-color": COLORS.accent,
          "circle-radius": CLUSTER_RADIUS as never,
          "circle-stroke-color": COLORS.surface,
          "circle-stroke-width": 2.5,
        },
      });
      map.addLayer({
        id: "cluster-count",
        type: "symbol",
        source: "listings",
        filter: ["has", "point_count"],
        layout: {
          "text-field": ["get", "point_count"],
          "text-font": ["Noto Sans Bold"],
          "text-size": 12.5,
          "text-allow-overlap": true,
        },
        paint: { "text-color": COLORS.surface },
      });
      map.addLayer({
        id: "pin-points",
        type: "symbol",
        source: "listings",
        filter: ["!", ["has", "point_count"]],
        layout: {
          "icon-image": ["case", ["==", ["get", "status"], "sold"], "pin-sold", "pin"],
          "icon-size": 1,
          "icon-anchor": "bottom",
          "icon-allow-overlap": false,
        },
      });
      // Rendered last → always on top; icon overlaps allowed so the pinned
      // marker stays visible even in dense areas.
      map.addLayer({
        id: "pin-selected",
        type: "symbol",
        source: "selected",
        layout: {
          "icon-image": "pin-selected",
          "icon-size": 1,
          "icon-anchor": "bottom",
          "icon-allow-overlap": true,
        },
      });

      // Clicking empty map dismisses the pinned card (layer-targeted clicks
      // below never run the map-level dismiss — the guard re-checks what is
      // actually under the pointer).
      map.on("click", (e) => {
        const under = map!.queryRenderedFeatures(e.point, {
          layers: ["pin-points", "pin-selected", "clusters"],
        });
        if (under.length === 0) {
          setPinnedCard(null);
          setHoveredCard(null);
        }
      });

      const hitById = (id: unknown): Listing | undefined =>
        itemsRef.current.find((i) => i.id === id);

      // Click a pin → pin its card next to the marker.
      map.on("click", "pin-points", (e) => {
        const f = e.features?.[0];
        if (!f || f.geometry.type !== "Point") return;
        const hit = hitById(f.properties?.id);
        if (!hit) return;
        const [lng, lat] = f.geometry.coordinates as [number, number];
        if (closeTimer.current != null) window.clearTimeout(closeTimer.current);
        setHoveredCard(null);
        setPinnedCard({ hit, pinned: true, lat, lng });
      });

      // Click a cluster → zoom in until it expands.
      map.on("click", "clusters", (e) => {
        const f = e.features?.[0];
        if (!f) return;
        const top = map!.queryRenderedFeatures(e.point, {
          layers: ["pin-points", "pin-selected"],
        });
        if (top.length > 0) return; // pointer actually hit a pin over the cluster
        const clusterId = f.properties?.cluster_id;
        if (typeof clusterId !== "number") return;
        const src = map!.getSource("listings") as GeoJSONSource;
        void src.getClusterExpansionZoom(clusterId).then((zoom) => {
          if (f.geometry.type === "Point") {
            map!.easeTo({ center: f.geometry.coordinates as [number, number], zoom });
          }
        });
      });

      // Hover a pin → show its card near the pointer.
      map.on("mousemove", "pin-points", (e) => {
        const f = e.features?.[0];
        if (!f || f.geometry.type !== "Point") return;
        const hit = hitById(f.properties?.id);
        if (!hit) return;
        if (closeTimer.current != null) window.clearTimeout(closeTimer.current);
        const [lng, lat] = f.geometry.coordinates as [number, number];
        setHoveredCard({ hit, pinned: false, lat, lng });
        map!.getCanvas().style.cursor = "pointer";
      });
      map.on("mouseleave", "pin-points", () => {
        map!.getCanvas().style.cursor = "";
        if (closeTimer.current != null) window.clearTimeout(closeTimer.current);
        closeTimer.current = window.setTimeout(() => {
          closeTimer.current = null;
          setHoveredCard((h) => (h && !h.pinned ? null : h));
        }, 150);
      });

      // Pan/zoom: transient hover cards close; a pinned card re-anchors to
      // its marker once the view settles.
      const clearHover = () => {
        if (closeTimer.current != null) window.clearTimeout(closeTimer.current);
        setHoveredCard(null);
      };
      map.on("movestart", clearHover);
      map.on("zoomstart", clearHover);
      const settle = () => {
        if (pinnedRef.current) setCardTick((t) => t + 1);
      };
      map.on("moveend", settle);
      map.on("zoomend", settle);

      mapRef.current = map;
      // ?debug on the URL exposes the instance for console inspection.
      if (new URLSearchParams(window.location.search).has("debug")) {
        (window as unknown as Record<string, unknown>).__emptioMap = map;
      }
      requestAnimationFrame(() => map?.resize());
      setMapReady(true);
    })();
    return () => {
      alive = false;
      if (closeTimer.current != null) window.clearTimeout(closeTimer.current);
      mapRef.current = null;
      map?.remove();
    };
  }, []);

  // Keep mirrors for the map's event handlers (avoid stale closures).
  useEffect(() => {
    itemsRef.current = items;
  }, [items]);
  useEffect(() => {
    pinnedRef.current = pinnedCard;
  }, [pinnedCard]);

  // (Re)plot pins whenever the result set changes; fit the viewport to them.
  useEffect(() => {
    const map = mapRef.current;
    if (!map || !mapReady) return;
    const src = map.getSource("listings");
    if (!src) return;
    const feats: PinFeature[] = [];
    let minLat = Infinity, maxLat = -Infinity, minLng = Infinity, maxLng = -Infinity;
    for (const hit of items) {
      const g = geoFrom(hit);
      if (!g) continue;
      feats.push({
        type: "Feature",
        properties: { id: hit.id, status: hit.status ?? "active" },
        geometry: { type: "Point", coordinates: [g.lon, g.lat] },
      });
      minLat = Math.min(minLat, g.lat); maxLat = Math.max(maxLat, g.lat);
      minLng = Math.min(minLng, g.lon); maxLng = Math.max(maxLng, g.lon);
    }
    (src as GeoJSONSource).setData({ type: "FeatureCollection", features: feats });
    if (feats.length > 0) {
      map.fitBounds([[minLng, minLat], [maxLng, maxLat]], {
        padding: 56,
        maxZoom: 15,
      });
    }
  }, [items, mapReady]);

  // The pinned card's marker rides its own source so it never clusters and
  // always draws on top.
  useEffect(() => {
    const map = mapRef.current;
    if (!map || !mapReady) return;
    const src = map.getSource("selected") as GeoJSONSource | undefined;
    if (!src) return;
    src.setData(
      pinnedCard
        ? {
            type: "FeatureCollection",
            features: [{
              type: "Feature",
              properties: { id: pinnedCard.hit.id, status: pinnedCard.hit.status ?? "active" },
              geometry: { type: "Point", coordinates: [pinnedCard.lng, pinnedCard.lat] },
            }],
          }
        : emptyFeatureCollection(),
    );
  }, [pinnedCard, mapReady]);

  // Anchor the mini card next to its marker, clamped to the map container
  // (flips to the other side of the pin when it would overflow the edge).
  const card = hoveredCard ?? pinnedCard;
  useEffect(() => {
    const map = mapRef.current;
    if (!map || !card) {
      setCardPos(null);
      return;
    }
    const el = cardElRef.current;
    if (!el) return;
    const raf = requestAnimationFrame(() => {
      const size = {
        x: map.getContainer().clientWidth,
        y: map.getContainer().clientHeight,
      };
      const pt = map.project([card.lng, card.lat]);
      const edge = 10;
      const gap = 16;
      const cw = Math.min(el.offsetWidth || 300, Math.max(size.x - edge * 2, 120));
      const ch = el.offsetHeight || 130;
      let left = pt.x + gap;
      if (left + cw > size.x - edge) left = pt.x - cw - gap;
      left = Math.max(edge, left);
      const above = pt.y + ch + gap > size.y - edge;
      let top = above ? pt.y - ch - gap : pt.y + gap;
      top = Math.max(edge, Math.min(top, size.y - ch - edge));
      setCardPos({ left, top });
    });
    return () => cancelAnimationFrame(raf);
  }, [card, cardTick, mapReady]);

  const active = taxo?.cats.find((c) => c.id === selId);
  const mapHref = (extra: Record<string, string>) => pathHref("/map", params, extra);
  const chip = (label: string, key: string): Chip => ({ label, href: mapHref({ [key]: "" }) });
  // Brand/model filters pair up (same cascade as the results page) — removing
  // either chip clears both.
  const dropFor = (key: string): Record<string, string> => {
    const drop: Record<string, string> = { [key]: "" };
    if (key === "attr_brand_eq") drop["attr_model_eq"] = "";
    if (key === "attr_model_eq") drop["attr_brand_eq"] = "";
    return drop;
  };
  const chips: Chip[] = [
    params.q ? chip(params.q, "q") : null,
    params.category_ids
      ? chip(active?.name ?? "kategorija", "category_ids")
      : active
        ? chip(active.name, "category_id")
        : null,
    params.price_min ? chip("≥ " + params.price_min + " €", "price_min") : null,
    params.price_max ? chip("≤ " + params.price_max + " €", "price_max") : null,
    params.condition ? chip(CONDITION_LABELS[params.condition] ?? params.condition, "condition") : null,
    ...defs.flatMap((d): (Chip | null)[] => {
      const eq = params["attr_" + d.key + "_eq"];
      const lo = params["attr_" + d.key + "_min"];
      const hi = params["attr_" + d.key + "_max"];
      const eqKey = "attr_" + d.key + "_eq";
      return [
        eq ? { label: d.label + ": " + eq, href: mapHref(d.key === "brand" || d.key === "model" ? dropFor(eqKey) : { [eqKey]: "" }) } : null,
        lo ? chip(d.label + " ≥ " + lo, "attr_" + d.key + "_min") : null,
        hi ? chip(d.label + " ≤ " + hi, "attr_" + d.key + "_max") : null,
      ];
    }),
  ].filter((c): c is Chip => c !== null);

  const withGeo = useMemo(() => items.filter((h) => geoFrom(h) != null), [items]);
  const listHref = hrefFor(params, {});

  return (
    <div className="map-page">
      <div className="map-shell">
        <div className="map-canvas" ref={mapElRef} role="region" aria-label={MAP_ARIA_LABEL} />

        <div className="map-toolbar">
          {chips.length > 0 && (
            <div className="chips" aria-live="polite">
              {chips.map((c) => (
                <span key={c.label} className="chip">
                  {c.label}
                  <Link href={c.href} aria-label={FILTERS_REMOVE_ARIA + ": " + c.label}>
                    <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2"><path d="m6 6 12 12M18 6 6 18" /></svg>
                  </Link>
                </span>
              ))}
            </div>
          )}
          <div className="map-actions">
            {phase === "ok" && (
              <span className="meta num map-total">{total}{RESULTS_FOUND_SUFFIX}</span>
            )}
            <button type="button" className="btn btn-secondary" onClick={() => setSheetOpen(true)}>
              <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" aria-hidden="true"><path d="M4 7h16M7 12h10M10 17h4" /></svg>
              {MAP_FILTERS_BUTTON}
            </button>
            <Link className="btn btn-secondary" href={listHref}>{LIST_VIEW}</Link>
          </div>
        </div>

        {phase === "loading" && (
          <div className="map-state" role="status">
            <p className="meta" style={{ fontSize: 13 }}>{MAP_LOADING}</p>
          </div>
        )}

        {phase === "error" && (
          <div className="map-state" role="alert">
            <div className="map-state-inner">
              <p>{MAP_ERROR}</p>
              <button type="button" className="btn btn-primary" onClick={() => setRetryTick((t) => t + 1)}>{MSG_RETRY}</button>
            </div>
          </div>
        )}

        {phase === "ok" && total === 0 && (
          <div className="map-state">
            <div className="map-state-inner">
              <p>{MAP_EMPTY}</p>
              <Link className="btn btn-primary" href={listHref}>{MAP_EMPTY_LIST_CTA}</Link>
            </div>
          </div>
        )}

        {phase === "ok" && total > 0 && withGeo.length === 0 && (
          <div className="map-state">
            <div className="map-state-inner">
              <p>{MAP_NO_COORDS}</p>
              <Link className="btn btn-primary" href={listHref}>{MAP_EMPTY_LIST_CTA}</Link>
            </div>
          </div>
        )}

        {card && (
          <div
            className={"map-card" + (card.hit.status === "sold" ? " is-sold" : "")}
            ref={cardElRef}
            style={cardPos ? { left: cardPos.left, top: cardPos.top } : { left: -9999, top: -9999 }}
            onMouseEnter={() => {
              if (closeTimer.current != null) window.clearTimeout(closeTimer.current);
            }}
            onMouseLeave={() => {
              if (card.pinned) return;
              if (closeTimer.current != null) window.clearTimeout(closeTimer.current);
              closeTimer.current = window.setTimeout(() => {
                closeTimer.current = null;
                setHoveredCard((h) => (h && !h.pinned ? null : h));
              }, 150);
            }}
          >
            <Link className="map-card-main" href={"/listing/" + card.hit.id}>
              <span className="map-card-thumb">
                {card.hit.image_urls?.[0] ? (
                  // eslint-disable-next-line @next/next/no-img-element
                  <img src={card.hit.image_urls[0]} alt={card.hit.title} />
                ) : (
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.2" aria-hidden="true">
                    <rect x="3.5" y="7" width="17" height="12" rx="2.5" /><path d="M9 7l1.2-2h3.6L15 7" /><circle cx="12" cy="13" r="3.2" />
                  </svg>
                )}
                {card.hit.status === "sold" && <span className="badge-sold">{SOLD_BADGE}</span>}
              </span>
              <span className="map-card-body">
                <span className="map-card-title">{card.hit.title}</span>
                <span className="map-card-price">{price(card.hit.price_cents, CURRENCY_SYMBOL)}</span>
                {card.hit.location_name ? <span className="map-card-loc">{card.hit.location_name}</span> : null}
                <span className="map-card-open">{MAP_OPEN_LISTING} →</span>
              </span>
            </Link>
            <button type="button" className="map-card-x" aria-label={MAP_CLOSE_CARD_ARIA}
                    onClick={() => { setPinnedCard(null); setHoveredCard(null); }}>
              <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2"><path d="m6 6 12 12M18 6 6 18" /></svg>
            </button>
          </div>
        )}
      </div>

      {phase === "ok" && total > items.length && (
        <p className="meta map-cap-note">{MAP_CAP_NOTE(items.length)}</p>
      )}

      {/* Filters sheet: the shared results-page panel, pointed at /map so
          every filter change stays on the map (URL-driven refetch). */}
      {taxo && (
        <SearchFilters
          q={params.q ?? ""}
          categoryId={selId}
          categories={taxo.cats}
          defs={defs}
          current={params}
          cities={taxo.cities}
          counties={taxo.counties}
          open={sheetOpen}
          onToggle={setSheetOpen}
          path="/map"
        />
      )}
    </div>
  );
}
