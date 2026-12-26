import { test } from 'node:test';
import assert from 'node:assert/strict';
import { buildSpruce, buildVillage, buildFalls } from './ground-alps-details.ts';
import { axis, falls, floorY, hamlet, mountain, spurY, wallPoint, buildValley, splitCliff } from './ground-alps-terrain.ts';
import { defaultGroundRegistry } from './ground-registry.ts';
import { fakeGL } from './testing/sky-fixture.ts';
import { createSkyBase } from './sky-base.ts';
import { buildCamera, DEG } from './math-utils.ts';
import { PASTURE_PARALLAX_SHIFT, pastureFrame } from './ground-pasture.ts';
import type { SeasonPhase } from './types.ts';
import type { GLCall } from './testing/sky-fixture.ts';

test('the village lies below the lookout and each hanging valley has a continuous limestone drop', () => {
  assert.ok(floorY(0, 1800) < -370);
  assert.deepEqual(wallPoint(1, 1900, 0), wallPoint(-1, 1900, 0));
  assert.equal(wallPoint(1, 1900, 0)[0], axis(1900));
  for (const { side, z } of falls) {
    const foot = wallPoint(side, z, 420), lip = wallPoint(side, z, 720);
    assert.ok(lip[1] - foot[1] > 75);
    assert.ok(Math.abs(lip[0] - foot[0]) < lip[1] - foot[1]);
  }
  assert.ok(mountain(-2110, 12780) > 2200);
  const settlement = buildVillage();
  assert.ok(settlement.houses > 50);
  assert.deepEqual(settlement, buildVillage());
});

test('the opening trough joins both aprons without a vertical step', () => {
  for (const side of [-1, 1]) for (const z of [770, 1030, 1270, 1560, 1880]) {
    const at = wallPoint(side, z, 180), beyond = wallPoint(side, z, 180.001);
    assert.ok(Math.abs(at[1] - beyond[1]) < .001);
  }
});

test('limestone and valley meshes partition the original cells without overlap or gaps', () => {
  const valley = buildValley();
  const { cached, live, patch } = splitCliff(valley);
  assert.equal(cached.length + live.length, valley.indices.length);
  assert.ok(live instanceof Uint16Array);
  const stride = 12;
  // The live shader omits permanent and spring snow, road, river and near-field turf.
  for (let i = 0; i < patch.length; i += stride) {
    assert.ok(patch[i + 1]! < 300 && patch[i + 2]! > 1170);
    assert.ok(patch[i + 8]! > 7 && patch[i + 9]! > 204);
  }
  // Reassemble in the original order, checking every corner of each
  // omitted cell against its packed counterpart, including edge normals.
  let baked = 0, wall = 0;
  for (let i = 0; i < valley.indices.length; i += 6) {
    if (cached[baked] === valley.indices[i]) {
      for (let j = 0; j < 6; j++) assert.equal(cached[baked++], valley.indices[i + j]);
      continue;
    }
    for (let j = 0; j < 6; j++) {
      const a = valley.indices[i + j]! * stride, b = live[wall++]! * stride;
      assert.deepEqual(patch.subarray(b, b + stride), valley.vertices.subarray(a, a + stride));
    }
  }
  assert.equal(baked, cached.length);
  assert.equal(wall, live.length);
});

test('the hillside hamlet has grounded buildings, a steeple and lit windows', () => {
  const { vertices } = buildVillage();
  const stride = 10; // position, normal, albedo, emission
  assert.equal(vertices.length % (stride * 3), 0);
  assert.ok(vertices.every(Number.isFinite));
  const roofs = new Set<number>(), foundations = new Set<number>();
  let lights = 0, highest = 0;
  for (let i = 0; i < vertices.length; i += stride) {
    const x = vertices[i]!, y = vertices[i + 1]!, z = vertices[i + 2]!;
    if (z > 550) continue;
    const height = y - spurY(x, z);
    highest = Math.max(highest, height);
    if (vertices[i + 9]! > 0) lights++;
    const site = hamlet.findIndex(([a, b]) => Math.hypot(a - x, b - z) < 15);
    if (site < 0) continue;
    if (height > 4 && vertices[i + 4]! > .6) roofs.add(site);
    if (height < 0) foundations.add(site);
  }
  assert.ok(hamlet.length >= 5);
  assert.equal(roofs.size, hamlet.length);
  assert.equal(foundations.size, hamlet.length);
  assert.ok(highest > 35 && highest < 50);
  assert.ok(lights > 0);
});

test('spruce and cascade meshes are finite with shared vertices and in-bounds indices', () => {
  for (const [mesh, stride] of [[buildSpruce(false), 4], [buildSpruce(true), 4], [buildFalls(), 5]] as const) {
    assert.equal(mesh.vertices.length % stride, 0);
    assert.equal(mesh.indices.length % 3, 0);
    assert.ok(mesh.vertices.every(Number.isFinite));
    assert.ok(mesh.indices.every(i => i < mesh.vertices.length / stride));
    assert.ok(mesh.indices.length > mesh.vertices.length / stride);
  }
});

const values = (calls: GLCall[], name: string) => calls.filter(c =>
  c.name.startsWith('uniform') && (c.args[0] as { name?: string })?.name === name).map(c => c.args.slice(1));

function valleyGL(maxSize: number) {
  const f = fakeGL({ trackTextures: true });
  const gl = new Proxy(f.gl, {
    get(target, key) {
      if (key === 'getParameter') return (name: number) => name === target.MAX_TEXTURE_SIZE ? maxSize : target.getParameter(name);
      return Reflect.get(target, key);
    },
  });
  return { ...f, gl };
}

test('registered alps casts both shadow maps, pans as a single window, freezes and releases its GL objects', () => {
  const { gl, calls, live } = valleyGL(4096);
  const sky = createSkyBase(fakeGL().gl, { profile: 'rail-compact' });
  const ground = defaultGroundRegistry.create('alps', gl);
  try {
    assert.equal(ground.label, '알프스');
    assert.deepEqual(calls.filter(c => c.name === 'texStorage2D').map(c => c.args.slice(3)), [[4096, 4096], [3072, 3072], [4096, 4096]]);
    const width = 826, height = 480;
    const camera = buildCamera({ ...ground.getCameraDefaults(), width, height, yaw: 3 * DEG, pitch: -1.8 * DEG });
    const input = { width, height, elapsed: 4, dt: .03, pointerX: 1, pointerY: 0,
      pointerActive: true, dragging: false, reducedMotion: false };
    const stats = ground.renderFrame!(camera, sky, input);
    const draws = calls.filter(c => c.name.startsWith('draw') && c.name !== 'drawBuffers');
    assert.equal(stats.drawCalls, draws.length);
    const forest = calls.find(c => c.name === 'framebufferTexture2D' && c.args[1] === gl.COLOR_ATTACHMENT0)?.framebuffer;
    assert.ok(forest);
    assert.equal(new Set(draws.filter(c => c.framebuffer && c.framebuffer !== forest).map(c => c.framebuffer)).size, 2);
    const bake = draws.filter(c => c.framebuffer === forest);
    assert.ok(bake.slice(0, 3).every(c => c.args[2] === gl.UNSIGNED_INT && c.args[4] === 1));
    const far = buildSpruce(false).indices.length, near = buildSpruce(true).indices.length;
    const cachedInstances = (indexCount: number) => bake.filter(c => c.args[1] === indexCount)
      .reduce((sum, c) => sum + Number(c.args[4]), 0);
    assert.ok(cachedInstances(far) > 400000);
    assert.ok(cachedInstances(near) > 2000);
    assert.ok(cachedInstances(9) > 200000);
    assert.ok(draws.some(c => c.name === 'drawElementsInstanced' && c.args[2] === gl.UNSIGNED_INT));
    const meshes = draws.filter(c => !c.framebuffer && c.name === 'drawElementsInstanced');
    assert.ok(!meshes.some(c => c.args[1] === far || c.args[2] === gl.UNSIGNED_INT));
    const wall = meshes.find(c => c.args[1] === 30380 * 3);
    assert.ok(wall && wall.args[2] === gl.UNSIGNED_SHORT && wall.args[4] === 1);
    assert.ok(bake.some(c => c.args[1] === wall.args[1] && c.args[2] === gl.UNSIGNED_SHORT));
    assert.ok(calls.some(c => c.framebuffer === forest && c.name === 'framebufferTexture2D' && c.args[1] === gl.COLOR_ATTACHMENT1));
    const liveTrees = meshes.find(c => c.args[1] === near);
    assert.ok(liveTrees && Number(liveTrees.args[4]) > 30);
    const triangles = draws.filter(c => !c.framebuffer).reduce((sum, c) => {
      if (c.name === 'drawElementsInstanced') return sum + Number(c.args[1]) * Number(c.args[4]) / 3;
      return sum + Number(c.args[2]) * Number(c.args[3] ?? 1) / 3;
    }, 0);
    assert.ok(triangles < 240000, String(triangles));
    const sward = meshes.find(c => c.args[1] === 9), blades = meshes.find(c => c.args[1] === 15);
    assert.ok(sward && blades);
    assert.ok(Number(sward.args[4]) > 10000 && Number(blades.args[4]) > 5000);
    assert.equal(stats.grassInstances, cachedInstances(9) + Number(sward.args[4]) + Number(blades.args[4]));
    assert.equal(ground.getGrassCount(), stats.grassInstances);
    const pan = Math.tan(camera.yaw), tilt = Math.tan(camera.pitch);
    const motion = values(calls.filter(c => c.framebuffer !== forest), 'uParallax');
    const rest = calls.filter(c => c.framebuffer === forest);
    assert.deepEqual(values(rest, 'uParallax'), bake.map(() => [0, 0, 0, 0]));
    const [[sx, sy]] = values(calls, 'uForestScale') as [[number, number]];
    const [px, py, , ty] = pastureFrame(width, height, 0).projection;
    assert.ok(sx * (1 + px * pan) < 1 && sy * (1 - py * tilt) < 1);
    assert.deepEqual(values(rest, 'uProjection'), bake.map(() => [px * sx, py * sy, 0, ty * sy]));
    assert.ok(motion.length > 1);
    for (const v of motion) assert.deepEqual(v, [pan * PASTURE_PARALLAX_SHIFT, tilt * PASTURE_PARALLAX_SHIFT, pan, tilt]);
    assert.deepEqual(calls.filter(c => c.name === 'depthRange').at(-1)?.args, [0, 1]);
    calls.length = 0;
    ground.renderFrame!(camera, sky, { ...input, reducedMotion: true });
    for (const v of values(calls, 'uParallax')) assert.deepEqual(v, [0, 0, 0, 0]);
    for (const v of values(calls, 'uTime')) assert.deepEqual(v, [0]);
    assert.equal(calls.filter(c => c.framebuffer && c.name === 'clear').length, 0);
    calls.length = 0;
    ground.renderFrame!(camera, sky, { ...input, width: 351, height: 558 });
    assert.ok(calls.some(c => c.name === 'deleteFramebuffer' && c.args[0] === forest));
    assert.equal(calls.filter(c => c.name === 'deleteTexture').length, 3);
    assert.equal(calls.filter(c => c.framebuffer && c.name === 'clear' && c.args[0] !== gl.DEPTH_BUFFER_BIT).length, 1);
    assert.notDeepEqual(values(calls, 'uForestScale'), [[sx, sy]]);
    assert.equal(gl.getError(), gl.NO_ERROR);
  } finally {
    ground.dispose();
    ground.dispose();
    sky.dispose();
  }
  assert.equal(live.size, 0);
  assert.equal(gl.getError(), gl.NO_ERROR);
});

test('Alps spring follows both seasonal transitions and pins without rebaking the terrain', () => {
  const { gl, calls } = valleyGL(2048);
  const sky = createSkyBase(fakeGL().gl, { profile: 'rail-compact' });
  const ground = defaultGroundRegistry.create('alps', gl);
  const env = sky.getEnvironmentState();
  const view = { getEnvironmentFrame: () => env, getEnvironmentState: () => env, bindSamplers: sky.bindSamplers };
  const width = 351, height = 558;
  const camera = buildCamera({ ...ground.getCameraDefaults(), width, height });
  const input = { width, height, dt: 0, elapsed: 0, pointerX: .5, pointerY: .5,
    pointerActive: false, dragging: false, reducedMotion: true };
  function check(weight: number, seasonPhase?: SeasonPhase) {
    calls.length = 0;
    ground.renderFrame!(camera, view, { ...input, seasonPhase });
    assert.ok(!calls.some(c => c.framebuffer && c.name.startsWith('draw')));
    const weights = values(calls, 'uSpring');
    assert.ok(weights.length >= 6); // landscape, wall, live tussocks, lookout, blades, flowers
    for (const w of weights) assert.deepEqual(w, [weight]);
  }
  try {
    env.season = 'summer';
    ground.render(camera, view);
    check(.25, { from: 'winter', to: 'spring', t: .25 });
    check(1, { from: 'spring', to: 'spring', t: 0 });
    check(.75, { from: 'spring', to: 'summer', t: .25 });
    check(0);
    env.season = 'spring';
    check(1);
    check(0, { from: 'summer', to: 'summer', t: 0 });
  } finally {
    ground.dispose();
    sky.dispose();
  }
});

test('the shadow projection follows cumulative light rotation, independent of wind and camera', () => {
  const { gl, calls } = valleyGL(4096);
  const sky = createSkyBase(fakeGL().gl, { profile: 'rail-compact' });
  const ground = defaultGroundRegistry.create('alps', gl);
  const env = sky.getEnvironmentState();
  const view = { getEnvironmentFrame: () => env, getEnvironmentState: () => env, bindSamplers: sky.bindSamplers };
  let forest: WebGLFramebuffer | null = null;
  function render(angle: number, yaw: number, reducedMotion = false) {
    calls.length = 0;
    env.keyDir = [Math.cos(angle * DEG), Math.sin(angle * DEG), 0];
    const camera = buildCamera({ ...ground.getCameraDefaults(), width: 826, height: 480, yaw: yaw * DEG });
    ground.update?.(angle, .03, env);
    const stats = ground.renderFrame!(camera, view, { width: 826, height: 480, dt: .03, elapsed: angle,
      pointerX: .5, pointerY: .5, pointerActive: false, dragging: false, reducedMotion });
    const draws = calls.filter(c => c.name.startsWith('draw') && c.name !== 'drawBuffers');
    assert.equal(stats.drawCalls, draws.length);
    const receivers = calls.filter(c => !c.framebuffer);
    const directions = values(receivers, 'uShadowDir'), ranges = values(receivers, 'uRangeDir');
    assert.ok(directions.length > 0 && ranges.length > 0);
    for (const dir of directions) assert.deepEqual(dir, directions[0]);
    for (const dir of ranges) assert.deepEqual(dir, ranges[0]);
    const bake = calls.find(c => c.name === 'framebufferTexture2D' && c.args[1] === gl.COLOR_ATTACHMENT0);
    if (!forest) {
      assert.ok(bake?.framebuffer);
      forest = bake.framebuffer;
    } else {
      assert.equal(bake, undefined);
      assert.ok(!draws.some(d => d.framebuffer === forest));
    }
    const casters = draws.filter(d => d.framebuffer && d.framebuffer !== forest);
    const triangles = casters.reduce((sum, d) => sum + (d.name === 'drawElementsInstanced'
      ? Number(d.args[1]) * Number(d.args[4]) : Number(d.args[2]) * Number(d.args[3])) / 3, 0);
    return { cascades: new Set(casters.map(d => d.framebuffer)).size, triangles,
      weight: Number(values(receivers, 'uPreviousWeight')[0]![0]),
      caster: values(calls.filter(c => !!c.framebuffer), 'uShadowDir')[0],
      published: calls.some(c => c.name === 'blitFramebuffer'),
      shadow: directions[0], range: ranges[0], light: values(receivers, 'uKeyDir')[0] };
  }
  try {
    const first = render(45, 0);
    assert.equal(first.cascades, 2);
    assert.deepEqual(first.shadow, first.light);
    for (const [angle, pan] of [[45, 3], [45.009, -3], [45.018, 0]] as const) {
      const hit = render(angle, pan);
      assert.equal(hit.cascades, 0);
      assert.deepEqual(hit.shadow, first.shadow);
      if (angle > 45) assert.notDeepEqual(hit.light, hit.shadow);
    }
    // The two projections publish independently. While a cascade is under
    // construction its receivers must still use the old map and direction.
    const next = render(45.027, 0);
    assert.equal(next.cascades, 1);
    assert.deepEqual(next.caster, next.light);
    assert.deepEqual(next.shadow, first.shadow);
    assert.deepEqual(next.range, first.range);
    let work = next.triangles, lastWeight = 0, fading = false, complete = false;
    for (let i = 0; i < 22; i++) {
      const part = render(45.03, i % 2 ? -3 : 3);
      if (part.cascades) {
        assert.equal(part.cascades, 1);
        assert.deepEqual(part.caster, next.light);
        assert.notDeepEqual(part.caster, part.light);
        work += part.triangles;
      } else {
        assert.ok(lastWeight > 0 && part.weight > 0 && part.weight < lastWeight);
        fading = true;
      }
      if (work === first.triangles / 2) assert.ok(part.weight > 0 && part.weight < 1);
      else assert.equal(part.weight, 0);
      lastWeight = part.weight;
      assert.deepEqual(part.shadow, work >= first.triangles / 2 ? next.light : first.shadow);
      assert.deepEqual(part.range, part.published ? next.light : first.range);
      if (part.published) { complete = true; break; }
    }
    assert.ok(complete && fading);
    assert.equal(work, first.triangles);
    assert.equal(render(45.03, 3).cascades, 0);
    assert.equal(render(45.06, 0).cascades, 1);
    const jump = render(140, 0);
    assert.equal(jump.cascades, 2);
    assert.deepEqual(jump.range, jump.light);
    assert.equal(render(140.03, 0).cascades, 1);
    const frozen = render(140.035, 0, true);
    assert.equal(frozen.cascades, 2);
    assert.deepEqual(frozen.shadow, frozen.light);
    assert.deepEqual(frozen.range, frozen.light);
    assert.equal(render(140.035, 0, true).cascades, 0);
  } finally {
    ground.dispose();
    sky.dispose();
  }
});

test('context loss stops drawing and rebuilds both shadow maps within the replacement context limits', () => {
  const original = valleyGL(4096), replacement = valleyGL(2048);
  const sky = createSkyBase(fakeGL().gl, { profile: 'rail-compact' });
  const ground = defaultGroundRegistry.create('alps', original.gl);
  const camera = buildCamera({ ...ground.getCameraDefaults(), width: 351, height: 558 });
  try {
    ground.render(camera, sky);
    original.calls.length = 0;
    ground.onContextLost!();
    assert.equal(ground.render(camera, sky).drawCalls, 0);
    assert.equal(original.calls.length, 0);
    ground.onContextRestored!(replacement.gl);
    assert.deepEqual(replacement.calls.filter(c => c.name === 'texStorage2D').map(c => c.args.slice(3)),
      [[2048, 2048], [2048, 2048], [2048, 2048]]);
    assert.ok(ground.render(camera, sky).drawCalls > 0);
    const clears = replacement.calls.filter(c => c.name === 'clear' && c.framebuffer);
    assert.equal(new Set(clears.map(c => c.framebuffer)).size, 3);
    assert.equal(values(replacement.calls, 'uForestDepth').length, 1);
  } finally {
    ground.dispose();
    sky.dispose();
  }
  assert.equal(replacement.live.size, 0);
  assert.equal(replacement.gl.getError(), replacement.gl.NO_ERROR);
});
