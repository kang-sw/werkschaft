import { supportsHiResTier, selectInitialTier, evaluateTierCandidate, TIER_HOLD_MS } from './sky-tier.ts';
import { InitCancelled, runInitAsync } from './init-tasks.ts';
import type { InitTasks, ParallelCompile } from './init-tasks.ts';
import { GALLERY_DISPLAY } from './gallery-atmosphere.ts';
import { createSkyBase, createSkyBaseAsync } from './sky-base.ts';
import { buildCamera, clamp, DEG, dampAngle } from './math-utils.ts';
import { defaultGroundRegistry, DEFAULT_GROUND_ID } from './ground-registry.ts';
import type { GroundRegistry } from './ground-registry.ts';
import { evaluateRuntimeBlend } from './runtime-blend.ts';
import { resolveArchetype } from './sky-presets.ts';
import { createSceneryPackHost } from './pack-host.ts';
import { canvasFrameCost } from '../shader-pack/canvas-frame-cost.ts';
import type { GroundFrameInput, SceneryMountOptions, SceneryHostHandle, SceneryHostStats, WeatherStatePayload, SceneryPresentation, SceneryInitStats } from './types.ts';

export interface HostOptions extends SceneryMountOptions {
  registry?: GroundRegistry;
  glFactory?: (canvas: HTMLCanvasElement, flags: WebGLContextAttributes) => WebGL2RenderingContext | null;
  now?: () => Date;
  raf?: (callback: FrameRequestCallback) => number;
  cancelRaf?: (id: number) => void;
  setTimeout?: (callback: () => void, delay: number) => number;
  clearTimeout?: (id: number) => void;
}
const mounts = new Set<SceneryHostHandle>();
let retained: WeatherStatePayload | null = null;
export function applyWeatherState(payload: WeatherStatePayload | null): void {
  retained = payload === null ? null : { ...payload };
  for (const host of mounts) host.applyWeatherState(retained);
}
export function mount(options: HostOptions): SceneryHostHandle {
  const host = options.host, doc = host.ownerDocument, win = doc.defaultView;
  const created = host.tagName !== 'CANVAS' && !host.querySelector('canvas');
  const canvas = (host.tagName === 'CANVAS' ? host : host.querySelector('canvas') ?? doc.createElement('canvas')) as HTMLCanvasElement;
  if (created) { canvas.className = 'gl-scenery-canvas'; canvas.setAttribute('aria-hidden', 'true'); host.appendChild(canvas); }
  const external = !!options.externalPresentation;
  let presentationSet = false, restorePending = false;
  let presentation: SceneryPresentation = { visible: false, width: 0, height: 0 };
  const page = external ? host : host.closest?.('.gal-plus') as HTMLElement ?? host;
  const gallery = external ? null : page.closest?.('#bgal') as HTMLElement | null;
  const now = options.now ?? (() => new Date());
  const raf = options.raf ?? win?.requestAnimationFrame?.bind(win);
  const cancel = options.cancelRaf ?? win?.cancelAnimationFrame?.bind(win);
  const setTimer = options.setTimeout ?? win?.setTimeout?.bind(win) ?? globalThis.setTimeout;
  const cancelTimer = options.clearTimeout ?? win?.clearTimeout?.bind(win) ?? globalThis.clearTimeout;
  const mql = win?.matchMedia?.('(prefers-reduced-motion: reduce)') ?? null;
  let reduced = options.reduced ?? mql?.matches ?? false;
  let yaw = 0, pitch = 0, targetYaw = 0, targetPitch = 0;
  const input: GroundFrameInput = { dt: 0, elapsed: 0, width: 1, height: 1,
    pointerX: .5, pointerY: .5, pointerActive: false, dragging: false, reducedMotion: reduced };
  let pointerAttached = false;
  const center = () => { targetYaw = 0; targetPitch = 0; input.pointerX = .5; input.pointerY = .5; input.pointerActive = false; };
  const dragging = () => external ? !!presentation.dragging : doc.documentElement.hasAttribute('data-bdrag');
  const pointerMove = (event: Event) => {
    if (reduced || !visible() || dragging()) { center(); return; }
    const r = page.getBoundingClientRect(), e = event as PointerEvent;
    if (r.width <= 0 || r.height <= 0) return;
    setPointer((e.clientX - r.left) / r.width * 2 - 1, 1 - (e.clientY - r.top) / r.height * 2);
  };
  function setPointer(nx: number | null, ny: number | null) {
    if (reduced || dragging() || nx === null || ny === null) { center(); return; }
    targetYaw = clamp(Number.isNaN(nx) ? 0 : nx, -1, 1) * 3 * DEG;
    targetPitch = clamp(Number.isNaN(ny) ? 0 : ny, -1, 1) * 1.8 * DEG;
    input.pointerX = clamp(Number.isNaN(nx) ? 0 : nx, -1, 1) * .5 + .5;
    input.pointerY = clamp(Number.isNaN(ny) ? 0 : ny, -1, 1) * .5 + .5;
    input.pointerActive = true;
    // Mark recent pointer interaction for active/idle pacing without waking a suspended loop.
    lastActivityMs = clock; idle = false; precipOnly = false; lastSlot = -1;
  }
  function detachPointer() {
    if (!pointerAttached) return;
    page.removeEventListener('pointermove', pointerMove);
    page.removeEventListener('pointerleave', center);
    win?.removeEventListener?.('blur', center);
    pointerAttached = false;
  }
  function syncPointer() {
    if (external || reduced) { detachPointer(); center(); yaw = 0; pitch = 0; }
    else if (!pointerAttached) {
      page.addEventListener('pointermove', pointerMove);
      page.addEventListener('pointerleave', center);
      win?.addEventListener?.('blur', center);
      pointerAttached = true;
    }
  }
  let started = false;
  let clock = 0, lastActivityMs = 0, idle = false, precipOnly = false, lastSlot = -1, lastMode = 0;
  let drewLastTick = false, lastDrawWallMs = 0;
  const activity = () => { lastActivityMs = clock; idle = false; precipOnly = false; lastSlot = -1; drewLastTick = false; wake(); };
  let active = true, disposed = false, lost = false, ready = false, initEpoch = 0, pending: number | null = null;
  let override = retained === null ? null : { ...retained }, userSeed: number | undefined;
  let weatherDirty = true, appliedSeed: number | undefined;
  let frames = 0, elapsed = 0, previous: number | null = null, visibleBefore = false;
  const rect = external ? null : host.getBoundingClientRect?.();
  let rawW = rect?.width ?? 0, rawH = rect?.height ?? 0;
  let width = Math.max(1, rawW), height = Math.max(1, rawH);
  let hiResSupported = false, initialTierResolved = false;
  let tierTimer: number | null = null, pendingTier: 1 | 2 | null = null;
  function clearTierTimer() {
    if (tierTimer !== null) cancelTimer(tierTimer);
    tierTimer = null; pendingTier = null;
  }
  function initialTier() {
    initialTierResolved = rawW > 0 && rawH > 0;
    return selectInitialTier(rawW, rawH, win?.devicePixelRatio || 1, hiResSupported);
  }
  function scheduleTierCheck() {
    if (!sky || !ready || disposed || lost || rawW <= 0 || rawH <= 0) { clearTierTimer(); return; }
    const current = sky.getProfile().tier;
    if (!initialTierResolved) {
      const tier = initialTier();
      if (tier !== current) sky.setTier(tier);
      return;
    }
    const candidate = evaluateTierCandidate(current, rawW, rawH, win?.devicePixelRatio || 1, hiResSupported);
    if (candidate === current) { clearTierTimer(); return; }
    if (pendingTier === candidate) return;
    clearTierTimer(); pendingTier = candidate;
    tierTimer = setTimer(() => {
      clearTierTimer();
      if (disposed || lost || !sky || !ready) return;
      const tier = sky.getProfile().tier;
      if (rawW > 0 && rawH > 0 && candidate !== tier &&
          evaluateTierCandidate(tier, rawW, rawH, win?.devicePixelRatio || 1, hiResSupported) === candidate) {
        sky.setTier(candidate);
        if (visible()) wake(true);
      }
    }, TIER_HOLD_MS);
  }
  let intersecting = !rect || rect.width > 0 && rect.height > 0;
  let gl: WebGL2RenderingContext | null = null;
  try {
    const flags: WebGLContextAttributes = { alpha: false, antialias: true, depth: true, stencil: false, powerPreference: 'low-power', preserveDrawingBuffer: false };
    gl = options.glFactory ? options.glFactory(canvas, flags) : canvas.getContext('webgl2', flags);
  } catch { /* Context acquisition can throw when hardware acceleration is unavailable. */ }
  let sky: ReturnType<typeof createSkyBase> | undefined;
  let ground: ReturnType<GroundRegistry['create']> | undefined;
  let packDirty = false;
  const frameCostHook = canvasFrameCost(canvas);
  const packs = createSceneryPackHost(() => {
    packDirty = true;
    lastSlot = -1;
    if (visible()) schedule();
  }, frameCostHook);
  const cleanup: (() => void)[] = [];
  function stop() {
    if (pending !== null) cancel?.(pending);
    pending = null; previous = null; lastSlot = -1; drewLastTick = false;
  }
  function schedule() {
    if (pending !== null) return;
    pending = raf?.(tick) ?? null;
  }
  function initAllowed() {
    if (!active || disposed || lost || !gl || doc.hidden) return false;
    if (external) return !presentationSet || presentation.visible && !presentation.paused && (presentation.width ?? 0) > 0 && (presentation.height ?? 0) > 0;
    const off = page.style?.getPropertyValue('--gal-off').trim();
    const inert = (el: HTMLElement) => el.hasAttribute('inert') || el.inert;
    return !doc.documentElement?.hasAttribute('data-animation-paused') && intersecting &&
      (!page.classList.contains('gal-plus') || page.hasAttribute('data-active') && !inert(page) && (!off || /^(0|0px|0%)$/.test(off))) &&
      (!gallery || !inert(gallery) && !['hidden', 'data-away', 'data-session-hold'].some(a => gallery.hasAttribute(a)));
  }
  function visible() { return ready && initAllowed() && (!external || presentationSet); }
  const initWaiters: { cancelled: () => boolean; resolve: () => void }[] = [];
  function flushInitWaiters() {
    const allowed = initAllowed();
    for (let i = initWaiters.length - 1; i >= 0; i--) {
      const waiter = initWaiters[i]!;
      if (allowed || waiter.cancelled()) {
        initWaiters.splice(i, 1); waiter.resolve();
      }
    }
  }
  function state() { return evaluateRuntimeBlend(now(), elapsed, override, userSeed); }
  function attributes(s = state()) {
    const values = {
      'data-scenery-seed': String(s.seed),
      'data-scenery-archetype': resolveArchetype(s.seed, s.archetype, s.weatherState.weather ?? 'partly_cloudy'),
    };
    for (const target of host === canvas ? [canvas] : [host, canvas]) {
      for (const [key, value] of Object.entries(values)) {
        if (target.getAttribute?.(key) !== value) target.setAttribute?.(key, value);
      }
    }
  }
  function getStats(): SceneryHostStats {
    const s = state();
    return { tier: sky?.getProfile().tier ?? 1, transitioning: sky?.isTransitioning() ?? false,
      frames, fpsMode: visible() && (!reduced || packs.pending() || !!sky?.isTransitioning()) ? fpsMode() : 0, idle, seed: s.seed,
      archetype: resolveArchetype(s.seed, s.archetype, s.weatherState.weather ?? 'partly_cloudy'), width, height, pack: packs.pack() };
  }
  function fpsMode() { const cadence = packs.cadence(); return Math.max(reduced || idle ? 6 : hiResSupported && !packs.pack() && !precipOnly ? 60 : 30, cadence?.active ? cadence.fps : 0); }
  Object.defineProperty(canvas, '__wsSceneryStats', { configurable: true, get: getStats });
  let stats: SceneryInitStats = emptyStats();
  function emptyStats(): SceneryInitStats {
    return { ready: false, failed: false, contextLost: lost, parallelCompile: false, taskCount: 0, maxTaskMs: 0, totalInitMs: 0, stages: [] };
  }
  function getInitStats(): SceneryInitStats {
    return { ...stats, ready, contextLost: lost, stages: stats.stages.map(stage => ({ ...stage })) };
  }
  function clearResources() {
    clearTierTimer();
    ground?.dispose(); ground = undefined; sky?.dispose(); sky = undefined;
  }
  function fail(reason: string) {
    ready = false; stats.failed = true;
    handle.dispose(); options.onFallback?.(reason);
  }
  function initialize(restoring = false) {
    if (!gl || disposed) return;
    hiResSupported = supportsHiResTier(gl);
    initialTierResolved = false;
    const context = gl, epoch = ++initEpoch, startedAt = performance.now();
    const current = stats = emptyStats();
    ready = false; weatherDirty = true; visibleBefore = false; stop();
    const cancelled = () => disposed || lost || epoch !== initEpoch;
    const tasks: InitTasks = {
      yieldTask: options.yieldTask, cancelled,
      waitUntilResumed() {
        return initAllowed() ? null : new Promise<void>(resolve => initWaiters.push({ cancelled, resolve }));
      },
      onStage(stage) {
        if (cancelled()) return;
        current.stages.push(stage); current.taskCount++;
        current.maxTaskMs = Math.max(current.maxTaskMs, stage.ms);
        current.totalInitMs = performance.now() - startedAt;
        options.onInitStage?.(stage.name, stage.ms);
      },
    };
    function finish(nextSky: ReturnType<typeof createSkyBase>, nextGround: ReturnType<GroundRegistry['create']>) {
      if (cancelled()) { nextGround.dispose(); nextSky.dispose(); return; }
      sky = nextSky; sky.setReducedMotion(reduced); ground = nextGround;
      // Foliage density is independent of the backing scale and sky atlas.
      ground.setQuality('balanced');
      const s = state();
      sky.applyWeatherState({ ...s.weatherState, seed: s.seed, archetype: s.archetype });
      sky.setRuntimeBlend(s); appliedSeed = s.seed; weatherDirty = false;
      ready = true; current.ready = true; current.totalInitMs = performance.now() - startedAt;
      packs.ensure(context, sky);
      scheduleTierCheck();
      attributes(s);
      if (restoring) options.onContextRestored?.(getInitStats());
      options.onReady?.(getInitStats());
      wake();
    }
    // The first valid size can arrive during async init. Resolve it at creation,
    // and leave profile tiers in charge of subsequent hysteresis and allocation.
    const skyOptions = () => ({
      tier: initialTier(), display: GALLERY_DISPLAY,
    });
    const registry = options.registry ?? defaultGroundRegistry, groundId = options.groundId ?? DEFAULT_GROUND_ID;
    if (options.asyncInit) {
      // The first stage also yields: mount returns before any shader or mesh work.
      void (async () => {
        let nextSky: ReturnType<typeof createSkyBase> | undefined;
        let nextGround: ReturnType<GroundRegistry['create']> | undefined;
        try {
          await runInitAsync((function* () {
            tasks.parallelCompile = context.getExtension('KHR_parallel_shader_compile') as ParallelCompile | null;
            current.parallelCompile = !!tasks.parallelCompile;
            yield 'parallel shader compile';
          })(), tasks);
          nextSky = await createSkyBaseAsync(context, skyOptions(), tasks);
          if (cancelled()) throw new InitCancelled();
          // Submit the offscreen preview before building terrain so Metal can
          // specialize the volume pipelines while the CPU generates the mesh.
          // finish() reapplies the latest weather if input changed during init.
          const initial = state();
          nextSky.applyWeatherState({...initial.weatherState, seed: initial.seed, archetype: initial.archetype});
          nextSky.setRuntimeBlend(initial);
          const previewStart = performance.now();
          nextSky.stepBake(0, 0);
          tasks.onStage?.({name: 'sky preview', ms: performance.now() - previewStart});
          nextGround = registry.createAsync ? await registry.createAsync(groundId, context, tasks) :
            await runInitAsync((function* () { return registry.create(groundId, context); })(), tasks);
          if (cancelled()) throw new InitCancelled();
          finish(nextSky, nextGround);
        } catch (error) {
          nextGround?.dispose(); nextSky?.dispose();
          if (cancelled() || error instanceof InitCancelled) return;
          current.totalInitMs = performance.now() - startedAt;
          fail('webgl2-init-failed');
        }
      })();
    } else {
      try {
        sky = createSkyBase(context, skyOptions(), tasks);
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
  function render(dt: number) {
    if (!gl || !sky || !ground) return;
    packDirty = false;
    scheduleTierCheck();
    const profile = sky.getProfile();
    // Spend the existing pixel budget on native detail, including narrow docks.
    // Preserve external pack budgets and the low-capability fallback.
    const pack = packs.pack();
    const native = hiResSupported && !pack && ground.id === DEFAULT_GROUND_ID;
    const dpr = Math.min(win?.devicePixelRatio || 1, native ? 2 : profile.maxDpr,
      Math.sqrt(profile.maxBackingPixels / (width * height)));
    const w = Math.max(1, Math.floor(width * dpr)), h = Math.max(1, Math.floor(height * dpr));
    if (canvas.width !== w) canvas.width = w;
    if (canvas.height !== h) canvas.height = h;
    elapsed += dt;
    const s = state();
    // Replacing overrides resets cloud bakes and lightning; do it only when
    // an input changes, while clock/calendar blending continues every frame.
    if (weatherDirty || appliedSeed !== s.seed) {
      sky.applyWeatherState({ ...s.weatherState, seed: s.seed, archetype: s.archetype });
      weatherDirty = false; appliedSeed = s.seed;
    }
    sky.setRuntimeBlend(s);
    sky.stepBake(dt, elapsed);
    if (dragging()) center();
    if (yaw !== targetYaw) yaw = dampAngle(yaw, targetYaw, dt);
    if (pitch !== targetPitch) pitch = dampAngle(pitch, targetPitch, dt);
    const renderer = packs.ground() ?? ground;
    const base = (pack ? renderer : ground).getCameraDefaults();
    const camera = buildCamera({ ...base, yaw: (base.yaw ?? 0) + yaw, pitch: (base.pitch ?? 0) + pitch, eye: [base.eye[0], base.eye[1] + (reduced ? 0 : Math.sin(elapsed * .42) * .025), base.eye[2]], width: canvas.width, height: canvas.height, near: .35, far: 20000 });
    gl.bindFramebuffer(gl.FRAMEBUFFER, null); gl.viewport(0, 0, canvas.width, canvas.height);
    gl.clearColor(.05, .07, .11, 1); gl.clearDepth(1); gl.depthMask(true); gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT);
    input.dt = dt; input.elapsed = elapsed; input.width = canvas.width; input.height = canvas.height;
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
    frames++; attributes(s);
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
    // SwiftShader), yield one lightweight rAF so browser input, clicks, and DOM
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
    if (restorePending && initAllowed()) { restorePending = false; initialize(true); return; }
    const v = visible();
    if (!v) stop();
    else if (reduced) {
      if (!visibleBefore || force || frames === 0) render(0);
      if (sky?.isTransitioning() || packs.pending() || packDirty) schedule(); else stop();
    }
    else if (pending === null) pending = raf?.(tick) ?? null;
    visibleBefore = v;
  }
  const handle: SceneryHostHandle = {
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
      scheduleTierCheck();
      if (dragging()) center();
      if (resized || themed) { lastActivityMs = clock; idle = false; precipOnly = false; lastSlot = -1; drewLastTick = false; }
      wake(resized || themed);
    },
    setPointer,
    getInitStats,
    getStats,
    isReady: () => ready,
    isContextLost: () => lost,
    setActive(value) { active = value; if (value) activity(); else wake(); },
    reseed() {
      const s = state(), weather = s.weatherState.weather ?? 'partly_cloudy';
      const arch = resolveArchetype(s.seed, s.archetype, weather);
      let next = s.seed;
      do { next = (next + 1) % 2147483647; } while (next === s.seed || s.archetype === 'auto' && resolveArchetype(next, 'auto', weather) === arch);
      userSeed = next;
      if (override?.seed !== undefined) override = { ...override, seed: next };
      weatherDirty = true; attributes(); activity(); wake(true); return next;
    },
    applyWeatherState(payload) { if (disposed) return; override = payload === null ? null : { ...payload }; weatherDirty = true; attributes(); activity(); wake(true); },
    dispose() {
      if (disposed) return; disposed = true; ready = false; initEpoch++; mounts.delete(handle); stop(); flushInitWaiters();
      for (const fn of cleanup) fn(); cleanup.length = 0;
      packs.dispose(); clearResources();
      if (gl && !lost && !gl.isContextLost()) gl.getExtension('WEBGL_lose_context')?.loseContext();
      gl = null; if (created) canvas.remove();
    },
  };
  if (!gl) { fail('webgl2-unavailable'); return handle; }
  mounts.add(handle);
  syncPointer(); cleanup.push(detachPointer);
  function listen(target: EventTarget, name: string, fn: EventListener) { target.addEventListener(name, fn); cleanup.push(() => target.removeEventListener(name, fn)); }
  if (!external) for (const target of new Set([host, page])) for (const name of ['pointermove', 'pointerdown', 'wheel', 'keydown']) listen(target, name, activity);
  listen(doc, 'visibilitychange', () => wake()); listen(doc, 'ws-page-visibility', () => wake());
  listen(canvas, 'webglcontextlost', e => {
    clearTierTimer(); e.preventDefault(); lost = true; ready = false; initEpoch++; visibleBefore = false; restorePending = false; stop(); flushInitWaiters();
    packs.onContextLost(); ground?.onContextLost?.(); options.onContextLost?.();
  });
  listen(canvas, 'webglcontextrestored', () => {
    if (disposed) return;
    clearResources(); lost = false;
    if (!options.asyncInit && !initAllowed()) restorePending = true;
    else initialize(true);
  });
  if (mql) {
    const onMotion = (e?: MediaQueryListEvent) => { reduced = e ? !!e.matches : !!mql.matches; sky?.setReducedMotion(reduced); syncPointer(); wake(true); };
    if (typeof mql.addEventListener === 'function') { mql.addEventListener('change', onMotion); cleanup.push(() => mql.removeEventListener('change', onMotion)); }
    else if (typeof mql.addListener === 'function') { mql.addListener(onMotion); cleanup.push(() => mql.removeListener(onMotion)); }
  }
  if (!external && typeof MutationObserver !== 'undefined') {
    const observer = new MutationObserver(() => { if (dragging()) center(); wake(); });
    observer.observe(page, { attributes: true, attributeFilter: ['data-active', 'inert', 'style'] });
    if (gallery) observer.observe(gallery, { attributes: true, attributeFilter: ['inert', 'hidden', 'data-away', 'data-session-hold'] });
    observer.observe(doc.documentElement, { attributes: true, attributeFilter: ['data-animation-paused', 'data-bdrag'] }); cleanup.push(() => observer.disconnect());
  }
  if (!external && typeof IntersectionObserver !== 'undefined') {
    intersecting = false;
    const observer = new IntersectionObserver(entries => { for (const e of entries) if (e.target === page) intersecting = e.isIntersecting && e.boundingClientRect.width > 0 && e.boundingClientRect.height > 0; wake(); });
    observer.observe(page); cleanup.push(() => observer.disconnect());
  }
  if (!external && typeof ResizeObserver !== 'undefined') {
    const observer = new ResizeObserver(entries => {
      for (const entry of entries) if (entry.target === host) {
        const box = entry.borderBoxSize?.[0];
        rawW = box?.inlineSize ?? entry.contentRect.width; width = Math.max(1, rawW);
        rawH = box?.blockSize ?? entry.contentRect.height; height = Math.max(1, rawH);
      }
      scheduleTierCheck(); activity(); wake(true);
    });
    observer.observe(host); cleanup.push(() => observer.disconnect());
  }
  if (!external && win) listen(win, 'resize', () => {
    const r = host.getBoundingClientRect(); rawW = r.width; rawH = r.height; width = Math.max(1, rawW); height = Math.max(1, rawH); scheduleTierCheck(); activity(); wake(true);
  });
  if (options.shaderPack) void packs.setShaderPack(options.shaderPack);
  initialize(); return handle;
}
