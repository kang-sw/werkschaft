import test from "node:test";
import assert from "node:assert/strict";
import { h, render, SVG_NS } from "./vdom.ts";
import type { VNode } from "./vdom.ts";
import { barWidth, colGeometry, cols, hourGeometry, hours, peakIndex, spark, sparkPoints } from "./charts.ts";
import { createFormat, makeTranslate, ratio, tone } from "./format.ts";
import { nextQuery, parseControl, shellMessage } from "./controller.ts";
import { view } from "./view.ts";
import type { ViewState } from "./view.ts";
import {
  PRESET_SECTIONS, canGenerate, closedDrawer, estimateSize, fileName, hasToggle, jobRequest, llmAvailable, llmOn, needsOptions, openDrawer,
  optionsKey, optionsQuery, optionsReady, setLLM, setPreset, toggleSection, withOptions,
} from "./drawer.ts";
import type { Drawer } from "./drawer.ts";
import { routing } from "./reports-view.ts";
import { LLM_POLL_MAX, POLL_MAX, nextPoll, pollDelay, startPoll } from "./jobs.ts";
import type { PollEnd } from "./jobs.ts";
import { HOLD_MS, createHold } from "./hold.ts";
import type { Holding } from "./hold.ts";
import { formatUrlState, parseUrlState, stripUrlState } from "./urlstate.ts";
import type { Job, LLMOptions, Metrics, Overview, Report, Translate, Usage } from "./types.ts";

// ---------- a counting fake DOM ----------
// Just wide enough for render(): every write the patcher can issue bumps a
// counter by kind, so a test pins how many DOM operations a patch costs.

class Ops {
  counts: Record<string, number> = {};
  total = 0;
  bump(kind: string): void {
    this.counts[kind] = (this.counts[kind] ?? 0) + 1;
    this.total++;
  }
  reset(): void {
    this.counts = {};
    this.total = 0;
  }
}

class FakeNode {
  parentNode: FakeNode | null = null;
  childNodes: FakeNode[] = [];
  ops: Ops;
  nodeName: string;
  value_: string;
  constructor(ops: Ops, nodeName: string, value = "") {
    this.ops = ops;
    this.nodeName = nodeName;
    this.value_ = value;
  }
  get nodeValue(): string {
    return this.value_;
  }
  set nodeValue(v: string) {
    this.ops.bump("text");
    this.value_ = v;
  }
  get textContent(): string {
    return this.nodeName === "#text" ? this.value_ : this.childNodes.map((c) => c.textContent).join("");
  }
  private detach(n: FakeNode): void {
    const p = n.parentNode;
    if (p) p.childNodes.splice(p.childNodes.indexOf(n), 1);
    n.parentNode = this;
  }
  appendChild(n: FakeNode): FakeNode {
    this.ops.bump("insert");
    this.detach(n);
    this.childNodes.push(n);
    return n;
  }
  insertBefore(n: FakeNode, ref: FakeNode | null): FakeNode {
    this.ops.bump("insert");
    if (ref && ref.parentNode !== this) throw new Error("insertBefore: ref is not a child");
    this.detach(n);
    const at = ref ? this.childNodes.indexOf(ref) : this.childNodes.length;
    this.childNodes.splice(at, 0, n);
    return n;
  }
  removeChild(n: FakeNode): FakeNode {
    this.ops.bump("remove");
    const at = this.childNodes.indexOf(n);
    if (at < 0) throw new Error("removeChild: not a child");
    this.childNodes.splice(at, 1);
    n.parentNode = null;
    return n;
  }
}

class FakeStyle {
  props = new Map<string, string>();
  ops: Ops;
  constructor(ops: Ops) {
    this.ops = ops;
  }
  setProperty(k: string, v: string): void {
    this.ops.bump("style");
    this.props.set(k, v);
  }
  removeProperty(k: string): void {
    this.ops.bump("style");
    this.props.delete(k);
  }
}

class FakeEl extends FakeNode {
  attrs = new Map<string, string>();
  ns: string | null;
  style: FakeStyle;
  valueProp = "";
  kidsWhenValueSet = -1;
  constructor(ops: Ops, tag: string, ns: string | null) {
    super(ops, tag);
    this.ns = ns;
    this.style = new FakeStyle(ops);
  }
  setAttribute(k: string, v: string): void {
    this.ops.bump("attr");
    this.attrs.set(k, v);
  }
  removeAttribute(k: string): void {
    this.ops.bump("attr");
    this.attrs.delete(k);
  }
  getAttribute(k: string): string | null {
    return this.attrs.get(k) ?? null;
  }
  get value(): string {
    return this.valueProp;
  }
  set value(v: string) {
    this.ops.bump("prop");
    this.valueProp = v;
    this.kidsWhenValueSet = this.childNodes.length;
  }
  checkedProp = false;
  get checked(): boolean {
    return this.checkedProp;
  }
  set checked(v: boolean) {
    this.ops.bump("prop");
    this.checkedProp = v;
  }
  get children(): FakeEl[] {
    return this.childNodes.filter((c): c is FakeEl => c instanceof FakeEl);
  }
}

class FakeDoc {
  ops = new Ops();
  createElement(tag: string): FakeEl {
    this.ops.bump("create");
    return new FakeEl(this.ops, tag.toUpperCase(), null);
  }
  createElementNS(ns: string, tag: string): FakeEl {
    this.ops.bump("create");
    return new FakeEl(this.ops, tag, ns);
  }
  createTextNode(s: string): FakeNode {
    this.ops.bump("create");
    return new FakeNode(this.ops, "#text", s);
  }
}

function setup(): { doc: FakeDoc; root: FakeEl; draw: (v: VNode[]) => void } {
  const doc = new FakeDoc();
  const root = new FakeEl(doc.ops, "main", null);
  const draw = (v: VNode[]): void => render(doc as unknown as Document, root as unknown as Node, v);
  return { doc, root, draw };
}

function find(n: FakeNode, pred: (e: FakeEl) => boolean): FakeEl | null {
  if (n instanceof FakeEl && pred(n)) return n;
  for (const c of n.childNodes) {
    const hit = find(c, pred);
    if (hit) return hit;
  }
  return null;
}

function findAll(n: FakeNode, pred: (e: FakeEl) => boolean, out: FakeEl[] = []): FakeEl[] {
  if (n instanceof FakeEl && pred(n)) out.push(n);
  for (const c of n.childNodes) findAll(c, pred, out);
  return out;
}

// ---------- vdom ----------

test("an equal tree patches with zero DOM operations", () => {
  const { doc, draw } = setup();
  const tree = (n: number): VNode[] => [h("div", { key: "a", class: "x", style: { width: n + "%" } }, h("span", null, "n=" + n), h("svg", { viewBox: "0 0 1 1" }, h("rect", { width: n })))];
  draw(tree(1));
  assert.ok(doc.ops.total > 0);
  doc.ops.reset();
  draw(tree(1));
  assert.equal(doc.ops.total, 0);
});

test("a changed number costs one write per changed node", () => {
  const { doc, draw } = setup();
  const tree = (label: string, w: number): VNode[] => [h("div", { key: "a" }, h("span", null, label), h("i", { style: { width: w + "%" } }), h("svg", null, h("rect", { width: w })))];
  draw(tree("one", 10));
  doc.ops.reset();
  draw(tree("two", 10));
  assert.deepEqual(doc.ops.counts, { text: 1 });
  doc.ops.reset();
  draw(tree("two", 20));
  assert.deepEqual(doc.ops.counts, { style: 1, attr: 1 });
});

test("keyed children move instead of being rebuilt", () => {
  const { doc, root, draw } = setup();
  const list = (keys: string[]): VNode[] => keys.map((k) => h("p", { key: k }, k));
  draw(list(["a", "b", "c"]));
  const before = root.childNodes.slice();
  doc.ops.reset();
  draw(list(["c", "a", "b"]));
  assert.deepEqual(doc.ops.counts, { insert: 1 });
  assert.deepEqual(root.childNodes.map((n) => n.textContent), ["c", "a", "b"]);
  assert.equal(root.childNodes[0], before[2]);
  doc.ops.reset();
  draw(list(["a", "d", "b"]));
  // c removed, d created (element + text, text appended into it), d inserted.
  assert.deepEqual(doc.ops.counts, { remove: 1, create: 2, insert: 2 });
  assert.deepEqual(root.childNodes.map((n) => n.textContent), ["a", "d", "b"]);
});

test("attributes are removed, svg descendants get the SVG namespace, props follow children", () => {
  const { doc, root, draw } = setup();
  draw([h("svg", { key: "s", class: "c" }, h("g", null, h("rect", null))), h("select", { key: "sel", ".value": "b" }, h("option", { key: "a", value: "a" }, "A"), h("option", { key: "b", value: "b" }, "B"))]);
  const svg = root.children[0]!;
  assert.equal(svg.ns, SVG_NS);
  assert.equal(svg.children[0]!.children[0]!.ns, SVG_NS);
  const sel = root.children[1]!;
  assert.equal(sel.ns, null);
  assert.equal(sel.value, "b");
  assert.equal(sel.kidsWhenValueSet, 2);
  doc.ops.reset();
  draw([h("svg", { key: "s" }, h("g", null, h("rect", null))), h("select", { key: "sel", ".value": "b" }, h("option", { key: "a", value: "a" }, "A"), h("option", { key: "b", value: "b" }, "B"))]);
  assert.deepEqual(doc.ops.counts, { attr: 1 });
  assert.equal(svg.getAttribute("class"), null);
});

test("h drops empty children and maps booleans", () => {
  const v = h("button", { disabled: true, hidden: false, title: null, "data-n": 3 }, null, false, "x", [1, undefined]);
  assert.deepEqual(v.attrs, { disabled: "", "data-n": "3" });
  assert.deepEqual(v.kids?.map((k) => k.text), ["x", "1"]);
});

// ---------- charts ----------

test("sparkPoints spans the width over a zero baseline", () => {
  const pts = sparkPoints([0, 5, 10], 120, 24);
  assert.deepEqual(pts, [[0, 21], [60, 12], [120, 3]]);
  assert.deepEqual(sparkPoints([0, 0], 10, 24), [[0, 21], [10, 21]]);
  const flat = spark([4], "red", "x");
  assert.equal(flat.kids, undefined);
  const s = spark([1, 2, 3], "var(--wb-primary)", "x");
  assert.equal(s.kids?.length, 2);
  assert.equal(s.attrs?.viewBox, "0 0 120 24");
});

test("barWidth keeps a stub for small values and nothing for zero", () => {
  assert.equal(barWidth(0, 10), 0);
  assert.equal(barWidth(5, 0), 0);
  assert.equal(barWidth(10, 10), 170);
  assert.equal(barWidth(0.001, 10), 3);
  assert.equal(barWidth(5, 10, 100), 50);
});

test("hour geometry scales to the busiest hour", () => {
  const vals = Array.from({ length: 24 }, (_, i) => (i === 22 ? 100 : i === 3 ? 50 : 0));
  const geo = hourGeometry(vals);
  assert.equal(geo.length, 24);
  const plot = 170 - 14 - 22;
  assert.equal(geo[22]!.h, plot);
  assert.equal(geo[3]!.h, plot / 2);
  assert.equal(geo[0]!.h, 0);
  assert.equal(geo[22]!.y + geo[22]!.h, 170 - 22);
  assert.equal(peakIndex(vals), 22);
  assert.equal(peakIndex([0, 0]), -1);
  const chart = hours(vals, "var(--wb-primary)", "100", "hours");
  const tags = (chart.kids ?? []).map((k) => k.tag);
  assert.equal(tags.filter((t) => t === "rect").length, 24);
  assert.equal(tags.filter((t) => t === "line").length, 3);
  assert.equal(tags.filter((t) => t === "text").length, 9);
});

test("column geometry and captions", () => {
  const geo = colGeometry([0, 2, 4], 300, 40, 50, 2);
  assert.deepEqual(geo.map((g) => g.h), [0, 20, 40]);
  assert.deepEqual(geo.map((g) => g.x), [2, 102, 202]);
  assert.equal(geo[2]!.y, 10);
  const c = cols([1, 0, 3], { height: 60, color: "var(--wb-ok)", labels: ["a", "b", "c"], values: ["1", "0", "3"] }, "git");
  const kids = c.kids ?? [];
  assert.equal(kids.filter((k) => k.tag === "rect").length, 2);
  assert.equal(kids.filter((k) => k.tag === "text").length, 5);
});

test("charts carry no external reference", () => {
  const all = JSON.stringify([spark([1, 2], "var(--wb-primary)", "s"), hours(Array(24).fill(1), "var(--wb-primary)", "1", "h"), cols([1, 2], { height: 50, color: "var(--wb-ok)" }, "c")]);
  assert.doesNotMatch(all, /https?:|url\(|href/);
});

test("chart builders patch by geometry: one changed bar costs one write per attribute", () => {
  const { doc, draw } = setup();
  const vals = Array.from({ length: 24 }, (_, i) => i + 1);
  draw([hours(vals, "var(--wb-primary)", "24", "h")]);
  const created = doc.ops.counts.create ?? 0;
  assert.ok(created > 24);
  doc.ops.reset();
  const next = vals.slice();
  next[5] = 7; // 6 -> 7: only bar 5 moves (y and height)
  draw([hours(next, "var(--wb-primary)", "24", "h")]);
  assert.deepEqual(doc.ops.counts, { attr: 2 });
});

// ---------- format / controller ----------

test("format", () => {
  const f = createFormat("en", "UTC");
  assert.deepEqual(f.compact(330_400), { v: "330.4", u: "K" });
  assert.deepEqual(f.compact(9_400_000_000), { v: "9.4", u: "B" });
  assert.deepEqual(f.compact(999), { v: "999", u: "" });
  assert.equal(f.compactText(1_500_000), "1.5M");
  assert.equal(f.pct(0.0227), "2.27%");
  assert.equal(f.pct(0.776), "77.6%");
  assert.equal(f.pct(0), "0%");
  assert.equal(f.durText(24_000), "24s");
  assert.equal(f.durText(154_000), "154s");
  assert.equal(f.durText(900_000), "15.0m");
  assert.equal(f.durText(4 * 3600_000), "4.0h");
  assert.equal(f.usd(1842.4), "$1,842");
  assert.equal(f.usd(3.5), "$3.50");
  assert.equal(f.day("2026-11-29"), "11/29");
  assert.equal(f.int(3458), "3,458");
  const day = Date.UTC(2026, 10, 29);
  assert.equal(f.span({ since_ms: day, until_ms: day + 7 * 86400_000, partial: true }), "11/29/2026 – 12/05/2026");
  assert.equal(f.span({ since_ms: null, until_ms: null, partial: true }), "");
  assert.equal(ratio(1, 0), null);
  assert.equal(ratio(1, 4), 0.25);
  assert.equal(tone(0.05), "d-ins-fail");
  assert.equal(tone(0.035), "d-ins-warn");
  assert.equal(tone(null), "");
  const t = makeTranslate({ a: "{0} of {1}", b: "{1}{0}" });
  assert.equal(t("a", 1, 2), "1 of 2");
  assert.equal(t("b", "{1}", "x"), "x{1}");
  assert.equal(t("missing"), "missing");
});

test("controller", () => {
  assert.equal(nextQuery({ range: "30d", role: "lead", workspace: "" }), "range=30d&role=lead");
  assert.equal(nextQuery({ range: "7d", role: "all", workspace: "/a b" }), "range=7d&role=all&workspace=%2Fa+b");
  assert.deepEqual(parseControl("range", "all"), { kind: "range", range: "all" });
  assert.equal(parseControl("range", "90d"), null);
  assert.equal(parseControl("role", "boss"), null);
  assert.deepEqual(parseControl("tab", "viewer"), { kind: "tab", tab: "viewer" });
  assert.deepEqual(parseControl("ws", "/x"), { kind: "ws", workspace: "/x" });
  assert.equal(parseControl("eval", "x"), null);
  assert.deepEqual(shellMessage({ wsShell: "theme", theme: "light" }), { kind: "theme", theme: "light" });
  assert.equal(shellMessage({ wsShell: "theme", theme: "neon" }), null);
  assert.deepEqual(shellMessage({ wsShell: "rail-layout", width: 300.4, collapsed: false }), { kind: "rail", width: 300, collapsed: false });
  assert.equal(shellMessage({ wsShell: "rail-layout", width: "300", collapsed: false }), null);
  assert.equal(shellMessage(null), null);
  assert.deepEqual(shellMessage({ wsShell: "sync" }), { kind: "sync" });
});

// ---------- view ----------

const span = { since_ms: 1, until_ms: 2, partial: false };

function metrics(over: Partial<Metrics> = {}): Metrics {
  return {
    sessions: 40, inputs: 600, direct_inputs: 400, answer_inputs: 200, voice_inputs: 5,
    tool_calls: 10_000, tool_failures: 250, other_tool_calls: 10, turns: 900, long_turns: 12, turn_failures: 30,
    compactions: 20, compaction_failures: 1, exec_wakes: 50, exec_failures: 9, exec_unclassified: 2,
    review_pass: 10, review_needs_fix: 1, latency: [], lead_sessions: 10, worker_sessions: 30,
    tool_failure_rate: 0.025, p50_ms: 20_000, p95_ms: 150_000, lead_p50_ms: 24_000, lead_p95_ms: 154_000,
    output_tps: null, interrupt_ratio: null, compactions_per_session: 0.5, span, ...over,
  };
}

function usage(over: Partial<Usage> = {}): Usage {
  return {
    available: true, scope: "machine-wide", estimate: true, tokens: 9_400_000, input: 1_000_000, output: 400_000,
    cache_read: 8_000_000, cache_write: 0, cache_hit_ratio: 0.88, estimated_usd: 18.4, priced_tokens: 1, unpriced_tokens: 0,
    unmatched_model_rows: 0, span, by_workspace: [], ...over,
  };
}

const project = { as_of_ms: 1, stale: false, track: "main", role_scope: "all", sources: 1, tickets: { idea: 5, todo: 4, ready: 2, done: 30, dropped: 6, recent_done: 3 }, git: { commits: 40, reverts: 0, hotfixes: 1, reset_backouts: 1, daily: [{ day: "2026-12-01", commits: 10 }, { day: "2026-12-02", commits: 30 }] }, ledger: { pass: 3, needs_fix: 0, block: 1 }, span };

function overview(over: Partial<Overview> = {}): Overview {
  return {
    version: 1, range: "7d", role: "all", workspace: "", since_ms: 0, until_ms: 1, timezone: "UTC",
    sync: { last_sync_ms: 1_000, entries: 5_000, sessions_covered: 40, sessions_known: 41 },
    coverage_facts: [], harness_attribution: "backend_at_ingest", tool_role_scope: "all",
    metrics: metrics(),
    usage: usage({ by_workspace: [{ key: "/w/a", label: "a", usage: usage({ scope: "workspace" }) }, { key: "", label: "unattributed", usage: usage({ scope: "workspace", tokens: 10 }) }] }),
    workspaces: [
      { key: "/w/a", label: "a", path: "/w/a", metrics: metrics({ sessions: 30 }), last_activity_ms: 1_000, project },
      { key: "/w/b", label: "b", path: "/w/b", metrics: metrics({ sessions: 10 }), last_activity_ms: null, project },
    ],
    harnesses: [
      { harness: "claude", metrics: metrics(), usage: usage(), daily: [{ day: "2026-12-01", inputs: 1, turns: 3, compactions: 0 }, { day: "2026-12-02", inputs: 2, turns: 4, compactions: 1 }] },
      { harness: "codex", metrics: metrics({ p50_ms: null }), usage: usage({ estimated_usd: null }), daily: [] },
    ],
    hours: Array.from({ length: 24 }, (_, i) => i),
    days: [{ day: "2026-12-01", inputs: 5, turns: 9, compactions: 1 }, { day: "2026-12-02", inputs: 7, turns: 3, compactions: 2 }],
    tools: [{ name: "Bash", calls: 400, failed: 20, unattributed_failures: 0, failure_rate: 0.05 }, { name: "", calls: 30, failed: 0, unattributed_failures: 2, failure_rate: 0 }],
    failure_hotspots: [], projects: project,
    verdicts: { reviewer: { pass: 10, needs_fix: 1, block: 0 }, ledger: null, total: { pass: 10, needs_fix: 1, block: 0 } },
    friction: [{ kind: "tool_failures", keyword: "", count: 250, capped: false }, { kind: "keyword", keyword: "regress", count: null, capped: false }],
    refresh_pending: false, ...over,
  };
}

const t: Translate = (k, ...a) => (a.length ? k + "(" + a.join(",") + ")" : k);
const f = createFormat("en", "UTC");

function state(over: Partial<ViewState> = {}): ViewState {
  return {
    tab: "insights", range: "7d", role: "all", workspace: "", data: overview(), loading: false, error: false,
    reports: [], reportsError: false, drawer: closedDrawer("7d"), viewer: { id: "", variant: "full" },
    holding: null, deleting: [], notice: "", now: Date.UTC(2026, 11, 5, 12), ...over,
  };
}

test("re-rendering the same overview costs zero DOM operations", () => {
  const { doc, draw } = setup();
  draw(view(state(), t, f));
  assert.ok((doc.ops.counts.create ?? 0) > 200);
  doc.ops.reset();
  draw(view(state(), t, f));
  assert.equal(doc.ops.total, 0);
});

test("a tab switch toggles panels without rebuilding them", () => {
  const { doc, root, draw } = setup();
  draw(view(state(), t, f));
  doc.ops.reset();
  draw(view(state({ tab: "gallery" }), t, f));
  // two panels' hidden + two tabs' aria-selected and tabindex
  assert.deepEqual(doc.ops.counts, { attr: 6 });
  const gallery = find(root, (e) => e.getAttribute("id") === "d-ins-p-gallery")!;
  assert.equal(gallery.getAttribute("hidden"), null);
  assert.match(gallery.textContent, /js\.insights\.gallery\.empty\.title/);
  assert.equal(find(root, (e) => e.getAttribute("id") === "d-ins-p-insights")!.getAttribute("hidden"), "");
});

test("a range change patches numbers in place and keeps header and control nodes", () => {
  const { doc, root, draw } = setup();
  draw(view(state(), t, f));
  const h1 = find(root, (e) => e.nodeName === "H1")!;
  const select = find(root, (e) => e.nodeName === "SELECT")!;
  const kpi = find(root, (e) => e.getAttribute("class") === "d-ins-grid d-ins-g5")!;
  doc.ops.reset();
  // The user picks 30d: the loading pass flips the pill and pressed state.
  draw(view(state({ range: "30d", loading: true }), t, f));
  assert.equal(doc.ops.counts.create ?? 0, 0);
  assert.equal(doc.ops.counts.remove ?? 0, 0);
  assert.ok(doc.ops.total <= 6, JSON.stringify(doc.ops.counts));
  doc.ops.reset();
  const data = overview({ range: "30d", metrics: metrics({ sessions: 41, tool_calls: 12_000 }) });
  draw(view(state({ range: "30d", data }), t, f));
  assert.equal(doc.ops.counts.create ?? 0, 0, JSON.stringify(doc.ops.counts));
  assert.equal(doc.ops.counts.remove ?? 0, 0);
  // sub line, sessions, tool calls, pill back to synced (text + dot)
  assert.ok(doc.ops.total <= 8, JSON.stringify(doc.ops.counts));
  assert.equal(find(root, (e) => e.nodeName === "H1"), h1);
  assert.equal(find(root, (e) => e.nodeName === "SELECT"), select);
  assert.equal(find(root, (e) => e.getAttribute("class") === "d-ins-grid d-ins-g5"), kpi);
});

test("a workspace selection drops the breakdown table and keeps the rest", () => {
  const { doc, root, draw } = setup();
  draw(view(state(), t, f));
  const rows = findAll(root, (e) => e.getAttribute("data-act") === "ws" && e.nodeName === "TR");
  assert.equal(rows.length, 2);
  assert.equal(rows[0]!.getAttribute("data-v"), "/w/a");
  assert.ok(find(root, (e) => e.textContent === "js.insights.unattributed"));
  const kpi = find(root, (e) => e.getAttribute("class") === "d-ins-grid d-ins-g5")!;
  doc.ops.reset();
  const data = overview({ workspace: "/w/a", usage: usage({ scope: "workspace" }) });
  draw(view(state({ workspace: "/w/a", data }), t, f));
  assert.equal(doc.ops.counts.remove, 1);
  assert.equal(doc.ops.counts.prop, 1);
  assert.equal(find(root, (e) => e.getAttribute("class") === "d-ins-grid d-ins-g5"), kpi);
  assert.equal(findAll(root, (e) => e.getAttribute("data-act") === "ws" && e.nodeName === "TR").length, 0);
  // the token card states the attributed span once a filter is active
  assert.ok(find(root, (e) => e.textContent.startsWith("js.insights.scope.attributed(")));
});

test("nulls render a muted dash and cost cells carry the estimate badge", () => {
  const { root, draw } = setup();
  draw(view(state(), t, f));
  const nulls = findAll(root, (e) => e.getAttribute("class") === "d-ins-null");
  assert.ok(nulls.length >= 3);
  assert.ok(nulls.every((n) => n.textContent === "—"));
  const tps = findAll(root, (e) => e.getAttribute("title") === "js.insights.tps.null");
  assert.ok(tps.length >= 2);
  const badges = findAll(root, (e) => (e.getAttribute("class") ?? "").includes("d-ins-est"));
  assert.ok(badges.length >= 4);
  assert.ok(badges.every((b) => b.textContent === "js.insights.estimate"));
  const cta = find(root, (e) => (e.getAttribute("class") ?? "").includes("d-ins-cta"))!;
  assert.equal(cta.getAttribute("disabled"), null);
  assert.equal(cta.getAttribute("data-act"), "new");
  assert.equal(cta.getAttribute("aria-expanded"), "false");
});

test("account-wide usage says so, verdicts and exec failures stay separate cards", () => {
  const { root, draw } = setup();
  draw(view(state({ role: "lead", data: overview({ role: "lead", usage: usage({ scope: "account-wide" }) }) }), t, f));
  assert.ok(find(root, (e) => e.textContent === "js.insights.scope.account" && e.getAttribute("class") === "d-ins-note"));
  const verdict = find(root, (e) => e.textContent.startsWith("js.insights.verdict.title"))!;
  const exec = find(root, (e) => e.textContent.startsWith("js.insights.exec.title"))!;
  assert.notEqual(verdict.parentNode, null);
  assert.notEqual(verdict.parentNode, exec.parentNode);
  assert.ok(find(root, (e) => e.textContent === "js.insights.tools.all_roles"));
});

test("before the first answer the panel shows loading, then the error with retry", () => {
  const { root, draw } = setup();
  draw(view(state({ data: null, loading: true }), t, f));
  assert.ok(find(root, (e) => e.textContent === "js.insights.loading"));
  draw(view(state({ data: null, loading: false, error: true }), t, f));
  assert.ok(find(root, (e) => e.getAttribute("data-act") === "retry"));
});

// ---------- report tabs: gallery, drawer, viewer ----------

const rid = (n: number): string => n.toString(16).padStart(32, "a");

function report(n: number, over: Partial<Report> = {}): Report {
  return {
    id: rid(n), title: "My orchestration report", created_ms: Date.UTC(2026, 11, 5, 10, n), range: "7d",
    scope_label: "All workspaces · 2", workspace_keys: ["/w/a", "/w/b"], preset: "personal_full", llm: false,
    harness: "", model: "", tokens: null, persona: "", teaser: "",
    metrics: [
      { metric_key: "metrics.sessions", label: "Sessions", value: String(10 + n) },
      { metric_key: "metrics.tool_calls", label: "Tool calls", value: "1.2K" },
      { metric_key: "metrics.tool_failure_rate", label: "Failure rate", value: "3.0%" },
    ],
    size: 14000 + n * 100, sha256: "", schema_version: 1, ...over,
  };
}

function size(n: FakeNode): number {
  return 1 + n.childNodes.reduce((a, c) => a + size(c), 0);
}

const galleryOf = (root: FakeEl): FakeEl => find(root, (e) => e.getAttribute("class") === "d-ins-gal")!;
const cardOf = (root: FakeEl, id: string): FakeEl | null => find(root, (e) => e.getAttribute("data-report") === id);

test("deleting a report removes exactly its card and patches the totals", () => {
  const { doc, root, draw } = setup();
  const three = [report(3), report(2), report(1)];
  draw(view(state({ tab: "gallery", reports: three }), t, f));
  assert.equal(galleryOf(root).children.length, 4); // three cards and the new-report card
  const keep = [cardOf(root, rid(3)), cardOf(root, rid(1))];
  doc.ops.reset();
  draw(view(state({ tab: "gallery", reports: [three[0]!, three[2]!] }), t, f));
  // one card out; the count chip and the total-size pill rewrite their text
  assert.deepEqual(doc.ops.counts, { remove: 1, text: 2 });
  assert.equal(cardOf(root, rid(2)), null);
  assert.equal(cardOf(root, rid(3)), keep[0]);
  assert.equal(cardOf(root, rid(1)), keep[1]);
});

test("a new report inserts one card at the head and touches no other card", () => {
  const { doc, root, draw } = setup();
  draw(view(state({ tab: "gallery", reports: [report(2), report(1)] }), t, f));
  const old = [cardOf(root, rid(2)), cardOf(root, rid(1))];
  doc.ops.reset();
  draw(view(state({ tab: "gallery", reports: [report(3), report(2), report(1)] }), t, f));
  const fresh = cardOf(root, rid(3))!;
  assert.equal(galleryOf(root).children[0], fresh);
  assert.equal(doc.ops.counts.remove ?? 0, 0);
  // every created node is the new card's own; each is inserted exactly once
  assert.equal(doc.ops.counts.create, size(fresh));
  assert.equal(doc.ops.counts.insert, size(fresh));
  assert.equal(doc.ops.counts.text, 2);
  assert.equal(cardOf(root, rid(2)), old[0]);
  assert.equal(cardOf(root, rid(1)), old[1]);
});

test("a gallery card shows scope, preset, static flag, three tiles, size and a hold-only delete", () => {
  const { root, draw } = setup();
  draw(view(state({ tab: "gallery", reports: [report(1, { preset: "shareable", scope_label: "devenv" })] }), t, f));
  const card = cardOf(root, rid(1))!;
  assert.match(card.textContent, /devenv · js\.insights\.range\.7d · /);
  assert.ok(find(card, (e) => e.getAttribute("data-tone") === "ok" && e.textContent === "js.insights.report.shareable"));
  assert.ok(find(card, (e) => e.textContent === "js.insights.gallery.static"));
  assert.equal(findAll(card, (e) => e.getAttribute("class") === "d-ins-b").length, 3);
  assert.ok(find(card, (e) => e.textContent === "14 KiB"));
  const open = find(card, (e) => e.getAttribute("data-act") === "open")!;
  assert.equal(open.getAttribute("data-v"), rid(1));
  const dl = find(card, (e) => e.nodeName === "A")!;
  assert.equal(dl.getAttribute("href"), "/api/insights/reports/" + rid(1) + "/download?variant=full");
  assert.equal(dl.getAttribute("download"), "");
  const del = find(card, (e) => e.getAttribute("data-hold") === rid(1))!;
  assert.equal(del.getAttribute("data-act"), null); // a click never reaches the action delegate
  assert.equal(del.getAttribute("title"), "js.insights.gallery.delete_hold");
  // no persona or teaser line for a static report
  assert.equal(find(card, (e) => e.getAttribute("class") === "d-ins-persona"), null);
});

test("the hold phases cost one attribute write each on the held button", () => {
  const { doc, root, draw } = setup();
  const reports = [report(2), report(1)];
  draw(view(state({ tab: "gallery", reports }), t, f));
  const del = find(root, (e) => e.getAttribute("data-hold") === rid(1))!;
  doc.ops.reset();
  draw(view(state({ tab: "gallery", reports, holding: { id: rid(1), phase: "holding" } }), t, f));
  assert.deepEqual(doc.ops.counts, { attr: 1 });
  assert.equal(del.getAttribute("data-hold-state"), "holding");
  doc.ops.reset();
  draw(view(state({ tab: "gallery", reports, holding: { id: rid(1), phase: "ready" } }), t, f));
  assert.deepEqual(doc.ops.counts, { attr: 1 });
  doc.ops.reset();
  draw(view(state({ tab: "gallery", reports, deleting: [rid(1)] }), t, f));
  assert.equal(del.getAttribute("data-hold-state"), null);
  assert.equal(del.getAttribute("disabled"), "");
  assert.equal(del.textContent, "js.insights.gallery.deleting");
});

test("an empty gallery offers generation; a failed list offers retry", () => {
  const { root, draw } = setup();
  draw(view(state({ tab: "gallery", reports: [] }), t, f));
  const gallery = find(root, (e) => e.getAttribute("id") === "d-ins-p-gallery")!;
  assert.match(gallery.textContent, /js\.insights\.gallery\.empty\.title/);
  assert.ok(find(gallery, (e) => e.getAttribute("data-act") === "new"));
  draw(view(state({ tab: "gallery", reports: null, reportsError: true }), t, f));
  assert.ok(find(gallery, (e) => e.getAttribute("data-act") === "reports"));
});

const EST = { input_tokens: 38000, output_cap_tokens: 8000, seconds: 90 };
const TWO: LLMOptions = {
  harnesses: [
    { id: "claude", label: "Claude", model: "opus", effort: "high" },
    { id: "codex", label: "Codex", model: "gpt-5", effort: "medium" },
  ],
  default: "codex",
  estimate: EST,
};
const NONE: LLMOptions = { harnesses: [], default: "", estimate: EST };
const answered = (d: Drawer, o: LLMOptions | null, error = ""): Drawer => withOptions(d, optionsKey(d), o, error);

test("the open drawer sits beside the gallery; the LLM switch waits for the options answer", () => {
  const { doc, root, draw } = setup();
  const reports = [report(1)];
  draw(view(state({ tab: "gallery", reports }), t, f));
  const gal = galleryOf(root);
  doc.ops.reset();
  draw(view(state({ tab: "gallery", reports, drawer: openDrawer("30d") }), t, f));
  assert.equal(doc.ops.counts.remove ?? 0, 0);
  assert.equal(galleryOf(root), gal);
  assert.equal(find(root, (e) => e.getAttribute("class") === "d-ins-gwrap")!.getAttribute("data-open"), "true");
  const drawer = find(root, (e) => e.getAttribute("id") === "d-ins-drawer")!;
  assert.equal(find(root, (e) => (e.getAttribute("class") ?? "").includes("d-ins-cta") && e.getAttribute("data-act") === "new")!.getAttribute("aria-expanded"), "true");
  const pressed = findAll(drawer, (e) => e.getAttribute("aria-pressed") === "true").map((e) => e.getAttribute("data-v"));
  assert.deepEqual(pressed, ["30d", "personal_full"]);
  // Personal Full wants the LLM; until the estimate for this scope arrives the
  // switch is inert and Generate waits, so no token is spent unseen
  const llm = find(drawer, (e) => e.getAttribute("role") === "switch")!;
  assert.equal(llm.getAttribute("aria-checked"), "false");
  assert.equal(llm.getAttribute("aria-disabled"), "true");
  assert.equal(llm.getAttribute("data-act"), null);
  assert.equal(llm.getAttribute("title"), "js.insights.drawer.llm_estimating");
  const go = find(drawer, (e) => e.getAttribute("data-act") === "generate")!;
  assert.equal(go.getAttribute("disabled"), "");
  // no routing: the switch stays off with the reason as its tooltip and a
  // static report can still be generated
  draw(view(state({ tab: "gallery", reports, drawer: answered(openDrawer("30d"), NONE) }), t, f));
  assert.equal(llm.getAttribute("aria-checked"), "false");
  assert.equal(llm.getAttribute("aria-disabled"), "true");
  assert.equal(llm.getAttribute("title"), "js.insights.report.llm_unavailable");
  assert.equal(find(llm, (e) => e.nodeName === "SMALL")!.textContent, "js.insights.drawer.llm_sub");
  const boxes = findAll(drawer, (e) => e.getAttribute("data-act") === "d-sec");
  assert.deepEqual(boxes.map((e) => e.getAttribute("data-v")), ["01", "03", "05", "snapshot", "narrative"]);
  assert.equal(boxes[4]!.getAttribute("disabled"), "");
  assert.equal((boxes[4] as unknown as { checked: boolean }).checked, false);
  assert.match(drawer.textContent, /insights-2026-12-05-…-full\.html/);
  assert.match(drawer.textContent, /~14 KiB/);
  assert.equal(go.getAttribute("disabled"), null);
  // switching to Shareable unchecks only the snapshot box, one property write
  const snap = boxes[3] as unknown as { checked: boolean };
  assert.equal(snap.checked, true);
  doc.ops.reset();
  draw(view(state({ tab: "gallery", reports, drawer: setPreset(answered(openDrawer("30d"), NONE), "shareable") }), t, f));
  assert.equal(snap.checked, false);
  assert.equal(doc.ops.counts.prop, 1);
  assert.equal((boxes[0] as unknown as { checked: boolean }).checked, true);
  // with no section the generate button disables and says why
  draw(view(state({ tab: "gallery", reports, drawer: { ...setPreset(openDrawer("30d"), "shareable"), sections: [] } }), t, f));
  assert.equal(go.getAttribute("disabled"), "");
  assert.ok(find(drawer, (e) => e.textContent === "js.insights.drawer.no_sections"));
  // a failure reads out as an alert
  draw(view(state({ tab: "gallery", reports, drawer: { ...openDrawer("30d"), error: "busy" } }), t, f));
  assert.equal(find(drawer, (e) => e.getAttribute("role") === "alert")!.textContent, "busy");
});

test("presets pick sections and the LLM switch, toggles keep report order", () => {
  const d = openDrawer("30d");
  assert.deepEqual(d, {
    open: true, range: "30d", workspace: "", preset: "personal_full", sections: ["01", "02", "03", "04", "05", "06", "07", "08", "snapshot"],
    llm: true, harness: "", options: null, optionsFor: "", optionsError: "", submitting: false, running: "", error: "",
  });
  const share = setPreset(d, "shareable");
  assert.deepEqual(share.sections, ["01", "03", "05"]);
  assert.equal(share.llm, false);
  const full = setPreset(share, "personal_full");
  assert.deepEqual(full.sections, PRESET_SECTIONS.personal_full);
  assert.equal(full.llm, true);
  const off = toggleSection(toggleSection(d, "01", false), "03", false);
  assert.deepEqual(off.sections, ["02", "04", "05", "06", "07", "08", "snapshot"]);
  assert.deepEqual(toggleSection(off, "01", true).sections, ["01", "02", "04", "05", "06", "07", "08", "snapshot"]);
  assert.deepEqual(toggleSection(d, "narrative", false).sections, ["01", "03", "05", "snapshot"]);
  assert.equal(hasToggle(toggleSection(d, "narrative", false), "narrative"), false);
  // turning the LLM on with no narrative selects the narrative group
  assert.deepEqual(setLLM(share, true).sections, ["01", "02", "03", "04", "05", "06", "07", "08"]);
  assert.deepEqual(setLLM(d, false).sections, d.sections);
  assert.equal(canGenerate(d), false); // LLM wanted, estimate not yet in
  assert.equal(canGenerate(share), true);
  assert.equal(canGenerate({ ...share, sections: [] }), false);
  assert.equal(canGenerate({ ...share, submitting: true }), false);
  assert.equal(canGenerate(closedDrawer("7d")), false);
  assert.deepEqual(jobRequest({ ...share, workspace: "/w/a" }), { range: "30d", workspace: "/w/a", preset: "shareable", sections: ["01", "03", "05"], llm: false });
  // without the LLM the narrative never reaches the request or the size
  const plain = setLLM(d, false);
  assert.deepEqual(jobRequest(plain).sections, ["01", "03", "05", "snapshot"]);
  assert.equal(estimateSize(plain, []), 7000 + 1500 + 2500 + 1200 + 2000);
  assert.equal(estimateSize(plain, [report(1, { preset: "shareable" }), report(2, { llm: true }), report(3)]), report(3).size);
  assert.equal(estimateSize(toggleSection(plain, "snapshot", false), [report(2)]), 7000 + 1500 + 2500 + 1200);
  const llmD = answered(d, TWO);
  assert.equal(estimateSize(llmD, []), 7000 + 1500 + 1800 + 2500 + 2200 + 1200 + 2600 + 1200 + 700 + 2000);
  assert.equal(estimateSize(llmD, [report(3), report(2, { llm: true })]), report(2).size);
  assert.equal(fileName(share, Date.UTC(2026, 0, 2, 23, 30)), "insights-2026-01-02-…-shareable.html");
});

test("the LLM switch shows the estimate, offers the harnesses and requests the chosen routing", () => {
  const { root, draw } = setup();
  const d = answered(openDrawer("30d"), TWO);
  draw(view(state({ tab: "gallery", reports: [], drawer: d }), t, f));
  const drawer = find(root, (e) => e.getAttribute("id") === "d-ins-drawer")!;
  const llm = find(drawer, (e) => e.getAttribute("role") === "switch")!;
  assert.equal(llm.getAttribute("aria-checked"), "true");
  assert.equal(llm.getAttribute("aria-disabled"), null);
  assert.equal(llm.getAttribute("title"), null);
  assert.equal(llm.getAttribute("data-act"), "d-llm");
  assert.equal(llm.getAttribute("data-v"), "0");
  assert.equal(find(llm, (e) => e.nodeName === "SMALL")!.textContent, t("js.insights.drawer.llm_on_sub", f.compactText(38000), f.compactText(8000), t("js.insights.drawer.estimate_minutes", "2")));
  const pick = find(drawer, (e) => e.getAttribute("data-act") === "d-harness")!;
  assert.equal((pick as unknown as { value: string }).value, "codex");
  assert.deepEqual(findAll(pick, (e) => e.nodeName === "OPTION").map((e) => e.textContent), ["Claude · opus", "Codex · gpt-5"]);
  assert.ok(find(drawer, (e) => e.textContent === "js.insights.drawer.routing(Codex · gpt-5 · medium)"));
  const narrative = find(drawer, (e) => e.getAttribute("data-v") === "narrative")!;
  assert.equal(narrative.getAttribute("disabled"), null);
  assert.equal((narrative as unknown as { checked: boolean }).checked, true);
  const go = find(drawer, (e) => e.getAttribute("data-act") === "generate")!;
  assert.equal(go.getAttribute("disabled"), null);
  assert.deepEqual(jobRequest(d), { range: "30d", workspace: "", preset: "personal_full", sections: PRESET_SECTIONS.personal_full, llm: true, harness: "codex" });
  // a pick wins while it is offered; a withdrawn one falls back to the default
  assert.equal(jobRequest({ ...d, harness: "claude" }).harness, "claude");
  assert.equal(routing({ ...d, harness: "claude" }), "Claude · opus · high");
  assert.equal(jobRequest({ ...d, harness: "gone" }).harness, "codex");
  // one harness needs no picker
  draw(view(state({ tab: "gallery", reports: [], drawer: answered(openDrawer("30d"), { ...TWO, harnesses: [TWO.harnesses[0]!], default: "claude" }) }), t, f));
  assert.equal(find(drawer, (e) => e.getAttribute("data-act") === "d-harness"), null);
  assert.ok(find(drawer, (e) => e.textContent === "js.insights.drawer.routing(Claude · opus · high)"));
  // running: the routing reads out as a status, the switch and picker lock
  draw(view(state({ tab: "gallery", reports: [], drawer: { ...d, submitting: true, running: routing(d) } }), t, f));
  assert.equal(find(drawer, (e) => e.getAttribute("role") === "status")!.textContent, "js.insights.drawer.llm_running(Codex · gpt-5 · medium)");
  assert.equal(llm.getAttribute("aria-disabled"), "true");
  assert.equal(llm.getAttribute("data-act"), null);
  assert.equal(find(drawer, (e) => e.getAttribute("data-act") === "d-harness")!.getAttribute("disabled"), "");
  assert.equal(go.getAttribute("disabled"), "");
  // Shareable turns the LLM off: no narrative, no harness, no tokens
  const share = setPreset(d, "shareable");
  draw(view(state({ tab: "gallery", reports: [], drawer: share }), t, f));
  assert.equal(llm.getAttribute("aria-checked"), "false");
  assert.equal(llm.getAttribute("data-v"), "1");
  assert.equal(find(drawer, (e) => e.getAttribute("data-act") === "d-harness"), null);
  assert.deepEqual(jobRequest(share), { range: "30d", workspace: "", preset: "shareable", sections: ["01", "03", "05"], llm: false });
});

test("options follow the drawer's scope; a stale or failed answer never enables a spend", () => {
  const d0 = openDrawer("30d");
  assert.equal(needsOptions(d0), true);
  assert.equal(needsOptions(closedDrawer("30d")), false);
  assert.equal(optionsQuery({ range: "30d", workspace: "" }), "range=30d");
  assert.equal(optionsQuery({ range: "all", workspace: "/w/a b" }), "range=all&workspace=%2Fw%2Fa+b");
  const k30 = optionsKey(d0);
  const d1 = withOptions(d0, k30, TWO, "");
  assert.equal(needsOptions(d1), false);
  assert.equal(llmOn(d1), true);
  // the range moves: the old estimate no longer counts and Generate waits
  const d2 = { ...d1, range: "7d" as const };
  assert.equal(needsOptions(d2), true);
  assert.equal(optionsReady(d2), false);
  assert.equal(llmOn(d2), false);
  assert.equal(canGenerate(d2), false);
  assert.equal(withOptions(d2, k30, TWO, ""), d2); // a late answer for 30d is dropped
  const d3 = { ...d1, workspace: "/w/a" };
  assert.equal(needsOptions(d3), true);
  // a failed answer: static fallback, the reason as the switch's tooltip
  const failed = answered(d2, null, "evidence limit");
  assert.equal(optionsReady(failed), true);
  assert.equal(llmAvailable(failed), false);
  assert.equal(canGenerate(failed), true);
  assert.deepEqual(jobRequest(failed), { range: "7d", workspace: "", preset: "personal_full", sections: ["01", "03", "05", "snapshot"], llm: false });
  const { root, draw } = setup();
  draw(view(state({ tab: "gallery", reports: [], drawer: failed }), t, f));
  assert.equal(find(root, (e) => e.getAttribute("role") === "switch")!.getAttribute("title"), "evidence limit");
  // an answer that clears the failure
  assert.equal(answered(failed, TWO).optionsError, "");
});

function fakeClock(): { setTimer: (fn: () => void, ms: number) => number; clearTimer: (id: number) => void; timers: Map<number, { fn: () => void; ms: number }>; fire: () => void } {
  let next = 0;
  const timers = new Map<number, { fn: () => void; ms: number }>();
  return {
    setTimer: (fn, ms) => {
      timers.set(++next, { fn, ms });
      return next;
    },
    clearTimer: (id) => void timers.delete(id),
    timers,
    fire(): void {
      const first = timers.entries().next().value;
      assert.ok(first, "no timer pending");
      timers.delete(first[0]);
      first[1].fn();
    },
  };
}

const flush = (): Promise<void> => new Promise((resolve) => setImmediate(resolve));

test("nextPoll stops on done, failed, a vanished job and the try cap; pauses while hidden", () => {
  const job = (status: Job["status"], extra: Partial<Job> = {}): Job => ({ job_id: "j", status, ...extra });
  assert.deepEqual(nextPoll(job("done", { report_id: rid(1) }), 1, true), { kind: "done", reportId: rid(1) });
  assert.deepEqual(nextPoll(job("failed", { reason: "no data" }), 1, true), { kind: "failed", reason: "no data" });
  assert.deepEqual(nextPoll(job("done"), 1, true), { kind: "failed", reason: "" });
  assert.deepEqual(nextPoll(null, 1, true), { kind: "failed", reason: "" });
  assert.deepEqual(nextPoll(job("running"), POLL_MAX, true), { kind: "timeout" });
  // an LLM job outlives the static budget: the server allows it 3 minutes
  assert.equal(nextPoll(job("running"), POLL_MAX, true, LLM_POLL_MAX).kind, "wait");
  assert.deepEqual(nextPoll(job("running"), LLM_POLL_MAX, true, LLM_POLL_MAX), { kind: "timeout" });
  assert.ok(LLM_POLL_MAX > POLL_MAX);
  assert.deepEqual(nextPoll(job("running"), 3, false), { kind: "pause" });
  assert.deepEqual(nextPoll(job("queued"), 1, true), { kind: "wait", delay: 400 });
  assert.equal(pollDelay(4), 400);
  assert.equal(pollDelay(5), 1000);
});

test("the poller runs one timer at a time, pauses while hidden and ends on done", async () => {
  const clock = fakeClock();
  let visible = true;
  const answers: (Job | null)[] = [
    { job_id: "j", status: "queued" },
    { job_id: "j", status: "running" },
    { job_id: "j", status: "done", report_id: rid(7) },
  ];
  let fetches = 0;
  const ends: PollEnd[] = [];
  const p = startPoll("j", {
    fetchJob: async () => {
      fetches++;
      return answers.shift() ?? null;
    },
    setTimer: clock.setTimer, clearTimer: clock.clearTimer, visible: () => visible,
  }, (e) => ends.push(e));
  assert.equal(clock.timers.size, 1);
  clock.fire();
  await flush();
  assert.equal(fetches, 1);
  assert.equal(clock.timers.size, 1);
  // hidden: the next answer schedules nothing
  visible = false;
  clock.fire();
  await flush();
  assert.equal(fetches, 1);
  assert.equal(clock.timers.size, 0);
  assert.equal(p.active, true);
  visible = true;
  p.resume();
  await flush();
  assert.equal(fetches, 2);
  clock.fire();
  await flush();
  assert.equal(fetches, 3);
  assert.deepEqual(ends, [{ kind: "done", reportId: rid(7) }]);
  assert.equal(clock.timers.size, 0);
  assert.equal(p.active, false);
  p.resume();
  await flush();
  assert.equal(fetches, 3);
});

test("the poller ends on a vanished job, on the try cap, and stop cancels its timer", async () => {
  const clock = fakeClock();
  const ends: PollEnd[] = [];
  startPoll("gone", { fetchJob: async () => null, setTimer: clock.setTimer, clearTimer: clock.clearTimer, visible: () => true }, (e) => ends.push(e));
  clock.fire();
  await flush();
  assert.deepEqual(ends, [{ kind: "failed", reason: "" }]);
  assert.equal(clock.timers.size, 0);

  ends.length = 0;
  let fetches = 0;
  startPoll("slow", {
    fetchJob: async () => {
      fetches++;
      if (fetches % 2) throw new Error("offline");
      return { job_id: "slow", status: "running" };
    },
    setTimer: clock.setTimer, clearTimer: clock.clearTimer, visible: () => true,
  }, (e) => ends.push(e));
  while (clock.timers.size > 0) {
    clock.fire();
    await flush();
  }
  assert.equal(fetches, POLL_MAX);
  assert.deepEqual(ends, [{ kind: "timeout" }]);

  const p = startPoll("x", { fetchJob: async () => null, setTimer: clock.setTimer, clearTimer: clock.clearTimer, visible: () => true }, (e) => ends.push(e));
  p.stop();
  assert.equal(clock.timers.size, 0);
  assert.equal(p.active, false);
});

test("the hold confirms only a full hold released on the button", () => {
  const clock = fakeClock();
  const phases: (Holding | null)[] = [];
  const confirmed: string[] = [];
  const m = createHold({ setTimer: clock.setTimer, clearTimer: clock.clearTimer, onChange: (x) => phases.push(x), onConfirm: (id) => confirmed.push(id) });
  // early release cancels
  m.start("a", "pointer", 1);
  assert.equal([...clock.timers.values()][0]!.ms, HOLD_MS);
  m.release(true);
  assert.equal(clock.timers.size, 0);
  assert.deepEqual(confirmed, []);
  // a full hold released outside cancels
  m.start("a", "pointer", 1);
  clock.fire();
  assert.equal(m.current?.phase, "ready");
  m.release(false);
  assert.deepEqual(confirmed, []);
  // Escape/blur/hidden cancel mid-hold
  m.start("a", "key", -1, "Enter");
  m.cancel();
  assert.equal(m.current, null);
  assert.equal(clock.timers.size, 0);
  // a full hold released on the button confirms once
  m.start("b", "key", -1, " ");
  clock.fire();
  m.release(true);
  m.release(true);
  assert.deepEqual(confirmed, ["b"]);
  assert.deepEqual(phases.map((x) => x && x.id + ":" + x.phase), ["a:holding", null, "a:holding", "a:ready", null, "a:holding", null, "b:holding", "b:ready", null]);
});

test("URL state: the hash wins, values are validated, and the frame query is stripped", () => {
  const id = rid(9);
  assert.deepEqual(parseUrlState("?frame=1&tab=gallery&drawer=1", ""), { tab: "gallery", drawer: true, report: "" });
  assert.deepEqual(parseUrlState("?frame=1&tab=gallery&drawer=1", "#tab=viewer&report=" + id), { tab: "viewer", drawer: false, report: id });
  assert.deepEqual(parseUrlState("", "#report=" + id), { tab: "viewer", drawer: false, report: id });
  assert.deepEqual(parseUrlState("?drawer=1", ""), { tab: "gallery", drawer: true, report: "" });
  assert.deepEqual(parseUrlState("?tab=bogus&report=../x&drawer=yes", ""), { tab: "insights", drawer: false, report: "" });
  assert.deepEqual(parseUrlState("?frame=1", "#unrelated"), { tab: "insights", drawer: false, report: "" });
  assert.equal(formatUrlState({ tab: "insights", drawer: true, report: id }), "");
  assert.equal(formatUrlState({ tab: "gallery", drawer: true, report: id }), "#tab=gallery&drawer=1");
  assert.equal(formatUrlState({ tab: "gallery", drawer: false, report: "" }), "#tab=gallery");
  assert.equal(formatUrlState({ tab: "viewer", drawer: true, report: id }), "#tab=viewer&report=" + id);
  assert.equal(stripUrlState("?frame=1&tab=gallery&drawer=1&report=" + id), "?frame=1");
  assert.equal(stripUrlState("?tab=gallery"), "");
  for (const s of [{ tab: "gallery", drawer: true, report: "" }, { tab: "viewer", drawer: false, report: id }] as const) {
    assert.deepEqual(parseUrlState("", formatUrlState(s)), s);
  }
});

test("the viewer frames the report sandboxed and a variant flip keeps the frame", () => {
  const { doc, root, draw } = setup();
  const reports = [report(1, { preset: "shareable" })];
  draw(view(state({ tab: "viewer", reports, viewer: { id: rid(1), variant: "shareable" } }), t, f));
  const frame = find(root, (e) => e.nodeName === "IFRAME")!;
  assert.equal(frame.getAttribute("src"), "/api/insights/reports/" + rid(1) + "/frame");
  assert.equal(frame.getAttribute("sandbox"), "allow-scripts");
  assert.equal(frame.getAttribute("allow"), "clipboard-write");
  assert.equal(frame.getAttribute("title"), "My orchestration report");
  const viewerPanel = find(root, (e) => e.getAttribute("id") === "d-ins-p-viewer")!;
  const hrefs = findAll(viewerPanel, (e) => e.nodeName === "A" && (e.getAttribute("href") ?? "").includes(rid(1))).map((e) => e.getAttribute("href"));
  assert.deepEqual(hrefs, [
    "/api/insights/reports/" + rid(1) + "/download?variant=full",
    "/api/insights/reports/" + rid(1) + "/download?variant=shareable",
    "/api/insights/reports/" + rid(1) + "/frame",
  ]);
  assert.equal(frame.getAttribute("sandbox")!.includes("allow-same-origin"), false);
  const print = find(root, (e) => e.nodeName === "A" && e.getAttribute("target") === "_blank")!;
  assert.equal(print.getAttribute("rel"), "noopener noreferrer");
  doc.ops.reset();
  draw(view(state({ tab: "viewer", reports, viewer: { id: rid(1), variant: "full" } }), t, f));
  // two pressed states, the note chip text, the frame's data-variant
  assert.deepEqual(doc.ops.counts, { attr: 3, text: 1 });
  assert.equal(find(root, (e) => e.nodeName === "IFRAME"), frame);
  // a deleted report leaves a not-found state instead of a dead frame
  draw(view(state({ tab: "viewer", reports: [], viewer: { id: rid(1), variant: "full" } }), t, f));
  assert.equal(find(root, (e) => e.nodeName === "IFRAME"), null);
  assert.match(root.textContent, /js\.insights\.viewer\.missing/);
});

test("report controls parse to validated changes", () => {
  assert.deepEqual(parseControl("new", ""), { kind: "new" });
  assert.deepEqual(parseControl("d-preset", "shareable"), { kind: "d-preset", preset: "shareable" });
  assert.equal(parseControl("d-preset", "llm"), null);
  assert.deepEqual(parseControl("d-sec", "05:0"), { kind: "d-sec", section: "05", on: false });
  assert.equal(parseControl("d-sec", "02:1"), null);
  assert.deepEqual(parseControl("d-sec", "narrative:1"), { kind: "d-sec", section: "narrative", on: true });
  assert.deepEqual(parseControl("d-llm", "1"), { kind: "d-llm", on: true });
  assert.deepEqual(parseControl("d-llm", "0"), { kind: "d-llm", on: false });
  assert.equal(parseControl("d-llm", "yes"), null);
  assert.deepEqual(parseControl("d-harness", "codex"), { kind: "d-harness", harness: "codex" });
  assert.equal(parseControl("d-harness", "../x"), null);
  assert.equal(parseControl("d-harness", ""), null);
  assert.deepEqual(parseControl("open", rid(4)), { kind: "open", id: rid(4) });
  assert.equal(parseControl("open", "../etc"), null);
  assert.deepEqual(parseControl("variant", "shareable"), { kind: "variant", variant: "shareable" });
  assert.equal(parseControl("variant", "raw"), null);
  assert.deepEqual(parseControl("d-range", "all"), { kind: "d-range", range: "all" });
});

test("drawer estimates switch to localized rounded-up minutes at sixty seconds", () => {
  const { root, draw } = setup();
  for (const [seconds, key, value] of [
    [59, "js.insights.drawer.estimate_seconds", "59"],
    [60, "js.insights.drawer.estimate_minutes", "1"],
    [90, "js.insights.drawer.estimate_minutes", "2"],
    [275, "js.insights.drawer.estimate_minutes", "5"],
    [600, "js.insights.drawer.estimate_minutes", "10"],
  ] as const) {
    const options = { ...TWO, estimate: { ...EST, seconds } };
    const drawer = answered(openDrawer("30d"), options);
    draw(view(state({ tab: "gallery", reports: [], drawer }), t, f));
    const llm = find(root, (e) => e.getAttribute("role") === "switch")!;
    const sub = find(llm, (e) => e.nodeName === "SMALL")!.textContent;
    assert.equal(sub, t("js.insights.drawer.llm_on_sub", f.compactText(EST.input_tokens), f.compactText(EST.output_cap_tokens), t(key, value)));
  }
});
