import assert from "node:assert/strict";
import { test } from "node:test";
import { Error as ErrorLevel, View, expressionFunction, parse } from "vega";
import type { LoggerInterface } from "vega";
import { expressionInterpreter } from "vega-interpreter";
import { installExpressionBarrier } from "./vega-expr-barrier.ts";

function captureLogger(): { logger: LoggerInterface; errors: string[] } {
  const errors: string[] = [];
  let currentLevel = ErrorLevel;
  const log = {
    level(n?: number) {
      if (n === undefined) return currentLevel;
      currentLevel = n;
      return log;
    },
    error(...args: readonly unknown[]) {
      errors.push(args.map(a => (a instanceof Error ? a.message : String(a))).join(" "));
      return log;
    },
    warn() { return log; },
    info() { return log; },
    debug() { return log; }
  };
  return { logger: log as LoggerInterface, errors };
}

async function evalSignal(expr: string): Promise<{ value: unknown; errors: string[] }> {
  installExpressionBarrier(expressionFunction);
  const { logger, errors } = captureLogger();
  const runtime = parse({ signals: [{ name: "s", update: expr }] }, undefined, { ast: true });
  const view = new View(runtime, {
    expr: expressionInterpreter,
    renderer: "none",
    logger,
    logLevel: ErrorLevel
  });
  try {
    await view.runAsync();
    return { value: view.signal("s"), errors };
  } finally {
    view.finalize();
  }
}

test("runtime barrier rejects unbounded generators and regex expressions", async () => {
  const cases: ReadonlyArray<readonly [expr: string, expected: RegExp]> = [
    ["sequen\\u0063e(0, 1e9)", /sequence\(\) generates more than 10000 items/],
    ["sequence(0, 1, 0)", /sequence\(\) step must not be 0/],
    ["sequence(0, 10, -1)", /sequence\(\) step never reaches stop/],
    ["timeSequence('milliseconds', 0, 1e9)", /timeSequence\(\) generates more than 10000 items/],
    ["utcSequence('milliseconds', 0, 1e9)", /utcSequence\(\) generates more than 10000 items/],
    ["pad('', 4e8)", /pad\(\) length must be a finite number of at most 256/],
    ["regexp('(a+)+$')", /regexp\(\) expressions are not allowed/],
    ["test(/(a+)+$/, 'aaa')", /test\(\) expressions are not allowed/],
    ["replace('aaa', /(a+)+$/, '')", /replace\(\) does not accept regular expressions/],
    ["split('a,b', /(a+)+$/)", /split\(\) does not accept regular expressions/]
  ];

  for (const [expr, expected] of cases) {
    const { value, errors } = await evalSignal(expr);
    assert.equal(value, undefined, `expected undefined signal for ${expr}`);
    assert.ok(errors.length > 0, `expected logged barrier error for ${expr}`);
    assert.match(errors[0]!, expected, `unexpected error for ${expr}`);
  }
});

test("runtime barrier allows bounded sequences, string operations, and division", async () => {
  const cases: ReadonlyArray<{ expr: string; verify: (value: unknown) => void }> = [
    { expr: "sequence(0, 5)", verify: v => assert.deepEqual(v, [0, 1, 2, 3, 4]) },
    { expr: "sequence(5, 0, -1)", verify: v => assert.deepEqual(v, [5, 4, 3, 2, 1]) },
    { expr: "utcSequence('day', 0, 864e5*3)", verify: v => assert.equal(Array.isArray(v) && v.length, 3) },
    { expr: "pad('a', 5)", verify: v => assert.equal(v, "a    ") },
    { expr: "replace('aaa','a','b')", verify: v => assert.equal(v, "baa") },
    { expr: "split('a,b', ',')", verify: v => assert.deepEqual(v, ["a", "b"]) },
    { expr: "10 / 2 / 5", verify: v => assert.equal(v, 1) }
  ];

  for (const { expr, verify } of cases) {
    const { value, errors } = await evalSignal(expr);
    assert.deepEqual(errors, [], `expected no logged errors for ${expr}`);
    verify(value);
  }
});

test("installExpressionBarrier is idempotent across repeated calls", async () => {
  installExpressionBarrier(expressionFunction);
  const seqAfterFirst = expressionFunction("sequence");
  const splitAfterFirst = expressionFunction("split");
  installExpressionBarrier(expressionFunction);
  assert.equal(expressionFunction("sequence"), seqAfterFirst);
  assert.equal(expressionFunction("split"), splitAfterFirst);

  const rejected = await evalSignal("regexp('a')");
  assert.equal(rejected.value, undefined);
  assert.match(rejected.errors[0] ?? "", /regexp\(\) expressions are not allowed/);

  const accepted = await evalSignal("sequence(5, 0, -1)");
  assert.deepEqual(accepted.errors, []);
  assert.deepEqual(accepted.value, [5, 4, 3, 2, 1]);
});

test("dangerous time calls and pad products never reach the original", () => {
  const functions = new Map<string, unknown>();
  const original = () => { throw new Error("UNSAFE original reached"); };
  installExpressionBarrier((name, fn) => {
    if (fn === undefined) return functions.get(name) ?? original;
    functions.set(name, fn);
    return fn;
  });
  const reject = (name: string, args: unknown[], expected: RegExp) => {
    const fn = functions.get(name) as (...args: unknown[]) => unknown;
    assert.throws(() => fn(...args), expected, name + JSON.stringify(args));
  };
  for (const name of ["timeSequence", "utcSequence", "timeOffset", "utcOffset"]) {
    const sequence = name.endsWith("Sequence");
    const args = (date: unknown, step: unknown): unknown[] =>
      sequence ? ["quarter", date, 1e11, step] : ["quarter", date, step];
    for (const step of [1e9, -1e9, Infinity, NaN, -10000.1]) {
      reject(name, args(0, step), /step must be finite and at most/);
    }
    for (const date of [NaN, Infinity, 8.64e15, -8.64e15, 8.64e15 - 864e5, -8.64e15 + 864e5]) {
      reject(name, args(date, 1), /quarter date is invalid/);
    }
    if (sequence) {
      reject(name, ["quarter", 0, 8.64e15, 1], /quarter date is invalid/);
      reject(name, ["quarter", 0, -8.64e15, -1], /quarter date is invalid/);
    }
  }
  reject("pad", ["", 256, "xx"], /length times character length/);
  reject("pad", ["", 2, "x".repeat(129)], /length times character length/);
});

test("real interpreter retains ordinary time offsets and bounded quarter sequences", async () => {
  for (const name of ["timeOffset", "utcOffset"]) {
    for (const step of ["1", "-1", "0", "1.9", "-0.1", "null", ""]) {
      const { value, errors } = await evalSignal(name + "('quarter', 0" + (step ? ", " + step : "") + ")");
      assert.deepEqual(errors, []);
      assert.ok(value instanceof Date && Number.isFinite(+value));
      if (step === "0") assert.equal(+value, 0);
      if (step === "-1" || step === "-0.1") assert.ok(+value < 0);
    }
  }
  for (const name of ["timeSequence", "utcSequence"]) {
    const { value, errors } = await evalSignal(name + "('quarter', 0, 1e11, 2.9)");
    assert.deepEqual(errors, []);
    assert.ok(Array.isArray(value) && value.length > 0 && value.length < 10);
  }
  for (const expr of ["pad('', 128, 'xx')", "pad('', 256)", "pad('a', 0, 'xx')"]) {
    const { errors } = await evalSignal(expr);
    assert.deepEqual(errors, []);
  }
});
