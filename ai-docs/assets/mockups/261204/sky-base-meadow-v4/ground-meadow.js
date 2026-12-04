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
        const crest = (520 + 360 * Math.pow(tri, 1.35) * peakK[k]) * colDip;
        const rd1 = ridged2D(nz1, x * 0.00095 + 3.3, z * 0.00095 - 1.1, 5);
        const rd2 = ridged2D(nz3, x * 0.0024 - 1.8, z * 0.0024 + 4.1, 4);
        let mh = crest * Math.pow(m, 1.55) * (0.56 + 0.46 * rd1 + 0.22 * rd2) + 80 * Math.pow(m, 6);
        const strataOff = 22 * nz3(x * 0.0024, z * 0.0024);
        mh = terrace(mh + strataOff, 54, 0.24 * smoothstep(180, 440, mh) * (1 - smoothstep(780, 980, mh))) - strataOff;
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
        const heroBoost = 1 + 0.28 * Math.exp(-Math.pow((q.t - 0.50) / 0.18, 2));
        const crest = (860 + 520 * Math.pow(tri, 1.3) * peakK[k]) * heroBoost;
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

  return { H, normalAt, lakeS, lakeCx, lakeHw };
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
  float snowLine = 420.0 + 210.0 * (nA - 0.5) + 80.0 * (nB - 0.5);
  float gullyCatch = (1.0 - vAO) * 0.65 + smoothstep(0.55, 0.82, nC) * 0.18;
  float snowHold = smoothstep(0.56, 0.78, ng.y + gullyCatch);
  float snowStrata = smoothstep(0.32, 0.72, nB + strata * 0.22);
  float snow = smoothstep(snowLine - 60.0, snowLine + 115.0, y) * clamp(snowHold * (0.68 + 0.45 * snowStrata), 0.0, 1.0);

  // Dense dark-pine montane conifer forest covering valley flanks & lower foothills.
  float treeLine = 290.0 + 145.0 * (nA - 0.5);
  float farValley = smoothstep(-175.0, -350.0, p.z) + smoothstep(260.0, 560.0, abs(p.x));
  float forest = clamp(farValley, 0.0, 1.0)
               * (1.0 - smoothstep(treeLine - 55.0, treeLine + 45.0, y))
               * smoothstep(0.60, 0.78, ng.y)
               * smoothstep(2.8, 12.0, y);
  float crownFine = mVnoise(p.xz * 0.34);
  float crownMacro = mFbm2Lo(p.xz * 0.035 + vec2(7.3, -4.1));
  vec3 pineDeep = vec3(0.015, 0.040, 0.026);
  vec3 pineMid = vec3(0.038, 0.076, 0.036);
  vec3 forestCol = mix(pineDeep, pineMid, mix(0.45, crownFine, detail) * (0.65 + 0.6 * crownMacro));
  // Scattered alpine larch & sunlit meadow clearings inside the conifer belt.
  forestCol = mix(forestCol, vec3(0.15, 0.115, 0.038), smoothstep(0.75, 0.88, mVnoise(p.xz * 0.095 + 5.0)) * 0.38);

  // Scree & talus aprons below cliffs and above treeline.
  float scree = smoothstep(0.48, 0.80, ng.y) * (1.0 - forest)
              * smoothstep(85.0, 210.0, y) * (1.0 - smoothstep(snowLine - 15.0, snowLine + 100.0, y));
  vec3 screeCol = vec3(0.24, 0.235, 0.225) * (0.82 + 0.28 * mVnoise(p.xz * 0.38) * detail);

  // Highland sunlit meadow carpet (foreground + midground rolling slopes + subalpine pastures).
  float meadowMask = (1.0 - smoothstep(68.0, 185.0, y))
                   * smoothstep(0.66, 0.84, ng.y)
                   * smoothstep(1.2, 6.5, y)
                   * (1.0 - forest * 0.90);
  vec3 meadowCol = meadowPatchColor(p.xz);
  // Subtle organic soil base under near instanced grass (blended smoothly so no dark cutout gaps).
  float nearSoil = 1.0 - smoothstep(14.0, 44.0, dist);
  meadowCol *= mix(1.0, 0.74, nearSoil * 0.65);
  // Far meadow wind-wave sheen (35m+) matched identically to instanced grass gust waves!
  float farSheenMask = smoothstep(22.0, 54.0, dist) * meadowMask;
  float gust = meadowWindWave(p.xz, uWindVec);
  float windAmt = clamp(uWindVec.z / 14.0, 0.12, 1.0);
  meadowCol *= 1.0 + (gust - 0.45) * 0.30 * windAmt * farSheenMask;
  meadowCol *= 0.90 + 0.18 * mVnoise(p.xz * 1.45) * detail;

  // Wet gravel & pebble band along the lake shore.
  float shore = 1.0 - smoothstep(0.8, 3.6, y + nB * 1.6);
  vec3 gravel = vec3(0.30, 0.285, 0.255) * (0.84 + 0.26 * mVnoise(p.xz * 1.8) * detail);
  gravel *= mix(0.55, 1.0, smoothstep(-0.2, 0.65, y));

  vec3 alb = rock;
  alb = mix(alb, screeCol, scree * 0.80);
  alb = mix(alb, forestCol, forest * 0.94);
  alb = mix(alb, meadowCol, meadowMask);
  alb = mix(alb, gravel, shore);
  alb = mix(alb, vec3(0.82, 0.86, 0.92), snow);
  alb = mix(alb, vec3(0.04, 0.20, 0.23), smoothstep(0.0, -3.5, y) * 0.75);

  vec3 n = bumpN(ng, p, hb * (1.0 - snow * 0.65) * (1.0 - meadowMask * 0.82));
  float cloudSh = sampleCloudShadow(p.xz);
  float ndl = max(dot(n, uSunDir), 0.0);
  float ao = mix(1.0, vAO, 0.86);

  vec3 skyAmb = mix(uAmbientColor * 0.38, uAmbientColor * 1.02, 0.5 + 0.5 * n.y);
  vec3 groundBounce = vec3(0.09, 0.10, 0.055) * max(-n.y * 0.5 + 0.5, 0.0) * (0.5 + 0.5 * cloudSh);
  vec3 col = alb * (uSunColor * (ndl * cloudSh * 0.45) + skyAmb * ao * 0.74 + groundBounce * 0.28);

  // Far meadow sunlit wind sheen & grazing rim light matching grass tips.
  vec3 V = normalize(uCamPos - p);
  float fresnelRim = pow(1.0 - max(dot(n, V), 0.0), 3.0);
  float sunBack = clamp(dot(-V, uSunDir) * 0.5 + 0.5, 0.0, 1.0);
  col += uSunColor * meadowCol * farSheenMask * (0.15 * gust * windAmt + 0.22 * fresnelRim * sunBack) * cloudSh;

  // High-altitude snow bounce & crisp sunlit gleam.
  col += uSunColor * vec3(0.11, 0.12, 0.14) * snow * ndl * cloudSh;
  col += uSunColor * forestCol * forest * fresnelRim * clamp(dot(n, uSunDir) + 0.35, 0.0, 1.0) * 0.38 * cloudSh;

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

  // 3-tier distance shaping:
  // Near (0-18m): crisp lush curved blades.
  // Mid (15-55m): smoothly widened blades preventing sub-pixel shimmer + gentle sink at 42-55m.
  float widthBoost = mix(1.0, 2.9, smoothstep(14.0, 52.0, dist));
  float farSink = 1.0 - smoothstep(42.0, 55.0, dist);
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
  float r1 = 0.068 + 0.036 * sin(az * 3.2 + 0.4) + 0.025 * cos(az * 7.6 - 1.1)
           + 0.014 * abs(sin(az * 14.5 + 2.2)) + 0.007 * sin(az * 29.0);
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

  vec3 shoreTint = vec3(0.18, 0.17, 0.15) * (uSunColor * max(uSunDir.y, 0.1) * cloudSh * 0.34 + uAmbientColor * 0.62);
  col = mix(col, shoreTint, 1.0 - smoothstep(0.05, 0.95, depth));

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
    const nearShare = isAccent ? 0.60 : 0.56;
    const nearN = Math.floor(count * nearShare);

    let placed = 0;
    let attempts = 0;
    while (placed < count && attempts < count * 5) {
      attempts++;
      const isNear = placed < nearN;
      const uR = rng();
      const r = isNear
        ? 0.9 + Math.pow(uR, 0.65) * 17.1
        : 15.0 + Math.pow(uR, 0.85) * 40.0;
      const uA = rng() * 2 - 1;
      const az = (0.72 * uA + 0.28 * uA * uA * uA) * 102 * DEG;
      const x = r * Math.sin(az);
      const z = -r * Math.cos(az);
      const y = hf.H(x, z);
      if (y < 2.2) continue;
      const n = hf.normalAt(x, z, 0.5);
      if (n[1] < 0.72) continue;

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
  const lakeProg = compileProgram(gl, LAKE_VS, LAKE_FS, 'meadow-lake');
  const birdProg = compileProgram(gl, BIRDS_VS, BIRDS_FS, 'meadow-birds');

  const terrain = buildTerrainMesh(gl, hf);
  const lake = buildLakeMesh(gl);
  const birds = buildBirdFlock(gl, 28);
  const mainTpl = buildBladeTemplate(gl, 3);
  const accentTpl = buildBladeTemplate(gl, 1);

  let currentQuality = null;
  let grass = null;
  let disposed = false;

  function disposeGrass() {
    if (!grass) return;
    gl.deleteVertexArray(grass.main.vao);
    for (const b of grass.main.buffers) gl.deleteBuffer(b);
    gl.deleteVertexArray(grass.accent.vao);
    for (const b of grass.accent.buffers) gl.deleteBuffer(b);
    grass = null;
  }

  function setQuality(quality) {
    const q = GRASS_COUNTS[quality] ? quality : 'balanced';
    if (q === currentQuality && grass) return;
    disposeGrass();
    currentQuality = q;
    grass = buildGrassInstances(gl, hf, GRASS_COUNTS[q], mainTpl, accentTpl);
  }

  setQuality(options.quality || 'balanced');

  function getDefaultCamera() {
    return {
      eye: [0, eyeGroundY + 1.72, 0],
      yaw: 0,
      pitch: 0.045, // balanced alpine vista: ~32% foreground meadow, ~12% calm lake, ~16% jagged range, ~40%+ soaring sky/clouds
      fovYDeg: 52,
    };
  }

  function render(camera, skyBase, layers) {
    if (disposed || gl.isContextLost()) return { drawCalls: 0, grassInstances: 0 };
    const env = skyBase.getEnvironmentState();
    let drawCalls = 0;
    let grassDrawn = 0;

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
    return { drawCalls, grassInstances: grassDrawn };
  }

  function dispose() {
    if (disposed) return;
    disposed = true;
    if (!gl.isContextLost()) {
      disposeGrass();
      for (const b of [mainTpl.vboVert, mainTpl.vboSub, mainTpl.ibo, accentTpl.vboVert, accentTpl.vboSub, accentTpl.ibo]) {
        gl.deleteBuffer(b);
      }
      gl.deleteVertexArray(terrain.vao);
      for (const b of terrain.buffers) gl.deleteBuffer(b);
      gl.deleteVertexArray(lake.vao);
      for (const b of lake.buffers) gl.deleteBuffer(b);
      gl.deleteVertexArray(birds.vao);
      for (const b of birds.buffers) gl.deleteBuffer(b);
      for (const p of [terrainProg, grassProg, lakeProg, birdProg]) gl.deleteProgram(p.program);
    }
  }

  return {
    id: 'meadow',
    label: '고산 초원',
    setQuality,
    getDefaultCamera,
    getGrassCount: () => (grass ? grass.totalInstances : 0),
    render,
    dispose,
  };
}
