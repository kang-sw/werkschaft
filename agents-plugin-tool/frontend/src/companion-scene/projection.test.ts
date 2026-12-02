import assert from "node:assert/strict";
import test from "node:test";
import { applyProjection, shiftLensActive, portraitFov } from "./projection.ts";
import type { PerspectiveCamera } from "./three-types.ts";

// Real perspective math so the helper is checked against numbers, not the fake renderer.
function camera(aspect: number, fov = 26): PerspectiveCamera {
  const cam = {
    fov, aspect, near: 0.05, far: 9000,
    projectionMatrix: { elements: new Array<number>(16).fill(0) },
    projectionMatrixInverse: { elements: new Array<number>(16).fill(0) },
    updateProjectionMatrix() {
      const t = cam.near * Math.tan(cam.fov * Math.PI / 360), r = t * cam.aspect, n = cam.near, f = cam.far;
      const p = cam.projectionMatrix.elements, q = cam.projectionMatrixInverse.elements;
      p.fill(0); q.fill(0);
      p[0] = n / r; p[5] = n / t; p[10] = -(f + n) / (f - n); p[11] = -1; p[14] = -2 * f * n / (f - n);
      q[0] = r / n; q[5] = t / n; q[11] = 1 / p[14]!; q[14] = -1; q[15] = p[10]! / p[14]!;
    },
  };
  cam.updateProjectionMatrix();
  return cam as unknown as PerspectiveCamera;
}
const mul = (e: readonly number[], v: readonly number[]) => [0, 1, 2, 3].map(r => e[r]! * v[0]! + e[4 + r]! * v[1]! + e[8 + r]! * v[2]! + e[12 + r]! * v[3]!);
const unproject = (cam: PerspectiveCamera, x: number, y: number) => {
  const [ex, ey, ez, ew] = mul(cam.projectionMatrixInverse.elements, [x, y, -1, 1]) as [number, number, number, number];
  return { x: ex / ew, y: ey / ew, z: ez / ew };
};
const near = (a: number, b: number, eps = 1e-9) => assert.ok(Math.abs(a - b) < eps, `${a} !~ ${b}`);

test("narrow viewport gets a bottom-anchored asymmetric frustum with a consistent inverse", () => {
  for (const [ref, w, h] of [[0.75, 280, 898], [1.0, 280, 898]] as const) {
    const cam = camera(w / h);
    assert.equal(applyProjection(cam, 26, ref), true);
    const e = cam.projectionMatrix.elements;
    assert.notEqual(e[9], 0);
    assert.ok(e[9]! > 0, "frustum is shifted upward: top extends, bottom stays");
    const t = Math.tan(26 * Math.PI / 360);
    const bottomRight = unproject(cam, 1, -1), bottomLeft = unproject(cam, -1, -1);
    near(bottomRight.y / -bottomRight.z, -t);
    near(bottomRight.x / -bottomRight.z, t * ref);
    near(bottomLeft.x / -bottomLeft.z, -t * ref);
    const top = unproject(cam, 0, 1);
    near(top.y / -top.z, -t + 2 * t * ref / cam.aspect);
    assert.equal(cam.fov, 26, "base fov, not the portrait-widened one");
    const product = [0, 1, 2, 3].flatMap(c => mul(e, cam.projectionMatrixInverse.elements.slice(c * 4, c * 4 + 4)));
    product.forEach((v, i) => near(v, i % 5 === 0 ? 1 : 0, 1e-6));
  }
});

test("reference-or-wider viewports and scenes without shiftRefAspect stay symmetric", () => {
  for (const [ref, aspect] of [[0.75, 0.75], [0.75, 1.6], [1.0, 1.0], [1.0, 2], [undefined, 0.3], [undefined, 1.2], [0, 0.3]] as const) {
    const cam = camera(aspect);
    assert.equal(applyProjection(cam, 26, ref), false);
    assert.equal(cam.projectionMatrix.elements[9], 0);
    assert.equal(cam.projectionMatrix.elements[8], 0);
    assert.equal(cam.fov, portraitFov(26, aspect));
  }
  assert.equal(shiftLensActive(0.75, NaN), false);
  assert.equal(shiftLensActive(-1, 0.3), false);
});

test("scene or size changes reset the projection without leaking offset", () => {
  const cam = camera(280 / 898);
  applyProjection(cam, 26, 0.75);
  assert.notEqual(cam.projectionMatrix.elements[9], 0);
  applyProjection(cam, 26, undefined);
  assert.equal(cam.projectionMatrix.elements[9], 0);
  const sym = camera(cam.aspect); sym.fov = cam.fov; sym.updateProjectionMatrix();
  assert.deepEqual(cam.projectionMatrix.elements, sym.projectionMatrix.elements);
  assert.deepEqual(cam.projectionMatrixInverse.elements, sym.projectionMatrixInverse.elements);
  applyProjection(cam, 26, 1.0);
  assert.notEqual(cam.projectionMatrix.elements[9], 0);
  cam.aspect = 1.5;
  applyProjection(cam, 26, 1.0);
  assert.equal(cam.projectionMatrix.elements[9], 0);
  assert.equal(cam.projectionMatrixInverse.elements[13], 0);
});
