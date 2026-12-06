import test from "node:test";
import assert from "node:assert/strict";
import { createOnion, planOnionTimes, sampleOnion } from "./onion.ts";
import type { OnionFrame, OnionHost } from "./onion.ts";
import type { StudioBridge } from "./bridge.ts";
import { mountOnionControl } from "./onion-control.ts";
import { asset, fixture, Element } from "./workspace-fixture.test.ts";
import { beginCaptureBusy, captureBusy, watchCaptureBusy } from "./capture-busy.ts";
import { createWorkspaceCaptureEvaluator } from "./workspace-capture.ts";
import { readLayout, saveLayout, validateLayout } from "./layout.ts";

const runtime = new URL("../../../../internal/wsdashboard/assets/companion-vrm-runtime.mjs", import.meta.url).href;
async function setup() {
  const { THREE } = await import(runtime);
  const root = new THREE.Group(), hips = new THREE.Bone(), chest = new THREE.Bone(), head = new THREE.Bone();
  hips.position.y = 1; chest.position.y = .3; head.position.y = .3;
  hips.add(chest); chest.add(head);
  const nodes: Record<string, any> = { hips, chest, head };
  let renders = 0, applies = 0, restores = 0, poses = 0, time = .4, selected: string | null = "head";
  let fail = false, clock = 0;
  const loaded = await asset();
  const state = { playTime: .4, v2Total: 14.4, playing: false };
  const host: OnionHost = { THREE, root, humanoid: { getNormalizedBoneNode: name => nodes[name] },
    requestRender() { renders++; } };
  const apply = (_asset: unknown, t: number, dt: number) => {
    applies++; assert.equal(dt, 0); time = t; selected = null;
    chest.rotation.x = t; hips.updateMatrixWorld(true);
    if (fail) throw Error("neighbor failed");
  };
  const S = { state, stage: { getOnionHost: () => host, applyClipV2: apply,
    getSelectedAuthorBone: () => selected, selectAuthorBone: (bone: string | null) => { selected = bone; return true; } },
    evaluateCurrentPose() { restores++; time = state.playTime; chest.rotation.x = state.playTime; hips.updateMatrixWorld(true); },
    author: { pose() { poses++; } } } as unknown as StudioBridge;
  S.evaluateCurrentPose();
  const frame: OnionFrame = { asset: loaded, time: .4, duration: 2, count: 1, stride: 6, fps: 0,
    playing: false, simulator: false, capturing: false };
  const onion = createOnion(S, () => clock);
  return { THREE, root, host, S, frame, loaded, onion, chest,
    stats: () => ({ renders, applies, restores, poses, time, selected }),
    fail: () => { fail = true; }, clock: (t: number) => { clock = t; } };
}

test("neighbor planning clamps, drops current and duplicates, and respects count, stride and fps", () => {
  assert.deepEqual(planOnionTimes(0, 1, 2, 6, 30).map(n => n.time), [.2, .4]);
  assert.deepEqual(planOnionTimes(1, 1, 2, 6, 30).map(n => n.time), [.8, .6]);
  assert.deepEqual(planOnionTimes(.05, .1, 2, 6, 0).map(n => n.time), [0, .1]);
  for (const fps of [0, 30, 60]) for (const stride of [1, 3, 6] as const) for (const count of [1, 2] as const) {
    const times = planOnionTimes(1, 3, count, stride, fps);
    assert.equal(times.length, count * 2);
    times.forEach(n => assert.ok(Math.abs(n.time - (1 + (n.side === "previous" ? -1 : 1) * n.distance * stride / (fps || 30))) < 1e-12));
  }
  assert.deepEqual(planOnionTimes(0, 0, 2, 6, 30), []);
});

test("OFF is frame-free; unchanged frames reuse the same geometry and materials", async () => {
  const f = await setup();
  f.onion.update(f.frame);
  assert.equal(f.onion.enabled(), false);
  assert.equal(f.stats().applies, 0); assert.equal(f.stats().renders, 0); assert.equal(f.root.children.length, 0);
  f.onion.setEnabled(true); f.onion.update(f.frame);
  assert.equal(f.root.children.length, 2);
  const lines = [...f.root.children], before = f.stats();
  for (let i = 0; i < 100; i++) f.onion.update({ ...f.frame, time: .401 });
  assert.deepEqual(f.stats(), before);
  f.onion.update({ ...f.frame, time: .5 });
  assert.deepEqual(f.root.children, lines, "same objects and resources on a new frame");
  assert.equal(f.stats().applies, before.applies + 2);
  assert.ok(lines.every(line => line.isLineSegments && !line.isSkinnedMesh));
  for (const change of [{ count: 2 as const }, { stride: 3 as const }, { fps: 60 }, { asset: await asset("other") }]) {
    const prior = f.stats().applies;
    f.onion.update({ ...f.frame, ...change });
    assert.ok(f.stats().applies > prior);
  }
  f.onion.dispose();
});

test("playback has at most four batches per second, leaves playback state intact, and stop updates immediately", async () => {
  const f = await setup(); f.S.state.playing = true;
  f.onion.setEnabled(true);
  for (let t = 0; t < 1000; t += 10) {
    f.clock(t); f.onion.update({ ...f.frame, playing: true, time: .4 + t / 1000 });
  }
  assert.equal(f.stats().applies, 8);
  assert.equal(f.S.state.playing, true); assert.equal(f.S.state.playTime, .4); assert.equal(f.S.state.v2Total, 14.4);
  f.onion.update({ ...f.frame, time: 1.4 });
  assert.equal(f.stats().applies, 10);
  f.onion.dispose();
});

test("restore runs even when applyClipV2 throws; pose, selected bone and cue attachment restored last", async () => {
  const f = await setup(), before = f.chest.quaternion.toArray();
  f.fail();
  assert.throws(() => sampleOnion(f.S, f.host, f.loaded, planOnionTimes(.4, 2, 1, 6, 30)), /neighbor failed/);
  assert.equal(f.stats().restores, 2); assert.equal(f.stats().poses, 1);
  assert.equal(f.stats().selected, "head"); assert.equal(f.stats().time, .4);
  assert.deepEqual(f.chest.quaternion.toArray(), before);
  f.onion.setEnabled(true); f.onion.update(f.frame);
  assert.equal(f.onion.enabled(), false); assert.equal(f.onion.failed(), true); assert.equal(f.root.children.length, 0);
  f.onion.dispose();
});

for (const mode of ["off", "clip", "missing", "dispose", "rig"] as const) test("resources disposed and root emptied on " + mode, async () => {
  const f = await setup(); f.onion.setEnabled(true); f.onion.update(f.frame);
  let geometry = 0, material = 0;
  for (const line of f.root.children) {
    line.geometry.addEventListener("dispose", () => geometry++);
    line.material.addEventListener("dispose", () => material++);
  }
  if (mode === "off") f.onion.setEnabled(false);
  if (mode === "clip") f.onion.update({ ...f.frame, asset: null });
  if (mode === "missing") { f.host.humanoid = undefined; f.onion.update(f.frame); }
  if (mode === "dispose") f.onion.dispose();
  if (mode === "rig") f.root.dispatchEvent({ type: "onion-reset" });
  assert.equal(f.root.children.length, 0); assert.equal(geometry, 2); assert.equal(material, 2);
  f.onion.dispose(); assert.equal(geometry, 2); assert.equal(material, 2);
});

test("simulator and capture suspend sampling and resume without changing ON preference", async () => {
  const f = await setup(); f.onion.setEnabled(true); f.onion.update(f.frame);
  for (const flag of ["simulator", "capturing"] as const) {
    const before = f.stats().applies;
    f.onion.update({ ...f.frame, [flag]: true });
    assert.equal(f.root.children.length, 0); assert.equal(f.stats().applies, before); assert.equal(f.onion.enabled(), true);
    f.onion.update(f.frame);
    assert.equal(f.root.children.length, 2); assert.equal(f.stats().applies, before + 2);
  }
  f.onion.dispose();
});

test("workspace capture signals busy before begin and stays busy through failed restore", async () => {
  const f = await setup(), events: boolean[] = [];
  f.S.getSelectedItem = () => ({ kind: "clip-v2", v2Asset: f.loaded } as ReturnType<StudioBridge["getSelectedItem"]>);
  f.S.setPlaying = () => { assert.equal(captureBusy(), true); };
  const stop = watchCaptureBusy(() => events.push(captureBusy()));
  const evaluator = createWorkspaceCaptureEvaluator(f.S, { refresh() { assert.equal(captureBusy(), true); throw Error("restore failure"); }, pose() {} })!;
  const finish = evaluator.begin(); assert.equal(captureBusy(), true);
  assert.throws(finish, /restore failure/); assert.equal(captureBusy(), false);
  assert.deepEqual(events, [true, false]); stop();
  const outer = beginCaptureBusy(), inner = beginCaptureBusy();
  inner(); assert.equal(captureBusy(), true); outer(); outer(); assert.equal(captureBusy(), false);
});

test("layout keeps count and stride and discards any persisted ON flag", async () => {
  const layout = validateLayout({ version: 1, chatWidth: 344, chatCollapsed: false, inspectorOpen: true,
    drawerExpanded: false, explorerOpen: false, pipVisible: true, pipCollapsed: true, grid: true, jointDots: false,
    activeTab: "timeline", background: "viewport", onionCount: 2, onionStride: 3, onionOn: true }, 1440)!;
  assert.ok(layout); const values = new Map<string, string>();
  const storage = { getItem: (key: string) => values.get(key) ?? null, setItem: (key: string, value: string) => { values.set(key, value); } };
  saveLayout(() => storage, layout);
  const restored = readLayout(() => storage, 1440)!;
  assert.equal(restored.onionCount, 2); assert.equal(restored.onionStride, 3); assert.equal("onionOn" in restored, false);
  const f = await setup(); f.onion.update({ ...f.frame, count: restored.onionCount!, stride: restored.onionStride! });
  assert.equal(f.onion.enabled(), false); assert.equal(f.stats().applies, 0); f.onion.dispose();
});

test("real authoring draft, locks, selection, cue preview, dirty state and clip bytes survive neighbor evaluation", async () => {
  const w = await fixture(), f = await setup();
  w.S.stage!.getOnionHost = () => f.host;
  w.S.stage!.getSelectedAuthorBone = () => null;
  let attached = false, current = -1;
  w.S.stage!.selectAuthorBone = () => { attached = false; return true; };
  w.S.stage!.setAuthorGizmo = binding => { attached = !!binding; };
  w.S.stage!.applyClipV2 = (_asset, t, dt) => { assert.equal(dt, 0); current = t; attached = false; };
  w.S.evaluateCurrentPose = () => { current = w.state.v2Total; };
  w.workspace.gizmoState(true); w.workspace.gizmoMove(); w.workspace.gizmoState(false);
  w.workspace.pose();
  const item = w.get(), preview = w.workspace.getPreviewAsset!(item)!;
  assert.equal(w.workspace.getDraftPoseState!().dirty, true);
  const snapshot = () => JSON.stringify({ state: w.state, clip: item.clip, dirty: item.dirty,
    draft: w.workspace.getDraftPoseState!(), locks: w.workspace.getLockedKeyframesSummary!(),
    selection: w.workspace.getSelection!() });
  const before = snapshot(), bytes = JSON.stringify(item.clip);
  sampleOnion(w.S, f.host, preview, planOnionTimes(.4, 2, 2, 6, 0));
  assert.equal(snapshot(), before); assert.equal(JSON.stringify(item.clip), bytes);
  assert.equal(w.workspace.getPreviewAsset!(item), preview);
  assert.equal(current, w.state.v2Total); assert.equal(attached, true, "pose reattaches cue gizmo last");
});

test("toolbar disables with simulator/capture reasons, resumes, and starts OFF with saved options", async () => {
  const f = await setup(), nodes = new Map<string, Element>();
  for (const id of ["btnOnion", "btnOnionMenu", "popOnion", "studioDrawer", "onionSwitch", "w2OnionLegend", "onionN", "onionStride", "studioPopLayer"]) {
    const n = new Element(id.startsWith("btn") ? "button" : "div"); n.id = id; nodes.set(id, n);
  }
  nodes.get("studioDrawer")!.dataset = { onionCount: "2", onionStride: "3" };
  const doc = { getElementById: (id: string) => nodes.get(id) ?? null, createElement: (tag: string) => new Element(tag),
    addEventListener() {}, removeEventListener() {}, hidden: false } as unknown as Document;
  let simulator = false;
  const control = mountOnionControl(f.S, { asset: () => f.loaded, duration: () => 2, fps: () => 30, simulatorActive: () => simulator }, doc)!;
  const button = nodes.get("btnOnion")!, legend = nodes.get("w2OnionLegend")!;
  assert.equal(button.getAttribute("aria-pressed"), "false"); assert.equal(f.root.children.length, 0);
  button.listeners.get("click")!({});
  assert.equal(f.root.children.length, 4); assert.equal(legend.hidden, false);
  simulator = true; control.time();
  assert.equal(button.disabled, true); assert.match(button.title, /simulator/); assert.equal(f.root.children.length, 0);
  simulator = false; control.time();
  assert.equal(button.disabled, false); assert.equal(f.root.children.length, 4);
  const finish = beginCaptureBusy();
  assert.equal(button.disabled, true); assert.match(button.title, /capture/); assert.equal(f.root.children.length, 0);
  finish(); assert.equal(button.disabled, false); assert.equal(f.root.children.length, 4);
  assert.equal(button.getAttribute("aria-pressed"), "true");
  control.dispose(); assert.equal(f.root.children.length, 0);
});
