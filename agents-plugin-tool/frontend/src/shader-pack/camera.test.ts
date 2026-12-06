import assert from "node:assert/strict";
import test from "node:test";
import { MonotoneCubic, PackCamera } from "./camera.ts";
import type { CameraFrame } from "./camera.ts";
import type { CameraSpec, Knots } from "./manifest-types.ts";
import { buildCamera } from "../scenery/math-utils.ts";
// The approved pure-JS mockup is the independent numerical oracle.
// @ts-expect-error The plain ESM reference intentionally has no TypeScript declarations.
import { camYFromElevation } from "../../../../ai-docs/assets/mockups/261206/midwater-breach/midwater-breach-state.js";

const DEG = Math.PI / 180;
const KNOTS: Knots = [[0, -1.6], [0.08, -0.5], [0.28, 0.5], [0.45, 1.5], [1, 5]];
const spec: CameraSpec = { companionStage: { source: "screens", clampMax: 1, altitudeKnots: KNOTS } };

test("capture source override preserves real scroll and releases without an altitude velocity spike", () => {
  const camera = new PackCamera("companionStage", spec);
  const input = frame({ distancePx: 100, offsetPx: 77 });
  camera.update(input); camera.setSourceOverride(.6);
  const u = camera.update(input);
  near(u.uAltitude, camYFromElevation(.6));
  near(u.uScroll[1]!, .1); assert.equal(u.uScroll[3], 77); assert.equal(u.uAltitudeVel, 0);
  camera.setSourceOverride(null); camera.update(input);
  near(u.uAltitude, camYFromElevation(.1)); assert.equal(u.uAltitudeVel, 0);
});
function frame(overrides: Partial<CameraFrame> = {}): CameraFrame {
  return { distancePx: 0, maxScrollPx: 50000, frameHeightPx: 1000, offsetPx: 0,
    dtSeconds: 1 / 30, timeSeconds: 0, width: 1280, height: 720, ...overrides };
}
const near = (actual: number, expected: number, tolerance = 1e-6): void =>
  assert.ok(Math.abs(actual - expected) <= tolerance, actual + " != " + expected);
function matrixNear(actual: Float32Array, expected: Float32Array): void {
  for (let i = 0; i < 16; i++) near(actual[i]!, expected[i]!, 3e-5);
}
function assertInverse(a: Float32Array, b: Float32Array): void {
  for (let col = 0; col < 4; col++) for (let row = 0; row < 4; row++) {
    let value = 0;
    for (let k = 0; k < 4; k++) value += a[k * 4 + row]! * b[col * 4 + k]!;
    near(value, col === row ? 1 : 0, 2e-5);
  }
}

test("stage altitude matches the imported mockup at sampled screens, independent of chat length", () => {
  const camera = new PackCamera("companionStage", spec), curve = new MonotoneCubic(KNOTS);
  let previous = -Infinity;
  for (let i = -20; i <= 120; i++) {
    const elevation = i / 100, expected = camYFromElevation(elevation);
    near(curve.sample(elevation), expected, 1e-14);
    for (const maxScrollPx of [1200, 50000]) {
      const u = camera.update(frame({ distancePx: elevation * 1000, maxScrollPx }));
      near(u.uAltitude, expected, 1e-14);
      near(u.uCamPos[1]!, expected);
    }
    assert.ok(expected >= previous); previous = expected;
  }
});

test("monotone cubic keeps flat segments and turning points bounded", () => {
  const curve = new MonotoneCubic([[0, 0], [1, 1], [2, 1], [3, -1], [4, 0]]);
  for (let i = 0; i <= 100; i++) {
    const x = i / 100;
    assert.ok(curve.sample(x) >= 0 && curve.sample(x) <= 1);
    assert.equal(curve.sample(1 + x), 1);
    assert.ok(curve.sample(2 + x) >= -1 && curve.sample(2 + x) <= 1);
    assert.ok(curve.sample(3 + x) >= -1 && curve.sample(3 + x) <= 0);
  }
});

test("scroll progress/screens/offset math, zero scroll range and stage input clamps", () => {
  const camera = new PackCamera("companionStage", spec);
  let u = camera.update(frame({ distancePx: 250, maxScrollPx: 1000, offsetPx: 321 }));
  near(u.uScroll[0]!, 0.25); near(u.uScroll[1]!, 0.25); assert.equal(u.uScroll[3], 321);
  assert.equal(u.uScroll[2], 0); assert.equal(u.uAltitudeVel, 0); // no initial velocity spike
  u = camera.update(frame({ distancePx: 2000, maxScrollPx: 1000 }));
  assert.equal(u.uScroll[0], 1); assert.equal(u.uScroll[1], 2); assert.equal(u.uAltitude, 5);
  u = camera.update(frame({ distancePx: -100, maxScrollPx: 1000 }));
  assert.equal(u.uScroll[0], 0); near(u.uScroll[1]!, -0.1); assert.equal(u.uAltitude, -1.6);
  u = camera.update(frame({ distancePx: 50, maxScrollPx: 0, frameHeightPx: 0, dtSeconds: 0 }));
  assert.equal(u.uScroll[0], 0); assert.equal(u.uScroll[1], 0);
  const progressCamera = new PackCamera("companionStage", {
    companionStage: { source: "progress", clampMax: 0.5, altitudeKnots: [[0, 0], [1, 10]], pitchKnots: [[0, 0], [1, 30]] },
  });
  u = progressCamera.update(frame({ distancePx: 750, maxScrollPx: 1000 }));
  assert.equal(u.uAltitude, 5); near(u.uCamPitch, 15 * DEG);
  u = progressCamera.update(frame({ distancePx: 100, maxScrollPx: 0 }));
  assert.equal(u.uAltitude, 0); assert.equal(u.uCamPitch, 0);
});

test("scroll and altitude velocities damp and decay, dt zero remains finite", () => {
  const camera = new PackCamera("companionStage", {
    companionStage: { source: "screens", altitudeKnots: [[0, 0], [1, 2]] },
  });
  camera.update(frame());
  const u = camera.update(frame({ distancePx: 100, dtSeconds: 0.1 }));
  const expected = 1 - Math.exp(-0.1 / 0.08);
  near(u.uScroll[2]!, expected); near(u.uAltitudeVel, 2 * expected);
  const before = u.uAltitudeVel;
  camera.update(frame({ distancePx: 100, dtSeconds: 0.1 }));
  near(u.uAltitudeVel, before * Math.exp(-0.1 / 0.08));
  camera.update(frame({ distancePx: 200, dtSeconds: 0 }));
  assert.ok(Number.isFinite(u.uAltitudeVel)); assert.ok(Number.isFinite(u.uScroll[2]!));
});

test("stage pointer yaw damps, pitch knots use degrees, matrices use the full aperture", () => {
  const camera = new PackCamera("companionStage", { companionStage: {
    source: "screens", altitudeKnots: [[0, 0], [1, 2]], pitchKnots: [[0, 10], [1, 30]], pointerYawDeg: 10,
  } });
  const f = frame({ distancePx: 500, pointerActive: true, pointerX: 1, dtSeconds: 0.2, win: [2, 3, 999, 0.5] });
  const u = camera.update(f);
  near(u.uCamYaw, 10 * DEG * (1 - Math.exp(-1)));
  near(u.uCamPitch, 20 * DEG); near(u.uFovY, 50 * DEG);
  assert.deepEqual([...u.uWin], [2, 3, 0, 0.5]);
  const expected = buildCamera({ eye: [0, 1, 0], yaw: u.uCamYaw, pitch: u.uCamPitch, width: f.width, height: f.height });
  matrixNear(u.uViewProj, expected.viewProj);
  assertInverse(u.uViewProj, u.uInvViewProj); assertInverse(u.uInvViewProj, u.uViewProj);
  near(u.uCamForward[0]!, expected.forward[0]); near(u.uCamForward[1]!, expected.forward[1]);
  const vp = [...u.uViewProj];
  camera.update({ ...f, offsetPx: 800, win: [2, 3, 800, 0.5], dtSeconds: 0 });
  assert.deepEqual([...u.uViewProj], vp); assert.equal(u.uWin[2], 0); assert.equal(u.uScroll[3], 800);
});

test("gallery defaults, pointer parallax, bob amplitude and reduced-motion/drag suppression", () => {
  const camera = new PackCamera("gallery"), t = Math.PI / (2 * 0.42);
  const u = camera.update(frame({ timeSeconds: t, pointerActive: true, pointerX: 1, pointerY: 1, dtSeconds: 0.2 }));
  near(u.uCamPos[0]!, 0); near(u.uCamPos[1]!, 0.025); near(u.uCamPos[2]!, 0);
  near(u.uFovY, 50 * DEG); near(u.uCamYaw, 3 * DEG * (1 - Math.exp(-1)));
  near(u.uCamPitch, 1.8 * DEG * (1 - Math.exp(-1))); assert.equal(u.uAltitude, 0);
  assert.deepEqual([...u.uPointer], [1, 1, 1, 0]);
  camera.update(frame({ timeSeconds: t, reducedMotion: true, pointerActive: true, pointerX: 1, pointerY: 1 }));
  assert.equal(u.uCamPos[1], 0); assert.equal(u.uCamYaw, 0); assert.equal(u.uCamPitch, 0);
  camera.update(frame({ timeSeconds: t, dragging: true }));
  assert.equal(u.uCamPos[1], 0); assert.equal(u.uPointer[3], 1);
  camera.update(frame({ timeSeconds: t }));
  near(u.uCamPos[1]!, 0.025);
});

test("gallery fixed eye/yaw/pitch/fov and custom parallax match scenery matrix convention", () => {
  const eye: [number, number, number] = [2, 4, 6], camera = new PackCamera("gallery", { gallery: {
    eye, yawDeg: 23, pitchDeg: -12, fovYDeg: 70, pointerYawDeg: 0, pointerPitchDeg: 0, idleBobMeters: 0,
  } });
  const u = camera.update(frame({ pointerActive: true, pointerX: 1, pointerY: 0, timeSeconds: 10 }));
  near(u.uCamYaw, 23 * DEG); near(u.uCamPitch, -12 * DEG); near(u.uFovY, 70 * DEG);
  assert.deepEqual([...u.uCamPos], eye);
  const expected = buildCamera({ eye, yaw: 23 * DEG, pitch: -12 * DEG, fovYDeg: 70, width: 1280, height: 720 });
  matrixNear(u.uViewProj, expected.viewProj);
  assertInverse(u.uViewProj, u.uInvViewProj);
});

test("camera outputs reuse arrays and snapshot restore preserves velocity and pointer response", () => {
  const a = new PackCamera("companionStage", { companionStage: { ...spec.companionStage!, pointerYawDeg: 4 } });
  const f = frame({ distancePx: 100, pointerActive: true, pointerX: 1 });
  const out = a.update(f), arrays = [out.uScroll, out.uCamPos, out.uCamForward, out.uViewProj, out.uInvViewProj, out.uWin, out.uPointer];
  a.update({ ...f, distancePx: 150 });
  const b = new PackCamera("companionStage", { companionStage: { ...spec.companionStage!, pointerYawDeg: 4 } });
  b.restore(a.snapshot());
  const next = { ...f, distancePx: 180 };
  assert.deepEqual(b.update(next), a.update(next));
  assert.equal(a.uniforms, out);
  assert.deepEqual([out.uScroll, out.uCamPos, out.uCamForward, out.uViewProj, out.uInvViewProj, out.uWin, out.uPointer], arrays);
  for (let i = 0; i < arrays.length; i++) assert.equal(
    [out.uScroll, out.uCamPos, out.uCamForward, out.uViewProj, out.uInvViewProj, out.uWin, out.uPointer][i], arrays[i]);
});

test("omitted stage derivation holds altitude and pitch zero and vertical views remain invertible", () => {
  const plain = new PackCamera("companionStage");
  const u = plain.update(frame({ distancePx: 1000 }));
  assert.equal(u.uAltitude, 0); assert.equal(u.uCamPitch, 0);
  for (const pitchDeg of [-90, 90]) {
    const camera = new PackCamera("gallery", { gallery: { pitchDeg, idleBobMeters: 0 } });
    const vertical = camera.update(frame());
    assertInverse(vertical.uViewProj, vertical.uInvViewProj);
  }
});
