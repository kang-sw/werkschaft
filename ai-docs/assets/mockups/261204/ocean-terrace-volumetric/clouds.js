// Ocean terrace v2 sky: crisp anime summer cumulonimbus ("nyudogumo") and a
// continuous cloud-shadow map, baked a few tiles per frame for the forward window.
//
// Shared contract (ocean.js / app.js):
// - Sky: SKY_WIDTH x SKY_HEIGHT RGBA8. u spans azimuth +-SKY_AZIMUTH_HALF_RAD around
//   forward -Z, v spans elevation SKY_ELEV_MIN_RAD..SKY_ELEV_MAX_RAD. RGB carries
//   Reinhard-packed linear HDR (L / (1 + L)); A carries cloud opacity.
// - Shadow: SHADOW_SIZE^2 RGBA8, REPEAT + LINEAR, periodic over SHADOW_EXTENT_M.
//   R stores sun transmittance remapped from [0.18, 1] to [0, 1].
// - CLOUD_GLSL_SAMPLERS is injected verbatim into a consumer GLSL ES 3.00 shader.
// - No extensions: every render target is plain, filterable RGBA8.

export const SKY_WIDTH = 1024;
export const SKY_HEIGHT = 512;
export const SHADOW_SIZE = 256;
export const SHADOW_EXTENT_M = 4000.0;
export const CLOUD_DRIFT_SCALE = 4000.0;
export const SKY_AZIMUTH_HALF_RAD = 1.2566370614359172;
export const SKY_ELEV_MIN_RAD = -0.04;
export const SKY_ELEV_MAX_RAD = 1.12;

export const CLOUD_GLSL_SAMPLERS = `
// ---- clouds.js: baked sky + cloud shadow sampling ----
precision highp float;
precision highp sampler2D;
uniform sampler2D uSkyTex;
uniform sampler2D uShadowTex;
uniform vec2 uCloudShiftUV;
uniform float uSkyAzimuthShift;
uniform vec3 uSunDir;
uniform vec3 uZenithColor;
uniform vec3 uHorizonColor;

// World: +X right, +Y up, -Z forward out of the terrace window.
vec2 cloudDirToSkyUV(vec3 dir) {
  float az = atan(dir.x, -dir.z) - uSkyAzimuthShift;
  float el = asin(clamp(dir.y, -1.0, 1.0));
  float u = (az / 1.25663706) * 0.5 + 0.5;
  float v = (el - (-0.04)) / (1.12 - (-0.04));
  return vec2(u, v);
}

// Linear HDR sky radiance and cloud opacity. Outside the baked window (and
// across its outer 4% UV margin) it fades into a clean analytic gradient, so
// steep reflections and grazing rays never clamp or streak.
vec4 sampleBakedSkyRGBA(vec3 dir) {
  vec3 d = dir * inversesqrt(max(dot(dir, dir), 1e-12));
  vec3 analytic = mix(uHorizonColor, uZenithColor,
    pow(clamp(max(d.y, 0.0), 0.0, 1.0), 0.52));
  // |d.y| >= 0.9 is beyond the +-64 degree window; it also avoids atan(0, 0).
  if (abs(d.y) >= 0.9) return vec4(analytic, 0.0);
  vec2 uv = cloudDirToSkyUV(d);
  vec2 edge = min(uv, vec2(1.0) - uv);
  float w = smoothstep(0.0, 0.04, edge.x) * smoothstep(0.0, 0.04, edge.y);
  if (w <= 0.0) return vec4(analytic, 0.0);
  vec4 s = textureLod(uSkyTex, clamp(uv, vec2(0.0), vec2(1.0)), 0.0);
  vec3 c = min(s.rgb, vec3(0.992));
  vec3 hdr = c / (1.0 - c);
  return vec4(mix(analytic, hdr, w), s.a * w);
}

vec3 sampleBakedSky(vec3 dir) {
  return sampleBakedSkyRGBA(dir).rgb;
}

// Sun transmittance in [0.18, 1.0] for a sea-level point; the bake already
// projects the cloud layer along the sun direction.
float sampleCloudShadow(vec2 worldXZ) {
  vec2 uv = fract(worldXZ / 4000.0 + uCloudShiftUV);
  return mix(0.18, 1.0, textureLod(uShadowTex, uv, 0.0).r);
}
// ---- end clouds.js ----
`;

// ---------------------------------------------------------------------------
// Internal shaders
// ---------------------------------------------------------------------------

const MAX_HEROES = 8;
const MAX_LOBES = 64;
const NOISE_SIZE = 64;

const VERTEX = `#version 300 es
void main() {
  vec2 p = vec2(float((gl_VertexID << 1) & 2), float(gl_VertexID & 2));
  gl_Position = vec4(p * 2.0 - 1.0, 0.0, 1.0);
}`;

// Periodic 64^3 volume, written slice by slice on the GPU.
// R: Worley F1 at 4 cells/unit, G: Worley F1 at 8 cells/unit,
// B: gradient-noise fbm (2, 4, 8 cells/unit), A: Worley F1 at 4 cells/unit (puff layout).
const NOISE_FRAGMENT = `#version 300 es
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

// Shared by the sky and shadow passes: the periodic fair-weather cumulus layer.
// Every horizontal frequency divides SHADOW_EXTENT_M, so the field and its
// projected shadow repeat seamlessly.
const FIELD = `
precision highp float;
precision highp int;
precision highp sampler3D;
uniform sampler3D uNoise;
uniform vec2 uRes;
uniform vec3 uBakeSun;
uniform vec2 uWind;
uniform float uScroll;
uniform vec4 uLocal;   // condensation base (m), max puff radius (m), height/radius, coverage
uniform vec4 uOptics;  // hero erosion (m), puff erosion (m), view extinction (/m), light extinction (/m)
out vec4 outColor;

const float DOME_MID = 0.55;
const vec4 LOCAL_W = vec4(0.50, 0.85, 0.42, 0.20);
const float LOCAL_PUSH = 0.40 * 1.97;
// Sky pass only: large-scale non-periodic thinning of distant puffs, so the
// 4 km period never lines up into converging rows toward the horizon.
float gLocalScale = 1.0;

// Spherical cap over a Worley F1 cell: rounded "billow-sphere" domes with creases.
float dome(float f) {
  return sqrt(max(1.0 - 1.9 * f * f, 0.0) + 0.0025) - 0.05;
}

float smin(float a, float b, float k) {
  float h = clamp(0.5 + 0.5 * (b - a) / k, 0.0, 1.0);
  return mix(b, a, h) - k * h * (1.0 - h);
}

// Cauliflower displacement: 1000/500 m domes, plus 250/125 m domes when fine
// (sc = 0.5 doubles every dome size for the big hero towers).
float billow(vec3 np, vec4 w, float fp, bool fine, float sc, out float wisp) {
  vec3 c = vec3(np.x, np.y - uScroll, np.z);
  vec4 n0 = textureLod(uNoise, c * (0.00025 * sc), max(0.0, log2(fp * 0.016 * sc)));
  float e = w.x * (dome(n0.r) - DOME_MID) + w.y * (dome(n0.g) - DOME_MID);
  wisp = n0.b - 0.5;
  if (fine) {
    vec4 n1 = textureLod(uNoise, c * (0.001 * sc) + vec3(0.31, 0.17, 0.53),
                         max(0.0, log2(fp * 0.064 * sc)));
    e += w.z * (dome(n1.r) - DOME_MID) + w.w * (dome(n1.g) - DOME_MID);
    wisp = (n1.b - 0.5) * 0.7 + wisp * 0.3;
  }
  return e;
}

// Field-space cumulus puffs: half-ellipsoids around 3D Worley feature points
// sliced at a fixed height, sized by a smooth weather mask and coverage.
float localSDF(vec3 pf, float fp, bool fine, float edge, out float hfrac) {
  vec3 c = pf * 0.00025;
  float F = textureLod(uNoise, vec3(c.x, 0.37, c.z), 0.0).a * 1000.0;
  float wm = textureLod(uNoise, vec3(c.x, 0.61, c.z), 2.0).b;
  float R = uLocal.y * gLocalScale * clamp((wm - 0.5) * 2.4 + uLocal.w * 1.25 - 0.18, 0.0, 1.0);
  float h = (pf.y - uLocal.x) / uLocal.z;
  float m = length(vec2(F, max(h, 0.0))) - R;
  hfrac = clamp(h / max(R, 1.0), 0.0, 1.0);
  float amp = uOptics.y * clamp(R / 360.0, 0.3, 1.0);
  float base = uLocal.x - pf.y;
  if (m - amp * LOCAL_PUSH > edge) return max(m - amp * LOCAL_PUSH, base);
  float wisp;
  float e = billow(pf, LOCAL_W, fp, fine, 1.0, wisp);
  float d = m - amp * e * mix(0.55, 1.0, smoothstep(0.0, 0.3, hfrac)) + wisp * edge * 0.6;
  return max(d, base);
}
`;

const SKY_FRAGMENT = `#version 300 es
${FIELD}
#define MAX_HEROES ${MAX_HEROES}
#define MAX_LOBES ${MAX_LOBES}
#define MAX_LOBES_PER_HERO 20
#define MAX_STEPS 96
uniform float uSigma;
uniform int uHeroCount;
uniform vec4 uHeroA[MAX_HEROES];  // center x, center z (hero frame), top altitude, bound radius
uniform vec4 uHeroB[MAX_HEROES];  // first lobe, lobe count, erosion (m), density
uniform vec4 uHeroC[MAX_HEROES];  // anvil altitude, radius, half thickness, enabled
uniform vec4 uLobes[MAX_LOBES];   // x, altitude, z, radius (hero-local)
uniform ivec3 uQuality;           // primary steps, light steps, fine detail
uniform vec3 uZenith;
uniform vec3 uMid;
uniform vec3 uHorizon;
uniform vec3 uHaze;
uniform vec3 uCloudSun;
uniform vec3 uAmbTop;
uniform vec3 uAmbBottom;
uniform vec3 uBounce;
uniform vec3 uSunGlow;
uniform vec4 uLook;    // silver lining, sun shafts, cirrus, horizon bank
uniform vec4 uLook2;   // haze extinction (/m), sun disk HDR, bank rim, unused
uniform vec4 uCirrus;  // wind axis xz, along/across offset (m)
uniform vec4 uVeil;    // hero-frame xz, radius (m), strength
uniform float uVeilY;

const float AZ_HALF = 1.2566370614359172;
const float EL_MIN = -0.04;
const float EL_MAX = 1.12;
const float SECTOR = 2.0943951024;
const float CAM_Y = 18.0;
const float INV_2R = 7.848e-8;
const float TEXEL_RAD = 0.002454;
const vec4 HERO_W = vec4(0.62, 0.30, 0.16, 0.08);
const float HERO_PUSH = 0.40 * 1.16;

float hgPhase(float mu, float g) {
  float g2 = g * g;
  return (1.0 - g2) / pow(max(1.0 + g2 - 2.0 * g * mu, 1e-4), 1.5);
}
float altitudeAt(float t, float dy) {
  return CAM_Y + t * dy + t * t * (1.0 - dy * dy) * INV_2R;
}
float tAtAltitude(float h, float dy) {
  float k = (1.0 - dy * dy) * INV_2R;
  float c = h - CAM_Y;
  return 2.0 * c / (dy + sqrt(dy * dy + 4.0 * k * c));
}

// Rotation of the hero-frame copy (one per 120 deg sector) nearest to azF.
float heroRho(vec2 c, float azF) {
  float azi = atan(c.x, 1e-4 - c.y);
  return uSigma + SECTOR * floor((azF - azi) / SECTOR + 0.5);
}

float heroMacro(int i, vec3 q) {
  vec4 hb = uHeroB[i];
  int first = int(hb.x + 0.5);
  int count = int(hb.y + 0.5);
  float d = 1e7;
  for (int k = 0; k < MAX_LOBES_PER_HERO; ++k) {
    if (k >= count) break;
    vec4 L = uLobes[first + k];
    d = smin(d, length(q - L.xyz) - L.w, 0.22 * L.w);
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
  // Anvils are smooth, fibrous sheets: fade the cauliflower erosion out up there.
  vec4 hc = uHeroC[i];
  if (hc.w > 0.5) amp *= 1.0 - 0.88 * smoothstep(hc.x - 2.4 * hc.z, hc.x - 0.3 * hc.z, q.y);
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

vec3 localNormal(vec3 p, float fp, float edge) {
  float e = max(30.0, fp * 1.5);
  vec2 k = vec2(1.0, -1.0);
  float hf;
  vec3 n = k.xyy * localSDF(p + k.xyy * e, fp, false, edge, hf)
         + k.yyx * localSDF(p + k.yyx * e, fp, false, edge, hf)
         + k.yxy * localSDF(p + k.yxy * e, fp, false, edge, hf)
         + k.xxx * localSDF(p + k.xxx * e, fp, false, edge, hf);
  return normalize(n + vec3(0.0, 1e-5, 0.0));
}

// Sunward optical depth with geometrically growing steps (cone-like LOD).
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

float localLight(vec3 p, vec3 s, float fp) {
  float od = 0.0, dist = 0.0, st = 36.0, hf;
  for (int j = 0; j < 8; ++j) {
    if (j >= uQuality.y) break;
    float le = max(45.0, st * 0.6);
    float d = localSDF(p + s * (dist + st * 0.5), max(fp, st * 0.5), false, le, hf);
    od += clamp(-d / le, 0.0, 1.0) * st;
    dist += st;
    st *= 1.62;
  }
  return od * uOptics.w;
}

float hazeOD(float t, float dy) {
  float k = max(dy, 0.0) / 2600.0;
  float path = k * t < 1e-3 ? t : (1.0 - exp(-k * t)) / k;
  return uLook2.x * path;
}

vec3 clearSky(vec3 dir, vec3 sun, float mu) {
  float y = max(dir.y, 0.0);
  vec3 col = mix(uHorizon, uZenith, pow(y, 0.52));
  float el = asin(y);
  float band = exp(-pow((el - 0.40) / 0.25, 2.0));
  col = mix(col, uMid, band * 0.5);
  col += uHaze * (0.20 * exp(-y * 34.0));
  col += uSunGlow * (0.009 * hgPhase(mu, 0.80) + 0.5 * exp((mu - 1.0) * 1600.0));
  float ang = length(dir - sun);
  col += uSunGlow * (uLook2.y * (1.0 - smoothstep(0.0038, 0.0072, ang)));
  return col;
}

float shafts(vec3 dir, vec3 sun, float mu) {
  vec3 a = normalize(cross(sun, vec3(0.0, 1.0, 0.0)) + vec3(1e-5, 0.0, 0.0));
  vec3 b = cross(a, sun);
  float ang = atan(dot(dir, b), dot(dir, a));
  vec3 ring = vec3(cos(ang), sin(ang), 0.0);
  float r1 = textureLod(uNoise, ring * 0.55 + vec3(0.5, 0.5, 0.13), 0.0).b;
  float r2 = textureLod(uNoise, ring * 1.6 + vec3(0.2, 0.7, 0.71), 0.0).b;
  float streak = smoothstep(0.44, 0.74, r1 * 0.65 + r2 * 0.35);
  float away = max(1.0 - mu, 0.0);
  return streak * exp(-away * 7.0) * (1.0 - exp(-away * 260.0)) * step(0.0, mu);
}

vec4 cirrus(vec3 dir, vec3 dirH, float mu) {
  if (dir.y < 0.025) return vec4(0.0);
  float t = (9400.0 - CAM_Y) / dir.y;
  vec2 p = dir.xz * t;
  vec2 ax = uCirrus.xy;
  vec2 q = vec2(dot(p, ax), dot(p, vec2(-ax.y, ax.x))) + uCirrus.zw;
  float lod = clamp(log2(t * TEXEL_RAD / 90.0), 0.0, 5.0);
  float n1 = textureLod(uNoise, vec3(q.x / 42000.0, 0.23, q.y / 7000.0), lod).b;
  float n2 = textureLod(uNoise, vec3(q.x / 10500.0, 0.57, q.y / 1750.0), lod + 0.5).b;
  float strands = n1 * 0.62 + n2 * 0.38;
  // Cirrus gathers in a few broad fields instead of streaking the whole dome.
  float field = textureLod(uNoise, vec3(q.x / 90000.0, 0.41, q.y / 60000.0), 2.0).b;
  float a = smoothstep(0.55, 0.82, strands) * smoothstep(0.44, 0.62, field) * uLook.z;
  if (uVeil.w > 0.0) {
    float tv = (uVeilY - CAM_Y) / dir.y;
    float dv = length(dirH.xz * tv - uVeil.xy) / uVeil.z;
    float veil = (1.0 - smoothstep(0.35, 1.0, dv))
               * (0.35 + 0.65 * smoothstep(0.38, 0.72, strands)) * uVeil.w;
    a = max(a, veil);
  }
  a *= smoothstep(0.025, 0.16, dir.y);
  vec3 lit = uCloudSun * (0.30 + 0.06 * hgPhase(mu, 0.6)) + uAmbTop * 0.55;
  return vec4(lit, clamp(a, 0.0, 0.8));
}

// Painted distant cumulus bank hugging the horizon (2D silhouette in az/el).
vec4 horizonBank(vec3 dir, float azF, vec3 sun) {
  if (uLook.w <= 0.0) return vec4(0.0);
  vec3 ring = vec3(cos(azF), sin(azF), 0.0);
  vec4 nA = textureLod(uNoise, ring * 0.85 + vec3(0.5, 0.5, 0.29), 0.0);
  vec4 nB = textureLod(uNoise, ring * 2.9 + vec3(0.1, 0.4, 0.83), 0.0);
  float presence = smoothstep(0.36, 0.62, nA.b);
  float top = 0.0022 + presence * (0.010 * dome(nA.r) + 0.006 * dome(nA.g)
            + 0.0035 * dome(nB.r) + 0.0018 * dome(nB.g));
  float el = asin(clamp(dir.y, 0.0, 1.0));
  float inside = top - el;
  float aa = 0.0026;
  float a = smoothstep(-aa * 0.6, aa * 0.9, inside) * uLook.w;
  float h = clamp(el / max(top, 1e-4), 0.0, 1.0);
  vec2 hs = normalize(sun.xz + vec2(1e-5, 0.0));
  vec2 hd = normalize(dir.xz + vec2(1e-5, 0.0));
  float sunSide = 0.5 + 0.5 * dot(hd, hs);
  vec3 low = uAmbBottom * 0.7 + uHaze * 0.55;
  vec3 high = uHaze * 0.70 + uCloudSun * (0.10 + 0.24 * sunSide);
  vec3 body = mix(low, high, smoothstep(0.1, 1.0, h));
  body += uCloudSun * (uLook2.z * 0.30 * sunSide * (1.0 - smoothstep(0.0, aa * 2.5, inside)));
  return vec4(mix(uHaze, body, 0.74), a);
}

void main() {
  vec2 uv = gl_FragCoord.xy / uRes;
  float az = (uv.x - 0.5) * (2.0 * AZ_HALF);
  float el = max(EL_MIN + uv.y * (EL_MAX - EL_MIN), 0.0005);
  float ce = cos(el);
  vec3 dir = vec3(sin(az) * ce, sin(el), -cos(az) * ce);
  vec3 sun = normalize(uBakeSun);
  float mu = dot(dir, sun);

  // Hero formations live in a slowly rotating frame that repeats every 120 deg.
  // Each hero picks its copy nearest this ray, so no formation is ever cut by
  // a sector boundary while it glides.
  float azF = az - uSigma;
  vec2 hDir[MAX_HEROES];
  vec3 hSun[MAX_HEROES];
  for (int i = 0; i < MAX_HEROES; ++i) {
    if (i >= uHeroCount) break;
    float rho = heroRho(uHeroA[i].xy, azF);
    float azH = az - rho;
    float cr = cos(rho), sr = sin(rho);
    hDir[i] = vec2(sin(azH) * ce, -cos(azH) * ce);
    hSun[i] = vec3(sun.x * cr + sun.z * sr, sun.y, sun.z * cr - sun.x * sr);
  }
  float rhoV = heroRho(uVeil.xy, azF);
  vec3 dirH = vec3(sin(az - rhoV) * ce, dir.y, -cos(az - rhoV) * ce);

  vec3 bg = clearSky(dir, sun, mu);
  if (uLook.y > 0.0) bg += uSunGlow * (shafts(dir, sun, mu) * uLook.y);
  vec4 ci = cirrus(dir, dirH, mu);
  bg = mix(bg, ci.rgb, ci.a);
  float bgA = ci.a;
  vec4 bk = horizonBank(dir, azF, sun);
  bg = mix(bg, bk.rgb, bk.a);
  bgA = 1.0 - (1.0 - bgA) * (1.0 - bk.a);
  vec3 hazeCol = uHaze + uSunGlow * (0.03 * hgPhase(mu, 0.7));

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
    if (dir.y > 1e-4) t1 = min(t1, (ha.z - CAM_Y) / dir.y);
    if (t1 <= t0) continue;
    tIn[i] = t0;
    tOut[i] = t1;
    tStart = min(tStart, t0);
    tStop = max(tStop, t1);
  }
  float tsIn = 1e9, tsOut = -1.0;
  if (uLocal.w > 0.001) {
    float slabTop = uLocal.x + uLocal.y * uLocal.z + uOptics.y * 0.6;
    tsIn = tAtAltitude(uLocal.x - 20.0, dir.y);
    tsOut = min(tAtAltitude(slabTop, dir.y), 30000.0);
    if (tsOut <= tsIn) { tsIn = 1e9; tsOut = -1.0; }
    tStart = min(tStart, tsIn);
    tStop = max(tStop, tsOut);
  }

  vec3 rad = vec3(0.0);
  float T = 1.0;
  vec3 N = vec3(0.0, 1.0, 0.0);
  bool haveN = false;
  bool fine = uQuality.z > 0;
  float t = tStart;
  float run = 0.0;
  vec3 lastS = vec3(0.0);
  bool inCloud = false;
  for (int it = 0; it < MAX_STEPS; ++it) {
    if (it >= uQuality.x || t > tStop || T < 0.015) break;
    float fp = max(5.0, t * TEXEL_RAD);
    float edge = max(28.0, fp * 1.3);
    float y = altitudeAt(t, dir.y);
    float bound = 1e9;
    float dens = 0.0;
    int src = -2;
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
    if (t < tsIn) {
      bound = min(bound, tsIn - t);
    } else if (t <= tsOut) {
      vec3 pf = vec3(dir.x * t - uWind.x, y, dir.z * t - uWind.y);
      float far = smoothstep(2500.0, 9000.0, t * ce);
      float big = textureLod(uNoise, vec3(pf.x / 26000.0, 0.83, pf.z / 26000.0), 1.0).b;
      gLocalScale = mix(1.0, smoothstep(0.38, 0.60, big), far)
                  * (1.0 - smoothstep(14000.0, 30000.0, t));
      float hf;
      float d = localSDF(pf, fp, fine, edge, hf);
      bound = min(bound, d);
      float de = clamp(-d / edge, 0.0, 1.0);
      if (de > dens) { dens = de; src = -1; hfrac = hf; lp = pf; }
    }
    if (dens > 0.003) {
      float ds = clamp(edge * 0.7 + run * 0.2, 18.0, 420.0);
      vec3 sH = sun;
      for (int i = 0; i < MAX_HEROES; ++i) if (i == src) sH = hSun[i];
      vec3 sDir = sH;
      if (!haveN && dens > 0.18) {
        N = src >= 0 ? heroNormal(src, lp, fp, edge) : localNormal(lp, fp, edge);
        haveN = true;
      }
      float od = src >= 0 ? heroLight(src, lp, sH, fp) : localLight(lp, sun, fp);
      // Multiple-scattering floor, powder and dual-lobe HG silver lining.
      float beer = max(exp(-od), 0.28 * exp(-od * 0.25));
      float powder = 1.0 - exp(-od * 2.0);
      float phase = 0.72 * hgPhase(mu, 0.72) * uLook.x + 0.28 * hgPhase(mu, -0.25);
      float powderMix = mix(1.0, 0.5 + 0.5 * powder, 0.55 * (0.5 - 0.5 * mu));
      float form = mix(1.0, smoothstep(-0.35, 0.85, dot(N, sDir)), 0.68);
      vec3 sunL = uCloudSun * (beer * (0.55 + 1.1 * phase) * powderMix * form);
      float up = N.y;
      vec3 amb = mix(uAmbBottom, uAmbTop, smoothstep(0.0, 0.8, hfrac)) * (0.55 + 0.45 * up);
      amb += uBounce * (max(-up, 0.0) * (1.0 - hfrac));
      vec3 S = mix(hazeCol, sunL + amb, exp(-hazeOD(t, dir.y)));
      float a = 1.0 - exp(-dens * uOptics.z * ds);
      rad += T * a * S;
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
  // Step budget ran out inside a cloud: close it with its last shading instead
  // of leaving see-through speckle in thick towers and anvils.
  if (inCloud && T > 0.015 && t <= tStop) {
    rad += T * lastS;
    T = 0.0;
  }

  vec3 col = max(rad + T * bg, vec3(0.0));
  float alpha = clamp(1.0 - T * (1.0 - bgA), 0.0, 1.0);
  outColor = vec4(col / (vec3(1.0) + col), alpha);
}`;

const SHADOW_FRAGMENT = `#version 300 es
${FIELD}
uniform float uShadowSigma;
void main() {
  // Texel = field position of a sea-level point; the live drift is added by
  // sampleCloudShadow, so this map stays anchored to the moving cloud field.
  vec2 f = gl_FragCoord.xy / uRes * 4000.0;
  vec3 s = normalize(uBakeSun);
  float horiz = length(s.xz);
  vec2 sdir = horiz > 1e-4 ? s.xz / horiz : vec2(0.0);
  // Below ~28 degrees the slant is capped so low suns keep bold, readable patches.
  float sy = max(s.y, 0.47);
  float run = sqrt(max(1.0 - sy * sy, 0.0)) / sy;
  float top = uLocal.x + uLocal.y * uLocal.z + uOptics.y * 0.5;
  const int N = 24;
  float dy = (top - uLocal.x) / float(N);
  float od = 0.0;
  for (int i = 0; i < N; ++i) {
    float y = uLocal.x + (float(i) + 0.5) * dy;
    vec2 xz = f + sdir * (run * y);
    float hf;
    float d = localSDF(vec3(xz.x, y, xz.y), 48.0, false, 70.0, hf);
    od += clamp(-d / 70.0, 0.0, 1.0) * dy / sy;
  }
  float trans = exp(-od * uShadowSigma);
  float stored = clamp((trans - 0.18) / 0.82, 0.0, 1.0);
  outColor = vec4(stored, stored, stored, 1.0);
}`;

const COMPOSITE_FRAGMENT = `#version 300 es
precision highp float;
uniform sampler2D uA;
uniform sampler2D uB;
uniform vec2 uRes;
uniform float uMix;
uniform float uShiftU;
out vec4 outColor;
void main() {
  vec2 uv = gl_FragCoord.xy / uRes;
  vec4 a = texture(uA, vec2(uv.x - uShiftU, uv.y));
  vec4 b = texture(uB, uv);
  outColor = mix(a, b, uMix);
}`;

// ---------------------------------------------------------------------------
// Art direction: palettes and hand-composed hero formations
// ---------------------------------------------------------------------------

// Hero lobes in km: [lateral (+ right as seen from the terrace), altitude,
// depth (+ toward the viewer), radius]. Authored for a 1.2 km condensation base.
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

const PRESETS = {
  // 맑은 여름 적란운 — cobalt zenith, ivory crowns, periwinkle shade, indigo bellies.
  summer: {
    sunElev: 50, sunAz: -52, windSpeed: 7, windAngle: 62,
    coverage: 0.30, base: 1200, puffRadius: 700, aspect: 0.95,
    heroAmp: 900, localAmp: 420, viewSigma: 0.016, lightSigma: 0.0045, shadowSigma: 0.0048,
    zenith: [0.010, 0.072, 0.42], mid: [0.040, 0.245, 0.86], horizon: [0.52, 0.76, 0.98],
    haze: [0.58, 0.79, 1.00],
    cloudSun: [2.55, 2.40, 2.12], ambTop: [0.40, 0.55, 1.00], ambBottom: [0.15, 0.17, 0.46],
    bounce: [0.05, 0.15, 0.30], sunGlow: [1.6, 1.5, 1.3], sunDisk: 26,
    look: [1.0, 0.0, 0.50, 0.85], hazePerM: 1 / 52000, bankRim: 1.0, veil: 0.30,
    sunColor: [5.6, 5.3, 4.8], ambientSky: [0.34, 0.50, 0.88],
    heroes: [
      { t: NYUDO, az: 20, dist: 15500, sx: 1.12, sy: 1.08, amp: 950, veil: true },
      { t: CONGESTUS, az: -28, dist: 12500, sx: 1.15, sy: 1.1, amp: 600 },
      { t: TOWER, az: -50, dist: 30000, amp: 700 },
      { t: CUMULUS, az: 48, dist: 17000, sx: 1.4, amp: 450 },
      { t: CUMULUS_B, az: -8, dist: 34000, sx: 1.6, sy: 1.1, amp: 450 },
    ],
  },
  // 노을 석양 뭉게구름 — indigo zenith, rose mid-sky, amber horizon, gold rims, plum shade.
  golden: {
    sunElev: 7, sunAz: -14, windSpeed: 5, windAngle: 70,
    coverage: 0.30, base: 1300, puffRadius: 680, aspect: 0.95,
    heroAmp: 850, localAmp: 400, viewSigma: 0.016, lightSigma: 0.0045, shadowSigma: 0.0048,
    zenith: [0.022, 0.030, 0.12], mid: [0.32, 0.11, 0.24], horizon: [1.35, 0.56, 0.22],
    haze: [1.10, 0.54, 0.28],
    cloudSun: [3.1, 1.45, 0.48], ambTop: [0.34, 0.22, 0.48], ambBottom: [0.19, 0.10, 0.27],
    bounce: [0.15, 0.12, 0.20], sunGlow: [2.6, 1.3, 0.45], sunDisk: 22,
    look: [1.25, 0.16, 0.60, 1.0], hazePerM: 1 / 40000, bankRim: 1.4, veil: 0.22,
    sunColor: [7.4, 3.6, 1.4], ambientSky: [0.36, 0.26, 0.42],
    heroes: [
      { t: NYUDO, az: 22, dist: 20000, sx: 1.2, sy: 0.92, amp: 900, veil: true },
      { t: CONGESTUS, az: -32, dist: 19000, amp: 560 },
      { t: TOWER, az: 48, dist: 40000, sy: 0.85, amp: 650 },
      { t: CUMULUS_B, az: -3, dist: 36000, sx: 1.5, amp: 450 },
      { t: CUMULUS, az: -52, dist: 30000, sx: 1.3, amp: 450 },
    ],
  },
  // 청량한 오후 산들바람 — bright cerulean with buoyant cotton cumulus sailing by.
  breeze: {
    sunElev: 58, sunAz: 128, windSpeed: 13, windAngle: 75,
    coverage: 0.52, base: 1100, puffRadius: 640, aspect: 1.0,
    heroAmp: 600, localAmp: 400, viewSigma: 0.016, lightSigma: 0.0045, shadowSigma: 0.0048,
    zenith: [0.020, 0.13, 0.56], mid: [0.07, 0.36, 0.95], horizon: [0.60, 0.84, 1.02],
    haze: [0.64, 0.84, 1.02],
    cloudSun: [2.6, 2.55, 2.42], ambTop: [0.48, 0.62, 1.0], ambBottom: [0.22, 0.28, 0.56],
    bounce: [0.07, 0.16, 0.30], sunGlow: [1.5, 1.45, 1.35], sunDisk: 26,
    look: [0.9, 0.0, 0.35, 0.6], hazePerM: 1 / 56000, bankRim: 0.8, veil: 0.0,
    sunColor: [5.8, 5.6, 5.2], ambientSky: [0.40, 0.58, 0.92],
    heroes: [
      { t: CUMULUS, az: -30, dist: 13000, sx: 1.25, sy: 1.1, amp: 420 },
      { t: CUMULUS_B, az: 6, dist: 21000, sx: 1.3, amp: 420 },
      { t: CUMULUS, az: 30, dist: 11000, mirror: true, amp: 380 },
      { t: CUMULUS_B, az: -10, dist: 33000, sx: 1.4, mirror: true, amp: 420 },
      { t: CONGESTUS, az: 50, dist: 28000, sx: 0.9, sy: 0.85, amp: 480 },
      { t: CUMULUS, az: -52, dist: 24000, amp: 400 },
    ],
  },
  // 소나기 전 드라마틱 먹구름 — towering anvil, silver peaks, slate bellies, sun shafts.
  storm: {
    sunElev: 28, sunAz: -30, windSpeed: 16, windAngle: 40,
    coverage: 0.40, base: 950, puffRadius: 760, aspect: 1.05,
    heroAmp: 1100, localAmp: 440, viewSigma: 0.018, lightSigma: 0.0068, shadowSigma: 0.0052,
    zenith: [0.030, 0.050, 0.150], mid: [0.10, 0.16, 0.32], horizon: [0.44, 0.52, 0.66],
    haze: [0.40, 0.48, 0.62],
    cloudSun: [1.85, 1.82, 1.80], ambTop: [0.22, 0.29, 0.50], ambBottom: [0.040, 0.060, 0.17],
    bounce: [0.03, 0.06, 0.13], sunGlow: [1.9, 1.8, 1.7], sunDisk: 18,
    look: [0.75, 0.55, 0.20, 1.0], hazePerM: 1 / 30000, bankRim: 0.9, veil: 0.0,
    sunColor: [4.8, 4.6, 4.3], ambientSky: [0.18, 0.23, 0.38],
    heroes: [
      { t: NYUDO, az: 8, dist: 24000, sx: 1.35, sy: 1.2, amp: 1100,
        anvil: { y: 10.2, r: 10.5, half: 1.1 } },
      { t: CONGESTUS, az: -33, dist: 10500, sx: 1.1, sy: 1.25, amp: 600 },
      { t: TOWER, az: -52, dist: 36000, amp: 700 },
      { t: CUMULUS_B, az: 42, dist: 22000, sx: 1.5, amp: 480 },
    ],
  },
};
const PRESET_ALIASES = {
  'golden-hour': 'golden', 'sunset-swell': 'golden', 'clear-noon': 'summer',
  'moonlit-sea': 'storm',
};
const QUALITY = { lite: [60, 6, 1], balanced: [72, 7, 1], high: [84, 8, 1] };
const PREVIEW_QUALITY = [36, 3, 0];
const GRIDS = { 16: [4, 4], 32: [8, 4], 64: [8, 8] };
const HERO_DRIFT_DIST = 16000;   // m: angular glide reference for the hero frame
const RISE_SPEED = 2.4;          // m/s: billow churn
const FADE_SECONDS = 0.6;
const BURST_FADE_SECONDS = 0.42;
const DEG = Math.PI / 180;
const TAU = Math.PI * 2;
const SECTOR = TAU / 3;

const clamp = (x, lo, hi) => Math.max(lo, Math.min(hi, x));
const finite = (x, fallback) => (Number.isFinite(x) ? x : fallback);
const mod = (x, m) => ((x % m) + m) % m;
const now = () => (typeof performance !== 'undefined' ? performance.now() : Date.now());

function composition(preset, baseM) {
  const heroA = new Float32Array(MAX_HEROES * 4);
  const heroB = new Float32Array(MAX_HEROES * 4);
  const heroC = new Float32Array(MAX_HEROES * 4);
  const lobes = new Float32Array(MAX_LOBES * 4);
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
    if (h.veil && preset.veil > 0) {
      veil[0] = cx; veil[1] = cz; veil[2] = bound * 1.9; veil[3] = preset.veil;
      veilY = top + 900;
    }
    heroCount++;
  }
  return { heroA, heroB, heroC, lobes, heroCount, veil, veilY };
}

// Angles arrive as degrees or radians depending on the host; elevation decides.
function angleUnitIsDegrees(elev, az) {
  return (Number.isFinite(elev) && Math.abs(elev) > Math.PI / 2 + 0.01)
    || (Number.isFinite(az) && Math.abs(az) > TAU + 0.01);
}

function resolveParams(params, options, current) {
  const raw = params && typeof params === 'object' ? params : {};
  const opt = options && typeof options === 'object' ? options : {};
  let name = typeof raw.preset === 'string' ? raw.preset : current;
  if (!PRESETS[name]) name = PRESET_ALIASES[name] || 'summer';
  const P = PRESETS[name];

  let sunDir = null;
  const sd = raw.sunDir;
  if (sd && [0, 1, 2].every(i => Number.isFinite(sd[i])) && Math.hypot(sd[0], sd[1], sd[2]) > 1e-6) {
    const l = Math.hypot(sd[0], sd[1], sd[2]);
    sunDir = [sd[0] / l, sd[1] / l, sd[2] / l];
  } else {
    const e = Number(raw.sunElevation), a = Number(raw.sunAzimuth);
    const degrees = angleUnitIsDegrees(e, a);
    const elev = Number.isFinite(e) ? (degrees ? e * DEG : e) : P.sunElev * DEG;
    const azim = Number.isFinite(a) ? (degrees || Math.abs(a) > TAU + 0.01 ? a * DEG : a) : P.sunAz * DEG;
    const el = clamp(elev, -0.05, 1.553);
    sunDir = [Math.sin(azim) * Math.cos(el), Math.sin(el), -Math.cos(azim) * Math.cos(el)];
  }

  let coverage = Number(raw.cloudCoverage ?? raw.cloudCover);
  if (!Number.isFinite(coverage)) coverage = P.coverage;
  else if (coverage > 1.001) coverage /= 100;
  coverage = clamp(coverage, 0, 1);

  let base = Number(raw.cloudHeight);
  if (!Number.isFinite(base) || base <= 0) base = P.base;
  else if (base <= 1) base = 600 + base * 2400;
  else if (base <= 20) base *= 1000;
  base = clamp(base, 500, 3000);

  const windSpeed = clamp(finite(Number(raw.windSpeed), P.windSpeed), 0, 40);
  let wa = Number(raw.windAngle);
  if (!Number.isFinite(wa)) wa = P.windAngle * DEG;
  else if (Math.abs(wa) > TAU + 0.01) wa *= DEG;
  const windDir = [Math.sin(wa), -Math.cos(wa)];

  const gridRaw = Number(opt.tileGrid ?? raw.tileGrid ?? 64);
  const grid = gridRaw <= 24 ? 16 : gridRaw <= 48 ? 32 : 64;
  const tilesPerFrame = clamp(Math.floor(finite(Number(opt.tilesPerFrame ?? raw.tilesPerFrame ?? 1), 1)), 1, 8);
  const qName = typeof raw.quality === 'string' && QUALITY[raw.quality] ? raw.quality : 'balanced';

  const time = Number(raw.time);
  let dt = Number(raw.dt ?? raw.deltaTime);
  if (!Number.isFinite(dt)) dt = NaN;

  return {
    name, P, sunDir, coverage, base, windSpeed, windAngle: wa,
    windVel: [windDir[0] * windSpeed, windDir[1] * windSpeed], windDir,
    grid, tilesPerFrame, quality: QUALITY[qName], qName,
    time: Number.isFinite(time) ? time : now() * 0.001, dt,
    forceFullBake: !!opt.forceFullBake,
  };
}

// ---------------------------------------------------------------------------
// GL helpers
// ---------------------------------------------------------------------------

function makeProgram(gl, fragment, label) {
  const program = gl.createProgram();
  const shaders = [];
  try {
    for (const [type, source] of [[gl.VERTEX_SHADER, VERTEX], [gl.FRAGMENT_SHADER, fragment]]) {
      const shader = gl.createShader(type);
      shaders.push(shader);
      gl.shaderSource(shader, source);
      gl.compileShader(shader);
      if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS) && !gl.isContextLost()) {
        throw new Error(`clouds.js ${label} shader: ${gl.getShaderInfoLog(shader)}`);
      }
      gl.attachShader(program, shader);
    }
    gl.linkProgram(program);
    if (!gl.getProgramParameter(program, gl.LINK_STATUS) && !gl.isContextLost()) {
      throw new Error(`clouds.js ${label} program: ${gl.getProgramInfoLog(program)}`);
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

function makeTarget(gl, w, h, wrap) {
  const tex = gl.createTexture();
  gl.bindTexture(gl.TEXTURE_2D, tex);
  gl.texStorage2D(gl.TEXTURE_2D, 1, gl.RGBA8, w, h);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, wrap);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, wrap);
  const fbo = gl.createFramebuffer();
  gl.bindFramebuffer(gl.FRAMEBUFFER, fbo);
  gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, tex, 0);
  if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE && !gl.isContextLost()) {
    gl.deleteFramebuffer(fbo);
    gl.deleteTexture(tex);
    throw new Error('clouds.js: RGBA8 render target is incomplete');
  }
  return { tex, fbo, w, h };
}

function makeSolid(gl, rgba, wrap) {
  const tex = gl.createTexture();
  gl.bindTexture(gl.TEXTURE_2D, tex);
  gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, 1, 1, 0, gl.RGBA, gl.UNSIGNED_BYTE, new Uint8Array(rgba));
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, wrap);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, wrap);
  return tex;
}

function buildNoise(gl, vao) {
  const gen = makeProgram(gl, NOISE_FRAGMENT, 'noise');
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
      if (z === 0 && gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE
          && !gl.isContextLost()) {
        throw new Error('clouds.js: 3D noise layer is not renderable');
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
  SAVE_CAPS.forEach((c, i) => (s.caps[i] ? gl.enable(gl[c]) : gl.disable(gl[c])));
}

// ---------------------------------------------------------------------------
// Baker
// ---------------------------------------------------------------------------

/**
 * createCloudBaker(gl) -> { stepBake, bindSamplers, reset, dispose }
 *
 * stepBake(params, options) once per frame. params: { time, dt | deltaTime, preset,
 * sunElevation, sunAzimuth (deg or rad; 0 = forward -Z, + toward +X), cloudCoverage (0..1),
 * windSpeed (m/s), windAngle (deg or rad, same azimuth convention), cloudHeight (m),
 * tileGrid (16|32|64), tilesPerFrame (1..8), quality ('lite'|'balanced'|'high') }.
 * options override { tileGrid, tilesPerFrame, forceFullBake }.
 * Cold start paints a full preview immediately, then an 8-frame burst bakes the
 * first full-quality snapshot; steady state bakes tilesPerFrame tiles per frame.
 * bakeMs is CPU submission time (no GPU-stalling finish).
 */
export function createCloudBaker(gl) {
  if (!gl || typeof gl.texStorage3D !== 'function') {
    throw new Error('clouds.js requires a WebGL2 context');
  }
  let res = null;
  let contextDirty = false;
  let disposed = false;
  const locCache = new WeakMap();

  // Simulation clocks (float64 on the CPU; wrapped before upload).
  let W = [0, 0];            // cloud-field drift (m)
  let sigma = 0;             // hero-frame azimuth glide (rad)
  let evo = 0;               // billow evolution time (s)
  let cirrusOff = [0, 0];    // cirrus drift along/across its axis (m)
  let lastTime = null;
  let frameDt = 1 / 60;

  // Bake pipeline.
  let cold = true;
  let burst = true;
  let dirtyAfterBurst = false;
  let presetName = null;
  let grid = 64;
  let tileCount = 64, tileCols = 8, tileRows = 8;
  let stageDone = 0;
  let stageSnap = null;
  let snapB = null;
  let sigmaA = 0, sigmaB = 0;
  let fade = 1, fadeDur = FADE_SECONDS;
  let cycleCount = 0;
  let lastTileRect = [0, 0, 1, 1];
  let live = null;
  let lastState = null;
  const compCache = new Map();

  const canvas = gl.canvas;
  const onLost = () => { contextDirty = true; };
  if (canvas && typeof canvas.addEventListener === 'function') {
    canvas.addEventListener('webglcontextlost', onLost);
  }

  function destroyResources() {
    if (!res) return;
    // Objects from a lost (or lost-and-restored) context are already invalid.
    if (!contextDirty && !gl.isContextLost()) {
      for (const t of res.targets) { gl.deleteFramebuffer(t.fbo); gl.deleteTexture(t.tex); }
      for (const p of res.programs) gl.deleteProgram(p.program);
      gl.deleteTexture(res.noise);
      gl.deleteTexture(res.fallbackSky);
      gl.deleteTexture(res.fallbackShadow);
      gl.deleteVertexArray(res.vao);
    }
    res = null;
  }

  function build() {
    const saved = saveGL(gl);
    const created = { targets: [], programs: [] };
    try {
      created.vao = gl.createVertexArray();
      created.noise = buildNoise(gl, created.vao);
      created.sky = makeProgram(gl, SKY_FRAGMENT, 'sky');
      created.programs.push(created.sky);
      created.shadow = makeProgram(gl, SHADOW_FRAGMENT, 'shadow');
      created.programs.push(created.shadow);
      created.composite = makeProgram(gl, COMPOSITE_FRAGMENT, 'composite');
      created.programs.push(created.composite);
      const target = (w, h, wrap) => {
        const t = makeTarget(gl, w, h, wrap);
        created.targets.push(t);
        return t;
      };
      created.skyA = target(SKY_WIDTH, SKY_HEIGHT, gl.CLAMP_TO_EDGE);
      created.skyB = target(SKY_WIDTH, SKY_HEIGHT, gl.CLAMP_TO_EDGE);
      created.skyStage = target(SKY_WIDTH, SKY_HEIGHT, gl.CLAMP_TO_EDGE);
      created.skyDisp = target(SKY_WIDTH, SKY_HEIGHT, gl.CLAMP_TO_EDGE);
      created.shA = target(SHADOW_SIZE, SHADOW_SIZE, gl.REPEAT);
      created.shB = target(SHADOW_SIZE, SHADOW_SIZE, gl.REPEAT);
      created.shStage = target(SHADOW_SIZE, SHADOW_SIZE, gl.REPEAT);
      created.shDisp = target(SHADOW_SIZE, SHADOW_SIZE, gl.REPEAT);
      created.fallbackSky = makeSolid(gl, [66, 99, 140, 0], gl.CLAMP_TO_EDGE);
      created.fallbackShadow = makeSolid(gl, [255, 255, 255, 255], gl.REPEAT);
      res = created;
    } catch (error) {
      for (const t of created.targets) { gl.deleteFramebuffer(t.fbo); gl.deleteTexture(t.tex); }
      for (const p of created.programs) gl.deleteProgram(p.program);
      if (created.noise) gl.deleteTexture(created.noise);
      if (created.vao) gl.deleteVertexArray(created.vao);
      throw error;
    } finally {
      restoreGL(gl, saved);
    }
    contextDirty = false;
    cold = true;
  }

  build();

  function compFor(name, base) {
    const key = `${name}|${Math.round(base)}`;
    let c = compCache.get(key);
    if (!c) {
      c = composition(PRESETS[name], base);
      compCache.set(key, c);
    }
    return c;
  }

  function makeSnapshot(p, lead) {
    const omega = p.windVel[0] / HERO_DRIFT_DIST;
    return {
      name: p.name, P: p.P, comp: compFor(p.name, p.base),
      sunDir: p.sunDir.slice(), coverage: p.coverage, base: p.base,
      wind: [mod(W[0] + p.windVel[0] * lead, SHADOW_EXTENT_M), mod(W[1] + p.windVel[1] * lead, SHADOW_EXTENT_M)],
      sigma: sigma + omega * lead,
      scroll: mod((evo + lead) * RISE_SPEED, SHADOW_EXTENT_M),
      cirrusAxis: p.windDir.slice(),
      cirrusOff: [mod(cirrusOff[0] + p.windSpeed * 1.7 * lead, 42000), mod(cirrusOff[1], 7000)],
    };
  }

  function setFieldUniforms(prog, snap) {
    const u = prog.u, P = snap.P;
    if (u.uNoise) gl.uniform1i(u.uNoise, 0);
    if (u.uBakeSun) gl.uniform3fv(u.uBakeSun, snap.sunDir);
    if (u.uWind) gl.uniform2f(u.uWind, snap.wind[0], snap.wind[1]);
    if (u.uScroll) gl.uniform1f(u.uScroll, snap.scroll);
    if (u.uLocal) gl.uniform4f(u.uLocal, snap.base, P.puffRadius, P.aspect, snap.coverage);
    if (u.uOptics) gl.uniform4f(u.uOptics, P.heroAmp, P.localAmp, P.viewSigma, P.lightSigma);
  }

  function setSkyUniforms(snap, quality) {
    const prog = res.sky, u = prog.u, P = snap.P, c = snap.comp;
    gl.useProgram(prog.program);
    setFieldUniforms(prog, snap);
    if (u.uRes) gl.uniform2f(u.uRes, SKY_WIDTH, SKY_HEIGHT);
    if (u.uSigma) gl.uniform1f(u.uSigma, mod(snap.sigma, SECTOR));
    if (u.uHeroCount) gl.uniform1i(u.uHeroCount, c.heroCount);
    if (u.uHeroA) gl.uniform4fv(u.uHeroA, c.heroA);
    if (u.uHeroB) gl.uniform4fv(u.uHeroB, c.heroB);
    if (u.uHeroC) gl.uniform4fv(u.uHeroC, c.heroC);
    if (u.uLobes) gl.uniform4fv(u.uLobes, c.lobes);
    if (u.uQuality) gl.uniform3i(u.uQuality, quality[0], quality[1], quality[2]);
    for (const [name, value] of [
      ['uZenith', P.zenith], ['uMid', P.mid], ['uHorizon', P.horizon], ['uHaze', P.haze],
      ['uCloudSun', P.cloudSun], ['uAmbTop', P.ambTop], ['uAmbBottom', P.ambBottom],
      ['uBounce', P.bounce], ['uSunGlow', P.sunGlow],
    ]) if (u[name]) gl.uniform3fv(u[name], value);
    if (u.uLook) gl.uniform4fv(u.uLook, P.look);
    if (u.uLook2) gl.uniform4f(u.uLook2, P.hazePerM, P.sunDisk, P.bankRim, 0);
    if (u.uCirrus) gl.uniform4f(u.uCirrus, snap.cirrusAxis[0], snap.cirrusAxis[1], snap.cirrusOff[0], snap.cirrusOff[1]);
    if (u.uVeil) gl.uniform4fv(u.uVeil, c.veil);
    if (u.uVeilY) gl.uniform1f(u.uVeilY, c.veilY);
  }

  function setShadowUniforms(snap) {
    const prog = res.shadow, u = prog.u;
    gl.useProgram(prog.program);
    setFieldUniforms(prog, snap);
    if (u.uRes) gl.uniform2f(u.uRes, SHADOW_SIZE, SHADOW_SIZE);
    if (u.uShadowSigma) gl.uniform1f(u.uShadowSigma, snap.P.shadowSigma);
  }

  function tileRect(index, w, h) {
    const col = index % tileCols, row = Math.floor(index / tileCols);
    const x0 = Math.floor(col * w / tileCols), x1 = Math.floor((col + 1) * w / tileCols);
    const y0 = Math.floor(row * h / tileRows), y1 = Math.floor((row + 1) * h / tileRows);
    return [x0, y0, x1 - x0, y1 - y0];
  }

  function drawTiles(target, first, count) {
    gl.bindFramebuffer(gl.FRAMEBUFFER, target.fbo);
    gl.viewport(0, 0, target.w, target.h);
    gl.enable(gl.SCISSOR_TEST);
    for (let i = first; i < first + count; i++) {
      const r = tileRect(i, target.w, target.h);
      gl.scissor(r[0], r[1], r[2], r[3]);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
    }
    gl.disable(gl.SCISSOR_TEST);
  }

  function bakeStageTiles(snap, quality, count) {
    const first = stageDone;
    const n = Math.min(count, tileCount - first);
    if (n <= 0) return;
    gl.activeTexture(gl.TEXTURE0);
    gl.bindTexture(gl.TEXTURE_3D, res.noise);
    setSkyUniforms(snap, quality);
    drawTiles(res.skyStage, first, n);
    setShadowUniforms(snap);
    drawTiles(res.shStage, first, n);
    const r = tileRect(first + n - 1, SKY_WIDTH, SKY_HEIGHT);
    lastTileRect = [r[0] / SKY_WIDTH, r[1] / SKY_HEIGHT, r[2] / SKY_WIDTH, r[3] / SKY_HEIGHT];
    stageDone += n;
  }

  // Cold start: a full reduced-step preview straight into the displayed slot.
  function paintPreview(snap) {
    gl.activeTexture(gl.TEXTURE0);
    gl.bindTexture(gl.TEXTURE_3D, res.noise);
    setSkyUniforms(snap, PREVIEW_QUALITY);
    gl.bindFramebuffer(gl.FRAMEBUFFER, res.skyB.fbo);
    gl.viewport(0, 0, SKY_WIDTH, SKY_HEIGHT);
    gl.enable(gl.SCISSOR_TEST);
    const strips = 8;
    for (let i = 0; i < strips; i++) {
      gl.scissor(0, i * SKY_HEIGHT / strips, SKY_WIDTH, SKY_HEIGHT / strips);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
    }
    gl.disable(gl.SCISSOR_TEST);
    setShadowUniforms(snap);
    gl.bindFramebuffer(gl.FRAMEBUFFER, res.shB.fbo);
    gl.viewport(0, 0, SHADOW_SIZE, SHADOW_SIZE);
    gl.drawArrays(gl.TRIANGLES, 0, 3);
  }

  function promote() {
    [res.skyA, res.skyB, res.skyStage] = [res.skyB, res.skyStage, res.skyA];
    [res.shA, res.shB, res.shStage] = [res.shB, res.shStage, res.shA];
    sigmaA = sigmaB;
    sigmaB = stageSnap ? stageSnap.sigma : sigma;
    snapB = stageSnap;
    stageDone = 0;
    stageSnap = null;
    cycleCount++;
  }

  function composite(weight) {
    const prog = res.composite, u = prog.u;
    gl.useProgram(prog.program);
    if (u.uA) gl.uniform1i(u.uA, 0);
    if (u.uB) gl.uniform1i(u.uB, 1);
    if (u.uMix) gl.uniform1f(u.uMix, weight);
    // Re-register the previous snapshot into the new snapshot's azimuth frame.
    const shiftU = (sigmaB - sigmaA) / (2 * SKY_AZIMUTH_HALF_RAD);
    for (const [a, b, out, shift] of [
      [res.skyA, res.skyB, res.skyDisp, Number.isFinite(shiftU) ? clamp(shiftU, -0.05, 0.05) : 0],
      [res.shA, res.shB, res.shDisp, 0],
    ]) {
      gl.activeTexture(gl.TEXTURE0);
      gl.bindTexture(gl.TEXTURE_2D, a.tex);
      gl.activeTexture(gl.TEXTURE1);
      gl.bindTexture(gl.TEXTURE_2D, b.tex);
      if (u.uRes) gl.uniform2f(u.uRes, out.w, out.h);
      if (u.uShiftU) gl.uniform1f(u.uShiftU, shift);
      gl.bindFramebuffer(gl.FRAMEBUFFER, out.fbo);
      gl.viewport(0, 0, out.w, out.h);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
    }
    gl.activeTexture(gl.TEXTURE1);
    gl.bindTexture(gl.TEXTURE_2D, null);
    gl.activeTexture(gl.TEXTURE0);
    gl.bindTexture(gl.TEXTURE_2D, null);
  }

  function advanceClocks(p) {
    let dt = p.dt;
    if (!Number.isFinite(dt)) dt = lastTime == null ? 0 : p.time - lastTime;
    dt = clamp(Number.isFinite(dt) ? dt : 0, 0, 0.25);
    lastTime = p.time;
    if (dt > 0) frameDt += (clamp(dt, 1 / 144, 1 / 8) - frameDt) * 0.08;
    W = [mod(W[0] + p.windVel[0] * dt, SHADOW_EXTENT_M), mod(W[1] + p.windVel[1] * dt, SHADOW_EXTENT_M)];
    sigma += (p.windVel[0] / HERO_DRIFT_DIST) * dt;
    evo = mod(evo + dt, 1e6);
    cirrusOff = [mod(cirrusOff[0] + p.windSpeed * 1.7 * dt, 42000), cirrusOff[1]];
    return dt;
  }

  function changedEnough(p, snap) {
    if (!snap) return false;
    const s = snap.sunDir;
    const dot = s[0] * p.sunDir[0] + s[1] * p.sunDir[1] + s[2] * p.sunDir[2];
    return Math.abs(snap.coverage - p.coverage) > 0.015
      || Math.abs(snap.base - p.base) > 25
      || dot < Math.cos(0.6 * DEG);
  }

  function stepBake(params = {}, options = {}) {
    const started = now();
    if (disposed) return makeState(0);
    if (gl.isContextLost()) {
      contextDirty = true;
      return makeState(now() - started);
    }
    if (contextDirty || !res) {
      destroyResources();
      try {
        build();
      } catch (error) {
        if (gl.isContextLost()) { contextDirty = true; return makeState(now() - started); }
        throw error;
      }
    }
    const p = resolveParams(params, options, presetName);
    const dt = advanceClocks(p);
    live = p;
    const [cols, rows] = GRIDS[p.grid];
    let saved = null;
    try {
      saved = saveGL(gl);
      for (const c of SAVE_CAPS) gl.disable(gl[c]);
      gl.colorMask(true, true, true, true);
      gl.bindVertexArray(res.vao);
      // No host texture may stay bound while our targets are being written.
      gl.activeTexture(gl.TEXTURE1);
      gl.bindTexture(gl.TEXTURE_2D, null);
      gl.activeTexture(gl.TEXTURE0);
      gl.bindTexture(gl.TEXTURE_2D, null);

      if (p.grid !== grid) {
        grid = p.grid; tileCount = p.grid; tileCols = cols; tileRows = rows;
        stageDone = 0; stageSnap = null;
      }
      if (presetName !== null && p.name !== presetName && !cold) {
        // Keep the visible frame continuous while the new composition is re-centred.
        sigmaA -= sigma; sigmaB -= sigma; sigma = 0;
        fade = 1; stageDone = 0; stageSnap = null; burst = true; dirtyAfterBurst = false;
      } else if (!cold && changedEnough(p, stageSnap || snapB)) {
        // Slider edits re-bake in a short burst; edits during a burst queue one more.
        if (!burst) { stageDone = 0; stageSnap = null; burst = true; }
        else if (stageSnap) dirtyAfterBurst = true;
      }
      presetName = p.name;

      if (p.forceFullBake) {
        stageDone = 0;
        stageSnap = makeSnapshot(p, 0);
        bakeStageTiles(stageSnap, p.quality, tileCount);
        promote();
        if (cold) sigmaA = sigmaB;
        fade = 1; burst = false; dirtyAfterBurst = false; cold = false;
      } else if (cold) {
        const snap = makeSnapshot(p, 0);
        paintPreview(snap);
        snapB = snap; sigmaA = sigmaB = snap.sigma;
        fade = 1; stageDone = 0; stageSnap = null; burst = true; cold = false;
        lastTileRect = [0, 0, 1, 1];
      } else {
        if (stageDone < tileCount) {
          const perFrame = burst ? Math.max(p.tilesPerFrame, Math.ceil(tileCount / 8)) : p.tilesPerFrame;
          if (stageDone === 0 || !stageSnap) {
            const frames = Math.ceil(tileCount / perFrame);
            const lead = frames * frameDt + (burst ? BURST_FADE_SECONDS : FADE_SECONDS) * 0.5;
            stageSnap = makeSnapshot(p, lead);
            stageDone = 0;
          }
          bakeStageTiles(stageSnap, p.quality, perFrame);
        }
        if (stageDone >= tileCount && fade >= 1) {
          fadeDur = burst ? BURST_FADE_SECONDS : FADE_SECONDS;
          promote();
          fade = 0;
          burst = dirtyAfterBurst;
          dirtyAfterBurst = false;
        }
        if (fade < 1) {
          fade = Math.min(1, fade + (dt > 0 ? dt / fadeDur : 1 / 8));
          if (fade < 1) composite(fade * fade * (3 - 2 * fade));
        }
      }
    } finally {
      restoreGL(gl, saved);
    }
    return makeState(now() - started);
  }

  function makeState(bakeMs) {
    const P = PRESETS[presetName] || PRESETS.summer;
    const showDisp = fade < 1 && !!res;
    const sunDir = live ? live.sunDir.slice() : (() => {
      const e = P.sunElev * DEG, a = P.sunAz * DEG;
      return [Math.sin(a) * Math.cos(e), Math.sin(e), -Math.cos(a) * Math.cos(e)];
    })();
    let shift = sigma - sigmaB;
    if (!Number.isFinite(shift)) shift = 0;
    const state = {
      skyTex: res && !disposed ? (showDisp ? res.skyDisp.tex : res.skyB.tex) : null,
      shadowTex: res && !disposed ? (showDisp ? res.shDisp.tex : res.shB.tex) : null,
      stagingSkyTex: res && !disposed ? res.skyStage.tex : null,
      cloudShiftUV: [mod(-W[0] / SHADOW_EXTENT_M, 1), mod(-W[1] / SHADOW_EXTENT_M, 1)],
      skyAzimuthShift: shift,
      sunDir,
      zenithColor: P.zenith.slice(),
      horizonColor: P.horizon.slice(),
      sunColor: P.sunColor.slice(),
      ambientSkyColor: P.ambientSky.slice(),
      tileIndex: stageDone,
      tileCount, tileCols, tileRows,
      lastTileRect: lastTileRect.slice(),
      bakeProgress: tileCount ? stageDone / tileCount : 0,
      cycleCount,
      bakeMs,
      warmingUp: cold || burst,
      preset: presetName || 'summer',
      // v1 host compatibility.
      tilesDone: stageDone,
      tilesTotal: tileCount,
      fade,
    };
    lastState = state;
    return state;
  }

  function bindSamplers(glArg, program, state, skyUnit = 0, shadowUnit = 1) {
    const g = glArg || gl;
    if (!g || g.isContextLost()) return false;
    const prog = typeof WebGLProgram !== 'undefined' && program instanceof WebGLProgram
      ? program : (program && program.program) || program;
    if (!prog) return false;
    let loc = locCache.get(prog);
    if (!loc) {
      loc = {};
      for (const name of ['uSkyTex', 'uShadowTex', 'uCloudShiftUV', 'uSkyAzimuthShift',
        'uSunDir', 'uZenithColor', 'uHorizonColor']) {
        loc[name] = g.getUniformLocation(prog, name);
      }
      locCache.set(prog, loc);
    }
    const s = state || lastState || makeState(0);
    const usable = res && !contextDirty && !disposed;
    g.useProgram(prog);
    if (loc.uSkyTex != null) {
      g.activeTexture(g.TEXTURE0 + skyUnit);
      g.bindTexture(g.TEXTURE_2D, (usable && s.skyTex) || (usable ? res.fallbackSky : null));
      g.uniform1i(loc.uSkyTex, skyUnit);
    }
    if (loc.uShadowTex != null) {
      g.activeTexture(g.TEXTURE0 + shadowUnit);
      g.bindTexture(g.TEXTURE_2D, (usable && s.shadowTex) || (usable ? res.fallbackShadow : null));
      g.uniform1i(loc.uShadowTex, shadowUnit);
    }
    const shift = s.cloudShiftUV || [0, 0];
    if (loc.uCloudShiftUV != null) g.uniform2f(loc.uCloudShiftUV, shift[0], shift[1]);
    if (loc.uSkyAzimuthShift != null) g.uniform1f(loc.uSkyAzimuthShift, s.skyAzimuthShift || 0);
    if (loc.uSunDir != null) g.uniform3fv(loc.uSunDir, s.sunDir);
    if (loc.uZenithColor != null) g.uniform3fv(loc.uZenithColor, s.zenithColor);
    if (loc.uHorizonColor != null) g.uniform3fv(loc.uHorizonColor, s.horizonColor);
    g.activeTexture(g.TEXTURE0);
    return true;
  }

  // Restart from a cold preview on the next stepBake (keeps GL resources).
  function reset() {
    cold = true;
    burst = true;
    dirtyAfterBurst = false;
    stageDone = 0;
    stageSnap = null;
    fade = 1;
  }

  function dispose() {
    if (disposed) return;
    destroyResources();
    if (canvas && typeof canvas.removeEventListener === 'function') {
      canvas.removeEventListener('webglcontextlost', onLost);
    }
    disposed = true;
  }

  return { stepBake, bindSamplers, reset, dispose, invalidate: reset };
}
