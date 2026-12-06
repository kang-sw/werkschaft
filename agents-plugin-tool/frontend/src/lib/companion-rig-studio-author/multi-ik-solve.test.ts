import assert from "node:assert/strict";
import { test } from "node:test";
import { add, eulerXYZ, IDENTITY, inverse, rotate, scale, sub } from "../companion-clip-v2/math.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";
import { captureBaseline, fingerBones, FINGERS } from "./fk-baseline.ts";
import { solveManipulators } from "./multi-ik-solve.ts";
import type { Manipulator } from "./multi-ik-solve.ts";
import { fingertip, skeletonFixture } from "./multi-ik-fixture.ts";
import { swing } from "./ik-geometry.ts";
import { normalizedBoneRotation } from "./bone-gizmo.ts";
const off = { autoClavicle: false };
const near = (a: readonly number[], b: readonly number[], eps = 1e-9) =>
  assert.ok(Math.hypot(...a.map((v, i) => v - b[i]!)) < eps, JSON.stringify([a, b]));
function* permutations<T>(values: readonly T[]): Generator<T[]> {
  if (!values.length) { yield []; return; }
  for (let i = 0; i < values.length; i++) {
    for (const rest of permutations(values.filter((_, j) => j !== i))) yield [values[i]!, ...rest];
  }
}
test("baseline is detached and deeply frozen, covers both VRM chains and runtime tip offsets", () => {
  const f = skeletonFixture(), b = f.capture();
  assert.ok(Object.isFrozen(b) && Object.isFrozen(b.bones) && Object.isFrozen(b.tipOffsets));
  for (const side of ["left", "right"] as const) for (const finger of FINGERS) {
    const names = fingerBones(side, finger);
    for (const name of names) {
      assert.ok(Object.isFrozen(b.bones[name]));
      assert.ok(Object.isFrozen(b.bones[name]!.localRotation));
    }
    const middle = b.bones[names[1]]!, distal = b.bones[names[2]]!;
    near(fingertip(b, side, finger), add(distal.worldPosition, scale(sub(distal.worldPosition, middle.worldPosition), .65)));
  }
  for (const name of ["hips", "spine", "chest", "upperChest"]) assert.ok(b.bones[name]);
  const old = b.bones.leftHand!.worldPosition;
  f.nodes.leftHand!.position = [9, 9, 9];
  near(b.bones.leftHand!.worldPosition, old);
  assert.equal(captureBaseline({ bone: () => undefined }).bones.leftHand, undefined);
});
test("all 5040 permutations of both arms, elbow, palm, swivel and two fingertips agree", () => {
  const b = skeletonFixture().capture();
  const manipulators: Manipulator[] = [
    { kind: "wrist", side: "left", position: [.8, 1.3, .15] },
    { kind: "wrist", side: "right", position: [-.85, 1.2, .1] },
    { kind: "elbow", side: "left", position: [.4, 1.1, .15] },
    { kind: "palm", side: "right", rotation: eulerXYZ([10, 20, 30]) },
    { kind: "swivel", side: "left", angle: .2 },
    { kind: "fingertip", side: "left", finger: "index", position: add(fingertip(b), [-.03, -.01, .005]) },
    { kind: "fingertip", side: "right", finger: "little", position: add(fingertip(b, "right", "little"), [.02, -.01, 0]) },
  ];
  const reference = solveManipulators(b, manipulators, { autoClavicle: true });
  let count = 0;
  for (const order of permutations(manipulators)) {
    const result = solveManipulators(b, order, { autoClavicle: true });
    assert.deepEqual(result, reference); count++;
  }
  assert.equal(count, 5040);
});
test("no-op handles have zero drift and repeated captured world targets are idempotent", () => {
  const f = skeletonFixture(), b = f.capture();
  assert.equal(solveManipulators(b, [], off).rotations.size, 0);
  const noops: Manipulator[] = [];
  for (const side of ["left", "right"] as const) {
    noops.push({ kind: "wrist", side, position: b.bones[side + "Hand"]!.worldPosition },
      { kind: "elbow", side, position: b.bones[side + "LowerArm"]!.worldPosition },
      { kind: "palm", side, rotation: b.bones[side + "Hand"]!.worldRotation },
      { kind: "swivel", side, angle: 0 });
    for (const finger of FINGERS) noops.push({ kind: "fingertip", side, finger, position: fingertip(b, side, finger) });
  }
  for (const [bone, q] of solveManipulators(b, noops, { autoClavicle: true }).rotations) near(q, b.bones[bone]!.localRotation);
  const targets: Manipulator[] = [
    { kind: "wrist", side: "left", position: [.7, 1.4, .2] },
    { kind: "elbow", side: "left", position: [.4, 1.2, .3] },
    { kind: "palm", side: "left", rotation: eulerXYZ([10, 15, 30]) },
  ];
  const first = solveManipulators(b, targets, { autoClavicle: true });
  f.apply(first.rotations);
  const captured = f.capture();
  for (let i = 0; i < 20; i++) {
    const repeated = solveManipulators(f.capture(), targets, { autoClavicle: true });
    for (const [bone, q] of repeated.rotations) near(q, captured.bones[bone]!.localRotation);
    f.apply(repeated.rotations);
  }
});
test("Auto-Clavicle clamps shares to .20..35 and is absent when off", () => {
  const b = skeletonFixture().capture(), target: Manipulator = { kind: "wrist", side: "left", position: [.65, 1.7, .2] };
  assert.ok(!solveManipulators(b, [target], off).rotations.has("leftShoulder"));
  const angle = (q: Quat) => 2 * Math.acos(Math.min(1, Math.abs(q[3])));
  const swingAngle = angle(swing(sub(b.bones.leftHand!.worldPosition, b.bones.leftUpperArm!.worldPosition),
    sub(target.position, b.bones.leftUpperArm!.worldPosition)));
  for (const [share, expected] of [[-10, .20], [.28, .28], [5, .35]] as const) {
    const solved = solveManipulators(b, [target], { autoClavicle: true, clavicleShare: share });
    near([angle(solved.rotations.get("leftShoulder")!)], [expected * swingAngle]);
    const f = skeletonFixture(); f.apply(solved.rotations);
    near(f.capture().bones.leftHand!.worldPosition, target.position);
    assert.ok(!solved.rotations.has("rightShoulder"));
  }
  assert.deepEqual(solveManipulators(b, [target], { autoClavicle: true }).rotations,
    solveManipulators(b, [target], { autoClavicle: true, clavicleShare: .25 }).rotations);
});
test("elbow, swivel and palm without a wrist preserve baseline wrist; collinear poles stay finite", () => {
  const b = skeletonFixture().capture();
  for (const m of [
    { kind: "elbow", side: "left", position: [.4, 1.6, .4] },
    { kind: "swivel", side: "left", angle: .7 },
    { kind: "palm", side: "left", rotation: eulerXYZ([45, 20, 10]) },
  ] as Manipulator[]) {
    const solved = solveManipulators(b, [m], off), f = skeletonFixture(); f.apply(solved.rotations);
    near(f.capture().bones.leftHand!.worldPosition, b.bones.leftHand!.worldPosition);
    near(solved.arms.left!.wrist, b.bones.leftHand!.worldPosition);
    if (m.kind === "palm") near(solved.arms.left!.handRotation, m.rotation);
  }
  const solved = solveManipulators(b, [
    { kind: "wrist", side: "left", position: [1.5, 1.5, 0] },
    { kind: "elbow", side: "left", position: [1, 1.5, 0] },
    { kind: "swivel", side: "left", angle: .4 },
  ], off);
  assert.ok([...solved.rotations.values()].flat().every(Number.isFinite));
});
test("missing fingers or lower arm skip only their manipulators without mutation", () => {
  const f = skeletonFixture();
  delete f.nodes.leftLowerArm;
  for (const finger of FINGERS) for (const name of fingerBones("right", finger)) delete f.nodes[name];
  // A partial source never asks descendants of a missing parent for world transforms.
  const source = { bone(name: string) { return name.startsWith("left") ? undefined : f.source.bone(name); } };
  const b = captureBaseline(source);
  const manipulators: Manipulator[] = [
    { kind: "wrist", side: "left", position: [0, 1, 0] },
    { kind: "palm", side: "left", rotation: IDENTITY },
    { kind: "fingertip", side: "right", finger: "index", position: [0, 1, 0] },
  ];
  const result = solveManipulators(b, manipulators, { autoClavicle: true });
  assert.equal(result.skipped.length, 3); assert.equal(result.rotations.size, 0);
});
test("all five fingers reach planar anatomical curls with DIP=.65*PIP and compose with arm solves", () => {
  for (const side of ["left", "right"] as const) for (const finger of FINGERS) {
    const f = skeletonFixture(), b = f.capture(), names = fingerBones(side, finger);
    const root = b.bones[names[0]]!.worldPosition, s = side === "left" ? 1 : -1;
    const pip = .8, mcp = -.2, angles = [mcp, mcp + pip, mcp + 1.65 * pip];
    const sizes = [.04, .03, .03 * .65];
    let target = root;
    angles.forEach((a, i) => target = add(target, [s * sizes[i]! * Math.cos(a), sizes[i]! * Math.sin(a), 0]));
    const fingerTarget: Manipulator = { kind: "fingertip", side, finger, position: target };
    const solved = solveManipulators(b, [fingerTarget], off);
    f.apply(solved.rotations);
    const after = f.capture(); near(fingertip(after, side, finger), target, 1e-8);
    const middle = normalizedBoneRotation(solved.rotations.get(names[1])!);
    const distal = normalizedBoneRotation(solved.rotations.get(names[2])!);
    near([Math.abs(middle[2])], [pip * 180 / Math.PI], 1e-7);
    near([Math.abs(distal[2])], [.65 * Math.abs(middle[2])], 1e-7);
    for (const name of names) near([after.bones[name]!.worldPosition[2]], [root[2]]);
    const again = solveManipulators(after, [fingerTarget], off);
    for (const [name, q] of again.rotations) near(q, after.bones[name]!.localRotation);
    const armTarget: Manipulator = { kind: "wrist", side, position: [s * .65, 1.35, .2] };
    const combined = solveManipulators(b, [fingerTarget, armTarget], off);
    for (const name of names) near(combined.rotations.get(name)!, solved.rotations.get(name)!);
    f.apply(combined.rotations);
    const moved = f.capture(), hand = moved.bones[side + "Hand"]!;
    const oldHand = b.bones[side + "Hand"]!;
    near(rotate(sub(fingertip(moved, side, finger), hand.worldPosition), inverse(hand.worldRotation)),
      rotate(sub(target, oldHand.worldPosition), inverse(oldHand.worldRotation)), 1e-8);
  }
});

test("finger MCP abduction reaches targets in a rotated hand frame and remains planar", () => {
  const f = skeletonFixture();
  f.nodes.chest!.rotation = eulerXYZ([12, -25, 9]);
  f.nodes.leftHand!.rotation = eulerXYZ([-15, 7, 21]);
  const b = f.capture(), root = b.bones.leftIndexProximal!.worldPosition;
  const hand = b.bones.leftHand!;
  const curl = [-.15, .65, 1.17], lengths = [.04, .03, .0195];
  const planar: Vec3 = [curl.reduce((sum, a, i) => sum + lengths[i]! * Math.cos(a), 0),
    curl.reduce((sum, a, i) => sum + lengths[i]! * Math.sin(a), 0), 0];
  const abduction = eulerXYZ([0, 18, 0]);
  const target = add(root, rotate(rotate(planar, abduction), hand.worldRotation));
  const solved = solveManipulators(b, [{ kind: "fingertip", side: "left", finger: "index", position: target }], off);
  f.apply(solved.rotations);
  const after = f.capture();
  near(fingertip(after), target, 1e-8);
  for (const name of fingerBones("left", "index")) {
    const local = rotate(rotate(sub(after.bones[name]!.worldPosition, root), inverse(hand.worldRotation)), inverse(abduction));
    near([local[2]], [0]);
  }
});
