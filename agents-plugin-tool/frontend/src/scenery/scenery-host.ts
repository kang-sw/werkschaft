import type { GroundRegistry } from './ground-registry.ts';
import { canvasFrameCost } from '../shader-pack/canvas-frame-cost.ts';
import { mountSceneryRenderer, SCENERY_GL_FLAGS } from './scenery-renderer.ts';
import type { SceneryRendererHandle } from './scenery-renderer.ts';
import type { SceneryMountOptions, SceneryHostHandle, WeatherStatePayload } from './types.ts';
import { overlayYieldFor } from '../lib/overlay-yield.ts';

export interface HostOptions extends SceneryMountOptions {
  registry?: GroundRegistry;
  glFactory?: (canvas: HTMLCanvasElement, flags: WebGLContextAttributes) => WebGL2RenderingContext | null;
  now?: () => Date;
  raf?: (callback: FrameRequestCallback) => number;
  cancelRaf?: (id: number) => void;
  setTimeout?: (callback: () => void, delay: number) => number;
  clearTimeout?: (id: number) => void;
}
/** A replacement renderer inherits the user's reseed independently of weather overrides. */
export interface MainHostOptions extends HostOptions {
  initialUserSeed?: number;
}
const mounts = new Set<SceneryHostHandle>();
let retained: WeatherStatePayload | null = null;
export function applyWeatherState(payload: WeatherStatePayload | null): void {
  retained = payload === null ? null : { ...payload };
  for (const host of mounts) host.applyWeatherState(retained);
}
/** Copy of the broadcast weather override new mounts start from. */
export function retainedWeatherState(): WeatherStatePayload | null {
  return retained === null ? null : { ...retained };
}
/** Main-thread DOM wrapper: an HTMLCanvasElement surface plus DOM observers driving the renderer core. */
export function mount(options: MainHostOptions): SceneryHostHandle {
  const host = options.host, doc = host.ownerDocument, win = doc.defaultView;
  const overlayYield = overlayYieldFor(win);
  const created = host.tagName !== 'CANVAS' && !host.querySelector('canvas');
  const canvas = (host.tagName === 'CANVAS' ? host : host.querySelector('canvas') ?? doc.createElement('canvas')) as HTMLCanvasElement;
  if (created) { canvas.className = 'gl-scenery-canvas'; canvas.setAttribute('aria-hidden', 'true'); host.appendChild(canvas); }
  const external = !!options.externalPresentation;
  const page = external ? host : host.closest?.('.gal-plus') as HTMLElement ?? host;
  const gallery = external ? null : page.closest?.('#bgal') as HTMLElement | null;
  const raf = options.raf ?? win?.requestAnimationFrame?.bind(win);
  const cancel = options.cancelRaf ?? win?.cancelAnimationFrame?.bind(win);
  const setTimer = options.setTimeout ?? win?.setTimeout?.bind(win) ?? globalThis.setTimeout;
  const cancelTimer = options.clearTimeout ?? win?.clearTimeout?.bind(win) ?? globalThis.clearTimeout;
  const mql = win?.matchMedia?.('(prefers-reduced-motion: reduce)') ?? null;
  let reduced = options.reduced ?? mql?.matches ?? false;
  let renderer!: SceneryRendererHandle;
  let pointerAttached = false;
  const center = () => renderer.centerPointer();
  const domDragging = () => doc.documentElement.hasAttribute('data-bdrag');
  const pointerMove = (event: Event) => {
    if (!renderer.acceptsPointer()) { center(); return; }
    const r = page.getBoundingClientRect(), e = event as PointerEvent;
    if (r.width <= 0 || r.height <= 0) return;
    renderer.setPointer((e.clientX - r.left) / r.width * 2 - 1, 1 - (e.clientY - r.top) / r.height * 2);
  };
  function detachPointer() {
    if (!pointerAttached) return;
    page.removeEventListener('pointermove', pointerMove);
    page.removeEventListener('pointerleave', center);
    win?.removeEventListener?.('blur', center);
    pointerAttached = false;
  }
  function syncPointer() {
    if (external || reduced) detachPointer();
    else if (!pointerAttached) {
      page.addEventListener('pointermove', pointerMove);
      page.addEventListener('pointerleave', center);
      win?.addEventListener?.('blur', center);
      pointerAttached = true;
    }
  }
  const rect = external ? null : host.getBoundingClientRect?.();
  let intersecting = !rect || rect.width > 0 && rect.height > 0;
  let gl: WebGL2RenderingContext | null = null;
  try {
    const flags: WebGLContextAttributes = { ...SCENERY_GL_FLAGS };
    gl = options.glFactory ? options.glFactory(canvas, flags) : canvas.getContext('webgl2', flags);
  } catch { /* Context acquisition can throw when hardware acceleration is unavailable. */ }
  const frameCost = canvasFrameCost(canvas);
  Object.defineProperty(canvas, '__wsSceneryStats', { configurable: true, get: () => renderer.getStats() });
  const targets: Element[] = host === canvas ? [canvas] : [host, canvas];
  function writeAttribute(target: Element, key: string, value: string) {
    if (target.getAttribute?.(key) !== value) target.setAttribute?.(key, value);
  }
  function domAllowed() {
    const off = page.style?.getPropertyValue('--gal-off').trim();
    const inert = (el: HTMLElement) => el.hasAttribute('inert') || el.inert;
    return !doc.documentElement?.hasAttribute('data-animation-paused') && intersecting &&
      (!page.classList.contains('gal-plus') || page.hasAttribute('data-active') && !inert(page) && (!off || /^(0|0px|0%)$/.test(off))) &&
      (!gallery || !inert(gallery) && !['hidden', 'data-away', 'data-session-hold'].some(a => gallery.hasAttribute(a)));
  }
  const cleanup: (() => void)[] = [];
  function listen(target: EventTarget, name: string, fn: EventListener) { target.addEventListener(name, fn); cleanup.push(() => target.removeEventListener(name, fn)); }
  // Runs before context validation; DOM wiring happens only once a context exists.
  function attach(handle: SceneryRendererHandle) {
    renderer = handle;
    if (!gl) return;
    mounts.add(handle);
    syncPointer(); cleanup.push(detachPointer);
    if (!external) for (const target of new Set([host, page])) for (const name of ['pointermove', 'pointerdown', 'wheel', 'keydown']) listen(target, name, handle.userActivity);
    listen(doc, 'visibilitychange', () => handle.wake()); listen(doc, 'ws-page-visibility', () => handle.wake());
    if (mql) {
      const onMotion = (e?: MediaQueryListEvent) => { reduced = e ? !!e.matches : !!mql.matches; syncPointer(); handle.setReducedMotion(reduced); };
      if (typeof mql.addEventListener === 'function') { mql.addEventListener('change', onMotion); cleanup.push(() => mql.removeEventListener('change', onMotion)); }
      else if (typeof mql.addListener === 'function') { mql.addListener(onMotion); cleanup.push(() => mql.removeListener(onMotion)); }
    }
    if (!external && typeof MutationObserver !== 'undefined') {
      const observer = new MutationObserver(() => { if (domDragging()) center(); handle.wake(); });
      observer.observe(page, { attributes: true, attributeFilter: ['data-active', 'inert', 'style'] });
      if (gallery) observer.observe(gallery, { attributes: true, attributeFilter: ['inert', 'hidden', 'data-away', 'data-session-hold'] });
      observer.observe(doc.documentElement, { attributes: true, attributeFilter: ['data-animation-paused', 'data-bdrag'] }); cleanup.push(() => observer.disconnect());
    }
    if (!external && typeof IntersectionObserver !== 'undefined') {
      intersecting = false;
      const observer = new IntersectionObserver(entries => { for (const e of entries) if (e.target === page) intersecting = e.isIntersecting && e.boundingClientRect.width > 0 && e.boundingClientRect.height > 0; handle.wake(); });
      observer.observe(page); cleanup.push(() => observer.disconnect());
    }
    if (!external && typeof ResizeObserver !== 'undefined') {
      const observer = new ResizeObserver(entries => {
        let width: number | undefined, height: number | undefined;
        for (const entry of entries) if (entry.target === host) {
          const box = entry.borderBoxSize?.[0];
          width = box?.inlineSize ?? entry.contentRect.width;
          height = box?.blockSize ?? entry.contentRect.height;
        }
        handle.setSize(width, height);
      });
      observer.observe(host); cleanup.push(() => observer.disconnect());
    }
    if (!external && win) listen(win, 'resize', () => {
      const r = host.getBoundingClientRect(); handle.setSize(r.width, r.height);
    });
  }
  return mountSceneryRenderer({
    stageSky: !!options.asyncInit,
    canvas, gl, external, raf, cancelRaf: cancel, setTimeout: setTimer, clearTimeout: cancelTimer,
    devicePixelRatio: () => win?.devicePixelRatio || 1,
    documentHidden: () => !!doc.hidden,
    reducedMotion: reduced,
    initialSize: rect ? { width: rect.width, height: rect.height } : undefined,
    domAllowed,
    domDragging,
    setAttributes(values) {
      for (const target of targets) {
        writeAttribute(target, 'data-scenery-seed', values.seed);
        writeAttribute(target, 'data-scenery-archetype', values.archetype);
      }
    },
    frameCost,
    attach,
    onDispose() {
      mounts.delete(renderer);
      for (const fn of cleanup) fn(); cleanup.length = 0;
      if (created) canvas.remove();
    },
  }, {
    registry: options.registry, now: options.now, yieldTask: options.yieldTask, isIdle: options.isIdle,
    overlayYield,
    idleAfterMs: options.idleAfterMs, groundId: options.groundId, shaderPack: options.shaderPack,
    asyncInit: options.asyncInit, weather: retained, initialUserSeed: options.initialUserSeed,
    onReady: options.onReady, onContextLost: options.onContextLost, onContextRestored: options.onContextRestored,
    onInitStage: options.onInitStage, onFallback: options.onFallback,
  });
}
