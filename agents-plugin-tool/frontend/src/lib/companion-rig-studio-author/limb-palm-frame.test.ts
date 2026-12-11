import assert from "node:assert/strict";
import { test } from "node:test";
import { add, eulerXYZ, multiply, rotate, sub } from "../companion-clip-v2/math.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";
import { captureBaseline } from "./fk-baseline.ts";
import { resolveIKOwner } from "./ik-ownership.ts";
import { ownerSample } from "./limb-context.ts";
import { limbFixture } from "./limb-fixture.test.ts";
import { palmTilt } from "./limb-handle-math.ts";
import { cueHandRotation } from "./ik-commit.ts";
import { quatToEulerXYZ } from "./rotation-writeback.ts";

function near(a: readonly number[], b: readonly number[], message: string) {
  assert.ok(Math.hypot(...a.map((v, i) => v - b[i]!)) < 1e-8, message + ": " + JSON.stringify({ a, b }));
}
function nearRotation(a: Quat, b: Quat, message: string) {
  assert.ok(Math.min(Math.hypot(...a.map((v, i) => v - b[i]!)),
    Math.hypot(...a.map((v, i) => v + b[i]!))) < 1e-8, message + ": " + JSON.stringify({ a, b }));
}
function sample(f: Awaited<ReturnType<typeof limbFixture>>) {
  const context = f.stage.limbContext()!;
  const owner = resolveIKOwner(context.sources, context.own, "hand_l", null, context.host).owner!;
  return ownerSample(context, owner)!;
}

for (const anchored of [false, true]) {
  test("palm handle uses evaluated FK and tilt/roll rotates palm points without a first-move jump: " + (anchored ? "rotated prop socket after commit" : "palm frame differs from fallback rot"), async () => {
    const f = await limbFixture(anchored ? [] : [["ik", "hand_l", ["rel", "hips", .65, .4, .1], {
      dur: 0, pole: ["rel", "hips", .4, .2, .2], rot: [80, -30, 15],
      palm_index: ["rel", "hips", .72, .43, .12], palm_little: ["rel", "hips", .72, .37, .12]
    }]]);
    if (anchored) {
      const { THREE } = await import(new URL("../../../../internal/wsdashboard/assets/companion-vrm-runtime.mjs", import.meta.url).href);
      const prop = new THREE.Group();
      prop.name = "ws-colead-phone"; prop.position.set(.65, 1.4, .1);
      f.props.push(prop); f.S.evaluateCurrentPose();
      assert.equal(f.limbs.commitAsIKCue("left", { palmBinding: true, basisAnchor: "phone#screen" }), true);
      f.workspace.commitDraftPose!();
      const cue = f.item.clip.steps.find(s => s[0] === "ik")!;
      assert.equal((cue[2] as unknown[])[1], "phone#screen");
      // The serialized rot is deliberately unchanged while every bound Point follows the prop.
      prop.quaternion.fromArray(eulerXYZ([10, 25, -15]));
      f.S.evaluateCurrentPose();
    }
    // Exercise both physical VRM1 and VRM0 cue-space writeback against the same evaluated pose.
    for (const vrm0 of [false, true]) {
      const originalContext = f.S.stage!.getAuthorLimbContext!;
      f.S.stage!.getAuthorLimbContext = () => {
        const context = originalContext()!;
        return { ...context, baseline: { ...context.baseline, vrm0 } };
      };
      const before = sample(f), document = JSON.stringify(f.overlay());
      const hand = captureBaseline(f.stage.limbContext()!.baseline).bones.leftHand!;
      const handle = f.limbs.state().handles.find(h => h.id === "palm:left")!;
      assert.ok(before.rotation && before.palmIndex && before.palmLittle);
      assert.ok(Math.min(Math.hypot(...before.rotation.map((v, i) => v - hand.worldRotation[i]!)),
        Math.hypot(...before.rotation.map((v, i) => v + hand.worldRotation[i]!))) > .05, "fixture has a stale fallback rot");
      nearRotation(handle.rotation!, hand.worldRotation, "displayed handle matches the evaluated hand");
      for (const degrees of [[3, 0, 0], [0, 0, -4]] as const) {
        const desired = palmTilt(hand.worldRotation, [0, degrees[0] / 100, degrees[2] / 100], [1, 0, 0], 1);
        const delta = multiply(desired, [-hand.worldRotation[0], -hand.worldRotation[1], -hand.worldRotation[2], hand.worldRotation[3]]);
        assert.equal(f.limbs.begin(handle.id), true);
        f.limbs.move(handle.id, { rotation: desired });
        const after = sample(f);
        near(after.point, before.point, "rotation keeps the wrist pivot");
        for (const field of ["palmIndex", "palmLittle"] as const) {
          near(after[field]!, add(before.point, rotate(sub(before[field]!, before.point), delta)), field + " moves by exactly the requested relative delta");
        }
        // Fallback rot remains a cue-space orientation, independently of the handle reference.
        const cueAfter = f.S.stage!.getAuthorLimbContext!()!;
        const rewritten = ownerSample(cueAfter, resolveIKOwner(cueAfter.sources, cueAfter.own, "hand_l", null, cueAfter.host).owner!)!;
        // Rotation writeback serializes Euler angles to .001 degrees.
        const serialized = quatToEulerXYZ(cueHandRotation(desired, vrm0)).map(v => Math.round(v * 1000) / 1000) as unknown as Vec3;
        nearRotation(rewritten.rotation!, eulerXYZ(serialized), "rotation writeback uses cue space");
        const once = JSON.stringify(f.overlay());
        f.limbs.move(handle.id, { rotation: desired });
        assert.equal(JSON.stringify(f.overlay()), once, "same first target is idempotent");
        f.limbs.end(false);
        assert.equal(JSON.stringify(f.overlay()), document);
      }
      f.S.stage!.getAuthorLimbContext = originalContext;
    }
  });
}
