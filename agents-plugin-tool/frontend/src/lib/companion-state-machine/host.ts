import { buildContext, sanitizeEvent } from "./dto.ts";
import { validateIntent } from "./intent.ts";
import { createUpdateController } from "./update-host.ts";
export type { SandboxUpdateStep, UpdateControllerSnapshot } from "./update-host.ts";
import {
  BRIDGE_STARTUP_TIMEOUT_MAX_MS, BRIDGE_STARTUP_TIMEOUT_MS, CALL_TIMEOUT_MS, HARD_STALL_MS, INIT_TIMEOUT_MS, SCRIPT_MAX_BYTES, SELF_BUDGET_MS,
  STRIKE_LIMIT, TICK_INTERVAL_MS,
} from "./types.ts";
import type {
  BuiltinScenarioTable, HostFallbackReason, HostToBridge, StateMachineContext, StateMachineContract, WorkerProbe,
} from "./types.ts";
import {
  CALL_QUEUE_MAX, SANDBOX_ROUTE, STALL_SLACK_MS, STARTUP_SLICE_MS, browserEnv, isRecord, none,
} from "./host-env.ts";
import type {
  FrameHandle, SandboxDiagnostic, SandboxHost, SandboxHostOptions, SandboxResult, SandboxState, TimerHandle,
  ConductorSnapshot,
} from "./host-env.ts";
export {
  CALL_QUEUE_MAX, SANDBOX_ROUTE, STALL_SLACK_MS, STARTUP_SLICE_MS, browserEnv,
} from "./host-env.ts";
export type {
  ConductorSnapshot, FrameHandle, SandboxBridgeSlot, SandboxDiagnostic, SandboxEnv, SandboxHost,
  SandboxHostOptions, SandboxLoad, SandboxResult, SandboxState, TimerHandle,
} from "./host-env.ts";

type CallKind = "event" | "tick" | "probe";

type Call = {
  kind: CallKind;
  seq: number;
  build(generationId: number, seq: number): HostToBridge;
  catalog: StateMachineContext["catalog"];
  resolve(result: SandboxResult, probe?: WorkerProbe | null): void;
  /** The caller has its answer (a call-window miss); the reply is still awaited for liveness. */
  answered: boolean;
  timers: TimerHandle[];
};

type Current = {
  packId: string;
  etag: string;
  scriptText: string;
  builtinScenarios: BuiltinScenarioTable;
  initialCtx: StateMachineContext;
  rngSeed?: number;
};

export function createSandboxHost(options: SandboxHostOptions = {}): SandboxHost {
  const env = options.env ?? browserEnv();
  const src = options.src ?? SANDBOX_ROUTE;
  const bridgeSlot = options.bridgeSlot;
  const startupBudgetMs = typeof options.startupBudgetMs === "number" && Number.isFinite(options.startupBudgetMs)
    ? Math.min(BRIDGE_STARTUP_TIMEOUT_MAX_MS, Math.max(BRIDGE_STARTUP_TIMEOUT_MS, Math.round(options.startupBudgetMs)))
    : BRIDGE_STARTUP_TIMEOUT_MS;

  function callHook(hook: (() => void) | undefined): void {
    if (!hook) return;
    try {
      hook();
    } catch {
      // A live-recovery hook's failure must not stop the watchdog.
    }
  }

  let status: SandboxState["status"] = "idle";
  let current: Current | null = null;
  let reason = "";
  let recoverableFallback = false;
  let fallbackHostReason: HostFallbackReason | undefined;
  let lastGeneration = 0;
  let generationId = 0;
  let frame: FrameHandle | null = null;
  let initPosted = false;
  /** The current frame's bridge hello landed (or it was adopted already proven). */
  let bridgeReady = false;
  /** This frame must be removed rather than parked: startup timeout or failed handshake. */
  let frameDoomed = false;
  /** The Worker reported "booted": the startup clock ended and the init window runs. */
  let booted = false;
  let lifecycleTimers: TimerHandle[] = [];
  let strikes = 0;
  let nextSeq = 1;
  let inflight: Call | null = null;
  const queue: Call[] = [];
  /** packId -> the revision whose generation fell back, why, its closed code, and whether it is recoverable. */
  const failed = new Map<string, { etag: string; reason: string; recoverable: boolean; hostReason?: HostFallbackReason }>();
  let waiters: Array<(state: SandboxState) => void> = [];
  const listeners = new Set<(diagnostic: SandboxDiagnostic) => void>();
  let disposed = false;
  let visibilityEpoch = 0;
  const visibilityWaiters = new Set<() => void>();
  const timerCleanups = new WeakMap<TimerHandle[], Set<() => void>>();

  const updates = createUpdateController({
    env,
    isActive: () => status === "active" && !disposed,
    generationId: () => generationId,
    post: message => { frame?.post(message); },
    nextSeq: () => nextSeq++,
    clearTimers,
    deadline,
    responsiveDeadline,
    emit,
    strike,
    resetStrikes: () => { strikes = 0; },
    fallBack,
    onCleanUpdate: options.onCleanUpdate ? () => callHook(options.onCleanUpdate) : undefined,
    commitMemory: options.commitMemory,
  });

  const unlisten = env.listen(receive);
  const unlistenVisibility = env.onVisibilityChange(() => {
    visibilityEpoch++;
    for (const notify of [...visibilityWaiters]) notify();
  });

  function state(): SandboxState {
    if (status === "idle" || !current) return { status: "idle" };
    if (status === "fallback") return { status, packId: current.packId, etag: current.etag, reason, recoverable: recoverableFallback, ...(fallbackHostReason ? { hostReason: fallbackHostReason } : {}) };
    return { status, packId: current.packId, etag: current.etag, generationId };
  }

  function emit(kind: SandboxDiagnostic["kind"], message: string, durationMs?: number, recoverable?: boolean, hostReason?: HostFallbackReason): void {
    const diagnostic: SandboxDiagnostic = {
      kind, packId: current?.packId ?? "", etag: current?.etag ?? "", generationId, message, strikes,
    };
    if (durationMs !== undefined) diagnostic.durationMs = durationMs;
    if (recoverable !== undefined) diagnostic.recoverable = recoverable;
    if (hostReason !== undefined) diagnostic.hostReason = hostReason;
    for (const listener of [...listeners]) {
      try {
        listener(diagnostic);
      } catch {
        // A listener's failure must not stop the watchdog.
      }
    }
  }

  function settle(): void {
    if (status === "loading") return;
    const snapshot = state();
    const pending = waiters;
    waiters = [];
    for (const resolve of pending) resolve(snapshot);
  }

  function clearTimers(timers: TimerHandle[]): void {
    const cleanups = timerCleanups.get(timers);
    if (cleanups) {
      timerCleanups.delete(timers);
      for (const cleanup of [...cleanups]) cleanup();
    }
    for (const handle of timers) env.clearTimer(handle);
    timers.length = 0;
  }

  function registerCleanup(timers: TimerHandle[], cleanup: () => void): () => void {
    let cleanups = timerCleanups.get(timers);
    if (!cleanups) {
      cleanups = new Set();
      timerCleanups.set(timers, cleanups);
    }
    cleanups.add(cleanup);
    return () => {
      cleanups.delete(cleanup);
      if (cleanups.size === 0) timerCleanups.delete(timers);
    };
  }

  /** Runs check after ms, then once more after a yielded macrotask so an already-queued reply lands first. */
  function deadline(timers: TimerHandle[], ms: number, stillMissing: () => boolean, expire: () => void): void {
    timers.push(env.setTimer(() => {
      if (!stillMissing()) return;
      timers.push(env.setTimer(() => {
        if (stillMissing()) expire();
      }, 0));
    }, ms));
  }

  /**
   * Shared visibility-aware watchdog harness: clears its own timer on
   * completion or clearTimers(), tracks visibilityEpoch, and calls onArm()
   * whenever the document is visible and stillMissing() holds.
   */
  function watchVisibility(
    timers: TimerHandle[],
    stillMissing: () => boolean,
    onInvalidate: () => void,
    run: (controls: {
      schedule: (fn: () => void, delay: number) => void;
      finish: () => void;
      isDone: () => boolean;
      epoch: () => number;
    }) => void,
  ): void {
    let activeHandle: TimerHandle | null = null;
    let done = false;

    const clearActive = (): void => {
      if (activeHandle === null) return;
      env.clearTimer(activeHandle);
      const idx = timers.indexOf(activeHandle);
      if (idx >= 0) timers.splice(idx, 1);
      activeHandle = null;
    };

    const finish = (): void => {
      if (done) return;
      done = true;
      clearActive();
      visibilityWaiters.delete(onVisibility);
      unregisterCleanup();
    };

    const schedule = (fn: () => void, delay: number): void => {
      clearActive();
      const handle = env.setTimer(() => {
        if (activeHandle === handle) {
          const idx = timers.indexOf(handle);
          if (idx >= 0) timers.splice(idx, 1);
          activeHandle = null;
        }
        fn();
      }, delay);
      activeHandle = handle;
      timers.push(handle);
    };

    const controls = {
      schedule,
      finish,
      isDone: () => done,
      epoch: () => visibilityEpoch,
    };

    const onVisibility = (): void => {
      if (done) return;
      if (!stillMissing()) {
        finish();
        return;
      }
      clearActive();
      onInvalidate();
      if (!env.hidden()) run(controls);
    };

    const unregisterCleanup = registerCleanup(timers, finish);
    visibilityWaiters.add(onVisibility);
    if (!env.hidden()) run(controls);
  }

  /**
   * deadline for a call's reply window. The reply crosses the Worker and the
   * bridge frame, two message hops that share the page's main thread; a timer
   * that fires more than STALL_SLACK_MS late (or across a visibility change)
   * means the thread was busy or hidden, so the reply may still be queued
   * behind it. That window is not charged: it re-arms, bounded by the hard stall.
   */
  function stallTolerantDeadline(timers: TimerHandle[], ms: number, stillMissing: () => boolean, expire: () => void): void {
    const arm = (c: Parameters<Parameters<typeof watchVisibility>[3]>[0]): void => {
      if (c.isDone() || !stillMissing()) { c.finish(); return; }
      if (env.hidden()) return;
      const at = env.now();
      const armedEpoch = c.epoch();
      c.schedule(() => {
        if (c.isDone() || !stillMissing()) { c.finish(); return; }
        if (env.hidden() || c.epoch() !== armedEpoch || env.now() - at - ms > STALL_SLACK_MS) {
          if (!env.hidden()) arm(c);
          return;
        }
        const yieldEpoch = c.epoch();
        c.schedule(() => {
          if (c.isDone() || !stillMissing()) { c.finish(); return; }
          if (env.hidden() || c.epoch() !== yieldEpoch) {
            if (!env.hidden()) arm(c);
            return;
          }
          c.finish();
          expire();
        }, 0);
      }, ms);
    };
    watchVisibility(timers, stillMissing, () => {}, arm);
  }

  /**
   * Responsive-time deadline counted in STARTUP_SLICE_MS slices: a slice that
   * fired late (main thread busy) counts only its scheduled length, and any
   * visibility change invalidates accumulated responsive time and pauses while
   * the document is hidden.
   */
  function responsiveDeadline(timers: TimerHandle[], ms: number, stillMissing: () => boolean, expire: () => void): void {
    let spent = 0;
    const arm = (c: Parameters<Parameters<typeof watchVisibility>[3]>[0]): void => {
      if (c.isDone() || !stillMissing()) { c.finish(); return; }
      if (env.hidden()) { spent = 0; return; }
      const length = Math.min(STARTUP_SLICE_MS, ms - spent);
      const at = env.now();
      const sliceEpoch = c.epoch();
      c.schedule(() => {
        if (c.isDone() || !stillMissing()) { c.finish(); return; }
        if (env.hidden() || c.epoch() !== sliceEpoch) {
          spent = 0;
          if (!env.hidden()) arm(c);
          return;
        }
        spent += Math.min(Math.max(env.now() - at, 0), length);
        if (spent < ms) {
          arm(c);
          return;
        }
        const yieldEpoch = c.epoch();
        c.schedule(() => {
          if (c.isDone() || !stillMissing()) { c.finish(); return; }
          if (env.hidden() || c.epoch() !== yieldEpoch) {
            spent = 0;
            if (!env.hidden()) arm(c);
            return;
          }
          c.finish();
          expire();
        }, 0);
      }, length);
    };
    watchVisibility(timers, stillMissing, () => { spent = 0; }, arm);
  }

  function dropFrame(): void {
    clearTimers(lifecycleTimers);
    updates.onReset();
    if (frame) {
      if (generationId && initPosted) frame.post({ type: "dispose", generationId });
      if (bridgeSlot && bridgeReady && !frameDoomed) {
        // Park the responsive bridge for the next generation or a
        // replacement host; the dispose above already terminated its Worker.
        bridgeSlot.frame = frame;
      } else {
        frame.remove();
        if (bridgeSlot && bridgeSlot.frame === frame) bridgeSlot.frame = undefined;
      }
      if (bridgeSlot) bridgeSlot.lastGeneration = Math.max(bridgeSlot.lastGeneration ?? 0, lastGeneration);
    }
    frame = null;
    generationId = 0;
    initPosted = false;
    bridgeReady = false;
    frameDoomed = false;
    booted = false;
  }

  function drain(fallback: boolean, warning: string): void {
    const calls = inflight ? [inflight, ...queue] : [...queue];
    inflight = null;
    queue.length = 0;
    for (const call of calls) {
      clearTimers(call.timers);
      if (!call.answered) {
        call.answered = true;
        call.resolve(none(fallback, warning ? [warning] : []), null);
      }
    }
  }

  /** Ends the generation and falls back for the current revision. */
  function fallBack(why: string, recoverable: boolean, hostReason: HostFallbackReason): void {
    if (!current || status === "fallback") return;
    dropFrame();
    status = "fallback";
    reason = why;
    recoverableFallback = recoverable;
    fallbackHostReason = hostReason;
    failed.set(current.packId, { etag: current.etag, reason: why, recoverable, hostReason });
    emit("fallback", why, undefined, recoverable, hostReason);
    drain(true, "");
    settle();
  }

  function start(): void {
    if (!current) return;
    dropFrame();
    drain(false, "superseded by a new state machine load");
    status = "loading";
    reason = "";
    recoverableFallback = false;
    fallbackHostReason = undefined;
    strikes = 0;
    if (bridgeSlot) lastGeneration = Math.max(lastGeneration, bridgeSlot.lastGeneration ?? 0);
    generationId = ++lastGeneration;
    if (bridgeSlot) bridgeSlot.lastGeneration = generationId;
    const generation = generationId;
    const reused = bridgeSlot?.frame;
    if (reused) {
      // The parked bridge already sent its one-time hello; post init now.
      // Its startup clock below still bounds the Worker spawn and boot.
      bridgeSlot!.frame = undefined;
      frame = reused;
      bridgeReady = true;
      postInit();
    } else {
      frame = env.createFrame(src);
    }
    // Startup clock: bridge load and hello, init post, Worker spawn and
    // bootstrap, ending at "booted".
    responsiveDeadline(lifecycleTimers, startupBudgetMs,
      () => generationId === generation && status === "loading" && !booted,
      () => {
        frameDoomed = true;
        callHook(options.onStartupTimeout);
        const hostReason: HostFallbackReason = initPosted ? "worker-start-timeout" : "bridge-timeout";
        fallBack(initPosted
          ? "the sandbox Worker did not start within " + startupBudgetMs + " ms"
          : "the sandbox bridge did not load within " + startupBudgetMs + " ms", true, hostReason);
      });
  }

  function postInit(): void {
    if (!frame || !current || initPosted) return;
    initPosted = true;
    frame.post({
      type: "init", generationId, scriptText: current.scriptText,
      initialCtx: current.initialCtx, builtinScenarios: current.builtinScenarios,
      ...(current.rngSeed !== undefined ? { rngSeed: current.rngSeed } : {}),
    });
  }

  /** The Worker is about to import the script: the startup clock ends and the init window opens. */
  function onBooted(): void {
    if (status !== "loading" || !initPosted || booted) return;
    booted = true;
    clearTimers(lifecycleTimers);
    callHook(options.onBooted);
    const generation = generationId;
    responsiveDeadline(lifecycleTimers, INIT_TIMEOUT_MS,
      () => generationId === generation && status === "loading",
      () => fallBack("the state machine did not initialize within " + INIT_TIMEOUT_MS + " ms", true, "init-timeout"));
  }

  function strike(why: string, hostReason: HostFallbackReason, durationMs?: number): void {
    strikes++;
    emit("strike", why, durationMs, undefined, hostReason);
    if (strikes >= STRIKE_LIMIT) fallBack(STRIKE_LIMIT + " consecutive strikes; last: " + why, true, hostReason);
  }

  function pump(): void {
    if (status !== "active" || inflight || !frame) return;
    const call = queue.shift();
    if (!call) return;
    inflight = call;
    call.seq = nextSeq++;
    frame.post(call.build(generationId, call.seq));
    const seq = call.seq;
    const missing = () => inflight === call && call.seq === seq;
    stallTolerantDeadline(call.timers, CALL_TIMEOUT_MS, () => missing() && !call.answered, () => {
      call.answered = true;
      call.resolve(none(false, ["the state machine missed its " + CALL_TIMEOUT_MS + " ms reply window"]), null);
      strike("no reply within " + CALL_TIMEOUT_MS + " ms", "call-timeout");
    });
    responsiveDeadline(call.timers, HARD_STALL_MS, missing,
      () => fallBack("the state machine stalled for " + HARD_STALL_MS + " ms", true, "hard-stall"));
  }

  function finish(call: Call, result: SandboxResult, probe?: WorkerProbe | null): void {
    clearTimers(call.timers);
    if (inflight === call) inflight = null;
    if (!call.answered) {
      call.answered = true;
      call.resolve(result, probe);
    }
  }

  function onResult(call: Call, msg: { [key: string]: unknown }): void {
    const durationMs = msg["durationMs"];
    if (typeof durationMs !== "number" || !Number.isFinite(durationMs) || durationMs < 0) {
      finish(call, none(true));
      fallBack("protocol violation: the reply carries no duration", false, "protocol-no-duration");
      return;
    }
    const protocolError = msg["protocolError"];
    if (protocolError !== undefined) {
      finish(call, none(true));
      fallBack("protocol violation: " + String(protocolError), false, "protocol-error");
      return;
    }
    const late = call.answered;
    const error = msg["error"];
    if (error !== undefined) {
      finish(call, { intent: null, durationMs, warnings: ["the state machine threw: " + String(error)], fallback: false });
      if (!late) strike("handler threw: " + String(error), "handler-throw", durationMs);
      pump();
      return;
    }
    const checked = validateIntent(msg["intent"], call.catalog);
    if (!checked.ok) {
      finish(call, none(true));
      fallBack("protocol violation: " + checked.error, false, "invalid-intent");
      return;
    }
    for (const warning of checked.warnings) emit("warning", warning, durationMs);
    const result: SandboxResult = { intent: checked.intent, durationMs, warnings: checked.warnings, fallback: false };
    if (late) {
      // Already counted as a call-window miss; the reply only proves liveness.
      finish(call, result);
    } else if (durationMs > SELF_BUDGET_MS) {
      finish(call, result);
      strike("handler ran " + durationMs.toFixed(1) + " ms (budget " + SELF_BUDGET_MS + " ms)", "self-budget", durationMs);
      if (status !== "active") {
        // The strike ended the generation; the caller already has the intent.
        return;
      }
    } else {
      strikes = 0;
      finish(call, result);
    }
    pump();
  }

  function receive(source: unknown, data: unknown): void {
    if (disposed || !frame || source !== frame.window || !isRecord(data)) return;
    const type = data["type"], generation = data["generationId"];
    if (typeof generation !== "number") return;
    if (type === "ready" && generation === 0) {
      // The bridge's hello, or the daemon's "bridge unavailable" stand-in.
      if (status !== "loading" || initPosted) return;
      if (data["ok"] === true) {
        bridgeReady = true;
        postInit();
      } else {
        frameDoomed = true;
        fallBack("the sandbox bridge is unavailable", false, "bridge-hello-failed");
      }
      return;
    }
    if (generation !== generationId || generation === 0) return;
    if (type === "booted") {
      onBooted();
      return;
    }
    if (type === "ready") {
      if (status !== "loading" || !initPosted) return;
      clearTimers(lifecycleTimers);
      if (data["ok"] === true) {
        status = "active";
        strikes = 0;
        const nextContract: StateMachineContract = data["contract"] === "update" ? "update" : "legacy";
        updates.onReady(nextContract);
        const durationMs = data["durationMs"];
        emit("ready", "the state machine is running", typeof durationMs === "number" ? durationMs : undefined);
        settle();
        pump();
      } else {
        fallBack("the state machine failed to load: " + String(data["error"] ?? "unknown error"), false, "worker-ready-failed");
      }
      return;
    }
    if (status !== "active") return;
    if (type === "update-result" || type === "alive") {
      updates.onMessage(type, data);
      return;
    }
    const call = inflight;
    if (!call || data["seq"] !== call.seq) return;
    if (type === "result" && call.kind !== "probe") {
      onResult(call, data);
    } else if (type === "probe" && call.kind === "probe") {
      const probe = data["probe"];
      finish(call, none(false), isRecord(probe) ? probe as WorkerProbe : null);
      pump();
    }
  }

  function enqueue(call: Call): void {
    if (call.kind === "tick") {
      const index = queue.findIndex(queued => queued.kind === "tick");
      if (index >= 0) {
        const [stale] = queue.splice(index, 1);
        stale!.answered = true;
        stale!.resolve(none(false, ["tick coalesced with a newer tick"]), null);
      }
    }
    if (queue.length >= CALL_QUEUE_MAX) {
      call.answered = true;
      call.resolve(none(false, ["the state machine call queue is full"]), null);
      return;
    }
    queue.push(call);
    pump();
  }

  function request(kind: CallKind, build: Call["build"], ctx: StateMachineContext | null): Promise<{ result: SandboxResult; probe: WorkerProbe | null }> {
    return new Promise(resolve => {
      if (disposed || (status !== "active" && status !== "loading")) {
        resolve({ result: none(true), probe: null });
        return;
      }
      enqueue({
        kind, seq: 0, build, answered: false, timers: [],
        catalog: ctx?.catalog ?? { clips: [], expressions: [], gestures: [] },
        resolve: (result, probe) => resolve({ result, probe: probe ?? null }),
      });
    });
  }

  /** Falls back and answers true when text is over SCRIPT_MAX_BYTES; no frame is started. */
  function oversized(text: string): boolean {
    if (new TextEncoder().encode(text).length <= SCRIPT_MAX_BYTES) return false;
    dropFrame();
    drain(true, "");
    status = "loading";
    fallBack("the script exceeds " + SCRIPT_MAX_BYTES + " bytes", false, "script-oversize");
    return true;
  }

  const host: SandboxHost = {
    load(spec) {
      if (disposed) return Promise.resolve(state());
      if (!isRecord(spec) || typeof spec.packId !== "string" || typeof spec.etag !== "string" ||
          typeof spec.scriptText !== "string") {
        return Promise.reject(new TypeError("load expects { packId, etag, scriptText, builtinScenarios, ctx }"));
      }
      const same = current && current.packId === spec.packId && current.etag === spec.etag;
      if (same && (status === "loading" || status === "active")) {
        return status === "active" ? Promise.resolve(state()) : new Promise(resolve => waiters.push(resolve));
      }
      dropFrame();
      drain(true, "");
      current = {
        packId: spec.packId, etag: spec.etag, scriptText: spec.scriptText,
        builtinScenarios: isRecord(spec.builtinScenarios) ? spec.builtinScenarios as BuiltinScenarioTable : {},
        initialCtx: buildContext(spec.ctx),
        rngSeed: typeof spec.rngSeed === "number" && Number.isFinite(spec.rngSeed) ? spec.rngSeed : undefined,
      };
      const remembered = failed.get(spec.packId);
      if (remembered && remembered.etag !== spec.etag) failed.delete(spec.packId);
      if (remembered && remembered.etag === spec.etag) {
        // Fallback persists for this revision until retry() or a new etag.
        status = "fallback";
        reason = remembered.reason;
        recoverableFallback = remembered.recoverable;
        fallbackHostReason = remembered.hostReason;
        settle();
        return Promise.resolve(state());
      }
      if (oversized(spec.scriptText)) return Promise.resolve(state());
      const ready = new Promise<SandboxState>(resolve => waiters.push(resolve));
      start();
      return ready;
    },

    async onEvent(event, ctx) {
      const clean = sanitizeEvent(event);
      if (!clean) return none(status !== "active" && status !== "loading", ["the event was rejected by the allowlist"]);
      const view = buildContext(ctx);
      const { result } = await request("event", (generation, seq) => ({ type: "event", generationId: generation, seq, event: clean, ctx: view }), view);
      return result;
    },

    async tick(dtMs, ctx) {
      const dt = typeof dtMs === "number" && Number.isFinite(dtMs) ? Math.max(0, Math.min(dtMs, 2_147_483_647)) : 0;
      const view = buildContext(ctx);
      const { result } = await request("tick", (generation, seq) => ({ type: "tick", generationId: generation, seq, dtMs: dt, ctx: view }), view);
      return result;
    },

    async probe() {
      const { probe } = await request("probe", (generation, seq) => ({ type: "probe", generationId: generation, seq }), null);
      return probe;
    },

    retry() {
      if (disposed || !current) return Promise.resolve(state());
      failed.delete(current.packId);
      // retry restarts the same text, so it honors the same cap as load().
      if (oversized(current.scriptText)) return Promise.resolve(state());
      const ready = new Promise<SandboxState>(resolve => waiters.push(resolve));
      start();
      return ready;
    },

    dispose() {
      if (disposed) return;
      updates.onDispose();
      dropFrame();
      drain(true, "");
      status = "idle";
      current = null;
      reason = "";
      recoverableFallback = false;
      fallbackHostReason = undefined;
      settle();
      disposed = true;
      unlisten();
      unlistenVisibility();
      visibilityWaiters.clear();
      listeners.clear();
    },

    state,

    conductorSnapshot(): ConductorSnapshot {
      const updateSnapshot = updates.snapshot();
      return {
        generationId,
        strikes,
        paused: updateSnapshot.paused,
        inflight: inflight !== null,
        pendingUpdatesCount: updateSnapshot.pendingUpdatesCount,
        pendingAck: updateSnapshot.pendingAck,
        lastAckAgeMs: updateSnapshot.lastAckAgeMs,
        startupBudgetMs,
      };
    },

    onDiagnostic(listener) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },

    onMixerState(listener) {
      return updates.onMixerState(listener);
    },

    onSwapLaptop(listener) {
      return updates.onSwapLaptop(listener);
    },

    startUpdateTicker(getCtx, onState, getEpoch) {
      return updates.startUpdateTicker(getCtx, onState, getEpoch);
    },

    setPaused(paused) {
      updates.setPaused(paused);
    },

    isUpdateActive() {
      return updates.isUpdateActive();
    },

    contract() {
      return updates.contract();
    },

    queueEvent(event) {
      return updates.queueEvent(event);
    },

    stepUpdate(dtMs, events, ctx, pendingEpoch, options) {
      return updates.stepUpdate(dtMs, events, ctx, pendingEpoch, options);
    },

    startTicker(getCtx, onIntent) {
      let timer: TimerHandle | null = null;
      let last = env.now();
      let stopped = false;
      let busy = false;
      const arm = () => {
        if (stopped || busy || timer !== null || env.hidden()) return;
        timer = env.setTimer(fire, TICK_INTERVAL_MS);
      };
      const fire = async () => {
        timer = null;
        if (stopped || env.hidden()) return;
        const at = env.now();
        const dt = Math.max(0, at - last);
        last = at;
        if (updates.contract() === "update") {
          arm();
          return;
        }
        busy = true;
        try {
          const result = await host.tick(dt, getCtx());
          if (!stopped && result.intent) onIntent(result.intent, result);
        } catch {
          // A failing ctx source or consumer skips this tick only.
        } finally {
          busy = false;
        }
        arm();
      };
      const stopVisibility = env.onVisibilityChange(() => {
        if (env.hidden()) {
          if (timer !== null) env.clearTimer(timer);
          timer = null;
        } else {
          // Hidden time is not a tick interval.
          last = env.now();
          arm();
        }
      });
      arm();
      return () => {
        stopped = true;
        if (timer !== null) env.clearTimer(timer);
        timer = null;
        stopVisibility();
      };
    },
  };
  return host;
}
