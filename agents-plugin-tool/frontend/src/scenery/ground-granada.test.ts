import { test } from 'node:test';
import assert from 'node:assert/strict';
import { seasonWeights } from './ground-granada.ts';
import { buildCrown, buildLand, crownShadow, EYE, hillside } from './ground-granada-land.ts';
import { buildTown, CELL, DATUM, FIELD_DEPTH, FIELD_WIDTH, SHOP, TILE, TOWER, TOWN_STRIDE, WALL } from './ground-granada-town.ts';
import { defaultGroundRegistry } from './ground-registry.ts';
import { buildCamera, DEG } from './math-utils.ts';
import { evaluateRuntimeBlend } from './runtime-blend.ts';
import { fakeGL } from './testing/sky-fixture.ts';
import type { GLCall } from './testing/sky-fixture.ts';
import { createSkyBase } from './sky-base.ts';

test('Granada follows calendar transitions and an explicit season pins every material even in snow', () => {
  const may = new Date(2026, 4, 23, 12);
  const phase = evaluateRuntimeBlend(may, 0, { weather: 'rain' }).seasonPhase;
  assert.ok(phase.t > 0 && phase.t < 1);
  assert.deepEqual(seasonWeights(phase), [1 - phase.t, phase.t, 0, 0]);
  for (const [i, season] of (['spring', 'summer', 'autumn', 'winter'] as const).entries()) {
    const { seasonPhase } = evaluateRuntimeBlend(may, 0, { season, weather: 'snow' });
    assert.deepEqual(seasonWeights(seasonPhase), [0, 1, 2, 3].map(j => +(i === j)));
  }
});

test('Granada has solid rooftops, a raised belfry, plaza lights and gardens at multiple depths', () => {
  const town = buildTown();
  assert.ok(town.houses > 500);
  assert.ok(hillside(308, 785) > EYE && hillside(-308, 785) < EYE);
  for (const [mesh, stride] of [[town, TOWN_STRIDE], [buildLand(), 6], [buildCrown(true), 6], [buildCrown(false), 6]] as const) {
    assert.equal(mesh.indices.length % 3, 0);
    assert.equal(mesh.vertices.length % stride, 0);
    assert.ok(mesh.vertices.every(Number.isFinite));
    assert.ok(mesh.indices.every(i => i < mesh.vertices.length / stride));
    if (!('visible' in mesh)) {
      const caster = crownShadow(mesh.vertices);
      assert.ok(caster.indices.length > 0 && caster.indices.length < mesh.indices.length / 4);
      assert.ok(caster.vertices.every(Number.isFinite));
      assert.ok(caster.indices.every(i => i < caster.vertices.length / 6));
    } else {
      assert.ok(mesh.visible.length > 0 && mesh.visible.length < mesh.indices.length);
      assert.equal(mesh.visible.length % 3, 0);
      assert.ok(mesh.visible.every(i => i < mesh.vertices.length / stride));
    }
  }
  let roof = 0, tower = 0, front = 0, back = 0, plaza = 0;
  const v = town.vertices;
  for (let i = 0; i < v.length; i += TOWN_STRIDE) {
    const finish = v[i + 9], z = v[i + 2]!;
    if (finish === TILE && v[i + 4]! > 0 && v[i + 4]! < 1) roof++;
    if (finish === TOWER && v[i + 1]! > EYE + 12) tower++;
    if (finish === WALL && z > 500) back++;
    if (finish === SHOP && z < 235) front++;
  }
  assert.ok(roof > town.houses * 6 && tower > 0 && front > 0 && back > 0);
  for (let i = 0; i < town.lights.length; i += 4) if (town.lights[i + 2]! < 204) plaza++;
  assert.ok(plaza > 10 && town.lights.length > 400);
  assert.ok(town.olives.length > 8 * 180 && town.spires.length > 8 * 12);
});

test('rotated Granada houses and shops clear neighbouring eaves at all four corners', () => {
  const { vertices: v, houses, heights } = buildTown();
  assert.equal(heights.length, FIELD_WIDTH * FIELD_DEPTH);
  // Read the emitted wall quads directly. Wings and rooftop rooms share
  // the seed of their parent building and may meet at the same wall.
  const walls: number[][] = [];
  const quad = 4 * TOWN_STRIDE;
  for (let i = 0; i < v.length; i += quad) {
    if (v[i + 9] === SHOP || v[i + 9] === WALL) {
      walls.push([i, i + quad, i + 2 * quad, i + 3 * quad]);
      const x = Math.floor((v[i]! + v[i + 2 * quad]!) / (2 * CELL)) + FIELD_WIDTH / 2;
      const z = Math.floor((v[i + 2]! + v[i + 2 * quad + 2]!) / (2 * CELL));
      assert.ok(heights[z * FIELD_WIDTH + x]! >= Math.floor(v[i + 2 * TOWN_STRIDE + 1]! + DATUM));
      i += 3 * quad;
    }
  }
  assert.equal(new Set(walls.map(a => v[a[0]! + 14])).size, houses);
  assert.ok(walls.length > houses * 1.1);
  // At least one wall must face all four corners of the other building
  // across a gap wide enough for two 31 cm overhangs.
  const clear = (a: number[], b: number[]) => a.some(i => b.every(j =>
    (v[j]! - v[i]!) * v[i + 3]! + (v[j + 2]! - v[i + 2]!) * v[i + 5]! >= .62));
  for (const [i, a] of walls.entries()) {
    for (let j = 0; j < i; j++) {
      const b = walls[j]!;
      if (v[a[0]! + 14] === v[b[0]! + 14]) continue;
      assert.ok(clear(a, b) || clear(b, a), `overlapping houses ${i} and ${j}`);
    }
  }
});

function context() {
  const f = fakeGL({ trackTextures: true });
  const gl = new Proxy(f.gl, {
    get(target, key) {
      if (key === 'getParameter') return (name: number) => name === target.MAX_TEXTURE_SIZE ? 4096 : target.getParameter(name);
      return Reflect.get(target, key);
    },
  });
  return { ...f, gl };
}

const uniforms = (calls: GLCall[], name: string) => calls.filter(c => c.name.startsWith('uniform')
  && (c.args[0] as { name?: string })?.name === name).map(c => c.args.slice(1));

test('pan and season reuse sun depth, clock changes invalidate it, and context loss stops draws', () => {
  const first = context(), next = context(), { calls } = first;
  const sky = createSkyBase(fakeGL().gl, { profile: 'rail-compact' });
  const ground = defaultGroundRegistry.create('granada', first.gl);
  const base = ground.getCameraDefaults(), width = 351, height = 558;
  const camera = buildCamera({ ...base, width, height });
  const pose = buildCamera({ ...base, width, height, yaw: 3 * DEG, pitch: -1.8 * DEG });
  const input = { width, height, dt: 1 / 30, elapsed: 12, pointerX: 1, pointerY: 0, pointerActive: true,
    dragging: false, reducedMotion: false };
  const draws = () => calls.filter(c => c.name.startsWith('draw') && c.name !== 'drawBuffers');
  try {
    assert.equal(ground.label, '그라나다');
    const frame = ground.renderFrame!(camera, sky, input);
    assert.equal(frame.drawCalls, draws().length);
    const capture = draws()[0]!.framebuffer;
    assert.ok(capture);
    assert.equal(draws().filter(c => c.framebuffer === capture).length, 2);
    assert.ok(calls.some(c => c.name === 'deleteFramebuffer' && c.args[0] === capture));
    calls.length = 0;
    ground.renderFrame!(pose, sky, { ...input, seasonPhase: { from: 'summer', to: 'autumn', t: .25 } });
    assert.ok(draws().every(c => !c.framebuffer));
    assert.ok(!calls.some(c => c.name === 'bufferData' || c.name === 'texStorage2D'));
    assert.deepEqual(uniforms(calls, 'uCrownMaterial'), [[3]]);
    assert.deepEqual(uniforms(calls, 'uCrownDepth'), [[4]]);
    const triangles = draws().reduce((sum, c) => {
      const elements = c.name === 'drawElementsInstanced';
      return sum + Number(c.args[elements ? 1 : 2]) * Number(c.args[elements ? 4 : 3] ?? 1) / 3;
    }, 0);
    assert.ok(triangles > 100000 && triangles + 500 < 240000);
    assert.equal(uniforms(calls, 'uSeasons').length, 3);
    assert.deepEqual(uniforms(calls, 'uMasonry'), [[2], [2], [2]]);
    for (const weights of uniforms(calls, 'uSeasons')) assert.deepEqual(weights, [0, .75, .25, 0]);
    const x = Math.tan(pose.yaw), y = Math.tan(pose.pitch);
    for (const shift of uniforms(calls, 'uParallax')) assert.deepEqual(shift, [22*x, 22*y, x, y]);

    calls.length = 0;
    const env = sky.getEnvironmentFrame();
    const changed = { ...sky, getEnvironmentFrame: () => ({ ...env, keyDir: env.moonDir, nightFactor: 1, wetness: .71, snowCover: .33 }) };
    ground.renderFrame!(pose, changed, { ...input, reducedMotion: true });
    const shadow = draws().filter(c => c.framebuffer);
    assert.equal(shadow.length, 5);
    assert.ok(shadow.every(c => c.framebuffer !== capture));
    assert.ok(shadow.some(c => c.args[1] === 1718 * 3 && c.args[4] === 220));
    assert.equal(draws().filter(c => !c.framebuffer).length, 5);
    for (const shift of uniforms(calls, 'uParallax')) assert.deepEqual(shift, [0, 0, 0, 0]);
    assert.ok(uniforms(calls, 'uWeatherEnv').some(([wet, snow]) => wet === .71 && snow === .33));
    calls.length = 0;
    ground.onContextLost!();
    assert.equal(ground.render(camera, sky).drawCalls, 0);
    assert.equal(calls.length, 0);
    ground.onContextRestored!(next.gl);
    assert.ok(ground.render(camera, sky).drawCalls > 0);
    assert.ok(!next.calls.some(c => c.name === 'bindTexture' && first.live.has(c.args[1] as object)));
  } finally {
    ground.dispose();
    ground.dispose();
    sky.dispose();
  }
  assert.equal(next.live.size, 0);
  assert.equal(next.gl.getError(), next.gl.NO_ERROR);
});
