import test from 'node:test';
import assert from 'node:assert/strict';
import { mountSceneryRenderer, nextReseedSeed, sceneryAttributes, sceneryState, SCENERY_GL_FLAGS } from './scenery-renderer.ts';
import type { SceneryRenderSurface, SceneryRendererHandle } from './scenery-renderer.ts';
import { createGroundRegistry } from './ground-registry.ts';
import { fakeGL } from './testing/sky-fixture.ts';
import type { GroundFrameInput } from './types.ts';

const clock = () => new Date(2024, 6, 15, 12);

function fixture(options: { groundId?: string; external?: boolean; reduced?: boolean; gl?: boolean; now?: () => Date; overlayYield?: { current(): boolean; subscribe(listener: (yielded: boolean) => void): () => void } } = {}) {
  const canvas = Object.assign(new EventTarget(), { width: 0, height: 0 });
  const base = fakeGL();
  let losses = 0;
  const gl = new Proxy(base.gl, { get(target, key) {
    if (key === 'canvas') return canvas;
    if (key === 'getExtension') return (name: string) => name === 'WEBGL_lose_context' ? { loseContext() { losses++; } } : null;
    return Reflect.get(target, key);
  } });
  const rafs = new Map<number, FrameRequestCallback>(), timers = new Map<number, () => void>();
  let serial = 0, frames = 0, disposed = 0, attached = 0;
  const loops: boolean[] = [], attributes: { seed: string; archetype: string }[] = [], reasons: string[] = [];
  const env = { hidden: false, dpr: 1 };
  const inputs: (GroundFrameInput & { elapsed: number; dt: number })[] = [];
  const registry = createGroundRegistry({ pasture: () => ({
    id: 'pasture', getCameraDefaults: () => ({ eye: [0, 2, 0], yaw: 0, pitch: 0, fovYDeg: 50 }),
    setQuality() {}, getGrassCount: () => 0, dispose() {},
    renderFrame(_camera, _sky, input) { inputs.push({ ...input! }); return { drawCalls: 0, grassInstances: 0 }; },
    render() { return { drawCalls: 0, grassInstances: 0 }; },
  }) });
  const surface: SceneryRenderSurface = {
    canvas, gl: options.gl === false ? null : gl, external: !!options.external,
    raf(fn) { rafs.set(++serial, fn); return serial; },
    cancelRaf(id) { rafs.delete(id); },
    setTimeout(fn) { timers.set(++serial, fn); return serial; },
    clearTimeout(id) { timers.delete(id); },
    devicePixelRatio: () => env.dpr,
    documentHidden: () => env.hidden,
    reducedMotion: !!options.reduced,
    initialSize: options.external ? undefined : { width: 800, height: 600 },
    setAttributes(values) { attributes.push(values); },
    attach() { attached++; },
    onDispose() { disposed++; },
    onLoopChange(looping) { loops.push(looping); },
    onFrame() { frames++; },
  };
  const handle: SceneryRendererHandle = mountSceneryRenderer(surface, { registry, groundId: options.groundId, now: options.now ?? clock, onFallback: reason => reasons.push(reason), overlayYield: options.overlayYield });
  return { handle, canvas, env, inputs, rafs, timers, loops, attributes, reasons, glCalls: base.calls,
    get frames() { return frames; }, get disposed() { return disposed; }, get attached() { return attached; }, get losses() { return losses; },
    frame(time: number) { const entries = [...rafs.values()]; rafs.clear(); for (const fn of entries) fn(time); },
    settle() { for (let i = 1; i <= 1000 && rafs.size; i++) this.frame(i * 200); assert.equal(rafs.size, 0); },
  };
}

test('core runs without DOM globals and requests the shared context flags', () => {
  for (const name of ['document', 'window', 'requestAnimationFrame', 'matchMedia']) assert.equal(name in globalThis, false, name);
  assert.equal(Object.isFrozen(SCENERY_GL_FLAGS), true);
  assert.deepEqual({ ...SCENERY_GL_FLAGS }, { alpha: false, antialias: true, depth: true, stencil: false, powerPreference: 'low-power', preserveDrawingBuffer: false });
});

test('loop start and stop fire onLoopChange once each, never per frame, and the hidden gate stops the loop', t => {
  // Constant wall time keeps the slow-frame yield out of draw counting.
  t.mock.method(performance, 'now', () => 1000);
  const f = fixture();
  assert.equal(f.attached, 1); assert.equal(f.handle.isReady(), true);
  assert.deepEqual(f.loops, [true]); assert.equal(f.handle.isLooping(), true);
  for (const time of [0, 34, 68, 102]) f.frame(time);
  assert.deepEqual(f.loops, [true]); assert.ok(f.frames >= 3); assert.equal(f.handle.getStats().frames, f.frames);
  f.env.hidden = true; f.handle.wake();
  assert.deepEqual(f.loops, [true, false]); assert.equal(f.rafs.size, 0); assert.equal(f.handle.isLooping(), false);
  f.handle.wake(); assert.deepEqual(f.loops, [true, false]);
  f.env.hidden = false; f.handle.wake();
  assert.deepEqual(f.loops, [true, false, true]); assert.equal(f.rafs.size, 1);
  f.handle.dispose(); f.handle.dispose();
  assert.deepEqual(f.loops, [true, false, true, false]);
  assert.equal(f.disposed, 1); assert.equal(f.losses, 1); assert.equal(f.rafs.size, 0); assert.equal(f.timers.size, 0);
});

test('setSize resizes the backing store, keeps omitted axes and force-wakes', t => {
  t.mock.method(performance, 'now', () => 1000);
  const f = fixture({ external: true });
  assert.deepEqual(f.loops, []);
  f.handle.setPresentation({ visible: true, width: 400, height: 200 }); f.frame(0);
  assert.deepEqual([f.canvas.width, f.canvas.height], [400, 200]);
  f.handle.setSize(500, 250); f.frame(100);
  assert.deepEqual([f.canvas.width, f.canvas.height], [500, 250]);
  f.handle.setSize(undefined, 300); f.frame(200);
  assert.deepEqual([f.handle.getStats().width, f.handle.getStats().height], [500, 300]);
  f.env.dpr = 2; f.frame(300); assert.ok(f.canvas.width > 500);
  f.handle.dispose();
});

test('reseedTo applies the chosen seed and reseed() follows the pure helpers', () => {
  const f = fixture({ external: true });
  f.handle.setPresentation({ visible: true, width: 400, height: 200 }); f.frame(0);
  const chosen = nextReseedSeed(sceneryState(clock(), f.handle.elapsedSeconds(), null));
  f.handle.reseedTo(chosen);
  const applied = sceneryState(clock(), f.handle.elapsedSeconds(), null, chosen);
  assert.deepEqual(f.attributes.at(-1), sceneryAttributes(applied));
  assert.equal(f.handle.getStats().seed, chosen);
  const expected = nextReseedSeed(applied);
  assert.equal(f.handle.reseed(), expected); assert.equal(f.attributes.at(-1)!.seed, String(expected));
  f.handle.applyWeatherState({ seed: 4321, archetype: 'mega_anvil' });
  assert.deepEqual(f.attributes.at(-1), { seed: '4321', archetype: 'mega_anvil' });
  f.handle.dispose();
});

test('setReducedMotion settles the loop with one stop transition and resumes when cleared', t => {
  t.mock.method(performance, 'now', () => 1000);
  const f = fixture({ external: true });
  f.handle.setPresentation({ visible: true, width: 400, height: 200 }); f.frame(0);
  f.handle.setPointer(1, 1);
  f.handle.setReducedMotion(true);
  f.settle();
  assert.equal(f.handle.isLooping(), false); assert.equal(f.loops.at(-1), false);
  assert.equal(f.loops.filter(v => !v).length, 1);
  assert.equal(f.handle.acceptsPointer(), false);
  const draws = f.frames; f.handle.wake(); assert.equal(f.frames, draws);
  f.handle.setReducedMotion(false);
  assert.equal(f.handle.isLooping(), true); assert.equal(f.loops.at(-1), true);
  assert.equal(f.handle.acceptsPointer(), true);
  f.handle.dispose();
});

test('a missing context fails once, releases the owner and never loops', () => {
  const f = fixture({ gl: false });
  assert.deepEqual(f.reasons, ['webgl2-unavailable']); assert.equal(f.attached, 1); assert.equal(f.disposed, 1);
  assert.deepEqual(f.loops, []); assert.equal(f.handle.isReady(), false);
  f.handle.wake(); f.handle.reseed(); f.handle.dispose();
  assert.equal(f.disposed, 1); assert.equal(f.rafs.size, 0);
});

test('overlay yield gates direct renderer init, GL, loop and input work until resume', () => {
  let value = true;
  const listeners = new Set<(yielded: boolean) => void>();
  const signal = {
    current: () => value,
    subscribe(listener: (yielded: boolean) => void) { listeners.add(listener); listener(value); return () => listeners.delete(listener); },
  };
  const set = (next: boolean) => { value = next; for (const fn of [...listeners]) fn(next); };
  const f = fixture({ overlayYield: signal });
  assert.equal(f.handle.isReady(), false);
  assert.equal(f.glCalls.length, 0, 'initial yield allocates no GL');
  assert.equal(f.rafs.size, 0); assert.equal(f.timers.size, 0);
  assert.equal(f.attached, 1);
  f.handle.wake(); f.handle.userActivity(); f.handle.setSize(100, 100); f.handle.applyWeatherState({ seed: 7 });
  assert.equal(f.glCalls.length, 0, 'input and state work stay quiet while yielded');
  assert.equal(f.rafs.size, 0); assert.equal(f.timers.size, 0);
  set(false);
  assert.equal(f.handle.isReady(), true);
  assert.equal(f.loops.at(-1), true); assert.equal(f.rafs.size, 1);
  const calls = f.glCalls.length;
  f.frame(0);
  assert.ok(f.glCalls.length > calls); assert.equal(f.handle.getStats().frames, 1);
  set(true);
  assert.equal(f.rafs.size, 0); assert.equal(f.loops.at(-1), false);
  const frozen = f.glCalls.length;
  f.handle.wake(); f.handle.setSize(200, 200); f.handle.applyWeatherState({ seed: 9 }); f.frame(100);
  assert.equal(f.glCalls.length, frozen, 'zero GL while yielded');
  set(false);
  assert.equal(f.rafs.size, 1);
  f.frame(200); assert.ok(f.glCalls.length > frozen);
  f.handle.dispose();
  assert.equal(listeners.size, 0, 'dispose releases the overlay subscription');
  set(true);
});

test('an unknown ground id shows the default ground and reports both ids', () => {
  const f = fixture({ groundId: 'retired-ground' });
  assert.equal(f.handle.isReady(), true); assert.deepEqual(f.reasons, []);
  assert.deepEqual(f.handle.getInitStats().groundFallback, { requested: 'retired-ground', resolved: 'pasture' });
  f.handle.dispose();
});

test('a known or absent ground id reports no fallback', () => {
  for (const groundId of ['pasture', undefined]) {
    const f = fixture({ groundId });
    assert.equal(f.handle.isReady(), true);
    assert.equal(f.handle.getInitStats().groundFallback, undefined);
    f.handle.dispose();
  }
});

test('a paused resize or DPR change repaints one held still without animation, timers or cloud baking', t => {
  t.mock.method(performance, 'now', () => 1000);
  let date = clock();
  const f = fixture({ external: true, now: () => date });
  const paused = { visible: true, paused: true };
  const bakes = (from: number) => f.glCalls.slice(from).filter(call => call.name === 'bindFramebuffer' && call.args[1] !== null).length;
  f.handle.setPresentation({ visible: true, width: 400, height: 200 });
  const live = f.glCalls.length;
  for (const time of [0, 100, 200]) f.frame(time);
  assert.ok(bakes(live) > 0, 'control: live frames bake');
  f.handle.setPresentation(paused);
  assert.equal(f.rafs.size, 0); assert.equal(f.timers.size, 0);
  const held = { input: f.inputs.at(-1)!, attributes: f.attributes.at(-1), seed: f.handle.getStats().seed, elapsed: f.handle.elapsedSeconds() };
  date = new Date(2025, 0, 20, 2);
  let draws = f.frames;
  f.handle.repaintStill();
  assert.equal(f.frames, draws, 'an unchanged size is already painted');

  const still = (width: number, height: number) => {
    const from = f.glCalls.length;
    f.handle.repaintStill(); f.handle.repaintStill();
    assert.equal(f.frames, ++draws, 'one draw per changed size');
    assert.deepEqual([f.canvas.width, f.canvas.height], [width, height]);
    assert.equal(bakes(from), 0);
    const input = f.inputs.at(-1)!;
    assert.deepEqual([input.dt, input.elapsed, input.seasonPhase], [0, held.elapsed, held.input.seasonPhase]);
    assert.deepEqual(f.attributes.at(-1), held.attributes); assert.equal(f.handle.getStats().seed, held.seed);
    assert.equal(f.rafs.size, 0); assert.equal(f.timers.size, 0); assert.equal(f.handle.isLooping(), false);
  };
  f.handle.setPresentation({ ...paused, width: 500, height: 250 });
  assert.equal(f.frames, draws, 'the size change alone does not draw');
  still(500, 250);
  f.env.dpr = 1.25;
  still(625, 312);

  f.handle.setPresentation({ visible: true, paused: false });
  assert.equal(f.rafs.size, 1, 'resume schedules immediately');
  f.frame(300);
  assert.equal(f.frames, draws + 1); assert.notEqual(f.inputs.at(-1)!.seasonPhase, held.input.seasonPhase);
  f.handle.dispose();
});

test('repaintStill leaves live, hidden, inactive, lost and never-painted scenes untouched', t => {
  t.mock.method(performance, 'now', () => 1000);
  const cold = fixture({ external: true });
  cold.handle.setPresentation({ visible: true, paused: true, width: 400, height: 200 });
  cold.handle.repaintStill();
  assert.equal(cold.frames, 0); assert.equal(cold.rafs.size, 0); assert.equal(cold.timers.size, 0);
  cold.handle.dispose();

  const f = fixture({ external: true });
  f.handle.setPresentation({ visible: true, width: 400, height: 200 }); f.frame(0);
  const untouched = (label: string) => {
    const calls = f.glCalls.length, draws = f.frames;
    f.handle.repaintStill();
    assert.equal(f.glCalls.length, calls, label); assert.equal(f.frames, draws, label);
  };
  f.env.dpr = 2;
  untouched('live');
  f.handle.setPresentation({ visible: true, paused: true, width: 500 });
  f.env.hidden = true; untouched('hidden document'); f.env.hidden = false;
  f.handle.setPresentation({ visible: false }); untouched('invisible');
  f.handle.setPresentation({ visible: true, paused: true });
  f.handle.setActive(false); untouched('inactive'); f.handle.setActive(true);
  f.handle.setPresentation({ visible: true, paused: true, width: 0 }); untouched('empty size');
  f.handle.setPresentation({ visible: true, paused: true, width: 500 });
  f.canvas.dispatchEvent(new Event('webglcontextlost', { cancelable: true }));
  untouched('lost context');
  assert.equal(f.rafs.size, 0); assert.equal(f.timers.size, 0);
  f.handle.dispose();
});
