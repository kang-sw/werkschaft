import { MAX_HEROES, MAX_LOBES } from './sky-shaders-contract.ts';

export const NOISE_FRAGMENT = `#version 300 es
precision highp float;
precision highp int;
uniform float uSlice;
uniform float uSize;
out vec4 outColor;

uvec3 pcg3d(uvec3 v) {
  v = v * 1664525u + 1013904223u;
  v.x += v.y * v.z; v.y += v.z * v.x; v.z += v.x * v.y;
  v ^= v >> 16u;
  v.x += v.y * v.z; v.y += v.z * v.x; v.z += v.x * v.y;
  return v;
}
vec3 rand3(vec3 cell, float period, uint seed) {
  vec3 w = mod(cell, period);
  uvec3 h = pcg3d(uvec3(ivec3(w + 0.5)) + uvec3(seed * 101u, seed * 7919u + 3u, seed * 3571u + 5u));
  return vec3(h & uvec3(0xffffffu)) / 16777216.0;
}
float worley(vec3 p, float period, uint seed) {
  vec3 x = p * period;
  vec3 i = floor(x);
  vec3 f = x - i;
  float best = 8.0;
  for (int dz = -1; dz <= 1; ++dz)
  for (int dy = -1; dy <= 1; ++dy)
  for (int dx = -1; dx <= 1; ++dx) {
    vec3 o = vec3(float(dx), float(dy), float(dz));
    vec3 v = o + 0.08 + rand3(i + o, period, seed) * 0.84 - f;
    best = min(best, dot(v, v));
  }
  return sqrt(best);
}
float corner(vec3 i, vec3 f, vec3 o, float period, uint seed) {
  vec3 g = rand3(i + o, period, seed) * 2.0 - 1.0;
  return dot(normalize(g + vec3(1e-4)), f - o);
}
float gnoise(vec3 p, float period, uint seed) {
  vec3 x = p * period;
  vec3 i = floor(x);
  vec3 f = x - i;
  vec3 u = f * f * f * (f * (f * 6.0 - 15.0) + 10.0);
  float a = corner(i, f, vec3(0, 0, 0), period, seed);
  float b = corner(i, f, vec3(1, 0, 0), period, seed);
  float c = corner(i, f, vec3(0, 1, 0), period, seed);
  float d = corner(i, f, vec3(1, 1, 0), period, seed);
  float e = corner(i, f, vec3(0, 0, 1), period, seed);
  float g = corner(i, f, vec3(1, 0, 1), period, seed);
  float h = corner(i, f, vec3(0, 1, 1), period, seed);
  float k = corner(i, f, vec3(1, 1, 1), period, seed);
  return mix(mix(mix(a, b, u.x), mix(c, d, u.x), u.y),
             mix(mix(e, g, u.x), mix(h, k, u.x), u.y), u.z);
}
void main() {
  vec3 p = vec3(gl_FragCoord.xy / uSize, uSlice);
  float r = worley(p, 4.0, 1u);
  float g = worley(p, 8.0, 2u);
  float b = gnoise(p, 2.0, 5u) * 0.55 + gnoise(p, 4.0, 6u) * 0.30 + gnoise(p, 8.0, 7u) * 0.15;
  float a = worley(p, 4.0, 3u);
  outColor = vec4(clamp(r, 0.0, 1.0), clamp(g, 0.0, 1.0),
                  clamp(0.5 + b * 0.95, 0.0, 1.0), clamp(a, 0.0, 1.0));
}`;

// Shared bake field (ground-agnostic: uses uRefAltitude instead of hardcoded ocean CAM_Y=18).
const buildField = (sculpt = false): string => `
precision highp float;
precision highp int;
precision highp sampler3D;
uniform sampler3D uNoise;
uniform vec2 uRes;
uniform float uScroll;
uniform float uRefAltitude;
uniform vec4 uLocal;     // condensation base (m), max puff radius (m), height/radius, coverage
uniform vec4 uOptics;    // hero erosion (m), puff erosion (m), view extinction (/m), light extinction (/m)
uniform ivec3 uQuality;  // primary steps, light steps, fine detail
uniform float uPeriod;   // layer azimuth period (rad)
uniform vec2 uElRange;   // layer elevation band (rad)
uniform float uHazePerM;
uniform float uAlphaScale;
uniform float uTexelRad;
uniform vec4 uSeedOffset;  // xyz: seeded 3D noise UV shift (0..1), w: angular phase
${sculpt ? "uniform float uSculpt;" : ""}
uniform vec4 uMacroParams; // x: coverage (0..1), y: deckBoost (0..1), z: coalesce (0..1), w: cirrusBoost
out vec4 outColor;

const float INV_2R = 7.848e-8;
const float DOME_MID = 0.55;
const vec4 LOCAL_W = vec4(0.50, 0.85, 0.42, 0.20);
const float LOCAL_PUSH = 0.40 * 1.97;
float gLocalScale = 1.0;

float dome(float f) {
  return sqrt(max(1.0 - 1.9 * f * f, 0.0) + 0.0025) - 0.05;
}
float smin(float a, float b, float k) {
  float h = clamp(0.5 + 0.5 * (b - a) / k, 0.0, 1.0);
  return mix(b, a, h) - k * h * (1.0 - h);
}
float billow(vec3 np, vec4 w, float fp, bool fine, float sc, out float wisp) {
  vec3 c = vec3(np.x, np.y - uScroll, np.z);
  vec4 n0 = textureLod(uNoise, c * (0.00025 * sc) + uSeedOffset.xyz, max(0.0, log2(fp * 0.016 * sc)));
  float e = w.x * (dome(n0.r) - DOME_MID) + w.y * (dome(n0.g) - DOME_MID);
  wisp = n0.b - 0.5;
  if (fine) {
    vec4 n1 = textureLod(uNoise, c * (0.001 * sc) + vec3(0.31, 0.17, 0.53) + uSeedOffset.yzx * 1.37,
                         max(0.0, log2(fp * 0.064 * sc)));
    e += w.z * (dome(n1.r) - DOME_MID) + w.w * (dome(n1.g) - DOME_MID);
    wisp = (n1.b - 0.5) * 0.7 + wisp * 0.3;
  }
  return e;
}
float localSDF(vec3 pf, float fp, bool fine, float edge, out float hfrac) {
  vec3 c = pf * 0.00025;
  // Seeded domain-warped macro cloud-mass field ahead of cell detail so high coverage coalesces into cloud continents!
  float coalesce = ${sculpt ? "mix(uMacroParams.z, min(uMacroParams.z, 0.35), uSculpt)" : "uMacroParams.z"};
  vec2 warp = vec2(
    textureLod(uNoise, vec3(c.x * 0.28 + uSeedOffset.x, 0.23 + uSeedOffset.y * 0.4, c.z * 0.28 + uSeedOffset.z), 2.0).b,
    textureLod(uNoise, vec3(c.x * 0.28 + uSeedOffset.z + 0.41, 0.71, c.z * 0.28 + uSeedOffset.x + 0.19), 2.0).b
  ) - 0.5;
  float macroM = textureLod(uNoise, vec3(c.x * 0.34 + warp.x * 0.55 + uSeedOffset.x, 0.53, c.z * 0.34 + warp.y * 0.55 + uSeedOffset.z), 2.0).b;
  float wm = textureLod(uNoise, vec3(c.x + uSeedOffset.x, 0.61 + uSeedOffset.y * 0.25, c.z + uSeedOffset.z), 2.0).b;
  float combinedField = mix(wm, macroM * 0.72 + wm * 0.28, 0.42 + 0.46 * coalesce);

  float rawF = textureLod(uNoise, vec3(c.x + uSeedOffset.x * 1.3, 0.37 + uSeedOffset.y * 0.3, c.z + uSeedOffset.z * 1.3), 0.0).a * 1000.0;
  // At high coverage, collapse inter-cell Worley gaps inside macro cloud continents so puffs merge into sweeping walls!
  float F = mix(rawF, rawF * 0.26, coalesce * smoothstep(0.24, 0.70, macroM));
  float covDrive = uLocal.w * (1.25 + 0.55 * coalesce) - mix(0.18, 0.02, coalesce);
  float R = uLocal.y * mix(1.0, 1.95, coalesce) * gLocalScale * clamp((combinedField - 0.5) * mix(2.4, 1.8, coalesce) + covDrive, 0.0, 1.25);
  // Keep coalesced clouds broad and horizontally billowing rather than tall vertical curtains.
  float h = (pf.y - uLocal.x) / (uLocal.z * mix(0.84, 0.64, coalesce));
  float m = length(vec2(F, max(h, 0.0))) - R;
  hfrac = clamp(h / max(R, 1.0), 0.0, 1.0);
  float presence = clamp(R / 360.0, 0.0, 1.0);
  float amp = uOptics.y * presence;
  float base = uLocal.x - pf.y;
  if (m - amp * LOCAL_PUSH > edge) return max(m - amp * LOCAL_PUSH, base);
  float wisp;
  float e = billow(pf, LOCAL_W, fp, fine, mix(1.0, 0.78, coalesce * 0.5), wisp);
  float d = m - amp * e * mix(0.55, 1.0, smoothstep(0.0, 0.3, hfrac)) + wisp * edge * 0.6 * presence;
  return max(d, base);
}
float altitudeAt(float t, float dy) {
  return uRefAltitude + t * dy + t * t * (1.0 - dy * dy) * INV_2R;
}
float tAtAltitude(float h, float dy) {
  float k = (1.0 - dy * dy) * INV_2R;
  float c = max(h - uRefAltitude, 1.0);
  return 2.0 * c / (dy + sqrt(dy * dy + 4.0 * k * c));
}
float hazeOD(float t, float dy) {
  float k = max(dy, 0.0) / 2600.0;
  float path = k * t < 1e-3 ? t : (1.0 - exp(-k * t)) / k;
  return uHazePerM * path;
}
vec3 rotAz(vec3 v, float a) {
  float c = cos(a), s = sin(a);
  return vec3(v.x * c - v.z * s, v.y, v.z * c + v.x * s);
}
float sunTerm(float od, float mu, float ndl) {
  float beer = max(exp(-od), 0.28 * exp(-od * 0.25));
  float powder = 1.0 - exp(-od * 2.0);
  float powderMix = mix(1.0, 0.5 + 0.5 * powder, 0.55 * (0.5 - 0.5 * mu));
  float form = mix(1.0, smoothstep(-0.35, 0.85, ndl), 0.68);
  return beer * powderMix * form;
}
float topFade() {
  return 1.0 - smoothstep(0.93, 0.995, gl_FragCoord.y / uRes.y);
}
`;

const FIELD = buildField();

export const HERO_FRAGMENT = `#version 300 es
${FIELD}
#define MAX_HEROES ${MAX_HEROES}
#define MAX_LOBES ${MAX_LOBES}
#define MAX_LOBES_PER_HERO 20
#define MAX_STEPS 96
uniform int uHeroCount;
uniform vec4 uHeroA[MAX_HEROES];
uniform vec4 uHeroB[MAX_HEROES];
uniform vec4 uHeroC[MAX_HEROES];
uniform vec3 uHeroSun[MAX_HEROES];
uniform vec4 uLobes[MAX_LOBES];
uniform vec4 uVeil;
uniform float uVeilY;
uniform float uBank;

const vec4 HERO_W = vec4(0.62, 0.30, 0.16, 0.08);
const float HERO_PUSH = 0.40 * 1.16;

float heroRho(vec2 c, float az) {
  float azi = atan(c.x, 1e-4 - c.y);
  return uPeriod * floor((az - azi) / uPeriod + 0.5);
}
float heroMacro(int i, vec3 q) {
  vec4 hb = uHeroB[i];
  int first = int(hb.x + 0.5);
  int count = int(hb.y + 0.5);
  float d = 1e7;
  float sminK = mix(0.22, 0.44, uMacroParams.z);
  for (int k = 0; k < MAX_LOBES_PER_HERO; ++k) {
    if (k >= count) break;
    vec4 L = uLobes[first + k];
    d = smin(d, length(q - L.xyz) - L.w, sminK * L.w);
  }
  vec4 hc = uHeroC[i];
  if (hc.w > 0.5) {
    float e = length(vec2(length(q.xz) / hc.y, (q.y - hc.x) / hc.z));
    d = smin(d, (e - 1.0) * hc.z, 0.9 * hc.z);
  }
  return d;
}
float heroSDF(int i, vec3 q, float fp, bool fine, float edge, out float hfrac) {
  vec4 ha = uHeroA[i];
  float amp = uHeroB[i].z;
  vec4 hc = uHeroC[i];
  if (hc.w > 0.5) amp *= 1.0 - 0.54 * smoothstep(hc.x - 2.2 * hc.z, hc.x - 0.2 * hc.z, q.y);
  float m = heroMacro(i, q);
  hfrac = clamp((q.y - uLocal.x) / max(ha.z - uLocal.x, 1.0), 0.0, 1.0);
  float base = uLocal.x - q.y;
  if (m - amp * HERO_PUSH > edge) return max(m - amp * HERO_PUSH, base);
  float wisp;
  float e = billow(q + vec3(ha.x, 0.0, ha.y), HERO_W, fp, fine, 0.5, wisp);
  float d = m - amp * e * mix(0.5, 1.0, smoothstep(0.0, 0.2, hfrac)) + wisp * edge * 0.6;
  return max(d, base);
}
vec3 heroNormal(int i, vec3 q, float fp, float edge) {
  float e = max(40.0, fp * 1.5);
  vec2 k = vec2(1.0, -1.0);
  float hf;
  vec3 n = k.xyy * heroSDF(i, q + k.xyy * e, fp, false, edge, hf)
         + k.yyx * heroSDF(i, q + k.yyx * e, fp, false, edge, hf)
         + k.yxy * heroSDF(i, q + k.yxy * e, fp, false, edge, hf)
         + k.xxx * heroSDF(i, q + k.xxx * e, fp, false, edge, hf);
  return normalize(n + vec3(0.0, 1e-5, 0.0));
}
float heroLight(int i, vec3 q, vec3 sH, float fp) {
  float od = 0.0, dist = 0.0, st = 48.0, hf;
  for (int j = 0; j < 8; ++j) {
    if (j >= uQuality.y) break;
    float le = max(60.0, st * 0.6);
    float d = heroSDF(i, q + sH * (dist + st * 0.5), max(fp, st * 0.5), false, le, hf);
    od += clamp(-d / le, 0.0, 1.0) * st;
    dist += st;
    st *= 1.72;
  }
  return od * uOptics.w;
}
vec4 horizonBank(float az, float el) {
  if (uBank <= 0.0 || el > 0.05) return vec4(0.0);
  float ang = az * (6.2831853 / uPeriod) + uSeedOffset.w;
  float rr = 0.85 * uPeriod / 6.2831853;
  vec3 ring = vec3(cos(ang), sin(ang), 0.0);
  vec4 nA = textureLod(uNoise, ring * rr + vec3(0.5, 0.5, 0.29) + uSeedOffset.xyz * 0.6, 0.0);
  vec4 nB = textureLod(uNoise, ring * (rr * 3.4) + vec3(0.1, 0.4, 0.83) + uSeedOffset.zxy * 0.6, 0.0);
  float presence = smoothstep(0.36, 0.62, nA.b);
  float top = 0.0022 + presence * (0.010 * dome(nA.r) + 0.006 * dome(nA.g)
            + 0.0035 * dome(nB.r) + 0.0018 * dome(nB.g));
  float e = max(el, 0.0);
  float inside = top - e;
  float aa = 0.0026;
  float a = smoothstep(-aa * 0.6, aa * 0.9, inside) * uBank * 0.78;
  float h = clamp(e / max(top, 1e-4), 0.0, 1.0);
  float rim = 1.0 - smoothstep(0.0, aa * 2.5, inside);
  return vec4(0.08 + 0.16 * h, 0.24 + 0.5 * smoothstep(0.1, 1.0, h), 0.2 + 0.6 * rim, 1.0) * a;
}
vec4 veilSheet(vec3 dir, float az, float ce) {
  if (uVeil.w <= 0.0 || dir.y < 0.025) return vec4(0.0);
  float rho = heroRho(uVeil.xy, az);
  vec2 dH = vec2(sin(az - rho) * ce, -cos(az - rho) * ce);
  float tv = (uVeilY - uRefAltitude) / dir.y;
  vec2 p = dH * tv;
  float dv = length(p - uVeil.xy) / uVeil.z;
  if (dv >= 1.0) return vec4(0.0);
  float lod = clamp(log2(tv * uTexelRad / 90.0), 0.0, 5.0);
  float n1 = textureLod(uNoise, vec3(p.x / 42000.0, 0.23, p.y / 7000.0), lod).b;
  float n2 = textureLod(uNoise, vec3(p.x / 10500.0, 0.57, p.y / 1750.0), lod + 0.5).b;
  float strands = n1 * 0.62 + n2 * 0.38;
  float a = (1.0 - smoothstep(0.35, 1.0, dv)) * (0.35 + 0.65 * smoothstep(0.38, 0.72, strands)) * uVeil.w;
  a = clamp(a * smoothstep(0.025, 0.16, dir.y), 0.0, 0.8);
  return vec4(0.30, 0.88, 0.40, 1.0) * a;
}

void main() {
  vec2 uv = gl_FragCoord.xy / uRes;
  float az = (uv.x - 0.5) * uPeriod;
  float elRaw = mix(uElRange.x, uElRange.y, uv.y);
  float el = max(elRaw, 0.0005);
  float ce = cos(el);
  vec3 dir = vec3(sin(az) * ce, sin(el), -cos(az) * ce);

  vec2 hDir[MAX_HEROES];
  for (int i = 0; i < MAX_HEROES; ++i) {
    hDir[i] = vec2(0.0, -1.0);
    if (i >= uHeroCount) continue;
    float azH = az - heroRho(uHeroA[i].xy, az);
    hDir[i] = vec2(sin(azH) * ce, -cos(azH) * ce);
  }
  vec4 vl = veilSheet(dir, az, ce);
  vec4 bk = horizonBank(az, elRaw);
  vec4 bg = vl + (1.0 - vl.a) * bk;

  float tIn[MAX_HEROES];
  float tOut[MAX_HEROES];
  float tStart = 1e9, tStop = 0.0;
  for (int i = 0; i < MAX_HEROES; ++i) {
    tIn[i] = 1e9;
    tOut[i] = -1.0;
    if (i >= uHeroCount) continue;
    vec4 ha = uHeroA[i];
    vec2 d2 = hDir[i];
    float a = dot(d2, d2);
    float b = dot(d2, ha.xy);
    float disc = b * b - a * (dot(ha.xy, ha.xy) - ha.w * ha.w);
    if (disc <= 0.0) continue;
    float s = sqrt(disc);
    float t0 = max((b - s) / a, 0.0);
    float t1 = (b + s) / a;
    if (dir.y > 1e-4) t1 = min(t1, (ha.z - uRefAltitude) / dir.y);
    if (t1 <= t0) continue;
    tIn[i] = t0;
    tOut[i] = t1;
    tStart = min(tStart, t0);
    tStop = max(tStop, t1);
  }

  vec4 acc = vec4(0.0);
  float T = 1.0;
  vec3 N = vec3(0.0, 1.0, 0.0);
  vec3 edgeN = N, coreN = N;
  bool haveEdgeN = false, haveCoreN = false;
  float edgeOpacity = 0.0, coreOpacity = 0.0;
  float rimF = 0.0;
  bool fine = uQuality.z > 0;
  float t = tStart;
  float run = 0.0;
  vec4 lastS = vec4(0.0);
  bool inCloud = false;
  for (int it = 0; it < MAX_STEPS; ++it) {
    if (it >= uQuality.x || t > tStop || T < 0.015) break;
    float fp = max(5.0, t * uTexelRad);
    float edge = max(28.0, fp * 1.3);
    float y = altitudeAt(t, dir.y);
    float bound = 1e9;
    float dens = 0.0;
    int src = -1;
    float hfrac = 0.0;
    vec3 lp = vec3(0.0);
    for (int i = 0; i < MAX_HEROES; ++i) {
      if (i >= uHeroCount) break;
      if (t < tIn[i]) { bound = min(bound, tIn[i] - t); continue; }
      if (t > tOut[i]) continue;
      vec3 q = vec3(hDir[i].x * t - uHeroA[i].x, y, hDir[i].y * t - uHeroA[i].y);
      float hf;
      float d = heroSDF(i, q, fp, fine, edge, hf);
      bound = min(bound, d);
      float de = clamp(-d / edge, 0.0, 1.0) * uHeroB[i].w;
      if (de > dens) { dens = de; src = i; hfrac = hf; lp = q; }
    }
    if (dens > 0.003 && src >= 0) {
      float ds = clamp(edge * 0.7 + run * 0.2, 18.0, 420.0);
      vec3 sH = uHeroSun[src];
      vec3 dH = vec3(hDir[src].x, dir.y, hDir[src].y);
      // Capturing a normal starts at zero weight; opacity then ramps it in.
      float opacity = 1.0 - T;
      if (!haveEdgeN && dens > 0.04) {
        edgeN = heroNormal(src, lp, fp, edge);
        edgeOpacity = opacity;
        haveEdgeN = true;
      }
      if (!haveCoreN && dens > 0.30) {
        coreN = haveEdgeN && edgeOpacity == opacity ? edgeN : heroNormal(src, lp, fp, edge);
        coreOpacity = opacity;
        haveCoreN = true;
      }
      float edgeWeight = haveEdgeN ? smoothstep(0.0, 0.25, opacity - edgeOpacity) : 0.0;
      float coreWeight = haveCoreN ? smoothstep(0.0, 0.35, opacity - coreOpacity) : 0.0;
      N = mix(vec3(0.0, 1.0, 0.0), edgeN, edgeWeight);
      N = mix(N, coreN, coreWeight);
      N /= max(length(N), 1e-5);
      rimF = edgeWeight * pow(1.0 - clamp(dot(N, -dH), 0.0, 1.0), 2.0);
      float od = heroLight(src, lp, sH, fp);
      float sunT = sunTerm(od, dot(dH, sH), dot(N, sH));
      float g = clamp(0.62 * smoothstep(0.0, 0.8, hfrac) + 0.38 * (0.5 + 0.5 * N.y), 0.0, 1.0);
      float rim = clamp(rimF * 0.85 + (1.0 - dens) * 0.45, 0.0, 1.0);
      vec4 S = vec4(sunT, g, rim, 1.0) * exp(-max(hazeOD(t, dir.y), t / 18000.0));
      float a = 1.0 - exp(-dens * uOptics.z * ds);
      acc += T * a * S;
      T *= 1.0 - a;
      run += ds;
      t += ds;
      lastS = S;
      inCloud = true;
    } else {
      run = 0.0;
      inCloud = false;
      t += max(bound * 0.6, max(fp * 0.5, 8.0));
    }
  }
  if (inCloud && T > 0.015 && t <= tStop) {
    acc += T * lastS;
    T = 0.0;
  }
  vec4 o = (acc + T * bg) * (uAlphaScale * topFade());
  outColor = clamp(o, 0.0, 1.0);
}`;

export const PUFF_FRAGMENT = `#version 300 es
${buildField(true)}
#define MAX_STEPS 96
uniform vec4 uField;
uniform vec3 uSunW;
const float uOverheadSpread = 0.95;

vec3 localNormalF(vec3 p, float fp, float edge) {
  float e = max(30.0, fp * 1.5);
  vec2 k = vec2(1.0, -1.0);
  float hf;
  vec3 n = k.xyy * localSDF(p + k.xyy * e, fp, false, edge, hf)
         + k.yyx * localSDF(p + k.yyx * e, fp, false, edge, hf)
         + k.yxy * localSDF(p + k.yxy * e, fp, false, edge, hf)
         + k.xxx * localSDF(p + k.xxx * e, fp, false, edge, hf);
  return n + vec3(0.0, 1e-5, 0.0);
}
float localLightF(vec3 p, vec3 sF, float fp, float fs) {
  float od = 0.0, dist = 0.0, st = 36.0, hf;
  for (int j = 0; j < 8; ++j) {
    if (j >= uQuality.y) break;
    float le = max(45.0, st * 0.6) * fs;
    float d = localSDF(p + sF * (dist + st * 0.5), max(fp, st * 0.5) * fs, false, le, hf);
    od += clamp(-d / le, 0.0, 1.0) * st;
    dist += st;
    st *= 1.62;
  }
  return od * uOptics.w;
}

void main() {
  vec2 uv = gl_FragCoord.xy / uRes;
  float az = (uv.x - 0.5) * uPeriod;
  float el = max(mix(uElRange.x, uElRange.y, uv.y), 0.0005);
  float ce = cos(el);
  vec3 dir = vec3(sin(az) * ce, sin(el), -cos(az) * ce);
  float fs = uField.x;

  // One world-space volume, from the cloud-base entry to 50 km.
  float rStart = 0.0;
  vec3 vL = dir;
  vec3 sLA = uSunW;
  vec3 sFieldA = uSunW * fs;
  float muA = dot(dir, uSunW);
  float elevSpread = smoothstep(0.16, 0.68, dir.y) * (1.0 - 0.45 * smoothstep(0.84, 0.99, dir.y));
  float ovBoost = clamp(uOverheadSpread, 0.0, 1.5) * elevSpread;
  float ovLift = 1.0 + 0.12 * ovBoost * smoothstep(0.25, 0.65, dir.y);
  float slabTop = uLocal.x + (uLocal.y * ovLift * mix(1.0,1.65,mix(uMacroParams.z,min(uMacroParams.z,0.30),uSculpt)) * uLocal.z + uOptics.y * 0.6) / fs;
  float tIn = max(rStart, tAtAltitude(uLocal.x - 20.0, dir.y));
  float tOut = min(50000.0, tAtAltitude(slabTop, dir.y));

  vec4 acc = vec4(0.0);
  float T = 1.0;
  vec3 N = vec3(0.0, 1.0, 0.0);
  vec3 edgeN = N, coreN = N;
  bool haveEdgeN = false, haveCoreN = false;
  float edgeOpacity = 0.0, coreOpacity = 0.0;
  float rimF = 0.0;
  bool fine = uQuality.z > 0;
  float t = tIn;
  for (int it = 0; it < MAX_STEPS; ++it) {
    if (it >= uQuality.x || t > tOut || T < 0.015) break;
    float nextT = t;
    {
      float n = float(uQuality.x);
      float a = float(it) / n, b = float(it + 1) / n;
      float span = max(0.0, tOut - tIn);
      float ta=tIn+span*(exp(3.0*a)-1.0)/(exp(3.0)-1.0);
      nextT=tIn+span*(exp(3.0*b)-1.0)/(exp(3.0)-1.0);
      t=0.5*(ta+nextT);
    }
    float fp = max(5.0, t * uTexelRad);
    float edge = max(28.0, fp * 1.3);
    float y = altitudeAt(t, dir.y);
    float wr = 1.0 - smoothstep(32000.0, 50000.0, t);
    vec2 pXZ = dir.xz * t;
    float big = textureLod(uNoise, vec3(pXZ.x * 0.000032 + 0.37 + uSeedOffset.z, uField.w + uSeedOffset.y * 0.25, pXZ.y * 0.000032 + uSeedOffset.x), 1.0).b;
    float bigMask = mix(smoothstep(0.36, 0.62, big), smoothstep(0.06, 0.36, big), uMacroParams.z);
    bigMask = mix(bigMask, smoothstep(0.15, 0.44, big), clamp(0.75 * ovBoost, 0.0, 0.92));
    // Keep shape continuous; the radial window belongs to optical density below.
    gLocalScale = mix(1.0, bigMask, mix(0.80, 0.38, uMacroParams.z));
    vec3 pf = vec3(pXZ.x * fs + uField.y, uLocal.x + (y - uLocal.x) * fs, pXZ.y * fs + uField.z);
    float edgeF = edge * fs * mix(1.0, 1.28, clamp(0.75 * ovBoost, 0.0, 1.0));
    float hf;
    float d = localSDF(pf, fp * fs, fine, edgeF, hf);
    // Fade extinction directly: coalesced cells can stay dense at tiny radii.
    float dens = clamp(-d / edgeF, 0.0, 1.0) * wr * mix(1.0, 1.28, clamp(0.75 * ovBoost, 0.0, 1.0));
    if (dens > 0.003) {
      float ds = 2.0 * (nextT - t);
      // Capturing a normal starts at zero weight; opacity then ramps it in.
      float opacity = 1.0 - T;
      if (!haveEdgeN && dens > 0.04) {
        edgeN = normalize(localNormalF(pf, fp * fs, edgeF));
        edgeOpacity = opacity;
        haveEdgeN = true;
      }
      if (!haveCoreN && dens > 0.30) {
        coreN = haveEdgeN && edgeOpacity == opacity ? edgeN : normalize(localNormalF(pf, fp * fs, edgeF));
        coreOpacity = opacity;
        haveCoreN = true;
      }
      float edgeWeight = haveEdgeN ? smoothstep(0.0, 0.25, opacity - edgeOpacity) : 0.0;
      float coreWeight = haveCoreN ? smoothstep(0.0, 0.35, opacity - coreOpacity) : 0.0;
      N = mix(vec3(0.0, 1.0, 0.0), edgeN, edgeWeight);
      N = mix(N, coreN, coreWeight);
      N /= max(length(N), 1e-5);
      rimF = edgeWeight * pow(1.0 - clamp(dot(N, -vL), 0.0, 1.0), 2.0);
      float sunT = sunTerm(localLightF(pf, sFieldA, fp, fs), muA, dot(N, sLA));
      float g = clamp(0.62 * smoothstep(0.0, 0.8, hf) + 0.38 * (0.5 + 0.5 * N.y), 0.0, 1.0);
      float rim = clamp(rimF * 0.85 + (1.0 - dens) * 0.45, 0.0, 1.0);
      vec4 S = vec4(sunT, g, rim, 1.0) * exp(-t / 18000.0);
      float a = 1.0 - exp(-dens * uOptics.z * ds);
      acc += T * a * S;
      T *= 1.0 - a;
      t = nextT;

    } else {
      t = nextT;
    }
  }
  outColor = clamp(acc * uAlphaScale, 0.0, 1.0);
}`;

export const CIRRUS_FRAGMENT = `#version 300 es
${FIELD}
uniform vec4 uCirrus;

void main() {
  vec2 uv = gl_FragCoord.xy / uRes;
  float az = (uv.x - 0.5) * uPeriod;
  float el = mix(uElRange.x, uElRange.y, uv.y);
  float sy = sin(el);
  if (sy < 0.02) { outColor = vec4(0.0); return; }
  float t = (9400.0 - uRefAltitude) / sy;
  float r = t * cos(el);
  float X = az / uPeriod;
  float lod = clamp(log2(t * uTexelRad / 120.0), 0.0, 5.0);
  vec2 w=vec2(textureLod(uNoise,vec3(X*0.7,0.19,r/21000.0),2.0).b,
        textureLod(uNoise,vec3(X*0.9,0.73,r/17000.0),2.0).b)-0.5;
  float shear = w.x*2.0;
  X += w.y * 0.38;
  r += w.x * 4200.0;
  float n1 = textureLod(uNoise, vec3(X * 3.0 + shear * 0.35 + uCirrus.y + uSeedOffset.x, 0.23 + uSeedOffset.y * 0.3, r / 7000.0 + uCirrus.z + uSeedOffset.z), lod).b;
  float n2 = textureLod(uNoise, vec3(X * 5.5 + shear * 1.4 + uSeedOffset.z, 0.57 + uSeedOffset.y * 0.2, r / 3800.0 + uSeedOffset.x), lod + 0.5).b;
  float strands = n1*0.80+n2*0.20;
  vec2 mw = vec2(
    textureLod(uNoise, vec3(X * 0.22, 0.11, r / 26000.0), 1.0).b,
    textureLod(uNoise, vec3(X * 0.31 + 4.7, 0.67, r / 23000.0 + 2.3), 1.0).b
  ) - 0.5;
  float cluster = textureLod(uNoise, vec3(X * 0.5 + mw.x * 0.95 + uSeedOffset.x, 0.37, r / 18000.0 + mw.y * 0.95 + uSeedOffset.z), 1.0).b;
  float field = textureLod(uNoise, vec3(X + mw.x * 0.7 + 0.3 + uSeedOffset.x * 0.7, 0.41, r / 60000.0 + mw.y * 0.7 + uSeedOffset.z * 0.7), 2.0).b;
  float sparse = 0.5;
  float a=smoothstep(mix(0.48,0.70,sparse),0.88,strands)
    *smoothstep(mix(0.40,0.64,sparse),0.82,field)
    *smoothstep(0.22,0.76,cluster)*uCirrus.x*0.85;
  a = clamp(a * smoothstep(0.025, 0.16, sy), 0.0, 0.86) * uAlphaScale * topFade();
  outColor = vec4(0.30, 0.88, 0.45, 1.0) * a;
}`;

export const SHADOW_FRAGMENT = `#version 300 es
${FIELD}
uniform vec3 uSunW;
uniform vec4 uShadowK;
uniform float uShadowExtentM;
uniform vec4 uSeedG;
uniform vec4 uSeedB;

float slabDepth(vec2 f, vec4 seed, vec2 sdir, float run, float sy) {
  float fs = seed.z;
  float top = uLocal.x + (uLocal.y * uLocal.z + uOptics.y * 0.5) / fs;
  const int N = 20;
  float dy = (top - uLocal.x) / float(N);
  float od = 0.0;
  for (int i = 0; i < N; ++i) {
    float y = uLocal.x + (float(i) + 0.5) * dy;
    vec2 xz = f + seed.xy + sdir * (run * y * fs);
    float hf;
    float d = localSDF(vec3(xz.x, uLocal.x + (y - uLocal.x) * fs, xz.y), 48.0, false, 70.0, hf);
    od += clamp(-d / 70.0, 0.0, 1.0) * dy / sy;
  }
  return od;
}

void main() {
  vec2 uv = gl_FragCoord.xy / uRes;
  vec3 s = normalize(uSunW);
  float horiz = length(s.xz);
  vec2 sdir = horiz > 1e-4 ? s.xz / horiz : vec2(0.0);
  float sy = max(s.y, 0.47);
  float run = sqrt(max(1.0 - sy * sy, 0.0)) / sy;
  float w = textureLod(uNoise, vec3(uv.x + uSeedOffset.x, 0.19, uv.y + uSeedOffset.z), 1.0).a;
  float fine = textureLod(uNoise, vec3(uv.x * 4.0 + uSeedOffset.z, 0.47, uv.y * 4.0 + uSeedOffset.x), 0.0).b;
  float m = textureLod(uNoise, vec3(uv.x + uSeedOffset.x * 0.6, 0.71, uv.y + uSeedOffset.z * 0.6), 2.0).b;
  float blob = smoothstep(0.50, 0.22, w + (fine - 0.5) * 0.30) * smoothstep(0.40, 0.60, m);
  float tR = 1.0 - 0.80 * blob * uShadowK.x;
  float tG = exp(-slabDepth(uv * uShadowExtentM, uSeedG, sdir, run, sy) * uShadowK.y);
  float tB = exp(-slabDepth(uv * uShadowExtentM, uSeedB, sdir, run, sy) * uShadowK.z);
  outColor = vec4(tR, tG, tB, 1.0);
}`;
