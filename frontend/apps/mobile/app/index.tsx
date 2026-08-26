import { useEffect, useState } from "react";
import { ActivityIndicator, FlatList, Pressable, RefreshControl, Text, View } from "react-native";
import { Link } from "expo-router";
import { price, type Listing } from "@emptio/api";
import { gw } from "@/src/api";
import { CURRENCY_SYMBOL, PHOTO_PLACEHOLDER, POOL_LABEL, RECOMMENDED_HEADING } from "@emptio/i18n";

export default function Feed() {
  const [items, setItems] = useState<Listing[]>([]);
  const [busy, setBusy] = useState(true);
  const [pool, setPool] = useState("");

  async function load() {
    setBusy(true);
    try {
      const page = await gw.recommendations({ limit: 20 });
      setItems(page.items ?? []);
      setPool(page.pool ?? "");
    } catch {
      setItems([]);
    } finally {
      setBusy(false);
    }
  }
  useEffect(() => { void load(); }, []);

  if (busy) return <ActivityIndicator className="mt-10" />;

  return (
    <FlatList
      data={items}
      keyExtractor={(l) => l.id}
      numColumns={2}
      columnWrapperStyle={{ gap: 12, paddingHorizontal: 16 }}
      contentContainerStyle={{ paddingVertical: 16 }}
      refreshControl={<RefreshControl refreshing={busy} onRefresh={load} />}
      ListHeaderComponent={
        <View className="px-4 pb-4">
          <Text className="text-3xl font-extrabold">{RECOMMENDED_HEADING}</Text>
          <Text className="mt-1 font-mono text-xs uppercase text-neutral-500">{POOL_LABEL}{pool}</Text>
        </View>
      }
      renderItem={({ item }) => (
        <Link href={{ pathname: "/listing/[id]", params: { id: item.id } }} asChild>
          <Pressable className="mb-3 flex-[1] overflow-hidden rounded-xl border border-neutral-200 bg-white active:opacity-70">
            <View className="aspect-[4/3] items-center justify-center bg-neutral-100">
              <Text className="text-xs uppercase tracking-widest text-neutral-400">{PHOTO_PLACEHOLDER}</Text>
            </View>
            <View className="gap-0.5 p-3">
              <Text className="text-lg font-extrabold">{price(item.price_cents, CURRENCY_SYMBOL)}</Text>
              <Text numberOfLines={2}>{item.title}</Text>
              <Text className="mt-1 text-xs text-neutral-500">{item.location_name ?? item.category_name}</Text>
            </View>
          </Pressable>
        </Link>
      )}
    />
  );
}
