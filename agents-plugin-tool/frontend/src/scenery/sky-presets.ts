import { clamp, finite, lerp, smoothstep, DEG, TAU, mulberry32 } from './math-utils.ts';
import { LAYERS } from './sky-shaders.ts';
import type { SkyPalette, RgbTuple, Vec3, WeatherModeId, WeatherStatePayload } from './types.ts';

export interface SkyPreset extends SkyPalette {
 label: string; sunElev: number; sunAz: number; windSpeed: number; windAngle: number;
 coverage: number; base: number; haze: number; puffRadius: number; aspect: number;
 heroAmp: number; localAmp: number; viewSigma: number; lightSigma: number;
 shadowSigma: number; hazePerM: number; silver: number; shafts: number; cirrus: number;
 bank: number; mist: number; veil: number; nearSun: number;
}
export interface WeatherBaseline {
 id: string; label: string; preset: string; coverage: number; cloudBaseM: number;
 windSpeed: number; windAngleDeg: number; haze: number; overcast: number;
 fogBoost: number; wetness: number; snowCover: number; precipType: 0 | 1 | 2;
 precipIntensity: number; visibilityKm: number;
}
export interface SeasonDefinition { id: string; numId: number; label: string; tint: RgbTuple; baseSnow: number }
export interface TodDefinition { id: string; label: string; basePreset: string; sunElevationDeg: number; sunAzimuthDeg: number; nightFactor: number }
export interface PaletteEnvironment { weather?: string; tod?: string; season?: string; nightFactor: number; overcast?: number; fogBoost?: number }
interface PuffLayer { fs: number; seed: number[]; slice: number; cov: number; rings: [number, number, number, number][]; ringData?: Float32Array }
export const SKY_STYLES: Readonly<Record<string, { id: string; label: string; weights: Vec3 }>> = Object.freeze({
  realistic: { id: 'realistic', label: '실사', weights: [1, 0, 0] },
  dramatic: { id: 'dramatic', label: '드라마틱', weights: [0, 1, 0] },
  painterly: { id: 'painterly', label: '회화풍', weights: [0, 0, 1] },
});

export const SKY_ARCHETYPES: Readonly<Record<string, { id: string; label: string }>> = Object.freeze({
  auto: { id: 'auto', label: '자동(시드)' },
  close_overhang: { id: 'close_overhang', label: '머리 위 구름언덕' },
  mid_sky_towers: { id: 'mid_sky_towers', label: '중상층 뭉게운' },
  mega_anvil: { id: 'mega_anvil', label: '겹겹 구름층' },
  cumulus_street: { id: 'cumulus_street', label: '중앙 구름길' },
  billowing_wall: { id: 'billowing_wall', label: '광폭 뭉게벽' },
  sky_sea_deck: { id: 'sky_sea_deck', label: '구름 바다' },
  flanking_drama: { id: 'flanking_drama', label: '비대칭 구름둔덕' },
  high_cirrus_scattered: { id: 'high_cirrus_scattered', label: '상층 권운' },
  alpine_lenticular: { id: 'alpine_lenticular', label: '산악 렌즈운' },
});

export const CONCRETE_ARCHETYPES = Object.freeze([
  'close_overhang',
  'mid_sky_towers',
  'mega_anvil',
  'cumulus_street',
  'billowing_wall',
  'sky_sea_deck',
  'flanking_drama',
  'high_cirrus_scattered',
  'alpine_lenticular',
]);

export const WEATHER_ARCHETYPE_POOLS: Readonly<Record<string, readonly string[]>> = Object.freeze({
  clear: ['mid_sky_towers', 'high_cirrus_scattered', 'alpine_lenticular', 'cumulus_street', 'flanking_drama'],
  partly_cloudy: CONCRETE_ARCHETYPES,
  overcast: ['close_overhang', 'sky_sea_deck', 'billowing_wall', 'mega_anvil', 'cumulus_street'],
  fog: ['sky_sea_deck', 'high_cirrus_scattered', 'alpine_lenticular', 'billowing_wall'],
  rain: ['close_overhang', 'billowing_wall', 'sky_sea_deck', 'mega_anvil', 'flanking_drama'],
  thunderstorm: ['close_overhang', 'mega_anvil', 'billowing_wall', 'flanking_drama'],
  snow: ['sky_sea_deck', 'billowing_wall', 'alpine_lenticular', 'cumulus_street'],
});

export function defaultDailySeed(date = new Date()) {
  const y = date.getFullYear();
  const m = date.getMonth() + 1;
  const d = date.getDate();
  return y * 10000 + m * 100 + d;
}

export function normalizeSeed(value: unknown) {
  const n = Math.trunc(Number(value));
  if (!Number.isFinite(n)) return defaultDailySeed();
  const u = (Math.abs(n) >>> 0) % 2147483647;
  return u === 0 ? 1 : u;
}

export function hashSeed(seed: number, salt = 0) {
  let h = ((seed >>> 0) ^ (salt >>> 0) ^ 0x9e3779b9) >>> 0;
  h = Math.imul(h ^ (h >>> 16), 0x85ebca6b) >>> 0;
  h = Math.imul(h ^ (h >>> 13), 0xc2b2ae35) >>> 0;
  return (h ^ (h >>> 16)) >>> 0;
}

export function weatherSalt(weather: string) {
  let h = 2166136261 >>> 0;
  const s = String(weather || 'partly_cloudy');
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i);
    h = Math.imul(h, 16777619) >>> 0;
  }
  return h;
}

export function resolveArchetype(seed: number, archetype: string, weather: string) {
  if (typeof archetype === 'string' && archetype !== 'auto' && SKY_ARCHETYPES[archetype]) {
    return archetype;
  }
  const pool = WEATHER_ARCHETYPE_POOLS[weather] || CONCRETE_ARCHETYPES;
  const idx = hashSeed(seed, weatherSalt(weather)) % pool.length;
  return pool[idx]!;
}

export function seedOffsetsFor(seed: number) {
  const rng = mulberry32(hashSeed(seed, 0x51f15e));
  return {
    uv: [rng(), rng(), rng()],
    azPhase: rng() * TAU,
    macroPhase: [rng() * 14.0 - 7.0, rng() * 14.0 - 7.0],
    puff2: [Math.round((rng() - 0.5) * 9000), Math.round((rng() - 0.5) * 9000)],
    puff3: [Math.round((rng() - 0.5) * 9000), Math.round((rng() - 0.5) * 9000)],
  };
}

export function archetypeTraits(resolvedArch: string, coverage: number, weather: string) {
  const cov = clamp(coverage, 0, 1);
  let coalesce = smoothstep(0.40, 0.94, cov);
  let deckBoost = 0.0;
  let cirrusBoost = 1.0;
  let bankScale = 1.0;
  if (resolvedArch === 'close_overhang') {
    deckBoost = 0.10;
    cirrusBoost = 1.12;
    bankScale = 0.75;
  } else if (resolvedArch === 'mid_sky_towers') {
    cirrusBoost = 1.25;
    bankScale = 0.55;
  } else if (resolvedArch === 'sky_sea_deck') {
    deckBoost = 0.72;
    coalesce = clamp(coalesce + 0.24, 0, 1);
    bankScale = 1.25;
  } else if (resolvedArch === 'billowing_wall') {
    deckBoost = 0.34;
    coalesce = clamp(coalesce + 0.16, 0, 1);
    bankScale = 1.20;
  } else if (resolvedArch === 'mega_anvil') {
    deckBoost = 0.14;
    cirrusBoost = 1.15;
    bankScale = 0.92;
  } else if (resolvedArch === 'cumulus_street') {
    deckBoost = 0.12;
    cirrusBoost = 0.95;
    bankScale = 0.85;
  } else if (resolvedArch === 'flanking_drama') {
    deckBoost = 0.08;
    cirrusBoost = 1.05;
    bankScale = 0.78;
  } else if (resolvedArch === 'high_cirrus_scattered') {
    deckBoost = 0.0;
    cirrusBoost = 2.15;
    bankScale = 0.48;
  } else if (resolvedArch === 'alpine_lenticular') {
    deckBoost = 0.06;
    cirrusBoost = 1.32;
    bankScale = 0.58;
  }
  if (weather === 'overcast' || weather === 'rain' || weather === 'thunderstorm') {
    coalesce = clamp(coalesce + 0.22, 0, 1);
    deckBoost = Math.max(deckBoost, 0.42);
  } else if (weather === 'snow') {
    coalesce = clamp(coalesce + 0.18, 0, 1);
    deckBoost = Math.max(deckBoost, 0.38);
  }
  return { deckBoost, coalesce, cirrusBoost, bankScale };
}

export const WEATHER_MODES: Readonly<Record<string, WeatherBaseline>> = Object.freeze({
  clear: {
    id: 'clear', label: '맑음', preset: 'summer',
    coverage: 0.16, cloudBaseM: 1550, windSpeed: 4.5, windAngleDeg: 58, haze: 0.78,
    overcast: 0.0, fogBoost: 0.0, wetness: 0.0, snowCover: 0.0,
    precipType: 0, precipIntensity: 0.0, visibilityKm: 32,
  },
  partly_cloudy: {
    id: 'partly_cloudy', label: '구름 조금', preset: 'summer',
    coverage: 0.38, cloudBaseM: 1250, windSpeed: 7.5, windAngleDeg: 64, haze: 1.0,
    overcast: 0.0, fogBoost: 0.0, wetness: 0.0, snowCover: 0.0,
    precipType: 0, precipIntensity: 0.0, visibilityKm: 20,
  },
  overcast: {
    id: 'overcast', label: '흐림', preset: 'storm',
    coverage: 0.88, cloudBaseM: 940, windSpeed: 8.5, windAngleDeg: 52, haze: 1.32,
    overcast: 0.86, fogBoost: 0.14, wetness: 0.14, snowCover: 0.0,
    precipType: 0, precipIntensity: 0.0, visibilityKm: 9.0,
  },
  fog: {
    id: 'fog', label: '안개', preset: 'breeze',
    coverage: 0.62, cloudBaseM: 860, windSpeed: 2.4, windAngleDeg: 40, haze: 1.85,
    overcast: 0.62, fogBoost: 0.92, wetness: 0.36, snowCover: 0.0,
    precipType: 0, precipIntensity: 0.0, visibilityKm: 0.8,
  },
  rain: {
    id: 'rain', label: '비', preset: 'storm',
    coverage: 0.92, cloudBaseM: 820, windSpeed: 12.5, windAngleDeg: 56, haze: 1.30,
    overcast: 0.90, fogBoost: 0.16, wetness: 0.92, snowCover: 0.0,
    precipType: 1, precipIntensity: 0.86, visibilityKm: 4.2,
  },
  thunderstorm: {
    id: 'thunderstorm', label: '뇌우', preset: 'storm',
    coverage: 0.96, cloudBaseM: 760, windSpeed: 22.0, windAngleDeg: 46, haze: 1.42,
    overcast: 0.96, fogBoost: 0.22, wetness: 1.0, snowCover: 0.0,
    precipType: 1, precipIntensity: 1.0, visibilityKm: 2.4,
  },
  snow: {
    id: 'snow', label: '눈', preset: 'storm',
    coverage: 0.88, cloudBaseM: 880, windSpeed: 6.2, windAngleDeg: 62, haze: 1.28,
    overcast: 0.80, fogBoost: 0.20, wetness: 0.12, snowCover: 0.82,
    precipType: 2, precipIntensity: 0.92, visibilityKm: 3.0,
  },
});

export const SEASONS: Readonly<Record<string, SeasonDefinition>> = Object.freeze({
  spring: { id: 'spring', numId: 0, label: '봄', tint: [0.95, 1.13, 0.86], baseSnow: 0.0 },
  summer: { id: 'summer', numId: 1, label: '여름', tint: [1.0, 1.0, 1.0], baseSnow: 0.0 },
  autumn: { id: 'autumn', numId: 2, label: '가을', tint: [1.26, 0.88, 0.58], baseSnow: 0.0 },
  winter: { id: 'winter', numId: 3, label: '겨울', tint: [0.88, 0.91, 0.95], baseSnow: 0.68 },
});

export const TOD_MODES: Readonly<Record<string, TodDefinition>> = Object.freeze({
  dawn: { id: 'dawn', label: '새벽', basePreset: 'alpine-dawn', sunElevationDeg: 11, sunAzimuthDeg: 62, nightFactor: 0.08 },
  day: { id: 'day', label: '낮', basePreset: 'summer', sunElevationDeg: 44, sunAzimuthDeg: -48, nightFactor: 0.0 },
  golden: { id: 'golden', label: '노을', basePreset: 'sunset', sunElevationDeg: 8, sunAzimuthDeg: -22, nightFactor: 0.04 },
  blue: { id: 'blue', label: '밤', basePreset: 'blue', sunElevationDeg: 24, sunAzimuthDeg: -26, nightFactor: 1.0 },
});

// WMO Weather Interpretation Code (WMO 4677 / Open-Meteo) -> unified WeatherState payload.
export function wmoToWeatherState(wmoCode: number, overrides: WeatherStatePayload = {}): WeatherStatePayload {
  const code = Number(wmoCode);
  let weather: WeatherModeId = 'partly_cloudy';
  let precipitationIntensity;
  let coverage;
  if (code === 0) {
    weather = 'clear';
  } else if (code === 1 || code === 2) {
    weather = 'partly_cloudy';
    coverage = code === 1 ? 0.24 : 0.42;
  } else if (code === 3) {
    weather = 'overcast';
  } else if (code === 45 || code === 48) {
    weather = 'fog';
  } else if ([51, 53, 55, 56, 57].includes(code)) {
    weather = 'rain';
    precipitationIntensity = code === 51 ? 0.38 : code === 53 ? 0.50 : 0.62;
  } else if ([61, 63, 65, 66, 67, 80, 81, 82].includes(code)) {
    weather = 'rain';
    precipitationIntensity = [61, 80].includes(code) ? 0.56 : [65, 67, 82].includes(code) ? 0.96 : 0.80;
  } else if ([71, 73, 75, 77, 85, 86].includes(code)) {
    weather = 'snow';
    precipitationIntensity = [71, 77, 85].includes(code) ? 0.58 : [75, 86].includes(code) ? 1.0 : 0.84;
  } else if ([95, 96, 99].includes(code)) {
    weather = 'thunderstorm';
    precipitationIntensity = code === 95 ? 0.92 : 1.0;
  }
  const out: WeatherStatePayload = { weather, wmoCode: Number.isFinite(code) ? code : 2 };
  if (coverage !== undefined) out.coverage = coverage;
  if (precipitationIntensity !== undefined) out.precipitationIntensity = precipitationIntensity;
  if (overrides && typeof overrides === 'object') Object.assign(out, overrides);
  return out;
}

// Ground-agnostic atmospheric presets (linear HDR palettes + optical coefficients).
// Cloud hero formations are generated dynamically by buildSeededComposition() from (seed, archetype, coverage).
export const PRESET_DATA: Record<string, SkyPreset> = {
  summer: {
    label: '여름 뭉게구름',
    sunElev: 44, sunAz: -48, windSpeed: 7.5, windAngle: 64, coverage: 0.34, base: 1250, haze: 1.0,
    exposure: 0.76, fogDensity: 0.000095,
    puffRadius: 700, aspect: 0.95, heroAmp: 900, localAmp: 420,
    viewSigma: 0.016, lightSigma: 0.0045, shadowSigma: 0.0052, hazePerM: 1 / 52000,
    zenith: [0.012, 0.082, 0.44], mid: [0.048, 0.26, 0.82], horizon: [0.54, 0.76, 0.96],
    hazeColor: [0.58, 0.77, 0.96],
    cloudSun: [2.50, 2.38, 2.14], ambTop: [0.40, 0.54, 0.94], ambBottom: [0.15, 0.18, 0.42],
    bounce: [0.07, 0.14, 0.18], sunGlow: [1.55, 1.45, 1.25], sunDisk: 24,
    silver: 0.95, shafts: 0.0, cirrus: 0.48, bank: 0.78, mist: 0.16, veil: 0.26, nearSun: 0.85,
    sunColor: [5.4, 5.1, 4.6], ambientSky: [0.34, 0.49, 0.82],
  },
  sunset: {
    label: '노을 석양',
    sunElev: 8, sunAz: -22, windSpeed: 5.5, windAngle: 72, coverage: 0.36, base: 1300, haze: 1.15,
    exposure: 0.82, fogDensity: 0.000125,
    puffRadius: 680, aspect: 0.95, heroAmp: 850, localAmp: 400,
    viewSigma: 0.016, lightSigma: 0.0045, shadowSigma: 0.0052, hazePerM: 1 / 40000,
    zenith: [0.022, 0.032, 0.13], mid: [0.30, 0.11, 0.23], horizon: [1.32, 0.55, 0.22],
    hazeColor: [1.05, 0.52, 0.27],
    cloudSun: [3.05, 1.44, 0.48], ambTop: [0.34, 0.22, 0.46], ambBottom: [0.18, 0.10, 0.26],
    bounce: [0.16, 0.11, 0.16], sunGlow: [2.5, 1.25, 0.44], sunDisk: 22,
    silver: 1.25, shafts: 0.16, cirrus: 0.58, bank: 0.92, mist: 0.26, veil: 0.22, nearSun: 0.44,
    sunColor: [6.8, 3.3, 1.35], ambientSky: [0.34, 0.25, 0.40],
  },
  breeze: {
    label: '오후 산들바람',
    sunElev: 54, sunAz: 56, windSpeed: 12.5, windAngle: 76, coverage: 0.48, base: 1150, haze: 0.9,
    exposure: 0.78, fogDensity: 0.000085,
    puffRadius: 640, aspect: 1.0, heroAmp: 600, localAmp: 400,
    viewSigma: 0.016, lightSigma: 0.0045, shadowSigma: 0.0052, hazePerM: 1 / 56000,
    zenith: [0.020, 0.13, 0.54], mid: [0.07, 0.35, 0.90], horizon: [0.58, 0.82, 0.98],
    hazeColor: [0.62, 0.81, 0.98],
    cloudSun: [2.58, 2.52, 2.40], ambTop: [0.46, 0.60, 0.96], ambBottom: [0.21, 0.27, 0.52],
    bounce: [0.08, 0.15, 0.22], sunGlow: [1.45, 1.40, 1.30], sunDisk: 24,
    silver: 0.90, shafts: 0.0, cirrus: 0.36, bank: 0.55, mist: 0.14, veil: 0.0, nearSun: 0.95,
    sunColor: [5.5, 5.3, 4.9], ambientSky: [0.38, 0.55, 0.86],
  },
  storm: {
    label: '소나기 전',
    sunElev: 26, sunAz: -34, windSpeed: 16.0, windAngle: 44, coverage: 0.58, base: 960, haze: 1.35,
    exposure: 0.72, fogDensity: 0.000145,
    puffRadius: 760, aspect: 1.05, heroAmp: 1100, localAmp: 440,
    viewSigma: 0.018, lightSigma: 0.0068, shadowSigma: 0.0060, hazePerM: 1 / 30000,
    zenith: [0.025, 0.042, 0.125], mid: [0.08, 0.13, 0.26], horizon: [0.35, 0.42, 0.54],
    hazeColor: [0.32, 0.39, 0.51],
    cloudSun: [1.52, 1.50, 1.50], ambTop: [0.18, 0.24, 0.42], ambBottom: [0.036, 0.052, 0.14],
    bounce: [0.03, 0.05, 0.09], sunGlow: [1.55, 1.48, 1.40], sunDisk: 16,
    silver: 0.78, shafts: 0.22, cirrus: 0.22, bank: 0.95, mist: 0.32, veil: 0.0, nearSun: 0.40,
    sunColor: [4.2, 4.1, 3.9], ambientSky: [0.19, 0.24, 0.38],
  },
  'alpine-dawn': {
    label: '알프스 여명',
    sunElev: 12, sunAz: 62, windSpeed: 4.5, windAngle: -54, coverage: 0.28, base: 1450, haze: 1.1,
    exposure: 0.84, fogDensity: 0.000118,
    puffRadius: 650, aspect: 0.88, heroAmp: 760, localAmp: 360,
    viewSigma: 0.015, lightSigma: 0.0042, shadowSigma: 0.0046, hazePerM: 1 / 44000,
    zenith: [0.018, 0.042, 0.17], mid: [0.16, 0.15, 0.34], horizon: [1.05, 0.62, 0.46],
    hazeColor: [0.76, 0.58, 0.56],
    cloudSun: [2.85, 1.82, 1.18], ambTop: [0.30, 0.34, 0.62], ambBottom: [0.14, 0.13, 0.30],
    bounce: [0.11, 0.10, 0.16], sunGlow: [2.25, 1.48, 0.92], sunDisk: 20,
    silver: 1.15, shafts: 0.12, cirrus: 0.72, bank: 0.62, mist: 0.24, veil: 0.34, nearSun: 0.55,
    sunColor: [6.2, 4.1, 2.65], ambientSky: [0.28, 0.33, 0.54],
  },
  blue: {
    label: '블루아워 · 밤',
    sunElev: 24, sunAz: -26, windSpeed: 4.5, windAngle: 58, coverage: 0.30, base: 1400, haze: 1.05,
    exposure: 0.92, fogDensity: 0.000125,
    puffRadius: 680, aspect: 0.92, heroAmp: 820, localAmp: 380,
    viewSigma: 0.015, lightSigma: 0.0044, shadowSigma: 0.0050, hazePerM: 1 / 46000,
    zenith: [0.0035, 0.010, 0.044], mid: [0.012, 0.032, 0.105], horizon: [0.055, 0.095, 0.215],
    hazeColor: [0.052, 0.088, 0.185],
    cloudSun: [0.22, 0.32, 0.56], ambTop: [0.055, 0.090, 0.195], ambBottom: [0.016, 0.026, 0.068],
    bounce: [0.012, 0.022, 0.042], sunGlow: [0.24, 0.34, 0.58], sunDisk: 3.2,
    silver: 0.68, shafts: 0.0, cirrus: 0.42, bank: 0.58, mist: 0.24, veil: 0.18, nearSun: 0.55,
    sunColor: [0.68, 0.92, 1.48], ambientSky: [0.075, 0.125, 0.255],
  },
};

export const SKY_PRESETS = Object.fromEntries(Object.entries(PRESET_DATA)
  .filter(([id]) => id !== 'blue')
  .map(([id, P]) => [id, {
    id, label: P.label,
    sunElevationDeg: P.sunElev, sunAzimuthDeg: P.sunAz,
    windSpeed: P.windSpeed, windAngleDeg: P.windAngle,
    coverage: P.coverage, cloudBaseM: P.base, haze: P.haze,
  }]));

export const PUFF_LAYERS: Record<string, PuffLayer> = {
  2: {
    fs: 1, seed: [0, 0], slice: 0.83, cov: 1.05,
    rings: [[4400, 11000, 8000, 2200], [11000, 18000, 14000, 2400], [18000, 29000, 21500, 6200]],
  },
  3: {
    fs: 2, seed: [1700, 2900], slice: 0.29, cov: 0.72,
    rings: [[1600, 3800, 2500, 900], [3800, 7400, 5000, 1800]],
  },
};
for (const [index, cfg] of Object.entries(PUFF_LAYERS)) {
  const P = LAYERS[Number(index)]!.period;
  cfg.ringData = new Float32Array(12);
  cfg.rings.forEach(([r0, r1, rc, fade], j) => {
    const cycles = Math.max(1, Math.round(cfg.fs * rc * P / 4000));
    cfg.ringData!.set([r0, r1, cycles, fade], j * 4);
  });
}

// [strides, sun-ray steps, fine octave]. A full bake averages two or four density samples per
// stride and relights only as opacity gathers, so 29 strides resolve finer billows than 44 lone
// samples did for about the same GPU time. Fewer comb the long rays near the horizon into strata.
// Six sun steps (2.1 km) reach through every formation. The preview takes one jittered sample.
export const QUALITY = { lite: [23, 5, 1], balanced: [29, 6, 1], high: [37, 7, 1] };
export const PREVIEW_QUALITY = [28, 3, 0];
export const MORPH_MODES = ['slow', 'normal', 'off'];
export const TILE_W = 64;
export const TILE_H = 64;
export const SHADOW_UNIT = 4;
export const BURST_TILES = 12;
export const BURST_ORDER = [3, 1, 2, 0, SHADOW_UNIT];
export const ROUND_ROBIN = [1, SHADOW_UNIT, 2, 0, 3];
export const MORPH_FADE = { slow: 3.0, normal: 2.4, off: 2.4 } as const;
/** First complete bake over the cold-start preview. */
export const BURST_FADE = 0.3;
/** Requested scene changes between two completely baked skies. */
export const TRANSITION_FADE = 3.0;
/** Cloud-drift divisor only (wind m/s * layer sweep / this = rad/s); 3000 = one third of the former 1000 rate. */
export const SWEEP_REF_M = 3000;
export const RISE_SPEED = 0.85;
export const SUN_REBAKE_RAD = 4 * DEG;
/** Two mirrored half turns close the circle, so a drifting atlas never shows its edge. A narrower
 *  window does not close and has to follow the drift. */
export const isForwardWindow = (layer: {period: number}) => layer.period < 3.14;
/** A forward window is baked this far ahead of the drift, about half its time on screen... */
export const WINDOW_LEAD_SEC = 9;
/** ...and rebaked off-screen once the drift has carried it this far off centre. */
export const WINDOW_DRIFT_RAD = 0.5;
export const STATS_WINDOW = 180;
export const LAYER_TINTS = [[0.35, 1.0, 0.95], [0.55, 0.8, 1.0], [0.85, 0.65, 1.0], [1.0, 0.62, 0.78]];

// Keep the moon above the visible forward horizon; Left consumers flip its Z axis with their rays.
export function computeMoonLighting(sunDir: Vec3, sunColor: RgbTuple, nightFactor: number, overcast: number, fogBoost: number): {
  moonDir: Vec3; moonColor: RgbTuple; keyDir: Vec3; keyCol: RgbTuple;
} {
  const x = 0.10 - sunDir[0] * 0.12, y = 0.36 + sunDir[1] * 0.06, z = -0.82;
  const length = Math.hypot(x, y, z);
  const moonDir: Vec3 = [x / length, y / length, z / length];
  const radiance = smoothstep(0.05, 0.65, nightFactor)
    * (1 - 0.88 * clamp(overcast, 0, 1)) * Math.exp(-1.3 * Math.max(0, fogBoost));
  const moonColor: RgbTuple = [0.24 * radiance, 0.29 * radiance, 0.38 * radiance];
  const blend = smoothstep(0.05, 0.5, nightFactor);
  const keyDir = sunDir.map((v, i) => lerp(v, moonDir[i]!, blend)) as Vec3;
  const keyLength = Math.hypot(...keyDir);
  for (let i = 0; i < 3; i++) keyDir[i]! /= keyLength;
  const keyCol = blend === 1 ? moonColor.slice() as RgbTuple
    : sunColor.map((v, i) => lerp(v, moonColor[i]!, blend)) as RgbTuple;
  return { moonDir, moonColor, keyDir, keyCol };
}

export function computeSunDirection(elevationDeg: number, azimuthDeg: number): Vec3 {
  const el = finite(Number(elevationDeg), 44) * DEG;
  const az = finite(Number(azimuthDeg), -48) * DEG;
  const ce = Math.cos(el);
  return [ce * Math.sin(az), Math.sin(el), -ce * Math.cos(az)];
}

const GRADE_KEYS = ['zenith', 'mid', 'horizon', 'hazeColor', 'cloudSun', 'ambTop', 'ambBottom',
  'bounce', 'sunGlow', 'sunColor', 'ambientSky'] as const;
const warmth = (e: number) => smoothstep(30, 3, e);
const daylight = (e: number) => lerp(0.09, 1, smoothstep(-7, 5, e));
export const PRECIP_COUNT = 2800;

function mixRGB(a: RgbTuple, b: RgbTuple, t: number): RgbTuple {
  return [lerp(a[0], b[0], t), lerp(a[1], b[1], t), lerp(a[2], b[2], t)];
}
function scaleRGB(a: RgbTuple, s: number): RgbTuple {
  return [a[0] * s, a[1] * s, a[2] * s];
}
function lumaRGB(a: RgbTuple) {
  return a[0] * 0.2126 + a[1] * 0.7152 + a[2] * 0.0722;
}

export function gradePalette(P: SkyPreset, elevDeg: number, envMod?: PaletteEnvironment): SkyPalette {
  const isBlue = envMod && envMod.nightFactor > 0.5;
  const dw = isBlue ? 0 : (warmth(elevDeg) - warmth(P.sunElev));
  const ref = dw >= 0 ? PRESET_DATA.sunset! : PRESET_DATA.summer!;
  const w = Math.abs(dw) * 0.85;
  const dim = isBlue ? 1.0 : (daylight(elevDeg) / daylight(P.sunElev));
  const out = {} as SkyPalette;
  for (const k of GRADE_KEYS) {
    out[k] = P[k].map((c, i) => Math.max(0, lerp(c, ref[k][i]!, w) * dim)) as RgbTuple;
  }
  out.sunDisk = P.sunDisk * dim;
  out.exposure = P.exposure;
  out.fogDensity = P.fogDensity;

  if (!envMod) return out;
  const ovc = clamp(envMod.overcast || 0, 0, 1);
  const fogB = clamp(envMod.fogBoost || 0, 0, 1);
  const isStorm = envMod.weather === 'thunderstorm';
  const isRain = envMod.weather === 'rain' || isStorm;
  const isSnow = envMod.weather === 'snow';
  const night = clamp(envMod.nightFactor || 0, 0, 1);

  if (ovc > 0.01) {
    // Cool silver-slate overcast grading that preserves ToD warmth/night tone without crushing detail.
    const dayScale = lerp(1.0, 0.24, night);
    const stormDark = isStorm ? 0.58 : isRain ? 0.76 : isSnow ? 1.08 : 0.92;
    const slateZen = scaleRGB(isSnow ? [0.16, 0.21, 0.30] : [0.10, 0.13, 0.19], dayScale * stormDark);
    const slateMid = scaleRGB(isSnow ? [0.24, 0.30, 0.40] : [0.16, 0.20, 0.28], dayScale * stormDark);
    const slateHor = scaleRGB(isSnow ? [0.44, 0.50, 0.60] : [0.30, 0.36, 0.45], dayScale * stormDark);
    const slateAmbTop = scaleRGB(isSnow ? [0.40, 0.46, 0.56] : [0.22, 0.27, 0.36], dayScale * stormDark);
    const slateAmbBot = scaleRGB(isSnow ? [0.18, 0.23, 0.32] : [0.075, 0.098, 0.145], dayScale * stormDark);
    const slateSkyAmb = scaleRGB(isSnow ? [0.38, 0.44, 0.56] : [0.26, 0.32, 0.42], dayScale * (isStorm ? 0.66 : isRain ? 0.82 : 1.0));

    out.zenith = mixRGB(out.zenith, slateZen, ovc * 0.88);
    out.mid = mixRGB(out.mid, slateMid, ovc * 0.88);
    out.horizon = mixRGB(out.horizon, slateHor, ovc * 0.84);
    out.hazeColor = mixRGB(out.hazeColor, slateHor, ovc * 0.82);
    out.ambTop = mixRGB(out.ambTop, slateAmbTop, ovc * 0.85);
    out.ambBottom = mixRGB(out.ambBottom, slateAmbBot, ovc * 0.88);
    out.ambientSky = mixRGB(out.ambientSky, slateSkyAmb, ovc * 0.82);

    const sunMute = lerp(1.0, isStorm ? 0.14 : isRain ? 0.22 : isSnow ? 0.34 : 0.28, ovc);
    const lSun = lumaRGB(out.sunColor);
    const coolSun: RgbTuple = [lSun * 0.92, lSun * 0.97, lSun * 1.08];
    out.sunColor = scaleRGB(mixRGB(out.sunColor, coolSun, ovc * 0.62), sunMute);
    out.cloudSun = scaleRGB(mixRGB(out.cloudSun, scaleRGB(slateAmbTop, 2.2), ovc * 0.70), lerp(1.0, isStorm ? 0.32 : 0.52, ovc));
    out.sunGlow = scaleRGB(out.sunGlow, lerp(1.0, 0.24, ovc));
    out.sunDisk *= lerp(1.0, 0.06, ovc);
    out.fogDensity *= 1.0 + ovc * 0.22;
  }

  if (fogB > 0.01) {
    // Low-visibility misty valley veil harmonized with current time-of-day.
    const mistBase: RgbTuple = night > 0.5
      ? [0.11, 0.16, 0.27]
      : envMod.tod === 'golden'
        ? [0.84, 0.58, 0.44]
        : envMod.tod === 'dawn'
          ? [0.72, 0.62, 0.66]
          : isSnow
            ? [0.52, 0.58, 0.68]
            : [0.48, 0.55, 0.64];
    out.hazeColor = mixRGB(out.hazeColor, mistBase, fogB * 0.76);
    out.horizon = mixRGB(out.horizon, mistBase, fogB * 0.72);
    out.ambientSky = mixRGB(out.ambientSky, scaleRGB(mistBase, 0.72), fogB * 0.52);
    out.sunColor = scaleRGB(out.sunColor, lerp(1.0, 0.48, fogB));
    out.sunDisk *= lerp(1.0, 0.14, fogB);
    out.fogDensity *= 1.0 + fogB * 0.45;
  }

  if (isStorm) {
    out.exposure = Math.max(0.64, out.exposure * 0.90);
  } else if (isSnow) {
    out.exposure = Math.min(0.84, out.exposure * 0.94);
  }
  return out;
}



export function blendPalettes(a: SkyPalette, b: SkyPalette, t: number): SkyPalette {
  const out = {} as SkyPalette;
  for (const k of GRADE_KEYS) out[k] = mixRGB(a[k], b[k], t);
  out.sunDisk = lerp(a.sunDisk, b.sunDisk, t);
  out.exposure = lerp(a.exposure, b.exposure, t);
  out.fogDensity = lerp(a.fogDensity, b.fogDensity, t);
  return out;
}

/** Blend graded endpoints so night and mist grading never switch midway. */
export function blendTodState(from: string, to: string, t: number, env: Omit<PaletteEnvironment, 'nightFactor'> = {}) {
  const a = TOD_MODES[from]!, b = TOD_MODES[to]!;
  const pa = gradePalette(PRESET_DATA[a.basePreset]!, a.sunElevationDeg, { ...env, tod: from, nightFactor: a.nightFactor });
  const pb = gradePalette(PRESET_DATA[b.basePreset]!, b.sunElevationDeg, { ...env, tod: to, nightFactor: b.nightFactor });
  const palette = blendPalettes(pa, pb, t);
  return {
    palette, sunElevationDeg: lerp(a.sunElevationDeg, b.sunElevationDeg, t),
    sunAzimuthDeg: a.sunAzimuthDeg + ((((b.sunAzimuthDeg - a.sunAzimuthDeg) % 360) + 540) % 360 - 180) * t,
    nightFactor: lerp(a.nightFactor, b.nightFactor, t),
    exposure: palette.exposure, fogDensity: palette.fogDensity,
    starAmt: lerp(a.nightFactor, b.nightFactor, t),
    bloom: lerp(pa.sunDisk, pb.sunDisk, t),
    sunIntensity: lerp(lumaRGB(pa.sunColor), lumaRGB(pb.sunColor), t),
  };
}
