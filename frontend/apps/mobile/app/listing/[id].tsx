import { useEffect, useState } from "react";
import { ActivityIndicator, Image, Pressable, ScrollView, Text, View } from "react-native";
import MapView, { Circle, Marker } from "react-native-maps";
import { router, useLocalSearchParams } from "expo-router";
import { price } from "@emptio/api";
import { gw } from "@/src/api";
import { boundsFor, geoFrom, radiusKmFor } from "@emptio/geo";
import {
  CURRENCY_SYMBOL, MAP_AREA_CAPTION, MAP_AREA_CAPTION_WITH_STREET, MAP_DETAIL_ARIA,
  MAP_SEARCH_IN_AREA, SAMPLE_PHOTO,
} from "@emptio/i18n";

/** Initial viewport for the detail map: fit the approximate-area circle with a
 *  little padding; fall back to ~0.05° when the radius is null (country-level
 *  listings get a pin-only view). Deliberately approximate. */
function regionForListing(lat: number, lon: number, radiusKm: number | null) {
  const bounds = boundsFor(lat, lon, radiusKm);
  return {
    latitude: lat,
    longitude: lon,
    latitudeDelta: bounds ? (bounds.north - bounds.south) * 1.15 : 0.05,
    longitudeDelta: bounds ? (bounds.east - bounds.west) * 1.15 : 0.05,
  };
}

export default function ListingDetail() {
  const { id } = useLocalSearchParams<{ id: string }>();
  const [listing, setListing] = useState<Awaited<ReturnType<typeof gw.listing>> | null>(null);

  useEffect(() => {
    if (!id) return;
    gw.listing(id).then(setListing).catch(() => setListing(null));
  }, [id]);

  if (!listing) return <ActivityIndicator className="mt-10" color="#0c72cb" />;

  // The pin sits on the location row's centroid; radiusKm scales the
  // approximate-area circle (null = whole country → no circle).
  const coords = geoFrom(listing);
  const radiusKm = radiusKmFor(listing.location_type, listing.location_id);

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
      {coords ? (
        <View className="gap-2">
          {/* react-native-maps works in Expo Go out of the box (bundled keys);
              a standalone Android build needs a Google Maps API key (app.json). */}
          <View accessible accessibilityLabel={MAP_DETAIL_ARIA} className="overflow-hidden rounded-lg border border-border">
            <MapView
              style={{ height: 224 }}
              initialRegion={regionForListing(coords.lat, coords.lon, radiusKm)}
            >
              <Marker coordinate={{ latitude: coords.lat, longitude: coords.lon }} pinColor="#0058b6" />
              {radiusKm != null ? (
                <Circle
                  center={{ latitude: coords.lat, longitude: coords.lon }}
                  radius={radiusKm * 1000}
                  fillColor="rgba(12,114,203,0.12)"
                  strokeColor="#0c72cb"
                  strokeWidth={2}
                />
              ) : null}
            </MapView>
          </View>
          {listing.location_name ? (
            <Text className="text-xs text-muted">
              {listing.street
                ? MAP_AREA_CAPTION_WITH_STREET(listing.street, listing.location_name)
                : MAP_AREA_CAPTION(listing.location_name)}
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
      ) : null}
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
