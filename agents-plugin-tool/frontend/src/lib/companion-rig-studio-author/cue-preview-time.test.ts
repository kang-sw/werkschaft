import assert from "node:assert/strict";
import { test } from "node:test";
import * as engine from "../../companion-clip-v2.ts";
import { cueStepTiming, resolveCuePreviewTime } from "./cue-preview-time.ts";
import { recompileStudioAsset, type StudioAsset } from "./asset.ts";
import { fixture, Element, tick } from "./workspace-fixture.test.ts";

function ikPointAt(asset: StudioAsset, totalSec: number): [number, number, number] {
  const playback = asset.engine.createPlayback(asset.program);
  const anchor = {
    position: [0, 1.3, 0] as [number, number, number],
    rotation: [0, 0, 0, 1] as [number, number, number, number],
    relativeRotation: [0, 0, 0, 1] as [number, number, number, number],
  };
  let captured: readonly [number, number, number] | undefined;
  const host = {
    anchor: (name: string) => name === "shoulder_r" ? anchor : undefined,
    base: () => ({ bones: new Map() }),
    pose() {},
    arm(target: { effector: string; point: readonly [number, number, number] }) {
      if (target.effector === "hand_r") captured = target.point;
    },
  };
  const frame = playback.eval(totalSec, host, { scrub: true });
  engine.createMixer(host).frame(frame.sources, { total: totalSec, dt: 0, scrub: true });
  assert.ok(captured, `expected ik:hand_r at ${totalSec}s`);
  return [...captured] as [number, number, number];
}

test("cueStepTiming & resolveCuePreviewTime compute active end safely without affecting dur=0 or inactive preview", async () => {
  const doc = engine.validateClipV2(JSON.stringify({
    schema: "ws-companion-clip/v2",
    key: "timing",
    dur: 2,
    loop: [0.2, 1.2],
    steps: [
      ["at", 0.5],
      ["ik", "hand_r", ["rel", "shoulder_r", -0.2, 0.1, 0.3], { dur: 0.4 }],
      ["at", 0.8],
      ["ik", "hand_l", ["rel", "shoulder_l", 0.2, 0.1, 0.3], { dur: 0.4 }],
      ["at", 1.25],
      ["hips", ["rel", "hips", 0, 0.1, 0], { dur: 0.5 }],
      ["at", 1.35],
      ["hips", ["rel", "hips", 0, 0.2, 0], { dur: 0 }],
    ],
  })).document;

  assert.deepEqual(cueStepTiming(doc, 1), { atS: 0.5, durS: 0.4, activeEndS: 0.9 });
  assert.equal(resolveCuePreviewTime(doc, 1, 0.5, 0.5, true), 0.9);
  assert.equal(resolveCuePreviewTime(doc, 1, 0.5, 0.5, false), 0.5, "inactive preview preserves scrub time");
  assert.equal(resolveCuePreviewTime(doc, 1, 1.0, 1.0, true), 1.0, "playTime past activeEnd stays unchanged");
  assert.equal(cueStepTiming(doc, 3)?.activeEndS, 1.199, "loop[1] caps activeEndS before wrapping");
  assert.equal(cueStepTiming(doc, 5)?.activeEndS, 1.349, "later same-channel cue caps activeEndS before overwrite");
  assert.equal(cueStepTiming(doc, 7)?.durS, 0);
  assert.equal(resolveCuePreviewTime(doc, 7, 1.3, 1.3, true), 1.3);
});

test("selecting dur>0 cue and dragging gives live non-u=0 VRM feedback without breaking timeline scrubbing", async () => {
  const raw = JSON.stringify({
    schema: "ws-companion-clip/v2",
    key: "dur_cue",
    dur: 1.5,
    steps: [
      ["at", 0],
      ["ik", "hand_r", ["rel", "shoulder_r", -0.1, 0.0, 0.2], { dur: 0 }],
      ["at", 0.5],
      ["ik", "hand_r", ["rel", "shoulder_r", -0.2, 0.1, 0.3], { dur: 0.4 }],
    ],
  });
  const f = await fixture();
  const closure = await engine.loadClipClosure("dur_cue", async () => raw);
  const first: StudioAsset = {
    engine,
    document: engine.validateClipV2(raw).document,
    program: engine.compileClosure(closure),
    duration: 1.5,
    loop: null,
  };
  f.state.items.set("dur_cue", { key: "dur_cue", kind: "clip-v2", clip: first.document, v2Asset: first, saved: true });
  f.state.selectedKey = "dur_cue";

  const evaluated: { time: number; point: [number, number, number] }[] = [];
  let dragDelta: [number, number, number] = [0, 0, 0];
  f.S.stage = {
    setAuthorGizmo() {},
    selectAuthorBone: () => false,
    getAuthorBasis: () => ({ rotation: [0, 0, 0, 1], scale: 1 }),
    getAuthorEdit: () => ({ kind: "world-delta", delta: dragDelta }),
    applyClipV2(asset: StudioAsset, total: number) {
      evaluated.push({ time: total, point: ikPointAt(asset, total) });
    },
  };
  f.S.evaluateCurrentPose = () => {
    const item = f.get();
    const asset = f.workspace.getPreviewAsset?.(item) || item.v2Asset!;
    const evalTime = f.workspace.getPreviewTime?.(item, f.state.v2Total) ?? f.state.v2Total;
    f.S.stage!.applyClipV2!(asset, evalTime, 0);
  };

  f.workspace.selection();
  f.workspace.setAutoKey!(true);
  f.state.playTime = f.state.v2Total = 0.5;
  f.workspace.time();
  f.workspace.inspector();

  // Baseline at t=0.5s evaluates u=0 (prior key [-0.1, 1.3, 0.2])
  f.S.evaluateCurrentPose();
  assert.equal(evaluated.at(-1)!.time, 0.5);
  assert.deepEqual(evaluated.at(-1)!.point.map(v => Number(v.toFixed(3))), [-0.1, 1.3, 0.2]);

  // 1. Selecting the dur=0.4s cue in Inspector previews its active end (0.9s, u=1) while keeping playTime=0.5s
  evaluated.length = 0;
  const ikTitle = (f.S.ui.inspBody as unknown as Element).querySelector('.rsa-cue[data-op="ik"] .rsa-cue-title');
  assert.ok(ikTitle, "ik cue title button exists in Inspector");
  ikTitle.listeners.get("click")?.({ stopPropagation() {} });
  assert.equal(f.state.playTime, 0.5, "selecting cue keeps playhead anchored at 0.5s");
  assert.ok(evaluated.length >= 1 && evaluated.at(-1)!.time === 0.9, `expected active end 0.9s, got ${evaluated.at(-1)?.time}`);
  assert.deepEqual(evaluated.at(-1)!.point.map(v => Number(v.toFixed(3))), [-0.2, 1.4, 0.3]);

  // 2. Dragging gizmo right after selecting produces live non-u=0 feedback on every move and keeps pose on release
  evaluated.length = 0;
  f.workspace.gizmoState(true);
  dragDelta = [0.15, 0.05, 0];
  f.workspace.gizmoMove();
  assert.equal(evaluated.at(-1)!.time, 0.9);
  assert.deepEqual(evaluated.at(-1)!.point.map(v => Number(v.toFixed(3))), [-0.05, 1.45, 0.3], "live gizmo drag reflects delta at active end");
  dragDelta = [0.25, 0.1, 0];
  f.workspace.gizmoMove();
  assert.deepEqual(evaluated.at(-1)!.point.map(v => Number(v.toFixed(3))), [0.05, 1.5, 0.3]);
  f.workspace.gizmoState(false);
  await f.timers();
  assert.deepEqual(evaluated.at(-1)!.point.map(v => Number(v.toFixed(3))), [0.05, 1.5, 0.3], "releasing drag preserves edited active-end pose");

  // 3. Timeline scrubbing (clearPreviewCue -> evaluateCurrentPose) still evaluates true interpolated u in [0, 1]
  evaluated.length = 0;
  const scrubTo = (t: number) => {
    f.state.playTime = f.state.v2Total = t;
    f.workspace.clearPreviewCue?.();
    f.S.evaluateCurrentPose();
    f.workspace.time();
  };
  scrubTo(0.5);
  assert.equal(evaluated.at(-1)!.time, 0.5);
  assert.deepEqual(evaluated.at(-1)!.point.map(v => Number(v.toFixed(3))), [-0.1, 1.3, 0.2], "scrubbing at cue start shows u=0");
  scrubTo(0.7);
  assert.equal(evaluated.at(-1)!.time, 0.7);
  assert.deepEqual(evaluated.at(-1)!.point.map(v => Number(v.toFixed(3))), [-0.025, 1.4, 0.25], "scrubbing mid-dur shows interpolated u=0.5");
  scrubTo(0.9);
  assert.equal(evaluated.at(-1)!.time, 0.9);
  assert.deepEqual(evaluated.at(-1)!.point.map(v => Number(v.toFixed(3))), [0.05, 1.5, 0.3], "scrubbing at active end shows u=1");

  // 4. Starting a drag directly from u=0 after scrubbing STILL lifts preview to active end so drag is visible
  scrubTo(0.5);
  evaluated.length = 0;
  f.workspace.gizmoState(true);
  dragDelta = [0.1, 0, 0];
  f.workspace.gizmoMove();
  assert.equal(evaluated.at(-1)!.time, 0.9, "drag from scrubbed u=0 still evaluates active end");
  assert.deepEqual(evaluated.at(-1)!.point.map(v => Number(v.toFixed(3))), [0.15, 1.5, 0.3]);
  f.workspace.gizmoState(false);

  // 5. Numeric chip stepper/drag in Inspector from u=0 also gives live active-end feedback without breaking scrub
  scrubTo(0.5);
  evaluated.length = 0;
  f.workspace.inspector();
  const plusBtn = (f.S.ui.inspBody as unknown as Element).querySelectorAll('.rsa-cue[data-op="ik"] .rsa-step')[1];
  assert.ok(plusBtn, "IK cue has numeric + stepper in Inspector");
  plusBtn.listeners.get("click")?.({});
  assert.equal(evaluated.at(-1)!.time, 0.9, "numeric stepper edit previews active end");
  assert.ok(evaluated.at(-1)!.point[0] > 0.15, "numeric edit visibly advances evaluated IK X");
  await tick();

  // Ensure recompile works after drag edits
  assert.ok(recompileStudioAsset(f.get().v2Asset!, f.get().v2Asset!.document));
});
