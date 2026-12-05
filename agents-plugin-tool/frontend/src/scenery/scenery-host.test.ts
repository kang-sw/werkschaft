import test from 'node:test';
import assert from 'node:assert/strict';
import { mount, applyWeatherState } from '../gallery-scenery.ts';
import { evaluateRuntimeBlend } from './runtime-blend.ts';
import { createGroundRegistry } from './ground-registry.ts';
import { buildCamera, dampAngle, DEG } from './math-utils.ts';
import type { SkyCameraState, EnvironmentState, GroundAdapter } from './types.ts';
function fakeGL() {
  const enums = new Map<string, number>();
  const listeners = new Map<string, EventListener>();
  const canvas = {
    addEventListener(name: string, fn: EventListener) { listeners.set(name, fn); },
    removeEventListener(name: string) { listeners.delete(name); },
  };
  const gl = new Proxy({ canvas } as unknown as WebGL2RenderingContext, {
    get(target, key: string) {
      if (key === 'canvas') return target.canvas;
      if (/^[A-Z_0-9]+$/.test(key)) {
        if (!enums.has(key)) enums.set(key, enums.size + 1);
        return enums.get(key);
      }
      if (key === 'isContextLost' || key === 'isEnabled') return () => false;
      if (key === 'getParameter') return (p: number) =>
        p === enums.get('VIEWPORT') || p === enums.get('SCISSOR_BOX') ? [0, 0, 800, 600] :
        p === enums.get('COLOR_WRITEMASK') ? [true, true, true, true] : 0;
      if (key === 'getProgramParameter') return (_p: unknown, k: number) => k === enums.get('ACTIVE_UNIFORMS') ? 0 : true;
      if (key === 'getShaderParameter') return () => true;
      if (key === 'checkFramebufferStatus') return () => enums.get('FRAMEBUFFER_COMPLETE');
      if (key.startsWith('create')) return () => ({});
      if (key === 'getUniformLocation') return () => null;
      return () => undefined;
    },
  });
  // Populate the comparison constant before the first framebuffer check.
  void gl.FRAMEBUFFER_COMPLETE;
  return { gl, listeners };
}


class Element extends EventTarget {
  tagName = 'CANVAS';
  attrs = new Map<string, string>();
  classList = { contains: (name: string) => name === 'gal-plus' };
  style = { getPropertyValue: (_: string) => this.attrs.get('off') ?? '' };
  inert = false;
  width = 800; height = 600;
  ownerDocument!: Document;
  parent: Element | null = null;
  setAttribute(k: string, v: string) { this.attrs.set(k, v); }
  getAttribute(k: string) { return this.attrs.get(k) ?? null; }
  hasAttribute(k: string) { return this.attrs.has(k); }
  querySelector() { return null; }
  closest(selector: string) { return selector === '#bgal' ? this.parent : this; }
  getBoundingClientRect() { return { left: 10, top: 20, width: this.width, height: this.height }; }
  remove() {}
}
function fixture(reduced = false) {
  const root = new Element(), canvas = new Element(), gallery = new Element();
  canvas.parent = gallery; canvas.setAttribute('data-active', '');
  const timers = new Map<number, () => void>();
  let timerSerial = 0;
  const view = Object.assign(new EventTarget(), {
    setTimeout(fn: () => void, delay: number) {
      assert.ok(delay >= 30 && delay <= 1000 / 30);
      timers.set(++timerSerial, fn); return timerSerial;
    },
    clearTimeout(id: number) { timers.delete(id); },
  });
  const doc = Object.assign(new EventTarget(), { hidden: false, defaultView: view, documentElement: root });
  canvas.ownerDocument = doc as unknown as Document;
  const pending = new Map<number, FrameRequestCallback>(); let serial = 0, losses = 0, draws = 0, disposed = 0;
  const { gl } = fakeGL();
  const wrapped = new Proxy(gl, { get(t, k) {
    if (k === 'canvas') return canvas;
    if (k === 'getExtension') return () => ({ loseContext() { losses++; } });
    return Reflect.get(t, k);
  } });
  let skyHandle!: { isTransitioning(): boolean; getEnvironmentFrame(): Readonly<EnvironmentState> };
  let environment: EnvironmentState | undefined;
  let camera: SkyCameraState;
  const registry = createGroundRegistry({ meadow: () => ({
    id: 'meadow', getCameraDefaults: () => ({ eye: [0, 2, 0], yaw: 0, pitch: 0, fovYDeg: 50 }),
    setQuality() {}, getGrassCount: () => 0,
    render(_camera, sky) { camera = _camera; skyHandle = sky as unknown as typeof skyHandle; environment = sky.getEnvironmentState(); draws++; return { drawCalls: 0, grassInstances: 0 }; }, dispose() { disposed++; },
  } as GroundAdapter) });
  const reasons: string[] = [];
  const options = { host: canvas as unknown as HTMLElement, reduced, registry,
    glFactory: () => wrapped, now: () => new Date(2024, 6, 15, 12),
    raf(fn: FrameRequestCallback) { pending.set(++serial, fn); return serial; },
    cancelRaf(id: number) { pending.delete(id); }, onFallback: (s: string) => reasons.push(s) };
  return { canvas, gallery, root, doc, options, pending: { get size() { return pending.size + timers.size; } }, rafs: pending, timers, reasons,
    get sky() { return skyHandle; },
    get camera() { return camera!; },
    get environment() { return environment!; },
    timeout() { const entries = [...timers]; timers.clear(); for (const [, fn] of entries) fn(); },
    get draws() { return draws; }, get losses() { return losses; }, get disposed() { return disposed; },
    frame(time = 100) { const waiting = [...timers]; timers.clear(); for (const [, fn] of waiting) fn(); const entries = [...pending]; pending.clear(); for (const [, fn] of entries) fn(time); },
    notify() { doc.dispatchEvent(new Event('ws-page-visibility')); } };
}
test('visibility gates stop scheduling and resume only when every condition holds', () => {
  const f = fixture(); f.doc.hidden = true;
  const h = mount(f.options); assert.equal(f.pending.size, 0);
  f.doc.hidden = false; f.notify(); assert.equal(f.pending.size, 1); f.frame(); assert.equal(f.draws, 1);
  const gates: [Element, string][] = [[f.root, 'data-animation-paused'], [f.gallery, 'data-session-hold'], [f.gallery, 'inert'], [f.gallery, 'hidden'], [f.gallery, 'data-away'], [f.canvas, 'inert'], [f.canvas, 'off']];
  for (const [el, key] of gates) {
    el.setAttribute(key, key === 'off' ? '100%' : ''); f.notify(); assert.equal(f.pending.size, 0, key);
    el.attrs.delete(key); f.notify(); assert.equal(f.pending.size, 1, key);
  }
  f.canvas.attrs.delete('data-active'); f.notify(); assert.equal(f.pending.size, 0);
  f.canvas.setAttribute('data-active', ''); f.notify(); h.setActive(false); assert.equal(f.pending.size, 0);
  h.setActive(true); assert.equal(f.pending.size, 1); h.dispose(); h.dispose();
  assert.equal(f.pending.size, 0); assert.equal(f.losses, 1); assert.equal(f.disposed, 1);
  f.notify(); assert.equal(f.pending.size, 0);
});
test('reduced motion renders once per visibility transition or explicit change and reseed changes archetype', () => {
  applyWeatherState(null); const f = fixture(true), h = mount(f.options);
  assert.equal(f.draws, 1); assert.equal(f.pending.size, 0); f.notify(); assert.equal(f.draws, 1);
  const seed = f.canvas.attrs.get('data-scenery-seed'), arch = f.canvas.attrs.get('data-scenery-archetype');
  const next = h.reseed(); assert.notEqual(String(next), seed); assert.notEqual(f.canvas.attrs.get('data-scenery-archetype'), arch);
  assert.equal(f.draws, 2); h.applyWeatherState({ weather: 'rain' }); assert.equal(f.draws, 3);
  h.applyWeatherState(null); assert.equal(f.canvas.attrs.get('data-scenery-seed'), String(next));
  h.dispose();
});
test('global overrides retain before mounting, fan out, replace fields and reset user seeds', () => {
  applyWeatherState({ seed: 77, archetype: 'mega_anvil', weather: 'snow' });
  const a = fixture(true), b = fixture(true); const ha = mount(a.options), hb = mount(b.options);
  for (const f of [a, b]) { assert.equal(f.canvas.attrs.get('data-scenery-seed'), '77'); assert.equal(f.canvas.attrs.get('data-scenery-archetype'), 'mega_anvil'); }
  applyWeatherState({ weather: 'rain' });
  for (const f of [a, b]) assert.equal(f.canvas.attrs.get('data-scenery-seed'), '20240715');
  const seed = ha.reseed(); applyWeatherState(null); assert.equal(a.canvas.attrs.get('data-scenery-seed'), String(seed));
  ha.dispose(); hb.dispose(); applyWeatherState({ seed: 123 });
  const c = fixture(true), hc = mount(c.options); assert.equal(c.canvas.attrs.get('data-scenery-seed'), '123'); hc.dispose(); applyWeatherState(null);
});
test('unavailable and lost contexts fall back safely', () => {
  for (const glFactory of [() => null, () => { throw new Error('unavailable'); }]) {
    const f = fixture(); const h = mount({ ...f.options, glFactory });
    assert.deepEqual(f.reasons, ['webgl2-unavailable']); assert.equal(f.pending.size, 0);
    h.setActive(false); h.reseed(); h.applyWeatherState(null); h.dispose();
  }
  const f = fixture(), h = mount(f.options), event = new Event('webglcontextlost', { cancelable: true });
  f.canvas.dispatchEvent(event); assert.ok(event.defaultPrevented); assert.deepEqual(f.reasons, ['webglcontextlost']); assert.equal(f.pending.size, 0);
  h.dispose();
});

test('observers gate intersection, wake on mutation/resize and disconnect on disposal', (t) => {
  let mutation!: () => void, intersection!: (entries: unknown[]) => void, resize!: (entries: unknown[]) => void;
  const observed: unknown[] = []; let disconnected = 0;
  class Mutation {
    constructor(fn: () => void) { mutation = fn; }
    observe(target: unknown) { observed.push(target); }
    disconnect() { disconnected++; }
  }
  class Intersection {
    constructor(fn: (entries: unknown[]) => void) { intersection = fn; }
    observe(target: unknown) { observed.push(target); }
    disconnect() { disconnected++; }
  }
  class Resize {
    constructor(fn: (entries: unknown[]) => void) { resize = fn; }
    observe(target: unknown) { observed.push(target); }
    disconnect() { disconnected++; }
  }
  for (const [name, value] of Object.entries({ MutationObserver: Mutation, IntersectionObserver: Intersection, ResizeObserver: Resize })) {
    const previous = Object.getOwnPropertyDescriptor(globalThis, name);
    Object.defineProperty(globalThis, name, { configurable: true, value });
    t.after(() => { if (previous) Object.defineProperty(globalThis, name, previous); else Reflect.deleteProperty(globalThis, name); });
  }
  const f = fixture(), h = mount(f.options);
  assert.equal(f.pending.size, 0);
  const report = (visible: boolean, width = 800) => intersection([{ target: f.canvas, isIntersecting: visible, boundingClientRect: { width, height: 600 } }]);
  report(true, 0); assert.equal(f.pending.size, 0);
  report(true); assert.equal(f.pending.size, 1);
  report(false); assert.equal(f.pending.size, 0);
  report(true); f.gallery.inert = true; mutation(); assert.equal(f.pending.size, 0);
  f.gallery.inert = false; mutation(); assert.equal(f.pending.size, 1);
  resize([]); assert.equal(f.pending.size, 1);
  assert.ok(observed.includes(f.root)); assert.ok(observed.includes(f.gallery));
  h.dispose(); assert.equal(disconnected, 3); assert.equal(f.pending.size, 0);
  mutation(); resize([]); report(true); assert.equal(f.pending.size, 0);
});

test('init failures dispose partial resources, lose context, trigger fallback and leak no rAF', () => {
  const f = fixture();
  const brokenRegistry = createGroundRegistry({ meadow: () => { throw new Error('ground boom'); } });
  const h = mount({ ...f.options, registry: brokenRegistry });
  assert.deepEqual(f.reasons, ['webgl2-init-failed']);
  assert.equal(f.losses, 1);
  assert.equal(f.pending.size, 0);
  f.notify();
  assert.equal(f.pending.size, 0);
  h.dispose();
  assert.equal(f.losses, 1);

  const f2 = fixture();
  let shaders = 0;
  const badShaderGl = new Proxy(f2.options.glFactory(), {
    get(target, key) {
      if (key === 'getShaderParameter') return () => (++shaders === 1 ? false : true);
      if (key === 'getShaderInfoLog') return () => 'compile error';
      return Reflect.get(target, key);
    },
  });
  const h2 = mount({ ...f2.options, glFactory: () => badShaderGl });
  assert.deepEqual(f2.reasons, ['webgl2-init-failed']);
  assert.equal(f2.losses, 1);
  assert.equal(f2.pending.size, 0);
  h2.dispose();
});

test('live prefers-reduced-motion changes stop continuous rAF, resume when cleared and clean up listener', () => {
  const f = fixture(false);
  const mqlListeners = new Set<(e: MediaQueryListEvent) => void>();
  const mql = {
    matches: false,
    addEventListener(_t: string, fn: (e: MediaQueryListEvent) => void) { mqlListeners.add(fn); },
    removeEventListener(_t: string, fn: (e: MediaQueryListEvent) => void) { mqlListeners.delete(fn); },
  };
  (f.doc as unknown as { defaultView: unknown }).defaultView = Object.assign(f.doc.defaultView, { matchMedia: () => mql });
  const h = mount(f.options);
  assert.equal(mqlListeners.size, 1);
  assert.equal(f.pending.size, 1);
  f.frame();
  assert.equal(f.draws, 1);
  assert.equal(f.pending.size, 1);
  mql.matches = true;
  for (const fn of mqlListeners) fn({ matches: true } as MediaQueryListEvent);
  assert.equal(f.pending.size, 0);
  f.notify();
  assert.equal(f.pending.size, 0);
  assert.equal(f.draws, 2);
  mql.matches = false;
  for (const fn of mqlListeners) fn({ matches: false } as MediaQueryListEvent);
  assert.equal(f.pending.size, 1);
  f.frame();
  assert.equal(f.draws, 3);
  h.dispose();
  assert.equal(mqlListeners.size, 0);
});
test('gallery exports propagate astronomical state before mount, live fan-out and null reset', () => {
  const window = { sunriseHour: 11.5, sunsetHour: 12.5 };
  applyWeatherState(window);
  const a = fixture(true), b = fixture(true);
  const morning = new Date(2024, 6, 15, 8, 30);
  const ha = mount({ ...a.options, now: () => morning }), hb = mount({ ...b.options, now: () => morning });
  try {
    const expected = evaluateRuntimeBlend(morning, 0, window);
    for (const f of [a, b]) assert.equal(f.environment.nightFactor, expected.nightFactor);
    applyWeatherState({ sunriseHour: 4.5, sunsetHour: 21 });
    for (const f of [a, b]) assert.equal(f.environment.nightFactor, 0);
    ha.applyWeatherState(window);
    assert.equal(a.environment.nightFactor, expected.nightFactor);
    ha.applyWeatherState(null);
    assert.equal(a.environment.nightFactor, evaluateRuntimeBlend(morning, 0).nightFactor);
    applyWeatherState(null);
    for (const f of [a, b]) assert.equal(f.environment.nightFactor, evaluateRuntimeBlend(morning, 0).nightFactor);
  } finally { ha.dispose(); hb.dispose(); applyWeatherState(null); }
  const c = fixture(true), hc = mount({ ...c.options, now: () => morning });
  assert.equal(c.environment.nightFactor, evaluateRuntimeBlend(morning, 0).nightFactor);
  hc.dispose();
});

test('cadence keeps rAF alive and skips duplicate 30fps slots', () => {
  const f = fixture(), h = mount(f.options);
  f.frame(0); assert.equal(f.draws, 1);
  f.frame(16); assert.equal(f.draws, 1);
  f.frame(34); assert.equal(f.draws, 2);
  assert.equal(f.rafs.size, 1); assert.equal(f.timers.size, 0);
  f.doc.hidden = true; f.notify(); assert.equal(f.pending.size, 0);
  f.doc.hidden = false; f.notify(); f.frame(80); assert.equal(f.draws, 3);
  h.dispose(); assert.equal(f.pending.size, 0);
});

function move(f: ReturnType<typeof fixture>, nx: number, ny: number) {
  f.canvas.dispatchEvent(Object.assign(new Event('pointermove'), {
    clientX: 10 + (nx + 1) * 400, clientY: 20 + (1 - ny) * 300,
  }));
}
function settle(f: ReturnType<typeof fixture>, start = 0) {
  for (let i = 0; i < 40; i++) f.frame(start + i * 100);
}
test('pointer corners clamp both axes, with positive yaw right and positive pitch up', () => {
  const f = fixture(), h = mount(f.options); f.frame(0);
  for (const x of [-2, 2]) for (const y of [-2, 2]) {
    move(f, x, y); settle(f);
    assert.equal(f.camera.yaw, Math.sign(x) * 3 * DEG);
    assert.equal(f.camera.pitch, Math.sign(y) * 1.8 * DEG);
    const camera = buildCamera({ eye: [0, 0, 0], yaw: f.camera.yaw, pitch: f.camera.pitch });
    assert.equal(Math.sign(camera.forward[0]), Math.sign(x));
    assert.equal(Math.sign(camera.forward[1]), Math.sign(y));
  }
  h.dispose();
});
test('damping is exponential, time bounded, and snaps its settled tail', () => {
  const target = 3 * DEG;
  assert.equal(dampAngle(0, target, .1), target * (1 - Math.exp(-.5)));
  assert.ok(Math.abs(dampAngle(dampAngle(0, target, .05), target, .05) - dampAngle(0, target, .1)) < 1e-15);
  assert.equal(dampAngle(0, target, 100), dampAngle(0, target, .1));
  assert.equal(dampAngle(0, target, -1), 0);
  assert.equal(dampAngle(0, target, NaN), 0);
  assert.equal(dampAngle(target - 1e-6, target, .1), target);
});
test('leave, window blur and drag suppress input and ease to center without extra scheduling', () => {
  const f = fixture(), h = mount(f.options); f.frame(0);
  for (const reason of ['leave', 'blur', 'drag']) {
    move(f, 1, 1); settle(f); const before = f.camera.yaw;
    if (reason === 'leave') f.canvas.dispatchEvent(new Event('pointerleave'));
    if (reason === 'blur') f.doc.defaultView!.dispatchEvent(new Event('blur'));
    if (reason === 'drag') { f.root.setAttribute('data-bdrag', ''); move(f, -1, -1); }
    f.frame(4000);
    assert.ok(f.camera.yaw > 0 && f.camera.yaw < before);
    settle(f, 4100); assert.equal(f.camera.yaw, 0); assert.equal(f.camera.pitch, 0);
    f.root.attrs.delete('data-bdrag');
  }
  h.setActive(false); move(f, 1, 1); f.canvas.dispatchEvent(new Event('pointerleave'));
  assert.equal(f.pending.size, 0); h.dispose();
});
test('reduced motion attaches no parallax listeners and disposal removes every listener', () => {
  for (const reduced of [false, true]) {
    const f = fixture(reduced), attached = new Set<EventListenerOrEventListenerObject>();
    let pointerAdds = 0;
    for (const target of [f.canvas, f.doc, f.doc.defaultView!]) {
      const add = target.addEventListener.bind(target), remove = target.removeEventListener.bind(target);
      target.addEventListener = (name, fn, opts) => { if (fn) attached.add(fn); if (name === 'pointermove') pointerAdds++; add(name, fn, opts); };
      target.removeEventListener = (name, fn, opts) => { if (fn) attached.delete(fn); remove(name, fn, opts); };
    }
    const h = mount(f.options); f.frame(0); const initial = f.draws; move(f, 1, 1); settle(f);
    if (reduced) assert.equal(f.draws, initial);
    assert.equal(pointerAdds, reduced ? 1 : 2);
    if (reduced) { assert.equal(f.camera.yaw, 0); assert.equal(f.camera.pitch, 0); assert.equal(f.pending.size, 0); }
    h.dispose(); h.dispose(); assert.equal(attached.size, 0); assert.equal(f.pending.size, 0);
  }
});

test('cached sizing and stats render without layout reads or attribute mutations', (t) => {
  let resized!: ResizeObserverCallback, disconnected = false;
  const old = Object.getOwnPropertyDescriptor(globalThis, 'ResizeObserver');
  Object.defineProperty(globalThis, 'ResizeObserver', { configurable: true, value: class {
    constructor(fn: ResizeObserverCallback) { resized = fn; }
    observe() {} disconnect() { disconnected = true; }
  } });
  t.after(() => { if (old) Object.defineProperty(globalThis, 'ResizeObserver', old); else Reflect.deleteProperty(globalThis, 'ResizeObserver'); });
  const f = fixture(); let reads = 0, writes = 0;
  const rect = f.canvas.getBoundingClientRect.bind(f.canvas), attr = f.canvas.setAttribute.bind(f.canvas);
  f.canvas.getBoundingClientRect = () => { reads++; return rect(); };
  f.canvas.setAttribute = (k, v) => { writes++; attr(k, v); };
  const h = mount(f.options), initialWrites = writes;
  for (let i = 0; i < 10; i++) {
    f.frame(i * 34); assert.equal(h.getStats().frames, i + 1);
    assert.equal((f.canvas as unknown as { __wsSceneryStats: { frames: number } }).__wsSceneryStats.frames, i + 1);
  }
  assert.equal(reads, 1); assert.equal(writes, initialWrites);
  assert.equal(f.canvas.getAttribute('data-scenery-frames'), null);
  h.applyWeatherState({ seed: h.getStats().seed }); assert.equal(writes, initialWrites);
  h.reseed(); assert.ok(writes > initialWrites);
  const after = writes; h.applyWeatherState({ seed: h.getStats().seed }); assert.equal(writes, after);
  resized([{ target: f.canvas, contentRect: { width: 400, height: 300 } }] as unknown as ResizeObserverEntry[], {} as ResizeObserver);
  f.frame(400); assert.equal(h.getStats().width, 400); assert.equal(h.getStats().height, 300); assert.equal(reads, 1);
  resized([{ target: f.canvas, borderBoxSize: [{ inlineSize: 4000, blockSize: 3000 }] }] as unknown as ResizeObserverEntry[], {} as ResizeObserver);
  f.frame(450); assert.ok(f.canvas.width * f.canvas.height <= 2_100_000);
  h.dispose(); assert.equal(disconnected, true); assert.equal(h.getStats().fpsMode, 0);
});
test('idle slots downshift after five seconds and activity wakes immediately', () => {
  const f = fixture(), h = mount(f.options); f.frame(0);
  f.sky.isTransitioning = () => false;
  for (const time of [4999, 5000]) { f.frame(time); assert.equal(h.getStats().fpsMode, time < 5000 ? 30 : 6); }
  const count = h.getStats().frames;
  f.frame(5010); assert.equal(h.getStats().frames, count);
  for (const event of ['pointermove', 'pointerdown', 'wheel', 'keydown']) {
    f.canvas.dispatchEvent(Object.assign(new Event(event), { clientX: 410, clientY: 320 }));
    f.frame(5011); assert.equal(h.getStats().fpsMode, 30);
    f.frame(11000); // advance through the next idle boundary
  }
  f.doc.defaultView.dispatchEvent(new Event('resize')); f.frame(11001); assert.equal(h.getStats().fpsMode, 30);
  h.dispose();
});
test('idle hook is held by transition, parallax settling and active precipitation', () => {
  const f = fixture(), h = mount({ ...f.options, isIdle: () => true }); f.frame(0);
  f.sky.isTransitioning = () => false;
  f.frame(200); assert.equal(h.getStats().fpsMode, 6);
  f.sky.isTransitioning = () => true; f.frame(201); assert.equal(h.getStats().fpsMode, 30);
  f.sky.isTransitioning = () => false;
  move(f, 1, 1); f.frame(240); assert.equal(h.getStats().fpsMode, 30);
  settle(f, 300); f.frame(4500); assert.equal(h.getStats().fpsMode, 6);
  const env = f.sky.getEnvironmentFrame();
  f.sky.getEnvironmentFrame = () => ({ ...env, precipEnabled: true, precipType: 1, precipIntensity: .5 });
  f.frame(4501); assert.equal(h.getStats().fpsMode, 30);
  f.sky.getEnvironmentFrame = () => ({ ...env, precipEnabled: false });
  f.frame(4700); assert.equal(h.getStats().fpsMode, 6); h.dispose();
});
