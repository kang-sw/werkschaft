import { test } from 'node:test';
import assert from 'node:assert/strict';
import { courtyardTint } from './ground-alhambra.ts';
import { bays, buildCourt, material, poolEnd } from './ground-alhambra-mesh.ts';
import { VERTEX_FLOATS } from './ground-gyeonghoeru-mesh.ts';
import { defaultGroundRegistry } from './ground-registry.ts';
import { DEG, buildCamera } from './math-utils.ts';
import { evaluateRuntimeBlend } from './runtime-blend.ts';
import { createSkyBase } from './sky-base.ts';
import { fakeGL } from './testing/sky-fixture.ts';
import type { GLCall } from './testing/sky-fixture.ts';
import type { GroundFrameInput, SeasonId } from './types.ts';

test('the seven vaulted bays, deep portal, tower and myrtles span different world depths', () => {
  const { vertices, indices } = buildCourt();
  assert.equal(vertices.length % VERTEX_FLOATS, 0);
  assert.ok(vertices.every(Number.isFinite));
  assert.equal(indices.length % 3, 0);
  assert.ok(indices.every(i => i < vertices.length / VERTEX_FLOATS));

  const lintels = new Array<number>(7).fill(0);
  let passage = false, tower = false, hedgeLeft = false, hedgeRight = false;
  for (let k = 0; k < vertices.length; k += VERTEX_FLOATS) {
    const x = vertices[k]!, y = vertices[k+1]!, z = vertices[k+2]!, mat = vertices[k+9]!;
    assert.ok(y >= -.01, 'mirror plane must not slice a visible solid');
    if (mat === material.myrtle && z < poolEnd && y > .9) {
      hedgeLeft ||= x < -4;
      hedgeRight ||= x > 4;
    }
    if (mat === material.earth && y > 16 && z > 40) tower = true;
    if (mat === material.marble && Math.abs(x) < .15 && z > 38) passage = true;
    if (mat !== material.moulding || Math.abs(z-29.69) > .06 || y > 6.16) continue;
    for (let j = 0; j < 7; j++) {
      const center = (bays[j]! + bays[j+1]!)/2;
      if (Math.abs(x-center) < .05) lintels[j] = Math.max(lintels[j]!, y);
    }
  }
  assert.ok(hedgeLeft && hedgeRight && passage && tower);
  assert.ok(lintels.every((height, j) => j === 3 ? height > 6 : height > 5 && height < 5.5));
});

test('myrtle tint follows the calendar continuously and honours explicit pins', () => {
  const date = new Date(2026, 4, 15);
  const phase = evaluateRuntimeBlend(date, 0, { weather: 'clear' }).seasonPhase;
  assert.ok(phase.t > 0 && phase.t < 1);
  const pin = (season: SeasonId) => courtyardTint(evaluateRuntimeBlend(date, 0, { season }).seasonPhase);
  const a = pin(phase.from), b = pin(phase.to);
  assert.deepEqual(courtyardTint(phase), a.map((x,i) => x + (b[i]!-x)*phase.t));
  assert.deepEqual(pin('summer'), [1, 1, 1]);
  assert.ok(pin('spring')[1] > 1 && pin('autumn')[0] > 1 && pin('winter')[2] > 1);
});

function uniforms(calls: GLCall[], name: string) {
  return calls.filter(c => c.name.startsWith('uniform') &&
    (c.args[0] as { name?: string })?.name === name).map(c => c.args.slice(1));
}

test('mirror follows the current pose and light, with instant season changes and cached sun depth', () => {
  const { gl, calls, live } = fakeGL({ trackTextures: true });
  const sky = createSkyBase(fakeGL().gl, { profile: 'rail-compact' });
  const ground = defaultGroundRegistry.create('alhambra', gl);
  const width = 826, height = 480;
  const camera = buildCamera({ ...ground.getCameraDefaults(), width, height, yaw: 3*DEG, pitch: -1.8*DEG });
  const input: GroundFrameInput = { width, height, elapsed: 3, dt: .03, pointerX: 1, pointerY: 0,
    pointerActive: true, dragging: false, reducedMotion: false };
  function draw(season: SeasonId, hour: number) {
    const blend = evaluateRuntimeBlend(new Date(2026, 5, 21, hour), 0, { season, weather: 'clear', sunriseHour: 6, sunsetHour: 18 });
    sky.applyWeatherState(blend.weatherState);
    sky.setRuntimeBlend(blend);
    sky.stepBake(0, 0);
    if (hour === 18) {
      // The shared sky eases a time jump. Check the new sun once it is on screen.
      for (let i = 1; i <= 400 && sky.isTransitioning(); i++) sky.stepBake(.1, .1*i);
      assert.equal(sky.isTransitioning(), false);
      assert.ok(sky.getEnvironmentFrame().keyDir[1] < .2);
    }
    calls.length = 0;
    const stats = ground.renderFrame!(camera, sky, { ...input, seasonPhase: blend.seasonPhase });
    const draws = calls.filter(c => c.name.startsWith('draw') && c.name !== 'drawBuffers');
    assert.equal(draws.length, stats.drawCalls);
    const court = draws.filter(c => c.name === 'drawElementsInstanced').slice(-2);
    assert.ok(court[0]!.framebuffer);
    assert.equal(court[1]!.framebuffer, null);
    const clip = calls.find(c => c.name === 'scissor' && c.framebuffer === court[0]!.framebuffer);
    assert.ok(clip && Number(clip.args[3]) > 0 && Number(clip.args[3]) < 1152);
    assert.equal(gl.isEnabled(gl.SCISSOR_TEST), false);
    assert.equal(court[0]!.program, court[1]!.program);
    const passes = calls.filter(c => c.program === court[0]!.program);
    assert.deepEqual(uniforms(passes,'uMirrorPass').flat(), [1,0]);
    for (const name of ['uProjection','uParallax','uKeyDir','uWeatherEnv','uSeason']) {
      const values = uniforms(passes,name);
      assert.equal(values.length, 2);
      assert.deepEqual(values[0], values[1]);
    }
    assert.deepEqual(uniforms(passes,'uSeason')[0], courtyardTint(blend.seasonPhase));
    assert.equal(uniforms(passes,'uWeatherEnv')[0]![1], sky.getEnvironmentFrame().snowCover);
    assert.ok(!calls.some(c => c.name === 'bufferData'));
    return { count: draws.length, eye: uniforms(passes,'uParallax')[0]!, snow: uniforms(passes,'uWeatherEnv')[0]![1] };
  }
  try {
    assert.equal(ground.label, '알함브라');
    const cold = draw('winter',12);
    assert.ok(Number(cold.snow) > 0);
    assert.ok(Number(cold.eye[0]) < 0);
    input.reducedMotion = true;
    const warm = draw('summer',12);
    assert.equal(warm.snow, 0);
    assert.ok(warm.eye[0] === 0);
    // Only the first draw bakes the material lattice. A new sun
    // direction redraws shadow depth without rebaking the materials.
    assert.equal(cold.count, 7);
    assert.equal(warm.count, 5);
    assert.equal(draw('autumn',18).count, 6);
  } finally {
    ground.dispose();
    ground.dispose();
    sky.dispose();
  }
  assert.equal(live.size, 0);
  assert.equal(gl.getError(), gl.NO_ERROR);
});

test('context loss stops draws and restoration creates fresh court and pool attachments', () => {
  const a = fakeGL({ trackTextures: true }), b = fakeGL({ trackTextures: true });
  const sky = createSkyBase(fakeGL().gl, { profile: 'rail-compact' });
  const ground = defaultGroundRegistry.create('alhambra', a.gl);
  const camera = buildCamera({ ...ground.getCameraDefaults(), width: 351, height: 558 });
  try {
    a.calls.length = 0;
    ground.onContextLost!();
    assert.equal(ground.render(camera, sky).drawCalls, 0);
    assert.equal(a.calls.length, 0);
    ground.onContextRestored!(b.gl);
    sky.stepBake(0, 0);
    assert.equal(ground.render(camera, sky).drawCalls, 7);
    const baked = b.calls.find(c => c.name === 'drawArrays');
    assert.ok(baked?.framebuffer);
    assert.ok(b.calls.some(c => c.name === 'texStorage2D' && c.framebuffer === baked.framebuffer && c.args[2] === b.gl.RG8));
    b.calls.length = 0;
    ground.render(camera, sky);
    assert.ok(!b.calls.some(c => c.framebuffer === baked.framebuffer));
    assert.ok(!b.calls.some(c => c.name === 'bindTexture' && a.live.has(c.args[1] as object)));
  } finally {
    ground.dispose();
    sky.dispose();
  }
  assert.equal(b.live.size, 0);
  assert.equal(b.gl.getError(), b.gl.NO_ERROR);
});

test('portrait keeps its culled court through pan, with full shadow casters and a wide fallback', () => {
  const { gl, calls } = fakeGL();
  const sky = createSkyBase(fakeGL().gl, { profile: 'rail-compact' });
  const ground = defaultGroundRegistry.create('alhambra', gl);
  const count = (width: number, height: number, yaw: number) => {
    calls.length = 0;
    ground.render(buildCamera({ ...ground.getCameraDefaults(), width, height, yaw: yaw*DEG }), sky);
    const draws = calls.filter(c => c.name === 'drawElementsInstanced');
    const main = Number(draws.at(-1)!.args[1]);
    assert.equal(draws.at(-2)!.args[1], main, 'the mirror must include the same geometry');
    return { main, first: Number(draws[0]!.args[1]) };
  };
  try {
    sky.stepBake(0, 0);
    const { main, first: full } = count(351, 558, 0);
    assert.ok(main > 0 && main < full);
    assert.equal(count(351, 558, 3).main, main);
    assert.equal(count(351, 558, -3).main, main);
    assert.equal(count(351, 558, 7).main, full);
    assert.equal(count(826, 480, 0).main, full);
  } finally {
    ground.dispose();
    sky.dispose();
  }
});
