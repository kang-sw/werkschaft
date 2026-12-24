// 20 Hz declarative update loop for companion state-machine scripts exporting
// update(dtMs, events, ctx). Handles fire-and-forget posting, event batching
// with coalescing and cap, nextTickMs hints, visibility/collapsed pause with
// elapsed-dtMs wake, 1 Hz liveness ack with hard-stall bound, reversible
// fallback, and epoch-matched swapLaptop commits.

import { buildContext, MS_MAX, sanitizeEvent } from "./dto.ts";
import { MEMORY_INVALID_WARNING, stampMemoryWrite } from "./memory.ts";
import { validateMixerState } from "./mixer-state.ts";
import {
  HARD_STALL_MS, REPLAY_UPDATE_EVENTS_MAX, SELF_BUDGET_MS, UPDATE_ACK_MS, UPDATE_EVENTS_MAX, UPDATE_INTERVAL_MS,
} from "./types.ts";
import type {
  HostFallbackReason, HostToBridge, MemoryCommit, MixerUpdate, StateMachineContext, StateMachineContract, StateMachineEvent,
} from "./types.ts";
import type { SandboxDiagnostic, SandboxEnv, TimerHandle } from "./host.ts";

const PENDING_UPDATES_MAX = 64;

export type UpdateHostDeps = {
  env: SandboxEnv;
  isActive(): boolean;
  generationId(): number;
  post(message: HostToBridge): void;
  nextSeq(): number;
  clearTimers(timers: TimerHandle[]): void;
  deadline(timers: TimerHandle[], ms: number, stillMissing: () => boolean, expire: () => void): void;
  responsiveDeadline?(timers: TimerHandle[], ms: number, stillMissing: () => boolean, expire: () => void): void;
  emit(kind: SandboxDiagnostic["kind"], message: string, durationMs?: number, recoverable?: boolean, hostReason?: HostFallbackReason): void;
  strike(why: string, hostReason: HostFallbackReason, durationMs?: number): void;
  resetStrikes(): void;
  fallBack(why: string, recoverable: boolean, hostReason: HostFallbackReason): void;
  /** A validated, within-budget update-result (state or clean hold) or a clean alive heartbeat. */
  onCleanUpdate?: () => void;
  /** Optional memory sink; only the live primary host injects one. */
  commitMemory?: (change: MemoryCommit) => void;
};

type UpdateTickerState = {
  getCtx: () => unknown;
  onState?: (state: MixerUpdate) => void;
  getEpoch?: () => number | undefined;
  stopVisibility: () => void;
  timer: TimerHandle | null;
  nextDueAt: number;
  lastTickAt: number;
  lastAckAt: number;
};

export type SandboxUpdateStep = {
  state: MixerUpdate | null;
  durationMs: number;
  warnings: string[];
  fallback: boolean;
  swapLaptop: boolean;
  pendingEpoch?: number;
};

/**
 * Read-only update-controller diagnostics for the conductor snapshot
 * (ticket 261222 (6550)): primitives only, freshly built per call, with no
 * scheduling side effects. `lastAckAgeMs` is `env.now()` minus the ticker's
 * `lastAckAt` ack-cadence marker (when the last ack-requesting tick was
 * dispatched, not when its reply arrived); it is `null` when no ticker is
 * running or the age is unavailable/non-finite (6558).
 */
export type UpdateControllerSnapshot = {
  paused: boolean;
  pendingUpdatesCount: number;
  pendingAck: boolean;
  lastAckAgeMs: number | null;
};

type PendingUpdate = {
  catalog: StateMachineContext["catalog"];
  expectedEpoch?: number;
  resolve?: (step: SandboxUpdateStep) => void;
  timers?: TimerHandle[];
};

export type UpdateController = {
  contract(): StateMachineContract | null;
  isUpdateActive(): boolean;
  /** Bounded read-only diagnostics snapshot (6550); never drives the scheduler. */
  snapshot(): UpdateControllerSnapshot;
  onReady(contract: StateMachineContract): void;
  onReset(): void;
  onDispose(): void;
  setPaused(paused: boolean): void;
  queueEvent(raw: unknown): boolean;
  stepUpdate(dtMs: number, events: unknown[], ctx: unknown, pendingEpoch?: number, options?: { replay?: boolean }): Promise<SandboxUpdateStep>;
  onMixerState(listener: (state: MixerUpdate) => void): () => void;
  onSwapLaptop(listener: (epoch: number) => void): () => void;
  startUpdateTicker(
    getCtx: () => unknown,
    onState?: (state: MixerUpdate) => void,
    getEpoch?: () => number | undefined,
  ): () => void;
  onMessage(type: "update-result" | "alive", data: { [key: string]: unknown }): void;
};

function isHoverPointer(event: StateMachineEvent): boolean {
  return event.kind === "ui:pointer" &&
    (event.payload.action === undefined || event.payload.action === "hover");
}

export function createUpdateController(deps: UpdateHostDeps): UpdateController {
  const { env } = deps;
  let activeContract: StateMachineContract | null = null;
  let reversibleFallback = false;
  let explicitPaused = false;
  let paused = false;
  let hintMs = UPDATE_INTERVAL_MS;
  let droppedEvents = 0;
  const eventQueue: StateMachineEvent[] = [];
  const pendingUpdates = new Map<number, PendingUpdate>();
  const committedEpochs = new Set<number>();
  let committedMemorySeq = Number.NEGATIVE_INFINITY;
  let pendingAck: { seq: number; timers: TimerHandle[] } | null = null;
  let ticker: UpdateTickerState | null = null;
  const mixerListeners = new Set<(state: MixerUpdate) => void>();
  const swapListeners = new Set<(epoch: number) => void>();

  function isEffectivelyPaused(): boolean {
    return env.hidden() || explicitPaused;
  }

  function clearAck(): void {
    if (!pendingAck) return;
    deps.clearTimers(pendingAck.timers);
    pendingAck = null;
  }

  function clearTickerTimer(): void {
    if (!ticker || ticker.timer === null) return;
    env.clearTimer(ticker.timer);
    ticker.timer = null;
    ticker.nextDueAt = 0;
  }

  function stopTicker(): void {
    if (!ticker) return;
    clearTickerTimer();
    ticker.stopVisibility();
    ticker = null;
  }

  function canRunUpdate(): boolean {
    return deps.isActive() && activeContract === "update";
  }

  function nextBoundaryAt(now: number, lastTickAt: number): number {
    const elapsed = Math.max(0, now - lastTickAt);
    const step = Math.max(UPDATE_INTERVAL_MS, Math.ceil(elapsed / UPDATE_INTERVAL_MS) * UPDATE_INTERVAL_MS);
    return lastTickAt + step;
  }

  function scheduleAt(dueAt: number): void {
    if (!ticker || !canRunUpdate() || isEffectivelyPaused()) return;
    clearTickerTimer();
    const now = env.now();
    const delay = Math.max(0, dueAt - now);
    ticker.nextDueAt = now + delay;
    ticker.timer = env.setTimer(() => {
      if (!ticker) return;
      ticker.timer = null;
      ticker.nextDueAt = 0;
      fireUpdate();
    }, delay);
  }

  function armNext(): void {
    if (!ticker || !canRunUpdate() || isEffectivelyPaused()) return;
    const now = env.now();
    let due = ticker.lastTickAt + hintMs;
    if (eventQueue.length > 0) {
      due = Math.min(due, nextBoundaryAt(now, ticker.lastTickAt));
    }
    scheduleAt(due);
  }

  function shortenForEvent(): void {
    if (!ticker || !canRunUpdate() || isEffectivelyPaused()) return;
    if (ticker.timer === null) return;
    const boundary = nextBoundaryAt(env.now(), ticker.lastTickAt);
    if (boundary < ticker.nextDueAt) {
      scheduleAt(boundary);
    }
  }

  function updateHint(nextHint: number): void {
    hintMs = nextHint;
    if (!ticker || !canRunUpdate() || isEffectivelyPaused() || ticker.timer === null) return;
    armNext();
  }

  function fireUpdate(): void {
    if (!ticker || !canRunUpdate() || isEffectivelyPaused()) return;
    const now = env.now();
    const dtMs = Math.max(0, Math.min(MS_MAX, now - ticker.lastTickAt));
    ticker.lastTickAt = now;

    if (droppedEvents > 0) {
      const count = droppedEvents;
      droppedEvents = 0;
      deps.emit("warning", count + " queued update event(s) dropped (cap " + UPDATE_EVENTS_MAX + ")");
    }
    const events = eventQueue.splice(0, eventQueue.length);

    let rawCtx: unknown;
    try {
      rawCtx = ticker.getCtx();
    } catch {
      armNext();
      return;
    }
    const ctx = buildContext(rawCtx);

    let pendingEpoch: number | undefined;
    if (ticker.getEpoch) {
      try {
        const epoch = ticker.getEpoch();
        if (typeof epoch === "number" && Number.isFinite(epoch)) pendingEpoch = epoch;
      } catch {
        // Ignore a failing epoch getter for this tick.
      }
    }

    const ack = !pendingAck && (now - ticker.lastAckAt >= UPDATE_ACK_MS);
    if (ack) ticker.lastAckAt = now;

    const seq = deps.nextSeq();
    const generation = deps.generationId();
    pendingUpdates.set(seq, { catalog: ctx.catalog, ...(pendingEpoch !== undefined ? { expectedEpoch: pendingEpoch } : {}) });
    if (pendingUpdates.size > PENDING_UPDATES_MAX) {
      const oldest = pendingUpdates.keys().next().value;
      if (oldest !== undefined) pendingUpdates.delete(oldest);
    }

    const msg: Extract<HostToBridge, { type: "update" }> = {
      type: "update",
      generationId: generation,
      seq,
      dtMs,
      events,
      ctx,
      ack,
    };
    if (pendingEpoch !== undefined) msg.pendingEpoch = pendingEpoch;
    deps.post(msg);

    if (ack) {
      const timers: TimerHandle[] = [];
      const ackRecord = { seq, timers };
      pendingAck = ackRecord;
      (deps.responsiveDeadline ?? deps.deadline)(
        timers,
        HARD_STALL_MS,
        () => pendingAck === ackRecord && deps.isActive() && deps.generationId() === generation,
        () => deps.fallBack("the state machine stalled for " + HARD_STALL_MS + " ms", true, "hard-stall"),
      );
    }

    armNext();
  }

  function syncPauseState(): void {
    const nextPaused = isEffectivelyPaused();
    if (nextPaused === paused) return;
    paused = nextPaused;
    if (paused) {
      clearTickerTimer();
      clearAck();
    } else if (ticker && canRunUpdate()) {
      fireUpdate();
    }
  }

  function notifyMixerState(state: MixerUpdate): void {
    for (const listener of [...mixerListeners]) {
      try {
        listener(state);
      } catch {
        // A listener's failure must not stop the update loop.
      }
    }
    if (ticker?.onState) {
      try {
        ticker.onState(state);
      } catch {
        // A ticker consumer's failure must not stop the update loop.
      }
    }
  }

  function clearPendingWaiters(): void {
    for (const pending of pendingUpdates.values()) {
      if (pending.timers) deps.clearTimers(pending.timers);
      pending.resolve?.({ state: null, durationMs: 0, warnings: [], fallback: true, swapLaptop: false });
    }
    pendingUpdates.clear();
  }

  function maybeCommitSwap(data: { [key: string]: unknown }, fallbackEpoch?: number): void {
    if (data["swapLaptop"] !== true) return;
    const echoed = data["pendingEpoch"];
    if (typeof echoed !== "number" || !Number.isFinite(echoed)) return;
    let currentEpoch: number | undefined;
    try {
      currentEpoch = ticker?.getEpoch ? ticker.getEpoch() : fallbackEpoch;
    } catch {
      return;
    }
    if (typeof currentEpoch !== "number" || !Number.isFinite(currentEpoch)) return;
    if (echoed !== currentEpoch || committedEpochs.has(echoed)) return;
    committedEpochs.add(echoed);
    for (const listener of [...swapListeners]) {
      try {
        listener(echoed);
      } catch {
        // A listener's failure must not stop the update loop.
      }
    }
  }

  /**
   * Epoch guard for a memory-carrying reply. The dispatch epoch recorded in
   * the pending update is compared with the ticker's current epoch when a
   * getter exists, even when the reply carries no swap echo; a supplied
   * echo must match both the recorded dispatch epoch and the current
   * epoch. When no epoch was ever set (no dispatch epoch and no getter),
   * memory is not gated on epochs at all, so stepUpdate and memory-only
   * replies commit without any epoch.
   */
  function memoryEpochStale(data: { [key: string]: unknown }, pending: PendingUpdate): boolean {
    const hasEcho = Object.hasOwn(data, "pendingEpoch");
    const echoed = hasEcho ? data["pendingEpoch"] : undefined;
    if (hasEcho) {
      if (typeof echoed !== "number" || !Number.isFinite(echoed)) return true;
      if (pending.expectedEpoch !== undefined && echoed !== pending.expectedEpoch) return true;
    }
    if (!ticker?.getEpoch) return false;
    let currentEpoch: number | undefined;
    try {
      currentEpoch = ticker.getEpoch();
    } catch {
      return pending.expectedEpoch !== undefined || hasEcho;
    }
    if (typeof currentEpoch !== "number" || !Number.isFinite(currentEpoch)) {
      return pending.expectedEpoch !== undefined || hasEcho;
    }
    if (hasEcho) return echoed !== currentEpoch;
    return pending.expectedEpoch !== undefined && pending.expectedEpoch !== currentEpoch;
  }

  function warnMemoryInvalid(warnings: string[], durationMs: number): void {
    deps.emit("warning", MEMORY_INVALID_WARNING, durationMs);
    if (!warnings.includes(MEMORY_INVALID_WARNING)) warnings.push(MEMORY_INVALID_WARNING);
  }

  function deliverMemoryCommit(change: MemoryCommit): void {
    if (!deps.commitMemory) return;
    try {
      deps.commitMemory(change);
    } catch {
      // A failing sink must not stop the update loop or strike the script.
    }
  }

  /**
   * Stamps and commits the reply's memory write (or clear) exactly once.
   * Callers invoke this only on the clean update-result paths (no error, no
   * protocol error, state already validated); the pending record has
   * already been consumed by seq, so duplicate replies never reach here.
   * Over-budget and stale replies (epoch or an older seq than the highest
   * committed write this generation) drop the write silently; the
   * authoritative stamp revalidates the payload, and a malformed payload
   * warn-drops with the constant warning (no payload data) and never
   * strikes. Absent a sink, valid writes are no-ops.
   */
  function maybeCommitMemory(
    data: { [key: string]: unknown },
    pending: PendingUpdate,
    seq: number,
    durationMs: number,
    warnings: string[],
  ): void {
    if (!Object.hasOwn(data, "memory")) return;
    if (durationMs > SELF_BUDGET_MS) return;
    if (memoryEpochStale(data, pending)) return;
    if (seq <= committedMemorySeq) return;
    const rawMemory = data["memory"];
    if (rawMemory === null) {
      committedMemorySeq = seq;
      deliverMemoryCommit(null);
      return;
    }
    const stamped = stampMemoryWrite(rawMemory, Date.now());
    if (!stamped) {
      warnMemoryInvalid(warnings, durationMs);
      return;
    }
    committedMemorySeq = seq;
    deliverMemoryCommit(stamped);
  }

  return {
    contract: () => activeContract,

    isUpdateActive: () => deps.isActive() && activeContract === "update" && !reversibleFallback,

    snapshot(): UpdateControllerSnapshot {
      let lastAckAgeMs: number | null = null;
      if (ticker) {
        const age = env.now() - ticker.lastAckAt;
        if (Number.isFinite(age) && age >= 0) lastAckAgeMs = age;
      }
      return {
        paused: isEffectivelyPaused(),
        pendingUpdatesCount: pendingUpdates.size,
        pendingAck: pendingAck !== null,
        lastAckAgeMs,
      };
    },

    onReady(nextContract) {
      activeContract = nextContract;
      reversibleFallback = false;
      hintMs = UPDATE_INTERVAL_MS;
      clearAck();
      pendingUpdates.clear();
      committedEpochs.clear();
      committedMemorySeq = Number.NEGATIVE_INFINITY;
      if (nextContract !== "update") {
        eventQueue.length = 0;
        droppedEvents = 0;
        clearTickerTimer();
        return;
      }
      if (ticker) {
        const now = env.now();
        ticker.lastTickAt = now;
        ticker.lastAckAt = now;
        paused = isEffectivelyPaused();
        if (!paused) armNext();
      }
    },

    onReset() {
      clearAck();
      clearTickerTimer();
      clearPendingWaiters();
      committedEpochs.clear();
      committedMemorySeq = Number.NEGATIVE_INFINITY;
      eventQueue.length = 0;
      droppedEvents = 0;
      activeContract = null;
      reversibleFallback = false;
      hintMs = UPDATE_INTERVAL_MS;
    },

    onDispose() {
      stopTicker();
      this.onReset();
      mixerListeners.clear();
      swapListeners.clear();
    },

    setPaused(value) {
      explicitPaused = value === true;
      syncPauseState();
    },

    queueEvent(raw) {
      if (!canRunUpdate()) return false;
      const clean = sanitizeEvent(raw);
      if (!clean) return false;
      if (clean.kind === "ui:scroll") {
        const idx = eventQueue.findIndex(item => item.kind === "ui:scroll");
        if (idx >= 0) eventQueue.splice(idx, 1);
      } else if (isHoverPointer(clean)) {
        const idx = eventQueue.findIndex(isHoverPointer);
        if (idx >= 0) eventQueue.splice(idx, 1);
      }
      if (eventQueue.length >= UPDATE_EVENTS_MAX) {
        eventQueue.shift();
        droppedEvents++;
      }
      eventQueue.push(clean);
      shortenForEvent();
      return true;
    },

    stepUpdate(dtMs, rawEvents, rawCtx, pendingEpoch, options) {
      if (!canRunUpdate()) {
        return Promise.resolve({ state: null, durationMs: 0, warnings: [], fallback: true, swapLaptop: false });
      }
      const dt = typeof dtMs === "number" && Number.isFinite(dtMs) ? Math.max(0, Math.min(MS_MAX, dtMs)) : 0;
      const events: StateMachineEvent[] = [];
      // Replay-only: carry every injected event (<=64) plus mark feedback; real-time batches keep the 32 cap.
      const maxEvents = options?.replay ? REPLAY_UPDATE_EVENTS_MAX : UPDATE_EVENTS_MAX;
      if (Array.isArray(rawEvents)) {
        for (const item of rawEvents) {
          const clean = sanitizeEvent(item);
          if (!clean) continue;
          if (events.length >= maxEvents) events.shift();
          events.push(clean);
        }
      }
      const ctx = buildContext(rawCtx);
      const epoch = typeof pendingEpoch === "number" && Number.isFinite(pendingEpoch) ? pendingEpoch : undefined;
      const seq = deps.nextSeq();
      const generation = deps.generationId();
      return new Promise<SandboxUpdateStep>(resolve => {
        const timers: TimerHandle[] = [];
        const record: PendingUpdate = {
          catalog: ctx.catalog,
          ...(epoch !== undefined ? { expectedEpoch: epoch } : {}),
          resolve,
          timers,
        };
        pendingUpdates.set(seq, record);
        (deps.responsiveDeadline ?? deps.deadline)(
          timers,
          HARD_STALL_MS,
          () => pendingUpdates.get(seq) === record && deps.isActive() && deps.generationId() === generation,
          () => deps.fallBack("the state machine stalled for " + HARD_STALL_MS + " ms", true, "hard-stall"),
        );
        const msg: Extract<HostToBridge, { type: "update" }> = {
          type: "update", generationId: generation, seq, dtMs: dt, events, ctx, ack: true,
        };
        if (epoch !== undefined) msg.pendingEpoch = epoch;
        deps.post(msg);
      });
    },

    onMixerState(listener) {
      mixerListeners.add(listener);
      return () => { mixerListeners.delete(listener); };
    },

    onSwapLaptop(listener) {
      swapListeners.add(listener);
      return () => { swapListeners.delete(listener); };
    },

    startUpdateTicker(getCtx, onState, getEpoch) {
      stopTicker();
      const now = env.now();
      paused = isEffectivelyPaused();
      const stopVisibility = env.onVisibilityChange(syncPauseState);
      const current: UpdateTickerState = {
        getCtx,
        ...(onState ? { onState } : {}),
        ...(getEpoch ? { getEpoch } : {}),
        stopVisibility,
        timer: null,
        nextDueAt: 0,
        lastTickAt: now,
        lastAckAt: now,
      };
      ticker = current;
      if (canRunUpdate() && !paused) armNext();
      return () => {
        if (ticker === current) stopTicker();
      };
    },

    onMessage(type, data) {
      if (!canRunUpdate()) return;
      const seq = data["seq"];
      if (typeof seq !== "number") return;
      const durationMs = data["durationMs"];
      if (typeof durationMs !== "number" || !Number.isFinite(durationMs) || durationMs < 0) {
        deps.fallBack("protocol violation: the reply carries no duration", false, "protocol-no-duration");
        return;
      }
      if (pendingAck && seq >= pendingAck.seq) clearAck();

      const pending = pendingUpdates.get(seq);
      if (!pending) return;
      pendingUpdates.delete(seq);
      if (pending.timers) deps.clearTimers(pending.timers);

      const finish = (
        state: MixerUpdate | null,
        warnings: string[],
        fallback: boolean,
        swapLaptop = false,
      ): void => {
        if (!pending.resolve) return;
        const echoed = data["pendingEpoch"];
        pending.resolve({
          state, durationMs, warnings, fallback, swapLaptop,
          ...(swapLaptop && typeof echoed === "number" && Number.isFinite(echoed) ? { pendingEpoch: echoed } : {}),
        });
      };

      if (type === "alive") {
        if (durationMs <= SELF_BUDGET_MS) {
          deps.resetStrikes();
          deps.onCleanUpdate?.();
        }
        finish(null, [], false, false);
        return;
      }

      const protocolError = data["protocolError"];
      if (protocolError !== undefined) {
        deps.fallBack("protocol violation: " + String(protocolError), false, "protocol-error");
        finish(null, [], true, false);
        return;
      }
      const error = data["error"];
      if (error !== undefined) {
        deps.strike("handler threw: " + String(error), "handler-throw", durationMs);
        finish(null, ["the state machine threw: " + String(error)], !deps.isActive(), false);
        return;
      }

      const swapFlag = data["swapLaptop"] === true;
      const hasState = Object.hasOwn(data, "state") && data["state"] !== undefined;
      if (hasState) {
        const checked = validateMixerState(data["state"], pending.catalog);
        if (!checked.ok) {
          deps.fallBack("protocol violation: invalid mixer state: " + checked.error, false, "invalid-mixer-state");
          finish(null, [], true, false);
          return;
        }
        for (const warning of checked.warnings) deps.emit("warning", warning, durationMs);
        const stepWarnings = [...checked.warnings];
        if (checked.state !== null) {
          if ("fallback" in checked.state) {
            reversibleFallback = true;
          } else {
            reversibleFallback = false;
            updateHint(checked.state.nextTickMs ?? UPDATE_INTERVAL_MS);
          }
          notifyMixerState(checked.state);
        }
        maybeCommitSwap(data, pending.expectedEpoch);
        maybeCommitMemory(data, pending, seq, durationMs, stepWarnings);
        if (durationMs > SELF_BUDGET_MS) {
          deps.strike("handler ran " + durationMs.toFixed(1) + " ms (budget " + SELF_BUDGET_MS + " ms)", "self-budget", durationMs);
        } else {
          deps.resetStrikes();
          deps.onCleanUpdate?.();
        }
        finish(checked.state, stepWarnings, !deps.isActive(), swapFlag);
        return;
      }

      // Hold reply: reported because of swapLaptop, memory, and/or over-budget self time.
      // A within-budget hold is clean operation for live-recovery purposes
      // (it fires onCleanUpdate) but, as before, it does not reset strikes.
      const holdWarnings: string[] = [];
      maybeCommitSwap(data, pending.expectedEpoch);
      maybeCommitMemory(data, pending, seq, durationMs, holdWarnings);
      if (durationMs > SELF_BUDGET_MS) {
        deps.strike("handler ran " + durationMs.toFixed(1) + " ms (budget " + SELF_BUDGET_MS + " ms)", "self-budget", durationMs);
      } else {
        deps.onCleanUpdate?.();
      }
      finish(null, holdWarnings, !deps.isActive(), swapFlag);
    },
  };
}
