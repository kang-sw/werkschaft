// Ground-agnostic dynamic Sky & Cloud Base (v4).
// Generalized from ocean-terrace-v3-layered/clouds.js:
// - 4 wrap-seamless 2D cloud layers (cirrus, hero cumulonimbus, mid cumulus bank, near puffs)
//   swept at frame rate via UV offsets + low-tick incremental tile morph baking.
// - 256x256 3-scale RGB parallax cloud shadow map synced with the exact same wind vector.
// - 0ms uniform-driven style axis (realistic / dramatic / painterly) requiring zero re-bakes.
// - Ground-agnostic environment contract shared with any swappable ground module.

import { clamp, finite, lerp, mod, smoothstep, DEG, TAU } from './math-utils.js';
import {
  CLOUD_TEX_WIDTH, CLOUD_TEX_HEIGHT, SHADOW_TEX_SIZE, SHADOW_EXTENT_M,
  LAYER_COUNT, MAX_HEROES, MAX_LOBES, NOISE_SIZE, LAYERS, SHADOW_SCALES, SHADOW_FACTORS,
  SKY_BASE_GLSL, SNIPPET_UNIFORMS,
  FULLSCREEN_VERTEX, SKY_BACKDROP_VERTEX, SKY_BACKDROP_FRAGMENT,
  NOISE_FRAGMENT, HERO_FRAGMENT, PUFF_FRAGMENT, CIRRUS_FRAGMENT,
  SHADOW_FRAGMENT, MIX_FRAGMENT, DEBUG_LAYER_FRAGMENT,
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

// Hero cloud lobe templates in km: [lateral, altitude, depth, radius] (authored for 1.2 km base).
const NYUDO = [
  [0.0, 2.1, 0.0, 2.35], [-2.15, 1.95, 0.45, 1.65], [2.25, 2.0, -0.35, 1.75],
  [0.75, 2.3, 1.55, 1.55], [-0.95, 2.2, -1.45, 1.55],
  [-0.3, 3.75, 0.3, 1.95], [1.95, 3.45, 0.55, 1.4], [2.65, 4.5, 0.15, 1.1],
  [-1.85, 3.4, 0.0, 1.3],
  [-0.2, 5.2, 0.1, 1.7], [-1.35, 5.6, 0.45, 1.1], [1.0, 5.75, 0.3, 1.15],
  [-0.35, 6.6, 0.2, 1.3], [-1.1, 7.05, 0.3, 0.92], [0.65, 7.1, 0.2, 0.95],
  [-0.2, 7.55, 0.4, 0.8], [0.2, 6.9, 1.05, 0.85],
];
const CONGESTUS = [
  [0.0, 1.95, 0.0, 1.35], [-1.35, 1.85, 0.3, 1.0], [1.3, 1.95, -0.2, 1.05],
  [2.25, 1.75, 0.35, 0.72], [-0.4, 2.95, 0.2, 1.05], [0.75, 3.15, 0.1, 0.85],
  [-1.2, 2.75, 0.0, 0.72], [0.1, 3.75, 0.15, 0.62],
];
const TOWER = [
  [0.0, 2.0, 0.0, 1.75], [1.55, 2.3, 0.0, 1.0], [-1.65, 2.15, 0.2, 1.1],
  [-0.25, 3.5, 0.0, 1.35], [0.35, 4.65, 0.0, 1.05], [-0.45, 5.45, 0.2, 0.82],
  [0.25, 5.95, 0.1, 0.66],
];
const CUMULUS = [
  [0.0, 1.75, 0.0, 0.95], [-0.95, 1.62, 0.25, 0.7], [0.9, 1.68, -0.2, 0.75],
  [-0.3, 2.35, 0.15, 0.7], [0.45, 2.5, 0.05, 0.6], [0.05, 2.92, 0.1, 0.45],
];
const CUMULUS_B = [
  [0.0, 1.7, 0.0, 0.85], [-0.8, 1.6, 0.2, 0.65], [0.75, 1.75, 0.0, 0.7],
  [1.5, 1.55, 0.3, 0.5], [0.2, 2.3, 0.1, 0.6], [-0.45, 2.15, -0.1, 0.5],
];

// Ground-agnostic atmospheric presets (linear HDR palettes + cloud formations).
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
    heroes: [
      { t: NYUDO, az: 22, dist: 16000, sx: 1.12, sy: 1.08, amp: 950, veil: true },
      { t: CONGESTUS, az: -28, dist: 13000, sx: 1.15, sy: 1.1, amp: 600 },
      { t: TOWER, az: -50, dist: 30000, amp: 700 },
      { t: CUMULUS, az: 48, dist: 17500, sx: 1.4, amp: 450 },
      { t: CUMULUS_B, az: -6, dist: 34000, sx: 1.6, sy: 1.1, amp: 450 },
      { t: TOWER, az: 78, dist: 26000, sx: 0.95, sy: 0.9, mirror: true, amp: 650 },
    ],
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
    heroes: [
      { t: NYUDO, az: 22, dist: 20500, sx: 1.2, sy: 0.92, amp: 900, veil: true },
      { t: CONGESTUS, az: -32, dist: 19000, amp: 560 },
      { t: TOWER, az: 48, dist: 40000, sy: 0.85, amp: 650 },
      { t: CUMULUS_B, az: -3, dist: 36000, sx: 1.5, amp: 450 },
      { t: CUMULUS, az: -52, dist: 30000, sx: 1.3, amp: 450 },
      { t: CONGESTUS, az: 80, dist: 26000, mirror: true, amp: 520 },
    ],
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
    heroes: [
      { t: CUMULUS, az: -30, dist: 13500, sx: 1.25, sy: 1.1, amp: 420 },
      { t: CUMULUS_B, az: 6, dist: 21000, sx: 1.3, amp: 420 },
      { t: CUMULUS, az: 30, dist: 11500, mirror: true, amp: 380 },
      { t: CUMULUS_B, az: -10, dist: 33000, sx: 1.4, mirror: true, amp: 420 },
      { t: CONGESTUS, az: 50, dist: 28000, sx: 0.9, sy: 0.85, amp: 480 },
      { t: CUMULUS, az: -52, dist: 24000, amp: 400 },
      { t: CUMULUS, az: 78, dist: 19000, sx: 1.2, mirror: true, amp: 400 },
    ],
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
    heroes: [
      { t: NYUDO, az: 8, dist: 24000, sx: 1.35, sy: 1.2, amp: 1100,
        anvil: { y: 10.2, r: 10.5, half: 1.1 } },
      { t: CONGESTUS, az: -33, dist: 11000, sx: 1.1, sy: 1.25, amp: 600 },
      { t: TOWER, az: -52, dist: 36000, amp: 700 },
      { t: CUMULUS_B, az: 42, dist: 22000, sx: 1.5, amp: 480 },
      { t: CONGESTUS, az: 76, dist: 18000, sx: 1.2, mirror: true, amp: 650 },
    ],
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
    heroes: [
      { t: CONGESTUS, az: -22, dist: 21000, sx: 1.25, sy: 0.95, amp: 620, veil: true },
      { t: TOWER, az: 34, dist: 29000, sx: 1.15, sy: 0.88, amp: 640 },
      { t: CUMULUS, az: 4, dist: 26000, sx: 1.45, amp: 440 },
      { t: CUMULUS_B, az: -56, dist: 25000, sx: 1.4, amp: 420 },
      { t: CUMULUS, az: 68, dist: 23000, mirror: true, amp: 430 },
    ],
  },
};

export const SKY_PRESETS = Object.fromEntries(Object.entries(PRESET_DATA).map(([id, P]) => [id, {
  id, label: P.label,
  sunElevationDeg: P.sunElev, sunAzimuthDeg: P.sunAz,
  windSpeed: P.windSpeed, windAngleDeg: P.windAngle,
  coverage: P.coverage, cloudBaseM: P.base, haze: P.haze,
}]));

const PUFF_LAYERS = {
  2: {
    fs: 1, seed: [0, 0], slice: 0.83, cov: 1.05,
    rings: [[5600, 10500, 8000, 1500], [11000, 17500, 14000, 1800], [18000, 26000, 21500, 2200]],
  },
  3: {
    fs: 2, seed: [1700, 2900], slice: 0.29, cov: 0.72,
    rings: [[1600, 3500, 2500, 700], [3800, 6400, 5000, 1000]],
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

function composition(preset, baseM) {
  const heroA = new Float32Array(MAX_HEROES * 4);
  const heroB = new Float32Array(MAX_HEROES * 4);
  const heroC = new Float32Array(MAX_HEROES * 4);
  const lobes = new Float32Array(MAX_LOBES * 4);
  const heroAz = [];
  const veil = [0, 0, 1, 0];
  let veilY = 9800;
  let heroCount = 0, lobeCount = 0;
  for (const h of preset.heroes) {
    if (heroCount >= MAX_HEROES || lobeCount + h.t.length > MAX_LOBES) break;
    const az = h.az * DEG;
    const fwd = [Math.sin(az), -Math.cos(az)];
    const right = [Math.cos(az), Math.sin(az)];
    const sx = h.sx ?? 1, sy = h.sy ?? 1, sr = (sx + sy) / 2;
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
      const ay = baseM + (h.anvil.y - 1.2) * 1000;
      anvil = [ay, h.anvil.r * 1000, h.anvil.half * 1000, 1];
      bound = Math.max(bound, h.anvil.r * 1000);
      top = Math.max(top, ay + h.anvil.half * 1000);
    }
    const cx = fwd[0] * h.dist, cz = fwd[1] * h.dist;
    heroA.set([cx, cz, top + push, bound + push], heroCount * 4);
    heroB.set([first, h.t.length, h.amp, h.density ?? 1], heroCount * 4);
    heroC.set(anvil, heroCount * 4);
    heroAz.push(Math.atan2(cx, -cz));
    if (h.veil && preset.veil > 0) {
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

function gradePalette(P, elevDeg) {
  const dw = warmth(elevDeg) - warmth(P.sunElev);
  const ref = dw >= 0 ? PRESET_DATA.sunset : PRESET_DATA.summer;
  const w = Math.abs(dw) * 0.85;
  const dim = daylight(elevDeg) / daylight(P.sunElev);
  const out = {};
  for (const k of GRADE_KEYS) {
    out[k] = P[k].map((c, i) => Math.max(0, lerp(c, ref[k][i], w) * dim));
  }
  out.sunDisk = P.sunDisk * dim;
  out.exposure = P.exposure;
  out.fogDensity = P.fogDensity;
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
    style: 'realistic',
    sunElevationDeg: 44,
    sunAzimuthDeg: -48,
    windSpeed: 7.5,
    windAngleDeg: 64,
    coverage: 0.34,
    cloudBaseM: 1250,
    haze: 1.0,
    refAltitudeM: 0,
    quality: 'balanced',
    morphTickMode: 'slow',
    cloudsEnabled: true,
  };

  let presetChanged = true;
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
      ]) {
        made[key] = makeProgram(gl, vs, fs, key);
        made.programs.push(made[key]);
      }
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
    sunW = computeSunDirection(params.sunElevationDeg, params.sunAzimuthDeg);
    palette = null;
    updateWind();
  }

  function currentPalette() {
    if (!palette) palette = gradePalette(PRESET_DATA[params.preset], params.sunElevationDeg);
    return palette;
  }

  setParams({ ...options, instantStyle: true });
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
  }

  const layerShift = (i) => mod(-theta[i] / LAYERS[i].period, 1);

  function compFor(name, base) {
    const key = `${name}|${Math.round(base)}`;
    let c = compCache.get(key);
    if (!c) {
      c = composition(PRESET_DATA[name], base);
      compCache.set(key, c);
    }
    return c;
  }

  function makeSnap(index, quality, lead) {
    const thetaAt = index < LAYER_COUNT ? mod(theta[index] + omega[index] * lead, LAYERS[index].period) : 0;
    return {
      preset: params.preset, sunW: sunW.slice(), coverage: params.coverage, base: params.cloudBaseM,
      quality, scroll: mod((evo + lead) * RISE_SPEED, 8000), theta: thetaAt,
    };
  }

  function setCommon(prog, unit, snap, q) {
    const u = prog.u, P = PRESET_DATA[snap.preset];
    const L = unit.index < LAYER_COUNT ? LAYERS[unit.index] : null;
    gl.useProgram(prog.program);
    if (u.uNoise) gl.uniform1i(u.uNoise, 0);
    if (u.uRes) gl.uniform2f(u.uRes, unit.w, unit.h);
    if (u.uScroll) gl.uniform1f(u.uScroll, snap.scroll);
    if (u.uRefAltitude) gl.uniform1f(u.uRefAltitude, params.refAltitudeM);
    if (u.uOptics) gl.uniform4f(u.uOptics, P.heroAmp, P.localAmp, P.viewSigma, P.lightSigma);
    if (u.uQuality) gl.uniform3i(u.uQuality, q[0], q[1], q[2]);
    if (u.uHazePerM) gl.uniform1f(u.uHazePerM, P.hazePerM);
    if (L) {
      if (u.uPeriod) gl.uniform1f(u.uPeriod, L.period);
      if (u.uElRange) gl.uniform2f(u.uElRange, L.el[0], L.el[1]);
      if (u.uTexelRad) gl.uniform1f(u.uTexelRad, L.texelRad);
    }
    return P;
  }

  function setupUnit(unit, snap, q) {
    const i = unit.index;
    if (i === 1) {
      const prog = res.hero, u = prog.u;
      const P = setCommon(prog, unit, snap, q);
      const c = compFor(snap.preset, snap.base);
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
      if (u.uBank) gl.uniform1f(u.uBank, P.bank);
    } else if (i === 2 || i === 3) {
      const cfg = PUFF_LAYERS[i];
      const prog = res.puff, u = prog.u;
      const P = setCommon(prog, unit, snap, q);
      if (u.uLocal) gl.uniform4f(u.uLocal, snap.base, P.puffRadius, P.aspect, clamp(snap.coverage * cfg.cov, 0, 1));
      if (u.uAlphaScale) gl.uniform1f(u.uAlphaScale, 1);
      if (u.uRings) gl.uniform4fv(u.uRings, cfg.ringData);
      if (u.uRingCount) gl.uniform1i(u.uRingCount, cfg.rings.length);
      if (u.uField) gl.uniform4f(u.uField, cfg.fs, cfg.seed[0], cfg.seed[1], cfg.slice);
      if (u.uSunW) gl.uniform3fv(u.uSunW, snap.sunW);
      if (u.uTheta) gl.uniform1f(u.uTheta, snap.theta);
      if (u.uSunScale) gl.uniform1f(u.uSunScale, i === 3 ? P.nearSun : 1);
    } else if (i === 0) {
      const prog = res.cirrus, u = prog.u;
      const P = setCommon(prog, unit, snap, q);
      if (u.uLocal) gl.uniform4f(u.uLocal, snap.base, P.puffRadius, P.aspect, snap.coverage);
      if (u.uAlphaScale) gl.uniform1f(u.uAlphaScale, lerp(0.55, 1.15, clamp(snap.coverage / 0.6, 0, 1)));
      if (u.uCirrus) gl.uniform4f(u.uCirrus, P.cirrus, 0.13, 0.71, 0);
    } else {
      const prog = res.shadow, u = prog.u;
      const P = setCommon(prog, unit, snap, q);
      if (u.uLocal) gl.uniform4f(u.uLocal, snap.base, P.puffRadius, P.aspect, snap.coverage);
      if (u.uSunW) gl.uniform3fv(u.uSunW, snap.sunW);
      if (u.uShadowK) gl.uniform4f(u.uShadowK, clamp(snap.coverage * 2.2, 0, 1), P.shadowSigma, P.shadowSigma, 0);
      if (u.uSeedG) gl.uniform4f(u.uSeedG, PUFF_LAYERS[2].seed[0], PUFF_LAYERS[2].seed[1], PUFF_LAYERS[2].fs, 0);
      if (u.uSeedB) gl.uniform4f(u.uSeedB, PUFF_LAYERS[3].seed[0], PUFF_LAYERS[3].seed[1], PUFF_LAYERS[3].fs, 0);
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
      if (cold || presetChanged) {
        previewAll();
        cold = false;
        presetChanged = false;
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

    const P = PRESET_DATA[params.preset];
    const pal = currentPalette();
    if (loc.uLayerShift != null) g.uniform4f(loc.uLayerShift, layerShift(0), layerShift(1), layerShift(2), layerShift(3));
    if (loc.uSunDir != null) g.uniform3fv(loc.uSunDir, sunW);
    if (loc.uWindVec != null) g.uniform4f(loc.uWindVec, windVec[0], windVec[1], params.windSpeed, simTime);
    if (loc.uGroundFog != null) g.uniform4f(loc.uGroundFog, pal.hazeColor[0], pal.hazeColor[1], pal.hazeColor[2], pal.fogDensity);
    if (loc.uSkyTint != null) g.uniform4f(loc.uSkyTint, pal.ambientSky[0], pal.ambientSky[1], pal.ambientSky[2], pal.exposure);
    if (loc.uHaze != null) g.uniform1f(loc.uHaze, params.haze);
    if (loc.uStyleWeights != null) g.uniform3fv(loc.uStyleWeights, styleWeights);
    if (loc.uCloudsEnabled != null) g.uniform1f(loc.uCloudsEnabled, params.cloudsEnabled ? 1.0 : 0.0);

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
    return {
      time: simTime,
      dt: lastDt,
      preset: params.preset,
      style: params.style,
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
    };
  }

  function getDebugInfo() {
    const unit = res ? res.units[activeBakeLayer >= 0 ? activeBakeLayer : ROUND_ROBIN[rr]] : null;
    const warming = cold || presetChanged || (!!res && res.units.some(u => u.stage && u.stage.burst));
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
    stepBake,
    bindSamplers,
    drawSkyBackdrop,
    drawLayerMapsDebug,
    getEnvironmentState,
    getSunDirection,
    getPaletteColors,
    getDebugInfo,
    dispose,
  };
}
