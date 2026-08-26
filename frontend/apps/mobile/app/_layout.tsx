import "../global.css";
import { Tabs } from "expo-router";
import { StatusBar } from "expo-status-bar";
import { useFonts, BricolageGrotesque_800ExtraBold, BricolageGrotesque_700Bold } from "@expo-google-fonts/bricolage-grotesque";
import { TAB_ACCOUNT, TAB_CHATS, TAB_HOME, TAB_SEARCH, TAB_SELL } from "@emptio/i18n";

export default function Layout() {
  const [fontsLoaded] = useFonts({ BricolageGrotesque_800ExtraBold, BricolageGrotesque_700Bold });
  if (!fontsLoaded) return null;

  return (
    <>
      <StatusBar style="dark" />
      <Tabs
        screenOptions={{
          headerTitleStyle: { fontFamily: "BricolageGrotesque_800ExtraBold", fontWeight: "800" },
          tabBarActiveTintColor: "#0058b6",
        }}
      >
        <Tabs.Screen name="index" options={{ title: TAB_HOME }} />
        <Tabs.Screen name="search" options={{ title: TAB_SEARCH }} />
        <Tabs.Screen name="sell" options={{ title: TAB_SELL }} />
        <Tabs.Screen name="chats" options={{ title: TAB_CHATS }} />
        <Tabs.Screen name="account" options={{ title: TAB_ACCOUNT }} />
      </Tabs>
    </>
  );
}
