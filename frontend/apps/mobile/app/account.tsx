import { useEffect, useState } from "react";
import { Button, Text, TextInput, View } from "react-native";
import { clearTokens, gw, setTokens, signedIn } from "@/src/api";
import { configurePushPresentation, registerForPush, unregisterPush } from "@/lib/push";
import type { AuthUser } from "@emptio/api";
import {
  ACCOUNT_TYPE_PREFIX, EMAIL_PLACEHOLDER, PASSWORD_PLACEHOLDER, SIGN_IN,
  SIGN_IN_FAILED, SIGN_OUT, WELCOME_BACK_TITLE,
} from "@emptio/i18n";

export default function Account() {
  const [user, setUser] = useState<AuthUser | null>(null);
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string>();

  useEffect(() => {
    if (signedIn()) gw.me().then(setUser).catch(() => clearTokens());
  }, []);

  async function login() {
    try {
      const res = await gw.login(email.trim(), password);
      setTokens(res.tokens);
      setUser(res.user);
      setError(undefined);
      // Push is a CHANNEL, not a feature of one screen: the token is registered
      // the moment there is an account to attach it to, and forgotten on
      // sign-out (while the session is still valid, or the DELETE would 401 and
      // the phone would keep buzzing for whoever left). A refused permission,
      // a simulator or an Expo project without an id all end in "no push on
      // this device" — never in an error here.
      await configurePushPresentation();
      void registerForPush();
    } catch (e) {
      setError(e instanceof Error ? e.message : SIGN_IN_FAILED);
    }
  }

  if (!user) {
    return (
      <View className="flex-1 gap-3 p-6 pt-20">
        <Text className="font-display text-2xl font-extrabold text-fg">{WELCOME_BACK_TITLE}</Text>
        <TextInput value={email} onChangeText={setEmail} placeholder={EMAIL_PLACEHOLDER} placeholderTextColor="#5c646f"
                keyboardType="email-address" autoCapitalize="none"
                className="rounded-lg border border-border bg-surface px-4 py-3 text-fg" />
        <TextInput secureTextEntry value={password} onChangeText={setPassword} placeholder={PASSWORD_PLACEHOLDER}
                placeholderTextColor="#5c646f"
                className="rounded-lg border border-border bg-surface px-4 py-3 text-fg" />
        {error ? <Text className="text-danger">{error}</Text> : null}
        <Button title={SIGN_IN} color="#0c72cb" onPress={() => void login()} disabled={!email || !password} />
      </View>
    );
  }

  return (
    <View className="flex-1 items-center gap-2 p-10 pt-24">
      <Text className="font-display text-2xl font-extrabold text-fg">{user.name ?? user.email}</Text>
      <Text className="font-mono text-xs uppercase text-muted">{ACCOUNT_TYPE_PREFIX}{user.account_type}</Text>
      <Button title={SIGN_OUT} color="#be2323" onPress={() => {
        // Forget the device BEFORE the tokens are dropped: the request needs the
        // session it is about to end.
        void unregisterPush().finally(() => { clearTokens(); setUser(null); });
      }} />
    </View>
  );
}
