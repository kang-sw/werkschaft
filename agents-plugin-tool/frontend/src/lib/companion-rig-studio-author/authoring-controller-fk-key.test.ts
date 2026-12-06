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
  const controller = createStudioAuthoringController(bridge, {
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
    controller, get, install, byId, notices, inspBody, gizmoCalls,
    setBone: (b: string | null) => { selectedBone = b; },
    stage: bridge.stage!, setPose: (pose: HumanoidPose) => { stagePose = pose; },
    getInspectorRenders: () => inspectorRenders, getTopBarSyncs: () => topBarSyncs,
  };
}

const finger = "leftIndexProximal";
function authored(doc: ClipV2Document): Record<string, unknown> {
  return Object.assign({}, ...doc.steps.map(step => step[0] === "pose" ? step[1]
    : step[0] === "bone" ? { [String(step[1])]: step.slice(2, 5) } : {}));
}
test("dirty and clean FK Key write only the selected finger, and no selection is a no-op", async () => {
  const f = await draftFixture([["at", 0], ["mark", "start"]]);
  f.setPose(Object.fromEntries(Array.from({ length: 54 }, (_, i) => [`bone${i}`, [1, 2, 3]])) as HumanoidPose);
  f.setBone(finger);
  f.controller.actions.rotation(0, 45);
  assert.equal(f.controller.getDraftPoseState().dirty, true);
  f.controller.actions.key();
  assert.deepEqual(Object.keys(authored(f.get().clip!)), [finger]);
  f.state.playTime = 1; f.controller.sync();
  f.controller.actions.key();
  assert.deepEqual(Object.keys(authored(f.get().clip!)), [finger]);
  assert.equal(f.get().clip!.steps.filter(s => s[0] === "bone").length, 2);
  f.setBone(null); const before = JSON.stringify(f.get().clip);
  f.controller.actions.key(); assert.equal(JSON.stringify(f.get().clip), before);
});

test("FK merges preserve untouched breathing ASTs and never bake IK arm bones", async () => {
  const breathing = { spine: [["osc", 2, 1], 0, 0], chest: [0, ["osc", 3, .5], 0] };
  const f = await draftFixture([["at", 0], ["pose", breathing, { dur: 0 }],
    ["ik", "hand_r", ["rel", "hips", .1, 1, .2], { dur: .3 }]]);
  f.setBone(finger);
  for (const angle of [25, 45]) {
    f.controller.actions.rotation(0, angle); f.controller.actions.key();
    const pose = authored(f.get().clip!);
    assert.deepEqual(pose.spine, breathing.spine); assert.deepEqual(pose.chest, breathing.chest);
    assert.deepEqual(Object.keys(pose).sort(), ["spine", "chest", finger].sort());
    assert.equal(f.get().clip!.steps.filter(s => s[0] === "ik").length, 1);
  }
});

test("multi-bone actions retain exact changed keys across draft undo/redo and Auto-Key", async () => {
  for (const action of ["reset", "mirror", "paste"] as const) {
    const f = await draftFixture([["at", 0], ["mark", "start"]]);
    f.setBone(null);
    if (action === "paste") {
      f.setPose({ head: [9, 0, 0], leftHand: [8, 0, 0], spine: [0, 0, 0] });
      f.controller.poseAction("copy");
      assert.equal(f.controller.getDraftPoseState().dirty, false);
    }
    f.setPose({ head: [1, 0, 0], leftHand: [2, 0, 0], rightHand: [3, 0, 0], spine: [0, 0, 0] });
    f.controller.poseAction(action);
    const expected = authored(f.controller.getDocument()!);
    assert.ok(Object.keys(expected).length >= 2);
    assert.equal(Object.hasOwn(expected, "spine"), false);
    assert.equal(f.controller.undoDraft(), true);
    assert.equal(f.controller.getDraftPoseState().dirty, false);
    assert.equal(f.controller.redoDraft(), true);
    f.controller.actions.key();
    assert.deepEqual(authored(f.get().clip!), expected);
    assert.equal(f.controller.canRedoDraft(), false);
    f.state.playTime = 1; f.controller.sync();
    f.controller.actions.autoKey(true); f.controller.poseAction(action);
    assert.equal(f.controller.getDraftPoseState().dirty, false);
    assert.ok(f.get().clip!.steps.some(s => s[0] === "at" && s[1] === 1));
  }
});

test("S42-F1: edit -> undo-to-null -> selected-bone Key clears stale draft redo", async () => {
  const f = await draftFixture(); f.setBone(finger);
  f.controller.actions.rotation(0, 45);
  assert.equal(f.controller.undoDraft(), true);
  assert.equal(f.controller.canRedoDraft(), true);
  f.controller.actions.key();
  const keyed = JSON.stringify(f.get().clip);
  assert.equal(f.controller.canRedoDraft(), false);
  assert.equal(f.controller.redoDraft(), false);
  assert.equal(JSON.stringify(f.get().clip), keyed);
});

test("empty nonzero timestamp anchors clean Key, dirty FK, pose actions and hips edits", async () => {
  for (const action of ["key", "rotation", "reset", "hips"] as const) {
    const f = await draftFixture([["at", 0], ["mark", "start"], ["at", 1], ["at", 2], ["mark", "end"]]);
    f.state.playTime = 1; f.controller.sync(); f.setBone("head");
    if (action === "key") f.controller.actions.key();
    else {
      if (action === "rotation") f.controller.actions.rotation(0, 45);
      if (action === "reset") f.controller.poseAction("reset");
      if (action === "hips") { f.setBone("hips"); f.controller.actions.position(0, .25); }
      f.controller.actions.key();
    }
    const frames = (await import("./timeline-ops.ts")).readKeyframes(f.get().clip!);
    assert.deepEqual(json(frames.find(f => f.atS === 0)!.steps), [["mark", "start"]]);
    const target = frames.find(f => f.atS === 1)!.steps;
    assert.equal(target.length, 1, action);
    assert.equal(target[0]![0], action === "hips" ? "hips" : "bone");
    assert.deepEqual(json(frames.find(f => f.atS === 2)!.steps), [["mark", "end"]]);
  }
});

test("instant FK keeps its own timing while untouched pose ASTs and options survive", async () => {
  const { sampleTrack } = await import("../companion-clip-v2/track.ts");
  for (const action of ["key", "rotation"] as const) {
    const breathing = [["osc", 2, 1], 0, 0];
    const original = ["pose", { spine: breathing, [finger]: [5, 0, 0] }, { dur: 1, ease: "ease_in" }];
    const f = await draftFixture([["at", 0], ["bone", finger, 0, 0, 0, { dur: 0 }], ["at", 1], original]);
    f.state.playTime = 1; f.controller.sync(); f.setBone(finger);
    if (action === "rotation") f.controller.actions.rotation(0, 45);
    f.controller.actions.key();
    const expected = action === "key" ? [15, 20, 30] : [45, 0, 0];
    assert.deepEqual(json(f.get().clip!.steps.find(s => s[0] === "pose")),
      ["pose", { spine: breathing }, { dur: 1, ease: "ease_in" }]);
    const playback = engine.createPlayback(f.get().v2Asset!.program);
    const frame = playback.eval(1, { anchor: () => undefined }, { scrub: true });
    const channels = frame.sources.flatMap(source => source.tracks.map(track => sampleTrack(track, {})));
    const channel = channels.find(c => c?.kind === "bone" && c.name === finger);
    assert.ok(channel?.kind === "bone");
    assert.deepEqual(channel.rotation, engine.eulerXYZ(expected as [number, number, number]));
  }
});
