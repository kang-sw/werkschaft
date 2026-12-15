import test from 'node:test';
import assert from 'node:assert/strict';
import { mountSceneryWorkerProxy, SCENERY_WORKER_DISPOSE_GRACE_MS } from './scenery-worker-proxy.ts';
import type { SceneryWorkerProxy } from './scenery-worker-proxy.ts';
import type { HostOptions } from './scenery-host.ts';
import type { SceneryHostHandle, SceneryInitStats, WeatherStatePayload } from './types.ts';
import type { ShaderPackEngineEvent, ShaderPackLoadOutcome } from '../shader-pack/engine-types.ts';
import type { ShaderPackSource } from '../shader-pack/contract-types.ts';
import { fakeHost, fakeLeaseRegistry, fakeScheduler, snapshotOf } from './testing/worker-doubles.ts';
import type { FakeElement, FakeWindowOptions, FakeWorker } from './testing/worker-doubles.ts';
import type { SceneryWorkerCommand } from './worker-protocol.ts';

function fakeInner() {
  const calls: [string, ...unknown[]][] = [];
  const listeners = new Set<(event: ShaderPackEngineEvent) => void>();
  const handle: SceneryHostHandle = {
    setShaderPack(source) { calls.push(['setShaderPack', source]); return Promise.resolve({ ok: true, id: 'inner', layer: 'installed', rev: 'r1' } as ShaderPackLoadOutcome); },
    onShaderPackEvent(listener) { listeners.add(listener); return () => listeners.delete(listener); },
    clearQuarantine() { calls.push(['clearQuarantine']); },
    setPresentation(value) { calls.push(['setPresentation', value]); },
    setPointer(nx, ny) { calls.push(['setPointer', nx, ny]); },
    getInitStats: () => ({ ready: true, failed: false, contextLost: false, parallelCompile: false, taskCount: 7, maxTaskMs: 0, totalInitMs: 0, stages: [] }),
    getStats: () => ({ frames: 99, fpsMode: 30, idle: false, seed: 5, archetype: 'inner', width: 1, height: 1, pack: null }),
    isReady: () => true,
    isContextLost: () => false,
    setActive(value) { calls.push(['setActive', value]); },
    reseed() { calls.push(['reseed']); return 77; },
    applyWeatherState(payload) { calls.push(['applyWeatherState', payload]); },
    dispose() { calls.push(['dispose']); },
  };
  return { handle, calls, listeners, emit(event: ShaderPackEngineEvent) { for (const fn of [...listeners]) fn(event); } };
}

function fixture(options: FakeWindowOptions & { canvas?: boolean; scheduler?: boolean; lease?: boolean; retained?: WeatherStatePayload | null; host?: Partial<HostOptions> } = {}) {
  const { win, doc, host, canvas: existing } = fakeHost(options);
  let rafCalls = 0;
  // Main-thread frame requests are counted, never served: worker mode must not use them.
  win.requestAnimationFrame = () => { rafCalls++; return 0; };
  const scheduler = options.scheduler ? fakeScheduler() : null;
  if (scheduler) win.wsLayoutScheduler = scheduler;
  const leases = options.lease === false ? null : fakeLeaseRegistry();
  if (leases) win.wsActivityLease = leases;
  const events: [string, ...unknown[]][] = [];
  const inners: ReturnType<typeof fakeInner>[] = [];
  const mainOptions: HostOptions[] = [];
  let disposedProxies = 0;
  const hostOptions: HostOptions = {
    host: host as unknown as HTMLElement, externalPresentation: true, asyncInit: true, groundId: 'meadow', reduced: false,
    t: key => key,
    onInitStage: (stage, ms) => events.push(['stage', stage, ms]),
    onReady: stats => events.push(['ready', stats]),
    onContextLost: () => events.push(['lost']),
    onContextRestored: stats => events.push(['restored', stats]),
    onFallback: reason => events.push(['fallback', reason]),
    ...options.host,
  };
  const proxy: SceneryWorkerProxy = mountSceneryWorkerProxy(hostOptions, {
    source: '/* scenery worker */',
    mountMain(value) { mainOptions.push(value); const inner = fakeInner(); inners.push(inner); return inner.handle; },
    retainedWeather: () => options.retained === undefined ? null : options.retained,
    onDispose: () => { disposedProxies++; },
  });
  return {
    win, doc, host, existing, proxy, scheduler, leases, events, inners, mainOptions, hostOptions,
    get rafCalls() { return rafCalls; },
    get disposedProxies() { return disposedProxies; },
    get canvas() { return host.querySelector('canvas')!; },
    get worker() { return win.worker; },
  };
}

const flushMicrotasks = () => new Promise<void>(resolve => queueMicrotask(resolve));

test('init starts a named classic blob worker, transfers the canvas and posts the cloneable options', () => {
  const f = fixture({ dpr: 2, retained: { weather: 'rain' }, host: { shaderPack: null, idleAfterMs: 4000 } });
  assert.equal(f.win.workers.length, 1);
  assert.deepEqual(f.worker.options, { type: 'classic', name: 'scenery' });
  assert.equal(f.worker.url, f.win.urls[0]); assert.deepEqual(f.win.revoked, []);
  const canvas = f.canvas;
  assert.equal(canvas.className, 'gl-scenery-canvas'); assert.equal(canvas.getAttribute('aria-hidden'), 'true');
  assert.equal(canvas.transferred, true);
  const [first] = f.worker.posted;
  assert.equal(first!.message.type, 'init');
  const init = first!.message as Extract<SceneryWorkerCommand, { type: 'init' }>;
  assert.deepEqual(first!.transfer, [init.canvas]);
  assert.deepEqual({ ...init, canvas: undefined }, {
    type: 'init', canvas: undefined, width: 0, height: 0, dpr: 2, hidden: false, active: true, weather: { weather: 'rain' },
    options: { groundId: 'meadow', idleAfterMs: 4000, asyncInit: true, shaderPack: null, reduced: false },
  });
  // Before the first snapshot: not ready, empty init stats, stats from the mirrored weather/seed.
  assert.equal(f.proxy.isReady(), false); assert.equal(f.proxy.isContextLost(), false);
  assert.deepEqual(f.proxy.getInitStats().stages, []); assert.equal(f.proxy.getInitStats().ready, false);
  const stats = (canvas as unknown as { __wsSceneryStats: ReturnType<SceneryHostHandle['getStats']> }).__wsSceneryStats;
  assert.equal(stats.frames, 0); assert.equal(String(stats.seed), f.host.getAttribute('data-scenery-seed'));
  assert.equal(f.host.getAttribute('data-scenery-archetype'), canvas.getAttribute('data-scenery-archetype'));
  assert.equal(f.proxy.workerMode(), true);
  f.proxy.dispose();
});

test('snapshots drive the synchronous getters and DOM mirrors, writing attributes only on change', () => {
  const f = fixture({ canvas: true });
  const initStats: SceneryInitStats = { ready: true, failed: false, contextLost: false, parallelCompile: true, taskCount: 3, maxTaskMs: 4, totalInitMs: 9, stages: [{ name: 'sky', ms: 4 }] };
  f.worker.reply({ type: 'init-stage', stage: 'sky', ms: 4 });
  f.worker.reply({ type: 'ready', snapshot: snapshotOf({ ready: true, initStats, seed: '42', archetype: 'mega_anvil', stats: { frames: 3, seed: 42 } }) });
  assert.deepEqual(f.events, [['stage', 'sky', 4], ['ready', initStats]]);
  assert.notEqual(f.events[1]![1], initStats);
  assert.equal(f.proxy.isReady(), true); assert.equal(f.proxy.getStats().frames, 3);
  assert.equal((f.canvas as unknown as { __wsSceneryStats: { frames: number } }).__wsSceneryStats.frames, 3);
  for (const target of [f.host, f.canvas]) {
    assert.equal(target.getAttribute('data-scenery-seed'), '42'); assert.equal(target.getAttribute('data-scenery-archetype'), 'mega_anvil');
  }
  const writes = f.host.attributeWrites + f.canvas.attributeWrites;
  f.worker.reply({ type: 'snapshot', snapshot: snapshotOf({ ready: true, seed: '42', archetype: 'mega_anvil', stats: { frames: 9 } }) });
  assert.equal(f.host.attributeWrites + f.canvas.attributeWrites, writes);
  assert.equal(f.proxy.getStats().frames, 9);
  (f.canvas as unknown as { __wsShaderPackFrameCost: (ms: number) => void }).__wsShaderPackFrameCost(12);
  (f.canvas as unknown as { __wsShaderPackFrameCost: (ms: number) => void }).__wsShaderPackFrameCost(Number.NaN);
  assert.deepEqual(f.worker.messages('frame-cost'), [{ type: 'frame-cost', ms: 12 }, { type: 'frame-cost', ms: 0 }]);
  f.proxy.dispose();
  assert.equal(f.canvas.getAttribute('data-owner'), 'manager', 'an existing canvas stays in place');
});

test('presentation posts resize only when width, height or dpr change; resolution changes re-arm', () => {
  const f = fixture({ dpr: 1 });
  f.proxy.setPresentation({ visible: true, width: 400, height: 200 });
  f.proxy.setPresentation({ visible: true, width: 400, height: 200, dragging: true });
  f.proxy.setPresentation({ visible: false });
  const sent = f.worker.posted.slice(1).map(entry => entry.message);
  assert.deepEqual(sent, [
    { type: 'resize', width: 400, height: 200, dpr: 1 },
    { type: 'presentation', presentation: { visible: true, width: 400, height: 200 } },
    { type: 'presentation', presentation: { visible: true, width: 400, height: 200, dragging: true } },
    { type: 'presentation', presentation: { visible: false } },
  ]);
  const query = f.win.queries.get('(resolution: 1dppx)')!;
  assert.equal(query.listenerCount, 1);
  f.win.devicePixelRatio = 2; query.flip(false);
  assert.equal(query.listenerCount, 0);
  assert.equal(f.win.queries.get('(resolution: 2dppx)')!.listenerCount, 1);
  assert.deepEqual(f.worker.messages('resize').at(-1), { type: 'resize', width: 400, height: 200, dpr: 2 });
  f.proxy.dispose();
  assert.equal(f.win.queries.get('(resolution: 2dppx)')!.listenerCount, 0);
});

test('document visibility, reduced motion and setActive are forwarded', () => {
  const f = fixture();
  f.doc.hidden = true; f.doc.dispatchEvent(new Event('visibilitychange'));
  f.doc.dispatchEvent(new Event('ws-page-visibility'));
  f.doc.hidden = false; f.doc.dispatchEvent(new Event('ws-page-visibility'));
  f.win.queries.get('(prefers-reduced-motion: reduce)')!.flip(true);
  f.proxy.setActive(false);
  assert.deepEqual(f.worker.posted.slice(1).map(entry => entry.message), [
    { type: 'visibility', hidden: true }, { type: 'visibility', hidden: false },
    { type: 'reduced-motion', reduced: true }, { type: 'active', active: false },
  ]);
  f.proxy.dispose();
  f.doc.hidden = true; f.doc.dispatchEvent(new Event('visibilitychange'));
  assert.equal(f.worker.messages('visibility').length, 2);
});

test('pointer samples coalesce to one post per scheduler write phase', () => {
  const f = fixture({ scheduler: true });
  f.proxy.setPointer(.1, .2); f.proxy.setPointer(.3, .4); f.proxy.setPointer(-.5, .6);
  assert.equal(f.scheduler!.jobs.length, 1);
  assert.equal(f.scheduler!.jobs[0]!.owner, 'scenery-worker');
  assert.equal(f.worker.messages('pointer').length, 0);
  f.scheduler!.flush();
  assert.deepEqual(f.worker.messages('pointer'), [{ type: 'pointer', nx: -.5, ny: .6 }]);
  f.proxy.setPointer(null, null); f.scheduler!.flush();
  assert.deepEqual(f.worker.messages('pointer').at(-1), { type: 'pointer', nx: null, ny: null });
  f.proxy.setPointer(.9, .9); f.proxy.dispose();
  assert.equal(f.scheduler!.jobs.at(-1)!.cancelled, true);
  f.scheduler!.flush();
  assert.equal(f.worker.messages('pointer').length, 2);
});

test('without a scheduler pointer samples coalesce through one microtask', async () => {
  const f = fixture();
  f.proxy.setPointer(.1, .2); f.proxy.setPointer(.3, .4);
  assert.equal(f.worker.messages('pointer').length, 0);
  await flushMicrotasks();
  assert.deepEqual(f.worker.messages('pointer'), [{ type: 'pointer', nx: .3, ny: .4 }]);
  f.proxy.dispose();
});

test('weather and reseed apply attributes synchronously and post the main-thread choice', () => {
  const f = fixture();
  f.proxy.applyWeatherState({ seed: 4321, archetype: 'mega_anvil' });
  assert.equal(f.host.getAttribute('data-scenery-seed'), '4321'); assert.equal(f.canvas.getAttribute('data-scenery-archetype'), 'mega_anvil');
  assert.deepEqual(f.worker.messages('weather'), [{ type: 'weather', payload: { seed: 4321, archetype: 'mega_anvil' } }]);
  const next = f.proxy.reseed();
  assert.equal(next, 4322);
  assert.equal(f.host.getAttribute('data-scenery-seed'), '4322'); assert.equal(f.canvas.getAttribute('data-scenery-seed'), '4322');
  assert.deepEqual(f.worker.messages('reseed'), [{ type: 'reseed', seed: 4322 }]);
  f.proxy.applyWeatherState(null);
  assert.deepEqual(f.worker.messages('weather').at(-1), { type: 'weather', payload: null });
  f.proxy.dispose();
});

test('shader packs resolve on pack-result and events fire after their snapshot is applied', async () => {
  const f = fixture();
  const pack = { id: 'p', layer: 'installed', rev: 'r2' } as const;
  const seen: [string, unknown][] = [];
  const unsubscribe = f.proxy.onShaderPackEvent(event => seen.push([event.type, f.proxy.getStats().pack]));
  const source = { id: 'p', layer: 'installed', rev: 'r2', manifest: {}, manifestText: '{}', text: {}, images: {} } as unknown as ShaderPackSource;
  const result = f.proxy.setShaderPack(source);
  const posted = f.worker.messages('shader-pack')[0] as { id: number; source: unknown };
  assert.equal(posted.source, source);
  f.worker.reply({ type: 'pack-event', event: { type: 'committed', ...pack }, snapshot: snapshotOf({ stats: { pack } }) });
  assert.deepEqual(seen, [['committed', pack]]);
  f.worker.reply({ type: 'pack-result', id: posted.id, outcome: { ok: true, ...pack }, snapshot: snapshotOf({ stats: { pack, frames: 4 } }) });
  assert.deepEqual(await result, { ok: true, ...pack });
  assert.equal(f.proxy.getStats().frames, 4);
  unsubscribe();
  f.worker.reply({ type: 'pack-event', event: { type: 'quality', level: 'low' } as ShaderPackEngineEvent, snapshot: snapshotOf() });
  assert.equal(seen.length, 1);
  f.proxy.clearQuarantine();
  assert.deepEqual(f.worker.messages('clear-quarantine'), [{ type: 'clear-quarantine' }]);
  const pending = f.proxy.setShaderPack(null);
  f.proxy.dispose();
  assert.equal(await pending, null);
});

test('context replies reach the owner and restoring dispatches the canvas event first', () => {
  const f = fixture({ canvas: true });
  const order: string[] = [];
  f.canvas.addEventListener('webglcontextrestored', () => order.push('captured'));
  f.worker.reply({ type: 'context-lost', snapshot: snapshotOf({ contextLost: true }) });
  assert.equal(f.proxy.isContextLost(), true);
  f.worker.reply({ type: 'context-restoring' });
  order.push('after-dispatch');
  const restored = snapshotOf({ ready: true, initStats: { ...snapshotOf().initStats, ready: true, taskCount: 2 } });
  f.worker.reply({ type: 'context-restored', snapshot: restored });
  f.worker.reply({ type: 'failed', reason: 'webgl2-init-failed', snapshot: snapshotOf() });
  assert.deepEqual(order, ['captured', 'after-dispatch']);
  assert.deepEqual(f.events.map(event => event[0]), ['lost', 'restored', 'fallback']);
  assert.equal((f.events[1]![1] as SceneryInitStats).taskCount, 2);
  assert.deepEqual(f.events[2], ['fallback', 'webgl2-init-failed']);
  f.proxy.dispose();
});

test('unsupported falls back to the main thread on a fresh canvas and delegates every method', async () => {
  const f = fixture({ canvas: true });
  const original = f.canvas;
  const outer = f.proxy;
  f.proxy.setPresentation({ visible: true, width: 300, height: 150 });
  f.proxy.setActive(false);
  f.proxy.applyWeatherState({ weather: 'snow' });
  const forwarded: string[] = [];
  f.proxy.onShaderPackEvent(event => forwarded.push(event.type));
  const older = f.proxy.setShaderPack(null);
  const source = { id: 'q' } as unknown as ShaderPackSource;
  const latest = f.proxy.setShaderPack(source);
  f.worker.reply({ type: 'unsupported', reason: 'webgl2-unavailable' });
  assert.equal(f.worker.terminated, 1); assert.deepEqual(f.win.revoked, [f.worker.url]);
  assert.equal(f.proxy, outer); assert.equal(f.proxy.workerMode(), false);
  const fresh = f.canvas;
  assert.notEqual(fresh, original); assert.equal(original.parentNode, null);
  assert.equal(fresh.className, 'gl-scenery-canvas'); assert.equal(fresh.getAttribute('aria-hidden'), 'true');
  assert.equal(fresh.getAttribute('data-owner'), 'manager'); assert.equal(fresh.transferred, false);
  assert.equal(f.mainOptions.length, 1); assert.equal(f.mainOptions[0], f.hostOptions);
  const inner = f.inners[0]!;
  assert.deepEqual(inner.calls.slice(0, 4), [
    ['setPresentation', { visible: true, width: 300, height: 150 }], ['setActive', false],
    ['applyWeatherState', { weather: 'snow' }], ['setShaderPack', source],
  ]);
  assert.deepEqual(await older, { ok: false, superseded: true });
  assert.deepEqual(await latest, { ok: true, id: 'inner', layer: 'installed', rev: 'r1' });
  inner.emit({ type: 'quality', level: 'high' } as ShaderPackEngineEvent);
  assert.deepEqual(forwarded, ['quality']);
  inner.calls.length = 0;
  f.proxy.setPointer(.5, .5); f.proxy.setPresentation({ visible: true }); f.proxy.clearQuarantine();
  assert.equal(f.proxy.reseed(), 77); f.proxy.applyWeatherState(null); f.proxy.setActive(true);
  assert.equal(f.proxy.getStats().frames, 99); assert.equal(f.proxy.getInitStats().taskCount, 7); assert.equal(f.proxy.isReady(), true);
  assert.deepEqual(inner.calls.map(call => call[0]), ['setPointer', 'setPresentation', 'clearQuarantine', 'reseed', 'applyWeatherState', 'setActive']);
  const posted = f.worker.posted.length;
  f.worker.reply({ type: 'ready', snapshot: snapshotOf({ ready: true }) });
  f.worker.reply({ type: 'unsupported', reason: 'webgl2-unavailable' });
  assert.equal(f.mainOptions.length, 1); assert.equal(f.worker.posted.length, posted);
  assert.deepEqual(f.events, []);
  f.proxy.dispose();
  assert.deepEqual(inner.calls.at(-1), ['dispose']);
  assert.equal(fresh.parentNode, f.host, 'a manager-owned canvas stays');
});

test('a worker error event falls back and a created canvas is replaced, then removed on dispose', () => {
  const f = fixture();
  const original = f.canvas;
  f.worker.fail();
  assert.equal(f.proxy.workerMode(), false); assert.equal(f.worker.terminated, 1);
  assert.notEqual(f.canvas, original); assert.equal(f.canvas.className, 'gl-scenery-canvas');
  const fresh = f.canvas;
  f.proxy.dispose();
  assert.equal(fresh.parentNode, null); assert.equal(f.host.children.length, 0);
});

test('an init post the structured clone refuses falls back after the transfer', () => {
  const g = fakeHost({ canvas: true });
  const inner = fakeInner();
  const Base = g.win.Worker as new (url: string, options?: WorkerOptions) => FakeWorker;
  g.win.Worker = class extends Base {
    constructor(url: string, options?: WorkerOptions) { super(url, options); this.throwOnPost = message => message.type === 'init'; }
  };
  const proxy = mountSceneryWorkerProxy({ host: g.host as unknown as HTMLElement, externalPresentation: true }, {
    source: 'x', mountMain: () => inner.handle, retainedWeather: () => null,
  });
  assert.equal(proxy.workerMode(), false);
  assert.equal(g.win.worker.terminated, 1); assert.deepEqual(g.win.revoked, [g.win.worker.url]);
  assert.notEqual(g.host.querySelector('canvas'), g.canvas);
  proxy.dispose();
});

test('a failed transfer or worker start mounts the main thread on the untouched canvas', () => {
  for (const mode of ['transfer', 'worker'] as const) {
    const g = fakeHost({ canvas: true, workerThrows: mode === 'worker' });
    g.canvas!.failTransfer = mode === 'transfer';
    const mains: HostOptions[] = [];
    const inner = fakeInner();
    const proxy = mountSceneryWorkerProxy({ host: g.host as unknown as HTMLElement, externalPresentation: true }, {
      source: 'x', mountMain: value => { mains.push(value); return inner.handle; }, retainedWeather: () => null,
    });
    assert.equal(proxy.workerMode(), false, mode); assert.equal(mains.length, 1, mode);
    assert.equal(g.host.querySelector('canvas'), g.canvas, mode);
    assert.equal(g.win.urls.length, 1, mode); assert.deepEqual(g.win.revoked, g.win.urls, mode);
    if (mode === 'transfer') assert.equal(g.win.worker.terminated, 1);
    proxy.dispose();
  }
  // A canvas the proxy created is withdrawn so the main-thread host creates and owns its own.
  const g = fakeHost({ workerThrows: true });
  const proxy = mountSceneryWorkerProxy({ host: g.host as unknown as HTMLElement, externalPresentation: true }, {
    source: 'x', mountMain: () => { assert.equal(g.host.querySelector('canvas'), null); return fakeInner().handle; }, retainedWeather: () => null,
  });
  proxy.dispose();
});

test('dispose posts dispose and terminates on the ack; the blob URL is revoked only then', () => {
  const f = fixture();
  const url = f.worker.url;
  f.proxy.setPresentation({ visible: true, width: 10, height: 10 });
  assert.deepEqual(f.win.revoked, []);
  f.proxy.dispose(); f.proxy.dispose();
  assert.deepEqual(f.worker.messages('dispose'), [{ type: 'dispose' }]);
  assert.equal(f.worker.terminated, 0); assert.deepEqual(f.win.revoked, []);
  assert.equal(f.host.children.length, 0, 'the created canvas is removed');
  assert.equal(f.disposedProxies, 1);
  f.worker.reply({ type: 'disposed' });
  assert.equal(f.worker.terminated, 1); assert.deepEqual(f.win.revoked, [url]);
  assert.equal(f.win.timers.size, 0);
  f.proxy.setPresentation({ visible: true }); f.proxy.setPointer(1, 1); f.proxy.applyWeatherState(null);
  assert.equal(f.worker.messages('dispose').length, 1);
  assert.equal(f.worker.posted.at(-1)!.message.type, 'dispose');
});

test('dispose without an ack terminates after the grace timer', () => {
  const f = fixture();
  f.proxy.dispose();
  const [timer] = [...f.win.timers.values()];
  assert.equal(timer!.delay, SCENERY_WORKER_DISPOSE_GRACE_MS);
  assert.equal(f.worker.terminated, 0);
  f.win.runTimers();
  assert.equal(f.worker.terminated, 1); assert.deepEqual(f.win.revoked, [f.worker.url]);
  f.worker.reply({ type: 'disposed' });
  assert.equal(f.worker.terminated, 1); assert.equal(f.win.revoked.length, 1);
});

test('the activity lease reports raf 1 only while the worker loop runs', () => {
  const f = fixture();
  const lease = f.leases!.leases[0]!;
  assert.equal(lease.spec.owner, 'scenery-worker'); assert.equal(lease.spec.surface, 'scenery:worker');
  assert.equal(lease.spec.releaseCondition, 'scenery hidden | paused | inactive | disposed');
  assert.deepEqual(lease.resources, [{ raf: 0 }]);
  assert.equal(lease.spec.isActive!(), false);
  f.proxy.setPresentation({ visible: true, width: 10, height: 10 });
  assert.equal(lease.spec.isActive!(), true);
  f.worker.reply({ type: 'snapshot', snapshot: snapshotOf({ looping: true }) });
  f.worker.reply({ type: 'snapshot', snapshot: snapshotOf({ looping: true }) });
  f.worker.reply({ type: 'snapshot', snapshot: snapshotOf({ looping: false }) });
  assert.deepEqual(lease.resources, [{ raf: 0 }, { raf: 1 }, { raf: 0 }]);
  f.proxy.setPresentation({ visible: true, paused: true });
  assert.equal(lease.spec.isActive!(), false);
  f.proxy.setPresentation({ visible: true, paused: false }); f.proxy.setActive(false);
  assert.equal(lease.spec.isActive!(), false);
  assert.ok(lease.syncs >= 3);
  f.proxy.dispose();
  assert.equal(lease.disposed, 1);
});

test('worker mode never requests a main-thread animation frame', async () => {
  for (const scheduler of [false, true]) {
    const f = fixture({ scheduler });
    f.worker.reply({ type: 'ready', snapshot: snapshotOf({ ready: true, looping: true }) });
    for (let i = 0; i < 20; i++) {
      f.proxy.setPresentation({ visible: true, width: 100 + i, height: 50 });
      f.proxy.setPointer(i / 20, -i / 20);
      f.worker.reply({ type: 'snapshot', snapshot: snapshotOf({ ready: true, looping: true, stats: { frames: i } }) });
    }
    f.scheduler?.flush();
    await flushMicrotasks();
    f.proxy.reseed(); f.proxy.applyWeatherState({ weather: 'fog' }); f.proxy.setActive(false); f.proxy.setActive(true);
    f.doc.hidden = true; f.doc.dispatchEvent(new Event('visibilitychange'));
    f.proxy.dispose(); f.worker.reply({ type: 'disposed' });
    assert.equal(f.rafCalls, 0, `scheduler=${scheduler}`);
    assert.ok(f.worker.messages('pointer').length >= 1);
  }
});

test('a missing activity-lease registry is tolerated', () => {
  const f = fixture({ lease: false });
  f.worker.reply({ type: 'snapshot', snapshot: snapshotOf({ looping: true }) });
  f.proxy.dispose();
  assert.equal((f.host as FakeElement).children.length, 0);
});
