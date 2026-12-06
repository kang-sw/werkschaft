import test from 'node:test';
import assert from 'node:assert/strict';
import { createSkyBase } from './sky-base.ts';
import { evaluateRuntimeBlend } from './runtime-blend.ts';
import { buildCamera } from './math-utils.ts';
import { resolveSkyProfile } from './sky-profile.ts';
import { computeMoonLighting } from './sky-presets.ts';
import { SKY_BASE_GLSL, SHADOW_FRAGMENT, SNIPPET_UNIFORMS } from './sky-shaders.ts';
import type { SkyBaseGroundView, SkyEnvironmentFrame, WeatherModeId, SeasonId, TodId, Vec3 } from './types.ts';

interface GLCall {
  name: string;
  args: unknown[];
  program: WebGLProgram | null;
  framebuffer: WebGLFramebuffer | null;
  texture: WebGLTexture | null;
}

function fakeGL() {
  const enums = new Map<string, number>();
  const listeners = new Map<string, EventListener>();
  const calls: GLCall[] = [];
  const sources = new Map<WebGLShader, string>();
  const uniforms = new Map<WebGLProgram, string[]>();
  let program: WebGLProgram | null = null, framebuffer: WebGLFramebuffer | null = null;
  let texture: WebGLTexture | null = null;
  const canvas = {
    addEventListener(name: string, fn: EventListener) { listeners.set(name, fn); },
    removeEventListener(name: string) { listeners.delete(name); },
  };
  const gl = new Proxy({ canvas } as unknown as WebGL2RenderingContext, {
    get(target, key: string) {
      if (key === 'canvas') return target.canvas;
      if (/^[A-Z_0-9]+$/.test(key)) {
        if (!enums.has(key)) enums.set(key, enums.size + 1);
        return enums.get(key);
      }
      return (...args: unknown[]) => {
        calls.push({ name: key, args, program, framebuffer, texture });
        if (key === 'isContextLost' || key === 'isEnabled') return false;
        if (key === 'getParameter') return args[0] === enums.get('VIEWPORT') || args[0] === enums.get('SCISSOR_BOX') ? [0, 0, 800, 600] :
          args[0] === enums.get('COLOR_WRITEMASK') ? [true, true, true, true] : 0;
        if (key === 'shaderSource') sources.set(args[0] as WebGLShader, args[1] as string);
        if (key === 'attachShader') {
          const p = args[0] as WebGLProgram;
          const names = [...sources.get(args[1] as WebGLShader)!.matchAll(/uniform(?:\s+(?:highp|mediump|lowp))?\s+\w+\s+(\w+)/g)].map(m => m[1]!);
          uniforms.set(p, [...new Set([...(uniforms.get(p) ?? []), ...names])]);
        }
        if (key === 'getProgramParameter') return args[1] === enums.get('ACTIVE_UNIFORMS') ? uniforms.get(args[0] as WebGLProgram)!.length : true;
        if (key === 'getActiveUniform') return { name: uniforms.get(args[0] as WebGLProgram)![args[1] as number] };
        if (key === 'getShaderParameter') return true;
        if (key === 'checkFramebufferStatus') return enums.get('FRAMEBUFFER_COMPLETE');
        if (key.startsWith('create')) return {};
        if (key === 'getUniformLocation') return { name: args[1] };
        if (key === 'useProgram') program = args[0] as WebGLProgram | null;
        if (key === 'bindFramebuffer') framebuffer = args[1] as WebGLFramebuffer | null;
        if (key === 'bindTexture' && args[0] === enums.get('TEXTURE_2D')) texture = args[1] as WebGLTexture | null;
        return undefined;
      };
    },
  });
  void gl.FRAMEBUFFER_COMPLETE;
  return { gl, listeners, calls, uniforms };
}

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

test('cirrus-only allocates four targets and never bakes disabled cloud/shadow units', () => {
  const { gl, calls, uniforms } = fakeGL();
  const sky = createSkyBase(gl, { enabledLayers: ['cirrus'], morphTickMode: 'normal', seed: 42 });
  const targets = calls.filter(c => c.name === 'texStorage2D');
  assert.equal(targets.length, 4);
  assert.deepEqual(targets.map(c => c.args.slice(3)), Array(4).fill([1024, 256]));
  assert.equal(calls.filter(c => c.name === 'createFramebuffer').length, 5); // Four targets + one temporary noise FBO.
  assert.equal(calls.filter(c => c.name === 'createTexture').length, 7); // Four targets + noise + two fallbacks.
  const solids = calls.filter(c => c.name === 'texImage2D');
  const fallbackLayer = solids[0]!.texture, fallbackShadow = solids[1]!.texture;
  assert.deepEqual(Array.from(solids[0]!.args[8] as Uint8Array), [0, 0, 0, 0]);
  assert.deepEqual(Array.from(solids[1]!.args[8] as Uint8Array), [255, 255, 255, 255]);
  calls.length = 0;
  sky.stepBake(0, 0);
  assert.equal(sky.getDebugInfo().bakePxThisFrame, 1024 * 256);
  assert.ok(sky.getDebugInfo().layerTextures[0]);
  for (let i = 1; i < 4; i++) assert.equal(sky.getDebugInfo().layerTextures[i], fallbackLayer);
  assert.equal(sky.getDebugInfo().shadowTexture, fallbackShadow);
  for (let i = 1; i <= 200; i++) sky.stepBake(0.1, i * 0.1);
  const draws = calls.filter(c => c.name === 'drawArrays');
  assert.ok(draws.length > 0);
  assert.ok(draws.every(c => uniforms.get(c.program!)!.some(n => n === 'uCirrus' || n === 'uMix')));
  calls.length = 0;
  sky.bindSamplers(gl, gl.createProgram()!);
  const bindings = calls.filter(c => c.name === 'bindTexture' && c.args[0] === gl.TEXTURE_2D);
  assert.deepEqual(bindings.map(c => c.args[1]), [sky.getDebugInfo().layerTextures[0], fallbackLayer, fallbackLayer, fallbackLayer, fallbackShadow]);
  sky.dispose();
});

test('compact profile controls targets, noise mip allocation and precipitation instances', () => {
  for (const id of ['full', 'rail-compact'] as const) {
    const { gl, calls } = fakeGL();
    const sky = createSkyBase(gl, { profile: id, weather: 'rain' });
    const profile = sky.getProfile();
    const sizes = profile.layers.filter((_, i) => i !== 2).map(l => [l.w, l.h]).concat([[profile.shadowSize, profile.shadowSize]]);
    assert.deepEqual(calls.filter(c => c.name === 'texStorage2D').map(c => c.args.slice(3)), sizes.flatMap(size => Array(4).fill(size)));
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

test('empty enabled mask creates no targets, bakes or fades and binds only fallbacks', () => {
  const { gl, calls } = fakeGL();
  const sky = createSkyBase(gl, { profile: 'rail-compact', enabledLayers: [] });
  assert.equal(calls.filter(c => c.name === 'texStorage2D').length, 0);
  calls.length = 0;
  sky.stepBake(0.1, 0);
  sky.setSeed(99);
  sky.stepBake(0.1, 1);
  sky.stepBake(0.1, 2);
  assert.equal(calls.filter(c => c.name === 'drawArrays').length, 0);
  assert.equal(sky.isTransitioning(), false);
  assert.equal(sky.getDebugInfo().tileCount, 0);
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
  for (const [name, expected] of [['uPeriod', 3], ['uTexelRad', 0.02], ['uShadowExtentM', 6500]] as const) {
    const uploads = calls.filter(c => c.name === 'uniform1f' && uniformName(c) === name);
    assert.ok(uploads.length > 0);
    assert.ok(uploads.every(c => c.args[1] === expected));
  }
  assert.ok(calls.filter(c => c.name === 'uniform2f' && uniformName(c) === 'uElRange').every(c => c.args[1] === 0.1 && c.args[2] === 0.9));
  assert.match(SHADOW_FRAGMENT, /uv \* uShadowExtentM/);
  assert.doesNotMatch(SHADOW_FRAGMENT, /4000\.0/);
  sky.dispose();
});

test('burst and fade budgets settle fairly, style transitions converge and runtime base does not rebake forever', () => {
  const { gl, calls, uniforms } = fakeGL();
  const layers = resolveSkyProfile().layers.map(layer => ({ ...layer, w: 64, h: 32 }));
  const sky = createSkyBase(gl, { profile: { layers, shadowSize: 32, burstTiles: 5, maxFadesPerFrame: 2 }, morphTickMode: 'off' });
  sky.setRuntimeBlend(evaluateRuntimeBlend(new Date(2024, 0, 15, 12), 42));
  assert.equal(sky.isTransitioning(), true);
  sky.stepBake(0, 0);
  assert.equal(sky.getDebugInfo().bakePxThisFrame, 3 * 64 * 32 + 32 * 32);
  assert.equal(sky.isTransitioning(), true);
  calls.length = 0;
  sky.stepBake(0.1, 0.1);
  assert.equal(calls.filter(c => c.name === 'drawArrays' && !uniforms.get(c.program!)!.includes('uMix')).length, 4);
  assert.equal(calls.filter(c => c.name === 'drawArrays' && uniforms.get(c.program!)!.includes('uMix')).length, 2);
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

test('compact warm previews amortize one unit per update while cold previews fill every active layer', () => {
  const { gl } = fakeGL();
  const sky = createSkyBase(gl, { profile: 'rail-compact', morphTickMode: 'off' });
  sky.stepBake(0, 0);
  assert.equal(sky.getDebugInfo().bakePxThisFrame, sky.getProfile().layers.filter((_, i) => i !== 2).reduce((sum, l) => sum + l.w * l.h, 128 * 128));
  assert.ok(sky.getDebugInfo().layerTextures.every(Boolean));
  sky.setSeed(89);
  const sizes = sky.getProfile().layers.filter((_, i) => i !== 2).map(l => l.w * l.h).concat(128 * 128);
  for (let i = 0; i < 4; i++) {
    sky.stepBake(0.1, i);
    assert.equal(sky.getDebugInfo().bakePxThisFrame, sizes[i]);
    assert.equal(sky.isTransitioning(), true);
  }
  sky.stepBake(0.1, 6);
  assert.ok(sky.getDebugInfo().bakePxThisFrame <= 128 * 64); // One compact burst tile.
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
    && (c.args[0] as {name: string})?.name === 'uSculpt' && c.args[1] === 1));
  for (let i = 0; i < 100; i++) sky.stepBake(0.1, i * 0.1);
  assert.equal(sky.bindSamplers(gl, {} as WebGLProgram), 5);
  assert.equal(sky.getDebugInfo().layerTextures.length, 4);
  sky.dispose();
});
