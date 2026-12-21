// The built-in companion rule engine as a pure state-machine module.
//
// It reproduces the classic scenario runner's SELECTION
// (dashboard-companion-scenarios.js scenarioRunner: table merge, disabled,
// priority order, cooldown, `when` guards, step merging) over
// StateMachineEvents. Arbitration against the beat already playing, the
// frame/rail simultaneity rules stay with the
// classic runner, which receives the returned intent.
//
// Determinism: time comes from event.atMs; the hourRange guard reads the
// UTC hour of ctx.ui.clockMs only when ctx.ui.utcClock is set (replay-only
// clocks), and the local hour otherwise (the classic runner reads
// new Date() at fire time, which ctx.ui.clockMs stands in for). Nothing
// reads ambient clocks.
//
// Deferral: a choice the DTO cannot decide (a routeKind or pose guard; an
// idleMs guard on an event that carries no idle time; malformed step timing)
// returns null, so the host falls through to the classic runner, which
// decides with its own state. A null is therefore never a wrong answer.
//
// Counter events: ctx is the snapshot after the event. The engine remembers
// runningSubagents, the unread count and rail completions from the last
// ctx it saw; a rise in runningSubagents is subagent.spawn, a fall is
// subagent.done, a rise in unread is mail.recv, a rise in completions is
// global.session_done. Until it has seen a ctx it cannot tell and defers.
//
// tick() returns null: the stage keeps owning the 45 s idle cadence
// (dashboard-companion-stage.js fires "idle.long" through the runner, which
// the host translates into a ui:idle event), so a tick-driven idle beat
// would fire twice.

import { CLASSIC_EVENT_MAP } from "./classic-map.ts";
import { localHour, utcHour } from "./dto.ts";
import type {
  BuiltinScenario, BuiltinScenarioTable, CompanionIntent, CompanionIntentStep, CompanionProp,
  StateMachineContext, StateMachineEvent, StateMachineModule,
} from "./types.ts";

export type BuiltinEngine = StateMachineModule & {
  /** Forgets cooldowns, streak samples and remembered counters (the runner's reset). */
  reset(): void;
  /**
   * Selects a scenario for a classic kind directly (including kinds with no
   * state-machine event, such as user.poke). idleMs is the classic guard
   * state's idle time; omit it when unknown.
   */
  selectClassic(kind: string, atMs: number, ctx: StateMachineContext, idleMs?: number): CompanionIntent | null;
};

/** Beat fields an intent step carries, in output order. */
export const BEAT_FIELDS = ["pose", "expression", "gesture", "gaze", "fx", "clip", "stage", "prop"] as const;

type Entry = {
  id: string;
  priority: number;
  cooldown: number;
  when: BuiltinScenario["when"];
  steps: CompanionIntentStep[] | null;
};

const DEFER = Symbol("defer");

function own<T>(table: { [key: string]: T } | undefined, key: string): T | undefined {
  return table && Object.hasOwn(table, key) ? table[key] : undefined;
}

/**
 * Merges pack overrides over the starter table exactly like scenarioRunner:
 * `{ ...starter, ...override }` per id (starter ids first), and a flat
 * override that carries durationMs without steps drops the starter's steps.
 * Disabled entries stay in the table; the engine skips them.
 */
export function mergeScenarioTable(starters: BuiltinScenarioTable, overrides?: BuiltinScenarioTable | null): BuiltinScenarioTable {
  const out: BuiltinScenarioTable = {};
  const patches = overrides ?? {};
  for (const id of new Set([...Object.keys(starters), ...Object.keys(patches)])) {
    const data: BuiltinScenario = { ...own(starters, id), ...own(patches, id) };
    const patch = own(patches, id);
    if (patch && Object.hasOwn(patch, "durationMs") && !Object.hasOwn(patch, "steps")) delete data.steps;
    out[id] = data;
  }
  return out;
}

function cloneProp(prop: CompanionProp): CompanionProp {
  return typeof prop === "object" && prop !== null ? { ...prop } : prop;
}

/**
 * The beats scenarioRunner builds for a scenario (`{ ...data, ...step }` per
 * step, or one `{ ...data, ms: durationMs ?? 1000 }` beat), projected onto
 * the intent step vocabulary. null when a beat's ms is not a finite number
 * or there is no beat at all.
 */
export function scenarioSteps(data: BuiltinScenario): CompanionIntentStep[] | null {
  const merged: Array<{ [key: string]: unknown }> = Array.isArray(data.steps)
    ? data.steps.map(step => ({ ...data, ...step }))
    : [{ ...data, ms: data.durationMs ?? 1000 }];
  if (!merged.length) return null;
  const out: CompanionIntentStep[] = [];
  for (const beat of merged) {
    const ms = beat["ms"];
    if (typeof ms !== "number" || !Number.isFinite(ms)) return null;
    const step: CompanionIntentStep = { ms };
    for (const field of BEAT_FIELDS) {
      const value = beat[field];
      if (value === undefined) continue;
      if (field === "prop") step.prop = cloneProp(value as CompanionProp);
      else step[field] = value as string;
    }
    if (beat["spawn"] !== undefined) step.spawn = structuredClone(beat["spawn"]) as CompanionIntentStep["spawn"];
    out.push(step);
  }
  return out;
}

function cloneSteps(steps: CompanionIntentStep[]): CompanionIntentStep[] {
  return steps.map(step => ({ ...step, ...(step.prop === undefined ? {} : { prop: cloneProp(step.prop) }), ...(step.spawn === undefined ? {} : { spawn: structuredClone(step.spawn) }) }));
}

function num(value: unknown): number | undefined {
  return typeof value === "number" && Number.isFinite(value) ? value : undefined;
}

/** state_change phase -> classic kind, from CLASSIC_EVENT_MAP. */
const PHASE_KINDS: { [phase: string]: string } = {};
for (const [kind, row] of Object.entries(CLASSIC_EVENT_MAP)) {
  if (row.event === "lead:state_change" && row.phase) PHASE_KINDS[row.phase] = kind;
}

export function createBuiltinEngine(table: BuiltinScenarioTable): BuiltinEngine {
  const registry = new Map<string, Entry[]>();
  const streakLimit = new Map<string, number>();
  for (const id of Object.keys(table)) {
    const data = table[id];
    if (!data || data.disabled) continue;
    // Body-less notification cues are host overlays, never script intents.
    if (![...BEAT_FIELDS, "steps", "durationMs", "spawn"].some(field => Object.hasOwn(data, field))) continue;
    const entry: Entry = {
      id,
      priority: data.priority ?? 0,
      cooldown: data.cooldownMs ?? 0,
      when: data.when,
      steps: scenarioSteps(data),
    };
    for (const kind of Array.isArray(data.on) ? data.on : [data.on]) {
      if (!kind) continue;
      if (!registry.has(kind)) registry.set(kind, []);
      registry.get(kind)!.push(entry);
      const streak = data.when?.streak;
      if (streak) streakLimit.set(kind, Math.max(streakLimit.get(kind) || 0, streak));
    }
  }
  for (const list of registry.values()) list.sort((a, b) => b.priority - a.priority);

  const history = new Map<string, number[]>();
  const starts = new Map<string, number>();
  let seen: { running: number; unread: number; completions: number } | null = null;

  function matches(guard: Entry["when"], samples: number[] | undefined, now: number, idleMs: number | undefined,
    ctx: StateMachineContext): boolean | typeof DEFER {
    if (!guard) return true;
    if (guard.routeKind || guard.pose) return DEFER;
    const needIdle = guard.idleMs ?? 0;
    if (needIdle > 0) {
      if (idleMs === undefined) return DEFER;
      if (idleMs < needIdle) return false;
    }
    if (guard.streak && (!samples || samples.length < guard.streak ||
        now - samples[samples.length - guard.streak]! > (guard.windowMs ?? 4000))) return false;
    if (guard.hourRange) {
      const clockMs = num(ctx?.ui?.clockMs) ?? 0;
      const hour = ctx?.ui?.utcClock === true ? utcHour(clockMs) : localHour(clockMs), [start, end] = guard.hourRange;
      if (!(start <= end ? hour >= start && hour < end : hour >= start || hour < end)) return false;
    }
    return true;
  }

  function selectClassic(kind: string, atMs: number, ctx: StateMachineContext, idleMs?: number): CompanionIntent | null {
    const list = registry.get(kind);
    if (!list) return null;
    const now = num(atMs) ?? 0;
    let samples = history.get(kind);
    const limit = streakLimit.get(kind);
    if (limit) {
      if (!samples) history.set(kind, samples = []);
      samples.push(now);
      if (samples.length > limit) samples.shift();
    }
    for (const entry of list) {
      if (now - (starts.get(entry.id) ?? -Infinity) < entry.cooldown) continue;
      const verdict = matches(entry.when, samples, now, idleMs, ctx);
      if (verdict === DEFER) return null;
      if (!verdict) continue;
      if (!entry.steps) return null;
      starts.set(entry.id, now);
      return { id: entry.id, priority: entry.priority, steps: cloneSteps(entry.steps) };
    }
    return null;
  }

  function remember(ctx: StateMachineContext): void {
    seen = {
      running: num(ctx?.lead?.runningSubagents) ?? 0,
      unread: num(ctx?.messenger?.unreadCount) ?? 0,
      completions: num(ctx?.rail?.completions) ?? 0,
    };
  }

  function rise(previous: number | undefined, next: unknown): number {
    const value = num(next);
    return previous === undefined || value === undefined ? 0 : Math.sign(value - previous);
  }

  function classicKind(event: StateMachineEvent): string | null {
    const payload: { [key: string]: unknown } = event?.payload ?? {};
    switch (event?.kind) {
      case "lead:state_change": return own(PHASE_KINDS, String(payload["phase"])) ?? null;
      case "lead:turn_done": return "session.celebrate";
      case "lead:permission_wait": return "ask.open";
      case "lead:error": return "session.error";
      case "lead:tool_activity": {
        const step = rise(seen?.running, payload["runningSubagents"]);
        return step > 0 ? "subagent.spawn" : step < 0 ? "subagent.done" : null;
      }
      case "messenger:unread": return rise(seen?.unread, payload["unreadCount"]) > 0 ? "mail.recv" : null;
      case "rail:other_session": return rise(seen?.completions, payload["completions"]) > 0 ? "global.session_done" : null;
      case "ui:idle": return "idle.long";
      default: return null;
    }
  }

  return {
    onEvent(event, ctx) {
      const kind = classicKind(event);
      remember(ctx);
      // The event's own counter wins over a ctx that lags it.
      const payload: { [key: string]: unknown } = event?.payload ?? {};
      if (seen && event?.kind === "lead:tool_activity") seen.running = num(payload["runningSubagents"]) ?? seen.running;
      if (seen && event?.kind === "messenger:unread") seen.unread = num(payload["unreadCount"]) ?? seen.unread;
      if (seen && event?.kind === "rail:other_session") seen.completions = num(payload["completions"]) ?? seen.completions;
      if (!kind) return null;
      const idleMs = event.kind === "ui:idle" ? num(event.payload?.idleMs) ?? 0 : undefined;
      return selectClassic(kind, event.atMs, ctx, idleMs);
    },
    tick(_dtMs, ctx) {
      remember(ctx);
      return null;
    },
    selectClassic,
    reset() {
      history.clear();
      starts.clear();
      seen = null;
    },
  };
}
