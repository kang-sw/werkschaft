// Scenery mount selector: renders in a DedicatedWorker on a transferred
// OffscreenCanvas (scenery-worker-proxy.ts) when that is safe, otherwise on the
// main thread (scenery-host.ts). Both paths return the same SceneryHostHandle.
//
// The worker path is taken only when ALL hold:
//   - options.externalPresentation === true and options.host is not a <canvas>;
//   - none of the non-cloneable hooks is supplied: registry, glFactory, now, raf,
//     cancelRaf, setTimeout, clearTimeout, yieldTask, isIdle (test fixtures and
//     custom drivers keep their main-thread semantics). The t / onReady /
//     onContextLost / onContextRestored / onInitStage / onFallback callbacks
//     stay on the main thread inside the proxy and do not force a fallback;
//   - the test-only override window.__wsSceneryRenderMode is not 'main'. It is
//     never a user setting; fixtures set it before mounting;
//   - the host window has Worker, Blob, URL.createObjectURL, OffscreenCanvas
//     and HTMLCanvasElement.prototype.transferControlToOffscreen;
//   - the bundled worker script text is available.
// A worker that later reports it cannot render falls back to the main thread
// on a fresh canvas inside the same handle (see scenery-worker-proxy.ts).
import { applyWeatherState as broadcastMain, mount as mountMain, retainedWeatherState } from './scenery-host.ts';
import type { HostOptions, MainHostOptions } from './scenery-host.ts';
import { supportsOffscreenTransfer } from '../lib/offscreen-worker.ts';
import { mountSceneryWorkerProxy } from './scenery-worker-proxy.ts';
import type { SceneryWorkerProxy } from './scenery-worker-proxy.ts';
import type { SceneryHostHandle, WeatherStatePayload } from './types.ts';

/** Hooks whose functions cannot cross into a worker; any of them keeps the main thread. */
export const SCENERY_MAIN_THREAD_HOOKS = ['registry', 'glFactory', 'now', 'raf', 'cancelRaf', 'setTimeout', 'clearTimeout', 'yieldTask', 'isIdle'] as const;

/** Test-only window flag forcing the main-thread renderer. */
export type SceneryRenderModeOverride = 'main' | undefined;

// The worker script is bundled text (build.mjs `worker-source:`). A dynamic
// import keeps that build-only specifier out of the static graph, so Node unit
// tests can load this module; esbuild inlines it (no code splitting), and the
// bundle resolves it a microtask after evaluation, long before the first mount.
let bundledWorkerSource: string | null = null;
void import('./scenery-worker-source.ts').then(
  module => { bundledWorkerSource = module.default; },
  () => { /* Unbundled (Node tests): the main-thread renderer is the only path. */ },
);

/** True when `options` may render in a worker started from `source`. */
export function sceneryWorkerEligible(options: HostOptions, source: string | null): boolean {
  if (!source || options.externalPresentation !== true) return false;
  const host = options.host;
  if (!host || host.tagName === 'CANVAS') return false;
  const hooks = options as unknown as Record<string, unknown>;
  if (SCENERY_MAIN_THREAD_HOOKS.some(key => hooks[key] !== undefined)) return false;
  const win = host.ownerDocument?.defaultView as (Window & { __wsSceneryRenderMode?: SceneryRenderModeOverride }) | null | undefined;
  if (!win) return false;
  try {
    if (win.__wsSceneryRenderMode === 'main') return false;
  } catch {
    return false;
  }
  return supportsOffscreenTransfer(win);
}

export interface SceneryMountDeps {
  workerSource(): string | null;
  mountMain(options: MainHostOptions): SceneryHostHandle;
  broadcastMain(payload: WeatherStatePayload | null): void;
  retainedWeather(): WeatherStatePayload | null;
}

export interface SceneryMounter {
  mount(options: HostOptions): SceneryHostHandle;
  applyWeatherState(payload: WeatherStatePayload | null): void;
}

export function createSceneryMount(deps: SceneryMountDeps): SceneryMounter {
  const proxies = new Set<SceneryWorkerProxy>();
  return {
    mount(options) {
      const source = deps.workerSource();
      if (!sceneryWorkerEligible(options, source)) return deps.mountMain(options);
      const proxy = mountSceneryWorkerProxy(options, {
        source: source!, mountMain: deps.mountMain, retainedWeather: deps.retainedWeather,
        onDispose: disposed => { proxies.delete(disposed); },
      });
      if (proxy.workerMode()) proxies.add(proxy);
      return proxy;
    },
    applyWeatherState(payload) {
      // Main-thread mounts (including fallen-back proxies' inner handles) hear the host broadcast.
      deps.broadcastMain(payload);
      const retained = deps.retainedWeather();
      for (const proxy of [...proxies]) {
        if (proxy.workerMode()) proxy.applyWeatherState(retained);
        else proxies.delete(proxy);
      }
    },
  };
}

const defaultMounter = createSceneryMount({
  workerSource: () => bundledWorkerSource,
  mountMain,
  broadcastMain,
  retainedWeather: retainedWeatherState,
});

/** Mounts scenery in a worker when eligible, otherwise on the main thread. */
export function mount(options: HostOptions): SceneryHostHandle {
  return defaultMounter.mount(options);
}

/** Broadcasts a weather override to every live scenery mount and retains it for new mounts. */
export function applyWeatherState(payload: WeatherStatePayload | null): void {
  defaultMounter.applyWeatherState(payload);
}
