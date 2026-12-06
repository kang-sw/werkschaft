import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import * as engine from "../../companion-clip-v2.ts";
import { createStudioAuthoringController } from "./authoring-controller.ts";
import type { HumanoidPose } from "./bone-gizmo.ts";
import { AUTHORING_TEXT } from "./authoring-panel.ts";
import { recompileStudioAsset, type StudioAsset } from "./asset.ts";
import type { StudioBridge, StudioItem } from "./bridge.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import { createSelectionController } from "./selection-controller.ts";
import { cueIdentityOf, type GizmoSlot } from "./gizmo.ts";
import { extractNumericLiterals } from "./numbers.ts";

class MockEl {
  children: MockEl[] = []; parentNode: MockEl | null = null;
  id = ""; className = ""; textContent = ""; hidden = false; disabled = false;
  checked = false; value = ""; type = ""; min = ""; max = ""; step = ""; title = ""; htmlFor = "";
  dataset: Record<string, string> = {}; attributes = new Map<string, string>();
  listeners = new Map<string, Set<() => void>>(); classes = new Set<string>();
  classList = {
    contains: (name: string) => this.classes.has(name) || this.className.split(/\s+/).includes(name),
    toggle: (name: string, on?: boolean) => {
      const next = on ?? !this.classes.has(name);
      if (next) this.classes.add(name); else this.classes.delete(name);
      return next;
    },
  };
  get valueAsNumber() { return this.value.trim() ? Number(this.value) : NaN; }
  append(...nodes: MockEl[]) { for (const n of nodes) { n.parentNode = this; this.children.push(n); } }
  prepend(node: MockEl) { node.parentNode = this; this.children.unshift(node); }
  after(...nodes: MockEl[]) { const idx = this.parentNode?.children.indexOf(this) ?? -1; if (idx >= 0) this.parentNode!.children.splice(idx + 1, 0, ...nodes); }
  addEventListener(event: string, fn: () => void) { if (!this.listeners.has(event)) this.listeners.set(event, new Set()); this.listeners.get(event)!.add(fn); }
  removeEventListener(event: string, fn: () => void) { this.listeners.get(event)?.delete(fn); }
  setAttribute(k: string, v: string) { this.attributes.set(k, v); }
  remove() { if (this.parentNode) this.parentNode.children = this.parentNode.children.filter(c => c !== this); this.parentNode = null; }
  fire(event: string) { this.listeners.get(event)?.forEach(fn => fn()); }
  click() { this.fire("click"); }
  all(): MockEl[] { return [this, ...this.children.flatMap(c => c.all())]; }
  querySelectorAll(sel: string): MockEl[] {
    const parts = sel.split(".").filter(Boolean);
    return this.all().filter(n => n !== this && parts.every(c => n.className.split(/\s+/).includes(c) || n.classes.has(c)));
  }
  querySelector(sel: string) { return this.querySelectorAll(sel)[0] ?? null; }
}

type History = StudioBridge["history"] & { undo(): unknown; redo(): unknown; getDebugState(): { undoCount: number; redoCount: number; txActive: boolean } };
const json = (v: unknown) => JSON.parse(JSON.stringify(v)) as unknown;

async function draftFixture(steps: unknown[] = [["at", 0], ["pose", { head: [10, 20, 30] }, { dur: 0 }], ["at", 1], ["hips", [0, 0, 0]]]) {
  const nodes: MockEl[] = [];
  const inspBody = new MockEl();
  const roots = new Map(["studioInspectorPane", "studioDrawer", "studioInspectorProperties", "btnAddKey", "btnLockKey"].map(id => {
    const n = new MockEl(); n.id = id; nodes.push(n); return [id, n] as const;
  }));
  const doc = {
    getElementById: (id: string) => roots.get(id) ?? null, activeElement: null,
    createElement() { const n = new MockEl(); nodes.push(n); return n; },
    createElementNS() { const n = new MockEl(); nodes.push(n); return n; },
  };
  const stored = new Map<string, string>();
  Object.assign(globalThis, { document: doc, window: {}, sessionStorage: { getItem: (k: string) => stored.get(k) ?? null, setItem: (k: string, v: string) => stored.set(k, v) } });
  const raw = JSON.stringify({ schema: "ws-companion-clip/v2", key: "wave", dur: 4, loop: [.75, 2.75], steps });
  const closure = await engine.loadClipClosure("wave", async () => raw);
  const first: StudioAsset = { engine, document: engine.validateClipV2(raw).document, program: engine.compileClosure(closure), duration: 4, loop: [750, 2750] };
  const state: StudioBridge["state"] = {
    packInfo: { id: "pack", renderer: "vrm", origin: { kind: "local" } }, manifest: {}, rev: "r0", items: new Map(),
    selectedKey: "wave", selectedKfIdx: 0, drawerMode: "timeline-v2", playTime: 0, v2Total: 0, playing: false, saving: false, calibrationDirty: false, boot: {},
  };
  state.items.set("wave", { key: "wave", kind: "clip-v2", clip: first.document, v2Asset: first, saved: true });
  const host = {} as { rigStudioHistory: { createHistoryManager(options: unknown): History } };
  runInNewContext(readFileSync(new URL("../../../../internal/wsdashboard/assets/dashboard-companion-rig-studio-history.js", import.meta.url), "utf8"),
    { window: { WsCompanion: host }, setTimeout, clearTimeout });
  const history = host.rigStudioHistory.createHistoryManager({
    getItems: () => state.items, getCalibration: () => ({}), getSelection: () => ({ selectedKey: state.selectedKey, selectedKfIdx: state.selectedKfIdx }),
  });
  let stagePose: HumanoidPose = { head: [10, 20, 30] };
  let selectedBone: string | null = "head";
  const gizmoCalls: { stepIndex: number; op: string; step: unknown }[] = [];
  let inspectorRenders = 0, topBarSyncs = 0;
  const get = () => state.items.get(state.selectedKey)!;
  const install = (item: StudioItem, next: ClipV2Document) => {
    item.v2Asset = recompileStudioAsset(item.v2Asset ?? first, next); item.clip = item.v2Asset.document;
    history.syncItemDirty(item);
  };
  const bridge = {
    state, history, getSelectedItem: get, evaluateCurrentPose() {},
    ui: { inspBody },
    renderInspector() { inspectorRenders++; },
    syncTopBar() { topBarSyncs++; },
    isPackAuthorable: (pack: StudioBridge["state"]["packInfo"]) => ({ ok: pack?.origin?.kind === "local" }),
    stage: {
      getHumanoidPose: () => stagePose,
      getSelectedAuthorBone: () => selectedBone,
      selectAuthorBone(name: string | null) { selectedBone = name; return true; },
      setAuthorBoneEditable() {},
      getAuthorBoneEdit: () => selectedBone ? { bone: selectedBone, rotation: [15, 20, 30] } : undefined,
      setAuthorGizmo(binding: { stepIndex: number } | null, step?: unknown) {
        if (binding && Array.isArray(step)) gizmoCalls.push({ stepIndex: binding.stepIndex, op: String(step[0]), step: json(step) });
      },
    },
  } as unknown as StudioBridge;
  const selection = createSelectionController();
  const selected = () => {
    const s = selection.get();
    return s.kind === "cue" && s.cueKey ? { cueKey: s.cueKey, stepIndex: s.stepIndex, slot: s.slot } : null;
  };
  const select = (step: number, slot: GizmoSlot = "target") =>
    selection.selectCue(cueIdentityOf(controller.getDocument()!, step, slot)!, step, slot);
  const controller = createStudioAuthoringController(bridge, {
    selected, rebindCue: selection.rebind,
    install, refresh() { controller.sync(); }, release() {}, seek(atS) { state.playTime = atS; controller.sync(); },
  });
  history.recordSavedItem(get()); controller.sync();
  const byId = (id: string) => nodes.find(n => n.id === id);
  const notices = () => nodes.filter(n => n.className === "rsa-authoring-notice");
  return {
    state, bridge: bridge as unknown as {
      draftHistory: { canUndo(): boolean; canRedo(): boolean; undo(): boolean; redo(): boolean; isActive(): boolean };
      renderInspector(): void;
    },
    controller, get, install, byId, notices, inspBody, gizmoCalls, selected, select, selection,
    setBone: (b: string | null) => { selectedBone = b; },
    getInspectorRenders: () => inspectorRenders, getTopBarSyncs: () => topBarSyncs,
  };
}

test("previewCueDocument duplicate drop rebinds opcode+target cue selection and stage gizmo instead of jumping to trailing cue", async () => {
  const base = [["osc", .1, 1], 0, 0];
  const f = await draftFixture([
    ["at", 0], ["hips", ["pos_of", "hips"], { offset: [0, 0, 0] }],
    ["hips", ["pos_of", "hips"], { offset: base }], ["look", ["dir", 0, 0]],
  ]);
  f.setBone(null);
  f.select(2);
  let selectedStep = 2;
  let rebinds = 0;
  const controller = createStudioAuthoringController(f.bridge as unknown as StudioBridge, {
    install: f.install, refresh() { controller.sync(); }, release() {}, seek(atS) { f.state.playTime = atS; controller.sync(); },
    selected: f.selected,
    rebindCue(step, slot, cueKey) { f.selection.rebind(step, slot, cueKey); selectedStep = step; rebinds++; },
  });
  const next = structuredClone(f.get().clip!);
  next.steps[2]![2] = { offset: ["add", base, [.2, 0, 0]] };
  controller.actions.autoKey(true);
  controller.beginEdit();
  controller.previewCueDocument(next, 2);
  assert.equal(rebinds, 0, "rebind callback waits until drag ends");
  controller.endEdit();

  assert.equal(selectedStep, 1, "rebound from stale index 2 (now look) to surviving hips cue at index 1");
  assert.equal(rebinds, 1);
  assert.deepEqual(controller.selected_cue, { atS: 0, opcode: "hips", target: "", slot: "target", stepIndex: 1 });
  assert.equal(f.gizmoCalls.at(-1)?.op, "hips");
  assert.equal(f.gizmoCalls.at(-1)?.stepIndex, 1);
});

test("draft undo/redo refreshes inspector and spatial gizmo, and writable/lock guard runs before stack pop", async () => {
  const f = await draftFixture([
    ["at", 0], ["hips", ["pos_of", "hips"], { offset: [0, 0, 0] }],
    ["ik", "hand_r", ["rel", "hips", .1, 1.0, .2], { dur: .3 }],
    ["at", 1], ["look", ["dir", 0, 0]],
  ]);
  f.setBone(null);
  const ikX = extractNumericLiterals(f.get().clip!).find(c => c.stepIndex === 2 && c.path.join(".") === "steps.2.2.2")!;
  f.select(2);
  f.controller.number(ikX, .55);
  const rendersBeforeUndo = f.getInspectorRenders();
  const gizmosBeforeUndo = f.gizmoCalls.length;
  assert.equal(f.bridge.draftHistory.canUndo(), true);

  // Switching to calibration/sm makes clip non-writable: draft undo/redo report unavailable and never mutate stacks.
  f.state.drawerMode = "calibration";
  assert.equal(f.bridge.draftHistory.canUndo(), false);
  assert.equal(f.bridge.draftHistory.undo(), false);
  f.state.drawerMode = "sm";
  assert.equal(f.bridge.draftHistory.undo(), false);
  f.state.drawerMode = "timeline-v2";
  assert.equal(f.controller.getDraftHistoryState().undoCount, 1);

  // Draft undo & redo refresh Inspector DOM and spatial gizmo with live draft coordinates.
  assert.equal(f.bridge.draftHistory.undo(), true, "draft undo succeeds after returning to timeline-v2");
  assert.ok(f.getInspectorRenders() > rendersBeforeUndo, "draft undo triggers S.renderInspector");
  assert.ok(f.gizmoCalls.length > gizmosBeforeUndo, "draft undo refreshes stage spatial gizmo");
  assert.deepEqual(f.gizmoCalls.at(-1)?.step, ["ik", "hand_r", ["rel", "hips", .1, 1.0, .2], { dur: .3 }]);

  const rendersBeforeRedo = f.getInspectorRenders();
  assert.equal(f.bridge.draftHistory.redo(), true);
  assert.ok(f.getInspectorRenders() > rendersBeforeRedo);
  assert.deepEqual(f.gizmoCalls.at(-1)?.step, ["ik", "hand_r", ["rel", "hips", .55, 1.0, .2], { dur: .3 }]);

  // Locking at t=0 triggers lock guard when readOnly isn't set -> verify readOnly guard preserves redo/undo stacks.
  f.get().readOnly = true;
  assert.equal(f.bridge.draftHistory.undo(), false);
  assert.equal(f.controller.getDraftHistoryState().undoCount, 1, "denied undo leaves stack untouched");
  f.get().readOnly = false;
});

test("SoT selection switches before undo and locked numeric rejection re-renders inspector", async () => {
  const f = await draftFixture([
    ["at", 0], ["hips", ["pos_of", "hips"], { offset: [0, 0, 0] }],
    ["ik", "hand_r", ["pos_of", "hand_r"], { pole: ["rel", "chest", 0, 1, 0], offset: [0, 0, 0] }],
  ]);
  f.setBone(null);

  f.select(1);
  const hipsX = extractNumericLiterals(f.get().clip!).find(c => c.stepIndex === 1 && c.path.at(-1) === 0)!;
  f.controller.number(hipsX, .25);
  assert.equal(f.controller.selected_cue?.opcode, "hips");

  // Selection changes independently of authoring; undo reads the current SoT slot.
  f.select(2, "pole");
  f.gizmoCalls.length = 0;
  assert.equal(f.bridge.draftHistory.undo(), true);
  assert.equal(f.controller.selected_cue?.opcode, "ik");
  assert.equal(f.controller.selected_cue?.slot, "pole");
  assert.equal(f.gizmoCalls.at(-1)?.op, "ik");

  // Locked keyframe rejection in number() calls renderInspector to restore chip DOM text.
  f.controller.actions.lock();
  const beforeReject = f.getInspectorRenders();
  f.controller.number(hipsX, .9);
  assert.ok(f.getInspectorRenders() > beforeReject, "locked rejection refreshes inspector DOM");
});

test("isActive stays true when mutate clears draftHistory mid-beginEdit, range sliders coalesce, and writeCues handles implicit-0 + at-0", async () => {
  const f = await draftFixture([
    ["mark", "intro"], ["at", 0], ["hips", [.1, .2, .3], { dur: .4 }], ["at", 1], ["look", ["dir", 0, 0]],
  ]);
  f.controller.actions.selectBone("head");

  // Range slider pointer drag groups multiple ticks into one draftHistory entry.
  const rotRange = f.byId("studioAuthoring-rotation-0-range")!;
  rotRange.fire("pointerdown");
  rotRange.value = "25"; rotRange.fire("input");
  assert.equal(f.bridge.draftHistory.isActive(), true);
  assert.equal(f.controller.getDraftHistoryState().undoCount, 0);
  rotRange.value = "40"; rotRange.fire("input");
  rotRange.fire("pointerup");
  assert.equal(f.controller.getDraftHistoryState().undoCount, 1);

  // Dragging dur triggers mutate -> clearDraftHistory while editDepth remains > 0.
  const durChip = extractNumericLiterals(f.get().clip!).find(c => c.opcode === "hips" && c.path.at(-1) === "dur")!;
  f.controller.beginEdit();
  f.controller.number(durChip, .6);
  assert.equal(f.bridge.draftHistory.isActive(), true, "isActive reflects editDepth after mutate clears draftHistory");
  f.controller.endEdit();
  assert.equal(f.bridge.draftHistory.isActive(), false);

  // writeCues across implicit-0 mark + explicit [at, 0] replaces the t=0 hips step cleanly without leaving a duplicate.
  f.controller.actions.position(0, .5);
  const draftDoc = f.controller.getDocument()!;
  assert.equal(draftDoc.steps[0]![0], "mark");
  assert.equal(draftDoc.steps.filter(s => s[0] === "hips").length, 1);
  assert.equal((draftDoc.steps[2]![1] as number[])[0], .5);

  // Locking t=0 blocks undoDraft BEFORE popping draftHistory (wait: lock commits draft first; verify readOnly lock check).
  const beforeLockUndo = f.controller.getDraftHistoryState().undoCount;
  assert.equal(beforeLockUndo, 1);
  f.get().readOnly = true;
  assert.equal(f.bridge.draftHistory.undo(), false);
  assert.equal(f.controller.getDraftHistoryState().undoCount, beforeLockUndo, "denied undo leaves stack untouched");
  f.get().readOnly = false;
  assert.equal(f.bridge.draftHistory.undo(), true);
});

test("Key after undo to a null overlay clears draft redo and preserves the keyed pose", async () => {
  const f = await draftFixture();
  const c = f.controller;
  c.actions.autoKey(false);
  f.state.playTime = .5;
  c.sync();
  c.beginEdit();
  c.actions.rotation(0, 45);
  c.endEdit();
  assert.equal(c.getDraftPoseState().dirty, true);
  assert.equal(c.undoDraft(), true);
  assert.equal(c.getDraftPoseState().dirty, false);
  assert.equal(c.canUndoDraft(), false);
  assert.equal(c.canRedoDraft(), true);
  assert.deepEqual(c.getDocument(), f.get().clip, "undo restores the persisted baseline");

  c.key();
  assert.equal(c.canRedoDraft(), false);
  assert.equal(c.canUndoDraft(), false);
  assert.equal(c.getDraftPoseState().dirty, false);
  assert.equal(f.get().dirty, true, "the new key remains an unsaved AST change");
  const keyed = structuredClone(f.get().clip!);
  const atIndex = keyed.steps.findIndex(step => step[0] === "at" && step[1] === .5);
  assert.ok(atIndex >= 0);
  assert.deepEqual(keyed.steps[atIndex + 1], ["bone", "head", 15, 20, 30, { dur: 0 }]);
  assert.equal(c.redoDraft(), false);
  c.sync();
  assert.deepEqual(json(c.getDocument()), json(keyed));
  assert.deepEqual(json(f.get().clip), json(keyed));
});

test("numeric edits preserve every ignored opcode step, unknown header and unknown option", async () => {
  const f = await draftFixture([
    ["at", 0], ["future_zero"], ["future_move", 1, { dur: 500 }],
    ["future_move", 2, { future_option: true }],
    ["hips", [0, 0, 0], { future_option: { retained: true } }],
  ]);
  const raw = { ...f.get().clip!, future_header: { retained: true } };
  f.install(f.get(), raw);
  f.controller.sync();
  f.controller.actions.autoKey(true);
  const chip = extractNumericLiterals(f.get().clip!).find(c => c.stepIndex === 2 && c.path.at(-1) === 1)!;
  f.controller.number(chip, 3);
  const next = f.controller.getDocument()!;
  assert.equal(next.steps.length, 5);
  assert.deepEqual(json(next.steps[1]), ["future_zero"]);
  assert.deepEqual(json(next.steps[2]), ["future_move", 3, { dur: 500 }]);
  assert.deepEqual(json(next.steps[3]), ["future_move", 2, { future_option: true }]);
  assert.deepEqual(json(next.steps[4]), ["hips", [0, 0, 0], { future_option: { retained: true } }]);
  assert.deepEqual(json(Reflect.get(next, "future_header")), { retained: true });
  assert.equal(f.get().v2Asset!.duration, 4);
});

test("known reflex edits preserve ignored same-channel states", async () => {
  const f = await draftFixture([
    ["at", 0], ["reflex", "blink", "future"],
    ["reflex", "blink", "on", { w: 0.5 }],
  ]);
  f.controller.actions.autoKey(true);
  const next = structuredClone(f.get().clip!);
  next.steps[2]![3] = { w: 0.75 };
  assert.equal(f.controller.previewCueDocument(next, 2), true);
  assert.deepEqual(json(f.controller.getDocument()!.steps), [
    ["at", 0], ["reflex", "blink", "future"], ["reflex", "blink", "on", { w: 0.75 }],
  ]);
});
