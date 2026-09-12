"use client";

import { useEffect, useRef, useState } from "react";
import { boundsFor, circleFeature, distanceM, PIN_SIZE, PIN_VARIANT, pinSvg } from "@emptio/geo";
import {
  COLORS, emptyFeatureCollection, initMapWorker, MAP_ATTRIBUTION, MAP_STYLE_URL,
  waitForStyleLoad,
} from "@/components/map-base";
import {
  SELL_PIN_HINT, SELL_PIN_LABEL, SELL_PIN_OUTSIDE_AREA, SELL_PIN_RESET,
  SELL_PIN_STATE_APPROX, SELL_PIN_STATE_APPROX_HINT, SELL_PIN_STATE_EXACT,
  SELL_PIN_STATE_EXACT_HINT,
} from "@emptio/i18n";
import type { GeoJSONSource, Map as MlMap, Marker as MlMarker } from "maplibre-gl";

/** A point the seller placed on the map. */
export interface PickedPin {
  lat: number;
  lon: number;
}

interface Props {
  /** Suggested point: the centroid of the location the seller picked. */
  lat: number;
  lon: number;
  /** Approximate-area radius in km; null → no ring (country-level location). */
  radiusKm: number | null;
  /** The seller's own point, or null while the listing stays approximate. */
  pin: PickedPin | null;
  /** Called when the seller drops or clicks a point. */
  onPinChange: (pin: PickedPin) => void;
  /** Clears the pin — the listing goes back to its approximate location. */
  onPinReset: () => void;
  ariaLabel: string;
}

/** The marker artwork: the one glyph `@emptio/geo` registers for the map layers.
 *  The picker draws a DOM marker (dragging is a DOM affordance in MapLibre GL),
 *  not a symbol layer, but it must show the same pin as the browse and detail
 *  maps. The state it marks — the seller's own point vs. the location centroid —
 *  is spelled out in the caption below, not encoded in the glyph. */
const PIN_MARKER_SVG = pinSvg(PIN_VARIANT.fill);

/**
 * Sell-page location picker: the listing's approximate area plus a **draggable**
 * pin the seller can place at any moment (docs/plans/listing-pins.md). Clicking
 * anywhere on the map also drops the pin, which is the accessible path and the
 * one that works identically on touch devices.
 *
 * The marker is a DOM element (not a symbol layer) because dragging is a DOM
 * affordance in MapLibre GL; its artwork still comes from `@emptio/geo`, so it
 * is the same gold pin the browse and detail maps draw.
 *
 * MapLibre GL is imported lazily inside the effect: this module is safe to
 * render on the server, and the map is only created once the container exists.
 */
export function PinPickerMap({
  lat, lon, radiusKm, pin, onPinChange, onPinReset, ariaLabel,
}: Props) {
  const elRef = useRef<HTMLDivElement | null>(null);
  const mapRef = useRef<MlMap | null>(null);
  const markerRef = useRef<MlMarker | null>(null);
  const markerElRef = useRef<HTMLDivElement | null>(null);
  // Latest callbacks without re-creating the map on every render.
  const onPinChangeRef = useRef(onPinChange);
  const [ready, setReady] = useState(false);

  useEffect(() => {
    onPinChangeRef.current = onPinChange;
  }, [onPinChange]);

  // Create the map once. Everything that depends on props is synced below.
  useEffect(() => {
    const el = elRef.current;
    if (!el) return;
    let alive = true;
    let raf = 0;
    void (async () => {
      const ml = await import("maplibre-gl");
      if (!alive) return;
      initMapWorker(ml); // before any Map: point at the vendored worker
      const map = new ml.Map({
        container: el,
        style: MAP_STYLE_URL,
        attributionControl: false,
        center: [lon, lat],
        zoom: 13,
      });
      mapRef.current = map;
      map.addControl(new ml.NavigationControl({ showCompass: false }), "top-left");
      map.addControl(new ml.AttributionControl({ compact: true, customAttribution: MAP_ATTRIBUTION }), "bottom-right");
      try {
        await waitForStyleLoad(map);
      } catch (err) {
        console.error("map style:", err);
        return;
      }
      if (!alive) return;

      map.addSource("pick", { type: "geojson", data: emptyFeatureCollection() });
      // The approximate area stays visible while pinning: it is the frame of
      // reference the seller is placing the point inside of.
      map.addLayer({
        id: "pick-area-fill",
        type: "fill",
        source: "pick",
        paint: { "fill-color": COLORS.accentStrong, "fill-opacity": 0.12 },
      });
      map.addLayer({
        id: "pick-area-line",
        type: "line",
        source: "pick",
        paint: { "line-color": COLORS.accentStrong, "line-width": 1.5, "line-opacity": 0.55 },
      });

      // Click-to-place. A click on the marker does not reach the canvas, so the
      // two handlers never fire for the same gesture.
      map.on("click", (e) => onPinChangeRef.current({ lat: e.lngLat.lat, lon: e.lngLat.lng }));

      const markerEl = document.createElement("div");
      markerEl.className = "pin-picker-marker";
      markerEl.style.width = `${PIN_SIZE.width}px`;
      markerEl.style.height = `${PIN_SIZE.height}px`;
      markerElRef.current = markerEl;
      const marker = new ml.Marker({ element: markerEl, draggable: true, anchor: "bottom" })
        .setLngLat([lon, lat])
        .addTo(map);
      markerRef.current = marker;
      marker.on("dragstart", () => {
        markerEl.classList.add("is-dragging");
      });
      marker.on("dragend", () => {
        markerEl.classList.remove("is-dragging");
        const ll = marker.getLngLat();
        onPinChangeRef.current({ lat: ll.lat, lon: ll.lng });
      });

      // The container has a fixed CSS height, but a late layout pass can still
      // leave the map at 0×0 — re-measure on the next frame.
      raf = requestAnimationFrame(() => map.resize());
      setReady(true);
    })();
    return () => {
      alive = false;
      cancelAnimationFrame(raf);
      markerRef.current?.remove();
      mapRef.current?.remove();
      mapRef.current = null;
      markerRef.current = null;
      markerElRef.current = null;
      setReady(false);
    };
    // Deps are intentionally the initial point only: later changes are synced
    // by the effects below instead of rebuilding the map.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Ring + viewport follow the chosen location.
  useEffect(() => {
    const map = mapRef.current;
    if (!ready || !map) return;
    const source = map.getSource("pick") as GeoJSONSource | undefined;
    if (!source) return;
    source.setData({
      type: "FeatureCollection",
      features: radiusKm != null ? [circleFeature(lat, lon, radiusKm * 1000)] : [],
    });
    const bounds = radiusKm != null ? boundsFor(lat, lon, radiusKm) : null;
    if (bounds) {
      map.fitBounds([[bounds.west, bounds.south], [bounds.east, bounds.north]], {
        padding: 34,
        maxZoom: 15,
      });
    } else {
      map.jumpTo({ center: [lon, lat], zoom: 12 });
    }
  }, [ready, lat, lon, radiusKm]);

  // Marker position + artwork follow the pin (null → the suggested point).
  useEffect(() => {
    const marker = markerRef.current;
    const markerEl = markerElRef.current;
    if (!ready || !marker || !markerEl) return;
    const at = pin ?? { lat, lon };
    const current = marker.getLngLat();
    if (current.lat !== at.lat || current.lng !== at.lon) {
      marker.setLngLat([at.lon, at.lat]);
    }
    markerEl.style.backgroundImage = `url("data:image/svg+xml;charset=utf-8,${encodeURIComponent(
      PIN_MARKER_SVG,
    )}")`;
    markerEl.title = pin ? SELL_PIN_STATE_EXACT : SELL_PIN_STATE_APPROX;
  }, [ready, pin, lat, lon]);

  // Soft guidance instead of a hard rule: the server only refuses a pin that is
  // absurdly far from the location, but a seller dragging far outside the area
  // they chose has almost certainly made a mistake.
  const outside = pin != null && radiusKm != null && distanceM(lat, lon, pin.lat, pin.lon) > radiusKm * 1000;

  return (
    <div className="pin-picker">
      <div className="pin-picker-head">
        <span className="pin-picker-label">{SELL_PIN_LABEL}</span>
        <span className="pin-picker-hint">{SELL_PIN_HINT}</span>
      </div>
      <div className="listing-map" ref={elRef} role="region" aria-label={ariaLabel} />
      <div className="pin-picker-state">
        <div className="pin-picker-state-text">
          <strong>{pin ? SELL_PIN_STATE_EXACT : SELL_PIN_STATE_APPROX}</strong>
          <span>{pin ? SELL_PIN_STATE_EXACT_HINT : SELL_PIN_STATE_APPROX_HINT}</span>
        </div>
        {pin && (
          <button type="button" className="btn btn-secondary" onClick={onPinReset}>
            {SELL_PIN_RESET}
          </button>
        )}
      </div>
      {outside && <p className="pin-picker-warn">{SELL_PIN_OUTSIDE_AREA}</p>}
    </div>
  );
}
