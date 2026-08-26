import { useEffect, useState } from "react";
import { ActivityIndicator, ScrollView, Text, View } from "react-native";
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

  if (!listing) return <ActivityIndicator className="mt-10" />;

  return (
    <ScrollView className="flex-1 bg-white" contentContainerClassName="p-4 gap-4">
      <View className="aspect-video items-center justify-center rounded-xl bg-neutral-100">
        <Text className="text-xs uppercase tracking-widest text-neutral-400">{SAMPLE_PHOTO}</Text>
      </View>
      <View className="gap-1">
        <Text className="text-3xl font-extrabold">{price(listing.price_cents, CURRENCY_SYMBOL)}</Text>
        <Text className="text-xl font-bold">{listing.title}</Text>
        <Text className="text-sm text-neutral-500">{listing.category_name} · {listing.location_name}</Text>
      </View>
      {listing.description ? <Text>{listing.description}</Text> : null}
      {listing.attributes && Object.keys(listing.attributes).length > 0 ? (
        <View className="rounded-xl border border-neutral-200">
          {Object.entries(listing.attributes).map(([k, v]) => (
            <View key={k} className="flex-row justify-between border-b border-neutral-200 px-4 py-2.5 last:border-b-0">
              <Text className="text-neutral-500">{k.replace(/_/g, " ")}</Text>
              <Text className="font-medium">{String(v)}</Text>
            </View>
          ))}
        </View>
      ) : null}
    </ScrollView>
  );
}
