// Hire approval model for the dashboard: queue ordering, expiry countdowns,
// approval-form prefill, request bodies, the root "can request sessions"
// toggle view, and arrival detection for toasts. Pure helpers with no DOM; the
// classic build (window.WsSessionHireModel) feeds dashboard-session-hire.js.

/** One pending proposal as GET /session-hire returns it (extra fields ignored). */
export interface Proposal {
  id: string;
  requester?: string;
  root?: string;
  reason?: string;
  recovery_context?: string;
  label?: string;
  harness?: string;
  model?: string;
  effort?: string;
  /** RFC 3339 text from the daemon, or epoch milliseconds. */
  created_at?: string | number;
  expires_at?: string | number;
}

/** Defaults the approval form falls back to (the new-session popover's). */
export interface Defaults {
  harness?: string;
  provider?: string;
  model?: string;
  effort?: string;
  /** Permission mode for the prefilled harness; claude falls back to auto. */
  permission_mode?: string;
  plugin_isolation?: string;
}

/** Approval form state; every field is the owner's to change. */
export interface Form {
  harness: string;
  provider: string;
  model: string;
  effort: string;
  label: string;
  permission_mode: string;
  plugin_isolation: string;
}

/** POST /session-hire/<id>/approve body (Go HireLaunch). */
export type HireLaunch = Form;

/** GET /s/<rid>/hiring reply. */
export interface HiringMeta {
  enabled?: boolean;
  hired?: boolean;
  locked?: string;
}

export interface ToggleView {
  checked: boolean;
  disabled: boolean;
  /** i18n key for the disabled reason, or "" when enabled. */
  reasonKey: string;
}

export interface Countdown {
  /** "mm:ss" remaining, "00:00" once expired; minutes grow past 59. */
  text: string;
  /** Under five minutes remain. */
  soon: boolean;
  expired: boolean;
  /** Whole remaining milliseconds, never negative. */
  ms: number;
}

export interface Pager {
  /** Clamped zero-based index, -1 when the queue is empty. */
  index: number;
  total: number;
  /** One-based position for display, 0 when empty. */
  position: number;
  hasPrev: boolean;
  hasNext: boolean;
}

export interface Changed {
  harness: boolean;
  model: boolean;
  effort: boolean;
  any: boolean;
}

const SOON_MS = 5 * 60 * 1000;
// Literal keys, so the locale key checks see every reason in use.
const LOCK_REASONS: Readonly<Record<string, string>> = Object.freeze({
  nested: "js.hire.root.lock.nested",
  hired: "js.hire.root.lock.hired",
  ended: "js.hire.root.lock.ended",
});
const LOCK_OTHER = "js.hire.root.lock.unknown";

function str(v: unknown): string {
  return typeof v === "string" ? v : "";
}

/** Epoch milliseconds of an RFC 3339 string or a number; NaN when unreadable. */
export function timeMs(v: unknown): number {
  if (typeof v === "number") return Number.isFinite(v) ? v : NaN;
  if (typeof v === "string" && v !== "") {
    if (/^\d+$/.test(v)) return Number(v);
    return Date.parse(v);
  }
  return NaN;
}

/** Oldest first by created_at; unreadable times sort last; ties by id. */
export function orderQueue<T extends Proposal>(list: readonly T[] | null | undefined): T[] {
  if (!Array.isArray(list)) return [];
  const rows = list.filter((p) => !!p && typeof p.id === "string" && p.id !== "");
  const key = (p: T) => {
    const t = timeMs(p.created_at);
    return Number.isNaN(t) ? Infinity : t;
  };
  return rows
    .map((p, i) => ({ p, i, t: key(p) }))
    .sort((a, b) => (a.t !== b.t ? (a.t < b.t ? -1 : 1) : a.p.id !== b.p.id ? (a.p.id < b.p.id ? -1 : 1) : a.i - b.i))
    .map((r) => r.p);
}

/** Remaining time until expiresAtMs as seen at nowMs. */
export function countdown(expiresAtMs: number, nowMs: number): Countdown {
  const left = Number.isFinite(expiresAtMs) && Number.isFinite(nowMs) ? Math.max(0, expiresAtMs - nowMs) : 0;
  const secs = Math.ceil(left / 1000);
  const mm = Math.floor(secs / 60);
  const ss = secs % 60;
  return {
    text: (mm < 10 ? "0" : "") + mm + ":" + (ss < 10 ? "0" : "") + ss,
    soon: left < SOON_MS,
    expired: left <= 0,
    ms: left,
  };
}

/**
 * Approval form prefilled from the request: its harness, model, effort, and
 * label win over the popover defaults; missing values fall back to claude,
 * empty model and effort (the harness's own), the harness's default
 * permission mode (claude auto, else "default"), and default plugin isolation.
 * A requested harness other than the defaults' drops the defaults' model,
 * effort, provider, and mode, which belong to another harness.
 */
export function prefill(p: Proposal | null | undefined, d?: Defaults | null): Form {
  const req = p || ({ id: "" } as Proposal);
  const def = d || {};
  const harness = str(req.harness) || str(def.harness) || "claude";
  const sameAsDefault = harness === (str(def.harness) || "claude");
  const pick = (own: unknown, fallback: unknown) => str(own) || (sameAsDefault ? str(fallback) : "");
  const mode = sameAsDefault ? str(def.permission_mode) : "";
  return {
    harness,
    provider: str(req.model) ? "" : sameAsDefault ? str(def.provider) : "",
    model: pick(req.model, def.model),
    effort: pick(req.effort, def.effort),
    label: str(req.label),
    permission_mode: mode || (harness === "claude" ? "auto" : "default"),
    plugin_isolation: str(def.plugin_isolation) === "isolated" ? "isolated" : "default",
  };
}

/** HireLaunch from the form as the owner left it: the owner's edits always win. */
export function launchBody(f: Partial<Form> | null | undefined): HireLaunch {
  const form = f || {};
  return {
    harness: str(form.harness) || "claude",
    provider: str(form.provider),
    model: str(form.model),
    effort: str(form.effort),
    label: str(form.label).trim(),
    permission_mode: str(form.permission_mode),
    plugin_isolation: str(form.plugin_isolation) === "isolated" ? "isolated" : "default",
  };
}

/** Reject body: the trimmed reason, "" when none was given. */
export function rejectBody(reason: unknown): { reason: string } {
  return { reason: str(reason).trim() };
}

/** Which requested fields the form no longer matches (only fields the request named). */
export function changedFromRequest(p: Proposal | null | undefined, f: Partial<Form> | null | undefined): Changed {
  const req = p || ({ id: "" } as Proposal);
  const form = f || {};
  const differs = (want: unknown, got: unknown) => str(want) !== "" && str(want) !== str(got);
  const harness = differs(req.harness, form.harness);
  const model = differs(req.model, form.model);
  const effort = differs(req.effort, form.effort);
  return { harness, model, effort, any: harness || model || effort };
}

/** Root toggle state: locked sessions (nested, hired, ended) cannot request sessions. */
export function toggleView(meta: HiringMeta | null | undefined): ToggleView {
  const m = meta || {};
  let lock = str(m.locked);
  if (!lock && m.hired === true) lock = "hired";
  if (lock) {
    return { checked: false, disabled: true, reasonKey: (Object.prototype.hasOwnProperty.call(LOCK_REASONS, lock) && LOCK_REASONS[lock]) || LOCK_OTHER };
  }
  return { checked: m.enabled === true, disabled: false, reasonKey: "" };
}

/**
 * Ids in currentIds not yet in seenIds, in currentIds order. The first load
 * reports nothing: requests already pending when the page opened are not news.
 */
export function newArrivals(seenIds: Iterable<string>, currentIds: Iterable<string>, firstLoad: boolean): string[] {
  if (firstLoad) return [];
  const seen = new Set(seenIds);
  const out: string[] = [];
  for (const id of currentIds) {
    if (id && !seen.has(id) && !out.includes(id)) out.push(id);
  }
  return out;
}

/** Number of distinct non-empty ids. */
export function distinctCount(ids: Iterable<string>): number {
  const set = new Set<string>();
  for (const id of ids) if (id) set.add(id);
  return set.size;
}

/** Pager state for index i in a queue of n. */
export function pager(i: number, n: number): Pager {
  const total = Math.max(0, Math.floor(Number.isFinite(n) ? n : 0));
  if (total === 0) return { index: -1, total: 0, position: 0, hasPrev: false, hasNext: false };
  const index = Math.min(total - 1, Math.max(0, Math.floor(Number.isFinite(i) ? i : 0)));
  return { index, total, position: index + 1, hasPrev: index > 0, hasNext: index < total - 1 };
}

/** Index of the oldest request from requester in an ordered queue, -1 when none. */
export function firstFrom(ordered: readonly Proposal[], requester: string): number {
  for (let i = 0; i < ordered.length; i++) {
    const p = ordered[i];
    if (p && p.requester === requester) return i;
  }
  return -1;
}

/** Single-line text cut to max characters with an ellipsis. */
export function snippet(text: unknown, max: number): string {
  const flat = str(text).split(/\s+/).filter(Boolean).join(" ");
  const chars = Array.from(flat);
  return chars.length <= max ? flat : chars.slice(0, Math.max(0, max - 1)).join("") + "…";
}
