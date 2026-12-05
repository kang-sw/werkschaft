import test from "node:test";
import assert from "node:assert/strict";
import { h, render, SVG_NS } from "./vdom.ts";
import type { VNode } from "./vdom.ts";
import { barWidth, colGeometry, cols, hourGeometry, hours, peakIndex, spark, sparkPoints } from "./charts.ts";
import { createFormat, makeTranslate, ratio, tone } from "./format.ts";
import { nextQuery, parseControl, shellMessage } from "./controller.ts";
import { view } from "./view.ts";
import type { ViewState } from "./view.ts";
import type { Metrics, Overview, Translate, Usage } from "./types.ts";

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
  return { tab: "insights", range: "7d", role: "all", workspace: "", data: overview(), loading: false, error: false, ...over };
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
  assert.equal(cta.getAttribute("disabled"), "");
  assert.equal(cta.parentNode instanceof FakeEl && (cta.parentNode as FakeEl).getAttribute("title"), "js.insights.generate_soon");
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
