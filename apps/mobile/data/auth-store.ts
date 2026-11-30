/**
 * Mobile auth store — Zustand. Logic mirrors packages/core/auth/store.ts:
 *   - Token written ONLY on successful verifyCode
 *   - 401 → clear token; non-401 (5xx / network blip) → preserve token so
 *     the next launch can retry
 *   - logout = clear token + clear in-memory user + setToken(null)
 *
 * NOT shared with web/desktop (per Sharing Principles in root CLAUDE.md).
 * Storage backend is expo-secure-store (mobile only); web uses HttpOnly
 * cookies, desktop uses localStorage via StorageAdapter.
 */
import { create } from "zustand";
import type { User } from "@multica/core/types";
import { api, ApiError } from "./api";
import { clearToken, getToken, setToken } from "./secure-storage";
import { clearCachedUser, readCachedUser, writeCachedUser } from "./cached-user";
import {
  currentSessionEpoch,
  invalidateSessionEpoch,
  sessionEpochChanged,
} from "./session-epoch";
import { unregisterPushDevice } from "@/lib/push-device";
import { useWorkspaceStore } from "./workspace-store";

interface AuthState {
  user: User | null;
  isLoading: boolean;
  initialize: () => Promise<void>;
  sendCode: (email: string) => Promise<void>;
  verifyCode: (email: string, code: string) => Promise<User>;
  logout: () => Promise<void>;
  /** Overwrite the in-memory user — call after PATCH /api/me so name/avatar
   *  edits land without a refetch. Server response is the source of truth. */
  setUser: (user: User) => void;
}

export const useAuthStore = create<AuthState>((set) => ({
  user: null,
  isLoading: true,

  initialize: async () => {
    // Restore the persisted workspace slug alongside the auth token so the
    // entry redirect (app/index.tsx) can route directly to the last-used
    // workspace without flashing /select-workspace.
    await useWorkspaceStore.getState().restoreSlug();

    const token = await getToken();
    if (!token) {
      set({ isLoading: false });
      return;
    }
    api.setToken(token);
    // Show the app right away with the last known profile; /api/me below
    // confirms the session (a 401 there signs out through the API client's
    // unauthorized hook) and refreshes the profile.
    const cached = await readCachedUser();
    if (cached) set({ user: cached, isLoading: false });
    const epoch = currentSessionEpoch();
    try {
      const user = await api.getMe();
      if (sessionEpochChanged(epoch)) {
        set({ isLoading: false });
        return;
      }
      set({ user, isLoading: false });
      void writeCachedUser(user);
    } catch (err) {
      // Only clear token on a genuine 401. Network blips / 5xx keep the
      // token (and the cached profile) so the app stays usable offline and
      // the next launch can retry.
      if (err instanceof ApiError && err.status === 401) {
        // Synchronous first, before the awaited delete: anything already
        // in flight has to learn the credential is dead now, not once the
        // Keychain write lands.
        invalidateSessionEpoch();
        await clearToken();
        void clearCachedUser();
        api.setToken(null);
        set({ user: null, isLoading: false });
        return;
      }
      if (!cached) set({ user: null, isLoading: false });
    }
  },

  sendCode: async (email) => {
    await api.sendCode(email);
  },

  verifyCode: async (email, code) => {
    const { token, user } = await api.verifyCode(email, code);
    // Signing in replaces the credential just as decisively as signing out:
    // a renewal still in flight for the previous account must not write its
    // result over this one.
    invalidateSessionEpoch();
    await setToken(token);
    api.setToken(token);
    set({ user });
    void writeCachedUser(user);
    return user;
  },

  logout: async () => {
    // First statement in the function, before any await. The Keychain delete
    // below is async, so until it lands a concurrent read still returns the
    // token being removed — the epoch is what makes this instant.
    invalidateSessionEpoch();
    unregisterPushDevice(api.getToken());
    await clearToken();
    void clearCachedUser();
    api.setToken(null);
    set({ user: null });
  },

  setUser: (user) => {
    set({ user });
    void writeCachedUser(user);
  },
}));
