// Main-thread SceneryHostHandle that renders through a DedicatedWorker on a
// transferred OffscreenCanvas (worker-protocol.ts). The main thread posts only
// lifecycle, configuration, resize, visibility and pointer commands and never
// requests an animation frame; synchronous getters read the worker's last
// snapshot. DOM mirrors (`__wsSceneryStats`, `__wsShaderPackFrameCost`,
// `data-scenery-seed` / `data-scenery-archetype`) stay on the canvas element.
//
// When the worker cannot render (`unsupported`, a worker `error`, or a failed
// init post after the transfer), the proxy terminates it, swaps the transferred
// canvas for a fresh clone and mounts the main-thread host with the original
// options, then delegates every method to that inner handle while keeping this
// outer handle object.
import { activityLeaseFor } from '../lib/activity-lease.ts';
import type { ActivityLeaseHandle } from '../lib/activity-lease.ts';
import { layoutSchedulerFor } from '../lib/layout-scheduler.ts';
import type { LayoutTicket } from '../lib/layout-scheduler.ts';
import { startBlobWorker, transferCanvas } from '../lib/offscreen-worker.ts';
import type { BlobWorkerHandle } from '../lib/offscreen-worker.ts';
import { nextReseedSeed, sceneryAttributes, sceneryState } from './scenery-renderer.ts';
import type { HostOptions, MainHostOptions } from './scenery-host.ts';
import type { SceneryWorkerCommand, SceneryWorkerReply, SceneryWorkerSnapshot } from './worker-protocol.ts';
import type { ShaderPackSource } from '../shader-pack/contract-types.ts';
import type { ShaderPackEngineEvent, ShaderPackLoadOutcome } from '../shader-pack/engine-types.ts';
import type { SceneryHostHandle, SceneryHostStats, SceneryInitStats, SceneryPresentation, WeatherStatePayload } from './types.ts';

/** Grace period for the worker's `disposed` acknowledgement before a hard terminate. */
export const SCENERY_WORKER_DISPOSE_GRACE_MS = 1000;
const OWNER = 'scenery-worker';

export interface SceneryWorkerProxyDeps {
  /** Worker script text (bundled worker-source string). */
  source: string;
  /** Main-thread scenery-host mount used for fallback. */
  mountMain(options: MainHostOptions): SceneryHostHandle;
  /** Broadcast weather override new mounts start from. */
  retainedWeather(): WeatherStatePayload | null;
  /** Called once when the outer handle is disposed. */
  onDispose?(proxy: SceneryWorkerProxy): void;
}

export interface SceneryWorkerProxy extends SceneryHostHandle {
  /** True while the worker renders: false after a main-thread fallback or dispose. */
  workerMode(): boolean;
}

type ProxyWindow = Window & typeof globalThis;
type Mode = 'worker' | 'main' | 'disposed';
let proxySerial = 0;

export function mountSceneryWorkerProxy(options: HostOptions, deps: SceneryWorkerProxyDeps): SceneryWorkerProxy {
  const host = options.host, doc = host.ownerDocument, win = doc.defaultView as ProxyWindow;
  const pointerKey = `pointer-${++proxySerial}`;
  const created = !host.querySelector('canvas');
  let canvas = (host.querySelector('canvas') ?? doc.createElement('canvas')) as HTMLCanvasElement;
  if (created) { canvas.className = 'gl-scenery-canvas'; canvas.setAttribute('aria-hidden', 'true'); host.appendChild(canvas); }

  let mode: Mode = 'worker';
  let inner: SceneryHostHandle | null = null;
  let innerUnsubscribe: (() => void) | null = null;
  let worker: BlobWorkerHandle | null = null;
  let snapshot: SceneryWorkerSnapshot | null = null;
  let override = deps.retainedWeather(), weatherTouched = false, userSeed: number | undefined;
  let presentation: SceneryPresentation = { visible: false }, presentationSet = false;
  let active = true;
  const reducedQuery = win.matchMedia?.('(prefers-reduced-motion: reduce)') ?? null;
  let reduced = options.reduced ?? reducedQuery?.matches ?? false;
  let hidden = !!doc.hidden;
  let dpr = win.devicePixelRatio || 1;
  let sent = { width: 0, height: 0, dpr };
  let pointer: { nx: number | null; ny: number | null } | null = null;
  let pointerTicket: LayoutTicket | null = null, pointerQueued = false;
  let graceTimer: number | null = null;
  let packSerial = 0, lastPack: { source: ShaderPackSource | null } | null = null;
  const pendingPacks = new Map<number, (outcome: ShaderPackLoadOutcome | null | Promise<ShaderPackLoadOutcome | null>) => void>();
  const packListeners = new Set<(event: ShaderPackEngineEvent) => void>();
  const cleanup: (() => void)[] = [];
  let lease: ActivityLeaseHandle | null = null, leaseRaf = -1;

  function post(command: SceneryWorkerCommand, transfer?: Transferable[]): boolean {
    if (mode !== 'worker' || !worker) return false;
    try {
      if (transfer) worker.worker.postMessage(command, transfer);
      else worker.worker.postMessage(command);
      return true;
    } catch {
      return false;
    }
  }
  const targets = (): Element[] => [host, canvas];
  function writeAttributes(values: { seed: string; archetype: string }) {
    for (const target of targets()) {
      if (target.getAttribute('data-scenery-seed') !== values.seed) target.setAttribute('data-scenery-seed', values.seed);
      if (target.getAttribute('data-scenery-archetype') !== values.archetype) target.setAttribute('data-scenery-archetype', values.archetype);
    }
  }
  const elapsed = () => snapshot?.elapsed ?? 0;
  const mirroredState = () => sceneryState(new Date(), elapsed(), override, userSeed);
  function leaseActive() {
    return mode === 'worker' && active && !hidden && presentation.visible && !presentation.paused;
  }
  function syncLease(reason: string) { lease?.sync(reason); }
  function apply(next: SceneryWorkerSnapshot) {
    snapshot = next;
    if (next.seed) writeAttributes({ seed: next.seed, archetype: next.archetype });
    const raf = next.looping ? 1 : 0;
    if (lease && raf !== leaseRaf) { leaseRaf = raf; lease.setResources({ raf }); }
  }
  function emitPack(event: ShaderPackEngineEvent) {
    for (const listener of [...packListeners]) listener(event);
  }

  function receive(reply: SceneryWorkerReply) {
    if (mode !== 'worker' && !(mode === 'disposed' && reply?.type === 'disposed')) return;
    if (!reply || typeof reply !== 'object') return;
    switch (reply.type) {
      case 'snapshot': apply(reply.snapshot); return;
      case 'init-stage': options.onInitStage?.(reply.stage, reply.ms); return;
      case 'ready': apply(reply.snapshot); options.onReady?.(copyInitStats(reply.snapshot.initStats)); return;
      case 'context-lost': apply(reply.snapshot); options.onContextLost?.(); return;
      case 'context-restoring': {
        // The owner listens for the canvas event; OffscreenCanvas events stay in the worker.
        const EventCtor = win.Event ?? Event;
        canvas.dispatchEvent(new EventCtor('webglcontextrestored'));
        return;
      }
      case 'context-restored': apply(reply.snapshot); options.onContextRestored?.(copyInitStats(reply.snapshot.initStats)); return;
      case 'failed': apply(reply.snapshot); options.onFallback?.(reply.reason); return;
      case 'pack-event': apply(reply.snapshot); emitPack(reply.event); return;
      case 'pack-result': {
        apply(reply.snapshot);
        const resolve = pendingPacks.get(reply.id);
        pendingPacks.delete(reply.id);
        resolve?.(reply.outcome);
        return;
      }
      case 'unsupported': fallback(); return;
      case 'disposed': stopWorker(); return;
      default: return;
    }
  }

  function stopWorker() {
    if (graceTimer !== null) win.clearTimeout(graceTimer);
    graceTimer = null;
    worker?.terminate();
  }
  function releaseWorkerSide() {
    for (const fn of cleanup) fn();
    cleanup.length = 0;
    pointerTicket?.cancel(); pointerTicket = null; pointerQueued = false; pointer = null;
    lease?.dispose('scenery worker released'); lease = null;
  }

  /** Switches to the main-thread renderer on a fresh canvas. */
  function fallback() {
    if (mode !== 'worker') return;
    mode = 'main';
    releaseWorkerSide();
    stopWorker();
    const fresh = canvas.cloneNode(false) as HTMLCanvasElement;
    if (canvas.parentNode) canvas.parentNode.replaceChild(fresh, canvas);
    else host.appendChild(fresh);
    canvas = fresh;
    mountInner();
  }
  function mountInner() {
    const handle = deps.mountMain(options);
    if (mode === 'disposed') { handle.dispose(); return; }
    inner = handle;
    innerUnsubscribe = handle.onShaderPackEvent(emitPack);
    if (presentationSet) handle.setPresentation({ ...presentation });
    if (!active) handle.setActive(false);
    if (weatherTouched) handle.applyWeatherState(override);
    const pending = [...pendingPacks.values()];
    pendingPacks.clear();
    if (lastPack) {
      const outcome = handle.setShaderPack(lastPack.source);
      const latest = pending.pop();
      for (const resolve of pending) resolve({ ok: false, superseded: true });
      latest?.(outcome);
    } else {
      for (const resolve of pending) resolve(null);
    }
  }

  function flushPointer() {
    pointerTicket = null; pointerQueued = false;
    const value = pointer; pointer = null;
    if (value) post({ type: 'pointer', nx: value.nx, ny: value.ny });
  }
  function queuePointer() {
    if (pointerQueued) return;
    pointerQueued = true;
    const ticket = layoutSchedulerFor(win)?.writePhase(flushPointer, { owner: OWNER, key: pointerKey }) ?? null;
    if (ticket?.queued) { pointerTicket = ticket; return; }
    const microtask = typeof win.queueMicrotask === 'function' ? win.queueMicrotask.bind(win) : queueMicrotask;
    microtask(() => { if (mode === 'worker' && pointerQueued && !pointerTicket) flushPointer(); });
  }

  function sendResize() {
    const next = { width: presentation.width ?? 0, height: presentation.height ?? 0, dpr };
    if (next.width === sent.width && next.height === sent.height && next.dpr === sent.dpr) return;
    sent = next;
    post({ type: 'resize', ...next });
  }

  function listen(target: EventTarget, name: string, fn: EventListener) {
    target.addEventListener(name, fn);
    cleanup.push(() => target.removeEventListener(name, fn));
  }
  function watchMedia(query: MediaQueryList | null, fn: () => void): () => void {
    if (!query || typeof query.addEventListener !== 'function') return () => {};
    query.addEventListener('change', fn);
    return () => query.removeEventListener('change', fn);
  }
  function wireDom() {
    const onVisibility = () => {
      const next = !!doc.hidden;
      if (next === hidden) return;
      hidden = next; post({ type: 'visibility', hidden }); syncLease('visibility');
    };
    listen(doc, 'visibilitychange', onVisibility);
    listen(doc, 'ws-page-visibility', onVisibility);
    const stopReduced = watchMedia(reducedQuery, () => {
      reduced = !!reducedQuery?.matches; post({ type: 'reduced-motion', reduced });
    });
    cleanup.push(stopReduced);
    // Device-pixel-ratio changes: a resolution query that matches the current
    // ratio flips on the next change; re-arm it for the new ratio each time.
    let stopResolution = () => {};
    const armResolution = () => {
      stopResolution();
      const query = win.matchMedia?.(`(resolution: ${dpr}dppx)`) ?? null;
      stopResolution = watchMedia(query, () => {
        dpr = win.devicePixelRatio || 1; armResolution(); sendResize();
      });
    };
    armResolution();
    cleanup.push(() => stopResolution());
  }

  const handle: SceneryWorkerProxy = {
    workerMode: () => mode === 'worker',
    setShaderPack(source) {
      if (mode === 'main' && inner) { lastPack = { source }; return inner.setShaderPack(source); }
      if (mode !== 'worker') return Promise.resolve(null);
      lastPack = { source };
      const id = ++packSerial;
      const result = new Promise<ShaderPackLoadOutcome | null>(resolve => pendingPacks.set(id, resolve));
      // A source the structured clone cannot carry renders on the main thread instead.
      if (!post({ type: 'shader-pack', id, source })) fallback();
      return result;
    },
    onShaderPackEvent(listener) {
      packListeners.add(listener);
      return () => { packListeners.delete(listener); };
    },
    clearQuarantine() {
      if (mode === 'main') inner?.clearQuarantine();
      else post({ type: 'clear-quarantine' });
    },
    setPresentation(value) {
      if (mode === 'disposed') return;
      presentation = { ...presentation, ...value }; presentationSet = true;
      if (mode === 'main') { inner?.setPresentation(value); return; }
      sendResize();
      post({ type: 'presentation', presentation: { ...value } });
      syncLease('presentation');
    },
    setPointer(nx, ny) {
      if (mode === 'main') { inner?.setPointer(nx, ny); return; }
      if (mode !== 'worker') return;
      pointer = { nx, ny };
      queuePointer();
    },
    getInitStats() {
      if (mode === 'main' && inner) return inner.getInitStats();
      return snapshot ? copyInitStats(snapshot.initStats) : emptyInitStats();
    },
    getStats() {
      if (mode === 'main' && inner) return inner.getStats();
      if (snapshot) return { ...snapshot.stats };
      const state = mirroredState();
      return { frames: 0, fpsMode: 0, idle: false, seed: state.seed, archetype: sceneryAttributes(state).archetype,
        width: presentation.width ?? 0, height: presentation.height ?? 0, pack: null } satisfies SceneryHostStats;
    },
    isReady() {
      if (mode === 'main') return inner?.isReady() ?? false;
      return mode === 'worker' && !!snapshot?.ready;
    },
    isContextLost() {
      if (mode === 'main') return inner?.isContextLost() ?? false;
      return !!snapshot?.contextLost;
    },
    setActive(value) {
      active = value;
      if (mode === 'main') { inner?.setActive(value); return; }
      post({ type: 'active', active: value });
      syncLease('active');
    },
    reseed() {
      if (mode === 'main' && inner) return inner.reseed();
      const next = nextReseedSeed(mirroredState());
      userSeed = next;
      if (override?.seed !== undefined) override = { ...override, seed: next };
      if (mode === 'worker') {
        writeAttributes(sceneryAttributes(mirroredState()));
        post({ type: 'reseed', seed: next });
      }
      return next;
    },
    applyWeatherState(payload) {
      if (mode === 'disposed') return;
      override = payload === null ? null : { ...payload }; weatherTouched = true;
      if (mode === 'main') { inner?.applyWeatherState(payload); return; }
      writeAttributes(sceneryAttributes(mirroredState()));
      post({ type: 'weather', payload: override });
    },
    dispose() {
      if (mode === 'disposed') return;
      const previous = mode;
      mode = 'disposed';
      releaseWorkerSide();
      for (const resolve of pendingPacks.values()) resolve(null);
      pendingPacks.clear();
      packListeners.clear();
      if (previous === 'worker' && worker) {
        const current = worker;
        try { current.worker.postMessage({ type: 'dispose' } satisfies SceneryWorkerCommand); } catch { /* terminate below */ }
        graceTimer = win.setTimeout(() => { graceTimer = null; current.terminate(); }, SCENERY_WORKER_DISPOSE_GRACE_MS);
      }
      innerUnsubscribe?.(); innerUnsubscribe = null;
      inner?.dispose(); inner = null;
      if (created) canvas.remove();
      deps.onDispose?.(handle);
    },
  };

  // Worker first, then the transfer: a canvas is only given away once a
  // worker exists to receive it.
  worker = startBlobWorker(win, deps.source, 'scenery');
  const offscreen = worker ? transferCanvas(canvas) : null;
  if (!worker || !offscreen) {
    // Nothing was transferred: the main-thread host takes the untouched canvas.
    worker?.terminate(); worker = null;
    mode = 'main';
    if (created) canvas.remove();
    mountInner();
    return handle;
  }
  const current = worker;
  current.worker.addEventListener('message', event => receive((event as MessageEvent<SceneryWorkerReply>).data));
  current.worker.addEventListener('error', event => {
    event.preventDefault?.();
    if (worker === current) fallback();
  });
  Object.defineProperty(canvas, '__wsSceneryStats', { configurable: true, get: () => handle.getStats() });
  Object.defineProperty(canvas, '__wsShaderPackFrameCost', {
    configurable: true,
    value: (milliseconds: number) => { post({ type: 'frame-cost', ms: Number.isFinite(milliseconds) ? Math.max(0, milliseconds) : 0 }); },
  });
  wireDom();
  lease = activityLeaseFor(win)?.register({
    owner: OWNER, surface: 'scenery:worker',
    releaseCondition: 'scenery hidden | paused | inactive | disposed',
    isActive: leaseActive,
  }) ?? null;
  if (lease) { leaseRaf = 0; lease.setResources({ raf: 0 }); }
  writeAttributes(sceneryAttributes(mirroredState()));
  const init: SceneryWorkerCommand = {
    type: 'init', canvas: offscreen, width: 0, height: 0, dpr, hidden, active,
    weather: override === null ? null : { ...override },
    options: { groundId: options.groundId, idleAfterMs: options.idleAfterMs, asyncInit: options.asyncInit,
      shaderPack: options.shaderPack ?? null, reduced },
  };
  if (!post(init, [offscreen])) fallback();
  return handle;
}

function copyInitStats(stats: SceneryInitStats): SceneryInitStats {
  return { ...stats, stages: stats.stages.map(stage => ({ ...stage })) };
}
function emptyInitStats(): SceneryInitStats {
  return { ready: false, failed: false, contextLost: false, parallelCompile: false, taskCount: 0, maxTaskMs: 0, totalInitMs: 0, stages: [] };
}
