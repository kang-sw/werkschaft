import { parseAgentUsage } from "./agent-usage-line.ts";
import type { AgentUsage } from "./agent-usage-line.ts";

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

export interface OverlayRow { row: HTMLElement; gutter: HTMLElement; card: HTMLElement; topic: string | null }
export interface Overlay { panel: HTMLElement; scroll: HTMLElement; list: HTMLElement; rows: Map<string, OverlayRow> }
export interface FitEntry {
  strip: HTMLElement; summary: HTMLElement; more: HTMLElement;
  chips: HTMLElement[]; chipClones: HTMLElement[]; moreClone: HTMLElement;
}
export interface FitMeasurement { gen: number; host: HTMLElement; entries: FitEntry[] }
export interface FitPlan {
  entry: FitEntry; containerWidth: number; summaryWidth: number;
  pillWidths: number[]; moreWidth: number;
}
export interface AgentSelection { topic: string; id?: string; back: boolean }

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
export function t(key: string, ...args: unknown[]): string {
  const tr = typeof window === "undefined" ? undefined : (window as unknown as Translator).wsT;
  const value = tr?.(key, ...args);
  return value && value !== key ? value : interpolate(key, args);
}
export function wsTn(key: string, n: number, ...args: unknown[]): string {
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
    return activeMs + Math.max(0, nowMs - item.activityStartedAtMs);
  }
  // Hosted holding/idle rows without an open union segment stay frozen, even at zero.
  if (item.status === "holding" || item.status === "idle" ||
      status.tone === "holding" || status.tone === "idle" || status.tone === "compacting") {
    return activeMs;
  }
  // Native and legacy rows keep their own-turn or start fallback.
  const start = item.turnStartedAtMs || item.startedAtMs;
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

export function el<K extends keyof HTMLElementTagNameMap>(tag: K, cls: string, text?: string): HTMLElementTagNameMap[K] {
  const node = document.createElement(tag); node.className = cls;
  if (text !== undefined) node.textContent = text;
  return node;
}
export function button(cls: string, text?: string): HTMLButtonElement {
  const node = el("button", cls, text); node.type = "button"; return node;
}
export function dot(item: OverviewAgentItem): HTMLElement {
  const st = normalizeAgentStatus(item), node = el("span", "d-ov-status-dot");
  node.dataset.tone = st.tone; node.dataset.phase = item.phase || item.status;
  node.dataset.spinning = String(st.spinning); node.setAttribute("aria-hidden", "true");
  if (!st.active) node.textContent = st.tone === "failed" ? "×" : st.tone === "handed_off" ? "↗" : st.tone === "closed" ? "⊙" : "✓";
  return node;
}
export function modelLabel(item: OverviewAgentItem): string {
  return [item.harness, item.model, item.effort, item.tier].filter(Boolean).join(" · ");
}
export function gitLabel(git?: OverviewAgentGit): string {
  if (!git) return "";
  return [git.worktree || git.repo, git.branch,
    git.dirty != null ? t("js.overview.agents.dirty", git.dirty) : "",
    git.ahead ? "↑" + git.ahead : "", git.behind ? "↓" + git.behind : ""].filter(Boolean).join(" · ");
}
export function queueLabel(item: OverviewAgentItem): string {
  return [item.unreadMail ? wsTn("js.overview.agents.mail", item.unreadMail) : "",
    item.pendingReports ? wsTn("js.overview.agents.reports", item.pendingReports) : "",
    item.bgJobs ? wsTn("js.overview.agents.bg_jobs", item.bgJobs) : ""].filter(Boolean).join(" · ");
}
export function contextRing(pct: number): HTMLElement {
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

export const WARM_FAST_DELAYS_MS = [60, 150, 350, 800, 1500];
export const WARM_SLOW_DELAY_MS = 2000;
export const WARM_MAX_POLLS = 20;
export const FIT_OWNER = "overview-agents";
export const FIT_KEY = "fit";
export const POPOVER_KEY = "popover-position";

export function nextWarmDelayMs(attempt: number): number | null {
  if (attempt < 0 || attempt >= WARM_MAX_POLLS) return null;
  return attempt < WARM_FAST_DELAYS_MS.length ? WARM_FAST_DELAYS_MS[attempt]! : WARM_SLOW_DELAY_MS;
}
