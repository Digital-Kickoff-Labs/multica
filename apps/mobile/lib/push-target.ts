/**
 * Where a tapped push notification opens. The server puts routing hints in
 * the notification's `data` (server/internal/pushnotify): an inbox item opens
 * like a tap on its inbox row (`getInboxNavigationTarget`), a chat reply opens
 * its session in the chat tab.
 */

export interface PushNotificationData {
  kind: "inbox" | "chat";
  workspaceSlug: string;
  inboxId: string | null;
  issueId: string | null;
  commentId: string | null;
  chatSessionId: string | null;
}

function str(value: unknown): string | null {
  return typeof value === "string" && value.length > 0 ? value : null;
}

/** Narrows the untyped notification payload; null when it is not ours. */
export function parsePushData(data: unknown): PushNotificationData | null {
  if (!data || typeof data !== "object") return null;
  const d = data as Record<string, unknown>;
  const kind = d.kind;
  const workspaceSlug = str(d.workspace_slug);
  if ((kind !== "inbox" && kind !== "chat") || !workspaceSlug) return null;
  return {
    kind,
    workspaceSlug,
    inboxId: str(d.inbox_id),
    issueId: str(d.issue_id),
    commentId: str(d.comment_id),
    chatSessionId: str(d.chat_session_id),
  };
}

export function pushNavigationTarget(
  data: PushNotificationData,
  historyToken: string,
) {
  const workspace = data.workspaceSlug;
  if (data.kind === "chat") {
    if (!data.chatSessionId) return null;
    return {
      pathname: "/[workspace]/chat" as const,
      params: { workspace, session: data.chatSessionId },
    };
  }
  if (data.issueId) {
    return {
      pathname: "/[workspace]/issue/[id]" as const,
      params: {
        workspace,
        id: data.issueId,
        highlight: data.commentId ?? undefined,
        h: historyToken,
      },
    };
  }
  if (data.inboxId) {
    return {
      pathname: "/[workspace]/inbox/[id]" as const,
      params: { workspace, id: data.inboxId },
    };
  }
  return { pathname: "/[workspace]/inbox" as const, params: { workspace } };
}
