import assert from "node:assert/strict";
import { test } from "node:test";
import { compileValue } from "./value.ts";

test("fixed-frequency oscillation is time-varying without being reactive", () => {
  const value = compileValue(["osc", 10, 1]);
  assert.equal(value.timeVarying, true);
  assert.equal(value.dynamic, false);
  const inputs = { anchor: () => undefined };
  assert.equal(value.eval({ total: 0, scrub: true, inputs, phases: new Map() }), 0);
  assert.equal(value.eval({ total: .25, scrub: true, inputs, phases: new Map() }), 10);
});

test("time readers and signals propagate temporal metadata through scalar and vector expressions", () => {
  for (const expression of [["osc", 10, 1], ["pulse", 1, 2], ["noise", 1, 2], ["clock", "elapsed"], ["sig", "mood.energy"]]) {
    assert.equal(compileValue(expression).timeVarying, true);
    assert.equal(compileValue(["add", 1, expression]).timeVarying, true);
    assert.equal(compileValue([0, ["mul", 2, expression], 0]).timeVarying, true);
  }
  assert.equal(compileValue(["sig", "mood.energy"]).dynamic, true);
  assert.equal(compileValue(["clock", "elapsed"]).dynamic, true);
});

test("constants, constant expressions and anchor references have no temporal metadata", () => {
  for (const expression of [1, [1, 2, 3], ["add", 1, 2], ["rel", "hips", 0, 0, 0], ["pos_of", "head"]]) {
    const value = compileValue(expression);
    assert.ok(!value.timeVarying);
    assert.equal(value.dynamic, false);
  }
});
