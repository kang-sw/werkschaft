import { createSelectionController } from "./selection-controller.ts";
import { cueIdentityOf } from "./gizmo.ts";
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
import { insertKeyframe, readKeyframes } from "./timeline-ops.ts";

class PanelNode {
  children: PanelNode[] = [];
  id = ""; className = ""; textContent = ""; hidden = false; disabled = false;
  value = ""; checked = false; type = ""; min = ""; max = ""; step = "";
  dataset: Record<string, string> = {};
  listeners = new Map<string, () => void>();
  classes = new Set<string>();
  classList = { toggle: (name: string, on?: boolean) => {
    const next = on ?? !this.classes.has(name);
    if (next) this.classes.add(name); else this.classes.delete(name);
    return next;
  } };
  append(...nodes: PanelNode[]) { this.children.push(...nodes); }
  prepend(...nodes: PanelNode[]) { this.children.unshift(...nodes); }
  querySelector() { return null; }
  addEventListener(event: string, fn: () => void) { this.listeners.set(event, fn); }
  removeEventListener(event: string) { this.listeners.delete(event); }
  setAttribute() {}
  remove() {}
}

type History = StudioBridge["history"] & {
  undo(): unknown; redo(): unknown; getDebugState(): { undoCount: number; redoCount: number; txActive: boolean };
};
const json = (value: unknown) => JSON.parse(JSON.stringify(value)) as unknown;

async function controllerFixture(editTarget: "source" | "playhead" = "source") {
  const nodes: PanelNode[] = [];
  const roots = new Map(["studioInspectorPane", "studioDrawer", "studioInspectorProperties", "btnAddKey", "btnLockKey"].map(id => {
    const node = new PanelNode(); node.id = id; nodes.push(node); return [id, node] as const;
  }));
  const doc = { getElementById: (id: string) => roots.get(id) ?? null, activeElement: null,
    createElement() { const node = new PanelNode(); nodes.push(node); return node; },
    createElementNS() { const node = new PanelNode(); nodes.push(node); return node; } };
  const stored = new Map<string, string>();
  Object.assign(globalThis, { document: doc, window: {}, sessionStorage: {
    getItem: (key: string) => stored.get(key) ?? null, setItem: (key: string, value: string) => stored.set(key, value),
  } });
  const raw = JSON.stringify({ schema: "ws-companion-clip/v2", key: "wave", dur: 4, loop: [.75, 2.75],
    steps: [["at", 0], ["pose", { head: [10, 20, 30], leftHand: [1, 2, 3] }, { dur: 0 }],
      ["at", 1], ["bone", "head", 40, 50, 60, { dur: 0 }], ["at", 3], ["expr", "happy", .5]] });
  const closure = await engine.loadClipClosure("wave", async () => raw);
  const first: StudioAsset = { engine, document: engine.validateClipV2(raw).document,
    program: engine.compileClosure(closure), duration: 4, loop: [750, 2750] };
  const state: StudioBridge["state"] = {
    packInfo: { id: "pack", renderer: "vrm", origin: { kind: "local" } }, manifest: {}, rev: "r0", items: new Map(),
    selectedKey: "wave", selectedKfIdx: 0, drawerMode: "timeline-v2", playTime: 0, v2Total: 0,
    playing: false, saving: false, calibrationDirty: false, boot: {},
  };
  state.items.set("wave", { key: "wave", kind: "clip-v2", clip: first.document, v2Asset: first, saved: true });
  const host = {} as { rigStudioHistory: { createHistoryManager(options: unknown): History } };
  runInNewContext(readFileSync(new URL("../../../../internal/wsdashboard/assets/dashboard-companion-rig-studio-history.js", import.meta.url), "utf8"),
    { window: { WsCompanion: host }, setTimeout, clearTimeout });
  const history = host.rigStudioHistory.createHistoryManager({
    getItems: () => state.items, getCalibration: () => ({}), getSelection: () => ({ selectedKey: state.selectedKey, selectedKfIdx: state.selectedKfIdx }),
  });
  let stagePose: HumanoidPose = { head: [10, 20, 30], leftHand: [1, 2, 3] };
  let selectedBone: string | null = "head";
  let boneRotation: readonly [number, number, number] = [10, 20, 30];
  let installs = 0, releases = 0, previews = 0;
  const seeks: number[] = [];
  const get = () => state.items.get(state.selectedKey)!;
  const install = (item: StudioItem, next: ClipV2Document) => {
    item.v2Asset = recompileStudioAsset(item.v2Asset ?? first, next); item.clip = item.v2Asset.document;
    history.syncItemDirty(item); installs++;
  };
  const bridge = {
    state, history, getSelectedItem: get, evaluateCurrentPose() { previews++; },
    isPackAuthorable: (pack: StudioBridge["state"]["packInfo"]) => ({ ok: pack?.origin?.kind === "local" }),
    stage: {
      getHumanoidPose: () => stagePose,
      getSelectedAuthorBone: () => selectedBone,
      selectAuthorBone(name: string | null) { selectedBone = name; return true; },
      setAuthorBoneEditable() {},
      getAuthorBoneEdit: () => selectedBone ? { bone: selectedBone, rotation: boneRotation } : undefined,
    },
  } as unknown as StudioBridge;
  const selection = createSelectionController();
  const gizmos: unknown[] = [];
  bridge.stage!.setAuthorGizmo = (...args) => { gizmos.push(args); };
  const controller = createStudioAuthoringController(bridge, {
    selected: () => { const s = selection.get(); return s.kind === "cue" && s.cueKey ? { cueKey: s.cueKey, stepIndex: s.stepIndex, slot: s.slot } : null; },
    rebindCue: (step, slot, key) => selection.rebind(step, slot, key),
    editTarget: () => editTarget, install, refresh() { controller.sync(); }, release() { releases++; },
    seek(atS) { seeks.push(atS); state.playTime = atS; controller.sync(); },
  });
  history.recordSavedItem(get()); controller.sync();
  const notices = () => nodes.filter(node => node.className === "rsa-authoring-notice");
  function expectNotice(text: string) {
    assert.ok(notices().every(root => !root.hidden && root.children[0]!.textContent === text));
  }
  function clearNotices() { for (const root of notices()) root.children[0]!.textContent = ""; }
  function restoreButton() {
    const button = notices()[0]!.children[1]!;
    assert.equal(button.hidden, false, "drift feedback exposes one-click restore");
    button.listeners.get("click")!();
  }
  function undo() {
    const result = history.undo();
    const current = get();
    if (current.clip) { current.v2Asset = recompileStudioAsset(current.v2Asset ?? first, current.clip); current.clip = current.v2Asset.document; }
    controller.sync(); return result;
  }
  function redo() {
    const result = history.redo();
    const current = get();
    if (current.clip) { current.v2Asset = recompileStudioAsset(current.v2Asset ?? first, current.clip); current.clip = current.v2Asset.document; }
    controller.sync(); return result;
  }
  return { selection, gizmos, controller, actions: controller.actions, bridge, state, history, get, install, undo, redo,
    expectNotice, clearNotices, restoreButton, seeks, nodes,
    counters: () => ({ installs, releases, previews }),
    boneRotation(value: readonly [number, number, number]) { boneRotation = value; },
    pose(value: HumanoidPose) { stagePose = value; } };
}

for (const time of [.0009, .5009, 1.2349, 2.3459]) {
  for (const auto of [false, true]) {
    test(`fractional playhead ${time}, auto-key ${auto} keeps authored cue active`, async () => {
      const f = await controllerFixture();
      f.state.playTime = f.state.v2Total = time;
      f.controller.sync();
      f.actions.autoKey(auto);
      f.actions.rotation(0, 75);
      const preview = f.controller.getPreviewAsset(f.get()) ?? f.get().v2Asset!;
      const authored = readKeyframes(preview.document).find(frame => frame.steps.some(step => (step[0] === "bone" && step[2] === 75) || (step[0] === "pose" && (step[1] as HumanoidPose).head?.[0] === 75)));
      assert.ok(authored);
      assert.ok(authored.atS <= f.state.playTime);
      const sample = engine.createPlayback(preview.program).eval(time, { anchor: () => undefined }, { scrub: true });
      assert.ok(sample.sources.some(source => source.tracks.some(track => track.cue.tick === authored.atS * 1000)),
        "the authored cue participates in the current engine sample");
      if (!auto) {
        assert.equal(f.controller.getDraftPoseState().draft_at_s, authored.atS);
        f.controller.sync();
        assert.equal(f.controller.getDraftPoseState().dirty, true);
        f.controller.key();
      }
      assert.ok(readKeyframes(f.get().clip!).some(frame => frame.atS === authored.atS));
      assert.equal(f.state.playTime, time);
    });
  }
}

for (const cleared of [true, false]) {
  test(`numeric edits preserve ${cleared ? "explicit-none after Escape" : "another selected cue"}`, async () => {
    const f = await controllerFixture();
    f.actions.selectBone(null);
    const doc: ClipV2Document = { schema: "ws-companion-clip/v2", key: "wave", dur: 4,
      steps: [["at", 0], ["ik", "hand_l", ["rel", "shoulder_l", 0, 1, 0], { dur: 0 }], ["ik", "hand_r", ["rel", "shoulder_r", 0, 1, 0], { dur: 0 }]] };
    f.install(f.get(), doc); f.controller.sync();
    f.selection.selectCue(cueIdentityOf(doc, cleared ? 1 : 2)!, cleared ? 1 : 2);
    if (cleared) { f.selection.clear(true); f.bridge.stage!.setAuthorGizmo(null); }
    const before = f.selection.get(), count = f.gizmos.length;
    const chip = extractNumericLiterals(doc).find(chip => chip.stepIndex === 1 && chip.path.join("/") === "steps/1/2/2")!;
    assert.ok(chip);
    f.controller.beginEdit();
    f.controller.number(chip, .25);
    f.controller.endEdit();
    assert.equal(f.gizmos.length, count, "unselected numeric edit never attaches or replaces handles");
    assert.deepEqual(f.selection.get(), before, "selection and explicitNone remain authoritative");
    assert.equal(f.controller.getDraftPoseState().dirty, true);
  });
}
