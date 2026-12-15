import assert from 'node:assert/strict';
import test, { type TestContext } from 'node:test';
import { setImmediate } from 'node:timers/promises';
import { galleryPack } from '../shader-pack/testing/gallery-fixture.ts';
import type { ShaderPackSource } from '../shader-pack/contract-types.ts';
import type { ShaderPackEngineEvent } from '../shader-pack/engine-types.ts';
import { mount, type HostOptions, type MainHostOptions } from './scenery-host.ts';
import { mountSceneryWorkerProxy } from './scenery-worker-proxy.ts';
import { packHostFixture } from './testing/pack-host-fixture.ts';
import { fakeHost, snapshotOf } from './testing/worker-doubles.ts';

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
  const { host, win, canvas } = fakeHost({ canvas: true });
  const gl = packHostFixture();
  const timeline: string[] = [];
  const mounts: MainHostOptions[] = [];
  const events: ShaderPackEngineEvent[] = [];
  const proxy = mountSceneryWorkerProxy({
    host: host as unknown as HTMLElement, externalPresentation: true, asyncInit: true, reduced: false,
    groundId: 'meadow', onReady: () => timeline.push('ready'), onFallback: reason => timeline.push(reason),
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
  t.after(() => proxy.dispose());
  proxy.onShaderPackEvent(event => events.push(event));
  proxy.setPresentation(visible);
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
