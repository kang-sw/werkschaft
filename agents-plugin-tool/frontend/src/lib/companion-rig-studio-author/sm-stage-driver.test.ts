import assert from "node:assert/strict";
import { test } from "node:test";
import * as clipEngine from "../../companion-clip-v2.ts";
import type { Program } from "../companion-clip-v2/compile.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import type { StudioAsset } from "./asset.ts";
import { createStageFrameScheduler, createStudioMixerDriver } from "./sm-stage-driver.ts";
import type { LayeredMixerPreviewAsset, MixerFrameScheduler, StudioMixerSurface } from "./sm-stage-driver.ts";

const settle = () => new Promise<void>(resolve => setImmediate(resolve));

function makeAsset(ref: string, opts: { loop?: boolean; mark?: { at: number; name: string } } = {}): StudioAsset {
  const key = ref.startsWith("std:") ? ref.slice(ref.indexOf("/") + 1) : ref;
  const steps: unknown[][] = [["bone", "head", 0, 0, 0]];
  if (opts.mark) steps.push(["at", opts.mark.at], ["mark", opts.mark.name]);
  steps.push(["at", 1], ["bone", "head", 0, 15, 0]);
  const raw = JSON.stringify({
    schema: "ws-companion-clip/v2",
    key,
    dur: 1,
    loop: opts.loop ?? false,
    steps,
  });
  const checked = clipEngine.validateClipV2(raw, key);
  const program = clipEngine.compileClosure({
    root: ref,
    clips: new Map([[ref, { source: "v2", ...checked }]]),
  });
  const info = clipEngine.createPlayback(program).info;
  return { engine: clipEngine, document: checked.document, program, duration: info.duration / 1000, loop: info.loop };
}

function harness(opts: { cold?: Record<string, StudioAsset>; warm?: Record<string, StudioAsset>; callFrameInPreview?: boolean } = {}) {
  const owner = { selectedKey: "mine", playTime: 1.5, v2Total: 3, playing: true };
  const log: string[] = [];
  const marks: Array<{ name: string; clipKey: string; timeSec: number }> = [];
  const diagnostics: string[] = [];
  const frames: Array<(nowMs: number) => void> = [];
  const pendingLoads: Array<{ key: string; resolve: () => void }> = [];
  let holdLoads = false;
  let busy = false;
  let nowMs = 1000;
  let lastPreviewAsset: LayeredMixerPreviewAsset | null = null;
  const warm = new Map<string, StudioAsset>(Object.entries(opts.warm ?? {}));
  const cold = new Map<string, StudioAsset>(Object.entries(opts.cold ?? {}));

  const scheduler: MixerFrameScheduler = {
    now: () => nowMs,
    requestFrame(cb) {
      frames.push(cb);
      return () => {
        const idx = frames.indexOf(cb);
        if (idx >= 0) frames.splice(idx, 1);
      };
    },
  };

  const surface: StudioMixerSurface = {
    has: key => warm.has(key) || cold.has(key),
    programOf: key => warm.get(key)?.program ?? null,
    loadAsset(key) {
      log.push("load " + key);
      const asset = cold.get(key) ?? null;
      return new Promise<StudioAsset | null>(resolve => {
        const finish = () => resolve(asset);
        if (holdLoads) pendingLoads.push({ key, resolve: finish });
        else finish();
      });
    },
    engine: () => clipEngine,
    busy: () => busy,
    applyPreview(asset, _elapsed, dt) {
      lastPreviewAsset = asset;
      log.push("preview " + dt.toFixed(3));
      if (opts.callFrameInPreview !== false) asset.frame(dt, { anchor: () => undefined }, { scrub: false });
    },
    suspendStageTransport(on) {
      log.push("suspend-transport " + on);
    },
    restorePreview() {
      log.push("restore");
    },
    onMark(name, clipKey, timeSec) {
      marks.push({ name, clipKey, timeSec });
    },
    onDiagnostic(message) {
      diagnostics.push(message);
    },
  };

  const driver = createStudioMixerDriver(surface, (_ms, fn) => { fn(); return () => undefined; }, scheduler);

  return {
    owner, log, marks, diagnostics, frames, pendingLoads, warm, cold, driver,
    getLastPreview: () => lastPreviewAsset,
    setBusy: (on: boolean) => { busy = on; },
    setHoldLoads: (on: boolean) => { holdLoads = on; },
    tickRaf(dtMs = 16) {
      nowMs += dtMs;
      const batch = frames.splice(0);
      for (const cb of batch) cb(nowMs);
    },
  };
}

test("setMixerState plays through createLayeredClipMixer without mutating owner selection, playhead, or play state", () => {
  const idle = makeAsset("idle", { loop: true });
  const h = harness({ warm: { idle } });
  const snapshot = { ...h.owner };

  h.driver.setMixerState({ base: { clip: "idle", loop: true }, expression: "happy", gaze: "camera" });
  assert.equal(h.driver.active(), true);
  assert.equal(h.driver.mixerState()?.layers[0]?.clip, "idle");

  h.driver.step(0.05);
  assert.equal(h.getLastPreview()?.active(), true);
  assert.equal(h.getLastPreview()?.expression(), "happy");
  assert.equal(h.getLastPreview()?.gaze(), "camera");
  assert.ok(h.log.includes("suspend-transport true"), "pauses stage transport without altering state.playing");
  assert.deepEqual(h.owner, snapshot, "owner selection, playhead, and play state are untouched");

  h.driver.stop();
  assert.equal(h.driver.active(), false);
  assert.equal(h.getLastPreview()?.active(), false);
  assert.equal(h.driver.mixerState(), null);
  assert.deepEqual(h.log.slice(-2), ["restore", "suspend-transport false"], "restores preview and releases transport suspension");
  assert.deepEqual(h.owner, snapshot, "stopping restores preview without mutating owner state");
});

test("cold clips warm asynchronously and activate seamlessly on subsequent frames", async () => {
  const wave = makeAsset("std:motion/wave");
  const h = harness({ cold: { "std:motion/wave": wave } });
  h.setHoldLoads(true);

  h.driver.setMixerState({ base: { clip: "std:motion/wave" } });
  assert.equal(h.driver.mixerState(), null, "cold clip is still loading");
  assert.equal(h.pendingLoads.length, 1);

  h.pendingLoads.shift()!.resolve();
  await settle();
  h.driver.step(0.05);
  assert.equal(h.driver.mixerState()?.layers[0]?.clip, "std:motion/wave", "warmed clip activates on next frame");
});

test("playLegacyBeat adapts through legacy-adapter and honors busy / stop / invalidatePack", async () => {
  const wave = makeAsset("std:motion/wave");
  const h = harness({ cold: { "std:motion/wave": wave } });

  const ok = await h.driver.playLegacyBeat({ gesture: "wave", expression: "relaxed", gaze: "prop:laptop" }, "std:motion/wave", 1);
  assert.equal(ok, true);
  assert.equal(h.driver.mixerState()?.layers[0]?.clip, "std:motion/wave");
  h.driver.step(0.05);
  assert.equal(h.getLastPreview()?.expression(), "relaxed");
  assert.equal(h.getLastPreview()?.gaze(), "prop:laptop");

  // Stopping while idle is a no-op; double stop only restores once.
  h.log.length = 0;
  h.driver.stop();
  h.driver.stop();
  assert.deepEqual(h.log, ["restore", "suspend-transport false"]);

  // Busy blocks resolve, playLegacyBeat, and setMixerState.
  h.setBusy(true);
  assert.equal(h.driver.deps.resolve(["std:motion/wave"]), null);
  assert.equal(await h.driver.playLegacyBeat({ gesture: "wave" }, "std:motion/wave", 2), false);
  h.driver.setMixerState({ base: { clip: "std:motion/wave" } });
  assert.equal(h.driver.active(), false);

  // invalidatePack forces a reload on next warm.
  h.setBusy(false);
  h.log.length = 0;
  h.driver.invalidatePack("std:motion/wave");
  await h.driver.playLegacyBeat({ gesture: "wave" }, "std:motion/wave", 3);
  assert.ok(h.log.includes("load std:motion/wave"));
});

test("live simulator playback fires clip marks and spawn fallback diagnostic matches live mixer", () => {
  const marked = makeAsset("std:motion/wave", { mark: { at: 0.2, name: "apex" } });
  const h = harness({ warm: { "std:motion/wave": marked } });

  h.driver.setMixerState({
    base: { clip: "std:motion/wave" },
    spawns: [{ id: "sparkle", seq: 1 }],
  });
  h.driver.step(0.1);
  assert.equal(h.marks.length, 0);
  h.driver.step(0.15);
  assert.equal(h.marks.length, 1);
  assert.equal(h.marks[0]!.name, "apex");
  assert.equal(h.marks[0]!.clipKey, "wave", "std clip mark key is canonicalized to timing ID");
  assert.ok(h.diagnostics.some(d => d.includes("sparkle")), "missing spawn renderer logs diagnostic");
});

test("in-memory dirty Program from programOf overrides cached cold program", async () => {
  const original = makeAsset("idle", { loop: true });
  const edited = makeAsset("idle", { loop: false, mark: { at: 0.1, name: "edited_mark" } });
  const h = harness({ cold: { idle: original } });
  await h.driver.playLegacyBeat({ clip: "idle" }, "idle", 1);
  h.driver.stop();

  h.warm.set("idle", edited);
  h.driver.setMixerState({ base: { clip: "idle", seq: 2 } });
  h.driver.step(0.15);
  assert.equal(h.marks.length, 1);
  assert.equal(h.marks[0]!.name, "edited_mark", "dirty in-memory program takes precedence");
  const state = h.driver.mixerState();
  assert.equal(state?.layers[0]?.loop, false);
});

test("createStageFrameScheduler drives mixer frames through the single stage rAF hook without starting a second loop", () => {
  const idle = makeAsset("idle", { loop: true });
  const owner = { selectedKey: "mine", playTime: 0.75, v2Total: 1.5, playing: true };
  let registeredDriver: ((nowMs: number) => void) | null = null;
  let setCalls = 0;
  let clearCalls = 0;
  let previews = 0;
  let transportSuspended: boolean | null = null;
  let restored = 0;

  const fakeStage = {
    setFrameDriver(fn: ((nowMs: number) => void) | null) {
      registeredDriver = fn;
      if (fn) setCalls++;
      else clearCalls++;
    },
  };

  const driver = createStudioMixerDriver({
    has: key => key === "idle",
    programOf: key => key === "idle" ? idle.program : null,
    loadAsset: async () => null,
    engine: () => clipEngine,
    busy: () => false,
    applyPreview(asset, _elapsed, dt) {
      previews++;
      asset.frame(dt, { anchor: () => undefined }, { scrub: false });
    },
    suspendStageTransport(on) { transportSuspended = on; },
    restorePreview() { restored++; },
  }, (_ms, fn) => { fn(); return () => undefined; }, createStageFrameScheduler(() => fakeStage, () => 100));

  driver.setMixerState({ base: { clip: "idle", loop: true } });
  assert.equal(typeof registeredDriver, "function", "registers frame driver on the single stage rAF");
  assert.equal(setCalls, 1);
  assert.equal(transportSuspended, true);

  // Two ticks from the stage's single rAF advance the mixer and keep re-arming the same hook.
  registeredDriver!(100);
  assert.equal(previews, 1);
  assert.equal(typeof registeredDriver, "function", "re-arms stage frame driver for next single-rAF tick");
  registeredDriver!(150);
  assert.equal(previews, 2);
  assert.ok((driver.mixerState()?.layers[0]?.time ?? 0) > 0.05, "stage rAF ticks advance mixer clock");

  // Stopping detaches the stage frame driver, restores owner preview, and leaves owner state untouched.
  driver.stop();
  assert.equal(registeredDriver, null, "stop detaches stage frame driver");
  assert.ok(clearCalls >= 1);
  assert.equal(restored, 1);
  assert.equal(transportSuspended, false);
  assert.deepEqual(owner, { selectedKey: "mine", playTime: 0.75, v2Total: 1.5, playing: true });
});

test("preview descriptor carries reflex and breakout and clears them on stop", () => {
  const h = harness();
  const reflex = { blink: "off" as const };
  const breakout = { mode: "roam" as const, seq: 1 };
  h.driver.setMixerState({ reflex, breakout });
  h.driver.step(0.05);
  const preview = h.getLastPreview()!;
  assert.deepEqual(preview.reflex(), reflex);
  assert.deepEqual(preview.breakout(), breakout);
  h.driver.stop();
  assert.equal(preview.reflex(), undefined);
  assert.equal(preview.breakout(), undefined);
});
