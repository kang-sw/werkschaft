import assert from "node:assert/strict";
import { test } from "node:test";
import { anatomicalFixture, skeletonFixture } from "./multi-ik-fixture.ts";
import { captureBaseline, FINGERS, fingerBones, deriveHandRest } from "./fk-baseline.ts";
import { eulerXYZ, sub, rotate } from "../companion-clip-v2/math.ts";
import { cross, unit } from "./ik-geometry.ts";
import { scale } from "../companion-clip-v2/math.ts";
import { normalizedBoneRotation } from "./bone-gizmo.ts";
import { quatToEulerXYZ } from "./rotation-writeback.ts";
const near = (a: readonly number[], b: readonly number[], tolerance = 1e-12) =>
  a.forEach((v, i) => assert.ok(Math.abs(v - b[i]!) < tolerance, `${a} != ${b}`));
for (const vrm0 of [false, true]) test(`rest geometry and posed recapture VRM0=${vrm0}`, () => {
  const f = anatomicalFixture({ vrm0 }), first = f.capture();
  for (const side of ["left", "right"] as const) {
    const hand = first.hands[side]!;
    assert.equal(hand.handedness, side === "left" ? 1 : -1);
    near(hand.palmNormal, [0, -1, 0]);
    near(rotate(hand.palmNormal, first.bones[side + "Hand"]!.worldRotation), [0, -1, 0]);
    const a = f.nodes[fingerBones(side, "index")[0]]!.position;
    const b = f.nodes[fingerBones(side, "little")[0]]!.position;
    near(hand.across, unit(sub(b, a)));
    near(hand.palmNormal, scale(unit(cross(unit([a[0]+b[0], a[1]+b[1], a[2]+b[2]]), unit(sub(b,a)))), -hand.handedness));
    for (const finger of FINGERS) {
      const [, middle, distal] = fingerBones(side, finger);
      near(hand.fingers[finger]!.segments[0], f.nodes[middle]!.position);
      near(hand.fingers[finger]!.segments[1], f.nodes[distal]!.position);
      assert.deepEqual(hand.fingers[finger]!.segments[2], first.tipOffsets[distal]);
    }
  }
  for (const [name, node] of Object.entries(f.nodes)) node.rotation = eulerXYZ([17, -23, name.length * 2]);
  const next = f.capture();
  for (const side of ["left", "right"] as const) {
    near(next.hands[side]!.palmNormal, first.hands[side]!.palmNormal);
    near(next.hands[side]!.across, first.hands[side]!.across);
    for (const finger of FINGERS) next.hands[side]!.fingers[finger]!.segments.forEach((v,i) => near(v, first.hands[side]!.fingers[finger]!.segments[i]!));
  }
});
test("legacy palm, non-hand parent geometry, missing knuckles and frozen overrides", () => {
  const plain = anatomicalFixture(), adapted = anatomicalFixture({ nonHandParent: true });
  for (const side of ["left", "right"] as const) {
    near(skeletonFixture().capture().hands[side]!.palmNormal, [0, 1, 0]);
    near(adapted.capture().hands[side]!.palmNormal, plain.capture().hands[side]!.palmNormal);
    near(adapted.capture().hands[side]!.across, plain.capture().hands[side]!.across);
    assert.notDeepEqual(adapted.capture().bones[fingerBones(side,"index")[0]]!.parentWorldRotation, adapted.capture().bones[side+"Hand"]!.worldRotation);
  }
  const supplied = plain.capture().hands.left!;
  const override = captureBaseline({ ...adapted.source, rest: { left: supplied } });
  assert.deepEqual(override.hands.left, supplied);
  assert.notEqual(override.hands.left, supplied);
  assert.ok(Object.isFrozen(override.hands.left!.fingers.index!.segments[0]));
  for (const finger of ["middle", "ring", "little"] as const) delete plain.nodes[fingerBones("left",finger)[0]];
  const missing = captureBaseline({ ...plain.source, bone: name => /left(Middle|Ring|Little)/.test(name) ? undefined : plain.source.bone(name) });
  assert.equal(missing.hands.left, undefined);
  assert.equal(deriveHandRest("left", [[1,0,0],[2,0,0]], {}), undefined);
});
test("Euler serializers agree exactly across both singular thresholds", () => {
  for (const sign of [-1,1]) for (const m13 of [.99999989, .99999995, 1-2e-12, 1-5e-13, 1]) {
    const q = eulerXYZ([23, sign * Math.asin(m13)*180/Math.PI, 37]);
    assert.deepEqual(normalizedBoneRotation(q), quatToEulerXYZ(q));
    const conjugated = [-q[0], q[1], -q[2], q[3]] as const;
    assert.deepEqual(normalizedBoneRotation(q,true), quatToEulerXYZ(conjugated));
    const round = eulerXYZ(quatToEulerXYZ(q));
    const dot = round.reduce((sum,v,i) => sum+v*q[i]!,0);
    assert.ok(Math.abs(dot) > 1-1e-11);
  }
  assert.deepEqual(normalizedBoneRotation([NaN,0,0,1]), [0,0,0]);
  assert.throws(() => quatToEulerXYZ([NaN,0,0,1]));
});
