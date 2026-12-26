import test from 'node:test';
import assert from 'node:assert/strict';
import { createShaderPackGround } from './ground-shader-pack.ts';
import { buildCamera } from './math-utils.ts';
import { PackCamera } from '../shader-pack/camera.ts';
import { fakeSky } from '../shader-pack/testing/engine-fixtures.ts';
import { galleryPack } from '../shader-pack/testing/gallery-fixture.ts';
import { recordingGL } from '../shader-pack/testing/recording-gl.ts';
import type { EnvironmentState, GroundFrameInput } from './types.ts';

function fixture() {
  const r = recordingGL(), env = { ...fakeSky().env, time: 1, dt: .1, season: 'summer' } as EnvironmentState;
  const calls: string[] = [];
  const sky = { getEnvironmentFrame: () => env, getEnvironmentState: () => env, isTransitioning: () => false,
    bindSamplers: () => 0, getPackNoiseTexture: () => null,
    drawSkyBackdrop: () => { calls.push('sky'); return 1 as const; }, drawPrecipitation: () => { calls.push('precip'); return 1 as const; } };
  const ground = createShaderPackGround(r.gl, sky);
  const camera = buildCamera({ eye: [99, 99, 99], yaw: 2, pitch: 1, width: 400, height: 200 });
  const input: GroundFrameInput = { dt: .1, elapsed: 1, width: 400, height: 200,
    pointerX: .9, pointerY: .2, pointerActive: true, dragging: false, reducedMotion: false };
  const uniform = (name: string) => r.calls.find(c => c.name.startsWith('uniform') && (c.args[0] as { name: string }).name === name)?.args.slice(1);
  return { r, env, sky, ground, camera, input, uniform, calls };
}
test('gallery slot accepts gallery-only packs, mirrors camera defaults and preserves the last camera on failed reload', async () => {
  const f = fixture(), source = galleryPack();
  const outcome = await f.ground.setShaderPack(source); assert.equal(outcome.ok, true, JSON.stringify(outcome));
  assert.deepEqual(f.ground.getCameraDefaults(), { eye: [7, 8, 9], yaw: 20 * Math.PI / 180, pitch: -10 * Math.PI / 180, fovYDeg: 65 });
  assert.equal(f.ground.getGrassCount(), 0);
  const rejected = galleryPack({ slots: ['companionStage'], camera: undefined });
  assert.equal((await f.ground.setShaderPack(rejected)).ok, false);
  assert.deepEqual(f.ground.getCameraDefaults().eye, [7, 8, 9]);
  f.r.reset(); f.ground.setQuality('lite'); assert.deepEqual(f.r.calls, []);
  f.ground.dispose();
});
test('renderFrame sends raw pointer targets to the gallery camera once; render uses the same engine path', async () => {
  const f = fixture(), source = galleryPack(); await f.ground.setShaderPack(source);
  f.ground.renderFrame(f.camera, f.sky, { ...f.input, elapsed: 0 });
  f.r.reset(); f.ground.renderFrame(f.camera, f.sky, f.input);
  assert.deepEqual(f.uniform('uPointer'), [new Float32Array([.9, .2, 1, 0])].map(a => [...a]));
  const expected = new PackCamera('gallery', source.manifest.camera);
  expected.update({ ...f.input, dtSeconds: 0, timeSeconds: 0, width: 400, height: 200, distancePx: 0, maxScrollPx: 0, frameHeightPx: 200, offsetPx: 0 });
  const cam = expected.update({ ...f.input, dtSeconds: .2, timeSeconds: 1, distancePx: 0, maxScrollPx: 0, frameHeightPx: 200, offsetPx: 0 });
  assert.ok(Math.abs(Number(f.uniform('uCamYaw')![0]) - cam.uCamYaw) < 1e-6);
  assert.ok(Math.abs(Number(f.uniform('uCamPitch')![0]) - cam.uCamPitch) < 1e-6);
  assert.deepEqual(f.uniform('uCamPos'), [...cam.uCamPos]);
  assert.ok(f.r.calls.some(c => c.name === 'viewport' && c.args[2] === 400 && c.args[3] === 200));
  assert.deepEqual(f.calls, [], 'omitting sky passes never appends the shared sky');
  f.r.reset(); f.ground.render(f.camera, f.sky);
  assert.ok(f.r.calls.some(c => c.name === 'drawArrays'));
  f.ground.dispose();
});
test('optional source, resize, context forwarding, events and disposal drive the engine lifecycle', async () => {
  const f = fixture(); f.ground.dispose();
  const ground = createShaderPackGround(f.r.gl, f.sky, galleryPack());
  const events: string[] = []; const unsubscribe = ground.onShaderPackEvent(event => events.push(event.type));
  assert.equal(ground.stats().id, 'pasture');
  ground.resize!(200, 100); f.r.reset(); ground.render(f.camera, f.sky);
  assert.ok(f.r.calls.some(c => c.name === 'viewport' && c.args[2] === 200 && c.args[3] === 100));
  ground.onContextLost(); assert.equal(ground.stats().drawCalls, 1);
  f.r.reset(); ground.onContextRestored(f.r.gl);
  assert.ok(f.r.calls.some(c => c.name === 'createProgram'));
  ground.onContextLost(); assert.ok(events.includes('quarantine'));
  ground.onContextRestored(f.r.gl); ground.clearQuarantine(); assert.ok(events.includes('committed'));
  unsubscribe(); ground.dispose(); f.r.reset(); ground.dispose();
  assert.deepEqual(f.r.calls, []);
});
