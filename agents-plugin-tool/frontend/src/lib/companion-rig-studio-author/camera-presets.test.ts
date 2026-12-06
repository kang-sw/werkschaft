import assert from "node:assert/strict";
import { test } from "node:test";
import { cameraPresetView } from "./camera-presets.ts";
import type { CameraPreset, HumanoidFramingPoints, StudioPoint } from "./camera-presets.ts";

const model: HumanoidFramingPoints = {
  min: [-.8, -.2, -.2], max: [.9, 1.8, .4], hips: [0, .8, 0], chest: [.1, 1.2, .1],
  head: [.1, 1.6, .1], leftHand: [.7, 1.1, .3], rightHand: [-.6, 1.3, .2],
};
const presets: CameraPreset[] = ["full", "upper", "face", "lhand", "rhand"];

test("framing presets use the current humanoid landmarks, with tighter face and hand views", () => {
  const views = presets.map(preset => cameraPresetView(preset, model, 1.5));
  views[0]!.target.forEach((n, i) => assert.ok(Math.abs(n - [.05, .8, .1][i]!) < 1e-10));
  assert.deepEqual(views[3]!.target, model.leftHand);
  assert.deepEqual(views[4]!.target, model.rightHand);
  assert.equal(views[2]!.target[0], model.head![0]);
  const distance = (i: number) => views[i]!.position[2] - views[i]!.target[2];
  assert.ok(distance(0) > distance(1)); assert.ok(distance(1) > distance(2));
  for (const [i, view] of views.entries()) assert.equal(view.preset, presets[i]);
});

test("full-body bounds fit both axes in portrait and landscape, including model depth", () => {
  for (const aspect of [.3, 1, 2.5]) {
    const view = cameraPresetView("full", model, aspect);
    const tan = Math.tan(26 * Math.PI / 360);
    for (const x of [model.min![0], model.max![0]]) for (const y of [model.min![1], model.max![1]]) for (const z of [model.min![2], model.max![2]]) {
      const depth = view.position[2] - z;
      assert.ok(Math.abs(x - view.target[0]) < depth * tan * aspect);
      assert.ok(Math.abs(y - view.target[1]) < depth * tan);
    }
  }
});

test("translated and scaled model framing is equivariant", () => {
  const shift: StudioPoint = [4, -3, 2], scale = 2;
  const moved = Object.fromEntries(Object.entries(model).map(([key, value]) => [key, (value as StudioPoint).map((n, i) => n * scale + shift[i]!)]));
  for (const preset of presets) {
    const before = cameraPresetView(preset, model), after = cameraPresetView(preset, moved);
    for (const key of ["target", "position"] as const) before[key].forEach((n, i) => assert.ok(Math.abs(after[key][i]! - (n * scale + shift[i]!)) < 1e-10));
  }
});

test("optional bones, empty/degenerate bounds and invalid projection values fall back to finite views", () => {
  for (const points of [{}, { min: [0, 0, 0], max: [0, 0, 0] }, { min: [NaN, 0, 0], max: [-1, -2, -3] }, { head: [4, 8, 2], hips: [4, 7, 2] }] as HumanoidFramingPoints[]) {
    for (const preset of presets) {
      const view = cameraPresetView(preset, points, NaN, Infinity);
      assert.ok([...view.position, ...view.target].every(Number.isFinite));
      assert.ok(view.position[2] > view.target[2]);
    }
  }
  const view = cameraPresetView("full", { head: [4, 8, 2], hips: [4, 7, 2] });
  assert.equal(view.target[0], 4); assert.equal(view.target[2], 2);
});

test("full-body framing reserves toolbar space above the visible model", () => {
  for (const ratio of [.2, .4, .65]) {
    const view = cameraPresetView("full", model, 1.5, 26, ratio);
    const tangent = Math.tan(26 * Math.PI / 360), nearDepth = view.position[2] - model.max![2];
    const top = (1 - (model.max![1] - view.target[1]) / (nearDepth * tangent)) / 2;
    const bottom = (1 - (model.min![1] - view.target[1]) / (nearDepth * tangent)) / 2;
    assert.ok(top >= ratio, `top ${top} must clear toolbar ${ratio}`);
    assert.ok(bottom <= 1);
  }
});

test("camera fits expose ephemeral region extents for all orthographic pane axes", () => {
  const full = cameraPresetView("full", model);
  assert.equal(full.region!.length, 3);
  // Bounds subtraction rounds (e.g. .9 - -.8); pin each physical extent.
  full.region!.forEach((n, i) => assert.ok(Math.abs(n - [1.7, 2, .6][i]!) < 1e-12));
  const face = cameraPresetView("face", model);
  assert.deepEqual(face.region, [.38, .46, .3]);
  assert.ok(face.region!.every(n => n > 0));
});

test("region center stays on the fitted box when the toolbar reserve shifts the target", () => {
  for (const inset of [0, .25, .5]) {
    const view = cameraPresetView("full", model, 4 / 3, 26, inset);
    // The box regionCenter +- region/2 is the model bounds for the full preset.
    for (const i of [0, 1, 2]) {
      assert.ok(Math.abs(view.regionCenter![i]! - view.region![i]! / 2 - model.min![i]!) < 1e-12);
      assert.ok(Math.abs(view.regionCenter![i]! + view.region![i]! / 2 - model.max![i]!) < 1e-12);
    }
    assert.equal(view.regionCenter![0], view.target[0]);
    assert.equal(view.regionCenter![2], view.target[2]);
    if (inset === 0) assert.equal(view.regionCenter![1], view.target[1]);
    else assert.ok(view.target[1] > view.regionCenter![1]!, `inset ${inset} shifts only the target`);
  }
});
