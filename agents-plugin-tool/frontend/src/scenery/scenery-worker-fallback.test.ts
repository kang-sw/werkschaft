import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import test, { type TestContext } from 'node:test';
import { setImmediate } from 'node:timers/promises';
import { galleryPack } from '../shader-pack/testing/gallery-fixture.ts';
import type { ShaderPackSource } from '../shader-pack/contract-types.ts';
import type { ShaderPackEngineEvent } from '../shader-pack/engine-types.ts';
import { mount, type HostOptions, type MainHostOptions } from './scenery-host.ts';
import { mountSceneryWorkerProxy } from './scenery-worker-proxy.ts';
import { packHostFixture } from './testing/pack-host-fixture.ts';
import { type FakeElement, fakeHost, snapshotOf } from './testing/worker-doubles.ts';

const visible = { visible: true, width: 320, height: 180, paused: false };
const identity = ({ id, layer, rev }: ShaderPackSource) => ({ id, layer, rev });
const marker = '0.123457';

function revision(rev: string) {
  const source = galleryPack();
  source.rev = rev;
  source.text['out.glsl'] = source.text['out.glsl']!.replace('void main(){', `void main(){float q=${marker};`);
  return source;
}

function fixture(t: TestContext, options: Partial<HostOptions> = {}) {
  // Control both frame and watchdog time so CPU contention can't skip a draw.
  t.mock.method(performance, 'now', () => 1000);
  const host = options.host ? options.host as unknown as FakeElement : fakeHost({ canvas: true }).host;
  const win = host.ownerDocument.defaultView, canvas = host.querySelector('canvas');
  const gl = packHostFixture();
  const timeline: string[] = [];
  const mounts: MainHostOptions[] = [];
  const events: ShaderPackEngineEvent[] = [];
  const proxy = mountSceneryWorkerProxy({
    host: host as unknown as HTMLElement, externalPresentation: true, asyncInit: true, reduced: false,
    groundId: 'pasture', onReady: () => timeline.push('ready'), onFallback: reason => timeline.push(reason),
    ...options,
  }, {
    source: '/* worker */', retainedWeather: () => null,
    mountMain(main) {
      timeline.push('mount');
      mounts.push(main);
      return mount({
        ...gl.options, ...main,
        glFactory: fresh => new Proxy(gl.gl, {
          get(target, key) { return key === 'canvas' ? fresh : Reflect.get(target, key); },
        }),
        yieldTask: () => Promise.resolve(),
      });
    },
  });
  proxy.onShaderPackEvent(event => events.push(event));
  // When the dashboard supplies its background, it owns presentation and disposal.
  if (!options.host) {
    t.after(() => proxy.dispose());
    proxy.setPresentation(visible);
  }
  const worker = win.worker;
  return {
    win, worker, proxy, gl, timeline, mounts, events, host, original: canvas!,
    get canvas() { return host.querySelector('canvas')!; },
    packCompiles: () => gl.r.calls.filter(c => c.name === 'shaderSource' && String(c.args[1]).includes(marker)).length,
    quarantine(source: ShaderPackSource) {
      worker.reply({ type: 'pack-event', snapshot: snapshotOf(),
        event: { type: 'quarantine', reason: 'slow-frames', ...identity(source) } });
    },
    async fail() {
      worker.fail();
      // All init tasks yield to resolved promises. Drain them to completion or
      // the renderer's resume barrier, including the deliberately disabled case.
      await setImmediate();
      assert.equal(proxy.workerMode(), false);
      assert.equal(mounts.length, 1);
    },
  };
}

for (const enabled of [true, false]) {
  test(`context loss then worker error restores the fresh canvas before mount while ${enabled ? 'enabled' : 'disabled'}`, async t => {
    let lost = false, selected = true;
    function sync() {
      const engaged = selected && !lost;
      if (!engaged) f.proxy.setActive(false);
      f.proxy.setPresentation({ ...visible, visible: engaged, paused: !engaged });
      if (engaged) f.proxy.setActive(true);
    }
    const f = fixture(t, {
      shaderPack: revision('initial'),
      onContextLost() { lost = true; sync(); },
    });
    // Node EventTarget has no ancestor capture. Attach the manager callback
    // at replacement so it can only hear a notification on the inserted canvas.
    const replace = f.host.replaceChild.bind(f.host);
    f.host.replaceChild = (fresh, previous) => {
      const old = replace(fresh, previous);
      fresh.addEventListener('webglcontextrestored', () => {
        f.timeline.push('capture');
        lost = false;
        sync();
        f.proxy.applyWeatherState({ seed: 1234 });
        void f.proxy.setShaderPack(null);
      }, true);
      return old;
    };
    const pending = f.proxy.setShaderPack(revision('pending'));
    f.worker.reply({ type: 'context-lost', snapshot: snapshotOf({ contextLost: true }) });
    assert.equal(lost, true);
    assert.equal(f.proxy.isContextLost(), true);
    selected = enabled;
    await f.fail();
    assert.notEqual(f.canvas, f.original);
    assert.equal(f.original.parentNode, null);
    assert.equal(lost, false);
    assert.equal(f.proxy.isContextLost(), false);
    assert.deepEqual(await pending, { ok: false, superseded: true });
    assert.equal(f.mounts[0]!.shaderPack, undefined);
    if (!enabled) {
      assert.deepEqual(f.timeline, ['capture', 'mount']);
      assert.equal(f.proxy.isReady(), false);
      assert.equal(f.gl.frames.size, 0);
      assert.equal(f.proxy.getInitStats().taskCount, 0);
      // A visible presentation alone must not reactivate a disabled host.
      f.proxy.setPresentation(visible);
      await setImmediate();
      assert.equal(f.proxy.isReady(), false);
      selected = true; sync();
      await setImmediate();
    }
    assert.deepEqual(f.timeline, ['capture', 'mount', 'ready']);
    assert.equal(f.proxy.isReady(), true);
    f.gl.frame(0);
    assert.ok(f.gl.order.includes('ground'));
    assert.equal(f.proxy.getStats().seed, 1234);
    assert.equal(f.proxy.getStats().pack, null);
    assert.equal(f.packCompiles(), 0);
    assert.deepEqual(f.events, []);
  });
}

test('a live reduced-motion preference produces a visible static replacement', async t => {
  const f = fixture(t);
  f.win.queries.get('(prefers-reduced-motion: reduce)')!.flip(true);
  await f.fail();
  assert.equal(f.mounts[0]!.reduced, true);
  assert.equal(f.proxy.isReady(), true);
  assert.ok(f.gl.order.includes('ground'));
  // Complete the initial sky bake on the injected frame clock.
  for (let i = 1; i <= 200 && f.gl.frames.size; i++) f.gl.frame(i * 200);
  const stats = f.proxy.getStats();
  assert.ok(stats.frames > 0);
  assert.equal(stats.fpsMode, 0);
  assert.equal(f.gl.frames.size, 0);
  f.proxy.setPresentation({ visible: true, width: 420 });
  assert.equal(f.proxy.getStats().frames, stats.frames + 1);
  assert.equal(f.gl.frames.size, 0);
});

for (const weather of [null, { weather: 'rain' } as const]) {
  test(`worker reseed survives fallback and clearing ${weather ? 'seedless' : 'null'} weather`, async t => {
    const f = fixture(t);
    if (weather) f.proxy.applyWeatherState(weather);
    const seed = f.proxy.reseed();
    await f.fail();
    assert.equal(f.proxy.getStats().seed, seed);
    assert.equal(f.canvas.getAttribute('data-scenery-seed'), String(seed));
    const temporary = seed === 77 ? 78 : 77;
    f.proxy.applyWeatherState({ seed: temporary });
    assert.equal(f.proxy.getStats().seed, temporary);
    f.proxy.applyWeatherState(null);
    assert.equal(f.proxy.getStats().seed, seed);
    assert.equal(f.host.getAttribute('data-scenery-seed'), String(seed));
  });
}

test('a quarantined initial option stays on safe ground across re-delivery and a failed Reload', async t => {
  const source = revision('initial');
  const f = fixture(t, { shaderPack: source });
  f.quarantine(source);
  await f.fail();
  assert.equal(f.mounts[0]!.shaderPack, undefined);
  assert.equal(f.proxy.isReady(), true);
  f.gl.frame(0);
  assert.ok(f.gl.order.includes('ground'));
  f.proxy.setActive(false); f.proxy.setActive(true);
  assert.equal(await f.proxy.setShaderPack(source), null);
  f.gl.order.length = 0; f.gl.frame(34);
  assert.ok(f.gl.order.includes('ground'));
  assert.equal(f.packCompiles(), 0);
  assert.equal(f.proxy.getStats().pack, null);
  assert.deepEqual(f.events.map(e => e.type), ['quarantine']);

  f.gl.r.options.failCompile = marker;
  f.proxy.clearQuarantine();
  f.gl.order.length = 0; f.gl.frame(68);
  assert.ok(f.gl.order.includes('ground'));
  assert.equal(f.proxy.getStats().pack, null);
  assert.deepEqual(f.events.map(e => e.type), ['quarantine', 'error']);
  assert.equal(f.packCompiles(), 1);
  f.gl.r.options.failCompile = undefined;
  f.proxy.clearQuarantine();
  f.gl.order.length = 0; f.gl.frame(102);
  assert.equal(f.packCompiles(), 2);
  assert.deepEqual(f.events.at(-1), { type: 'committed', ...identity(source) });
  assert.deepEqual(f.proxy.getStats().pack, identity(source));
  assert.equal(f.gl.order.includes('ground'), false);
});

for (const replacement of ['newer', 'null']) {
  test(`a ${replacement} selection made during Reload takes effect after the retained revision commits`, async t => {
    const source = revision('held');
    const f = fixture(t, { shaderPack: source });
    f.quarantine(source);
    await f.fail();
    f.gl.r.options.parallel = true;
    f.proxy.clearQuarantine();
    assert.equal(f.packCompiles(), 1, 'the initial option was retained without re-delivery');
    assert.equal(f.proxy.getStats().pack, null);
    const next = replacement === 'newer' ? revision('newer') : null;
    assert.equal(await f.proxy.setShaderPack(next), null);
    assert.deepEqual(f.events.map(e => e.type), ['quarantine']);
    f.gl.r.parallelComplete = true;
    f.gl.frame(0); f.gl.frame(34);
    const commits = f.events.filter(e => e.type === 'committed');
    assert.deepEqual(commits.map(e => e.rev), next ? ['held', 'newer'] : ['held']);
    assert.deepEqual(f.proxy.getStats().pack, next && identity(next));
    assert.equal(f.gl.order.includes('ground'), !next);
  });
}

async function dashboardFixture(t: TestContext, { quarantineInWorker = true }: { quarantineInWorker?: boolean } = {}) {
  const require = createRequire(import.meta.url);
  const { create } = require('../../../internal/wsdashboard/assets/dashboard-scenery-manager.js');
  const { win, doc, host } = fakeHost();
  win.WsShaderPackOverlay = require('../../../internal/wsdashboard/assets/dashboard-shader-pack-overlay.js');
  const source = revision('held'), pack = identity(source);
  const loads: typeof pack[] = [], deliveries: (ShaderPackSource | null)[] = [];
  const listeners = new Set<(event: { type: 'catalog' }) => void>();
  let selected: typeof pack | null = pack, response = Promise.resolve(source);
  let held = 0, acquired = 0;
  win.WsShaderPackFeed = {
    resolve: () => selected,
    load(entry: typeof pack) { loads.push(entry); return response; },
    acquire() { acquired++; held++; return () => { held--; }; },
    subscribe(listener: (event: { type: 'catalog' }) => void) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
  };
  const manager = create({ window: win, document: doc });
  t.after(() => {
    manager.dispose();
    assert.equal(held, 0);
    assert.equal(listeners.size, 0);
  });
  let f!: ReturnType<typeof fixture>;
  function mount(options: HostOptions) {
    f = fixture(t, options);
    const apply = f.proxy.setShaderPack;
    t.mock.method(f.proxy, 'setShaderPack', (value: ShaderPackSource | null) => {
      deliveries.push(value);
      return apply(value);
    });
    return f.proxy;
  }
  manager.setPresentation({ rid: 'r', slotId: 'gallery', host, on: true, visible: true,
    rect: { left: 0, top: 0, width: visible.width, height: visible.height } },
    { options: { loadScenery: () => ({ mount }) } });
  assert.ok(await manager.ensureMounted());
  await setImmediate();
  const request = f.worker.messages('shader-pack')[0];
  assert.ok(request?.type === 'shader-pack' && request.source === source);
  const ready = snapshotOf({ ready: true });
  const applied = snapshotOf({ ready: true, stats: { pack } });
  let workerCommits = 0;
  if (quarantineInWorker) {
    // Establish a real lease before quarantine releases it. No replies follow quarantine.
    f.worker.reply({ type: 'ready', snapshot: ready });
    f.worker.reply({ type: 'pack-event', event: { type: 'committed', ...pack }, snapshot: applied });
    f.worker.reply({ type: 'pack-result', id: request.id, outcome: { ok: true, ...pack }, snapshot: applied });
    workerCommits = 1;
    await setImmediate();
    assert.equal(held, 1);
    f.worker.reply({ type: 'pack-event', event: { type: 'quarantine', reason: 'slow-frames', ...pack }, snapshot: ready });
    assert.equal(held, 0);
  } else {
    await f.fail();
    assert.equal(held, 1);
    assert.deepEqual(f.proxy.getStats().pack, pack);
    const canvas = f.canvas as unknown as { __wsShaderPackFrameCost(ms: number): void };
    canvas.__wsShaderPackFrameCost(250);
    for (const time of [0, 34, 68]) f.gl.frame(time);
    canvas.__wsShaderPackFrameCost(0);
    assert.equal(f.events.at(-1)?.type, 'quarantine');
    assert.equal(held, 0);
    assert.equal(f.proxy.getStats().pack, null);
  }
  const button = doc.created.find(node => node.className.split(' ').includes('ws-sp-banner-reload'))!;
  const banner = doc.created.find(node => node.className.split(' ').includes('ws-sp-banner'))!;
  const overlayRoot = doc.created.find(node => node.className.split(' ').includes('ws-sp-overlay'))!;
  function checkReload(busy: boolean) {
    assert.equal(button.tagName, 'BUTTON');
    for (let node = button; node !== host; node = node.parentNode!) {
      assert.ok(node && !node.hidden, 'Reload must be attached and visible');
    }
    assert.equal(button.disabled, busy);
    assert.equal(button.getAttribute('aria-busy'), String(busy));
  }
  function checkSettled() {
    assert.equal(banner.hidden, true, 'quarantine banner must hide');
    assert.equal(overlayRoot.hidden, true, 'overlay root must hide');
    assert.equal(button.disabled, false);
    assert.equal(button.getAttribute('aria-busy'), 'false');
  }
  function clickReload() {
    checkReload(false);
    button.dispatchEvent(new Event('click'));
  }
  function catalog(entry: typeof pack | null) {
    selected = entry;
    assert.equal(listeners.size, 1);
    for (const listener of listeners) listener({ type: 'catalog' });
  }
  function deferLoad() {
    let finish!: () => void;
    response = new Promise(resolve => { finish = () => resolve(source); });
    t.after(finish);
    return finish;
  }
  async function fallback(expectedDeliveries: (ShaderPackSource | null)[] = [source]) {
    await f.fail();
    assert.ok(f.proxy.isReady() && manager.getDiagnostics().active);
    assert.equal(f.proxy.getStats().pack, null);
    assert.equal(f.packCompiles(), 0);
    assert.equal(held, 0);
    assert.deepEqual(loads, [pack]);
    assert.deepEqual(deliveries, expectedDeliveries);
    checkReload(false);
  }
  function checkVisiblePack(time: number) {
    const start = f.gl.r.calls.length;
    f.gl.frame(time);
    assert.deepEqual(f.events.at(-1), { type: 'committed', ...pack });
    assert.equal(f.events.filter(event => event.type === 'committed').length, workerCommits + f.packCompiles(),
      'each fallback compile must commit after any original worker commit');
    assert.deepEqual(f.proxy.getStats().pack, pack);
    assert.equal(held, 1);
    // Only count draws with the marked pack shader, excluding sky bakes.
    let marked = false;
    assert.ok(f.gl.r.calls.slice(start).some(({ name, args }) => {
      if (name === 'useProgram') {
        const program = args[0] as { shaders: { source: string }[] } | null;
        marked = !!program?.shaders.some(shader => shader.source.includes(marker));
      }
      return marked && name === 'drawArrays';
    }), 'the pack drew a visible frame');
  }
  return { f, pack, source, manager, loads, deliveries, listeners, applied, clickReload, checkReload, checkSettled,
    fallback, catalog, deferLoad, checkVisiblePack, held: () => held, acquired: () => acquired };
}

test('SCN-03a interrupted worker Reload stays retryable through fallback and feed redelivery', async t => {
  const d = await dashboardFixture(t);
  const { f, manager } = d;
  d.clickReload();
  d.checkReload(true);
  assert.equal(f.worker.messages('clear-quarantine').length, 1);
  await d.fallback(); // No worker reply after the click.
  manager.setOverlayYield(true);
  assert.equal(d.listeners.size, 0);
  manager.setOverlayYield(false);
  await setImmediate();
  assert.deepEqual(d.loads, [d.pack, d.pack]);
  assert.deepEqual(d.deliveries, [d.source, d.source]);
  f.gl.frame(0);
  assert.ok(f.gl.order.includes('ground'));
  assert.equal(f.proxy.getStats().pack, null);
  assert.equal(f.packCompiles(), 0);
  assert.equal(d.held(), 0);
  d.clickReload();
  assert.equal(f.packCompiles(), 1);
  d.checkVisiblePack(34);
});

async function removeDuringReload(t: TestContext) {
  const d = await dashboardFixture(t);
  const { f } = d;
  await d.fallback();
  f.gl.r.options.parallel = true;
  d.clickReload();
  d.checkReload(true);
  assert.equal(f.packCompiles(), 1);
  assert.equal(f.proxy.getStats().pack, null);
  d.catalog(null);
  assert.deepEqual(d.deliveries, [d.source, null]);
  assert.equal(d.held(), 0);
  return d;
}

function completeRemovedReload(d: Awaited<ReturnType<typeof removeDuringReload>>) {
  const { f } = d;
  const before = f.events.length;
  f.gl.r.parallelComplete = true;
  f.gl.frame(0);
  assert.deepEqual(f.events.slice(before), [{ type: 'committed', ...d.pack }]);
  f.gl.frame(34);
  assert.ok(f.gl.order.includes('ground'));
  assert.equal(f.proxy.getStats().pack, null);
  assert.equal(d.held(), 0, 'the old commit cannot lease a removed pack');
  assert.equal(d.acquired(), 1, 'only the original worker pack acquired a lease');
}

for (const suspend of [false, true]) {
  test(`SCN-03b removal during fallback Reload permits exact re-add after repeated null${suspend ? ' and suspension' : ''}`, async t => {
    const d = await removeDuringReload(t);
    if (suspend) {
      d.manager.setOverlayYield(true);
      assert.equal(d.f.gl.frames.size, 0);
      assert.equal(d.listeners.size, 0);
      d.manager.setOverlayYield(false);
    }
    completeRemovedReload(d);
    d.catalog(null);
    assert.equal(d.held(), 0);
    assert.equal(d.f.proxy.getStats().pack, null);
    assert.deepEqual(d.loads, [d.pack]);
    d.catalog(d.pack);
    await setImmediate();
    assert.deepEqual(d.loads, [d.pack, d.pack]);
    assert.equal(d.f.packCompiles(), 2);
    d.checkVisiblePack(68);
  });
}

test('SCN-03b unresolved re-add cannot lease the removed pack when the old Reload commits', async t => {
  const d = await removeDuringReload(t);
  const finish = d.deferLoad();
  d.catalog(d.pack);
  assert.deepEqual(d.loads, [d.pack, d.pack]);
  assert.deepEqual(d.deliveries, [d.source, null]);
  completeRemovedReload(d);
  finish();
  await setImmediate();
  assert.deepEqual(d.deliveries, [d.source, null, d.source]);
  assert.equal(d.f.packCompiles(), 2);
  d.checkVisiblePack(68);
});

test('a quarantine raised by the fallback engine keeps its own reload behavior', async t => {
  const source = revision('native');
  const f = fixture(t, { shaderPack: source });
  await f.fail();
  assert.deepEqual(f.proxy.getStats().pack, identity(source));
  const canvas = f.canvas as unknown as { __wsShaderPackFrameCost(ms: number): void };
  canvas.__wsShaderPackFrameCost(250);
  for (const time of [0, 34, 68]) f.gl.frame(time);
  assert.equal(f.events.at(-1)?.type, 'quarantine');
  assert.equal(f.proxy.getStats().pack, null);
  canvas.__wsShaderPackFrameCost(0);
  const next = revision('native-new');
  assert.deepEqual(await f.proxy.setShaderPack(next), { ok: true, ...identity(next) });
  assert.equal(f.proxy.getStats().pack, null, 'the engine still owns quarantine');
  f.proxy.clearQuarantine();
  assert.deepEqual(f.proxy.getStats().pack, identity(next));
});

test('S21-05 worker Reload with retained source stays busy until commit without reload-no-source', async t => {
  const d = await dashboardFixture(t);
  const { f } = d;
  d.clickReload();
  d.checkReload(true);
  assert.equal(f.worker.messages('clear-quarantine').length, 1);
  assert.equal(f.events.filter(e => e.type === 'reload-no-source').length, 0);
  assert.equal(d.held(), 0);
  f.worker.reply({ type: 'pack-event', event: { type: 'committed', ...d.pack }, snapshot: d.applied });
  await setImmediate();
  d.checkSettled();
  assert.equal(d.held(), 1);
  assert.deepEqual(f.proxy.getStats().pack, d.pack);
  assert.equal(f.events.filter(e => e.type === 'reload-no-source').length, 0);
});

test('S21-05 worker Reload after source removal settles once, ignores repeated nulls, and re-adds cleanly', async t => {
  const d = await dashboardFixture(t);
  const { f } = d;
  d.catalog(null);
  d.checkReload(false);
  assert.deepEqual(d.deliveries, [d.source, null]);
  d.clickReload();
  d.checkSettled();
  assert.equal(d.held(), 0);
  assert.equal(f.proxy.getStats().pack, null);
  assert.equal(f.events.filter(e => e.type === 'reload-no-source').length, 1);

  f.proxy.clearQuarantine();
  assert.equal(f.events.filter(e => e.type === 'reload-no-source').length, 1);
  d.catalog(null); d.catalog(null);
  await setImmediate();
  d.checkSettled();
  assert.equal(d.held(), 0);
  assert.deepEqual(d.loads, [d.pack]);
  assert.deepEqual(d.deliveries, [d.source, null]);

  d.catalog(d.pack);
  await setImmediate();
  assert.deepEqual(d.loads, [d.pack, d.pack]);
  assert.deepEqual(d.deliveries, [d.source, null, d.source]);
  const readded = f.worker.messages('shader-pack').at(-1);
  assert.ok(readded?.type === 'shader-pack' && readded.source === d.source);
  f.worker.reply({ type: 'pack-event', event: { type: 'committed', ...d.pack }, snapshot: d.applied });
  f.worker.reply({ type: 'pack-result', id: readded.id, outcome: { ok: true, ...d.pack }, snapshot: d.applied });
  await setImmediate();
  d.checkSettled();
  assert.equal(d.held(), 1);
  assert.equal(d.acquired(), 2);
  assert.deepEqual(f.proxy.getStats().pack, d.pack);
  assert.equal(f.events.filter(e => e.type === 'reload-no-source').length, 1);
});

for (const removeBeforeFallback of [false, true]) {
  test(`S21-05 inherited fallback Reload after source removal (${removeBeforeFallback ? 'before' : 'after'} fallback) settles once and re-adds visibly fresh`, async t => {
    const d = await dashboardFixture(t);
    const { f } = d;
    if (removeBeforeFallback) {
      d.catalog(null);
      await d.fallback([d.source, null]);
    } else {
      await d.fallback();
      d.catalog(null);
    }
    d.checkReload(false);
    d.clickReload();
    d.checkSettled();
    assert.equal(d.held(), 0);
    assert.equal(f.packCompiles(), 0);
    assert.equal(f.proxy.getStats().pack, null);
    assert.equal(f.events.filter(e => e.type === 'reload-no-source').length, 1);

    f.proxy.clearQuarantine();
    assert.equal(f.events.filter(e => e.type === 'reload-no-source').length, 1);
    d.catalog(null); d.catalog(null);
    await setImmediate();
    d.checkSettled();
    assert.equal(d.held(), 0);
    assert.equal(f.packCompiles(), 0);
    assert.deepEqual(d.loads, [d.pack]);

    d.catalog(d.pack);
    await setImmediate();
    assert.deepEqual(d.loads, [d.pack, d.pack]);
    assert.deepEqual(d.deliveries, [d.source, null, d.source]);
    assert.equal(f.packCompiles(), 1);
    d.checkVisiblePack(34);
    d.checkSettled();
    assert.equal(d.acquired(), 2);
  });
}

test('S21-05 native main fallback quarantine Reload after source removal settles once, ignores repeated nulls, and re-adds visibly fresh', async t => {
  const d = await dashboardFixture(t, { quarantineInWorker: false });
  const { f } = d;
  d.checkReload(false);
  assert.equal(f.packCompiles(), 1);
  d.catalog(null);
  d.checkReload(false);
  assert.deepEqual(d.deliveries, [d.source, null]);
  assert.equal(f.proxy.getStats().pack, null);

  d.clickReload();
  d.checkSettled();
  assert.equal(d.held(), 0);
  assert.equal(f.packCompiles(), 1);
  assert.equal(f.proxy.getStats().pack, null);
  assert.equal(f.events.filter(e => e.type === 'reload-no-source').length, 1);

  f.proxy.clearQuarantine();
  assert.equal(f.events.filter(e => e.type === 'reload-no-source').length, 1);
  d.catalog(null); d.catalog(null);
  await setImmediate();
  d.checkSettled();
  assert.equal(d.held(), 0);
  assert.equal(f.packCompiles(), 1);
  assert.deepEqual(d.loads, [d.pack]);

  d.catalog(d.pack);
  await setImmediate();
  assert.deepEqual(d.loads, [d.pack, d.pack]);
  assert.deepEqual(d.deliveries, [d.source, null, d.source]);
  assert.equal(f.packCompiles(), 2);
  d.checkVisiblePack(102);
  d.checkSettled();
  assert.equal(d.acquired(), 2);
});

test('S21-05 repeating Reload after removal during an in-flight fallback compile cancels it and emits one settlement', async t => {
  const d = await removeDuringReload(t);
  const { f } = d;
  f.proxy.clearQuarantine();
  d.checkSettled();
  assert.equal(f.events.filter(e => e.type === 'reload-no-source').length, 1);
  f.proxy.clearQuarantine();
  assert.equal(f.events.filter(e => e.type === 'reload-no-source').length, 1);
  f.gl.r.parallelComplete = true;
  f.gl.frame(0);
  f.gl.frame(34);
  assert.ok(f.gl.order.includes('ground'));
  assert.equal(f.proxy.getStats().pack, null);
  assert.equal(d.held(), 0);
  assert.equal(d.acquired(), 1);
});
