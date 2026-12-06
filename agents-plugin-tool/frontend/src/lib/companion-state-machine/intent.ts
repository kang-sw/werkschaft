// Host-side validation of a CompanionIntent returned by a state-machine
// script (or the built-in engine), and the urgent-posture drop guard.
//
// Protocol violations (wrong shape or wrong-typed fields) fail the whole
// intent so the host can count a strike and fall back. Names that are well
// typed but unusable (a malformed ID, an asset the pack catalog lacks, an
// unknown key) only drop that field and add a warning.

import { Violation, validateSpawns } from "./spawn.ts";
import { QUIP_LIMIT, SCRIPT_PRIORITY_MAX, SCRIPT_PRIORITY_MIN } from "./types.ts";
import type { CompanionIntent, CompanionIntentStep, CompanionProp, CompanionPropSpec, StateMachineContext } from "./types.ts";
import { gazeId, isRecord, timingId } from "./dto.ts";
import type { Rec } from "./dto.ts";

/** Largest durationMs / step ms a script may request (longer values clamp). */
export const INTENT_MS_MAX = 60_000;
/** More steps than this is a protocol violation. */
export const INTENT_STEPS_MAX = 32;
/** Warnings kept per validation; the rest are summarized. */
export const WARNINGS_MAX = 16;
/** Priority given to a script intent that names none: the lowest script band. */
export const SCRIPT_PRIORITY_DEFAULT = SCRIPT_PRIORITY_MIN;

export type IntentCatalog = Pick<StateMachineContext["catalog"], "clips" | "expressions" | "gestures" | "stickers" | "particles">;

export type IntentValidation =
  | { ok: true; intent: CompanionIntent | null; warnings: string[] }
  | { ok: false; error: string };

/**
 * The 140-code-point quip rule (dashboard-companion-scenarios.js commandQuip):
 * control characters collapse to a space, the text is trimmed, cut to
 * QUIP_LIMIT code points and trimmed again.
 */
export function sanitizeQuip(text: unknown): string {
  if (typeof text !== "string") return "";
  return Array.from(text.replace(/[\u0000-\u001f\u007f-\u009f]+/g, " ").trim()).slice(0, QUIP_LIMIT).join("").trim();
}

/** Clamps a finite priority into the script band SCRIPT_PRIORITY_MIN..SCRIPT_PRIORITY_MAX. */
export function clampScriptPriority(priority: number): number {
  return Math.min(SCRIPT_PRIORITY_MAX, Math.max(SCRIPT_PRIORITY_MIN, priority));
}

/**
 * Urgent posture guard: while the stage's posture is a permission wait or an
 * error, or an alert still lingers (now < alertUntil), script intents are
 * dropped so urgent passive postures are never hidden by a script beat.
 */
export function shouldDropScriptIntent(state: { activity?: unknown; now?: unknown; alertUntil?: unknown }): boolean {
  if (state.activity === "permission" || state.activity === "error") return true;
  const now = state.now, until = state.alertUntil;
  return typeof now === "number" && typeof until === "number" && now < until;
}

const BEAT_ID_FIELDS = ["pose", "expression", "gesture", "fx", "clip", "stage"] as const;
const PROP_FIELDS = ["motion", "action", "from", "to"] as const;
const INTENT_KEYS = new Set(["id", ...BEAT_ID_FIELDS, "gaze", "prop", "durationMs", "speech", "priority", "steps", "spawn"]);
const STEP_KEYS = new Set(["ms", ...BEAT_ID_FIELDS, "gaze", "prop", "spawn"]);



type Beat = Omit<CompanionIntentStep, "ms">;

function absent(value: unknown): boolean {
  return value === undefined || value === null;
}

function finiteMs(value: unknown, where: string): number {
  if (typeof value !== "number" || !Number.isFinite(value)) throw new Violation(where + " must be a finite number");
  return Math.min(INTENT_MS_MAX, Math.max(0, value));
}

function catalogAllows(list: readonly string[], id: string): boolean {
  return list.length === 0 || list.includes(id);
}

function makeWarner(warnings: string[]): (message: string) => void {
  let omitted = 1;
  return message => {
    if (warnings.length < WARNINGS_MAX) warnings.push(message);
    else warnings[WARNINGS_MAX - 1] = ++omitted + " more warnings omitted";
  };
}

function readProp(value: unknown, where: string, warn: (m: string) => void): CompanionProp | undefined {
  if (typeof value === "string") {
    if (timingId(value)) return value;
    warn(where + ".prop is not a valid ID; dropped");
    return undefined;
  }
  if (!isRecord(value)) throw new Violation(where + ".prop must be a string or an object");
  const id = value["id"];
  if (typeof id !== "string") throw new Violation(where + ".prop.id must be a string");
  if (!timingId(id)) {
    warn(where + ".prop.id is not a valid ID; prop dropped");
    return undefined;
  }
  const out: CompanionPropSpec = { id };
  for (const key of Object.keys(value)) {
    if (key === "id") continue;
    if (!(PROP_FIELDS as readonly string[]).includes(key)) {
      warn(where + ".prop." + key + " is not an allowed prop field; dropped");
      continue;
    }
    const field = value[key];
    if (absent(field)) continue;
    if (typeof field !== "string") throw new Violation(where + ".prop." + key + " must be a string");
    if (timingId(field)) out[key as typeof PROP_FIELDS[number]] = field;
    else warn(where + ".prop." + key + " is not a valid ID; dropped");
  }
  return out;
}

/** Reads the shared beat vocabulary of an intent or a step. */
function readBeat(raw: Rec, where: string, catalog: IntentCatalog, warn: (m: string) => void): Beat {
  const beat: Beat = {};
  for (const field of BEAT_ID_FIELDS) {
    const value = raw[field];
    if (absent(value)) continue;
    if (typeof value !== "string") throw new Violation(where + "." + field + " must be a string");
    if (!timingId(value)) {
      warn(where + "." + field + " is not a valid ID; dropped");
      continue;
    }
    const list = field === "clip" ? catalog.clips : field === "expression" ? catalog.expressions
      : field === "gesture" ? catalog.gestures : null;
    if (list && !catalogAllows(list, value)) {
      warn(where + "." + field + " \"" + value + "\" is not in the pack catalog; dropped");
      continue;
    }
    beat[field] = value;
  }
  const gaze = raw["gaze"];
  if (!absent(gaze)) {
    if (typeof gaze !== "string") throw new Violation(where + ".gaze must be a string");
    if (gazeId(gaze)) beat.gaze = gaze;
    else warn(where + ".gaze is not a valid gaze target; dropped");
  }
  const prop = raw["prop"];
  if (!absent(prop)) {
    const read = readProp(prop, where, warn);
    if (read !== undefined) beat.prop = read;
  }
  if (raw["spawn"] !== undefined) beat.spawn = validateSpawns(raw["spawn"], catalog, warn, where + ".spawn");
  return beat;
}

function validate(raw: unknown, catalog: IntentCatalog, warnings: string[]): CompanionIntent | null {
  if (absent(raw)) return null;
  if (!isRecord(raw)) throw new Violation(Array.isArray(raw) ? "intent must be an object, not an array" : "intent must be an object or null");
  const warn = makeWarner(warnings);
  for (const key of Object.keys(raw)) {
    if (!INTENT_KEYS.has(key)) warn("intent." + key + " is not an intent field; dropped");
  }
  const intent: CompanionIntent = {};
  const id = raw["id"];
  if (!absent(id)) {
    if (typeof id !== "string") throw new Violation("intent.id must be a string");
    if (timingId(id)) intent.id = id;
    else warn("intent.id is not a valid ID; dropped");
  }
  Object.assign(intent, readBeat(raw, "intent", catalog, warn));
  const duration = raw["durationMs"];
  if (!absent(duration)) intent.durationMs = finiteMs(duration, "intent.durationMs");
  const speech = raw["speech"];
  if (!absent(speech)) {
    if (typeof speech !== "string") throw new Violation("intent.speech must be a string");
    const quip = sanitizeQuip(speech);
    if (quip) intent.speech = quip;
  }
  const priority = raw["priority"];
  if (absent(priority)) intent.priority = SCRIPT_PRIORITY_DEFAULT;
  else {
    if (typeof priority !== "number" || !Number.isFinite(priority)) throw new Violation("intent.priority must be a finite number");
    intent.priority = clampScriptPriority(priority);
  }
  const steps = raw["steps"];
  if (!absent(steps)) {
    if (!Array.isArray(steps)) throw new Violation("intent.steps must be an array");
    if (steps.length > INTENT_STEPS_MAX) throw new Violation("intent.steps holds more than " + INTENT_STEPS_MAX + " steps");
    const out: CompanionIntentStep[] = [];
    steps.forEach((step: unknown, index: number) => {
      const where = "intent.steps[" + index + "]";
      if (!isRecord(step)) throw new Violation(where + " must be an object");
      for (const key of Object.keys(step)) {
        if (!STEP_KEYS.has(key)) warn(where + "." + key + " is not a step field; dropped");
      }
      const ms = finiteMs(step["ms"], where + ".ms");
      out.push({ ms, ...readBeat(step, where, catalog, warn) });
    });
    if (out.length) intent.steps = out;
  }
  const visual = BEAT_ID_FIELDS.some(field => intent[field] !== undefined) ||
    intent.gaze !== undefined || intent.prop !== undefined || intent.steps !== undefined || !!intent.spawn?.length;
  if (!visual && !intent.speech) {
    warn("intent has nothing to show; ignored");
    return null;
  }
  return intent;
}

/**
 * Validates a returned intent against the contract and the pack catalog.
 * null / undefined is a valid "no intent" (fall through). A catalog list
 * only constrains its field when the list is non-empty. undefined or null
 * fields read as absent. The returned intent is a fresh object holding only
 * contract fields, with priority clamped to the script band.
 */
export function validateIntent(raw: unknown, catalog: IntentCatalog): IntentValidation {
  const warnings: string[] = [];
  try {
    const intent = validate(raw, catalog, warnings);
    return { ok: true, intent, warnings };
  } catch (err) {
    if (err instanceof Violation) return { ok: false, error: err.message };
    return { ok: false, error: "intent could not be read" };
  }
}
