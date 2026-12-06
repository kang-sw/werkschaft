import assert from "node:assert/strict";
import test from "node:test";
import * as port from "./lens-water-sim.ts";
import type { LensWaterSim } from "./lens-water-sim.ts";
// @ts-expect-error The independent ESM numerical reference has no declarations.
import * as reference from "../../../../../ai-docs/assets/mockups/261206/midwater-breach/midwater-breach-sim.js";

function assertSim(a: LensWaterSim, b: LensWaterSim): void {
  assert.equal(a.time, b.time); assert.equal(a.isWet(), b.isWet());
  assert.equal(a.alive, b.alive); assert.equal(a.aspect, b.aspect); assert.equal(a.seedUnit, b.seedUnit);
  assert.deepEqual(a.stats(), b.stats());
  const ak = new Float32Array(port.MAX_KERNELS * 6), bk = new Float32Array(port.MAX_KERNELS * 6);
  assert.equal(a.kernels(ak), b.kernels(bk));
  assert.deepEqual(ak, bk);
  assert.equal(a.segCount, b.segCount);
  assert.deepEqual(a.segments.subarray(0, a.segCount * 8), b.segments.subarray(0, b.segCount * 8));
}

test("lens sim constants agree with the independent reference", () => {
  for (const name of ["SIM_STEP", "KS", "ISO", "R_NORM", "FILM_END", "TRAIL_T", "HAZE_T", "DRY_T", "TIME_NORM", "MAX_DROPS", "MAX_KERNELS"] as const) {
    assert.deepEqual(port[name], reference[name]);
  }
});

test("fixed-seed reset and mixed fixed-step frames produce identical kernels, trails and wet state", () => {
  for (const seed of [0, 0.618034, 0.99999, -0.25]) for (const aspect of [0.2, 0.75, 1.6, 3.2]) {
    const a = port.createLensWaterSim(), b = reference.createLensWaterSim();
    a.reset(seed, aspect, 0.62); b.reset(seed, aspect, 0.62); assertSim(a, b);
    for (let k = 0; k < 85; k++) {
      const dt = [0, 0.001, 0.015, 0.032, 0.25, 0.5, -1][k % 7]!;
      const line = 0.5 - Math.min(1.5, k / 15);
      a.step(dt, line); b.step(dt, line); assertSim(a, b);
    }
    assert.equal(a.isWet(), false);
    a.clear(); b.clear(); assertSim(a, b);
  }
});

test("advanceTo matches reference replay at capture ages and hard drying boundary", () => {
  const a = port.createLensWaterSim(), b = reference.createLensWaterSim();
  for (const seed of [0.1234, 0.618034, 0.236068]) for (const aspect of [0.75, 1.6, 2.5]) {
    for (const age of [0, 0.016, 0.4, 0.405, 1.5, 3.5, 4.6, 7.1]) {
      a.advanceTo(age, seed, aspect, -0.6); b.advanceTo(age, seed, aspect, -0.6);
      assertSim(a, b);
    }
  }
});

test("snapshot preserves partial substeps, RNG, friction and wet history across reload", () => {
  const a = port.createLensWaterSim(), b = port.createLensWaterSim();
  a.reset(0.618034, 1.6, 0.9);
  for (let k = 0; k < 14; k++) a.step(0.033, -0.2);
  a.key = "capture"; b.restore(a.snapshot()); assertSim(a, b); assert.equal(b.key, "capture");
  for (let k = 0; k < 80; k++) {
    a.step(0.033, -0.4); b.step(0.033, -0.4); assertSim(a, b);
  }
});

test("prepare reserves wet grid before emergence and reset reuses its storage", () => {
  const a = port.createLensWaterSim();
  a.prepare(1.6); a.reset(0.618034, 1.6); a.step(0.04, -0.3);
  const saved = a.snapshot();
  a.reset(0.618034, 1.6); a.step(0.04, -0.3);
  assert.deepEqual(a.snapshot(), saved);
});
