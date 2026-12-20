import type { CompiledClip, Program } from "./compile.ts";
import { clamp, lerp } from "./math.ts";
import type { EvaluateOptions, FrameSource } from "./playback.ts";
import { createSlot, releaseSlot, slotEnvelope, slotContinuity, slotLooping, slotState, slotTime, stepSlot } from "./player-slot.ts";
import type { PlayerSlot, PlayOptions, SlotOptions } from "./player-slot.ts";
import type { ValueInputs } from "./value.ts";
import type { MixerLayer, MixerSpawn, MixerState } from "../companion-state-machine/types.ts";

import { DIRECTED_OVERLAY_ID } from "../companion-state-machine/legacy-adapter.ts";
import { createDirectedSelection, displacedSlotFinished, resumeDisplacedSlot } from "./layered-mixer-directed.ts";

const MAX_OVERLAYS = 4;
const MAX_EXPANDED_INSTANCES = 32;
const DEFAULT_PARAM_EASE_MS = 200;

export type ProgramResolver = (clipKey: string) => Program | null | undefined;

export interface LayeredMixerOptions {
  onDiagnostic?(message: string): void;
  onMark?(name: string, clipKey: string, timeSec: number): void;
  onSpawn?(spawn: MixerSpawn): void;
}

export interface LayeredFrameHooks {
  scrub?: boolean;
  legacy?: EvaluateOptions["legacy"];
  onMark?(name: string, clipKey: string, timeSec: number): void;
  /** Replay-only: a dt of exactly 0 stays 0 instead of falling back to the
   * live ~1/60 s step. Live callers never set this, so their default
   * zero/invalid-dt handling is unchanged. */
  zeroDt?: boolean;
}

export interface LayeredMixerLayerState {
  id: string;
  key: string;
  clip: string;
  duration: number;
  time: number;
  loop: boolean;
  weight: number;
  speed: number;
  holding: boolean;
  fadingOut: boolean;
  finished: boolean;
}

export interface LayeredMixerState {
  key: string;
  duration: number;
  time: number;
  loop: boolean;
  weight: number;
  holding: boolean;
  fadingOut: boolean;
  suspended: boolean;
  layers: LayeredMixerLayerState[];
}

interface FinishedMeta {
  key: string;
  clip: string;
  duration: number;
  time: number;
  loop: boolean;
}

interface LayerLane {
  id: string;
  inUse: boolean;
  isBase: boolean;
  desired?: MixerLayer;
  legacyOptions?: PlayOptions;
  identityKey: string;
  token: unknown;
  active?: PlayerSlot;
  activeClipKey: string;
  activeIdentityKey?: string;
  activeToken?: unknown;
  activeWasLegacy?: boolean;
  outgoing?: PlayerSlot;
  outgoingClipKey: string;
  pending: boolean;
  finished: boolean;
  finishedMeta?: FinishedMeta;
  budgetDiagnosed: boolean;
  currentWeight: number;
  fromWeight: number;
  targetWeight: number;
  weightElapsed: number;
  weightDuration: number;
  currentSpeed: number;
  fromSpeed: number;
  targetSpeed: number;
  speedElapsed: number;
  speedDuration: number;
  lastFadeOutMs?: number;
  lastEase?: string;
  retireOrder: number;
  displaced: boolean;
  displacedSlot?: PlayerSlot;
  primePlayback: boolean;
}

function createLane(id: string, isBase: boolean): LayerLane {
  return {
    id, inUse: isBase, isBase, identityKey: "", token: undefined,
    activeClipKey: "", outgoingClipKey: "", pending: false, finished: false, budgetDiagnosed: false,
    currentWeight: 1, fromWeight: 1, targetWeight: 1, weightElapsed: 0, weightDuration: 0,
    currentSpeed: 1, fromSpeed: 1, targetSpeed: 1, speedElapsed: 0, speedDuration: 0,
    retireOrder: 0, displaced: false, primePlayback: false,
  };
}

function resetLane(lane: LayerLane): void {
  lane.inUse = lane.isBase;
  if (!lane.isBase) lane.id = "";
  lane.desired = undefined;
  lane.legacyOptions = undefined;
  lane.identityKey = "";
  lane.token = undefined;
  lane.active = undefined;
  lane.activeIdentityKey = undefined;
  lane.activeToken = undefined;
  lane.activeWasLegacy = undefined;
  lane.activeClipKey = "";
  lane.outgoing = undefined;
  lane.outgoingClipKey = "";
  lane.pending = false;
  lane.finished = false;
  lane.finishedMeta = undefined;
  lane.budgetDiagnosed = false;
  lane.currentWeight = 1;
  lane.fromWeight = 1;
  lane.targetWeight = 1;
  lane.weightElapsed = 0;
  lane.weightDuration = 0;
  lane.currentSpeed = 1;
  lane.fromSpeed = 1;
  lane.targetSpeed = 1;
  lane.speedElapsed = 0;
  lane.speedDuration = 0;
  lane.lastFadeOutMs = undefined;
  lane.lastEase = undefined;
  lane.retireOrder = 0;
  lane.displaced = false;
  lane.displacedSlot = undefined;
  lane.primePlayback = false;
}

function finiteMs(value: number | undefined): number | undefined {
  return typeof value === "number" && Number.isFinite(value) ? clamp(value, 0, 5000) : undefined;
}

function layerWeight(layer: MixerLayer): number {
  return typeof layer.weight === "number" && Number.isFinite(layer.weight) ? clamp(layer.weight, 0, 1) : 1;
}

function layerSpeed(layer: MixerLayer): number {
  return typeof layer.speed === "number" && Number.isFinite(layer.speed) ? clamp(layer.speed, 0, 4) : 1;
}

function layerIdentity(id: string, layer: MixerLayer): string {
  const hasRange = layer.startSec !== undefined || layer.endSec !== undefined;
  const sub = hasRange
    ? `r:${layer.startSec ?? ""}:${layer.endSec ?? ""}`
    : layer.section !== undefined ? `s:${layer.section}` : "f";
  const seq = layer.seq === undefined ? "" : String(layer.seq);
  return `${id}\0${layer.clip}\0${sub}\0${seq}`;
}

function markClipId(clipRef: string): string {
  if (!clipRef.startsWith("std:")) return clipRef;
  const slash = clipRef.lastIndexOf("/");
  return slash >= 0 ? clipRef.slice(slash + 1) : clipRef;
}

function rootDurationSec(program: Program): number {
  const root = program.clips.get(program.closure.root);
  if (root) return root.duration / 1000;
  const asset = program.closure.clips.get(program.closure.root);
  if (asset && asset.source === "v1") return clamp(asset.document.duration_s, 0.1, 30);
  return 0;
}

function resolveSectionRange(
  id: string,
  layer: MixerLayer,
  program: Program,
  diagnose: (msg: string) => void,
): { range?: readonly [number, number]; loopOverride?: boolean } {
  const clipDurSec = rootDurationSec(program);
  const hasRange = layer.startSec !== undefined || layer.endSec !== undefined;
  if (hasRange) {
    if (layer.section !== undefined) {
      diagnose(`layer "${id}" specifies both section and startSec/endSec; ignoring section`);
    }
    const rawStart = layer.startSec ?? 0;
    const rawEnd = layer.endSec ?? clipDurSec;
    const start = clamp(Number.isFinite(rawStart) ? rawStart : 0, 0, clipDurSec);
    const end = clamp(Number.isFinite(rawEnd) ? rawEnd : clipDurSec, 0, clipDurSec);
    if (start >= end) {
      diagnose(`layer "${id}" range [${rawStart}, ${rawEnd}] is empty after clamping to [0, ${clipDurSec}]; playing whole clip`);
      return { loopOverride: layer.loop };
    }
    return { range: [start, end], loopOverride: layer.loop === true };
  }
  if (layer.section !== undefined) {
    const root: CompiledClip | undefined = program.clips.get(program.closure.root);
    if (!root) {
      diagnose(`layer "${id}" section "${layer.section}" not found in clip "${layer.clip}"; playing whole clip`);
      return { loopOverride: layer.loop };
    }
    let startTick: number | undefined;
    for (const mark of root.marks) {
      if (mark.name === layer.section && (startTick === undefined || mark.tick < startTick)) {
        startTick = mark.tick;
      }
    }
    if (startTick === undefined) {
      diagnose(`layer "${id}" section "${layer.section}" not found in clip "${layer.clip}"; playing whole clip`);
      return { loopOverride: layer.loop };
    }
    let endTick = root.duration;
    for (const mark of root.marks) {
      if (mark.tick > startTick && mark.tick < endTick) endTick = mark.tick;
    }
    if (startTick >= endTick) {
      diagnose(`layer "${id}" section "${layer.section}" is empty in clip "${layer.clip}"; playing whole clip`);
      return { loopOverride: layer.loop };
    }
    return { range: [startTick / 1000, endTick / 1000], loopOverride: layer.loop === true };
  }
  return { loopOverride: layer.loop };
}

function slotToLayerState(lane: LayerLane, slot: PlayerSlot, clipKey: string): LayeredMixerLayerState {
  const s = slotState(slot);
  return {
    id: lane.id,
    key: s.key,
    clip: clipKey,
    duration: s.duration,
    time: s.time,
    loop: s.loop,
    weight: s.weight,
    speed: slot.speed,
    holding: s.holding,
    fadingOut: s.fadingOut,
    finished: false,
  };
}

function laneState(lane: LayerLane): LayeredMixerLayerState | null {
  if (lane.active) return slotToLayerState(lane, lane.active, lane.activeClipKey);
  if (lane.finished && lane.finishedMeta) {
    return {
      id: lane.id,
      key: lane.finishedMeta.key,
      clip: lane.finishedMeta.clip,
      duration: lane.finishedMeta.duration,
      time: lane.finishedMeta.time,
      loop: lane.finishedMeta.loop,
      weight: 0,
      speed: lane.currentSpeed,
      holding: false,
      fadingOut: false,
      finished: true,
    };
  }
  if (lane.outgoing) return slotToLayerState(lane, lane.outgoing, lane.outgoingClipKey);
  return null;
}

export function createLayeredClipMixer(resolveProgram: ProgramResolver, options: LayeredMixerOptions = {}) {
  const diagnose = (message: string) => { options.onDiagnostic?.(message); };
  const baseLane = createLane("base", true);
  // Preallocate overlay lanes for active + concurrently fading omitted overlays.
  const overlayPool: LayerLane[] = Array.from({ length: MAX_OVERLAYS * 2 }, () => createLane("", false));
  const activeOverlays: LayerLane[] = [];
  const retiringOverlays: LayerLane[] = [];
  const output: FrameSource[] = [];
  const lastSpawnSeq = new Map<string, number>();
  let retireSeq = 0;
  const overlaySelection = createDirectedSelection(MAX_OVERLAYS);
  const silentHooks: EvaluateOptions = {};
  const silentOutput: FrameSource[] = [];

  function removeRetiringAt(index: number): LayerLane {
    const lane = retiringOverlays[index]!;
    for (let i = index + 1; i < retiringOverlays.length; ++i) {
      retiringOverlays[i - 1] = retiringOverlays[i]!;
    }
    retiringOverlays.length -= 1;
    return lane;
  }

  function hasActiveOverlayId(id: string): boolean {
    for (let i = 0; i < activeOverlays.length; ++i) {
      if (activeOverlays[i]!.id === id) return true;
    }
    return false;
  }

  let suspended = false;
  let suspendedEntry: string | undefined;

  let markClipKey = "";
  let frameOnMark: LayeredFrameHooks["onMark"];
  const dispatchMark = (name: string, timeSec = 0) => {
    options.onMark?.(name, markClipKey, timeSec);
    frameOnMark?.(name, markClipKey, timeSec);
  };
  const stepHooks: EvaluateOptions = {};

  function totalExpandedInstances(exclude?: PlayerSlot): number {
    let total = 0;
    if (baseLane.active && baseLane.active !== exclude) total += baseLane.active.program.expandedInstances;
    if (baseLane.outgoing && baseLane.outgoing !== exclude) total += baseLane.outgoing.program.expandedInstances;
    for (let i = 0; i < overlayPool.length; ++i) {
      const lane = overlayPool[i]!;
      if (!lane.inUse) continue;
      if (lane.active && lane.active !== exclude) total += lane.active.program.expandedInstances;
      if (lane.outgoing && lane.outgoing !== exclude) total += lane.outgoing.program.expandedInstances;
    }
    return total;
  }

  function releaseLaneActive(lane: LayerLane, forceFade: boolean, fadeOutMs?: number, ease?: string, reanchorFade = false): void {
    const slot = lane.active;
    if (!slot) return;
    if (reanchorFade && slot.fadeOutAt !== undefined && (fadeOutMs !== undefined || ease !== undefined)) {
      const prevExit = slot.options.fadeOutMs ?? (slot.playback.info.fade[1] === "hold" ? 220 : slot.playback.info.fade[1]);
      if (prevExit > 0) slot.exitWeight = slotEnvelope(slot);
      slot.fadeOutAt = slot.age;
    }
    if (fadeOutMs !== undefined) slot.options.fadeOutMs = fadeOutMs;
    else if (lane.lastFadeOutMs !== undefined) slot.options.fadeOutMs = lane.lastFadeOutMs;
    if (ease !== undefined) slot.options.ease = ease;
    else if (lane.lastEase !== undefined) slot.options.ease = lane.lastEase;
    releaseSlot(slot, forceFade);
    lane.outgoing = slot;
    lane.outgoingClipKey = lane.activeClipKey;
    lane.active = undefined;
    lane.activeClipKey = "";
  }

  function budgetLane(index: number): LayerLane {
    // Draw order ends with directed; budget order begins with it.
    const last = activeOverlays.length - 1;
    return activeOverlays[last]?.id === DIRECTED_OVERLAY_ID
      ? activeOverlays[index === 0 ? last : index - 1]!
      : activeOverlays[index]!;
  }

  function isLowerPriority(lane: LayerLane, target: LayerLane, index: number, laneIndex: number): boolean {
    return target !== lane && (lane.isBase || (target.id !== DIRECTED_OVERLAY_ID
      && (lane.id === DIRECTED_OVERLAY_ID || index > laneIndex)));
  }

  function evictLowerPriority(lane: LayerLane, needed: number): boolean {
    const laneIndex = lane.isBase ? -1 : activeOverlays.indexOf(lane);
    const dropLane = (target: LayerLane, onlyOutgoing: boolean): number => {
      let freed = 0;
      if (target.outgoing) {
        freed += target.outgoing.program.expandedInstances;
        target.outgoing = undefined;
        target.outgoingClipKey = "";
      }
      if (!onlyOutgoing && target.active) {
        freed += target.active.program.expandedInstances;
        target.active = undefined;
        target.activeClipKey = "";
        if (target.desired) {
          target.pending = true;
          if (!target.budgetDiagnosed) {
            diagnose(`layered mixer expanded-instance budget (${MAX_EXPANDED_INSTANCES}) exceeded; refusing layer "${target.id}" (${target.desired.clip})`);
            target.budgetDiagnosed = true;
          }
        } else if (!target.isBase && !target.displaced) {
          resetLane(target);
        }
      }
      return freed;
    };

    // First verify whether evicting strictly lower-priority slots can satisfy `needed`.
    let recoverable = lane.outgoing && lane.outgoing !== lane.displacedSlot ? lane.outgoing.program.expandedInstances : 0;
    for (let i = 0; i < retiringOverlays.length; ++i) {
      const r = retiringOverlays[i]!;
      if (r.outgoing) recoverable += r.outgoing.program.expandedInstances;
      if (r.active) recoverable += r.active.program.expandedInstances;
    }
    for (let i = activeOverlays.length - 1; i >= 0; --i) {
      const lower = budgetLane(i);
      if (!isLowerPriority(lane, lower, activeOverlays.indexOf(lower), laneIndex)) continue;
      if (lower.outgoing) recoverable += lower.outgoing.program.expandedInstances;
      if (lower.active) recoverable += lower.active.program.expandedInstances;
    }
    if (recoverable < needed) return false;

    let remaining = needed;
    if (lane.outgoing && lane.outgoing !== lane.displacedSlot) {
      remaining -= lane.outgoing.program.expandedInstances;
      lane.outgoing = undefined;
      lane.outgoingClipKey = "";
    }
    for (let i = retiringOverlays.length - 1; remaining > 0 && i >= 0; --i) {
      const target = retiringOverlays[i]!;
      remaining -= dropLane(target, false);
      if (!target.active && !target.outgoing && !target.displaced) {
        resetLane(target);
        removeRetiringAt(i);
      }
    }
    for (let i = activeOverlays.length - 1; remaining > 0 && i >= 0; --i) {
      const target = budgetLane(i);
      if (!isLowerPriority(lane, target, activeOverlays.indexOf(target), laneIndex)) continue;
      remaining -= dropLane(target, true);
      if (remaining > 0) remaining -= dropLane(target, false);
    }
    return remaining <= 0;
  }

  function tryActivateLane(lane: LayerLane): void {
    const layer = lane.desired;
    if (!layer || !lane.pending || lane.finished || lane.displaced) return;
    if (lane.displacedSlot && displacedSlotFinished(lane.displacedSlot)) {
      returnDisplacedLane(lane);
      return;
    }
    const program = lane.displacedSlot?.program ?? resolveProgram(layer.clip);
    if (!program) return;

    const cost = program.expandedInstances;
    if (cost > MAX_EXPANDED_INSTANCES) {
      if (!lane.budgetDiagnosed) {
        diagnose(`layered mixer expanded-instance budget (${MAX_EXPANDED_INSTANCES}) exceeded; refusing layer "${lane.id}" (${layer.clip})`);
        lane.budgetDiagnosed = true;
      }
      return;
    }
    // Retire the old base only once its replacement is available and can fit alone.
    // Do this before eviction so the old base can yield its budget to the new one.
    if (lane.isBase && lane.active) {
      const crossfadeMs = finiteMs(layer.crossfadeMs);
      releaseLaneActive(lane, !lane.activeWasLegacy || crossfadeMs !== undefined,
        crossfadeMs, crossfadeMs !== undefined ? layer.ease : undefined, true);
    }
    const overflow = totalExpandedInstances(lane.displacedSlot) + cost - MAX_EXPANDED_INSTANCES;
    if (overflow > 0 && !evictLowerPriority(lane, overflow)) {
      if (!lane.budgetDiagnosed) {
        diagnose(`layered mixer expanded-instance budget (${MAX_EXPANDED_INSTANCES}) exceeded; refusing layer "${lane.id}" (${layer.clip})`);
        lane.budgetDiagnosed = true;
      }
      return;
    }

    const crossfadeMs = finiteMs(layer.crossfadeMs);
    const fadeInMs = finiteMs(layer.fadeInMs) ?? crossfadeMs;
    const fadeOutMs = finiteMs(layer.fadeOutMs) ?? crossfadeMs;
    let slot = lane.displacedSlot;
    if (slot) {
      if (lane.outgoing === slot) {
        lane.outgoing = undefined;
        lane.outgoingClipKey = "";
      }
      resumeDisplacedSlot(slot);
      lane.displacedSlot = undefined;
      lane.primePlayback = true;
    } else {
      const { range, loopOverride } = resolveSectionRange(lane.id, layer, program, diagnose);
      const slotOpts: SlotOptions = {
        ...(lane.legacyOptions ?? {}),
        fadeInMs, fadeOutMs, ease: layer.ease, range, loopOverride,
      };
      slot = createSlot(program, slotOpts);
    }
    const initialWeight = layerWeight(layer);
    const initialSpeed = layerSpeed(layer);
    slot.weightScale = initialWeight;
    slot.speed = initialSpeed;

    lane.active = slot;
    lane.activeIdentityKey = lane.identityKey;
    lane.activeToken = lane.token;
    lane.activeWasLegacy = lane.legacyOptions !== undefined;
    lane.activeClipKey = layer.clip;
    lane.pending = false;
    lane.budgetDiagnosed = false;
    lane.currentWeight = initialWeight;
    lane.fromWeight = initialWeight;
    lane.targetWeight = initialWeight;
    lane.weightElapsed = 0;
    lane.weightDuration = 0;
    lane.currentSpeed = initialSpeed;
    lane.fromSpeed = initialSpeed;
    lane.targetSpeed = initialSpeed;
    lane.speedElapsed = 0;
    lane.speedDuration = 0;
    lane.lastFadeOutMs = fadeOutMs;
    lane.lastEase = layer.ease;
  }

  function reconcileLane(lane: LayerLane, layer: MixerLayer | undefined, legacyOpts?: PlayOptions, activate = true): void {
    if (!layer) {
      if (legacyOpts?.immediate) {
        resetLane(lane);
        return;
      }
      const wasActive = lane.desired !== undefined;
      const wasLegacy = lane.isBase && lane.activeWasLegacy;
      lane.displaced = false;
      lane.displacedSlot = undefined;
      lane.primePlayback = false;
      lane.desired = undefined;
      lane.legacyOptions = undefined;
      lane.identityKey = "";
      lane.token = undefined;
      lane.pending = false;
      lane.finished = false;
      lane.finishedMeta = undefined;
      lane.budgetDiagnosed = false;
      if (lane.active) {
        releaseLaneActive(lane, !wasLegacy);
      }
      if (!lane.isBase && !lane.active && !lane.outgoing) {
        resetLane(lane);
      } else if (!lane.isBase && wasActive) {
        lane.retireOrder = ++retireSeq;
      }
      return;
    }

    const nextKey = layerIdentity(lane.id, layer);
    const nextToken = legacyOpts?.token;
    const sameIdentity = lane.desired !== undefined && lane.identityKey === nextKey && lane.token === nextToken;

    const revertToActive = lane.isBase && lane.pending && lane.active
      && lane.activeIdentityKey === nextKey && lane.activeToken === nextToken
      && lane.activeWasLegacy === (legacyOpts !== undefined);
    if (revertToActive) {
      if (lane.active!.holding && !(lane.active!.options.holdLast || lane.active!.playback.info.fade[1] === "hold")) {
        lane.active!.holding = false;
      }
      lane.identityKey = nextKey;
      lane.token = nextToken;
      lane.pending = false;
    }

    if (sameIdentity || revertToActive) {
      lane.desired = layer;
      lane.legacyOptions = legacyOpts;
      const fadeOutMs = finiteMs(layer.fadeOutMs) ?? finiteMs(layer.crossfadeMs);
      if (lane.active && !lane.pending) {
        if (fadeOutMs !== undefined) lane.lastFadeOutMs = fadeOutMs;
        if (layer.ease !== undefined) lane.lastEase = layer.ease;
        if (fadeOutMs !== undefined) lane.active.options.fadeOutMs = fadeOutMs;
        if (layer.ease !== undefined) lane.active.options.ease = layer.ease;
        const easeSec = (finiteMs(layer.crossfadeMs) ?? DEFAULT_PARAM_EASE_MS) / 1000;
        const nextWeight = layerWeight(layer);
        if (nextWeight !== lane.targetWeight) {
          lane.fromWeight = lane.currentWeight;
          lane.targetWeight = nextWeight;
          lane.weightElapsed = 0;
          lane.weightDuration = easeSec;
          if (easeSec === 0) {
            lane.currentWeight = nextWeight;
            lane.active.weightScale = nextWeight;
          }
        }
        const nextSpeed = layerSpeed(layer);
        if (nextSpeed !== lane.targetSpeed) {
          lane.fromSpeed = lane.currentSpeed;
          lane.targetSpeed = nextSpeed;
          lane.speedElapsed = 0;
          lane.speedDuration = easeSec;
          if (easeSec === 0) {
            lane.currentSpeed = nextSpeed;
            lane.active.speed = nextSpeed;
          }
        }
      }
      if (activate && lane.pending) {
        tryActivateLane(lane);
      }
      return;
    }

    lane.displaced = false;
    lane.displacedSlot = undefined;
    lane.primePlayback = false;

    // Overlays release immediately; base release waits for successful resolution.
    const crossfadeMs = finiteMs(layer.crossfadeMs);
    if (lane.active && !lane.isBase) {
      const wasLegacy = lane.isBase && lane.legacyOptions !== undefined;
      releaseLaneActive(
        lane,
        !wasLegacy || crossfadeMs !== undefined,
        crossfadeMs,
        crossfadeMs !== undefined ? layer.ease : undefined,
      );
    }
    lane.desired = layer;
    lane.legacyOptions = legacyOpts;
    lane.identityKey = nextKey;
    lane.token = nextToken;
    lane.pending = true;
    lane.finished = false;
    lane.finishedMeta = undefined;
    lane.budgetDiagnosed = false;
    lane.retireOrder = 0;
    if (!lane.isBase) {
      lane.lastFadeOutMs = finiteMs(layer.fadeOutMs) ?? crossfadeMs;
      lane.lastEase = layer.ease;
    }
    if (activate) tryActivateLane(lane);
  }

  function findOverlayLane(id: string): LayerLane | undefined {
    for (let i = 0; i < overlayPool.length; ++i) {
      const lane = overlayPool[i]!;
      if (lane.inUse && lane.id === id) return lane;
    }
    return undefined;
  }

  function allocateOverlayLane(id: string): LayerLane {
    for (let i = 0; i < overlayPool.length; ++i) {
      const lane = overlayPool[i]!;
      if (!lane.inUse) {
        lane.inUse = true;
        lane.id = id;
        return lane;
      }
    }
    // Pool full only if >4 retiring overlays are still fading simultaneously; recycle oldest retiring lane.
    if (retiringOverlays.length > 0) {
      let oldestIdx = -1;
      let oldestOrder = Infinity;
      for (let i = 0; i < retiringOverlays.length; ++i) {
        const candidate = retiringOverlays[i]!;
        if (candidate.displaced) continue;
        const order = candidate.retireOrder;
        if (order < oldestOrder) {
          oldestOrder = order;
          oldestIdx = i;
        }
      }
      const lane = removeRetiringAt(oldestIdx);
      resetLane(lane);
      lane.inUse = true;
      lane.id = id;
      return lane;
    }
    const extra = createLane(id, false);
    extra.inUse = true;
    overlayPool.push(extra);
    return extra;
  }

  function updateLaneParams(lane: LayerLane, dt: number): void {
    const active = lane.active;
    if (!active) return;
    if (lane.weightElapsed < lane.weightDuration) {
      lane.weightElapsed = Math.min(lane.weightDuration, lane.weightElapsed + dt);
      lane.currentWeight = lerp(lane.fromWeight, lane.targetWeight, lane.weightElapsed / lane.weightDuration);
    } else {
      lane.currentWeight = lane.targetWeight;
    }
    if (lane.speedElapsed < lane.speedDuration) {
      lane.speedElapsed = Math.min(lane.speedDuration, lane.speedElapsed + dt);
      lane.currentSpeed = lerp(lane.fromSpeed, lane.targetSpeed, lane.speedElapsed / lane.speedDuration);
    } else {
      lane.currentSpeed = lane.targetSpeed;
    }
    active.weightScale = lane.currentWeight;
    active.speed = lane.currentSpeed;
  }

  function finishLane(lane: LayerLane, slot: PlayerSlot): void {
    lane.finished = true;
    lane.finishedMeta = {
      key: slot.playback.info.key, clip: lane.desired?.clip ?? lane.activeClipKey,
      duration: slot.options.duration_s ?? slot.playback.info.duration / 1000,
      time: slotTime(slot), loop: slotLooping(slot),
    };
  }

  function displaceLane(lane: LayerLane): void {
    if (lane.displaced) return;
    lane.displaced = true;
    lane.displacedSlot ??= lane.active;
    lane.pending = false;
    if (lane.active) releaseLaneActive(lane, true);
    lane.retireOrder = ++retireSeq;
  }

  function returnDisplacedLane(lane: LayerLane): void {
    lane.displaced = false;
    const slot = lane.displacedSlot;
    if (slot && displacedSlotFinished(slot)) {
      finishLane(lane, slot);
      if (lane.outgoing === slot) {
        lane.outgoing = undefined;
        lane.outgoingClipKey = "";
      }
      lane.displacedSlot = undefined;
    }
    lane.pending = !lane.finished;
  }

  function stepLane(lane: LayerLane, dt: number, inputs: ValueInputs, hasMarks: boolean): void {
    if (lane.pending) tryActivateLane(lane);
    // Once its fade has ended (or budget evicted it), only the retained clock runs.
    const hidden = lane.displacedSlot;
    if (hidden && hidden !== lane.outgoing) {
      hidden.elapsed += dt * hidden.speed;
      hidden.age += dt;
    }
    if (lane.outgoing) {
      markClipKey = markClipId(lane.outgoingClipKey);
      stepHooks.onMark = hasMarks ? dispatchMark : undefined;
      if (stepSlot(lane.outgoing, dt, inputs, stepHooks, output, true)) {
        lane.outgoing = undefined;
        lane.outgoingClipKey = "";
      }
    }
    if (lane.active) {
      updateLaneParams(lane, dt);
      if (lane.primePlayback) {
        // Advance mark cursors silently past the hidden interval before rendering again.
        silentOutput.length = 0;
        silentHooks.legacy = stepHooks.legacy;
        stepSlot(lane.active, 0, inputs, silentHooks, silentOutput, true);
        silentOutput.length = 0;
        lane.primePlayback = false;
      }
      markClipKey = markClipId(lane.activeClipKey);
      stepHooks.onMark = hasMarks ? dispatchMark : undefined;
      if (stepSlot(lane.active, dt, inputs, stepHooks, output, true, lane.isBase && lane.pending)) {
        const doneSlot = lane.active;
        lane.active = undefined;
        if (lane.desired && !lane.pending) {
          finishLane(lane, doneSlot);
        }
        lane.activeClipKey = "";
      }
    }
    if (!lane.isBase && !lane.desired && !lane.active && !lane.outgoing && !lane.finished) {
      resetLane(lane);
    }
  }

  function processSpawns(spawns: readonly MixerSpawn[] | undefined): void {
    if (!spawns || !spawns.length) return;
    for (let i = 0; i < spawns.length; ++i) {
      const spawn = spawns[i]!;
      if (!spawn || typeof spawn.id !== "string" || !spawn.id) continue;
      if (!Number.isSafeInteger(spawn.seq) || spawn.seq < 0) continue;
      const prev = lastSpawnSeq.get(spawn.id);
      if (prev !== undefined && spawn.seq <= prev) continue;
      lastSpawnSeq.set(spawn.id, spawn.seq);
      if (options.onSpawn) options.onSpawn(spawn);
      else diagnose(`spawn "${spawn.id}" (seq ${spawn.seq}) skipped: no spawn renderer installed`);
    }
  }

  return {
    setState(state: MixerState | null | undefined, legacyPlayOptions?: PlayOptions): void {
      const nextBase = state?.base ?? undefined;
      const selected = overlaySelection.select(state?.overlays);
      const rawOverlays = selected.active;
      const displaced = selected.displaced;
      if (selected.excess) {
        diagnose(`layered mixer supports at most ${MAX_OVERLAYS} overlays; ignoring excess entries`);
      }
      if (selected.duplicateDirected) {
        diagnose(`layered mixer received duplicate overlay id "${DIRECTED_OVERLAY_ID}"; ignoring duplicate entry`);
      }
      const overlayCount = rawOverlays.length;

      // First mark omitted overlays so they release cleanly (and keep their slots while fading out).
      retiringOverlays.length = 0;
      for (let i = 0; i < overlayPool.length; ++i) {
        const lane = overlayPool[i]!;
        if (!lane.inUse) continue;
        let kept = false;
        for (let j = 0; j < overlayCount; ++j) {
          const overlay = rawOverlays![j];
          if (overlay && typeof overlay.id === "string" && overlay.id === lane.id) { kept = true; break; }
        }
        if (kept && lane.displaced) {
          returnDisplacedLane(lane);
        }
        if (!kept) {
          if (displaced?.id === lane.id && lane.desired
            && layerIdentity(lane.id, displaced) === lane.identityKey) {
            displaceLane(lane);
          } else {
            reconcileLane(lane, undefined);
          }
          if (lane.inUse) retiringOverlays.push(lane);
        }
      }

      // Stage desired layers in priority order first so budget eviction sees the new overlay order.
      reconcileLane(baseLane, nextBase, legacyPlayOptions, false);
      activeOverlays.length = 0;
      for (let j = 0; j < overlayCount; ++j) {
        const overlay = rawOverlays![j];
        if (!overlay || typeof overlay.id !== "string" || !overlay.id) {
          diagnose("layered mixer overlay is missing a valid id; ignoring entry");
          continue;
        }
        if (hasActiveOverlayId(overlay.id)) {
          diagnose(`layered mixer received duplicate overlay id "${overlay.id}"; ignoring duplicate entry`);
          continue;
        }
        const lane = findOverlayLane(overlay.id) ?? allocateOverlayLane(overlay.id);
        reconcileLane(lane, overlay, undefined, false);
        activeOverlays.push(lane);
      }

      // Budget admission: base, directed, then scripts in their array order.
      tryActivateLane(baseLane);
      const directed = findOverlayLane(DIRECTED_OVERLAY_ID);
      if (directed && hasActiveOverlayId(DIRECTED_OVERLAY_ID)) tryActivateLane(directed);
      for (let j = 0; j < activeOverlays.length; ++j) {
        tryActivateLane(activeOverlays[j]!);
      }

      processSpawns(state?.spawns);
    },

    frame(dtSec: number, inputs: ValueInputs, hooks?: LayeredFrameHooks): FrameSource[] {
      output.length = 0;
      if (suspended) return output;
      const safeDt = hooks?.zeroDt && Number.isFinite(dtSec) && dtSec >= 0
        ? Math.min(dtSec, 0.2)
        : Number.isFinite(dtSec) && dtSec > 0 ? Math.min(dtSec, 0.2) : 0.016;
      const hookOnMark = hooks?.onMark;
      const hasMarks = Boolean(options.onMark || hookOnMark);
      frameOnMark = hookOnMark;
      stepHooks.scrub = hooks?.scrub;
      stepHooks.legacy = hooks?.legacy;
      try {
        stepLane(baseLane, safeDt, inputs, hasMarks);
        const directed = findOverlayLane(DIRECTED_OVERLAY_ID);
        if (directed && hasActiveOverlayId(DIRECTED_OVERLAY_ID)) tryActivateLane(directed);
        let write = 0;
        for (let i = 0; i < retiringOverlays.length; ++i) {
          const lane = retiringOverlays[i]!;
          if (lane.id !== DIRECTED_OVERLAY_ID) stepLane(lane, safeDt, inputs, hasMarks);
          if (lane.inUse) retiringOverlays[write++] = lane;
        }
        retiringOverlays.length = write;
        for (let i = 0; i < activeOverlays.length; ++i) {
          const lane = activeOverlays[i]!;
          if (lane.id !== DIRECTED_OVERLAY_ID) stepLane(lane, safeDt, inputs, hasMarks);
        }
        // Directed remains on top during both active playback and omitted-overlay fade.
        if (directed) stepLane(directed, safeDt, inputs, hasMarks);
      } finally {
        frameOnMark = undefined;
        stepHooks.onMark = undefined;
      }
      return output;
    },

    suspend(next: boolean, entry?: string): void {
      if (next) {
        if (!suspended || (entry !== undefined && entry !== suspendedEntry)) {
          diagnose(entry ? `layered mixer suspended during VRMA "${entry}"` : "layered mixer suspended during VRMA");
          suspendedEntry = entry;
        }
        suspended = true;
      } else {
        suspended = false;
        suspendedEntry = undefined;
      }
    },

    resetSpawnDedupe(): void { lastSpawnSeq.clear(); },

    stop(immediate = false): void {
      if (immediate) {
        resetLane(baseLane);
        for (let i = 0; i < overlayPool.length; ++i) resetLane(overlayPool[i]!);
        activeOverlays.length = 0;
        retiringOverlays.length = 0;
        return;
      }
      reconcileLane(baseLane, undefined);
      retiringOverlays.length = 0;
      for (let i = 0; i < overlayPool.length; ++i) {
        const lane = overlayPool[i]!;
        if (!lane.inUse) continue;
        reconcileLane(lane, undefined);
        if (lane.inUse) retiringOverlays.push(lane);
      }
      activeOverlays.length = 0;
    },

    continuity() {
      if (suspended) return null;
      for (let i = 0; i < overlayPool.length; ++i) {
        const lane = overlayPool[i]!;
        if (lane.inUse && (lane.active || lane.outgoing)) return null;
      }
      return slotContinuity(baseLane.active);
    },

    oneShot(): boolean {
      if (suspended) return false;
      const isOneShot = (slot: PlayerSlot | undefined) =>
        slot !== undefined && !slotLooping(slot) && !slot.holding && slot.fadeOutAt === undefined;
      if (isOneShot(baseLane.active)) return true;
      for (let i = 0; i < activeOverlays.length; ++i) {
        if (isOneShot(activeOverlays[i]!.active)) return true;
      }
      return false;
    },

    state(): LayeredMixerState | null {
      const layers: LayeredMixerLayerState[] = [];
      const base = laneState(baseLane);
      if (base) layers.push(base);
      for (let i = 0; i < activeOverlays.length; ++i) {
        const s = laneState(activeOverlays[i]!);
        if (s) layers.push(s);
      }
      for (let i = 0; i < retiringOverlays.length; ++i) {
        const s = laneState(retiringOverlays[i]!);
        if (s) layers.push(s);
      }
      const primary = layers[0];
      if (!primary) return null;
      return {
        key: primary.key,
        duration: primary.duration,
        time: primary.time,
        loop: primary.loop,
        weight: primary.weight,
        holding: primary.holding,
        fadingOut: primary.fadingOut,
        suspended,
        layers,
      };
    },
  };
}

export type LayeredClipMixer = ReturnType<typeof createLayeredClipMixer>;
