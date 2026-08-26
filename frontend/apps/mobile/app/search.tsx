import { useState } from "react";
import { FlatList, TextInput, View, Text } from "react-native";
import { Link } from "expo-router";
import { price, type Listing } from "@emptio/api";
import { gw } from "@/src/api";
import { CURRENCY_SYMBOL, SEARCH_EMPTY_HINT, SEARCH_PLACEHOLDER } from "@emptio/i18n";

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
        <TextInput
          value={q}
          onChangeText={(t) => void run(t)}
          placeholder={SEARCH_PLACEHOLDER}
          className="rounded-full border border-neutral-200 px-5 py-3 text-base"
        />
      }
      ListEmptyComponent={
        <Text className="pt-10 text-center text-neutral-400">{SEARCH_EMPTY_HINT}</Text>
      }
      renderItem={({ item }) => (
        <Link href={{ pathname: "/listing/[id]", params: { id: item.id } }} asChild>
          <Text className="border-b border-neutral-100 py-3">{price(item.price_cents, CURRENCY_SYMBOL)} · {item.title}</Text>
        </Link>
      )}
      ItemSeparatorComponent={() => <View />}
    />
  );
}
