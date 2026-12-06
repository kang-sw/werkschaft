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
  onMark?(name: string, timeSec?: number): void;
  range?: readonly [number, number];
  loop?: boolean;
  legacy?: Parameters<CompiledLegacyClip["sample"]>[1];
}

interface PooledState {
  source: FrameSource;
  tracks: TrackSample[];
  samples: Map<string, TrackSample>;
  releaseFroms: Map<string, NonNullable<TrackSample["releaseFrom"]>>;
  valueFrame: ValueFrame;
  beforeValueFrame: ValueFrame;
  childScope: Scope;
  childHooks: EvaluateOptions;
}

interface State {
  previous: number | undefined;
  tracks: Map<string, TrackMemory>;
  phases: ValueFrame["phases"];
  children: Map<BlendInstance, State>;
  weights: Map<BlendInstance, number>;
  groups: Map<string, object>;
  pooled?: PooledState;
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

function copyTimeline(target: Pick<ValueFrame, "timelineKey" | "timelineReplay" | "timelineRate" | "timelineOffset">, source: Scope | ValueFrame): void {
  target.timelineKey = source.timelineKey;
  target.timelineReplay = source.timelineReplay;
  target.timelineRate = source.timelineRate;
  target.timelineOffset = source.timelineOffset;
}

function newState(): State {
  return { previous: undefined, tracks: new Map(), phases: new Map(), children: new Map(), weights: new Map(), groups: new Map() };
}

function ensurePooled(state: State, inputs: ValueInputs): PooledState {
  if (state.pooled) return state.pooled;
  const tracks: TrackSample[] = [];
  const source: FrameSource = { mode: "override", mask: "touched", weight: 1, mirror: false, tracks };
  const valueFrame: ValueFrame = { total: 0, scrub: false, inputs, phases: state.phases };
  const beforeValueFrame: ValueFrame = { total: 0, scrub: false, inputs, phases: state.phases };
  state.pooled = {
    source, tracks, samples: new Map(), releaseFroms: new Map(),
    valueFrame, beforeValueFrame,
    childScope: { mode: "override", weight: 1, mirror: false },
    childHooks: {},
  };
  return state.pooled;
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
  pooled?: PooledState,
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
      const fraction = transitionFraction(before.cue - prior.tick, prior.duration);
      if (pooled) {
        let rf = pooled.releaseFroms.get(key);
        if (!rf) {
          rf = {
            cue: prior, previous: track[i - 1], fraction,
            totalAtCue: Math.max(0, before.total - (before.cue - prior.tick)) / 1000,
            frame: { ...valueFrame, total: before.total / 1000, scrub: true },
          };
          pooled.releaseFroms.set(key, rf);
        } else {
          rf.cue = prior;
          rf.previous = track[i - 1];
          rf.fraction = fraction;
          rf.totalAtCue = Math.max(0, before.total - (before.cue - prior.tick)) / 1000;
          copyTimeline(rf.frame, valueFrame);
          rf.frame.total = before.total / 1000;
          rf.frame.scrub = true;
          rf.frame.inputs = valueFrame.inputs;
          rf.frame.phases = valueFrame.phases;
        }
        releaseFrom = rf;
      } else {
        releaseFrom = {
          cue: prior, previous: track[i - 1], fraction,
          totalAtCue: Math.max(0, before.total - (before.cue - prior.tick)) / 1000,
          frame: { ...valueFrame, total: before.total / 1000, scrub: true },
        };
      }
    }
  }
  const view = selectClock(cue, clock, before, loop);
  let frame: ValueFrame;
  if (view === clock) frame = valueFrame;
  else if (pooled) {
    copyTimeline(pooled.beforeValueFrame, valueFrame);
    pooled.beforeValueFrame.total = view.total / 1000;
    pooled.beforeValueFrame.scrub = valueFrame.scrub;
    pooled.beforeValueFrame.inputs = valueFrame.inputs;
    pooled.beforeValueFrame.phases = valueFrame.phases;
    frame = pooled.beforeValueFrame;
  } else {
    frame = { ...valueFrame, total: view.total / 1000 };
  }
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
  const fraction = transitionFraction(view.cue - cue.tick, cue.duration);
  const totalAtCue = Math.max(0, view.total - (view.cue - cue.tick)) / 1000;
  if (pooled) {
    let sample = pooled.samples.get(key);
    if (!sample) {
      sample = { cue, previous, releaseFrom, fraction, totalAtCue, blendWeight: scope.weight, maskWeight, frame, memory: trackMemory };
      pooled.samples.set(key, sample);
    } else {
      sample.cue = cue;
      sample.previous = previous;
      sample.releaseFrom = releaseFrom;
      sample.fraction = fraction;
      sample.totalAtCue = totalAtCue;
      sample.blendWeight = scope.weight;
      sample.maskWeight = maskWeight;
      sample.frame = frame;
      sample.memory = trackMemory;
    }
    return sample;
  }
  return {
    cue, previous, releaseFrom, fraction, totalAtCue,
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

  let activeOnMark: EvaluateOptions["onMark"];
  let marksRemaining = 0;
  const cappedOnMark = (name: string, timeSec: number) => {
    if (marksRemaining > 0) {
      --marksRemaining;
      activeOnMark?.(name, timeSec);
    }
  };
  const pooledRootScope: Scope = { mode: "override", mirror: false, weight: 1 };
  const pooledRootHooks: EvaluateOptions = {};
  const pooledLoop: [number, number] = [0, 0];
  const pooledLegacyOpts: NonNullable<EvaluateOptions["legacy"]> = {};

  function evaluate(
    ref: string,
    total: number,
    state: State,
    inputs: ValueInputs,
    options: EvaluateOptions,
    scope: Scope,
    sources: FrameSource[],
    inducedLoop: Loop | null | undefined,
    isRoot: boolean,
    pooled: boolean,
  ): boolean {
    const clip = program.clips.get(ref);
    if (!clip) {
      const compiled = legacy.get(ref);
      if (!compiled) throw new Error(`missing clip ${ref}`);
      let sampleSec = total / 1000;
      let sampleLoop = inducedLoop === undefined ? options.legacy?.loop : inducedLoop !== null;
      let forcedDone: boolean | undefined;
      if (isRoot && options.range) {
        const [rStart, rEnd] = options.range;
        const rLoop = options.loop === true && rEnd > rStart;
        sampleLoop = rLoop;
        if (rLoop) {
          sampleSec = sampleSec < rEnd ? Math.max(rStart, sampleSec) : rStart + ((sampleSec - rStart) % (rEnd - rStart));
          forcedDone = false;
        } else {
          forcedDone = sampleSec >= rEnd;
          sampleSec = Math.min(rEnd, Math.max(rStart, sampleSec));
        }
      } else if (isRoot && options.loop !== undefined) {
        sampleLoop = options.loop;
      }
      let sample: LegacySample;
      if (pooled) {
        pooledLegacyOpts.duration_s = options.legacy?.duration_s;
        pooledLegacyOpts.resolveFingers = options.legacy?.resolveFingers;
        pooledLegacyOpts.loop = sampleLoop === undefined ? options.legacy?.loop : sampleLoop;
        sample = compiled.sample(sampleSec, pooledLegacyOpts);
      } else {
        sample = compiled.sample(sampleSec, {
          ...options.legacy,
          ...(sampleLoop === undefined ? {} : { loop: sampleLoop }),
        });
      }
      if (pooled) {
        const pool = ensurePooled(state, inputs);
        pool.tracks.length = 0;
        const src = pool.source;
        src.mode = scope.mode;
        src.mask = "touched";
        src.weight = scope.weight;
        src.side = scope.side;
        src.mirror = scope.mirror;
        src.overrideGroup = scope.overrideGroup;
        src.legacy = sample;
        sources.push(src);
      } else {
        sources.push({ ...scope, mask: "touched", tracks: [], legacy: sample });
      }
      return forcedDone ?? sample.done;
    }

    let duration = clip.duration;
    let loop = inducedLoop === undefined ? clip.loop : inducedLoop;
    let release = options.release === undefined ? undefined : safeClock(milliseconds(options.release));
    let rangeStart = 0;
    let markTo = total;
    if (isRoot && options.range) {
      rangeStart = safeClock(milliseconds(options.range[0]));
      const rangeEnd = safeClock(milliseconds(options.range[1]));
      duration = rangeEnd;
      if (options.loop === true && rangeEnd > rangeStart) {
        if (pooled) {
          pooledLoop[0] = rangeStart;
          pooledLoop[1] = rangeEnd;
          loop = pooledLoop;
        } else {
          loop = [rangeStart, rangeEnd];
        }
      } else {
        loop = null;
      }
      release = undefined;
      if (!loop) markTo = Math.min(total, rangeEnd);
    } else if (isRoot && options.loop !== undefined) {
      if (options.loop) {
        if (clip.loop) loop = clip.loop;
        else if (clip.duration > 0) {
          if (pooled) {
            pooledLoop[0] = 0;
            pooledLoop[1] = clip.duration;
            loop = pooledLoop;
          } else {
            loop = [0, clip.duration];
          }
        } else loop = null;
      } else {
        loop = null;
      }
    }

    const clock = cueClock(total, duration, loop, release);
    const before = clock.released && loop && release !== undefined
      ? cueClock(Math.max(0, release - 1e-7), duration, loop)
      : undefined;
    if (!options.scrub && options.onMark) {
      const prev = state.previous ?? rangeStart;
      emitMarks(clip.marks, prev, markTo, loop, release, options.onMark);
    }
    if (!options.scrub) state.previous = markTo;

    const pool = pooled ? ensurePooled(state, inputs) : undefined;
    let frame: ValueFrame;
    let childScope: Scope;
    let tracks: TrackSample[];
    if (pool) {
      frame = pool.valueFrame;
      frame.total = total / 1000;
      frame.scrub = options.scrub === true;
      frame.inputs = inputs;
      frame.phases = state.phases;
      childScope = pool.childScope;
      childScope.mode = clip.mode === "add" ? "add" : scope.mode;
      childScope.weight = scope.weight;
      childScope.side = scope.side;
      childScope.mirror = scope.mirror;
      childScope.overrideGroup = scope.overrideGroup;
      tracks = pool.tracks;
      tracks.length = 0;
    } else {
      frame = { total: total / 1000, scrub: options.scrub === true, inputs, phases: state.phases };
      childScope = { ...scope, mode: clip.mode === "add" ? "add" : scope.mode };
      tracks = [];
    }

    copyTimeline(frame, scope);
    copyTimeline(childScope, scope);
    for (const [key, track] of clip.tracks) {
      const sample = selectTrack(key, track, clock, before, loop, frame, state.tracks, childScope, clip.mask, pool);
      if (sample) tracks.push(sample);
    }
    if (pool) {
      const src = pool.source;
      src.mode = childScope.mode;
      src.mask = clip.mask;
      src.weight = childScope.weight;
      src.side = childScope.side;
      src.mirror = childScope.mirror;
      src.overrideGroup = childScope.overrideGroup;
      src.legacy = undefined;
      sources.push(src);
    } else {
      sources.push({ ...childScope, mask: clip.mask, tracks });
    }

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
      const timelineRate = (scope.timelineRate ?? 1) * instance.speed;
      const timelineOffset = (scope.timelineOffset ?? 0) + start / 1000 / (scope.timelineRate ?? 1);
      if (pooled) {
        const childPool = ensurePooled(child, inputs);
        const nextScope = childPool.childScope;
        copyTimeline(nextScope, scope);
        nextScope.timelineRate = timelineRate;
        nextScope.timelineOffset = timelineOffset;
        nextScope.mode = mode;
        nextScope.weight = weight;
        nextScope.side = side;
        nextScope.overrideGroup = overrideGroup;
        nextScope.mirror = scope.mirror !== instance.mirror;
        const nextHooks = childPool.childHooks;
        nextHooks.release = undefined;
        nextHooks.weight = options.weight;
        nextHooks.scrub = options.scrub;
        nextHooks.onMark = options.onMark;
        nextHooks.range = undefined;
        nextHooks.loop = undefined;
        nextHooks.legacy = options.legacy;
        evaluate(instance.ref, elapsed, child, inputs, nextHooks, nextScope, sources, instance.loop, false, true);
      } else {
        evaluate(instance.ref, elapsed, child, inputs, { ...options, release: undefined, range: undefined, loop: undefined }, {
          mode, weight, side, overrideGroup, mirror: scope.mirror !== instance.mirror,
          timelineKey: scope.timelineKey, timelineReplay: scope.timelineReplay, timelineRate, timelineOffset,
        }, sources, instance.loop, false, false);
      }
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
      let localRemaining = 256;
      const hooks = onMark ? { ...options, onMark(name: string, timeSec?: number) {
        if (localRemaining > 0) {
          --localRemaining;
          onMark(name, timeSec);
        }
      } } : options;
      const done = evaluate(root, elapsed, frameState, inputs, hooks, {
        mode: "override", mirror: false, weight: clamp(options.weight ?? 1),
        timelineKey: this,
        // Pin-boundary replay reconstructs authored poses, independent of slot fade weight.
        timelineReplay: (at, host) => this.eval(at, host, { ...options, weight: 1, scrub: true, onMark: undefined }).sources,
      }, sources, undefined, true, false);
      return { sources, done };
    },
    evalInto(total: number, inputs: ValueInputs, options: EvaluateOptions, out: FrameSource[]): boolean {
      const scrub = options.scrub === true;
      const frameState = scrub ? newState() : state;
      const elapsed = safeClock(milliseconds(Number.isFinite(total) ? Math.max(0, total) : 0));
      activeOnMark = options.onMark;
      marksRemaining = 256;
      pooledRootHooks.release = options.release;
      pooledRootHooks.weight = options.weight;
      pooledRootHooks.scrub = options.scrub;
      pooledRootHooks.onMark = activeOnMark ? cappedOnMark : undefined;
      pooledRootHooks.range = options.range;
      pooledRootHooks.loop = options.loop;
      pooledRootHooks.legacy = options.legacy;
      pooledRootScope.mode = "override";
      pooledRootScope.mirror = false;
      pooledRootScope.weight = clamp(options.weight ?? 1);
      pooledRootScope.side = undefined;
      pooledRootScope.overrideGroup = undefined;
      pooledRootScope.timelineKey = this;
      pooledRootScope.timelineRate = undefined;
      pooledRootScope.timelineOffset = undefined;
      // Pin-boundary replay uses authored weight, just like the ordinary evaluation path.
      const replayOptions = { ...options, weight: 1, scrub: true, onMark: undefined };
      pooledRootScope.timelineReplay = (at, host) => this.eval(at, host, replayOptions).sources;
      try {
        return evaluate(root, elapsed, frameState, inputs, pooledRootHooks, pooledRootScope, out, undefined, true, !scrub);
      } finally {
        activeOnMark = undefined;
      }
    },
    reset() { state = newState(); },
  };
}

export type ClipPlayback = ReturnType<typeof createPlayback>;
