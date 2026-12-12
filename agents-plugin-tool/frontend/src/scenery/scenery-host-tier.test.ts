import test from 'node:test';
import assert from 'node:assert/strict';
import { mount } from './scenery-host.ts';
import { createGroundRegistry } from './ground-registry.ts';
import { fakeGL } from './testing/sky-fixture.ts';
import type { createSkyBase } from './sky-base.ts';

function fixture(w = 1920, h = 1080, reduced = false, textureLimit = 8192, viewport = [8192, 8192], cold = false, asyncInit = false) {
  const attrs = new Map<string, string>();
  const view = Object.assign(new EventTarget(), { devicePixelRatio: 1 });
  const root = { hasAttribute: () => false };
  const doc = Object.assign(new EventTarget(), { hidden: false, defaultView: view, documentElement: root });
  const canvas = Object.assign(new EventTarget(), {
    tagName: 'CANVAS', ownerDocument: doc, width: 0, height: 0,
    classList: { contains: () => false }, inert: false,
    style: { getPropertyValue: () => '' },
    getBoundingClientRect: () => ({ width: w, height: h }),
    querySelector: () => null, hasAttribute: (k: string) => attrs.has(k),
    getAttribute: (k: string) => attrs.get(k) ?? null,
    setAttribute: (k: string, v: string) => attrs.set(k, v),
  });
  const base = fakeGL();
  const gl = new Proxy(base.gl, { get(target, key) {
    if (key === 'canvas') return canvas;
    if (key === 'getExtension') return () => null;
    if (key === 'getParameter') return (p: number) => p === target.MAX_TEXTURE_SIZE ? textureLimit :
      p === target.MAX_VIEWPORT_DIMS ? viewport : target.getParameter(p);
    return Reflect.get(target, key);
  } });
  let sky!: ReturnType<typeof createSkyBase>, time = 0, serial = 0;
  const timers = new Map<number, { at: number; fn: () => void }>();
  const rafs = new Map<number, FrameRequestCallback>();
  const samples: [number, number][] = [];
  const registry = createGroundRegistry({ meadow: () => ({
    id: 'meadow', getCameraDefaults: () => ({ eye: [0, 2, 0], yaw: 0, pitch: 0, fovYDeg: 50 }),
    setQuality() {}, getGrassCount: () => 0, dispose() {},
    update(elapsed, dt) { samples.push([elapsed, dt]); },
    render(_camera, value) { sky = value as typeof sky; return { drawCalls: 0, grassInstances: 0 }; },
  }) });
  const host = mount({ host: canvas as unknown as HTMLElement, externalPresentation: !cold, asyncInit, reduced, registry,
    yieldTask: () => Promise.resolve(),
    glFactory: () => gl, now: () => new Date(2024, 6, 15, 12),
    raf(fn) { rafs.set(++serial, fn); return serial; }, cancelRaf(id) { rafs.delete(id); },
    setTimeout(fn, delay) { timers.set(++serial, { at: time + delay, fn }); return serial; },
    clearTimeout(id) { timers.delete(id); },
  });
  const size = (width: number, height: number) => host.setPresentation({ visible: true, width, height });
  if (!cold) size(w, h);
  return { host, canvas, view, doc, timers, rafs, samples, calls: base.calls, get sky() { return sky; }, size,
    advance(ms: number) { time += ms; for (const [id, timer] of [...timers]) if (timer.at <= time) { timers.delete(id); timer.fn(); } },
    frame(t: number) { const entries = [...rafs.values()]; rafs.clear(); for (const fn of entries) fn(t); },
    settle() { for (let i = 1; i <= 2000 && rafs.size; i++) this.frame(i * 167); assert.equal(rafs.size, 0); },
  };
}

for (const [w, h, tier, cap, maxDpr] of [[2560, 1440, 2, 4_000_000, 1.5], [1920, 1080, 1, 2_100_000, 1.25]] as const) {
  test(`first valid external size selects tier ${tier} immediately`, () => {
    const f = fixture(w, h, true);
    assert.equal(f.host.getStats().tier, tier);
    assert.equal(f.timers.size, 0);
    assert.equal(f.sky.getProfile().maxBackingPixels, cap);
    assert.equal(f.sky.getProfile().maxDpr, maxDpr);
    assert.ok(f.canvas.width * f.canvas.height <= cap!);
    f.host.dispose();
  });
}

for (const [width, height, limit, backing] of [
  [420, 820, 8192, [840, 1640]],     // narrow, tier 1
  [1440, 900, 8192, [2529, 1581]],   // tier 2 at the 4 MP ceiling
  [420, 820, 2048, [525, 1025]],     // low-capability tier 1
] as const) {
  test(`meadow backing at DPR 2, ${width}×${height}, texture limit ${limit}`, () => {
    const f = fixture(0, 0, false, limit);
    f.view.devicePixelRatio = 2;
    f.size(width, height);
    f.frame(0);
    assert.deepEqual([f.canvas.width, f.canvas.height], backing);
    assert.equal(f.sky.getProfile().burstTiles, width === 1440 ? 9 : 4);
    f.host.dispose();
  });
}

test('hysteresis cancels a hold, retains the same candidate deadline, and commits at 1500ms', () => {
  const f = fixture(); f.frame(0);
  const allocations = () => f.calls.filter(c => c.name === 'texStorage2D').length;
  const start = allocations();
  f.size(2900, 1000); f.advance(700); f.size(3000, 1000);
  f.advance(799); assert.equal(f.host.getStats().tier, 1); assert.equal(allocations(), start);
  f.advance(1); assert.equal(f.host.getStats().tier, 2);
  const promoted = allocations(); assert.ok(promoted > start);
  f.size(2400, 1000); f.advance(1000); f.size(2600, 1000);
  assert.equal(f.timers.size, 0); f.advance(1500); assert.equal(allocations(), promoted);
  f.size(2400, 1000); f.advance(1499); assert.equal(f.host.getStats().tier, 2);
  f.advance(1); assert.equal(f.host.getStats().tier, 1); f.host.dispose();
});

test('hold commits with hidden document and no rAF; disposal and context loss cancel it', () => {
  for (const end of ['hidden', 'dispose', 'loss']) {
    const f = fixture(1920, 1080, true); f.settle();
    f.doc.hidden = true; f.doc.dispatchEvent(new Event('visibilitychange'));
    f.size(2560, 1440); assert.equal(f.rafs.size, 0); assert.equal(f.timers.size, 1);
    if (end === 'dispose') f.host.dispose();
    if (end === 'loss') f.canvas.dispatchEvent(new Event('webglcontextlost', { cancelable: true }));
    f.advance(1500); assert.equal(f.host.getStats().tier, end === 'hidden' ? 2 : 1);
    assert.equal(f.timers.size, 0); assert.equal(f.rafs.size, 0); f.host.dispose();
  }
});

for (const [texture, viewport] of [[2048, [8192, 8192]], [8192, [2048, 8192]], [8192, [8192, 2048]] ] as const) {
  test(`capability gate ${texture}/${viewport} prevents high resolution`, () => {
    const f = fixture(2560, 1440, true, texture, [...viewport]);
    f.advance(1500); assert.equal(f.host.getStats().tier, 1); assert.equal(f.timers.size, 0); f.host.dispose();
  });
}

test('reduced motion bakes at six fps with zero simulation time and stops after settling', () => {
  const f = fixture(1920, 1080, true);
  assert.equal(f.host.getStats().frames, 1); assert.equal(f.host.getStats().transitioning, true);
  assert.equal(f.host.getStats().fpsMode, 6);
  f.frame(0); const count = f.host.getStats().frames; f.frame(10);
  assert.equal(f.host.getStats().frames, count);
  f.settle(); assert.equal(f.host.getStats().transitioning, false); assert.equal(f.host.getStats().fpsMode, 0);
  assert.ok(f.samples.every(([elapsed, dt]) => elapsed === 0 && dt === 0));
  f.size(2560, 1440); f.advance(1500); assert.equal(f.host.getStats().tier, 2);
  f.settle(); assert.equal(f.host.getStats().transitioning, false);
  assert.equal(f.host.getStats().fpsMode, 0); f.host.dispose();
});

for (const asyncInit of [false, true]) {
  test(`QHD cold start allocates tier-2 targets once with one warm-up (async=${asyncInit})`, async () => {
    const f = fixture(2560, 1440, true, 8192, [8192, 8192], true, asyncInit);
    for (let i = 0; i < 2000 && !f.host.isReady(); i++) await Promise.resolve();
    assert.equal(f.host.isReady(), true);
    assert.equal(f.host.getStats().tier, 2);
    const storage = f.calls.filter(c => c.name === 'texStorage2D');
    assert.equal(storage.length, 16);
    assert.equal(f.calls.filter(c => c.name === 'createFramebuffer').length, 17);
    assert.equal(storage.filter(c => c.args[3] === 4096 && c.args[4] === 1024).length, 3);
    assert.equal(f.calls.filter(c => c.name === 'blitFramebuffer').length, 4);
    assert.equal(f.host.getStats().frames, 1);
    assert.equal(f.timers.size, 0);
    f.host.dispose();
  });
}

test('zero sizes do not resolve the initial tier; DPR-only changes are checked by render', () => {
  const f = fixture(0, 0);
  assert.equal(f.host.getStats().tier, 1);
  f.size(2560, 1440); assert.equal(f.host.getStats().tier, 2); assert.equal(f.timers.size, 0);
  f.frame(0); f.view.devicePixelRatio = 0.5; f.frame(200);
  assert.equal(f.timers.size, 1); f.advance(1500); assert.equal(f.host.getStats().tier, 1);
  f.host.dispose();
});

test('async creation uses presentation delivered during its initial yield', async () => {
  const f = fixture(2560, 1440, true, 8192, [8192, 8192], false, true);
  for (let i = 0; i < 2000 && !f.host.isReady(); i++) await Promise.resolve();
  assert.equal(f.host.isReady(), true); assert.equal(f.host.getStats().tier, 2);
  assert.equal(f.calls.filter(c => c.name === 'texStorage2D').length, 16);
  assert.equal(f.calls.filter(c => c.name === 'blitFramebuffer').length, 4);
  f.host.dispose();
});

test('capable native cadence: interaction 60, transition 60, weather-only 30, dry idle 6', t => {
  t.mock.method(performance, 'now', () => 1000);
  const f = fixture(); t.after(() => f.host.dispose());
  f.frame(0);
  let transitioning = false, wet = true;
  f.sky.isTransitioning = () => transitioning;
  const environment = f.sky.getEnvironmentFrame();
  f.sky.getEnvironmentFrame = () => ({ ...environment, precipEnabled: wet, precipType: 1, precipIntensity: .5 });
  const check = (fps: number, idle: boolean) => {
    const stats = f.host.getStats();
    assert.equal(stats.fpsMode, fps); assert.equal(stats.idle, idle);
    assert.deepEqual((f.canvas as unknown as { __wsSceneryStats: unknown }).__wsSceneryStats, stats);
  };
  f.frame(4999); check(60, false);
  f.frame(5000); check(30, false);
  let frames = f.host.getStats().frames;
  f.frame(5017); assert.equal(f.host.getStats().frames, frames);
  f.frame(5034); assert.equal(f.host.getStats().frames, frames + 1);
  transitioning = true; f.frame(5051); check(60, false);
  transitioning = false; f.frame(5068); check(30, false);
  f.host.setPointer(1, 1); check(60, false);
  f.frame(5085); check(60, false);
  // Recent input expires, but camera convergence still holds active cadence.
  f.frame(11000); check(60, false);
  for (let time = 11017; time < 14000; time += 17) f.frame(time);
  check(30, false);
  wet = false; f.frame(14000); check(6, true);
  frames = f.host.getStats().frames;
  f.frame(14017); assert.equal(f.host.getStats().frames, frames);
  f.frame(14167); assert.equal(f.host.getStats().frames, frames + 1);
  f.doc.hidden = true; f.doc.dispatchEvent(new Event('visibilitychange'));
  check(0, true); assert.equal(f.rafs.size, 0);
});

test('unsupported host retains active 30 and dry idle 6', t => {
  t.mock.method(performance, 'now', () => 1000);
  const f = fixture(1920, 1080, false, 2048); t.after(() => f.host.dispose());
  f.frame(0); f.sky.isTransitioning = () => false;
  const env = f.sky.getEnvironmentFrame();
  f.sky.getEnvironmentFrame = () => ({ ...env, precipEnabled: false });
  f.frame(34); assert.equal(f.host.getStats().fpsMode, 30);
  f.frame(6000); assert.equal(f.host.getStats().fpsMode, 6);
});
