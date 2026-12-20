// Deterministic layered (Mode D) replay capture over captureSequence.
//
// An isolated replay engine (fresh sandbox host from the session's loaded
// source, or a fresh builtin engine; never the live engine, never with a
// memory sink) runs forward-only on a fixed 50 ms tick grid under a
// replay-only UTC clock. The live ticker/driver/legacy player are held (not
// reset) while a manual-scheduler mixer driver steps the timeline; spawns
// are aged explicitly via frameSpawns after each mixer step. Requested
// sample times split mixer sub-steps exactly; t=0 and duplicate timestamps
// render via sampleZero without advancing.
//
// Smoke preset mapping: SMOKE_SEQUENCE steps are scheduled at cumulative
// sim times (event steps occupy one 50 ms tick, tick steps their tickMs),
// land exactly on grid boundaries, and run with the same dt/ctx semantics as
// runSequence except atMs/clockMs are rebased to the UTC epoch. Custom
// layered_events are delivered at the first grid tick at or after at_sec
// (at_sec == 0 on the initial dt=0 tick, so a 30 s horizon spends at most
// 600 positive ticks). clip:mark events fired by the mixer are recorded at
// the end of the sub-step that fired them and fed back into the next SM tick.

import type { StudioBridge, SpawnLifecycleEvent } from "./bridge.ts";
import { sanitizeEvent } from "../companion-state-machine/dto.ts";
import { normalizeMarkClipId } from "../companion-state-machine/live-signals.ts";
import type { CompanionIntent, CompanionSpawn, MixerState, StateMachineEvent, StateMachineEventKind } from "../companion-state-machine/types.ts";
import { captureSequence } from "./sequence-capture.ts";
import type { SequenceRequest, SequenceResult } from "./sequence-capture.ts";
import type { QuadCaptureInputs, QuadCaptureOptions } from "./quad-capture.ts";
import { REPLAY_UTC_MS } from "./sm-session.ts";
import type { SimReplayEngine, SimSession } from "./sm-session.ts";
import { beatsOf, clipNames } from "./sm-stage-player.ts";
import type { Beat } from "./sm-stage-player.ts";
import { mergeCtx, SMOKE_CLOCK_MS, SMOKE_SEQUENCE } from "./sm-smoke.ts";
import type { CtxPatch } from "./sm-smoke.ts";
import type { StudioMixerDriver } from "./sm-stage-driver.ts";
import { clampWeight, diffLayerSnapshots, LayeredEventCollector } from "./layered-replay-events.ts";
import type { CompanionStudioLayeredEvent, LayerSnap } from "./layered-replay-events.ts";

export const LAYERED_REPLAY_UTC_MS = REPLAY_UTC_MS;
export const LAYERED_REPLAY_TICK_MS = 50;
export const LAYERED_REPLAY_MAX_SEC = 30;

type Rec = { [key: string]: unknown };
const isRec = (v: unknown): v is Rec => v !== null && typeof v === "object" && !Array.isArray(v);
const errText = (e: unknown) => e instanceof Error ? e.message : String(e);
function abortError(message: string): Error { const e = new Error(message); e.name = "AbortError"; return e; }

export interface LayeredReplayInputEvent { at_sec: number; kind: string; payload?: Record<string, unknown> }
export interface LayeredReplayOptions extends QuadCaptureOptions, SequenceRequest {
  packId?: string;
  maxFrames?: number;
  layered?: boolean;
  layered_events?: LayeredReplayInputEvent[];
  layered_preset?: "smoke";
  layered_duration_sec?: number;
}
export type LayeredReplayResult = SequenceResult & {
  layered: true;
  layered_events: CompanionStudioLayeredEvent[];
  layered_events_truncated: boolean;
};
export type LayeredReplayGuard = AbortSignal | { signal?: AbortSignal; deadlineMs?: number; now?: () => number };

function normalizeGuard(guard?: LayeredReplayGuard): { signal?: AbortSignal; deadlineMs?: number; now: () => number } {
  if (!guard) return { now: () => Date.now() };
  if (typeof guard === "object" && "aborted" in guard && typeof (guard as { aborted: unknown }).aborted === "boolean") {
    return { signal: guard as AbortSignal, now: () => Date.now() };
  }
  const obj = guard as { signal?: AbortSignal; deadlineMs?: number; now?: () => number };
  return { signal: obj.signal, deadlineMs: obj.deadlineMs, now: obj.now ?? (() => Date.now()) };
}

function rebaseTimes(value: unknown): unknown {
  if (value === SMOKE_CLOCK_MS) return LAYERED_REPLAY_UTC_MS;
  if (Array.isArray(value)) return value.map(rebaseTimes);
  if (isRec(value)) return Object.fromEntries(Object.entries(value).map(([k, v]) => [k, rebaseTimes(v)]));
  return value;
}

interface SmokeAction { atMs: number; event?: { kind: StateMachineEventKind; payload: Rec }; ctx?: CtxPatch }

function buildSmokeSchedule(): SmokeAction[] {
  let t = 0;
  const out: SmokeAction[] = [];
  for (const step of SMOKE_SEQUENCE) {
    out.push({ atMs: t,
      ...(step.event ? { event: { kind: step.event.kind, payload: rebaseTimes(step.event.payload) as Rec } } : {}),
      ...(step.ctx ? { ctx: rebaseTimes(step.ctx) as CtxPatch } : {}) });
    t += step.event ? LAYERED_REPLAY_TICK_MS : step.tickMs ?? LAYERED_REPLAY_TICK_MS;
  }
  return out;
}

function mergeNote(base: string | undefined, extra: string): string {
  return [base, extra].filter(Boolean).join("; ");
}

function anchorText(anchor: SpawnLifecycleEvent["anchor"]): string | undefined {
  if (typeof anchor === "string" && anchor) return anchor;
  if (Array.isArray(anchor) && anchor.length === 3 && anchor[0] === "midpoint") return `midpoint:${anchor[1]}:${anchor[2]}`;
  return undefined;
}

/**
 * Runs one deterministic layered replay capture and returns the contact
 * sheet plus the recorded timeline. Throws on validation, engine/clip
 * readiness failure, abort, or deadline; live state is restored in all
 * outcomes. `guard` may be an AbortSignal or a {signal, deadlineMs} scope
 * (epoch ms via now()/Date.now); the budget covers stepping and PNG
 * encoding in captureSequence.
 */
export async function captureLayeredReplay(
  S: StudioBridge,
  session: SimSession,
  liveDriver: StudioMixerDriver,
  input: QuadCaptureInputs,
  options: LayeredReplayOptions,
  guard?: LayeredReplayGuard,
): Promise<LayeredReplayResult> {
  const { signal: guardSignal, deadlineMs: guardDeadline, now: guardNow } = normalizeGuard(guard);
  const throwIfGuard = () => {
    if (guardSignal?.aborted) throw abortError("layered replay aborted");
    if (guardDeadline !== undefined && guardNow() >= guardDeadline) throw abortError("layered replay deadline exceeded");
  };
  const awaitGuard = <T>(p: Promise<T>): Promise<T> => {
    throwIfGuard();
    if (!guardSignal && guardDeadline === undefined) return p;
    return new Promise<T>((resolve, reject) => {
      let settled = false;
      let timer: ReturnType<typeof setTimeout> | undefined;
      const onAbort = () => finish(() => reject(abortError(guardSignal?.aborted ? "layered replay aborted" : "layered replay deadline exceeded")));
      const finish = (fn: () => void) => {
        if (settled) return;
        settled = true;
        if (timer !== undefined) clearTimeout(timer);
        try { guardSignal?.removeEventListener?.("abort", onAbort); } catch { /* fake signals */ }
        fn();
      };
      if (guardSignal) {
        if (guardSignal.aborted) { reject(abortError("layered replay aborted")); return; }
        try { guardSignal.addEventListener?.("abort", onAbort, { once: true }); } catch { /* deadline timer still applies */ }
      }
      if (guardDeadline !== undefined) {
        const remain = guardDeadline - guardNow();
        if (remain <= 0) { finish(() => reject(abortError("layered replay deadline exceeded"))); return; }
        timer = setTimeout(onAbort, remain);
      }
      p.then(v => finish(() => resolve(v)), e => finish(() => reject(e)));
    });
  };

  // Validation before any hold, so bad input never touches live state.
  if (options.overlay === "skeletal_trace") throw new Error("layered replay: skeletal_trace is mutually exclusive with layered");
  if (options.layered_events && options.layered_preset) throw new Error("layered replay: layered_events and layered_preset are mutually exclusive");
  const times = options.timesSec;
  if (times) {
    for (let i = 0; i < times.length; i++) {
      const t = times[i]!;
      if (!Number.isFinite(t) || t < 0 || t > LAYERED_REPLAY_MAX_SEC) throw new Error("layered replay: times_sec values must be finite and within 0..30");
      if (i > 0 && t < times[i - 1]!) throw new Error("layered replay: times_sec must be non-decreasing");
    }
  }
  const horizonSec = options.layered_duration_sec ?? (times?.length ? times[times.length - 1]! : options.playheadS ?? 0);
  if (!Number.isFinite(horizonSec) || horizonSec < 0 || horizonSec > LAYERED_REPLAY_MAX_SEC) {
    throw new Error("layered replay: duration must be finite and within 0..30");
  }
  if (times?.length && horizonSec < times[times.length - 1]!) throw new Error("layered replay: layered_duration_sec must be >= max(times_sec)");
  const horizonMs = Math.round(horizonSec * 1000);
  const customs = (options.layered_events ?? []).map(e => {
    if (!Number.isFinite(e.at_sec) || e.at_sec < 0 || e.at_sec > horizonSec) throw new Error("layered replay: layered_events at_sec must be within the horizon");
    const kind = typeof e.kind === "string" ? e.kind.trim() : "";
    if (!kind || kind.length > 64) throw new Error("layered replay: layered_events kind must be a non-empty string of at most 64 chars");
    if (e.payload !== undefined && !isRec(e.payload)) throw new Error("layered replay: layered_events payload must be an object");
    return { atMs: Math.round(e.at_sec * 1000), kind, payload: e.payload };
  }).sort((a, b) => a.atMs - b.atMs);
  const smokes = options.layered_preset === "smoke" ? buildSmokeSchedule() : [];

  const stage = S.stage;
  const collector = new LayeredEventCollector(horizonSec);
  let result: LayeredReplayResult | null = null;
  let failure: unknown = null;
  const restoreErrors: string[] = [];

  let fenced = false;
  let recording = false;
  let initialized = false;
  let simMs = 0;
  let eventClockSec = 0;
  let engine: SimReplayEngine | null = null;
  let engineHandedOff = false;
  let manual: StudioMixerDriver | null = null;
  let contract: "update" | "legacy" = "legacy";
  let replayCtxRaw: Rec = {};
  let pendingSwap = false;
  let swapEpoch = 0;
  let smokeIdx = 0;
  let customIdx = 0;
  const markQueue: Array<{ clip: string; mark: string; timeSec: number }> = [];
  let pendingBeats: Array<{ atMs: number; beat: Beat }> = [];
  let intentEnds: Array<{ atMs: number; intentId: number }> = [];
  let intentCounter = 0;
  let legacyIntentId = 0;
  let legacySeq = 0;
  let replayOwnerToken: string | null = null;
  let prevSnap = new Map<string, LayerSnap>();
  const localSeqByInstance = new Map<number, number>();
  let localSeqCounter = 0;
  const releasedInstances = new Set<number>();
  let pendingTextures = new Set<string>();
  const diagnostics: string[] = [];
  let sessionResume: (() => void) | undefined;
  let liveResume: (() => void) | undefined;
  const liveWasActive = liveDriver.active();
  const replayOwnerGetter = () => replayOwnerToken;

  const localSeqFor = (instanceSeq: number): number => {
    let seq = localSeqByInstance.get(instanceSeq);
    if (seq === undefined) {
      seq = ++localSeqCounter;
      if (localSeqByInstance.size < 8192) localSeqByInstance.set(instanceSeq, seq);
    }
    return seq;
  };

  const onLifecycle = (ev: SpawnLifecycleEvent) => {
    if (fenced || !recording) return;
    if (ev.type === "released" && (ev.reason === "reset" || ev.reason === "dispose" || ev.reason === "hide")) return;
    if (ev.type === "released") {
      if (releasedInstances.has(ev.instanceSeq)) return;
      releasedInstances.add(ev.instanceSeq);
    }
    const seq = ev.mixerSeq !== null && Number.isSafeInteger(ev.mixerSeq) && ev.mixerSeq >= 0 ? ev.mixerSeq : localSeqFor(ev.instanceSeq);
    const base: CompanionStudioLayeredEvent = {
      t_sec: eventClockSec, type: "spawn", id: ev.id,
      action: ev.type === "placed" ? "spawn" : "despawn", seq,
      ...(ev.kind ? { kind: ev.kind } : {}),
      ...(ev.assetId ? { asset_id: ev.assetId } : {}),
      ...(anchorText(ev.anchor) ? { anchor: anchorText(ev.anchor) } : {}),
      ...(Number.isFinite(ev.ttlMs) ? { ttl_ms: Math.max(0, Math.round(ev.ttlMs)) } : {}),
    };
    collector.add(base);
  };

  const onMark = (name: string, clipKey: string, timeSec: number) => {
    if (fenced) return;
    const lane = [...prevSnap.values()].find(l => l.clip === clipKey)?.id;
    collector.add({ t_sec: eventClockSec, type: "mark", clip: clipKey, mark: name, ...(lane ? { lane } : {}) });
    if (markQueue.length < 64) {
      markQueue.push({ clip: String(normalizeMarkClipId(clipKey)), mark: name, timeSec: Number.isFinite(timeSec) ? timeSec : 0 });
    }
  };

  const diffLayers = (atMs: number) => {
    const layers = manual?.mixerState()?.layers ?? [];
    const next: LayerSnap[] = layers.map(l => ({ id: l.id, clip: l.clip, weight: clampWeight(l.weight), fadingOut: l.fadingOut, finished: l.finished }));
    diffLayerSnapshots(prevSnap, next, atMs / 1000, e => collector.add(e));
    prevSnap = new Map(next.map(l => [l.id, l]));
  };

  const buildCtx = (atMs: number): Rec => {
    const ui = isRec(replayCtxRaw["ui"]) ? replayCtxRaw["ui"] : {};
    const raw: Rec = { ...replayCtxRaw, catalog: (replayCtxRaw["catalog"] as unknown) ?? undefined, pendingLaptopSwap: pendingSwap,
      ui: { ...ui, clockMs: LAYERED_REPLAY_UTC_MS + atMs, utcClock: true } };
    return raw;
  };

  const makeEvent = (kind: string, payload: Rec | undefined, atMs: number): StateMachineEvent | null =>
    sanitizeEvent({ kind, atMs: LAYERED_REPLAY_UTC_MS + atMs, payload: payload ?? {} });

  const noteSessionSwitch = (ev: StateMachineEvent) => {
    if (ev.kind !== "session:switch") return;
    if (ev.payload.changed === true) { pendingSwap = true; swapEpoch++; } else pendingSwap = false;
  };

  async function applyBeat(beat: Beat, atMs: number, topSpawn?: CompanionIntent["spawn"]): Promise<void> {
    eventClockSec = atMs / 1000;
    const m = manual;
    if (m) {
      const resolved = m.deps.resolve(clipNames(beat));
      if (resolved) {
        const ok = await awaitGuard(m.deps.playBeat(beat, resolved, ++legacySeq));
        if (fenced) return;
        if (ok) diffLayers(atMs);
      }
    }
    throwIfGuard();
    if (topSpawn?.length) stage?.spawn?.(topSpawn as CompanionSpawn[], replayOwnerGetter);
    if (beat.spawn?.length) stage?.spawn?.(beat.spawn, replayOwnerGetter);
  }

  async function applyIntent(intent: CompanionIntent, atMs: number): Promise<void> {
    pendingBeats = [];
    intentEnds = [];
    const beats = beatsOf(intent);
    if (!beats.length) { replayOwnerToken = null; legacyIntentId = 0; return; }
    const intentId = ++intentCounter;
    legacyIntentId = intentId;
    replayOwnerToken = `legacy#${intentId}`;
    let acc = 0;
    for (let i = 0; i < beats.length; i++) {
      const beat = beats[i]!;
      const at = atMs + acc;
      acc += Math.round(beat.ms);
      if (i === 0) await applyBeat(beat, at, intent.spawn);
      else pendingBeats.push({ atMs: at, beat });
    }
    intentEnds.push({ atMs: atMs + acc, intentId });
  }

  async function applyDueBeats(atMs: number): Promise<void> {
    while (pendingBeats.length && pendingBeats[0]!.atMs <= atMs) {
      const due = pendingBeats.shift()!;
      await applyBeat(due.beat, due.atMs);
    }
    while (intentEnds.length && intentEnds[0]!.atMs <= atMs) {
      const end = intentEnds.shift()!;
      if (end.intentId === legacyIntentId) { legacyIntentId = 0; replayOwnerToken = null; }
    }
  }

  async function applyMixerState(state: MixerState, atMs: number): Promise<void> {
    eventClockSec = atMs / 1000;
    const clips = [...(state.base?.clip ? [state.base.clip] : []),
      ...(state.overlays ?? []).map(o => o.clip).filter(c => typeof c === "string" && c.length > 0)];
    replayOwnerToken = state.base
      ? [state.base.clip, state.base.section ?? "", state.base.startSec ?? "", state.base.endSec ?? "", state.base.seq ?? ""].join("|")
      : null;
    manual?.setMixerState(state);
    if (clips.length && manual) await awaitGuard(manual.ready(clips));
    if (fenced) return;
    diffLayers(atMs);
  }

  async function runTickAt(atMs: number, dtMs: number): Promise<void> {
    eventClockSec = atMs / 1000;
    throwIfGuard();
    const smokeDue: SmokeAction[] = [];
    while (smokeIdx < smokes.length && smokes[smokeIdx]!.atMs <= atMs) smokeDue.push(smokes[smokeIdx++]!);
    const customDue: typeof customs = [];
    while (customIdx < customs.length && customs[customIdx]!.atMs <= atMs) customDue.push(customs[customIdx++]!);
    const marks = markQueue.splice(0, markQueue.length);
    const eng = engine!;
    if (contract === "update") {
      const events: StateMachineEvent[] = [];
      for (const m of marks) { const ev = makeEvent("clip:mark", { clip: m.clip, mark: m.mark, timeSec: m.timeSec }, atMs); if (ev) events.push(ev); }
      for (const a of smokeDue) {
        if (a.ctx) replayCtxRaw = mergeCtx(replayCtxRaw, a.ctx);
        if (a.event) { const ev = makeEvent(a.event.kind, a.event.payload, atMs); if (ev) { noteSessionSwitch(ev); events.push(ev); } }
      }
      for (const c of customDue) { const ev = makeEvent(c.kind, c.payload, atMs); if (ev) { noteSessionSwitch(ev); events.push(ev); } }
      const stepResult = await awaitGuard(eng.stepUpdate!(dtMs, events, buildCtx(atMs), pendingSwap ? swapEpoch : undefined, { replay: true }));
      if (fenced) return;
      if (stepResult.swapLaptop) pendingSwap = false;
      const state = stepResult.state;
      if (state && !("fallback" in state)) await applyMixerState(state, atMs);
    } else {
      const deliver = async (ev: StateMachineEvent) => {
        noteSessionSwitch(ev);
        const r = await awaitGuard(eng.onEvent(ev, buildCtx(atMs)));
        if (fenced) return;
        if (r.intent) await applyIntent(r.intent, atMs);
      };
      for (const m of marks) { const ev = makeEvent("clip:mark", { clip: m.clip, mark: m.mark, timeSec: m.timeSec }, atMs); if (ev) await deliver(ev); }
      for (const a of smokeDue) {
        if (a.ctx) replayCtxRaw = mergeCtx(replayCtxRaw, a.ctx);
        if (a.event) { const ev = makeEvent(a.event.kind, a.event.payload, atMs); if (ev) await deliver(ev); }
      }
      for (const c of customDue) { const ev = makeEvent(c.kind, c.payload, atMs); if (ev) await deliver(ev); }
      const r = await awaitGuard(eng.tick(dtMs, buildCtx(atMs)));
      if (!fenced && r.intent) await applyIntent(r.intent, atMs);
    }
  }

  async function advanceTo(targetMs: number): Promise<void> {
    throwIfGuard();
    if (!initialized) { initialized = true; await runTickAt(0, 0); }
    while (simMs < targetMs) {
      throwIfGuard();
      let stopMs = Math.min(targetMs, (Math.floor(simMs / LAYERED_REPLAY_TICK_MS) + 1) * LAYERED_REPLAY_TICK_MS);
      const nb = pendingBeats[0]?.atMs;
      if (nb !== undefined && nb > simMs && nb < stopMs) stopMs = nb;
      const ne = intentEnds[0]?.atMs;
      if (ne !== undefined && ne > simMs && ne < stopMs) stopMs = ne;
      eventClockSec = stopMs / 1000;
      const dtSec = (stopMs - simMs) / 1000;
      if (dtSec > 0) { manual?.step(dtSec); stage?.frameSpawns?.(dtSec); }
      simMs = stopMs;
      diffLayers(simMs);
      await applyDueBeats(simMs);
      if (simMs % LAYERED_REPLAY_TICK_MS === 0) await runTickAt(simMs, LAYERED_REPLAY_TICK_MS);
      if (fenced) throw abortError("layered replay aborted");
    }
  }

  async function awaitSpawnsReady(): Promise<void> {
    if (!stage?.spawnsReady) return;
    throwIfGuard();
    let signal = guardSignal;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let controller: AbortController | undefined;
    if (!signal && guardDeadline !== undefined) {
      controller = new AbortController();
      signal = controller.signal;
      timer = setTimeout(() => controller?.abort(), Math.max(0, guardDeadline - guardNow()));
    }
    const timeoutMs = guardDeadline !== undefined ? Math.min(2000, Math.max(0, guardDeadline - guardNow())) : 2000;
    try {
      const ready = await awaitGuard(stage.spawnsReady({ signal, timeoutMs }));
      pendingTextures = new Set(ready.pending);
      if (ready.pending.length === 0 && ready.ready.length > 0) {
        eventClockSec = simMs / 1000;
        stage.frameSpawns?.(0);
      }
    } catch (e) {
      if (guardSignal?.aborted || (e instanceof Error && e.name === "AbortError")) throwIfGuard();
      // spawnsReady classifying as pending instead of throwing is the
      // contract; a throwing stage seam leaves textures unrecorded.
    } finally {
      if (timer !== undefined) clearTimeout(timer);
    }
  }

  const sample = async (t: number): Promise<void> => {
    if (fenced) throw abortError("layered replay aborted");
    throwIfGuard();
    const targetMs = Math.min(horizonMs, Math.max(0, Math.round(t * 1000)));
    if (targetMs >= simMs) await advanceTo(targetMs);
    else if (!initialized) { initialized = true; await runTickAt(0, 0); }
    await awaitSpawnsReady();
    throwIfGuard();
    eventClockSec = simMs / 1000;
    manual?.sampleZero();
    diffLayers(simMs);
  };

  try {
    throwIfGuard();
    sessionResume = session.holdForReplay();
    liveResume = liveDriver.hold();
    const source = session.replaySource();
    if (!source) throw new Error("layered replay: state machine is not ready (still loading or unavailable)");
    replayCtxRaw = { ...source.baseCtx };
    delete replayCtxRaw["memory"];
    replayCtxRaw["catalog"] = source.catalog;
    // Engine handoff: the creation is handed off only when awaitGuard
    // resolves it. A rejection (abort/deadline) aborts the stalled fresh
    // load promptly via the signal and registers a one-time late dispose
    // for a creation that settles anyway; a resolved engine is never
    // disposed by that handler, and the unwind dispose stays the single
    // owner once handed off.
    const creationAbort = new AbortController();
    let creationTimer: ReturnType<typeof setTimeout> | undefined;
    const abortCreation = () => { try { creationAbort.abort(); } catch { /* already aborted */ } };
    const cleanupCreationWatch = () => {
      if (creationTimer !== undefined) clearTimeout(creationTimer);
      try { guardSignal?.removeEventListener?.("abort", abortCreation); } catch { /* fake signals */ }
    };
    try { guardSignal?.addEventListener?.("abort", abortCreation, { once: true }); } catch { /* deadline timer still applies */ }
    if (guardDeadline !== undefined) creationTimer = setTimeout(abortCreation, Math.max(0, guardDeadline - guardNow()));
    let creation: Promise<SimReplayEngine | null>;
    try {
      creation = session.createReplayEngine({ source, signal: creationAbort.signal });
    } catch (abortErr) {
      abortCreation();
      cleanupCreationWatch();
      throw abortErr;
    }
    const disposeLateCreation = () => {
      let disposed = false;
      creation.then(eng => {
        if (eng && !disposed) { disposed = true; try { eng.dispose(); } catch { /* late fence */ } }
      }, () => undefined);
    };
    try {
      engine = await awaitGuard(creation);
    } catch (creationErr) {
      abortCreation();
      disposeLateCreation();
      throw creationErr;
    } finally {
      cleanupCreationWatch();
    }
    engineHandedOff = engine !== null;
    if (!engine) { disposeLateCreation(); throw new Error("layered replay: isolated replay engine unavailable"); }
    contract = engine.contract?.() ?? "legacy";
    if (contract === "update" && typeof engine.stepUpdate !== "function") {
      throw new Error("layered replay: update contract without stepUpdate");
    }
    manual = liveDriver.createManual({
      onMark,
      onSpawn: entry => { if (!fenced) stage?.spawnFromMixer?.(entry); },
      onDiagnostic: message => { if (!fenced && diagnostics.length < 4) diagnostics.push(message.slice(0, 200)); },
    });
    stage?.setLiveRenderGuarded?.(true);
    stage?.setSpawnsSuspended?.(true);
    stage?.setSpawnLifecycle?.(onLifecycle);
    stage?.setReplaySpawnContext?.({ getOwner: replayOwnerGetter });
    recording = false;
    stage?.clearSpawns?.("reset");
    recording = true;
    eventClockSec = 0;
    const captured = await awaitGuard(captureSequence(input, {
      packId: options.packId, view: options.view, timesSec: options.timesSec, frames: options.frames,
      startSec: options.startSec, endSec: options.endSec, background: options.background,
      foreground: options.foreground, hideProps: options.hideProps, clipKey: options.clipKey,
      playheadS: options.playheadS, labels: options.labels, document: options.document,
      maxFrames: options.maxFrames, replay: { durationSec: horizonSec, sample },
    }));
    throwIfGuard();
    await advanceTo(horizonMs);
    await awaitSpawnsReady();
    throwIfGuard();
    const notes = [captured.note,
      diagnostics.length ? "mixer: " + diagnostics.join("; ") : "",
      pendingTextures.size ? "sticker textures still loading: " + [...pendingTextures].join(", ") : "",
    ].filter(Boolean).join("; ");
    result = { ...captured, ...(notes ? { note: notes } : {}), layered: true,
      layered_events: collector.events, layered_events_truncated: collector.truncated };
  } catch (e) {
    failure = e;
  }

  // Unwind in every outcome; each step is guarded so one failure cannot
  // skip the rest. Cleanup despawns are fenced out of the timeline.
  fenced = true;
  recording = false;
  const unwind = (label: string, fn: () => void) => { try { fn(); } catch (e) { restoreErrors.push(label + ": " + errText(e)); } };
  unwind("manual stop", () => manual?.stop());
  unwind("engine dispose", () => engine?.dispose());
  unwind("clear spawns", () => stage?.clearSpawns?.("reset"));
  unwind("spawn lifecycle", () => stage?.setSpawnLifecycle?.(null));
  unwind("replay spawn context", () => stage?.setReplaySpawnContext?.(null));
  unwind("spawns suspended", () => stage?.setSpawnsSuspended?.(false));
  if (!liveWasActive) unwind("pose restore", () => S.evaluateCurrentPose?.());
  unwind("live driver resume", () => liveResume?.());
  unwind("session resume", () => sessionResume?.());
  unwind("live render guard", () => stage?.setLiveRenderGuarded?.(false));

  if (failure) throw failure;
  if (result && restoreErrors.length) {
    result = { ...result, note: mergeNote(result.note, "restore failed: " + restoreErrors.join("; ")) };
  }
  if (!result) throw abortError("layered replay aborted");
  return result;
}
