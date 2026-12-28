// DOM-free scenery renderer core. The main-thread host (scenery-host.ts) and the
// OffscreenCanvas worker both drive it through a SceneryRenderSurface; it never
// reaches for document, window or layout APIs itself.
import { supportsHiResTier, selectInitialTier, evaluateTierCandidate, TIER_HOLD_MS } from './sky-tier.ts';
import type { SkyTier } from './sky-profile.ts';
import { InitCancelled, runInitAsync, runInitSync } from './init-tasks.ts';
import type { InitTasks, ParallelCompile } from './init-tasks.ts';
import { GALLERY_DISPLAY } from './gallery-atmosphere.ts';
import { createSkyBase, createSkyBaseAsync } from './sky-base.ts';
import { buildCamera, clamp, DEG, dampAngle } from './math-utils.ts';
import { defaultGroundRegistry, resolveGroundId } from './ground-registry.ts';
import type { GroundRegistry } from './ground-registry.ts';
import { evaluateRuntimeBlend } from './runtime-blend.ts';
import type { EvaluatedRuntimeBlend } from './runtime-blend.ts';
import { resolveArchetype } from './sky-presets.ts';
import { createSceneryPackHost } from './pack-host.ts';
import type { ShaderPackSource } from '../shader-pack/contract-types.ts';
import type { GroundFrameInput, SceneryHostHandle, SceneryHostStats, WeatherStatePayload, SceneryPresentation, SceneryInitStage, SceneryInitStats } from './types.ts';
import type { OverlayYieldSignal } from '../lib/overlay-yield.ts';

const NATIVE_MAX_DPR = 1.25;
const NATIVE_ACTIVE_FPS = 30;

/** Context attributes every scenery canvas (DOM or offscreen) requests. */
export const SCENERY_GL_FLAGS: Readonly<WebGLContextAttributes> = Object.freeze({
  alpha: false, antialias: true, depth: true, stencil: false, powerPreference: 'low-power', preserveDrawingBuffer: false,
});

/** Backing store both HTMLCanvasElement and OffscreenCanvas satisfy. */
export interface SceneryCanvasSurface {
  width: number;
  height: number;
  addEventListener(type: string, fn: (event: Event) => void): void;
  removeEventListener(type: string, fn: (event: Event) => void): void;
}

export interface SceneryRenderSurface {
  canvas: SceneryCanvasSurface;
  /** Only the async DOM host stages live tier transitions. */
  stageSky?: boolean;
  /** Acquired by the caller; null fails the mount with `webgl2-unavailable`. */
  gl: WebGL2RenderingContext | null;
  /** externalPresentation semantics: the owner supplies size and visibility through setPresentation. */
  external: boolean;
  raf?: (callback: FrameRequestCallback) => number;
  cancelRaf?: (id: number) => void;
  setTimeout: (callback: () => void, delay: number) => number;
  clearTimeout: (id: number) => void;
  devicePixelRatio(): number;
  documentHidden(): boolean;
  /** Initial reduced-motion preference; later changes go through setReducedMotion. */
  reducedMotion: boolean;
  /** Non-external size seed (the host rect at mount). */
  initialSize?: { width: number; height: number };
  /** Non-external owner gate (document pause, intersection, gallery/page inertness). */
  domAllowed?(): boolean;
  /** Non-external drag state (`data-bdrag`). */
  domDragging?(): boolean;
  /** Sink for `data-scenery-seed` / `data-scenery-archetype`; called on every change point and rendered frame. */
  setAttributes(values: { seed: string; archetype: string }): void;
  /** Shader-pack frame-cost acceptance hook. */
  frameCost?: () => number;
  /**
   * Called once with the handle before context validation, pack loading and
   * initialization; wire input sources here. Not called again.
   */
  attach?(handle: SceneryRendererHandle): void;
  /** Called once at the end of dispose (after context release); release owner resources here. */
  onDispose?(): void;
  /** Fires only when the animation-frame loop starts or stops, never per frame. */
  onLoopChange?(looping: boolean): void;
  /** Fires after each rendered frame. */
  onFrame?(): void;
}

export interface SceneryRendererOptions {
  registry?: GroundRegistry;
  now?: () => Date;
  yieldTask?: () => Promise<void>;
  isIdle?: () => boolean;
  idleAfterMs?: number;
  groundId?: string;
  shaderPack?: ShaderPackSource | null;
  asyncInit?: boolean;
  /** Persists when an explicit weather seed is cleared. */
  initialUserSeed?: number;
  /** Initial weather override (copied). */
  weather?: WeatherStatePayload | null;
  onReady?: (stats: SceneryInitStats) => void;
  onContextLost?: () => void;
  onContextRestored?: (stats: SceneryInitStats) => void;
  onInitStage?: (stage: string, ms: number) => void;
  onFallback?: (reason: string) => void;
  /** Optional per-document overlay-yield signal; pauses all rendering/baking while yielded. */
  overlayYield?: OverlayYieldSignal | null;
}

export interface SceneryRendererHandle extends SceneryHostHandle {
  /** Live prefers-reduced-motion change. */
  setReducedMotion(reduced: boolean): void;
  /** Owner-measured size; an omitted axis keeps its value. Re-checks the tier, marks activity and force-wakes. */
  setSize(width?: number, height?: number): void;
  /** Marks recent interaction and wakes the loop. */
  activity(): void;
  /** Marks user scroll/input activity and temporarily pauses ambient cloud morph. */
  userActivity(): void;
  /** True while recent input holds ambient cloud morph paused. */
  isAmbientPaused(): boolean;
  /** Re-evaluates every gate (visibility, owner DOM gates, restoration). */
  wake(force?: boolean): void;
  /** Applies a chosen user seed; reseed() === reseedTo(nextReseedSeed(state)). */
  reseedTo(seed: number): void;
  /** True when a pointer sample should steer the camera (not reduced, visible, not dragging). */
  acceptsPointer(): boolean;
  /** Eases the camera back to center and clears pointer input. */
  centerPointer(): void;
  elapsedSeconds(): number;
  isLooping(): boolean;
}

export type ScenerySceneState = EvaluatedRuntimeBlend;
type Sky = ReturnType<typeof createSkyBase>;
type Ground = ReturnType<GroundRegistry['create']>;

/** Weather/time state the renderer draws for a clock, override and user seed. */
export function sceneryState(now: Date, elapsed: number, override: WeatherStatePayload | null, userSeed?: number): ScenerySceneState {
  return evaluateRuntimeBlend(now, elapsed, override, userSeed);
}

/** `data-scenery-seed` / `data-scenery-archetype` values for a state. */
export function sceneryAttributes(state: ScenerySceneState): { seed: string; archetype: string } {
  return { seed: String(state.seed), archetype: resolveArchetype(state.seed, state.archetype, state.weatherState.weather ?? 'partly_cloudy') };
}

/** Next user seed: differs from the current one and, for auto archetypes, resolves to a different archetype. */
export function nextReseedSeed(state: ScenerySceneState): number {
  const weather = state.weatherState.weather ?? 'partly_cloudy';
  const arch = resolveArchetype(state.seed, state.archetype, weather);
  let next = state.seed;
  do { next = (next + 1) % 2147483647; } while (next === state.seed || state.archetype === 'auto' && resolveArchetype(next, 'auto', weather) === arch);
  return next;
}

export function mountSceneryRenderer(surface: SceneryRenderSurface, options: SceneryRendererOptions): SceneryRendererHandle {
  const canvas = surface.canvas, external = surface.external;
  const staged = !!surface.stageSky && !!options.asyncInit;
  let presentationSet = false, restorePending = false, restoreStill = false;
  let presentation: SceneryPresentation = { visible: false, width: 0, height: 0 };
  const now = options.now ?? (() => new Date());
  const raf = surface.raf, cancel = surface.cancelRaf;
  const setTimer = surface.setTimeout, cancelTimer = surface.clearTimeout;
  let reduced = surface.reducedMotion;
  let yaw = 0, pitch = 0, targetYaw = 0, targetPitch = 0;
  const input: GroundFrameInput = { dt: 0, elapsed: 0, width: 1, height: 1,
    pointerX: .5, pointerY: .5, pointerActive: false, dragging: false, reducedMotion: reduced };
  const center = () => { targetYaw = 0; targetPitch = 0; input.pointerX = .5; input.pointerY = .5; input.pointerActive = false; };
  const dragging = () => external ? !!presentation.dragging : !!surface.domDragging?.();
  function setPointer(nx: number | null, ny: number | null) {
    if (reduced || dragging() || nx === null || ny === null) { center(); return; }
    targetYaw = clamp(Number.isNaN(nx) ? 0 : nx, -1, 1) * 3 * DEG;
    targetPitch = clamp(Number.isNaN(ny) ? 0 : ny, -1, 1) * 1.8 * DEG;
    input.pointerX = clamp(Number.isNaN(nx) ? 0 : nx, -1, 1) * .5 + .5;
    input.pointerY = clamp(Number.isNaN(ny) ? 0 : ny, -1, 1) * .5 + .5;
    input.pointerActive = true;
    markInput();
  }
  function markInput() {
    // DOM pointer moves also call userActivity. Keep both paths in the
    // current frame slot. A change from idle to active already wakes a draw.
    lastActivityMs = clock; idle = false; precipOnly = false;
    pulseAmbientPause();
  }
  let started = false;
  let clock = 0, lastActivityMs = 0, idle = false, precipOnly = false, lastSlot = -1, lastMode = 0;
  let drewLastTick = false, lastDrawWallMs = 0;
  const activity = () => { lastActivityMs = clock; idle = false; precipOnly = false; lastSlot = -1; drewLastTick = false; wake(); };
  let active = true, disposed = false, lost = false, ready = false, initEpoch = 0, pending: number | null = null, looping = false;
  let overlayYielded = false, stopOverlayYield: (() => void) | null = null, pendingInit = false;
  let override = options.weather == null ? null : { ...options.weather }, userSeed = options.initialUserSeed;
  let weatherDirty = true, weatherVersion = 0, appliedSeed: number | undefined;
  let frames = 0, elapsed = 0, previous: number | null = null, visibleBefore = false;
  let drawnWidth = 0, drawnHeight = 0, drawnDpr = 0;
  let drawnAt: Date | undefined;
  let rawW = external ? 0 : surface.initialSize?.width ?? 0, rawH = external ? 0 : surface.initialSize?.height ?? 0;
  let width = Math.max(1, rawW), height = Math.max(1, rawH);
  let hiResSupported = false, initialTierResolved = false;
  let tierTimer: number | null = null, pendingTier: SkyTier | null = null;
  let transition: AbortController | undefined;
  let failedTier: SkyTier | undefined;
  let cancelInit: (() => void) | undefined;
  function clearTierTimer() {
    if (tierTimer !== null) cancelTimer(tierTimer);
    tierTimer = null; pendingTier = null;
  }
  function cancelTier() {
    clearTierTimer();
    if (!transition) return;
    transition.abort();
    transition = undefined;
    flushInitWaiters();
  }
  function validSize(dpr: number) {
    return rawW > 0 && rawH > 0 && dpr > 0 && Number.isFinite(rawW * rawH * dpr * dpr);
  }
  // Choose the tier before enforcing its pixel ceiling. Tier 1's ceiling
  // is below the promotion threshold, so using it here would lock out tier 2.
  function cappedDpr(dpr: number, packed: boolean, fallback = Infinity) {
    const native = hiResSupported && !packed && (ground?.id ?? options.groundId) !== 'neutral';
    return Math.min(dpr, native ? NATIVE_MAX_DPR : fallback);
  }
  function initialTier(dpr = surface.devicePixelRatio()) {
    initialTierResolved = staged ? validSize(dpr) : rawW > 0 && rawH > 0;
    return staged && !initialTierResolved ? 1 : selectInitialTier(rawW, rawH, cappedDpr(dpr, !!packs.pack()), hiResSupported);
  }
  function candidateTier(current: SkyTier, dpr = surface.devicePixelRatio()) {
    if (staged && !validSize(dpr)) return current;
    return evaluateTierCandidate(current, rawW, rawH, cappedDpr(dpr, !!packs.pack()), hiResSupported);
  }
  async function stageTier(target: Sky, tier: SkyTier) {
    const epoch = initEpoch, controller = new AbortController();
    transition = controller;
    const cancelled = () => controller.signal.aborted || epoch !== initEpoch || !ready || sky !== target ||
      !gl || gl.isContextLost() || (initAllowed() && candidateTier(target.getProfile().tier) !== tier);
    try {
      await runInitAsync(previewSteps(target, tier), taskHooks(cancelled, controller.signal));
    } catch (error) {
      // Retain the drawable bank. A failed allocation must not be retried by
      // every render while the requested tier stays above/below the threshold.
      if (!cancelled() && !(error instanceof InitCancelled)) failedTier = tier;
      return;
    } finally {
      if (transition === controller) transition = undefined;
    }
    if (!cancelled()) wake(true);
  }
  function scheduleTierCheck(runnable = !staged || visible()) {
    if (!sky || !ready || disposed || lost) { clearTierTimer(); return; }
    // A suspended build sleeps on the same event-driven gate as cold init.
    // Holds have no runnable work to retain and restart on the next reveal.
    if (!runnable || paused() || !active || external && presentationSet && !presentation.visible) { clearTierTimer(); return; }
    const dpr = surface.devicePixelRatio();
    if (staged ? !validSize(dpr) : rawW <= 0 || rawH <= 0) { cancelTier(); return; }
    const current = sky.getProfile().tier;
    if (!initialTierResolved) {
      const tier = initialTier(dpr);
      if (tier !== current) {
        if (staged) void stageTier(sky, tier);
        else sky.setTier(tier);
      }
      return;
    }
    const candidate = candidateTier(current, dpr);
    if (candidate === current) { cancelTier(); failedTier = undefined; return; }
    if (transition || failedTier === candidate || pendingTier === candidate) return;
    clearTierTimer(); pendingTier = candidate;
    const timer = setTimer(() => {
      if (tierTimer !== timer) return;
      clearTierTimer();
      if (disposed || lost || !sky || !ready || (staged && !visible())) return;
      const tier = sky.getProfile().tier;
      if (rawW > 0 && rawH > 0 && candidate !== tier && candidateTier(tier) === candidate) {
        if (staged) { void stageTier(sky, candidate); return; }
        sky.setTier(candidate);
        if (visible()) wake(true);
      }
    }, TIER_HOLD_MS);
    tierTimer = timer;
  }
  let gl = surface.gl;
  let sky: Sky | undefined;
  let ground: Ground | undefined;
  const AMBIENT_RESUME_MS = 180;
  let ambientPaused = false, ambientTimer: number | null = null;
  let packDirty = false;
  const packs = createSceneryPackHost(() => {
    packDirty = true;
    lastSlot = -1;
    if (visible()) schedule();
  }, surface.frameCost);
  const cleanup: (() => void)[] = [];
  function clearAmbientTimer() { if (ambientTimer !== null) cancelTimer(ambientTimer); ambientTimer = null; }
  function applyAmbientPaused(paused: boolean) {
    paused = !!paused;
    if (paused === ambientPaused) return;
    ambientPaused = paused;
    sky?.setAmbientPaused(ambientPaused);
  }
  function resetAmbientPause() { clearAmbientTimer(); applyAmbientPaused(false); }
  function pulseAmbientPause() {
    if (disposed || overlayYielded || reduced || !visible()) return;
    if (!ambientPaused) applyAmbientPaused(true);
    clearAmbientTimer();
    ambientTimer = setTimer(() => {
      ambientTimer = null;
      if (!disposed && !overlayYielded) applyAmbientPaused(false);
    }, AMBIENT_RESUME_MS);
  }
  function setLooping(value: boolean) {
    if (looping === value) return;
    looping = value; surface.onLoopChange?.(value);
  }
  function stop() {
    if (pending !== null) cancel?.(pending);
    pending = null; previous = null; lastSlot = -1; drewLastTick = false;
    setLooping(false);
    resetAmbientPause();
  }
  function schedule() {
    if (pending !== null) return;
    pending = raf?.(tick) ?? null;
    if (pending !== null) setLooping(true);
  }
  function paused() { return overlayYielded || external && !!presentation.paused; }
  function stillAllowed() {
    return external && presentation.visible && !!presentation.paused && frames > 0 &&
      active && !disposed && !lost && !!gl && !surface.documentHidden() && validSize(surface.devicePixelRatio());
  }
  function initAllowed() {
    if (!active || disposed || lost || paused() || !gl || surface.documentHidden()) return false;
    if (external) return !presentationSet || presentation.visible && (presentation.width ?? 0) > 0 && (presentation.height ?? 0) > 0;
    return surface.domAllowed?.() ?? true;
  }
  function restoreAllowed() { return initAllowed() || restoreStill && stillAllowed(); }
  function visible() { return ready && initAllowed() && (!external || presentationSet) && (!staged || !gl!.isContextLost()); }
  const initWaiters: { allowed: () => boolean; cancelled: () => boolean; resolve: () => void }[] = [];
  function flushInitWaiters() {
    for (let i = initWaiters.length - 1; i >= 0; i--) {
      const waiter = initWaiters[i]!;
      if (waiter.allowed() || waiter.cancelled()) {
        initWaiters.splice(i, 1); waiter.resolve();
      }
    }
  }
  function state(date = paused() && drawnAt ? drawnAt : now()) { return sceneryState(date, elapsed, override, userSeed); }
  function taskHooks(cancelled: () => boolean, signal?: AbortSignal, allowed = initAllowed): InitTasks {
    return {
      signal, yieldTask: options.yieldTask, cancelled,
      waitUntilResumed() {
        return allowed() ? null : new Promise<void>(resolve => initWaiters.push({ allowed, cancelled, resolve }));
      },
    };
  }
  function updateWeather(target: Sky, s: ScenerySceneState) {
    // Replacing overrides resets cloud bakes and lightning. Keep continuous
    // clock/calendar blending separate from changes that invalidate a preview.
    if (weatherDirty || appliedSeed !== s.seed) {
      target.applyWeatherState({ ...s.weatherState, seed: s.seed, archetype: s.archetype });
      weatherDirty = false; appliedSeed = s.seed; weatherVersion++;
    }
    target.setRuntimeBlend(s);
  }
  function* previewSteps(target: Sky, tier?: SkyTier) {
    let steps: Generator<string, void, void> | undefined;
    let version = -1;
    try {
      for (;;) {
        // Check even the final advance, which publishes the bank. Live frames
        // can consume weatherDirty between slices, and midnight changes the
        // default seed without a weather event.
        const s = state();
        // A pause at the end of ground construction can resume with the
        // original complete preview still valid.
        if (!steps && tier === undefined && !weatherDirty && appliedSeed === s.seed) return;
        updateWeather(target, s);
        if (!steps || version !== weatherVersion) {
          steps?.return();
          steps = tier === undefined ? target.previewSteps() : target.tierSteps(tier);
          version = weatherVersion;
        }
        const step = steps.next();
        if (step.done) return;
        yield step.value;
      }
    } finally { steps?.return(); }
  }
  function attributes(s = state()) { surface.setAttributes(sceneryAttributes(s)); }
  function getStats(): SceneryHostStats {
    const s = state();
    return { tier: sky?.getProfile().tier ?? 1, transitioning: sky?.isTransitioning() ?? false,
      frames, fpsMode: visible() && (!reduced || packs.pending() || !!sky?.isTransitioning()) ? fpsMode() : 0, idle, seed: s.seed,
      archetype: sceneryAttributes(s).archetype, width, height, pack: packs.pack() };
  }
  function fpsMode() {
    const cadence = packs.cadence();
    const active = hiResSupported && !packs.pack() && !precipOnly ? NATIVE_ACTIVE_FPS : 30;
    return Math.max(reduced || idle ? 6 : active, cadence?.active ? cadence.fps : 0);
  }
  let stats: SceneryInitStats = emptyStats();
  function emptyStats(): SceneryInitStats {
    return { ready: false, failed: false, contextLost: lost, parallelCompile: false, taskCount: 0, maxTaskMs: 0, totalInitMs: 0, stages: [] };
  }
  function getInitStats(): SceneryInitStats {
    return { ...stats, ready, contextLost: lost, stages: stats.stages.map(stage => ({ ...stage })) };
  }
  function abortWork() {
    initEpoch++;
    cancelTier();
    cancelInit?.();
    cancelInit = undefined;
    flushInitWaiters();
  }
  function clearResources() {
    clearTierTimer();
    clearAmbientTimer();
    ambientPaused = false;
    failedTier = undefined;
    ground?.dispose(); ground = undefined; sky?.dispose(); sky = undefined;
  }
  function fail(reason: string) {
    ready = false; stats.failed = true;
    handle.dispose(); options.onFallback?.(reason);
  }
  function initialize(restoring = false) {
    if (!gl || disposed) return;
    const allowed = restoring ? restoreAllowed : initAllowed;
    if (!options.asyncInit) hiResSupported = supportsHiResTier(gl);
    initialTierResolved = false;
    const context = gl, epoch = ++initEpoch, startedAt = performance.now();
    const current = stats = emptyStats();
    ready = false; weatherDirty = true; visibleBefore = false; stop();
    const controller = staged ? new AbortController() : undefined;
    const cancelled = () => disposed || lost || epoch !== initEpoch || (staged && context.isContextLost());
    const tasks: InitTasks = {
      ...taskHooks(cancelled, controller?.signal, allowed),
      onStage(stage) {
        if (cancelled()) return;
        current.stages.push(stage); current.taskCount++;
        current.maxTaskMs = Math.max(current.maxTaskMs, stage.ms);
        current.totalInitMs = performance.now() - startedAt;
        options.onInitStage?.(stage.name, stage.ms);
      },
    };
    function finish(nextSky: Sky, nextGround: Ground, preview?: ScenerySceneState) {
      if (cancelled()) {
        if (!staged) { nextGround.dispose(); nextSky.dispose(); }
        return;
      }
      cancelInit = undefined;
      sky = nextSky; sky.setReducedMotion(reduced); sky.setAmbientPaused(ambientPaused); ground = nextGround;
      // Foliage density is independent of the backing scale and sky atlas.
      ground.setQuality('balanced');
      const s = preview ?? state();
      updateWeather(sky, s);
      ready = true; current.ready = true; current.totalInitMs = performance.now() - startedAt;
      packs.ensure(context, sky);
      scheduleTierCheck();
      attributes(s);
      if (restoring) {
        if (restoreStill) repaintStill();
        restoreStill = false;
        options.onContextRestored?.(getInitStats());
      }
      if (staged && cancelled()) return;
      options.onReady?.(getInitStats());
      wake();
    }
    // The first valid size can arrive during async init. Resolve it at creation,
    // and leave profile tiers in charge of subsequent hysteresis and allocation.
    const skyOptions = () => ({
      tier: initialTier(), display: GALLERY_DISPLAY,
    });
    const registry = options.registry ?? defaultGroundRegistry, groundId = resolveGroundId(registry, options.groundId);
    if (options.groundId !== undefined && options.groundId !== groundId) current.groundFallback = { requested: options.groundId, resolved: groundId };
    if (options.asyncInit) {
      // The first stage also yields: mount returns before any shader or mesh work.
      void (async () => {
        let nextSky: Sky | undefined;
        let nextGround: Ground | undefined;
        function releasePending() {
          const pendingGround = nextGround; nextGround = undefined;
          const pendingSky = nextSky; nextSky = undefined;
          try { pendingGround?.dispose(); } finally { pendingSky?.dispose(); }
        }
        if (controller) cancelInit = () => {
          controller.abort();
          releasePending();
        };
        try {
          await runInitAsync((function* () {
            hiResSupported = supportsHiResTier(context);
            yield 'sky tier capabilities';
            tasks.parallelCompile = context.getExtension('KHR_parallel_shader_compile') as ParallelCompile | null;
            current.parallelCompile = !!tasks.parallelCompile;
            yield 'parallel shader compile';
          })(), tasks);
          if (cancelled()) throw new InitCancelled();
          // runInitAsync reports completion before returning the built object.
          // Take ownership before exposing that callback to disposal or loss.
          let finalized: SceneryInitStage | undefined;
          const factoryTasks: InitTasks = staged ? {
            ...tasks,
            onStage(stage) {
              if (stage.name === 'initialization finalize') finalized = stage;
              else tasks.onStage?.(stage);
            },
          } : tasks;
          function acquired() {
            if (cancelled()) throw new InitCancelled();
            if (finalized) tasks.onStage?.(finalized);
            finalized = undefined;
            if (cancelled()) throw new InitCancelled();
          }
          nextSky = await createSkyBaseAsync(context, skyOptions(), factoryTasks);
          acquired();
          // Submit the offscreen preview before building terrain so Metal can
          // specialize the volume pipelines while the CPU generates the mesh.
          // Both surfaces need the initial bank after loss. A paused rebuild
          // cannot rely on a live bake tick to produce it.
          await runInitAsync(previewSteps(nextSky), tasks);
          if (cancelled()) throw new InitCancelled();
          nextGround = registry.createAsync ? await registry.createAsync(groundId, context, factoryTasks) :
            await runInitAsync((function* () { return registry.create(groundId, context); })(), factoryTasks);
          acquired();
          // Ground construction and even the last stage callback can pause
          // publication or invalidate the preview. Keep both objects private.
          for (;;) {
            if (cancelled()) throw new InitCancelled();
            const latest = state();
            if (allowed() && !weatherDirty && appliedSeed === latest.seed) {
              finish(nextSky, nextGround, latest);
              return;
            }
            await runInitAsync(previewSteps(nextSky), tasks);
          }
        } catch (error) {
          // Release any adapter that arrived after abort or context loss;
          // releasePending clears slots so synchronously disposed ones run once.
          releasePending();
          if (controller?.signal.aborted) return;
          if (cancelled() || error instanceof InitCancelled) return;
          current.totalInitMs = performance.now() - startedAt;
          fail('webgl2-init-failed');
        }
      })();
    } else {
      try {
        sky = createSkyBase(context, skyOptions(), tasks);
        if (restoring && restoreStill && stillAllowed()) runInitSync(previewSteps(sky), tasks);
        const start = performance.now();
        ground = registry.create(groundId, context);
        tasks.onStage?.({ name: 'ground adapter', ms: performance.now() - start });
        finish(sky, ground);
      } catch {
        current.totalInitMs = performance.now() - startedAt;
        if (!cancelled()) fail('webgl2-init-failed');
      }
    }
  }
  function repaintStill() {
    if (!ready || !stillAllowed()) return;
    const ratio = surface.devicePixelRatio();
    if (drawnWidth === width && drawnHeight === height && drawnDpr === ratio) return;
    if (!gl || gl.isContextLost()) return;
    render(0, true);
  }
  function render(dt: number, still = false) {
    if (!gl || !sky || !ground) return;
    if (!still) {
      packDirty = false;
      scheduleTierCheck(true);
      drawnAt = now();
    }
    const profile = sky.getProfile();
    const pack = packs.pack();
    const ratio = surface.devicePixelRatio();
    const dpr = Math.min(cappedDpr(ratio, !!pack, profile.maxDpr),
      Math.sqrt(profile.maxBackingPixels / (width * height)));
    const w = Math.max(1, Math.floor(width * dpr)), h = Math.max(1, Math.floor(height * dpr));
    if (canvas.width !== w) canvas.width = w;
    if (canvas.height !== h) canvas.height = h;
    elapsed += dt;
    const s = state(drawnAt);
    updateWeather(sky, s);
    if (!still) sky.stepBake(dt, elapsed);
    if (dragging()) center();
    if (yaw !== targetYaw) yaw = dampAngle(yaw, targetYaw, dt);
    if (pitch !== targetPitch) pitch = dampAngle(pitch, targetPitch, dt);
    const renderer = packs.ground() ?? ground;
    const base = (pack ? renderer : ground).getCameraDefaults();
    const camera = buildCamera({ ...base, yaw: (base.yaw ?? 0) + yaw, pitch: (base.pitch ?? 0) + pitch, eye: [base.eye[0], base.eye[1] + (reduced ? 0 : Math.sin(elapsed * .42) * .025), base.eye[2]], width: canvas.width, height: canvas.height, near: .35, far: 20000 });
    gl.bindFramebuffer(gl.FRAMEBUFFER, null); gl.viewport(0, 0, canvas.width, canvas.height);
    gl.clearColor(.05, .07, .11, 1); gl.clearDepth(1); gl.depthMask(true); gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT);
    input.dt = dt; input.elapsed = elapsed; input.width = canvas.width; input.height = canvas.height;
    input.seasonPhase = s.seasonPhase;
    input.dragging = dragging(); input.reducedMotion = reduced;
    renderer.resize?.(canvas.width, canvas.height); renderer.update?.(elapsed, dt, sky.getEnvironmentState());
    if (renderer.renderFrame) {
      renderer.renderFrame(camera, sky, input);
      if (renderer !== ground && !packs.pack()) {
        ground.resize?.(canvas.width, canvas.height); ground.update?.(elapsed, dt, sky.getEnvironmentState());
        ground.render(camera, sky); sky.drawSkyBackdrop(camera); sky.drawPrecipitation(camera, true);
      }
    } else {
      ground.render(camera, sky); sky.drawSkyBackdrop(camera); sky.drawPrecipitation(camera, true);
    }
    drawnWidth = width; drawnHeight = height; drawnDpr = ratio;
    frames++; attributes(s);
    surface.onFrame?.();
  }
  function tick(time: number) {
    pending = null;
    if (!visible() || reduced && !sky?.isTransitioning() && !packs.pending() && !packDirty) { visibleBefore = visible(); stop(); return; }
    if (!started) { started = true; lastActivityMs = time; }
    clock = time;
    const env = sky?.getEnvironmentFrame();
    const motion = Math.abs(targetYaw - yaw) > 1e-4 || Math.abs(targetPitch - pitch) > 1e-4 || sky?.isTransitioning();
    const precip = !!(env?.precipEnabled && env.precipType > 0 && env.precipIntensity > .01);
    const unattended = !motion && (options.isIdle ? options.isIdle() : time - lastActivityMs >= (options.idleAfterMs ?? 5000));
    // Preserve idle's dry-loop meaning; weather alone retains animation at 30 fps.
    precipOnly = unattended && precip;
    idle = unattended && !precip;
    const mode = fpsMode(), slot = Math.floor(time * mode / 1000 + 1e-7);
    const wall = performance.now();
    // After a frame that stalled past 50ms wall time (e.g. software WebGL /
    // SwiftShader), yield one lightweight frame so browser input, clicks, and DOM
    // commits are never starved by back-to-back draws.
    if (drewLastTick && wall - lastDrawWallMs >= 50) {
      drewLastTick = false;
    } else if (mode !== lastMode || slot !== lastSlot) {
      const dt = previous === null ? 0 : Math.min(.2, Math.max(0, (time - previous) / 1000)); previous = time;
      lastMode = mode; lastSlot = slot; lastDrawWallMs = wall; drewLastTick = true; render(reduced ? 0 : dt);
    } else {
      drewLastTick = false;
    }
    if (reduced && !sky?.isTransitioning() && !packs.pending()) stop(); else schedule();
  }

  function wake(force = false) {
    flushInitWaiters();
    if (restorePending && restoreAllowed()) { restorePending = false; initialize(true); return; }
    if (pendingInit && initAllowed()) { pendingInit = false; initialize(); return; }
    const v = visible();
    if (staged) scheduleTierCheck(v);
    else if (!active || paused()) clearTierTimer();
    if (!v) stop();
    else if (reduced) {
      if (!visibleBefore || force || frames === 0) render(0);
      if (sky?.isTransitioning() || packs.pending() || packDirty) schedule(); else stop();
    }
    else schedule();
    visibleBefore = v;
  }
  function reseedTo(next: number) {
    userSeed = next;
    if (override?.seed !== undefined) override = { ...override, seed: next };
    weatherDirty = true; attributes(); activity(); wake(true);
  }
  const handle: SceneryRendererHandle = {
    setShaderPack: source => packs.setShaderPack(source),
    onShaderPackEvent: listener => packs.subscribe(listener),
    clearQuarantine: () => packs.clearQuarantine(),
    setPresentation(value) {
      if (disposed) return;
      const resized = value.width !== undefined && value.width !== presentation.width || value.height !== undefined && value.height !== presentation.height;
      const themed = value.theme !== undefined && value.theme !== presentation.theme;
      presentationSet = true; presentation = { ...presentation, ...value };
      if (value.width !== undefined) { rawW = value.width; width = Math.max(1, rawW); }
      if (value.height !== undefined) { rawH = value.height; height = Math.max(1, rawH); }
      if (!staged) scheduleTierCheck();
      if (dragging()) center();
      if (resized || themed) { lastActivityMs = clock; idle = false; precipOnly = false; lastSlot = -1; drewLastTick = false; }
      wake(resized || themed);
    },
    repaintStill,
    setPointer,
    getInitStats,
    getStats,
    isReady: () => ready,
    isContextLost: () => lost,
    setActive(value) {
      active = value;
      // The owner re-engages in capture on the DOM canvas, or by message
      // after the worker has already reached its restore gate.
      if (value && !ready && frames > 0 && presentation.paused) restoreStill = true;
      if (value) activity(); else wake();
    },
    reseed() { const next = nextReseedSeed(state()); reseedTo(next); return next; },
    reseedTo,
    applyWeatherState(payload) { if (disposed) return; override = payload === null ? null : { ...payload }; weatherDirty = true; attributes(); activity(); wake(true); },
    setReducedMotion(value) {
      reduced = value; sky?.setReducedMotion(reduced);
      if (external || reduced) { center(); yaw = 0; pitch = 0; }
      wake(true);
    },
    setSize(nextWidth, nextHeight) {
      if (nextWidth !== undefined) { rawW = nextWidth; width = Math.max(1, rawW); }
      if (nextHeight !== undefined) { rawH = nextHeight; height = Math.max(1, rawH); }
      if (!staged) scheduleTierCheck();
      activity(); wake(true);
    },
    activity,
    userActivity() { markInput(); wake(); },
    isAmbientPaused: () => ambientPaused,
    wake,
    acceptsPointer: () => !reduced && visible() && !dragging(),
    centerPointer: center,
    elapsedSeconds: () => elapsed,
    isLooping: () => looping,
    dispose() {
      if (disposed) return; disposed = true; ready = false; abortWork(); stop();
      for (const fn of cleanup) fn(); cleanup.length = 0;
      packs.dispose(); clearResources();
      if (gl && !lost && !gl.isContextLost()) gl.getExtension('WEBGL_lose_context')?.loseContext();
      gl = null; surface.onDispose?.();
    },
  };
  if (options.overlayYield) {
    stopOverlayYield = options.overlayYield.subscribe(next => {
      next = !!next;
      if (next === overlayYielded) return;
      overlayYielded = next;
      if (overlayYielded) {
        stop();
        clearTierTimer();
        resetAmbientPause();
      } else if (!disposed) wake(true);
    });
    cleanup.push(() => { if (stopOverlayYield) { stopOverlayYield(); stopOverlayYield = null; } });
  }
  surface.attach?.(handle);
  if (!gl) { fail('webgl2-unavailable'); return handle; }
  function listen(name: string, fn: (event: Event) => void) { canvas.addEventListener(name, fn); cleanup.push(() => canvas.removeEventListener(name, fn)); }
  listen('webglcontextlost', e => {
    e.preventDefault();
    // A new suspension during a normal rebuild still holds its work. Only
    // recover a previously painted pause or an explicitly re-engaged owner.
    restoreStill = frames > 0 && presentation.visible && !!presentation.paused;
    drawnDpr = 0;
    lost = true; ready = false; visibleBefore = false; restorePending = false;
    abortWork(); stop();
    packs.onContextLost(); ground?.onContextLost?.();
    // Release synthetic losses while their handles are still valid. Never
    // dispose objects from the previous context after restoration.
    if (staged) clearResources();
    options.onContextLost?.();
  });
  listen('webglcontextrestored', () => {
    if (disposed) return;
    if (staged) abortWork();
    clearResources(); lost = false; pendingInit = false;
    if (!options.asyncInit && !restoreAllowed()) restorePending = true;
    else initialize(true);
  });
  if (options.shaderPack) void packs.setShaderPack(options.shaderPack);
  if (overlayYielded) pendingInit = true; else initialize();
  return handle;
}
