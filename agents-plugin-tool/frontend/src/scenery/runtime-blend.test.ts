import { test } from 'node:test';
import assert from 'node:assert/strict';
import { buildTodAnchors, createRuntimeBlendController, evaluateRuntimeBlend, evaluateSeasonBlend, evaluateTodBlend } from './runtime-blend.ts';
import { resolveArchetype, SEASONS, TOD_MODES, wmoToWeatherState } from './sky-presets.ts';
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

test('rain coverage follows intensity floor while non-rain coverage stays untouched', () => {
  for (const [coverage, precipIntensity] of [[0.20, 0.38], [0.50, 0.86], [0.50, 1.0]] as const) {
    const state = evaluateRuntimeBlend(date, 0, { precipType: 1, precipIntensity, coverage }).weatherState;
    const floor = 0.84 + (0.98 - 0.84) * precipIntensity;
    assert.ok(state.coverage! >= floor);
  }
  assert.equal(evaluateRuntimeBlend(date, 0, { precipType: 1, precipIntensity: 0.38, coverage: 1.0 }).weatherState.coverage, 1.0);
  assert.equal(evaluateRuntimeBlend(date, 0, { precipType: 0, precipIntensity: 0.86, coverage: 0.50 }).weatherState.coverage, 0.50);
  assert.equal(evaluateRuntimeBlend(date, 0, { precipType: 2, precipIntensity: 0.86, coverage: 0.50 }).weatherState.coverage, 0.50);
  assert.equal(evaluateRuntimeBlend(date, 0, { precipType: 1, precipIntensity: 0, coverage: 0.50 }).weatherState.coverage, 0.50);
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

function closeSolar(a: ReturnType<typeof evaluateTodBlend>, b: ReturnType<typeof evaluateTodBlend>, tolerance = 1e-5) {
  close(a.sunElevationDeg, b.sunElevationDeg, tolerance);
  close(a.nightFactor, b.nightFactor, tolerance);
  for (const key of ['zenith', 'horizon', 'sunColor'] as const)
    a.palette[key].forEach((c, i) => close(c, b.palette[key][i]!, tolerance));
}

test('astronomical anchors shift winter and summer lighting and interpolate palettes continuously', () => {
  for (const [sunriseHour, sunsetHour] of [[8.5, 16], [4.5, 21], [11.5, 12.5], [0.5, 23.5]] as const) {
    const window = { sunriseHour, sunsetHour };
    const anchors = buildTodAnchors(sunriseHour, sunsetHour);
    anchors.forEach(([hour, id], i) => {
      if (i) assert.ok(hour > anchors[i - 1]![0]);
      const state = evaluateTodBlend(hour, window);
      close(state.sunElevationDeg, TOD_MODES[id]!.sunElevationDeg);
      assert.equal(state.todLabel, id);
      for (const offset of [-1e-7, 1e-7]) closeSolar(evaluateTodBlend(hour + offset, window), state);
      if (i && id !== anchors[i - 1]![1]) {
        const mid = evaluateTodBlend((hour + anchors[i - 1]![0]) / 2, window);
        close(mid.t, 0.5);
        assert.notDeepEqual(mid.palette, state.palette);
        assert.notDeepEqual(mid.palette, evaluateTodBlend(anchors[i - 1]![0], window).palette);
      }
    });
    assert.deepEqual(evaluateTodBlend(0, window), evaluateTodBlend(24, window));
    for (const hour of [23.999, 0.001]) closeSolar(evaluateTodBlend(hour, window), evaluateTodBlend(0, window), 0.001);
    for (let minute = 0; minute <= 1440; minute++) {
      const state = evaluateTodBlend(minute / 60, window);
      for (const value of [state.t, state.sunElevationDeg, state.nightFactor, ...Object.values(state.palette).flat()])
        assert.ok(Number.isFinite(value));
    }
    const sunrise = new Date(2024, 0, 15, Math.floor(sunriseHour), (sunriseHour % 1) * 60);
    const runtime = evaluateRuntimeBlend(sunrise, 0, window);
    close(runtime.sunElevationDeg, TOD_MODES.dawn!.sunElevationDeg);
    assert.equal(runtime.todLabel, 'dawn');
  }
  const winter = { sunriseHour: 8.5, sunsetHour: 16 }, summer = { sunriseHour: 4.5, sunsetHour: 21 };
  for (const hour of [6, 8.5, 16, 19, 21])
    assert.notDeepEqual(evaluateTodBlend(hour, winter).palette, evaluateTodBlend(hour, summer).palette);
});

test('partial, non-finite, inverted and out-of-range sun windows exactly retain fixed anchors', () => {
  const invalid: [number | undefined, number | undefined][] = [
    [undefined, undefined], [8, undefined], [undefined, 16], [NaN, 16], [8, NaN],
    [Infinity, 16], [8, Infinity], [-Infinity, 16], [8, -Infinity],
    [0, 16], [-1, 16], [24, 23], [25, 23], [8, 0], [8, -1], [8, 24], [8, 25], [16, 8], [12, 12],
  ];
  for (const [sunriseHour, sunsetHour] of invalid) {
    assert.deepEqual(buildTodAnchors(sunriseHour, sunsetHour), buildTodAnchors());
    for (const hour of [0, 5, 5.75, 6.5, 8.5, 12, 17.5, 18.25, 19, 20.5, 23.999, 24])
      assert.deepEqual(evaluateTodBlend(hour, { sunriseHour, sunsetHour }), evaluateTodBlend(hour));
  }
});

test('WMO conversion preserves astronomy, explicit tod wins and reset restores fixed anchors and reseeded seed', () => {
  const window = { sunriseHour: 11.5, sunsetHour: 12.5 };
  const payload = wmoToWeatherState(3, window);
  assert.equal(payload.sunriseHour, window.sunriseHour);
  assert.equal(payload.sunsetHour, window.sunsetHour);
  for (const tod of ['blue', 'dawn', 'day', 'golden'] as const) {
    const pinned = evaluateRuntimeBlend(date, 0, { ...payload, tod });
    const fixed = evaluateRuntimeBlend(date, 0, { wmoCode: 3, tod });
    assert.deepEqual(pinned.palette, fixed.palette);
    assert.equal(pinned.sunElevationDeg, fixed.sunElevationDeg);
    assert.equal(pinned.todLabel, tod);
  }
  const controller = createRuntimeBlendController(42);
  controller.applyWeatherState(payload);
  const seed = controller.reseed();
  const morning = new Date(2024, 6, 15, 8, 30);
  assert.notEqual(controller.evaluate(morning).sunElevationDeg, evaluateRuntimeBlend(morning, 0).sunElevationDeg);
  controller.applyWeatherState(null);
  assert.deepEqual(controller.evaluate(morning), evaluateRuntimeBlend(morning, 0, null, seed));
  assert.equal(controller.evaluate(morning).weatherState.sunriseHour, undefined);
  assert.equal(controller.evaluate(morning).weatherState.sunsetHour, undefined);
  assert.equal(controller.evaluate(morning).weatherState.utcOffsetMin, undefined);
});

test('utcOffsetMin aligns Date evaluation with provider location timezone and wraps continuously', () => {
  const seoul = { sunriseHour: 5, sunsetHour: 19, utcOffsetMin: 540 };
  // 12:00 UTC is 21:00 Seoul (+09:00) — past 20:30 blue onset even when host is UTC.
  const nightInSeoul = evaluateRuntimeBlend(new Date('2026-12-05T12:00:00Z'), 0, seoul);
  assert.equal(nightInSeoul.todLabel, 'blue');
  close(nightInSeoul.nightFactor, 1);
  // 20:00 UTC is 05:00 Seoul (+09:00) — exact dawn peak.
  const dawnInSeoul = evaluateRuntimeBlend(new Date('2026-12-05T20:00:00Z'), 0, seoul);
  assert.equal(dawnInSeoul.todLabel, 'dawn');
  close(dawnInSeoul.sunElevationDeg, TOD_MODES.dawn!.sunElevationDeg);
  // 03:00 UTC is 12:00 Seoul (+09:00) — midday plateau.
  const dayInSeoul = evaluateRuntimeBlend(new Date('2026-12-05T03:00:00Z'), 0, seoul);
  assert.equal(dayInSeoul.todLabel, 'day');
  close(dayInSeoul.nightFactor, 0);
  // Continuous wrap across Seoul midnight (14:59:59Z -> 15:00:01Z).
  const beforeMid = evaluateTodBlend(new Date('2026-12-05T14:59:59Z'), seoul);
  const afterMid = evaluateTodBlend(new Date('2026-12-05T15:00:01Z'), seoul);
  closeSolar(beforeMid, afterMid, 1e-3);
  // Negative offset: 00:00 UTC is 19:00 New York (-05:00) — exact golden peak.
  const nyGolden = evaluateRuntimeBlend(new Date('2026-12-05T00:00:00Z'), 0, { sunriseHour: 6, sunsetHour: 19, utcOffsetMin: -300 });
  assert.equal(nyGolden.todLabel, 'golden');
  close(nyGolden.sunElevationDeg, TOD_MODES.golden!.sunElevationDeg);
});
