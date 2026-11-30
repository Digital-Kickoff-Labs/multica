// @vitest-environment node
import { describe, expect, it } from "vitest";
import { parsePushData, pushNavigationTarget } from "./push-target";

describe("parsePushData", () => {
  it("rejects payloads that are not ours", () => {
    expect(parsePushData(null)).toBeNull();
    expect(parsePushData({ kind: "inbox" })).toBeNull();
    expect(parsePushData({ kind: "other", workspace_slug: "acme" })).toBeNull();
  });

  it("reads the routing hints", () => {
    expect(
      parsePushData({
        kind: "inbox",
        workspace_slug: "acme",
        inbox_id: "i1",
        issue_id: "is1",
        comment_id: "c1",
      }),
    ).toEqual({
      kind: "inbox",
      workspaceSlug: "acme",
      inboxId: "i1",
      issueId: "is1",
      commentId: "c1",
      chatSessionId: null,
    });
  });
});

describe("pushNavigationTarget", () => {
  const base = {
    workspaceSlug: "acme",
    inboxId: "i1",
    issueId: null,
    commentId: null,
    chatSessionId: null,
  };

  it("opens an issue notification on its issue at the comment", () => {
    expect(
      pushNavigationTarget({ ...base, kind: "inbox", issueId: "is1", commentId: "c1" }, "t"),
    ).toEqual({
      pathname: "/[workspace]/issue/[id]",
      params: { workspace: "acme", id: "is1", highlight: "c1", h: "t" },
    });
  });

  it("opens an issue-less notice in the inbox sheet", () => {
    expect(pushNavigationTarget({ ...base, kind: "inbox" }, "t")).toEqual({
      pathname: "/[workspace]/inbox/[id]",
      params: { workspace: "acme", id: "i1" },
    });
  });

  it("opens a chat reply on its session", () => {
    expect(
      pushNavigationTarget({ ...base, kind: "chat", chatSessionId: "s1" }, "t"),
    ).toEqual({
      pathname: "/[workspace]/chat",
      params: { workspace: "acme", session: "s1" },
    });
    expect(pushNavigationTarget({ ...base, kind: "chat" }, "t")).toBeNull();
  });
});
