import { GatewayClient } from "@emptio/api";
import Constants from "expo-constants";

/**
 * Device-friendly gateway URL. Android emulators reach the host on 10.0.2.2.
 * Tokens are kept in memory for the scaffold; secure storage is a tracked TODO.
 */
export const gatewayUrl =
  (Constants.expoConfig?.extra as { gatewayUrl?: string } | undefined)?.gatewayUrl ??
  process.env.EXPO_PUBLIC_GATEWAY_URL ??
  "http://localhost:8080";

let accessToken: string | null = null;
let refreshToken: string | null = null;

export const gw = new GatewayClient({
  baseUrl: gatewayUrl,
  accessToken: () => accessToken,
  refresh: async () => {
    if (!refreshToken) return null;
    try {
      const tokens = await new GatewayClient({ baseUrl: gatewayUrl }).refresh(refreshToken);
      accessToken = tokens.access_token;
      refreshToken = tokens.refresh_token;
      return tokens;
    } catch {
      return null;
    }
  },
});

export function setTokens(next: { access_token: string; refresh_token: string }) {
  accessToken = next.access_token;
  refreshToken = next.refresh_token;
}
export function clearTokens() {
  accessToken = null;
  refreshToken = null;
}
export function signedIn() {
  return accessToken !== null;
}
