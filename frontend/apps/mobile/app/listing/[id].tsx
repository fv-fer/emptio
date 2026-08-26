import { useEffect, useState } from "react";
import { ActivityIndicator, Image, ScrollView, Text, View } from "react-native";
import { useLocalSearchParams } from "expo-router";
import { price } from "@emptio/api";
import { gw } from "@/src/api";
import { CURRENCY_SYMBOL, SAMPLE_PHOTO } from "@emptio/i18n";

export default function ListingDetail() {
  const { id } = useLocalSearchParams<{ id: string }>();
  const [listing, setListing] = useState<Awaited<ReturnType<typeof gw.listing>> | null>(null);

  useEffect(() => {
    if (!id) return;
    gw.listing(id).then(setListing).catch(() => setListing(null));
  }, [id]);

  if (!listing) return <ActivityIndicator className="mt-10" color="#0c72cb" />;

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
        <Text className="text-sm text-muted">{listing.category_name} · {listing.location_name}</Text>
      </View>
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
