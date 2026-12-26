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
import type { GroundFrameInput, SeasonPhase } from './types.ts';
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
  assert.ok(field.indices.length / 3 < 190_000);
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

function lakeGL(samples = 0) {
  const f = fakeGL({ trackTextures: true });
  const gl = new Proxy(f.gl, {
    get(target, key) {
      if (key === 'getParameter') return (name: number) => {
        if (name === target.SAMPLES) return samples;
        return name === target.MAX_TEXTURE_SIZE ? 4096 : target.getParameter(name);
      };
      if (key === 'getInternalformatParameter') return () => new Int32Array([4, 2]);
      return Reflect.get(target, key);
    },
  });
  return { ...f, gl };
}

test('one terrain capture feeds both views while season and pointer stay live', () => {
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
    assert.equal(new Set(draws.map(c => c.framebuffer)).size, 6);
    assert.equal(draws.filter(c => !c.framebuffer).length, 3);
    assert.deepEqual(values(calls, 'uPass').flat(), [2, 3, 1, 1, 0, 0, 0]);
    const bake = draws[0]!;
    assert.ok(bake.framebuffer && Number(bake.args[1]) > 3_000_000);
    const ice = draws.filter(c => c.name === 'drawElementsInstanced' && c !== bake);
    assert.equal(ice.length, 4);
    assert.ok(ice.every(c => c.args[1] === ice[0]!.args[1]));
    assert.equal(calls.filter(c => c.name === 'deleteBuffer').length, 2);
    const attachments = calls.filter(c => c.name === 'framebufferTexture2D' && c.framebuffer === bake.framebuffer);
    assert.equal(attachments.length, 2);
    function checkShore() {
      for (const attachment of attachments) {
        const bound = calls.filter(c => c.name === 'bindTexture' && c.args[1] === attachment.args[3]);
        assert.ok(bound.some(c => !c.framebuffer));
        assert.ok(bound.some(c => c.framebuffer && c.framebuffer !== bake.framebuffer));
      }
    }
    checkShore();
    const pan = Math.tan(camera.yaw), tilt = Math.tan(camera.pitch);
    for (const v of values(calls, 'uParallax')) assert.deepEqual(v,
      [pan * PASTURE_PARALLAX_SHIFT, tilt * PASTURE_PARALLAX_SHIFT, pan, tilt]);
    for (const v of values(calls, 'uIce')) assert.deepEqual(v, [0, 1, 0, 0]);
    calls.length = 0;
    ground.renderFrame!(camera, sky, { ...input, reducedMotion: true, seasonPhase: evaluateSeasonPhase(new Date(2026, 0, 15)) });
    checkShore();
    assert.ok(!calls.some(c => c.name === 'bindFramebuffer' && c.args[1] === bake.framebuffer));
    assert.equal(values(calls, 'uIce').length, draws.length - 1);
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

test('depth maps follow the ice, while only the shadow follows the light', () => {
  const { gl, calls } = lakeGL();
  const ground = defaultGroundRegistry.create('thaw', gl);
  const sky = createSkyBase(fakeGL().gl, { profile: 'rail-compact' });
  const env = sky.getEnvironmentState();
  const view = { getEnvironmentFrame: () => env, getEnvironmentState: () => env, bindSamplers: sky.bindSamplers };
  const march = evaluateSeasonPhase(new Date(2026, 2, 15));
  function check(angle: number, passes: number[], seasonPhase: SeasonPhase = march, yaw = 0, reducedMotion = false) {
    calls.length = 0;
    env.keyDir = [Math.cos(angle * DEG), Math.sin(angle * DEG), 0];
    const width = yaw ? 351 : 826, height = yaw ? 558 : 480;
    const camera = buildCamera({ ...ground.getCameraDefaults(), width, height, yaw: yaw * DEG });
    const stats = ground.renderFrame!(camera, view, { width, height, dt: .03, elapsed: angle, seasonPhase,
      pointerX: .5, pointerY: .5, pointerActive: false, dragging: false, reducedMotion });
    const draws = calls.filter(c => c.name.startsWith('draw') && c.name !== 'drawBuffers');
    assert.equal(stats.drawCalls, draws.length);
    assert.deepEqual(values(calls, 'uPass').flat().filter(p => p === 2 || p === 3), passes);
    const dirs = values(calls, 'uShadowDir');
    assert.ok(dirs.length > 0);
    for (const dir of dirs) assert.deepEqual(dir, dirs[0]);
    if (passes.includes(2)) assert.deepEqual(dirs[0], values(calls, 'uKeyDir')[0]);
    for (const v of values(calls, 'uIce')) assert.deepEqual(v, iceState(seasonPhase));
    return dirs[0];
  }
  try {
    const first = check(45, [2, 3]);
    assert.deepEqual(check(45, [], { from: 'spring', to: 'spring', t: 0 }, 3), first);
    assert.deepEqual(check(45.0015, [], march, -3), first);
    assert.notDeepEqual(values(calls, 'uKeyDir')[0], first);
    check(45.0025, [2]);
    check(45.003, [2], march, 0, true);
    check(2, [2]);
    check(2.001, [2]); // Below .002 degrees but more than half a texel at grazing incidence.
    for (const season of ['summer', 'autumn', 'winter', 'spring'] as const) {
      const phase = { from: season, to: season, t: 0 };
      check(2.001, [2, 3], phase);
      check(2.001, [], phase);
    }
    check(2.001, [2, 3], { from: 'spring', to: 'summer', t: .1 });
    check(2.001, [2, 3], { from: 'spring', to: 'summer', t: .2 });
  } finally {
    ground.dispose();
    sky.dispose();
  }
});

test('reflected ice follows lighting, weather and pose while sky, shore and water stay live', () => {
  const { gl, calls } = lakeGL();
  const ground = defaultGroundRegistry.create('thaw', gl);
  const sky = createSkyBase(fakeGL().gl, { profile: 'rail-compact' });
  const env = sky.getEnvironmentState();
  const view = { getEnvironmentFrame: () => env, getEnvironmentState: () => env, bindSamplers: sky.bindSamplers };
  const input = { width: 826, height: 480, elapsed: 0, dt: .03, pointerX: 0, pointerY: 0, pointerActive: false,
    dragging: false, reducedMotion: false, seasonPhase: evaluateSeasonPhase(new Date(2026, 2, 15)) };
  function draw(yaw = 0, pitch = 0) {
    calls.length = 0;
    const camera = buildCamera({ ...ground.getCameraDefaults(), width: input.width, height: input.height, yaw, pitch });
    input.elapsed += input.dt;
    const stats = ground.renderFrame!(camera, view, input);
    const draws = calls.filter(c => c.name.startsWith('draw') && c.name !== 'drawBuffers');
    assert.equal(stats.drawCalls, draws.length);
    assert.equal(draws.filter(c => !c.framebuffer).length, 3);
    return draws;
  }
  try {
    const attachments = calls.filter(c => c.name === 'framebufferTexture2D' && c.args[1] === gl.COLOR_ATTACHMENT0);
    const first = draw();
    const skyTarget = first[4]!.framebuffer, iceTarget = first[3]!.framebuffer;
    assert.ok(iceTarget && skyTarget && skyTarget !== iceTarget);
    const colourOf = (target: WebGLFramebuffer) => attachments.find(c => c.framebuffer === target)!.args[3];
    const reflection = colourOf(iceTarget), composite = colourOf(skyTarget);
    function check(refresh: boolean, yaw = 0, pitch = 0) {
      const draws = draw(yaw, pitch);
      assert.equal(draws.filter(c => c.framebuffer === skyTarget).length, 1);
      assert.ok(calls.some(c => c.framebuffer === skyTarget && c.name === 'bindTexture' && c.args[1] === reflection));
      assert.ok(calls.some(c => !c.framebuffer && c.name === 'bindTexture' && c.args[1] === composite));
      assert.equal(draws.some(c => c.framebuffer === iceTarget), refresh);
      assert.equal(calls.some(c => c.name === 'bindFramebuffer' && c.args[1] === iceTarget), refresh);
      assert.equal(calls.some(c => c.name === 'clearBufferfv' && c.framebuffer === iceTarget), refresh);
    }
    check(false);
    env.windVec[0] += .02;
    env.rainIntensity = .4;
    env.lightning = 1;
    check(false);
    check(true, DEG);
    check(true, DEG, DEG);
    check(false, DEG, DEG);
    check(true);
    input.width = 413; input.height = 240;
    check(true);
    check(false);
    for (const colour of [env.keyCol, env.ambientColor, env.fogColor]) {
      colour[1] += .001;
      check(true);
    }
    for (const name of ['snowCover', 'nightFactor', 'overcast', 'fogBoost'] as const) {
      env[name] += .001;
      check(true);
    }
    env.keyDir = [1, .4, 0];
    check(true);
    env.keyDir = [1, .40001, 0];
    check(true);
    input.seasonPhase = evaluateSeasonPhase(new Date(2026, 6, 15));
    check(true);
    check(false);
  } finally {
    ground.dispose();
    sky.dispose();
  }
});

test('the resolved bank and mirror share a bounded clock drift and exact camera and weather invalidation', () => {
  const { gl, calls, live } = lakeGL(4);
  const sky = createSkyBase(fakeGL().gl, { profile: 'rail-compact' });
  const ground = defaultGroundRegistry.create('thaw', gl);
  const env = sky.getEnvironmentState();
  const view = { getEnvironmentFrame: () => env, getEnvironmentState: () => env, bindSamplers: sky.bindSamplers };
  const input: GroundFrameInput = { width: 351, height: 558, elapsed: 0, dt: .03, pointerX: 0, pointerY: 0, pointerActive: false,
    dragging: false, reducedMotion: false, seasonPhase: evaluateSeasonPhase(new Date(2026, 2, 15)) };
  function check(expected: 'reuse' | 'refresh' | 'direct', yaw = 0) {
    calls.length = 0;
    const camera = buildCamera({ ...ground.getCameraDefaults(), width: input.width, height: input.height, yaw });
    input.elapsed += input.dt;
    const stats = ground.renderFrame!(camera, view, input);
    const draws = calls.filter(c => c.name.startsWith('draw') && c.name !== 'drawBuffers');
    assert.equal(stats.drawCalls, draws.length);
    const meshes = draws.filter(c => c.name === 'drawElementsInstanced');
    const copies = calls.filter(c => c.name === 'blitFramebuffer');
    assert.equal(copies.length, expected === 'refresh' ? 1 : 0);
    assert.equal(meshes.some(c => !c.framebuffer), expected === 'direct');
    if (expected === 'reuse') assert.equal(meshes.length, 0);
    if (expected === 'refresh') {
      assert.ok(meshes.length >= 2);
      assert.notEqual(meshes.at(-2)!.framebuffer, meshes.at(-1)!.framebuffer);
    }
    assert.equal(gl.isEnabled(gl.BLEND), false);
    assert.equal(gl.isEnabled(gl.SCISSOR_TEST), false);
    assert.equal(gl.isEnabled(gl.DEPTH_TEST), true);
  }
  try {
    assert.equal(calls.filter(c => c.name === 'renderbufferStorageMultisample' && c.args[1] === 4).length, 2);
    env.weather = 'clear';
    env.snowCover = .1;
    check('refresh');
    const baseline = env.ambientColor[0];
    env.ambientColor[0] = baseline + .0000006;
    env.snowCover += .0000001;
    check('reuse');
    env.ambientColor[0] = baseline + .0000012;
    check('refresh'); // Compare with the drawn state, not the previous frame.
    env.keyCol[1] += .000007;
    check('reuse');
    env.keyCol[1] += .000007;
    check('refresh');
    env.weather = 'overcast';
    check('refresh');
    check('reuse');
    check('refresh', .0000001);
    check('refresh');
    input.reducedMotion = true;
    env.snowCover += .0000001;
    check('refresh');
    input.reducedMotion = false;
    env.lightning = .8;
    check('direct');
    env.lightning = 0;
    check('refresh');
    env.precipEnabled = true;
    env.precipType = 1;
    env.precipIntensity = .4;
    check('direct');
    env.precipEnabled = false;
    check('refresh');
    for (const season of ['winter', 'summer', 'spring'] as const) {
      input.seasonPhase = { from: season, to: season, t: 0 };
      check(season === 'winter' ? 'direct' : 'refresh');
      check(season === 'winter' ? 'direct' : 'reuse');
    }
    input.width = 826; input.height = 480;
    check('refresh');
    check('reuse');
    input.width = 2000;
    check('direct');
    input.height = 1000; input.width = 1024;
    check('direct');
  } finally {
    ground.dispose();
    sky.dispose();
  }
  assert.equal(live.size, 0);
  assert.equal(gl.getError(), gl.NO_ERROR);
});

test('a lost context stops draws and rebuilding on a new context does not reuse dead attachments', () => {
  const first = lakeGL(4), replacement = lakeGL(4);
  const sky = createSkyBase(fakeGL().gl, { profile: 'rail-compact' });
  const ground = defaultGroundRegistry.create('thaw', first.gl);
  const camera = buildCamera({ ...ground.getCameraDefaults(), width: 351, height: 558 });
  try {
    ground.render(camera, sky);
    first.calls.length = 0;
    ground.onContextLost!();
    assert.equal(ground.render(camera, sky).drawCalls, 0);
    assert.equal(first.calls.length, 0);
    ground.onContextRestored!(replacement.gl);
    assert.ok(ground.render(camera, sky).drawCalls > 0);
    assert.deepEqual(values(replacement.calls, 'uPass').flat().slice(0, 2), [2, 3]);
    assert.equal(replacement.calls.filter(c => c.name === 'createFramebuffer').length, 7);
    assert.equal(replacement.calls.filter(c => c.name === 'createRenderbuffer').length, 2);
    assert.equal(replacement.calls.filter(c => c.name === 'drawElementsInstanced' && Number(c.args[1]) > 3_000_000).length, 1);
    assert.ok(!replacement.calls.some(c => c.name === 'bindTexture' && first.live.has(c.args[1] as object)));
  } finally {
    ground.dispose();
    sky.dispose();
  }
  assert.equal(replacement.live.size, 0);
  assert.equal(replacement.gl.getError(), replacement.gl.NO_ERROR);
});
