import assert from "node:assert/strict";
import test from "node:test";
import { readFileSync } from "node:fs";
import { createContext, runInContext, runInNewContext } from "node:vm";
import { createClassicTranslator, URGENT_CLASSIC_KINDS, urgentClassicKinds } from "./classic-map.ts";
import { shouldDropScriptIntent } from "./intent.ts";
import { translateUpdateClassic, createLiveSignals } from "./live-signals.ts";
import { mergeScenarioTable } from "./builtin.ts";
import { scriptCatalog } from "./catalog.ts";
import { createLiveMemory } from "./live-memory.ts";

const assets = new URL("../../../../internal/wsdashboard/assets/", import.meta.url);
const STATE_MACHINE_PARTS = [
  "dashboard-companion-state-machine.js",
  "dashboard-companion-state-machine-recovery.js",
  "dashboard-companion-state-machine-lifecycle.js",
  "dashboard-companion-state-machine-host.js",
];
const source = (name: string) => (name === "dashboard-companion-state-machine.js" ? STATE_MACHINE_PARTS : [name])
  .map(file => readFileSync(new URL(file, assets), "utf8")).join("");
const lib = { createClassicTranslator, URGENT_CLASSIC_KINDS, urgentClassicKinds, shouldDropScriptIntent, translateUpdateClassic };

test("clip-less directed beats keep script base ownership and directed expression/gaze", async t => {
  let started!: () => void;
  const ready = new Promise<void>(resolve => { started = resolve; });
  const host = {
    onDiagnostic() {}, state: () => ({ status: "active" }), contract: () => "update", isUpdateActive: () => true,
    queueEvent() {}, onMixerState: () => () => {}, onSwapLaptop: () => () => {}, setPaused() {},
    async load() { return { status: "active" }; },
    startUpdateTicker() { started(); return () => {}; }, dispose() {},
  };
  const testLib = { ...lib, mergeScenarioTable, scriptCatalog, createLiveSignals, createLiveMemory,
    createSandboxHost: () => host, bindLiveProducers: () => () => {} };
  const C: any = {};
  const context = createContext({ window: { WsCompanion: C, WsCompanionBuiltins: { scenarios: {}, fx: {} } }, testLib, Date, console, performance,
    fetch: async () => ({ ok: true, text: async () => "export function update() {}" }) });
  for (const name of ["clip-v2", "scenarios", "state-machine-input", "state-machine"]) {
    runInContext(source("dashboard-companion-" + name + ".js")
      .replace('import("/s/companion-state-machine.mjs")', "Promise.resolve(testLib)"), context);
  }
  const runner = { hooks: {}, fire() {}, reset() {}, clear() {}, endReply() {} };
  const pack = { id: "ownership", rev: "one", stateMachine: { bytes: 1 }, manifest: {} };
  const S = { runner, model: pack, now: 1,
    mixerState: { base: { clip: "laptop_steady" }, expression: "focused", gaze: "desk" } };
  t.after(() => C.stateMachine.detach());
  C.stateMachine.attach(S, pack);
  await ready;
  S.mixerState = { base: { clip: "laptop_steady" }, expression: "focused", gaze: "desk" };
  assert.equal(C.stateMachine.isUpdateActive(), true);
  for (const directed of [{ quip: "hi" }, { expression: "happy", gaze: "camera" }]) {
    assert.equal(C.stateMachine.scriptOwnsBase(S, directed), true);
    const passive = { pose: "stand", expression: "idle", gaze: "cursor", ...directed };
    const composed = C.stateMachine.composeBeat(S, passive, { entry: { priority: 62 }, beat: directed });
    assert.equal(composed.expression, "focused");
    assert.equal(composed.gaze, directed.gaze ?? "desk");
  }
  const directed = { gesture: "wave", expression: "happy", gaze: "camera" };
  assert.equal(C.clipV2.hasDirectedClip(pack, directed), true);
  assert.equal(C.stateMachine.scriptOwnsBase(S, directed), false);
  const composed = C.stateMachine.composeBeat(S, directed, { entry: { priority: 62 }, beat: directed });
  assert.equal(composed.expression, "happy");
  assert.equal(composed.gaze, "camera");
  assert.equal(C.stateMachine.scriptOwnsBase(S, { gesture: "unresolved" }), true);
});

test("update wrapper queues urgent, passthrough and ordinary triggers without classic replays; fallback is reversible", () => {
  const fired: string[] = [], events: any[] = [];
  let active = true;
  const runner = { hooks: {} as any, fire(kind: string) { fired.push(kind); }, reset() {}, clear() {}, endReply() {} };
  const S = { runner, now: 1, posture: { activity: "permission" }, alertUntil: 9999 };
  const C: any = {};
  runInNewContext(source("dashboard-companion-scenarios.js") + source("dashboard-companion-state-machine-input.js") + source("dashboard-companion-state-machine.js"), { window: { WsCompanion: C, WsCompanionBuiltins: { scenarios: {}, fx: {} } }, Date, console, performance });
  C.stateMachine.wrapRunner(S, runner, { lib, host: {
    state: () => ({ status: "active" }), contract: () => "update", isUpdateActive: () => active,
    queueEvent: (ev: any) => events.push(ev),
    onEvent: () => { throw Error("legacy call under update"); },
  }, table: {} });
  for (const kind of ["ask.open", "session.error", "session.replying", "session.compacted", "session.streaming", "mail.send"]) runner.fire(kind);
  assert.deepEqual(fired, []);
  assert.deepEqual(events.map(e => e.kind), ["lead:permission_wait", "lead:error", "lead:state_change", "session:compacted", "session:streaming", "mail:sent"]);
  active = false;
  runner.fire("session.error");
  assert.deepEqual(fired, []);
  active = true;
  runner.fire("session.error");
  assert.deepEqual(fired, []);
});

test("update reflex emits only metadata and arms no procedural lease, preserving directed hold", () => {
  const gestures: string[] = [], events: any[] = [];
  const C: any = { stateMachine: {
    isUpdateActive: () => true,
    reportSignal: (kind: string, payload: unknown) => events.push(JSON.parse(JSON.stringify({ kind, payload }))),
  }};
  runInNewContext(source("dashboard-companion-reflex.js"), {
    window: { WsCompanion: C }, setTimeout: () => 1, clearTimeout() {},
  });
  C.reflex.setTriggerHandler((name: string) => gestures.push(name));
  C.reflex.onCommand({ gesture: "phone_pickup", seq: 1 });
  C.reflex.onUserSend();
  C.reflex.onBrainState({ kind: "brain_idle", seq: 2 });
  assert.deepEqual(gestures, []);
  assert.deepEqual(events, [
    { kind: "user:message_send", payload: { surface: "companion-messenger" }},
    { kind: "brain:state", payload: { state: "idle" }},
  ]);
  assert.equal(C.reflex.debugState().puppeteerHoldActive, true);
});

test("live attachment wires desired state, visibility, switches and marks through the rig and releases them on detach", async () => {
  const events: any[] = [], paused: boolean[] = [], states: any[] = [], flags: boolean[] = [], commits: number[] = [];
  let active = true, mixerListener: any, swapListener: any, switchCallback: any, markCallback: any;
  let tickerCtx: any, tickerEpoch: any, stopped = 0;
  let ready!: () => void;
  const started = new Promise<void>(resolve => { ready = resolve; });
  const fakeHost = {
    onDiagnostic() {},
    state: () => ({ status: "active" }), contract: () => "update", isUpdateActive: () => active,
    queueEvent(ev: any) { events.push(ev); return true; },
    onMixerState(fn: any) { mixerListener = fn; return () => { mixerListener = null; }; },
    onSwapLaptop(fn: any) { swapListener = fn; return () => { swapListener = null; }; },
    setPaused(value: boolean) { paused.push(value); },
    async load() { return { status: "active" }; },
    startUpdateTicker(getCtx: any, _onState: any, getEpoch: any) {
      tickerCtx = getCtx; tickerEpoch = getEpoch; ready(); return () => { stopped++; };
    },
    dispose() { mixerListener = null; swapListener = null; },
  };
  const testLib = {
    ...lib, mergeScenarioTable, scriptCatalog, createLiveSignals, createLiveMemory,
    createSandboxHost: () => fakeHost,
    bindLiveProducers: () => () => { stopped++; },
  };
  const rig = {
    setUpdatePathActive(value: boolean) { flags.push(value); },
    setMixerState(value: any) { states.push(value); },
    setSessionSwitchCallback(fn: any) { switchCallback = fn; },
    setClipMarkCallback(fn: any) { markCallback = fn; },
    commitLaptopSwap(epoch: number) { commits.push(epoch); },
    getCoLeadState: () => null,
  };
  const runner = { hooks: {} as any, fire() {}, reset() {}, clear() {}, endReply() {} };
  const pack = { id: "fixture", rev: "one", stateMachine: { bytes: 1 }, manifest: {} };
  const S: any = { runner, rig, model: pack, doc: { hidden: false }, vrmRailVisible: true };
  const C: any = {};
  const importText = 'import("/s/companion-state-machine.mjs")';
  const code = source("dashboard-companion-scenarios.js") + source("dashboard-companion-state-machine-input.js") + source("dashboard-companion-state-machine.js");
  assert.ok(code.includes(importText));
  runInNewContext(code.replace(importText, "Promise.resolve(testLib)"), {
    testLib, window: { WsCompanion: C, WsCompanionBuiltins: { scenarios: {}, fx: {} } }, Date, console, performance,
    fetch: async () => ({ ok: true, text: async () => "export function update() {}" }),
    queueMicrotask,
  });
  C.stateMachine.reportMetadata({ alerts: { activeCount: 2 } });
  C.stateMachine.attach(S, pack);
  await started;
  assert.equal(flags.at(-1), true);
  assert.equal(tickerCtx().alerts.activeCount, 2);
  assert.equal(tickerCtx().pendingLaptopSwap, false);
  assert.equal(tickerEpoch(), 0);
  const desired = { base: null, expression: "happy", gaze: { target: "dir", x: 0.5, y: -0.3, weight: 1 } };
  mixerListener(desired);
  assert.equal(S.mixerState, desired);
  assert.equal(states.at(-1), desired);
  const passive = { pose: "stand", expression: "neutral", gaze: "desk" };
  const beat = C.stateMachine.composeBeat(S, passive, null);
  assert.equal(beat.expression, "happy");
  assert.deepEqual(beat.gaze, desired.gaze);
  assert.equal(C.stateMachine.composeBeat(S, passive, null), beat);
  const directed = { ...passive, expression: "angry" };
  assert.equal(C.stateMachine.composeBeat(S, directed, { entry: { priority: 62 }, beat: directed }).expression, "happy");
  C.stateMachine.reportBrain({ phase: "working", runningSubagents: 1 });
  switchCallback(true);
  markCallback("trough", "swap", 0.2, 1);
  assert.deepEqual(events.map(e => e.kind), ["brain:phase", "session:switch", "clip:mark"]);
  swapListener(9);
  assert.deepEqual(commits, [9]);
  S.characterHidden = true;
  C.stateMachine.syncVisibility(S);
  assert.equal(paused.at(-1), true);
  C.stateMachine.detach();
  assert.equal(C.stateMachine.isUpdateActive(), false);
  assert.equal(switchCallback, null);
  assert.equal(markCallback, null);
  assert.equal(mixerListener, null);
  assert.equal(swapListener, null);
  assert.equal(stopped, 2);
});
