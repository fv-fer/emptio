import { useEffect, useState } from "react";
import { FlatList, Text, View } from "react-native";
import type { Conversation } from "@emptio/api";
import { gw } from "@/src/api";
import { LISTING_CHAT, NO_CONVERSATIONS_YET } from "@emptio/i18n";

export default function Chats() {
  const [convs, setConvs] = useState<Conversation[]>([]);
  useEffect(() => { gw.conversations().then(setConvs).catch(() => setConvs([])); }, []);

  return (
    <FlatList
      data={convs}
      keyExtractor={(c) => c.id}
      contentContainerStyle={{ padding: 16 }}
      ListEmptyComponent={<Text className="pt-10 text-center text-muted">{NO_CONVERSATIONS_YET}</Text>}
      renderItem={({ item }) => (
        <View className="border-b border-border py-3">
          <Text className="text-fg">{LISTING_CHAT}</Text>
          <Text className="font-mono text-xs text-muted">{item.id.slice(0, 8)}</Text>
        </View>
      )}
    />
  );
}
