import assert from "node:assert/strict";
import { test } from "node:test";
import type { TestContext } from "node:test";
import type { logger } from "vega";
import {
  CHART_COMPACT_HEIGHT, CHART_DEFAULT_HEIGHT, buildVegaThemeConfig, createChartController, createChartView,
  prepareChartSpec, rejectingLoader, validateAndSanitizeChartSpec
} from "./chart.ts";
import type { JsonObject } from "./chart.ts";
import { FALLBACK, alpha } from "./i18n-theme.ts";
import { TestDocument, TestElement } from "./test-dom.ts";
import type { VegaLiteBridge, WsViewGlobal } from "./types.ts";

const BAR = { data: { values: [{ a: "x", b: 1 }] }, mark: "bar", encoding: { x: { field: "a", type: "nominal" }, y: { field: "b", type: "quantitative" } } };

/** Chart document: a detached root element carries data-theme; visibility is togglable. */
class ChartDoc extends TestDocument {
  documentElement = new TestElement("html", this);
  visibilityState: "visible" | "hidden" = "visible";
}

function check(spec: unknown, attrs: Record<string, string> = {}) {
  return validateAndSanitizeChartSpec(typeof spec === "string" ? spec : JSON.stringify(spec), attrs);
}
function rejects(spec: unknown, pattern: RegExp, attrs: Record<string, string> = {}) {
  const r = check(spec, attrs);
  assert.equal(r.ok, false, "expected rejection: " + JSON.stringify(spec).slice(0, 120));
  if (!r.ok) assert.match(r.reason, pattern);
}
function accepts(spec: unknown, attrs: Record<string, string> = {}) {
  const r = check(spec, attrs);
  if (!r.ok) assert.fail("expected acceptance, got: " + r.reason);
  return r;
}

test("sanitizer rejects prototype keys, external data, image marks and remote URLs", () => {
  rejects('{"mark":"bar","__proto__":{"polluted":1}}', /forbidden key "__proto__"/);
  rejects({ mark: "bar", encoding: { x: { field: "a", constructor: 1 } } }, /forbidden key "constructor"/);
  rejects({ ...BAR, data: { values: [{ prototype: 1 }] } }, /forbidden key "prototype"/);
  rejects({ data: { url: "https://example.com/d.csv" }, mark: "bar" }, /data\.url/);
  rejects({ layer: [{ data: { url: "d.json" }, mark: "line" }] }, /data\.url/);
  rejects({ transform: [{ lookup: "k", from: { data: { url: "x.json" }, key: "k" } }], ...BAR }, /data\.url/);
  rejects({ datasets: { remote: { url: "https://x" } }, data: { name: "remote" }, mark: "bar" }, /datasets URLs/);
  rejects({ ...BAR, mark: "image" }, /image marks/);
  rejects({ ...BAR, mark: { type: "image", width: 20 } }, /image marks/);
  rejects({ layer: [{ ...BAR, mark: "image" }] }, /image marks/);
  rejects({ ...BAR, background: "url(https://x/y.png)" }, /remote URLs/);
  rejects({ ...BAR, config: { background: "https://x/y.png" } }, /remote URLs/);
  rejects({ ...BAR, config: { image: { baseURL: "https://x/" } } }, /remote URLs/);
  rejects({ ...BAR, params: [{ name: "p", bind: { input: "range", element: "#host" } }] }, /bind elements/);
  accepts({ ...BAR, background: "#1e2024", data: { values: [{ url: "inert row value", image: "https://x" }] } });
});

test("sanitizer allowlists param and selection binds", () => {
  const param = (bind: unknown, extra: Record<string, unknown> = {}) => ({ ...BAR, params: [{ name: "p", value: "1", ...extra, bind }] });
  const point = { select: { type: "point", fields: ["a"] } };
  // vega-view form() would turn these into <input type=image src onerror>.
  rejects(param({ input: "image", src: "https://attacker.invalid/p.png", onerror: "window.__pwned=1" }), /bind input type "image"/);
  rejects(param({ input: "text", onfocus: "window.__pwned=1" }), /bind key "onfocus"/);
  rejects(param({ input: "text", autofocus: true }), /bind key "autofocus"/);
  rejects(param({ input: "submit", formaction: "https://x" }), /bind input type "submit"/);
  rejects(param({ input: "range", style: "x" }), /bind key "style"/);
  rejects(param({ element: "#host" }), /bind elements/);
  rejects(param({ input: "range", element: "#host" }), /bind elements/);
  rejects(param({ a: { input: "radio", element: "#host" } }, point), /bind elements/);
  rejects(param({ a: { input: "radio", options: [{ element: "#host" }] } }, point), /bind elements/);
  rejects(param({ a: { input: "image", src: "https://x" } }, point), /bind input type "image"/);
  rejects(param({ a: { b: { input: "radio" } } }, point), /per-field bind "a"/);
  rejects(param({ onerror: { input: "text" } }), /requires an input type/);
  rejects(param("brush"), /bind "brush"/);
  rejects(param({ legend: { type: "click" } }, point), /legend bind/);
  rejects(param({ legend: "dblclick", src: "x" }, point), /legend bind/);
  rejects({ ...BAR, selection: { s: { type: "single", bind: { input: "image", src: "https://x" } } } }, /bind input type "image"/);
  rejects({ layer: [param({ input: "text", onfocus: "x" })] }, /bind key "onfocus"/);

  accepts(param({ input: "range", min: 0, max: 10, step: 1, name: "Size ", debounce: 50 }));
  accepts(param({ input: "select", options: [null, "a", "b"], labels: ["All", "A", "B"] }));
  accepts(param({ input: "radio", options: ["a", "b"] }));
  accepts(param({ input: "checkbox" }));
  accepts(param({ input: "text", placeholder: "filter" }));
  accepts(param("legend", point));
  accepts(param("scales", { select: "interval" }));
  accepts(param({ legend: "dblclick" }, point));
  accepts(param({ a: { input: "radio", options: ["x", "y"] } }, point));
  accepts({ ...BAR, selection: { s: { type: "single", bind: { input: "range", min: 1, max: 5 } } } });
  accepts({ ...BAR, data: { values: [{ a: "x", b: 1, bind: "inert row value" }] } });
});

test("sanitizer gates $schema to Vega-Lite v4-v6 and rejects raw Vega", () => {
  for (const v of ["v4", "v5", "v6", "v5.23.0", "v4.17"]) {
    accepts({ $schema: "https://vega.github.io/schema/vega-lite/" + v + ".json", ...BAR });
  }
  accepts(BAR);
  rejects({ $schema: "https://vega.github.io/schema/vega/v5.json", ...BAR }, /Vega-Lite/);
  rejects({ $schema: "https://vega.github.io/schema/vega-lite/v3.json", ...BAR }, /Vega-Lite/);
  rejects({ $schema: "http://vega.github.io/schema/vega-lite/v5.json", ...BAR }, /Vega-Lite/);
  rejects({ $schema: 5, ...BAR }, /Vega-Lite/);
});

test("sanitizer validates literal hrefs with safeURL", () => {
  rejects({ ...BAR, mark: { type: "bar", href: "javascript:alert(1)" } }, /unsafe href/);
  rejects({ ...BAR, encoding: { href: { value: "java\u0000script:alert(1)" } } }, /unsafe href/);
  rejects({ ...BAR, encoding: { href: { condition: { test: "true", value: "data:text/html,x" }, value: "https://ok" } } }, /unsafe href/);
  accepts({ ...BAR, encoding: { href: { field: "link" } }, mark: { type: "bar", href: "https://example.com/a" } });
  accepts({ ...BAR, mark: { type: "bar", href: "mailto:a@example.com" } });
});

test("sanitizer enforces byte, depth and inline row caps", () => {
  rejects("", /empty/);
  rejects("   ", /empty/);
  rejects("{not json", /invalid JSON/);
  rejects("[1,2]", /JSON object/);
  rejects("null", /JSON object/);
  rejects(JSON.stringify({ ...BAR, description: "x".repeat(256 * 1024) }), /256 KiB/);
  // Multi-byte text crosses the byte cap before the code-unit count does.
  rejects(JSON.stringify({ ...BAR, description: "가".repeat(90 * 1024) }), /256 KiB/);
  let deep: unknown = 1;
  for (let i = 0; i < 40; i++) deep = { n: deep };
  rejects({ ...BAR, usermeta: deep }, /deeper than 32/);
  let ok: unknown = 1;
  for (let i = 0; i < 20; i++) ok = { n: ok };
  accepts({ ...BAR, usermeta: ok });
  const rows = (n: number) => Array.from({ length: n }, (_, i) => ({ i }));
  assert.equal(accepts({ ...BAR, data: { values: rows(10000) } }).rows, 10000);
  rejects({ ...BAR, data: { values: rows(10001) } }, /10000 rows/);
  rejects({ ...BAR, data: { values: rows(6000) }, datasets: { extra: rows(4001) } }, /10000 rows/);
  rejects({ layer: [{ ...BAR, data: { values: rows(5001) } }, { ...BAR, data: { values: rows(5000) } }] }, /10000 rows/);
});

test("sanitizer bounds data.sequence generators into the shared row cap", () => {
  const seq = (sequence: unknown) => ({ data: { sequence }, mark: "tick", encoding: { x: { field: "data", type: "quantitative" } } });
  rejects(seq({ start: 0, stop: 200000000, as: "x" }), /data\.sequence generates more than 10000 rows/);
  rejects(seq({ start: 0, stop: 10, step: 0 }), /data\.sequence step must not be 0/);
  rejects(seq({ start: 0, stop: 10, step: -1 }), /data\.sequence step never reaches stop/);
  rejects(seq({ start: "0", stop: 10 }), /data\.sequence start, stop and step must be finite/);
  rejects(seq(5), /data\.sequence must be/);
  rejects('{"data":{"sequence":{"start":0,"stop":1e999}},"mark":"tick"}', /must be finite/);
  rejects('{"data":{"sequence":{"start":-1e308,"stop":1e308}},"mark":"tick"}', /more than 10000 rows/);
  assert.equal(accepts(seq({ start: 0, stop: 100, step: 0.5, as: "x" })).rows, 200);
  assert.equal(accepts(seq({ start: 10, stop: 0, step: -1 })).rows, 10);
  assert.equal(accepts(seq({ start: 0, stop: 10000 })).rows, 10000);
  const rows = (n: number) => Array.from({ length: n }, (_, i) => ({ i }));
  rejects({ data: { values: rows(9000) }, layer: [{ mark: "bar" }, seq({ start: 0, stop: 2000 })] }, /10000 rows/);
});

test("sanitizer bounds data.graticule density and extents", () => {
  const geo = (graticule: unknown) => ({ data: { graticule }, mark: "geoshape", projection: { type: "orthographic" } });
  accepts(geo(true));
  accepts(geo({ step: [15, 15] }));
  accepts(geo({ stepMinor: [1, 1], stepMajor: [30, 30] }));
  accepts(geo({ extent: [[-90, -45], [90, 45]], precision: 1 }));
  rejects(geo({ step: [0.01, 0.01] }), /graticule is too dense/);
  rejects(geo({ precision: 0.001 }), /graticule is too dense/);
  rejects(geo({ extent: [[-1e9, -90], [1e9, 90]] }), /graticule is too dense/);
  rejects(geo({ stepMinor: [0, 10] }), /must be positive/);
  rejects(geo({ precision: -1 }), /must be positive/);
  rejects(geo({ stepMajor: "x" }), /steps and precision must be finite/);
  rejects(geo({ extentMinor: [-180, 180] }), /graticule extents/);
  rejects('{"data":{"graticule":{"extentMajor":[[-180,-90],[1e999,90]]}},"mark":"geoshape"}', /graticule extents/);
  rejects('{"data":{"graticule":{"step":[1e-320,10]}},"mark":"geoshape"}', /graticule is too dense/);
  rejects(geo(5), /true or an object/);
});

test("sanitizer bounds impute keyvals sequences in transforms and encodings", () => {
  const imp = (keyvals: unknown) => ({ ...BAR, transform: [{ impute: "b", key: "a", keyvals }] });
  rejects(imp({ start: 0, stop: 100000000 }), /impute keyvals generates more than 10000 rows/);
  rejects(imp({ start: 0, stop: 5, step: 0 }), /impute keyvals step must not be 0/);
  rejects(imp({ start: 5, stop: 0 }), /impute keyvals step never reaches stop/);
  rejects({ ...BAR, encoding: { ...BAR.encoding, y: { field: "b", type: "quantitative", impute: { keyvals: { start: 0, stop: 1e9, step: 1 } } } } }, /impute keyvals generates more than/);
  assert.equal(accepts(imp({ start: 0, stop: 50, step: 5 })).rows, 11);
  assert.equal(accepts(imp(["x", "y"])).rows, 1);
  assert.equal(accepts({ ...BAR, encoding: { ...BAR.encoding, y: { field: "b", type: "quantitative", impute: { value: 0 } } } }).rows, 1);
});

test("sanitizer bounds density, loess and regression sampling and bin counts", () => {
  const tf = (t: unknown) => ({ ...BAR, transform: [t] });
  rejects(tf({ density: "b", steps: 1e9 }), /transform steps must be a finite number of at most 10000/);
  rejects(tf({ density: "b", maxsteps: 1e7 }), /transform maxsteps/);
  rejects(tf({ density: "b", minsteps: -1 }), /transform minsteps/);
  rejects(tf({ density: "b", steps: "many" }), /transform steps/);
  rejects('{"mark":"area","transform":[{"density":"b","steps":1e999}]}', /transform steps/);
  rejects(tf({ loess: "b", on: "a", steps: 1e6 }), /transform steps/);
  rejects(tf({ regression: "b", on: "a", steps: 1e6 }), /transform steps/);
  rejects(tf({ regression: "b", on: "a", method: "poly", order: 1e6 }), /regression order must be at most 20/);
  accepts(tf({ density: "b", steps: 200, groupby: ["a"] }));
  accepts(tf({ density: "b", minsteps: 25, maxsteps: 500 }));
  accepts(tf({ loess: "b", on: "a", bandwidth: 0.3 }));
  accepts(tf({ regression: "b", on: "a", method: "poly", order: 3 }));
  // Only sampled transforms are gated; "steps" elsewhere stays inert.
  accepts({ ...BAR, usermeta: { steps: 1e9 } });

  const binned = (bin: unknown) => ({ ...BAR, encoding: { ...BAR.encoding, x: { field: "b", type: "quantitative", bin } } });
  rejects(binned({ maxbins: 1e9 }), /bin maxbins/);
  rejects(binned({ step: 0 }), /bin step must be a positive finite number/);
  rejects(tf({ bin: { step: 1e-9, extent: [0, 100] }, field: "b", as: "bb" }), /bin step yields more than 10000 bins/);
  accepts(binned(true));
  accepts(binned({ maxbins: 20 }));
  accepts(binned({ step: 5 }));
  accepts(tf({ bin: { step: 1, extent: [0, 100] }, field: "b", as: "bb" }));
});

test("sanitizer rejects Vega sequence() calls in expression fields without blocking ordinary fields", () => {
  rejects({ ...BAR, transform: [{ calculate: "sequence(0, 1e9)", as: "s" }, { flatten: ["s"] }] }, /sequence\(\) expressions/);
  rejects({ ...BAR, transform: [{ filter: "length(sequence (0, 1e8)) > 0" }] }, /sequence\(\) expressions/);
  rejects({ ...BAR, transform: [{ filter: { and: ["sequence(0, 1e6)", { field: "b", gt: 0 }] } }] }, /sequence\(\) expressions/);
  rejects({ ...BAR, params: [{ name: "p", expr: "sequence(0, 1e9)" }] }, /sequence\(\) expressions/);
  rejects({ ...BAR, params: [{ name: "p", value: { expr: "sequence(0, 1e9)" } }] }, /sequence\(\) expressions/);
  rejects({ ...BAR, params: [{ name: "sel", select: { type: "point", toggle: "sequence(0, 1e9)" } }] }, /sequence\(\) expressions/);
  rejects({ ...BAR, encoding: { ...BAR.encoding, color: { condition: { test: "sequence(0, 1e9)", value: "red" }, value: "gray" } } }, /sequence\(\) expressions/);
  rejects({ ...BAR, encoding: { ...BAR.encoding, x: { ...BAR.encoding.x, axis: { labelExpr: "sequence(0, 1e9)" } } } }, /sequence\(\) expressions/);
  rejects({ ...BAR, signals: [{ name: "s", update: "sequence(0, 1e9)" }] }, /sequence\(\) expressions/);
  rejects({ ...BAR, encoding: { ...BAR.encoding, tooltip: { signal: "sequence(0, 1e9)" } } }, /sequence\(\) expressions/);

  accepts({ ...BAR, transform: [{ calculate: "datum.b * 2", as: "b2" }] });
  accepts({ ...BAR, transform: [{ calculate: "datum.sequence + 1", as: "s2" }] });
  accepts({ ...BAR, transform: [{ calculate: "my_sequence(datum.b)", as: "s3" }] });
  accepts({
    data: { values: [{ sequence: "a", calculate: "sequence(0, 1e9)", b: 1 }] },
    mark: "bar",
    encoding: { x: { field: "sequence", type: "nominal" }, y: { field: "b", type: "quantitative" } }
  });
  accepts({ ...BAR, transform: [{ filter: { field: "a", equal: "sequence(0, 1)" } }] });
});

test("sanitizer clamps step sizes and config.view sizes and rejects non-finite sizes", () => {
  const stepped = accepts({ ...BAR, width: { step: 1e6 }, height: { step: 0.1 } });
  assert.deepEqual(stepped.spec.width, { step: 200 });
  assert.deepEqual(stepped.spec.height, { step: 2 });
  assert.equal(stepped.autoHeight, false);
  assert.deepEqual(accepts({ ...BAR, width: { step: 1e6, for: "position" } }).spec.width, { step: 200, for: "position" });
  assert.deepEqual(accepts({ ...BAR, width: { step: 24 } }).spec.width, { step: 24 });
  assert.equal(accepts({ ...BAR, width: "container" }).spec.width, "container");
  const multi = accepts({ hconcat: [{ ...BAR, width: { step: 5000 } }, { ...BAR, height: 10 }] });
  assert.deepEqual((multi.spec.hconcat as JsonObject[])[0]!.width, { step: 200 });
  rejects('{"mark":"bar","width":1e999}', /width must be a finite number/);
  rejects('{"mark":"bar","height":{"step":1e999}}', /height\.step must be a finite number/);
  rejects({ ...BAR, width: { step: "x" } }, /width\.step must be a finite number/);
  rejects('{"vconcat":[{"mark":"bar","width":-1e999}]}', /width must be a finite number/);

  const cfg = accepts({ ...BAR, config: { view: { stroke: "#000", continuousWidth: 1e6, continuousHeight: 10, discreteWidth: { step: 900 }, discreteHeight: 5000, step: 0, width: 99999 } } });
  assert.deepEqual((cfg.spec.config as JsonObject).view, {
    stroke: "#000", continuousWidth: 1200, continuousHeight: 120, discreteWidth: { step: 200 }, discreteHeight: 1200, step: 2, width: 1200
  });
  rejects('{"mark":"bar","config":{"view":{"continuousWidth":1e999}}}', /config\.view\.continuousWidth must be a finite number/);
  rejects('{"mark":"bar","config":{"view":{"step":-1e999}}}', /config\.view\.step must be a finite number/);
  rejects({ ...BAR, config: { view: { discreteHeight: { step: null } } } }, /config\.view\.discreteHeight\.step/);
});

test("height attribute wins over spec height; both clamp to 120..1200", () => {
  const spec = { ...BAR, height: 500, width: 5000 };
  const attrWins = accepts(spec, { height: "360" });
  assert.equal(attrWins.height, 360);
  assert.equal(attrWins.spec.height, 360);
  assert.equal(attrWins.spec.width, 1200);
  assert.equal(attrWins.autoHeight, false);
  const specApplies = accepts(spec, { height: "auto" });
  assert.equal(specApplies.height, 500);
  assert.equal(accepts(spec).height, 500);
  assert.equal(accepts({ ...BAR, height: 40 }).height, 120);
  assert.equal(accepts(BAR, { height: "99999" }).height, 1200);
  assert.equal(accepts(BAR, { height: "50" }).height, 120);
  for (const bad of ["auto", "", "-5", "0", "12px", "abc"]) {
    const r = accepts(BAR, { height: bad });
    assert.equal(r.height, null, bad);
    assert.equal(r.autoHeight, true, bad);
  }
  assert.equal(accepts({ ...BAR, height: { step: 20 } }).autoHeight, false);
  assert.equal(accepts({ hconcat: [{ ...BAR, width: 9000 }, { ...BAR, height: 10 }] }).spec.hconcat instanceof Array, true);
  const multi = accepts({ hconcat: [{ ...BAR, width: 9000 }, { ...BAR, height: 10 }] });
  assert.deepEqual((multi.spec.hconcat as JsonObject[]).map(v => [v.width, v.height]), [[1200, undefined], [undefined, 120]]);
  assert.equal(multi.multiView, true);
});

test("render specs fit single views to the container and leave multi-view layout alone", () => {
  const single = accepts(BAR);
  const wide = prepareChartSpec(single, 700, false);
  assert.equal(wide.fitsContainer, true);
  assert.equal(wide.spec.width, "container");
  assert.deepEqual(wide.spec.autosize, { type: "fit-x", contains: "padding" });
  assert.equal(wide.spec.height, CHART_DEFAULT_HEIGHT);
  assert.equal(prepareChartSpec(single, 320, true).spec.height, CHART_COMPACT_HEIGHT);
  assert.equal(single.spec.width, undefined, "render preparation never mutates the sanitized spec");
  const narrow = accepts({ ...BAR, width: 240 });
  assert.equal(prepareChartSpec(narrow, 700, false).fitsContainer, false);
  assert.equal(prepareChartSpec(narrow, 700, false).spec.width, 240);
  assert.equal(prepareChartSpec(narrow, 200, true).spec.width, "container");
  const fixed = prepareChartSpec(accepts(BAR, { height: "400" }), 320, true);
  assert.equal(fixed.spec.height, 400);
  const facet = prepareChartSpec(accepts({ ...BAR, facet: { field: "a" }, spec: { mark: "bar" } }), 320, true);
  assert.equal(facet.fitsContainer, false);
  assert.equal(facet.spec.width, undefined);
  assert.equal(facet.spec.autosize, undefined);
});

test("rejecting loader never loads and only resolves safe hrefs", async () => {
  await assert.rejects(rejectingLoader.load("https://example.com/data.json"));
  await assert.rejects(rejectingLoader.http("https://example.com/data.json", {}));
  await assert.rejects(rejectingLoader.file("/etc/passwd"));
  assert.deepEqual(await rejectingLoader.sanitize("https://example.com/a", { context: "href" }), { href: "https://example.com/a", target: "_blank", rel: "noopener noreferrer" });
  assert.equal((await rejectingLoader.sanitize("docs/page", { context: "href" })).href, "docs/page");
  await assert.rejects(rejectingLoader.sanitize("javascript:alert(1)", { context: "href" }));
  await assert.rejects(rejectingLoader.sanitize(" JaVaScRiPt:alert(1)", { context: "href" }));
  await assert.rejects(rejectingLoader.sanitize("data:text/html,x", { context: "href" }));
  await assert.rejects(rejectingLoader.sanitize("https://example.com/i.png", { context: "image" }));
  await assert.rejects(rejectingLoader.sanitize("", { context: "href" }));
});

function stubComputedStyle(t: TestContext, vars: Record<string, string> = {}) {
  const original = Object.getOwnPropertyDescriptor(globalThis, "getComputedStyle");
  Object.defineProperty(globalThis, "getComputedStyle", {
    configurable: true, writable: true,
    value: () => ({ getPropertyValue: (name: string) => vars[name] ?? "", color: "" })
  });
  t.after(() => {
    if (original) Object.defineProperty(globalThis, "getComputedStyle", original);
    else Reflect.deleteProperty(globalThis, "getComputedStyle");
  });
}

test("theme config maps dark and light --wb-* palettes and compact layout", t => {
  stubComputedStyle(t, { "--wb-sans": "Test Sans, sans-serif" });
  const doc = new ChartDoc();
  const dark = buildVegaThemeConfig(doc.doc, false) as Record<string, any>;
  const d = FALLBACK.dark;
  assert.equal(dark.background, "transparent");
  assert.deepEqual(dark.view, { stroke: "transparent" });
  assert.equal(dark.font, "Test Sans, sans-serif");
  assert.equal(dark.axis.gridColor, alpha(d.fg, 0.12));
  assert.equal(dark.axis.domainColor, alpha(d.fg, 0.12));
  assert.equal(dark.axis.labelColor, d.mutedFg);
  assert.equal(dark.axis.titleColor, d.fg);
  assert.deepEqual(dark.range.category.slice(0, 6), [d.primary, d.ok, d.warn, d.fail, d.hot, d.onPhThink]);
  assert.equal(dark.range.category.includes(d.phThink), false, "dark fill tone stays out of the categorical range");
  assert.equal(dark.legend.orient, undefined);
  assert.equal(dark.axis.labelFontSize, 11);
  assert.equal(dark.axis.labelOverlap, true);
  assert.equal(dark.rule.color, d.mutedFg, "rules never fall back to Vega-Lite's black");
  assert.equal(dark.tick.color, d.primary);

  doc.documentElement.setAttribute("data-theme", "light");
  const light = buildVegaThemeConfig(doc.doc, true) as Record<string, any>;
  const l = FALLBACK.light;
  assert.equal(light.axis.gridColor, alpha(l.fg, 0.14));
  assert.equal(light.axis.labelColor, l.mutedFg);
  assert.deepEqual(light.range.category.slice(0, 6), [l.primary, l.ok, l.warn, l.fail, l.hot, l.phThink]);
  assert.equal(light.padding, 6);
  assert.equal(light.axis.labelFontSize, 10);
  assert.equal(light.axis.titleFontSize, 10.5);
  assert.equal(light.axis.labelLimit, 80);
  assert.equal(light.legend.orient, "bottom");
  assert.equal(light.legend.labelFontSize, 10);
  assert.equal(light.legend.columns, 2);
  assert.equal(doc.body.children.length, 0, "palette probe is removed");
});

interface BridgeLog {
  compile: Array<{ spec: JsonObject; opts: { config: Record<string, any> } }>;
  parse: Array<{ spec: unknown; config: unknown; opt: unknown }>;
  views: FakeView[];
}
class FakeView {
  runtime: unknown; opts: Record<string, unknown>; tooltipHandler: unknown = null;
  finalized = 0; widths: number[] = []; runs = 0;
  constructor(runtime: unknown, opts: Record<string, unknown>) { this.runtime = runtime; this.opts = opts; }
  get logger() { return this.opts.logger as ReturnType<typeof logger>; }
  tooltip(h: unknown) { this.tooltipHandler = h; return this; }
  width(w: number) { this.widths.push(w); return this; }
  runAsync() { this.runs++; return Promise.resolve(this); }
  finalize() { this.finalized++; return this; }
}
const INTERPRETER = { interpreter: true };
function fakeBridge(): { bridge: VegaLiteBridge; log: BridgeLog } {
  const log: BridgeLog = { compile: [], parse: [], views: [] };
  const bridge = {
    compile(spec: JsonObject, opts: { config: Record<string, any> }) { log.compile.push({ spec, opts }); return { spec: { compiled: log.compile.length } }; },
    parse(spec: unknown, config: unknown, opt: unknown) { log.parse.push({ spec, config, opt }); return { runtime: true }; },
    View: class extends FakeView { constructor(r: unknown, o: Record<string, unknown>) { super(r, o); log.views.push(this); } },
    expressionInterpreter: INTERPRETER,
    warnLogLevel: 2
  };
  return { bridge: bridge as unknown as VegaLiteBridge, log };
}

test("render path compiles Vega-Lite, parses ASTs and runs the interpreter with the rejecting loader", t => {
  stubComputedStyle(t);
  const doc = new ChartDoc();
  const { bridge, log } = fakeBridge();
  const container = doc.createElement("div");
  const tooltip = () => {};
  const config = buildVegaThemeConfig(doc.doc, false);
  const view = createChartView(bridge, { mark: "bar" }, config, container.dom, tooltip) as unknown as FakeView;
  assert.deepEqual(log.compile[0]!.spec, { mark: "bar" });
  assert.equal(log.compile[0]!.opts.config, config);
  assert.deepEqual(log.parse[0], { spec: { compiled: 1 }, config: undefined, opt: { ast: true } });
  assert.equal(view.opts.renderer, "svg");
  assert.equal(view.opts.expr, INTERPRETER);
  assert.equal(view.opts.loader, rejectingLoader);
  assert.equal(view.opts.logLevel, 2);
  assert.equal(view.opts.container, container);
  assert.equal(view.tooltipHandler, tooltip);
});

class FakeResizeObserver {
  static all: FakeResizeObserver[] = [];
  cb: (entries: Array<{ contentRect: { width: number } }>) => void;
  targets: unknown[] = [];
  disconnected = false;
  constructor(cb: (entries: Array<{ contentRect: { width: number } }>) => void) { this.cb = cb; FakeResizeObserver.all.push(this); }
  observe(t: unknown) { this.targets.push(t); }
  disconnect() { this.disconnected = true; }
  fire(width: number) { this.cb([{ contentRect: { width } }]); }
}

interface FixtureTimers { queued: Array<() => void>; cleared: number[]; sync: boolean }

// sync timers run the deferred observer work inline so tests can assert right
// after fire(); queued timers expose the one-task deferral itself.
function controllerFixture(t: TestContext, source: string, attrs: Record<string, string> = {}, bridgeOverride?: VegaLiteBridge, timers: FixtureTimers = { queued: [], cleared: [], sync: true }) {
  stubComputedStyle(t);
  FakeResizeObserver.all = [];
  const doc = new ChartDoc();
  let nextTimer = 0;
  const global = {
    innerWidth: 1000,
    setTimeout(fn: () => void) {
      if (timers.sync) { fn(); return 0; }
      timers.queued.push(fn);
      return ++nextTimer;
    },
    clearTimeout(id: number) { timers.cleared.push(id); }
  } as unknown as WsViewGlobal;
  const { bridge, log } = fakeBridge();
  const errors: string[] = [];
  const chart = createChartController({ attrs, source }, {
    onError: reason => errors.push(reason),
    doc: doc.doc, global, bridge: bridgeOverride === undefined ? bridge : bridgeOverride,
    ResizeObserver: FakeResizeObserver as unknown as typeof ResizeObserver
  });
  doc.body.appendChild(chart.el as unknown as TestElement);
  const shell = chart.el as unknown as TestElement;
  return { doc, chart, log, shell, errors, ro: FakeResizeObserver.all[0] };
}

test("sandbox rejections render an error card without Vega work", t => {
  const hostile = '{"data":{"url":"https://evil.example/x"},"mark":"bar","title":"<img src=x onerror=alert(1)>"}';
  const rejected = controllerFixture(t, hostile);
  const card = rejected.shell.querySelector(".wsv-chart-err")!;
  assert.ok(card);
  assert.equal(card.querySelector(".wsv-chart-err-title")!.textContent, "Chart unavailable");
  assert.match(card.querySelector(".wsv-chart-err-reason")!.textContent, /data\.url/);
  assert.equal(card.querySelector("code")!.textContent, hostile, "raw JSON preview is text only");
  assert.equal(rejected.shell.querySelector("img"), null);
  assert.equal(rejected.log.compile.length, 0);
  assert.equal(rejected.shell.getAttribute("aria-label"), "Chart");
  assert.equal(rejected.ro, undefined, "no observer for a terminal error card");
  rejected.chart.render();
  rejected.chart.refreshTheme();
  rejected.chart.destroy();
  assert.deepEqual(rejected.errors, [card.querySelector(".wsv-chart-err-reason")!.textContent]);

  const titled = controllerFixture(t, '{"mark":"image"}', { title: "Latency" });
  assert.equal(titled.shell.getAttribute("aria-label"), "Latency");
  assert.equal(titled.shell.querySelector(".wsv-chart-title")!.textContent, "Latency");
  assert.equal(titled.shell.querySelector(".wsv-chart-err-title")!.textContent, "Chart unavailable: Latency");
  assert.equal(titled.log.compile.length, 0);
});

test("charts defer until visible with width, coalesce theme changes and resize by >= 2px", async t => {
  const f = controllerFixture(t, JSON.stringify(BAR));
  assert.ok(f.ro);
  assert.equal(f.ro.targets[0], f.shell.querySelector(".wsv-chart-stage"));
  f.chart.render();
  f.ro.fire(0);
  assert.equal(f.log.compile.length, 0, "zero width performs no work");

  f.doc.visibilityState = "hidden";
  f.ro.fire(640);
  f.chart.refreshTheme();
  assert.equal(f.log.compile.length, 0, "hidden documents perform no work");
  f.doc.visibilityState = "visible";
  f.doc.emit("visibilitychange");
  assert.equal(f.log.compile.length, 1, "pending width and theme coalesce into one render");
  assert.equal(f.log.compile[0]!.spec.width, "container");
  assert.equal(f.log.compile[0]!.spec.height, CHART_DEFAULT_HEIGHT);
  assert.equal(f.log.compile[0]!.opts.config.legend.orient, undefined);
  const first = f.log.views[0]!;

  f.ro.fire(641);
  assert.deepEqual(first.widths, [], "1px jitter is ignored");
  f.ro.fire(700);
  assert.deepEqual(first.widths, [700], "container-width views resize in place");
  assert.equal(f.log.compile.length, 1);

  f.ro.fire(360);
  assert.equal(f.log.compile.length, 2, "crossing the compact threshold recompiles");
  assert.equal(first.finalized, 1, "previous view is finalized before re-render");
  assert.equal(f.log.compile[1]!.opts.config.legend.orient, "bottom");
  assert.equal(f.log.compile[1]!.spec.height, CHART_COMPACT_HEIGHT);

  f.chart.refreshTheme();
  assert.equal(f.log.compile.length, 3, "theme refresh re-renders while visible");
  assert.equal(f.log.views[1]!.finalized, 1);

  const live = f.log.views[2]!;
  const handler = live.tooltipHandler as (h: unknown, e: unknown, i: unknown, v: unknown) => void;
  handler(null, { clientX: 900, clientY: 20 }, null, { title: "Bar", a: "<b>x</b>", b: 1 });
  const tip = f.doc.body.querySelector(".wsv-chart-tip")!;
  assert.ok(tip);
  assert.equal(tip.hidden, false);
  assert.equal(tip.querySelector(".wsv-chart-tip-title")!.textContent, "Bar");
  assert.equal(tip.querySelectorAll(".wsv-chart-tip-row").length, 2);
  assert.equal(tip.querySelector("b"), null, "datum text is never parsed as markup");
  assert.equal(tip.style.transform, "translateX(-100%)");
  handler(null, { clientX: 10, clientY: 20 }, null, null);
  assert.equal(tip.hidden, true);

  await Promise.resolve();
  f.chart.destroy();
  assert.equal(live.finalized, 1);
  assert.equal(f.ro.disconnected, true);
  assert.equal(f.doc.listeners.get("visibilitychange")!.size, 0);
  assert.equal(f.doc.body.querySelector(".wsv-chart-tip"), null, "tooltip DOM is removed");
  f.ro.fire(900);
  f.chart.refreshTheme();
  assert.equal(f.log.compile.length, 3, "destroyed charts do no work");
});

test("observer deliveries defer the render one task, coalesce, and cancel on destroy", t => {
  const timers: FixtureTimers = { queued: [], cleared: [], sync: false };
  const f = controllerFixture(t, JSON.stringify(BAR), {}, undefined, timers);
  f.ro!.fire(600);
  f.ro!.fire(640);
  assert.equal(f.log.compile.length, 0, "no Vega work inside the observer delivery");
  assert.equal(timers.queued.length, 1, "deliveries coalesce into one task");
  timers.queued.shift()!();
  assert.equal(f.log.compile.length, 1);
  assert.equal(f.log.compile[0]!.spec.width, "container");
  f.ro!.fire(700);
  assert.equal(timers.queued.length, 1);
  f.chart.destroy();
  assert.deepEqual(timers.cleared, [2], "destroy cancels the pending task");
  assert.deepEqual(f.log.views[0]!.widths, []);
});

test("synchronous theme and visibility pumps cancel a queued observer pump", t => {
  const timers: FixtureTimers = { queued: [], cleared: [], sync: false };
  const f = controllerFixture(t, JSON.stringify(BAR), {}, undefined, timers);
  f.ro!.fire(600);
  assert.equal(timers.queued.length, 1);
  f.chart.refreshTheme();
  assert.equal(f.log.compile.length, 1, "theme refresh renders synchronously");
  assert.deepEqual(timers.cleared, [1], "refreshTheme drops the queued pump");
  f.ro!.fire(640);
  assert.equal(timers.queued.length, 2);
  f.doc.emit("visibilitychange");
  assert.deepEqual(timers.cleared, [1, 2], "visibilitychange drops the queued pump");
  f.chart.destroy();
  assert.deepEqual(timers.cleared, [1, 2], "nothing left to cancel");
});

test("author-constrained widths stay fixed until the container becomes narrower", t => {
  const f = controllerFixture(t, JSON.stringify({ ...BAR, width: 500 }));
  f.ro!.fire(800);
  assert.equal(f.log.compile[0]!.spec.width, 500);
  f.ro!.fire(760);
  assert.equal(f.log.compile.length, 1);
  assert.deepEqual(f.log.views[0]!.widths, [], "fixed-width views ignore container resizes");
  f.ro!.fire(450);
  assert.equal(f.log.compile.length, 2);
  assert.equal(f.log.compile[1]!.spec.width, "container");
});

test("compile and run failures turn into an error card and stop observing", async t => {
  const { bridge } = fakeBridge();
  const throwing = { ...bridge, compile() { throw new Error("Invalid spec\nstack"); } } as unknown as VegaLiteBridge;
  const f = controllerFixture(t, JSON.stringify(BAR), {}, throwing);
  f.ro!.fire(600);
  assert.equal(f.shell.querySelector(".wsv-chart-err-reason")!.textContent, "render failed: Invalid spec");
  assert.equal(f.shell.querySelector(".wsv-chart-stage")!.hidden, true);
  assert.equal(f.ro!.disconnected, true);
  assert.deepEqual(f.errors, ["render failed: Invalid spec"]);

  const failing = fakeBridge();
  const rejectRun = {
    ...failing.bridge,
    View: class extends FakeView { override runAsync() { return Promise.reject(new Error("boom")); } }
  } as unknown as VegaLiteBridge;
  const g = controllerFixture(t, JSON.stringify(BAR), {}, rejectRun);
  g.ro!.fire(600);
  await new Promise<void>(resolve => queueMicrotask(resolve));
  await Promise.resolve();
  assert.equal(g.shell.querySelector(".wsv-chart-err-reason")!.textContent, "render failed: boom");
  assert.deepEqual(g.errors, ["render failed: boom"]);
});

test("Vega logger errors produce one fallback even with duplicate logs and a late run rejection", async t => {
  const f = controllerFixture(t, JSON.stringify(BAR));
  t.after(() => f.chart.destroy());
  f.ro!.fire(600);
  const view = f.log.views[0]!;
  let rejectRun!: (error: Error) => void;
  view.runAsync = () => new Promise<never>((_, reject) => { rejectRun = reject; });
  f.ro!.fire(620);
  view.logger.error(new Error("invalid format\nstack detail"));
  view.logger.error(new Error("secondary error"));
  assert.equal(view.finalized, 0, "logging does not tear down Vega mid-run");
  await Promise.resolve();
  assert.deepEqual(f.errors, ["render failed: invalid format"]);

  rejectRun(new Error("late rejection"));
  await Promise.resolve();
  assert.deepEqual(f.errors, ["render failed: invalid format"]);
  assert.equal(f.shell.querySelectorAll(".wsv-chart-err").length, 1);
  assert.equal(f.shell.querySelector(".wsv-chart-err-reason")!.textContent, f.errors[0]);
  assert.equal(view.finalized, 1);
  assert.equal(f.ro!.disconnected, true);
});

test("Vega warnings stay nonfatal and an in-place resize preserves a queued logger error", async t => {
  const warn = t.mock.method(console, "warn", () => {});
  const f = controllerFixture(t, JSON.stringify(BAR));
  t.after(() => f.chart.destroy());
  f.ro!.fire(600);
  const view = f.log.views[0]!;
  view.logger.warn("ordinary warning");
  await Promise.resolve();
  assert.equal(warn.mock.callCount(), 1);
  assert.deepEqual(f.errors, []);
  assert.equal(f.shell.querySelector(".wsv-chart-err"), null);

  view.logger.error(new Error("dataflow failed"));
  f.ro!.fire(620);
  assert.equal(view.runs, 2, "resize runs the same view again");
  await Promise.resolve();
  assert.deepEqual(f.errors, ["render failed: dataflow failed"]);
  assert.equal(view.finalized, 1);
});

test("queued Vega logger errors are ignored after view replacement or disposal", async t => {
  const f = controllerFixture(t, JSON.stringify(BAR));
  f.ro!.fire(600);
  const first = f.log.views[0]!;
  first.logger.error(new Error("obsolete"));
  f.chart.refreshTheme();
  await Promise.resolve();
  const current = f.log.views[1]!;
  assert.equal(first.finalized, 1);
  assert.equal(current.finalized, 0);
  assert.deepEqual(f.errors, []);

  current.logger.error(new Error("detached"));
  f.chart.destroy();
  await Promise.resolve();
  assert.equal(current.finalized, 1);
  assert.deepEqual(f.errors, []);
  assert.equal(f.shell.querySelector(".wsv-chart-err"), null);
});

test("late render failures after resize or teardown stay silent", async t => {
  const { bridge } = fakeBridge();
  const runs: Array<(err: Error) => void> = [];
  const deferred = {
    ...bridge,
    View: class extends FakeView {
      override runAsync() { return new Promise<never>((_, reject) => runs.push(reject)); }
    }
  } as unknown as VegaLiteBridge;
  const f = controllerFixture(t, JSON.stringify(BAR), {}, deferred);
  f.ro!.fire(600);
  f.ro!.fire(620);
  assert.equal(runs.length, 2);
  runs[0]!(new Error("obsolete"));
  await Promise.resolve();
  assert.deepEqual(f.errors, []);
  f.chart.destroy();
  runs[1]!(new Error("detached"));
  await Promise.resolve();
  assert.deepEqual(f.errors, []);
  assert.equal(f.shell.querySelector(".wsv-chart-err"), null);
});
