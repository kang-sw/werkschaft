// Deterministic smoke sequence and dry-run runner for a pack's
// state-machine.js in Rig Studio.
//
// The same runner backs the Event Simulator's sequence table and the
// validation run Studio posts after every script update, so what the owner
// sees in the table is what the co-author reads as last_validation_error.
// SMOKE_SEQUENCE is fixed data: every StateMachineEvent kind once, plus timer
// ticks, at fixed atMs and with a fixed ctx clock, so two runs over the same
// script produce the same results across both legacy and update contracts.

import type { SandboxHost, SandboxResult, SandboxState, SandboxUpdateStep } from "../companion-state-machine/host.ts";
import type { CompanionIntent, MixerUpdate, StateMachineEventKind } from "../companion-state-machine/types.ts";

type Rec = { [key: string]: unknown };

/** Per-section ctx override; each named section is merged shallowly over the base ctx. */
export type CtxPatch = { lead?: Rec; rail?: Rec; ui?: Rec; messenger?: Rec; brain?: Rec; input?: Rec; alerts?: Rec; scenery?: Rec; pendingLaptopSwap?: boolean };

export type SequenceStep = {
  label: string;
  /** An event without atMs (the runner stamps it); absent for a tick step. */
  event?: { kind: StateMachineEventKind; payload: Rec };
  /** dtMs of a tick step. */
  tickMs?: number;
  ctx?: CtxPatch;
};

export type StepRow = {
  index: number;
  label: string;
  /** The event kind, or "tick". */
  kind: string;
  intent: CompanionIntent | null;
  mixer?: MixerUpdate | null;
  swapLaptop?: boolean;
  summary: string;
  durationMs: number;
  fallback: boolean;
  warnings: string[];
};

export type SequenceReport = { ok: boolean; rows: StepRow[]; errors: string[]; state: SandboxState };

/** What a sequence runs against: the sandbox host, or the built-in engine for a script-less pack. */
export type SimEngine = Pick<SandboxHost, "state" | "onDiagnostic" | "onEvent" | "tick">
  & Partial<Pick<SandboxHost, "contract" | "stepUpdate">>;

/** A fixed wall clock (2026-01-15 local 10:00) so ctx.ui.timeOfDay is the same each run. */
export const SMOKE_CLOCK_MS = new Date(2026, 0, 15, 10, 0, 0).getTime();
export const SMOKE_AT_START_MS = 1000;
export const SMOKE_AT_STEP_MS = 500;
export const SMOKE_UPDATE_DT_MS = 50;
export const SEQUENCE_ERRORS_MAX = 12;
export const SEQUENCE_ERROR_CHARS = 200;
export const SUMMARY_CHARS = 120;
/** The daemon's validation report cap (companionStateMachineReportCap). */
export const VALIDATION_MAX_BYTES = 16 * 1024;

const ev = (kind: StateMachineEventKind, payload: Rec, ctx?: CtxPatch): SequenceStep =>
  ({ label: kind, event: { kind, payload }, ...(ctx ? { ctx } : {}) });
const tick = (tickMs: number): SequenceStep => ({ label: "tick " + tickMs + " ms", tickMs });

/** Every StateMachineEvent kind once, in a lead-turn order, with ticks between beats. */
export const SMOKE_SEQUENCE: readonly SequenceStep[] = Object.freeze([
  ev("lead:state_change", { phase: "thinking", inactive: false }, { lead: { phase: "thinking" } }),
  tick(250),
  ev("lead:tool_activity", { toolKind: "edit", runningSubagents: 0 }, { lead: { phase: "tool", lastToolKind: "edit" } }),
  ev("lead:tool_activity", { toolKind: "mcp", runningSubagents: 1 }, { lead: { phase: "tool", runningSubagents: 1 } }),
  ev("lead:state_change", { phase: "replying", inactive: false }, { lead: { phase: "replying" } }),
  tick(250),
  ev("lead:permission_wait", { openAsks: 1, pendingApprovals: 1 }, { lead: { phase: "permission", openAsks: 1 }, rail: { pendingApprovals: 1 } }),
  ev("lead:error", { failures: 1 }, { lead: { phase: "error" }, rail: { failures: 1 } }),
  ev("lead:turn_done", { phase: "idle" }, { lead: { phase: "idle" } }),
  ev("rail:other_session", { pendingApprovals: 0, failures: 0, completions: 1, activeSessions: 2 }, { rail: { completions: 1, activeSessions: 2 } }),
  ev("messenger:unread", { unreadCount: 1 }, { messenger: { unreadCount: 1 } }),
  ev("messenger:open", {}, { messenger: { open: true } }),
  ev("messenger:read", { unreadCount: 0 }, { messenger: { unreadCount: 0 } }),
  ev("messenger:close", {}, { messenger: { open: false } }),
  ev("alert:fired", { urgency: "normal", activeCount: 1 }, { alerts: { activeCount: 1, activeAlarmCount: 0, urgentActive: false, lastUrgency: "normal" } }),
  ev("alert:dismissed", { activeCount: 0 }, { alerts: { activeCount: 0, activeAlarmCount: 0, urgentActive: false, lastUrgency: "normal" } }),
  ev("alarm:state", { armedCount: 1 }, { alerts: { activeCount: 0, activeAlarmCount: 1, urgentActive: false, lastUrgency: "alarm" } }),
  ev("ui:window_mode", { windowMode: "floating" }, { ui: { windowMode: "floating" } }),
  ev("ui:route_change", { routeKind: "convo" }, { ui: { routeKind: "convo" } }),
  ev("ui:focus_change", { focused: true }, { ui: { focused: true, visible: true, away: false } }),
  ev("ui:scroll", { scrollVelocity: 40 }, { ui: { scrollVelocity: 40 } }),
  ev("ui:pointer", { hover: "stage", action: "hover" }, { ui: { hover: "stage" } }),
  ev("ui:idle", { idleMs: 60_000 }),
  ev("brain:phase", { prev: "idle", next: "working", runningSubagents: 0, runningExecJobs: 0 },
    { brain: { phase: "working", runningSubagents: 0, runningExecJobs: 0 } }),
  ev("brain:state", { state: "work_start" }),
  ev("user:voice_activity", { active: true, stage: "recording", source: "browser", surface: "main-composer" },
    { input: { voice: { active: true, stage: "recording", source: "browser", surface: "main-composer" } } }),
  ev("user:typing_activity", { active: true, lastTypedMs: SMOKE_CLOCK_MS, source: "browser", surface: "main-composer" },
    { input: { typing: { active: true, lastTypedMs: SMOKE_CLOCK_MS, source: "browser", surface: "main-composer" } }, ui: { composerTyping: true } }),
  ev("user:message_send", { surface: "main-composer" }),
  ev("session:streaming", {}),
  ev("session:compacted", {}),
  ev("mail:sent", {}),
  ev("mail:received", {}),
  ev("daemon:reloaded", {}),
  ev("session:switch", { changed: true }, { pendingLaptopSwap: true }),
  ev("clip:mark", { clip: "idle", mark: "done", timeSec: 0.5 }),
  ev("timer:tick", { dtMs: 250 }),
  tick(250),
  tick(1000),
].map(step => Object.freeze(step)));

function isRecord(value: unknown): value is Rec {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

/** base with each patched section merged shallowly; other keys (catalog, rngSeed) pass through. */
export function mergeCtx(base: Rec, patch?: CtxPatch): Rec {
  const out: Rec = { ...base };
  for (const section of ["lead", "rail", "ui", "messenger", "brain", "input", "alerts", "scenery"] as const) {
    const extra = patch?.[section];
    if (extra) out[section] = { ...(isRecord(base[section]) ? base[section] : {}), ...extra };
  }
  if (patch?.pendingLaptopSwap !== undefined) out["pendingLaptopSwap"] = patch.pendingLaptopSwap;
  return out;
}

function clip(text: string, max: number): string {
  return text.length > max ? text.slice(0, max - 1) + "…" : text;
}

const SUMMARY_FIELDS = ["pose", "expression", "gesture", "gaze", "fx", "clip", "stage"] as const;

/** One-line, bounded description of an intent for tables and the validation report. */
export function summarizeIntent(intent: CompanionIntent | null): string {
  if (!intent) return "";
  const parts: string[] = [];
  if (intent.id) parts.push("#" + intent.id);
  for (const field of SUMMARY_FIELDS) if (intent[field] !== undefined) parts.push(field + "=" + intent[field]);
  if (intent.prop !== undefined) parts.push("prop=" + (typeof intent.prop === "string" ? intent.prop : intent.prop.id));
  if (intent.steps?.length) parts.push("steps=" + intent.steps.length);
  if (intent.durationMs !== undefined) parts.push(intent.durationMs + "ms");
  if (intent.priority !== undefined) parts.push("p" + intent.priority);
  if (intent.speech) parts.push(JSON.stringify(clip(intent.speech, 24)));
  return clip(parts.join(" ") || "{}", SUMMARY_CHARS);
}

/** One-line, bounded description of a declarative MixerUpdate for tables and logs. */
export function summarizeMixerUpdate(update: MixerUpdate | null | undefined, swapLaptop = false): string {
  if (!update) return swapLaptop ? "swapLaptop" : "";
  if ("fallback" in update) return swapLaptop ? "fallback swapLaptop" : "fallback";
  const parts: string[] = [];
  if (update.base === null) parts.push("base=null");
  else if (update.base) {
    let label = "base=" + update.base.clip;
    if (update.base.section) label += "#" + update.base.section;
    if (update.base.seq !== undefined) label += "@" + update.base.seq;
    parts.push(label);
  }
  if (update.overlays?.length) {
    parts.push("overlays=" + update.overlays.map(o => o.id + ":" + o.clip + (o.seq !== undefined ? "@" + o.seq : "")).join(","));
  }
  if (update.expression) parts.push("expr=" + update.expression);
  if (update.gaze) parts.push("gaze=" + update.gaze);
  if (update.spawns?.length) parts.push("spawns=" + update.spawns.length);
  if (swapLaptop) parts.push("swapLaptop");
  return clip(parts.join(" ") || "{}", SUMMARY_CHARS);
}

/**
 * Runs steps one at a time through host and reports each result. ok is false
 * when the host is not active at the start (an init failure), when any step
 * falls back (a protocol violation, a stall, three strikes), when a handler
 * throws, or when a call itself rejects. Supports both legacy (onEvent/tick)
 * and update (stepUpdate) contracts.
 */
export async function runSequence(host: SimEngine, steps: readonly SequenceStep[], baseCtx: Rec): Promise<SequenceReport> {
  const errors: string[] = [];
  const add = (text: string) => {
    if (errors.length < SEQUENCE_ERRORS_MAX) errors.push(clip(text, SEQUENCE_ERROR_CHARS));
  };
  let fellBack = false;
  const start = host.state();
  if (start.status === "fallback") {
    fellBack = true;
    add("init: " + start.reason);
  } else if (start.status !== "active") {
    add("init: the state machine is not running (" + start.status + ")");
  }
  const stop = host.onDiagnostic(diagnostic => {
    if (diagnostic.kind === "fallback" && !fellBack) {
      fellBack = true;
      add("fallback: " + diagnostic.message);
    } else if (diagnostic.kind === "strike" && diagnostic.message.startsWith("handler threw")) {
      add(diagnostic.message);
    }
  });
  const rows: StepRow[] = [];
  const isUpdate = host.contract?.() === "update";
  try {
    if (isUpdate && typeof host.stepUpdate !== "function") {
      add("update contract requires host.stepUpdate");
    } else if (isUpdate && host.stepUpdate) {
      let pendingSwap = false;
      let swapEpoch = 0;
      for (const [index, step] of steps.entries()) {
        const ctx = mergeCtx(baseCtx, step.ctx);
        const kind = step.event ? step.event.kind : "tick";
        if (step.event?.kind === "session:switch") {
          if (step.event.payload["changed"] === true) {
            pendingSwap = true;
            swapEpoch++;
          } else {
            pendingSwap = false;
          }
        }
        if (pendingSwap && step.ctx?.pendingLaptopSwap === undefined) ctx["pendingLaptopSwap"] = true;
        const dtMs = step.event ? SMOKE_UPDATE_DT_MS : (step.tickMs ?? SMOKE_UPDATE_DT_MS);
        const events = step.event
          ? [{ kind, atMs: SMOKE_AT_START_MS + index * SMOKE_AT_STEP_MS, payload: step.event.payload }]
          : [];
        let result: SandboxUpdateStep;
        let rejected = false;
        try {
          result = await host.stepUpdate(dtMs, events, ctx, pendingSwap ? swapEpoch : undefined);
        } catch (error) {
          rejected = true;
          add("step " + (index + 1) + " (" + kind + "): " + (error instanceof Error ? error.message : String(error)));
          result = { state: null, durationMs: 0, warnings: [], fallback: true, swapLaptop: false };
        }
        if (result.swapLaptop) pendingSwap = false;
        if (result.fallback && !fellBack && !rejected) {
          fellBack = true;
          add("step " + (index + 1) + " (" + kind + "): the state machine fell back");
        }
        rows.push({
          index: index + 1, label: step.label, kind, intent: null, mixer: result.state,
          swapLaptop: result.swapLaptop, summary: summarizeMixerUpdate(result.state, result.swapLaptop),
          durationMs: result.durationMs, fallback: result.fallback, warnings: [...result.warnings],
        });
      }
    } else {
      for (const [index, step] of steps.entries()) {
        const ctx = mergeCtx(baseCtx, step.ctx);
        const kind = step.event ? step.event.kind : "tick";
        let result: SandboxResult;
        let rejected = false;
        try {
          result = step.event
            ? await host.onEvent({ kind, atMs: SMOKE_AT_START_MS + index * SMOKE_AT_STEP_MS, payload: step.event.payload }, ctx)
            : await host.tick(step.tickMs ?? 0, ctx);
        } catch (error) {
          // The rejection is this step's error; the row still shows no opinion.
          rejected = true;
          add("step " + (index + 1) + " (" + kind + "): " + (error instanceof Error ? error.message : String(error)));
          result = { intent: null, durationMs: 0, warnings: [], fallback: true };
        }
        if (result.fallback && !fellBack && !rejected) {
          fellBack = true;
          add("step " + (index + 1) + " (" + kind + "): the state machine fell back");
        }
        rows.push({
          index: index + 1, label: step.label, kind, intent: result.intent, summary: summarizeIntent(result.intent),
          durationMs: result.durationMs, fallback: result.fallback, warnings: [...result.warnings],
        });
      }
    }
  } finally {
    stop();
  }
  const state = host.state();
  if (state.status === "fallback" && !fellBack) add("fallback: " + state.reason);
  return { ok: errors.length === 0, rows, errors, state };
}

export type ValidationStep = { kind: string; intent: string; durationMs: number; fallback: boolean };
/**
 * digest is the served script's X-Companion-Script-Digest. The daemon keys a
 * report on it, so a clip or pack.json save that only bumps the pack-wide rev
 * during the smoke run does not drop the report; without it the rev must match.
 */
export type ValidationPayload = {
  packId: string; etag: string; digest?: string; ok: boolean; steps: ValidationStep[]; errors: string[]; truncated?: boolean;
};

const byteLength = (value: unknown) => new TextEncoder().encode(JSON.stringify(value)).length;

/** The body of POST /api/companion/studio/state-machine-validation, at most VALIDATION_MAX_BYTES. */
export function validationPayload(packId: string, etag: string, report: SequenceReport, digest = ""): ValidationPayload {
  const payload: ValidationPayload = {
    packId, etag, ...(digest ? { digest } : {}), ok: report.ok,
    steps: report.rows.map(row => ({
      kind: row.kind, intent: clip(row.summary, SUMMARY_CHARS),
      durationMs: Math.round(row.durationMs * 100) / 100, fallback: row.fallback,
    })),
    errors: report.errors.slice(0, SEQUENCE_ERRORS_MAX).map(text => clip(text, SEQUENCE_ERROR_CHARS)),
  };
  while (byteLength(payload) > VALIDATION_MAX_BYTES && (payload.steps.length || payload.errors.length)) {
    payload.truncated = true;
    if (payload.steps.length) payload.steps.pop();
    else payload.errors.pop();
  }
  return payload;
}
