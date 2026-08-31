/** Shared session helpers for browser code. */

/** True when a session token exists and its JWT exp (if readable) is future. */
export function sessionValid(): boolean {
  const t = window.localStorage.getItem("emptio.access");
  if (!t) return false;
  const payload = decodeJwtPayload(t);
  if (!payload || typeof payload.exp !== "number") return true; // undecodable — let the backend decide
  return payload.exp * 1000 > Date.now();
}

export function decodeJwtPayload(token: string): Record<string, unknown> | null {
  try {
    const b64 = token.split(".")[1].replace(/-/g, "+").replace(/_/g, "/");
    const padded = b64 + "=".repeat((4 - (b64.length % 4)) % 4);
    return JSON.parse(atob(padded)) as Record<string, unknown>;
  } catch {
    return null;
  }
}
