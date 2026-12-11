import { screenRingDrag, ringBasis } from "./limb-handle-math.ts";
import assert from "node:assert/strict";
import { test } from "node:test";
import { multiply, rotate, sub } from "../companion-clip-v2/math.ts";
import type { Vec3 } from "../companion-clip-v2/math.ts";
import { axisAngle, cross, dot, length } from "./ik-geometry.ts";
import {
  EXTENSION_FACTOR, beginDrag, bendDirection, dragLock, dragPosition, extensionHandle, limbDisclosure,
  palmCrossbar, palmRoll, palmTilt, rollAxis, ringAngle, ringMode, swivelBasis, unwrapAngle, worldPerPixel,
} from "./limb-handle-math.ts";
import type { LimbHandle } from "./limb-transaction.ts";

const near = (a: readonly number[], b: readonly number[], eps = 1e-9) =>
  assert.ok(a.every((v, i) => Math.abs(v - b[i]!) < eps), `${JSON.stringify(a)} ≉ ${JSON.stringify(b)}`);
const allFinite = (v: readonly number[]) => assert.ok(v.every(Number.isFinite), JSON.stringify(v));
const shoulder: Vec3 = [0, 1.4, 0], elbow: Vec3 = [.25, 1.4, -.05], wrist: Vec3 = [.5, 1.4, 0];

test("extension handle sits factor·reach beyond the pole along pole − elbow", () => {
  const pole: Vec3 = [.25, 1.4, -.3];
  const h = extensionHandle(pole, elbow, shoulder, wrist);
  const reach = length(sub(elbow, shoulder)) + length(sub(wrist, elbow));
  near(h, [.25, 1.4, -.3 - EXTENSION_FACTOR * reach]);
  // A transient elbow handle (pole === elbow) extends along the bend direction instead.
  const t = extensionHandle(elbow, elbow, shoulder, wrist, .5);
  near(sub(t, elbow), [0, 0, -.5 * reach], 1e-9);
  // Straight arm: still finite and off the arm line.
  const straight = extensionHandle([.25, 1.4, 0], [.25, 1.4, 0], shoulder, wrist);
  allFinite(straight);
  assert.ok(length(sub(straight, [.25, 1.4, 0])) > 0);
});

test("swivel basis is orthonormal and finite for collinear and coincident joints", () => {
  for (const [s, w, e] of [[shoulder, wrist, elbow], [shoulder, wrist, [.25, 1.4, 0]], [shoulder, shoulder, shoulder],
    [[0, 0, 0], [0, 1, 0], [0, .5, 0]]] as [Vec3, Vec3, Vec3][]) {
    const b = swivelBasis(s, w, e);
    for (const v of [b.axis, b.u, b.v]) { allFinite(v); assert.ok(Math.abs(length(v) - 1) < 1e-9); }
    assert.ok(Math.abs(dot(b.axis, b.u)) < 1e-9 && Math.abs(dot(b.axis, b.v)) < 1e-9 && Math.abs(dot(b.u, b.v)) < 1e-9);
  }
  near(bendDirection(shoulder, wrist, elbow), [0, 0, -1]);
});

test("ring angle sign matches the solver's +angle rotation about the shoulder–wrist axis", () => {
  const b = swivelBasis(shoulder, wrist, elbow);
  const turned = rotate(b.u, axisAngle(b.axis, .4));
  const point = [b.center[0] + turned[0] * .1, b.center[1] + turned[1] * .1, b.center[2] + turned[2] * .1] as Vec3;
  const ray = { origin: [point[0] - 1, point[1], point[2]] as Vec3, direction: [1, 0, 0] as Vec3 };
  assert.ok(Math.abs(ringAngle(b, ray, [1, 0, 0])! - .4) < 1e-9);
  assert.ok(Math.abs(unwrapAngle(3.1, -3.1) - (2 * Math.PI - 3.1)) < 1e-12);
});

test("a locked ring mode skips rays past grazing instead of flipping by pi", () => {
  const b = { center: [0, 0, 0] as Vec3, axis: [1, 0, 0] as Vec3, u: [0, 1, 0] as Vec3, v: [0, 0, 1] as Vec3 };
  const ray = (x: number) => ({ origin: [1, 1, 1] as Vec3, direction: [x, 0, -1] as Vec3 });
  const mode = ringMode(b, ray(-.08));
  assert.deepEqual(mode, { plane: "ring", facing: -1 });
  const before = ringAngle(b, ray(-1e-5), [0, 0, -1], mode);
  assert.ok(before !== undefined && Number.isFinite(before));
  assert.equal(ringAngle(b, ray(1e-5), [0, 0, -1], mode), undefined);
  assert.equal(ringAngle(b, ray(.08), [0, 0, -1], mode), undefined);
  assert.deepEqual(ringMode(b, ray(.01)), { plane: "screen" });
  assert.ok(ringAngle(b, ray(1e-5), [0, 0, -1], ringMode(b, ray(.01))) !== undefined, "screen mode never drops a sample");
});

test("drag locks follow the Blender convention and constrain the delta", () => {
  assert.deepEqual(dragLock(null, false), { kind: "free" });
  assert.deepEqual(dragLock("x", false), { kind: "axis", axis: 0 });
  assert.deepEqual(dragLock("z", true), { kind: "plane", axis: 2 });
  const anchor: Vec3 = [0, 1, 0], forward: Vec3 = [0, 0, -1];
  const press = { origin: [0, 1, 5] as Vec3, direction: [0, 0, -1] as Vec3 };
  const now = { origin: [.2, 1.3, 5] as Vec3, direction: [0, 0, -1] as Vec3 };
  const s = beginDrag(anchor, press, forward);
  near(dragPosition(s, now), [.2, 1.3, 0]);
  near(dragPosition(s, now, dragLock("x", false)), [.2, 1, 0]);
  near(dragPosition(s, now, dragLock("y", false)), [0, 1.3, 0]);
  // Shift+Z excludes Z: movement stays in the XY plane through the anchor.
  near(dragPosition(s, now, dragLock("z", true)), [.2, 1.3, 0]);
  // Z axis viewed head-on is degenerate: falls back without NaN or motion.
  near(dragPosition(s, now, dragLock("z", false)), anchor);
  // Shift+Y (XZ plane) seen edge-on falls back to the camera-plane delta minus Y.
  near(dragPosition(s, now, dragLock("y", true)), [.2, 1, 0]);
  // Grazing perspective ray.
  const persp = beginDrag(anchor, { origin: [0, 1, 5], direction: [0, 0, -1] }, forward);
  allFinite(dragPosition(persp, { origin: [0, 1, 5], direction: [.3, .1, -1] }, dragLock("x", true)));
});

test("worldPerPixel is finite for ortho, perspective, and degenerate inputs", () => {
  assert.ok(Math.abs(worldPerPixel({ isOrthographicCamera: true, top: 1, bottom: -1, zoom: 2 }, 0, 100) - .01) < 1e-12);
  const p = worldPerPixel({ fov: 90 }, 2, 200);
  assert.ok(Math.abs(p - 2 * 2 / 200) < 1e-9);
  for (const v of [worldPerPixel({}, NaN, 0), worldPerPixel({ fov: 50, zoom: 0 }, -1, -5)]) assert.ok(Number.isFinite(v) && v > 0);
});

test("focus-driven disclosure: focused limb full, the other a dot, fingertips only with hand focus + toggle", () => {
  const handle = (id: string, available = true) => ({ id, available }) as unknown as LimbHandle;
  const handles = [handle("wrist:left"), handle("wrist:right")];
  assert.deepEqual(limbDisclosure({ focus: null, handFocus: null, fingers: true, handles }, true),
    { left: { arm: "dot", tips: false }, right: { arm: "dot", tips: false } });
  assert.deepEqual(limbDisclosure({ focus: "left", handFocus: "left", fingers: true, handles }, true),
    { left: { arm: "full", tips: true }, right: { arm: "dot", tips: false } });
  assert.deepEqual(limbDisclosure({ focus: "left", handFocus: "left", fingers: false, handles }, true).left, { arm: "full", tips: false });
  assert.deepEqual(limbDisclosure({ focus: "left", handFocus: "left", fingers: true, handles }, false).left, { arm: "hidden", tips: false });
  assert.deepEqual(limbDisclosure({ focus: "right", handFocus: null, fingers: false, handles: [handle("wrist:right", false)] }, true).right,
    { arm: "hidden", tips: false });
});

test("head-on trackball has independent axes, exact rest and continuous pivot crossing", () => {
  const start = axisAngle([0, 0, 1], .2);
  for (const f of [[1, 0, 0], [-1, 0, 0]] as Vec3[]) {
    const inverse = [-start[0], -start[1], -start[2], start[3]] as const;
    const horizontal = multiply(palmTilt(start, [0, 0, .2], f, 1), inverse);
    const vertical = multiply(palmTilt(start, [0, .2, 0], f, 1), inverse);
    assert.ok(length(cross(horizontal.slice(0, 3) as unknown as Vec3, vertical.slice(0, 3) as unknown as Vec3)) > .009);
    assert.ok(Math.abs(horizontal[0]) < 1e-9 && Math.abs(vertical[0]) < 1e-9);
    assert.deepEqual(palmTilt(start, [0, 0, 0], f, 1), start);
    let previous = start;
    for (let i = 0; i <= 400; i++) {
      const q = palmTilt(start, [0, -i / 100, 0], f, 1);
      const cosine = Math.min(1, Math.abs(q.reduce((sum, v, j) => sum + v * previous[j]!, 0)));
      assert.ok(2 * Math.acos(cosine) <= .010001);
      const relative = multiply(q, inverse);
      assert.ok(2 * Math.acos(Math.min(1, Math.abs(relative[3]))) <= Math.PI);
      previous = q;
    }
  }
  for (const delta of [[NaN, 0, 0], [0, Infinity, 0]] as Vec3[]) assert.deepEqual(palmTilt(start, delta, [1, 0, 0], 1), start);
  assert.deepEqual(palmTilt(start, [0, 1, 0], [1, 0, 0], 0), start);
  near(rollAxis([1, 0, 0], [0, 0, 0], [2, 1, 0], [0, 1, 0]), [1, 0, 0]);
  near(rollAxis([0, 0, 0], undefined, [0, 0, 2], [0, 1, 0]), [0, 0, 1]);
  near(rollAxis([0, 0, 0], [0, 0, 0], [0, 0, 0], [0, 1, 0]), [0, 1, 0]);
  allFinite(palmRoll(start, [0, 0, 0], NaN));
  const rolled = palmRoll(start, [1, 0, 0], .5);
  near(palmCrossbar(rolled), rotate(palmCrossbar(start), axisAngle([1, 0, 0], .5)));
});


test("side-on screen roll crosses y=0 smoothly for both hands and knobs through full turns", () => {
  const theta = Math.atan(2) - .01;
  for (const hand of [-1, 1]) for (const knob of [-1, 1]) {
    const axis: Vec3 = [hand, 0, 0];
    const offset: Vec3 = [0, Math.cos(theta) - knob * .5 * Math.sin(theta),
      Math.sin(theta) + knob * .5 * Math.cos(theta)];
    const basis = ringBasis([0, 0, 0], axis, offset);
    const ray = (y: number) => ({ origin: [0, y, 5] as Vec3, direction: [0, 0, -1] as Vec3 });
    assert.equal(ringMode(basis, ray(.002)).plane, "screen");
    const angle = screenRingDrag(basis, ray(.002), [0, 0, -1], .04, offset);
    assert.equal(angle(ray(.002)), 0);
    let previous = 0;
    for (let px = 3; px <= 1000; px++) {
      const a = angle(ray(.002 - px * .001))!;
      assert.ok(Number.isFinite(a));
      assert.ok(Math.abs(a - previous) < .076);
      assert.equal(Math.sign(a - previous), Math.sign(hand * offset[2]));
      previous = a;
    }
    assert.ok(Math.abs(previous) > 2 * Math.PI);
  }
});

test("vanishing projected knob radius has a finite fixed tangent", () => {
  const b = ringBasis([0, 0, 0], [1, 0, 0], [0, 0, 1]);
  const ray = (y: number) => ({ origin: [0, y, 5] as Vec3, direction: [0, 0, -1] as Vec3 });
  const a = screenRingDrag(b, ray(0), [0, 0, -1], .04, [0, 0, 0]);
  assert.equal(a(ray(0)), 0);
  assert.ok(Math.abs(a(ray(.001))!) < .03);
  assert.ok(Math.abs(a(ray(-.001))!) < .03);
});
