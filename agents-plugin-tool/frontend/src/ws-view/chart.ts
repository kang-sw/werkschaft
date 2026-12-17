// <v:chart> runtime: pure-JSON Vega-Lite sandbox, theme mapping, responsive
// layout and lifecycle. Bundled only into the lazy wb-vega-lite bundle
// (vega-lite-classic.ts publishes it as __wbVegaLite.mountChart); the ws-view
// bundle must not import this module at runtime.
import { logger, type Loader, type View as VegaView } from "vega";
import { alpha, isDarkTheme, resolvePalette } from "./i18n-theme.ts";
import { chartSourceRows, isPlainObject, VIEW_CHILD_LISTS } from "./chart-sources.ts";
import { errorText } from "./feedback.ts";
import { safeURL } from "./sanitize.ts";
import type { ChartBlockSpec, ChartController, ChartMountDeps, VegaLiteBridge } from "./types.ts";

export const CHART_MAX_BYTES = 256 * 1024;
export const CHART_MAX_DEPTH = 32;
export const CHART_MAX_ROWS = 10000;
export const CHART_MIN_SIZE = 120;
export const CHART_MAX_SIZE = 1200;
/** Clamp range (px) for discrete {step} widths/heights and config.view.step. */
export const CHART_MIN_STEP = 2;
export const CHART_MAX_STEP = 200;
/** Estimated coordinate budget for one data.graticule generator. */
export const CHART_MAX_GRATICULE_POINTS = 10 * CHART_MAX_ROWS;
/** Highest polynomial regression order (Vega solves an (order+1)^2 system). */
export const CHART_MAX_REGRESSION_ORDER = 20;
/** Highest axis/legend/scale tickCount allowed in a chart spec. */
export const CHART_MAX_TICK_COUNT = 100;
/** Containers narrower than this (Companion Messenger bubbles) use the compact config. */
export const CHART_COMPACT_WIDTH = 400;
export const CHART_DEFAULT_HEIGHT = 280;
export const CHART_COMPACT_HEIGHT = 220;
/** Integer stage-width changes smaller than this never trigger resize work. */
export const CHART_RESIZE_EPSILON = 2;
const SOURCE_PREVIEW_CHARS = 4000;
const TOOLTIP_MAX_ROWS = 12;
const TOOLTIP_MAX_CHARS = 240;
const DEFAULT_SANS = 'system-ui, -apple-system, "Segoe UI", Roboto, "Noto Sans KR", sans-serif';
const VEGA_LITE_SCHEMA = /^https:\/\/vega\.github\.io\/schema\/vega-lite\/v[456](?:\.\d+)*\.json$/;
const FORBIDDEN_KEYS = new Set(["__proto__", "constructor", "prototype"]);
const MULTI_VIEW_KEYS = ["facet", "hconcat", "vconcat", "concat", "repeat"];
const URL_LIKE = /^\s*(?:[a-z][a-z0-9+.-]*:|\/\/)|url\s*\(/i;
// vega-view's generic form() binding copies every key except signal/element onto
// an <input> as an attribute (input -> type), so bind objects are allowlisted:
// only non-fetching, non-submitting input types and inert attribute keys.
const BIND_INPUT_TYPES = new Set([
  "checkbox", "radio", "select", "range", "text", "number", "color",
  "date", "time", "datetime-local", "month", "week", "search"
]);
const BIND_INPUT_KEYS = new Set(["input", "name", "min", "max", "step", "options", "labels", "debounce", "placeholder"]);
// Transforms that sample a curve per group; their step counts are bounded per group.
const SAMPLED_TRANSFORMS = ["density", "loess", "regression"];
const SAMPLE_STEP_KEYS = ["steps", "minsteps", "maxsteps"];
// d3-geo graticule defaults: [x, y] spans and steps in degrees.
const GRATICULE_MAJOR_SPAN: readonly [number, number] = [360, 180];
const GRATICULE_MINOR_SPAN: readonly [number, number] = [360, 160];
const GRATICULE_MAJOR_STEP: readonly [number, number] = [90, 360];
const GRATICULE_MINOR_STEP: readonly [number, number] = [10, 10];
const GRATICULE_PRECISION = 2.5;
const CONFIG_VIEW_SIZE_KEYS = ["continuousWidth", "continuousHeight", "discreteWidth", "discreteHeight", "width", "height"];
const FORMAT_TYPE_KEYS = new Set(["formatType", "numberFormatType", "timeFormatType", "normalizedNumberFormatType"]);
const EXPR_KEYS = new Set([...FORMAT_TYPE_KEYS, "calculate", "expr", "filter", "test", "labelExpr", "toggle", "signal", "update", "on", "clear", "translate", "zoom"]);
const EXPR_FORBIDDEN_CALL = /\b((?:time|utc)?sequence|pad|regexp)\s*\(/i;

export type JsonObject = Record<string, unknown>;

export type ChartSpecResult =
  | {
    ok: true;
    /** Sanitized spec; render paths clone it before injecting layout. */
    spec: JsonObject;
    /** Clamped explicit height in px (attribute wins over spec), or null for auto. */
    height: number | null;
    /** True when neither the attribute nor the spec sizes the height, so a default applies. */
    autoHeight: boolean;
    /** facet/concat/repeat specs keep their own layout and scroll horizontally. */
    multiView: boolean;
    rows: number;
  }
  | { ok: false; reason: string };

function own(obj: JsonObject, key: string): boolean {
  return Object.prototype.hasOwnProperty.call(obj, key);
}

function utf8Length(text: string): number {
  // Every UTF-16 code unit encodes to at most 3 UTF-8 bytes.
  if (text.length * 3 <= CHART_MAX_BYTES) return text.length;
  return new TextEncoder().encode(text).length;
}

function clampSize(n: number): number {
  return Math.min(CHART_MAX_SIZE, Math.max(CHART_MIN_SIZE, Math.round(n)));
}

function finiteNumber(v: unknown): v is number {
  return typeof v === "number" && Number.isFinite(v);
}

interface WalkState {
  imputeRows: number;
  // Keep validated counts on the original objects. Repeat normalization
  // moves data independently of the view's transforms and encoding.
  generated: Map<JsonObject, number>;
}

/**
 * Row count of a {start, stop, step?} sequence (data.sequence, impute keyvals),
 * or a rejection reason: non-finite bounds, a zero step, a step that never
 * reaches stop, or more than CHART_MAX_ROWS rows.
 */
function sequenceRows(seq: unknown, what: string): number | string {
  if (!isPlainObject(seq)) return what + " must be {start, stop, step}";
  const start = seq.start, stop = seq.stop, step = own(seq, "step") ? seq.step : 1;
  if (!finiteNumber(start) || !finiteNumber(stop) || !finiteNumber(step)) return what + " start, stop and step must be finite numbers";
  if (step === 0) return what + " step must not be 0";
  if (stop !== start && (stop > start) !== (step > 0)) return what + " step never reaches stop";
  const n = Math.ceil(Math.abs(stop - start) / Math.abs(step));
  if (!(n <= CHART_MAX_ROWS)) return what + " generates more than " + CHART_MAX_ROWS + " rows";
  return n;
}

function degreePair(v: unknown, dflt: readonly [number, number]): [number, number] | null {
  if (v === undefined) return [dflt[0], dflt[1]];
  if (finiteNumber(v)) return [v, v];
  if (Array.isArray(v) && v.length === 2 && finiteNumber(v[0]) && finiteNumber(v[1])) return [v[0], v[1]];
  return null;
}

function extentSpan(v: unknown, dflt: readonly [number, number]): [number, number] | null {
  if (v === undefined) return [dflt[0], dflt[1]];
  if (!Array.isArray(v) || v.length !== 2) return null;
  const lo = degreePair(v[0], [NaN, NaN]), hi = degreePair(v[1], [NaN, NaN]);
  if (!lo || !hi || !Array.isArray(v[0]) || !Array.isArray(v[1])) return null;
  return [Math.abs(hi[0] - lo[0]), Math.abs(hi[1] - lo[1])];
}

/** Meridian plus parallel coordinates d3-geo generates for one graticule grid. */
function graticulePoints(span: [number, number], step: [number, number], precision: number): number {
  return (span[0] / step[0] + 1) * (span[1] / precision + 1) + (span[1] / step[1] + 1) * (span[0] / precision + 1);
}

function validateGraticule(g: unknown): string | null {
  if (typeof g === "boolean") return null;
  if (!isPlainObject(g)) return "data.graticule must be true or an object";
  const extent = g.extent;
  const majorSpan = extentSpan(own(g, "extentMajor") ? g.extentMajor : extent, GRATICULE_MAJOR_SPAN);
  const minorSpan = extentSpan(own(g, "extentMinor") ? g.extentMinor : extent, GRATICULE_MINOR_SPAN);
  if (!majorSpan || !minorSpan) return "graticule extents must be [[x0, y0], [x1, y1]] finite numbers";
  const majorStep = degreePair(g.stepMajor, GRATICULE_MAJOR_STEP);
  const minorStep = degreePair(own(g, "stepMinor") ? g.stepMinor : g.step, GRATICULE_MINOR_STEP);
  const precision = own(g, "precision") ? g.precision : GRATICULE_PRECISION;
  if (!majorStep || !minorStep || !finiteNumber(precision)) return "graticule steps and precision must be finite numbers";
  if (Math.min(majorStep[0], majorStep[1], minorStep[0], minorStep[1], precision) <= 0) return "graticule steps and precision must be positive";
  const points = graticulePoints(majorSpan, majorStep, precision) + graticulePoints(minorSpan, minorStep, precision);
  if (!(points <= CHART_MAX_GRATICULE_POINTS)) return "graticule is too dense (step or precision too small)";
  return null;
}

function validateSampledTransform(t: JsonObject): string | null {
  for (const k of SAMPLE_STEP_KEYS) {
    if (!own(t, k)) continue;
    const n = t[k];
    if (!finiteNumber(n) || n < 0 || n > CHART_MAX_ROWS) return "transform " + k + " must be a finite number of at most " + CHART_MAX_ROWS;
  }
  if (own(t, "regression") && own(t, "order")) {
    const order = t.order;
    if (!finiteNumber(order) || order < 0 || order > CHART_MAX_REGRESSION_ORDER) return "regression order must be at most " + CHART_MAX_REGRESSION_ORDER;
  }
  return null;
}

function validateBin(bin: JsonObject): string | null {
  if (own(bin, "maxbins") && (!finiteNumber(bin.maxbins) || bin.maxbins > CHART_MAX_ROWS)) return "bin maxbins must be a finite number of at most " + CHART_MAX_ROWS;
  if (!own(bin, "step")) return null;
  const step = bin.step;
  if (!finiteNumber(step) || step <= 0) return "bin step must be a positive finite number";
  const ext = bin.extent;
  if (Array.isArray(ext) && ext.length === 2 && finiteNumber(ext[0]) && finiteNumber(ext[1]) && !(Math.abs(ext[1] - ext[0]) / step <= CHART_MAX_ROWS)) {
    return "bin step yields more than " + CHART_MAX_ROWS + " bins";
  }
  return null;
}

function validateInputBinding(b: JsonObject): string | null {
  if (own(b, "element")) return "external bind elements are not allowed";
  const input = b.input;
  if (typeof input !== "string" || !BIND_INPUT_TYPES.has(input)) {
    return 'bind input type "' + clip(String(input), 40) + '" is not allowed';
  }
  for (const k of Object.keys(b)) {
    if (!BIND_INPUT_KEYS.has(k)) return 'bind key "' + clip(k, 40) + '" is not allowed';
  }
  return null;
}

/**
 * Validates one parameter/selection bind. Accepted forms: "legend"/"scales",
 * {legend: "<event>"}, an allowlisted input binding, and (selections only) a
 * one-level per-field/per-channel map of input bindings.
 */
function validateParamBind(bind: unknown, selection: boolean): string | null {
  if (typeof bind === "string") {
    return bind === "legend" || bind === "scales" ? null : 'bind "' + clip(bind, 40) + '" is not allowed';
  }
  if (!isPlainObject(bind)) return "bind must be an input binding, \"legend\" or \"scales\"";
  if (own(bind, "element")) return "external bind elements are not allowed";
  if (own(bind, "input")) return validateInputBinding(bind);
  if (own(bind, "legend")) {
    return Object.keys(bind).length === 1 && typeof bind.legend === "string" ? null : 'legend bind must be {"legend": "<event>"}';
  }
  if (!selection) return "parameter bind requires an input type";
  for (const field of Object.keys(bind)) {
    const entry = bind[field];
    if (!isPlainObject(entry) || !own(entry, "input")) return 'per-field bind "' + clip(field, 40) + '" must be an input binding';
    const err = validateInputBinding(entry);
    if (err) return err;
  }
  return null;
}

function unescapeUnicode(s: string): string {
  if (!s.includes("\\u")) return s;
  return s.replace(/\\u(?:\{([0-9a-fA-F]+)\}|([0-9a-fA-F]{4}))/g, (m, brace: string | undefined, hex4: string | undefined) => {
    const cp = parseInt(brace ?? hex4!, 16);
    return cp <= 0x10FFFF ? String.fromCodePoint(cp) : m;
  });
}

function forbiddenExprCall(v: string): string | null {
  const m = EXPR_FORBIDDEN_CALL.exec(unescapeUnicode(v));
  return m ? m[1]!.toLowerCase() + "() expressions are not allowed" : null;
}

function walkSpec(
  v: unknown, depth: number, key: string, st: WalkState,
  inHref: boolean, inImage: boolean, inBind: boolean, inPredicate: boolean, inValues: boolean
): string | null {
  if (depth > CHART_MAX_DEPTH) return "specification nests deeper than " + CHART_MAX_DEPTH + " levels";
  if (typeof v === "string") {
    if ((key === "href" || (inHref && key === "value")) && !safeURL(v)) return "unsafe href URL";
    if ((key === "background" || inImage) && URL_LIKE.test(v)) return "remote URLs are not allowed in background or image settings";
    if (!inValues && (EXPR_KEYS.has(key) || (key === "legend" && inBind) || inPredicate)) {
      // Vega-Lite compiles custom format types as function calls.
      const err = forbiddenExprCall(FORMAT_TYPE_KEYS.has(key) ? v + "(" : v);
      if (err) return err;
    }
    return null;
  }
  if (Array.isArray(v)) {
    for (const item of v) {
      const err = walkSpec(item, depth + 1, key, st, inHref, inImage, inBind, inPredicate, inValues);
      if (err) return err;
    }
    return null;
  }
  if (v === null || typeof v !== "object") return null;
  if (!isPlainObject(v)) return "unsupported value";
  const keys = Object.keys(v);
  for (const k of keys) {
    if (FORBIDDEN_KEYS.has(k)) return 'forbidden key "' + k + '"';
  }
  if (key === "data") {
    if (own(v, "url")) return "external data.url is not allowed; use inline data.values";
    if (own(v, "sequence")) {
      const n = sequenceRows(v.sequence, "data.sequence");
      if (typeof n === "string") return n;
      st.generated.set(v, n);
    }
    if (own(v, "graticule")) {
      const err = validateGraticule(v.graticule);
      if (err) return err;
    }
  }
  // Impute keyvals sequences (transform or encoding channel) add at least one row per key.
  if (own(v, "keyvals") && isPlainObject(v.keyvals)) {
    const n = sequenceRows(v.keyvals, "impute keyvals");
    if (typeof n === "string") return n;
    st.imputeRows += n;
  }
  if (key === "transform" && SAMPLED_TRANSFORMS.some(t => own(v, t))) {
    const err = validateSampledTransform(v);
    if (err) return err;
  }
  if (key === "bin") {
    const err = validateBin(v);
    if (err) return err;
  }
  const isDatasets = depth === 1 && key === "datasets";
  if (isDatasets) {
    for (const k of keys) {
      const entry = v[k];
      if (isPlainObject(entry) && own(entry, "url")) return "external datasets URLs are not allowed";
    }
  }
  if (key === "mark" && v.type === "image") return "image marks are not allowed";
  if (inBind && own(v, "element")) return "external bind elements are not allowed";
  // Array items keep their list's key, so key === "params" is one param definition.
  if (key === "params" && own(v, "bind")) {
    const err = validateParamBind(v.bind, own(v, "select"));
    if (err) return err;
  }
  // Vega-Lite v4 named selections: {selection: {<name>: {type, bind}}}.
  if (key === "selection") {
    for (const k of keys) {
      const sel = v[k];
      if (isPlainObject(sel) && own(sel, "bind")) {
        const err = validateParamBind(sel.bind, true);
        if (err) return err;
      }
    }
  }
  for (const k of keys) {
    const child = v[k];
    if (k === "mark" && child === "image") return "image marks are not allowed";
    const nextValues = inValues || (k === "values" && key === "data") || isDatasets;
    const nextPred = !nextValues && ((k === "filter" || k === "test") || (inPredicate && (k === "and" || k === "or" || k === "not")));
    if (!nextValues && k === "tickCount" && (!finiteNumber(child) || child < 0 || child > CHART_MAX_TICK_COUNT)) {
      return "tickCount must be a number from 0 to " + CHART_MAX_TICK_COUNT;
    }
    if (!nextValues && key === "scale" && k === "base" && (!finiteNumber(child) || child <= 1 || child > 100)) {
      return "scale.base must be a finite number greater than 1 and at most 100";
    }
    const before = st.imputeRows;
    const err = walkSpec(
      child, depth + 1, k, st,
      inHref || k === "href",
      inImage || (k === "image" && key === "config"),
      inBind || k === "bind",
      nextPred,
      nextValues
    );
    if (err) return err;
    if ((k === "transform" || k === "encoding") && st.imputeRows > before) {
      st.generated.set(v, (st.generated.get(v) ?? 0) + st.imputeRows - before);
    }
  }
  return null;
}

/**
 * Clamps one size entry in place: numbers to CHART_MIN_SIZE..CHART_MAX_SIZE
 * and {step: N} bands to CHART_MIN_STEP..CHART_MAX_STEP. Strings ("container")
 * pass through; non-finite numbers are rejected.
 */
function clampSizeEntry(holder: JsonObject, key: string, label: string): string | null {
  if (!own(holder, key)) return null;
  const v = holder[key];
  if (typeof v === "number") {
    if (!Number.isFinite(v)) return label + " must be a finite number";
    holder[key] = clampSize(v);
    return null;
  }
  if (isPlainObject(v) && own(v, "step")) return clampStepEntry(v, label + ".step");
  return null;
}

function clampStepEntry(holder: JsonObject, label: string): string | null {
  const step = holder.step;
  if (!finiteNumber(step)) return label + " must be a finite number";
  holder.step = Math.min(CHART_MAX_STEP, Math.max(CHART_MIN_STEP, step));
  return null;
}

function clampViewSizes(view: JsonObject, depth: number): string | null {
  if (depth > CHART_MAX_DEPTH) return null;
  const err = clampSizeEntry(view, "width", "width") || clampSizeEntry(view, "height", "height");
  if (err) return err;
  if (isPlainObject(view.spec)) {
    const specErr = clampViewSizes(view.spec, depth + 1);
    if (specErr) return specErr;
  }
  for (const listKey of VIEW_CHILD_LISTS) {
    const list = view[listKey];
    if (!Array.isArray(list)) continue;
    for (const child of list) {
      if (!isPlainObject(child)) continue;
      const childErr = clampViewSizes(child, depth + 1);
      if (childErr) return childErr;
    }
  }
  return null;
}

/** Clamps config.view default sizes and band steps, which apply to every unit view. */
function clampConfigView(spec: JsonObject): string | null {
  const config = spec.config;
  if (!isPlainObject(config) || !isPlainObject(config.view)) return null;
  const view = config.view;
  for (const k of CONFIG_VIEW_SIZE_KEYS) {
    const err = clampSizeEntry(view, k, "config.view." + k);
    if (err) return err;
  }
  return own(view, "step") ? clampStepEntry(view, "config.view.step") : null;
}

/** Parses an explicit numeric height attribute; "auto", empty or invalid values mean auto. */
export function parseChartHeightAttr(value: string | undefined): number | null {
  const v = String(value ?? "").trim();
  if (!/^\d+$/.test(v)) return null;
  const n = parseInt(v, 10);
  return n > 0 ? clampSize(n) : null;
}

/**
 * Validates untrusted chart JSON before any Vega code sees it: byte, depth and
 * row caps, Vega-Lite-only $schema, no prototype keys, inline data only, no
 * image marks or remote background/image URLs, allowlisted param/selection
 * binds (no bind elements at any depth), safe literal hrefs, clamped
 * sizes and attribute-over-spec height precedence.
 */
export function validateAndSanitizeChartSpec(raw: string, attrs: Record<string, string> = {}): ChartSpecResult {
  const text = String(raw ?? "").trim();
  if (!text) return { ok: false, reason: "empty chart specification" };
  if (utf8Length(text) > CHART_MAX_BYTES) return { ok: false, reason: "specification exceeds 256 KiB" };
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch (e) {
    return { ok: false, reason: "invalid JSON: " + (e instanceof Error ? e.message : String(e)) };
  }
  if (!isPlainObject(parsed)) return { ok: false, reason: "specification must be a JSON object" };
  const spec = parsed;
  if (own(spec, "$schema") && (typeof spec.$schema !== "string" || !VEGA_LITE_SCHEMA.test(spec.$schema))) {
    return { ok: false, reason: "$schema must be a Vega-Lite v4-v6 schema URL" };
  }
  const st: WalkState = { imputeRows: 0, generated: new Map() };
  const err = walkSpec(spec, 0, "", st, false, false, false, false, false);
  if (err) return { ok: false, reason: err };
  const sources = chartSourceRows(spec, st.generated, CHART_MAX_ROWS);
  if (typeof sources === "string") return { ok: false, reason: sources };
  const rows = st.imputeRows + sources;
  if (rows > CHART_MAX_ROWS) return { ok: false, reason: "inline and generated data exceed " + CHART_MAX_ROWS + " rows" };
  const sizeErr = clampViewSizes(spec, 0) || clampConfigView(spec);
  if (sizeErr) return { ok: false, reason: sizeErr };
  const attrHeight = parseChartHeightAttr(attrs.height);
  let height: number | null = null;
  if (attrHeight !== null) {
    height = attrHeight;
    spec.height = attrHeight;
  } else if (finiteNumber(spec.height)) {
    height = spec.height;
  }
  const multiView = MULTI_VIEW_KEYS.some(k => own(spec, k));
  return { ok: true, spec, height, autoHeight: height === null && !isPlainObject(spec.height), multiView, rows };
}

function cloneJson(v: JsonObject): JsonObject {
  return typeof structuredClone === "function" ? structuredClone(v) : JSON.parse(JSON.stringify(v)) as JsonObject;
}

/** Whether a single-view spec should track the container width at this stage width. */
export function chartFitsContainer(result: Extract<ChartSpecResult, { ok: true }>, stageWidth: number): boolean {
  if (result.multiView) return false;
  const w = result.spec.width;
  if (finiteNumber(w)) return w >= stageWidth;
  return !isPlainObject(w);
}

/** Clones the sanitized spec and injects responsive width/height for one render. */
export function prepareChartSpec(result: Extract<ChartSpecResult, { ok: true }>, stageWidth: number, compact: boolean): { spec: JsonObject; fitsContainer: boolean } {
  const spec = cloneJson(result.spec);
  if (result.multiView) return { spec, fitsContainer: false };
  if (result.height !== null) spec.height = result.height;
  else if (result.autoHeight) spec.height = compact ? CHART_COMPACT_HEIGHT : CHART_DEFAULT_HEIGHT;
  const fitsContainer = chartFitsContainer(result, stageWidth);
  if (fitsContainer) {
    spec.width = "container";
    spec.autosize = { type: "fit-x", contains: "padding" };
  }
  return { spec, fitsContainer };
}

/**
 * Vega loader that can never reach the network or file system. sanitize()
 * is Vega's single choke point for link hrefs (literal and field-bound), so it
 * resolves only safeURL-accepted hyperlinks and refuses every other context.
 */
export const rejectingLoader: Loader = {
  load(uri: string) { return Promise.reject(new Error("chart data loading is disabled: " + String(uri).slice(0, 80))); },
  http(uri: string) { return Promise.reject(new Error("chart network access is disabled: " + String(uri).slice(0, 80))); },
  file(filename: string) { return Promise.reject(new Error("chart file access is disabled: " + String(filename).slice(0, 80))); },
  sanitize(uri: string, options: { context?: string }) {
    const context = options && options.context;
    if (typeof uri !== "string" || !uri.trim() || (context !== undefined && context !== "href") || !safeURL(uri)) {
      return Promise.reject(new Error("chart URL refused"));
    }
    return Promise.resolve({ href: uri, target: "_blank", rel: "noopener noreferrer" });
  }
} as Loader;

function readSansFont(doc: Document): string {
  const value = getComputedStyle(doc.documentElement).getPropertyValue("--wb-sans").trim();
  return value || DEFAULT_SANS;
}

/** Vega-Lite config derived from the live --wb-* tokens of the frame document. */
export function buildVegaThemeConfig(doc: Document, compact: boolean): JsonObject {
  const dark = isDarkTheme(doc);
  const p = resolvePalette(dark, doc);
  const font = readSansFont(doc);
  const line = alpha(p.fg, dark ? 0.12 : 0.14);
  // Dark-mode phThink is a fill tone with poor contrast on cards; use its ink.
  const category = dark
    ? [p.primary, p.ok, p.warn, p.fail, p.hot, p.onPhThink, p.mutedFg]
    : [p.primary, p.ok, p.warn, p.fail, p.hot, p.phThink, p.mutedFg];
  const legend: JsonObject = {
    labelColor: p.mutedFg, titleColor: p.fg, labelFont: font, titleFont: font,
    labelFontSize: compact ? 10 : 11, titleFontSize: compact ? 10.5 : 11.5, titleFontWeight: 600
  };
  if (compact) { legend.orient = "bottom"; legend.columns = 2; }
  return {
    background: "transparent",
    padding: compact ? 6 : 8,
    font,
    view: { stroke: "transparent" },
    axis: {
      domainColor: line, tickColor: line, gridColor: line,
      labelColor: p.mutedFg, titleColor: p.fg, labelFont: font, titleFont: font,
      labelFontSize: compact ? 10 : 11, titleFontSize: compact ? 10.5 : 11.5, titleFontWeight: 600,
      labelLimit: compact ? 80 : 180,
      // Cull colliding tick labels (dense temporal axes) instead of overprinting.
      labelOverlap: true
    },
    legend,
    header: { labelColor: p.mutedFg, titleColor: p.fg, labelFont: font, titleFont: font },
    title: { color: p.fg, subtitleColor: p.mutedFg, font, subtitleFont: font, fontSize: compact ? 12 : 13, anchor: "start" },
    range: { category },
    mark: { color: p.primary },
    // Vega-Lite's own rule/tick defaults are black, unreadable on dark cards.
    rule: { color: p.mutedFg },
    tick: { color: p.primary },
    text: { color: p.fg }
  };
}

type TooltipFn = (handler: unknown, event: MouseEvent, item: unknown, value: unknown) => void;

/**
 * The only sanctioned Vega render path: Vega-Lite compile, AST-only parse and
 * an interpreter-driven SVG view with the rejecting loader, so Vega never
 * generates code (no Function/eval) and never fetches.
 */
export function createChartView(
  bridge: VegaLiteBridge, spec: JsonObject, config: JsonObject, container: HTMLElement, tooltip: TooltipFn,
  onError?: (error: unknown) => void
): VegaView {
  const compiled = bridge.compile(spec as unknown as Parameters<VegaLiteBridge["compile"]>[0], { config: config as never });
  const runtime = bridge.parse(compiled.spec, undefined, { ast: true });
  const log = logger(bridge.warnLogLevel);
  if (onError) {
    // Vega can log errors and resolve runAsync. Let construction or rendering
    // unwind before the first error triggers teardown.
    let reported = false;
    log.error = (error: unknown) => {
      if (!reported) {
        reported = true;
        queueMicrotask(() => onError(error));
      }
      return log;
    };
  }
  const view = new bridge.View(runtime, {
    renderer: "svg",
    expr: bridge.expressionInterpreter,
    loader: rejectingLoader,
    logger: log,
    logLevel: bridge.warnLogLevel,
    container,
    hover: true
  });
  view.tooltip(tooltip);
  return view;
}

function clip(s: string, n: number): string {
  return s.length > n ? s.slice(0, n - 1) + "…" : s;
}

function tooltipText(v: unknown): string {
  if (v === null || v === undefined) return "";
  if (typeof v === "object") {
    try { return clip(JSON.stringify(v), TOOLTIP_MAX_CHARS); } catch { return ""; }
  }
  return clip(String(v), TOOLTIP_MAX_CHARS);
}

export interface ChartControllerDeps extends ChartMountDeps {
  /** Defaults to global.__wbVegaLite; null forces the missing-renderer card. */
  bridge?: VegaLiteBridge | null;
  /** Defaults to the global ResizeObserver; null uses a one-shot clientWidth fallback. */
  ResizeObserver?: typeof ResizeObserver | null;
}

/** Builds the chart shell and its error card or deferred Vega render. */
export function createChartController(block: ChartBlockSpec, deps: ChartControllerDeps): ChartController {
  const { doc, global } = deps;
  const attrs = block.attrs || {};
  const title = String(attrs.title || "").trim();
  const source = String(block.source || "");
  const shell = doc.createElement("div");
  shell.className = "wsv-chart-shell";
  shell.setAttribute("role", "figure");
  shell.setAttribute("aria-label", title || "Chart");
  if (title) {
    const head = doc.createElement("div");
    head.className = "wsv-chart-head";
    const titleEl = doc.createElement("span");
    titleEl.className = "wsv-chart-title";
    titleEl.textContent = title;
    head.appendChild(titleEl);
    shell.appendChild(head);
  }
  const stage = doc.createElement("div");
  stage.className = "wsv-chart-stage";
  shell.appendChild(stage);

  let live = true;
  let failed = false;
  let view: VegaView | null = null;
  let generation = 0;
  let observedWidth = 0;
  let renderedWidth = 0;
  let renderedCompact = false;
  let fitsContainer = false;
  let themeDirty = true;
  let tip: HTMLDivElement | null = null;
  let ro: ResizeObserver | null = null;
  let listening = false;
  let pumpTimer = 0;

  function clearStage() {
    while (stage.firstChild) stage.removeChild(stage.firstChild);
  }

  function hideTip() {
    if (tip) tip.hidden = true;
  }

  function finalizeView() {
    hideTip();
    if (view) {
      const old = view;
      view = null;
      try { old.finalize(); } catch { /* already torn down */ }
    }
  }

  function detach() {
    if (pumpTimer) { global.clearTimeout(pumpTimer); pumpTimer = 0; }
    if (ro) { ro.disconnect(); ro = null; }
    if (listening) { doc.removeEventListener("visibilitychange", pumpNow); listening = false; }
  }

  function showError(reason: string) {
    failed = true;
    generation++;
    finalizeView();
    detach();
    clearStage();
    stage.hidden = true;
    const card = doc.createElement("div");
    card.className = "wsv-chart-err";
    card.setAttribute("role", "alert");
    const head = doc.createElement("div");
    head.className = "wsv-chart-err-title";
    head.textContent = title ? "Chart unavailable: " + title : "Chart unavailable";
    card.appendChild(head);
    const why = doc.createElement("div");
    why.className = "wsv-chart-err-reason";
    why.textContent = reason;
    card.appendChild(why);
    const trimmed = source.trim();
    if (trimmed) {
      const details = doc.createElement("details");
      const summary = doc.createElement("summary");
      summary.textContent = "Vega-Lite spec";
      const pre = doc.createElement("pre");
      const code = doc.createElement("code");
      code.textContent = clip(trimmed, SOURCE_PREVIEW_CHARS);
      pre.appendChild(code);
      details.appendChild(summary);
      details.appendChild(pre);
      card.appendChild(details);
    }
    shell.appendChild(card);
    try { deps.onError?.(reason); } catch { /* Feedback must not break rendering. */ }
  }

  function ensureTip(): HTMLDivElement {
    if (!tip) {
      tip = doc.createElement("div");
      tip.className = "wsv-chart-tip";
      tip.setAttribute("role", "tooltip");
      tip.hidden = true;
      doc.body.appendChild(tip);
    }
    return tip;
  }

  function fillTip(el: HTMLDivElement, value: unknown) {
    while (el.firstChild) el.removeChild(el.firstChild);
    if (isPlainObject(value)) {
      const entries = Object.keys(value);
      let shown = 0;
      for (const k of entries) {
        if (shown >= TOOLTIP_MAX_ROWS) break;
        const row = doc.createElement("div");
        if (k === "title") {
          row.className = "wsv-chart-tip-title";
          row.textContent = tooltipText(value[k]);
        } else {
          row.className = "wsv-chart-tip-row";
          const kEl = doc.createElement("span");
          kEl.className = "wsv-chart-tip-k";
          kEl.textContent = clip(k, 60);
          const vEl = doc.createElement("span");
          vEl.className = "wsv-chart-tip-v";
          vEl.textContent = tooltipText(value[k]);
          row.appendChild(kEl);
          row.appendChild(vEl);
        }
        el.appendChild(row);
        shown++;
      }
    } else {
      el.textContent = tooltipText(value);
    }
  }

  // Positions from the event's client coordinates only: no layout reads.
  function onTooltip(_handler: unknown, event: MouseEvent, _item: unknown, value: unknown) {
    if (!live || failed) return;
    if (value === null || value === undefined || value === "" || !event) { hideTip(); return; }
    const el = ensureTip();
    fillTip(el, value);
    const vw = global.innerWidth || 0;
    const flip = vw > 0 && event.clientX > vw * 0.6;
    el.style.left = (flip ? event.clientX - 12 : event.clientX + 12) + "px";
    el.style.top = (event.clientY + 14) + "px";
    el.style.transform = flip ? "translateX(-100%)" : "";
    el.hidden = false;
  }

  const result = validateAndSanitizeChartSpec(source, attrs);
  const bridge = deps.bridge !== undefined ? deps.bridge : (global.__wbVegaLite || null);

  function renderFailed(gen: number, error: unknown) {
    if (live && gen === generation) showError("render failed: " + errorText(error));
  }

  function renderFull(width: number, compact: boolean) {
    if (!result.ok || !bridge) return;
    const gen = ++generation;
    finalizeView();
    clearStage();
    themeDirty = false;
    renderedWidth = width;
    renderedCompact = compact;
    try {
      const prepared = prepareChartSpec(result, width, compact);
      fitsContainer = prepared.fitsContainer;
      // A resize advances the run generation but keeps the same view and logger.
      let current: VegaView | undefined;
      current = createChartView(bridge, prepared.spec, buildVegaThemeConfig(doc, compact), stage, onTooltip, error => {
        if (view === current) renderFailed(generation, error);
      });
      view = current;
      void view.runAsync().catch(e => renderFailed(gen, e));
    } catch (e) {
      renderFailed(gen, e);
    }
  }

  function resizeView(width: number) {
    renderedWidth = width;
    if (!fitsContainer || !view) return;
    const gen = ++generation;
    try {
      view.width(width);
      void view.runAsync().catch(e => renderFailed(gen, e));
    } catch (e) {
      renderFailed(gen, e);
    }
  }

  // Single entry for all deferred work: does nothing while hidden or 0-width and
  // coalesces pending theme/width changes into one render when visible again.
  function pump() {
    if (!live || failed || !result.ok) return;
    const width = observedWidth;
    if (width <= 0 || doc.visibilityState === "hidden") return;
    const compact = width < CHART_COMPACT_WIDTH;
    if (!view || themeDirty) { renderFull(width, compact); return; }
    if (Math.abs(width - renderedWidth) < CHART_RESIZE_EPSILON) return;
    if (compact !== renderedCompact || chartFitsContainer(result, width) !== fitsContainer) { renderFull(width, compact); return; }
    resizeView(width);
  }

  // A render inside the stage observer's delivery grows <body>, which the
  // frame's height observer watches at a shallower depth, so the browser
  // reports "ResizeObserver loop completed with undelivered notifications".
  // Observations therefore run pump() one task later (coalesced; cancelled
  // by detach()).
  function schedulePump() {
    if (pumpTimer || !live || failed) return;
    pumpTimer = global.setTimeout(function () { pumpTimer = 0; pump(); }, 0);
  }

  // Synchronous entry (visibility, theme, explicit render): drops any queued
  // deferred pump so one change never renders twice.
  function pumpNow() {
    if (pumpTimer) { global.clearTimeout(pumpTimer); pumpTimer = 0; }
    pump();
  }

  if (!result.ok) {
    showError(result.reason);
  } else if (!bridge) {
    showError("chart renderer is not loaded");
  } else {
    const RO = deps.ResizeObserver !== undefined ? deps.ResizeObserver : (typeof ResizeObserver === "function" ? ResizeObserver : null);
    if (RO) {
      ro = new RO(function (entries) {
        const entry = entries[entries.length - 1];
        if (!entry) return;
        observedWidth = Math.max(0, Math.floor(entry.contentRect.width));
        schedulePump();
      });
      ro.observe(stage);
    }
    doc.addEventListener("visibilitychange", pumpNow);
    listening = true;
  }

  return {
    el: shell,
    render() {
      if (!ro && live && !failed) observedWidth = Math.max(0, Math.floor(stage.clientWidth || 0));
      pumpNow();
    },
    refreshTheme() {
      themeDirty = true;
      pumpNow();
    },
    destroy() {
      if (!live) return;
      live = false;
      generation++;
      finalizeView();
      detach();
      if (tip && tip.parentNode) tip.parentNode.removeChild(tip);
      tip = null;
    }
  };
}
