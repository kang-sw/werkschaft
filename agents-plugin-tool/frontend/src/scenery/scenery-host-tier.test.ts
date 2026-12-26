import test, { type TestContext } from 'node:test';
import assert from 'node:assert/strict';
import { mount } from './scenery-host.ts';
import { createGroundRegistry } from './ground-registry.ts';
import { seedOffsetsFor } from './sky-presets.ts';
import { controlledTasks, fakeGL } from './testing/sky-fixture.ts';
import type { createSkyBase } from './sky-base.ts';

function fixture(w = 1920, h = 1080, reduced = false, textureLimit = 8192, viewport = [8192, 8192], cold = false,
  asyncInit: boolean | ReturnType<typeof controlledTasks> = false) {
  const tasks = typeof asyncInit === 'boolean' ? undefined : asyncInit;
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
  const base = fakeGL({ trackTextures: !!tasks });
  const gpu = { lost: false, releasedAt: -1, failAfter: 0 };
  const gl = new Proxy(base.gl, { get(target, key) {
    if (key === 'canvas') return canvas;
    if (key === 'getExtension') return (name: string) => name === 'WEBGL_lose_context' && tasks ?
      { loseContext() { gpu.releasedAt = base.calls.length; } } : null;
    if (key === 'isContextLost' && gpu.lost) return () => true;
    if (key === 'checkFramebufferStatus' && gpu.failAfter) return () =>
      --gpu.failAfter === 0 ? 0 : target.FRAMEBUFFER_COMPLETE;
    if (key === 'getParameter') return (p: number) => p === target.MAX_TEXTURE_SIZE ? textureLimit :
      p === target.MAX_VIEWPORT_DIMS ? viewport : target.getParameter(p);
    return Reflect.get(target, key);
  } });
  let sky!: ReturnType<typeof createSkyBase>, time = 0, serial = 0;
  const timers = new Map<number, { at: number; fn: () => void }>();
  const rafs = new Map<number, FrameRequestCallback>();
  const samples: [number, number][] = [];
  const registry = createGroundRegistry({ pasture: () => ({
    id: 'pasture', getCameraDefaults: () => ({ eye: [0, 2, 0], yaw: 0, pitch: 0, fovYDeg: 50 }),
    setQuality() {}, getGrassCount: () => 0, dispose() {},
    update(elapsed, dt) { samples.push([elapsed, dt]); },
    render(_camera, value) { sky = value as typeof sky; return { drawCalls: 0, grassInstances: 0 }; },
  }) });
  const host = mount({ host: canvas as unknown as HTMLElement, externalPresentation: !cold, asyncInit: !!asyncInit, reduced, registry,
    yieldTask: tasks?.yieldTask ?? (() => Promise.resolve()),
    glFactory: () => gl, now: () => new Date(2024, 6, 15, 12),
    raf(fn) { rafs.set(++serial, fn); return serial; }, cancelRaf(id) { rafs.delete(id); },
    setTimeout(fn, delay) { timers.set(++serial, { at: time + delay, fn }); return serial; },
    clearTimeout(id) { timers.delete(id); },
  });
  const size = (width: number, height: number) => host.setPresentation({ visible: true, width, height });
  if (!cold && !tasks) size(w, h);
  return { host, canvas, view, doc, timers, rafs, samples, gpu, gl, live: base.live, calls: base.calls, get sky() { return sky; }, size,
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

for (const [width, height, limit, backing, tier] of [
  [420, 820, 8192, [525, 1025], 1],
  [1440, 900, 8192, [1800, 1125], 1],
  [1600, 900, 8192, [1932, 1086], 1],  // 2.1 MP ceiling
  [1728, 1117, 8192, [2160, 1396], 2],
  [2560, 1440, 8192, [2666, 1500], 2], // 4 MP ceiling
  [420, 820, 2048, [525, 1025], 1],    // low-capability tier 1
] as const) {
  test(`pasture backing at DPR 2, ${width}×${height}, texture limit ${limit}`, () => {
    const f = fixture(0, 0, false, limit);
    f.view.devicePixelRatio = 2;
    f.size(width, height);
    f.frame(0);
    assert.deepEqual([f.canvas.width, f.canvas.height], backing);
    assert.equal(f.host.getStats().tier, tier);
    assert.equal(f.sky.getProfile().burstTiles, tier === 2 ? 9 : 4);
    assert.equal(f.timers.size, 0, 'the candidate agrees with the initial tier at capped DPR');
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

test('native pointer bursts share a frame slot and wake dry idle promptly', t => {
  t.mock.method(performance, 'now', () => 1000);
  for (const dom of [false, true]) {
    const f = fixture(800, 600, false, 8192, [8192, 8192], dom);
    t.after(() => f.host.dispose());
    const move = (x: number) => {
      if (dom) f.canvas.dispatchEvent(Object.assign(new Event('pointermove'), { clientX: x, clientY: 300 }));
      else f.host.setPointer(x / 400 - 1, 0);
    };
    f.frame(0);
    f.sky.isTransitioning = () => false;
    const env = f.sky.getEnvironmentFrame();
    f.sky.getEnvironmentFrame = () => ({ ...env, precipEnabled: false });
    f.frame(6000);
    assert.equal(f.host.getStats().fpsMode, 6);
    const frames = f.host.getStats().frames;
    move(420); f.frame(6001);
    assert.equal(f.host.getStats().fpsMode, 30);
    assert.equal(f.host.getStats().frames, frames + 1);
    for (const time of [6008, 6017, 6025, 6033]) {
      move(time - 5500); f.frame(time);
    }
    assert.equal(f.host.getStats().frames, frames + 1);
    f.frame(6034);
    assert.equal(f.host.getStats().frames, frames + 2);
  }
});

test('capable native cadence: interaction, transition and weather-only 30, dry idle 6', t => {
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
  f.frame(4999); check(30, false);
  f.frame(5000); check(30, false);
  let frames = f.host.getStats().frames;
  f.frame(5017); assert.equal(f.host.getStats().frames, frames);
  f.frame(5034); assert.equal(f.host.getStats().frames, frames + 1);
  transitioning = true; f.frame(5051); check(30, false);
  transitioning = false; f.frame(5068); check(30, false);
  wet = false;
  f.host.setPointer(1, 1); check(30, false);
  f.frame(5085); check(30, false);
  // Recent input expires, but camera convergence still holds active cadence.
  f.frame(11000); check(30, false);
  for (let time = 11017; time < 14000; time += 17) f.frame(time);
  check(6, true);
  f.frame(14000); check(6, true);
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

function stagedHost(t: TestContext, reduced = false) {
  t.mock.method(performance, 'now', () => 1000);
  const tasks = controlledTasks();
  const f = fixture(1920, 1080, reduced, 8192, [8192, 8192], false, tasks);
  t.after(() => f.host.dispose());
  const count = (name: string) => f.calls.filter(c => c.name === name).length;
  return Object.assign(f, {
    tasks, count,
    hidden(value: boolean) { f.doc.hidden = value; f.doc.dispatchEvent(new Event('visibilitychange')); },
    async start() {
      f.size(1920, 1080);
      await tasks.until(() => f.host.isReady());
      if (!reduced) f.frame(0);
    },
    promote() { f.size(3000, 1000); f.advance(1500); },
    async preview() {
      const before = count('blitFramebuffer');
      await tasks.until(() => count('blitFramebuffer') === before + 4);
    },
    // A replacement for a completed sky only allocates; publication copies the visible sky.
    async staged() {
      const before = count('texStorage2D');
      await tasks.until(() => count('texStorage2D') === before + 12);
    },
  });
}

test('async hold and late first size both stage one bank while the current sky keeps drawing', async t => {
  for (const late of [false, true]) {
    const f = stagedHost(t);
    if (late) {
      await f.tasks.until(() => f.host.isReady());
      assert.equal(f.rafs.size, 0);
      f.size(3000, 1000);
      f.frame(0);
    } else {
      await f.start();
      f.size(2900, 1000); f.advance(700); f.size(3000, 1000); f.advance(799);
      assert.equal(f.tasks.pending, 0);
      f.advance(1);
    }
    const init = f.host.getInitStats(), n = f.live.size;
    const old = f.sky.getDebugInfo().layerTextures[1]!;
    assert.equal(f.tasks.pending, 1);
    assert.equal(f.timers.size, 0);
    assert.equal(f.count('texStorage2D'), 16);
    f.calls.length = 0;
    for (let i = 1; i <= 4; i++) {
      await f.tasks.step();
      assert.equal(f.count('texStorage2D'), i * 3);
      assert.equal(f.count('blitFramebuffer'), 0);
      assert.equal(f.host.getStats().tier, 1);
      assert.equal(f.sky.getDebugInfo().layerTextures[1], old);
      if (i === 3) {
        const before = f.host.getStats().frames, start = f.calls.length;
        f.frame(100);
        assert.equal(f.host.getStats().frames, before + 1);
        assert.ok(f.calls.slice(start).some(c => c.name === 'bindTexture' && c.args[1] === old));
      }
      assert.equal(f.count('deleteTexture'), 0);
    }
    await f.tasks.step();
    assert.equal(f.host.getStats().tier, 2);
    assert.notEqual(f.sky.getDebugInfo().layerTextures[1], old);
    assert.equal(f.count('deleteTexture'), 12);
    assert.equal(f.count('deleteFramebuffer'), 12);
    assert.ok(f.count('blitFramebuffer') >= 4, 'the visible sky carries over');
    assert.equal(f.live.size, n);
    assert.equal(f.tasks.pending, 0);
    f.size(2400, 1000); f.advance(1500);
    await f.staged();
    assert.equal(f.host.getStats().tier, 2);
    await f.tasks.step();
    assert.equal(f.host.getStats().tier, 1);
    assert.deepEqual(f.host.getInitStats(), init);
    assert.equal(f.gl.getError(), f.gl.NO_ERROR);
    f.host.dispose();
    assert.equal(f.live.size, 0);
  }
});

test('async publication rejects reversed size, invalid dimensions, changed DPR and consumed weather', async t => {
  const f = stagedHost(t);
  await f.start();
  const n = f.live.size, init = f.host.getInitStats();
  for (const width of [2600, Infinity]) {
    f.promote();
    await f.tasks.step();
    assert.equal(f.live.size, n + 6);
    f.size(width, 1000);
    assert.equal(f.live.size, n);
    await f.tasks.step();
    assert.equal(f.tasks.pending, 0);
    assert.equal(f.host.getStats().tier, 1);
  }
  f.promote();
  await f.staged();
  f.view.devicePixelRatio = .5;
  await f.tasks.step();
  assert.equal(f.host.getStats().tier, 1);
  assert.equal(f.live.size, n);
  f.view.devicePixelRatio = 1;
  f.promote();
  await f.staged();
  f.host.applyWeatherState({ seed: 777, weather: 'rain' });
  f.frame(100); // The live render consumes weatherDirty before the pending publication.
  assert.equal(f.sky.getDebugInfo().seed, 777);
  f.calls.length = 0;
  await f.tasks.step();
  assert.equal(f.host.getStats().tier, 1);
  assert.equal(f.count('deleteTexture'), 12);
  assert.equal(f.live.size, n + 6);
  f.frame(200); // Live bakes keep running between the restarted allocation steps.
  await f.tasks.until(() => f.count('texStorage2D') === 12);
  const offsets = f.calls.filter(c => c.name === 'uniform3fv' && (c.args[0] as { name: string }).name === 'uSeedOffset');
  assert.ok(offsets.length > 0);
  for (const call of offsets) assert.deepEqual(call.args[1], seedOffsetsFor(777).uv);
  await f.tasks.step();
  assert.equal(f.host.getStats().tier, 2);
  assert.equal(f.live.size, n);
  assert.deepEqual(f.host.getInitStats(), init);
});

test('async hidden and OFF gates restart interrupted holds and suspend in-flight reduced-motion work', async t => {
  const f = stagedHost(t, true);
  await f.start();
  f.settle();
  f.size(3000, 1000); f.advance(1200);
  f.hidden(true);
  assert.equal(f.timers.size, 0);
  f.advance(1500);
  f.hidden(false);
  f.advance(1499);
  assert.equal(f.tasks.pending, 0);
  f.advance(1);
  await f.tasks.step();
  for (const suspend of [f.hidden, (off: boolean) => f.host.setActive(!off)]) {
    suspend(true);
    const frames = f.host.getStats().frames;
    f.calls.length = 0;
    await f.tasks.step();
    f.frame(3000); f.advance(1500);
    assert.equal(f.tasks.pending + f.rafs.size + f.timers.size, 0);
    assert.equal(f.host.getStats().frames, frames);
    assert.deepEqual(f.calls.filter(c => c.name !== 'isContextLost'), []);
    suspend(false);
    await f.tasks.until(() => f.tasks.pending === 1);
    await f.tasks.step();
    assert.equal(f.count('texStorage2D'), 3);
  }
  // Two of four units were allocated before the last suspension cleared the log.
  await f.tasks.until(() => f.count('texStorage2D') === 6);
  assert.equal(f.host.getStats().tier, 1);
  await f.tasks.step();
  assert.equal(f.host.getStats().tier, 2);
  assert.equal(f.host.getStats().fpsMode, 6);
  f.settle();
  assert.equal(f.host.getStats().fpsMode, 0);
  assert.ok(f.samples.every(([elapsed, dt]) => elapsed === 0 && dt === 0));
});

test('failed tier allocation rolls back the partial unit and suppresses retries until a reversal', async t => {
  const f = stagedHost(t);
  await f.start();
  const old = f.sky.getDebugInfo().layerTextures[1], n = f.live.size;
  const init = f.host.getInitStats();
  f.promote();
  await f.tasks.step();
  f.gpu.failAfter = 2;
  await f.tasks.step();
  assert.equal(f.live.size, n);
  assert.equal(f.tasks.pending, 0);
  f.frame(100); f.size(3100, 1000); f.advance(1500);
  assert.equal(f.tasks.pending + f.timers.size, 0);
  assert.equal(f.host.getStats().tier, 1);
  assert.equal(f.sky.getDebugInfo().layerTextures[1], old);
  assert.deepEqual(f.host.getInitStats(), init);
  f.size(1920, 1080); f.promote();
  await f.tasks.until(() => f.host.getStats().tier === 2);
  assert.equal(f.live.size, n);
  assert.equal(f.gl.getError(), f.gl.NO_ERROR);
});

test('tier loss invalidates pending handles before a hidden restore and resumes with fresh weather', async t => {
  const f = stagedHost(t);
  await f.start();
  const initial = f.live.size;
  f.promote();
  await f.staged();
  assert.equal(f.live.size, initial + 24);
  f.gpu.lost = true;
  f.live.clear(); // A real loss invalidates both banks without explicit deletes.
  f.calls.length = 0;
  f.canvas.dispatchEvent(new Event('webglcontextlost', { cancelable: true }));
  assert.equal(f.host.isContextLost(), true);
  assert.equal(f.rafs.size, 0);
  assert.equal(f.calls.length, 0);
  f.hidden(true);
  f.gpu.lost = false;
  f.canvas.dispatchEvent(new Event('webglcontextrestored'));
  await f.tasks.step(); // stale publication from the previous context
  assert.equal(f.calls.length, 0);
  await f.tasks.step(); // restore reaches its visibility gate
  assert.equal(f.tasks.pending + f.rafs.size, 0);
  assert.equal(f.host.isReady(), false);
  assert.deepEqual(f.calls.filter(c => c.name !== 'isContextLost'), []);
  f.host.applyWeatherState({ seed: 4321, weather: 'snow' });
  f.hidden(false);
  await f.tasks.until(() => f.count('blitFramebuffer') === 4);
  assert.equal(f.host.isReady(), false);
  assert.equal(f.rafs.size, 0);
  await f.tasks.until(() => f.host.isReady());
  f.frame(200);
  assert.equal(f.host.getStats().tier, 2);
  assert.equal(f.sky.getDebugInfo().seed, 4321);
  assert.equal(f.live.size, initial);
  assert.equal(f.gl.getError(), f.gl.NO_ERROR);
  f.host.dispose();
  assert.equal(f.live.size, 0);
});

test('disposing a suspended cold or tier preview frees both banks before context release', async t => {
  for (const tier of [false, true]) {
    const f = stagedHost(t);
    if (tier) { await f.start(); f.promote(); await f.staged(); }
    else { f.size(1920, 1080); await f.preview(); }
    assert.ok(f.live.size > 0);
    assert.equal(f.tasks.pending, 1);
    f.host.dispose();
    assert.equal(f.live.size, 0);
    assert.equal(f.rafs.size + f.timers.size, 0);
    await f.tasks.step();
    assert.equal(f.tasks.pending, 0);
    assert.equal(f.calls.length, f.gpu.releasedAt, 'no GL calls after loseContext');
    assert.equal(f.host.isReady(), false);
  }
});
