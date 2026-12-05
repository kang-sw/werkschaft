import type { Program } from "./compile.ts";
import { clamp } from "./math.ts";
import { createPlayback } from "./playback.ts";
import type { ClipPlayback, EvaluateOptions, FrameSource } from "./playback.ts";
import type { ValueInputs } from "./value.ts";

export interface PlayOptions {
  token?: unknown;
  loop?: boolean;
  duration_s?: number;
  holdLast?: boolean;
  immediate?: boolean;
  startTime?: number;
}

interface Active {
  program: Program;
  playback: ClipPlayback;
  options: PlayOptions;
  elapsed: number;
  enterTime: number;
  released?: number;
  fadeOutAt?: number;
  exitWeight?: number;
  holding: boolean;
}

function isLooping(clip: Active): boolean {
  const { loop } = clip.playback.info;
  return typeof loop === "boolean" ? clip.options.loop ?? loop : loop !== null;
}

function markReleased(clip: Active): void {
  clip.holding = false;
  if (clip.released === undefined) {
    clip.released = clip.elapsed;
    if (!isLooping(clip) || typeof clip.playback.info.loop === "boolean") startFadeOut(clip);
  }
}

function startFadeOut(clip: Active): void {
  clip.exitWeight = envelope(clip);
  clip.fadeOutAt = clip.elapsed;
}

function envelope(clip: Active): number {
  const [fadeIn, fadeOut] = clip.playback.info.fade;
  const enter = fadeIn && !clip.options.immediate ? clamp(clip.enterTime * 1000 / fadeIn) : 1;
  if (clip.fadeOutAt === undefined) return enter;
  const exit = fadeOut === "hold" ? 220 : fadeOut;
  return exit === 0 ? 0 : clamp((clip.exitWeight ?? enter) - (clip.elapsed - clip.fadeOutAt) * 1000 / exit);
}

export function createPlayer() {
  let active: Active | undefined;
  let outgoing: Active | undefined;
  let completed: { program: Program; token: unknown } | undefined;

  function stepSlot(slot: Active, dt: number, inputs: ValueInputs, hooks: EvaluateOptions): { sources: FrameSource[]; finished: boolean } {
    slot.elapsed += dt;
    slot.enterTime += dt;
    const weight = envelope(slot);
    if (weight <= 0 && slot.fadeOutAt !== undefined) return { sources: [], finished: true };
    const frame = slot.playback.eval(slot.elapsed, inputs, {
      ...hooks, release: slot.released, weight,
      legacy: { ...hooks.legacy, loop: slot.options.loop, duration_s: slot.options.duration_s },
    });
    if (frame.done && slot.fadeOutAt === undefined) {
      if (slot.released === undefined && (slot.options.holdLast || slot.playback.info.fade[1] === "hold")) slot.holding = true;
      else startFadeOut(slot);
    }
    return { sources: frame.sources, finished: false };
  }

  return {
    continuity() {
      // Reactive live phases depend on input history; a seek cannot reconstruct it.
      if (!active || active.program.reactive || active.released !== undefined || active.fadeOutAt !== undefined) return null;
      const slot = active;
      const { info } = slot.playback;
      const duration = typeof info.loop === "boolean" ? slot.options.duration_s ?? info.duration / 1000 : info.duration / 1000;
      const loop: readonly [number, number] | null = Array.isArray(info.loop)
        ? [info.loop[0] / 1000, info.loop[1] / 1000] : null;
      return {
        key: slot.playback, time: slot.elapsed, duration, loop, periodic: slot.playback.periodic,
        at(total: number, inputs: ValueInputs, legacy?: EvaluateOptions["legacy"]): FrameSource[] {
          return slot.playback.eval(total, inputs, {
            scrub: true, weight: 1,
            legacy: { ...legacy, loop: slot.options.loop, duration_s: slot.options.duration_s },
          }).sources;
        },
      };
    },
    play(program: Program, options: PlayOptions = {}): boolean {
      if (active?.program === program && active.options.token === options.token && active.released === undefined) return true;
      if (completed?.program === program && completed.token === options.token) return false;
      if (active) {
        markReleased(active);
        outgoing = active;
      }
      // Reserve the worst-case expansion before activating a crossfade.
      if (outgoing && outgoing.program.expandedInstances + program.expandedInstances > 32) outgoing = undefined;
      completed = undefined;
      active = {
        program, playback: createPlayback(program), options, elapsed: options.startTime ?? 0, enterTime: 0, holding: false,
      };
      return true;
    },
    stop(immediate = false): void {
      if (immediate) {
        active = undefined;
        outgoing = undefined;
      } else if (active) markReleased(active);
      completed = undefined;
    },
    frame(dt: number, inputs: ValueInputs, hooks: EvaluateOptions = {}): FrameSource[] {
      const safeDt = Number.isFinite(dt) && dt > 0 ? Math.min(dt, 0.2) : 0.016;
      const sources: FrameSource[] = [];
      if (outgoing) {
        const frame = stepSlot(outgoing, safeDt, inputs, hooks);
        if (frame.finished) outgoing = undefined;
        else sources.push(...frame.sources);
      }
      if (active) {
        const frame = stepSlot(active, safeDt, inputs, hooks);
        if (frame.finished) {
          completed = { program: active.program, token: active.options.token };
          active = undefined;
        } else sources.push(...frame.sources);
      }
      return sources;
    },
    oneShot(): boolean {
      return active !== undefined && !isLooping(active) && !active.holding && active.fadeOutAt === undefined;
    },
    state() {
      if (!active) return null;
      return {
        key: active.playback.info.key,
        duration: active.options.duration_s ?? active.playback.info.duration / 1000,
        time: active.elapsed,
        loop: isLooping(active),
        weight: envelope(active),
        holding: active.holding,
        fadingOut: active.fadeOutAt !== undefined,
      };
    },
  };
}
