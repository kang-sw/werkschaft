// DedicatedWorker entry of the conversation-motion engine.
//
// build.mjs bundles this file (with core.ts and runner.ts) into a classic
// IIFE string through the `worker-source:` seam; classic.ts hands that text to
// worker-port.ts, which starts it as a blob: Worker (one per document) and
// transfers each mounted canvas to it as an OffscreenCanvas.
//
// The worker owns the core, its runner and the 2D context of the transferred
// canvas, and runs the frame loop on its own frame source:
// requestAnimationFrame when the DedicatedWorkerGlobalScope has it, else a
// timer at the same display cadence. The main thread therefore schedules no
// frame for this engine while it animates.
//
// Every message arrives in a generation envelope ({ gen, msg }); the worker
// replies with the same envelope so the main thread can route replies to the
// adapter that is mounted now. A canvas message that carries a new surface
// starts a fresh engine for its generation and drops the previous one
// (context, particles, loop), as a remounted local port would. A dispose
// message tears the engine and its loop down; the worker itself stays alive
// for the next mount.
//
// installConvMotionWorker takes the scope as a parameter, so node:test drives
// it with a fake scope; the guarded call at the bottom installs it on the real
// worker global only.
import { createConvMotionCore, type ConvMotionCore, type ConvMotionSnapshot } from "./core.ts";
import type { ConvMotionContext2D, ConvMotionInbound, ConvMotionSurface, ConvMotionWorkerInbound, ConvMotionWorkerOutbound } from "./protocol.ts";
import { createConvMotionRunner, type ConvMotionRunner, type ConvMotionRunnerState } from "./runner.ts";

/** Fallback frame cadence when the worker scope has no requestAnimationFrame. */
export const WORKER_FALLBACK_FRAME_MS = 1000 / 60;

/** The transferred canvas (an OffscreenCanvas inside a real worker). */
export interface ConvMotionWorkerCanvas extends ConvMotionSurface {
  getContext(contextId: "2d"): ConvMotionContext2D | null;
}

/** The slice of DedicatedWorkerGlobalScope the engine host uses. */
export interface ConvMotionWorkerScope {
  postMessage(message: ConvMotionWorkerOutbound): void;
  addEventListener(type: "message", listener: (event: { data: unknown }) => void): void;
  requestAnimationFrame?: ((cb: (ts: number) => void) => number) | null;
  cancelAnimationFrame?: ((id: number) => void) | null;
  setTimeout(cb: () => void, ms: number): unknown;
  clearTimeout(id: unknown): void;
  performance?: { now(): number } | null;
}

export interface ConvMotionWorkerState {
  /** Generation of the most recent canvas (the mounted adapter). */
  gen: number;
  /** An engine exists for gen (a canvas arrived and no dispose followed). */
  mounted: boolean;
  contextResolved: boolean;
  /** True when the frame source is the scope's requestAnimationFrame. */
  nativeFrames: boolean;
  runner: ConvMotionRunnerState | null;
  snapshot: ConvMotionSnapshot | null;
}

export interface ConvMotionWorkerHost {
  /** Applies one envelope, exactly as the message listener does. */
  handle(data: unknown): void;
  state(): ConvMotionWorkerState;
}

interface Mount {
  gen: number;
  canvas: ConvMotionWorkerCanvas;
  core: ConvMotionCore;
  runner: ConvMotionRunner;
  contextResolved(): boolean;
  dropContext(): void;
}

function isEnvelope(data: unknown): data is ConvMotionWorkerInbound {
  if (!data || typeof data !== "object") return false;
  const d = data as { gen?: unknown; msg?: unknown };
  return typeof d.gen === "number" && !!d.msg && typeof d.msg === "object" && typeof (d.msg as { type?: unknown }).type === "string";
}

export function installConvMotionWorker(scope: ConvMotionWorkerScope): ConvMotionWorkerHost {
  const nativeFrames = typeof scope.requestAnimationFrame === "function";
  // Fallback frame timers by synthetic id (only used without native frames).
  const fallbackFrames = new Map<number, unknown>();
  let nextFallbackId = 1;
  let gen = 0;
  let mount: Mount | null = null;

  function now(): number {
    const perf = scope.performance;
    return perf && typeof perf.now === "function" ? perf.now() : Date.now();
  }

  // The off-main-thread motion frame source.
  function requestFrame(cb: (ts: number) => void): number {
    const raf = scope.requestAnimationFrame;
    if (typeof raf === "function") return raf.call(scope, cb);
    const id = nextFallbackId++;
    fallbackFrames.set(id, scope.setTimeout(() => {
      fallbackFrames.delete(id);
      cb(now());
    }, WORKER_FALLBACK_FRAME_MS));
    return id;
  }
  function cancelFrame(id: number): void {
    if (!nativeFrames) {
      const timer = fallbackFrames.get(id);
      if (timer !== undefined) {
        fallbackFrames.delete(id);
        scope.clearTimeout(timer);
      }
      return;
    }
    const caf = scope.cancelAnimationFrame;
    if (typeof caf === "function") caf.call(scope, id);
  }

  function teardown(): void {
    const m = mount;
    if (!m) return;
    mount = null;
    m.runner.stop();
    m.core.handle({ type: "dispose" });
    m.dropContext();
  }

  function start(g: number, canvas: ConvMotionWorkerCanvas): Mount {
    let ctx: ConvMotionContext2D | null = null;
    const emit = (msg: ConvMotionWorkerOutbound["msg"]): void => { scope.postMessage({ gen: g, msg }); };
    // Only this mount's own transferred canvas is ever asked for a context.
    const contextFor = (surface: ConvMotionSurface): ConvMotionContext2D | null => {
      if (surface !== canvas) return null;
      if (!ctx) ctx = canvas.getContext("2d");
      if (!ctx) throw new Error("Conversation motion worker could not acquire a 2D context");
      return ctx;
    };
    const core = createConvMotionCore({ emit, contextFor, onImpactCount: count => emit({ type: "impactCount", count }) });
    const runner = createConvMotionRunner({
      scheduler: {
        requestFrame,
        cancelFrame,
        setTimeout: (cb, ms) => scope.setTimeout(cb, ms),
        clearTimeout: id => scope.clearTimeout(id),
        now,
      },
      core,
      emit,
    });
    return { gen: g, canvas, core, runner, contextResolved: () => !!ctx, dropContext: () => { ctx = null; } };
  }

  function handle(data: unknown): void {
    if (!isEnvelope(data)) return;
    const g = data.gen;
    const msg: ConvMotionInbound = data.msg;
    if (g < gen) return; // an older mount's late message
    if (msg.type === "canvas" && msg.canvas) {
      // A new surface (a remount): drop the previous engine and its context.
      teardown();
      gen = g;
      // Publish only after context acquisition. An exception reaches worker.onerror
      // and queued wake messages cannot run a loop on a failed mount.
      const next = start(g, msg.canvas as ConvMotionWorkerCanvas);
      next.core.handle({ type: "canvas", canvas: next.canvas, width: msg.width, height: msg.height, dpr: msg.dpr });
      mount = next;
      return;
    }
    const m = mount;
    if (!m || g !== m.gen) return;
    switch (msg.type) {
      case "canvas":
        // The adapter's own canvas message: re-attach the transferred surface.
        m.core.handle({ type: "canvas", canvas: m.canvas, width: msg.width, height: msg.height, dpr: msg.dpr });
        return;
      case "wake":
        m.runner.sync(!!msg.urgent);
        return;
      case "frame":
        m.runner.manual(msg.dt);
        return;
      case "clear":
        m.core.handle(msg);
        m.runner.stop();
        return;
      case "dispose":
        teardown();
        return;
      case "visibility":
      case "reducedMotion":
      case "enabled":
      case "stale":
      case "convo":
        m.core.handle(msg);
        // A closed gate runs zero further ticks.
        if (!m.core.canAnimate()) m.runner.stop();
        return;
      default:
        m.core.handle(msg);
    }
  }

  scope.addEventListener("message", event => handle(event.data));

  return {
    handle,
    state(): ConvMotionWorkerState {
      const m = mount;
      return {
        gen,
        mounted: !!m,
        contextResolved: !!m && m.contextResolved(),
        nativeFrames,
        runner: m ? m.runner.state() : null,
        snapshot: m ? m.core.snapshot() : null,
      };
    },
  };
}

// Installs on the real DedicatedWorkerGlobalScope only (classic workers have
// importScripts and no document); importing this module elsewhere is inert.
const workerGlobal = globalThis as unknown as { importScripts?: unknown; document?: unknown; postMessage?: unknown };
if (typeof workerGlobal.importScripts === "function" && typeof workerGlobal.document === "undefined" && typeof workerGlobal.postMessage === "function") {
  installConvMotionWorker(globalThis as unknown as ConvMotionWorkerScope);
}
