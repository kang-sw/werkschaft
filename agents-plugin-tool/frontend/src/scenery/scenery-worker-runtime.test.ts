import test from 'node:test';
import assert from 'node:assert/strict';
import { createSceneryWorkerRuntime } from './scenery-worker-runtime.ts';
import type { SceneryWorkerCanvas, SceneryWorkerScope } from './scenery-worker-runtime.ts';
import { SCENERY_GL_FLAGS } from './scenery-renderer.ts';
import { createGroundRegistry } from './ground-registry.ts';
import { fakeGL } from './testing/sky-fixture.ts';
import { SCENERY_WORKER_STATS_INTERVAL_MS } from './worker-protocol.ts';
import type { SceneryWorkerCommand, SceneryWorkerReply, SceneryWorkerSnapshot } from './worker-protocol.ts';

import { recordingSkyGL } from '../shader-pack/testing/sky-gl.ts';
import { galleryPack } from '../shader-pack/testing/gallery-fixture.ts';
import { waitUntil } from '../../../internal/wstestutil/js/testwait.mjs';
import type { GroundFrameInput } from './types.ts';

const clock = () => new Date(2024, 6, 15, 12);

function fixture(options: { frames?: boolean; gl?: boolean; pack?: boolean } = {}) {
  const canvas = Object.assign(new EventTarget(), { width: 0, height: 0 }) as EventTarget & SceneryWorkerCanvas;
  const base = options.pack ? recordingSkyGL() : fakeGL();
  const inputs: GroundFrameInput[] = [];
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
  const registry = createGroundRegistry({ pasture: () => ({
    id: 'pasture', getCameraDefaults: () => ({ eye: [0, 2, 0], yaw: 0, pitch: 0, fovYDeg: 50 }),
    setQuality() {}, getGrassCount: () => 0, dispose() {},
    renderFrame(_camera, _sky, input) { if (input) inputs.push({ ...input }); return { drawCalls: 0, grassInstances: 0 }; },
    render() { return { drawCalls: 0, grassInstances: 0 }; },
  }) });
  const runtime = createSceneryWorkerRuntime(scope, { registry, now: clock });
  function send(command: SceneryWorkerCommand) { runtime.receive(command); }
  function init(extra: Partial<Extract<SceneryWorkerCommand, { type: 'init' }>> = {}) {
    send({ type: 'init', canvas: canvas as unknown as OffscreenCanvas, width: 0, height: 0, dpr: 1, hidden: false, active: true,
      weather: null, options: { groundId: 'pasture', reduced: false, shaderPack: null }, ...extra });
  }
  return {
    canvas, replies, rafs, timers, contexts, send, init, inputs, calls: base.calls,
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
  f.frame(100);
  assert.deepEqual([f.inputs.at(-1)!.pointerX, f.inputs.at(-1)!.pointerY, f.inputs.at(-1)!.pointerActive], [.75, .25, true]);
  f.send({ type: 'reduced-motion', reduced: true });
  assert.deepEqual([f.inputs.at(-1)!.pointerX, f.inputs.at(-1)!.pointerY, f.inputs.at(-1)!.pointerActive], [.5, .5, false]);
  f.advance(SCENERY_WORKER_STATS_INTERVAL_MS); f.frame(200);
  assert.equal(f.last('snapshot')!.type, 'snapshot');
  assert.equal(f.lastSnapshot()!.stats.fpsMode, 6, 'reduced motion drops to the 6 fps cadence');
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

test('static presentation resizes publish the final snapshot within the protocol interval with one draw', t => {
  t.mock.method(performance, 'now', () => 1000);
  const f = fixture();
  f.init({ options: { groundId: 'pasture', reduced: true, shaderPack: null } });
  f.send({ type: 'presentation', presentation: { visible: true, width: 380, height: 190 } });
  for (let i = 1; i <= 200 && f.rafs.size; i++) f.frame(i * 200);
  assert.equal(f.lastSnapshot()!.looping, false, 'initial sky transition settled');
  for (const [width, height] of [[400, 200], [420, 210], [460, 230]]) {
    const before = f.inputs.length;
    f.advance(1);
    f.send({ type: 'presentation', presentation: { visible: true, width, height } });
    assert.equal(f.inputs.length, before + 1);
    assert.equal(f.replies.at(-1)!.type, 'snapshot', 'static draw publishes immediately, before the 250ms throttle');
    assert.equal(f.lastSnapshot()!.looping, false);
    assert.deepEqual([f.lastSnapshot()!.stats.width, f.lastSnapshot()!.stats.height], [width, height]);
    assert.equal(f.lastSnapshot()!.stats.frames, f.inputs.length);
    assert.equal(f.rafs.size, 0);
  }
  const before = f.inputs.length, backingWidth = f.canvas.width;
  f.send({ type: 'resize', width: 460, height: 230, dpr: 2 });
  assert.equal(f.inputs.length, before + 1, 'DPR-only resize draws exactly once');
  assert.ok(f.canvas.width > backingWidth);
  assert.equal(f.lastSnapshot()!.stats.frames, f.inputs.length);
  assert.equal(f.lastSnapshot()!.looping, false);
  assert.equal(f.rafs.size, 0);
  f.send({ type: 'dispose' });
});

test('real gallery revision quarantines on cost and renders again after Reload', async t => {
  t.mock.method(performance, 'now', () => 1000);
  const f = fixture({ pack: true });
  t.after(() => f.send({ type: 'dispose' }));
  f.init();
  f.send({ type: 'presentation', presentation: { visible: true, width: 400, height: 200 } });
  const source = galleryPack();
  const marker = '0.123457';
  source.text['out.glsl'] = source.text['out.glsl']!.replace('void main(){', `void main(){float q=${marker};`);
  f.send({ type: 'shader-pack', id: 8, source });
  await waitUntil('pack result', () => !!f.last('pack-result'));
  const result = f.last('pack-result') as Extract<SceneryWorkerReply, { type: 'pack-result' }>;
  assert.equal(result.id, 8);
  assert.equal(result.outcome?.ok, true, JSON.stringify(result.outcome));
  const committed = () => f.replies.filter(r => r.type === 'pack-event' && r.event.type === 'committed');
  assert.equal(committed().length, 1);
  assert.equal(result.snapshot.stats.pack!.rev, source.rev);
  f.send({ type: 'frame-cost', ms: 1000 });
  for (let frame = 1; frame <= 12; frame++) { f.advance(1000); f.frame(frame * 1000); }
  const quarantine = f.replies.find(r => r.type === 'pack-event' && r.event.type === 'quarantine');
  assert.ok(quarantine && quarantine.type === 'pack-event' && quarantine.event.type === 'quarantine');
  assert.equal(quarantine.event.rev, source.rev);
  assert.equal(quarantine.snapshot.stats.pack, null);
  f.send({ type: 'frame-cost', ms: 0 });
  f.send({ type: 'clear-quarantine' });
  await waitUntil('retained revision recommits', () => committed().length === 2);
  const groundFrames = f.inputs.length;
  for (let frame = 0; frame < 3; frame++) {
    const start = f.calls.length;
    f.advance(SCENERY_WORKER_STATS_INTERVAL_MS); f.frame(14000 + frame * SCENERY_WORKER_STATS_INTERVAL_MS);
    // Require the marked pack program, so sky bakes cannot satisfy this draw.
    let marked = false;
    assert.ok(f.calls.slice(start).some(({ name, args }) => {
      if (name === 'useProgram') {
        const program = args[0] as { shaders: { source: string }[] } | null;
        marked = !!program?.shaders.some(shader => shader.source.includes(marker));
      }
      return marked && name === 'drawArrays';
    }), `the retained gallery pack drew frame ${frame + 1}`);
    assert.equal(f.lastSnapshot()!.stats.pack!.rev, source.rev);
    assert.equal(f.inputs.length, groundFrames, 'the committed pack replaces safe-ground rendering');
    assert.equal(f.lastSnapshot()!.looping, true);
    assert.equal(f.replies.filter(r => r.type === 'pack-event' && r.event.type === 'quarantine').length, 1,
      'three recovered pack frames must not trigger a second quarantine');
    assert.equal(committed().length, 2, 'the same retained revision stays committed');
  }
  assert.equal(f.types().includes('failed'), false);
});

test('repaint-still redraws a resized paused scene once', t => {
  t.mock.method(performance, 'now', () => 1000);
  const f = fixture();
  f.init();
  const presentation = { visible: true, width: 400, height: 200 };
  f.send({ type: 'presentation', presentation });
  f.frame(0);
  f.send({ type: 'presentation', presentation: { ...presentation, paused: true } });
  const draws = f.inputs.length, width = f.canvas.width;
  f.send({ type: 'resize', width: 400, height: 200, dpr: 2 });
  assert.equal(f.inputs.length, draws);
  f.send({ type: 'repaint-still' }); f.send({ type: 'repaint-still' });
  assert.equal(f.inputs.length, draws + 1); assert.ok(f.canvas.width > width);
  assert.equal(f.inputs.at(-1)!.dt, 0);
  assert.equal(f.lastSnapshot()!.stats.frames, f.inputs.length); assert.equal(f.lastSnapshot()!.looping, false);
  assert.equal(f.rafs.size, 0); assert.equal(f.timers.size, 0);
  f.send({ type: 'dispose' });
});

test('a worker restore that precedes reactivation paints one still once re-engaged', async t => {
  t.mock.method(performance, 'now', () => 1000);
  for (const asyncInit of [false, true]) {
    const f = fixture();
    f.init({ options: { groundId: 'pasture', reduced: false, shaderPack: null, asyncInit } });
    if (asyncInit) await waitUntil('cold init', () => !!f.last('ready'));
    const presentation = { visible: true, width: 400, height: 200 };
    f.send({ type: 'presentation', presentation });
    f.frame(0);
    f.send({ type: 'presentation', presentation: { ...presentation, paused: true } });
    const draws = f.inputs.length;
    f.canvas.dispatchEvent(new Event('webglcontextlost', { cancelable: true }));
    f.send({ type: 'active', active: false });
    f.replies.length = 0;
    f.canvas.dispatchEvent(new Event('webglcontextrestored'));
    assert.deepEqual(f.types(), ['context-restoring']); assert.equal(f.inputs.length, draws);
    f.send({ type: 'active', active: true });
    if (asyncInit) await waitUntil('restored still', () => !!f.last('context-restored'));
    assert.ok(f.last('context-restored')); assert.equal(f.inputs.length, draws + 1);
    assert.equal(f.rafs.size, 0); assert.equal(f.timers.size, 0);
    f.send({ type: 'dispose' });
  }
});
