import assert from "node:assert/strict";
import { test } from "node:test";
import { frameIndex, isSnapFps, snapTime, stepFrame } from "./frame-snap.ts";

test("snap accepts only the off, 30 and 60 fps settings", () => {
  for (const fps of [0, 30, 60]) assert.ok(isSnapFps(fps));
  for (const value of [null, undefined, "30", false, -30, 24, 120, NaN]) assert.equal(isSnapFps(value), false);
});

test("free scrub snaps to the nearest grid, with Math.round half ties", () => {
  assert.equal(snapTime(.35, 30, 2), 11 / 30);
  assert.equal(frameIndex(.35, 30), 11);
  assert.notEqual(snapTime(.35, 30, 2), .35);
  assert.equal(snapTime(.35, 60, 2), .35);
  assert.equal(snapTime(.34, 30, 2), 10 / 30);
  assert.equal(snapTime(.35, 0, 2), .35);
});

test("off and snapped times clamp to clip bounds, including off-grid ends", () => {
  for (const fps of [0, 30, 60] as const) {
    assert.equal(snapTime(-1, fps, 2), 0);
    assert.equal(snapTime(10, fps, 2), 2);
    assert.equal(snapTime(1, fps, 0), 0);
  }
  assert.equal(snapTime(.35, 30, .35), .35);
});

test("frame index and stepping use 30 fps when snap is off", () => {
  for (const fps of [0, 30] as const) {
    assert.equal(frameIndex(.35, fps), 11);
    assert.equal(stepFrame(.35, 1, fps, 2), 12 / 30);
    assert.equal(stepFrame(.35, -1, fps, 2), 10 / 30);
    assert.equal(stepFrame(0, -1, fps, 2), 0);
    assert.equal(stepFrame(2, 1, fps, 2), 2);
  }
  assert.equal(stepFrame(.35, 1, 60, 2), 22 / 60);
  assert.equal(stepFrame(.35, .75, 60, 2), 22 / 60);
  assert.equal(stepFrame(.35, -1, 60, 2), 20 / 60);
  assert.equal(stepFrame(.34, 1, 30, .35), .35);
});
