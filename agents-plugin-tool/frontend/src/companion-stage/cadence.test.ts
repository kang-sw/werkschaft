import assert from "node:assert/strict";
import test from "node:test";
import { dueSlot } from "./cadence.ts";

function simulate(fps: number, seconds: number, stallAt = -1) {
  const interval = 1000 / fps, step = 1000 / 60;
  let slot = 0, draws = 0, rendered = 0;
  for (let i = 1; i * step <= seconds * 1000; i++) {
    // Rounded 60 Hz animation timestamps, as a browser reports them.
    const now = Math.round(i * step * 10) / 10 + (i === stallAt ? 5000 : 0);
    const next = dueSlot(slot, now, interval);
    if (next !== null) { slot = next; draws++; rendered = now; }
    if (i === stallAt) break;
  }
  return { draws, slot, rendered };
}

test("rounded 60Hz timestamps keep the 30 and 6 FPS cadence", () => {
  const active = simulate(30, 10).draws, idle = simulate(6, 10).draws;
  assert.ok(active >= 299 && active <= 300, String(active));
  assert.ok(idle >= 59 && idle <= 60, String(idle));
});

test("invalid intervals, non-finite timestamps and backward clocks never draw or poison the slot", () => {
  for (const interval of [0, -1, NaN, Infinity]) assert.equal(dueSlot(0, 100, interval), null, String(interval));
  for (const now of [NaN, Infinity, -Infinity]) {
    assert.equal(dueSlot(0, now, 1000 / 30), null, String(now));
    assert.equal(dueSlot(-Infinity, now, 1000 / 30), null, String(now));
  }
  assert.equal(dueSlot(1000, 900, 1000 / 30), null, "backward timestamp");
  assert.equal(dueSlot(1000, 1000, 1000 / 30), null, "same timestamp");
});

test("a stalled frame skips missed slots without a catch-up burst", () => {
  const stalled = simulate(30, 10, 60);
  assert.ok(stalled.slot > 5000 && stalled.slot <= stalled.rendered + 1);
  assert.equal(dueSlot(stalled.slot, stalled.rendered + 1, 1000 / 30), null);
  assert.equal(dueSlot(-Infinity, 12, 1000 / 30), 12);
});
