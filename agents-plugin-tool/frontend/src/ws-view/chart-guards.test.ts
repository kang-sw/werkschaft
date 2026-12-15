import assert from "node:assert/strict";
import { test } from "node:test";
import { compile, type TopLevelSpec } from "vega-lite";
import { splitAccessPath } from "vega-util";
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

function expectRows(spec: unknown, rows: number) {
  const result = sanitize(spec);
  assert.ok(result.ok, JSON.stringify(result));
  assert.equal(result.rows, rows);
}

function expectRefusal(spec: unknown, reason: RegExp) {
  const result = sanitize(spec);
  assert.equal(result.ok, false, "expected refusal");
  if (!result.ok) assert.match(result.reason, reason);
}

test("S20-I2 selected inline and named JSON sources enforce the exact row boundary", () => {
  for (const count of [10000, 10001]) {
    for (const encoded of [false, true]) {
      for (const type of [undefined, "json"]) {
        const payload = { rows: Array(count).fill(1), metadata: Array(12000).fill(0) };
        const values = encoded ? JSON.stringify(payload) : payload;
        for (const named of [false, true]) {
          const format = { property: "rows", ...(type ? { type } : {}) };
          const spec = named
            ? { mark: "point", data: { name: "d", format }, datasets: { d: values } }
            : { mark: "point", data: { values, format } };
          if (count === 10000) expectRows(spec, count);
          else expectRefusal(spec, /exceed 10000 rows/);
        }
      }
    }
  }
});

test("S20-I2 shared named selectors merge in either reference order and count once", () => {
  for (const count of [10000, 10001]) {
    for (const reverse of [false, true]) {
      const layer = [
        { data: { name: "d" }, mark: "point" },
        { data: { name: "d", format: { property: "rows", type: "json" } }, mark: "bar" }
      ];
      if (reverse) layer.reverse();
      const spec = { layer, datasets: { d: { rows: Array(count).fill(1) } } };
      if (count === 10000) expectRows(spec, count);
      else expectRefusal(spec, /exceed 10000 rows/);
    }
  }
});

test("S20-I2 dataset overrides replace inline values including generated source names", () => {
  for (const count of [10000, 10001]) {
    for (const name of ["d", "source_0"]) {
      const spec = {
        mark: "point",
        data: { ...(name === "d" ? { name } : {}), values: { rows: [1] }, format: { property: "rows" } },
        datasets: { [name]: { rows: Array(count).fill(1) } }
      };
      if (count === 10000) expectRows(spec, count);
      else expectRefusal(spec, /exceed 10000 rows/);
    }
  }
  // compile emits source_0 for the inherited empty data, then source_1.
  expectRefusal({
    data: null,
    layer: [{ mark: "point" }, { data: { values: { rows: [1] }, format: { property: "rows" } }, mark: "bar" }],
    datasets: { source_1: { rows: Array(10001).fill(1) } }
  }, /exceed 10000 rows/);
});

test("S20-I2 totals include unused datasets, raw objects, sequences and impute keys", () => {
  const data = { values: { rows: Array(6000).fill(1) }, format: { property: "rows" } };
  expectRows({ mark: "point", data, datasets: { unused: Array(4000).fill(0) } }, 10000);
  expectRefusal({ mark: "point", data, datasets: { unused: Array(4001).fill(0) } }, /exceed 10000 rows/);
  expectRefusal({ mark: "point", data: { values: Array(6000).fill(1) }, datasets: { unused: Array(4001).fill(0) } }, /exceed 10000 rows/);
  expectRows({ mark: "point", data, datasets: { unused: { rows: Array(10001).fill(0) } } }, 6001);
  expectRows({ mark: "point", data: { values: { rows: Array(10001).fill(1) } } }, 1);
  for (const count of [4000, 4001]) {
    const sequence = { start: 0, stop: count };
    for (const spec of [
      { layer: [{ mark: "point", data }, { mark: "point", data: { sequence } }] },
      { mark: "point", data, transform: [{ impute: "x", key: "k", keyvals: sequence }] }
    ]) {
      if (count === 4000) expectRows(spec, 10000);
      else expectRefusal(spec, /exceed 10000 rows/);
    }
  }
});

test("S20-I2 selected sources are discovered in lookup and nested compositions", () => {
  for (const count of [10000, 10001]) {
    const data = { values: { rows: Array(count).fill(1) }, format: { property: "rows" } };
    const leaf = { mark: "point", data };
    const specs = [
      ...["layer", "hconcat", "vconcat", "concat"].map(key => ({ [key]: [{ layer: [leaf] }] })),
      { facet: { field: "x" }, data, spec: { mark: "point" } },
      { repeat: ["x"], spec: leaf },
      { repeat: { layer: ["x"] }, spec: leaf },
      { mark: "point", data: { values: [] }, transform: [{ lookup: "x", from: { data, key: "x", fields: ["y"] } }] },
      { mark: "point", data: { values: [] }, datasets: { d: data.values },
        transform: [{ lookup: "x", from: { data: { name: "d", format: data.format }, key: "x" } }] }
    ];
    for (const spec of specs) {
      if (count === 10000) expectRows(spec, count);
      else expectRefusal(spec, /exceed 10000 rows/);
    }
  }
});

test("S20-I2 static property paths and selected Unicode strings have exact totals", () => {
  for (const [property, values] of [
    ["a.b", { a: { b: [1, 2] } }],
    ["a\\.b", { "a.b": [1, 2] }],
    ["a[0]", { a: [[1, 2]] }],
    ['a["b.c"]', { a: { "b.c": [1, 2] } }],
    ["a['b.c']", { a: { "b.c": [1, 2] } }],
    ['["a.b"]', { "a.b": [1, 2] }]
  ] as const) expectRows({ mark: "point", data: { values, format: { property } } }, 2);
  for (const selected of [[], {}, "", "é", "😀", "e\u0301", "😀\n😀"]) {
    const count = typeof selected === "string" ? [...selected].length : Array.isArray(selected) ? 0 : 1;
    expectRows({ mark: "point", data: { values: { rows: selected }, format: { property: "rows" } } }, count);
  }
  for (const count of [10000, 10001]) {
    const spec = { mark: "point", data: { values: { rows: "😀".repeat(count) }, format: { property: "rows" } } };
    if (count === 10000) expectRows(spec, count);
    else expectRefusal(spec, /exceed 10000 rows/);
  }
});

test("S20-I2 invalid JSON, paths and unsupported selections refuse safely", () => {
  for (const property of ["missing", "a..b", "a[", 'a["b]', 'a["b', "a[]", "a]", "a]b", "a\\", "a[datum.x]"]) {
    expectRefusal({ mark: "point", data: { values: { a: { b: [] } }, format: { property } } }, /format.property/);
  }
  for (const rows of [null, 1, true]) {
    expectRefusal({ mark: "point", data: { values: { rows }, format: { property: "rows" } } }, /format.property/);
  }
  for (const data of [
    { values: '{"rows":', format: { property: "rows" } },
    { values: { rows: [] }, format: { property: { signal: "path" } } },
    { values: { rows: [] }, format: { property: "rows", type: "csv" } },
    { values: { signal: "source" }, format: { property: "rows" } }
  ]) expectRefusal({ mark: "point", data }, /JSON|format.property/);
});

test("S20-I2 unselected metadata retains URL and forbidden-key safety checks", () => {
  for (const named of [false, true]) {
    for (const metadata of [
      { data: { url: "https://example.com/data.json" } },
      ...["__proto__", "constructor", "prototype"].map(key => ({ nested: { [key]: {} } }))
    ]) {
      const values = { rows: [1], metadata };
      const spec = named
        ? { mark: "point", data: { name: "d", format: { property: "rows" } }, datasets: { d: values } }
        : { mark: "point", data: { values, format: { property: "rows" } } };
      expectRefusal(spec, /url|forbidden|prototype|constructor|__proto__/i);
    }
  }
});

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

test("S20 R2 format validation covers every source before shared-source merging", () => {
  const rows = [{ x: 1 }, { x: 2 }];
  const locations = (format: unknown) => [
    { mark: "point", data: { values: { rows }, format } },
    { hconcat: [{ mark: "point", data: { values: { rows }, format } }] },
    { datasets: { d: { rows } }, layer: [
      { mark: "point", data: { name: "d", format: { type: "json", property: "rows" } } },
      { mark: "point", data: { name: "d", format } }
    ] },
    { mark: "point", data: { values: [] }, transform: [
      { lookup: "x", from: { data: { values: { rows }, format }, key: "x", fields: ["x"] } }
    ] }
  ];
  for (const format of [
    [], "json", 1, true, { signal: "inputFormat" },
    { signal: "inputFormat", property: "rows", type: "json" },
    { signal: null }, { type: { signal: "inputFormat" } },
    { property: { signal: "path" } }, { type: 1 }, { property: false }
  ]) {
    for (const spec of locations(format)) expectRefusal(spec, /format/);
  }
  for (const spec of locations({ type: "json", property: "rows" })) expectRows(spec, 2);
  for (const format of [null, undefined, {}]) {
    expectRows({ mark: "point", data: { values: rows, format } }, 2);
  }
  expectRefusal({
    params: [{ name: "inputFormat", value: { type: "json" } }],
    mark: "point", data: { values: Array(10001).fill({ one: [1] }),
      format: { signal: "inputFormat", property: "[0].one" } }
  }, /format/);
});

test("S20 R2 rejects unsupported names and dataset containers at every source", () => {
  for (const name of [1, true, {}, [], null]) {
    const data = { name, values: [1] };
    for (const spec of [
      { mark: "point", data }, { vconcat: [{ mark: "point", data }] },
      { mark: "point", data: { values: [] }, transform: [{ lookup: "x", from: { data, key: "x" } }] }
    ]) expectRefusal(spec, /data.name/);
  }
  expectRefusal({ mark: "point", data: { name: 1, values: Array(10001).fill(0) },
    datasets: { source_0: [{ x: 0 }] } }, /data.name/);
  for (const datasets of [[{ rows: Array(10001).fill(0) }], null, 1, true, "d"]) {
    expectRefusal({ mark: "point", data: { name: "0", values: { rows: [1] },
      format: { property: "rows" } }, datasets }, /datasets/);
  }
  expectRows({ mark: "point", data: { name: "0", format: { property: "rows" } },
    datasets: { "0": { rows: [1, 2] } } }, 2);
});

test("S20 R2 repeated generated roots match installed Vega-Lite source names and totals", () => {
  const generator = { mark: "point", data: { sequence: { start: 0, stop: 1 } } };
  const cases = [
    { view: { repeat: ["a", "b"], spec: generator }, roots: 1 },
    { view: { repeat: { row: ["a", "b"], column: ["c", "d"] }, spec: generator }, roots: 1 },
    { view: { repeat: { layer: ["a", "b"] }, spec: generator }, roots: 2 },
    { view: { repeat: { row: ["a", "b"] }, spec:
      { repeat: { layer: ["c", "d"] }, spec: generator } }, roots: 4 }
  ];
  for (const { view, roots } of cases) {
    const target = "source_" + roots;
    const small = { rows: [{ x: 1 }, { x: 2 }] };
    const makeSpec = (values: unknown, datasets: Record<string, unknown>) => ({
      hconcat: [view, { mark: "point", data: { values, format: { property: "rows" } } }], datasets
    });
    for (const count of [2, 10001]) {
      const payload = { rows: Array(count).fill({ x: 0 }) };
      const spec = makeSpec(small, { [target]: payload });
      const data = compile(spec as TopLevelSpec).spec.data!;
      assert.deepEqual(data.map(d => d.name).sort(),
        Array.from({ length: roots + 1 }, (_, i) => "source_" + i).sort());
      const selected = data.find(d => d.name === target)!;
      assert.ok("values" in selected && "format" in selected);
      assert.deepEqual(selected.values, payload);
      assert.deepEqual(selected.format, { property: "rows" });
      for (let i = 0; i < roots; i++) {
        assert.deepEqual(data.find(d => d.name === "source_" + i)!.transform,
          [{ type: "sequence", start: 0, stop: 1 }]);
      }
      if (count === 2) expectRows(spec, roots + count);
      else expectRefusal(spec, /exceed 10000 rows/);
    }
    const overflow = makeSpec({ rows: Array(10001).fill({ x: 0 }) }, { ["source_" + (roots - 1)]: [] });
    const compiled = compile(overflow as TopLevelSpec).spec.data!;
    const selected = compiled.find(d => d.name === target)!;
    const overridden = compiled.find(d => d.name === "source_" + (roots - 1))!;
    assert.ok("values" in selected && "values" in overridden);
    assert.equal((selected.values as { rows: unknown[] }).rows.length, 10001);
    assert.deepEqual(overridden.values, []);
    expectRefusal(overflow, /exceed 10000 rows/);
  }
  // Original exploit uses raw inline records rather than a selected wrapper.
  const spec = { hconcat: [cases[2]!.view,
    { mark: "point", data: { values: Array(10001).fill({ x: 0 }) } }], datasets: { source_1: [] } };
  const selected = compile(spec as TopLevelSpec).spec.data!.find(d => d.name === "source_2")!;
  assert.ok("values" in selected);
  assert.equal((selected.values as unknown[]).length, 10001);
  expectRefusal(spec, /exceed 10000 rows/);
});

test("S20 R2 malformed and oversized repeat products refuse before expansion", () => {
  const spec = { mark: "point", data: { sequence: { start: 0, stop: 1 } } };
  for (const repeat of [null, false, "x", 1, [], {}, [1], { layer: [] },
    { row: "a" }, { column: [null] }, { layer: { signal: "fields" } },
    { unknown: ["a"] }, { row: ["a"], extra: ["b"] }]) {
    expectRefusal({ repeat, spec }, /repeat/);
  }
  for (const repeat of [Array(10001).fill("a"),
    { row: Array(101).fill("a"), column: Array(101).fill("b") }]) {
    expectRefusal({ repeat, spec }, /repeat.*exceed/);
  }
  expectRefusal({ repeat: { row: Array(101).fill("a") }, spec:
    { repeat: { layer: Array(101).fill("b") }, spec } }, /repeat.*exceed/);
  expectRefusal({ repeat: ["a"] }, /repeat/);
});

test("S20 R2 literal quotes and escapes match splitAccessPath substring starts", () => {
  const cases: Array<[string, unknown, string[]]> = [
    ["data.O'Brien", { data: { "O'Brien": [1, 2] } }, ["data", "O'Brien"]],
    ['data.a"b', { data: { 'a"b': [1, 2] } }, ["data", 'a"b']],
    ['data."literal"', { data: { '"literal"': [1, 2] } }, ["data", '"literal"']],
    [String.raw`data.a\'b`, { data: { "a'b": [1, 2] } }, ["data", "a'b"]],
    [String.raw`data.a\\b`, { data: { "a\\b": [1, 2] } }, ["data", "a\\b"]],
    [String.raw`data['a\'b']`, { data: { "a'b": [1, 2] } }, ["data", "a'b"]],
    [String.raw`data["a\"b"]`, { data: { 'a"b': [1, 2] } }, ["data", 'a"b']],
    // A backslash moves i past b: the following quote stays literal.
    [String.raw`\a'b`, { "a'b": [1, 2] }, ["a'b"]],
    [String.raw`data[\a'b]`, { data: { "a'b": [1, 2] } }, ["data", "a'b"]]
  ];
  for (const [property, values, keys] of cases) {
    assert.deepEqual(splitAccessPath(property), keys, property);
    expectRows({ mark: "point", data: { values, format: { type: "json", property } } }, 2);
  }
  expectRefusal({ mark: "point", data: { values: { data: { "O'Brien": Array(10001).fill(0) } },
    format: { property: "data.O'Brien" } } }, /exceed 10000 rows/);
  for (const property of ["a[", 'a["b]', 'a["b', "a[]", "a]", "a]b", "a\\", "a[datum.x]", 'a["b"junk]', "a['b'junk]"]) {
    expectRefusal({ mark: "point", data: { values: { a: { b: [1, 2] } }, format: { property } } }, /format.property/);
  }
});


test("S20 R2 repeated sequences enforce expanded row totals and reject ambiguous names", () => {
  for (const stop of [5000, 5001]) {
    const spec = { repeat: { layer: ["a", "b"] },
      spec: { mark: "point", data: { sequence: { start: 0, stop } } } };
    const data = compile(spec as TopLevelSpec).spec.data!;
    assert.deepEqual(data.map(d => d.name).sort(), ["source_0", "source_1"]);
    for (const source of data) {
      assert.deepEqual(source.transform, [{ type: "sequence", start: 0, stop }]);
    }
    if (stop === 5000) expectRows(spec, 10000);
    else expectRefusal(spec, /exceed 10000 rows/);
  }
  for (const datasets of [undefined, { repeated: [] }]) {
    expectRefusal({ repeat: { layer: ["a", "b"] }, datasets,
      spec: { mark: "point", data: { name: "repeated", sequence: { start: 0, stop: 1 } } }
    }, /ambiguous.*repeated generator name/);
  }
});
