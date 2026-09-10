"use client";

import { useEffect, useRef } from "react";
import Link from "next/link";
import { boundsFor, radiusKmFor } from "@emptio/geo";
import { pathHref } from "@/lib/search-params";
import {
  addPinIcons, circleFeature, COLORS, emptyFeatureCollection, initMapWorker,
  MAP_ATTRIBUTION, MAP_STYLE_URL, waitForStyleLoad,
} from "@/components/map-base";
import {
  MAP_AREA_CAPTION, MAP_DETAIL_ARIA, MAP_LOCATION_UNAVAILABLE,
  MAP_SEARCH_IN_AREA,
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
}

/**
 * Detail-page location map: pin at the listing's location centroid plus a
 * translucent "approximate area" ring sized from the location type (drawn
 * as a 96-gon — MapLibre has no geographic-radius circle), viewport fitted
 * to the area. The listing itself never stores exact coordinates — the pin
 * marks the centroid of its `locations` row.
 *
 * MapLibre GL is imported lazily inside an effect, so this module never
 * touches the DOM/`window` during SSR (the detail page is a server
 * component). A country-level listing (no sensible circle) gets the static
 * placeholder instead of a map.
 */
export function ListingLocationMap({
  lat, lon, locationName, street, locationType, locationId, categoryId,
}: Props) {
  const elRef = useRef<HTMLDivElement | null>(null);
  const radiusKm = radiusKmFor(locationType, locationId);
  const hasCircle = radiusKm != null && boundsFor(lat, lon, radiusKm) != null;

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
        zoom: 12,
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
      // Ring + fill for the approximate area, pin on top.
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
      map.addLayer({
        id: "pin",
        type: "symbol",
        source: "listing",
        filter: ["==", ["get", "kind"], "pin"],
        layout: {
          "icon-image": "pin",
          "icon-size": 1,
          "icon-anchor": "bottom",
          "icon-allow-overlap": true,
        },
      });
      const area = circleFeature(lat, lon, radiusKm * 1000);
      (map.getSource("listing") as GeoJSONSource).setData({
        type: "FeatureCollection",
        features: [
          area,
          {
            type: "Feature",
            properties: { kind: "pin" },
            geometry: { type: "Point", coordinates: [lon, lat] },
          },
        ],
      });
      map.fitBounds([[bounds.west, bounds.south], [bounds.east, bounds.north]], {
        padding: 26,
        maxZoom: 14,
      });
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
  }, [lat, lon, radiusKm, hasCircle, locationName]);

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
          {locationName ? <span>{MAP_AREA_CAPTION(locationName)}</span> : null}
        </div>
        <Link className="btn btn-secondary" href={areaHref}>{MAP_SEARCH_IN_AREA}</Link>
      </div>
    </div>
  );
}
