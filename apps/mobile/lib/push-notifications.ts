/**
 * Mobile push notifications: device registration, foreground presentation,
 * tap routing and the app icon badge.
 *
 * The server (server/internal/pushnotify) sends through the Expo push service
 * to every token registered for the user, for new inbox items and for chat
 * replies it marks as alert-worthy. It honors the workspace's
 * `system_notifications` preference (and `chat_replies` for chat), the same
 * switches web/desktop use for OS banners.
 */
import { useEffect, useRef } from "react";
import { AppState, Platform } from "react-native";
import * as Device from "expo-device";
import * as Notifications from "expo-notifications";
import Constants from "expo-constants";
import { router } from "expo-router";
import { useQuery } from "@tanstack/react-query";
import { api } from "@/data/api";
import { useAuthStore } from "@/data/auth-store";
import { useWorkspaceStore } from "@/data/workspace-store";
import { inboxUnreadSummaryOptions } from "@/data/queries/inbox";
import { setRegisteredPushToken } from "./push-device";
import { parsePushData, pushNavigationTarget } from "./push-target";

// Banners show in the foreground too: the push for a chat reply or an inbox
// item is the only cue when the user is on another screen. No sound while
// the app is open.
Notifications.setNotificationHandler({
  handleNotification: async () => ({
    shouldShowBanner: true,
    shouldShowList: true,
    shouldPlaySound: false,
    shouldSetBadge: true,
  }),
});

function easProjectId(): string | null {
  const fromConfig = (Constants.expoConfig?.extra as { eas?: { projectId?: string } } | undefined)
    ?.eas?.projectId;
  return fromConfig ?? Constants.easConfig?.projectId ?? null;
}

/**
 * Asks for permission (once; iOS remembers the answer) and registers this
 * device's Expo push token with the server. Silently does nothing on a
 * simulator, without an EAS project id, or when the user declined.
 */
export async function registerForPushNotifications(): Promise<void> {
  if (!Device.isDevice) return;
  const projectId = easProjectId();
  if (!projectId) {
    console.warn("[push] no EAS project id (EAS_PROJECT_ID); push disabled");
    return;
  }
  let { status } = await Notifications.getPermissionsAsync();
  if (status === "undetermined") {
    ({ status } = await Notifications.requestPermissionsAsync());
  }
  if (status !== "granted") return;

  if (Platform.OS === "android") {
    await Notifications.setNotificationChannelAsync("default", {
      name: "Multica",
      importance: Notifications.AndroidImportance.HIGH,
    });
  }

  const { data: token } = await Notifications.getExpoPushTokenAsync({ projectId });
  await api.registerPushDevice(token, Platform.OS === "android" ? "android" : "ios");
  setRegisteredPushToken(token);
}

/**
 * Registers for push once per signed-in user and keeps the app icon badge
 * equal to the account-wide unread inbox count the tab badge reads. Mounted
 * in the workspace layout.
 */
export function usePushRegistration(): void {
  const userId = useAuthStore((s) => s.user?.id ?? null);
  const registeredFor = useRef<string | null>(null);

  useEffect(() => {
    if (!userId || registeredFor.current === userId) return;
    registeredFor.current = userId;
    registerForPushNotifications().catch((err: unknown) => {
      registeredFor.current = null;
      console.warn("[push] registration failed", err);
    });
  }, [userId]);

  const wsId = useWorkspaceStore((s) => s.currentWorkspaceId);
  const { data: total } = useQuery({
    ...inboxUnreadSummaryOptions(wsId),
    select: (summary) => summary.reduce((sum, s) => sum + s.count, 0),
  });
  useEffect(() => {
    if (total === undefined) return;
    void Notifications.setBadgeCountAsync(total).catch(() => undefined);
  }, [total]);
}

/**
 * Opens the screen a tapped notification points at, including the tap that
 * launched the app. Waits until the user is signed in; the workspace layout
 * then validates the slug like any deep link. Mounted in the root layout.
 */
export function usePushNotificationNavigation(): void {
  const userId = useAuthStore((s) => s.user?.id ?? null);
  const isLoading = useAuthStore((s) => s.isLoading);
  const handled = useRef<string | null>(null);
  const response = Notifications.useLastNotificationResponse();

  useEffect(() => {
    if (!response || isLoading || !userId) return;
    if (
      response.actionIdentifier !== Notifications.DEFAULT_ACTION_IDENTIFIER
    ) {
      return;
    }
    const id = response.notification.request.identifier;
    if (handled.current === id) return;
    handled.current = id;

    const data = parsePushData(response.notification.request.content.data);
    if (!data) return;
    // Opening the notification reads it, as opening its inbox row does. The
    // server's inbox:read event refreshes the list and badges.
    if (data.kind === "inbox" && data.inboxId) {
      api.markInboxRead(data.inboxId).catch(() => undefined);
    }
    const target = pushNavigationTarget(data, String(Date.now()));
    if (!target) return;
    // A cold start delivers the response before the router has mounted.
    const go = () => router.push(target);
    if (AppState.currentState === "active") setTimeout(go, 0);
    else go();
  }, [response, isLoading, userId]);
}
