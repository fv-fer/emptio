import { useEffect, useState } from "react";
import { FlatList, Text } from "react-native";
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
      ListEmptyComponent={<Text className="pt-10 text-center text-neutral-400">{NO_CONVERSATIONS_YET}</Text>}
      renderItem={({ item }) => (
        <Text className="border-b border-neutral-100 py-3">
          {LISTING_CHAT} · <Text className="font-mono text-xs text-neutral-400">{item.id.slice(0, 8)}</Text>
        </Text>
      )}
    />
  );
}
