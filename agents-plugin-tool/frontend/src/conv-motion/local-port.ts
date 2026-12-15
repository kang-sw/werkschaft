// Main-thread conversation-motion port: owns the DOM-free core and its runner
// on the window frame source and exposes the same post()/dispose() message
// API as the worker port. It is the only place that resolves the canvas 2D
// context (lazily, on the first canvas message), so the adapter never calls
// getContext and a worker host can take the canvas over instead.
import { createConvMotionCore, type ConvMotionCore, type ConvMotionSnapshot } from "./core.ts";
import type { ConvMotionContext2D, ConvMotionInbound, ConvMotionOutbound, ConvMotionPort, ConvMotionSurface } from "./protocol.ts";
import { createConvMotionRunner, type ConvMotionRunner, type ConvMotionRunnerState, type ConvMotionScheduler } from "./runner.ts";

/** The canvas a local port draws into (an HTMLCanvasElement in the dashboard). */
export interface ConvMotionLocalCanvas extends ConvMotionSurface {
  getContext(contextId: "2d"): ConvMotionContext2D | null;
}

/** Window-like frame source: requestAnimationFrame / cancelAnimationFrame. */
export interface ConvMotionFrameSource {
  requestAnimationFrame?: ((cb: (ts: number) => void) => number) | null;
  cancelAnimationFrame?: ((id: number) => void) | null;
}

export interface ConvMotionLocalHost {
  /** Explicit frame functions (tests inject them); otherwise win's are used. */
  frames?: ConvMotionFrameSource | null;
  win?: ConvMotionFrameSource | null;
  now?: (() => number) | null;
  setTimeout?: ((cb: () => void, ms: number) => unknown) | null;
  clearTimeout?: ((id: unknown) => void) | null;
  rng?: (() => number) | null;
  /** Runs at the start of each frame (the adapter measures dirty geometry here). */
  beforeFrame?: (() => void) | null;
}

export interface ConvMotionLocalSnapshot extends ConvMotionSnapshot {
  rafId: number;
  rafActive: boolean;
  loopActive: boolean;
  loopRate: ConvMotionRunnerState["rate"];
  frames: number;
  draws: number;
  contextResolved: boolean;
}

export interface ConvMotionLocalPort extends ConvMotionPort {
  /** Synchronous engine snapshot (local mode only; a worker port has none). */
  inspect(): ConvMotionLocalSnapshot;
}

export function createLocalConvMotionPort(
  canvas: ConvMotionLocalCanvas | null,
  host: ConvMotionLocalHost | null | undefined,
  onMessage: ((msg: ConvMotionOutbound) => void) | null | undefined,
): ConvMotionLocalPort {
  const h: ConvMotionLocalHost = host || {};
  const deliver = typeof onMessage === "function" ? onMessage : () => {};
  const timerSet = typeof h.setTimeout === "function" ? h.setTimeout : (cb: () => void, ms: number) => globalThis.setTimeout(cb, ms);
  const timerClear = typeof h.clearTimeout === "function" ? h.clearTimeout : (id: unknown) => globalThis.clearTimeout(id as ReturnType<typeof globalThis.setTimeout>);
  const now = typeof h.now === "function"
    ? h.now
    : typeof globalThis.performance?.now === "function"
      ? () => globalThis.performance.now()
      : () => Date.now();
  let ctx: ConvMotionContext2D | null = null;
  let disposed = false;

  // The main-thread motion frame source: explicit frame functions first,
  // then the window's (called as methods so `this` stays the window).
  function requestFrame(cb: (ts: number) => void): number {
    const frames = h.frames, win = h.win;
    if (frames && typeof frames.requestAnimationFrame === "function") return frames.requestAnimationFrame(cb);
    return win && typeof win.requestAnimationFrame === "function" ? win.requestAnimationFrame(cb) : 0;
  }
  function cancelFrame(id: number): void {
    const frames = h.frames, win = h.win;
    if (frames && typeof frames.cancelAnimationFrame === "function") frames.cancelAnimationFrame(id);
    else if (win && typeof win.cancelAnimationFrame === "function") win.cancelAnimationFrame(id);
  }
  function resolveContext(surface: ConvMotionSurface): ConvMotionContext2D | null {
    if (surface !== canvas || !canvas || typeof canvas.getContext !== "function") return null;
    if (!ctx) ctx = canvas.getContext("2d");
    return ctx;
  }

  const scheduler: ConvMotionScheduler = {
    requestFrame,
    cancelFrame,
    setTimeout: timerSet,
    clearTimeout: timerClear,
    now,
  };
  const core: ConvMotionCore = createConvMotionCore({ rng: h.rng, emit: deliver, contextFor: resolveContext });
  const runner: ConvMotionRunner = createConvMotionRunner({ scheduler, core, emit: deliver, beforeFrame: h.beforeFrame });

  function post(msg: ConvMotionInbound): void {
    if (disposed || !msg) return;
    switch (msg.type) {
      case "canvas":
        // The local port draws only into its own canvas.
        core.handle({ type: "canvas", canvas, width: msg.width, height: msg.height, dpr: msg.dpr });
        return;
      case "wake":
        runner.sync(!!msg.urgent);
        return;
      case "frame":
        runner.manual(msg.dt);
        return;
      case "clear":
        core.handle(msg);
        runner.stop();
        return;
      case "dispose":
        dispose();
        return;
      case "visibility":
      case "reducedMotion":
      case "enabled":
      case "stale":
      case "convo":
        core.handle(msg);
        // A closed gate runs zero further ticks.
        if (!core.canAnimate()) runner.stop();
        return;
      default:
        core.handle(msg);
    }
  }

  function dispose(): void {
    if (disposed) return;
    runner.stop();
    core.handle({ type: "dispose" });
    disposed = true;
    ctx = null;
  }

  function inspect(): ConvMotionLocalSnapshot {
    const rs = runner.state();
    return {
      ...core.snapshot(),
      rafId: rs.rafId,
      rafActive: rs.armed,
      loopActive: rs.active,
      loopRate: rs.rate,
      frames: rs.frames,
      draws: rs.draws,
      contextResolved: !!ctx,
    };
  }

  return { post, dispose, inspect };
}
