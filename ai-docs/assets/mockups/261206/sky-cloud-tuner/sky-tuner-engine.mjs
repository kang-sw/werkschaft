// agents-plugin-tool/frontend/src/scenery/init-tasks.ts
var InitCancelled = class extends Error {
  constructor() {
    super("Scenery initialization cancelled");
  }
};
function yieldInitTask() {
  return new Promise((resolve) => {
    if (typeof MessageChannel === "undefined") {
      setTimeout(resolve, 0);
      return;
    }
    const channel = new MessageChannel();
    channel.port1.onmessage = () => {
      channel.port1.close();
      channel.port2.close();
      resolve();
    };
    channel.port2.postMessage(null);
  });
}
function advance(steps, tasks) {
  const start = performance.now();
  const result = steps.next();
  tasks.onStage?.({ name: result.done ? "initialization finalize" : result.value, ms: performance.now() - start });
  return result;
}
function runInitSync(steps, tasks = {}) {
  try {
    for (; ; ) {
      if (tasks.cancelled?.()) throw new InitCancelled();
      const result = advance(steps, tasks);
      if (result.done) return result.value;
    }
  } finally {
    steps.return(void 0);
  }
}
async function runInitAsync(steps, tasks = {}) {
  try {
    for (; ; ) {
      await (tasks.yieldTask ?? yieldInitTask)();
      if (tasks.cancelled?.()) throw new InitCancelled();
      const resumed = tasks.waitUntilResumed?.();
      if (resumed) {
        await resumed;
        if (tasks.cancelled?.()) throw new InitCancelled();
        continue;
      }
      const result = advance(steps, tasks);
      if (result.done) return result.value;
    }
  } finally {
    steps.return(void 0);
  }
}
function trackInitResources(context) {
  const deletes = /* @__PURE__ */ new Map();
  const pairs = {
    createBuffer: "deleteBuffer",
    createVertexArray: "deleteVertexArray",
    createTexture: "deleteTexture",
    createFramebuffer: "deleteFramebuffer",
    createProgram: "deleteProgram",
    createShader: "deleteShader"
  };
  const methods = /* @__PURE__ */ new Map();
  const gl = new Proxy(context, {
    get(target, key) {
      const value = Reflect.get(target, key, target);
      if (typeof value !== "function") return value;
      if (!methods.has(key)) methods.set(key, (...args) => {
        const result = Reflect.apply(value, target, args);
        const remove = pairs[String(key)];
        if (remove && result) deletes.set(result, () => Reflect.apply(Reflect.get(target, remove), target, [result]));
        if (String(key).startsWith("delete") && args[0]) deletes.delete(args[0]);
        return result;
      });
      return methods.get(key);
    }
  });
  return {
    gl,
    release() {
      deletes.clear();
    },
    dispose() {
      for (const remove of [...deletes.values()].reverse()) remove();
      deletes.clear();
    }
  };
}

// agents-plugin-tool/frontend/src/scenery/sky-shaders-contract.ts
var SHADOW_TEX_SIZE = 256;
var SHADOW_EXTENT_M = 4e3;
var LAYER_COUNT = 4;
var MAX_HEROES = 8;
var MAX_LOBES = 64;
var NOISE_SIZE = 64;
var DEG = Math.PI / 180;
var LAYERS = [
  { name: "cirrus", w: 1024, h: 256, periodDeg: 240, el: [0, 1.32], sweep: 0.14, phaseGain: 0.45, texelRad: 4e-3 },
  { name: "hero", w: 2048, h: 512, periodDeg: 240, el: [-0.035, 0.88], sweep: 0.32, phaseGain: 1, texelRad: 17e-4 },
  { name: "bank", w: 2048, h: 512, periodDeg: 240, el: [-0.03, 0.82], sweep: 0.72, phaseGain: 1, texelRad: 17e-4 },
  { name: "near", w: 1024, h: 256, periodDeg: 240, el: [-0.03, 0.98], sweep: 1.22, phaseGain: 0.5, texelRad: 33e-4 }
];
for (const L of LAYERS) L.period = L.periodDeg * DEG;
var SHADOW_SCALES = [12e3, SHADOW_EXTENT_M, 2e3];
var SHADOW_FACTORS = [LAYERS[1].sweep, LAYERS[2].sweep, LAYERS[3].sweep];
var glf = (x) => {
  const v = Number(x);
  return Number.isInteger(v) ? v.toFixed(1) : String(Number(v.toFixed(7)));
};
var vec4Of = (pick) => `vec4(${LAYERS.map(pick).map(glf).join(", ")})`;
var SKY_BASE_GLSL = `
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
uniform float uOverheadSpread;
uniform vec3 uV5;
uniform vec2 uV4;
uniform vec4 uFix;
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

const vec4 CLOUD_LAYER_PERIOD = ${vec4Of((L) => L.period)};
const vec4 CLOUD_LAYER_EL0 = ${vec4Of((L) => L.el[0])};
const vec4 CLOUD_LAYER_EL1 = ${vec4Of((L) => L.el[1])};
const vec4 CLOUD_LAYER_PHASE = ${vec4Of((L) => L.phaseGain)};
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
  float sculptLight = uV4.y * smoothstep(0.50,0.95,uCloudMacro.x);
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
  float v = (el - el0) / ((i == 3 && uFix.y > 0.5 ? 1.57079632679 : CLOUD_LAYER_EL1[i]) - el0);
  if (v <= 0.0 || (v >= 1.0 && !(i == 3 && uFix.y > 0.5))) return vec4(0.0);
  if(i == 3 && uFix.y > 0.5) v = min(v, 1.0 - 0.5 / float(textureSize(uCloudLayer3, 0).y));
  float period = i == 3 && uFix.y > 0.5 ? 6.28318530718 : CLOUD_LAYER_PERIOD[i];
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
  float sculptLight = uV4.y * smoothstep(0.50,0.95,uCloudMacro.x);
  float realW = uStyleWeights.x;
  float dramW = uStyleWeights.y;
  float paintW = uStyleWeights.z;

  float g = clamp(s.g / max(s.a, 1e-4), 0.0, 1.0);
  // Dramatic deepens cloud undersides and sharpens sunlit crests; Painterly lifts warm bounce & silver rims.
  vec3 ambBot = uCloudAmbBottom * (0.95 * realW + 0.56 * dramW + 1.18 * paintW);
  vec3 ambTop = uCloudAmbTop * (0.96 * realW + 0.88 * dramW + 1.12 * paintW);
  ambBot *= mix(vec3(1.0),vec3(0.52,0.65,0.85),sculptLight);
  vec3 amb = mix(ambBot, ambTop, g) * (0.62 + 0.38 * g)
           + uCloudBounce * ((1.0 - g) * (1.0 - g)) * (0.9 * realW + 0.65 * dramW + 1.35 * paintW);

  float ph = mix(0.42, phase, gain);
  // Soft-compress extreme forward-scattering spikes near the sun so sunset clouds keep sculpted golden relief instead of clipping flat white.
  ph = ph / (1.0 + 0.28 * max(ph, 0.0));
  float sunBoost = (0.90 * realW + 1.16 * dramW + 1.04 * paintW) * mix(1.0,mix(0.36,0.92,sculptLight),uAtmosphereExt.y);
  float direct = s.r * (0.52 + 0.96 * ph) * sunBoost;
  direct = mix(direct, pow(max(direct, 0.0), 1.14) * 1.10, dramW);
  float rimTerm = s.b * (silver * gain) * (0.68 * realW + 1.08 * dramW + 1.45 * paintW) * mix(1.0,mix(0.32,0.85,sculptLight),uAtmosphereExt.y);
  rimTerm = rimTerm / (1.0 + 0.45 * max(rimTerm, 0.0));
  vec3 sunTint = mix(uCloudSunColor, uCloudSunColor * vec3(1.04, 1.00, 0.93), paintW);
  return sunTint * (direct + rimTerm) + amb * s.a;
}

// Linear HDR sky radiance; .a is combined cloud opacity.
vec4 sampleBakedSkyRGBA(vec3 dir) {
  vec3 d = dir * inversesqrt(max(dot(dir, dir), 1e-12));
  float mu = dot(d, uSunDir);
  vec3 col = cloudSkyGradient(d, mu);
  if (uCloudsEnabled < 0.5 || d.y <= -0.0299 || (uFix.x < 0.5 && abs(d.y) > 0.9995)) return vec4(col, 0.0);
  float el = asin(clamp(d.y, -1.0, 1.0));
  float az = uFix.x > 0.5 && length(d.xz) < 1e-5 ? 0.0 : atan(d.x, -d.z);
  float phase = 0.72 * cloudHg(mu, 0.72) * uCloudLook.x + 0.28 * cloudHg(mu, -0.25);
  float silver = 0.045 * uCloudLook.x * cloudHg(mu, 0.83);
  float T = 1.0;
  float ovc = uAtmosphereExt.y;
  float cov = uCloudMacro.x;
  float sculpt = uV4.y * smoothstep(0.50,0.95,cov);
  vec3 aerial = col;
  float deckBoost = uCloudMacro.y;
  // Seeded domain-warped 3D-lit macro cloud-continent ceiling:
  // - Low coverage: transparent (pure azure + sculpted isolated clouds).
  // - High coverage (0.75-1.0) or sky_sea_deck/overcast: broad billowing cloud continents with bright silver-lined crevices & sunlit breaks.
  float covDeck = smoothstep(0.42, 0.96, cov);
  float deckPresence = uCloudDeckEnabled * clamp(covDeck * 0.96 + deckBoost * (0.28 + 0.58 * cov) + ovc * 0.92, 0.0, 1.0);
  if (deckPresence > 0.01 && d.y > -0.02) {
    float dy = mix(max(d.y,0.042),sqrt(d.y*d.y+0.13),sculpt);
    vec2 domeP = d.xz / (dy + 0.15) * 1.24 - uWindVec.xy * (uWindVec.w * 0.0014) + uCloudMacro.zw;
    domeP *= mix(1.0,1.65,sculpt);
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
    thresh = mix(thresh,0.43,sculpt);
    billow += sculpt*(0.12*(1.0-abs(midM*2.0-1.0))-0.10);
    float softEdge = mix(0.20, 0.15, ovc);
    float mask = smoothstep(thresh, thresh + softEdge, billow);
    float deckAlpha = clamp(mask * deckPresence * mix(smoothstep(-0.02,0.055,d.y),smoothstep(0.0087,0.131,d.y),uV4.x), 0.0, mix(0.95, 0.98, ovc));

    // Analytic 3D sun-direction gradient lighting across cloud continents (creamy sunlit crests vs cool shadowed bellies).
    vec2 sunStep = uSunDir.xz * 0.22;
    float billowSun = skyFbm2((domeP + sunStep) * 0.92 + warp * 0.98) * 0.58
                    + skyFbm2((domeP + sunStep) * 2.55 - warp * 0.62 + vec2(11.4, -7.8)) * 0.42;
    float slopeLit = clamp(0.46 + (billow - billowSun) * 6.2, 0.0, 1.0);
    float thickness = smoothstep(thresh, min(0.95, thresh + 0.42), billow);
    float dramW = uStyleWeights.y;
    float paintW = uStyleWeights.z;

    vec3 ambBot = uCloudAmbBottom * (0.86 + 0.22 * paintW - 0.30 * dramW);
    ambBot *= mix(vec3(1.0),vec3(0.66,0.76,0.91),sculpt);
    vec3 ambTop = uCloudAmbTop * (1.12 + 0.16 * paintW);
    vec3 deckCol = mix(ambBot, ambTop, mix(0.18, 0.96, slopeLit * (1.0 - thickness * 0.38)));

    // Direct sunlit billows on top/facing flanks (compressed softly so bright clouds never clip flat white).
    float directAmt = (0.22 + 0.78 * slopeLit) * (0.34 + 0.66 * (1.0 - thickness * 0.46)) * mix(1.0,mix(0.28,0.82,sculpt),ovc);
    float phSoft = phase / (1.0 + 0.35 * max(phase, 0.0));
    deckCol += uCloudSunColor * (directAmt * (0.42 + 0.32 * phSoft) * (0.95 + 0.24 * dramW));

    // Luminous silver-lined crevices & backlit sunlit breaks along cloud edges!
    float crevice = smoothstep(thresh - 0.03, thresh + 0.09, billow)
                  * (1.0 - smoothstep(thresh + 0.09, thresh + 0.26, billow));
    float backRim = 0.48 + 1.35 * pow(max(mu, 0.0), 3.0) + 0.24 * cloudHg(mu, 0.66);
    backRim = backRim / (1.0 + 0.38 * backRim);
    deckCol += uCloudSunColor * (crevice * backRim * mix(0.88,mix(0.18,0.82,sculpt),ovc) * (0.95 + 0.25 * paintW + 0.20 * dramW));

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
    deckCol = mix(deckCol,aerial,uV4.x*(1.0-smoothstep(0.0087,0.131,d.y)));
    if(uV5.x<0.5) col = mix(col, deckCol, deckAlpha);
    T *= (1.0 - deckAlpha * 0.85);
  }

  for (int i = 0; i < 4; ++i) {
    if(uV5.x>0.5 && i==2) continue;
    vec4 s = cloudLayerSample(i, az, el);
    if (s.a <= 1e-4) continue;
    // Soften discrete cumulus lobes into the continuous stratocumulus ceiling during heavy overcast/rain/snow.
    float layerFade = mix(1.0, i == 0 ? mix(0.85, 0.25, uCloudDeckEnabled) : 0.62, ovc);
    s *= mix(layerFade,1.0,sculpt);
    s *= mix(1.0,smoothstep(-0.012,0.115,d.y),(uV5.x>0.5?0.0:uV4.x));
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
  float sculptLight = uV4.y * smoothstep(0.50,0.95,uCloudMacro.x);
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
var SNIPPET_UNIFORMS = [
  "uCloudLayer0",
  "uCloudLayer1",
  "uCloudLayer2",
  "uCloudLayer3",
  "uCloudShadowMap",
  "uLayerShift",
  "uSunDir",
  "uMoonDir",
  "uMoonColor",
  "uWindVec",
  "uGroundFog",
  "uSkyTint",
  "uHaze",
  "uStyleWeights",
  "uCloudsEnabled",
  "uCloudDeckEnabled",
  "uCloudZenith",
  "uCloudMid",
  "uCloudHorizon",
  "uCloudHaze",
  "uCloudSunColor",
  "uCloudAmbTop",
  "uCloudAmbBottom",
  "uCloudBounce",
  "uCloudSunGlow",
  "uCloudLook",
  "uCloudShadowShift",
  "uWeatherEnv",
  "uAtmosphereExt",
  "uSeasonTint",
  "uCloudMacro"
];
var FULLSCREEN_VERTEX = `#version 300 es
precision highp float;
out vec2 vNdc;
void main() {
  vec2 p = vec2(float((gl_VertexID << 1) & 2), float(gl_VertexID & 2));
  vNdc = p * 2.0 - 1.0;
  gl_Position = vec4(vNdc, 0.0, 1.0);
}`;
var SKY_BACKDROP_VERTEX = `#version 300 es
precision highp float;
out vec2 vNdc;
void main() {
  vec2 p = vec2(float((gl_VertexID << 1) & 2), float(gl_VertexID & 2));
  vNdc = p * 2.0 - 1.0;
  gl_Position = vec4(vNdc, 1.0, 1.0);
}`;
var SKY_BACKDROP_FRAGMENT = `#version 300 es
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
var MIX_FRAGMENT = `#version 300 es
precision highp float;
uniform sampler2D uA;
uniform sampler2D uB;
uniform float uMix;
out vec4 outColor;
void main() {
  ivec2 p = ivec2(gl_FragCoord.xy);
  outColor = mix(texelFetch(uA, p, 0), texelFetch(uB, p, 0), uMix);
}`;
var DEBUG_LAYER_FRAGMENT = `#version 300 es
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
var PRECIP_VERTEX = `#version 300 es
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
var PRECIP_FRAGMENT = `#version 300 es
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

// agents-plugin-tool/frontend/src/scenery/sky-shaders-bake.ts
var NOISE_FRAGMENT = `#version 300 es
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
var FIELD = `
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
uniform float uSculpt;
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
  float coalesce = mix(uMacroParams.z,min(uMacroParams.z,0.35),uSculpt);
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
var HERO_FRAGMENT = `#version 300 es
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
uniform vec2 uV4;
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
  if (uBank <= 0.0 || el > mix(0.05,0.14,uV4.x)) return vec4(0.0);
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
  float aa = mix(0.0026,0.015,uV4.x);
  float a = smoothstep(-aa * 0.6, aa * 0.9, inside) * uBank * 0.78;
  float h = clamp(e / max(top, 1e-4), 0.0, 1.0);
  float rim = 1.0 - smoothstep(0.0, aa * 2.5, inside);
  return vec4(0.08 + 0.16 * h, 0.24 + 0.5 * smoothstep(0.1, 1.0, h), 0.2 + 0.6 * rim, 1.0) * a;
}
vec4 veilSheet(vec3 dir, float az, float ce) {
  if (uVeil.w <= 0.0 || dir.y < mix(0.025,0.001,uV4.x)) return vec4(0.0);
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
  a = clamp(a * smoothstep(mix(0.025,0.001,uV4.x),0.16,dir.y), 0.0, 0.8);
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
var PUFF_FRAGMENT = `#version 300 es
${FIELD}
#define MAX_STEPS 96
#define MAX_RINGS 3
uniform vec4 uRings[MAX_RINGS];
uniform int uRingCount;
uniform vec4 uField;
uniform vec3 uSunW;
uniform float uTheta;
uniform float uSunScale;
uniform float uOverheadSpread;
uniform vec3 uV5;
uniform vec2 uV4;
uniform vec4 uFix;
uniform vec4 uTune;
uniform vec3 uTuneExtra;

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

  bool unified = uV5.x>0.5;
  bool overhead = uFix.y > 0.5 && uElRange.y > 1.5;
  float rStart = overhead ? 0.0 : uRings[0].x;
  float rEnd = uRings[0].y;
  float rFadeIn = uRings[0].w * uTune.y;
  float rFadeOut = uRings[0].w * uTune.y;
  for (int j = 1; j < MAX_RINGS; ++j) {
    if (j < uRingCount) {
      rEnd = uRings[j].y;
      rFadeOut = uRings[j].w * uTune.y;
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

  float elevSpread = smoothstep(0.16, 0.68, dir.y) * (1.0 - 0.45 * smoothstep(0.84, 0.99, dir.y));
  float ovBoost = (unified ? clamp(uOverheadSpread, 0.0, 1.5) : 0.0) * elevSpread;
  float ovLift = 1.0 + 0.12 * ovBoost * smoothstep(0.25, 0.65, dir.y);
  float slabTop = uLocal.x + (uLocal.y * ovLift * mix(1.0,1.65,mix(uMacroParams.z,min(uMacroParams.z,0.30),uSculpt)) * uLocal.z + uOptics.y * 0.6) / fs;
  float tIn = max(tAtAltitude(uLocal.x - 20.0, dir.y), (rStart <= 0.0 ? 0.0 : rStart / max(ce, 1e-7)));
  float tOut = min(tAtAltitude(slabTop, dir.y), rEnd / ce);

  vec4 acc = vec4(0.0);
  float T = 1.0;
  vec3 N = vec3(0.0, 1.0, 0.0);
  bool haveN = false;
  float rimF = 0.0;
  bool fine = uQuality.z > 0;
  float jitter = fract(52.9829189 * fract(dot(gl_FragCoord.xy + uSeedOffset.xy * 91.0, vec2(0.06711056,0.00583715))));
  if(unified) {rStart=0.0;rEnd=50000.0;tIn=max(0.0,tAtAltitude(uLocal.x-20.0,dir.y));tOut=min(50000.0,tAtAltitude(slabTop,dir.y));}
  float t = tIn + (uFix.z > 0.5 && !unified ? jitter * 18.0 / fs : 0.0);
  float run = 0.0;
  vec4 lastS = vec4(0.0);
  bool inCloud = false;
  float lastWr = 0.0;
  for (int it = 0; it < MAX_STEPS; ++it) {
    if (it >= uQuality.x || t > tOut || T < 0.015) break;
    float nextT=t;
    if(unified) {
      float n=float(uQuality.x);
      float a=float(it)/n,b=float(it+1)/n;
      float span=max(0.0,tOut-tIn);
      float ta=tIn+span*(exp(3.0*a)-1.0)/(exp(3.0)-1.0);
      nextT=tIn+span*(exp(3.0*b)-1.0)/(exp(3.0)-1.0);
      t=0.5*(ta+nextT);
    }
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
    vec2 pXZ = (unified || overhead) ? dir.xz * t : r2 * (rh * kRad);
    float big = textureLod(uNoise, vec3(pXZ.x * 0.000032 + 0.37 + uSeedOffset.z, uField.w + uSeedOffset.y * 0.25, pXZ.y * 0.000032 + uSeedOffset.x), 1.0).b;
    float warpedRh = rh + (big - 0.5) * uTune.z * rFadeOut * 2.0;
    wr = smoothstep(rStart, rStart + rFadeIn, warpedRh) * (1.0 - smoothstep(rEnd - rFadeOut, rEnd, warpedRh));
    if(overhead) wr = 1.0 - smoothstep(rEnd-rFadeOut,rEnd,warpedRh);
    if(unified) wr=1.0-smoothstep(32000.0,50000.0,t);
    float bigMask = mix(smoothstep(0.36, 0.62, big), smoothstep(0.06, 0.36, big), uMacroParams.z);
    bigMask = mix(bigMask, smoothstep(0.15, 0.44, big), clamp(0.75 * ovBoost, 0.0, 0.92));
    // Keep shape continuous; the radial window belongs to optical density below.
    gLocalScale = mix(1.0, bigMask, mix(0.80, 0.38, uMacroParams.z));
    vec3 pf = vec3(pXZ.x * fs + uField.y, uLocal.x + (y - uLocal.x) * fs, pXZ.y * fs + uField.z);
    if(unified || overhead) { sFieldA = uSunW * fs; sFieldB = sFieldA; wB = 0.0; muA = dot(dir,uSunW); }
    float edgeF = edge * fs * (1.0 + uTune.w * 2.0) * mix(1.0, 1.28, clamp(0.75 * ovBoost, 0.0, 1.0));
    float hf;
    float d = localSDF(pf, fp * fs, fine, edgeF, hf);
    // Fade extinction directly: coalesced cells can stay dense at tiny radii.
    float dens = clamp(-d / edgeF, 0.0, 1.0) * wr * mix(1.0, 1.28, clamp(0.75 * ovBoost, 0.0, 1.0)) * uTuneExtra.x * (1.0 - uTune.w * smoothstep(slabTop - 500.0, slabTop, y));
    if (dens > 0.003) {
      float ds = unified ? 2.0*(nextT-t) : clamp(edge * 0.7 + run * 0.2, 18.0 / fs, 420.0 / fs);
      if (uFix.z > 0.5 && !unified) ds = min(ds, max(0.0,tOut-t));
      if ((!haveN || (overhead && !unified)) && dens > 0.18) {
        vec3 gN = localNormalF(pf, fp * fs, edgeF);
        N = normalize(vec3(dot(gN.xz, t2), gN.y, dot(gN.xz, r2) * kRad));
        if(unified || overhead) { N = normalize(gN); vL = dir; sLA = uSunW; }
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
      sunT *= mix(unified ? 1.0 : uSunScale, 1.0, (unified?0.0:uTune.x) * smoothstep(rEnd - rFadeOut, rEnd, rh));
      vec4 S = vec4(sunT, g, rim, 1.0) * (unified ? exp(-t/18000.0) : exp(-hazeOD(t, dir.y)));
      float a = 1.0 - exp(-dens * uOptics.z * ds);
      acc += T * a * S;
      T *= 1.0 - a;
      run += ds;
      t = unified ? nextT : t+ds;
      lastS = S;
      lastWr = wr;
      inCloud = true;
    } else {
      run = 0.0;
      inCloud = false;
      t = unified ? nextT : t+max(d / fs * 0.6, max(fp * 0.5, 8.0));
    }
  }
  if (uFix.z < 0.5 && inCloud && T > 0.015 && t <= tOut) {
    // Preserve the radial dissolve when the march exhausts its step budget.
    acc += T * lastS * lastWr;
    T *= 1.0 - lastWr;
  }
  acc *= uTuneExtra.y;
  outColor = clamp(acc * (uAlphaScale * ((unified || overhead) ? 1.0 : topFade())), 0.0, 1.0);
}`;
var CIRRUS_FRAGMENT = `#version 300 es
${FIELD}
uniform float uOverheadSpread;
uniform vec3 uV5;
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
  bool organic=uV5.y>0.0;
  vec2 w=vec2(textureLod(uNoise,vec3(X*0.7,0.19,r/21000.0),2.0).b,
              textureLod(uNoise,vec3(X*0.9,0.73,r/17000.0),2.0).b)-0.5;
  float shear = organic ? w.x*2.0 : r/9000.0;
  if(organic) {X+=w.y*0.38;r+=w.x*4200.0;}
  float n1 = textureLod(uNoise, vec3(X * 3.0 + shear * 0.35 + uCirrus.y + uSeedOffset.x, 0.23 + uSeedOffset.y * 0.3, r / 7000.0 + uCirrus.z + uSeedOffset.z), lod).b;
  float n2 = textureLod(uNoise, vec3(X * (organic?5.5:12.0) + shear * 1.4 + uSeedOffset.z, 0.57 + uSeedOffset.y * 0.2, r / (organic?3800.0:1750.0) + uSeedOffset.x), lod + 0.5).b;
  float strands = organic ? n1*0.80+n2*0.20 : n1*0.62+n2*0.38;
  float field = textureLod(uNoise, vec3(X + 0.3 + uSeedOffset.x * 0.7, 0.41, r / 60000.0 + uSeedOffset.z * 0.7), 2.0).b;
  float cBoost = max(uMacroParams.w, 0.25);
  float a = smoothstep(mix(0.55, 0.44, clamp(cBoost - 1.0, 0.0, 1.0)), 0.82, strands)
          * smoothstep(mix(0.44, 0.30, clamp(cBoost - 1.0, 0.0, 1.0)), 0.62, field) * uCirrus.x * cBoost;
  if(organic) {
    vec2 mw = vec2(
      textureLod(uNoise, vec3(X * 0.22, 0.11, r / 26000.0), 1.0).b,
      textureLod(uNoise, vec3(X * 0.31 + 4.7, 0.67, r / 23000.0 + 2.3), 1.0).b
    ) - 0.5;
    float cluster = textureLod(uNoise, vec3(X * 0.5 + mw.x * 0.95 + uSeedOffset.x, 0.37, r / 18000.0 + mw.y * 0.95 + uSeedOffset.z), 1.0).b;
    field = textureLod(uNoise, vec3(X + mw.x * 0.7 + 0.3 + uSeedOffset.x * 0.7, 0.41, r / 60000.0 + mw.y * 0.7 + uSeedOffset.z * 0.7), 2.0).b;
    float sparse=uV5.z;
    a=smoothstep(mix(0.48,0.70,sparse),0.88,strands)
      *smoothstep(mix(0.40,0.64,sparse),0.82,field)
      *smoothstep(0.22,0.76,cluster)*uCirrus.x*0.85*uV5.y;
  }
  a = clamp(a * smoothstep(0.025, 0.16, sy), 0.0, 0.86) * uAlphaScale * topFade();
  outColor = vec4(0.30, 0.88, 0.45, 1.0) * a;
}`;
var SHADOW_FRAGMENT = `#version 300 es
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
var BASELINE_PUFF = `#version 300 es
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
  float lastWr = 0.0;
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
    // Keep shape continuous; the radial window belongs to optical density below.
    gLocalScale = mix(1.0, bigMask, mix(0.80, 0.38, uMacroParams.z));
    vec3 pf = vec3(pXZ.x * fs + uField.y, uLocal.x + (y - uLocal.x) * fs, pXZ.y * fs + uField.z);
    float edgeF = edge * fs;
    float hf;
    float d = localSDF(pf, fp * fs, fine, edgeF, hf);
    // Fade extinction directly: coalesced cells can stay dense at tiny radii.
    float dens = clamp(-d / edgeF, 0.0, 1.0) * wr;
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
      lastWr = wr;
      inCloud = true;
    } else {
      run = 0.0;
      inCloud = false;
      t += max(d / fs * 0.6, max(fp * 0.5, 8.0));
    }
  }
  if (inCloud && T > 0.015 && t <= tOut) {
    // Preserve the radial dissolve when the march exhausts its step budget.
    acc += T * lastS * lastWr;
    T *= 1.0 - lastWr;
  }
  acc.r *= uSunScale;
  outColor = clamp(acc * (uAlphaScale * topFade()), 0.0, 1.0);
}`;

// agents-plugin-tool/frontend/src/scenery/math-utils.ts
var DEG2 = Math.PI / 180;
var TAU = Math.PI * 2;
var clamp = (x, lo, hi) => x < lo ? lo : x > hi ? hi : x;
function dampAngle(current, target, dt) {
  const next = current + (target - current) * (1 - Math.exp(-5 * clamp(finite(dt, 0), 0, 0.1)));
  return Math.abs(target - next) < 1e-5 ? target : next;
}
var lerp = (a, b, t) => a + (b - a) * t;
var mod = (x, m) => (x % m + m) % m;
var finite = (x, fb) => Number.isFinite(x) ? x : fb;
function smoothstep(e0, e1, x) {
  const t = clamp((x - e0) / (e1 - e0), 0, 1);
  return t * t * (3 - 2 * t);
}
function smax(a, b, k) {
  const h = clamp(0.5 + 0.5 * (a - b) / k, 0, 1);
  return lerp(b, a, h) + k * h * (1 - h);
}
function normalize3(v) {
  const l = Math.hypot(v[0], v[1], v[2]) || 1;
  return [v[0] / l, v[1] / l, v[2] / l];
}
function cross3(a, b) {
  return [
    a[1] * b[2] - a[2] * b[1],
    a[2] * b[0] - a[0] * b[2],
    a[0] * b[1] - a[1] * b[0]
  ];
}
function dot3(a, b) {
  return a[0] * b[0] + a[1] * b[1] + a[2] * b[2];
}
function sub3(a, b) {
  return [a[0] - b[0], a[1] - b[1], a[2] - b[2]];
}
function mat4Perspective(fovYRad, aspect, near, far) {
  const f = 1 / Math.tan(fovYRad * 0.5);
  const nf = 1 / (near - far);
  const out = new Float32Array(16);
  out[0] = f / Math.max(aspect, 1e-4);
  out[5] = f;
  out[10] = (far + near) * nf;
  out[11] = -1;
  out[14] = 2 * far * near * nf;
  return out;
}
function mat4LookAt(eye, target, worldUp = [0, 1, 0]) {
  const f = normalize3(sub3(target, eye));
  const r = normalize3(cross3(f, worldUp));
  const u = cross3(r, f);
  const out = new Float32Array(16);
  out[0] = r[0];
  out[4] = r[1];
  out[8] = r[2];
  out[12] = -dot3(r, eye);
  out[1] = u[0];
  out[5] = u[1];
  out[9] = u[2];
  out[13] = -dot3(u, eye);
  out[2] = -f[0];
  out[6] = -f[1];
  out[10] = -f[2];
  out[14] = dot3(f, eye);
  out[15] = 1;
  return { mat: out, forward: f, right: r, up: u };
}
function mat4Multiply(a, b) {
  const out = new Float32Array(16);
  for (let col = 0; col < 4; col++) {
    const c = col * 4;
    const b0 = b[c], b1 = b[c + 1], b2 = b[c + 2], b3 = b[c + 3];
    out[c] = a[0] * b0 + a[4] * b1 + a[8] * b2 + a[12] * b3;
    out[c + 1] = a[1] * b0 + a[5] * b1 + a[9] * b2 + a[13] * b3;
    out[c + 2] = a[2] * b0 + a[6] * b1 + a[10] * b2 + a[14] * b3;
    out[c + 3] = a[3] * b0 + a[7] * b1 + a[11] * b2 + a[15] * b3;
  }
  return out;
}
function buildCamera({ eye, yaw = 0, pitch = 0, fovYDeg = 50, width = 1280, height = 720, near = 0.35, far = 2e4 }) {
  const aspect = width / Math.max(1, height);
  const fovY = fovYDeg * DEG2;
  const cp = Math.cos(pitch), sp = Math.sin(pitch);
  const sy = Math.sin(yaw), cy = Math.cos(yaw);
  const forward = [sy * cp, sp, -cy * cp];
  const target = [eye[0] + forward[0], eye[1] + forward[1], eye[2] + forward[2]];
  const proj = mat4Perspective(fovY, aspect, near, far);
  const look = mat4LookAt(eye, target);
  const viewProj = mat4Multiply(proj, look.mat);
  const tanHalfY = Math.tan(fovY * 0.5);
  const tanHalfX = tanHalfY * aspect;
  return {
    eye: [eye[0], eye[1], eye[2]],
    forward: look.forward,
    right: look.right,
    up: look.up,
    yaw,
    pitch,
    fovY,
    aspect,
    near,
    far,
    tanHalfY,
    tanHalfX,
    width,
    height,
    proj,
    view: look.mat,
    viewProj
  };
}
function mulberry32(seed) {
  let a = seed >>> 0;
  return () => {
    a |= 0;
    a = a + 1831565813 | 0;
    let t = Math.imul(a ^ a >>> 15, 1 | a);
    t = t + Math.imul(t ^ t >>> 7, 61 | t) ^ t;
    return ((t ^ t >>> 14) >>> 0) / 4294967296;
  };
}
function createNoise2D(seed) {
  const s = seed * 1664525 + 1013904223 >>> 0;
  function hash(ix, iz) {
    let h = Math.imul(ix | 0, 374761393) + Math.imul(iz | 0, 668265263) + s | 0;
    h = Math.imul(h ^ h >>> 13, 1274126177);
    return ((h ^ h >>> 16) >>> 0) / 4294967296;
  }
  return function noise2(x, z) {
    const ix = Math.floor(x), iz = Math.floor(z);
    const fx = x - ix, fz = z - iz;
    const ux = fx * fx * (3 - 2 * fx);
    const uz = fz * fz * (3 - 2 * fz);
    const a = hash(ix, iz);
    const b = hash(ix + 1, iz);
    const c = hash(ix, iz + 1);
    const d = hash(ix + 1, iz + 1);
    return a + (b - a) * ux + (c - a + (a - b - c + d) * ux) * uz;
  };
}
function fbm2D(noise, x, z, octaves = 4) {
  let sum = 0, amp = 0.5, freq = 1, norm = 0;
  for (let i = 0; i < octaves; i++) {
    sum += amp * (noise(x * freq, z * freq) * 2 - 1);
    norm += amp;
    amp *= 0.5;
    freq *= 2.03;
  }
  return sum / norm;
}
function ridged2D(noise, x, z, octaves = 5) {
  let sum = 0, amp = 0.5, freq = 1, weight = 1, norm = 0;
  for (let i = 0; i < octaves; i++) {
    let n = 1 - Math.abs(noise(x * freq, z * freq) * 2 - 1);
    n = n * n * weight;
    weight = clamp(n * 1.85, 0, 1);
    sum += n * amp;
    norm += amp;
    amp *= 0.5;
    freq *= 2.07;
  }
  return sum / norm;
}
function compileProgram(gl, vsSrc, fsSrc, label) {
  return runInitSync(compileProgramSteps(gl, vsSrc, fsSrc, label));
}
function* compileProgramSteps(gl, vsSrc, fsSrc, label, parallel) {
  const program = gl.createProgram();
  const shaders = [];
  let complete = false;
  try {
    for (const [type, src] of [[gl.VERTEX_SHADER, vsSrc], [gl.FRAGMENT_SHADER, fsSrc]]) {
      const sh = gl.createShader(type);
      shaders.push(sh);
      gl.shaderSource(sh, src);
      gl.compileShader(sh);
      gl.attachShader(program, sh);
    }
    gl.linkProgram(program);
    yield label + " compile";
    if (parallel) {
      while (!gl.getProgramParameter(program, parallel.COMPLETION_STATUS_KHR)) yield label + " wait";
    }
    for (const sh of shaders) {
      if (!gl.getShaderParameter(sh, gl.COMPILE_STATUS) && !gl.isContextLost()) {
        throw new Error(label + " compile error: " + gl.getShaderInfoLog(sh));
      }
    }
    if (!gl.getProgramParameter(program, gl.LINK_STATUS) && !gl.isContextLost()) {
      throw new Error(label + " link error: " + gl.getProgramInfoLog(program));
    }
    const u = {};
    const count = gl.getProgramParameter(program, gl.ACTIVE_UNIFORMS) || 0;
    for (let i = 0; i < count; i++) {
      const info = gl.getActiveUniform(program, i);
      if (!info) continue;
      const name = info.name.replace(/\[0\]$/, "");
      u[name] = gl.getUniformLocation(program, name);
    }
    yield label + " uniforms";
    complete = true;
    return { program, u };
  } finally {
    if (!complete) gl.deleteProgram(program);
    for (const sh of shaders) gl.deleteShader(sh);
  }
}

// agents-plugin-tool/frontend/src/scenery/sky-presets.ts
var SKY_STYLES = Object.freeze({
  realistic: { id: "realistic", label: "\uC2E4\uC0AC", weights: [1, 0, 0] },
  dramatic: { id: "dramatic", label: "\uB4DC\uB77C\uB9C8\uD2F1", weights: [0, 1, 0] },
  painterly: { id: "painterly", label: "\uD68C\uD654\uD48D", weights: [0, 0, 1] }
});
var SKY_ARCHETYPES = Object.freeze({
  auto: { id: "auto", label: "\uC790\uB3D9(\uC2DC\uB4DC)" },
  mega_anvil: { id: "mega_anvil", label: "\uAC70\uB300 \uBAA8\uB8E8\uC6B4" },
  cumulus_street: { id: "cumulus_street", label: "\uC911\uC559 \uAD6C\uB984\uAE38" },
  billowing_wall: { id: "billowing_wall", label: "\uAD11\uD3ED \uBB49\uAC8C\uBCBD" },
  sky_sea_deck: { id: "sky_sea_deck", label: "\uAD6C\uB984 \uBC14\uB2E4" },
  flanking_drama: { id: "flanking_drama", label: "\uBE44\uB300\uCE6D \uC801\uB780\uC6B4" },
  high_cirrus_scattered: { id: "high_cirrus_scattered", label: "\uC0C1\uCE35 \uAD8C\uC6B4" },
  alpine_lenticular: { id: "alpine_lenticular", label: "\uC0B0\uC545 \uB80C\uC988\uC6B4" }
});
var CONCRETE_ARCHETYPES = Object.freeze([
  "mega_anvil",
  "cumulus_street",
  "billowing_wall",
  "sky_sea_deck",
  "flanking_drama",
  "high_cirrus_scattered",
  "alpine_lenticular"
]);
var WEATHER_ARCHETYPE_POOLS = Object.freeze({
  clear: ["high_cirrus_scattered", "alpine_lenticular", "cumulus_street", "flanking_drama"],
  partly_cloudy: CONCRETE_ARCHETYPES,
  overcast: ["sky_sea_deck", "billowing_wall", "mega_anvil", "cumulus_street"],
  fog: ["sky_sea_deck", "high_cirrus_scattered", "alpine_lenticular", "billowing_wall"],
  rain: ["billowing_wall", "sky_sea_deck", "mega_anvil", "flanking_drama"],
  thunderstorm: ["mega_anvil", "billowing_wall", "flanking_drama"],
  snow: ["sky_sea_deck", "billowing_wall", "alpine_lenticular", "cumulus_street"]
});
function defaultDailySeed(date = /* @__PURE__ */ new Date()) {
  const y = date.getFullYear();
  const m = date.getMonth() + 1;
  const d = date.getDate();
  return y * 1e4 + m * 100 + d;
}
function normalizeSeed(value) {
  const n = Math.trunc(Number(value));
  if (!Number.isFinite(n)) return defaultDailySeed();
  const u = (Math.abs(n) >>> 0) % 2147483647;
  return u === 0 ? 1 : u;
}
function hashSeed(seed, salt = 0) {
  let h = (seed >>> 0 ^ salt >>> 0 ^ 2654435769) >>> 0;
  h = Math.imul(h ^ h >>> 16, 2246822507) >>> 0;
  h = Math.imul(h ^ h >>> 13, 3266489909) >>> 0;
  return (h ^ h >>> 16) >>> 0;
}
function weatherSalt(weather) {
  let h = 2166136261 >>> 0;
  const s = String(weather || "partly_cloudy");
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i);
    h = Math.imul(h, 16777619) >>> 0;
  }
  return h;
}
function resolveArchetype(seed, archetype, weather) {
  if (typeof archetype === "string" && archetype !== "auto" && SKY_ARCHETYPES[archetype]) {
    return archetype;
  }
  const pool = WEATHER_ARCHETYPE_POOLS[weather] || CONCRETE_ARCHETYPES;
  const idx = hashSeed(seed, weatherSalt(weather)) % pool.length;
  return pool[idx];
}
function seedOffsetsFor(seed) {
  const rng = mulberry32(hashSeed(seed, 5370206));
  return {
    uv: [rng(), rng(), rng()],
    azPhase: rng() * TAU,
    macroPhase: [rng() * 14 - 7, rng() * 14 - 7],
    puff2: [Math.round((rng() - 0.5) * 9e3), Math.round((rng() - 0.5) * 9e3)],
    puff3: [Math.round((rng() - 0.5) * 9e3), Math.round((rng() - 0.5) * 9e3)]
  };
}
function archetypeTraits(resolvedArch, coverage, weather) {
  const cov = clamp(coverage, 0, 1);
  let coalesce = smoothstep(0.4, 0.94, cov);
  let deckBoost = 0;
  let cirrusBoost = 1;
  let bankScale = 1;
  if (resolvedArch === "sky_sea_deck") {
    deckBoost = 0.72;
    coalesce = clamp(coalesce + 0.24, 0, 1);
    bankScale = 1.25;
  } else if (resolvedArch === "billowing_wall") {
    deckBoost = 0.34;
    coalesce = clamp(coalesce + 0.16, 0, 1);
    bankScale = 1.2;
  } else if (resolvedArch === "mega_anvil") {
    deckBoost = 0.14;
    cirrusBoost = 1.15;
    bankScale = 0.92;
  } else if (resolvedArch === "cumulus_street") {
    deckBoost = 0.12;
    cirrusBoost = 0.95;
    bankScale = 0.85;
  } else if (resolvedArch === "flanking_drama") {
    deckBoost = 0.08;
    cirrusBoost = 1.05;
    bankScale = 0.78;
  } else if (resolvedArch === "high_cirrus_scattered") {
    deckBoost = 0;
    cirrusBoost = 2.15;
    bankScale = 0.48;
  } else if (resolvedArch === "alpine_lenticular") {
    deckBoost = 0.06;
    cirrusBoost = 1.32;
    bankScale = 0.58;
  }
  if (weather === "overcast" || weather === "rain" || weather === "thunderstorm") {
    coalesce = clamp(coalesce + 0.22, 0, 1);
    deckBoost = Math.max(deckBoost, 0.42);
  } else if (weather === "snow") {
    coalesce = clamp(coalesce + 0.18, 0, 1);
    deckBoost = Math.max(deckBoost, 0.38);
  }
  return { deckBoost, coalesce, cirrusBoost, bankScale };
}
var WEATHER_MODES = Object.freeze({
  clear: {
    id: "clear",
    label: "\uB9D1\uC74C",
    preset: "summer",
    coverage: 0.16,
    cloudBaseM: 1550,
    windSpeed: 4.5,
    windAngleDeg: 58,
    haze: 0.78,
    overcast: 0,
    fogBoost: 0,
    wetness: 0,
    snowCover: 0,
    precipType: 0,
    precipIntensity: 0,
    visibilityKm: 32
  },
  partly_cloudy: {
    id: "partly_cloudy",
    label: "\uAD6C\uB984 \uC870\uAE08",
    preset: "summer",
    coverage: 0.38,
    cloudBaseM: 1250,
    windSpeed: 7.5,
    windAngleDeg: 64,
    haze: 1,
    overcast: 0,
    fogBoost: 0,
    wetness: 0,
    snowCover: 0,
    precipType: 0,
    precipIntensity: 0,
    visibilityKm: 20
  },
  overcast: {
    id: "overcast",
    label: "\uD750\uB9BC",
    preset: "storm",
    coverage: 0.88,
    cloudBaseM: 940,
    windSpeed: 8.5,
    windAngleDeg: 52,
    haze: 1.32,
    overcast: 0.86,
    fogBoost: 0.14,
    wetness: 0.14,
    snowCover: 0,
    precipType: 0,
    precipIntensity: 0,
    visibilityKm: 9
  },
  fog: {
    id: "fog",
    label: "\uC548\uAC1C",
    preset: "breeze",
    coverage: 0.62,
    cloudBaseM: 860,
    windSpeed: 2.4,
    windAngleDeg: 40,
    haze: 1.85,
    overcast: 0.62,
    fogBoost: 0.92,
    wetness: 0.36,
    snowCover: 0,
    precipType: 0,
    precipIntensity: 0,
    visibilityKm: 0.8
  },
  rain: {
    id: "rain",
    label: "\uBE44",
    preset: "storm",
    coverage: 0.92,
    cloudBaseM: 820,
    windSpeed: 12.5,
    windAngleDeg: 56,
    haze: 1.3,
    overcast: 0.9,
    fogBoost: 0.16,
    wetness: 0.92,
    snowCover: 0,
    precipType: 1,
    precipIntensity: 0.86,
    visibilityKm: 4.2
  },
  thunderstorm: {
    id: "thunderstorm",
    label: "\uB1CC\uC6B0",
    preset: "storm",
    coverage: 0.96,
    cloudBaseM: 760,
    windSpeed: 22,
    windAngleDeg: 46,
    haze: 1.42,
    overcast: 0.96,
    fogBoost: 0.22,
    wetness: 1,
    snowCover: 0,
    precipType: 1,
    precipIntensity: 1,
    visibilityKm: 2.4
  },
  snow: {
    id: "snow",
    label: "\uB208",
    preset: "storm",
    coverage: 0.88,
    cloudBaseM: 880,
    windSpeed: 6.2,
    windAngleDeg: 62,
    haze: 1.28,
    overcast: 0.8,
    fogBoost: 0.2,
    wetness: 0.12,
    snowCover: 0.82,
    precipType: 2,
    precipIntensity: 0.92,
    visibilityKm: 3
  }
});
var SEASONS = Object.freeze({
  spring: { id: "spring", numId: 0, label: "\uBD04", tint: [0.95, 1.13, 0.86], baseSnow: 0 },
  summer: { id: "summer", numId: 1, label: "\uC5EC\uB984", tint: [1, 1, 1], baseSnow: 0 },
  autumn: { id: "autumn", numId: 2, label: "\uAC00\uC744", tint: [1.26, 0.88, 0.58], baseSnow: 0 },
  winter: { id: "winter", numId: 3, label: "\uACA8\uC6B8", tint: [0.88, 0.91, 0.95], baseSnow: 0.68 }
});
var TOD_MODES = Object.freeze({
  dawn: { id: "dawn", label: "\uC0C8\uBCBD", basePreset: "alpine-dawn", sunElevationDeg: 11, sunAzimuthDeg: 62, nightFactor: 0.08 },
  day: { id: "day", label: "\uB0AE", basePreset: "summer", sunElevationDeg: 44, sunAzimuthDeg: -48, nightFactor: 0 },
  golden: { id: "golden", label: "\uB178\uC744", basePreset: "sunset", sunElevationDeg: 8, sunAzimuthDeg: -22, nightFactor: 0.04 },
  blue: { id: "blue", label: "\uBC24", basePreset: "blue", sunElevationDeg: 24, sunAzimuthDeg: -26, nightFactor: 1 }
});
function wmoToWeatherState(wmoCode, overrides = {}) {
  const code = Number(wmoCode);
  let weather = "partly_cloudy";
  let precipitationIntensity;
  let coverage;
  if (code === 0) {
    weather = "clear";
  } else if (code === 1 || code === 2) {
    weather = "partly_cloudy";
    coverage = code === 1 ? 0.24 : 0.42;
  } else if (code === 3) {
    weather = "overcast";
  } else if (code === 45 || code === 48) {
    weather = "fog";
  } else if ([51, 53, 55, 56, 57].includes(code)) {
    weather = "rain";
    precipitationIntensity = code === 51 ? 0.38 : code === 53 ? 0.5 : 0.62;
  } else if ([61, 63, 65, 66, 67, 80, 81, 82].includes(code)) {
    weather = "rain";
    precipitationIntensity = [61, 80].includes(code) ? 0.56 : [65, 67, 82].includes(code) ? 0.96 : 0.8;
  } else if ([71, 73, 75, 77, 85, 86].includes(code)) {
    weather = "snow";
    precipitationIntensity = [71, 77, 85].includes(code) ? 0.58 : [75, 86].includes(code) ? 1 : 0.84;
  } else if ([95, 96, 99].includes(code)) {
    weather = "thunderstorm";
    precipitationIntensity = code === 95 ? 0.92 : 1;
  }
  const out = { weather, wmoCode: Number.isFinite(code) ? code : 2 };
  if (coverage !== void 0) out.coverage = coverage;
  if (precipitationIntensity !== void 0) out.precipitationIntensity = precipitationIntensity;
  if (overrides && typeof overrides === "object") Object.assign(out, overrides);
  return out;
}
var PRESET_DATA = {
  summer: {
    label: "\uC5EC\uB984 \uBB49\uAC8C\uAD6C\uB984",
    sunElev: 44,
    sunAz: -48,
    windSpeed: 7.5,
    windAngle: 64,
    coverage: 0.34,
    base: 1250,
    haze: 1,
    exposure: 0.76,
    fogDensity: 95e-6,
    puffRadius: 700,
    aspect: 0.95,
    heroAmp: 900,
    localAmp: 420,
    viewSigma: 0.016,
    lightSigma: 45e-4,
    shadowSigma: 52e-4,
    hazePerM: 1 / 52e3,
    zenith: [0.012, 0.082, 0.44],
    mid: [0.048, 0.26, 0.82],
    horizon: [0.54, 0.76, 0.96],
    hazeColor: [0.58, 0.77, 0.96],
    cloudSun: [2.5, 2.38, 2.14],
    ambTop: [0.4, 0.54, 0.94],
    ambBottom: [0.15, 0.18, 0.42],
    bounce: [0.07, 0.14, 0.18],
    sunGlow: [1.55, 1.45, 1.25],
    sunDisk: 24,
    silver: 0.95,
    shafts: 0,
    cirrus: 0.48,
    bank: 0.78,
    mist: 0.16,
    veil: 0.26,
    nearSun: 0.85,
    sunColor: [5.4, 5.1, 4.6],
    ambientSky: [0.34, 0.49, 0.82]
  },
  sunset: {
    label: "\uB178\uC744 \uC11D\uC591",
    sunElev: 8,
    sunAz: -22,
    windSpeed: 5.5,
    windAngle: 72,
    coverage: 0.36,
    base: 1300,
    haze: 1.15,
    exposure: 0.82,
    fogDensity: 125e-6,
    puffRadius: 680,
    aspect: 0.95,
    heroAmp: 850,
    localAmp: 400,
    viewSigma: 0.016,
    lightSigma: 45e-4,
    shadowSigma: 52e-4,
    hazePerM: 1 / 4e4,
    zenith: [0.022, 0.032, 0.13],
    mid: [0.3, 0.11, 0.23],
    horizon: [1.32, 0.55, 0.22],
    hazeColor: [1.05, 0.52, 0.27],
    cloudSun: [3.05, 1.44, 0.48],
    ambTop: [0.34, 0.22, 0.46],
    ambBottom: [0.18, 0.1, 0.26],
    bounce: [0.16, 0.11, 0.16],
    sunGlow: [2.5, 1.25, 0.44],
    sunDisk: 22,
    silver: 1.25,
    shafts: 0.16,
    cirrus: 0.58,
    bank: 0.92,
    mist: 0.26,
    veil: 0.22,
    nearSun: 0.44,
    sunColor: [6.8, 3.3, 1.35],
    ambientSky: [0.34, 0.25, 0.4]
  },
  breeze: {
    label: "\uC624\uD6C4 \uC0B0\uB4E4\uBC14\uB78C",
    sunElev: 54,
    sunAz: 56,
    windSpeed: 12.5,
    windAngle: 76,
    coverage: 0.48,
    base: 1150,
    haze: 0.9,
    exposure: 0.78,
    fogDensity: 85e-6,
    puffRadius: 640,
    aspect: 1,
    heroAmp: 600,
    localAmp: 400,
    viewSigma: 0.016,
    lightSigma: 45e-4,
    shadowSigma: 52e-4,
    hazePerM: 1 / 56e3,
    zenith: [0.02, 0.13, 0.54],
    mid: [0.07, 0.35, 0.9],
    horizon: [0.58, 0.82, 0.98],
    hazeColor: [0.62, 0.81, 0.98],
    cloudSun: [2.58, 2.52, 2.4],
    ambTop: [0.46, 0.6, 0.96],
    ambBottom: [0.21, 0.27, 0.52],
    bounce: [0.08, 0.15, 0.22],
    sunGlow: [1.45, 1.4, 1.3],
    sunDisk: 24,
    silver: 0.9,
    shafts: 0,
    cirrus: 0.36,
    bank: 0.55,
    mist: 0.14,
    veil: 0,
    nearSun: 0.95,
    sunColor: [5.5, 5.3, 4.9],
    ambientSky: [0.38, 0.55, 0.86]
  },
  storm: {
    label: "\uC18C\uB098\uAE30 \uC804",
    sunElev: 26,
    sunAz: -34,
    windSpeed: 16,
    windAngle: 44,
    coverage: 0.58,
    base: 960,
    haze: 1.35,
    exposure: 0.72,
    fogDensity: 145e-6,
    puffRadius: 760,
    aspect: 1.05,
    heroAmp: 1100,
    localAmp: 440,
    viewSigma: 0.018,
    lightSigma: 68e-4,
    shadowSigma: 6e-3,
    hazePerM: 1 / 3e4,
    zenith: [0.025, 0.042, 0.125],
    mid: [0.08, 0.13, 0.26],
    horizon: [0.35, 0.42, 0.54],
    hazeColor: [0.32, 0.39, 0.51],
    cloudSun: [1.52, 1.5, 1.5],
    ambTop: [0.18, 0.24, 0.42],
    ambBottom: [0.036, 0.052, 0.14],
    bounce: [0.03, 0.05, 0.09],
    sunGlow: [1.55, 1.48, 1.4],
    sunDisk: 16,
    silver: 0.78,
    shafts: 0.22,
    cirrus: 0.22,
    bank: 0.95,
    mist: 0.32,
    veil: 0,
    nearSun: 0.4,
    sunColor: [4.2, 4.1, 3.9],
    ambientSky: [0.19, 0.24, 0.38]
  },
  "alpine-dawn": {
    label: "\uC54C\uD504\uC2A4 \uC5EC\uBA85",
    sunElev: 12,
    sunAz: 62,
    windSpeed: 4.5,
    windAngle: -54,
    coverage: 0.28,
    base: 1450,
    haze: 1.1,
    exposure: 0.84,
    fogDensity: 118e-6,
    puffRadius: 650,
    aspect: 0.88,
    heroAmp: 760,
    localAmp: 360,
    viewSigma: 0.015,
    lightSigma: 42e-4,
    shadowSigma: 46e-4,
    hazePerM: 1 / 44e3,
    zenith: [0.018, 0.042, 0.17],
    mid: [0.16, 0.15, 0.34],
    horizon: [1.05, 0.62, 0.46],
    hazeColor: [0.76, 0.58, 0.56],
    cloudSun: [2.85, 1.82, 1.18],
    ambTop: [0.3, 0.34, 0.62],
    ambBottom: [0.14, 0.13, 0.3],
    bounce: [0.11, 0.1, 0.16],
    sunGlow: [2.25, 1.48, 0.92],
    sunDisk: 20,
    silver: 1.15,
    shafts: 0.12,
    cirrus: 0.72,
    bank: 0.62,
    mist: 0.24,
    veil: 0.34,
    nearSun: 0.55,
    sunColor: [6.2, 4.1, 2.65],
    ambientSky: [0.28, 0.33, 0.54]
  },
  blue: {
    label: "\uBE14\uB8E8\uC544\uC6CC \xB7 \uBC24",
    sunElev: 24,
    sunAz: -26,
    windSpeed: 4.5,
    windAngle: 58,
    coverage: 0.3,
    base: 1400,
    haze: 1.05,
    exposure: 0.92,
    fogDensity: 125e-6,
    puffRadius: 680,
    aspect: 0.92,
    heroAmp: 820,
    localAmp: 380,
    viewSigma: 0.015,
    lightSigma: 44e-4,
    shadowSigma: 5e-3,
    hazePerM: 1 / 46e3,
    zenith: [35e-4, 0.01, 0.044],
    mid: [0.012, 0.032, 0.105],
    horizon: [0.055, 0.095, 0.215],
    hazeColor: [0.052, 0.088, 0.185],
    cloudSun: [0.22, 0.32, 0.56],
    ambTop: [0.055, 0.09, 0.195],
    ambBottom: [0.016, 0.026, 0.068],
    bounce: [0.012, 0.022, 0.042],
    sunGlow: [0.24, 0.34, 0.58],
    sunDisk: 3.2,
    silver: 0.68,
    shafts: 0,
    cirrus: 0.42,
    bank: 0.58,
    mist: 0.24,
    veil: 0.18,
    nearSun: 0.55,
    sunColor: [0.68, 0.92, 1.48],
    ambientSky: [0.075, 0.125, 0.255]
  }
};
var SKY_PRESETS = Object.fromEntries(Object.entries(PRESET_DATA).filter(([id]) => id !== "blue").map(([id, P]) => [id, {
  id,
  label: P.label,
  sunElevationDeg: P.sunElev,
  sunAzimuthDeg: P.sunAz,
  windSpeed: P.windSpeed,
  windAngleDeg: P.windAngle,
  coverage: P.coverage,
  cloudBaseM: P.base,
  haze: P.haze
}]));
var PUFF_LAYERS = {
  2: {
    fs: 1,
    seed: [0, 0],
    slice: 0.83,
    cov: 1.05,
    rings: [[4400, 11e3, 8e3, 2200], [11e3, 18e3, 14e3, 2400], [18e3, 29e3, 21500, 6200]]
  },
  3: {
    fs: 2,
    seed: [1700, 2900],
    slice: 0.29,
    cov: 0.72,
    rings: [[1600, 3800, 2500, 900], [3800, 7400, 5e3, 1800]]
  }
};
for (const [index, cfg] of Object.entries(PUFF_LAYERS)) {
  const P = LAYERS[Number(index)].period;
  cfg.ringData = new Float32Array(12);
  cfg.rings.forEach(([r0, r1, rc, fade], j) => {
    const cycles = Math.max(1, Math.round(cfg.fs * rc * P / 4e3));
    cfg.ringData.set([r0, r1, cycles, fade], j * 4);
  });
}
var QUALITY = { lite: [52, 5, 1], balanced: [68, 7, 1], high: [86, 8, 1] };
var PREVIEW_QUALITY = [28, 3, 0];
var MORPH_MODES = ["slow", "normal", "off"];
var TILE_W = 128;
var TILE_H = 64;
var SHADOW_UNIT = 4;
var BURST_ORDER = [1, 2, 3, 0, SHADOW_UNIT];
var ROUND_ROBIN = [1, SHADOW_UNIT, 2, 0, 3];
var MORPH_FADE = { slow: 2.4, normal: 1.2, off: 1.2 };
var BURST_FADE = 0.3;
var SWEEP_REF_M = 1e3;
var RISE_SPEED = 5;
var SUN_REBAKE_RAD = 4 * DEG2;
var STATS_WINDOW = 180;
var LAYER_TINTS = [[0.35, 1, 0.95], [0.55, 0.8, 1], [0.85, 0.65, 1], [1, 0.62, 0.78]];
function computeMoonLighting(sunDir, sunColor, nightFactor, overcast, fogBoost) {
  const x = 0.24 - sunDir[0] * 0.12, y = 0.58 + sunDir[1] * 0.06, z = -0.82;
  const length = Math.hypot(x, y, z);
  const moonDir = [x / length, y / length, z / length];
  const radiance = smoothstep(0.05, 0.65, nightFactor) * (1 - 0.88 * clamp(overcast, 0, 1)) * Math.exp(-1.3 * Math.max(0, fogBoost));
  const moonColor = [0.24 * radiance, 0.29 * radiance, 0.38 * radiance];
  const blend = smoothstep(0.05, 0.5, nightFactor);
  const keyDir = sunDir.map((v, i) => lerp(v, moonDir[i], blend));
  const keyLength = Math.hypot(...keyDir);
  for (let i = 0; i < 3; i++) keyDir[i] /= keyLength;
  const keyCol = blend === 1 ? moonColor.slice() : sunColor.map((v, i) => lerp(v, moonColor[i], blend));
  return { moonDir, moonColor, keyDir, keyCol };
}
function computeSunDirection(elevationDeg, azimuthDeg) {
  const el = finite(Number(elevationDeg), 44) * DEG2;
  const az = finite(Number(azimuthDeg), -48) * DEG2;
  const ce = Math.cos(el);
  return [ce * Math.sin(az), Math.sin(el), -ce * Math.cos(az)];
}
var GRADE_KEYS = [
  "zenith",
  "mid",
  "horizon",
  "hazeColor",
  "cloudSun",
  "ambTop",
  "ambBottom",
  "bounce",
  "sunGlow",
  "sunColor",
  "ambientSky"
];
var warmth = (e) => smoothstep(30, 3, e);
var daylight = (e) => lerp(0.09, 1, smoothstep(-7, 5, e));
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
  const dw = isBlue ? 0 : warmth(elevDeg) - warmth(P.sunElev);
  const ref = dw >= 0 ? PRESET_DATA.sunset : PRESET_DATA.summer;
  const w = Math.abs(dw) * 0.85;
  const dim = isBlue ? 1 : daylight(elevDeg) / daylight(P.sunElev);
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
  const isStorm = envMod.weather === "thunderstorm";
  const isRain = envMod.weather === "rain" || isStorm;
  const isSnow = envMod.weather === "snow";
  const night = clamp(envMod.nightFactor || 0, 0, 1);
  if (ovc > 0.01) {
    const dayScale = lerp(1, 0.24, night);
    const stormDark = isStorm ? 0.58 : isRain ? 0.76 : isSnow ? 1.08 : 0.92;
    const slateZen = scaleRGB(isSnow ? [0.16, 0.21, 0.3] : [0.1, 0.13, 0.19], dayScale * stormDark);
    const slateMid = scaleRGB(isSnow ? [0.24, 0.3, 0.4] : [0.16, 0.2, 0.28], dayScale * stormDark);
    const slateHor = scaleRGB(isSnow ? [0.44, 0.5, 0.6] : [0.3, 0.36, 0.45], dayScale * stormDark);
    const slateAmbTop = scaleRGB(isSnow ? [0.4, 0.46, 0.56] : [0.22, 0.27, 0.36], dayScale * stormDark);
    const slateAmbBot = scaleRGB(isSnow ? [0.18, 0.23, 0.32] : [0.075, 0.098, 0.145], dayScale * stormDark);
    const slateSkyAmb = scaleRGB(isSnow ? [0.38, 0.44, 0.56] : [0.26, 0.32, 0.42], dayScale * (isStorm ? 0.66 : isRain ? 0.82 : 1));
    out.zenith = mixRGB(out.zenith, slateZen, ovc * 0.88);
    out.mid = mixRGB(out.mid, slateMid, ovc * 0.88);
    out.horizon = mixRGB(out.horizon, slateHor, ovc * 0.84);
    out.hazeColor = mixRGB(out.hazeColor, slateHor, ovc * 0.82);
    out.ambTop = mixRGB(out.ambTop, slateAmbTop, ovc * 0.85);
    out.ambBottom = mixRGB(out.ambBottom, slateAmbBot, ovc * 0.88);
    out.ambientSky = mixRGB(out.ambientSky, slateSkyAmb, ovc * 0.82);
    const sunMute = lerp(1, isStorm ? 0.14 : isRain ? 0.22 : isSnow ? 0.34 : 0.28, ovc);
    const lSun = lumaRGB(out.sunColor);
    const coolSun = [lSun * 0.92, lSun * 0.97, lSun * 1.08];
    out.sunColor = scaleRGB(mixRGB(out.sunColor, coolSun, ovc * 0.62), sunMute);
    out.cloudSun = scaleRGB(mixRGB(out.cloudSun, scaleRGB(slateAmbTop, 2.2), ovc * 0.7), lerp(1, isStorm ? 0.32 : 0.52, ovc));
    out.sunGlow = scaleRGB(out.sunGlow, lerp(1, 0.24, ovc));
    out.sunDisk *= lerp(1, 0.06, ovc);
    out.fogDensity *= 1 + ovc * 0.22;
  }
  if (fogB > 0.01) {
    const mistBase = night > 0.5 ? [0.11, 0.16, 0.27] : envMod.tod === "golden" ? [0.84, 0.58, 0.44] : envMod.tod === "dawn" ? [0.72, 0.62, 0.66] : isSnow ? [0.52, 0.58, 0.68] : [0.48, 0.55, 0.64];
    out.hazeColor = mixRGB(out.hazeColor, mistBase, fogB * 0.76);
    out.horizon = mixRGB(out.horizon, mistBase, fogB * 0.72);
    out.ambientSky = mixRGB(out.ambientSky, scaleRGB(mistBase, 0.72), fogB * 0.52);
    out.sunColor = scaleRGB(out.sunColor, lerp(1, 0.48, fogB));
    out.sunDisk *= lerp(1, 0.14, fogB);
    out.fogDensity *= 1 + fogB * 0.45;
  }
  if (isStorm) {
    out.exposure = Math.max(0.64, out.exposure * 0.9);
  } else if (isSnow) {
    out.exposure = Math.min(0.84, out.exposure * 0.94);
  }
  return out;
}
function blendPalettes(a, b, t) {
  const out = {};
  for (const k of GRADE_KEYS) out[k] = mixRGB(a[k], b[k], t);
  out.sunDisk = lerp(a.sunDisk, b.sunDisk, t);
  out.exposure = lerp(a.exposure, b.exposure, t);
  out.fogDensity = lerp(a.fogDensity, b.fogDensity, t);
  return out;
}
function blendTodState(from, to, t, env = {}) {
  const a = TOD_MODES[from], b = TOD_MODES[to];
  const pa = gradePalette(PRESET_DATA[a.basePreset], a.sunElevationDeg, { ...env, tod: from, nightFactor: a.nightFactor });
  const pb = gradePalette(PRESET_DATA[b.basePreset], b.sunElevationDeg, { ...env, tod: to, nightFactor: b.nightFactor });
  const palette = blendPalettes(pa, pb, t);
  return {
    palette,
    sunElevationDeg: lerp(a.sunElevationDeg, b.sunElevationDeg, t),
    sunAzimuthDeg: a.sunAzimuthDeg + (((b.sunAzimuthDeg - a.sunAzimuthDeg) % 360 + 540) % 360 - 180) * t,
    nightFactor: lerp(a.nightFactor, b.nightFactor, t),
    exposure: palette.exposure,
    fogDensity: palette.fogDensity,
    starAmt: lerp(a.nightFactor, b.nightFactor, t),
    bloom: lerp(pa.sunDisk, pb.sunDisk, t),
    sunIntensity: lerp(lumaRGB(pa.sunColor), lumaRGB(pb.sunColor), t)
  };
}

// agents-plugin-tool/frontend/src/scenery/sky-bake-setup.ts
function createSkyBakeSetup(gl, ctx) {
  const rotAz = (v, a) => {
    const c = Math.cos(a), s = Math.sin(a);
    return [v[0] * c - v[2] * s, v[1], v[2] * c + v[0] * s];
  };
  function setCommon(prog, unit, snap, q) {
    const u = prog.u, P = PRESET_DATA[snap.preset] || PRESET_DATA.summer;
    const L = unit.spec;
    gl.useProgram(prog.program);
    if (u.uNoise) gl.uniform1i(u.uNoise, 0);
    if (u.uRes) gl.uniform2f(u.uRes, unit.w, unit.h);
    if (u.uScroll) gl.uniform1f(u.uScroll, snap.scroll);
    if (u.uRefAltitude) gl.uniform1f(u.uRefAltitude, ctx.params.refAltitudeM);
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
      if (u.uPeriod) gl.uniform1f(u.uPeriod, unit.index === 3 && globalThis.skyTune.fixOverheadVolume && !globalThis.skyTune.baseline ? Math.PI * 2 : L.period);
      if (u.uElRange) gl.uniform2f(u.uElRange, L.el[0], unit.index === 3 && globalThis.skyTune.fixOverheadVolume && !globalThis.skyTune.baseline ? Math.PI / 2 : L.el[1]);
      if (u.uTexelRad) gl.uniform1f(u.uTexelRad, L.texelRad);
    }
    return P;
  }
  function setupUnit(unit, snap, q) {
    const i = unit.index;
    const sOff = snap.seedOff;
    const tr = snap.traits;
    if (i === 1) {
      const prog = ctx.res.hero, u = prog.u;
      globalThis.skyCoverage = snap.coverage;
      const P = setCommon(prog, unit, snap, q);
      const c = ctx.compFor(snap);
      if (u.uLocal) gl.uniform4f(u.uLocal, snap.base, P.puffRadius, P.aspect, snap.coverage);
      if (u.uAlphaScale) gl.uniform1f(u.uAlphaScale, smoothstep(0, 0.12, snap.coverage));
      if (u.uHeroCount) gl.uniform1i(u.uHeroCount, c.heroCount);
      if (u.uHeroA) gl.uniform4fv(u.uHeroA, c.heroA);
      if (u.uHeroB) gl.uniform4fv(u.uHeroB, c.heroB);
      if (u.uHeroC) gl.uniform4fv(u.uHeroC, c.heroC);
      if (u.uLobes) gl.uniform4fv(u.uLobes, c.lobes);
      const period = unit.spec.period;
      const suns = new Float32Array(MAX_HEROES * 3);
      for (let h = 0; h < c.heroCount; h++) {
        const k = Math.round(-(c.heroAz[h] + snap.theta) / period);
        suns.set(rotAz(snap.sunW, -(snap.theta + k * period)), h * 3);
      }
      if (u.uHeroSun) gl.uniform3fv(u.uHeroSun, suns);
      if (u.uVeil) gl.uniform4fv(u.uVeil, c.veil);
      if (u.uVeilY) gl.uniform1f(u.uVeilY, c.veilY);
      if (u.uBank) gl.uniform1f(u.uBank, P.bank * tr.bankScale * lerp(0.55, 1.35, smoothstep(0.15, 0.9, snap.coverage)));
    } else if (i === 2 || i === 3) {
      const cfg = PUFF_LAYERS[i];
      const prog = ctx.res.puff, u = prog.u;
      const P = setCommon(prog, unit, snap, q);
      const t = globalThis.skyTune;
      if (u.uTune) gl.uniform4f(u.uTune, i === 3 ? t.sunBlend : 0, t.fadeScale, t.noiseWarp, t.softness);
      if (u.uTuneExtra) gl.uniform3f(u.uTuneExtra, t.density, i === 3 ? t.balance : 2 - t.balance, smoothstep(0.5, 0.95, snap.coverage));
      const pOff = i === 2 ? sOff.puff2 : sOff.puff3;
      const effCov = clamp(snap.coverage * cfg.cov * lerp(0.88, 1.3, tr.coalesce), 0, 1);
      if (u.uLocal) gl.uniform4f(u.uLocal, snap.base, P.puffRadius, P.aspect, effCov);
      if (u.uAlphaScale) gl.uniform1f(u.uAlphaScale, 1);
      if (u.uRings) gl.uniform4fv(u.uRings, i === 2 && globalThis.skyTune.horizonDissolve && !globalThis.skyTune.baseline ? new Float32Array(Array.from(cfg.ringData, (v, k) => k % 4 === 1 ? 5e4 : k % 4 === 3 ? 16e3 : v)) : cfg.ringData);
      if (u.uRingCount) gl.uniform1i(u.uRingCount, cfg.rings.length);
      if (u.uField) gl.uniform4f(u.uField, cfg.fs, cfg.seed[0] + pOff[0], cfg.seed[1] + pOff[1], cfg.slice);
      if (u.uSunW) gl.uniform3fv(u.uSunW, snap.sunW);
      if (u.uTheta) gl.uniform1f(u.uTheta, snap.theta);
      if (u.uSunScale) gl.uniform1f(u.uSunScale, i === 3 ? globalThis.skyTune.baseline ? P.nearSun : globalThis.skyTune.fixSunBalance ? globalThis.skyTune.nearSun : P.nearSun : 1);
    } else if (i === 0) {
      const prog = ctx.res.cirrus, u = prog.u;
      const P = setCommon(prog, unit, snap, q);
      if (u.uLocal) gl.uniform4f(u.uLocal, snap.base, P.puffRadius, P.aspect, snap.coverage);
      if (u.uAlphaScale) gl.uniform1f(u.uAlphaScale, lerp(0.58, 1.15, clamp(snap.coverage / 0.6, 0, 1)));
      if (u.uCirrus) gl.uniform4f(u.uCirrus, P.cirrus, 0.13, 0.71, 0);
    } else {
      const prog = ctx.res.shadow, u = prog.u;
      const P = setCommon(prog, unit, snap, q);
      if (u.uLocal) gl.uniform4f(u.uLocal, snap.base, P.puffRadius, P.aspect, snap.coverage);
      if (u.uSunW) gl.uniform3fv(u.uSunW, snap.sunW);
      if (u.uShadowExtentM) gl.uniform1f(u.uShadowExtentM, ctx.res.profile.shadowExtentM);
      if (u.uShadowK) gl.uniform4f(u.uShadowK, clamp(snap.coverage * 2.2, 0, 1), P.shadowSigma, P.shadowSigma, 0);
      if (u.uSeedG) gl.uniform4f(u.uSeedG, PUFF_LAYERS[2].seed[0] + sOff.puff2[0], PUFF_LAYERS[2].seed[1] + sOff.puff2[1], PUFF_LAYERS[2].fs, 0);
      if (u.uSeedB) gl.uniform4f(u.uSeedB, PUFF_LAYERS[3].seed[0] + sOff.puff3[0], PUFF_LAYERS[3].seed[1] + sOff.puff3[1], PUFF_LAYERS[3].fs, 0);
    }
  }
  function bindNoise() {
    gl.activeTexture(gl.TEXTURE0);
    gl.bindTexture(gl.TEXTURE_2D, null);
    gl.bindTexture(gl.TEXTURE_3D, ctx.res.noise);
  }
  return { setupUnit, bindNoise };
}

// agents-plugin-tool/frontend/src/scenery/sky-composition.ts
function rngRange(rng, a, b) {
  return a + (b - a) * rng();
}
function makeAnvilMonolithLobes(rng) {
  const lean = rngRange(rng, -0.55, 0.55);
  const spread = rngRange(rng, 0.88, 1.22);
  const topH = rngRange(rng, 6.8, 8.1);
  const lobes = [
    [0, 2.05, 0, rngRange(rng, 2.15, 2.55)],
    [-2.15 * spread, 1.92, rngRange(rng, -0.5, 0.6), rngRange(rng, 1.55, 1.88)],
    [2.2 * spread, 1.96, rngRange(rng, -0.6, 0.5), rngRange(rng, 1.55, 1.92)],
    [rngRange(rng, 0.4, 1.1), 2.25, rngRange(rng, 1.1, 1.7), rngRange(rng, 1.4, 1.7)],
    [rngRange(rng, -1.2, -0.5), 2.15, rngRange(rng, -1.7, -1), rngRange(rng, 1.35, 1.65)],
    [lean * 0.4, 3.65, rngRange(rng, -0.3, 0.4), rngRange(rng, 1.78, 2.15)],
    [1.85 * spread + lean * 0.3, 3.45, rngRange(rng, -0.3, 0.6), rngRange(rng, 1.25, 1.55)],
    [-1.8 * spread + lean * 0.3, 3.35, rngRange(rng, -0.4, 0.4), rngRange(rng, 1.2, 1.48)],
    [lean * 0.75, 5.15, rngRange(rng, -0.2, 0.35), rngRange(rng, 1.5, 1.85)],
    [lean * 0.9 - 1.25 * spread, 5.45, rngRange(rng, -0.2, 0.5), rngRange(rng, 1.02, 1.28)],
    [lean * 0.9 + 1.18 * spread, 5.55, rngRange(rng, -0.3, 0.4), rngRange(rng, 1, 1.25)],
    [lean * 1.15, topH - 1.05, rngRange(rng, -0.2, 0.3), rngRange(rng, 1.18, 1.45)],
    [lean * 1.25 - 0.95, topH - 0.45, rngRange(rng, -0.2, 0.3), rngRange(rng, 0.88, 1.08)],
    [lean * 1.25 + 0.88, topH - 0.38, rngRange(rng, -0.2, 0.3), rngRange(rng, 0.85, 1.05)],
    [lean * 1.35, topH, rngRange(rng, -0.1, 0.4), rngRange(rng, 0.78, 0.98)]
  ];
  return lobes;
}
function makeTowerLobes(rng) {
  const lean = rngRange(rng, -0.75, 0.75);
  const w = rngRange(rng, 0.85, 1.22);
  const h = rngRange(rng, 0.88, 1.18);
  return [
    [0, 1.92, 0, rngRange(rng, 1.45, 1.85)],
    [-1.55 * w, 1.88, rngRange(rng, -0.35, 0.4), rngRange(rng, 1.02, 1.28)],
    [1.52 * w, 1.94, rngRange(rng, -0.4, 0.35), rngRange(rng, 1.02, 1.25)],
    [lean * 0.35, 3.18 * h, rngRange(rng, -0.25, 0.3), rngRange(rng, 1.18, 1.46)],
    [lean * 0.5 + 1.05 * w, 2.95 * h, rngRange(rng, -0.2, 0.35), rngRange(rng, 0.82, 1.05)],
    [lean * 0.55 - 0.95 * w, 2.85 * h, rngRange(rng, -0.3, 0.2), rngRange(rng, 0.78, 0.98)],
    [lean * 0.85, 4.35 * h, rngRange(rng, -0.2, 0.25), rngRange(rng, 0.95, 1.18)],
    [lean * 1.15 + rngRange(rng, -0.45, 0.45), 5.3 * h, rngRange(rng, -0.15, 0.25), rngRange(rng, 0.7, 0.9)],
    [lean * 1.3 + rngRange(rng, -0.3, 0.3), 5.95 * h, rngRange(rng, -0.1, 0.2), rngRange(rng, 0.54, 0.72)]
  ];
}
function makeBroadBankLobes(rng) {
  const w = rngRange(rng, 0.95, 1.32);
  const peakShift = rngRange(rng, -1.2, 1.2);
  return [
    [0, 1.85, 0, rngRange(rng, 1.55, 1.95)],
    [-2.05 * w, 1.78, rngRange(rng, -0.4, 0.45), rngRange(rng, 1.32, 1.65)],
    [2.05 * w, 1.82, rngRange(rng, -0.45, 0.4), rngRange(rng, 1.32, 1.68)],
    [-3.55 * w, 1.68, rngRange(rng, -0.3, 0.5), rngRange(rng, 1.02, 1.32)],
    [3.55 * w, 1.7, rngRange(rng, -0.5, 0.3), rngRange(rng, 1.02, 1.32)],
    [peakShift - 0.85 * w, rngRange(rng, 2.85, 3.45), rngRange(rng, -0.25, 0.35), rngRange(rng, 1.12, 1.42)],
    [peakShift + 1.05 * w, rngRange(rng, 2.75, 3.35), rngRange(rng, -0.3, 0.25), rngRange(rng, 1.08, 1.36)],
    [peakShift, rngRange(rng, 3.55, 4.35), rngRange(rng, -0.2, 0.25), rngRange(rng, 0.88, 1.16)]
  ];
}
function makeCumulusLobes(rng) {
  const w = rngRange(rng, 0.88, 1.25);
  const lean = rngRange(rng, -0.4, 0.4);
  return [
    [0, 1.72, 0, rngRange(rng, 0.95, 1.22)],
    [-1.02 * w, 1.64, rngRange(rng, -0.25, 0.3), rngRange(rng, 0.72, 0.92)],
    [1.04 * w, 1.68, rngRange(rng, -0.3, 0.25), rngRange(rng, 0.74, 0.95)],
    [lean - 0.38 * w, rngRange(rng, 2.28, 2.68), rngRange(rng, -0.2, 0.2), rngRange(rng, 0.68, 0.86)],
    [lean + 0.44 * w, rngRange(rng, 2.35, 2.78), rngRange(rng, -0.2, 0.2), rngRange(rng, 0.6, 0.78)],
    [lean, rngRange(rng, 2.82, 3.35), rngRange(rng, -0.1, 0.15), rngRange(rng, 0.46, 0.64)]
  ];
}
function makeLenticularLobes(rng, altBaseKm) {
  const alt = altBaseKm;
  return [
    [0, alt + 0.14, 0, rngRange(rng, 0.42, 0.56)],
    [rngRange(rng, -0.9, -0.5), alt + 0.04, 0, rngRange(rng, 0.34, 0.46)],
    [rngRange(rng, 0.5, 0.9), alt + 0.04, 0, rngRange(rng, 0.34, 0.46)]
  ];
}
function buildSeededComposition(seed, resolvedArch, baseM, coverage, preset) {
  const rng = mulberry32(hashSeed(seed, weatherSalt(resolvedArch) ^ 608135816));
  const cov = clamp(coverage, 0, 1);
  const coalesce = smoothstep(0.42, 0.96, cov);
  const lowSparse = smoothstep(0.08, 0.36, cov);
  const side = rng() < 0.5 ? -1 : 1;
  const specs = [];
  if (resolvedArch === "mega_anvil") {
    const mainAz = rngRange(rng, -24, 24);
    const mainDist = rngRange(rng, 18500, 25500);
    const anvilY = rngRange(rng, 8, 9.4);
    specs.push({
      t: makeAnvilMonolithLobes(rng),
      az: mainAz,
      dist: mainDist,
      sx: rngRange(rng, 1.18, 1.46),
      sy: rngRange(rng, 1.02, 1.22),
      amp: rngRange(rng, 880, 1080),
      veil: true,
      anvil: cov >= 0.28 ? { y: anvilY, r: rngRange(rng, 6.8, 9.4), half: rngRange(rng, 1.15, 1.48) } : void 0
    });
    const oppSign = mainAz >= 0 ? -1 : 1;
    specs.push({
      t: makeTowerLobes(rng),
      az: oppSign * rngRange(rng, 34, 62),
      dist: rngRange(rng, 22e3, 35e3),
      sx: rngRange(rng, 1.05, 1.38),
      sy: rngRange(rng, 0.85, 1.08),
      amp: rngRange(rng, 580, 740)
    });
    specs.push({
      t: makeBroadBankLobes(rng),
      az: -oppSign * rngRange(rng, 44, 76),
      dist: rngRange(rng, 26e3, 42e3),
      sx: rngRange(rng, 1.25, 1.6),
      sy: rngRange(rng, 0.78, 1.02),
      amp: rngRange(rng, 460, 620)
    });
    specs.push({
      t: makeCumulusLobes(rng),
      az: oppSign * rngRange(rng, 68, 92),
      dist: rngRange(rng, 28e3, 44e3),
      sx: rngRange(rng, 1.25, 1.55),
      sy: rngRange(rng, 0.82, 1.02),
      amp: 440
    });
  } else if (resolvedArch === "cumulus_street") {
    const count = cov < 0.24 ? 4 : 6;
    const azStart = side * rngRange(rng, 40, 56);
    const azEnd = -side * rngRange(rng, 32, 52);
    for (let i = 0; i < count; i++) {
      const f = count > 1 ? i / (count - 1) : 0.5;
      const az = lerp(azStart, azEnd, f) + rngRange(rng, -5.5, 5.5);
      const dist = lerp(13500, 44e3, Math.pow(f, 0.92)) + rngRange(rng, -1500, 1500);
      const isLead = i === 1 || i === 2;
      specs.push({
        t: isLead ? makeTowerLobes(rng) : makeCumulusLobes(rng),
        az,
        dist: clamp(dist, 12500, 48e3),
        sx: rngRange(rng, 1.08, 1.48) * lerp(1.18, 0.94, f),
        sy: rngRange(rng, 0.88, 1.15) * lerp(1.06, 0.86, f),
        amp: isLead ? rngRange(rng, 560, 740) : rngRange(rng, 400, 540),
        veil: i === 2 && rng() < 0.45
      });
    }
    specs.push({
      t: makeCumulusLobes(rng),
      az: side * rngRange(rng, 72, 92),
      dist: rngRange(rng, 22e3, 34e3),
      sx: rngRange(rng, 1.25, 1.55),
      sy: rngRange(rng, 0.82, 1),
      amp: 460
    });
  } else if (resolvedArch === "billowing_wall") {
    const slots = [-66, -38, -11, 16, 44, 72];
    const tallSlot = 1 + Math.floor(rng() * 4);
    for (let i = 0; i < slots.length; i++) {
      const az = slots[i] + rngRange(rng, -8, 8);
      const isTall = i === tallSlot || i === (tallSlot + 2) % slots.length && rng() < 0.6;
      const dist = isTall ? rngRange(rng, 17e3, 26e3) : rngRange(rng, 15e3, 33e3);
      specs.push({
        t: isTall ? makeTowerLobes(rng) : makeBroadBankLobes(rng),
        az,
        dist,
        sx: isTall ? rngRange(rng, 1.24, 1.56) : rngRange(rng, 1.38, 1.78),
        sy: isTall ? rngRange(rng, 1.02, 1.28) : rngRange(rng, 0.84, 1.12),
        amp: isTall ? rngRange(rng, 760, 960) : rngRange(rng, 520, 680),
        veil: i === tallSlot
      });
    }
  } else if (resolvedArch === "sky_sea_deck") {
    const slots = [-74, -44, -14, 14, 46, 76];
    for (let i = 0; i < slots.length; i++) {
      const az = slots[i] + rngRange(rng, -9, 9);
      const dist = rngRange(rng, 14500, 34e3);
      specs.push({
        t: i % 2 === 0 ? makeBroadBankLobes(rng) : makeCumulusLobes(rng),
        az,
        dist,
        sx: rngRange(rng, 1.58, 2.15),
        sy: rngRange(rng, 0.68, 0.96),
        amp: rngRange(rng, 480, 660)
      });
    }
  } else if (resolvedArch === "flanking_drama") {
    const mainAz = side * rngRange(rng, 16, 36);
    specs.push({
      t: makeAnvilMonolithLobes(rng),
      az: mainAz,
      dist: rngRange(rng, 16500, 23500),
      sx: rngRange(rng, 1.12, 1.42),
      sy: rngRange(rng, 1.02, 1.2),
      amp: rngRange(rng, 840, 1040),
      veil: true,
      anvil: cov >= 0.3 && rng() < 0.6 ? { y: rngRange(rng, 8, 9.3), r: rngRange(rng, 6.4, 8.8), half: rngRange(rng, 1.1, 1.38) } : void 0
    });
    specs.push({
      t: makeTowerLobes(rng),
      az: side * rngRange(rng, 50, 74),
      dist: rngRange(rng, 21e3, 32e3),
      sx: rngRange(rng, 1.05, 1.34),
      sy: rngRange(rng, 0.88, 1.12),
      amp: rngRange(rng, 580, 740)
    });
    specs.push({
      t: makeBroadBankLobes(rng),
      az: -side * rngRange(rng, 42, 72),
      dist: rngRange(rng, 36e3, 48e3),
      sx: rngRange(rng, 1.35, 1.72),
      sy: rngRange(rng, 0.56, 0.74),
      amp: 420
    });
    specs.push({
      t: makeCumulusLobes(rng),
      az: -side * rngRange(rng, 12, 34),
      dist: rngRange(rng, 38e3, 48e3),
      sx: rngRange(rng, 1.15, 1.45),
      sy: rngRange(rng, 0.58, 0.76),
      amp: 380
    });
  } else if (resolvedArch === "high_cirrus_scattered") {
    const count = cov < 0.3 ? 3 : 4;
    const baseAz = rngRange(rng, -55, -22);
    for (let i = 0; i < count; i++) {
      specs.push({
        t: makeCumulusLobes(rng),
        az: baseAz + i * rngRange(rng, 30, 44) + rngRange(rng, -8, 8),
        dist: rngRange(rng, 26e3, 46e3),
        sx: rngRange(rng, 1.05, 1.48),
        sy: rngRange(rng, 0.62, 0.88),
        amp: rngRange(rng, 360, 480)
      });
    }
  } else {
    const slots = [rngRange(rng, -48, -28), rngRange(rng, -12, 14), rngRange(rng, 26, 52), rngRange(rng, -80, -58)];
    for (let i = 0; i < slots.length; i++) {
      const altKm = rngRange(rng, 3.6, 5.4);
      const rKm = rngRange(rng, 4.6, 7.6);
      specs.push({
        t: makeLenticularLobes(rng, altKm),
        az: slots[i],
        dist: rngRange(rng, 19e3, 34e3),
        sx: 1,
        sy: 1,
        amp: rngRange(rng, 240, 340),
        anvil: { y: altKm, r: rKm, half: rngRange(rng, 0.46, 0.72) }
      });
    }
    specs.push({
      t: makeCumulusLobes(rng),
      az: rngRange(rng, 60, 86),
      dist: rngRange(rng, 34e3, 46e3),
      sx: rngRange(rng, 1.2, 1.5),
      sy: 0.72,
      amp: 400
    });
  }
  if (cov > 0.55) {
    const bridgeCount = cov > 0.8 ? 2 : 1;
    for (let b = 0; b < bridgeCount && specs.length < MAX_HEROES; b++) {
      const bAz = b === 0 ? rngRange(rng, -18, 18) : side * rngRange(rng, 22, 46);
      specs.push({
        t: makeBroadBankLobes(rng),
        az: bAz,
        dist: rngRange(rng, 14500, 23500),
        sx: rngRange(rng, 1.55, 2.05),
        sy: rngRange(rng, 0.92, 1.18),
        amp: rngRange(rng, 580, 760)
      });
    }
  }
  const activeSpecs = cov < 0.24 ? specs.slice(0, Math.min(3, specs.length)) : specs;
  const heroA = new Float32Array(MAX_HEROES * 4);
  const heroB = new Float32Array(MAX_HEROES * 4);
  const heroC = new Float32Array(MAX_HEROES * 4);
  const lobes = new Float32Array(MAX_LOBES * 4);
  const heroAz = [];
  const veil = [0, 0, 1, 0];
  let veilY = 9800;
  let heroCount = 0, lobeCount = 0;
  const breadthGain = lerp(0.76, 1, lowSparse) * lerp(1, 1.46, coalesce);
  const heightGain = lerp(0.84, 1, lowSparse) * lerp(1, 1.16, coalesce);
  const radiusGain = lerp(0.82, 1, lowSparse) * lerp(1, 1.28, coalesce);
  for (const h of activeSpecs) {
    if (heroCount >= MAX_HEROES || lobeCount + h.t.length > MAX_LOBES) break;
    const az = h.az * DEG2;
    const fwd = [Math.sin(az), -Math.cos(az)];
    const right = [Math.cos(az), Math.sin(az)];
    const sx = (h.sx ?? 1) * breadthGain;
    const sy = (h.sy ?? 1) * heightGain;
    const sr = (sx + sy) * 0.5 * radiusGain / Math.max(0.5, (breadthGain + heightGain) * 0.5);
    const first = lobeCount;
    let bound = 0, top = baseM;
    for (const [lat0, alt, depth, r0] of h.t) {
      const lat = (h.mirror ? -lat0 : lat0) * 1e3 * sx;
      const dep = depth * 1e3 * sx;
      const r = r0 * 1e3 * sr;
      const y = baseM + (alt - 1.2) * 1e3 * sy;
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
      const ay = baseM + (h.anvil.y - 1.2) * 1e3 * lerp(1, 1.08, coalesce);
      const ar = h.anvil.r * 1e3 * lerp(1, 1.22, coalesce);
      const ah = h.anvil.half * 1e3;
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
      veil[0] = cx;
      veil[1] = cz;
      veil[2] = bound * 1.9;
      veil[3] = preset.veil;
      veilY = top + 900;
    }
    heroCount++;
  }
  return { heroA, heroB, heroC, lobes, heroAz, heroCount, veil, veilY };
}

// agents-plugin-tool/frontend/src/scenery/sky-gl.ts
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
    throw new Error("sky-base: RGBA8 render target incomplete");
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
function* buildNoiseSteps(gl, vao, parallel, noiseSize = NOISE_SIZE) {
  const gen = yield* compileProgramSteps(gl, FULLSCREEN_VERTEX, NOISE_FRAGMENT, "sky noise", parallel);
  const tex = gl.createTexture();
  const fbo = gl.createFramebuffer();
  let complete = false;
  try {
    const levels = Math.floor(Math.log2(noiseSize)) + 1;
    gl.bindTexture(gl.TEXTURE_3D, tex);
    gl.texStorage3D(gl.TEXTURE_3D, levels, gl.RGBA8, noiseSize, noiseSize, noiseSize);
    gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_MIN_FILTER, gl.LINEAR_MIPMAP_LINEAR);
    gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
    for (const axis of [gl.TEXTURE_WRAP_S, gl.TEXTURE_WRAP_T, gl.TEXTURE_WRAP_R]) {
      gl.texParameteri(gl.TEXTURE_3D, axis, gl.REPEAT);
    }
    gl.bindTexture(gl.TEXTURE_3D, null);
    yield "sky noise storage";
    for (let first = 0; first < noiseSize; first += 8) {
      gl.bindFramebuffer(gl.FRAMEBUFFER, fbo);
      gl.useProgram(gen.program);
      gl.bindVertexArray(vao);
      gl.viewport(0, 0, noiseSize, noiseSize);
      gl.uniform1f(gen.u.uSize, noiseSize);
      for (let z = first; z < Math.min(first + 8, noiseSize); z++) {
        gl.framebufferTextureLayer(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, tex, 0, z);
        if (z === 0 && gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE && !gl.isContextLost()) {
          throw new Error("sky-base: 3D noise layer not renderable");
        }
        gl.uniform1f(gen.u.uSlice, (z + 0.5) / noiseSize);
        gl.drawArrays(gl.TRIANGLES, 0, 3);
      }
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      gl.bindVertexArray(null);
      yield "sky noise slices";
    }
    gl.bindTexture(gl.TEXTURE_3D, tex);
    gl.generateMipmap(gl.TEXTURE_3D);
    gl.bindTexture(gl.TEXTURE_3D, null);
    yield "sky noise mipmap";
    complete = true;
    return tex;
  } finally {
    if (!complete) gl.deleteTexture(tex);
    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    gl.deleteFramebuffer(fbo);
    gl.deleteProgram(gen.program);
  }
}
var SAVE_CAPS = [
  "BLEND",
  "DEPTH_TEST",
  "CULL_FACE",
  "STENCIL_TEST",
  "SCISSOR_TEST",
  "RASTERIZER_DISCARD",
  "POLYGON_OFFSET_FILL",
  "SAMPLE_ALPHA_TO_COVERAGE",
  "SAMPLE_COVERAGE",
  "DITHER"
];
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
    caps: SAVE_CAPS.map((c) => gl.isEnabled(gl[c])),
    tex: []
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
  SAVE_CAPS.forEach((c, i) => s.caps[i] ? gl.enable(gl[c]) : gl.disable(gl[c]));
}

// agents-plugin-tool/frontend/src/scenery/sky-draw.ts
function createSkyDraw(gl, ctx) {
  function displayTexture(index) {
    if (!ctx.res || ctx.contextDirty || ctx.disposed) return null;
    if (!ctx.ready) return index === SHADOW_UNIT ? ctx.res.fallbackShadow : ctx.res.fallbackLayer;
    const unit = ctx.res.units[index];
    if (!unit) return index === SHADOW_UNIT ? ctx.res.fallbackShadow : ctx.res.fallbackLayer;
    return unit.fade === 0 ? unit.A.tex : unit.fade < 1 ? unit.D.tex : unit.B.tex;
  }
  function bindSamplers(glArg, program, firstTextureUnit = 0) {
    const g = glArg || gl;
    const prog = "program" in program ? program.program : program;
    if (!prog || !g || g.isContextLost()) return 5;
    const first = Math.max(0, Math.floor(finite(Number(firstTextureUnit), 0)));
    let loc = ctx.locCache.get(prog);
    if (!loc) {
      loc = {};
      for (const name of SNIPPET_UNIFORMS) loc[name] = g.getUniformLocation(prog, name);
      ctx.locCache.set(prog, loc);
    }
    const active = g.getParameter(g.ACTIVE_TEXTURE);
    g.useProgram(prog);
    for (let k = 0; k < 5; k++) {
      g.activeTexture(g.TEXTURE0 + first + k);
      g.bindTexture(g.TEXTURE_2D, displayTexture(k));
    }
    g.activeTexture(active);
    ["uCloudLayer0", "uCloudLayer1", "uCloudLayer2", "uCloudLayer3", "uCloudShadowMap"].forEach((name, k) => {
      if (loc[name] != null) g.uniform1i(loc[name], first + k);
    });
    const P = PRESET_DATA[ctx.params.preset] || PRESET_DATA.summer;
    const pal = ctx.currentPalette();
    const seasonObj = ctx.resolvedSeason();
    const snowCov = ctx.effectiveSnowCover();
    const rainInt = ctx.params.precipType === 1 ? ctx.params.precipIntensity : 0;
    if (loc.uLayerShift != null) g.uniform4f(loc.uLayerShift, ctx.layerShift(0), ctx.layerShift(1), ctx.layerShift(2), ctx.layerShift(3));
    if (loc.uMoonDir != null) g.uniform3fv(loc.uMoonDir, ctx.moonDir);
    if (loc.uMoonColor != null) g.uniform3fv(loc.uMoonColor, ctx.moonColor);
    if (loc.uSunDir != null) g.uniform3fv(loc.uSunDir, ctx.sunW);
    if (loc.uWindVec != null) g.uniform4f(loc.uWindVec, ctx.windVec[0], ctx.windVec[1], ctx.effectiveWindSpeed(), ctx.simTime);
    if (loc.uGroundFog != null) g.uniform4f(loc.uGroundFog, pal.hazeColor[0], pal.hazeColor[1], pal.hazeColor[2], pal.fogDensity);
    if (loc.uSkyTint != null) g.uniform4f(loc.uSkyTint, pal.ambientSky[0], pal.ambientSky[1], pal.ambientSky[2], pal.exposure);
    if (loc.uHaze != null) g.uniform1f(loc.uHaze, ctx.params.haze);
    if (loc.uStyleWeights != null) g.uniform3fv(loc.uStyleWeights, ctx.styleWeights);
    if (loc.uCloudsEnabled != null) g.uniform1f(loc.uCloudsEnabled, ctx.params.cloudsEnabled ? 1 : 0);
    const hasLowClouds = !!(ctx.profile.enabledMask[1] || ctx.profile.enabledMask[2] || ctx.profile.enabledMask[3]);
    if (loc.uCloudDeckEnabled != null) g.uniform1f(loc.uCloudDeckEnabled, hasLowClouds ? 1 : 0);
    if (loc.uWeatherEnv != null) g.uniform4f(loc.uWeatherEnv, ctx.params.wetness, snowCov, rainInt, ctx.lightning);
    if (loc.uAtmosphereExt != null) g.uniform4f(loc.uAtmosphereExt, ctx.params.fogBoost, ctx.params.overcast, ctx.params.nightFactor, ctx.params.precipType);
    if (loc.uSeasonTint != null) g.uniform4f(loc.uSeasonTint, seasonObj.tint[0], seasonObj.tint[1], seasonObj.tint[2], seasonObj.numId);
    if (loc.uCloudMacro != null) {
      const rArch = ctx.resolvedArchetype();
      const tr = archetypeTraits(rArch, ctx.params.coverage, ctx.params.weather);
      const sOff = seedOffsetsFor(ctx.params.seed);
      g.uniform4f(loc.uCloudMacro, ctx.params.coverage, tr.deckBoost, sOff.macroPhase[0], sOff.macroPhase[1]);
    }
    for (const [name, value] of [
      ["uCloudZenith", pal.zenith],
      ["uCloudMid", pal.mid],
      ["uCloudHorizon", pal.horizon],
      ["uCloudHaze", pal.hazeColor],
      ["uCloudSunColor", pal.cloudSun],
      ["uCloudAmbTop", pal.ambTop],
      ["uCloudAmbBottom", pal.ambBottom],
      ["uCloudBounce", pal.bounce],
      ["uCloudSunGlow", pal.sunGlow]
    ]) {
      if (loc[name] != null) g.uniform3fv(loc[name], value);
    }
    if (loc.uCloudLook != null) g.uniform4f(loc.uCloudLook, P.silver, P.shafts, P.mist, pal.sunDisk);
    if (loc.uCloudShadowShift != null) {
      g.uniform2fv(loc.uCloudShadowShift, new Float32Array([
        ctx.shadowShift[0][0],
        ctx.shadowShift[0][1],
        ctx.shadowShift[1][0],
        ctx.shadowShift[1][1],
        ctx.shadowShift[2][0],
        ctx.shadowShift[2][1]
      ]));
    }
    return 5;
  }
  function drawSkyBackdrop(camera) {
    if (!ctx.res || ctx.disposed || gl.isContextLost()) return 0;
    const prog = ctx.res.backdrop;
    gl.enable(gl.DEPTH_TEST);
    gl.depthFunc(gl.LEQUAL);
    gl.depthMask(false);
    gl.disable(gl.CULL_FACE);
    gl.disable(gl.BLEND);
    gl.useProgram(prog.program);
    gl.bindVertexArray(ctx.res.vao);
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
  function drawPrecipitation(camera, enabled = ctx.params.precipEnabled) {
    if (ctx.precipCount <= 0 || !enabled || !ctx.res || ctx.disposed || gl.isContextLost()) return 0;
    if (ctx.params.precipType < 0.5 || ctx.params.precipIntensity <= 0.01) return 0;
    const prog = ctx.res.precip;
    const u = prog.u;
    const pal = ctx.currentPalette();
    gl.enable(gl.DEPTH_TEST);
    gl.depthFunc(gl.LESS);
    gl.depthMask(false);
    gl.disable(gl.CULL_FACE);
    gl.enable(gl.BLEND);
    gl.blendFunc(gl.SRC_ALPHA, gl.ONE_MINUS_SRC_ALPHA);
    gl.useProgram(prog.program);
    gl.bindVertexArray(ctx.res.precipVao);
    if (u.uViewProj) gl.uniformMatrix4fv(u.uViewProj, false, camera.viewProj);
    if (u.uCamPos) gl.uniform3fv(u.uCamPos, camera.eye);
    if (u.uCamRight) gl.uniform3fv(u.uCamRight, camera.right);
    if (u.uCamUp) gl.uniform3fv(u.uCamUp, camera.up);
    if (u.uWindVec) gl.uniform4f(u.uWindVec, ctx.windVec[0], ctx.windVec[1], ctx.effectiveWindSpeed(), ctx.simTime);
    if (u.uPrecipParams) gl.uniform4f(u.uPrecipParams, ctx.params.precipType, ctx.params.precipIntensity, ctx.lightning, ctx.params.nightFactor);
    if (u.uSkyTintRGB) gl.uniform3fv(u.uSkyTintRGB, pal.ambientSky);
    if (u.uSunColor) gl.uniform3fv(u.uSunColor, pal.sunColor);
    gl.drawArraysInstanced(gl.TRIANGLES, 0, 6, ctx.precipCount);
    gl.disable(gl.BLEND);
    gl.depthMask(true);
    gl.bindVertexArray(null);
    return 1;
  }
  function drawLayerMapsDebug(layout, timeSec = ctx.simTime) {
    if (!ctx.res || ctx.disposed || gl.isContextLost() || !layout) return 0;
    const prog = ctx.res.debug;
    const du = prog.u;
    const info = ctx.getDebugInfo();
    const prevVp = gl.getParameter(gl.VIEWPORT);
    let draws = 0;
    gl.disable(gl.DEPTH_TEST);
    gl.disable(gl.CULL_FACE);
    gl.disable(gl.BLEND);
    gl.useProgram(prog.program);
    gl.bindVertexArray(ctx.res.vao);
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
  return { displayTexture, bindSamplers, drawSkyBackdrop, drawPrecipitation, drawLayerMapsDebug };
}

// agents-plugin-tool/frontend/src/scenery/sky-profile.ts
var DEG3 = Math.PI / 180;
var TARGETS_PER_UNIT = 4;
var BYTES_PER_RGBA8 = 4;
var ALL_SKY_LAYERS = [
  "cirrus",
  "hero",
  "bank",
  "near",
  "shadow"
];
var GROUND_ENABLED_LAYERS = ALL_SKY_LAYERS;
function cloneLayer(layer, scale = 1) {
  const w = Math.max(64, Math.round(layer.w * scale));
  const h = Math.max(32, Math.round(layer.h * scale));
  const texelRad = scale === 1 ? layer.texelRad : Number((layer.texelRad / scale).toFixed(7));
  return {
    name: layer.name,
    w,
    h,
    periodDeg: layer.periodDeg,
    el: [layer.el[0], layer.el[1]],
    sweep: layer.sweep,
    phaseGain: layer.phaseGain,
    texelRad,
    period: layer.periodDeg * DEG3
  };
}
var FULL_SKY_PROFILE = {
  id: "full",
  layers: LAYERS.map((layer) => cloneLayer(layer, 1)),
  shadowSize: SHADOW_TEX_SIZE,
  shadowExtentM: SHADOW_EXTENT_M,
  noiseSize: NOISE_SIZE,
  burstTiles: 2,
  maxFadesPerFrame: 5,
  amortizePreview: false,
  precipCount: 2800,
  maxDpr: 1.25,
  maxBackingPixels: 21e5
};
var RAIL_COMPACT_SKY_PROFILE = {
  id: "rail-compact",
  layers: LAYERS.map((layer) => cloneLayer(layer, 0.5)),
  shadowSize: Math.max(64, Math.round(SHADOW_TEX_SIZE * 0.5)),
  shadowExtentM: SHADOW_EXTENT_M,
  noiseSize: Math.max(16, Math.round(NOISE_SIZE * 0.5)),
  burstTiles: 1,
  maxFadesPerFrame: 2,
  amortizePreview: true,
  precipCount: 900,
  maxDpr: 1.25,
  maxBackingPixels: 45e4
};
var SKY_QUALITY_PROFILES = {
  full: FULL_SKY_PROFILE,
  "rail-compact": RAIL_COMPACT_SKY_PROFILE
};
function normalizeEnabledLayers(enabledLayers) {
  const source = enabledLayers === void 0 ? GROUND_ENABLED_LAYERS : enabledLayers;
  const set = new Set(source);
  const canonical = [];
  const mask = [false, false, false, false, false];
  for (let i = 0; i < ALL_SKY_LAYERS.length; i++) {
    const name = ALL_SKY_LAYERS[i];
    if (set.has(name)) {
      mask[i] = true;
      canonical.push(name);
    }
  }
  return { enabledLayers: canonical, enabledMask: mask };
}
function estimateNoise3DBytes(noiseSize) {
  let dim = Math.max(1, Math.floor(noiseSize));
  let bytes = 0;
  while (dim >= 1) {
    bytes += dim * dim * dim * BYTES_PER_RGBA8;
    if (dim === 1) break;
    dim = Math.max(1, Math.floor(dim / 2));
  }
  return bytes;
}
function estimateSkyVramBytes(profile, enabledLayers) {
  const base = typeof profile === "string" ? SKY_QUALITY_PROFILES[profile] ?? FULL_SKY_PROFILE : profile;
  const { enabledMask } = normalizeEnabledLayers(enabledLayers);
  const layerBytes = [0, 0, 0, 0];
  for (let i = 0; i < 4; i++) {
    if (!enabledMask[i]) continue;
    const L = base.layers[i];
    if (!L) continue;
    layerBytes[i] = L.w * L.h * BYTES_PER_RGBA8 * TARGETS_PER_UNIT;
  }
  const shadowBytes = enabledMask[4] ? base.shadowSize * base.shadowSize * BYTES_PER_RGBA8 * TARGETS_PER_UNIT : 0;
  const noiseBytes = estimateNoise3DBytes(base.noiseSize);
  const totalBytes = layerBytes[0] + layerBytes[1] + layerBytes[2] + layerBytes[3] + shadowBytes + noiseBytes;
  return {
    layerBytes,
    shadowBytes,
    noiseBytes,
    totalBytes,
    totalMiB: totalBytes / (1024 * 1024)
  };
}
function resolveSkyProfile(profile, enabledLayers) {
  const baseId = typeof profile === "string" ? profile === "rail-compact" ? "rail-compact" : "full" : profile?.id === "rail-compact" ? "rail-compact" : "full";
  const base = SKY_QUALITY_PROFILES[baseId];
  const overrides = typeof profile === "object" && profile ? profile : void 0;
  const layers = (overrides?.layers ?? base.layers).map((layer) => ({
    ...layer,
    el: [layer.el[0], layer.el[1]],
    period: layer.period || layer.periodDeg * DEG3
  }));
  const merged = {
    id: baseId,
    layers,
    shadowSize: Math.max(32, Math.floor(overrides?.shadowSize ?? base.shadowSize)),
    shadowExtentM: Math.max(500, Number(overrides?.shadowExtentM ?? base.shadowExtentM)),
    noiseSize: Math.max(16, Math.floor(overrides?.noiseSize ?? base.noiseSize)),
    burstTiles: Math.max(1, Math.floor(overrides?.burstTiles ?? base.burstTiles)),
    maxFadesPerFrame: Math.max(1, Math.floor(overrides?.maxFadesPerFrame ?? base.maxFadesPerFrame)),
    amortizePreview: overrides?.amortizePreview ?? base.amortizePreview,
    precipCount: Math.max(0, Math.floor(overrides?.precipCount ?? base.precipCount)),
    maxDpr: Math.max(0.5, Number(overrides?.maxDpr ?? base.maxDpr)),
    maxBackingPixels: Math.max(64e3, Math.floor(overrides?.maxBackingPixels ?? base.maxBackingPixels))
  };
  const { enabledLayers: canonicalLayers, enabledMask } = normalizeEnabledLayers(enabledLayers);
  const vram = estimateSkyVramBytes(merged, canonicalLayers);
  return {
    ...merged,
    enabledLayers: canonicalLayers,
    enabledMask,
    vram
  };
}

// agents-plugin-tool/frontend/src/scenery/sky-base.ts
var nowMs = () => performance.now();
function angleBetween(a, b) {
  return Math.acos(clamp(a[0] * b[0] + a[1] * b[1] + a[2] * b[2], -1, 1));
}
function* buildSkyResources(context, profile, tasks) {
  if (!context || typeof context.texStorage3D !== "function") {
    throw new Error("sky-base.js requires a WebGL2 context");
  }
  const resources = trackInitResources(context), gl = resources.gl;
  const saved = saveGL(gl);
  const made = { targets: [], programs: [], units: [], profile, noiseSize: profile.noiseSize, precipCount: profile.precipCount };
  let complete = false;
  try {
    gl.activeTexture(gl.TEXTURE0);
    made.vao = gl.createVertexArray();
    made.fallbackLayer = makeSolid(gl, [0, 0, 0, 0], gl.CLAMP_TO_EDGE);
    made.fallbackShadow = makeSolid(gl, [255, 255, 255, 255], gl.REPEAT);
    yield "sky context prep";
    for (const [key, vs, fs] of [
      ["hero", FULLSCREEN_VERTEX, HERO_FRAGMENT],
      ["puff", FULLSCREEN_VERTEX, PUFF_FRAGMENT],
      ["cirrus", FULLSCREEN_VERTEX, CIRRUS_FRAGMENT],
      ["shadow", FULLSCREEN_VERTEX, SHADOW_FRAGMENT],
      ["mix", FULLSCREEN_VERTEX, MIX_FRAGMENT],
      ["backdrop", SKY_BACKDROP_VERTEX, SKY_BACKDROP_FRAGMENT],
      ["debug", FULLSCREEN_VERTEX, DEBUG_LAYER_FRAGMENT],
      ["precip", PRECIP_VERTEX, PRECIP_FRAGMENT]
    ]) {
      made[key] = yield* compileProgramSteps(gl, vs, fs, "sky " + key, tasks.parallelCompile);
      made.programs.push(made[key]);
    }
    made.noise = yield* buildNoiseSteps(gl, made.vao, tasks.parallelCompile, profile.noiseSize);
    const quad = new Float32Array([
      -1,
      -1,
      1,
      -1,
      1,
      1,
      -1,
      -1,
      1,
      1,
      -1,
      1
    ]);
    const drops = new Float32Array(profile.precipCount * 4);
    const prng = mulberry32(9021);
    for (let i = 0; i < profile.precipCount; i++) {
      drops[i * 4 + 0] = prng();
      drops[i * 4 + 1] = prng();
      drops[i * 4 + 2] = prng();
      drops[i * 4 + 3] = (i + prng()) / profile.precipCount;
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
    yield "sky precipitation geometry";
    for (let i = 0; i <= SHADOW_UNIT; i++) {
      if (!profile.enabledMask[i]) {
        made.units.push(null);
        continue;
      }
      const isShadow = i === SHADOW_UNIT;
      const spec = isShadow ? void 0 : profile.layers[i];
      const w = isShadow ? profile.shadowSize : spec.w;
      const h = isShadow ? profile.shadowSize : spec.h;
      const wrapT = isShadow ? gl.REPEAT : gl.CLAMP_TO_EDGE;
      const target = () => {
        const t = makeTarget(gl, w, h, gl.REPEAT, wrapT);
        made.targets.push(t);
        return t;
      };
      const cols = Math.ceil(w / TILE_W), rows = Math.ceil(h / TILE_H);
      made.units.push({
        index: i,
        spec,
        w,
        h,
        cols,
        rows,
        tiles: cols * rows,
        A: target(),
        B: target(),
        S: target(),
        D: target(),
        fade: 1,
        fadeDur: 1,
        stage: null,
        snap: null
      });
      yield "sky render targets";
    }
    complete = true;
    return made;
  } finally {
    if (complete) resources.release();
    else resources.dispose();
    restoreGL(gl, saved);
  }
}
function destroySkyResources(gl, res) {
  for (const t of res.targets) {
    gl.deleteFramebuffer(t.fbo);
    gl.deleteTexture(t.tex);
  }
  for (const p of res.programs) gl.deleteProgram(p.program);
  for (const tex of [res.noise, res.fallbackLayer, res.fallbackShadow]) if (tex) gl.deleteTexture(tex);
  for (const vao of [res.vao, res.precipVao]) if (vao) gl.deleteVertexArray(vao);
  for (const buf of [res.precipQuadBuf, res.precipInstBuf]) if (buf) gl.deleteBuffer(buf);
}
function createSkyBase(gl, options = {}, tasks = {}) {
  const profile = resolveSkyProfile(options.profile, options.enabledLayers);
  return assembleSkyBase(gl, options, profile, runInitSync(buildSkyResources(gl, profile, tasks), tasks));
}
async function createSkyBaseAsync(gl, options = {}, tasks = {}) {
  const profile = resolveSkyProfile(options.profile, options.enabledLayers);
  return assembleSkyBase(gl, options, profile, await runInitAsync(buildSkyResources(gl, profile, tasks), tasks));
}
function assembleSkyBase(gl, options, profile, initialResources) {
  const morphOrder = ROUND_ROBIN.filter((i) => profile.enabledMask[i]);
  let pendingPreviews = [];
  let fadeCursor = 0;
  const fadeDebt = [0, 0, 0, 0, 0];
  const burstFade = [false, false, false, false, false];
  let res = initialResources;
  let contextDirty = false;
  let disposed = false;
  let cold = true;
  let ready = false;
  const locCache = /* @__PURE__ */ new WeakMap();
  const params = {
    preset: "summer",
    weather: "partly_cloudy",
    season: "summer",
    tod: "day",
    style: "realistic",
    seed: defaultDailySeed(),
    archetype: "auto",
    sunElevationDeg: 44,
    sunAzimuthDeg: -48,
    windSpeed: 7.5,
    windAngleDeg: 64,
    coverage: 0.38,
    cloudBaseM: 1250,
    haze: 1,
    overcast: 0,
    fogBoost: 0,
    wetness: 0,
    snowCover: 0,
    precipType: 0,
    precipIntensity: 0,
    visibilityKm: 20,
    nightFactor: 0,
    refAltitudeM: 0,
    quality: "balanced",
    morphTickMode: "slow",
    cloudsEnabled: true,
    precipEnabled: true
  };
  const defaults = { ...params };
  let userSeed = options.seed !== void 0 ? normalizeSeed(options.seed) : params.seed;
  let runtimeFrame;
  let todOverride = false, seasonOverride = false;
  function resolvedSeason() {
    const fixed = SEASONS[params.season] || SEASONS.summer;
    return runtimeFrame && !seasonOverride ? { tint: runtimeFrame.seasonTintRgb, numId: runtimeFrame.seasonNumId, baseSnow: runtimeFrame.baseSnow } : fixed;
  }
  const effectiveWindSpeed = () => Math.max(0, params.windSpeed + (runtimeFrame?.windSpeedDelta ?? 0));
  const effectiveCloudBase = () => params.cloudBaseM + (runtimeFrame?.cloudBaseDeltaM ?? 0);
  function setRuntimeBlend(frame) {
    runtimeFrame = frame;
    if (frame && !todOverride) {
      sunW = computeSunDirection(frame.sunElevationDeg, frame.sunAzimuthDeg);
      params.nightFactor = frame.nightFactor;
    } else {
      sunW = computeSunDirection(params.sunElevationDeg, params.sunAzimuthDeg);
      params.nightFactor = TOD_MODES[params.tod].nightFactor;
    }
    palette = null;
    updateWind();
  }
  let presetChanged = true;
  let compositionDirty = true;
  let sunW = computeSunDirection(params.sunElevationDeg, params.sunAzimuthDeg);
  let palette = null;
  const styleWeights = [1, 0, 0];
  let targetStyleWeights = [1, 0, 0];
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
  let rr = 0;
  let morphTick = 0;
  let morphCycleCount = 0;
  let activeBakeLayer = -1;
  let bakePxThisFrame = 0;
  let compositePxThisFrame = 0;
  let bakeMs = 0;
  const pxHistory = new Float64Array(STATS_WINDOW);
  let pxHead = 0, pxFilled = 0, pxSum = 0;
  const compCache = /* @__PURE__ */ new Map();
  const canvas = gl.canvas;
  const onLost = (event) => {
    event.preventDefault();
    contextDirty = true;
  };
  if (canvas && typeof canvas.addEventListener === "function") {
    canvas.addEventListener("webglcontextlost", onLost);
  }
  function destroyResources() {
    if (!res) return;
    if (!contextDirty && !gl.isContextLost()) {
      destroySkyResources(gl, res);
    }
    res = null;
  }
  function build() {
    res = runInitSync(buildSkyResources(gl, profile, {}));
    contextDirty = false;
    cold = true;
    ready = false;
    pendingPreviews = [];
    fadeDebt.fill(0);
    burstFade.fill(false);
    fadeCursor = 0;
  }
  const num = (v) => v === null || v === void 0 || v === "" ? null : Number.isFinite(Number(v)) ? Number(v) : null;
  function updateWind() {
    const wa = params.windAngleDeg * DEG2;
    const wx = Math.sin(wa) * effectiveWindSpeed();
    const wz = -Math.cos(wa) * effectiveWindSpeed();
    windVec = [wx, wz];
    const lateral = wx;
    for (let i = 0; i < LAYER_COUNT; i++) {
      omega[i] = lateral * profile.layers[i].sweep / SWEEP_REF_M;
    }
  }
  function effectiveSnowCover() {
    const S = resolvedSeason();
    return clamp(Math.max(params.snowCover, S.baseSnow) + (params.season === "winter" && params.weather === "snow" ? 0.12 : 0), 0, 1);
  }
  function resolvedArchetype() {
    return resolveArchetype(params.seed, params.archetype, params.weather);
  }
  function setSeed(nextSeed) {
    const s = normalizeSeed(nextSeed);
    userSeed = s;
    if (s !== params.seed) {
      params.seed = s;
      compositionDirty = true;
    }
    return params.seed;
  }
  function randomizeSeed() {
    const prevArch = resolvedArchetype();
    const raw = (Math.floor(Date.now() % 1e8) ^ Math.imul(params.seed, 1664525) ^ Math.floor(Math.random() * 2147483647)) >>> 0;
    let next = normalizeSeed(hashSeed(raw, params.seed));
    if (params.archetype === "auto") {
      for (let attempt = 0; attempt < 6; attempt++) {
        if (resolveArchetype(next, "auto", params.weather) !== prevArch) break;
        next = normalizeSeed(hashSeed(next, attempt + 17));
      }
    }
    params.seed = next;
    userSeed = next;
    compositionDirty = true;
    return params.seed;
  }
  function applyWeatherState2(payload) {
    const { quality, morphTickMode, cloudsEnabled, precipEnabled, refAltitudeM } = params;
    Object.assign(params, defaults, { seed: userSeed, quality, morphTickMode, cloudsEnabled, precipEnabled, refAltitudeM });
    palette = null;
    presetChanged = true;
    compositionDirty = true;
    lightning = 0;
    lightningAge = 99;
    todOverride = payload?.tod !== void 0;
    seasonOverride = payload?.season !== void 0;
    payload = payload ?? {};
    const src = payload.wmoCode != null ? wmoToWeatherState(payload.wmoCode, payload) : payload;
    const patch = {};
    const prevArch = resolvedArchetype();
    if (typeof src.weather === "string") {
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
        if (W.id === "thunderstorm") {
          nextLightningAt = simTime + 1.8;
          lightningAge = 99;
        } else {
          lightning = 0;
          lightningAge = 99;
        }
      }
    }
    if (typeof src.season === "string") {
      const sid = src.season.trim().toLowerCase();
      if (SEASONS[sid]) params.season = sid;
    }
    if (typeof src.tod === "string") {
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
    if (typeof src.style === "string") patch.style = src.style;
    if (src.instantStyle) patch.instantStyle = true;
    if (src.seed !== void 0) patch.seed = src.seed;
    if (typeof src.archetype === "string") patch.archetype = src.archetype;
    const vis = num(src.visibilityKm);
    if (vis !== null) {
      params.visibilityKm = clamp(vis, 0.2, 50);
      params.fogBoost = clamp(smoothstep(10, 0.6, params.visibilityKm), 0, 1);
      if (src.haze === void 0) patch.haze = clamp(lerp(0.85, 2.2, params.fogBoost), 0.2, 2.5);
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
    for (const key of ["sunElevationDeg", "sunAzimuthDeg", "windSpeed", "windAngleDeg", "coverage", "cloudBaseM", "haze"]) {
      if (src[key] !== void 0) patch[key] = src[key];
    }
    if (src.precipType !== void 0) params.precipType = src.precipType;
    setParams(patch);
    setRuntimeBlend(runtimeFrame);
    if (resolvedArchetype() !== prevArch) compositionDirty = true;
    return getEnvironmentState();
  }
  function setParams(partial) {
    if (!partial || typeof partial !== "object") return;
    const p = partial;
    if (typeof p.preset === "string") {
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
          haze: P.haze
        });
        if (id === "sunset") {
          params.tod = "golden";
          params.nightFactor = TOD_MODES.golden.nightFactor;
        } else if (id === "alpine-dawn") {
          params.tod = "dawn";
          params.nightFactor = TOD_MODES.dawn.nightFactor;
        } else if (id === "blue") {
          params.tod = "blue";
          params.nightFactor = 1;
        } else {
          params.tod = "day";
          params.nightFactor = 0;
        }
        if (id === "storm") {
          params.weather = "overcast";
          params.overcast = 0.72;
          params.fogBoost = 0.16;
          params.wetness = 0.18;
          params.precipType = 0;
          params.precipIntensity = 0;
        } else if (id === "summer" || id === "breeze" || id === "sunset" || id === "alpine-dawn") {
          params.weather = "partly_cloudy";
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
    if (typeof p.style === "string") {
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
    if (p.seed !== void 0 && p.seed !== null && p.seed !== "") {
      const nextSeed = normalizeSeed(p.seed);
      if (nextSeed !== params.seed) {
        params.seed = nextSeed;
        compositionDirty = true;
      }
    }
    if (typeof p.archetype === "string") {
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
    if (alt !== null) params.refAltitudeM = clamp(alt, -100, 3e3);
    if (typeof p.quality === "string" && QUALITY[p.quality.toLowerCase()]) {
      params.quality = p.quality.toLowerCase();
    }
    if (typeof p.morphTickMode === "string" && MORPH_MODES.includes(p.morphTickMode)) {
      params.morphTickMode = p.morphTickMode;
    }
    if (typeof p.cloudsEnabled === "boolean") {
      params.cloudsEnabled = p.cloudsEnabled;
    }
    if (typeof p.precipEnabled === "boolean") {
      params.precipEnabled = p.precipEnabled;
    }
    sunW = computeSunDirection(params.sunElevationDeg, params.sunAzimuthDeg);
    palette = null;
    updateWind();
  }
  function currentPalette() {
    if (runtimeFrame && !todOverride) return runtimeFrame.palette;
    if (!palette) {
      const todBase = TOD_MODES[params.tod]?.basePreset;
      const baseKey = todBase && PRESET_DATA[todBase] ? todBase : params.preset;
      palette = gradePalette(PRESET_DATA[baseKey] || PRESET_DATA.summer, params.sunElevationDeg, {
        weather: params.weather,
        season: params.season,
        tod: params.tod,
        overcast: params.overcast,
        fogBoost: params.fogBoost,
        nightFactor: params.nightFactor
      });
    }
    return palette;
  }
  setParams({ ...options, instantStyle: true });
  if (options.weather || options.season || options.tod || options.wmoCode !== void 0) {
    const { seed: optionSeed, ...weatherOptions } = options;
    applyWeatherState2({ ...weatherOptions, ...optionSeed !== void 0 ? { seed: normalizeSeed(optionSeed) } : {}, instantStyle: true });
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
    if (globalThis.skyTune.playing === false) dt = 0;
    lastDt = dt;
    simTime += dt;
    const blend = dt > 0 ? 1 - Math.exp(-dt * 12) : 1;
    let sum = 0;
    for (let i = 0; i < 3; i++) {
      styleWeights[i] += (targetStyleWeights[i] - styleWeights[i]) * blend;
      sum += styleWeights[i];
    }
    if (sum > 1e-6) {
      styleWeights[0] /= sum;
      styleWeights[1] /= sum;
      styleWeights[2] /= sum;
    }
    for (let i = 0; i < LAYER_COUNT; i++) {
      theta[i] = mod(theta[i] + omega[i] * dt, profile.layers[i].period);
    }
    const wx = windVec[0], wz = windVec[1];
    for (let c = 0; c < 3; c++) {
      const k = SHADOW_FACTORS[c] * dt / SHADOW_SCALES[c];
      shadowShift[c][0] = mod(shadowShift[c][0] - wx * k, 1);
      shadowShift[c][1] = mod(shadowShift[c][1] - wz * k, 1);
    }
    evo = mod(evo + dt * (runtimeFrame?.evolutionRateScale ?? 1), 1e6);
    if (params.weather === "thunderstorm") {
      if (simTime >= nextLightningAt) {
        lightningAge = 0;
        const jitter = 4.2 + (Math.sin(simTime * 12.7) * 0.5 + 0.5) * 4.4;
        nextLightningAt = simTime + jitter;
      }
      lightningAge += dt;
      if (lightningAge < 0.72) {
        const p1 = Math.exp(-Math.pow((lightningAge - 0.05) / 0.045, 2));
        const p2 = 0.72 * Math.exp(-Math.pow((lightningAge - 0.2) / 0.075, 2));
        const tail = 0.22 * Math.exp(-Math.max(0, lightningAge - 0.24) * 5.2);
        lightning = clamp(p1 + p2 + tail, 0, 1);
      } else {
        lightning = 0;
      }
    } else {
      lightning = 0;
    }
  }
  const layerShift = (i) => mod(-theta[i] / profile.layers[i].period, 1);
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
    const thetaAt = index < LAYER_COUNT ? mod(theta[index] + omega[index] * lead, profile.layers[index].period) : 0;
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
      base: effectiveCloudBase(),
      quality,
      scroll: mod((evo + lead) * RISE_SPEED, 8e3),
      theta: thetaAt
    };
  }
  const { setupUnit, bindNoise } = createSkyBakeSetup(gl, { get res() {
    return res;
  }, params, compFor });
  function drawTiles(unit, target, first, count) {
    if (unit.index === 2 && globalThis.skyTune.unifiedCloudFbo && !globalThis.skyTune.baseline) return;
    gl.bindFramebuffer(gl.FRAMEBUFFER, target.fbo);
    gl.viewport(0, 0, unit.w, unit.h);
    gl.enable(gl.SCISSOR_TEST);
    for (let k = first; k < first + count; k++) {
      const x = k % unit.cols * TILE_W, y = Math.floor(k / unit.cols) * TILE_H;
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
    const frames = burst ? Math.ceil(unit.tiles / profile.burstTiles) : unit.tiles * (mode === "slow" ? 3 : 1);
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
    if (unit.fade === 0) {
      [unit.B, unit.S] = [unit.S, unit.B];
    } else if (unit.fade < 1) {
      [unit.A, unit.B, unit.S, unit.D] = [unit.D, unit.S, unit.A, unit.B];
    } else {
      [unit.A, unit.B, unit.S] = [unit.B, unit.S, unit.A];
    }
    const wasBurst = !!unit.stage.burst;
    unit.snap = unit.stage.snap;
    unit.stage = null;
    unit.fade = 0;
    fadeDebt[unit.index] = 0;
    burstFade[unit.index] = wasBurst;
    unit.fadeDur = dur;
  }
  function previewUnit(unit) {
    if (unit.index === 2 && globalThis.skyTune.unifiedCloudFbo && !globalThis.skyTune.baseline) return;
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
    unit.snap = { ...snap, quality: "preview" };
    unit.fade = 1;
    fadeDebt[unit.index] = 0;
    burstFade[unit.index] = false;
    startStage(unit, true);
    activeBakeLayer = unit.index;
  }
  function previewAll() {
    pendingPreviews = res.units.flatMap((unit) => unit ? [unit.index] : []);
    if (cold || !profile.amortizePreview) {
      for (const index of pendingPreviews) previewUnit(res.units[index]);
      pendingPreviews = [];
    } else if (pendingPreviews.length) {
      previewUnit(res.units[pendingPreviews.shift()]);
    }
    ready = true;
  }
  function differs(unit, snap) {
    if (snap.preset !== params.preset || snap.quality !== params.quality) return true;
    if (snap.seed !== params.seed || snap.resolvedArchetype !== resolvedArchetype()) return true;
    if (Math.abs(snap.coverage - params.coverage) > 0.02) return true;
    if (Math.abs(snap.base - effectiveCloudBase()) > 25) return true;
    return unit.index !== 0 && angleBetween(snap.sunW, sunW) > SUN_REBAKE_RAD;
  }
  function scheduleChanges() {
    for (const unit of res.units) {
      if (!unit) continue;
      const ref = unit.stage ? unit.stage.snap : unit.snap;
      if (!ref || !differs(unit, ref)) continue;
      if (!unit.stage || !unit.stage.burst) startStage(unit, true);
    }
  }
  function runBakes() {
    if (globalThis.skyTune.playing === false) return;
    let budget = profile.burstTiles;
    let bursting = false;
    for (const index of BURST_ORDER) {
      const unit2 = res.units[index];
      if (!unit2 || !unit2.stage || !unit2.stage.burst) continue;
      bursting = true;
      if (budget <= 0) continue;
      budget -= bakeStage(unit2, budget);
      if (unit2.stage.done >= unit2.tiles) promote(unit2, BURST_FADE);
    }
    if (bursting) return;
    const mode = params.morphTickMode;
    if (mode === "off" || !morphOrder.length) return;
    if (mode === "slow" && morphTick++ % 3 !== 0) return;
    const unit = res.units[morphOrder[rr]];
    if (!unit.stage) startStage(unit, false);
    bakeStage(unit, 1);
    if (unit.stage.done >= unit.tiles) {
      promote(unit, MORPH_FADE[mode]);
      morphCycleCount++;
      rr = (rr + 1) % morphOrder.length;
    }
  }
  function updateFades(dt) {
    const prog = res.mix, u = prog.u;
    let bound = false;
    for (const unit of res.units) {
      if (unit && unit.fade < 1) fadeDebt[unit.index] += dt;
    }
    let budget = profile.maxFadesPerFrame;
    const first = fadeCursor;
    for (let offset = 0; offset <= SHADOW_UNIT; offset++) {
      const index = (first + offset) % (SHADOW_UNIT + 1);
      const unit = res.units[index];
      if (!unit || unit.fade >= 1) continue;
      if (budget-- <= 0) break;
      fadeCursor = (index + 1) % (SHADOW_UNIT + 1);
      unit.fade = Math.min(1, unit.fade + fadeDebt[index] / unit.fadeDur);
      fadeDebt[index] = 0;
      if (unit.fade >= 1) {
        burstFade[index] = false;
        continue;
      }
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
  const nativeUse = gl.useProgram.bind(gl);
  gl.useProgram = (program) => {
    nativeUse(program);
    if (!program) return;
    const t = globalThis.skyTune, on = !t.baseline;
    const sculpt = gl.getUniformLocation(program, "uSculpt");
    if (sculpt) {
      const c = globalThis.skyCoverage || 0;
      gl.uniform1f(sculpt, on && t.overcastSculpt ? ((x) => x * x * (3 - 2 * x))(Math.max(0, Math.min(1, (c - 0.5) / 0.45))) : 0);
    }
    const v4 = gl.getUniformLocation(program, "uV4");
    if (v4) gl.uniform2f(v4, on && t.horizonDissolve ? 1 : 0, on && t.overcastSculpt ? 1 : 0);
    const spread = gl.getUniformLocation(program, "uOverheadSpread");
    if (spread) gl.uniform1f(spread, on ? (t.overheadSpread || 0) : 0);
    const v5 = gl.getUniformLocation(program, "uV5");
    if (v5) gl.uniform3f(v5, on && t.unifiedCloudFbo ? 1 : 0, on && t.cirrusRefactor ? t.cirrusAmount : 0, on && t.cirrusRefactor ? t.cirrusSparsity : 0);
    const u = gl.getUniformLocation(program, "uFix");
    if (u) gl.uniform4f(u, on && t.fixZenithCap ? 1 : 0, on && t.fixOverheadVolume ? 1 : 0, on && t.fixMarchBounds ? 1 : 0, on && t.fixSunBalance ? 1 : 0);
  };
  const baselinePuff = runInitSync(compileProgramSteps(gl, FULLSCREEN_VERTEX, BASELINE_PUFF, "baseline puff"));
  res.programs.push(baselinePuff);
  let tunedPuff = res.puff;
  globalThis.skyTuner = { debug: () => res.units.map((u) => u && [u.index, u.w, u.h]), fingerprint() {
    const saved = saveGL(gl);
    try {
      return res.units.filter((u) => u && (u.index === 0 || u.index === 2 || u.index === 3)).map((u) => {
        gl.bindFramebuffer(gl.FRAMEBUFFER, u.B.fbo);
        const p = new Uint8Array(u.w * u.h * 4);
        gl.readPixels(0, 0, u.w, u.h, gl.RGBA, gl.UNSIGNED_BYTE, p);
        let hash = 2166136261, nonzero = 0;
        for (const v of p) {
          hash = Math.imul(hash ^ v, 16777619);
          if (v) nonzero++;
        }
        return { hash: hash >>> 0, nonzero };
      });
    } finally {
      restoreGL(gl, saved);
    }
  }, source: PUFF_FRAGMENT, bakeMs: 0, revision: 0, compile(source) {
    const next = runInitSync(compileProgramSteps(gl, FULLSCREEN_VERTEX, source, "PUFF_FRAGMENT"));
    const old = tunedPuff;
    tunedPuff = next;
    res.programs.push(next);
    if (old !== baselinePuff) {
      res.programs.splice(res.programs.indexOf(old), 1);
      gl.deleteProgram(old.program);
    }
    this.rebake();
  }, rebake() {
    res.puff = globalThis.skyTune.baseline ? baselinePuff : tunedPuff;
    const saved = saveGL(gl), start = performance.now();
    try {
      for (const c of SAVE_CAPS) gl.disable(gl[c]);
      gl.colorMask(true, true, true, true);
      gl.bindVertexArray(res.vao);
      bindNoise();
      for (const u of res.units) if (u && !(globalThis.skyTune.unifiedCloudFbo && !globalThis.skyTune.baseline && u.index === 2)) {
        const snap = makeSnap(u.index, params.quality, 0);
        setupUnit(u, snap, QUALITY[params.quality] || QUALITY.balanced);
        drawTiles(u, u.B, 0, u.tiles);
        u.snap = snap;
        u.fade = 1;
        u.stage = null;
      }
      cold = false;
      presetChanged = false;
      compositionDirty = false;
      pendingPreviews = [];
      ready = true;
      gl.readPixels(0, 0, 1, 1, gl.RGBA, gl.UNSIGNED_BYTE, new Uint8Array(4));
      this.bakeMs = performance.now() - start;
      this.revision++;
    } finally {
      restoreGL(gl, saved);
    }
  } };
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
        if (gl.isContextLost()) {
          contextDirty = true;
          return;
        }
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
          theta[0] = 0;
          theta[1] = 0;
          theta[2] = 0;
          theta[3] = 0;
        }
        previewAll();
        cold = false;
        presetChanged = false;
        compositionDirty = false;
      } else if (pendingPreviews.length) {
        previewUnit(res.units[pendingPreviews.shift()]);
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
  const { displayTexture, bindSamplers, drawSkyBackdrop, drawPrecipitation, drawLayerMapsDebug } = createSkyDraw(gl, {
    get res() {
      return res;
    },
    profile,
    get moonDir() {
      return moonLighting().moonDir;
    },
    get moonColor() {
      return moonLighting().moonColor;
    },
    precipCount: profile.precipCount,
    get disposed() {
      return disposed;
    },
    get params() {
      return params;
    },
    get styleWeights() {
      return styleWeights;
    },
    get sunW() {
      return sunW;
    },
    get simTime() {
      return simTime;
    },
    get windVec() {
      return windVec;
    },
    get shadowShift() {
      return shadowShift;
    },
    get lightning() {
      return lightning;
    },
    get locCache() {
      return locCache;
    },
    get currentPalette() {
      return currentPalette;
    },
    get effectiveSnowCover() {
      return effectiveSnowCover;
    },
    get resolvedArchetype() {
      return resolvedArchetype;
    },
    get ready() {
      return ready;
    },
    get contextDirty() {
      return contextDirty;
    },
    get layerShift() {
      return layerShift;
    },
    getDebugInfo,
    resolvedSeason,
    effectiveWindSpeed
  });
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
      fogDensity: pal.fogDensity
    };
  }
  function moonLighting() {
    return computeMoonLighting(sunW, currentPalette().sunColor, params.nightFactor, params.overcast, params.fogBoost);
  }
  function getEnvironmentFrame() {
    return getEnvironmentState();
  }
  function isTransitioning() {
    return !disposed && (cold || presetChanged || compositionDirty || pendingPreviews.length > 0 || !!res && res.units.some((unit) => unit && (unit.stage?.burst || burstFade[unit.index] && unit.fade < 1)) || styleWeights.some((weight, i) => Math.abs(weight - targetStyleWeights[i]) > 1e-4));
  }
  function getEnvironmentState() {
    const pal = currentPalette();
    const seasonObj = resolvedSeason();
    return {
      time: simTime,
      dt: lastDt,
      preset: params.preset,
      weather: params.weather,
      season: runtimeFrame && !seasonOverride ? runtimeFrame.seasonLabel : params.season,
      tod: runtimeFrame && !todOverride ? runtimeFrame.todLabel : params.tod,
      style: params.style,
      seed: params.seed,
      archetype: params.archetype,
      resolvedArchetype: resolvedArchetype(),
      styleWeights: styleWeights.slice(),
      sunDir: sunW.slice(),
      sunColor: pal.sunColor.slice(),
      ...moonLighting(),
      mid: pal.mid.slice(),
      sunGlow: pal.sunGlow.slice(),
      starAmt: runtimeFrame && !todOverride ? runtimeFrame.starAmt : params.nightFactor,
      profileId: profile.id,
      enabledLayers: profile.enabledLayers.slice(),
      ambientColor: pal.ambientSky.slice(),
      fogColor: pal.hazeColor.slice(),
      fogDensity: pal.fogDensity,
      zenith: pal.zenith.slice(),
      horizon: pal.horizon.slice(),
      haze: params.haze,
      exposure: pal.exposure,
      windVec: windVec.slice(),
      windSpeed: effectiveWindSpeed(),
      windAngleDeg: params.windAngleDeg,
      coverage: params.coverage,
      cloudBaseM: effectiveCloudBase(),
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
      seasonTint: seasonObj.tint.slice()
    };
  }
  function getDebugInfo() {
    const unit = res ? res.units[activeBakeLayer >= 0 ? activeBakeLayer : morphOrder[rr] ?? -1] : null;
    const warming = cold || presetChanged || compositionDirty || !!res && res.units.some((u) => u?.stage?.burst);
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
      skySize: [profile.layers[1].w, profile.layers[1].h],
      shadowSize: profile.shadowSize,
      compositePxThisFrame,
      bakeMs
    };
  }
  function dispose() {
    if (disposed) return;
    destroyResources();
    if (canvas && typeof canvas.removeEventListener === "function") {
      canvas.removeEventListener("webglcontextlost", onLost);
    }
    disposed = true;
  }
  return {
    setRuntimeBlend,
    setParams,
    applyWeatherState: applyWeatherState2,
    setSeed,
    randomizeSeed,
    stepBake,
    bindSamplers,
    drawSkyBackdrop,
    drawPrecipitation,
    drawLayerMapsDebug,
    getEnvironmentState,
    getEnvironmentFrame,
    getProfile: () => profile,
    isTransitioning,
    getSunDirection,
    getPaletteColors,
    getDebugInfo,
    dispose
  };
}

// agents-plugin-tool/frontend/src/scenery/ground-meadow-terrain.ts
var GRASS_COUNTS = Object.freeze({
  lite: 12e3,
  balanced: 24e3,
  high: 4e4
});
var RIBBON_COUNTS = Object.freeze({
  lite: 4e3,
  balanced: 6400,
  high: 8800
});
var LAKE_ZC = -520;
var LAKE_HL = 290;
var LAKE_DEPTH = 34;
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
    if (h < 0) h = 0;
    else if (h > 1) h = 1;
    const ex = px - s.dx * h, ez = pz - s.dz * h;
    const d2 = ex * ex + ez * ez;
    if (d2 < best) {
      best = d2;
      bt = (s.L0 + h * s.l) / poly.L;
    }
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
var RANGE_MAIN = [
  [-6200, -2400],
  [-4200, -3200],
  [-2500, -3650],
  [-1050, -3950],
  [120, -4250],
  [1350, -3850],
  [2700, -3400],
  [4400, -2850],
  [6400, -2100]
];
var RANGE_BACK = [
  [-5600, -5600],
  [-2900, -6400],
  [-520, -6850],
  [560, -7050],
  [2300, -6400],
  [4500, -5550],
  [6500, -4700]
];
var FLANK_WEST = [[-1380, -340], [-1120, -980], [-1380, -1850], [-1950, -2750]];
var FLANK_EAST = [[1340, -360], [1080, -1020], [1360, -1900], [1980, -2800]];
function createAlpineHeightfield() {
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
  const lakeCx = (z) => -28 + 72 * Math.sin(z * 46e-4) + 28 * Math.cos(z * 92e-4 + 0.7);
  const lakeHw = (z) => 245 + 95 * smoothstep(-230, -520, z) - 55 * smoothstep(-640, -840, z) + 24 * Math.sin(z * 0.013 + 1.1);
  function lakeS(x, z) {
    const hw = lakeHw(z);
    const dx = (x - lakeCx(z)) / hw;
    const dz = (z - LAKE_ZC) / LAKE_HL;
    const base = Math.pow(Math.pow(Math.abs(dx), 2.4) + Math.pow(Math.abs(dz), 2.4), 1 / 2.4);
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
      const meadowRise = 2.4 * smoothstep(0, 18, dd) + 23 * Math.pow(smoothstep(0, 225, dd), 1.42) * (0.42 + 0.58 * frontMask) + 64 * (1 - Math.exp(-Math.max(dd - 190, 0) / 680)) * (1 - 0.72 * frontMask);
      const shoulder = (1.6 * Math.sin(x * 0.024 - 0.5) + 0.9 * Math.cos(x * 0.052 + z * 0.018)) * smoothstep(4, 34, Math.hypot(x, z)) * frontMask;
      const roll = (fbm2D(nz2, x * 85e-4 + 1.4, z * 85e-4 - 0.8, 3) * 2.2 + fbm2D(nz3, x * 0.028, z * 0.028, 2) * 0.45) * smoothstep(8, 52, dd);
      h = meadowRise + roll + shoulder;
      const camSpot = Math.exp(-(x * x / (44 * 44) + (z + 1) * (z + 1) / (36 * 36)));
      h += camSpot * 1.6;
      detailFade = 0.1 + 0.9 * smoothstep(0, 36, dd);
    }
    const land = smoothstep(1.04, 1.55, s);
    polyQuery(westPoly, x, z, q);
    if (q.d < 1100) {
      const m = 1 - q.d / 1100;
      const w = land * smoothstep(0, 0.22, m);
      if (w > 0) {
        const rd = ridged2D(nz2, x * 16e-4 + 2.3, z * 16e-4 - 1.7, 5);
        const mh = (290 + 185 * smoothstep(0.1, 0.9, q.t)) * Math.pow(m, 1.85) * (0.64 + 0.48 * rd);
        h = lerp(h, smax(h, mh, 75), w);
      }
    }
    polyQuery(eastPoly, x, z, q);
    if (q.d < 1100) {
      const m = 1 - q.d / 1100;
      const w = land * smoothstep(0, 0.22, m);
      if (w > 0) {
        const rd = ridged2D(nz2, x * 16e-4 - 3.1, z * 16e-4 + 2.4, 5);
        const mh = (275 + 200 * smoothstep(0.1, 0.9, q.t)) * Math.pow(m, 1.85) * (0.64 + 0.48 * rd);
        h = lerp(h, smax(h, mh, 75), w);
      }
    }
    polyQuery(mainPoly, x, z, q);
    if (q.d < 2450) {
      const m = 1 - q.d / 2450;
      const w = land * smoothstep(0, 0.16, m);
      if (w > 0) {
        const u = q.t * 12;
        const k = Math.min(13, Math.floor(u));
        const tri = 1 - Math.abs(2 * (u - Math.floor(u)) - 1);
        const colDip = 1 - 0.36 * Math.exp(-Math.pow((q.t - 0.5) / 0.12, 2));
        const crest = (470 + 320 * Math.pow(tri, 1.35) * peakK[k]) * colDip;
        const rd1 = ridged2D(nz1, x * 95e-5 + 3.3, z * 95e-5 - 1.1, 5);
        const rd2 = ridged2D(nz3, x * 24e-4 - 1.8, z * 24e-4 + 4.1, 4);
        let mh = crest * Math.pow(m, 1.55) * (0.56 + 0.46 * rd1 + 0.22 * rd2) + 72 * Math.pow(m, 6);
        const strataOff = 22 * nz3(x * 24e-4, z * 24e-4);
        mh = terrace(mh + strataOff, 54, 0.24 * smoothstep(170, 410, mh) * (1 - smoothstep(720, 900, mh))) - strataOff;
        h = lerp(h, smax(h, mh, 95), w);
      }
    }
    polyQuery(backPoly, x, z, q);
    if (q.d < 3100) {
      const m = 1 - q.d / 3100;
      const w = land * smoothstep(0, 0.16, m);
      if (w > 0) {
        const u = q.t * 9;
        const k = Math.min(13, Math.floor(u));
        const tri = 1 - Math.abs(2 * (u - Math.floor(u)) - 1);
        const heroBoost = 1 + 0.26 * Math.exp(-Math.pow((q.t - 0.5) / 0.18, 2));
        const crest = (780 + 465 * Math.pow(tri, 1.3) * peakK[k]) * heroBoost;
        const rd1 = ridged2D(nz3, x * 68e-5 + 6.4, z * 68e-5 + 2.9, 6);
        const rd2 = ridged2D(nz1, x * 19e-4 + 1.2, z * 19e-4 - 5.3, 4);
        const mh = crest * Math.pow(m, 1.48) * (0.58 + 0.42 * rd1 + 0.2 * rd2);
        h = lerp(h, smax(h, mh, 150), w);
      }
    }
    const rf = Math.hypot(x * 0.85, z + 1400);
    if (rf > 4200) {
      const rim = ridged2D(nz1, x * 28e-5 + 7.1, z * 28e-5 - 3.3, 5) * 1050 * smoothstep(4200, 8200, rf) - 55;
      h = smax(h, rim, 160);
    }
    const mtnRough = smoothstep(50, 190, h);
    if (mtnRough > 1e-3) {
      h += (ridged2D(nz2, x * 45e-4 + 1.7, z * 45e-4 - 2.3, 3) * (18 + 0.055 * h) + fbm2D(nz3, x * 0.016, z * 0.016, 3) * (4.5 + 0.015 * h)) * mtnRough * detailFade;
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
function* buildTerrainMeshSteps(gl, hf) {
  const NA = 340;
  const WARP = 0.44;
  const th = new Float64Array(NA + 1);
  const sn = new Float64Array(NA + 1);
  const cs = new Float64Array(NA + 1);
  for (let j = 0; j <= NA; j++) {
    const u = j / NA * 2 - 1;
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
    if (i % 8 === 7 || i === NR - 1) yield "meadow terrain heights";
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
      ao[o] = clamp(1 - (avg - hgt[o]) / Math.max(sp, 0.6) * 1.45, 0.36, 1);
    }
    if (i % 16 === 15 || i === NR - 1) yield "meadow terrain normals";
  }
  const idx = new Uint32Array((NR - 1) * NA * 6);
  let k = 0;
  for (let i = 0; i < NR - 1; i++) {
    for (let j = 0; j < NA; j++) {
      const a = i * NC + j, b = a + 1, c = a + NC, d = c + 1;
      idx[k++] = a;
      idx[k++] = b;
      idx[k++] = c;
      idx[k++] = b;
      idx[k++] = d;
      idx[k++] = c;
    }
  }
  yield "meadow terrain indices";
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
function buildBladeTemplate(gl, bladeCount) {
  const verts = [];
  const subs = [];
  const indices = [];
  const hs = [0, 0.34, 0.68, 1];
  const bends = [0, 0.08, 0.24, 0.44];
  const subAngles = bladeCount === 3 ? [0, 1.05, 2.15] : [0];
  const subHeights = bladeCount === 3 ? [1, 0.86, 0.72] : [1];
  const subOffsets = bladeCount === 3 ? [-0.6, 0.55, 0.05] : [0];
  const bendSigns = bladeCount === 3 ? [1, -0.82, 0.65] : [1];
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
    verts.push(0, hs[3], bends[3] * bendSign, subYaw);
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
      const r = isNear ? 0.9 + Math.pow(uR, 0.66) * 19.1 : 16 + Math.pow(uR, 0.85) * 48;
      const uA = rng() * 2 - 1;
      const az = (0.72 * uA + 0.28 * uA * uA * uA) * 102 * DEG2;
      const x = r * Math.sin(az);
      const z = -r * Math.cos(az);
      const y = hf.H(x, z);
      if (y < 1.1) continue;
      const n = hf.normalAt(x, z, 0.5);
      if (n[1] < 0.7) continue;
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
    totalInstances: mainBatch.count + accentBatch.count
  };
}
function buildMeadowRibbonTemplate(gl) {
  const segs = 12;
  const verts = [];
  const indices = [];
  const peakRaw = [0.56, 0.88, 0.78, 1.04, 0.84, 1.08, 0.92, 1.05, 0.82, 0.94, 0.76, 0.52];
  const valleyRaw = [0, 0.18, 0.24, 0.22, 0.28, 0.24, 0.3, 0.22, 0.26, 0.22, 0.18, 0.14, 0];
  for (let i = 0; i <= segs; i++) {
    const u = i / segs;
    const x = u - 0.5;
    const arch = (1 - 4 * x * x) * 0.24;
    verts.push(x, 0, arch, u);
  }
  for (let i = 0; i <= segs; i++) {
    const u = i / segs;
    const x = u - 0.5;
    const env = Math.sin(u * Math.PI);
    const arch = (1 - 4 * x * x) * 0.3;
    verts.push(x, valleyRaw[i] * Math.pow(env, 0.45), arch, u);
  }
  const peakBase = 2 * (segs + 1);
  for (let i = 0; i < segs; i++) {
    const u = (i + 0.5 + (i % 2 === 0 ? -0.1 : 0.1)) / segs;
    const x = u - 0.5;
    const env = Math.pow(Math.sin(u * Math.PI), 0.35);
    const arch = (1 - 4 * x * x) * 0.4;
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
  let attempts = 0;
  let zonePlaced = 0;
  while (zonePlaced < nearSlopeTarget && attempts < nearSlopeTarget * 8) {
    attempts++;
    const uR = rng();
    const r = 14 + Math.pow(uR, 0.76) * 242;
    const uA = rng() * 2 - 1;
    const wideWing = rng() < 0.18;
    const maxDeg = wideWing ? 94 : 64;
    const az = (0.56 * uA + 0.44 * uA * uA * uA) * maxDeg * DEG2;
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
    posData[o] = x;
    posData[o + 1] = y;
    posData[o + 2] = z;
    posData[o + 3] = rng();
    metaData[o] = n[0];
    metaData[o + 1] = n[2];
    metaData[o + 2] = w;
    metaData[o + 3] = h;
    kindData[placed] = 0;
    placed++;
    zonePlaced++;
  }
  attempts = 0;
  zonePlaced = 0;
  while (zonePlaced < shoreReedTarget && attempts < shoreReedTarget * 40) {
    attempts++;
    const x = (rng() * 2 - 1) * 390;
    const z = -175 - rng() * 195;
    const s = hf.lakeS(x, z);
    if (s < 0.996 || s > 1.095) continue;
    if (fbm2D(nzShore, x * 0.022, z * 0.022, 2) < -0.34 && rng() < 0.55) continue;
    const y = hf.H(x, z);
    if (y < -0.18 || y > 2.8) continue;
    const n = hf.normalAt(x, z, 0.8);
    if (n[1] < 0.62) continue;
    const w = 2.8 + rng() * 2.8;
    const h = 1.55 + rng() * 1.35;
    const o = placed * 4;
    posData[o] = x;
    posData[o + 1] = Math.max(y, -0.05);
    posData[o + 2] = z;
    posData[o + 3] = rng();
    metaData[o] = n[0];
    metaData[o + 1] = n[2];
    metaData[o + 2] = w;
    metaData[o + 3] = h;
    kindData[placed] = 1;
    placed++;
    zonePlaced++;
  }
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
    if (n[1] < 0.6) continue;
    const shoreBoost = smoothstep(1.22, 1.02, s);
    const w = lerp(5.4, 9.6, shoreBoost) * (0.75 + rng() * 0.55);
    const h = lerp(2, 4.4, shoreBoost) * (0.75 + rng() * 0.55);
    const o = placed * 4;
    posData[o] = x;
    posData[o + 1] = y;
    posData[o + 2] = z;
    posData[o + 3] = rng();
    metaData[o] = n[0];
    metaData[o + 1] = n[2];
    metaData[o + 2] = w;
    metaData[o + 3] = h;
    kindData[placed] = 2;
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
function buildLakeMesh(gl) {
  const NX = 44, NZ = 44;
  const x0 = -500, x1 = 460, z0 = -860, z1 = -180;
  const pos = new Float32Array((NX + 1) * (NZ + 1) * 3);
  let p = 0;
  for (let iz = 0; iz <= NZ; iz++) {
    const z = lerp(z0, z1, iz / NZ);
    for (let ix = 0; ix <= NX; ix++) {
      pos[p++] = lerp(x0, x1, ix / NX);
      pos[p++] = 0;
      pos[p++] = z;
    }
  }
  const idx = new Uint16Array(NX * NZ * 6);
  let k = 0;
  const row = NX + 1;
  for (let iz = 0; iz < NZ; iz++) {
    for (let ix = 0; ix < NX; ix++) {
      const a = iz * row + ix, b = a + 1, c = a + row, d = c + 1;
      idx[k++] = a;
      idx[k++] = c;
      idx[k++] = b;
      idx[k++] = b;
      idx[k++] = c;
      idx[k++] = d;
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
    0,
    0,
    0.34,
    -0.52,
    0.04,
    0.06,
    0,
    0,
    -0.22,
    -0.52,
    0.04,
    0.06,
    -1,
    0,
    -0.18,
    -0.46,
    0,
    -0.14,
    0,
    0,
    0.34,
    0,
    0,
    -0.22,
    0.52,
    0.04,
    0.06,
    0.52,
    0.04,
    0.06,
    0.46,
    0,
    -0.14,
    1,
    0,
    -0.18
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

// agents-plugin-tool/frontend/src/scenery/ground-meadow-shaders.ts
var MEADOW_COMMON_GLSL = `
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
// Seasonal alpine meadow transform driven by sky-base uSeasonTint (0 spring, 1 summer, 2 autumn, 3 winter).
vec3 applySeasonMeadow(vec3 col, vec2 xz, float tipFactor) {
  float sid = uSeasonTint.w;
  vec3 c = col * uSeasonTint.rgb;
  if (sid < 0.5) {
    // Spring: fresh vibrant green + delicate wildflower flecks (buttercup yellow & alpine lavender-white).
    float wf = mVnoise(xz * 0.72 + vec2(5.1, -3.7));
    float wf2 = mVnoise(xz * 1.45 - vec2(9.2, 6.4));
    float bloom = smoothstep(0.76, 0.90, wf * 0.62 + wf2 * 0.38) * smoothstep(0.35, 0.90, tipFactor);
    vec3 flowerCol = mix(vec3(0.46, 0.39, 0.08), vec3(0.38, 0.34, 0.44), step(0.56, wf2));
    c = mix(c, flowerCol, bloom * 0.65);
  } else if (sid > 1.5 && sid < 2.5) {
    // Autumn: warm golden ochre, amber sedge & russet heather sweeps.
    float patchA = mFbm2Lo(xz * 0.022 + vec2(-6.3, 11.4));
    vec3 goldOchre = vec3(0.265, 0.162, 0.042);
    vec3 russet = vec3(0.205, 0.088, 0.032);
    vec3 autTarget = mix(russet, goldOchre, smoothstep(0.25, 0.78, patchA));
    c = mix(c, autTarget * (0.72 + 0.58 * tipFactor), 0.54 + 0.24 * tipFactor);
  } else if (sid > 2.5) {
    // Winter: dormant muted straw/sage under frost & snow cover.
    float l = dot(c, vec3(0.2126, 0.7152, 0.0722));
    c = mix(vec3(l) * vec3(0.95, 0.92, 0.84), c, 0.42);
  }
  return c;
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
// Procedural expanding concentric raindrop rings on water surfaces (zero extra draw calls).
vec2 rainRippleLayer(vec2 p, float scale, float t, float seedOff) {
  vec2 gp = p * scale;
  vec2 cell = floor(gp);
  vec2 f = fract(gp);
  vec2 acc = vec2(0.0);
  for (int dy = -1; dy <= 1; ++dy) {
    for (int dx = -1; dx <= 1; ++dx) {
      vec2 nb = cell + vec2(float(dx), float(dy));
      float h1 = mHash(nb + seedOff);
      float h2 = mHash(nb * 1.37 + seedOff + 19.3);
      float phase = fract(t * (1.25 + 0.75 * h1) + h2);
      vec2 center = vec2(dx, dy) + vec2(0.22 + 0.56 * h1, 0.22 + 0.56 * h2);
      vec2 dv = f - center;
      float d = length(dv);
      float rad = phase * 0.46;
      float ring = d - rad;
      float env = exp(-ring * ring * 140.0) * (1.0 - phase) * smoothstep(0.0, 0.10, phase);
      float wave = cos(ring * 36.0) * env;
      acc += (dv / max(d, 0.015)) * wave;
    }
  }
  return acc;
}
`;
var TERRAIN_VS = `#version 300 es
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
var TERRAIN_FS = `#version 300 es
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

  float wetness = uWeatherEnv.x;
  float snowCov = uWeatherEnv.y;
  float lightning = uWeatherEnv.w;

  // Alpine snowfields & glaciers: snowline drops smoothly in snow/winter while leaving steep craggy granite cliffs exposed!
  float snowLine = mix(395.0, 62.0, snowCov) + 195.0 * (nA - 0.5) + 75.0 * (nB - 0.5);
  float gullyCatch = (1.0 - vAO) * 0.58 + smoothstep(0.55, 0.82, nC) * 0.16;
  float snowHold = smoothstep(mix(0.56, 0.54, snowCov), mix(0.78, 0.74, snowCov), ng.y + gullyCatch);
  float snowStrata = smoothstep(0.32, 0.72, nB + strata * 0.22);
  float mtnSnow = smoothstep(snowLine - 60.0, snowLine + 110.0, y) * clamp(snowHold * (0.68 + 0.45 * snowStrata), 0.0, 1.0);
  // Organic snow-dusted plateau & valley slopes during snow/winter (preserves rolling terrain & windswept dark patches).
  float driftNoise = mFbm2Lo(p.xz * 0.016 + vec2(5.1, -3.4)) * 0.65 + nB * 0.35;
  float plateauSnow = snowCov * smoothstep(0.56, 0.84, ng.y) * smoothstep(0.18, 1.4, y)
                    * smoothstep(0.58 - snowCov * 0.48, 0.92 - snowCov * 0.34, driftNoise);
  float snow = clamp(max(mtnSnow, plateauSnow * 0.86), 0.0, 1.0);

  // Scree & talus aprons below cliffs and above open alpine pasture belt.
  float scree = smoothstep(0.48, 0.80, ng.y)
              * smoothstep(145.0, 265.0, y) * (1.0 - smoothstep(snowLine - 15.0, snowLine + 100.0, y));
  vec3 screeCol = vec3(0.24, 0.235, 0.225) * (0.82 + 0.28 * mVnoise(p.xz * 0.38) * detail);

  // Tier 3: Open sweeping highland + far-valley alpine meadow carpet calibrated to match instanced grass tufts & ribbons!
  // Reaches cleanly down to the shoreline (y ~ 0.1m) and across richly textured open far-shore alpine hills (y ~ 265m).
  float meadowMask = (1.0 - smoothstep(155.0, 275.0, y))
                   * smoothstep(0.56, 0.76, ng.y)
                   * smoothstep(0.04, 1.15, y);
  vec3 basePatch = meadowPatchColor(p.xz);
  // Match integrated shadowed-canopy luminance of near hero grass tufts so the 30\u201365m handoff never jumps brighter/flatter!
  float farHill = smoothstep(235.0, 540.0, dist);
  vec3 canopyTip = vec3(0.168, 0.192, 0.056);
  vec3 nearMeadowCol = mix(basePatch * 0.80, mix(basePatch * 0.96, canopyTip * 0.88, 0.16), smoothstep(10.0, 52.0, dist));

  // Rich 3-scale open alpine pasture, heather & bilberry mottling on far-shore hills (ZERO bare clay, ZERO conifer stamps!).
  float farBroad = mFbm2(p.xz * 0.0068 + vec2(-9.2, 4.7));
  float farMed = mFbm2(p.xz * 0.022 + vec2(15.4, -11.8));
  float farHeather = smoothstep(0.54, 0.82, mFbm2Lo(p.xz * 0.015 + vec2(-3.8, 19.2)));
  float farShrubCushion = smoothstep(0.52, 0.78, mFbm2Lo(p.xz * 0.048 + vec2(7.6, -13.1)));
  vec3 farEmerald = vec3(0.038, 0.084, 0.032);
  vec3 farOlive = vec3(0.096, 0.134, 0.042);
  vec3 farFescue = vec3(0.152, 0.140, 0.048);
  vec3 farHeath = vec3(0.058, 0.082, 0.038);
  vec3 farMeadowCol = mix(farEmerald, farOlive, smoothstep(0.24, 0.76, farBroad));
  farMeadowCol = mix(farMeadowCol, farFescue, farHeather * 0.50);
  farMeadowCol = mix(farMeadowCol, farHeath, farShrubCushion * 0.42);
  farMeadowCol *= mix(0.78, 1.22, farMed);
  vec3 meadowCol = mix(nearMeadowCol, farMeadowCol, farHill);
  meadowCol = applySeasonMeadow(meadowCol, p.xz, 0.35);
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
  float sheenZone = smoothstep(12.0, 38.0, dist) * meadowMask * (1.0 - snow * 0.75);
  meadowCol *= 1.0 + (blendedGust - 0.44) * 0.34 * windAmt * sheenZone;

  // Organic mossy-bank shoreline with broken wet-pebble patches strictly at water level (no continuous grey outline!).
  float pebblePatch = smoothstep(0.38, 0.76, mFbm2Lo(p.xz * 0.065 + vec2(2.3, -4.1)));
  float shore = (1.0 - smoothstep(0.02, 0.52, y + (nB - 0.5) * 0.32)) * mix(0.28, 0.82, pebblePatch);
  vec3 gravel = vec3(0.18, 0.19, 0.14) * (0.82 + 0.28 * mVnoise(p.xz * 1.8) * detail);
  gravel *= mix(0.62, 1.0, smoothstep(-0.2, 0.45, y));

  vec3 alb = rock;
  alb = mix(alb, screeCol, scree * 0.80);
  alb = mix(alb, meadowCol, meadowMask);
  alb = mix(alb, gravel, shore);
  alb = mix(alb, vec3(0.80, 0.85, 0.92), snow);
  alb = mix(alb, vec3(0.04, 0.20, 0.23), smoothstep(0.0, -3.5, y) * 0.75);
  // Rain wetness darkens porous rock, soil & turf smoothly (keeps snow bright).
  float dryWet = wetness * (1.0 - snow * 0.90);
  alb *= mix(1.0, 0.68, dryWet * 0.85);

  // Anisotropic grass-grain normal perturbation on near & far meadow slopes + carved relief on rocky cliffs.
  float grassBump = (grassGrainFine * 0.58 * fineFade + grassClumpMid * 0.82 * midFade + (farMed * 1.15 + grassTuftFar * 0.75) * farFade * farHill) * meadowMask * (1.0 - snow * 0.55);
  float totalBump = hb * (1.0 - snow * 0.65) * (1.0 - meadowMask * 0.88) + grassBump * 0.85;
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
  vec3 meadowSSS = (vec3(0.22, 0.27, 0.055) * uSeasonTint.rgb) * uSunColor * (0.32 + 0.68 * backView) * (0.55 + 0.45 * blendedGust) * meadowMask * (1.0 - snow) * cloudSh * mix(0.28, 0.16, farHill);
  col += meadowSSS * smoothstep(10.0, 34.0, dist);
  col += uSunColor * meadowCol * sheenZone * (0.18 * blendedGust * windAmt + 0.20 * fresnelRim * sunBack) * cloudSh;

  // Wet rain surface glossy Fresnel sky sheen on dark wet mid-to-far slopes & rocks (keeps underfoot soil dark).
  if (dryWet > 0.01) {
    float wetF = pow(1.0 - max(dot(n, V), 0.0), 3.4);
    float wetRange = smoothstep(6.0, 26.0, dist);
    col += uAmbientColor * (0.12 + 0.72 * wetF) * dryWet * wetRange * (0.35 + 0.65 * max(n.y, 0.0)) * 0.30;
  }

  // High-altitude & plateau snow bounce + subtle sheet-lightning flash illumination.
  col += uSunColor * vec3(0.11, 0.12, 0.14) * snow * ndl * cloudSh;
  if (lightning > 0.001) {
    col += alb * vec3(0.55, 0.68, 0.96) * (lightning * (0.30 + 0.45 * max(n.y, 0.0)));
  }

  col = applyAerialPerspective(col, p, uCamPos);
  oFrag = vec4(skyGrade(col), 1.0);
}`;
var GRASS_VS = `#version 300 es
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
var GRASS_FS = `#version 300 es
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
  } else {
    alb = applySeasonMeadow(alb, vWorld.xz, vH);
  }

  float wetness = uWeatherEnv.x;
  float snowCov = uWeatherEnv.y;
  float lightning = uWeatherEnv.w;

  // Frost & powdery snow dusting on upper grass blades in snow/winter.
  float frostMask = snowCov * smoothstep(0.22, 0.88, vH + (fract(vSeed * 19.3) - 0.5) * 0.35);
  alb = mix(alb, vec3(0.74, 0.80, 0.88), frostMask * 0.84);
  // Rain wetness deepens grass saturation & adds specular glossy sheen.
  float dryWet = wetness * (1.0 - frostMask);
  alb *= mix(1.0, 0.72, dryWet * 0.75);

  float cloudSh = sampleCloudShadow(vWorld.xz);
  float ndl = max(dot(n, uSunDir), 0.0);
  float wrapDiff = clamp((dot(n, uSunDir) + 0.34) / 1.34, 0.0, 1.0);

  // Warm backlit sun translucency (SSS) concentrated in upper blade & tips.
  float backView = pow(clamp(dot(-V, uSunDir), 0.0, 1.0), 3.0);
  float sssWeight = pow(clamp(vH, 0.0, 1.0), 1.45) * (0.38 + 0.62 * backView) * (1.0 - frostMask * 0.8);
  vec3 sssCol = (vKind > 0.5 ? vec3(0.58, 0.42, 0.14) : vec3(0.30, 0.36, 0.075) * uSeasonTint.rgb) * uSunColor * sssWeight * cloudSh * 0.46;

  float windSheen = (vGust - 0.45) * clamp(uWindVec.z / 14.0, 0.12, 1.0) * vH * 0.24;
  float tipSpec = pow(clamp(dot(reflect(-uSunDir, bN), V), 0.0, 1.0), 18.0) * vH * 0.09 * cloudSh;
  float wetSpec = pow(1.0 - max(dot(bN, V), 0.0), 2.8) * dryWet * vH * 0.48;

  vec3 skyAmb = mix(uAmbientColor * 0.46, uAmbientColor * 1.05, 0.5 + 0.5 * n.y);
  vec3 col = alb * (uSunColor * (mix(ndl, wrapDiff, 0.45) * cloudSh * 0.46) + skyAmb * 0.78) * ao;
  col += sssCol * ao;
  col += alb * uSunColor * max(windSheen, 0.0) * cloudSh * 0.32;
  col += uSunColor * tipSpec + uAmbientColor * wetSpec * ao;
  if (lightning > 0.001) {
    col += alb * vec3(0.52, 0.64, 0.92) * (lightning * 0.45 * ao);
  }

  col = applyAerialPerspective(col, vWorld, uCamPos);
  oFrag = vec4(skyGrade(col), 1.0);
}`;

// agents-plugin-tool/frontend/src/scenery/ground-meadow-shaders-extra.ts
var RIBBON_VS = `#version 300 es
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
var RIBBON_FS = `#version 300 es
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
  alb = applySeasonMeadow(alb, vWorld.xz, vH);

  float wetness = uWeatherEnv.x;
  float snowCov = uWeatherEnv.y;
  float lightning = uWeatherEnv.w;

  // Match terrain snowdrift + upper-tip frost dusting so mid-field ribbons melt seamlessly into snowy hillsides.
  float driftNoise = mFbm2Lo(vWorld.xz * 0.016 + vec2(5.1, -3.4));
  float frostMask = snowCov * clamp(smoothstep(0.24, 0.86, vH) * 0.65 + smoothstep(0.56 - snowCov * 0.48, 0.90 - snowCov * 0.35, driftNoise) * 0.55, 0.0, 1.0);
  alb = mix(alb, vec3(0.76, 0.82, 0.89), frostMask * 0.86);
  float dryWet = wetness * (1.0 - frostMask);
  alb *= mix(1.0, 0.70, dryWet * 0.80);

  float cloudSh = sampleCloudShadow(vWorld.xz);
  float ndl = max(dot(n, uSunDir), 0.0);
  float wrapDiff = clamp((dot(n, uSunDir) + 0.36) / 1.36, 0.0, 1.0);

  float backView = pow(clamp(dot(-V, uSunDir), 0.0, 1.0), 2.8);
  float sssWeight = pow(clamp(vH, 0.0, 1.0), 1.35) * (0.36 + 0.64 * backView) * (1.0 - frostMask * 0.85);
  vec3 sssTint = ((vKind > 0.5 && vKind < 1.5) ? vec3(0.42, 0.36, 0.11) : vec3(0.28, 0.34, 0.072)) * uSeasonTint.rgb;
  vec3 sssCol = sssTint * uSunColor * sssWeight * cloudSh * 0.42;

  float windSheen = (vGust - 0.44) * clamp(uWindVec.z / 14.0, 0.15, 1.0) * vH * 0.28 * (1.0 - frostMask * 0.7);
  float wetSheen = pow(1.0 - max(dot(n, V), 0.0), 3.0) * dryWet * 0.38;
  vec3 skyAmb = mix(uAmbientColor * 0.46, uAmbientColor * 1.05, 0.5 + 0.5 * n.y);
  vec3 col = alb * (uSunColor * (mix(ndl, wrapDiff, 0.48) * cloudSh * 0.46) + skyAmb * 0.78) * ao;
  col += sssCol * ao;
  col += alb * uSunColor * max(windSheen, 0.0) * cloudSh * 0.36;
  col += uAmbientColor * wetSheen * ao;
  if (lightning > 0.001) {
    col += alb * vec3(0.52, 0.65, 0.94) * (lightning * 0.42 * ao);
  }

  col = applyAerialPerspective(col, vWorld, uCamPos);
  oFrag = vec4(skyGrade(col), 1.0);
}`;
var LAKE_VS = `#version 300 es
precision highp float;
layout(location = 0) in vec3 aPos;
uniform mat4 uViewProj;
out vec3 vWorld;
void main() {
  vWorld = aPos;
  gl_Position = uViewProj * vec4(aPos, 1.0);
}`;
var LAKE_FS = `#version 300 es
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

// Lightweight analytic alpine silhouette reflection aligned with the open alpine meadows & peaks.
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

  float snowCov = uWeatherEnv.y;
  float hFrac = clamp(el / max(ridgeEl, 0.01), 0.0, 1.0);
  vec3 meadowBase = vec3(0.065, 0.105, 0.038) * uSeasonTint.rgb;
  meadowBase = mix(meadowBase, vec3(0.68, 0.74, 0.82), snowCov * 0.70);
  vec3 rockFace = vec3(0.11, 0.118, 0.132);
  vec3 snowCap = vec3(0.68, 0.74, 0.84);
  vec3 mAlb = mix(meadowBase, rockFace, smoothstep(0.28, 0.62, hFrac));
  mAlb = mix(mAlb, snowCap, smoothstep(mix(0.68, 0.34, snowCov), mix(0.92, 0.66, snowCov), hFrac));
  float lit = 0.35 + 0.65 * clamp(uSunDir.y * 1.4 + 0.25, 0.0, 1.0) * cloudSh;
  vec3 mCol = mAlb * (uSunColor * 0.28 * lit + uAmbientColor * 0.62);
  if (uWeatherEnv.w > 0.001) mCol += mAlb * vec3(0.45, 0.58, 0.88) * uWeatherEnv.w * 0.45;
  mCol = mix(mCol, uGroundFog.rgb * 0.88, clamp(0.26 + 0.24 * uHaze + 0.38 * uAtmosphereExt.x, 0.0, 0.86));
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

  float snowCov = uWeatherEnv.y;
  float rainInt = uWeatherEnv.z;
  float lightning = uWeatherEnv.w;

  // 2-octave wind micro-ripples driven by sky-base uWindVec (calmer icy surface in snow/winter).
  float spd = uWindVec.z;
  float t = uWindVec.w;
  vec2 wDir = spd > 0.05 ? uWindVec.xy / spd : vec2(0.85, -0.52);
  float windGain = (0.30 + clamp(spd / 16.0, 0.0, 1.15) * 0.82) * mix(1.0, 0.48, snowCov * 0.85);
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
  // Animated concentric raindrop ripple rings on the valley lake when raining!
  if (rainInt > 0.01) {
    float rippleAtten = 1.0 / (1.0 + fwm * 0.55);
    vec2 r1 = rainRippleLayer(p.xz, 0.14, t, 3.7);
    vec2 r2 = rainRippleLayer(p.xz, 0.29, t * 1.18, 27.1);
    grad += (r1 * 0.075 + r2 * 0.050) * rainInt * rippleAtten;
  }
  vec3 n = normalize(vec3(-grad.x, 1.0, -grad.y));

  float cloudSh = sampleCloudShadow(p.xz);
  float NdV = max(dot(n, V), 0.0);
  float F = 0.02 + 0.98 * pow(1.0 - NdV, 5.0);
  F = clamp(F * 1.12 + 0.035, 0.0, 1.0);

  vec3 R = reflect(-V, n);
  vec3 rUp = normalize(vec3(R.x, abs(R.y), R.z));
  vec3 skyRefl = sampleBakedSkyRGBA(rUp).rgb;
  vec3 refl = evalMountainReflection(rUp, skyRefl, cloudSh);

  // Glacial turquoise-to-deep-slate water body tint (shifts cool silver-slate in overcast/rain, icy slate in snow).
  vec3 lightBody = uSunColor * (max(uSunDir.y, 0.0) * cloudSh * 0.32) + uAmbientColor * 0.62;
  vec3 shallowCol = mix(vec3(0.042, 0.245, 0.255), vec3(0.11, 0.17, 0.21), clamp(uAtmosphereExt.y * 0.65 + snowCov * 0.45, 0.0, 0.85));
  vec3 deepCol = mix(vec3(0.012, 0.082, 0.122), vec3(0.032, 0.052, 0.078), clamp(uAtmosphereExt.y * 0.65 + snowCov * 0.45, 0.0, 0.85));
  vec3 body = mix(shallowCol, deepCol, smoothstep(1.2, 24.0, depth)) * lightBody;

  vec3 col = mix(body, refl, F);

  // Subtle bright silver ripple sparkle rings during rainfall.
  if (rainInt > 0.01) {
    float rAmp = clamp(length(grad - g1 - g2) * 14.0, 0.0, 1.0);
    col += (uAmbientColor * 0.48 + vec3(0.18, 0.24, 0.32) * lightning) * (rAmp * rainInt * 0.45);
  }

  float sunUp = smoothstep(-0.02, 0.08, uSunDir.y);
  float rs = max(dot(R, uSunDir), 0.0);
  float glintScale = mix(1.0, 0.22, uAtmosphereExt.y * 0.85);
  col += uSunColor * (pow(rs, 420.0) * 18.0 + pow(rs, 54.0) * 0.22 + pow(rs, 140.0) * 3.8 * uAtmosphereExt.z)
       * cloudSh * sunUp * (0.55 + 0.65 * gust) * glintScale;

  if (lightning > 0.001) {
    col += vec3(0.42, 0.56, 0.88) * (lightning * (0.20 + 0.55 * F));
  }

  vec3 shoreTint = vec3(0.065, 0.105, 0.075) * uSeasonTint.rgb * (uSunColor * max(uSunDir.y, 0.1) * cloudSh * 0.32 + uAmbientColor * 0.62);
  shoreTint = mix(shoreTint, vec3(0.60, 0.66, 0.74) * uAmbientColor * 0.8, snowCov * 0.65);
  col = mix(col, shoreTint, (1.0 - smoothstep(0.02, 0.45, depth)) * 0.55);

  col = applyAerialPerspective(col, p, uCamPos);
  oFrag = vec4(skyGrade(col), 1.0);
}`;
var BIRDS_VS = `#version 300 es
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
var BIRDS_FS = `#version 300 es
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

// agents-plugin-tool/frontend/src/scenery/ground-meadow.ts
function createMeadowGround(gl, options = {}) {
  return runInitSync(createMeadowGroundSteps(gl, options));
}
function createMeadowGroundAsync(gl, options = {}, tasks = {}) {
  return runInitAsync(createMeadowGroundSteps(gl, options, tasks), tasks);
}
function* createMeadowGroundSteps(gl, options, tasks = {}) {
  const resources = trackInitResources(gl), buildGL = resources.gl;
  let complete = false;
  try {
    let disposeFoliage2 = function() {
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
    }, setQuality2 = function(quality2) {
      const q = GRASS_COUNTS[quality2] ? quality2 : "balanced";
      if (q === currentQuality && grass && ribbons) return;
      disposeFoliage2();
      currentQuality = q;
      grass = buildGrassInstances(gl, hf, GRASS_COUNTS[q], mainTpl, accentTpl);
      ribbons = buildRibbonInstances(gl, hf, RIBBON_COUNTS[q], ribbonTpl);
    }, getCameraDefaults2 = function() {
      return {
        eye: [0, eyeGroundY + 1.72, 0],
        yaw: 0,
        pitch: 0.078,
        // generous open sky headroom for soaring clouds while lush meadow fills the lower third
        fovYDeg: 52
      };
    }, render2 = function(camera, skyBase, layers = {}) {
      if (disposed || gl.isContextLost()) return { drawCalls: 0, grassInstances: 0, heroInstances: 0, ribbonInstances: 0 };
      const env = skyBase.getEnvironmentState();
      let drawCalls = 0;
      let grassDrawn = 0;
      let ribbonDrawn = 0;
      gl.enable(gl.DEPTH_TEST);
      gl.depthMask(true);
      gl.depthFunc(gl.LESS);
      gl.disable(gl.BLEND);
      if (layers.terrain !== false) {
        gl.enable(gl.CULL_FACE);
        gl.cullFace(gl.BACK);
        gl.useProgram(terrainProg.program);
        skyBase.bindSamplers(gl, terrainProg.program, 0);
        gl.uniformMatrix4fv(terrainProg.u.uViewProj ?? null, false, camera.viewProj);
        gl.uniform3fv(terrainProg.u.uCamPos ?? null, camera.eye);
        gl.uniform3fv(terrainProg.u.uSunColor ?? null, env.sunColor);
        gl.uniform3fv(terrainProg.u.uAmbientColor ?? null, env.ambientColor);
        gl.bindVertexArray(terrain.vao);
        gl.drawElements(gl.TRIANGLES, terrain.count, gl.UNSIGNED_INT, 0);
        drawCalls++;
      }
      if (layers.grass !== false && grass) {
        gl.disable(gl.CULL_FACE);
        gl.useProgram(grassProg.program);
        skyBase.bindSamplers(gl, grassProg.program, 0);
        gl.uniformMatrix4fv(grassProg.u.uViewProj ?? null, false, camera.viewProj);
        gl.uniform3fv(grassProg.u.uCamPos ?? null, camera.eye);
        gl.uniform3fv(grassProg.u.uSunColor ?? null, env.sunColor);
        gl.uniform3fv(grassProg.u.uAmbientColor ?? null, env.ambientColor);
        gl.uniform1f(grassProg.u.uKind ?? null, 0);
        gl.bindVertexArray(grass.main.vao);
        gl.drawElementsInstanced(gl.TRIANGLES, grass.main.indexCount, gl.UNSIGNED_SHORT, 0, grass.main.count);
        drawCalls++;
        grassDrawn += grass.main.count;
        gl.uniform1f(grassProg.u.uKind ?? null, 1);
        gl.bindVertexArray(grass.accent.vao);
        gl.drawElementsInstanced(gl.TRIANGLES, grass.accent.indexCount, gl.UNSIGNED_SHORT, 0, grass.accent.count);
        drawCalls++;
        grassDrawn += grass.accent.count;
      }
      if (layers.ribbons !== false && ribbons) {
        gl.disable(gl.CULL_FACE);
        gl.useProgram(ribbonProg.program);
        skyBase.bindSamplers(gl, ribbonProg.program, 0);
        gl.uniformMatrix4fv(ribbonProg.u.uViewProj ?? null, false, camera.viewProj);
        gl.uniform3fv(ribbonProg.u.uCamPos ?? null, camera.eye);
        gl.uniform3fv(ribbonProg.u.uSunColor ?? null, env.sunColor);
        gl.uniform3fv(ribbonProg.u.uAmbientColor ?? null, env.ambientColor);
        gl.bindVertexArray(ribbons.vao);
        gl.drawElementsInstanced(gl.TRIANGLES, ribbons.indexCount, gl.UNSIGNED_SHORT, 0, ribbons.count);
        drawCalls++;
        ribbonDrawn = ribbons.count;
      }
      if (layers.lake !== false) {
        gl.disable(gl.CULL_FACE);
        gl.useProgram(lakeProg.program);
        skyBase.bindSamplers(gl, lakeProg.program, 0);
        gl.uniformMatrix4fv(lakeProg.u.uViewProj ?? null, false, camera.viewProj);
        gl.uniform3fv(lakeProg.u.uCamPos ?? null, camera.eye);
        gl.uniform3fv(lakeProg.u.uSunColor ?? null, env.sunColor);
        gl.uniform3fv(lakeProg.u.uAmbientColor ?? null, env.ambientColor);
        gl.bindVertexArray(lake.vao);
        gl.drawElements(gl.TRIANGLES, lake.count, gl.UNSIGNED_SHORT, 0);
        drawCalls++;
      }
      if (layers.birds !== false) {
        gl.disable(gl.CULL_FACE);
        gl.useProgram(birdProg.program);
        skyBase.bindSamplers(gl, birdProg.program, 0);
        gl.uniformMatrix4fv(birdProg.u.uViewProj ?? null, false, camera.viewProj);
        gl.uniform3fv(birdProg.u.uCamPos ?? null, camera.eye);
        gl.uniform3fv(birdProg.u.uSunColor ?? null, env.sunColor);
        gl.uniform3fv(birdProg.u.uAmbientColor ?? null, env.ambientColor);
        gl.bindVertexArray(birds.vao);
        gl.drawArraysInstanced(gl.TRIANGLES, 0, birds.vertCount, birds.instanceCount);
        drawCalls++;
      }
      gl.bindVertexArray(null);
      return {
        drawCalls,
        grassInstances: grassDrawn + ribbonDrawn,
        heroInstances: grassDrawn,
        ribbonInstances: ribbonDrawn
      };
    }, dispose2 = function() {
      if (disposed) return;
      disposed = true;
      if (!gl.isContextLost()) {
        disposeFoliage2();
        for (const b of [
          mainTpl.vboVert,
          mainTpl.vboSub,
          mainTpl.ibo,
          accentTpl.vboVert,
          accentTpl.vboSub,
          accentTpl.ibo,
          ribbonTpl.vboVert,
          ribbonTpl.ibo
        ]) {
          gl.deleteBuffer(b);
        }
        gl.deleteVertexArray(terrain.vao);
        for (const b of terrain.buffers) gl.deleteBuffer(b);
        gl.deleteVertexArray(lake.vao);
        for (const b of lake.buffers) gl.deleteBuffer(b);
        gl.deleteVertexArray(birds.vao);
        for (const b of birds.buffers) gl.deleteBuffer(b);
        for (const p of [terrainProg, grassProg, ribbonProg, lakeProg, birdProg]) gl.deleteProgram(p.program);
      }
    };
    var disposeFoliage = disposeFoliage2, setQuality = setQuality2, getCameraDefaults = getCameraDefaults2, render = render2, dispose = dispose2;
    const hf = createAlpineHeightfield();
    const eyeGroundY = hf.H(0, 0);
    yield "meadow heightfield";
    const terrainProg = yield* compileProgramSteps(buildGL, TERRAIN_VS, TERRAIN_FS, "meadow-terrain", tasks.parallelCompile);
    const grassProg = yield* compileProgramSteps(buildGL, GRASS_VS, GRASS_FS, "meadow-grass", tasks.parallelCompile);
    const ribbonProg = yield* compileProgramSteps(buildGL, RIBBON_VS, RIBBON_FS, "meadow-ribbons", tasks.parallelCompile);
    const lakeProg = yield* compileProgramSteps(buildGL, LAKE_VS, LAKE_FS, "meadow-lake", tasks.parallelCompile);
    const birdProg = yield* compileProgramSteps(buildGL, BIRDS_VS, BIRDS_FS, "meadow-birds", tasks.parallelCompile);
    const terrain = yield* buildTerrainMeshSteps(buildGL, hf);
    yield "meadow terrain mesh";
    const lake = buildLakeMesh(buildGL);
    const birds = buildBirdFlock(buildGL, 28);
    const mainTpl = buildBladeTemplate(buildGL, 3);
    const accentTpl = buildBladeTemplate(buildGL, 1);
    const ribbonTpl = buildMeadowRibbonTemplate(buildGL);
    yield "meadow lake birds templates";
    let currentQuality = null;
    let grass = null;
    let ribbons = null;
    let disposed = false;
    const quality = options.quality || "balanced";
    currentQuality = GRASS_COUNTS[quality] ? quality : "balanced";
    grass = buildGrassInstances(buildGL, hf, GRASS_COUNTS[currentQuality], mainTpl, accentTpl);
    yield "meadow grass instances";
    ribbons = buildRibbonInstances(buildGL, hf, RIBBON_COUNTS[currentQuality], ribbonTpl);
    yield "meadow ribbon instances";
    complete = true;
    return {
      id: "meadow",
      label: "\uACE0\uC0B0 \uCD08\uC6D0",
      setQuality: setQuality2,
      getCameraDefaults: getCameraDefaults2,
      getGrassCount: () => (grass ? grass.totalInstances : 0) + (ribbons ? ribbons.count : 0),
      render: render2,
      dispose: dispose2
    };
  } finally {
    if (complete) resources.release();
    else resources.dispose();
  }
}

// agents-plugin-tool/frontend/src/scenery/ground-neutral.ts
var NEUTRAL_VS = `#version 300 es
precision highp float;
layout(location = 0) in vec3 aPos;
uniform mat4 uViewProj;
out vec3 vWorld;
void main() {
  vWorld = aPos;
  gl_Position = uViewProj * vec4(aPos, 1.0);
}`;
var NEUTRAL_FS = `#version 300 es
precision highp float;
precision highp int;
precision highp sampler2D;
${SKY_BASE_GLSL}

uniform vec3 uCamPos;
uniform vec3 uSunColor;
uniform vec3 uAmbientColor;

in vec3 vWorld;
out vec4 oFrag;

float nHash(vec2 p) {
  uvec2 q = uvec2(ivec2(floor(p)) + ivec2(16777216)) * uvec2(1597334673u, 3812015801u);
  uint n = (q.x ^ q.y) * 1597334673u;
  return float(n >> 8u) * (1.0 / 16777216.0);
}

float nNoise(vec2 p) {
  vec2 i = floor(p);
  vec2 f = p - i;
  vec2 u = f * f * (3.0 - 2.0 * f);
  return mix(mix(nHash(i), nHash(i + vec2(1.0, 0.0)), u.x),
             mix(nHash(i + vec2(0.0, 1.0)), nHash(i + vec2(1.0, 1.0)), u.x), u.y);
}

vec2 neutralRainRipples(vec2 p, float scale, float t, float seedOff) {
  vec2 gp = p * scale;
  vec2 cell = floor(gp);
  vec2 f = fract(gp);
  vec2 acc = vec2(0.0);
  for (int dy = -1; dy <= 1; ++dy) {
    for (int dx = -1; dx <= 1; ++dx) {
      vec2 nb = cell + vec2(float(dx), float(dy));
      float h1 = nHash(nb + seedOff);
      float h2 = nHash(nb * 1.41 + seedOff + 13.7);
      float phase = fract(t * (1.35 + 0.7 * h1) + h2);
      vec2 center = vec2(dx, dy) + vec2(0.22 + 0.56 * h1, 0.22 + 0.56 * h2);
      vec2 dv = f - center;
      float d = length(dv);
      float ring = d - phase * 0.45;
      float env = exp(-ring * ring * 135.0) * (1.0 - phase) * smoothstep(0.0, 0.10, phase);
      acc += (dv / max(d, 0.015)) * (cos(ring * 36.0) * env);
    }
  }
  return acc;
}

float ringLine(float r, float radius, float width) {
  float d = abs(r - radius);
  float fw = max(fwidth(r), 0.05);
  return 1.0 - smoothstep(width, width + fw * 1.6, d);
}

void main() {
  vec3 p = vWorld;
  vec3 toC = uCamPos - p;
  float dist = length(toC);
  vec3 V = toC / max(dist, 1e-4);

  float wetness = uWeatherEnv.x;
  float snowCov = uWeatherEnv.y;
  float rainInt = uWeatherEnv.z;
  float lightning = uWeatherEnv.w;

  // Center calibration pad sits directly ahead at (0, 0, -55) so distance rings & mirror disc read cleanly.
  vec2 rel = p.xz - vec2(0.0, -55.0);
  float r = length(rel);
  float cloudSh = sampleCloudShadow(p.xz);

  // Clean neutral matte slate-stone calibration surface.
  float gridFade = 1.0 - smoothstep(600.0, 4800.0, dist);
  vec2 g250 = abs(fract(rel / 250.0 - 0.5) - 0.5) / max(fwidth(rel / 250.0), vec2(1e-4));
  float gridLine = (1.0 - smoothstep(0.6, 1.8, min(g250.x, g250.y))) * 0.16 * gridFade;

  float rings = 0.0;
  rings = max(rings, ringLine(r, 34.0, 0.25));
  rings = max(rings, ringLine(r, 100.0, 0.45) * 0.85);
  rings = max(rings, ringLine(r, 250.0, 0.85) * 0.72);
  rings = max(rings, ringLine(r, 500.0, 1.5) * 0.62);
  rings = max(rings, ringLine(r, 1000.0, 2.8) * 0.50);
  rings = max(rings, ringLine(r, 2500.0, 6.0) * 0.36);

  // Subtle cross-axis markers (N/S/E/W) outside the mirror disc.
  float axisMask = smoothstep(34.0, 38.0, r) * (1.0 - smoothstep(900.0, 2600.0, r));
  float axX = (1.0 - smoothstep(0.3, 0.3 + max(fwidth(rel.x), 0.05) * 1.5, abs(rel.x))) * 0.28 * axisMask;
  float axZ = (1.0 - smoothstep(0.3, 0.3 + max(fwidth(rel.y), 0.05) * 1.5, abs(rel.y))) * 0.28 * axisMask;

  // Neutral matte albedo that reveals live cloud shadows cleanly without color bias.
  vec3 matteAlb = vec3(0.26, 0.27, 0.285);
  vec3 markCol = vec3(0.56, 0.60, 0.68);
  matteAlb = mix(matteAlb, markCol, clamp(rings * 0.65 + gridLine + max(axX, axZ), 0.0, 0.85));

  // Soft powdery snow dusting on calibration floor in snow/winter (preserves distance markings).
  float snowPatch = snowCov * smoothstep(0.35 - snowCov * 0.32, 0.86 - snowCov * 0.25, nNoise(p.xz * 0.025) * 0.6 + nNoise(p.xz * 0.09) * 0.4);
  matteAlb = mix(matteAlb, vec3(0.76, 0.81, 0.88), snowPatch * 0.82);

  // Rain wetness darkens porous slate and adds subtle reflective wet sheen.
  float dryWet = wetness * (1.0 - snowPatch);
  matteAlb *= mix(1.0, 0.62, dryWet * 0.85);

  float ndl = max(uSunDir.y, 0.0);
  vec3 matteLit = matteAlb * (uSunColor * (ndl * cloudSh * 0.42) + uAmbientColor * 0.74);

  vec2 fw = fwidth(p.xz);
  float fwm = max(fw.x, fw.y);
  vec2 rippleG = vec2(0.0);
  if (rainInt > 0.01) {
    float rAtten = 1.0 / (1.0 + fwm * 0.45);
    rippleG = (neutralRainRipples(p.xz, 0.28, uWindVec.w, 5.1) * 0.08
             + neutralRainRipples(p.xz, 0.54, uWindVec.w * 1.22, 23.4) * 0.05) * rainInt * rAtten;
  }
  vec3 n = normalize(vec3(-rippleG.x, 1.0, -rippleG.y));
  vec3 R = reflect(-V, n);
  vec3 skyRefl = sampleBakedSkyRGBA(normalize(vec3(R.x, abs(R.y), R.z))).rgb;
  float NdV = max(dot(n, V), 0.0);

  if (dryWet > 0.01) {
    float wetF = clamp(0.06 + 0.52 * pow(1.0 - NdV, 4.0), 0.0, 0.68) * dryWet;
    matteLit = mix(matteLit, skyRefl * 0.72, wetF);
  }
  if (lightning > 0.001) {
    matteLit += matteAlb * vec3(0.50, 0.62, 0.92) * (lightning * 0.48);
  }

  // Calm reflective center disc (radius 34m) reflecting sampleBakedSkyRGBA directly for sky/cloud tuning.
  float discMask = 1.0 - smoothstep(33.2, 34.0, r);
  vec3 col = matteLit;
  if (discMask > 0.001) {
    float F = clamp(0.18 + 0.82 * pow(1.0 - NdV, 4.0), 0.0, 1.0);
    vec3 darkMirror = vec3(0.032, 0.036, 0.044) * (uSunColor * ndl * cloudSh * 0.3 + uAmbientColor * 0.6);
    vec3 discCol = mix(darkMirror, skyRefl, F);
    if (rainInt > 0.01) {
      discCol += uAmbientColor * clamp(length(rippleG) * 14.0, 0.0, 1.0) * rainInt * 0.35;
    }
    if (snowCov > 0.25) {
      float rimFrost = smoothstep(26.0, 33.8, r) * snowCov * 0.45;
      discCol = mix(discCol, vec3(0.74, 0.80, 0.88) * uAmbientColor * 0.85, rimFrost);
    }
    // Crisp specular solar/moon glint on mirror disc.
    float rs = max(dot(R, uSunDir), 0.0);
    float glintScale = mix(1.0, 0.22, uAtmosphereExt.y * 0.85);
    discCol += uSunColor * (pow(rs, 600.0) * 16.0 + pow(rs, 160.0) * 3.5 * uAtmosphereExt.z)
             * cloudSh * smoothstep(0.0, 0.08, uSunDir.y) * glintScale;
    if (lightning > 0.001) discCol += vec3(0.45, 0.58, 0.88) * (lightning * (0.22 + 0.48 * F));
    col = mix(matteLit, discCol, discMask);
  }

  col = applyAerialPerspective(col, p, uCamPos);
  oFrag = vec4(skyGrade(col), 1.0);
}`;
function createNeutralGround(gl) {
  const prog = compileProgram(gl, NEUTRAL_VS, NEUTRAL_FS, "neutral-ground");
  const S = 14e3;
  const verts = new Float32Array([
    -S,
    0,
    -S,
    S,
    0,
    -S,
    S,
    0,
    S,
    -S,
    0,
    -S,
    S,
    0,
    S,
    -S,
    0,
    S
  ]);
  const vao = gl.createVertexArray();
  gl.bindVertexArray(vao);
  const vbo = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vbo);
  gl.bufferData(gl.ARRAY_BUFFER, verts, gl.STATIC_DRAW);
  gl.enableVertexAttribArray(0);
  gl.vertexAttribPointer(0, 3, gl.FLOAT, false, 0, 0);
  gl.bindVertexArray(null);
  let disposed = false;
  function getCameraDefaults() {
    return {
      eye: [0, 14, 0],
      yaw: 0,
      pitch: -0.08,
      // elevated gentle view showing calibration rings, mirror disc, and vast sky
      fovYDeg: 50
    };
  }
  function render(camera, skyBase) {
    if (disposed || gl.isContextLost()) return { drawCalls: 0, grassInstances: 0 };
    const env = skyBase.getEnvironmentState();
    gl.enable(gl.DEPTH_TEST);
    gl.depthMask(true);
    gl.depthFunc(gl.LESS);
    gl.disable(gl.CULL_FACE);
    gl.disable(gl.BLEND);
    gl.useProgram(prog.program);
    skyBase.bindSamplers(gl, prog.program, 0);
    gl.uniformMatrix4fv(prog.u.uViewProj ?? null, false, camera.viewProj);
    gl.uniform3fv(prog.u.uCamPos ?? null, camera.eye);
    gl.uniform3fv(prog.u.uSunColor ?? null, env.sunColor);
    gl.uniform3fv(prog.u.uAmbientColor ?? null, env.ambientColor);
    gl.bindVertexArray(vao);
    gl.drawArrays(gl.TRIANGLES, 0, 6);
    gl.bindVertexArray(null);
    return { drawCalls: 1, grassInstances: 0 };
  }
  function dispose() {
    if (disposed) return;
    disposed = true;
    if (!gl.isContextLost()) {
      gl.deleteVertexArray(vao);
      gl.deleteBuffer(vbo);
      gl.deleteProgram(prog.program);
    }
  }
  return {
    id: "neutral",
    label: "\uAD6C\uB984 \uCE98\uB9AC\uBE0C\uB808\uC774\uC158",
    setQuality() {
    },
    getCameraDefaults,
    getGrassCount: () => 0,
    render,
    dispose
  };
}

// agents-plugin-tool/frontend/src/scenery/ground-registry.ts
function createGroundRegistry(initial = {}) {
  const asyncFactories = /* @__PURE__ */ new Map();
  const factories = /* @__PURE__ */ new Map();
  const registry = {
    register(id, factory, createAsync) {
      if (typeof id !== "string" || !/^[a-z][a-z0-9-]*$/.test(id)) {
        throw new Error("Invalid ground id: expected a lowercase letter followed by lowercase letters, digits or hyphens");
      }
      if (factories.has(id)) throw new Error(`Ground id already registered: ${id}`);
      factories.set(id, factory);
      if (createAsync) asyncFactories.set(id, createAsync);
    },
    createAsync(id, gl, tasks) {
      const asyncFactory = asyncFactories.get(id);
      if (asyncFactory) return asyncFactory(gl, tasks);
      return runInitAsync((function* () {
        return registry.create(id, gl);
      })(), tasks);
    },
    has: (id) => factories.has(id),
    list: () => Object.freeze([...factories.keys()]),
    create(id, gl) {
      const factory = factories.get(id);
      if (!factory) throw new Error(`Unknown ground id: ${id}`);
      return factory(gl);
    }
  };
  for (const [id, factory] of Object.entries(initial)) registry.register(id, factory);
  return registry;
}
var DEFAULT_GROUND_ID = "meadow";
function createDefaultGroundRegistry() {
  const registry = createGroundRegistry();
  registry.register("meadow", createMeadowGround, (gl, tasks) => createMeadowGroundAsync(gl, {}, tasks));
  registry.register("neutral", createNeutralGround);
  return registry;
}
var defaultGroundRegistry = createDefaultGroundRegistry();

// agents-plugin-tool/frontend/src/scenery/runtime-blend.ts
var TOD_ANCHORS = [
  [0, "blue"],
  [5, "blue"],
  [6.5, "dawn"],
  [8.5, "day"],
  [17.5, "day"],
  [19, "golden"],
  [20.5, "blue"],
  [24, "blue"]
];
function buildTodAnchors(sunriseHour, sunsetHour) {
  if (sunriseHour === void 0 || sunsetHour === void 0 || !Number.isFinite(sunriseHour) || !Number.isFinite(sunsetHour) || !(0 < sunriseHour && sunriseHour < sunsetHour && sunsetHour < 24)) return TOD_ANCHORS;
  const midday = (sunriseHour + sunsetHour) / 2;
  const anchors = [
    [0, "blue"],
    [Math.max(0, sunriseHour - 1.5), "blue"],
    [sunriseHour, "dawn"],
    [Math.min(midday, sunriseHour + 1.5), "day"],
    [Math.max(midday, sunsetHour - 1.5), "day"],
    [sunsetHour, "golden"],
    [Math.min(24, sunsetHour + 1.5), "blue"],
    [24, "blue"]
  ];
  return anchors.filter(([hour], i) => i === 0 || hour > anchors[i - 1][0]);
}
function evaluateTodBlend(dateOrHour, sunWindow) {
  const anchors = buildTodAnchors(sunWindow?.sunriseHour, sunWindow?.sunsetHour);
  const offsetMin = anchors !== TOD_ANCHORS && typeof sunWindow?.utcOffsetMin === "number" && Number.isFinite(sunWindow.utcOffsetMin) && Math.abs(sunWindow.utcOffsetMin) <= 840 ? sunWindow.utcOffsetMin : void 0;
  const hour = mod(typeof dateOrHour === "number" ? dateOrHour : offsetMin !== void 0 ? dateOrHour.getUTCHours() + dateOrHour.getUTCMinutes() / 60 + dateOrHour.getUTCSeconds() / 3600 + dateOrHour.getUTCMilliseconds() / 36e5 + offsetMin / 60 : dateOrHour.getHours() + dateOrHour.getMinutes() / 60 + dateOrHour.getSeconds() / 3600 + dateOrHour.getMilliseconds() / 36e5, 24);
  let i = 0;
  while (i < anchors.length - 2 && hour >= anchors[i + 1][0]) i++;
  const [start, from] = anchors[i], [end, to] = anchors[i + 1];
  const t = smoothstep(start, end, hour);
  return { ...blendTodState(from, to, t), from, to, t, todLabel: t < 0.5 ? from : to };
}
function evaluateSeasonBlend(date) {
  const year = date.getFullYear();
  const origin = Date.UTC(year, 0, 1);
  const daysInYear = (Date.UTC(year + 1, 0, 1) - origin) / 864e5;
  const dayOfYear = (Date.UTC(year, date.getMonth(), date.getDate()) - origin) / 864e5 + (date.getHours() + date.getMinutes() / 60 + date.getSeconds() / 3600 + date.getMilliseconds() / 36e5) / 24;
  const center = (month) => (Date.UTC(year, month, 15) - origin) / 864e5;
  const anchors = [
    [center(0), "winter"],
    [center(3), "spring"],
    [center(6), "summer"],
    [center(9), "autumn"]
  ];
  anchors.unshift([(Date.UTC(year - 1, 9, 15) - origin) / 864e5, "autumn"]);
  anchors.push([(Date.UTC(year + 1, 0, 15) - origin) / 864e5, "winter"]);
  let i = 0;
  while (i < anchors.length - 2 && dayOfYear >= anchors[i + 1][0]) i++;
  const [start, from] = anchors[i], [end, to] = anchors[i + 1];
  const t = smoothstep(start, end, dayOfYear);
  const a = SEASONS[from], b = SEASONS[to];
  const seasonLabel = t < 0.5 ? from : to;
  const seasonTintRgb = a.tint.map((c, j) => lerp(c, b.tint[j], t));
  return {
    dayOfYear: dayOfYear + 1,
    daysInYear,
    seasonTintRgb,
    seasonTint: seasonTintRgb,
    baseSnow: lerp(a.baseSnow, b.baseSnow, t),
    seasonNumId: SEASONS[seasonLabel].numId,
    seasonLabel
  };
}
function evaluateRuntimeBlend(date, elapsedSec, override = null, userSeed) {
  const src = override?.wmoCode != null ? wmoToWeatherState(override.wmoCode, override) : override;
  const weather = src?.weather ?? "partly_cloudy";
  const baseline = WEATHER_MODES[weather] ?? WEATHER_MODES.partly_cloudy;
  const weatherState = { ...baseline, weather, ...src };
  if (src?.visibilityKm !== void 0) {
    weatherState.visibilityKm = clamp(src.visibilityKm, 0.2, 50);
    weatherState.fogBoost = src.fogBoost ?? clamp(smoothstep(10, 0.6, weatherState.visibilityKm), 0, 1);
    if (src.haze === void 0) weatherState.haze = clamp(lerp(0.85, 2.2, weatherState.fogBoost), 0.2, 2.5);
  }
  if (src?.precipitationIntensity !== void 0)
    weatherState.precipIntensity = clamp(src.precipitationIntensity, 0, 1);
  let tod = evaluateTodBlend(date, { sunriseHour: src?.sunriseHour, sunsetHour: src?.sunsetHour, utcOffsetMin: src?.utcOffsetMin });
  const env = { weather, overcast: weatherState.overcast, fogBoost: weatherState.fogBoost };
  const paletteState = src?.tod !== void 0 ? blendTodState(src.tod, src.tod, 0, env) : blendTodState(tod.from, tod.to, tod.t, env);
  if (src?.tod !== void 0) tod = { ...tod, todLabel: src.tod };
  const season = evaluateSeasonBlend(date);
  const fixedSeason = src?.season !== void 0 ? SEASONS[src.season] : void 0;
  const seed = src?.seed !== void 0 ? normalizeSeed(src.seed) : userSeed ?? defaultDailySeed(date);
  return {
    ...paletteState,
    seasonTintRgb: fixedSeason ? [...fixedSeason.tint] : season.seasonTintRgb,
    seasonNumId: fixedSeason?.numId ?? season.seasonNumId,
    baseSnow: fixedSeason?.baseSnow ?? season.baseSnow,
    seasonLabel: src?.season ?? season.seasonLabel,
    todLabel: tod.todLabel,
    cloudBaseDeltaM: 18 * Math.sin(TAU * elapsedSec / 241),
    windSpeedDelta: 0.28 * Math.sin(TAU * elapsedSec / 173),
    evolutionRateScale: 1 + 0.035 * Math.sin(TAU * elapsedSec / 307),
    weatherState,
    seed,
    archetype: src?.archetype ?? "auto"
  };
}

// agents-plugin-tool/frontend/src/scenery/scenery-host.ts
var mounts = /* @__PURE__ */ new Set();
var retained = null;
function mount(options) {
  const host = options.host, doc = host.ownerDocument, win = doc.defaultView;
  const created = host.tagName !== "CANVAS" && !host.querySelector("canvas");
  const canvas = host.tagName === "CANVAS" ? host : host.querySelector("canvas") ?? doc.createElement("canvas");
  if (created) {
    canvas.className = "gl-scenery-canvas";
    canvas.setAttribute("aria-hidden", "true");
    host.appendChild(canvas);
  }
  const external = !!options.externalPresentation;
  let presentationSet = false, restorePending = false;
  let presentation = { visible: false, width: 0, height: 0 };
  const page = external ? host : host.closest?.(".gal-plus") ?? host;
  const gallery = external ? null : page.closest?.("#bgal");
  const now = options.now ?? (() => /* @__PURE__ */ new Date());
  const raf = options.raf ?? win?.requestAnimationFrame?.bind(win);
  const cancel = options.cancelRaf ?? win?.cancelAnimationFrame?.bind(win);
  const mql = win?.matchMedia?.("(prefers-reduced-motion: reduce)") ?? null;
  let reduced = options.reduced ?? mql?.matches ?? false;
  let yaw = 0, pitch = 0, targetYaw = 0, targetPitch = 0;
  let pointerAttached = false;
  const center = () => {
    targetYaw = 0;
    targetPitch = 0;
  };
  const dragging = () => external ? !!presentation.dragging : doc.documentElement.hasAttribute("data-bdrag");
  const pointerMove = (event) => {
    if (reduced || !visible() || dragging()) {
      center();
      return;
    }
    const r = page.getBoundingClientRect(), e = event;
    if (r.width <= 0 || r.height <= 0) return;
    setPointer((e.clientX - r.left) / r.width * 2 - 1, 1 - (e.clientY - r.top) / r.height * 2);
  };
  function setPointer(nx, ny) {
    if (reduced || dragging() || nx === null || ny === null) {
      center();
      return;
    }
    targetYaw = clamp(Number.isNaN(nx) ? 0 : nx, -1, 1) * 3 * DEG2;
    targetPitch = clamp(Number.isNaN(ny) ? 0 : ny, -1, 1) * 1.8 * DEG2;
    lastActivityMs = clock;
    idle = false;
    lastSlot = -1;
  }
  function detachPointer() {
    if (!pointerAttached) return;
    page.removeEventListener("pointermove", pointerMove);
    page.removeEventListener("pointerleave", center);
    win?.removeEventListener?.("blur", center);
    pointerAttached = false;
  }
  function syncPointer() {
    if (external || reduced) {
      detachPointer();
      center();
      yaw = 0;
      pitch = 0;
    } else if (!pointerAttached) {
      page.addEventListener("pointermove", pointerMove);
      page.addEventListener("pointerleave", center);
      win?.addEventListener?.("blur", center);
      pointerAttached = true;
    }
  }
  let started = false;
  let clock = 0, lastActivityMs = 0, idle = false, lastSlot = -1, lastMode = 0;
  let drewLastTick = false, lastDrawWallMs = 0;
  const activity = () => {
    lastActivityMs = clock;
    idle = false;
    lastSlot = -1;
    drewLastTick = false;
    wake();
  };
  let active = true, disposed = false, lost = false, ready = false, initEpoch = 0, pending = null;
  let override = retained === null ? null : { ...retained }, userSeed;
  let weatherDirty = true, appliedSeed;
  let frames = 0, elapsed = 0, previous = null, visibleBefore = false;
  const rect = external ? null : host.getBoundingClientRect?.();
  let width = Math.max(1, rect?.width ?? 1), height = Math.max(1, rect?.height ?? 1);
  let intersecting = !rect || rect.width > 0 && rect.height > 0;
  let gl = null;
  try {
    const flags = { alpha: false, antialias: true, depth: true, stencil: false, powerPreference: "low-power", preserveDrawingBuffer: false };
    gl = options.glFactory ? options.glFactory(canvas, flags) : canvas.getContext("webgl2", flags);
  } catch {
  }
  let sky;
  let ground;
  const cleanup = [];
  function stop() {
    if (pending !== null) cancel?.(pending);
    pending = null;
    previous = null;
    lastSlot = -1;
    drewLastTick = false;
  }
  function schedule() {
    if (pending !== null) return;
    pending = raf?.(tick) ?? null;
  }
  function initAllowed() {
    if (!active || disposed || lost || !gl || doc.hidden) return false;
    if (external) return !presentationSet || presentation.visible && !presentation.paused && (presentation.width ?? 0) > 0 && (presentation.height ?? 0) > 0;
    const off = page.style?.getPropertyValue("--gal-off").trim();
    const inert = (el) => el.hasAttribute("inert") || el.inert;
    return !doc.documentElement?.hasAttribute("data-animation-paused") && intersecting && (!page.classList.contains("gal-plus") || page.hasAttribute("data-active") && !inert(page) && (!off || /^(0|0px|0%)$/.test(off))) && (!gallery || !inert(gallery) && !["hidden", "data-away", "data-session-hold"].some((a) => gallery.hasAttribute(a)));
  }
  function visible() {
    return ready && initAllowed() && (!external || presentationSet);
  }
  const initWaiters = [];
  function flushInitWaiters() {
    const allowed = initAllowed();
    for (let i = initWaiters.length - 1; i >= 0; i--) {
      const waiter = initWaiters[i];
      if (allowed || waiter.cancelled()) {
        initWaiters.splice(i, 1);
        waiter.resolve();
      }
    }
  }
  function state() {
    return evaluateRuntimeBlend(now(), elapsed, override, userSeed);
  }
  function attributes() {
    const s = state();
    const values = {
      "data-scenery-seed": String(s.seed),
      "data-scenery-archetype": resolveArchetype(s.seed, s.archetype, s.weatherState.weather ?? "partly_cloudy")
    };
    for (const target of host === canvas ? [canvas] : [host, canvas]) {
      for (const [key, value] of Object.entries(values)) {
        if (target.getAttribute?.(key) !== value) target.setAttribute?.(key, value);
      }
    }
  }
  function getStats() {
    const s = state();
    return {
      frames,
      fpsMode: visible() && !reduced ? idle ? 6 : 30 : 0,
      idle,
      seed: s.seed,
      archetype: resolveArchetype(s.seed, s.archetype, s.weatherState.weather ?? "partly_cloudy"),
      width,
      height
    };
  }
  Object.defineProperty(canvas, "__wsSceneryStats", { configurable: true, get: getStats });
  let stats = emptyStats();
  function emptyStats() {
    return { ready: false, failed: false, contextLost: lost, parallelCompile: false, taskCount: 0, maxTaskMs: 0, totalInitMs: 0, stages: [] };
  }
  function getInitStats() {
    return { ...stats, ready, contextLost: lost, stages: stats.stages.map((stage) => ({ ...stage })) };
  }
  function clearResources() {
    ground?.dispose();
    ground = void 0;
    sky?.dispose();
    sky = void 0;
  }
  function fail(reason) {
    ready = false;
    stats.failed = true;
    handle.dispose();
    options.onFallback?.(reason);
  }
  function initialize(restoring = false) {
    if (!gl || disposed) return;
    const context = gl, epoch = ++initEpoch, startedAt = performance.now();
    const current = stats = emptyStats();
    ready = false;
    weatherDirty = true;
    visibleBefore = false;
    stop();
    const cancelled = () => disposed || lost || epoch !== initEpoch;
    const tasks = {
      yieldTask: options.yieldTask,
      cancelled,
      waitUntilResumed() {
        return initAllowed() ? null : new Promise((resolve) => initWaiters.push({ cancelled, resolve }));
      },
      onStage(stage) {
        if (cancelled()) return;
        current.stages.push(stage);
        current.taskCount++;
        current.maxTaskMs = Math.max(current.maxTaskMs, stage.ms);
        current.totalInitMs = performance.now() - startedAt;
        options.onInitStage?.(stage.name, stage.ms);
      }
    };
    function finish(nextSky, nextGround) {
      if (cancelled()) {
        nextGround.dispose();
        nextSky.dispose();
        return;
      }
      sky = nextSky;
      ground = nextGround;
      ground.setQuality("balanced");
      const s = state();
      sky.applyWeatherState({ ...s.weatherState, seed: s.seed, archetype: s.archetype });
      sky.setRuntimeBlend(void 0);
      appliedSeed = s.seed;
      weatherDirty = false;
      ready = true;
      current.ready = true;
      current.totalInitMs = performance.now() - startedAt;
      attributes();
      if (restoring) options.onContextRestored?.(getInitStats());
      options.onReady?.(getInitStats());
      wake();
    }
    const registry = options.registry ?? defaultGroundRegistry, groundId = options.groundId ?? DEFAULT_GROUND_ID;
    if (options.asyncInit) {
      void (async () => {
        let nextSky;
        let nextGround;
        try {
          await runInitAsync((function* () {
            tasks.parallelCompile = context.getExtension("KHR_parallel_shader_compile");
            current.parallelCompile = !!tasks.parallelCompile;
            yield "parallel shader compile";
          })(), tasks);
          nextSky = await createSkyBaseAsync(context, {}, tasks);
          if (cancelled()) throw new InitCancelled();
          nextGround = registry.createAsync ? await registry.createAsync(groundId, context, tasks) : await runInitAsync((function* () {
            return registry.create(groundId, context);
          })(), tasks);
          if (cancelled()) throw new InitCancelled();
          finish(nextSky, nextGround);
        } catch (error) {
          nextGround?.dispose();
          nextSky?.dispose();
          if (cancelled() || error instanceof InitCancelled) return;
          current.totalInitMs = performance.now() - startedAt;
          fail("webgl2-init-failed");
        }
      })();
    } else {
      try {
        sky = createSkyBase(context, {}, tasks);
        const start = performance.now();
        ground = registry.create(groundId, context);
        tasks.onStage?.({ name: "ground adapter", ms: performance.now() - start });
        finish(sky, ground);
      } catch {
        current.totalInitMs = performance.now() - startedAt;
        if (!cancelled()) fail("webgl2-init-failed");
      }
    }
  }
  function render(dt) {
    if (!gl || !sky || !ground) return;
    let dpr = Math.min(win?.devicePixelRatio || 1, 1.25);
    dpr *= Math.min(1, Math.sqrt(21e5 / (width * height * dpr * dpr)));
    const w = Math.max(1, Math.floor(width * dpr)), h = Math.max(1, Math.floor(height * dpr));
    if (canvas.width !== w) canvas.width = w;
    if (canvas.height !== h) canvas.height = h;
    elapsed += dt;
    const s = state();
    if (weatherDirty || appliedSeed !== s.seed) {
      sky.applyWeatherState({ ...s.weatherState, seed: s.seed, archetype: s.archetype });
      weatherDirty = false;
      appliedSeed = s.seed;
    }
    sky.setRuntimeBlend(void 0);
    sky.stepBake(dt, elapsed);
    if (dragging()) center();
    if (yaw !== targetYaw) yaw = dampAngle(yaw, targetYaw, dt);
    if (pitch !== targetPitch) pitch = dampAngle(pitch, targetPitch, dt);
    const base = ground.getCameraDefaults();
    const camera = buildCamera({ ...base, yaw: globalThis.skyTune.yaw * DEG2, pitch: globalThis.skyTune.pitch * DEG2, eye: [base.eye[0], base.eye[1] + (reduced ? 0 : Math.sin(elapsed * 0.42) * 0.025), base.eye[2]], width: canvas.width, height: canvas.height, near: 0.35, far: 2e4 });
    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    gl.viewport(0, 0, canvas.width, canvas.height);
    gl.clearColor(0.05, 0.07, 0.11, 1);
    gl.clearDepth(1);
    gl.depthMask(true);
    gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT);
    ground.resize?.(canvas.width, canvas.height);
    ground.update?.(elapsed, dt, sky.getEnvironmentState());
    ground.render(camera, sky);
    sky.drawSkyBackdrop(camera);
    sky.drawPrecipitation(camera, true);
    frames++;
    attributes();
  }
  function tick(time) {
    pending = null;
    if (!visible() || reduced) {
      visibleBefore = visible();
      stop();
      return;
    }
    if (!started) {
      started = true;
      lastActivityMs = time;
    }
    clock = time;
    const env = sky?.getEnvironmentFrame();
    const held = Math.abs(targetYaw - yaw) > 1e-4 || Math.abs(targetPitch - pitch) > 1e-4 || sky?.isTransitioning() || !!(env?.precipEnabled && env.precipType > 0 && env.precipIntensity > 0.01);
    idle = !held && (options.isIdle ? options.isIdle() : time - lastActivityMs >= (options.idleAfterMs ?? 5e3));
    const mode = globalThis.skyTune.fps, slot = Math.floor(time * mode / 1e3 + 1e-7);
    const wall = performance.now();
    if (drewLastTick && wall - lastDrawWallMs >= 50) {
      drewLastTick = false;
    } else if (mode !== lastMode || slot !== lastSlot) {
      const dt = previous === null ? 0 : Math.min(0.2, Math.max(0, (time - previous) / 1e3));
      previous = time;
      lastMode = mode;
      lastSlot = slot;
      lastDrawWallMs = wall;
      drewLastTick = true;
      render(dt);
    } else {
      drewLastTick = false;
    }
    schedule();
  }
  function wake(force = false) {
    flushInitWaiters();
    if (restorePending && initAllowed()) {
      restorePending = false;
      initialize(true);
      return;
    }
    const v = visible();
    if (!v) stop();
    else if (reduced) {
      stop();
      if (!visibleBefore || force || frames === 0) render(0);
    } else if (pending === null) pending = raf?.(tick) ?? null;
    visibleBefore = v;
  }
  const handle = {
    setPresentation(value) {
      if (disposed) return;
      const resized = value.width !== void 0 && value.width !== presentation.width || value.height !== void 0 && value.height !== presentation.height;
      const themed = value.theme !== void 0 && value.theme !== presentation.theme;
      presentationSet = true;
      presentation = { ...presentation, ...value };
      if (value.width !== void 0) width = Math.max(1, value.width);
      if (value.height !== void 0) height = Math.max(1, value.height);
      if (dragging()) center();
      if (resized || themed) {
        lastActivityMs = clock;
        idle = false;
        lastSlot = -1;
        drewLastTick = false;
      }
      wake(resized || themed);
    },
    setPointer,
    getInitStats,
    getStats,
    isReady: () => ready,
    isContextLost: () => lost,
    setActive(value) {
      active = value;
      if (value) activity();
      else wake();
    },
    reseed() {
      const s = state(), weather = s.weatherState.weather ?? "partly_cloudy";
      const arch = resolveArchetype(s.seed, s.archetype, weather);
      let next = s.seed;
      do {
        next = (next + 1) % 2147483647;
      } while (next === s.seed || s.archetype === "auto" && resolveArchetype(next, "auto", weather) === arch);
      userSeed = next;
      if (override?.seed !== void 0) override = { ...override, seed: next };
      weatherDirty = true;
      attributes();
      activity();
      wake(true);
      return next;
    },
    applyWeatherState(payload) {
      if (disposed) return;
      override = payload === null ? null : { ...payload };
      weatherDirty = true;
      attributes();
      activity();
      wake(true);
    },
    dispose() {
      if (disposed) return;
      disposed = true;
      ready = false;
      initEpoch++;
      mounts.delete(handle);
      stop();
      flushInitWaiters();
      for (const fn of cleanup) fn();
      cleanup.length = 0;
      clearResources();
      if (gl && !lost && !gl.isContextLost()) gl.getExtension("WEBGL_lose_context")?.loseContext();
      gl = null;
      if (created) canvas.remove();
    }
  };
  if (!gl) {
    fail("webgl2-unavailable");
    return handle;
  }
  mounts.add(handle);
  syncPointer();
  cleanup.push(detachPointer);
  function listen(target, name, fn) {
    target.addEventListener(name, fn);
    cleanup.push(() => target.removeEventListener(name, fn));
  }
  if (!external) for (const target of /* @__PURE__ */ new Set([host, page])) for (const name of ["pointermove", "pointerdown", "wheel", "keydown"]) listen(target, name, activity);
  listen(doc, "visibilitychange", () => wake());
  listen(doc, "ws-page-visibility", () => wake());
  listen(canvas, "webglcontextlost", (e) => {
    e.preventDefault();
    lost = true;
    ready = false;
    initEpoch++;
    visibleBefore = false;
    restorePending = false;
    stop();
    flushInitWaiters();
    ground?.onContextLost?.();
    options.onContextLost?.();
  });
  listen(canvas, "webglcontextrestored", () => {
    if (disposed) return;
    clearResources();
    lost = false;
    if (!options.asyncInit && !initAllowed()) restorePending = true;
    else initialize(true);
  });
  if (mql) {
    const onMotion = (e) => {
      reduced = e ? !!e.matches : !!mql.matches;
      syncPointer();
      wake(true);
    };
    if (typeof mql.addEventListener === "function") {
      mql.addEventListener("change", onMotion);
      cleanup.push(() => mql.removeEventListener("change", onMotion));
    } else if (typeof mql.addListener === "function") {
      mql.addListener(onMotion);
      cleanup.push(() => mql.removeListener(onMotion));
    }
  }
  if (!external && typeof MutationObserver !== "undefined") {
    const observer = new MutationObserver(() => {
      if (dragging()) center();
      wake();
    });
    observer.observe(page, { attributes: true, attributeFilter: ["data-active", "inert", "style"] });
    if (gallery) observer.observe(gallery, { attributes: true, attributeFilter: ["inert", "hidden", "data-away", "data-session-hold"] });
    observer.observe(doc.documentElement, { attributes: true, attributeFilter: ["data-animation-paused", "data-bdrag"] });
    cleanup.push(() => observer.disconnect());
  }
  if (!external && typeof IntersectionObserver !== "undefined") {
    intersecting = false;
    const observer = new IntersectionObserver((entries) => {
      for (const e of entries) if (e.target === page) intersecting = e.isIntersecting && e.boundingClientRect.width > 0 && e.boundingClientRect.height > 0;
      wake();
    });
    observer.observe(page);
    cleanup.push(() => observer.disconnect());
  }
  if (!external && typeof ResizeObserver !== "undefined") {
    const observer = new ResizeObserver((entries) => {
      for (const entry of entries) if (entry.target === host) {
        const box = entry.borderBoxSize?.[0];
        width = Math.max(1, box?.inlineSize ?? entry.contentRect.width);
        height = Math.max(1, box?.blockSize ?? entry.contentRect.height);
      }
      activity();
      wake(true);
    });
    observer.observe(host);
    cleanup.push(() => observer.disconnect());
  } else if (!external && win) listen(win, "resize", () => {
    const r = host.getBoundingClientRect();
    width = Math.max(1, r.width);
    height = Math.max(1, r.height);
    activity();
    wake(true);
  });
  initialize();
  return handle;
}
export {
  PUFF_FRAGMENT,
  mount
};
