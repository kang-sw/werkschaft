import test from 'node:test';
import assert from 'node:assert/strict';
import { createSceneryWorkerRuntime } from './scenery-worker-runtime.ts';
import type { SceneryWorkerCanvas, SceneryWorkerScope } from './scenery-worker-runtime.ts';
import { SCENERY_GL_FLAGS } from './scenery-renderer.ts';
import { createGroundRegistry } from './ground-registry.ts';
import { fakeGL } from './testing/sky-fixture.ts';
import { SCENERY_WORKER_STATS_INTERVAL_MS } from './worker-protocol.ts';
import type { SceneryWorkerCommand, SceneryWorkerReply, SceneryWorkerSnapshot } from './worker-protocol.ts';

const clock = () => new Date(2024, 6, 15, 12);

function fixture(options: { frames?: boolean; gl?: boolean } = {}) {
  const canvas = Object.assign(new EventTarget(), { width: 0, height: 0 }) as EventTarget & SceneryWorkerCanvas;
  const base = fakeGL();
  let losses = 0;
  const gl = new Proxy(base.gl, { get(target, key) {
    if (key === 'canvas') return canvas;
    if (key === 'getExtension') return (name: string) => name === 'WEBGL_lose_context' ? { loseContext() { losses++; } } : null;
    return Reflect.get(target, key);
  } });
  const contexts: [string, WebGLContextAttributes][] = [];
  canvas.getContext = (type, attributes) => { contexts.push([type, attributes]); return options.gl === false ? null : gl; };
  const replies: SceneryWorkerReply[] = [];
  const rafs = new Map<number, FrameRequestCallback>(), timers = new Map<number, () => void>();
  let serial = 0, now = 0, closed = 0;
  const scope: SceneryWorkerScope = {
    post: reply => { replies.push(reply); },
    close: () => { closed++; },
    frames: options.frames === false ? null : {
      request(callback) { rafs.set(++serial, callback); return serial; },
      cancel(id) { rafs.delete(id); },
    },
    setTimeout(callback) { timers.set(++serial, callback); return serial; },
    clearTimeout(id) { timers.delete(id); },
    now: () => now,
  };
  const registry = createGroundRegistry({ meadow: () => ({
    id: 'meadow', getCameraDefaults: () => ({ eye: [0, 2, 0], yaw: 0, pitch: 0, fovYDeg: 50 }),
    setQuality() {}, getGrassCount: () => 0, dispose() {},
    render() { return { drawCalls: 0, grassInstances: 0 }; },
  }) });
  const runtime = createSceneryWorkerRuntime(scope, { registry, now: clock });
  function send(command: SceneryWorkerCommand) { runtime.receive(command); }
  function init(extra: Partial<Extract<SceneryWorkerCommand, { type: 'init' }>> = {}) {
    send({ type: 'init', canvas: canvas as unknown as OffscreenCanvas, width: 0, height: 0, dpr: 1, hidden: false, active: true,
      weather: null, options: { groundId: 'meadow', reduced: false, shaderPack: null }, ...extra });
  }
  return {
    canvas, replies, rafs, timers, contexts, send, init,
    get losses() { return losses; }, get closed() { return closed; },
    advance(ms: number) { now += ms; },
    frame(time: number) { const entries = [...rafs.values()]; rafs.clear(); for (const fn of entries) fn(time); },
    types: () => replies.map(reply => reply.type),
    last(type: SceneryWorkerReply['type']) { return replies.filter(reply => reply.type === type).at(-1); },
    lastSnapshot(): SceneryWorkerSnapshot | undefined {
      const reply = replies.filter(entry => 'snapshot' in entry).at(-1) as { snapshot: SceneryWorkerSnapshot } | undefined;
      return reply?.snapshot;
    },
  };
}

test('a worker without animation frames reports worker-raf-unavailable before touching the canvas', () => {
  const f = fixture({ frames: false });
  f.init();
  assert.deepEqual(f.replies, [{ type: 'unsupported', reason: 'worker-raf-unavailable' }]);
  assert.equal(f.contexts.length, 0);
  f.send({ type: 'presentation', presentation: { visible: true, width: 10, height: 10 } });
  f.send({ type: 'dispose' });
  assert.deepEqual(f.types(), ['unsupported', 'disposed']); assert.equal(f.closed, 1);
});

test('a canvas without WebGL2 reports webgl2-unavailable with the shared context flags', () => {
  const f = fixture({ gl: false });
  f.init();
  assert.deepEqual(f.replies, [{ type: 'unsupported', reason: 'webgl2-unavailable' }]);
  assert.deepEqual(f.contexts, [['webgl2', { ...SCENERY_GL_FLAGS }]]);
});

test('init mounts the renderer, reports ready and starts looping once presented', t => {
  t.mock.method(performance, 'now', () => 1000);
  const f = fixture();
  f.init({ weather: { seed: 4321, archetype: 'mega_anvil' } });
  const ready = f.last('ready') as Extract<SceneryWorkerReply, { type: 'ready' }>;
  assert.equal(ready.snapshot.ready, true); assert.equal(ready.snapshot.initStats.ready, true);
  assert.equal(ready.snapshot.seed, '4321'); assert.equal(ready.snapshot.archetype, 'mega_anvil');
  assert.ok(f.types().includes('init-stage'));
  assert.equal(f.lastSnapshot()!.looping, false); assert.equal(f.rafs.size, 0);
  f.send({ type: 'resize', width: 400, height: 200, dpr: 2 });
  f.send({ type: 'presentation', presentation: { visible: true, width: 400, height: 200 } });
  assert.equal(f.lastSnapshot()!.looping, true); assert.equal(f.rafs.size, 1);
  f.frame(0);
  // The renderer caps the posted dpr by the sky profile; it must still exceed 1.
  assert.ok(f.canvas.width > 400 && f.canvas.width <= 800, `the posted dpr sizes the backing store (${f.canvas.width})`);
  f.send({ type: 'visibility', hidden: true });
  assert.equal(f.lastSnapshot()!.looping, false); assert.equal(f.rafs.size, 0);
  f.send({ type: 'visibility', hidden: false });
  assert.equal(f.lastSnapshot()!.looping, true);
  f.send({ type: 'dispose' });
});

test('per-frame stats snapshots are throttled to the protocol interval', t => {
  t.mock.method(performance, 'now', () => 1000);
  const f = fixture();
  f.init();
  f.send({ type: 'presentation', presentation: { visible: true, width: 400, height: 200 } });
  const before = f.replies.length;
  for (let i = 0; i < 12; i++) { f.advance(10); f.frame(i * 34); }
  assert.equal(f.replies.length, before, 'no snapshot inside the interval');
  f.advance(SCENERY_WORKER_STATS_INTERVAL_MS); f.frame(12 * 34);
  assert.equal(f.replies.length, before + 1); assert.equal(f.replies.at(-1)!.type, 'snapshot');
  assert.ok(f.lastSnapshot()!.stats.frames > 0);
  f.send({ type: 'dispose' });
});

test('reseed, weather, reduced motion, active and pointer commands reach the renderer', t => {
  t.mock.method(performance, 'now', () => 1000);
  const f = fixture();
  f.init({ weather: { seed: 10, archetype: 'mega_anvil' } });
  f.send({ type: 'presentation', presentation: { visible: true, width: 400, height: 200 } });
  f.send({ type: 'reseed', seed: 11 });
  assert.equal(f.lastSnapshot()!.seed, '11');
  f.send({ type: 'weather', payload: { seed: 99, archetype: 'cumulus_street' } });
  assert.deepEqual([f.lastSnapshot()!.seed, f.lastSnapshot()!.archetype], ['99', 'cumulus_street']);
  f.send({ type: 'active', active: false });
  assert.equal(f.lastSnapshot()!.looping, false);
  f.send({ type: 'active', active: true });
  assert.equal(f.lastSnapshot()!.looping, true);
  f.send({ type: 'pointer', nx: .5, ny: -.5 });
  f.send({ type: 'reduced-motion', reduced: true });
  f.advance(SCENERY_WORKER_STATS_INTERVAL_MS); f.frame(200);
  assert.equal(f.last('snapshot')!.type, 'snapshot');
  assert.equal(f.lastSnapshot()!.stats.fpsMode, 6, 'reduced motion drops to the 6 fps cadence');
  f.send({ type: 'frame-cost', ms: 5 });
  f.send({ type: 'dispose' });
});

test('context restoration posts context-restoring before the core rebuilds', t => {
  t.mock.method(performance, 'now', () => 1000);
  const f = fixture();
  f.init();
  f.send({ type: 'presentation', presentation: { visible: true, width: 400, height: 200 } });
  f.replies.length = 0;
  f.canvas.dispatchEvent(new Event('webglcontextlost', { cancelable: true }));
  const lost = f.last('context-lost') as Extract<SceneryWorkerReply, { type: 'context-lost' }>;
  assert.equal(lost.snapshot.contextLost, true);
  f.replies.length = 0;
  f.canvas.dispatchEvent(new Event('webglcontextrestored'));
  const types = f.types();
  assert.equal(types[0], 'context-restoring');
  assert.ok(types.indexOf('context-restored') > 0 && types.indexOf('ready') > types.indexOf('context-restored'), types.join());
  const restored = f.last('context-restored') as Extract<SceneryWorkerReply, { type: 'context-restored' }>;
  assert.equal(restored.snapshot.contextLost, false); assert.equal(restored.snapshot.initStats.ready, true);
  f.send({ type: 'dispose' });
});

test('shader-pack requests answer with their id and a snapshot', async () => {
  const f = fixture();
  f.init();
  f.send({ type: 'shader-pack', id: 7, source: null });
  f.send({ type: 'clear-quarantine' });
  for (let i = 0; i < 20 && !f.last('pack-result'); i++) await Promise.resolve();
  const result = f.last('pack-result') as Extract<SceneryWorkerReply, { type: 'pack-result' }>;
  assert.equal(result.id, 7); assert.equal(result.snapshot.ready, true);
  f.send({ type: 'dispose' });
});

test('dispose releases the context, acknowledges, closes and ignores later commands', () => {
  const f = fixture();
  f.init();
  f.send({ type: 'presentation', presentation: { visible: true, width: 400, height: 200 } });
  f.send({ type: 'dispose' });
  assert.equal(f.losses, 1); assert.equal(f.closed, 1); assert.equal(f.rafs.size, 0);
  assert.equal(f.replies.at(-1)!.type, 'disposed');
  const count = f.replies.length;
  f.send({ type: 'presentation', presentation: { visible: true } }); f.send({ type: 'dispose' });
  f.canvas.dispatchEvent(new Event('webglcontextrestored'));
  assert.equal(f.replies.length, count); assert.equal(f.closed, 1);
});
