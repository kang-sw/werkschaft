import { test } from "node:test";
import assert from "node:assert/strict";
import {
  buildContext, CATALOG_MAX, COUNT_MAX, localHour, normalizeRelayTokens, sanitizeEvent, timeOfDay,
} from "./dto.ts";
import { EVENT_PAYLOAD_KEYS } from "./types.ts";
import type { StateMachineEventKind } from "./types.ts";

const SECRET = "SECRET";

function hostileRaw(): unknown {
  return {
    lead: {
      sessionId: "lead-1",
      harness: "claude",
      model: "model-x.1:latest",
      phase: "tool",
      openAsks: 2.7,
      runningSubagents: -4,
      inactive: "yes",
      lastToolKind: "exec",
      title: SECRET + " session title",
      summary: SECRET + " free text summary",
      prompt: () => SECRET,
    },
    rail: { pendingApprovals: 1, failures: 3, completions: Infinity, activeSessions: 4, rows: [SECRET + " row"] },
    ui: {
      composerTyping: true, scrollVelocity: -250, windowMode: "menu-slot", clockMs: new Date(2026, 11, 2, 8, 15).getTime(),
      hover: "rail", draft: SECRET + " draft text",
    },
    messenger: { unreadCount: 3, messages: [{ text: SECRET + " message" }], lastMessage: SECRET },
    catalog: {
      clips: ["wave_v2", SECRET + " file contents\nline", "wave_v2", 7, { id: "x" }],
      expressions: ["happy", "../" + SECRET],
      gestures: "point",
    },
    rngSeed: 123.9,
    token: "sk-" + SECRET,
    builtin: { onEvent() { return null; } },
    terminal: SECRET + " $ rm -rf",
  };
}

test("buildContext copies only allowlisted, bounded fields", () => {
  const ctx = buildContext(hostileRaw());
  assert.deepEqual(ctx, {
    apiVersion: 1,
    lead: {
      sessionId: "lead-1", harness: "claude", model: "model-x.1:latest", phase: "tool", openAsks: 2,
      runningSubagents: 0, inactive: false, lastToolKind: "exec",
    },
    rail: { pendingApprovals: 1, failures: 3, completions: 0, activeSessions: 4 },
    ui: {
      composerTyping: true, scrollVelocity: -100, windowMode: "menu-slot",
      clockMs: new Date(2026, 11, 2, 8, 15).getTime(), timeOfDay: "morning", hover: "rail",
    },
    messenger: { unreadCount: 3 },
    catalog: { clips: ["wave_v2"], expressions: ["happy"], gestures: [] },
    rngSeed: 123,
  });
  assert.equal(JSON.stringify(ctx).includes(SECRET), false);
  assert.equal("builtin" in ctx, false);
  assert.deepEqual(structuredClone(ctx), ctx);
});

test("buildContext redacts prose smuggled through allowlisted string fields", () => {
  const ctx = buildContext({
    lead: {
      sessionId: "/Users/me/" + SECRET, harness: "claude --token " + SECRET, model: "x".repeat(65),
      phase: SECRET, lastToolKind: SECRET,
    },
    ui: { windowMode: SECRET + " mode", hover: SECRET, clockMs: -5, scrollVelocity: NaN },
    relayTokens: ["ask:rid:" + SECRET, "perm:" + SECRET],
  });
  assert.equal(JSON.stringify(ctx).includes(SECRET), false);
  assert.equal(ctx.lead.sessionId, "");
  assert.equal(ctx.lead.harness, "");
  assert.equal(ctx.lead.model, "");
  assert.equal(ctx.lead.phase, "idle");
  assert.equal(ctx.lead.lastToolKind, "none");
  assert.equal(ctx.ui.windowMode, "docked");
  assert.equal(ctx.ui.hover, "none");
  assert.equal(ctx.ui.clockMs, 0);
  assert.equal(ctx.ui.scrollVelocity, 0);
  assert.equal(ctx.lead.openAsks, 1);
  assert.equal(ctx.rail.pendingApprovals, 1);
});

test("buildContext defaults every field from empty or non-object input", () => {
  for (const raw of [undefined, null, 5, "x", [], {}]) {
    const ctx = buildContext(raw);
    assert.equal(ctx.apiVersion, 1);
    assert.equal(ctx.ui.windowMode, "docked");
    assert.equal(ctx.lead.phase, "idle");
    assert.deepEqual(ctx.catalog, { clips: [], expressions: [], gestures: [] });
    assert.equal(ctx.rngSeed, 0);
  }
});

test("buildContext bounds counts and catalog sizes", () => {
  const clips = Array.from({ length: CATALOG_MAX + 50 }, (_, i) => "clip_" + i);
  const ctx = buildContext({ lead: { openAsks: 1e9 }, messenger: { unreadCount: 12.9 }, catalog: { clips } });
  assert.equal(ctx.lead.openAsks, COUNT_MAX);
  assert.equal(ctx.messenger.unreadCount, 12);
  assert.equal(ctx.catalog.clips.length, CATALOG_MAX);
});

test("timeOfDay buckets local hours", () => {
  const expected: Array<[number, string]> = [
    [0, "night"], [4, "night"], [5, "morning"], [11, "morning"], [12, "afternoon"], [16, "afternoon"],
    [17, "evening"], [20, "evening"], [21, "night"], [23, "night"],
  ];
  for (const [hour, bucket] of expected) {
    assert.equal(timeOfDay(hour), bucket, "hour " + hour);
    const clockMs = new Date(2026, 11, 2, hour, 30).getTime();
    assert.equal(localHour(clockMs), hour);
    assert.equal(buildContext({ ui: { clockMs } }).ui.timeOfDay, bucket);
  }
});

test("normalizeRelayTokens counts ask and approval tokens only", () => {
  assert.deepEqual(normalizeRelayTokens(["ask:r1:a", "ask:r1:b", "ask:r1:a", "perm:r2", "session.error:r1:k", "ask:", 5]),
    { openAsks: 2, pendingApprovals: 1 });
  assert.deepEqual(normalizeRelayTokens(new Set(["perm:a", "perm:b"])), { openAsks: 0, pendingApprovals: 2 });
  assert.deepEqual(normalizeRelayTokens("ask:r:a"), { openAsks: 0, pendingApprovals: 0 });
});

const SAMPLE_PAYLOADS: { [K in StateMachineEventKind]: { [key: string]: unknown } } = {
  "lead:state_change": { phase: "replying", inactive: true },
  "lead:tool_activity": { toolKind: "edit", runningSubagents: 2 },
  "lead:turn_done": { phase: "idle" },
  "lead:error": { failures: 1 },
  "lead:permission_wait": { openAsks: 1, pendingApprovals: 2 },
  "rail:other_session": { pendingApprovals: 0, failures: 1, completions: 3, activeSessions: 2 },
  "ui:window_mode": { windowMode: "scene-front" },
  "ui:scroll": { scrollVelocity: 12.5 },
  "ui:pointer": { hover: "composer" },
  "ui:idle": { idleMs: 45000 },
  "messenger:unread": { unreadCount: 4 },
  "timer:tick": { dtMs: 250 },
};

test("sanitizeEvent strips unlisted keys per kind and redacts prose", () => {
  for (const kind of Object.keys(EVENT_PAYLOAD_KEYS) as StateMachineEventKind[]) {
    const payload = SAMPLE_PAYLOADS[kind];
    const raw = {
      kind, atMs: 1000, title: SECRET, token: "perm:" + SECRET,
      payload: { ...payload, message: SECRET + " prose", file: SECRET + " contents", token: "ask:r:" + SECRET },
    };
    const event = sanitizeEvent(raw);
    assert.deepEqual(event, { kind, atMs: 1000, payload }, kind);
    assert.deepEqual(Object.keys(event!.payload), [...EVENT_PAYLOAD_KEYS[kind]]);
    assert.equal(JSON.stringify(event).includes(SECRET), false, kind);
  }
});

test("sanitizeEvent rejects unknown kinds and wrong-typed fields, defaults missing ones", () => {
  assert.equal(sanitizeEvent({ kind: "lead:chat", atMs: 1, payload: {} }), null);
  assert.equal(sanitizeEvent({ kind: "toString", atMs: 1, payload: {} }), null);
  assert.equal(sanitizeEvent({ kind: "lead:error", atMs: NaN, payload: {} }), null);
  assert.equal(sanitizeEvent({ kind: "lead:error", atMs: 1, payload: [] }), null);
  assert.equal(sanitizeEvent({ kind: "lead:error", atMs: 1, payload: { failures: "3" } }), null);
  assert.equal(sanitizeEvent({ kind: "lead:state_change", atMs: 1, payload: { phase: "chatting" } }), null);
  assert.equal(sanitizeEvent({ kind: "ui:scroll", atMs: 1, payload: { scrollVelocity: Infinity } }), null);
  assert.equal(sanitizeEvent({ kind: "ui:window_mode", atMs: 1, payload: { windowMode: "Menu Full" } }), null);
  assert.equal(sanitizeEvent(null), null);
  assert.deepEqual(sanitizeEvent({ kind: "lead:state_change", atMs: 1 }),
    { kind: "lead:state_change", atMs: 1, payload: { phase: "idle", inactive: false } });
  assert.deepEqual(sanitizeEvent({ kind: "ui:scroll", atMs: 2, payload: { scrollVelocity: 900 } }),
    { kind: "ui:scroll", atMs: 2, payload: { scrollVelocity: 100 } });
  assert.deepEqual(sanitizeEvent({ kind: "lead:tool_activity", atMs: 3, payload: { runningSubagents: -2, toolKind: "mcp" } }),
    { kind: "lead:tool_activity", atMs: 3, payload: { toolKind: "mcp", runningSubagents: 0 } });
});
