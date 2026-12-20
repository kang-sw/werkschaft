import { SPAWN_PRESET_IDS } from "./spawn.ts";
import { test } from "node:test";
import assert from "node:assert/strict";
import {
  buildContext, CATALOG_MAX, COUNT_MAX, localHour, normalizeRelayTokens, sanitizeEvent, timeOfDay, TIMESTAMP_MAX,
} from "./dto.ts";
import { BRAIN_PHASES, EVENT_PAYLOAD_KEYS, INPUT_SOURCES, INPUT_SURFACES, VOICE_STAGES } from "./types.ts";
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
    catalog: { clips: ["wave_v2"], expressions: ["happy"], gestures: [], stickers: [], particles: [...SPAWN_PRESET_IDS] },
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
    assert.deepEqual(ctx.catalog, { clips: [], expressions: [], gestures: [], stickers: [], particles: [...SPAWN_PRESET_IDS] });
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

test("buildContext emits ui.utcClock only for replay clocks and derives timeOfDay from UTC then", () => {
  const clockMs = Date.UTC(2026, 0, 15, 10, 0, 0);
  const replay = buildContext({ ui: { clockMs, utcClock: true } });
  assert.equal(replay.ui.utcClock, true, "the replay context carries the flag for worker-local builtin guards");
  assert.equal(replay.ui.timeOfDay, timeOfDay(new Date(clockMs).getUTCHours()));
  const ordinary = buildContext({ ui: { clockMs } });
  assert.equal(ordinary.ui.utcClock, undefined);
  assert.ok(!Object.hasOwn(ordinary.ui, "utcClock"), "ordinary contexts keep their exact ui shape");
  assert.equal(ordinary.ui.timeOfDay, timeOfDay(localHour(clockMs)));
  const flaggedFalse = buildContext({ ui: { clockMs, utcClock: false } });
  assert.ok(!Object.hasOwn(flaggedFalse.ui, "utcClock"), "only an explicit true marks a replay clock");
});

test("normalizeRelayTokens counts ask and approval tokens only", () => {
  assert.deepEqual(normalizeRelayTokens(["ask:r1:a", "ask:r1:b", "ask:r1:a", "perm:r2", "session.error:r1:k", "ask:", 5]),
    { openAsks: 2, pendingApprovals: 1 });
  assert.deepEqual(normalizeRelayTokens(new Set(["perm:a", "perm:b"])), { openAsks: 0, pendingApprovals: 2 });
  assert.deepEqual(normalizeRelayTokens("ask:r:a"), { openAsks: 0, pendingApprovals: 0 });
});

const SAMPLE_PAYLOADS: { [K in StateMachineEventKind]: { [key: string]: unknown } } = {
  "brain:phase": { prev: "idle", next: "working", runningSubagents: 0, runningExecJobs: 0 },
  "lead:state_change": { phase: "replying", inactive: true },
  "lead:tool_activity": { toolKind: "edit", runningSubagents: 2 },
  "lead:turn_done": { phase: "idle" },
  "lead:error": { failures: 1 },
  "lead:permission_wait": { openAsks: 1, pendingApprovals: 2 },
  "rail:other_session": { pendingApprovals: 0, failures: 1, completions: 3, activeSessions: 2 },
  "ui:window_mode": { windowMode: "scene-front" },
  "ui:scroll": { scrollVelocity: 12.5 },
  "ui:pointer": { hover: "composer", action: "hover", knock: { kind: "knock_startle", count: 1 } },
  "ui:idle": { idleMs: 45000 },
  "user:voice_activity": { active: true, stage: "recording", source: "browser", surface: "main-composer" },
  "user:typing_activity": { active: true, lastTypedMs: 1000, source: "desktop", surface: "whiteboard" },
  "messenger:unread": { unreadCount: 4 },
  "alert:fired": { urgency: "alarm", activeCount: 2 },
  "alert:dismissed": { activeCount: 1 },
  "alarm:state": { armedCount: 3 },
  "messenger:open": {},
  "messenger:close": {},
  "messenger:read": { unreadCount: 0 },
  "ui:route_change": { routeKind: "convo" },
  "ui:focus_change": { focused: true },
  "session:compacted": {},
  "session:streaming": {},
  "mail:sent": {},
  "mail:received": {},
  "daemon:reloaded": {},
  "user:message_send": { surface: "companion-messenger" },
  "brain:state": { state: "work_start" },
  "session:switch": { changed: true },
  "clip:mark": { clip: "laptop_swap", mark: "trough", timeSec: 0.62 },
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

test("buildContext omits ctx.input unless an object is given and enforces privacy allowlist", () => {
  for (const input of [undefined, null, "SECRET", 42, ["voice"]]) {
    const ctx = buildContext({ input });
    assert.equal("input" in ctx, false);
    assert.equal(ctx.input, undefined);
  }
  const inherited = Object.create({ input: { voice: { active: true, stage: "recording" } } });
  assert.equal("input" in buildContext(inherited), false);

  assert.deepEqual(buildContext({ input: {} }).input, {
    voice: { active: false, stage: "idle", source: "none", surface: "none" },
    typing: { active: false, lastTypedMs: 0, source: "none", surface: "none" },
  });

  const protoVoice = Object.create({ active: true, stage: "recording", source: "browser", surface: "main-composer" });
  const now = new Date(2026, 11, 6, 16, 30).getTime();
  const sanitized = buildContext({
    input: {
      voice: {
        active: "yes",
        stage: "invalid-stage",
        source: "cli",
        surface: "terminal",
        transcript: SECRET + " spoken words",
        audio: [1, 2, 3],
      },
      typing: {
        active: true,
        lastTypedMs: now,
        source: "desktop",
        surface: "companion-messenger",
        draft: SECRET + " typed prose",
      },
      extra: SECRET,
    },
  });
  assert.deepEqual(sanitized.input, {
    voice: { active: false, stage: "idle", source: "none", surface: "none" },
    typing: { active: true, lastTypedMs: now, source: "desktop", surface: "companion-messenger" },
  });
  assert.equal(JSON.stringify(sanitized).includes(SECRET), false);
  assert.deepEqual(structuredClone(sanitized), sanitized);
  assert.deepEqual(buildContext({ input: { voice: protoVoice } }).input?.voice, {
    active: false, stage: "idle", source: "none", surface: "none",
  });

  for (const stage of VOICE_STAGES) {
    for (const source of INPUT_SOURCES) {
      for (const surface of INPUT_SURFACES) {
        const ctx = buildContext({
          input: {
            voice: { active: true, stage, source, surface },
            typing: { active: 1, lastTypedMs: -5, source, surface },
          },
        });
        assert.deepEqual(ctx.input, {
          voice: { active: true, stage, source, surface },
          typing: { active: false, lastTypedMs: 0, source, surface },
        });
      }
    }
  }

  assert.equal(buildContext({ input: { typing: { lastTypedMs: 1234.9 } } }).input?.typing.lastTypedMs, 1234);
  assert.equal(buildContext({ input: { typing: { lastTypedMs: 1e20 } } }).input?.typing.lastTypedMs, TIMESTAMP_MAX);
  for (const bad of [NaN, Infinity, -Infinity, "1000", null]) {
    assert.equal(buildContext({ input: { typing: { lastTypedMs: bad } } }).input?.typing.lastTypedMs, 0);
  }
});

test("sanitizeEvent validates user:voice_activity and user:typing_activity strictly", () => {
  assert.deepEqual(sanitizeEvent({ kind: "user:voice_activity", atMs: 10 }), {
    kind: "user:voice_activity",
    atMs: 10,
    payload: { active: false, stage: "idle", source: "none", surface: "none" },
  });
  assert.deepEqual(sanitizeEvent({ kind: "user:typing_activity", atMs: 20 }), {
    kind: "user:typing_activity",
    atMs: 20,
    payload: { active: false, lastTypedMs: 0, source: "none", surface: "none" },
  });

  const now = new Date(2026, 11, 6, 16, 30).getTime();
  assert.deepEqual(
    sanitizeEvent({
      kind: "user:voice_activity",
      atMs: 30,
      payload: { active: true, stage: "transcribing", source: "browser", surface: "whiteboard", transcript: SECRET },
    }),
    {
      kind: "user:voice_activity",
      atMs: 30,
      payload: { active: true, stage: "transcribing", source: "browser", surface: "whiteboard" },
    },
  );
  assert.deepEqual(
    sanitizeEvent({
      kind: "user:typing_activity",
      atMs: 40,
      payload: { active: true, lastTypedMs: now, source: "desktop", surface: "main-composer", text: SECRET },
    }),
    {
      kind: "user:typing_activity",
      atMs: 40,
      payload: { active: true, lastTypedMs: now, source: "desktop", surface: "main-composer" },
    },
  );
  assert.deepEqual(
    sanitizeEvent({ kind: "user:typing_activity", atMs: 41, payload: { lastTypedMs: -25 } }),
    { kind: "user:typing_activity", atMs: 41, payload: { active: false, lastTypedMs: 0, source: "none", surface: "none" } },
  );
  assert.deepEqual(
    sanitizeEvent({ kind: "user:typing_activity", atMs: 42, payload: { lastTypedMs: 1e20 } }),
    { kind: "user:typing_activity", atMs: 42, payload: { active: false, lastTypedMs: TIMESTAMP_MAX, source: "none", surface: "none" } },
  );
  assert.deepEqual(
    sanitizeEvent({ kind: "user:typing_activity", atMs: 43, payload: { lastTypedMs: 99.8 } }),
    { kind: "user:typing_activity", atMs: 43, payload: { active: false, lastTypedMs: 99, source: "none", surface: "none" } },
  );

  for (const badPayload of [
    { active: "true" },
    { active: 1 },
    { stage: "listening" },
    { stage: 2 },
    { source: "cli" },
    { surface: "terminal" },
  ]) {
    assert.equal(sanitizeEvent({ kind: "user:voice_activity", atMs: 50, payload: badPayload }), null);
  }
  for (const badPayload of [
    { active: "yes" },
    { lastTypedMs: "1000" },
    { lastTypedMs: NaN },
    { lastTypedMs: Infinity },
    { lastTypedMs: -Infinity },
    { source: "other" },
    { surface: "other" },
  ]) {
    assert.equal(sanitizeEvent({ kind: "user:typing_activity", atMs: 51, payload: badPayload }), null);
  }
});

test("buildContext omits ctx.brain unless an object is given and enforces strict allowlist", () => {
  for (const brain of [undefined, null, "SECRET", 42, ["working"]]) {
    const ctx = buildContext({ brain });
    assert.equal("brain" in ctx, false);
    assert.equal(ctx.brain, undefined);
  }
  const inherited = Object.create({ brain: { phase: "working", runningSubagents: 2, runningExecJobs: 1 } });
  assert.equal("brain" in buildContext(inherited), false);

  assert.deepEqual(buildContext({ brain: {} }).brain, {
    phase: "idle", runningSubagents: 0, runningExecJobs: 0,
  });

  const protoBrain = Object.create({ phase: "working", runningSubagents: 2, runningExecJobs: 3 });
  assert.deepEqual(buildContext({ brain: protoBrain }).brain, {
    phase: "idle", runningSubagents: 0, runningExecJobs: 0,
  });

  const sanitized = buildContext({
    lead: { phase: "thinking", runningSubagents: 5 },
    brain: {
      phase: "waiting_subagent",
      runningSubagents: 2.9,
      runningExecJobs: 1e9,
      replyId: SECRET + "-rid",
      title: SECRET + " title",
      prompt: () => SECRET,
    },
  });
  assert.deepEqual(sanitized.brain, {
    phase: "waiting_subagent",
    runningSubagents: 2,
    runningExecJobs: COUNT_MAX,
  });
  assert.equal(sanitized.lead.phase, "thinking");
  assert.equal(sanitized.lead.runningSubagents, 5);
  assert.equal(JSON.stringify(sanitized).includes(SECRET), false);
  assert.deepEqual(structuredClone(sanitized), sanitized);

  for (const phase of BRAIN_PHASES) {
    assert.deepEqual(
      buildContext({ brain: { phase, runningSubagents: -3, runningExecJobs: 1.8 } }).brain,
      { phase, runningSubagents: 0, runningExecJobs: 1 },
    );
  }
  for (const bad of [NaN, Infinity, -Infinity, "2", null]) {
    const ctx = buildContext({ brain: { phase: "thinking", runningSubagents: bad, runningExecJobs: bad } });
    assert.deepEqual(ctx.brain, { phase: "idle", runningSubagents: 0, runningExecJobs: 0 });
  }
});

test("sanitizeEvent validates brain:phase strictly and clamps counts", () => {
  assert.deepEqual(sanitizeEvent({ kind: "brain:phase", atMs: 10 }), {
    kind: "brain:phase",
    atMs: 10,
    payload: { prev: "idle", next: "idle", runningSubagents: 0, runningExecJobs: 0 },
  });
  assert.deepEqual(
    sanitizeEvent({
      kind: "brain:phase",
      atMs: 20,
      payload: {
        prev: "working",
        next: "bg_job",
        runningSubagents: -2,
        runningExecJobs: 1e9,
        replyId: SECRET,
        title: SECRET,
      },
    }),
    {
      kind: "brain:phase",
      atMs: 20,
      payload: { prev: "working", next: "bg_job", runningSubagents: 0, runningExecJobs: COUNT_MAX },
    },
  );
  assert.deepEqual(
    sanitizeEvent({
      kind: "brain:phase",
      atMs: 21,
      payload: { prev: "bg_job", next: "waiting_subagent", runningSubagents: 3.7, runningExecJobs: 2.2 },
    }),
    {
      kind: "brain:phase",
      atMs: 21,
      payload: { prev: "bg_job", next: "waiting_subagent", runningSubagents: 3, runningExecJobs: 2 },
    },
  );
  for (const badPayload of [
    { prev: "thinking" },
    { next: "tool" },
    { prev: 1 },
    { next: null },
    { runningSubagents: "1" },
    { runningSubagents: NaN },
    { runningSubagents: Infinity },
    { runningExecJobs: "2" },
    { runningExecJobs: -Infinity },
    { runningExecJobs: null },
  ]) {
    assert.equal(sanitizeEvent({ kind: "brain:phase", atMs: 30, payload: badPayload }), null);
  }
});
