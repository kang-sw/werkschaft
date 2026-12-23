import assert from "node:assert/strict";
import test from "node:test";
import { readFileSync } from "node:fs";
import { runInNewContext, runInContext } from "node:vm";
import { createRequire } from "node:module";
import * as lib from "./index.ts";
import { createLiveMemory } from "./live-memory.ts";
import * as engine from "../../companion-clip-v2.ts";

type Any = any;
const assets = new URL("../../../../internal/wsdashboard/assets/", import.meta.url);
const STATE_MACHINE_PARTS = ["state-machine", "state-machine-recovery", "state-machine-lifecycle", "state-machine-host"];
const source = (name: string) => (name === "state-machine" ? STATE_MACHINE_PARTS : [name])
  .map(part => readFileSync(new URL("dashboard-companion-" + part + ".js", assets), "utf8")).join("");
const plain = (value: Any) => JSON.parse(JSON.stringify(value));
const rawSpawn = { id: "palm", kind: "particle", assetId: "sparkle", anchor: ["midpoint", "palm_l", "palm_r"], offset: [.1, .2, .3], scale: 2, ttlMs: 1234 };
const catalog = lib.scriptCatalog({ stickers: { heart: {} }, gestures: ["wave"] }, {});
function checked(raw: Any) {
  const result = lib.validateIntent(raw, catalog);
  assert.equal(result.ok, true);
  return result.ok ? result.intent : null;
}

function realm() {
  const C: Any = {
    own: (o: Any, k: string) => o && Object.hasOwn(o, k) ? o[k] : undefined,
    record: (v: Any) => !!v && typeof v === "object" && !Array.isArray(v),
    timingId: (v: Any) => typeof v === "string" && /^[a-z\d_-]{1,64}$/i.test(v),
    clamp: (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, v)),
  };
  const globals: Any = { window: { WsCompanion: C }, Date, console, performance, AbortController, queueMicrotask };
  runInNewContext(source("builtins"), globals);
  runInNewContext(source("scenarios"), globals);
  runInNewContext(source("state-machine-input"), globals);
  runInNewContext(source("state-machine"), globals);
  return { C, globals };
}

test("runner hook reports direct and each advance only after acceptance", () => {
  const { C } = realm();
  const r = C.scenarioRunner();
  const seen: Any[] = [];
  r.hooks.onStep = (beat: Any, record: Any) => seen.push([beat, record.entry]);
  r.fire("custom", 0, {});
  assert.equal(seen.length, 0);
  assert.equal(r.direct([], 0, 1000), false);
  assert.equal(seen.length, 0);
  assert.equal(r.direct([{ ms: 10, gesture: "wave" }, { ms: 10, expression: "happy" }], 0, 1000), true);
  assert.equal(seen.length, 1);
  r.tick(10);
  assert.equal(seen.length, 2);
  assert.equal(seen[0][1], seen[1][1]);
  r.tick(11);
  assert.equal(seen.length, 2);
  assert.equal(r.direct([{ ms: 100 }], 11, 1000), true);
  assert.equal(seen.length, 3);
});

test("live producer queues every clip mark for the conductor and detaches its rig callback", async () => {
  const { C, globals } = realm();
  let ready!: () => void;
  const started = new Promise<void>(resolve => { ready = resolve; });
  let mark: Any;
  const batches: Any[] = [], clears: string[] = [];
  const host = {
    contract: () => "update",
    onDiagnostic() {}, onMixerState() {}, onSwapLaptop() {},
    queueEvent(ev: Any) { batches.push(ev); },
    setPaused() {},
    async load(options: Any) {
      assert.deepEqual(plain(options.ctx.catalog.stickers), ["heart"]);
      assert.equal(options.ctx.catalog.particles.length, 14);
      return { status: "active" };
    },
    startUpdateTicker() { ready(); return () => {}; }, dispose() {},
  };
  const testLib = { ...lib, createLiveMemory, createSandboxHost: () => host, bindLiveProducers: () => () => {} };
  runInNewContext(source("state-machine").replace('import("/s/companion-state-machine.mjs")', "Promise.resolve(testLib)"),
    { ...globals, testLib, fetch: async () => ({ ok: true, text: async () => "" }) });
  const runner = C.scenarioRunner();
  const pack = { id: "p", rev: "r", manifest: { stickers: { heart: {} } }, stateMachine: { bytes: 1 } };
  const S: Any = { runner, model: pack, now: 0, rig: {
    setClipMarkCallback(fn: Any) { mark = fn; }, clearSpawns(reason: string) { clears.push(reason); },
  } };
  C.stateMachine.attach(S, pack);
  await started;
  mark("one", "wave", .1, 1); mark("two", "wave", .2, 1);
  assert.equal(batches.filter(e => e.kind === "clip:mark").length, 2);
  C.stateMachine.detach();
  assert.equal(mark, null);
  assert.equal(clears.at(-1), "sm");
});

test("runtime spawn sink receives full shape once per id/seq and explicit Studio callbacks retain precedence; scrub marks stay silent", async () => {
  const { C, globals } = realm();
  for (const name of ["vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-clip", "clip-v2", "vrm-spawn"]) runInNewContext(source(name), globals);
  const clip = { schema: "ws-companion-clip/v2", key: "wave", dur: 1, steps: [["at", .1], ["mark", "clap"]] };
  C.loadClipEngine = async () => engine;
  globals.fetch = async () => ({ ok: true, status: 200, text: async () => JSON.stringify(clip) });
  for (const explicit of [false, true]) {
    const emitted: Any[] = [], sink: Any[] = [], marks: Any[] = [], diagnostics: string[] = [];
    const rt = C.clipV2.createRuntime({}, undefined, { onSpawn: explicit ? (e: Any) => emitted.push(e) : undefined,
      onDiagnostic: (message: string) => diagnostics.push(message) });
    rt.setSpawnSink((e: Any) => sink.push(e));
    rt.setMarkCallback((...args: Any[]) => marks.push(args));
    await rt.warm();
    const raw = { base: { clip: "std:motion/wave", seq: 1 }, spawns: [{ ...rawSpawn, seq: 1 }] };
    const checkedState = lib.validateMixerState(raw, catalog);
    assert.equal(checkedState.ok, true);
    assert.ok(checkedState.ok);
    const state = checkedState.state;
    assert.ok(state && !("fallback" in state));
    rt.setMixerState(state);
    await new Promise<void>(resolve => setImmediate(resolve));
    rt.sync(); rt.frame(.2, { anchor() {} }, { scrub: true });
    assert.equal(marks.length, 0, "scrubbing forwards no marks");
    rt.setMixerState(state); rt.sync(); rt.frame(.01, { anchor() {} });
    const delivered = explicit ? emitted : sink;
    assert.equal(delivered.length, 1);
    assert.deepEqual(plain(delivered[0]), state!.spawns![0]);
    assert.equal((explicit ? sink : emitted).length, 0);
    rt.setMixerState({ ...state, spawns: [{ ...state!.spawns![0], seq: 2 }] });
    rt.sync(); rt.frame(.01, { anchor() {} });
    assert.equal(delivered.length, 2);
    // Returning to a source with a lower sequence must pass after authority reset.
    rt.setMixerState(null);
    rt.setMixerState(state);
    rt.sync(); rt.frame(.01, { anchor() {} });
    assert.equal(delivered.length, 3, "null authority reset clears the spawn watermark");
    assert.equal(delivered.at(-1).seq, 1);
    assert.deepEqual(diagnostics, []);
    const previousMarks = marks.length;
    rt.setMixerState({ ...state, base: { ...state.base, seq: 2 } });
    rt.sync(); rt.frame(.2, { anchor() {} });
    assert.equal(marks.length, previousMarks + 1, "ordinary playback forwards marks");
    rt.dispose();
  }
});

// Renderer behavior is covered by internal/wsdashboard/frontend-companion-vrm-spawn.test.js;
// this pins the seam the stage integration relies on.
test("spawn renderer keeps the fixed API and stays inert without THREE or a warmed rig", () => {
  const { C, globals } = realm();
  runInNewContext(source("vrm-spawn"), globals);
  const owner = () => "base";
  const spawner = C.vrmSpawn.create({ getOwner: owner, getThree: () => null, anchorInto: () => false });
  assert.deepEqual(Object.keys(spawner).sort(),
    ["active", "animating", "clear", "debugState", "dispose", "frame", "fromMixer", "pop", "ready", "reset", "setSuspended", "spawn"]);
  for (let i = 0; i < 25; i++) spawner.spawn([{ ...rawSpawn, id: String(i) }], owner);
  spawner.fromMixer({ ...rawSpawn, seq: 1 });
  assert.equal(spawner.pop({ id: "sparkle" }), null);
  const before = spawner.debugState();
  assert.equal(before.received, 26);
  assert.equal(before.live, 0);
  for (let i = 0; i < 100; i++) spawner.frame(.016);
  assert.deepEqual(spawner.debugState(), before);
  assert.equal(spawner.animating(), false);
  assert.equal(spawner.active(), false);
  spawner.clear("sm"); spawner.reset(); spawner.dispose(); spawner.spawn(rawSpawn, owner);
  assert.equal(spawner.debugState().disposed, true);
  assert.equal(spawner.debugState().received, 26);
});

test("classic scenario projection carries spawn entries with isolated copies", () => {
  const entries = checked({ spawn: rawSpawn })!.spawn!;
  const table = { custom: { on: "session.idle", spawn: entries, durationMs: 100, priority: 1 } };
  const builtin = lib.createBuiltinEngine(table);
  const event = lib.sanitizeEvent({ kind: "lead:state_change", atMs: 1, payload: { phase: "idle" } })!;
  const answer = builtin.onEvent(event, lib.buildContext({}));
  assert.deepEqual(lib.scenarioSteps(table.custom)![0]!.spawn, entries);
  if (answer?.steps?.[0]?.spawn) assert.notEqual(answer.steps[0].spawn, entries);
});

test("VRM rig supplies the lazy resolver, cached script-base owner, cadence and cleanup delegations", () => {
  const require = createRequire(import.meta.url);
  const { loadCompanion } = require("../../../../internal/wsdashboard/testdata/companion-vrm-test-support.cjs");
  const { C, context } = loadCompanion();
  runInContext(source("vrm-spawn"), context);
  let deps: Any, sink: Any, disposed = 0, resets = 0, animating = false;
  const delivered: Any[] = [], clears: string[] = [];
  const create = C.vrmSpawn.create;
  C.vrmSpawn.create = (incoming: Any) => {
    deps = incoming;
    const stub = create(incoming);
    return { ...stub, fromMixer(e: Any) { delivered.push(e); },
      animating: () => animating, reset() { resets++; }, dispose() { disposed++; },
      clear(reason: string) { clears.push(reason); } };
  };
  C.clipV2 = { createRuntime: () => ({ setSpawnSink(fn: Any) { sink = fn; }, setMixerState() {}, dispose() {} }) };
  const rig = C.makeVrmRig({ id: "p" });
  assert.equal(deps.getThree(), undefined);
  assert.equal(deps.getScene(), null);
  assert.equal(deps.getCamera(), null);
  assert.equal(deps.getPack().id, "p");
  assert.equal(deps.anchorInto("head", {}, {}), false, "lazy clip rig absent before engine warm-up");
  assert.equal(deps.getOwner(), null);
  const base = { clip: "wave", section: "clap", seq: 1 };
  rig.setMixerState({ base });
  const key = deps.getOwner();
  assert.equal(key, "wave|clap|||1");
  rig.setMixerState({ base }); assert.equal(deps.getOwner(), key);
  rig.setMixerState({ base: { ...base } }); assert.equal(deps.getOwner(), key);
  rig.setMixerState({ base: { ...base, seq: 2 } }); assert.notEqual(deps.getOwner(), key);
  for (const state of [{ base: null }, {}, null]) {
    rig.setMixerState(state); assert.equal(deps.getOwner(), null);
  }
  sink(rawSpawn); assert.equal(delivered[0], rawSpawn);
  rig.spawn(rawSpawn, null); assert.equal(rig.pop({ id: "sparkle" }), null);
  rig.clearSpawns("sm"); assert.deepEqual(clears, ["sm"]);
  assert.equal(rig.isClipOneShotActive(), false);
  animating = true; assert.equal(rig.isClipOneShotActive(), false, "spawn animation alone keeps the idle FPS tier");
  rig.dispose(); assert.equal(disposed, 1); assert.equal(resets, 1);
});
