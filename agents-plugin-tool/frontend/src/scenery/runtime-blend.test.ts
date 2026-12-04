import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createRuntimeBlendController, evaluateRuntimeBlend, evaluateSeasonBlend, evaluateTodBlend } from './runtime-blend.ts';
import { resolveArchetype, SEASONS, TOD_MODES } from './sky-presets.ts';
import type { SeasonId, TodId, WeatherStatePayload } from './types.ts';

function close(a: number, b: number, tolerance = 1e-8) {
  assert.ok(Math.abs(a - b) <= tolerance, `${a} differs from ${b}`);
}
const date = new Date(2024, 6, 15, 12);

test('every time-of-day anchor reaches its authored sun and night state', () => {
  const anchors: [number, TodId][] = [[0, 'blue'], [5, 'blue'], [6.5, 'dawn'], [8.5, 'day'],
    [17.5, 'day'], [19, 'golden'], [20.5, 'blue'], [24, 'blue']];
  for (const [hour, id] of anchors) {
    const state = evaluateTodBlend(hour), expected = TOD_MODES[id]!;
    assert.equal(state.todLabel, id);
    close(state.sunElevationDeg, expected.sunElevationDeg);
    close(state.sunAzimuthDeg, expected.sunAzimuthDeg);
    close(state.nightFactor, expected.nightFactor);
    for (const offset of [-1e-7, 1e-7]) {
      const near = evaluateTodBlend(hour + offset);
      close(near.sunElevationDeg, state.sunElevationDeg, 1e-5);
      close(near.nightFactor, state.nightFactor, 1e-6);
    }
  }
  assert.deepEqual(evaluateTodBlend(-1), evaluateTodBlend(23));
  assert.deepEqual(evaluateTodBlend(48), evaluateTodBlend(0));
  assert.deepEqual(evaluateTodBlend(new Date(2024, 0, 1, 6, 30)), evaluateTodBlend(6.5));
  close(evaluateTodBlend(5.75).nightFactor, 0.54);
  close(evaluateTodBlend(18.25).sunElevationDeg, 26);
});

test('season centers reach authored tints and snow in leap and ordinary years', () => {
  const anchors: [number, SeasonId][] = [[0, 'winter'], [3, 'spring'], [6, 'summer'], [9, 'autumn']];
  for (const year of [2024, 2025]) for (const [month, id] of anchors) {
    const state = evaluateSeasonBlend(new Date(year, month, 15));
    assert.deepEqual(state.seasonTintRgb, SEASONS[id]!.tint);
    assert.equal(state.baseSnow, SEASONS[id]!.baseSnow);
    assert.equal(state.seasonLabel, id);
    assert.equal(state.daysInYear, year === 2024 ? 366 : 365);
  }
});

test('season interpolation is continuous across every month, leap day and year rollover', () => {
  for (const year of [2024, 2025]) for (let month = 0; month < 12; month++) {
    const after = new Date(year, month, 1);
    const before = new Date(year, month, 0, 23, 59, 59, 999);
    const a = evaluateSeasonBlend(before), b = evaluateSeasonBlend(after);
    a.seasonTintRgb.forEach((c, i) => close(c, b.seasonTintRgb[i]!, 1e-8));
    close(a.baseSnow, b.baseSnow, 1e-8);
  }
  assert.equal(evaluateSeasonBlend(new Date(2024, 1, 29)).dayOfYear, 60);
  assert.equal(evaluateSeasonBlend(new Date(2024, 2, 1)).dayOfYear, 61);
  assert.equal(evaluateSeasonBlend(new Date(2025, 2, 1)).dayOfYear, 60);
  // Two civil days, including leap day, separate Feb 28 and March 1.
  const a = evaluateSeasonBlend(new Date(2024, 1, 28));
  const b = evaluateSeasonBlend(new Date(2024, 2, 1));
  assert.equal(b.dayOfYear - a.dayOfYear, 2);
});

test('weather-only overrides retain local calendar dimensions and explicit axes pin independently', () => {
  const local = evaluateRuntimeBlend(date, 12);
  const wet = evaluateRuntimeBlend(date, 12, { weather: 'rain' });
  assert.equal(wet.todLabel, local.todLabel);
  assert.equal(wet.seasonLabel, local.seasonLabel);
  assert.deepEqual(wet.seasonTintRgb, local.seasonTintRgb);
  assert.equal(wet.sunElevationDeg, local.sunElevationDeg);
  assert.equal(wet.seed, 20240715);
  assert.equal(wet.weatherState.weather, 'rain');
  const pinned = evaluateRuntimeBlend(date, 12, { tod: 'blue', season: 'winter' });
  assert.equal(pinned.nightFactor, 1);
  assert.deepEqual(pinned.seasonTintRgb, SEASONS.winter!.tint);
  assert.equal(pinned.baseSnow, 0.68);
  assert.equal(evaluateRuntimeBlend(date, 0, { wmoCode: 95 }).weatherState.weather, 'thunderstorm');
});

test('applyWeatherState fully replaces previous overrides, copies input and null resets', () => {
  const controller = createRuntimeBlendController(77);
  const payload: WeatherStatePayload = { weather: 'snow', tod: 'blue', season: 'winter', seed: 99, coverage: 0.9 };
  controller.applyWeatherState(payload);
  payload.seed = 123;
  assert.equal(controller.evaluate(date).seed, 99);
  controller.applyWeatherState({ weather: 'rain' });
  assert.deepEqual(controller.evaluate(date), evaluateRuntimeBlend(date, 0, { weather: 'rain' }, 77));
  controller.applyWeatherState(null);
  assert.deepEqual(controller.evaluate(date), evaluateRuntimeBlend(date, 0, null, 77));
});

test('daily seeds follow civil dates, user seeds persist and explicit override seeds take priority', () => {
  const controller = createRuntimeBlendController();
  assert.equal(controller.evaluate(new Date(2024, 11, 31, 23, 59)).seed, 20241231);
  assert.equal(controller.evaluate(new Date(2025, 0, 1)).seed, 20250101);
  assert.equal(controller.setUserSeed(-42.8), 42);
  assert.equal(controller.evaluate(date).seed, 42);
  assert.equal(controller.evaluate(new Date(2025, 0, 1)).seed, 42);
  controller.applyWeatherState({ seed: 0 });
  assert.equal(controller.evaluate(date).seed, 1);
  controller.applyWeatherState(null);
  assert.equal(controller.evaluate(date).seed, 42);
});

test('reseed persists a valid seed and changes automatic archetype while preserving weather', (t) => {
  t.mock.method(Date, 'now', () => 1735689600000);
  t.mock.method(Math, 'random', () => 0.25);
  const controller = createRuntimeBlendController(42);
  controller.applyWeatherState({ weather: 'rain' });
  const before = controller.evaluate(date);
  const seed = controller.reseed();
  const after = controller.evaluate(date);
  assert.ok(Number.isInteger(seed) && seed > 0 && seed < 2147483647);
  assert.notEqual(seed, before.seed);
  assert.equal(after.seed, seed);
  assert.equal(controller.evaluate(new Date(2025, 0, 1)).seed, seed);
  assert.equal(after.weatherState.weather, 'rain');
  assert.notEqual(resolveArchetype(seed, 'auto', 'rain'), resolveArchetype(before.seed, 'auto', 'rain'));
});

test('explicit seed masks reseed until reset or replacement reveals the retained user seed', (t) => {
  t.mock.method(Date, 'now', () => 1735689600000);
  t.mock.method(Math, 'random', () => 0.25);
  const controller = createRuntimeBlendController(42);
  controller.applyWeatherState({ seed: 99, weather: 'rain' });
  const retained = controller.reseed();
  assert.notEqual(retained, 99);
  assert.equal(controller.evaluate(date).seed, 99);
  controller.applyWeatherState(null);
  assert.equal(controller.evaluate(date).seed, retained);
  controller.applyWeatherState({ seed: 123, weather: 'snow' });
  assert.equal(controller.evaluate(date).seed, 123);
  controller.applyWeatherState({ weather: 'rain' });
  assert.equal(controller.evaluate(date).seed, retained);
});

test('midnight minute wrap has no palette or atmosphere discontinuity', () => {
  const before = evaluateRuntimeBlend(new Date(2024, 11, 31, 23, 59), 0);
  const after = evaluateRuntimeBlend(new Date(2025, 0, 1, 0, 0), 0);
  assert.deepEqual(before.palette, after.palette);
  close(before.sunElevationDeg, after.sunElevationDeg);
  before.seasonTintRgb.forEach((c, i) => close(c, after.seasonTintRgb[i]!, 1e-4));
  close(before.baseSnow, after.baseSnow, 1e-4);
});
