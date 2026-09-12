import { useState } from "react";
import { FlatList, Pressable, TextInput, View, Text } from "react-native";
import { Link } from "expo-router";
import { price, type Listing } from "@emptio/api";
import { gw } from "@/src/api";
import { CURRENCY_SYMBOL, MAP_VIEW, SEARCH_EMPTY_HINT, SEARCH_PLACEHOLDER } from "@emptio/i18n";

export default function Search() {
  const [q, setQ] = useState("");
  const [items, setItems] = useState<Listing[]>([]);

  async function run(query: string) {
    setQ(query);
    if (query.trim().length < 2) return setItems([]);
    try {
      const page = await gw.search({ q: query, limit: 24 });
      setItems(page.items ?? []);
    } catch {
      setItems([]);
    }
  }

  return (
    <FlatList
      data={items}
      keyExtractor={(l) => l.id}
      keyboardShouldPersistTaps="handled"
      contentContainerStyle={{ padding: 16 }}
      ListHeaderComponent={
        <View className="gap-2">
          <TextInput
            value={q}
            onChangeText={(t) => void run(t)}
            placeholder={SEARCH_PLACEHOLDER}
            placeholderTextColor="#5c646f"
            className="rounded-full border border-border bg-surface px-5 py-3 text-base text-fg"
          />
          {q.trim().length >= 2 ? (
            <Link href={{ pathname: "/map", params: { q } }} asChild>
              <Pressable className="self-start rounded-full border border-accent px-4 py-1.5">
                <Text className="text-sm font-semibold text-accent">{MAP_VIEW}</Text>
              </Pressable>
            </Link>
          ) : null}
        </View>
      }
      ListEmptyComponent={
        <Text className="pt-10 text-center text-muted">{SEARCH_EMPTY_HINT}</Text>
      }
      renderItem={({ item }) => (
        <Link href={{ pathname: "/listing/[id]", params: { id: item.id } }} asChild>
          <View className="border-b border-border py-3">
            <Text className="font-display text-lg font-extrabold text-fg">{price(item.price_cents, CURRENCY_SYMBOL)}</Text>
            <Text className="text-fg">{item.title}</Text>
            <Text className="mt-0.5 text-xs text-muted">{item.location_name ?? item.category_name}</Text>
          </View>
        </Link>
      )}
      ItemSeparatorComponent={() => <View />}
    />
  );
}
