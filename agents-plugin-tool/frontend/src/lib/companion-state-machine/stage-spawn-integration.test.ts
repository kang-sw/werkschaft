import assert from "node:assert/strict";
import test from "node:test";
import { readFileSync } from "node:fs";
import { runInNewContext, runInContext } from "node:vm";
import { createRequire } from "node:module";
import * as lib from "./index.ts";
import * as engine from "../../companion-clip-v2.ts";

type Any = any;
const assets = new URL("../../../../internal/wsdashboard/assets/", import.meta.url);
const source = (name: string) => readFileSync(new URL("dashboard-companion-" + name + ".js", assets), "utf8");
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
  runInNewContext(source("state-machine"), globals);
  return { C, globals };
}

function fixture() {
  const { C } = realm();
  const calls: Any[] = [], events: Any[] = [], classic: Any[] = [];
  let answer: Any = null;
  const runner = C.scenarioRunner();
  const fire = runner.fire;
  runner.fire = (...a: Any[]) => { classic.push(a); return fire(...a); };
  const S: Any = { runner, now: 0, posture: { activity: "idle" }, alertUntil: 0,
    rig: { spawn: (e: Any, owner: Any) => calls.push({ entries: plain(e), owner }) } };
  const host = { contract: () => "legacy", state: () => ({ status: "active" }), isUpdateActive: () => false,
    async onEvent(ev: Any, raw: Any) {
      const event = lib.sanitizeEvent(ev)!; events.push(event);
      const ctx = lib.buildContext(raw);
      const res = lib.validateIntent(answer, ctx.catalog);
      return { intent: res.ok ? res.intent : null };
    } };
  const wrap = C.stateMachine.wrapRunner(S, runner, { lib, host, catalog, table: {}, clipKeys: new Set(["wave"]) });
  return { C, S, runner, wrap, calls, events, classic, answer: (next: Any) => { answer = next; } };
}

test("legacy marks call onEvent once and deliver the validated full spawn without classic fallback", async () => {
  const f = fixture();
  f.answer({ spawn: rawSpawn });
  f.wrap.deliverMark({ kind: "clip:mark", atMs: 10, payload: { clip: "wave", mark: "clap", timeSec: .25, secret: "removed" } });
  await new Promise<void>(resolve => setImmediate(resolve));
  assert.equal(f.events.length, 1);
  assert.deepEqual(f.events[0].payload, { clip: "wave", mark: "clap", timeSec: .25 });
  assert.deepEqual(f.calls[0].entries, checked({ spawn: rawSpawn })!.spawn);
  assert.equal(f.calls[0].owner, null);
  assert.equal(f.classic.length, 0);
  assert.equal(f.C.stateMachine.diagnostics().spawns.intent, 1);
  f.answer(null);
  f.wrap.deliverMark(f.events[0]);
  await new Promise<void>(resolve => setImmediate(resolve));
  assert.equal(f.classic.length, 0);
  const builtin = lib.createBuiltinEngine({});
  assert.equal(builtin.onEvent(f.events[0], lib.buildContext({})), null);
});

test("step start hooks deliver once, keep the declared script owner across steps and directed holds, and release on end", () => {
  const f = fixture();
  const first = { ...rawSpawn, id: "first" }, second = { ...rawSpawn, id: "second" };
  const intent = checked({ priority: 20, gesture: "wave", spawn: rawSpawn,
    steps: [{ ms: 100, spawn: first }, { ms: 100, spawn: second }] });
  assert.equal(f.wrap.apply(intent, 0), true);
  assert.equal(f.calls.length, 2, "first explicit step and top-level spawn");
  const token = f.calls[0].owner();
  assert.equal(token, f.calls[1].owner());
  f.runner.tick(99);
  assert.equal(f.calls.length, 2);
  f.runner.direct([{ ms: 1000, gesture: "nod" }], 99, 1000);
  f.S.now = 100; f.runner.tick(100);
  assert.equal(f.calls.length, 3);
  assert.equal(f.calls[2].entries[0].id, "second");
  assert.equal(f.calls[2].owner(), token, "step/directed slot never changes script base owner");
  f.runner.tick(200);
  assert.equal(f.calls[0].owner(), null);
  f.runner.clear();
  f.wrap.apply(intent, 300);
  assert.notEqual(f.calls.at(-1).owner(), token, "new accepted intent has a new identity");
  const previous = f.runner.hooks.onStep;
  f.wrap.unwrap();
  assert.equal(f.runner.hooks.onStep, undefined);
  assert.equal(f.calls.at(-1).owner(), null);
  assert.equal(typeof previous, "function");
});

test("base beat retains top spawn without replay; no accepted beats is TTL-owned and blocked spawns drop", () => {
  const f = fixture();
  const intent = checked({ gesture: "wave", spawn: rawSpawn, priority: 20, durationMs: 500 });
  f.wrap.apply(intent, 0);
  assert.deepEqual(plain(f.runner.ruleBeat().beat.spawn), intent!.spawn);
  assert.equal(f.calls.length, 1);
  assert.equal(typeof f.calls[0].owner, "function");
  f.runner.direct([{ ms: 2000 }], 10, 2000);
  assert.equal(f.wrap.apply(intent, 20), false);
  assert.equal(f.calls.at(-1).owner, null);
  f.runner.clear();
  f.wrap.apply(checked({ spawn: rawSpawn }), 30);
  assert.equal(f.runner.ruleBeat(), null);
  assert.equal(f.calls.at(-1).owner, null);
  const count = f.calls.length;
  for (const activity of ["permission", "error"]) {
    f.S.posture.activity = activity;
    f.wrap.apply(intent, 40);
    f.wrap.onTick(intent);
  }
  f.S.posture.activity = "idle"; f.S.now = 50; f.S.alertUntil = 100;
  f.wrap.apply(intent, 50);
  assert.equal(f.calls.length, count);
});

test("a mark reply from an unwrapped/reset attachment cannot spawn", async () => {
  const f = fixture();
  f.answer({ spawn: rawSpawn });
  f.wrap.deliverMark({ kind: "clip:mark", atMs: 1, payload: { clip: "wave", mark: "a", timeSec: .1 } });
  f.runner.reset();
  await new Promise<void>(resolve => setImmediate(resolve));
  assert.equal(f.calls.length, 0);
  f.wrap.unwrap();
  f.wrap.deliverMark({ kind: "clip:mark", atMs: 2, payload: { clip: "wave", mark: "b", timeSec: .2 } });
  assert.equal(f.events.length, 1);
});

test("runner hook reports fire, inject, direct and each advance only after acceptance", () => {
  const { C } = realm();
  const r = C.scenarioRunner({ custom: { on: "custom", priority: 30, steps: [{ ms: 10 }, { ms: 10 }] } });
  const seen: Any[] = [];
  r.hooks.onStep = (beat: Any, record: Any) => seen.push([beat, record.entry]);
  r.fire("custom", 0, {});
  assert.equal(seen.length, 1);
  assert.equal(r.inject([{ ms: 10 }], 1, 1), false);
  assert.equal(seen.length, 1);
  r.tick(10); r.tick(11);
  assert.equal(seen.length, 2);
  assert.equal(seen[0][1], seen[1][1]);
  r.direct([{ ms: 100 }], 11, 1000);
  assert.equal(seen.length, 3);
});

test("live producer routes legacy marks individually or update marks to batches, and stop/fallback clears spawns", async () => {
  for (const contract of ["legacy", "update"]) {
    const { C, globals } = realm();
    let ready!: () => void;
    const started = new Promise<void>(resolve => { ready = resolve; });
    let mark: Any, diag: Any, mixerListener: Any;
    const batches: Any[] = [], individual: Any[] = [], clears: string[] = [], calls: Any[] = [];
    const host: Any = { contract: () => contract, state: () => ({ status: "active" }), isUpdateActive: () => contract === "update",
      onDiagnostic(fn: Any) { diag = fn; },
      queueEvent(ev: Any) { batches.push(ev); },
      async onEvent(ev: Any) { individual.push(ev); return { intent: checked({ spawn: rawSpawn }) }; },
      onMixerState(fn: Any) { mixerListener = fn; return () => {}; }, onSwapLaptop: () => () => {},
      setPaused() {}, async load(options: Any) {
        assert.deepEqual(plain(options.ctx.catalog.stickers), ["heart"]);
        assert.equal(options.ctx.catalog.particles.length, 14);
        return { status: "active" };
      },
      startTicker() { ready(); return () => {}; }, startUpdateTicker() { ready(); return () => {}; }, dispose() {} };
    const testLib = { ...lib, createSandboxHost: () => host, bindLiveProducers: () => () => {} };
    runInNewContext(source("state-machine").replace('import("/s/companion-state-machine.mjs")', "Promise.resolve(testLib)"),
      { ...globals, testLib, fetch: async () => ({ ok: true, text: async () => "" }) });
    const runner = C.scenarioRunner();
    const pack = { id: "p", rev: "r", manifest: { stickers: { heart: {} } }, stateMachine: { bytes: 1 } };
    const S: Any = { runner, model: pack, now: 0, rig: {
      setClipMarkCallback(fn: Any) { mark = fn; }, clearSpawns(reason: string) { clears.push(reason); },
      spawn(e: Any, owner: Any) { calls.push([e, owner]); } } };
    C.stateMachine.attach(S, pack);
    await started;
    mark("one", "wave", .1, 1); mark("two", "wave", .2, 1);
    await new Promise<void>(resolve => setImmediate(resolve));
    assert.equal(individual.length, contract === "legacy" ? 2 : 0);
    assert.equal(batches.filter(e => e.kind === "clip:mark").length, contract === "update" ? 2 : 0);
    assert.equal(calls.length, contract === "legacy" ? 2 : 0);
    for (const call of calls) assert.deepEqual(plain(call[0]), checked({ spawn: rawSpawn })!.spawn);
    mixerListener({ fallback: true });
    diag({ packId: "p", etag: "r", kind: "fallback", message: "fixture" });
    assert.ok(clears.length >= 1);
    C.stateMachine.detach();
    assert.equal(mark, null);
    assert.equal(clears.at(-1), "sm");
  }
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
    ["active", "animating", "clear", "debugState", "dispose", "frame", "fromMixer", "pop", "reset", "spawn"]);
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
  animating = true; assert.equal(rig.isClipOneShotActive(), true);
  rig.dispose(); assert.equal(disposed, 1); assert.equal(resets, 1);
});
