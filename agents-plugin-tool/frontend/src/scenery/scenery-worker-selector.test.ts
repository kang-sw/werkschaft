import test from 'node:test';
import assert from 'node:assert/strict';
import { createSceneryMount, SCENERY_MAIN_THREAD_HOOKS, sceneryWorkerEligible } from './scenery-mount.ts';
import { controlledTasks, fakeGL } from './testing/sky-fixture.ts';
import { seedOffsetsFor } from './sky-presets.ts';
import { mount, type HostOptions } from './scenery-host.ts';
import type { SceneryHostHandle, WeatherStatePayload } from './types.ts';
import { fakeHost } from './testing/worker-doubles.ts';
import type { FakeWindowOptions } from './testing/worker-doubles.ts';

const SOURCE = '/* scenery worker */';

// The option shape dashboard-scenery-manager.js passes in production.
function managerOptions(windowOptions: FakeWindowOptions = {}, extra: Record<string, unknown> = {}) {
  const fixture = fakeHost(windowOptions);
  const options = {
    host: fixture.host as unknown as HTMLElement,
    externalPresentation: true, asyncInit: true, groundId: 'pasture', reduced: false,
    t: (key: string) => key,
    onReady() {}, onContextLost() {}, onContextRestored() {}, onInitStage() {}, onFallback() {},
    ...extra,
  } as HostOptions;
  return { ...fixture, options };
}

function stubHandle(calls: string[]): SceneryHostHandle {
  return {
    setShaderPack: () => Promise.resolve({ ok: false, superseded: true } as never),
    onShaderPackEvent: () => () => {},
    clearQuarantine() {},
    setPresentation() {},
    repaintStill() {},
    setPointer() {},
    getInitStats: () => null as never,
    getStats: () => null as never,
    isReady: () => false,
    isContextLost: () => false,
    setActive() {},
    reseed: () => 0,
    applyWeatherState(payload) { calls.push(`inner-weather:${payload ? 'set' : 'clear'}`); },
    dispose() { calls.push('inner-dispose'); },
  };
}

test('selector: the production manager option shape renders in the worker', () => {
  const { options } = managerOptions();
  assert.equal(sceneryWorkerEligible(options, SOURCE), true);
});

const requiredHooks = ['registry', 'glFactory', 'now', 'raf', 'cancelRaf', 'setTimeout', 'clearTimeout', 'yieldTask', 'isIdle'] as const;

test('selector: the hook inventory matches the independent fallback contract', () => {
  assert.deepEqual([...SCENERY_MAIN_THREAD_HOOKS].sort(), [...requiredHooks].sort());
});

for (const hook of requiredHooks) {
  test(`selector: supplying ${hook} keeps the main thread`, () => {
    const { options } = managerOptions({}, { [hook]: hook === 'registry' ? {} : () => 0 });
    assert.equal(sceneryWorkerEligible(options, SOURCE), false);
  });
}

test('selector: the TestWeatherBrowser shape (registry + now) keeps the main thread', () => {
  const { options } = managerOptions({}, { registry: {}, now: () => 0 });
  assert.equal(sceneryWorkerEligible(options, SOURCE), false);
});

test('selector: the window override forces the main thread', () => {
  const { options, win } = managerOptions();
  win.__wsSceneryRenderMode = 'main';
  assert.equal(sceneryWorkerEligible(options, SOURCE), false);
  win.__wsSceneryRenderMode = 'worker';
  assert.equal(sceneryWorkerEligible(options, SOURCE), true);
});

for (const missing of ['worker', 'blob', 'createObjectURL', 'offscreen', 'transfer'] as const) {
  test(`selector: a missing ${missing} API keeps the main thread`, () => {
    const { options } = managerOptions({ [missing]: false });
    assert.equal(sceneryWorkerEligible(options, SOURCE), false);
  });
}

test('selector: canvas hosts, owned presentation and a missing worker script keep the main thread', () => {
  const canvasHost = managerOptions();
  const canvas = canvasHost.doc.createElement('canvas');
  assert.equal(sceneryWorkerEligible({ ...canvasHost.options, host: canvas as unknown as HTMLElement }, SOURCE), false);
  const owned = managerOptions({}, { externalPresentation: false });
  assert.equal(sceneryWorkerEligible(owned.options, SOURCE), false);
  const unset = managerOptions({}, { externalPresentation: undefined });
  assert.equal(sceneryWorkerEligible(unset.options, SOURCE), false);
  const eligible = managerOptions();
  assert.equal(sceneryWorkerEligible(eligible.options, null), false);
  assert.equal(sceneryWorkerEligible(eligible.options, ''), false);
});

test('selector: mount routes ineligible options to the main-thread renderer without a worker', () => {
  const calls: string[] = [];
  const { options, win } = managerOptions({}, { registry: {} });
  const mounter = createSceneryMount({
    workerSource: () => SOURCE,
    mountMain() { calls.push('main'); return stubHandle(calls); },
    broadcastMain() {},
    retainedWeather: () => null,
  });
  mounter.mount(options);
  assert.deepEqual(calls, ['main']);
  assert.equal(win.workers.length, 0);
});

for (const [worker, parallel] of [[false, false], [true, true]] as const) {
  test(`selector: ${worker ? 'failed worker with KHR' : 'direct fallback without KHR'} stages the real pasture mount`, async t => {
    const { win, options, host } = managerOptions({ worker });
    const queue = controlledTasks(), base = fakeGL({ trackTextures: true });
    const stages: string[] = [], frames: FrameRequestCallback[] = [];
    const polls = new Map<WebGLProgram, number>();
    const extension = { COMPLETION_STATUS_KHR: 987654 };
    let ready = 0;
    const mounter = createSceneryMount({
      workerSource: () => SOURCE, retainedWeather: () => null, broadcastMain() {},
      mountMain(main) {
        return mount({ ...main, yieldTask: queue.yieldTask,
          raf: fn => frames.push(fn), cancelRaf: () => { frames.length = 0; },
          glFactory: canvas => new Proxy(base.gl, { get(gl, key) {
            if (key === 'canvas') return canvas;
            if (key === 'getExtension') return (name: string) =>
              parallel && name === 'KHR_parallel_shader_compile' ? extension : null;
            if (key === 'getProgramParameter') return (program: WebGLProgram, name: number) => {
              if (name !== extension.COMPLETION_STATUS_KHR) return gl.getProgramParameter(program, name);
              const n = (polls.get(program) ?? 0) + 1;
              polls.set(program, n);
              return n > 1;
            };
            return Reflect.get(gl, key);
          } }),
        });
      },
    });
    const h = mounter.mount({ ...options, onInitStage: name => stages.push(name), onReady: () => ready++ });
    t.after(() => h.dispose());
    h.setPresentation({ visible: true, width: 800, height: 600 });
    assert.equal(win.workers.length, Number(worker));
    if (worker) {
      const original = host.querySelector('canvas');
      assert.equal(queue.pending, 0);
      win.worker.fail();
      assert.notEqual(host.querySelector('canvas'), original);
    }
    assert.equal(base.calls.some(c => c.name === 'compileShader'), false);
    let changed = false;
    while (!h.isReady()) {
      assert.ok(stages.length < 1000, 'initialization must make progress');
      assert.equal(ready, 0);
      assert.equal(frames.length, 0);
      assert.equal(h.getStats().frames, 0);
      const before = stages.length;
      base.calls.length = 0;
      await queue.step();
      assert.equal(stages.length, before + 1);
      const stage = stages.at(-1)!;
      const count = (name: string) => base.calls.filter(c => c.name === name).length;
      assert.equal(count('linkProgram'), Number(stage.endsWith(' compile') && stage !== 'parallel shader compile'), stage);
      assert.equal(count('getShaderParameter'), stage.endsWith(' uniforms') ? 2 : 0, stage);
      assert.equal(count('blitFramebuffer'), Number(stage.startsWith('sky preview unit')), stage);
      if (!changed && stage === (worker ? 'sky preview unit 4' : 'pasture-grass buffers')) {
        h.applyWeatherState({ seed: 8765, weather: 'rain' });
        changed = true;
      } else if (changed && stage === 'sky preview unit 1') {
        const seed = base.calls.find(c => c.name === 'uniform3fv' && (c.args[0] as { name: string }).name === 'uSeedOffset');
        assert.deepEqual(seed?.args[1], seedOffsetsFor(8765).uv);
      }
    }
    const preview = ['sky preview atmosphere', ...[0, 1, 3, 4].map(i => 'sky preview unit ' + i)];
    assert.deepEqual(stages.filter(s => s.startsWith('sky preview')), [...preview, ...preview]);
    const programs = stages.filter(s => s.endsWith(' uniforms')).length;
    assert.ok(programs > 5);
    assert.equal(h.getInitStats().parallelCompile, parallel);
    assert.equal(stages.filter(s => s.endsWith(' wait')).length, parallel ? programs : 0);
    assert.equal(polls.size, parallel ? programs : 0);
    for (const count of polls.values()) assert.equal(count, 2);
    assert.equal(ready, 1);
    assert.equal(frames.length, 1);
    frames.shift()!(0);
    assert.equal(h.getStats().frames, 1);
    assert.equal(h.getStats().seed, 8765);
    h.dispose();
    assert.equal(base.live.size, 0);
  });
}

test('selector: applyWeatherState broadcasts to main mounts and forwards only to worker-mode proxies', () => {
  const calls: string[] = [];
  const payload = { weather: 'rain' } as unknown as WeatherStatePayload;
  let retained: WeatherStatePayload | null = null;
  const mounter = createSceneryMount({
    workerSource: () => SOURCE,
    mountMain() { calls.push('main'); return stubHandle(calls); },
    broadcastMain(value) { retained = value; calls.push(`broadcast:${value ? 'set' : 'clear'}`); },
    retainedWeather: () => retained,
  });
  const live = managerOptions();
  const proxy = mounter.mount(live.options);
  const fellBack = managerOptions({ workerThrows: true });
  mounter.mount(fellBack.options);
  assert.equal(live.win.workers.length, 1);
  assert.deepEqual(calls, ['main']);

  mounter.applyWeatherState(payload);
  const weather = live.win.worker.messages('weather');
  assert.equal(weather.length, 1);
  assert.deepEqual((weather[0] as { payload: unknown }).payload, payload);
  // The fallen-back mount is a plain main-thread handle reached through the broadcast only.
  assert.deepEqual(calls, ['main', 'broadcast:set']);

  proxy.dispose();
  mounter.applyWeatherState(null);
  assert.equal(live.win.worker.messages('weather').length, 1);
  assert.deepEqual(calls, ['main', 'broadcast:set', 'broadcast:clear']);
});
