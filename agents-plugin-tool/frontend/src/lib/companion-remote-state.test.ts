import test from "node:test";
import assert from "node:assert/strict";
import {
  companionRemoteApplyReplyId,
  companionRemoteHydrate,
  companionRemotePlanAction,
  companionRemoteSyncBinding,
  type CompanionRemoteBindingMode,
} from "./companion-remote-state.ts";

const bindings = (entries: Record<string, CompanionRemoteBindingMode>) =>
  (id: string): CompanionRemoteBindingMode | undefined => entries[id];

test("hydrates active remote_bound Brain passively on reload without Messenger", () => {
  const fromInit = companionRemoteHydrate(
    { replyId: "", enabled: false },
    { initReplyId: "brain-a", initEnabled: true },
    bindings({}),
  );
  assert.deepEqual(fromInit, { replyId: "brain-a", enabled: true });

  const fromUnread = companionRemoteHydrate(
    { replyId: "", enabled: false },
    { unreadReplyId: "brain-a" },
    bindings({ "brain-a": "remote_bound" }),
  );
  assert.deepEqual(fromUnread, { replyId: "brain-a", enabled: true });

  // Authoritative directory state beats a stale initEnabled snapshot.
  const directoryWins = companionRemoteHydrate(
    { replyId: "", enabled: false },
    { initReplyId: "brain-a", initEnabled: true },
    bindings({ "brain-a": "unbound" }),
  );
  assert.deepEqual(directoryWins, { replyId: "brain-a", enabled: false });
});

test("hydrates pending post-reset carry-over and preserves state on empty replyId", () => {
  const carryOver = companionRemoteHydrate(
    { replyId: "", enabled: false },
    { initReplyId: "", initEnabled: true },
    bindings({}),
  );
  assert.deepEqual(carryOver, { replyId: "", enabled: true });

  const cleared = companionRemoteApplyReplyId(
    { replyId: "brain-a", enabled: true },
    "",
    bindings({ "brain-a": "remote_bound" }),
  );
  assert.deepEqual(cleared, { replyId: "", enabled: true });
});

test("plans toggle action from authoritative resolved state, never stale pre-resolution state", () => {
  // Click raced before passive replyId arrived, then resolved brain-a which is already remote_bound.
  const resolved = companionRemoteApplyReplyId(
    { replyId: "", enabled: false },
    "brain-a",
    bindings({ "brain-a": "remote_bound" }),
  );
  const plan = companionRemotePlanAction(resolved, bindings({ "brain-a": "remote_bound" }));
  assert.deepEqual(plan, {
    state: { replyId: "brain-a", enabled: true },
    desired: "unbound",
  });

  // Normal unbound Brain plans enable (requiring confirmation).
  const offPlan = companionRemotePlanAction(
    { replyId: "brain-a", enabled: false },
    bindings({ "brain-a": "unbound" }),
  );
  assert.deepEqual(offPlan, {
    state: { replyId: "brain-a", enabled: false },
    desired: "remote_bound",
  });

  // Directory update arriving after passive unread replyId flips enabled immediately.
  const synced = companionRemoteSyncBinding(
    { replyId: "brain-a", enabled: false },
    bindings({ "brain-a": "remote_bound" }),
  );
  assert.deepEqual(synced, { replyId: "brain-a", enabled: true });
});
