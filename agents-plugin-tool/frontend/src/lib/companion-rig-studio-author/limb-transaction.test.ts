import assert from "node:assert/strict";
import { test } from "node:test";
import { IDENTITY, multiply, inverse, add, eulerXYZ } from "../companion-clip-v2/math.ts";
import type { Vec3 } from "../companion-clip-v2/math.ts";
import { captureBaseline } from "./fk-baseline.ts";
import { limbFixture } from "./limb-fixture.test.ts";
import type { LimbHandleId, LimbTarget } from "./limb-transaction.ts";
import { createLimbTransactionController } from "./limb-transaction.ts";
import { createSelectionController } from "./selection-controller.ts";
import { formatLimbOwnerLabel } from "./limb-panel.ts";
import { validateClipV2 } from "../companion-clip-v2/validate.ts";
import { sampleTrack } from "../companion-clip-v2/track.ts";

const json = (value: unknown) => JSON.stringify(value);
const bones = (steps: unknown[][]) => steps.filter(s => s[0] === "bone").map(s => String(s[1]));
const arm = (side = "left") => [side + "UpperArm", side + "LowerArm", side + "Hand"];
const nearPose = (a: Record<string, number[]>, b: Record<string, number[]>) => {
  for (const name of Object.keys(a)) assert.ok(Math.min(
    Math.hypot(...a[name]!.map((v, i) => v - b[name]![i]!)),
    Math.hypot(...a[name]!.map((v, i) => v + b[name]![i]!))) < 1e-9, name);
};
function* permutations<T>(values: readonly T[]): Generator<T[]> {
  if (!values.length) { yield []; return; }
  for (let i = 0; i < values.length; i++) for (const rest of permutations(values.filter((_, j) => j !== i))) yield [values[i]!, ...rest];
}

test("workspace controller solves both arms and fingertips in any enrollment/move order from one baseline", async () => {
  let expected = "";
  const ids: LimbHandleId[] = ["wrist:left", "wrist:right", "tip:left:index", "tip:right:little"];
  for (const order of permutations(ids)) {
    const f = await limbFixture(), limbs = f.limbs;
    const b = captureBaseline(f.stage.limbContext()!.baseline);
    limbs.setFingers(true);
    const targets: Record<string, LimbTarget> = {
      "wrist:left": { position: [.75, 1.4, .2] }, "wrist:right": { position: [-.75, 1.3, .15] },
    };
    for (const side of ["left", "right"] as const) {
      limbs.handFocus(side);
      const handle = limbs.state().handles.find(h => h.id === (side === "left" ? "tip:left:index" : "tip:right:little"))!;
      targets[handle.id] = { position: add(handle.position, [side === "left" ? -.025 : .025, -.015, 0]) };
    }
    for (const id of order) {
      if (id.startsWith("tip:")) limbs.handFocus(id.split(":")[1] as "left" | "right");
      assert.equal(limbs.begin(id), true, id); limbs.move(id, targets[id]!);
    }
    limbs.end(true);
    const next = json(f.overlay());
    if (!expected) expected = next; else assert.equal(next, expected, order.join(","));
    const after = captureBaseline(f.stage.limbContext()!.baseline);
    assert.notDeepEqual(after.bones.leftUpperArm!.localRotation, b.bones.leftUpperArm!.localRotation);
    assert.equal(f.history.getDebugState().undoCount, 0, "Auto-Key OFF leaves one Draft edit");
    const history = (f.S as unknown as { draftHistory: { undo(): boolean; canUndo(): boolean } }).draftHistory;
    assert.equal(history.undo(), true); assert.equal(history.canUndo(), false);
    assert.equal(json(f.overlay()), json(f.item.clip));
  }
});

test("no-cue wrist drags write only changed arm FK, shoulder is opt-in, repeated targets have zero drift", async () => {
  for (const clavicle of [false, true]) {
    const f = await limbFixture(), target: Vec3 = [.7, 1.6, .16];
    assert.equal(f.limbs.state().autoClavicle, false);
    f.limbs.setAutoClavicle(clavicle);
    assert.equal(f.limbs.begin("wrist:left"), true);
    f.limbs.move("wrist:left", { position: target }); f.limbs.end(true);
    const first = json(f.overlay()), firstPose = f.pose();
    assert.ok(bones(f.overlay().steps).every(name => arm().includes(name) || clavicle && name === "leftShoulder"));
    assert.equal(bones(f.overlay().steps).includes("leftShoulder"), clavicle);
    assert.ok(!f.overlay().steps.some(s => s[0] === "ik"));
    for (let i = 0; i < 8; i++) {
      assert.equal(f.limbs.begin("wrist:left"), true);
      f.limbs.move("wrist:left", { position: target }); f.limbs.end(true);
      assert.equal(json(f.overlay()), first); nearPose(f.pose(), firstPose);
    }
    f.workspace.commitDraftPose!(); nearPose(f.pose(), f.playbackPose(f.item.clip));
  }
});

test("explicit IK conversion filters this transaction's arm/shoulder, keeps finger FK, and opts into paired palm binding", async () => {
  for (const palmBinding of [false, true]) {
    const f = await limbFixture(); f.limbs.setAutoClavicle(true); f.limbs.handFocus("left"); f.limbs.setFingers(true);
    const tip = f.limbs.state().handles.find(h => h.id === "tip:left:middle")!;
    f.limbs.begin("wrist:left"); f.limbs.begin("tip:left:middle");
    f.limbs.move("wrist:left", { position: [.7, 1.55, .2] });
    f.limbs.move("tip:left:middle", { position: add(tip.position, [-.025, -.015, 0]) }); f.limbs.end(true);
    assert.ok(bones(f.overlay().steps).includes("leftShoulder"));
    assert.equal(f.limbs.commitAsIKCue("left", { palmBinding, basisAnchor: "unavailable" }), true);
    const doc = f.overlay(), names = bones(doc.steps);
    assert.ok(names.some(name => name.startsWith("leftMiddle")));
    assert.ok(names.every(name => ![...arm(), "leftShoulder"].includes(name)));
    const cue = doc.steps.find(s => s[0] === "ik")!, opts = cue[3] as Record<string, unknown>;
    assert.equal((cue[2] as unknown[])[1], "hips");
    assert.equal(Object.hasOwn(opts, "palm_index"), palmBinding);
    assert.equal(Object.hasOwn(opts, "palm_little"), palmBinding);
    validateClipV2(json(doc));
    const previewPose = f.pose(); f.workspace.commitDraftPose!();
    assert.equal(json(f.item.clip), json(doc)); nearPose(previewPose, f.playbackPose(doc));
  }
});

test("retargeted own IK previews the committed clip exactly, with runtime clavicle once and no FK", async () => {
  const f = await limbFixture([["ik", "hand_l", ["rel", "hips", .65, .4, .15], { dur: 0, pole: ["rel", "hips", .4, .25, .25] }]]);
  f.workspace.selectGizmoTarget!("ik"); f.limbs.setAutoClavicle(true);
  assert.equal(f.workspace.getSelection!().cueKey?.opcode, "ik");
  const chosen = f.limbs.state().handles.find(h => h.id === "wrist:left")!;
  assert.equal(chosen.owner, "cue"); assert.equal(chosen.ownerLabel, formatLimbOwnerLabel({ identity: { opcode: "ik", target: "hand_l", atS: 0 } }));
  const before = json(f.item.clip);
  assert.equal(f.limbs.begin("wrist:left"), true); assert.equal(f.limbs.state().autoClavicleApplicable, false);
  f.limbs.move("wrist:left", { position: [.73, 1.5, .18] });
  const first = json(f.overlay());
  f.limbs.move("wrist:left", { position: [.73, 1.5, .18] }); assert.equal(json(f.overlay()), first);
  assert.equal(bones(f.overlay().steps).length, 0);
  const preview = f.overlay(), pose = f.pose(); f.limbs.end(true);
  assert.equal(json(f.item.clip), before); f.workspace.commitDraftPose!();
  assert.equal(json(f.item.clip), json(preview)); nearPose(pose, f.playbackPose(preview));
});

test("positive blend-only IK takes transient/FK badge path; FK bone edits stay writable", async () => {
  const f = await limbFixture([["blend", "reach", { w: 1 }]], {
    reach: [["ik", "hand_l", ["rel", "hips", .65, .4, .15], { dur: 0 }]],
  });
  assert.equal(f.limbs.state().handles.find(h => h.id === "wrist:left")!.owner, "transient");
  assert.equal(f.limbs.state().suspendedBones.has("leftUpperArm"), true);
  assert.equal(f.limbs.begin("wrist:left"), true);
  f.limbs.move("wrist:left", { position: [.7, 1.45, .2] }); f.limbs.end(true);
  assert.ok(bones(f.overlay().steps).some(name => arm().includes(name)));
  f.workspace.gizmoSelect!({ kind: "bone", bone: "leftUpperArm" });
  f.workspace.gizmoState(true); f.nodes.leftUpperArm.quaternion.fromArray(eulerXYZ([10, 20, 30]));
  f.workspace.gizmoMove(); f.workspace.gizmoState(false);
  assert.ok(bones(f.overlay().steps).includes("leftUpperArm"));
  assert.ok(!f.overlay().steps.some(s => s[0] === "ik_off"));
  assert.equal(f.limbs.state().handles.find(h => h.id === "wrist:left")!.suspended, true);
});

test("hand focus and Fingers disclose tips, missing chains remain unavailable, index owner routes only index", async () => {
  const f = await limbFixture([["ik", "hand_l", ["rel", "hips", .65, .4, .15], { dur: 0, tip: "index" }]]);
  assert.ok(!f.limbs.state().handles.some(h => h.kind === "fingertip"));
  f.limbs.setFingers(true); assert.ok(!f.limbs.state().handles.some(h => h.kind === "fingertip"));
  f.limbs.handFocus("left"); assert.equal(f.limbs.state().handles.filter(h => h.kind === "fingertip").length, 5);
  const handle = f.limbs.state().handles.find(h => h.id === "tip:left:index")!;
  assert.equal(handle.owner, "cue"); f.limbs.begin(handle.id);
  f.limbs.move(handle.id, { position: add(handle.position, [0, .03, 0]) }); f.limbs.end(true);
  assert.equal(bones(f.overlay().steps).length, 0);
  assert.notEqual(json(f.overlay()), json(f.item.clip));
  const middle = f.limbs.state().handles.find(h => h.id === "tip:left:middle")!;
  assert.equal(middle.owner, "transient"); f.limbs.begin(middle.id);
  f.limbs.move(middle.id, { position: add(middle.position, [-.03, -.01, 0]) }); f.limbs.end(true);
  assert.ok(bones(f.overlay().steps).some(name => name.startsWith("leftMiddle")));
  delete f.nodes.leftRingIntermediate;
  assert.equal(f.limbs.state().handles.find(h => h.id === "tip:left:ring")!.available, false);
  assert.equal(f.limbs.begin("tip:left:ring"), false);
  f.limbs.handFocus("right"); assert.ok(f.limbs.state().handles.filter(h => h.kind === "fingertip").every(h => h.side === "right"));
  f.limbs.setFingers(false); assert.ok(!f.limbs.state().handles.some(h => h.kind === "fingertip"));
});

test("cancel restores clean or existing Draft exactly and Auto-Key commits once on successful end", async () => {
  for (const autoKey of [false, true]) {
    const f = await limbFixture();
    f.workspace.setAutoKey!(autoKey);
    const before = json(f.overlay()), history = f.history.getDebugState().undoCount;
    f.limbs.begin("wrist:left"); f.limbs.move("wrist:left", { position: [.7, 1.4, .1] }); f.limbs.end(false);
    assert.equal(json(f.overlay()), before); assert.equal(f.history.getDebugState().undoCount, history);
    f.limbs.begin("wrist:left");
    for (const y of [1.3, 1.4, 1.5]) f.limbs.move("wrist:left", { position: [.65, y, .2] });
    f.limbs.end(true);
    assert.equal(f.history.getDebugState().undoCount, history + (autoKey ? 1 : 0));
    const draftBefore = json(f.overlay());
    f.limbs.begin("wrist:right"); f.limbs.move("wrist:right", { position: [-.7, 1.4, .1] }); f.limbs.end(false);
    assert.equal(json(f.overlay()), draftBefore);
  }
});

test("overlapping own weighted tracks prefer the Wave 1 active cue, otherwise last applied, and name it", async () => {
  const f = await limbFixture([["at", 0], ["ik", "hand_l", ["rel", "hips", .5, .4, .1], { dur: 0 }],
    ["at", .25], ["ik", "hand_l", ["rel", "hips", .6, .4, .1], { dur: 0 }]]);
  const context = f.stage.limbContext()!, own = context.own;
  const latest = own.source.tracks.find(t => t.cue.kind === "ik")!;
  const firstCue = own.clip.tracks.get("ik:hand_l")![0]!;
  own.source.tracks.unshift({ ...latest, cue: firstCue, previous: undefined, memory: {} });
  const selection = createSelectionController();
  const controller = createLimbTransactionController({ context: () => context, document: () => f.item.clip,
    snapshot: () => null, activeCue: () => selection.get().cueKey, time: () => .5, scope: () => "limbs", writable: () => true,
    beginEdit() {}, endEdit() {}, preview: () => true, restore: () => true, ownerLabel: formatLimbOwnerLabel });
  assert.equal(controller.state().handles.find(h => h.id === "wrist:left")!.ownerLabel,
    formatLimbOwnerLabel({ identity: { opcode: "ik", target: "hand_l", atS: .25 } }));
  selection.selectCue({ atS: 0, opcode: "ik", target: "hand_l", slot: "target" }, 1);
  const chosen = controller.state().handles.find(h => h.id === "wrist:left")!;
  assert.equal(chosen.ownerLabel, formatLimbOwnerLabel({ identity: { opcode: "ik", target: "hand_l", atS: 0 } }));
  const sample = sampleTrack(own.source.tracks[0]!, context.host);
  assert.equal(sample?.kind, "ik"); if (sample?.kind === "ik") assert.deepEqual(chosen.position, sample.point);
});


test("mixed own-cue retarget survives opposite transient arm conversion exactly", async () => {
  for (const palmBinding of [false, true]) {
    const f = await limbFixture([["ik", "hand_l", ["rel", "hips", .65, .4, .15], {
      dur: 0, pole: ["rel", "hips", .4, .25, .25],
      palm_index: ["rel", "hips", .7, .4, .2], palm_little: ["rel", "hips", .7, .4, .1],
    }]]);
    f.workspace.selectGizmoTarget!("ik");
    f.limbs.setAutoClavicle(true);
    const original = structuredClone(f.overlay().steps.find(s => s[0] === "ik"));
    for (const id of ["wrist:left", "elbow:left", "palm:left", "wrist:right"] as const)
      assert.equal(f.limbs.begin(id), true);
    f.limbs.move("wrist:left", { position: [.73, 1.5, .18] });
    f.limbs.move("elbow:left", { position: [.4, 1.3, .3] });
    f.limbs.move("palm:left", { rotation: eulerXYZ([15, 20, 10]) });
    f.limbs.move("wrist:right", { position: [-.7, 1.55, .2] });
    f.limbs.end(true);
    const preview = structuredClone(f.overlay().steps.find(s => s[0] === "ik"));
    assert.notDeepEqual(preview, original);
    assert.ok(bones(f.overlay().steps).some(name => arm("right").includes(name)));
    assert.equal(f.limbs.commitAsIKCue("right", { palmBinding }), true);
    assert.equal(json(f.overlay().steps.find(s => s[0] === "ik" && s[1] === "hand_l")), json(preview));
    assert.equal(f.overlay().steps.filter(s => s[0] === "ik" && s[1] === "hand_r").length, 1);
    assert.ok(bones(f.overlay().steps).every(name => ![...arm("right"), "rightShoulder"].includes(name)));
    validateClipV2(json(f.overlay()));
    const doc = structuredClone(f.overlay()), pose = f.pose();
    f.workspace.commitDraftPose!();
    assert.equal(json(f.item.clip), json(doc));
    nearPose(pose, f.playbackPose(doc));
  }
});

test("fingertip availability rejects missing and degenerate anatomical rest frames", async () => {
  const f = await limbFixture(), original = f.S.stage!.getAuthorLimbContext!;
  f.limbs.setFingers(true); f.limbs.handFocus("left");
  for (const fingers of [{}, { index: { segments: [[0, 1, 0], [1, 0, 0], [1, 0, 0]] as const } }]) {
    f.S.stage!.getAuthorLimbContext = () => {
      const context = original()!;
      return { ...context, baseline: { ...context.baseline, rest: {
        left: { handedness: 1, palmNormal: [0, 1, 0], across: [0, 0, 1], fingers },
      } } };
    };
    const handle = f.limbs.state().handles.find(h => h.id === "tip:left:index")!;
    assert.equal(handle.available, false);
    assert.equal(f.limbs.begin(handle.id), false);
  }
});


test("missing cue rotation writes absolute physical hand orientation for both VRM bases", async () => {
  for (const vrm0 of [false, true]) for (const initial of [eulerXYZ([0, 180, 0]), IDENTITY, eulerXYZ([25, 70, -15])]) {
    for (const delta of [[0, 0, 0], [.4, 0, 0], [0, .4, 0]] as Vec3[]) {
      const f = await limbFixture([["ik", "hand_l", ["rel", "hips", .65, .4, .15], { dur: 0 }]]);
      const original = f.S.stage!.getAuthorLimbContext!;
      f.S.stage!.getAuthorLimbContext = () => {
        const context = original()!, source = context.baseline;
        return { ...context, baseline: { ...source, vrm0, bone(name: string) {
          const bone = source.bone(name);
          return bone && { ...bone, worldRotation: () => name === "leftHand" ? initial
            : name === "leftLowerArm" ? eulerXYZ([30, 40, 20]) : bone.worldRotation() };
        } } };
      };
      const desired = multiply(eulerXYZ(delta), initial);
      assert.equal(f.limbs.begin("palm:left"), true);
      f.limbs.move("palm:left", { rotation: desired });
      const cue = f.overlay().steps.find(s => s[0] === "ik")!;
      const rot = (cue[3] as { rot: Vec3 }).rot;
      assert.ok(rot, "absolute rotation was written");
      const physical = multiply(eulerXYZ(rot), vrm0 ? [0, 1, 0, 0] : IDENTITY);
      const error = multiply(physical, inverse(desired));
      assert.ok(Math.hypot(error[0], error[1], error[2]) < .00003, JSON.stringify({vrm0, delta, rot}));
      f.limbs.end(false);
    }
  }
});

test("index owner exposes physical wrist separately from the effector target", async () => {
  const f = await limbFixture([["ik", "hand_l", ["rel", "hips", .65, .4, .15], { dur: 0, tip: "index" }]]);
  const b = captureBaseline(f.stage.limbContext()!.baseline);
  const h = f.limbs.state().handles.find(h => h.id === "palm:left")!;
  assert.deepEqual(h.physicalWrist, b.bones.leftHand!.worldPosition);
  const wrist = f.limbs.state().handles.find(h => h.id === "wrist:left")!;
  assert.notDeepEqual(wrist.position, h.physicalWrist);
});
