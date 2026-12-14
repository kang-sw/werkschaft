export const CLAUDE_IMPORT_OPEN_EVENT = "ws:claude-import-open";
export const CLAUDE_IMPORT_PAGE_SIZE = 8;
export const CLAUDE_IMPORT_DEBOUNCE_MS = 180;
export const CLAUDE_IMPORT_POLL_INTERVAL_MS = 900;
export const CLAUDE_IMPORT_LARGE_BYTES = 5 * 1024 * 1024;

export const SESSION_ID_RE = /^[A-Za-z0-9_-]{8,128}$/;

export interface ClaudeImportLaunchSpec {
  root: string;
  harness: string;
  provider: string;
  model: string;
  effort: string;
  label: string;
  permission_level: string;
  permission_full_ack: boolean;
  approval_strategy: string;
  permission_mode: string;
  isolation: boolean;
  whiteboard_first: boolean;
  conversation_history: boolean;
  dashboard_control: boolean;
  tier_bundle: string;
  tier_bundle_tier?: string;
}

export interface ClaudeImportOpenDetail {
  root: string;
  launch: ClaudeImportLaunchSpec;
  targetLabel?: string;
  onOpenSession?: (sessionUrl: string, sessionId?: string) => void;
}

export interface ClaudeImportSessionItem {
  session_id: string;
  file_path: string;
  first_prompt: string;
  updated_at: string;
  size_bytes: number;
  large_transcript: boolean;
  cwd: string;
}

export interface ClaudeImportListResponse {
  workspace: string;
  source_dirs: string[];
  total: number;
  page: number;
  page_size: number;
  search_truncated?: boolean;
  items: ClaudeImportSessionItem[];
}

export interface ClaudeImportPreviewTurn {
  role: string;
  text: string;
  timestamp?: string;
}

export interface ClaudeImportPreviewResponse {
  session_id: string;
  file_path: string;
  size_bytes: number;
  preview_bytes: number;
  truncated_head: boolean;
  turns: ClaudeImportPreviewTurn[];
}

export interface ClaudeImportSummary {
  goal_and_context?: string;
  current_work?: string;
  decisions?: string[];
  files_and_artifacts?: string[];
  open_questions_or_next_steps?: string[];
  caveats?: string[];
}

export type ClaudeImportJobStatus = "running" | "done" | "failed" | "cancelled";
export type ClaudeImportJobStep = "preprocess" | "summarize" | "create_session" | "done";

export interface ClaudeImportJobResponse {
  job_id: string;
  status: ClaudeImportJobStatus | string;
  step: ClaudeImportJobStep | string;
  progress_pct: number;
  summary_preview?: ClaudeImportSummary;
  snapshot_paths?: string[];
  session_id?: string;
  session_url?: string;
  error?: string;
}

export type ClaudeImportSourceSelection =
  | { kind: "list"; session_id: string; file_path: string; item: ClaudeImportSessionItem }
  | { kind: "manual_path"; file_path: string; raw: string }
  | { kind: "manual_id"; session_id: string; raw: string };

export type ManualValidationResult =
  | { ok: true; kind: "session_id"; session_id: string }
  | { ok: true; kind: "file_path"; file_path: string }
  | { ok: false; reason: "empty" | "invalid" };

export type JobStepState = "pending" | "active" | "done" | "failed";

export interface JobStepView {
  key: ClaudeImportJobStep;
  state: JobStepState;
}

export type TranslateFn = (key: string, ...args: Array<string | number>) => string;

export interface TimerLike {
  setTimeout(fn: () => void, ms: number): unknown;
  clearTimeout(id: unknown): void;
}

const ORDERED_STEPS: readonly ClaudeImportJobStep[] = [
  "preprocess",
  "summarize",
  "create_session",
  "done",
];

function stripMatchingQuotes(value: string): string {
  if (value.length >= 2) {
    const first = value[0];
    const last = value[value.length - 1];
    if ((first === '"' && last === '"') || (first === "'" && last === "'")) {
      return value.slice(1, -1).trim();
    }
  }
  return value;
}

export function isAbsoluteJsonlPath(candidate: string): boolean {
  if (!candidate || !/\.jsonl$/i.test(candidate)) {
    return false;
  }
  if (/^\/[^/\0]/.test(candidate)) {
    return true;
  }
  if (/^[A-Za-z]:[\\/][^\\/\0]/.test(candidate)) {
    return true;
  }
  if (/^\\\\[^\\/\0]+[\\/][^\\/\0]+[\\/][^\\/\0]/.test(candidate)) {
    return true;
  }
  return false;
}

export function validateManualSource(raw: string): ManualValidationResult {
  const trimmed = stripMatchingQuotes(String(raw ?? "").trim());
  if (!trimmed) {
    return { ok: false, reason: "empty" };
  }
  if (SESSION_ID_RE.test(trimmed)) {
    return { ok: true, kind: "session_id", session_id: trimmed };
  }
  if (isAbsoluteJsonlPath(trimmed)) {
    return { ok: true, kind: "file_path", file_path: trimmed };
  }
  return { ok: false, reason: "invalid" };
}

export function extractSessionIdPrefix(sessionId: string): string {
  const clean = String(sessionId ?? "").trim();
  return clean.length > 8 ? clean.slice(0, 8) : clean;
}

export function formatByteSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) {
    return "0 B";
  }
  const units = ["B", "KiB", "MiB", "GiB"];
  let value = bytes;
  let idx = 0;
  while (value >= 1024 && idx < units.length - 1) {
    value /= 1024;
    idx += 1;
  }
  const unit = units[idx] ?? "B";
  if (idx === 0) {
    return `${Math.round(value)} ${unit}`;
  }
  return `${value >= 100 ? Math.round(value) : value.toFixed(1)} ${unit}`;
}

export function formatRelativeTime(iso: string, nowMs: number, translate: TranslateFn): string {
  const ts = Date.parse(iso);
  if (!Number.isFinite(ts)) {
    return "";
  }
  const diffSec = Math.max(0, Math.floor((nowMs - ts) / 1000));
  if (diffSec < 60) {
    return translate("js.claude_import.time_now");
  }
  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) {
    return translate("js.claude_import.time_min", diffMin);
  }
  const diffHour = Math.floor(diffMin / 60);
  if (diffHour < 24) {
    return translate("js.claude_import.time_hour", diffHour);
  }
  const diffDay = Math.floor(diffHour / 24);
  if (diffDay < 30) {
    return translate("js.claude_import.time_day", diffDay);
  }
  return new Date(ts).toISOString().slice(0, 10);
}

export function computeTotalPages(total: number, pageSize = CLAUDE_IMPORT_PAGE_SIZE): number {
  const safeSize = pageSize > 0 ? pageSize : CLAUDE_IMPORT_PAGE_SIZE;
  if (!Number.isFinite(total) || total <= 0) {
    return 1;
  }
  return Math.max(1, Math.ceil(total / safeSize));
}

export function clampPage(page: number, total: number, pageSize = CLAUDE_IMPORT_PAGE_SIZE): number {
  const pages = computeTotalPages(total, pageSize);
  if (!Number.isFinite(page) || page < 1) {
    return 1;
  }
  return Math.min(pages, Math.floor(page));
}

export function parseApiError(status: number, bodyText: string, fallback: string): string {
  const trimmed = String(bodyText ?? "").trim();
  if (trimmed) {
    if (trimmed.startsWith("{")) {
      try {
        const parsed = JSON.parse(trimmed) as Record<string, unknown>;
        if (typeof parsed.error === "string" && parsed.error.trim()) {
          return parsed.error.trim();
        }
        if (typeof parsed.message === "string" && parsed.message.trim()) {
          return parsed.message.trim();
        }
      } catch {
        // Fall through to trimmed text when body is not valid JSON.
      }
    }
    return trimmed;
  }
  return status > 0 ? `${fallback} (HTTP ${status})` : fallback;
}

export function isJobTerminal(status: string | undefined): boolean {
  return status === "done" || status === "failed" || status === "cancelled";
}

export function buildJobSteps(job: ClaudeImportJobResponse | null): {
  steps: JobStepView[];
  progressPct: number;
} {
  const status = job?.status ?? "running";
  const rawStep = job?.step ?? "preprocess";
  let stepIndex = ORDERED_STEPS.indexOf(rawStep as ClaudeImportJobStep);
  if (stepIndex < 0) {
    stepIndex = status === "done" ? ORDERED_STEPS.length - 1 : 0;
  }

  const steps: JobStepView[] = ORDERED_STEPS.map((key, idx) => {
    if (status === "done") {
      return { key, state: "done" };
    }
    if (status === "failed" || status === "cancelled") {
      if (idx < stepIndex) {
        return { key, state: "done" };
      }
      if (idx === stepIndex) {
        return { key, state: "failed" };
      }
      return { key, state: "pending" };
    }
    if (idx < stepIndex) {
      return { key, state: "done" };
    }
    if (idx === stepIndex) {
      return { key, state: "active" };
    }
    return { key, state: "pending" };
  });

  const rawPct = typeof job?.progress_pct === "number" && Number.isFinite(job.progress_pct)
    ? job.progress_pct
    : status === "done"
      ? 100
      : 10;
  const progressPct = Math.max(0, Math.min(100, Math.round(rawPct)));
  return { steps, progressPct };
}

export function buildTargetSummary(launch: ClaudeImportLaunchSpec, fallbackLabel?: string): string {
  const explicit = String(fallbackLabel ?? "").trim();
  if (explicit) {
    return explicit;
  }
  return [launch.harness, launch.model, launch.effort].filter(Boolean).join(" · ");
}

export function buildSessionsQuery(
  workspace: string,
  query: string,
  page: number,
  pageSize = CLAUDE_IMPORT_PAGE_SIZE,
): string {
  const params = new URLSearchParams();
  params.set("workspace", workspace);
  if (query.trim()) {
    params.set("q", query.trim());
  }
  params.set("page", String(Math.max(1, Math.floor(page))));
  params.set("page_size", String(pageSize > 0 ? pageSize : CLAUDE_IMPORT_PAGE_SIZE));
  return `/api/claude-import/sessions?${params.toString()}`;
}

export function buildPreviewQuery(
  source: ClaudeImportSourceSelection,
  workspace: string,
): string {
  const params = new URLSearchParams();
  if (source.kind === "list") {
    params.set("path", source.file_path);
  } else if (source.kind === "manual_path") {
    params.set("path", source.file_path);
  } else {
    params.set("session_id", source.session_id);
    if (workspace) {
      params.set("workspace", workspace);
    }
  }
  return `/api/claude-import/preview?${params.toString()}`;
}

export function buildJobRequestBody(
  source: ClaudeImportSourceSelection,
  launch: ClaudeImportLaunchSpec,
): {
  source: { file_path: string; session_id: string };
  launch: ClaudeImportLaunchSpec;
} {
  const wireSource =
    source.kind === "manual_id"
      ? { file_path: "", session_id: source.session_id }
      : { file_path: source.file_path, session_id: "" };
  const tierBundle = String(launch.tier_bundle ?? "");
  const tierBundleTier = String(launch.tier_bundle_tier ?? "").trim();
  const normalizedLaunch: ClaudeImportLaunchSpec = {
    root: String(launch.root ?? ""),
    harness: String(launch.harness ?? ""),
    provider: String(launch.provider ?? ""),
    model: String(launch.model ?? ""),
    effort: String(launch.effort ?? ""),
    label: String(launch.label ?? ""),
    permission_level: String(launch.permission_level ?? ""),
    permission_full_ack: Boolean(launch.permission_full_ack),
    approval_strategy: String(launch.approval_strategy ?? ""),
    permission_mode: String(launch.permission_mode ?? ""),
    isolation: Boolean(launch.isolation),
    whiteboard_first: Boolean(launch.whiteboard_first),
    conversation_history: Boolean(launch.conversation_history),
    dashboard_control: Boolean(launch.dashboard_control),
    tier_bundle: tierBundle,
  };
  if (tierBundle.trim() && tierBundleTier) {
    normalizedLaunch.tier_bundle_tier = tierBundleTier;
  }
  return {
    source: wireSource,
    launch: normalizedLaunch,
  };
}

export function createDebouncer(delayMs: number, timers?: TimerLike): {
  schedule: (fn: () => void) => void;
  cancel: () => void;
  pending: () => boolean;
} {
  const api: TimerLike = timers ?? {
    setTimeout: (fn, ms) => globalThis.setTimeout(fn, ms),
    clearTimeout: (id) => globalThis.clearTimeout(id as ReturnType<typeof setTimeout>),
  };
  let handle: unknown = null;
  let active = false;
  return {
    schedule(fn: () => void): void {
      if (active) {
        api.clearTimeout(handle);
      }
      active = true;
      handle = api.setTimeout(() => {
        active = false;
        handle = null;
        fn();
      }, delayMs);
    },
    cancel(): void {
      if (active) {
        api.clearTimeout(handle);
        active = false;
        handle = null;
      }
    },
    pending(): boolean {
      return active;
    },
  };
}
