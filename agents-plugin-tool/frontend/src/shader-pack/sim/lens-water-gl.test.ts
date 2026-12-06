import assert from "node:assert/strict";
import test from "node:test";
import { createLensWaterGL, estimateLensWaterBytes, FIELD8_SCALE } from "./lens-water-gl.ts";
import { createLensWaterSim } from "./lens-water-sim.ts";
import { recordingGL, renderingCalls } from "./recording-gl.test.ts";
// @ts-expect-error The independent ESM GPU reference has no declarations.
import { createLensWaterGL as referenceGL } from "../../../../../ai-docs/assets/mockups/261206/midwater-breach/midwater-breach-water.js";

for (const options of [{ float: true }, { float: false }, { float: true, rejectHalf: true }]) {
  test("water GPU uploads, draws and shaders match reference: " + JSON.stringify(options), () => {
    const ar = recordingGL(options), br = recordingGL(options);
    const a = createLensWaterGL(ar.gl), b = referenceGL(br.gl), sim = createLensWaterSim();
    assert.equal(a.ensure(1280, 720), b.ensure(1280, 720));
    assert.deepEqual(a.info(), b.info());
    sim.reset(0.618034, 1280 / 720);
    for (const dt of [0, 0.1, 0.25, 0.25, 0.25, 0.25]) {
      sim.step(dt, -0.5);
      a.render(sim, -0.5); b.render(sim, -0.5);
    }
    assert.ok(sim.segCount > 0);
    assert.deepEqual(ar.uploads, br.uploads);
    assert.deepEqual(renderingCalls(ar), renderingCalls(br));
    assert.equal(a.info()[2], options.float && !options.rejectHalf ? 1 : FIELD8_SCALE);
    ar.reset(); br.reset();
    assert.equal(a.ensure(1280, 720), false);
    assert.equal(ar.calls.length, 0);
    a.restampAll(); b.restampAll();
    a.render(sim, -0.5); b.render(sim, -0.5);
    assert.deepEqual(ar.uploads, br.uploads);
    assert.deepEqual(renderingCalls(ar), renderingCalls(br));

    ar.reset(); br.reset();
    assert.equal(a.ensure(600, 400), b.ensure(600, 400));
    a.render(sim, -0.5); b.render(sim, -0.5);
    assert.deepEqual(ar.uploads, br.uploads);
    assert.deepEqual(renderingCalls(ar), renderingCalls(br));
    assert.deepEqual(a.info(), b.info());

    ar.reset(); br.reset();
    a.clearTrail(); b.clearTrail();
    assert.deepEqual(ar.calls, br.calls);
    a.dispose(); b.dispose();
    assert.deepEqual(ar.calls, br.calls);
    assert.deepEqual(a.textures, [null, null]);
  });
}

test("RGBA target byte estimates use half resolution, long-side cap, minimum 8 and both formats", () => {
  assert.equal(estimateLensWaterBytes(1280, 720), 512 * 288 * 8 * 2);
  assert.equal(estimateLensWaterBytes(1280, 720, "RGBA8"), 512 * 288 * 4 * 2);
  assert.equal(estimateLensWaterBytes(320, 200), 160 * 100 * 8 * 2);
  assert.equal(estimateLensWaterBytes(1, 1), 8 * 8 * 8 * 2);
  const r = recordingGL({ float: false }), gl = createLensWaterGL(r.gl);
  assert.equal(gl.estimateBytes(320, 200), 160 * 100 * 4 * 2);
});

test("lost GPU handles are forgotten without GL calls and rebuilt without changing CPU sim", () => {
  const r = recordingGL(), gl = createLensWaterGL(r.gl), sim = createLensWaterSim();
  gl.ensure(1280, 720); sim.advanceTo(0.4, 0.618034, 1280 / 720, -0.5); gl.render(sim, -0.5);
  const textures = [...gl.textures];
  r.reset(); gl.onContextLost();
  assert.equal(r.calls.length, 0); assert.deepEqual(gl.textures, [null, null]);
  gl.onContextRestored(); gl.ensure(1280, 720); gl.render(sim, -0.5);
  assert.notEqual(gl.textures[0], textures[0]); assert.notEqual(gl.textures[1], textures[1]);
  const draws = r.calls.filter(c => c.name === "drawArraysInstanced");
  assert.equal(draws.length, 2); // kernels and the entire pre-loss trail history
  assert.equal(draws[1]!.args[3], sim.segCount);
});
