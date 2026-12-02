import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import {
  CLASSIC_EVENT_MAP, createClassicTranslator, isUrgentClassicKind, PASSTHROUGH_KINDS, URGENT_CLASSIC_KINDS, urgentClassicKinds,
} from "./classic-map.ts";
import { sanitizeEvent } from "./dto.ts";
import type { BuiltinScenarioTable } from "./types.ts";

function builtinScenarios(): BuiltinScenarioTable {
  const src = readFileSync(new URL("../../../../internal/wsdashboard/assets/dashboard-companion-builtins.js", import.meta.url), "utf8");
  const marker = "window.WsCompanionBuiltins = ";
  return JSON.parse(src.slice(src.indexOf(marker) + marker.length).trim().replace(/;$/, "")).scenarios;
}

test("urgent set matches the built-in scenarios above the script band", () => {
  assert.deepEqual([...URGENT_CLASSIC_KINDS].sort(), [...urgentClassicKinds(builtinScenarios())].sort());
  assert.equal(isUrgentClassicKind("ask.open"), true);
  assert.equal(isUrgentClassicKind("subagent.spawn"), false);
});

test("every built-in trigger is either mapped or passthrough, never both", () => {
  for (const kind of PASSTHROUGH_KINDS) assert.equal(Object.hasOwn(CLASSIC_EVENT_MAP, kind), false, kind);
  for (const data of Object.values(builtinScenarios())) {
    for (const kind of Array.isArray(data.on) ? data.on : [data.on]) {
      assert.ok(kind && (Object.hasOwn(CLASSIC_EVENT_MAP, kind) || PASSTHROUGH_KINDS.has(kind)), String(kind));
    }
  }
});

test("passthrough and unknown kinds translate to null without touching counters", () => {
  const tr = createClassicTranslator();
  for (const kind of [...PASSTHROUGH_KINDS, "session.unknown", "", "toString", "__proto__"]) {
    assert.equal(tr.translate(kind, 1), null, kind);
  }
  assert.deepEqual(tr.counters(), { runningSubagents: 0, unreadCount: 0, completions: 0, failures: 0, openAsks: 0, pendingApprovals: 0 });
});

test("mapped kinds produce the documented events and counters", () => {
  const tr = createClassicTranslator();
  assert.deepEqual(tr.translate("session.replying", 10, { inactive: true }),
    { kind: "lead:state_change", atMs: 10, payload: { phase: "replying", inactive: true } });
  assert.deepEqual(tr.translate("session.idle", 11), { kind: "lead:state_change", atMs: 11, payload: { phase: "idle", inactive: false } });
  assert.deepEqual(tr.translate("session.thinking", 12)?.payload, { phase: "thinking", inactive: false });
  assert.deepEqual(tr.translate("session.tool", 13)?.payload, { phase: "tool", inactive: false });
  assert.deepEqual(tr.translate("session.celebrate", 14), { kind: "lead:turn_done", atMs: 14, payload: { phase: "idle" } });
  assert.deepEqual(tr.translate("ask.open", 15, { token: "ask:r:1" }),
    { kind: "lead:permission_wait", atMs: 15, payload: { openAsks: 1, pendingApprovals: 0 } });
  assert.deepEqual(tr.translate("ask.open", 16, { token: "perm:r" })?.payload, { openAsks: 1, pendingApprovals: 1 });
  assert.deepEqual(tr.translate("session.error", 17), { kind: "lead:error", atMs: 17, payload: { failures: 1 } });
  assert.deepEqual(tr.translate("subagent.spawn", 18),
    { kind: "lead:tool_activity", atMs: 18, payload: { toolKind: "other", runningSubagents: 1 } });
  assert.deepEqual(tr.translate("subagent.spawn", 19, { toolKind: "mcp" })?.payload, { toolKind: "mcp", runningSubagents: 2 });
  assert.deepEqual(tr.translate("subagent.done", 20)?.payload, { toolKind: "other", runningSubagents: 1 });
  assert.deepEqual(tr.translate("subagent.done", 21)?.payload, { toolKind: "other", runningSubagents: 0 });
  assert.deepEqual(tr.translate("subagent.done", 22)?.payload, { toolKind: "other", runningSubagents: 0 }, "floors at 0");
  assert.deepEqual(tr.translate("mail.recv", 23), { kind: "messenger:unread", atMs: 23, payload: { unreadCount: 1 } });
  assert.deepEqual(tr.translate("global.session_done", 24, { activeSessions: 3 }),
    { kind: "rail:other_session", atMs: 24, payload: { pendingApprovals: 1, failures: 1, completions: 1, activeSessions: 3 } });
  assert.deepEqual(tr.translate("idle.long", 25, { idleMs: 45000.7 }), { kind: "ui:idle", atMs: 25, payload: { idleMs: 45000 } });
  assert.deepEqual(tr.translate("idle.long", 26)?.payload, { idleMs: 0 });
  assert.deepEqual(tr.counters(), { runningSubagents: 0, unreadCount: 1, completions: 1, failures: 1, openAsks: 1, pendingApprovals: 1 });
});

test("sync, reset, and translated events are already sanitized", () => {
  const tr = createClassicTranslator();
  tr.sync({ unreadCount: 7.9, runningSubagents: -3 });
  assert.equal(tr.counters().unreadCount, 7);
  assert.equal(tr.counters().runningSubagents, 0);
  for (const kind of Object.keys(CLASSIC_EVENT_MAP)) {
    const event = tr.translate(kind, 100, { idleMs: 50000, token: "ask:r:" + kind });
    assert.ok(event, kind);
    assert.deepEqual(sanitizeEvent(event), event, kind);
    assert.equal(JSON.stringify(event).includes("ask:r:"), false, "tokens never leave: " + kind);
  }
  tr.reset();
  assert.equal(tr.counters().unreadCount, 0);
});

test("sourced counters follow the authoritative state up and back down to 0", () => {
  let live: { unreadCount?: number; openAsks?: number; pendingApprovals?: number } | null = null;
  const tr = createClassicTranslator(() => live);
  // No source yet: the internal tally still counts arrivals.
  assert.deepEqual(tr.translate("mail.recv", 1)?.payload, { unreadCount: 1 });
  live = { unreadCount: 3, openAsks: 2, pendingApprovals: 1 };
  assert.deepEqual(tr.translate("mail.recv", 2)?.payload, { unreadCount: 3 }, "sourced counter is not bumped");
  assert.deepEqual(tr.translate("ask.open", 3, { token: "perm:r" })?.payload, { openAsks: 2, pendingApprovals: 1 });
  live = { unreadCount: 0, openAsks: 0, pendingApprovals: 0 };
  const after = tr.counters();
  assert.equal(after.unreadCount, 0);
  assert.equal(after.openAsks, 0);
  assert.equal(after.pendingApprovals, 0);
  // An arrival ahead of the authoritative read floors its own counter at 1.
  assert.deepEqual(tr.translate("ask.open", 4, { token: "ask:r:1" })?.payload, { openAsks: 1, pendingApprovals: 0 });
  assert.deepEqual(tr.translate("mail.recv", 5)?.payload, { unreadCount: 1 });
  assert.equal(tr.counters().openAsks, 0, "the next read wins again");
  // Unsourced counters keep the classic tally; a throwing source is ignored.
  assert.deepEqual(tr.translate("session.error", 6)?.payload, { failures: 1 });
  live = { unreadCount: Number.NaN };
  assert.deepEqual(tr.translate("mail.recv", 7)?.payload, { unreadCount: 1 }, "non-finite fields stay internal");
  const broken = createClassicTranslator(() => { throw new Error("boom"); });
  assert.deepEqual(broken.translate("mail.recv", 1)?.payload, { unreadCount: 1 });
});
