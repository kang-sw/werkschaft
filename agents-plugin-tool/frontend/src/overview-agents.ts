import { parseAgentUsage, usageLineElement } from "./lib/agent-usage-line.ts";
import { holdConfirm, type HoldController } from "./lib/hold-confirm.ts";
import { layoutSchedulerFor, type LayoutScheduler } from "./lib/layout-scheduler.ts";
import type { AgentUsage } from "./lib/agent-usage-line.ts";
export interface OverviewAgentsResponse {
  owner: string;
  canControl: boolean;
  topics: Record<string, OverviewTopicAgents>;
}
export interface OverviewTopicAgents { active: OverviewAgentItem[]; ended: OverviewAgentItem[] }
export interface OverviewAgentChild {
  replyId: string; label: string; role?: string; status: string; phase?: string;
  tool?: string; startedAtMs?: number; href: string;
}
export interface OverviewAgentGit {
  repo?: string; branch?: string; worktree?: string; dirty?: number; ahead?: number; behind?: number;
}
export interface OverviewAgentTurn {
  status?: string; outcome?: string; summary?: string; error?: string; finished_at?: string;
}
export interface OverviewAgentItem extends OverviewAgentChild {
  harness?: string; model?: string; effort?: string; tier?: string; activity?: string; activityKind?: string;
  turnStartedAtMs?: number; endedAtMs?: number; lastActiveAtMs?: number; activeMs?: number; activityStartedAtMs?: number;
  contextPct?: number; contextUsed?: number; contextMax?: number; compactions?: number;
  lastCompactOrigin?: string; cwd?: string; git?: OverviewAgentGit; rssBytes?: number;
  unreadMail?: number; pendingReports?: number; bgJobs?: number; lastTurn?: OverviewAgentTurn;
  children?: OverviewAgentChild[];
  /** Cumulative session usage; absent until the session-usage cache is warm. */
  usage?: AgentUsage;
}
type Tone = "running" | "tool" | "permission" | "compacting" | "holding" | "idle" | "done" | "closed" | "handed_off" | "failed";
export interface AgentStatus { tone: Tone; labelKey: string; active: boolean; spinning: boolean }

const english: Record<string, string> = {
  "js.hud.state.thinking": "Thinking", "js.hud.state.tool": "Running tool",
  "js.hud.state.holding": "Waiting", "js.hud.state.permission": "Permission",
  "js.hud.state.idle": "Idle", "js.hud.state.failed": "Failed",
  "js.hud.compactions": "{0} compactions",
  "js.hud.compactorigin.auto": "Auto", "js.hud.compactorigin.manual": "Manual",
  "js.hud.compactorigin.native": "Native",
  "js.interrupt": "Interrupt", "js.interrupt.busy": "Interrupting…",
  "js.interrupt.hold.reject": "Hold 0.5s to interrupt",
  "js.interrupt.ok": "Interrupted", "js.interrupt.fail": "Interrupt failed",
  "js.subagent.close": "Delete subagent",
  "js.overview.agents.state.working": "Working",
  "js.overview.agents.state.replying": "Replying",
  "js.overview.agents.state.compacting": "Compacting",
  "js.overview.agents.state.done": "Done", "js.overview.agents.state.closed": "Closed",
  "js.overview.agents.state.handed_off": "Handed off",
  "js.overview.agents.gutter_aria": "Related agents for {0}",
  "js.overview.agents.children_aria": "Active subagents",
  "js.overview.agents.ended_aria": "Ended related agents",
  "js.overview.agents.inspector_aria": "Agent details",
  "js.overview.agents.overflow_aria": "Ended agents for {0}",
  "js.overview.agents.ended": "{0} ended",
  "js.overview.agents.ended_failed": "{0} ended · {1} failed",
  "js.overview.agents.ended_more": "+{0}",
  "js.overview.agents.ended_more_aria": "Show all {0} ended agents",
  "js.overview.agents.inline_active": "{0} active",
  "js.overview.agents.ctx": "Context {0}%",
  "js.agentusage.cache": "Cache {0}%",
  "js.agentusage.cache_none": "Cache —",
  "js.agentusage.none": "No usage recorded yet",
  "js.agentusage.partial": "estimate covers only priced tokens",
  "js.agentusage.title": "In {0} · out {1} · cache read {2} · cache write {3}",
  "js.overview.agents.compact_short": "{0}×",
  "js.overview.agents.bg_jobs": "{0} bg",
  "js.overview.agents.mail": "{0} mail",
  "js.overview.agents.reports": "{0} reports",
  "js.overview.agents.dirty": "{0} dirty",
  "js.overview.agents.pop.back": "Back", "js.overview.agents.pop.close": "Close",
  "js.overview.agents.pop.open_session": "Open session",
  "js.overview.agents.pop.jump_topic": "Jump to topic",
  "js.overview.agents.pop.ended_list_title": "Ended agents ({0})",
  "js.overview.agents.pop.section_activity": "Activity",
  "js.overview.agents.pop.section_context": "Context",
  "js.overview.agents.pop.section_repo": "Workspace",
  "js.overview.agents.pop.section_children": "Active children ({0})",
  "js.overview.agents.pop.section_turn": "Latest turn",
  "js.overview.agents.pop.metric_elapsed": "Elapsed",
  "js.overview.agents.pop.metric_memory": "Memory",
  "js.overview.agents.pop.metric_compactions": "Compactions",
  "js.overview.agents.pop.metric_queue": "Queue",
  "js.overview.agents.pop.metric_tier": "Tier",
  "js.overview.agents.pop.metric_role": "Role",
  "js.overview.agents.pop.no_activity": "No recent activity",
};
interface Translator {
  wsT?: (key: string, ...args: unknown[]) => string;
  wsTn?: (key: string, n: number, ...args: unknown[]) => string;
}
function interpolate(key: string, args: unknown[]): string {
  return (english[key] || key).replace(/\{(\d+)\}/g, (_, i: string) => String(args[Number(i)] ?? ""));
}
function t(key: string, ...args: unknown[]): string {
  const tr = typeof window === "undefined" ? undefined : (window as unknown as Translator).wsT;
  const value = tr?.(key, ...args);
  return value && value !== key ? value : interpolate(key, args);
}
function wsTn(key: string, n: number, ...args: unknown[]): string {
  const tr = typeof window === "undefined" ? undefined : (window as unknown as Translator).wsTn;
  const value = tr?.(key, n, ...args);
  if (value && value !== key) return value;
  const fallback = interpolate(key, [n, ...args]);
  return key === "js.overview.agents.reports" && n === 1 ? fallback.replace(" reports", " report") : fallback;
}
export function normalizeAgentStatus(item: Pick<OverviewAgentItem, "status" | "phase">): AgentStatus {
  const ended: Record<string, string> = {
    done: "js.overview.agents.state.done", closed: "js.overview.agents.state.closed",
    handed_off: "js.overview.agents.state.handed_off", failed: "js.hud.state.failed",
  };
  if (ended[item.status]) return { tone: item.status as Tone, labelKey: ended[item.status]!, active: false, spinning: false };
  const phase = item.phase || item.status;
  const keys: Record<string, string> = {
    thinking: "js.hud.state.thinking", replying: "js.overview.agents.state.replying",
    running: "js.overview.agents.state.working", tool: "js.hud.state.tool",
    permission: "js.hud.state.permission", compacting: "js.overview.agents.state.compacting",
    holding: "js.hud.state.holding", idle: "js.hud.state.idle",
  };
  const tone: Tone = phase === "thinking" || phase === "replying" || phase === "running" ? "running"
    : ["tool", "permission", "compacting", "holding", "idle"].includes(phase) ? phase as Tone : "idle";
  return { tone, labelKey: keys[phase] || "js.hud.state.idle", active: true,
    spinning: tone === "running" || tone === "tool" || tone === "compacting" };
}
export function formatElapsed(ms?: number): string {
  if (!ms || !Number.isFinite(ms) || ms <= 0) return "";
  const sec = Math.floor(ms / 1000), min = Math.floor(sec / 60), hours = Math.floor(min / 60);
  if (hours >= 24) return Math.floor(hours / 24) + "d " + String(hours % 24).padStart(2, "0") + "h";
  if (hours) return hours + "h " + String(min % 60).padStart(2, "0") + "m";
  return min ? min + "m " + String(sec % 60).padStart(2, "0") + "s" : sec + "s";
}
export function computeAgentElapsedMs(item: OverviewAgentItem, nowMs: number): number {
  const status = normalizeAgentStatus(item);
  if (!status.active) {
    return Math.max(0, item.activeMs || (item.endedAtMs && item.startedAtMs ? item.endedAtMs - item.startedAtMs : 0));
  }
  const activeMs = Math.max(0, item.activeMs || 0);
  if (item.activityStartedAtMs && item.activityStartedAtMs > 0) {
    return Math.max(0, activeMs + Math.max(0, nowMs - item.activityStartedAtMs));
  }
  // Hosted holding/idle rows without an open union segment stay frozen, even at zero.
  if (item.status === "holding" || item.status === "idle" ||
      status.tone === "holding" || status.tone === "idle" || status.tone === "compacting") {
    return activeMs;
  }
  // Native and legacy rows keep their own-turn or start fallback.
  if (item.turnStartedAtMs && item.turnStartedAtMs > 0) {
    return Math.max(0, activeMs + Math.max(0, nowMs - item.turnStartedAtMs));
  }
  const start = item.startedAtMs;
  return Math.max(0, start ? nowMs - start : activeMs);
}
export function formatBytes(bytes?: number): string {
  if (!bytes || !Number.isFinite(bytes) || bytes <= 0) return "";
  if (bytes < 1024) return Math.round(bytes) + " B";
  const unit = Math.min(3, Math.floor(Math.log(bytes) / Math.log(1024)));
  const n = bytes / 1024 ** unit;
  return (unit >= 3 ? n.toFixed(1) : String(Math.round(n))) + " " + ["B", "KB", "MB", "GB"][unit];
}
export function contextRingMetrics(pct: number) {
  const clamped = Number.isFinite(pct) ? Math.max(0, Math.min(100, pct)) : 0;
  const circumference = 37.7;
  return { pct: clamped, tone: clamped >= 85 ? "hot" as const : clamped >= 65 ? "warm" as const : "normal" as const,
    dashoffset: circumference * (1 - clamped / 100), circumference };
}
export function shortRoleLabel(item: Pick<OverviewAgentItem, "role" | "label" | "replyId">): string {
  const label = (item.role || item.label || item.replyId).trim().replace(/\s+/g, " ");
  if (/^(implementer|implementation|impl)(\b|:)/i.test(label)) return "impl";
  if (/^review(er)?(\b|:)/i.test(label)) return "review";
  if (/^(explore|explorer|exploration)(\b|:)/i.test(label)) return "explore";
  const short = label.split(" ").slice(0, 2).join(" ");
  return short.length > 18 ? short.slice(0, 17).trimEnd() + "…" : short;
}
export function fitEndedRow(params: {
  containerWidth: number; summaryWidth: number; pillWidths: number[]; moreWidth: number;
  gap: number; trayPad: number; hoverHeadroom?: number;
}): { visibleCount: number; overflowCount: number } {
  const { containerWidth, summaryWidth, pillWidths, moreWidth, gap, trayPad, hoverHeadroom = 132 } = params;
  const available = Math.max(0, containerWidth - summaryWidth - gap - trayPad - hoverHeadroom);
  const allWidth = pillWidths.reduce((sum, width) => sum + Math.max(0, width), 0) + Math.max(0, pillWidths.length - 1) * gap;
  if (allWidth <= available) return { visibleCount: pillWidths.length, overflowCount: 0 };
  let used = 0, visibleCount = 0;
  for (let i = 0; i < pillWidths.length; i++) {
    const next = used + Math.max(0, pillWidths[i]!) + (i ? gap : 0);
    const overflow = i + 1 < pillWidths.length ? gap + moreWidth : 0;
    if (next + overflow > available) break;
    used = next; visibleCount = i + 1;
  }
  return { visibleCount, overflowCount: pillWidths.length - visibleCount };
}
function object(raw: unknown): raw is Record<string, unknown> {
  return !!raw && typeof raw === "object" && !Array.isArray(raw);
}
function parseItem(raw: unknown): OverviewAgentItem | null {
  if (!object(raw) || typeof raw.replyId !== "string" || !raw.replyId || typeof raw.status !== "string") return null;
  const out: OverviewAgentItem = { replyId: raw.replyId, label: typeof raw.label === "string" ? raw.label : raw.replyId,
    status: raw.status, href: "/s/" + encodeURIComponent(raw.replyId) };
  for (const key of ["role", "harness", "model", "effort", "tier", "phase", "tool", "activity", "activityKind", "lastCompactOrigin", "cwd"] as const)
    if (typeof raw[key] === "string") out[key] = raw[key];
  for (const key of ["startedAtMs", "turnStartedAtMs", "endedAtMs", "lastActiveAtMs", "activeMs", "activityStartedAtMs", "contextPct", "contextUsed", "contextMax",
    "compactions", "rssBytes", "unreadMail", "pendingReports", "bgJobs"] as const)
    if (typeof raw[key] === "number" && Number.isFinite(raw[key])) out[key] = raw[key];
  const usage = parseAgentUsage(raw.usage);
  if (usage) out.usage = usage;
  if (object(raw.git)) {
    out.git = {};
    for (const key of ["repo", "branch", "worktree"] as const) if (typeof raw.git[key] === "string") out.git[key] = raw.git[key];
    for (const key of ["dirty", "ahead", "behind"] as const)
      if (typeof raw.git[key] === "number" && Number.isFinite(raw.git[key])) out.git[key] = raw.git[key];
  }
  if (object(raw.lastTurn)) {
    out.lastTurn = {};
    for (const key of ["status", "outcome", "summary", "error", "finished_at"] as const)
      if (typeof raw.lastTurn[key] === "string") out.lastTurn[key] = raw.lastTurn[key];
  }
  if (Array.isArray(raw.children)) out.children = raw.children.map(parseItem).filter((v): v is OverviewAgentItem => v !== null);
  return out;
}
export function parseOverviewAgentsPayload(raw: unknown): OverviewAgentsResponse | null {
  if (!object(raw)) return null;
  if (!object(raw.topics)) return { owner: "", canControl: false, topics: {} };
  const topics: Record<string, OverviewTopicAgents> = Object.create(null) as Record<string, OverviewTopicAgents>;
  for (const [key, group] of Object.entries(raw.topics)) {
    if (!object(group)) continue;
    const items = (value: unknown) => Array.isArray(value) ? value.map(parseItem).filter((v): v is OverviewAgentItem => v !== null) : [];
    topics[key] = { active: items(group.active), ended: items(group.ended) };
  }
  return { owner: typeof raw.owner === "string" ? raw.owner : "", canControl: raw.canControl === true, topics };
}

interface OverlayRow { row: HTMLElement; gutter: HTMLElement; card: HTMLElement; topic: string | null }
interface Overlay { panel: HTMLElement; scroll: HTMLElement; list: HTMLElement; rows: Map<string, OverlayRow> }
interface FitEntry {
  strip: HTMLElement; summary: HTMLElement; more: HTMLElement;
  chips: HTMLElement[]; chipClones: HTMLElement[]; moreClone: HTMLElement;
}
interface FitPlan {
  entry: FitEntry; containerWidth: number; summaryWidth: number;
  fit: { visibleCount: number; overflowCount: number };
}
export interface ControllerOptions {
  rid: string; getOverlay(): Overlay | null; isActive(): boolean;
  openSession(replyId: string): void; jumpToTopic(topic: string): void; canControl(): boolean;
  interruptAgent?(replyId: string): Promise<unknown>;
  closeAgent?(replyId: string, label: string, state: string, trigger: HTMLElement): void;
  toast?(msg: string, opts?: unknown): void;
}
function el<K extends keyof HTMLElementTagNameMap>(tag: K, cls: string, text?: string): HTMLElementTagNameMap[K] {
  const node = document.createElement(tag); node.className = cls;
  if (text !== undefined) node.textContent = text;
  return node;
}
function button(cls: string, text?: string): HTMLButtonElement {
  const node = el("button", cls, text); node.type = "button"; return node;
}
function dot(item: OverviewAgentItem): HTMLElement {
  const st = normalizeAgentStatus(item), node = el("span", "d-ov-status-dot");
  node.dataset.tone = st.tone; node.dataset.phase = item.phase || item.status;
  node.dataset.spinning = String(st.spinning); node.setAttribute("aria-hidden", "true");
  if (!st.active) node.textContent = st.tone === "failed" ? "×" : st.tone === "handed_off" ? "↗" : st.tone === "closed" ? "⊙" : "✓";
  return node;
}
function modelLabel(item: OverviewAgentItem): string {
  return [item.harness, item.model, item.effort, item.tier].filter(Boolean).join(" · ");
}
function gitLabel(git?: OverviewAgentGit): string {
  if (!git) return "";
  return [git.worktree || git.repo, git.branch,
    git.dirty != null ? t("js.overview.agents.dirty", git.dirty) : "",
    git.ahead ? "↑" + git.ahead : "", git.behind ? "↓" + git.behind : ""].filter(Boolean).join(" · ");
}
function queueLabel(item: OverviewAgentItem): string {
  return [item.unreadMail ? wsTn("js.overview.agents.mail", item.unreadMail) : "",
    item.pendingReports ? wsTn("js.overview.agents.reports", item.pendingReports) : "",
    item.bgJobs ? wsTn("js.overview.agents.bg_jobs", item.bgJobs) : ""].filter(Boolean).join(" · ");
}
function contextRing(pct: number): HTMLElement {
  const m = contextRingMetrics(pct), wrap = el("span", "d-ov-ctx d-ov-ctx-" + m.tone);
  wrap.title = t("js.overview.agents.ctx", m.pct);
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", "0 0 16 16"); svg.setAttribute("aria-hidden", "true");
  for (const arc of [false, true]) {
    const circle = document.createElementNS(svg.namespaceURI, "circle");
    circle.setAttribute("cx", "8"); circle.setAttribute("cy", "8"); circle.setAttribute("r", "6");
    circle.setAttribute("class", arc ? "d-ov-ctx-arc" : "d-ov-ctx-track-circle");
    if (arc) { circle.setAttribute("stroke-dasharray", String(m.circumference)); circle.setAttribute("stroke-dashoffset", String(m.dashoffset)); }
    svg.append(circle);
  }
  wrap.append(svg, el("span", "d-ov-ctx-pct", m.pct + "%")); return wrap;
}

const WARM_FAST_DELAYS_MS = [60, 150, 350, 800, 1500];
const WARM_SLOW_DELAY_MS = 2000;
const WARM_MAX_POLLS = 20;
const FIT_OWNER = "overview-agents";
const FIT_KEY = "fit";
const POPOVER_KEY = "popover-position";

function nextWarmDelayMs(attempt: number): number | null {
  if (attempt < 0 || attempt >= WARM_MAX_POLLS) return null;
  return attempt < WARM_FAST_DELAYS_MS.length ? WARM_FAST_DELAYS_MS[attempt]! : WARM_SLOW_DELAY_MS;
}

export function createController(options: ControllerOptions) {
  let data: OverviewAgentsResponse = { owner: "", canControl: false, topics: {} };
  let entered = false, mode: "side" | "inline" = "inline", gutterWidth = 0;
  let pendingRefresh = false, urgentRefresh = false;
  let request: AbortController | null = null, generation = 0, etag = "", lastFetch = 0;
  let fetchTimer: ReturnType<typeof setTimeout> | undefined, ticker: ReturnType<typeof setInterval> | undefined;
  let warmTargetId = "", warmAttempt = 0, warmRequested = false, warmTimer: ReturnType<typeof setTimeout> | undefined;
  let resize: ResizeObserver | null = null, observed: HTMLElement | null = null;
  let fitGen = 0, popoverGen = 0;
  let fitMeasure: { gen: number; host: HTMLElement; entries: FitEntry[] } | null = null;
  const signatures = new WeakMap<HTMLElement, string>();
  let pop: HTMLElement | null = null, opener: HTMLElement | null = null;
  let interruptHold: HoldController | undefined;
  const pendingInterrupts = new Set<string>();
  let selection: { topic: string; id?: string; back: boolean } | null = null, popSignature = "";
  const itemsByID = new Map<string, OverviewAgentItem>();

  function clearWarmTimer() {
    if (warmTimer) clearTimeout(warmTimer);
    warmTimer = undefined;
  }
  function resetWarmState() {
    warmTargetId = ""; warmAttempt = 0; warmRequested = false; clearWarmTimer();
  }
  function selectedColdId(): string {
    const id = selection?.id;
    if (!id) return "";
    const item = itemsByID.get(id);
    return item && item.usage == null ? id : "";
  }
  function ensureSelectedUsage() {
    const coldId = selectedColdId();
    if (!coldId) { resetWarmState(); return; }
    if (coldId === warmTargetId) return;
    warmTargetId = coldId; warmAttempt = 0; warmRequested = false; clearWarmTimer();
    if (!entered || !options.isActive() || document.hidden) return;
    if (request) { pendingRefresh = true; urgentRefresh = true; return; }
    void fetchData();
  }

  function elapsed(item: OverviewAgentItem): HTMLElement {
    const node = el("span", "d-ov-elapsed", formatElapsed(computeAgentElapsedMs(item, Date.now())));
    node.dataset.ovElapsed = item.replyId; return node;
  }
  function wire(node: HTMLElement, topic: string, id?: string) {
    node.dataset.ovAgentTopic = topic;
    node.dataset.ovAgentKind = node.classList.contains("d-ov-ribbon") ? "ribbon" :
      node.classList.contains("d-ov-child-chip") ? (mode === "inline" ? "inline-active" : "child") :
      node.classList.contains("d-ov-echip") ? "echip" :
      node.classList.contains("d-ov-echip-more") ? "ended-more" : "ended-summary";
    if (id) node.dataset.ovAgentId = id;
    node.setAttribute("aria-haspopup", "dialog"); node.setAttribute("aria-expanded", "false");
    node.addEventListener("click", event => {
      event.stopPropagation();
      if (selection?.topic === topic && selection.id === id) { closePopover(); return; }
      const inPopover = !!pop?.contains(node);
      if (!inPopover) { opener?.setAttribute("aria-expanded", "false"); opener = node; }
      selection = { topic, id, back: inPopover && !!selection?.back }; popSignature = ""; renderPopover(true); ensureSelectedUsage();
    });
  }
  function ribbon(item: OverviewAgentItem, topic: string): HTMLButtonElement {
    const node = button("d-ov-ribbon"); wire(node, topic, item.replyId);
    node.dataset.tone = normalizeAgentStatus(item).tone;
    const identity = el("span", "d-ov-ribbon-line");
    identity.append(dot(item), el("span", "d-ov-role", shortRoleLabel(item)),
      el("span", "d-ov-name", item.label));
    if (modelLabel(item)) identity.append(el("span", "d-ov-model", modelLabel(item)));
    identity.append(elapsed(item)); node.append(identity);
    const workspace = el("span", "d-ov-ribbon-workspace");
    if (item.git) workspace.append(el("span", "d-ov-git", gitLabel(item.git)));
    if (item.rssBytes) workspace.append(el("span", "d-ov-rss", formatBytes(item.rssBytes)));
    if (workspace.childNodes.length) node.append(workspace);
    const activity = el("span", "d-ov-ribbon-line");
    activity.append(el("span", "d-ov-state", t(normalizeAgentStatus(item).labelKey)));
    if (item.tool) activity.append(el("span", "d-ov-tool", item.tool));
    activity.append(el("span", "d-ov-activity", item.activity || ""));
    const telemetry = el("span", "d-ov-telemetry");
    if (item.contextPct != null) telemetry.append(contextRing(item.contextPct));
    if (item.compactions) {
      const badge = el("span", "d-ov-compactions", t("js.overview.agents.compact_short", item.compactions));
      badge.title = t("js.hud.compactions", item.compactions); telemetry.append(badge);
    }
    if (queueLabel(item)) telemetry.append(el("span", "d-ov-queue", queueLabel(item)));
    activity.append(telemetry); node.append(activity); return node;
  }
  function childChip(child: OverviewAgentChild, topic: string): HTMLButtonElement {
    const item: OverviewAgentItem = child, node = button("d-ov-child-chip");
    wire(node, topic, child.replyId);
    node.append(dot(item), el("span", "d-ov-name", child.role || child.label));
    if (child.tool) node.append(el("span", "d-ov-tool", child.tool));
    return node;
  }
  function childStrip(children: OverviewAgentChild[], topic: string): HTMLElement {
    const strip = el("div", "d-ov-child-strip"); strip.setAttribute("aria-label", t("js.overview.agents.children_aria"));
    for (const child of children) strip.append(childChip(child, topic));
    return strip;
  }
  function endedLabel(items: OverviewAgentItem[]) {
    const failed = items.filter(item => item.status === "failed").length;
    return failed ? wsTn("js.overview.agents.ended_failed", items.length, failed) : wsTn("js.overview.agents.ended", items.length);
  }
  function endedStrip(items: OverviewAgentItem[], topic: string): HTMLElement {
    const strip = el("div", "d-ov-ended-strip"); strip.setAttribute("aria-label", t("js.overview.agents.ended_aria"));
    const summary = button("d-ov-ended-summary", endedLabel(items)); wire(summary, topic);
    if (items.some(item => item.status === "failed")) summary.dataset.failed = "true";
    const tray = el("div", "d-ov-ended-chips");
    for (const item of items) {
      const chip = button("d-ov-echip"); wire(chip, topic, item.replyId);
      chip.dataset.tone = normalizeAgentStatus(item).tone; chip.title = item.label;
      chip.append(dot(item), el("span", "d-ov-echip-role", shortRoleLabel(item)));
      const expand = el("span", "d-ov-echip-expand");
      expand.append(el("span", "d-ov-echip-metric",
        [item.status === "failed" ? t("js.hud.state.failed") : item.model,
          formatElapsed(computeAgentElapsedMs(item, Date.now()))].filter(Boolean).join(" · ")));
      chip.append(expand); tray.append(chip);
    }
    const more = button("d-ov-echip-more", t("js.overview.agents.ended_more", items.length));
    more.setAttribute("aria-label", t("js.overview.agents.ended_more_aria", items.length));
    wire(more, topic); tray.append(more); strip.append(summary, tray); return strip;
  }
  // Match nested interactive shells by identity; text/telemetry inside buttons
  // can change without restarting their hover transition or detaching focus.
  function updateShell(node: HTMLElement, fresh: HTMLElement) {
    if (node.tagName === "BUTTON") {
      node.replaceChildren(...Array.from(fresh.childNodes));
    } else {
      const key = (n: HTMLElement) => n.dataset.ovAgentId || n.className;
      const old = new Map(Array.from(node.children, n => [key(n as HTMLElement), n as HTMLElement]));
      let cursor = node.firstElementChild;
      for (const child of Array.from(fresh.children) as HTMLElement[]) {
        const retained = old.get(key(child));
        const next = retained || child;
        if (retained) { old.delete(key(child)); updateShell(retained, child); }
        if (next !== cursor) node.insertBefore(next, cursor);
        cursor = next.nextElementSibling;
      }
      for (const stale of old.values()) stale.remove();
    }
    node.dataset.tone = fresh.dataset.tone || "";
    if (fresh.dataset.failed) node.dataset.failed = fresh.dataset.failed; else delete node.dataset.failed;
    node.title = fresh.title;
    const label = fresh.getAttribute("aria-label");
    if (label !== null) node.setAttribute("aria-label", label);
  }
  function matchingButton(list: HTMLElement, meta: DOMStringMap): HTMLElement | null {
    const nodes = Array.from(list.querySelectorAll<HTMLElement>("button[data-ov-agent-topic]"));
    const topic = nodes.filter(n => n.dataset.ovAgentTopic === meta.ovAgentTopic);
    return topic.find(n => n.dataset.ovAgentId === meta.ovAgentId && n.dataset.ovAgentKind === meta.ovAgentKind)
      || topic.find(n => meta.ovAgentId && n.dataset.ovAgentId === meta.ovAgentId)
      || topic.find(n => n.dataset.ovAgentKind === "ended-summary") || null;
  }
  function reconcile(parent: HTMLElement, entries: { key: string; signature: string; build(): HTMLElement }[]) {
    const old = new Map(Array.from(parent.children).map(node => [(node as HTMLElement).dataset.ovAgentKey, node as HTMLElement]));
    let cursor = parent.firstElementChild;
    for (const entry of entries) {
      let node = old.get(entry.key); old.delete(entry.key);
      if (!node) { node = entry.build(); node.dataset.ovAgentKey = entry.key; signatures.set(node, entry.signature); }
      else if (signatures.get(node) !== entry.signature) {
        const fresh = entry.build();
        updateShell(node, fresh); signatures.set(node, entry.signature);
      }
      if (node !== cursor) parent.insertBefore(node, cursor);
      cursor = node.nextElementSibling;
    }
    for (const node of old.values()) node.remove();
  }
  function refreshRows() {
    const overlay = options.getOverlay(); if (!entered || !overlay) return;
    const prevActive = document.activeElement as HTMLElement | null;
    const focused = prevActive && prevActive.dataset.ovAgentTopic != null && overlay.list.contains(prevActive) && !pop?.contains(prevActive)
      ? { ...prevActive.dataset } : null;
    itemsByID.clear();
    for (const group of Object.values(data.topics)) for (const item of [...group.active, ...group.ended]) {
      itemsByID.set(item.replyId, item);
      for (const child of item.children || []) if (!itemsByID.has(child.replyId)) itemsByID.set(child.replyId, child);
    }
    for (const row of overlay.rows.values()) {
      const topic = row.topic, group = topic != null ? data.topics[topic] : undefined;
      let inline = row.card.querySelector<HTMLElement>(".d-ov-card-agents");
      if (!inline && group && (group.active.length || group.ended.length)) {
        inline = el("div", "d-ov-card-agents");
        inline.addEventListener("click", event => event.stopPropagation()); row.card.append(inline);
      }
      row.gutter.setAttribute("aria-label", t("js.overview.agents.gutter_aria", topic || ""));
      if (!group || topic == null) { row.gutter.replaceChildren(); inline?.remove(); continue; }
      if (mode === "inline") {
        row.gutter.replaceChildren();
        if (inline) {
          inline.setAttribute("aria-label", wsTn("js.overview.agents.inline_active", group.active.length));
          reconcile(inline, [
            ...group.active.map(item => ({ key: item.replyId, signature: JSON.stringify(item),
              build: () => childChip(item, topic) })),
            ...(group.ended.length ? [{ key: "ended", signature: JSON.stringify(group.ended),
              build: () => { const btn = button("d-ov-ended-summary", endedLabel(group.ended)); wire(btn, topic); return btn; } }] : []),
          ]);
        }
      } else {
        inline?.remove();
        reconcile(row.gutter, [
          ...group.active.map(item => ({ key: item.replyId, signature: JSON.stringify(item),
            build: () => {
              const pack = el("div", "d-ov-ribbon-group"); pack.append(ribbon(item, topic));
              if (item.children?.length) pack.append(childStrip(item.children, topic)); return pack;
            } })),
          ...(group.ended.length ? [{ key: "ended", signature: JSON.stringify(group.ended),
            build: () => endedStrip(group.ended, topic) }] : []),
        ]);
      }
    }
    if (opener && !opener.isConnected) opener = matchingButton(overlay.list, opener.dataset);
    if (focused && document.activeElement !== prevActive) matchingButton(overlay.list, focused)?.focus({ preventScroll: true });
    syncExpanded(); renderPopover(); scheduleFit();
  }

  function fitScheduler() {
    return layoutSchedulerFor(window);
  }
  function removeFitMeasurement() {
    if (!fitMeasure) return;
    const host = fitMeasure.host;
    fitMeasure = null;
    if (host.parentNode) host.remove();
  }
  function cancelFit() {
    fitGen++; popoverGen++;
    const sched = fitScheduler();
    if (sched) sched.cancelOwner(FIT_OWNER);
    removeFitMeasurement();
  }
  function scheduleFit() {
    if (!entered || document.hidden || mode !== "side") return;
    const sched = fitScheduler();
    if (!sched) return;
    const gen = ++fitGen;
    sched.writePhase(() => fitPrepare(sched, gen), { owner: FIT_OWNER, key: FIT_KEY });
  }
  function fitPrepare(sched: LayoutScheduler, gen: number) {
    if (gen !== fitGen || !entered || document.hidden || mode !== "side") return;
    const overlay = options.getOverlay();
    removeFitMeasurement();
    if (!overlay) return;
    const strips = Array.from(overlay.list.querySelectorAll<HTMLElement>(".d-ov-ended-strip"));
    if (!strips.length) return;
    // A hidden off-layout mirror measures static label widths without touching
    // the visible strip or painting an intermediate state.
    const host = document.createElement("div");
    host.setAttribute("aria-hidden", "true");
    host.style.position = "absolute";
    host.style.left = "-10000px";
    host.style.top = "-10000px";
    host.style.visibility = "hidden";
    host.style.pointerEvents = "none";
    host.style.display = "flex";
    host.style.gap = "4px";
    host.style.width = "max-content";
    overlay.panel.append(host);
    const entries: FitEntry[] = [];
    for (const strip of strips) {
      const summary = strip.querySelector<HTMLElement>(".d-ov-ended-summary");
      const more = strip.querySelector<HTMLElement>(".d-ov-echip-more");
      if (!summary || !more) continue;
      const chips = Array.from(strip.querySelectorAll<HTMLElement>(".d-ov-echip"));
      const chipClones = chips.map(chip => {
        const clone = chip.cloneNode(true) as HTMLElement;
        clone.hidden = false;
        clone.removeAttribute("hidden");
        clone.setAttribute("aria-expanded", "false");
        clone.classList.remove("d-ov-measure");
        host.append(clone);
        return clone;
      });
      const moreClone = more.cloneNode(true) as HTMLElement;
      moreClone.hidden = false;
      moreClone.removeAttribute("hidden");
      moreClone.textContent = t("js.overview.agents.ended_more", chips.length);
      host.append(moreClone);
      entries.push({ strip, summary, more, chips, chipClones, moreClone });
    }
    if (!entries.length) { host.remove(); return; }
    fitMeasure = { gen, host, entries };
    sched.readPhase(() => fitRead(sched, gen), { owner: FIT_OWNER, key: FIT_KEY });
  }
  function fitRead(sched: LayoutScheduler, gen: number) {
    const measure = fitMeasure;
    if (gen !== fitGen || !measure || measure.gen !== gen || !entered || document.hidden || mode !== "side") return;
    const overlay = options.getOverlay();
    if (!overlay) return;
    const plans: FitPlan[] = [];
    for (const entry of measure.entries) {
      if (!entry.strip.isConnected || !overlay.list.contains(entry.strip)) continue;
      if (!entry.summary.isConnected || !entry.more.isConnected || !entry.chips.every(chip => chip.isConnected && entry.strip.contains(chip))) continue;
      const containerWidth = entry.strip.getBoundingClientRect().width;
      const summaryWidth = Math.min(containerWidth, entry.summary.scrollWidth);
      const pillWidths = entry.chipClones.map(chip => chip.getBoundingClientRect().width);
      const moreWidth = entry.moreClone.getBoundingClientRect().width;
      plans.push({ entry, containerWidth, summaryWidth,
        fit: fitEndedRow({ containerWidth, summaryWidth, pillWidths, moreWidth, gap: 4, trayPad: 10 }) });
    }
    sched.writePhase(() => fitApply(sched, gen, plans, measure), { owner: FIT_OWNER, key: FIT_KEY });
  }
  function fitApply(sched: LayoutScheduler, gen: number, plans: FitPlan[], measure: { gen: number; host: HTMLElement; entries: FitEntry[] }) {
    if (fitMeasure === measure) removeFitMeasurement();
    else if (measure.host.parentNode) measure.host.remove();
    if (gen !== fitGen || !entered || document.hidden || mode !== "side") return;
    const overlay = options.getOverlay();
    if (!overlay) return;
    for (const plan of plans) {
      const entry = plan.entry;
      if (!entry.strip.isConnected || !overlay.list.contains(entry.strip)) continue;
      const focusedChip = entry.chips.find(chip => chip === document.activeElement);
      const focusedMore = entry.more === document.activeElement;
      entry.chips.forEach((chip, index) => { chip.classList.remove("d-ov-measure"); chip.hidden = index >= plan.fit.visibleCount; });
      entry.more.textContent = t("js.overview.agents.ended_more", plan.fit.overflowCount);
      // On ultra-tight gutters the summary alone still opens the complete list.
      entry.more.hidden = !plan.fit.overflowCount || plan.containerWidth < plan.summaryWidth + 48;
      const tray = entry.more.parentElement;
      if (tray) tray.hidden = plan.fit.visibleCount === 0 && entry.more.hidden;
      if ((focusedChip && (focusedChip.hidden || (tray ? tray.hidden : false))) ||
          (focusedMore && (entry.more.hidden || (tray ? tray.hidden : false)))) {
        (entry.more.hidden || (tray ? tray.hidden : false) ? entry.summary : entry.more).focus({ preventScroll: true });
      }
    }
    if (pop) schedulePopoverPosition(sched);
  }
  function tick() {
    if (!entered || !options.isActive() || document.hidden) return;
    const overlay = options.getOverlay();
    const nodes = [...(overlay ? overlay.list.querySelectorAll<HTMLElement>("[data-ov-elapsed]") : []),
      ...(pop ? pop.querySelectorAll<HTMLElement>("[data-ov-elapsed]") : [])];
    const now = Date.now();
    for (const node of nodes) {
      const item = itemsByID.get(node.dataset.ovElapsed || "");
      if (item) {
        const value = formatElapsed(computeAgentElapsedMs(item, now));
        if (node.textContent !== value) node.textContent = value;
      }
    }
  }
  function syncTicker() {
    if (ticker) clearInterval(ticker); ticker = undefined;
    if (entered && !document.hidden) { tick(); ticker = setInterval(tick, 1000); }
  }
  function syncExpanded() {
    const list = options.getOverlay()?.list;
    for (const node of list?.querySelectorAll<HTMLElement>("[data-ov-agent-topic]") || []) {
      const expanded = !!selection && node.dataset.ovAgentTopic === selection.topic && node.dataset.ovAgentId === selection.id && node.dataset.ovAgentKind === opener?.dataset.ovAgentKind;
      node.setAttribute("aria-expanded", String(expanded));
    }
  }
  function clearInterruptHold() {
    interruptHold?.destroy();
    interruptHold = undefined;
  }
  function closePopover(restoreFocus = true): boolean {
    if (!pop) return false;
    clearInterruptHold();
    pop.remove(); pop = null; selection = null; popSignature = ""; resetWarmState(); syncExpanded();
    if (restoreFocus && opener?.isConnected) opener.focus({ preventScroll: true });
    opener = null; return true;
  }
  function readPopoverPosition(anchor: HTMLElement, target: HTMLElement) {
    const ar = anchor.getBoundingClientRect(), pr = target.getBoundingClientRect();
    const width = window.innerWidth, height = window.innerHeight;
    const left = ar.right + 10 + pr.width <= width - 12 ? ar.right + 10 : ar.left - pr.width - 10;
    return {
      left: Math.round(Math.max(12, Math.min(left, width - pr.width - 12))),
      top: Math.round(Math.max(12, Math.min(ar.top - 6, height - pr.height - 12))),
    };
  }
  function applyPopoverPosition(target: HTMLElement, position: { left: number; top: number }) {
    target.style.left = position.left + "px";
    target.style.top = position.top + "px";
  }
  function schedulePopoverPosition(sched: LayoutScheduler) {
    if (!pop) return;
    const gen = ++popoverGen;
    sched.readPhase(() => {
      if (gen !== popoverGen || !entered || !pop) return;
      const target = pop;
      if (!opener?.isConnected) {
        sched.writePhase(() => {
          if (gen !== popoverGen || !entered || pop !== target) return;
          closePopover(false);
        }, { owner: FIT_OWNER, key: POPOVER_KEY });
        return;
      }
      const position = readPopoverPosition(opener, target);
      sched.writePhase(() => {
        if (gen !== popoverGen || !entered || pop !== target) return;
        applyPopoverPosition(target, position);
      }, { owner: FIT_OWNER, key: POPOVER_KEY });
    }, { owner: FIT_OWNER, key: POPOVER_KEY });
  }
  function onWindowScroll() {
    if (!pop) return;
    const sched = fitScheduler();
    if (sched) schedulePopoverPosition(sched);
  }
  function positionPopover() {
    if (!pop) return;
    const sched = fitScheduler();
    if (sched && sched.phase() === "write") { schedulePopoverPosition(sched); return; }
    if (!opener?.isConnected) { closePopover(false); return; }
    applyPopoverPosition(pop, readPopoverPosition(opener, pop));
  }
  function section(host: HTMLElement, title: string, text?: string): HTMLElement {
    const box = el("section", "d-ov-pop-section"); box.append(el("h3", "d-ov-pop-heading", title));
    if (text) box.append(el("div", "d-ov-pop-text", text)); host.append(box); return box;
  }
  function metric(host: HTMLElement, label: string, value: string | HTMLElement) {
    const cell = el("div", "d-ov-pop-metric"); cell.append(el("span", "d-ov-pop-heading", label));
    cell.append(typeof value === "string" ? el("span", "d-ov-pop-value", value) : value); host.append(cell);
  }
  function renderPopover(focus = false) {
    if (!selection) return;
    const group = data.topics[selection.topic]; if (!group) { closePopover(false); return; }
    const item = selection.id ? itemsByID.get(selection.id) : null;
    if (selection.id && !item) { closePopover(false); return; }
    const signature = JSON.stringify([selection, item || group.ended, data.canControl, options.canControl()]);
    if (signature === popSignature) return;
    popSignature = signature;
    if (!pop) {
      pop = el("div", "d-ov-agent-pop"); pop.setAttribute("role", "dialog");
      pop.addEventListener("click", event => event.stopPropagation()); document.body.append(pop);
    }
    const focusAction = (document.activeElement as HTMLElement | null)?.dataset.ovAction;
    clearInterruptHold();
    pop.replaceChildren();
    pop.setAttribute("aria-label", item ? t("js.overview.agents.inspector_aria") : t("js.overview.agents.overflow_aria", selection.topic));
    const header = el("div", "d-ov-pop-head");
    if (selection.back) {
      const back = button("d-ov-pop-back", t("js.overview.agents.pop.back")); back.dataset.ovAction = "back";
      back.addEventListener("click", () => { selection = { topic: selection!.topic, back: false }; popSignature = ""; renderPopover(true); ensureSelectedUsage(); });
      header.append(back);
    }
    header.append(el("strong", "d-ov-pop-title", item?.label || t("js.overview.agents.pop.ended_list_title", group.ended.length)));
    const close = button("d-ov-pop-close", "×"); close.dataset.ovAction = "close"; close.setAttribute("aria-label", t("js.overview.agents.pop.close"));
    close.addEventListener("click", () => closePopover()); header.append(close); pop.append(header);
    if (item) renderDetail(pop, item, selection.topic);
    else {
      const list = el("div", "d-ov-pop-ended-list");
      for (const ended of group.ended) {
        const row = button("d-ov-pop-ended-row");
        row.append(dot(ended), el("span", "d-ov-pop-ended-name", ended.label),
          el("span", "d-ov-role", shortRoleLabel(ended)), elapsed(ended));
        if (ended.model) row.append(el("span", "d-ov-model", ended.model));
        if (ended.lastTurn?.error || ended.lastTurn?.summary) row.append(el("span", "d-ov-pop-snippet", ended.lastTurn.error || ended.lastTurn.summary));
        row.addEventListener("click", () => {
          selection = { topic: selection!.topic, id: ended.replyId, back: true }; popSignature = ""; renderPopover(true); ensureSelectedUsage();
        });
        list.append(row);
      }
      pop.append(list);
      const jump = button("d-ov-pop-action", t("js.overview.agents.pop.jump_topic"));
      jump.addEventListener("click", () => options.jumpToTopic(selection!.topic)); pop.append(jump);
    }
    syncExpanded(); positionPopover();
    if (focus || focusAction) (pop.querySelector<HTMLElement>(focusAction ? '[data-ov-action="' + focusAction + '"]' : "button"))?.focus({ preventScroll: true });
  }
  function syncInterruptBusy(id: string) {
    if (selection?.id !== id) return;
    const control = pop?.querySelector<HTMLButtonElement>('[data-ov-action="interrupt"]');
    if (!control) return;
    control.disabled = pendingInterrupts.has(id);
    control.textContent = t(control.disabled ? "js.interrupt.busy" : "js.interrupt");
  }
  async function requestInterrupt(id: string) {
    if (!options.interruptAgent || pendingInterrupts.has(id)) return;
    // Usage updates replace the popover while the request may still be pending.
    pendingInterrupts.add(id);
    syncInterruptBusy(id);
    try {
      options.toast?.(t("js.interrupt.busy"));
      await options.interruptAgent(id);
      options.toast?.(t("js.interrupt.ok"));
      notifyChanged();
    } catch {
      options.toast?.(t("js.interrupt.fail"), { kind: "warn" });
    } finally {
      pendingInterrupts.delete(id);
      syncInterruptBusy(id);
    }
  }
  function renderDetail(host: HTMLElement, item: OverviewAgentItem, topic: string) {
    const st = normalizeAgentStatus(item);
    const state = el("div", "d-ov-pop-state"); state.append(dot(item), el("span", "d-ov-state", t(st.labelKey)));
    if (modelLabel(item)) state.append(el("span", "d-ov-model", modelLabel(item)));
    host.append(state);
    const identity = el("div", "d-ov-pop-metrics");
    if (item.role) metric(identity, t("js.overview.agents.pop.metric_role"), item.role);
    if (item.tier) metric(identity, t("js.overview.agents.pop.metric_tier"), item.tier);
    if (identity.childNodes.length) host.append(identity);
    section(host, t("js.overview.agents.pop.section_activity"), [item.tool, item.activity].filter(Boolean).join(" · ") || t("js.overview.agents.pop.no_activity"));
    // Overview rows are never native, so the usage slot always renders (dashes until the cache warms).
    const usageEl = usageLineElement(document, "d-ov-usage", item.usage, t); let usagePlaced = false;
    if (item.contextPct != null || item.contextUsed != null || item.contextMax || item.compactions || item.lastCompactOrigin) {
      const context = section(host, t("js.overview.agents.pop.section_context"));
      if (item.contextPct != null) {
        context.append(contextRing(item.contextPct));
        const track = el("div", "d-ov-ctx-track"), fill = el("div", "d-ov-ctx-fill");
        const m = contextRingMetrics(item.contextPct); fill.dataset.tone = m.tone; fill.style.width = m.pct + "%";
        track.append(fill); context.append(track);
      }
      context.append(usageEl); usagePlaced = true;
      if (item.contextUsed != null || item.contextMax) context.append(el("span", "d-ov-pop-value", [item.contextUsed, item.contextMax].filter(v => v != null).map(v => v!.toLocaleString()).join(" / ")));
      if (item.compactions) metric(context, t("js.overview.agents.pop.metric_compactions"), String(item.compactions));
      if (item.lastCompactOrigin) {
        const origins: Record<string, string> = { auto: "js.hud.compactorigin.auto", manual: "js.hud.compactorigin.manual", native: "js.hud.compactorigin.native" };
        context.append(el("span", "d-ov-pop-value", origins[item.lastCompactOrigin] ? t(origins[item.lastCompactOrigin]!) : item.lastCompactOrigin));
      }
    }
    if (!usagePlaced) host.append(usageEl);
    if (item.cwd || item.git) section(host, t("js.overview.agents.pop.section_repo"),
      [item.git?.repo, item.git?.worktree, gitLabel(item.git), item.cwd].filter(Boolean).join("\n"));
    const metrics = el("div", "d-ov-pop-metrics");
    metric(metrics, t("js.overview.agents.pop.metric_elapsed"), elapsed(item));
    if (item.rssBytes) metric(metrics, t("js.overview.agents.pop.metric_memory"), formatBytes(item.rssBytes));
    if (queueLabel(item)) metric(metrics, t("js.overview.agents.pop.metric_queue"), queueLabel(item));
    host.append(metrics);
    if (item.children?.length) {
      const children = section(host, t("js.overview.agents.pop.section_children", item.children.length));
      children.append(childStrip(item.children, topic));
    }
    if (item.lastTurn) section(host, t("js.overview.agents.pop.section_turn"),
      [item.lastTurn.error, item.lastTurn.summary, item.lastTurn.outcome || item.lastTurn.status].filter(Boolean).join("\n"));
    const actions = el("div", "d-ov-pop-actions");
    const open = el("a", "d-ov-pop-action d-ov-pop-primary", t("js.overview.agents.pop.open_session"));
    open.href = "/s/" + encodeURIComponent(item.replyId); open.dataset.ovAction = "open";
    open.addEventListener("click", event => { event.preventDefault(); options.openSession(item.replyId); }); actions.append(open);
    const jump = button("d-ov-pop-action", t("js.overview.agents.pop.jump_topic")); jump.dataset.ovAction = "jump";
    jump.addEventListener("click", () => options.jumpToTopic(topic)); actions.append(jump);
    if (data.canControl && options.canControl() && st.active) {
      if (["running", "tool", "permission", "compacting"].includes(st.tone) && options.interruptAgent) {
        const interrupt = button("d-ov-pop-action d-ov-pop-danger", t("js.interrupt")); interrupt.dataset.ovAction = "interrupt";
        interruptHold = holdConfirm(window)?.attach(interrupt, {
          duration: 500,
          rejectText: t("js.interrupt.hold.reject"),
          canStart: () => entered && options.isActive() && options.canControl() && data.canControl &&
            selection?.id === item.replyId && !pendingInterrupts.has(item.replyId),
          onConfirm: (_, held) => { if (held) void requestInterrupt(item.replyId); },
        });
        actions.append(interrupt);
      }
      if (options.closeAgent) {
        const close = button("d-ov-pop-action d-ov-pop-danger", t("js.subagent.close")); close.dataset.ovAction = "delete";
        close.addEventListener("click", () => options.closeAgent!(item.replyId, item.label, item.phase || item.status, close));
        actions.append(close);
      }
    }
    host.append(actions);
    syncInterruptBusy(item.replyId);
  }
  function outside(event: MouseEvent) {
    if (!pop || !(event.target instanceof Node)) return;
    if (pop.contains(event.target) || opener?.contains(event.target)) return;
    closePopover(false);
  }
  function popKey(event: KeyboardEvent) {
    if (event.key === "Escape" && pop) { event.preventDefault(); event.stopImmediatePropagation(); closePopover(); }
  }
  async function fetchData() {
    if (fetchTimer) { clearTimeout(fetchTimer); fetchTimer = undefined; }
    clearWarmTimer();
    if (!entered || !options.isActive() || document.hidden) return;
    if (request) { pendingRefresh = true; return; }
    pendingRefresh = false; urgentRefresh = false;
    const coldId = selectedColdId();
    if (coldId && coldId !== warmTargetId) { warmTargetId = coldId; warmAttempt = 0; warmRequested = false; }
    const requestedWarmId = coldId && !warmRequested ? coldId : "";
    const controller = new AbortController(); request = controller;
    const token = ++generation; lastFetch = Date.now();
    let canRetryWarm = false;
    try {
      const url = "/s/" + encodeURIComponent(options.rid) + "/board/overview-agents"
        + (requestedWarmId ? "?selected=" + encodeURIComponent(requestedWarmId) : "");
      const response = await fetch(url, {
        credentials: "same-origin", cache: "no-cache", signal: controller.signal,
        headers: etag ? { "If-None-Match": etag } : {},
      });
      if (token !== generation || !entered) return;
      if (response.status === 304) {
        if (requestedWarmId && requestedWarmId === warmTargetId) warmRequested = true;
        canRetryWarm = true;
        return;
      }
      if (!response.ok) return;
      if (requestedWarmId && requestedWarmId === warmTargetId) warmRequested = true;
      const payload = parseOverviewAgentsPayload(await response.json());
      if (token !== generation || !entered || !payload) return;
      data = payload; etag = response.headers.get("ETag") || ""; refreshRows();
      canRetryWarm = true;
    } catch { /* An old daemon or a cancelled session leaves ordinary Overview usable. */ }
    finally {
      if (token === generation) {
        request = null;
        const stillActive = entered && options.isActive() && !document.hidden;
        const nextCold = selectedColdId();
        if (!nextCold) resetWarmState();
        if (pendingRefresh && stillActive) {
          pendingRefresh = false;
          const immediate = urgentRefresh || (nextCold !== "" && !warmRequested);
          urgentRefresh = false;
          if (!fetchTimer) fetchTimer = setTimeout(fetchData, immediate ? 0 : Math.max(0, 1000 - (Date.now() - lastFetch)));
        } else if (canRetryWarm && stillActive && nextCold && nextCold === warmTargetId) {
          const delay = nextWarmDelayMs(warmAttempt++);
          if (delay !== null) warmTimer = setTimeout(() => { warmTimer = undefined; void fetchData(); }, delay);
        }
      }
    }
  }
  function notifyChanged() {
    if (!entered || !options.isActive() || document.hidden) return;
    if (request) { pendingRefresh = true; return; }
    if (!fetchTimer) fetchTimer = setTimeout(fetchData, Math.max(0, 1000 - (Date.now() - lastFetch)));
  }
  function visibility() {
    syncTicker();
    if (document.hidden) {
      request?.abort(); request = null; generation++; pendingRefresh = false; urgentRefresh = false;
      if (fetchTimer) clearTimeout(fetchTimer); fetchTimer = undefined; clearWarmTimer();
      cancelFit();
    } else {
      if (selectedColdId() && warmAttempt < WARM_MAX_POLLS) {
        if (fetchTimer) { clearTimeout(fetchTimer); fetchTimer = undefined; }
        void fetchData();
      } else {
        notifyChanged();
      }
      scheduleFit();
    }
  }
  function enter() {
    if (entered) return; entered = true;
    document.addEventListener("visibilitychange", visibility);
    document.addEventListener("ws:subagent-closed", notifyChanged);
    document.addEventListener("click", outside);
    document.addEventListener("keydown", popKey);
    window.addEventListener("resize", positionPopover);
    window.addEventListener("scroll", onWindowScroll, true);
    observed = options.getOverlay()?.list || null;
    if (typeof ResizeObserver !== "undefined" && observed) {
      resize = new ResizeObserver(scheduleFit); resize.observe(observed);
    }
    syncTicker(); refreshRows(); void fetchData();
  }
  function exit() {
    entered = false; generation++; request?.abort(); request = null; pendingRefresh = false; urgentRefresh = false;
    if (fetchTimer) clearTimeout(fetchTimer); fetchTimer = undefined;
    resetWarmState();
    if (ticker) clearInterval(ticker); ticker = undefined;
    cancelFit();
    resize?.disconnect(); resize = null; observed = null;
    document.removeEventListener("visibilitychange", visibility);
    document.removeEventListener("ws:subagent-closed", notifyChanged);
    document.removeEventListener("click", outside); document.removeEventListener("keydown", popKey);
    window.removeEventListener("resize", positionPopover); window.removeEventListener("scroll", onWindowScroll, true);
    closePopover(false); itemsByID.clear();
  }
  return {
    enter, refreshRows, notifyChanged,
    onLayoutMode(next: "side" | "inline", width: number) {
      const changed = mode !== next; const resized = gutterWidth !== width;
      if (changed || resized) cancelFit();
      mode = next; gutterWidth = width;
      if (changed) refreshRows(); else if (resized) scheduleFit();
    },
    hasOpenPopover: () => pop !== null, closePopover,
    exit,
    reset() { exit(); data = { owner: "", canControl: false, topics: {} }; etag = ""; lastFetch = 0; },
  };
}
