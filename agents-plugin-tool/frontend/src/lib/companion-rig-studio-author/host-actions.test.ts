import assert from "node:assert/strict";
import { test } from "node:test";
import { createStudioHostActions } from "./host-actions.ts";
import type { HostActionUI } from "./host-actions.ts";
import type { StudioBridge, StudioItem } from "./bridge.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import { SIM_PRESETS } from "./sm-presets.ts";
const tick = () => new Promise<void>(resolve => setTimeout(resolve, 0));
function fixture() {
  Object.assign(globalThis, { requestAnimationFrame: (fn: FrameRequestCallback) => { fn(0); return 0; } });
  const calls: unknown[][] = [], acks: unknown[] = [];
  const item = { key: "wave", kind: "clip-v2", clip: { steps: [["at", 0], ["hips", [0, 0, 0]], ["at", 1], ["mark", "hello"], ["ik", "r_hand", [0, 0, 0], { pole: ["rel", "hips", 0, 0, 1] }]] } as ClipV2Document,
    v2Asset: { duration: 2 } } as StudioItem;
  const state = { items: new Map([["wave", item]]), boot: { stdRefs: ["std:motion/wave"] }, selectedKey: "wave", playTime: 0, packInfo: { id: "one" }, calibration: { props: { hat: {} } } } as unknown as StudioBridge["state"];
  const S = { state, getSelectedItem: () => item, showToast: () => calls.push(["toast"]),
    async selectClip(key: string) { calls.push(["select", key]); state.selectedKey = key; } } as unknown as StudioBridge;
  const ui: HostActionUI = { async previewStd(key) { calls.push(["std", key]); state.selectedKey = key; },
    drawer: v => { calls.push(["drawer", v]); }, seek: v => { calls.push(["seek", v]); },
    cue: (a, b) => { calls.push(["cue", a, b]); }, calibration: v => { calls.push(["calibration", v]); },
    simulator: (a, b) => { calls.push(["sim", a, b]); }, export: () => { calls.push(["export"]); }, flash: v => { calls.push(["flash", v]); } };
  const handle = createStudioHostActions(S, ui);
  const invoke = (action: string, params: unknown = {}) => handle({ wsHostAction: "invoke", requestId: "r", action, params }, a => acks.push(a));
  return { calls, acks, invoke, handle, S, ui };
}
test("ack is synchronous for every Studio action and unknown namespaces", async () => {
  for (const action of ["studio.clip.focus", "studio.bone.select", "studio.tab.open", "studio.sm.focus", "studio.export.open", "studio.unknown", "other.ping"]) {
    const f = fixture(); f.invoke(action);
    assert.deepEqual(f.acks, [{ wsHostAction: "ack", requestId: "r", handled: action.startsWith("studio.") }]);
  }
  const f = fixture(); let release!: () => void;
  f.S.selectClip = () => new Promise<void>(resolve => { release = resolve; });
  f.invoke("studio.clip.focus", { clip: "wave", t: 1 });
  assert.equal(f.acks.length, 1); assert.equal(f.calls.length, 0); await tick(); release(); await tick();
  assert.equal(f.handle({ wsHostAction: "invoke", requestId: "", action: "studio.export.open" }, () => assert.fail()), false);
});
test("clip navigation converts frames, clamps, selects cues and previews bundled references", async () => {
  for (const [params, at] of [[{ t: "1.5" }, 1.5], [{ frame: "30" }, 1], [{ t: 999 }, 2], [{ cue: 1 }, 1], [{ cue: "hello" }, 1]] as const) {
    const f = fixture(); f.invoke("studio.clip.focus", { clip: "wave", ...params }); await tick();
    assert.ok(f.calls.some(c => c[0] === "seek" && c[1] === at));
    assert.ok(f.calls.some(c => c[0] === "flash"));
    if ("cue" in params) assert.ok(f.calls.some(c => c[0] === "cue" && c[1] === 4));
  }
  const f = fixture(); f.invoke("studio.clip.focus", { clip: "std:motion/wave" }); await tick();
  assert.deepEqual(f.calls[0], ["std", "std:motion/wave"]);
  for (const params of [{}, { clip: "missing" }, { clip: "wave", t: -1 }, { clip: "wave", t: "NaN" }, { clip: "wave", frame: Infinity }, { clip: "wave", frame: -1 }]) {
    const f = fixture(); f.invoke("studio.clip.focus", params); await tick(); assert.deepEqual(f.calls, [["toast"]]);
  }
});
test("bone selection resolves aliases, pole slots and calibration props safely", async () => {
  for (const target of ["rightHand", "hand_r", "r_hand"]) {
    const f = fixture(); f.invoke("studio.bone.select", { gizmo: "pole", bone: target }); await tick();
    assert.ok(f.calls.some(c => c[0] === "cue" && c[1] === 4 && c[2] === "pole"));
  }
  for (const target of ["laptop", "smartphone", "ci_badge"]) {
    const f = fixture(); f.invoke("studio.bone.select", { target }); await tick(); assert.deepEqual(f.calls, [["drawer", "calibration"], ["calibration", target]]);
  }
  for (const params of [{}, { gizmo: "delete" }, { bone: "missing" }]) {
    const f = fixture(); f.invoke("studio.bone.select", params); await tick(); assert.deepEqual(f.calls, [["toast"]]);
  }
});
test("tabs, canonical simulator events, export checklist and unsupported actions", async () => {
  const f = fixture(); f.invoke("studio.tab.open", { tab: "simulator", event: "approval" }); await tick();
  assert.deepEqual(f.calls, [["drawer", "sm"], ["sim", "approval", undefined]]);
  const p = fixture(); p.invoke("studio.tab.open", { tab: "calibration", prop: "hat" }); await tick();
  assert.deepEqual(p.calls, [["drawer", "calibration"], ["calibration", "hat"]]);
  for (const event of SIM_PRESETS.map(p => p.id)) {
    const f = fixture(); f.invoke("studio.sm.focus", { event, state: "idle" }); await tick(); assert.deepEqual(f.calls, [["drawer", "sm"], ["sim", event, "idle"]]);
    const t = fixture(); t.invoke("studio.tab.open", { tab: "sm", event }); await tick(); assert.deepEqual(t.calls, [["drawer", "sm"], ["sim", event, undefined]]);
  }
  for (const event of ["ask.open", "session.replying"]) {
    const f = fixture(); f.invoke("studio.sm.focus", { event }); await tick(); assert.deepEqual(f.calls, [["drawer", "sm"], ["toast"]]);
  }
  const bad = fixture(); bad.invoke("studio.tab.open", { tab: "delete" }); await tick(); assert.deepEqual(bad.calls, [["toast"]]);
  for (const params of [{ tab: "calibration", prop: "missing" }, { tab: "sm", event: "ask.open" }, { tab: "timeline", prop: "laptop" }]) {
    const f = fixture(); f.invoke("studio.tab.open", params); await tick(); assert.deepEqual(f.calls, [["toast"]]);
  }
  const exp = fixture(); exp.invoke("studio.export.open"); await tick(); assert.deepEqual(exp.calls, [["export"]]);
});

test("host gizmo resolves to cue selection", async () => {
  const f = fixture();
  const item = f.S.getSelectedItem()!;
  item.clip!.steps = [["at", 0], ["look", [0, 1, 0]]];
  let selectedCue: [number, string] | undefined;
  let complete!: () => void;
  const selected = new Promise<void>(resolve => { complete = resolve; });
  f.ui.cue = (step, slot) => {
    selectedCue = [step, slot];
    queueMicrotask(complete);
  };
  f.invoke("studio.bone.select", { bone: "head", gizmo: "look" });
  await selected;
  assert.deepEqual(selectedCue, [1, "target"]);
  assert.equal(f.calls.some(c => c[0] === "toast"), false);
});


test("an explicit host gizmo filters cue kind before the shared bone target", async () => {
  for (const [params, step, slot] of [
    [{ gizmo: "look", bone: "head" }, 2, "target"],
    [{ bone: "head" }, 1, "target"],
    [{ gizmo: "ik", bone: "rightHand" }, 3, "target"],
    [{ gizmo: "pole", bone: "rightHand" }, 4, "pole"],
    [{ gizmo: "pole" }, 4, "pole"],
    [{ gizmo: "prop", target: "cup" }, 5, "target"],
    [{ gizmo: "hips" }, 6, "target"],
  ] as const) {
    const f = fixture();
    f.S.getSelectedItem()!.clip!.steps = [["at", 0], ["bone", "head", 0, 0, 0],
      ["look", ["dir", 0, 0]], ["ik", "hand_r", ["rel", "hips", 0, 0, 0]],
      ["ik", "hand_r", ["rel", "hips", 0, 1, 0], { pole: ["rel", "hips", 0, 0, 1] }],
      ["prop", "cup", ["attach", "hand_r"]], ["hips", [0, 0, 0]]];
    f.invoke("studio.bone.select", params); await tick();
    assert.deepEqual(f.calls.find(call => call[0] === "cue"), ["cue", step, slot], JSON.stringify(params));
    assert.equal(f.calls.some(call => call[0] === "toast"), false);
  }
});
