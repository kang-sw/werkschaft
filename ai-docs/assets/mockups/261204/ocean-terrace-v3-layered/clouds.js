// Ocean terrace v3 sky: four wrap-seamless 2D cloud layers. Each layer is swept
// sideways at frame rate by a per-layer UV offset, and re-baked in place a tile
// at a time ("low-tick morph") without ever translating its content.
//
// Contract (ocean.js / app.js):
// - Layer i is an RGBA8 panorama covering one azimuth period LAYERS[i].periodDeg
//   around forward -Z (u, REPEAT) and a fixed elevation band (v, CLAMP_TO_EDGE).
//   Channels are premultiplied by opacity: R direct-sun scattering (self-shadowed),
//   G ambient / height shading, B thin-edge rim mask, A opacity. Aerial haze is
//   baked as an opacity fade, so distant clouds melt into the live sky.
// - Bakes never translate; uLayerShift moves the layers, so refreshes cannot smear.
// - CLOUD_GLSL_SAMPLERS shades the layers live (sun phase, silver lining, palette)
//   over an analytic sky, so sun and preset edits respond the same frame.
// - Shadow: SHADOW_TEX_SIZE^2 RGBA8 (REPEAT). R/G/B hold the sun transmittance of
//   the hero / mid / near layers, each periodic over its own world scale.
// - No extensions: every render target is plain, filterable RGBA8.

export const CLOUD_TEX_WIDTH = 2048;
export const CLOUD_TEX_HEIGHT = 512;
export const SHADOW_TEX_SIZE = 256;
export const SHADOW_EXTENT_M = 4000;
export const LAYER_COUNT = 4;

const DEG = Math.PI / 180;
const TAU = Math.PI * 2;

// Layer geometry. Periods exceed the 144 deg forward window and differ per layer,
// so no two layers ever line up; sweep is the fraction of the lateral wind.
const LAYERS = [
  { name: 'cirrus', w: 1024, h: 256, periodDeg: 200, el: [0.0, 1.30], sweep: 0.14, phaseGain: 0.45, texelRad: 0.0040 },
  { name: 'hero', w: 2048, h: 512, periodDeg: 180, el: [-0.035, 0.84], sweep: 0.32, phaseGain: 1.0, texelRad: 0.0016 },
  { name: 'bank', w: 2048, h: 512, periodDeg: 165, el: [-0.03, 0.50], sweep: 0.72, phaseGain: 1.0, texelRad: 0.0014 },
  { name: 'near', w: 1024, h: 256, periodDeg: 150, el: [-0.03, 0.95], sweep: 1.22, phaseGain: 0.5, texelRad: 0.0030 },
];
for (const L of LAYERS) L.period = L.periodDeg * DEG;

// Shadow channels R/G/B follow layers 1/2/3: world tile size (m) and drift factor.
const SHADOW_SCALES = [12000, SHADOW_EXTENT_M, 2000];
const SHADOW_FACTORS = [LAYERS[1].sweep, LAYERS[2].sweep, LAYERS[3].sweep];

const glf = (x) => {
  const v = Number(x);
  return Number.isInteger(v) ? v.toFixed(1) : String(Number(v.toFixed(7)));
};
const vec4Of = (pick) => `vec4(${LAYERS.map(pick).map(glf).join(', ')})`;

export const CLOUD_GLSL_SAMPLERS = `
// ---- clouds.js v3: layered cloud sky + cloud shadow sampling ----
precision highp float;
precision highp sampler2D;
uniform sampler2D uCloudLayer0;   // far cirrus
uniform sampler2D uCloudLayer1;   // hero cumulonimbus
uniform sampler2D uCloudLayer2;   // mid-field cumulus bank
uniform sampler2D uCloudLayer3;   // near puffs
uniform sampler2D uCloudShadowMap;
uniform vec4 uLayerShift;         // per-layer u offset (frame-rate sweep)
uniform vec3 uSunDir;
uniform vec3 uCloudZenith;
uniform vec3 uCloudMid;
uniform vec3 uCloudHorizon;
uniform vec3 uCloudHaze;
uniform vec3 uCloudSunColor;
uniform vec3 uCloudAmbTop;
uniform vec3 uCloudAmbBottom;
uniform vec3 uCloudBounce;
uniform vec3 uCloudSunGlow;
uniform vec4 uCloudLook;          // silver lining, sun shafts, horizon mist, sun disk
uniform vec2 uCloudShadowShift[3];

// World: +X right, +Y up, -Z forward. Azimuth 0 = forward, + toward +X.
const vec4 CLOUD_LAYER_PERIOD = ${vec4Of(L => L.period)};
const vec4 CLOUD_LAYER_EL0 = ${vec4Of(L => L.el[0])};
const vec4 CLOUD_LAYER_EL1 = ${vec4Of(L => L.el[1])};
const vec4 CLOUD_LAYER_PHASE = ${vec4Of(L => L.phaseGain)};

float cloudHg(float mu, float g) {
  float g2 = g * g;
  return (1.0 - g2) / pow(max(1.0 + g2 - 2.0 * g * mu, 1e-4), 1.5);
}

float cloudShafts(vec3 d, float mu) {
  vec3 a = normalize(cross(uSunDir, vec3(0.0, 1.0, 0.0)) + vec3(1e-5, 0.0, 0.0));
  vec3 b = cross(a, uSunDir);
  float ang = atan(dot(d, b), dot(d, a));
  float r = 0.5 + 0.5 * (0.55 * sin(ang * 7.0 + 1.3) + 0.30 * sin(ang * 13.0 + 4.1)
                       + 0.15 * sin(ang * 29.0 + 0.7));
  float away = max(1.0 - mu, 0.0);
  return smoothstep(0.50, 0.80, r) * exp(-away * 7.0) * (1.0 - exp(-away * 260.0)) * step(0.0, mu);
}

// Analytic sky: azure zenith, cerulean mid band, warm horizon haze and mist,
// Mie aureole, optional shafts and a crisp sun disk (linear HDR).
vec3 cloudSkyGradient(vec3 d, float mu) {
  float y = max(d.y, 0.0);
  vec3 col = mix(uCloudHorizon, uCloudZenith, pow(y, 0.52));
  float b = (asin(min(y, 1.0)) - 0.40) / 0.25;
  col = mix(col, uCloudMid, 0.5 * exp(-b * b));
  col += uCloudHaze * (0.20 * exp(-y * 34.0));
  col = mix(col, uCloudHaze, uCloudLook.z * exp(-y * 60.0));
  col += uCloudSunGlow * (0.009 * cloudHg(mu, 0.80) + 0.5 * exp((mu - 1.0) * 1600.0));
  if (uCloudLook.y > 0.0) col += uCloudSunGlow * (cloudShafts(d, mu) * uCloudLook.y);
  float ang = length(d - uSunDir);
  col += uCloudSunGlow * (uCloudLook.w * (1.0 - smoothstep(0.0038, 0.0072, ang)));
  return col;
}

vec4 cloudLayerFetch(int i, vec2 uv) {
  if (i == 0) return textureLod(uCloudLayer0, uv, 0.0);
  if (i == 1) return textureLod(uCloudLayer1, uv, 0.0);
  if (i == 2) return textureLod(uCloudLayer2, uv, 0.0);
  return textureLod(uCloudLayer3, uv, 0.0);
}

// u wraps through REPEAT. Directly behind the viewer the azimuth wraps by 2 pi,
// which is not a whole number of periods, so the two candidates cross-blend there.
vec4 cloudLayerSample(int i, float az, float el) {
  float el0 = CLOUD_LAYER_EL0[i];
  float v = (el - el0) / (CLOUD_LAYER_EL1[i] - el0);
  if (v <= 0.0 || v >= 1.0) return vec4(0.0);
  float period = CLOUD_LAYER_PERIOD[i];
  float u = fract(az / period + 0.5 + uLayerShift[i]);
  vec4 s = cloudLayerFetch(i, vec2(u, v));
  float back = abs(az) - 2.93;
  if (back > 0.0) {
    vec4 s2 = cloudLayerFetch(i, vec2(fract(u - sign(az) * (6.2831853 / period)), v));
    s = mix(s, s2, 0.5 * smoothstep(0.0, 0.2115927, back));
  }
  return s;
}

vec3 cloudShade(vec4 s, float phase, float silver, float gain) {
  float g = clamp(s.g / max(s.a, 1e-4), 0.0, 1.0);
  vec3 amb = mix(uCloudAmbBottom, uCloudAmbTop, g) * (0.62 + 0.38 * g)
           + uCloudBounce * ((1.0 - g) * (1.0 - g));
  float ph = mix(0.42, phase, gain);
  return uCloudSunColor * (s.r * (0.55 + 1.1 * ph) + s.b * (silver * gain)) + amb * s.a;
}

// Linear HDR sky radiance; .a is the combined cloud opacity.
vec4 sampleBakedSkyRGBA(vec3 dir) {
  vec3 d = dir * inversesqrt(max(dot(dir, dir), 1e-12));
  float mu = dot(d, uSunDir);
  vec3 col = cloudSkyGradient(d, mu);
  if (d.y <= -0.0299 || abs(d.y) > 0.9995) return vec4(col, 0.0);
  float el = asin(clamp(d.y, -1.0, 1.0));
  float az = atan(d.x, -d.z);
  float phase = 0.72 * cloudHg(mu, 0.72) * uCloudLook.x + 0.28 * cloudHg(mu, -0.25);
  float silver = 0.045 * uCloudLook.x * cloudHg(mu, 0.83);
  float T = 1.0;
  for (int i = 0; i < 4; ++i) {
    vec4 s = cloudLayerSample(i, az, el);
    if (s.a <= 1e-4) continue;
    col = cloudShade(s, phase, silver, CLOUD_LAYER_PHASE[i]) + (1.0 - s.a) * col;
    T *= 1.0 - s.a;
  }
  return vec4(col, 1.0 - T);
}

vec3 sampleBakedSky(vec3 dir) {
  return sampleBakedSkyRGBA(dir).rgb;
}

// Sun transmittance in [0.18, 1] at a sea-level point; each channel drifts with
// its own layer.
float sampleCloudShadow(vec2 worldXZ) {
  float r = textureLod(uCloudShadowMap, fract(worldXZ / ${glf(SHADOW_SCALES[0])} + uCloudShadowShift[0]), 0.0).r;
  float g = textureLod(uCloudShadowMap, fract(worldXZ / ${glf(SHADOW_SCALES[1])} + uCloudShadowShift[1]), 0.0).g;
  float b = textureLod(uCloudShadowMap, fract(worldXZ / ${glf(SHADOW_SCALES[2])} + uCloudShadowShift[2]), 0.0).b;
  return mix(0.18, 1.0, clamp(r * g * b, 0.0, 1.0));
}
// ---- end clouds.js ----
`;

const SNIPPET_UNIFORMS = ['uCloudLayer0', 'uCloudLayer1', 'uCloudLayer2', 'uCloudLayer3',
  'uCloudShadowMap', 'uLayerShift', 'uSunDir', 'uCloudZenith', 'uCloudMid', 'uCloudHorizon',
  'uCloudHaze', 'uCloudSunColor', 'uCloudAmbTop', 'uCloudAmbBottom', 'uCloudBounce',
  'uCloudSunGlow', 'uCloudLook', 'uCloudShadowShift'];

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

// Shared by every bake pass. Noise frequencies divide 4000 field-metres, so a
// field that spans a whole number of 4000 m cycles per layer period wraps cleanly.
const FIELD = `
precision highp float;
precision highp int;
precision highp sampler3D;
uniform sampler3D uNoise;
uniform vec2 uRes;
uniform float uScroll;
uniform vec4 uLocal;     // condensation base (m), max puff radius (m), height/radius, coverage
uniform vec4 uOptics;    // hero erosion (m), puff erosion (m), view extinction (/m), light extinction (/m)
uniform ivec3 uQuality;  // primary steps, light steps, fine detail
uniform float uPeriod;   // layer azimuth period (rad)
uniform vec2 uElRange;   // layer elevation band (rad)
uniform float uHazePerM;
uniform float uAlphaScale;
uniform float uTexelRad;
out vec4 outColor;

const float CAM_Y = 18.0;
const float INV_2R = 7.848e-8;
const float DOME_MID = 0.55;
const vec4 LOCAL_W = vec4(0.50, 0.85, 0.42, 0.20);
const float LOCAL_PUSH = 0.40 * 1.97;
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
// (sc = 0.5 doubles every dome size for the big hero towers). uScroll lets the
// billows rise in place; it never moves the cloud sideways.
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
// sliced at a fixed height, sized by a weather mask, coverage and gLocalScale.
float localSDF(vec3 pf, float fp, bool fine, float edge, out float hfrac) {
  vec3 c = pf * 0.00025;
  float F = textureLod(uNoise, vec3(c.x, 0.37, c.z), 0.0).a * 1000.0;
  float wm = textureLod(uNoise, vec3(c.x, 0.61, c.z), 2.0).b;
  float R = uLocal.y * gLocalScale * clamp((wm - 0.5) * 2.4 + uLocal.w * 1.25 - 0.18, 0.0, 1.0);
  float h = (pf.y - uLocal.x) / uLocal.z;
  float m = length(vec2(F, max(h, 0.0))) - R;
  hfrac = clamp(h / max(R, 1.0), 0.0, 1.0);
  float presence = clamp(R / 360.0, 0.0, 1.0);
  float amp = uOptics.y * presence;
  float base = uLocal.x - pf.y;
  if (m - amp * LOCAL_PUSH > edge) return max(m - amp * LOCAL_PUSH, base);
  float wisp;
  float e = billow(pf, LOCAL_W, fp, fine, 1.0, wisp);
  float d = m - amp * e * mix(0.55, 1.0, smoothstep(0.0, 0.3, hfrac)) + wisp * edge * 0.6 * presence;
  return max(d, base);
}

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
float hazeOD(float t, float dy) {
  float k = max(dy, 0.0) / 2600.0;
  float path = k * t < 1e-3 ? t : (1.0 - exp(-k * t)) / k;
  return uHazePerM * path;
}
// Rotate a direction by an azimuth angle (toward +X).
vec3 rotAz(vec3 v, float a) {
  float c = cos(a), s = sin(a);
  return vec3(v.x * c - v.z * s, v.y, v.z * c + v.x * s);
}
// Self-shadowed direct-sun factor (phase is applied live by the consumer):
// multiple-scattering floor, powder darkening and an SDF form term.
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

// Layer 1: hand-composed hero towers placed once per layer period. Each ray uses
// the copy of every hero nearest to it, and every hero is lit by the sun as seen
// from its copy nearest the forward view, so the texture wraps without a seam.
const HERO_FRAGMENT = `#version 300 es
${FIELD}
#define MAX_HEROES ${MAX_HEROES}
#define MAX_LOBES ${MAX_LOBES}
#define MAX_LOBES_PER_HERO 20
#define MAX_STEPS 96
uniform int uHeroCount;
uniform vec4 uHeroA[MAX_HEROES];   // copy-0 centre x, z, top altitude, bound radius
uniform vec4 uHeroB[MAX_HEROES];   // first lobe, lobe count, erosion (m), density
uniform vec4 uHeroC[MAX_HEROES];   // anvil altitude, radius, half thickness, enabled
uniform vec3 uHeroSun[MAX_HEROES]; // sun in the copy-0 frame
uniform vec4 uLobes[MAX_LOBES];    // x, altitude, z, radius (hero-local)
uniform vec4 uVeil;                // copy-0 xz, radius (m), strength
uniform float uVeilY;
uniform float uBank;               // painted horizon bank strength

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

// Painted distant cumulus bank hugging the horizon (2D silhouette, periodic).
vec4 horizonBank(float az, float el) {
  if (uBank <= 0.0 || el > 0.05) return vec4(0.0);
  float ang = az * (6.2831853 / uPeriod);
  float rr = 0.85 * uPeriod / 6.2831853;
  vec3 ring = vec3(cos(ang), sin(ang), 0.0);
  vec4 nA = textureLod(uNoise, ring * rr + vec3(0.5, 0.5, 0.29), 0.0);
  vec4 nB = textureLod(uNoise, ring * (rr * 3.4) + vec3(0.1, 0.4, 0.83), 0.0);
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

// Thin cirrostratus veil fanning out above the main tower (hero copy frame).
vec4 veilSheet(vec3 dir, float az, float ce) {
  if (uVeil.w <= 0.0 || dir.y < 0.025) return vec4(0.0);
  float rho = heroRho(uVeil.xy, az);
  vec2 dH = vec2(sin(az - rho) * ce, -cos(az - rho) * ce);
  float tv = (uVeilY - CAM_Y) / dir.y;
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
    if (dir.y > 1e-4) t1 = min(t1, (ha.z - CAM_Y) / dir.y);
    if (t1 <= t0) continue;
    tIn[i] = t0;
    tOut[i] = t1;
    tStart = min(tStart, t0);
    tStop = max(tStop, t1);
  }

  vec4 acc = vec4(0.0);
  float T = 1.0;
  vec3 N = vec3(0.0, 1.0, 0.0);
  bool haveN = false;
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
      if (!haveN && dens > 0.18) {
        N = heroNormal(src, lp, fp, edge);
        haveN = true;
        rimF = pow(1.0 - clamp(dot(N, -dH), 0.0, 1.0), 2.0);
      }
      float od = heroLight(src, lp, sH, fp);
      float sunT = sunTerm(od, dot(dH, sH), dot(N, sH));
      float g = clamp(0.62 * smoothstep(0.0, 0.8, hfrac) + 0.38 * (0.5 + 0.5 * N.y), 0.0, 1.0);
      float rim = clamp(rimF * 0.85 + (1.0 - dens) * 0.45, 0.0, 1.0);
      vec4 S = vec4(sunT, g, rim, 1.0) * exp(-hazeOD(t, dir.y));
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
  // Step budget ran out inside a cloud: close it with its last shading instead
  // of leaving see-through speckle in thick towers and anvils.
  if (inCloud && T > 0.015 && t <= tStop) {
    acc += T * lastS;
    T = 0.0;
  }
  vec4 o = (acc + T * bg) * (uAlphaScale * topFade());
  outColor = clamp(o, 0.0, 1.0);
}`;

// Layers 2 and 3: cumulus puffs on concentric rings. Each ring maps azimuth to a
// whole number of 4 km field cycles per layer period (isometric at its centre
// radius), so puffs keep their shape and the texture wraps exactly.
const PUFF_FRAGMENT = `#version 300 es
${FIELD}
#define MAX_STEPS 96
#define MAX_RINGS 3
uniform vec4 uRings[MAX_RINGS];  // r min (m), r max (m), field cycles per period, edge fade (m)
uniform int uRingCount;
uniform vec4 uField;   // field scale (field m per m), x seed (field m), z seed (field m), mask slice
uniform vec3 uSunW;    // world sun
uniform float uTheta;  // layer rotation while this bake is on screen
uniform float uSunScale; // direct-sun gain for this layer (small near puffs stay tonal)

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

// sF: field units per metre along the sun; st and od stay in metres.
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

  // Sun for the copy of this column nearest the forward view; columns near the
  // half-period line blend both neighbouring copies, so the bake has no seam.
  float sp = (az + uTheta) / uPeriod;
  float kA = -floor(sp + 0.5);
  float fr = sp + kA;
  float wB = 0.5 * smoothstep(0.40, 0.5, abs(fr));
  float kB = kA - (fr >= 0.0 ? 1.0 : -1.0);
  vec3 sunA = rotAz(uSunW, -(uTheta + kA * uPeriod));
  vec3 sunB = rotAz(uSunW, -(uTheta + kB * uPeriod));
  // Local basis (azimuth, up, radial) of this column.
  vec3 tang = vec3(cos(az), 0.0, sin(az));
  vec3 radl = vec3(sin(az), 0.0, -cos(az));
  vec3 sLA = vec3(dot(sunA, tang), sunA.y, dot(sunA, radl));
  vec3 sLB = vec3(dot(sunB, tang), sunB.y, dot(sunB, radl));
  vec3 vL = vec3(0.0, dir.y, ce);
  float muA = dot(dir, sunA), muB = dot(dir, sunB);

  float rEnd = uRings[0].y;
  for (int j = 1; j < MAX_RINGS; ++j) if (j < uRingCount) rEnd = uRings[j].y;
  float slabTop = uLocal.x + (uLocal.y * uLocal.z + uOptics.y * 0.6) / fs;
  float tIn = max(tAtAltitude(uLocal.x - 20.0, dir.y), uRings[0].x / ce);
  float tOut = min(tAtAltitude(slabTop, dir.y), rEnd / ce);

  vec4 acc = vec4(0.0);
  float T = 1.0;
  vec3 N = vec3(0.0, 1.0, 0.0);
  bool haveN = false;
  float rimF = 0.0;
  bool fine = uQuality.z > 0;
  float t = tIn;
  float run = 0.0;
  vec4 lastS = vec4(0.0);
  bool inCloud = false;
  for (int it = 0; it < MAX_STEPS; ++it) {
    if (it >= uQuality.x || t > tOut || T < 0.015) break;
    float fp = max(5.0, t * uTexelRad);
    float edge = max(28.0, fp * 1.3);
    float y = altitudeAt(t, dir.y);
    float rh = t * ce;
    int ring = -1;
    float nextR = 1e9;
    vec4 R = vec4(0.0);
    for (int j = 0; j < MAX_RINGS; ++j) {
      if (j >= uRingCount) break;
      vec4 Rj = uRings[j];
      if (rh < Rj.x) nextR = min(nextR, Rj.x);
      else if (rh <= Rj.y && ring < 0) { ring = j; R = Rj; }
    }
    if (ring < 0) {
      run = 0.0;
      inCloud = false;
      if (nextR > 1e8) break;
      t = max(t + 8.0, nextR / ce);
      continue;
    }
    float xPer = R.z * 4000.0 / uPeriod;      // field m per radian of azimuth
    float axz = xPer / rh;                     // field m per metre along the azimuth
    float wr = smoothstep(R.x, R.x + R.w, rh) * (1.0 - smoothstep(R.y - R.w, R.y, rh));
    // Period-locked warps and masks break up the 4 km repetition along the ring.
    float jit = (textureLod(uNoise, vec3(az / uPeriod * 3.0 + 0.11, uField.w + 0.21, rh / 20000.0), 1.0).b - 0.5) * 2600.0;
    float big = textureLod(uNoise, vec3(az / uPeriod * 2.0 + 0.37, uField.w, rh / 30000.0), 1.0).b;
    gLocalScale = wr * mix(1.0, smoothstep(0.36, 0.62, big), 0.8);
    vec3 pf = vec3(az * xPer + jit + uField.y, uLocal.x + (y - uLocal.x) * fs, rh * fs + uField.z);
    float edgeF = edge * fs;
    float hf;
    float d = localSDF(pf, fp * fs, fine, edgeF, hf);
    float dens = clamp(-d / edgeF, 0.0, 1.0);
    if (dens > 0.003) {
      float ds = clamp(edge * 0.7 + run * 0.2, 18.0 / fs, 420.0 / fs);
      vec3 ax = vec3(axz, fs, fs);
      if (!haveN && dens > 0.18) {
        N = normalize(localNormalF(pf, fp * fs, edgeF) * ax);
        haveN = true;
        rimF = pow(1.0 - clamp(dot(N, -vL), 0.0, 1.0), 2.0);
      }
      float sunT = sunTerm(localLightF(pf, sLA * ax, fp, fs), muA, dot(N, sLA));
      if (wB > 0.0) {
        float sunTB = sunTerm(localLightF(pf, sLB * ax, fp, fs), muB, dot(N, sLB));
        sunT = mix(sunT, sunTB, wB);
      }
      float g = clamp(0.62 * smoothstep(0.0, 0.8, hf) + 0.38 * (0.5 + 0.5 * N.y), 0.0, 1.0);
      float rim = clamp(rimF * 0.85 + (1.0 - dens) * 0.45, 0.0, 1.0);
      vec4 S = vec4(sunT, g, rim, 1.0) * exp(-hazeOD(t, dir.y));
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
      t += max(d / max(axz, fs) * 0.6, max(fp * 0.5, 8.0));
    }
  }
  if (inCloud && T > 0.015 && t <= tOut) {
    acc += T * lastS;
    T = 0.0;
  }
  acc.r *= uSunScale;
  outColor = clamp(acc * (uAlphaScale * topFade()), 0.0, 1.0);
}`;

// Layer 0: high cirrus brush strokes on a 9.4 km plane, period-locked in azimuth.
// Shading is sun-independent (the consumer adds the phase live).
const CIRRUS_FRAGMENT = `#version 300 es
${FIELD}
uniform vec4 uCirrus;  // amount, x seed, z seed, unused

void main() {
  vec2 uv = gl_FragCoord.xy / uRes;
  float az = (uv.x - 0.5) * uPeriod;
  float el = mix(uElRange.x, uElRange.y, uv.y);
  float sy = sin(el);
  if (sy < 0.02) { outColor = vec4(0.0); return; }
  float t = (9400.0 - CAM_Y) / sy;
  float r = t * cos(el);
  float X = az / uPeriod;
  float lod = clamp(log2(t * uTexelRad / 120.0), 0.0, 5.0);
  float shear = r / 9000.0;
  float n1 = textureLod(uNoise, vec3(X * 3.0 + shear * 0.35 + uCirrus.y, 0.23, r / 7000.0 + uCirrus.z), lod).b;
  float n2 = textureLod(uNoise, vec3(X * 12.0 + shear * 1.4, 0.57, r / 1750.0), lod + 0.5).b;
  float strands = n1 * 0.62 + n2 * 0.38;
  float field = textureLod(uNoise, vec3(X + 0.3, 0.41, r / 60000.0), 2.0).b;
  float a = smoothstep(0.55, 0.82, strands) * smoothstep(0.44, 0.62, field) * uCirrus.x;
  a = clamp(a * smoothstep(0.025, 0.16, sy), 0.0, 0.8) * uAlphaScale * topFade();
  outColor = vec4(0.30, 0.88, 0.45, 1.0) * a;
}`;

// Periodic top-down sun transmittance: R hero cells (12 km tile), G mid puffs
// (4 km tile), B near puffs (2 km tile), each projected along the sun.
const SHADOW_FRAGMENT = `#version 300 es
${FIELD}
uniform vec3 uSunW;
uniform vec4 uShadowK;  // hero shadow strength, mid extinction (/m), near extinction (/m), unused
uniform vec4 uSeedG;    // field seed x, z, field scale, unused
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
  // Below ~28 degrees the slant is capped so low suns keep bold, readable patches.
  float sy = max(s.y, 0.47);
  float run = sqrt(max(1.0 - sy * sy, 0.0)) / sy;
  float w = textureLod(uNoise, vec3(uv.x, 0.19, uv.y), 1.0).a;
  float fine = textureLod(uNoise, vec3(uv.x * 4.0, 0.47, uv.y * 4.0), 0.0).b;
  float m = textureLod(uNoise, vec3(uv.x, 0.71, uv.y), 2.0).b;
  float blob = smoothstep(0.50, 0.22, w + (fine - 0.5) * 0.30) * smoothstep(0.40, 0.60, m);
  float tR = 1.0 - 0.80 * blob * uShadowK.x;
  float tG = exp(-slabDepth(uv * 4000.0, uSeedG, sdir, run, sy) * uShadowK.y);
  float tB = exp(-slabDepth(uv * 4000.0, uSeedB, sdir, run, sy) * uShadowK.z);
  outColor = vec4(tR, tG, tB, 1.0);
}`;

// Morph cross-fade at the exact same texel (no lateral offset).
const MIX_FRAGMENT = `#version 300 es
precision highp float;
uniform sampler2D uA;
uniform sampler2D uB;
uniform float uMix;
out vec4 outColor;
void main() {
  ivec2 p = ivec2(gl_FragCoord.xy);
  outColor = mix(texelFetch(uA, p, 0), texelFetch(uB, p, 0), uMix);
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

// Hero azimuths are in the hero layer's frame, inside its 180 deg period.
const PRESET_DATA = {
  // 맑은 여름 적란운 — cobalt zenith, ivory crowns, periwinkle shade, indigo bellies.
  summer: {
    label: 'Summer Cumulonimbus',
    sunElev: 50, sunAz: -52, windSpeed: 7, windAngle: 62, coverage: 0.30, base: 1200,
    puffRadius: 700, aspect: 0.95, heroAmp: 900, localAmp: 420,
    viewSigma: 0.016, lightSigma: 0.0045, shadowSigma: 0.0048, hazePerM: 1 / 52000,
    zenith: [0.010, 0.072, 0.42], mid: [0.040, 0.245, 0.86], horizon: [0.52, 0.76, 0.98],
    haze: [0.58, 0.79, 1.00],
    cloudSun: [2.55, 2.40, 2.12], ambTop: [0.40, 0.55, 1.00], ambBottom: [0.15, 0.17, 0.46],
    bounce: [0.05, 0.15, 0.30], sunGlow: [1.6, 1.5, 1.3], sunDisk: 26,
    silver: 1.0, shafts: 0.0, cirrus: 0.50, bank: 0.85, mist: 0.18, veil: 0.30, nearSun: 0.85,
    sunColor: [5.6, 5.3, 4.8], ambientSky: [0.34, 0.50, 0.88],
    seaDeep: [0.004, 0.045, 0.10], seaShallow: [0.02, 0.20, 0.27],
    heroes: [
      { t: NYUDO, az: 20, dist: 15500, sx: 1.12, sy: 1.08, amp: 950, veil: true },
      { t: CONGESTUS, az: -28, dist: 12500, sx: 1.15, sy: 1.1, amp: 600 },
      { t: TOWER, az: -50, dist: 30000, amp: 700 },
      { t: CUMULUS, az: 48, dist: 17000, sx: 1.4, amp: 450 },
      { t: CUMULUS_B, az: -8, dist: 34000, sx: 1.6, sy: 1.1, amp: 450 },
      { t: TOWER, az: 78, dist: 26000, sx: 0.95, sy: 0.9, mirror: true, amp: 650 },
    ],
  },
  // 노을 석양 뭉게구름 — indigo zenith, rose mid-sky, amber horizon, gold rims, plum shade.
  sunset: {
    label: 'Golden Sunset',
    sunElev: 7, sunAz: -14, windSpeed: 5, windAngle: 70, coverage: 0.30, base: 1300,
    puffRadius: 680, aspect: 0.95, heroAmp: 850, localAmp: 400,
    viewSigma: 0.016, lightSigma: 0.0045, shadowSigma: 0.0048, hazePerM: 1 / 40000,
    zenith: [0.022, 0.030, 0.12], mid: [0.32, 0.11, 0.24], horizon: [1.35, 0.56, 0.22],
    haze: [1.10, 0.54, 0.28],
    cloudSun: [3.1, 1.45, 0.48], ambTop: [0.34, 0.22, 0.48], ambBottom: [0.19, 0.10, 0.27],
    bounce: [0.15, 0.12, 0.20], sunGlow: [2.6, 1.3, 0.45], sunDisk: 22,
    silver: 1.25, shafts: 0.16, cirrus: 0.60, bank: 1.0, mist: 0.28, veil: 0.22, nearSun: 0.42,
    sunColor: [7.4, 3.6, 1.4], ambientSky: [0.36, 0.26, 0.42],
    seaDeep: [0.012, 0.016, 0.045], seaShallow: [0.09, 0.07, 0.10],
    heroes: [
      { t: NYUDO, az: 22, dist: 20000, sx: 1.2, sy: 0.92, amp: 900, veil: true },
      { t: CONGESTUS, az: -32, dist: 19000, amp: 560 },
      { t: TOWER, az: 48, dist: 40000, sy: 0.85, amp: 650 },
      { t: CUMULUS_B, az: -3, dist: 36000, sx: 1.5, amp: 450 },
      { t: CUMULUS, az: -52, dist: 30000, sx: 1.3, amp: 450 },
      { t: CONGESTUS, az: 80, dist: 26000, mirror: true, amp: 520 },
    ],
  },
  // 청량한 오후 산들바람 — bright cerulean with buoyant cotton cumulus sailing by.
  breeze: {
    label: 'Crisp Breeze',
    sunElev: 58, sunAz: 128, windSpeed: 13, windAngle: 75, coverage: 0.52, base: 1100,
    puffRadius: 640, aspect: 1.0, heroAmp: 600, localAmp: 400,
    viewSigma: 0.016, lightSigma: 0.0045, shadowSigma: 0.0048, hazePerM: 1 / 56000,
    zenith: [0.020, 0.13, 0.56], mid: [0.07, 0.36, 0.95], horizon: [0.60, 0.84, 1.02],
    haze: [0.64, 0.84, 1.02],
    cloudSun: [2.6, 2.55, 2.42], ambTop: [0.48, 0.62, 1.0], ambBottom: [0.22, 0.28, 0.56],
    bounce: [0.07, 0.16, 0.30], sunGlow: [1.5, 1.45, 1.35], sunDisk: 26,
    silver: 0.9, shafts: 0.0, cirrus: 0.35, bank: 0.6, mist: 0.14, veil: 0.0, nearSun: 1.0,
    sunColor: [5.8, 5.6, 5.2], ambientSky: [0.40, 0.58, 0.92],
    seaDeep: [0.004, 0.055, 0.12], seaShallow: [0.02, 0.24, 0.30],
    heroes: [
      { t: CUMULUS, az: -30, dist: 13000, sx: 1.25, sy: 1.1, amp: 420 },
      { t: CUMULUS_B, az: 6, dist: 21000, sx: 1.3, amp: 420 },
      { t: CUMULUS, az: 30, dist: 11000, mirror: true, amp: 380 },
      { t: CUMULUS_B, az: -10, dist: 33000, sx: 1.4, mirror: true, amp: 420 },
      { t: CONGESTUS, az: 50, dist: 28000, sx: 0.9, sy: 0.85, amp: 480 },
      { t: CUMULUS, az: -52, dist: 24000, amp: 400 },
      { t: CUMULUS, az: 78, dist: 19000, sx: 1.2, mirror: true, amp: 400 },
    ],
  },
  // 소나기 전 드라마틱 먹구름 — towering anvil, silver peaks, slate bellies, sun shafts.
  storm: {
    label: 'Brooding Storm',
    sunElev: 28, sunAz: -30, windSpeed: 16, windAngle: 40, coverage: 0.40, base: 950,
    puffRadius: 760, aspect: 1.05, heroAmp: 1100, localAmp: 440,
    viewSigma: 0.018, lightSigma: 0.0068, shadowSigma: 0.0052, hazePerM: 1 / 30000,
    zenith: [0.026, 0.042, 0.130], mid: [0.08, 0.13, 0.27], horizon: [0.36, 0.43, 0.56],
    haze: [0.33, 0.40, 0.53],
    cloudSun: [1.50, 1.49, 1.50], ambTop: [0.18, 0.24, 0.43], ambBottom: [0.035, 0.050, 0.15],
    bounce: [0.03, 0.05, 0.11], sunGlow: [1.6, 1.52, 1.45], sunDisk: 18,
    silver: 0.75, shafts: 0.2, cirrus: 0.20, bank: 1.0, mist: 0.32, veil: 0.0, nearSun: 0.38,
    sunColor: [4.8, 4.6, 4.3], ambientSky: [0.18, 0.23, 0.38],
    seaDeep: [0.005, 0.016, 0.03], seaShallow: [0.025, 0.06, 0.075],
    heroes: [
      { t: NYUDO, az: 8, dist: 24000, sx: 1.35, sy: 1.2, amp: 1100,
        anvil: { y: 10.2, r: 10.5, half: 1.1 } },
      { t: CONGESTUS, az: -33, dist: 10500, sx: 1.1, sy: 1.25, amp: 600 },
      { t: TOWER, az: -52, dist: 36000, amp: 700 },
      { t: CUMULUS_B, az: 42, dist: 22000, sx: 1.5, amp: 480 },
      { t: CONGESTUS, az: 76, dist: 18000, sx: 1.2, mirror: true, amp: 650 },
    ],
  },
};
const PRESET_ALIASES = {
  golden: 'sunset', 'golden-hour': 'sunset', 'sunset-swell': 'sunset', 'clear-noon': 'summer',
  'moonlit-sea': 'storm',
};

export const CLOUD_PRESETS = Object.fromEntries(Object.entries(PRESET_DATA).map(([id, P]) => [id, {
  id, label: P.label, sunElevationDeg: P.sunElev, sunAzimuthDeg: P.sunAz, windSpeed: P.windSpeed,
  windAngleDeg: P.windAngle, coverage: P.coverage, cloudBaseM: P.base,
}]));

// Puff rings (layers 2 and 3): [r min, r max, isometric centre radius, edge fade] in m.
const PUFF_LAYERS = {
  2: { fs: 1, seed: [0, 0], slice: 0.83, cov: 1.05,
    rings: [[5600, 10500, 8000, 1500], [11000, 17500, 14000, 1800], [18000, 26000, 21500, 2200]] },
  3: { fs: 2, seed: [1700, 2900], slice: 0.29, cov: 0.72,
    rings: [[1600, 3500, 2500, 700], [3800, 6400, 5000, 1000]] },
};
for (const [index, cfg] of Object.entries(PUFF_LAYERS)) {
  const P = LAYERS[index].period;
  cfg.ringData = new Float32Array(12);
  cfg.rings.forEach(([r0, r1, rc, fade], j) => {
    const cycles = Math.max(1, Math.round(cfg.fs * rc * P / 4000));
    cfg.ringData.set([r0, r1, cycles, fade], j * 4);
  });
}

const QUALITY = { lite: [56, 5, 1], balanced: [72, 7, 1], high: [88, 8, 1] };
const QUALITY_ALIASES = { low: 'lite', medium: 'balanced', ultra: 'high' };
const PREVIEW_QUALITY = [30, 3, 0];
const MORPH_MODES = ['slow', 'normal', 'off'];
const TILE_W = 128;
const TILE_H = 64;
const SHADOW_UNIT = 4;
const BURST_TILES = 12;
const BURST_ORDER = [1, 2, 3, 0, SHADOW_UNIT];
const ROUND_ROBIN = [1, SHADOW_UNIT, 2, 0, 3];
const MORPH_FADE = { slow: 2.4, normal: 1.2, off: 1.2 };
const BURST_FADE = 0.3;
const SWEEP_REF_M = 1000;      // m: lateral wind -> layer angular speed
const RISE_SPEED = 5.0;        // m/s: in-place billow churn
const SUN_REBAKE_RAD = 4 * DEG;
const STATS_WINDOW = 180;

const clamp = (x, lo, hi) => Math.max(lo, Math.min(hi, x));
const finite = (x, fallback) => (Number.isFinite(x) ? x : fallback);
const mod = (x, m) => ((x % m) + m) % m;
const lerp = (a, b, t) => a + (b - a) * t;
const smoothstep = (e0, e1, x) => {
  const t = clamp((x - e0) / (e1 - e0), 0, 1);
  return t * t * (3 - 2 * t);
};
const now = () => (typeof performance !== 'undefined' ? performance.now() : Date.now());
const rotAz = (v, a) => {
  const c = Math.cos(a), s = Math.sin(a);
  return [v[0] * c - v[2] * s, v[1], v[2] * c + v[0] * s];
};

export function computeSunDirection(elevationDeg, azimuthDeg) {
  const el = finite(Number(elevationDeg), 45) * DEG;
  const az = finite(Number(azimuthDeg), 0) * DEG;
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

// Live palette grading: lowering the sun warms and dims a preset toward the
// sunset grade, raising it cools a warm preset toward the clear-day grade.
const GRADE_KEYS = ['zenith', 'mid', 'horizon', 'haze', 'cloudSun', 'ambTop', 'ambBottom',
  'bounce', 'sunGlow', 'sunColor', 'ambientSky', 'seaDeep', 'seaShallow'];
const warmth = (e) => smoothstep(30, 3, e);
const daylight = (e) => lerp(0.08, 1, smoothstep(-7, 5, e));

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
  return out;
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
    throw new Error('clouds.js: RGBA8 render target is incomplete');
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

function angleBetween(a, b) {
  const d = a[0] * b[0] + a[1] * b[1] + a[2] * b[2];
  return Math.acos(clamp(d, -1, 1));
}

// ---------------------------------------------------------------------------
// Baker
// ---------------------------------------------------------------------------

/**
 * createCloudBaker(gl, options) -> { setParams, stepBake, bindSamplers, getDebugInfo,
 *   getSunDirection, getPaletteColors, dispose }
 *
 * setParams({ preset, sunElevationDeg, sunAzimuthDeg, windSpeed, windAngleDeg,
 *   coverage (0..1), cloudBaseM, quality: 'lite'|'balanced'|'high',
 *   morphTickMode: 'slow'|'normal'|'off' }). Selecting a preset also resets the
 *   sun, wind, coverage and base to that preset unless the same call overrides them.
 * stepBake(dtSec, nowSec) once per frame: advances the four layer sweeps and the
 *   shadow drift, then bakes. Frame 0 (and every preset switch) paints a low-step
 *   preview of every layer, then a burst of BURST_TILES tiles per frame brings all
 *   layers to full quality. Afterwards 'slow' bakes one 128x64 tile every third
 *   frame (round robin over the layers and the shadow map), 'normal' one per
 *   frame and 'off' nothing. A sun move over 4 degrees, or a coverage, base or
 *   quality edit, re-bakes in a short burst. All touched GL state is restored.
 * bindSamplers(gl, program, firstTextureUnit) binds layers 0..3 and the shadow map
 *   to units first..first+4, uploads every CLOUD_GLSL_SAMPLERS uniform, returns 5.
 */
export function createCloudBaker(gl, options = {}) {
  if (!gl || typeof gl.texStorage3D !== 'function') {
    throw new Error('clouds.js requires a WebGL2 context');
  }
  let res = null;
  let contextDirty = false;
  let disposed = false;
  let cold = true;
  let ready = false;
  const locCache = new WeakMap();

  const params = {
    preset: 'summer', sunElevationDeg: 50, sunAzimuthDeg: -52, windSpeed: 7, windAngleDeg: 62,
    coverage: 0.30, cloudBaseM: 1200, quality: 'balanced', morphTickMode: 'slow',
  };
  let presetChanged = true;
  let sunW = computeSunDirection(params.sunElevationDeg, params.sunAzimuthDeg);
  let palette = null;

  // Simulation clocks (float64 on the CPU; wrapped before upload).
  const theta = [0, 0, 0, 0];          // layer rotation (rad), mod period
  const omega = [0, 0, 0, 0];          // layer angular speed (rad/s)
  const shadowShift = [[0, 0], [0, 0], [0, 0]];
  let evo = 0;
  let lastNow = null;
  let frameDt = 1 / 60;

  // Bake scheduling and stats.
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
    // Objects from a lost (or lost-and-restored) context are already invalid.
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
      for (const [key, src] of [['hero', HERO_FRAGMENT], ['puff', PUFF_FRAGMENT],
        ['cirrus', CIRRUS_FRAGMENT], ['shadow', SHADOW_FRAGMENT], ['mix', MIX_FRAGMENT]]) {
        made[key] = makeProgram(gl, src, key);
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

  // ---- parameters -------------------------------------------------------

  const num = (v) => (v === null || v === undefined || v === '' ? null
    : (Number.isFinite(Number(v)) ? Number(v) : null));

  function resolvePresetId(name) {
    if (typeof name !== 'string') return null;
    const key = name.trim().toLowerCase();
    if (PRESET_DATA[key]) return key;
    return PRESET_ALIASES[key] || null;
  }

  function setParams(partial) {
    if (!partial || typeof partial !== 'object') return;
    const p = partial;
    const id = resolvePresetId(p.preset);
    if (id && id !== params.preset) {
      const P = PRESET_DATA[id];
      Object.assign(params, {
        preset: id, sunElevationDeg: P.sunElev, sunAzimuthDeg: P.sunAz, windSpeed: P.windSpeed,
        windAngleDeg: P.windAngle, coverage: P.coverage, cloudBaseM: P.base,
      });
      presetChanged = true;
    }
    let el = num(p.sunElevationDeg), az = num(p.sunAzimuthDeg);
    // Unit-less fallbacks: radians unless the value only makes sense in degrees.
    if (el === null && num(p.sunElevation) !== null) {
      const v = num(p.sunElevation);
      el = Math.abs(v) <= Math.PI / 2 + 0.01 ? v / DEG : v;
    }
    if (az === null && num(p.sunAzimuth) !== null) {
      const v = num(p.sunAzimuth);
      az = Math.abs(v) <= TAU + 0.01 ? v / DEG : v;
    }
    const sd = p.sunDir;
    if (el === null && az === null && sd && [0, 1, 2].every(i => Number.isFinite(sd[i]))) {
      const l = Math.hypot(sd[0], sd[1], sd[2]);
      if (l > 1e-6) {
        el = Math.asin(clamp(sd[1] / l, -1, 1)) / DEG;
        az = Math.atan2(sd[0], -sd[2]) / DEG;
      }
    }
    if (el !== null) params.sunElevationDeg = clamp(el, -10, 90);
    if (az !== null) params.sunAzimuthDeg = mod(az + 180, 360) - 180;
    const ws = num(p.windSpeed);
    if (ws !== null) params.windSpeed = clamp(ws, 0, 60);
    let wa = num(p.windAngleDeg);
    if (wa === null && num(p.windAngle) !== null) {
      const v = num(p.windAngle);
      wa = Math.abs(v) <= TAU + 0.01 ? v / DEG : v;
    }
    if (wa !== null) params.windAngleDeg = mod(wa + 180, 360) - 180;
    let cov = num(p.coverage ?? p.cloudCoverage);
    if (cov !== null) {
      if (cov > 1.001) cov /= 100;
      params.coverage = clamp(cov, 0, 1);
    }
    const base = num(p.cloudBaseM ?? p.cloudHeight);
    if (base !== null && base > 0) params.cloudBaseM = clamp(base, 500, 3000);
    if (typeof p.quality === 'string') {
      const q = p.quality.toLowerCase();
      const name = QUALITY[q] ? q : QUALITY_ALIASES[q];
      if (name) params.quality = name;
    }
    if (typeof p.morphTickMode === 'string' && MORPH_MODES.includes(p.morphTickMode)) {
      params.morphTickMode = p.morphTickMode;
    }
    sunW = computeSunDirection(params.sunElevationDeg, params.sunAzimuthDeg);
    palette = null;
    updateOmega();
  }

  function updateOmega() {
    const lateral = params.windSpeed * Math.sin(params.windAngleDeg * DEG);
    for (let i = 0; i < LAYER_COUNT; i++) omega[i] = lateral * LAYERS[i].sweep / SWEEP_REF_M;
  }

  function currentPalette() {
    if (!palette) palette = gradePalette(PRESET_DATA[params.preset], params.sunElevationDeg);
    return palette;
  }

  setParams(options);
  updateOmega();

  // ---- clocks -----------------------------------------------------------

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
    for (let i = 0; i < LAYER_COUNT; i++) theta[i] = mod(theta[i] + omega[i] * dt, LAYERS[i].period);
    const wa = params.windAngleDeg * DEG;
    const wx = Math.sin(wa) * params.windSpeed, wz = -Math.cos(wa) * params.windSpeed;
    for (let c = 0; c < 3; c++) {
      const k = SHADOW_FACTORS[c] * dt / SHADOW_SCALES[c];
      shadowShift[c][0] = mod(shadowShift[c][0] - wx * k, 1);
      shadowShift[c][1] = mod(shadowShift[c][1] - wz * k, 1);
    }
    evo = mod(evo + dt, 1e6);
  }

  const layerShift = (i) => mod(-theta[i] / LAYERS[i].period, 1);

  // ---- bake passes ------------------------------------------------------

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
      // Each hero is lit by the sun as seen from its copy nearest the forward view.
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
    const q = QUALITY[params.quality];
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
      // Mid-fade: the current blend (D) becomes the outgoing image.
      [unit.A, unit.B, unit.S, unit.D] = [unit.D, unit.S, unit.A, unit.B];
    } else {
      [unit.A, unit.B, unit.S] = [unit.B, unit.S, unit.A];
    }
    unit.snap = unit.stage.snap;
    unit.stage = null;
    unit.fade = 0;
    unit.fadeDur = dur;
  }

  // Cold start / preset switch: a full low-step preview straight into the
  // displayed slot of every layer, so the sky is never blank.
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
      // A running burst finishes first; the next frame re-checks against its result.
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
    const started = now();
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
    bakeMs = now() - started;
  }

  // ---- consumer binding --------------------------------------------------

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
    for (const [name, value] of [
      ['uCloudZenith', pal.zenith], ['uCloudMid', pal.mid], ['uCloudHorizon', pal.horizon],
      ['uCloudHaze', pal.haze], ['uCloudSunColor', pal.cloudSun], ['uCloudAmbTop', pal.ambTop],
      ['uCloudAmbBottom', pal.ambBottom], ['uCloudBounce', pal.bounce], ['uCloudSunGlow', pal.sunGlow],
    ]) if (loc[name] != null) g.uniform3fv(loc[name], value);
    if (loc.uCloudLook != null) g.uniform4f(loc.uCloudLook, P.silver, P.shafts, P.mist, pal.sunDisk);
    if (loc.uCloudShadowShift != null) {
      g.uniform2fv(loc.uCloudShadowShift, new Float32Array([
        shadowShift[0][0], shadowShift[0][1], shadowShift[1][0], shadowShift[1][1],
        shadowShift[2][0], shadowShift[2][1]]));
    }
    return 5;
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
      skySize: [CLOUD_TEX_WIDTH, CLOUD_TEX_HEIGHT],
      shadowSize: SHADOW_TEX_SIZE,
      // Extras for tooling.
      preset: params.preset,
      compositePxThisFrame,
      fading: res ? res.units.map(u => u.fade < 1) : [],
      layerSizes: LAYERS.map(L => [L.w, L.h]),
      layerPeriodsDeg: LAYERS.map(L => L.periodDeg),
      layerAngularSpeeds: omega.slice(),
      shadowShifts: shadowShift.map(s => s.slice()),
      bakeMs,
    };
  }

  function getSunDirection() {
    return sunW.slice();
  }

  function getPaletteColors() {
    const pal = currentPalette();
    return {
      zenith: pal.zenith.slice(), horizon: pal.horizon.slice(), sunColor: pal.sunColor.slice(),
      ambientColor: pal.ambientSky.slice(), fogColor: pal.haze.slice(),
      seaDeep: pal.seaDeep.slice(), seaShallow: pal.seaShallow.slice(),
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

  return { setParams, stepBake, bindSamplers, getDebugInfo, getSunDirection, getPaletteColors, dispose };
}
