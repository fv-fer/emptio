import { useCallback, useEffect, useMemo, useState } from "react";
import { ActivityIndicator, Button, Image, Pressable, Text, View } from "react-native";
import MapView, { Marker } from "react-native-maps";
import { Link, router, useLocalSearchParams } from "expo-router";
import { price, type Listing, type SearchQuery } from "@emptio/api";
import { gw } from "@/src/api";
import { geoFrom, type GeoPoint } from "@emptio/geo";
import {
  CURRENCY_SYMBOL, MAP_ARIA_LABEL, MAP_CAP_NOTE, MAP_EMPTY, MAP_EMPTY_LIST_CTA,
  MAP_ERROR, MAP_LOADING, MAP_OPEN_LISTING, MSG_RETRY, SOLD_BADGE,
} from "@emptio/i18n";

/** Marker pins: active = accent, sold = muted, selected = accent-strong. */
const PIN_ACTIVE = "#0c72cb";
const PIN_SOLD = "#5c646f";
const PIN_SELECTED = "#0058b6";

/** v1 fetch cap: the map paginates over all matches (per_page=100) up to this
 *  many items — no marker clustering on mobile yet (web-only for now). */
const PAGE_SIZE = 100;
const FETCH_CAP = 300;

/** Query params that carry numbers (everything else passes through as-is —
 *  the search contract treats unknown params like attr_* filters leniently). */
const NUMERIC_PARAMS = new Set(["lat", "lon", "radius_km", "price_min", "price_max"]);

/** Build a SearchQuery from whatever string params the URL carries, dropping
 *  empty/array values. q/category_id/lat/lon/radius_km are what the app links
 *  in v1 (search swap + "search in this area"), but the map stays generic. */
function toSearchQuery(params: Record<string, string | string[]>): SearchQuery {
  const query: SearchQuery = {};
  for (const [key, raw] of Object.entries(params)) {
    if (typeof raw !== "string" || raw === "") continue;
    if (NUMERIC_PARAMS.has(key)) {
      const n = Number(raw);
      if (Number.isFinite(n)) query[key] = n;
    } else {
      query[key] = raw;
    }
  }
  return query;
}

/** Initial viewport covering all pins with a little padding; degenerate cases
 *  (one pin, or all pins on one spot) fall back to ~0.05°. */
function regionForPoints(points: readonly GeoPoint[]) {
  let minLat = Infinity, maxLat = -Infinity, minLon = Infinity, maxLon = -Infinity;
  for (const p of points) {
    if (p.lat < minLat) minLat = p.lat;
    if (p.lat > maxLat) maxLat = p.lat;
    if (p.lon < minLon) minLon = p.lon;
    if (p.lon > maxLon) maxLon = p.lon;
  }
  const latDelta = maxLat > minLat ? (maxLat - minLat) * 1.3 : 0.05;
  const lonDelta = maxLon > minLon ? (maxLon - minLon) * 1.3 : 0.05;
  return {
    latitude: (minLat + maxLat) / 2,
    longitude: (minLon + maxLon) / 2,
    latitudeDelta: latDelta,
    longitudeDelta: lonDelta,
  };
}

/** Full-screen /map route: fetch ALL matches for the current filter URL and
 *  plot a pin per hit that carries coordinates. Pins tap → mini card → detail.
 *  Params come from /search's "Karta" swap (q) and the listing detail's
 *  "Pretraži u ovom području" (category_id + lat/lon/radius_km). */
export default function MapScreen() {
  const params = useLocalSearchParams<Record<string, string | string[]>>();
  const query = useMemo(() => toSearchQuery(params), [params]);
  const [items, setItems] = useState<Listing[]>([]);
  const [total, setTotal] = useState(0);
  const [phase, setPhase] = useState<"loading" | "error" | "ready">("loading");
  const [attempt, setAttempt] = useState(0);
  const [selectedId, setSelectedId] = useState<string | null>(null);

  const reload = useCallback(() => setAttempt((a) => a + 1), []);

  useEffect(() => {
    let cancelled = false;
    setPhase("loading");
    setSelectedId(null);
    (async () => {
      try {
        const all: Listing[] = [];
        let serverTotal = 0;
        // The search handler honors page/per_page (limit is ignored server-side).
        for (let page = 1; page <= Math.ceil(FETCH_CAP / PAGE_SIZE); page++) {
          const res = await gw.search({ ...query, page, per_page: PAGE_SIZE });
          if (cancelled) return;
          const hits = res.items ?? [];
          serverTotal = res.total ?? 0;
          all.push(...hits);
          if (hits.length < PAGE_SIZE || all.length >= FETCH_CAP) break;
          if (serverTotal > 0 && all.length >= serverTotal) break;
        }
        if (cancelled) return;
        setTotal(serverTotal);
        setItems(all.slice(0, FETCH_CAP));
        setPhase("ready");
      } catch {
        if (!cancelled) setPhase("error");
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [query, attempt]);

  // Hits without coordinates (_geo) simply have no pin.
  const markers = useMemo(
    () =>
      items
        .map((hit) => ({ hit, geo: geoFrom(hit) }))
        .filter((m): m is { hit: Listing; geo: GeoPoint } => m.geo !== null),
    [items],
  );
  const selected = items.find((l) => l.id === selectedId) ?? null;

  if (phase === "loading") {
    return (
      <View className="flex-1 items-center justify-center gap-3 bg-surface p-6">
        <ActivityIndicator color="#0c72cb" />
        <Text className="text-sm text-muted">{MAP_LOADING}</Text>
      </View>
    );
  }

  if (phase === "error") {
    return (
      <View className="flex-1 items-center justify-center gap-4 bg-surface p-6">
        <Text className="text-center text-fg">{MAP_ERROR}</Text>
        <Button title={MSG_RETRY} color="#0c72cb" onPress={reload} />
      </View>
    );
  }

  if (markers.length === 0) {
    return (
      <View className="flex-1 items-center justify-center gap-2 bg-surface p-6">
        <Text className="text-center text-fg">{MAP_EMPTY}</Text>
        <Link href="/search" asChild>
          <Text className="mt-1 font-semibold text-accent">{MAP_EMPTY_LIST_CTA}</Text>
        </Link>
      </View>
    );
  }

  // Keep the selected marker rendered last so it sits on top of neighbours.
  const ordered = [...markers].sort((a, b) =>
    (a.hit.id === selectedId ? 1 : 0) - (b.hit.id === selectedId ? 1 : 0));

  return (
    <View className="flex-1 bg-surface">
      <View accessible accessibilityLabel={MAP_ARIA_LABEL} className="flex-1">
        <MapView
          style={{ flex: 1 }}
          initialRegion={regionForPoints(ordered.map((m) => m.geo))}
          onPress={() => setSelectedId(null)}
        >
          {ordered.map(({ hit, geo }) => (
            <Marker
              key={hit.id}
              coordinate={{ latitude: geo.lat, longitude: geo.lon }}
              pinColor={hit.status === "sold" ? PIN_SOLD : hit.id === selectedId ? PIN_SELECTED : PIN_ACTIVE}
              stopPropagation
              onPress={() => setSelectedId(hit.id)}
            />
          ))}
        </MapView>
      </View>
      {total > items.length ? (
        <View pointerEvents="none" className="absolute inset-x-0 top-3 items-center">
          <Text className="rounded-full border border-border bg-surface px-3 py-1 text-xs text-muted">
            {MAP_CAP_NOTE(items.length)}
          </Text>
        </View>
      ) : null}
      {selected ? (
        <View className="absolute inset-x-3 bottom-3">
          <Pressable
            accessibilityRole="button"
            onPress={() => router.push({ pathname: "/listing/[id]", params: { id: selected.id } })}
            className="flex-row items-center gap-3 rounded-lg border border-border bg-surface p-3"
            style={{ shadowColor: "#0f172a", shadowOffset: { width: 0, height: 4 }, shadowOpacity: 0.18, shadowRadius: 10, elevation: 6 }}
          >
            <View className="h-16 w-16 shrink-0 items-center justify-center overflow-hidden rounded-lg bg-fg-soft">
              {selected.image_urls?.[0] ? (
                <Image source={{ uri: selected.image_urls[0] }} className="h-full w-full" resizeMode="cover" />
              ) : null}
            </View>
            <View className="flex-1 gap-0.5">
              <View className="flex-row items-center gap-2">
                <Text className="font-display text-base font-extrabold text-fg" numberOfLines={1}>
                  {price(selected.price_cents, CURRENCY_SYMBOL)}
                </Text>
                {selected.status === "sold" ? (
                  <Text className="rounded-full bg-sun-soft px-2 py-0.5 font-mono text-[10px] font-semibold uppercase tracking-wider text-fg">
                    {SOLD_BADGE}
                  </Text>
                ) : null}
              </View>
              <Text className="text-sm text-fg" numberOfLines={1}>{selected.title}</Text>
              {selected.location_name ? (
                <Text className="text-xs text-muted" numberOfLines={1}>{selected.location_name}</Text>
              ) : null}
              <Text className="text-xs font-semibold text-accent">{MAP_OPEN_LISTING}</Text>
            </View>
          </Pressable>
        </View>
      ) : null}
    </View>
  );
}
