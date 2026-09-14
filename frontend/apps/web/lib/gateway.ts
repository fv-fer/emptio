import { GatewayClient } from "@emptio/api";
import type { Tokens } from "@emptio/api";
import { ACCESS_TOKEN_KEY, REFRESH_TOKEN_KEY, announceAuth } from "@/lib/auth";

/** Server-side client (server components / route handlers). */
export function gw(): GatewayClient {
  return new GatewayClient({ baseUrl: process.env.GATEWAY_URL ?? "http://localhost:8080" });
}

/**
 * ONE refresh at a time, shared by every client on the page.
 *
 * The access token expires after 15 minutes, and a page load then fires several
 * requests at once — the badge, the owner bar, the listing itself. Each of them
 * gets a 401 and would each start its own refresh: measured on a listing page, one
 * expiry produced FOUR calls to /auth/refresh for the same new pair of tokens.
 * Harmless today (the endpoint is cheap and the tokens are stateless), wasteful
 * always, and wrong the moment refresh tokens rotate — three of those four
 * requests would be presenting a token the first one had already spent.
 *
 * So the first caller starts the exchange and everybody else awaits its promise;
 * the next expiry starts a new one.
 */
let refreshing: Promise<Tokens | null> | null = null;

function refreshOnce(): Promise<Tokens | null> {
  if (refreshing) return refreshing;
  const rt = window.localStorage.getItem(REFRESH_TOKEN_KEY);
  if (!rt) return Promise.resolve(null);
  const client = new GatewayClient({ baseUrl: process.env.NEXT_PUBLIC_GATEWAY_URL ?? "http://localhost:8080" });
  refreshing = client
    .refresh(rt)
    .then((tokens) => {
      window.localStorage.setItem(ACCESS_TOKEN_KEY, tokens.access_token);
      window.localStorage.setItem(REFRESH_TOKEN_KEY, tokens.refresh_token);
      // A refresh IS a session change, and the components that gate on one (the
      // unread badge, the verification banner, the owner bar) mounted with the old
      // answer. Without this they would keep it until a reload, because nothing
      // else tells them the token they were worried about is new.
      announceAuth();
      return tokens;
    })
    .catch(() => null) // the refresh token is dead: treat it as signed out
    .finally(() => { refreshing = null; });
  return refreshing;
}

/** Browser client — reads the session token the auth page stores. */
export function gwClient(): GatewayClient {
  return new GatewayClient({
    baseUrl: process.env.NEXT_PUBLIC_GATEWAY_URL ?? "http://localhost:8080",
    accessToken: () => window.localStorage.getItem(ACCESS_TOKEN_KEY),
    refresh: refreshOnce,
  });
}

/**
 * Trade the refresh token for a new pair, on purpose rather than after a 401.
 *
 * Needed wherever the ACCOUNT changed behind a session that is still perfectly
 * valid: the access token carries the claims (the verified-address flag among
 * them) and nothing else re-reads them. Confirming an address is the case that
 * bites — the letter's link flips the account, the session keeps saying
 * "unconfirmed", and every write is refused with a message about e-mail the
 * person has just finished confirming.
 */
export function refreshSession(): Promise<Tokens | null> {
  return refreshOnce();
}
