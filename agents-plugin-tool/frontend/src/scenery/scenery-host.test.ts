import test from 'node:test';
import assert from 'node:assert/strict';
import { mount, applyWeatherState } from '../gallery-scenery.ts';
import { evaluateRuntimeBlend } from './runtime-blend.ts';
import { createGroundRegistry, defaultGroundRegistry } from './ground-registry.ts';
import { buildCamera, dampAngle, DEG } from './math-utils.ts';
import type { InitTasks } from './init-tasks.ts';
import type { SkyCameraState, EnvironmentState, GroundAdapter, SceneryInitStats } from './types.ts';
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
      assert.ok(delay > 0 && Number.isFinite(delay));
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
    if (k === 'getExtension') return (name: string) => name === 'WEBGL_lose_context' ? { loseContext() { losses++; } } : null;
    return Reflect.get(t, k);
  } });
  let skyHandle!: { isTransitioning(): boolean; getEnvironmentFrame(): Readonly<EnvironmentState> };
  let environment: EnvironmentState | undefined;
  let camera: SkyCameraState;
  const registry = createGroundRegistry({ pasture: () => ({
    id: 'pasture', getCameraDefaults: () => ({ eye: [0, 2, 0], yaw: 0, pitch: 0, fovYDeg: 50 }),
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
test('reduced motion starts settling immediately and reseed changes archetype', () => {
  applyWeatherState(null); const f = fixture(true), h = mount(f.options);
  assert.equal(f.draws, 1); assert.equal(f.pending.size, 1); f.notify(); assert.equal(f.draws, 1);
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
test('unavailable contexts fall back and genuine loss waits for restoration', () => {
  for (const glFactory of [() => null, () => { throw new Error('unavailable'); }]) {
    const f = fixture(); const h = mount({ ...f.options, glFactory });
    assert.deepEqual(f.reasons, ['webgl2-unavailable']); assert.equal(f.pending.size, 0);
    h.setActive(false); h.reseed(); h.applyWeatherState(null); h.dispose();
  }
  const f = fixture(), h = mount(f.options), event = new Event('webglcontextlost', { cancelable: true });
  f.canvas.dispatchEvent(event); assert.ok(event.defaultPrevented); assert.deepEqual(f.reasons, []); assert.equal(f.pending.size, 0);
  assert.equal(h.isReady(), false); assert.equal(h.isContextLost(), true); assert.equal(f.losses, 0);
  f.canvas.dispatchEvent(new Event('webglcontextrestored'));
  assert.equal(h.isReady(), true); assert.equal(h.isContextLost(), false); assert.equal(f.pending.size, 1);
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
  const brokenRegistry = createGroundRegistry({ pasture: () => { throw new Error('ground boom'); } });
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
  assert.equal(f.pending.size, 1);
  for (let i = 1; i <= 1000 && f.pending.size; i++) f.frame(i * 200);
  assert.equal(f.pending.size, 0);
  const settledDraws = f.draws; f.notify(); assert.equal(f.draws, settledDraws);
  mql.matches = false;
  for (const fn of mqlListeners) fn({ matches: false } as MediaQueryListEvent);
  assert.equal(f.pending.size, 1);
  f.frame();
  assert.equal(f.draws, settledDraws + 1);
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
    // The ground shows a request once its sky is completely baked.
    let time = 0;
    const show = () => { for (let i = 0; i < 400; i++) for (const f of [a, b]) if (f.rafs.size) f.frame(time += 200); };
    show();
    applyWeatherState({ sunriseHour: 4.5, sunsetHour: 21 });
    for (const f of [a, b]) assert.equal(f.environment.nightFactor, expected.nightFactor, 'held while baking');
    show();
    for (const f of [a, b]) assert.equal(f.environment.nightFactor, 0);
    ha.applyWeatherState(window); show();
    assert.equal(a.environment.nightFactor, expected.nightFactor);
    ha.applyWeatherState(null); show();
    assert.equal(a.environment.nightFactor, evaluateRuntimeBlend(morning, 0).nightFactor);
    applyWeatherState(null); show();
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
    const h = mount(f.options); f.frame(0);
    if (reduced) for (let i = 1; i <= 1000 && f.pending.size; i++) f.frame(i * 200);
    const initial = f.draws; move(f, 1, 1); settle(f);
    if (reduced) assert.equal(f.draws, initial);
    assert.equal(pointerAdds, reduced ? 1 : 2);
    if (reduced) { assert.equal(f.camera.yaw, 0); assert.equal(f.camera.pitch, 0); assert.equal(f.pending.size, 0); }
    h.dispose(); h.dispose(); assert.equal(attached.size, 0); assert.equal(f.pending.size, 0);
  }
});
function initQueue() {
  const waiting: (() => void)[] = [];
  const microtasks = async () => { for (let i = 0; i < 12; i++) await Promise.resolve(); };
  return {
    yieldTask: () => new Promise<void>(resolve => waiting.push(resolve)),
    async step() { assert.ok(waiting.length, 'an initialization task must be waiting'); waiting.shift()!(); await microtasks(); },
    async drain(done: () => boolean) {
      for (let i = 0; !done() && i < 1000; i++) {
        if (!waiting.length) await microtasks();
        if (!done()) { assert.ok(waiting.length, 'initialization stopped before completion'); waiting.shift()!(); await microtasks(); }
      }
      assert.ok(done(), 'initialization reached its requested state');
    },
    async flushPending() {
      await microtasks();
      while (waiting.length) { waiting.shift()!(); await microtasks(); }
    },
    get pending() { return waiting.length; },
    microtasks,
  };
}
function measuredGL(base: WebGL2RenderingContext, parallel = false) {
  const live = new Set<object>(), complete = new Set<object>(), polls = new Map<object, number>();
  const stages: string[] = [];
  let compiles = 0, noiseDraws = 0, mipmaps = 0, earlyQueries = 0;
  const extension = { COMPLETION_STATUS_KHR: 987654 };
  const gl = new Proxy(base, { get(target, key) {
    if (key === 'getExtension') return (name: string) => name === 'KHR_parallel_shader_compile' ? parallel ? extension : null : target.getExtension(name);
    if (key === 'compileShader') return () => { compiles++; };
    if (key === 'drawArrays') return () => { noiseDraws++; };
    if (key === 'generateMipmap') return () => { mipmaps++; };
    if (key === 'getProgramParameter') return (program: object, name: number) => {
      if (name === extension.COMPLETION_STATUS_KHR) {
        const n = (polls.get(program) ?? 0) + 1; polls.set(program, n);
        if (n < 3) return false;
        complete.add(program); return true;
      }
      if (parallel && !complete.has(program)) earlyQueries++;
      return target.getProgramParameter(program, name);
    };
    if (key === 'getUniformLocation') return (program: object, name: string) => {
      if (parallel && !complete.has(program)) earlyQueries++;
      return target.getUniformLocation(program, name);
    };
    const value = Reflect.get(target, key);
    if (typeof key === 'string' && key.startsWith('create')) return (...args: unknown[]) => {
      const result = value(...args); if (result) live.add(result); return result;
    };
    if (typeof key === 'string' && key.startsWith('delete')) return (resource: object) => { live.delete(resource); value(resource); };
    return value;
  } });
  return { gl, live, stages, onInitStage: (name: string) => stages.push(name),
    get compiles() { return compiles; }, get noiseDraws() { return noiseDraws; }, get mipmaps() { return mipmaps; }, get earlyQueries() { return earlyQueries; } };
}

test('external presentation ignores document gallery gates and measures no host geometry', (t) => {
  for (const name of ['MutationObserver', 'IntersectionObserver', 'ResizeObserver']) {
    const previous = Object.getOwnPropertyDescriptor(globalThis, name);
    Object.defineProperty(globalThis, name, { configurable: true, value: class { constructor() { assert.fail(name + ' must not observe externally managed presentation'); } } });
    t.after(() => { if (previous) Object.defineProperty(globalThis, name, previous); else Reflect.deleteProperty(globalThis, name); });
  }
  const f = fixture();
  f.canvas.getBoundingClientRect = () => { throw new Error('manager supplies geometry'); };
  f.canvas.closest = () => { throw new Error('manager supplies visibility'); };
  f.canvas.attrs.delete('data-active'); f.gallery.inert = true;
  f.root.setAttribute('data-animation-paused', ''); f.root.setAttribute('data-bdrag', '');
  const names: string[] = [];
  for (const target of [f.canvas, f.doc, f.doc.defaultView!]) {
    const add = target.addEventListener.bind(target);
    target.addEventListener = (name, fn, opts) => { names.push(name); add(name, fn, opts); };
  }
  const h = mount({ ...f.options, externalPresentation: true });
  assert.equal(h.isReady(), true); assert.equal(f.pending.size, 0);
  assert.equal(names.some(name => ['pointermove', 'pointerleave', 'blur'].includes(name)), false);
  h.setPresentation({ visible: true, width: 500, height: 200 }); f.frame(0);
  assert.equal(f.canvas.width, 500); assert.equal(f.canvas.height, 200); assert.equal(f.draws, 1);
  h.setPointer(2, -2); settle(f);
  assert.equal(f.camera.yaw, 3 * DEG); assert.equal(f.camera.pitch, -1.8 * DEG);
  for (const value of [{ visible: false }, { visible: true, paused: true }, { visible: true, paused: false, width: 0 }]) {
    h.setPresentation(value); assert.equal(f.pending.size, 0);
    h.setPointer(1, 1); assert.equal(f.pending.size, 0);
    const draws: number = f.draws; f.frame(); assert.equal(f.draws, draws);
    h.setPresentation({ visible: true, paused: false, width: 500 }); assert.equal(f.pending.size, 1);
  }
  f.doc.hidden = true; f.notify(); assert.equal(f.pending.size, 0);
  f.doc.hidden = false; f.notify(); assert.equal(f.pending.size, 1);
  h.setActive(false); h.setPointer(null, null); assert.equal(f.pending.size, 0);
  h.setActive(true); assert.equal(f.pending.size, 1);
  h.dispose();
});

test('external reduced motion reveals one frame and pointer input never wakes rendering', () => {
  const f = fixture(true), h = mount({ ...f.options, externalPresentation: true });
  assert.equal(f.draws, 0);
  h.setPresentation({ visible: true, width: 400, height: 200 }); assert.equal(f.draws, 1);
  h.setPointer(1, 1); assert.equal(f.draws, 1); assert.equal(f.pending.size, 1);
  for (let i = 1; i <= 1000 && f.pending.size; i++) f.frame(i * 200);
  assert.equal(f.pending.size, 0); const settledDraws = f.draws;
  h.setPresentation({ visible: true }); assert.equal(f.draws, settledDraws);
  h.setPresentation({ visible: false }); h.setPresentation({ visible: true }); assert.equal(f.draws, settledDraws + 1);
  h.setPresentation({ visible: true, dragging: true }); h.setPointer(-1, 1);
  assert.equal(f.draws, settledDraws + 1); assert.equal(f.pending.size, 0);
  h.dispose();
});

test('external pointer updates do not change the cadence and drag recenters within existing frames', () => {
  const f = fixture(), h = mount({ ...f.options, externalPresentation: true });
  h.setPresentation({ visible: true, width: 800, height: 600 }); f.frame(0);
  const rafs = [...f.rafs.keys()];
  h.setPointer(1, 1); assert.deepEqual([...f.rafs.keys()], rafs); assert.equal(f.timers.size, 1, 'input schedules only the ambient-pause debounce timer');
  settle(f, 100); assert.equal(f.camera.yaw, 3 * DEG);
  h.setPresentation({ visible: true, dragging: true }); h.setPointer(-1, -1); settle(f, 5000);
  assert.equal(f.camera.yaw, 0); assert.equal(f.camera.pitch, 0);
  h.dispose();
});

test('cold async mount yields shader/noise work, pauses before readiness and retains latest state', async () => {
  const f = fixture(), queue = initQueue(), measured = measuredGL(f.options.glFactory(), true);
  const ready: SceneryInitStats[] = [];
  const h = mount({ ...f.options, glFactory: () => measured.gl, asyncInit: true, externalPresentation: true,
    yieldTask: queue.yieldTask, onInitStage: measured.onInitStage, onReady: stats => ready.push(stats) });
  assert.equal(h.isReady(), false); assert.equal(measured.compiles, 0); assert.equal(measured.noiseDraws, 0);
  assert.equal(f.pending.size, 0); assert.equal(f.canvas.attrs.has('data-scenery-seed'), false);
  h.setPresentation({ visible: true, width: 600, height: 300 }); h.setActive(false);
  h.applyWeatherState({ seed: 8765, archetype: 'mega_anvil', weather: 'rain' });
  await queue.flushPending();
  assert.equal(h.isReady(), false); assert.equal(measured.noiseDraws, 0); assert.equal(measured.mipmaps, 0);
  assert.equal(f.pending.size, 0); assert.equal(queue.pending, 0);
  h.setActive(true);
  await queue.drain(() => h.isReady());
  assert.equal(f.pending.size, 1); assert.equal(f.draws, 0); assert.equal(ready.length, 1);
  const stats = h.getInitStats();
  assert.equal(stats.parallelCompile, true); assert.equal(stats.ready, true); assert.equal(stats.failed, false);
  assert.equal(stats.taskCount, stats.stages.length); assert.ok(stats.taskCount > 30);
  assert.equal(stats.maxTaskMs, Math.max(...stats.stages.map(stage => stage.ms)));
  assert.ok(stats.totalInitMs >= stats.maxTaskMs); assert.ok(stats.stages.some(stage => stage.name.endsWith('wait')));
  assert.equal(measured.earlyQueries, 0);
  const snapshot = h.getInitStats(); snapshot.stages.length = 0; assert.ok(h.getInitStats().stages.length);
  h.setActive(true); f.frame();
  assert.equal(f.environment.seed, 8765); assert.equal(f.environment.weather, 'rain');
  assert.equal(f.canvas.attrs.get('data-scenery-archetype'), 'mega_anvil');
  h.dispose(); assert.equal(measured.live.size, 0);
});

test('async pasture splits all six programs, noise batches and resource builders', async (t) => {
  const f = fixture(), queue = initQueue(), measured = measuredGL(f.options.glFactory());
  const h = mount({ ...f.options, registry: defaultGroundRegistry, glFactory: () => measured.gl,
    asyncInit: true, externalPresentation: true, yieldTask: queue.yieldTask, onInitStage: measured.onInitStage });
  await queue.drain(() => h.isReady());
  assert.ok(measured.stages.includes('pasture instances'));
  for (const program of ['terrain', 'grass', 'trees', 'flowers', 'motes', 'shadows']) {
    for (const step of ['compile', 'uniforms', 'buffers']) assert.ok(measured.stages.includes(`pasture-${program} ${step}`), `${program} ${step}`);
  }
  assert.ok(measured.stages.filter(stage => stage === 'sky noise slices').length > 1);
  assert.ok(measured.stages.includes('sky noise mipmap'));
  assert.equal(h.getInitStats().parallelCompile, false); assert.equal(f.pending.size, 0);
  const stats = h.getInitStats();
  t.diagnostic(JSON.stringify({ taskCount: stats.taskCount, maxTaskMs: stats.maxTaskMs, totalInitMs: stats.totalInitMs,
    cpuStages: Object.fromEntries([...new Set(stats.stages.filter(stage => stage.name.startsWith('pasture')).map(stage => stage.name))].map(name => {
      const stages = stats.stages.filter(stage => stage.name === name);
      return [name, { tasks: stages.length, maxMs: Math.max(...stages.map(stage => stage.ms)) }];
    })) }));
  h.dispose(); assert.equal(measured.live.size, 0);
});

test('cancelling async initialization releases partial sky and pasture allocations without callbacks', async () => {
  for (const stage of ['sky context prep', 'sky hero compile', 'sky noise slices', 'pasture instances', 'pasture-terrain compile', 'pasture-grass buffers', 'pasture-shadows uniforms']) {
    const f = fixture(), queue = initQueue(), measured = measuredGL(f.options.glFactory());
    let ready = 0;
    const h = mount({ ...f.options, registry: defaultGroundRegistry, glFactory: () => measured.gl,
      asyncInit: true, externalPresentation: true, yieldTask: queue.yieldTask,
      onInitStage: measured.onInitStage, onReady: () => ready++ });
    await queue.drain(() => measured.stages.includes(stage));
    h.dispose(); await queue.step();
    assert.equal(h.isReady(), false); assert.equal(ready, 0); assert.deepEqual(f.reasons, []);
    assert.equal(measured.live.size, 0, stage); assert.equal(f.pending.size, 0);
  }
});

test('context restore reinitializes latest state in either init mode without clearing preference or waking suspension', async () => {
  for (const asyncInit of [false, true]) {
    const f = fixture(true), queue = initQueue(), measured = measuredGL(f.options.glFactory());
    const events: string[] = [];
    const h = mount({ ...f.options, glFactory: () => measured.gl, externalPresentation: true, asyncInit,
      yieldTask: queue.yieldTask, onReady: () => events.push('ready'),
      onContextLost: () => events.push('lost'), onContextRestored: stats => { assert.equal(stats.ready, true); events.push('restored'); } });
    if (asyncInit) await queue.drain(() => h.isReady());
    h.setPresentation({ visible: true, width: 800, height: 600 }); assert.equal(f.draws, 1);
    const event = new Event('webglcontextlost', { cancelable: true }); f.canvas.dispatchEvent(event);
    assert.equal(event.defaultPrevented, true); assert.equal(h.isContextLost(), true);
    assert.equal(f.pending.size, 0); assert.equal(f.losses, 0); assert.deepEqual(f.reasons, []);
    h.applyWeatherState({ seed: 99, weather: 'snow' }); h.setActive(false);
    f.canvas.dispatchEvent(new Event('webglcontextrestored'));
    if (asyncInit) await queue.flushPending();
    assert.equal(h.isReady(), false);
    assert.deepEqual(events, ['ready', 'lost']); assert.equal(f.draws, 1); assert.equal(f.pending.size, 0);
    h.setActive(true);
    if (asyncInit) await queue.drain(() => h.isReady());
    assert.deepEqual(events, ['ready', 'lost', 'restored', 'ready']); assert.equal(f.draws, 2); assert.equal(f.environment.seed, 99); assert.equal(f.environment.weather, 'snow');
    h.dispose();
  }
});

test('loss during an init epoch cancels it even when restoration starts before its next task', async () => {
  const f = fixture(), queue = initQueue(), measured = measuredGL(f.options.glFactory());
  let ready = 0, restored = 0;
  const h = mount({ ...f.options, glFactory: () => measured.gl, externalPresentation: true, asyncInit: true,
    yieldTask: queue.yieldTask, onInitStage: measured.onInitStage,
    onReady: () => ready++, onContextRestored: () => restored++ });
  await queue.drain(() => measured.stages.includes('sky hero compile'));
  f.canvas.dispatchEvent(new Event('webglcontextlost', { cancelable: true }));
  f.canvas.dispatchEvent(new Event('webglcontextrestored'));
  await queue.drain(() => h.isReady());
  assert.equal(ready, 1); assert.equal(restored, 1); assert.deepEqual(f.reasons, []);
  assert.equal(f.losses, 0); assert.equal(f.pending.size, 0);
  h.dispose(); assert.equal(measured.live.size, 0);
});

test('async init failure cleans partial resources and falls back once', async () => {
  const f = fixture(), queue = initQueue(), measured = measuredGL(f.options.glFactory());
  const broken = new Proxy(measured.gl, { get(target, key) {
    if (key === 'getShaderParameter') return () => false;
    if (key === 'getShaderInfoLog') return () => 'bad shader';
    return Reflect.get(target, key);
  } });
  let ready = 0;
  const h = mount({ ...f.options, glFactory: () => broken, asyncInit: true, yieldTask: queue.yieldTask, onReady: () => ready++ });
  await queue.drain(() => h.getInitStats().failed);
  assert.equal(h.isReady(), false); assert.equal(ready, 0); assert.equal(f.losses, 1);
  assert.deepEqual(f.reasons, ['webgl2-init-failed']); assert.equal(measured.live.size, 0); assert.equal(f.pending.size, 0);
  h.dispose(); assert.equal(f.losses, 1);
});


test('restoration init failure is unrecoverable and disposes the preserved host once', async () => {
  for (const asyncInit of [false, true]) {
    const f = fixture(), queue = initQueue();
    let broken = false, restored = 0;
    const gl = new Proxy(f.options.glFactory(), { get(target, key) {
      if (key === 'getShaderParameter' && broken) return () => false;
      return Reflect.get(target, key);
    } });
    const h = mount({ ...f.options, glFactory: () => gl, asyncInit, yieldTask: queue.yieldTask, onContextRestored: () => restored++ });
    if (asyncInit) await queue.drain(() => h.isReady());
    f.frame(); assert.equal(f.pending.size, 1);
    f.canvas.dispatchEvent(new Event('webglcontextlost', { cancelable: true }));
    assert.equal(f.pending.size, 0); assert.equal(f.losses, 0);
    broken = true; f.canvas.dispatchEvent(new Event('webglcontextrestored'));
    if (asyncInit) await queue.drain(() => h.getInitStats().failed);
    assert.equal(restored, 0); assert.equal(f.losses, 1);
    assert.deepEqual(f.reasons, ['webgl2-init-failed']);
    f.canvas.dispatchEvent(new Event('webglcontextrestored')); assert.equal(f.losses, 1);
    h.dispose();
  }
});

test('custom synchronous-only registries remain usable in async mounts', async () => {
  const f = fixture(), queue = initQueue();
  const { createAsync: _unused, ...registry } = f.options.registry;
  let ready = 0;
  const h = mount({ ...f.options, registry, asyncInit: true, yieldTask: queue.yieldTask, onReady: () => ready++ });
  h.setPresentation({ visible: false });
  h.setActive(false);
  await queue.flushPending(); assert.equal(h.isReady(), false);
  h.setActive(true); await queue.drain(() => h.isReady());
  assert.equal(ready, 1); assert.equal(f.pending.size, 1); assert.equal(f.draws, 0);
  h.dispose(); assert.equal(f.disposed, 1);
});

function deferred<T = void>() {
  let resolve!: (value: T | PromiseLike<T>) => void;
  const promise = new Promise<T>(r => { resolve = r; });
  return { promise, resolve };
}

test('late async ground adapter arriving after disposal or context loss is released once without callbacks or touching released GL', async () => {
  for (const mode of ['dispose', 'lost', 'restored'] as const) {
    const f = fixture(), queue = initQueue(), measured = measuredGL(f.options.glFactory());
    let glCalls = 0;
    const gl = new Proxy(measured.gl, {
      get(target, key) {
        const value = Reflect.get(target, key);
        if (typeof value !== 'function') return value;
        return (...args: unknown[]) => {
          glCalls++;
          return Reflect.apply(value, target, args);
        };
      },
    });
    const started: ReturnType<typeof deferred<void>>[] = [];
    const results: ReturnType<typeof deferred<GroundAdapter>>[] = [];
    const makeAdapter = (onDispose: () => void): GroundAdapter => ({
      id: 'pasture', getCameraDefaults: () => ({ eye: [0, 2, 0], yaw: 0, pitch: 0, fovYDeg: 50 }),
      setQuality() {}, getGrassCount: () => 0,
      render() { return { drawCalls: 0, grassInstances: 0 }; },
      dispose: onDispose,
    });
    let lateDisposed = 0, restoredDisposed = 0, ready = 0, restored = 0;
    const events: string[] = [];
    const registry = {
      ...f.options.registry,
      createAsync(_id: string, _gl: WebGL2RenderingContext, tasks: InitTasks) {
        const start = deferred(), result = deferred<GroundAdapter>();
        started.push(start); results.push(result);
        start.resolve();
        return result.promise.then(adapter => {
          tasks.onStage?.({ name: 'initialization finalize', ms: 1 });
          return adapter;
        });
      },
    };
    const h = mount({
      ...f.options, registry, glFactory: () => gl, asyncInit: true, externalPresentation: true,
      yieldTask: queue.yieldTask,
      onInitStage: name => { events.push(name); measured.onInitStage(name); },
      onReady: () => ready++,
      onContextRestored: () => restored++,
    });
    h.setPresentation({ visible: true, width: 320, height: 180 });
    await queue.drain(() => started.length === 1);
    await started[0]!.promise;
    const lateAdapter = makeAdapter(() => lateDisposed++);
    if (mode === 'dispose') h.dispose();
    else f.canvas.dispatchEvent(new Event('webglcontextlost', { cancelable: true }));
    assert.equal(measured.live.size, 0);
    const callsAfterAbort = glCalls;
    if (mode === 'restored') {
      f.canvas.dispatchEvent(new Event('webglcontextrestored'));
      await queue.drain(() => started.length === 2);
      await started[1]!.promise;
      results[1]!.resolve(makeAdapter(() => restoredDisposed++));
      await queue.drain(() => h.isReady());
    }
    const callsBeforeLate = glCalls;
    const stagesBeforeLate = events.length;
    results[0]!.resolve(lateAdapter);
    await results[0]!.promise;
    await queue.microtasks();
    assert.equal(lateDisposed, 1);
    assert.equal(events.length, stagesBeforeLate);
    assert.deepEqual(f.reasons, []);
    if (mode === 'restored') {
      assert.equal(glCalls, callsBeforeLate);
      assert.equal(h.isReady(), true); assert.equal(ready, 1); assert.equal(restored, 1);
      assert.equal(restoredDisposed, 0);
      h.dispose();
      assert.equal(restoredDisposed, 1);
    } else {
      assert.equal(glCalls, callsAfterAbort);
      assert.equal(h.isReady(), false); assert.equal(ready, 0); assert.equal(restored, 0);
      assert.equal(f.pending.size, 0);
      h.dispose();
    }
    assert.equal(lateDisposed, 1);
    assert.equal(measured.live.size, 0);
  }
});

test('synchronously released ground adapters are not double-disposed on callback or mid-preview abort', async () => {
  for (const when of ['finalize-callback', 'post-ground-preview'] as const) {
    const f = fixture(), queue = initQueue(), measured = measuredGL(f.options.glFactory());
    let groundDisposed = 0, ready = 0, groundEntered = false;
    const ground: GroundAdapter = {
      id: 'pasture', getCameraDefaults: () => ({ eye: [0, 2, 0], yaw: 0, pitch: 0, fovYDeg: 50 }),
      setQuality() {}, getGrassCount: () => 0,
      render() { return { drawCalls: 0, grassInstances: 0 }; },
      dispose() { groundDisposed++; },
    };
    const registry = {
      ...f.options.registry,
      async createAsync(_id: string, _gl: WebGL2RenderingContext, tasks: InitTasks) {
        groundEntered = true;
        tasks.onStage?.({ name: 'initialization finalize', ms: 1 });
        return ground;
      },
    };
    const groundFinalized = deferred<void>();
    const h = mount({
      ...f.options, registry, glFactory: () => measured.gl, asyncInit: true, externalPresentation: true,
      yieldTask: queue.yieldTask,
      onInitStage(name) {
        measured.onInitStage(name);
        if (groundEntered && name === 'initialization finalize') {
          if (when === 'finalize-callback') h.dispose();
          else { h.setActive(false); groundFinalized.resolve(); }
        }
      },
      onReady: () => ready++,
    });
    h.setPresentation({ visible: true, width: 320, height: 180 });
    if (when === 'finalize-callback') {
      await queue.drain(() => groundDisposed > 0);
    } else {
      await queue.drain(() => groundEntered);
      await groundFinalized.promise;
      await queue.flushPending();
      h.dispose();
    }
    await queue.flushPending();
    assert.equal(groundDisposed, 1);
    assert.equal(measured.live.size, 0);
    assert.equal(h.isReady(), false);
    assert.equal(ready, 0);
    assert.deepEqual(f.reasons, []);
    assert.equal(f.pending.size, 0);
  }
});

test('a resource-builder exception cleans allocations made before the builder returns', async () => {
  const f = fixture(), queue = initQueue(), measured = measuredGL(f.options.glFactory());
  let buffers = 0;
  const gl = new Proxy(measured.gl, { get(target, key) {
    if (key === 'bufferData') return (...args: Parameters<WebGL2RenderingContext['bufferData']>) => {
      if (++buffers === 4) throw new Error('terrain upload failed');
      return target.bufferData(...args);
    };
    return Reflect.get(target, key);
  } });
  const h = mount({ ...f.options, registry: defaultGroundRegistry, glFactory: () => gl, asyncInit: true, yieldTask: queue.yieldTask });
  await queue.drain(() => h.getInitStats().failed);
  assert.deepEqual(f.reasons, ['webgl2-init-failed']); assert.equal(f.losses, 1);
  assert.equal(measured.live.size, 0); assert.equal(f.pending.size, 0); h.dispose();
});


function suspensionGates(f: ReturnType<typeof fixture>, h: ReturnType<typeof mount>) {
  return [
    (paused: boolean) => h.setActive(!paused),
    (paused: boolean) => { f.doc.hidden = paused; f.notify(); },
    (paused: boolean) => h.setPresentation({ visible: !paused }),
    (paused: boolean) => h.setPresentation({ visible: true, paused }),
    (paused: boolean) => h.setPresentation({ visible: true, width: paused ? 0 : 600 }),
  ];
}
test('every init visibility gate pauses before and midway through noise without polling or GPU submissions', async () => {
  for (const midway of [false, true]) for (let gate = 0; gate < 5; gate++) {
    const f = fixture(), queue = initQueue(), measured = measuredGL(f.options.glFactory());
    const h = mount({ ...f.options, glFactory: () => measured.gl, externalPresentation: true, asyncInit: true,
      yieldTask: queue.yieldTask, onInitStage: measured.onInitStage });
    h.setPresentation({ visible: true, width: 600, height: 300 });
    if (midway) await queue.drain(() => measured.stages.includes('sky noise slices'));
    const suspend = suspensionGates(f, h)[gate]!;
    suspend(true);
    const before = [measured.noiseDraws, measured.mipmaps, measured.compiles, f.draws];
    await queue.flushPending();
    f.notify(); await queue.flushPending();
    assert.deepEqual([measured.noiseDraws, measured.mipmaps, measured.compiles, f.draws], before);
    assert.equal(h.isReady(), false); assert.equal(queue.pending, 0); assert.equal(f.pending.size, 0);
    assert.equal(f.losses, 0); assert.equal(f.disposed, 0);
    suspend(false);
    assert.deepEqual([measured.noiseDraws, measured.mipmaps, measured.compiles, f.draws], before, 'resume handler does no init work');
    // A quick ON/OFF before the next task must leave initialization asleep again.
    suspend(true); await queue.flushPending(); assert.equal(h.isReady(), false); assert.equal(queue.pending, 0);
    assert.deepEqual([measured.noiseDraws, measured.mipmaps, measured.compiles, f.draws], before);
    suspend(false); await queue.drain(() => h.isReady());
    assert.ok(measured.noiseDraws > before[0]!); assert.equal(measured.mipmaps, 1);
    h.dispose(); assert.equal(measured.live.size, 0);
  }
});

test('standalone document and gallery gates also pause async initialization', async () => {
  for (const key of ['data-animation-paused', 'inert', 'hidden', 'data-away', 'data-session-hold', 'off']) {
    const f = fixture(), queue = initQueue(), measured = measuredGL(f.options.glFactory());
    const target = key === 'data-animation-paused' ? f.root : key === 'off' ? f.canvas : f.gallery;
    const h = mount({ ...f.options, glFactory: () => measured.gl, asyncInit: true, yieldTask: queue.yieldTask, onInitStage: measured.onInitStage });
    await queue.drain(() => measured.stages.includes('sky noise slices'));
    target.setAttribute(key, key === 'off' ? '100%' : ''); f.notify();
    const draws = measured.noiseDraws; await queue.flushPending();
    assert.equal(measured.noiseDraws, draws, key); assert.equal(measured.mipmaps, 0); assert.equal(h.isReady(), false);
    target.attrs.delete(key); f.notify(); await queue.drain(() => h.isReady());
    h.dispose(); assert.equal(measured.live.size, 0);
  }
});

test('restoration pauses before and midway through initialization and retains latest weather', async () => {
  for (const asyncInit of [false, true]) for (let gate = 0; gate < 5; gate++) {
    const f = fixture(true), queue = initQueue(), measured = measuredGL(f.options.glFactory());
    const h = mount({ ...f.options, glFactory: () => measured.gl, externalPresentation: true, asyncInit,
      yieldTask: queue.yieldTask, onInitStage: measured.onInitStage });
    if (asyncInit) await queue.drain(() => h.isReady());
    h.setPresentation({ visible: true, width: 600, height: 300 });
    f.canvas.dispatchEvent(new Event('webglcontextlost', { cancelable: true }));
    // A real context loss invalidates all objects from that context.
    measured.live.clear(); measured.stages.length = 0;
    const suspend = suspensionGates(f, h)[gate]!;
    suspend(true);
    const before = [measured.noiseDraws, measured.mipmaps, f.draws];
    f.canvas.dispatchEvent(new Event('webglcontextrestored'));
    await queue.flushPending();
    assert.deepEqual([measured.noiseDraws, measured.mipmaps, f.draws], before);
    assert.equal(h.isReady(), false); assert.equal(queue.pending, 0); assert.equal(f.pending.size, 0);
    h.applyWeatherState({ seed: 456, weather: 'rain' });
    suspend(false);
    if (asyncInit) {
      assert.deepEqual([measured.noiseDraws, measured.mipmaps, f.draws], before);
      await queue.drain(() => measured.stages.includes('sky noise slices'));
      suspend(true);
      const midway = [measured.noiseDraws, measured.mipmaps, f.draws];
      await queue.flushPending(); assert.deepEqual([measured.noiseDraws, measured.mipmaps, f.draws], midway);
      assert.equal(h.isReady(), false); assert.equal(queue.pending, 0);
      h.applyWeatherState({ seed: 789, weather: 'snow' });
      suspend(false); await queue.drain(() => h.isReady());
    }
    assert.equal(h.isReady(), true); assert.equal(f.losses, 0);
    assert.equal(f.environment.seed, asyncInit ? 789 : 456); assert.equal(f.environment.weather, asyncInit ? 'snow' : 'rain');
    h.dispose(); assert.equal(measured.live.size, 0);
  }
});

test('disposal or genuine loss while waiting for resume unwinds partial allocations', async () => {
  for (const lose of [false, true]) {
    const f = fixture(), queue = initQueue(), measured = measuredGL(f.options.glFactory());
    let ready = 0;
    const h = mount({ ...f.options, glFactory: () => measured.gl, externalPresentation: true, asyncInit: true,
      yieldTask: queue.yieldTask, onInitStage: measured.onInitStage, onReady: () => ready++ });
    await queue.drain(() => measured.stages.includes('sky noise slices'));
    h.setActive(false); await queue.flushPending(); assert.ok(measured.live.size > 0);
    if (lose) f.canvas.dispatchEvent(new Event('webglcontextlost', { cancelable: true }));
    else h.dispose();
    await queue.microtasks();
    assert.equal(measured.live.size, 0); assert.equal(queue.pending, 0); assert.equal(f.pending.size, 0);
    assert.equal(ready, 0); assert.deepEqual(f.reasons, []);
    if (lose) {
      assert.equal(f.losses, 0);
      f.canvas.dispatchEvent(new Event('webglcontextrestored')); await queue.flushPending();
      assert.equal(h.isReady(), false); h.setActive(true); await queue.drain(() => h.isReady());
    }
    h.dispose(); assert.equal(measured.live.size, 0);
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
  f.frame(450); assert.equal(h.getStats().tier, 1); // Fixture lacks hi-res GL capability.
  assert.ok(f.canvas.width * f.canvas.height <= 2_100_000);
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
test('slow frames yield one lightweight rAF before drawing again without using timers', (t) => {
  const realNow = performance.now.bind(performance);
  let wall = 1000;
  performance.now = () => wall;
  t.after(() => { performance.now = realNow; });
  const f = fixture(), h = mount(f.options);
  f.frame(0); assert.equal(f.draws, 1);
  // Software GPU stall: 80ms wall time elapsed since previous draw.
  wall += 80;
  f.frame(80); assert.equal(f.draws, 1);
  assert.equal(f.rafs.size, 1); assert.equal(f.timers.size, 0);
  // Next rAF draws normally after the yielded frame.
  wall += 16;
  f.frame(120); assert.equal(f.draws, 2);
  h.dispose();
});

test('gallery input pauses ambient morph causally while drawing continues', () => {
  const f = fixture(), h = mount(f.options);
  f.frame(0);
  const ambient = () => (h as unknown as { isAmbientPaused(): boolean }).isAmbientPaused();
  assert.equal(ambient(), false);
  f.canvas.dispatchEvent(new Event('wheel'));
  assert.equal(ambient(), true);
  assert.equal(f.timers.size, 1, 'one ambient resume timer');
  const draws = f.draws;
  const rafs = [...f.rafs]; f.rafs.clear();
  for (const [, fn] of rafs) fn(100);
  assert.equal(ambient(), true, 'rendered frames keep ambient paused until input stops');
  assert.ok(f.draws > draws, 'visible gallery animation continues');
  const timers = [...f.timers]; f.timers.clear();
  for (const [, fn] of timers) fn();
  assert.equal(ambient(), false, 'debounce resumes ambient morph once');
  assert.equal(f.timers.size, 0, 'no resume backlog timers');
  h.dispose();
});

test('gallery host follows the document overlay signal and resumes with one frame', () => {
  let value = true;
  const listeners = new Set<(yielded: boolean) => void>();
  const signal = {
    current: () => value,
    subscribe(listener: (yielded: boolean) => void) { listeners.add(listener); listener(value); return () => listeners.delete(listener); },
  };
  const set = (next: boolean) => { value = next; for (const fn of [...listeners]) fn(next); };
  const f = fixture();
  (f.doc.defaultView as unknown as { wsOverlayYield?: typeof signal }).wsOverlayYield = signal;
  const h = mount(f.options);
  assert.equal(h.isReady(), false);
  assert.equal(f.pending.size, 0);
  (h as unknown as { wake(): void }).wake(); f.canvas.dispatchEvent(new Event('wheel'));
  assert.equal(f.draws, 0); assert.equal(f.pending.size, 0);
  set(false);
  assert.equal(h.isReady(), true);
  assert.equal(f.rafs.size, 1);
  f.frame(0);
  assert.equal(f.draws, 1);
  set(true);
  assert.equal(f.rafs.size, 0); assert.equal(f.timers.size, 0);
  const draws = f.draws;
  f.canvas.dispatchEvent(new Event('wheel')); (h as unknown as { wake(): void }).wake(); f.frame(100);
  assert.equal(f.draws, draws); assert.equal(f.pending.size, 0);
  set(false);
  assert.equal(f.rafs.size, 1);
  f.frame(200); assert.equal(f.draws, draws + 1);
  h.dispose();
  assert.equal(listeners.size, 0, 'host disposal releases the overlay subscription');
  set(true);
});

const paintedStill = { visible: true, paused: true, width: 800, height: 600 };
async function restorable(asyncInit: boolean, live = true) {
  const f = fixture(), queue = initQueue(), measured = measuredGL(f.options.glFactory());
  let restored = 0, owner: (() => void) | undefined;
  // Registered ahead of the renderer's listener, like the owner's capture hook on a DOM canvas.
  f.canvas.addEventListener('webglcontextrestored', () => owner?.());
  const h = mount({ ...f.options, glFactory: () => measured.gl, externalPresentation: true, asyncInit,
    yieldTask: queue.yieldTask, onContextRestored: () => restored++ });
  if (asyncInit) await queue.drain(() => h.isReady());
  if (live) { h.setPresentation({ ...paintedStill, paused: false }); f.frame(0); }
  return { f, h, get restored() { return restored; },
    set owner(value: () => void) { owner = value; },
    lose() { f.canvas.dispatchEvent(new Event('webglcontextlost', { cancelable: true })); },
    restore() { f.canvas.dispatchEvent(new Event('webglcontextrestored')); },
    async settle() { if (asyncInit) await queue.flushPending(); },
  };
}

test('an owner re-engaging in capture restores one still of a painted scene', async () => {
  for (const asyncInit of [false, true]) for (const atLoss of [paintedStill, { visible: false }]) {
    const r = await restorable(asyncInit), { f, h } = r;
    h.setPresentation(atLoss);
    r.lose();
    h.setActive(false);
    r.owner = () => { h.setPresentation(paintedStill); h.setActive(true); };
    r.restore(); await r.settle();
    assert.equal(h.isReady(), true); assert.equal(r.restored, 1);
    assert.equal(f.draws, 2); assert.equal(f.pending.size, 0);
    h.setPresentation({ visible: true, paused: false });
    assert.equal(f.rafs.size, 1, 'resume needs no further restore work');
    h.dispose();
  }
});

test('a paused restore waits for reactivation and a visible document', async () => {
  for (const asyncInit of [false, true]) for (const gate of ['owner', 'document'] as const) {
    const r = await restorable(asyncInit), { f, h } = r;
    const hold = (held: boolean) => {
      if (gate === 'owner') h.setActive(!held);
      else { f.doc.hidden = held; f.notify(); }
    };
    h.setPresentation(paintedStill);
    r.lose(); hold(true);
    r.restore(); await r.settle();
    assert.equal(h.isReady(), false, gate); assert.equal(f.draws, 1); assert.equal(f.pending.size, 0);
    hold(false); await r.settle();
    assert.equal(h.isReady(), true, gate); assert.equal(r.restored, 1);
    assert.equal(f.draws, 2); assert.equal(f.pending.size, 0);
    h.dispose();
  }
});

test('never-painted and invisible scenes do not restore a paused still', async () => {
  for (const asyncInit of [false, true]) for (const cold of [true, false]) {
    const r = await restorable(asyncInit, !cold), { f, h } = r;
    const draws = cold ? 0 : 1;
    h.setPresentation(cold ? paintedStill : { visible: false });
    r.lose(); r.restore(); await r.settle();
    h.repaintStill();
    assert.equal(h.isReady(), false); assert.equal(r.restored, 0);
    assert.equal(f.draws, draws); assert.equal(f.pending.size, 0);
    h.setPresentation({ ...paintedStill, paused: false }); await r.settle();
    assert.equal(h.isReady(), true); assert.equal(f.rafs.size, 1);
    h.dispose();
  }
});
