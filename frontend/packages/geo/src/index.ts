/**
 * @emptio/geo — pure geospatial helpers shared by the web and mobile map
 * surfaces. No dependencies, no platform APIs: everything here is math over
 * the location taxonomy + search hit shapes.
 *
 * emptio never stores per-listing coordinates: a listing points at a
 * `locations` row (country → county → city → neighbourhood) and the map
 * renders that row's centroid plus an "approximate area" circle. Exactness
 * is deliberately approximate — the circle only communicates scale
 * (whole city vs. one neighbourhood).
 */

/** The four `locations.type` values as carried by the listings API and the
 *  taxonomy snapshot. */
export type LocationType = "country" | "county" | "city" | "neighbourhood";

/** Default approximate radius (km) for each location type.
 *  - neighbourhood ≈ 1.75 km (a walkable quarter)
 *  - city ≈ 3 km default; big cities get a curated, larger radius
 *  - county ≈ 25 km (the whole županija)
 *  - country → no circle (null) */
export const DEFAULT_RADIUS_KM: Record<Exclude<LocationType, "country">, number> = {
  neighbourhood: 1.75,
  city: 3,
  county: 25,
};

/**
 * Curated radii (km) for the biggest Croatian cities, keyed by their real
 * `locations.id` (e.g. `hr-21-zagreb`). The default city radius under-shoots
 * these municipalities, so they get explicit values. Purely approximate —
 * values are chosen so the circle roughly covers the built-up city.
 */
export const CITY_RADII_KM: Record<string, number> = {
  "hr-21-zagreb": 10.5,
  "hr-17-split": 7,
  "hr-08-rijeka": 5,
  "hr-14-osijek": 4.5,
  "hr-13-zadar": 4,
  "hr-18-pula": 3.5,
  "hr-19-dubrovnik": 3,
  "hr-05-varazdin": 3.5,
  "hr-04-karlovac": 3,
  "hr-12-slavonski-brod": 3,
  "hr-03-sisak": 3,
  "hr-01-velika-gorica": 3,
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
