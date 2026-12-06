import assert from "node:assert/strict";
import test from "node:test";
import { SignalBank } from "./signals.ts";
import { PackCadence } from "./cadence.ts";
import { PassLifecycle } from "./lifecycle.ts";
import { ENGINE_IDENTIFIERS } from "./manifest-types.ts";
import type { ShaderPackManifest, SignalSpec } from "./manifest-types.ts";

function manifest(signals: SignalSpec[] = []): ShaderPackManifest {
  return { schema: "ws-shader-pack/v1", id: "signal-test", name: "Signals", slots: ["companionStage"],
    params: { amount: { type: "float", default: 2 }, enabled: { type: "bool", default: true },
      count: { type: "int", default: 3 }, vector: { type: "vec2", default: [1, 2] } },
    signals, passes: [{ id: "sim", type: "sim", preset: "lens-water-v3" }, { id: "out", type: "composite", frag: "out.glsl" }] };
}
const near = (actual: number, expected: number, epsilon = 1e-12): void => {
  assert.ok(Math.abs(actual - expected) <= epsilon, actual + " != " + expected);
};

test("bank assigns engine order, scalar params, sim outputs, signals and epochs once", () => {
  const bank = new SignalBank(manifest([
    { name: "cross", type: "edge", input: "uAltitude", threshold: 0 },
    { name: "derived", type: "expr", expr: "amount * enabled + count + cross_epoch + breachActive" },
  ]), ["customSim"]);
  ENGINE_IDENTIFIERS.forEach((name, i) => assert.equal(bank.slot(name), i));
  assert.equal(bank.get("amount"), 2); assert.equal(bank.get("enabled"), 1); assert.equal(bank.get("count"), 3);
  assert.equal(bank.slots.has("vector"), false);
  assert.ok(bank.slot("breachActive") < bank.slot("cross"));
  assert.ok(bank.slot("customSim") < bank.slot("cross"));
  bank.set("uAltitude", -1); bank.set(bank.slot("breachActive"), 1); bank.step(0.016);
  assert.equal(bank.get("derived"), 6);
  bank.set("uAltitude", 1); bank.step(0.016);
  assert.equal(bank.get("derived"), 7); assert.equal(bank.get("dt"), 0.016);
  assert.throws(() => bank.slot("missing"), RangeError);
  assert.throws(() => bank.set(-1, 0), RangeError);
  assert.throws(() => bank.set(0.5, 0), RangeError);
});

test("edge crossings prime without a pulse and distinguish rising/falling/both", () => {
  const bank = new SignalBank(manifest((["rising", "falling", "both"] as const).map(direction => ({
    name: direction, type: "edge", input: "uAltitude", threshold: 0, direction,
  }))));
  const frames = [
    [-1, 0, 0, 0], [0, 1, 0, 1], [0, 0, 0, 0], [1, 0, 0, 0],
    [-1, 0, 1, 1], [1, 1, 0, 1], [0, 0, 1, 1],
  ];
  for (const [input, rising, falling, both] of frames) {
    bank.set("uAltitude", input!); bank.step(0.016);
    assert.deepEqual(["rising", "falling", "both"].map(n => bank.get(n)), [rising, falling, both]);
  }
  assert.equal(bank.get("rising_epoch"), 2);
  assert.equal(bank.get("falling_epoch"), 2);
  assert.equal(bank.get("both_epoch"), 4);
});

test("latch starts on a rising trigger, expires and re-arms before expiry", () => {
  const bank = new SignalBank(manifest([{ name: "held", type: "latch", trigger: "dragging", durationMs: 100 }]));
  bank.set("dragging", 1); bank.step(0.01); assert.equal(bank.get("held"), 1);
  bank.step(0.09); assert.equal(bank.get("held"), 1);
  bank.step(0.01); assert.equal(bank.get("held"), 0);
  bank.step(0.02); assert.equal(bank.get("held"), 0); // held high is not a new rising edge
  bank.set("dragging", 0); bank.step(0.01);
  bank.set("dragging", 1); bank.step(0.01); assert.equal(bank.get("held"), 1);
  bank.set("dragging", 0); bank.step(0.09);
  bank.set("dragging", 1); bank.step(0.01); // re-arm while still on
  bank.step(0.09); assert.equal(bank.get("held"), 1);
  bank.step(0.01); assert.equal(bank.get("held"), 0);
});

test("spring closed form agrees with analytic critical/undamped solutions and frame splits", () => {
  for (const damping of [0, 0.35, 1, 2]) {
    const spec: SignalSpec = { name: "follow", type: "spring", target: "amount", frequencyHz: 1, damping };
    const whole = new SignalBank(manifest([spec])), split = new SignalBank(manifest([spec]));
    whole.step(0.24);
    for (let i = 0; i < 24; i++) split.step(0.01);
    near(whole.get("follow"), split.get("follow"));
    if (damping === 1) near(whole.get("follow"), 2 * (1 - (1 + 2 * Math.PI * 0.24) * Math.exp(-2 * Math.PI * 0.24)));
    if (damping === 0) near(whole.get("follow"), 2 * (1 - Math.cos(2 * Math.PI * 0.24)));
    // Keep the same target boundaries in both integrations.
    whole.set("amount", -3); split.set("amount", -3);
    whole.step(0.32); for (let i = 0; i < 32; i++) split.step(0.01);
    near(whole.get("follow"), split.get("follow"));
  }
});

test("same engine sequence produces identical edge/latch/spring/expr state", () => {
  const specs: SignalSpec[] = [
    { name: "edge", type: "edge", input: "uAltitude", threshold: 0, direction: "both" },
    { name: "hold", type: "latch", trigger: "edge", durationMs: 100 },
    { name: "spring", type: "spring", target: "hold", frequencyHz: 3, damping: 0.4 },
    { name: "result", type: "expr", expr: "spring + edge_epoch * 2" },
  ];
  const a = new SignalBank(manifest(specs)), b = new SignalBank(manifest(specs));
  for (let i = 0; i < 120; i++) {
    a.set("uAltitude", Math.sin(i / 5)); b.set("uAltitude", Math.sin(i / 5));
    const dt = i % 3 === 0 ? 1 / 30 : 1 / 60;
    a.step(dt); b.step(dt);
    assert.deepEqual(a.values, b.values);
  }
  assert.deepEqual(a.snapshot(), b.snapshot());
});

test("declaration order exposes a same-frame pulse and latch to later expressions", () => {
  const bank = new SignalBank(manifest([
    { name: "scaled", type: "expr", expr: "uAltitude * amount" },
    { name: "cross", type: "edge", input: "scaled", threshold: 1 },
    { name: "hold", type: "latch", trigger: "cross", durationMs: 50 },
    { name: "final", type: "expr", expr: "hold + cross + cross_epoch" },
  ]));
  bank.step(0.01); bank.set("uAltitude", 1); bank.step(0.01);
  assert.equal(bank.get("final"), 3);
  bank.step(0.01); assert.equal(bank.get("final"), 2);
  bank.step(0.05); assert.equal(bank.get("final"), 1);
});

test("snapshot/restore keeps surviving name/type state across reordering and changed params", () => {
  const specs: SignalSpec[] = [
    { name: "cross", type: "edge", input: "uAltitude", threshold: 0 },
    { name: "hold", type: "latch", trigger: "cross", durationMs: 100 },
    { name: "follow", type: "spring", target: "amount", frequencyHz: 2, damping: 0.5 },
    { name: "removed", type: "expr", expr: "amount" },
    { name: "changed", type: "expr", expr: "amount" },
  ];
  const old = new SignalBank(manifest(specs));
  old.set("uAltitude", -1); old.step(0.01); old.set("uAltitude", 1); old.step(0.01);
  const snapshot = old.snapshot(), saved = structuredClone(old.snapshot());
  const next = new SignalBank(manifest([specs[2]!, specs[0]!, specs[1]!,
    { name: "changed", type: "spring", target: "amount", frequencyHz: 2 },
    { name: "added", type: "expr", expr: "follow" }]));
  next.restore(snapshot);
  for (const name of ["follow", "cross", "cross_epoch", "hold"]) assert.equal(next.get(name), old.get(name));
  assert.equal(next.get("changed"), 0); assert.equal(next.get("added"), 0);
  assert.equal(next.get("uAltitude"), 0); assert.equal(next.slots.has("removed"), false);
  next.set("uAltitude", 1); old.step(0.01); next.step(0.01);
  for (const name of ["follow", "cross", "cross_epoch", "hold"]) assert.equal(next.get(name), old.get(name));
  assert.deepEqual(snapshot, saved); // restore did not consume the snapshot
});

test("cadence selects both rates and leaves an absent cadence to the host", () => {
  const bank = new SignalBank(manifest());
  assert.equal(new PackCadence(bank).evaluate(), null);
  const cadence = new PackCadence(bank, { activeWhen: "breachActive || skyBusy", activeFps: 30, idleFps: 6 });
  const first = cadence.evaluate();
  assert.deepEqual(first, { active: false, fps: 6 });
  bank.set("skyBusy", 1);
  assert.equal(cadence.evaluate(), first); assert.deepEqual(first, { active: true, fps: 30 });
  bank.set("skyBusy", 0); bank.set("breachActive", 1); assert.equal(cadence.evaluate()!.active, true);
});

test("midwater-like bank, cadence and three when-gates per-frame CPU measurement", t => {
  const bank = new SignalBank(manifest());
  bank.set("breachActive", 1); bank.set("lensWet", 1); bank.set("precipActive", 1); bank.set("uAltitude", 0.6);
  const cadence = new PackCadence(bank, { activeWhen: "breachActive || lensWet || skyBusy || precipActive", activeFps: 30, idleFps: 6 });
  const gates = ["uAltitude < 0.9", "precipActive && uAltitude < 0.9", "uAltitude > -0.75"].map(when =>
    new PassLifecycle(bank, "buffer", { when }));
  let checksum = 0;
  const frame = (): void => {
    bank.step(1 / 30); checksum += cadence.evaluate()!.fps;
    for (const gate of gates) checksum += Number(gate.shouldRun(100));
  };
  for (let i = 0; i < 20000; i++) frame();
  const count = 200000, start = process.hrtime.bigint();
  for (let i = 0; i < count; i++) frame();
  const ms = Number(process.hrtime.bigint() - start) / count / 1e6;
  assert.equal(checksum, 33 * (count + 20000));
  t.diagnostic(ms.toFixed(6) + " ms/frame: bank step + cadence + three when-gates; supporting CPU measurement, no timing assertion");
});
