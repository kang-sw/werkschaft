// Classic companion signal kinds -> StateMachineEvent translation.
//
// The classic stage fires string kinds into its scenario runner
// (dashboard-companion-stage-signals.js fire/receiveSignal; the kinds come
// from the session relay, the rail reader and the stage itself). This module
// turns one classic kind plus a few numeric snapshot inputs into the
// allowlisted event a state-machine script receives, and keeps the bounded
// counters that event payloads carry. It reads no prose, titles or tokens
// beyond classifying an ask token as an ask or an approval.

import { LEAD_PHASES, SCRIPT_PRIORITY_MAX, TOOL_KINDS } from "./types.ts";
import type { BuiltinScenarioTable, LeadPhase, StateMachineEvent, StateMachineEventKind, ToolKind } from "./types.ts";
import { count, MS_MAX } from "./dto.ts";

/**
 * One row per classic kind that has a state-machine event. `phase` is the
 * lead phase a lead:state_change / lead:turn_done carries; `delta` is the
 * counter change the kind applies.
 */
export type ClassicMapping = {
  event: StateMachineEventKind;
  phase?: LeadPhase;
  counter?: keyof ClassicCounters;
  delta?: 1 | -1;
};

/**
 * Classic kind -> event. Sources: dashboard-companion-relay.js activityEvents
 * (session.idle / thinking / tool / replying), archived() (session.celebrate,
 * session.error, mail.recv), agentNodes() (subagent.spawn / done), collect()
 * and the rail reader (ask.open, session.error, global.session_done), and the
 * stage's 45 s idle cadence (idle.long).
 */
export const CLASSIC_EVENT_MAP: { readonly [kind: string]: Readonly<ClassicMapping> } = {
  "session.replying": { event: "lead:state_change", phase: "replying" },
  "session.idle": { event: "lead:state_change", phase: "idle" },
  "session.thinking": { event: "lead:state_change", phase: "thinking" },
  "session.tool": { event: "lead:state_change", phase: "tool" },
  "session.celebrate": { event: "lead:turn_done", phase: "idle" },
  "ask.open": { event: "lead:permission_wait" },
  "session.error": { event: "lead:error", counter: "failures", delta: 1 },
  "subagent.spawn": { event: "lead:tool_activity", counter: "runningSubagents", delta: 1 },
  "subagent.done": { event: "lead:tool_activity", counter: "runningSubagents", delta: -1 },
  "mail.recv": { event: "messenger:unread", counter: "unreadCount", delta: 1 },
  "global.session_done": { event: "rail:other_session", counter: "completions", delta: 1 },
  "idle.long": { event: "ui:idle" },
};

/**
 * Known classic kinds with no state-machine event: they always go straight
 * to the classic runner. Any kind absent from CLASSIC_EVENT_MAP is
 * passthrough too.
 */
export const PASSTHROUGH_KINDS: ReadonlySet<string> = new Set([
  "mail.send", "session.compacted", "user.poke", "user.drag", "route.switch", "user.typing", "session.streaming",
]);

/**
 * Classic kinds whose built-in scenario outranks the script band
 * (priority > SCRIPT_PRIORITY_MAX): the classic runner always plays them
 * immediately; mapped ones are still forwarded to the script for state
 * tracking. Matches urgentClassicKinds(builtin scenarios).
 */
export const URGENT_CLASSIC_KINDS: ReadonlySet<string> = new Set([
  "ask.open", "session.error", "user.drag", "session.celebrate", "subagent.done", "mail.recv",
]);

/** Kinds a scenario table binds to scenarios above the script band. */
export function urgentClassicKinds(table: BuiltinScenarioTable): Set<string> {
  const out = new Set<string>();
  for (const id of Object.keys(table)) {
    const data = table[id];
    if (!data || data.disabled || !((data.priority ?? 0) > SCRIPT_PRIORITY_MAX)) continue;
    for (const kind of Array.isArray(data.on) ? data.on : [data.on]) if (kind) out.add(kind);
  }
  return out;
}

/** True when the classic runner plays this kind itself, ahead of any script intent. */
export function isUrgentClassicKind(kind: string): boolean {
  return URGENT_CLASSIC_KINDS.has(kind);
}

export type ClassicCounters = {
  runningSubagents: number;
  unreadCount: number;
  completions: number;
  failures: number;
  openAsks: number;
  pendingApprovals: number;
};

/**
 * Snapshot inputs a classic kind may carry. Numbers only, except `token`,
 * which classifies an ask.open as an ask (ask:...) or an approval (perm:...)
 * and never leaves the translator.
 */
export type ClassicInput = {
  idleMs?: number;
  inactive?: boolean;
  toolKind?: string;
  activeSessions?: number;
  token?: string;
};

export type ClassicTranslator = {
  /** The event for a classic kind, or null for a passthrough / unknown kind. */
  translate(kind: string, atMs: number, input?: ClassicInput): StateMachineEvent | null;
  /** Overwrites counters from an authoritative snapshot (missing fields stay). */
  sync(snapshot: Partial<ClassicCounters>): void;
  counters(): ClassicCounters;
  reset(): void;
};

function zero(): ClassicCounters {
  return { runningSubagents: 0, unreadCount: 0, completions: 0, failures: 0, openAsks: 0, pendingApprovals: 0 };
}

function toolKind(value: unknown, fallback: ToolKind): ToolKind {
  return typeof value === "string" && (TOOL_KINDS as readonly string[]).includes(value) ? value as ToolKind : fallback;
}

function phase(value: LeadPhase | undefined): LeadPhase {
  return value && LEAD_PHASES.includes(value) ? value : "idle";
}

/**
 * Reads authoritative counter values (the stage's unread count, the rail's
 * open asks and approvals). A finite field it returns replaces the internal
 * tally on every translate()/counters() call, so it can fall back to 0; the
 * translator never bumps a sourced counter itself.
 */
export type ClassicCounterSource = () => Partial<ClassicCounters> | null | undefined;

export function createClassicTranslator(source?: ClassicCounterSource): ClassicTranslator {
  let state = zero();
  let activeSessions = 0;
  let sourced = new Set<keyof ClassicCounters>();

  function pull(): void {
    sourced = new Set();
    let snap: Partial<ClassicCounters> | null | undefined;
    try { snap = source?.(); } catch { snap = null; }
    if (!snap || typeof snap !== "object") return;
    for (const key of Object.keys(state) as (keyof ClassicCounters)[]) {
      const value = snap[key];
      if (typeof value !== "number" || !Number.isFinite(value)) continue;
      state[key] = count(value);
      sourced.add(key);
    }
  }

  function bump(counter: keyof ClassicCounters, delta: number): void {
    state[counter] = count(state[counter] + delta);
  }

  // An arrival signal can precede the authoritative read that reflects it:
  // a sourced counter announced by its own event is at least 1.
  function arrive(counter: keyof ClassicCounters): void {
    if (sourced.has(counter)) state[counter] = Math.max(state[counter], 1);
    else bump(counter, 1);
  }

  function translate(kind: string, atMs: number, input: ClassicInput = {}): StateMachineEvent | null {
    if (typeof kind !== "string" || !Object.hasOwn(CLASSIC_EVENT_MAP, kind)) return null;
    const row = CLASSIC_EVENT_MAP[kind]!;
    const at = Number.isFinite(atMs) ? atMs : 0;
    pull();
    if (input.activeSessions !== undefined) activeSessions = count(input.activeSessions);
    if (row.counter && row.delta) {
      if (row.event === "messenger:unread") arrive(row.counter);
      else if (!sourced.has(row.counter)) bump(row.counter, row.delta);
    }
    switch (row.event) {
      case "lead:state_change":
        return { kind: row.event, atMs: at, payload: { phase: phase(row.phase), inactive: input.inactive === true } };
      case "lead:turn_done":
        return { kind: row.event, atMs: at, payload: { phase: phase(row.phase) } };
      case "lead:permission_wait":
        arrive(typeof input.token === "string" && input.token.startsWith("perm:") ? "pendingApprovals" : "openAsks");
        return { kind: row.event, atMs: at, payload: { openAsks: state.openAsks, pendingApprovals: state.pendingApprovals } };
      case "lead:error":
        return { kind: row.event, atMs: at, payload: { failures: state.failures } };
      case "lead:tool_activity":
        return { kind: row.event, atMs: at, payload: { toolKind: toolKind(input.toolKind, "other"), runningSubagents: state.runningSubagents } };
      case "messenger:unread":
        return { kind: row.event, atMs: at, payload: { unreadCount: state.unreadCount } };
      case "rail:other_session":
        return {
          kind: row.event, atMs: at,
          payload: { pendingApprovals: state.pendingApprovals, failures: state.failures, completions: state.completions, activeSessions },
        };
      case "ui:idle": {
        const idle = input.idleMs;
        const idleMs = typeof idle === "number" && Number.isFinite(idle) ? Math.min(MS_MAX, Math.max(0, Math.floor(idle))) : 0;
        return { kind: row.event, atMs: at, payload: { idleMs } };
      }
      default:
        return null;
    }
  }

  return {
    translate,
    sync(snapshot) {
      for (const key of Object.keys(state) as (keyof ClassicCounters)[]) {
        if (snapshot[key] !== undefined) state[key] = count(snapshot[key]);
      }
    },
    counters() { pull(); return { ...state }; },
    reset() { state = zero(); activeSessions = 0; sourced = new Set(); },
  };
}
