import assert from "node:assert/strict";
import { test } from "node:test";
import { CHART_MAX_TICK_COUNT, validateAndSanitizeChartSpec } from "./chart.ts";

const BAR = {
  data: { values: [{ a: "x", b: 1 }] },
  mark: "bar",
  encoding: {
    x: { field: "a", type: "nominal" },
    y: { field: "b", type: "quantitative" }
  }
};

function sanitize(spec: unknown) {
  return validateAndSanitizeChartSpec(typeof spec === "string" ? spec : JSON.stringify(spec));
}

test("S12-I1 expression-generator guard rejects escaped, case-variant, and event-filter vectors", () => {
  const cases: ReadonlyArray<{ name: string; spec: unknown; pattern: RegExp }> = [
    {
      name: "\\uXXXX escaped sequence() in calculate",
      spec: { ...BAR, transform: [{ calculate: "sequen\\u0063e(0, 1e9)", as: "s" }] },
      pattern: /sequence\(\) expressions are not allowed/
    },
    {
      name: "\\u{X...} escaped sequence() in calculate",
      spec: { ...BAR, transform: [{ calculate: "sequen\\u{63}e(0, 1e9)", as: "s" }] },
      pattern: /sequence\(\) expressions are not allowed/
    },
    {
      name: "timeSequence() in calculate",
      spec: { ...BAR, transform: [{ calculate: "timeSequence('milliseconds', 0, 1e9)", as: "s" }] },
      pattern: /timesequence\(\) expressions are not allowed/
    },
    {
      name: "utcSequence() in calculate",
      spec: { ...BAR, transform: [{ calculate: "utcSequence('milliseconds', 0, 1e9)", as: "s" }] },
      pattern: /utcsequence\(\) expressions are not allowed/
    },
    {
      name: "TimeSequence() mixed-case variant",
      spec: { ...BAR, transform: [{ calculate: "TimeSequence('milliseconds', 0, 1e9)", as: "s" }] },
      pattern: /timesequence\(\) expressions are not allowed/
    },
    {
      name: "SEQUENCE() upper-case variant",
      spec: { ...BAR, transform: [{ calculate: "SEQUENCE(0, 1e9)", as: "s" }] },
      pattern: /sequence\(\) expressions are not allowed/
    },
    {
      name: "pad() in calculate",
      spec: { ...BAR, transform: [{ calculate: "pad('', 4e8)", as: "s" }] },
      pattern: /pad\(\) expressions are not allowed/
    },
    {
      name: "regexp() in calculate",
      spec: { ...BAR, transform: [{ calculate: "regexp('(a+)+$')", as: "s" }] },
      pattern: /regexp\(\) expressions are not allowed/
    },
    {
      name: "sequence() in params[].select.on",
      spec: { ...BAR, params: [{ name: "p", select: { type: "point", on: "click[length(sequence(0, 1e8)) > 0]" } }] },
      pattern: /sequence\(\) expressions are not allowed/
    },
    {
      name: "timeSequence() in params[].select.clear",
      spec: { ...BAR, params: [{ name: "p", select: { type: "point", clear: "dblclick[length(timeSequence('seconds', 0, 1e8)) > 0]" } }] },
      pattern: /timesequence\(\) expressions are not allowed/
    },
    {
      name: "pad() in string translate",
      spec: { ...BAR, params: [{ name: "p", select: { type: "interval", translate: "[pointerdown[pad('', 4e8)], window:pointerup] > pointermove" } }] },
      pattern: /pad\(\) expressions are not allowed/
    },
    {
      name: "regexp() in string zoom",
      spec: { ...BAR, params: [{ name: "p", select: { type: "interval", zoom: "wheel![regexp('(a+)+$')]" } }] },
      pattern: /regexp\(\) expressions are not allowed/
    },
    {
      name: "sequence() in params[].bind.legend",
      spec: { ...BAR, params: [{ name: "p", select: { type: "point", fields: ["a"] }, bind: { legend: "click[length(sequence(0, 1e8)) > 0]" } }] },
      pattern: /sequence\(\) expressions are not allowed/
    },
    {
      name: "utcSequence() in v4 selection.<name>.bind.legend",
      spec: { ...BAR, selection: { s: { type: "single", bind: { legend: "dblclick[length(utcSequence('milliseconds', 0, 1e8)) > 0]" } } } },
      pattern: /utcsequence\(\) expressions are not allowed/
    }
  ];

  for (const tc of cases) {
    const r = sanitize(tc.spec);
    assert.equal(r.ok, false, `expected rejection for ${tc.name}`);
    if (!r.ok) assert.match(r.reason, tc.pattern, `unexpected reason for ${tc.name}`);
  }
});

test("S12-I2 tickCount guard bounds literal counts across all locations and allows data rows", () => {
  assert.equal(CHART_MAX_TICK_COUNT, 100);

  for (const valid of [0, 5, 100]) {
    const r = sanitize({
      ...BAR,
      encoding: {
        ...BAR.encoding,
        x: { field: "a", type: "nominal", axis: { tickCount: valid } }
      }
    });
    assert.equal(r.ok, true, `expected axis tickCount=${valid} to pass`);
  }

  const badValues: ReadonlyArray<{ label: string; value: unknown }> = [
    { label: "101", value: 101 },
    { label: "-1", value: -1 },
    { label: "interval object", value: { interval: "millisecond", step: 1 } },
    { label: "string interval", value: "millisecond" },
    { label: "ExprRef", value: { expr: "1e7" } },
    { label: "boolean", value: true }
  ];

  const locations: ReadonlyArray<{ name: string; build: (tc: unknown) => unknown }> = [
    {
      name: "axis",
      build: tc => ({ ...BAR, encoding: { ...BAR.encoding, y: { field: "b", type: "quantitative", axis: { tickCount: tc } } } })
    },
    {
      name: "legend",
      build: tc => ({ ...BAR, encoding: { ...BAR.encoding, color: { field: "b", type: "quantitative", legend: { tickCount: tc } } } })
    },
    {
      name: "scale",
      build: tc => ({ ...BAR, encoding: { ...BAR.encoding, y: { field: "b", type: "quantitative", scale: { tickCount: tc } } } })
    },
    {
      name: "config.axis",
      build: tc => ({ ...BAR, config: { axis: { tickCount: tc } } })
    },
    {
      name: "config.axisX",
      build: tc => ({ ...BAR, config: { axisX: { tickCount: tc } } })
    },
    {
      name: "config.legend",
      build: tc => ({ ...BAR, config: { legend: { tickCount: tc } } })
    },
    {
      name: "config.style.<name> via axis style",
      build: tc => ({
        ...BAR,
        encoding: { ...BAR.encoding, y: { field: "b", type: "quantitative", axis: { style: "dense" } } },
        config: { style: { dense: { tickCount: tc } } }
      })
    }
  ];

  for (const loc of locations) {
    for (const bad of badValues) {
      const r = sanitize(loc.build(bad.value));
      assert.equal(r.ok, false, `expected ${loc.name} tickCount=${bad.label} to fail`);
      if (!r.ok) assert.match(r.reason, /tickCount must be a number from 0 to 100/);
    }
  }

  // Non-finite literal in raw JSON must also be rejected.
  const inf = sanitize('{"data":{"values":[{"a":"x","b":1}]},"mark":"bar","encoding":{"x":{"field":"a","type":"nominal","axis":{"tickCount":1e999}}}}');
  assert.equal(inf.ok, false);
  if (!inf.ok) assert.match(inf.reason, /tickCount must be a number from 0 to 100/);

  // Inline data.values and datasets rows keep arbitrary tickCount fields untouched.
  const dataRow = sanitize({
    ...BAR,
    data: { values: [{ a: "x", b: 1, tickCount: 10000000 }] }
  });
  assert.equal(dataRow.ok, true, "tickCount inside data.values rows must pass");

  const datasetRow = sanitize({
    datasets: { d: [{ a: "x", b: 1, tickCount: { interval: "millisecond", step: 1 } }] },
    data: { name: "d" },
    mark: "bar",
    encoding: BAR.encoding
  });
  assert.equal(datasetRow.ok, true, "tickCount inside datasets rows must pass");
});

test("valid unaffected specs and non-matching expressions pass", () => {
  const cases: ReadonlyArray<{ name: string; spec: unknown }> = [
    {
      name: "boolean translate and zoom",
      spec: { ...BAR, params: [{ name: "brush", select: { type: "interval", translate: true, zoom: false } }] }
    },
    {
      name: "sequence-free calculate and event filter",
      spec: {
        ...BAR,
        transform: [{ calculate: "datum.b * 2", as: "b2" }],
        params: [{ name: "p", select: { type: "point", on: "click", clear: "dblclick" }, bind: { legend: "click" } }]
      }
    },
    {
      name: "invalid >0x10FFFF unicode escape left as-is without error",
      spec: { ...BAR, transform: [{ calculate: "datum.a + '\\u{110000}'", as: "s" }] }
    },
    {
      name: "data.sequence with negative step reaching stop",
      spec: {
        data: { sequence: { start: 10, stop: 0, step: -1, as: "x" } },
        mark: "tick",
        encoding: { x: { field: "x", type: "quantitative" } }
      }
    },
    {
      name: "datum.a / 2 / datum.b division calculate",
      spec: { ...BAR, transform: [{ calculate: "datum.a / 2 / datum.b", as: "q" }] }
    }
  ];

  for (const tc of cases) {
    const r = sanitize(tc.spec);
    assert.equal(r.ok, true, `expected ${tc.name} to pass, got: ${r.ok ? "" : r.reason}`);
  }
});

test("formatter keys reject generator calls and bare function names", () => {
  const locations = [
    { name: "axis.formatType", build: (value: string) => ({ ...BAR, encoding: { ...BAR.encoding, y: { ...BAR.encoding.y, axis: { formatType: value } } } }) },
    ...["numberFormatType", "timeFormatType", "normalizedNumberFormatType"].map(key => ({
      name: "config." + key, build: (value: string) => ({ ...BAR, config: { [key]: value } })
    }))
  ];
  for (const loc of locations) {
    // Vega-Lite appends "(" when compiling custom formatter names.
    for (const value of ["timeSequence('quarter',0,1e11,1e9)+abs", "sequence", "sequen\\u0063e", "sequen\\u{63}e"]) {
      const result = sanitize(loc.build(value));
      assert.equal(result.ok, false, loc.name + "=" + value);
      if (!result.ok) assert.match(result.reason, /sequence\(\) expressions are not allowed/);
    }
    for (const value of ["number", "time", "customFormatter"]) {
      assert.equal(sanitize(loc.build(value)).ok, true, loc.name + "=" + value);
    }
  }
  for (const value of ["sequence", "sequen\\u0063e"]) {
    assert.equal(sanitize({ ...BAR, transform: [{ calculate: value, as: "s" }] }).ok, true, value);
  }
});

test("log scale bases require finite numeric literals greater than 1 and at most 100", () => {
  const locations = [
    { name: "scale.base", build: (base: unknown) => ({ ...BAR, encoding: { ...BAR.encoding, y: { ...BAR.encoding.y, scale: { type: "log", base } } } }) },
    { name: "config.scale.base", build: (base: unknown) => ({ ...BAR, config: { scale: { base } } }) }
  ];
  for (const loc of locations) {
    for (const base of [1e9, -1, 0, 1, 100.01, "10", null, true, { expr: "10" }]) {
      const result = sanitize(loc.build(base));
      assert.equal(result.ok, false, loc.name + "=" + JSON.stringify(base));
      if (!result.ok) assert.match(result.reason, /scale.base must be a finite number greater than 1 and at most 100/);
    }
    for (const base of [1.01, 2, 10, 100]) {
      assert.equal(sanitize(loc.build(base)).ok, true, loc.name + "=" + base);
    }
    const result = sanitize(JSON.stringify(loc.build(12345)).replace("12345", "1e999"));
    assert.equal(result.ok, false, loc.name + " overflow");
    if (!result.ok) assert.match(result.reason, /scale.base must be a finite number/);
  }
  const row = { formatType: "sequence", numberFormatType: "sequence", timeFormatType: "sequence",
    normalizedNumberFormatType: "sequence", scale: { base: 1e9 }, base: { expr: "10" } };
  assert.equal(sanitize({ ...BAR, data: { values: [row] } }).ok, true);
  assert.equal(sanitize({ ...BAR, data: { name: "d" }, datasets: { d: [row] } }).ok, true);
});

test("inline row metadata is counted once and compact overflow reaches the row guard", () => {
  const named = Array.from({ length: 10000 }, (_, x) => x === 0 ? { x, values: { v: 1 } } : { x });
  const nested = Array.from({ length: 5001 }, (_, x) => ({ x, data: { values: { v: x } } }));
  for (const [spec, count] of [
    [{ mark: "point", data: { name: "data" }, datasets: { data: named } }, 10000],
    [{ mark: "point", data: { values: nested } }, 5001],
    [{ mark: "point", data: { values: nested.slice(0, 1) } }, 1],
    [{ mark: "point", data: { name: "data" }, datasets: { data: nested[0] } }, 1]
  ] as const) {
    const result = sanitize(spec);
    assert.ok(result.ok, JSON.stringify(result));
    assert.equal(result.rows, count);
  }
  for (const spec of [
    { mark: "point", data: { name: "data" }, datasets: { data: [...named, { x: 10000 }] } },
    { mark: "point", data: { values: Array.from({ length: 10001 }, (_, x) => ({ x })) } }
  ]) {
    const json = JSON.stringify(spec);
    assert.ok(Buffer.byteLength(json, "utf8") < 256 * 1024);
    const result = sanitize(json);
    assert.equal(result.ok, false);
    if (!result.ok) assert.match(result.reason, /exceed 10000 rows/);
  }
});

test("data-named datasets retain URL and nested prototype rejection", () => {
  for (const spec of [
    { mark: "point", datasets: { data: { url: "https://example.com/data.json" } } },
    { mark: "point", data: { url: "https://example.com/data.json" } }
  ]) {
    const result = sanitize(spec);
    assert.equal(result.ok, false);
    if (!result.ok) assert.match(result.reason, /url/i);
  }
  for (const key of ["__proto__", "constructor", "prototype"]) {
    const result = sanitize({ mark: "point", data: { values: [{ x: 0, data: { values: { [key]: {} } } }] } });
    assert.equal(result.ok, false);
    if (!result.ok) assert.match(result.reason, /prototype|forbidden|constructor|__proto__/i);
  }
});
