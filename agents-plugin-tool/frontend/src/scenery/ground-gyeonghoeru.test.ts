import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  buildGyeonghoeruMesh, createGyeonghoeruGround, cullGyeonghoeruView, gyeonghoeruCamera, gyeonghoeruViewHalfAngle, stageToScene,
  GYEONGHOERU_GROUND_ID, GYEONGHOERU_PRECIP_COUNT, GYEONGHOERU_REFLECTION_SCALE, GYEONGHOERU_VIEWS, GYEONGHOERU_DEFAULT_VIEW,
} from './ground-gyeonghoeru.ts';
import { SITE } from './ground-gyeonghoeru-pavilion.ts';
import { MAT, MeshBuilder, VERTEX_FLOATS } from './ground-gyeonghoeru-mesh.ts';
import { WOODS_CENTRE, WOODS_RINGS, paintedWoods } from './ground-gyeonghoeru-woods.ts';
import { createDefaultGroundRegistry } from './ground-registry.ts';
import { createSkyBase } from './sky-base.ts';
import { buildCamera } from './math-utils.ts';
import { fakeGL } from './testing/sky-fixture.ts';
import type { GroundFrameInput, SkyBaseGroundView, SkyEnvironmentFrame } from './types.ts';
import type { GLCall } from './testing/sky-fixture.ts';

function frameInput(overrides: Partial<GroundFrameInput> = {}): GroundFrameInput {
  return { dt: 1 / 30, elapsed: 5, width: 826, height: 480, pointerX: 0.5, pointerY: 0.5,
    pointerActive: false, dragging: false, reducedMotion: false, ...overrides };
}

/** Real environment from a sky core on its own fake context, so its GL objects never mix with the ground's. */
function skyView(precip = false) {
  const sky = createSkyBase(fakeGL().gl, { profile: 'rail-compact' });
  const base = sky.getEnvironmentFrame();
  const env: SkyEnvironmentFrame = precip ? { ...base, precipEnabled: true, precipType: 1, precipIntensity: 0.8 } : base;
  const bound: WebGLProgram[] = [];
  const view: SkyBaseGroundView = {
    getEnvironmentState: () => ({ ...env }),
    getEnvironmentFrame: () => env,
    bindSamplers: (_gl, program) => { bound.push(program); },
  };
  return { view, bound, dispose: () => sky.dispose() };
}

const camera = (yaw = 0, pitch = 0) => buildCamera({ eye: [0, 0, 0], yaw, pitch, width: 826, height: 480 });
const uniformValues = (calls: GLCall[], name: string) =>
  calls.filter(c => c.name === 'uniform1f' && (c.args[0] as { name?: string } | null)?.name === name).map(c => c.args[1]);
const project = (m: Float32Array, p: [number, number, number]) => {
  const x = m[0]! * p[0] + m[4]! * p[1] + m[8]! * p[2] + m[12]!;
  const y = m[1]! * p[0] + m[5]! * p[1] + m[9]! * p[2] + m[13]!;
  const w = m[3]! * p[0] + m[7]! * p[1] + m[11]! * p[2] + m[15]!;
  return [x / w, y / w, w] as const;
};

test('gyeonghoeru is registered in the default ground registry', () => {
  const registry = createDefaultGroundRegistry();
  assert.equal(registry.has(GYEONGHOERU_GROUND_ID), true);
  const { gl } = fakeGL();
  const ground = registry.create(GYEONGHOERU_GROUND_ID, gl);
  try {
    assert.equal(ground.id, 'gyeonghoeru');
    assert.equal(ground.label, '경회루');
  } finally { ground.dispose(); }
});

test('the scene mesh stays inside the triangle budget and splits solids from foliage', () => {
  const mesh = buildGyeonghoeruMesh();
  assert.ok(mesh.triangles < 240_000, `triangles ${mesh.triangles}`);
  assert.equal(mesh.solidCount + mesh.leafCount, mesh.idx.length);
  assert.ok(mesh.solidCount > 0 && mesh.leafCount > 0);
  assert.equal(mesh.verts.length % 14, 0);
  const vertices = mesh.verts.length / 14;
  assert.ok(mesh.idx.every(i => i < vertices));
  assert.deepEqual(buildGyeonghoeruMesh().idx.slice(0, 64), mesh.idx.slice(0, 64), 'deterministic for a seed');
});

test('the tall-panel branch rides with the eye and stays above the wide frame, even at full pointer pitch', () => {
  const view = GYEONGHOERU_VIEWS['2']!;
  assert.equal(view.branch, undefined, 'view 2 has no wide framing branch, so every riding vertex is the tall one');
  const mesh = buildGyeonghoeruMesh(20261224, Object.values(GYEONGHOERU_VIEWS), [view]);
  const wide = gyeonghoeruCamera(view, 826, 480), tall = gyeonghoeruCamera(view, 351, 558);
  const pitchMargin = Math.tan(1.8 * Math.PI / 180);
  const rel = (cam: typeof wide, o: number) => {
    const q = [mesh.verts[o]! - cam.eye[0], mesh.verts[o + 1]! - cam.eye[1], mesh.verts[o + 2]! - cam.eye[2]];
    const along = (a: readonly number[]) => q[0]! * a[0]! + q[1]! * a[1]! + q[2]! * a[2]!;
    return { x: along(cam.right), y: along(cam.up), z: along(cam.fwd) };
  };
  let riding = 0, seenTall = 0;
  for (let o = 0; o < mesh.verts.length; o += VERTEX_FLOATS) {
    if (mesh.verts[o + 13]! >= -0.5) continue;
    riding++;
    const w = rel(wide, o);
    assert.ok(w.z > 0 && w.y / w.z > wide.tanY + pitchMargin, `riding vertex inside the wide frame: ${w.y / w.z}`);
    const t = rel(tall, o);
    if (t.z > 0 && Math.abs(t.x / t.z) < tall.tanX && Math.abs(t.y / t.z) < tall.tanY) seenTall++;
  }
  assert.ok(riding > 100, `riding vertices ${riding}`);
  assert.ok(seenTall > riding * 0.2, `tall panel sees the branch: ${seenTall}/${riding}`);
});

test('every draft view sees the pavilion inside its frame in wide and tall panels', () => {
  for (const [key, view] of Object.entries(GYEONGHOERU_VIEWS)) {
    for (const [w, h] of [[826, 480], [351, 558]] as const) {
      const cam = gyeonghoeruCamera(view, w, h);
      const [x, y, depth] = project(cam.viewProj, [0, SITE.eave, 0]);
      assert.ok(depth > 0, `view ${key} ${w}x${h} looks away from the pavilion`);
      assert.ok(Math.abs(x) < 1 && Math.abs(y) < 1, `view ${key} ${w}x${h} pavilion at ${x},${y}`);
    }
  }
});

test('pointer steering turns the view and moves the eye for parallax', () => {
  const view = GYEONGHOERU_VIEWS['1']!;
  const rest = gyeonghoeruCamera(view, 826, 480);
  const steered = gyeonghoeruCamera(view, 826, 480, 3 * Math.PI / 180, 1.8 * Math.PI / 180);
  assert.notDeepEqual(steered.eye, rest.eye);
  assert.ok(Math.hypot(steered.eye[0] - rest.eye[0], steered.eye[2] - rest.eye[2]) > 0.5, 'the eye moves sideways');
  assert.ok(steered.fwd[1] > rest.fwd[1], 'pitch looks up');
  // a near point slides further across the screen than the far hills
  const near: [number, number, number] = [rest.eye[0] + rest.fwd[0] * 8, rest.eye[1], rest.eye[2] + rest.fwd[2] * 8];
  const farP: [number, number, number] = [rest.eye[0] + rest.fwd[0] * 900, rest.eye[1], rest.eye[2] + rest.fwd[2] * 900];
  const dn = project(steered.viewProj, near)[0] - project(rest.viewProj, near)[0];
  const df = project(steered.viewProj, farP)[0] - project(rest.viewProj, farP)[0];
  assert.ok(Math.abs(dn - df) > 0.02, `parallax ${dn} vs ${df}`);
});

test('tall panels keep most of the wide horizontal field', () => {
  const view = GYEONGHOERU_VIEWS['1']!;
  const wide = gyeonghoeruCamera(view, 826, 480), tall = gyeonghoeruCamera(view, 351, 558);
  assert.ok(tall.tanX >= 0.52 * wide.tanX - 1e-9);
  assert.ok(tall.tanY > wide.tanY);
});

test('per-view culling keeps every triangle a panel can show, mirrored or not, at any pointer turn', () => {
  const DEG = Math.PI / 180;
  const full = buildGyeonghoeruMesh();
  const tris = full.idx.length / 3;
  for (const [id, view] of Object.entries(GYEONGHOERU_VIEWS)) {
    const mesh = buildGyeonghoeruMesh(undefined, Object.values(GYEONGHOERU_VIEWS), [view]);
    const v = mesh.verts, n = v.length / VERTEX_FLOATS;
    for (const [w, h] of [[351, 558], [826, 480], [1600, 400]] as const) {
      const c = cullGyeonghoeruView(mesh, view, gyeonghoeruViewHalfAngle(view, w, h));
      assert.equal(c.solidCount + c.leafCount, c.idx.length);
      // the culled list keeps source order, so a merge walk marks which source triangles survive
      const kept = new Uint8Array(mesh.idx.length / 3);
      for (let t = 0, o = 0; t < mesh.idx.length && o < c.idx.length; t += 3) {
        if (c.idx[o] === mesh.idx[t] && c.idx[o + 1] === mesh.idx[t + 1] && c.idx[o + 2] === mesh.idx[t + 2]) { kept[t / 3] = 1; o += 3; }
      }
      const seen = new Uint8Array(n);
      for (const [yaw, pitch] of [[0, 0], [-3, -1.8], [-3, 1.8], [3, -1.8], [3, 1.8]] as const) {
        const cam = gyeonghoeruCamera(view, w, h, yaw * DEG, pitch * DEG);
        const m = cam.viewProj;
        const shift = [0, 1, 2].map(k => (cam.eye[k]! - view.pos[k]!) * 0.92);
        for (let k = 0; k < n; k++) {
          const o = k * VERTEX_FLOATS, ride = v[o + 13]! < -0.5;
          const x = v[o]! + (ride ? shift[0]! : 0), y0 = v[o + 1]! + (ride ? shift[1]! : 0), z = v[o + 2]! + (ride ? shift[2]! : 0);
          for (const y of [y0, -y0]) {
            const cw = m[3]! * x + m[7]! * y + m[11]! * z + m[15]!;
            const cx = m[0]! * x + m[4]! * y + m[8]! * z + m[12]!, cy = m[1]! * x + m[5]! * y + m[9]! * z + m[13]!;
            if (cw > 0 && Math.abs(cx) <= cw && Math.abs(cy) <= cw) seen[k] = 1;
          }
        }
      }
      let lost = 0;
      for (let t = 0; t < mesh.idx.length; t += 3) {
        if (!kept[t / 3] && (seen[mesh.idx[t]!] || seen[mesh.idx[t + 1]!] || seen[mesh.idx[t + 2]!])) lost++;
      }
      assert.equal(lost, 0, `view ${id} at ${w}x${h} culled ${lost} visible triangles`);
    }
  }
  // the corner view from the pond's south-east drops a large share of the scene
  const corner = GYEONGHOERU_VIEWS['2']!;
  const c2 = cullGyeonghoeruView(full, corner, gyeonghoeruViewHalfAngle(corner, 351, 558));
  assert.ok(c2.idx.length / 3 < tris * 0.8, `view 2 kept ${c2.idx.length / 3} of ${tris}`);
});

test('stageToScene inverts the shader toWorld turn', () => {
  const d = [0.3, 0.5, -0.8];
  const s = stageToScene(d, 82);
  const c = Math.cos(82 * Math.PI / 180), sn = Math.sin(82 * Math.PI / 180);
  const back = [s[0] * c + s[2] * sn, s[1], s[2] * c - s[0] * sn];
  back.forEach((v, i) => assert.ok(Math.abs(v - d[i]!) < 1e-9));
});

test('renderFrame draws the mirrored reflection first, then the screen, each program binding the baked sky once', () => {
  const { gl, calls } = fakeGL();
  const sky = skyView();
  const ground = createGyeonghoeruGround(gl);
  try {
    const stats = ground.renderFrame!(camera(), sky.view, frameInput());
    assert.equal(stats.drawCalls, 7);
    const draws = calls.filter(c => /^draw/.test(c.name));
    assert.equal(draws.length, 7);
    assert.ok(draws.slice(0, 3).every(d => d.framebuffer !== null), 'reflection draws go to the offscreen target');
    assert.ok(draws.slice(3).every(d => d.framebuffer === null), 'screen draws go to the canvas');
    // solid, leaf and far sky bind in the reflection and reuse it on screen; the water binds its own
    assert.equal(sky.bound.length, 4, 'every program samples the gallery sky');
    assert.equal(new Set(sky.bound).size, 4);
    const mirror = uniformValues(calls, 'uMirror');
    assert.deepEqual(mirror, [1, 1, 1, 0, 0, 0, 0]);
    const viewport = calls.filter(c => c.name === 'viewport').at(-1)!;
    assert.deepEqual(viewport.args, [0, 0, 826, 480]);
  } finally { ground.dispose(); sky.dispose(); }
});

test('spring foliage follows the season phase once for both passes, with a fallback for direct renders', () => {
  const { gl, calls } = fakeGL();
  const sky = skyView();
  const ground = createGyeonghoeruGround(gl);
  try {
    const env = { ...sky.view.getEnvironmentFrame(), season: 'spring' as const };
    const view = { ...sky.view, getEnvironmentFrame: () => env };
    const draw = (seasonPhase?: GroundFrameInput['seasonPhase']) =>
      ground.renderFrame!(camera(), view, frameInput({ seasonPhase }));
    draw();
    draw({ from: 'winter', to: 'spring', t: 0.75 });
    draw({ from: 'spring', to: 'spring', t: 0 });
    draw({ from: 'spring', to: 'summer', t: 0.75 });
    draw({ from: 'summer', to: 'summer', t: 0 });
    draw({ from: 'autumn', to: 'winter', t: 0.5 });
    assert.deepEqual(uniformValues(calls, 'uSpring'), [1, 0.75, 1, 0.25, 0, 0]);
  } finally { ground.dispose(); sky.dispose(); }
});

test('the reflection target follows the quality tier', () => {
  const { gl, calls } = fakeGL();
  const sky = skyView();
  const ground = createGyeonghoeruGround(gl);
  try {
    ground.setQuality('lite');
    ground.renderFrame!(camera(), sky.view, frameInput());
    const storage = calls.filter(c => c.name === 'renderbufferStorage').at(-1)!;
    assert.deepEqual(storage.args.slice(2), [Math.round(826 * GYEONGHOERU_REFLECTION_SCALE.lite), Math.round(480 * GYEONGHOERU_REFLECTION_SCALE.lite)]);
    ground.setQuality('high');
    ground.renderFrame!(camera(), sky.view, frameInput());
    const next = calls.filter(c => c.name === 'renderbufferStorage').at(-1)!;
    assert.deepEqual(next.args.slice(2), [Math.round(826 * GYEONGHOERU_REFLECTION_SCALE.high), Math.round(480 * GYEONGHOERU_REFLECTION_SCALE.high)]);
  } finally { ground.dispose(); sky.dispose(); }
});

test('precipitation adds one instanced draw only while it is active', () => {
  const { gl, calls } = fakeGL();
  const sky = skyView(true);
  const ground = createGyeonghoeruGround(gl);
  try {
    assert.equal(ground.renderFrame!(camera(), sky.view, frameInput()).drawCalls, 8);
    const instanced = calls.filter(c => c.name === 'drawArraysInstanced');
    assert.equal(instanced.length, 1);
    assert.equal(instanced[0]!.args[3], GYEONGHOERU_PRECIP_COUNT);
  } finally { ground.dispose(); sky.dispose(); }
});

test('reduced motion holds time at zero and ignores pointer steering', () => {
  const { gl, calls } = fakeGL();
  const sky = skyView();
  const ground = createGyeonghoeruGround(gl);
  try {
    ground.renderFrame!(camera(0.05, 0.03), sky.view, frameInput({ elapsed: 7.5, reducedMotion: true }));
    const frozen = uniformValues(calls, 'uTime');
    assert.ok(frozen.length > 0 && frozen.every(v => v === 0));
    const eyes = calls.filter(c => c.name === 'uniform3f' && (c.args[0] as { name?: string } | null)?.name === 'uEye');
    const rest = gyeonghoeruCamera(GYEONGHOERU_VIEWS[GYEONGHOERU_DEFAULT_VIEW]!, 826, 480).eye;
    assert.deepEqual(eyes.at(-1)!.args.slice(1), rest);
    calls.length = 0;
    ground.renderFrame!(camera(), sky.view, frameInput({ elapsed: 7.5 }));
    assert.ok(uniformValues(calls, 'uTime').every(v => v === 7.5));
  } finally { ground.dispose(); sky.dispose(); }
});

test('context loss drops handles without GL calls and restore rebuilds', () => {
  const { gl, calls } = fakeGL();
  const sky = skyView();
  const ground = createGyeonghoeruGround(gl);
  try {
    ground.onContextLost!();
    calls.length = 0;
    assert.equal(ground.renderFrame!(camera(), sky.view, frameInput()).drawCalls, 0);
    assert.equal(calls.filter(c => /^draw|^delete/.test(c.name)).length, 0);
    ground.onContextRestored!(gl);
    assert.equal(ground.renderFrame!(camera(), sky.view, frameInput()).drawCalls, 7);
  } finally { ground.dispose(); sky.dispose(); }
});

test('dispose deletes every GL object once and later frames draw nothing', () => {
  const { gl, calls } = fakeGL();
  const sky = skyView();
  const ground = createGyeonghoeruGround(gl);
  ground.renderFrame!(camera(), sky.view, frameInput());
  const created = (kind: string) => calls.filter(c => c.name === 'create' + kind).length;
  const deleted = (kind: string) => calls.filter(c => c.name === 'delete' + kind).length;
  ground.dispose();
  ground.dispose();
  for (const kind of ['Program', 'Buffer', 'VertexArray', 'Texture', 'Renderbuffer', 'Framebuffer']) {
    assert.equal(deleted(kind), created(kind), kind);
  }
  assert.equal(ground.renderFrame!(camera(), sky.view, frameInput()).drawCalls, 0);
  sky.dispose();
});

test('painted woodland bands stand beyond the walls, face the pond and run a continuous arc', () => {
  const m = new MeshBuilder();
  paintedWoods(m);
  const F = VERTEX_FLOATS, v = m.v, n = m.vertexCount;
  assert.equal(m.triangleCount, WOODS_RINGS.length * 240 * 2);
  const [cx, cz] = WOODS_CENTRE;
  let lastArc = -1, lastRing = -1;
  for (let i = 0; i < n; i++) {
    const o = i * F, x = v[o]!, z = v[o + 2]!, nx = v[o + 3]!, nz = v[o + 5]!;
    assert.equal(v[o + 9], MAT.leaf);
    assert.equal(v[o + 8], 3, 'crown kind 3 marks a painted band');
    assert.equal(v[o + 13], 0, 'bands never sway');
    // outside every wall line, and facing inward toward the pond
    assert.ok(z > SITE.walls.north || x < SITE.walls.west || x > SITE.walls.east || z < SITE.pond.z0, `vertex ${i} inside the walls`);
    assert.ok(nx * (cx - x) + nz * (cz - z) > 0, `vertex ${i} faces away from the pond`);
    const ring = v[o + 12]!, arc = v[o + 10]!;
    if (ring !== lastRing) { lastRing = ring; lastArc = -1; }
    assert.ok(arc >= lastArc, 'arc length never runs backward along a band');
    lastArc = arc;
  }
});
