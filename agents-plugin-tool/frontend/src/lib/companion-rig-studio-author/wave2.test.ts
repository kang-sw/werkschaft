import assert from "node:assert/strict";
import { test } from "node:test";
import * as engine from "../../companion-clip-v2.ts";
import { fixture, Element } from "./workspace-fixture.test.ts";
import { recompileStudioAsset } from "./asset.ts";
import { readKeyframes } from "./timeline-ops.ts";
import { mountStudioWave2 } from "./wave2.ts";
import { createSelectionController } from "./selection-controller.ts";
import { createSelectionSync } from "./selection-sync.ts";
import { LANE_ORDER } from "./lanes.ts";

const fire = (el: Element, name: string, event: Record<string, unknown> = {}) => el.listeners.get(name)?.({
  target: el, preventDefault() {}, stopPropagation() {}, ...event,
});
const click = (el: Element) => fire(el, "click");
const node = (f: Awaited<ReturnType<typeof fixture>>, id: string) => {
  const result = f.nodes.get(id) ?? [...f.nodes.values()].flatMap(n => n.querySelectorAll("*")).find(n => n.id === id);
  assert.ok(result, id); return result;
};
async function twoKeys() {
  const f = await fixture(), item = f.get();
  const document = engine.validateClipV2(JSON.stringify({ schema: "ws-companion-clip/v2", key: "hips", dur: 2,
    steps: [["at", 0], ["hips", ["pos_of", "hips"], { offset: [0, 0, 0] }],
      ["at", .35], ["hips", ["pos_of", "hips"], { offset: [.2, 0, 0], dur: .5 }]] })).document;
  item.v2Asset = recompileStudioAsset(item.v2Asset!, document); item.clip = item.v2Asset.document;
  f.history.recordSavedItem(item); f.state.playTime = f.state.v2Total = 0;
  f.workspace.timeline(); f.workspace.pose();
  return f;
}

test("default multi-row has eight lanes; every opcode renders in its compiled lane, with duration, dynamic and lock state", async () => {
  const f = await fixture(), item = f.get();
  const raw = JSON.stringify({ schema: "ws-companion-clip/v2", key: "hips", dur: 3, steps: [
    ["at", .35], ["pose", { spine: [0, 0, 0], head: [0, 0, 0] }, { dur: .2 }],
    ["bone", "leftEye", 0, 0, 0], ["bone", "rightEye", 0, 0, 0], ["bone", "jaw", 0, 0, 0],
    ["ik", "hand_l", ["rel", "hips", 0, 1, 0]], ["ik", "hand_r", ["rel", "hips", 0, 1, 0]], ["ik", "head", ["rel", "hips", 0, 1, 0]],
    ["look", ["dir", 0, 0]], ["expr", "happy", ["osc", .5, 1]], ["reflex", "blink", "on"],
    ["reflex", "saccade", "off"], ["reflex", "lipsync", "on"], ["reflex", "spring", "auto"],
    ["hips", [0, 0, 0]], ["prop", "phone", ["world", ["rel", "hips", 0, 1, 0]]], ["mark", "start"],
    ["blend", "child", { dur: .4 }], ["at", 1], ["ik_off", "hand_l"], ["ik_off", "head"], ["blend_off", "child"],
  ] });
  const child = JSON.stringify({ schema: "ws-companion-clip/v2", key: "child", dur: 1, steps: [] });
  const closure = await engine.loadClipClosure("hips", async (_source, key) => key === "hips" ? raw : child);
  item.clip = engine.validateClipV2(raw).document;
  item.v2Asset = { engine, document: item.clip, program: engine.compileClosure(closure), duration: 3, loop: null };
  f.workspace.timeline();
  const root = node(f, "w2Timeline"), lanes = node(f, "w2Lanes");
  assert.equal(root.hidden, false); assert.equal(node(f, "track").hidden, true);
  assert.deepEqual(lanes.children.map(n => n.dataset.lane), LANE_ORDER);
  const expected = [[1, 4], [5, 6, 19], [8], [1, 2, 3, 7, 20], [9, 10, 11], [12], [13, 14, 17, 21], [15, 16]];
  lanes.children.forEach((row, index) => assert.deepEqual(row.querySelectorAll(".w2-dia").map(n => Number(n.dataset.step)), expected[index]));
  assert.ok(lanes.querySelectorAll(".w2-span").length >= 2);
  assert.ok(lanes.querySelector('[data-step="9"]')!.classList.contains("osc"));
  for (const d of lanes.querySelectorAll(".w2-dia")) {
    assert.equal(d.tagName, "BUTTON"); assert.ok(d.getAttribute("aria-label")); assert.equal(d.dataset.locked, "false");
  }
  f.state.playTime = .35; f.workspace.pose(); f.workspace.inspector();
  click(node(f, "btnLockKey")); f.workspace.timeline();
  assert.ok(lanes.querySelectorAll('.w2-dia[data-at="0.35"]').every(d => d.dataset.locked === "true"));
});

test("snap 30 diamond jump lands exactly on an off-grid group; subsequent Auto-Key handle drag adds no timestamp", async () => {
  const f = await twoKeys(), before = JSON.stringify(f.get().clip);
  click(node(f, "w2Snap30"));
  const diamond = node(f, "w2Lanes").querySelector('.w2-dia[data-at="0.35"]')!;
  click(diamond);
  assert.equal(f.state.playTime, .35); assert.equal(f.state.v2Total, .35);
  const selection = f.workspace.getSelection!();
  assert.equal(selection.kind, "cue"); assert.equal(selection.stepIndex, 3);
  assert.equal(selection.cueKey?.atS, .35); assert.equal(f.get().dirty, false);
  assert.equal(JSON.stringify(f.get().clip), before);
  const count = readKeyframes(f.get().clip!).length;
  f.workspace.setAutoKey!(true);
  f.workspace.gizmoState(true); f.workspace.gizmoMove(); f.workspace.gizmoState(false);
  assert.equal(readKeyframes(f.get().clip!).length, count);
  assert.deepEqual(readKeyframes(f.get().clip!).map(k => k.atS), [0, .35]);
  assert.notEqual(JSON.stringify(f.get().clip), before, "the following drag edits the existing key");
});

test("free scrub and arrow stepping snap; scope and compact preserve time, selection, bytes and dirty state", async () => {
  const f = await twoKeys(), before = JSON.stringify(f.get().clip);
  click(node(f, "w2Snap30"));
  const area = node(f, "w2Area"), grid = node(f, "w2Grid");
  fire(area, "pointerdown", { button: 0, pointerId: 1, clientX: 105 }); // 105/600 * 2 = .35
  fire(area, "pointerup", { pointerId: 1 });
  assert.equal(f.state.playTime, 11 / 30);
  fire(grid, "keydown", { key: "ArrowRight" }); assert.equal(f.state.playTime, 12 / 30);
  fire(grid, "keydown", { key: "ArrowLeft" }); assert.equal(f.state.playTime, 11 / 30);
  const selection = f.workspace.getSelection!(), time = f.state.playTime;
  click(node(f, "btnLaneScope"));
  assert.equal(node(f, "w2Grid").classList.contains("w2-scope-active"), true);
  assert.equal(node(f, "w2Lanes").children.filter(n => !n.classList.contains("w2-off")).length, 1);
  assert.equal(node(f, "w2Lanes").children.find(n => !n.classList.contains("w2-off"))?.dataset.lane, "motion");
  click(node(f, "btnCompact"));
  assert.equal(node(f, "track").hidden, false); assert.equal(node(f, "w2Timeline").hidden, true);
  assert.equal(node(f, "btnLaneScope").hidden, true);
  click(node(f, "btnCompact"));
  assert.equal(node(f, "w2Timeline").hidden, false); assert.equal(node(f, "btnLaneScope").hidden, false);
  assert.equal(f.state.playTime, time); assert.equal(f.workspace.getSelection!(), selection);
  assert.equal(JSON.stringify(f.get().clip), before); assert.equal(f.get().dirty, false);
  assert.equal(f.workspace.snapTime!(.35, 2), 11 / 30, "classic free scrub shares the grid");
});

test("playback display is snapped without changing the clock; per-frame work retains rows and cached geometry", async () => {
  const f = await twoKeys(); click(node(f, "w2Snap30"));
  const lanes = node(f, "w2Lanes"), retained = [...lanes.children];
  let reads = 0;
  Object.defineProperty(node(f, "w2Area"), "clientWidth", { get() { reads++; return 600; } });
  f.state.playing = true; f.state.playTime = .35;
  f.workspace.time(); f.workspace.time(); f.workspace.time();
  assert.equal(f.state.playTime, .35); assert.equal(node(f, "w2Flag").textContent, "@0.37s · f11");
  assert.deepEqual(lanes.children, retained); assert.equal(reads, 0);
  const child = node(f, "w2Lanes").children[6]!.children[0];
  f.workspace.timeline(); assert.equal(node(f, "w2Lanes").children[6]!.children[0], child, "unchanged timeline sync never rebuilds rows");
  click(node(f, "w2Snap60")); f.state.playTime = .344; f.workspace.time();
  assert.equal(node(f, "w2Flag").textContent, "@0.35s · f21");
  assert.ok(lanes.querySelector('.w2-dia[data-step="3"]')!.classList.contains("act"), "activity follows the displayed snapped playhead");
  assert.equal(f.state.playTime, .344);
});

test("simulator owns the pose: lanes stay visible but selected-clip activity is suppressed; non-v2 drawer modes keep classic behavior", async () => {
  const f = await twoKeys();
  // Mount a second fixture-local controller with a controllable simulator state.
  const controller = createSelectionController();
  const selection = createSelectionSync(f.S, controller, { document: () => f.get().clip, readOnly: () => false });
  let simulator = false;
  const mount = mountStudioWave2(f.S, { seek(t) { f.state.playTime = t; }, ...selection,
    getSelection: controller.get, getPreviewAsset: () => undefined,
    getLockedKeyframesSummary: () => [], simulatorActive: () => simulator });
  const lanes = node(f, "w2Lanes");
  assert.ok(lanes.querySelectorAll(".act").length > 0);
  node(f, "btnLaneScope").setAttribute("aria-pressed", "true"); mount.sync();
  simulator = true; mount.sync(); assert.equal(lanes.querySelectorAll(".act").length, 0);
  assert.equal(lanes.children.filter(n => !n.classList.contains("w2-off")).length, 8, "simulator keeps lanes visible even with Active only selected");
  assert.equal(node(f, "w2Timeline").hidden, false);
  simulator = false; mount.sync(); assert.ok(lanes.querySelectorAll(".act").length > 0);
  for (const mode of ["calibration", "sm", "timeline-v1"] as const) {
    f.state.drawerMode = mode; mount.sync();
    assert.equal(node(f, "w2Timeline").hidden, true); assert.equal(node(f, "btnCompact").hidden, true);
    assert.equal(node(f, "btnLaneScope").hidden, true); assert.equal(node(f, "track").hidden, false);
    assert.equal(mount.snapTime(.35, 2), .35);
  }
  mount.dispose();
});
