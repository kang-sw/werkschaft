import test from 'node:test';
import assert from 'node:assert/strict';
import { createSkyBase } from './sky-base.ts';
import { evaluateRuntimeBlend } from './runtime-blend.ts';
import type { SkyBaseGroundView } from './types.ts';

function fakeGL() {
  const enums = new Map<string, number>();
  const listeners = new Map<string, EventListener>();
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
      if (key === 'isContextLost' || key === 'isEnabled') return () => false;
      if (key === 'getParameter') return (p: number) =>
        p === enums.get('VIEWPORT') || p === enums.get('SCISSOR_BOX') ? [0, 0, 800, 600] :
        p === enums.get('COLOR_WRITEMASK') ? [true, true, true, true] : 0;
      if (key === 'getProgramParameter') return (_p: unknown, k: number) => k === enums.get('ACTIVE_UNIFORMS') ? 0 : true;
      if (key === 'getShaderParameter') return () => true;
      if (key === 'checkFramebufferStatus') return () => enums.get('FRAMEBUFFER_COMPLETE');
      if (key.startsWith('create')) return () => ({});
      if (key === 'getUniformLocation') return () => null;
      return () => undefined;
    },
  });
  // Populate the comparison constant before the first framebuffer check.
  void gl.FRAMEBUFFER_COMPLETE;
  return { gl, listeners };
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
