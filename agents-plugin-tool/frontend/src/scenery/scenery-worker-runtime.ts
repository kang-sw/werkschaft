// Worker-side scenery runtime: mounts the DOM-free renderer core on the
// OffscreenCanvas the main-thread proxy transferred and answers the
// worker-protocol commands. scenery-worker-main.ts binds it to the real
// DedicatedWorkerGlobalScope; tests drive it with a fake scope and fake GL.
//
// Snapshots go out on init, on every state transition (ready, context
// lost/restored, failure, pack event/result, loop start/stop, attribute change)
// and on static draws. Looping frame stats are throttled to the protocol interval.
import { normalizeFrameCost } from '../shader-pack/canvas-frame-cost.ts';
import { mountSceneryRenderer, SCENERY_GL_FLAGS } from './scenery-renderer.ts';
import type { SceneryRendererHandle, SceneryRendererOptions, SceneryRenderSurface } from './scenery-renderer.ts';
import type { GroundRegistry } from './ground-registry.ts';
import { SCENERY_WORKER_STATS_INTERVAL_MS } from './worker-protocol.ts';
import type { SceneryWorkerCommand, SceneryWorkerReply, SceneryWorkerSnapshot } from './worker-protocol.ts';

/** Animation-frame pair of the worker global; null when the worker has none. */
export interface SceneryWorkerFrames {
  request(callback: FrameRequestCallback): number;
  cancel(id: number): void;
}

/** What the runtime needs from its worker global. */
export interface SceneryWorkerScope {
  post(reply: SceneryWorkerReply): void;
  close(): void;
  frames: SceneryWorkerFrames | null;
  setTimeout(callback: () => void, delay: number): number;
  clearTimeout(id: number): void;
  /** Monotonic milliseconds for snapshot throttling. */
  now(): number;
}

/** Canvas the runtime renders to (OffscreenCanvas in production). */
export interface SceneryWorkerCanvas {
  width: number;
  height: number;
  getContext(type: 'webgl2', attributes: WebGLContextAttributes): unknown;
  addEventListener(type: string, fn: (event: Event) => void): void;
  removeEventListener(type: string, fn: (event: Event) => void): void;
}

/** Test seams; production passes none. */
export interface SceneryWorkerRuntimeDeps {
  registry?: GroundRegistry;
  now?: () => Date;
}

export interface SceneryWorkerRuntime {
  receive(command: SceneryWorkerCommand): void;
}

export function createSceneryWorkerRuntime(scope: SceneryWorkerScope, deps: SceneryWorkerRuntimeDeps = {}): SceneryWorkerRuntime {
  let renderer: SceneryRendererHandle | null = null;
  let started = false, closed = false;
  let dpr = 1, hidden = false, frameCostMs = 0;
  let looping = false, seed = '', archetype = '', lastSnapshotAt = Number.NEGATIVE_INFINITY;
  let canvas: SceneryWorkerCanvas | null = null;
  let onRestoring: ((event: Event) => void) | null = null;

  function snapshot(): SceneryWorkerSnapshot {
    const r = renderer!;
    lastSnapshotAt = scope.now();
    return { stats: r.getStats(), initStats: r.getInitStats(), ready: r.isReady(), contextLost: r.isContextLost(),
      elapsed: r.elapsedSeconds(), looping, seed, archetype };
  }
  function postSnapshot() {
    if (renderer && !closed) scope.post({ type: 'snapshot', snapshot: snapshot() });
  }

  function init(command: Extract<SceneryWorkerCommand, { type: 'init' }>) {
    if (started) return;
    started = true;
    dpr = command.dpr || 1; hidden = command.hidden;
    const frames = scope.frames;
    if (!frames) { scope.post({ type: 'unsupported', reason: 'worker-raf-unavailable' }); return; }
    const target = command.canvas as unknown as SceneryWorkerCanvas;
    let gl: WebGL2RenderingContext | null = null;
    try {
      gl = target.getContext('webgl2', { ...SCENERY_GL_FLAGS }) as WebGL2RenderingContext | null;
    } catch { /* Context acquisition throws when hardware acceleration is unavailable. */ }
    if (!gl) { scope.post({ type: 'unsupported', reason: 'webgl2-unavailable' }); return; }
    canvas = target;
    // Registered before the core's own listener so the proxy hears about the
    // restore (and re-engages its owner) before rebuilding starts.
    onRestoring = () => { if (renderer && !closed) scope.post({ type: 'context-restoring' }); };
    target.addEventListener('webglcontextrestored', onRestoring);
    const surface: SceneryRenderSurface = {
      canvas: target, gl, external: true,
      raf: callback => frames.request(callback),
      cancelRaf: id => frames.cancel(id),
      setTimeout: (callback, delay) => scope.setTimeout(callback, delay),
      clearTimeout: id => scope.clearTimeout(id),
      devicePixelRatio: () => dpr,
      documentHidden: () => hidden,
      reducedMotion: command.options.reduced,
      setAttributes(values) {
        // Called on every rendered frame; only a change is news.
        if (values.seed === seed && values.archetype === archetype) return;
        seed = values.seed; archetype = values.archetype;
        if (renderer?.isReady()) postSnapshot();
      },
      frameCost: () => frameCostMs,
      attach(handle) {
        renderer = handle;
        handle.onShaderPackEvent(event => { if (!closed) scope.post({ type: 'pack-event', event, snapshot: snapshot() }); });
      },
      onLoopChange(value) { looping = value; postSnapshot(); },
      onFrame() {
        // A settled reduced-motion draw may have no subsequent frame or loop change.
        if (!looping || scope.now() - lastSnapshotAt >= SCENERY_WORKER_STATS_INTERVAL_MS) postSnapshot();
      },
    };
    const options: SceneryRendererOptions = {
      registry: deps.registry, now: deps.now,
      groundId: command.options.groundId, idleAfterMs: command.options.idleAfterMs,
      asyncInit: command.options.asyncInit, shaderPack: command.options.shaderPack ?? null,
      weather: command.weather,
      onInitStage: (stage, ms) => { if (!closed) scope.post({ type: 'init-stage', stage, ms }); },
      onReady: () => { if (!closed) scope.post({ type: 'ready', snapshot: snapshot() }); },
      onContextLost: () => { if (!closed) scope.post({ type: 'context-lost', snapshot: snapshot() }); },
      onContextRestored: () => { if (!closed) scope.post({ type: 'context-restored', snapshot: snapshot() }); },
      onFallback: reason => { if (!closed) scope.post({ type: 'failed', reason, snapshot: snapshot() }); },
    };
    const handle = mountSceneryRenderer(surface, options);
    if (command.width > 0 && command.height > 0) handle.setSize(command.width, command.height);
    if (!command.active) handle.setActive(false);
    postSnapshot();
  }

  function dispose() {
    if (closed) return;
    closed = true;
    renderer?.dispose();
    if (canvas && onRestoring) canvas.removeEventListener('webglcontextrestored', onRestoring);
    renderer = null; canvas = null; onRestoring = null;
    scope.post({ type: 'disposed' });
    scope.close();
  }

  return {
    receive(command) {
      if (!command || typeof command !== 'object' || closed) return;
      if (command.type === 'init') { init(command); return; }
      if (command.type === 'dispose') { dispose(); return; }
      const r = renderer;
      switch (command.type) {
        case 'resize':
          dpr = command.dpr || 1;
          r?.setSize(command.width, command.height);
          return;
        case 'presentation': r?.setPresentation(command.presentation); return;
        case 'repaint-still': r?.repaintStill(); return;
        case 'visibility': hidden = command.hidden; r?.wake(); return;
        case 'reduced-motion': r?.setReducedMotion(command.reduced); return;
        case 'active': r?.setActive(command.active); return;
        case 'pointer': r?.setPointer(command.nx, command.ny); return;
        case 'weather': r?.applyWeatherState(command.payload); return;
        case 'reseed': r?.reseedTo(command.seed); return;
        case 'clear-quarantine': r?.clearQuarantine(); return;
        case 'frame-cost': frameCostMs = normalizeFrameCost(command.ms); return;
        case 'shader-pack': {
          if (!r) { scope.post({ type: 'pack-result', id: command.id, outcome: null, snapshot: emptySnapshot() }); return; }
          const id = command.id;
          r.setShaderPack(command.source).then(outcome => outcome, () => null).then(outcome => {
            if (!closed && renderer) scope.post({ type: 'pack-result', id, outcome, snapshot: snapshot() });
          });
          return;
        }
        default: return;
      }
    },
  };
}

function emptySnapshot(): SceneryWorkerSnapshot {
  return {
    stats: { frames: 0, fpsMode: 0, idle: false, seed: 0, archetype: '', width: 0, height: 0, pack: null },
    initStats: { ready: false, failed: false, contextLost: false, parallelCompile: false, taskCount: 0, maxTaskMs: 0, totalInitMs: 0, stages: [] },
    ready: false, contextLost: false, elapsed: 0, looping: false, seed: '', archetype: '',
  };
}
