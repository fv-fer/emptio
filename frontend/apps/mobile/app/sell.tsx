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
      <Text className="text-2xl font-extrabold">{POST_AN_AD_TITLE}</Text>
      <TextInput value={title} onChangeText={setTitle} placeholder={WHAT_ARE_YOU_SELLING_PLACEHOLDER}
                 className="rounded-xl border border-neutral-200 px-4 py-3" />
      <View className="flex-row flex-wrap gap-2">
        {cats.map((c) => (
          <Text key={c.id} onPress={() => setCategoryId(c.id)}
                className={"rounded-full border px-3 py-1.5 text-sm " + (categoryId === c.id ? "border-accent-strong bg-accent/10" : "border-neutral-200")}>
            {c.name}
          </Text>
        ))}
      </View>
      <TextInput value={priceDollars} onChangeText={setPriceDollars} placeholder={PRICE_IN_EUR_PLACEHOLDER}
                 keyboardType="decimal-pad" className="rounded-xl border border-neutral-200 px-4 py-3" />
      <Button title={PUBLISH_AD_BUTTON} disabled={!title || !categoryId || !priceDollars} onPress={() => void publish()} />
      <Text className="text-xs text-neutral-400">
        {MEDIA_PIPELINE_NOTE}
      </Text>
    </ScrollView>
  );
}
