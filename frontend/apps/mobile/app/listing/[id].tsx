import { useEffect, useState } from "react";
import { ActivityIndicator, Image, Pressable, ScrollView, Text, View } from "react-native";
import {
  Camera, FillLayer, LineLayer, ShapeSource, SymbolLayer, type Expression,
} from "@maplibre/maplibre-react-native";
import { router, useLocalSearchParams } from "expo-router";
import { price } from "@emptio/api";
import { gw } from "@/src/api";
import {
  boundsFor, geoFrom, locationMapFeatures, radiusKmFor, type MapFeatureCollection,
} from "@emptio/geo";
import {
  MAP_AREA_RING, MAP_DETAIL_FIT_PADDING, MAP_DETAIL_HEIGHT, MapAttribution, MapCanvas,
  fitBoundsStop, fitPointsStop, MAP_PIN_IMAGES, PIN_ICON,
} from "@/lib/map";
import {
  CURRENCY_SYMBOL, MAP_APPROX_NOTE, MAP_DETAIL_ARIA, MAP_LOCATION_UNAVAILABLE,
  MAP_PIN_EXACT_NOTE, MAP_PIN_STREET_NOTE, MAP_SEARCH_IN_AREA, SAMPLE_PHOTO,
} from "@emptio/i18n";

/** The ring and the pin travel in one source, told apart by their `kind`
 *  property — same two filters the web layers use. */
const AREA_FILTER: Expression = ["==", ["get", "kind"], "area"];
const PIN_FILTER: Expression = ["==", ["get", "kind"], "pin"];

export default function ListingDetail() {
  const { id } = useLocalSearchParams<{ id: string }>();
  const [listing, setListing] = useState<Awaited<ReturnType<typeof gw.listing>> | null>(null);

  useEffect(() => {
    if (!id) return;
    gw.listing(id).then(setListing).catch(() => setListing(null));
  }, [id]);

  if (!listing) return <ActivityIndicator className="mt-10" color="#0c72cb" />;

  // The pin sits on the resolved listing point; radiusKm scales the
  // approximate-area ring (null = whole country → nothing to frame, so the
  // card falls back to the static placeholder, exactly like the web).
  const coords = geoFrom(listing);
  const radiusKm = radiusKmFor(listing.location_type, listing.location_id);
  const bounds = coords ? boundsFor(coords.lat, coords.lon, radiusKm) : null;
  // A point the seller placed (or that resolved to a street) is exact: a
  // neighbourhood-sized ring around it would misrepresent what the pin claims,
  // so the card draws the pin alone and frames it tightly — the same rule the
  // web's detail map follows (docs/plans/listing-pins.md).
  const exact = listing.pin_source === "seller" || listing.pin_source === "street";
  const note = exact
    ? (listing.pin_source === "street" ? MAP_PIN_STREET_NOTE : MAP_PIN_EXACT_NOTE)
    : MAP_APPROX_NOTE;
  const area: MapFeatureCollection | null = coords
    ? locationMapFeatures(coords.lat, coords.lon, exact ? null : radiusKm)
    : null;
  const cameraStop = coords && (exact || !bounds)
    ? fitPointsStop([coords])
    : bounds
      ? fitBoundsStop(bounds, MAP_DETAIL_FIT_PADDING)
      : null;

  return (
    <ScrollView className="flex-1 bg-surface" contentContainerClassName="p-4 gap-4">
      <View className="aspect-video items-center justify-center overflow-hidden rounded-lg bg-fg-soft">
        {listing.image_urls?.[0] ? (
          <Image source={{ uri: listing.image_urls[0] }} className="h-full w-full" resizeMode="cover" />
        ) : (
          <Text className="text-xs uppercase tracking-widest text-muted">{SAMPLE_PHOTO}</Text>
        )}
      </View>
      <View className="gap-1">
        <Text className="font-display text-3xl font-extrabold text-fg">{price(listing.price_cents, CURRENCY_SYMBOL)}</Text>
        <Text className="text-xl font-bold text-fg">{listing.title}</Text>
        <Text className="text-sm text-muted">
          {listing.category_name}
          {listing.location_name ? ` · ${listing.location_name}` : ""}
        </Text>
        {listing.street ? (
          <Text className="text-sm text-muted">
            {listing.street}
            {listing.location_name ? ` · ${listing.location_name}` : ""}
          </Text>
        ) : null}
      </View>
      {area && coords && cameraStop ? (
        <View className="gap-2">
          {/* MapLibre React Native renders the same self-hosted style as the
              web (lib/map/config.ts resolves Martin for this device), so the
              card is the browser's: the resolved point plus a translucent ring
              sized by location type — no ring when the seller placed the point
              themselves. */}
          <View accessible accessibilityLabel={MAP_DETAIL_ARIA} className="overflow-hidden rounded-lg border border-border">
            <MapCanvas style={{ height: MAP_DETAIL_HEIGHT }}>
              <Camera {...cameraStop} />
              <ShapeSource id="listing" shape={area}>
                {!exact && (
                  <>
                    <FillLayer
                      id="area-fill"
                      filter={AREA_FILTER}
                      style={{ fillColor: MAP_AREA_RING.color, fillOpacity: MAP_AREA_RING.fillOpacity }}
                    />
                    <LineLayer
                      id="area-line"
                      filter={AREA_FILTER}
                      style={{
                        lineColor: MAP_AREA_RING.color,
                        lineWidth: MAP_AREA_RING.lineWidth,
                        lineOpacity: MAP_AREA_RING.lineOpacity,
                      }}
                    />
                  </>
                )}
                <SymbolLayer
                  id="listing-pin"
                  filter={PIN_FILTER}
                  style={{
                    iconImage: PIN_ICON,
                    iconSize: 1,
                    iconAnchor: "bottom",
                    iconAllowOverlap: true,
                  }}
                />
              </ShapeSource>
            </MapCanvas>
            <MapAttribution className="bottom-1 right-2" />
          </View>
          {listing.location_name ? (
            <Text className="text-xs text-muted">
              {listing.street
                ? `${listing.street} · ${listing.location_name} (${note})`
                : `${listing.location_name} (${note})`}
            </Text>
          ) : null}
          <Pressable
            className="self-start py-1"
            accessibilityRole="button"
            onPress={() =>
              router.push({
                pathname: "/map",
                params: {
                  category_id: listing.category_id,
                  lat: String(coords.lat),
                  lon: String(coords.lon),
                  ...(radiusKm != null ? { radius_km: String(radiusKm) } : {}),
                },
              })
            }
          >
            <Text className="font-semibold text-accent">{MAP_SEARCH_IN_AREA}</Text>
          </Pressable>
        </View>
      ) : (
        /* Country-level listing (no sensible radius) or a location row
           without coordinates: the web shows a static card instead of a map,
           and so does this screen — a pin on the country centroid would
           suggest a precision the listing does not have. */
        <View className="flex-row items-center gap-3 rounded-lg border border-border p-3">
          <Image source={MAP_PIN_IMAGES.pin} style={{ width: 22, height: 24 }} />
          <View className="flex-1 gap-0.5">
            {listing.street ? <Text className="font-semibold text-fg">{listing.street}</Text> : null}
            {listing.location_name ? <Text className="text-sm text-muted">{listing.location_name}</Text> : null}
            <Text className="text-xs text-muted">{MAP_LOCATION_UNAVAILABLE}</Text>
          </View>
        </View>
      )}
      {listing.description ? <Text className="text-fg">{listing.description}</Text> : null}
      {listing.attributes && Object.keys(listing.attributes).length > 0 ? (
        <View className="rounded-lg border border-border">
          {Object.entries(listing.attributes).map(([k, v]) => (
            <View key={k} className="flex-row justify-between border-b border-border px-4 py-2.5 last:border-b-0">
              <Text className="text-muted">{k.replace(/_/g, " ")}</Text>
              <Text className="font-medium text-fg">{String(v)}</Text>
            </View>
          ))}
        </View>
      ) : null}
    </ScrollView>
  );
}
