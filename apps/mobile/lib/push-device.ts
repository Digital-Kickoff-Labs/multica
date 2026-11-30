/**
 * The push token this device registered for the signed-in user, and its
 * removal on sign-out. Kept apart from lib/push-notifications.ts so the auth
 * store can import it without a cycle.
 */
import * as Notifications from "expo-notifications";

const API_URL = process.env.EXPO_PUBLIC_API_URL;

let registeredToken: string | null = null;

export function setRegisteredPushToken(token: string | null): void {
  registeredToken = token;
}

/**
 * Removes this device's token for the session that is signing out. Takes the
 * outgoing bearer token explicitly because sign-out has already cleared the
 * API client's, and uses a raw fetch so a 401 here cannot re-enter the
 * client's sign-out hook. Best effort: a token left behind moves to the next
 * account that registers it, or is dropped once the push service reports it
 * stale.
 */
export function unregisterPushDevice(bearer: string | null): void {
  const token = registeredToken;
  registeredToken = null;
  void Notifications.setBadgeCountAsync(0).catch(() => undefined);
  if (!token || !bearer || !API_URL) return;
  void fetch(`${API_URL}/api/me/push-devices`, {
    method: "DELETE",
    headers: {
      "Content-Type": "application/json",
      Authorization: `Bearer ${bearer}`,
    },
    body: JSON.stringify({ token }),
  }).catch(() => undefined);
}
