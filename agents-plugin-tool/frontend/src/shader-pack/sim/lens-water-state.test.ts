import assert from "node:assert/strict";
import test from "node:test";
import { createBreachState, cameraFor, zoneOf, LENS_R, EMERGE_DECAY, PLUNGE_DECAY, ACTIVE_EPS, ZONES } from "./lens-water-state.ts";
import type { BreachOutput } from "./lens-water-state.ts";
// @ts-expect-error The independent ESM numerical reference has no declarations.
import * as reference from "../../../../../ai-docs/assets/mockups/261206/midwater-breach/midwater-breach-state.js";

function comparable(u: BreachOutput): BreachOutput {
  return { breach: u.breach, timers: u.timers, camera: u.camera, camY: u.camY, zone: u.zone };
}

test("breach constants, camera and zones retain exact reference values", () => {
  for (const [key, value] of Object.entries({ LENS_R, EMERGE_DECAY, PLUNGE_DECAY, ACTIVE_EPS, ZONES })) {
    assert.deepEqual(value, reference[key]);
  }
  for (const y of [-5, -1.6, -0.5, -0.01, 0, 0.5, 1, 5, 10]) {
    assert.deepEqual(cameraFor(y), reference.cameraFor(y));
    assert.equal(zoneOf(y), reference.zoneOf(y));
  }
});

test("scripted emerge, plunge, re-emerge and paused crossings match every reference snapshot", () => {
  for (const options of [{}, { emergeDecay: 0.5, plungeDecay: 4 }]) {
    const a = createBreachState(options), b = reference.createBreachState(options);
    const script: Array<[number, number]> = [
      [0, 0], [0.08, 0.03], [0.16, 0.25], [0.2, 0.03], [0.28, 0.03], [0.8, 0.03],
      [0.8, 0.2], [0.1, 0.03], [0.2, 0.03], [0.1, 0], [0.4, 0],
      [0.6, 0.5], [0.6, -1], [0, 0.25], [0.18, 0.01], [0.28, 0.016],
    ];
    for (let k = 0; k < 200; k++) script.push([0.8, 1 / 30]);
    for (const [elevation, dt] of script) {
      const expected = b.update(elevation, dt);
      const actual = a.update(reference.camYFromElevation(elevation), dt);
      assert.deepEqual(comparable(actual), comparable(expected));
      assert.equal(a.isActive(), b.isActive());
      assert.equal(a.events, b.events);
    }
    assert.ok(a.events >= 7);
    assert.deepEqual(comparable(a.reset(reference.camYFromElevation(0.18))), comparable(b.reset(0.18)));
    assert.equal(a.events, b.events);
    assert.deepEqual(comparable(a.update(reference.camYFromElevation(0.5), 0.03)), comparable(b.update(0.5, 0.03)));
  }
});

test("pose defaults, amplitudes and velocities match the reference; output arrays are reused", () => {
  const a = createBreachState(), b = reference.createBreachState();
  const output = a.snapshot(), arrays = [output.breach, output.timers, output.camera];
  for (const elevation of [0, 0.18, 0.6, 1]) for (const age of [0, 0.4, 1.5, 3.5]) {
    const pose = { emergeAge: age, plungeAge: age / 2, emergeAmp: 0.7, plungeAmp: 0.4, vel: -2 };
    assert.deepEqual(comparable(a.pose({ camY: reference.camYFromElevation(elevation), ...pose })),
      comparable(b.pose({ elevation, ...pose })));
    assert.equal(a.isActive(), b.isActive());
  }
  assert.deepEqual(comparable(a.pose()), comparable(b.pose()));
  assert.equal(a.snapshot(), output);
  assert.equal(a.snapshot().breach, arrays[0]);
  assert.equal(a.snapshot().timers, arrays[1]);
  assert.equal(a.snapshot().camera, arrays[2]);
});

test("saved breach state restores the exact continuation including seeds and cross-damping", () => {
  const a = createBreachState(), b = createBreachState();
  a.update(-1, 0); a.update(0.3, 0.04); a.update(0.5, 0.06); a.update(-0.1, 0.04);
  b.restore(a.save());
  for (const [y, dt] of [[0.2, 0.05], [0.3, 0.04], [-0.1, 0], [1, 0.03]] as const) {
    assert.deepEqual(a.update(y, dt), b.update(y, dt));
    assert.equal(a.events, b.events);
  }
});
