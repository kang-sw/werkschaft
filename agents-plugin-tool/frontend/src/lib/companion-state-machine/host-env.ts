// Main-thread host of the companion state-machine sandbox.
//
// It frames the opaque-origin bridge (<iframe sandbox="allow-scripts">, never
// allow-same-origin), loads one pack script per generation into the bridge's
// blob: module Worker, and turns every call into a validated result:
//
// - Inputs: events pass sanitizeEvent and ctx is rebuilt by buildContext, so
//   only allowlisted, structured-cloneable data is ever posted.
// - Replies: a message counts only when event.source is the current frame's
//   window, its generationId is the active generation and its seq is the
//   call in flight; everything else is dropped.
// - Calls run one at a time (a queued tick is coalesced), so a call's 150 ms
//   window never includes time spent behind another call.
// - Startup is two clocks. The startup budget (BRIDGE_STARTUP_TIMEOUT_MS by
//   default, bounded to [2000, 5000] via options.startupBudgetMs for live
//   adaptive cold-start budgets) bounds the host's own work: framing the
//   bridge, its hello, the Worker spawn and bootstrap.
//   It counts responsive time only (100 ms slices; a late slice counts its
//   scheduled length), since the same-origin bridge frame shares the main
//   thread with whatever else the page is doing, such as a VRM parse.
//   The 1500 ms init window starts only when the Worker reports "booted" (just
//   before it imports the pack script), so a loaded host does not charge
//   frame and Worker startup to the script, while a script whose top level
//   hangs still falls back at 1500 ms.
// - Watchdog: 1500 ms for init, 150 ms per call, 1000 ms hard stall. Before any
//   deadline counts, the host yields one macrotask so a reply that was
//   already queued behind the timer (a main-thread stall delays both) is
//   delivered first; a call timer that fires over 10 ms late (a busy main
//   thread) re-arms the window instead of charging it. Init and hard-stall
//   watchdogs measure responsive time in 100 ms slices and invalidate their
//   window across document visibility changes so main-thread stalls and
//   background throttling are never charged to the script. A 150 ms miss
//   resolves the caller with no intent and is a strike; a self-measured
//   duration over 15 ms or a thrown handler is a strike; a clean reply resets
//   the count. Five consecutive strikes are timing pressure, not a dead
//   script, so the strike limit falls back recoverable (ticket 261222
//   (6546)); a hard stall, an init timeout, or a protocol
//   violation (an intent validateIntent rejects, or one the Worker could not
//   clone) end the generation with their established classifications
//   (startup/init/hard-stall/strike recoverable, script/protocol/oversize not).
//   Ending a generation posts "dispose" so the bridge terminates the old
//   Worker. Without an external bridgeSlot the frame is then removed (the
//   standalone Studio cleanup); with one, a bridge that proved responsive
//   (its hello landed and this generation did not end in a startup timeout
//   or a failed handshake) is parked in the slot for the next generation or
//   a replacement host to reuse, while an unresponsive bridge is removed
//   and recreated. Unknown catalog names are warnings only.
// - Fallback means "no script opinion": calls resolve with intent null and
//   fallback true, and the classic scenario runner (the arbitration
//   authority, which already runs the built-in table) decides. Fallback is
//   remembered per pack revision: loading the same packId + etag again stays
//   in fallback; a new etag or retry() starts a fresh generation.

import type { SandboxUpdateStep } from "./update-host.ts";
export type { SandboxUpdateStep, UpdateControllerSnapshot } from "./update-host.ts";
import type {
  BuiltinScenarioTable, CompanionIntent, HostFallbackReason, HostToBridge, MemoryCommit, MixerUpdate, StateMachineContext,
  StateMachineContract, WorkerProbe,
} from "./types.ts";

export const SANDBOX_ROUTE = "/companion/state-machine-sandbox";
/** The startup clock's sampling step; see responsiveDeadline. */
export const STARTUP_SLICE_MS = 100;
/** A call timer firing later than this past its due time means the main thread was busy. */
export const STALL_SLACK_MS = 10;
/** Calls waiting behind the one in flight; more resolve at once with no intent. */
export const CALL_QUEUE_MAX = 32;

export type TimerHandle = unknown;

/** A framed bridge: its window (compared with event.source), a poster, and removal. */
export type FrameHandle = {
  readonly window: unknown;
  post(message: HostToBridge): void;
  remove(): void;
};

/** Everything the host touches outside itself; injectable for tests. */
export type SandboxEnv = {
  now(): number;
  setTimer(fn: () => void, ms: number): TimerHandle;
  clearTimer(handle: TimerHandle): void;
  createFrame(src: string): FrameHandle;
  listen(handler: (source: unknown, data: unknown) => void): () => void;
  hidden(): boolean;
  onVisibilityChange(handler: () => void): () => void;
};

export type SandboxLoad = {
  packId: string;
  etag: string;
  /** state-machine.js text, or "" for the built-in engine only. */
  scriptText: string;
  builtinScenarios: BuiltinScenarioTable;
  /** Raw ctx input; rebuilt by buildContext. */
  ctx?: unknown;
  /** Replay-only: deterministic Math.random seed forwarded to the Worker init; unset (live) loads keep the native random. */
  rngSeed?: number;
};

export type SandboxResult = {
  intent: CompanionIntent | null;
  /** The Worker's self-measured handler time; 0 when no reply was used. */
  durationMs: number;
  warnings: string[];
  /** true when the sandbox gave no opinion because it is idle or fell back. */
  fallback: boolean;
};

export type SandboxState =
  | { status: "idle" }
  | { status: "loading" | "active"; packId: string; etag: string; generationId: number }
  | { status: "fallback"; packId: string; etag: string; reason: string; recoverable?: boolean; hostReason?: HostFallbackReason };

export type SandboxDiagnostic = {
  kind: "ready" | "strike" | "fallback" | "warning";
  packId: string;
  etag: string;
  generationId: number;
  message: string;
  strikes: number;
  durationMs?: number;
  recoverable?: boolean;
  hostReason?: HostFallbackReason;
};

/**
 * Read-only conductor diagnostics (ticket 261222 (6550)): exactly these
 * primitive fields, freshly built per call, so the result is safe to
 * serialize into a frontend dump (6558) and mutating it cannot reach host
 * state. `inflight` is the legacy single-call slot; `paused`,
 * `pendingUpdatesCount`, `pendingAck` and `lastAckAgeMs` come from the
 * update controller (`null` age when unavailable). No pack/etag, script
 * text, reason or error strings are ever included.
 */
export type ConductorSnapshot = {
  generationId: number;
  strikes: number;
  paused: boolean;
  inflight: boolean;
  pendingUpdatesCount: number;
  pendingAck: boolean;
  lastAckAgeMs: number | null;
  startupBudgetMs: number;
};

export type SandboxHost = {
  load(spec: SandboxLoad): Promise<SandboxState>;
  onEvent(event: unknown, ctx: unknown): Promise<SandboxResult>;
  tick(dtMs: number, ctx: unknown): Promise<SandboxResult>;
  /** Diagnostic probe of the Worker's globals; null when no Worker answers. */
  probe(): Promise<WorkerProbe | null>;
  /** Clears the remembered fallback and starts a fresh generation of the current pack. */
  retry(): Promise<SandboxState>;
  dispose(): void;
  state(): SandboxState;
  /**
   * Read-only conductor snapshot (6550). Optional so preexisting structural
   * `SandboxHost` fakes (Studio tests, classic-bundle stand-ins) stay valid;
   * the real host always provides it. Callers must tolerate its absence.
   */
  conductorSnapshot?: () => ConductorSnapshot;
  onDiagnostic(listener: (diagnostic: SandboxDiagnostic) => void): () => void;
  /** Ticks every 250 ms while the document is visible; returns stop. */
  startTicker(getCtx: () => unknown, onIntent: (intent: CompanionIntent, result: SandboxResult) => void): () => void;
  /** Subscribe to validated MixerState and reversible { fallback: true } updates. */
  onMixerState(listener: (state: MixerUpdate) => void): () => void;
  /** Subscribe to epoch-matched clean ctx.swapLaptop() commit requests. */
  onSwapLaptop(listener: (epoch: number) => void): () => void;
  /** Runs the 20 Hz update loop when an update-contract script is active; returns stop. */
  startUpdateTicker(
    getCtx: () => unknown,
    onState?: (state: MixerUpdate) => void,
    getEpoch?: () => number | undefined,
  ): () => void;
  /** Pauses or resumes the 20 Hz update loop (OR'd with document visibility). */
  setPaused(paused: boolean): void;
  /** True when an update-contract script holds the stage (active and not in reversible fallback). */
  isUpdateActive(): boolean;
  /** The active script's contract ("update" | "legacy"), or null when none is active. */
  contract(): StateMachineContract | null;
  /** Enqueues a sanitized event for the next 20 Hz update batch (update contract only). */
  queueEvent(event: unknown): boolean;
  /** Deterministic single-step update (ack: true) for Studio smoke sequences; optional on fakes. `replay: true` raises only this batch's event bound to REPLAY_UPDATE_EVENTS_MAX (all injected events plus mark feedback); the real-time queue/ticker cap is unchanged. */
  stepUpdate?(dtMs: number, events: unknown[], ctx: unknown, pendingEpoch?: number, options?: { replay?: boolean }): Promise<SandboxUpdateStep>;
};

/** One owner per attachment target. Only a responsive, idle bridge may be
 * handed to a replacement host. The owner removes parked frames on detach
 * (and clears `frame` when it does); `lastGeneration` travels with the slot
 * so generations stay unique across host replacement. */
export type SandboxBridgeSlot = {
  frame?: FrameHandle;
  lastGeneration?: number;
};

export type SandboxHostOptions = {
  /** Live recovery preserves a distinct bridge and startup budget per target. */
  bridgeSlot?: SandboxBridgeSlot;
  startupBudgetMs?: number;
  onStartupTimeout?: () => void;
  onBooted?: () => void;
  /** A validated, within-budget update or heartbeat, including clean holds. */
  onCleanUpdate?: () => void;
  env?: SandboxEnv;
  src?: string;
  /**
   * Sink for validated ephemeral-memory commits from clean update results.
   * Inject only for the live primary conductor; absent means memory writes
   * are dropped (empty reads, no-op writes), as in Studio and fallback hosts.
   */
  commitMemory?: (change: MemoryCommit) => void;
};

/** The real browser environment: a hidden sandboxed iframe in document.body. */
export function browserEnv(doc: Document = document, win: Window = window): SandboxEnv {
  return {
    now: () => win.performance.now(),
    setTimer: (fn, ms) => win.setTimeout(fn, ms),
    clearTimer: handle => win.clearTimeout(handle as number),
    createFrame(src) {
      const frame = doc.createElement("iframe");
      frame.setAttribute("sandbox", "allow-scripts");
      frame.setAttribute("aria-hidden", "true");
      frame.hidden = true;
      frame.tabIndex = -1;
      frame.title = "companion state machine sandbox";
      frame.referrerPolicy = "no-referrer";
      frame.src = src;
      (doc.body ?? doc.documentElement).append(frame);
      const target = frame.contentWindow;
      return {
        window: target,
        // The sandboxed document has an opaque origin, which no targetOrigin
        // can name; the window is this host's own frame.
        post: message => target?.postMessage(message, "*"),
        remove: () => frame.remove(),
      };
    },
    listen(handler) {
      const fn = (event: MessageEvent) => handler(event.source, event.data);
      win.addEventListener("message", fn);
      return () => win.removeEventListener("message", fn);
    },
    hidden: () => doc.hidden === true,
    onVisibilityChange(handler) {
      doc.addEventListener("visibilitychange", handler);
      return () => doc.removeEventListener("visibilitychange", handler);
    },
  };
}

export function isRecord(value: unknown): value is { [key: string]: unknown } {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

export function none(fallback: boolean, warnings: string[] = []): SandboxResult {
  return { intent: null, durationMs: 0, warnings, fallback };
}
