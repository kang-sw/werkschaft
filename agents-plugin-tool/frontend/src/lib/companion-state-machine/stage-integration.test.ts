import { SPAWN_PRESET_IDS } from "./spawn.ts";
// Retained classic-runner contracts and conductor input/context integration.
// Legacy intent orchestration is replaced by default-conductor host tests.

import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import { STATE_MACHINE_CHANNEL, studioCatalog } from "../companion-rig-studio-author/sm-session.ts";
import { BEAT_FIELDS, createBuiltinEngine, mergeScenarioTable } from "./builtin.ts";
import { scriptCatalog } from "./catalog.ts";
import { CLASSIC_EVENT_MAP, createClassicTranslator, URGENT_CLASSIC_KINDS, urgentClassicKinds } from "./classic-map.ts";
import { buildContext, sanitizeEvent, TIMESTAMP_MAX } from "./dto.ts";
import { shouldDropScriptIntent, validateIntent } from "./intent.ts";
import type { BuiltinScenarioTable, StateMachineModule } from "./types.ts";

const ASSETS = new URL("../../../../internal/wsdashboard/assets/", import.meta.url);
const BUILTINS_SRC = readFileSync(new URL("dashboard-companion-builtins.js", ASSETS), "utf8");
const SCENARIOS_SRC = readFileSync(new URL("dashboard-companion-scenarios.js", ASSETS), "utf8");
const STATE_MACHINE_SRC = readFileSync(new URL("dashboard-companion-state-machine.js", ASSETS), "utf8");
const REFERENCE_URL = new URL("companion/state-machine/reference.js", ASSETS);

// The vm realm's objects are loosely typed on purpose.
type Any = any;

function builtins(): { scenarios: BuiltinScenarioTable; fx: unknown } {
  const marker = "window.WsCompanionBuiltins = ";
  return JSON.parse(BUILTINS_SRC.slice(BUILTINS_SRC.indexOf(marker) + marker.length).trim().replace(/;$/, ""));
}
const TABLE = builtins().scenarios;
import { translateUpdateClassic } from "./live-signals.ts";
const LIB = { translateUpdateClassic, createClassicTranslator, URGENT_CLASSIC_KINDS, urgentClassicKinds, shouldDropScriptIntent };
const GUARDS = { routeKind: "session", pose: "stand", idleMs: 0, dragging: false };

function clockAt(hour: number): number {
  return new Date(2026, 11, 2, hour, 30).getTime();
}

/** One vm realm holding the classic runner and the stage state-machine module. */
function realm(storage: { [key: string]: string } = {}, globals: { [key: string]: unknown } = {}) {
  const C: { [key: string]: Any } = {
    own: (o: Any, k: string) => (o && Object.hasOwn(o, k) ? o[k] : undefined),
    record: (v: unknown) => !!v && typeof v === "object" && !Array.isArray(v),
    timingId: (v: unknown) => typeof v === "string" && /^[a-z\d_-]{1,64}$/i.test(v),
    clamp: (x: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, x)),
  };
  const clock = { hour: 12 };
  class FakeDate {
    static now() { return clockAt(clock.hour); }
    getHours() { return clock.hour; }
  }
  const window = {
    WsCompanion: C,
    WsCompanionBuiltins: builtins(),
    localStorage: {
      getItem: (k: string) => (Object.hasOwn(storage, k) ? storage[k] : null),
      setItem: (k: string, v: string) => { storage[k] = String(v); },
      removeItem: (k: string) => { delete storage[k]; },
    },
    dispatchEvent() { return true; },
  };
  const sandbox = { window, Date: FakeDate, console, performance, queueMicrotask, WeakSet, Set, Map, ...globals };
  runInNewContext(SCENARIOS_SRC, sandbox);
  runInNewContext(readFileSync(new URL("dashboard-companion-state-machine-input.js", ASSETS), "utf8"), sandbox);
  runInNewContext(STATE_MACHINE_SRC, sandbox);
  return { C, clock, storage };
}

/** A beat as the stage consumes it, as plain JSON of this realm. */
function project(beat: Any) {
  const plain = JSON.parse(JSON.stringify(beat));
  const step: { [key: string]: unknown } = { ms: plain.ms };
  for (const field of BEAT_FIELDS) if (plain[field] !== undefined) step[field] = plain[field];
  return step;
}

function playingOf(runner: Any) {
  const playing = runner.ruleBeat();
  if (!playing) return null;
  return JSON.parse(JSON.stringify({ id: playing.entry.id, priority: playing.entry.priority, start: playing.start, steps: playing.entry.beats.map(project) }));
}

const flush = () => new Promise(resolve => setImmediate(resolve));

type Reply = { intent: Any; fallback?: boolean };
/** A host stand-in: active, recording each forwarded event, answering from `answer`. */
function fakeHost(answer: (event: Any, ctx: Any) => Reply | Promise<Reply>) {
  const events: Any[] = [];
  let status = "active";
  return {
    events,
    queueEvent(event: Any) { events.push(JSON.parse(JSON.stringify(event))); },
    setStatus(next: string) { status = next; },
    state: () => ({ status }),
    contract: () => "legacy",
    isUpdateActive: () => false,
    async onEvent(event: Any, ctx: Any) {
      events.push(JSON.parse(JSON.stringify(event)));
      const reply = await answer(event, ctx);
      return { intent: reply.intent, fallback: !!reply.fallback, warnings: [], durationMs: 0 };
    },
  };
}

/** The real sandbox's contract over an in-process module: sanitize, build ctx, validate. */
function moduleHost(module: StateMachineModule) {
  return fakeHost((event, raw) => {
    const ctx = buildContext(raw);
    const clean = sanitizeEvent(event);
    const checked = validateIntent(clean ? module.onEvent(clean, ctx) : null, ctx.catalog);
    return checked.ok ? { intent: checked.intent } : { intent: null, fallback: true };
  });
}

function stageOf(C: Any, overrides?: BuiltinScenarioTable) {
  const runner = C.scenarioRunner(overrides);
  return { runner, posture: { activity: "idle" }, now: 0, alertUntil: 0, sessionInactive: false, activeRid: "r1", node: { dataset: {} as { [key: string]: string } } };
}

function spyFire(runner: Any) {
  const calls: Any[] = [];
  const fire = runner.fire;
  runner.fire = (...args: Any[]) => { calls.push(args); return fire(...args); };
  return calls;
}

// inject ---------------------------------------------------------------------

test("inject: plays on an empty stage, is refused below the playing priority, accepted at equal", () => {
  const { C } = realm();
  const runner = C.scenarioRunner();
  assert.equal(runner.inject([{ ms: 300, gesture: "wave" }], 0, 5, "script_wave"), true);
  assert.deepEqual(playingOf(runner), { id: "script_wave", priority: 5, start: 0, steps: [{ ms: 300, gesture: "wave" }] });
  runner.fire("session.replying", 10, GUARDS);
  assert.equal(playingOf(runner).id, "working_tatata");
  assert.equal(runner.inject([{ ms: 300, expression: "happy" }], 20, 9, "low"), false, "below working_tatata (10)");
  assert.equal(playingOf(runner).id, "working_tatata");
  assert.equal(runner.inject([{ ms: 300, expression: "happy" }], 30, 10, "equal"), true, "max(playing, directed) <= priority");
  assert.equal(playingOf(runner).id, "equal");
  assert.equal(runner.inject([], 40, 50, "empty"), false, "no beats");
  assert.equal(runner.inject([{ gesture: "wave" }], 40, 50, "no_ms"), false, "a beat without ms");
});

test("inject: hard cap at 55 keeps urgent kinds above the script band", () => {
  const { C } = realm();
  const runner = C.scenarioRunner();
  assert.equal(runner.inject([{ ms: 5000, gesture: "wave" }], 0, 1000, "greedy"), true);
  assert.equal(playingOf(runner).priority, 55);
  runner.fire("ask.open", 10, GUARDS);
  assert.equal(playingOf(runner).id, "attention_point", "65 displaces the capped script beat");
  assert.equal(runner.inject([{ ms: 300, gesture: "wave" }], 20, 1000, "again"), false, "and the script cannot take it back");
});

test("inject: a directed (62) Puppeteer beat is never displaced, and inject clears directed like fire", () => {
  const { C } = realm();
  const runner = C.scenarioRunner();
  assert.equal(runner.direct([{ ms: 2000, expression: "happy" }], 0, 2000, "directed"), true);
  assert.equal(runner.inject([{ ms: 300, gesture: "wave" }], 10, 55, "script"), false);
  assert.equal(runner.tick(20).entry.id, "directed");
  assert.equal(runner.tick(20).entry.priority, 62);
  // Once the directed beat expires, inject plays and the slot is free.
  assert.equal(runner.inject([{ ms: 300, gesture: "wave" }], 3000, 55, "script"), true);
  assert.equal(runner.tick(3010).entry.id, "script");
});

test("inject: endReply still clears an injected working_tatata", () => {
  const { C } = realm();
  const runner = C.scenarioRunner();
  assert.equal(runner.inject([{ ms: 1800, pose: "stand" }], 0, 10, "working_tatata"), true);
  runner.endReply();
  assert.equal(runner.ruleBeat(), null);
  assert.equal(runner.inject([{ ms: 1800, pose: "stand" }], 10, 10, "other"), true);
  runner.endReply();
  assert.equal(playingOf(runner).id, "other", "only working_tatata ends with the reply");
});

test("inject: records the start for cooldowns and keeps the frame/rail twin rule", () => {
  const { C } = realm();
  const runner = C.scenarioRunner();
  assert.equal(runner.inject([{ ms: 1000, pose: "stand" }], 0, 5, "idle_roam"), true);
  runner.clear();
  runner.fire("session.idle", 100, GUARDS);
  assert.equal(runner.ruleBeat(), null, "idle_roam's 5000 ms cooldown counts the injected start");
  runner.fire("session.idle", 5000, GUARDS);
  assert.equal(playingOf(runner).id, "idle_roam");
  runner.clear();
  assert.equal(runner.inject([{ ms: 1000, pose: "stand" }], 6000, 20, "twin", "session.replying", { source: "frame", token: "t" }), true);
  assert.equal(runner.inject([{ ms: 1000, pose: "stand" }], 6100, 20, "twin", "session.replying", { source: "rail", token: "t" }), false,
    "the rail twin of a frame signal inside 300 ms does not restart it");
});

test("wrapper: ctx counters follow the stage's unread count and rail tally, down to 0", async () => {
  const { C } = realm();
  const S: Any = stageOf(C);
  let rail: { openAsks: number; pendingApprovals: number } | null = null;
  S.railEvents = { counts: () => rail };
  const host = fakeHost(() => ({ intent: null }));
  const wrap = C.stateMachine.wrapRunner(S, S.runner, { lib: LIB, host, table: TABLE });
  S.unreadCount = 2;
  rail = { openAsks: 3, pendingApprovals: 1 };
  S.runner.fire("mail.recv", 0, GUARDS);
  await flush();
  assert.deepEqual(host.events.find((e: Any) => e.kind === "messenger:unread").payload, { unreadCount: 2 });
  let ctx = wrap.ctx();
  assert.deepEqual([ctx.messenger.unreadCount, ctx.lead.openAsks, ctx.rail.pendingApprovals], [2, 3, 1]);
  S.unreadCount = 0;
  rail = { openAsks: 0, pendingApprovals: 0 };
  ctx = wrap.ctx();
  assert.deepEqual([ctx.messenger.unreadCount, ctx.lead.openAsks, ctx.rail.pendingApprovals], [0, 0, 0], "read and resolved state decrements");
  // A new ask announced before the rail read reflects it still counts once.
  S.runner.fire("ask.open", 10, GUARDS, { token: "ask:r1:7" });
  await flush();
  assert.deepEqual(host.events.at(-1).payload, { openAsks: 1, pendingApprovals: 0 });
  assert.equal(wrap.ctx().lead.openAsks, 0, "the next rail read wins");
});

test("rail counts: the stage's live open asks and approvals, falling back to 0", () => {
  const C: Any = { clamp: (x: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, x)), mix: (a: number) => a };
  runInNewContext(readFileSync(new URL("dashboard-companion-stage-signals.js", ASSETS), "utf8"), { window: { WsCompanion: C } });
  const snapshot = (...rows: Array<[string, { asks?: string; approval?: boolean; ended?: boolean }]>) => ({
    querySelectorAll: () => rows.map(([rid, x]) => ({
      dataset: { rid, asks: x.asks ?? "", busy: "", active: "" },
      matches: () => !!x.ended,
      hasAttribute: (key: string) => key === "data-ap" && !!x.approval,
      querySelector: () => null,
      closest: () => null,
    })),
  });
  const rail = C.railSignals();
  assert.equal(rail.counts(), null, "no tally before the first read");
  rail.read(snapshot(["a", { asks: "3 4" }], ["b", { approval: true, asks: "9" }], ["c", { approval: true }]), "a", true);
  assert.deepEqual({ ...rail.counts() }, { openAsks: 3, pendingApprovals: 2 });
  rail.read(snapshot(["a", { asks: "4" }], ["b", {}], ["c", { ended: true, approval: true }]), "a", false);
  assert.deepEqual({ ...rail.counts() }, { openAsks: 1, pendingApprovals: 0 });
  rail.read(snapshot(["a", {}], ["b", {}]), "a", false);
  assert.deepEqual({ ...rail.counts() }, { openAsks: 0, pendingApprovals: 0 });
});

test("fetchScript: a non-script rev bump answers 409 and the read follows the current rev", async () => {
  const urls: string[] = [];
  let current = "r2";
  const fetch = async (url: string) => {
    urls.push(url);
    const rev = new URL(url, "http://x").searchParams.get("rev");
    if (rev !== current) {
      const stale = { "X-Companion-Current-Rev": current };
      return { ok: false, status: 409, headers: { get: (k: string) => (stale as Any)[k] ?? null }, text: async () => "" };
    }
    return { ok: true, status: 200, headers: { get: () => null }, text: async () => "export default {}" };
  };
  const { C } = realm({}, { fetch });
  assert.deepEqual({ ...await C.stateMachine.fetchScript("p", "r1") }, { text: "export default {}", rev: "r2" });
  assert.deepEqual(urls, ["/api/companion/packs/p/state-machine?rev=r1", "/api/companion/packs/p/state-machine?rev=r2"]);
  // A pack that keeps changing gives up after three reads instead of looping.
  urls.length = 0;
  let n = 0;
  const churn = async (url: string) => { current = "c" + ++n; return fetch(url); };
  const { C: C2 } = realm({}, { fetch: churn });
  await assert.rejects(C2.stateMachine.fetchScript("p", "r1"), /kept changing/);
  assert.equal(urls.length, 3);
});

test("the channel and preference names are one contract across the stage, Settings and Rig Studio", () => {
  const { C } = realm();
  const settings = readFileSync(new URL("dashboard-settings-companion-packs.js", ASSETS), "utf8");
  assert.equal(C.stateMachine.CHANNEL, STATE_MACHINE_CHANNEL);
  assert.ok(settings.includes("var SM_CHANNEL = " + JSON.stringify(C.stateMachine.CHANNEL) + ";"));
  assert.ok(settings.includes("var SM_PREF = " + JSON.stringify(C.stateMachine.PREF) + ";"));
});

test("the stage and Rig Studio build the intent catalog through one builder", () => {
  const table = { a: { on: "x", expression: "smirk", steps: [{ ms: 1, gesture: "nod" }] } } as unknown as BuiltinScenarioTable;
  const clipCatalog = { actions: { wave: {} }, sentinels: { idle: {} } };
  assert.deepEqual(studioCatalog(clipCatalog, { expressionMap: { joy: {} } }, table),
    scriptCatalog({ clipCatalog, expressions: ["joy"] }, table));
  assert.deepEqual(scriptCatalog({ clipCatalog, expressions: ["joy"], gestures: ["bow"] }, table),
    { clips: ["wave", "idle"], expressions: ["joy", "smirk"], gestures: ["bow", "nod"], stickers: [], particles: [...SPAWN_PRESET_IDS] });
});

// parity ---------------------------------------------------------------------

let referenceLoads = 0;
async function loadReference(): Promise<StateMachineModule> {
  return import(REFERENCE_URL.href + "?instance=" + ++referenceLoads);
}

test("wrapper: classic user.typing passthrough stays isolated while user:voice_activity and user:typing_activity flow through moduleHost", async () => {
  const { C } = realm();
  const S = stageOf(C);
  const plain = C.scenarioRunner();
  const seen: Array<{ kind: string; payload: unknown; input: unknown }> = [];
  const host = moduleHost({
    onEvent(event, ctx) {
      seen.push({ kind: event.kind, payload: event.payload, input: ctx.input });
      if (event.kind === "user:voice_activity" && event.payload.stage === "recording") {
        return { id: "voice_listen", priority: 25, steps: [{ ms: 500, pose: "stand", expression: "oo" }] };
      }
      if (event.kind === "user:typing_activity" && event.payload.active) {
        return { id: "typing_focus", priority: 20, expression: "focused", durationMs: 400 };
      }
      return null;
    },
    tick() { return null; },
  });
  C.stateMachine.wrapRunner(S, S.runner, { lib: LIB, host, table: TABLE });

  // A classic typing signal is not a direct input activity event.
  S.runner.fire("user.typing", 100, GUARDS);
  plain.fire("user.typing", 100, GUARDS);
  await flush();
  assert.equal(playingOf(S.runner), null);
  assert.equal(seen.length, 0);

  // Built-in engine ignores the new T0 additive events gracefully.
  const builtin = createBuiltinEngine(TABLE);
  const voiceRes = await host.onEvent(
    {
      kind: "user:voice_activity",
      atMs: 200,
      payload: { active: true, stage: "recording", source: "browser", surface: "main-composer", transcript: "SECRET" },
    },
    {
      input: {
        voice: { active: true, stage: "recording", source: "browser", surface: "main-composer", transcript: "SECRET" },
        typing: { active: false, lastTypedMs: 1e20, source: "bad", surface: "bad", draft: "SECRET" },
      },
    },
  );
  assert.deepEqual(voiceRes.intent, { id: "voice_listen", priority: 25, steps: [{ ms: 500, pose: "stand", expression: "oo" }] });
  assert.equal(builtin.onEvent(sanitizeEvent({ kind: "user:voice_activity", atMs: 200 })!, buildContext({})), null);

  const typingRes = await host.onEvent(
    {
      kind: "user:typing_activity",
      atMs: 300,
      payload: { active: true, lastTypedMs: 1234.8, source: "desktop", surface: "whiteboard", text: "SECRET" },
    },
    { input: { typing: { active: true, lastTypedMs: 1234.8, source: "desktop", surface: "whiteboard" } } },
  );
  assert.deepEqual(typingRes.intent, { id: "typing_focus", priority: 20, expression: "focused", durationMs: 400 });
  assert.equal(builtin.onEvent(sanitizeEvent({ kind: "user:typing_activity", atMs: 300 })!, buildContext({})), null);

  assert.equal(seen.length, 2);
  assert.equal(JSON.stringify(seen).includes("SECRET"), false);
  assert.deepEqual(seen[0]!.input, {
    voice: { active: true, stage: "recording", source: "browser", surface: "main-composer" },
    typing: { active: false, lastTypedMs: TIMESTAMP_MAX, source: "none", surface: "none" },
  });
  assert.deepEqual(seen[1]!.payload, { active: true, lastTypedMs: 1234, source: "desktop", surface: "whiteboard" });
  assert.equal(S.runner.inject(voiceRes.intent!.steps!, 200, voiceRes.intent!.priority!, voiceRes.intent!.id!), true);
  assert.equal(playingOf(S.runner).id, "voice_listen");
});

test("wrapper: brain:phase and ctx.brain flow through moduleHost while built-in and reference ignore them", async () => {
  const { C } = realm();
  const S = stageOf(C);
  const seen: Array<{ kind: string; payload: unknown; brain: unknown; leadPhase: string }> = [];
  const host = moduleHost({
    onEvent(event, ctx) {
      if (event.kind === "brain:phase") {
        seen.push({ kind: event.kind, payload: event.payload, brain: ctx.brain, leadPhase: ctx.lead.phase });
        return { id: "brain_phone", priority: 25, steps: [{ ms: 400, pose: "stand", expression: "focused" }] };
      }
      return null;
    },
    tick() { return null; },
  });
  C.stateMachine.wrapRunner(S, S.runner, { lib: LIB, host, table: TABLE });

  const builtin = createBuiltinEngine(TABLE);
  const reference = await loadReference();
  const brainEvent = sanitizeEvent({
    kind: "brain:phase",
    atMs: 400,
    payload: { prev: "idle", next: "working", runningSubagents: 0, runningExecJobs: 0, secret: "SECRET" },
  })!;
  assert.equal(builtin.onEvent(brainEvent, buildContext({ brain: { phase: "working", runningSubagents: 0, runningExecJobs: 0 } })), null);
  assert.equal(reference.onEvent(brainEvent, buildContext({ brain: { phase: "working", runningSubagents: 0, runningExecJobs: 0 } })), null);

  const res = await host.onEvent(
    {
      kind: "brain:phase",
      atMs: 500,
      payload: { prev: "working", next: "bg_job", runningSubagents: -1, runningExecJobs: 2.9, replyId: "SECRET" },
    },
    {
      lead: { phase: "idle", runningSubagents: 0 },
      brain: { phase: "bg_job", runningSubagents: -1, runningExecJobs: 2.9, title: "SECRET" },
    },
  );
  assert.deepEqual(res.intent, { id: "brain_phone", priority: 25, steps: [{ ms: 400, pose: "stand", expression: "focused" }] });
  assert.equal(seen.length, 1);
  assert.deepEqual(seen[0], {
    kind: "brain:phase",
    payload: { prev: "working", next: "bg_job", runningSubagents: 0, runningExecJobs: 2 },
    brain: { phase: "bg_job", runningSubagents: 0, runningExecJobs: 2 },
    leadPhase: "idle",
  });
  assert.equal(JSON.stringify(seen).includes("SECRET"), false);
});
