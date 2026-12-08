// Agent Tree HUD background exec child badges: pure grouping, the 1-minute
// threshold clock, and the 24x24 badge and tooltip DOM. The classic HUD
// reconcile places the elements; this module never fetches or polls.

/** One row of GET /s/<rid>/exec/bg/jobs as the badges read it. */
export interface ExecJob {
  id: string;
  tool?: string;
  command?: string;
  state?: string;
  lock_state?: string;
  lock_profile?: string;
  lock_lane?: string;
  started_at?: number;
  enqueued_at?: number;
  owner_id?: string;
}

export type ExecKind = "shell" | "locked" | "ssh";
export type GroupState = "running" | "queued";

export interface ExecGroup {
  /** HUD registry id: x:<owner>|<kind>. */
  id: string;
  owner: string;
  kind: ExecKind;
  state: GroupState;
  /** Job ids, running first then newest first; ids[0] is the primary job. */
  ids: string[];
  jobs: ExecJob[];
}

/** Variadic translator, the dashboard's wsT. */
export type Translate = (key: string, ...args: string[]) => string;

export const THRESHOLD_MS = 60_000;
const KIND_ORDER: readonly ExecKind[] = ["shell", "locked", "ssh"];

/** Kind of a job; null when it names no tool. Unknown tools read as shell. */
export function execKind(job: ExecJob): ExecKind | null {
  const tool = job.tool || "";
  if (!tool) return null;
  if (tool !== "exec.locked") return "shell";
  return job.lock_profile ? "ssh" : "locked";
}

/** Only an explicit queued lock state is queued; any other live state runs. */
export function isQueued(job: ExecJob): boolean {
  return job.lock_state === "queued";
}

/** A job is live until its state leaves running. */
export function isLive(job: ExecJob): boolean {
  return job.state === "running";
}

/** Age in ms: queued jobs count from enqueued_at (else started_at). -1 when unknown. */
export function ageMs(job: ExecJob, now: number): number {
  const from = isQueued(job) ? job.enqueued_at || job.started_at : job.started_at;
  return from ? now - from : -1;
}

function rank(job: ExecJob): number {
  return isQueued(job) ? 1 : 0;
}

/** Visible groups: live jobs at least THRESHOLD_MS old, by (owner, kind). */
export function groupJobs(jobs: readonly ExecJob[], now: number): ExecGroup[] {
  const by = new Map<string, ExecGroup>();
  for (const job of jobs) {
    const kind = execKind(job), owner = job.owner_id || "";
    if (!kind || !owner || !job.id || !isLive(job) || ageMs(job, now) < THRESHOLD_MS) continue;
    const id = "x:" + owner + "|" + kind;
    let group = by.get(id);
    if (!group) {
      group = { id, owner, kind, state: "queued", ids: [], jobs: [] };
      by.set(id, group);
    }
    group.jobs.push(job);
  }
  const out = [...by.values()];
  for (const group of out) {
    group.jobs.sort((a, b) => rank(a) - rank(b) || (b.started_at || 0) - (a.started_at || 0) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
    group.ids = group.jobs.map((j) => j.id);
    group.state = group.jobs.some((j) => !isQueued(j)) ? "running" : "queued";
  }
  out.sort((a, b) => (a.owner < b.owner ? -1 : a.owner > b.owner ? 1 : KIND_ORDER.indexOf(a.kind) - KIND_ORDER.indexOf(b.kind)));
  return out;
}

/** Groups by owner id, keeping groupJobs order. */
export function byOwner(groups: readonly ExecGroup[]): Map<string, ExecGroup[]> {
  const map = new Map<string, ExecGroup[]>();
  for (const group of groups) {
    const list = map.get(group.owner);
    if (list) list.push(group);
    else map.set(group.owner, [group]);
  }
  return map;
}

/** Delay until the earliest live job crosses THRESHOLD_MS; -1 when none will. */
export function nextCrossingMs(jobs: readonly ExecJob[], now: number): number {
  let next = -1;
  for (const job of jobs) {
    if (!isLive(job) || !execKind(job) || !job.owner_id) continue;
    const age = ageMs(job, now);
    if (age < 0 || age >= THRESHOLD_MS) continue;
    const wait = THRESHOLD_MS - age;
    if (next < 0 || wait < next) next = wait;
  }
  return next;
}

/** Changes whenever any rendered badge would change. */
export function signature(groups: readonly ExecGroup[]): string {
  return groups.map((g) => g.id + ":" + g.state + ":" + g.ids.join(",")).join("|");
}

export function countText(n: number): string {
  return n >= 2 ? "×" + n : "";
}

// Literal keys keep every lookup visible to the translation key sweep.
const KIND_KEY: Record<ExecKind, string> = { shell: "js.hud.exec.kind.shell", locked: "js.hud.exec.kind.locked", ssh: "js.hud.exec.kind.ssh" };
const STATE_KEY: Record<GroupState, string> = { running: "js.hud.exec.running", queued: "js.hud.exec.queued" };

export function ariaLabel(group: ExecGroup, owner: string, t: Translate): string {
  return t("js.hud.exec.aria", owner, t(KIND_KEY[group.kind]), String(group.ids.length), t(STATE_KEY[group.state]));
}

export function fmtElapsed(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000)), m = Math.floor(s / 60), h = Math.floor(m / 60);
  const p = (n: number) => (n < 10 ? "0" : "") + n;
  return h ? h + ":" + p(m % 60) + ":" + p(s % 60) : m + ":" + p(s % 60);
}

export interface TooltipModel {
  title: string;
  state: GroupState;
  stateText: string;
  tools: string[];
  places: string[];
  cmds: { text: string; elapsed: string }[];
  more: string;
  hint: string;
}

const CMD_MAX = 3, CMD_CHARS = 60;

export function tooltipModel(group: ExecGroup, owner: string, now: number, t: Translate): TooltipModel {
  const n = group.ids.length, tools = new Set<string>(), places = new Set<string>();
  for (const job of group.jobs) {
    if (job.tool) tools.add(job.tool);
    if (group.kind === "shell") places.add(t("js.hud.exec.local"));
    else if (group.kind === "ssh" && job.lock_profile) places.add(job.lock_profile);
    else if (job.lock_lane) places.add(t("js.hud.exec.lane", job.lock_lane));
  }
  const cmds = group.jobs.slice(0, CMD_MAX).map((job) => {
    const raw = (job.command || job.tool || job.id).replace(/\s+/g, " ").trim();
    const age = ageMs(job, now);
    const elapsed = age < 0 ? "" : fmtElapsed(age);
    return { text: raw.length > CMD_CHARS ? raw.slice(0, CMD_CHARS - 1) + "…" : raw, elapsed: isQueued(job) && elapsed ? t(STATE_KEY.queued) + " " + elapsed : elapsed };
  });
  return {
    title: owner + " · " + t(KIND_KEY[group.kind]) + (n > 1 ? " " + countText(n) : ""),
    state: group.state,
    stateText: t(STATE_KEY[group.state]),
    tools: [...tools],
    places: [...places],
    cmds,
    more: n > CMD_MAX ? t("js.hud.exec.more", String(n - CMD_MAX)) : "",
    hint: n > 1 ? t("js.hud.exec.hint.group", String(n)) : t("js.hud.exec.hint.single"),
  };
}

const SVG_HEAD = '<svg class="xk-glyph" viewBox="0 0 14 14" aria-hidden="true">';
const GLYPH: Record<ExecKind, string> = {
  shell: SVG_HEAD +
    '<path d="M2.2 4.3 5.6 7 2.2 9.7" fill="none" stroke="currentColor" stroke-width="1.55" stroke-linecap="round" stroke-linejoin="round"/>' +
    '<rect class="xk-cur" x="7.2" y="9.1" width="4.4" height="1.5" rx="0.4" fill="currentColor"/></svg>',
  locked: SVG_HEAD +
    '<path d="M4.8 6.2V4.6a2.2 2.2 0 0 1 4.4 0v1.6" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"/>' +
    '<rect x="3.4" y="6.2" width="7.2" height="5.2" rx="1.35" fill="none" stroke="currentColor" stroke-width="1.4"/>' +
    '<rect class="xk-cur" x="6.25" y="7.9" width="1.5" height="1.8" rx="0.45" fill="currentColor"/></svg>',
  ssh: SVG_HEAD +
    '<path d="M1.8 4.4 4.7 7 1.8 9.6" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/>' +
    '<path d="M5.1 4.4 8 7 5.1 9.6" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/>' +
    '<circle class="xk-cur" cx="10.7" cy="7" r="1.2" fill="currentColor"/></svg>',
};
const QUEUED_RING = '<svg class="xk-qring" viewBox="0 0 24 24" aria-hidden="true"><rect x=".75" y=".75" width="22.5" height="22.5" rx="6.25" pathLength="80"/></svg>';

type BadgeButton = HTMLButtonElement & { wsXkKey?: string };

/**
 * Builds or updates one exec badge: .tree-node > .node-slot > button.hud-node.xk.
 * The glyph is rebuilt only when kind or queued-ness changes, so a running
 * cursor keeps its blink phase across list refreshes and count changes.
 */
export function renderBadge(doc: Document, wrap: HTMLElement | null, group: ExecGroup, owner: string, t: Translate): HTMLElement {
  let slot: HTMLElement, btn: BadgeButton;
  if (wrap && wrap.firstElementChild && wrap.firstElementChild.firstElementChild) {
    slot = wrap.firstElementChild as HTMLElement;
    btn = slot.firstElementChild as BadgeButton;
  } else {
    wrap = doc.createElement("div");
    wrap.className = "tree-node";
    slot = doc.createElement("div");
    slot.className = "node-slot";
    btn = doc.createElement("button") as BadgeButton;
    btn.type = "button";
    btn.className = "hud-node xk";
    slot.appendChild(btn);
    wrap.appendChild(slot);
  }
  const n = group.ids.length, count = countText(n), key = group.kind + "/" + group.state;
  setAttr(slot, "data-xk", group.kind);
  setAttr(slot, "data-xk-state", group.state);
  slot.classList.toggle("xk-stack", n > 1);
  setAttr(btn, "data-id", group.id);
  setAttr(btn, "data-kind", group.kind);
  setAttr(btn, "data-state", group.state);
  setAttr(btn, "aria-label", ariaLabel(group, owner, t));
  if (btn.wsXkKey !== key) {
    btn.wsXkKey = key;
    btn.textContent = "";
    btn.insertAdjacentHTML("beforeend", (group.state === "queued" ? QUEUED_RING : "") + GLYPH[group.kind]);
  }
  let badge = btn.querySelector<HTMLElement>(".xk-n");
  if (count) {
    if (!badge) {
      badge = doc.createElement("span");
      badge.className = "xk-n";
      badge.setAttribute("aria-hidden", "true");
      btn.appendChild(badge);
    }
    if (badge.textContent !== count) badge.textContent = count;
  } else if (badge) badge.remove();
  return wrap;
}

function setAttr(el: Element, name: string, value: string): void {
  if (el.getAttribute(name) !== value) el.setAttribute(name, value);
}

/** Fills the shared HUD tooltip for one group; the caller shows and positions it. */
export function fillTooltip(doc: Document, tt: HTMLElement, group: ExecGroup, owner: string, now: number, t: Translate): void {
  const m = tooltipModel(group, owner, now, t);
  const el = (tag: string, cls: string, text?: string) => {
    const e = doc.createElement(tag);
    e.className = cls;
    if (text !== undefined) e.textContent = text;
    return e;
  };
  tt.textContent = "";
  const head = el("div", "tt-head"), icon = el("span", "tt-xk");
  icon.setAttribute("data-xk", group.kind);
  icon.insertAdjacentHTML("beforeend", GLYPH[group.kind]);
  const pill = el("span", "tt-pill", m.stateText);
  pill.setAttribute("data-state", m.state);
  head.append(icon, el("span", "tt-title", m.title), pill);
  tt.appendChild(head);
  const meta = el("div", "tt-meta");
  for (const tool of m.tools) meta.appendChild(el("code", "", tool));
  if (m.places.length) meta.appendChild(el("span", "", m.places.join(" · ")));
  tt.appendChild(meta);
  const box = el("div", "tt-xcmds");
  for (const cmd of m.cmds) {
    const row = el("div", "tt-xcmd");
    row.append(el("span", "c", cmd.text), el("span", "e", cmd.elapsed));
    box.appendChild(row);
  }
  if (m.more) box.appendChild(el("div", "tt-meta", m.more));
  tt.appendChild(box);
  tt.appendChild(el("div", "tt-hint", m.hint));
}

export interface ControllerOptions {
  /** Called when the visible groups change. */
  onChange(groups: ExecGroup[]): void;
  /** Frame-aware page visibility; a hidden page holds no timer. */
  hidden(): boolean;
  now?(): number;
  setTimer?(fn: () => void, ms: number): unknown;
  clearTimer?(handle: unknown): void;
}

export interface Controller {
  setJobs(jobs: readonly ExecJob[]): void;
  /** Re-evaluates after a visibility change; cancels the timer while hidden. */
  sync(): void;
  groups(): ExecGroup[];
  reset(): void;
  /** Whether a threshold timer is pending (tests and diagnostics). */
  pending(): boolean;
}

/**
 * Holds the latest job list and one precision timeout for the earliest
 * 1-minute crossing, so badges appear on time without any polling.
 */
export function createController(opts: ControllerOptions): Controller {
  const now = opts.now || (() => Date.now());
  const setTimer = opts.setTimer || ((fn: () => void, ms: number) => setTimeout(fn, ms));
  const clearTimer = opts.clearTimer || ((h: unknown) => clearTimeout(h as ReturnType<typeof setTimeout>));
  let jobs: readonly ExecJob[] = [], groups: ExecGroup[] = [], sig = "", timer: unknown = null;
  const cancel = () => {
    if (timer !== null) clearTimer(timer);
    timer = null;
  };
  const evaluate = () => {
    cancel();
    const at = now();
    groups = groupJobs(jobs, at);
    if (!opts.hidden()) {
      const wait = nextCrossingMs(jobs, at);
      if (wait >= 0) timer = setTimer(() => { timer = null; evaluate(); }, Math.max(1, wait));
    }
    const next = signature(groups);
    if (next !== sig) {
      sig = next;
      opts.onChange(groups);
    }
  };
  return {
    setJobs(list) {
      jobs = list.slice();
      evaluate();
    },
    sync() {
      if (opts.hidden()) cancel();
      else evaluate();
    },
    groups: () => groups,
    reset() {
      cancel();
      jobs = [];
      groups = [];
      sig = "";
    },
    pending: () => timer !== null,
  };
}
