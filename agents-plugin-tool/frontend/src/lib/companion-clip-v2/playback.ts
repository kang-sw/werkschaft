import { cueClock, emitMarks, latestAt, milliseconds, safeClock } from "./clock.ts";
import type { CueClock, Loop } from "./clock.ts";
import type { BlendInstance, CompiledClip, Cue, Mask, Mode, Program, Side } from "./compile.ts";
import { compileLegacyClip } from "./legacy-sample.ts";
import type { CompiledLegacyClip, LegacySample } from "./legacy-sample.ts";
import { clamp, ease } from "./math.ts";
import type { TrackMemory, TrackSample } from "./track.ts";
import type { ValueFrame, ValueInputs, ValueProgram } from "./value.ts";

export interface FrameSource {
  mode: Mode;
  mask: Mask;
  weight: number;
  side?: Side;
  mirror: boolean;
  tracks: TrackSample[];
  legacy?: LegacySample;
  overrideGroup?: object;
}

export interface EvaluateOptions {
  release?: number;
  weight?: number;
  scrub?: boolean;
  onMark?(name: string): void;
  legacy?: Parameters<CompiledLegacyClip["sample"]>[1];
}

interface State {
  previous: number;
  tracks: Map<string, TrackMemory>;
  phases: ValueFrame["phases"];
  children: Map<BlendInstance, State>;
  weights: Map<BlendInstance, number>;
  groups: Map<string, object>;
}

interface Scope extends Pick<ValueFrame, "timelineKey" | "timelineReplay"> {
  timelineRate?: number;
  timelineOffset?: number;
  mode: Mode;
  weight: number;
  side?: Side;
  mirror: boolean;
  overrideGroup?: object;
}

function newState(): State {
  return { previous: 0, tracks: new Map(), phases: new Map(), children: new Map(), weights: new Map(), groups: new Map() };
}

function transitionFraction(elapsed: number, duration: number): number {
  return duration > 0 ? clamp(elapsed / duration) : 1;
}

function selectClock(cue: { tick: number }, clock: CueClock, before: CueClock | undefined, loop: Loop | null): CueClock {
  return before && loop && cue.tick < loop[1] ? before : clock;
}

function eligible(tick: number, clock: CueClock, before: CueClock | undefined, loop: Loop | null): boolean {
  return tick <= selectClock({ tick }, clock, before, loop).cue;
}

function selectTrack(
  key: string,
  track: readonly Cue[],
  clock: CueClock,
  before: CueClock | undefined,
  loop: Loop | null,
  valueFrame: ValueFrame,
  memory: State["tracks"],
  scope: Scope,
  mask: Mask,
): TrackSample | undefined {
  let index = latestAt(track, clock.cue, cue => cue.tick);
  if (index < 0) return undefined;
  const end = loop?.[1];
  if (before && end !== undefined && track[index]!.tick < end) {
    index = latestAt(track, before.cue, cue => cue.tick);
    if (index < 0) return undefined;
  }
  const cue = track[index]!;
  const previous = track[index - 1];
  let releaseFrom: TrackSample["releaseFrom"];
  if (before && end !== undefined && cue.tick >= end && (!previous || previous.tick < end)) {
    const i = latestAt(track, before.cue, item => item.tick);
    const prior = track[i];
    if (prior) {
      releaseFrom = {
        cue: prior, previous: track[i - 1],
        totalAtCue: Math.max(0, before.total - (before.cue - prior.tick)) / 1000,
        fraction: transitionFraction(before.cue - prior.tick, prior.duration),
        frame: { ...valueFrame, total: before.total / 1000, scrub: true },
      };
    }
  }
  const view = selectClock(cue, clock, before, loop);
  const frame = view === clock ? valueFrame : { ...valueFrame, total: view.total / 1000 };
  let trackMemory = memory.get(key);
  if (!trackMemory || valueFrame.scrub) {
    trackMemory = {};
    if (!valueFrame.scrub) memory.set(key, trackMemory);
  }
  const first = track[0]!;
  // Looping a cue can repeat its transition without giving up L1 ownership.
  const introClock = before ?? clock;
  const maskTime = loop && first.tick < loop[1] && introClock.cycle > 0 ? introClock.total : view.cue;
  const maskWeight = mask === "touched"
    ? transitionFraction(maskTime - first.tick, first.duration)
    : 1;
  return {
    cue, previous, releaseFrom, fraction: transitionFraction(view.cue - cue.tick, cue.duration),
    totalAtCue: Math.max(0, view.total - (view.cue - cue.tick)) / 1000,
    blendWeight: scope.weight, maskWeight, frame, memory: trackMemory,
  };
}

function blendWeight(instance: BlendInstance, clock: CueClock, before: CueClock | undefined, loop: Loop | null, frame: ValueFrame, state: State): number {
  const tick = selectClock(instance, clock, before, loop).cue;
  let weight = 1;
  if (instance.weight) {
    const dynamic = (instance.weight as ValueProgram).eval(frame);
    if (typeof dynamic === "number") {
      weight = clamp(dynamic);
      if (!frame.scrub) state.weights.set(instance, weight);
    } else weight = frame.scrub ? 0 : state.weights.get(instance) ?? 0;
  }
  const intro = transitionFraction(tick - instance.tick, instance.duration);
  weight *= intro >= 1 ? 1 : clamp(ease(intro, instance.ease));
  const stop = instance.stop;
  if (stop && eligible(stop.tick, clock, before, loop)) {
    const exitT = selectClock(stop, clock, before, loop).cue;
    const outro = transitionFraction(exitT - stop.tick, stop.duration);
    weight *= outro >= 1 ? 0 : 1 - clamp(ease(outro, stop.ease));
  }
  return weight;
}

export function createPlayback(program: Program) {
  let state = newState();
  const legacy = new Map<string, CompiledLegacyClip>();
  for (const [ref, source] of program.closure.clips) {
    if (source.source === "v1") legacy.set(ref, compileLegacyClip(source.document));
  }

  function evaluate(ref: string, total: number, state: State, inputs: ValueInputs, options: EvaluateOptions, scope: Scope, sources: FrameSource[], inducedLoop?: Loop | null): boolean {
    const clip = program.clips.get(ref);
    if (!clip) {
      const compiled = legacy.get(ref);
      if (!compiled) throw new Error(`missing clip ${ref}`);
      const sample = compiled.sample(total / 1000, {
        ...options.legacy,
        ...(inducedLoop === undefined ? {} : { loop: inducedLoop !== null }),
      });
      sources.push({ ...scope, mask: "touched", tracks: [], legacy: sample });
      return sample.done;
    }
    const loop = inducedLoop === undefined ? clip.loop : inducedLoop;
    const release = options.release === undefined ? undefined : safeClock(milliseconds(options.release));
    const clock = cueClock(total, clip.duration, loop, release);
    const before = clock.released && loop && release !== undefined
      ? cueClock(Math.max(0, release - 1e-7), clip.duration, loop)
      : undefined;
    if (!options.scrub && options.onMark) emitMarks(clip.marks, state.previous, total, loop, release, options.onMark);
    if (!options.scrub) state.previous = total;
    const frame = { total: total / 1000, scrub: options.scrub === true, inputs, phases: state.phases,
      timelineRate: scope.timelineRate, timelineOffset: scope.timelineOffset,
      timelineKey: scope.timelineKey, timelineReplay: scope.timelineReplay };
    const childScope: Scope = { ...scope, mode: clip.mode === "add" ? "add" : scope.mode };
    const tracks: TrackSample[] = [];
    for (const [key, track] of clip.tracks) {
      const sample = selectTrack(key, track, clock, before, loop, frame, state.tracks, childScope, clip.mask);
      if (sample) tracks.push(sample);
    }
    sources.push({ ...childScope, mask: clip.mask, tracks });

    for (const instance of clip.blends) {
      if (!eligible(instance.tick, clock, before, loop)) continue;
      const weight = blendWeight(instance, clock, before, loop, frame, state) * scope.weight;
      if (weight <= 0) continue;
      let child = state.children.get(instance);
      if (!child) state.children.set(instance, child = newState());
      // Child phase follows the parent total clock throughout loop cycles.
      const start = release !== undefined && clock.released && loop && instance.tick >= loop[1]
        ? release + instance.tick - loop[1] : instance.tick;
      const elapsed = safeClock(milliseconds(Math.max(0, total - start) / 1000 * instance.speed));
      const side = instance.side ?? scope.side;
      const mode = childScope.mode === "add" ? "add" : instance.mode;
      let overrideGroup = scope.overrideGroup;
      if (mode === "override" && instance.overrideSlot && !overrideGroup) {
        overrideGroup = state.groups.get(instance.overrideSlot);
        if (!overrideGroup) state.groups.set(instance.overrideSlot, overrideGroup = {});
      }
      evaluate(instance.ref, elapsed, child, inputs, { ...options, release: undefined }, {
        mode, weight, side, overrideGroup, mirror: scope.mirror !== instance.mirror,
        timelineKey: scope.timelineKey, timelineReplay: scope.timelineReplay,
        timelineRate: (scope.timelineRate ?? 1) * instance.speed,
        timelineOffset: (scope.timelineOffset ?? 0) + start / 1000 / (scope.timelineRate ?? 1),
      }, sources, instance.loop);
    }
    return clock.done;
  }

  const root = program.closure.root;
  const info: CompiledClip | CompiledLegacyClip | undefined = program.clips.get(root) ?? legacy.get(root);
  if (!info) throw new Error(`missing root clip ${root}`);
  // Only fold a root cycle when every total-time input provably repeats.
  // Child clocks have their own periods; conservatively replay them unwrapped.
  function repeats(value: unknown, period: number): boolean {
    if (!value || typeof value !== "object") return true;
    if (!Array.isArray(value)) return Object.values(value).every(v => repeats(v, period));
    if (["blend", "noise", "clock", "sig"].includes(typeof value[0] === "string" ? value[0] : "")) return false;
    if (value[0] === "osc" || value[0] === "pulse") {
      const cycles = typeof value[2] === "number" ? value[2] * period : NaN;
      if (!Number.isFinite(cycles) || Math.abs(cycles - Math.round(cycles)) > 1e-9) return false;
    }
    return value.every(v => repeats(v, period));
  }
  const periodic = Array.isArray(info.loop) && repeats(program.closure.clips.get(root)?.document, (info.loop[1] - info.loop[0]) / 1000);
  return {
    info, periodic,
    eval(total: number, inputs: ValueInputs, options: EvaluateOptions = {}): { sources: FrameSource[]; done: boolean } {
      const frameState = options.scrub ? newState() : state;
      const elapsed = safeClock(milliseconds(Number.isFinite(total) ? Math.max(0, total) : 0));
      const sources: FrameSource[] = [];
      const onMark = options.onMark;
      let marksRemaining = 256;
      const hooks = onMark ? { ...options, onMark(name: string) {
        if (marksRemaining > 0) {
          --marksRemaining;
          onMark(name);
        }
      } } : options;
      const done = evaluate(root, elapsed, frameState, inputs, hooks, {
        mode: "override", mirror: false, weight: clamp(options.weight ?? 1),
        timelineKey: this,
        timelineReplay: (at, host) => this.eval(at, host, { ...options, scrub: true, onMark: undefined }).sources,
      }, sources);
      return { sources, done };
    },
    reset() { state = newState(); },
  };
}

export type ClipPlayback = ReturnType<typeof createPlayback>;
