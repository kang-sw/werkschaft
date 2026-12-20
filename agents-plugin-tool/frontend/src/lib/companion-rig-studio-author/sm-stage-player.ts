// Plays a sandbox-validated CompanionIntent on Rig Studio's 3D VRM stage
// through the shared layered clip mixer.
//
// Each beat of a legacy intent (the intent itself, or each of its steps merged
// over the top-level fields the way the docked stage's runner does) is adapted
// into a declarative MixerState via legacy-adapter.ts using Studio's clipNames
// + CLASSIC_ALIASES lookup, and held for the beat's ms. A beat naming nothing
// the pack or std library has is skipped, never an error: the next beat still
// plays. Everything touching the stage and timer is injected for pure tests.

import type { LegacyBeat } from "../companion-state-machine/legacy-adapter.ts";
import type { CompanionIntent, CompanionIntentStep } from "../companion-state-machine/types.ts";

export type PlayerDeps = {
  /** The first of names that is a clip the Studio can play, as its key; null when none. */
  resolve(names: readonly string[]): string | null;
  /** Plays a resolved legacy beat through the shared layered mixer; false when unplayable. */
  playBeat(beat: LegacyBeat, resolvedClip: string, seq: number): Promise<boolean>;
  /** Stops the simulator mixer preview and restores the owner's selected clip pose. */
  halt(): void;
  /** Host lifecycle and step-start accents; no data enters the sandbox. */
  onIntent?(active: boolean): void;
  onStep?(beat: Beat, topSpawn?: CompanionIntent["spawn"]): void;
  /** A one-shot timer; returns its canceller. */
  after(ms: number, fn: () => void): () => void;
};

export type PlayOutcome = { played: number; skipped: number; cancelled: boolean };

export type IntentPlayer = {
  /**
   * Replaces any playback in progress with intent; resolves when it ends or is
   * cancelled. more: another playback follows immediately, so the preview is
   * not handed back at the end.
   */
  play(intent: CompanionIntent, more?: boolean): Promise<PlayOutcome>;
  /** Cancels playback and hands the preview back if it was touched; a no-op otherwise. */
  stop(): void;
  active(): boolean;
  /** Holds playback progression without cancelling it (replay capture): the
   * current beat timer may still fire, but no further beat starts until the
   * returned idempotent resume runs. A gated play() resolves cancelled on
   * stop(). Absent on test doubles that never hold. */
  hold?(): () => void;
};

export const BEAT_MIN_MS = 300;
export const BEAT_MAX_MS = 4000;
export const BEAT_DEFAULT_MS = 1200;

export type Beat = Omit<CompanionIntentStep, "ms"> & { ms: number };

const BEAT_FIELDS = ["pose", "expression", "gesture", "gaze", "fx", "clip", "stage", "prop"] as const;

/** The intent as timed beats: its steps over its top-level fields, or one beat of durationMs. */
export function beatsOf(intent: CompanionIntent): Beat[] {
  const top: { [key: string]: unknown } = {};
  for (const field of BEAT_FIELDS) if (intent[field] !== undefined) top[field] = intent[field];
  const steps: { ms?: number }[] = intent.steps?.length ? intent.steps : Object.keys(top).length || intent.spawn ? [{ ms: intent.durationMs }] : [];
  return steps.map(step => {
    const ms = Number(step.ms);
    return { ...top, ...step, ms: Number.isFinite(ms) && ms > 0 ? Math.min(BEAT_MAX_MS, Math.max(BEAT_MIN_MS, ms)) : BEAT_DEFAULT_MS } as Beat;
  });
}

/**
 * The classic stage's pose and gesture names that the std library spells
 * differently. A name with no std clip at all (cup_hands, a hand shape on the
 * classic rig) is left out: its beat falls through to its pose.
 */
export const CLASSIC_ALIASES: { readonly [name: string]: string } = Object.freeze({
  stand: "std:pose/idle-relaxed",
  typing: "std:motion/laptop_work",
});

/** Candidate clip keys for a beat, most specific first; a bare name also tries the std library and its alias. */
export function clipNames(beat: Pick<LegacyBeat, "clip" | "gesture" | "pose">): string[] {
  const out: string[] = [];
  for (const name of [beat.clip, beat.gesture, beat.pose]) {
    if (typeof name !== "string" || !name || out.includes(name)) continue;
    out.push(name);
    if (name.startsWith("std:")) continue;
    out.push("std:pose/" + name, "std:motion/" + name, "std:hand/" + name);
    const alias = Object.hasOwn(CLASSIC_ALIASES, name) ? CLASSIC_ALIASES[name] : undefined;
    if (alias) out.push(alias);
  }
  return out;
}

export function createIntentPlayer(deps: PlayerDeps): IntentPlayer {
  let generation = 0;
  let seq = 0;
  let running = false;
  let holdCount = 0;
  let holdWaiters: Array<() => void> = [];
  /** Whether this playback asked the mixer to start anything; halt() only follows a touch. */
  let touched = false;
  let cancelTimer: (() => void) | null = null;
  let wake: (() => void) | null = null;

  function releaseHolds(): void {
    const waiters = holdWaiters;
    holdWaiters = [];
    for (const resolve of waiters) resolve();
  }

  async function holdGate(mine: number): Promise<void> {
    while (holdCount > 0 && mine === generation) {
      await new Promise<void>(resolve => { holdWaiters.push(resolve); });
    }
  }

  /** Ends the current playback's waits; the preview is left as it is. */
  function cancel(): void {
    generation++;
    cancelTimer?.();
    cancelTimer = null;
    wake?.();
    wake = null;
    releaseHolds();
    running = false;
    deps.onIntent?.(false);
  }

  /** Cancels, and hands the preview back if this player ever touched it. */
  function stop(): void {
    cancel();
    if (touched) {
      touched = false;
      deps.halt();
    }
  }

  function hold(): () => void {
    holdCount++;
    let released = false;
    return () => {
      if (released) return;
      released = true;
      holdCount = Math.max(0, holdCount - 1);
      if (holdCount === 0) releaseHolds();
    };
  }

  return {
    async play(intent, more = false) {
      // A new playback takes over the preview as it stands: no halt in between.
      cancel();
      const mine = generation;
      running = true;
      deps.onIntent?.(true);
      const outcome: PlayOutcome = { played: 0, skipped: 0, cancelled: false };
      let first = true;
      for (const beat of beatsOf(intent)) {
        await holdGate(mine);
        if (mine !== generation) {
          outcome.cancelled = true;
          return outcome;
        }
        const key = deps.resolve(clipNames(beat));
        let ok = false;
        if (key) {
          touched = true;
          try {
            ok = await deps.playBeat(beat, key, ++seq);
          } catch {
            ok = false;
          }
        }
        if (mine !== generation) {
          outcome.cancelled = true;
          return outcome;
        }
        deps.onStep?.(beat, first ? intent.spawn : undefined);
        first = false;
        if (ok) outcome.played++;
        else outcome.skipped++;
        await new Promise<void>(resolve => {
          wake = resolve;
          cancelTimer = deps.after(beat.ms, () => resolve());
        });
        if (mine !== generation) {
          outcome.cancelled = true;
          return outcome;
        }
      }
      running = false;
      deps.onIntent?.(false);
      cancelTimer = null;
      wake = null;
      // more: another playback follows at once, so the preview stays as it is.
      if (touched && !more) {
        touched = false;
        deps.halt();
      }
      return outcome;
    },
    stop,
    active: () => running,
    hold,
  };
}
