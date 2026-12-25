import { test } from 'node:test';
import assert from 'node:assert/strict';
import { buildIce, iceState } from './ground-thaw-ice.ts';
import { buildShore } from './ground-thaw-range.ts';
import { defaultGroundRegistry } from './ground-registry.ts';
import { PASTURE_PARALLAX_SHIFT } from './ground-pasture.ts';
import { buildCamera, DEG } from './math-utils.ts';
import { evaluateSeasonPhase, evaluateRuntimeBlend } from './runtime-blend.ts';
import { createSkyBase } from './sky-base.ts';
import { fakeGL } from './testing/sky-fixture.ts';
import type { GLCall } from './testing/sky-fixture.ts';

test('calendar ice opens continuously into March, melts by July and refreezes in autumn', () => {
  const time = (month: number) => new Date(2026, month - 1, 15);
  const state = (date: Date) => iceState(evaluateRuntimeBlend(date, 0, { weather: 'clear' }).seasonPhase);
  assert.deepEqual(state(time(1)), [1, 0, 0, 0]);
  assert.deepEqual(state(time(3)), [0, 1, 0, 0]);
  assert.deepEqual(state(time(7)), [0, 0, 1, 0]);
  assert.ok(state(time(11))[3] > .65);
  const melting = evaluateSeasonPhase(time(5));
  assert.equal(melting.from, 'spring');
  assert.equal(melting.to, 'summer');
  assert.ok(melting.t > 0 && melting.t < 1);
  assert.equal(state(time(5))[2], melting.t);
  for (const boundary of [new Date(2024, 1, 29), new Date(2026, 0, 1), time(4), time(7), time(10)]) {
    const a = state(new Date(+boundary - 1000)), b = state(new Date(+boundary + 1000));
    assert.ok(a.every((v, i) => Math.abs(v - b[i]!) < .00001));
  }
});

test('an explicit season wins over snow, snow over calendar, and other weather keeps the calendar', () => {
  const july = new Date(2026, 6, 15);
  for (const season of ['winter', 'spring', 'summer', 'autumn'] as const) {
    const { seasonPhase } = evaluateRuntimeBlend(july, 0, { season, weather: 'snow' });
    assert.deepEqual(seasonPhase, { from: season, to: season, t: 0 });
  }
  assert.equal(iceState(evaluateRuntimeBlend(july, 0, { weather: 'snow' }).seasonPhase)[0], 1);
  assert.equal(iceState(evaluateRuntimeBlend(july, 0, { wmoCode: 75 }).seasonPhase)[0], 1);
  assert.equal(iceState(evaluateRuntimeBlend(july, 0, { weather: 'rain' }).seasonPhase)[2], 1);
});

test('the shore and floes have indexed, finite geometry spanning the water plane', () => {
  const field = buildIce();
  assert.ok(field.plates > 500);
  for (const [mesh, stride] of [[field, 14], [buildShore(), 6]] as const) {
    assert.equal(mesh.vertices.length % stride, 0);
    assert.equal(mesh.indices.length % 3, 0);
    assert.ok(mesh.vertices.every(Number.isFinite));
    assert.ok(mesh.indices.every(i => i < mesh.vertices.length / stride));
    let low = Infinity, high = -Infinity, far = 0;
    for (let k = 0; k < mesh.vertices.length; k += stride) {
      low = Math.min(low, mesh.vertices[k + 1]!);
      high = Math.max(high, mesh.vertices[k + 1]!);
      far = Math.max(far, mesh.vertices[k + 2]!);
    }
    assert.ok(low < 0 && high > (stride === 14 ? .14 : 400));
    assert.ok(far > (stride === 14 ? 120 : 10000));
  }
});

test('the near raft has large plates, fragments and chips beneath one broad left-hand divide', () => {
  const ice = buildIce().vertices;
  let large = 0, fragments = 0, chips = 0;
  for (let k = 0; k < ice.length; k += 14) {
    // Exactly one vertex per plate has zero radial fraction.
    if (ice[k + 13] !== 0 || ice[k + 7]! > 8 || Math.abs(ice[k + 6]!) > .72 * ice[k + 7]!) continue;
    const radius = ice[k + 8]!;
    if (radius > .38) large++;
    else if (radius > .1) fragments++;
    else chips++;
  }
  assert.ok(large >= 3 && fragments > large && chips > fragments);
  // Compare the projected elevation of the two sides, independent of
  // grid resolution. A few tall spikes must not stand in for a massif.
  const shore = buildShore().vertices, skyline = new Float32Array(72);
  for (let k = 0; k < shore.length; k += 6) {
    const z = shore[k + 2]!, bin = Math.floor(36 + 50 * shore[k]! / z);
    if (bin >= 0 && bin < skyline.length) skyline[bin] = Math.max(skyline[bin]!, shore[k + 1]! / z);
  }
  const left = skyline.subarray(0, 36), right = skyline.subarray(36);
  const peak = Math.max(...left);
  assert.ok(Math.max(...right) < peak * .8);
  assert.ok(left.filter(h => h > peak * .8).length >= 10);
});

const values = (calls: GLCall[], name: string) => calls.filter(c =>
  c.name.startsWith('uniform') && (c.args[0] as { name?: string })?.name === name).map(c => c.args.slice(1));

function lakeGL() {
  const f = fakeGL({ trackTextures: true });
  const gl = new Proxy(f.gl, {
    get(target, key) {
      if (key === 'getParameter') return (name: number) => name === target.MAX_TEXTURE_SIZE ? 4096 : target.getParameter(name);
      return Reflect.get(target, key);
    },
  });
  return { ...f, gl };
}

test('shadow, overhead, mirror and main passes share the season and pointer pose, then release their resources', () => {
  const { gl, calls, live } = lakeGL();
  const sky = createSkyBase(fakeGL().gl, { profile: 'rail-compact' });
  const ground = defaultGroundRegistry.create('thaw', gl);
  try {
    assert.equal(ground.label, '해빙');
    const width = 826, height = 480;
    const camera = buildCamera({ ...ground.getCameraDefaults(), width, height, yaw: 3 * DEG, pitch: -1.8 * DEG });
    const input = { width, height, elapsed: 4, dt: .03, pointerX: 1, pointerY: 0,
      pointerActive: true, dragging: false, reducedMotion: false, seasonPhase: evaluateSeasonPhase(new Date(2026, 2, 15)) };
    const stats = ground.renderFrame!(camera, sky, input);
    const draws = calls.filter(c => c.name.startsWith('draw') && c.name !== 'drawBuffers');
    assert.equal(stats.drawCalls, draws.length);
    assert.equal(new Set(draws.map(c => c.framebuffer)).size, 4);
    assert.equal(draws.filter(c => !c.framebuffer).length, 4);
    assert.deepEqual(values(calls, 'uPass').flat(), [2, 3, 1, 1, 1, 0, 0, 0, 0]);
    const pan = Math.tan(camera.yaw), tilt = Math.tan(camera.pitch);
    for (const v of values(calls, 'uParallax')) assert.deepEqual(v,
      [pan * PASTURE_PARALLAX_SHIFT, tilt * PASTURE_PARALLAX_SHIFT, pan, tilt]);
    for (const v of values(calls, 'uIce')) assert.deepEqual(v, [0, 1, 0, 0]);
    calls.length = 0;
    ground.renderFrame!(camera, sky, { ...input, reducedMotion: true, seasonPhase: evaluateSeasonPhase(new Date(2026, 0, 15)) });
    assert.equal(values(calls, 'uIce').length, draws.length);
    for (const v of values(calls, 'uIce')) assert.deepEqual(v, [1, 0, 0, 0]);
    for (const v of values(calls, 'uParallax')) assert.deepEqual(v, [0, 0, 0, 0]);
    for (const v of values(calls, 'uTime')) assert.deepEqual(v, [0]);
    assert.ok(!calls.some(c => c.name === 'bufferData'));
  } finally {
    ground.dispose(); ground.dispose();
    sky.dispose();
  }
  assert.equal(live.size, 0);
  assert.equal(gl.getError(), gl.NO_ERROR);
});

test('a lost context stops draws and rebuilding on a new context does not reuse dead attachments', () => {
  const first = lakeGL(), replacement = lakeGL();
  const sky = createSkyBase(fakeGL().gl, { profile: 'rail-compact' });
  const ground = defaultGroundRegistry.create('thaw', first.gl);
  const camera = buildCamera({ ...ground.getCameraDefaults(), width: 351, height: 558 });
  try {
    first.calls.length = 0;
    ground.onContextLost!();
    assert.equal(ground.render(camera, sky).drawCalls, 0);
    assert.equal(first.calls.length, 0);
    ground.onContextRestored!(replacement.gl);
    assert.ok(ground.render(camera, sky).drawCalls > 0);
    assert.equal(replacement.calls.filter(c => c.name === 'createFramebuffer').length, 3);
    assert.ok(!replacement.calls.some(c => c.name === 'bindTexture' && first.live.has(c.args[1] as object)));
  } finally {
    ground.dispose();
    sky.dispose();
  }
  assert.equal(replacement.live.size, 0);
  assert.equal(replacement.gl.getError(), replacement.gl.NO_ERROR);
});
