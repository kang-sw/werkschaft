import assert from "node:assert/strict";
import test from "node:test";
import { compileExpression, evaluateExpression, parseExpression } from "./expr.ts";
import { PACK_LIMITS } from "./manifest-types.ts";

const slots = new Map([["a", 0], ["b", 1], ["c", 2], ["d", 3], ["e", 4], ["f", 5], ["time", 6], ["dt", 7], ["frame", 8], ["dragging", 9], ["quality", 10], ["uAltitude", 11]]);
const names = new Set(slots.keys());

test("expression parser mirrors the daemon's accepted grammar", () => {
  for (const source of [
    "0", ".5", "1.", "1e-3 + 2E+4", "!-time", "time / 0",
    "1 + 2 * 3 < 8 && !dragging || quality == 2", "abs(-uAltitude)",
    "min(max(time, dt), 3)", "(a != b) && (c >= d) || (e <= f)",
    "\u0085a\u2003+\u3000b", "1e999",
  ]) assert.doesNotThrow(() => parseExpression(source, names), source);
  assert.deepEqual(parseExpression("max(abs(a), b) + c * a").identifiers, ["a", "b", "c", "a"]);
  assert.doesNotThrow(() => parseExpression(" ".repeat(PACK_LIMITS.maxExprLength - 1) + "1"));
  assert.doesNotThrow(() => parseExpression("\u2003".repeat(PACK_LIMITS.maxExprLength - 1) + "1"));
});

test("expression parser refuses unsupported syntax and unknown names", () => {
  for (const source of [
    "", " ", "a < b < c", "a.b", "time.value", "time[0]", "eval(time)", "sin(a)",
    "abs()", "abs(time, dt)", "min(time)", "max(time, dt, frame)", "min(,time)", "min(time,)",
    "time;dt", "a = 1", "true ? 1 : 0", "'x'", '"x"', "0x10", "1e", ".", "1..2",
    "+1", "1 % 2", "(time", "time)", "time dt", "1 & 2", "a ||", "a && && b",
    " ".repeat(PACK_LIMITS.maxExprLength) + "1", "\ufeff1", "unknown", "constructor(a)",
  ]) {
    assert.throws(() => parseExpression(source, names), SyntaxError, source);
    assert.throws(() => compileExpression(source, slots), SyntaxError, source);
  }
});

test("compiled evaluation preserves arithmetic, comparison, logic and unary precedence", () => {
  const values = new Float64Array(12);
  values[0] = 2; values[1] = 3;
  for (const [source, expected] of [
    ["1 + 2 * 3", 7], ["(1 + 2) * 3", 9], ["10 - 3 - 2", 5], ["20 / 2 / 5", 2],
    ["-a * -b + -(-1)", 7], ["!-a", 0], ["!!-3", 1], ["--a", 2],
    ["0 || -2 && 3", 1], ["1 || 0 && 0", 1], ["!0 == 1", 1], ["1 + 2 < 4 * 2", 1],
    ["2 == 2", 1], ["2 != 2", 0], ["2 > 1", 1], ["2 >= 2", 1], ["2 <= 1", 0],
    ["1 < 0", 0], ["0 && -2", 0], ["0 || 0", 0], ["-0 == 0", 1],
    ["min(max(abs(-a), b), 4)", 3], ["1e-3 + .5 + 1.", 1.501],
  ] as const) assert.equal(evaluateExpression(compileExpression(source, slots), values), expected, source);
});

test("zero division and NaN normalize to zero, including intermediate results and identifier values", () => {
  const values = new Float64Array(12);
  values[0] = NaN; values[1] = Infinity; values[2] = -Infinity;
  for (const [source, expected] of [
    ["1 / 0", 0], ["-1 / -0", 0], ["0 / 0", 0], ["1 / 0 + 3", 3],
    ["a", 0], ["a + 1", 1], ["!a", 1], ["a && 1", 0], ["a || 1", 1],
    ["b - b", 0], ["b + c", 0], ["b * 0", 0], ["b / b", 0],
    ["min(a, 2)", 0], ["max(a, 2)", 2], ["1e999 - 1e999", 0],
  ] as const) assert.equal(evaluateExpression(compileExpression(source, slots), values), expected, source);
});

test("program resolves slots once and reuses its workspace across evaluations", () => {
  const bindings = new Map([["x", 3]]);
  const program = compileExpression("x * x + 1", bindings), stack = program.stack, instructions = program.instructions;
  const values = new Float64Array([0, 0, 0, 2]);
  bindings.clear();
  assert.equal(evaluateExpression(program, values), 5);
  values[3] = 4;
  assert.equal(evaluateExpression(program, values), 17);
  assert.equal(program.stack, stack);
  assert.equal(program.instructions, instructions);
  assert.equal(program.slotCount, 4);
  assert.throws(() => evaluateExpression(program, new Float64Array(3)), RangeError);
  for (const index of [-1, 0.5, NaN, Infinity]) assert.throws(() => compileExpression("x", new Map([["x", index]])), RangeError);
});

test("representative signal expression evaluation measurement", t => {
  const identifiers = ["uAltitude", "uAltitudeVel", "breachActive", "lensWet", "skyBusy", "precipActive", "camTilt", "reducedMotion"];
  const bindings = new Map(identifiers.map((name, index) => [name, index]));
  const programs = [
    "uAltitude", "breachActive || lensWet || skyBusy || precipActive",
    "max(0.4, uAltitude)", "camTilt", "lensWet", "abs(uAltitudeVel) > 0.01 && !reducedMotion",
  ].map(source => compileExpression(source, bindings));
  const values = new Float64Array([0.6, 0.2, 1, 1, 0, 1, 0.1, 0]);
  let sum = 0;
  for (let n = 0; n < 20000; n++) for (const p of programs) sum += evaluateExpression(p, values);
  const iterations = 200000, start = process.hrtime.bigint();
  for (let n = 0; n < iterations; n++) for (const p of programs) sum += evaluateExpression(p, values);
  const elapsedNs = Number(process.hrtime.bigint() - start);
  assert.ok(Number.isFinite(sum));
  t.diagnostic((elapsedNs / (iterations * programs.length)).toFixed(1) + " ns/evaluation; " +
    (elapsedNs / iterations / 1e6).toFixed(6) + " ms/six-expression frame (supporting CPU measurement; no timing assertion)");
});
