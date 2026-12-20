import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { eulerXYZ, inverse, multiply } from "../companion-clip-v2/math.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";
import { validateClipV2 } from "../companion-clip-v2/validate.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import { captureBaseline } from "./fk-baseline.ts";
import { limbFixture } from "./limb-fixture.test.ts";

const assets = new URL("../../../../internal/wsdashboard/assets/", import.meta.url);
function angle(a: readonly number[], b: readonly number[]): number {
  const q = multiply(a as Quat, inverse(b as Quat));
  return 2 * Math.atan2(Math.hypot(q[0], q[1], q[2]), Math.abs(q[3])) * 180 / Math.PI;
}
function snapshot(f: Awaited<ReturnType<typeof limbFixture>>, side: string) {
  const b = captureBaseline(f.stage.limbContext()!.baseline);
  return ["UpperArm", "LowerArm", "Hand"].flatMap(part => {
    const bone = b.bones[side + part]!;
    return [bone.localRotation, bone.worldRotation];
  });
}

test("first palm rot introduction preserves both arms at zero and responds smoothly to 4 degree tilt/roll, including reload", async () => {
  for (const side of ["left", "right"] as const) {
    const f = await limbFixture([["ik", side === "left" ? "hand_l" : "hand_r",
      ["rel", "hips", side === "left" ? .65 : -.65, .4, .15], { dur: 0 }]]);
    const before = snapshot(f, side), initial = before[5]!;
    for (const delta of [[0, 0, 0], [4, 0, 0], [0, 4, 0]] as Vec3[]) {
      assert.ok(f.limbs.begin(`palm:${side}`));
      let previous = before;
      for (let i = 0; i <= 20; i++) {
        const desired = multiply(eulerXYZ(delta.map(x => x * i / 20) as unknown as Vec3), initial);
        f.limbs.move(`palm:${side}`, { rotation: desired });
        const current = snapshot(f, side);
        current.forEach((q, j) => assert.ok(angle(q, previous[j]!) < .35, "smooth edit tick"));
        if (i === 0) current.forEach((q, j) => assert.ok(angle(q, before[j]!) < .00001, "zero delta"));
        assert.ok(angle(current[5]!, desired) < .00001, "exact world hand orientation");
        previous = current;
      }
      const saved = validateClipV2(JSON.stringify(f.overlay()), "limbs").document;
      assert.ok((saved.steps[0]![3] as Record<string, unknown>).twist_ref);
      const live = f.pose(), reload = f.playbackPose(saved);
      for (const part of ["UpperArm", "LowerArm", "Hand"]) assert.ok(angle(live[side + part]!, reload[side + part]!) < .00001, "reload");
      f.limbs.end(false);
    }
  }
});

test("sleepy_deep exact steps[8] -> steps[19] replay keeps first touch and 4 degree edits continuous after save/reload", async t => {
  // Frozen from the pre-m2 default pack to preserve the desk_reach-to-unrotated regression.
  const document = JSON.parse(readFileSync(new URL("testdata/sleepy-deep-desk-reach.json", import.meta.url), "utf8")) as ClipV2Document;
  assert.equal((document.steps[8]![3] as Record<string, unknown>).solver, "desk_reach");
  assert.equal((document.steps[19]![3] as Record<string, unknown>).rot, undefined);
  for (const time of [1.41, 2, 5.5, 5.84, 6.9]) {
    const f = await limbFixture([], {}, { document, time, laptop: true });
    const before = snapshot(f, "left"), initial = before[5]!;
    for (const delta of [[0, 0, 0], [4, 0, 0], [0, 4, 0]] as Vec3[]) {
      assert.ok(f.limbs.begin("palm:left"));
      f.limbs.move("palm:left", { rotation: multiply(eulerXYZ(delta), initial) });
      const saved = validateClipV2(JSON.stringify(f.overlay()), "limbs").document;
      if (time < 5.5) assert.ok((saved.steps[19]![3] as Record<string, unknown>).twist_ref, "captured reference");
      const after = snapshot(f, "left"), differences = after.map((q, i) => angle(q, before[i]!));
      t.diagnostic(JSON.stringify({ time, delta, degrees: differences }));
      if (delta.every(x => x === 0)) differences.forEach(n => assert.ok(n < .00001, "zero delta"));
      else differences.forEach(n => assert.ok(n < 6, "no first-touch snap"));
      const live = f.pose(), reload = f.playbackPose(saved);
      for (const part of ["UpperArm", "LowerArm", "Hand"]) assert.ok(angle(live["left" + part]!, reload["left" + part]!) < .00001, "reload parity");
      f.limbs.end(false);
    }
  }
});

test("existing literal rot cues do not acquire a twist reference during edits", async () => {
  const f = await limbFixture([["ik", "hand_l", ["rel", "hips", .65, .4, .15], { rot: [20, 30, 40], dur: 0 }]]);
  const initial = snapshot(f, "left")[5]!;
  assert.ok(f.limbs.begin("palm:left"));
  f.limbs.move("palm:left", { rotation: initial });
  assert.equal((f.overlay().steps[0]![3] as Record<string, unknown>).twist_ref, undefined);
  f.limbs.end(false);
});

test("twist reference changes blend solved poses continuously for two_bone and desk_reach entries", async t => {
  for (const solver of ["two_bone", "desk_reach"]) {
    const target = ["rel", "hips", .65, .4, .15], pole = ["rel", "hips", .3, .2, -.1];
    const maxima: number[] = [];
    for (const intervals of [100, 400, 1000]) {
      const f = await limbFixture([
        ["ik", "hand_l", target, { solver, pole, rot: [20, 30, 40], dur: 0 }],
        ["at", 1],
        ["ik", "hand_l", target, { solver: "two_bone", pole, rot: [-20, 30, 40], twist_ref: [20, 30, 40], dur: 1 }],
      ], {}, { time: 1 - 1 / intervals });
      let previous = snapshot(f, "left"), maxStep = 0, peakTime = 0;
      for (let i = 0; i <= intervals; i++) {
        f.state.playTime = f.state.v2Total = 1 + i / intervals;
        f.S.evaluateCurrentPose!();
        const current = snapshot(f, "left");
        current.forEach((q, j) => {
          const step = angle(q, previous[j]!);
          if (step > maxStep) { maxStep = step; peakTime = f.state.playTime; }
        });
        previous = current;
      }
      maxima.push(maxStep);
      t.diagnostic(JSON.stringify({ solver, dt: 1 / intervals, maxStep, peakTime }));
      const saved = validateClipV2(JSON.stringify(f.overlay()), "limbs").document;
      assert.deepEqual(saved.steps[2], f.overlay().steps[2]);
      const live = f.pose(), reload = f.playbackPose(saved);
      for (const part of ["UpperArm", "LowerArm", "Hand"]) assert.ok(angle(live["left" + part]!, reload["left" + part]!) < .00001);
    }
    // Smooth angular velocity shrinks with dt; a discrete branch flip does not.
    assert.ok(maxima[1]! <= .35 * maxima[0]!, solver + " dt refinement");
    assert.ok(maxima[2]! < 1, solver + " one millisecond step");
  }
});
