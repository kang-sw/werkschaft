import assert from "node:assert/strict";
import { test } from "node:test";
import { add, eulerXYZ, scale, sub } from "../companion-clip-v2/math.ts";
import { captureBaseline } from "./fk-baseline.ts";
import { limbBaseline } from "./limb-baseline.ts";
import { limbFixture } from "./limb-fixture.test.ts";
import { pointInBasis } from "./ik-commit.ts";
import type { Vec3 } from "../companion-clip-v2/math.ts";
import { compileValue } from "../companion-clip-v2/value.ts";

test("stage baseline refreshes normalized world matrices and caches rest distal offsets once per avatar", async () => {
  const f = await limbFixture(), source = limbBaseline(f.humanoid), first = captureBaseline(source);
  const local = f.nodes.leftIndexDistal.position;
  assert.deepEqual(first.tipOffsets.leftIndexDistal, [local.x * .65, local.y * .65, local.z * .65]);
  f.nodes.hips.quaternion.fromArray(eulerXYZ([10, 20, 30]));
  f.nodes.leftIndexDistal.quaternion.fromArray(eulerXYZ([70, 0, 0]));
  // No external scene.updateMatrixWorld: the adapter is responsible for fresh matrices.
  const posedSource = limbBaseline(f.humanoid);
  assert.equal(posedSource.rest, source.rest);
  const derived = captureBaseline({ ...posedSource, rest: undefined });
  for (const side of ["left", "right"] as const) {
    const cached = posedSource.rest![side]!, world = derived.hands[side]!;
    const near = (a: readonly number[], b: readonly number[]) => a.forEach((v,i) => assert.ok(Math.abs(v-b[i]!) < 1e-12));
    near(cached.palmNormal, world.palmNormal);
    near(cached.across, world.across);
    for (const finger of Object.keys(cached.fingers) as (keyof typeof cached.fingers)[]) {
      cached.fingers[finger]!.segments.forEach((v,i) => near(v, world.fingers[finger]!.segments[i]!));
    }
  }
  const next = captureBaseline(posedSource);
  assert.notDeepEqual(next.bones.leftHand!.worldPosition, first.bones.leftHand!.worldPosition);
  assert.deepEqual(next.tipOffsets, first.tipOffsets);
  assert.equal(limbBaseline(f.humanoid).tipOffsets, source.tipOffsets);
  const other = await limbFixture();
  other.nodes.leftIndexDistal.position.multiplyScalar(2);
  // The avatar's first panel sampling already cached its geometry; use a new humanoid instance.
  const avatar = { getNormalizedBoneNode: (name: string) => other.nodes[name] };
  const otherSource = limbBaseline(avatar);
  assert.notEqual(otherSource.tipOffsets, source.tipOffsets);
  assert.deepEqual(otherSource.tipOffsets!.leftIndexDistal, scale(first.tipOffsets.leftIndexDistal!, 2));
});

test("retarget elbow without prior pole, swivel and palm use cumulative edits and preserve authored palm pair", async () => {
  const f = await limbFixture();
  assert.equal(f.limbs.commitAsIKCue("left", { palmBinding: true }), true);
  f.workspace.commitDraftPose!();
  const before = f.overlay(), handles = f.limbs.state().handles;
  const pole = handles.find(h => h.id === "elbow:left")!, palm = handles.find(h => h.id === "palm:left")!;
  f.limbs.begin("elbow:left"); f.limbs.begin("palm:left");
  f.limbs.move("elbow:left", { position: add(pole.position, [0, .03, .02]) });
  f.limbs.move("palm:left", { rotation: eulerXYZ([20, 30, 40]) });
  const once = JSON.stringify(f.overlay());
  f.limbs.move("palm:left", { rotation: eulerXYZ([20, 30, 40]) });
  f.limbs.move("elbow:left", { position: add(pole.position, [0, .03, .02]) });
  assert.equal(JSON.stringify(f.overlay()), once);
  f.limbs.end(true);
  const after = f.overlay();
  assert.notDeepEqual(after.steps.find(s => s[0] === "ik"), before.steps.find(s => s[0] === "ik"));
  assert.ok(!after.steps.some(s => s[0] === "bone"));
  assert.equal(palm.available, true);
  const noPole = await limbFixture([["ik", "hand_l", ["rel", "hips", .65, .4, .1], { dur: 0 }]]);
  const elbow = noPole.limbs.state().handles.find(h => h.id === "elbow:left")!;
  noPole.limbs.begin("elbow:left"); noPole.limbs.move("elbow:left", { position: add(elbow.position, [0, .02, .03]) }); noPole.limbs.end(true);
  assert.ok(Object.hasOwn(noPole.overlay().steps.find(s => s[0] === "ik")![3] as object, "pole"));
  noPole.limbs.begin("swivel:left"); noPole.limbs.move("swivel:left", { angle: .3 });
  assert.notDeepEqual(noPole.overlay().steps, noPole.item.clip.steps);
  noPole.limbs.end(false);
});

test("explicit binding uses the resolved object's relative rotation/scale and palm points in that same basis", async () => {
  const f = await limbFixture();
  const anchor = { position: [.2, .7, .1] as Vec3, rotation: eulerXYZ([0, 20, 0]),
    relativeRotation: eulerXYZ([0, 50, 0]), relativeScale: 2 };
  const context = f.S.stage!.getAuthorLimbContext!;
  f.S.stage!.getAuthorLimbContext = () => {
    const original = context()!;
    return { ...original, host: { ...original.host, anchor: name => name === "phone#grip" ? anchor : original.host.anchor(name) } };
  };
  const snapshot = captureBaseline(context()!.baseline);
  const wrist = snapshot.bones.leftHand!.worldPosition;
  assert.equal(f.limbs.commitAsIKCue("left", { palmBinding: true, basisAnchor: "phone#grip" }), true);
  const cue = f.overlay().steps.find(s => s[0] === "ik")!, opts = cue[3] as Record<string, unknown>;
  const basis = { anchor: "phone#grip", position: anchor.position, rotation: anchor.relativeRotation, scale: 2 };
  const encoded = cue[2] as unknown[], expected = pointInBasis(wrist, basis) as unknown[];
  assert.deepEqual(encoded.slice(0, 2), expected.slice(0, 2));
  assert.ok(Math.hypot(...encoded.slice(2).map((v, i) => Number(v) - Number(expected[i + 2]))) < 1e-12);
  const sample = (point: unknown) => compileValue(point).eval({ inputs: { anchor: () => anchor }, total: 0, scrub: true, phases: new Map() }) as Vec3;
  const near = (a: Vec3, b: Vec3) => assert.ok(Math.hypot(...sub(a, b)) < 1e-9);
  near(sample(opts.palm_index), snapshot.bones.leftIndexProximal!.worldPosition);
  near(sample(opts.palm_little), snapshot.bones.leftLittleProximal!.worldPosition);
});

test("missing arm chains expose unavailable handles and reject gestures without changing the FK document", async () => {
  const f = await limbFixture(), before = JSON.stringify(f.overlay());
  delete f.nodes.rightLowerArm;
  assert.equal(f.limbs.state().handles.find(h => h.id === "wrist:right")!.available, false);
  assert.equal(f.limbs.begin("wrist:right"), false);
  assert.equal(f.limbs.commitAsIKCue("right"), false);
  assert.equal(JSON.stringify(f.overlay()), before);
});

test("object-local binding rejects a staged dependency cycle before changing Draft or history", async () => {
  const f = await limbFixture([["prop", "phone", ["attach", "palm_l"], { dur: 0 }]]);
  const context = f.S.stage!.getAuthorLimbContext!;
  f.S.stage!.getAuthorLimbContext = () => {
    const original = context()!;
    return { ...original, host: { ...original.host, anchor: name => name === "phone"
      ? { position: [0, 1, 0], rotation: [0, 0, 0, 1] } : original.host.anchor(name) } };
  };
  const before = JSON.stringify(f.overlay()), dirty = f.workspace.getDraftPoseState!().dirty;
  assert.equal(f.limbs.commitAsIKCue("left", { palmBinding: true, basisAnchor: "phone" }), false);
  assert.equal(JSON.stringify(f.overlay()), before);
  assert.equal(f.workspace.getDraftPoseState!().dirty, dirty);
  assert.equal(f.history.getDebugState().undoCount, 0);
});
