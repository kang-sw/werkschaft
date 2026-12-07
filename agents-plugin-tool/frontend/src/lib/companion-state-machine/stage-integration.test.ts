import { SPAWN_PRESET_IDS } from "./spawn.ts";
// Stage integration of the state machine: the classic runner's inject() and
// the fire() wrapper in dashboard-companion-state-machine.js, loaded in a vm
// beside the real scenario runner. The parity test drives the wrapped runner
// with the shipped reference script and asserts it plays exactly what the
// plain classic runner plays.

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
const LIB = { createClassicTranslator, URGENT_CLASSIC_KINDS, urgentClassicKinds, shouldDropScriptIntent };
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

// the fire() wrapper ----------------------------------------------------------

test("wrapper: urgent kinds fire classically at once; the script still sees them, its intent is discarded", async () => {
  const { C } = realm();
  const S = stageOf(C);
  const host = fakeHost(() => ({ intent: { id: "steal", priority: 55, steps: [{ ms: 9000, gesture: "wave" }] } }));
  C.stateMachine.wrapRunner(S, S.runner, { lib: LIB, host, table: TABLE });
  for (const kind of ["ask.open", "session.error", "session.celebrate", "subagent.done", "mail.recv"]) {
    S.runner.clear();
    S.runner.fire(kind, 100, GUARDS);
    const id = playingOf(S.runner)?.id;
    await flush();
    assert.equal(playingOf(S.runner)?.id, id, kind + " keeps the classic beat");
    if (id) assert.ok(Number(TABLE[id]!.priority) > 55, kind + " played an urgent scenario: " + id);
    else assert.ok(["subagent.done", "mail.recv"].includes(kind), kind + " is a host cue");
  }
  assert.deepEqual(host.events.map(ev => ev.kind),
    ["lead:permission_wait", "lead:error", "lead:turn_done", "lead:tool_activity", "messenger:unread"]);
  S.runner.clear();
  S.runner.fire("user.drag", 200, GUARDS);
  assert.equal(playingOf(S.runner).id, "drag_dangle");
  assert.equal(host.events.length, 5, "user.drag has no event");
});

test("wrapper: passthrough kinds are unchanged and never reach the script", () => {
  const { C } = realm();
  const S = stageOf(C);
  const plain = C.scenarioRunner();
  const host = fakeHost(() => ({ intent: { id: "x", priority: 55, gesture: "wave" } }));
  C.stateMachine.wrapRunner(S, S.runner, { lib: LIB, host, table: TABLE });
  for (const kind of ["user.poke", "mail.send", "session.compacted", "route.switch", "user.typing", "session.streaming", "unknown.kind"]) {
    S.runner.clear();
    plain.clear();
    S.runner.fire(kind, 1000, GUARDS);
    plain.fire(kind, 1000, GUARDS);
    assert.deepEqual(playingOf(S.runner), playingOf(plain), kind);
  }
  assert.equal(host.events.length, 0);
});

test("wrapper: null, fallback and a timed-out call replay the original fire() with the original args", async () => {
  for (const reply of [{ intent: null }, { intent: null, fallback: true }, { intent: { id: "late", gesture: "wave" }, fallback: true }]) {
    const { C } = realm();
    const S = stageOf(C);
    const calls = spyFire(S.runner);
    C.stateMachine.wrapRunner(S, S.runner, { lib: LIB, host: fakeHost(() => reply), table: TABLE });
    const guards = { ...GUARDS, idleMs: 7 };
    const signal = { source: "frame", token: "tok" };
    S.runner.fire("session.replying", 500, guards, signal);
    assert.equal(S.runner.ruleBeat(), null, "nothing plays before the script answers");
    guards.idleMs = 999;
    await flush();
    assert.equal(calls.length, 1);
    const [kind, now, passed, sig] = calls[0];
    assert.equal(kind, "session.replying");
    assert.equal(now, 500);
    assert.deepEqual({ ...passed }, { ...GUARDS, idleMs: 7 }, "the guards as they were at fire time");
    assert.equal(sig, signal);
    assert.deepEqual(playingOf(S.runner)?.id, "working_tatata");
    assert.equal(playingOf(S.runner).start, 500);
  }
});

test("wrapper: a validated intent is injected at the fire time; speech and wake follow an accepted beat", async () => {
  const { C } = realm();
  const S = stageOf(C);
  const calls = spyFire(S.runner);
  const spoken: Any[] = [];
  let woke = 0;
  const host = fakeHost(() => ({ intent: { id: "script_wave", priority: 20, speech: "hi", steps: [{ ms: 300, gesture: "wave" }, { ms: 200, expression: "happy" }] } }));
  C.stateMachine.wrapRunner(S, S.runner, { lib: LIB, host, table: TABLE, speak: (text: string, ms: number) => { spoken.push([text, ms]); return true; }, wake: () => { woke++; } });
  S.runner.fire("session.thinking", 700, GUARDS);
  await flush();
  assert.equal(calls.length, 0, "no classic fire");
  assert.deepEqual(playingOf(S.runner), { id: "script_wave", priority: 20, start: 700, steps: [{ ms: 300, gesture: "wave" }, { ms: 200, expression: "happy" }] });
  assert.deepEqual(spoken, [["hi", 500]]);
  assert.equal(woke, 1);
  assert.deepEqual(host.events[0], { kind: "lead:state_change", atMs: 700, payload: { phase: "thinking", inactive: false } });
});

test("wrapper: top-level beat fields, durationMs and a clip that maps to a clip-v2 gesture", async () => {
  const { C } = realm();
  const S = stageOf(C);
  const intents = [
    { id: "flat", priority: 3, expression: "happy", durationMs: 450 },
    { id: "clip", priority: 3, clip: "bow", durationMs: 300 },
    { id: "clip_unknown", priority: 3, clip: "nope", pose: "stand" },
  ];
  const host = fakeHost(() => ({ intent: intents.shift() }));
  C.stateMachine.wrapRunner(S, S.runner, { lib: LIB, host, table: TABLE, clipKeys: new Set(["bow"]) });
  const steps: Any[] = [];
  for (let i = 0; i < 3; i++) {
    S.runner.clear();
    S.runner.fire("session.thinking", i * 10, GUARDS);
    await flush();
    steps.push(playingOf(S.runner).steps);
  }
  assert.deepEqual(steps, [[{ ms: 450, expression: "happy" }], [{ ms: 300, gesture: "bow" }], [{ ms: 1000, pose: "stand" }]]);
});

test("wrapper: the urgent posture guard drops a script intent and keeps classic behavior", async () => {
  for (const posture of [{ activity: "permission" }, { activity: "error" }, { activity: "idle", alert: true }]) {
    const { C } = realm();
    const S = stageOf(C);
    S.posture = { activity: posture.activity };
    if (posture.alert) { S.now = 100; S.alertUntil = 9100; }
    const calls = spyFire(S.runner);
    C.stateMachine.wrapRunner(S, S.runner, { lib: LIB, host: fakeHost(() => ({ intent: { id: "script", priority: 55, gesture: "wave" } })), table: TABLE });
    S.runner.fire("session.replying", 100, GUARDS);
    await flush();
    assert.equal(calls.length, 1, posture.activity + ": classic fire instead");
    assert.equal(playingOf(S.runner).id, "working_tatata");
  }
});

test("wrapper: directed (62) beats are not displaced by script intents", async () => {
  const { C } = realm();
  const S = stageOf(C);
  C.stateMachine.wrapRunner(S, S.runner, { lib: LIB, host: fakeHost(() => ({ intent: { id: "script", priority: 55, gesture: "wave" } })), table: TABLE });
  assert.equal(S.runner.direct([{ ms: 3000, expression: "happy" }], 0, 3000, "puppet"), true);
  S.runner.fire("session.thinking", 100, GUARDS);
  await flush();
  assert.equal(S.runner.tick(150).entry.id, "puppet");
  assert.equal(S.runner.acceptsDirect(), true);
});

test("wrapper: a speech-only intent stays silent under a directed beat and speaks on a free stage", async () => {
  const { C } = realm();
  const S = stageOf(C);
  const spoken: Any[] = [];
  C.stateMachine.wrapRunner(S, S.runner, { lib: LIB, host: fakeHost(() => ({ intent: { id: "quip", priority: 55, speech: "psst", durationMs: 400 } })), table: TABLE, speak: (text: string) => { spoken.push(text); return true; } });
  assert.equal(S.runner.direct([{ ms: 3000, expression: "happy" }], 0, 3000, "puppet"), true);
  S.runner.fire("session.thinking", 100, GUARDS);
  await flush();
  assert.deepEqual(spoken, [], "silent while the puppet beat holds the stage");
  assert.equal(S.runner.tick(150).entry.id, "puppet");
  S.runner.clear();
  S.runner.fire("session.thinking", 200, GUARDS);
  await flush();
  assert.deepEqual(spoken, ["psst"]);
});

test("wrapper: reset/clear and a finished reply drop an in-flight answer; unwrap restores the runner", async () => {
  const { C } = realm();
  const S = stageOf(C);
  const wrapped = S.runner;
  const original = { fire: wrapped.fire, reset: wrapped.reset, clear: wrapped.clear, endReply: wrapped.endReply };
  const wrap = C.stateMachine.wrapRunner(S, S.runner, { lib: LIB, host: fakeHost(() => ({ intent: null })), table: TABLE });
  S.runner.fire("session.replying", 0, GUARDS);
  S.runner.endReply();
  await flush();
  assert.equal(S.runner.ruleBeat(), null, "the reply ended before the classic beat would have played");
  S.runner.fire("session.idle", 10, GUARDS);
  S.runner.reset();
  await flush();
  assert.equal(S.runner.ruleBeat(), null, "reset drops it");
  S.runner.fire("session.idle", 20, GUARDS);
  S.runner = C.scenarioRunner();
  await flush();
  assert.equal(S.runner.ruleBeat(), null, "a replaced runner is gone");
  assert.notEqual(wrapped.fire, original.fire);
  wrap.unwrap();
  assert.deepEqual({ fire: wrapped.fire, reset: wrapped.reset, clear: wrapped.clear, endReply: wrapped.endReply }, original);
});

test("wrapper: a host that is not active leaves every kind on the classic path", () => {
  const { C } = realm();
  const S = stageOf(C);
  const host = fakeHost(() => ({ intent: { id: "x", gesture: "wave" } }));
  host.setStatus("loading");
  C.stateMachine.wrapRunner(S, S.runner, { lib: LIB, host, table: TABLE });
  S.runner.fire("session.replying", 0, GUARDS);
  assert.equal(playingOf(S.runner).id, "working_tatata", "synchronously");
  assert.equal(host.events.length, 0);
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
  assert.deepEqual(host.events.at(-1).payload, { unreadCount: 2 });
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

test("attach: no wrapping without a usable script or with the built-in engine preferred", () => {
  const lastGood = { id: "p", rev: "r", manifest: {}, stateMachine: { path: "state-machine.js", bytes: 9, error: "bad" } };
  const { C: probe } = realm();
  assert.equal(probe.stateMachine.eligible(lastGood), true, "a broken disk copy still serves the last good script");
  const cases: Array<[string, Any, { [key: string]: string }, string | undefined]> = [
    ["no script", { id: "p", rev: "r", manifest: {} }, {}, undefined],
    ["missing script", { id: "p", rev: "r", manifest: {}, stateMachine: { path: "state-machine.js", bytes: 0, missing: true } }, {}, undefined],
    ["script error", { id: "p", rev: "r", manifest: {}, stateMachine: { path: "state-machine.js", bytes: 0, error: "bad" } }, {}, undefined],
    ["built-in preferred", { id: "p", rev: "r", manifest: {}, stateMachine: { path: "state-machine.js", bytes: 9 } },
      { "ws.companion.stateMachine.builtin.p": "1" }, "builtin"],
  ];
  for (const [label, pack, storage, status] of cases) {
    const { C } = realm(storage);
    const S = stageOf(C);
    const fire = S.runner.fire;
    C.stateMachine.attach(S, pack);
    assert.equal(S.runner.fire, fire, label);
    assert.equal(S.node.dataset["stateMachine"], status, label);
    assert.equal(C.stateMachine.eligible(pack), label === "built-in preferred", label);
  }
});

// parity ---------------------------------------------------------------------

let referenceLoads = 0;
async function loadReference(): Promise<StateMachineModule> {
  return import(REFERENCE_URL.href + "?instance=" + ++referenceLoads);
}

type Step = { kind: string; at: number; idleMs?: number; token?: string; clear?: boolean };

function parityScript(): Step[] {
  const steps: Step[] = [];
  let at = 0;
  const add = (kind: string, gap: number, extra: Partial<Step> = {}) => { at += gap; steps.push({ kind, at, ...extra }); };
  for (const kind of Object.keys(CLASSIC_EVENT_MAP)) add(kind === "subagent.done" ? "subagent.spawn" : kind, 50, { idleMs: 46000, clear: true });
  add("subagent.done", 50, { clear: true });
  for (const kind of Object.keys(CLASSIC_EVENT_MAP)) add(kind === "subagent.done" ? "subagent.spawn" : kind, 3000, { idleMs: 46000 });
  add("session.idle", 6000);
  add("session.idle", 1000, { clear: true });
  add("idle.long", 3999, { idleMs: 45000, clear: true });
  add("idle.long", 1001, { idleMs: 90000 });
  add("session.replying", 10);
  add("session.idle", 2000);
  add("subagent.spawn", 100);
  add("subagent.spawn", 499, { clear: true });
  add("subagent.spawn", 1, { clear: true });
  add("subagent.done", 100);
  add("ask.open", 10, { token: "ask:r:1" });
  add("session.replying", 10);
  add("ask.open", 899, { token: "perm:r" });
  add("session.error", 10);
  add("session.thinking", 10);
  add("session.celebrate", 3000);
  add("global.session_done", 10);
  add("global.session_done", 2000, { clear: true });
  add("mail.recv", 10);
  add("mail.recv", 10);
  add("session.replying", 3000);
  add("session.replying", 10);
  add("session.tool", 10);
  add("session.idle", 6000);
  return steps;
}

test("parity: with the reference script the wrapped runner plays what the classic runner plays", async () => {
  const reference = await loadReference();
  const { C, clock } = realm();
  const plain = C.scenarioRunner();
  const S = stageOf(C);
  const table = mergeScenarioTable(TABLE, undefined);
  const classicCalls = spyFire(S.runner);
  const wrap = C.stateMachine.wrapRunner(S, S.runner, { lib: LIB, host: moduleHost(reference), table });
  // The host's 250 ms ticker seeds the script's counters before the first event.
  reference.tick(250, buildContext(wrap.ctx()));
  let compared = 0, scripted = 0;
  for (const step of parityScript()) {
    clock.hour = 12;
    if (step.clear) { plain.clear(); S.runner.clear(); }
    const guards = { ...GUARDS, idleMs: step.idleMs ?? 0 };
    const signal = step.token ? { source: "rail", token: step.token } : undefined;
    plain.fire(step.kind, step.at, { ...guards }, signal);
    const before = classicCalls.length;
    S.runner.fire(step.kind, step.at, { ...guards }, signal);
    await flush();
    reference.tick(250, buildContext(wrap.ctx()));
    const want = playingOf(plain), got = playingOf(S.runner);
    assert.deepEqual(got, want, step.kind + " @" + step.at);
    if (want) compared++;
    // The script, not the classic fallback, chose a beat that started now.
    if (want && want.start === step.at && classicCalls.length === before) scripted++;
  }
  assert.ok(compared >= 30, "compared " + compared);
  assert.ok(scripted >= 10, "script-chosen beats " + scripted);
});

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

  // Classic user.typing remains passthrough and never reaches the script host.
  S.runner.fire("user.typing", 100, GUARDS);
  plain.fire("user.typing", 100, GUARDS);
  await flush();
  assert.deepEqual(playingOf(S.runner), playingOf(plain));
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
