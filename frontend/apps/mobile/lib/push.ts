import { Platform } from "react-native";
import Constants from "expo-constants";
import { gw } from "@/src/api";

/**
 * Push registration, the one part of the notification feature that lives on the
 * phone.
 *
 * Android and iOS push arrives through EXPO's push service (`expo-notifications`
 * + `getExpoPushTokenAsync`), because this app is Expo and the alternative is
 * running FCM/APNs credentials ourselves before there is anything to send. The
 * token is registered against the account on sign-in and deleted on sign-out:
 * without the delete, a phone that somebody signed out of keeps buzzing for the
 * person who left.
 *
 * Everything here DEGRADES: the simulator cannot receive pushes, an Expo
 * project without a project id cannot mint a token, and a person may simply
 * refuse the permission. All three end in "no push on this device", never in an
 * error on a screen — the e-mail is the channel that always works.
 */

/**
 * One command turns this on:
 *
 *     pnpm --filter @emptio/mobile add expo-notifications@~0.29
 *
 * It is NOT in package.json on purpose: this repository's lockfile is generated
 * by pnpm on a machine with a working store, and a dependency added by hand here
 * would make `pnpm install --frozen-lockfile` — which the frontend image build
 * runs — fail for everybody. Until it is installed, `notifications()` below
 * returns null and the app simply has no push channel.
 */

/** The subset of expo-notifications this file uses. Declared locally so the
 *  app's types do not depend on the package being installed (see the guarded
 *  import below). */
interface NotificationsApi {
  getPermissionsAsync(): Promise<{ status: string; canAskAgain?: boolean }>;
  requestPermissionsAsync(): Promise<{ status: string }>;
  getExpoPushTokenAsync(options?: { projectId?: string }): Promise<{ data: string }>;
  setNotificationHandler(handler: {
    handleNotification: () => Promise<{
      shouldShowAlert: boolean;
      shouldPlaySound: boolean;
      shouldSetBadge: boolean;
    }>;
  }): void;
  addNotificationResponseReceivedListener?(cb: (response: unknown) => void): { remove(): void };
}

let cached: NotificationsApi | null | undefined;

/** Loads expo-notifications, or null when it is not installed in this build.
 *
 *  A dynamic import on purpose: push is a native module, and a build without it
 *  (a dev client that has not been rebuilt, a JS-only preview) must still run —
 *  the app simply has no push channel. */
async function notifications(): Promise<NotificationsApi | null> {
  if (cached !== undefined) return cached;
  try {
    // @ts-ignore -- resolved once `expo-notifications` is installed (it is a
    // dependency of this app; the @ts-ignore keeps a checkout that has not run
    // `pnpm install` yet from failing to compile).
    const mod = (await import("expo-notifications")) as NotificationsApi;
    cached = mod;
  } catch {
    cached = null;
  }
  return cached;
}

/** Turns on the foreground presentation so a push is visible while the app is
 *  open (the default is to swallow it silently, which looks like nothing
 *  happened). */
export async function configurePushPresentation(): Promise<void> {
  const api = await notifications();
  api?.setNotificationHandler({
    handleNotification: async () => ({
      shouldShowAlert: true,
      shouldPlaySound: true,
      shouldSetBadge: true,
    }),
  });
}

/** Asks for permission, gets a token, and registers it. Returns the token it
 *  registered, or null with the reason logged nowhere (a refusal is not an
 *  error). */
export async function registerForPush(): Promise<string | null> {
  const api = await notifications();
  if (!api) return null;
  try {
    const existing = await api.getPermissionsAsync();
    let status = existing.status;
    if (status !== "granted" && existing.canAskAgain !== false) {
      status = (await api.requestPermissionsAsync()).status;
    }
    if (status !== "granted") return null;

    // The project id comes from app.json (extra.eas.projectId) or from the
    // Expo config; without one the token cannot be minted, and the call throws
    // — which the catch below turns into "no push".
    const projectId =
      Constants.expoConfig?.extra?.eas?.projectId ?? Constants.easConfig?.projectId ?? undefined;
    const token = (await api.getExpoPushTokenAsync(projectId ? { projectId } : undefined)).data;
    if (!token) return null;

    await gw.registerDevice(token, Platform.OS === "ios" ? "ios" : "android");
    return token;
  } catch {
    // Simulator, no project id, no network: all of it means no push here.
    return null;
  }
}

/** Forgets this device's token. Called on sign-out while the session is still
 *  valid — afterwards the request would be a 401 and the phone would keep
 *  buzzing for the account that just left. */
export async function unregisterPush(): Promise<void> {
  const api = await notifications();
  if (!api) return;
  try {
    const projectId =
      Constants.expoConfig?.extra?.eas?.projectId ?? Constants.easConfig?.projectId ?? undefined;
    const token = (await api.getExpoPushTokenAsync(projectId ? { projectId } : undefined)).data;
    if (token) await gw.deleteDevice(token);
  } catch {
    /* the token will be re-pointed on the next sign-in anyway */
  }
}
