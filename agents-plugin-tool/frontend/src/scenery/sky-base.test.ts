import test from 'node:test';
import assert from 'node:assert/strict';
import { createSkyBase } from './sky-base.ts';
import { WEATHER_MODES } from './sky-presets.ts';
import { evaluateRuntimeBlend } from './runtime-blend.ts';
import { buildCamera } from './math-utils.ts';
import { resolveSkyProfile } from './sky-profile.ts';
import { computeMoonLighting } from './sky-presets.ts';
import { SKY_BASE_GLSL, SHADOW_FRAGMENT, SNIPPET_UNIFORMS } from './sky-shaders.ts';
import type { SkyBaseGroundView, SkyEnvironmentFrame, WeatherModeId, SeasonId, TodId, Vec3 } from './types.ts';

import {fakeGL} from './testing/sky-fixture.ts';
import type {GLCall} from './testing/sky-fixture.ts';
import {saveGL, restoreGL, dropDeletedTextureBindings} from './sky-gl.ts';

test('renderer consumes continuous frame and exposes the ground service contract', () => {
  const { gl, listeners } = fakeGL();
  const sky = createSkyBase(gl);
  const view: SkyBaseGroundView = sky;
  sky.stepBake(0, 0);
  const frame = evaluateRuntimeBlend(new Date(2024, 0, 15, 7, 15), 42);
  sky.setRuntimeBlend(frame);
  const env = view.getEnvironmentState();
  assert.deepEqual(env.seasonTint, frame.seasonTintRgb);
  assert.ok(env.snowCover >= frame.baseSnow);
  assert.deepEqual(env.zenith, frame.palette.zenith);
  assert.ok(Math.abs(env.cloudBaseM - (1250 + frame.cloudBaseDeltaM)) < 1e-8);
  sky.setRuntimeBlend(frame);
  assert.equal(sky.getEnvironmentState().cloudBaseM, env.cloudBaseM);
  assert.equal(sky.getEnvironmentState().windSpeed, env.windSpeed);
  sky.applyWeatherState({ tod: 'blue', season: 'summer', cloudBaseM: 900, windSpeed: 3, precipType: 2 });
  const fixed = sky.getEnvironmentState();
  assert.equal(fixed.nightFactor, 1);
  assert.deepEqual(fixed.seasonTint, [1, 1, 1]);
  assert.equal(fixed.snowCover, 0);
  assert.equal(fixed.precipType, 2);
  assert.ok(Math.abs(fixed.cloudBaseM - (900 + frame.cloudBaseDeltaM)) < 1e-8);
  assert.ok(Math.abs(fixed.windSpeed - (3 + frame.windSpeedDelta)) < 1e-8);
  const loss = new Event('webglcontextlost', { cancelable: true });
  listeners.get('webglcontextlost')!(loss);
  assert.equal(loss.defaultPrevented, true);
  sky.stepBake(0, 1);
  sky.dispose();
  assert.equal(listeners.size, 0);
});

test('renderer weather calls replace prior dimensions and null keeps user seed', () => {
  const { gl } = fakeGL();
  const sky = createSkyBase(gl);
  sky.setSeed(123);
  sky.applyWeatherState({ weather: 'snow', tod: 'blue', season: 'winter', seed: 456 });
  assert.equal(sky.getEnvironmentState().seed, 456);
  sky.applyWeatherState({ weather: 'rain' });
  const env = sky.getEnvironmentState();
  assert.equal(env.weather, 'rain');
  assert.equal(env.seed, 123);
  sky.applyWeatherState(null);
  assert.equal(sky.getEnvironmentState().weather, 'partly_cloudy');
  assert.equal(sky.getEnvironmentState().seed, 123);
  sky.dispose();
});

const camera = buildCamera({ eye: [0, 2, 0], width: 800, height: 600 });
const uniformName = (call: GLCall) => (call.args[0] as { name: string }).name;

function settle(sky: ReturnType<typeof createSkyBase>, limit = 1000) {
  for (let i = 0; i < limit && sky.isTransitioning(); i++) sky.stepBake(0.1, i * 0.1);
  assert.equal(sky.isTransitioning(), false, 'bounded bake/fade work must eventually settle');
}

const airSizes = [[128, 48], [32, 16], [192, 128], [192, 128]];

test('cirrus-only allocates three targets and never bakes disabled cloud/shadow units', () => {
  const { gl, calls, uniforms } = fakeGL();
  const sky = createSkyBase(gl, { enabledLayers: ['cirrus'], morphTickMode: 'normal', seed: 42 });
  const targets = calls.filter(c => c.name === 'texStorage2D');
  assert.equal(targets.length, 7);
  assert.deepEqual(targets.map(c => c.args.slice(3)), Array(3).fill([1024, 256]).concat(airSizes));
  assert.equal(calls.filter(c => c.name === 'createFramebuffer').length, 8); // Seven targets + one temporary noise FBO.
  assert.equal(calls.filter(c => c.name === 'createTexture').length, 10); // Seven targets + noise + two fallbacks.
  const solids = calls.filter(c => c.name === 'texImage2D');
  const fallbackLayer = solids[0]!.texture, fallbackShadow = solids[1]!.texture;
  assert.deepEqual(Array.from(solids[0]!.args[8] as Uint8Array), [0, 0, 0, 255]);
  assert.deepEqual(Array.from(solids[1]!.args[8] as Uint8Array), [255, 255, 255, 255]);
  calls.length = 0;
  sky.stepBake(0, 0);
  assert.equal(sky.getDebugInfo().bakePxThisFrame, 256 * 64);
  assert.ok(sky.getDebugInfo().layerTextures[0]);
  for (const i of [1, 3]) assert.equal(sky.getDebugInfo().layerTextures[i], fallbackLayer);
  const view = targets[5]!.texture;
  assert.equal(sky.getDebugInfo().layerTextures[2], view);
  assert.equal(calls.filter(c => c.name === 'drawArrays').length, 4);
  calls.length = 0;
  assert.equal(sky.getDebugInfo().shadowTexture, fallbackShadow);
  for (let i = 1; i <= 200; i++) sky.stepBake(0.1, i * 0.1);
  const draws = calls.filter(c => c.name === 'drawArrays');
  assert.ok(draws.length > 0);
  assert.ok(draws.every(c => uniforms.get(c.program!)!.includes('uCirrus')));
  calls.length = 0;
  sky.bindSamplers(gl, gl.createProgram()!);
  const bindings = calls.filter(c => c.name === 'bindTexture' && c.args[0] === gl.TEXTURE_2D);
  assert.deepEqual(bindings.slice(0, 5).map(c => c.args[1]), [sky.getDebugInfo().layerTextures[0], fallbackLayer, view, fallbackLayer, fallbackShadow]);
  assert.ok(targets.some(target => target.texture === bindings[5]!.args[1]));
  assert.deepEqual(bindings.slice(6).map(c => c.args[1]), [fallbackLayer, fallbackLayer, fallbackShadow]);
  sky.dispose();
});

test('compact profile controls targets, noise mip allocation and precipitation instances', () => {
  for (const id of ['full', 'rail-compact'] as const) {
    const { gl, calls } = fakeGL();
    const sky = createSkyBase(gl, { profile: id, weather: 'rain' });
    const profile = sky.getProfile();
    const sizes = profile.layers.filter((_, i) => i !== 2).map(l => [l.w, l.h]).concat([[profile.shadowSize, profile.shadowSize]]);
    assert.deepEqual(calls.filter(c => c.name === 'texStorage2D').map(c => c.args.slice(3)), sizes.flatMap(size => Array(3).fill(size)).concat(airSizes));
    const noise = calls.find(c => c.name === 'texStorage3D')!;
    assert.deepEqual(noise.args, [gl.TEXTURE_3D, id === 'full' ? 7 : 6, gl.RGBA8, profile.noiseSize, profile.noiseSize, profile.noiseSize]);
    assert.equal(calls.filter(c => c.name === 'generateMipmap' && c.args[0] === gl.TEXTURE_3D).length, 1);
    const instanceData = calls.filter(c => c.name === 'bufferData')[1]!.args[1] as Float32Array;
    assert.equal(instanceData.length, profile.precipCount * 4);
    assert.equal(sky.drawPrecipitation(camera), 1);
    assert.equal(calls.find(c => c.name === 'drawArraysInstanced')!.args[3], profile.precipCount);
    sky.dispose();
  }
  const { gl, calls } = fakeGL();
  const sky = createSkyBase(gl, { profile: { precipCount: 0 }, weather: 'rain' });
  calls.length = 0;
  assert.equal(sky.drawPrecipitation(camera), 0);
  assert.equal(calls.length, 0);
  sky.dispose();
});

test('empty enabled mask caches atmospheric scattering without any cloud work', () => {
  const { gl, calls } = fakeGL();
  const sky = createSkyBase(gl, { profile: 'rail-compact', enabledLayers: [] });
  assert.equal(calls.filter(c => c.name === 'texStorage2D').length, 4);
  calls.length = 0;
  sky.stepBake(0.1, 0);
  sky.setSeed(99);
  sky.stepBake(0.1, 1);
  sky.stepBake(0.1, 2);
  assert.equal(calls.filter(c => c.name === 'drawArrays').length, 3);
  assert.equal(sky.isTransitioning(), false);
  assert.equal(sky.getDebugInfo().tileCount, 0);
  calls.length = 0;
  sky.setParams({sunElevationDeg: 2});
  sky.stepBake(0.1, 3);
  assert.equal(calls.filter(c => c.name === 'drawArrays').length, 1, 'only view LUT changes');
  sky.bindSamplers(gl, gl.createProgram()!);
  assert.ok(sky.getDebugInfo().layerTextures.every(Boolean));
  assert.ok(sky.getDebugInfo().shadowTexture);
  sky.dispose();
});

test('environment frame and moon lighting stay coherent across every weather, season and time of day', () => {
  const { gl } = fakeGL();
  const sky = createSkyBase(gl, { profile: 'rail-compact', enabledLayers: ['cirrus'] });
  const weathers: WeatherModeId[] = ['clear', 'partly_cloudy', 'overcast', 'fog', 'rain', 'thunderstorm', 'snow'];
  const seasons: SeasonId[] = ['spring', 'summer', 'autumn', 'winter'];
  const times: TodId[] = ['dawn', 'day', 'golden', 'blue'];
  for (const weather of weathers) for (const season of seasons) for (const tod of times) {
    sky.applyWeatherState({ weather, season, tod });
    const env: SkyEnvironmentFrame = sky.getEnvironmentFrame();
    assert.deepEqual(env, sky.getEnvironmentState());
    assert.deepEqual([env.weather, env.season, env.tod], [weather, season, tod]);
    assert.equal(env.profileId, 'rail-compact');
    assert.deepEqual(env.enabledLayers, ['cirrus']);
    assert.equal(env.starAmt, env.nightFactor);
    assert.ok(env.moonDir[1] > 0.35 && env.moonDir[2] < -0.45);
    assert.ok(Math.abs(Math.hypot(...env.moonDir) - 1) < 1e-12);
    assert.ok(Math.abs(Math.hypot(...env.keyDir) - 1) < 1e-12);
    for (const values of [env.mid, env.sunGlow, env.moonColor, env.keyCol]) assert.ok(values.every(v => Number.isFinite(v) && v >= 0));
    if (env.nightFactor >= 0.5) {
      env.keyDir.forEach((v, i) => assert.ok(Math.abs(v - env.moonDir[i]!) < 1e-12));
      assert.deepEqual(env.keyCol, env.moonColor);
      assert.ok(env.moonColor[2] > env.moonColor[0] && env.moonColor[0] > 0);
    } else if (env.nightFactor === 0) {
      assert.deepEqual(env.moonColor, [0, 0, 0]);
      assert.deepEqual(env.keyCol, env.sunColor);
      env.keyDir.forEach((v, i) => assert.ok(Math.abs(v - env.sunDir[i]!) < 1e-12));
    }
  }
  sky.applyWeatherState(null);
  const runtime = evaluateRuntimeBlend(new Date(2024, 0, 15, 0), 42);
  sky.setRuntimeBlend(runtime);
  const env = sky.getEnvironmentFrame();
  assert.equal(env.weather, 'partly_cloudy');
  assert.deepEqual(env.mid, runtime.palette.mid);
  assert.deepEqual(env.sunGlow, runtime.palette.sunGlow);
  assert.equal(env.starAmt, runtime.starAmt);
  assert.equal(env.season, 'winter');
  assert.ok(env.snowCover >= runtime.baseSnow && env.snowCover > 0);
  env.moonDir[0] = 99;
  assert.notEqual(sky.getEnvironmentFrame().moonDir[0], 99);
  sky.dispose();
});

test('analytical moon is smooth at activation and key switch, and attenuates in cloud/fog', () => {
  const sun: Vec3 = [0, 0.6, -0.8], color: Vec3 = [1, 0.9, 0.7];
  const clear = computeMoonLighting(sun, color, 1, 0, 0);
  assert.ok(computeMoonLighting(sun, color, 0.051, 0, 0).moonColor[0] > 0);
  assert.deepEqual(computeMoonLighting(sun, color, 0.05, 0, 0).moonColor, [0, 0, 0]);
  for (const factor of [0.05, 0.5, 0.65]) {
    const a = computeMoonLighting(sun, color, factor - 1e-6, 0, 0);
    const b = computeMoonLighting(sun, color, factor + 1e-6, 0, 0);
    for (const key of ['moonColor', 'keyDir', 'keyCol'] as const)
      a[key].forEach((v, i) => assert.ok(Math.abs(v - b[key][i]!) < 1e-4));
  }
  assert.ok(computeMoonLighting(sun, color, 1, 1, 0).moonColor[0] < clear.moonColor[0]);
  assert.ok(computeMoonLighting(sun, color, 1, 0, 1).moonColor[0] < clear.moonColor[0]);
  assert.deepEqual(clear, computeMoonLighting(sun, color, 1, 0, 0));
  assert.ok(SNIPPET_UNIFORMS.includes('uMoonDir') && SNIPPET_UNIFORMS.includes('uMoonColor'));
  assert.match(SKY_BASE_GLSL, /uAtmosphereExt.z > 0.05/);
  assert.ok(SKY_BASE_GLSL.indexOf('float moonAng') < SKY_BASE_GLSL.indexOf('vec4 sampleBakedSkyRGBA'));
});

test('sampler and backdrop paths upload the shared analytical moon', () => {
  const { gl, calls } = fakeGL();
  const sky = createSkyBase(gl, { tod: 'blue' });
  for (const draw of [() => sky.bindSamplers(gl, gl.createProgram()!), () => sky.drawSkyBackdrop(camera)]) {
    calls.length = 0;
    draw();
    const frame = sky.getEnvironmentFrame();
    const uniforms = calls.filter(c => c.name === 'uniform3fv');
    assert.deepEqual(uniforms.find(c => uniformName(c) === 'uMoonDir')!.args[1], frame.moonDir);
    assert.deepEqual(uniforms.find(c => uniformName(c) === 'uMoonColor')!.args[1], frame.moonColor);
  }
  sky.dispose();
});

test('profile layer metadata and shadow extent reach bake uniforms', () => {
  const { gl, calls } = fakeGL();
  const layers = resolveSkyProfile('rail-compact').layers.map(layer => ({ ...layer, period: 3, texelRad: 0.02, el: [0.1, 0.9] as [number, number] }));
  const sky = createSkyBase(gl, { profile: { id: 'rail-compact', layers, shadowExtentM: 6500 } });
  calls.length = 0;
  sky.stepBake(0, 0);
  for (const [name, expected] of [['uPeriod', 3], ['uTexelRad', 0.04], ['uShadowExtentM', 6500]] as const) {
    const uploads = calls.filter(c => c.name === 'uniform1f' && uniformName(c) === name);
    assert.ok(uploads.length > 0);
    assert.ok(uploads.every(c => c.args[1] === expected));
  }
  assert.ok(calls.filter(c => c.name === 'uniform2f' && uniformName(c) === 'uElRange').every(c => c.args[1] === 0.1 && c.args[2] === 0.9));
  assert.match(SHADOW_FRAGMENT, /uv \* uShadowExtentM/);
  assert.doesNotMatch(SHADOW_FRAGMENT, /uv\s*\*\s*4000\.0/);
  sky.dispose();
});

test('burst and fade budgets settle fairly, style transitions converge and runtime base does not rebake forever', () => {
  const { gl, calls, uniforms } = fakeGL();
  const layers = resolveSkyProfile().layers.map(layer => ({ ...layer, w: 64, h: 32 }));
  const sky = createSkyBase(gl, { profile: { layers, shadowSize: 32, burstTiles: 5, maxFadesPerFrame: 2 }, morphTickMode: 'off' });
  sky.setRuntimeBlend(evaluateRuntimeBlend(new Date(2024, 0, 15, 12), 42));
  assert.equal(sky.isTransitioning(), true);
  sky.stepBake(0, 0);
  assert.equal(sky.getDebugInfo().bakePxThisFrame, 3 * 32 * 16 + 32 * 32, 'cloud atlases preview at half size');
  assert.equal(sky.isTransitioning(), true);
  calls.length = 0;
  sky.stepBake(0.1, 0.1);
  assert.equal(calls.filter(c => c.name === 'drawArrays' && !uniforms.get(c.program!)!.includes('uMix')).length, 4);
  assert.equal(calls.filter(c => c.name === 'drawArrays' && uniforms.get(c.program!)!.includes('uMix')).length, 0);
  assert.equal(sky.isTransitioning(), true);
  settle(sky);
  for (let i = 0; i < 5; i++) {
    calls.length = 0;
    sky.stepBake(0.1, i);
    assert.equal(calls.filter(c => c.name === 'drawArrays').length, 0);
  }
  sky.setParams({ style: 'dramatic' });
  assert.equal(sky.isTransitioning(), true);
  settle(sky);
  sky.setSeed(113);
  assert.equal(sky.isTransitioning(), true);
  settle(sky);
  sky.dispose();
  assert.equal(sky.isTransitioning(), false);
});

test('compact cold previews fill every active layer once; later seeds bake two full-quality tiles per update', () => {
  const { gl } = fakeGL();
  const sky = createSkyBase(gl, { profile: 'rail-compact', morphTickMode: 'off' });
  sky.stepBake(0, 0);
  assert.equal(sky.getDebugInfo().bakePxThisFrame, 128 * 96 + 128 * 128 + 2 * 320 * 160);
  assert.ok(sky.getDebugInfo().layerTextures.every(Boolean));
  settle(sky);
  sky.setSeed(89);
  for (let i = 0; i < 58; i++) {
    sky.stepBake(0.1, i);
    assert.equal(sky.getDebugInfo().bakePxThisFrame, 128 * 64); // Two compact 64×64 burst tiles.
    assert.equal(sky.isTransitioning(), true);
  }
  settle(sky);
  sky.dispose();
});

test('ambient slow morph promotion does not hold isTransitioning true during calm idle skies', () => {
  const { gl } = fakeGL();
  const sky = createSkyBase(gl, { profile: 'rail-compact', enabledLayers: ['cirrus'], morphTickMode: 'slow' });
  let t = 0;
  for (let i = 0; i < 60 && sky.isTransitioning(); i++) { t += 0.1; sky.stepBake(0.1, t); }
  assert.equal(sky.isTransitioning(), false);
  // Advance past at least one ambient slow morph promotion (morphCycleCount >= 1).
  let promoted = false;
  for (let i = 0; i < 80; i++) {
    t += 0.1;
    sky.stepBake(0.1, t);
    if (sky.getDebugInfo().morphCycleCount >= 1) {
      promoted = true;
      assert.equal(sky.isTransitioning(), false);
      break;
    }
  }
  assert.equal(promoted, true);
  sky.dispose();
});

test('cirrus-only profile disables procedural low cloud deck in compositor even under overcast/rain', () => {
  assert.ok(SNIPPET_UNIFORMS.includes('uCloudDeckEnabled'));
  assert.doesNotMatch(SKY_BASE_GLSL, /deckPresence|deckAlpha/);

  const cirrusGL = fakeGL();
  const cirrusSky = createSkyBase(cirrusGL.gl, { profile: 'rail-compact', enabledLayers: ['cirrus'] });
  cirrusSky.applyWeatherState({ weather: 'rain', overcast: 1, coverage: 1 });
  cirrusSky.stepBake(0, 0);
  const cirrusProg = { tag: 'cirrus-consumer' } as unknown as WebGLProgram;
  cirrusGL.calls.length = 0;
  cirrusSky.bindSamplers(cirrusGL.gl, cirrusProg, 0);
  const cirrusDeckCall = cirrusGL.calls.find(c => c.name === 'uniform1f' && uniformName(c) === 'uCloudDeckEnabled');
  const cirrusCloudsCall = cirrusGL.calls.find(c => c.name === 'uniform1f' && uniformName(c) === 'uCloudsEnabled');
  assert.equal(cirrusDeckCall?.args[1], 0);
  assert.equal(cirrusCloudsCall?.args[1], 1);
  cirrusSky.dispose();

  const groundGL = fakeGL();
  const groundSky = createSkyBase(groundGL.gl, { profile: 'rail-compact' });
  groundSky.applyWeatherState({ weather: 'rain', overcast: 1, coverage: 1 });
  groundSky.stepBake(0, 0);
  const groundProg = { tag: 'ground-consumer' } as unknown as WebGLProgram;
  groundGL.calls.length = 0;
  groundSky.bindSamplers(groundGL.gl, groundProg, 0);
  const groundDeckCall = groundGL.calls.find(c => c.name === 'uniform1f' && uniformName(c) === 'uCloudDeckEnabled');
  assert.equal(groundDeckCall?.args[1], 1);
  groundSky.dispose();
});

test('rain coverage floor reaches the builtin cloud macro uniform', () => {
  const { gl, calls } = fakeGL();
  const sky = createSkyBase(gl, { profile: 'rail-compact' });
  sky.applyWeatherState(evaluateRuntimeBlend(new Date(2024, 6, 15, 12), 0,
    { weather: 'rain', precipIntensity: 0.38, coverage: 0.20 }).weatherState);
  const floor = 0.84 + (0.98 - 0.84) * 0.38;
  assert.ok(sky.getEnvironmentState().coverage >= floor);
  calls.length = 0;
  sky.bindSamplers(gl, {} as WebGLProgram, 0);
  const macro = calls.find(c => c.name === 'uniform4f' && uniformName(c) === 'uCloudMacro');
  assert.equal(macro?.args[1], floor);
  sky.dispose();
});

test('unified volume preserves sampler API while allocating no Bank targets', () => {
  const {gl, calls} = fakeGL();
  const sky = createSkyBase(gl, {morphTickMode: 'fast', coverage: 0.95});
  assert.deepEqual(sky.getProfile().enabledMask, [true, true, true, true, true]);
  assert.equal(calls.filter(c => c.name === 'texStorage2D').length, 16);
  sky.stepBake(0, 0);
  assert.ok(calls.some(c => c.name === 'uniform1f'
    && (c.args[0] as {name: string})?.name === 'uSculpt' && Math.abs(Number(c.args[1]) - 1) < 1e-6));
  for (let i = 0; i < 100; i++) sky.stepBake(0.1, i * 0.1);
  assert.equal(sky.bindSamplers(gl, {} as WebGLProgram), 9);
  assert.equal(sky.getDebugInfo().layerTextures.length, 4);
  sky.dispose();
});

test('dropDeletedTextureBindings nulls deleted 2D/3D handles on every saved unit', () => {
  const { gl, calls } = fakeGL({ trackTextures: true });
  const keep0 = gl.createTexture()!;
  const del0 = gl.createTexture()!;
  const del1 = gl.createTexture()!;
  const keep1 = gl.createTexture()!;
  gl.activeTexture(gl.TEXTURE0);
  gl.bindTexture(gl.TEXTURE_2D, keep0);
  gl.bindTexture(gl.TEXTURE_3D, del0);
  gl.activeTexture(gl.TEXTURE1);
  gl.bindTexture(gl.TEXTURE_2D, del1);
  gl.bindTexture(gl.TEXTURE_3D, keep1);
  const saved = saveGL(gl);
  gl.deleteTexture(del0);
  gl.deleteTexture(del1);
  dropDeletedTextureBindings(saved, new Set([del0, del1]));
  calls.length = 0;
  restoreGL(gl, saved);
  assert.equal(gl.getError(), gl.NO_ERROR);
  assert.deepEqual(calls.filter(c => c.name === 'bindTexture' && (c.args[1] === del0 || c.args[1] === del1)), []);
  gl.activeTexture(gl.TEXTURE0);
  assert.equal(gl.getParameter(gl.TEXTURE_BINDING_2D), keep0);
  assert.equal(gl.getParameter(gl.TEXTURE_BINDING_3D), null);
  gl.activeTexture(gl.TEXTURE1);
  assert.equal(gl.getParameter(gl.TEXTURE_BINDING_2D), null);
  assert.equal(gl.getParameter(gl.TEXTURE_BINDING_3D), keep1);
});

const zeroGL = (calls: GLCall[]) => calls.filter(c => c.name === 'getParameter' || c.name === 'isEnabled' || c.name === 'drawArrays');

function settleZero(sky: ReturnType<typeof createSkyBase>) {
  for (let i = 0; i < 400 && sky.isTransitioning(); i++) sky.stepBake(0, 0);
  assert.equal(sky.isTransitioning(), false, 'bounded zero-dt settle');
}

test('idle ticks with morph off or clouds disabled issue zero queries and draws', () => {
  for (const options of [
    { morphTickMode: 'off', cloudsEnabled: false },
    { morphTickMode: 'slow', cloudsEnabled: false },
  ] as const) {
    const { gl, calls } = fakeGL();
    const sky = createSkyBase(gl, { profile: 'rail-compact', enabledLayers: ['cirrus'], ...options });
    settleZero(sky);
    calls.length = 0;
    for (let i = 0; i < 20; i++) sky.stepBake(0.1, i * 0.1);
    assert.deepEqual(zeroGL(calls), [], JSON.stringify(options));
    assert.equal(sky.getDebugInfo().bakePxThisFrame, 0);
    sky.dispose();
  }
});

test('zero-tile ambient ticks skip GL while accumulating debt exactly once per tick', () => {
  const { gl, calls } = fakeGL();
  const sky = createSkyBase(gl, { profile: 'rail-compact', enabledLayers: ['cirrus'], morphTickMode: 'normal' });
  settleZero(sky);
  let sawZero = false, drew = false;
  const dt = 1 / 60;
  for (let i = 1; i <= 25; i++) {
    calls.length = 0;
    sky.stepBake(dt, i * dt);
    if (sky.getDebugInfo().bakePxThisFrame === 0) {
      assert.deepEqual(zeroGL(calls), [], 'zero-tile tick must not enter withSkyBake');
      sawZero = true;
    } else {
      assert.ok(calls.some(c => c.name === 'drawArrays'));
      drew = true;
      break;
    }
  }
  assert.ok(sawZero && drew, 'zero-tile ticks must not starve future ambient work');
  sky.dispose();
});

test('fade-only ticks progress CPU fades with zero GL work', () => {
  const { gl, calls } = fakeGL();
  const sky = createSkyBase(gl, { profile: 'rail-compact', enabledLayers: ['cirrus'], morphTickMode: 'off', cloudsEnabled: false });
  sky.stepBake(0, 0);
  let guard = 0;
  while (sky.getDebugInfo().banks![0]!.fade >= 1 && guard++ < 200) sky.stepBake(0, 0);
  const before = sky.getDebugInfo().banks![0]!.fade;
  assert.ok(before < 1);
  calls.length = 0;
  sky.stepBake(0.1, 1);
  const after = sky.getDebugInfo().banks![0]!.fade;
  assert.ok(after > before && after <= 1, 'fade must advance without GL work');
  assert.deepEqual(zeroGL(calls), []);
  sky.dispose();
});

test('zero-dt runnable bursts are not gated away with ambient morph off', () => {
  const { gl, calls } = fakeGL();
  const sky = createSkyBase(gl, { profile: 'rail-compact', enabledLayers: ['cirrus'], morphTickMode: 'off' });
  sky.stepBake(0, 0);
  calls.length = 0;
  sky.stepBake(0, 0);
  assert.ok(calls.some(c => c.name === 'drawArrays'), 'zero-dt burst work must open the GL gate');
  sky.dispose();
});

test('setAmbientPaused is CPU-only, suppresses ambient without freezing bursts/fades, and has no catch-up', () => {
  const { gl, calls } = fakeGL();
  const sky = createSkyBase(gl, { profile: 'rail-compact', enabledLayers: ['cirrus'], morphTickMode: 'normal' });
  settleZero(sky);
  calls.length = 0;
  sky.setAmbientPaused(true);
  assert.equal(calls.length, 0, 'setAmbientPaused issues no GL calls');
  for (let i = 0; i < 30; i++) sky.stepBake(1 / 6, i / 6);
  assert.deepEqual(zeroGL(calls), [], 'paused ambient stays silent');
  assert.equal(sky.getDebugInfo().morphCycleCount, 0);
  // Parameter changes still burst while paused.
  sky.setParams({ coverage: sky.getEnvironmentState().coverage + 0.1 });
  calls.length = 0;
  sky.stepBake(0, 0);
  assert.ok(calls.some(c => c.name === 'drawArrays'), 'bursts must not freeze while ambient is paused');
  settleZero(sky);
  // Resume adds no debt from the paused interval.
  sky.setAmbientPaused(false);
  calls.length = 0;
  sky.stepBake(1 / 60, 10);
  assert.equal(sky.getDebugInfo().bakePxThisFrame, 0, 'resume must not catch up paused time');
  assert.deepEqual(zeroGL(calls), []);
  let drew = false;
  for (let i = 1; i <= 25; i++) {
    calls.length = 0;
    sky.stepBake(1 / 60, 10 + i / 60);
    if (sky.getDebugInfo().bakePxThisFrame > 0) { drew = true; break; }
  }
  assert.ok(drew, 'ambient resumes from fresh debt');
  sky.dispose();
});

test('compact ambient cadence caps 10s tiles and coalesces strips', () => {
  for (const [mode, fps] of [['slow', 6], ['normal', 30]] as const) {
    const { gl, calls } = fakeGL();
    const sky = createSkyBase(gl, { profile: 'rail-compact', enabledLayers: ['hero'], morphTickMode: mode });
    settleZero(sky);
    calls.length = 0;
    let tiles = 0, draws = 0;
    const dt = 1 / fps;
    for (let i = 1; i <= fps * 10; i++) {
      sky.stepBake(dt, i * dt);
      tiles += sky.getDebugInfo().bakePxThisFrame / (64 * 64);
      draws += calls.filter(c => c.name === 'drawArrays').length;
      calls.length = 0;
    }
    const rate = sky.getProfile().ambientTilesPerSec[mode];
    assert.ok(tiles <= rate * 10 + sky.getProfile().burstTiles + 1e-9, JSON.stringify({ mode, fps, tiles, rate }));
    assert.ok(tiles > 0 && draws > 0, JSON.stringify({ mode, fps, tiles, draws }));
    assert.ok(draws * 2 >= tiles, 'tiles are coalesced into strips of at most the batch cap');
    assert.ok(tiles > draws, 'adjacent tiles share strip draws');
    sky.dispose();
  }
});

function measureCompactAmbient(windSpeed: number, evolutionRateScale = 1) {
  const { gl, calls } = fakeGL();
  const sky = createSkyBase(gl, { profile: 'rail-compact', enabledLayers: ['hero'], morphTickMode: 'normal', windSpeed });
  if (evolutionRateScale !== 1) {
    const base = evaluateRuntimeBlend(new Date(2024, 0, 15, 12), 42);
    sky.setRuntimeBlend({ ...base, windSpeedDelta: 0, evolutionRateScale });
  }
  settleZero(sky);
  calls.length = 0;
  let tiles = 0, draws = 0;
  const dt = 1 / 30;
  for (let i = 1; i <= 150; i++) {
    sky.stepBake(dt, i * dt);
    tiles += sky.getDebugInfo().bakePxThisFrame / (64 * 64);
    draws += calls.filter(c => c.name === 'drawArrays').length;
    calls.length = 0;
  }
  sky.dispose();
  return { tiles, draws };
}

test('compact ambient motion scales with wind and evolution and caps high motion', () => {
  const rate = resolveSkyProfile('rail-compact').ambientTilesPerSec.normal;
  const cap = rate * 5 + 2 + 1e-9;
  const nominal = measureCompactAmbient(7.5, 1);
  assert.ok(nominal.tiles > 0 && nominal.tiles <= cap, JSON.stringify(nominal));
  const lowWind = measureCompactAmbient(3.75, 1);
  const lowEvolution = measureCompactAmbient(7.5, 0.5);
  const combined = measureCompactAmbient(3.75, 0.5);
  for (const [label, measured] of [['wind', lowWind], ['evolution', lowEvolution], ['combined', combined]] as const) {
    assert.ok(measured.tiles > 0 && measured.tiles < nominal.tiles * 0.75,
      JSON.stringify({ label, ...measured, nominal: nominal.tiles }));
  }
  assert.ok(combined.tiles < lowWind.tiles, JSON.stringify({ combined: combined.tiles, lowWind: lowWind.tiles }));
  const highWind = measureCompactAmbient(30, 1);
  const highEvolution = measureCompactAmbient(7.5, 100);
  for (const [label, measured] of [['wind', highWind], ['evolution', highEvolution]] as const) {
    assert.ok(measured.tiles > 0 && measured.tiles <= cap,
      JSON.stringify({ label, ...measured, cap }));
    assert.ok(measured.tiles >= nominal.tiles * 0.75, JSON.stringify({ label, ...measured, nominal: nominal.tiles }));
  }
});

test('compact ambient freezes at zero wind and zero evolution without catch-up while bursts and fades continue', () => {
  {
    const { gl, calls } = fakeGL();
    const sky = createSkyBase(gl, { profile: 'rail-compact', enabledLayers: ['cirrus'], morphTickMode: 'normal', windSpeed: 0 });
    settleZero(sky);
    calls.length = 0;
    let t = 0;
    for (let i = 0; i < 30; i++) { t += 1 / 6; sky.stepBake(1 / 6, t); }
    assert.deepEqual(zeroGL(calls), [], 'zero wind issues no ambient GL work');
    assert.equal(sky.getDebugInfo().bakePxThisFrame, 0);
    assert.equal(sky.getDebugInfo().morphCycleCount, 0);
    // Requested changes still burst, and their CPU crossfade advances with zero ambient motion.
    sky.setParams({ coverage: sky.getEnvironmentState().coverage + 0.1 });
    calls.length = 0;
    sky.stepBake(0, t);
    assert.ok(calls.some(c => c.name === 'drawArrays'), 'requested changes burst with zero wind');
    let guard = 0;
    while (sky.getDebugInfo().banks![0]!.fade >= 1 && guard++ < 200) sky.stepBake(0, t);
    assert.ok(guard < 200);
    const before = sky.getDebugInfo().banks![0]!.fade;
    calls.length = 0;
    t += 0.05;
    sky.stepBake(0.05, t);
    const after = sky.getDebugInfo().banks![0]!.fade;
    assert.ok(after > before && after <= 1, 'CPU fades advance with zero ambient motion');
    assert.deepEqual(zeroGL(calls), [], 'fade-only tick stays outside the GL gate');
    guard = 0;
    while (sky.isTransitioning() && guard++ < 200) { t += 0.1; sky.stepBake(0.1, t); }
    assert.equal(sky.isTransitioning(), false);
    // Resume at nominal wind starts from fresh debt, then resumes normal ambient cadence.
    sky.setParams({ windSpeed: 7.5 });
    calls.length = 0;
    t += 1 / 60;
    sky.stepBake(1 / 60, t);
    assert.equal(sky.getDebugInfo().bakePxThisFrame, 0, 'zero-wind resume must not catch up');
    assert.deepEqual(zeroGL(calls), []);
    let drew = false;
    for (let i = 1; i <= 25; i++) {
      t += 1 / 60;
      sky.stepBake(1 / 60, t);
      if (sky.getDebugInfo().bakePxThisFrame > 0) { drew = true; break; }
    }
    assert.ok(drew, 'nominal wind resumes fresh ambient cadence');
    sky.dispose();
  }
  {
    const { gl, calls } = fakeGL();
    const sky = createSkyBase(gl, { profile: 'rail-compact', enabledLayers: ['cirrus'], morphTickMode: 'normal' });
    const base = evaluateRuntimeBlend(new Date(2024, 0, 15, 12), 42);
    sky.setRuntimeBlend({ ...base, windSpeedDelta: 0, evolutionRateScale: 0 });
    settleZero(sky);
    calls.length = 0;
    let t = 0;
    for (let i = 0; i < 30; i++) { t += 1 / 6; sky.stepBake(1 / 6, t); }
    assert.deepEqual(zeroGL(calls), [], 'zero evolution issues no ambient GL work');
    assert.equal(sky.getDebugInfo().bakePxThisFrame, 0);
    assert.equal(sky.getDebugInfo().morphCycleCount, 0);
    sky.setRuntimeBlend({ ...base, windSpeedDelta: 0, evolutionRateScale: 1 });
    calls.length = 0;
    t += 1 / 60;
    sky.stepBake(1 / 60, t);
    assert.equal(sky.getDebugInfo().bakePxThisFrame, 0, 'zero-evolution resume must not catch up');
    assert.deepEqual(zeroGL(calls), []);
    let drew = false;
    for (let i = 1; i <= 25; i++) {
      t += 1 / 60;
      sky.stepBake(1 / 60, t);
      if (sky.getDebugInfo().bakePxThisFrame > 0) { drew = true; break; }
    }
    assert.ok(drew, 'nominal evolution resumes fresh ambient cadence');
    sky.dispose();
  }
});

test('reported memory matches actual texture formats with and without half float', () => {
  for (const halfFloat of [true, false]) {
    const {gl, calls} = fakeGL({halfFloat});
    const sky = createSkyBase(gl, {tier: 2});
    const allocations = calls.filter(c => c.name === 'texStorage2D' || (c.name === 'texImage2D' && c.args[2] === gl.RGBA16F));
    assert.equal(allocations.filter(c => c.args[2] === gl.RGBA16F).length, halfFloat ? 13 : 0);
    const bytes = allocations.reduce((sum, c) => sum + Number(c.args[3])*Number(c.args[4])*(c.args[2] === gl.RGBA16F ? 8 : 4), 0);
    const {vram} = sky.getProfile();
    assert.equal(vram.totalBytes, bytes + vram.noiseBytes + 8);
    sky.stepBake(0, 0);
    sky.bindSamplers(gl, gl.createProgram()!);
    const flags = calls.find(c => c.name === 'uniform4f' && uniformName(c) === 'uEncodedBanks')!;
    assert.deepEqual(flags.args.slice(1), Array(4).fill(halfFloat ? 0 : 1));
    sky.dispose();
  }
});

test('cloud drift rate is one third of the former rate and keeps per-weather ratios', () => {
  const dt = 1 / 60;
  const omegaFor = (mode: string, layerIndex: number) => {
    const {gl} = fakeGL();
    const sky = createSkyBase(gl, {enabledLayers: ['hero', 'bank', 'near'], windSpeed: WEATHER_MODES[mode]!.windSpeed, windAngleDeg: 90});
    const layer = sky.getProfile().layers[layerIndex]!;
    sky.stepBake(0, 0);
    sky.stepBake(dt, dt);
    // layerShift = mod(-theta, 2pi) / period with theta = omega * dt.
    const omega = (2 * Math.PI - sky.getDebugInfo().layerShifts[layerIndex]! * layer.period) / dt;
    sky.dispose();
    return {omega, sweep: layer.sweep};
  };
  const hero = omegaFor('partly_cloudy', 1);
  const expected = 7.5 * hero.sweep / 3000;
  assert.ok(Math.abs(hero.omega - expected) < expected * 1e-3, `${hero.omega} vs ${expected}`);
  const clear = omegaFor('clear', 1).omega, storm = omegaFor('thunderstorm', 1).omega;
  assert.ok(Math.abs(storm / clear - 22.0 / 4.5) < 1e-3);
});
