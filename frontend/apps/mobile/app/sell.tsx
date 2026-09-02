import { useEffect, useState } from "react";
import { Alert, Button, ScrollView, Text, TextInput, View } from "react-native";
import { gw } from "@/src/api";
import type { Category } from "@emptio/api";
import {
  AD_PUBLISHED_ALERT, MEDIA_PIPELINE_NOTE, PUBLISH_AD_BUTTON, PUBLISH_FAILED_ALERT,
  PRICE_IN_EUR_PLACEHOLDER, POST_AN_AD_TITLE, UNKNOWN_ERROR_FALLBACK,
  WHAT_ARE_YOU_SELLING_PLACEHOLDER,
} from "@emptio/i18n";

/** Scaffold of the sell flow — photo picker integration is a tracked TODO (plan §13). */
export default function Sell() {
  const [cats, setCats] = useState<Category[]>([]);
  const [categoryId, setCategoryId] = useState<string>();
  const [title, setTitle] = useState("");
  const [priceDollars, setPriceDollars] = useState("");

  useEffect(() => {
    gw.categories().then(setCats).catch(() => setCats([]));
  }, []);

  async function publish() {
    try {
      const created = await gw.createListing({
        title,
        price_cents: Math.round(Number(priceDollars) * 100),
        category_id: categoryId,
      });
      Alert.alert(AD_PUBLISHED_ALERT, created.id);
    } catch (e) {
      Alert.alert(PUBLISH_FAILED_ALERT, e instanceof Error ? e.message : UNKNOWN_ERROR_FALLBACK);
    }
  }

  return (
    <ScrollView contentContainerClassName="gap-4 p-4">
      <Text className="font-display text-2xl font-extrabold text-fg">{POST_AN_AD_TITLE}</Text>
      <TextInput value={title} onChangeText={setTitle} placeholder={WHAT_ARE_YOU_SELLING_PLACEHOLDER}
                 placeholderTextColor="#5c646f"
                 className="rounded-lg border border-border bg-surface px-4 py-3 text-fg" />
      <View className="flex-row flex-wrap gap-2">
        {cats.map((c) => (
          <Text key={c.id} onPress={() => setCategoryId(c.id)}
                className={"rounded-full border px-3 py-1.5 text-sm " + (categoryId === c.id ? "border-sun-deep bg-sun-soft text-fg" : "border-border text-muted")}>
            {c.name}
          </Text>
        ))}
      </View>
      <TextInput value={priceDollars} onChangeText={setPriceDollars} placeholder={PRICE_IN_EUR_PLACEHOLDER}
                 placeholderTextColor="#5c646f" keyboardType="decimal-pad"
                 className="rounded-lg border border-border bg-surface px-4 py-3 text-fg" />
      <Button title={PUBLISH_AD_BUTTON} color="#0c72cb" disabled={!title || !categoryId || !priceDollars} onPress={() => void publish()} />
      <Text className="text-xs text-muted">
        {MEDIA_PIPELINE_NOTE}
      </Text>
    </ScrollView>
  );
}
