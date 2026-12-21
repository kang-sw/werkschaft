import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import { BEAT_FIELDS, createBuiltinEngine, mergeScenarioTable } from "./builtin.ts";
import type { BuiltinEngine } from "./builtin.ts";
import { CLASSIC_EVENT_MAP, createClassicTranslator } from "./classic-map.ts";
import type { ClassicTranslator } from "./classic-map.ts";
import { buildContext } from "./dto.ts";
import { validateIntent } from "./intent.ts";
import type {
  BuiltinScenarioTable, CompanionIntent, CompanionIntentStep, StateMachineContext, StateMachineEvent, StateMachineModule,
} from "./types.ts";

const ASSETS = new URL("../../../../internal/wsdashboard/assets/", import.meta.url);
const BUILTINS_SRC = readFileSync(new URL("dashboard-companion-builtins.js", ASSETS), "utf8");
const SCENARIOS_SRC = readFileSync(new URL("dashboard-companion-scenarios.js", ASSETS), "utf8");
const REFERENCE_URL = new URL("companion/state-machine/reference.js", ASSETS);

/** The built-in table, read the way the daemon's director reads it: the JSON after the assignment marker. */
function builtins(): { scenarios: BuiltinScenarioTable; fx: unknown } {
  const marker = "window.WsCompanionBuiltins = ";
  assert.ok(BUILTINS_SRC.includes(marker));
  return JSON.parse(BUILTINS_SRC.slice(BUILTINS_SRC.indexOf(marker) + marker.length).trim().replace(/;$/, ""));
}
const TABLE = builtins().scenarios;
const CUE_IDS = new Set(["subagent_dispatch", "subagent_return", "mail_send", "mailbox_bonk"]);
const CUE_KINDS = new Map([["subagent.spawn", "agent_spawn"], ["subagent.done", "agent_done"], ["mail.send", "mail_sent"], ["mail.recv", "mail_new"]]);
function assertCue(runner: ClassicRunner, kind: string, now: number) {
  const pops: Array<{id: string; at: string}> = [];
  runner.cue(kind, now, {}, cue => pops.push({...cue}));
  assert.deepEqual(pops, [{id: CUE_KINDS.get(kind), at: "laptop"}]);
}

type ClassicRunner = {
  cue(kind: string, now: number, state: object, onCue: (cue: {id: string; at: string}) => void): void;
};

/**
 * Loads the real classic scenarioRunner (dashboard-companion-scenarios.js)
 * in a vm context with the minimal companion helpers it reads and a Date
 * whose getHours() is under the test's control.
 */
function classicRunner(overrides: BuiltinScenarioTable | undefined, clock: { hour: number }): ClassicRunner {
  const C: { [key: string]: unknown } = {
    own: (o: { [key: string]: unknown } | undefined, k: string) => (o && Object.hasOwn(o, k) ? o[k] : undefined),
    record: (v: unknown) => !!v && typeof v === "object" && !Array.isArray(v),
    timingId: (v: unknown) => typeof v === "string" && /^[a-z\d_-]{1,64}$/i.test(v),
    clamp: (x: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, x)),
  };
  class FakeDate { getHours() { return clock.hour; } }
  runInNewContext(SCENARIOS_SRC, { window: { WsCompanion: C, WsCompanionBuiltins: builtins() }, Date: FakeDate });
  return (C["scenarioRunner"] as (o?: BuiltinScenarioTable) => ClassicRunner)(overrides);
}

/** A beat as the stage consumes it: ms plus the beat vocabulary, from a plain-JSON copy. */
function project(beat: { [key: string]: unknown }): CompanionIntentStep {
  const plain = JSON.parse(JSON.stringify(beat));
  const step: { [key: string]: unknown } = { ms: plain.ms };
  for (const field of BEAT_FIELDS) if (plain[field] !== undefined) step[field] = plain[field];
  return step as CompanionIntentStep;
}

/** Expected beats from the table by the runner's rule: { ...data, ...step } or one durationMs beat. */
function expectedSteps(id: string, table = TABLE): CompanionIntentStep[] {
  const data = table[id]! as { [key: string]: unknown } & { steps?: Array<{ [key: string]: unknown }> };
  const beats = data.steps?.map(step => ({ ...data, ...step })) || [{ ...data, ms: data["durationMs"] ?? 1000 }];
  return beats.map(project);
}

function clockAt(hour: number): number {
  return new Date(2026, 11, 2, hour, 30).getTime();
}

function ctxOf(tr: ClassicTranslator, hour = 12): StateMachineContext {
  const c = tr.counters();
  return buildContext({
    lead: { runningSubagents: c.runningSubagents, openAsks: c.openAsks },
    rail: { pendingApprovals: c.pendingApprovals, failures: c.failures, completions: c.completions },
    messenger: { unreadCount: c.unreadCount },
    ui: { clockMs: clockAt(hour) },
  });
}

function event(kind: StateMachineEvent["kind"], atMs: number, payload: { [key: string]: unknown }): StateMachineEvent {
  return { kind, atMs, payload } as StateMachineEvent;
}

// (a) selection -------------------------------------------------------------

test("every built-in scenario is selected with its beats, id and native priority", () => {
  const ctx = buildContext({ ui: { clockMs: clockAt(12) } });
  for (const [id, data] of Object.entries(TABLE)) {
    const engine = createBuiltinEngine(TABLE);
    const kinds = Array.isArray(data.on) ? data.on : [data.on!];
    for (const kind of kinds) {
      engine.reset();
      const intent = engine.selectClassic(kind, 1000, ctx);
      if (CUE_IDS.has(id)) {
        assert.equal(intent, null, id + " stays in the Studio cue vocabulary");
        assertCue(classicRunner(undefined, {hour: 12}), kind, 1000);
        continue;
      }
      assert.deepEqual(intent, { id, priority: data.priority, steps: expectedSteps(id) }, id + " on " + kind);
      const checked = validateIntent(intent, ctx.catalog);
      assert.ok(checked.ok && checked.intent, id + " validates");
      assert.equal(checked.intent!.priority, Math.min(55, data.priority!));
    }
  }
});

test("cooldown blocks a repeat until cooldownMs elapses, shared across triggers", () => {
  const engine = createBuiltinEngine(TABLE);
  const ctx = buildContext({});
  assert.equal(engine.selectClassic("session.idle", 0, ctx)?.id, "idle_roam");
  assert.equal(engine.selectClassic("idle.long", 4999, ctx), null);
  assert.equal(engine.selectClassic("session.idle", 5000, ctx)?.id, "idle_roam");
  assert.equal(engine.selectClassic("session.error", 5000, ctx)?.id, "gloom_fail");
  assert.equal(engine.selectClassic("session.error", 5999, ctx), null);
  assert.equal(engine.selectClassic("session.error", 6000, ctx)?.id, "gloom_fail");
  assert.equal(engine.selectClassic("session.replying", 5500, ctx)?.id, "working_tatata");
  assert.equal(engine.selectClassic("session.replying", 5501, ctx)?.id, "working_tatata", "no cooldown");
  engine.reset();
  assert.equal(engine.selectClassic("idle.long", 1, ctx)?.id, "idle_roam");
});

test("priority order, disabled entries, and fallback to the next candidate", () => {
  const table = mergeScenarioTable(TABLE, {
    high_idle: { on: "session.idle", priority: 40, cooldownMs: 10000, durationMs: 300, pose: "stand", expression: "happy" },
    route_switch: { disabled: true },
  });
  const engine = createBuiltinEngine(table);
  const ctx = buildContext({});
  assert.equal(engine.selectClassic("session.idle", 0, ctx)?.id, "high_idle");
  assert.equal(engine.selectClassic("session.idle", 100, ctx)?.id, "idle_roam");
  assert.equal(engine.selectClassic("session.idle", 200, ctx), null);
  assert.equal(engine.selectClassic("route.switch", 0, ctx), null);
  assert.equal(createBuiltinEngine(mergeScenarioTable(TABLE, { idle_roam: { disabled: true } })).selectClassic("idle.long", 0, ctx), null);
});

test("streak guard fires only on the Nth trigger inside the window", () => {
  const engine = createBuiltinEngine(mergeScenarioTable(TABLE, {
    error_spiral: { on: "session.error", priority: 80, when: { streak: 3, windowMs: 1000 }, durationMs: 500, pose: "stand", expression: "cry" },
  }));
  const ctx = buildContext({});
  assert.equal(engine.selectClassic("session.error", 0, ctx)?.id, "gloom_fail");
  assert.equal(engine.selectClassic("session.error", 300, ctx), null, "gloom_fail cooling down, streak 2/3");
  assert.equal(engine.selectClassic("session.error", 600, ctx)?.id, "error_spiral");
  assert.equal(engine.selectClassic("session.error", 2000, ctx)?.id, "gloom_fail", "window expired");
  assert.equal(engine.selectClassic("session.error", 2100, ctx), null);
  assert.equal(engine.selectClassic("session.error", 3500, ctx)?.id, "gloom_fail", "3 samples but spread over 1500 ms");
});

test("hourRange reads the local hour of ctx.ui.clockMs, wrapping past midnight", () => {
  const engine = createBuiltinEngine(mergeScenarioTable(TABLE, {
    night_owl: { on: "session.replying", priority: 30, when: { hourRange: [22, 5] }, durationMs: 700, expression: "half_lid" },
    office: { on: "session.replying", priority: 20, when: { hourRange: [9, 17] }, durationMs: 700, expression: "focused" },
  }));
  // atMs only moves forward: the runner's cooldown check (now - start >= 0) rejects a clock that runs backward.
  let now = 0;
  const at = (hour: number) => engine.selectClassic("session.replying", (now += 1000), buildContext({ ui: { clockMs: clockAt(hour) } }))?.id;
  for (const [hour, id] of [[23, "night_owl"], [2, "night_owl"], [5, "working_tatata"], [9, "office"], [16, "office"],
    [17, "working_tatata"], [22, "night_owl"]] as const) {
    assert.equal(at(hour), id, "hour " + hour);
  }
});

test("hourRange reads the UTC hour only for replay clocks (ui.utcClock)", () => {
  // Expectations derive from Date directly, so the test is exact in every
  // timezone; where local and UTC hours differ it proves the replay branch
  // (in a UTC timezone the two readings coincide).
  const base = Date.UTC(2026, 0, 15, 0, 0, 0);
  let clockMs = base;
  let utcHour = 0;
  for (let h = 10; h < 24; h++) {
    const ts = base + h * 3600e3;
    if (new Date(ts).getHours() !== h) { clockMs = ts; utcHour = h; break; }
    clockMs = ts; utcHour = h;
  }
  const localHour = new Date(clockMs).getHours();
  const engine = createBuiltinEngine({
    utc_only: { on: "session.replying", priority: 10, when: { hourRange: [utcHour, utcHour + 1] }, durationMs: 700, expression: "focused" },
  });
  const replayCtx = buildContext({ ui: { clockMs, utcClock: true } });
  assert.equal(replayCtx.ui.utcClock, true);
  assert.equal(engine.selectClassic("session.replying", 1000, replayCtx)?.id, "utc_only", "replay reads the UTC hour " + utcHour);
  engine.reset();
  const ordinaryCtx = buildContext({ ui: { clockMs } });
  assert.equal(ordinaryCtx.ui.utcClock, undefined, "ordinary contexts never carry the replay flag");
  assert.equal(engine.selectClassic("session.replying", 2000, ordinaryCtx)?.id ?? null,
    localHour === utcHour ? "utc_only" : null, "ordinary reads the local hour " + localHour);
});

test("step merging and the flat durationMs override follow the runner", () => {
  const merged = mergeScenarioTable(TABLE, {
    subagent_return: { fx: "sparkle", priority: 50 },
    subagent_dispatch: { prop: { id: "drone" }, durationMs: 300 },
    celebrate_done: { durationMs: 900, gesture: "point" },
    gloom_fail: { durationMs: 1500, steps: [{ ms: 200, expression: "oo" }, { ms: 300 }] },
    working_tatata: { durationMs: 2500 },
  });
  const engine = createBuiltinEngine(merged);
  const ctx = buildContext({});
  const ret = engine.selectClassic("subagent.done", 0, ctx)!;
  assert.equal(ret.priority, 50);
  assert.deepEqual(ret.steps, [{ ms: 1000, fx: "sparkle" }]);
  assert.deepEqual(engine.selectClassic("session.celebrate", 0, ctx)!.steps,
    [{ ms: 900, pose: "stand", gesture: "point", expression: "happy", fx: "sparkle", stage: "double-hop" }]);
  assert.deepEqual(engine.selectClassic("session.error", 0, ctx)!.steps, [
    { ms: 200, pose: "stand", expression: "oo", gaze: "down" },
    { ms: 300, pose: "stand", expression: "cry", gaze: "down" },
  ]);
  assert.equal(engine.selectClassic("session.replying", 0, ctx)!.steps![0]!.ms, 2500);
  // A flat duration override drops starter steps.
  const flat = createBuiltinEngine(mergeScenarioTable(TABLE, { subagent_return: { durationMs: 700 } }));
  assert.deepEqual(flat.selectClassic("subagent.done", 0, ctx)!.steps, [{ ms: 700 }]);
  // Returned steps never alias the table.
  const first = engine.selectClassic("subagent.spawn", 0, ctx)!;
  (first.steps![0]!.prop as { id: string }).id = "mutated";
  assert.equal((createBuiltinEngine(merged).selectClassic("subagent.spawn", 0, ctx)!.steps![0]!.prop as { id: string }).id, "drone");
});

test("standalone engine rejects guards missing from the DTO", () => {
  const engine = createBuiltinEngine(mergeScenarioTable(TABLE, {
    home_only: { on: "session.replying", priority: 30, when: { routeKind: "home" }, durationMs: 400, pose: "stand" },
    sit_only: { on: "session.thinking", priority: 30, when: { pose: "perched" }, durationMs: 400, pose: "stand" },
    deep_idle: { on: ["idle.long", "session.idle"], priority: 40, when: { idleMs: 90000 }, durationMs: 400, expression: "idle_doze" },
    no_ms: { on: "session.tool", priority: 5, steps: [{ pose: "stand" } as unknown as { ms: number }] },
  }));
  const ctx = buildContext({});
  assert.equal(engine.selectClassic("session.replying", 0, ctx), null);
  assert.equal(engine.selectClassic("session.thinking", 0, ctx), null);
  assert.equal(engine.selectClassic("session.idle", 0, ctx), null, "idle time unknown");
  assert.equal(engine.selectClassic("session.tool", 0, ctx), null, "unusable step timing");
  assert.equal(engine.onEvent(event("ui:idle", 0, { idleMs: 50000 }), ctx)?.id, "idle_roam");
  assert.equal(engine.onEvent(event("ui:idle", 10000, { idleMs: 95000 }), ctx)?.id, "deep_idle");
});

test("counter events invert the classic map; unseeded counters defer; tick returns null", () => {
  const engine = createBuiltinEngine(TABLE);
  const tr = createClassicTranslator();
  const spawn = tr.translate("subagent.spawn", 0)!;
  assert.equal(engine.onEvent(spawn, ctxOf(tr)), null, "no prior ctx: direction unknown");
  assert.equal(engine.tick(250, ctxOf(tr)), null);
  assert.equal(engine.onEvent(tr.translate("subagent.spawn", 1000)!, ctxOf(tr)), null);
  assertCue(classicRunner(undefined, {hour: 12}), "subagent.spawn", 1000);
  assert.equal(engine.onEvent(tr.translate("subagent.done", 2000)!, ctxOf(tr)), null);
  assertCue(classicRunner(undefined, {hour: 12}), "subagent.done", 2000);
  assert.equal(engine.onEvent(event("lead:tool_activity", 3000, { toolKind: "read", runningSubagents: 1 }), ctxOf(tr)), null, "no change");
  assert.equal(engine.onEvent(tr.translate("mail.recv", 4000)!, ctxOf(tr)), null);
  assertCue(classicRunner(undefined, {hour: 12}), "mail.recv", 4000);
  tr.sync({ unreadCount: 0 });
  engine.tick(250, ctxOf(tr));
  assert.equal(engine.onEvent(tr.translate("mail.recv", 5000)!, ctxOf(tr)), null);
  assertCue(classicRunner(undefined, {hour: 12}), "mail.recv", 5000);
  assert.equal(engine.onEvent(tr.translate("global.session_done", 6000)!, ctxOf(tr))?.id, "global_session_done");
  for (const kind of ["ui:window_mode", "ui:scroll", "ui:pointer", "timer:tick"] as const) {
    assert.equal(engine.onEvent(event(kind, 7000, {}), ctxOf(tr)), null, kind);
  }
  assert.equal(engine.onEvent(event("lead:state_change", 7000, { phase: "permission", inactive: false }), ctxOf(tr)), null);
});

// (b) builtin engine selection and runner.cue cooldowns --------------------

type Step = { classic: string; at: number; idleMs?: number; hour?: number; token?: string };

/** A deterministic sequence over every mapped classic kind, including cooldown windows. */
function parityScript(): Step[] {
  const steps: Step[] = [];
  let at = 0;
  const add = (classic: string, gap: number, extra: Partial<Step> = {}) => { at += gap; steps.push({ classic, at, ...extra }); };
  for (const kind of Object.keys(CLASSIC_EVENT_MAP)) add(kind === "subagent.done" ? "subagent.spawn" : kind, 50, { idleMs: 46000 });
  add("subagent.done", 50);
  add("session.idle", 6000);
  add("session.idle", 1000);
  add("idle.long", 3999, { idleMs: 45000 });
  add("idle.long", 1, { idleMs: 90000 });
  add("subagent.spawn", 100);
  add("subagent.spawn", 499);
  add("subagent.spawn", 1);
  add("subagent.done", 100);
  add("subagent.done", 100);
  add("subagent.done", 400);
  add("ask.open", 10, { token: "ask:r:1" });
  add("ask.open", 899, { token: "perm:r" });
  add("ask.open", 1, { token: "ask:r:2" });
  add("session.error", 10);
  add("session.error", 999);
  add("session.error", 1);
  add("session.error", 300);
  add("session.celebrate", 10);
  add("session.celebrate", 500);
  add("session.celebrate", 500);
  add("mail.recv", 10);
  add("mail.recv", 10);
  add("global.session_done", 10);
  add("global.session_done", 10);
  add("session.replying", 10);
  add("session.replying", 10);
  add("session.thinking", 10);
  add("session.tool", 10);
  return steps;
}

test("builtin engine selects across every mapped classic kind and runner.cue keeps cue cooldowns", () => {
  const clock = { hour: 12 };
  const engine = createBuiltinEngine(TABLE);
  const tr = createClassicTranslator();
  engine.tick(0, ctxOf(tr));
  const selected: string[] = [];
  for (const step of parityScript()) {
    clock.hour = step.hour ?? 12;
    const ev = tr.translate(step.classic, step.at, { idleMs: step.idleMs, token: step.token });
    assert.ok(ev, step.classic + " maps to an event");
    const got = engine.onEvent(ev, ctxOf(tr, clock.hour));
    if (got) selected.push(step.classic + "@" + step.at);
  }
  assert.deepEqual(selected, [
    "session.replying@50", "session.idle@100", "session.celebrate@250", "ask.open@300", "session.error@350",
    "global.session_done@550", "session.idle@6650", "idle.long@11650", "ask.open@12860", "ask.open@13760",
    "session.error@13770", "session.error@14770", "session.celebrate@15080", "session.celebrate@16080",
    "global.session_done@16110", "global.session_done@16120", "session.replying@16130", "session.replying@16140",
  ]);
  const cues: string[] = [], runner = classicRunner(undefined, clock);
  for (const step of parityScript()) runner.cue(step.classic, step.at, {}, cue => cues.push(cue.id + "@" + step.at));
  // Twelve cue arrivals yield nine pops: three spawn/done repeats are inside
  // their 500 ms cooldown. mail.send has no classic-map event in this fixture.
  assert.deepEqual(cues, ["agent_spawn@400", "mail_new@500", "agent_done@650", "agent_spawn@11750",
    "agent_spawn@12250", "agent_done@12350", "agent_done@12850", "mail_new@16090", "mail_new@16100"]);
});

// (c) the shipped reference script ------------------------------------------

let referenceLoads = 0;
async function loadReference(): Promise<StateMachineModule & { SCENARIOS: BuiltinScenarioTable }> {
  return import(REFERENCE_URL.href + "?instance=" + ++referenceLoads);
}

test("reference script inlines the built-in table verbatim", async () => {
  const reference = await loadReference();
  assert.deepEqual(JSON.parse(JSON.stringify(reference.SCENARIOS)), TABLE);
  const src = readFileSync(REFERENCE_URL, "utf8");
  assert.ok(Buffer.byteLength(src) < 40960, "reference.js stays under 40,960 bytes");
  assert.equal(/<\/script/i.test(src), false);
  assert.equal(/^\s*import\s/m.test(src), false, "no imports");
  const code = src.replace(/^\s*\/\/.*$/gm, "");
  assert.equal(code.includes("ctx.builtin"), false, "no ctx.builtin dependency");
});

test("reference script matches the built-in engine over every event kind and cooldown window", async () => {
  const reference = await loadReference();
  const engine: BuiltinEngine = createBuiltinEngine(TABLE);
  const tr = createClassicTranslator();
  const both = (fn: (module: StateMachineModule) => CompanionIntent | null, label: string) => {
    const want = fn(engine), got = fn(reference);
    assert.deepEqual(JSON.parse(JSON.stringify(got)), want, label);
    return want;
  };
  both(m => m.tick(250, ctxOf(tr)), "seed tick");
  let picked = 0;
  for (const step of parityScript()) {
    const ev = tr.translate(step.classic, step.at, { idleMs: step.idleMs, token: step.token })!;
    const ctx = ctxOf(tr, step.hour ?? 12);
    if (both(m => m.onEvent(ev, ctx), step.classic + " @" + step.at)) picked++;
    both(m => m.tick(250, ctx), "tick after " + step.classic);
  }
  const ctx = ctxOf(tr);
  for (const ev of [
    event("ui:window_mode", 200000, { windowMode: "menu-full" }), event("ui:scroll", 200001, { scrollVelocity: -40 }),
    event("ui:pointer", 200002, { hover: "stage" }), event("timer:tick", 200003, { dtMs: 250 }),
    event("lead:state_change", 200004, { phase: "permission", inactive: false }),
    event("lead:state_change", 200005, { phase: "error", inactive: true }),
    event("lead:tool_activity", 200006, { toolKind: "exec", runningSubagents: 4 }),
    event("lead:tool_activity", 200007, { toolKind: "exec", runningSubagents: 4 }),
    event("lead:tool_activity", 200600, { toolKind: "exec", runningSubagents: 1 }),
    event("messenger:unread", 200601, { unreadCount: 0 }),
    event("rail:other_session", 200602, { pendingApprovals: 0, failures: 0, completions: 0, activeSessions: 0 }),
    event("ui:idle", 300000, { idleMs: 45000 }),
  ]) {
    if (both(m => m.onEvent(ev, ctx), ev.kind + " @" + ev.atMs)) picked++;
  }
  assert.equal(picked, 19, "18 body selections in parityScript plus the final ui:idle at 300000");
});
