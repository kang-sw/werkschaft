import { createSkyBase } from './sky-base.ts';
import { buildCamera, clamp, DEG, dampAngle } from './math-utils.ts';
import { defaultGroundRegistry, DEFAULT_GROUND_ID } from './ground-registry.ts';
import type { GroundRegistry } from './ground-registry.ts';
import { evaluateRuntimeBlend } from './runtime-blend.ts';
import { resolveArchetype } from './sky-presets.ts';
import type { SceneryMountOptions, SceneryHostHandle, SceneryHostStats, WeatherStatePayload } from './types.ts';

export interface HostOptions extends SceneryMountOptions {
  registry?: GroundRegistry;
  glFactory?: (canvas: HTMLCanvasElement, flags: WebGLContextAttributes) => WebGL2RenderingContext | null;
  now?: () => Date;
  raf?: (callback: FrameRequestCallback) => number;
  cancelRaf?: (id: number) => void;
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
  const page = host.closest?.('.gal-plus') as HTMLElement ?? host;
  const gallery = page.closest?.('#bgal') as HTMLElement | null;
  const now = options.now ?? (() => new Date());
  const raf = options.raf ?? win?.requestAnimationFrame?.bind(win);
  const cancel = options.cancelRaf ?? win?.cancelAnimationFrame?.bind(win);
  const mql = win?.matchMedia?.('(prefers-reduced-motion: reduce)') ?? null;
  let reduced = options.reduced ?? mql?.matches ?? false;
  let yaw = 0, pitch = 0, targetYaw = 0, targetPitch = 0;
  let pointerAttached = false;
  const center = () => { targetYaw = 0; targetPitch = 0; };
  const dragging = () => doc.documentElement.hasAttribute('data-bdrag');
  const pointerMove = (event: Event) => {
    if (reduced || !visible() || dragging()) { center(); return; }
    const r = page.getBoundingClientRect(), e = event as PointerEvent;
    if (r.width <= 0 || r.height <= 0) return;
    targetYaw = clamp((e.clientX - r.left) / r.width * 2 - 1, -1, 1) * 3 * DEG;
    targetPitch = clamp(1 - (e.clientY - r.top) / r.height * 2, -1, 1) * 1.8 * DEG;
  };
  function detachPointer() {
    page.removeEventListener('pointermove', pointerMove);
    page.removeEventListener('pointerleave', center);
    win?.removeEventListener?.('blur', center);
    pointerAttached = false;
  }
  function syncPointer() {
    if (reduced) { detachPointer(); center(); yaw = 0; pitch = 0; }
    else if (!pointerAttached) {
      page.addEventListener('pointermove', pointerMove);
      page.addEventListener('pointerleave', center);
      win?.addEventListener?.('blur', center);
      pointerAttached = true;
    }
  }
  let started = false;
  let clock = 0, lastActivityMs = 0, idle = false, lastSlot = -1, lastMode = 0;
  const activity = () => { lastActivityMs = clock; idle = false; lastSlot = -1; wake(); };
  let active = true, disposed = false, lost = false, pending: number | null = null;
  let override = retained === null ? null : { ...retained }, userSeed: number | undefined;
  let weatherDirty = true, appliedSeed: number | undefined;
  let frames = 0, elapsed = 0, previous: number | null = null, visibleBefore = false;
  const rect = host.getBoundingClientRect?.();
  let width = Math.max(1, rect?.width ?? 1), height = Math.max(1, rect?.height ?? 1);
  let intersecting = !rect || rect.width > 0 && rect.height > 0;
  let gl: WebGL2RenderingContext | null = null;
  try {
    const flags: WebGLContextAttributes = { alpha: false, antialias: true, depth: true, stencil: false, powerPreference: 'low-power', preserveDrawingBuffer: false };
    gl = options.glFactory ? options.glFactory(canvas, flags) : canvas.getContext('webgl2', flags);
  } catch { /* Context acquisition can throw when hardware acceleration is unavailable. */ }
  let sky: ReturnType<typeof createSkyBase> | undefined;
  let ground: ReturnType<GroundRegistry['create']> | undefined;
  const cleanup: (() => void)[] = [];
  function stop() {
    if (pending !== null) cancel?.(pending);
    pending = null; previous = null; lastSlot = -1;
  }
  function schedule() {
    if (pending !== null) return;
    pending = raf?.(tick) ?? null;
  }

  function visible() {
    const off = page.style?.getPropertyValue('--gal-off').trim();
    const inert = (el: HTMLElement) => el.hasAttribute('inert') || el.inert;
    return active && !disposed && !lost && !!gl && !doc.hidden && !doc.documentElement?.hasAttribute('data-animation-paused') && intersecting &&
      (!page.classList.contains('gal-plus') || page.hasAttribute('data-active') && !inert(page) && (!off || /^(0|0px|0%)$/.test(off))) &&
      (!gallery || !inert(gallery) && !['hidden', 'data-away', 'data-session-hold'].some(a => gallery.hasAttribute(a)));
  }
  function state() { return evaluateRuntimeBlend(now(), elapsed, override, userSeed); }
  function attributes() {
    const s = state();
    const values = { 'data-scenery-seed': String(s.seed), 'data-scenery-archetype': resolveArchetype(s.seed, s.archetype, s.weatherState.weather ?? 'partly_cloudy') };
    for (const [key, value] of Object.entries(values)) if (canvas.getAttribute(key) !== value) canvas.setAttribute(key, value);
  }
  function getStats(): SceneryHostStats {
    const s = state();
    return { frames, fpsMode: visible() && !reduced ? (idle ? 6 : 30) : 0, idle, seed: s.seed,
      archetype: resolveArchetype(s.seed, s.archetype, s.weatherState.weather ?? 'partly_cloudy'), width, height };
  }
  Object.defineProperty(canvas, '__wsSceneryStats', { configurable: true, get: getStats });

  function initialize(): boolean {
    if (!gl) return false;
    weatherDirty = true;
    try {
      sky = createSkyBase(gl); ground = (options.registry ?? defaultGroundRegistry).create(options.groundId ?? DEFAULT_GROUND_ID, gl);
      ground.setQuality('balanced');
      return true;
    } catch {
      ground?.dispose(); ground = undefined; sky?.dispose(); sky = undefined;
      handle.dispose(); options.onFallback?.('webgl2-init-failed');
      return false;
    }
  }
  function render(dt: number) {
    if (!gl || !sky || !ground) return;
    let dpr = Math.min(win?.devicePixelRatio || 1, 1.25);
    dpr *= Math.min(1, Math.sqrt(2_100_000 / (width * height * dpr * dpr)));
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
    const base = ground.getCameraDefaults();
    const camera = buildCamera({ ...base, yaw: (base.yaw ?? 0) + yaw, pitch: (base.pitch ?? 0) + pitch, eye: [base.eye[0], base.eye[1] + (reduced ? 0 : Math.sin(elapsed * .42) * .025), base.eye[2]], width: canvas.width, height: canvas.height, near: .35, far: 20000 });
    gl.bindFramebuffer(gl.FRAMEBUFFER, null); gl.viewport(0, 0, canvas.width, canvas.height);
    gl.clearColor(.05, .07, .11, 1); gl.clearDepth(1); gl.depthMask(true); gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT);
    ground.resize?.(canvas.width, canvas.height); ground.update?.(elapsed, dt, sky.getEnvironmentState());
    ground.render(camera, sky); sky.drawSkyBackdrop(camera); sky.drawPrecipitation(camera, true);
    frames++; attributes();
  }
  function tick(time: number) {
    pending = null;
    if (!visible() || reduced) { visibleBefore = visible(); stop(); return; }
    if (!started) { started = true; lastActivityMs = time; }
    clock = time;
    const env = sky?.getEnvironmentFrame();
    const held = Math.abs(targetYaw - yaw) > 1e-4 || Math.abs(targetPitch - pitch) > 1e-4 || sky?.isTransitioning() ||
      !!(env?.precipEnabled && env.precipType > 0 && env.precipIntensity > .01);
    idle = !held && (options.isIdle ? options.isIdle() : time - lastActivityMs >= (options.idleAfterMs ?? 5000));
    const mode = idle ? 6 : 30, slot = Math.floor(time * mode / 1000 + 1e-7);
    if (mode !== lastMode || slot !== lastSlot) {
      const dt = previous === null ? 0 : Math.min(.2, Math.max(0, (time - previous) / 1000)); previous = time;
      lastMode = mode; lastSlot = slot; render(dt);
    }
    schedule();
  }

  function wake(force = false) {
    const v = visible();
    if (!v) stop();
    else if (reduced) { stop(); if (!visibleBefore || force || frames === 0) render(0); }
    else if (pending === null) pending = raf?.(tick) ?? null;
    visibleBefore = v;
  }
  const handle: SceneryHostHandle = {
    getStats,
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
      if (disposed) return; disposed = true; mounts.delete(handle); stop();
      for (const fn of cleanup) fn(); cleanup.length = 0;
      ground?.dispose(); ground = undefined; sky?.dispose(); sky = undefined;
      gl?.getExtension('WEBGL_lose_context')?.loseContext(); gl = null; if (created) canvas.remove();
    },
  };
  if (!gl) { options.onFallback?.('webgl2-unavailable'); return handle; }
  if (!initialize()) return handle;
  mounts.add(handle);
  syncPointer(); cleanup.push(detachPointer);
  function listen(target: EventTarget, name: string, fn: EventListener) { target.addEventListener(name, fn); cleanup.push(() => target.removeEventListener(name, fn)); }
  for (const target of new Set([host, page])) for (const name of ['pointermove', 'pointerdown', 'wheel', 'keydown']) listen(target, name, activity);
  listen(doc, 'visibilitychange', () => wake()); listen(doc, 'ws-page-visibility', () => wake());
  listen(canvas, 'webglcontextlost', e => { e.preventDefault(); lost = true; stop(); ground?.onContextLost?.(); options.onFallback?.('webglcontextlost'); });
  listen(canvas, 'webglcontextrestored', () => {
    if (disposed) return;
    ground?.dispose(); ground = undefined; sky?.dispose(); sky = undefined; lost = false;
    if (!initialize()) return;
    visibleBefore = false; wake();
  });
  if (mql) {
    const onMotion = (e?: MediaQueryListEvent) => { reduced = e ? !!e.matches : !!mql.matches; syncPointer(); wake(true); };
    if (typeof mql.addEventListener === 'function') { mql.addEventListener('change', onMotion); cleanup.push(() => mql.removeEventListener('change', onMotion)); }
    else if (typeof mql.addListener === 'function') { mql.addListener(onMotion); cleanup.push(() => mql.removeListener(onMotion)); }
  }
  if (typeof MutationObserver !== 'undefined') {
    const observer = new MutationObserver(() => { if (dragging()) center(); wake(); });
    observer.observe(page, { attributes: true, attributeFilter: ['data-active', 'inert', 'style'] });
    if (gallery) observer.observe(gallery, { attributes: true, attributeFilter: ['inert', 'hidden', 'data-away', 'data-session-hold'] });
    observer.observe(doc.documentElement, { attributes: true, attributeFilter: ['data-animation-paused', 'data-bdrag'] }); cleanup.push(() => observer.disconnect());
  }
  if (typeof IntersectionObserver !== 'undefined') {
    intersecting = false;
    const observer = new IntersectionObserver(entries => { for (const e of entries) if (e.target === page) intersecting = e.isIntersecting && e.boundingClientRect.width > 0 && e.boundingClientRect.height > 0; wake(); });
    observer.observe(page); cleanup.push(() => observer.disconnect());
  }
  if (typeof ResizeObserver !== 'undefined') {
    const observer = new ResizeObserver(entries => {
      for (const entry of entries) if (entry.target === host) {
        const box = entry.borderBoxSize?.[0];
        width = Math.max(1, box?.inlineSize ?? entry.contentRect.width);
        height = Math.max(1, box?.blockSize ?? entry.contentRect.height);
      }
      activity(); wake(true);
    });
    observer.observe(host); cleanup.push(() => observer.disconnect());
  } else if (win) listen(win, 'resize', () => {
    const r = host.getBoundingClientRect(); width = Math.max(1, r.width); height = Math.max(1, r.height); activity(); wake(true);
  });
  attributes(); wake(); return handle;
}
