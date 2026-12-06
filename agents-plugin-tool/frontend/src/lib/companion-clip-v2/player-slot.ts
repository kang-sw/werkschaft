import type { Program } from "./compile.ts";
import { clamp, ease } from "./math.ts";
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

export interface SlotOptions extends PlayOptions {
  fadeInMs?: number;
  fadeOutMs?: number;
  ease?: string;
  range?: readonly [number, number];
  loopOverride?: boolean;
}

export interface PlayerSlot {
  program: Program;
  playback: ClipPlayback;
  options: SlotOptions;
  elapsed: number;
  age: number;
  enterTime: number;
  released?: number;
  fadeOutAt?: number;
  exitWeight?: number;
  holding: boolean;
  speed: number;
  hooks: EvaluateOptions;
}

export function createSlot(program: Program, options: SlotOptions = {}): PlayerSlot {
  return {
    program, playback: createPlayback(program), options, elapsed: options.startTime ?? options.range?.[0] ?? 0,
    age: 0, enterTime: 0, holding: false, speed: 1, hooks: { legacy: {} },
  };
}

export function slotLooping(clip: PlayerSlot): boolean {
  if (clip.options.loopOverride !== undefined) return clip.options.loopOverride;
  const { loop } = clip.playback.info;
  return typeof loop === "boolean" ? clip.options.loop ?? loop : loop !== null;
}

export function transitionEase(u: number, name = "linear"): number {
  return ease(u, name === "in" ? "ease_in" : name === "out" ? "ease_out" : name === "inOut" ? "ease_in_out" : name);
}

export function slotEnvelope(clip: PlayerSlot): number {
  const [authoredIn, authoredOut] = clip.playback.info.fade;
  const fadeIn = clip.options.fadeInMs ?? authoredIn;
  const enter = fadeIn && !clip.options.immediate ? transitionEase(clip.enterTime * 1000 / fadeIn, clip.options.ease) : 1;
  if (clip.fadeOutAt === undefined) return enter;
  const exit = clip.options.fadeOutMs ?? (authoredOut === "hold" ? 220 : authoredOut);
  const u = exit === 0 ? 1 : clamp((clip.age - clip.fadeOutAt) * 1000 / exit);
  // Classic fades subtract a unit slope even when released during their intro.
  if (clip.options.fadeOutMs === undefined && clip.options.ease === undefined) return clamp((clip.exitWeight ?? enter) - u);
  return (clip.exitWeight ?? enter) * (1 - transitionEase(u, clip.options.ease));
}

export function fadeSlot(clip: PlayerSlot): void {
  if (clip.fadeOutAt !== undefined) return;
  clip.exitWeight = slotEnvelope(clip);
  clip.fadeOutAt = clip.age;
}

export function releaseSlot(clip: PlayerSlot, forceFade = false): void {
  clip.holding = false;
  if (clip.released === undefined) {
    clip.released = clip.elapsed;
    if (forceFade || !slotLooping(clip) || typeof clip.playback.info.loop === "boolean") fadeSlot(clip);
  } else if (forceFade) fadeSlot(clip);
}

/** Appends slot samples and returns true once the slot's exit envelope ends. */
export function stepSlot(
  slot: PlayerSlot, dt: number, inputs: ValueInputs, hooks: EvaluateOptions,
  sources: FrameSource[], pooled = false,
): boolean {
  slot.elapsed += dt * slot.speed;
  slot.age += dt;
  slot.enterTime += dt;
  const weight = slotEnvelope(slot);
  if (weight <= 0 && slot.fadeOutAt !== undefined) return true;
  const options = slot.hooks;
  options.release = slot.released;
  options.weight = weight;
  options.scrub = hooks.scrub;
  options.onMark = hooks.onMark;
  options.range = slot.options.range;
  options.loop = slot.options.loopOverride;
  Object.assign(options.legacy!, hooks.legacy);
  options.legacy!.loop = slot.options.loop;
  options.legacy!.duration_s = slot.options.duration_s;
  let done: boolean;
  if (pooled) done = slot.playback.evalInto(slot.elapsed, inputs, options, sources);
  else {
    const frame = slot.playback.eval(slot.elapsed, inputs, options);
    for (const source of frame.sources) sources.push(source);
    done = frame.done;
  }
  if (done && slot.fadeOutAt === undefined) {
    if (slot.released === undefined && (slot.options.holdLast || slot.playback.info.fade[1] === "hold")) slot.holding = true;
    else fadeSlot(slot);
  }
  return false;
}

export function slotContinuity(slot: PlayerSlot | undefined) {
  // Reactive live phases depend on input history; a seek cannot reconstruct it.
  if (!slot || slot.program.reactive || slot.released !== undefined || slot.fadeOutAt !== undefined) return null;
  const { info } = slot.playback;
  const duration = slot.options.range?.[1] ?? (typeof info.loop === "boolean" ? slot.options.duration_s ?? info.duration / 1000 : info.duration / 1000);
  const loop: readonly [number, number] | null = slot.options.range
    ? slotLooping(slot) ? slot.options.range : null
    : Array.isArray(info.loop) ? [info.loop[0] / 1000, info.loop[1] / 1000] : null;
  return {
    key: slot.playback, time: slot.elapsed, duration, loop, periodic: slot.playback.periodic,
    at(total: number, inputs: ValueInputs, legacy?: EvaluateOptions["legacy"]): FrameSource[] {
      return slot.playback.eval(total, inputs, {
        scrub: true, weight: 1, range: slot.options.range, loop: slot.options.loopOverride,
        legacy: { ...legacy, loop: slot.options.loop, duration_s: slot.options.duration_s },
      }).sources;
    },
  };
}

export function slotState(slot: PlayerSlot) {
  return {
    key: slot.playback.info.key,
    duration: slot.options.duration_s ?? slot.playback.info.duration / 1000,
    time: slot.elapsed, loop: slotLooping(slot), weight: slotEnvelope(slot),
    holding: slot.holding, fadingOut: slot.fadeOutAt !== undefined,
  };
}
