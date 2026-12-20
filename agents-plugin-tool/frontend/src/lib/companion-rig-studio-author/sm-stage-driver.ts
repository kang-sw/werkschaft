// Drives Rig Studio's 3D VRM preview for the Event Simulator through the
// shared createLayeredClipMixer without ever altering state.selectedKey,
// state.playTime, state.v2Total, or state.playing.
//
// Both declarative `update` MixerStates and legacy intents (adapted through
// legacy-adapter.ts with Studio's clipNames + CLASSIC_ALIASES lookup) flow
// through the same layered mixer as the live stage. Stopping the driver halts
// its rAF loop, clears mixer lanes, and restores the owner's selected clip at
// its untouched playhead.

import type { Program } from "../companion-clip-v2/compile.ts";
import { createLayeredClipMixer } from "../companion-clip-v2/layered-mixer.ts";
import type { LayeredClipMixer, LayeredFrameHooks, LayeredMixerState } from "../companion-clip-v2/layered-mixer.ts";
import type { FrameSource } from "../companion-clip-v2/playback.ts";
import type { ValueInputs } from "../companion-clip-v2/value.ts";
import { adaptLegacyBeat } from "../companion-state-machine/legacy-adapter.ts";
import type { LegacyBeat } from "../companion-state-machine/legacy-adapter.ts";
import type { MixerSpawn, MixerState } from "../companion-state-machine/types.ts";
import type { StudioAsset } from "./asset.ts";
import type { PlayerDeps } from "./sm-stage-player.ts";

/** Preview descriptor understood by dashboard-companion-rig-studio-preview.js. */
export interface LayeredMixerPreviewAsset {
  readonly kind: "layered-mixer";
  readonly engine: StudioAsset["engine"];
  active(): boolean;
  frame(dtSec: number, inputs: ValueInputs, hooks?: LayeredFrameHooks): FrameSource[];
  continuity(): ReturnType<LayeredClipMixer["continuity"]>;
  expression(): string | null;
  gaze(): string | null;
  reflex(): MixerState["reflex"];
  breakout(): MixerState["breakout"];
}

/** Injectable frame scheduler (production binds to the Studio stage's single rAF via createStageFrameScheduler). */
export interface MixerFrameScheduler {
  now(): number;
  requestFrame(cb: (nowMs: number) => void): () => void;
}

/** Stage handle exposing the single rAF frame-driver callback hook. */
export interface StageFrameDriverHost {
  setFrameDriver?(fn: ((nowMs: number) => void) | null): void;
}

/** The slice of Rig Studio the mixer driver touches: read-only clip access + preview render. */
export interface StudioMixerSurface {
  /** Whether clipKey is a pack clip-v2 or a std library ref the Studio can load. */
  has(clipKey: string): boolean;
  /** Synchronously reads an already-loaded (including unsaved dirty) Program for clipKey. */
  programOf(clipKey: string): Program | null;
  /** Loads a cold pack clip or std ref without modifying selection, playhead, or play state. */
  loadAsset(clipKey: string): Promise<StudioAsset | null>;
  /** Returns the clip-v2 engine module when available (any loaded asset or cached open). */
  engine(): StudioAsset["engine"] | null;
  /** True while the owner is mid-edit (gizmo drag); the stage is not ours then. */
  busy(): boolean;
  /** Renders the layered mixer preview directly to the Studio 3D stage. */
  applyPreview(asset: LayeredMixerPreviewAsset, elapsedSec: number, dtSec: number): void;
  /** Returns the 3D stage to the owner's selected clip at its untouched playhead. */
  restorePreview(): void;
  /** Pauses stage transport (without altering state.playing) while simulator owns the VRM render. */
  suspendStageTransport?(on: boolean): void;
  /** Forwarded from createLayeredClipMixer during live simulator playback (scrub stays silent). */
  onMark?(name: string, clipKey: string, timeSec: number, frameToken?: number): void;
  onDiagnostic?(message: string): void;
  onSpawn?(spawn: MixerSpawn): void;
  onState?(state: MixerState): void;
  onStop?(): void;
}

export interface StudioMixerDriver {
  /** Legacy IntentPlayer adapter wired over the same shared layered mixer. */
  deps: PlayerDeps;
  /** Applies a declarative MixerState (from update scripts or sequence row replay). */
  setMixerState(state: MixerState): void;
  /** Adapts a legacy beat through legacy-adapter.ts and plays it on the shared mixer. */
  playLegacyBeat(beat: LegacyBeat, resolvedClip: string, seq: number): Promise<boolean>;
  /** Stops mixer playback, clears lanes, and restores the owner's untouched clip preview. */
  stop(): void;
  /** True while the simulator mixer preview loop is active. */
  active(): boolean;
  /** Deterministic single frame step (used by rAF loop and parity unit tests). */
  step(dtSec: number, inputs?: ValueInputs): FrameSource[];
  /** Replay-only zero-delta sample: evaluates the current mixer pose at the
   * driver's unchanged elapsed time without advancing any lane clock.
   * Unlike step(0), which keeps the live ~1/60 s fallback, this preserves 0
   * through the layered mixer. Inert while stopped, busy, or held. */
  sampleZero(inputs?: ValueInputs): FrameSource[];
  /** Loads (or awaits in-flight loads of) every clip via warmClip so a
   * replay can sample only after all referenced programs are resident.
   * Strict (replay-only; no other callers): rejects naming every clip
   * that is still unavailable after warming, so a stale pose is never
   * captured as if the requested clip were ready. */
  ready(clips: Iterable<string>): Promise<void>;
  /** Holds this driver without stopping it: cancels the scheduled frame and
   * blocks step()/sampleZero() while preserving mixer/elapsed state and the
   * stage transport suspension. The returned resume callback (idempotent)
   * rebases the wall clock so the next scheduled frame takes the default
   * step instead of the held interval, then reschedules if still running. */
  hold(): () => void;
  /** Creates an isolated manual-scheduler driver sharing only this driver's
   * surface access (programOf/engine/loadAsset etc. via the surface), but
   * with its own independent program cache/failed/inflight/loadedRef and
   * pack epoch, live hooks cleared, and suspend/restore replaced by no-ops
   * unless `overrides` supplies replay-only callbacks. The manual driver
   * never schedules frames on its own; drive it with step()/sampleZero(). */
  createManual(overrides?: Partial<StudioMixerSurface>): StudioMixerDriver;
  /** Current layered mixer snapshot (active/outgoing/finished layers and weights). */
  mixerState(): LayeredMixerState | null;
  /** Clears cached cold programs when a clip is edited or the pack/rev changes. */
  invalidatePack(clipKey?: string): void;
}

const EMPTY_INPUTS: ValueInputs = { anchor: () => undefined };
const EMPTY_SOURCES: FrameSource[] = [];
const LIVE_FRAME_HOOKS: LayeredFrameHooks = Object.freeze({ scrub: false });

function manualFrameScheduler(): MixerFrameScheduler {
  return {
    now: () => (typeof performance !== "undefined" ? performance.now() : Date.now()),
    requestFrame: () => () => undefined,
  };
}

/** Manual (replay) surface: shared surface access from the base surface,
 * but no live hook forwarding and no transport suspend/restore side
 * effects unless the caller explicitly overrides them. Program caches
 * are not shared through the surface; each driver owns its own. */
function mergeManualSurface(base: StudioMixerSurface, overrides?: Partial<StudioMixerSurface>): StudioMixerSurface {
  return {
    ...base,
    onMark: undefined,
    onSpawn: undefined,
    onState: undefined,
    onDiagnostic: undefined,
    onStop: undefined,
    suspendStageTransport: () => undefined,
    restorePreview: () => undefined,
    ...overrides,
  };
}

/**
 * Schedules simulator mixer frames through the Studio stage's existing single
 * requestAnimationFrame loop (no second rAF loop is created).
 */
export function createStageFrameScheduler(
  getStage: () => StageFrameDriverHost | null | undefined,
  now: () => number = () => (typeof performance !== "undefined" ? performance.now() : Date.now()),
): MixerFrameScheduler {
  return {
    now,
    requestFrame(cb) {
      const stage = getStage();
      if (!stage?.setFrameDriver) return () => undefined;
      let active = true;
      const tick = (nowMs: number) => {
        if (!active) return;
        active = false;
        getStage()?.setFrameDriver?.(null);
        cb(nowMs);
      };
      stage.setFrameDriver(tick);
      return () => {
        if (!active) return;
        active = false;
        getStage()?.setFrameDriver?.(null);
      };
    },
  };
}

/**
 * Standalone manual driver for replay: the live factory with a manual
 * scheduler (never self-schedules) and a surface whose live hooks and
 * suspend/restore are cleared unless `overrides` supplies replay-only
 * callbacks. Surface access (programOf/engine/loadAsset/preview) goes
 * through the given surface; program cache/failed/inflight/loadedRef
 * and the pack epoch are this driver's own, never shared with any live
 * driver created from the same surface.
 */
export function createManualStudioMixerDriver(
  surface: StudioMixerSurface,
  after: PlayerDeps["after"],
  overrides?: Partial<StudioMixerSurface>,
): StudioMixerDriver {
  return createStudioMixerDriver(mergeManualSurface(surface, overrides), after, manualFrameScheduler());
}

/**
 * One mixer driver instance. Each driver owns its program
 * cache/failed/inflight/loadedRef and pack epoch, so a late warm
 * result or an invalidation on one driver can never poison another
 * (manual/replay) driver's next pack epoch.
 */
export function createStudioMixerDriver(
  surface: StudioMixerSurface,
  after: PlayerDeps["after"],
  scheduler: MixerFrameScheduler = manualFrameScheduler(),
): StudioMixerDriver {
  const cache = new Map<string, Program>();
  const inflight = new Map<string, Promise<Program | null>>();
  const failed = new Set<string>();
  const loadedRef: { current: StudioAsset["engine"] | null } = { current: null };
  let packGen = 0;
  let playEpoch = 0;
  let running = false;
  let elapsedSec = 0;
  let lastMs: number | null = null;
  let cancelFrame: (() => void) | null = null;
  let currentExpression: string | null = null;
  let currentGaze: string | null = null;
  let currentReflex: MixerState["reflex"];
  let currentBreakout: MixerState["breakout"];
  let previewAsset: LayeredMixerPreviewAsset | null = null;
  let previewEngine: StudioAsset["engine"] | null = null;
  let framedThisStep = false;
  let frameToken = 0;
  let holdCount = 0;
  let samplingZero = false;
  let lastSources: FrameSource[] = [];

  function warmClip(clipKey: string): Promise<Program | null> {
    if (!clipKey) return Promise.resolve(null);
    const live = surface.programOf(clipKey);
    if (live) return Promise.resolve(live);
    const cached = cache.get(clipKey);
    if (cached) return Promise.resolve(cached);
    if (failed.has(clipKey) || !surface.has(clipKey)) return Promise.resolve(null);
    const existing = inflight.get(clipKey);
    if (existing) return existing;
    const mine = packGen;
    const task = surface.loadAsset(clipKey)
      .then(asset => {
        if (mine !== packGen) return null;
        if (!asset?.program) {
          failed.add(clipKey);
          return null;
        }
        cache.set(clipKey, asset.program);
        if (asset.engine) loadedRef.current ??= asset.engine;
        return asset.program;
      })
      .catch(() => {
        if (mine === packGen) failed.add(clipKey);
        return null;
      })
      .finally(() => {
        if (inflight.get(clipKey) === task) inflight.delete(clipKey);
      });
    inflight.set(clipKey, task);
    return task;
  }

  function resolveProgram(clipKey: string): Program | null {
    const live = surface.programOf(clipKey);
    if (live) return live;
    const cached = cache.get(clipKey);
    if (cached) return cached;
    if (surface.has(clipKey) && !failed.has(clipKey) && !inflight.has(clipKey)) {
      void warmClip(clipKey);
    }
    return null;
  }

  const mixer = createLayeredClipMixer(resolveProgram, {
    onDiagnostic: message => surface.onDiagnostic?.(message),
    onMark: (name, clipKey, timeSec) => surface.onMark?.(name, clipKey, timeSec, frameToken),
    ...(surface.onSpawn ? { onSpawn: spawn => surface.onSpawn?.(spawn) } : {}),
  });

  function ensurePreviewAsset(): LayeredMixerPreviewAsset | null {
    const eng = surface.engine() ?? loadedRef.current;
    if (!eng) return null;
    if (!previewAsset || previewEngine !== eng) {
      previewEngine = eng;
      previewAsset = {
        kind: "layered-mixer",
        engine: eng,
        active: () => running,
        frame(dtSec, inputs, hooks) {
          framedThisStep = true;
          lastSources = mixer.frame(dtSec, inputs, samplingZero ? { ...hooks, zeroDt: true } : hooks);
          return lastSources;
        },
        continuity: () => mixer.continuity(),
        expression: () => currentExpression,
        gaze: () => currentGaze,
        reflex: () => currentReflex,
        breakout: () => currentBreakout,
      };
    }
    return previewAsset;
  }

  function step(dtSec: number, inputs: ValueInputs = EMPTY_INPUTS): FrameSource[] {
    if (!running || surface.busy() || holdCount > 0) return EMPTY_SOURCES;
    const safeDt = Number.isFinite(dtSec) && dtSec > 0 ? dtSec : 1 / 60;
    elapsedSec += safeDt;
    frameToken++;
    framedThisStep = false;
    lastSources = EMPTY_SOURCES;
    const asset = ensurePreviewAsset();
    if (asset) surface.applyPreview(asset, elapsedSec, safeDt);
    if (!framedThisStep) {
      lastSources = mixer.frame(safeDt, inputs, LIVE_FRAME_HOOKS);
    }
    return lastSources;
  }

  function sampleZero(inputs: ValueInputs = EMPTY_INPUTS): FrameSource[] {
    if (!running || surface.busy() || holdCount > 0) return EMPTY_SOURCES;
    frameToken++;
    framedThisStep = false;
    lastSources = EMPTY_SOURCES;
    samplingZero = true;
    try {
      const asset = ensurePreviewAsset();
      if (asset) surface.applyPreview(asset, elapsedSec, 0);
      if (!framedThisStep) {
        lastSources = mixer.frame(0, inputs, { ...LIVE_FRAME_HOOKS, zeroDt: true });
      }
    } finally {
      samplingZero = false;
    }
    return lastSources;
  }

  async function ready(clips: Iterable<string>): Promise<void> {
    const unique = [...new Set(clips)];
    const programs = await Promise.all(unique.map(clipKey => warmClip(clipKey)));
    const unavailable = unique.filter((_, i) => !programs[i]);
    if (unavailable.length) {
      throw new Error(`studio mixer clip(s) unavailable: ${unavailable.join(", ")}`);
    }
  }

  function hold(): () => void {
    holdCount++;
    cancelFrame?.();
    cancelFrame = null;
    let resumed = false;
    return () => {
      if (resumed) return;
      resumed = true;
      holdCount = Math.max(0, holdCount - 1);
      // Rebase the wall clock: the next scheduled frame takes the default
      // step instead of the whole held interval. Mixer/elapsed state and
      // the stage-transport suspension are preserved untouched.
      lastMs = null;
      if (holdCount === 0) scheduleNext();
    };
  }

  function scheduleNext(): void {
    if (!running || cancelFrame || holdCount > 0) return;
    cancelFrame = scheduler.requestFrame(nowMs => {
      cancelFrame = null;
      if (!running) return;
      if (holdCount > 0) {
        lastMs = null;
        return;
      }
      if (surface.busy()) {
        lastMs = nowMs;
        scheduleNext();
        return;
      }
      const dtSec = lastMs === null ? 1 / 60 : Math.min(0.1, Math.max(0, (nowMs - lastMs) / 1000));
      lastMs = nowMs;
      if (dtSec > 0) step(dtSec);
      scheduleNext();
    });
  }

  function ensureRunning(): void {
    if (running) return;
    running = true;
    lastMs = null;
    surface.suspendStageTransport?.(true);
    scheduleNext();
  }

  function setMixerState(state: MixerState): void {
    if (surface.busy()) return;
    currentReflex = state.reflex;
    currentBreakout = state.breakout;
    currentExpression = typeof state.expression === "string" && state.expression ? state.expression : null;
    currentGaze = typeof state.gaze === "string" && state.gaze ? state.gaze : null;
    if (state.base && typeof state.base === "object") void warmClip(state.base.clip);
    if (Array.isArray(state.overlays)) {
      for (const overlay of state.overlays) {
        if (overlay?.clip) void warmClip(overlay.clip);
      }
    }
    surface.onState?.(state);
    mixer.setState(state);
    ensureRunning();
  }

  async function playLegacyBeat(beat: LegacyBeat, resolvedClip: string, seq: number): Promise<boolean> {
    if (surface.busy() || !resolvedClip || !surface.has(resolvedClip)) return false;
    const mine = playEpoch;
    const program = await warmClip(resolvedClip);
    if (mine !== playEpoch || surface.busy() || !program) return false;
    const state = adaptLegacyBeat(beat, () => resolvedClip, { seq });
    if (!state.base) return false;
    setMixerState(state);
    return true;
  }

  function stop(): void {
    playEpoch++;
    const wasActive = running;
    running = false;
    cancelFrame?.();
    cancelFrame = null;
    lastMs = null;
    elapsedSec = 0;
    currentExpression = null;
    currentGaze = null;
    currentReflex = undefined;
    currentBreakout = undefined;
    mixer.stop(true);
    surface.onStop?.();
    if (wasActive) {
      if (!surface.busy()) surface.restorePreview?.();
      surface.suspendStageTransport?.(false);
    }
  }

  function invalidatePack(clipKey?: string): void {
    if (clipKey) {
      cache.delete(clipKey);
      failed.delete(clipKey);
      return;
    }
    packGen++;
    cache.clear();
    inflight.clear();
    failed.clear();
  }

  return {
    deps: {
      resolve: names => surface.busy() ? null : names.find(name => surface.has(name)) ?? null,
      playBeat: playLegacyBeat,
      halt: stop,
      after,
    },
    setMixerState,
    playLegacyBeat,
    stop,
    active: () => running,
    step,
    sampleZero,
    ready,
    hold,
    createManual: overrides => createStudioMixerDriver(mergeManualSurface(surface, overrides), after, manualFrameScheduler()),
    mixerState: () => mixer.state(),
    invalidatePack,
  };
}
