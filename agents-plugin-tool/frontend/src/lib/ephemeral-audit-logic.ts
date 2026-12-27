export type EphemeralStatus =
  | "queued"
  | "starting"
  | "resetting"
  | "running"
  | "succeeded"
  | "failed"
  | "timed_out"
  | "cancelled";

export interface EphemeralUsage {
  input?: number;
  output?: number;
  cache_read?: number;
  cache_write?: number;
}

export interface EphemeralFlags {
  redacted: boolean;
  truncated: boolean;
  rejected: boolean;
}

export interface EphemeralCallSummary {
  id: string;
  seq: number;
  status: EphemeralStatus | string;
  role: string;
  tier: string;
  session: string;
  harness: string;
  model: string;
  effort: string;
  mode: string;
  created_at: number;
  started_at: number | null;
  ended_at: number | null;
  usage: EphemeralUsage | null;
  error_code: string | null;
  flags: EphemeralFlags;
}

export interface EphemeralBody {
  text: string;
  original_bytes: number;
  truncated: boolean;
  redactions: number;
}

export interface EphemeralCallDetail extends EphemeralCallSummary {
  system_prompt: EphemeralBody | null;
  prompt: EphemeralBody | null;
  output: EphemeralBody | null;
  error: EphemeralBody | null;
  // Effective classifier decision before admission. Raw output may be rejected or truncated.
  router_verdict?: {
    route: string;
    confidence: string;
    mixed: boolean;
    override_reason?: ("mixed" | "non_high_confidence")[];
    route_reason?: string;
  };
}

export interface EphemeralCallList {
  rev: number;
  capacity: number;
  on_count: number;
  err_count: number;
  total_recorded: number;
  evicted_count: number;
  calls: EphemeralCallSummary[];
}

export type EphemeralFilter = "all" | "on" | "err";
export type EphemeralAuditTab = "prompt" | "system" | "output" | "meta";

export interface StatusMeta {
  code: string;
  cls: string;
  on: boolean;
  err: boolean;
}

export interface CallDurations {
  queueMs: number | null;
  execMs: number | null;
  displayMs: number | null;
}

export interface TruncationOmission {
  originalBytes: number;
  keptBytes: number;
  omittedBytes: number;
}

const utf8Encoder = new TextEncoder();

export function isOnStatus(status: string): boolean {
  return (
    status === "queued" ||
    status === "starting" ||
    status === "resetting" ||
    status === "running"
  );
}

export function isErrStatus(status: string): boolean {
  return status === "failed" || status === "timed_out";
}

export function statusMeta(status: string): StatusMeta {
  if (isOnStatus(status)) {
    return { code: "ON", cls: "ep-st-on", on: true, err: false };
  }
  if (status === "succeeded") {
    return { code: "OK", cls: "ep-st-ok", on: false, err: false };
  }
  if (status === "failed") {
    return { code: "ERR", cls: "ep-st-err", on: false, err: true };
  }
  if (status === "timed_out") {
    return { code: "T/O", cls: "ep-st-to", on: false, err: true };
  }
  if (status === "cancelled") {
    return { code: "CNCL", cls: "ep-st-cncl", on: false, err: false };
  }
  return {
    code: String(status || "?").toUpperCase(),
    cls: "ep-st-cncl",
    on: false,
    err: false,
  };
}

export function filterCalls(
  calls: readonly EphemeralCallSummary[],
  filter: EphemeralFilter,
): EphemeralCallSummary[] {
  if (filter === "on") {
    return calls.filter((c) => isOnStatus(c.status));
  }
  if (filter === "err") {
    return calls.filter((c) => isErrStatus(c.status));
  }
  return calls.slice();
}

export function computeDurations(
  call: Pick<EphemeralCallSummary, "created_at" | "started_at" | "ended_at">,
  nowMs: number,
): CallDurations {
  const created = call.created_at;
  const started = call.started_at;
  const ended = call.ended_at;
  if (typeof created !== "number" || !Number.isFinite(created)) {
    return { queueMs: null, execMs: null, displayMs: null };
  }
  if (typeof started === "number" && Number.isFinite(started)) {
    const queueMs = Math.max(0, started - created);
    const execEnd = typeof ended === "number" && Number.isFinite(ended) ? ended : nowMs;
    const execMs = Math.max(0, execEnd - started);
    return { queueMs, execMs, displayMs: execMs };
  }
  const queueEnd = typeof ended === "number" && Number.isFinite(ended) ? ended : nowMs;
  const queueMs = Math.max(0, queueEnd - created);
  return { queueMs, execMs: null, displayMs: queueMs };
}

export function formatDuration(ms: number | null | undefined): string {
  if (typeof ms !== "number" || !Number.isFinite(ms) || ms < 0) return "—";
  if (ms < 1000) return `${Math.round(ms)}ms`;
  return `${(ms / 1000).toFixed(1)}s`;
}

export function formatCompactToken(n: number | null | undefined): string {
  if (typeof n !== "number" || !Number.isFinite(n) || n < 0) return "—";
  if (n < 1000) return String(Math.round(n));
  return `${(n / 1000).toFixed(1)}k`;
}

export function hasUsageCounters(usage: EphemeralUsage | null | undefined): usage is EphemeralUsage {
  if (!usage) return false;
  return (
    typeof usage.input === "number" ||
    typeof usage.output === "number" ||
    typeof usage.cache_read === "number" ||
    typeof usage.cache_write === "number"
  );
}

export function formatTokensCell(usage: EphemeralUsage | null | undefined): string {
  if (!hasUsageCounters(usage)) return "—";
  const totalInput = (usage.input ?? 0) + (usage.cache_read ?? 0) + (usage.cache_write ?? 0);
  return `${formatCompactToken(totalInput)} / ${formatCompactToken(usage.output ?? 0)}`;
}

export function formatUsageMeta(
  usage: EphemeralUsage | null | undefined,
  naLabel = "N/A",
): string {
  if (!hasUsageCounters(usage)) return naLabel;
  const parts: string[] = [
    `in ${(usage.input ?? 0).toLocaleString("en-US")}`,
    `out ${(usage.output ?? 0).toLocaleString("en-US")}`,
  ];
  if (typeof usage.cache_read === "number" && usage.cache_read > 0) {
    parts.push(`cache_read ${usage.cache_read.toLocaleString("en-US")}`);
  }
  if (typeof usage.cache_write === "number" && usage.cache_write > 0) {
    parts.push(`cache_write ${usage.cache_write.toLocaleString("en-US")}`);
  }
  return parts.join(" · ");
}

export function formatClock(tsMs: number | null | undefined): string {
  if (typeof tsMs !== "number" || !Number.isFinite(tsMs) || tsMs <= 0) return "—";
  const d = new Date(tsMs);
  const pad = (v: number): string => (v < 10 ? `0${v}` : String(v));
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

export function formatBytes(n: number): string {
  if (typeof n !== "number" || !Number.isFinite(n) || n < 0) return "0 B";
  if (n < 1024) return `${Math.round(n)} B`;
  if (n < 1048576) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1048576).toFixed(1)} MB`;
}

export function utf8ByteLength(text: string): number {
  return utf8Encoder.encode(text).length;
}

export function truncationOmission(body: EphemeralBody | null | undefined): TruncationOmission | null {
  if (!body || !body.truncated) return null;
  const keptBytes = utf8ByteLength(body.text);
  const omittedBytes = Math.max(0, body.original_bytes - keptBytes);
  return {
    originalBytes: body.original_bytes,
    keptBytes,
    omittedBytes,
  };
}

export function truncationSplitLineIndex(lines: readonly string[], keptBytes: number): number {
  if (lines.length <= 1) return 0;
  const half = Math.floor(keptBytes / 2);
  let acc = 0;
  for (let i = 0; i < lines.length - 1; i++) {
    acc += utf8ByteLength(lines[i] ?? "") + 1;
    if (acc >= half) return i;
  }
  return Math.max(0, Math.floor((lines.length - 1) / 2));
}

export function formatModelEffort(model: string, effort: string): string {
  const m = model.trim();
  const e = effort.trim();
  if (m && e) return `${m} · ${e}`;
  return m || e || "—";
}

export function formatField(value: string | null | undefined): string {
  const s = typeof value === "string" ? value.trim() : "";
  return s || "—";
}

export function pickDefaultTab(detail: EphemeralCallDetail | null | undefined): EphemeralAuditTab {
  if (!detail) return "prompt";
  if (detail.status === "failed") {
    return detail.flags.rejected && detail.output && detail.output.text ? "output" : "meta";
  }
  if (detail.status === "timed_out" || detail.status === "cancelled") {
    return "meta";
  }
  if (detail.router_verdict || detail.output?.text) {
    return "output";
  }
  return "prompt";
}

export function formatModeLabel(mode: string): string {
  if (mode === "pure_one_shot") return "PureOneShot";
  if (mode === "bounded_rotation") return "BoundedRotation";
  return formatField(mode);
}
