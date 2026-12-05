// Ground-agnostic Sky & Cloud Base GLSL contract and internal bake shaders.
// Generalized from ocean-terrace-v3-layered/clouds.js: removes terrace/sea coupling,
// exposes unified environment uniforms (uSunDir, uWindVec, uGroundFog, uSkyTint, uHaze,
// uStyleWeights), and adds 0ms uniform-driven style grading (realistic / dramatic / painterly).

export const CLOUD_TEX_WIDTH = 2048;
export const CLOUD_TEX_HEIGHT = 512;
export const SHADOW_TEX_SIZE = 256;
export const SHADOW_EXTENT_M = 4000;
export const LAYER_COUNT = 4;
export const MAX_HEROES = 8;
export const MAX_LOBES = 64;
export const NOISE_SIZE = 64;

const DEG = Math.PI / 180;

export interface SkyLayer { name: string; w: number; h: number; periodDeg: number; el: [number, number]; sweep: number; phaseGain: number; texelRad: number; period: number }

export const LAYERS = [
  { name: 'cirrus', w: 1024, h: 256, periodDeg: 240, el: [0.0, 1.32], sweep: 0.14, phaseGain: 0.45, texelRad: 0.0040 },
  { name: 'hero', w: 2048, h: 512, periodDeg: 240, el: [-0.035, 0.88], sweep: 0.32, phaseGain: 1.0, texelRad: 0.0017 },
  { name: 'bank', w: 2048, h: 512, periodDeg: 240, el: [-0.03, 0.82], sweep: 0.72, phaseGain: 1.0, texelRad: 0.0017 },
  { name: 'near', w: 1024, h: 256, periodDeg: 240, el: [-0.03, 0.98], sweep: 1.22, phaseGain: 0.5, texelRad: 0.0033 },
] as SkyLayer[];
for (const L of LAYERS) L.period = L.periodDeg * DEG;

export const SHADOW_SCALES = [12000, SHADOW_EXTENT_M, 2000];
export const SHADOW_FACTORS = [LAYERS[1]!.sweep, LAYERS[2]!.sweep, LAYERS[3]!.sweep];

const glf = (x: number): string => {
  const v = Number(x);
  return Number.isInteger(v) ? v.toFixed(1) : String(Number(v.toFixed(7)));
};
const vec4Of = (pick: (layer: SkyLayer) => number): string => `vec4(${LAYERS.map(pick).map(glf).join(', ')})`;

// ---------------------------------------------------------------------------
// Public Ground-Agnostic GLSL Environment Contract
// ---------------------------------------------------------------------------
export const SKY_BASE_GLSL = `
// ---- sky-base.js: ground-agnostic layered cloud sky, shadows, haze & style grade ----
precision highp float;
precision highp sampler2D;

uniform sampler2D uCloudLayer0;   // far cirrus
uniform sampler2D uCloudLayer1;   // hero cumulonimbus
uniform sampler2D uCloudLayer2;   // mid-field cumulus bank
uniform sampler2D uCloudLayer3;   // near puffs
uniform sampler2D uCloudShadowMap;

uniform vec4 uLayerShift;         // per-layer u offset (frame-rate UV sweep)
uniform vec3 uMoonDir;
uniform vec3 uMoonColor;
uniform vec3 uSunDir;             // normalized sun direction (+Y up, -Z forward)
uniform vec4 uWindVec;            // xy: world XZ wind velocity (m/s), z: speed (m/s), w: sim time (s)
uniform vec4 uGroundFog;          // rgb: linear fog/haze color, w: base aerial density
uniform vec4 uSkyTint;            // rgb: sky ambient tint, w: exposure
uniform float uHaze;              // atmospheric haze multiplier (0.2..2.2, default 1.0)
uniform vec3 uStyleWeights;       // x: realistic, y: dramatic, z: painterly (sum = 1)
uniform float uCloudsEnabled;     // 1.0 active, 0.0 hidden
uniform float uCloudDeckEnabled;  // 1.0 ground low-cloud deck active, 0.0 cirrus-only above-cloud-sea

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
uniform vec4 uWeatherEnv;         // x: wetness, y: snowCover, z: rainIntensity, w: lightning
uniform vec4 uAtmosphereExt;      // x: fogBoost, y: overcast, z: nightFactor, w: precipType (0 dry, 1 rain, 2 snow)
uniform vec4 uSeasonTint;         // rgb: seasonal meadow tint, w: seasonId (0 spring, 1 summer, 2 autumn, 3 winter)
uniform vec4 uCloudMacro;         // x: coverage (0..1), y: archetype deckBoost (0..1), z: seedPhaseX, w: seedPhaseZ

const vec4 CLOUD_LAYER_PERIOD = ${vec4Of(L => L.period)};
const vec4 CLOUD_LAYER_EL0 = ${vec4Of(L => L.el[0])};
const vec4 CLOUD_LAYER_EL1 = ${vec4Of(L => L.el[1])};
const vec4 CLOUD_LAYER_PHASE = ${vec4Of(L => L.phaseGain)};
const vec3 SKY_LUMA = vec3(0.2126, 0.7152, 0.0722);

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

// Style-modulated Rayleigh/Mie analytic sky gradient (linear HDR).
vec3 cloudSkyGradient(vec3 d, float mu) {
  float y = max(d.y, 0.0);
  float realW = uStyleWeights.x;
  float dramW = uStyleWeights.y;
  float paintW = uStyleWeights.z;

  // Realistic: balanced Rayleigh gradient; Dramatic: deeper zenith & richer horizon contrast;
  // Painterly: slightly lifted azure mid-band & luminous horizon glow.
  float zenPow = mix(0.52, 0.46, dramW) + 0.06 * paintW;
  vec3 zen = uCloudZenith * (1.0 - 0.24 * dramW + 0.08 * paintW);
  vec3 hor = uCloudHorizon * (1.0 - 0.06 * dramW + 0.10 * paintW);
  vec3 col = mix(hor, zen, pow(y, zenPow));

  float b = (asin(min(y, 1.0)) - 0.40) / 0.25;
  col = mix(col, uCloudMid * (1.0 - 0.12 * dramW + 0.10 * paintW), (0.48 + 0.10 * paintW) * exp(-b * b));

  // Atmospheric haze band near horizon scales smoothly with uHaze.
  float hazeBand = exp(-y * mix(34.0, 18.0, clamp((uHaze - 0.5) * 0.6, 0.0, 1.0)));
  col += uCloudHaze * (0.18 * uHaze * hazeBand);
  float mistAmt = clamp(uCloudLook.z * uHaze * (1.0 + 0.15 * realW), 0.0, 0.92);
  col = mix(col, uCloudHaze, mistAmt * exp(-y * 44.0 / max(uHaze, 0.4)));

  // Mie forward scattering aureole + crisp solar disk.
  float mieGain = 0.0085 * (0.95 * realW + 1.25 * dramW + 1.15 * paintW) * mix(0.7, 1.35, clamp(uHaze * 0.7, 0.0, 1.0));
  col += uCloudSunGlow * (mieGain * cloudHg(mu, 0.80) + 0.48 * exp((mu - 1.0) * 1600.0));

  float shaftsGain = uCloudLook.y + 0.12 * dramW;
  if (shaftsGain > 0.001) col += uCloudSunGlow * (cloudShafts(d, mu) * shaftsGain);

  float ang = length(d - uSunDir);
  col += uCloudSunGlow * (uCloudLook.w * (1.0 - smoothstep(0.0036, 0.0072, ang)));

  // This radiance is composited before the baked layers, so clouds occlude the moon.
  if (uAtmosphereExt.z > 0.05 && d.y > 0.0) {
    float moonAng = length(d - uMoonDir);
    float disc = 1.0 - smoothstep(0.0055, 0.0080, moonAng);
    float halo = exp(-moonAng * moonAng * 160.0);
    float visibility = (1.0 - 0.8 * clamp(uAtmosphereExt.y, 0.0, 1.0))
      * exp(-1.2 * max(uAtmosphereExt.x, 0.0));
    col += uMoonColor * (2.0 * disc + 0.18 * halo) * visibility;
  }

  // Subtle pinpoint starfield during blue-hour / night (occluded naturally by clouds & horizon mist).
  if (uAtmosphereExt.z > 0.02 && y > 0.03) {
    vec2 sUv = vec2(atan(d.x, -d.z) / 6.2831853 + 0.5, asin(clamp(y, 0.0, 1.0)) / 1.5707963);
    vec2 cell = floor(sUv * vec2(260.0, 95.0));
    vec2 f = fract(sUv * vec2(260.0, 95.0)) - 0.5;
    float h1 = fract(sin(dot(cell, vec2(127.1, 311.7))) * 43758.5453);
    float h2 = fract(sin(dot(cell, vec2(269.5, 183.3))) * 43758.5453);
    if (h1 > 0.962) {
      vec2 jitter = (vec2(h2, fract(h1 * 37.3)) - 0.5) * 0.55;
      float r = length(f - jitter);
      float twinkle = 0.72 + 0.28 * sin(uWindVec.w * (1.8 + h2 * 2.5) + h1 * 90.0);
      float star = exp(-r * r * 145.0) * smoothstep(0.04, 0.24, y) * twinkle;
      vec3 starTint = mix(vec3(0.80, 0.88, 1.0), vec3(1.0, 0.92, 0.78), h2);
      col += starTint * (star * uAtmosphereExt.z * (1.0 - uAtmosphereExt.y * 0.92) * 1.15);
    }
  }
  return col;
}

float skyHash2(vec2 p) {
  uvec2 q = uvec2(ivec2(floor(p)) + ivec2(16777216)) * uvec2(1597334673u, 3812015801u);
  uint n = (q.x ^ q.y) * 1597334673u;
  return float(n >> 8u) * (1.0 / 16777216.0);
}
float skyNoise2(vec2 p) {
  vec2 i = floor(p);
  vec2 f = p - i;
  vec2 u = f * f * (3.0 - 2.0 * f);
  return mix(mix(skyHash2(i), skyHash2(i + vec2(1.0, 0.0)), u.x),
             mix(skyHash2(i + vec2(0.0, 1.0)), skyHash2(i + vec2(1.0, 1.0)), u.x), u.y);
}
float skyFbm2(vec2 p) {
  float s = 0.0, a = 0.5;
  for (int i = 0; i < 3; ++i) {
    s += a * skyNoise2(p);
    p = mat2(0.80, -0.60, 0.60, 0.80) * p * 2.04 + vec2(13.7, 29.1);
    a *= 0.5;
  }
  return s;
}

vec4 cloudLayerFetch(int i, vec2 uv) {
  if (i == 0) return textureLod(uCloudLayer0, uv, 0.0);
  if (i == 1) return textureLod(uCloudLayer1, uv, 0.0);
  if (i == 2) return textureLod(uCloudLayer2, uv, 0.0);
  return textureLod(uCloudLayer3, uv, 0.0);
}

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
  float realW = uStyleWeights.x;
  float dramW = uStyleWeights.y;
  float paintW = uStyleWeights.z;

  float g = clamp(s.g / max(s.a, 1e-4), 0.0, 1.0);
  // Dramatic deepens cloud undersides and sharpens sunlit crests; Painterly lifts warm bounce & silver rims.
  vec3 ambBot = uCloudAmbBottom * (0.95 * realW + 0.56 * dramW + 1.18 * paintW);
  vec3 ambTop = uCloudAmbTop * (0.96 * realW + 0.88 * dramW + 1.12 * paintW);
  vec3 amb = mix(ambBot, ambTop, g) * (0.62 + 0.38 * g)
           + uCloudBounce * ((1.0 - g) * (1.0 - g)) * (0.9 * realW + 0.65 * dramW + 1.35 * paintW);

  float ph = mix(0.42, phase, gain);
  // Soft-compress extreme forward-scattering spikes near the sun so sunset clouds keep sculpted golden relief instead of clipping flat white.
  ph = ph / (1.0 + 0.28 * max(ph, 0.0));
  float sunBoost = (0.90 * realW + 1.16 * dramW + 1.04 * paintW) * mix(1.0, 0.36, uAtmosphereExt.y);
  float direct = s.r * (0.52 + 0.96 * ph) * sunBoost;
  direct = mix(direct, pow(max(direct, 0.0), 1.14) * 1.10, dramW);
  float rimTerm = s.b * (silver * gain) * (0.68 * realW + 1.08 * dramW + 1.45 * paintW) * mix(1.0, 0.32, uAtmosphereExt.y);
  rimTerm = rimTerm / (1.0 + 0.45 * max(rimTerm, 0.0));
  vec3 sunTint = mix(uCloudSunColor, uCloudSunColor * vec3(1.04, 1.00, 0.93), paintW);
  return sunTint * (direct + rimTerm) + amb * s.a;
}

// Linear HDR sky radiance; .a is combined cloud opacity.
vec4 sampleBakedSkyRGBA(vec3 dir) {
  vec3 d = dir * inversesqrt(max(dot(dir, dir), 1e-12));
  float mu = dot(d, uSunDir);
  vec3 col = cloudSkyGradient(d, mu);
  if (uCloudsEnabled < 0.5 || d.y <= -0.0299 || abs(d.y) > 0.9995) return vec4(col, 0.0);
  float el = asin(clamp(d.y, -1.0, 1.0));
  float az = atan(d.x, -d.z);
  float phase = 0.72 * cloudHg(mu, 0.72) * uCloudLook.x + 0.28 * cloudHg(mu, -0.25);
  float silver = 0.045 * uCloudLook.x * cloudHg(mu, 0.83);
  float T = 1.0;
  float ovc = uAtmosphereExt.y;
  float cov = uCloudMacro.x;
  float deckBoost = uCloudMacro.y;
  // Seeded domain-warped 3D-lit macro cloud-continent ceiling:
  // - Low coverage: transparent (pure azure + sculpted isolated clouds).
  // - High coverage (0.75-1.0) or sky_sea_deck/overcast: broad billowing cloud continents with bright silver-lined crevices & sunlit breaks.
  float covDeck = smoothstep(0.42, 0.96, cov);
  float deckPresence = uCloudDeckEnabled * clamp(covDeck * 0.96 + deckBoost * (0.28 + 0.58 * cov) + ovc * 0.92, 0.0, 1.0);
  if (deckPresence > 0.01 && d.y > -0.02) {
    float dy = max(d.y, 0.042);
    vec2 domeP = d.xz / (dy + 0.15) * 1.24 - uWindVec.xy * (uWindVec.w * 0.0014) + uCloudMacro.zw;
    vec2 warp = vec2(
      skyFbm2(domeP * 0.55 + vec2(4.1, -3.3)),
      skyFbm2(domeP * 0.55 + vec2(-6.7, 8.2))
    ) - 0.5;
    float macroM = skyFbm2(domeP * 0.92 + warp * 0.98);
    float midM = skyFbm2(domeP * 2.55 - warp * 0.62 + vec2(11.4, -7.8));
    float fineM = skyNoise2(domeP * 6.4 + warp * 0.35 + vec2(-3.2, 14.1));
    float billow = clamp(macroM * 0.54 + midM * 0.33 + fineM * 0.13, 0.0, 1.0);

    // Lower threshold smoothly as coverage rises so cloud continents coalesce wall-to-wall while keeping sculpted sunlit breaks!
    float fillDrive = clamp(cov * 0.80 + deckBoost * 0.22 + ovc * 0.40, 0.0, 1.0);
    float thresh = mix(0.62, mix(0.24, 0.11, ovc), fillDrive);
    float softEdge = mix(0.20, 0.15, ovc);
    float mask = smoothstep(thresh, thresh + softEdge, billow);
    float deckAlpha = clamp(mask * deckPresence * smoothstep(-0.02, 0.055, d.y), 0.0, mix(0.95, 0.98, ovc));

    // Analytic 3D sun-direction gradient lighting across cloud continents (creamy sunlit crests vs cool shadowed bellies).
    vec2 sunStep = uSunDir.xz * 0.22;
    float billowSun = skyFbm2((domeP + sunStep) * 0.92 + warp * 0.98) * 0.58
                    + skyFbm2((domeP + sunStep) * 2.55 - warp * 0.62 + vec2(11.4, -7.8)) * 0.42;
    float slopeLit = clamp(0.46 + (billow - billowSun) * 6.2, 0.0, 1.0);
    float thickness = smoothstep(thresh, min(0.95, thresh + 0.42), billow);
    float dramW = uStyleWeights.y;
    float paintW = uStyleWeights.z;

    vec3 ambBot = uCloudAmbBottom * (0.86 + 0.22 * paintW - 0.30 * dramW);
    vec3 ambTop = uCloudAmbTop * (1.12 + 0.16 * paintW);
    vec3 deckCol = mix(ambBot, ambTop, mix(0.18, 0.96, slopeLit * (1.0 - thickness * 0.38)));

    // Direct sunlit billows on top/facing flanks (compressed softly so bright clouds never clip flat white).
    float directAmt = (0.22 + 0.78 * slopeLit) * (0.34 + 0.66 * (1.0 - thickness * 0.46)) * mix(1.0, 0.28, ovc);
    float phSoft = phase / (1.0 + 0.35 * max(phase, 0.0));
    deckCol += uCloudSunColor * (directAmt * (0.42 + 0.32 * phSoft) * (0.95 + 0.24 * dramW));

    // Luminous silver-lined crevices & backlit sunlit breaks along cloud edges!
    float crevice = smoothstep(thresh - 0.03, thresh + 0.09, billow)
                  * (1.0 - smoothstep(thresh + 0.09, thresh + 0.26, billow));
    float backRim = 0.48 + 1.35 * pow(max(mu, 0.0), 3.0) + 0.24 * cloudHg(mu, 0.66);
    backRim = backRim / (1.0 + 0.38 * backRim);
    deckCol += uCloudSunColor * (crevice * backRim * mix(0.88, 0.18, ovc) * (0.95 + 0.25 * paintW + 0.20 * dramW));

    // Soft diffused sun patch peeking subtly through thinner cloud strata in overcast.
    float sunGlowPatch = pow(max(mu, 0.0), 4.0) * (1.0 - ovc * 0.62) * 0.34;
    deckCol += uCloudSunColor * (sunGlowPatch * (0.4 + 0.6 * billow) * ovc);

    // Sheet-lightning glow illuminating storm cloud bellies from within!
    float flash = uWeatherEnv.w;
    if (flash > 0.001) {
      float flashFocus = exp(-length(d.xz - vec2(0.18, -0.88)) * 2.4) * smoothstep(0.02, 0.32, d.y);
      deckCol += vec3(0.75, 0.86, 1.15) * (flash * (0.55 + 1.45 * flashFocus) * (0.45 + 0.55 * billow));
    }
    deckCol = mix(deckCol, uCloudHaze, exp(-max(d.y, 0.0) * 10.5) * 0.68);
    col = mix(col, deckCol, deckAlpha);
    T *= (1.0 - deckAlpha * 0.85);
  }

  for (int i = 0; i < 4; ++i) {
    vec4 s = cloudLayerSample(i, az, el);
    if (s.a <= 1e-4) continue;
    // Soften discrete cumulus lobes into the continuous stratocumulus ceiling during heavy overcast/rain/snow.
    float layerFade = mix(1.0, i == 0 ? mix(0.85, 0.25, uCloudDeckEnabled) : 0.62, ovc);
    s *= layerFade;
    vec3 cs = cloudShade(s, phase, silver, CLOUD_LAYER_PHASE[i]);
    if (uWeatherEnv.w > 0.001) {
      cs += vec3(0.55, 0.68, 0.95) * (uWeatherEnv.w * (0.35 + 0.65 * s.b) * s.a);
    }
    col = cs + (1.0 - s.a) * col;
    T *= 1.0 - s.a;
  }
  // Harmonize low-elevation sky haze with valley fog so misty mountains merge smoothly into the horizon (no paper cutout!).
  float lowHaze = clamp((uHaze - 0.85) * 0.35 + uAtmosphereExt.x * 0.92, 0.0, 0.96)
                * exp(-max(d.y, 0.0) * mix(16.0, 3.2, uAtmosphereExt.x));
  col = mix(col, uGroundFog.rgb, lowHaze);
  return vec4(col, 1.0 - T);
}

vec3 sampleBakedSky(vec3 dir) {
  return sampleBakedSkyRGBA(dir).rgb;
}

// Sun transmittance in [floor, 1.0] at any world XZ point; 3 parallax scales drift with clouds.
float sampleCloudShadow(vec2 worldXZ) {
  if (uCloudsEnabled < 0.5) return 1.0;
  float r = textureLod(uCloudShadowMap, fract(worldXZ / ${glf(SHADOW_SCALES[0]!)} + uCloudShadowShift[0]), 0.0).r;
  float g = textureLod(uCloudShadowMap, fract(worldXZ / ${glf(SHADOW_SCALES[1]!)} + uCloudShadowShift[1]), 0.0).g;
  float b = textureLod(uCloudShadowMap, fract(worldXZ / ${glf(SHADOW_SCALES[2]!)} + uCloudShadowShift[2]), 0.0).b;
  float tr = clamp(r * g * b, 0.0, 1.0);
  // Dramatic mode deepens sweeping ground cloud shadows; overcast softens shadow contrast naturally.
  float floorVal = 0.24 * uStyleWeights.x + 0.10 * uStyleWeights.y + 0.30 * uStyleWeights.z;
  floorVal = mix(floorVal, 0.72, uAtmosphereExt.y * 0.85);
  float gamma = 1.05 * uStyleWeights.x + 1.45 * uStyleWeights.y + 0.90 * uStyleWeights.z;
  return mix(floorVal, 1.0, pow(tr, gamma));
}

// Unified Rayleigh/Mie aerial perspective & height-stratified valley mist for all ground modules.
vec3 applyAerialPerspective(vec3 col, vec3 worldPos, vec3 camPos) {
  vec3 toP = worldPos - camPos;
  float dist = length(toP);
  vec3 viewDir = toP / max(dist, 1e-4);
  float fogBoost = uAtmosphereExt.x;
  float baseDensity = uGroundFog.w * mix(uHaze, 1.0 + (uHaze - 1.0) * 0.45, uAtmosphereExt.y);
  // Exponential height falloff: thicker mist in valley basin, thinner on high alpine crests so peaks stay sculpted!
  float hAvg = max(0.5 * (camPos.y + worldPos.y), 0.0);
  float heightScale = exp(-hAvg * mix(0.00075, 0.0022, fogBoost));
  float opticalDepth = dist * baseDensity * (0.42 + 0.58 * heightScale);
  // Dense height-stratified valley fog bank: blankets lake & lower slopes while letting mountain peaks loom softly through mist.
  if (fogBoost > 0.01) {
    float denseFog = smoothstep(0.35, 0.95, fogBoost);
    float valleyBand = mix(0.18, 0.42, denseFog) + mix(0.82, 0.58, denseFog) * exp(-max(worldPos.y, 0.0) * mix(0.0052, 0.0030, denseFog));
    float rate = mix(0.00028, 0.00145, denseFog) * fogBoost;
    opticalDepth += max(dist - 16.0, 0.0) * rate * valleyBand;
  }
  float fog = 1.0 - exp(-opticalDepth);

  // Directional Mie in-scattering warms haze looking toward the sun, cools looking away.
  float mu = max(dot(viewDir, uSunDir), 0.0);
  vec3 fogCol = uGroundFog.rgb;
  fogCol = mix(fogCol, uCloudHorizon * 0.92, clamp(dist / 9000.0, 0.0, 0.55) * (1.0 - fogBoost * 0.75));
  fogCol += uCloudSunGlow * (0.14 * pow(mu, 5.0) * clamp(uHaze, 0.4, 1.8) * (1.0 - uAtmosphereExt.y * 0.78));
  fogCol += vec3(0.42, 0.52, 0.76) * (uWeatherEnv.w * 0.55);
  fogCol *= (1.0 - 0.12 * uStyleWeights.y + 0.08 * uStyleWeights.z);
  float maxFog = mix(0.86, 0.95, smoothstep(0.45, 0.95, fogBoost));
  return mix(col, fogCol, clamp(fog, 0.0, maxFog));
}

// 0ms uniform-driven style tone mapping & grading (linear HDR -> sRGB display).
// Soft highlight knee prevents sunset/bright cloud crests from clipping to flat #ffffff.
vec3 softKneeHDR(vec3 x) {
  float peak = max(max(x.r, x.g), x.b);
  if (peak <= 1.25) return x;
  float compressed = 1.25 + (peak - 1.25) / (1.0 + 0.26 * (peak - 1.25));
  return x * (compressed / peak);
}

vec3 skyGrade(vec3 hdr) {
  vec3 x = softKneeHDR(max(hdr * uSkyTint.w, vec3(0.0)));
  float realW = uStyleWeights.x;
  float dramW = uStyleWeights.y;
  float paintW = uStyleWeights.z;

  // ACES Filmic (Narkowicz fit) with subtle highlight roll-off preservation.
  vec3 aces = (x * (2.51 * x + 0.03)) / (x * (2.43 * x + 0.59) + 0.14);
  // Gently lift toe / preserve bright cream detail instead of hard clipping at 1.0.
  aces = aces / (1.0 + 0.06 * max(x - vec3(1.6), vec3(0.0)));

  // Hue-preserving luminous grade for painterly (clean warm cloud crowns, rich midtones).
  float l = dot(x, SKY_LUMA);
  float lm = (l * (2.51 * l + 0.03)) / (l * (2.43 * l + 0.59) + 0.14);
  vec3 hue = x * (lm / max(l, 1e-5));
  vec3 paintC = mix(hue, aces, smoothstep(0.45, 0.94, lm));
  float over = max(max(paintC.r, paintC.g), paintC.b) - 1.0;
  paintC += max(over, 0.0) * 0.24;

  // Dramatic: crisp cinema curve with controlled sunlit cloud highlights.
  vec3 dramX = x * 1.08;
  vec3 dramC = (dramX * (2.62 * dramX + 0.02)) / (dramX * (2.46 * dramX + 0.58) + 0.16);

  vec3 c = aces * realW + dramC * dramW + paintC * paintW;
  c = pow(clamp(c, 0.0, 0.992), vec3(1.0 / 2.2));

  // Style saturation & subtle micro-contrast polish in display space.
  float g = dot(c, SKY_LUMA);
  float sat = 1.03 * realW + 1.08 * dramW + 1.14 * paintW;
  c = mix(vec3(g), c, sat);
  vec3 sCurve = c * c * (3.0 - 2.0 * c);
  c = mix(c, sCurve, 0.14 * dramW);
  c = mix(c, c * vec3(1.025, 1.005, 0.965), 0.52 * paintW);

  float dither = fract(sin(dot(gl_FragCoord.xy, vec2(12.9898, 78.233))) * 43758.5453) - 0.5;
  return clamp(c + dither / 255.0, 0.0, 1.0);
}
// ---- end sky-base.js ----
`;

export const SNIPPET_UNIFORMS = [
  'uCloudLayer0', 'uCloudLayer1', 'uCloudLayer2', 'uCloudLayer3', 'uCloudShadowMap',
  'uLayerShift', 'uSunDir', 'uMoonDir', 'uMoonColor', 'uWindVec', 'uGroundFog', 'uSkyTint', 'uHaze',
  'uStyleWeights', 'uCloudsEnabled', 'uCloudDeckEnabled',
  'uCloudZenith', 'uCloudMid', 'uCloudHorizon', 'uCloudHaze', 'uCloudSunColor',
  'uCloudAmbTop', 'uCloudAmbBottom', 'uCloudBounce', 'uCloudSunGlow', 'uCloudLook',
  'uCloudShadowShift', 'uWeatherEnv', 'uAtmosphereExt', 'uSeasonTint', 'uCloudMacro',
];

// ---------------------------------------------------------------------------
// Internal Bake & Backdrop Shaders
// ---------------------------------------------------------------------------

export const FULLSCREEN_VERTEX = `#version 300 es
precision highp float;
out vec2 vNdc;
void main() {
  vec2 p = vec2(float((gl_VertexID << 1) & 2), float(gl_VertexID & 2));
  vNdc = p * 2.0 - 1.0;
  gl_Position = vec4(vNdc, 0.0, 1.0);
}`;

// Sky backdrop rendered at far plane (z = 1.0) with depthFunc(LEQUAL) so occluded ground pixels skip shading.
export const SKY_BACKDROP_VERTEX = `#version 300 es
precision highp float;
out vec2 vNdc;
void main() {
  vec2 p = vec2(float((gl_VertexID << 1) & 2), float(gl_VertexID & 2));
  vNdc = p * 2.0 - 1.0;
  gl_Position = vec4(vNdc, 1.0, 1.0);
}`;

export const SKY_BACKDROP_FRAGMENT = `#version 300 es
precision highp float;
precision highp int;
precision highp sampler2D;
${SKY_BASE_GLSL}
in vec2 vNdc;
out vec4 oFrag;

uniform vec3 uCamForward;
uniform vec3 uCamRight;
uniform vec3 uCamUp;
uniform vec2 uCamTan; // tanHalfX, tanHalfY

void main() {
  vec3 dir = normalize(uCamForward + uCamRight * (vNdc.x * uCamTan.x) + uCamUp * (vNdc.y * uCamTan.y));
  vec3 hdr = sampleBakedSky(dir);
  oFrag = vec4(skyGrade(hdr), 1.0);
}`;

// Periodic 64^3 3D Worley + gradient FBM volume.
export const MIX_FRAGMENT = `#version 300 es
precision highp float;
uniform sampler2D uA;
uniform sampler2D uB;
uniform float uMix;
out vec4 outColor;
void main() {
  ivec2 p = ivec2(gl_FragCoord.xy);
  outColor = mix(texelFetch(uA, p, 0), texelFetch(uB, p, 0), uMix);
}`;

export const DEBUG_LAYER_FRAGMENT = `#version 300 es
precision highp float;
in vec2 vNdc;
out vec4 oFrag;
uniform sampler2D uDTex;
uniform int uDMode;          // 0 cloud layer, 1 shadow map
uniform float uDCursor;      // sweep cursor u in [0, 1)
uniform float uDActive;      // 1 when this layer is currently morph-baking
uniform float uDProgress;    // bake progress 0..1
uniform vec3 uDTint;         // layer accent
uniform vec2 uDSize;         // strip size in device pixels
uniform float uDTime;

void main() {
  vec2 uv = vNdc * 0.5 + 0.5;
  vec2 px = uv * uDSize;
  vec4 s = texture(uDTex, uv);
  vec3 c;
  if (uDMode == 0) {
    float a = clamp(s.a, 0.0, 1.0);
    vec3 bg = mix(vec3(0.05, 0.11, 0.22), vec3(0.18, 0.34, 0.58), uv.y);
    vec3 cloud = mix(vec3(0.72, 0.78, 0.88), vec3(0.98), smoothstep(0.2, 0.9, a));
    c = mix(bg, cloud, a);
    float dx = abs(px.x - fract(uDCursor) * uDSize.x);
    dx = min(dx, uDSize.x - dx);
    float pulse = 0.8 + 0.2 * sin(uDTime * 5.0);
    c = mix(c, uDTint, (1.0 - smoothstep(0.6, 1.6, dx)) * pulse);
    c += uDTint * exp(-dx * 0.35) * 0.35;
    if (uDActive > 0.5) {
      float bar = step(px.y, 3.0) * step(px.x, uDProgress * uDSize.x);
      c = mix(c, vec3(1.0, 0.86, 0.42), bar);
    }
  } else {
    vec3 tr = clamp(s.rgb, 0.0, 1.0);
    float prod = tr.r * tr.g * tr.b;
    c = mix(vec3(0.03, 0.05, 0.15), vec3(0.86, 0.94, 0.98), prod);
    c = mix(c, tr * vec3(0.95, 0.9, 1.0), 0.35);
  }
  float edgeD = min(min(px.x, px.y), min(uDSize.x - px.x, uDSize.y - px.y));
  vec3 frame = uDMode == 0 && uDActive > 0.5 ? vec3(1.0, 0.86, 0.42) : vec3(0.55, 0.60, 0.70);
  c = mix(c, frame, 1.0 - smoothstep(0.5, 1.5, edgeD));
  oFrag = vec4(c, 1.0);
}`;

// ---------------------------------------------------------------------------
// Instanced 3D Weather Precipitation Pass (1 DC when raining/snowing, 0 DC when dry)
// ---------------------------------------------------------------------------
export const PRECIP_VERTEX = `#version 300 es
precision highp float;

layout(location = 0) in vec2 aCorner; // (-1..1, -1..1) quad corners
layout(location = 1) in vec4 aDrop;   // xyz: base [0..1] box coords, w: seed (0..1)

uniform mat4 uViewProj;
uniform vec3 uCamPos;
uniform vec3 uCamRight;
uniform vec3 uCamUp;
uniform vec4 uWindVec;       // xy: wind m/s, z: speed, w: time
uniform vec4 uPrecipParams;  // x: type (1 rain, 2 snow), y: intensity (0..1), z: lightning (0..1), w: night (0..1)

out vec2 vUv;
out float vFade;
out float vSeed;
out float vType;

void main() {
  float pType = uPrecipParams.x;
  float intensity = uPrecipParams.y;
  float seed = aDrop.w;

  // Stochastic intensity culling so lighter rain/snow uses fewer visible particles seamlessly.
  if (pType < 0.5 || seed > max(intensity, 0.01)) {
    gl_Position = vec4(2.0, 2.0, 2.0, 1.0);
    vUv = vec2(0.0);
    vFade = 0.0;
    vSeed = seed;
    vType = 0.0;
    return;
  }

  float t = uWindVec.w;
  bool isSnow = pType > 1.5;

  // Camera-centered 3D seamless wrapping volume sized for dense cinematic rain sheets & swirling snowfall.
  vec3 box = isSnow ? vec3(30.0, 17.0, 30.0) : vec3(32.0, 19.0, 32.0);
  vec3 halfBox = box * 0.5;
  vec3 basePos = aDrop.xyz * box;

  vec3 vel;
  vec3 flutter = vec3(0.0);
  if (isSnow) {
    float fallSpd = 1.45 + 1.35 * fract(seed * 13.37);
    vec2 windDrift = uWindVec.xy * (0.28 + 0.22 * fract(seed * 7.91));
    vel = vec3(windDrift.x, -fallSpd, windDrift.y);
    flutter = vec3(
      sin(t * (1.2 + fract(seed * 5.1) * 0.9) + seed * 47.0) * 0.75,
      cos(t * 0.9 + seed * 31.0) * 0.18,
      cos(t * (1.1 + fract(seed * 8.3) * 0.8) + seed * 29.0) * 0.75
    );
  } else {
    float fallSpd = 16.5 + 9.5 * fract(seed * 11.73);
    vec2 windDrift = uWindVec.xy * (0.58 + 0.34 * fract(seed * 6.41));
    vel = vec3(windDrift.x, -fallSpd, windDrift.y);
  }

  vec3 pos = basePos + vel * t + flutter;
  vec3 rel = mod(pos - uCamPos + halfBox, box) - halfBox;
  vec3 worldCenter = uCamPos + rel;

  vec3 toCam = uCamPos - worldCenter;
  float dist = length(toCam);
  vec3 viewDir = toCam / max(dist, 1e-4);

  // Smooth fade near camera lens (< 1.4m) and near box boundary.
  float nearFade = smoothstep(1.3, 3.4, dist);
  float farFade = 1.0 - smoothstep(isSnow ? 10.5 : 11.5, isSnow ? 15.0 : 16.0, dist);
  float topFade = 1.0 - smoothstep(halfBox.y * 0.70, halfBox.y * 0.96, abs(rel.y));
  vFade = nearFade * farFade * topFade * clamp(0.55 + 0.45 * intensity, 0.0, 1.0);

  vec3 worldPos;
  if (isSnow) {
    float sz = (0.032 + 0.052 * fract(seed * 19.13)) * mix(0.85, 1.35, smoothstep(3.5, 14.0, dist));
    float ang = t * (0.6 + fract(seed * 3.7)) + seed * 6.28318;
    float ca = cos(ang), sa = sin(ang);
    vec2 rCorner = vec2(aCorner.x * ca - aCorner.y * sa, aCorner.x * sa + aCorner.y * ca);
    worldPos = worldCenter + (uCamRight * rCorner.x + uCamUp * rCorner.y) * sz;
  } else {
    // Crisp fine wind-slanted velocity-aligned rain streak billboard.
    vec3 streakAxis = normalize(-vel);
    vec3 sideAxis = cross(streakAxis, viewDir);
    float sLen = length(sideAxis);
    sideAxis = sLen > 1e-4 ? sideAxis / sLen : uCamRight;
    float halfW = max(0.0072 + 0.0045 * fract(seed * 9.3), dist * 0.00105);
    float halfL = (0.30 + 0.34 * fract(seed * 17.1)) * (0.85 + 0.35 * intensity) * mix(0.85, 1.25, smoothstep(4.0, 15.0, dist));
    worldPos = worldCenter + sideAxis * (aCorner.x * halfW) + streakAxis * (aCorner.y * halfL);
  }

  vUv = aCorner;
  vSeed = seed;
  vType = pType;
  gl_Position = uViewProj * vec4(worldPos, 1.0);
}`;

export const PRECIP_FRAGMENT = `#version 300 es
precision highp float;

uniform vec3 uSkyTintRGB;
uniform vec3 uSunColor;
uniform vec4 uPrecipParams; // x: type, y: intensity, z: lightning, w: night

in vec2 vUv;
in float vFade;
in float vSeed;
in float vType;
out vec4 oFrag;

void main() {
  if (vFade <= 0.002) discard;

  if (vType > 1.5) {
    // Soft fluffy circular snowflake sprite.
    float r2 = dot(vUv, vUv);
    if (r2 > 1.0) discard;
    float soft = exp(-r2 * 4.2) * (1.0 - r2);
    float core = smoothstep(0.55, 0.0, sqrt(r2)) * 0.45;
    float alpha = clamp((soft + core) * vFade * (0.68 + 0.28 * fract(vSeed * 23.1)), 0.0, 0.92);
    vec3 tint = mix(vec3(0.88, 0.93, 0.99), vec3(0.98, 0.99, 1.0), 0.62);
    tint *= mix(1.0, 0.52, uPrecipParams.w);
    oFrag = vec4(tint, alpha);
  } else {
    // Crisp slanted rain streak: brighter droplet head at bottom (vUv.y = -1), soft tapered tail at top (+1).
    float xProf = 1.0 - smoothstep(0.15, 1.0, abs(vUv.x));
    float yProf = smoothstep(1.0, -0.35, vUv.y) * smoothstep(-1.0, -0.65, vUv.y);
    float alpha = xProf * yProf * vFade * (0.30 + 0.24 * fract(vSeed * 31.7) + 0.14 * uPrecipParams.y);
    if (alpha <= 0.004) discard;
    vec3 baseCol = mix(vec3(0.72, 0.80, 0.88), vec3(0.90, 0.94, 0.98), clamp(length(uSkyTintRGB) * 0.7, 0.0, 1.0));
    baseCol *= mix(1.0, 0.48, uPrecipParams.w);
    baseCol += vec3(0.45, 0.55, 0.75) * (uPrecipParams.z * 0.85);
    oFrag = vec4(clamp(baseCol, 0.0, 1.0), clamp(alpha, 0.0, 0.72));
  }
}`;
