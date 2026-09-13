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

/** True when a session token exists and its JWT exp (if readable) is future. */
export function sessionValid(): boolean {
  const t = window.localStorage.getItem(ACCESS_TOKEN_KEY);
  if (!t) return false;
  const payload = decodeJwtPayload(t);
  if (!payload || typeof payload.exp !== "number") return true; // undecodable — let the backend decide
  return payload.exp * 1000 > Date.now();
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
