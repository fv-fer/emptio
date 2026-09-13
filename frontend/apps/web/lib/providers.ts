/** Provider sign-in helpers for the browser (Google Identity Services and the
 *  Facebook JS SDK).
 *
 * Two rules this file exists to enforce:
 *
 * 1. **An access token is what our backend verifies.** Google's One Tap /
 *    ID-token button returns a JWT *credential*, which the service's tokeninfo
 *    check does not accept — so Google is wired through
 *    `google.accounts.oauth2.initTokenClient`, and the callback hands back an
 *    access token.
 * 2. **No button that looks live and does nothing.** When the client id is not
 *    configured (this dev setup ships without provider credentials), the button
 *    renders disabled and says why instead of failing on click.
 */

const GOOGLE_SRC = "https://accounts.google.com/gsi/client";
const FACEBOOK_SRC = "https://connect.facebook.net/en_US/sdk.js";

export type Provider = "google" | "facebook";

const SCRIPT_ID: Record<Provider, string> = {
  google: "emptio-google-gsi",
  facebook: "emptio-facebook-sdk",
};

/** Read at build time: Next inlines `NEXT_PUBLIC_*` into the browser bundle. */
export const GOOGLE_CLIENT_ID = process.env.NEXT_PUBLIC_GOOGLE_CLIENT_ID ?? "";
export const FACEBOOK_APP_ID = process.env.NEXT_PUBLIC_FACEBOOK_APP_ID ?? "";

/** Whether this deployment has provider credentials at all. */
export function providerConfigured(provider: Provider): boolean {
  return provider === "google" ? GOOGLE_CLIENT_ID !== "" : FACEBOOK_APP_ID !== "";
}

/** Loads a provider SDK once, sharing the promise between callers. */
function loadScript(provider: Provider, src: string): Promise<void> {
  const existing = document.getElementById(SCRIPT_ID[provider]);
  if (existing) return Promise.resolve();
  return new Promise((resolve, reject) => {
    const el = document.createElement("script");
    el.id = SCRIPT_ID[provider];
    el.src = src;
    el.async = true;
    el.defer = true;
    el.onload = () => resolve();
    el.onerror = () => reject(new Error("failed to load " + provider));
    document.head.appendChild(el);
  });
}

/* Minimal typings for the two SDK globals we touch — the SDKs ship no types a
 * browser-only call needs, and `any` here would hide the shape we depend on. */
interface GoogleTokenResponse {
  access_token?: string;
  error?: string;
}
interface GoogleOAuth2 {
  initTokenClient(config: {
    client_id: string;
    scope: string;
    callback: (resp: GoogleTokenResponse) => void;
    error_callback?: (err: { message?: string }) => void;
  }): { requestAccessToken(): void };
}
interface FacebookAuthResponse {
  status?: string;
  accessToken?: string;
}
interface FacebookSDK {
  init(config: { appId: string; cookie: boolean; xfbml: boolean; version: string }): void;
  login(cb: (resp: { authResponse?: FacebookAuthResponse }) => void, opts: { scope: string }): void;
}
declare global {
  interface Window {
    google?: { accounts?: { oauth2?: GoogleOAuth2 } };
    FB?: FacebookSDK;
  }
}

/** Asks Google for an access token. Rejects rather than resolving empty: the
 *  caller turns a rejection into a message, not into a silent no-op. */
export async function googleAccessToken(): Promise<string> {
  if (!GOOGLE_CLIENT_ID) throw new Error("google is not configured");
  await loadScript("google", GOOGLE_SRC);
  const oauth2 = window.google?.accounts?.oauth2;
  if (!oauth2) throw new Error("google identity services unavailable");
  return new Promise<string>((resolve, reject) => {
    const client = oauth2.initTokenClient({
      client_id: GOOGLE_CLIENT_ID,
      scope: "openid email profile",
      callback: (resp) => {
        if (resp.access_token) resolve(resp.access_token);
        else reject(new Error(resp.error ?? "google returned no access token"));
      },
      error_callback: (err) => reject(new Error(err.message ?? "google sign-in was cancelled")),
    });
    client.requestAccessToken();
  });
}

/** Asks Facebook for an access token via the JS SDK's login dialog. */
export async function facebookAccessToken(): Promise<string> {
  if (!FACEBOOK_APP_ID) throw new Error("facebook is not configured");
  await loadScript("facebook", FACEBOOK_SRC);
  const FB = window.FB;
  if (!FB) throw new Error("facebook sdk unavailable");
  FB.init({ appId: FACEBOOK_APP_ID, cookie: true, xfbml: false, version: "v19.0" });
  return new Promise<string>((resolve, reject) => {
    FB.login((resp) => {
      const token = resp.authResponse?.accessToken;
      if (token) resolve(token);
      else reject(new Error("facebook sign-in was cancelled"));
    }, { scope: "email" });
  });
}

/** The provider's access token, whichever provider it is. */
export function providerAccessToken(provider: Provider): Promise<string> {
  return provider === "google" ? googleAccessToken() : facebookAccessToken();
}
