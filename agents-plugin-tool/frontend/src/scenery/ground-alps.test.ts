import { test } from 'node:test';
import assert from 'node:assert/strict';
import { buildSpruce, buildVillage, buildFalls } from './ground-alps-details.ts';
import { axis, falls, floorY, hamlet, mountain, spurY, wallPoint } from './ground-alps-terrain.ts';
import { defaultGroundRegistry } from './ground-registry.ts';
import { fakeGL } from './testing/sky-fixture.ts';
import { createSkyBase } from './sky-base.ts';
import { buildCamera, DEG } from './math-utils.ts';
import { PASTURE_PARALLAX_SHIFT, pastureFrame } from './ground-pasture.ts';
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
    assert.deepEqual(calls.filter(c => c.name === 'texStorage2D').map(c => c.args.slice(3)), [[4096, 4096], [3072, 3072]]);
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
    assert.equal(bake.length, 4);
    assert.ok(bake.slice(0, -1).every(c => c.args[2] === gl.UNSIGNED_INT && c.args[4] === 1));
    const far = buildSpruce(false).indices.length, near = buildSpruce(true).indices.length;
    assert.equal(bake.at(-1)!.args[1], far);
    assert.ok(Number(bake.at(-1)!.args[4]) > 10000);
    assert.ok(draws.some(c => c.name === 'drawElementsInstanced' && c.args[2] === gl.UNSIGNED_INT));
    const meshes = draws.filter(c => !c.framebuffer && c.name === 'drawElementsInstanced');
    assert.ok(!meshes.some(c => c.args[1] === far));
    assert.ok(meshes.some(c => c.args[1] === near));
    const sward = meshes.find(c => c.args[1] === 9), blades = meshes.find(c => c.args[1] === 15);
    assert.ok(sward && blades);
    assert.ok(Number(sward.args[4]) > 10000 && Number(blades.args[4]) > 5000);
    assert.equal(stats.grassInstances, Number(sward.args[4]) + Number(blades.args[4]));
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
    assert.equal(calls.filter(c => c.name === 'deleteTexture').length, 2);
    assert.equal(calls.filter(c => c.framebuffer && c.name === 'clear').length, 1);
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

test('the shadow projection follows cumulative light rotation, independent of wind and camera', () => {
  const { gl, calls } = valleyGL(4096);
  const sky = createSkyBase(fakeGL().gl, { profile: 'rail-compact' });
  const ground = defaultGroundRegistry.create('alps', gl);
  const env = sky.getEnvironmentState();
  const view = { getEnvironmentFrame: () => env, getEnvironmentState: () => env, bindSamplers: sky.bindSamplers };
  let forest: WebGLFramebuffer | null = null;
  function render(angle: number, yaw: number) {
    calls.length = 0;
    env.keyDir = [Math.cos(angle * DEG), Math.sin(angle * DEG), 0];
    const camera = buildCamera({ ...ground.getCameraDefaults(), width: 826, height: 480, yaw: yaw * DEG });
    ground.update?.(angle, .03, env);
    const stats = ground.render(camera, view);
    const draws = calls.filter(c => c.name.startsWith('draw') && c.name !== 'drawBuffers');
    assert.equal(stats.drawCalls, draws.length);
    const directions = values(calls, 'uShadowDir');
    assert.ok(directions.length > 0);
    for (const dir of directions) assert.deepEqual(dir, directions[0]);
    const bake = calls.find(c => c.name === 'framebufferTexture2D' && c.args[1] === gl.COLOR_ATTACHMENT0);
    if (!forest) {
      assert.ok(bake?.framebuffer);
      forest = bake.framebuffer;
    } else {
      assert.equal(bake, undefined);
      assert.ok(!draws.some(d => d.framebuffer === forest));
    }
    return { cascades: new Set(draws.filter(d => d.framebuffer && d.framebuffer !== forest).map(d => d.framebuffer)).size,
      shadow: directions[0], light: values(calls, 'uKeyDir')[0] };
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
    const next = render(45.027, 0);
    assert.equal(next.cascades, 2);
    assert.deepEqual(next.shadow, next.light);
    assert.notDeepEqual(next.shadow, first.shadow);
    assert.equal(render(45.027, 3).cascades, 0);
    assert.equal(render(140, 0).cascades, 2);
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
      [[2048, 2048], [2048, 2048]]);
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
