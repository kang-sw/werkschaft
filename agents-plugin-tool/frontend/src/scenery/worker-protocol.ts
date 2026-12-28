// Message contract between the main-thread scenery proxy
// (scenery-worker-proxy.ts) and the DedicatedWorker that renders the
// procedural WebGL2 scenery on a transferred OffscreenCanvas
// (scenery-worker-main.ts). Frontend-internal: no wire, MCP or store surface.
//
// The main thread posts only lifecycle, configuration, resize, visibility and
// pause commands; it never runs a scenery animation frame in worker mode. The
// worker replies with snapshots on init, on every state transition (ready,
// context lost/restored, pack committed/error/quarantine) and at a throttled
// looping stats cadence (SCENERY_WORKER_STATS_INTERVAL_MS). Static draws
// publish snapshots immediately.
import type { ShaderPackSource } from '../shader-pack/contract-types.ts';
import type { ShaderPackEngineEvent, ShaderPackLoadOutcome } from '../shader-pack/engine-types.ts';
import type { SceneryHostStats, SceneryInitStats, SceneryPresentation, WeatherStatePayload } from './types.ts';

/** Minimum spacing between throttled per-frame stats snapshots. */
export const SCENERY_WORKER_STATS_INTERVAL_MS = 250;

/** Cloneable subset of HostOptions the worker renderer receives at init. */
export interface SceneryWorkerInitOptions {
  groundId?: string;
  idleAfterMs?: number;
  asyncInit?: boolean;
  shaderPack?: ShaderPackSource | null;
  reduced: boolean;
}

/** Last renderer state the worker reported; synchronous proxy getters read it. */
export interface SceneryWorkerSnapshot {
  stats: SceneryHostStats;
  initStats: SceneryInitStats;
  ready: boolean;
  contextLost: boolean;
  /** Renderer clock in seconds, so main-thread reseed/attribute math matches the worker. */
  elapsed: number;
  /** True while the worker's animation-frame loop is scheduled (activity-lease raf count). */
  looping: boolean;
  /** `data-scenery-seed` / `data-scenery-archetype` mirrors. */
  seed: string;
  archetype: string;
}

/** Main thread -> worker. */
export type SceneryWorkerCommand =
  | {
    type: 'init';
    canvas: OffscreenCanvas;
    width: number;
    height: number;
    dpr: number;
    hidden: boolean;
    active: boolean;
    weather: WeatherStatePayload | null;
    options: SceneryWorkerInitOptions;
  }
  | { type: 'resize'; width: number; height: number; dpr: number }
  | { type: 'presentation'; presentation: SceneryPresentation }
  | { type: 'repaint-still' }
  | { type: 'visibility'; hidden: boolean }
  | { type: 'reduced-motion'; reduced: boolean }
  | { type: 'active'; active: boolean }
  | { type: 'pointer'; nx: number | null; ny: number | null }
  | { type: 'weather'; payload: WeatherStatePayload | null }
  /** The main thread picks the seed so `reseed()` stays synchronous. */
  | { type: 'reseed'; seed: number }
  | { type: 'shader-pack'; id: number; source: ShaderPackSource | null }
  | { type: 'clear-quarantine' }
  /** Mirrors the `__wsShaderPackFrameCost` acceptance seam into the worker. */
  | { type: 'frame-cost'; ms: number }
  | { type: 'dispose' };

/** Reasons the worker cannot render; the proxy switches to the main-thread renderer. */
export type SceneryWorkerUnsupportedReason = 'webgl2-unavailable' | 'worker-raf-unavailable';

/** Worker -> main thread. */
export type SceneryWorkerReply =
  /** Throttled stats or a state change without its own reply type. */
  | { type: 'snapshot'; snapshot: SceneryWorkerSnapshot }
  /** One init stage; the proxy forwards it to `onInitStage` (WsJank on the main thread). */
  | { type: 'init-stage'; stage: string; ms: number }
  | { type: 'ready'; snapshot: SceneryWorkerSnapshot }
  | { type: 'context-lost'; snapshot: SceneryWorkerSnapshot }
  /** The OffscreenCanvas fired `webglcontextrestored`; rebuilding starts. */
  | { type: 'context-restoring' }
  | { type: 'context-restored'; snapshot: SceneryWorkerSnapshot }
  /** The worker cannot render here; the proxy falls back to the main thread on a fresh canvas. */
  | { type: 'unsupported'; reason: SceneryWorkerUnsupportedReason }
  /** Renderer failure after context acquisition (e.g. `webgl2-init-failed`); forwarded to `onFallback`. */
  | { type: 'failed'; reason: string; snapshot: SceneryWorkerSnapshot }
  | { type: 'pack-event'; event: ShaderPackEngineEvent; snapshot: SceneryWorkerSnapshot }
  | { type: 'pack-result'; id: number; outcome: ShaderPackLoadOutcome | null; snapshot: SceneryWorkerSnapshot }
  | { type: 'disposed' };
