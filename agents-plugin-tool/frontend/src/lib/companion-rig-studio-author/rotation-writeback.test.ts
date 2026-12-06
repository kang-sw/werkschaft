import assert from "node:assert/strict";
import { test } from "node:test";
import { eulerXYZ, IDENTITY, multiply } from "../companion-clip-v2/math.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";
import { validateClipV2 } from "../companion-clip-v2/validate.ts";
import { applyRotationEdit, quatToEulerXYZ, rotationCapability } from "./rotation-writeback.ts";
import { createGizmoDrag } from "./gizmo.ts";
import { stepOptions } from "./ast.ts";
function doc(step: unknown[]) {
  return validateClipV2(JSON.stringify({ schema: "ws-companion-clip/v2", key: "rotate", dur: 2, steps: [["at", 0], step] })).document;
}
function near(a: Quat, b: Quat, tolerance = 1e-9) {
  assert.ok(1 - Math.abs(a.reduce((sum, v, i) => sum + v * b[i]!, 0)) < tolerance, JSON.stringify([a, b]));
}
test("Euler XYZ inverse round trips deterministic random and gimbal angles", () => {
  let seed = 7654;
  const random = () => { seed = (seed * 1664525 + 1013904223) >>> 0; return seed / 2 ** 32 * 720 - 360; };
  const angles: Vec3[] = [[0,0,0], [30,90,45], [30,-90,45], [180,0,-180], [10,89.99999,20], [10,-89.99999,20]];
  for (let i = 0; i < 1000; i++) angles.push([random(), random(), random()]);
  for (const v of angles) { const q = eulerXYZ(v); near(eulerXYZ(quatToEulerXYZ(q)), q); }
});
test("writeback preserves options across socket, world, rot_of and literal aim bases", () => {
  for (const step of [
    ["prop", "phone", ["attach", "hand_r"], { rot: [10,20,30], offset: [0,0,0], dur: 0.2, ease: "linear" }],
    ["prop", "phone", ["world", ["rel", "hips", 0,0,0]]],
    ["ik", "hand_r", ["rel", "hips", 0,1,0], { rot_of: "hand_l", dur: 0.3 }],
  ]) {
    const d = doc(step);
    const options = stepOptions(d.steps[1]!)?.value ?? {};
    const base = eulerXYZ([35,-20,15]);
    const orientation = multiply(base, eulerXYZ((options.rot ?? [0,0,0]) as Vec3));
    const desired = multiply(base, eulerXYZ([40,25,-15]));
    const next = applyRotationEdit(d, 1, "target", orientation, desired);
    assert.deepEqual(stepOptions(next.steps[1]!)?.value, { ...options, rot: [40,25,-15] });
    near(multiply(base, eulerXYZ(stepOptions(next.steps[1]!)!.value.rot as Vec3)), desired);
    assert.equal(next.steps[0], d.steps[0]);
    validateClipV2(JSON.stringify(next));
  }
});
test("expression and pole refusal and invalid orientations preserve the source", () => {
  for (const [options, reason] of [[{ rot: [["osc",1,1],0,0] }, "rot_expression"], [{ aim: ["pos_of","head"] }, "aim_expression"]] as const) {
    const d = doc(["ik","hand_r",["rel","hips",0,1,0],options]);
    const cap = rotationCapability(d,1,"target");
    assert.equal(cap.ok, false);
    if (!cap.ok) assert.ok(cap.reason.endsWith(reason));
    assert.throws(() => applyRotationEdit(d,1,"target",IDENTITY,IDENTITY), new RegExp(reason));
  }
  const d = doc(["prop","phone",["attach","hand_r"]]);
  assert.throws(() => applyRotationEdit(d,1,"pole",IDENTITY,IDENTITY), /rotate_pole/);
  for (const q of [undefined, [0,0,0,0], [NaN,0,0,1]] ) {
    const drag = createGizmoDrag(d,1,"target",{ rotation: IDENTITY, orientation: q as unknown as Quat });
    assert.equal(drag.preview({ kind: "rotation", rotation: IDENTITY }).ok, false);
  }
});
test("rotation bypasses translation basis and readonly checks; finish validates", () => {
  for (const placement of [["attach","hand_r"], ["detach"]]) {
    const d = doc(["prop","phone",placement]);
    const drag = createGizmoDrag(d,1,"target",{ rotation: [0,0,0,0], orientation: IDENTITY });
    const edit = { kind: "rotation" as const, rotation: eulerXYZ([0,30,0]) };
    assert.ok(drag.preview(edit).ok);
    assert.ok(drag.finish(edit).ok);
    const invalid = { ...d, dur: -1 };
    const bad = createGizmoDrag(invalid,1,"target",{ rotation: IDENTITY, orientation: IDENTITY });
    assert.ok(bad.preview(edit).ok);
    assert.equal(bad.finish(edit).ok, false);
  }
});

// Literal aim is accepted by writeback; the current Point validator rejects a bare Vec3.
// Exercise this boundary directly without changing the Clip V2 schema.
test("literal aim remains intact during pure writeback", () => {
  const original = doc(["ik","hand_r",["rel","hips",0,1,0]]);
  const d = { ...original, steps: [original.steps[0]!, ["ik","hand_r",["rel","hips",0,1,0], { aim: [1,2,3] }]] };
  assert.deepEqual(rotationCapability(d,1,"target"), { ok: true });
  const next = applyRotationEdit(d,1,"target",IDENTITY,eulerXYZ([0,20,0]));
  assert.deepEqual(stepOptions(next.steps[1]!)!.value, { aim: [1,2,3], rot: [0,20,0] });
});
