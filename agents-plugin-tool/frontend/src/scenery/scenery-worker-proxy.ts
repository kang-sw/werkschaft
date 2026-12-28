// Main-thread SceneryHostHandle that renders through a DedicatedWorker on a
// transferred OffscreenCanvas (worker-protocol.ts). The main thread posts only
// lifecycle, configuration, resize, visibility and pointer commands and never
// requests an animation frame; synchronous getters read the worker's last
// snapshot. DOM mirrors (`__wsSceneryStats`, `__wsShaderPackFrameCost`,
// `data-scenery-seed` / `data-scenery-archetype`) stay on the canvas element.
//
// When the worker cannot render (`unsupported`, a worker `error`, or a failed
// init post after the transfer), the proxy terminates it, swaps the transferred
// canvas for a fresh clone and mounts the main-thread host with the live
// presentation, weather and pack state. The outer handle remains valid.
import { canvasFrameCost } from '../shader-pack/canvas-frame-cost.ts';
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
  let active = true, awaitingRestore = false;
  const reducedQuery = win.matchMedia?.('(prefers-reduced-motion: reduce)') ?? null;
  let reduced = options.reduced ?? reducedQuery?.matches ?? false;
  let hidden = !!doc.hidden;
  let dpr = win.devicePixelRatio || 1;
  const sent = { active, hidden, dpr, presentation: null as SceneryPresentation | null };
  let pointer: { nx: number | null; ny: number | null } | null = null;
  let pointerTicket: LayoutTicket | null = null, recenter = false;
  let stopResolution = () => {};
  let graceTimer: number | null = null;
  let packSerial = 0, lastPack: ShaderPackSource | null = options.shaderPack ?? null;
  let quarantineHeld = false, reloadSerial: number | null = null;
  // The fallback engine owns its retries and replacements. Only its notice survives removal.
  let innerQuarantineNotice = false;
  let quarantineReason: 'slow-frames' | 'context-loss' = 'slow-frames', workerReloadPending = false;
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
  function visible(value: SceneryPresentation) {
    return value.visible && !value.paused;
  }
  function engaged() {
    return active && !hidden && visible(presentation);
  }
  function leaseActive() { return mode === 'worker' && engaged(); }
  function apply(next: SceneryWorkerSnapshot) {
    snapshot = next;
    if (next.seed) writeAttributes({ seed: next.seed, archetype: next.archetype });
    const raf = next.looping ? 1 : 0;
    if (lease && raf !== leaseRaf) { leaseRaf = raf; lease.setResources({ raf }); }
  }
  function emitPack(event: ShaderPackEngineEvent) {
    for (const listener of [...packListeners]) listener(event);
  }

  function notifyRestoring() {
    awaitingRestore = false;
    const EventCtor = win.Event ?? Event;
    canvas.dispatchEvent(new EventCtor('webglcontextrestored'));
  }

  function receive(reply: SceneryWorkerReply) {
    if (mode !== 'worker' && !(mode === 'disposed' && reply?.type === 'disposed')) return;
    if (!reply || typeof reply !== 'object') return;
    switch (reply.type) {
      case 'snapshot': apply(reply.snapshot); return;
      case 'init-stage': options.onInitStage?.(reply.stage, reply.ms); return;
      case 'ready': apply(reply.snapshot); options.onReady?.(copyInitStats(reply.snapshot.initStats)); return;
      case 'context-lost': awaitingRestore = true; apply(reply.snapshot); options.onContextLost?.(); return;
      case 'context-restoring': notifyRestoring(); return;
      case 'context-restored':
        awaitingRestore = false;
        apply(reply.snapshot); options.onContextRestored?.(copyInitStats(reply.snapshot.initStats)); return;
      case 'failed': apply(reply.snapshot); options.onFallback?.(reply.reason); return;
      case 'pack-event':
        apply(reply.snapshot);
        if (reply.event.type === 'quarantine') {
          quarantineHeld = true;
          quarantineReason = reply.event.reason;
          workerReloadPending = false;
        } else if (reply.event.type === 'committed') {
          if (reply.snapshot.stats.pack) quarantineHeld = false;
          workerReloadPending = false;
        } else if (reply.event.type === 'error') {
          workerReloadPending = false;
        }
        emitPack(reply.event);
        return;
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
    stopResolution();
    cancelPointer();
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
    // Let the owner recompute engagement on the fresh canvas before the new
    // renderer installs its own restore listener. The owner may also dispose us.
    if (awaitingRestore) notifyRestoring();
    if (mode === 'main') mountInner();
  }

  function onInnerPack(event: ShaderPackEngineEvent) {
    if (event.type === 'quarantine') innerQuarantineNotice = true;
    // The pack host updates stats before forwarding a commit. A failed reload
    // or a commit still hidden by the engine's own quarantine cannot lift ours.
    if ((!quarantineHeld && !innerQuarantineNotice) || event.type !== 'committed' || !inner?.getStats().pack) {
      emitPack(event);
      return;
    }
    innerQuarantineNotice = false;
    quarantineHeld = false;
    const serial = packSerial;
    const replaced = reloadSerial !== null && reloadSerial !== serial &&
      (!lastPack || lastPack.id !== event.id || lastPack.layer !== event.layer || lastPack.rev !== event.rev);
    reloadSerial = null;
    emitPack(event);
    // A listener may have replaced the pack again or disposed this host.
    if (replaced && serial === packSerial && mode === 'main') void inner.setShaderPack(lastPack);
  }

  function mountInner() {
    const main: MainHostOptions = { ...options, reduced };
    if (userSeed !== undefined) main.initialUserSeed = userSeed;
    // The renderer loads a mount-time pack itself. Never start a superseded
    // or held revision, even briefly, while replaying the worker's state.
    if (quarantineHeld || packSerial) delete main.shaderPack;
    const handle = deps.mountMain(main);
    if (mode === 'disposed') { handle.dispose(); return; }
    inner = handle;
    innerUnsubscribe = handle.onShaderPackEvent(onInnerPack);
    if (!active) handle.setActive(false);
    if (weatherTouched) handle.applyWeatherState(override);
    if (presentationSet) handle.setPresentation({ ...presentation });
    syncPointer();
    const latest = pendingPacks.get(packSerial);
    pendingPacks.delete(packSerial);
    for (const resolve of pendingPacks.values()) resolve({ ok: false, superseded: true });
    pendingPacks.clear();
    const outcome = packSerial && !quarantineHeld ? handle.setShaderPack(lastPack) : null;
    latest?.(outcome);
    const pendingReload = workerReloadPending && quarantineHeld && lastPack
      ? { id: lastPack.id, layer: lastPack.layer, rev: lastPack.rev, reason: quarantineReason }
      : null;
    workerReloadPending = false;
    if (pendingReload) emitPack({ type: 'quarantine', ...pendingReload });
  }

  function acceptsPointer() {
    return engaged() && !reduced && !presentation.dragging && !doc.hidden;
  }
  function cancelPointer() {
    if (pointer && (pointer.nx === null || pointer.ny === null)) recenter = true;
    pointerTicket?.cancel();
    pointerTicket = null;
    pointer = null;
  }
  function syncPointer() {
    if (!acceptsPointer()) { cancelPointer(); return; }
    if (recenter && (mode === 'worker' || inner)) {
      recenter = false;
      handle.setPointer(null, null);
    }
  }
  function queuePointer() {
    if (pointerTicket) return;
    const ticket = layoutSchedulerFor(win)?.writePhase(() => {
      if (pointerTicket !== ticket) return;
      if (!acceptsPointer()) { cancelPointer(); return; }
      pointerTicket = null;
      const value = pointer; pointer = null;
      if (value) post({ type: 'pointer', ...value });
    }, { owner: OWNER, key: pointerKey });
    if (ticket?.queued) pointerTicket = ticket;
    else pointer = null;
  }

  function syncDpr() {
    const ratio = win.devicePixelRatio || 1;
    if (ratio === sent.dpr) return;
    const { width = 0, height = 0 } = presentation;
    if (post({ type: 'resize', width, height, dpr: ratio })) sent.dpr = ratio;
  }
  function syncPresentation() {
    if (!presentationSet) return;
    const previous = sent.presentation;
    // The renderer allows init before the first presentation. Even an initial
    // hidden state must reach it. Withhold later edits until the last gate opens.
    const initialSuspend = !previous && !visible(presentation);
    if (!initialSuspend && (!active || hidden)) return;
    if (previous && !previous.visible && !presentation.visible) return;
    // A DPR wake must precede a reduced-motion draw, but follow a pause so
    // an old live presentation cannot draw before the explicit still request.
    if (visible(presentation)) syncDpr();
    const changed = !previous || presentation.visible !== previous.visible || presentation.paused !== previous.paused ||
      presentation.width !== previous.width || presentation.height !== previous.height ||
      presentation.theme !== previous.theme || presentation.dragging !== previous.dragging;
    if (changed && post({ type: 'presentation', presentation })) sent.presentation = presentation;
    if (presentation.visible && presentation.paused && active && !hidden) syncDpr();
  }
  function syncState(reason: string) {
    if (mode === 'worker') {
      const previous = sent.presentation;
      const lifecycleChanged = active !== sent.active || hidden !== sent.hidden;
      syncPresentation();
      if (active !== sent.active && post({ type: 'active', active })) sent.active = active;
      if (hidden !== sent.hidden && post({ type: 'visibility', hidden })) sent.hidden = hidden;
      if (lifecycleChanged || previous !== sent.presentation) lease?.sync(reason);
    }
    syncPointer();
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
      hidden = next; syncState('visibility');
    };
    listen(doc, 'visibilitychange', onVisibility);
    listen(doc, 'ws-page-visibility', onVisibility);
    const stopReduced = watchMedia(reducedQuery, () => {
      const next = !!reducedQuery?.matches;
      if (next === reduced) return;
      reduced = next;
      if (mode === 'worker') post({ type: 'reduced-motion', reduced });
      syncPointer();
    });
    cleanup.push(stopReduced);
  }
  function watchResolution() {
    // Device-pixel-ratio changes: a resolution query that matches the current
    // ratio flips on the next change; re-arm it for the new ratio each time.
    const armResolution = () => {
      stopResolution();
      const query = win.matchMedia?.(`(resolution: ${dpr}dppx)`) ?? null;
      stopResolution = watchMedia(query, () => {
        dpr = win.devicePixelRatio || 1; armResolution(); syncPresentation();
      });
    };
    armResolution();
  }

  const handle: SceneryWorkerProxy = {
    workerMode: () => mode === 'worker',
    setShaderPack(source) {
      if (mode === 'disposed') return Promise.resolve(null);
      lastPack = source;
      const id = ++packSerial;
      // During restore the owner can select a new pack before mountMain.
      if (mode === 'main') return inner && !quarantineHeld ? inner.setShaderPack(source) : Promise.resolve(null);
      if (!source) workerReloadPending = false;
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
      if (mode === 'disposed') return;
      const noSource = !lastPack && (quarantineHeld || innerQuarantineNotice);
      if (noSource) {
        const cancelReload = reloadSerial !== null;
        quarantineHeld = false;
        innerQuarantineNotice = false;
        workerReloadPending = false;
        reloadSerial = null;
        // Cancel a superseded fallback compile before listeners can select a new pack.
        if (cancelReload) void inner?.setShaderPack(null);
      }
      if (mode === 'worker') {
        if (quarantineHeld) workerReloadPending = true;
        if (!post({ type: 'clear-quarantine' })) fallback();
      } else if (inner) {
        inner.clearQuarantine();
        if (quarantineHeld && lastPack) {
          reloadSerial = packSerial;
          void inner.setShaderPack(lastPack);
        }
      }
      if (noSource) emitPack({ type: 'reload-no-source' });
    },
    setPresentation(value) {
      if (mode === 'disposed') return;
      presentation = { ...presentation, ...value }; presentationSet = true;
      inner?.setPresentation(value);
      syncState('presentation');
    },
    repaintStill() {
      if (mode === 'disposed' || !active || hidden || doc.hidden || !presentation.visible || !presentation.paused) return;
      if (mode === 'main') { inner?.repaintStill(); return; }
      syncDpr();
      post({ type: 'repaint-still' });
    },
    setPointer(nx, ny) {
      if (mode === 'disposed') return;
      if (!acceptsPointer()) {
        if (nx === null || ny === null) recenter = true;
        return;
      }
      if (mode === 'main') { inner?.setPointer(nx, ny); return; }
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
      if (mode === 'disposed') return;
      active = value;
      inner?.setActive(value);
      syncState('active');
    },
    reseed() {
      if (mode === 'main' && inner) return inner.reseed();
      const next = nextReseedSeed(mirroredState());
      userSeed = next;
      if (override?.seed !== undefined) { override = { ...override, seed: next }; weatherTouched = true; }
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
      for (const fn of cleanup) fn();
      cleanup.length = 0;
      if (previous === 'worker') releaseWorkerSide();
      for (const resolve of pendingPacks.values()) resolve(null);
      pendingPacks.clear();
      packListeners.clear();
      workerReloadPending = false;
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

  // Both modes need visibility and motion changes to replay a dropped leave.
  wireDom();
  // A canvas is only given away once a worker exists to receive it.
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
  canvasFrameCost(canvas, ms => { post({ type: 'frame-cost', ms }); });
  watchResolution();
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
