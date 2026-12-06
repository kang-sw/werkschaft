import assert from "node:assert/strict";
import { test } from "node:test";
import { fixture, Element } from "./workspace-fixture.test.ts";
import { createSelectionController } from "./selection-controller.ts";
import { createSelectionSync } from "./selection-sync.ts";
import { cueIdentityOf } from "./gizmo.ts";
import type { GizmoBinding } from "./gizmo.ts";
import type { AuthorGizmoView } from "./bridge.ts";
import { validateClipV2 } from "../companion-clip-v2/validate.ts";
import { recompileStudioAsset } from "./asset.ts";
import { eulerXYZ, IDENTITY } from "../companion-clip-v2/math.ts";
import { stepOptions } from "./ast.ts";

const steps = [
  ["at", 0], ["ik", "hand_l", ["rel", "hips", 0, 1, 0], { pole: ["rel", "hips", 0, 0, 1] }],
  ["look", ["dir", 0, 0]], ["prop", "phone", ["attach", "hand_r"]], ["hips", [0, 0, 0]],
  ["at", 1], ["prop", "phone", ["attach", "hand_r"]],
  ["at", 2], ["expr", "happy", 1],
];
async function setup() {
  const f = await fixture(), controller = createSelectionController();
  f.get().clip = validateClipV2(JSON.stringify({ ...f.get().clip, steps })).document;
  f.state.playTime = 0;
  const calls: { binding: GizmoBinding | null; target?: unknown; view?: AuthorGizmoView }[] = [];
  f.S.stage!.setAuthorGizmo = (binding, target, view) => calls.push({ binding, target, view });
  const sync = createSelectionSync(f.S, controller, {
    document: () => f.get().clip, readOnly: () => !!f.get().readOnly,
  });
  return { ...f, controller, sync, calls };
}

test("pose auto-selects the playhead group and resets pole on the next cue", async () => {
  const f = await setup();
  f.sync.pose();
  assert.equal(f.controller.get().stepIndex, 1);
  f.sync.pick({ kind: "cue", slot: "pole" }); f.sync.pose();
  assert.equal(f.controller.get().slot, "pole");
  assert.equal(f.state.mode, "pole");
  assert.equal(f.calls.at(-1)!.binding!.slot, "pole");
  f.state.playTime = 1; f.sync.pose();
  assert.equal(f.controller.get().stepIndex, 6);
  assert.equal(f.controller.get().slot, "target");
  assert.equal(f.state.mode, "prop");
  f.state.playTime = 2; f.sync.pose();
  assert.equal(f.controller.get().kind, "none", "groups without a spatial cue have no automatic target");
  assert.equal(f.calls.at(-1)!.binding, null);
});

test("explicit none survives pose and seek until an explicit select or clip reset", async () => {
  const f = await setup();
  f.sync.pose(); f.controller.clear();
  for (const playTime of [0, 1, 2, 0]) {
    f.state.playTime = playTime; f.sync.rebindPlayhead(); f.sync.pose();
    assert.equal(f.controller.get().kind, "none");
    assert.equal(f.controller.get().explicitNone, true);
    assert.equal(f.calls.at(-1)!.binding, null);
  }
  f.sync.selectCue(2); f.sync.pose();
  assert.equal(f.controller.get().explicitNone, false);
  assert.equal(f.state.mode, "look");
  f.controller.clear(); f.controller.reset(); f.sync.pose();
  assert.equal(f.controller.get().stepIndex, 1);
  f.controller.clear(); f.sync.pick({ kind: "bone", bone: "head" });
  assert.equal(f.controller.get().kind, "bone");
  assert.equal(f.controller.get().explicitNone, false);
});

test("capability clamps the stage view and readonly clips cannot drag", async () => {
  const f = await setup();
  f.sync.selectCue(2); f.controller.setTransformMode("rotate"); f.sync.pose();
  assert.deepEqual(f.calls.at(-1)!.view, { transformMode: "translate", space: "local", editable: true });
  f.sync.selectCue(3); f.controller.setSpace("world"); f.sync.pose();
  assert.deepEqual(f.calls.at(-1)!.view, { transformMode: "rotate", space: "world", editable: true });
  assert.equal(f.sync.canDragCue(), true);
  f.get().readOnly = true; f.sync.pose();
  assert.equal(f.calls.at(-1)!.binding!.mode, "readonly");
  assert.equal(f.calls.at(-1)!.view!.editable, false);
  assert.equal(f.sync.canDragCue(), false);
});

test("cue rebind follows the live document identity and retains the pole slot", async () => {
  const f = await setup();
  f.sync.selectCue(1, "pole");
  const before = f.controller.get().cueKey;
  f.get().clip = { ...f.get().clip!, steps: [f.get().clip!.steps[0]!, ["mark", "inserted"], ...f.get().clip!.steps.slice(1)] };
  f.sync.rebindCue(2);
  assert.equal(f.controller.get().stepIndex, 2);
  assert.deepEqual(f.controller.get().cueKey, before);
  assert.equal(f.controller.get().slot, "pole");
  f.sync.pose();
  assert.equal(f.calls.at(-1)!.binding!.stepIndex, 2);
});

test("all kinds derive the classic mode and refresh its hint on every change", async () => {
  const f = await setup();
  let hints = 0;
  Object.assign(f.S, { updateHint() { hints++; } });
  for (const [index, slot, mode] of [[1, "target", "ik"], [1, "pole", "pole"], [2, "target", "look"],
    [3, "target", "prop"], [4, "target", "hips"]] as const) {
    const before = hints; f.sync.selectCue(index, slot); f.sync.pose();
    assert.equal(f.state.mode, mode); assert.ok(hints > before);
  }
  f.controller.selectCue(cueIdentityOf(f.get().clip!, 8)!, 8);
  assert.equal(f.state.mode, "none", "non-spatial cues do not introduce another hint mode");
  f.controller.selectBone("head"); assert.equal(f.state.mode, "bone");
  f.controller.clear(); assert.equal(f.state.mode, "none");
  f.state.drawerMode = "calibration"; f.sync.pose();
  assert.equal(f.controller.get().kind, "calibration");
  assert.equal(f.state.mode, "prop", "calibration keeps the browser bridge's existing prop value");
  assert.equal(f.calls.at(-1)!.binding, null);
});

test("FK selectors enter the controller and a bare FK deselect clears it", async () => {
  const f = await setup();
  let bone: string | null = "head";
  f.S.stage!.getSelectedAuthorBone = () => bone;
  const transforms: unknown[] = [];
  f.S.stage!.setAuthorTransform = (...args) => transforms.push(args);
  f.sync.pose();
  assert.equal(f.controller.get().kind, "bone");
  assert.equal(f.controller.get().bone, "head");
  assert.deepEqual(transforms.at(-1), ["rotate", "local"]);
  assert.equal(f.calls.at(-1)!.binding, null);
  f.state.playTime = 1; f.sync.pose();
  assert.equal(f.controller.get().bone, "head", "playhead auto-select never overrides a bone");
  bone = null; f.sync.syncBone();
  assert.equal(f.controller.get().kind, "none");
  assert.equal(f.controller.get().explicitNone, false);
});

test("workspace shares Inspector, viewport pole picks, target routing and clip reset", async () => {
  const f = await fixture();
  const doc = validateClipV2(JSON.stringify({ ...f.get().clip, steps })).document;
  f.get().v2Asset = recompileStudioAsset(f.get().v2Asset!, doc); f.get().clip = doc;
  f.state.playTime = 0; f.workspace.selection();
  assert.deepEqual(f.workspace.getSelection!().cueKey, cueIdentityOf(doc, 1));
  const views: (AuthorGizmoView | undefined)[] = [];
  f.S.stage!.setAuthorGizmo = (_binding, _target, view) => views.push(view);
  f.workspace.gizmoSelect!({ kind: "cue", slot: "pole" });
  assert.equal(f.workspace.getSelection!().slot, "pole");
  assert.equal(f.state.mode, "pole"); assert.ok(views.at(-1));
  const row = (f.S.ui.inspBody as unknown as Element).querySelector('.rsa-cue[data-step="2"]')!;
  assert.ok(row); row.querySelector(".rsa-cue-title")!.listeners.get("click")!({});
  assert.equal(f.workspace.getSelection!().stepIndex, 2);
  assert.equal(f.state.mode, "look");
  for (const target of ["ik", "pole", "look", "prop", "hips"]) {
    f.workspace.selectGizmoTarget!(target); assert.equal(f.state.mode, target);
  }
  f.workspace.selectGizmoTarget!("laptop");
  assert.equal(f.workspace.getSelection!().kind, "calibration");
  f.workspace.setDrawerMode!("timeline-v2");
  assert.equal(f.workspace.getSelection!().kind, "cue");
  assert.equal(f.workspace.getSelection!().slot, "target");
  f.workspace.gizmoSelect!({ kind: "cue", slot: "pole" });
  f.workspace.selection();
  assert.equal(f.workspace.getSelection!().slot, "target");
});

test("workspace permits rotate drags on a translate-readonly prop and forwards the view after writeback", async () => {
  const f = await fixture();
  const doc = validateClipV2(JSON.stringify({ ...f.get().clip, steps: [["at", 0], ["prop", "phone", ["detach"]]] })).document;
  f.get().v2Asset = recompileStudioAsset(f.get().v2Asset!, doc); f.get().clip = doc;
  f.state.playTime = 0; f.workspace.selection();
  const selection = f.workspace.getSelection!();
  assert.equal(selection.capability.translate, false);
  assert.equal(selection.transformMode, "rotate");
  f.S.stage!.getAuthorBasis = () => ({ rotation: IDENTITY, orientation: IDENTITY });
  f.S.stage!.getAuthorEdit = () => ({ kind: "rotation", rotation: eulerXYZ([0, 30, 0]) });
  const views: (AuthorGizmoView | undefined)[] = [];
  f.S.stage!.setAuthorGizmo = (_binding, _target, view) => views.push(view);
  f.workspace.gizmoState(true); f.workspace.gizmoMove(); f.workspace.gizmoState(false);
  assert.equal(f.workspace.getDraftPoseState!().dirty, true);
  assert.deepEqual(stepOptions(f.workspace.getPreviewAsset!(f.get())!.document.steps[1]!)!.value.rot, [0, 30, 0]);
  assert.ok(views.length);
  assert.ok(views.every(view => view?.transformMode === "rotate" && view.editable), "authoring rebind uses the same SoT view");
  assert.deepEqual(f.banners, []);
});
