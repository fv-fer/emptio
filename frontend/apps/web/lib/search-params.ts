import type { LocationNode } from "@emptio/api";

/** Merge URL params with overrides, dropping empty values → "/search?…"
 *  (no trailing "?" when the result is empty). */
export function hrefFor(current: Record<string, string>, extra: Record<string, string>): string {
  const all = { ...current, ...extra };
  for (const k of Object.keys(all)) if (all[k] === undefined || all[k] === "") delete all[k];
  const s = new URLSearchParams(all).toString();
  return "/search" + (s ? "?" + s : "");
}

/**
 * Location filter contract shared by the home widget and the search sidebar.
 *
 * A radius defines the scope — the geo filter (lat/lon/radius_km) replaces the
 * exact location, because an exact city filter would exclude
 * neighbourhood-level listings and fight the radius. Without a radius, a city
 * selection expands to city + its neighbourhoods (listings attach to either),
 * a county expands to its cities, and a neighbourhood filters exactly.
 */
export function applyLocation(
  params: URLSearchParams,
  loc: LocationNode | null,
  radius: string,
  cities: LocationNode[],
  hoods?: LocationNode[],
): void {
  if (!loc) return;
  if (loc.lat != null && loc.lon != null && Number(radius) > 0) {
    params.set("lat", String(loc.lat));
    params.set("lon", String(loc.lon));
    params.set("radius_km", radius);
  } else if (loc.type === "neighbourhood") {
    params.set("location_id", loc.id);
  } else if (loc.type === "city") {
    const ids = [loc.id, ...(hoods ?? []).map((h) => h.id)];
    if (ids.length > 1) params.set("location_ids", ids.join(","));
    else params.set("location_id", loc.id);
  } else if (loc.type === "county") {
    const ids = cities.filter((c) => c.parent_id === loc.id).map((c) => c.id);
    if (ids.length > 0) params.set("location_ids", ids.join(","));
  }
}
