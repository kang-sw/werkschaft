// <v:chart> runtime: pure-JSON Vega-Lite sandbox, theme mapping, responsive
// layout and lifecycle. Bundled only into the lazy wb-vega-lite bundle
// (vega-lite-classic.ts publishes it as __wbVegaLite.mountChart); the ws-view
// bundle must not import this module at runtime.
import { logger, type Loader, type View as VegaView } from "vega";
import { alpha, isDarkTheme, resolvePalette } from "./i18n-theme.ts";
import { isPlainObject } from "./chart-sources.ts";
import { errorText } from "./feedback.ts";
import { safeURL } from "./sanitize.ts";
import type { ChartBlockSpec, ChartController, ChartMountDeps, VegaLiteBridge } from "./types.ts";
import {
  CHART_COMPACT_HEIGHT,
  CHART_COMPACT_WIDTH,
  CHART_DEFAULT_HEIGHT,
  CHART_MAX_BYTES,
  CHART_MAX_DEPTH,
  CHART_MAX_GRATICULE_POINTS,
  CHART_MAX_REGRESSION_ORDER,
  CHART_MAX_ROWS,
  CHART_MAX_SIZE,
  CHART_MAX_STEP,
  CHART_MAX_TICK_COUNT,
  CHART_MIN_SIZE,
  CHART_MIN_STEP,
  CHART_RESIZE_EPSILON,
  clip,
  finiteNumber,
  own,
  parseChartHeightAttr,
  validateAndSanitizeChartSpec,
} from "./chart-sanitize.ts";
import type { ChartSpecResult, JsonObject } from "./chart-sanitize.ts";

export {
  CHART_COMPACT_HEIGHT,
  CHART_COMPACT_WIDTH,
  CHART_DEFAULT_HEIGHT,
  CHART_MAX_BYTES,
  CHART_MAX_DEPTH,
  CHART_MAX_GRATICULE_POINTS,
  CHART_MAX_REGRESSION_ORDER,
  CHART_MAX_ROWS,
  CHART_MAX_SIZE,
  CHART_MAX_STEP,
  CHART_MAX_TICK_COUNT,
  CHART_MIN_SIZE,
  CHART_MIN_STEP,
  CHART_RESIZE_EPSILON,
  parseChartHeightAttr,
  validateAndSanitizeChartSpec,
};
export type { ChartSpecResult, JsonObject };

const SOURCE_PREVIEW_CHARS = 4000;
const TOOLTIP_MAX_ROWS = 12;
const TOOLTIP_MAX_CHARS = 240;
const DEFAULT_SANS = 'system-ui, -apple-system, "Segoe UI", Roboto, "Noto Sans KR", sans-serif';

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
