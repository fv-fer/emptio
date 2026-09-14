/** Shared session helpers for browser code. */

export const ACCESS_TOKEN_KEY = "emptio.access";
export const REFRESH_TOKEN_KEY = "emptio.refresh";
export const NAME_KEY = "emptio.name";
/** Dispatched on window when the session changes (login/logout/expiry). */
export const AUTH_EVENT = "emptio:auth";

export function getTokens(): { access: string | null; refresh: string | null } {
  return {
    access: window.localStorage.getItem(ACCESS_TOKEN_KEY),
    refresh: window.localStorage.getItem(REFRESH_TOKEN_KEY),
  };
}

export function storeTokens(tokens: { access_token: string; refresh_token: string }, name?: string) {
  window.localStorage.setItem(ACCESS_TOKEN_KEY, tokens.access_token);
  window.localStorage.setItem(REFRESH_TOKEN_KEY, tokens.refresh_token);
  if (name !== undefined) window.localStorage.setItem(NAME_KEY, name);
}

export function clearTokens() {
  window.localStorage.removeItem(ACCESS_TOKEN_KEY);
  window.localStorage.removeItem(REFRESH_TOKEN_KEY);
  window.localStorage.removeItem(NAME_KEY);
}

export function announceAuth() {
  window.dispatchEvent(new Event(AUTH_EVENT));
}

export function signOut() {
  clearTokens();
  announceAuth();
}

/** True when there is a session the browser can still USE.
 *
 * That is not the same as "the access token has not expired", which is what this
 * used to answer — and the difference is a page that looks signed-out. An access
 * token lives 15 minutes; the refresh token lives 7 days, and the client exchanges
 * one for the other automatically when a request comes back 401. So a person who
 * leaves a tab open for a quarter of an hour used to lose the unread badge, the
 * verification banner and the owner bar on every page — until something else
 * happened to make a request and the silent refresh put a fresh token in place.
 *
 * A component that used to bail out now asks the API, and the API refreshes.
 * Nothing here is an authorization decision: the server refuses what it refuses
 * whatever this returns. */
export function sessionValid(): boolean {
  if (tokenExpired(ACCESS_TOKEN_KEY) === false) return true; // a live access token
  // No usable access token: is there still a refresh token to get one? An expired
  // one is worth trying too — the server is the authority on that, not a clock in
  // the browser.
  return window.localStorage.getItem(REFRESH_TOKEN_KEY) !== null;
}

/** True when the token is absent or its exp has passed; false when it is still
 *  good. Undecodable tokens answer false — the backend decides, not us. */
function tokenExpired(key: string): boolean {
  const t = window.localStorage.getItem(key);
  if (!t) return true;
  const payload = decodeJwtPayload(t);
  if (!payload || typeof payload.exp !== "number") return false;
  return payload.exp * 1000 <= Date.now();
}

/** The signed-in user's id, read straight out of the access token.
 *
 * The claim is `uid` and the token is already in the browser, so "is this my
 * listing?" costs nothing — the alternative is a GET /auth/me per component
 * that needs to know, and several of them do (the owner bar, the report
 * button). It is a READ of an unsigned-by-us value for display only: every
 * decision that matters is still made by the server, which never trusts the
 * claim without verifying the signature.
 *
 * Returns undefined when there is no session or the token cannot be read; the
 * caller must then treat the answer as "not mine" and let the server decide. */
export function currentUserId(): string | undefined {
  const t = window.localStorage.getItem(ACCESS_TOKEN_KEY);
  if (!t) return undefined;
  const uid = decodeJwtPayload(t)?.uid;
  return typeof uid === "string" && uid !== "" ? uid : undefined;
}

function decodeJwtPayload(token: string): Record<string, unknown> | null {
  try {
    const b64 = token.split(".")[1].replace(/-/g, "+").replace(/_/g, "/");
    const padded = b64 + "=".repeat((4 - (b64.length % 4)) % 4);
    return JSON.parse(atob(padded)) as Record<string, unknown>;
  } catch {
    return null;
  }
}
