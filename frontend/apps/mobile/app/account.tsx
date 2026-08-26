import { useEffect, useState } from "react";
import { Button, Text, TextInput, View } from "react-native";
import { clearTokens, gw, setTokens, signedIn } from "@/src/api";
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
    } catch (e) {
      setError(e instanceof Error ? e.message : SIGN_IN_FAILED);
    }
  }

  if (!user) {
    return (
      <View className="flex-1 gap-3 p-6 pt-20">
        <Text className="text-2xl font-extrabold">{WELCOME_BACK_TITLE}</Text>
        <TextInput value={email} onChangeText={setEmail} placeholder={EMAIL_PLACEHOLDER} keyboardType="email-address"
                autoCapitalize="none" className="rounded-xl border border-neutral-200 px-4 py-3" />
        <TextInput secureTextEntry value={password} onChangeText={setPassword} placeholder={PASSWORD_PLACEHOLDER}
                className="rounded-xl border border-neutral-200 px-4 py-3" />
        {error ? <Text className="text-red-600">{error}</Text> : null}
        <Button title={SIGN_IN} onPress={() => void login()} disabled={!email || !password} />
      </View>
    );
  }

  return (
    <View className="flex-1 items-center gap-2 p-10 pt-24">
      <Text className="text-2xl font-extrabold">{user.name ?? user.email}</Text>
      <Text className="font-mono text-xs uppercase text-neutral-500">{ACCOUNT_TYPE_PREFIX}{user.account_type}</Text>
      <Button title={SIGN_OUT} onPress={() => { clearTokens(); setUser(null); }} />
    </View>
  );
}
