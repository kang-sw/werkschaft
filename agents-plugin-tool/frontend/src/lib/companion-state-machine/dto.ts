import { SPAWN_PRESET_IDS } from "./spawn.ts";
import { validateMemorySnapshot } from "./memory.ts";
// Allowlisted, redacted DTO builders for the companion state machine.
//
// Everything that crosses into a state-machine script is built here from
// loosely typed host inputs: only listed keys are read (own properties only),
// every value is type-checked and bounded, and the result is a fresh plain
// object that survives structured clone. Prose, titles, messages, file
// contents and opaque tokens never reach the output: strings are admitted
// only as enum members or as short identifier-shaped values.

import {
  ALERT_URGENCIES, API_VERSION, BRAIN_PHASES, BRAIN_STATES, EVENT_PAYLOAD_KEYS, HOVER_ZONES, INPUT_SOURCES,
  INPUT_SURFACES, LEAD_PHASES, POINTER_ACTIONS, ROUTE_KINDS, SCENE_KINDS, TIME_PRESETS, TOOL_KINDS, VOICE_STAGES,
  WEATHER_KINDS,
} from "./types.ts";
import type {
  BrainContext, BrainPhase, HoverZone, InputActivityContext, InputSource, InputSurface, LeadPhase, RouteKind,
  StateMachineContext, StateMachineEvent, StateMachineEventKind, TimeOfDay, ToolKind, VoiceStage,
} from "./types.ts";

/** Upper bound for every count in ctx and event payloads. */
export const COUNT_MAX = 9999;
/** Upper bound for millisecond quantities (idleMs, dtMs): 2^31 - 1. */
export const MS_MAX = 2_147_483_647;
/** Upper bound for non-negative millisecond timestamps (lastTypedMs). */
export const TIMESTAMP_MAX = Number.MAX_SAFE_INTEGER;
/** Catalog lists keep at most this many entries. */
export const CATALOG_MAX = 256;
export const SCROLL_VELOCITY_MAX = 100;

/** The companion timing-ID rule (dashboard-companion-compositor.js timingId). */
const TIMING_ID = /^[a-z\d_-]{1,64}$/i;
/** lead.harness / lead.model allowlist. */
const MODEL_ID = /^[a-zA-Z0-9._:-]{0,64}$/;
/** Bounded session identifier (reply-ids are short slugs). */
const SESSION_ID = /^[a-zA-Z0-9._:-]{0,128}$/;
const WINDOW_MODE = /^[a-z-]{1,32}$/;
export const DEFAULT_WINDOW_MODE = "docked";

export type Rec = { [key: string]: unknown };

export function isRecord(value: unknown): value is Rec {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

/** Own-property read; inherited and accessor-free lookups only. */
export function own(value: unknown, key: string): unknown {
  return isRecord(value) && Object.hasOwn(value, key) ? value[key] : undefined;
}

export function timingId(value: unknown): value is string {
  return typeof value === "string" && TIMING_ID.test(value);
}

/** A gaze target: a timing ID, or "prop:<timing ID>". */
export function gazeId(value: unknown): value is string {
  return timingId(value) || typeof value === "string" && value.startsWith("prop:") && timingId(value.slice(5));
}

function pattern(value: unknown, re: RegExp, fallback: string): string {
  return typeof value === "string" && re.test(value) ? value : fallback;
}

function member<T extends string>(value: unknown, list: readonly T[], fallback: T): T {
  return typeof value === "string" && (list as readonly string[]).includes(value) ? value as T : fallback;
}

/** A non-negative integer count, floored and capped at COUNT_MAX; anything else is 0. */
export function count(value: unknown): number {
  return typeof value === "number" && Number.isFinite(value) ? Math.min(COUNT_MAX, Math.max(0, Math.floor(value))) : 0;
}

function millis(value: unknown): number {
  return typeof value === "number" && Number.isFinite(value) ? Math.min(MS_MAX, Math.max(0, Math.floor(value))) : 0;
}

/** A finite non-negative integer timestamp bounded by TIMESTAMP_MAX; anything else is 0. */
export function timestamp(value: unknown): number {
  return typeof value === "number" && Number.isFinite(value) ? Math.min(TIMESTAMP_MAX, Math.max(0, Math.floor(value))) : 0;
}

function velocity(value: unknown): number {
  if (typeof value !== "number" || !Number.isFinite(value)) return 0;
  return Math.min(SCROLL_VELOCITY_MAX, Math.max(-SCROLL_VELOCITY_MAX, value));
}

function clock(value: unknown): number {
  return typeof value === "number" && Number.isFinite(value) && value >= 0 ? value : 0;
}

function unit(value: unknown): number {
  return typeof value === "number" && Number.isFinite(value) ? Math.min(1, Math.max(0, value)) : 0;
}

function seconds(value: unknown): number {
  return typeof value === "number" && Number.isFinite(value) ? Math.min(MS_MAX, Math.max(0, value)) : 0;
}

/**
 * Local-hour buckets: morning 5-11, afternoon 12-16, evening 17-20, night
 * 21-4. A non-integer or out-of-range hour reads as night.
 */
export function timeOfDay(hour: number): TimeOfDay {
  if (hour >= 5 && hour < 12) return "morning";
  if (hour >= 12 && hour < 17) return "afternoon";
  if (hour >= 17 && hour < 21) return "evening";
  return "night";
}

/** Local wall-clock hour of an epoch-millisecond clock (the classic runner's new Date().getHours()). */
export function localHour(clockMs: number): number {
  const hour = new Date(Number.isFinite(clockMs) ? clockMs : 0).getHours();
  return Number.isFinite(hour) ? hour : 0;
}

/** UTC hour of an epoch-millisecond clock; replay-only (see buildContext). */
export function utcHour(clockMs: number): number {
  const hour = new Date(Number.isFinite(clockMs) ? clockMs : 0).getUTCHours();
  return Number.isFinite(hour) ? hour : 0;
}

function catalogList(value: unknown): string[] {
  const out: string[] = [];
  if (!Array.isArray(value)) return out;
  const seen = new Set<string>();
  for (const item of value) {
    if (out.length >= CATALOG_MAX) break;
    if (timingId(item) && !seen.has(item)) {
      seen.add(item);
      out.push(item);
    }
  }
  return out;
}

const RELAY_ASK = /^ask:[^:\s]+:\S+$/;
const RELAY_PERM = /^perm:\S+$/;

/**
 * Normalizes opaque relay tokens (ask:<rid>:<id>, perm:<owner>) into counts.
 * Only the counts leave; the tokens themselves never enter ctx or an event.
 */
export function normalizeRelayTokens(tokens: unknown): { openAsks: number; pendingApprovals: number } {
  let asks = 0, perms = 0;
  const list: unknown[] = Array.isArray(tokens) ? tokens : tokens instanceof Set ? [...tokens] : [];
  const seen = new Set<string>();
  for (const token of list) {
    if (typeof token !== "string" || seen.has(token)) continue;
    seen.add(token);
    if (RELAY_ASK.test(token)) asks++;
    else if (RELAY_PERM.test(token)) perms++;
  }
  return { openAsks: count(asks), pendingApprovals: count(perms) };
}

function buildBrainContext(rawBrain: unknown): BrainContext | undefined {
  if (!isRecord(rawBrain)) return undefined;
  return {
    phase: member<BrainPhase>(own(rawBrain, "phase"), BRAIN_PHASES, "idle"),
    runningSubagents: count(own(rawBrain, "runningSubagents")),
    runningExecJobs: count(own(rawBrain, "runningExecJobs")),
  };
}

function buildInputContext(rawInput: unknown): InputActivityContext | undefined {
  if (!isRecord(rawInput)) return undefined;
  const voice = own(rawInput, "voice"), typing = own(rawInput, "typing");
  return {
    voice: {
      active: own(voice, "active") === true,
      stage: member<VoiceStage>(own(voice, "stage"), VOICE_STAGES, "idle"),
      source: member<InputSource>(own(voice, "source"), INPUT_SOURCES, "none"),
      surface: member<InputSurface>(own(voice, "surface"), INPUT_SURFACES, "none"),
    },
    typing: {
      active: own(typing, "active") === true,
      lastTypedMs: timestamp(own(typing, "lastTypedMs")),
      source: member<InputSource>(own(typing, "source"), INPUT_SOURCES, "none"),
      surface: member<InputSurface>(own(typing, "surface"), INPUT_SURFACES, "none"),
    },
  };
}

function buildAlertsContext(rawAlerts: unknown): StateMachineContext["alerts"] {
  if (!isRecord(rawAlerts)) return undefined;
  return {
    activeCount: count(own(rawAlerts, "activeCount")),
    activeAlarmCount: count(own(rawAlerts, "activeAlarmCount")),
    urgentActive: own(rawAlerts, "urgentActive") === true,
    lastUrgency: member(own(rawAlerts, "lastUrgency"), ALERT_URGENCIES, "normal"),
  };
}

function buildSceneryContext(rawScenery: unknown): StateMachineContext["scenery"] {
  if (!isRecord(rawScenery)) return undefined;
  return {
    sceneKind: member(own(rawScenery, "sceneKind"), SCENE_KINDS, "unknown"),
    weatherKind: member(own(rawScenery, "weatherKind"), WEATHER_KINDS, "unknown"),
    cloudCover: unit(own(rawScenery, "cloudCover")),
    precipitation: unit(own(rawScenery, "precipitation")),
    timeOfDayPreset: member(own(rawScenery, "timeOfDayPreset"), TIME_PRESETS, "unknown"),
  };
}

/**
 * Builds a fresh, structured-cloneable StateMachineContext from loosely typed
 * host inputs. Raw shape (every field optional):
 * { lead: { sessionId, harness, model, phase, openAsks, runningSubagents,
 *   inactive, lastToolKind }, rail: { pendingApprovals, failures, completions,
 *   activeSessions }, ui: { composerTyping, scrollVelocity, windowMode,
 *   clockMs, hover }, messenger: { unreadCount }, catalog: { clips,
 *   expressions, gestures, stickers }, brain: { phase, runningSubagents, runningExecJobs },
 *   input: { voice: { active, stage, source, surface }, typing: { active,
 *   lastTypedMs, source, surface } }, rngSeed, relayTokens }.
 * relayTokens, when present, supplies lead.openAsks and rail.pendingApprovals.
 * ui.timeOfDay derives from the local hour of ui.clockMs, except when the
 * host-internal raw flag ui.utcClock is true (replay-only UTC clocks), where
 * it derives from the UTC hour instead. Only then is ui.utcClock emitted on
 * the built context (replay-only), so worker-local ctx.builtin guards read
 * the same UTC hour; ordinary callers (including the smoke sequence) leave
 * it unset, keep local time, and never see the field. brain and input are
 * emitted only when raw.brain / raw.input is an object. Unknown keys and
 * functions are never copied; ctx.builtin is never snapshot is copied only
 * when it validates as an exact memory snapshot
 * (see memory.ts); invalid snapshots are omitted entirely.
 */
export function buildContext(raw: unknown): StateMachineContext {
  const lead = own(raw, "lead"), rail = own(raw, "rail"), ui = own(raw, "ui");
  const messenger = own(raw, "messenger"), catalog = own(raw, "catalog");
  const brain = buildBrainContext(own(raw, "brain"));
  const input = buildInputContext(own(raw, "input"));
  const alerts = buildAlertsContext(own(raw, "alerts"));
  const scenery = buildSceneryContext(own(raw, "scenery"));
  const pendingSwap = own(raw, "pendingLaptopSwap");
  const notifications = own(raw, "notifications");
  const autoCues = own(notifications, "autoCues"), disabled = own(notifications, "disabled");
  const notificationContext = typeof autoCues === "boolean" && Array.isArray(disabled) &&
    disabled.every((id: unknown) => typeof id === "string") ? { autoCues, disabled: [...disabled] as string[] } : undefined;
  const tokens = own(raw, "relayTokens");
  const relay = tokens === undefined ? null : normalizeRelayTokens(tokens);
  // Read the memory property through its descriptor so an accessor on the raw
  // host object is never invoked; the snapshot itself is re-validated and cloned.
  let memoryOut: StateMachineContext["memory"];
  if (isRecord(raw)) {
    const memoryDesc = Object.getOwnPropertyDescriptor(raw, "memory");
    if (memoryDesc && "value" in memoryDesc) {
      const checkedMemory = validateMemorySnapshot(memoryDesc.value);
      if (checkedMemory.ok) memoryOut = checkedMemory.value;
    }
  }
  const clockMs = clock(own(ui, "clockMs"));
  const utcClock = own(ui, "utcClock") === true;
  const seed = own(raw, "rngSeed");
  const uiOut: StateMachineContext["ui"] = {
    composerTyping: own(ui, "composerTyping") === true,
    scrollVelocity: velocity(own(ui, "scrollVelocity")),
    windowMode: pattern(own(ui, "windowMode"), WINDOW_MODE, DEFAULT_WINDOW_MODE),
    clockMs,
    timeOfDay: timeOfDay(utcClock ? utcHour(clockMs) : localHour(clockMs)),
    hover: member<HoverZone>(own(ui, "hover"), HOVER_ZONES, "none"),
  };
  if (utcClock) uiOut.utcClock = true;
  if (own(ui, "routeKind") !== undefined) uiOut.routeKind = member<RouteKind>(own(ui, "routeKind"), ROUTE_KINDS, "other");
  if (own(ui, "focused") !== undefined) uiOut.focused = own(ui, "focused") === true;
  if (own(ui, "visible") !== undefined) uiOut.visible = own(ui, "visible") === true;
  if (own(ui, "away") !== undefined) uiOut.away = own(ui, "away") === true;
  const messengerOut: StateMachineContext["messenger"] = { unreadCount: count(own(messenger, "unreadCount")) };
  if (own(messenger, "open") !== undefined) messengerOut.open = own(messenger, "open") === true;
  return {
    apiVersion: API_VERSION,
    lead: {
      sessionId: pattern(own(lead, "sessionId"), SESSION_ID, ""),
      harness: pattern(own(lead, "harness"), MODEL_ID, ""),
      model: pattern(own(lead, "model"), MODEL_ID, ""),
      phase: member<LeadPhase>(own(lead, "phase"), LEAD_PHASES, "idle"),
      openAsks: relay ? relay.openAsks : count(own(lead, "openAsks")),
      runningSubagents: count(own(lead, "runningSubagents")),
      inactive: own(lead, "inactive") === true,
      lastToolKind: member<ToolKind>(own(lead, "lastToolKind"), TOOL_KINDS, "none"),
    },
    rail: {
      pendingApprovals: relay ? relay.pendingApprovals : count(own(rail, "pendingApprovals")),
      failures: count(own(rail, "failures")),
      completions: count(own(rail, "completions")),
      activeSessions: count(own(rail, "activeSessions")),
    },
    ui: uiOut,
    messenger: messengerOut,
    ...(notificationContext ? { notifications: notificationContext } : {}),
    ...(alerts ? { alerts } : {}),
    ...(scenery ? { scenery } : {}),
    ...(pendingSwap !== undefined ? { pendingLaptopSwap: pendingSwap === true } : {}),
    ...(memoryOut ? { memory: memoryOut } : {}),
    catalog: {
      clips: catalogList(own(catalog, "clips")),
      expressions: catalogList(own(catalog, "expressions")),
      gestures: catalogList(own(catalog, "gestures")),
      stickers: catalogList(isRecord(own(catalog, "stickers")) ? Object.keys(own(catalog, "stickers") as Rec) : own(catalog, "stickers")),
      particles: [...SPAWN_PRESET_IDS],
    },
    rngSeed: typeof seed === "number" && Number.isFinite(seed) ? Math.floor(Math.abs(seed)) % 4294967296 : 0,
    ...(brain ? { brain } : {}),
    ...(input ? { input } : {}),
  };
}

type FieldCheck = (value: unknown) => { ok: true; value: unknown } | { ok: false };

const fail = { ok: false } as const;
const okv = (value: unknown) => ({ ok: true as const, value });

function enumField(list: readonly string[]): FieldCheck {
  return value => typeof value === "string" && list.includes(value) ? okv(value) : fail;
}
const countField: FieldCheck = value => typeof value === "number" && Number.isFinite(value) ? okv(count(value)) : fail;
const msField: FieldCheck = value => typeof value === "number" && Number.isFinite(value) ? okv(millis(value)) : fail;
const secField: FieldCheck = value => typeof value === "number" && Number.isFinite(value) ? okv(seconds(value)) : fail;
const timestampField: FieldCheck = value => typeof value === "number" && Number.isFinite(value) ? okv(timestamp(value)) : fail;
const boolField: FieldCheck = value => typeof value === "boolean" ? okv(value) : fail;
const timingIdField: FieldCheck = value => timingId(value) ? okv(value) : fail;

type FieldSpec = { check: FieldCheck; fallback?: unknown; optional?: boolean; required?: boolean };

/** Per-field type check and normalizer, keyed by payload field name. */
const FIELD_CHECKS: { [field: string]: FieldSpec } = {
  phase: { check: enumField(LEAD_PHASES), fallback: "idle" },
  prev: { check: enumField(BRAIN_PHASES), fallback: "idle" },
  next: { check: enumField(BRAIN_PHASES), fallback: "idle" },
  inactive: { check: boolField, fallback: false },
  toolKind: { check: enumField(TOOL_KINDS), fallback: "none" },
  runningSubagents: { check: countField, fallback: 0 },
  runningExecJobs: { check: countField, fallback: 0 },
  failures: { check: countField, fallback: 0 },
  openAsks: { check: countField, fallback: 0 },
  pendingApprovals: { check: countField, fallback: 0 },
  completions: { check: countField, fallback: 0 },
  activeSessions: { check: countField, fallback: 0 },
  windowMode: { check: value => typeof value === "string" && WINDOW_MODE.test(value) ? okv(value) : fail, fallback: DEFAULT_WINDOW_MODE },
  scrollVelocity: { check: value => typeof value === "number" && Number.isFinite(value) ? okv(velocity(value)) : fail, fallback: 0 },
  hover: { check: enumField(HOVER_ZONES), fallback: "none" },
  action: { check: enumField(POINTER_ACTIONS), optional: true },
  knock: { optional: true, check: value => {
    const kind = own(value, "kind"), n = own(value, "count");
    if (!(typeof kind === "string" && ["knock_startle", "wakeup_jolt", "annoyed_tap"].includes(kind) &&
      typeof n === "number" && Number.isFinite(n) && Number.isInteger(n) && n > 0)) return fail;
    const knock: { kind: string; count: number; dirX?: number; dirY?: number } = { kind, count: n };
    for (const axis of ["dirX", "dirY"] as const) {
      const coordinate = own(value, axis);
      if (typeof coordinate === "number" && Number.isFinite(coordinate)) {
        knock[axis] = Math.max(-1, Math.min(1, coordinate));
      }
    }
    return okv(knock);
  } },
  idleMs: { check: msField, fallback: 0 },
  active: { check: boolField, fallback: false },
  stage: { check: enumField(VOICE_STAGES), fallback: "idle" },
  source: { check: enumField(INPUT_SOURCES), fallback: "none" },
  surface: { check: enumField(INPUT_SURFACES), fallback: "none" },
  lastTypedMs: { check: timestampField, fallback: 0 },
  unreadCount: { check: countField, fallback: 0 },
  urgency: { check: enumField(ALERT_URGENCIES), fallback: "normal" },
  activeCount: { check: countField, fallback: 0 },
  armedCount: { check: countField, fallback: 0 },
  routeKind: { check: enumField(ROUTE_KINDS), fallback: "other" },
  focused: { check: boolField, fallback: false },
  state: { check: enumField(BRAIN_STATES), fallback: "idle" },
  changed: { check: boolField, fallback: false },
  clip: { check: timingIdField, required: true },
  mark: { check: timingIdField, required: true },
  timeSec: { check: value => typeof value === "number" && Number.isFinite(value) && value >= 0 && value <= 600 ? okv(Math.round(value * 1000) / 1000) : fail, required: true },
  dtMs: { check: msField, fallback: 0 },
};

export function isEventKind(kind: unknown): kind is StateMachineEventKind {
  return typeof kind === "string" && Object.hasOwn(EVENT_PAYLOAD_KEYS, kind);
}

/**
 * Sanitizes a loosely typed event against the per-kind payload allowlist.
 * Unknown kind, non-finite atMs, a non-object payload, or a listed field with
 * the wrong type rejects the event (null). Unlisted payload keys are
 * stripped; a missing listed field takes its safe default (unless required or
 * optional); numbers are clamped to their bounds.
 */
export function sanitizeEvent(raw: unknown): StateMachineEvent | null {
  const kind = own(raw, "kind");
  if (!isEventKind(kind)) return null;
  const atMs = own(raw, "atMs");
  if (typeof atMs !== "number" || !Number.isFinite(atMs)) return null;
  const payloadRaw = own(raw, "payload");
  if (payloadRaw !== undefined && !isRecord(payloadRaw)) return null;
  const payload: Rec = {};
  for (const field of EVENT_PAYLOAD_KEYS[kind]) {
    const spec = FIELD_CHECKS[field];
    if (!spec) return null;
    const value = own(payloadRaw, field);
    if (value === undefined) {
      if (spec.required) return null;
      if (!spec.optional) payload[field] = spec.fallback;
      continue;
    }
    const checked = spec.check(value);
    if (!checked.ok) {
      if (field === "knock") continue;
      return null;
    }
    payload[field] = checked.value;
  }
  return { kind, atMs, payload } as StateMachineEvent;
}
