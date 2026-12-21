import assert from "node:assert/strict";
import { test } from "node:test";
import { captureFixture } from "./capture-fixture.test.ts";
import { captureLayeredReplay } from "./layered-replay-capture.ts";
import type { LayeredReplayOptions } from "./layered-replay-capture.ts";
import { builtinSimEngine, REPLAY_UTC_MS } from "./sm-session.ts";
import type { SimReplayEngine, SimReplaySource, SimSession } from "./sm-session.ts";
import { SMOKE_SEQUENCE } from "./sm-smoke.ts";
import type { StudioMixerDriver } from "./sm-stage-driver.ts";
import type { StudioBridge, SpawnLifecycleEvent, SpawnReadyResult } from "./bridge.ts";
import type { SandboxResult, SandboxUpdateStep } from "../companion-state-machine/host.ts";
import type { CompanionIntent, MixerState, StateMachineEvent } from "../companion-state-machine/types.ts";

type Rec = { [key: string]: unknown };
const settle = () => new Promise<void>(resolve => setImmediate(resolve));
async function drain(times = 6) { for (let i = 0; i < times; i++) await settle(); }
function deferred<T = void>() {
  let resolve!: (v: T | PromiseLike<T>) => void;
  const promise = new Promise<T>(res => { resolve = res; });
  return { promise, resolve };
}
const clone = <T,>(v: T): T => structuredClone(v);
const round6 = (xs: number[]) => xs.map(x => Math.round(x * 1e6) / 1e6);
const LABELS = ["Current", "Front", "Side", "Top", "No Props"] as const;

interface ManualApi {
  fireMark(name: string, clip: string, timeSec: number): void;
  emitLifecycle(partial: Partial<SpawnLifecycleEvent> & { type: SpawnLifecycleEvent["type"]; id: string; instanceSeq: number }): void;
}
interface ManualHooks {
  onStep?: (cumMs: number, api: ManualApi) => void;
  ready?: (clips: string[]) => Promise<void>;
}
interface EngineCall {
  op: string; dtMs?: number; event?: Rec; events?: Rec[]; atMs?: number;
  clockMs?: number; utcClock?: boolean; pendingLaptopSwap?: boolean; hasMemory?: boolean; pendingEpoch?: number;
}
interface EngineFactoryHarness {
  engineCalls: EngineCall[];
  recordCtx(ctx: unknown): Pick<EngineCall, "clockMs" | "utcClock" | "pendingLaptopSwap" | "hasMemory" | "atMs">;
}
interface HarnessConfig {
  liveActive?: boolean;
  source?: SimReplaySource | null;
  engineFactory?: (h: EngineFactoryHarness) => Promise<SimReplayEngine | null> | SimReplayEngine | null;
  stepState?: (atMs: number, events: Rec[], idx: number) => MixerState | null;
  stepUpdate?: (call: EngineCall & { ctx: Rec }, idx: number) => SandboxUpdateStep | Promise<SandboxUpdateStep>;
  legacyOnEvent?: (ev: Rec, idx: number) => SandboxResult | Promise<SandboxResult>;
  legacyTick?: (dtMs: number, idx: number) => SandboxResult | Promise<SandboxResult>;
  contract?: "update" | "legacy" | null;
  manual?: ManualHooks;
  spawnsReady?: (idx: number) => Promise<SpawnReadyResult>;
}

const defaultSource = (): SimReplaySource => ({
  kind: "host", packId: "fork", etag: "r0", scriptText: "export {};",
  builtinScenarios: {},
  catalog: { clips: ["wave", "bow"], expressions: [], gestures: [] },
  baseCtx: {
    lead: { phase: "idle" }, ui: { windowMode: "docked" },
    memory: { value: { sentinel: 1 } },
    notifications: { autoCues: true, disabled: [] },
  },
});

function makeHarness(cfg: HarnessConfig = {}) {
  const fixture = captureFixture();
  const log: string[] = [];
  const live = {
    tickerPaused: false, clockOverride: 424242, pendingSwap: false, swapEpoch: 7,
    memory: { schema: 1, value: { x: 1 }, savedAtMs: 5 }, leadPhase: "thinking",
  };
  const liveSnapshot = clone(live);
  const bridgeState = {
    packInfo: { id: "fork" }, rev: "r0", playing: true, playTime: 1.25,
    selectedKey: "mine", selectedKfIdx: 2, v2Total: 3,
  };
  const bridgeSnapshot = clone(bridgeState);
  const source = cfg.source === undefined ? defaultSource() : cfg.source;
  const sourceSnapshot = source ? clone(source) : null;

  const h = {
    fixture, log, live, liveSnapshot, bridgeState, bridgeSnapshot, source, sourceSnapshot,
    fakeNow: 0,
    sessionHoldCalls: 0, sessionResumeCalls: 0, liveResumeCalls: 0, driverHoldCalls: 0,
    fixtureRestoredAtResume: [] as boolean[],
    createEngineCalls: 0, engineDisposeCalls: 0, engineDisposedAtEncoded: [] as boolean[],
    replaySourceCalls: 0, replayPredicateCalls: 0, sourceCurrent: true,
    createManualCalls: 0, engineCalls: [] as EngineCall[], engine: null as SimReplayEngine | null,
    manualOverrides: null as Rec | null,
    manual: {
      layers: [] as Array<{ id: string; clip: string; weight: number; fadingOut: boolean; finished: boolean }>,
      stepDts: [] as number[], sampleZeroCalls: 0, readyCalls: [] as string[][],
      setStateCalls: [] as MixerState[], stopCalls: 0,
      playBeatCalls: [] as Array<{ beat: Rec; resolved: string; seq: number }>,
      cumMs: 0,
    },
    stage: {
      lifecycleCb: null as ((e: SpawnLifecycleEvent) => void) | null,
      lastLifecycleCb: null as ((e: SpawnLifecycleEvent) => void) | null,
      replayContext: null as { getOwner(): unknown } | null,
      replayContextCalls: [] as unknown[],
      spawnFromMixerCalls: [] as Rec[], spawnCalls: [] as Array<{ entries: unknown; owner: unknown }>,
      frameSpawnsDts: [] as number[], suspendedLog: [] as boolean[], guardedLog: [] as boolean[],
      clearCalls: 0, spawnsReadyCalls: 0,
    },
    evaluatePoseCalls: 0,
  };
  type Harness = typeof h;

  const recordCtx = (ctx: unknown): Pick<EngineCall, "clockMs" | "utcClock" | "pendingLaptopSwap" | "hasMemory" | "atMs"> => {
    const rec = (ctx ?? {}) as Rec;
    const ui = (rec["ui"] ?? {}) as Rec;
    const clockMs = typeof ui["clockMs"] === "number" ? ui["clockMs"] : undefined;
    return {
      clockMs, utcClock: ui["utcClock"] === true,
      pendingLaptopSwap: rec["pendingLaptopSwap"] === true,
      hasMemory: "memory" in rec,
      atMs: clockMs === undefined ? undefined : clockMs - REPLAY_UTC_MS,
    };
  };

  Object.assign(h, { recordCtx });

  const waveState = (): MixerState => ({ base: { clip: "wave", weight: 1 } });
  const defaultEngine = (): SimReplayEngine => {
    const contract = cfg.contract ?? (cfg.stepState || cfg.stepUpdate ? "update" : "legacy");
    const eng = {
      state: () => ({ status: "active", packId: "fork", etag: "r0", generationId: 1 } as const),
      onDiagnostic: () => () => undefined,
      contract: () => contract,
      dispose: () => undefined,
      async onEvent(event: unknown, ctx: unknown) {
        const ev = clone(event) as Rec;
        h.engineCalls.push({ op: "onEvent", event: ev, ...recordCtx(ctx) });
        if (cfg.legacyOnEvent) return cfg.legacyOnEvent(ev, h.engineCalls.length);
        return { intent: null, durationMs: 0, warnings: [], fallback: false } as SandboxResult;
      },
      async tick(dtMs: number, ctx: unknown) {
        h.engineCalls.push({ op: "tick", dtMs, ...recordCtx(ctx) });
        if (cfg.legacyTick) return cfg.legacyTick(dtMs, h.engineCalls.length);
        return { intent: null, durationMs: 0, warnings: [], fallback: false } as SandboxResult;
      },
      async stepUpdate(dtMs: number, events: unknown[], ctx: unknown, pendingEpoch?: number) {
        const call: EngineCall & { ctx: Rec } = {
          op: "stepUpdate", dtMs, events: clone(events) as Rec[],
          pendingEpoch, ...recordCtx(ctx), ctx: clone(ctx) as Rec,
        };
        h.engineCalls.push(call);
        const idx = h.engineCalls.filter(c => c.op === "stepUpdate").length - 1;
        if (cfg.stepUpdate) return cfg.stepUpdate(call, idx);
        const state = cfg.stepState ? cfg.stepState(call.atMs ?? 0, call.events ?? [], idx) : waveState();
        return { state, durationMs: 0, warnings: [], fallback: false, swapLaptop: false } as SandboxUpdateStep;
      },
    };
    return eng as unknown as SimReplayEngine;
  };

  const session = {
    holdForReplay() {
      h.sessionHoldCalls++; log.push("session-hold");
      live.tickerPaused = true;
      let done = false;
      return () => {
        if (done) return; done = true;
        h.sessionResumeCalls++; log.push("session-resume");
        live.tickerPaused = false;
        try { fixture.restored(); h.fixtureRestoredAtResume.push(true); }
        catch { h.fixtureRestoredAtResume.push(false); }
      };
    },
    replaySource() { h.replaySourceCalls++; return source; },
    replaySourceCurrent(src: SimReplaySource) {
      h.replayPredicateCalls++;
      return () => h.sourceCurrent && src === source;
    },
    async createReplayEngine() {
      h.createEngineCalls++;
      const eng = cfg.engineFactory ? await cfg.engineFactory(h as unknown as EngineFactoryHarness) : defaultEngine();
      if (!eng) return null;
      const origDispose = eng.dispose.bind(eng);
      eng.dispose = () => { h.engineDisposeCalls++; h.engineDisposedAtEncoded.push(fixture.encoded); origDispose(); };
      h.engine = eng;
      return eng;
    },
  } as unknown as SimSession;

  const manualApi: ManualApi = {
    fireMark(name, clip, timeSec) {
      (h.manualOverrides?.["onMark"] as ((n: string, c: string, t: number) => void) | undefined)?.(name, clip, timeSec);
    },
    emitLifecycle(partial) {
      const ev: SpawnLifecycleEvent = {
        key: partial.id, kind: "particle", source: "mixer", assetId: "", ttlMs: 0,
        seq: 0, mixerSeq: null, replaySeq: partial.instanceSeq, ...partial,
      };
      h.stage.lastLifecycleCb?.(ev);
    },
  };

  const { manual } = h;
  const manualDriver = {
    deps: {
      resolve: (names: readonly string[]) => names[0] ?? null,
      playBeat: async (beat: unknown, resolvedClip: string, seq: number) => {
        manual.playBeatCalls.push({ beat: clone(beat) as Rec, resolved: resolvedClip, seq });
        manual.layers = [{ id: "base", clip: resolvedClip, weight: 1, fadingOut: false, finished: false }];
        return true;
      },
      halt: () => undefined,
      after: () => () => undefined,
    },
    setMixerState(state: MixerState) {
      manual.setStateCalls.push(clone(state));
      log.push("set-state");
      manual.layers = [];
      if (state.base) manual.layers.push({ id: "base", clip: state.base.clip, weight: state.base.weight ?? 1, fadingOut: false, finished: false });
      for (const o of state.overlays ?? []) manual.layers.push({ id: o.id, clip: o.clip, weight: o.weight ?? 1, fadingOut: false, finished: false });
      for (const s of state.spawns ?? []) (h.manualOverrides?.["onSpawn"] as ((e: unknown) => void) | undefined)?.(s);
    },
    playLegacyBeat: async () => false,
    stop() { manual.stopCalls++; log.push("manual-stop"); manual.layers = []; },
    active: () => manual.layers.length > 0,
    step(dtSec: number) {
      manual.stepDts.push(dtSec); log.push("step:" + dtSec);
      manual.cumMs += dtSec * 1000;
      cfg.manual?.onStep?.(manual.cumMs, manualApi);
      return [];
    },
    sampleZero() { manual.sampleZeroCalls++; log.push("sampleZero"); return []; },
    ready(clips: Iterable<string>) {
      const list = [...clips];
      manual.readyCalls.push(list); log.push("ready:" + list.join(","));
      return cfg.manual?.ready ? cfg.manual.ready(list) : Promise.resolve();
    },
    hold: () => () => undefined,
    createManual: () => manualDriver,
    mixerState: () => manual.layers.length ? { layers: manual.layers.map(l => ({ ...l })) } : null,
    invalidatePack: () => undefined,
  };

  const liveDriver = {
    active: () => cfg.liveActive ?? false,
    hold() {
      h.driverHoldCalls++; log.push("live-hold");
      let done = false;
      return () => { if (!done) { done = true; h.liveResumeCalls++; log.push("live-resume"); } };
    },
    createManual(overrides: Rec) {
      h.createManualCalls++;
      h.manualOverrides = overrides;
      return manualDriver;
    },
  } as unknown as StudioMixerDriver;

  const bridge = {
    state: bridgeState,
    evaluateCurrentPose() { h.evaluatePoseCalls++; log.push("evaluate-current-pose"); },
    stage: {
      setLiveRenderGuarded(v: boolean) { h.stage.guardedLog.push(v); log.push("guarded:" + v); },
      setSpawnsSuspended(v: boolean) { h.stage.suspendedLog.push(v); log.push("suspended:" + v); },
      setSpawnLifecycle(cb: ((e: SpawnLifecycleEvent) => void) | null) {
        h.stage.lifecycleCb = cb;
        if (cb) h.stage.lastLifecycleCb = cb;
        log.push("lifecycle:" + (cb ? "set" : "null"));
      },
      setReplaySpawnContext(ctx: { getOwner(): unknown } | null) {
        h.stage.replayContext = ctx; h.stage.replayContextCalls.push(ctx);
        log.push("replay-ctx:" + (ctx ? "set" : "null"));
      },
      clearSpawns() { h.stage.clearCalls++; log.push("clear-spawns"); },
      frameSpawns(dt: number) { h.stage.frameSpawnsDts.push(dt); log.push("frameSpawns:" + dt); },
      spawnFromMixer(entry: Rec) { h.stage.spawnFromMixerCalls.push(clone(entry)); log.push("spawn-from-mixer"); },
      spawn(entries: unknown, owner?: () => unknown) {
        h.stage.spawnCalls.push({ entries: clone(entries), owner: owner ? owner() : undefined });
        log.push("stage-spawn");
      },
      spawnsReady: () => {
        const idx = h.stage.spawnsReadyCalls++;
        return cfg.spawnsReady ? cfg.spawnsReady(idx) : Promise.resolve({ ready: [], pending: [], failed: [] });
      },
    },
  } as unknown as StudioBridge;

  const run = (options: Partial<LayeredReplayOptions>, guard?: Parameters<typeof captureLayeredReplay>[5]) =>
    captureLayeredReplay(bridge, session, liveDriver, fixture.input, {
      view: "front_side", hideProps: true, labels: LABELS, document: fixture.doc, ...options,
    }, guard);

  return Object.assign(h, { session, liveDriver, bridge, run, manualApi, recordCtx });
}
type Harness = ReturnType<typeof makeHarness>;

function assertRestored(h: Harness, stageTouched = true, stageGuardedOnly = false) {
  h.fixture.restored();
  assert.deepEqual(clone(h.bridgeState), h.bridgeSnapshot, "bridge playing/playhead/selection untouched");
  assert.deepEqual(clone(h.live), h.liveSnapshot, "live closure/clock/memory untouched");
  assert.equal(h.sessionResumeCalls, 1);
  assert.equal(h.liveResumeCalls, 1);
  assert.deepEqual(h.fixtureRestoredAtResume, [true], "renderer restored before the session gate released");
  if (stageTouched) {
    assert.equal(h.stage.guardedLog.at(-1), false);
    assert.equal(h.stage.suspendedLog.at(-1), false);
    assert.equal(h.stage.lifecycleCb, null);
    assert.equal(h.stage.replayContext, null);
    assert.ok(h.stage.clearCalls >= 2, "spawns cleared at start and on unwind");
  } else if (stageGuardedOnly) {
    assert.deepEqual(h.stage.guardedLog, [true, false], "stage guarded during creation, then unguarded");
    assert.deepEqual(h.stage.suspendedLog, [true, false]);
    assert.equal(h.stage.clearCalls, 0, "creation error never clears spawns");
    assert.equal(h.stage.lastLifecycleCb, null);
    assert.equal(h.stage.replayContext, null);
  } else {
    assert.deepEqual(h.stage.guardedLog, []);
    assert.deepEqual(h.stage.suspendedLog, []);
    assert.equal(h.stage.clearCalls, 0);
  }
}

test("update replay: exact samples on the 50ms grid, zero/duplicate no-advance, horizon after last tile, full restore", async () => {
  const h = makeHarness({
    stepState: atMs => atMs < 150 ? { base: { clip: "wave", weight: 1 } } : { base: { clip: "bow", weight: 0.5 } },
    spawnsReady: idx => Promise.resolve({ ready: [], pending: idx === 0 ? ["spark"] : [], failed: [] }),
  });
  const result = await h.run({
    timesSec: [0, 0, 0.12, 0.12, 0.1375],
    layered_duration_sec: 0.2,
    layered_events: [
      { at_sec: 0, kind: "lead:error", payload: { failures: 3, evil: 1 } },
      { at_sec: 0.1, kind: "messenger:unread", payload: { unreadCount: 2 } },
    ],
  });
  assert.equal(result.layered, true);
  assert.equal(result.frameCount, 5);
  assert.equal(result.mode, "sequence");
  assert.equal(result.layered_events_truncated, false);
  assert.ok(result.note?.includes("sticker textures still loading: spark"), "pending texture unioned into the note: " + result.note);

  const steps = h.engineCalls.filter(c => c.op === "stepUpdate");
  assert.deepEqual(steps.map(c => round6([c.dtMs ?? -1])[0]), [0, 50, 50, 50, 50]);
  assert.deepEqual(steps.map(c => c.atMs), [0, 50, 100, 150, 200]);
  assert.ok(steps.every(c => c.utcClock === true && c.hasMemory === false && c.clockMs === REPLAY_UTC_MS + (c.atMs ?? 0)));
  assert.deepEqual(steps[0]!.events, [{ kind: "lead:error", atMs: REPLAY_UTC_MS, payload: { failures: 3 } }],
    "t=0 custom input rides the initial dt=0 tick, sanitized");
  assert.deepEqual(steps[2]!.events?.map(e => e.kind), ["messenger:unread"]);

  assert.deepEqual(round6(h.manual.stepDts), [0.05, 0.05, 0.02, 0.0175, 0.0125, 0.05]);
  assert.deepEqual(round6(h.stage.frameSpawnsDts), [0, 0, 0.05, 0.05, 0.02, 0, 0, 0.0175, 0, 0.0125, 0.05]);
  assert.equal(h.manual.sampleZeroCalls, 5, "one zero-delta sample per tile including duplicates");
  for (let i = 0; i < h.log.length; i++) {
    if (h.log[i] === "sampleZero") assert.equal(h.log[i + 1], "frameSpawns:0", "sampleZero immediately precedes frameSpawns(0)");
    if (h.log[i]!.startsWith("step:")) assert.equal(h.log[i + 1], "frameSpawns:" + h.log[i]!.slice(5), "mixer step precedes frameSpawns(dt)");
  }
  assert.equal(h.manual.readyCalls.length, h.manual.setStateCalls.length, "ready awaited before every applied state");
  assert.deepEqual(h.manual.readyCalls[0], ["wave"]);

  assert.deepEqual(result.layered_events, [
    { t_sec: 0, type: "layer", lane: "base", clip: "wave", action: "enter" },
    { t_sec: 0.15, type: "layer", lane: "base", clip: "bow", action: "change" },
    { t_sec: 0.15, type: "fade", lane: "base", clip: "bow", phase: "crossfade", weight: 0.5 },
  ], "post-tile horizon tick still lands on the timeline");

  assertRestored(h);
  assert.equal(h.evaluatePoseCalls, 1, "inactive live driver gets its pose restored");
  assert.equal(h.engineDisposeCalls, 1);
  assert.deepEqual(h.engineDisposedAtEncoded, [true], "fresh engine disposed only after the sheet encoded, never prematurely");
  assert.deepEqual(clone(h.source), h.sourceSnapshot, "replay never mutates the loaded source (memory sentinel included)");
});

test("fractional terminal tick: a sub-ms horizon flushes due inputs with an exact fractional dt and stamp", async () => {
  const h = makeHarness({ stepState: atMs => atMs < 0.5 ? { base: { clip: "wave" } } : { base: { clip: "bow" } } });
  const result = await h.run({
    timesSec: [0, 0.0005],
    layered_events: [{ at_sec: 0.0005, kind: "lead:error", payload: { failures: 1 } }],
  });
  const steps = h.engineCalls.filter(c => c.op === "stepUpdate");
  assert.deepEqual(steps.map(c => c.dtMs), [0, 0.5]);
  assert.equal(steps[1]!.events?.[0]?.kind, "lead:error");
  assert.equal(steps[1]!.clockMs, REPLAY_UTC_MS + 0.5);
  assert.deepEqual(round6(h.manual.stepDts), [0.0005]);
  assert.deepEqual(result.layered_events.map(e => [e.t_sec, e.type]), [[0, "layer"], [0.0005, "layer"]]);
  assertRestored(h);
});

test("deterministic builtin replay: UTC hourRange guard passes identically on repeated fresh engines", async () => {
  const runOnce = async () => {
    const h = makeHarness({
      engineFactory: hh => {
        const raw = builtinSimEngine({
          greet: { on: "session.thinking", priority: 10, pose: "wave", durationMs: 600, when: { hourRange: [10, 11] } },
        }, "fork", "r0");
        return {
          ...raw,
          dispose: () => undefined,
          onEvent: async (ev: unknown, ctx: unknown) => {
            hh.engineCalls.push({ op: "onEvent", event: clone(ev) as Rec, ...hh.recordCtx(ctx) });
            return raw.onEvent!(ev, ctx);
          },
          tick: async (dtMs: number, ctx: unknown) => {
            hh.engineCalls.push({ op: "tick", dtMs, ...hh.recordCtx(ctx) });
            return raw.tick!(dtMs, ctx);
          },
        } as SimReplayEngine;
      },
    });
    const result = await h.run({
      timesSec: [0, 0.6],
      layered_events: [{ at_sec: 0, kind: "lead:state_change", payload: { phase: "thinking", inactive: false } }],
    });
    assertRestored(h);
    return { events: result.layered_events, calls: h.engineCalls };
  };
  const first = await runOnce();
  const second = await runOnce();
  assert.deepEqual(second, first, "two fresh builtin replays are bit-identical");
  assert.equal(first.calls[0]!.op, "onEvent");
  assert.equal(first.calls[0]!.event?.kind, "lead:state_change");
  assert.ok(first.calls.every(c => c.utcClock === true && c.clockMs !== undefined && c.clockMs >= REPLAY_UTC_MS));
  assert.deepEqual(first.events, [
    { t_sec: 0, type: "layer", lane: "base", clip: "wave", action: "enter" },
    { t_sec: 0.6, type: "fade", lane: "base", clip: "wave", phase: "out", weight: 0 },
    { t_sec: 0.6, type: "layer", lane: "base", clip: "wave", action: "exit" },
  ], "the 600ms sim-time hold exits at its sim end, not wall-clock time");
});

const danceIntent: CompanionIntent = {
  id: "dance", durationMs: 600,
  steps: [
    { clip: "wave", ms: 300, spawn: [{ id: "pop", kind: "sticker" }] },
    { clip: "bow", ms: 300 },
  ],
};

test("custom legacy beats run on sim time, exit after the hold, and mixer marks feed back as clip:mark", async () => {
  let markFired = false;
  const h = makeHarness({
    contract: "legacy",
    legacyOnEvent: ev => ev.kind === "lead:error"
      ? { intent: danceIntent, durationMs: 0, warnings: [], fallback: false }
      : { intent: null, durationMs: 0, warnings: [], fallback: false },
    manual: {
      onStep: (cumMs, api) => {
        if (!markFired && cumMs >= 50) { markFired = true; api.fireMark("apex", "wave", 0.42); }
      },
    },
  });
  const result = await h.run({
    timesSec: [0, 0.6],
    layered_events: [{ at_sec: 0, kind: "lead:error", payload: { failures: 1 } }],
  });
  assert.deepEqual(h.manual.playBeatCalls.map(c => [c.resolved, c.seq]), [["wave", 1], ["bow", 2]]);
  assert.deepEqual(h.stage.spawnCalls, [{ entries: [{ id: "pop", kind: "sticker" }], owner: "legacy#1" }]);
  const marks = h.engineCalls.filter(c => c.op === "onEvent" && c.event?.kind === "clip:mark");
  assert.equal(marks.length, 1, "the fired mark is fed back exactly once");
  assert.deepEqual(marks[0]!.event?.payload, { clip: "wave", mark: "apex", timeSec: 0.42 });
  assert.deepEqual(result.layered_events, [
    { t_sec: 0, type: "layer", lane: "base", clip: "wave", action: "enter" },
    { t_sec: 0.05, type: "mark", clip: "wave", mark: "apex", lane: "base" },
    { t_sec: 0.3, type: "layer", lane: "base", clip: "bow", action: "change" },
    { t_sec: 0.6, type: "fade", lane: "base", clip: "bow", phase: "out", weight: 0 },
    { t_sec: 0.6, type: "layer", lane: "base", clip: "bow", action: "exit" },
  ]);
  assertRestored(h);
});

test("update replay: marks feed the next tick; actual spawn lifecycle is deduped against mixer commands", async () => {
  let stage = 0;
  const h = makeHarness({
    stepState: atMs => atMs < 100
      ? { base: { clip: "wave" } }
      : { base: { clip: "wave" }, spawns: [{ id: "spark", seq: 3, kind: "particle", assetId: "sparkle", ttlMs: 800, anchor: "head" }] },
    manual: {
      onStep: (cumMs, api) => {
        if (stage === 0 && cumMs >= 50) { stage = 1; api.fireMark("apex", "wave", 0.42); }
        else if (stage === 1 && cumMs >= 100) {
          stage = 2;
          api.emitLifecycle({ type: "placed", id: "spark", instanceSeq: 7, mixerSeq: 3, ttlMs: 800, kind: "particle", assetId: "sparkle", anchor: "head" });
        } else if (stage === 2 && cumMs >= 150) {
          stage = 3;
          const rel = { type: "released", id: "spark", instanceSeq: 7, mixerSeq: 3, ttlMs: 800, kind: "particle", assetId: "sparkle", anchor: "head" } as const;
          api.emitLifecycle({ ...rel, reason: "ttl" });
          api.emitLifecycle({ ...rel, reason: "ttl" });
          api.emitLifecycle({ type: "released", id: "ghost", instanceSeq: 99, reason: "reset" });
          api.emitLifecycle({ type: "placed", id: "star", instanceSeq: 8, mixerSeq: null });
          api.emitLifecycle({ type: "released", id: "star", instanceSeq: 8, mixerSeq: null, reason: "evict" });
        }
      },
    },
  });
  const result = await h.run({ timesSec: [0, 0.2] });
  const at50 = h.engineCalls.filter(c => c.op === "stepUpdate" && c.atMs === 50)[0]!;
  assert.deepEqual(at50.events?.map(e => e.kind), ["clip:mark"], "mark fired during the step feeds that tick's batch");
  assert.ok(h.stage.spawnFromMixerCalls.length >= 1 && h.stage.spawnFromMixerCalls.every(s => s.id === "spark" && s.seq === 3),
    "mixer spawn commands reach the stage renderer");

  const spawnEvents = result.layered_events.filter(e => e.type === "spawn");
  assert.deepEqual(spawnEvents, [
    { t_sec: 0.1, type: "spawn", id: "spark", action: "spawn", kind: "particle", asset_id: "sparkle", anchor: "head", seq: 3, ttl_ms: 800 },
    { t_sec: 0.15, type: "spawn", id: "spark", action: "despawn", kind: "particle", asset_id: "sparkle", anchor: "head", seq: 3, ttl_ms: 800 },
    { t_sec: 0.15, type: "spawn", id: "star", action: "spawn", kind: "particle", seq: 1, ttl_ms: 0 },
    { t_sec: 0.15, type: "spawn", id: "star", action: "despawn", kind: "particle", seq: 1, ttl_ms: 0 },
  ], "one spawn/despawn pair per actual instance; duplicate release and reset-release ignored; local seq stable per instance");
  assert.ok(result.layered_events.some(e => e.type === "mark" && e.t_sec === 0.05 && e.mark === "apex"));
  assertRestored(h);
});

test("smoke preset rebases timestamps and clocks to the UTC epoch without mutating the source", async () => {
  const h = makeHarness({ stepState: () => ({ base: { clip: "wave" } }) });
  const totalMs = SMOKE_SEQUENCE.reduce((acc, s) => acc + (s.event ? 50 : s.tickMs ?? 50), 0);
  await h.run({ timesSec: [0, totalMs / 1000], layered_preset: "smoke" });
  const steps = h.engineCalls.filter(c => c.op === "stepUpdate");
  const delivered = steps.flatMap(c => (c.events ?? []).map(e => e.kind));
  assert.deepEqual(delivered, SMOKE_SEQUENCE.filter(s => s.event).map(s => s.event!.kind));
  const typing = steps.flatMap(c => c.events ?? []).find(e => e.kind === "user:typing_activity");
  assert.equal((typing?.payload as Rec | undefined)?.["lastTypedMs"], REPLAY_UTC_MS, "smoke clock payload rebased to UTC");
  assert.ok(steps.every(c => c.utcClock === true && c.clockMs === REPLAY_UTC_MS + (c.atMs ?? 0)));
  const switchIdx = steps.findIndex(c => (c.events ?? []).some(e => e.kind === "session:switch"));
  assert.ok(switchIdx > 0);
  assert.ok(steps.slice(0, switchIdx).every(c => c.pendingLaptopSwap === false));
  assert.ok(steps.slice(switchIdx).every(c => c.pendingLaptopSwap === true), "replay-local swap state tracks the smoke switch");
  assert.deepEqual(clone(h.source), h.sourceSnapshot);
  assertRestored(h);
});

test("cancellation on a stalled worker restores first, then fences every late callback", async () => {
  const stepped = deferred<SandboxUpdateStep>();
  const entered = deferred();
  const h = makeHarness({
    stepUpdate: (_call, idx) => {
      if (idx === 0) return { state: { base: { clip: "wave" } }, durationMs: 0, warnings: [], fallback: false, swapLaptop: false };
      entered.resolve();
      return stepped.promise;
    },
  });
  const controller = new AbortController();
  const pending = h.run({ timesSec: [0, 0.2] }, controller.signal);
  const rejection = assert.rejects(pending, /layered replay aborted/);
  await entered.promise;
  const overrides = h.manualOverrides!;
  const lateLifecycle = h.stage.lastLifecycleCb!;
  const callsAtAbort = h.engineCalls.length;
  const samplesAtAbort = h.manual.sampleZeroCalls;
  controller.abort();
  await rejection;
  assertRestored(h);
  assert.equal(h.engineDisposeCalls, 1);

  stepped.resolve({ state: { base: { clip: "bow" } }, durationMs: 0, warnings: [], fallback: false, swapLaptop: false });
  (overrides["onMark"] as (n: string, c: string, t: number) => void)("late", "wave", 0);
  (overrides["onSpawn"] as (e: Rec) => void)({ id: "late", seq: 9 });
  lateLifecycle({
    type: "placed", key: "k", id: "late", kind: "particle", source: "mixer", assetId: "",
    ttlMs: 0, seq: 0, mixerSeq: 9, replaySeq: 9, instanceSeq: 9,
  });
  await drain();
  assert.equal(h.engineCalls.length, callsAtAbort, "late worker resolution advances nothing");
  assert.equal(h.manual.sampleZeroCalls, samplesAtAbort);
  assert.equal(h.stage.spawnFromMixerCalls.length, 0, "fenced spawn commands never reach the stage");
  assert.equal(h.engineDisposeCalls, 1);
});

test("cancellation on stalled clip readiness never applies the pending state, even when readiness lands late", async () => {
  const readyGate = deferred();
  const readyEntered = deferred();
  const h = makeHarness({
    stepState: () => ({ base: { clip: "wave" } }),
    manual: {
      ready: () => { readyEntered.resolve(); return readyGate.promise; },
    },
  });
  const controller = new AbortController();
  const pending = h.run({ timesSec: [0, 0.1] }, controller.signal);
  const rejection = assert.rejects(pending, /layered replay aborted/);
  await readyEntered.promise;
  controller.abort();
  await rejection;
  assert.equal(h.manual.setStateCalls.length, 0, "strict ready precedes state application");
  assertRestored(h);
  readyGate.resolve();
  await drain();
  assert.equal(h.manual.setStateCalls.length, 0, "late readiness cannot resurrect the fenced replay");
  assert.equal(h.manual.sampleZeroCalls, 0);
});

test("cancellation during engine creation guards the stage without clearing spawns and disposes the late engine exactly once", async () => {
  const creation = deferred<SimReplayEngine | null>();
  const entered = deferred();
  let lateDispose = 0;
  const lateEngine = {
    state: () => ({ status: "active" }), onDiagnostic: () => () => undefined,
    contract: () => "legacy",
    onEvent: async () => ({ intent: null, durationMs: 0, warnings: [], fallback: false }),
    tick: async () => ({ intent: null, durationMs: 0, warnings: [], fallback: false }),
    dispose: () => { lateDispose++; },
  } as unknown as SimReplayEngine;
  const h = makeHarness({ engineFactory: () => { entered.resolve(); return creation.promise; } });
  const controller = new AbortController();
  const pending = h.run({ timesSec: [0, 0.1] }, controller.signal);
  const rejection = assert.rejects(pending, /layered replay aborted/);
  await entered.promise;
  assert.deepEqual(h.stage.guardedLog, [true], "live stage transport cannot advance during the slow fresh load");
  assert.deepEqual(h.stage.suspendedLog, [true]);
  assert.equal(h.stage.clearCalls, 0, "no spawn clear before the manual driver exists");
  assert.equal(h.createManualCalls, 0);
  controller.abort();
  await rejection;
  assertRestored(h, false, true);
  assert.equal(h.createManualCalls, 0);
  creation.resolve(lateEngine);
  await drain();
  assert.equal(lateDispose, 1, "the late-created engine is disposed by the fence");
  assert.equal(h.engineDisposeCalls, 1, "…and not again by the unwind");
});

test("engine creation rejection restores without a late dispose", async () => {
  const h = makeHarness({ engineFactory: () => Promise.reject(new Error("creation boom")) });
  await assert.rejects(h.run({ timesSec: [0, 0.1] }), /creation boom/);
  assertRestored(h, false, true);
  await drain();
  assert.equal(h.engineDisposeCalls, 0);
  assert.equal(h.createManualCalls, 0);
});

test("source identity predicate is captured once; a stale source aborts mid-replay without re-snapshotting", async () => {
  const h = makeHarness({
    stepUpdate: () => {
      h.sourceCurrent = false;
      return { state: { base: { clip: "wave" } }, durationMs: 0, warnings: [], fallback: false, swapLaptop: false };
    },
  });
  await assert.rejects(h.run({ timesSec: [0, 0.1] }), /pack changed during replay/);
  assert.equal(h.replaySourceCalls, 1, "replaySource is not re-snapshotted (no cloning) per tick/await");
  assert.equal(h.replayPredicateCalls, 1, "the O(1) predicate is captured once");
  assert.equal(h.manual.setStateCalls.length, 0, "stale source never reaches the mixer");
  assertRestored(h);
});

test("a fallen-back worker fails the capture instead of sampling the stale pose as success", async () => {
  const upd = makeHarness({
    stepUpdate: (_c, idx) => idx === 0
      ? { state: { base: { clip: "wave" } }, durationMs: 0, warnings: [], fallback: false, swapLaptop: false }
      : { state: { fallback: true }, durationMs: 0, warnings: [], fallback: true, swapLaptop: false },
  });
  await assert.rejects(upd.run({ timesSec: [0, 0.2] }), /update engine fell back/);
  assertRestored(upd);

  const leg = makeHarness({
    contract: "legacy",
    legacyTick: dtMs => dtMs === 50
      ? { intent: null, durationMs: 0, warnings: [], fallback: true }
      : { intent: null, durationMs: 0, warnings: [], fallback: false },
  });
  await assert.rejects(leg.run({ timesSec: [0, 0.2] }), /legacy engine fell back/);
  assertRestored(leg);
});

test("clip readiness rejection fails before state application and restores live state", async () => {
  const h = makeHarness({
    stepState: () => ({ base: { clip: "wave" } }),
    manual: { ready: () => Promise.reject(new Error("studio mixer clip(s) unavailable: wave")) },
  });
  await assert.rejects(h.run({ timesSec: [0, 0.1] }), /unavailable: wave/);
  assert.equal(h.manual.setStateCalls.length, 0);
  assertRestored(h);
});

test("deadline expiry during stepping aborts and restores; an already-exceeded deadline never holds", async () => {
  const clocked = makeHarness({
    stepUpdate: () => {
      clocked.fakeNow += 5000;
      return { state: { base: { clip: "wave" } }, durationMs: 0, warnings: [], fallback: false, swapLaptop: false };
    },
  });
  await assert.rejects(
    clocked.run({ timesSec: [0, 0.1] }, { deadlineMs: 1000, now: () => clocked.fakeNow }),
    /deadline exceeded/,
  );
  assertRestored(clocked);

  const pre = makeHarness({});
  pre.fakeNow = 5000;
  await assert.rejects(
    pre.run({ timesSec: [0, 0.1] }, { deadlineMs: 1000, now: () => pre.fakeNow }),
    /deadline exceeded/,
  );
  assert.equal(pre.sessionHoldCalls, 0, "an already-exceeded deadline fails before any hold");
  assert.equal(pre.createEngineCalls, 0);
});

test("validation failures reject before any hold; an unavailable source fails cleanly after resume", async () => {
  const cases: Array<[Partial<LayeredReplayOptions>, RegExp]> = [
    [{ timesSec: [0.2, 0.1] }, /non-decreasing/],
    [{ timesSec: [0, 31] }, /within 0\.\.30/],
    [{ timesSec: [0, 1], layered_events: [{ at_sec: 0, kind: "lead:error", payload: { failures: 1 } }], layered_preset: "smoke" }, /mutually exclusive/],
    [{ timesSec: [0, 1], overlay: "skeletal_trace" }, /skeletal_trace is mutually exclusive/],
    [{ timesSec: [0, 1], layered_duration_sec: 0.5 }, /must be >= max/],
    [{ timesSec: [0, 1], layered_events: [{ at_sec: 2, kind: "lead:error", payload: { failures: 1 } }] }, /within the horizon/],
    [{ timesSec: [0, 1], layered_events: [{ at_sec: 0, kind: "   " }] }, /kind must be/],
    [{ timesSec: [0, 1], layered_events: [{ at_sec: 0, kind: "lead:error", payload: 3 as unknown as Rec }] }, /payload must be an object/],
  ];
  for (const [options, pattern] of cases) {
    const h = makeHarness({});
    await assert.rejects(h.run(options), pattern);
    assert.equal(h.sessionHoldCalls, 0, String(pattern));
    assert.equal(h.driverHoldCalls, 0);
    assert.equal(h.createEngineCalls, 0);
    assert.deepEqual(h.stage.guardedLog, []);
  }

  const noSource = makeHarness({ source: null });
  await assert.rejects(noSource.run({ timesSec: [0, 0.1] }), /not ready/);
  assertRestored(noSource, false);
  assert.equal(noSource.createEngineCalls, 0);
});
