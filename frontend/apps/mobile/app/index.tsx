import { useEffect, useState } from "react";
import { ActivityIndicator, FlatList, Pressable, RefreshControl, Text, View } from "react-native";
import { Link } from "expo-router";
import { price, type Listing } from "@emptio/api";
import { gw } from "@/src/api";
import { CURRENCY_SYMBOL, PHOTO_PLACEHOLDER, POOL_LABEL, RECOMMENDED_HEADING } from "@emptio/i18n";

/** Recommended-only two-column feed (mobile-app.html frame A). */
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

  if (busy) return <ActivityIndicator className="mt-10" color="#0c72cb" />;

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
          <Text className="font-display text-3xl font-extrabold text-fg">{RECOMMENDED_HEADING}</Text>
          <Text className="mt-1 font-mono text-xs uppercase text-muted">{POOL_LABEL}{pool}</Text>
        </View>
      }
      renderItem={({ item }) => (
        <Link href={{ pathname: "/listing/[id]", params: { id: item.id } }} asChild>
          <Pressable className="mb-3 flex-[1] overflow-hidden rounded-lg border border-border bg-surface active:opacity-70">
            <View className="aspect-[4/3] items-center justify-center bg-fg-soft">
              <Text className="text-xs uppercase tracking-widest text-muted">{PHOTO_PLACEHOLDER}</Text>
            </View>
            <View className="gap-0.5 p-3">
              <Text className="font-display text-lg font-extrabold text-fg">{price(item.price_cents, CURRENCY_SYMBOL)}</Text>
              <Text numberOfLines={2} className="text-fg">{item.title}</Text>
              <Text className="mt-1 text-xs text-muted">{item.location_name ?? item.category_name}</Text>
            </View>
          </Pressable>
        </Link>
      )}
    />
  );
}
