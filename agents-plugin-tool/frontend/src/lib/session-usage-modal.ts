// Session telemetry modal controller (entry: ../session-usage-modal.ts). The
// data math lives in session-usage-modal-model.ts; this file owns the DOM,
// the fetch, and dialog behavior (focus in/trap/restore, Escape, backdrop).
import { SESSION_USAGE_OPEN_EVENT, type SessionUsageOpenDetail } from "./session-usage-events.ts";
import {
  SESSION_USAGE_RANGES,
  classifyResponse,
  rangeKpis,
  selectRange,
  sparkBins,
  type SessionUsagePayload,
  type SessionUsageRange,
  type SessionUsageState,
  type UsageModelTotals,
  type UsageTotals,
} from "./session-usage-modal-model.ts";

/** A View D harness definition (TM_HARNESSES in usage-token-matrix.js). */
interface HarnessDef {
  id: string;
  badge: string;
  label: string;
  color: string;
}

interface TableState {
  sortKey: string;
  descending: boolean;
  showZero: boolean;
  expanded: Set<string>;
}

interface TableRow {
  def: HarnessDef;
  window: { totals: UsageTotals; models: UsageModelTotals[] };
}

interface TableHandle {
  paint(rows: TableRow[], totals: UsageTotals, footLabel: string): void;
  coverageText(subtotal: UsageTotals): string;
  patchPrice(node: Element, subtotal: UsageTotals, summary: boolean): void;
}

/** The surface of WsUsage.tokenViewD(doc) this modal uses. */
interface TokenViewDKit {
  harnesses: readonly HarnessDef[];
  formatTokens(n: number): string;
  exactTitle(n: number): string;
  percent(value: number | null, digits: number): string;
  priceNote(parent: Element, pricing: unknown): HTMLElement;
  table(spec: { host: Element; checks: Element; breakdown: Element; defs: HarnessDef[]; pricing: unknown; state: TableState; onLayout?: () => void }): TableHandle;
}

type TranslateFn = (key: string, ...args: string[]) => string;

function translate(key: string, ...args: string[]): string {
  const hostT = (globalThis as { wsT?: TranslateFn }).wsT;
  if (typeof hostT === "function") return hostT(key, ...args);
  return key.replace(/\{(\d+)\}/g, (m, i: string) => args[Number(i)] ?? m);
}

function viewDKit(doc: Document): TokenViewDKit | null {
  const usage = (globalThis as { WsUsage?: { tokenViewD?: (doc: Document) => TokenViewDKit } }).WsUsage;
  return typeof usage?.tokenViewD === "function" ? usage.tokenViewD(doc) : null;
}

const SPARK_KEYS: Record<Exclude<SessionUsageRange, "all">, string> = {
  "5h": "js.ssu.spark_5h", "24h": "js.ssu.spark_24h", "7d": "js.ssu.spark_7d",
};

const FOCUSABLE = "button:not([disabled]), input:not([disabled]), [href], [tabindex]:not([tabindex='-1'])";

export interface SessionUsageModalHandle {
  open(replyId: string, trigger?: Element | null): void;
  close(): void;
  isOpen(): boolean;
}

export function mount(doc: Document): SessionUsageModalHandle {
  const win = doc.defaultView ?? window;
  let kit: TokenViewDKit | null = null;
  let ui: ReturnType<typeof build> | null = null;
  let replyId = "";
  let trigger: Element | null = null;
  let seq = 0;
  let isOpen = false;
  let range: SessionUsageRange = "all";
  let payload: SessionUsagePayload | null = null;
  let table: TableHandle | null = null;
  let defs: HarnessDef[] = [];
  const tableState: TableState = { sortKey: "total", descending: true, showZero: true, expanded: new Set() };
  let expandedSeeded = false;

  const el = <K extends keyof HTMLElementTagNameMap>(tag: K, cls: string, text?: string): HTMLElementTagNameMap[K] => {
    const node = doc.createElement(tag);
    if (cls) node.className = cls;
    if (text !== undefined) node.textContent = text;
    return node;
  };
  const rangeLabel = (r: SessionUsageRange): string => (r === "all" ? translate("js.ssu.range_all") : r.toUpperCase());
  const lang = (): string => doc.documentElement.lang || "en";

  function build() {
    const back = el("div", "ssu-back");
    back.setAttribute("data-state", "loading");
    back.setAttribute("inert", "");
    const pop = back.appendChild(el("section", "usage-pop ssu-pop"));
    pop.setAttribute("role", "dialog");
    pop.setAttribute("aria-modal", "true");
    pop.setAttribute("aria-labelledby", "ssu-title");
    pop.tabIndex = -1;
    const head = pop.appendChild(el("header", "ssu-head"));
    const title = head.appendChild(el("h2", "ssu-title", translate("js.ssu.title")));
    title.id = "ssu-title";
    const scope = head.appendChild(el("span", "up-tv-pill cur ssu-scope"));
    const sync = head.appendChild(el("span", "ssu-sync"));
    sync.appendChild(el("i", ""));
    const syncText = sync.appendChild(el("span", ""));
    head.appendChild(el("span", "ssu-spacer"));
    const ranges = head.appendChild(el("div", "up-tv-controls ssu-ranges"));
    ranges.setAttribute("role", "group");
    ranges.setAttribute("aria-label", translate("js.ssu.range_group"));
    const rangeButtons = new Map<SessionUsageRange, HTMLButtonElement>();
    for (const r of SESSION_USAGE_RANGES) {
      const button = ranges.appendChild(el("button", "up-tv-control", rangeLabel(r)));
      button.type = "button";
      button.setAttribute("data-range", r);
      button.addEventListener("click", () => {
        if (range === r) return;
        range = r;
        paintRange();
      });
      rangeButtons.set(r, button);
    }
    const refresh = head.appendChild(el("button", "ssu-ibtn ssu-refresh", "↻"));
    refresh.type = "button";
    refresh.setAttribute("aria-label", translate("js.ssu.refresh"));
    refresh.title = translate("js.ssu.refresh");
    refresh.addEventListener("click", () => load());
    const close = head.appendChild(el("button", "ssu-ibtn ssu-close", "✕"));
    close.type = "button";
    close.setAttribute("aria-label", translate("js.ssu.close"));
    close.title = translate("js.ssu.close");
    close.addEventListener("click", () => hide());

    const body = pop.appendChild(el("div", "ssu-body"));
    const status = body.appendChild(el("p", "ssu-status"));
    status.setAttribute("role", "status");
    const content = body.appendChild(el("div", "ssu-content"));
    const ribbon = content.appendChild(el("section", "up-tv-d-ribbon ssu-ribbon"));
    const kpiGrid = ribbon.appendChild(el("div", "ssu-kpis"));
    const kpis = Array.from({ length: 7 }, (_, i) => {
      const kpi = kpiGrid.appendChild(el("div", i === 6 ? "ssu-kpi ssu-kpi-usd" : "ssu-kpi"));
      const label = kpi.appendChild(el("span", ""));
      const value = kpi.appendChild(el("b", ""));
      return { kpi, label, value };
    });
    const usd = kpis[6]!;
    usd.label.textContent = translate("js.usage.tm_d_combined") + " ($)";
    const price = usd.value.appendChild(el("span", "d-price-value"));
    const coverage = usd.value.appendChild(el("small", ""));
    const spark = ribbon.appendChild(el("div", "up-tv-d-spark ssu-spark"));
    const sparkLabel = spark.appendChild(el("span", ""));
    const bars = spark.appendChild(el("div", "up-tv-d-bars"));
    const breakdown = content.appendChild(el("div", "d-price-breakdown"));
    const notebar = content.appendChild(el("div", "ssu-notebar"));
    const noteHost = notebar.appendChild(el("div", "ssu-note-host"));
    const checks = notebar.appendChild(el("div", "ssu-checks"));
    const tableHost = content.appendChild(el("div", "ssu-table-host"));

    back.addEventListener("click", (e) => { if (e.target === back) hide(); });
    back.addEventListener("keydown", (e) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        hide();
      } else if (e.key === "Tab") {
        trapTab(e);
      }
    });
    doc.body.appendChild(back);
    return { back, pop, scope, sync, syncText, rangeButtons, close, status, content, kpis, price, coverage, sparkLabel, bars, breakdown, noteHost, checks, tableHost };
  }

  function focusables(): HTMLElement[] {
    if (!ui) return [];
    return Array.from(ui.pop.querySelectorAll<HTMLElement>(FOCUSABLE)).filter((n) => n.getClientRects().length > 0);
  }

  function trapTab(e: KeyboardEvent): void {
    const list = focusables();
    const first = list[0], last = list[list.length - 1];
    if (!first || !last) { e.preventDefault(); ui?.pop.focus(); return; }
    const active = doc.activeElement;
    if (e.shiftKey && (active === first || active === ui?.pop)) { e.preventDefault(); last.focus(); }
    else if (!e.shiftKey && active === last) { e.preventDefault(); first.focus(); }
  }

  // Focus that escapes the dialog (a click-through, a programmatic focus in
  // the page) is pulled back while it is open.
  doc.addEventListener("focusin", (e) => {
    if (!isOpen || !ui) return;
    const t = e.target;
    if (t instanceof win.Node && !ui.back.contains(t)) ui.close.focus({ preventScroll: true });
  });

  doc.addEventListener(SESSION_USAGE_OPEN_EVENT, (e) => {
    const detail = (e as CustomEvent<SessionUsageOpenDetail>).detail;
    if (!detail || !detail.replyId) return;
    open(detail.replyId, doc.activeElement);
  });

  doc.addEventListener("ws-session-reset", () => {
    hide();
    payload = null;
    replyId = "";
  });

  function open(id: string, from?: Element | null): void {
    kit ??= viewDKit(doc);
    ui ??= build();
    if (!isOpen) trigger = from && from !== doc.body && !ui.back.contains(from) ? from : null;
    if (id !== replyId) {
      replyId = id;
      payload = null;
    }
    isOpen = true;
    ui.back.classList.add("open");
    ui.back.removeAttribute("inert");
    ui.close.focus({ preventScroll: true });
    load();
  }

  function hide(): void {
    if (!isOpen || !ui) return;
    isOpen = false;
    seq++;
    ui.back.classList.remove("open");
    ui.back.setAttribute("inert", "");
    const target = trigger && trigger.isConnected ? trigger : doc.querySelector("#r-ctx .sb-ctx");
    trigger = null;
    if (target instanceof win.HTMLElement) target.focus({ preventScroll: true });
  }

  async function load(): Promise<void> {
    if (!ui) return;
    const mine = ++seq;
    // A refresh of the same session keeps its numbers up while loading.
    setState(payload ? { kind: "data", payload } : { kind: "loading" }, true);
    let state: SessionUsageState;
    try {
      const response = await win.fetch("/s/" + encodeURIComponent(replyId) + "/usage", {
        credentials: "same-origin", cache: "no-store", headers: { Accept: "application/json" },
      });
      let body: unknown = null;
      try { body = await response.json(); } catch { body = null; }
      state = classifyResponse(response.status, body);
    } catch {
      state = classifyResponse(null, null);
    }
    // A slower reply for an earlier open, another session, or a closed dialog is dropped.
    if (mine !== seq) return;
    setState(state, false);
  }

  function setState(state: SessionUsageState, loading: boolean): void {
    if (!ui) return;
    ui.back.setAttribute("data-state", loading ? "loading" : state.kind);
    ui.sync.hidden = !(loading || state.kind === "data" || state.kind === "empty");
    ui.syncText.textContent = translate(loading ? "js.ssu.loading" : "js.ssu.synced");
    ui.sync.classList.toggle("is-busy", loading);
    if (state.kind === "loading" || state.kind === "unavailable" || state.kind === "error") {
      payload = null;
      ui.scope.hidden = true;
      ui.content.hidden = true;
      ui.status.hidden = false;
      ui.status.textContent = translate(state.kind === "loading" ? "js.ssu.loading" : state.kind === "unavailable" ? "js.ssu.unavailable" : "js.ssu.error");
      return;
    }
    const fresh = payload !== state.payload;
    payload = state.payload;
    const n = Number(payload.descendantCount) || 0;
    ui.scope.hidden = false;
    ui.scope.textContent = n > 0 ? translate("js.ssu.scope", String(n)) : translate("js.ssu.scope_solo");
    if (state.kind === "empty") {
      ui.content.hidden = true;
      ui.status.hidden = false;
      ui.status.textContent = translate("js.ssu.empty");
      return;
    }
    ui.status.hidden = true;
    ui.content.hidden = false;
    if (!kit) {
      ui.content.hidden = true;
      ui.status.hidden = false;
      ui.status.textContent = translate("js.ssu.error");
      return;
    }
    if (fresh || !table) rebuildTable(kit, payload);
    paintRange();
  }

  function rebuildTable(k: TokenViewDKit, p: SessionUsagePayload): void {
    if (!ui) return;
    const known = k.harnesses.map((d) => d.id);
    defs = selectRange(p, "all", known).rows.map((row) => k.harnesses.find((d) => d.id === row.id) ?? {
      id: row.id, badge: row.id.slice(0, 2).replace(/^./, (c) => c.toUpperCase()), label: row.id, color: "var(--m4)",
    });
    if (!expandedSeeded) {
      defs.forEach((d) => tableState.expanded.add(d.id));
      expandedSeeded = true;
    }
    ui.breakdown.textContent = "";
    ui.noteHost.textContent = "";
    ui.checks.textContent = "";
    ui.tableHost.textContent = "";
    const note = k.priceNote(ui.noteHost, p.treeMatrix.pricing);
    note.insertBefore(el("span", "ssu-note-scope"), note.firstChild);
    table = k.table({ host: ui.tableHost, checks: ui.checks, breakdown: ui.breakdown,
      defs, pricing: p.treeMatrix.pricing, state: tableState });
  }

  function paintRange(): void {
    if (!ui || !kit || !table || !payload) return;
    const k = kit;
    ui.rangeButtons.forEach((button, r) => button.setAttribute("aria-pressed", String(r === range)));
    const view = selectRange(payload, range, k.harnesses.map((d) => d.id));
    const kpi = rangeKpis(view);
    const label = rangeLabel(range);
    const items: Array<[string, string, number | null]> = [
      [translate("js.ssu.kpi_total", label), k.formatTokens(kpi.total), kpi.total],
      [translate("js.usage.tm_col_input"), k.formatTokens(kpi.input), kpi.input],
      [translate("js.usage.tm_col_output"), k.formatTokens(kpi.output), kpi.output],
      [translate("js.ssu.kpi_cache_hit"), k.percent(kpi.cacheHit, 1), null],
      [translate("js.ssu.kpi_turns"), k.exactTitle(kpi.turns), null],
      [translate("js.ssu.kpi_active"), kpi.active + " / " + kpi.roster, null],
    ];
    items.forEach(([name, value, exact], i) => {
      const slot = ui!.kpis[i]!;
      slot.label.textContent = name;
      slot.value.textContent = value;
      slot.value.title = exact === null ? "" : k.exactTitle(exact);
    });
    table.patchPrice(ui.price, view.totals, true);
    ui.coverage.textContent = translate("js.ssu.kpi_cover", table.coverageText(view.totals));
    ui.kpis[6]!.kpi.title = ui.price.title;

    const bins = sparkBins(payload.treeMatrix, range);
    const max = Math.max(1, ...bins.values);
    const fmt = new Intl.DateTimeFormat(lang(), bins.unit === "day"
      ? { month: "short", day: "numeric" } : { month: "short", day: "numeric", hour: "numeric" });
    ui.bars.textContent = "";
    bins.values.forEach((value, i) => {
      const bar = ui!.bars.appendChild(el("i", "up-tv-d-bar" + (i === bins.values.length - 1 ? " is-today" : "")));
      bar.style.height = Math.max(2, (value / max) * 24).toFixed(1) + "px";
      bar.setAttribute("role", "img");
      bar.setAttribute("aria-label", fmt.format(new Date(bins.starts[i] ?? 0)) + " · " + k.exactTitle(value));
      bar.title = bar.getAttribute("aria-label") ?? "";
    });
    ui.sparkLabel.textContent = range === "all"
      ? (bins.unit === "day" ? translate("js.ssu.spark_all_days", String(Math.ceil(bins.spanHours / 24))) : translate("js.ssu.spark_all_hours", String(bins.spanHours)))
      : translate(SPARK_KEYS[range]);

    const n = Number(payload.descendantCount) || 0;
    const scope = ui.noteHost.querySelector(".ssu-note-scope");
    if (scope) {
      scope.textContent = range === "all"
        ? (n > 0 ? translate("js.ssu.note_all", String(n)) : translate("js.ssu.note_all_solo"))
        : (n > 0 ? translate("js.ssu.note_rolling", label, String(n)) : translate("js.ssu.note_rolling_solo", label));
    }
    table.paint(view.rows.map((row, i) => ({ def: defs[i] ?? { id: row.id, badge: "", label: row.id, color: "var(--m4)" }, window: row.window })),
      view.totals, translate("js.ssu.kpi_total", label));
  }

  return { open, close: hide, isOpen: () => isOpen };
}
