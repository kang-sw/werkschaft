import assert from "node:assert/strict";
import { test } from "node:test";
import * as clipEngine from "../../companion-clip-v2.ts";
import { createLayeredClipMixer } from "../companion-clip-v2/layered-mixer.ts";
import type { Program } from "../companion-clip-v2/compile.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import type { SandboxDiagnostic, SandboxHost, SandboxLoad, SandboxResult, SandboxState } from "../companion-state-machine/host.ts";
import type { MixerState, MixerUpdate } from "../companion-state-machine/types.ts";
import type { StudioAsset } from "./asset.ts";
import { SIM_PRESETS } from "./sm-presets.ts";
import { createSimSession } from "./sm-session.ts";
import { createStudioMixerDriver } from "./sm-stage-driver.ts";

const EMPTY_INPUTS = { anchor: () => undefined };

function compileAsset(key: string, header: Record<string, unknown>, steps: unknown[][]): StudioAsset {
  const raw = JSON.stringify({ schema: "ws-companion-clip/v2", key, ...header, steps });
  const checked = clipEngine.validateClipV2(raw, key);
  const program = clipEngine.compileClosure({
    root: key,
    clips: new Map([[key, { source: "v2", ...checked }]]),
  });
  const info = clipEngine.createPlayback(program).info;
  return { engine: clipEngine, document: checked.document, program, duration: info.duration / 1000, loop: info.loop };
}

const makeBaseAsset = () => compileAsset("desk_loop", { dur: 2.0, loop: true }, [
  ["mark", "intro"], ["bone", "spine", 0, 0, 0],
  ["at", 0.5], ["mark", "groove"], ["bone", "spine", 2, 0, 0],
  ["at", 1.5], ["mark", "outro"], ["bone", "spine", -2, 0, 0],
]);

const makeOverlayAsset = () => compileAsset("wave_hi", { dur: 0.6, loop: false, fade: [0.1, 0.1], mask: "upper" }, [
  ["bone", "rightUpperArm", 0, 0, -20],
  ["at", 0.25], ["mark", "wave_peak"], ["bone", "rightUpperArm", 0, 0, -60],
  ["at", 0.6], ["bone", "rightUpperArm", 0, 0, -20],
]);

test("Studio mixer driver produces identical layer weights and times to live createLayeredClipMixer", () => {
  const assets = new Map<string, StudioAsset>([
    ["desk_loop", makeBaseAsset()],
    ["wave_hi", makeOverlayAsset()],
  ]);
  const resolveProgram = (key: string): Program | null => assets.get(key)?.program ?? null;

  const liveMarks: string[] = [];
  const studioMarks: string[] = [];
  const liveMixer = createLayeredClipMixer(resolveProgram, {
    onMark: (name, clipKey, timeSec) => liveMarks.push(`${clipKey}:${name}@${timeSec.toFixed(2)}`),
  });
  const owner = { selectedKey: "owner_clip", playTime: 0.75, v2Total: 1.25, playing: false };

  const studioDriver = createStudioMixerDriver({
    has: key => assets.has(key),
    programOf: key => assets.get(key)?.program ?? null,
    loadAsset: async key => assets.get(key) ?? null,
    engine: () => clipEngine,
    busy: () => false,
    applyPreview: (asset, _elapsed, dt) => { asset.frame(dt, EMPTY_INPUTS, { scrub: false }); },
    restorePreview: () => {},
    onMark: (name, clipKey, timeSec) => studioMarks.push(`${clipKey}:${name}@${timeSec.toFixed(2)}`),
  }, (_ms, fn) => { fn(); return () => undefined; }, {
    now: () => 0,
    requestFrame: () => () => undefined,
  });

  const script: Array<{ atStep: number; state: MixerState }> = [
    { atStep: 0, state: { base: { clip: "desk_loop", loop: true } } },
    { atStep: 4, state: { base: { clip: "desk_loop", loop: true }, overlays: [{ id: "greet", clip: "wave_hi", seq: 1, fadeInMs: 100, fadeOutMs: 100 }] } },
    { atStep: 18, state: { base: { clip: "desk_loop", loop: true }, overlays: [{ id: "greet", clip: "wave_hi", seq: 2, fadeInMs: 100, fadeOutMs: 100 }] } },
    { atStep: 28, state: { base: { clip: "desk_loop", section: "groove", loop: true, crossfadeMs: 150 } } },
  ];

  const dt = 0.05;
  for (let step = 0; step < 40; step++) {
    const change = script.find(entry => entry.atStep === step);
    if (change) {
      liveMixer.setState(change.state);
      studioDriver.setMixerState(change.state);
    }
    liveMixer.frame(dt, EMPTY_INPUTS, { scrub: false });
    studioDriver.step(dt);

    const liveState = liveMixer.state();
    const studioState = studioDriver.mixerState();
    assert.deepEqual(studioState, liveState, `step ${step} layer states match live mixer identically`);
  }

  assert.deepEqual(studioMarks, liveMarks, "marks emitted during simulator playback match live mixer identically");
  assert.ok(studioMarks.some(m => m.startsWith("wave_hi:wave_peak@")), "masked overlay mark fired");
  assert.deepEqual(owner, { selectedKey: "owner_clip", playTime: 0.75, v2Total: 1.25, playing: false });
});

test("scrub stays silent while live simulator playback queues clip:mark and session:switch/swapLaptop cycle cleanly", async () => {
  const wave = makeOverlayAsset();
  const scrubMarks: string[] = [];
  const pb = clipEngine.createPlayback(wave.program);
  pb.eval(0.25, EMPTY_INPUTS, { scrub: true, onMark: name => scrubMarks.push(name) });
  assert.deepEqual(scrubMarks, [], "scrubbing Studio preview emits zero marks");

  const queuedEvents: unknown[] = [];
  const mixerListeners = new Set<(u: MixerUpdate) => void>();
  const swapListeners = new Set<(epoch: number) => void>();
  let getEpoch: (() => number | undefined) | undefined;
  let state: SandboxState = { status: "idle" };

  const fakeHost: SandboxHost = {
    async load(spec: SandboxLoad) {
      state = { status: "active", packId: spec.packId, etag: spec.etag, generationId: 1 };
      return state;
    },
    async onEvent(): Promise<SandboxResult> { return { intent: null, durationMs: 0, warnings: [], fallback: false }; },
    async tick(): Promise<SandboxResult> { return { intent: null, durationMs: 0, warnings: [], fallback: false }; },
    async probe() { return null; },
    async retry() { return state; },
    dispose() {},
    state: () => state,
    onDiagnostic: (_l: (d: SandboxDiagnostic) => void) => () => undefined,
    startTicker: () => () => undefined,
    onMixerState: l => { mixerListeners.add(l); return () => mixerListeners.delete(l); },
    onSwapLaptop: l => { swapListeners.add(l); return () => swapListeners.delete(l); },
    startUpdateTicker: (_getCtx, _onState, ep) => { getEpoch = ep; return () => { getEpoch = undefined; }; },
    setPaused() {},
    isUpdateActive: () => true,
    contract: () => "update",
    queueEvent(ev) { queuedEvents.push(ev); return true; },
  };

  let restored = 0;
  let session!: ReturnType<typeof createSimSession>;
  const driver = createStudioMixerDriver({
    has: key => key === "wave_hi",
    programOf: key => key === "wave_hi" ? wave.program : null,
    loadAsset: async key => key === "wave_hi" ? wave : null,
    engine: () => clipEngine,
    busy: () => false,
    applyPreview: (asset, _elapsed, dt) => { asset.frame(dt, EMPTY_INPUTS, { scrub: false }); },
    restorePreview: () => { restored++; },
    onMark: (name, clipKey, timeSec, frameToken) => session.clipMark(name, clipKey, timeSec, frameToken),
    onDiagnostic: message => session.mixerDiagnostic(message),
  }, (_ms, fn) => { fn(); return () => undefined; }, { now: () => 0, requestFrame: () => () => undefined });

  session = createSimSession({
    fetch: async () => new Response("export function update() { return null; }", { status: 200 }),
    createHost: () => fakeHost,
    broadcast() {},
    now: () => 10_000,
    builtins: () => ({}),
    catalogOf: () => ({ clips: ["wave_hi"], expressions: [], gestures: [] }),
    mixer: driver,
  });

  await session.pack({ id: "p", rev: "r1", manifest: { stateMachine: "state-machine.js" }, editable: true });
  session.setActive(true);

  for (const l of mixerListeners) l({ base: { clip: "wave_hi", seq: 1 }, spawns: [{ id: "spark", seq: 1 }] });
  driver.step(0.1);
  driver.step(0.2);
  assert.ok(queuedEvents.some(e => (e as { kind: string; payload: { mark: string } }).kind === "clip:mark"
    && (e as { payload: { mark: string } }).payload.mark === "wave_peak"), "simulator mixer playback queues clip:mark");
  assert.ok(session.view().log.some(entry => entry.kind === "warning" && entry.literal && entry.key.includes("spark")),
    "mixer diagnostics (spawn fallback) surface in simulator log");

  await session.preset(SIM_PRESETS.find(p => p.id === "session_switch")!);
  assert.equal(session.view().pendingLaptopSwap, true);
  const epoch = getEpoch?.();
  assert.equal(epoch, 1);
  for (const l of swapListeners) l(epoch!);
  assert.equal(session.view().pendingLaptopSwap, false);
  assert.ok(session.view().log.some(entry => entry.literal && entry.key.includes("swapLaptop")));

  session.stopPlayback();
  assert.equal(driver.active(), false);
  assert.equal(restored, 1, "stopping restores owner preview once");
});

test("clipMark enforces shared 4/frame and 16/sec bounds with drop diagnostics and honors hidden-panel power rule", async () => {
  const queuedEvents: unknown[] = [];
  const pauseCalls: boolean[] = [];
  let nowMs = 50_000;
  const fakeHost: SandboxHost = {
    async load() { return { status: "active", packId: "p", etag: "r1", generationId: 1 }; },
    async retry() { return { status: "active", packId: "p", etag: "r1", generationId: 1 }; },
    async onEvent() { return { intent: null, durationMs: 0, warnings: [], fallback: false }; },
    async tick() { return { intent: null, durationMs: 0, warnings: [], fallback: false }; },
    async probe() { return null; },
    startTicker: () => () => undefined,
    state: () => ({ status: "active", packId: "p", etag: "r1", generationId: 1 }),
    onDiagnostic: () => () => undefined,
    contract: () => "update",
    isUpdateActive: () => true,
    onMixerState: () => () => undefined,
    onSwapLaptop: () => () => undefined,
    startUpdateTicker: () => () => undefined,
    setPaused(paused) { pauseCalls.push(paused); },
    queueEvent(event) { queuedEvents.push(event); return true; },
    dispose() {},
  };

  const session = createSimSession({
    fetch: async () => new Response("export function update() { return null; }", { status: 200 }),
    createHost: () => fakeHost,
    broadcast() {},
    now: () => nowMs,
    builtins: () => ({}),
    catalogOf: () => ({ clips: ["wave_hi"], expressions: [], gestures: [] }),
  });

  await session.pack({ id: "p", rev: "r1", manifest: { stateMachine: "state-machine.js" }, editable: true });
  pauseCalls.length = 0;

  // Hidden panel: preset and clipMark must never unpause the 20 Hz ticker or emit marks.
  await session.preset(SIM_PRESETS.find(p => p.id === "session_switch")!);
  session.clipMark("hidden_mark", "wave_hi", 0.1, 1);
  assert.equal(pauseCalls.includes(false), false, "hidden panel never unpauses 20 Hz update ticker");
  assert.equal(queuedEvents.some(e => (e as { kind: string }).kind === "clip:mark"), false, "hidden panel suppresses clip:mark");

  // Active panel: 4/frame cap drops the 5th mark in the same frameToken and logs a diagnostic.
  session.setActive(true);
  queuedEvents.length = 0;
  for (let i = 0; i < 6; i++) session.clipMark("m" + i, "wave_hi", i * 0.05, 100);
  assert.equal(queuedEvents.length, 4, "4/frame cap accepts exactly 4 marks in one frame");
  assert.ok(session.view().log.some(entry => entry.kind === "warning" && entry.literal && entry.key.includes("clip:mark dropped")),
    "dropped mark logs bounded warning diagnostic");

  // 16/sec cap across distinct frames within 1 second drops marks beyond 16 total.
  for (let f = 101; f <= 105; f++) {
    for (let i = 0; i < 4; i++) session.clipMark("s" + f + "_" + i, "wave_hi", 0.1, f);
  }
  assert.equal(queuedEvents.length, 16, "16/sec cap bounds total marks in a 1000 ms window");

  // Advancing 1000 ms reopens the rolling window.
  nowMs += 1000;
  session.clipMark("after_window", "wave_hi", 0.9, 200);
  assert.equal(queuedEvents.length, 17, "rolling 1000 ms window reopens after 1 second");
});
