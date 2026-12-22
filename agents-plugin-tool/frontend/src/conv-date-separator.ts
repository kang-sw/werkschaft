// Pure date-boundary logic for row-owned chat timeline date separators.
// The classic DOM lifecycle in dashboard-conversation.js calls
// WsConvDateSeparator.planDateHeaders with resident eligible rows; this module
// holds no DOM state. build.mjs bundles it as conv-date-separator-classic.mjs
// (global WsConvDateSeparator), loaded before dashboard-conversation.js.

export interface DateRowInput {
  key: string;
  /** Raw data-at attribute value (RFC3339 timestamp). */
  at?: unknown;
  /** Fallback numeric <time data-ms> attribute value in milliseconds. */
  timeMs?: unknown;
  /** Hidden rows neither emit a separator nor reset day continuity. */
  hidden?: boolean;
}

export interface DateHeaderPlan {
  key: string;
  ts: number;
  day: string;
  label: string;
}

/** Date-only Intl options: numeric year/day, long month, short weekday. No explicit timezone: the viewer's local calendar date and locale rule. */
export const DATE_ONLY_OPTIONS = Object.freeze({
  year: "numeric",
  month: "long",
  day: "numeric",
  weekday: "short",
} as const);

const MAX_DATE_MS = 8.64e15;

/** Accept a finite positive epoch-ms value in the ECMAScript Date range. */
export function validTimestamp(value: unknown): number | null {
  let ms: number;
  if (typeof value === "number") {
    ms = value;
  } else if (typeof value === "string") {
    const raw = value.trim();
    if (!raw) return null;
    if (/^-?\d+(?:\.\d+)?$/.test(raw)) ms = Number(raw);
    else ms = Date.parse(raw);
  } else {
    return null;
  }
  if (!Number.isFinite(ms) || ms <= 0 || Math.abs(ms) > MAX_DATE_MS) return null;
  return ms;
}

/** Parse a row's logical timestamp: data-at first, then <time data-ms>. Invalid values fail safe to null. */
export function parseTimestamp(dataAt: unknown, timeMs?: unknown): number | null {
  return validTimestamp(dataAt) ?? validTimestamp(timeMs);
}

/** Local calendar day key YYYY-MM-DD for an epoch-ms timestamp. */
export function localDayKey(ms: number): string {
  const date = new Date(ms);
  if (!Number.isFinite(date.getTime())) return "";
  const year = String(date.getFullYear()).padStart(4, "0");
  const month = String(date.getMonth() + 1).padStart(2, "0");
  const day = String(date.getDate()).padStart(2, "0");
  return year + "-" + month + "-" + day;
}

/**
 * Plan which rows own a visible date header, in resident row order.
 * Timestamp-less/invalid and hidden rows are skipped without resetting the
 * previous day; the first eligible row and each local-day transition emit one
 * header. Spacers are never passed here.
 */
export function planDateHeaders(
  rows: readonly DateRowInput[],
  format: (ms: number) => string,
): DateHeaderPlan[] {
  const out: DateHeaderPlan[] = [];
  let previousDay = "";
  for (const row of rows) {
    if (!row || row.hidden) continue;
    const ts = parseTimestamp(row.at, row.timeMs);
    if (ts === null) continue;
    const day = localDayKey(ts);
    if (!day || day === previousDay) continue;
    previousDay = day;
    const label = typeof format === "function" ? format(ts) : "";
    out.push({ key: String(row.key || ""), ts, day, label: String(label || "") });
  }
  return out;
}

export { VisibleNeighbors } from "./lib/conv-continuation.ts";
