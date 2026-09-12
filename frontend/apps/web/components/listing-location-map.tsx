"use client";

import { useEffect, useRef } from "react";
import Link from "next/link";
import { boundsFor, PIN_VARIANT, radiusKmFor } from "@emptio/geo";
import { pathHref } from "@/lib/search-params";
import {
  addPinIcons, COLORS, emptyFeatureCollection, initMapWorker, locationMapFeatures,
  MAP_ATTRIBUTION, MAP_STYLE_URL, waitForStyleLoad,
} from "@/components/map-base";
import {
  MAP_APPROX_NOTE, MAP_DETAIL_ARIA, MAP_LOCATION_UNAVAILABLE,
  MAP_PIN_EXACT_NOTE, MAP_PIN_STREET_NOTE, MAP_SEARCH_IN_AREA,
} from "@emptio/i18n";
import type { GeoJSONSource, Map as MlMap } from "maplibre-gl";

interface Props {
  lat: number;
  lon: number;
  locationName?: string;
  street?: string;
  locationType?: string | null;
  locationId?: string | null;
  categoryId?: string;
  /** How the API resolved lat/lon: "location" (a per-listing spread around the
   *  location centroid — approximate), "seller" (the seller placed it) or
   *  "street" (resolved from the street name). */
  pinSource?: string;
}

/**
 * Detail-page location map: pin at the listing's location centroid plus a
 * translucent "approximate area" ring sized from the location type (drawn
 * as a 96-gon — MapLibre has no geographic-radius circle), viewport fitted
 * to the area.
 *
 * When the seller placed the point themselves (`pin_source` !== "location") the
 * map tells the truth about it: no ring — an area circle around a point the
 * seller marked would overstate nothing while the pin itself is exact — and a
 * caption that says so. The glyph stays the same gold pin: how precise the
 * coordinate is belongs in the caption, not in the marker. MapLibre GL is
 * imported lazily inside an effect, so this module never touches the DOM/`window`
 * during SSR (the detail page is a server component). A country-level listing
 * (no sensible circle) gets the static placeholder instead of a map.
 */
export function ListingLocationMap({
  lat, lon, locationName, street, locationType, locationId, categoryId, pinSource,
}: Props) {
  const elRef = useRef<HTMLDivElement | null>(null);
  const exact = pinSource === "seller" || pinSource === "street";
  const radiusKm = radiusKmFor(locationType, locationId);
  const hasCircle = radiusKm != null && boundsFor(lat, lon, radiusKm) != null;
  const note = exact ? (pinSource === "street" ? MAP_PIN_STREET_NOTE : MAP_PIN_EXACT_NOTE) : MAP_APPROX_NOTE;

  useEffect(() => {
    if (!hasCircle || radiusKm == null) return;
    const el = elRef.current;
    if (!el) return;
    const bounds = boundsFor(lat, lon, radiusKm);
    if (!bounds) return;
    let map: MlMap | null = null;
    let alive = true;
    let raf = 0;
    void (async () => {
      const ml = await import("maplibre-gl");
      if (!alive) return;
      initMapWorker(ml); // before any Map: point at the vendored worker
      map = new ml.Map({
        container: el,
        style: MAP_STYLE_URL,
        attributionControl: false,
        center: [lon, lat],
        zoom: exact ? 15 : 12,
      });
      map.addControl(new ml.NavigationControl({ showCompass: false }), "top-left");
      map.addControl(new ml.AttributionControl({ compact: true, customAttribution: MAP_ATTRIBUTION }), "bottom-right");
      try {
        await waitForStyleLoad(map);
        await addPinIcons(map);
      } catch (err) {
        console.error("map style:", err);
        return;
      }
      if (!alive) return;
      map.addSource("listing", { type: "geojson", data: emptyFeatureCollection() });
      // Ring + fill for the approximate area (exact pins draw none), pin on top.
      if (!exact) {
        map.addLayer({
          id: "area-fill",
          type: "fill",
          source: "listing",
          filter: ["==", ["get", "kind"], "area"],
          paint: { "fill-color": COLORS.accentStrong, "fill-opacity": 0.12 },
        });
        map.addLayer({
          id: "area-line",
          type: "line",
          source: "listing",
          filter: ["==", ["get", "kind"], "area"],
          paint: {
            "line-color": COLORS.accentStrong,
            "line-width": 1.5,
            "line-opacity": 0.55,
          },
        });
      }
      map.addLayer({
        id: "pin",
        type: "symbol",
        source: "listing",
        filter: ["==", ["get", "kind"], "pin"],
        layout: {
          "icon-image": PIN_VARIANT.id,
          "icon-size": 1,
          "icon-anchor": "bottom",
          "icon-allow-overlap": true,
        },
      });
      // Ring first (drawn under), pin on top — the same feature set the mobile
      // detail map feeds into its own ShapeSource (`locationMapFeatures`), minus
      // the ring when the point is exact.
      (map.getSource("listing") as GeoJSONSource).setData(
        locationMapFeatures(lat, lon, exact ? null : radiusKm),
      );
      if (exact) {
        // Street-level view around a point the seller marked: the area fit would
        // zoom out to the whole city and hide what the pin is claiming.
        map.jumpTo({ center: [lon, lat], zoom: 15 });
      } else {
        map.fitBounds([[bounds.west, bounds.south], [bounds.east, bounds.north]], {
          padding: 26,
          maxZoom: 14,
        });
      }
      // The container has a fixed CSS height, but a late layout pass (fonts,
      // images) can still leave the map at 0×0 — re-measure on the next frame.
      raf = requestAnimationFrame(() => map?.resize());
      // ?debug on the URL exposes the instance for console inspection.
      if (new URLSearchParams(window.location.search).has("debug")) {
        (window as unknown as Record<string, unknown>).__emptioDetailMap = map;
      }
    })();
    return () => {
      alive = false;
      cancelAnimationFrame(raf);
      map?.remove();
    };
  }, [lat, lon, radiusKm, hasCircle, locationName, exact]);

  if (!hasCircle) {
    return (
      <div className="loc-card loc-card-static">
        <svg className="pin-glyph" width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden="true">
          <path d="M12 21s7-5.5 7-11a7 7 0 1 0-14 0c0 5.5 7 11 7 11z" />
          <circle cx="12" cy="10" r="2.5" />
        </svg>
        <div className="loc-static-text">
          {street ? <strong>{street}</strong> : null}
          {locationName ? <span>{locationName}</span> : null}
          <p className="meta">{MAP_LOCATION_UNAVAILABLE}</p>
        </div>
      </div>
    );
  }

  const areaHref = pathHref("/search", {}, {
    ...(categoryId ? { category_id: categoryId } : {}),
    lat: String(lat),
    lon: String(lon),
    ...(radiusKm != null ? { radius_km: String(radiusKm) } : {}),
  });

  return (
    <div className="loc-card loc-card-map">
      <div className="listing-map" ref={elRef} role="region" aria-label={MAP_DETAIL_ARIA} />
      <div className="map-caption">
        <div className="map-caption-text">
          {street ? <strong>{street}</strong> : null}
          {locationName ? <span>{`${locationName} (${note})`}</span> : null}
        </div>
        <Link className="btn btn-secondary" href={areaHref}>{MAP_SEARCH_IN_AREA}</Link>
      </div>
    </div>
  );
}
