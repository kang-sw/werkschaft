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

export const LAYERS = [
  { name: 'cirrus', w: 1024, h: 256, periodDeg: 240, el: [0.0, 1.32], sweep: 0.14, phaseGain: 0.45, texelRad: 0.0040 },
  { name: 'hero', w: 2048, h: 512, periodDeg: 240, el: [-0.035, 0.88], sweep: 0.32, phaseGain: 1.0, texelRad: 0.0017 },
  { name: 'bank', w: 2048, h: 512, periodDeg: 240, el: [-0.03, 0.82], sweep: 0.72, phaseGain: 1.0, texelRad: 0.0017 },
  { name: 'near', w: 1024, h: 256, periodDeg: 240, el: [-0.03, 0.98], sweep: 1.22, phaseGain: 0.5, texelRad: 0.0033 },
];
for (const L of LAYERS) L.period = L.periodDeg * DEG;

export const SHADOW_SCALES = [12000, SHADOW_EXTENT_M, 2000];
export const SHADOW_FACTORS = [LAYERS[1].sweep, LAYERS[2].sweep, LAYERS[3].sweep];

const glf = (x) => {
  const v = Number(x);
  return Number.isInteger(v) ? v.toFixed(1) : String(Number(v.toFixed(7)));
};
const vec4Of = (pick) => `vec4(${LAYERS.map(pick).map(glf).join(', ')})`;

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
uniform vec3 uSunDir;             // normalized sun direction (+Y up, -Z forward)
uniform vec4 uWindVec;            // xy: world XZ wind velocity (m/s), z: speed (m/s), w: sim time (s)
uniform vec4 uGroundFog;          // rgb: linear fog/haze color, w: base aerial density
uniform vec4 uSkyTint;            // rgb: sky ambient tint, w: exposure
uniform float uHaze;              // atmospheric haze multiplier (0.2..2.2, default 1.0)
uniform vec3 uStyleWeights;       // x: realistic, y: dramatic, z: painterly (sum = 1)
uniform float uCloudsEnabled;     // 1.0 active, 0.0 hidden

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
  float deckPresence = clamp(covDeck * 0.96 + deckBoost * (0.28 + 0.58 * cov) + ovc * 0.92, 0.0, 1.0);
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
    float layerFade = mix(1.0, i == 0 ? 0.25 : 0.62, ovc);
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
  float r = textureLod(uCloudShadowMap, fract(worldXZ / ${glf(SHADOW_SCALES[0])} + uCloudShadowShift[0]), 0.0).r;
  float g = textureLod(uCloudShadowMap, fract(worldXZ / ${glf(SHADOW_SCALES[1])} + uCloudShadowShift[1]), 0.0).g;
  float b = textureLod(uCloudShadowMap, fract(worldXZ / ${glf(SHADOW_SCALES[2])} + uCloudShadowShift[2]), 0.0).b;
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
  'uLayerShift', 'uSunDir', 'uWindVec', 'uGroundFog', 'uSkyTint', 'uHaze',
  'uStyleWeights', 'uCloudsEnabled',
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
const FIELD = `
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
  float coalesce = uMacroParams.z;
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
  if (inCloud && T > 0.015 && t <= tStop) {
    acc += T * lastS;
    T = 0.0;
  }
  vec4 o = (acc + T * bg) * (uAlphaScale * topFade());
  outColor = clamp(o, 0.0, 1.0);
}`;

export const PUFF_FRAGMENT = `#version 300 es
${FIELD}
#define MAX_STEPS 96
#define MAX_RINGS 3
uniform vec4 uRings[MAX_RINGS];
uniform int uRingCount;
uniform vec4 uField;
uniform vec3 uSunW;
uniform float uTheta;
uniform float uSunScale;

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

  float sp = (az + uTheta) / uPeriod;
  float kA = -floor(sp + 0.5);
  float fr = sp + kA;
  float wB = 0.5 * smoothstep(0.40, 0.5, abs(fr));
  float kB = kA - (fr >= 0.0 ? 1.0 : -1.0);
  vec3 sunA = rotAz(uSunW, -(uTheta + kA * uPeriod));
  vec3 sunB = rotAz(uSunW, -(uTheta + kB * uPeriod));
  vec3 tang = vec3(cos(az), 0.0, sin(az));
  vec3 radl = vec3(sin(az), 0.0, -cos(az));
  vec3 sLA = vec3(dot(sunA, tang), sunA.y, dot(sunA, radl));
  vec3 sLB = vec3(dot(sunB, tang), sunB.y, dot(sunB, radl));
  vec3 vL = vec3(0.0, dir.y, ce);
  float muA = dot(dir, sunA), muB = dot(dir, sunB);

  float rStart = uRings[0].x;
  float rEnd = uRings[0].y;
  float rFadeIn = uRings[0].w;
  float rFadeOut = uRings[0].w;
  for (int j = 1; j < MAX_RINGS; ++j) {
    if (j < uRingCount) {
      rEnd = uRings[j].y;
      rFadeOut = uRings[j].w;
    }
  }
  // Wrap-seamless polar horizontal coordinates: exact 1:1 world-meter azimuthal scale at every radius,
  // eliminating both concentric ring gaps and near-field vertical column stretching!
  float kRad = uPeriod / 6.2831853;
  float ang = az / kRad + uSeedOffset.w;
  vec2 r2 = vec2(cos(ang), sin(ang));
  vec2 t2 = vec2(-r2.y, r2.x);
  vec3 sFieldA = vec3((t2.x * sLA.x + r2.x * kRad * sLA.z) * fs, sLA.y * fs, (t2.y * sLA.x + r2.y * kRad * sLA.z) * fs);
  vec3 sFieldB = vec3((t2.x * sLB.x + r2.x * kRad * sLB.z) * fs, sLB.y * fs, (t2.y * sLB.x + r2.y * kRad * sLB.z) * fs);

  float slabTop = uLocal.x + (uLocal.y * mix(1.0, 1.65, uMacroParams.z) * uLocal.z + uOptics.y * 0.6) / fs;
  float tIn = max(tAtAltitude(uLocal.x - 20.0, dir.y), rStart / ce);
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
    if (rh < rStart) {
      run = 0.0;
      inCloud = false;
      t = max(t + 8.0, rStart / ce);
      continue;
    }
    if (rh > rEnd) break;
    float wr = smoothstep(rStart, rStart + rFadeIn, rh) * (1.0 - smoothstep(rEnd - rFadeOut, rEnd, rh));
    vec2 pXZ = r2 * (rh * kRad);
    float big = textureLod(uNoise, vec3(pXZ.x * 0.000032 + 0.37 + uSeedOffset.z, uField.w + uSeedOffset.y * 0.25, pXZ.y * 0.000032 + uSeedOffset.x), 1.0).b;
    float bigMask = mix(smoothstep(0.36, 0.62, big), smoothstep(0.06, 0.36, big), uMacroParams.z);
    gLocalScale = wr * mix(1.0, bigMask, mix(0.80, 0.38, uMacroParams.z));
    vec3 pf = vec3(pXZ.x * fs + uField.y, uLocal.x + (y - uLocal.x) * fs, pXZ.y * fs + uField.z);
    float edgeF = edge * fs;
    float hf;
    float d = localSDF(pf, fp * fs, fine, edgeF, hf);
    float dens = clamp(-d / edgeF, 0.0, 1.0);
    if (dens > 0.003) {
      float ds = clamp(edge * 0.7 + run * 0.2, 18.0 / fs, 420.0 / fs);
      if (!haveN && dens > 0.18) {
        vec3 gN = localNormalF(pf, fp * fs, edgeF);
        N = normalize(vec3(dot(gN.xz, t2), gN.y, dot(gN.xz, r2) * kRad));
        haveN = true;
        rimF = pow(1.0 - clamp(dot(N, -vL), 0.0, 1.0), 2.0);
      }
      float sunT = sunTerm(localLightF(pf, sFieldA, fp, fs), muA, dot(N, sLA));
      if (wB > 0.0) {
        float sunTB = sunTerm(localLightF(pf, sFieldB, fp, fs), muB, dot(N, sLB));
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
      t += max(d / fs * 0.6, max(fp * 0.5, 8.0));
    }
  }
  if (inCloud && T > 0.015 && t <= tOut) {
    acc += T * lastS;
    T = 0.0;
  }
  acc.r *= uSunScale;
  outColor = clamp(acc * (uAlphaScale * topFade()), 0.0, 1.0);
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
  float shear = r / 9000.0;
  float n1 = textureLod(uNoise, vec3(X * 3.0 + shear * 0.35 + uCirrus.y + uSeedOffset.x, 0.23 + uSeedOffset.y * 0.3, r / 7000.0 + uCirrus.z + uSeedOffset.z), lod).b;
  float n2 = textureLod(uNoise, vec3(X * 12.0 + shear * 1.4 + uSeedOffset.z, 0.57 + uSeedOffset.y * 0.2, r / 1750.0 + uSeedOffset.x), lod + 0.5).b;
  float strands = n1 * 0.62 + n2 * 0.38;
  float field = textureLod(uNoise, vec3(X + 0.3 + uSeedOffset.x * 0.7, 0.41, r / 60000.0 + uSeedOffset.z * 0.7), 2.0).b;
  float cBoost = max(uMacroParams.w, 0.25);
  float a = smoothstep(mix(0.55, 0.44, clamp(cBoost - 1.0, 0.0, 1.0)), 0.82, strands)
          * smoothstep(mix(0.44, 0.30, clamp(cBoost - 1.0, 0.0, 1.0)), 0.62, field) * uCirrus.x * cBoost;
  a = clamp(a * smoothstep(0.025, 0.16, sy), 0.0, 0.86) * uAlphaScale * topFade();
  outColor = vec4(0.30, 0.88, 0.45, 1.0) * a;
}`;

export const SHADOW_FRAGMENT = `#version 300 es
${FIELD}
uniform vec3 uSunW;
uniform vec4 uShadowK;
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
  float tG = exp(-slabDepth(uv * 4000.0, uSeedG, sdir, run, sy) * uShadowK.y);
  float tB = exp(-slabDepth(uv * 4000.0, uSeedB, sdir, run, sy) * uShadowK.z);
  outColor = vec4(tR, tG, tB, 1.0);
}`;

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
