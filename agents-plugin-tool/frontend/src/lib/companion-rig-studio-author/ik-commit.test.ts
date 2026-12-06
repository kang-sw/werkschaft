import assert from "node:assert/strict";
import { test } from "node:test";
import { eulerXYZ, IDENTITY, inverse, multiply, rotate, sub } from "../companion-clip-v2/math.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";
import { compileValue } from "../companion-clip-v2/value.ts";
import type { AnchorFrame } from "../companion-clip-v2/value.ts";
import { validateClipV2 } from "../companion-clip-v2/validate.ts";
import { stepOptions } from "./ast.ts";
import { commitAsIKCue, commitFK, cueHandRotation, pointInBasis, retargetIKCue } from "./ik-commit.ts";
import { solveManipulators } from "./multi-ik-solve.ts";
import { skeletonFixture, fingertip } from "./multi-ik-fixture.ts";
import { normalizedBoneRotation } from "./bone-gizmo.ts";
const equalJSON = (a: unknown, b: unknown) => assert.deepEqual(JSON.parse(JSON.stringify(a)), JSON.parse(JSON.stringify(b)));
const near = (a: readonly number[], b: readonly number[], eps = 1e-8) =>
  assert.ok(Math.hypot(...a.map((v, i) => v - b[i]!)) < eps, JSON.stringify([a, b]));
const doc = (steps: unknown[][] = []) => validateClipV2(JSON.stringify({
  schema: "ws-companion-clip/v2", key: "commit", dur: 3, steps,
})).document;
const point = (v: Vec3) => ["rel", "hips", ...v];
function sample(point: unknown, anchor: AnchorFrame): Vec3 {
  return compileValue(point).eval({ total: 0, scrub: true, inputs: { anchor: () => anchor }, phases: new Map() }) as Vec3;
}
test("FK commit writes changed instantaneous keys at playhead, keeps raw unrelated AST and VRM0 convention", () => {
  const f = skeletonFixture(), b = f.capture(), base = doc([["future_move", { arbitrary: [1, 2, 3] }]]);
  const before = JSON.stringify(base);
  const q = eulerXYZ([10, 20, 30]), rotations = new Map<string, Quat>([
    ["leftUpperArm", q], ["leftShoulder", eulerXYZ([5, 0, 0])], ["head", IDENTITY],
  ]);
  const next = commitFK(base, 1.25, b, rotations);
  assert.equal(JSON.stringify(base), before);
  equalJSON(next.steps.find(s => s[0] === "future_move"), base.steps[0]);
  assert.ok(next.steps.some(s => s[0] === "at" && s[1] === 1.25));
  const keyed = next.steps.filter(s => s[0] === "bone");
  assert.equal(keyed.length, 2);
  for (const cue of keyed) assert.equal(stepOptions(cue)?.value.dur, 0);
  near(keyed.find(s => s[1] === "leftUpperArm")!.slice(2, 5) as number[], [10, 20, 30]);
  const vrm0 = commitFK(base, 1, { ...b, vrm0: true }, new Map([["leftUpperArm", q]]));
  near(vrm0.steps.find(s => s[0] === "bone")!.slice(2, 5) as number[], normalizedBoneRotation(q, true));
  equalJSON(commitFK(base, 1, b, new Map([["leftHand", b.bones.leftHand!.localRotation]])), base);
});
test("commit-as-IK writes one validated canonical wrist/pole/rot cue, drops side arm+clavicle and keeps fingers", () => {
  const b = skeletonFixture().capture();
  const solution = solveManipulators(b, [
    { kind: "wrist", side: "left", position: [.65, 1.6, .2] },
    { kind: "palm", side: "left", rotation: eulerXYZ([15, 25, 35]) },
    { kind: "fingertip", side: "left", finger: "index", position: sub(fingertip(b), [.02, .01, 0]) },
  ], { autoClavicle: true });
  const fk = commitFK(doc(), 1, b, solution.rotations);
  assert.ok(fk.steps.some(s => s[0] === "bone" && s[1] === "leftShoulder"));
  for (const binding of [undefined, { index: ["pos_of", "phone#index"], little: ["rel", "phone", .1, .2, .3] }]) {
    const next = commitAsIKCue(doc(), 1, b, solution, "left", { point, palm: binding });
    validateClipV2(JSON.stringify(next));
    const iks = next.steps.filter(s => s[0] === "ik");
    assert.equal(iks.length, 1);
    const ik = iks[0]!, opts = stepOptions(ik)!.value;
    equalJSON(ik[2], point(solution.arms.left!.wrist));
    equalJSON(opts.pole, point(solution.arms.left!.elbow));
    near(eulerXYZ(opts.rot as Vec3), solution.arms.left!.handRotation);
    assert.equal(Object.hasOwn(opts, "palm_index"), !!binding);
    assert.equal(Object.hasOwn(opts, "palm_little"), !!binding);
    for (const part of ["Shoulder", "UpperArm", "LowerArm", "Hand"]) {
      assert.ok(!next.steps.some(s => s[0] === "bone" && s[1] === "left" + part));
    }
    assert.ok(next.steps.some(s => s[0] === "bone" && String(s[1]).startsWith("leftIndex")));
  }
});
test("Point encoding reuses the resolved relative basis rotation and scale", () => {
  const at = [1, 2, 3] as const, rotation = eulerXYZ([10, 20, 30]);
  const encoded = pointInBasis([1.4, 2.5, 3.6], { anchor: "shoulder_l", position: at, rotation, scale: .7 });
  near(sample(encoded, { position: at, rotation: IDENTITY, relativeRotation: rotation, relativeScale: .7 }), [1.4, 2.5, 3.6]);
  assert.throws(() => pointInBasis(at, { anchor: "hips", position: at, rotation, scale: 0 }), /positive/);
});
test("retarget preserves all unknown options and rewrites anchored target offset plus option Points", () => {
  const anchor = { position: [1, 2, 3] as Vec3, rotation: eulerXYZ([0, 0, 90]), relativeScale: 2 };
  const base = doc([["ik", "hand_l", ["pos_of", "phone"], {
    pole: ["rel", "hips", .2, .3, .4],
    palm_index: ["pos_of", "phone#index"], palm_little: ["rel", "phone", 0, .2, 0],
    w: .7, future_option: { nested: true }, offset: [.1, .2, .3], rot: [0, 0, 0],
  }], ["future_opcode", "opaque"]]);
  const before = JSON.stringify(base), transform = { rotation: anchor.rotation, scale: 2 };
  const next = retargetIKCue(base, 0, {
    target: { delta: [.3, .4, .5], transform },
    pole: { delta: [.1, -.2, .3], transform },
    palmIndex: { delta: [-.1, .2, .3], transform },
    palmLittle: { delta: [.2, .1, -.3], transform },
    rotation: { orientation: IDENTITY, desired: eulerXYZ([10, 20, 30]) },
  });
  assert.equal(JSON.stringify(base), before);
  const old = stepOptions(base.steps[0]!)!.value, opts = stepOptions(next.steps[0]!)!.value;
  equalJSON(opts.future_option, old.future_option);
  assert.equal(opts.w, .7);
  equalJSON(next.steps[1], base.steps[1]);
  near(sub(rotate(opts.offset as Vec3, anchor.rotation), rotate(old.offset as Vec3, anchor.rotation)), [.3, .4, .5]);
  for (const [key, delta] of [["pole", [.1, -.2, .3]], ["palm_index", [-.1, .2, .3]], ["palm_little", [.2, .1, -.3]]] as const) {
    near(sub(sample(opts[key], anchor), sample(old[key], anchor)), delta);
  }
  near(eulerXYZ(opts.rot as Vec3), eulerXYZ([10, 20, 30]), 1e-5);
  assert.ok(!next.steps.some(s => s[0] === "bone" || s[0] === "pose"));
});
test("index-tip owner retarget moves its cue target without any finger FK keys", () => {
  const base = doc([["ik", "hand_r", ["rel", "hips", 0, 1, 0], { tip: "index", future_tip: 7 }]]);
  const next = retargetIKCue(base, 0, { target: { delta: [.2, 0, 0], transform: { rotation: IDENTITY } } });
  equalJSON(next.steps[0]![2], ["rel", "hips", .2, 1, 0]);
  assert.equal(stepOptions(next.steps[0]!)!.value.tip, "index");
  assert.equal(stepOptions(next.steps[0]!)!.value.future_tip, 7);
  assert.equal(next.steps.length, 1);
});
test("retarget rotation uses sampled orientation and existing rot_of/aim basis", () => {
  for (const basisOption of [{ rot_of: "phone" }, { aim: ["pos_of", "phone"] }]) {
    const baseRotation = eulerXYZ([0, 45, 0]), oldRotation = eulerXYZ([10, 0, 0]);
    const base = doc([["ik", "hand_r", ["rel", "hips", 0, 1, 0], { ...basisOption, rot: [10, 0, 0], future: true }]]);
    const desired = eulerXYZ([20, 15, 10]);
    const next = retargetIKCue(base, 0, { rotation: { orientation: multiply(baseRotation, oldRotation), desired } });
    const opts = stepOptions(next.steps[0]!)!.value;
    near(multiply(baseRotation, eulerXYZ(opts.rot as Vec3)), desired, 2e-5);
    assert.equal(opts.future, true);
    for (const key of Object.keys(basisOption)) equalJSON(opts[key], stepOptions(base.steps[0]!)!.value[key]);
  }
});

test("VRM0 canonical IK rot removes the runtime right-hand boneBasis exactly once", () => {
  const b = { ...skeletonFixture().capture(), vrm0: true };
  const solution = solveManipulators(b, [{ kind: "palm", side: "left", rotation: eulerXYZ([23, -15, 37]) }], { autoClavicle: false });
  const next = commitAsIKCue(doc(), 0, b, solution, "left", { point });
  const angles = stepOptions(next.steps.find(s => s[0] === "ik")!)!.value.rot as Vec3;
  for (const axis of [[1, 0, 0], [0, 1, 0], [0, 0, 1]] as const) {
    near(rotate(axis, multiply(eulerXYZ(angles), [0, 1, 0, 0])), rotate(axis, solution.arms.left!.handRotation));
    near(rotate(axis, cueHandRotation(solution.arms.left!.handRotation, true)), rotate(axis, eulerXYZ(angles)));
  }
});
