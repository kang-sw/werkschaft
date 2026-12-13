// Host-side validator for declarative MixerState returns from update() scripts.
//
// Follows intent.ts's split: wrong types, non-finite numbers, or >4 overlays
// fail validation as a Violation (counted as a strike by the update host);
// well-typed but unusable identifiers (unknown/legacy clip, unknown
// expression, bad gaze target, unknown fields, malformed ease, or section
// paired with startSec/endSec) drop only that field or entry with a warning.
// Exception: malformed or unknown gaze values only warn and drop gaze;
// they never cause a Violation or strike.

import { Violation, validateSpawn } from "./spawn.ts";
import { gazeId, isRecord, timingId } from "./dto.ts";
import type { Rec } from "./dto.ts";
import { WARNINGS_MAX } from "./intent.ts";
import { MIXER_EASES, UPDATE_INTERVAL_MS } from "./types.ts";
import type {
  MixerEase, MixerLayer, MixerOverlay, MixerSpawn, MixerState, MixerUpdate, StateMachineContext,
} from "./types.ts";

export const MIXER_OVERLAYS_MAX = 4;
export const MIXER_SPAWNS_MAX = 16;
export const MIXER_SPEED_MAX = 4;
export const MIXER_FADE_MS_MAX = 5000;
export const MIXER_NEXT_TICK_MIN_MS = UPDATE_INTERVAL_MS;
export const MIXER_NEXT_TICK_MAX_MS = 1000;
const STD_MOTION_PREFIX = "std:motion/";

/** Bundled std:motion/<key> catalog (union of live motion keys and sentinel defaults). */
export const STD_MOTION_KEYS: ReadonlySet<string> = new Set([
  "annoyed_tap", "cheer", "coffee", "dangle", "dizzy", "dizzy_recover", "dizzy_shake",
  "headrub", "idle", "knock_startle", "laptop_work", "nod", "phone_browse", "phone_check",
  "phone_facedown_merong", "phone_hold", "phone_putdown", "phone_typing", "point",
  "reaction", "shake", "sleepy", "wakeup_jolt", "wave",
]);

export type MixerCatalog = Pick<StateMachineContext["catalog"], "clips" | "expressions"> & {
  gestures?: readonly string[];
  stickers?: string[];
  particles?: string[];
};

export type MixerStateValidation =
  | { ok: true; state: MixerUpdate | null; warnings: string[] }
  | { ok: false; error: string };

const TOP_KEYS = new Set(["base", "overlays", "gaze", "expression", "spawns", "breakout", "reflex", "nextTickMs", "fallback"]);
const LAYER_KEYS = new Set([
  "clip", "section", "startSec", "endSec", "loop", "speed", "weight",
  "crossfadeMs", "fadeInMs", "fadeOutMs", "ease", "seq",
]);
const OVERLAY_KEYS = new Set(["id", ...LAYER_KEYS]);


function makeWarner(warnings: string[]): (message: string) => void {
  let omitted = 1;
  return message => {
    if (warnings.length < WARNINGS_MAX) warnings.push(message);
    else warnings[WARNINGS_MAX - 1] = ++omitted + " more warnings omitted";
  };
}

function clamp(value: number, lo: number, hi: number): number {
  return Math.min(hi, Math.max(lo, value));
}

function finiteNumber(value: unknown, where: string): number {
  if (typeof value !== "number" || !Number.isFinite(value)) {
    throw new Violation(where + " must be a finite number");
  }
  return value;
}

function seqInt(value: unknown, where: string): number {
  const n = finiteNumber(value, where);
  return clamp(Math.floor(n), 0, Number.MAX_SAFE_INTEGER);
}

/**
 * Resolves a clip reference against the pack's clip-v2 catalog (actions and
 * sentinels) or a bundled std:motion/<key> ref. Legacy v1/VRMA names and
 * unknown keys fail resolution so the caller drops the layer with a warning.
 */
export function resolveMixerClip(clip: string, catalog: MixerCatalog): string | null {
  if (timingId(clip) && catalog.clips.includes(clip)) return clip;
  if (clip.startsWith(STD_MOTION_PREFIX)) {
    const key = clip.slice(STD_MOTION_PREFIX.length);
    if (STD_MOTION_KEYS.has(key)) return clip;
  }
  return null;
}

function catalogAllowsExpression(expressions: readonly string[], id: string): boolean {
  return expressions.length === 0 || expressions.includes(id);
}

function readLayer(
  raw: Rec,
  where: string,
  allowedKeys: Set<string>,
  catalog: MixerCatalog,
  warn: (message: string) => void,
): MixerLayer | null {
  for (const key of Object.keys(raw)) {
    if (!allowedKeys.has(key)) warn(where + "." + key + " is not a layer field; dropped");
  }
  const rawClip = raw["clip"];
  if (typeof rawClip !== "string") throw new Violation(where + ".clip must be a string");
  const resolvedClip = resolveMixerClip(rawClip, catalog);

  // Type-check all layer fields even if the clip is unusable so type errors
  // still count as a Violation rather than being hidden by an unknown clip.
  const rawStart = raw["startSec"];
  const startSec = rawStart === undefined ? undefined : clamp(finiteNumber(rawStart, where + ".startSec"), 0, Number.MAX_SAFE_INTEGER);
  const rawEnd = raw["endSec"];
  const endSec = rawEnd === undefined ? undefined : clamp(finiteNumber(rawEnd, where + ".endSec"), 0, Number.MAX_SAFE_INTEGER);

  const rawSection = raw["section"];
  let section: string | undefined;
  if (rawSection !== undefined) {
    if (typeof rawSection !== "string") throw new Violation(where + ".section must be a string");
    if (startSec !== undefined || endSec !== undefined) {
      warn(where + ".section cannot be combined with startSec/endSec; section dropped");
    } else if (timingId(rawSection)) {
      section = rawSection;
    } else {
      warn(where + ".section is not a valid ID; dropped");
    }
  }

  const rawLoop = raw["loop"];
  let loop: boolean | undefined;
  if (rawLoop !== undefined) {
    if (typeof rawLoop !== "boolean") throw new Violation(where + ".loop must be a boolean");
    loop = rawLoop;
  }

  const rawSpeed = raw["speed"];
  const speed = rawSpeed === undefined ? 1 : clamp(finiteNumber(rawSpeed, where + ".speed"), 0, MIXER_SPEED_MAX);

  const rawWeight = raw["weight"];
  const weight = rawWeight === undefined ? 1 : clamp(finiteNumber(rawWeight, where + ".weight"), 0, 1);

  const rawCrossfade = raw["crossfadeMs"];
  const crossfadeMs = rawCrossfade === undefined ? undefined : clamp(finiteNumber(rawCrossfade, where + ".crossfadeMs"), 0, MIXER_FADE_MS_MAX);
  const rawFadeIn = raw["fadeInMs"];
  const fadeInMs = rawFadeIn === undefined ? undefined : clamp(finiteNumber(rawFadeIn, where + ".fadeInMs"), 0, MIXER_FADE_MS_MAX);
  const rawFadeOut = raw["fadeOutMs"];
  const fadeOutMs = rawFadeOut === undefined ? undefined : clamp(finiteNumber(rawFadeOut, where + ".fadeOutMs"), 0, MIXER_FADE_MS_MAX);

  const rawEase = raw["ease"];
  let ease: MixerEase = "linear";
  if (rawEase !== undefined) {
    if (typeof rawEase !== "string") throw new Violation(where + ".ease must be a string");
    if ((MIXER_EASES as readonly string[]).includes(rawEase)) {
      ease = rawEase as MixerEase;
    } else {
      warn(where + ".ease \"" + rawEase + "\" is not recognized; defaulted to linear");
    }
  }

  const rawSeq = raw["seq"];
  const seq = rawSeq === undefined ? 0 : seqInt(rawSeq, where + ".seq");

  if (!resolvedClip) {
    warn(where + ".clip \"" + rawClip + "\" is not a pack clip-v2 or std:motion key; layer dropped");
    return null;
  }

  const layer: MixerLayer = { clip: resolvedClip, speed, weight, ease, seq };
  if (section !== undefined) layer.section = section;
  if (startSec !== undefined) layer.startSec = startSec;
  if (endSec !== undefined) layer.endSec = endSec;
  if (loop !== undefined) layer.loop = loop;
  if (crossfadeMs !== undefined) layer.crossfadeMs = crossfadeMs;
  if (fadeInMs !== undefined) layer.fadeInMs = fadeInMs;
  if (fadeOutMs !== undefined) layer.fadeOutMs = fadeOutMs;
  return layer;
}

function validate(raw: unknown, catalog: MixerCatalog, warnings: string[]): MixerUpdate | null {
  if (raw === undefined || raw === null) return null;
  if (!isRecord(raw)) {
    throw new Violation(Array.isArray(raw) ? "mixer state must be an object, not an array" : "mixer state must be an object or null");
  }
  const warn = makeWarner(warnings);

  if (Object.hasOwn(raw, "fallback") && raw["fallback"] !== undefined) {
    if (raw["fallback"] !== true) throw new Violation("mixer state fallback must be true when present");
    for (const key of Object.keys(raw)) {
      if (key !== "fallback") warn("mixer." + key + " ignored alongside fallback: true");
    }
    return { fallback: true };
  }

  for (const key of Object.keys(raw)) {
    if (!TOP_KEYS.has(key)) warn("mixer." + key + " is not a mixer state field; dropped");
  }

  const state: MixerState = {};
  const breakout = raw["breakout"];
  if (breakout !== undefined) {
    if (!isRecord(breakout) || typeof breakout["mode"] !== "string" || !["bleed", "roam", "docked"].includes(breakout["mode"]) ||
        typeof breakout["seq"] !== "number" || !Number.isFinite(breakout["seq"]) || !Number.isInteger(breakout["seq"])) {
      warn("mixer.breakout requires a known mode and finite integer seq; dropped");
    } else {
      state.breakout = { mode: breakout["mode"] as "bleed" | "roam" | "docked", seq: breakout["seq"] };
      if (typeof breakout["target"] === "string") state.breakout.target = breakout["target"];
      if (typeof breakout["reason"] === "string") state.breakout.reason = breakout["reason"];
      if (typeof breakout["durationMs"] === "number" && Number.isFinite(breakout["durationMs"])) {
        state.breakout.durationMs = clamp(breakout["durationMs"], 250, 10000);
      }
    }
  }
  const reflex = raw["reflex"];
  if (reflex !== undefined) {
    if (!isRecord(reflex)) warn("mixer.reflex must be an object; dropped");
    else {
      state.reflex = {};
      for (const [key, value] of Object.entries(reflex)) {
        if ((key === "blink" || key === "saccade") && (value === "auto" || value === "on" || value === "off")) {
          state.reflex[key] = value;
        } else warn("mixer.reflex." + key + " is not a recognized reflex setting; dropped");
      }
    }
  }

  if (Object.hasOwn(raw, "base") && raw["base"] !== undefined) {
    const rawBase = raw["base"];
    if (rawBase === null) {
      state.base = null;
    } else if (!isRecord(rawBase)) {
      throw new Violation("mixer.base must be a layer object or null");
    } else {
      const layer = readLayer(rawBase, "mixer.base", LAYER_KEYS, catalog, warn);
      if (layer) state.base = layer;
    }
  }

  if (Object.hasOwn(raw, "overlays") && raw["overlays"] !== undefined) {
    const rawOverlays = raw["overlays"];
    if (!Array.isArray(rawOverlays)) throw new Violation("mixer.overlays must be an array");
    if (rawOverlays.length > MIXER_OVERLAYS_MAX) {
      throw new Violation("mixer.overlays holds more than " + MIXER_OVERLAYS_MAX + " layers");
    }
    const overlays: MixerOverlay[] = [];
    const seenIds = new Set<string>();
    for (let i = 0; i < rawOverlays.length; i++) {
      const item = rawOverlays[i];
      const where = "mixer.overlays[" + i + "]";
      if (!isRecord(item)) throw new Violation(where + " must be an object");
      const rawId = item["id"];
      if (typeof rawId !== "string") throw new Violation(where + ".id must be a string");
      const layer = readLayer(item, where, OVERLAY_KEYS, catalog, warn);
      if (!timingId(rawId)) {
        warn(where + ".id is not a valid ID; overlay dropped");
        continue;
      }
      if (!layer) continue;
      if (seenIds.has(rawId)) {
        warn(where + ".id \"" + rawId + "\" duplicates an earlier overlay; dropped");
        continue;
      }
      seenIds.add(rawId);
      overlays.push({ id: rawId, ...layer });
    }
    state.overlays = overlays;
  }

  if (Object.hasOwn(raw, "gaze") && raw["gaze"] !== undefined) {
    const rawGaze = raw["gaze"];
    if (typeof rawGaze === "string" && gazeId(rawGaze)) state.gaze = rawGaze;
    else if (isRecord(rawGaze) && rawGaze["target"] === "dir" &&
      typeof rawGaze["x"] === "number" && Number.isFinite(rawGaze["x"]) &&
      typeof rawGaze["y"] === "number" && Number.isFinite(rawGaze["y"]) &&
      (rawGaze["weight"] === undefined || (typeof rawGaze["weight"] === "number" && Number.isFinite(rawGaze["weight"])))) {
      state.gaze = { target: "dir", x: clamp(rawGaze["x"], -1, 1), y: clamp(rawGaze["y"], -1, 1),
        weight: rawGaze["weight"] === undefined ? 1 : clamp(rawGaze["weight"], 0, 1) };
    }
    else warn("mixer.gaze is not a valid gaze target; dropped");
  }

  if (Object.hasOwn(raw, "expression") && raw["expression"] !== undefined) {
    const rawExpr = raw["expression"];
    if (typeof rawExpr !== "string") throw new Violation("mixer.expression must be a string");
    if (!timingId(rawExpr)) {
      warn("mixer.expression is not a valid ID; dropped");
    } else if (!catalogAllowsExpression(catalog.expressions, rawExpr)) {
      warn("mixer.expression \"" + rawExpr + "\" is not in the pack catalog; dropped");
    } else {
      state.expression = rawExpr;
    }
  }

  if (Object.hasOwn(raw, "spawns") && raw["spawns"] !== undefined) {
    const rawSpawns = raw["spawns"];
    if (!Array.isArray(rawSpawns)) throw new Violation("mixer.spawns must be an array");
    if (rawSpawns.length > MIXER_SPAWNS_MAX) {
      throw new Violation("mixer.spawns holds more than " + MIXER_SPAWNS_MAX + " entries");
    }
    const spawns: MixerSpawn[] = [];
    for (let i = 0; i < rawSpawns.length; i++) {
      const item = rawSpawns[i];
      const where = "mixer.spawns[" + i + "]";
      if (!isRecord(item)) throw new Violation(where + " must be an object");
      const seq = seqInt(item["seq"], where + ".seq");
      const spawn = validateSpawn(item, catalog, warn, where, true);
      if (spawn) spawns.push({ ...spawn, seq });
    }
    state.spawns = spawns;
  }

  if (Object.hasOwn(raw, "nextTickMs") && raw["nextTickMs"] !== undefined) {
    const nextTick = finiteNumber(raw["nextTickMs"], "mixer.nextTickMs");
    state.nextTickMs = clamp(nextTick, MIXER_NEXT_TICK_MIN_MS, MIXER_NEXT_TICK_MAX_MS);
  }

  return state;
}

/**
 * Validates a returned MixerState or { fallback: true } against the contract
 * and pack catalog. null / undefined represents a hold (state: null).
 * Returns a fresh plain object with defaults applied and numbers clamped.
 */
export function validateMixerState(raw: unknown, catalog: MixerCatalog): MixerStateValidation {
  const warnings: string[] = [];
  try {
    const state = validate(raw, catalog, warnings);
    return { ok: true, state, warnings };
  } catch (err) {
    if (err instanceof Violation) return { ok: false, error: err.message };
    return { ok: false, error: "mixer state could not be read" };
  }
}
