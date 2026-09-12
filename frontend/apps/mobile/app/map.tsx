import { useCallback, useEffect, useMemo, useRef, useState, type ComponentProps } from "react";
import { ActivityIndicator, Button, Text, View } from "react-native";
import {
  Camera, CircleLayer, ShapeSource, SymbolLayer, type CameraRef, type OnPressEvent,
  type ShapeSourceRef,
} from "@maplibre/maplibre-react-native";
import { Link, router, useLocalSearchParams } from "expo-router";
import type { Listing, SearchQuery } from "@emptio/api";
import { gw } from "@/src/api";
import { geoFrom, MAP_COLORS, type GeoPoint } from "@emptio/geo";
import {
  fitPointsStop, MAP_CLUSTER_RADIUS, MAP_CLUSTER_MAX_ZOOM, MAP_CLUSTER_RADIUS_STOPS,
  MAP_CLUSTER_TEXT_SIZE, MAP_TEXT_FONT_BOLD, MapAttribution, MapCanvas, PIN_ICON,
} from "@/lib/map";
import {
  MAP_ARIA_LABEL, MAP_CAP_NOTE, MAP_EMPTY, MAP_EMPTY_LIST_CTA,
  MAP_ERROR, MAP_LOADING, MSG_RETRY,
} from "@emptio/i18n";

/** v1 fetch cap: the map paginates over all matches (per_page=100) up to this
 *  many items; clustering keeps the pins readable past that. */
const PAGE_SIZE = 100;
const FETCH_CAP = 300;

/** Cluster circle radius grows with the count inside (same stops as web). */
const CLUSTER_RADIUS = MAP_CLUSTER_RADIUS_STOPS;

/** A GeoJSON collection shaped for `<ShapeSource shape>` (structural — avoids
 *  depending on @types/geojson in app code). */
type SourceShape = NonNullable<ComponentProps<typeof ShapeSource>["shape"]>;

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

/** Full-screen /map route: fetch ALL matches for the current filter URL and
 *  plot a clustered pin per hit that carries coordinates. A pin taps straight
 *  through to its listing; a cluster taps to zoom in.
 *  Params come from /search's "Karta" swap (q) and the listing detail's
 *  "Pretraži u ovom području" (category_id + lat/lon/radius_km).
 *
 *  Rendering is the web's `/map` verbatim — same self-hosted style (Martin,
 *  via lib/map), same cluster stops, same pin — so the two surfaces cannot
 *  drift; only the reachability differs: with no hover on a touch screen, the
 *  tap that opens the card in a browser opens the listing here. */
export default function MapScreen() {
  const params = useLocalSearchParams<Record<string, string | string[]>>();
  const query = useMemo(() => toSearchQuery(params), [params]);
  const [items, setItems] = useState<Listing[]>([]);
  const [total, setTotal] = useState(0);
  const [phase, setPhase] = useState<"loading" | "error" | "ready">("loading");
  const [attempt, setAttempt] = useState(0);
  const cameraRef = useRef<CameraRef>(null);
  const listingsRef = useRef<ShapeSourceRef>(null);

  const reload = useCallback(() => setAttempt((a) => a + 1), []);

  useEffect(() => {
    let cancelled = false;
    setPhase("loading");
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
  /** The clustered source: every pin, tagged with its listing id so the tap
   *  handler knows which listing was hit. */
  const pinsShape = useMemo<SourceShape>(
    () => ({
      type: "FeatureCollection",
      features: markers.map(({ hit, geo }) => ({
        type: "Feature" as const,
        properties: { id: hit.id },
        geometry: { type: "Point" as const, coordinates: [geo.lon, geo.lat] },
      })),
    }),
    [markers],
  );

  /** Frame the result set; re-applied whenever it changes. */
  const cameraStop = useMemo(() => fitPointsStop(markers.map((m) => m.geo)), [markers]);

  /** Pin tap → open that listing; cluster tap → zoom until it expands. */
  const onPinsPress = useCallback((event: OnPressEvent) => {
    const feature = event.features[0];
    const id = feature?.properties?.id;
    if (feature?.properties?.point_count != null) {
      const { latitude, longitude } = event.coordinates;
      void listingsRef.current?.getClusterExpansionZoom(feature).then((zoomLevel) => {
        cameraRef.current?.setCamera({
          centerCoordinate: [longitude, latitude],
          zoomLevel,
          animationDuration: 300,
          animationMode: "easeTo",
        });
      });
      return;
    }
    if (typeof id === "string") router.push({ pathname: "/listing/[id]", params: { id } });
  }, []);

  if (phase === "loading") {
    return (
      <View className="flex-1 items-center justify-center gap-3 bg-surface p-6">
        <ActivityIndicator color={MAP_COLORS.accent} />
        <Text className="text-sm text-muted">{MAP_LOADING}</Text>
      </View>
    );
  }

  if (phase === "error") {
    return (
      <View className="flex-1 items-center justify-center gap-4 bg-surface p-6">
        <Text className="text-center text-fg">{MAP_ERROR}</Text>
        <Button title={MSG_RETRY} color={MAP_COLORS.accent} onPress={reload} />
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

  return (
    <View className="flex-1 bg-surface">
      <View accessible accessibilityLabel={MAP_ARIA_LABEL} className="flex-1">
        <MapCanvas style={{ flex: 1 }}>
          <Camera ref={cameraRef} {...cameraStop} />
          <ShapeSource
            id="listings"
            ref={listingsRef}
            shape={pinsShape}
            cluster
            clusterRadius={MAP_CLUSTER_RADIUS}
            clusterMaxZoomLevel={MAP_CLUSTER_MAX_ZOOM}
            onPress={onPinsPress}
          >
            <CircleLayer
              id="clusters"
              filter={["has", "point_count"]}
              style={{
                circleColor: MAP_COLORS.accent,
                circleRadius: CLUSTER_RADIUS,
                circleStrokeColor: MAP_COLORS.surface,
                circleStrokeWidth: 2.5,
              }}
            />
            <SymbolLayer
              id="cluster-count"
              filter={["has", "point_count"]}
              style={{
                textField: ["get", "point_count"],
                textFont: MAP_TEXT_FONT_BOLD,
                textSize: MAP_CLUSTER_TEXT_SIZE,
                textAllowOverlap: true,
                textColor: MAP_COLORS.surface,
              }}
            />
            <SymbolLayer
              id="pin-points"
              filter={["!", ["has", "point_count"]]}
              style={{
                // Every listing draws the same gold pin (see `@emptio/geo`):
                // status and pin precision are the listing's business, not the
                // marker's.
                iconImage: PIN_ICON,
                iconSize: 1,
                iconAnchor: "bottom",
                iconAllowOverlap: false,
              }}
            />
          </ShapeSource>
        </MapCanvas>
        <MapAttribution />
      </View>
      {total > items.length ? (
        <View pointerEvents="none" className="absolute inset-x-0 top-3 items-center">
          <Text className="rounded-full border border-border bg-surface px-3 py-1 text-xs text-muted">
            {MAP_CAP_NOTE(items.length)}
          </Text>
        </View>
      ) : null}
    </View>
  );
}
