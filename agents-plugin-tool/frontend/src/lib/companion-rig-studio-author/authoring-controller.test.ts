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
  const controller = createStudioAuthoringController(bridge, {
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
  return { controller, actions: controller.actions, bridge, state, history, get, install, undo, redo,
    expectNotice, clearNotices, restoreButton, seeks, nodes,
    counters: () => ({ installs, releases, previews }),
    boneRotation(value: readonly [number, number, number]) { boneRotation = value; },
    pose(value: HumanoidPose) { stagePose = value; } };
}

test("controller defaults Auto-Key OFF: rotation changes only compiled draft preview until Key adds one classic history entry", async () => {
  const f = await controllerFixture(), before = JSON.stringify(f.get().clip);
  assert.equal(f.controller.getDraftPoseState().auto_key, false);
  f.actions.rotation(0, 75);
  assert.equal(JSON.stringify(f.get().clip), before);
  assert.equal(f.get().dirty, false);
  assert.deepEqual(f.counters(), { installs: 0, releases: 0, previews: 1 });
  assert.equal(f.history.getDebugState().undoCount, 0);
  assert.equal(f.controller.getDraftPoseState().dirty, true);
  assert.equal(f.controller.getDraftPoseState().draft_at_s, 0);
  const preview = f.controller.getPreviewAsset(f.get())!;
  assert.ok(preview.program);
  engine.validateClipV2(JSON.stringify(preview.document));
  f.actions.key();
  const committed = JSON.stringify(f.get().clip);
  assert.notEqual(committed, before);
  assert.equal(f.controller.getDraftPoseState().dirty, false);
  assert.equal(f.controller.getPreviewAsset(f.get()), undefined);
  assert.equal(f.history.getDebugState().undoCount, 1);
  assert.equal(f.counters().installs, 1); assert.equal(f.counters().releases, 1);
  assert.ok(f.undo()); assert.equal(JSON.stringify(f.get().clip), before);
  assert.equal(f.history.getDebugState().undoCount, 0);
  assert.equal(f.history.getDebugState().redoCount, 1);
  f.history.redo(); assert.equal(JSON.stringify(f.get().clip), committed);
});

test("Auto-Key bone gesture coalesces multiple pointer updates into the caller's single classic transaction", async () => {
  const f = await controllerFixture(), before = JSON.stringify(f.get().clip);
  f.actions.autoKey(true);
  f.history.beginTx({ kind: "item", key: "wave" }); f.controller.beginEdit();
  assert.equal(f.controller.boneDrag(true), true);
  for (const angle of [40, 65, 90]) {
    f.boneRotation([angle, 20, 30]); assert.equal(f.controller.boneMove(), true);
    assert.equal(JSON.stringify(f.get().clip), before);
  }
  f.controller.endEdit(); f.controller.boneDrag(false); f.history.commitTx();
  assert.equal(f.history.getDebugState().undoCount, 1);
  assert.equal(f.counters().installs, 1);
  assert.equal(f.controller.getDraftPoseState().dirty, false);
  assert.equal(f.controller.getDraftPoseState().auto_key, true);
  const head = readKeyframes(f.get().clip!).find(frame => frame.atS === 0)!.steps.find(step => step[0] === "pose");
  assert.equal((head?.[1] as HumanoidPose).head?.[0], 90);
  f.undo(); assert.equal(JSON.stringify(f.get().clip), before);
});

test("locked key blocks rotation, reset, paste, easing, deletion and retiming with inline feedback and no history/save", async () => {
  const f = await controllerFixture();
  f.pose({ head: [75, 0, 0], leftHand: [1, 2, 3] }); f.controller.poseAction("copy");
  f.pose({ head: [10, 20, 30], leftHand: [1, 2, 3] }); f.actions.lock();
  assert.equal(f.actions.state().locked, true);
  const original = JSON.stringify(f.get().clip), keyId = f.controller.selected_key_id;
  const mutations = [
    () => f.actions.rotation(0, 75), () => f.controller.poseAction("reset"), () => f.controller.poseAction("paste"),
    () => f.actions.easing("spring"), () => f.actions.delete(), () => f.actions.retime(.5),
  ];
  for (const mutate of mutations) {
    f.clearNotices(); mutate();
    f.expectNotice(AUTHORING_TEXT.locked_notice);
    assert.equal(JSON.stringify(f.get().clip), original);
    assert.equal(f.controller.selected_key_id, keyId);
    assert.equal(f.controller.getDraftPoseState().dirty, false);
    assert.equal(f.history.getDebugState().undoCount, 0);
    assert.equal(f.counters().installs, 0); assert.equal(f.counters().releases, 0);
    assert.deepEqual(f.seeks, []);
  }
});

test("locking a dirty draft first commits one classic history entry then snapshots persisted bytes", async () => {
  const f = await controllerFixture(), before = JSON.stringify(f.get().clip);
  f.actions.rotation(1, 80);
  assert.equal(f.history.getDebugState().undoCount, 0);
  f.actions.lock();
  assert.equal(f.controller.getDraftPoseState().dirty, false);
  assert.equal(f.get().dirty, true);
  assert.equal(f.actions.state().locked, true);
  assert.equal(f.history.getDebugState().undoCount, 1);
  assert.equal(f.counters().installs, 1);
  const summary = f.controller.getLockedKeyframesSummary();
  assert.deepEqual(summary, [{ key_id: f.controller.selected_key_id, at_s: 0 }]);
  f.controller.external("wave");
  assert.equal(f.nodes.filter(node => node.className === "rsa-authoring-notice").every(node => node.hidden), true,
    "locking captured committed bytes, so an unchanged reload shows no drift");
  assert.notEqual(JSON.stringify(f.get().clip), before);
});

test("external reload discards a dirty preview with notice and preserves newly installed remote bytes", async () => {
  const f = await controllerFixture();
  f.actions.rotation(0, 75);
  const remote = insertKeyframe(f.get().clip!, 2, [["expr", "surprised", .8]]);
  f.install(f.get(), remote); const remoteBytes = JSON.stringify(f.get().clip);
  f.controller.external("wave");
  f.expectNotice(AUTHORING_TEXT.draft_discarded);
  assert.equal(f.controller.getDraftPoseState().dirty, false);
  assert.equal(f.controller.getPreviewAsset(f.get()), undefined);
  assert.equal(JSON.stringify(f.get().clip), remoteBytes);
  assert.equal(f.history.getDebugState().undoCount, 0);
});

test("external locked drift offers one-click history-backed restoration while preserving unrelated AI edits", async () => {
  const f = await controllerFixture(), baseline = f.get().clip!;
  f.actions.lock();
  const id = f.controller.selected_key_id;
  let remote = insertKeyframe(baseline, 0, [["bone", "head", 99, 0, 0]]);
  remote = insertKeyframe(remote, 2, [["expr", "surprised", .8]]);
  f.install(f.get(), remote);
  const remoteBytes = JSON.stringify(f.get().clip);
  f.controller.external("wave");
  f.expectNotice(AUTHORING_TEXT.lock_drift);
  assert.equal(f.controller.selected_key_id, id);
  f.restoreButton();
  assert.deepEqual(json(readKeyframes(f.get().clip!).find(frame => frame.atS === 0)),
    json(readKeyframes(baseline).find(frame => frame.atS === 0)));
  assert.deepEqual(json(readKeyframes(f.get().clip!).find(frame => frame.atS === 2)),
    json(readKeyframes(remote).find(frame => frame.atS === 2)));
  assert.deepEqual(f.get().clip!.loop, [.75, 2.75]);
  assert.equal(f.history.getDebugState().undoCount, 1);
  f.undo(); assert.equal(JSON.stringify(f.get().clip), remoteBytes);
});

test("scrub, playback and clip selection clear uncommitted controller drafts without adding history", async () => {
  for (const boundary of ["scrub", "playback", "selection"] as const) {
    const f = await controllerFixture(), original = JSON.stringify(f.get().clip);
    f.actions.rotation(0, 75);
    if (boundary === "scrub") f.state.playTime = .25;
    else if (boundary === "playback") f.state.playing = true;
    else {
      f.state.items.set("other", { ...f.get(), key: "other", clip: { ...f.get().clip!, key: "other" } });
      f.state.selectedKey = "other";
    }
    f.controller.sync();
    assert.equal(f.controller.getDraftPoseState().dirty, false, boundary);
    assert.equal(JSON.stringify(f.state.items.get("wave")!.clip), original, boundary);
    assert.equal(f.history.getDebugState().undoCount, 0, boundary);
  }
});

test("local retime retains stable key ID, preserves partial loop and reconciles sidecar across classic undo/redo", async () => {
  const f = await controllerFixture();
  f.state.playTime = 0; f.controller.sync();
  const zeroId = f.controller.selected_key_id;
  f.state.playTime = 1; f.controller.sync();
  const id = f.controller.selected_key_id;
  assert.notEqual(id, zeroId);
  f.actions.retime(1.5);
  assert.equal(f.state.playTime, 1.5);
  assert.equal(f.controller.selected_key_id, id);
  assert.deepEqual(f.get().clip!.loop, [.75, 2.75]);
  assert.equal(f.history.getDebugState().undoCount, 1);

  // Undo retime: sidecar reconciles back to 1s with the same stable ID so edits target 1s, not 0s.
  f.undo();
  assert.equal(readKeyframes(f.get().clip!).some(frame => frame.atS === 1), true);
  assert.deepEqual(f.get().clip!.loop, [.75, 2.75]);
  f.state.playTime = 1; f.controller.sync();
  assert.equal(f.controller.selected_key_id, id, "undo must reconcile keyframe sidecar back to 1s with stable ID");
  f.actions.easing("ease_out_back");
  const afterEase = readKeyframes(f.get().clip!);
  const zeroAfterEase = afterEase.find(frame => frame.atS === 0)!;
  const oneAfterEase = afterEase.find(frame => frame.atS === 1)!;
  assert.equal((oneAfterEase.steps[0]!.at(-1) as { ease?: string }).ease, "ease_out_back");
  assert.equal((zeroAfterEase.steps[0]!.at(-1) as { ease?: string }).ease, undefined, "0s key must not be modified");

  // Undo easing, redo retime back to 1.5s, and verify delete removes 1.5s rather than 0s.
  f.undo();
  f.redo();
  f.state.playTime = 1.5; f.controller.sync();
  assert.equal(f.controller.selected_key_id, id, "redo must reconcile keyframe sidecar back to 1.5s with stable ID");
  f.actions.delete();
  const afterDelete = readKeyframes(f.get().clip!).map(frame => frame.atS);
  assert.deepEqual(afterDelete, [0, 3], "delete after redo must remove 1.5s and preserve 0s");
});

test("read-only std preview items with namespaced key do not throw in controller sync", async () => {
  const f = await controllerFixture();
  const base = f.get();
  f.state.items.set("std:motion/wave", {
    ...base, key: "std:motion/wave", stdRef: "std:motion/wave", readOnly: true,
    clip: { ...base.clip!, key: "wave" },
  });
  f.state.selectedKey = "std:motion/wave";
  assert.doesNotThrow(() => f.controller.sync());
  assert.doesNotThrow(() => f.controller.sync());
  assert.equal(f.controller.selected_key_id, null);
  assert.deepEqual(f.controller.getLockedKeyframesSummary(), []);
});

test("rejected retime into an occupied timestamp preserves selection, dirty draft, history and playhead", async () => {
  const f = await controllerFixture();
  f.actions.rotation(0, 75);
  const before = JSON.stringify(f.get().clip), id = f.controller.selected_key_id;
  f.actions.retime(1);
  f.expectNotice(AUTHORING_TEXT.invalid_operation);
  assert.equal(f.state.playTime, 0);
  assert.equal(f.controller.selected_key_id, id);
  assert.equal(f.controller.getDraftPoseState().dirty, true);
  assert.equal(JSON.stringify(f.get().clip), before);
  assert.equal(f.history.getDebugState().undoCount, 0);
  assert.deepEqual(f.seeks, []);
});

test("workspace remembers an OFF partial loop through a Key mutation and classic undo before re-enabling", async () => {
  const { fixture } = await import("./workspace-fixture.test.ts");
  const f = await fixture();
  const original = f.get();
  const partial: ClipV2Document = { ...original.clip!, loop: [.5, 1.5] };
  original.v2Asset = recompileStudioAsset(original.v2Asset!, partial);
  original.clip = original.v2Asset.document;
  f.S.stage!.getSelectedAuthorBone = () => "head";
  f.S.stage!.getAuthorBoneEdit = () => ({ bone: "head", rotation: [10, 20, 30] });
  f.workspace.toggleLoop!();
  assert.equal(f.get().clip!.loop, false);
  f.workspace.commitDraftPose!();
  assert.equal(f.get().clip!.loop, false, "Key preserves the current OFF loop state");
  assert.equal(readKeyframes(f.get().clip!).some(frame => frame.atS === .4), true);
  assert.equal(f.history.getDebugState().undoCount, 2, "toggle OFF and Key share the classic stack");
  f.history.undo(); f.workspace.restore();
  assert.equal(f.get().clip!.loop, false);
  assert.equal(readKeyframes(f.get().clip!).some(frame => frame.atS === .4), false);
  f.workspace.toggleLoop!();
  assert.deepEqual(f.get().clip!.loop, [.5, 1.5], "timeline edits and undo retain the remembered partial range");
});

test("legacy v1 keyframes remain read-only across controller sync, panel state and context getters", async () => {
  const f = await controllerFixture();
  const legacy = {
    schema: "ws-companion-clip/v1", key: "legacy", duration_s: 1.5, loop: false, easing: "linear",
    keyframes: [{ t: 0 }, { t: 1.5, head: { yaw_deg: 10 } }],
  };
  // The classic bridge carries legacy JSON at runtime despite its v2-only clip type.
  f.state.items.set("legacy", {
    key: "legacy", kind: "clip", saved: true, v2Asset: null,
    clip: legacy as unknown as ClipV2Document,
  });
  f.state.selectedKey = "legacy"; f.state.drawerMode = "timeline-v1";
  assert.equal(Object.hasOwn(legacy, "steps"), false, "use real v1 data rather than a v2-shaped placeholder");
  assert.doesNotThrow(() => f.controller.sync());
  const state = f.actions.state();
  assert.equal(state.readOnly, true);
  assert.equal(state.selectedKeyId, null);
  assert.equal(state.locked, false);
  assert.equal(f.controller.selected_prop, null);
  assert.equal(f.controller.getDocument(), null);
  assert.deepEqual(f.controller.getLockedKeyframesSummary(), []);
  for (const id of ["studioAuthoringInspector", "btnAddKey", "btnLockKey"]) {
    const root = f.nodes.find(node => node.id === id);
    assert.ok(root?.hidden, id + " must hide editable v2 controls for legacy playback");
  }
  const before = JSON.stringify(legacy);
  f.actions.rotation(0, 90); f.actions.key(); f.actions.lock();
  assert.equal(JSON.stringify(f.get().clip), before);
  assert.equal(f.counters().installs, 0);
  assert.equal(f.counters().releases, 0);
  assert.equal(f.history.getDebugState().undoCount, 0);
});

test("repeated hips bone-drag updates replace spatial cues and commit exactly one hips cue and one bone cue", async () => {
  const f = await controllerFixture();
  f.pose({ hips: [1, 2, 3], head: [10, 20, 30] });
  f.actions.selectBone("hips"); f.actions.autoKey(true);
  let rotation: [number, number, number] = [1, 2, 3];
  let position: [number, number, number] = [.1, .2, .3];
  f.bridge.stage!.getAuthorBoneEdit = () => ({ bone: "hips", rotation, position });
  f.bridge.stage!.getAuthorHipsPosition = () => position;
  const before = JSON.stringify(f.get().clip);
  f.history.beginTx({ kind: "item", key: "wave" }); f.controller.beginEdit();
  assert.equal(f.controller.boneDrag(true), true);
  for (let update = 1; update <= 3; update++) {
    rotation = [update * 10, 20, 30]; position = [update / 10, .2, .3];
    assert.equal(f.controller.boneMove(), true);
    const steps = readKeyframes(f.controller.getDocument()!).find(frame => frame.atS === 0)!.steps;
    assert.equal(steps.filter(step => step[0] === "hips").length, 1);
    assert.equal(steps.filter(step => step[0] === "pose" && (step[1] as HumanoidPose).hips).length, 1);
    engine.validateClipV2(JSON.stringify(f.controller.getDocument()));
    assert.equal(JSON.stringify(f.get().clip), before, "pointer previews leave committed bytes intact");
  }
  f.controller.endEdit(); f.controller.boneDrag(false); f.history.commitTx();
  const steps = readKeyframes(f.get().clip!).find(frame => frame.atS === 0)!.steps;
  assert.equal(steps.filter(step => step[0] === "hips").length, 1);
  assert.equal(steps.filter(step => step[0] === "pose").length, 1);
  assert.deepEqual(json(steps.find(step => step[0] === "hips")), ["hips", [.3, .2, .3], { dur: 0 }]);
  assert.deepEqual(json((steps.find(step => step[0] === "pose")![1] as HumanoidPose).hips), [30, 20, 30]);
  engine.validateClipV2(JSON.stringify(f.get().clip));
  assert.equal(f.history.getDebugState().undoCount, 1);
  assert.equal(f.counters().installs, 1);
  assert.deepEqual(f.get().clip!.loop, [.75, 2.75]);
  f.undo(); assert.equal(JSON.stringify(f.get().clip), before);
});

test("pose copy/paste, mirror and selected/full reset preserve normalized hips values with one history entry per Auto-Key action", async () => {
  const f = await controllerFixture();
  const copiedPose: HumanoidPose = {
    hips: [5, 6, 7], head: [10, 20, 30], leftHand: [1, 2, 3], rightHand: [4, 5, 6],
  };
  let hips: [number, number, number] = [.2, .3, .4];
  f.pose(copiedPose); f.bridge.stage!.getAuthorHipsPosition = () => hips;
  f.controller.poseAction("copy");
  assert.equal(f.history.getDebugState().undoCount, 0, "copy is an authoring clipboard read");
  hips[0] = 9; hips = [9, 8, 7];
  f.pose({ hips: [50, 60, 70], head: [80, 90, 100], leftHand: [7, 8, 9], rightHand: [3, 2, 1] });
  f.actions.autoKey(true);
  const steps = () => readKeyframes(f.get().clip!).find(frame => frame.atS === 0)!.steps;
  const offset = () => json(steps().find(step => step[0] === "hips")?.[1]);
  function action(name: "paste" | "mirror" | "reset") {
    const before = f.history.getDebugState().undoCount;
    f.controller.poseAction(name);
    assert.equal(f.history.getDebugState().undoCount, before + 1, name + " is one classic transaction");
    assert.equal(f.controller.getDraftPoseState().dirty, false);
    engine.validateClipV2(JSON.stringify(f.get().clip));
    assert.equal(steps().filter(step => step[0] === "hips").length, 1);
  }
  action("paste");
  assert.deepEqual(offset(), [.2, .3, .4], "paste restores a detached normalized offset snapshot");
  assert.deepEqual(json(steps().find(step => step[0] === "pose")?.[1]), copiedPose);
  f.pose(copiedPose); hips = [.2, .3, .4];
  action("mirror");
  assert.deepEqual(offset(), [-.2, .3, .4], "mirror reflects only translation X");
  const mirrored = steps().find(step => step[0] === "pose")![1] as HumanoidPose;
  assert.deepEqual(mirrored.hips, [5, -6, -7]);
  assert.deepEqual(mirrored.rightHand, [1, -2, -3]);
  f.pose(mirrored); hips = [-.2, .3, .4];
  f.actions.selectBone("head"); action("reset");
  assert.deepEqual(offset(), [-.2, .3, .4], "resetting a non-hips bone preserves translation");
  assert.deepEqual(json((steps().find(step => step[0] === "pose")![1] as HumanoidPose).head), [0, 0, 0]);
  const remainingPose = steps().find(step => step[0] === "pose")![1] as HumanoidPose;
  assert.deepEqual(remainingPose.hips, [5, -6, -7], "non-hips reset preserves other rotations");
  f.actions.selectBone("hips"); action("reset");
  assert.deepEqual(offset(), [0, 0, 0], "selected hips reset clears translation");
  assert.deepEqual(json((steps().find(step => step[0] === "pose")![1] as HumanoidPose).hips), [0, 0, 0]);
  f.pose(copiedPose); hips = [.5, .6, .7]; f.actions.selectBone(null);
  action("reset");
  assert.deepEqual(offset(), [0, 0, 0], "full reset clears translation");
  const reset = steps().find(step => step[0] === "pose")![1] as HumanoidPose;
  assert.ok(Object.values(reset).every(angles => angles.every(value => value === 0)));
  assert.equal(f.history.getDebugState().undoCount, 5);
  assert.deepEqual(f.get().clip!.loop, [.75, 2.75]);
});

test("rebased spatial helper previews are instantaneous while duration chips remain direct timeline history edits", async () => {
  const f = await controllerFixture("playhead");
  const baseline = insertKeyframe(f.get().clip!, 0, [["hips", [.1, .2, .3], { dur: .5, ease: "linear" }]]);
  f.install(f.get(), baseline); f.history.recordSavedItem(f.get());
  const before = JSON.stringify(f.get().clip);
  const sourceIndex = f.get().clip!.steps.findIndex(step => step[0] === "hips");
  const helperDocument = structuredClone(f.get().clip!);
  helperDocument.steps[sourceIndex]![1] = [.7, .8, .9];
  f.state.playTime = 1.5; f.controller.sync();
  f.controller.previewCueDocument(helperDocument, sourceIndex);
  const frame = (doc: ClipV2Document, time: number) => readKeyframes(doc).find(key => key.atS === time)!;
  const hips = (doc: ClipV2Document, time: number) => frame(doc, time).steps.find(step => step[0] === "hips")!;
  const preview = f.controller.getPreviewAsset(f.get())!;
  assert.ok(preview.program);
  assert.deepEqual(json(hips(preview.document, 1.5)), ["hips", [.7, .8, .9], { dur: 0, ease: "linear" }],
    "the rebased helper reaches its target immediately at draft time");
  assert.deepEqual(json(hips(preview.document, 0)), ["hips", [.1, .2, .3], { dur: .5, ease: "linear" }],
    "preview leaves the earlier authored duration and target intact");
  assert.equal(JSON.stringify(f.get().clip), before);
  assert.equal(f.controller.getDraftPoseState().dirty, true);
  assert.equal(f.history.getDebugState().undoCount, 0);
  f.actions.key();
  assert.equal(f.history.getDebugState().undoCount, 1);
  assert.equal(f.controller.getDraftPoseState().dirty, false);
  const duration = extractNumericLiterals(f.get().clip!).find(chip =>
    chip.opcode === "hips" && chip.atS === 0 && chip.path.at(-1) === "dur")!;
  assert.ok(duration);
  f.controller.number(duration, .35);
  assert.deepEqual(json(hips(f.get().clip!, 0)), ["hips", [.1, .2, .3], { dur: .35, ease: "linear" }],
    "duration editing keeps the requested value on its original timeline cue");
  assert.deepEqual(json(hips(f.get().clip!, 1.5)), ["hips", [.7, .8, .9], { dur: 0, ease: "linear" }]);
  assert.deepEqual(f.get().clip!.loop, [.75, 2.75]);
  engine.validateClipV2(JSON.stringify(f.get().clip));
  assert.equal(f.controller.getDraftPoseState().dirty, false);
  assert.equal(f.history.getDebugState().undoCount, 2, "Key and numeric timeline edit use the same classic stack");
  f.undo();
  assert.equal((hips(f.get().clip!, 0).at(-1) as { dur: number }).dur, .5);
  assert.equal(frame(f.get().clip!, 1.5).atS, 1.5);
  f.undo(); assert.equal(JSON.stringify(f.get().clip), before);
});

test("pack authorability blocks local controller mutations even when the selected v2 item is writable", async () => {
  const f = await controllerFixture();
  assert.equal(f.get().readOnly, undefined);
  assert.equal(f.get().kind, "clip-v2");
  f.bridge.isPackAuthorable = () => ({ ok: false });
  f.controller.sync();
  assert.equal(f.actions.state().readOnly, true);
  const before = JSON.stringify(f.get().clip);
  f.actions.rotation(0, 90); f.actions.key(); f.actions.lock();
  f.actions.easing("spring"); f.actions.delete(); f.actions.retime(.5);
  f.controller.poseAction("reset");
  assert.equal(JSON.stringify(f.get().clip), before);
  assert.equal(f.controller.getDraftPoseState().dirty, false);
  assert.equal(f.counters().installs, 0); assert.equal(f.counters().releases, 0);
  assert.equal(f.history.getDebugState().undoCount, 0);
  assert.deepEqual(f.controller.getLockedKeyframesSummary(), []);
  assert.deepEqual(f.seeks, []);
  for (const action of ["key", "lock", "delete", "seam"]) {
    const controls = f.nodes.filter(node => node.dataset.action === action);
    assert.ok(controls.length > 0);
    assert.ok(controls.every(node => node.disabled), action + " must honor pack authorability");
  }
});

test("a locked earlier key permits a draft at a new timestamp and Lock commits then anchors both keys", async () => {
  const f = await controllerFixture(), original = f.get().clip!;
  f.actions.lock();
  const firstId = f.controller.selected_key_id;
  assert.ok(firstId);
  f.state.playTime = .5; f.controller.sync();
  assert.equal(f.actions.state().locked, true, "timeline CRUD selection still points to the earlier locked key");
  assert.equal(f.actions.state().poseLocked, false, "the exact playhead timestamp has no locked key");
  const before = JSON.stringify(f.get().clip);
  f.actions.rotation(0, 75);
  assert.equal(f.controller.getDraftPoseState().dirty, true);
  assert.equal(f.controller.getDraftPoseState().draft_at_s, .5);
  assert.equal(f.actions.state().locked, true);
  assert.equal(f.actions.state().poseLocked, false);
  assert.equal(JSON.stringify(f.get().clip), before);
  assert.equal(f.history.getDebugState().undoCount, 0);
  f.actions.lock();
  assert.equal(f.controller.getDraftPoseState().dirty, false);
  assert.equal(f.history.getDebugState().undoCount, 1, "dirty commit before lock uses one classic history entry");
  assert.equal(f.counters().installs, 1); assert.equal(f.counters().releases, 1);
  const secondId = f.controller.selected_key_id;
  assert.ok(secondId); assert.notEqual(secondId, firstId);
  assert.deepEqual(f.controller.getLockedKeyframesSummary(), [
    { key_id: firstId, at_s: 0 }, { key_id: secondId, at_s: .5 },
  ]);
  assert.equal(f.actions.state().locked, true);
  assert.equal(f.actions.state().poseLocked, true);
  const keys = readKeyframes(f.get().clip!);
  assert.deepEqual(json(keys.find(key => key.atS === 0)), json(readKeyframes(original).find(key => key.atS === 0)),
    "the original locked pose remains unchanged");
  assert.deepEqual(json(keys.find(key => key.atS === .5)!.steps), [["bone", "head", 75, 20, 30, { dur: 0 }]]);
  engine.validateClipV2(JSON.stringify(f.get().clip));
  assert.deepEqual(Object.keys(f.get().clip!).sort(), ["dur", "key", "loop", "schema", "steps"],
    "lock IDs and metadata stay outside strict clip-v2 JSON");
});

test("in-place numeric cue patch preserves step index, options, successive draft tweaks, and lock guards with Auto-Key off", async () => {
  const f = await controllerFixture();
  let topBarSyncs = 0;
  (f.bridge as unknown as { syncTopBar(): void }).syncTopBar = () => { topBarSyncs++; };
  const seeded = insertKeyframe(f.get().clip!, 0, [
    ["ik", "hand_r", ["rel", "hips", .1, 1.0, .2], { dur: .4, ease: "ease_out" }],
    ["look", ["rel", "hips", 0, 1, 2], { dur: .2 }],
  ]);
  f.install(f.get(), seeded);
  f.history.recordSavedItem(f.get());
  f.controller.sync();
  const committedBytes = JSON.stringify(f.get().clip);
  const keyId = f.controller.selected_key_id;
  const ikIndexBefore = f.get().clip!.steps.findIndex(s => s[0] === "ik" && s[1] === "hand_r");
  const lookIndexBefore = f.get().clip!.steps.findIndex(s => s[0] === "look");
  assert.ok(ikIndexBefore >= 0 && lookIndexBefore > ikIndexBefore);

  const chips = extractNumericLiterals(f.get().clip!);
  const ikX = chips.find(c => c.stepIndex === ikIndexBefore && c.path.join(".") === `steps.${ikIndexBefore}.2.2`)!;
  const ikY = chips.find(c => c.stepIndex === ikIndexBefore && c.path.join(".") === `steps.${ikIndexBefore}.2.3`)!;
  const lookX = chips.find(c => c.stepIndex === lookIndexBefore && c.path.join(".") === `steps.${lookIndexBefore}.1.2`)!;

  // First grouped Inspector drag on ikX, then second sequential tweak on ikY and lookX.
  f.controller.beginEdit();
  f.controller.number(ikX, .35);
  f.controller.number(ikX, .55);
  f.controller.endEdit();
  f.controller.number(ikY, 1.25);
  f.controller.number(lookX, .9);

  assert.equal(JSON.stringify(f.get().clip), committedBytes, "Auto-Key off keeps committed clip untouched");
  assert.equal(f.history.getDebugState().undoCount, 0);
  assert.equal(f.controller.selected_key_id, keyId);
  assert.equal(f.controller.getDraftPoseState().dirty, true);

  const draftDoc = f.controller.getDocument()!;
  assert.deepEqual(json(draftDoc.steps[ikIndexBefore]), ["ik", "hand_r", ["rel", "hips", .55, 1.25, .2], { dur: .4, ease: "ease_out" }],
    "in-place patch preserves stepIndex, options, and prior tweaked component");
  assert.deepEqual(json(draftDoc.steps[lookIndexBefore]), ["look", ["rel", "hips", .9, 1, 2], { dur: .2 }],
    "sibling cues retain exact step index and options");

  // Locked keyframe blocks in-place cue patch on that key.
  f.actions.key();
  f.actions.lock();
  const lockedDoc = JSON.stringify(f.get().clip);
  const nextIkX = extractNumericLiterals(f.get().clip!).find(c => c.stepIndex === ikIndexBefore && c.path.join(".") === `steps.${ikIndexBefore}.2.2`)!;
  f.controller.number(nextIkX, .99);
  f.expectNotice(AUTHORING_TEXT.locked_notice);
  assert.equal(JSON.stringify(f.get().clip), lockedDoc);
  assert.ok(topBarSyncs > 0);
});

test("in-place writeCues and selected_prop maintain stable identity across gizmo edits and timeline retimes", async () => {
  const f = await controllerFixture();
  const seeded = insertKeyframe(f.get().clip!, 0, [
    ["ik", "hand_r", ["rel", "hips", .1, 1.0, .2], { dur: .3, ease: "ease_in" }],
    ["look", ["rel", "hips", 0, 1, 2]],
    ["prop", "laptop", ["world", ["rel", "hips", .1, .2, .3]], { dur: 0 }],
  ]);
  f.install(f.get(), seeded);
  f.history.recordSavedItem(f.get());
  f.controller.sync();

  assert.equal(f.controller.selected_prop, "laptop");
  const keyId = f.controller.selected_key_id;
  const poseStep = f.get().clip!.steps.findIndex(s => s[0] === "pose");
  const ikStep = f.get().clip!.steps.findIndex(s => s[0] === "ik");
  const lookStep = f.get().clip!.steps.findIndex(s => s[0] === "look");
  const propStep = f.get().clip!.steps.findIndex(s => s[0] === "prop");

  const next = structuredClone(f.controller.getDocument()!);
  next.steps[ikStep]![2] = ["rel", "hips", .6, 1.1, .2];
  f.controller.previewCueDocument(next, ikStep);

  const overlay = f.controller.getDocument()!;
  assert.equal(overlay.steps.findIndex(s => s[0] === "pose"), poseStep, "pose step stays untouched in place");
  assert.equal(overlay.steps.findIndex(s => s[0] === "ik"), ikStep, "replaced channel stays at original slot");
  assert.deepEqual(json(overlay.steps[ikStep]), ["ik", "hand_r", ["rel", "hips", .6, 1.1, .2], { dur: .3, ease: "ease_in" }],
    "same-group previewCueDocument preserves existing options in place");
  assert.equal(overlay.steps.findIndex(s => s[0] === "look"), lookStep);
  assert.equal(overlay.steps.findIndex(s => s[0] === "prop"), propStep);
  assert.equal(f.controller.selected_key_id, keyId);
  assert.equal(f.controller.selected_prop, "laptop");

  // Draft prop change at another playhead updates selected_prop and commits cleanly.
  f.actions.key();
  f.state.playTime = 1; f.controller.sync();
  const oneId = f.controller.selected_key_id;
  f.controller.actions.retime(1.25);
  assert.equal(f.controller.selected_key_id, oneId);
  f.undo();
  f.state.playTime = 1; f.controller.sync();
  assert.equal(f.controller.selected_key_id, oneId);
  f.redo();
  f.state.playTime = 1.25; f.controller.sync();
  assert.equal(f.controller.selected_key_id, oneId);
});

test("draft-history groups boneMove drags, supports undo/redo without classic restore, and clears at boundaries", async () => {
  const f = await controllerFixture();
  const host = f.bridge as unknown as {
    draftHistory: { canUndo(): boolean; canRedo(): boolean; undo(): boolean; redo(): boolean; isActive(): boolean };
    syncTopBar(): void;
  };
  let topBarSyncs = 0;
  host.syncTopBar = () => { topBarSyncs++; };
  const originalBytes = JSON.stringify(f.get().clip);

  // Coalesced boneDrag burst pushes one entry on endEdit().
  f.controller.boneDrag(true);
  f.controller.beginEdit();
  assert.equal(host.draftHistory.isActive(), true);
  f.pose({ head: [25, 20, 30], leftHand: [1, 2, 3] }); f.boneRotation([25, 20, 30]);
  assert.equal(f.controller.boneMove(), true);
  f.pose({ head: [45, 20, 30], leftHand: [1, 2, 3] }); f.boneRotation([45, 20, 30]);
  assert.equal(f.controller.boneMove(), true);
  assert.equal(f.controller.getDraftHistoryState().undoCount, 0);
  f.controller.endEdit();
  f.controller.boneDrag(false);

  assert.equal(f.controller.getDraftHistoryState().undoCount, 1);
  assert.equal(host.draftHistory.canUndo(), true);
  assert.equal(f.controller.getDraftPoseState().dirty, true);
  assert.equal(JSON.stringify(f.get().clip), originalBytes);

  // Second ungrouped rotation tweak pushes a second entry.
  f.actions.rotation(1, 55);
  assert.equal(f.controller.getDraftHistoryState().undoCount, 2);

  // Undo twice: back to 1st tweak, then clean baseline while preserving redo stack at same time.
  const syncsBeforeUndo = topBarSyncs;
  assert.equal(host.draftHistory.undo(), true);
  assert.equal(f.controller.getDraftPoseState().dirty, true);
  assert.equal(host.draftHistory.canRedo(), true);
  assert.equal(f.history.getDebugState().undoCount, 0);
  assert.ok(topBarSyncs > syncsBeforeUndo);

  assert.equal(host.draftHistory.undo(), true);
  assert.equal(f.controller.getDraftPoseState().dirty, false);
  assert.equal(f.controller.getPreviewAsset(f.get()), undefined);
  assert.equal(host.draftHistory.canUndo(), false);
  assert.equal(host.draftHistory.canRedo(), true, "redo stays available at clean baseline while selection/time hold");

  // No-op drag must not clear redo stack.
  f.controller.beginEdit();
  f.controller.endEdit();
  assert.equal(host.draftHistory.canRedo(), true);

  // Redo restores first tweak cleanly.
  assert.equal(host.draftHistory.redo(), true);
  assert.equal(f.controller.getDraftPoseState().dirty, true);
  assert.ok(f.controller.getPreviewAsset(f.get()));

  // Scrubbing clears both draft undo and redo stacks.
  f.state.playTime = .5;
  f.controller.sync();
  assert.deepEqual(f.controller.getDraftHistoryState(), { undoCount: 0, redoCount: 0, grouping: false, groupDepth: 0 });
  assert.equal(host.draftHistory.canUndo(), false);
  assert.equal(host.draftHistory.canRedo(), false);

  // Key commits draft and leaves draft history empty; Auto-Key on + beginEdit/endEdit commits once to classic history.
  f.actions.rotation(0, 70);
  assert.equal(host.draftHistory.canUndo(), true);
  f.actions.key();
  assert.equal(host.draftHistory.canUndo(), false);
  assert.equal(f.history.getDebugState().undoCount, 1);

  f.actions.autoKey(true);
  f.history.beginTx({ kind: "item", key: "wave" });
  f.controller.beginEdit();
  f.controller.beginEdit(); // Nested beginEdit must not clobber outer autoAfterEdit=true.
  f.actions.rotation(0, 80);
  f.controller.endEdit();
  assert.equal(f.history.getDebugState().undoCount, 1, "inner endEdit must not commit before outer ends");
  f.actions.rotation(0, 85);
  assert.equal(f.history.getDebugState().undoCount, 1);
  f.controller.endEdit();
  f.history.commitTx();
  assert.equal(f.history.getDebugState().undoCount, 2);
  assert.equal(f.controller.getDraftPoseState().auto_key, true);
  assert.equal(host.draftHistory.canUndo(), false);
  assert.equal(host.draftHistory.canUndo(), false);
});
