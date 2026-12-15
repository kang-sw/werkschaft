import assert from "node:assert/strict";
import { test } from "node:test";
import { execFile } from "node:child_process";
import { promisify } from "node:util";
import { fileURLToPath } from "node:url";
import { Error as ErrorLevel, View, expressionFunction, parse } from "vega";
import type { LoggerInterface } from "vega";
import { expressionInterpreter } from "vega-interpreter";
import { compile } from "vega-lite";
import type { TopLevelSpec } from "vega-lite";
import { validateAndSanitizeChartSpec } from "./chart.ts";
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
    for (const step of [10001, -10001, 1e9, -1e9, Infinity, NaN, -10000.1]) {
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
  for (const name of ["timeOffset", "utcOffset"]) {
    for (const step of [Infinity, -Infinity, NaN]) {
      reject(name, ["milliseconds", 0, step], /step must be finite/);
    }
  }
});

test("local and UTC millisecond offsets retain exact large constant-time results", async () => {
  for (const name of ["timeOffset", "utcOffset"]) {
    for (const step of [60000, -60000]) {
      const { value, errors } = await evalSignal(`${name}('milliseconds', 123456789, ${step})`);
      assert.deepEqual(errors, []);
      assert.ok(value instanceof Date);
      assert.equal(+value, 123456789 + step);
    }
    for (const step of ["1/0", "-1/0", "0/0"]) {
      const { value, errors } = await evalSignal(`${name}('milliseconds', 0, ${step})`);
      assert.equal(value, undefined);
      assert.match(errors.join("\n"), /step must be finite/);
    }
    for (const step of [10001, -10001]) {
      const { value, errors } = await evalSignal(`${name}('quarter', 0, ${step})`);
      assert.equal(value, undefined);
      assert.match(errors.join("\n"), /step must be finite and at most 10000/);
    }
  }
  for (const name of ["timeSequence", "utcSequence"]) {
    const accepted = await evalSignal(`${name}('milliseconds', 0, 10000)`);
    assert.deepEqual(accepted.errors, []);
    assert.ok(Array.isArray(accepted.value));
    assert.equal(accepted.value.length, 10000);
    for (const args of ["'milliseconds', 0, 10001", "'quarter', 0, 1e11, 10001"]) {
      const rejected = await evalSignal(`${name}(${args})`);
      assert.equal(rejected.value, undefined);
      assert.match(rejected.errors.join("\n"), /more than 10000 items|step must be finite and at most 10000/);
    }
  }
});

test("style names datasets and values retain explicit tickCount diagnostics", () => {
  for (const style of ["datasets", "values"]) {
    const result = validateAndSanitizeChartSpec(JSON.stringify({
      width: 400, mark: "point", data: { values: [{ x: 0 }, { x: 125 }] },
      encoding: { x: { field: "x", type: "quantitative", axis: { style } } },
      config: { style: { [style]: { tickCount: 125 } } }
    }));
    assert.equal(result.ok, false, style);
    if (!result.ok) assert.match(result.reason, /tickCount/, style);
  }
});

test("named object and array datasets render ordinary reserved-name row fields", async () => {
  const rows = [
    { x: 0, tickCount: 125, scale: { base: 101 }, formatType: "sequence" },
    { x: 125, tickCount: 125, scale: { base: 101 }, formatType: "sequence" }
  ];
  for (const entry of [rows[0], rows]) {
    const expected = Array.isArray(entry) ? entry : [entry];
    const result = validateAndSanitizeChartSpec(JSON.stringify({
      mark: "point", datasets: { named: entry }, data: { name: "named" },
      encoding: { x: { field: "x", type: "quantitative" } }
    }));
    assert.ok(result.ok);
    assert.equal(result.rows, expected.length);
    installExpressionBarrier(expressionFunction);
    const { logger, errors } = captureLogger();
    const runtime = parse(compile(result.spec as unknown as TopLevelSpec).spec, undefined, { ast: true });
    const view = new View(runtime, { expr: expressionInterpreter, renderer: "none", logger, logLevel: ErrorLevel });
    try {
      await view.runAsync();
      assert.deepEqual(errors, []);
      type Mark = { marktype?: string; items?: Mark[]; datum: typeof rows[number] };
      const scene = view.scenegraph() as unknown as { root: Mark };
      const marks = scene.root.items![0]!.items!.find(item => item.marktype === "symbol");
      assert.ok(marks);
      assert.equal(marks.items!.length, expected.length);
      assert.deepEqual(marks.items!.map(item => {
        const { x, tickCount, scale, formatType } = item.datum;
        return { x, tickCount, scale, formatType };
      }), expected);
    } finally {
      view.finalize();
    }
  }
});

test("named datasets preserve recursive own prototype and URL rejection", () => {
  for (const key of ["__proto__", "constructor"]) {
    const result = validateAndSanitizeChartSpec(JSON.stringify({
      mark: "point", data: { name: "named" },
      datasets: { named: { x: 1, nested: { [key]: { polluted: true } } } }
    }));
    assert.equal(result.ok, false, key);
    if (!result.ok) assert.match(result.reason, /prototype|forbidden|constructor|__proto__/i);
  }
  for (const data of [
    { data: { url: "https://example.com/data.json" } },
    { data: { name: "named" }, datasets: { named: { url: "https://example.com/data.json" } } }
  ]) {
    const result = validateAndSanitizeChartSpec(JSON.stringify({ mark: "point", ...data }));
    assert.equal(result.ok, false);
    if (!result.ok) assert.match(result.reason, /url/i);
  }
});

test("named object datasets contribute to the combined inline row cap", () => {
  const result = validateAndSanitizeChartSpec(JSON.stringify({
    mark: "point", data: { values: Array.from({ length: 10000 }, (_, x) => ({ x })) },
    datasets: { named: { x: 10000 } }
  }));
  assert.equal(result.ok, false);
  if (!result.ok) assert.match(result.reason, /exceed 10000 rows/);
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

test("split preserves explicit null and native limits on real one-row mark data", async () => {
  for (const [limit, expected] of [
    ["null", []], ["0", []], ["", ["a", "b", "c"]], ["2", ["a", "b"]]
  ] as const) {
    installExpressionBarrier(expressionFunction);
    const { logger, errors } = captureLogger();
    const spec = {
      data: { values: [{ s: "abc" }] }, mark: "point",
      transform: [
        { calculate: "split(datum.s, ''" + (limit ? ", " + limit : "") + ")", as: "parts" },
        { calculate: "length(datum.parts)", as: "count" }
      ],
      encoding: { x: { field: "count", type: "quantitative" } }
    };
    const runtime = parse(compile(spec as TopLevelSpec).spec, undefined, { ast: true });
    const view = new View(runtime, { expr: expressionInterpreter, renderer: "none", logger, logLevel: ErrorLevel });
    try {
      await view.runAsync();
      assert.deepEqual(errors, []);
      type Mark = { marktype?: string; items?: Mark[]; datum: { s: string; parts: string[]; count: number } };
      const scene = view.scenegraph() as unknown as { root: Mark };
      const marks = scene.root.items![0]!.items!.find(item => item.marktype === "symbol");
      assert.ok(marks);
      assert.equal(marks.items!.length, 1);
      const datum = marks.items![0]!.datum;
      assert.equal(datum.s, "abc");
      assert.deepEqual(datum.parts, expected, limit || "omitted");
      assert.equal(datum.count, expected.length);
    } finally {
      view.finalize();
    }
  }
  const rejected = await evalSignal("split('abc', /b/, null)");
  assert.equal(rejected.value, undefined);
  assert.match(rejected.errors.join("\n"), /split\(\) does not accept regular expressions/);
});

function sentinelTimeBarrier() {
  let calls = 0;
  const functions = new Map<string, unknown>();
  const original = () => { calls++; return []; };
  installExpressionBarrier((name, fn) => {
    if (fn === undefined) return functions.get(name) ?? original;
    functions.set(name, fn);
    return fn;
  });
  return {
    reject(name: string, args: unknown[]) {
      const fn = functions.get(name) as (...args: unknown[]) => unknown;
      assert.throws(() => fn(...args), /generates more than 10000 items/, name + JSON.stringify(args));
      assert.equal(calls, 0, "preflight must not call the original");
    }
  };
}

test("fractional time sequence overflow is rejected before allocation", () => {
  const sentinel = sentinelTimeBarrier();
  for (const name of ["timeSequence", "utcSequence"]) {
    for (const [start, stop] of [[1.5, 10001.5], [1.9, 10001.1], [-10001.5, -0.5], [-10000, 1e-13]]) {
      sentinel.reject(name, ["milliseconds", start, stop]);
    }
    sentinel.reject(name, ["seconds", 1000.9, 10001000.1]);
  }
});

test("aligned time sequence limits retain real dates and empty fractional ranges", async () => {
  for (const name of ["timeSequence", "utcSequence"]) {
    for (const [unit, start, stop, first] of [
      ["milliseconds", 1, 10001, 1],
      ["milliseconds", 1.5, 10001, 1],
      ["milliseconds", -10001.5, -1.5, -10001],
      ["seconds", 1000, 10001000, 1000],
      ["seconds", 1001.5, 10001001.5, 2000]
    ] as const) {
      const expr = name + "(" + JSON.stringify(unit) + ", " + start + ", " + stop + ")";
      const { value, errors } = await evalSignal(expr);
      assert.deepEqual(errors, [], expr);
      assert.ok(Array.isArray(value), expr);
      assert.equal(value.length, 10000, expr);
      assert.ok(value.every(item => item instanceof Date), expr);
      assert.equal(+value[0]!, first, expr);
    }
    const { value, errors } = await evalSignal(name + "('milliseconds', -1.5, -1.25)");
    assert.deepEqual(errors, []);
    assert.deepEqual(value, []);
  }
});

test("Kathmandu historical interval shifts remain bounded in isolation", async () => {
  if (process.env.WS_CHART_KATHMANDU_CHILD !== "1") {
    // Node marks test workers in the environment; the child owns its runner.
    const env: NodeJS.ProcessEnv = { ...process.env, TZ: "Asia/Kathmandu", WS_CHART_KATHMANDU_CHILD: "1" };
    delete env.NODE_TEST_CONTEXT;
    const result = await promisify(execFile)(process.execPath, [
      "--test", "--test-reporter=tap", "--test-name-pattern=^Kathmandu historical interval shifts remain bounded in isolation$",
      fileURLToPath(import.meta.url)
    ], { env });
    assert.equal(result.stderr, "");
    assert.match(result.stdout, /# pass 1/);
    return;
  }
  assert.equal(process.env.TZ, "Asia/Kathmandu");
  const sentinel = sentinelTimeBarrier();
  sentinel.reject("timeSequence", ["hours", 473365799999.5, 509365800000]);
  sentinel.reject("timeSequence", ["minutes", -1577943796000, -1577343796000]);
  const { value, errors } = await evalSignal("utcSequence('hours', 473365799999.5, 509365800000)");
  assert.deepEqual(errors, []);
  assert.ok(Array.isArray(value));
  assert.equal(value.length, 10000);
  assert.ok(value.every(item => item instanceof Date));
  assert.equal(+value[0]!, 473367600000);
});
