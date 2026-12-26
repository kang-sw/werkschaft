import { clamp, lerp, mod, smoothstep, TAU } from './math-utils.ts';
import { blendTodState, defaultDailySeed, normalizeSeed, hashSeed, resolveArchetype, SEASONS, WEATHER_MODES, wmoToWeatherState } from './sky-presets.ts';
import type { WeatherStatePayload, RuntimeBlendFrame, TodId, SeasonId, SeasonPhase, SkyArchetypeId, RgbTuple } from './types.ts';

const TOD_ANCHORS: readonly [number, TodId][] = [
  [0, 'blue'], [5, 'blue'], [6.5, 'dawn'], [8.5, 'day'],
  [17.5, 'day'], [19, 'golden'], [20.5, 'blue'], [24, 'blue'],
];

export function buildTodAnchors(sunriseHour?: number, sunsetHour?: number): readonly [number, TodId][] {
  if (sunriseHour === undefined || sunsetHour === undefined ||
    !Number.isFinite(sunriseHour) || !Number.isFinite(sunsetHour) ||
    !(0 < sunriseHour && sunriseHour < sunsetHour && sunsetHour < 24)) return TOD_ANCHORS;
  const midday = (sunriseHour + sunsetHour) / 2;
  const anchors: [number, TodId][] = [
    [0, 'blue'], [Math.max(0, sunriseHour - 1.5), 'blue'],
    [sunriseHour, 'dawn'], [Math.min(midday, sunriseHour + 1.5), 'day'],
    [Math.max(midday, sunsetHour - 1.5), 'day'], [sunsetHour, 'golden'],
    [Math.min(24, sunsetHour + 1.5), 'blue'], [24, 'blue'],
  ];
  // Clamping can collapse the blue endpoints or the day plateau. Those
  // duplicates share a preset; retain one so every interpolation has width.
  return anchors.filter(([hour], i) => i === 0 || hour > anchors[i - 1]![0]);
}

export function evaluateTodBlend(dateOrHour: Date | number,
  sunWindow?: { sunriseHour?: number; sunsetHour?: number; utcOffsetMin?: number }) {
  const anchors = buildTodAnchors(sunWindow?.sunriseHour, sunWindow?.sunsetHour);
  const offsetMin = anchors !== TOD_ANCHORS && typeof sunWindow?.utcOffsetMin === 'number' &&
    Number.isFinite(sunWindow.utcOffsetMin) && Math.abs(sunWindow.utcOffsetMin) <= 840
    ? sunWindow.utcOffsetMin : undefined;
  const hour = mod(typeof dateOrHour === 'number' ? dateOrHour :
    offsetMin !== undefined
      ? dateOrHour.getUTCHours() + dateOrHour.getUTCMinutes() / 60 + dateOrHour.getUTCSeconds() / 3600 + dateOrHour.getUTCMilliseconds() / 3600000 + offsetMin / 60
      : dateOrHour.getHours() + dateOrHour.getMinutes() / 60 + dateOrHour.getSeconds() / 3600 + dateOrHour.getMilliseconds() / 3600000, 24);
  let i = 0;
  while (i < anchors.length - 2 && hour >= anchors[i + 1]![0]) i++;
  const [start, from] = anchors[i]!, [end, to] = anchors[i + 1]!;
  const t = smoothstep(start, end, hour);
  return { ...blendTodState(from, to, t), from, to, t, todLabel: t < 0.5 ? from : to };
}

/** UTC arithmetic on local civil dates avoids DST changing the seasonal phase. */
export function evaluateSeasonPhase(date: Date) {
  const year = date.getFullYear();
  const origin = Date.UTC(year, 0, 1);
  const daysInYear = ((Date.UTC(year + 1, 0, 1) - origin) / 86400000) as 365 | 366;
  const dayOfYear = (Date.UTC(year, date.getMonth(), date.getDate()) - origin) / 86400000 +
    (date.getHours() + date.getMinutes() / 60 + date.getSeconds() / 3600 + date.getMilliseconds() / 3600000) / 24;
  const center = (month: number) => (Date.UTC(year, month, 15) - origin) / 86400000;
  const anchors: [number, SeasonId][] = [
    [center(0), 'winter'], [center(3), 'spring'], [center(6), 'summer'], [center(9), 'autumn'],
  ];
  anchors.unshift([(Date.UTC(year - 1, 9, 15) - origin) / 86400000, 'autumn']);
  anchors.push([(Date.UTC(year + 1, 0, 15) - origin) / 86400000, 'winter']);
  let i = 0;
  while (i < anchors.length - 2 && dayOfYear >= anchors[i + 1]![0]) i++;
  const [start, from] = anchors[i]!, [end, to] = anchors[i + 1]!;
  const t = smoothstep(start, end, dayOfYear);
  return { dayOfYear: dayOfYear + 1, daysInYear, from, to, t };
}

export function evaluateSeasonBlend(date: Date) {
  return blendSeason(evaluateSeasonPhase(date));
}

function blendSeason({ dayOfYear, daysInYear, from, to, t }: ReturnType<typeof evaluateSeasonPhase>) {
  const a = SEASONS[from]!, b = SEASONS[to]!;
  const seasonLabel = t < 0.5 ? from : to;
  const seasonTintRgb = a.tint.map((c, j) => lerp(c, b.tint[j]!, t)) as RgbTuple;
  return { dayOfYear, daysInYear, seasonTintRgb, seasonTint: seasonTintRgb,
    baseSnow: lerp(a.baseSnow, b.baseSnow, t), seasonNumId: SEASONS[seasonLabel]!.numId, seasonLabel };
}

export interface EvaluatedRuntimeBlend extends RuntimeBlendFrame {
  seasonPhase: SeasonPhase;
  weatherState: WeatherStatePayload;
  seed: number;
  archetype: SkyArchetypeId;
  bloom: number;
  sunIntensity: number;
}

export function evaluateRuntimeBlend(date: Date, elapsedSec: number,
  override: WeatherStatePayload | null = null, userSeed?: number): EvaluatedRuntimeBlend {
  const src = override?.wmoCode != null ? wmoToWeatherState(override.wmoCode, override) : override;
  const weather = src?.weather ?? 'partly_cloudy';
  const baseline = WEATHER_MODES[weather] ?? WEATHER_MODES.partly_cloudy!;
  const weatherState: WeatherStatePayload = { ...baseline, weather, ...src };
  if (src?.visibilityKm !== undefined) {
    weatherState.visibilityKm = clamp(src.visibilityKm, 0.2, 50);
    weatherState.fogBoost = src.fogBoost ?? clamp(smoothstep(10, 0.6, weatherState.visibilityKm), 0, 1);
    if (src.haze === undefined) weatherState.haze = clamp(lerp(0.85, 2.2, weatherState.fogBoost), 0.2, 2.5);
  }
  const precipIntensity = src?.precipitationIntensity ?? src?.precipIntensity;
  if (precipIntensity !== undefined)
    weatherState.precipIntensity = clamp(precipIntensity, 0, 1);
  const rainIntensity = clamp(weatherState.precipIntensity ?? 0, 0, 1);
  if (weatherState.precipType === 1 && rainIntensity > 0)
    weatherState.coverage = Math.max(weatherState.coverage ?? 0, 0.84 + (0.98 - 0.84) * rainIntensity);
  let tod = evaluateTodBlend(date, { sunriseHour: src?.sunriseHour, sunsetHour: src?.sunsetHour, utcOffsetMin: src?.utcOffsetMin });
  const env = { weather, overcast: weatherState.overcast, fogBoost: weatherState.fogBoost };
  const paletteState = src?.tod !== undefined
    ? blendTodState(src.tod, src.tod, 0, env)
    : blendTodState(tod.from, tod.to, tod.t, env);
  if (src?.tod !== undefined) tod = { ...tod, todLabel: src.tod };
  const phase = evaluateSeasonPhase(date);
  const season = blendSeason(phase);
  const anchor = src?.season ?? (weather === 'snow' ? 'winter' : undefined);
  const fixedSeason = src?.season !== undefined ? SEASONS[src.season] : undefined;
  const seed = src?.seed !== undefined ? normalizeSeed(src.seed) : userSeed ?? defaultDailySeed(date);
  return { ...paletteState,
    seasonPhase: anchor ? { from: anchor, to: anchor, t: 0 } : phase,
    seasonTintRgb: fixedSeason ? [...fixedSeason.tint] : season.seasonTintRgb,
    seasonNumId: fixedSeason?.numId ?? season.seasonNumId,
    baseSnow: fixedSeason?.baseSnow ?? season.baseSnow,
    seasonLabel: src?.season ?? season.seasonLabel, todLabel: tod.todLabel,
    cloudBaseDeltaM: 18 * Math.sin(TAU * elapsedSec / 241),
    windSpeedDelta: 0.28 * Math.sin(TAU * elapsedSec / 173),
    evolutionRateScale: 1 + 0.035 * Math.sin(TAU * elapsedSec / 307),
    weatherState, seed, archetype: src?.archetype ?? 'auto',
  };
}

export function createRuntimeBlendController(initialSeed?: number) {
  let userSeed = initialSeed === undefined ? undefined : normalizeSeed(initialSeed);
  let override: WeatherStatePayload | null = null;
  return {
    applyWeatherState(payload: WeatherStatePayload | null) {
      override = payload === null ? null : payload.wmoCode != null
        ? wmoToWeatherState(payload.wmoCode, payload) : { ...payload };
    },
    setUserSeed(seed: number) { userSeed = normalizeSeed(seed); return userSeed; },
    reseed() {
      const current = evaluateRuntimeBlend(new Date(), 0, override, userSeed);
      const previous = resolveArchetype(current.seed, current.archetype, current.weatherState.weather ?? 'partly_cloudy');
      let next = normalizeSeed(hashSeed(current.seed, Date.now() ^ Math.floor(Math.random() * 0x7fffffff)));
      for (let i = 0; i < 32 && resolveArchetype(next, 'auto', current.weatherState.weather ?? 'partly_cloudy') === previous; i++)
        next = normalizeSeed(hashSeed(next, i + 17));
      userSeed = next;
      return next;
    },
    evaluate(date = new Date(), elapsedSec = 0) { return evaluateRuntimeBlend(date, elapsedSec, override, userSeed); },
  };
}
