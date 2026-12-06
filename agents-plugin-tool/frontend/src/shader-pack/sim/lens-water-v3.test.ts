import assert from "node:assert/strict";
import test from "node:test";
import { createLensWaterV3, lineOf } from "./lens-water-v3.ts";
import type { SimPreset, SimStepInput } from "./types.ts";
import { recordingGL } from "./recording-gl.test.ts";
import { SignalBank } from "../signals.ts";
import type { ShaderPackManifest } from "../manifest-types.ts";
import { ISO, HAZE_T, TIME_NORM, MAX_KERNELS, createLensWaterSim } from "./lens-water-sim.ts";
// @ts-expect-error The independent ESM numerical reference has no declarations.
import { createBreachState, camYFromElevation } from "../../../../../ai-docs/assets/mockups/261206/midwater-breach/midwater-breach-state.js";
// @ts-expect-error The independent ESM numerical reference has no declarations.
import { createLensWaterSim as referenceSim } from "../../../../../ai-docs/assets/mockups/261206/midwater-breach/midwater-breach-sim.js";

const w = 1280, h = 720, aspect = w / h;
const frame = (camY: number, dtSeconds = 1 / 30, hold = false): SimStepInput => ({
  camY, dtSeconds, timeSeconds: 42, width: w, height: h, hold,
});
const smoothstep = (a: number, b: number, x: number): number => {
  const t = Math.min(1, Math.max(0, (x - a) / (b - a)));
  return t * t * (3 - 2 * t);
};
const asFloat = (values: readonly number[]): number[] => [...new Float32Array(values)];

function bank(): SignalBank {
  return new SignalBank({ passes: [{ type: "sim", id: "water", preset: "lens-water-v3", outputs: { field: "field", trail: "trail" } }] } as unknown as ShaderPackManifest);
}

test("dry glass draws, binds and uploads nothing after allocation, including held empty poses", () => {
  const r = recordingGL(), sim = createLensWaterV3(r.gl); sim.ensure(w, h);
  r.reset();
  for (let k = 0; k < 50; k++) sim.step(frame(-1.6));
  sim.pose({ camY: -1.6 }); sim.step(frame(-1.6, 0, true));
  assert.equal(r.calls.length, 0); assert.equal(r.uploads.length, 0);
  assert.equal(sim.isActive(), false);
  assert.deepEqual([...sim.uniforms.uWater], [0, 0, 0, 1]);
  assert.deepEqual([...sim.uniforms.uWaterTex], asFloat([1, 1, ISO, 1]));
  sim.step(frame(1)); assert.ok(r.calls.length > 0);
  r.reset(); sim.step(frame(-0.2));
  assert.equal(r.calls.length, 0); assert.equal(r.uploads.length, 0);
});

test("live breach integration and uniform packing follow the reference pass formulas on every frame", () => {
  for (const float of [true, false]) {
    const r = recordingGL({ float }), sim = createLensWaterV3(r.gl), signals = bank();
    sim.ensure(w, h);
    const breach = createBreachState(), water = referenceSim();
    let oldE = 1e3, oldP = 1e3;
    const script: Array<[number, number]> = [[0, 0], [0.1, 0.03], [0.28, 0.03]];
    for (let k = 0; k < 15; k++) script.push([0.6, 0.03]);
    script.push([0.1, 0], [0.6, 0], [0, 0.03], [0.6, 0.03]);
    for (let k = 0; k < 240; k++) script.push([0.6, 0.03]);
    for (const [elevation, dt] of script) {
      const u = breach.update(elevation, dt), line = 0.5 - 0.5 * u.camY / 0.5;
      if (u.timers[1] < oldP || u.camY < -0.05) water.clear();
      else if (u.timers[0] < oldE) water.reset(u.timers[2], aspect, Math.max(0.62, u.breach[1]));
      else water.step(dt, line);
      oldE = u.timers[0]; oldP = u.timers[1];
      r.reset(); sim.step(frame(u.camY, dt)); sim.publish(signals);
      assert.deepEqual([...sim.uniforms.uBreach], asFloat(u.breach));
      assert.deepEqual([...sim.uniforms.uBreachT], asFloat(u.timers));
      assert.equal(signals.get("breachActive"), Number(breach.isActive()));
      assert.equal(signals.get("lensWet"), Number(water.isWet()));
      assert.equal(signals.get("emergeEnergy"), u.breach[1]); assert.equal(signals.get("plungeEnergy"), u.breach[2]);
      assert.equal(signals.get("camTilt"), u.camera[2]);
      if (water.isWet()) {
        const t = water.time;
        assert.deepEqual([...sim.uniforms.uWater], asFloat([t, 1, 0.8 * (1 - smoothstep(0.15, HAZE_T, t)), float ? 1 : 0.25]));
        assert.deepEqual([...sim.uniforms.uWaterTex], asFloat([1 / 512, 1 / 288, ISO, TIME_NORM]));
        assert.ok(r.calls.some(c => c.name.startsWith("drawArrays")));
      } else {
        assert.deepEqual([...sim.uniforms.uWater], [0, 0, 0, 1]);
        assert.deepEqual([...sim.uniforms.uWaterTex], asFloat([1, 1, ISO, 1]));
        assert.equal(r.calls.length, 0);
      }
    }
    assert.equal(sim.isActive(), false);
  }
});

test("held pose replay keys match reference and identical poses preserve exact state", () => {
  const r = recordingGL(), sim = createLensWaterV3(r.gl), breach = createBreachState(), water = referenceSim();
  sim.ensure(w, h);
  let key = "";
  for (const elevation of [0.6, 0.18, 0]) for (const age of [0, 0.4, 1.5, 3.5, 7.1]) {
    const u = breach.pose({ elevation, emergeAge: age });
    const line = lineOf(u.camY);
    const nextKey = u.timers[0] < 100 && u.camY > 0
      ? `${u.timers[0]}|${u.timers[2]}|${aspect.toFixed(4)}|${line.toFixed(4)}` : "";
    if (nextKey !== key) {
      key = nextKey;
      if (key) water.advanceTo(age, u.timers[2], aspect, line, u.breach[1] > 0 ? 1 : 0);
      else water.clear();
    }
    sim.pose({ camY: u.camY, emergeAge: age }); sim.step(frame(u.camY, 0, true));
    const saved = sim.snapshot(), actual = createLensWaterSim(); actual.restore(saved.water);
    assert.equal(actual.time, water.time); assert.equal(actual.isWet(), water.isWet());
    const ak = new Float32Array(MAX_KERNELS * 6), bk = new Float32Array(MAX_KERNELS * 6);
    assert.equal(actual.kernels(ak), water.kernels(bk)); assert.deepEqual(ak, bk);
    assert.equal(saved.poseKey, key);
    sim.step(frame(u.camY, 0.25, true)); assert.deepEqual(sim.snapshot(), saved);
  }
});

test("live steps reuse uniform arrays and preallocated CPU/GPU storage even at re-emergence", () => {
  const r = recordingGL(), sim = createLensWaterV3(r.gl);
  sim.ensure(w, h);
  const arrays = Object.values(sim.uniforms);
  sim.step(frame(-1.6, 0)); r.reset();
  const Original = globalThis.Float32Array;
  let allocations = 0;
  globalThis.Float32Array = new Proxy(Original, { construct(target, args) {
    allocations++; return Reflect.construct(target, args);
  } });
  try {
    sim.step(frame(0.8));
    for (let k = 0; k < 15; k++) sim.step(frame(1.2));
    sim.step(frame(-0.2)); sim.step(frame(0.8));
  } finally { globalThis.Float32Array = Original; }
  assert.equal(allocations, 0);
  assert.equal(r.calls.filter(c => c.name.startsWith("create") || c.name === "texImage2D" || c.name === "bufferData").length, 0);
  Object.values(sim.uniforms).forEach((array, i) => assert.equal(array, arrays[i]));
});

test("hot reload preserves breach, fractional sim/RNG state and wet trails, while snapshots are detached", () => {
  const ar = recordingGL(), br = recordingGL();
  const a = createLensWaterV3(ar.gl), b = createLensWaterV3(br.gl);
  a.ensure(w, h); b.ensure(w, h);
  a.step(frame(-1.6, 0)); a.step(frame(0.8));
  for (let k = 0; k < 17; k++) a.step(frame(1.2, 0.033));
  const saved = a.snapshot(); b.restore(saved);
  assert.deepEqual(b.snapshot(), saved);
  for (let k = 0; k < 30; k++) {
    a.step(frame(1.4, 0.033)); b.step(frame(1.4, 0.033));
    assert.deepEqual(a.snapshot(), b.snapshot()); assert.deepEqual(a.uniforms, b.uniforms);
  }
  assert.notDeepEqual(a.snapshot(), saved);
  const trailUploads = br.uploads.filter(upload => upload.data.length % 8 === 0);
  assert.ok(trailUploads.some(upload => upload.data.length >= saved.water.scalar.segCount * 8));
  a.step(frame(-0.2)); b.step(frame(-0.2));
  a.step(frame(0.8)); b.step(frame(0.8));
  assert.deepEqual(a.snapshot(), b.snapshot()); assert.deepEqual(a.uniforms, b.uniforms);
});

test("resize preparation preserves a live physics grid and next emergence needs no new CPU arrays", () => {
  const r = recordingGL(), sim = createLensWaterV3(r.gl); sim.ensure(w, h);
  sim.step(frame(-1.6, 0)); sim.step(frame(0.8)); sim.step(frame(1.2, 0.1));
  const saved = sim.snapshot(); sim.ensure(600, 900);
  assert.deepEqual(sim.snapshot(), saved);
  const Original = globalThis.Float32Array;
  let allocations = 0;
  globalThis.Float32Array = new Proxy(Original, { construct(target, args) {
    allocations++; return Reflect.construct(target, args);
  } });
  try {
    sim.step({ ...frame(-0.2), width: 600, height: 900 });
    sim.step({ ...frame(0.8), width: 600, height: 900 });
  } finally { globalThis.Float32Array = Original; }
  assert.equal(allocations, 0);
});

test("context loss makes zero GL calls, restore rebuilds both targets and uploads preserved history", () => {
  const r = recordingGL(), sim = createLensWaterV3(r.gl); sim.ensure(w, h);
  sim.pose({ camY: 0.8, emergeAge: 0.4 }); sim.step(frame(0.8, 0, true));
  const saved = sim.snapshot(), oldTexture = sim.outputTexture("field");
  r.reset(); sim.onContextLost(); sim.step(frame(0.8, 0, true));
  assert.equal(r.calls.length, 0); assert.equal(sim.outputTexture("field"), null);
  const rr = recordingGL({ float: false }); sim.onContextRestored(rr.gl);
  assert.deepEqual(sim.snapshot(), saved);
  assert.notEqual(sim.outputTexture("field"), oldTexture);
  assert.ok(sim.outputTexture("trail"));
  assert.equal(sim.uniforms.uWater[3], 0.25);
  assert.equal(sim.estimateBytes(w, h), 512 * 288 * 4 * 2);
  assert.ok(rr.uploads.some(upload => upload.data.length === saved.water.scalar.segCount * 8));
  rr.reset(); sim.dispose();
  assert.equal(sim.outputTexture("field"), null); assert.equal(sim.isActive(), false);
  assert.equal(rr.calls.filter(c => c.name === "deleteTexture").length, 2);
});

test("explicit deterministic advanceTo uses the same physics replay and packing as held poses", () => {
  const r = recordingGL(), sim = createLensWaterV3(r.gl); sim.ensure(w, h);
  sim.pose({ camY: camYFromElevation(0.6), emergeAge: 0.4 });
  sim.advanceTo(0.4, 0, aspect, lineOf(camYFromElevation(0.6)));
  assert.equal(sim.uniforms.uWater[1], 1);
  const expected = referenceSim(); expected.advanceTo(0.4, 0, aspect, lineOf(camYFromElevation(0.6)));
  assert.equal(sim.snapshot().water.scalar.t, expected.time);
  assert.throws(() => sim.step({ ...frame(0), width: 500 }), /ensure/);
});

test("rounded capture keys preserve replay identity, including entering hold directly from live frames", () => {
  const r = recordingGL(), sim = createLensWaterV3(r.gl);
  sim.ensure(w, h); sim.step(frame(-1.6, 0)); sim.step(frame(0.8));
  sim.step(frame(1.2, 0.1));
  sim.step(frame(1.2, 0, true));
  const reference = referenceSim();
  const saved = sim.snapshot();
  reference.advanceTo(saved.breach.emergeAge, saved.breach.emergeSeed, aspect, lineOf(1.2));
  assert.equal(saved.water.scalar.t, reference.time);

  sim.pose({ camY: 0.800001, emergeAge: 0.4 }); sim.step(frame(0.800001, 0, true));
  const first = sim.snapshot();
  sim.pose({ camY: 0.800002, emergeAge: 0.4 }); sim.step(frame(0.800002, 0, true));
  assert.equal(sim.snapshot().poseKey, first.poseKey);
  assert.deepEqual(sim.snapshot().water, first.water);
  const other = createLensWaterV3(recordingGL().gl); other.ensure(w, h); other.restore(sim.snapshot());
  sim.step(frame(0.800002, 0, true)); other.step(frame(0.800002, 0, true));
  assert.deepEqual(other.snapshot(), sim.snapshot());
});

test("capture poses discard live crossing seeds and replay the fresh reference", () => {
  const sim = createLensWaterV3(recordingGL().gl), fresh = createLensWaterV3(recordingGL().gl);
  sim.ensure(w, h); fresh.ensure(w, h);
  sim.step(frame(-1.6, 0)); sim.step(frame(0.8)); sim.step(frame(-1.6));
  assert.notEqual(sim.snapshot().breach.plungeSeed, 0);
  for (const pose of [{ camY: -1.6, plungeAge: .3 }, { camY: 2.4, emergeAge: .4 }]) {
    sim.pose(pose); fresh.pose(pose);
    sim.step(frame(pose.camY, 0, true)); fresh.step(frame(pose.camY, 0, true));
    assert.deepEqual(sim.uniforms, fresh.uniforms);
    if (sim.uniforms.uWater[1]) assert.deepEqual(sim.snapshot().water, fresh.snapshot().water);
    assert.equal(sim.snapshot().breach.emergeSeed, 0);
    assert.equal(sim.snapshot().breach.plungeSeed, 0);
  }
});
