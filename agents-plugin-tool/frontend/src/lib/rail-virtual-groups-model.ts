// Pure state and validation for the session rail's virtual groups view.
// DOM glue lives in ../rail-virtual-groups.ts; tests cover these rules without
// a browser.

export const VIRTUAL_VIEW_STORAGE_KEY = "ws.dashboard.railVirtualView";
export const VIRTUAL_HOLD_MS = 600;
export const VIRTUAL_GROUP_DELETE_HOLD_MS = 1000;
export const VIRTUAL_GROUP_NAME_MAX = 28;

export type VirtualRefusal =
  | ""
  | "unknown"
  | "ended"
  | "child"
  | "unadmitted"
  | "group"
  | "name"
  | "duplicate"
  | "confirm"
  | "invalid"
  | "retry"
  | "store"
  | "self"
  | "not_applied";

export function parseVirtualViewMode(raw: string | null | undefined): boolean {
  return raw === "on" || raw === "1" || raw === "true";
}

export function serializeVirtualViewMode(on: boolean): string {
  return on ? "on" : "off";
}

export function trimGroupName(raw: string): string {
  return raw.trim();
}

export function validGroupName(raw: string): boolean {
  const name = trimGroupName(raw);
  if (!name) return false;
  const length = Array.from(name).length;
  if (length > VIRTUAL_GROUP_NAME_MAX) return false;
  for (const ch of name) {
    const code = ch.codePointAt(0) ?? 0;
    if (code < 0x20 || code === 0x7f) return false;
  }
  return true;
}

export function validateGroupName(raw: string, existing: readonly string[], exceptName?: string): VirtualRefusal {
  const name = trimGroupName(raw);
  if (!validGroupName(name)) return "name";
  const folded = name.toLocaleLowerCase();
  for (const other of existing) {
    if (exceptName !== undefined && other === exceptName) continue;
    if (other.trim().toLocaleLowerCase() === folded) return "duplicate";
  }
  return "";
}

export interface OriginParts {
  folder: string;
  branch: string;
  tooltip: string;
}

export function originParts(folder: string, path: string, branch: string): OriginParts {
  const cleanFolder = folder || path.split(/[\\/]/).filter(Boolean).pop() || path;
  const cleanBranch = branch.trim();
  return {
    folder: cleanFolder,
    branch: cleanBranch,
    tooltip: cleanBranch ? `${path} | ${cleanBranch}` : path,
  };
}

export interface EligibilityInput {
  known: boolean;
  live: boolean;
  archived: boolean;
  child: boolean;
  workspaceAdmitted: boolean;
  worktreeAdmitted: boolean;
}

export function classifyAssignmentEligibility(input: EligibilityInput): VirtualRefusal {
  if (!input.known) return "unknown";
  if (input.child) return "child";
  if (!input.live || input.archived) return "ended";
  if (!input.workspaceAdmitted || !input.worktreeAdmitted) return "unadmitted";
  return "";
}

export function moveBeforeAfter(ids: readonly string[], id: string, ref: string, after: boolean): string[] {
  if (id === ref) return ids.slice();
  const without = ids.filter((x) => x !== id);
  const at = without.indexOf(ref);
  if (at < 0) return ids.slice();
  const next = without.slice();
  next.splice(after ? at + 1 : at, 0, id);
  return next;
}

export function groupOrderAfterMove(ids: readonly string[], id: string, ref: string, after: boolean): string[] {
  const next = moveBeforeAfter(ids, id, ref, after);
  return next.length === ids.length ? next : ids.slice();
}

export interface VirtualGroupRow {
  rid: string;
  groupId: string;
  position: number;
}

export interface VirtualGroupState {
  id: string;
  name: string;
  position: number;
}

export function orderGroups<T extends { id: string; position: number }>(groups: readonly T[]): T[] {
  return groups.slice().sort((a, b) => (a.position - b.position) || a.id.localeCompare(b.id));
}

export function orderMembers(rows: readonly VirtualGroupRow[]): VirtualGroupRow[] {
  return rows.slice().sort((a, b) => (a.position - b.position) || a.rid.localeCompare(b.rid));
}

export function groupRowsByGroup(groups: readonly VirtualGroupState[], rows: readonly VirtualGroupRow[]): Map<string, string[]> {
  const out = new Map<string, string[]>();
  for (const g of orderGroups(groups)) out.set(g.id, []);
  for (const row of orderMembers(rows)) {
    const list = out.get(row.groupId);
    if (list) list.push(row.rid);
  }
  return out;
}

export type HoldState = "idle" | "holding" | "ready" | "cancelled" | "confirmed";

export interface HoldSnapshot {
  state: HoldState;
  elapsed: number;
  progress: number;
}

export interface HoldTimers {
  now(): number;
  setTimeout(fn: () => void, ms: number): number;
  clearTimeout(id: number): void;
}

// VirtualHoldModel is the 600ms hold-to-return state machine. The DOM glue
// delegates pointer/keyboard gestures to WsHoldConfirm (which owns the same
// cancellation contract); this model pins the state/timing rules for tests.
export class VirtualHoldModel {
  readonly duration: number;
  private state: HoldState = "idle";
  private startedAt = 0;
  private timer = 0;
  private readonly timers: HoldTimers;

  constructor(timers: HoldTimers, duration = VIRTUAL_HOLD_MS) {
    this.timers = timers;
    this.duration = duration;
  }

  snapshot(): HoldSnapshot {
    if (this.state === "holding") {
      const elapsed = Math.max(0, Math.min(this.duration, this.timers.now() - this.startedAt));
      return { state: this.state, elapsed, progress: elapsed / this.duration };
    }
    if (this.state === "ready") return { state: this.state, elapsed: this.duration, progress: 1 };
    return { state: this.state, elapsed: 0, progress: 0 };
  }

  start(): boolean {
    if (this.state === "holding" || this.state === "ready") return false;
    this.clearTimer();
    this.state = "holding";
    this.startedAt = this.timers.now();
    this.timer = this.timers.setTimeout(() => {
      this.timer = 0;
      if (this.state === "holding") this.state = "ready";
    }, this.duration);
    return true;
  }

  release(): boolean {
    if (this.state !== "ready") {
      if (this.state === "holding") this.cancel();
      return false;
    }
    this.clearTimer();
    this.state = "confirmed";
    return true;
  }

  cancel(): void {
    if (this.state === "idle" || this.state === "confirmed") return;
    this.clearTimer();
    this.state = "cancelled";
  }

  reset(): void {
    this.clearTimer();
    this.state = "idle";
    this.startedAt = 0;
  }

  private clearTimer(): void {
    if (this.timer) {
      this.timers.clearTimeout(this.timer);
      this.timer = 0;
    }
  }
}
