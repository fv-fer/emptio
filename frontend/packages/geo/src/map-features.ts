/**
 * @emptio/geo — GeoJSON payloads for the map layers.
 *
 * Both platforms feed the same features into their own MapLibre: the web uses
 * a `GeoJSONSource` with `addImage`-registered pins, mobile a `<ShapeSource>`
 * with the same glyphs registered through `<Images>`. Sharing the *data*
 * builders here means the two surfaces cannot drift apart in geometry — the
 * only per-platform part left is the layer spec itself.
 *
 * The shapes are declared structurally (no `@types/geojson` dependency):
 * they are assignable to MapLibre's GeoJSON types, which is all either
 * binding needs. This module has no imports on purpose — it stays importable
 * straight from Node (type stripping) for verification scripts.
 */

/** `[longitude, latitude]` — GeoJSON order, the reverse of `GeoPoint`. */
export type Position = [number, number];

export interface PolygonGeometry {
  type: "Polygon";
  coordinates: number[][][];
}

export interface PointGeometry {
  type: "Point";
  coordinates: Position;
}

/** The translucent "approximate area" ring of the detail map. */
export interface AreaFeature {
  type: "Feature";
  properties: { kind: "area" };
  geometry: PolygonGeometry;
}

/** The centroid pin of a listing (or any single coordinate). */
export interface PinFeature {
  type: "Feature";
  properties: { kind: "pin" };
  geometry: PointGeometry;
}

export type MapFeature = AreaFeature | PinFeature;

export interface MapFeatureCollection {
  type: "FeatureCollection";
  features: MapFeature[];
}

/**
 * Approximate circle around a center, as an equirectangular polygon (111.32
 * km per degree of latitude; longitude scaled by cos(lat)). MapLibre has no
 * geographic-radius circle primitive on either platform — web would need 96
 * `addLayer`s and native a `CircleLayer` in meters — so the ring is drawn as
 * a 96-gon and both surfaces use the identical geometry. Radius error stays
 * below 0.1% at 25 km.
 *
 * @param lat      center latitude
 * @param lon      center longitude
 * @param radiusM  radius in **meters**
 * @param segments polygon resolution (96 by default)
 */
export function circlePolygon(
  lat: number,
  lon: number,
  radiusM: number,
  segments = 96,
): PolygonGeometry {
  const mPerDegLat = 111_320;
  const mPerDegLng = 111_320 * Math.cos((lat * Math.PI) / 180);
  const dLat = radiusM / mPerDegLat;
  const dLng = radiusM / mPerDegLng;
  const ring: number[][] = [];
  for (let i = 0; i < segments; i++) {
    const a = (i / segments) * Math.PI * 2;
    ring.push([lon + dLng * Math.sin(a), lat + dLat * Math.cos(a)]);
  }
  ring.push([...ring[0]]);
  return { type: "Polygon", coordinates: [ring] };
}

/** `circlePolygon` wrapped as the `kind: "area"` feature the fill/line layers
 *  filter on. */
export function circleFeature(
  lat: number,
  lon: number,
  radiusM: number,
  segments = 96,
): AreaFeature {
  return {
    type: "Feature",
    properties: { kind: "area" },
    geometry: circlePolygon(lat, lon, radiusM, segments),
  };
}

/** The `kind: "pin"` feature the symbol layer filters on. */
export function pinFeature(lat: number, lon: number): PinFeature {
  return {
    type: "Feature",
    properties: { kind: "pin" },
    geometry: { type: "Point", coordinates: [lon, lat] },
  };
}

/** Empty collection for sources that start with nothing plotted. */
export function emptyFeatureCollection(): MapFeatureCollection {
  return { type: "FeatureCollection", features: [] };
}

/**
 * Great-circle distance in metres between two coordinates (haversine). Shared
 * because both platforms need the same answer: the sell page warns when a
 * dragged pin lands well outside the listing's approximate area, and mobile
 * mirrors web exactly. Server-side Go has the same function in
 * `services/listings/internal/model/pin.go` (`DistanceM`) for the pin sanity
 * cap — keep the two consistent.
 */
export function distanceM(lat1: number, lon1: number, lat2: number, lon2: number): number {
  const earthRadiusM = 6_371_000;
  const rad = Math.PI / 180;
  const dLat = (lat2 - lat1) * rad;
  const dLng = (lon2 - lon1) * rad;
  const a =
    Math.sin(dLat / 2) * Math.sin(dLat / 2) +
    Math.cos(lat1 * rad) * Math.cos(lat2 * rad) * Math.sin(dLng / 2) * Math.sin(dLng / 2);
  return earthRadiusM * 2 * Math.atan2(Math.sqrt(a), Math.sqrt(1 - a));
}

/**
 * The feature set of the listing-detail map: the approximate-area ring (when
 * `radiusKm` is set — a country-level listing has none) plus the centroid pin.
 * One source, two layers, filtered by `kind` on both platforms.
 */
export function locationMapFeatures(
  lat: number,
  lon: number,
  radiusKm: number | null,
): MapFeatureCollection {
  return {
    type: "FeatureCollection",
    features: [
      ...(radiusKm != null ? [circleFeature(lat, lon, radiusKm * 1000)] : []),
      pinFeature(lat, lon),
    ],
  };
}
