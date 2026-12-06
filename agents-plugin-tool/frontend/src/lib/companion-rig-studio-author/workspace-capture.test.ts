import assert from "node:assert/strict";
import { test } from "node:test";
import * as engine from "../../companion-clip-v2.ts";
import { sampleTrack } from "../companion-clip-v2/track.ts";
import { recompileStudioAsset } from "./asset.ts";
import type { StudioAsset } from "./asset.ts";
import type { GizmoBinding } from "./gizmo.ts";
import { captureFixture } from "./capture-fixture.test.ts";
import { createWorkspaceCaptureEvaluator } from "./workspace-capture.ts";
import { deferred, fixture } from "./workspace-fixture.test.ts";
import type { StudioBridge } from "./bridge.ts";

function sampleHipsPosition(asset: StudioAsset, totalSec: number): [number, number, number] {
  const inputs = { anchor: () => ({ position: [0, 1, 0] as const, rotation: [0, 0, 0, 1] as const }) };
  const { sources } = engine.createPlayback(asset.program).eval(totalSec, inputs, { scrub: true });
  for (const source of sources) {
    for (const track of source.tracks) {
      const channel = sampleTrack(track, {});
      if (channel?.kind === "hips") return [...channel.position];
    }
  }
  return [0, 1, 0];
}

function wireCaptureWorkspace(f: Awaited<ReturnType<typeof fixture>>, cf: ReturnType<typeof captureFixture>, t: { after(fn: () => void): void }) {
  const doc = globalThis.document as unknown as { createElement(tag: string): unknown };
  const originalCreateElement = doc.createElement;
  doc.createElement = (tag: string) => (tag === "canvas" ? cf.doc.createElement(tag) : originalCreateElement.call(doc, tag));
  t.after(() => { doc.createElement = originalCreateElement; });

  let selectedBone: string | null = null;
  let attachedGizmo: { binding: GizmoBinding; target: unknown } | null = null;
  let evaluatedPose: { asset: StudioAsset; total: number; hips: [number, number, number] } | null = null;
  const poseSamples: { asset: StudioAsset; total: number; hips: [number, number, number] }[] = [];
  const playingHistory: boolean[] = [];
  const gizmoHistory: ({ binding: GizmoBinding; target: unknown } | null)[] = [];
  const bannerDeferred = deferred<string>();

  const originalBanner = f.S.showBanner;
  f.S.showBanner = (text, options) => {
    originalBanner(text, options);
    if (options?.error) bannerDeferred.resolve(text);
  };
  f.S.setPlaying = (on: boolean) => {
    playingHistory.push(on);
    f.state.playing = on;
    f.workspace.time();
  };
  f.S.evaluateCurrentPose = () => {
    const item = f.S.getSelectedItem();
    if (item?.kind === "clip-v2" && item.v2Asset) {
      f.S.stage?.applyClipV2?.(f.workspace.getPreviewAsset?.(item) || item.v2Asset, f.state.v2Total, 0);
    }
  };
  f.S.stage = {
    getCaptureInputs: () => cf.input,
    getSelectedAuthorBone: () => selectedBone,
    selectAuthorBone(name: string | null) {
      // Match dashboard-companion-rig-studio-stage-gizmos.js: selecting or clearing a bone resets authorStage.
      attachedGizmo = null;
      selectedBone = name;
      return true;
    },
    setAuthorGizmo(binding, target) {
      if (binding) selectedBone = null;
      if (!binding && selectedBone) return;
      attachedGizmo = binding ? { binding, target } : null;
      gizmoHistory.push(attachedGizmo);
    },
    applyClipV2(asset, total) {
      const sample = { asset, total, hips: sampleHipsPosition(asset, total) };
      evaluatedPose = sample;
      poseSamples.push(sample);
      // Evaluating a pose detaches stale cue gizmos until workspace pose() rebinds them.
      if (asset === f.get().v2Asset) attachedGizmo = null;
    },
    getAuthorBasis: () => ({ rotation: [0, 0, 0, 1] }),
    getAuthorEdit: () => ({ kind: "world-delta", delta: [0.1, 0, 0] }),
  };

  return {
    bannerPromise: bannerDeferred.promise,
    getSelectedBone: () => selectedBone,
    getAttachedGizmo: () => attachedGizmo,
    getEvaluatedPose: () => evaluatedPose,
    poseSamples,
    playingHistory,
    gizmoHistory,
  };
}

test("mid-capture render failure restores transforms, dirty draft, pose, cue gizmo attachment, playhead, and playback", async t => {
  const f = await fixture();
  const cf = captureFixture();
  const w = wireCaptureWorkspace(f, cf, t);

  const item = f.get();
  const raw = JSON.stringify({
    schema: "ws-companion-clip/v2",
    key: "hips",
    dur: 2,
    loop: [0, 2],
    steps: [
      ["at", 0], ["mark", "keep"], ["hips", ["pos_of", "hips"], { offset: [0, 0, 0] }],
      ["at", 0.5], ["hips", ["pos_of", "hips"], { offset: [0.5, 0.25, -0.2] }],
    ],
  });
  const committedDoc = engine.validateClipV2(raw).document;
  item.v2Asset = recompileStudioAsset(item.v2Asset!, committedDoc);
  item.clip = item.v2Asset.document;
  f.history.recordSavedItem(item);
  const committedAsset = item.v2Asset;
  const committedSnapshot = JSON.stringify(item.clip);

  f.state.playTime = 0.4;
  f.state.v2Total = 14.4;
  f.state.playing = false;
  f.workspace.selection();

  // Create a dirty draft pose without committing it (Auto-Key OFF).
  f.workspace.gizmoState(true);
  f.workspace.gizmoMove();
  f.workspace.gizmoState(false);
  f.workspace.pose();

  const draftAsset = f.workspace.getPreviewAsset!(item);
  assert.ok(draftAsset && draftAsset !== committedAsset, "dirty draft compiles a separate preview asset");
  assert.equal(f.workspace.getDraftPoseState!().dirty, true);
  assert.equal(f.workspace.getDraftPoseState!().draft_at_s, 0.4);
  assert.deepEqual(w.getEvaluatedPose()?.hips, [0.1, 1, 0]);
  const gizmoBefore = w.getAttachedGizmo();
  assert.ok(gizmoBefore, "cue gizmo attached before capture");
  // pose() binds against the live draft document, where at=0.4 created stepIndex 4.
  assert.equal(gizmoBefore.binding.stepIndex, 4);

  cf.fail(3);
  w.poseSamples.length = 0;
  w.gizmoHistory.length = 0;
  w.playingHistory.length = 0;

  f.event().emit("studio-capture", {
    capture_id: "i5-mid-fail",
    issued_ms: Date.now(),
    frames: 3,
    view: "front_side",
    hide_props: true,
  });

  const banner = await w.bannerPromise;
  assert.match(banner, /render failed/);
  assert.equal(cf.renders, 3);
  assert.equal(cf.raycasts, 1);
  assert.equal(cf.allocated, 1);
  assert.equal(cf.disposed, 1);

  // Transforms (renderer, camera, orbit, prop/helper visibility, and evaluated rig pose).
  cf.restored();
  assert.equal(w.poseSamples.length, 3, "two committed frames evaluated before failure, then one restore evaluation");
  assert.equal(w.poseSamples[0]!.asset, committedAsset);
  assert.equal(w.poseSamples[0]!.total, 0);
  assert.deepEqual(w.poseSamples[0]!.hips, [0, 1, 0]);
  assert.equal(w.poseSamples[1]!.asset, committedAsset);
  assert.equal(w.poseSamples[1]!.total, 0.9995);
  assert.deepEqual(w.poseSamples[1]!.hips, [0.5, 1.25, -0.2]);

  // Pose restored to the dirty draft at v2Total, not the committed frame.
  assert.equal(w.getEvaluatedPose()?.asset, draftAsset);
  assert.equal(w.getEvaluatedPose()?.total, 14.4);
  assert.deepEqual(w.getEvaluatedPose()?.hips, [0.1, 1, 0]);

  // Dirty draft preserved intact and committed clip untouched.
  const draftState = f.workspace.getDraftPoseState!();
  assert.equal(draftState.dirty, true);
  assert.equal(draftState.draft_at_s, 0.4);
  assert.ok(draftState.deltas.length > 0);
  assert.equal(f.workspace.getPreviewAsset!(item), draftAsset);
  assert.equal(JSON.stringify(item.clip), committedSnapshot);

  // Cue gizmo attachment restored via workspace pose() hook.
  assert.deepEqual(w.getAttachedGizmo()?.binding, gizmoBefore.binding);
  assert.ok(w.gizmoHistory.length >= 1, "pose() re-attached gizmo after capture failure");

  // Playhead and playback state restored.
  assert.equal(f.state.playTime, 0.4);
  assert.equal(f.state.v2Total, 14.4);
  assert.equal(f.state.playing, false);
  assert.deepEqual(w.playingHistory, [false, false]);
});

test("mid-capture render failure restores active playback, playhead, transforms, and bone gizmo attachment", async t => {
  const f = await fixture();
  const cf = captureFixture();
  const w = wireCaptureWorkspace(f, cf, t);

  f.state.playTime = 0.4;
  f.state.v2Total = 14.4;
  f.state.playing = true;
  f.S.stage!.selectAuthorBone!("head");
  f.S.evaluateCurrentPose();

  assert.equal(w.getSelectedBone(), "head");
  assert.equal(f.state.playing, true);

  cf.fail(3);
  w.poseSamples.length = 0;
  w.playingHistory.length = 0;

  f.event().emit("studio-capture", {
    capture_id: "i5-playing-fail",
    issued_ms: Date.now(),
    frames: 3,
    view: "front_side",
    hide_props: true,
  });

  const banner = await w.bannerPromise;
  assert.match(banner, /render failed/);
  cf.restored();

  assert.equal(f.state.playing, true, "playback resumed after capture failure");
  assert.deepEqual(w.playingHistory, [false, true]);
  assert.equal(f.state.playTime, 0.4);
  assert.equal(f.state.v2Total, 14.4);
  assert.equal(w.getSelectedBone(), "head", "selected bone gizmo restored");
  assert.equal(w.getEvaluatedPose()?.asset, f.get().v2Asset);
  assert.equal(w.getEvaluatedPose()?.total, 14.4);
});

test("createWorkspaceCaptureEvaluator returns undefined when no stage or evaluable clip exists", () => {
  const bridge = { getSelectedItem: () => null, stage: undefined } as unknown as StudioBridge;
  assert.equal(createWorkspaceCaptureEvaluator(bridge, { refresh() {}, pose() {} }), undefined);
});
