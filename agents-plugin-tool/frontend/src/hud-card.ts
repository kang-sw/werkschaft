// Agent Tree HUD hover card: the two-zone agent card (identity chips over a
// labelled runtime well, then the context meter and a tonal footer). The
// classic HUD reconcile owns the tooltip element, hover state and placement;
// this module only builds the card body for one agent row.

import { usageLine, usageLineElement } from "./lib/agent-usage-line.ts";
import type { AgentUsage, UsageLine } from "./lib/agent-usage-line.ts";

/** The agent row datum as the classic HUD keeps it (entry.data). */
export interface CardNode {
  label: string;
  harness?: string;
  state: string;
  holdingShell?: boolean;
  model?: string;
  effort?: string;
  tierRank?: string;
  tierSource?: string;
  playbook?: string;
  role?: string;
  authority?: string;
  elapsedMs?: number;
  activeSince?: number;
  lastTurnStartedAtMs?: number;
  overflow?: number;
  task?: string;
  done?: number;
  failed?: number;
  outputTps?: number;
  contextTokens?: number;
  contextWindow?: number;
  contextSoft?: number;
  contextLevel?: string;
  contextText?: string;
  compacting?: boolean;
  compactions?: number;
  compactOrigin?: string;
  chain?: string[];
  branch?: string;
  dir?: string;
  linked?: boolean;
  replyId?: string;
  native?: boolean;
  /** Cumulative session usage; set only for non-native agents with a warm cache. */
  usage?: AgentUsage;
}

/** Variadic translator, the dashboard's wsT. */
export type Translate = (key: string, ...args: (string | number)[]) => string;

export interface CardDeps {
  t: Translate;
  /** The lead's label, the first lineage crumb. */
  lead: string;
  /** The classic state pill text. */
  state(state: string, holdingShell: boolean): string;
  /** The dashboard's live-time formatter for a <time data-ms data-f>. */
  fmtTime?: ((el: Element, now: number) => void) | null;
  /** The dashboard's duration formatter ("3m 24s"). */
  dur?: ((ms: number) => string) | null;
  /** A native row's lifecycle line (start, end or unknown end). */
  life?: ((d: CardNode) => Node) | null;
  now?: () => number;
}

export type AuthIcon = "eye" | "pencil" | "shield";

export interface CardChips {
  playbook: string;
  role: string;
  authority: string;
  authLabel: string;
  authIcon: AuthIcon;
}

export interface CardContext {
  unknown: boolean;
  level: string;
  pct: number;
  raw: number;
  soft: number;
  text: string;
}

export interface CardModel {
  harness: string;
  title: string;
  state: string;
  stateText: string;
  native: boolean;
  chips: CardChips | null;
  model: string;
  effort: string;
  tier: string;
  task: string;
  activeSince: number;
  elapsedMs: number;
  lastTurnStartedAtMs: number;
  overflow: string;
  done: number;
  failed: number;
  tps: number;
  context: CardContext | null;
  /** The one-line usage summary; null for native rows, which have no telemetry source. */
  usage: UsageLine | null;
  compacting: string;
  compaction: string;
  parents: string[];
  open: string;
  worktree: { name: string; branch: string } | null;
}

const WAKE_SLOT = "\0";

const AUTH_KEY: Readonly<Record<string, string>> = {
  "read-only": "js.hud.auth.readonly",
  "workdir-write": "js.hud.auth.write",
  full: "js.hud.auth.full",
};
const AUTH_ICON: Readonly<Record<string, AuthIcon>> = {
  "read-only": "eye",
  "workdir-write": "pencil",
  full: "shield",
};

const ICONS = {
  book: '<path d="M4 4.5A1.5 1.5 0 0 1 5.5 3H12v10H5.5A1.5 1.5 0 0 0 4 14.5z"/><path d="M4 4.5v10"/>',
  pencil: '<path d="M3 13l.6-3L10.5 3.1a1.4 1.4 0 0 1 2 2L5.6 12z"/>',
  eye: '<path d="M1.5 8S4 3.5 8 3.5 14.5 8 14.5 8 12 12.5 8 12.5 1.5 8 1.5 8z"/><circle cx="8" cy="8" r="2"/>',
  shield: '<path d="M8 1.8l5 1.8v4c0 3-2.2 5.2-5 6.4-2.8-1.2-5-3.4-5-6.4v-4z"/>',
  clock: '<circle cx="8" cy="8" r="6"/><path d="M8 4.5V8l2.2 1.4"/>',
  branch: '<circle cx="4.5" cy="3.5" r="1.5"/><circle cx="4.5" cy="12.5" r="1.5"/><circle cx="11.5" cy="6" r="1.5"/><path d="M4.5 5v6M11.5 7.5c0 2.5-3 2.5-7 3.5"/>',
  arrow: '<path d="M5 11l6-6M6 5h5v5"/>',
} as const;
type IconName = keyof typeof ICONS;

/** Identity chips, or null when the row carries none of them. */
export function chipsModel(d: CardNode, t: Translate): CardChips | null {
  const playbook = d.playbook || "", role = d.role || "", authority = d.authority || "";
  if (!playbook && !role && !authority) return null;
  const key = AUTH_KEY[authority];
  return {
    playbook,
    role,
    authority,
    authLabel: authority ? (key ? t(key) : authority) : "",
    authIcon: AUTH_ICON[authority] || "shield",
  };
}

/** The tier cell: the configured tier source, else the rank, else "?". */
export function tierText(d: CardNode): string {
  if (d.tierSource) return d.tierSource;
  if (d.tierRank && d.tierRank !== "unknown") return d.tierRank;
  return "?";
}

/** The context meter, or null when the token count is unknown. */
export function contextModel(d: CardNode): CardContext | null {
  const tokens = d.contextTokens || 0, win = d.contextWindow || 0;
  if (!(tokens > 0)) return null;
  if (!(win > 0)) return { unknown: true, level: "", pct: 0, raw: 0, soft: 0, text: d.contextText || "" };
  const raw = tokens / win * 100;
  const soft = d.contextSoft && d.contextSoft > 0 && d.contextSoft < win ? d.contextSoft / win * 100 : 0;
  return { unknown: false, level: d.contextLevel || "", pct: Math.round(raw), raw, soft, text: d.contextText || "" };
}

/** The compaction count and the latest origin, or "" without any compaction. */
export function compactionText(d: CardNode, t: Translate): string {
  if (!(d.compactions && d.compactions > 0)) return "";
  const origin = d.compactOrigin === "auto" ? t("js.hud.compactorigin.auto")
    : d.compactOrigin === "manual" ? t("js.hud.compactorigin.manual")
    : d.compactOrigin === "native" ? t("js.hud.compactorigin.native") : "";
  const text = t("js.hud.compactions", d.compactions);
  return origin ? text + " · " + origin : text;
}

/** Every visible fact of the card, without DOM. */
export function cardModel(d: CardNode, deps: CardDeps): CardModel {
  const t = deps.t;
  const name = d.dir || d.branch || "";
  return {
    harness: d.harness || "",
    title: d.label || "",
    state: d.compacting ? "compacting" : d.state || "idle",
    stateText: d.compacting ? t("js.hud.compacting") : deps.state(d.state, !!d.holdingShell),
    native: !!d.native,
    chips: chipsModel(d, t),
    model: d.model || "",
    effort: d.effort || "",
    tier: tierText(d),
    task: d.task || "",
    activeSince: d.activeSince && d.activeSince > 0 ? d.activeSince : 0,
    elapsedMs: d.elapsedMs || 0,
    lastTurnStartedAtMs: !d.native && d.lastTurnStartedAtMs && d.lastTurnStartedAtMs > 0 ? d.lastTurnStartedAtMs : 0,
    overflow: d.overflow && d.overflow > 0 ? t("js.hud.deeper", d.overflow) : "",
    done: d.done || 0,
    failed: d.failed || 0,
    tps: d.outputTps && d.outputTps > 0 ? Math.round(d.outputTps) : 0,
    context: contextModel(d),
    usage: d.native ? null : usageLine(d.usage, t),
    compacting: d.compacting ? t("js.hud.compacting") : "",
    compaction: compactionText(d, t),
    parents: [deps.lead].concat(d.chain || []).filter(Boolean),
    open: d.linked && d.replyId ? t("js.hud.card.open") : t("js.hud.hint.details"),
    worktree: name ? { name, branch: d.dir && d.branch ? d.branch : "" } : null,
  };
}

/** Fills the shared HUD tooltip with one agent's card; the caller shows and positions it. */
export function fill(doc: Document, tt: HTMLElement, d: CardNode, deps: CardDeps): void {
  const m = cardModel(d, deps);
  const el = (tag: string, cls: string, text?: string) => {
    const e = doc.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined) e.textContent = text;
    return e;
  };
  const icon = (host: Element, name: IconName) => {
    host.insertAdjacentHTML("beforeend", '<svg class="v-i" viewBox="0 0 16 16" aria-hidden="true">' + ICONS[name] + "</svg>");
  };
  tt.textContent = "";
  tt.setAttribute("data-card", "agent");

  const head = el("div", "v-head"), hb = el("span", "hb");
  if (m.harness) hb.setAttribute("data-h", m.harness);
  const title = el("span", "v-title", m.title);
  title.title = m.title;
  head.append(hb, title);
  if (m.native) head.appendChild(el("span", "tt-native", deps.t("js.hud.native")));
  const pill = el("span", "v-state", m.stateText);
  pill.setAttribute("data-state", m.state);
  head.appendChild(pill);
  tt.appendChild(head);
  if (m.native && deps.life) tt.appendChild(deps.life(d));

  const now = deps.now ? deps.now() : Date.now();
  if (m.chips || m.lastTurnStartedAtMs > 0) {
    const ident = el("div", "v-ident");
    if (m.chips) {
      const c = m.chips;
      if (c.playbook) {
        const pb = el("span", "v-chip pb");
        pb.title = c.playbook;
        icon(pb, "book");
        pb.appendChild(el("span", "", c.playbook));
        ident.appendChild(pb);
      }
      if (c.role) {
        const role = el("span", "v-chip role", c.role);
        role.setAttribute("data-role", c.role);
        ident.appendChild(role);
      }
      if (c.authority) {
        const auth = el("span", "v-chip auth");
        auth.setAttribute("data-auth", c.authority);
        auth.title = c.authority;
        icon(auth, c.authIcon);
        auth.appendChild(el("span", "", c.authLabel));
        ident.appendChild(auth);
      }
    }
    if (m.lastTurnStartedAtMs > 0) {
      const wake = el("span", "v-wakeup");
      const tm = el("time", "");
      tm.setAttribute("data-ms", String(m.lastTurnStartedAtMs));
      tm.setAttribute("data-f", "relago");
      if (deps.fmtTime) deps.fmtTime(tm, now);
      const parts = deps.t("js.hud.card.wakeup", WAKE_SLOT).split(WAKE_SLOT);
      if (parts[0]) wake.appendChild(doc.createTextNode(parts[0]));
      wake.appendChild(tm);
      if (parts[1]) wake.appendChild(doc.createTextNode(parts[1]));
      if (tm.title) wake.title = tm.title;
      ident.appendChild(wake);
    }
    tt.appendChild(ident);
  }

  const run = el("div", "v-run"), grid = el("div", "v-run-grid");
  const cell = (label: string, value: string, mono: boolean) => {
    const wrap = el("div", "");
    const v = el("span", "v-val" + (mono ? " mono" : "") + (value ? "" : " none"), value || "–");
    if (value) v.title = value;
    wrap.append(el("span", "v-lbl", label), v);
    return wrap;
  };
  grid.append(
    cell(deps.t("js.hud.card.model"), m.model, true),
    cell(deps.t("js.hud.card.effort"), m.effort, false),
    cell(deps.t("js.hud.card.tier"), m.tier, true),
  );
  const foot = el("div", "v-run-foot");
  if (m.task) {
    const task = el("span", "v-task", m.task);
    task.title = m.task;
    foot.appendChild(task);
  }
  const stats = el("span", "v-stats"), clock = el("span", "t");
  icon(clock, "clock");
  if (m.activeSince > 0) {
    const tm = el("time", "");
    tm.setAttribute("data-ms", String(m.activeSince));
    tm.setAttribute("data-f", "since");
    if (deps.fmtTime) deps.fmtTime(tm, now);
    else tm.textContent = deps.dur ? deps.dur(now - m.activeSince) : "";
    clock.appendChild(tm);
  } else {
    clock.appendChild(doc.createTextNode(deps.dur ? deps.dur(m.elapsedMs) : String(m.elapsedMs) + "ms"));
  }
  stats.appendChild(clock);
  if (m.overflow) stats.appendChild(el("span", "deep", m.overflow));
  if (m.done > 0) stats.appendChild(el("span", "ok", "✓ " + m.done));
  if (m.failed > 0) stats.appendChild(el("span", "fail", "✗ " + m.failed));
  if (m.tps > 0) stats.appendChild(el("span", "tps", m.tps + " t/s"));
  foot.appendChild(stats);
  run.append(grid, foot);
  tt.appendChild(run);

  let cmp: HTMLElement | null = null;
  if (m.compacting || m.compaction) {
    cmp = el("div", "v-cmp tt-cmp");
    if (m.compacting) cmp.appendChild(el("span", "d-now", m.compacting));
    if (m.compaction) cmp.appendChild(el("span", "cnt", m.compaction));
  }
  const cx = m.context;
  if (cx) {
    const row = el("div", "v-ctx");
    if (cx.unknown) {
      row.classList.add("d-unknown");
      row.appendChild(el("span", "tok", deps.t("js.hud.context", cx.text)));
    } else {
      if (cx.level) row.classList.add(cx.level);
      const bar = el("span", "bar");
      bar.setAttribute("role", "progressbar");
      bar.setAttribute("aria-valuemin", "0");
      bar.setAttribute("aria-valuemax", "100");
      bar.setAttribute("aria-valuenow", String(Math.min(100, Math.max(0, cx.pct))));
      const fillBar = el("span", "fill");
      fillBar.style.width = Math.min(100, Math.max(0, cx.raw)).toFixed(1) + "%";
      bar.appendChild(fillBar);
      if (cx.soft > 0) {
        const soft = el("span", "m-soft");
        soft.style.left = cx.soft.toFixed(1) + "%";
        bar.appendChild(soft);
      }
      row.append(el("span", "pct", cx.pct + "%"), bar, el("span", "tok", cx.text));
    }
    if (cmp) {
      cmp.classList.add("inline");
      row.appendChild(cmp);
    }
    tt.appendChild(row);
  } else if (cmp) {
    tt.appendChild(cmp);
  }
  if (m.usage) tt.appendChild(usageLineElement(doc, "v-usage", d.usage, deps.t));

  const band = el("div", "v-foot"), r1 = el("div", "v-foot-row");
  if (m.parents.length) {
    const par = el("span", "v-par");
    par.title = m.parents.join(" › ");
    par.appendChild(el("span", "v-lbl", deps.t("js.hud.card.parent")));
    m.parents.forEach((n, i) => {
      if (i) par.appendChild(el("span", "v-sep","›"));
      par.appendChild(el(i === m.parents.length - 1 ? "b" : "span", "", n));
    });
    r1.appendChild(par);
  }
  const open = el("span", "v-open", m.open);
  icon(open, "arrow");
  r1.appendChild(open);
  band.appendChild(r1);
  if (m.worktree) {
    const r2 = el("div", "v-foot-row"), wt = el("span", "v-wt");
    wt.title = m.worktree.name + (m.worktree.branch ? " · " + m.worktree.branch : "");
    icon(wt, "branch");
    wt.appendChild(el("span", "nm", m.worktree.name));
    if (m.worktree.branch) wt.appendChild(el("span", "br", "· " + m.worktree.branch));
    r2.appendChild(wt);
    band.appendChild(r2);
  }
  tt.appendChild(band);
}
