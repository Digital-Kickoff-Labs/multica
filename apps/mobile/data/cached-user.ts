/**
 * The signed-in user's profile as last returned by the server, kept so a cold
 * start can show the app at once and confirm the session with /api/me in the
 * background, instead of holding a spinner until that request returns (or
 * sending the user to sign-in when the phone is offline).
 *
 * Read only when a token is present; cleared with the token on sign-out.
 */
import * as SecureStore from "expo-secure-store";
import type { User } from "@multica/core/types";
import { UserSchema } from "./schemas";

const USER_KEY = "multica_user";

export async function readCachedUser(): Promise<User | null> {
  try {
    const raw = await SecureStore.getItemAsync(USER_KEY);
    if (!raw) return null;
    const parsed = UserSchema.safeParse(JSON.parse(raw));
    return parsed.success ? parsed.data : null;
  } catch {
    return null;
  }
}

export async function writeCachedUser(user: User): Promise<void> {
  try {
    await SecureStore.setItemAsync(USER_KEY, JSON.stringify(user));
  } catch {
    // Best effort: without it the next launch waits for /api/me as before.
  }
}

export async function clearCachedUser(): Promise<void> {
  try {
    await SecureStore.deleteItemAsync(USER_KEY);
  } catch {
    // Nothing to do: the cache is only read while a token exists.
  }
}
