// Event Simulator presets and custom-event checking.
//
// A preset is one click: it patches the simulator's ctx (so the script sees a
// consistent world, for example lead.phase with a lead:state_change) and
// dispatches its event, or, for the time-of-day presets, moves ctx.ui.clockMs
// to that local hour and runs one tick. Custom JSON goes through the same
// sanitizeEvent allowlist the live stage uses; explainEvent re-checks a
// rejected event field by field so the panel can name the reason.

import { UPDATE_SIM_PRESETS } from "./sm-update-presets.ts";
import { isEventKind, sanitizeEvent } from "../companion-state-machine/dto.ts";
import { EVENT_PAYLOAD_KEYS } from "../companion-state-machine/types.ts";
import type { BrainPhase, StateMachineEvent, StateMachineEventKind } from "../companion-state-machine/types.ts";
import type { CtxPatch } from "./sm-smoke.ts";

type Rec = { [key: string]: unknown };

export type SimPresetGroup = "lead" | "signals" | "ui" | "clock";

export type SimPreset = {
  id: string;
  /** i18n key of the button label. */
  label: string;
  group: SimPresetGroup;
  /** Literal technical preset label, independent of translation keys. */
  literalLabel?: boolean;
  event?: { kind: StateMachineEventKind; payload: Rec };
  ctx?: CtxPatch;
  /** Time-of-day presets: the local hour ctx.ui.clockMs moves to before one tick. */
  clockHour?: number;
};

export const SIM_TICK_MS = 250;

const lead = (id: string, label: string, kind: StateMachineEventKind, payload: Rec, ctx: CtxPatch): SimPreset =>
  ({ id, label, group: "lead", event: { kind, payload }, ctx });
const signal = (id: string, label: string, kind: StateMachineEventKind, payload: Rec, ctx: CtxPatch): SimPreset =>
  ({ id, label, group: "signals", event: { kind, payload }, ctx });
const ui = (id: string, label: string, kind: StateMachineEventKind, payload: Rec, ctx: CtxPatch): SimPreset =>
  ({ id, label, group: "ui", event: { kind, payload }, ctx });
const clock = (id: string, label: string, clockHour: number): SimPreset => ({ id, label, group: "clock", clockHour });

const inputPreset = (id: string, label: string, channel: "voice" | "typing", active: boolean, stage = "idle"): SimPreset => {
  const payload = channel === "voice"
    ? { active, stage, source: "browser", surface: "main-composer" }
    : { active, lastTypedMs: 0, source: "browser", surface: "main-composer" };
  return { id, label, literalLabel: true, group: "signals",
    event: { kind: channel === "voice" ? "user:voice_activity" : "user:typing_activity", payload },
    ctx: { input: { [channel]: payload }, ...(channel === "typing" ? { ui: { composerTyping: active } } : {}) } };
};
const brainPreset = (
  id: string, label: string, prev: BrainPhase, next: BrainPhase, runningSubagents = 0, runningExecJobs = 0,
): SimPreset => ({
  id, label, literalLabel: true, group: "signals",
  event: { kind: "brain:phase", payload: { prev, next, runningSubagents, runningExecJobs } },
  ctx: { brain: { phase: next, runningSubagents, runningExecJobs } },
});

export const SIM_PRESETS: readonly SimPreset[] = Object.freeze([
  lead("lead_thinking", "js.companion.rig_studio.author.sim.preset_thinking", "lead:state_change",
    { phase: "thinking", inactive: false }, { lead: { phase: "thinking" } }),
  lead("lead_tool", "js.companion.rig_studio.author.sim.preset_tool", "lead:tool_activity",
    { toolKind: "edit", runningSubagents: 0 }, { lead: { phase: "tool", lastToolKind: "edit" } }),
  lead("lead_replying", "js.companion.rig_studio.author.sim.preset_replying", "lead:state_change",
    { phase: "replying", inactive: false }, { lead: { phase: "replying" } }),
  lead("lead_idle", "js.companion.rig_studio.author.sim.preset_idle", "lead:state_change",
    { phase: "idle", inactive: false }, { lead: { phase: "idle" } }),
  lead("approval", "js.companion.rig_studio.author.sim.preset_approval", "lead:permission_wait",
    { openAsks: 1, pendingApprovals: 1 }, { lead: { phase: "permission", openAsks: 1 }, rail: { pendingApprovals: 1 } }),
  lead("error", "js.companion.rig_studio.author.sim.preset_error", "lead:error",
    { failures: 1 }, { lead: { phase: "error" }, rail: { failures: 1 } }),
  lead("turn_done", "js.companion.rig_studio.author.sim.preset_turn_done", "lead:turn_done",
    { phase: "idle" }, { lead: { phase: "idle", openAsks: 0 }, rail: { pendingApprovals: 0 } }),
  signal("subagent_spawn", "js.companion.rig_studio.author.sim.preset_subagent_spawn", "lead:tool_activity",
    { toolKind: "mcp", runningSubagents: 1 }, { lead: { phase: "tool", runningSubagents: 1, lastToolKind: "mcp" } }),
  signal("subagent_return", "js.companion.rig_studio.author.sim.preset_subagent_return", "lead:tool_activity",
    { toolKind: "mcp", runningSubagents: 0 }, { lead: { runningSubagents: 0 } }),
  signal("unread_mail", "js.companion.rig_studio.author.sim.preset_unread", "messenger:unread",
    { unreadCount: 1 }, { messenger: { unreadCount: 1 } }),
  signal("other_done", "js.companion.rig_studio.author.sim.preset_other_done", "rail:other_session",
    { pendingApprovals: 0, failures: 0, completions: 1, activeSessions: 2 }, { rail: { completions: 1, activeSessions: 2 } }),
  ui("scroll", "js.companion.rig_studio.author.sim.preset_scroll", "ui:scroll",
    { scrollVelocity: 40 }, { ui: { scrollVelocity: 40 } }),
  ui("hover", "js.companion.rig_studio.author.sim.preset_hover", "ui:pointer",
    { hover: "stage" }, { ui: { hover: "stage" } }),
  ui("window_mode", "js.companion.rig_studio.author.sim.preset_window", "ui:window_mode",
    { windowMode: "floating" }, { ui: { windowMode: "floating" } }),
  inputPreset("voice_on", "Voice On", "voice", true, "recording"),
  inputPreset("voice_transcribing", "Voice Transcribing", "voice", true, "transcribing"),
  inputPreset("voice_off", "Voice Off", "voice", false),
  inputPreset("typing_on", "Typing On", "typing", true),
  inputPreset("typing_off", "Typing Off", "typing", false),
  brainPreset("brain_working", "Brain Working", "idle", "working", 0, 0),
  brainPreset("brain_waiting_subagent", "Brain Waiting Subagent", "working", "waiting_subagent", 1, 0),
  brainPreset("brain_bg_job", "Brain BG Job", "working", "bg_job", 0, 1),
  brainPreset("brain_idle", "Brain Idle", "working", "idle", 0, 0),
  ...UPDATE_SIM_PRESETS,
  clock("morning", "js.companion.rig_studio.author.sim.preset_morning", 8),
  clock("afternoon", "js.companion.rig_studio.author.sim.preset_afternoon", 14),
  clock("evening", "js.companion.rig_studio.author.sim.preset_evening", 19),
  clock("night", "js.companion.rig_studio.author.sim.preset_night", 23),
].map(preset => Object.freeze(preset)));

export const SIM_GROUP_LABELS: { readonly [G in SimPresetGroup]: string } = {
  lead: "js.companion.rig_studio.author.sim.group_lead",
  signals: "js.companion.rig_studio.author.sim.group_signals",
  ui: "js.companion.rig_studio.author.sim.group_ui",
  clock: "js.companion.rig_studio.author.sim.group_clock",
};

/** The raw event a preset dispatches at atMs (sanitized by the host like any other). */
export function presetEvent(preset: SimPreset, atMs: number): { kind: StateMachineEventKind; atMs: number; payload: Rec } | null {
  if (!preset.event) return null;
  const payload = { ...preset.event.payload };
  if (preset.event.kind === "user:typing_activity") payload["lastTypedMs"] = atMs;
  return { kind: preset.event.kind, atMs, payload };
}

/** clockMs at hour:00 local time on the day of nowMs. */
export function clockAtHour(nowMs: number, hour: number): number {
  const day = new Date(nowMs);
  day.setHours(hour, 0, 0, 0);
  return day.getTime();
}

/** A reason the panel renders with studioText(key, ...args). */
export type SimReason = { key: string; args: string[] };

export type EventCheck =
  | { ok: true; event: StateMachineEvent; stripped: string[] }
  | { ok: false; reason: SimReason };

const reason = (key: string, ...args: string[]): EventCheck => ({ ok: false, reason: { key, args } });

function isRecord(value: unknown): value is Rec {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

/**
 * Checks a custom event exactly as the host will (sanitizeEvent) and, when
 * it is rejected, names the first failing rule. A missing atMs is stamped
 * with nowMs, like a live event; unlisted payload keys are reported as
 * stripped.
 */
export function explainEvent(raw: unknown, nowMs: number): EventCheck {
  if (!isRecord(raw)) return reason("js.companion.rig_studio.author.sim.reject_shape");
  const kind = raw["kind"];
  if (!isEventKind(kind)) return reason("js.companion.rig_studio.author.sim.reject_kind", String(kind));
  const candidate: Rec = { ...raw };
  if (!Object.hasOwn(raw, "atMs")) candidate["atMs"] = nowMs;
  const atMs = candidate["atMs"];
  if (typeof atMs !== "number" || !Number.isFinite(atMs)) return reason("js.companion.rig_studio.author.sim.reject_at");
  const payload = raw["payload"];
  if (payload !== undefined && !isRecord(payload)) return reason("js.companion.rig_studio.author.sim.reject_payload");
  const event = sanitizeEvent(candidate);
  if (!event) {
    for (const field of EVENT_PAYLOAD_KEYS[kind]) {
      if (!payload || !Object.hasOwn(payload, field)) continue;
      if (!sanitizeEvent({ kind, atMs: 0, payload: { [field]: payload[field] } })) {
        return reason("js.companion.rig_studio.author.sim.reject_field", field, kind);
      }
    }
    return reason("js.companion.rig_studio.author.sim.reject_other");
  }
  const allowed = new Set<string>(EVENT_PAYLOAD_KEYS[kind]);
  const stripped = payload ? Object.keys(payload).filter(key => !allowed.has(key)) : [];
  return { ok: true, event, stripped };
}

/** Parses the custom-event text area; a JSON syntax error is a rejection too. */
export function parseCustomEvent(text: string, nowMs: number): EventCheck {
  let raw: unknown;
  try {
    raw = JSON.parse(text);
  } catch (error) {
    return reason("js.companion.rig_studio.author.sim.reject_json", error instanceof Error ? error.message : String(error));
  }
  return explainEvent(raw, nowMs);
}
