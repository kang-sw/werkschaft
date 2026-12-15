// Worker-backed conversation-motion port: the same post()/dispose()/inspect()
// API as local-port.ts, with the engine running in a blob: DedicatedWorker
// (worker-main.ts) that draws into the canvas transferred as an
// OffscreenCanvas. The main thread then runs no frame loop and resolves no
// canvas context for this engine.
//
// Lifecycle: one persistent worker per document, keyed on the worker host
// (normally window). Each mount (a new adapter with a new canvas) transfers
// its canvas to that same worker under a higher generation; the worker drops
// the previous engine, and replies are routed only to the port of the current
// generation. dispose() of a port tears down its engine and loop in the
// worker but keeps the worker alive for the next mount. The worker ends with
// the document; shutdownConvMotionWorker(host) terminates it explicitly
// (document teardown, tests).
//
// Fallback ladder, each step ending on the main-thread local port:
//   - no worker source, no OffscreenCanvas/Worker, or no transferable canvas;
//   - the blob: worker cannot start (CSP, missing APIs);
//   - the canvas cannot be transferred (it already has a context, or it was
//     transferred before: then a fresh element replaces it first, because a
//     transferred canvas can never return a main-thread context);
//   - the worker fails at runtime: the stranded canvas is replaced with a
//     fresh element, the in-flight strokes/flocks are released, and a local
//     port takes over with the latest state replayed (canvas size, gates,
//     theme, runner, geometry, size) so the visual continues.
// A host whose worker failed stays local for later mounts.
//
// The adapter learns about a replaced canvas element through
// host.onCanvasReplaced (and the port's canvas getter).
import {
  replaceWithFreshCanvas, startBlobWorker, supportsOffscreenTransfer, transferCanvas,
  type BlobWorkerHandle, type OffscreenWorkerHost,
} from "../lib/offscreen-worker.ts";
import { createLocalConvMotionPort, type ConvMotionLocalCanvas, type ConvMotionLocalHost, type ConvMotionLocalPort, type ConvMotionLocalSnapshot } from "./local-port.ts";
import type {
  ConvMotionInbound, ConvMotionInboundType, ConvMotionLoopRate, ConvMotionOutbound, ConvMotionPort,
  ConvMotionWorkerInbound, ConvMotionWorkerOutbound,
} from "./protocol.ts";

/** Worker name shown in DevTools. */
export const CONV_MOTION_WORKER_NAME = "conv-motion";

export type ConvMotionPortMode = "worker" | "local";

export interface ConvMotionPortHost extends ConvMotionLocalHost {
  /** Globals that start the worker; defaults to win (normally window). */
  workerHost?: OffscreenWorkerHost | null;
  /** Bundled worker-main.ts text (classic.ts supplies it); without it the port stays local. */
  workerSource?: string | null;
  /** The port swapped the canvas element for a fresh one (a transferred canvas was stranded). */
  onCanvasReplaced?: ((canvas: HTMLCanvasElement) => void) | null;
}

export interface ConvMotionHostPort extends ConvMotionPort {
  /** "worker" while the worker draws; "local" on the main thread (initially or after a fallback). */
  readonly mode: ConvMotionPortMode;
  /** The canvas element the engine draws into now (replaced after a fallback). */
  readonly canvas: HTMLCanvasElement | null;
  /**
   * Local mode: the engine snapshot. Worker mode: the last state the adapter
   * posted plus the reported loop and active impact count; transient particle
   * lists live in the worker and are not mirrored.
   */
  inspect(): ConvMotionLocalSnapshot;
}

interface Session {
  host: OffscreenWorkerHost;
  handle: BlobWorkerHandle;
  /** Generation of the most recent mount. */
  gen: number;
  /** The current generation's port: reply sink and runtime-failure hook. */
  receiver: ((msg: ConvMotionOutbound) => void) | null;
  onFail: (() => void) | null;
}

const sessions = new WeakMap<object, Session>();
/** Hosts whose worker could not start or failed: later mounts stay local. */
const brokenHosts = new WeakSet<object>();
/** Canvas elements handed to a worker; they can never return a main-thread context. */
const transferredCanvases = new WeakSet<object>();

/** State messages replayed, in this order, onto a local port after a worker failure. */
const REPLAY_ORDER: readonly ConvMotionInboundType[] = [
  "visibility", "reducedMotion", "enabled", "stale", "convo", "theme", "runner", "geometry", "size",
];

function workerHostOf(h: ConvMotionPortHost): OffscreenWorkerHost | null {
  if (h.workerHost !== undefined) return h.workerHost || null;
  return (h.win as unknown as OffscreenWorkerHost | null | undefined) || null;
}

function workerSourceOf(h: ConvMotionPortHost): string {
  return typeof h.workerSource === "string" ? h.workerSource : "";
}

function deliverer(onMessage: ((msg: ConvMotionOutbound) => void) | null | undefined): (msg: ConvMotionOutbound) => void {
  return typeof onMessage === "function" ? onMessage : () => {};
}

/** Puts a fresh element in place of a transferred canvas and tells the adapter. */
function freshCanvas(canvas: HTMLCanvasElement, h: ConvMotionPortHost): HTMLCanvasElement {
  const fresh = replaceWithFreshCanvas(canvas);
  if (typeof h.onCanvasReplaced === "function") h.onCanvasReplaced(fresh);
  return fresh;
}

function asLocalCanvas(canvas: HTMLCanvasElement | null): ConvMotionLocalCanvas | null {
  return canvas as unknown as ConvMotionLocalCanvas | null;
}

/** A local-mode port (main-thread engine) behind the host port interface. */
function createLocalModePort(canvas: HTMLCanvasElement | null, h: ConvMotionPortHost, deliver: (msg: ConvMotionOutbound) => void): ConvMotionHostPort {
  const surface = canvas && transferredCanvases.has(canvas) ? freshCanvas(canvas, h) : canvas;
  const local = createLocalConvMotionPort(asLocalCanvas(surface), h, deliver);
  return {
    mode: "local",
    canvas: surface,
    post: local.post,
    dispose: local.dispose,
    inspect: local.inspect,
  };
}

function endSession(session: Session, failed: boolean): void {
  const { host, handle } = session;
  if (sessions.get(host) !== session) return;
  sessions.delete(host);
  if (failed) brokenHosts.add(host);
  const failover = session.onFail;
  session.receiver = null;
  session.onFail = null;
  handle.worker.onmessage = null;
  handle.worker.onerror = null;
  try { handle.terminate(); } catch { /* The helper still revokes the URL. Allow local recovery. */ }
  if (failed) failover?.();
}

function sessionFor(host: OffscreenWorkerHost, source: string): Session | null {
  const existing = sessions.get(host);
  if (existing) return existing;
  const handle = startBlobWorker(host, source, CONV_MOTION_WORKER_NAME);
  if (!handle) {
    brokenHosts.add(host);
    return null;
  }
  const session: Session = { host, handle, gen: 0, receiver: null, onFail: null };
  handle.worker.onmessage = (event: MessageEvent<ConvMotionWorkerOutbound>) => {
    const data = event.data;
    if (!data || data.gen !== session.gen || !data.msg) return;
    session.receiver?.(data.msg);
  };
  handle.worker.onerror = event => {
    event.preventDefault();
    endSession(session, true);
  };
  sessions.set(host, session);
  return session;
}

function postToWorker(session: Session, data: ConvMotionWorkerInbound, transfer?: Transferable[]): void {
  const { handle } = session;
  if (handle.terminated) return;
  try {
    if (transfer) handle.worker.postMessage(data, transfer);
    else handle.worker.postMessage(data);
  } catch {
    // A failed transfer post already stranded the DOM canvas.
    endSession(session, true);
  }
}

/**
 * Terminates the document's conversation-motion worker (document teardown).
 * A port still mounted on it goes inert. Returns whether a worker was running.
 */
export function shutdownConvMotionWorker(host: OffscreenWorkerHost | null | undefined): boolean {
  const session = host && sessions.get(host);
  if (!session) return false;
  endSession(session, false);
  return true;
}

function canUseWorker(canvas: HTMLCanvasElement | null, h: ConvMotionPortHost): canvas is HTMLCanvasElement {
  const host = workerHostOf(h);
  return !!canvas && !!workerSourceOf(h) && !!host && !brokenHosts.has(host) &&
    supportsOffscreenTransfer(host) && typeof canvas.transferControlToOffscreen === "function";
}

/**
 * Chooses the engine host: the document's worker when the canvas can be
 * transferred to it, else the main-thread local port.
 */
export function createConvMotionPort(
  canvas: HTMLCanvasElement | null,
  host: ConvMotionPortHost | null | undefined,
  onMessage: ((msg: ConvMotionOutbound) => void) | null | undefined,
): ConvMotionHostPort {
  const h: ConvMotionPortHost = host || {};
  return canUseWorker(canvas, h) ? createWorkerConvMotionPort(canvas, h, onMessage) : createLocalModePort(canvas, h, deliverer(onMessage));
}

/**
 * Hands canvas to the document's persistent worker. Falls back to a local
 * port (see the ladder above) whenever the worker path is unavailable.
 */
export function createWorkerConvMotionPort(
  canvas: HTMLCanvasElement,
  host: ConvMotionPortHost | null | undefined,
  onMessage: ((msg: ConvMotionOutbound) => void) | null | undefined,
): ConvMotionHostPort {
  const h: ConvMotionPortHost = host || {};
  const deliver = deliverer(onMessage);
  const workerHost = workerHostOf(h);
  if (!workerHost || !canUseWorker(canvas, h)) return createLocalModePort(canvas, h, deliver);
  const started = sessionFor(workerHost, workerSourceOf(h));
  if (!started) return createLocalModePort(canvas, h, deliver);
  const session: Session = started;
  const offscreen = transferCanvas(canvas);
  if (!offscreen) {
    // The canvas may already have a context. Keep the host eligible for a later mount.
    if (session.gen === 0) endSession(session, false);
    return createLocalModePort(canvas, h, deliver);
  }
  transferredCanvases.add(canvas);

  let current: HTMLCanvasElement = canvas;
  let local: ConvMotionLocalPort | null = null;
  let disposed = false;
  const gen = ++session.gen;
  // Mirrors for inspect() and for the replay onto a local port.
  const latest = new Map<ConvMotionInboundType, ConvMotionInbound>();
  let lastCanvas = { width: 0, height: 0, dpr: 1 };
  let impacts = 0;
  const arrivals = new Set<number>();
  const flocks = new Set<number>();
  let loop: { active: boolean; rate: ConvMotionLoopRate } = { active: false, rate: "idle" };

  function last<T extends ConvMotionInboundType>(type: T): Extract<ConvMotionInbound, { type: T }> | undefined {
    return latest.get(type) as Extract<ConvMotionInbound, { type: T }> | undefined;
  }

  function receive(msg: ConvMotionOutbound): void {
    if (disposed || local) return;
    switch (msg.type) {
      case "impactCount": impacts = msg.count; break;
      case "loop": loop = { active: !!msg.active, rate: msg.rate }; break;
      case "entryRetired": arrivals.delete(msg.id); break;
      case "spawnFxDone": flocks.delete(msg.id); break;
    }
    deliver(msg);
  }

  function remember(msg: ConvMotionInbound): void {
    switch (msg.type) {
      case "canvas": lastCanvas = { width: msg.width, height: msg.height, dpr: msg.dpr }; return;
      case "arrival": arrivals.add(msg.id); return;
      case "spawnFx": flocks.add(msg.id); return;
      case "cancelSpawnFx": flocks.clear(); return;
      case "clear": arrivals.clear(); flocks.clear(); return;
      case "runner": latest.set("runner", { ...msg, popIn: null }); return;
      default:
        if (REPLAY_ORDER.includes(msg.type)) latest.set(msg.type, msg);
    }
  }

  // The worker died: release what it was drawing, put a fresh element in
  // place of the stranded canvas and continue on the main thread.
  function failover(): void {
    if (disposed || local) return;
    impacts = 0;
    current = freshCanvas(current, h);
    arrivals.forEach(id => deliver({ type: "entryRetired", id }));
    arrivals.clear();
    flocks.forEach(id => deliver({ type: "spawnFxDone", id }));
    flocks.clear();
    loop = { active: false, rate: "idle" };
    deliver({ type: "loop", active: false, rate: "idle" });
    const fallback = createLocalConvMotionPort(asLocalCanvas(current), h, deliver);
    local = fallback;
    fallback.post({ type: "canvas", canvas: null, width: lastCanvas.width, height: lastCanvas.height, dpr: lastCanvas.dpr });
    for (const type of REPLAY_ORDER) {
      const msg = latest.get(type);
      if (msg) fallback.post(msg);
    }
    fallback.post({ type: "wake", urgent: false });
  }

  function post(msg: ConvMotionInbound): void {
    if (disposed || !msg) return;
    if (msg.type === "dispose") { dispose(); return; }
    if (local) { local.post(msg); return; }
    if (session.handle.terminated) return;
    remember(msg);
    // The worker substitutes its transferred surface for the adapter's canvas.
    const out: ConvMotionInbound = msg.type === "canvas" ? { type: "canvas", canvas: null, width: msg.width, height: msg.height, dpr: msg.dpr } : msg;
    postToWorker(session, { gen, msg: out });
  }

  function dispose(): void {
    if (disposed) return;
    disposed = true;
    impacts = 0;
    if (local) { local.dispose(); return; }
    if (session.receiver === receive) {
      session.receiver = null;
      session.onFail = null;
    }
    // Tears down this generation's engine and loop; the worker stays alive.
    postToWorker(session, { gen, msg: { type: "dispose" } });
  }

  function inspect(): ConvMotionLocalSnapshot {
    if (local) return local.inspect();
    const runner = last("runner"), geometry = last("geometry"), size = last("size"), theme = last("theme");
    const visibility = last("visibility"), reduced = last("reducedMotion"), enabled = last("enabled"), stale = last("stale"), convo = last("convo");
    return {
      runnerMode: runner ? runner.mode : "idle",
      catId: runner ? runner.catId : "file",
      arrivals: [],
      impacts,
      popups: [],
      spawnFx: [],
      anchorX: geometry ? geometry.anchorX : 0,
      anchorY: geometry ? geometry.anchorY : 0,
      anchorVisible: geometry ? geometry.anchorVisible : false,
      W: size ? size.width : lastCanvas.width,
      H: size ? size.height : lastCanvas.height,
      theme: theme ? theme.theme : "dark",
      canAnimate: (!visibility || visibility.visible) && (!reduced || !reduced.reduced) && (!enabled || enabled.enabled) && (!stale || !stale.stale) && (!convo || convo.shown),
      hasSurface: true,
      rafId: 0,
      rafActive: loop.active,
      loopActive: loop.active,
      loopRate: loop.rate,
      frames: 0,
      draws: 0,
      contextResolved: false,
    };
  }

  session.receiver = receive;
  session.onFail = failover;
  postToWorker(session,
    { gen, msg: { type: "canvas", canvas: offscreen, width: 0, height: 0, dpr: 1 } },
    [offscreen],
  );

  return {
    get mode(): ConvMotionPortMode { return local ? "local" : "worker"; },
    get canvas(): HTMLCanvasElement | null { return current; },
    post,
    dispose,
    inspect,
  };
}
