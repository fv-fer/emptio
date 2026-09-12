/**
 * @emptio/geo — pure geospatial helpers shared by the web and mobile map
 * surfaces. No dependencies, no platform APIs: everything here is math over
 * the location taxonomy + search hit shapes.
 *
 * A listing points at a `locations` row (country → county → city →
 * neighbourhood), but the coordinates that reach the clients are the LISTING's
 * resolved pin, not that row's raw centroid: the API spreads the centroid
 * deterministically per listing (so listings sharing a location do not stack on
 * one marker) and reports how it got there in `pin_source`. See
 * docs/plans/listing-pins.md. The "approximate area" circle still communicates
 * scale (whole city vs. one neighbourhood), so exactness stays deliberately
 * approximate.
 *
 * Three sibling modules make up the package: this one (taxonomy + hit math),
 * `map-style` (palette + pin glyph) and `map-features` (GeoJSON payloads).
 */

export * from "./map-features";
export * from "./map-style";

/** The four `locations.type` values as carried by the listings API and the
 *  taxonomy snapshot. */
export type LocationType = "country" | "county" | "city" | "neighbourhood";

/** Default approximate radius (km) for each location type. Deliberately
 *  generous: the ring says "somewhere in this part of town", so a pin dropped
 *  anywhere inside it stays a plausible place for the listing.
 *  - neighbourhood ≈ 3 km (a walkable quarter, generously drawn)
 *  - city ≈ 4.5 km default; big cities get a curated, larger radius
 *  - county ≈ 25 km (the whole županija)
 *  - country → no circle (null) */
export const DEFAULT_RADIUS_KM: Record<Exclude<LocationType, "country">, number> = {
  neighbourhood: 3,
  city: 4.5,
  county: 25,
};

/**
 * Curated radii (km) for the biggest Croatian cities, keyed by their real
 * `locations.id` (e.g. `hr-21-zagreb`). The default city radius under-shoots
 * these municipalities, so they get explicit values. Purely approximate —
 * values are chosen so the circle roughly covers the built-up city.
 */
export const CITY_RADII_KM: Record<string, number> = {
  "hr-21-zagreb": 15,
  "hr-17-split": 10,
  "hr-08-rijeka": 7.5,
  "hr-14-osijek": 6.5,
  "hr-13-zadar": 6,
  "hr-18-pula": 5,
  "hr-19-dubrovnik": 4.5,
  "hr-05-varazdin": 5,
  "hr-04-karlovac": 4.5,
  "hr-12-slavonski-brod": 4.5,
  "hr-03-sisak": 4.5,
  "hr-01-velika-gorica": 4.5,
};

/**
 * Approximate circle radius (km) for a location: type-driven with a curated
 * override for big cities. Returns null when no circle makes sense (the
 * whole country — the listing's location is the country row).
 *
 * @param locationType the location row's type, e.g. `"neighbourhood"`
 * @param locationId   the location row's id, used for the curated city table
 */
export function radiusKmFor(
  locationType?: string | null,
  locationId?: string | null,
): number | null {
  switch (locationType) {
    case "country":
      return null;
    case "neighbourhood":
      return DEFAULT_RADIUS_KM.neighbourhood;
    case "county":
      return DEFAULT_RADIUS_KM.county;
    case "city": {
      if (locationId && locationId in CITY_RADII_KM) {
        return CITY_RADII_KM[locationId];
      }
      return DEFAULT_RADIUS_KM.city;
    }
    default:
      // Unknown/missing type: treat like a default city — something is
      // plotted, the scale just says "somewhere around here".
      return DEFAULT_RADIUS_KM.city;
  }
}

/** Axis-aligned bounding box of a circle around (lat, lon). */
export interface Bounds {
  north: number;
  south: number;
  east: number;
  west: number;
}

/**
 * Bounding box of a `radiusKm` circle centered at (lat, lon). A null radius
 * (country-level, or no coordinates) yields null — callers then fall back to
 * a pin-only view. Uses the equirectangular approximation, fine at these
 * scales.
 */
export function boundsFor(
  lat: number,
  lon: number,
  radiusKm: number | null,
): Bounds | null {
  if (radiusKm == null || !isFinite(lat) || !isFinite(lon)) {
    return null;
  }
  const kmPerDegLat = 111.32;
  const kmPerDegLon = kmPerDegLat * Math.max(Math.cos((lat * Math.PI) / 180), 0.01);
  return {
    north: lat + radiusKm / kmPerDegLat,
    south: lat - radiusKm / kmPerDegLat,
    east: lon + radiusKm / kmPerDegLon,
    west: lon - radiusKm / kmPerDegLon,
  };
}

/** A resolved coordinate pair in the shared lat/lon naming. */
export interface GeoPoint {
  lat: number;
  lon: number;
}

/** A search hit or listing carrying coordinates (meili `_geo` or flat
 *  lat/lon). Meili spells the longitude `lng`, the listings API `lon` —
 *  both are accepted. */
export interface GeoCarrier {
  _geo?: { lat?: number; lng?: number; lon?: number } | null;
  lat?: number | null;
  lon?: number | null;
}

/**
 * Extracts the first usable coordinate pair from a search hit or listing.
 * Returns null when the object carries none (listings without coords have no
 * pin on the map).
 */
export function geoFrom(hit: GeoCarrier | null | undefined): GeoPoint | null {
  const g = hit?._geo;
  if (g && typeof g.lat === "number" && typeof g.lng === "number") {
    return { lat: g.lat, lon: g.lng };
  }
  if (g && typeof g.lat === "number" && typeof g.lon === "number") {
    return { lat: g.lat, lon: g.lon };
  }
  if (hit && typeof hit.lat === "number" && typeof hit.lon === "number") {
    return { lat: hit.lat, lon: hit.lon };
  }
  return null;
}
