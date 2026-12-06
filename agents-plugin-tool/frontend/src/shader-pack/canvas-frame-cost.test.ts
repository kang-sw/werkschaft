import assert from "node:assert/strict";
import test from "node:test";
import { canvasFrameCost } from "./canvas-frame-cost.ts";
import { createPackHost } from "../companion-stage/pack-host.ts";
import { palette } from "../companion-stage/palette.ts";
import type { Frame } from "../companion-stage/renderer.ts";
import { pack } from "./testing/engine-fixtures.ts";
import { recordingSkyGL } from "./testing/sky-gl.ts";

type Probe = { __wsShaderPackFrameCost(ms: number): void };

test("canvas cost hook is private, replaceable on remount and sanitizes invalid costs", () => {
  const canvas = {} as HTMLCanvasElement & Probe, read = canvasFrameCost(canvas);
  const descriptor = Object.getOwnPropertyDescriptor(canvas, "__wsShaderPackFrameCost")!;
  assert.equal(descriptor.enumerable, false);
  assert.equal(descriptor.configurable, true);
  assert.equal(read(), 0);
  canvas.__wsShaderPackFrameCost(250); assert.equal(read(), 250);
  for (const cost of [-1, NaN, Infinity]) { canvas.__wsShaderPackFrameCost(cost); assert.equal(read(), 0); }
  const next = canvasFrameCost(canvas);
  canvas.__wsShaderPackFrameCost(300); assert.equal(next(), 300); assert.equal(read(), 0);
});

test("Left lazy pack host forwards injected costs and recovers after clearing them", async () => {
  const canvas = {} as HTMLCanvasElement & Probe, frameCostHook = canvasFrameCost(canvas);
  const r = recordingSkyGL(), events: string[] = [], fallbacks: boolean[] = [];
  const state: Frame = { w: 320, h: 180, dpr: 1, y: 0, rows: 180,
    win: [320, 180, 0, 0], projection: [0, 0, 0, 0], time: 0, timeOfDay: 12, tp: palette(12) };
  const host = createPackHost(state, on => fallbacks.push(on), event => events.push(event.type), frameCostHook);
  try {
    const loaded = host.setShaderPack(pack({ slots: ["companionStage"] }));
    canvas.__wsShaderPackFrameCost(250);
    host.ensure(r.gl); assert.equal((await loaded)?.ok, true);
    for (let i = 0; i < 3; i++) { state.time += .04; host.render(); }
    assert.equal(host.quarantined(), true);
    assert.ok(events.includes("quarantine")); assert.equal(fallbacks.at(-1), true);
    canvas.__wsShaderPackFrameCost(0); host.clearQuarantine();
    assert.equal(host.quarantined(), false); assert.equal(fallbacks.at(-1), false);
    state.time += .04; assert.equal(host.render(), true);
  } finally { host.dispose(); }
});
