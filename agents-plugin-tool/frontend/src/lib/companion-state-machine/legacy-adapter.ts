// Host-side legacy beat adapter: translates a classic runner / built-in /
// directed beat into a declarative MixerState using an injected clip resolver.
//
// Shared by the live host (injecting its selection() action lookup so poses
// like "stand" omit base and keep the passive sentinel / procedural desk reach)
// and Rig Studio (injecting its clipNames + CLASSIC_ALIASES lookup).

import type { CompanionIntentStep, MixerLayer, MixerState } from "./types.ts";

/** Subset of a classic runner beat or intent step needed to build a MixerState. */
export type LegacyBeat = Partial<Pick<CompanionIntentStep, "clip" | "gesture" | "pose" | "expression" | "gaze">> & {
  seq?: number;
  section?: string;
  overlay?: string;
  overlaySeq?: number;
};

/**
 * Resolved clip target for a legacy beat:
 * - string: clip key to play as the base layer (clip-default fades)
 * - { clip, loop?, seq? }: clip key plus optional layer hints
 * - null / undefined: no base clip (leaves `base` omitted so passive sentinel / procedural pose applies)
 */
export type LegacyClipResolution =
  | string
  | Pick<MixerLayer, "clip" | "loop" | "seq">
  | null
  | undefined;

export type LegacyClipResolver = (beat: LegacyBeat) => LegacyClipResolution;

/** Reserved host overlay id; script overlays with this id must be filtered before merging. */
export const DIRECTED_OVERLAY_ID = "directed";

export interface LegacyBeatOptions {
  /** Monotonic trigger sequence to re-trigger the same clip key. */
  seq?: number;
  /** Optional passive sentinel clip key when the beat resolves no action clip. */
  passiveClip?: string | null;
  /** Explicit live-pack overlay lookup. Absent or falsy resolution omits the overlay. */
  resolveOverlay?: (key: string) => string | null | undefined;
}

function nonEmpty(value: unknown): string | undefined {
  return typeof value === "string" && value.length > 0 ? value : undefined;
}

function validSeq(value: unknown): number | undefined {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0 ? value : undefined;
}

/**
 * Live action lookup key for a legacy beat: `clip`, then `gesture`, never `pose`.
 * Poses such as `"stand"` stay procedural / passive sentinel on the live stage.
 */
export function liveBeatActionKey(beat: LegacyBeat | null | undefined): string {
  if (!beat) return "";
  return nonEmpty(beat.clip) ?? nonEmpty(beat.gesture) ?? "";
}

/**
 * Converts a classic playing beat into a `MixerState` with clip-default fades.
 * Leaves `base` omitted when `resolveClip(beat)` yields null/undefined (and no
 * `options.passiveClip` is given), so the host's passive sentinel and procedural
 * layers continue as before.
 */
export function adaptLegacyBeat(
  beat: LegacyBeat | null | undefined,
  resolveClip: LegacyClipResolver,
  options?: LegacyBeatOptions,
): MixerState {
  const state: MixerState = {};
  const resolved = beat ? resolveClip(beat) : null;
  let baseClip: string | undefined;
  let baseLoop: boolean | undefined;
  let baseSeq: number | undefined;

  if (typeof resolved === "string") {
    baseClip = nonEmpty(resolved);
  } else if (resolved && typeof resolved === "object") {
    baseClip = nonEmpty(resolved.clip);
    if (typeof resolved.loop === "boolean") baseLoop = resolved.loop;
    baseSeq = validSeq(resolved.seq);
  }

  if (!baseClip) {
    baseClip = nonEmpty(options?.passiveClip);
  }

  if (baseClip) {
    const base: MixerLayer = { clip: baseClip };
    const section = nonEmpty(beat?.section);
    if (section) base.section = section;
    if (baseLoop !== undefined) base.loop = baseLoop;
    const seq = baseSeq ?? validSeq(beat?.seq) ?? validSeq(options?.seq);
    if (seq !== undefined) base.seq = seq;
    state.base = base;
  }

  const overlayKey = nonEmpty(beat?.overlay);
  const overlayClip = overlayKey ? nonEmpty(options?.resolveOverlay?.(overlayKey)) : undefined;
  if (overlayClip) {
    const overlay: MixerLayer & { id: string } = { id: DIRECTED_OVERLAY_ID, clip: overlayClip };
    // Invalid (including negative) overlay sequences are omitted, matching base seq.
    const seq = validSeq(beat?.overlaySeq);
    if (seq !== undefined) overlay.seq = seq;
    state.overlays = [overlay];
  }

  const expression = nonEmpty(beat?.expression);
  if (expression) state.expression = expression;
  const gaze = nonEmpty(beat?.gaze);
  if (gaze) state.gaze = gaze;

  return state;
}

export const beatToMixerState = adaptLegacyBeat;

export function createLegacyAdapter(resolveClip: LegacyClipResolver) {
  return {
    adapt(beat: LegacyBeat | null | undefined, options?: LegacyBeatOptions): MixerState {
      return adaptLegacyBeat(beat, resolveClip, options);
    },
  };
}
