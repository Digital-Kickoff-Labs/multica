import "../global.css";

import { useEffect, useRef } from "react";
import { AppState, InteractionManager, type AppStateStatus } from "react-native";
import { Stack, ThemeProvider, router } from "expo-router";
import { StatusBar } from "expo-status-bar";
import { GestureHandlerRootView } from "react-native-gesture-handler";
import { SafeAreaProvider } from "react-native-safe-area-context";
import { KeyboardProvider } from "react-native-keyboard-controller";
import { useQueryClient } from "@tanstack/react-query";
import { PersistQueryClientProvider } from "@tanstack/react-query-persist-client";
import { PortalHost } from "@rn-primitives/portal";
import { api } from "@/data/api";
import { maybeRenewSession } from "@/data/session-renewal";
import {
  onPersistRestored,
  persistOptions,
  queryClient,
} from "@/data/query-client";
import { useAuthStore } from "@/data/auth-store";
import { useWorkspaceStore } from "@/data/workspace-store";
import { SessionActivityBoundary } from "@/components/auth/session-activity-boundary";
import { LightboxProvider, prewarmHighlighter } from "@/lib/markdown";
import { NAV_THEME } from "@/lib/theme";
import { useColorScheme } from "@/lib/use-color-scheme";
import { MobileI18nProvider } from "@/lib/i18n";
import { usePushNotificationNavigation } from "@/lib/push-notifications";

// Kick off Shiki highlighter init at module load — fires once per process,
// finishes before the user navigates to any screen with a code block. If
// init fails (engine unavailable) the highlighter falls back to plain
// text; nothing here is allowed to throw.

function AuthInitializer({ children }: { children: React.ReactNode }) {
  const initialize = useAuthStore((s) => s.initialize);
  const qc = useQueryClient();
  // Idempotent guard: 401 on multiple in-flight requests would otherwise
  // logout/navigate repeatedly during the same session-expire moment.
  const signingOutRef = useRef(false);

  useEffect(() => {
    // Wire 401 handling onto the shared ApiClient singleton. Must be set
    // before any request fires — initialize() below kicks off the first
    // getMe() call, so do this synchronously first.
    api.setOptions({
      onUnauthorized: () => {
        if (signingOutRef.current) return;
        signingOutRef.current = true;
        void (async () => {
          await useAuthStore.getState().logout();
          await useWorkspaceStore.getState().clear();
          qc.clear();
          router.replace("/login");
          // Reset on next tick so a fresh session can hit 401 again later
          // without being silently swallowed.
          setTimeout(() => {
            signingOutRef.current = false;
          }, 0);
        })();
      },
    });
    // Launch check for the sliding session (MUL-7436). Runs after the token
    // is restored and the identity probe has settled, so it never races the
    // first getMe(); a no-op when there is no session to extend.
    void initialize().then(() => maybeRenewSession());
  }, [initialize, qc]);

  // Foreground transitions are one of the two "someone is using this" signals;
  // SessionActivityBoundary below supplies the other, so an app that stays
  // foregrounded for longer than the check interval still renews. Deliberately
  // not a timer: a backgrounded or untouched app must not keep the session of
  // someone who stopped using it alive.
  useEffect(() => {
    const sub = AppState.addEventListener("change", (status: AppStateStatus) => {
      if (status === "active") maybeRenewSession();
    });
    return () => sub.remove();
  }, []);

  return <>{children}</>;
}

/** Opens the screen a tapped push notification points at. */
function PushNotificationNavigation() {
  usePushNotificationNavigation();
  return null;
}

export default function RootLayout() {
  const { colorScheme, isDarkColorScheme } = useColorScheme();
  // Code highlighting is first needed when a code block scrolls into view;
  // building it after the first screen settles keeps its grammar setup off
  // the cold-start path.
  useEffect(() => {
    const task = InteractionManager.runAfterInteractions(prewarmHighlighter);
    return () => task.cancel();
  }, []);
  return (
    <GestureHandlerRootView style={{ flex: 1 }}>
      <MobileI18nProvider>
        <SafeAreaProvider>
          <KeyboardProvider>
            <PersistQueryClientProvider
              client={queryClient}
              persistOptions={persistOptions}
              onSuccess={onPersistRestored}
            >
              <ThemeProvider value={NAV_THEME[colorScheme]}>
                <AuthInitializer>
                  <SessionActivityBoundary>
                    <LightboxProvider>
                      <StatusBar style={isDarkColorScheme ? "light" : "dark"} />
                      <Stack screenOptions={{ headerShown: false }}>
                        <Stack.Screen name="index" />
                        <Stack.Screen name="(auth)" />
                        <Stack.Screen name="(app)" />
                      </Stack>
                      <PortalHost />
                      <PushNotificationNavigation />
                    </LightboxProvider>
                  </SessionActivityBoundary>
                </AuthInitializer>
              </ThemeProvider>
            </PersistQueryClientProvider>
          </KeyboardProvider>
        </SafeAreaProvider>
      </MobileI18nProvider>
    </GestureHandlerRootView>
  );
}
