import assert from "node:assert/strict";
import test from "node:test";
import { PassLifecycle } from "./lifecycle.ts";
import { SignalBank } from "./signals.ts";
import type { PassType } from "./manifest-types.ts";

const bank = (): SignalBank => new SignalBank({
  schema: "ws-shader-pack/v1", id: "lifecycle-test", name: "Lifecycle", slots: ["gallery"],
  passes: [{ id: "out", type: "composite", frag: "out.glsl" }],
}, ["pulse"]);

test("snapshot transfer keeps cooldown and last successful watch baseline without aliasing", () => {
  const a = bank(), b = bank(), spec = { mode: "on-change" as const, watch: [{ var: "uAltitude", epsilon: .1 }], cooldownMs: 50 };
  const old = new PassLifecycle(a, "bake", spec), next = new PassLifecycle(b, "bake", spec);
  a.set("uAltitude", .25); old.markRan(100);
  const saved = old.snapshot(); next.restore(saved); saved.baseline[0] = 100;
  b.set("uAltitude", .5); assert.equal(next.shouldRun(120), false); assert.equal(next.shouldRun(150), true);
});

test("default once passes run initially and after explicit host invalidation", () => {
  for (const type of ["init", "bake", "tiled"] as const) {
    const state = new PassLifecycle(bank(), type);
    assert.equal(state.mode, "once"); assert.equal(state.shouldRun(0), true);
    state.markRan(0); assert.equal(state.shouldRun(1000), false);
    state.invalidate(); assert.equal(state.shouldRun(1000), true);
    state.markRan(1000); assert.equal(state.shouldRun(2000), false);
  }
  for (const type of ["buffer", "mesh", "sim", "ws-sky", "ws-precip", "composite"] as PassType[]) {
    const state = new PassLifecycle(bank(), type);
    state.markRan(0); assert.equal(state.shouldRun(1), true);
  }
});

test("false when prevents every GL call, defers once and retains invalidation", () => {
  const inputs = bank();
  const state = new PassLifecycle(inputs, "bake", { when: "uAltitude > 0" });
  const calls: string[] = [];
  const gl = { bindFramebuffer: () => calls.push("bind"), clear: () => calls.push("clear"), drawArrays: () => calls.push("draw") };
  const draw = (now: number): void => {
    if (!state.shouldRun(now)) return;
    gl.bindFramebuffer(); gl.clear(); gl.drawArrays(); state.markRan(now);
  };
  draw(0); assert.deepEqual(calls, []);
  inputs.set("uAltitude", 1); draw(1); assert.deepEqual(calls, ["bind", "clear", "draw"]);
  calls.length = 0; inputs.set("uAltitude", 0); state.invalidate(); draw(2);
  assert.deepEqual(calls, []);
  inputs.set("uAltitude", 1); draw(3); assert.equal(calls.length, 3);
});

test("on-change compares epsilon against last successful run, not last sampled frame", () => {
  const inputs = bank(), state = new PassLifecycle(inputs, "buffer", {
    mode: "on-change", watch: [{ var: "uAltitude", epsilon: 0.125 }, { var: "wetness" }],
  });
  assert.equal(state.shouldRun(0), true); state.markRan(0);
  inputs.set("uAltitude", 0.0625); assert.equal(state.shouldRun(10), false);
  inputs.set("uAltitude", 0.125); assert.equal(state.shouldRun(20), false);
  inputs.set("uAltitude", 0.1875); assert.equal(state.shouldRun(30), true); state.markRan(30);
  inputs.set("uAltitude", 0.125); assert.equal(state.shouldRun(40), false);
  inputs.set("wetness", 0.00001); assert.equal(state.shouldRun(50), true);
});

test("cooldown defers changed values and latches invalidateOn pulses through a false when", () => {
  const inputs = bank(), state = new PassLifecycle(inputs, "buffer", {
    mode: "on-change", watch: [{ var: "uAltitude" }], cooldownMs: 100, invalidateOn: ["pulse"], when: "!dragging",
  });
  state.markRan(0); inputs.set("uAltitude", 1);
  assert.equal(state.shouldRun(99), false); assert.equal(state.shouldRun(100), true); state.markRan(100);
  inputs.set("dragging", 1); inputs.set("pulse", 1); assert.equal(state.shouldRun(110), false);
  inputs.set("pulse", 0); inputs.set("dragging", 0);
  assert.equal(state.shouldRun(199), false); assert.equal(state.shouldRun(200), true);
  state.markRan(200); assert.equal(state.shouldRun(300), false);
  inputs.set("pulse", 1); assert.equal(state.shouldRun(301), true);
  state.markRan(301); assert.equal(state.shouldRun(401), true); // truthiness, not edge semantics
});

test("interval waits from last run, combines cooldown, and supports host invalidation", () => {
  const state = new PassLifecycle(bank(), "buffer", { mode: "interval", intervalMs: 100, cooldownMs: 150 });
  assert.equal(state.shouldRun(20), true); state.markRan(20);
  assert.equal(state.shouldRun(119), false); assert.equal(state.shouldRun(120), false);
  assert.equal(state.shouldRun(169), false); assert.equal(state.shouldRun(170), true); state.markRan(170);
  state.invalidate(); assert.equal(state.shouldRun(319), false); assert.equal(state.shouldRun(320), true);
  state.markRan(320); assert.equal(state.shouldRun(1000), true);
  state.markRan(1000); assert.equal(state.shouldRun(1001), false); // no catch-up burst
  assert.equal(state.shouldRun(NaN), false);
});

test("invalidateOn alone drives on-change and can rerun an explicit once pass", () => {
  const inputs = bank();
  for (const mode of ["once", "on-change"] as const) {
    const state = new PassLifecycle(inputs, "buffer", { mode, invalidateOn: ["pulse"] });
    state.markRan(0); assert.equal(state.shouldRun(1), false);
    inputs.set("pulse", 1); assert.equal(state.shouldRun(2), true); state.markRan(2);
    inputs.set("pulse", 0); assert.equal(state.shouldRun(3), false);
  }
});
