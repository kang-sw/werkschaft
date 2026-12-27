import test, { beforeEach, afterEach, mock } from 'node:test';
import assert from 'node:assert/strict';
import { mount } from './scenery-host.ts';
import { packHostFixture } from './testing/pack-host-fixture.ts';
import { galleryPack } from '../shader-pack/testing/gallery-fixture.ts';
import type { GroundFrameInput } from './types.ts';

// These tests control rAF time. CPU contention must not trigger the host's
// separate software-GPU yield rule while asserting a particular frame.
beforeEach(() => { mock.method(performance, 'now', () => 1000); });
afterEach(() => { mock.restoreAll(); });

function fixture(reduced = false) {
  const f = packHostFixture(), h = mount({ ...f.options, reduced });
  assert.equal(h.isReady(), true, JSON.stringify(h.getInitStats()));
  h.setPresentation({ visible: true, width: 320, height: 180 }); f.frame(0);
  f.sky.isTransitioning = () => false;
  return { ...f, h, sky: f.sky };
}
test('no-pack frames retain the legacy GL and ground/backdrop/precipitation order; hook frames own that order', () => {
  const f = fixture();
  f.sky.stepBake = () => { f.record('stepBake'); };
  f.sky.drawSkyBackdrop = () => { f.record('sky'); return 1; };
  f.sky.drawPrecipitation = () => { f.record('precip'); return 1; };
  f.r.reset(); f.frame(34);
  const legacy = ['stepBake', 'bindFramebuffer', 'viewport', 'clearColor', 'clearDepth', 'depthMask', 'clear', 'resize', 'update', 'ground', 'sky', 'precip'];
  assert.deepEqual(f.r.calls.map(c => c.name), legacy);
  let input: GroundFrameInput | undefined;
  f.ground.renderFrame = (_camera, _sky, raw) => { input = { ...raw! }; f.record('hook'); return { drawCalls: 1, grassInstances: 0 }; };
  f.h.setPointer(.8, -.6); f.r.reset(); f.frame(68);
  assert.deepEqual(f.r.calls.map(c => c.name), [...legacy.slice(0, 9), 'hook']);
  assert.equal(input!.pointerX, .9); assert.equal(input!.pointerY, .2); assert.equal(input!.pointerActive, true);
  assert.equal(input!.width, 320); assert.equal(input!.dt, .034);
  delete f.ground.renderFrame; f.r.reset(); f.frame(102);
  assert.deepEqual(f.r.calls.map(c => c.name), legacy, 'returning to legacy restores exactly the same calls');
  f.h.dispose();
});
test('pack swap reports identity, owns pass order, failed reload keeps the committed revision and null restores safe ground', async () => {
  const f = fixture(), events: string[] = [];
  const unsubscribe = f.h.onShaderPackEvent(e => events.push(e.type));
  const result = await f.h.setShaderPack(galleryPack()); assert.equal(result?.ok, true, JSON.stringify(result));
  f.sky.drawSkyBackdrop = () => { assert.fail('pack omits ws-sky'); };
  f.sky.drawPrecipitation = () => { assert.fail('pack omits ws-precip'); };
  f.order.length = 0; f.frame(34); assert.equal(f.order.includes('ground'), false);
  assert.deepEqual(f.h.getStats().pack, { id: 'pasture', layer: 'dev', rev: 'one' });
  assert.deepEqual((f.canvas as unknown as { __wsSceneryStats: unknown }).__wsSceneryStats, f.h.getStats());
  const bad = galleryPack(); bad.rev = 'bad'; bad.text['out.glsl'] = '#include "missing.glsl"';
  assert.equal((await f.h.setShaderPack(bad))?.ok, false);
  f.frame(68); assert.equal(f.order.includes('ground'), false); assert.equal(f.h.getStats().pack?.rev, 'one');
  assert.ok(events.includes('committed')); assert.ok(events.includes('error')); unsubscribe();
  f.sky.drawSkyBackdrop = () => 1; f.sky.drawPrecipitation = () => 0;
  await f.h.setShaderPack(null); f.frame(102);
  assert.equal(f.order.includes('ground'), true); assert.equal(f.h.getStats().pack, null); f.h.dispose();
});
test('first-load failure restores the registry ground', async () => {
  const f = fixture(), bad = galleryPack(); bad.text['out.glsl'] = '#include "missing.glsl"';
  f.order.length = 0;
  assert.equal((await f.h.setShaderPack(bad))?.ok, false); f.frame(34);
  assert.ok(f.order.includes('ground')); assert.equal(f.h.getStats().pack, null); f.h.dispose();
});
test('declared sky passes run at the pack position after one host sky step', async () => {
  const f = fixture(), order: string[] = [];
  f.sky.stepBake = () => { order.push('step'); };
  f.sky.drawSkyBackdrop = () => { order.push('sky'); f.record('pack-sky'); return 1; };
  f.sky.drawPrecipitation = () => { assert.fail('no precipitation pass is declared'); };
  const source = galleryPack({ passes: [
    { id: 'sky', type: 'ws-sky', profile: 'full', layers: 'ground', draw: true, target: 'screen' },
    { id: 'out', type: 'composite', frag: 'out.glsl' },
  ] });
  const outcome = await f.h.setShaderPack(source); assert.equal(outcome?.ok, true, JSON.stringify(outcome));
  f.r.reset(); f.frame(34);
  assert.deepEqual(order, ['step', 'sky']);
  const names = f.r.calls.map(c => c.name);
  assert.ok(names.lastIndexOf('drawArrays') > names.indexOf('pack-sky'), 'composite follows the pack sky pass');
  f.h.dispose();
});
test('context-loss quarantine restores safe ground and clearQuarantine commits the retained pack', async () => {
  const f = fixture(), events: string[] = []; f.h.onShaderPackEvent(e => events.push(e.type));
  await f.h.setShaderPack(galleryPack()); f.frame(34);
  for (let i = 0; i < 2; i++) {
    f.canvas.dispatchEvent(new Event('webglcontextlost', { cancelable: true }));
    f.canvas.dispatchEvent(new Event('webglcontextrestored')); f.frame(68 + i * 34);
  }
  assert.ok(events.includes('quarantine'));
  f.order.length = 0; f.frame(150); assert.ok(f.order.includes('ground')); assert.equal(f.h.getStats().pack, null);
  f.h.clearQuarantine(); f.order.length = 0; f.frame(184);
  assert.equal(f.h.getStats().pack?.id, 'pasture'); assert.equal(f.order.includes('ground'), false); f.h.dispose();
});
test('cadence OR preserves active pack fps while an idle dry pack stays at 6', async () => {
  const f = fixture();
  await f.h.setShaderPack(galleryPack()); f.frame(34); f.frame(6000); assert.equal(f.h.getStats().fpsMode, 6);
  const active = galleryPack({ cadence: { activeWhen: '1', activeFps: 20, idleFps: 6 } }); active.rev = 'active';
  await f.h.setShaderPack(active); f.frame(6200); assert.equal(f.h.getStats().fpsMode, 20);
  f.h.setPointer(.5, .5); f.frame(6234); assert.equal(f.h.getStats().fpsMode, 30); f.h.dispose();
});
test('pending parallel compilation keeps reduced-motion frames scheduled until the transaction commits', async () => {
  const f = fixture(true);
  // Reduced motion settles the initial sky burst before going idle at zero scheduled frames.
  let t = 0;
  for (let i = 0; i < 200 && f.frames.size > 0; i++) f.frame(t += 200);
  assert.equal(f.frames.size, 0);
  f.r.options.parallel = true;
  const loaded = f.h.setShaderPack(galleryPack());
  f.h.setPresentation({ visible: true });
  assert.equal(f.frames.size, 1);
  f.frame(t += 200); f.frame(t += 200); assert.equal(f.frames.size, 1); assert.equal(f.h.getStats().pack, null);
  f.r.parallelComplete = true; f.frame(t += 200);
  assert.equal((await loaded)?.ok, true); assert.equal(f.h.getStats().pack?.id, 'pasture'); assert.equal(f.frames.size, 0);
  f.h.dispose();
});
test('initial pack option and idle pending loads keep rendering, and visibility still suspends compilation', async () => {
  const f = packHostFixture(), h = mount({ ...f.options, shaderPack: galleryPack(), isIdle: () => true });
  assert.equal(h.getStats().pack?.id, 'pasture');
  h.setPresentation({ visible: true, width: 320, height: 180 }); f.frame(0);
  f.r.options.parallel = true;
  const next = galleryPack(); next.rev = 'parallel'; next.text['out.glsl'] += '\n// reload';
  const loaded = h.setShaderPack(next);
  f.frame(34); assert.equal(h.getStats().fpsMode, 30); assert.equal(f.frames.size, 1);
  h.setPresentation({ visible: false }); assert.equal(f.frames.size, 0);
  f.r.parallelComplete = true; h.setPresentation({ visible: true }); f.frame(68);
  assert.equal((await loaded)?.ok, true); assert.equal(h.getStats().pack?.rev, 'parallel'); h.dispose();
});
test('queued loads supersede before asynchronous initialization; disposal settles queued promises', async () => {
  const f = packHostFixture(); f.doc.hidden = true;
  const h = mount({ ...f.options, asyncInit: true, yieldTask: () => Promise.resolve() });
  const old = h.setShaderPack(galleryPack()), next = h.setShaderPack(galleryPack());
  assert.deepEqual(await old, { ok: false, superseded: true });
  h.dispose(); assert.deepEqual(await next, { ok: false, superseded: true });
});
