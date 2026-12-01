import assert from "node:assert/strict";
import test from "node:test";
import { DEFAULT_PRESETS, TOD_ANCHORS, clonePreset, sampleTod, sunDirection, lightingSnapshot } from "./tod.ts";
import type { Vector3 } from "./three-types.ts";

function sun(hour: number) {
  const v = { x: 0, y: 0, z: 0, set(x: number,y: number,z: number) { Object.assign(this,{ x,y,z }); return this; }, normalize() { return this; } };
  sunDirection(sampleTod("auto", hour).preset, v as Vector3);
  return v;
}
test("auto traverses all 24 local hours continuously and repeats at midnight", () => {
  const keys = Object.keys(DEFAULT_PRESETS.day) as (keyof typeof DEFAULT_PRESETS.day)[];
  for (let h = 0; h <= 24; h += 1 / 60) {
    const a = sampleTod("auto", h - 1e-6).preset, b = sampleTod("auto", h + 1e-6).preset;
    for (const key of keys) {
      if (key === "sunAz") continue; // azimuth wraps; compare directions below
      const av = a[key], bv = b[key];
      if (typeof av === "number" && typeof bv === "number") assert.ok(Math.abs(av - bv) < 1e-4, key + " at " + h);
      if (Array.isArray(av) && Array.isArray(bv)) for (let i = 0; i < 3; i++) assert.ok(Math.abs(av[i]! - bv[i]!) < 1e-4);
    }
    const x = sun(h - 1e-6), y = sun(h + 1e-6);
    assert.ok(Math.hypot(x.x-y.x,x.y-y.y,x.z-y.z) < 1e-5);
  }
  assert.deepEqual(sampleTod("auto", 0), sampleTod("auto", 24));
  assert.deepEqual(sampleTod("auto", -1), sampleTod("auto", 23));
});
test("auto reaches capture presets at their anchor hours; manual locks ignore the clock", () => {
  for (const mode of ["day","golden","blue"] as const) {
    const p = sampleTod("auto", TOD_ANCHORS[mode]).preset;
    assert.equal(p.sunEl, DEFAULT_PRESETS[mode].sunEl);
    assert.deepEqual(p.zenith, DEFAULT_PRESETS[mode].zenith);
    for (const hour of [0,6,12,19.1,24,NaN]) {
      const locked = sampleTod(mode,hour).preset;
      assert.equal(locked.sunEl, DEFAULT_PRESETS[mode].sunEl);
      assert.deepEqual(locked.sunColor, DEFAULT_PRESETS[mode].sunColor);
    }
  }
  const out = clonePreset(DEFAULT_PRESETS.day);
  assert.equal(sampleTod("auto", 18, DEFAULT_PRESETS, out).preset, out);
  assert.deepEqual(DEFAULT_PRESETS.day.zenith, [0.09,0.33,0.84], "sampling does not mutate presets");
});
test("lighting clamps blue-hour floors, daylight ceilings, and corrupt inputs; studio positions stay finite", () => {
  for (const preset of [DEFAULT_PRESETS.blue, DEFAULT_PRESETS.day]) {
    for (const factor of [0, 1, 1e12, NaN, Infinity, -Infinity]) {
      const p = clonePreset(preset);
      p.sunI = p.ambSkyI = p.ambGroundI = p.glowI = factor;
      const output = lightingSnapshot({ preset: p, sun: { x: factor,y: factor,z: factor }, visibility: factor, lamp: { pos: {x: factor,y: factor,z: factor}, color: [NaN,Infinity,-10], intensity: factor } });
      for (const [key, lo, hi] of [["key",0.35,1.6],["fill",0.12,0.7],["rim",0.15,1.2],["hemi",0.35,1.3]] as const) {
        assert.ok(output[key].intensity >= lo && output[key].intensity <= hi, key);
      }
      for (const key of ["key","fill","rim"] as const) {
        assert.ok(output[key].pos.every(v => Number.isFinite(v) && Math.abs(v) <= 8));
        assert.ok(output[key].pos[1] >= 0.4);
        assert.ok(Number.isInteger(output[key].color));
      }
    }
  }
  const studio = lightingSnapshot({ preset: DEFAULT_PRESETS.day, sun: {x: 1,y: 0,z: 0}, visibility: 1 });
  assert.equal(studio.key.pos[0],6); assert.equal(studio.key.pos[1],1.4); assert.equal(studio.key.pos[2],0);
});
