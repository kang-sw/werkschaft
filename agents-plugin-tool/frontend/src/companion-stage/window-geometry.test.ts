import assert from "node:assert/strict";
import { test } from "node:test";
import { palette } from "./palette.ts";
import { focalLength, horizon, projection, scrollLock } from "./window-geometry.ts";

test("scroll lock tracks the distance from the bottom within the aperture", () => {
  assert.deepEqual(scrollLock(1228, 428, 800, 240), { distance: 0, elevation: 0 });
  assert.deepEqual(scrollLock(1228, 428, 656, 240), { distance: 144, elevation: 0.6 });
  assert.deepEqual(scrollLock(1228, 428, 320, 240), { distance: 480, elevation: 1 });
  assert.deepEqual(scrollLock(1228, 428, 880, 240), { distance: 0, elevation: 0 });
  assert.deepEqual(scrollLock(1228, 428, 0, 0), { distance: 800, elevation: 0 });
});

test("asymmetric window projection inverts viewQ and slides one pixel per scroll pixel", () => {
  const width = 307.2, height = 218.4, apertureWidth = 307, apertureHeight = 218.5;
  const dx = 1.2, dy = -0.8, z = 8, tilt = 0.13, distance = 98.5;
  const [sx, sy, ox, oy] = projection(width, height, apertureWidth, apertureHeight, distance);
  const x = (sx * dx / z + ox + 1) * width / 2;
  const y = (sy * (dy / z + tilt / focalLength) + oy + 1) * height / 2;
  assert.ok(Math.abs((x - apertureWidth / 2) / apertureHeight - focalLength * dx / z) < 1e-12);
  assert.ok(Math.abs((y - distance) / apertureHeight - horizon - tilt - focalLength * dy / z) < 1e-12);
  const [, , , oy2] = projection(width, height, apertureWidth, apertureHeight, distance + 1);
  assert.ok(Math.abs((oy2 - oy) * height / 2 - 1) < 1e-12);
});

test("palette wraps local hours and transitions between the sun and moon", () => {
  const day = palette(12), night = palette(23);
  assert.deepEqual(night, palette(-1));
  assert.deepEqual(day, palette(36));
  assert.equal(day.night, 0);
  assert.equal(night.night, 1);
  assert.ok(day.sunCol[0] > 1 && day.sunDir[1] > 0);
  assert.ok(night.moonCol[0] > 0 && night.moonDir[1] > 0);
  assert.ok(palette(6.5).mist > day.mist);
  assert.ok(Math.abs(palette(23.999).zen[0] - palette(0).zen[0]) < 1e-12);
});
