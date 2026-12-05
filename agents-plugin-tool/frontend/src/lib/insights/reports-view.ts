// The report tabs as pure functions of the page state: the gallery of saved
// static reports (one keyed card per report, so adding or deleting one
// inserts or removes exactly one card), the generate drawer, and the viewer
// that frames a stored report in a sandbox. Strings come from the inlined
// js.insights.* table.

import { h } from "./vdom.ts";
import type { VNode } from "./vdom.ts";
import { formatBytes } from "../../format-bytes.ts";
import { PRESETS, canGenerate, estimateSize, fileName, harnessOf, hasToggle, llmAvailable, llmOn, optionsReady, requestSections } from "./drawer.ts";
import type { Drawer, Toggle } from "./drawer.ts";
import type { Fmt } from "./format.ts";
import type { Preset, Range, Report, Translate, Variant, Workspace } from "./types.ts";

export interface Viewer {
  id: string;
  variant: Variant;
}

export interface ReportsState {
  range: Range;
  reports: Report[] | null; // null until the first list answer
  reportsError: boolean;
  drawer: Drawer;
  viewer: Viewer;
  holding: { id: string; phase: string } | null;
  deleting: string[];
  notice: string; // a failed delete, shown above the gallery
  now: number;
}

const RANGE_LABEL: Record<string, string> = {
  "7d": "js.insights.range.7d",
  "30d": "js.insights.range.30d",
  all: "js.insights.range.all",
};
const PRESET_LABEL: Record<Preset, string> = {
  personal_full: "js.insights.report.full",
  shareable: "js.insights.report.shareable",
};
const RANGES: Range[] = ["7d", "30d", "all"];
const VARIANTS: Variant[] = ["full", "shareable"];

export function reportUrl(id: string, part: "frame" | "download", variant?: Variant): string {
  const base = "/api/insights/reports/" + encodeURIComponent(id) + "/" + part;
  return variant ? base + "?variant=" + variant : base;
}

export function variantOf(r: Report | undefined): Variant {
  return r?.preset === "shareable" ? "shareable" : "full";
}

function empty(key: string, title: string, body: string, ...extra: VNode[]): VNode {
  return h("div", { key, class: "d-ins-empty" }, h("div", null, h("b", null, title), h("p", null, body), extra));
}

function rangeLabel(t: Translate, range: string): string {
  const key = RANGE_LABEL[range];
  return key ? t(key) : range;
}

// ---------- gallery ----------

export function galleryPanel(s: ReportsState, workspaces: Workspace[], t: Translate, f: Fmt): VNode[] {
  const list = s.reports;
  const total = (list ?? []).reduce((n, r) => n + r.size, 0);
  const bar = h("div", { key: "gbar", class: "d-ins-gbar" },
    h("span", { class: "d-ins-chip" }, list ? t("js.insights.gallery.count", f.int(list.length)) : "…"),
    h("span", { class: "d-ins-pill" }, t("js.insights.gallery.storage", formatBytes(total))),
    s.notice ? h("span", { key: "notice", class: "d-ins-alert", role: "alert" }, s.notice) : null);
  let body: VNode;
  if (list === null) {
    body = s.reportsError
      ? h("div", { key: "state", class: "d-ins-state" }, t("js.insights.gallery.error"), " ",
        h("button", { type: "button", class: "d-ins-btn d-ins-ghost", "data-act": "reports" }, t("js.insights.retry")))
      : h("div", { key: "state", class: "d-ins-state" }, t("js.insights.loading"));
  } else if (list.length === 0) {
    body = empty("empty", t("js.insights.gallery.empty.title"), t("js.insights.gallery.empty.body"),
      h("button", { type: "button", class: "d-ins-btn d-ins-cta", "data-act": "new" }, t("js.insights.generate")));
  } else {
    body = h("div", { key: "gal", class: "d-ins-gal" },
      list.map((r) => reportCard(r, s, t, f)),
      h("button", { key: "new", type: "button", class: "d-ins-btn d-ins-new", "data-act": "new" },
        h("span", { class: "d-ins-plus" }, "+"),
        h("span", null, t("js.insights.gallery.new")),
        h("span", { class: "d-ins-muted d-ins-newsub" }, t("js.insights.gallery.new_sub"))));
  }
  const drawer = s.drawer.open ? drawerCard(s, list ?? [], workspaces, t, f) : null;
  return [
    bar,
    h("div", { key: "gwrap", class: "d-ins-gwrap", "data-open": s.drawer.open ? "true" : null }, body, drawer),
  ];
}

function reportCard(r: Report, s: ReportsState, t: Translate, f: Fmt): VNode {
  const preset: Preset = r.preset === "shareable" ? "shareable" : "personal_full";
  const deleting = s.deleting.includes(r.id);
  const hold = s.holding && s.holding.id === r.id ? s.holding.phase : null;
  return h("div", { key: "r:" + r.id, class: "d-ins-card d-ins-rc", "data-report": r.id },
    h("div", { class: "d-ins-rtop" },
      h("h4", null, r.title),
      h("div", { class: "d-ins-rng" }, r.scope_label + " · " + rangeLabel(t, r.range) + " · " + f.stamp(r.created_ms))),
    h("div", { class: "d-ins-tags" },
      h("span", { class: "d-ins-chip", "data-tone": preset === "shareable" ? "ok" : "p" }, t(PRESET_LABEL[preset])),
      r.llm
        ? h("span", { class: "d-ins-chip", "data-tone": "think" }, t("js.insights.gallery.llm"))
        : h("span", { class: "d-ins-chip" }, t("js.insights.gallery.static"))),
    r.persona ? h("div", { class: "d-ins-persona", title: r.persona }, r.persona) : null,
    r.teaser ? h("div", { class: "d-ins-teaser", title: r.teaser }, r.teaser) : null,
    h("div", { class: "d-ins-ms" },
      r.metrics.slice(0, 3).map((m, i) => h("div", { key: "m" + i + ":" + m.metric_key },
        h("div", { class: "d-ins-a", title: m.label }, m.label),
        h("div", { class: "d-ins-b" }, m.value)))),
    h("div", { class: "d-ins-ac" },
      h("button", { type: "button", class: "d-ins-btn d-ins-ghost d-ins-pri", "data-act": "open", "data-v": r.id }, t("js.insights.gallery.open")),
      h("a", { class: "d-ins-btn d-ins-ghost", href: reportUrl(r.id, "download", "full"), download: "" }, t("js.insights.gallery.download")),
      h("button", {
        type: "button", class: "d-ins-btn d-ins-ghost d-ins-dng", "data-hold": r.id, "data-hold-state": hold,
        title: t("js.insights.gallery.delete_hold"), "aria-label": t("js.insights.gallery.delete_hold"),
        disabled: deleting, "aria-busy": deleting ? "true" : null,
      }, h("span", null, deleting ? t("js.insights.gallery.deleting") : t("js.insights.gallery.delete"))),
      h("span", { class: "d-ins-meta" }, formatBytes(r.size))),
  );
}

// ---------- generate drawer ----------

function drawerSeg(act: string, label: string, values: string[], current: string, text: (v: string) => string): VNode {
  return h("div", { class: "d-ins-seg", role: "group", "aria-label": label },
    values.map((v) => h("button", { key: v, type: "button", class: "d-ins-btn", "aria-pressed": String(v === current), "data-act": act, "data-v": v }, text(v))));
}

const STATIC_TOGGLES: Exclude<Toggle, "narrative">[] = ["01", "03", "05", "snapshot"];
const SECTION_LABEL: Record<Exclude<Toggle, "narrative">, string> = {
  "01": "js.insights.report.glance",
  "03": "js.insights.report.work",
  "05": "js.insights.friction.title",
  snapshot: "js.insights.report.snapshot",
};

// routing is the harness · model · effort line of the harness a job would use.
export function routing(d: Drawer): string {
  const id = harnessOf(d);
  const x = d.options?.harnesses.find((o) => o.id === id);
  return x ? [x.label || x.id, x.model, x.effort].filter(Boolean).join(" · ") : "";
}

// llmFields: the switch with its estimate (shown before Generate, for the
// drawer's current range and scope) and, while it is on, the routing a job
// would use, a picker when more than one harness is offered. Unavailable
// routing leaves the switch disabled with the reason as its tooltip.
function llmFields(d: Drawer, t: Translate, f: Fmt): VNode {
  const avail = llmAvailable(d);
  const on = llmOn(d);
  const live = avail && !d.submitting;
  const ready = optionsReady(d);
  const reason = ready ? d.optionsError || t("js.insights.report.llm_unavailable") : t("js.insights.drawer.llm_estimating");
  const est = d.options?.estimate;
  let sub = t("js.insights.drawer.llm_sub");
  if (on && est) {
    const duration = est.seconds >= 60
      ? t("js.insights.drawer.estimate_minutes", f.int(Math.ceil(est.seconds / 60)))
      : t("js.insights.drawer.estimate_seconds", f.int(Math.round(est.seconds)));
    sub = t("js.insights.drawer.llm_on_sub", f.compactText(est.input_tokens), f.compactText(est.output_cap_tokens), duration);
  }
  else if (d.llm && !ready) sub = t("js.insights.drawer.llm_estimating");
  const offered = d.options?.harnesses ?? [];
  const current = harnessOf(d);
  return h("div", { key: "llm", class: "d-ins-fld" },
    h("div", {
      class: "d-ins-tgl", role: "switch", "aria-checked": String(on), "aria-disabled": live ? null : "true", tabindex: "0",
      title: avail ? null : reason, "data-act": live ? "d-llm" : null, "data-v": on ? "0" : "1",
    },
    h("span", { class: "d-ins-tg" }),
    h("span", { class: "d-ins-tx" }, t("js.insights.drawer.llm"), h("small", { "aria-live": "polite" }, sub))),
    on && offered.length > 1
      ? h("label", { key: "pick", class: "d-ins-hpick" },
        h("span", { class: "d-ins-lbl" }, t("js.insights.drawer.harness")),
        h("select", { class: "d-ins-select d-ins-wide", "data-act": "d-harness", ".value": current, disabled: d.submitting },
          offered.map((x) => h("option", { key: x.id, value: x.id }, [x.label || x.id, x.model].filter(Boolean).join(" · ")))))
      : null,
    on ? h("div", { key: "route", class: "d-ins-note" }, t("js.insights.drawer.routing", routing(d))) : null);
}

function drawerCard(s: ReportsState, reports: Report[], workspaces: Workspace[], t: Translate, f: Fmt): VNode {
  const d = s.drawer;
  const list = workspaces.filter((w) => w.key !== "").slice().sort((a, b) => a.label.localeCompare(b.label));
  const busy = d.submitting;
  const on = llmOn(d);
  return h("aside", { key: "drawer", class: "d-ins-card d-ins-drawer", id: "d-ins-drawer", "aria-label": t("js.insights.drawer.title"), "aria-busy": busy ? "true" : null },
    h("h3", null, t("js.insights.drawer.title"),
      h("button", { type: "button", class: "d-ins-btn d-ins-ibtn", "data-act": "drawer-close", title: t("js.insights.drawer.close"), "aria-label": t("js.insights.drawer.close") }, "✕")),
    h("div", { key: "range", class: "d-ins-fld" },
      h("span", { class: "d-ins-lbl" }, t("js.insights.range")),
      drawerSeg("d-range", t("js.insights.range"), RANGES, d.range, (v) => rangeLabel(t, v))),
    h("label", { key: "scope", class: "d-ins-fld" },
      h("span", { class: "d-ins-lbl" }, t("js.insights.drawer.scope")),
      h("select", { class: "d-ins-select d-ins-wide", "data-act": "d-ws", ".value": d.workspace },
        h("option", { key: "", value: "" }, t("js.insights.workspace.all")),
        list.map((w) => h("option", { key: w.key, value: w.key, title: w.path }, w.label)))),
    h("div", { key: "preset", class: "d-ins-fld" },
      h("span", { class: "d-ins-lbl" }, t("js.insights.drawer.preset")),
      drawerSeg("d-preset", t("js.insights.drawer.preset"), PRESETS, d.preset, (v) => t(PRESET_LABEL[v as Preset])),
      h("div", { class: "d-ins-note" }, d.preset === "shareable" ? t("js.insights.drawer.note.shareable") : t("js.insights.drawer.note.full"))),
    h("div", { key: "sections", class: "d-ins-fld", role: "group", "aria-label": t("js.insights.drawer.sections") },
      h("span", { class: "d-ins-lbl" }, t("js.insights.drawer.sections")),
      STATIC_TOGGLES.map((sec) => h("label", { key: sec, class: "d-ins-chk" },
        h("input", { type: "checkbox", "data-act": "d-sec", "data-v": sec, ".checked": hasToggle(d, sec) }),
        sec === "snapshot" ? null : h("span", { class: "d-ins-sn" }, sec),
        t(SECTION_LABEL[sec]))),
      h("label", { key: "narrative", class: "d-ins-chk", "aria-disabled": on ? null : "true", title: on ? null : t("js.insights.drawer.llm_only") },
        h("input", { type: "checkbox", "data-act": "d-sec", "data-v": "narrative", disabled: !on, ".checked": on && hasToggle(d, "narrative") }),
        h("span", { class: "d-ins-sn" }, "02·04·06·07·08"),
        t("js.insights.drawer.narrative"),
        on ? null : h("span", { class: "d-ins-t2" }, t("js.insights.drawer.llm_only")))),
    llmFields(d, t, f),
    h("div", { key: "size", class: "d-ins-size" },
      t("js.insights.drawer.size"), " ", h("b", null, "~" + formatBytes(estimateSize(d, reports))),
      " · ", t("js.insights.drawer.file"), " ", h("span", { class: "d-ins-mono" }, fileName(d, s.now))),
    busy && d.running ? h("div", { key: "run", class: "d-ins-note", role: "status" }, t("js.insights.drawer.llm_running", d.running)) : null,
    d.error ? h("div", { key: "err", class: "d-ins-alert", role: "alert" }, d.error) : null,
    requestSections(d).length === 0 ? h("div", { key: "nosec", class: "d-ins-note" }, t("js.insights.drawer.no_sections")) : null,
    h("div", { key: "act", class: "d-ins-dact" },
      h("button", { type: "button", class: "d-ins-btn d-ins-cta", "data-act": "generate", disabled: !canGenerate(d) },
        busy ? t("js.insights.drawer.generating") : t("js.insights.drawer.generate")),
      h("button", { type: "button", class: "d-ins-btn d-ins-ghost", "data-act": "drawer-close" }, t("js.insights.drawer.cancel"))),
  );
}

// ---------- viewer ----------

export function viewerPanel(s: ReportsState, t: Translate): VNode[] {
  const id = s.viewer.id;
  if (!id) return [empty("empty", t("js.insights.viewer.empty.title"), t("js.insights.viewer.empty.body"))];
  const report = s.reports?.find((r) => r.id === id);
  if (s.reports && !report) {
    return [empty("missing", t("js.insights.viewer.missing"), t("js.insights.viewer.empty.body"),
      h("button", { type: "button", class: "d-ins-btn d-ins-ghost", "data-act": "tab", "data-v": "gallery" }, t("js.insights.viewer.back")))];
  }
  const v = s.viewer.variant;
  return [
    h("div", { key: "dtools", class: "d-ins-dtools" },
      h("button", { type: "button", class: "d-ins-btn d-ins-ghost", "data-act": "tab", "data-v": "gallery" }, t("js.insights.viewer.back")),
      h("span", { class: "d-ins-lbl" }, t("js.insights.viewer.variant")),
      h("div", { class: "d-ins-seg", role: "group", "aria-label": t("js.insights.viewer.variant") },
        VARIANTS.map((x) => h("button", { key: x, type: "button", class: "d-ins-btn", "aria-pressed": String(x === v), "data-act": "variant", "data-v": x },
          t(x === "shareable" ? "js.insights.report.shareable" : "js.insights.report.full")))),
      h("span", { class: "d-ins-chip" }, v === "shareable" ? t("js.insights.viewer.note.shareable") : t("js.insights.viewer.note.full")),
      h("div", { class: "d-ins-sp" }),
      h("a", { key: "dl-full", class: "d-ins-btn d-ins-ghost", href: reportUrl(id, "download", "full"), download: "" }, t("js.insights.viewer.download_full")),
      h("a", { key: "dl-share", class: "d-ins-btn d-ins-ghost", href: reportUrl(id, "download", "shareable"), download: "" }, t("js.insights.viewer.download_shareable")),
      // A sandboxed frame without allow-modals cannot print; the report
      // prints from its own tab, where its Print button works.
      h("a", { key: "print", class: "d-ins-btn d-ins-ghost d-ins-pri", href: reportUrl(id, "frame"), target: "_blank", rel: "noopener noreferrer", title: t("js.insights.viewer.print_tip") },
        t("js.insights.report.print"))),
    h("iframe", {
      key: "frame:" + id, class: "d-ins-frame", src: reportUrl(id, "frame"), title: report?.title ?? t("js.insights.tab.viewer"),
      sandbox: "allow-scripts", allow: "clipboard-write", referrerpolicy: "no-referrer", "data-variant": v,
    }),
  ];
}
