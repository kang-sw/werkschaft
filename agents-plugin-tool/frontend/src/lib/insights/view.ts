// The Insights page as a pure function of its state: view() returns the
// VNode tree render() (vdom.ts) patches into the page. Every container that
// survives a range, role or workspace change carries a stable key, so a new
// overview rewrites only the numbers, bars and rows that moved; the header,
// tabs and controls keep their nodes. Strings come from the page's inlined
// translation table (js.insights.*); null metrics render as a muted dash.

import { h } from "./vdom.ts";
import type { Child, VNode } from "./vdom.ts";
import { barWidth, cols, hbars, hours, latbars, peakIndex, spark } from "./charts.ts";
import type { BarItem, LatItem } from "./charts.ts";
import { DASH, harnessColor, harnessName, ratio, tone } from "./format.ts";
import type { Fmt, Parts } from "./format.ts";
import type { Friction, Metrics, Overview, Range, Role, Span, Tab, Tool, Translate, Usage, VerdictCounts } from "./types.ts";

export interface ViewState {
  tab: Tab;
  range: Range;
  role: Role;
  workspace: string;
  data: Overview | null;
  loading: boolean;
  error: boolean;
}

export const RANGES: Range[] = ["7d", "30d", "all"];
export const ROLES: Role[] = ["all", "lead", "worker"];
export const TABS: Tab[] = ["insights", "gallery", "viewer"];

const RANGE_KEYS: Record<Range, string> = {
  "7d": "js.insights.range.7d",
  "30d": "js.insights.range.30d",
  all: "js.insights.range.all",
};
const ROLE_KEYS: Record<Role, string> = {
  all: "js.insights.role.all",
  lead: "js.insights.role.lead",
  worker: "js.insights.role.worker",
};
const TAB_KEYS: Record<Tab, string> = {
  insights: "js.insights.tab.insights",
  gallery: "js.insights.tab.gallery",
  viewer: "js.insights.tab.viewer",
};
const FRICTION: Record<string, { key: string; tone: string }> = {
  turn_failures: { key: "js.insights.friction.turn_failures", tone: "fail" },
  tool_failures: { key: "js.insights.friction.tool_failures", tone: "fail" },
  compaction_failures: { key: "js.insights.friction.compaction_failures", tone: "warn" },
  needs_fix: { key: "js.insights.friction.needs_fix", tone: "" },
  block: { key: "js.insights.friction.block", tone: "" },
  long_turns: { key: "js.insights.friction.long_turns", tone: "think" },
};

const TRACK = "var(--d-ins-track)";

const pctW = (x: number): string => (Math.max(0, Math.min(1, x)) * 100).toFixed(2) + "%";

function nul(t: Translate, tip?: string): VNode {
  return h("span", { class: "d-ins-null", title: tip ?? t("js.insights.null") }, DASH);
}

function maybe(t: Translate, v: number | null, show: (n: number) => string, tip?: string): Child {
  return v === null ? nul(t, tip) : show(v);
}

function big(t: Translate, p: Parts | null, tip?: string): VNode {
  return h("div", { class: "d-ins-v" }, p === null ? nul(t, tip) : [p.v, p.u ? h("small", null, p.u) : null]);
}

function note(key: string, ...kids: (Child | Child[])[]): VNode {
  return h("div", { key, class: "d-ins-note" }, ...kids);
}

function spanNote(span: Span, t: Translate, f: Fmt): VNode | null {
  if (!span.partial) return null;
  const text = f.span(span);
  return note("span", text ? t("js.insights.span", text) : t("js.insights.span.none"));
}

function bar(parts: { w: number; c: string }[]): VNode {
  return h("div", { class: "d-ins-bar" }, parts.map((p, i) => h("i", { key: "s" + i, style: { width: pctW(p.w), background: p.c } })));
}

function estimate(t: Translate): VNode {
  return h("span", { class: "d-ins-chip d-ins-est", "data-tone": "warn" }, t("js.insights.estimate"));
}

function card(key: string, cls: string, ...kids: (Child | Child[])[]): VNode {
  return h("div", { key, class: "d-ins-card" + (cls ? " " + cls : "") }, ...kids);
}

function h3(title: string, right?: Child | Child[], cls?: string): VNode {
  return h("h3", { class: cls }, title, right === undefined ? null : h("span", { class: "d-ins-r" }, right));
}

function stat(key: string, label: string, value: Child | Child[], cls?: string): VNode {
  return h("div", { key, class: "d-ins-s" }, h("div", { class: "d-ins-a", title: label }, label), h("div", { class: "d-ins-b" + (cls ? " " + cls : "") }, value));
}

function section(key: string, letter: string, title: string, sub: string, ...kids: (Child | Child[])[]): VNode {
  return h("div", { key: "sec-" + key, class: "d-ins-sec" },
    h("div", { class: "d-ins-sh" }, h("span", { class: "d-ins-ltr" }, letter), h("h2", null, title), h("span", { class: "d-ins-sub" }, sub)),
    ...kids,
  );
}

export function view(s: ViewState, t: Translate, f: Fmt): VNode[] {
  return [
    h("div", { key: "view", class: "d-ins-view" },
      header(s, t),
      h("section", { key: "p-insights", class: "d-ins-panel", id: "d-ins-p-insights", role: "tabpanel", "aria-labelledby": "d-ins-t-insights", hidden: s.tab !== "insights" }, insightsPanel(s, t, f)),
      h("section", { key: "p-gallery", class: "d-ins-panel", id: "d-ins-p-gallery", role: "tabpanel", "aria-labelledby": "d-ins-t-gallery", hidden: s.tab !== "gallery" },
        empty(t("js.insights.gallery.empty.title"), t("js.insights.gallery.empty.body"))),
      h("section", { key: "p-viewer", class: "d-ins-panel", id: "d-ins-p-viewer", role: "tabpanel", "aria-labelledby": "d-ins-t-viewer", hidden: s.tab !== "viewer" },
        empty(t("js.insights.viewer.empty.title"), t("js.insights.viewer.empty.body"))),
    ),
  ];
}

function empty(title: string, body: string): VNode {
  return h("div", { key: "empty", class: "d-ins-empty" }, h("div", null, h("b", null, title), h("p", null, body)));
}

function header(s: ViewState, t: Translate): VNode {
  return h("div", { key: "hdr", class: "d-ins-hdr" },
    h("h1", null, t("js.insights.title")),
    h("div", { class: "d-ins-tabs", role: "tablist", "aria-label": t("js.insights.tabs") },
      TABS.map((tab) => h("button", {
        key: tab, type: "button", class: "d-ins-btn d-ins-tab", role: "tab", id: "d-ins-t-" + tab,
        "aria-selected": String(s.tab === tab), "aria-controls": "d-ins-p-" + tab, tabindex: s.tab === tab ? "0" : "-1",
        "data-act": "tab", "data-v": tab,
      }, t(TAB_KEYS[tab])))),
    h("div", { class: "d-ins-sp" }),
    // A disabled button gets no pointer events, so its wrapper carries the tooltip.
    h("span", { title: t("js.insights.generate_soon") },
      h("button", { type: "button", class: "d-ins-btn d-ins-cta", disabled: true, "aria-disabled": "true" }, t("js.insights.generate"))),
  );
}

function seg(act: string, label: string, values: string[], current: string, keys: Record<string, string>, t: Translate): VNode {
  return h("div", { key: act, class: "d-ins-grp" },
    h("span", { class: "d-ins-lbl" }, label),
    h("div", { class: "d-ins-seg", role: "group", "aria-label": label },
      values.map((v) => h("button", { key: v, type: "button", class: "d-ins-btn", "aria-pressed": String(v === current), "data-act": act, "data-v": v }, t(keys[v] ?? v)))),
  );
}

function controls(s: ViewState, t: Translate, f: Fmt): VNode {
  const d = s.data;
  const list = (d?.workspaces ?? []).filter((w) => w.key !== "").slice().sort((a, b) => a.label.localeCompare(b.label));
  const sync = d?.sync;
  const pending = s.loading || !!d?.refresh_pending;
  const syncText = !sync ? DASH : sync.last_sync_ms > 0 ? t("js.insights.sync", f.stamp(sync.last_sync_ms)) : t("js.insights.sync.never");
  const syncTip = !sync ? "" : t("js.insights.sync.tip", f.int(sync.entries)) + (d?.refresh_pending ? "\n" + t("js.insights.sync.refreshing") : "");
  return h("div", { key: "ctl", class: "d-ins-ctl" },
    seg("range", t("js.insights.range"), RANGES, s.range, RANGE_KEYS, t),
    seg("role", t("js.insights.role"), ROLES, s.role, ROLE_KEYS, t),
    h("label", { key: "ws", class: "d-ins-grp" },
      h("span", { class: "d-ins-lbl" }, t("js.insights.workspace")),
      h("select", { class: "d-ins-select", "data-act": "ws", ".value": s.workspace },
        h("option", { key: "", value: "" }, t("js.insights.workspace.all")),
        list.map((w) => h("option", { key: w.key, value: w.key, title: w.path }, w.label)),
      )),
    h("span", { key: "sync", class: "d-ins-pill", title: syncTip, role: "status" },
      h("span", { class: "d-ins-dot", "data-state": !sync || sync.last_sync_ms === 0 ? "none" : pending ? "pending" : "ok" }),
      pending && d ? t("js.insights.sync.refreshing") : syncText),
    h("span", { key: "cov", class: "d-ins-pill", title: t("js.insights.coverage.tip") },
      sync ? t("js.insights.coverage", f.int(sync.sessions_covered), f.int(sync.sessions_known)) : t("js.insights.coverage", DASH, DASH)),
  );
}

function insightsPanel(s: ViewState, t: Translate, f: Fmt): VNode[] {
  const out: VNode[] = [controls(s, t, f)];
  const d = s.data;
  const retry = h("button", { key: "retry", type: "button", class: "d-ins-btn d-ins-ghost", "data-act": "retry" }, t("js.insights.retry"));
  if (!d) {
    out.push(h("div", { key: "state", class: "d-ins-state" }, s.error ? [t("js.insights.error"), " ", retry] : t("js.insights.loading")));
    return out;
  }
  if (s.error) out.push(h("div", { key: "state", class: "d-ins-state" }, t("js.insights.error"), " ", retry));
  else if (d.metrics.sessions === 0 && d.metrics.turns === 0 && d.metrics.inputs === 0) out.push(h("div", { key: "state", class: "d-ins-state" }, t("js.insights.empty")));
  out.push(secA(d, t, f), secB(d, t, f), secC(d, t, f), secD(d, t, f));
  return out;
}

// ---------- A: key metrics ----------

function latencyOf(d: Overview): { p50: number | null; p95: number | null; key: string } {
  const m = d.metrics;
  if (d.role === "worker") return { p50: m.p50_ms, p95: m.p95_ms, key: "js.insights.kpi.latency.worker" };
  return { p50: m.lead_p50_ms, p95: m.lead_p95_ms, key: "js.insights.kpi.latency.lead" };
}

function usageNote(d: Overview, t: Translate, f: Fmt): VNode | null {
  const u = d.usage;
  if (u.scope === "account-wide") return note("scope", t("js.insights.scope.account"));
  const filtered = d.workspace !== "" || d.role !== "all";
  if (filtered) {
    const span = f.span(u.span);
    return note("scope", t("js.insights.scope.attributed", span || t("js.insights.span.none")));
  }
  return spanNote(u.span, t, f);
}

function secA(d: Overview, t: Translate, f: Fmt): VNode {
  const m = d.metrics;
  const ses = m.lead_sessions + m.worker_sessions;
  const lat = latencyOf(d);
  const tk = d.projects.tickets;
  const done = tk ? ratio(tk.done, tk.done + tk.dropped) : null;
  const u = d.usage;
  const failRate = m.tool_failure_rate;
  const kpis = h("div", { key: "kpi", class: "d-ins-grid d-ins-g5" },
    card("ses", "",
      h("div", { class: "d-ins-k" }, t("js.insights.kpi.sessions")),
      big(t, { v: f.int(m.sessions), u: "" }),
      bar([{ w: ses > 0 ? m.lead_sessions / ses : 0, c: "var(--wb-primary)" }, { w: ses > 0 ? m.worker_sessions / ses : 0, c: TRACK }]),
      h("div", { class: "d-ins-d" },
        h("span", { key: "l" }, t("js.insights.kpi.lead"), " ", h("b", null, f.int(m.lead_sessions))),
        h("span", { key: "w" }, t("js.insights.kpi.worker"), " ", h("b", null, f.int(m.worker_sessions)))),
      spanNote(m.span, t, f)),
    card("tools", "",
      h("div", { class: "d-ins-k" }, t("js.insights.kpi.tool_calls")),
      big(t, f.compact(m.tool_calls)),
      bar([{ w: failRate ?? 0, c: "var(--wb-fail)" }, { w: failRate === null ? 0 : 1 - failRate, c: TRACK }]),
      h("div", { class: "d-ins-d" },
        h("span", { key: "r" }, t("js.insights.kpi.failure_rate"), " ", h("b", { class: tone(failRate) }, maybe(t, failRate, f.pct))),
        h("span", { key: "f" }, t("js.insights.kpi.failures"), " ", h("b", null, f.int(m.tool_failures)))),
      spanNote(m.span, t, f)),
    card("lat", "",
      h("div", { class: "d-ins-k" }, t(lat.key)),
      big(t, lat.p50 === null ? null : { v: f.dur(lat.p50).v, u: f.dur(lat.p50).u + " p50" }),
      h("div", { class: "d-ins-d" },
        h("span", { key: "p95" }, "p95 ", h("b", null, maybe(t, lat.p95, f.durText))),
        h("span", { key: "turns" }, t("js.insights.kpi.turns"), " ", h("b", null, f.int(m.turns))),
        h("span", { key: "fail" }, t("js.insights.kpi.turn_failures"), " ", h("b", { class: m.turn_failures > 0 ? "d-ins-fail" : "" }, f.int(m.turn_failures)))),
      spark(d.days.map((x) => x.turns), "var(--d-ins-reply)", t("js.insights.kpi.turns_daily")),
      spanNote(m.span, t, f)),
    card("tickets", "",
      h("div", { class: "d-ins-k" }, t("js.insights.kpi.tickets")),
      big(t, done === null ? null : { v: (done * 100).toFixed(1), u: "%" }, tk ? undefined : t("js.insights.funnel.none")),
      bar([{ w: done ?? 0, c: "var(--wb-ok)" }, { w: done === null ? 0 : 1 - done, c: TRACK }]),
      tk ? h("div", { class: "d-ins-d" },
        h("span", { key: "done" }, t("js.insights.kpi.done"), " ", h("b", null, f.int(tk.done))),
        h("span", { key: "drop" }, t("js.insights.kpi.dropped"), " ", h("b", null, f.int(tk.dropped))),
        h("span", { key: "recent" }, t("js.insights.kpi.recent"), " ", h("b", { class: tk.recent_done > 0 ? "d-ins-ok" : "" }, "+" + f.int(tk.recent_done)))) : null,
      spanNote(d.projects.span, t, f)),
    card("usage", "",
      h("div", { class: "d-ins-k" }, t("js.insights.kpi.tokens")),
      big(t, u.tokens === null ? null : f.compact(u.tokens)),
      h("div", { class: "d-ins-d" },
        h("span", { key: "cost" }, t("js.insights.kpi.cost"), " ", h("b", null, maybe(t, u.estimated_usd, f.usd)), estimate(t)),
        h("span", { key: "cache" }, t("js.insights.kpi.cache_hit"), " ", h("b", { class: "d-ins-ok" }, maybe(t, u.cache_hit_ratio, f.pct)))),
      usageNote(d, t, f)),
  );
  return section("a", "A", t("js.insights.sec.a"), t(RANGE_KEYS[d.range]) + " · " + t(ROLE_KEYS[d.role]), kpis, d.workspace === "" ? breakdown(d, t, f) : null);
}

function breakdown(d: Overview, t: Translate, f: Fmt): VNode {
  const usage = new Map<string, Usage>();
  for (const w of d.usage.by_workspace) usage.set(w.key, w.usage);
  const rows = d.workspaces.filter((w) => w.key !== "").slice().sort((a, b) => b.metrics.sessions - a.metrics.sessions || a.label.localeCompare(b.label));
  const loose = d.workspaces.find((w) => w.key === "");
  const looseUsage = usage.get("");
  const cells = (m: Metrics | null, done: number | null, last: number | null, u: Usage | undefined): VNode[] => [
    h("td", { key: "ses" }, m ? f.int(m.sessions) : nul(t)),
    h("td", { key: "tools" }, m ? f.int(m.tool_calls) : nul(t)),
    h("td", { key: "rate", class: m ? tone(m.tool_failure_rate) : "" }, m ? maybe(t, m.tool_failure_rate, f.pct) : nul(t)),
    h("td", { key: "done" }, maybe(t, done, f.int)),
    h("td", { key: "last" }, maybe(t, last, f.stamp)),
    h("td", { key: "tok" }, maybe(t, u?.tokens ?? null, f.compactText)),
    h("td", { key: "usd" }, maybe(t, u?.estimated_usd ?? null, f.usd)),
  ];
  const body = rows.map((w) => h("tr", { key: "w:" + w.key, class: "d-ins-row", "data-act": "ws", "data-v": w.key, tabindex: "0", title: w.path },
    h("td", { key: "name" }, h("span", { class: "d-ins-nm" }, w.label), h("span", { class: "d-ins-path" }, w.path)),
    cells(w.metrics, w.project.tickets?.done ?? null, w.last_activity_ms, usage.get(w.key))));
  if (loose || looseUsage) {
    body.push(h("tr", { key: "loose", title: t("js.insights.unattributed.tip") },
      h("td", { key: "name" }, h("span", { class: "d-ins-nm d-ins-muted" }, t("js.insights.unattributed"))),
      cells(loose?.metrics ?? null, null, loose?.last_activity_ms ?? null, looseUsage)));
  }
  return card("ws", "",
    h3(t("js.insights.ws.title"), t("js.insights.ws.hint")),
    h("div", { class: "d-ins-tw" }, h("table", { class: "d-ins-t" },
      h("thead", null, h("tr", null,
        h("th", null, t("js.insights.col.workspace")),
        h("th", null, t("js.insights.col.sessions")),
        h("th", null, t("js.insights.col.tool_calls")),
        h("th", null, t("js.insights.col.failure_rate")),
        h("th", null, t("js.insights.col.tickets_done")),
        h("th", null, t("js.insights.col.last_activity")),
        h("th", null, t("js.insights.col.tokens")),
        h("th", null, t("js.insights.col.cost"), estimate(t)))),
      h("tbody", null, body.length ? body : h("tr", { key: "none" }, h("td", { colspan: "8", class: "d-ins-muted" }, t("js.insights.ws.none")))))),
  );
}

// ---------- B: harnesses ----------

function secB(d: Overview, t: Translate, f: Fmt): VNode {
  const hs = d.harnesses.slice().sort((a, b) => b.metrics.sessions - a.metrics.sessions || a.harness.localeCompare(b.harness));
  const sub = d.usage.scope === "account-wide" ? t("js.insights.scope.account") : t("js.insights.sec.b.sub");
  if (hs.length === 0) return section("b", "B", t("js.insights.sec.b"), sub, card("none", "", h("div", { class: "d-ins-muted" }, t("js.insights.harness.none"))));
  const rows = hs.map((x) => {
    const m = x.metrics;
    const u = x.usage;
    const err = ratio(m.turn_failures, m.turns);
    const i = u.input ?? 0;
    const c = u.cache_read ?? 0;
    const o = u.output ?? 0;
    const sum = i + c + o;
    return h("tr", { key: x.harness },
      h("td", { key: "name" }, h("span", { class: "d-ins-nm" }, h("i", { class: "d-ins-sw", style: { background: harnessColor(x.harness) } }), harnessName(x.harness))),
      h("td", { key: "ses" }, f.int(m.sessions)),
      h("td", { key: "tps" }, maybe(t, m.output_tps, (n) => n.toFixed(1), t("js.insights.tps.null"))),
      h("td", { key: "err", class: tone(err) }, maybe(t, err, f.pct)),
      h("td", { key: "p50" }, maybe(t, m.p50_ms, f.durText)),
      h("td", { key: "p95" }, maybe(t, m.p95_ms, f.durText)),
      h("td", { key: "mix" }, sum > 0 ? h("div", { class: "d-ins-mbar" },
        h("i", { key: "i", style: { width: pctW(i / sum), background: "var(--wb-primary)" } }),
        h("i", { key: "c", style: { width: pctW(c / sum), background: "var(--wb-ok)" } }),
        h("i", { key: "o", style: { width: pctW(o / sum), background: "var(--wb-hot)" } })) : nul(t)),
      h("td", { key: "io" }, u.available ? f.compactText(i) + " / " + f.compactText(c) + " / " + f.compactText(o) : nul(t)),
      h("td", { key: "usd" }, maybe(t, u.estimated_usd, f.usd)),
      h("td", { key: "trend" }, spark(x.daily.map((day) => day.turns), harnessColor(x.harness), t("js.insights.col.trend"), 70, 22, "d-ins-tspark")),
    );
  });
  const costs: BarItem[] = hs.map((x) => ({ key: x.harness, name: harnessName(x.harness), value: x.usage.estimated_usd ?? 0, color: harnessColor(x.harness), label: x.usage.estimated_usd === null ? DASH : f.usd(x.usage.estimated_usd) }));
  const errs: BarItem[] = hs.map((x) => {
    const err = ratio(x.metrics.turn_failures, x.metrics.turns);
    const cls = tone(err);
    return { key: x.harness, name: harnessName(x.harness), value: err ?? 0, color: cls === "d-ins-fail" ? "var(--wb-fail)" : cls === "d-ins-warn" ? "var(--wb-warn)" : harnessColor(x.harness), label: err === null ? DASH : f.pct(err) };
  });
  const lats: LatItem[] = hs.map((x) => ({
    key: x.harness, name: harnessName(x.harness), p50: x.metrics.p50_ms, p95: x.metrics.p95_ms, color: harnessColor(x.harness),
    label: (x.metrics.p50_ms === null ? DASH : f.durText(x.metrics.p50_ms)) + " / " + (x.metrics.p95_ms === null ? DASH : f.durText(x.metrics.p95_ms)),
  }));
  return section("b", "B", t("js.insights.sec.b"), sub,
    card("table", "",
      h("div", { class: "d-ins-tw" }, h("table", { class: "d-ins-t" },
        h("thead", null, h("tr", null,
          h("th", null, t("js.insights.col.harness")),
          h("th", null, t("js.insights.col.sessions")),
          h("th", { title: t("js.insights.tps.null") }, t("js.insights.col.tps")),
          h("th", { title: t("js.insights.col.error_rate.tip") }, t("js.insights.col.error_rate")),
          h("th", null, "p50"),
          h("th", null, "p95"),
          h("th", null, t("js.insights.col.mix")),
          h("th", null, t("js.insights.col.io")),
          h("th", null, t("js.insights.col.cost"), estimate(t)),
          h("th", null, t("js.insights.col.trend")))),
        h("tbody", null, rows))),
      h("div", { class: "d-ins-legend" },
        h("span", { key: "i" }, h("i", { style: { background: "var(--wb-primary)" } }), t("js.insights.legend.input")),
        h("span", { key: "c" }, h("i", { style: { background: "var(--wb-ok)" } }), t("js.insights.legend.cache")),
        h("span", { key: "o" }, h("i", { style: { background: "var(--wb-hot)" } }), t("js.insights.legend.output")),
        h("span", { key: "t" }, t("js.insights.legend.trend")))),
    h("div", { key: "charts", class: "d-ins-grid d-ins-g3" },
      card("cost", "", h3(t("js.insights.chart.cost"), estimate(t)), hbars(costs, t("js.insights.chart.cost"))),
      card("err", "", h3(t("js.insights.chart.errors"), "%"), hbars(errs, t("js.insights.chart.errors"))),
      card("lat", "", h3(t("js.insights.chart.latency"), "p50 / p95"), latbars(lats, t("js.insights.chart.latency")))),
  );
}

// ---------- C: working patterns ----------

function toolRows(tools: Tool[], t: Translate, f: Fmt): VNode[] {
  const top = tools.slice().sort((a, b) => b.calls - a.calls || a.name.localeCompare(b.name)).slice(0, 10);
  const max = Math.max(0, ...top.map((x) => x.calls));
  return top.map((x) => {
    const full = max > 0 ? barWidth(x.calls, max, 100) : 0;
    const fail = x.calls > 0 ? (full * x.failed) / x.calls : 0;
    const name = x.name || t("js.insights.tools.unnamed");
    return h("div", { key: "t:" + x.name, class: "d-ins-hb" },
      h("span", { class: "d-ins-n", title: name }, name),
      h("div", { class: "d-ins-tr" }, h("i", { style: { width: full.toFixed(2) + "%" } }), h("u", { style: { width: fail.toFixed(2) + "%" } })),
      h("span", { class: "d-ins-c" }, f.int(x.calls), h("em", { class: tone(x.failure_rate) }, maybe(t, x.failure_rate, f.pct))));
  });
}

function secC(d: Overview, t: Translate, f: Fmt): VNode {
  const m = d.metrics;
  const total = d.hours.reduce((a, b) => a + b, 0);
  const peak = peakIndex(d.hours);
  const color = d.role === "lead" ? "var(--d-ins-think)" : "var(--wb-primary)";
  const split = m.answer_inputs + m.direct_inputs;
  const ans = ratio(m.answer_inputs, split);
  const dir = ratio(m.direct_inputs, split);
  const first = d.days[0];
  const last = d.days[d.days.length - 1];
  const unattributed = d.tools.reduce((a, x) => a + x.unattributed_failures, 0);
  const tools = toolRows(d.tools, t, f);
  return section("c", "C", t("js.insights.sec.c"), t("js.insights.hours.tz", d.timezone || DASH),
    h("div", { key: "row", class: "d-ins-grid d-ins-g21" },
      card("hours", "",
        h3(t("js.insights.hours.title"), peak >= 0 ? t("js.insights.hours.sub", f.int(total), (peak < 10 ? "0" : "") + peak) : t("js.insights.span.none")),
        hours(d.hours, color, f.int(d.hours[peak] ?? 0), t("js.insights.hours.title")),
        h("div", { class: "d-ins-legend" }, h("span", null, h("i", { style: { background: color } }), t("js.insights.hours.legend", t(ROLE_KEYS[d.role])))),
        spanNote(m.span, t, f)),
      card("intervene", "",
        h3(t("js.insights.intervene.title"), t(ROLE_KEYS[d.role])),
        h("div", { class: "d-ins-vd" },
          h("i", { key: "a", style: { width: pctW(ans ?? 0), background: "var(--d-ins-think)" } }),
          h("i", { key: "d", style: { width: pctW(dir ?? 0), background: "var(--wb-primary)" } })),
        h("div", { class: "d-ins-grid d-ins-g2" },
          stat("a", t("js.insights.intervene.answers"), [f.int(m.answer_inputs), ans === null ? null : h("small", null, f.pct(ans))]),
          stat("d", t("js.insights.intervene.direct"), [f.int(m.direct_inputs), dir === null ? null : h("small", null, f.pct(dir))])),
        h("div", { class: "d-ins-d" },
          h("span", { key: "voice" }, t("js.insights.intervene.voice"), " ", h("b", null, f.int(m.voice_inputs))),
          h("span", { key: "int" }, t("js.insights.intervene.interrupt"), " ", h("b", null, maybe(t, m.interrupt_ratio, f.pct, t("js.insights.intervene.interrupt_null"))))),
        h3(t("js.insights.intervene.days"), undefined, "d-ins-h3b"),
        cols(d.days.map((x) => x.inputs), { height: 56, color: "var(--d-ins-think)", first: first ? f.day(first.day) : "", last: last ? f.day(last.day) : "" }, t("js.insights.intervene.days"))),
    ),
    card("tools", "",
      h3(t("js.insights.tools.title"), t("js.insights.tools.sub")),
      tools.length ? tools : h("div", { class: "d-ins-muted" }, t("js.insights.tools.none")),
      unattributed > 0 ? note("unattr", t("js.insights.tools.unattributed", f.int(unattributed))) : null,
      d.role !== "all" ? note("roles", t("js.insights.tools.all_roles")) : null),
  );
}

// ---------- D: outcomes & friction ----------

function verdictLine(v: VerdictCounts | null, t: Translate, f: Fmt): Child {
  if (!v) return nul(t, t("js.insights.verdict.ledger_none"));
  return "PASS " + f.int(v.pass) + " · NEEDS_FIX " + f.int(v.needs_fix) + " · BLOCK " + f.int(v.block);
}

function frictionChip(x: Friction, t: Translate, f: Fmt): VNode {
  const kind = FRICTION[x.kind];
  const label = x.kind === "keyword" ? t("js.insights.friction.keyword", x.keyword) : kind ? t(kind.key) : x.kind;
  const toneName = x.kind === "keyword" ? "warn" : (kind?.tone ?? "");
  return h("span", { key: x.kind + ":" + x.keyword, class: "d-ins-chip", "data-tone": toneName || null, title: x.count === null ? t("js.insights.friction.null") : null },
    label, h("em", null, x.count === null ? DASH : f.int(x.count) + (x.capped ? "+" : "")));
}

function secD(d: Overview, t: Translate, f: Fmt): VNode {
  const m = d.metrics;
  const tk = d.projects.tickets;
  const git = d.projects.git;
  const v = d.verdicts.total;
  const vSum = v.pass + v.needs_fix + v.block;
  const funnel = tk
    ? (() => {
        const rows: [string, number, string][] = [
          [t("js.insights.funnel.idea"), tk.idea, "var(--wb-muted-fg)"],
          [t("js.insights.funnel.todo"), tk.todo, "var(--wb-primary)"],
          [t("js.insights.funnel.ready"), tk.ready, "var(--wb-warn)"],
          [t("js.insights.funnel.done"), tk.done, "var(--wb-ok)"],
          [t("js.insights.funnel.dropped"), tk.dropped, "var(--wb-fail)"],
        ];
        const max = Math.log(Math.max(1, ...rows.map((r) => r[1])) + 1);
        return h("div", { class: "d-ins-fn" },
          rows.map(([label, n, c], i) => h("div", { key: "f" + i, class: "d-ins-fr" },
            h("span", { class: "d-ins-muted" }, label),
            h("div", { class: "d-ins-ft" }, h("i", { style: { width: ((100 * Math.log(n + 1)) / max).toFixed(2) + "%", background: c } })),
            h("b", null, f.int(n)))),
          note("log", t("js.insights.funnel.log")));
      })()
    : h("div", { class: "d-ins-muted" }, t("js.insights.funnel.none"));
  const daily = git?.daily ?? [];
  const short = daily.length <= 7;
  const firstGit = daily[0];
  const lastGit = daily[daily.length - 1];
  const gitBody = git
    ? [
        h("div", { key: "stats", class: "d-ins-stat3" },
          stat("c", t("js.insights.git.commits"), f.int(git.commits)),
          stat("r", t("js.insights.git.reverts"), f.int(git.reverts), git.reverts === 0 ? "d-ins-ok" : "d-ins-warn"),
          stat("h", t("js.insights.git.hotfixes"), f.int(git.hotfixes), git.hotfixes > 0 ? "d-ins-warn" : "")),
        h("div", { key: "chart" }, cols(daily.map((x) => x.commits), short
          ? { height: 72, color: "var(--wb-ok)", labels: daily.map((x) => f.day(x.day)), values: daily.map((x) => f.int(x.commits)), gap: 10 }
          : { height: 60, color: "var(--wb-ok)", first: firstGit ? f.day(firstGit.day) : "", last: lastGit ? f.day(lastGit.day) : "" }, t("js.insights.git.title"))),
        git.reset_backouts !== null ? note("backouts", t("js.insights.git.backouts", f.int(git.reset_backouts))) : null,
      ]
    : [h("div", { key: "none", class: "d-ins-muted" }, t("js.insights.git.none"))];
  const vRows: [string, number, string][] = [
    ["PASS", v.pass, "var(--wb-ok)"],
    ["NEEDS_FIX", v.needs_fix, "var(--wb-warn)"],
    ["BLOCK", v.block, "var(--wb-hot)"],
  ];
  const vMax = Math.max(0, ...vRows.map((r) => r[1]));
  const firstDay = d.days[0];
  const lastDay = d.days[d.days.length - 1];
  return section("d", "D", t("js.insights.sec.d"), d.projects.stale ? t("js.insights.projects.stale") : t("js.insights.sec.d.sub"),
    h("div", { key: "row1", class: "d-ins-grid d-ins-g3" },
      card("funnel", "", h3(t("js.insights.funnel.title")), funnel, spanNote(d.projects.span, t, f)),
      card("git", "", h3(t("js.insights.git.title"), d.projects.track || undefined), gitBody),
      card("verdict", "",
        h3(t("js.insights.verdict.title"), "PASS · NEEDS_FIX · BLOCK"),
        h("div", { class: "d-ins-vd" }, vRows.map(([, n, c], i) => h("i", { key: "v" + i, style: { width: pctW(vSum > 0 ? n / vSum : 0), background: c } }))),
        vRows.map(([label, n, c]) => h("div", { key: "r:" + label, class: "d-ins-hb d-ins-hbv" },
          h("span", { class: "d-ins-n" }, label),
          h("div", { class: "d-ins-tr" }, h("i", { style: { width: (vMax > 0 ? barWidth(n, vMax, 100) : 0).toFixed(2) + "%", background: c } })),
          h("span", { class: "d-ins-c" }, f.int(n)))),
        h("div", { key: "rev", class: "d-ins-subhd" }, t("js.insights.verdict.reviewer")),
        h("div", { key: "revl", class: "d-ins-d" }, verdictLine(d.verdicts.reviewer, t, f)),
        h("div", { key: "led", class: "d-ins-subhd" }, t("js.insights.verdict.ledger")),
        h("div", { key: "ledl", class: "d-ins-d" }, verdictLine(d.verdicts.ledger, t, f)),
        note("n", t("js.insights.verdict.note"))),
    ),
    h("div", { key: "row2", class: "d-ins-grid d-ins-g3" },
      card("exec", "",
        h3(t("js.insights.exec.title"), t("js.insights.exec.sub")),
        h("div", { class: "d-ins-stat3" },
          stat("f", t("js.insights.exec.failures"), f.int(m.exec_failures), m.exec_failures > 0 ? "d-ins-fail" : ""),
          stat("u", t("js.insights.exec.unclassified"), f.int(m.exec_unclassified)),
          stat("w", t("js.insights.exec.wakes"), f.int(m.exec_wakes))),
        note("n", t("js.insights.exec.note"))),
      card("compact", "",
        h3(t("js.insights.compact.title")),
        h("div", { class: "d-ins-stat3" },
          stat("c", t("js.insights.compact.count"), f.int(m.compactions)),
          stat("f", t("js.insights.compact.failures"), f.int(m.compaction_failures), m.compaction_failures > 0 ? "d-ins-fail" : ""),
          stat("p", t("js.insights.compact.per_session"), maybe(t, m.compactions_per_session, (n) => n.toFixed(2)))),
        cols(d.days.map((x) => x.compactions), { height: 50, color: "var(--d-ins-compact)", first: firstDay ? f.day(firstDay.day) : "", last: lastDay ? f.day(lastDay.day) : "" }, t("js.insights.compact.title"))),
      card("friction", "",
        h3(t("js.insights.friction.title"), t("js.insights.friction.sub")),
        d.friction.length
          ? h("div", { class: "d-ins-kw" }, d.friction.map((x) => frictionChip(x, t, f)))
          : h("div", { class: "d-ins-muted" }, t("js.insights.friction.empty"))),
    ),
  );
}
