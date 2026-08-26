import { GatewayClient } from "@emptio/api";

/** Server-side client (server components / route handlers). */
export function gw(): GatewayClient {
  return new GatewayClient({ baseUrl: process.env.GATEWAY_URL ?? "http://localhost:8080" });
}

/** Browser client — reads the session token the auth page stores. */
export function gwClient(): GatewayClient {
  return new GatewayClient({
    baseUrl: process.env.NEXT_PUBLIC_GATEWAY_URL ?? "http://localhost:8080",
    accessToken: () => window.localStorage.getItem("emptio.access"),
    refresh: async () => {
      const rt = window.localStorage.getItem("emptio.refresh");
      if (!rt) return null;
      const c = new GatewayClient({ baseUrl: process.env.NEXT_PUBLIC_GATEWAY_URL ?? "http://localhost:8080" });
      try {
        const tokens = await c.refresh(rt);
        window.localStorage.setItem("emptio.access", tokens.access_token);
        window.localStorage.setItem("emptio.refresh", tokens.refresh_token);
        return tokens;
      } catch {
        return null;
      }
    },
  });
}
