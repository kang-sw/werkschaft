import test from 'node:test';
import assert from 'node:assert/strict';
import { createSceneryMount, SCENERY_MAIN_THREAD_HOOKS, sceneryWorkerEligible } from './scenery-mount.ts';
import type { HostOptions } from './scenery-host.ts';
import type { SceneryHostHandle, WeatherStatePayload } from './types.ts';
import { fakeHost } from './testing/worker-doubles.ts';
import type { FakeWindowOptions } from './testing/worker-doubles.ts';

const SOURCE = '/* scenery worker */';

// The option shape dashboard-scenery-manager.js passes in production.
function managerOptions(windowOptions: FakeWindowOptions = {}, extra: Record<string, unknown> = {}) {
  const fixture = fakeHost(windowOptions);
  const options = {
    host: fixture.host as unknown as HTMLElement,
    externalPresentation: true, asyncInit: true, groundId: 'meadow', reduced: false,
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
