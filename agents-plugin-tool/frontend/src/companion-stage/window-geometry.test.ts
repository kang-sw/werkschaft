import assert from "node:assert/strict";
import { test } from "node:test";
import { palette } from "./palette.ts";
import { PANORAMA_ASPECT, focalLength, frameHeight, horizon, isFixedWindowMode, projection, scrollElevation, scrollLock, toWindowMode } from "./window-geometry.ts";

test("scroll lock tracks the distance from the bottom within the aperture", () => {
  assert.deepEqual(scrollLock(1228, 428, 800, 240), { distance: 0, elevation: 0 });
  assert.deepEqual(scrollLock(1228, 428, 656, 240), { distance: 144, elevation: 0.6 });
  assert.deepEqual(scrollLock(1228, 428, 320, 240), { distance: 480, elevation: 1 });
  assert.deepEqual(scrollLock(1228, 428, 880, 240), { distance: 0, elevation: 0 });
  assert.deepEqual(scrollLock(1228, 428, 0, 0), { distance: 800, elevation: 0 });
});

test("window modes classify pinned placements and fall back to the inline bottom window", () => {
  for (const mode of ["scene-front", "menu-slot", "menu-full"]) {
    assert.equal(isFixedWindowMode(mode), true);
    assert.equal(toWindowMode(mode), mode);
  }
  for (const mode of ["bottom", "", "full", undefined, null, 3]) assert.equal(isFixedWindowMode(mode), false);
  for (const mode of ["bottom", "nope", undefined]) assert.equal(toWindowMode(mode), "bottom");
});

test("inline elevation is bit-identical to scroll lock, including elastic overscroll", () => {
  for (const [sh, ch] of [[1228, 428], [428, 428], [300, 428], [5000, 200]] as const) {
    for (const top of [-60, -0.5, 0, 0.25, 72, 320, 656, 800, 880, 4800, 5200]) {
      for (const aperture of [0, 1, 152, 240, 480]) {
        const lock = scrollLock(sh, ch, top, aperture), inline = scrollElevation(sh, ch, top, aperture, false);
        assert.ok(Object.is(inline.distance, lock.distance) && Object.is(inline.elevation, lock.elevation), `${sh} ${ch} ${top} ${aperture}`);
        assert.ok(Object.is(inline.offset, lock.distance));
      }
    }
  }
});

test("pinned elevation spans the whole scroll range with a fixed horizon", () => {
  // Same list as the scroll-lock case: inline saturates at 240px, pinned at 800px.
  assert.deepEqual(scrollElevation(1228, 428, 800, 240, true), { distance: 0, offset: 0, elevation: 0 });
  assert.deepEqual(scrollElevation(1228, 428, 600, 240, true), { distance: 200, offset: 0, elevation: 0.25 });
  assert.deepEqual(scrollElevation(1228, 428, 400, 240, true), { distance: 400, offset: 0, elevation: 0.5 });
  assert.deepEqual(scrollElevation(1228, 428, 0, 240, true), { distance: 800, offset: 0, elevation: 1 });
  assert.deepEqual(scrollElevation(1228, 428, 560, 240, false), { distance: 240, offset: 240, elevation: 1 });
  // Overscroll clamps to the range on both ends; the aperture never matters.
  assert.deepEqual(scrollElevation(1228, 428, -40, 0, true), { distance: 800, offset: 0, elevation: 1 });
  assert.deepEqual(scrollElevation(1228, 428, 880, 0, true), { distance: 0, offset: 0, elevation: 0 });
  // A list that does not overflow stays at the bottom of the sky.
  assert.deepEqual(scrollElevation(428, 428, 0, 240, true), { distance: 0, offset: 0, elevation: 0 });
  assert.deepEqual(scrollElevation(300, 428, -10, 240, true), { distance: 0, offset: 0, elevation: 0 });
  // Short lists swing through the full range within their few pixels of scroll.
  assert.equal(scrollElevation(438, 428, 5, 240, true).elevation, 0.5);
  const out = { distance: -1, offset: -1, elevation: -1 };
  assert.equal(scrollElevation(1228, 428, 400, 240, true, out), out, "hot paths reuse the result object");
  assert.deepEqual(out, { distance: 400, offset: 0, elevation: 0.5 });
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

test("frameHeight keeps a pinned tall panel at the panorama dock's horizontal span", () => {
  assert.equal(frameHeight(280, 898, true), 280 / PANORAMA_ASPECT);
  assert.equal(frameHeight(280, 898, false), 898, "the inline dock is unchanged");
  assert.equal(frameHeight(400, 220, true), 220, "a landscape pinned panel is unchanged");
  assert.equal(frameHeight(0, 100, true), 100);
});
