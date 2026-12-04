// Swappable Ground Scenario A (Default): Grand Realistic Alpine Meadow +
// Craggy Ridged-Multifractal Mountain Range + Calm Mirror Glacial Lake + Distant Bird Flock.
// Consumes sky-base.js strictly through SKY_BASE_GLSL & bindSamplers().

import {
  clamp, lerp, smoothstep, smax, DEG, TAU,
  mulberry32, createNoise2D, fbm2D, ridged2D, compileProgram,
} from './math-utils.js';
import { SKY_BASE_GLSL } from './sky-base.js';

export const GRASS_COUNTS = Object.freeze({
  lite: 12000,
  balanced: 24000,
  high: 40000,
});

export const RIBBON_COUNTS = Object.freeze({
  lite: 4000,
  balanced: 6400,
  high: 8800,
});

export const TREE_COUNTS = Object.freeze({
  lite: 1200,
  balanced: 1850,
  high: 2500,
});

// ---------------------------------------------------------------------------
// Analytic Alpine Heightfield & Organic Glacial Lake Basin
// ---------------------------------------------------------------------------
const LAKE_ZC = -520;
const LAKE_HL = 290;
const LAKE_DEPTH = 34;

function mkPoly(pts) {
  const segs = [];
  let L = 0;
  for (let i = 0; i < pts.length - 1; i++) {
    const [ax, az] = pts[i];
    const [bx, bz] = pts[i + 1];
    const dx = bx - ax, dz = bz - az;
    const l = Math.hypot(dx, dz);
    segs.push({ ax, az, dx, dz, l, l2: l * l, L0: L });
    L += l;
  }
  return { segs, L };
}

function polyQuery(poly, x, z, out) {
  let best = Infinity, bt = 0;
  for (let i = 0; i < poly.segs.length; i++) {
    const s = poly.segs[i];
    const px = x - s.ax, pz = z - s.az;
    let h = (px * s.dx + pz * s.dz) / s.l2;
    if (h < 0) h = 0; else if (h > 1) h = 1;
    const ex = px - s.dx * h, ez = pz - s.dz * h;
    const d2 = ex * ex + ez * ez;
    if (d2 < best) { best = d2; bt = (s.L0 + h * s.l) / poly.L; }
  }
  out.d = Math.sqrt(best);
  out.t = bt;
  return out;
}

function terrace(h, step, k) {
  const f = h / step;
  const i = Math.floor(f);
  return lerp(h, (i + smoothstep(0.55, 1, f - i)) * step, k);
}

// Mountain spine polylines proportioned so towering clouds soar majestically above jagged peaks.
const RANGE_MAIN = [
  [-6200, -2400], [-4200, -3200], [-2500, -3650], [-1050, -3950],
  [120, -4250], [1350, -3850], [2700, -3400], [4400, -2850], [6400, -2100],
];
const RANGE_BACK = [
  [-5600, -5600], [-2900, -6400], [-520, -6850], [560, -7050],
  [2300, -6400], [4500, -5550], [6500, -4700],
];
// Gentle forested valley shoulders set well back from the near shore (zero sharp shoreline cliffs).
const FLANK_WEST = [[-1380, -340], [-1120, -980], [-1380, -1850], [-1950, -2750]];
const FLANK_EAST = [[1340, -360], [1080, -1020], [1360, -1900], [1980, -2800]];

export function createAlpineHeightfield() {
  const nz1 = createNoise2D(4127);
  const nz2 = createNoise2D(911);
  const nz3 = createNoise2D(5303);
  const mainPoly = mkPoly(RANGE_MAIN);
  const backPoly = mkPoly(RANGE_BACK);
  const westPoly = mkPoly(FLANK_WEST);
  const eastPoly = mkPoly(FLANK_EAST);
  const rp = mulberry32(47);
  const peakK = Array.from({ length: 14 }, () => 0.72 + rp() * 0.44);
  const q = { d: 0, t: 0 };

  const lakeCx = (z) => -28 + 72 * Math.sin(z * 0.0046) + 28 * Math.cos(z * 0.0092 + 0.7);
  const lakeHw = (z) => 245 + 95 * smoothstep(-230, -520, z) - 55 * smoothstep(-640, -840, z)
    + 24 * Math.sin(z * 0.013 + 1.1);

  function lakeS(x, z) {
    const hw = lakeHw(z);
    const dx = (x - lakeCx(z)) / hw;
    const dz = (z - LAKE_ZC) / LAKE_HL;
    const base = Math.pow(Math.pow(Math.abs(dx), 2.4) + Math.pow(Math.abs(dz), 2.4), 1 / 2.4);
    // Subtle organic shoreline coves (mirrored identically in GLSL lakeS).
    const cove = 0.036 * Math.sin(x * 0.014 + z * 0.011) + 0.022 * Math.cos(x * 0.027 - z * 0.019);
    return base + cove;
  }

  function H(x, z) {
    const hw = lakeHw(z);
    const s = lakeS(x, z);
    const dx = Math.abs(x - lakeCx(z)) / hw;
    const dz = Math.abs(z - LAKE_ZC) / LAKE_HL;
    const a = Math.pow(dx, 2.4), b = Math.pow(dz, 2.4);

    let h = 0;
    let detailFade = 1;
    if (s < 1) {
      h = -LAKE_DEPTH * (1 - s * s);
      detailFade = 0.06;
    } else {
      const wz = b / (a + b + 1e-6);
      const dd = (s - 1) * (hw * (1 - wz) + LAKE_HL * wz);
      const frontMask = smoothstep(-360, -130, z) * (1 - smoothstep(220, 760, Math.abs(x)));
      // Smooth concave alpine meadow hillside sloping from ~25m at camera down to the calm valley lake.
      const meadowRise = 2.4 * smoothstep(0, 18, dd)
        + 23.0 * Math.pow(smoothstep(0, 225, dd), 1.42) * (0.42 + 0.58 * frontMask)
        + 64 * (1 - Math.exp(-Math.max(dd - 190, 0) / 680)) * (1 - 0.72 * frontMask);
      // Organic rolling alpine hillocks so the meadow crest curves gracefully left-to-right (never a ruler line).
      const shoulder = (1.6 * Math.sin(x * 0.024 - 0.5) + 0.9 * Math.cos(x * 0.052 + z * 0.018))
        * smoothstep(4, 34, Math.hypot(x, z)) * frontMask;
      const roll = (fbm2D(nz2, x * 0.0085 + 1.4, z * 0.0085 - 0.8, 3) * 2.2
        + fbm2D(nz3, x * 0.028, z * 0.028, 2) * 0.45) * smoothstep(8, 52, dd);
      h = meadowRise + roll + shoulder;
      const camSpot = Math.exp(-(x * x / (44 * 44) + (z + 1) * (z + 1) / (36 * 36)));
      h += camSpot * 1.6;
      detailFade = 0.1 + 0.9 * smoothstep(0, 36, dd);
    }

    const land = smoothstep(1.04, 1.55, s);

    // Gently sweeping forested valley flanks (fade blend to 0 before q.d cutoff so smax never creates a cliff step).
    polyQuery(westPoly, x, z, q);
    if (q.d < 1100) {
      const m = 1 - q.d / 1100;
      const w = land * smoothstep(0, 0.22, m);
      if (w > 0) {
        const rd = ridged2D(nz2, x * 0.0016 + 2.3, z * 0.0016 - 1.7, 5);
        const mh = (290 + 185 * smoothstep(0.1, 0.9, q.t)) * Math.pow(m, 1.85) * (0.64 + 0.48 * rd);
        h = lerp(h, smax(h, mh, 75), w);
      }
    }
    polyQuery(eastPoly, x, z, q);
    if (q.d < 1100) {
      const m = 1 - q.d / 1100;
      const w = land * smoothstep(0, 0.22, m);
      if (w > 0) {
        const rd = ridged2D(nz2, x * 0.0016 - 3.1, z * 0.0016 + 2.4, 5);
        const mh = (275 + 200 * smoothstep(0.1, 0.9, q.t)) * Math.pow(m, 1.85) * (0.64 + 0.48 * rd);
        h = lerp(h, smax(h, mh, 75), w);
      }
    }

    // Main jagged ridged-multifractal alpine massif (leaves generous open sky above peaks for clouds).
    polyQuery(mainPoly, x, z, q);
    if (q.d < 2450) {
      const m = 1 - q.d / 2450;
      const w = land * smoothstep(0, 0.16, m);
      if (w > 0) {
        const u = q.t * 12;
        const k = Math.min(13, Math.floor(u));
        const tri = 1 - Math.abs(2 * (u - Math.floor(u)) - 1);
        const colDip = 1 - 0.36 * Math.exp(-Math.pow((q.t - 0.50) / 0.12, 2));
        const crest = (470 + 320 * Math.pow(tri, 1.35) * peakK[k]) * colDip;
        const rd1 = ridged2D(nz1, x * 0.00095 + 3.3, z * 0.00095 - 1.1, 5);
        const rd2 = ridged2D(nz3, x * 0.0024 - 1.8, z * 0.0024 + 4.1, 4);
        let mh = crest * Math.pow(m, 1.55) * (0.56 + 0.46 * rd1 + 0.22 * rd2) + 72 * Math.pow(m, 6);
        const strataOff = 22 * nz3(x * 0.0024, z * 0.0024);
        mh = terrace(mh + strataOff, 54, 0.24 * smoothstep(170, 410, mh) * (1 - smoothstep(720, 900, mh))) - strataOff;
        h = lerp(h, smax(h, mh, 95), w);
      }
    }

    // Far towering glacier massif rising dramatically behind the central col.
    polyQuery(backPoly, x, z, q);
    if (q.d < 3100) {
      const m = 1 - q.d / 3100;
      const w = land * smoothstep(0, 0.16, m);
      if (w > 0) {
        const u = q.t * 9;
        const k = Math.min(13, Math.floor(u));
        const tri = 1 - Math.abs(2 * (u - Math.floor(u)) - 1);
        const heroBoost = 1 + 0.26 * Math.exp(-Math.pow((q.t - 0.50) / 0.18, 2));
        const crest = (780 + 465 * Math.pow(tri, 1.3) * peakK[k]) * heroBoost;
        const rd1 = ridged2D(nz3, x * 0.00068 + 6.4, z * 0.00068 + 2.9, 6);
        const rd2 = ridged2D(nz1, x * 0.0019 + 1.2, z * 0.0019 - 5.3, 4);
        const mh = crest * Math.pow(m, 1.48) * (0.58 + 0.42 * rd1 + 0.20 * rd2);
        h = lerp(h, smax(h, mh, 150), w);
      }
    }

    // Outer distant alpine rim for 360-degree panoramic continuity.
    const rf = Math.hypot(x * 0.85, z + 1400);
    if (rf > 4200) {
      const rim = ridged2D(nz1, x * 0.00028 + 7.1, z * 0.00028 - 3.3, 5) * 1050 * smoothstep(4200, 8200, rf) - 55;
      h = smax(h, rim, 160);
    }

    // Craggy alpine rocky ridge relief on mid-to-high mountain faces.
    const mtnRough = smoothstep(50, 190, h);
    if (mtnRough > 0.001) {
      h += (ridged2D(nz2, x * 0.0045 + 1.7, z * 0.0045 - 2.3, 3) * (18 + 0.055 * h)
        + fbm2D(nz3, x * 0.016, z * 0.016, 3) * (4.5 + 0.015 * h)) * mtnRough * detailFade;
    }
    return h;
  }

  function normalAt(x, z, eps = 0.6) {
    const hl = H(x - eps, z), hr = H(x + eps, z);
    const hd = H(x, z - eps), hu = H(x, z + eps);
    const nx = hl - hr, ny = 2 * eps, nz = hd - hu;
    const len = Math.hypot(nx, ny, nz) || 1;
    return [nx / len, ny / len, nz / len];
  }

  // Shared analytic conifer grove field (mirrored identically in GLSL alpineGrove)
  // so 3D treeline stands sit directly on top of dark forest-floor shadows & dappled edges.
  function groveDensity(x, z, y) {
    const w1 = Math.sin(x * 0.0052 + z * 0.0028 + 0.6) * Math.cos(x * 0.0031 - z * 0.0048 - 0.9);
    const w2 = Math.sin(x * 0.0115 - z * 0.0092 + 2.1) * 0.55;
    const w3 = Math.cos(x * 0.0082 + z * 0.0135 - 1.4) * 0.40;
    const altBoost = smoothstep(14, 115, y) * 0.85;
    const flankBoost = smoothstep(320, 820, Math.abs(x)) * 0.35;
    return 0.42 + 0.48 * w1 + 0.24 * w2 + 0.18 * w3 + altBoost + flankBoost;
  }

  return { H, normalAt, lakeS, lakeCx, lakeHw, groveDensity };
}

// ---------------------------------------------------------------------------
// Shared GLSL Noise, Organic Lake Contour & Unified Wind Wave
// ---------------------------------------------------------------------------
const MEADOW_COMMON_GLSL = `
float mHash(vec2 p) {
  uvec2 q = uvec2(ivec2(floor(p)) + ivec2(16777216)) * uvec2(1597334673u, 3812015801u);
  uint n = (q.x ^ q.y) * 1597334673u;
  return float(n >> 8u) * (1.0 / 16777216.0);
}
float mVnoise(vec2 p) {
  vec2 i = floor(p);
  vec2 f = p - i;
  vec2 u = f * f * (3.0 - 2.0 * f);
  return mix(mix(mHash(i), mHash(i + vec2(1.0, 0.0)), u.x),
             mix(mHash(i + vec2(0.0, 1.0)), mHash(i + vec2(1.0, 1.0)), u.x), u.y);
}
float mFbm2(vec2 p) {
  float s = 0.0, a = 0.5;
  for (int i = 0; i < 4; ++i) {
    s += a * mVnoise(p);
    p = mat2(0.80, -0.60, 0.60, 0.80) * p * 2.03 + vec2(17.1, 31.7);
    a *= 0.5;
  }
  return s;
}
float mFbm2Lo(vec2 p) {
  float s = 0.5 * mVnoise(p);
  p = mat2(0.80, -0.60, 0.60, 0.80) * p * 2.05 + vec2(11.3, 23.1);
  s += 0.25 * mVnoise(p);
  return s / 0.75;
}
float lakeS(vec2 p) {
  float cx = -28.0 + 72.0 * sin(p.y * 0.0046) + 28.0 * cos(p.y * 0.0092 + 0.7);
  float hw = 245.0 + 95.0 * smoothstep(-230.0, -520.0, p.y) - 55.0 * smoothstep(-640.0, -840.0, p.y)
           + 24.0 * sin(p.y * 0.013 + 1.1);
  float dx = abs(p.x - cx) / hw;
  float dz = abs(p.y + 520.0) / 290.0;
  float base = pow(pow(dx, 2.4) + pow(dz, 2.4), 1.0 / 2.4);
  float cove = 0.036 * sin(p.x * 0.014 + p.y * 0.011) + 0.022 * cos(p.x * 0.027 - p.y * 0.019);
  return base + cove;
}
float lakeDepth(vec2 p) {
  float s = lakeS(p);
  return s < 1.0 ? 34.0 * (1.0 - s * s) : 0.0;
}
float alpineGrove(vec2 xz, float y) {
  float w1 = sin(xz.x * 0.0052 + xz.y * 0.0028 + 0.6) * cos(xz.x * 0.0031 - xz.y * 0.0048 - 0.9);
  float w2 = sin(xz.x * 0.0115 - xz.y * 0.0092 + 2.1) * 0.55;
  float w3 = cos(xz.x * 0.0082 + xz.y * 0.0135 - 1.4) * 0.40;
  float altBoost = smoothstep(14.0, 115.0, y) * 0.85;
  float flankBoost = smoothstep(320.0, 820.0, abs(xz.x)) * 0.35;
  return 0.42 + 0.48 * w1 + 0.24 * w2 + 0.18 * w3 + altBoost + flankBoost;
}
// Natural realistic alpine meadow palette (olive, emerald hollows, sunlit yellow-green, muted sage, ochre dry patches).
vec3 meadowPatchColor(vec2 xz) {
  float pMacro = mFbm2Lo(xz * 0.024 + vec2(4.2, -7.1));
  float pMid = mFbm2Lo(xz * 0.095 + vec2(-13.4, 6.8));
  float pDry = smoothstep(0.62, 0.85, mFbm2Lo(xz * 0.036 + vec2(22.1, 14.5)));
  vec3 deepHollow = vec3(0.036, 0.082, 0.028);
  vec3 highlandGreen = vec3(0.078, 0.138, 0.042);
  vec3 sunlitOlive = vec3(0.148, 0.184, 0.052);
  vec3 mutedSage = vec3(0.105, 0.136, 0.072);
  vec3 ochreDry = vec3(0.225, 0.172, 0.062);
  vec3 col = mix(deepHollow, highlandGreen, smoothstep(0.22, 0.72, pMacro));
  col = mix(col, sunlitOlive, smoothstep(0.46, 0.86, pMid) * 0.58);
  col = mix(col, mutedSage, smoothstep(0.56, 0.88, 1.0 - pMacro) * 0.36);
  col = mix(col, ochreDry, pDry * 0.52);
  return col;
}
// Shared broad rolling wind-gust field driven directly by sky-base uWindVec.
float meadowWindWave(vec2 xz, vec4 windVec) {
  float spd = windVec.z;
  float t = windVec.w;
  vec2 wDir = spd > 0.05 ? windVec.xy / spd : vec2(0.85, -0.52);
  vec2 perp = vec2(-wDir.y, wDir.x);
  float along = dot(xz, wDir);
  float across = dot(xz, perp);
  float warp = mVnoise(xz * 0.035 - wDir * t * 0.08) * 3.4;
  float w1 = sin(along * 0.145 - t * (0.85 + spd * 0.24) + warp);
  float w2 = sin(along * 0.062 + across * 0.048 - t * (0.45 + spd * 0.13) + 1.7);
  return clamp(0.5 + 0.34 * w1 + 0.22 * w2, 0.0, 1.0);
}
`;

// ---------------------------------------------------------------------------
// 1. Terrain & Distant Mountain Range Shaders (1 Draw Call)
// ---------------------------------------------------------------------------
const TERRAIN_VS = `#version 300 es
precision highp float;
layout(location = 0) in vec3 aPos;
layout(location = 1) in vec3 aNor;
layout(location = 2) in float aAO;
uniform mat4 uViewProj;
out vec3 vWorld;
out vec3 vNormal;
out float vAO;
void main() {
  vWorld = aPos;
  vNormal = aNor;
  vAO = aAO;
  gl_Position = uViewProj * vec4(aPos, 1.0);
}`;

const TERRAIN_FS = `#version 300 es
precision highp float;
precision highp int;
precision highp sampler2D;
${SKY_BASE_GLSL}
${MEADOW_COMMON_GLSL}

uniform vec3 uCamPos;
uniform vec3 uSunColor;
uniform vec3 uAmbientColor;
in vec3 vWorld;
in vec3 vNormal;
in float vAO;
out vec4 oFrag;

vec3 bumpN(vec3 n, vec3 p, float h) {
  vec3 dpx = dFdx(p), dpy = dFdy(p);
  float dhx = dFdx(h), dhy = dFdy(h);
  vec3 r1 = cross(dpy, n), r2 = cross(n, dpx);
  float det = dot(dpx, r1);
  if (abs(det) < 1e-8) return n;
  vec3 g = sign(det) * (dhx * r1 + dhy * r2);
  return normalize(abs(det) * n - g);
}

void main() {
  vec3 p = vWorld;
  vec3 ng = normalize(vNormal);
  float dist = length(p - uCamPos);
  vec2 fw = fwidth(p.xz);
  float fwm = max(max(fw.x, fw.y), 1e-4);
  float detail = 1.0 - smoothstep(0.8, 7.0, fwm);
  float y = p.y;

  float nA = mFbm2(p.xz * 0.0014 + vec2(3.1, -2.4));
  float nB = mFbm2Lo(p.xz * 0.009 + vec2(-5.2, 8.7));
  float nC = mFbm2(p.xz * 0.028 + vec2(y * 0.012, -y * 0.009));

  // Craggy alpine granite & slate cliffs with strong geological strata bands and dark fracture streaks.
  float strata = sin(y * 0.095 + nA * 10.0 + mFbm2Lo(p.xz * 0.0036) * 6.5) * (0.4 + 0.6 * nB);
  vec3 rockDark = vec3(0.095, 0.102, 0.116);
  vec3 rockSlate = vec3(0.165, 0.162, 0.165);
  vec3 rockWarm = vec3(0.245, 0.210, 0.180);
  vec3 rock = mix(rockDark, rockSlate, smoothstep(0.22, 0.65, nC));
  rock = mix(rock, rockWarm, smoothstep(0.45, 0.85, nA + strata * 0.18) * 0.62);
  rock *= 0.72 + 0.42 * mVnoise(vec2(p.x * 0.024 + p.z * 0.019, y * 0.011));
  rock *= 0.88 + 0.14 * strata;

  // Strong multi-scale relief bump on rocky mountain slopes so cliffs look carved, not smooth.
  float hb = (mFbm2(p.xz * 0.045 + vec2(y * 0.026)) * 2.1 + strata * 0.38) * (0.25 + 0.75 * detail);

  // Alpine snowfields & glaciers: cling to flatter shelves, ridges & concave gullies while leaving dark cliff faces exposed!
  float snowLine = 395.0 + 195.0 * (nA - 0.5) + 75.0 * (nB - 0.5);
  float gullyCatch = (1.0 - vAO) * 0.65 + smoothstep(0.55, 0.82, nC) * 0.18;
  float snowHold = smoothstep(0.56, 0.78, ng.y + gullyCatch);
  float snowStrata = smoothstep(0.32, 0.72, nB + strata * 0.22);
  float snow = smoothstep(snowLine - 60.0, snowLine + 110.0, y) * clamp(snowHold * (0.68 + 0.45 * snowStrata), 0.0, 1.0);

  // Natural mosaic of montane conifer forest groves & rich alpine pastures across far-shore hills & valley flanks.
  // Uses shared alpineGrove() so dark pine-needle forest floor aligns directly under 3D conifer stands!
  float treeLine = 295.0 + 135.0 * (nA - 0.5);
  float farValley = smoothstep(-215.0, -395.0, p.z) + smoothstep(285.0, 610.0, abs(p.x));
  float groveField = alpineGrove(p.xz, y);
  float groveSub = mFbm2Lo(p.xz * 0.018 - vec2(4.1, 6.7));
  float groveMask = smoothstep(0.44, 0.72, groveField + (groveSub - 0.5) * 0.28);
  float forest = clamp(farValley, 0.0, 1.0) * groveMask
               * (1.0 - smoothstep(treeLine - 55.0, treeLine + 45.0, y))
               * smoothstep(0.55, 0.74, ng.y)
               * smoothstep(1.6, 8.0, y);
  float crownFine = mVnoise(p.xz * 0.34);
  float crownMacro = mFbm2Lo(p.xz * 0.038 + vec2(7.3, -4.1));
  vec3 pineDeep = vec3(0.016, 0.040, 0.024);
  vec3 pineMid = vec3(0.036, 0.076, 0.034);
  vec3 forestCol = mix(pineDeep, pineMid, mix(0.45, crownFine, detail) * (0.62 + 0.62 * crownMacro));
  // Scattered alpine larch & sunlit pasture openings inside the conifer belt.
  forestCol = mix(forestCol, vec3(0.150, 0.118, 0.040), smoothstep(0.74, 0.88, mVnoise(p.xz * 0.095 + 5.0)) * 0.40);

  // Scree & talus aprons below cliffs and above treeline.
  float scree = smoothstep(0.48, 0.80, ng.y) * (1.0 - forest)
              * smoothstep(135.0, 250.0, y) * (1.0 - smoothstep(snowLine - 15.0, snowLine + 100.0, y));
  vec3 screeCol = vec3(0.24, 0.235, 0.225) * (0.82 + 0.28 * mVnoise(p.xz * 0.38) * detail);

  // Tier 3: Seamless highland + far-valley alpine meadow carpet calibrated to match instanced grass tufts & ribbons!
  // Reaches cleanly down to the shoreline (y ~ 0.1m) and across richly textured far-shore alpine pastures (y ~ 245m).
  float meadowMask = (1.0 - smoothstep(135.0, 255.0, y))
                   * smoothstep(0.58, 0.78, ng.y)
                   * smoothstep(0.04, 1.15, y)
                   * (1.0 - forest * 0.92);
  vec3 basePatch = meadowPatchColor(p.xz);
  // Match integrated shadowed-canopy luminance of near hero grass tufts so the 30–65m handoff never jumps brighter/flatter!
  float farHill = smoothstep(235.0, 540.0, dist);
  vec3 canopyTip = vec3(0.168, 0.192, 0.056);
  vec3 nearMeadowCol = mix(basePatch * 0.80, mix(basePatch * 0.96, canopyTip * 0.88, 0.16), smoothstep(10.0, 52.0, dist));

  // Rich 3-scale alpine pasture, heather & bilberry shrub mottling on far-shore hills (ZERO smooth bare clay!).
  float farBroad = mFbm2(p.xz * 0.0068 + vec2(-9.2, 4.7));
  float farMed = mFbm2(p.xz * 0.022 + vec2(15.4, -11.8));
  float farHeather = smoothstep(0.56, 0.82, mFbm2Lo(p.xz * 0.015 + vec2(-3.8, 19.2)));
  float farShrubCushion = smoothstep(0.54, 0.78, mFbm2Lo(p.xz * 0.048 + vec2(7.6, -13.1)));
  vec3 farEmerald = vec3(0.032, 0.072, 0.028);
  vec3 farOlive = vec3(0.088, 0.122, 0.038);
  vec3 farFescue = vec3(0.145, 0.132, 0.046);
  vec3 farHeath = vec3(0.046, 0.064, 0.032);
  vec3 farMeadowCol = mix(farEmerald, farOlive, smoothstep(0.24, 0.76, farBroad));
  farMeadowCol = mix(farMeadowCol, farFescue, farHeather * 0.50);
  farMeadowCol = mix(farMeadowCol, farHeath, farShrubCushion * 0.45);
  farMeadowCol *= mix(0.76, 1.24, farMed);
  // Soft forest-edge shadow skirt directly hugging conifer groves so trees sit rooted in mossy soil.
  float groveHalo = smoothstep(0.32, 0.58, groveField + (groveSub - 0.5) * 0.22) * clamp(farValley, 0.0, 1.0);
  farMeadowCol *= mix(1.0, 0.62, groveHalo * 0.78);
  vec3 meadowCol = mix(nearMeadowCol, farMeadowCol, farHill);
  // Subtle soil depth directly underfoot (< 9m) where near hero tufts densely cover the ground.
  float underFoot = 1.0 - smoothstep(2.0, 10.5, dist);
  meadowCol *= mix(1.0, 0.78, underFoot * 0.55);

  // Multi-octave anisotropic grass-grain micro-texture & directional wind-gust waves (near slope AND far valley hills!).
  float spd = uWindVec.z;
  vec2 wDir = spd > 0.05 ? uWindVec.xy / spd : vec2(0.85, -0.52);
  vec2 wPerp = vec2(-wDir.y, wDir.x);
  float uAlong = dot(p.xz, wDir);
  float uAcross = dot(p.xz, wPerp);
  float fineFade = 1.0 - smoothstep(0.30, 2.8, fwm);
  float midFade = 1.0 - smoothstep(1.6, 18.0, fwm);
  float farFade = 1.0 - smoothstep(5.0, 28.0, fwm);
  float grassGrainFine = mVnoise(vec2(uAlong * 0.55, uAcross * 2.25)) * 0.60
                       + mVnoise(vec2(uAlong * 1.55 + 7.1, uAcross * 5.2 - 3.3)) * 0.40;
  float grassClumpMid = mFbm2Lo(vec2(uAlong * 0.085, uAcross * 0.18) + vec2(3.7, -9.2));
  float grassTuftFar = mFbm2Lo(vec2(uAlong * 0.028, uAcross * 0.075) + vec2(-8.4, 5.1));
  float grainShade = mix(0.80, 1.20, grassClumpMid) * mix(0.84, 1.16, grassTuftFar);
  grainShade *= mix(1.0, 0.76 + 0.48 * grassGrainFine, fineFade * 0.90);
  meadowCol *= grainShade;

  float gust = meadowWindWave(p.xz, uWindVec);
  float farGust = meadowWindWave(p.xz * 0.28 + vec2(14.0, -9.0), uWindVec);
  float blendedGust = mix(gust, farGust, smoothstep(160.0, 620.0, dist));
  float windAmt = clamp(spd / 14.0, 0.16, 1.0);
  float sheenZone = smoothstep(12.0, 38.0, dist) * meadowMask;
  meadowCol *= 1.0 + (blendedGust - 0.44) * 0.34 * windAmt * sheenZone;

  // Organic mossy-bank shoreline with broken wet-pebble patches strictly at water level (no continuous grey outline!).
  float pebblePatch = smoothstep(0.38, 0.76, mFbm2Lo(p.xz * 0.065 + vec2(2.3, -4.1)));
  float shore = (1.0 - smoothstep(0.02, 0.52, y + (nB - 0.5) * 0.32)) * mix(0.28, 0.82, pebblePatch);
  vec3 gravel = vec3(0.18, 0.19, 0.14) * (0.82 + 0.28 * mVnoise(p.xz * 1.8) * detail);
  gravel *= mix(0.62, 1.0, smoothstep(-0.2, 0.45, y));

  vec3 alb = rock;
  alb = mix(alb, screeCol, scree * 0.80);
  alb = mix(alb, forestCol, forest * 0.94);
  alb = mix(alb, meadowCol, meadowMask);
  alb = mix(alb, gravel, shore);
  alb = mix(alb, vec3(0.82, 0.86, 0.92), snow);
  alb = mix(alb, vec3(0.04, 0.20, 0.23), smoothstep(0.0, -3.5, y) * 0.75);

  // Anisotropic grass-grain normal perturbation on near & far meadow slopes + carved relief on rock & conifer canopy.
  float grassBump = (grassGrainFine * 0.58 * fineFade + grassClumpMid * 0.82 * midFade + (farMed * 1.15 + grassTuftFar * 0.75) * farFade * farHill) * meadowMask;
  float forestBump = (crownFine * 0.55 * fineFade + crownMacro * 0.95 * midFade) * forest;
  float totalBump = hb * (1.0 - snow * 0.65) * (1.0 - meadowMask * 0.88) + grassBump * 0.85 + forestBump * 0.85;
  vec3 n = bumpN(ng, p, totalBump);
  float cloudSh = sampleCloudShadow(p.xz);
  float ndl = max(dot(n, uSunDir), 0.0);
  float wrapDiff = clamp((dot(n, uSunDir) + 0.36) / 1.36, 0.0, 1.0);
  float ao = mix(1.0, vAO, 0.84);

  // Match grass tuft lighting on meadow slopes (wrap diffuse + warm sunlit SSS) so sunset slopes never drop to cold mud!
  float diffTerm = mix(ndl, mix(ndl, wrapDiff, 0.50), meadowMask);
  vec3 skyAmb = mix(uAmbientColor * 0.42, uAmbientColor * 1.04, 0.5 + 0.5 * n.y);
  vec3 groundBounce = vec3(0.10, 0.11, 0.055) * max(-n.y * 0.5 + 0.5, 0.0) * (0.5 + 0.5 * cloudSh);
  vec3 col = alb * (uSunColor * (diffTerm * cloudSh * 0.46) + skyAmb * ao * 0.76 + groundBounce * 0.28);

  // Near & far meadow backlit translucency, wind-wave sheen & grazing rim light matching grass tips.
  vec3 V = normalize(uCamPos - p);
  float fresnelRim = pow(1.0 - max(dot(n, V), 0.0), 2.8);
  float backView = pow(clamp(dot(-V, uSunDir), 0.0, 1.0), 2.4);
  float sunBack = clamp(dot(-V, uSunDir) * 0.5 + 0.5, 0.0, 1.0);
  vec3 meadowSSS = vec3(0.22, 0.27, 0.055) * uSunColor * (0.32 + 0.68 * backView) * (0.55 + 0.45 * blendedGust) * meadowMask * cloudSh * mix(0.28, 0.16, farHill);
  col += meadowSSS * smoothstep(10.0, 34.0, dist);
  col += uSunColor * meadowCol * sheenZone * (0.18 * blendedGust * windAmt + 0.20 * fresnelRim * sunBack) * cloudSh;

  // High-altitude snow bounce & crisp sunlit gleam + conifer canopy rim sheen.
  col += uSunColor * vec3(0.11, 0.12, 0.14) * snow * ndl * cloudSh;
  col += uSunColor * forestCol * forest * fresnelRim * clamp(dot(n, uSunDir) + 0.38, 0.0, 1.0) * 0.42 * cloudSh;

  col = applyAerialPerspective(col, p, uCamPos);
  oFrag = vec4(skyGrade(col), 1.0);
}`;

// ---------------------------------------------------------------------------
// 2. Zero-Discard Opaque 3-Tier Instanced Grass Meadow Shaders (2 Draw Calls)
// ---------------------------------------------------------------------------
const GRASS_VS = `#version 300 es
precision highp float;

layout(location = 0) in vec4 aVert;    // x: side (-0.5..0.5), y: height (0..1), z: base bend, w: sub-blade yaw
layout(location = 1) in vec2 aSub;     // x: sub-blade height scale, y: sub-blade radial offset
layout(location = 2) in vec4 aInstPos; // xyz: world root position, w: seed (0..1)
layout(location = 3) in vec4 aInstMeta;// x: terrain N.x, y: terrain N.z, z: yaw, w: height scale

uniform mat4 uViewProj;
uniform vec3 uCamPos;
uniform vec4 uWindVec;     // xy: wind velocity m/s, z: speed, w: time
uniform float uKind;       // 0.0 = main 3-blade tuft, 1.0 = taller golden dry seedhead accent

out vec3 vWorld;
out vec3 vNormal;
out vec3 vTerrainN;
out float vH;
out float vSide;
out float vSeed;
out float vGust;
out float vKind;

float gHash(vec2 p) {
  uvec2 q = uvec2(ivec2(floor(p)) + ivec2(16777216)) * uvec2(1597334673u, 3812015801u);
  uint n = (q.x ^ q.y) * 1597334673u;
  return float(n >> 8u) * (1.0 / 16777216.0);
}
float gVnoise(vec2 p) {
  vec2 i = floor(p);
  vec2 f = p - i;
  vec2 u = f * f * (3.0 - 2.0 * f);
  return mix(mix(gHash(i), gHash(i + vec2(1.0, 0.0)), u.x),
             mix(gHash(i + vec2(0.0, 1.0)), gHash(i + vec2(1.0, 1.0)), u.x), u.y);
}

void main() {
  vec3 root = aInstPos.xyz;
  float seed = aInstPos.w;
  vec3 toCam = uCamPos - root;
  float dist = length(toCam);

  // Tier 1 distance shaping with wide stochastic per-instance fade so zero hard cutoff edge ever appears:
  // Near (0-20m): crisp lush curved blades.
  // Mid (18-64m): smoothly widened blades + staggered per-instance fade overlapping deeply with Tier 2 meadow ribbons.
  float widthBoost = mix(1.0, 2.75, smoothstep(14.0, 56.0, dist));
  float fadeEnd = 34.0 + 30.0 * fract(seed * 17.31);
  float farSink = 1.0 - smoothstep(fadeEnd - 14.0, fadeEnd, dist);
  float h = aVert.y;
  float side = aVert.x * 2.0;

  float baseH = aInstMeta.w * aSub.x * (uKind > 0.5 ? 1.36 : 1.0) * farSink;
  float baseW = (uKind > 0.5 ? 0.025 : 0.048) * (0.84 + 0.34 * fract(seed * 7.13)) * widthBoost;

  float taper = (uKind > 0.5)
    ? mix(1.0 - 0.65 * h, 1.50 * sin(clamp((h - 0.62) / 0.38, 0.0, 1.0) * 3.14159), smoothstep(0.62, 0.72, h))
    : pow(max(1.0 - h, 0.0), 0.74);
  float halfW = baseW * taper * 0.5;

  // Cylindrical-twist + subtle view-facing yaw bias (~34%) so blades never collapse paper-thin edge-on.
  float rawYaw = aInstMeta.z + aVert.w;
  float camYaw = atan(toCam.x, toCam.z);
  float diffYaw = atan(sin(camYaw - rawYaw), cos(camYaw - rawYaw));
  float yaw = rawYaw + diffYaw * 0.34;
  float cy = cos(yaw), sy = sin(yaw);
  vec3 right = vec3(cy, 0.0, -sy);
  vec3 fwd = vec3(sy, 0.0, cy);

  // Dual-frequency wind driven directly by sky-base.js uWindVec.
  float spd = uWindVec.z;
  float t = uWindVec.w;
  vec2 wDir = spd > 0.05 ? uWindVec.xy / spd : vec2(0.85, -0.52);
  vec2 wPerp = vec2(-wDir.y, wDir.x);
  float along = dot(root.xz, wDir);
  float across = dot(root.xz, wPerp);
  float warp = gVnoise(root.xz * 0.035 - wDir * t * 0.08) * 3.4;
  float gust1 = sin(along * 0.145 - t * (0.85 + spd * 0.24) + warp);
  float gust2 = sin(along * 0.062 + across * 0.048 - t * (0.45 + spd * 0.13) + 1.7);
  float gust = clamp(0.5 + 0.34 * gust1 + 0.22 * gust2, 0.0, 1.0);

  float flutter = sin(t * (2.6 + spd * 0.28) + seed * 43.0 + along * 0.85) * 0.55
                + sin(t * (4.7 + spd * 0.35) + seed * 19.3) * 0.45;
  float bendStrength = (0.04 + clamp(spd / 16.0, 0.0, 1.15) * 0.52) * (uKind > 0.5 ? 1.28 : 1.0);
  float leanAmt = (0.14 + 0.86 * gust) * bendStrength + flutter * (0.025 + 0.045 * clamp(spd / 14.0, 0.0, 1.0));
  float h2 = h * h;

  float naturalArc = aVert.z * (0.75 + 0.5 * fract(seed * 3.7)) * baseH * h2;
  vec2 windDisp = wDir * (leanAmt * baseH * h2) + wPerp * (flutter * 0.035 * baseH * h2);
  float droop = (length(windDisp) + abs(naturalArc)) * 0.28 * h;

  vec3 localPos = right * (aVert.x * halfW * 2.0 + aSub.y * 0.036)
                + fwd * naturalArc
                + vec3(windDisp.x, baseH * h - droop - 0.035, windDisp.y);
  vec3 worldPos = root + localPos;

  vec3 tN = vec3(aInstMeta.x, sqrt(max(1.0 - aInstMeta.x * aInstMeta.x - aInstMeta.y * aInstMeta.y, 0.05)), aInstMeta.y);
  vec3 bladeN = normalize(fwd * 0.52 + right * (side * 0.68) + vec3(0.0, 0.56 + 0.34 * h, 0.0));

  vWorld = worldPos;
  vNormal = bladeN;
  vTerrainN = tN;
  vH = h;
  vSide = side;
  vSeed = seed;
  vGust = gust;
  vKind = uKind;
  gl_Position = uViewProj * vec4(worldPos, 1.0);
}`;

const GRASS_FS = `#version 300 es
precision highp float;
precision highp int;
precision highp sampler2D;
${SKY_BASE_GLSL}
${MEADOW_COMMON_GLSL}

uniform vec3 uCamPos;
uniform vec3 uSunColor;
uniform vec3 uAmbientColor;

in vec3 vWorld;
in vec3 vNormal;
in vec3 vTerrainN;
in float vH;
in float vSide;
in float vSeed;
in float vGust;
in float vKind;
out vec4 oFrag;

void main() {
  // ZERO discard: 100% opaque hardware Early-Z geometry.
  vec3 V = normalize(uCamPos - vWorld);
  vec3 bN = normalize(vNormal);
  if (!gl_FrontFacing) bN = -bN;
  // Blend 65% terrain normal into blade normal so seams with rolling terrain vanish.
  vec3 n = normalize(mix(bN, normalize(vTerrainN), 0.65));

  // Root-to-tip AO (soft earthy shading at base, luminous tips).
  float ao = mix(0.32, 1.0, pow(clamp(vH, 0.0, 1.0), 1.6));
  vec3 basePatch = meadowPatchColor(vWorld.xz);
  float bladeVar = 0.84 + 0.34 * fract(vSeed * 13.71);
  vec3 tipTint = mix(vec3(0.18, 0.23, 0.062), vec3(0.28, 0.235, 0.075), fract(vSeed * 5.31));
  vec3 alb = mix(basePatch * 0.72, mix(basePatch * 1.24, tipTint, 0.40), smoothstep(0.15, 0.95, vH)) * bladeVar;

  if (vKind > 0.5) {
    vec3 dryStalk = vec3(0.25, 0.19, 0.068);
    vec3 goldenPlume = vec3(0.47, 0.35, 0.135);
    alb = mix(dryStalk, goldenPlume, smoothstep(0.55, 0.88, vH)) * (0.86 + 0.28 * fract(vSeed * 9.7));
  }

  float cloudSh = sampleCloudShadow(vWorld.xz);
  float ndl = max(dot(n, uSunDir), 0.0);
  float wrapDiff = clamp((dot(n, uSunDir) + 0.34) / 1.34, 0.0, 1.0);

  // Warm backlit sun translucency (SSS) concentrated in upper blade & tips.
  float backView = pow(clamp(dot(-V, uSunDir), 0.0, 1.0), 3.0);
  float sssWeight = pow(clamp(vH, 0.0, 1.0), 1.45) * (0.38 + 0.62 * backView);
  vec3 sssCol = (vKind > 0.5 ? vec3(0.58, 0.42, 0.14) : vec3(0.30, 0.36, 0.075)) * uSunColor * sssWeight * cloudSh * 0.46;

  float windSheen = (vGust - 0.45) * clamp(uWindVec.z / 14.0, 0.12, 1.0) * vH * 0.24;
  float tipSpec = pow(clamp(dot(reflect(-uSunDir, bN), V), 0.0, 1.0), 18.0) * vH * 0.09 * cloudSh;

  vec3 skyAmb = mix(uAmbientColor * 0.46, uAmbientColor * 1.05, 0.5 + 0.5 * n.y);
  vec3 col = alb * (uSunColor * (mix(ndl, wrapDiff, 0.45) * cloudSh * 0.46) + skyAmb * 0.78) * ao;
  col += sssCol * ao;
  col += alb * uSunColor * max(windSheen, 0.0) * cloudSh * 0.32;
  col += uSunColor * tipSpec;

  col = applyAerialPerspective(col, vWorld, uCamPos);
  oFrag = vec4(skyGrade(col), 1.0);
}`;

// ---------------------------------------------------------------------------
// 2b. Tier 2: Mid-to-Shore Wide Serrated Meadow Billboard Ribbons + Reeds (1 Instanced DC, Zero Discard)
// ---------------------------------------------------------------------------
const RIBBON_VS = `#version 300 es
precision highp float;

layout(location = 0) in vec4 aVert;     // x: local X (-0.5..0.5), y: height (0..1.08), z: arch Z, w: peak phase (0..1)
layout(location = 1) in vec4 aInstPos;  // xyz: world root position, w: seed (0..1)
layout(location = 2) in vec4 aInstMeta; // x: terrain N.x, y: terrain N.z, z: width (m), w: height (m)
layout(location = 3) in float aInstKind;// 0.0: hillside meadow, 1.0: lakeside reed/sedge, 2.0: far-shore meadow bank

uniform mat4 uViewProj;
uniform vec3 uCamPos;
uniform vec4 uWindVec;

out vec3 vWorld;
out vec3 vNormal;
out vec3 vTerrainN;
out float vH;
out float vU;
out float vSeed;
out float vGust;
out float vKind;

float rHash(vec2 p) {
  uvec2 q = uvec2(ivec2(floor(p)) + ivec2(16777216)) * uvec2(1597334673u, 3812015801u);
  uint n = (q.x ^ q.y) * 1597334673u;
  return float(n >> 8u) * (1.0 / 16777216.0);
}
float rVnoise(vec2 p) {
  vec2 i = floor(p);
  vec2 f = p - i;
  vec2 u = f * f * (3.0 - 2.0 * f);
  return mix(mix(rHash(i), rHash(i + vec2(1.0, 0.0)), u.x),
             mix(rHash(i + vec2(0.0, 1.0)), rHash(i + vec2(1.0, 1.0)), u.x), u.y);
}

void main() {
  vec3 root = aInstPos.xyz;
  float seed = aInstPos.w;
  vec3 toCam = uCamPos - root;
  float dist = length(toCam);

  // Cylindrical Y-axis billboard with wide organic yaw variation so tuft clusters NEVER align into corduroy stripes!
  vec2 fwdXZ = normalize(toCam.xz + vec2(1e-5, 0.0));
  float yawJitter = (fract(seed * 23.71) - 0.5) * (aInstKind > 1.5 ? 0.95 : 1.32);
  float cj = cos(yawJitter), sj = sin(yawJitter);
  vec2 fRot = vec2(fwdXZ.x * cj - fwdXZ.y * sj, fwdXZ.x * sj + fwdXZ.y * cj);
  vec3 right = vec3(fRot.y, 0.0, -fRot.x);
  vec3 fwd = vec3(fRot.x, 0.0, fRot.y);

  // Terrain-slope hugging along ribbon width so tuft clusters sit flush on rolling hills without floating ends.
  vec3 tN = vec3(aInstMeta.x, sqrt(max(1.0 - aInstMeta.x * aInstMeta.x - aInstMeta.y * aInstMeta.y, 0.08)), aInstMeta.y);
  float slopeRight = clamp(-(right.x * tN.x + right.z * tN.z) / max(tN.y, 0.30), -0.78, 0.78);

  // Gentle near fade-in (< 17m) + smooth far fade-out at outer hillside wing (> 230m) so isolated cards never sit stranded.
  float nearRamp = aInstKind > 0.5 ? 1.0 : smoothstep(10.0, 18.0, dist);
  float wingFade = aInstKind > 0.5 ? 1.0 : (1.0 - smoothstep(235.0, 315.0, dist));
  float width = aInstMeta.z;
  float height = aInstMeta.w * nearRamp * wingFade;
  float h = clamp(aVert.y, 0.0, 1.08);
  float hNorm = clamp(h, 0.0, 1.0);
  float h2 = hNorm * hNorm;

  // Dual-wave wind driven by sky-base uWindVec + per-peak ripple along the serrated top edge.
  float spd = uWindVec.z;
  float t = uWindVec.w;
  vec2 wDir = spd > 0.05 ? uWindVec.xy / spd : vec2(0.85, -0.52);
  vec2 wPerp = vec2(-wDir.y, wDir.x);
  float along = dot(root.xz, wDir);
  float across = dot(root.xz, wPerp);
  float warp = rVnoise(root.xz * 0.035 - wDir * t * 0.08) * 3.4;
  float g1 = sin(along * 0.145 - t * (0.85 + spd * 0.24) + warp);
  float g2 = sin(along * 0.062 + across * 0.048 - t * (0.45 + spd * 0.13) + 1.7);
  float gust = clamp(0.5 + 0.34 * g1 + 0.22 * g2, 0.0, 1.0);

  float peakWave = sin(t * (2.2 + spd * 0.22) + seed * 37.0 + aVert.w * 7.5) * 0.65
                 + sin(t * (3.9 + spd * 0.30) + aVert.w * 13.0) * 0.35;
  float bendGain = (0.06 + clamp(spd / 16.0, 0.0, 1.1) * 0.44) * (aInstKind > 0.5 && aInstKind < 1.5 ? 1.20 : 1.0);
  float lean = (0.15 + 0.85 * gust) * bendGain + peakWave * (0.03 + 0.04 * clamp(spd / 14.0, 0.0, 1.0));
  vec2 windDisp = wDir * (lean * height * h2) + wPerp * (peakWave * 0.04 * height * h2);

  float xWorld = aVert.x * width;
  float archWorld = aVert.z * min(width * 0.22, 0.85);
  float sinkBase = aInstKind > 1.5 ? -0.35 : -0.14 * max(height, 0.4);
  vec3 worldPos = root
                + right * xWorld
                + fwd * archWorld
                + vec3(windDisp.x, height * h + xWorld * slopeRight + sinkBase - length(windDisp) * 0.22 * hNorm, windDisp.y);

  vec3 cardN = normalize(fwd * 0.52 + right * (aVert.x * 0.55) + vec3(0.0, 0.62 + 0.28 * hNorm, 0.0));
  vWorld = worldPos;
  vNormal = cardN;
  vTerrainN = tN;
  vH = hNorm;
  vU = aVert.x + 0.5;
  vSeed = seed;
  vGust = gust;
  vKind = aInstKind;
  gl_Position = uViewProj * vec4(worldPos, 1.0);
}`;

const RIBBON_FS = `#version 300 es
precision highp float;
precision highp int;
precision highp sampler2D;
${SKY_BASE_GLSL}
${MEADOW_COMMON_GLSL}

uniform vec3 uCamPos;
uniform vec3 uSunColor;
uniform vec3 uAmbientColor;

in vec3 vWorld;
in vec3 vNormal;
in vec3 vTerrainN;
in float vH;
in float vU;
in float vSeed;
in float vGust;
in float vKind;
out vec4 oFrag;

void main() {
  vec3 V = normalize(uCamPos - vWorld);
  vec3 bN = normalize(vNormal);
  if (!gl_FrontFacing) bN = -bN;
  // Blend 82% terrain normal so overlapping tuft clusters melt seamlessly into the hillside with zero horizontal bar edges!
  vec3 n = normalize(mix(bN, normalize(vTerrainN), 0.82));

  // Internal fine vertical blade-rib micro-shading; soft root AO (0.74) melts seamlessly into nearMeadowCol (no dark base dashes!).
  float bladeRib = 0.5 + 0.5 * sin(vU * 56.0 + vSeed * 29.0 + vH * 2.6);
  float clumpVar = 0.90 + 0.20 * fract(vSeed * 11.37);
  float ao = mix(0.74, 1.0, pow(clamp(vH, 0.0, 1.0), 1.15)) * (0.91 + 0.16 * bladeRib);

  vec3 basePatch = meadowPatchColor(vWorld.xz);
  vec3 canopyTip = vec3(0.168, 0.192, 0.056);
  vec3 groundMatch = mix(basePatch * 0.96, canopyTip * 0.88, 0.16);
  vec3 tipTint = mix(vec3(0.175, 0.218, 0.058), vec3(0.255, 0.215, 0.068), fract(vSeed * 6.73));
  vec3 alb = mix(groundMatch * 0.98, mix(basePatch * 1.16, tipTint, 0.34), smoothstep(0.14, 0.94, vH)) * clumpVar;

  if (vKind > 0.5 && vKind < 1.5) {
    // Lakeside reed / sedge clusters: lush deep emerald-olive stalks with warm golden-ochre plumes hugging the water bank.
    vec3 sedgeBase = mix(groundMatch * 0.85, vec3(0.036, 0.082, 0.034), 0.65);
    vec3 sedgeTip = mix(vec3(0.21, 0.20, 0.068), vec3(0.32, 0.25, 0.085), fract(vSeed * 9.1));
    alb = mix(sedgeBase, sedgeTip, smoothstep(0.20, 0.90, vH)) * clumpVar;
  } else if (vKind > 1.5) {
    // Far-shore alpine willow/shrub & lush reed banks matching deeper far-hill pasture.
    vec3 farPasture = mix(vec3(0.034, 0.072, 0.030), vec3(0.085, 0.118, 0.040), fract(vSeed * 4.3));
    alb = mix(farPasture * 0.78, mix(farPasture * 1.12, tipTint * 0.85, 0.22), smoothstep(0.18, 0.94, vH)) * clumpVar;
  }

  float cloudSh = sampleCloudShadow(vWorld.xz);
  float ndl = max(dot(n, uSunDir), 0.0);
  float wrapDiff = clamp((dot(n, uSunDir) + 0.36) / 1.36, 0.0, 1.0);

  float backView = pow(clamp(dot(-V, uSunDir), 0.0, 1.0), 2.8);
  float sssWeight = pow(clamp(vH, 0.0, 1.0), 1.35) * (0.36 + 0.64 * backView);
  vec3 sssTint = (vKind > 0.5 && vKind < 1.5) ? vec3(0.42, 0.36, 0.11) : vec3(0.28, 0.34, 0.072);
  vec3 sssCol = sssTint * uSunColor * sssWeight * cloudSh * 0.42;

  float windSheen = (vGust - 0.44) * clamp(uWindVec.z / 14.0, 0.15, 1.0) * vH * 0.28;
  vec3 skyAmb = mix(uAmbientColor * 0.46, uAmbientColor * 1.05, 0.5 + 0.5 * n.y);
  vec3 col = alb * (uSunColor * (mix(ndl, wrapDiff, 0.48) * cloudSh * 0.46) + skyAmb * 0.78) * ao;
  col += sssCol * ao;
  col += alb * uSunColor * max(windSheen, 0.0) * cloudSh * 0.36;

  col = applyAerialPerspective(col, vWorld, uCamPos);
  oFrag = vec4(skyGrade(col), 1.0);
}`;

// ---------------------------------------------------------------------------
// 2c. Tier 4: Far-Shore Alpine Conifer Treeline & Foothill Shrub Billboards (1 Instanced DC, Zero Discard)
// ---------------------------------------------------------------------------
const TREE_VS = `#version 300 es
precision highp float;

layout(location = 0) in vec4 aVert;     // x: local X (-0.5..0.5), y: height (0..1), z: crown side (-1..1), w: tree sub-id (0..1)
layout(location = 1) in vec4 aInstPos;  // xyz: world root position, w: seed (0..1)
layout(location = 2) in vec4 aInstMeta; // x: terrain N.x, y: terrain N.z, z: width (m), w: height (m)

uniform mat4 uViewProj;
uniform vec3 uCamPos;
uniform vec4 uWindVec;

out vec3 vWorld;
out vec3 vNormal;
out vec3 vTerrainN;
out float vH;
out float vSide;
out float vSeed;
out float vSub;

void main() {
  vec3 root = aInstPos.xyz;
  float seed = aInstPos.w;
  vec2 toCamXZ = uCamPos.xz - root.xz;
  vec2 fwdXZ = normalize(toCamXZ + vec2(1e-5, 0.0));
  vec3 right = vec3(fwdXZ.y, 0.0, -fwdXZ.x);
  vec3 fwd = vec3(fwdXZ.x, 0.0, fwdXZ.y);

  vec3 tN = vec3(aInstMeta.x, sqrt(max(1.0 - aInstMeta.x * aInstMeta.x - aInstMeta.y * aInstMeta.y, 0.08)), aInstMeta.y);
  float slopeRight = clamp(-(right.x * tN.x + right.z * tN.z) / max(tN.y, 0.35), -0.55, 0.55);

  float width = aInstMeta.z;
  float height = aInstMeta.w;
  float h = aVert.y;

  // Subtle high-altitude conifer crown sway from sky-base uWindVec.
  float spd = uWindVec.z;
  float t = uWindVec.w;
  vec2 wDir = spd > 0.05 ? uWindVec.xy / spd : vec2(0.85, -0.52);
  float sway = sin(t * (0.95 + spd * 0.08) + seed * 41.0 + root.x * 0.015) * (0.018 + clamp(spd / 18.0, 0.0, 1.0) * 0.045);
  vec2 windDisp = wDir * (sway * height * h * h);

  float xWorld = aVert.x * width;
  vec3 worldPos = root
                + right * xWorld
                + vec3(windDisp.x, height * h + xWorld * slopeRight * 0.45 - 1.4, windDisp.y);

  // Cylindrical evergreen spire normal for crisp sun-lit side vs shadowed side modeling.
  vec3 crownN = normalize(right * (aVert.z * 0.78) + fwd * 0.44 + vec3(0.0, 0.36 + 0.42 * h, 0.0));

  vWorld = worldPos;
  vNormal = crownN;
  vTerrainN = tN;
  vH = h;
  vSide = aVert.z;
  vSeed = seed;
  vSub = aVert.w;
  gl_Position = uViewProj * vec4(worldPos, 1.0);
}`;

const TREE_FS = `#version 300 es
precision highp float;
precision highp int;
precision highp sampler2D;
${SKY_BASE_GLSL}
${MEADOW_COMMON_GLSL}

uniform vec3 uCamPos;
uniform vec3 uSunColor;
uniform vec3 uAmbientColor;

in vec3 vWorld;
in vec3 vNormal;
in vec3 vTerrainN;
in float vH;
in float vSide;
in float vSeed;
in float vSub;
out vec4 oFrag;

void main() {
  vec3 V = normalize(uCamPos - vWorld);
  vec3 cN = normalize(vNormal);
  vec3 n = normalize(mix(cN, normalize(vTerrainN), 0.34));

  float treeHash = fract(vSeed * 19.37 + vSub * 0.41);
  // Deep alpine spruce/fir tones + subtle needle-bough dappling + occasional sunlit alpine larch (~10%).
  float needleNoise = mVnoise(vec2(vWorld.x * 0.28 + vWorld.z * 0.24, vWorld.y * 0.42));
  vec3 pineShadow = vec3(0.011, 0.029, 0.021);
  vec3 pineMid = mix(vec3(0.026, 0.062, 0.031), vec3(0.044, 0.082, 0.034), treeHash);
  vec3 pineSunTip = vec3(0.064, 0.104, 0.040);
  float isLarch = smoothstep(0.88, 0.95, fract(vSeed * 7.91 + vSub * 0.27));
  vec3 larchCol = vec3(0.155, 0.118, 0.036);

  // Layered evergreen bough-tier shading with grounded base AO & sunlit upper needle tips.
  float boughTier = 0.78 + 0.22 * sin(vH * 28.0 + vSeed * 14.0 + needleNoise * 2.2);
  float canopyAO = mix(0.30, 1.0, pow(clamp(vH, 0.0, 1.0), 0.82)) * boughTier * (0.84 + 0.30 * needleNoise);
  vec3 alb = mix(pineShadow, pineMid, smoothstep(0.06, 0.72, vH));
  alb = mix(alb, pineSunTip, smoothstep(0.55, 0.96, vH) * needleNoise * 0.55) * (0.85 + 0.30 * treeHash);
  alb = mix(alb, larchCol, isLarch * 0.68);

  float cloudSh = sampleCloudShadow(vWorld.xz);
  float ndl = max(dot(n, uSunDir), 0.0);
  float wrapDiff = clamp((dot(n, uSunDir) + 0.24) / 1.24, 0.0, 1.0);
  float rim = pow(1.0 - max(dot(cN, V), 0.0), 2.4) * clamp(dot(cN, uSunDir) + 0.45, 0.0, 1.0);

  vec3 skyAmb = mix(uAmbientColor * 0.32, uAmbientColor * 0.90, 0.5 + 0.5 * n.y);
  vec3 col = alb * (uSunColor * (mix(ndl, wrapDiff, 0.36) * cloudSh * 0.54) + skyAmb * 0.76) * canopyAO;
  col += uSunColor * alb * rim * 0.46 * cloudSh * vH;

  col = applyAerialPerspective(col, vWorld, uCamPos);
  oFrag = vec4(skyGrade(col), 1.0);
}`;

// ---------------------------------------------------------------------------
// 3. Calm Cloud-Reflecting Valley Lake Shaders (1 Draw Call, Zero Raymarching)
// ---------------------------------------------------------------------------
const LAKE_VS = `#version 300 es
precision highp float;
layout(location = 0) in vec3 aPos;
uniform mat4 uViewProj;
out vec3 vWorld;
void main() {
  vWorld = aPos;
  gl_Position = uViewProj * vec4(aPos, 1.0);
}`;

const LAKE_FS = `#version 300 es
precision highp float;
precision highp int;
precision highp sampler2D;
${SKY_BASE_GLSL}
${MEADOW_COMMON_GLSL}

uniform vec3 uCamPos;
uniform vec3 uSunColor;
uniform vec3 uAmbientColor;

in vec3 vWorld;
out vec4 oFrag;

// Lightweight analytic alpine silhouette reflection aligned with the lowered mountain range.
vec3 evalMountainReflection(vec3 reflDir, vec3 skyCol, float cloudSh) {
  float el = asin(clamp(reflDir.y, 0.0, 1.0));
  if (el > 0.22) return skyCol;
  float az = atan(reflDir.x, -reflDir.z);
  float r1 = 0.062 + 0.033 * sin(az * 3.2 + 0.4) + 0.022 * cos(az * 7.6 - 1.1)
           + 0.013 * abs(sin(az * 14.5 + 2.2)) + 0.006 * sin(az * 29.0);
  float colMod = 1.0 - 0.24 * exp(-pow((az - 0.03) / 0.18, 2.0));
  float ridgeEl = max(0.022, r1 * colMod);
  float mMask = 1.0 - smoothstep(ridgeEl - 0.012, ridgeEl + 0.007, el);
  if (mMask <= 0.001) return skyCol;

  float hFrac = clamp(el / max(ridgeEl, 0.01), 0.0, 1.0);
  vec3 forestBase = vec3(0.018, 0.045, 0.032);
  vec3 rockFace = vec3(0.11, 0.118, 0.132);
  vec3 snowCap = vec3(0.66, 0.72, 0.82);
  vec3 mAlb = mix(forestBase, rockFace, smoothstep(0.28, 0.64, hFrac));
  mAlb = mix(mAlb, snowCap, smoothstep(0.70, 0.94, hFrac));
  float lit = 0.35 + 0.65 * clamp(uSunDir.y * 1.4 + 0.25, 0.0, 1.0) * cloudSh;
  vec3 mCol = mAlb * (uSunColor * 0.28 * lit + uAmbientColor * 0.62);
  mCol = mix(mCol, uGroundFog.rgb * 0.88, clamp(0.26 + 0.24 * uHaze, 0.0, 0.70));
  return mix(skyCol, mCol, mMask * 0.86);
}

void main() {
  vec3 p = vWorld;
  float depth = lakeDepth(p.xz);
  vec3 toC = uCamPos - p;
  float dist = length(toC);
  vec3 V = toC / max(dist, 1e-4);

  vec2 fw = fwidth(p.xz);
  float fwm = max(fw.x, fw.y);

  // 2-octave wind micro-ripples driven by sky-base uWindVec.
  float spd = uWindVec.z;
  float t = uWindVec.w;
  vec2 wDir = spd > 0.05 ? uWindVec.xy / spd : vec2(0.85, -0.52);
  float windGain = 0.30 + clamp(spd / 16.0, 0.0, 1.15) * 0.82;
  float gust = smoothstep(0.32, 0.78, mFbm2Lo(p.xz * 0.0055 - wDir * t * 0.045));

  vec2 q1 = p.xz * 0.19 - wDir * t * (0.28 + spd * 0.05);
  float h1a = mVnoise(q1);
  float h1x = mVnoise(q1 + vec2(0.08, 0.0));
  float h1z = mVnoise(q1 + vec2(0.0, 0.08));
  vec2 g1 = vec2(h1x - h1a, h1z - h1a) / 0.08 * (0.015 * windGain * (0.55 + 0.65 * gust)) / (1.0 + fwm * 0.45);

  vec2 q2 = mat2(0.76, -0.65, 0.65, 0.76) * p.xz * 0.62 - wDir * t * (0.55 + spd * 0.09);
  float h2a = mVnoise(q2);
  float h2x = mVnoise(q2 + vec2(0.07, 0.0));
  float h2z = mVnoise(q2 + vec2(0.0, 0.07));
  vec2 g2 = vec2(h2x - h2a, h2z - h2a) / 0.07 * (0.010 * windGain * (0.45 + 0.85 * gust)) / (1.0 + fwm * 1.8);

  vec2 grad = g1 + g2;
  vec3 n = normalize(vec3(-grad.x, 1.0, -grad.y));

  float cloudSh = sampleCloudShadow(p.xz);
  float NdV = max(dot(n, V), 0.0);
  float F = 0.02 + 0.98 * pow(1.0 - NdV, 5.0);
  F = clamp(F * 1.12 + 0.035, 0.0, 1.0);

  vec3 R = reflect(-V, n);
  vec3 rUp = normalize(vec3(R.x, abs(R.y), R.z));
  vec3 skyRefl = sampleBakedSkyRGBA(rUp).rgb;
  vec3 refl = evalMountainReflection(rUp, skyRefl, cloudSh);

  // Glacial turquoise-to-deep-slate water body tint.
  vec3 lightBody = uSunColor * (max(uSunDir.y, 0.0) * cloudSh * 0.32) + uAmbientColor * 0.62;
  vec3 shallowCol = vec3(0.042, 0.245, 0.255);
  vec3 deepCol = vec3(0.012, 0.082, 0.122);
  vec3 body = mix(shallowCol, deepCol, smoothstep(1.2, 24.0, depth)) * lightBody;

  vec3 col = mix(body, refl, F);

  float sunUp = smoothstep(-0.02, 0.08, uSunDir.y);
  float rs = max(dot(R, uSunDir), 0.0);
  col += uSunColor * (pow(rs, 420.0) * 18.0 + pow(rs, 54.0) * 0.22) * cloudSh * sunUp * (0.55 + 0.65 * gust);

  vec3 shoreTint = vec3(0.065, 0.105, 0.075) * (uSunColor * max(uSunDir.y, 0.1) * cloudSh * 0.32 + uAmbientColor * 0.62);
  col = mix(col, shoreTint, (1.0 - smoothstep(0.02, 0.45, depth)) * 0.55);

  col = applyAerialPerspective(col, p, uCamPos);
  oFrag = vec4(skyGrade(col), 1.0);
}`;

// ---------------------------------------------------------------------------
// 4. Distant Soaring Bird Flock Shaders (1 Instanced Draw Call)
// ---------------------------------------------------------------------------
const BIRDS_VS = `#version 300 es
precision highp float;
layout(location = 0) in vec3 aLocal;
layout(location = 1) in vec4 aOrbit;
layout(location = 2) in vec4 aParams;

uniform mat4 uViewProj;
uniform vec4 uWindVec;

out vec3 vWorld;
out float vWing;

void main() {
  float t = uWindVec.w;
  float ang = aParams.y + t * aParams.x;
  float rad = aOrbit.w;
  vec2 drift = vec2(sin(t * 0.07 + aParams.y) * 28.0, cos(t * 0.055 + aParams.y * 1.3) * 22.0);
  vec3 center = vec3(
    aOrbit.x + drift.x + cos(ang) * rad,
    aOrbit.y + sin(t * 0.35 + aParams.y * 2.1) * 5.5,
    aOrbit.z + drift.y + sin(ang) * rad
  );
  float dirSign = sign(aParams.x);
  vec3 fwd = normalize(vec3(-sin(ang) * dirSign, 0.0, cos(ang) * dirSign));
  vec3 right = normalize(cross(fwd, vec3(0.0, 1.0, 0.0)));
  vec3 up = cross(right, fwd);
  float bank = 0.28 * dirSign;
  float cb = cos(bank), sb = sin(bank);
  vec3 rBank = right * cb + up * sb;
  vec3 uBank = up * cb - right * sb;

  float glideEnv = smoothstep(0.15, 0.65, sin(t * 0.55 + aParams.y * 3.7));
  float flap = sin(t * aParams.z + aParams.y * 11.0) * (0.20 + 0.80 * glideEnv);
  float span = abs(aLocal.x);
  vec3 lp = aLocal * aParams.w;
  lp.y += span * span * flap * 0.58 * aParams.w;
  lp.y -= span * 0.10 * aParams.w;

  vec3 worldPos = center + rBank * lp.x + uBank * lp.y + fwd * lp.z;
  vWorld = worldPos;
  vWing = span;
  gl_Position = uViewProj * vec4(worldPos, 1.0);
}`;

const BIRDS_FS = `#version 300 es
precision highp float;
precision highp int;
precision highp sampler2D;
${SKY_BASE_GLSL}

uniform vec3 uCamPos;
uniform vec3 uSunColor;
uniform vec3 uAmbientColor;

in vec3 vWorld;
in float vWing;
out vec4 oFrag;

void main() {
  vec3 base = mix(vec3(0.032, 0.036, 0.044), vec3(0.075, 0.078, 0.085), vWing);
  float sh = sampleCloudShadow(vWorld.xz);
  vec3 col = base * (uAmbientColor * 0.7 + uSunColor * 0.25 * sh);
  col = applyAerialPerspective(col, vWorld, uCamPos);
  oFrag = vec4(skyGrade(col), 1.0);
}`;

// ---------------------------------------------------------------------------
// Geometry Builders
// ---------------------------------------------------------------------------

// Higher-resolution adaptive polar grid: crisp craggy mountain ridges & smooth valley shorelines.
function buildTerrainMesh(gl, hf) {
  const NA = 340;
  const WARP = 0.44;
  const th = new Float64Array(NA + 1);
  const sn = new Float64Array(NA + 1);
  const cs = new Float64Array(NA + 1);
  for (let j = 0; j <= NA; j++) {
    const u = (j / NA) * 2 - 1;
    th[j] = Math.PI * (WARP * u + (1 - WARP) * u * u * u);
    sn[j] = Math.sin(th[j]);
    cs[j] = Math.cos(th[j]);
  }
  const radii = [0.6];
  while (radii[radii.length - 1] < 11200) {
    const r = radii[radii.length - 1];
    radii.push(r + clamp(r * 0.025, 0.7, 68));
  }
  const NR = radii.length;
  const NC = NA + 1;
  const nv = NR * NC;

  const pos = new Float32Array(nv * 3);
  const hgt = new Float32Array(nv);
  for (let i = 0; i < NR; i++) {
    const r = radii[i];
    for (let j = 0; j < NC; j++) {
      const x = r * sn[j];
      const z = -r * cs[j];
      const h = hf.H(x, z);
      const o = i * NC + j;
      pos[o * 3] = x;
      pos[o * 3 + 1] = h;
      pos[o * 3 + 2] = z;
      hgt[o] = h;
    }
  }

  const nor = new Float32Array(nv * 3);
  const ao = new Float32Array(nv);
  for (let i = 0; i < NR; i++) {
    const i0 = Math.max(0, i - 1), i1 = Math.min(NR - 1, i + 1);
    const ia = Math.max(0, i - 2), ib = Math.min(NR - 1, i + 2);
    for (let j = 0; j < NC; j++) {
      const jm = j === 0 ? NA - 1 : j - 1;
      const jp = j === NA ? 1 : j + 1;
      const o = i * NC + j;
      const a = (i * NC + jm) * 3, b = (i * NC + jp) * 3;
      const c = (i0 * NC + j) * 3, d = (i1 * NC + j) * 3;
      const tx = pos[b] - pos[a], ty = pos[b + 1] - pos[a + 1], tz = pos[b + 2] - pos[a + 2];
      const rx = pos[d] - pos[c], ry = pos[d + 1] - pos[c + 1], rz = pos[d + 2] - pos[c + 2];
      const nx = ty * rz - tz * ry;
      const ny = tz * rx - tx * rz;
      const nz = tx * ry - ty * rx;
      const l = Math.hypot(nx, ny, nz) || 1;
      nor[o * 3] = nx / l;
      nor[o * 3 + 1] = ny / l;
      nor[o * 3 + 2] = nz / l;

      const ja = (j - 2 + NA) % NA, jb = (j + 2) % NA;
      let dth = Math.abs(th[jb] - th[ja]);
      if (dth > Math.PI) dth = TAU - dth;
      const sp = Math.max(radii[ib] - radii[ia], radii[i] * dth) * 0.5;
      const avg = (hgt[ia * NC + j] + hgt[ib * NC + j] + hgt[i * NC + ja] + hgt[i * NC + jb]) * 0.25;
      ao[o] = clamp(1 - ((avg - hgt[o]) / Math.max(sp, 0.6)) * 1.45, 0.36, 1);
    }
  }

  const idx = new Uint32Array((NR - 1) * NA * 6);
  let k = 0;
  for (let i = 0; i < NR - 1; i++) {
    for (let j = 0; j < NA; j++) {
      const a = i * NC + j, b = a + 1, c = a + NC, d = c + 1;
      idx[k++] = a; idx[k++] = b; idx[k++] = c;
      idx[k++] = b; idx[k++] = d; idx[k++] = c;
    }
  }

  const vao = gl.createVertexArray();
  gl.bindVertexArray(vao);
  const vboPos = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboPos);
  gl.bufferData(gl.ARRAY_BUFFER, pos, gl.STATIC_DRAW);
  gl.enableVertexAttribArray(0);
  gl.vertexAttribPointer(0, 3, gl.FLOAT, false, 0, 0);

  const vboNor = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboNor);
  gl.bufferData(gl.ARRAY_BUFFER, nor, gl.STATIC_DRAW);
  gl.enableVertexAttribArray(1);
  gl.vertexAttribPointer(1, 3, gl.FLOAT, false, 0, 0);

  const vboAO = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboAO);
  gl.bufferData(gl.ARRAY_BUFFER, ao, gl.STATIC_DRAW);
  gl.enableVertexAttribArray(2);
  gl.vertexAttribPointer(2, 1, gl.FLOAT, false, 0, 0);

  const ibo = gl.createBuffer();
  gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, ibo);
  gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, idx, gl.STATIC_DRAW);
  gl.bindVertexArray(null);

  return { vao, count: idx.length, buffers: [vboPos, vboNor, vboAO, ibo] };
}

// Builds opaque tapered 3-blade fanned grass clump (15 triangles) or single seedhead stalk (5 tris).
function buildBladeTemplate(gl, bladeCount) {
  const verts = [];
  const subs = [];
  const indices = [];
  const hs = [0.0, 0.34, 0.68, 1.0];
  const bends = [0.0, 0.08, 0.24, 0.44];
  const subAngles = bladeCount === 3 ? [0.0, 1.05, 2.15] : [0.0];
  const subHeights = bladeCount === 3 ? [1.0, 0.86, 0.72] : [1.0];
  const subOffsets = bladeCount === 3 ? [-0.6, 0.55, 0.05] : [0.0];
  const bendSigns = bladeCount === 3 ? [1.0, -0.82, 0.65] : [1.0];

  for (let b = 0; b < bladeCount; b++) {
    const baseV = verts.length / 4;
    const subYaw = subAngles[b];
    const subH = subHeights[b];
    const subOff = subOffsets[b];
    const bendSign = bendSigns[b];
    for (let s = 0; s < 3; s++) {
      verts.push(-0.5, hs[s], bends[s] * bendSign, subYaw);
      subs.push(subH, subOff);
      verts.push(0.5, hs[s], bends[s] * bendSign, subYaw);
      subs.push(subH, subOff);
    }
    verts.push(0.0, hs[3], bends[3] * bendSign, subYaw);
    subs.push(subH, subOff);

    indices.push(baseV + 0, baseV + 1, baseV + 2, baseV + 1, baseV + 3, baseV + 2);
    indices.push(baseV + 2, baseV + 3, baseV + 4, baseV + 3, baseV + 5, baseV + 4);
    indices.push(baseV + 4, baseV + 5, baseV + 6);
  }

  const vboVert = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboVert);
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(verts), gl.STATIC_DRAW);

  const vboSub = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboSub);
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(subs), gl.STATIC_DRAW);

  const ibo = gl.createBuffer();
  gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, ibo);
  gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, new Uint16Array(indices), gl.STATIC_DRAW);

  return { vboVert, vboSub, ibo, indexCount: indices.length };
}

function buildGrassInstances(gl, hf, totalCount, mainTpl, accentTpl) {
  const accentCount = Math.max(120, Math.round(totalCount * 0.05));
  const mainCount = totalCount - accentCount;
  const rng = mulberry32(8191);

  function fillBatch(count, isAccent) {
    const posData = new Float32Array(count * 4);
    const metaData = new Float32Array(count * 4);
    const nearShare = isAccent ? 0.58 : 0.54;
    const nearN = Math.floor(count * nearShare);

    let placed = 0;
    let attempts = 0;
    while (placed < count && attempts < count * 5) {
      attempts++;
      const isNear = placed < nearN;
      const uR = rng();
      const r = isNear
        ? 0.9 + Math.pow(uR, 0.66) * 19.1
        : 16.0 + Math.pow(uR, 0.85) * 48.0;
      const uA = rng() * 2 - 1;
      const az = (0.72 * uA + 0.28 * uA * uA * uA) * 102 * DEG;
      const x = r * Math.sin(az);
      const z = -r * Math.cos(az);
      const y = hf.H(x, z);
      if (y < 1.1) continue;
      const n = hf.normalAt(x, z, 0.5);
      if (n[1] < 0.70) continue;

      const seed = rng();
      const yaw = rng() * TAU;
      const hScale = isNear ? 0.42 + rng() * 0.38 : 0.46 + rng() * 0.42;
      const o = placed * 4;
      posData[o] = x;
      posData[o + 1] = y;
      posData[o + 2] = z;
      posData[o + 3] = seed;
      metaData[o] = n[0];
      metaData[o + 1] = n[2];
      metaData[o + 2] = yaw;
      metaData[o + 3] = hScale;
      placed++;
    }
    return { posData, metaData, count: placed };
  }

  function makeInstVao(tpl, batch) {
    const vao = gl.createVertexArray();
    gl.bindVertexArray(vao);
    gl.bindBuffer(gl.ARRAY_BUFFER, tpl.vboVert);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 4, gl.FLOAT, false, 0, 0);
    gl.bindBuffer(gl.ARRAY_BUFFER, tpl.vboSub);
    gl.enableVertexAttribArray(1);
    gl.vertexAttribPointer(1, 2, gl.FLOAT, false, 0, 0);

    const vboPos = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, vboPos);
    gl.bufferData(gl.ARRAY_BUFFER, batch.posData, gl.STATIC_DRAW);
    gl.enableVertexAttribArray(2);
    gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(2, 1);

    const vboMeta = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, vboMeta);
    gl.bufferData(gl.ARRAY_BUFFER, batch.metaData, gl.STATIC_DRAW);
    gl.enableVertexAttribArray(3);
    gl.vertexAttribPointer(3, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(3, 1);

    gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, tpl.ibo);
    gl.bindVertexArray(null);
    return { vao, count: batch.count, indexCount: tpl.indexCount, buffers: [vboPos, vboMeta] };
  }

  const mainBatch = fillBatch(mainCount, false);
  const accentBatch = fillBatch(accentCount, true);
  return {
    main: makeInstVao(mainTpl, mainBatch),
    accent: makeInstVao(accentTpl, accentBatch),
    totalInstances: mainBatch.count + accentBatch.count,
  };
}

// Builds 100% opaque organic mounded 12-peak grass-tuft cluster ribbon (36 triangles, zero discard).
// Ends taper softly to zero height with deep serrated valleys so instances look like lush meadow hummocks, NEVER boxy bars!
function buildMeadowRibbonTemplate(gl) {
  const segs = 12;
  const verts = [];
  const indices = [];
  const peakRaw = [0.56, 0.88, 0.78, 1.04, 0.84, 1.08, 0.92, 1.05, 0.82, 0.94, 0.76, 0.52];
  const valleyRaw = [0.00, 0.18, 0.24, 0.22, 0.28, 0.24, 0.30, 0.22, 0.26, 0.22, 0.18, 0.14, 0.00];

  // Bottom row (indices 0..segs)
  for (let i = 0; i <= segs; i++) {
    const u = i / segs;
    const x = u - 0.5;
    const arch = (1 - 4 * x * x) * 0.24;
    verts.push(x, 0.0, arch, u);
  }
  // Mid deeply-serrated valley row with soft dome taper to 0 at left/right edges
  for (let i = 0; i <= segs; i++) {
    const u = i / segs;
    const x = u - 0.5;
    const env = Math.sin(u * Math.PI);
    const arch = (1 - 4 * x * x) * 0.30;
    verts.push(x, valleyRaw[i] * Math.pow(env, 0.45), arch, u);
  }
  // 12 irregular pointed grass-blade cluster peaks rising from the mounded crown
  const peakBase = 2 * (segs + 1);
  for (let i = 0; i < segs; i++) {
    const u = (i + 0.5 + (i % 2 === 0 ? -0.10 : 0.10)) / segs;
    const x = u - 0.5;
    const env = Math.pow(Math.sin(u * Math.PI), 0.35);
    const arch = (1 - 4 * x * x) * 0.40;
    verts.push(x, peakRaw[i] * env, arch, u);
  }

  for (let i = 0; i < segs; i++) {
    const b0 = i, b1 = i + 1;
    const m0 = segs + 1 + i, m1 = segs + 1 + i + 1;
    const p = peakBase + i;
    indices.push(b0, b1, m0, b1, m1, m0);
    indices.push(m0, m1, p);
  }

  const vboVert = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboVert);
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(verts), gl.STATIC_DRAW);

  const ibo = gl.createBuffer();
  gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, ibo);
  gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, new Uint16Array(indices), gl.STATIC_DRAW);

  return { vboVert, ibo, indexCount: indices.length };
}

function buildRibbonInstances(gl, hf, totalCount, tpl) {
  const rng = mulberry32(4391);
  const nzShore = createNoise2D(2903);
  const posData = new Float32Array(totalCount * 4);
  const metaData = new Float32Array(totalCount * 4);
  const kindData = new Float32Array(totalCount);

  const nearSlopeTarget = Math.floor(totalCount * 0.68);
  const shoreReedTarget = Math.floor(totalCount * 0.18);
  const farShoreTarget = totalCount - nearSlopeTarget - shoreReedTarget;

  let placed = 0;

  // Zone A: Continuous dense mid-to-shore near hillside carpeting (~14m ALL THE WAY down to the water bank!).
  // Concentrated in the primary panoramic corridor (±62°) with extra flank coverage (±92°) for drag look-around.
  let attempts = 0;
  let zonePlaced = 0;
  while (zonePlaced < nearSlopeTarget && attempts < nearSlopeTarget * 8) {
    attempts++;
    const uR = rng();
    const r = 14.0 + Math.pow(uR, 0.76) * 242.0;
    const uA = rng() * 2 - 1;
    const wideWing = rng() < 0.18;
    const maxDeg = wideWing ? 94 : 64;
    const az = (0.56 * uA + 0.44 * uA * uA * uA) * maxDeg * DEG;
    const x = r * Math.sin(az);
    const z = -r * Math.cos(az);
    if (hf.lakeS(x, z) < 1.003) continue;
    const y = hf.H(x, z);
    if (y < 0.15 || y > 78) continue;
    const n = hf.normalAt(x, z, 0.8);
    if (n[1] < 0.64) continue;

    const tDist = smoothstep(16, 220, r);
    const w = lerp(1.95, 4.9, tDist) * (0.76 + rng() * 0.52);
    const h = lerp(0.56, 1.18, tDist) * (0.76 + rng() * 0.52);
    const o = placed * 4;
    posData[o] = x; posData[o + 1] = y; posData[o + 2] = z; posData[o + 3] = rng();
    metaData[o] = n[0]; metaData[o + 1] = n[2]; metaData[o + 2] = w; metaData[o + 3] = h;
    kindData[placed] = 0.0;
    placed++;
    zonePlaced++;
  }

  // Zone B: Lush organic lakeside reed & sedge banks wading right into the near water edge (ZERO bald mud/gravel rim!).
  attempts = 0;
  zonePlaced = 0;
  while (zonePlaced < shoreReedTarget && attempts < shoreReedTarget * 40) {
    attempts++;
    const x = (rng() * 2 - 1) * 390;
    const z = -175 - rng() * 195;
    const s = hf.lakeS(x, z);
    if (s < 0.996 || s > 1.095) continue;
    // Slight organic cove clustering while maintaining rich reed coverage across the visible near shoreline.
    if (fbm2D(nzShore, x * 0.022, z * 0.022, 2) < -0.34 && rng() < 0.55) continue;
    const y = hf.H(x, z);
    if (y < -0.18 || y > 2.8) continue;
    const n = hf.normalAt(x, z, 0.8);
    if (n[1] < 0.62) continue;

    const w = 2.8 + rng() * 2.8;
    const h = 1.55 + rng() * 1.35;
    const o = placed * 4;
    posData[o] = x; posData[o + 1] = Math.max(y, -0.05); posData[o + 2] = z; posData[o + 3] = rng();
    metaData[o] = n[0]; metaData[o + 1] = n[2]; metaData[o + 2] = w; metaData[o + 3] = h;
    kindData[placed] = 1.0;
    placed++;
    zonePlaced++;
  }

  // Zone C: Far lake shore & lateral valley meadow-bank / willow-shrub silhouettes visible across the water.
  attempts = 0;
  zonePlaced = 0;
  while (zonePlaced < farShoreTarget && attempts < farShoreTarget * 24) {
    attempts++;
    const x = (rng() * 2 - 1) * 860;
    const z = -340 - Math.pow(rng(), 0.74) * 760;
    const s = hf.lakeS(x, z);
    if (s < 1.004) continue;
    if (z > -320 && Math.abs(x) < 250) continue;
    const y = hf.H(x, z);
    if (y < 0.12 || y > 58) continue;
    const n = hf.normalAt(x, z, 1.4);
    if (n[1] < 0.60) continue;

    const shoreBoost = smoothstep(1.22, 1.02, s);
    const w = lerp(5.4, 9.6, shoreBoost) * (0.75 + rng() * 0.55);
    const h = lerp(2.0, 4.4, shoreBoost) * (0.75 + rng() * 0.55);
    const o = placed * 4;
    posData[o] = x; posData[o + 1] = y; posData[o + 2] = z; posData[o + 3] = rng();
    metaData[o] = n[0]; metaData[o + 1] = n[2]; metaData[o + 2] = w; metaData[o + 3] = h;
    kindData[placed] = 2.0;
    placed++;
    zonePlaced++;
  }

  const vao = gl.createVertexArray();
  gl.bindVertexArray(vao);
  gl.bindBuffer(gl.ARRAY_BUFFER, tpl.vboVert);
  gl.enableVertexAttribArray(0);
  gl.vertexAttribPointer(0, 4, gl.FLOAT, false, 0, 0);

  const vboPos = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboPos);
  gl.bufferData(gl.ARRAY_BUFFER, posData.subarray(0, placed * 4), gl.STATIC_DRAW);
  gl.enableVertexAttribArray(1);
  gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 0, 0);
  gl.vertexAttribDivisor(1, 1);

  const vboMeta = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboMeta);
  gl.bufferData(gl.ARRAY_BUFFER, metaData.subarray(0, placed * 4), gl.STATIC_DRAW);
  gl.enableVertexAttribArray(2);
  gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 0, 0);
  gl.vertexAttribDivisor(2, 1);

  const vboKind = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboKind);
  gl.bufferData(gl.ARRAY_BUFFER, kindData.subarray(0, placed), gl.STATIC_DRAW);
  gl.enableVertexAttribArray(3);
  gl.vertexAttribPointer(3, 1, gl.FLOAT, false, 0, 0);
  gl.vertexAttribDivisor(3, 1);

  gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, tpl.ibo);
  gl.bindVertexArray(null);
  return { vao, count: placed, indexCount: tpl.indexCount, buffers: [vboPos, vboMeta, vboKind] };
}

// Builds 100% opaque slender organic 4-tree alpine spruce & shrub stand (zero discard).
// Narrow asymmetric evergreen spires + low underbrush skirt read as natural conifer forest groves, never wide flat triangles!
function buildConiferTemplate(gl) {
  const verts = [];
  const indices = [];

  function addSpruce(cx, scaleW, scaleH, subId) {
    // 4 stacked narrow jagged evergreen bough tiers forming a slender alpine spruce spire.
    const tiers = [
      { y0: 0.00, y1: 0.34, w0: 0.21, w1: 0.05 },
      { y0: 0.22, y1: 0.58, w0: 0.18, w1: 0.04 },
      { y0: 0.44, y1: 0.80, w0: 0.14, w1: 0.03 },
      { y0: 0.66, y1: 1.00, w0: 0.095, w1: 0.00 },
    ];
    for (const tr of tiers) {
      const base = verts.length / 4;
      const y0 = tr.y0 * scaleH;
      const y1 = tr.y1 * scaleH;
      const w0 = tr.w0 * scaleW;
      const w1 = tr.w1 * scaleW;
      verts.push(cx - w0, y0, -1.0, subId);
      verts.push(cx,      y0,  0.0, subId);
      verts.push(cx + w0, y0,  1.0, subId);
      if (w1 > 0.001) {
        verts.push(cx - w1, y1, -0.45, subId);
        verts.push(cx + w1, y1,  0.45, subId);
        indices.push(base + 0, base + 1, base + 3);
        indices.push(base + 1, base + 4, base + 3);
        indices.push(base + 1, base + 2, base + 4);
      } else {
        verts.push(cx, y1, 0.0, subId);
        indices.push(base + 0, base + 1, base + 3);
        indices.push(base + 1, base + 2, base + 3);
      }
    }
  }

  // Asymmetric 4-spruce alpine stand with staggered heights so stands interlock into irregular natural treeline silhouettes.
  addSpruce(-0.32, 0.82, 0.62, 0.0);
  addSpruce(-0.10, 0.96, 0.94, 0.33);
  addSpruce( 0.12, 1.00, 1.00, 0.66);
  addSpruce( 0.34, 0.78, 0.56, 1.0);

  const vboVert = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboVert);
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(verts), gl.STATIC_DRAW);

  const ibo = gl.createBuffer();
  gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, ibo);
  gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, new Uint16Array(indices), gl.STATIC_DRAW);

  return { vboVert, ibo, indexCount: indices.length };
}

function buildTreeInstances(gl, hf, totalCount, tpl) {
  const rng = mulberry32(6143);
  const posData = new Float32Array(totalCount * 4);
  const metaData = new Float32Array(totalCount * 4);

  const shoreGroveTarget = Math.floor(totalCount * 0.44);
  const flankFootTarget = totalCount - shoreGroveTarget;

  let placed = 0;

  // Belt 1: Cohesive pine groves aligned identically with TERRAIN_FS alpineGrove() forest floor shadows
  // (strict grove threshold eliminates isolated chess-piece triangle trees on open bright meadows).
  let attempts = 0;
  let beltPlaced = 0;
  while (beltPlaced < shoreGroveTarget && attempts < shoreGroveTarget * 34) {
    attempts++;
    const x = (rng() * 2 - 1) * 1240;
    const z = -345 - Math.pow(rng(), 0.72) * 1080;
    if (hf.lakeS(x, z) < 1.022) continue;
    if (z > -325 && Math.abs(x) < 290) continue;
    const y = hf.H(x, z);
    if (y < 2.6 || y > 138) continue;
    const n = hf.normalAt(x, z, 2.0);
    if (n[1] < 0.58) continue;
    const grove = hf.groveDensity(x, z, y);
    if (grove < 0.54) continue;
    // Soft feathered grove margin: smaller saplings/shrubs near edge (0.54..0.72), tall dense stands inside.
    const edgeFactor = smoothstep(0.54, 0.74, grove);
    if (edgeFactor < 0.35 && rng() < 0.52) continue;

    const h = (14.0 + rng() * 20.0) * lerp(0.52, 1.15, edgeFactor) * lerp(0.86, 1.14, smoothstep(4, 65, y));
    const w = h * (0.78 + rng() * 0.28);
    const o = placed * 4;
    posData[o] = x; posData[o + 1] = y; posData[o + 2] = z; posData[o + 3] = rng();
    metaData[o] = n[0]; metaData[o + 1] = n[2]; metaData[o + 2] = w; metaData[o + 3] = h;
    placed++;
    beltPlaced++;
  }

  // Belt 2: Lower mountain foothill treeline & valley flanks climbing up to alpine timberline (~295m).
  attempts = 0;
  beltPlaced = 0;
  while (beltPlaced < flankFootTarget && attempts < flankFootTarget * 28) {
    attempts++;
    const x = (rng() * 2 - 1) * 2380;
    const z = -520 - Math.pow(rng(), 0.80) * 2380;
    if (hf.lakeS(x, z) < 1.04) continue;
    const y = hf.H(x, z);
    if (y < 14 || y > 295) continue;
    const n = hf.normalAt(x, z, 3.0);
    if (n[1] < 0.56) continue;
    const grove = hf.groveDensity(x, z, y);
    if (grove < 0.50) continue;

    // Krummholz taper as trees approach upper alpine timberline (165..295m) & grove borders.
    const edgeFactor = smoothstep(0.50, 0.74, grove);
    const altScale = lerp(1.15, 0.48, smoothstep(165, 295, y));
    const h = (16.5 + rng() * 22.0) * altScale * lerp(0.62, 1.08, edgeFactor);
    const w = h * (0.80 + rng() * 0.28);
    const o = placed * 4;
    posData[o] = x; posData[o + 1] = y; posData[o + 2] = z; posData[o + 3] = rng();
    metaData[o] = n[0]; metaData[o + 1] = n[2]; metaData[o + 2] = w; metaData[o + 3] = h;
    placed++;
    beltPlaced++;
  }

  const vao = gl.createVertexArray();
  gl.bindVertexArray(vao);
  gl.bindBuffer(gl.ARRAY_BUFFER, tpl.vboVert);
  gl.enableVertexAttribArray(0);
  gl.vertexAttribPointer(0, 4, gl.FLOAT, false, 0, 0);

  const vboPos = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboPos);
  gl.bufferData(gl.ARRAY_BUFFER, posData.subarray(0, placed * 4), gl.STATIC_DRAW);
  gl.enableVertexAttribArray(1);
  gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 0, 0);
  gl.vertexAttribDivisor(1, 1);

  const vboMeta = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboMeta);
  gl.bufferData(gl.ARRAY_BUFFER, metaData.subarray(0, placed * 4), gl.STATIC_DRAW);
  gl.enableVertexAttribArray(2);
  gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 0, 0);
  gl.vertexAttribDivisor(2, 1);

  gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, tpl.ibo);
  gl.bindVertexArray(null);
  return { vao, count: placed, indexCount: tpl.indexCount, buffers: [vboPos, vboMeta] };
}

function buildLakeMesh(gl) {
  const NX = 44, NZ = 44;
  const x0 = -500, x1 = 460, z0 = -860, z1 = -180;
  const pos = new Float32Array((NX + 1) * (NZ + 1) * 3);
  let p = 0;
  for (let iz = 0; iz <= NZ; iz++) {
    const z = lerp(z0, z1, iz / NZ);
    for (let ix = 0; ix <= NX; ix++) {
      pos[p++] = lerp(x0, x1, ix / NX);
      pos[p++] = 0.0;
      pos[p++] = z;
    }
  }
  const idx = new Uint16Array(NX * NZ * 6);
  let k = 0;
  const row = NX + 1;
  for (let iz = 0; iz < NZ; iz++) {
    for (let ix = 0; ix < NX; ix++) {
      const a = iz * row + ix, b = a + 1, c = a + row, d = c + 1;
      idx[k++] = a; idx[k++] = c; idx[k++] = b;
      idx[k++] = b; idx[k++] = c; idx[k++] = d;
    }
  }
  const vao = gl.createVertexArray();
  gl.bindVertexArray(vao);
  const vbo = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vbo);
  gl.bufferData(gl.ARRAY_BUFFER, pos, gl.STATIC_DRAW);
  gl.enableVertexAttribArray(0);
  gl.vertexAttribPointer(0, 3, gl.FLOAT, false, 0, 0);
  const ibo = gl.createBuffer();
  gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, ibo);
  gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, idx, gl.STATIC_DRAW);
  gl.bindVertexArray(null);
  return { vao, count: idx.length, buffers: [vbo, ibo] };
}

function buildBirdFlock(gl, count = 28) {
  const verts = new Float32Array([
    0.0, 0.0, 0.34,   -0.52, 0.04, 0.06,   0.0, 0.0, -0.22,
    -0.52, 0.04, 0.06, -1.0, 0.0, -0.18,   -0.46, 0.0, -0.14,
    0.0, 0.0, 0.34,    0.0, 0.0, -0.22,     0.52, 0.04, 0.06,
    0.52, 0.04, 0.06,  0.46, 0.0, -0.14,    1.0, 0.0, -0.18,
  ]);
  const rng = mulberry32(2026);
  const orbitData = new Float32Array(count * 4);
  const paramData = new Float32Array(count * 4);
  for (let i = 0; i < count; i++) {
    const cluster = i < count * 0.6 ? 0 : 1;
    const cx = cluster === 0 ? -55 + (rng() - 0.5) * 140 : 145 + (rng() - 0.5) * 150;
    const cz = cluster === 0 ? -420 + (rng() - 0.5) * 160 : -580 + (rng() - 0.5) * 180;
    const alt = 58 + rng() * 72;
    const rad = 52 + rng() * 95;
    orbitData.set([cx, alt, cz, rad], i * 4);
    const speed = (0.09 + rng() * 0.07) * (cluster === 0 ? 1 : -1);
    const phase = rng() * TAU;
    const flapRate = 6.2 + rng() * 3.4;
    const scale = 1.45 + rng() * 1.15;
    paramData.set([speed, phase, flapRate, scale], i * 4);
  }

  const vao = gl.createVertexArray();
  gl.bindVertexArray(vao);
  const vboMesh = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboMesh);
  gl.bufferData(gl.ARRAY_BUFFER, verts, gl.STATIC_DRAW);
  gl.enableVertexAttribArray(0);
  gl.vertexAttribPointer(0, 3, gl.FLOAT, false, 0, 0);

  const vboOrbit = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboOrbit);
  gl.bufferData(gl.ARRAY_BUFFER, orbitData, gl.STATIC_DRAW);
  gl.enableVertexAttribArray(1);
  gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 0, 0);
  gl.vertexAttribDivisor(1, 1);

  const vboParam = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboParam);
  gl.bufferData(gl.ARRAY_BUFFER, paramData, gl.STATIC_DRAW);
  gl.enableVertexAttribArray(2);
  gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 0, 0);
  gl.vertexAttribDivisor(2, 1);
  gl.bindVertexArray(null);

  return { vao, vertCount: 12, instanceCount: count, buffers: [vboMesh, vboOrbit, vboParam] };
}

// ---------------------------------------------------------------------------
// createMeadowGround(gl, options)
// ---------------------------------------------------------------------------
export function createMeadowGround(gl, options = {}) {
  const hf = createAlpineHeightfield();
  const eyeGroundY = hf.H(0, 0);

  const terrainProg = compileProgram(gl, TERRAIN_VS, TERRAIN_FS, 'meadow-terrain');
  const grassProg = compileProgram(gl, GRASS_VS, GRASS_FS, 'meadow-grass');
  const ribbonProg = compileProgram(gl, RIBBON_VS, RIBBON_FS, 'meadow-ribbons');
  const treeProg = compileProgram(gl, TREE_VS, TREE_FS, 'meadow-treeline');
  const lakeProg = compileProgram(gl, LAKE_VS, LAKE_FS, 'meadow-lake');
  const birdProg = compileProgram(gl, BIRDS_VS, BIRDS_FS, 'meadow-birds');

  const terrain = buildTerrainMesh(gl, hf);
  const lake = buildLakeMesh(gl);
  const birds = buildBirdFlock(gl, 28);
  const mainTpl = buildBladeTemplate(gl, 3);
  const accentTpl = buildBladeTemplate(gl, 1);
  const ribbonTpl = buildMeadowRibbonTemplate(gl);
  const treeTpl = buildConiferTemplate(gl);

  let currentQuality = null;
  let grass = null;
  let ribbons = null;
  let trees = null;
  let disposed = false;

  function disposeFoliage() {
    if (grass) {
      gl.deleteVertexArray(grass.main.vao);
      for (const b of grass.main.buffers) gl.deleteBuffer(b);
      gl.deleteVertexArray(grass.accent.vao);
      for (const b of grass.accent.buffers) gl.deleteBuffer(b);
      grass = null;
    }
    if (ribbons) {
      gl.deleteVertexArray(ribbons.vao);
      for (const b of ribbons.buffers) gl.deleteBuffer(b);
      ribbons = null;
    }
    if (trees) {
      gl.deleteVertexArray(trees.vao);
      for (const b of trees.buffers) gl.deleteBuffer(b);
      trees = null;
    }
  }

  function setQuality(quality) {
    const q = GRASS_COUNTS[quality] ? quality : 'balanced';
    if (q === currentQuality && grass && ribbons && trees) return;
    disposeFoliage();
    currentQuality = q;
    grass = buildGrassInstances(gl, hf, GRASS_COUNTS[q], mainTpl, accentTpl);
    ribbons = buildRibbonInstances(gl, hf, RIBBON_COUNTS[q], ribbonTpl);
    trees = buildTreeInstances(gl, hf, TREE_COUNTS[q], treeTpl);
  }

  setQuality(options.quality || 'balanced');

  function getDefaultCamera() {
    return {
      eye: [0, eyeGroundY + 1.72, 0],
      yaw: 0,
      pitch: 0.078, // generous open sky headroom for soaring clouds while lush meadow fills the lower third
      fovYDeg: 52,
    };
  }

  function render(camera, skyBase, layers) {
    if (disposed || gl.isContextLost()) return { drawCalls: 0, grassInstances: 0, ribbonInstances: 0, treeInstances: 0 };
    const env = skyBase.getEnvironmentState();
    let drawCalls = 0;
    let grassDrawn = 0;
    let ribbonDrawn = 0;
    let treeDrawn = 0;

    gl.enable(gl.DEPTH_TEST);
    gl.depthMask(true);
    gl.depthFunc(gl.LESS);
    gl.disable(gl.BLEND);

    if (layers.terrain !== false) {
      gl.enable(gl.CULL_FACE);
      gl.cullFace(gl.BACK);
      gl.useProgram(terrainProg.program);
      skyBase.bindSamplers(gl, terrainProg.program, 0);
      gl.uniformMatrix4fv(terrainProg.u.uViewProj, false, camera.viewProj);
      gl.uniform3fv(terrainProg.u.uCamPos, camera.eye);
      gl.uniform3fv(terrainProg.u.uSunColor, env.sunColor);
      gl.uniform3fv(terrainProg.u.uAmbientColor, env.ambientColor);
      gl.bindVertexArray(terrain.vao);
      gl.drawElements(gl.TRIANGLES, terrain.count, gl.UNSIGNED_INT, 0);
      drawCalls++;
    }

    if (layers.grass !== false && grass) {
      gl.disable(gl.CULL_FACE);
      gl.useProgram(grassProg.program);
      skyBase.bindSamplers(gl, grassProg.program, 0);
      gl.uniformMatrix4fv(grassProg.u.uViewProj, false, camera.viewProj);
      gl.uniform3fv(grassProg.u.uCamPos, camera.eye);
      gl.uniform3fv(grassProg.u.uSunColor, env.sunColor);
      gl.uniform3fv(grassProg.u.uAmbientColor, env.ambientColor);

      gl.uniform1f(grassProg.u.uKind, 0.0);
      gl.bindVertexArray(grass.main.vao);
      gl.drawElementsInstanced(gl.TRIANGLES, grass.main.indexCount, gl.UNSIGNED_SHORT, 0, grass.main.count);
      drawCalls++;
      grassDrawn += grass.main.count;

      gl.uniform1f(grassProg.u.uKind, 1.0);
      gl.bindVertexArray(grass.accent.vao);
      gl.drawElementsInstanced(gl.TRIANGLES, grass.accent.indexCount, gl.UNSIGNED_SHORT, 0, grass.accent.count);
      drawCalls++;
      grassDrawn += grass.accent.count;
    }

    if (layers.ribbons !== false && ribbons) {
      gl.disable(gl.CULL_FACE);
      gl.useProgram(ribbonProg.program);
      skyBase.bindSamplers(gl, ribbonProg.program, 0);
      gl.uniformMatrix4fv(ribbonProg.u.uViewProj, false, camera.viewProj);
      gl.uniform3fv(ribbonProg.u.uCamPos, camera.eye);
      gl.uniform3fv(ribbonProg.u.uSunColor, env.sunColor);
      gl.uniform3fv(ribbonProg.u.uAmbientColor, env.ambientColor);
      gl.bindVertexArray(ribbons.vao);
      gl.drawElementsInstanced(gl.TRIANGLES, ribbons.indexCount, gl.UNSIGNED_SHORT, 0, ribbons.count);
      drawCalls++;
      ribbonDrawn = ribbons.count;
    }

    if (layers.treeline !== false && trees) {
      gl.disable(gl.CULL_FACE);
      gl.useProgram(treeProg.program);
      skyBase.bindSamplers(gl, treeProg.program, 0);
      gl.uniformMatrix4fv(treeProg.u.uViewProj, false, camera.viewProj);
      gl.uniform3fv(treeProg.u.uCamPos, camera.eye);
      gl.uniform3fv(treeProg.u.uSunColor, env.sunColor);
      gl.uniform3fv(treeProg.u.uAmbientColor, env.ambientColor);
      gl.bindVertexArray(trees.vao);
      gl.drawElementsInstanced(gl.TRIANGLES, trees.indexCount, gl.UNSIGNED_SHORT, 0, trees.count);
      drawCalls++;
      treeDrawn = trees.count;
    }

    if (layers.lake !== false) {
      gl.disable(gl.CULL_FACE);
      gl.useProgram(lakeProg.program);
      skyBase.bindSamplers(gl, lakeProg.program, 0);
      gl.uniformMatrix4fv(lakeProg.u.uViewProj, false, camera.viewProj);
      gl.uniform3fv(lakeProg.u.uCamPos, camera.eye);
      gl.uniform3fv(lakeProg.u.uSunColor, env.sunColor);
      gl.uniform3fv(lakeProg.u.uAmbientColor, env.ambientColor);
      gl.bindVertexArray(lake.vao);
      gl.drawElements(gl.TRIANGLES, lake.count, gl.UNSIGNED_SHORT, 0);
      drawCalls++;
    }

    if (layers.birds !== false) {
      gl.disable(gl.CULL_FACE);
      gl.useProgram(birdProg.program);
      skyBase.bindSamplers(gl, birdProg.program, 0);
      gl.uniformMatrix4fv(birdProg.u.uViewProj, false, camera.viewProj);
      gl.uniform3fv(birdProg.u.uCamPos, camera.eye);
      gl.uniform3fv(birdProg.u.uSunColor, env.sunColor);
      gl.uniform3fv(birdProg.u.uAmbientColor, env.ambientColor);
      gl.bindVertexArray(birds.vao);
      gl.drawArraysInstanced(gl.TRIANGLES, 0, birds.vertCount, birds.instanceCount);
      drawCalls++;
    }

    gl.bindVertexArray(null);
    return {
      drawCalls,
      grassInstances: grassDrawn + ribbonDrawn + treeDrawn,
      heroInstances: grassDrawn,
      ribbonInstances: ribbonDrawn,
      treeInstances: treeDrawn,
    };
  }

  function dispose() {
    if (disposed) return;
    disposed = true;
    if (!gl.isContextLost()) {
      disposeFoliage();
      for (const b of [
        mainTpl.vboVert, mainTpl.vboSub, mainTpl.ibo,
        accentTpl.vboVert, accentTpl.vboSub, accentTpl.ibo,
        ribbonTpl.vboVert, ribbonTpl.ibo,
        treeTpl.vboVert, treeTpl.ibo,
      ]) {
        gl.deleteBuffer(b);
      }
      gl.deleteVertexArray(terrain.vao);
      for (const b of terrain.buffers) gl.deleteBuffer(b);
      gl.deleteVertexArray(lake.vao);
      for (const b of lake.buffers) gl.deleteBuffer(b);
      gl.deleteVertexArray(birds.vao);
      for (const b of birds.buffers) gl.deleteBuffer(b);
      for (const p of [terrainProg, grassProg, ribbonProg, treeProg, lakeProg, birdProg]) gl.deleteProgram(p.program);
    }
  }

  return {
    id: 'meadow',
    label: '고산 초원',
    setQuality,
    getDefaultCamera,
    getGrassCount: () => (grass ? grass.totalInstances : 0) + (ribbons ? ribbons.count : 0) + (trees ? trees.count : 0),
    render,
    dispose,
  };
}
