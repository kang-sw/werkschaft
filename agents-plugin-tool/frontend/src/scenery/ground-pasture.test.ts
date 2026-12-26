import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { generateMeadowInstances } from '../companion-stage/geometry.ts';
import * as meadow from '../companion-stage/shader-meadow.ts';
import { focalLength } from '../companion-stage/window-geometry.ts';
import * as pasture from './ground-pasture-shaders.ts';
import { createPastureGround, createPastureGroundAsync, pastureFrame, PASTURE_ELEVATION, PASTURE_GROUND_ID, PASTURE_PARALLAX_SHIFT } from './ground-pasture.ts';
import { createDefaultGroundRegistry, DEFAULT_GROUND_ID } from './ground-registry.ts';
import { createSkyBase } from './sky-base.ts';
import { trackInitResources } from './init-tasks.ts';
import { buildCamera, DEG } from './math-utils.ts';
import { controlledTasks, fakeGL } from './testing/sky-fixture.ts';
import type { GroundFrameInput, SkyBaseGroundView, SkyEnvironmentFrame } from './types.ts';
import type { GLCall } from './testing/sky-fixture.ts';

function frameInput(overrides: Partial<GroundFrameInput> = {}): GroundFrameInput {
  return { dt: 1 / 30, elapsed: 5, width: 702, height: 1116, pointerX: 0.5, pointerY: 0.5,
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

const camera = () => buildCamera({ eye: [0, 1, 0], width: 702, height: 1116 });
const uniformValues = (calls: GLCall[], name: string) =>
  calls.filter(c => c.name === 'uniform1f' && (c.args[0] as { name?: string } | null)?.name === name).map(c => c.args[1]);

test('pasture is registered as the default ground', () => {
  const registry = createDefaultGroundRegistry();
  assert.equal(DEFAULT_GROUND_ID, PASTURE_GROUND_ID);
  assert.equal(registry.has(PASTURE_GROUND_ID), true);
  const { gl } = fakeGL();
  const ground = registry.create(PASTURE_GROUND_ID, gl);
  try { assert.equal(ground.id, 'pasture'); } finally { ground.dispose(); }
});

test('renderFrame draws the stage meadow and samples the baked sky in its base pass', () => {
  const { gl, calls } = fakeGL();
  const sky = skyView();
  const ground = createPastureGround(gl);
  try {
    const stats = ground.renderFrame!(camera(), sky.view, frameInput());
    assert.equal(stats.drawCalls, 6);
    assert.ok(stats.grassInstances > 0);
    assert.equal(ground.getGrassCount(), stats.grassInstances);
    assert.equal(sky.bound.length, 1, 'only the base pass binds the baked sky');
    const draws = calls.filter(c => /^draw/.test(c.name));
    assert.equal(draws.length, 6);
    assert.equal(draws[0]!.program, sky.bound[0], 'the sky-sampling base pass is drawn first');
    const viewport = calls.filter(c => c.name === 'viewport').at(-1)!;
    assert.deepEqual(viewport.args, [0, 0, 702, 1116]);
  } finally { ground.dispose(); sky.dispose(); }
});

test('the gallery spring variants still match the stage shader insertion points', () => {
  for (const shader of Object.values(pasture)) {
    assert.equal(shader.split('uniform float uSpring;').length, 2);
  }
  for (const shader of [pasture.BASE_VERT, pasture.GRASS_VERT, pasture.CYPRESS_VERT]) {
    assert.match(shader, /pCrest = mix\(pCrest, .*newLeaf\)/);
  }
  assert.match(pasture.BASE_FRAG, /uSpring \* spray .*1.0 - lane/);
  assert.match(pasture.CYPRESS_VERT, /uSpring \* blossom/);
  assert.match(pasture.FLOWER_VERT, /p \*= 1.0 \+ uSpring/);
  assert.match(pasture.FLOWER_VERT, /petal = mix\(petal, .*uSpring\)/);
});

test('pasture spring peaks at the pin, fades out on both sides and leaves the other seasons alone', () => {
  const { gl, calls } = fakeGL();
  const sky = skyView();
  const ground = createPastureGround(gl);
  try {
    const env: SkyEnvironmentFrame = { ...sky.view.getEnvironmentFrame(), season: 'spring' };
    const view = { ...sky.view, getEnvironmentFrame: () => env };
    function spring(seasonPhase?: GroundFrameInput['seasonPhase']) {
      calls.length = 0;
      ground.renderFrame!(camera(), view, frameInput({ seasonPhase }));
      const weights = uniformValues(calls, 'uSpring');
      assert.equal(weights.length, 4, 'terrain, grass, shrubs and flower cups');
      assert.ok(weights.every(w => w === weights[0]));
      return Number(weights[0]);
    }
    assert.equal(spring(), 1);
    assert.equal(spring({ from: 'spring', to: 'spring', t: 0 }), 1);
    const opening = spring({ from: 'winter', to: 'spring', t: 0.75 });
    assert.ok(opening > 0 && opening < 1);
    assert.equal(spring({ from: 'spring', to: 'summer', t: 0.25 }), opening);
    assert.equal(spring({ from: 'spring', to: 'summer', t: 0.5 }), 0);
    for (const s of ['summer', 'autumn', 'winter'] as const) assert.equal(spring({ from: s, to: s, t: 0 }), 0);
  } finally { ground.dispose(); sky.dispose(); }
});

test('precipitation is drawn in the stage window projection only while it is active', () => {
  const { gl, calls } = fakeGL();
  const sky = skyView(true);
  const ground = createPastureGround(gl);
  try {
    assert.equal(ground.renderFrame!(camera(), sky.view, frameInput()).drawCalls, 7);
    assert.equal(calls.filter(c => c.name === 'drawArraysInstanced').length, 3);
  } finally { ground.dispose(); sky.dispose(); }
});

test('reduced motion holds time at zero; normal motion follows elapsed', () => {
  const { gl, calls } = fakeGL();
  const sky = skyView();
  const ground = createPastureGround(gl);
  try {
    ground.renderFrame!(camera(), sky.view, frameInput({ elapsed: 7.5, reducedMotion: true }));
    const frozen = uniformValues(calls, 'uTime');
    assert.ok(frozen.length > 0);
    assert.ok(frozen.every(v => v === 0));
    calls.length = 0;
    ground.renderFrame!(camera(), sky.view, frameInput({ elapsed: 7.5 }));
    const moving = uniformValues(calls, 'uTime');
    assert.ok(moving.length > 0 && moving.every(v => v === 7.5));
  } finally { ground.dispose(); sky.dispose(); }
});

test('dispose deletes every GL object it created, once', () => {
  const { gl, calls, live } = fakeGL({ trackTextures: true });
  const sky = skyView(true);
  const ground = createPastureGround(gl);
  ground.renderFrame!(camera(), sky.view, frameInput());
  assert.ok(live.size > 0);
  ground.dispose();
  assert.equal(live.size, 0);
  const deletes = calls.filter(c => c.name.startsWith('delete')).length;
  ground.dispose();
  assert.equal(calls.filter(c => c.name.startsWith('delete')).length, deletes);
  assert.equal(ground.renderFrame!(camera(), sky.view, frameInput()).drawCalls, 0);
  sky.dispose();
});

test('context loss idles without GL deletes and restore rebuilds on the new context', () => {
  const first = fakeGL(), second = fakeGL();
  const sky = skyView();
  const ground = createPastureGround(first.gl);
  try {
    ground.onContextLost!();
    first.calls.length = 0;
    assert.equal(ground.renderFrame!(camera(), sky.view, frameInput()).drawCalls, 0);
    assert.equal(first.calls.filter(c => c.name.startsWith('delete') || /^draw/.test(c.name)).length, 0);
    ground.onContextRestored!(second.gl);
    assert.equal(ground.renderFrame!(camera(), sky.view, frameInput()).drawCalls, 6);
    assert.ok(second.calls.some(c => c.name === 'createProgram'));
  } finally { ground.dispose(); sky.dispose(); }
});

test('the ground never touches DOM globals (worker mode)', () => {
  const names = ['window', 'document', 'requestAnimationFrame'] as const;
  const saved = names.map(name => Object.getOwnPropertyDescriptor(globalThis, name));
  const touched: string[] = [];
  for (const name of names) {
    Object.defineProperty(globalThis, name, { configurable: true, get() { touched.push(name); return undefined; } });
  }
  const { gl } = fakeGL();
  const sky = skyView();
  try {
    const ground = createPastureGround(gl);
    ground.resize?.(351, 558);
    ground.renderFrame!(camera(), sky.view, frameInput({ width: 351, height: 558 }));
    ground.dispose();
  } finally {
    names.forEach((name, i) => {
      const descriptor = saved[i];
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete (globalThis as Record<string, unknown>)[name];
    });
    sky.dispose();
  }
  assert.deepEqual(touched, []);
});

test('tall panels keep the panorama span and the fixed stage elevation', () => {
  const tall = pastureFrame(351, 558, 0);
  assert.equal(tall.win[1], 351 / 1.25);
  assert.equal(tall.win[3], PASTURE_ELEVATION);
  const wide = pastureFrame(960, 540, 3);
  assert.equal(wide.win[1], 540);
  assert.equal(wide.time, 3);
});

const uniform4 = (calls: GLCall[], name: string) =>
  calls.filter(c => c.name === 'uniform4f' && (c.args[0] as { name?: string } | null)?.name === name).map(c => c.args.slice(1) as number[]);

test('pointer yaw/pitch pan, tilt and slide the eye; rest and reduced motion keep the stage framing', () => {
  const { gl, calls } = fakeGL();
  const sky = skyView();
  const ground = createPastureGround(gl);
  const stage = pastureFrame(702, 1116, 0).projection;
  try {
    ground.renderFrame!(camera(), sky.view, frameInput());
    assert.ok(uniform4(calls, 'uParallax').length >= 5);
    assert.ok(uniform4(calls, 'uParallax').every(v => v.every(n => n === 0)), 'rest is the stage framing');
    assert.ok(uniform4(calls, 'uProjection').every(v => v.every((n, i) => n === stage[i])));
    const yaw = 3 * DEG, pitch = 1.8 * DEG, pan = Math.tan(yaw), tilt = Math.tan(pitch);
    const limit = buildCamera({ eye: [0, 1, 0], width: 702, height: 1116, yaw, pitch });
    calls.length = 0;
    ground.renderFrame!(limit, sky.view, frameInput());
    const shift = [pan * PASTURE_PARALLAX_SHIFT, tilt * PASTURE_PARALLAX_SHIFT, pan, tilt];
    assert.ok(uniform4(calls, 'uParallax').every(v => v.every((n, i) => n === shift[i])));
    const moved = [stage[0], stage[1], stage[2] - pan * stage[0], stage[3] - tilt * stage[1]];
    assert.ok(uniform4(calls, 'uProjection').every(v => v.every((n, i) => n === moved[i])), 'meshes pan with the base pass');
    const motes = calls.filter(c => c.name === 'uniform3f' && (c.args[0] as { name?: string }).name === 'uCamPos');
    assert.ok(motes.length > 0 && motes.every(c => c.args[1] === shift[0]), 'motes see the slid eye');
    calls.length = 0;
    ground.renderFrame!(limit, sky.view, frameInput({ reducedMotion: true }));
    assert.ok(uniform4(calls, 'uParallax').every(v => v.every(n => n === 0)), 'reduced motion holds still');
    assert.ok(uniform4(calls, 'uProjection').every(v => v.every((n, i) => n === stage[i])));
  } finally { ground.dispose(); sky.dispose(); }
});

test('near grass still covers the panel edges at both pointer limits', () => {
  // Blades are scattered over |x| <= 0.82 z + 0.9 from 0.75 m to 14 m (geometry.ts); check the bound holds.
  const grass = generateMeadowInstances();
  for (let i = 0; i < grass.grassN; i++) {
    const z = grass.gPos[i * 4 + 1]!;
    assert.ok(z >= 0.75 && z <= 14 && Math.abs(grass.gPos[i * 4]!) <= 0.82 * z + 0.9);
  }
  for (const [w, h] of [[351, 558], [702, 1116], [960, 540]] as const) {
    const frame = pastureFrame(w, h, 0);
    const half = w / 2 / frame.win[1] / focalLength; // view half-width in tangent units
    for (const sign of [-1, 1]) {
      const pan = Math.tan(sign * 3 * DEG), eye = pan * PASTURE_PARALLAX_SHIFT;
      for (let z = 0.75; z <= 14; z += 0.25) {
        // the world x the panel edges see at depth z, against how far the blades reach there
        const seen = Math.max(Math.abs((-half + pan) * z + eye), Math.abs((half + pan) * z + eye));
        assert.ok(seen <= 0.82 * z + 0.9, `${w}x${h} pan ${sign} z ${z}: ${seen}`);
      }
    }
  }
});

test('only the gallery drives uParallax: every meadow program declares it, the stage never sets it', () => {
  for (const source of [meadow.MEADOW_BASE_VERT, meadow.MEADOW_BASE_FRAG, meadow.MEADOW_GRASS_VERT,
    meadow.MEADOW_FLOWER_VERT, meadow.MEADOW_CYPRESS_VERT, meadow.MEADOW_SHADOW_VERT]) {
    assert.equal(source.split('uniform vec4 uParallax;').length, 2);
  }
  for (const file of ['companion-stage/renderer.ts', 'companion-stage/sky-precip.ts', 'companion-stage-window.ts']) {
    const text = readFileSync(new URL(`../${file}`, import.meta.url), 'utf8');
    assert.equal(text.includes('uParallax'), false, `${file} leaves uParallax at its zero default`);
  }
});

/** A pasture build driven one task at a time, stopping once `stop` has been reported. */
async function stagedBuild(gl: WebGL2RenderingContext, stop?: string) {
  const queue = controlledTasks(), abort = new AbortController(), stages: string[] = [];
  let settled = false;
  const ground = createPastureGroundAsync(gl, { signal: abort.signal, yieldTask: queue.yieldTask,
    onStage: stage => stages.push(stage.name) });
  const done = () => { settled = true; };
  ground.then(done, done);
  await queue.until(() => stop === undefined ? settled : stages.includes(stop));
  return { ground, abort, stages };
}

test('the staged build uploads and draws exactly what the synchronous build does', async () => {
  // One context for both builds, so enum values compare equal.
  const { gl, calls } = fakeGL();
  const skies = [skyView(), skyView()];
  const uploads = (from: GLCall[]) => from.filter(c => c.name === 'bufferData').map(c => c.args[1]);
  const sources = (from: GLCall[]) => from.filter(c => c.name === 'shaderSource').map(c => c.args[1]);
  const submitted = (from: GLCall[]) => from.filter(c => /^(draw|uniform)/.test(c.name)).map(c => [c.name, ...c.args]);
  const built = createPastureGround(gl);
  const syncBuild = calls.splice(0);
  const later = await (await stagedBuild(gl)).ground;
  const stagedCalls = calls.splice(0);
  try {
    assert.ok(uploads(syncBuild).length > 0 && sources(syncBuild).length > 0);
    assert.deepEqual(uploads(stagedCalls), uploads(syncBuild));
    assert.deepEqual(sources(stagedCalls), sources(syncBuild));
    built.renderFrame!(camera(), skies[0]!.view, frameInput());
    const syncFrame = calls.splice(0);
    later.renderFrame!(camera(), skies[1]!.view, frameInput());
    assert.equal(submitted(syncFrame).filter(([name]) => String(name).startsWith('draw')).length, 6);
    assert.deepEqual(submitted(calls), submitted(syncFrame));
  } finally { built.dispose(); later.dispose(); for (const sky of skies) sky.dispose(); }
});

const PASTURE_STAGES = ['pasture instances', 'pasture-terrain compile', 'pasture-terrain uniforms', 'pasture-grass buffers',
  'pasture-trees compile', 'pasture-flowers buffers', 'pasture-motes uniforms', 'pasture-shadows buffers'];

test('aborting a staged build deletes everything it created', async () => {
  for (const stage of PASTURE_STAGES) {
    const { gl, live } = fakeGL({ trackTextures: true });
    const build = await stagedBuild(gl, stage);
    if (stage !== 'pasture instances') assert.ok(live.size > 0, stage);
    build.abort.abort();
    await assert.rejects(build.ground, /cancelled/, stage);
    assert.equal(live.size, 0, stage);
  }
});

test('aborting a staged build on a lost context makes no delete calls', async () => {
  for (const stage of PASTURE_STAGES.slice(1)) {
    const base = fakeGL();
    let lost = false;
    const gl = new Proxy(base.gl, { get(target, key) {
      return key === 'isContextLost' ? () => lost : Reflect.get(target, key);
    } });
    // Mid-compile the shared program helper still issues deletes, which a lost context ignores; the tracking proxy filters them here.
    const inFlight = / (compile|uniforms)$/.test(stage);
    const build = await stagedBuild(inFlight ? trackInitResources(gl).gl : gl, stage);
    lost = true;
    base.calls.length = 0;
    build.abort.abort();
    await assert.rejects(build.ground, /cancelled/, stage);
    assert.deepEqual(base.calls.filter(c => c.name.startsWith('delete')), [], stage);
  }
});
