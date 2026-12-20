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
// 600 positive ticks); inputs still pending at a non-grid horizon are
// flushed by one partial final tick ending at the horizon. All sim times
// are exact floats (never rounded to whole milliseconds), so sub-ms
// stamps such as 0.0005s keep their fractional position. clip:mark events
// fired by the mixer are recorded at the end of the sub-step that fired
// them and fed back into the next SM tick.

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

const noteEncoder = new TextEncoder();

/** Bounds a result note to 512 chars and 1024 UTF-8 bytes (whichever cuts
 * first), by codepoints so multi-byte characters are never split. */
function boundNote(text: string): string {
  let out = [...text].slice(0, 512).join("");
  while (out && (out.length > 512 || noteEncoder.encode(out).length > 1024)) out = [...out].slice(0, -1).join("");
  return out;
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
  const horizonMs = horizonSec * 1000;
  const customs = (options.layered_events ?? []).map(e => {
    if (!Number.isFinite(e.at_sec) || e.at_sec < 0 || e.at_sec > horizonSec) throw new Error("layered replay: layered_events at_sec must be within the horizon");
    const kind = typeof e.kind === "string" ? e.kind.trim() : "";
    if (!kind || [...kind].length > 64) throw new Error("layered replay: layered_events kind must be a non-empty string of at most 64 chars");
    if (e.payload !== undefined && !isRec(e.payload)) throw new Error("layered replay: layered_events payload must be an object");
    return { atMs: e.at_sec * 1000, kind, payload: e.payload };
  }).sort((a, b) => a.atMs - b.atMs);
  const smokes = options.layered_preset === "smoke" ? buildSmokeSchedule() : [];

  // One bundled guard for the whole replay: the caller's signal (when it
  // has no deadline) is used directly; with a deadline, a single
  // controller + single timer cover the entire capture, so inner awaits
  // only register a signal listener (no timer per step). The timer and
  // any forwarding listener are released in the `finally` below.
  let guardAbortSignal: AbortSignal | undefined = guardSignal;
  let guardTimer: ReturnType<typeof setTimeout> | undefined;
  let cleanupGuardLink: (() => void) | undefined;
  if (guardDeadline !== undefined) {
    const bundled = new AbortController();
    guardAbortSignal = bundled.signal;
    const onGuardAbort = () => { try { bundled.abort(); } catch { /* already aborted */ } };
    try { guardSignal?.addEventListener?.("abort", onGuardAbort, { once: true }); } catch { /* deadline timer still applies */ }
    cleanupGuardLink = () => { try { guardSignal?.removeEventListener?.("abort", onGuardAbort); } catch { /* fake signals */ } };
    guardTimer = setTimeout(onGuardAbort, Math.max(0, guardDeadline - guardNow()));
  }
  const guardAbortMessage = () => guardDeadline !== undefined && guardNow() >= guardDeadline
    ? "layered replay deadline exceeded" : "layered replay aborted";
  const throwIfGuard = () => {
    if (guardDeadline !== undefined && guardNow() >= guardDeadline) throw abortError("layered replay deadline exceeded");
    if (guardAbortSignal?.aborted || guardSignal?.aborted) throw abortError("layered replay aborted");
  };
  const awaitGuard = <T>(p: Promise<T>): Promise<T> => {
    throwIfGuard();
    const sig = guardAbortSignal;
    if (!sig) return p;
    return new Promise<T>((resolve, reject) => {
      let settled = false;
      const onAbort = () => finish(() => reject(abortError(guardAbortMessage())));
      const finish = (fn: () => void) => {
        if (settled) return;
        settled = true;
        try { sig.removeEventListener?.("abort", onAbort); } catch { /* fake signals */ }
        fn();
      };
      if (sig.aborted) { reject(abortError(guardAbortMessage())); return; }
      try { sig.addEventListener?.("abort", onAbort, { once: true }); } catch { /* flag-only signal: boundary checks still apply */ }
      p.then(v => finish(() => resolve(v)), e => finish(() => reject(e)));
    });
  };

  const stage = S.stage;
  const collector = new LayeredEventCollector(horizonSec);
  let result: LayeredReplayResult | null = null;
  let failure: unknown = null;
  const restoreErrors: string[] = [];

  let fenced = false;
  let recording = false;
  let initialized = false;
  let simMs = 0;
  let lastTickMs = 0;
  let nextTickMs = LAYERED_REPLAY_TICK_MS;
  let positiveTicks = 0;
  let stageAcquired = false;
  let sourcePackId = "";
  let sourceEtag = "";
  let bridgePackIdAtStart: string | undefined;
  let bridgeRevAtStart: string | undefined;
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
  const pendingTextures = new Set<string>();
  const diagnostics: string[] = [];
  let sessionResume: (() => void) | undefined;
  let liveResume: (() => void) | undefined;
  const liveWasActive = liveDriver.active();
  const replayOwnerGetter = () => replayOwnerToken;

  /** Fences a pack/rev change that landed while an await was pending:
   * either seam (the session's loaded source or the bridge's bound
   * pack/rev) moving away from its capture-time value aborts the replay
   * instead of sampling the new pack under the old replay's timeline.
   * A null replaySource (session busy/loading) is not by itself a change;
   * the bridge values captured with the source still guard that window. */
  const assertCurrent = () => {
    if (!sourcePackId) return;
    const cur = session.replaySource();
    if (cur && (cur.packId !== sourcePackId || cur.etag !== sourceEtag)) {
      throw new Error("layered replay: pack changed during replay");
    }
    if (bridgePackIdAtStart && S.state?.packInfo?.id !== bridgePackIdAtStart) {
      throw new Error("layered replay: pack changed during replay");
    }
    if (bridgeRevAtStart && S.state?.rev !== bridgeRevAtStart) {
      throw new Error("layered replay: pack changed during replay");
    }
  };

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
        throwIfGuard(); assertCurrent();
        if (ok) diffLayers(atMs);
      }
    }
    throwIfGuard(); assertCurrent();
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
      acc += beat.ms;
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
      if (end.intentId === legacyIntentId) {
        legacyIntentId = 0; replayOwnerToken = null;
        // The hold is over: halt the manual mixer exactly as the live
        // IntentPlayer halts at intent end, instead of leaving the last
        // beat's base clip running on. The diff records its fade/exit
        // pair at the end time.
        eventClockSec = end.atMs / 1000;
        manual?.stop();
        diffLayers(end.atMs);
      }
    }
  }

  async function applyMixerState(state: MixerState, atMs: number): Promise<void> {
    eventClockSec = atMs / 1000;
    const clips = [...(state.base?.clip ? [state.base.clip] : []),
      ...(state.overlays ?? []).map(o => o.clip).filter(c => typeof c === "string" && c.length > 0)];
    replayOwnerToken = state.base
      ? [state.base.clip, state.base.section ?? "", state.base.startSec ?? "", state.base.endSec ?? "", state.base.seq ?? ""].join("|")
      : null;
    // Await clip readiness BEFORE applying the state: a cold program
    // would otherwise activate late (when its load settles mid-step) and
    // the enter/crossfade diff would be stamped at the wrong time.
    if (clips.length && manual) {
      await awaitGuard(manual.ready(clips));
      if (fenced) return;
      throwIfGuard(); assertCurrent();
    }
    if (fenced) return;
    manual?.setMixerState(state);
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
    // One ordered event batch for both contracts: queued clip marks,
    // then due smoke actions (their ctx patches merge as they are
    // collected), then due custom inputs. The update contract consumes
    // the batch in a single stepUpdate; the legacy contract delivers it
    // event by event ahead of its tick.
    const events: StateMachineEvent[] = [];
    for (const m of marks) { const ev = makeEvent("clip:mark", { clip: m.clip, mark: m.mark, timeSec: m.timeSec }, atMs); if (ev) events.push(ev); }
    for (const a of smokeDue) {
      if (a.ctx) replayCtxRaw = mergeCtx(replayCtxRaw, a.ctx);
      if (a.event) { const ev = makeEvent(a.event.kind, a.event.payload, atMs); if (ev) { noteSessionSwitch(ev); events.push(ev); } }
    }
    for (const c of customDue) { const ev = makeEvent(c.kind, c.payload, atMs); if (ev) { noteSessionSwitch(ev); events.push(ev); } }
    if (contract === "update") {
      const stepResult = await awaitGuard(eng.stepUpdate!(dtMs, events, buildCtx(atMs), pendingSwap ? swapEpoch : undefined, { replay: true }));
      if (fenced) return;
      throwIfGuard(); assertCurrent();
      // A fallen-back worker has no pose opinion: fail the capture
      // instead of silently sampling the stale mixer pose as success.
      if (stepResult.fallback || (stepResult.state && "fallback" in stepResult.state)) {
        throw new Error("layered replay: update engine fell back");
      }
      if (stepResult.swapLaptop) pendingSwap = false;
      const state = stepResult.state;
      if (state && !("fallback" in state)) await applyMixerState(state, atMs);
    } else {
      for (const ev of events) {
        const r = await awaitGuard(eng.onEvent(ev, buildCtx(atMs)));
        if (fenced) return;
        throwIfGuard(); assertCurrent();
        if (r.fallback) throw new Error("layered replay: legacy engine fell back");
        if (r.intent) await applyIntent(r.intent, atMs);
      }
      const r = await awaitGuard(eng.tick(dtMs, buildCtx(atMs)));
      if (fenced) return;
      throwIfGuard(); assertCurrent();
      if (r.fallback) throw new Error("layered replay: legacy engine fell back");
      if (r.intent) await applyIntent(r.intent, atMs);
    }
  }

  async function advanceTo(targetMs: number, final = false): Promise<void> {
    throwIfGuard();
    if (!initialized) { initialized = true; await runTickAt(0, 0); lastTickMs = 0; }
    while (simMs < targetMs - 1e-9) {
      throwIfGuard();
      let stopMs = Math.min(targetMs, nextTickMs);
      // Snap a target that lands within a nanosecond-scale epsilon of
      // the grid onto the grid so float products (t * 1000) neither skip
      // nor double-run the tick at that boundary.
      if (Math.abs(stopMs - nextTickMs) <= 1e-6) stopMs = nextTickMs;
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
      if (Math.abs(simMs - nextTickMs) <= 1e-6) {
        await runTickAt(simMs, simMs - lastTickMs);
        lastTickMs = simMs;
        nextTickMs += LAYERED_REPLAY_TICK_MS;
        positiveTicks++;
        if (positiveTicks > 600) throw new Error("layered replay: positive tick budget exceeded");
      }
      if (fenced) throw abortError("layered replay aborted");
    }
    // Terminal flush: inputs (custom/smoke due, or queued clip marks)
    // still pending at a non-grid horizon run in one partial final tick
    // ending at the horizon. Grid ticks to a <=30s horizon number at
    // most 599 before this point, so the partial tick is at most the
    // 600th positive step.
    if (final && lastTickMs < simMs - 1e-9) {
      const hasDue = markQueue.length > 0
        || (customIdx < customs.length && customs[customIdx]!.atMs <= simMs + 1e-9)
        || (smokeIdx < smokes.length && smokes[smokeIdx]!.atMs <= simMs + 1e-9);
      if (hasDue) {
        if (positiveTicks >= 600) throw new Error("layered replay: positive tick budget exceeded");
        await runTickAt(simMs, simMs - lastTickMs);
        lastTickMs = simMs;
        positiveTicks++;
      }
    }
  }

  async function awaitSpawnsReady(): Promise<void> {
    if (!stage?.spawnsReady) return;
    throwIfGuard();
    const timeoutMs = guardDeadline !== undefined ? Math.min(2000, Math.max(0, guardDeadline - guardNow())) : 2000;
    try {
      const ready = await awaitGuard(stage.spawnsReady({ signal: guardAbortSignal, timeoutMs }));
      assertCurrent();
      // Union, never replace: a texture still loading at any sampled
      // tile is recorded in the note even if it becomes ready later.
      // No frameSpawns here: the caller frames spawns at zero (after
      // sampleZero) so the sampled pose and spawn visibility agree.
      for (const p of ready.pending) {
        if (typeof p === "string" && p && pendingTextures.size < 128) pendingTextures.add(p);
      }
    } catch (e) {
      if (e instanceof Error && e.message.startsWith("layered replay: pack changed")) throw e;
      if (guardAbortSignal?.aborted || guardSignal?.aborted || (e instanceof Error && e.name === "AbortError")) throwIfGuard();
      // spawnsReady classifying as pending instead of throwing is the
      // contract; a throwing stage seam leaves textures unrecorded.
    }
  }

  const sample = async (t: number): Promise<void> => {
    if (fenced) throw abortError("layered replay aborted");
    throwIfGuard();
    const targetMs = Number.isFinite(t) ? Math.min(horizonMs, Math.max(0, t * 1000)) : simMs;
    if (targetMs >= simMs) await advanceTo(targetMs, targetMs >= horizonMs - 1e-9);
    else if (!initialized) { initialized = true; await runTickAt(0, 0); lastTickMs = 0; }
    await awaitSpawnsReady();
    throwIfGuard(); assertCurrent();
    if (fenced) throw abortError("layered replay aborted");
    eventClockSec = simMs / 1000;
    // Zero/duplicate stamps and post-update samples alike: frame the
    // current mixer pose first (sampleZero), then frame spawns at zero
    // delta (particles + just-readied sticker textures), so the tile
    // the caller renders next shows pose and spawn visibility from the
    // same instant. Neither call advances replay time.
    manual?.sampleZero();
    stage?.frameSpawns?.(0);
    diffLayers(simMs);
  };

  try {
    throwIfGuard();
    sessionResume = session.holdForReplay();
    liveResume = liveDriver.hold();
    const source = session.replaySource();
    if (!source) throw new Error("layered replay: state machine is not ready (still loading or unavailable)");
    sourcePackId = source.packId;
    sourceEtag = source.etag;
    bridgePackIdAtStart = S.state?.packInfo?.id;
    bridgeRevAtStart = typeof S.state?.rev === "string" && S.state.rev ? S.state.rev : undefined;
    replayCtxRaw = { ...source.baseCtx };
    delete replayCtxRaw["memory"];
    replayCtxRaw["catalog"] = source.catalog;
    // Engine handoff: the creation is handed off only when awaitGuard
    // resolves it, and the fresh load itself receives the bundled guard
    // signal so a stalled load aborts promptly. A rejection (abort/
    // deadline) registers a one-time late dispose for a creation that
    // settles anyway; a resolved engine is never disposed by that
    // handler, and the unwind dispose stays the single owner once
    // handed off (marked immediately, before any further check).
    let creation: Promise<SimReplayEngine | null>;
    try {
      creation = session.createReplayEngine({ source, signal: guardAbortSignal });
    } catch (creationErr) {
      throw creationErr;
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
      disposeLateCreation();
      throw creationErr;
    }
    engineHandedOff = engine !== null;
    throwIfGuard(); assertCurrent();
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
    // The stage is acquired only here, once the manual driver exists:
    // until this flag is set the unwind must not clear live spawns or
    // alter any live guard (a creation/source failure never touched
    // the stage, so it must not reset it either).
    stageAcquired = true;
    stage?.setLiveRenderGuarded?.(true);
    stage?.setSpawnsSuspended?.(true);
    stage?.setSpawnLifecycle?.(onLifecycle);
    stage?.setReplaySpawnContext?.({ getOwner: replayOwnerGetter });
    recording = false;
    stage?.clearSpawns?.("reset");
    recording = true;
    eventClockSec = 0;
    // Await captureSequence directly — never race it with awaitGuard:
    // an outer race could reject (and unwind/resume live) while its
    // inner sample await is still settling, letting captureSequence's
    // renderer restore run after live rendering resumed. Cancellation
    // reaches the inner awaits through the bundled guard signal (each
    // raced individually), captureSequence checks the same signal
    // before rendering any tile and bounds its PNG encode with it, and
    // its `finally` restores the renderer before this await settles.
    const captured = await captureSequence(input, {
      packId: options.packId, view: options.view, timesSec: options.timesSec, frames: options.frames,
      startSec: options.startSec, endSec: options.endSec, background: options.background,
      foreground: options.foreground, hideProps: options.hideProps, clipKey: options.clipKey,
      playheadS: options.playheadS, labels: options.labels, document: options.document,
      maxFrames: options.maxFrames, replay: { durationSec: horizonSec, sample, ...(guardAbortSignal ? { signal: guardAbortSignal } : {}) },
    });
    throwIfGuard(); assertCurrent();
    await advanceTo(horizonMs, true);
    await awaitSpawnsReady();
    throwIfGuard(); assertCurrent();
    const stickerNote = pendingTextures.size ? "sticker textures still loading: " + [...pendingTextures].join(", ") : "";
    const notes = boundNote([captured.note, stickerNote,
      diagnostics.length ? "mixer: " + diagnostics.join("; ") : "",
    ].filter(Boolean).join("; "));
    result = { ...captured, ...(notes ? { note: notes } : {}), layered: true,
      layered_events: collector.events, layered_events_truncated: collector.truncated };
  } catch (e) {
    failure = e;
  } finally {
    // Unwind in every outcome; each step is guarded so one failure cannot
    // skip the rest. Cleanup despawns are fenced out of the timeline.
    // Stage guard/spawn resets run only when the stage was acquired.
    if (guardTimer !== undefined) clearTimeout(guardTimer);
    cleanupGuardLink?.();
    fenced = true;
    recording = false;
    const unwind = (label: string, fn: () => void) => { try { fn(); } catch (e) { restoreErrors.push(label + ": " + errText(e)); } };
    unwind("manual stop", () => manual?.stop());
    unwind("engine dispose", () => { if (engineHandedOff) engine?.dispose(); });
    if (stageAcquired) {
      unwind("clear spawns", () => stage?.clearSpawns?.("reset"));
      unwind("spawn lifecycle", () => stage?.setSpawnLifecycle?.(null));
      unwind("replay spawn context", () => stage?.setReplaySpawnContext?.(null));
      unwind("spawns suspended", () => stage?.setSpawnsSuspended?.(false));
      if (!liveWasActive) unwind("pose restore", () => S.evaluateCurrentPose?.());
    }
    unwind("live driver resume", () => liveResume?.());
    unwind("session resume", () => sessionResume?.());
    if (stageAcquired) unwind("live render guard", () => stage?.setLiveRenderGuarded?.(false));
  }

  if (failure) throw failure;
  if (result && restoreErrors.length) {
    result = { ...result, note: boundNote(mergeNote(result.note, "restore failed: " + restoreErrors.join("; "))) };
  }
  if (!result) throw abortError("layered replay aborted");
  return result;
}
