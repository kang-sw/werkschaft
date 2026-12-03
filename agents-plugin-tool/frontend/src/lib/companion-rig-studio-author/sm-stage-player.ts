// Plays a sandbox-validated CompanionIntent on Rig Studio's 3D VRM stage.
//
// The Studio stage plays clips, so each beat of an intent (the intent itself,
// or each of its steps, merged over the top-level fields the way the docked
// stage's runner does) is resolved to a playable clip key through its clip,
// gesture, then pose name, and held for the beat's ms. A beat naming nothing
// the pack or the std library has is skipped, never an error: the next beat
// still plays. Expression, gaze, and prop ride inside the clip itself.
//
// Everything that touches the page (clip lookup, selecting and starting a
// clip, the timer) is injected, so the timing and cancellation are tested
// without a stage.

import type { CompanionIntent, CompanionIntentStep } from "../companion-state-machine/types.ts";

export type PlayerDeps = {
  /** The first of names that is a clip the Studio can play, as its key; null when none. */
  resolve(names: readonly string[]): string | null;
  /** Select key from its start on the stage and play it. */
  start(key: string): Promise<void>;
  /** Stop the stage's playback without changing the selection. */
  halt(): void;
  /** A one-shot timer; returns its canceller. */
  after(ms: number, fn: () => void): () => void;
};

export type PlayOutcome = { played: number; skipped: number; cancelled: boolean };

export type IntentPlayer = {
  /**
   * Replaces any playback in progress with intent; resolves when it ends or is
   * cancelled. more: another playback follows immediately, so the stage is not
   * handed back at the end.
   */
  play(intent: CompanionIntent, more?: boolean): Promise<PlayOutcome>;
  /** Cancels playback and hands the stage back if it was touched; a no-op otherwise. */
  stop(): void;
  active(): boolean;
};

export const BEAT_MIN_MS = 300;
export const BEAT_MAX_MS = 4000;
export const BEAT_DEFAULT_MS = 1200;

type Beat = Omit<CompanionIntentStep, "ms"> & { ms: number };

const BEAT_FIELDS = ["pose", "expression", "gesture", "gaze", "fx", "clip", "stage", "prop"] as const;

/** The intent as timed beats: its steps over its top-level fields, or one beat of durationMs. */
export function beatsOf(intent: CompanionIntent): Beat[] {
  const top: { [key: string]: unknown } = {};
  for (const field of BEAT_FIELDS) if (intent[field] !== undefined) top[field] = intent[field];
  const steps: { ms?: number }[] = intent.steps?.length ? intent.steps : Object.keys(top).length ? [{ ms: intent.durationMs }] : [];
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
export function clipNames(beat: Beat): string[] {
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
  let running = false;
  /** Whether this playback asked the stage to start anything; halt() only follows a touch. */
  let touched = false;
  let cancelTimer: (() => void) | null = null;
  let wake: (() => void) | null = null;

  /** Ends the current playback's waits; the stage is left as it is. */
  function cancel(): void {
    generation++;
    cancelTimer?.();
    cancelTimer = null;
    wake?.();
    wake = null;
    running = false;
  }

  /** Cancels, and hands the stage back if this player ever touched it. */
  function stop(): void {
    cancel();
    if (touched) {
      touched = false;
      deps.halt();
    }
  }

  return {
    async play(intent, more = false) {
      // A new playback takes over the stage as it stands: no halt in between.
      cancel();
      const mine = generation;
      running = true;
      const outcome: PlayOutcome = { played: 0, skipped: 0, cancelled: false };
      for (const beat of beatsOf(intent)) {
        let key = deps.resolve(clipNames(beat));
        if (key) {
          touched = true;
          try {
            await deps.start(key);
          } catch {
            key = null;
          }
        }
        if (mine !== generation) {
          outcome.cancelled = true;
          return outcome;
        }
        if (key) outcome.played++;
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
      cancelTimer = null;
      wake = null;
      // more: another playback follows at once, so the stage stays as it is.
      if (touched && !more) {
        touched = false;
        deps.halt();
      }
      return outcome;
    },
    stop,
    active: () => running,
  };
}
