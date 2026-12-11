import assert from "node:assert/strict";
import { test } from "node:test";
import { add, IDENTITY, inverse, rotate, scale, sub } from "../companion-clip-v2/math.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";
import { FINGERS, fingerBones } from "./fk-baseline.ts";
import type { BaselineSnapshot, Finger, Side } from "./fk-baseline.ts";
import { fingerIKAvailable } from "./finger-ik.ts";
import { fingerOracle, radians as r } from "./finger-ik-fixture.ts";
import { anatomicalFixture, fingertip } from "./multi-ik-fixture.ts";
import { solveManipulators } from "./multi-ik-solve.ts";
import { cross, dot } from "./ik-geometry.ts";

const sides = ["left", "right"] as const;
const distance = (a: readonly number[], b: readonly number[]) => Math.hypot(...a.map((v, i) => v - b[i]!));
const off = { autoClavicle: false };
function solve(b: BaselineSnapshot, side: Side, finger: Finger, position: Vec3, seed?: ReadonlyMap<string, Quat>) {
  const solved = solveManipulators(b, [{ kind: "fingertip", side, finger, position }], { ...off, seed });
  assert.equal(solved.skipped.length, 0);
  const oracle = fingerOracle(b, side, finger), q = oracle.names.map(n => solved.rotations.get(n)!);
  assert.ok(q.flat().every(Number.isFinite));
  return { ...oracle, q, theta: oracle.decode(q), rotations: solved.rotations };
}
function strict(theta: readonly number[], finger: Finger) {
  const lo = finger === "thumb" ? [0, -15, 0, -5, 0, 0, -10, 0, 0] : [-15, -15, 0, 0, 0, 0, 0, 0, 0];
  const hi = finger === "thumb" ? [60, 55, 0, 55, 0, 0, 75, 0, 0] : [90, 15, 0, 105, 0, 0, 75, 0, 0];
  if (finger !== "thumb") { hi[1] = 15 * Math.max(0, Math.cos(Math.max(0, theta[0]!))); lo[1] = -hi[1]!; }
  theta.forEach((v, i) => assert.ok(v >= lo[i]! * r - 1e-9 && v <= hi[i]! * r + 1e-9, `${finger} joint ${i}: ${v / r} outside ${lo[i]}..${hi[i]}`));
  for (const i of [2, 4, 5, 7, 8]) assert.ok(Math.abs(theta[i]!) < 1e-12, `fixed DOF ${i}`);
}
function stationary(b: BaselineSnapshot, side: Side, finger: Finger, goal: Vec3, first: ReturnType<typeof solve>) {
  for (let i = 0; i < 3; i++) {
    const again = solve(b, side, finger, goal, first.rotations);
    assert.deepEqual(again.q, first.q);
    again.q.forEach((q, j) => assert.equal(q, first.q[j], "stationary solve returns seed objects"));
  }
}
function grid(b: BaselineSnapshot, side: Side, finger: Finger) {
  const oracle = fingerOracle(b, side, finger), tips: Vec3[] = [];
  const thumb = finger === "thumb";
  // A 5-degree strict-box grid, including all endpoints and the curved splay envelope.
  const values = (lo: number, hi: number) => Array.from({ length: Math.ceil((hi - lo) / 5) + 1 },
    (_, i) => Math.min(hi, lo + 5 * i) * r);
  for (const b0 of values(thumb ? 0 : -15, thumb ? 60 : 90)) {
    const splays = thumb ? values(-15, 55) : values(-15 * Math.max(0, Math.cos(Math.max(0, b0))), 15 * Math.max(0, Math.cos(Math.max(0, b0))));
    for (const a0 of splays) for (const b1 of values(thumb ? -5 : 0, thumb ? 55 : 105)) for (const b2 of values(thumb ? -10 : 0, 75)) {
      tips.push(oracle.worldTip(oracle.quats([b0, a0, 0, b1, 0, 0, b2, 0, 0])));
    }
  }
  return tips;
}
for (const vrm0 of [false, true]) for (const side of sides) for (const finger of FINGERS) {
  test(`${vrm0 ? "VRM0" : "VRM1"} ${side} ${finger}: impossible targets stay strict, near grid minimum and bit-idempotent`, () => {
    const f = anatomicalFixture({ vrm0 }), b = f.capture(), oracle = fingerOracle(b, side, finger);
    const root = b.bones[oracle.names[0]]!, parent = root.parentWorldRotation, d = oracle.frames[0]![2];
    const goals = [
      scale(d, -.12),
      add(scale(d, .025), scale(oracle.n, -.12)),
      add(scale(d, .02), scale(rotate(b.hands[side]!.across, inverse(parent)), .18)),
      scale(d, .8),
    ].map(p => add(root.worldPosition, rotate(p, parent)));
    const candidates = grid(b, side, finger);
    for (const goal of goals) {
      const result = solve(b, side, finger, goal);
      strict(result.theta, finger);
      const error = distance(result.worldTip(result.q), goal);
      let minimum = Infinity;
      for (const p of candidates) minimum = Math.min(minimum, distance(p, goal));
      assert.ok(error <= minimum + 2e-5, `${finger} error ${error} vs grid ${minimum}; angles ${result.theta.map(t => t / r)}`);
      stationary(b, side, finger, goal, result);
    }
  });
  test(`${vrm0 ? "VRM0" : "VRM1"} ${side} ${finger}: random feasible FK targets reach within 1e-8m`, () => {
    const b = anatomicalFixture({ vrm0 }).capture(), oracle = fingerOracle(b, side, finger);
    let state = 193;
    const random = () => { state = (Math.imul(state, 1664525) + 1013904223) >>> 0; return state / 2 ** 32; };
    for (let i = 0; i < 16; i++) {
      const thumb = finger === "thumb", bend = (thumb ? 2 + 56 * random() : -12 + 98 * random()) * r;
      const a = thumb ? (-13 + 66 * random()) * r : (random() * 2 - 1) * 14 * r * Math.cos(Math.max(0, bend));
      const theta = [bend, a, 0, (thumb ? -3 + 56 * random() : 3 + 99 * random()) * r, 0, 0,
        (thumb ? -8 + 80 * random() : 2 + 70 * random()) * r, 0, 0];
      const goal = oracle.worldTip(oracle.quats(theta)), result = solve(b, side, finger, goal);
      strict(result.theta, finger);
      assert.ok(distance(result.worldTip(result.q), goal) < 1e-8, `sample ${i} error ${distance(result.worldTip(result.q), goal)}`);
      stationary(b, side, finger, goal, result);
    }
  });
}
for (const side of sides) for (const finger of FINGERS) {
  test(`${side} ${finger}: activation and sequential 1mm moves preserve arbitrary curl continuity`, () => {
    const f = anatomicalFixture(), rest = f.capture(), oracle = fingerOracle(rest, side, finger);
    const theta = finger === "thumb" ? [20, 25, 0, 25, 0, 0, 45, 0, 0] : [32, 2, 0, 65, 0, 0, 18, 0, 0];
    f.apply(oracle.rotations(theta.map(t => t * r)));
    const b = f.capture(), start = fingertip(b, side, finger);
    let old = theta.map(t => t * r), seed: ReadonlyMap<string, Quat> | undefined;
    for (let i = 1; i <= 8; i++) {
      const goal = add(start, scale(rotate(oracle.n, b.bones[oracle.names[0]]!.parentWorldRotation), i * .001));
      const result = solve(b, side, finger, goal, seed);
      assert.ok(Math.max(...result.theta.map((v, j) => Math.abs(v - old[j]!))) < 3 * r,
        `${finger} activation delta ${result.theta.map((v, j) => (v - old[j]!) / r)}`);
      assert.ok(distance(result.worldTip(result.q), goal) < 1e-8);
      old = result.theta; seed = result.rotations;
    }
  });
}
for (const vrm0 of [false, true]) for (const side of sides) for (const finger of ["index", "thumb"] as const) {
  test(`${vrm0 ? "VRM0" : "VRM1"} ${side} ${finger}: unnamed rotated root parent uses captured P`, () => {
    const f = anatomicalFixture({ nonHandParent: true, vrm0 }), b = f.capture(), oracle = fingerOracle(b, side, finger);
    const goal = oracle.worldTip(oracle.quats([.3, .1, 0, .5, 0, 0, .4, 0, 0]));
    assert.notDeepEqual(b.bones[oracle.names[0]]!.parentWorldRotation, b.bones[side + "Hand"]!.worldRotation);
    const result = solve(b, side, finger, goal);
    f.apply(result.rotations);
    assert.ok(distance(fingertip(f.capture(), side, finger), goal) < 1e-8);
    stationary(b, side, finger, goal, result);
  });
}
for (const side of sides) {
  test(`${side}: out-of-range MCP returns monotonically, then stays strict`, () => {
    const f = anatomicalFixture(), rest = f.capture(), oracle = fingerOracle(rest, side, "index");
    const original = [-25, 0, 0, 35, 0, 0, 20, 0, 0].map(t => t * r);
    f.apply(oracle.rotations(original)); const b = f.capture();
    let old = original, seed: ReadonlyMap<string, Quat> | undefined, entered = false;
    for (let i = 1; i <= 80; i++) {
      const theta = [...original]; theta[0] = (-25 + i * .5) * r;
      const goal = oracle.worldTip(oracle.quats(theta)), result = solve(b, side, "index", goal, seed);
      if (i === 1) assert.ok(Math.max(...result.theta.map((v, j) => Math.abs(v - old[j]!))) < 3 * r);
      if (old[0]! < -15 * r) assert.ok(result.theta[0]! >= old[0]! - 1e-12);
      if (result.theta[0]! >= -15 * r) entered = true;
      if (entered) strict(result.theta, "index");
      old = result.theta; seed = result.rotations;
    }
    assert.ok(entered, "sequence returns to strict MCP bounds");
    const rear = add(b.bones[oracle.names[0]]!.worldPosition, scale(rotate(oracle.n, b.bones[oracle.names[0]]!.parentWorldRotation), -.3));
    strict(solve(b, side, "index", rear, seed).theta, "index");
  });
  test(`${side}: seed selection is all-or-baseline, no-op preserves quaternion objects`, () => {
    const b = anatomicalFixture().capture(), oracle = fingerOracle(b, side, "index");
    const pose = oracle.quats([.3, .05, 0, .7, 0, 0, .2, 0, 0]);
    const seed = new Map(oracle.names.map((n, i) => [n, pose[i]!])), goal = oracle.worldTip(pose);
    const result = solve(b, side, "index", goal, seed);
    pose.forEach((q, i) => assert.equal(result.q[i], q));
    seed.delete(oracle.names[1]);
    const partial = solve(b, side, "index", goal, seed), baseline = solve(b, side, "index", goal);
    assert.deepEqual(partial.q, baseline.q);
  });
  test(`${side}: thumb opposition has palmar abduction, ulnar flexion and pronation`, () => {
    const f = anatomicalFixture(), b = f.capture(), oracle = fingerOracle(b, side, "thumb");
    for (const finger of ["index", "little"] as const) {
      const targetOracle = fingerOracle(b, side, finger);
      const target = targetOracle.worldTip(targetOracle.quats([45, 0, 0, 65, 0, 0, 45, 0, 0].map(t => t * r)));
      const result = solve(b, side, "thumb", target);
      strict(result.theta, "thumb");
      assert.ok(result.theta[0]! > .01 && result.theta[1]! > .01, `opposition ${result.theta.map(v => v / r)}`);
      const coupled = oracle.rho * (.4 * result.theta[0]! + .3 * result.theta[1]!);
      assert.ok(Math.abs(coupled) > .01);
      assert.ok(dot(cross(oracle.frames[0]![2], oracle.u), scale(oracle.np, -1)) * coupled > 0);
      const palmar = dot(sub(result.worldTip(result.q), b.bones[side + "Hand"]!.worldPosition), rotate(b.hands[side]!.palmNormal, b.bones[side + "Hand"]!.worldRotation));
      assert.ok(palmar > 0);
      const fourModel = { ...b, hands: { ...b.hands, [side]: { ...b.hands[side]!, fingers: { ...b.hands[side]!.fingers, index: b.hands[side]!.fingers.thumb } } },
        bones: { ...b.bones }, tipOffsets: { ...b.tipOffsets } };
      const indexNames = fingerBones(side, "index");
      oracle.names.forEach((n, i) => { fourModel.bones[indexNames[i]!] = b.bones[n]!; });
      fourModel.tipOffsets[indexNames[2]] = b.tipOffsets[oracle.names[2]]!;
      const four = solve(fourModel, side, "index", target);
      assert.ok(distance(four.q[0]!, result.q[0]!) > .01, "thumb uses distinct opposition kinematics");
    }
    const open = solve(b, side, "thumb", oracle.worldTip([IDENTITY, IDENTITY, IDENTITY]));
    assert.ok(Math.abs(open.theta[0]!) < 1e-12 && Math.abs(open.theta[1]!) < 1e-12);
  });
}
test("mirrored left/right thumb targets yield identical anatomical angles in VRM1 and VRM0", () => {
  for (const vrm0 of [false, true]) {
    const b = anatomicalFixture({ vrm0 }).capture();
    const results = sides.map(side => {
      const oracle = fingerOracle(b, side, "thumb");
      return solve(b, side, "thumb", oracle.worldTip(oracle.quats([.5, .6, 0, .4, 0, 0, .8, 0, 0]))).theta;
    });
    assert.ok(distance(results[0]!, results[1]!) < 1e-8, JSON.stringify(results));
  }
});
test("missing rest, incomplete chains and degenerate joint frames skip without rotations", () => {
  const b = anatomicalFixture().capture();
  const invalid: BaselineSnapshot[] = [
    { ...b, hands: {} },
    { ...b, hands: { left: { ...b.hands.left!, fingers: {} } } },
    { ...b, hands: { left: { ...b.hands.left!, fingers: { index: { segments: [b.hands.left!.palmNormal, [1, 0, 0], [1, 0, 0]] } } } } },
  ];
  for (const baseline of invalid) {
    assert.equal(fingerIKAvailable(baseline, "left", "index"), false);
    const result = solveManipulators(baseline, [{ kind: "fingertip", side: "left", finger: "index", position: [1, 2, 3] }], off);
    assert.equal(result.skipped.length, 1); assert.equal(result.rotations.size, 0);
  }
});

for (const side of sides) {
  test(`${side}: excess splay margin shrinks with flexion and never grows`, () => {
    const f = anatomicalFixture(), rest = f.capture(), oracle = fingerOracle(rest, side, "index");
    f.apply(oracle.rotations([0, 20, 0, 25, 0, 0, 20, 0, 0].map(t => t * r)));
    const b = f.capture();
    let excess = 5 * r, seed: ReadonlyMap<string, Quat> | undefined, last = 0;
    for (let i = 1; i <= 60; i++) {
      const bend = Math.min(90, i * 2) * r;
      const goal = oracle.worldTip(oracle.quats([bend, 20 * r * Math.cos(bend), 0, 25 * r, 0, 0, 20 * r, 0, 0]));
      const result = solve(b, side, "index", goal, seed);
      const current = Math.max(0, Math.abs(result.theta[1]!) - 15 * r * Math.max(0, Math.cos(Math.max(0, result.theta[0]!))));
      assert.ok(current <= excess + 1e-12, `excess ${current / r} grew from ${excess / r}`);
      excess = current; last = result.theta[0]!; seed = result.rotations;
    }
    assert.ok(last > 85 * r && excess < 1e-9);
  });
  test(`${side}: fixed lateral/twist and thumb residual-roll bounds widen continuously from FK`, () => {
    for (const finger of ["index", "thumb"] as const) {
      const f = anatomicalFixture(), b0 = f.capture(), oracle = fingerOracle(b0, side, finger);
      const theta = [20, 5, 12, 30, 7, -8, 40, -6, 9].map(v => v * r);
      f.apply(oracle.rotations(theta));
      const b = f.capture(), start = fingertip(b, side, finger);
      const goal = add(start, scale(rotate(oracle.n, b.bones[oracle.names[0]]!.parentWorldRotation), .001));
      const result = solve(b, side, finger, goal);
      for (const i of [2, 4, 5, 7, 8]) {
        assert.ok(result.theta[i]! * Math.sign(theta[i]!) >= -1e-12);
        assert.ok(Math.abs(result.theta[i]!) <= Math.abs(theta[i]!) + 1e-12);
      }
      assert.ok(Math.max(...result.theta.map((v, i) => Math.abs(v - theta[i]!))) < 3 * r);
      assert.ok(distance(result.worldTip(result.q), goal) < 1e-8);
    }
  });
}
test("flexion past 90 degrees decodes uniquely with splay as the middle joint coordinate", () => {
  const f = anatomicalFixture(), b = f.capture(), o = fingerOracle(b, "left", "index");
  const seed = o.rotations([25, 2, 0, 104, 0, 0, 70, 0, 0].map(v => v * r));
  const goal = add(o.worldTip(o.names.map(n => seed.get(n)!)), [0, -.0005, 0]);
  const result = solve(b, "left", "index", goal, seed);
  strict(result.theta, "index");
  assert.ok(result.theta[3]! > 100 * r, "PIP flexion remains on the >90-degree branch");
});
