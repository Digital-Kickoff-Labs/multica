/**
 * Mobile-owned QueryClient.
 *
 * Bridges TanStack Query's two cross-cutting managers to native signals:
 *   - focusManager ← AppState ('active' = focused)
 *   - onlineManager ← NetInfo (isConnected)
 *
 * After this wiring is in place, queries with `refetchOnWindowFocus: true`
 * (the default) refetch on foreground, and queries are automatically paused
 * while offline + replayed when the network returns. The realtime
 * WebSocket layer (data/realtime/) reads the same signals to drive socket
 * connect/disconnect, so the two stay in sync.
 *
 * Web/desktop use a different QueryClient (packages/core/query-client.ts).
 * Mobile maintains its own to keep React Native deps out of shared code.
 */
import {
  focusManager,
  onlineManager,
  QueryClient,
  type Query,
} from "@tanstack/react-query";
import { createAsyncStoragePersister } from "@tanstack/query-async-storage-persister";
import type { PersistQueryClientOptions } from "@tanstack/react-query-persist-client";
import Storage from "expo-sqlite/kv-store";
import { AppState, type AppStateStatus } from "react-native";
import NetInfo from "@react-native-community/netinfo";

export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 60 * 1000, // 1 minute
      gcTime: 10 * 60 * 1000, // 10 minutes
      retry: 1,
      refetchOnWindowFocus: true, // honored via focusManager bridge below
    },
    mutations: {
      retry: false,
    },
  },
});

// Keep the previous inbox result on overload and let the next event or
// refresh fetch again, without changing other queries' retries. The inbox
// screen shows a load error with a retry when nothing has loaded yet.
queryClient.setQueryDefaults(["inbox"], {
  retry: (failureCount, error) =>
    (error as { status?: number } | null)?.status !== 503 && failureCount < 1,
});

// ── focusManager ← AppState ──────────────────────────────────────────
// Foregrounding the app counts as "focus" → triggers refetchOnWindowFocus
// for any stale queries the user is currently looking at.
focusManager.setEventListener((handleFocus) => {
  const sub = AppState.addEventListener("change", (status: AppStateStatus) => {
    handleFocus(status === "active");
  });
  return () => sub.remove();
});

// ── onlineManager ← NetInfo ──────────────────────────────────────────
// While offline, TanStack Query pauses queries; when isConnected flips
// back to true it replays paused fetches. RealtimeProvider also listens
// to NetInfo to force-reconnect the WS — both flows are driven by the
// same signal so client state and server state catch up together.
onlineManager.setEventListener((setOnline) => {
  return NetInfo.addEventListener((state) => {
    setOnline(state.isConnected === true);
  });
});

// ── Disk persistence ────────────────────────────────────────────────
// A cold start used to wait for /workspaces, then the inbox, before the
// first screen drew anything. The last successful lists are now kept on
// disk and painted immediately; `onPersistRestored` then marks every
// restored query stale so the visible ones refetch in the background
// (including caches whose staleTime is Infinity and that only realtime
// keeps fresh, since the first socket connection is not a reconnect).
//
// Only workspace-scoped lists and records are persisted. Sign-out runs
// `queryClient.clear()`, which the persister writes through, so nothing
// survives into the next account.
const PERSISTED_ROOTS = new Set([
  "workspaces",
  "inbox",
  "issues",
  "issue-statuses",
  "chat",
  "members",
  "agents",
  "squads",
  "labels",
  "projects",
  "pins",
]);

export function shouldPersistQuery(query: Pick<Query, "queryKey" | "state">): boolean {
  if (query.state.status !== "success") return false;
  const root = query.queryKey[0];
  return typeof root === "string" && PERSISTED_ROOTS.has(root);
}

export const persistOptions: Omit<PersistQueryClientOptions, "queryClient"> = {
  persister: createAsyncStoragePersister({
    storage: Storage,
    key: "multica-query-cache",
    throttleTime: 2000,
  }),
  maxAge: 3 * 24 * 60 * 60 * 1000,
  // Bump when a persisted cache shape changes incompatibly.
  buster: "1",
  dehydrateOptions: { shouldDehydrateQuery: shouldPersistQuery },
};

export function onPersistRestored(): void {
  void queryClient.invalidateQueries();
}
