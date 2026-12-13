// Pure owner/subtree exec state shared by the classic dashboard consumers.
// Fetching, DOM work, retries and clocks belong to the adapters. Every ordinary
// update touches changed IDs and balanced indexes, never retained history.
import { OrderIndex, compareOrder } from "./lib/exec-hud-order.ts";
import type { Cost, OrderItem, Totals } from "./lib/exec-hud-order.ts";
export { RelativeAgeSchedule, nextRelativeAgeDeadline } from "./lib/exec-hud-age.ts";

export interface Job {
  id: string;
  state: string;
  origin?: string;
  tool?: string;
  command?: string;
  cwd?: string;
  error?: string;
  async?: boolean;
  exit_code?: number | null;
  signal?: number | null;
  started_at?: number;
  enqueued_at?: number;
  last_output_at?: number;
  ended_at?: number;
  written?: number;
  evicted?: number;
  stopped_by_user?: boolean;
  stop_notice?: string;
  owner_id?: string;
  owner_label?: string;
  owner_depth?: number;
  owner_path?: readonly string[];
  lock_outcome?: string;
  lock_state?: string;
  queue_position?: number;
  lock_lane?: string;
  lock_profile?: string;
  lock_eta?: string;
  lock_notice?: string;
  lock_exclusive?: boolean;
  lock_priority?: string;
  lock_job_breakaway?: boolean;
  /** Local first observation of an end lacking an authoritative timestamp. */
  seenEnded?: number;
}

export interface Aggregates {
  self_running: number;
  descendant_running: number;
  total_running: number;
  total_finished: number;
}
export interface Changes extends Aggregates {
  cursor: string;
  reset: boolean;
  upserts: readonly Job[];
  removed: readonly string[];
  can_control: boolean;
}
export interface FullList extends Partial<Aggregates> {
  jobs: readonly Job[];
  can_control?: boolean;
  rev?: number;
}
export type Scope = "owner" | "subtree";
export type Order = "list" | "peek" | "live" | "strip" | "quiet";
export interface Placement { id: string; before: string | null }
export interface Placements { drop: string[]; place: Placement[] }
export type DisplayState = "running" | "stopping" | "ok" | "failed" | "nostart" | "lost" | "stopped" | "timed_out";
export interface Issue {
  readonly serial: number;
  readonly epoch: number;
  readonly kind: "list" | "output" | "stop";
  readonly id?: string;
  readonly cursor: string;
  readonly legacy: boolean;
}
export interface Update {
  accepted: boolean;
  stable: boolean;
  reset: boolean;
  changed: string[];
  removed: string[];
  retry: boolean;
  fallback: boolean;
  absent: boolean;
}
export interface Strip {
  /** Only the bounded measurement prefix, never the full visible history. */
  jobs: Job[];
  total: number;
  quiet: number;
  folded: number;
  /** First folded row in display order (or first quiet row in quiet mode). */
  first?: Job;
  /** Aggregate chip representative: attention, then live, then first folded. */
  lead?: Job;
  worst: "fail" | "warn" | null;
  attention: number;
  /** Any visible running clock; the adapter may narrow this to drawn chips. */
  ticking: boolean;
  nextDeadline: number;
  changed: string[];
}
export interface Options {
  scope?: Scope;
  now?: () => number;
  dismissed?: readonly string[];
}

export const PIN_MS = 10_000;
export const FADE_MS = 12_000;
export const MAX_CHIPS = 12;

export function displayState(j: Job, stopping = false): DisplayState {
  if (j.state === "running") return stopping ? "stopping" : "running";
  if (j.state === "exited") return j.exit_code === 0 && j.signal == null ? "ok" : "failed";
  if (j.state === "failed") return "nostart";
  // The deadline of a local exec.shell/exec.run expired and its process tree was stopped.
  if (j.state === "timed_out") return "timed_out";
  return j.state === "stopped" || j.state === "lost" ? j.state : "failed";
}
export function attention(j: Job, stopping = false): boolean {
  const s = displayState(j, stopping);
  return s === "failed" || s === "timed_out" || s === "lost" || s === "nostart" || s === "stopping" ||
    (s === "stopped" && !!j.stopped_by_user && j.origin !== "user" && (j.stop_notice === "failed" || j.stop_notice === "closed"));
}
export function skipSyncAgent(j: Job, stopping = false): boolean {
  return j.state !== "running" && !attention(j, stopping) && j.origin !== "user" && !j.async;
}
function counts(): Aggregates {
  return { self_running: 0, descendant_running: 0, total_running: 0, total_finished: 0 };
}
function update(): Update {
  return { accepted: false, stable: true, reset: false, changed: [], removed: [], retry: false, fallback: false, absent: false };
}
function same(a: Job, b: Job): boolean {
  const keys = Object.keys(a) as (keyof Job)[];
  if (keys.length !== Object.keys(b).length) return false;
  return keys.every(k => k === "owner_path" ?
    a.owner_path?.length === b.owner_path?.length && (a.owner_path ?? []).every((v, i) => v === b.owner_path?.[i]) : a[k] === b[k]);
}
function copy(j: Job): Job { return { ...j, ...(j.owner_path ? { owner_path: [...j.owner_path] } : {}) }; }
const terminalKeys = ["state", "exit_code", "signal", "ended_at", "stopped_by_user", "stop_notice", "error"] as const;
const counterKeys = ["written", "last_output_at", "evicted"] as const;
function settledNotice(notice: string | undefined): boolean { return notice === "sent" || notice === "closed"; }
function noticeProgress(before: string | undefined, after: string | undefined): boolean {
  return !settledNotice(before) && settledNotice(after);
}

// Complete snapshots can prove ID reuse without a tombstone. Compare only
// immutable fields known on both rows; absent legacy metadata is not evidence.
const identityKeys = ["command", "tool", "origin", "owner_id", "cwd"] as const;
function differentLifetime(a: Job, b: Job, view: Job): boolean {
  if (identityKeys.some(k => !!a[k] && !!b[k] && a[k] !== b[k])) return true;
  // BindJob publishes StartedAt before permission and again before spawn.
  // A clock change alone cannot retire a live job. A verified terminal end
  // (including one proved by a stop/output read) can establish a later launch.
  const start = a.started_at ?? 0, end = view.ended_at ?? 0;
  return view.state !== "running" && start > 0 && end >= start && (b.started_at ?? 0) > end;
}
function knownLifetime(a: Job, b: Job): boolean {
  return !!a.command && a.command === b.command ||
    (a.started_at ?? 0) > 0 && a.started_at === b.started_at;
}

interface Overlay { job: Partial<Job>; serial: number }
interface Entry {
  base: Job;
  view: Job;
  overlay?: Overlay;
  // Only notice evidence uses request order across row snapshots. The rest of
  // a partial read still retires when an authoritative row lands.
  noticeSerial: number;
  stopping: boolean;
  seenEnded: number;
  deadline: number;
}
interface ReadBinding { entry: Entry; base: Job; epoch: number }

export class ExecHudModel {
  readonly scope: Scope;
  /** Stable null-prototype lookup, updated only at changed/removed keys. */
  readonly byId: Record<string, Job> = Object.create(null) as Record<string, Job>;
  cursor = "";
  legacy = false;
  canControl = false;
  aggregates = counts();
  rev = -1;
  private cost: Cost = { visits: 0, indexVisits: 0, sorts: 0 };
  private entries = new Map<string, Entry>();
  private orders: Record<Order, OrderIndex>;
  private deadlines: OrderIndex;
  private dismissed = new Set<string>();
  private clock: () => number;
  private epoch = 0;
  private serial = 0;
  private pendingList?: Issue;
  // Weak bindings avoid retaining deleted IDs or abandoned/finished requests.
  private reads = new WeakMap<Issue, ReadBinding>();
  constructor(options: Options = {}) {
    this.scope = options.scope ?? "owner";
    this.clock = options.now ?? Date.now;
    this.orders = { list: new OrderIndex(this.cost), peek: new OrderIndex(this.cost), live: new OrderIndex(this.cost), strip: new OrderIndex(this.cost), quiet: new OrderIndex(this.cost) };
    this.deadlines = new OrderIndex(this.cost);
    this.dismissed = new Set((options.dismissed ?? []).slice(-400));
  }
  get size(): number { return this.entries.size; }
  get(id: string): Job | undefined { this.cost.visits++; return this.byId[id]; }
  /** Admission metadata is optional on old servers; reject only known conflicts. */
  getAdmission(id: string, command: string, startedAt = 0): Job | undefined {
    const j = this.get(id);
    if (!j || (j.origin && j.origin !== "user") || (j.command && j.command !== command)) return undefined;
    if (startedAt > 0 && (j.started_at ?? 0) > 0 && j.started_at !== startedAt) return undefined;
    return j;
  }
  isStopping(id: string): boolean { return this.entries.get(id)?.stopping ?? false; }
  isDismissed(id: string): boolean { return this.dismissed.has(id); }
  stats(reset = false): Cost {
    const out = { ...this.cost };
    if (reset) this.cost.visits = this.cost.indexVisits = this.cost.sorts = 0;
    return out;
  }
  /** All explicit scope boundaries invalidate list, output and stop issues. */
  resetSession(): void {
    this.boundary();
    this.clear();
    this.dismissed.clear();
    this.legacy = false;
    this.canControl = false;
    this.rev = -1;
  }
  /** Keep the last complete view while requesting an inline full reset. */
  resetCursor(): void { this.boundary(); }
  private boundary(): void {
    this.epoch++;
    this.serial++;
    this.cursor = "";
    this.pendingList = undefined;
    this.reads = new WeakMap();
  }
  private clear(): void {
    this.entries.clear();
    for (const id of Object.keys(this.byId)) delete this.byId[id];
    for (const order of Object.values(this.orders)) order.clear();
    this.deadlines.clear();
    this.aggregates = counts();
  }
  issueList(): Issue {
    const token: Issue = { kind: "list", serial: ++this.serial, epoch: this.epoch, cursor: this.cursor, legacy: this.legacy };
    this.pendingList = token;
    return token;
  }
  listURL(sessionID: string, token: Issue): string {
    const root = "/s/" + encodeURIComponent(sessionID) + "/exec/" + (this.scope === "subtree" ? "bg/" : "");
    return root + (token.legacy ? "jobs" : "changes" + (token.cursor ? "?cursor=" + encodeURIComponent(token.cursor) : ""));
  }
  /** Consume 304 without a list pass; callers can still settle pending work. */
  applyList(token: Issue, status: number, body?: Changes | FullList | null): Update {
    const out = update();
    if (this.pendingList !== token || token.epoch !== this.epoch || token.cursor !== this.cursor) return out;
    this.pendingList = undefined;
    if (status === 404 && !token.legacy) { this.legacy = true; out.fallback = true; return out; }
    if (status === 401 || status === 403 || (status === 404 && token.legacy)) {
      out.removed = this.orders.list.keys();
      this.boundary();
      this.clear();
      this.canControl = false;
      out.absent = out.reset = true;
      out.stable = false;
      return out;
    }
    if (status === 304) { out.accepted = true; return out; }
    if (status !== 200 || !body) { out.retry = true; return out; }
    const full = token.legacy ? body as FullList : undefined;
    const delta = token.legacy ? undefined : body as Changes;
    if ((full && !Array.isArray(full.jobs)) || (delta && (!Array.isArray(delta.upserts) || !Array.isArray(delta.removed) || typeof delta.cursor !== "string"))) {
      out.retry = true; return out;
    }
    const reset = !!full || !!delta?.reset;
    if (delta && !reset && !token.cursor) { out.retry = true; return out; }
    const now = this.clock(), rows = full?.jobs ?? delta!.upserts;
    const changed = new Set<string>(), replaced = new Set<string>();
    const previous = reset && delta ? new Map(this.entries) : undefined;
    if (reset && delta) {
      // A new server epoch/generation may authorize same-ID jobs anew. The
      // reset itself is accepted, but all other previously issued reads lose.
      this.boundary();
      out.removed = this.orders.list.keys();
      this.clear();
      out.reset = true;
    }
    if (full) {
      // Legacy snapshots have no generation signal. Preserve terminal/read
      // dominance, and remove only rows absent from this complete snapshot.
      const ids = new Set(rows.map(j => j.id));
      for (const id of this.entries.keys()) if (!ids.has(id)) this.remove(id, out);
    }
    for (const id of delta?.removed ?? []) this.remove(id, out);
    for (const row of rows) {
      this.cost.visits++;
      if (!row || !row.id) continue;
      // Each scope holds one origin: the owner strip shows only the user's own
      // `!` jobs; agent jobs (sync or async) belong to the subtree monitor.
      if (row.origin !== (this.scope === "subtree" ? "agent" : "user")) { this.remove(row.id, out); continue; }
      // Detect reuse before either the old view or a read overlay can supply
      // terminal state, counters, dismissal or stop state to the replacement.
      const prior = previous?.get(row.id) ?? this.entries.get(row.id);
      if (reset && prior && differentLifetime(prior.base, row, prior.view)) {
        if (previous) { replaced.add(row.id); this.dismissed.delete(row.id); }
        else this.remove(row.id, out);
      } else if (previous && prior && (knownLifetime(prior.base, row) || prior.overlay)) {
        // Reset invalidates every old read, but a verified retained lifetime
        // keeps irreversible progress, including a read landing during this list.
        this.entries.set(row.id, prior);
        this.byId[row.id] = prior.view;
      }
      if (this.upsert(row, now, token.serial)) changed.add(row.id);
    }
    if (out.reset) {
      out.removed = out.removed.filter(id => !this.entries.has(id) || replaced.has(id));
      // Drop dismissal IDs removed by this reset; initial storage is bounded.
      for (const id of this.dismissed) if (!this.entries.has(id)) this.dismissed.delete(id);
    }
    this.canControl = !!body.can_control;
    if (full && typeof full.rev === "number") this.rev = full.rev;
    this.aggregates = delta ? {
      self_running: delta.self_running, descendant_running: delta.descendant_running,
      total_running: delta.total_running, total_finished: delta.total_finished,
    } : this.fullCounts(full!);
    if (delta) this.cursor = delta.cursor;
    out.accepted = true;
    out.changed = [...changed];
    out.stable = !out.reset && !out.changed.length && !out.removed.length;
    return out;
  }
  private fullCounts(full: FullList): Aggregates {
    const out = counts();
    for (const e of this.entries.values()) {
      this.cost.visits++;
      if (e.base.state === "running") {
        out.total_running++;
        if ((e.base.owner_depth ?? 0) > 0) out.descendant_running++;
        else out.self_running++;
      } else out.total_finished++;
    }
    for (const key of Object.keys(out) as (keyof Aggregates)[]) if (typeof full[key] === "number") out[key] = full[key];
    return out;
  }
  private remove(id: string, out: Update): void {
    if (!this.entries.delete(id)) return;
    this.cost.visits++;
    delete this.byId[id];
    this.dismissed.delete(id);
    for (const order of Object.values(this.orders)) order.delete(id);
    this.deadlines.delete(id);
    out.removed.push(id);
  }
  private upsert(row: Job, now: number, serial: number): boolean {
    let e = this.entries.get(row.id);
    if (!e) {
      const base = copy(row);
      e = { base, view: base, noticeSerial: serial, stopping: false, seenEnded: 0, deadline: 0 };
      this.entries.set(row.id, e);
    } else {
      const base = copy(row);
      // Issue order is not snapshot order. Within a retained lifetime terminal
      // state wins; all other list fields still apply before cursor commit.
      if (e.view.state !== "running" && base.state === "running") {
        for (const key of terminalKeys) {
          if (e.view[key] === undefined) delete base[key];
          else Object.assign(base, { [key]: e.view[key] });
        }
      }
      // An older GET must not take back a retry already shown in this tab.
      // Still consume all other fields and its cursor. A definitive outcome
      // can settle a newer pending retry even from an earlier-issued GET;
      // dropping it here could lose it permanently behind the consumed cursor.
      if (serial < e.noticeSerial && !noticeProgress(e.view.stop_notice, base.stop_notice)) {
        if (e.view.stop_notice === undefined) delete base.stop_notice;
        else base.stop_notice = e.view.stop_notice;
      }
      e.noticeSerial = Math.max(serial, e.noticeSerial);
      e.base = base;
      // Accepted rows own mutable metadata, including omitted lock fields.
      // Request issue order cannot tell which endpoint took its snapshot first.
      e.overlay = undefined;
    }
    return this.project(e, now);
  }
  issueRead(id: string, kind: "output" | "stop" = "output"): Issue | undefined {
    const e = this.entries.get(id);
    if (!e) return undefined;
    const token: Issue = { kind, id, serial: ++this.serial, epoch: this.epoch, cursor: this.cursor, legacy: this.legacy };
    this.reads.set(token, { entry: e, base: e.base, epoch: this.epoch });
    return token;
  }
  /** Check before adapter side effects (tail offsets, stop toasts or flags). */
  isCurrent(token: Issue | undefined): boolean {
    if (!token || token.epoch !== this.epoch) return false;
    if (token.kind === "list") return this.pendingList === token;
    const binding = this.reads.get(token);
    return !!binding && binding.epoch === this.epoch && binding.entry === this.entries.get(token.id ?? "");
  }
  finishRead(token: Issue | undefined): void { if (token) this.reads.delete(token); }
  /** Partial replies never create rows or replace authoritative list fields. */
  applyRead(token: Issue | undefined, patch?: Partial<Job> | null, complete = true): Update {
    const out = update();
    if (!token || !patch || !token.id || (patch.id && patch.id !== token.id)) return out;
    const binding = this.reads.get(token);
    if (complete) this.reads.delete(token);
    const e = this.entries.get(token.id);
    if (!binding || binding.epoch !== this.epoch || binding.entry !== e || !e) return out;
    this.cost.visits++;
    const old = e.view, incomingState = patch.state ?? old.state;
    const terminalWins = old.state === "running" && incomingState !== "running";
    const fresh = binding.base === e.base && token.serial >= (e.overlay?.serial ?? 0) &&
      !(old.state !== "running" && incomingState === "running");
    const { stop_notice: notice, ...fields } = patch;
    // Failed/pending are retryable, so overlapping answers use issue order
    // only for this field. Reads cannot undo definitive delivery; a later
    // authoritative list remains free to replace any notice (including sent).
    const noticeWins = Object.hasOwn(patch, "stop_notice") &&
      !(settledNotice(old.stop_notice) && !settledNotice(notice)) &&
      (terminalWins || token.serial >= e.noticeSerial || noticeProgress(old.stop_notice, notice));
    const job: Partial<Job> = { ...e.overlay?.job };
    if (fresh) Object.assign(job, fields);
    else {
      // A list upsert overtook this read, or a newer read already landed.
      // Only terminal/counter progress and independently ordered notice evidence
      // can cross that boundary. Keep streams bound to the retained lifetime.
      let progress = terminalWins || noticeWins;
      if (terminalWins) for (const key of terminalKeys) {
        if (key !== "stop_notice" && Object.hasOwn(patch, key)) Object.assign(job, { [key]: patch[key] });
      }
      for (const key of counterKeys) {
        if ((patch[key] ?? 0) > (old[key] ?? 0)) {
          job[key] = patch[key];
          progress = true;
        }
      }
      if (patch.async && !old.async) { job.async = true; progress = true; }
      if (!progress) return out;
    }
    if (noticeWins) {
      job.stop_notice = notice;
      e.noticeSerial = Math.max(token.serial, e.noticeSerial);
    }
    // Tree presentation comes only from the complete list snapshot. Output
    // reads may carry no tree fields, or fields from an older tree projection.
    delete job.owner_id; delete job.owner_label; delete job.owner_depth; delete job.owner_path;
    e.overlay = { job, serial: Math.max(token.serial, e.overlay?.serial ?? 0) };
    out.accepted = true;
    if (this.project(e, this.clock())) out.changed.push(token.id);
    out.stable = !out.changed.length;
    return out;
  }
  private project(e: Entry, now: number): boolean {
    const old = this.byId[e.base.id];
    const view: Job = { ...e.base, ...e.overlay?.job, id: e.base.id };
    // A later-issued output request can have taken an earlier running
    // snapshot than this list. A running overlay cannot mask a terminal base.
    const terminal = e.base.state !== "running" ? e.base : old?.state !== "running" ? old : undefined;
    if (view.state === "running" && terminal) {
      for (const key of terminalKeys) Object.assign(view, { [key]: terminal[key] });
    }
    // Output byte/activity counters are monotonic within a job lifetime.
    for (const key of counterKeys) {
      const n = Math.max(view[key] ?? 0, e.base[key] ?? 0, old?.[key] ?? 0);
      if (n || view[key] !== undefined) view[key] = n;
    }
    // Conversion to async is irreversible within this entry's lifetime.
    if (e.base.async || old?.async) view.async = true;
    if (view.state !== "running") {
      e.stopping = false;
      if (!view.ended_at && !e.seenEnded) e.seenEnded = now;
    }
    if (e.seenEnded) view.seenEnded = e.seenEnded;
    const changed = !old || !same(old, view);
    e.view = changed ? view : old;
    this.byId[view.id] = e.view;
    this.index(e, now);
    return changed;
  }
  private item(e: Entry, group: number, time: number): OrderItem {
    const s = displayState(e.view, e.stopping);
    return { id: e.view.id, group, time, attention: attention(e.view, e.stopping) ? 1 : 0,
      failures: s === "failed" || s === "timed_out" ? 1 : 0, warnings: s === "lost" || s === "nostart" ? 1 : 0,
      live: e.view.state === "running" ? 1 : 0, ticking: s === "running" ? 1 : 0 };
  }
  private index(e: Entry, now: number): void {
    const j = e.view, ended = j.state !== "running", start = j.started_at ?? 0;
    const end = j.ended_at || e.seenEnded || 0;
    this.orders.list.set(this.item(e, ended ? 1 : 0, -(ended ? j.ended_at ?? 0 : start)));
    if (!ended && j.origin === "agent") this.orders.live.set(this.item(e, 0, -start));
    else this.orders.live.delete(j.id);
    const eligible = !this.dismissed.has(j.id) && !skipSyncAgent(j, e.stopping);
    if (eligible) this.orders.peek.set(this.item(e, 0, start));
    else this.orders.peek.delete(j.id);
    // Strip: running jobs always lead (rank 0, oldest start first), so no
    // finished job can fold a live one away; ended attention jobs follow
    // (rank 1, newest end first) until dismissed. A normally ended job leaves
    // the strip at once: no pin, no fade, no quiet "ended N" history.
    const attn = attention(j, e.stopping);
    const visible = eligible && (!ended || attn);
    if (visible) {
      const rank = ended ? 1 : 0;
      this.orders.strip.set(this.item(e, rank, rank === 0 ? start : -end));
    } else this.orders.strip.delete(j.id);
    this.orders.quiet.delete(j.id);
    e.deadline = 0;
    this.deadlines.delete(j.id);
  }
  setStopping(id: string, stopping: boolean): string[] {
    const e = this.entries.get(id);
    if (!e || e.view.state !== "running" || e.stopping === stopping) return [];
    this.cost.visits++;
    e.stopping = stopping;
    this.index(e, this.clock());
    return [id];
  }
  dismiss(id: string, dismissed = true): string[] {
    const e = this.entries.get(id);
    if (!e || this.dismissed.has(id) === dismissed) return [];
    this.cost.visits++;
    if (dismissed) this.dismissed.add(id); else this.dismissed.delete(id);
    this.index(e, this.clock());
    return [id];
  }
  keys(order: Order = "list", offset = 0, limit?: number): string[] { return this.orders[order].keys(offset, limit); }
  jobs(order: Order = "list", offset = 0, limit?: number): Job[] {
    return this.keys(order, offset, limit).map(id => this.get(id)!);
  }
  neighbor(id: string, direction: number, order: Order = "list"): string | undefined { return this.orders[order].neighbor(id, direction); }
  /**
   * Patch only requested keys against an otherwise reconciled list. Drop first,
   * then replay place in order, ensuring/rebuilding each node before insertBefore.
   * Changed successors must move first even when already mounted. Lifetime
   * removals (including a reused ID) remain the adapter's separate cleanup.
   * When peek selection changes, request both the previous and new selected IDs.
   */
  placements(ids: readonly string[], order: "list" | "peek" = "list", selectedID = ""): Placements {
    const index = this.orders[order], out: Placements = { drop: [], place: [] };
    const selected = order === "peek" && selectedID && !index.has(selectedID) ? this.byId[selectedID] : undefined;
    const peekKey = (j: Job) => ({ id: j.id, group: 0, time: j.started_at ?? 0 });
    const pending = new Map<string, Placement>();
    for (const id of new Set(ids)) {
      this.cost.visits++;
      if (!index.has(id) && (!selected || selected.id !== id)) { out.drop.push(id); continue; }
      let before = selected?.id === id ? index.upperBound(peekKey(selected)) : index.successor(id);
      if (selected && selected.id !== id && compareOrder(peekKey(this.byId[id]!), peekKey(selected)) < 0 &&
          (!before || compareOrder(peekKey(selected), peekKey(this.byId[before]!)) < 0)) before = selected.id;
      pending.set(id, { id, before: before ?? null });
    }
    // Each key enters one iterative chain. Only changed successors are followed;
    // unchanged history is an indexed anchor, never traversed or sorted.
    for (const id of pending.keys()) {
      const chain: Placement[] = [];
      let next: string | null = id;
      while (next !== null) {
        const step = pending.get(next);
        if (!step) break;
        pending.delete(next);
        chain.push(step);
        next = step.before;
      }
      while (chain.length) out.place.push(chain.pop()!);
    }
    return out;
  }
  liveAgentJobs(): Job[] { return this.jobs("live"); }
  /** Explicit peek access may enumerate history; ordinary wakes need not. */
  peekJobs(selectedID = ""): Job[] {
    const jobs = this.jobs("peek"), selected = this.byId[selectedID];
    if (selected && !this.orders.peek.has(selectedID)) {
      this.cost.visits++;
      let lo = 0, hi = jobs.length;
      while (lo < hi) {
        const mid = (lo + hi) >>> 1, j = jobs[mid]!;
        this.cost.visits++;
        const cmp = (j.started_at ?? 0) - (selected.started_at ?? 0) || (j.id < selected.id ? -1 : 1);
        if (cmp < 0) lo = mid + 1; else hi = mid;
      }
      jobs.splice(lo, 0, selected);
    }
    return jobs;
  }
  advance(now = this.clock()): string[] {
    const changed: string[] = [];
    for (;;) {
      const id = this.deadlines.first();
      if (!id) break;
      const e = this.entries.get(id)!;
      if (e.deadline > now) break;
      this.cost.visits++;
      this.index(e, now);
      changed.push(id);
    }
    return changed;
  }
  nextDeadline(): number {
    const id = this.deadlines.first();
    return id ? this.entries.get(id)!.deadline : 0;
  }
  private foldedSummary(offset: number): { totals: Totals; lead?: Job; worst: "fail" | "warn" | null } {
    const order = this.orders.strip, totals = order.totals(offset);
    const id = order.first(offset, "attention") ?? order.first(offset, "live") ?? order.first(offset);
    return { totals, lead: id ? this.get(id) : undefined, worst: totals.failures ? "fail" : totals.warnings ? "warn" : null };
  }
  strip(now = this.clock(), limit = MAX_CHIPS, shown = 0): Strip {
    const changed = this.advance(now);
    const offset = Math.max(0, Math.floor(shown));
    const summary = this.foldedSummary(offset);
    const firstID = this.orders.strip.size ? this.orders.strip.first(offset) : this.orders.quiet.first();
    return { jobs: this.jobs("strip", 0, Math.min(MAX_CHIPS, Math.max(0, limit))), total: this.orders.strip.size,
      quiet: this.orders.quiet.size, folded: summary.totals.count, first: firstID ? this.get(firstID) : undefined, lead: summary.lead, worst: summary.worst,
      attention: summary.totals.attention, ticking: this.orders.strip.totals().ticking > 0,
      nextDeadline: this.nextDeadline(), changed };
  }
  /** Explicit tooltip access is lazy; quiet mode lists eligible ended history. */
  foldedJobs(shown = 0, limit = 6): Job[] {
    return this.orders.strip.size ? this.jobs("strip", shown, limit) : this.jobs("quiet", 0, limit);
  }
}

export function createModel(options: Options = {}): ExecHudModel { return new ExecHudModel(options); }
