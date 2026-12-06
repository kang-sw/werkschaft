import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import * as engine from "../../companion-clip-v2.ts";
import { createStudioAuthoringController } from "./authoring-controller.ts";
import { createSelectionController, type EditTarget } from "./selection-controller.ts";
import { cueIdentityOf, createGizmoDrag, type CueIdentity, type GizmoSlot } from "./gizmo.ts";
import { recompileStudioAsset, type StudioAsset } from "./asset.ts";
import type { StudioBridge, StudioItem } from "./bridge.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import { extractNumericLiterals } from "./numbers.ts";
import { readKeyframes } from "./timeline-ops.ts";
import { Element } from "./workspace-fixture.test.ts";

const source = ["ik", "hand_r", ["rel", "hips", .1, 1, .2], { dur: .4, pole: ["rel", "chest", 0, 1, 0] }];
async function fixture(steps: unknown[] = [["at", 0], source, ["at", 2], ["look", ["dir", 0, 0]]],
  target?: EditTarget, playhead = 1) {
  const roots = new Map(["studioInspectorPane", "studioDrawer", "studioInspectorProperties", "btnAddKey", "btnLockKey"]
    .map(id => [id, new Element()] as const));
  const inspBody = new Element();
  const stored = new Map<string, string>();
  Object.assign(globalThis, { document: { activeElement: null, getElementById: (id: string) => roots.get(id) ?? null,
    createElement: (tag: string) => new Element(tag), createElementNS: (_ns: string, tag: string) => new Element(tag) },
    window: {}, sessionStorage: { getItem: (k: string) => stored.get(k) ?? null, setItem: (k: string, v: string) => stored.set(k, v) } });
  const raw = JSON.stringify({ schema: "ws-companion-clip/v2", key: "wave", dur: 4, steps });
  const closure = await engine.loadClipClosure("wave", async () => raw);
  const asset: StudioAsset = { engine, document: engine.validateClipV2(raw).document,
    program: engine.compileClosure(closure), duration: 4, loop: null };
  const state: StudioBridge["state"] = { packInfo: { id: "edit-target", renderer: "vrm", origin: { kind: "local" } },
    manifest: {}, rev: "r0", items: new Map(), selectedKey: "wave", selectedKfIdx: 0, drawerMode: "timeline-v2",
    playTime: playhead, v2Total: playhead, playing: false, saving: false, calibrationDirty: false, boot: {} };
  const item: StudioItem = { key: "wave", kind: "clip-v2", clip: asset.document, v2Asset: asset, saved: true };
  state.items.set(item.key, item);
  const host = {} as { rigStudioHistory: { createHistoryManager(options: unknown): StudioBridge["history"] } };
  runInNewContext(readFileSync(new URL("../../../../internal/wsdashboard/assets/dashboard-companion-rig-studio-history.js", import.meta.url), "utf8"),
    { window: { WsCompanion: host }, setTimeout, clearTimeout });
  const history = host.rigStudioHistory.createHistoryManager({ getItems: () => state.items, getCalibration: () => ({}),
    getSelection: () => ({ selectedKey: state.selectedKey }) });
  const selection = createSelectionController();
  if (target) selection.setEditTarget(target);
  let bone: string | null = null, position: [number, number, number] | undefined;
  let installs = 0, inspectorReads = 0;
  const gizmos: { stepIndex: number; slot: GizmoSlot }[] = [];
  const rebinds: { stepIndex: number; slot?: GizmoSlot; cueKey?: CueIdentity }[] = [];
  const bridge = { state, history, ui: { inspBody }, getSelectedItem: () => item, isPackAuthorable: () => ({ ok: true }),
    evaluateCurrentPose() {}, renderInspector() {}, stage: {
      getSelectedAuthorBone: () => bone, getAuthorBoneEdit: () => bone ? { bone, rotation: [10, 20, 30], position } : undefined,
      getHumanoidPose: () => ({ head: [0, 0, 0] }), getAuthorHipsPosition: () => position,
      setAuthorBoneEditable() {}, setAuthorGizmo(binding: { stepIndex: number; slot: GizmoSlot } | null) { if (binding) gizmos.push(binding); },
    } } as unknown as StudioBridge;
  // A deliberately contradictory Inspector row must have no say in the selected slot.
  const domRow = new Element(); domRow.className = "rsa-cue rsa-cue-active"; domRow.dataset.step = "1";
  const domPole = new Element(); domPole.className = "rsa-cue-pole rsa-cue-slot-active"; domRow.append(domPole);
  inspBody.append(domRow);
  const query = inspBody.querySelector.bind(inspBody);
  inspBody.querySelector = selector => { inspectorReads++; return query(selector); };
  const options = {
    install(current: StudioItem, next: ClipV2Document) {
      current.v2Asset = recompileStudioAsset(current.v2Asset!, next); current.clip = current.v2Asset.document; installs++;
    },
    refresh() { controller.sync(); }, release() {}, seek(t: number) { state.playTime = t; },
    selected() {
      const s = selection.get();
      return s.kind === "cue" && s.cueKey ? { cueKey: s.cueKey, stepIndex: s.stepIndex, slot: s.slot } : null;
    },
    ...(target ? { editTarget: () => selection.get().editTarget } : {}),
    rebindCue(stepIndex: number, slot?: GizmoSlot, cueKey?: CueIdentity) {
      rebinds.push({ stepIndex, slot, cueKey }); selection.rebind(stepIndex, slot, cueKey);
    },
  };
  const controller = createStudioAuthoringController(bridge, options);
  controller.sync();
  const select = (step = 1, slot: GizmoSlot = "target") => selection.selectCue(cueIdentityOf(controller.getDocument()!, step, slot)!, step, slot);
  select();
  const numeric = (value = .6) => {
    const doc = controller.getDocument()!;
    const index = selection.get().stepIndex;
    controller.number(extractNumericLiterals(doc).find(c => c.stepIndex === index && c.path.join(".") === `steps.${index}.2.2`)!, value);
  };
  const gizmo = (delta = .5, base = controller.getDocument()!, step = selection.get().stepIndex) => {
    const drag = createGizmoDrag(base, step, selection.get().slot, { rotation: [0, 0, 0, 1] });
    const result = drag.finish({ kind: "world-delta", delta: [delta, 0, 0] });
    assert.ok(result.ok);
    controller.previewCueDocument(result.document, step);
  };
  return { controller, selection, state, item, select, numeric, gizmo, gizmos, rebinds, options,
    installs: () => installs, inspectorReads: () => inspectorReads,
    bone(name: string, pos?: [number, number, number]) { bone = name; position = pos; selection.selectBone(name); } };
}
function cues(doc: ClipV2Document, time: number) {
  return readKeyframes(doc).find(frame => frame.atS === time)?.steps.filter(step => step[0] === "ik") ?? [];
}

for (const mode of ["source", "playhead"] as const) {
  for (const input of ["numeric", "gizmo"] as const) {
    for (const commit of ["key", "auto"] as const) {
      test(`${mode} ${input} away from cue time, committed by ${commit}, keeps targeting sticky`, async () => {
        const f = await fixture(undefined, mode);
        const before = structuredClone(f.item.clip!);
        if (commit === "auto") f.controller.actions.autoKey(true);
        f.controller.beginEdit(); f[input](); f.controller.endEdit();
        const doc = f.controller.getDocument()!;
        assert.equal(f.selection.get().editTarget, mode);
        assert.equal(doc.steps.length, before.steps.length + (mode === "playhead" ? 2 : 0));
        const target = mode === "source" ? 0 : 1;
        assert.equal((cues(doc, target)[0]![2] as unknown[])[2], .6);
        assert.equal((cues(doc, target)[0]![3] as { dur: number }).dur, mode === "source" ? .4 : 0);
        if (mode === "source") assert.equal(cues(doc, 1).length, 0);
        else assert.deepEqual(cues(doc, 0), cues(before, 0));
        assert.equal(f.selection.get().cueKey?.atS, target);
        assert.equal(f.rebinds.at(-1)?.cueKey?.atS, target);
        if (commit === "key") {
          assert.equal(JSON.stringify(f.item.clip), JSON.stringify(before));
          assert.equal(f.controller.getDraftPoseState().dirty, true);
          f.controller.key();
        }
        assert.equal(f.controller.getDraftPoseState().dirty, false);
        assert.equal(JSON.stringify(f.item.clip), JSON.stringify(doc));
        assert.equal(f.installs(), 1);
        assert.equal(f.selection.get().editTarget, mode);
      });
    }
    test(`${mode} ${input} at cue time edits in place and retains duration`, async () => {
      const f = await fixture(undefined, mode, 0);
      f[input]();
      const doc = f.controller.getDocument()!;
      assert.equal(doc.steps.length, f.item.clip!.steps.length);
      assert.equal((cues(doc, 0)[0]![2] as unknown[])[2], .6);
      assert.equal((cues(doc, 0)[0]![3] as { dur: number }).dur, .4);
    });
  }
}

test("absent editTarget defaults to source; duplicate dropping uses source time and rebinds after gesture", async () => {
  const f = await fixture([["at", 0], source, source, ["at", 1], source]);
  f.select(2, "pole");
  const before = structuredClone(f.item.clip!);
  f.controller.beginEdit();
  f.gizmo(.5);
  assert.equal(f.rebinds.length, 0);
  f.controller.endEdit();
  const doc = f.controller.getDocument()!;
  assert.equal(doc.steps.length, before.steps.length - 1);
  assert.equal(cues(doc, 0).length, 1);
  assert.deepEqual(cues(doc, 1), cues(before, 1));
  assert.equal(f.selection.get().stepIndex, 1);
  assert.equal(f.selection.get().slot, "pole");
  assert.equal(f.rebinds.length, 1);
  assert.equal(f.controller.undoDraft(), true);
  assert.equal(f.selection.get().slot, "pole");
  assert.equal(f.gizmos.at(-1)?.slot, "pole");
  assert.equal(f.controller.redoDraft(), true);
  assert.equal(f.selection.get().stepIndex, 1);
});

test("SoT slot wins over contradictory Inspector DOM; null selection preserves detached handles", async () => {
  const f = await fixture();
  f.gizmo();
  assert.equal(f.gizmos.at(-1)?.slot, "target");
  f.select(1, "pole"); f.gizmo(.2);
  assert.equal(f.gizmos.at(-1)?.slot, "pole");
  f.selection.clear();
  const gizmoCount = f.gizmos.length;
  const doc = structuredClone(f.controller.getDocument()!);
  doc.steps[1]![2] = ["rel", "hips", .8, 1, .2];
  f.controller.previewCueDocument(doc, 1);
  assert.equal(f.gizmos.length, gizmoCount, "cleared selection never reattaches a gizmo");
  assert.equal(f.controller.selected_cue, null);
  assert.equal(f.inspectorReads(), 0);
});

test("clean K on hips installs rotation and translated position together without changing targeting", async () => {
  for (const mode of ["source", "playhead"] as const) {
    const f = await fixture(undefined, mode);
    f.bone("hips", [.2, .3, .4]);
    f.controller.key();
    const frame = readKeyframes(f.item.clip!).find(frame => frame.atS === 1)!;
    assert.deepEqual(frame.steps, [["bone", "hips", 10, 20, 30, { dur: 0 }], ["hips", [.2, .3, .4], { dur: 0 }]]);
    assert.equal(f.installs(), 1);
    assert.equal(f.selection.get().editTarget, mode);
    assert.equal(f.item.clip!.steps.some(step => step[0] === "pose"), false);
  }
});

test("at rows and duration chips keep their direct timeline mutation path in playhead mode", async () => {
  for (const field of ["at", "dur"] as const) {
    const f = await fixture(undefined, "playhead");
    const chip = extractNumericLiterals(f.item.clip!).find(c => field === "at" ? c.opcode === "at" && c.value === 2 : c.path.at(-1) === "dur")!;
    f.controller.number(chip, field === "at" ? 3 : .7);
    assert.equal(f.installs(), 1);
    assert.equal(f.controller.getDraftPoseState().dirty, false);
    assert.equal(cues(f.item.clip!, 1).length, 0);
  }
});

for (const mode of ["source", "playhead"] as const) {
  test(`${mode} numeric gesture keeps patching its cue when insertion or duplicate collapse shifts indices`, async () => {
    const steps = [["at", 0], source, source, ["at", 2], ["look", ["dir", 0, 0]]];
    const f = await fixture(steps, mode, mode === "playhead" ? 0 : 1);
    // For insertion before the source, move the source group later than the playhead.
    if (mode === "playhead") {
      f.item.clip!.steps[0]![1] = 1;
      f.item.v2Asset = recompileStudioAsset(f.item.v2Asset!, f.item.clip!);
    }
    f.select(2);
    const before = structuredClone(f.item.clip!);
    const chip = extractNumericLiterals(f.controller.getDocument()!).find(c => c.path.join(".") === "steps.2.2.2")!;
    f.controller.beginEdit();
    f.controller.number(chip, .5);
    f.controller.number(chip, .8);
    f.controller.endEdit();
    const doc = f.controller.getDocument()!, target = 0;
    assert.equal((cues(doc, target)[0]![2] as unknown[])[2], .8);
    if (mode === "playhead") {
      assert.deepEqual(cues(doc, 1), cues(before, 1));
    }
    assert.equal(f.selection.get().cueKey?.atS, target);
  });
}
