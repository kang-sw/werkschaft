import { normalizeAlertCommand, commandStatus, type AlertCommand } from "./user-alert-command.ts";
// Pure model for the topbar alarm-history bell: parses GET /api/alerts/history,
// derives the trigger badge, filter counts and the unified row list the
// popover patches by key. No DOM, no clock: callers pass `now`.

export type TranslateFn = (key: string, ...args: string[]) => string;

export type AlertKind = "call_user" | "alarm_fired" | "alarm_cancelled";
export type Urgency = "normal" | "alarm";
export type Filter = "all" | "unread" | "alarm" | "scheduled";
export const FILTERS: readonly Filter[] = ["all", "unread", "alarm", "scheduled"];

export type HistoryEntry = {
  command?: AlertCommand;
  alert_id: string;
  kind: AlertKind;
  urgency: Urgency;
  reply_id: string;
  session_label: string;
  worktree: string;
  branch: string;
  topic: string;
  title: string;
  message: string;
  alarm_id: string;
  condition: string;
  reason: string;
  created_at: string;
  read_at: string;
  session_available: boolean;
};

export type ArmedAlarm = {
  id: string;
  reply_id: string;
  condition: string;
  created_at: string;
  session_label: string;
  worktree: string;
  branch: string;
  session_available: boolean;
};

export type HistoryPayload = {
  rev: number;
  entries: HistoryEntry[];
  total_unread: number;
  alarm_unread: number;
  armed: ArmedAlarm[];
  max_entries: number;
  retention_days: number;
};

export type BadgeState = "none" | "normal" | "alarm";

export type Badge = {
  state: BadgeState;
  count: number;
  text: string;
  armed: number;
};

export type RowTone = "normal" | "alarm" | "fired" | "cancelled" | "armed";

export type Row = {
  command?: AlertCommand;
  key: string;
  type: "entry" | "armed";
  id: string;
  replyId: string;
  kind: AlertKind | "armed";
  urgency: Urgency;
  tone: RowTone;
  title: string;
  preview: string;
  condition: string;
  label: string;
  session: string;
  place: string;
  placeTitle: string;
  topic: string;
  createdAt: string;
  time: number;
  unread: boolean;
  sessionAvailable: boolean;
};

const str = (v: unknown): string => (typeof v === "string" ? v : "");
const num = (v: unknown, fallback: number): number =>
  typeof v === "number" && Number.isFinite(v) && v >= 0 ? v : fallback;

function parseEntry(raw: unknown): HistoryEntry | null {
  if (!raw || typeof raw !== "object") return null;
  const o = raw as Record<string, unknown>;
  const alertID = str(o.alert_id);
  if (!alertID) return null;
  const kind = str(o.kind);
  return {
    alert_id: alertID,
    // An unknown future kind still renders, as a plain alert.
    kind: kind === "alarm_fired" || kind === "alarm_cancelled" ? kind : "call_user",
    urgency: o.urgency === "alarm" ? "alarm" : "normal",
    reply_id: str(o.reply_id),
    session_label: str(o.session_label),
    worktree: str(o.worktree),
    branch: str(o.branch),
    topic: str(o.topic),
    title: str(o.title),
    message: str(o.message),
    alarm_id: str(o.alarm_id),
    condition: str(o.condition),
    reason: str(o.reason),
    created_at: str(o.created_at),
    read_at: str(o.read_at),
    session_available: o.session_available === true,
    ...(normalizeAlertCommand(o.command) ? { command: normalizeAlertCommand(o.command)! } : {}),
  };
}

function parseArmed(raw: unknown): ArmedAlarm | null {
  if (!raw || typeof raw !== "object") return null;
  const o = raw as Record<string, unknown>;
  const id = str(o.id), replyID = str(o.reply_id);
  if (!id || !replyID) return null;
  return {
    id,
    reply_id: replyID,
    condition: str(o.condition),
    created_at: str(o.created_at),
    session_label: str(o.session_label),
    worktree: str(o.worktree),
    branch: str(o.branch),
    session_available: o.session_available === true,
  };
}

// parseHistory tolerates missing or extra fields; it rejects only a body that
// is not an object with an entries array.
export function parseHistory(raw: unknown): HistoryPayload | null {
  if (!raw || typeof raw !== "object") return null;
  const o = raw as Record<string, unknown>;
  if (!Array.isArray(o.entries)) return null;
  const entries = o.entries.map(parseEntry).filter((e): e is HistoryEntry => e !== null);
  const armed = Array.isArray(o.armed)
    ? o.armed.map(parseArmed).filter((a): a is ArmedAlarm => a !== null)
    : [];
  return {
    rev: num(o.rev, 0),
    entries,
    total_unread: num(o.total_unread, entries.filter((e) => !e.read_at).length),
    alarm_unread: num(o.alarm_unread, entries.filter((e) => !e.read_at && e.urgency === "alarm").length),
    armed,
    max_entries: num(o.max_entries, 200),
    retention_days: num(o.retention_days, 30),
  };
}

// recount derives the unread counters from the entries after a local
// (optimistic) change; the next GET replaces them with the server's.
export function recount(p: HistoryPayload): HistoryPayload {
  let total = 0, alarm = 0;
  for (const e of p.entries) {
    if (e.read_at) continue;
    total++;
    if (e.urgency === "alarm") alarm++;
  }
  return { ...p, total_unread: total, alarm_unread: alarm };
}

export function markRead(p: HistoryPayload, id: string | null, at: string): HistoryPayload {
  let changed = false;
  const entries = p.entries.map((e) => {
    if (e.read_at || (id !== null && e.alert_id !== id)) return e;
    changed = true;
    return { ...e, read_at: at };
  });
  return changed ? recount({ ...p, entries }) : p;
}

export function withoutArmed(p: HistoryPayload, replyID: string, id: string): HistoryPayload {
  const armed = p.armed.filter((a) => !(a.reply_id === replyID && a.id === id));
  return armed.length === p.armed.length ? p : { ...p, armed };
}

export function badge(p: HistoryPayload | null): Badge {
  if (!p) return { state: "none", count: 0, text: "", armed: 0 };
  const count = p.total_unread;
  return {
    state: count === 0 ? "none" : p.alarm_unread > 0 ? "alarm" : "normal",
    count,
    text: count === 0 ? "" : count > 99 ? "99+" : String(count),
    armed: p.armed.length,
  };
}

export function triggerLabel(p: HistoryPayload | null, t: TranslateFn): string {
  const parts = [t("js.alerthist.title")];
  if (p && p.total_unread > 0) parts.push(t("js.alerthist.trigger.unread", String(p.total_unread)));
  if (p && p.alarm_unread > 0) parts.push(t("js.alerthist.trigger.urgent", String(p.alarm_unread)));
  if (p && p.armed.length > 0) parts.push(t("js.alerthist.trigger.armed", String(p.armed.length)));
  return parts.join(" · ");
}

const scheduledKind = (k: AlertKind): boolean => k === "alarm_fired" || k === "alarm_cancelled";

export function entryMatches(e: HistoryEntry, f: Filter): boolean {
  switch (f) {
    case "unread":
      return !e.read_at;
    case "alarm":
      return e.urgency === "alarm";
    case "scheduled":
      return scheduledKind(e.kind);
    default:
      return true;
  }
}

// Armed alarms are listed under all and scheduled only: they are neither read
// state nor an urgency.
export const armedMatches = (f: Filter): boolean => f === "all" || f === "scheduled";

export function filterCounts(p: HistoryPayload | null): Record<Filter, number> {
  const out: Record<Filter, number> = { all: 0, unread: 0, alarm: 0, scheduled: 0 };
  if (!p) return out;
  for (const f of FILTERS) {
    out[f] = p.entries.filter((e) => entryMatches(e, f)).length + (armedMatches(f) ? p.armed.length : 0);
  }
  return out;
}

export function relativeTime(iso: string, now: number, t: TranslateFn): string {
  const at = Date.parse(iso);
  if (!Number.isFinite(at)) return "";
  const minutes = Math.floor(Math.max(0, now - at) / 60000);
  if (minutes < 1) return t("js.alerthist.time.now");
  if (minutes < 60) return t("js.alerthist.time.min", String(minutes));
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return t("js.alerthist.time.hour", String(hours));
  return t("js.alerthist.time.day", String(Math.floor(hours / 24)));
}

export function retentionHint(p: HistoryPayload | null, t: TranslateFn): string {
  return t("js.alerthist.retention", String(p ? p.max_entries : 200), String(p ? p.retention_days : 30));
}

function kindLabel(e: HistoryEntry, t: TranslateFn): string {
  if (e.kind === "alarm_fired") return t("js.alerthist.kind.fired");
  if (e.kind === "alarm_cancelled") {
    if (e.reason === "user") return t("js.alerthist.kind.cancelled_user");
    if (e.reason === "session_closed") return t("js.alerthist.kind.cancelled_session");
    return t("js.alerthist.kind.cancelled");
  }
  return e.urgency === "alarm" ? t("js.alerthist.kind.urgent") : t("js.alerthist.kind.normal");
}

function entryTitle(e: HistoryEntry, t: TranslateFn): string {
  // A cancellation carries no lead-written title (the server fills in the
  // session label, which the session chip already shows).
  if (e.kind === "alarm_cancelled") return t("js.alerthist.title.alarm_cancelled");
  if (e.title) return e.title;
  return e.kind === "alarm_fired" ? t("js.alerthist.title.alarm_fired") : t("js.alerthist.title.call_user");
}

function place(worktree: string, branch: string): { text: string; title: string } {
  if (worktree && branch) return { text: worktree + " / " + branch, title: worktree + " / " + branch };
  const v = worktree || branch;
  return { text: v, title: v };
}

function entryRow(e: HistoryEntry, t: TranslateFn): Row {
  const p = place(e.worktree, e.branch);
  const tone: RowTone =
    e.kind === "alarm_cancelled" ? "cancelled" : e.kind === "alarm_fired" ? (e.urgency === "alarm" ? "alarm" : "fired") : e.urgency;
  return {
    ...(e.command ? { command: e.command } : {}),
    key: "e:" + e.alert_id,
    type: "entry",
    id: e.alert_id,
    replyId: e.reply_id,
    kind: e.kind,
    urgency: e.urgency,
    tone,
    title: entryTitle(e, t),
    preview: e.message,
    condition: e.condition,
    label: kindLabel(e, t),
    session: e.session_label || e.reply_id,
    place: p.text,
    placeTitle: p.title,
    topic: e.topic,
    createdAt: e.created_at,
    time: Date.parse(e.created_at) || 0,
    unread: !e.read_at,
    sessionAvailable: e.session_available,
  };
}

function armedRow(a: ArmedAlarm, t: TranslateFn): Row {
  const p = place(a.worktree, a.branch);
  return {
    key: "a:" + a.reply_id + ":" + a.id,
    type: "armed",
    id: a.id,
    replyId: a.reply_id,
    kind: "armed",
    urgency: "normal",
    tone: "armed",
    title: t("js.alerthist.title.armed"),
    preview: "",
    condition: a.condition,
    label: t("js.alerthist.kind.armed"),
    session: a.session_label || a.reply_id,
    place: p.text,
    placeTitle: p.title,
    topic: "",
    createdAt: a.created_at,
    time: Date.parse(a.created_at) || 0,
    unread: false,
    sessionAvailable: a.session_available,
  };
}

// buildRows lists the filter's rows newest first; equal times keep the
// server's entry order (newest first) with armed alarms ahead.
export function buildRows(p: HistoryPayload | null, f: Filter, t: TranslateFn): Row[] {
  if (!p) return [];
  const rows: Row[] = [];
  if (armedMatches(f)) for (const a of p.armed) rows.push(armedRow(a, t));
  for (const e of p.entries) if (entryMatches(e, f)) rows.push(entryRow(e, t));
  return rows
    .map((row, i) => ({ row, i }))
    .sort((a, b) => b.row.time - a.row.time || a.i - b.i)
    .map((x) => x.row);
}

// rowSignature changes exactly when a row's rendered content changes, so the
// popover rewrites only those rows.
export function rowSignature(row: Row, timeText: string): string {
  return [
    row.tone, row.title, row.preview, row.condition, row.label, row.session, row.place,
    row.command ? commandStatus(row.command) : "", row.command?.exec_id ?? "", row.command?.revision ?? 0,
    row.topic, row.createdAt, timeText, row.unread ? "1" : "0", row.sessionAvailable ? "1" : "0",
  ].join("\u0001");
}
