import { test } from "node:test";
import assert from "node:assert/strict";
import { validateMixerState } from "./mixer-state.ts";
import { createLiveSignals } from "./live-signals.ts";
import type { StateMachineEvent } from "./types.ts";
const catalog = { clips: [], expressions: [] };
test("breakout and reflex normalize without strikes", () => {
  const good = { breakout: { mode: "bleed", seq: 2, target: "rail", reason: "alert", durationMs: 500 }, reflex: { blink: "off", saccade: "on" } };
  assert.deepEqual(validateMixerState(good, catalog), { ok: true, state: good, warnings: [] });
  for (const breakout of [{ mode: "bad", seq: 1 }, { mode: "roam", seq: 1.5 }, { mode: "roam", seq: Infinity }]) {
    const result = validateMixerState({ breakout }, catalog);
    assert.ok(result.ok); if (!result.ok) return;
    assert.deepEqual(result.state, {}); assert.ok(result.warnings.length);
  }
  for (const [durationMs, expected] of [[0, 250], [20000, 10000], [Infinity, undefined]]) {
    const result = validateMixerState({ breakout: { mode: "docked", seq: 0, durationMs, target: 1, reason: false } }, catalog);
    assert.ok(result.ok); if (!result.ok) return;
    assert.deepEqual(result.state, { breakout: { mode: "docked", seq: 0, ...(expected === undefined ? {} : { durationMs: expected }) } });
  }
  for (const reflex of [null, [], "off", { blink: "bad", saccade: 1, unknown: "auto" }]) {
    const result = validateMixerState({ reflex }, catalog);
    assert.ok(result.ok); if (!result.ok) return;
    assert.deepEqual(result.state, typeof reflex === "object" && reflex !== null && !Array.isArray(reflex) ? { reflex: {} } : {});
    assert.ok(result.warnings.length);
  }
});
test("live pointer preserves validated knock", () => {
  const events: StateMachineEvent[] = [];
  const live = createLiveSignals(ev => events.push(ev), () => 1);
  const knock = { kind: "annoyed_tap", count: 3, dirX: -0.5, dirY: 1 };
  live.report("pointer", { action: "poke", knock });
  assert.deepEqual(events[0], { kind: "ui:pointer", atMs: 1, payload: { hover: "stage", action: "poke", knock } });
});
