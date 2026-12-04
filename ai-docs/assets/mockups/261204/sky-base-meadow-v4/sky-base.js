// Ground-agnostic dynamic Sky & Cloud Base (v4).
// Generalized from ocean-terrace-v3-layered/clouds.js:
// - 4 wrap-seamless 2D cloud layers (cirrus, hero cumulonimbus, mid cumulus bank, near puffs)
//   swept at frame rate via UV offsets + low-tick incremental tile morph baking.
// - 256x256 3-scale RGB parallax cloud shadow map synced with the exact same wind vector.
// - 0ms uniform-driven style axis (realistic / dramatic / painterly) requiring zero re-bakes.
// - Ground-agnostic environment contract shared with any swappable ground module.

import { clamp, finite, lerp, mod, smoothstep, DEG, TAU, mulberry32 } from './math-utils.js';
import {
  CLOUD_TEX_WIDTH, CLOUD_TEX_HEIGHT, SHADOW_TEX_SIZE, SHADOW_EXTENT_M,
  LAYER_COUNT, MAX_HEROES, MAX_LOBES, NOISE_SIZE, LAYERS, SHADOW_SCALES, SHADOW_FACTORS,
  SKY_BASE_GLSL, SNIPPET_UNIFORMS,
  FULLSCREEN_VERTEX, SKY_BACKDROP_VERTEX, SKY_BACKDROP_FRAGMENT,
  NOISE_FRAGMENT, HERO_FRAGMENT, PUFF_FRAGMENT, CIRRUS_FRAGMENT,
  SHADOW_FRAGMENT, MIX_FRAGMENT, DEBUG_LAYER_FRAGMENT,
  PRECIP_VERTEX, PRECIP_FRAGMENT,
} from './sky-shaders.js';

export {
  CLOUD_TEX_WIDTH, CLOUD_TEX_HEIGHT, SHADOW_TEX_SIZE, SHADOW_EXTENT_M,
  LAYER_COUNT, SKY_BASE_GLSL,
};

export const SKY_STYLES = Object.freeze({
  realistic: { id: 'realistic', label: '실사', weights: [1, 0, 0] },
  dramatic: { id: 'dramatic', label: '드라마틱', weights: [0, 1, 0] },
  painterly: { id: 'painterly', label: '회화풍', weights: [0, 0, 1] },
});

export const SKY_ARCHETYPES = Object.freeze({
  auto: { id: 'auto', label: '자동(시드)' },
  mega_anvil: { id: 'mega_anvil', label: '거대 모루운' },
  cumulus_street: { id: 'cumulus_street', label: '중앙 구름길' },
  billowing_wall: { id: 'billowing_wall', label: '광폭 뭉게벽' },
  sky_sea_deck: { id: 'sky_sea_deck', label: '구름 바다' },
  flanking_drama: { id: 'flanking_drama', label: '비대칭 적란운' },
  high_cirrus_scattered: { id: 'high_cirrus_scattered', label: '상층 권운' },
  alpine_lenticular: { id: 'alpine_lenticular', label: '산악 렌즈운' },
});

const CONCRETE_ARCHETYPES = Object.freeze([
  'mega_anvil',
  'cumulus_street',
  'billowing_wall',
  'sky_sea_deck',
  'flanking_drama',
  'high_cirrus_scattered',
  'alpine_lenticular',
]);

const WEATHER_ARCHETYPE_POOLS = Object.freeze({
  clear: ['high_cirrus_scattered', 'alpine_lenticular', 'cumulus_street', 'flanking_drama'],
  partly_cloudy: CONCRETE_ARCHETYPES,
  overcast: ['sky_sea_deck', 'billowing_wall', 'mega_anvil', 'cumulus_street'],
  fog: ['sky_sea_deck', 'high_cirrus_scattered', 'alpine_lenticular', 'billowing_wall'],
  rain: ['billowing_wall', 'sky_sea_deck', 'mega_anvil', 'flanking_drama'],
  thunderstorm: ['mega_anvil', 'billowing_wall', 'flanking_drama'],
  snow: ['sky_sea_deck', 'billowing_wall', 'alpine_lenticular', 'cumulus_street'],
});

export function defaultDailySeed(date = new Date()) {
  const y = date.getFullYear();
  const m = date.getMonth() + 1;
  const d = date.getDate();
  return y * 10000 + m * 100 + d;
}

function normalizeSeed(value) {
  const n = Math.trunc(Number(value));
  if (!Number.isFinite(n)) return defaultDailySeed();
  const u = (Math.abs(n) >>> 0) % 2147483647;
  return u === 0 ? 1 : u;
}

function hashSeed(seed, salt = 0) {
  let h = ((seed >>> 0) ^ (salt >>> 0) ^ 0x9e3779b9) >>> 0;
  h = Math.imul(h ^ (h >>> 16), 0x85ebca6b) >>> 0;
  h = Math.imul(h ^ (h >>> 13), 0xc2b2ae35) >>> 0;
  return (h ^ (h >>> 16)) >>> 0;
}

function weatherSalt(weather) {
  let h = 2166136261 >>> 0;
  const s = String(weather || 'partly_cloudy');
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i);
    h = Math.imul(h, 16777619) >>> 0;
  }
  return h;
}

function resolveArchetype(seed, archetype, weather) {
  if (typeof archetype === 'string' && archetype !== 'auto' && SKY_ARCHETYPES[archetype]) {
    return archetype;
  }
  const pool = WEATHER_ARCHETYPE_POOLS[weather] || CONCRETE_ARCHETYPES;
  const idx = hashSeed(seed, weatherSalt(weather)) % pool.length;
  return pool[idx];
}

function seedOffsetsFor(seed) {
  const rng = mulberry32(hashSeed(seed, 0x51f15e));
  return {
    uv: [rng(), rng(), rng()],
    azPhase: rng() * TAU,
    macroPhase: [rng() * 14.0 - 7.0, rng() * 14.0 - 7.0],
    puff2: [Math.round((rng() - 0.5) * 9000), Math.round((rng() - 0.5) * 9000)],
    puff3: [Math.round((rng() - 0.5) * 9000), Math.round((rng() - 0.5) * 9000)],
  };
}

function archetypeTraits(resolvedArch, coverage, weather) {
  const cov = clamp(coverage, 0, 1);
  let coalesce = smoothstep(0.40, 0.94, cov);
  let deckBoost = 0.0;
  let cirrusBoost = 1.0;
  let bankScale = 1.0;
  if (resolvedArch === 'sky_sea_deck') {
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

export const WEATHER_MODES = Object.freeze({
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

export const SEASONS = Object.freeze({
  spring: { id: 'spring', numId: 0, label: '봄', tint: [0.95, 1.13, 0.86], baseSnow: 0.0 },
  summer: { id: 'summer', numId: 1, label: '여름', tint: [1.0, 1.0, 1.0], baseSnow: 0.0 },
  autumn: { id: 'autumn', numId: 2, label: '가을', tint: [1.26, 0.88, 0.58], baseSnow: 0.0 },
  winter: { id: 'winter', numId: 3, label: '겨울', tint: [0.88, 0.91, 0.95], baseSnow: 0.68 },
});

export const TOD_MODES = Object.freeze({
  dawn: { id: 'dawn', label: '새벽', basePreset: 'alpine-dawn', sunElevationDeg: 11, sunAzimuthDeg: 62, nightFactor: 0.08 },
  day: { id: 'day', label: '낮', basePreset: 'summer', sunElevationDeg: 44, sunAzimuthDeg: -48, nightFactor: 0.0 },
  golden: { id: 'golden', label: '노을', basePreset: 'sunset', sunElevationDeg: 8, sunAzimuthDeg: -22, nightFactor: 0.04 },
  blue: { id: 'blue', label: '밤', basePreset: 'blue', sunElevationDeg: 24, sunAzimuthDeg: -26, nightFactor: 1.0 },
});

// WMO Weather Interpretation Code (WMO 4677 / Open-Meteo) -> unified WeatherState payload.
export function wmoToWeatherState(wmoCode, overrides = {}) {
  const code = Number(wmoCode);
  let weather = 'partly_cloudy';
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
  const out = { weather, wmoCode: Number.isFinite(code) ? code : 2 };
  if (coverage !== undefined) out.coverage = coverage;
  if (precipitationIntensity !== undefined) out.precipitationIntensity = precipitationIntensity;
  if (overrides && typeof overrides === 'object') Object.assign(out, overrides);
  return out;
}

// Ground-agnostic atmospheric presets (linear HDR palettes + optical coefficients).
// Cloud hero formations are generated dynamically by buildSeededComposition() from (seed, archetype, coverage).
const PRESET_DATA = {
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

const PUFF_LAYERS = {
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
  const P = LAYERS[index].period;
  cfg.ringData = new Float32Array(12);
  cfg.rings.forEach(([r0, r1, rc, fade], j) => {
    const cycles = Math.max(1, Math.round(cfg.fs * rc * P / 4000));
    cfg.ringData.set([r0, r1, cycles, fade], j * 4);
  });
}

const QUALITY = { lite: [52, 5, 1], balanced: [68, 7, 1], high: [86, 8, 1] };
const PREVIEW_QUALITY = [28, 3, 0];
const MORPH_MODES = ['slow', 'normal', 'off'];
const TILE_W = 128;
const TILE_H = 64;
const SHADOW_UNIT = 4;
const BURST_TILES = 12;
const BURST_ORDER = [1, 2, 3, 0, SHADOW_UNIT];
const ROUND_ROBIN = [1, SHADOW_UNIT, 2, 0, 3];
const MORPH_FADE = { slow: 2.4, normal: 1.2, off: 1.2 };
const BURST_FADE = 0.3;
const SWEEP_REF_M = 1000;
const RISE_SPEED = 5.0;
const SUN_REBAKE_RAD = 4 * DEG;
const STATS_WINDOW = 180;
const LAYER_TINTS = [[0.35, 1.0, 0.95], [0.55, 0.8, 1.0], [0.85, 0.65, 1.0], [1.0, 0.62, 0.78]];

const nowMs = () => (typeof performance !== 'undefined' ? performance.now() : Date.now());
const rotAz = (v, a) => {
  const c = Math.cos(a), s = Math.sin(a);
  return [v[0] * c - v[2] * s, v[1], v[2] * c + v[0] * s];
};

export function computeSunDirection(elevationDeg, azimuthDeg) {
  const el = finite(Number(elevationDeg), 44) * DEG;
  const az = finite(Number(azimuthDeg), -48) * DEG;
  const ce = Math.cos(el);
  return [ce * Math.sin(az), Math.sin(el), -ce * Math.cos(az)];
}

// Procedural hero cloud lobe builders in km: [lateral, altitude, depth, radius] (authored for 1.2 km base).
function rngRange(rng, a, b) {
  return a + (b - a) * rng();
}

function makeAnvilMonolithLobes(rng) {
  const lean = rngRange(rng, -0.55, 0.55);
  const spread = rngRange(rng, 0.88, 1.22);
  const topH = rngRange(rng, 6.8, 8.1);
  const lobes = [
    [0.0, 2.05, 0.0, rngRange(rng, 2.15, 2.55)],
    [-2.15 * spread, 1.92, rngRange(rng, -0.5, 0.6), rngRange(rng, 1.55, 1.88)],
    [2.20 * spread, 1.96, rngRange(rng, -0.6, 0.5), rngRange(rng, 1.55, 1.92)],
    [rngRange(rng, 0.4, 1.1), 2.25, rngRange(rng, 1.1, 1.7), rngRange(rng, 1.4, 1.7)],
    [rngRange(rng, -1.2, -0.5), 2.15, rngRange(rng, -1.7, -1.0), rngRange(rng, 1.35, 1.65)],
    [lean * 0.4, 3.65, rngRange(rng, -0.3, 0.4), rngRange(rng, 1.78, 2.15)],
    [1.85 * spread + lean * 0.3, 3.45, rngRange(rng, -0.3, 0.6), rngRange(rng, 1.25, 1.55)],
    [-1.80 * spread + lean * 0.3, 3.35, rngRange(rng, -0.4, 0.4), rngRange(rng, 1.20, 1.48)],
    [lean * 0.75, 5.15, rngRange(rng, -0.2, 0.35), rngRange(rng, 1.50, 1.85)],
    [lean * 0.9 - 1.25 * spread, 5.45, rngRange(rng, -0.2, 0.5), rngRange(rng, 1.02, 1.28)],
    [lean * 0.9 + 1.18 * spread, 5.55, rngRange(rng, -0.3, 0.4), rngRange(rng, 1.00, 1.25)],
    [lean * 1.15, topH - 1.05, rngRange(rng, -0.2, 0.3), rngRange(rng, 1.18, 1.45)],
    [lean * 1.25 - 0.95, topH - 0.45, rngRange(rng, -0.2, 0.3), rngRange(rng, 0.88, 1.08)],
    [lean * 1.25 + 0.88, topH - 0.38, rngRange(rng, -0.2, 0.3), rngRange(rng, 0.85, 1.05)],
    [lean * 1.35, topH, rngRange(rng, -0.1, 0.4), rngRange(rng, 0.78, 0.98)],
  ];
  return lobes;
}

function makeTowerLobes(rng) {
  const lean = rngRange(rng, -0.75, 0.75);
  const w = rngRange(rng, 0.85, 1.22);
  const h = rngRange(rng, 0.88, 1.18);
  return [
    [0.0, 1.92, 0.0, rngRange(rng, 1.45, 1.85)],
    [-1.55 * w, 1.88, rngRange(rng, -0.35, 0.4), rngRange(rng, 1.02, 1.28)],
    [1.52 * w, 1.94, rngRange(rng, -0.4, 0.35), rngRange(rng, 1.02, 1.25)],
    [lean * 0.35, 3.18 * h, rngRange(rng, -0.25, 0.3), rngRange(rng, 1.18, 1.46)],
    [lean * 0.5 + 1.05 * w, 2.95 * h, rngRange(rng, -0.2, 0.35), rngRange(rng, 0.82, 1.05)],
    [lean * 0.55 - 0.95 * w, 2.85 * h, rngRange(rng, -0.3, 0.2), rngRange(rng, 0.78, 0.98)],
    [lean * 0.85, 4.35 * h, rngRange(rng, -0.2, 0.25), rngRange(rng, 0.95, 1.18)],
    [lean * 1.15 + rngRange(rng, -0.45, 0.45), 5.30 * h, rngRange(rng, -0.15, 0.25), rngRange(rng, 0.70, 0.90)],
    [lean * 1.30 + rngRange(rng, -0.3, 0.3), 5.95 * h, rngRange(rng, -0.1, 0.2), rngRange(rng, 0.54, 0.72)],
  ];
}

function makeBroadBankLobes(rng) {
  const w = rngRange(rng, 0.95, 1.32);
  const peakShift = rngRange(rng, -1.2, 1.2);
  return [
    [0.0, 1.85, 0.0, rngRange(rng, 1.55, 1.95)],
    [-2.05 * w, 1.78, rngRange(rng, -0.4, 0.45), rngRange(rng, 1.32, 1.65)],
    [2.05 * w, 1.82, rngRange(rng, -0.45, 0.4), rngRange(rng, 1.32, 1.68)],
    [-3.55 * w, 1.68, rngRange(rng, -0.3, 0.5), rngRange(rng, 1.02, 1.32)],
    [3.55 * w, 1.70, rngRange(rng, -0.5, 0.3), rngRange(rng, 1.02, 1.32)],
    [peakShift - 0.85 * w, rngRange(rng, 2.85, 3.45), rngRange(rng, -0.25, 0.35), rngRange(rng, 1.12, 1.42)],
    [peakShift + 1.05 * w, rngRange(rng, 2.75, 3.35), rngRange(rng, -0.3, 0.25), rngRange(rng, 1.08, 1.36)],
    [peakShift, rngRange(rng, 3.55, 4.35), rngRange(rng, -0.2, 0.25), rngRange(rng, 0.88, 1.16)],
  ];
}

function makeCumulusLobes(rng) {
  const w = rngRange(rng, 0.88, 1.25);
  const lean = rngRange(rng, -0.4, 0.4);
  return [
    [0.0, 1.72, 0.0, rngRange(rng, 0.95, 1.22)],
    [-1.02 * w, 1.64, rngRange(rng, -0.25, 0.3), rngRange(rng, 0.72, 0.92)],
    [1.04 * w, 1.68, rngRange(rng, -0.3, 0.25), rngRange(rng, 0.74, 0.95)],
    [lean - 0.38 * w, rngRange(rng, 2.28, 2.68), rngRange(rng, -0.2, 0.2), rngRange(rng, 0.68, 0.86)],
    [lean + 0.44 * w, rngRange(rng, 2.35, 2.78), rngRange(rng, -0.2, 0.2), rngRange(rng, 0.60, 0.78)],
    [lean, rngRange(rng, 2.82, 3.35), rngRange(rng, -0.1, 0.15), rngRange(rng, 0.46, 0.64)],
  ];
}

function makeLenticularLobes(rng, altBaseKm) {
  // Subtle compact crown lobes embedded inside the smooth horizontal lenticular ellipsoid (never dangling spheres!).
  const alt = altBaseKm;
  return [
    [0.0, alt + 0.14, 0.0, rngRange(rng, 0.42, 0.56)],
    [rngRange(rng, -0.9, -0.5), alt + 0.04, 0.0, rngRange(rng, 0.34, 0.46)],
    [rngRange(rng, 0.5, 0.9), alt + 0.04, 0.0, rngRange(rng, 0.34, 0.46)],
  ];
}

function buildSeededComposition(seed, resolvedArch, baseM, coverage, preset) {
  const rng = mulberry32(hashSeed(seed, weatherSalt(resolvedArch) ^ 0x243f6a88));
  const cov = clamp(coverage, 0, 1);
  const coalesce = smoothstep(0.42, 0.96, cov);
  const lowSparse = smoothstep(0.08, 0.36, cov);
  const side = rng() < 0.5 ? -1 : 1;
  const specs = [];

  if (resolvedArch === 'mega_anvil') {
    // Colossal sculptural cumulonimbus monolith placed across the central valley arc + volumetric anvil.
    const mainAz = rngRange(rng, -24, 24);
    const mainDist = rngRange(rng, 18500, 25500);
    const anvilY = rngRange(rng, 8.0, 9.4);
    specs.push({
      t: makeAnvilMonolithLobes(rng),
      az: mainAz,
      dist: mainDist,
      sx: rngRange(rng, 1.18, 1.46),
      sy: rngRange(rng, 1.02, 1.22),
      amp: rngRange(rng, 880, 1080),
      veil: true,
      anvil: cov >= 0.28
        ? { y: anvilY, r: rngRange(rng, 6.8, 9.4), half: rngRange(rng, 1.15, 1.48) }
        : undefined,
    });
    const oppSign = mainAz >= 0 ? -1 : 1;
    specs.push({
      t: makeTowerLobes(rng),
      az: oppSign * rngRange(rng, 34, 62),
      dist: rngRange(rng, 22000, 35000),
      sx: rngRange(rng, 1.05, 1.38),
      sy: rngRange(rng, 0.85, 1.08),
      amp: rngRange(rng, 580, 740),
    });
    specs.push({
      t: makeBroadBankLobes(rng),
      az: -oppSign * rngRange(rng, 44, 76),
      dist: rngRange(rng, 26000, 42000),
      sx: rngRange(rng, 1.25, 1.60),
      sy: rngRange(rng, 0.78, 1.02),
      amp: rngRange(rng, 460, 620),
    });
    specs.push({
      t: makeCumulusLobes(rng),
      az: oppSign * rngRange(rng, 68, 92),
      dist: rngRange(rng, 28000, 44000),
      sx: rngRange(rng, 1.25, 1.55),
      sy: rngRange(rng, 0.82, 1.02),
      amp: 440,
    });
  } else if (resolvedArch === 'cumulus_street') {
    // Diagonal receding avenue of graduated cumulus marching from foreground flank across center to far peaks!
    const count = cov < 0.24 ? 4 : 6;
    const azStart = side * rngRange(rng, 40, 56);
    const azEnd = -side * rngRange(rng, 32, 52);
    for (let i = 0; i < count; i++) {
      const f = count > 1 ? i / (count - 1) : 0.5;
      const az = lerp(azStart, azEnd, f) + rngRange(rng, -5.5, 5.5);
      const dist = lerp(13500, 44000, Math.pow(f, 0.92)) + rngRange(rng, -1500, 1500);
      const isLead = i === 1 || i === 2;
      specs.push({
        t: isLead ? makeTowerLobes(rng) : makeCumulusLobes(rng),
        az,
        dist: clamp(dist, 12500, 48000),
        sx: rngRange(rng, 1.08, 1.48) * lerp(1.18, 0.94, f),
        sy: rngRange(rng, 0.88, 1.15) * lerp(1.06, 0.86, f),
        amp: isLead ? rngRange(rng, 560, 740) : rngRange(rng, 400, 540),
        veil: i === 2 && rng() < 0.45,
      });
    }
    specs.push({
      t: makeCumulusLobes(rng),
      az: side * rngRange(rng, 72, 92),
      dist: rngRange(rng, 22000, 34000),
      sx: rngRange(rng, 1.25, 1.55),
      sy: rngRange(rng, 0.82, 1.0),
      amp: 460,
    });
  } else if (resolvedArch === 'billowing_wall') {
    // Interlocking panoramic rampart of sweeping cloud walls & towering turrets spanning center + flanks.
    const slots = [-66, -38, -11, 16, 44, 72];
    const tallSlot = 1 + Math.floor(rng() * 4);
    for (let i = 0; i < slots.length; i++) {
      const az = slots[i] + rngRange(rng, -8, 8);
      const isTall = i === tallSlot || (i === (tallSlot + 2) % slots.length && rng() < 0.6);
      const dist = isTall ? rngRange(rng, 17000, 26000) : rngRange(rng, 15000, 33000);
      specs.push({
        t: isTall ? makeTowerLobes(rng) : makeBroadBankLobes(rng),
        az,
        dist,
        sx: isTall ? rngRange(rng, 1.24, 1.56) : rngRange(rng, 1.38, 1.78),
        sy: isTall ? rngRange(rng, 1.02, 1.28) : rngRange(rng, 0.84, 1.12),
        amp: isTall ? rngRange(rng, 760, 960) : rngRange(rng, 520, 680),
        veil: i === tallSlot,
      });
    }
  } else if (resolvedArch === 'sky_sea_deck') {
    // Broad flat-bottomed interlocking stratocumulus / cumulus continents filling the entire panorama.
    const slots = [-74, -44, -14, 14, 46, 76];
    for (let i = 0; i < slots.length; i++) {
      const az = slots[i] + rngRange(rng, -9, 9);
      const dist = rngRange(rng, 14500, 34000);
      specs.push({
        t: i % 2 === 0 ? makeBroadBankLobes(rng) : makeCumulusLobes(rng),
        az,
        dist,
        sx: rngRange(rng, 1.58, 2.15),
        sy: rngRange(rng, 0.68, 0.96),
        amp: rngRange(rng, 480, 660),
      });
    }
  } else if (resolvedArch === 'flanking_drama') {
    // Strongly asymmetric one-sided powerhouse (never symmetric twins!): massive tower on `side`, vast open azure opposite.
    const mainAz = side * rngRange(rng, 16, 36);
    specs.push({
      t: makeAnvilMonolithLobes(rng),
      az: mainAz,
      dist: rngRange(rng, 16500, 23500),
      sx: rngRange(rng, 1.12, 1.42),
      sy: rngRange(rng, 1.02, 1.20),
      amp: rngRange(rng, 840, 1040),
      veil: true,
      anvil: (cov >= 0.30 && rng() < 0.60)
        ? { y: rngRange(rng, 8.0, 9.3), r: rngRange(rng, 6.4, 8.8), half: rngRange(rng, 1.1, 1.38) }
        : undefined,
    });
    specs.push({
      t: makeTowerLobes(rng),
      az: side * rngRange(rng, 50, 74),
      dist: rngRange(rng, 21000, 32000),
      sx: rngRange(rng, 1.05, 1.34),
      sy: rngRange(rng, 0.88, 1.12),
      amp: rngRange(rng, 580, 740),
    });
    // Opposite half stays dramatically open with only a low, very distant mountain-rim cloud bank.
    specs.push({
      t: makeBroadBankLobes(rng),
      az: -side * rngRange(rng, 42, 72),
      dist: rngRange(rng, 36000, 48000),
      sx: rngRange(rng, 1.35, 1.72),
      sy: rngRange(rng, 0.56, 0.74),
      amp: 420,
    });
    specs.push({
      t: makeCumulusLobes(rng),
      az: -side * rngRange(rng, 12, 34),
      dist: rngRange(rng, 38000, 48000),
      sx: rngRange(rng, 1.15, 1.45),
      sy: rngRange(rng, 0.58, 0.76),
      amp: 380,
    });
  } else if (resolvedArch === 'high_cirrus_scattered') {
    // Open airy azure sky with boosted high cirrus and a few compact low distant cumulus.
    const count = cov < 0.30 ? 3 : 4;
    const baseAz = rngRange(rng, -55, -22);
    for (let i = 0; i < count; i++) {
      specs.push({
        t: makeCumulusLobes(rng),
        az: baseAz + i * rngRange(rng, 30, 44) + rngRange(rng, -8, 8),
        dist: rngRange(rng, 26000, 46000),
        sx: rngRange(rng, 1.05, 1.48),
        sy: rngRange(rng, 0.62, 0.88),
        amp: rngRange(rng, 360, 480),
      });
    }
  } else {
    // alpine_lenticular: sleek wind-sculpted high-altitude alpine wave/lens saucers hovering over the snow peaks!
    const slots = [rngRange(rng, -48, -28), rngRange(rng, -12, 14), rngRange(rng, 26, 52), rngRange(rng, -80, -58)];
    for (let i = 0; i < slots.length; i++) {
      const altKm = rngRange(rng, 3.6, 5.4);
      const rKm = rngRange(rng, 4.6, 7.6);
      specs.push({
        t: makeLenticularLobes(rng, altKm),
        az: slots[i],
        dist: rngRange(rng, 19000, 34000),
        sx: 1.0,
        sy: 1.0,
        amp: rngRange(rng, 240, 340),
        anvil: { y: altKm, r: rKm, half: rngRange(rng, 0.46, 0.72) },
      });
    }
    specs.push({
      t: makeCumulusLobes(rng),
      az: rngRange(rng, 60, 86),
      dist: rngRange(rng, 34000, 46000),
      sx: rngRange(rng, 1.2, 1.5),
      sy: 0.72,
      amp: 400,
    });
  }

  // Coverage-responsive central bridging: when coverage rises above 0.55, add 1-2 sweeping mid-sky cloud banks
  // so high coverage truly fills the sky wall-to-wall instead of leaving gaps!
  if (cov > 0.55) {
    const bridgeCount = cov > 0.80 ? 2 : 1;
    for (let b = 0; b < bridgeCount && specs.length < MAX_HEROES; b++) {
      const bAz = (b === 0 ? rngRange(rng, -18, 18) : side * rngRange(rng, 22, 46));
      specs.push({
        t: makeBroadBankLobes(rng),
        az: bAz,
        dist: rngRange(rng, 14500, 23500),
        sx: rngRange(rng, 1.55, 2.05),
        sy: rngRange(rng, 0.92, 1.18),
        amp: rngRange(rng, 580, 760),
      });
    }
  }

  // At very low coverage (< 0.24), trim to the first 3 primary clouds so clear days stay crisp & airy.
  const activeSpecs = cov < 0.24 ? specs.slice(0, Math.min(3, specs.length)) : specs;

  const heroA = new Float32Array(MAX_HEROES * 4);
  const heroB = new Float32Array(MAX_HEROES * 4);
  const heroC = new Float32Array(MAX_HEROES * 4);
  const lobes = new Float32Array(MAX_LOBES * 4);
  const heroAz = [];
  const veil = [0, 0, 1, 0];
  let veilY = 9800;
  let heroCount = 0, lobeCount = 0;

  const breadthGain = lerp(0.76, 1.0, lowSparse) * lerp(1.0, 1.46, coalesce);
  const heightGain = lerp(0.84, 1.0, lowSparse) * lerp(1.0, 1.16, coalesce);
  const radiusGain = lerp(0.82, 1.0, lowSparse) * lerp(1.0, 1.28, coalesce);

  for (const h of activeSpecs) {
    if (heroCount >= MAX_HEROES || lobeCount + h.t.length > MAX_LOBES) break;
    const az = h.az * DEG;
    const fwd = [Math.sin(az), -Math.cos(az)];
    const right = [Math.cos(az), Math.sin(az)];
    const sx = (h.sx ?? 1) * breadthGain;
    const sy = (h.sy ?? 1) * heightGain;
    const sr = ((sx + sy) * 0.5) * radiusGain / Math.max(0.5, (breadthGain + heightGain) * 0.5);
    const first = lobeCount;
    let bound = 0, top = baseM;
    for (const [lat0, alt, depth, r0] of h.t) {
      const lat = (h.mirror ? -lat0 : lat0) * 1000 * sx;
      const dep = depth * 1000 * sx;
      const r = r0 * 1000 * sr;
      const y = baseM + (alt - 1.2) * 1000 * sy;
      const x = right[0] * lat - fwd[0] * dep;
      const z = right[1] * lat - fwd[1] * dep;
      lobes.set([x, y, z, r], lobeCount * 4);
      lobeCount++;
      bound = Math.max(bound, Math.hypot(x, z) + r);
      top = Math.max(top, y + r);
    }
    const push = h.amp * 0.47 + 250;
    let anvil = [0, 1, 1, 0];
    if (h.anvil) {
      const ay = baseM + (h.anvil.y - 1.2) * 1000 * lerp(1.0, 1.08, coalesce);
      const ar = h.anvil.r * 1000 * lerp(1.0, 1.22, coalesce);
      const ah = h.anvil.half * 1000;
      anvil = [ay, ar, ah, 1];
      bound = Math.max(bound, ar);
      top = Math.max(top, ay + ah);
    }
    const cx = fwd[0] * h.dist, cz = fwd[1] * h.dist;
    heroA.set([cx, cz, top + push, bound + push], heroCount * 4);
    heroB.set([first, h.t.length, h.amp, h.density ?? 1], heroCount * 4);
    heroC.set(anvil, heroCount * 4);
    heroAz.push(Math.atan2(cx, -cz));
    if (h.veil && preset.veil > 0 && veil[3] === 0) {
      veil[0] = cx; veil[1] = cz; veil[2] = bound * 1.9; veil[3] = preset.veil;
      veilY = top + 900;
    }
    heroCount++;
  }
  return { heroA, heroB, heroC, lobes, heroAz, heroCount, veil, veilY };
}

const GRADE_KEYS = ['zenith', 'mid', 'horizon', 'hazeColor', 'cloudSun', 'ambTop', 'ambBottom',
  'bounce', 'sunGlow', 'sunColor', 'ambientSky'];
const warmth = (e) => smoothstep(30, 3, e);
const daylight = (e) => lerp(0.09, 1, smoothstep(-7, 5, e));
const PRECIP_COUNT = 2800;

function mixRGB(a, b, t) {
  return [lerp(a[0], b[0], t), lerp(a[1], b[1], t), lerp(a[2], b[2], t)];
}
function scaleRGB(a, s) {
  return [a[0] * s, a[1] * s, a[2] * s];
}
function lumaRGB(a) {
  return a[0] * 0.2126 + a[1] * 0.7152 + a[2] * 0.0722;
}

function gradePalette(P, elevDeg, envMod) {
  const isBlue = envMod && envMod.nightFactor > 0.5;
  const dw = isBlue ? 0 : (warmth(elevDeg) - warmth(P.sunElev));
  const ref = dw >= 0 ? PRESET_DATA.sunset : PRESET_DATA.summer;
  const w = Math.abs(dw) * 0.85;
  const dim = isBlue ? 1.0 : (daylight(elevDeg) / daylight(P.sunElev));
  const out = {};
  for (const k of GRADE_KEYS) {
    out[k] = P[k].map((c, i) => Math.max(0, lerp(c, ref[k][i], w) * dim));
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
    const coolSun = [lSun * 0.92, lSun * 0.97, lSun * 1.08];
    out.sunColor = scaleRGB(mixRGB(out.sunColor, coolSun, ovc * 0.62), sunMute);
    out.cloudSun = scaleRGB(mixRGB(out.cloudSun, scaleRGB(slateAmbTop, 2.2), ovc * 0.70), lerp(1.0, isStorm ? 0.32 : 0.52, ovc));
    out.sunGlow = scaleRGB(out.sunGlow, lerp(1.0, 0.24, ovc));
    out.sunDisk *= lerp(1.0, 0.06, ovc);
    out.fogDensity *= 1.0 + ovc * 0.22;
  }

  if (fogB > 0.01) {
    // Low-visibility misty valley veil harmonized with current time-of-day.
    const mistBase = night > 0.5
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

// ---------------------------------------------------------------------------
// GL Helpers
// ---------------------------------------------------------------------------
function makeProgram(gl, vsSrc, fsSrc, label) {
  const program = gl.createProgram();
  const shaders = [];
  try {
    for (const [type, source] of [[gl.VERTEX_SHADER, vsSrc], [gl.FRAGMENT_SHADER, fsSrc]]) {
      const shader = gl.createShader(type);
      shaders.push(shader);
      gl.shaderSource(shader, source);
      gl.compileShader(shader);
      if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS) && !gl.isContextLost()) {
        throw new Error(`sky-base ${label} shader: ${gl.getShaderInfoLog(shader)}`);
      }
      gl.attachShader(program, shader);
    }
    gl.linkProgram(program);
    if (!gl.getProgramParameter(program, gl.LINK_STATUS) && !gl.isContextLost()) {
      throw new Error(`sky-base ${label} program: ${gl.getProgramInfoLog(program)}`);
    }
    const u = {};
    const count = gl.getProgramParameter(program, gl.ACTIVE_UNIFORMS) || 0;
    for (let i = 0; i < count; i++) {
      const info = gl.getActiveUniform(program, i);
      if (!info) continue;
      const name = info.name.replace(/\[0\]$/, '');
      u[name] = gl.getUniformLocation(program, name);
    }
    return { program, u };
  } catch (error) {
    gl.deleteProgram(program);
    throw error;
  } finally {
    for (const shader of shaders) gl.deleteShader(shader);
  }
}

function makeTarget(gl, w, h, wrapS, wrapT) {
  const tex = gl.createTexture();
  gl.bindTexture(gl.TEXTURE_2D, tex);
  gl.texStorage2D(gl.TEXTURE_2D, 1, gl.RGBA8, w, h);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, wrapS);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, wrapT);
  gl.bindTexture(gl.TEXTURE_2D, null);
  const fbo = gl.createFramebuffer();
  gl.bindFramebuffer(gl.FRAMEBUFFER, fbo);
  gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, tex, 0);
  if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE && !gl.isContextLost()) {
    gl.deleteFramebuffer(fbo);
    gl.deleteTexture(tex);
    throw new Error('sky-base: RGBA8 render target incomplete');
  }
  return { tex, fbo, w, h };
}

function makeSolid(gl, rgba, wrapT) {
  const tex = gl.createTexture();
  gl.bindTexture(gl.TEXTURE_2D, tex);
  gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, 1, 1, 0, gl.RGBA, gl.UNSIGNED_BYTE, new Uint8Array(rgba));
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.REPEAT);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, wrapT);
  gl.bindTexture(gl.TEXTURE_2D, null);
  return tex;
}

function buildNoise(gl, vao) {
  const gen = makeProgram(gl, FULLSCREEN_VERTEX, NOISE_FRAGMENT, 'noise');
  const tex = gl.createTexture();
  const fbo = gl.createFramebuffer();
  try {
    const levels = Math.log2(NOISE_SIZE) + 1;
    gl.bindTexture(gl.TEXTURE_3D, tex);
    gl.texStorage3D(gl.TEXTURE_3D, levels, gl.RGBA8, NOISE_SIZE, NOISE_SIZE, NOISE_SIZE);
    gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_MIN_FILTER, gl.LINEAR_MIPMAP_LINEAR);
    gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
    for (const axis of [gl.TEXTURE_WRAP_S, gl.TEXTURE_WRAP_T, gl.TEXTURE_WRAP_R]) {
      gl.texParameteri(gl.TEXTURE_3D, axis, gl.REPEAT);
    }
    gl.bindTexture(gl.TEXTURE_3D, null);
    gl.bindFramebuffer(gl.FRAMEBUFFER, fbo);
    gl.useProgram(gen.program);
    gl.bindVertexArray(vao);
    gl.viewport(0, 0, NOISE_SIZE, NOISE_SIZE);
    gl.uniform1f(gen.u.uSize, NOISE_SIZE);
    for (let z = 0; z < NOISE_SIZE; z++) {
      gl.framebufferTextureLayer(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, tex, 0, z);
      if (z === 0 && gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE && !gl.isContextLost()) {
        throw new Error('sky-base: 3D noise layer not renderable');
      }
      gl.uniform1f(gen.u.uSlice, (z + 0.5) / NOISE_SIZE);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
    }
    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    gl.bindTexture(gl.TEXTURE_3D, tex);
    gl.generateMipmap(gl.TEXTURE_3D);
    gl.bindTexture(gl.TEXTURE_3D, null);
    return tex;
  } catch (error) {
    gl.deleteTexture(tex);
    throw error;
  } finally {
    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    gl.deleteFramebuffer(fbo);
    gl.deleteProgram(gen.program);
  }
}

const SAVE_CAPS = ['BLEND', 'DEPTH_TEST', 'CULL_FACE', 'STENCIL_TEST', 'SCISSOR_TEST',
  'RASTERIZER_DISCARD', 'POLYGON_OFFSET_FILL', 'SAMPLE_ALPHA_TO_COVERAGE', 'SAMPLE_COVERAGE', 'DITHER'];

function saveGL(gl) {
  const s = {
    drawFb: gl.getParameter(gl.DRAW_FRAMEBUFFER_BINDING),
    readFb: gl.getParameter(gl.READ_FRAMEBUFFER_BINDING),
    viewport: gl.getParameter(gl.VIEWPORT),
    scissor: gl.getParameter(gl.SCISSOR_BOX),
    program: gl.getParameter(gl.CURRENT_PROGRAM),
    vao: gl.getParameter(gl.VERTEX_ARRAY_BINDING),
    active: gl.getParameter(gl.ACTIVE_TEXTURE),
    colorMask: gl.getParameter(gl.COLOR_WRITEMASK),
    depthMask: gl.getParameter(gl.DEPTH_WRITEMASK),
    depthFunc: gl.getParameter(gl.DEPTH_FUNC),
    caps: SAVE_CAPS.map(c => gl.isEnabled(gl[c])),
    tex: [],
  };
  for (let unit = 0; unit < 2; unit++) {
    gl.activeTexture(gl.TEXTURE0 + unit);
    s.tex.push([gl.getParameter(gl.TEXTURE_BINDING_2D), gl.getParameter(gl.TEXTURE_BINDING_3D)]);
  }
  gl.activeTexture(s.active);
  return s;
}

function restoreGL(gl, s) {
  if (!s || gl.isContextLost()) return;
  for (let unit = 0; unit < 2; unit++) {
    gl.activeTexture(gl.TEXTURE0 + unit);
    gl.bindTexture(gl.TEXTURE_2D, s.tex[unit][0]);
    gl.bindTexture(gl.TEXTURE_3D, s.tex[unit][1]);
  }
  gl.activeTexture(s.active);
  gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, s.drawFb);
  gl.bindFramebuffer(gl.READ_FRAMEBUFFER, s.readFb);
  if (s.viewport) gl.viewport(s.viewport[0], s.viewport[1], s.viewport[2], s.viewport[3]);
  if (s.scissor) gl.scissor(s.scissor[0], s.scissor[1], s.scissor[2], s.scissor[3]);
  gl.useProgram(s.program);
  gl.bindVertexArray(s.vao);
  if (s.colorMask) gl.colorMask(s.colorMask[0], s.colorMask[1], s.colorMask[2], s.colorMask[3]);
  gl.depthMask(s.depthMask);
  gl.depthFunc(s.depthFunc);
  SAVE_CAPS.forEach((c, i) => (s.caps[i] ? gl.enable(gl[c]) : gl.disable(gl[c])));
}

function angleBetween(a, b) {
  return Math.acos(clamp(a[0] * b[0] + a[1] * b[1] + a[2] * b[2], -1, 1));
}

// ---------------------------------------------------------------------------
// createSkyBase(gl, options)
// ---------------------------------------------------------------------------
export function createSkyBase(gl, options = {}) {
  if (!gl || typeof gl.texStorage3D !== 'function') {
    throw new Error('sky-base.js requires a WebGL2 context');
  }

  let res = null;
  let contextDirty = false;
  let disposed = false;
  let cold = true;
  let ready = false;
  const locCache = new WeakMap();

  const params = {
    preset: 'summer',
    weather: 'partly_cloudy',
    season: 'summer',
    tod: 'day',
    style: 'realistic',
    seed: defaultDailySeed(),
    archetype: 'auto',
    sunElevationDeg: 44,
    sunAzimuthDeg: -48,
    windSpeed: 7.5,
    windAngleDeg: 64,
    coverage: 0.38,
    cloudBaseM: 1250,
    haze: 1.0,
    overcast: 0.0,
    fogBoost: 0.0,
    wetness: 0.0,
    snowCover: 0.0,
    precipType: 0,
    precipIntensity: 0.0,
    visibilityKm: 20,
    nightFactor: 0.0,
    refAltitudeM: 0,
    quality: 'balanced',
    morphTickMode: 'slow',
    cloudsEnabled: true,
    precipEnabled: true,
  };

  let presetChanged = true;
  let compositionDirty = true;
  let sunW = computeSunDirection(params.sunElevationDeg, params.sunAzimuthDeg);
  let palette = null;

  // Smooth 0ms style weight blend (transitions in ~0.25s on interactive switch, or instant when dt == 0).
  const styleWeights = [1, 0, 0];
  let targetStyleWeights = [1, 0, 0];

  // Simulation clocks.
  const theta = [0, 0, 0, 0];
  const omega = [0, 0, 0, 0];
  const shadowShift = [[0, 0], [0, 0], [0, 0]];
  let windVec = [0, 0];
  let evo = 0;
  let simTime = 0;
  let lightning = 0;
  let nextLightningAt = 3.2;
  let lightningAge = 99;
  let lastDt = 1 / 60;
  let lastNow = null;
  let frameDt = 1 / 60;

  // Bake scheduler & telemetry.
  let rr = 0;
  let morphTick = 0;
  let morphCycleCount = 0;
  let activeBakeLayer = -1;
  let bakePxThisFrame = 0;
  let compositePxThisFrame = 0;
  let bakeMs = 0;
  const pxHistory = new Float64Array(STATS_WINDOW);
  let pxHead = 0, pxFilled = 0, pxSum = 0;
  const compCache = new Map();

  const canvas = gl.canvas;
  const onLost = () => { contextDirty = true; };
  if (canvas && typeof canvas.addEventListener === 'function') {
    canvas.addEventListener('webglcontextlost', onLost);
  }

  function destroyResources() {
    if (!res) return;
    if (!contextDirty && !gl.isContextLost()) {
      for (const t of res.targets) { gl.deleteFramebuffer(t.fbo); gl.deleteTexture(t.tex); }
      for (const p of res.programs) gl.deleteProgram(p.program);
      gl.deleteTexture(res.noise);
      gl.deleteTexture(res.fallbackLayer);
      gl.deleteTexture(res.fallbackShadow);
      gl.deleteVertexArray(res.vao);
      if (res.precipVao) gl.deleteVertexArray(res.precipVao);
      if (res.precipQuadBuf) gl.deleteBuffer(res.precipQuadBuf);
      if (res.precipInstBuf) gl.deleteBuffer(res.precipInstBuf);
    }
    res = null;
  }

  function build() {
    const saved = saveGL(gl);
    const made = { targets: [], programs: [], units: [] };
    try {
      gl.activeTexture(gl.TEXTURE0);
      made.vao = gl.createVertexArray();
      made.noise = buildNoise(gl, made.vao);
      for (const [key, vs, fs] of [
        ['hero', FULLSCREEN_VERTEX, HERO_FRAGMENT],
        ['puff', FULLSCREEN_VERTEX, PUFF_FRAGMENT],
        ['cirrus', FULLSCREEN_VERTEX, CIRRUS_FRAGMENT],
        ['shadow', FULLSCREEN_VERTEX, SHADOW_FRAGMENT],
        ['mix', FULLSCREEN_VERTEX, MIX_FRAGMENT],
        ['backdrop', SKY_BACKDROP_VERTEX, SKY_BACKDROP_FRAGMENT],
        ['debug', FULLSCREEN_VERTEX, DEBUG_LAYER_FRAGMENT],
        ['precip', PRECIP_VERTEX, PRECIP_FRAGMENT],
      ]) {
        made[key] = makeProgram(gl, vs, fs, key);
        made.programs.push(made[key]);
      }
      // Build 1-DC instanced 3D rain/snow geometry (zero cost when dry).
      const quad = new Float32Array([
        -1, -1, 1, -1, 1, 1,
        -1, -1, 1, 1, -1, 1,
      ]);
      const drops = new Float32Array(PRECIP_COUNT * 4);
      const prng = mulberry32(9021);
      for (let i = 0; i < PRECIP_COUNT; i++) {
        drops[i * 4 + 0] = prng();
        drops[i * 4 + 1] = prng();
        drops[i * 4 + 2] = prng();
        // Stratified seed so intensity culling stays spatially uniform.
        drops[i * 4 + 3] = (i + prng()) / PRECIP_COUNT;
      }
      made.precipVao = gl.createVertexArray();
      gl.bindVertexArray(made.precipVao);
      made.precipQuadBuf = gl.createBuffer();
      gl.bindBuffer(gl.ARRAY_BUFFER, made.precipQuadBuf);
      gl.bufferData(gl.ARRAY_BUFFER, quad, gl.STATIC_DRAW);
      gl.enableVertexAttribArray(0);
      gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);
      made.precipInstBuf = gl.createBuffer();
      gl.bindBuffer(gl.ARRAY_BUFFER, made.precipInstBuf);
      gl.bufferData(gl.ARRAY_BUFFER, drops, gl.STATIC_DRAW);
      gl.enableVertexAttribArray(1);
      gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 0, 0);
      gl.vertexAttribDivisor(1, 1);
      gl.bindVertexArray(null);
      for (let i = 0; i <= SHADOW_UNIT; i++) {
        const isShadow = i === SHADOW_UNIT;
        const w = isShadow ? SHADOW_TEX_SIZE : LAYERS[i].w;
        const h = isShadow ? SHADOW_TEX_SIZE : LAYERS[i].h;
        const wrapT = isShadow ? gl.REPEAT : gl.CLAMP_TO_EDGE;
        const target = () => {
          const t = makeTarget(gl, w, h, gl.REPEAT, wrapT);
          made.targets.push(t);
          return t;
        };
        const cols = Math.ceil(w / TILE_W), rows = Math.ceil(h / TILE_H);
        made.units.push({
          index: i, w, h, cols, rows, tiles: cols * rows,
          A: target(), B: target(), S: target(), D: target(),
          fade: 1, fadeDur: 1, stage: null, snap: null,
        });
      }
      made.fallbackLayer = makeSolid(gl, [0, 0, 0, 0], gl.CLAMP_TO_EDGE);
      made.fallbackShadow = makeSolid(gl, [255, 255, 255, 255], gl.REPEAT);
      res = made;
    } catch (error) {
      for (const t of made.targets) { gl.deleteFramebuffer(t.fbo); gl.deleteTexture(t.tex); }
      for (const p of made.programs) gl.deleteProgram(p.program);
      if (made.noise) gl.deleteTexture(made.noise);
      if (made.vao) gl.deleteVertexArray(made.vao);
      if (made.precipVao) gl.deleteVertexArray(made.precipVao);
      if (made.precipQuadBuf) gl.deleteBuffer(made.precipQuadBuf);
      if (made.precipInstBuf) gl.deleteBuffer(made.precipInstBuf);
      throw error;
    } finally {
      restoreGL(gl, saved);
    }
    contextDirty = false;
    cold = true;
    ready = false;
  }

  build();

  const num = (v) => (v === null || v === undefined || v === '' ? null : (Number.isFinite(Number(v)) ? Number(v) : null));

  function updateWind() {
    const wa = params.windAngleDeg * DEG;
    const wx = Math.sin(wa) * params.windSpeed;
    const wz = -Math.cos(wa) * params.windSpeed;
    windVec = [wx, wz];
    const lateral = wx;
    for (let i = 0; i < LAYER_COUNT; i++) {
      omega[i] = lateral * LAYERS[i].sweep / SWEEP_REF_M;
    }
  }

  function effectiveSnowCover() {
    const S = SEASONS[params.season] || SEASONS.summer;
    return clamp(Math.max(params.snowCover, S.baseSnow) + (params.season === 'winter' && params.weather === 'snow' ? 0.12 : 0), 0, 1);
  }

  function resolvedArchetype() {
    return resolveArchetype(params.seed, params.archetype, params.weather);
  }

  function setSeed(nextSeed) {
    const s = normalizeSeed(nextSeed);
    if (s !== params.seed) {
      params.seed = s;
      compositionDirty = true;
    }
    return params.seed;
  }

  function randomizeSeed() {
    // Mix wall clock + current seed via hash so repeated clicks always jump to a fresh sky & archetype.
    const prevArch = resolvedArchetype();
    const raw = (Math.floor(Date.now() % 100000000) ^ Math.imul(params.seed, 1664525) ^ Math.floor(Math.random() * 0x7fffffff)) >>> 0;
    let next = normalizeSeed(hashSeed(raw, params.seed));
    if (params.archetype === 'auto') {
      // Ensure auto mode lands on a noticeably different archetype whenever pool has >1 entries.
      for (let attempt = 0; attempt < 6; attempt++) {
        if (resolveArchetype(next, 'auto', params.weather) !== prevArch) break;
        next = normalizeSeed(hashSeed(next, attempt + 17));
      }
    }
    params.seed = next;
    compositionDirty = true;
    return params.seed;
  }

  function applyWeatherState(payload) {
    if (!payload || typeof payload !== 'object') return getEnvironmentState();
    const src = payload.wmoCode !== undefined ? wmoToWeatherState(payload.wmoCode, payload) : payload;
    const patch = {};
    const prevArch = resolvedArchetype();

    if (typeof src.weather === 'string') {
      const wid = src.weather.trim().toLowerCase();
      const W = WEATHER_MODES[wid];
      if (W) {
        params.weather = W.id;
        params.overcast = W.overcast;
        params.fogBoost = W.fogBoost;
        params.wetness = W.wetness;
        params.snowCover = W.snowCover;
        params.precipType = W.precipType;
        params.precipIntensity = W.precipIntensity;
        params.visibilityKm = W.visibilityKm;
        patch.coverage = W.coverage;
        patch.cloudBaseM = W.cloudBaseM;
        patch.windSpeed = W.windSpeed;
        patch.windAngleDeg = W.windAngleDeg;
        patch.haze = W.haze;
        if (W.id === 'thunderstorm') {
          nextLightningAt = simTime + 1.8;
          lightningAge = 99;
        } else {
          lightning = 0;
          lightningAge = 99;
        }
      }
    }

    if (typeof src.season === 'string') {
      const sid = src.season.trim().toLowerCase();
      if (SEASONS[sid]) params.season = sid;
    }

    if (typeof src.tod === 'string') {
      const tid = src.tod.trim().toLowerCase();
      const T = TOD_MODES[tid];
      if (T) {
        params.tod = T.id;
        params.nightFactor = T.nightFactor;
        patch.sunElevationDeg = T.sunElevationDeg;
        patch.sunAzimuthDeg = T.sunAzimuthDeg;
        if (PRESET_DATA[T.basePreset] && T.basePreset !== params.preset) {
          params.preset = T.basePreset;
          presetChanged = true;
        }
      }
    }

    if (typeof src.style === 'string') patch.style = src.style;
    if (src.instantStyle) patch.instantStyle = true;
    if (src.seed !== undefined) patch.seed = src.seed;
    if (typeof src.archetype === 'string') patch.archetype = src.archetype;

    // Optional explicit telemetry/API overrides (e.g. from Open-Meteo / user sliders).
    const vis = num(src.visibilityKm);
    if (vis !== null) {
      params.visibilityKm = clamp(vis, 0.2, 50);
      params.fogBoost = clamp(smoothstep(10, 0.6, params.visibilityKm), 0, 1);
      if (src.haze === undefined) patch.haze = clamp(lerp(0.85, 2.2, params.fogBoost), 0.2, 2.5);
    }
    const pi = num(src.precipitationIntensity ?? src.precipIntensity);
    if (pi !== null) params.precipIntensity = clamp(pi, 0, 1);
    const wet = num(src.wetness);
    if (wet !== null) params.wetness = clamp(wet, 0, 1);
    const snw = num(src.snowCover);
    if (snw !== null) params.snowCover = clamp(snw, 0, 1);
    const ovc = num(src.overcast);
    if (ovc !== null) params.overcast = clamp(ovc, 0, 1);
    const fb = num(src.fogBoost);
    if (fb !== null) params.fogBoost = clamp(fb, 0, 1);

    for (const key of ['sunElevationDeg', 'sunAzimuthDeg', 'windSpeed', 'windAngleDeg', 'coverage', 'cloudBaseM', 'haze']) {
      if (src[key] !== undefined) patch[key] = src[key];
    }

    setParams(patch);
    if (resolvedArchetype() !== prevArch) compositionDirty = true;
    return getEnvironmentState();
  }

  function setParams(partial) {
    if (!partial || typeof partial !== 'object') return;
    const p = partial;
    if (typeof p.preset === 'string') {
      const id = p.preset.trim().toLowerCase();
      if (PRESET_DATA[id] && id !== params.preset) {
        const P = PRESET_DATA[id];
        Object.assign(params, {
          preset: id,
          sunElevationDeg: P.sunElev,
          sunAzimuthDeg: P.sunAz,
          windSpeed: P.windSpeed,
          windAngleDeg: P.windAngle,
          coverage: P.coverage,
          cloudBaseM: P.base,
          haze: P.haze,
        });
        // Keep tod/weather coherent when legacy presets are chosen directly.
        if (id === 'sunset') { params.tod = 'golden'; params.nightFactor = TOD_MODES.golden.nightFactor; }
        else if (id === 'alpine-dawn') { params.tod = 'dawn'; params.nightFactor = TOD_MODES.dawn.nightFactor; }
        else if (id === 'blue') { params.tod = 'blue'; params.nightFactor = 1.0; }
        else { params.tod = 'day'; params.nightFactor = 0.0; }
        if (id === 'storm') {
          params.weather = 'overcast';
          params.overcast = 0.72;
          params.fogBoost = 0.16;
          params.wetness = 0.18;
          params.precipType = 0;
          params.precipIntensity = 0;
        } else if (id === 'summer' || id === 'breeze' || id === 'sunset' || id === 'alpine-dawn') {
          params.weather = 'partly_cloudy';
          params.overcast = 0;
          params.fogBoost = 0;
          params.wetness = 0;
          params.snowCover = 0;
          params.precipType = 0;
          params.precipIntensity = 0;
        }
        presetChanged = true;
      }
    }
    if (typeof p.style === 'string') {
      const sid = p.style.trim().toLowerCase();
      if (SKY_STYLES[sid]) {
        params.style = sid;
        targetStyleWeights = SKY_STYLES[sid].weights.slice();
        if (p.instantStyle) {
          styleWeights[0] = targetStyleWeights[0];
          styleWeights[1] = targetStyleWeights[1];
          styleWeights[2] = targetStyleWeights[2];
        }
      }
    }
    if (p.seed !== undefined && p.seed !== null && p.seed !== '') {
      const nextSeed = normalizeSeed(p.seed);
      if (nextSeed !== params.seed) {
        params.seed = nextSeed;
        compositionDirty = true;
      }
    }
    if (typeof p.archetype === 'string') {
      const aid = p.archetype.trim().toLowerCase();
      if (SKY_ARCHETYPES[aid] && aid !== params.archetype) {
        params.archetype = aid;
        compositionDirty = true;
      }
    }
    const el = num(p.sunElevationDeg);
    const az = num(p.sunAzimuthDeg);
    if (el !== null) params.sunElevationDeg = clamp(el, 1, 80);
    if (az !== null) params.sunAzimuthDeg = mod(az + 180, 360) - 180;
    const ws = num(p.windSpeed);
    if (ws !== null) params.windSpeed = clamp(ws, 0, 30);
    const wa = num(p.windAngleDeg);
    if (wa !== null) params.windAngleDeg = mod(wa + 180, 360) - 180;
    let cov = num(p.coverage);
    if (cov !== null) {
      if (cov > 1.001) cov /= 100;
      params.coverage = clamp(cov, 0, 1);
    }
    const base = num(p.cloudBaseM);
    if (base !== null && base > 0) params.cloudBaseM = clamp(base, 600, 2800);
    const hz = num(p.haze);
    if (hz !== null) params.haze = clamp(hz, 0.2, 2.5);
    const alt = num(p.refAltitudeM);
    if (alt !== null) params.refAltitudeM = clamp(alt, -100, 3000);
    if (typeof p.quality === 'string' && QUALITY[p.quality.toLowerCase()]) {
      params.quality = p.quality.toLowerCase();
    }
    if (typeof p.morphTickMode === 'string' && MORPH_MODES.includes(p.morphTickMode)) {
      params.morphTickMode = p.morphTickMode;
    }
    if (typeof p.cloudsEnabled === 'boolean') {
      params.cloudsEnabled = p.cloudsEnabled;
    }
    if (typeof p.precipEnabled === 'boolean') {
      params.precipEnabled = p.precipEnabled;
    }
    sunW = computeSunDirection(params.sunElevationDeg, params.sunAzimuthDeg);
    palette = null;
    updateWind();
  }

  function currentPalette() {
    if (!palette) {
      const todBase = TOD_MODES[params.tod]?.basePreset;
      const baseKey = (todBase && PRESET_DATA[todBase]) ? todBase : params.preset;
      palette = gradePalette(PRESET_DATA[baseKey] || PRESET_DATA.summer, params.sunElevationDeg, {
        weather: params.weather,
        season: params.season,
        tod: params.tod,
        overcast: params.overcast,
        fogBoost: params.fogBoost,
        nightFactor: params.nightFactor,
      });
    }
    return palette;
  }

  setParams({ ...options, instantStyle: true });
  if (options.weather || options.season || options.tod || options.wmoCode !== undefined) {
    applyWeatherState({ ...options, instantStyle: true });
  }
  updateWind();

  function frameDelta(dtSec, nowSec) {
    const n = Number(nowSec);
    let dt = Number(dtSec);
    if (!Number.isFinite(dt)) dt = Number.isFinite(n) && lastNow !== null ? n - lastNow : 1 / 60;
    if (Number.isFinite(n)) lastNow = n;
    dt = clamp(Number.isFinite(dt) ? dt : 0, 0, 0.25);
    if (dt > 0) frameDt += (clamp(dt, 1 / 144, 1 / 8) - frameDt) * 0.08;
    return dt;
  }

  function advanceClocks(dt) {
    lastDt = dt;
    simTime += dt;
    // Smooth 0ms style interpolation (~220ms).
    const blend = dt > 0 ? 1 - Math.exp(-dt * 12) : 1;
    let sum = 0;
    for (let i = 0; i < 3; i++) {
      styleWeights[i] += (targetStyleWeights[i] - styleWeights[i]) * blend;
      sum += styleWeights[i];
    }
    if (sum > 1e-6) {
      styleWeights[0] /= sum; styleWeights[1] /= sum; styleWeights[2] /= sum;
    }

    for (let i = 0; i < LAYER_COUNT; i++) {
      theta[i] = mod(theta[i] + omega[i] * dt, LAYERS[i].period);
    }
    const [wx, wz] = windVec;
    for (let c = 0; c < 3; c++) {
      const k = SHADOW_FACTORS[c] * dt / SHADOW_SCALES[c];
      shadowShift[c][0] = mod(shadowShift[c][0] - wx * k, 1);
      shadowShift[c][1] = mod(shadowShift[c][1] - wz * k, 1);
    }
    evo = mod(evo + dt, 1e6);

    // Subtle periodic distant sheet-lightning double-flicker during thunderstorms.
    if (params.weather === 'thunderstorm') {
      if (simTime >= nextLightningAt) {
        lightningAge = 0;
        const jitter = 4.2 + ((Math.sin(simTime * 12.7) * 0.5 + 0.5) * 4.4);
        nextLightningAt = simTime + jitter;
      }
      lightningAge += dt;
      if (lightningAge < 0.72) {
        const p1 = Math.exp(-Math.pow((lightningAge - 0.05) / 0.045, 2));
        const p2 = 0.72 * Math.exp(-Math.pow((lightningAge - 0.20) / 0.075, 2));
        const tail = 0.22 * Math.exp(-Math.max(0, lightningAge - 0.24) * 5.2);
        lightning = clamp(p1 + p2 + tail, 0, 1);
      } else {
        lightning = 0;
      }
    } else {
      lightning = 0;
    }
  }

  const layerShift = (i) => mod(-theta[i] / LAYERS[i].period, 1);

  function compFor(snap) {
    const covBucket = Math.round(clamp(snap.coverage, 0, 1) * 12);
    const key = `${snap.seed}|${snap.resolvedArchetype}|${Math.round(snap.base / 50)}|${covBucket}|${snap.preset}`;
    let c = compCache.get(key);
    if (!c) {
      c = buildSeededComposition(snap.seed, snap.resolvedArchetype, snap.base, snap.coverage, PRESET_DATA[snap.preset] || PRESET_DATA.summer);
      compCache.set(key, c);
      if (compCache.size > 48) {
        const oldest = compCache.keys().next().value;
        compCache.delete(oldest);
      }
    }
    return c;
  }

  function makeSnap(index, quality, lead) {
    const thetaAt = index < LAYER_COUNT ? mod(theta[index] + omega[index] * lead, LAYERS[index].period) : 0;
    const rArch = resolvedArchetype();
    return {
      preset: params.preset,
      weather: params.weather,
      seed: params.seed,
      archetype: params.archetype,
      resolvedArchetype: rArch,
      seedOff: seedOffsetsFor(params.seed),
      traits: archetypeTraits(rArch, params.coverage, params.weather),
      sunW: sunW.slice(),
      coverage: params.coverage,
      base: params.cloudBaseM,
      quality,
      scroll: mod((evo + lead) * RISE_SPEED, 8000),
      theta: thetaAt,
    };
  }

  function setCommon(prog, unit, snap, q) {
    const u = prog.u, P = PRESET_DATA[snap.preset] || PRESET_DATA.summer;
    const L = unit.index < LAYER_COUNT ? LAYERS[unit.index] : null;
    gl.useProgram(prog.program);
    if (u.uNoise) gl.uniform1i(u.uNoise, 0);
    if (u.uRes) gl.uniform2f(u.uRes, unit.w, unit.h);
    if (u.uScroll) gl.uniform1f(u.uScroll, snap.scroll);
    if (u.uRefAltitude) gl.uniform1f(u.uRefAltitude, params.refAltitudeM);
    if (u.uOptics) gl.uniform4f(u.uOptics, P.heroAmp, P.localAmp, P.viewSigma, P.lightSigma);
    if (u.uQuality) gl.uniform3i(u.uQuality, q[0], q[1], q[2]);
    if (u.uHazePerM) gl.uniform1f(u.uHazePerM, P.hazePerM);
    if (u.uSeedOffset) {
      const sOff = snap.seedOff;
      gl.uniform4f(u.uSeedOffset, sOff.uv[0], sOff.uv[1], sOff.uv[2], sOff.azPhase);
    }
    if (u.uMacroParams) {
      const tr = snap.traits;
      gl.uniform4f(u.uMacroParams, snap.coverage, tr.deckBoost, tr.coalesce, tr.cirrusBoost);
    }
    if (L) {
      if (u.uPeriod) gl.uniform1f(u.uPeriod, L.period);
      if (u.uElRange) gl.uniform2f(u.uElRange, L.el[0], L.el[1]);
      if (u.uTexelRad) gl.uniform1f(u.uTexelRad, L.texelRad);
    }
    return P;
  }

  function setupUnit(unit, snap, q) {
    const i = unit.index;
    const sOff = snap.seedOff;
    const tr = snap.traits;
    if (i === 1) {
      const prog = res.hero, u = prog.u;
      const P = setCommon(prog, unit, snap, q);
      const c = compFor(snap);
      if (u.uLocal) gl.uniform4f(u.uLocal, snap.base, P.puffRadius, P.aspect, snap.coverage);
      if (u.uAlphaScale) gl.uniform1f(u.uAlphaScale, smoothstep(0.0, 0.12, snap.coverage));
      if (u.uHeroCount) gl.uniform1i(u.uHeroCount, c.heroCount);
      if (u.uHeroA) gl.uniform4fv(u.uHeroA, c.heroA);
      if (u.uHeroB) gl.uniform4fv(u.uHeroB, c.heroB);
      if (u.uHeroC) gl.uniform4fv(u.uHeroC, c.heroC);
      if (u.uLobes) gl.uniform4fv(u.uLobes, c.lobes);
      const period = LAYERS[1].period;
      const suns = new Float32Array(MAX_HEROES * 3);
      for (let h = 0; h < c.heroCount; h++) {
        const k = Math.round(-(c.heroAz[h] + snap.theta) / period);
        suns.set(rotAz(snap.sunW, -(snap.theta + k * period)), h * 3);
      }
      if (u.uHeroSun) gl.uniform3fv(u.uHeroSun, suns);
      if (u.uVeil) gl.uniform4fv(u.uVeil, c.veil);
      if (u.uVeilY) gl.uniform1f(u.uVeilY, c.veilY);
      if (u.uBank) gl.uniform1f(u.uBank, P.bank * tr.bankScale * lerp(0.55, 1.35, smoothstep(0.15, 0.90, snap.coverage)));
    } else if (i === 2 || i === 3) {
      const cfg = PUFF_LAYERS[i];
      const prog = res.puff, u = prog.u;
      const P = setCommon(prog, unit, snap, q);
      const pOff = i === 2 ? sOff.puff2 : sOff.puff3;
      const effCov = clamp(snap.coverage * cfg.cov * lerp(0.88, 1.30, tr.coalesce), 0, 1);
      if (u.uLocal) gl.uniform4f(u.uLocal, snap.base, P.puffRadius, P.aspect, effCov);
      if (u.uAlphaScale) gl.uniform1f(u.uAlphaScale, 1);
      if (u.uRings) gl.uniform4fv(u.uRings, cfg.ringData);
      if (u.uRingCount) gl.uniform1i(u.uRingCount, cfg.rings.length);
      if (u.uField) gl.uniform4f(u.uField, cfg.fs, cfg.seed[0] + pOff[0], cfg.seed[1] + pOff[1], cfg.slice);
      if (u.uSunW) gl.uniform3fv(u.uSunW, snap.sunW);
      if (u.uTheta) gl.uniform1f(u.uTheta, snap.theta);
      if (u.uSunScale) gl.uniform1f(u.uSunScale, i === 3 ? P.nearSun : 1);
    } else if (i === 0) {
      const prog = res.cirrus, u = prog.u;
      const P = setCommon(prog, unit, snap, q);
      if (u.uLocal) gl.uniform4f(u.uLocal, snap.base, P.puffRadius, P.aspect, snap.coverage);
      if (u.uAlphaScale) gl.uniform1f(u.uAlphaScale, lerp(0.58, 1.15, clamp(snap.coverage / 0.6, 0, 1)));
      if (u.uCirrus) gl.uniform4f(u.uCirrus, P.cirrus, 0.13, 0.71, 0);
    } else {
      const prog = res.shadow, u = prog.u;
      const P = setCommon(prog, unit, snap, q);
      if (u.uLocal) gl.uniform4f(u.uLocal, snap.base, P.puffRadius, P.aspect, snap.coverage);
      if (u.uSunW) gl.uniform3fv(u.uSunW, snap.sunW);
      if (u.uShadowK) gl.uniform4f(u.uShadowK, clamp(snap.coverage * 2.2, 0, 1), P.shadowSigma, P.shadowSigma, 0);
      if (u.uSeedG) gl.uniform4f(u.uSeedG, PUFF_LAYERS[2].seed[0] + sOff.puff2[0], PUFF_LAYERS[2].seed[1] + sOff.puff2[1], PUFF_LAYERS[2].fs, 0);
      if (u.uSeedB) gl.uniform4f(u.uSeedB, PUFF_LAYERS[3].seed[0] + sOff.puff3[0], PUFF_LAYERS[3].seed[1] + sOff.puff3[1], PUFF_LAYERS[3].fs, 0);
    }
  }

  function bindNoise() {
    gl.activeTexture(gl.TEXTURE0);
    gl.bindTexture(gl.TEXTURE_2D, null);
    gl.bindTexture(gl.TEXTURE_3D, res.noise);
  }

  function drawTiles(unit, target, first, count) {
    gl.bindFramebuffer(gl.FRAMEBUFFER, target.fbo);
    gl.viewport(0, 0, unit.w, unit.h);
    gl.enable(gl.SCISSOR_TEST);
    for (let k = first; k < first + count; k++) {
      const x = (k % unit.cols) * TILE_W, y = Math.floor(k / unit.cols) * TILE_H;
      const w = Math.min(TILE_W, unit.w - x), h = Math.min(TILE_H, unit.h - y);
      gl.scissor(x, y, w, h);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
      bakePxThisFrame += w * h;
    }
    gl.disable(gl.SCISSOR_TEST);
  }

  function startStage(unit, burst) {
    const q = QUALITY[params.quality] || QUALITY.balanced;
    const mode = params.morphTickMode;
    const frames = burst ? Math.ceil(unit.tiles / BURST_TILES) : unit.tiles * (mode === 'slow' ? 3 : 1);
    const lead = frames * frameDt + (burst ? BURST_FADE : MORPH_FADE[mode]) * 0.5;
    unit.stage = { snap: makeSnap(unit.index, params.quality, lead), q, done: 0, burst };
  }

  function bakeStage(unit, count) {
    const st = unit.stage;
    const n = Math.min(count, unit.tiles - st.done);
    if (n <= 0) return 0;
    setupUnit(unit, st.snap, st.q);
    drawTiles(unit, unit.S, st.done, n);
    st.done += n;
    activeBakeLayer = unit.index;
    return n;
  }

  function promote(unit, dur) {
    if (unit.fade < 1) {
      [unit.A, unit.B, unit.S, unit.D] = [unit.D, unit.S, unit.A, unit.B];
    } else {
      [unit.A, unit.B, unit.S] = [unit.B, unit.S, unit.A];
    }
    unit.snap = unit.stage.snap;
    unit.stage = null;
    unit.fade = 0;
    unit.fadeDur = dur;
  }

  function previewAll() {
    for (const unit of res.units) {
      const snap = makeSnap(unit.index, params.quality, 0);
      setupUnit(unit, snap, PREVIEW_QUALITY);
      gl.bindFramebuffer(gl.FRAMEBUFFER, unit.B.fbo);
      gl.viewport(0, 0, unit.w, unit.h);
      gl.enable(gl.SCISSOR_TEST);
      for (let y = 0; y < unit.h; y += TILE_H) {
        gl.scissor(0, y, unit.w, Math.min(TILE_H, unit.h - y));
        gl.drawArrays(gl.TRIANGLES, 0, 3);
      }
      gl.disable(gl.SCISSOR_TEST);
      bakePxThisFrame += unit.w * unit.h;
      unit.snap = { ...snap, quality: 'preview' };
      unit.fade = 1;
      unit.stage = null;
    }
    for (const unit of res.units) startStage(unit, true);
    activeBakeLayer = 1;
    ready = true;
  }

  function differs(unit, snap) {
    if (snap.preset !== params.preset || snap.quality !== params.quality) return true;
    if (snap.seed !== params.seed || snap.resolvedArchetype !== resolvedArchetype()) return true;
    if (Math.abs(snap.coverage - params.coverage) > 0.02) return true;
    if (Math.abs(snap.base - params.cloudBaseM) > 25) return true;
    return unit.index !== 0 && angleBetween(snap.sunW, sunW) > SUN_REBAKE_RAD;
  }

  function scheduleChanges() {
    for (const unit of res.units) {
      const ref = unit.stage ? unit.stage.snap : unit.snap;
      if (!ref || !differs(unit, ref)) continue;
      if (!unit.stage || !unit.stage.burst) startStage(unit, true);
    }
  }

  function runBakes() {
    let budget = BURST_TILES;
    let bursting = false;
    for (const index of BURST_ORDER) {
      const unit = res.units[index];
      if (!unit.stage || !unit.stage.burst) continue;
      bursting = true;
      if (budget <= 0) continue;
      budget -= bakeStage(unit, budget);
      if (unit.stage.done >= unit.tiles) promote(unit, BURST_FADE);
    }
    if (bursting) return;
    const mode = params.morphTickMode;
    if (mode === 'off') return;
    if (mode === 'slow' && (morphTick++ % 3) !== 0) return;
    const unit = res.units[ROUND_ROBIN[rr]];
    if (!unit.stage) startStage(unit, false);
    bakeStage(unit, 1);
    if (unit.stage.done >= unit.tiles) {
      promote(unit, MORPH_FADE[mode]);
      morphCycleCount++;
      rr = (rr + 1) % ROUND_ROBIN.length;
    }
  }

  function updateFades(dt) {
    const prog = res.mix, u = prog.u;
    let bound = false;
    for (const unit of res.units) {
      if (unit.fade >= 1) continue;
      unit.fade = Math.min(1, unit.fade + (dt > 0 ? dt / unit.fadeDur : 0));
      if (unit.fade >= 1) continue;
      if (!bound) {
        gl.useProgram(prog.program);
        if (u.uA) gl.uniform1i(u.uA, 0);
        if (u.uB) gl.uniform1i(u.uB, 1);
        bound = true;
      }
      const f = unit.fade;
      if (u.uMix) gl.uniform1f(u.uMix, f * f * (3 - 2 * f));
      gl.activeTexture(gl.TEXTURE0);
      gl.bindTexture(gl.TEXTURE_2D, unit.A.tex);
      gl.activeTexture(gl.TEXTURE1);
      gl.bindTexture(gl.TEXTURE_2D, unit.B.tex);
      gl.bindFramebuffer(gl.FRAMEBUFFER, unit.D.fbo);
      gl.viewport(0, 0, unit.w, unit.h);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
      compositePxThisFrame += unit.w * unit.h;
    }
    if (bound) {
      gl.activeTexture(gl.TEXTURE1);
      gl.bindTexture(gl.TEXTURE_2D, null);
      gl.activeTexture(gl.TEXTURE0);
      gl.bindTexture(gl.TEXTURE_2D, null);
    }
  }

  function recordStats() {
    pxSum -= pxHistory[pxHead];
    pxHistory[pxHead] = bakePxThisFrame;
    pxSum += bakePxThisFrame;
    pxHead = (pxHead + 1) % STATS_WINDOW;
    pxFilled = Math.min(pxFilled + 1, STATS_WINDOW);
  }

  function stepBake(dtSec, nowSec) {
    const started = nowMs();
    bakePxThisFrame = 0;
    compositePxThisFrame = 0;
    activeBakeLayer = -1;
    if (disposed) return;
    if (gl.isContextLost()) {
      contextDirty = true;
      return;
    }
    if (contextDirty || !res) {
      destroyResources();
      try {
        build();
      } catch (error) {
        if (gl.isContextLost()) { contextDirty = true; return; }
        throw error;
      }
    }
    const dt = frameDelta(dtSec, nowSec);
    advanceClocks(dt);
    if (!params.cloudsEnabled && ready) {
      recordStats();
      bakeMs = nowMs() - started;
      return;
    }
    let saved = null;
    try {
      saved = saveGL(gl);
      for (const c of SAVE_CAPS) gl.disable(gl[c]);
      gl.colorMask(true, true, true, true);
      gl.bindVertexArray(res.vao);
      gl.activeTexture(gl.TEXTURE1);
      gl.bindTexture(gl.TEXTURE_2D, null);
      bindNoise();
      if (cold || presetChanged || compositionDirty) {
        if (compositionDirty) {
          theta[0] = 0; theta[1] = 0; theta[2] = 0; theta[3] = 0;
        }
        previewAll();
        cold = false;
        presetChanged = false;
        compositionDirty = false;
      } else {
        scheduleChanges();
        runBakes();
      }
      updateFades(dt);
    } finally {
      restoreGL(gl, saved);
    }
    recordStats();
    bakeMs = nowMs() - started;
  }

  function displayTexture(index) {
    if (!res || contextDirty || disposed) return null;
    if (!ready) return index === SHADOW_UNIT ? res.fallbackShadow : res.fallbackLayer;
    const unit = res.units[index];
    return unit.fade < 1 ? unit.D.tex : unit.B.tex;
  }

  function bindSamplers(glArg, program, firstTextureUnit = 0) {
    const g = glArg || gl;
    const prog = typeof WebGLProgram !== 'undefined' && program instanceof WebGLProgram
      ? program : (program && program.program) || program;
    if (!prog || !g || g.isContextLost()) return 5;
    const first = Math.max(0, Math.floor(finite(Number(firstTextureUnit), 0)));
    let loc = locCache.get(prog);
    if (!loc) {
      loc = {};
      for (const name of SNIPPET_UNIFORMS) loc[name] = g.getUniformLocation(prog, name);
      locCache.set(prog, loc);
    }
    const active = g.getParameter(g.ACTIVE_TEXTURE);
    g.useProgram(prog);
    for (let k = 0; k < 5; k++) {
      g.activeTexture(g.TEXTURE0 + first + k);
      g.bindTexture(g.TEXTURE_2D, displayTexture(k));
    }
    g.activeTexture(active);
    ['uCloudLayer0', 'uCloudLayer1', 'uCloudLayer2', 'uCloudLayer3', 'uCloudShadowMap'].forEach((name, k) => {
      if (loc[name] != null) g.uniform1i(loc[name], first + k);
    });

    const P = PRESET_DATA[params.preset] || PRESET_DATA.summer;
    const pal = currentPalette();
    const seasonObj = SEASONS[params.season] || SEASONS.summer;
    const snowCov = effectiveSnowCover();
    const rainInt = params.precipType === 1 ? params.precipIntensity : 0.0;
    if (loc.uLayerShift != null) g.uniform4f(loc.uLayerShift, layerShift(0), layerShift(1), layerShift(2), layerShift(3));
    if (loc.uSunDir != null) g.uniform3fv(loc.uSunDir, sunW);
    if (loc.uWindVec != null) g.uniform4f(loc.uWindVec, windVec[0], windVec[1], params.windSpeed, simTime);
    if (loc.uGroundFog != null) g.uniform4f(loc.uGroundFog, pal.hazeColor[0], pal.hazeColor[1], pal.hazeColor[2], pal.fogDensity);
    if (loc.uSkyTint != null) g.uniform4f(loc.uSkyTint, pal.ambientSky[0], pal.ambientSky[1], pal.ambientSky[2], pal.exposure);
    if (loc.uHaze != null) g.uniform1f(loc.uHaze, params.haze);
    if (loc.uStyleWeights != null) g.uniform3fv(loc.uStyleWeights, styleWeights);
    if (loc.uCloudsEnabled != null) g.uniform1f(loc.uCloudsEnabled, params.cloudsEnabled ? 1.0 : 0.0);
    if (loc.uWeatherEnv != null) g.uniform4f(loc.uWeatherEnv, params.wetness, snowCov, rainInt, lightning);
    if (loc.uAtmosphereExt != null) g.uniform4f(loc.uAtmosphereExt, params.fogBoost, params.overcast, params.nightFactor, params.precipType);
    if (loc.uSeasonTint != null) g.uniform4f(loc.uSeasonTint, seasonObj.tint[0], seasonObj.tint[1], seasonObj.tint[2], seasonObj.numId);
    if (loc.uCloudMacro != null) {
      const rArch = resolvedArchetype();
      const tr = archetypeTraits(rArch, params.coverage, params.weather);
      const sOff = seedOffsetsFor(params.seed);
      g.uniform4f(loc.uCloudMacro, params.coverage, tr.deckBoost, sOff.macroPhase[0], sOff.macroPhase[1]);
    }

    for (const [name, value] of [
      ['uCloudZenith', pal.zenith], ['uCloudMid', pal.mid], ['uCloudHorizon', pal.horizon],
      ['uCloudHaze', pal.hazeColor], ['uCloudSunColor', pal.cloudSun], ['uCloudAmbTop', pal.ambTop],
      ['uCloudAmbBottom', pal.ambBottom], ['uCloudBounce', pal.bounce], ['uCloudSunGlow', pal.sunGlow],
    ]) {
      if (loc[name] != null) g.uniform3fv(loc[name], value);
    }
    if (loc.uCloudLook != null) g.uniform4f(loc.uCloudLook, P.silver, P.shafts, P.mist, pal.sunDisk);
    if (loc.uCloudShadowShift != null) {
      g.uniform2fv(loc.uCloudShadowShift, new Float32Array([
        shadowShift[0][0], shadowShift[0][1],
        shadowShift[1][0], shadowShift[1][1],
        shadowShift[2][0], shadowShift[2][1],
      ]));
    }
    return 5;
  }

  // Draws full-viewport sky backdrop at far depth (z = 1.0) with depthFunc(LEQUAL)
  // so hardware Early-Z skips all foreground occluded pixels.
  function drawSkyBackdrop(camera) {
    if (!res || disposed || gl.isContextLost()) return 0;
    const prog = res.backdrop;
    gl.enable(gl.DEPTH_TEST);
    gl.depthFunc(gl.LEQUAL);
    gl.depthMask(false);
    gl.disable(gl.CULL_FACE);
    gl.disable(gl.BLEND);
    gl.useProgram(prog.program);
    gl.bindVertexArray(res.vao);
    bindSamplers(gl, prog.program, 0);
    gl.uniform3fv(prog.u.uCamForward, camera.forward);
    gl.uniform3fv(prog.u.uCamRight, camera.right);
    gl.uniform3fv(prog.u.uCamUp, camera.up);
    gl.uniform2f(prog.u.uCamTan, camera.tanHalfX, camera.tanHalfY);
    gl.drawArrays(gl.TRIANGLES, 0, 3);
    gl.depthMask(true);
    gl.depthFunc(gl.LESS);
    return 1;
  }

  // Ultra-lightweight instanced 3D rain/snow pass (1 DC when raining/snowing, 0 DC when dry or disabled).
  function drawPrecipitation(camera, enabled = params.precipEnabled) {
    if (!enabled || !res || disposed || gl.isContextLost()) return 0;
    if (params.precipType < 0.5 || params.precipIntensity <= 0.01) return 0;
    const prog = res.precip;
    const u = prog.u;
    const pal = currentPalette();
    gl.enable(gl.DEPTH_TEST);
    gl.depthFunc(gl.LESS);
    gl.depthMask(false);
    gl.disable(gl.CULL_FACE);
    gl.enable(gl.BLEND);
    gl.blendFunc(gl.SRC_ALPHA, gl.ONE_MINUS_SRC_ALPHA);
    gl.useProgram(prog.program);
    gl.bindVertexArray(res.precipVao);
    if (u.uViewProj) gl.uniformMatrix4fv(u.uViewProj, false, camera.viewProj);
    if (u.uCamPos) gl.uniform3fv(u.uCamPos, camera.eye);
    if (u.uCamRight) gl.uniform3fv(u.uCamRight, camera.right);
    if (u.uCamUp) gl.uniform3fv(u.uCamUp, camera.up);
    if (u.uWindVec) gl.uniform4f(u.uWindVec, windVec[0], windVec[1], params.windSpeed, simTime);
    if (u.uPrecipParams) gl.uniform4f(u.uPrecipParams, params.precipType, params.precipIntensity, lightning, params.nightFactor);
    if (u.uSkyTintRGB) gl.uniform3fv(u.uSkyTintRGB, pal.ambientSky);
    if (u.uSunColor) gl.uniform3fv(u.uSunColor, pal.sunColor);
    gl.drawArraysInstanced(gl.TRIANGLES, 0, 6, PRECIP_COUNT);
    gl.disable(gl.BLEND);
    gl.depthMask(true);
    gl.bindVertexArray(null);
    return 1;
  }

  // Draws the 4 cloud layer alpha strips + 3-channel parallax shadow map in screen space.
  function drawLayerMapsDebug(layout, timeSec = simTime) {
    if (!res || disposed || gl.isContextLost() || !layout) return 0;
    const prog = res.debug;
    const du = prog.u;
    const info = getDebugInfo();
    const prevVp = gl.getParameter(gl.VIEWPORT);
    let draws = 0;

    gl.disable(gl.DEPTH_TEST);
    gl.disable(gl.CULL_FACE);
    gl.disable(gl.BLEND);
    gl.useProgram(prog.program);
    gl.bindVertexArray(res.vao);
    gl.activeTexture(gl.TEXTURE0);
    gl.uniform1i(du.uDTex, 0);
    gl.uniform1f(du.uDTime, timeSec);
    const textures = info.layerTextures || [];
    const shifts = info.layerShifts || [];
    const progress = info.tileCount ? Math.min(1, (info.tilesDone || 0) / info.tileCount) : 0;

    for (let i = 0; i < Math.min(LAYER_COUNT, layout.layers.length); i++) {
      const tex = textures[i];
      if (!tex) continue;
      const [x, y, w, h] = layout.layers[i];
      gl.viewport(x, y, w, h);
      gl.bindTexture(gl.TEXTURE_2D, tex);
      gl.uniform1i(du.uDMode, 0);
      gl.uniform2f(du.uDSize, w, h);
      gl.uniform1f(du.uDCursor, Number(shifts[i]) || 0);
      gl.uniform1f(du.uDActive, info.activeBakeLayer === i ? 1 : 0);
      gl.uniform1f(du.uDProgress, progress);
      gl.uniform3fv(du.uDTint, LAYER_TINTS[i % LAYER_TINTS.length]);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
      draws++;
    }
    if (info.shadowTexture && layout.shadow) {
      const [x, y, w, h] = layout.shadow;
      gl.viewport(x, y, w, h);
      gl.bindTexture(gl.TEXTURE_2D, info.shadowTexture);
      gl.uniform1i(du.uDMode, 1);
      gl.uniform2f(du.uDSize, w, h);
      gl.uniform1f(du.uDActive, 0);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
      draws++;
    }
    gl.bindTexture(gl.TEXTURE_2D, null);
    if (prevVp) gl.viewport(prevVp[0], prevVp[1], prevVp[2], prevVp[3]);
    return draws;
  }

  function getSunDirection() {
    return sunW.slice();
  }

  function getPaletteColors() {
    const pal = currentPalette();
    return {
      zenith: pal.zenith.slice(),
      mid: pal.mid.slice(),
      horizon: pal.horizon.slice(),
      fogColor: pal.hazeColor.slice(),
      sunColor: pal.sunColor.slice(),
      ambientColor: pal.ambientSky.slice(),
      sunGlow: pal.sunGlow.slice(),
      exposure: pal.exposure,
      fogDensity: pal.fogDensity,
    };
  }

  function getEnvironmentState() {
    const pal = currentPalette();
    const seasonObj = SEASONS[params.season] || SEASONS.summer;
    return {
      time: simTime,
      dt: lastDt,
      preset: params.preset,
      weather: params.weather,
      season: params.season,
      tod: params.tod,
      style: params.style,
      seed: params.seed,
      archetype: params.archetype,
      resolvedArchetype: resolvedArchetype(),
      styleWeights: styleWeights.slice(),
      sunDir: sunW.slice(),
      sunColor: pal.sunColor.slice(),
      ambientColor: pal.ambientSky.slice(),
      fogColor: pal.hazeColor.slice(),
      fogDensity: pal.fogDensity,
      zenith: pal.zenith.slice(),
      horizon: pal.horizon.slice(),
      haze: params.haze,
      exposure: pal.exposure,
      windVec: windVec.slice(),
      windSpeed: params.windSpeed,
      windAngleDeg: params.windAngleDeg,
      coverage: params.coverage,
      cloudBaseM: params.cloudBaseM,
      cloudsEnabled: params.cloudsEnabled,
      precipEnabled: params.precipEnabled,
      wetness: params.wetness,
      snowCover: effectiveSnowCover(),
      rainIntensity: params.precipType === 1 ? params.precipIntensity : 0,
      precipType: params.precipType,
      precipIntensity: params.precipIntensity,
      overcast: params.overcast,
      fogBoost: params.fogBoost,
      nightFactor: params.nightFactor,
      visibilityKm: params.visibilityKm,
      lightning,
      seasonTint: seasonObj.tint.slice(),
    };
  }

  function getDebugInfo() {
    const unit = res ? res.units[activeBakeLayer >= 0 ? activeBakeLayer : ROUND_ROBIN[rr]] : null;
    const warming = cold || presetChanged || compositionDirty || (!!res && res.units.some(u => u.stage && u.stage.burst));
    return {
      layerTextures: [0, 1, 2, 3].map(displayTexture),
      shadowTexture: displayTexture(SHADOW_UNIT),
      layerShifts: [0, 1, 2, 3].map(layerShift),
      activeBakeLayer,
      tilesDone: unit && unit.stage ? unit.stage.done : 0,
      tileCount: unit ? unit.tiles : 0,
      bakePxThisFrame,
      avgBakePxPerFrame: pxFilled ? pxSum / pxFilled : 0,
      isWarmingUp: warming,
      morphCycleCount,
      morphTickMode: params.morphTickMode,
      quality: params.quality,
      style: params.style,
      preset: params.preset,
      seed: params.seed,
      archetype: params.archetype,
      resolvedArchetype: resolvedArchetype(),
      skySize: [CLOUD_TEX_WIDTH, CLOUD_TEX_HEIGHT],
      shadowSize: SHADOW_TEX_SIZE,
      compositePxThisFrame,
      bakeMs,
    };
  }

  function dispose() {
    if (disposed) return;
    destroyResources();
    if (canvas && typeof canvas.removeEventListener === 'function') {
      canvas.removeEventListener('webglcontextlost', onLost);
    }
    disposed = true;
  }

  return {
    setParams,
    applyWeatherState,
    setSeed,
    randomizeSeed,
    stepBake,
    bindSamplers,
    drawSkyBackdrop,
    drawPrecipitation,
    drawLayerMapsDebug,
    getEnvironmentState,
    getSunDirection,
    getPaletteColors,
    getDebugInfo,
    dispose,
  };
}
