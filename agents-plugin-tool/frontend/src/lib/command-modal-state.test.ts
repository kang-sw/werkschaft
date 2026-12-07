import test from "node:test";
import assert from "node:assert/strict";
import {
  PREFIX_TABLE,
  parseCommandInput,
  fuzzyScore,
  rankQuickMatches,
  stepKeyNavigation,
  createQueryTracker,
  createDraftStore,
  canResetMiniChat,
  type QuickMatchCandidate,
} from "./command-modal-state.ts";

test("parseCommandInput detects all 8 authoritative prefixes and hybrid plain text", () => {
  assert.equal(PREFIX_TABLE.length, 8);
  assert.deepEqual(
    PREFIX_TABLE.map((p) => p.key),
    ["?", ">", "@", ":", "#", "/", '"', "!"],
  );

  for (const meta of PREFIX_TABLE) {
    const parsed = parseCommandInput(`${meta.key}  alpha beta `);
    assert.equal(parsed.mode, "prefix");
    assert.equal(parsed.prefix, meta.key);
    assert.equal(parsed.query, "alpha beta");
  }

  const plain = parseCommandInput("explain why tests fail");
  assert.equal(plain.mode, "hybrid");
  assert.equal(plain.prefix, null);
  assert.equal(plain.query, "explain why tests fail");

  const empty = parseCommandInput("   ");
  assert.equal(empty.mode, "hybrid");
  assert.equal(empty.prefix, null);
  assert.equal(empty.query, "");
});

test("fuzzyScore handles Unicode, prefix preference, and compact prose bounds", () => {
  const exact = fuzzyScore("Architecture Plan", "arch");
  const sub = fuzzyScore("a---r---c---h", "arch");
  assert(exact && sub && exact.score > sub.score);
  assert.equal(fuzzyScore("abc", "ca"), null);
  assert(fuzzyScore("한글 검색 테스트", "한검"));
  assert.equal(fuzzyScore("a" + "x".repeat(80) + "b", "ab", true), null);
});

test("rankQuickMatches returns top 3-4 matches with whiteboard topic titles prioritized first", () => {
  const candidates: QuickMatchCandidate[] = [
    { id: "s1", kind: "session", title: "deploy pipeline" },
    { id: "cmd1", kind: "command", title: "deploy" },
    { id: "item1", kind: "board-item", title: "deploy approval (2541)" },
    { id: "panel1", kind: "board-panel", title: "deploy summary panel" },
    { id: "topic1", kind: "board-topic", title: "Deployment Architecture" },
    { id: "topic2", kind: "board-topic", title: "Deploy Rollback Notes" },
    { id: "set1", kind: "setting", title: "deploy.mode" },
  ];

  const ranked = rankQuickMatches("deploy", candidates, 4);
  assert.equal(ranked.length, 4);
  assert.equal(ranked[0]?.kind, "board-topic");
  assert.equal(ranked[1]?.kind, "board-topic");
  assert.equal(ranked[2]?.kind, "board-panel");
  assert.equal(ranked[3]?.kind, "board-item");

  assert.deepEqual(rankQuickMatches("nomatchxyz", candidates, 4), []);
  assert.deepEqual(rankQuickMatches("", candidates, 4), []);
});

test("stepKeyNavigation enforces hybrid Enter-to-chat default and arrow navigation", () => {
  // Hybrid mode, selectedIndex = -1, even with 0 matches -> plain Enter submits chat.
  const submitZero = stepKeyNavigation({
    mode: "hybrid",
    selectedIndex: -1,
    itemCount: 0,
    key: "Enter",
    text: "summarize topic 2541",
  });
  assert.deepEqual(submitZero, {
    handled: true,
    selectedIndex: -1,
    action: "submit-chat",
    text: "summarize topic 2541",
  });

  // Hybrid mode, selectedIndex = -1, with matches present -> plain Enter STILL submits chat.
  const submitWithMatches = stepKeyNavigation({
    mode: "hybrid",
    selectedIndex: -1,
    itemCount: 3,
    key: "Enter",
    text: "deploy",
  });
  assert(submitWithMatches.handled);
  assert.equal(submitWithMatches.action, "submit-chat");

  // ArrowDown enters quick-match strip, Enter jumps, ArrowUp from 0 returns to -1.
  const down0 = stepKeyNavigation({ mode: "hybrid", selectedIndex: -1, itemCount: 2, key: "ArrowDown", text: "deploy" });
  assert.deepEqual(down0, { handled: true, selectedIndex: 0, action: "move" });
  const down1 = stepKeyNavigation({ mode: "hybrid", selectedIndex: 0, itemCount: 2, key: "ArrowDown", text: "deploy" });
  assert.deepEqual(down1, { handled: true, selectedIndex: 1, action: "move" });
  const pick1 = stepKeyNavigation({ mode: "hybrid", selectedIndex: 1, itemCount: 2, key: "Enter", text: "deploy" });
  assert.deepEqual(pick1, { handled: true, selectedIndex: 1, action: "pick-quick", index: 1 });
  const backToChat = stepKeyNavigation({ mode: "hybrid", selectedIndex: 0, itemCount: 2, key: "ArrowUp", text: "deploy" });
  assert.deepEqual(backToChat, { handled: true, selectedIndex: -1, action: "move" });

  // Prefix mode: Enter jumps to selected or first result.
  const prefixEnterDefault = stepKeyNavigation({ mode: "prefix", selectedIndex: -1, itemCount: 3, key: "Enter", text: ":(2541)" });
  assert.deepEqual(prefixEnterDefault, { handled: true, selectedIndex: 0, action: "pick-result", index: 0 });
  const prefixEnterSelected = stepKeyNavigation({ mode: "prefix", selectedIndex: 2, itemCount: 3, key: "Enter", text: "@arch" });
  assert.deepEqual(prefixEnterSelected, { handled: true, selectedIndex: 2, action: "pick-result", index: 2 });
});

test("createQueryTracker aborts prior requests and drops stale sequences", () => {
  const tracker = createQueryTracker();
  const first = tracker.begin();
  assert.equal(first.isCurrent(), true);
  assert.equal(first.signal.aborted, false);

  const second = tracker.begin();
  assert.equal(first.signal.aborted, true);
  assert.equal(first.isCurrent(), false);
  assert.equal(second.isCurrent(), true);
  assert(second.seq > first.seq);

  tracker.cancel();
  assert.equal(second.signal.aborted, true);
  assert.equal(second.isCurrent(), false);
});

test("createDraftStore stores only per-lead unsent drafts and isolates leads", () => {
  const backing = new Map<string, string>();
  const store = createDraftStore({
    getItem: (k) => backing.get(k) ?? null,
    setItem: (k, v) => void backing.set(k, v),
    removeItem: (k) => void backing.delete(k),
  });

  store.saveDraft("lead-a", "check migration");
  store.saveDraft("lead-b", "@auth");
  assert.equal(store.loadDraft("lead-a"), "check migration");
  assert.equal(store.loadDraft("lead-b"), "@auth");
  store.clearDraft("lead-a");
  assert.equal(store.loadDraft("lead-a"), "");
  assert.equal(store.loadDraft("lead-b"), "@auth");
});

test("canResetMiniChat requires lead, supported daemon, non-pending reset, and active/session/pending state", () => {
  const clean = {
    hasLead: true,
    unsupported: false,
    resetPending: false,
    hasMiniSession: false,
    isActive: false,
    isRunning: false,
    hasPendingOp: false,
  };
  assert.equal(canResetMiniChat(clean), false);
  assert.equal(canResetMiniChat({ ...clean, hasLead: false, hasMiniSession: true }), false);
  assert.equal(canResetMiniChat({ ...clean, unsupported: true, hasMiniSession: true }), false);
  assert.equal(canResetMiniChat({ ...clean, resetPending: true, hasMiniSession: true }), false);

  for (const key of [
    "hasMiniSession",
    "isActive",
    "isRunning",
    "hasPendingOp",
  ] as const) {
    assert.equal(canResetMiniChat({ ...clean, [key]: true }), true, `${key} enables reset`);
  }
});
