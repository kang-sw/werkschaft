// Generated from TypeScript sources. DO NOT EDIT.

// src/scenery/init-tasks.ts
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

// src/scenery/math-utils.ts
var DEG = Math.PI / 180;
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
  const fovY = fovYDeg * DEG;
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

// src/scenery/sky-shaders-contract.ts
var SHADOW_TEX_SIZE = 256;
var SHADOW_EXTENT_M = 4e3;
var LAYER_COUNT = 4;
var MAX_HEROES = 8;
var MAX_LOBES = 64;
var NOISE_SIZE = 64;
var DEG2 = Math.PI / 180;
var LAYERS = [
  { name: "cirrus", w: 1024, h: 256, periodDeg: 240, el: [0, 1.32], sweep: 0.14, phaseGain: 0.45, texelRad: 4e-3 },
  { name: "hero", w: 2048, h: 512, periodDeg: 240, el: [-0.035, 0.88], sweep: 0.32, phaseGain: 1, texelRad: 17e-4 },
  { name: "bank", w: 2048, h: 512, periodDeg: 240, el: [-0.03, 0.82], sweep: 0.72, phaseGain: 1, texelRad: 17e-4 },
  { name: "near", w: 2048, h: 512, periodDeg: 360, el: [-0.03, Math.PI / 2], sweep: 1.22, phaseGain: 0.5, texelRad: 31e-4 }
];
for (const L of LAYERS) L.period = L.periodDeg * DEG2;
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
uniform sampler2D uCloudLayer2;   // reserved legacy Bank slot
uniform sampler2D uCloudLayer3;   // unified volumetric clouds
uniform sampler2D uCloudShadowMap;
uniform sampler2D uCloudPrev0;
uniform sampler2D uCloudPrev1;
uniform sampler2D uCloudPrev3;
uniform sampler2D uCloudShadowPrev;
uniform vec4 uCloudFade;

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

// Corner-dropped Catmull-Rom: combine the positive middle pair into bilinear taps.
vec4 cloudFetchBicubic(sampler2D tex, vec2 uv) {
  vec2 res = vec2(textureSize(tex, 0));
  vec2 p = uv * res - 0.5;
  vec2 f = fract(p), base = floor(p);
  vec2 w0 = f * (-0.5 + f * (1.0 - 0.5 * f));
  vec2 w1 = 1.0 + f * f * (-2.5 + 1.5 * f);
  vec2 w2 = f * (0.5 + f * (2.0 - 1.5 * f));
  vec2 w3 = f * f * (-0.5 + 0.5 * f);
  vec2 wm = w1 + w2;
  vec2 mid = base + w2 / wm + 0.5;
  vec2 lo = (base - 0.5) / res, hi = (base + 2.5) / res;
  mid /= res;
  vec2 vBounds = vec2(0.5 / res.y, 1.0 - 0.5 / res.y);
  lo.y = clamp(lo.y, vBounds.x, vBounds.y);
  hi.y = clamp(hi.y, vBounds.x, vBounds.y);
  mid.y = clamp(mid.y, vBounds.x, vBounds.y);
  float center = wm.x * wm.y;
  vec4 c = textureLod(tex, vec2(fract(mid.x), mid.y), 0.0) * center;
  c += textureLod(tex, vec2(fract(lo.x), mid.y), 0.0) * (w0.x * wm.y);
  c += textureLod(tex, vec2(fract(hi.x), mid.y), 0.0) * (w3.x * wm.y);
  c += textureLod(tex, vec2(fract(mid.x), lo.y), 0.0) * (wm.x * w0.y);
  c += textureLod(tex, vec2(fract(mid.x), hi.y), 0.0) * (wm.x * w3.y);
  c = clamp(c / (center + (w0.x + w3.x) * wm.y + wm.x * (w0.y + w3.y)), 0.0, 1.0);
  c.rgb = min(c.rgb, vec3(c.a));
  return c;
}

vec4 cloudLayerFetch(int i, vec2 uv) {
  if (i == 2) return texture(uCloudLayer2, uv);
  float f = i == 0 ? uCloudFade.x : (i == 1 ? uCloudFade.y : uCloudFade.z);
  vec4 current;
  if (i == 0) current = cloudFetchBicubic(uCloudLayer0, uv);
  else if (i == 1) current = textureLod(uCloudLayer1, uv, 0.0);
  else current = textureLod(uCloudLayer3, uv, 0.0);
  if (f >= 0.999) return current;
  vec4 previous;
  if (i == 0) previous = cloudFetchBicubic(uCloudPrev0, uv);
  else if (i == 1) previous = textureLod(uCloudPrev1, uv, 0.0);
  else previous = textureLod(uCloudPrev3, uv, 0.0);
  return mix(previous, current, f);
}

vec4 cloudLayerSample(int i, float az, float el) {
  float el0 = CLOUD_LAYER_EL0[i];
  float v = (el - el0) / (CLOUD_LAYER_EL1[i] - el0);
  if (v <= 0.0 || (v >= 1.0 && i != 3)) return vec4(0.0);
  if (i == 3) v = min(v, 1.0 - 0.5 / float(textureSize(uCloudLayer3, 0).y));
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
  float sculptLight = smoothstep(0.50, 0.95, uCloudMacro.x);
  float realW = uStyleWeights.x;
  float dramW = uStyleWeights.y;
  float paintW = uStyleWeights.z;

  float g = clamp(s.g / max(s.a, 1e-4), 0.0, 1.0);
  // Dramatic deepens cloud undersides and sharpens sunlit crests; Painterly lifts warm bounce & silver rims.
  vec3 ambBot = uCloudAmbBottom * (0.95 * realW + 0.56 * dramW + 1.18 * paintW);
  vec3 ambTop = uCloudAmbTop * (0.96 * realW + 0.88 * dramW + 1.12 * paintW);
  ambBot *= mix(vec3(1.0), vec3(0.52, 0.65, 0.85), sculptLight);
  vec3 amb = mix(ambBot, ambTop, g) * (0.62 + 0.38 * g)
           + uCloudBounce * ((1.0 - g) * (1.0 - g)) * (0.9 * realW + 0.65 * dramW + 1.35 * paintW);

  float ph = mix(0.42, phase, gain);
  // Soft-compress extreme forward-scattering spikes near the sun so sunset clouds keep sculpted golden relief instead of clipping flat white.
  ph = ph / (1.0 + 0.28 * max(ph, 0.0));
  float sunBoost = (0.90 * realW + 1.16 * dramW + 1.04 * paintW) * mix(1.0, mix(0.36, 0.92, sculptLight), uAtmosphereExt.y);
  float direct = s.r * (0.52 + 0.96 * ph) * sunBoost;
  direct = mix(direct, pow(max(direct, 0.0), 1.14) * 1.10, dramW);
  float rimTerm = s.b * (silver * gain) * (0.68 * realW + 1.08 * dramW + 1.45 * paintW) * mix(1.0, mix(0.32, 0.85, sculptLight), uAtmosphereExt.y);
  rimTerm = rimTerm / (1.0 + 0.45 * max(rimTerm, 0.0));
  vec3 sunTint = mix(uCloudSunColor, uCloudSunColor * vec3(1.04, 1.00, 0.93), paintW);
  return sunTint * (direct + rimTerm) + amb * s.a;
}

// Linear HDR sky radiance; .a is combined cloud opacity.
vec4 sampleBakedSkyRGBA(vec3 dir) {
  vec3 d = dir * inversesqrt(max(dot(dir, dir), 1e-12));
  float mu = dot(d, uSunDir);
  vec3 col = cloudSkyGradient(d, mu);
  if (uCloudsEnabled < 0.5 || d.y <= -0.0299) return vec4(col, 0.0);
  float el = asin(clamp(d.y, -1.0, 1.0));
  float horizonVis = smoothstep(0.004, mix(0.085, 0.13, clamp(uHaze * 0.5, 0.0, 1.0)), el);
  float az = length(d.xz) < 1e-5 ? 0.0 : atan(d.x, -d.z);
  float phase = 0.72 * cloudHg(mu, 0.72) * uCloudLook.x + 0.28 * cloudHg(mu, -0.25);
  float silver = 0.045 * uCloudLook.x * cloudHg(mu, 0.83);
  float T = 1.0;
  float ovc = uAtmosphereExt.y;
  float sculpt = smoothstep(0.50, 0.95, uCloudMacro.x);

  for (int i = 0; i < 4; ++i) {
    if (i == 2) continue;
    vec4 s = cloudLayerSample(i, az, el);
    if (s.a <= 1e-4) continue;
    // Soften discrete cumulus lobes into the continuous stratocumulus ceiling during heavy overcast/rain/snow.
    float layerFade = mix(1.0, i == 0 ? mix(0.85, 0.25, uCloudDeckEnabled) : 0.62, ovc);
    s *= mix(layerFade, 1.0, sculpt) * horizonVis;
    vec3 cs = cloudShade(s, phase, silver, CLOUD_LAYER_PHASE[i]);
    if (uWeatherEnv.w > 0.001) {
      cs += vec3(0.55, 0.68, 0.95) * (uWeatherEnv.w * (0.35 + 0.65 * s.b) * s.a);
    }
    col = cs + (1.0 - s.a) * col;
    T *= 1.0 - s.a;
  }
  // Harmonize low-elevation sky haze with valley fog so misty mountains merge smoothly into the horizon (no paper cutout!).
  float horizonMist = 0.32 * smoothstep(0.55, 1.0, uHaze)
                    * exp(-max(d.y, 0.0) * 32.0);
  float valleyMist = clamp(uAtmosphereExt.x * 0.92, 0.0, 0.96)
                   * exp(-max(d.y, 0.0) * mix(16.0, 3.2, uAtmosphereExt.x));
  float lowHaze = min(0.96, 1.0 - (1.0 - horizonMist) * (1.0 - valleyMist));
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
  float f = uCloudFade.w;
  if (f < 0.999) {
    r = mix(textureLod(uCloudShadowPrev, fract(worldXZ / ${glf(SHADOW_SCALES[0])} + uCloudShadowShift[0]), 0.0).r, r, f);
    g = mix(textureLod(uCloudShadowPrev, fract(worldXZ / ${glf(SHADOW_SCALES[1])} + uCloudShadowShift[1]), 0.0).g, g, f);
    b = mix(textureLod(uCloudShadowPrev, fract(worldXZ / ${glf(SHADOW_SCALES[2])} + uCloudShadowShift[2]), 0.0).b, b, f);
  }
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
var SNIPPET_UNIFORMS = [
  "uCloudLayer0",
  "uCloudLayer1",
  "uCloudLayer2",
  "uCloudLayer3",
  "uCloudShadowMap",
  "uCloudPrev0",
  "uCloudPrev1",
  "uCloudPrev3",
  "uCloudShadowPrev",
  "uCloudFade",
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
function precipitationVertex({ rainLength = 1, rainOpacity = 1, snowSize = 1 } = {}) {
  return `#version 300 es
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
    worldPos = worldCenter + (uCamRight * rCorner.x + uCamUp * rCorner.y) * sz * ${snowSize.toFixed(3)};
  } else {
    // Crisp fine wind-slanted velocity-aligned rain streak billboard.
    vec3 streakAxis = normalize(-vel);
    vec3 sideAxis = cross(streakAxis, viewDir);
    float sLen = length(sideAxis);
    sideAxis = sLen > 1e-4 ? sideAxis / sLen : uCamRight;
    float halfW = max(0.0072 + 0.0045 * fract(seed * 9.3), dist * 0.00105);
    float halfL = (0.30 + 0.34 * fract(seed * 17.1)) * (0.85 + 0.35 * intensity) * mix(0.85, 1.25, smoothstep(4.0, 15.0, dist));
    worldPos = worldCenter + sideAxis * (aCorner.x * halfW) + streakAxis * (aCorner.y * halfL * ${rainLength.toFixed(3)});
    vFade *= ${rainOpacity.toFixed(3)};
  }

  vUv = aCorner;
  vSeed = seed;
  vType = pType;
  gl_Position = uViewProj * vec4(worldPos, 1.0);
}`;
}
var PRECIP_VERTEX = precipitationVertex();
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

// src/scenery/sky-shaders-bake.ts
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
var buildField = (sculpt = false) => `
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
var FIELD = buildField();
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
      N = haveEdgeN ? normalize(mix(edgeN, coreN, coreWeight)) : vec3(0.0, 1.0, 0.0);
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
var PUFF_FRAGMENT = `#version 300 es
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
      N = haveEdgeN ? normalize(mix(edgeN, coreN, coreWeight)) : vec3(0.0, 1.0, 0.0);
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
var CIRRUS_FRAGMENT = `#version 300 es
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
  outColor = clamp(vec4(0.30, 0.88, 0.45, 1.0) * a, 0.0, 1.0);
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

// src/scenery/sky-gl.ts
function makeTarget(gl, w, h, wrapS, wrapT, halfFloat = false) {
  const tex = gl.createTexture();
  gl.bindTexture(gl.TEXTURE_2D, tex);
  if (halfFloat) gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA16F, w, h, 0, gl.RGBA, gl.HALF_FLOAT, null);
  else gl.texStorage2D(gl.TEXTURE_2D, 1, gl.RGBA8, w, h);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, wrapS);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, wrapT);
  gl.bindTexture(gl.TEXTURE_2D, null);
  const fbo = gl.createFramebuffer();
  gl.bindFramebuffer(gl.FRAMEBUFFER, fbo);
  gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, tex, 0);
  if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE && (halfFloat || !gl.isContextLost())) {
    gl.deleteFramebuffer(fbo);
    gl.deleteTexture(tex);
    throw new Error("sky-base: render target incomplete");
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
function dropDeletedTextureBindings(s, deleted) {
  for (const pair of s.tex) {
    if (pair[0] && deleted.has(pair[0])) pair[0] = null;
    if (pair[1] && deleted.has(pair[1])) pair[1] = null;
  }
}

// src/scenery/sky-profile.ts
var DEG3 = Math.PI / 180;
var TARGETS_PER_UNIT = 3;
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
  tier: 1,
  ambientTilesPerSec: { slow: 24, normal: 48 },
  layers: LAYERS.map((layer) => cloneLayer(layer, 1)),
  shadowSize: SHADOW_TEX_SIZE,
  shadowExtentM: SHADOW_EXTENT_M,
  noiseSize: NOISE_SIZE,
  burstTiles: 4,
  maxFadesPerFrame: 5,
  amortizePreview: false,
  precipCount: 2800,
  maxDpr: 1.25,
  maxBackingPixels: 21e5
};
var FULL_SKY_PROFILE_2X = {
  ...FULL_SKY_PROFILE,
  tier: 2,
  layers: LAYERS.map((layer, i) => cloneLayer(layer, i === 1 || i === 2 ? 2 : 1)),
  maxDpr: 1.5,
  maxBackingPixels: 4e6
};
var RAIL_COMPACT_SKY_PROFILE = {
  id: "rail-compact",
  tier: 1,
  ambientTilesPerSec: { slow: 12, normal: 24 },
  layers: LAYERS.map((layer) => cloneLayer(layer, 0.5)),
  shadowSize: Math.max(64, Math.round(SHADOW_TEX_SIZE * 0.5)),
  shadowExtentM: SHADOW_EXTENT_M,
  noiseSize: Math.max(16, Math.round(NOISE_SIZE * 0.5)),
  burstTiles: 2,
  maxFadesPerFrame: 5,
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
  let bytes2 = 0;
  while (dim >= 1) {
    bytes2 += dim * dim * dim * BYTES_PER_RGBA8;
    if (dim === 1) break;
    dim = Math.max(1, Math.floor(dim / 2));
  }
  return bytes2;
}
function estimateSkyVramBytes(profile, enabledLayers) {
  const base = typeof profile === "string" ? SKY_QUALITY_PROFILES[profile] ?? FULL_SKY_PROFILE : profile;
  const { enabledMask } = normalizeEnabledLayers(enabledLayers);
  const layerBytes = [0, 0, 0, 0];
  for (let i = 0; i < 4; i++) {
    if (i === 2 || !enabledMask[i]) continue;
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
function resolveSkyProfile(profile, tierOrLayers = 1, enabledLayers) {
  const tier = typeof tierOrLayers === "number" ? tierOrLayers : 1;
  if (typeof tierOrLayers !== "number") enabledLayers = tierOrLayers;
  const baseId = typeof profile === "string" ? profile === "rail-compact" ? "rail-compact" : "full" : profile?.id === "rail-compact" ? "rail-compact" : "full";
  const base = baseId === "full" && tier === 2 ? FULL_SKY_PROFILE_2X : SKY_QUALITY_PROFILES[baseId];
  const builtin = profile === FULL_SKY_PROFILE || profile === FULL_SKY_PROFILE_2X || profile === RAIL_COMPACT_SKY_PROFILE;
  const overrides = typeof profile === "object" && profile && !builtin ? profile : void 0;
  const layers = (overrides?.layers ?? base.layers).map((layer) => ({
    ...layer,
    el: [layer.el[0], layer.el[1]],
    period: layer.period || layer.periodDeg * DEG3
  }));
  const merged = {
    id: baseId,
    tier: base.tier,
    ambientTilesPerSec: overrides?.ambientTilesPerSec ?? base.ambientTilesPerSec,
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

// src/scenery/sky-presets.ts
var SKY_STYLES = Object.freeze({
  realistic: { id: "realistic", label: "\uC2E4\uC0AC", weights: [1, 0, 0] },
  dramatic: { id: "dramatic", label: "\uB4DC\uB77C\uB9C8\uD2F1", weights: [0, 1, 0] },
  painterly: { id: "painterly", label: "\uD68C\uD654\uD48D", weights: [0, 0, 1] }
});
var SKY_ARCHETYPES = Object.freeze({
  auto: { id: "auto", label: "\uC790\uB3D9(\uC2DC\uB4DC)" },
  close_overhang: { id: "close_overhang", label: "\uADFC\uACBD \uBAA8\uB8E8\uC6B4" },
  mid_sky_towers: { id: "mid_sky_towers", label: "\uC911\uC0C1\uCE35 \uBB49\uAC8C\uC6B4" },
  mega_anvil: { id: "mega_anvil", label: "\uAC70\uB300 \uBAA8\uB8E8\uC6B4" },
  cumulus_street: { id: "cumulus_street", label: "\uC911\uC559 \uAD6C\uB984\uAE38" },
  billowing_wall: { id: "billowing_wall", label: "\uAD11\uD3ED \uBB49\uAC8C\uBCBD" },
  sky_sea_deck: { id: "sky_sea_deck", label: "\uAD6C\uB984 \uBC14\uB2E4" },
  flanking_drama: { id: "flanking_drama", label: "\uBE44\uB300\uCE6D \uC801\uB780\uC6B4" },
  high_cirrus_scattered: { id: "high_cirrus_scattered", label: "\uC0C1\uCE35 \uAD8C\uC6B4" },
  alpine_lenticular: { id: "alpine_lenticular", label: "\uC0B0\uC545 \uB80C\uC988\uC6B4" }
});
var CONCRETE_ARCHETYPES = Object.freeze([
  "close_overhang",
  "mid_sky_towers",
  "mega_anvil",
  "cumulus_street",
  "billowing_wall",
  "sky_sea_deck",
  "flanking_drama",
  "high_cirrus_scattered",
  "alpine_lenticular"
]);
var WEATHER_ARCHETYPE_POOLS = Object.freeze({
  clear: ["mid_sky_towers", "high_cirrus_scattered", "alpine_lenticular", "cumulus_street", "flanking_drama"],
  partly_cloudy: CONCRETE_ARCHETYPES,
  overcast: ["close_overhang", "sky_sea_deck", "billowing_wall", "mega_anvil", "cumulus_street"],
  fog: ["sky_sea_deck", "high_cirrus_scattered", "alpine_lenticular", "billowing_wall"],
  rain: ["close_overhang", "billowing_wall", "sky_sea_deck", "mega_anvil", "flanking_drama"],
  thunderstorm: ["close_overhang", "mega_anvil", "billowing_wall", "flanking_drama"],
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
  if (resolvedArch === "close_overhang") {
    deckBoost = 0.1;
    cirrusBoost = 1.12;
    bankScale = 0.75;
  } else if (resolvedArch === "mid_sky_towers") {
    cirrusBoost = 1.25;
    bankScale = 0.55;
  } else if (resolvedArch === "sky_sea_deck") {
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
var TILE_W = 64;
var TILE_H = 64;
var SHADOW_UNIT = 4;
var BURST_ORDER = [3, 1, 2, 0, SHADOW_UNIT];
var ROUND_ROBIN = [1, SHADOW_UNIT, 2, 0, 3];
var MORPH_FADE = { slow: 5, normal: 4, off: 4 };
var BURST_FADE = 0.3;
var SWEEP_REF_M = 1e3;
var RISE_SPEED = 5;
var SUN_REBAKE_RAD = 4 * DEG;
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
  const el = finite(Number(elevationDeg), 44) * DEG;
  const az = finite(Number(azimuthDeg), -48) * DEG;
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

// src/scenery/sky-tier.ts
var TIER_PROMOTE_PIXELS = 29e5;
var TIER_DEMOTE_PIXELS = 24e5;
var TIER_HOLD_MS = 1500;
var TIER_MIN_GL_SIZE = 4096;
function supportsHiResTier(gl) {
  const dims = gl.getParameter(gl.MAX_VIEWPORT_DIMS);
  const size = Number(gl.getParameter(gl.MAX_TEXTURE_SIZE));
  if (!dims || typeof dims !== "object" || !("0" in dims) || !("1" in dims)) return false;
  return size >= TIER_MIN_GL_SIZE && Number(dims[0]) >= TIER_MIN_GL_SIZE && Number(dims[1]) >= TIER_MIN_GL_SIZE;
}
function selectInitialTier(cssW, cssH, dpr, supported) {
  return supported && cssW * cssH * dpr * dpr >= TIER_PROMOTE_PIXELS ? 2 : 1;
}
function evaluateTierCandidate(currentTier, cssW, cssH, dpr, supported) {
  if (!supported) return 1;
  const pixels2 = cssW * cssH * dpr * dpr;
  return currentTier === 1 ? pixels2 >= TIER_PROMOTE_PIXELS ? 2 : 1 : pixels2 <= TIER_DEMOTE_PIXELS ? 1 : 2;
}
function createUnitTargets(gl, profile, index) {
  const shadow = index === SHADOW_UNIT;
  const spec = shadow ? void 0 : profile.layers[index];
  const w = shadow ? profile.shadowSize : spec.w, h = shadow ? profile.shadowSize : spec.h;
  const cols = Math.ceil(w / TILE_W), rows = Math.ceil(h / TILE_H);
  const targets = [];
  try {
    const allocate = (halfFloat2) => {
      for (let i = 0; i < 3; i++) targets.push(makeTarget(gl, w, h, gl.REPEAT, shadow ? gl.REPEAT : gl.CLAMP_TO_EDGE, halfFloat2));
    };
    const halfFloat = !shadow && !!(gl.getExtension("EXT_color_buffer_float") || gl.getExtension("EXT_color_buffer_half_float"));
    if (halfFloat) {
      try {
        allocate(true);
      } catch {
        for (const target of targets) {
          gl.deleteFramebuffer(target.fbo);
          gl.deleteTexture(target.tex);
        }
        targets.length = 0;
      }
    }
    if (targets.length === 0) allocate(false);
    return {
      index,
      spec,
      w,
      h,
      cols,
      rows,
      totalTiles: cols * rows,
      texelRad: spec?.texelRad ?? 0,
      A: targets[0],
      B: targets[1],
      S: targets[2],
      fade: 1,
      fadeDur: 1,
      stage: null,
      snap: null,
      pendingPromote: false,
      pendingBurst: false,
      burstFade: false,
      pendingFadeDur: 0,
      pendingSnap: null
    };
  } catch (error) {
    for (const target of targets) {
      gl.deleteFramebuffer(target.fbo);
      gl.deleteTexture(target.tex);
    }
    throw error;
  }
}
function reallocateUnitTargets(gl, res, profile) {
  const replacements = [];
  try {
    for (const unit of res.units) if (unit) replacements.push(createUnitTargets(gl, profile, unit.index));
  } catch (error) {
    for (const unit of replacements) for (const t of [unit.A, unit.B, unit.S]) {
      gl.deleteFramebuffer(t.fbo);
      gl.deleteTexture(t.tex);
    }
    throw error;
  }
  for (const target of res.targets) {
    gl.deleteFramebuffer(target.fbo);
    gl.deleteTexture(target.tex);
  }
  res.targets = [];
  for (const next of replacements) {
    Object.assign(res.units[next.index], next);
    res.targets.push(next.A, next.B, next.S);
  }
  res.profile = profile;
}
function warmUpUnit(gl, unit, profile, snap, setupUnit) {
  const base = FULL_SKY_PROFILE.layers[unit.index];
  const near = unit.index === 3;
  const w = near ? Math.min(unit.w, 1024) : profile.tier === 2 ? base?.w ?? FULL_SKY_PROFILE.shadowSize : unit.w;
  const h = near ? Math.min(unit.h, 256) : profile.tier === 2 ? base?.h ?? FULL_SKY_PROFILE.shadowSize : unit.h;
  const texelRad = near ? unit.texelRad * unit.w / w : profile.tier === 2 ? base?.texelRad ?? 0 : unit.texelRad;
  const upscale = w !== unit.w || h !== unit.h;
  setupUnit(unit, snap, PREVIEW_QUALITY, { w, h, texelRad });
  gl.bindFramebuffer(gl.FRAMEBUFFER, upscale ? unit.S.fbo : unit.B.fbo);
  gl.viewport(0, 0, w, h);
  gl.enable(gl.SCISSOR_TEST);
  try {
    for (let y = 0; y < h; y += TILE_H) {
      gl.scissor(0, y, w, Math.min(TILE_H, h - y));
      gl.drawArrays(gl.TRIANGLES, 0, 3);
    }
    gl.disable(gl.SCISSOR_TEST);
    if (upscale) {
      gl.bindFramebuffer(gl.READ_FRAMEBUFFER, unit.S.fbo);
      gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, unit.B.fbo);
      gl.blitFramebuffer(0, 0, w, h, 0, 0, unit.w, unit.h, gl.COLOR_BUFFER_BIT, gl.LINEAR);
    }
  } finally {
    gl.disable(gl.SCISSOR_TEST);
    gl.bindFramebuffer(gl.READ_FRAMEBUFFER, null);
    gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, null);
  }
  return w * h;
}

// src/scenery/gallery-atmosphere.ts
var GALLERY_NOISE = `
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
`;
var GALLERY_LIGHT = `
${GALLERY_NOISE}
vec3 galleryGrade(vec3 hdr) {
  float night = uAtmosphereExt.z;
  vec3 x = max(hdr, vec3(0.0)) * uSkyTint.w;
  float l = dot(x, SKY_LUMA);
  x = mix(vec3(l), x, 1.04 + 0.08 * uStyleWeights.y - 0.12 * night);
  x = max(x, vec3(0.0)) * (1.0 + 0.08 * uStyleWeights.z);
  // Monotonic shoulder, even for the brightest sun glints.
  vec3 c = (x * (2.2 * x + 0.11)) / (x * (2.2 * x + 0.68) + 0.15);
  c += vec3(0.002, 0.005, 0.011) / (1.0 + 8.0 * l);
  float grain = fract(52.982 * fract(dot(gl_FragCoord.xy, vec2(0.06711, 0.00584))));
  return clamp(sqrt(c) + (grain - 0.5) / 255.0, 0.0, 1.0);
}

// Gallery cameras face the valley. Blue hour uses a single silver light in
// the position of the preset key, matching the snowfields and lake glints.
vec3 valleySky(vec3 d, float mu) {
  float night = uAtmosphereExt.z;
  float storm = uAtmosphereExt.y;
  float lowSun = (1.0 - smoothstep(0.15, 0.52, uSunDir.y)) * (1.0 - storm);
  float y = max(d.y, 0.0);
  float air = clamp(0.8 + uHaze * 0.2, 0.8, 1.3);
  vec3 top = mix(uCloudZenith, uCloudMid, 0.2) * vec3(0.68, 0.83, 0.94);
  vec3 horizon = mix(uCloudHorizon, uGroundFog.rgb, 0.24);
  vec3 c = mix(top, horizon, exp(-y * (5.3 + 2.0 * night) / air));
  c = mix(c, vec3(0.014, 0.026, 0.103), 0.64 * night * (1.0 - night) * 4.0 * smoothstep(0.08, 0.54, y));
  float a = max(0.0, 1.0 - mu);
  vec3 glow = uCloudSunGlow * (1.0 - 0.86 * storm);
  c += glow * ((0.09 + 0.21 * lowSun) * exp(-12.0 * a) + 0.32 * exp(-225.0 * a));
  return c;
}
`;
var GALLERY_BACKDROP = `#version 300 es
precision highp float;
precision highp int;
${SKY_BASE_GLSL}
${GALLERY_LIGHT}

uniform vec3 uCamForward, uCamRight, uCamUp;
uniform vec2 uCamTan;
in vec2 vNdc;
out vec4 oFrag;

float stars(vec2 angle) {
  vec2 grid = angle * 82.0;
  vec2 cell = floor(grid);
  float seed = mHash(cell);
  if (seed < 0.921) return 0.0;
  vec2 delta = fract(grid) - 0.16 - 0.68 * vec2(mHash(cell + 47.0), mHash(cell - 11.0));
  float k = (seed - 0.921) / 0.079;
  float r2 = dot(delta, delta);
  return k * k * (0.68 * exp(-300.0 * r2) + 0.038 * exp(-42.0 * r2));
}

// Add perspective to the cirrus veil in angular space. The fine structure
// follows the wind, so pointer parallax never drags a screen-space texture.
vec3 galleryClouds(vec3 sky, vec2 angle, float mu) {
  if (uCloudsEnabled < 0.5) return sky;
  float cover = uAtmosphereExt.y;
  float elevation = angle.y;
  vec2 drift = angle - vec2(uWindVec.x, uWindVec.y * 0.1) * (uWindVec.w * 0.00011);
  vec2 streak = drift;
  streak.y += 0.07 * sin(streak.x * 2.4 + uCloudMacro.z);
  float veil = mVnoise(streak * vec2(6.0, 48.0));
  float fibre = mVnoise(streak * vec2(29.0, 215.0) + veil * 1.8);
  float curl = mVnoise(drift * 57.0 + veil);
  float high = cloudLayerSample(0, angle.x, elevation).a;
  float opacity = smoothstep(0.10, 0.36, elevation)
    * (0.46 * high + 0.09 * smoothstep(0.56, 0.94, 0.71 * veil + 0.29 * fibre));
  sky = mix(sky, uCloudAmbTop + 0.22 * uCloudSunColor, opacity * (1.0 - cover));
  if (uCloudDeckEnabled < 0.5) return sky;

  float phase = 0.72 * cloudHg(mu, 0.72) * uCloudLook.x + 0.28 * cloudHg(mu, -0.25);
  float silver = 0.045 * uCloudLook.x * cloudHg(mu, 0.83);
  float aureole = exp(-13.0 * (1.0 - mu));
  float aboveMist = smoothstep(0.070, 0.220, elevation);
  for (int i = 1; i <= 3; i += 2) {
    // A little angular displacement breaks up the very regular small puffs.
    vec2 q = angle + (vec2(curl, veil) - 0.5) * (i == 1 ? 0.007 : 0.013);
    vec4 puff = cloudLayerSample(i, q.x, q.y);
    // A pair of oblique samples closes narrow gaps near the tower rims.
    // Keep the angular radius proportional to the cloud atlas texel size.
    if (i == 1 && puff.a < 0.94) {
      float radius = 2.4 * CLOUD_LAYER_PERIOD.y / float(textureSize(uCloudLayer1, 0).x);
      vec4 across = 0.5 * (cloudLayerSample(1, q.x - radius, q.y + radius * 0.7)
                         + cloudLayerSample(1, q.x + radius, q.y - radius * 0.7));
      puff = mix(puff, across, 0.88 * smoothstep(0.06, 0.74, across.a - puff.a));
    }
    if (puff.a < 0.001) continue;
    // The bakes store premultiplied optical terms. Change coverage and
    // illumination together, keeping translucent rims free of dark halos.
    float alpha = mix(puff.a, smoothstep(0.04, 0.89, puff.a), 0.48);
    float local = i == 3 ? mix(0.26 + 0.18 * veil, 1.0, cover) : 1.0;
    puff *= aboveMist * local * alpha / puff.a;
    vec3 light = cloudShade(puff, phase, silver, CLOUD_LAYER_PHASE[i]);
    float edge = (1.0 - puff.a) * puff.a;
    light *= mix(vec3(0.73, 0.81, 0.94), vec3(1.13, 1.09, 1.04), smoothstep(0.01, 0.44, puff.r));
    light += uCloudSunGlow * (edge * (0.14 + 0.72 * aureole) + 0.035 * aureole * puff.a)
           * (1.0 - cover);
    light *= 0.93 + 0.066 * curl + 0.08 * veil;
    sky = light + sky * (1.0 - puff.a);
  }
  return sky;
}

void main() {
  vec3 d = normalize(uCamForward + uCamRight * vNdc.x * uCamTan.x + uCamUp * vNdc.y * uCamTan.y);
  vec2 angle = vec2(atan(d.x, -d.z), asin(clamp(d.y, -1.0, 1.0)));
  float mu = clamp(dot(d, uSunDir), -1.0, 1.0);
  float night = uAtmosphereExt.z;
  float clear = (1.0 - uAtmosphereExt.y) * (1.0 - uAtmosphereExt.x);
  vec3 c = valleySky(d, mu);
  if (night > 0.28) {
    c += vec3(0.76, 0.88, 1.0) * stars(angle) * smoothstep(0.28, 0.98, night)
       * smoothstep(0.05, 0.35, d.y) * clear;
  }
  float radius = mix(0.010, 0.015, night);
  float disc = 1.0 - smoothstep(radius - 0.0009, radius + 0.0009, length(d - uSunDir));
  c += uCloudSunGlow * clear * (disc * uCloudLook.w + 0.52 * exp(-1450.0 * (1.0 - mu)));
  c = galleryClouds(c, angle, mu);
  c += vec3(0.46, 0.58, 0.85) * uWeatherEnv.w;
  c = mix(c, uGroundFog.rgb, clamp(0.23 + uAtmosphereExt.x, 0.0, 1.0) * exp(-max(d.y, 0.0) * mix(6.0, 2.1, uAtmosphereExt.x)));
  oFrag = vec4(galleryGrade(c), 1.0);
}`;
var GALLERY_DISPLAY = {
  backdropFragment: GALLERY_BACKDROP,
  precipVertex: precipitationVertex({ rainLength: 0.37, rainOpacity: 0.68, snowSize: 0.81 })
};

// src/scenery/sky-resources.ts
function* buildSkyResources(context, profile, tasks, display) {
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
      ["backdrop", SKY_BACKDROP_VERTEX, display?.backdropFragment ?? SKY_BACKDROP_FRAGMENT],
      ["debug", FULLSCREEN_VERTEX, DEBUG_LAYER_FRAGMENT],
      ["precip", display?.precipVertex ?? PRECIP_VERTEX, PRECIP_FRAGMENT]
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
      if (i === 2 || !profile.enabledMask[i]) {
        made.units.push(null);
        continue;
      }
      const unit = createUnitTargets(gl, profile, i);
      made.units.push(unit);
      made.targets.push(unit.A, unit.B, unit.S);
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

// src/scenery/sky-composition.ts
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
  if (resolvedArch === "close_overhang") {
    specs.push({
      t: makeAnvilMonolithLobes(rng),
      az: rngRange(rng, -22, 22),
      dist: rngRange(rng, 9500, 14500),
      sx: 0.9,
      sy: 0.9,
      amp: rngRange(rng, 780, 960),
      veil: true,
      anvil: { y: rngRange(rng, 7.6, 8.3), r: rngRange(rng, 4.8, 6.2), half: 0.9 }
    });
    for (let i = 0; i < 2; i++) {
      specs.push({
        t: i === 0 ? makeTowerLobes(rng) : makeBroadBankLobes(rng),
        az: (i === 0 ? side : -side) * rngRange(rng, 42, 78),
        dist: rngRange(rng, 18e3, 36e3),
        sx: rngRange(rng, 0.9, 1.3),
        sy: rngRange(rng, 0.8, 1.1),
        amp: 520
      });
    }
  } else if (resolvedArch === "mid_sky_towers") {
    for (let i = 0; i < 5; i++) {
      const lift = rngRange(rng, 2.2, 2.8);
      const t = makeCumulusLobes(rng).map(([x, y, z, r]) => [x * 0.65, lift + y * 0.65, z * 0.65, r * 0.65]);
      specs.push({
        t,
        az: -64 + i * 32 + rngRange(rng, -8, 8),
        dist: i === 2 ? rngRange(rng, 7500, 8500) : rngRange(rng, 9500, 16e3),
        sx: 1,
        sy: 1,
        amp: rngRange(rng, 360, 500)
      });
    }
  } else if (resolvedArch === "mega_anvil") {
    const mainAz = rngRange(rng, -24, 24);
    const mainDist = rngRange(rng, 11500, 25500);
    const anvilY = rngRange(rng, 8, 9.4);
    specs.push({
      t: makeAnvilMonolithLobes(rng),
      az: mainAz,
      dist: mainDist,
      sx: rngRange(rng, 1.18, 1.46),
      sy: rngRange(rng, 1.02, 1.35),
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
      const dist = lerp(9e3, 44e3, Math.pow(f, 0.92)) + rngRange(rng, -1500, 1500);
      const isLead = i === 1 || i === 2;
      specs.push({
        t: isLead ? makeTowerLobes(rng) : makeCumulusLobes(rng),
        az,
        dist: clamp(dist, 7500, 48e3),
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
      const dist = isTall ? rngRange(rng, 1e4, 26e3) : rngRange(rng, 15e3, 33e3);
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
      dist: rngRange(rng, 10500, 23500),
      sx: rngRange(rng, 1.12, 1.42),
      sy: rngRange(rng, 1.02, 1.32),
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
      const altKm = rngRange(rng, 3.6, 6.2);
      const rKm = rngRange(rng, 4.6, 7.6);
      specs.push({
        t: makeLenticularLobes(rng, altKm),
        az: slots[i],
        dist: rngRange(rng, 1e4, 34e3),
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
    const az = h.az * DEG;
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
    const maxBound = h.dist / 1.251;
    if (bound + push > maxBound) {
      const scale = Math.max(0, (maxBound - push) / bound);
      for (let i = first; i < lobeCount; i++) {
        lobes[i * 4] *= scale;
        lobes[i * 4 + 2] *= scale;
        lobes[i * 4 + 3] *= scale;
      }
      anvil[1] *= scale;
      bound *= scale;
    }
    if (resolvedArch === "mid_sky_towers") {
      let bottom = Infinity;
      for (let i = first; i < lobeCount; i++) {
        bottom = Math.min(bottom, lobes[i * 4 + 1] - lobes[i * 4 + 3]);
      }
      const lift = Math.max(0, 2800 - bottom);
      for (let i = first; i < lobeCount; i++) lobes[i * 4 + 1] += lift;
      top += lift;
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

// src/scenery/sky-bake-setup.ts
function createSkySnapshots(ctx) {
  const { params, theta, omega, effectiveCloudBase, resolvedArchetype } = ctx;
  const compCache = /* @__PURE__ */ new Map();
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
    const thetaAt = index < LAYER_COUNT ? mod(theta[index] + omega[index] * lead, ctx.profile.layers[index].period) : 0;
    const rArch = resolvedArchetype();
    return {
      preset: params.preset,
      weather: params.weather,
      seed: params.seed,
      archetype: params.archetype,
      resolvedArchetype: rArch,
      seedOff: seedOffsetsFor(params.seed),
      traits: archetypeTraits(rArch, params.coverage, params.weather),
      sunW: ctx.sunW.slice(),
      coverage: params.coverage,
      base: effectiveCloudBase(),
      quality,
      scroll: mod((ctx.evo + lead) * RISE_SPEED, 8e3),
      theta: thetaAt
    };
  }
  return { compFor, makeSnap };
}
function createSkyBakeSetup(gl, ctx) {
  const rotAz = (v, a) => {
    const c = Math.cos(a), s = Math.sin(a);
    return [v[0] * c - v[2] * s, v[1], v[2] * c + v[0] * s];
  };
  function setCommon(prog, unit, snap, q, size) {
    const u = prog.u, P = PRESET_DATA[snap.preset] || PRESET_DATA.summer;
    const L = unit.spec;
    gl.useProgram(prog.program);
    if (u.uNoise) gl.uniform1i(u.uNoise, 0);
    if (u.uRes) gl.uniform2f(u.uRes, size?.w ?? unit.w, size?.h ?? unit.h);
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
      if (u.uPeriod) gl.uniform1f(u.uPeriod, L.period);
      if (u.uElRange) gl.uniform2f(u.uElRange, L.el[0], L.el[1]);
      if (u.uTexelRad) gl.uniform1f(u.uTexelRad, size?.texelRad ?? unit.texelRad);
    }
    return P;
  }
  function setupUnit(unit, snap, q, size) {
    const i = unit.index;
    const sOff = snap.seedOff;
    const tr = snap.traits;
    if (i === 1) {
      const prog = ctx.res.hero, u = prog.u;
      const P = setCommon(prog, unit, snap, q, size);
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
    } else if (i === 3) {
      const cfg = PUFF_LAYERS[i];
      const prog = ctx.res.puff, u = prog.u;
      const P = setCommon(prog, unit, snap, q, size);
      const pOff = sOff.puff3;
      const effCov = clamp(snap.coverage * cfg.cov * lerp(0.88, 1.3, tr.coalesce), 0, 1);
      if (u.uLocal) gl.uniform4f(u.uLocal, snap.base, P.puffRadius, P.aspect, effCov);
      if (u.uAlphaScale) gl.uniform1f(u.uAlphaScale, 1);
      if (u.uField) gl.uniform4f(u.uField, cfg.fs, cfg.seed[0] + pOff[0], cfg.seed[1] + pOff[1], cfg.slice);
      if (u.uSunW) gl.uniform3fv(u.uSunW, snap.sunW);
      if (u.uSculpt) gl.uniform1f(u.uSculpt, smoothstep(0.5, 0.95, snap.coverage));
    } else if (i === 0) {
      const prog = ctx.res.cirrus, u = prog.u;
      const P = setCommon(prog, unit, snap, q, size);
      if (u.uLocal) gl.uniform4f(u.uLocal, snap.base, P.puffRadius, P.aspect, snap.coverage);
      if (u.uAlphaScale) gl.uniform1f(u.uAlphaScale, lerp(0.58, 1.15, clamp(snap.coverage / 0.6, 0, 1)));
      if (u.uCirrus) gl.uniform4f(u.uCirrus, P.cirrus, 0.13, 0.71, 0);
    } else {
      const prog = ctx.res.shadow, u = prog.u;
      const P = setCommon(prog, unit, snap, q, size);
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
  function bakeStage(unit, count) {
    const stage = unit.stage;
    const n = Math.min(count, unit.totalTiles - stage.done);
    if (n <= 0) return 0;
    setupUnit(unit, stage.snap, stage.q);
    gl.bindFramebuffer(gl.FRAMEBUFFER, unit.S.fbo);
    gl.viewport(0, 0, unit.w, unit.h);
    gl.enable(gl.SCISSOR_TEST);
    let pixels2 = 0;
    const end = stage.done + n;
    for (let k = stage.done; k < end; ) {
      const column = k % unit.cols;
      const run = Math.min(end - k, unit.cols - column);
      const x = column * TILE_W, y = Math.floor(k / unit.cols) * TILE_H;
      const w = Math.min(run * TILE_W, unit.w - x), h = Math.min(TILE_H, unit.h - y);
      k += run;
      gl.scissor(x, y, w, h);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
      pixels2 += w * h;
    }
    gl.disable(gl.SCISSOR_TEST);
    stage.done += n;
    return pixels2;
  }
  return { setupUnit, bindNoise, bakeStage };
}

// src/scenery/sky-draw.ts
function createSkyDraw(gl, ctx) {
  function displayTexture(index, previous = false) {
    if (!ctx.res || ctx.contextDirty || ctx.disposed) return null;
    if (!ctx.ready) return index === SHADOW_UNIT ? ctx.res.fallbackShadow : ctx.res.fallbackLayer;
    const unit = ctx.res.units[index];
    if (!unit) return index === SHADOW_UNIT ? ctx.res.fallbackShadow : ctx.res.fallbackLayer;
    return previous ? unit.A.tex : unit.B.tex;
  }
  function bindSamplers(glArg, program, firstTextureUnit = 0, prevTextureUnit = firstTextureUnit + 5) {
    const g = glArg || gl;
    const prog = "program" in program ? program.program : program;
    const first = Math.max(0, Math.floor(finite(Number(firstTextureUnit), 0)));
    const prev = Math.max(0, Math.floor(finite(Number(prevTextureUnit), first + 5)));
    const end = Math.max(first + 5, prev + 4);
    if (!prog || !g || g.isContextLost()) return end;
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
    const previousIndices = [0, 1, 3, SHADOW_UNIT];
    for (let k = 0; k < previousIndices.length; k++) {
      g.activeTexture(g.TEXTURE0 + prev + k);
      g.bindTexture(g.TEXTURE_2D, displayTexture(previousIndices[k], true));
    }
    g.activeTexture(active);
    ["uCloudPrev0", "uCloudPrev1", "uCloudPrev3", "uCloudShadowPrev"].forEach((name, k) => {
      if (loc[name] != null) g.uniform1i(loc[name], prev + k);
    });
    if (loc.uCloudFade != null) {
      const fade = (index) => ctx.ready && !ctx.contextDirty ? ctx.res?.units[index]?.fade ?? 1 : 1;
      g.uniform4f(loc.uCloudFade, fade(0), fade(1), fade(3), fade(SHADOW_UNIT));
    }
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
    return end;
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
    const textures2 = info.layerTextures || [];
    const shifts = info.layerShifts || [];
    const progress = info.tileCount ? Math.min(1, (info.tilesDone || 0) / info.tileCount) : 0;
    for (let i = 0; i < Math.min(LAYER_COUNT, layout.layers.length); i++) {
      const tex = textures2[i];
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

// src/scenery/sky-fade.ts
function createSkyFrameClock() {
  let lastNow = null;
  let frameDt = 1 / 60;
  function frameDelta(dtSec, nowSec) {
    const n = Number(nowSec);
    let dt = Number(dtSec);
    if (!Number.isFinite(dt)) dt = Number.isFinite(n) && lastNow !== null ? n - lastNow : 1 / 60;
    if (Number.isFinite(n)) lastNow = n;
    dt = clamp(Number.isFinite(dt) ? dt : 0, 0, 0.25);
    if (dt > 0) frameDt += (clamp(dt, 1 / 144, 0.25) - frameDt) * 0.08;
    return dt;
  }
  return { frameDelta, get frameDt() {
    return frameDt;
  } };
}
function stageLead(unit, profile, mode, frameDt, burst) {
  const fade = burst ? BURST_FADE : MORPH_FADE[mode];
  const rate = profile.ambientTilesPerSec[mode === "slow" ? "slow" : "normal"];
  const bakeSec = burst ? Math.ceil(unit.totalTiles / profile.burstTiles) * frameDt : unit.totalTiles / Math.min(rate, profile.burstTiles / frameDt);
  const remainingFade = unit.fade < 1 ? (1 - unit.fade) * (burst ? Math.min(unit.fadeDur, BURST_FADE) : unit.fadeDur) : 0;
  return Math.max(bakeSec, remainingFade) + fade / 2;
}
function createSkyFade(ctx) {
  let ambientDebt = 0, rr = 0, morphCycleCount = 0;
  let reducedMotion = false;
  const morphOrder = () => ROUND_ROBIN.filter((i) => i !== 2 && ctx.profile.enabledMask[i]);
  const modeFade = () => MORPH_FADE[ctx.params.morphTickMode];
  function startStage(unit, burst) {
    if (burst && unit.fade < 1) unit.fadeDur = Math.min(unit.fadeDur, BURST_FADE);
    unit.pendingPromote = false;
    unit.pendingBurst = false;
    unit.pendingSnap = null;
    const lead = stageLead(unit, ctx.profile, ctx.params.morphTickMode, ctx.frameDt, burst);
    const q = QUALITY[ctx.params.quality] || QUALITY.balanced;
    unit.stage = { snap: ctx.makeSnap(unit.index, ctx.params.quality, lead), q, done: 0, burst, lead };
  }
  function promote(unit, snap = reducedMotion) {
    const oldA = unit.A;
    unit.A = unit.B;
    unit.B = unit.S;
    unit.S = oldA;
    unit.snap = unit.pendingSnap;
    unit.fadeDur = unit.pendingFadeDur;
    unit.fade = snap ? 1 : 0;
    unit.burstFade = !snap && unit.pendingBurst;
    unit.pendingBurst = false;
    unit.pendingPromote = false;
    unit.pendingSnap = null;
  }
  function finishStage(unit, dur) {
    if (unit.stage.burst && unit.fade < 1) unit.fadeDur = Math.min(unit.fadeDur, BURST_FADE);
    unit.pendingBurst = unit.stage.burst;
    unit.pendingSnap = unit.stage.snap;
    unit.pendingFadeDur = dur;
    unit.pendingPromote = true;
    unit.stage = null;
    if (unit.fade >= 1) promote(unit);
  }
  function scheduleChanges() {
    for (const unit of ctx.units) {
      if (!unit) continue;
      const ref = unit.stage?.snap ?? unit.pendingSnap ?? unit.snap;
      if (!ref || !ctx.differs(unit, ref)) continue;
      if (!unit.stage?.burst) startStage(unit, true);
    }
  }
  function hasChanges() {
    return ctx.units.some((unit) => {
      if (!unit) return false;
      const ref = unit.stage?.snap ?? unit.pendingSnap ?? unit.snap;
      return !!ref && ctx.differs(unit, ref);
    });
  }
  function runBakes(dt) {
    const profile = ctx.profile;
    if (reducedMotion || ctx.params.morphTickMode === "off") {
      for (const unit2 of ctx.units) if (unit2?.stage && !unit2.stage.burst) unit2.stage = null;
    }
    let budget = profile.burstTiles;
    let bursting = false;
    for (const index of BURST_ORDER) {
      const unit2 = ctx.units[index];
      if (!unit2 || !unit2.stage?.burst) continue;
      bursting = true;
      if (budget <= 0) continue;
      budget -= ctx.bakeStage(unit2, budget);
      if (unit2.stage.done >= unit2.totalTiles) finishStage(unit2, BURST_FADE);
    }
    if (bursting) {
      ambientDebt = Math.min(ambientDebt, profile.burstTiles);
      return;
    }
    const order = morphOrder(), mode = ctx.params.morphTickMode;
    if (reducedMotion || mode === "off" || !order.length) {
      ambientDebt = Math.min(ambientDebt, profile.burstTiles);
      return;
    }
    const unit = ctx.units[order[rr % order.length]];
    if (unit.pendingPromote) {
      ambientDebt = Math.min(ambientDebt, profile.burstTiles);
      return;
    }
    if (!unit.stage) startStage(unit, false);
    ambientDebt += profile.ambientTilesPerSec[mode === "slow" ? "slow" : "normal"] * dt;
    const count = Math.min(Math.floor(ambientDebt + 1e-9), profile.burstTiles);
    const consumed = ctx.bakeStage(unit, count);
    ambientDebt -= consumed;
    if (unit.stage.done >= unit.totalTiles) {
      finishStage(unit, modeFade());
      morphCycleCount++;
      rr = (rr + 1) % order.length;
      ambientDebt = Math.min(ambientDebt, profile.burstTiles);
    }
  }
  function updateFades(dt) {
    const snap = reducedMotion || dt <= 0;
    for (const unit of ctx.units) {
      if (!unit) continue;
      if (unit.fade < 1) unit.fade = snap ? 1 : Math.min(1, unit.fade + dt / unit.fadeDur);
      if (unit.fade >= 1) unit.burstFade = false;
      if (unit.fade >= 1 && unit.pendingPromote) promote(unit, snap);
    }
  }
  function setReducedMotion(enabled) {
    reducedMotion = enabled;
    if (enabled) {
      for (const unit of ctx.units) {
        if (!unit) continue;
        unit.fade = 1;
        if (unit.pendingPromote) promote(unit);
        if (unit.stage && !unit.stage.burst) unit.stage = null;
      }
    }
  }
  function reset() {
    ambientDebt = 0;
    rr = 0;
  }
  function isTransitioning() {
    return hasChanges() || ctx.units.some((unit) => unit && (unit.stage?.burst || unit.pendingPromote && unit.pendingBurst || unit.burstFade && unit.fade < 1));
  }
  return {
    startStage,
    scheduleChanges,
    runBakes,
    updateFades,
    setReducedMotion,
    isTransitioning,
    reset,
    get morphCycleCount() {
      return morphCycleCount;
    },
    get currentMorphUnit() {
      return morphOrder()[rr] ?? -1;
    }
  };
}

// src/scenery/sky-base.ts
var nowMs = () => performance.now();
function angleBetween(a, b) {
  return Math.acos(clamp(a[0] * b[0] + a[1] * b[1] + a[2] * b[2], -1, 1));
}
function createSkyBase(gl, options = {}, tasks = {}) {
  const profile = resolveSkyProfile(options.profile, options.tier ?? 1, options.enabledLayers);
  return assembleSkyBase(gl, options, profile, runInitSync(buildSkyResources(gl, profile, tasks, options.display), tasks));
}
async function createSkyBaseAsync(gl, options = {}, tasks = {}) {
  const profile = resolveSkyProfile(options.profile, options.tier ?? 1, options.enabledLayers);
  return assembleSkyBase(gl, options, profile, await runInitAsync(buildSkyResources(gl, profile, tasks, options.display), tasks));
}
function assembleSkyBase(gl, options, profile, initialResources) {
  let pendingPreviews = [];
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
  const frameClock = createSkyFrameClock();
  let activeBakeLayer = -1;
  let bakePxThisFrame = 0;
  let compositePxThisFrame = 0;
  let bakeMs = 0;
  const pxHistory = new Float64Array(STATS_WINDOW);
  let pxHead = 0, pxFilled = 0, pxSum = 0;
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
  function build2() {
    res = runInitSync(buildSkyResources(gl, profile, {}, options.display));
    contextDirty = false;
    cold = true;
    ready = false;
    pendingPreviews = [];
    fades.reset();
  }
  const num = (v) => v === null || v === void 0 || v === "" ? null : Number.isFinite(Number(v)) ? Number(v) : null;
  function updateWind() {
    const wa = params.windAngleDeg * DEG;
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
    const previousSeed = params.seed, previousArchetype = resolvedArchetype();
    const wasCompositionDirty = compositionDirty, wasPresetChanged = presetChanged;
    const { quality, morphTickMode, cloudsEnabled, precipEnabled, refAltitudeM } = params;
    Object.assign(params, defaults, { seed: userSeed, quality, morphTickMode, cloudsEnabled, precipEnabled, refAltitudeM });
    palette = null;
    lightning = 0;
    lightningAge = 99;
    todOverride = payload?.tod !== void 0;
    seasonOverride = payload?.season !== void 0;
    payload = payload ?? {};
    const src = payload.wmoCode != null ? wmoToWeatherState(payload.wmoCode, payload) : payload;
    const patch = {};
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
    const compositionChanged = params.seed !== previousSeed || resolvedArchetype() !== previousArchetype;
    compositionDirty = wasCompositionDirty || compositionChanged;
    presetChanged = wasPresetChanged || compositionChanged;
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
  function advanceClocks(dt) {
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
  const { compFor, makeSnap } = createSkySnapshots({
    params,
    theta,
    omega,
    get profile() {
      return profile;
    },
    get sunW() {
      return sunW;
    },
    get evo() {
      return evo;
    },
    effectiveCloudBase,
    resolvedArchetype
  });
  const bake = createSkyBakeSetup(gl, { get res() {
    return res;
  }, params, compFor });
  const { setupUnit, bindNoise } = bake;
  function bakeStage(unit, count) {
    const before = unit.stage.done;
    bakePxThisFrame += bake.bakeStage(unit, count);
    if (unit.stage.done > before) activeBakeLayer = unit.index;
    return unit.stage.done - before;
  }
  function previewUnit(unit) {
    const snap = makeSnap(unit.index, params.quality, 0);
    bakePxThisFrame += warmUpUnit(gl, unit, profile, snap, setupUnit);
    unit.snap = { ...snap, quality: "preview" };
    unit.fade = 1;
    unit.burstFade = false;
    unit.stage = null;
    unit.pendingBurst = false;
    unit.pendingPromote = false;
    unit.pendingSnap = null;
    fades.startStage(unit, true);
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
    if (snap.preset !== params.preset || snap.quality !== params.quality || snap.weather !== params.weather) return true;
    if (snap.seed !== params.seed || snap.resolvedArchetype !== resolvedArchetype()) return true;
    if (Math.abs(snap.coverage - params.coverage) > 0.02) return true;
    if (Math.abs(snap.base - effectiveCloudBase()) > 25) return true;
    return unit.index !== 0 && angleBetween(snap.sunW, sunW) > SUN_REBAKE_RAD;
  }
  const fades = createSkyFade({
    get profile() {
      return profile;
    },
    get units() {
      return res?.units ?? [];
    },
    params,
    get frameDt() {
      return frameClock.frameDt;
    },
    makeSnap,
    differs,
    bakeStage
  });
  function setTier(tier) {
    if (disposed) return;
    const next = resolveSkyProfile(options.profile, tier, options.enabledLayers);
    if (next.tier === profile.tier) return;
    if (res && !contextDirty && !gl.isContextLost()) {
      const saved = saveGL(gl);
      const doomed = new Set(res.targets.map((t) => t.tex));
      try {
        gl.activeTexture(gl.TEXTURE0);
        reallocateUnitTargets(gl, res, next);
        dropDeletedTextureBindings(saved, doomed);
      } finally {
        restoreGL(gl, saved);
      }
    }
    profile = next;
    cold = true;
    ready = false;
    pendingPreviews = [];
    fades.reset();
    updateWind();
    stepBake(0, Number.NaN);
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
        build2();
      } catch (error) {
        if (gl.isContextLost()) {
          contextDirty = true;
          return;
        }
        throw error;
      }
    }
    const dt = frameClock.frameDelta(dtSec, nowSec);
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
        fades.updateFades(dt);
        fades.scheduleChanges();
        fades.runBakes(dt);
      }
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
    get profile() {
      return profile;
    },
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
    return !disposed && (cold || presetChanged || compositionDirty || pendingPreviews.length > 0 || fades.isTransitioning() || styleWeights.some((weight, i) => Math.abs(weight - targetStyleWeights[i]) > 1e-4));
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
    const unit = res ? res.units[activeBakeLayer >= 0 ? activeBakeLayer : fades.currentMorphUnit] : null;
    const warming = cold || presetChanged || compositionDirty || !!res && res.units.some((u) => u?.stage?.burst);
    return {
      layerTextures: [0, 1, 2, 3].map((i) => displayTexture(i)),
      shadowTexture: displayTexture(SHADOW_UNIT),
      layerShifts: [0, 1, 2, 3].map(layerShift),
      activeBakeLayer,
      tilesDone: unit && unit.stage ? unit.stage.done : 0,
      tileCount: unit ? unit.totalTiles : 0,
      bakePxThisFrame,
      avgBakePxPerFrame: pxFilled ? pxSum / pxFilled : 0,
      isWarmingUp: warming,
      morphCycleCount: fades.morphCycleCount,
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
    setTier,
    setReducedMotion: fades.setReducedMotion,
    setParams,
    applyWeatherState: applyWeatherState2,
    setSeed,
    randomizeSeed,
    stepBake,
    bindSamplers,
    // Read-only access to the existing bake volume for shared pack samplers.
    getPackNoiseTexture: () => !disposed && !contextDirty && res ? res.noise : null,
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

// src/scenery/ground-meadow-terrain.ts
var MEADOW_EYE_HEIGHT = 2.18;
var GRASS_COUNTS = Object.freeze({
  lite: 12e3,
  balanced: 14200,
  high: 4e4
});
var RIBBON_COUNTS = Object.freeze({
  lite: 4e3,
  balanced: 4600,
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
      const slope = 1 - smax(1 - dd / 225, 0, 0.035);
      const grade = lerp(
        Math.pow(smoothstep(0, 225, dd), 1.42),
        slope * (1 + 0.16 * (1 - slope)),
        frontMask * smoothstep(18, 76, dd)
      );
      const meadowRise = 2.4 * smoothstep(0, 18, dd) + 23 * grade * (0.42 + 0.58 * frontMask) + 64 * (1 - Math.exp(-Math.max(dd - 190, 0) / 680)) * (1 - 0.72 * frontMask);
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
  const NA = 448;
  const extent = 100 * DEG;
  const ridge = new Float32Array(NA + 1);
  const eyeY = hf.H(0, 0) + MEADOW_EYE_HEIGHT;
  const th = new Float64Array(NA + 1);
  const sn = new Float64Array(NA + 1);
  const cs = new Float64Array(NA + 1);
  for (let j = 0; j <= NA; j++) {
    const u = j / NA * 2 - 1;
    th[j] = extent * u;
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
      if (r > 820) ridge[j] = Math.max(ridge[j], (h + eyeY) / r);
    }
    if (i % 8 === 7 || i === NR - 1) yield "meadow terrain heights";
  }
  const nor = new Float32Array(nv * 3);
  const ao = new Float32Array(nv);
  for (let i = 0; i < NR; i++) {
    const i0 = Math.max(0, i - 1), i1 = Math.min(NR - 1, i + 1);
    const ia = Math.max(0, i - 2), ib = Math.min(NR - 1, i + 2);
    for (let j = 0; j < NC; j++) {
      const jm = Math.max(0, j - 1);
      const jp = Math.min(NA, j + 1);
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
      const ja = Math.max(0, j - 2), jb = Math.min(NA, j + 2);
      const dth = th[jb] - th[ja];
      const sp = Math.max(radii[ib] - radii[ia], radii[i] * dth) * 0.5;
      const avg = (hgt[ia * NC + j] + hgt[ib * NC + j] + hgt[i * NC + ja] + hgt[i * NC + jb]) * 0.25;
      ao[o] = clamp(1 - (avg - hgt[o]) / Math.max(sp, 0.6) * 1.45, 0.36, 1);
    }
    if (i % 16 === 15 || i === NR - 1) yield "meadow terrain normals";
  }
  const idx = new Uint32Array((NR - 1) * NA * 6);
  let k = 0;
  for (let j = 0; j < NA; j++) {
    for (let i = 0; i < NR - 1; i++) {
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
  return {
    vao,
    count: idx.length,
    buffers: [vboPos, vboNor, vboAO, ibo],
    skyline: { ridge, sn, cs },
    visibleRange(camera) {
      const { pitch, yaw } = camera;
      const half = Math.atan2(camera.tanHalfX, Math.cos(pitch) - Math.abs(Math.sin(pitch)) * camera.tanHalfY);
      const first = clamp(Math.floor((yaw - half + extent) * NA / (2 * extent)) - 1, 0, NA);
      const last = clamp(Math.ceil((yaw + half + extent) * NA / (2 * extent)) + 1, first, NA);
      const stride = (NR - 1) * 6;
      return { count: (last - first) * stride, offset: first * stride * Uint32Array.BYTES_PER_ELEMENT };
    }
  };
}
function buildBladeTemplate(gl, bladeCount) {
  const verts = [];
  const subs = [];
  const indices = [];
  const tall = [[0, 0], [0.34, 0.08], [0.68, 0.24]];
  const short = [[0, 0], [0.58, 0.18]];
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
    for (const [height, bend] of b === 0 ? tall : short) {
      const i = verts.length / 4;
      const plume = 1.5 * Math.sin(clamp((height - 0.62) / 0.38, 0, 1) * Math.PI);
      const taper = bladeCount === 1 ? lerp(1 - 0.65 * height, plume, smoothstep(0.62, 0.72, height)) : (1 - height) ** 0.74;
      verts.push(-0.5 * taper, height, bend * bendSign, subYaw, 0.5 * taper, height, bend * bendSign, subYaw);
      subs.push(subH, subOff, subH, subOff);
      if (i > baseV) indices.push(i - 2, i - 1, i, i - 1, i + 1, i);
    }
    const tip = verts.length / 4;
    verts.push(0, 1, 0.44 * bendSign, subYaw);
    subs.push(subH, subOff);
    indices.push(tip - 2, tip - 1, tip);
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
  function fillBatch(count) {
    const posData = new Float32Array(count * 4);
    const metaData = new Float32Array(count * 4);
    let placed = 0;
    for (let i = 0; i < count; ++i) {
      const uR = (i + rng()) / count;
      const r = 5.8 + 102.2 * uR / (1 + 5 * (1 - uR));
      const uA = rng() * 2 - 1;
      const az = (0.45 * uA + 0.55 * uA ** 9) * 90 * DEG;
      const x = r * Math.sin(az);
      const z = -r * Math.cos(az);
      const y = hf.H(x, z);
      if (y < 1.1) continue;
      const n = hf.normalAt(x, z, 0.5);
      if (n[1] < 0.7) continue;
      const seed = rng();
      const yaw = rng() * TAU;
      const hScale = (0.32 + rng() * 0.36) * (1 + 0.3 * smoothstep(13, 42, r));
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
  const mainBatch = fillBatch(mainCount);
  const accentBatch = fillBatch(accentCount);
  return {
    main: makeInstVao(mainTpl, mainBatch),
    accent: makeInstVao(accentTpl, accentBatch),
    totalInstances: mainBatch.count + accentBatch.count
  };
}
function buildMeadowRibbonTemplate(gl) {
  const segs = 6;
  const verts = [];
  const indices = [];
  const peakRaw = [0.67, 0.95, 0.84, 1.08, 0.89, 0.62];
  const valleyRaw = [0, 0.18, 0.24, 0.3, 0.22, 0.18, 0];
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
  const nearSlopeTarget = Math.floor(totalCount * 0.53);
  const shoreReedTarget = Math.floor(totalCount * 0.18);
  const farShoreTarget = totalCount - nearSlopeTarget - shoreReedTarget;
  let placed = 0;
  let attempts = 0;
  let zonePlaced = 0;
  while (zonePlaced < nearSlopeTarget && attempts < nearSlopeTarget * 8) {
    attempts++;
    const uR = rng();
    const r = 22 + Math.pow(uR, 0.77) * 234;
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
    const w = lerp(1.31, 3.3, tDist) * (0.76 + rng() * 0.52);
    const h = lerp(0.43, 0.78, tDist) * (0.76 + rng() * 0.52);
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
    const x = (rng() * 2 - 1) * 565;
    const z = -375 - Math.pow(rng(), 0.75) * 600;
    const s = hf.lakeS(x, z);
    if (s < 1.004 || s > 1.24) continue;
    const grove = fbm2D(nzShore, x * 0.017, z * 0.021, 2);
    const fringe = grove < -0.23 || s - 1 > 0.12 + grove * 0.27;
    if (fringe && s > 1.047) continue;
    const y = hf.H(x, z);
    if (y < 0.12 || y > 58) continue;
    const n = hf.normalAt(x, z, 1.4);
    if (n[1] < 0.6) continue;
    const stand = smoothstep(-0.23, 0.56, grove);
    const w = (fringe ? 10 : lerp(8, 16, stand)) * (0.7 + rng() * 0.6);
    const h = (fringe ? 2.8 : lerp(5, 17, stand)) * (0.6 + rng() * 0.75);
    const o = placed * 4;
    posData[o] = x;
    posData[o + 1] = y;
    posData[o + 2] = z;
    posData[o + 3] = rng();
    metaData[o] = n[0];
    metaData[o + 1] = n[2];
    metaData[o + 2] = w;
    metaData[o + 3] = h;
    kindData[placed] = fringe ? 0 : 2;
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
function buildLakeMesh(gl, skyline) {
  const { ridge, sn, cs } = skyline;
  const first = Math.floor(ridge.length * 0.14);
  const last = ridge.length - 1 - first;
  const pos = new Float32Array((last - first + 1) * 6);
  const idx = new Uint16Array((last - first) * 6);
  for (let j = first; j <= last; j++) {
    const i = j - first;
    pos.set([160 * sn[j], -160 * cs[j], ridge[j], 980 * sn[j], -980 * cs[j], ridge[j]], i * 6);
    const a = 2 * i;
    if (j < last) idx.set([a, a + 1, a + 2, a + 2, a + 1, a + 3], i * 6);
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

// src/scenery/ground-meadow-shaders.ts
var MEADOW_WIND = `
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
var MEADOW_COMMON_GLSL = `
${GALLERY_LIGHT}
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
  float hw = 245.0 + 95.0 * smoothstep(230.0, 520.0, -p.y) - 55.0 * smoothstep(640.0, 840.0, -p.y)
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
  float pDry = smoothstep(0.61, 0.79, pMacro * 0.72 + pMid * 0.28);
  vec3 deepHollow = vec3(0.019, 0.060, 0.037);
  vec3 highlandGreen = vec3(0.044, 0.124, 0.058);
  vec3 sunlitOlive = vec3(0.113, 0.170, 0.063);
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
${MEADOW_WIND}
// Keep the outer ripple inside its cell, so a single lookup suffices.
vec2 rainRipple(vec2 p, float t) {
  vec2 cell = floor(p);
  vec2 seed = vec2(mHash(cell), mHash(cell + 17.0));
  float phase = fract(t * (1.25 + 0.75 * seed.x) + seed.y);
  vec2 delta = fract(p) - 0.5 - (seed - 0.5) * 0.24;
  float d = length(delta);
  float ring = d - phase * 0.34;
  float env = (1.0 - phase) * smoothstep(0.0, 0.13, phase) * (1.0 - smoothstep(0.30, 0.38, d));
  return (delta / max(d, 0.015)) * (cos(ring * 36.0) * exp(-ring * ring * 122.0) * env);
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

float meadowFibres(vec2 field, float footprint, float nearGrass) {
  // Group the strands into soft fans. Fade each octave as its cells
  // shrink below one pixel. Only the lighting moves with the wind.
  float fan = mVnoise(field * vec2(116.0, 63.0)) - 0.5;
  field.x += 0.0036 * fan - 0.14 * field.y;
  float tuft = mVnoise(field * vec2(455.0, 168.0)) - 0.5;
  float fibre = mVnoise(field * vec2(958.0, 452.0) + 0.56 * tuft) - 0.5;
  float fine = 1.0 - smoothstep(0.55, 1.25, 958.0 * footprint);
  float medium = 1.0 - smoothstep(0.55, 1.25, 455.0 * footprint);
  return 0.13 * fan + (0.24 + 0.15 * nearGrass) * medium * tuft + 0.64 * fine * fibre;
}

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
  float wet = uWeatherEnv.x;
  float winter = uWeatherEnv.y;
  float night = uAtmosphereExt.z;
  float storm = uAtmosphereExt.y;

  // Slanted strata and gullies in metres. Use the same erosion field for
  // the snow boundary, the cliff normals and the shadowed rock faces.
  vec2 face = vec2(p.x + p.z * 0.39 + p.y * 0.46, p.y - p.z * 0.23);
  // Skip six octaves under the meadow. Derivatives below stay outside
  // this branch so neighbouring fragments agree along the timberline.
  float erosion = 0.5, seam = 0.5;
  if (p.y > 110.0) {
    erosion = mFbm2(face * vec2(0.021, 0.009));
    seam = mFbm2Lo(face * vec2(0.095, 0.031) + erosion * 4.0);
  }
  float mass = mFbm2Lo(p.xz * 0.003);
  float crag = smoothstep(110.0, 315.0, p.y);
  float relief = (erosion * 13.0 + seam * 2.3) * crag;
  vec3 n = bumpN(ng, p, relief);
  float line = mix(445.0, 95.0, winter) + 240.0 * (mass - 0.5) + 190.0 * (erosion - 0.5);
  float hold = smoothstep(0.45, 0.90, n.y + 0.34 * (1.0 - vAO) + (seam - 0.5) * 0.64);
  float snow = smoothstep(line - 74.0, line + 90.0, p.y) * hold;
  vec3 alb = mix(vec3(0.046, 0.060, 0.092), vec3(0.204, 0.199, 0.191), erosion * 0.76 + seam * 0.24);
  alb *= 0.65 + 0.64 * seam;
  // Use angular coordinates about the fixed gallery eye. At grazing
  // angles a metre of ground can project to a fraction of a pixel, while
  // the upright fibres above it are still several pixels tall. The field
  // stays anchored to the valley through camera pan and resize.
  vec3 ray = (p - uCamPos) / dist;
  vec2 field = vec2(2.0 * ray.x / max(1.0 - ray.z, 0.5), ray.y);
  vec2 pixel = fwidth(field);
  float footprint = max(pixel.x, pixel.y);
  float groundSpan = length(fwidth(p.xz));
  float pasture = (1.0 - crag) * smoothstep(0.5, 0.83, ng.y);
  float nap = 0.0;
  float nearGrass = 1.0 - smoothstep(20.0, 205.0, dist);
  if (pasture > 0.0) {
    float broad = mFbm2Lo(p.xz * 0.008 + 3.7);
    float patchTone = (mVnoise(p.xz * vec2(0.102, 0.204)) - 0.5) * (1.0 - smoothstep(2.0, 6.0, groundSpan));
    float gust = 0.0;
    nap = meadowFibres(field, footprint, nearGrass);
    vec3 hillside = mix(vec3(0.013, 0.059, 0.043), vec3(0.104, 0.166, 0.071),
                        smoothstep(0.15, 0.84, broad + 0.24 * (mass - 0.5)));
    if (nearGrass > 0.0) {
      gust = (meadowWindWave(p.xz, uWindVec) - 0.5) * nearGrass * (1.0 - smoothstep(4.0, 16.0, groundSpan));
      vec3 blades = mix(vec3(0.018, 0.064, 0.035), vec3(0.069, 0.139, 0.052), 0.5 + patchTone);
      hillside = mix(hillside, blades * (0.46 + 0.32 * smoothstep(12.0, 147.0, dist)), nearGrass);
    }
    nap *= (0.44 + 0.60 * nearGrass) * (1.0 + 0.32 * gust);
    hillside *= 0.94 + 0.34 * patchTone + 0.13 * mass + 0.22 * gust;
    hillside = applySeasonMeadow(hillside, p.xz, 0.35);
    float bank = smoothstep(0.04, 1.42, p.y + 0.55 * patchTone + 0.62 * nap);
    alb = mix(alb, hillside * mix(0.54, 1.0, bank), pasture);
    float drift = smoothstep(0.52 - winter * 0.45, 0.82 - winter * 0.56, broad + 0.15 * patchTone);
    snow = max(snow, winter * drift * pasture) * (1.0 - 0.61 * nearGrass);
  }

  alb = mix(alb * (1.0 - 0.32 * wet), vec3(0.73, 0.81, 0.94), snow);
  float sh = sampleCloudShadow(p.xz);
  float key = max(dot(n, uSunDir), 0.0);
  float ao = vAO * (0.52 + 0.48 * n.y);
  float lowSun = 1.0 - smoothstep(0.16, 0.45, uSunDir.y);
  float valley = 1.0 - smoothstep(65.0, 550.0, p.y);
  // Cool open shade below the sun line. The highest snow catches the last
  // direct light, even when the saddle is already in shadow.
  float shelter = 1.0 - valley * lowSun * 0.69;
  vec3 fill = mix(uAmbientColor, vec3(0.20, 0.26, 0.49), lowSun * 0.52 * (1.0 - night));
  vec3 col = alb * (fill * (0.31 + 0.52 * ao) + uSunColor * (0.49 * key * sh * shelter));
  col += uSunColor * (0.026 * snow * crag * sh * smoothstep(0.15, 0.84, n.y));
  col += uAmbientColor * (0.034 * wet * (1.0 - snow) * smoothstep(10.0, 120.0, dist));
  // Soft root shadow and a translucent, warm comb of backlit tips.
  // Snow buries most of the pile, but preserves the relief underneath.
  float grazing = 1.0 - abs(dot(ng, ray));
  float velvet = pasture * (1.0 - 0.42 * snow);
  col *= 1.0 + velvet * nap;
  float back = max(dot(ray, uSunDir), 0.0);
  float through = (0.38 + 0.62 * back * back * back) * nearGrass;
  float tips = max(nap + 0.04, 0.0) * 0.105 * shelter
             + through * max(0.0, 0.031 + 0.034 * lowSun + 0.14 * nap);
  col += uSunColor * vec3(0.21, 0.30, 0.095) * uSeasonTint.rgb * sh
       * (velvet * grazing * tips * (1.0 - snow));
  col += vec3(0.55, 0.68, 0.96) * uWeatherEnv.w * alb;
  col *= mix(vec3(1.0), vec3(0.55, 0.75, 1.06), night);

  // Thin, broken inversion layer. Leave the upper rock facets clear.
  float mist = smoothstep(570.0, 2050.0, dist) * exp(-max(p.y, 0.0) * 0.0055);
  mist *= (0.09 + 0.12 * storm + 0.06 * lowSun) * (0.57 + mass);
  col = mix(col, uGroundFog.rgb, mist);
  vec3 air = applyAerialPerspective(col, p, uCamPos);
  col = mix(air, col, (0.09 + 0.27 * crag) * (1.0 - uAtmosphereExt.x));
  oFrag = vec4(galleryGrade(col), 1.0);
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
flat out vec3 vTerrainN;
out float vH;
flat out float vSeed;
flat out float vGust;
flat out float vPatchTone;

${GALLERY_NOISE}
${MEADOW_WIND}

void main() {
  vec3 root = aInstPos.xyz;
  float seed = aInstPos.w;
  vec3 toCam = uCamPos - root;
  float dist = length(toCam);

  // Taper whole tufts into the fine pasture, staggering the last tips.
  float fadeEnd = mix(53.0, 108.0, fract(seed * 17.31));
  float farSink = 1.0 - smoothstep(15.0, fadeEnd, dist);
  float widthBoost = (1.10 + 1.72 * smoothstep(12.0, 51.0, dist)) * sqrt(farSink);
  float h = aVert.y;
  float side = sign(aVert.x);

  float baseH = aInstMeta.w * aSub.x * (uKind > 0.5 ? 1.36 : 1.0) * farSink;
  float baseW = (uKind > 0.5 ? 0.025 : 0.048) * (0.84 + 0.34 * fract(seed * 7.13)) * widthBoost;

  // Cylindrical-twist + subtle view-facing yaw bias (~34%) so blades never collapse paper-thin edge-on.
  float rawYaw = aInstMeta.z + aVert.w;
  vec2 axis = vec2(sin(rawYaw), cos(rawYaw));
  vec2 facing = normalize(toCam.xz);
  axis *= dot(axis, facing) < 0.0 ? -1.0 : 1.0;
  vec2 dir = normalize(mix(axis, facing, 0.34));
  vec3 right = vec3(dir.y, 0.0, -dir.x);
  vec3 fwd = vec3(dir.x, 0.0, dir.y);

  // Dual-frequency wind driven directly by sky-base.js uWindVec.
  float spd = uWindVec.z;
  float t = uWindVec.w;
  vec2 wDir = spd > 0.05 ? uWindVec.xy / spd : vec2(0.85, -0.52);
  vec2 wPerp = vec2(-wDir.y, wDir.x);
  float along = dot(root.xz, wDir);
  float gust = meadowWindWave(root.xz, uWindVec);

  float flutter = sin(t * (2.6 + spd * 0.28) + seed * 43.0 + along * 0.85) * 0.55
                + sin(t * (4.7 + spd * 0.35) + seed * 19.3) * 0.45;
  float bendStrength = (0.04 + clamp(spd / 16.0, 0.0, 1.15) * 0.52) * (uKind > 0.5 ? 1.28 : 1.0);
  float leanAmt = (0.14 + 0.86 * gust) * bendStrength + flutter * (0.025 + 0.045 * clamp(spd / 14.0, 0.0, 1.0));
  float h2 = h * h;

  float naturalArc = aVert.z * (0.75 + 0.5 * fract(seed * 3.7)) * baseH * h2;
  vec2 windDisp = wDir * (leanAmt * baseH * h2) + wPerp * (flutter * 0.035 * baseH * h2);
  float droop = (length(windDisp) + abs(naturalArc)) * 0.28 * h;

  vec3 localPos = right * (aVert.x * baseW + aSub.y * 0.036)
                + fwd * naturalArc
                + vec3(windDisp.x, baseH * h - droop - 0.035, windDisp.y);
  vec3 worldPos = root + localPos;

  vec3 tN = vec3(aInstMeta.x, sqrt(max(1.0 - aInstMeta.x * aInstMeta.x - aInstMeta.y * aInstMeta.y, 0.05)), aInstMeta.y);
  vec3 bladeN = normalize(fwd * 0.52 + right * (side * 0.68) + vec3(0.0, 0.56 + 0.34 * h, 0.0));

  vWorld = worldPos;
  vNormal = bladeN;
  vTerrainN = tN;
  vH = h;
  vSeed = seed;
  vGust = gust;
  // Colour belongs to the root, so it stays still as the tips sway.
  vPatchTone = mVnoise(root.xz * 0.43);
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
flat in vec3 vTerrainN;
in float vH;
flat in float vSeed;
flat in float vGust;
flat in float vPatchTone;
uniform float uKind;
out vec4 oFrag;

void main() {
  // ZERO discard: 100% opaque hardware Early-Z geometry.
  vec3 V = normalize(uCamPos - vWorld);
  vec3 bN = normalize(vNormal);
  if (!gl_FrontFacing) bN = -bN;
  // Blend 65% terrain normal into blade normal so seams with rolling terrain vanish.
  vec3 n = normalize(mix(bN, vTerrainN, 0.65));

  // Root-to-tip AO (soft earthy shading at base, luminous tips).
  float ao = mix(0.47, 0.89, vH * vH);
  vec3 basePatch = mix(vec3(0.016, 0.054, 0.032), vec3(0.065, 0.13, 0.049), vPatchTone);
  float bladeVar = 0.84 + 0.34 * fract(vSeed * 13.71);
  vec3 tipTint = mix(vec3(0.085, 0.19, 0.079), vec3(0.21, 0.22, 0.089), fract(vSeed * 5.31));
  vec3 alb = mix(basePatch * 0.72, mix(basePatch * 1.24, tipTint, 0.40), smoothstep(0.15, 0.95, vH)) * bladeVar;

  if (uKind > 0.5) {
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
  float frostMask = snowCov * mix(0.42, 1.0, smoothstep(0.01, 0.56, vH + (fract(vSeed * 19.3) - 0.5) * 0.35));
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
  vec3 sssCol = (uKind > 0.5 ? vec3(0.58, 0.42, 0.14) : vec3(0.21, 0.30, 0.095) * uSeasonTint.rgb) * uSunColor * sssWeight * cloudSh * 0.21;

  float windSheen = (vGust - 0.45) * clamp(uWindVec.z / 14.0, 0.12, 1.0) * vH * 0.24;
  float tipSpec = pow(clamp(dot(reflect(-uSunDir, bN), V), 0.0, 1.0), 14.0) * vH * 0.037 * cloudSh;
  float wetSpec = pow(1.0 - clamp(dot(bN, V), 0.0, 1.0), 2.8) * dryWet * vH * 0.48;

  vec3 skyAmb = mix(uAmbientColor * 0.46, uAmbientColor * 1.05, 0.5 + 0.5 * n.y);
  vec3 col = alb * (uSunColor * (mix(ndl, wrapDiff, 0.45) * cloudSh * 0.46) + skyAmb * 0.78) * ao;
  col += sssCol * ao;
  col += alb * uSunColor * max(windSheen, 0.0) * cloudSh * 0.32;
  col += uSunColor * tipSpec + uAmbientColor * wetSpec * ao;
  if (lightning > 0.001) {
    col += alb * vec3(0.52, 0.64, 0.92) * (lightning * 0.45 * ao);
  }

  // Keep the foreground quiet below the dock.
  col *= mix(vec3(0.68, 0.82, 0.89), vec3(0.31, 0.59, 0.86), uAtmosphereExt.z);
  col = mix(col, uGroundFog.rgb, uAtmosphereExt.x * smoothstep(4.0, 64.0, length(vWorld - uCamPos)) * 0.08);
  oFrag = vec4(galleryGrade(col), 1.0);
}`;

// src/scenery/ground-meadow-shaders-extra.ts
var RIBBON_VS = `#version 300 es
precision highp float;

layout(location = 0) in vec4 aVert;     // x: local X (-0.5..0.5), y: height (0..1.08), z: arch Z, w: peak phase (0..1)
layout(location = 1) in vec4 aInstPos;  // xyz: world root position, w: seed (0..1)
layout(location = 2) in vec4 aInstMeta; // x: terrain N.x, y: terrain N.z, z: width (m), w: height (m)
layout(location = 3) in float aInstKind;// 0.0: hillside meadow, 1.0: lakeside reed/sedge, 2.0: distant evergreens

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

${GALLERY_NOISE}
${MEADOW_WIND}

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

  // Narrow peaks overlap the last blades, then blend into the bank.
  float width = aInstMeta.z * mix(0.41, 1.0, smoothstep(50.0, 200.0, dist));
  float height = aInstMeta.w;
  if (aInstKind < 0.5) {
    width *= mix(0.89, 0.56, smoothstep(85.0, 225.0, dist));
    height *= smoothstep(14.0, 38.0, dist) * (1.79 - 0.97 * smoothstep(93.0, 251.0, dist));
  }
  float variation = mHash(vec2(seed * 4096.0, aVert.w * 36.0));
  float h = aVert.y * (0.51 + 0.72 * variation);
  float hNorm = clamp(h, 0.0, 1.0);
  float h2 = hNorm * hNorm;

  // Dual-wave wind driven by sky-base uWindVec + per-peak ripple along the serrated top edge.
  float spd = uWindVec.z;
  float t = uWindVec.w;
  vec2 wDir = spd > 0.05 ? uWindVec.xy / spd : vec2(0.85, -0.52);
  vec2 wPerp = vec2(-wDir.y, wDir.x);
  float gust = meadowWindWave(root.xz, uWindVec);

  float peakWave = sin(t * (2.2 + spd * 0.22) + seed * 37.0 + aVert.w * 7.5) * 0.65
                 + sin(t * (3.9 + spd * 0.30) + aVert.w * 13.0) * 0.35;
  float bendGain = (0.06 + clamp(spd / 16.0, 0.0, 1.1) * 0.44) * (aInstKind > 0.5 && aInstKind < 1.5 ? 1.20 : 1.0);
  float lean = (0.15 + 0.85 * gust) * bendGain + peakWave * (0.03 + 0.04 * clamp(spd / 14.0, 0.0, 1.0));
  vec2 windDisp = wDir * (lean * height * h2) + wPerp * (peakWave * 0.04 * height * h2);

  if (aInstKind > 1.5) windDisp *= 0.035;
  float xWorld = (aVert.x + (variation - 0.5) * 0.067) * width;
  float archWorld = aVert.z * min(width * 0.22, 0.85);
  // Break the common horizontal base of neighbouring peaks. Vary
  // burial per root as well as per peak so the tufts taper into snow.
  float burial = aInstKind < 0.5 ? 0.20 + 0.17 * variation + 0.11 * seed : 0.22;
  float sinkBase = -burial * max(height, 0.4);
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

  // Attenuate the internal ribs as their period approaches a pixel.
  float phase = vU * 56.0 + vSeed * 29.0 + vH * 2.6;
  float ribWeight = 1.0 - smoothstep(1.3, 3.1, fwidth(phase));
  if (vKind > 1.5) {
    // Distant evergreens share the sedge mesh. Keep their wind response
    // small and pick up rim light only on the exposed crowns.
    float light = smoothstep(0.15, 1.0, vH) * (0.45 + 0.55 * vSeed);
    vec3 green = mix(vec3(0.012, 0.041, 0.038), vec3(0.045, 0.094, 0.052), light);
    vec3 needles = mix(green, vec3(0.59, 0.70, 0.79), uWeatherEnv.y * (0.20 + 0.72 * light));
    float key = (0.09 + 0.24 * light) * sampleCloudShadow(vWorld.xz) * smoothstep(0.04, 0.45, uSunDir.y);
    vec3 trees = needles * (uAmbientColor * 0.77 + uSunColor * key);
    trees += needles * vec3(0.55, 0.68, 0.96) * uWeatherEnv.w;
    oFrag = vec4(galleryGrade(applyAerialPerspective(trees, vWorld, uCamPos)), 1.0);
    return;
  }

  float bladeRib = 0.5 + 0.5 * sin(phase) * ribWeight;
  float clumpVar = 0.90 + 0.20 * fract(vSeed * 11.37);
  float ao = mix(0.74, 1.0, pow(clamp(vH, 0.0, 1.0), 1.15)) * (0.91 + 0.16 * bladeRib);

  vec3 basePatch = meadowPatchColor(vWorld.xz);
  vec3 canopyTip = vec3(0.168, 0.192, 0.056);
  vec3 groundMatch = mix(basePatch * 0.96, canopyTip * 0.88, 0.16);
  vec3 tipTint = mix(vec3(0.175, 0.218, 0.058), vec3(0.255, 0.215, 0.068), fract(vSeed * 6.73));
  vec3 alb = mix(groundMatch * 0.98, mix(basePatch * 1.16, tipTint, 0.34), smoothstep(0.14, 0.94, vH)) * clumpVar;

  if (vKind > 0.5) {
    // Lakeside reed / sedge clusters: lush deep emerald-olive stalks with warm golden-ochre plumes hugging the water bank.
    vec3 sedgeBase = mix(groundMatch * 0.85, vec3(0.036, 0.082, 0.034), 0.65);
    vec3 sedgeTip = mix(vec3(0.21, 0.20, 0.068), vec3(0.32, 0.25, 0.085), fract(vSeed * 9.1));
    alb = mix(sedgeBase, sedgeTip, smoothstep(0.20, 0.90, vH)) * clumpVar;
  }
  alb = applySeasonMeadow(alb, vWorld.xz, vH);

  float wetness = uWeatherEnv.x;
  float snowCov = uWeatherEnv.y;
  float lightning = uWeatherEnv.w;

  // Match terrain snowdrift + upper-tip frost dusting so mid-field ribbons melt seamlessly into snowy hillsides.
  float driftNoise = snowCov > 0.0 ? mFbm2Lo(vWorld.xz * 0.016 + vec2(5.1, -3.4)) : 0.0;
  float frostMask = snowCov * (0.65 + 0.20 * smoothstep(0.15, 0.81, vH) + 0.15 * driftNoise);
  alb = mix(alb, vec3(0.76, 0.82, 0.89), frostMask * 0.86);
  float dryWet = wetness * (1.0 - frostMask);
  alb *= mix(1.0, 0.70, dryWet * 0.80);

  float cloudSh = sampleCloudShadow(vWorld.xz);
  float ndl = max(dot(n, uSunDir), 0.0);
  float wrapDiff = clamp((dot(n, uSunDir) + 0.36) / 1.36, 0.0, 1.0);

  float backView = pow(clamp(dot(-V, uSunDir), 0.0, 1.0), 2.8);
  float sssWeight = pow(clamp(vH, 0.0, 1.0), 1.35) * (0.36 + 0.64 * backView) * (1.0 - frostMask * 0.85);
  vec3 sssTint = ((vKind > 0.5) ? vec3(0.42, 0.36, 0.11) : vec3(0.28, 0.34, 0.072)) * uSeasonTint.rgb;
  vec3 sssCol = sssTint * uSunColor * sssWeight * cloudSh * 0.068;

  float windSheen = (vGust - 0.44) * clamp(uWindVec.z / 14.0, 0.15, 1.0) * vH * 0.28 * (1.0 - frostMask * 0.7);
  float wetSheen = pow(1.0 - clamp(dot(n, V), 0.0, 1.0), 3.0) * dryWet * 0.12;
  vec3 skyAmb = mix(uAmbientColor * 0.46, uAmbientColor * 1.05, 0.5 + 0.5 * n.y);
  vec3 col = alb * (uSunColor * (mix(ndl, wrapDiff, 0.48) * cloudSh * 0.46) + skyAmb * 0.78) * ao;
  col += sssCol * ao;
  col += alb * uSunColor * max(windSheen, 0.0) * cloudSh * 0.36;
  col += uAmbientColor * wetSheen * ao;
  if (lightning > 0.001) {
    col += alb * vec3(0.52, 0.65, 0.94) * (lightning * 0.42 * ao);
  }

  col *= mix(vec3(0.66, 0.77, 0.89), vec3(0.31, 0.59, 0.86), uAtmosphereExt.z);
  if (vKind < 0.5) {
    // Dust the same exposed tips as the snowfield beneath them.
    float cover = smoothstep(42.0, 195.0, length(vWorld - uCamPos));
    vec3 powder = vec3(0.73, 0.81, 0.94) * (0.83 * uAmbientColor + uSunColor * (0.49 * ndl * cloudSh));
    col = mix(col, powder, snowCov * cover * 0.62);
  }
  col = applyAerialPerspective(col, vWorld, uCamPos);
  oFrag = vec4(galleryGrade(col), 1.0);
}`;
var LAKE_VS = `#version 300 es
precision highp float;
layout(location = 0) in vec3 aPos;
uniform mat4 uViewProj;
out vec3 vWorld;
out float vRidge;
void main() {
  vWorld = vec3(aPos.x, 0.0, aPos.y);
  vRidge = aPos.z;
  gl_Position = uViewProj * vec4(vWorld, 1.0);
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

in float vRidge;

void main() {
  vec3 p = vWorld;
  float depth = lakeDepth(p.xz);
  vec3 V = normalize(uCamPos - p);
  float snowCov = uWeatherEnv.y;
  float rainInt = uWeatherEnv.z;
  float lightning = uWeatherEnv.w;
  float t = uWindVec.w;
  vec2 drift = uWindVec.xy * t;
  float gust = mVnoise(p.xz * 0.009 - drift * 0.004);
  // Projected wave normals stretch across the line of sight. Attenuate
  // subpixel ripples before they can sparkle against the far shore.
  float pixel = length(fwidth(p.xz));
  float swell = mVnoise(p.xz * vec2(0.15, 0.24) - drift * 0.024) - 0.5;
  float ripple = mVnoise(p.xz * vec2(0.46, 0.82) - drift * 0.078) - 0.5;
  float strength = (0.38 + 0.054 * uWindVec.z) * (0.64 + gust) * (1.0 - 0.58 * snowCov);
  vec2 grad = vec2(ripple * 0.014, swell * 0.025 + ripple * 0.035 / (1.0 + pixel)) * strength;
  if (rainInt > 0.01) {
    grad += rainRipple(p.xz * 0.14, t) * (0.044 * rainInt / (1.0 + pixel));
  }
  vec3 n = normalize(vec3(-grad.x, 1.0, -grad.y));
  vec3 R = reflect(-V, n);
  float cloudSh = sampleCloudShadow(p.xz);
  float F = clamp(0.83 - 2.2 * max(dot(n, V), 0.0), 0.28, 0.84);
  F *= 1.0 - 0.27 * gust + 0.14 * swell;

  float slope = abs(R.y) / max(length(R.xz), 0.001);
  float mountain = 1.0 - smoothstep(vRidge - 0.016, vRidge + 0.016, slope);
  float cap = smoothstep(0.66 - 0.26 * snowCov, 1.0, slope / max(vRidge, 0.001));
  vec3 reflectedRock = mix(uAmbientColor * vec3(0.13, 0.22, 0.28), uGroundFog.rgb * 0.64, cap);
  vec3 refl = reflectedRock;
  if (mountain < 1.0) {
    vec3 up = vec3(R.x, abs(R.y), R.z);
    vec3 sky = valleySky(up, dot(up, uSunDir));
    vec4 cloud = cloudLayerSample(1, atan(up.x, -up.z), asin(min(up.y, 1.0)));
    sky = mix(sky, uCloudAmbTop, cloud.a * uCloudsEnabled);
    refl = mix(sky, reflectedRock, mountain);
  }

  // Glacial turquoise-to-deep-slate water body tint (shifts cool silver-slate in overcast/rain, icy slate in snow).
  vec3 lightBody = uSunColor * (max(uSunDir.y, 0.0) * cloudSh * 0.32) + uAmbientColor * 0.62;
  vec3 shallowCol = mix(vec3(0.042, 0.245, 0.255), vec3(0.11, 0.17, 0.21), clamp(uAtmosphereExt.y * 0.65 + snowCov * 0.45, 0.0, 0.85));
  vec3 deepCol = mix(vec3(0.012, 0.082, 0.122), vec3(0.032, 0.052, 0.078), clamp(uAtmosphereExt.y * 0.65 + snowCov * 0.45, 0.0, 0.85));
  vec3 body = mix(shallowCol, deepCol, smoothstep(1.2, 24.0, depth)) * lightBody;

  // Darken the reflection beneath the far bank. Break the shoreward
  // gradient with the same ripples that distort the mountain skyline.
  float bank = (1.0 - smoothstep(0.0, 9.0, depth + 1.8 * swell)) * smoothstep(395.0, 610.0, -p.z);
  vec3 col = mix(body, refl, F) * (1.0 - 0.42 * bank);

  // Broken path of light, narrow along the azimuth of the key.
  float rs = clamp(dot(R, uSunDir), 0.0, 1.0);
  float alignment = dot(R.xz, uSunDir.xz) * inversesqrt(max(1e-6, dot(R.xz, R.xz) * dot(uSunDir.xz, uSunDir.xz)));
  float path = exp(-145.0 * max(0.0, 1.0 - alignment));
  float glints = smoothstep(0.10, 0.63, ripple + swell) / (1.0 + 0.18 * pixel);
  float low = 1.0 - smoothstep(0.16, 0.48, uSunDir.y);
  col += uSunColor * cloudSh * (1.0 - 0.88 * uAtmosphereExt.y)
       * (pow(rs, 680.0) * (0.18 + glints) + path * (0.07 + glints) * (0.29 * low + 0.40 * uAtmosphereExt.z));
  if (lightning > 0.001) {
    col += vec3(0.42, 0.56, 0.88) * (lightning * (0.20 + 0.55 * F));
  }

  vec3 shoreTint = vec3(0.065, 0.105, 0.075) * uSeasonTint.rgb * (uSunColor * max(uSunDir.y, 0.1) * cloudSh * 0.32 + uAmbientColor * 0.62);
  shoreTint = mix(shoreTint, vec3(0.60, 0.66, 0.74) * uAmbientColor * 0.8, snowCov * 0.65);
  col = mix(col, shoreTint, (1.0 - smoothstep(0.02, 0.45, depth)) * 0.55);

  col = applyAerialPerspective(col, p, uCamPos);
  oFrag = vec4(galleryGrade(col), 1.0);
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
${GALLERY_LIGHT}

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
  oFrag = vec4(galleryGrade(col), 1.0);
}`;

// src/scenery/ground-meadow.ts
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
        eye: [0, eyeGroundY + MEADOW_EYE_HEIGHT, 0],
        yaw: 0,
        pitch: 0.122,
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
        const range2 = terrain.visibleRange(camera);
        gl.drawElements(gl.TRIANGLES, range2.count, gl.UNSIGNED_INT, range2.offset);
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
      if (layers.birds !== false && env.nightFactor < 0.8 && env.precipIntensity < 0.5 && env.fogBoost < 0.65) {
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
    const lake = buildLakeMesh(buildGL, terrain.skyline);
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

// src/scenery/ground-neutral.ts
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

// src/scenery/ground-registry.ts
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

// src/scenery/runtime-blend.ts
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
  const precipIntensity = src?.precipitationIntensity ?? src?.precipIntensity;
  if (precipIntensity !== void 0)
    weatherState.precipIntensity = clamp(precipIntensity, 0, 1);
  const rainIntensity = clamp(weatherState.precipIntensity ?? 0, 0, 1);
  if (weatherState.precipType === 1 && rainIntensity > 0)
    weatherState.coverage = Math.max(weatherState.coverage ?? 0, 0.84 + (0.98 - 0.84) * rainIntensity);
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

// src/shader-pack/camera.ts
var DEG4 = Math.PI / 180;
var finite2 = (x, fallback = 0) => Number.isFinite(x) ? x : fallback;
var clamp2 = (x, min, max) => Math.min(max, Math.max(min, x));
var MonotoneCubic = class {
  x;
  y;
  slopes;
  constructor(knots2) {
    this.x = new Float64Array(knots2.map((k) => k[0]));
    this.y = new Float64Array(knots2.map((k) => k[1]));
    const n = knots2.length, d = new Float64Array(n - 1), m = new Float64Array(n);
    for (let i = 0; i < n - 1; i++) d[i] = (this.y[i + 1] - this.y[i]) / (this.x[i + 1] - this.x[i]);
    m[0] = d[0];
    m[n - 1] = d[n - 2];
    for (let i = 1; i < n - 1; i++) m[i] = d[i - 1] * d[i] <= 0 ? 0 : (d[i - 1] + d[i]) / 2;
    for (let i = 0; i < n - 1; i++) {
      if (d[i] === 0) {
        m[i] = m[i + 1] = 0;
        continue;
      }
      const a = m[i] / d[i], b = m[i + 1] / d[i], s = a * a + b * b;
      if (s > 9) {
        const t = 3 / Math.sqrt(s);
        m[i] = t * a * d[i];
        m[i + 1] = t * b * d[i];
      }
    }
    this.slopes = m;
  }
  sample(input) {
    const x = clamp2(finite2(input), this.x[0], this.x[this.x.length - 1]);
    let i = 0;
    while (i < this.x.length - 2 && x > this.x[i + 1]) i++;
    const h = this.x[i + 1] - this.x[i], t = (x - this.x[i]) / h, t2 = t * t, t3 = t2 * t;
    return (2 * t3 - 3 * t2 + 1) * this.y[i] + (t3 - 2 * t2 + t) * h * this.slopes[i] + (-2 * t3 + 3 * t2) * this.y[i + 1] + (t3 - t2) * h * this.slopes[i + 1];
  }
};
var PackCamera = class {
  uniforms = {
    uScroll: new Float32Array(4),
    uAltitude: 0,
    uAltitudeVel: 0,
    uCamPos: new Float32Array(3),
    uCamForward: new Float32Array([0, 0, -1]),
    uCamYaw: 0,
    uCamPitch: 0,
    uFovY: 50 * DEG4,
    uViewProj: new Float32Array(16),
    uInvViewProj: new Float32Array(16),
    uWin: new Float32Array(4),
    uPointer: new Float32Array([0.5, 0.5, 0, 0])
  };
  slot;
  spec;
  altitudeCurve;
  pitchCurve;
  view = new Float32Array(16);
  projection = new Float32Array(16);
  world = new Float32Array(16);
  inverseProjection = new Float32Array(16);
  primed = false;
  screens = 0;
  altitude = 0;
  scrollVelocity = 0;
  altitudeVelocity = 0;
  pointerYaw = 0;
  pointerPitch = 0;
  sourceOverride = null;
  constructor(slot, spec = {}) {
    this.slot = slot;
    this.spec = spec;
    this.altitudeCurve = spec.companionStage ? new MonotoneCubic(spec.companionStage.altitudeKnots) : null;
    this.pitchCurve = spec.companionStage?.pitchKnots ? new MonotoneCubic(spec.companionStage.pitchKnots) : null;
  }
  update(frame) {
    const u = this.uniforms, dt = Math.max(0, finite2(frame.dtSeconds));
    const distance = finite2(frame.distancePx), maxScroll = finite2(frame.maxScrollPx);
    const progress = maxScroll > 0 ? clamp2(distance / maxScroll, 0, 1) : 0;
    const screens = frame.frameHeightPx > 0 ? distance / frame.frameHeightPx : 0;
    const stage = this.spec.companionStage, gallery = this.spec.gallery;
    const input = clamp2(this.sourceOverride ?? (stage?.source === "progress" ? progress : screens), 0, stage?.clampMax ?? 1);
    const altitude = this.slot === "companionStage" ? this.altitudeCurve?.sample(input) ?? 0 : 0;
    if (this.primed && dt > 0) {
      const blend2 = -Math.expm1(-dt / 0.08);
      this.scrollVelocity += ((screens - this.screens) / dt - this.scrollVelocity) * blend2;
      this.altitudeVelocity += ((altitude - this.altitude) / dt - this.altitudeVelocity) * blend2;
    }
    this.screens = screens;
    this.altitude = altitude;
    this.primed = true;
    u.uScroll[0] = progress;
    u.uScroll[1] = screens;
    u.uScroll[2] = this.scrollVelocity;
    u.uScroll[3] = finite2(frame.offsetPx);
    u.uAltitude = altitude;
    u.uAltitudeVel = this.altitudeVelocity;
    const px = clamp2(finite2(frame.pointerX ?? 0.5, 0.5), 0, 1);
    const py = clamp2(finite2(frame.pointerY ?? 0.5, 0.5), 0, 1);
    const active = !!frame.pointerActive && !frame.dragging && !frame.reducedMotion;
    const nx = active ? px * 2 - 1 : 0, ny = active ? py * 2 - 1 : 0;
    const yawAmplitude = this.slot === "companionStage" ? stage?.pointerYawDeg ?? 0 : gallery?.pointerYawDeg ?? 3;
    const pitchAmplitude = this.slot === "gallery" ? gallery?.pointerPitchDeg ?? 1.8 : 0;
    const blend = -Math.expm1(-5 * dt);
    this.pointerYaw += (nx * yawAmplitude * DEG4 - this.pointerYaw) * blend;
    this.pointerPitch += (ny * pitchAmplitude * DEG4 - this.pointerPitch) * blend;
    if (frame.reducedMotion) this.pointerYaw = this.pointerPitch = 0;
    u.uPointer[0] = px;
    u.uPointer[1] = py;
    u.uPointer[2] = Number(!!frame.pointerActive);
    u.uPointer[3] = Number(!!frame.dragging);
    if (this.slot === "companionStage") {
      u.uCamPos[0] = 0;
      u.uCamPos[1] = altitude;
      u.uCamPos[2] = 0;
      u.uCamYaw = this.pointerYaw;
      u.uCamPitch = (this.pitchCurve?.sample(input) ?? 0) * DEG4;
      u.uFovY = 50 * DEG4;
    } else {
      const eye = gallery?.eye;
      const bob = frame.reducedMotion || frame.dragging ? 0 : Math.sin(finite2(frame.timeSeconds) * 0.42) * (gallery?.idleBobMeters ?? 0.025);
      u.uCamPos[0] = eye?.[0] ?? 0;
      u.uCamPos[1] = (eye?.[1] ?? 0) + bob;
      u.uCamPos[2] = eye?.[2] ?? 0;
      u.uCamYaw = (gallery?.yawDeg ?? 0) * DEG4 + this.pointerYaw;
      u.uCamPitch = (gallery?.pitchDeg ?? 0) * DEG4 + this.pointerPitch;
      u.uFovY = (gallery?.fovYDeg ?? 50) * DEG4;
    }
    u.uWin[0] = frame.win?.[0] ?? 0;
    u.uWin[1] = frame.win?.[1] ?? 0;
    u.uWin[2] = 0;
    u.uWin[3] = frame.win?.[3] ?? 0;
    this.matrices(Math.max(1, finite2(frame.width, 1)) / Math.max(1, finite2(frame.height, 1)));
    return u;
  }
  matrices(aspect) {
    const u = this.uniforms, sy = Math.sin(u.uCamYaw), cy = Math.cos(u.uCamYaw);
    const sp = Math.sin(u.uCamPitch), cp = Math.cos(u.uCamPitch);
    const fx = sy * cp, fy = sp, fz = -cy * cp;
    const rx = cy, rz = sy, ux = -sy * sp, uy = cp, uz = cy * sp;
    const x = u.uCamPos[0], y = u.uCamPos[1], z = u.uCamPos[2];
    u.uCamForward[0] = fx;
    u.uCamForward[1] = fy;
    u.uCamForward[2] = fz;
    const v = this.view, w = this.world;
    v[0] = rx;
    v[4] = 0;
    v[8] = rz;
    v[12] = -(rx * x + rz * z);
    v[1] = ux;
    v[5] = uy;
    v[9] = uz;
    v[13] = -(ux * x + uy * y + uz * z);
    v[2] = -fx;
    v[6] = -fy;
    v[10] = -fz;
    v[14] = fx * x + fy * y + fz * z;
    v[3] = v[7] = v[11] = 0;
    v[15] = 1;
    w[0] = rx;
    w[1] = 0;
    w[2] = rz;
    w[3] = 0;
    w[4] = ux;
    w[5] = uy;
    w[6] = uz;
    w[7] = 0;
    w[8] = -fx;
    w[9] = -fy;
    w[10] = -fz;
    w[11] = 0;
    w[12] = x;
    w[13] = y;
    w[14] = z;
    w[15] = 1;
    const p = this.projection, inv = this.inverseProjection;
    const f = 1 / Math.tan(u.uFovY / 2), near = 0.35, far = 2e4;
    const c = (far + near) / (near - far), d = 2 * far * near / (near - far);
    p.fill(0);
    p[0] = f / aspect;
    p[5] = f;
    p[10] = c;
    p[11] = -1;
    p[14] = d;
    inv.fill(0);
    inv[0] = aspect / f;
    inv[5] = 1 / f;
    inv[11] = 1 / d;
    inv[14] = -1;
    inv[15] = c / d;
    multiply(u.uViewProj, p, v);
    multiply(u.uInvViewProj, w, inv);
  }
  snapshot() {
    return {
      primed: this.primed,
      screens: this.screens,
      altitude: this.altitude,
      scrollVelocity: this.scrollVelocity,
      altitudeVelocity: this.altitudeVelocity,
      pointerYaw: this.pointerYaw,
      pointerPitch: this.pointerPitch
    };
  }
  /** Capture altitude without replacing the live host's scroll ABI. */
  setSourceOverride(source) {
    const next = source === null ? null : finite2(source);
    if (next === this.sourceOverride) return;
    this.sourceOverride = next;
    this.primed = false;
    this.scrollVelocity = this.altitudeVelocity = 0;
  }
  restore(state) {
    this.primed = state.primed;
    this.screens = state.screens;
    this.altitude = state.altitude;
    this.scrollVelocity = state.scrollVelocity;
    this.altitudeVelocity = state.altitudeVelocity;
    this.pointerYaw = state.pointerYaw;
    this.pointerPitch = state.pointerPitch;
  }
};
function multiply(out, a, b) {
  for (let col = 0; col < 4; col++) {
    const c = col * 4, b0 = b[c], b1 = b[c + 1], b2 = b[c + 2], b3 = b[c + 3];
    out[c] = a[0] * b0 + a[4] * b1 + a[8] * b2 + a[12] * b3;
    out[c + 1] = a[1] * b0 + a[5] * b1 + a[9] * b2 + a[13] * b3;
    out[c + 2] = a[2] * b0 + a[6] * b1 + a[10] * b2 + a[14] * b3;
    out[c + 3] = a[3] * b0 + a[7] * b1 + a[11] * b2 + a[15] * b3;
  }
}

// src/shader-pack/cadence.ts
var PackCadence = class {
  bank;
  spec;
  program;
  decision = { active: false, fps: 0 };
  constructor(bank, spec) {
    this.bank = bank;
    this.spec = spec;
    this.program = spec ? bank.compile(spec.activeWhen) : null;
  }
  /** Reuses its result object. null means the host chooses its usual cadence. */
  evaluate() {
    if (!this.spec || !this.program) return null;
    const active = this.bank.evaluate(this.program) !== 0;
    this.decision.active = active;
    this.decision.fps = active ? this.spec.activeFps : this.spec.idleFps;
    return this.decision;
  }
};

// src/shader-pack/engine-types.ts
var QUALITY_VALUE = { low: 0, balanced: 1, high: 2 };

// src/shader-pack/engine-frame.ts
function cameraInput() {
  return {
    distancePx: 0,
    maxScrollPx: 0,
    frameHeightPx: 1,
    offsetPx: 0,
    dtSeconds: 0,
    timeSeconds: 0,
    width: 1,
    height: 1
  };
}
function reusableLighting() {
  return {
    sunDir: [0, 0, 0],
    moonDir: [0, 0, 0],
    keyDir: [0, 0, 0],
    sunElDeg: 0,
    sunCol: [0, 0, 0],
    moonCol: [0, 0, 0],
    keyCol: [0, 0, 0],
    zen: [0, 0, 0],
    hor: [0, 0, 0],
    glow: [0, 0, 0],
    amb: [0, 0, 0],
    stars: 0,
    night: 0,
    mist: 0
  };
}
function updateLighting(out, e) {
  for (let i = 0; i < 3; i++) {
    const sign = i === 2 ? -1 : 1;
    out.sunDir[i] = e.sunDir[i] * sign;
    out.moonDir[i] = e.moonDir[i] * sign;
    out.keyDir[i] = e.keyDir[i] * sign;
  }
  out.sunElDeg = Math.asin(e.sunDir[1]) * 180 / Math.PI;
  out.sunCol = e.sunColor;
  out.moonCol = e.moonColor;
  out.keyCol = e.keyCol;
  out.zen = e.zenith;
  out.hor = e.horizon;
  out.glow = e.sunGlow;
  out.amb = e.ambientColor;
  out.stars = e.starAmt;
  out.night = e.nightFactor;
  out.mist = e.fogBoost + Math.max(0, e.haze - 0.85);
}
function publishFrame(bank, data, frame, sky2) {
  const c = data.camera, e = data.environment, v = bank.values;
  v[0] = data.time;
  v[1] = data.dt;
  v[2] = data.frame;
  v[3] = data.timeOfDay;
  v[4] = data.season;
  v[5] = c.uAltitude;
  v[6] = c.uAltitudeVel;
  v[7] = c.uScroll[0];
  v[8] = c.uScroll[1];
  v[9] = c.uScroll[2];
  v[10] = c.uScroll[3];
  v[11] = data.quality;
  v[12] = Number(sky2?.busy() ?? false);
  v[13] = Number(sky2?.precipitationActive() ?? false);
  v[14] = Number(!!frame.camera.reducedMotion);
  v[15] = Number(!!frame.camera.dragging);
  v[16] = e?.rainIntensity ?? 0;
  v[17] = e?.precipType === 2 ? e.precipIntensity : 0;
  v[18] = e?.wetness ?? 0;
  v[19] = e?.lightning ?? 0;
  v[20] = e?.coverage ?? 0;
  v[21] = e?.fogBoost ?? 0;
  v[22] = e?.visibilityKm ?? 50;
  v[23] = e?.nightFactor ?? data.lighting.night;
  v[24] = frame.width;
  v[25] = frame.height;
}

// src/shader-pack/glsl-uniforms.ts
function paramDeclarations(params = {}) {
  return Object.entries(params).map(([name, spec]) => `uniform ${spec.type === "color" ? "vec3" : spec.type} uParam_${name};`).join("\n");
}
function createParamSimBinder(gl, program, layout) {
  const params = Object.entries(layout.params ?? {}).map(([name, spec]) => ({ name, spec, location: gl.getUniformLocation(program, "uParam_" + name) }));
  const sims = (layout.simUniforms ?? []).map((name) => ({ name, location: gl.getUniformLocation(program, name) }));
  return (data) => {
    for (const p of params) {
      if (p.location === null) continue;
      const v = data.params[p.name] ?? p.spec.default;
      switch (p.spec.type) {
        case "float":
          gl.uniform1f(p.location, v);
          break;
        case "int":
        case "bool":
          gl.uniform1i(p.location, Number(v));
          break;
        case "vec2":
          gl.uniform2fv(p.location, v);
          break;
        case "vec3":
        case "color":
          gl.uniform3fv(p.location, v);
          break;
        case "vec4":
          gl.uniform4fv(p.location, v);
          break;
      }
    }
    for (const s of sims) {
      if (s.location === null) continue;
      const v = data.simUniforms[s.name];
      if (!v) {
        gl.uniform4f(s.location, 0, 0, 0, 0);
        continue;
      }
      switch (v.length) {
        case 1:
          gl.uniform1fv(s.location, v);
          break;
        case 2:
          gl.uniform2fv(s.location, v);
          break;
        case 3:
          gl.uniform3fv(s.location, v);
          break;
        case 4:
          gl.uniform4fv(s.location, v);
          break;
      }
    }
  };
}
function uniformLocations(gl, program, names) {
  const locations = {};
  for (const name of names) locations[name] = gl.getUniformLocation(program, name);
  return locations;
}

// src/shader-pack/sky-samplers.ts
var WS_SKY_UNITS = { first: 0, atlas: 0, shadow: 4, blueNoise: 5, noise3D: 6, prevFirst: 7, count: 11 };
var SAMPLERS = [
  "uCloudLayer0",
  "uCloudLayer1",
  "uCloudLayer2",
  "uCloudLayer3",
  "uCloudShadowMap",
  "uWsBlueNoise",
  "uWsNoise3D",
  "uCloudPrev0",
  "uCloudPrev1",
  "uCloudPrev3",
  "uCloudShadowPrev"
];
var contexts = /* @__PURE__ */ new WeakMap();
function blueNoiseTile() {
  const size = 16, count = size * size, tile = new Uint8Array(count);
  const occupied = new Uint8Array(count), points = new Uint16Array(count);
  let seed = 5370206;
  const random = () => {
    seed ^= seed << 13;
    seed ^= seed >>> 17;
    seed ^= seed << 5;
    return seed >>> 0;
  };
  for (let rank = 0; rank < count; rank++) {
    let best = -1, bestDistance = -1;
    for (let candidate = 0; candidate < 24; candidate++) {
      let p = random() % count;
      while (occupied[p]) p = (p + 1) % count;
      let distance = size * size;
      for (let i = 0; i < rank; i++) {
        const q = points[i];
        const dx0 = Math.abs(p % size - q % size), dy0 = Math.abs((p >> 4) - (q >> 4));
        const dx = Math.min(dx0, size - dx0), dy = Math.min(dy0, size - dy0);
        distance = Math.min(distance, dx * dx + dy * dy);
      }
      if (distance > bestDistance) {
        bestDistance = distance;
        best = p;
      }
    }
    occupied[best] = 1;
    points[rank] = best;
    tile[best] = rank;
  }
  return tile;
}
function textures(gl) {
  const existing = contexts.get(gl);
  if (existing && gl.isTexture(existing.dummy2D)) return existing;
  const handles = [];
  const make = () => {
    const t = gl.createTexture();
    if (!t) throw new Error("Sky sampler texture allocation failed");
    handles.push(t);
    return t;
  };
  const active = gl.getParameter(gl.ACTIVE_TEXTURE);
  gl.activeTexture(gl.TEXTURE0 + WS_SKY_UNITS.noise3D);
  const previous2D = gl.getParameter(gl.TEXTURE_BINDING_2D);
  const previous3D = gl.getParameter(gl.TEXTURE_BINDING_3D);
  try {
    const made = { dummy2D: make(), dummy3D: make(), blueNoise: make() };
    const setup = (target, texture) => {
      gl.bindTexture(target, texture);
      gl.texParameteri(target, gl.TEXTURE_MIN_FILTER, gl.NEAREST);
      gl.texParameteri(target, gl.TEXTURE_MAG_FILTER, gl.NEAREST);
      gl.texParameteri(target, gl.TEXTURE_WRAP_S, gl.REPEAT);
      gl.texParameteri(target, gl.TEXTURE_WRAP_T, gl.REPEAT);
    };
    setup(gl.TEXTURE_2D, made.dummy2D);
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, 1, 1, 0, gl.RGBA, gl.UNSIGNED_BYTE, new Uint8Array([0, 0, 0, 255]));
    setup(gl.TEXTURE_3D, made.dummy3D);
    gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_WRAP_R, gl.REPEAT);
    gl.texImage3D(gl.TEXTURE_3D, 0, gl.RGBA8, 1, 1, 1, 0, gl.RGBA, gl.UNSIGNED_BYTE, new Uint8Array([0, 0, 0, 255]));
    setup(gl.TEXTURE_2D, made.blueNoise);
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.R8, 16, 16, 0, gl.RED, gl.UNSIGNED_BYTE, blueNoiseTile());
    contexts.set(gl, made);
    return made;
  } catch (error) {
    for (const texture of handles) gl.deleteTexture(texture);
    throw error;
  } finally {
    gl.bindTexture(gl.TEXTURE_2D, previous2D);
    gl.bindTexture(gl.TEXTURE_3D, previous3D);
    gl.activeTexture(active);
  }
}
function skySamplerCacheMarker(gl) {
  return contexts.get(gl) ?? null;
}
function releaseSkySamplerTexturesSince(gl, marker) {
  if (contexts.has(gl) && contexts.get(gl) !== marker) disposeSkySamplerTextures(gl);
}
function forgetSkySamplerTextures(gl) {
  contexts.delete(gl);
}
function disposeSkySamplerTextures(gl) {
  const t = contexts.get(gl);
  if (!t) return;
  gl.deleteTexture(t.dummy2D);
  gl.deleteTexture(t.dummy3D);
  gl.deleteTexture(t.blueNoise);
  contexts.delete(gl);
}
function createSkySamplerBinder(gl, program) {
  const t = textures(gl);
  const locations = uniformLocations(gl, program, SAMPLERS);
  const enabled = gl.getUniformLocation(program, "uWsSkyEnabled");
  const clouds = gl.getUniformLocation(program, "uCloudsEnabled");
  const fade = gl.getUniformLocation(program, "uCloudFade");
  return (sky2) => {
    for (let unit = 0; unit < 5; unit++) {
      gl.activeTexture(gl.TEXTURE0 + unit);
      gl.bindTexture(gl.TEXTURE_2D, t.dummy2D);
    }
    for (let unit = WS_SKY_UNITS.prevFirst; unit < WS_SKY_UNITS.count; unit++) {
      gl.activeTexture(gl.TEXTURE0 + unit);
      gl.bindTexture(gl.TEXTURE_2D, t.dummy2D);
    }
    sky2?.bindSamplers(program, WS_SKY_UNITS.first, WS_SKY_UNITS.prevFirst);
    if (!sky2 && fade !== null) gl.uniform4f(fade, 1, 1, 1, 1);
    gl.activeTexture(gl.TEXTURE0 + WS_SKY_UNITS.blueNoise);
    gl.bindTexture(gl.TEXTURE_2D, t.blueNoise);
    gl.activeTexture(gl.TEXTURE0 + WS_SKY_UNITS.noise3D);
    gl.bindTexture(gl.TEXTURE_3D, sky2?.getNoiseTexture() ?? t.dummy3D);
    for (let i = 0; i < SAMPLERS.length; i++) {
      const loc = locations[SAMPLERS[i]];
      if (loc !== null) gl.uniform1i(loc, i);
    }
    if (enabled !== null) gl.uniform1f(enabled, sky2 ? 1 : 0);
    if (!sky2 && clouds !== null) gl.uniform1f(clouds, 0);
    gl.activeTexture(gl.TEXTURE0);
  };
}

// src/shader-pack/glsl-env.ts
var sky = SKY_BASE_GLSL.replace("vec3 skyGrade(vec3 hdr) {", "#ifndef WS_VERTEX_SHADER\nvec3 skyGrade(vec3 hdr) {").replace("// ---- end sky-base.js ----", "#endif\n// ---- end sky-base.js ----");
var ENV_GLSL = `precision highp float;
${sky}
uniform float uTime, uDt, uFrame, uTimeOfDay, uSeason;
uniform vec3 uSunColor, uKeyDir, uKeyColor;
uniform vec4 uWeather, uAtmos;
uniform vec2 uWind, uResolution;
uniform float uDpr, uQuality;
uniform vec4 uPointer, uScroll, uWin;
uniform float uAltitude, uAltitudeVel;
uniform vec3 uCamPos, uCamForward;
uniform float uCamYaw, uCamPitch, uFovY;
uniform mat4 uViewProj, uInvViewProj;
#define uWsSkyAtlas uCloudLayer0
#define uWsCloudShadow uCloudShadowMap
uniform sampler2D uWsBlueNoise;
uniform highp sampler3D uWsNoise3D;
uniform float uWsSkyEnabled;
vec3 sampleWsSky(vec3 dir) {
  if (uWsSkyEnabled < 0.5) return vec3(0.0);
  return sampleBakedSky(dir);
}
`;
function envGlsl(layout = {}, stage = "fragment") {
  return (stage === "vertex" ? "#define WS_VERTEX_SHADER\n" : "") + ENV_GLSL + paramDeclarations(layout.params);
}
var NAMES = [
  "uTime",
  "uDt",
  "uFrame",
  "uTimeOfDay",
  "uSeason",
  "uSunDir",
  "uSunColor",
  "uMoonDir",
  "uMoonColor",
  "uKeyDir",
  "uKeyColor",
  "uWeather",
  "uAtmos",
  "uWind",
  "uResolution",
  "uDpr",
  "uQuality",
  "uPointer",
  "uScroll",
  "uAltitude",
  "uAltitudeVel",
  "uCamPos",
  "uCamForward",
  "uCamYaw",
  "uCamPitch",
  "uFovY",
  "uViewProj",
  "uInvViewProj",
  "uWin"
];
function createEnvBinder(gl, program, layout = {}) {
  const u = uniformLocations(gl, program, NAMES);
  const extras = createParamSimBinder(gl, program, layout);
  const samplers = createSkySamplerBinder(gl, program);
  const scalar = (name, v) => {
    if (u[name] != null) gl.uniform1f(u[name], v);
  };
  const vec3 = (name, v, flip = false) => {
    if (u[name] != null) gl.uniform3f(u[name], v[0], v[1], flip ? -v[2] : v[2]);
  };
  return (data) => {
    samplers(data.sky);
    const e = data.environment, p = data.lighting, c = data.camera;
    scalar("uTime", data.time);
    scalar("uDt", data.dt);
    scalar("uFrame", data.frame);
    scalar("uTimeOfDay", data.timeOfDay);
    scalar("uSeason", data.season);
    vec3("uSunDir", e?.sunDir ?? p.sunDir, !e);
    vec3("uSunColor", e?.sunColor ?? p.sunCol);
    vec3("uMoonDir", e?.moonDir ?? p.moonDir, !e);
    vec3("uMoonColor", e?.moonColor ?? p.moonCol);
    vec3("uKeyDir", e?.keyDir ?? p.keyDir, !e);
    vec3("uKeyColor", e?.keyCol ?? p.keyCol);
    if (u.uWeather != null) gl.uniform4f(
      u.uWeather,
      e?.rainIntensity ?? 0,
      e?.precipType === 2 ? e.precipIntensity : 0,
      e?.wetness ?? 0,
      e?.lightning ?? 0
    );
    if (u.uAtmos != null) gl.uniform4f(u.uAtmos, e?.coverage ?? 0, e?.fogBoost ?? 0, e?.visibilityKm ?? 50, e?.exposure ?? 1);
    if (u.uWind != null) gl.uniform2f(u.uWind, e?.windVec[0] ?? 0, e?.windVec[1] ?? 0);
    if (u.uResolution != null) gl.uniform2f(u.uResolution, data.width, data.height);
    scalar("uDpr", data.dpr);
    scalar("uQuality", data.quality);
    if (u.uPointer != null) gl.uniform4fv(u.uPointer, c.uPointer);
    if (u.uScroll != null) gl.uniform4fv(u.uScroll, c.uScroll);
    scalar("uAltitude", c.uAltitude);
    scalar("uAltitudeVel", c.uAltitudeVel);
    vec3("uCamPos", c.uCamPos);
    vec3("uCamForward", c.uCamForward);
    scalar("uCamYaw", c.uCamYaw);
    scalar("uCamPitch", c.uCamPitch);
    scalar("uFovY", c.uFovY);
    if (u.uViewProj != null) gl.uniformMatrix4fv(u.uViewProj, false, c.uViewProj);
    if (u.uInvViewProj != null) gl.uniformMatrix4fv(u.uInvViewProj, false, c.uInvViewProj);
    if (u.uWin != null) gl.uniform4f(u.uWin, c.uWin[0], c.uWin[1], 0, c.uWin[3]);
    extras(data);
  };
}

// src/companion-stage/window-geometry.ts
var focalLength = 1.2;
var horizon = 0.46;

// src/companion-stage/shader-common.ts
var GL3_COMMON_HEADER = [
  "#version 300 es",
  "precision highp float;",
  "uniform vec2 uRes;",
  "uniform float uDpr;",
  "uniform float uTime;",
  "uniform vec4 uWin;",
  // x: apW, y: apH, z: D, w: elev
  "uniform vec3 uSunDir;",
  "uniform vec3 uMoonDir;",
  "uniform vec3 uSunCol;",
  "uniform vec3 uMoonCol;",
  "uniform vec3 uKeyDir;",
  "uniform vec3 uKeyCol;",
  "uniform vec3 uZen;",
  "uniform vec3 uHor;",
  "uniform vec3 uGlow;",
  "uniform vec3 uAmb;",
  "uniform vec4 uMisc;",
  // x: stars, y: night, z: hour, w: dawn mist
  "uniform vec4 uProjection;",
  `const float F = ${focalLength};`,
  `const float HOR = ${horizon};`,
  "float ss(float a, float b, float x){ float t = clamp((x - a) / (b - a), 0.0, 1.0); return t * t * (3.0 - 2.0 * t); }",
  "float hash21(vec2 p){ p = fract(p * vec2(234.34, 435.345)); p += dot(p, p + 34.23); return fract(p.x * p.y); }",
  "float vn(vec2 p){",
  "  vec2 i = floor(p); vec2 f = fract(p); vec2 u = f * f * (3.0 - 2.0 * f);",
  "  float a = hash21(i), b = hash21(i + vec2(1.0, 0.0)), c = hash21(i + vec2(0.0, 1.0)), d = hash21(i + vec2(1.0, 1.0));",
  "  return mix(mix(a, b, u.x), mix(c, d, u.x), u.y);",
  "}",
  "const mat2 ROT = mat2(1.6, 1.2, -1.2, 1.6);",
  "float fbm3(vec2 p){ float v = 0.0, a = 0.5; for (int i = 0; i < 3; i++) { v += a * vn(p); p = ROT * p + 3.1; a *= 0.5; } return v / 0.875; }",
  "float fbm4(vec2 p){ float v = 0.0, a = 0.5; for (int i = 0; i < 4; i++) { v += a * vn(p); p = ROT * p + 3.1; a *= 0.5; } return v / 0.9375; }",
  "// Exact rail-anchored asymmetric window projection matching viewQ() / viewRay()",
  "vec4 projectWin(vec3 worldPos, vec3 ro, float tilt, float zNear, float zFar){",
  "  vec3 v = worldPos - ro;",
  "  float cx = uProjection.x * v.x + uProjection.z * v.z;",
  "  float cy = uProjection.y * v.y + (uProjection.w + tilt * uProjection.y / F) * v.z;",
  "  float cz = ((zFar + zNear) / (zFar - zNear)) * v.z - (2.0 * zFar * zNear / (zFar - zNear));",
  "  return vec4(cx, cy, cz, v.z);",
  "}",
  "float depthFromVz(float vz, float zNear, float zFar){",
  "  return clamp((zFar / (zFar - zNear)) * (1.0 - zNear / max(vz, zNear)), 0.0, 0.99999);",
  "}",
  ""
].join("\n");
var GL3_FRAG_HELPERS = [
  "vec2 viewQ(){ vec2 fc = gl_FragCoord.xy / uDpr; return vec2((fc.x - 0.5 * uWin.x) / uWin.y, (fc.y - uWin.z) / uWin.y - HOR); }",
  "vec3 viewRay(vec2 q, float tilt){ return normalize(vec3(q.x, q.y - tilt, F)); }",
  "vec3 skyCol(vec3 rd){",
  "  float y = max(rd.y, 0.0);",
  "  vec3 c = mix(uHor, uZen, ss(-0.01, 0.45, sqrt(y) * 0.75 + y * 0.5));",
  "  float sd = max(dot(rd, uSunDir), 0.0);",
  "  c += uGlow * (0.32 * exp(-y * 8.0) + 0.6 * pow(sd, 6.0) * exp(-y * 2.5));",
  "  return c;",
  "}",
  "vec3 haze(vec3 rd){ return skyCol(normalize(vec3(rd.x, 0.0, rd.z))); }",
  "vec3 sunMoon(vec3 rd){",
  "  float sd = dot(rd, uSunDir), md = dot(rd, uMoonDir);",
  "  vec3 c = uSunCol * (ss(0.99955, 0.99972, sd) * 4.0 + pow(max(sd, 0.0), 900.0) * 1.5 + pow(max(sd, 0.0), 70.0) * 0.10);",
  "  float disc = ss(0.99958, 0.99972, md);",
  "  float maria = 0.82 + 0.18 * vn((rd.xy - uMoonDir.xy) * 260.0);",
  "  c += uMoonCol * (disc * 2.4 * maria + pow(max(md, 0.0), 300.0) * 0.5 + pow(max(md, 0.0), 30.0) * 0.06);",
  "  return c;",
  "}",
  "float starField(vec3 rd){",
  "  vec2 p = rd.xy / max(rd.z, 0.2) * 64.0;",
  "  vec2 c = floor(p); vec2 f = fract(p) - 0.5;",
  "  float h = hash21(c);",
  "  vec2 o = (vec2(hash21(c + 7.1), hash21(c + 3.7)) - 0.5) * 0.6;",
  "  float d = length(f - o);",
  "  float tw = 0.6 + 0.4 * sin(uTime * (0.7 + h * 1.8) + h * 50.0);",
  "  return step(0.93, h) * max(0.0, 1.0 - d / 0.2) * tw * (0.35 + 0.65 * hash21(c + 1.3)) * ss(0.01, 0.15, rd.y);",
  "}",
  "vec4 skyClouds(vec3 ro, vec3 rd, float height, float cover){",
  "  if (rd.y < 0.012) return vec4(0.0);",
  "  float t = (height - ro.y) / rd.y;",
  "  vec2 p = (ro.xz + rd.xz * t) * 0.035 + vec2(uTime * 0.010, uTime * 0.004);",
  "  vec2 w = vec2(vn(p * 0.8 + 3.0), vn(p * 0.8 - 2.0)) - 0.5;",
  "  float n = fbm3(p + w * 0.9);",
  "  float a = ss(cover, cover + 0.30, n) * ss(0.012, 0.11, rd.y);",
  "  float fwd = pow(max(dot(rd, uSunDir), 0.0), 4.0);",
  "  vec3 c = uAmb * 0.78 + uKeyCol * (0.28 + 0.55 * fwd) * (1.15 - 0.6 * ss(0.5, 0.95, n)) + uGlow * 0.45 * exp(-rd.y * 5.0);",
  "  return vec4(c, a * 0.9);",
  "}",
  "vec3 aces(vec3 x){ return clamp((x * (2.51 * x + 0.03)) / (x * (2.43 * x + 0.59) + 0.14), 0.0, 1.0); }",
  "vec4 finish(vec3 col){",
  "  col = aces(max(col, vec3(0.0)) * 0.95);",
  "  col = pow(col, vec3(0.92)) * 0.9;",
  "  vec2 g = gl_FragCoord.xy / uRes;",
  "  col *= mix(0.80, 1.0, ss(0.86, 0.28, length((g - vec2(0.5, 0.52)) * vec2(1.0, 0.92))));",
  "  col += (hash21(gl_FragCoord.xy + fract(uTime * 7.0)) - 0.5) / 255.0;",
  "  return vec4(col, 1.0);",
  "}",
  ""
].join("\n");
var FS_QUAD_VERT = [
  "#version 300 es",
  "layout(location = 0) in vec2 aPos;",
  "void main(){ gl_Position = vec4(aPos, 0.99999, 1.0); }"
].join("\n");

// src/companion-stage/sky-adapter.ts
var precipitationActive = (e) => !!e && e.precipEnabled && e.precipType > 0 && e.precipIntensity > 0.01;
var STAGE_WEATHER_HELPERS = `
vec3 stageHaze(vec3 rd) { return uStageFog.rgb; }
vec3 stageSurface(vec3 albedo, float up) {
  vec3 tinted = albedo * uSeasonTint.rgb * (1.0 - 0.27 * uWeatherEnv.x);
  return mix(tinted, vec3(0.76, 0.83, 0.88), clamp(uWeatherEnv.y * up, 0.0, 0.88));
}
vec3 stageWeather(vec3 col, float distanceToCamera) {
  float fog = 1.0 - exp(-distanceToCamera * (uStageFog.w + 0.003 * max(uAtmosphereExt.x, 0.0)));
  return mix(col, uStageFog.rgb, fog) + vec3(0.42, 0.52, 0.76) * uWeatherEnv.w * 0.55;
}
`;
var TERRESTRIAL_SKY_HEADER = GL3_COMMON_HEADER.replace("uniform vec3 uSunDir;\n", "").replace("uniform vec3 uMoonDir;\n", "") + SKY_BASE_GLSL + `
uniform vec4 uStageFog;
vec3 stageSunDir() { return vec3(uSunDir.x, uSunDir.y, -uSunDir.z); }
vec3 stageMoonDir() { return vec3(uMoonDir.x, uMoonDir.y, -uMoonDir.z); }
vec3 sampleStageSkyLinear(vec3 rd) {
  vec4 s = sampleBakedSkyRGBA(vec3(rd.x, rd.y, -rd.z));
  return max(s.rgb, vec3(0.0)) * max(uSkyTint.w, 0.25);
}
`;
var TERRESTRIAL_SKY_HELPERS = GL3_FRAG_HELPERS.replaceAll("uSunDir", "stageSunDir()").replaceAll("uMoonDir", "stageMoonDir()") + STAGE_WEATHER_HELPERS + `
vec2 glassUv(){ return gl_FragCoord.xy / uDpr / uWin.y; }
float pxWorld(float t){ return t / (F * uWin.y * uDpr); }
`;
function stageWeatherBinder(gl, program) {
  const fog = gl.getUniformLocation(program, "uStageFog");
  const weather = gl.getUniformLocation(program, "uWeatherEnv");
  const atmosphere = gl.getUniformLocation(program, "uAtmosphereExt");
  const season = gl.getUniformLocation(program, "uSeasonTint");
  return (e) => {
    gl.uniform4f(fog, ...e.fogColor, e.fogDensity * 30);
    gl.uniform4f(weather, e.wetness, e.snowCover, e.rainIntensity, e.lightning);
    gl.uniform4f(atmosphere, e.fogBoost, e.overcast, e.nightFactor, e.precipType);
    gl.uniform4f(season, ...e.seasonTint, e.season === "spring" ? 0 : e.season === "summer" ? 1 : e.season === "autumn" ? 2 : 3);
  };
}

// src/shader-pack/glsl-stage-compat.ts
var stripVersion = (s) => s.replace(/^#version 300 es\n/, "");
var ABI = `
uniform vec4 uScroll;
uniform float uAltitude, uAltitudeVel, uQuality, uFrame, uDt;
`;
var STAGE_COMPAT = stripVersion(TERRESTRIAL_SKY_HEADER) + TERRESTRIAL_SKY_HELPERS + ABI;
function stageCompatGlsl(layout = {}, stage = "fragment", mode = "terrestrial") {
  const base = stage === "vertex" ? stripVersion(GL3_COMMON_HEADER) + ABI : mode === "common" ? stripVersion(GL3_COMMON_HEADER) + GL3_FRAG_HELPERS + ABI : STAGE_COMPAT;
  return base + paramDeclarations(layout.params);
}
var NAMES2 = [
  "uRes",
  "uDpr",
  "uTime",
  "uWin",
  "uProjection",
  "uSunDir",
  "uSunCol",
  "uMoonDir",
  "uMoonCol",
  "uKeyDir",
  "uKeyCol",
  "uZen",
  "uHor",
  "uGlow",
  "uAmb",
  "uMisc",
  "uScroll",
  "uAltitude",
  "uAltitudeVel",
  "uQuality",
  "uFrame",
  "uDt"
];
function createStageCompatBinder(gl, program, layout = {}) {
  const u = uniformLocations(gl, program, NAMES2);
  const samplers = createSkySamplerBinder(gl, program);
  const extras = createParamSimBinder(gl, program, layout);
  const bakedSky = layout.bakedSky ?? true;
  const weather = stageWeatherBinder({
    getUniformLocation: (p, n) => gl.getUniformLocation(p, n),
    uniform4f: (loc, x, y, z, w) => {
      if (loc !== null) gl.uniform4f(loc, x, y, z, w);
    }
  }, program);
  const scalar = (name, v) => {
    if (u[name] != null) gl.uniform1f(u[name], v);
  };
  const vec3 = (name, v) => {
    if (u[name] != null) gl.uniform3f(u[name], v[0], v[1], v[2]);
  };
  return (data) => {
    samplers(bakedSky ? data.sky : null);
    if (data.environment) weather(data.environment);
    const tp = data.lighting, c = data.camera;
    if (u.uRes != null) gl.uniform2f(u.uRes, data.width, data.height);
    scalar("uDpr", data.dpr);
    scalar("uTime", data.time);
    if (u.uWin != null) gl.uniform4f(u.uWin, c.uWin[0], c.uWin[1], 0, c.uWin[3]);
    if (u.uProjection != null) gl.uniform4f(u.uProjection, data.projection[0], data.projection[1], data.projection[2], data.projection[3]);
    if (!bakedSky) {
      vec3("uSunDir", tp.sunDir);
      vec3("uMoonDir", tp.moonDir);
    } else if (!data.sky) {
      const e = data.environment;
      if (u.uSunDir != null) gl.uniform3f(u.uSunDir, e?.sunDir[0] ?? tp.sunDir[0], e?.sunDir[1] ?? tp.sunDir[1], e?.sunDir[2] ?? -tp.sunDir[2]);
      if (u.uMoonDir != null) gl.uniform3f(u.uMoonDir, e?.moonDir[0] ?? tp.moonDir[0], e?.moonDir[1] ?? tp.moonDir[1], e?.moonDir[2] ?? -tp.moonDir[2]);
    }
    vec3("uSunCol", tp.sunCol);
    vec3("uMoonCol", tp.moonCol);
    vec3("uKeyDir", tp.keyDir);
    vec3("uKeyCol", tp.keyCol);
    vec3("uZen", tp.zen);
    vec3("uHor", tp.hor);
    vec3("uGlow", tp.glow);
    vec3("uAmb", tp.amb);
    if (u.uMisc != null) gl.uniform4f(u.uMisc, tp.stars, tp.night, data.timeOfDay, tp.mist);
    if (u.uScroll != null) gl.uniform4fv(u.uScroll, c.uScroll);
    scalar("uAltitude", c.uAltitude);
    scalar("uAltitudeVel", c.uAltitudeVel);
    scalar("uQuality", data.quality);
    scalar("uFrame", data.frame);
    scalar("uDt", data.dt);
    extras(data);
  };
}

// src/shader-pack/lifecycle.ts
var PassLifecycle = class {
  mode;
  bank;
  when;
  watchSlots;
  epsilons;
  baseline;
  invalidators;
  intervalMs;
  cooldownMs;
  ran = false;
  dirty = true;
  lastRunMs = 0;
  constructor(bank, passType, spec = {}) {
    this.bank = bank;
    this.mode = spec.mode ?? (passType === "init" || passType === "bake" || passType === "tiled" ? "once" : "always");
    this.when = spec.when === void 0 ? null : bank.compile(spec.when);
    this.watchSlots = (spec.watch ?? []).map((w) => bank.slot(w.var));
    this.epsilons = new Float64Array((spec.watch ?? []).map((w) => w.epsilon ?? 0));
    this.baseline = new Float64Array(this.watchSlots.length);
    this.invalidators = (spec.invalidateOn ?? []).map((name) => bank.slot(name));
    this.intervalMs = spec.intervalMs ?? 0;
    this.cooldownMs = spec.cooldownMs ?? 0;
  }
  shouldRun(nowMs2) {
    if (!Number.isFinite(nowMs2)) return false;
    for (const slot of this.invalidators) if (this.bank.values[slot] !== 0) this.dirty = true;
    if (this.when && this.bank.evaluate(this.when) === 0) return false;
    if (this.mode === "always") return true;
    if (!this.ran) return true;
    if ((this.mode === "on-change" || this.mode === "interval") && nowMs2 - this.lastRunMs < this.cooldownMs) return false;
    if (this.dirty) return true;
    if (this.mode === "once") return false;
    if (this.mode === "interval") return nowMs2 - this.lastRunMs >= this.intervalMs;
    for (let i = 0; i < this.watchSlots.length; i++) {
      if (Math.abs(this.bank.values[this.watchSlots[i]] - this.baseline[i]) > this.epsilons[i]) return true;
    }
    return false;
  }
  markRan(nowMs2) {
    this.ran = true;
    this.dirty = false;
    this.lastRunMs = nowMs2;
    for (let i = 0; i < this.watchSlots.length; i++) this.baseline[i] = this.bank.values[this.watchSlots[i]];
  }
  /** Host chooses affected passes: resize only viewport-relative writers;
   * context restore / hot reload every rebuilt once or on-change pass. */
  invalidate() {
    this.dirty = true;
  }
  snapshot() {
    return { ran: this.ran, dirty: this.dirty, lastRunMs: this.lastRunMs, baseline: this.baseline.slice() };
  }
  /** Only restore when pass configuration and watched identifier order match. */
  restore(state) {
    if (state.baseline.length !== this.baseline.length) throw new Error("Lifecycle watch shape changed");
    this.ran = state.ran;
    this.dirty = state.dirty;
    this.lastRunMs = state.lastRunMs;
    this.baseline.set(state.baseline);
  }
};

// src/shader-pack/engine-passes.ts
function passInputOverflow(gl, spec) {
  const reported = Number(gl.getParameter(gl.MAX_TEXTURE_IMAGE_UNITS));
  const maxUnits = Number.isFinite(reported) && reported > 0 ? reported : 16;
  const available = Math.max(0, maxUnits - WS_SKY_UNITS.count);
  const count = "inputs" in spec ? Object.keys(spec.inputs ?? {}).length : 0;
  return count > available ? `Pass ${spec.id} quarantined: ${count} inputs exceed ${available} available texture units` : null;
}
var partialBakes = /* @__PURE__ */ new WeakSet();
function createPassExecutor(gl, spec, bank, options) {
  const lifecycle = new PassLifecycle(bank, spec.type, spec.lifecycle);
  const result = { drawCalls: 0, complete: true };
  const overflow = passInputOverflow(gl, spec);
  if (overflow) {
    const empty = new Float32Array(16);
    return {
      spec,
      lifecycle,
      inputSignature: JSON.stringify("inputs" in spec ? spec.inputs : {}),
      execute: () => result,
      reset() {
        lifecycle.invalidate();
      },
      snapshotState: () => ({ tile: 0, previousMatrix: empty.slice(), bakingMatrix: empty.slice() }),
      restoreState() {
      }
    };
  }
  const draw = "frag" in spec ? spec : null;
  const program = options.program;
  if (draw && !program) throw new Error("Drawing pass requires a program: " + spec.id);
  if (spec.type === "mesh" && !options.mesh) throw new Error("Mesh pass requires buffers: " + spec.id);
  const include = options.frag?.engineInclude ?? options.vert?.engineInclude;
  const bind = !program ? null : include === "ws/env.glsl" ? createEnvBinder(gl, program, options.layout) : include === "ws/stage-compat.glsl" ? createStageCompatBinder(
    gl,
    program,
    { ...options.layout, bakedSky: options.frag?.engineInclude === "ws/stage-compat.glsl" && options.frag.stageCompat === "terrestrial" }
  ) : createParamSimBinder(gl, program, options.layout);
  const entries = Object.entries(draw?.inputs ?? {}).sort(([a], [b]) => a.localeCompare(b));
  const inputSignature = JSON.stringify(entries);
  const inputs = entries.map(([uniform, ref], index) => {
    const [kind, name, suffix] = ref.split(":");
    return {
      kind,
      name,
      previous: suffix === "prev",
      unit: WS_SKY_UNITS.count + index,
      location: gl.getUniformLocation(program, uniform)
    };
  });
  const previousMatrix = new Float32Array(16), bakingMatrix = new Float32Array(16);
  function identity(matrix) {
    matrix.fill(0);
    matrix[0] = matrix[5] = matrix[10] = matrix[15] = 1;
  }
  identity(previousMatrix);
  let tile = 0;
  const tiledLocation = spec.type === "tiled" && spec.reproject && program ? gl.getUniformLocation(program, "uTiledPrevViewProj") : null;
  const camera = [0, 0, 0], lens = [0, 0.15, 90];
  const precipOptions = { depth: spec.type === "ws-precip" && !!spec.depth, camera, lens };
  const cameraExpressions = [null, null, null];
  const lensExpressions = [null, null, null];
  if (spec.type === "ws-precip") {
    for (let i = 0; i < 3; i++) {
      const c = spec.camera?.[i], l = spec.lens?.[i];
      if (typeof c === "string") cameraExpressions[i] = bank.compile(c);
      else if (c !== void 0) camera[i] = c;
      if (typeof l === "string") lensExpressions[i] = bank.compile(l);
      else if (l !== void 0) lens[i] = l;
    }
  }
  function bindTarget(ctx) {
    const name = spec.type === "composite" ? "screen" : "target" in spec ? spec.target ?? "screen" : "screen";
    if (name === "screen") {
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      gl.viewport(0, 0, ctx.frame.width, ctx.frame.height);
      gl.enable(gl.SCISSOR_TEST);
      gl.scissor(0, ctx.frame.y, ctx.frame.width, ctx.frame.rows);
      return null;
    }
    const target = ctx.targets.targets.get(name);
    if (!target) throw new Error("Pass target is unavailable: " + name);
    const surface = target.spec.pingPong && (spec.type === "mesh" || spec.type === "ws-sky" || spec.type === "ws-precip") ? target.previous : target.current;
    gl.bindFramebuffer(gl.FRAMEBUFFER, surface.framebuffer);
    gl.viewport(0, 0, surface.width, surface.height);
    gl.disable(gl.SCISSOR_TEST);
    return target;
  }
  function state(fields2) {
    const depth = fields2.depth ?? "off";
    if (depth === "off") gl.disable(gl.DEPTH_TEST);
    else {
      gl.enable(gl.DEPTH_TEST);
      gl.depthFunc(depth === "always" ? gl.ALWAYS : depth === "less" ? gl.LESS : gl.LEQUAL);
    }
    gl.depthMask(fields2.depthWrite ?? depth !== "off");
    const color = fields2.colorWrite ?? true;
    gl.colorMask(color, color, color, color);
    if (!fields2.blend || fields2.blend === "none") gl.disable(gl.BLEND);
    else {
      gl.enable(gl.BLEND);
      gl.blendEquation(fields2.blend === "max" ? gl.MAX : gl.FUNC_ADD);
      gl.blendFunc(
        fields2.blend === "alpha" ? gl.SRC_ALPHA : gl.ONE,
        fields2.blend === "alpha" ? gl.ONE_MINUS_SRC_ALPHA : gl.ONE
      );
    }
    if (!fields2.cull || fields2.cull === "none") gl.disable(gl.CULL_FACE);
    else {
      gl.enable(gl.CULL_FACE);
      gl.cullFace(fields2.cull === "front" ? gl.FRONT : gl.BACK);
    }
  }
  function clear() {
    const value = draw?.clear;
    if (!value) return;
    let mask = 0;
    if (value.color) {
      gl.colorMask(true, true, true, true);
      gl.clearColor(value.color[0], value.color[1], value.color[2], value.color[3]);
      mask |= gl.COLOR_BUFFER_BIT;
    }
    if (value.depth) {
      gl.depthMask(true);
      mask |= gl.DEPTH_BUFFER_BIT;
    }
    if (mask) gl.clear(mask);
  }
  function bindProgram(ctx, target) {
    gl.useProgram(program);
    const width = ctx.data.width, height = ctx.data.height;
    ctx.data.width = target?.current.width ?? ctx.frame.width;
    ctx.data.height = target?.current.height ?? ctx.frame.height;
    try {
      bind(ctx.data);
    } finally {
      ctx.data.width = width;
      ctx.data.height = height;
    }
    for (let i = 0; i < inputs.length; i++) {
      const input = inputs[i];
      if (input.location === null) continue;
      const targetInput = input.kind === "target" ? ctx.targets.targets.get(input.name) : null;
      let surface = targetInput?.current;
      if (targetInput?.spec.pingPong) {
        surface = input.previous && !partialBakes.has(targetInput) ? targetInput.current : targetInput.previous;
        if (targetInput === target) {
          surface = spec.type === "mesh" ? partialBakes.has(targetInput) ? void 0 : targetInput.current : targetInput.previous;
        }
      } else if (targetInput === target) surface = void 0;
      const texture = targetInput ? surface?.texture : input.kind === "texture" ? ctx.textures.get(input.name) : input.kind === "sim" ? ctx.sim?.outputTexture(input.name) : null;
      gl.activeTexture(gl.TEXTURE0 + input.unit);
      gl.bindTexture(gl.TEXTURE_2D, texture ?? null);
      gl.uniform1i(input.location, input.unit);
    }
    gl.activeTexture(gl.TEXTURE0);
    gl.bindVertexArray(options.mesh?.vao ?? null);
  }
  function issueDraw() {
    const mesh2 = options.mesh;
    if (spec.type === "mesh" && mesh2) {
      if (mesh2.indexType === null) gl.drawArraysInstanced(mesh2.mode, 0, mesh2.count, mesh2.instances);
      else gl.drawElementsInstanced(mesh2.mode, mesh2.count, mesh2.indexType, 0, mesh2.instances);
    } else gl.drawArrays(gl.TRIANGLES, 0, 3);
    result.drawCalls++;
  }
  const skyState = {};
  return {
    spec,
    lifecycle,
    inputSignature,
    execute(ctx) {
      result.drawCalls = 0;
      result.complete = true;
      if (spec.type === "sim") return result;
      if (spec.type === "ws-sky") {
        ctx.data.sky = ctx.sky?.binding() ?? null;
        if (spec.draw && ctx.sky && ctx.view) {
          bindTarget(ctx);
          state(skyState);
          ctx.sky.drawBackdrop(ctx.view);
          result.drawCalls = 1;
        }
        return result;
      }
      if (spec.type === "ws-precip") {
        if (!ctx.sky || !ctx.view) return result;
        for (let i = 0; i < 3; i++) {
          if (cameraExpressions[i]) camera[i] = bank.evaluate(cameraExpressions[i]);
          if (lensExpressions[i]) lens[i] = bank.evaluate(lensExpressions[i]);
        }
        bindTarget(ctx);
        state(skyState);
        if (ctx.sky.drawPrecipitation(ctx.view, precipOptions)) result.drawCalls = 1;
        return result;
      }
      const target = bindTarget(ctx);
      if (spec.type === "tiled") partialBakes.add(target);
      if (spec.type !== "tiled" || tile === 0) clear();
      state(draw);
      bindProgram(ctx, target);
      if (spec.type === "tiled") {
        const start = ctx.now(), columns = spec.tiles[0], rows = spec.tiles[1], count = columns * rows;
        if (tile === 0) bakingMatrix.set(ctx.data.camera.uViewProj);
        if (tiledLocation !== null) gl.uniformMatrix4fv(tiledLocation, false, previousMatrix);
        gl.enable(gl.SCISSOR_TEST);
        const width = target.current.width, height = target.current.height;
        do {
          const x = tile % columns, y = Math.floor(tile / columns);
          const left = Math.floor(x * width / columns), bottom = Math.floor(y * height / rows);
          gl.scissor(
            left,
            bottom,
            Math.floor((x + 1) * width / columns) - left,
            Math.floor((y + 1) * height / rows) - bottom
          );
          issueDraw();
          tile++;
        } while (tile < count && ctx.now() - start < (spec.budgetMs ?? 2));
        gl.disable(gl.SCISSOR_TEST);
        result.complete = tile === count;
        if (result.complete) {
          partialBakes.delete(target);
          target.swap();
          previousMatrix.set(bakingMatrix);
          tile = 0;
        }
      } else {
        issueDraw();
        if (spec.type !== "mesh") target?.swap();
      }
      return result;
    },
    reset() {
      tile = 0;
      identity(previousMatrix);
      bakingMatrix.fill(0);
      result.drawCalls = 0;
      result.complete = true;
      lifecycle.invalidate();
    },
    snapshotState() {
      return { tile, previousMatrix: previousMatrix.slice(), bakingMatrix: bakingMatrix.slice() };
    },
    restoreState(state2) {
      tile = state2.tile;
      previousMatrix.set(state2.previousMatrix);
      bakingMatrix.set(state2.bakingMatrix);
    }
  };
}

// src/shader-pack/manifest-types.ts
var SHADER_PACK_SCHEMA = "ws-shader-pack/v1";
var PACK_ID_PATTERN = /^[a-z][a-z0-9-]{0,47}$/;
var RESERVED_PACK_IDS = ["auto", "off", "default"];
var PASS_ID_PATTERN = /^[a-z][a-zA-Z0-9_]{0,31}$/;
var NAME_PATTERN = /^[a-zA-Z][a-zA-Z0-9_]{0,31}$/;
var FILE_NAME_PATTERN = /^[a-zA-Z0-9][a-zA-Z0-9_-]*(\.[a-zA-Z0-9_-]+)*$/;
var MAX_FILE_NAME_LENGTH = 64;
var PACK_LIMITS = {
  maxFiles: 64,
  maxManifestBytes: 64 * 1024,
  maxGlslBytes: 64 * 1024,
  maxJsonDataBytes: 256 * 1024,
  maxImageBytes: 1024 * 1024,
  maxPackBytes: 4 * 1024 * 1024,
  maxInstalledPacks: 32,
  maxDevFolders: 8,
  maxPasses: 8,
  // Declared targets (pingPong counts 2) plus sim-owned targets.
  maxPersistentTargets: 4,
  maxSignals: 32,
  maxParams: 32,
  maxTextures: 8,
  maxExprLength: 256,
  maxKnots: 16,
  maxFixedTargetSize: 4096,
  maxMeshVertices: 65536,
  maxMeshInstances: 16384
};
var ENGINE_IDENTIFIERS = [
  "time",
  "dt",
  "frame",
  "timeOfDay",
  "season",
  "uAltitude",
  "uAltitudeVel",
  "scrollProgress",
  "scrollScreens",
  "scrollVelocity",
  "scrollOffsetPx",
  "quality",
  // 0 low, 1 balanced, 2 high (adaptive governor)
  "skyBusy",
  // sky core animating or rebaking
  "precipActive",
  // ws-precip slot has live particles
  "reducedMotion",
  "dragging",
  "rain",
  "snow",
  "wetness",
  "lightning",
  "cloudCover",
  "fog",
  "visibility",
  "night",
  "width",
  "height"
  // backing-store pixels of the slot
];
var SIM_PRESETS = {
  "lens-water-v3": {
    signals: ["breachActive", "lensWet", "emergeEnergy", "plungeEnergy", "camTilt"],
    outputs: ["field", "trail"],
    uniforms: ["uBreach", "uBreachT", "uWater", "uWaterTex"],
    persistentTargets: 2
  }
};

// src/shader-pack/glsl-include.ts
function resolveShader(entryFile, files, options = {}) {
  const source = ["#version 300 es"];
  const lineMap = [void 0, { file: "<ws/version>", line: 1 }];
  const seen = /* @__PURE__ */ new Set();
  let engineInclude = options.program?.engineInclude ?? null;
  let usedEngine = null;
  let mode = "terrestrial";
  let stageExpanded = false;
  let stageCompat = null;
  const stage = options.stage ?? "fragment";
  const emit = (text, file, line) => {
    source.push(text);
    lineMap.push({ file, line });
  };
  const fail = (file, line, message) => ({ file, line, message });
  function expand(file, chain) {
    if (!Object.hasOwn(files, file)) return fail(file, 1, "Shader file is missing: " + file);
    seen.add(file);
    let blockComment = false;
    const lines = files[file].replace(/\r\n?/g, "\n").split("\n");
    for (let i = 0; i < lines.length; i++) {
      const raw = lines[i];
      let directive = "";
      for (let j = 0; j < raw.length; j++) {
        if (blockComment) {
          if (raw.slice(j, j + 2) === "*/") {
            blockComment = false;
            directive += " ";
            j++;
          }
        } else if (raw.slice(j, j + 2) === "//") break;
        else if (raw.slice(j, j + 2) === "/*") {
          blockComment = true;
          directive += " ";
          j++;
        } else directive += raw[j];
      }
      const line = i + 1;
      if (/^\s*#\s*version\b/.test(directive)) return fail(file, line, "Pack GLSL must not declare #version");
      if (/^\s*#\s*pragma\s+ws\b/.test(directive)) {
        const selector = /^\s*#\s*pragma\s+ws\s+stage_compat\((common|terrestrial)\)\s*$/.exec(directive);
        if (!selector) return fail(file, line, "Unknown ws pragma");
        if (stageExpanded) return fail(file, line, "stage_compat selector must precede its include");
        mode = selector[1];
        emit("", file, line);
        continue;
      }
      if (!/^\s*#\s*include\b/.test(directive)) {
        emit(directive, file, line);
        continue;
      }
      const include = /^\s*#\s*include\s+(?:<([^>]+)>|"([^"]+)")\s*$/.exec(directive);
      if (!include) return fail(file, line, "Malformed #include");
      if (include[1]) {
        const name = include[1];
        if (name !== "ws/env.glsl" && name !== "ws/stage-compat.glsl") return fail(file, line, "Unknown engine include: <" + name + ">");
        if (engineInclude && engineInclude !== name) return fail(file, line, "Engine includes <ws/env.glsl> and <ws/stage-compat.glsl> are mutually exclusive");
        engineInclude = name;
        usedEngine = name;
        if (seen.has(name)) {
          emit("", file, line);
          continue;
        }
        seen.add(name);
        if (name === "ws/stage-compat.glsl") {
          stageExpanded = true;
          stageCompat = stage === "vertex" ? "common" : mode;
        }
        const text = name === "ws/env.glsl" ? envGlsl(options, stage) : stageCompatGlsl(options, stage, mode);
        const expanded = text.split("\n");
        for (let n = 0; n < expanded.length; n++) emit(expanded[n], "<" + name + ">", n + 1);
      } else {
        const name = include[2];
        if (!FILE_NAME_PATTERN.test(name) || !name.endsWith(".glsl")) return fail(file, line, "Invalid pack include file: " + name);
        if (chain.includes(name)) return fail(file, line, "Include cycle: " + [...chain, name].join(" -> "));
        if (seen.has(name)) {
          emit("", file, line);
          continue;
        }
        if (chain.length > 4) return fail(file, line, "Include depth exceeds 4: " + [...chain, name].join(" -> "));
        if (!Object.hasOwn(files, name)) return fail(file, line, "Include file is missing: " + name);
        const error2 = expand(name, [...chain, name]);
        if (error2) return error2;
      }
    }
    return null;
  }
  const error = expand(entryFile, [entryFile]);
  if (error) return error;
  if (options.program && engineInclude) options.program.engineInclude = engineInclude;
  return { source: source.join("\n"), lineMap, engineInclude: usedEngine, stageCompat };
}
function mapCompileLog(log, lineMap) {
  return log.split("\n").map((line) => {
    const match = /^(\s*(?:(?:ERROR|WARNING)\s*:\s*)?)\d+\s*:\s*(\d+)(?:\(\d+\)|:\d+(?=:))?\s*:\s*/i.exec(line) ?? /^(\s*(?:(?:ERROR|WARNING)\s*:\s*)?)\d+\((\d+)\)\s*:\s*/i.exec(line);
    if (!match) return line;
    const location = lineMap[Number(match[2])];
    return location ? location.file + ":" + location.line + ": " + line.slice(match[0].length) : line;
  }).join("\n");
}

// src/shader-pack/programs.ts
var DEFAULT_VERTEX = {
  source: FS_QUAD_VERT,
  engineInclude: null,
  stageCompat: null,
  lineMap: [void 0, ...FS_QUAD_VERT.split("\n").map((_, i) => ({ file: "<ws/fullscreen>", line: i + 1 }))]
};
function diagnostic(shader, log) {
  const mapped = mapCompileLog(log, shader.lineMap);
  const first = mapped.split("\n").find((line) => /:\d+:/.test(line));
  const match = first && /^(.*?):(\d+):\s*(.*)$/.exec(first);
  const mappedLocation = match && shader.lineMap.some((loc) => loc?.file === match[1]);
  const location = shader.lineMap.find((loc) => loc && !loc.file.startsWith("<"));
  return {
    file: mappedLocation ? match[1] : location?.file ?? "<ws/program>",
    line: mappedLocation ? Number(match[2]) : location?.line ?? 1,
    message: mapped
  };
}
function compileRevision(gl, units, options = { parallel: null }) {
  const table = /* @__PURE__ */ new Map();
  const programs = [];
  const shaders = [];
  let status = "pending", transferred = false, cleaned = false;
  function cleanup() {
    if (cleaned || transferred) return;
    for (const { program } of programs) gl.deleteProgram(program);
    for (const { shader } of shaders) gl.deleteShader(shader);
    table.clear();
    cleaned = true;
  }
  function fail(error, code = "compile") {
    status = { error, code };
    cleanup();
    return status;
  }
  try {
    for (const unit of units) {
      if (table.has(unit.key)) throw new Error("Duplicate program key: " + unit.key);
      const program = gl.createProgram();
      if (!program) throw new Error("Shader program allocation failed");
      table.set(unit.key, program);
      programs.push({ program, unit });
      for (const [type, source] of [[gl.VERTEX_SHADER, unit.vert ?? DEFAULT_VERTEX], [gl.FRAGMENT_SHADER, unit.frag]]) {
        const shader = gl.createShader(type);
        if (!shader) throw new Error("Shader allocation failed");
        shaders.push({ shader, source });
        gl.shaderSource(shader, source.source);
        gl.compileShader(shader);
        gl.attachShader(program, shader);
      }
      gl.linkProgram(program);
    }
  } catch (error) {
    fail({ file: "<ws/program>", line: 1, message: String(error) });
  }
  return {
    poll() {
      if (status !== "pending") return status;
      if (gl.isContextLost()) return fail({ file: "<ws/program>", line: 1, message: "WebGL context lost during compilation" }, "context");
      if (options.parallel) {
        const complete = programs.map(({ program }) => gl.getProgramParameter(program, options.parallel.COMPLETION_STATUS_KHR));
        if (complete.some((value) => !value)) return "pending";
      }
      for (const { shader, source } of shaders) {
        if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
          return fail(diagnostic(source, gl.getShaderInfoLog(shader) || "Shader compilation failed"));
        }
      }
      for (const { program, unit } of programs) {
        if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
          return fail(diagnostic(unit.frag, gl.getProgramInfoLog(program) || "Program link failed"), "link");
        }
      }
      status = "ready";
      return status;
    },
    commit() {
      if (status !== "ready" || cleaned || transferred) throw new Error("Revision is not ready to commit");
      for (const { shader } of shaders) gl.deleteShader(shader);
      transferred = true;
      return table;
    },
    abort() {
      if (transferred || cleaned) return;
      fail({ file: "<ws/program>", line: 1, message: "Revision compilation aborted" });
    }
  };
}

// src/shader-pack/sim/lens-water-sim.ts
var SIM_STEP = 0.016;
var KS = 1.4;
var ISO = (() => {
  const d = 1 / KS;
  return (1 - d) ** 3 * (1 + 3 * d);
})();
var R_NORM = 0.04;
var FILM_END = 0.7;
var TRAIL_T = 3.2;
var HAZE_T = 3.4;
var DRY_T = [3, 4.6];
var TIME_NORM = 10;
var MAX_DROPS = 340;
var MAX_KERNELS = MAX_DROPS * 6;
var MAX_SEGS = 4e4;
var HARD_END = 7;
var GRAV = 0.95;
var PIN = 12e-5 * GRAV;
var KINETIC = 0.58;
var VISC = 0.032;
var LATERAL = 0.022;
var EVAP = 3e-3;
var WET_CELL = 0.012;
var ss = (a, b, x) => {
  const t = Math.min(1, Math.max(0, (x - a) / (b - a)));
  return t * t * (3 - 2 * t);
};
function mulberry322(a) {
  const rng = { state: a, next: () => {
    a = rng.state;
    a = a + 1831565813 | 0;
    let t = Math.imul(a ^ a >>> 15, 1 | a);
    t = t + Math.imul(t ^ t >>> 7, 61 | t) ^ t;
    rng.state = a;
    return ((t ^ t >>> 14) >>> 0) / 4294967296;
  } };
  return rng;
}
function makeFriction(seed) {
  const h = (ix, iy, o) => {
    let n = Math.imul(ix + o * 131, 374761393) ^ Math.imul(iy - o * 71, 668265263) ^ Math.imul(seed(), 2246822519);
    n = Math.imul(n ^ n >>> 13, 1274126177);
    return ((n ^ n >>> 16) >>> 0) / 4294967296;
  };
  const fade = (t) => t * t * t * (t * (t * 6 - 15) + 10);
  const vn = (x, y, o) => {
    const ix = Math.floor(x), iy = Math.floor(y), fx = fade(x - ix), fy = fade(y - iy);
    const a = h(ix, iy, o), b = h(ix + 1, iy, o), c = h(ix, iy + 1, o), d = h(ix + 1, iy + 1, o);
    return a + (b - a) * fx + (c - a) * fy + (a - b - c + d) * fx * fy;
  };
  return (x, y) => 0.45 + 1.1 * (0.55 * vn(x * 7, y * 4.5, 1) + 0.3 * vn(x * 19, y * 15, 2) + 0.15 * vn(x * 53, y * 47, 3));
}
function createLensWaterSim() {
  const N = MAX_DROPS;
  const x = new Float32Array(N), y = new Float32Array(N), vx = new Float32Array(N), vy = new Float32Array(N);
  const r = new Float32Array(N), wob = new Float32Array(N), ph = new Float32Array(N), shed = new Float32Array(N);
  const sx = new Float32Array(N), sy = new Float32Array(N), sh = new Float32Array(N);
  const state = new Uint8Array(N);
  const moving = new Uint8Array(N);
  const segs = new Float32Array(MAX_SEGS * 8);
  const S = { t: 0, acc: 0, aspect: 1.6, seed: 0, live: false, segCount: 0, lastSeg: -1e9, alive: 0, rng: Math.random, friction: (_x, _y) => 1, wet: new Float32Array(0), ww: 0, wh: 0, key: "" };
  const rng = mulberry322(0);
  S.rng = rng.next;
  S.friction = makeFriction(() => S.seed | 0);
  const used = new Uint8Array(1024), keys2 = new Float64Array(1024);
  const heads = new Int32Array(1024), tails = new Int32Array(1024), next = new Int32Array(N);
  function bucketSlot(key) {
    let slot = Math.imul(key | 0, 2654435761) >>> 22;
    while (used[slot] && keys2[slot] !== key) slot = slot + 1 & 1023;
    return slot;
  }
  let spareWet = new Float32Array(0);
  function prepare(aspect) {
    const size = (Math.ceil(Math.max(0.2, aspect) / WET_CELL) + 1) * (Math.ceil(1 / WET_CELL) + 1);
    if (S.wet.length !== size && spareWet.length !== size) spareWet = new Float32Array(size);
  }
  function alloc() {
    for (let i = 0; i < N; i++) if (state[i] === 0) return i;
    return -1;
  }
  function add(px, py, pr, st) {
    const i = alloc();
    if (i < 0) return -1;
    x[i] = px;
    y[i] = py;
    vx[i] = vy[i] = 0;
    r[i] = pr;
    wob[i] = 0;
    ph[i] = S.rng() * 6.283;
    shed[i] = 0;
    sh[i] = S.rng();
    sx[i] = px;
    sy[i] = py;
    state[i] = st;
    moving[i] = 0;
    return i;
  }
  function seg(x0, y0, x1, y1, rad) {
    if (S.segCount >= MAX_SEGS) return;
    const o = S.segCount++ * 8;
    segs[o] = x0;
    segs[o + 1] = y0;
    segs[o + 2] = x1;
    segs[o + 3] = y1;
    segs[o + 4] = rad * 1.05;
    segs[o + 5] = rad * 0.42;
    segs[o + 6] = (S.t + 0.05) / TIME_NORM;
    segs[o + 7] = 0.9 / TIME_NORM;
    S.lastSeg = S.t;
  }
  function flushSeg(i) {
    const d = Math.hypot(x[i] - sx[i], y[i] - sy[i]);
    if (d > 1e-4) seg(sx[i], sy[i], x[i], y[i], r[i]);
    sx[i] = x[i];
    sy[i] = y[i];
  }
  function kill(i) {
    if (moving[i]) flushSeg(i);
    state[i] = 0;
    moving[i] = 0;
  }
  function clear() {
    state.fill(0);
    moving.fill(0);
    S.live = false;
    S.t = 0;
    S.acc = 0;
    S.segCount = 0;
    S.lastSeg = -1e9;
    S.alive = 0;
    S.key = "";
  }
  function reset(seed, aspect, amp = 1) {
    clear();
    S.seed = Math.floor((Number(seed) || 0) * 4294967296) >>> 0;
    rng.state = S.seed ^ 2654435769;
    S.aspect = Math.max(0.2, aspect);
    S.ww = Math.ceil(S.aspect / WET_CELL) + 1;
    S.wh = Math.ceil(1 / WET_CELL) + 1;
    if (S.wet.length !== S.ww * S.wh) {
      const old = S.wet;
      S.wet = spareWet.length === S.ww * S.wh ? spareWet : new Float32Array(S.ww * S.wh);
      spareWet = old;
    }
    S.wet.fill(-1e9);
    S.live = true;
    const count = Math.round(Math.min(200, Math.max(44, 98 * S.aspect)) * (0.7 + 0.3 * Math.min(1, amp)));
    const rMin = 28e-4, rMax = 0.031, a = 1 / rMin, b = 1 / rMax;
    for (let k = 0; k < count; k++) {
      const u = S.rng();
      const pr = 1 / (a - u * (a - b));
      let px = S.rng() * S.aspect, py = 0.03 + 0.99 * S.rng();
      if (pr < 45e-4 && S.rng() < 0.35) px = S.rng() < 0.5 ? S.rng() * 0.12 : S.aspect - S.rng() * 0.12;
      if (pr > 0.014) py = 0.25 + 0.8 * Math.sqrt(S.rng());
      add(px, py, pr, 1);
    }
  }
  const wetIdx = (px, py) => {
    const cx = Math.floor(px / WET_CELL), cy = Math.floor(py / WET_CELL);
    return cx < 0 || cy < 0 || cx >= S.ww || cy >= S.wh ? -1 : cy * S.ww + cx;
  };
  const filmFront = (t) => 1.06 - Math.pow(t, 1.2) * 1.3;
  function substep(lineY) {
    const h = SIM_STEP;
    S.t += h;
    const t = S.t, A = S.aspect, fr = S.friction;
    let alive = 0;
    for (let i = 0; i < N; i++) {
      if (state[i] === 1) {
        if (y[i] < lineY + 0.025) continue;
        state[i] = 2;
        sx[i] = x[i];
        sy[i] = y[i];
      }
      if (state[i] !== 2) continue;
      r[i] -= EVAP * (0.2 + (t / 3) ** 4) * h;
      if (r[i] < 16e-4 || y[i] < lineY - 0.04 || t > HARD_END) {
        kill(i);
        continue;
      }
      const ri = r[i], ri2 = ri * ri;
      wob[i] *= Math.exp(-h / 0.32);
      ph[i] += h * 6.283 * (9 + 4e-3 / ri);
      const f = fr(x[i], y[i]);
      const e = 4e-3;
      const gx = (fr(x[i] + e, y[i]) - fr(x[i] - e, y[i])) / (2 * e);
      const wi = wetIdx(x[i], y[i]);
      const wetLube = wi < 0 ? 0 : Math.exp(-(t - S.wet[wi]) / 1.4);
      const filmLube = t < FILM_END && y[i] < filmFront(t) ? 1 - ss(0, FILM_END, t) : 0;
      const pinS = PIN * f * (1 - 0.45 * wetLube) * (1 - 0.6 * filmLube) * (1 - 0.75 * Math.min(1, wob[i])) / ri2;
      const dx = -LATERAL * gx * GRAV * Math.min(1, 0.012 / ri), dy = -GRAV;
      const drive = Math.hypot(dx, dy);
      const sp = Math.hypot(vx[i], vy[i]);
      if (!moving[i]) {
        if (drive <= pinS) continue;
        moving[i] = 1;
        sx[i] = x[i];
        sy[i] = y[i];
        shed[i] = 0;
      }
      const ux = sp > 1e-5 ? vx[i] / sp : 0, uy = sp > 1e-5 ? vy[i] / sp : -1;
      const fk = pinS * KINETIC;
      vx[i] += (dx - ux * fk - vx[i] * VISC / ri) * h;
      vy[i] += (dy - uy * fk - vy[i] * VISC / ri) * h;
      const sp2 = Math.hypot(vx[i], vy[i]);
      if (sp2 < 0.012 && drive < pinS * 0.98) {
        vx[i] = vy[i] = 0;
        flushSeg(i);
        moving[i] = 0;
        continue;
      }
      x[i] += vx[i] * h;
      y[i] += vy[i] * h;
      if (wi >= 0) S.wet[wi] = t;
      shed[i] += sp2 * h;
      if (sp2 > 0.11 && ri > 75e-4 && shed[i] > ri * (3.2 + 2.8 * S.rng())) {
        shed[i] = 0;
        const rb = ri * (0.15 + 0.15 * S.rng());
        const back = (ri + rb) * 1.05, lat = (S.rng() - 0.5) * ri * 0.8;
        const j = add(x[i] - vx[i] / sp2 * back + -vy[i] / sp2 * lat, y[i] - vy[i] / sp2 * back + vx[i] / sp2 * lat, rb, 2);
        if (j >= 0) r[i] = Math.cbrt(ri * ri * ri - rb * rb * rb);
      }
      if (Math.hypot(x[i] - sx[i], y[i] - sy[i]) > Math.max(0.35 * r[i], 3e-3)) flushSeg(i);
      if (y[i] < -0.06 || x[i] < -0.06 || x[i] > A + 0.06) kill(i);
    }
    used.fill(0);
    const cell = 0.07;
    for (let i = 0; i < N; i++) {
      if (state[i] !== 2) continue;
      alive++;
      const k = Math.floor(x[i] / cell) * 4096 + Math.floor(y[i] / cell);
      const slot = bucketSlot(k);
      next[i] = -1;
      if (used[slot]) next[tails[slot]] = i;
      else {
        used[slot] = 1;
        keys2[slot] = k;
        heads[slot] = i;
      }
      tails[slot] = i;
    }
    for (let i = 0; i < N; i++) {
      if (state[i] !== 2) continue;
      const cx = Math.floor(x[i] / cell), cy = Math.floor(y[i] / cell);
      for (let ox = -1; ox <= 1 && state[i] === 2; ox++) for (let oy = -1; oy <= 1 && state[i] === 2; oy++) {
        const slot = bucketSlot((cx + ox) * 4096 + cy + oy);
        if (!used[slot]) continue;
        for (let j = heads[slot]; j >= 0; j = next[j]) {
          if (j === i || state[j] !== 2) continue;
          const d = Math.hypot(x[j] - x[i], y[j] - y[i]);
          if (d >= (r[i] + r[j]) * 0.88) continue;
          const p = r[i] >= r[j] ? i : j, q = p === i ? j : i;
          const mp = r[p] ** 3, mq = r[q] ** 3, m = mp + mq;
          if (moving[p]) flushSeg(p);
          x[p] = (x[p] * mp + x[q] * mq) / m;
          y[p] = (y[p] * mp + y[q] * mq) / m;
          vx[p] = (vx[p] * mp + vx[q] * mq) / m;
          vy[p] = (vy[p] * mp + vy[q] * mq) / m;
          r[p] = Math.cbrt(m);
          wob[p] = Math.min(1.2, wob[p] + 0.45 + 0.9 * mq / mp);
          sx[p] = x[p];
          sy[p] = y[p];
          kill(q);
          alive--;
          if (p !== i) break;
        }
      }
    }
    S.alive = alive;
  }
  function hasPending() {
    for (let i = 0; i < N; i++) if (state[i] === 1) return true;
    return false;
  }
  function isWet() {
    if (!S.live) return false;
    const t = S.t;
    if (t > HARD_END) return false;
    return S.alive > 0 || t < DRY_T[1] && t - S.lastSeg < TRAIL_T || t < Math.max(FILM_END, HAZE_T) || t < 1.5 && hasPending();
  }
  let kernelCount = 0;
  let kernelOut = new Float32Array(0);
  const put = (px, py, pr, amp) => {
    if (kernelCount >= MAX_KERNELS) return;
    const o = kernelCount++ * 6;
    kernelOut[o] = px;
    kernelOut[o + 1] = py;
    kernelOut[o + 2] = pr * KS;
    kernelOut[o + 3] = amp;
    kernelOut[o + 4] = pr / R_NORM;
    kernelOut[o + 5] = 0;
  };
  return {
    reset,
    clear,
    isWet,
    prepare,
    snapshot() {
      return {
        arrays: [x, y, vx, vy, r, wob, ph, shed, sx, sy, sh].map((a) => a.slice()),
        state: state.slice(),
        moving: moving.slice(),
        segments: segs.slice(0, S.segCount * 8),
        wet: S.wet.slice(),
        scalar: {
          t: S.t,
          acc: S.acc,
          aspect: S.aspect,
          seed: S.seed,
          live: S.live,
          segCount: S.segCount,
          lastSeg: S.lastSeg,
          alive: S.alive,
          ww: S.ww,
          wh: S.wh,
          key: S.key
        },
        rng: rng.state
      };
    },
    restore(saved) {
      [x, y, vx, vy, r, wob, ph, shed, sx, sy, sh].forEach((a, i) => a.set(saved.arrays[i]));
      state.set(saved.state);
      moving.set(saved.moving);
      segs.set(saved.segments);
      S.wet = saved.wet.slice();
      Object.assign(S, saved.scalar);
      rng.state = saved.rng;
    },
    get time() {
      return S.t;
    },
    get alive() {
      return S.alive;
    },
    get aspect() {
      return S.aspect;
    },
    get seedUnit() {
      return S.seed / 4294967296;
    },
    get key() {
      return S.key;
    },
    set key(v) {
      S.key = v;
    },
    // Advance by dt seconds in fixed SIM_STEP substeps; lineY = waterline (G).
    step(dt, lineY) {
      if (!S.live) return;
      S.acc += Math.min(0.25, Math.max(0, dt));
      while (S.acc >= SIM_STEP) {
        S.acc -= SIM_STEP;
        substep(lineY);
      }
      if (!isWet()) clear();
    },
    // Deterministic replay from the crossing to `age` (headless poses).
    advanceTo(age, seed, aspect, lineY, amp = 1) {
      reset(seed, aspect, amp);
      const n = Math.round(Math.max(0, age) / SIM_STEP);
      for (let k = 0; k < n; k++) substep(lineY);
      if (!isWet()) {
        clear();
        return;
      }
    },
    // Metaball kernels: [x, y, support, amp] + [thickness radius / R_NORM, 0].
    // Real contact lines are never circles: drops above ~7 px carry two
    // off-centre lobes (fixed per drop, from the pinning history), moving
    // drops trail 2-4 closely spaced, slowly shrinking kernels along -v with a
    // slight per-drop curl (an egg-shaped slug, rounded tail, no tip), and
    // merged blobs wobble between round and elongated.
    kernels(out) {
      kernelCount = 0;
      kernelOut = out;
      for (let i = 0; i < N; i++) {
        if (state[i] !== 2) continue;
        const ri = r[i], sp = moving[i] ? Math.hypot(vx[i], vy[i]) : 0, q = sh[i];
        const ux = sp > 1e-4 ? vx[i] / sp : 0, uy = sp > 1e-4 ? vy[i] / sp : -1;
        const w = Math.min(1, wob[i]) * Math.sin(ph[i]);
        const el = ri * 0.3 * w;
        const big = ri > 7e-3;
        put(x[i] + ux * el * 0.5, y[i] + uy * el * 0.5, ri * (big ? 0.9 : 1) * (1 - 0.05 * w), 1);
        if (Math.abs(el) > ri * 0.04) put(x[i] - ux * el * 0.5, y[i] - uy * el * 0.5, ri * 0.84, 0.8);
        if (big) {
          for (let k = 0; k < 2; k++) {
            const a = q * 6.283 + k * (2 + q) + (sp > 0 ? 0.6 * Math.sin(S.t * 1.7 + q * 9) : 0);
            const d = ri * (0.26 + 0.12 * (q * (k + 3) * 7.13 % 1));
            put(x[i] + Math.cos(a) * d, y[i] + Math.sin(a) * d, ri * (0.62 + 0.1 * k), 0.85);
          }
        }
        if (sp > 0.03 && ri > 4e-3) {
          const k = Math.min(1, sp / 0.55);
          const gap = ri * (0.2 + 0.2 * k);
          const tails2 = sp > 0.22 ? 4 : sp > 0.08 ? 3 : 2;
          const curl = (q - 0.5) * 0.22 * ri;
          for (let s = 1; s <= tails2; s++) {
            const lat = curl * s * s * 0.5;
            put(x[i] - ux * gap * s - uy * lat, y[i] - uy * gap * s + ux * lat, ri * (0.95 - 0.07 * s), 0.95 - 0.05 * s);
          }
        }
      }
      return kernelCount;
    },
    segments: segs,
    get segCount() {
      return S.segCount;
    },
    stats() {
      let moving_ = 0, pending = 0, big = 0;
      for (let i = 0; i < N; i++) {
        if (state[i] === 2 && moving[i]) moving_++;
        if (state[i] === 1) pending++;
        if (state[i] === 2 && r[i] > 0.011) big++;
      }
      return { t: +S.t.toFixed(3), alive: S.alive, moving: moving_, pending, big, segs: S.segCount, wet: isWet() };
    }
  };
}

// src/shader-pack/sim/lens-water-gl.ts
var FIELD8_SCALE = 0.25;
var FIELD_MAX = 512;
var SPLAT_VERT = `#version 300 es
layout(location = 0) in vec4 aK;   // x, y (glass G), support radius (G), amplitude
layout(location = 1) in vec2 aR;   // x: drop radius / R_NORM
uniform float uAspect;
uniform vec2 uMinR;                // 2.2 field texels in G (micro-beads stay smooth domes)
out vec2 vQ;
out vec3 vA;
void main(){
  vec2 c = vec2(float(gl_VertexID & 1), float(gl_VertexID >> 1)) * 2.0 - 1.0;
  float R = max(aK.z, uMinR.x);
  vQ = c;
  vA = vec3(aK.w * (aK.z * aK.z) / (R * R), aR.x, 0.0);   // widened specks keep their volume
  vec2 G = aK.xy + c * R;
  gl_Position = vec4(G.x / uAspect * 2.0 - 1.0, G.y * 2.0 - 1.0, 0.0, 1.0);
}`;
var SPLAT_FRAG = `#version 300 es
precision highp float;
in vec2 vQ;
in vec3 vA;
uniform float uScale;
out vec4 o;
void main(){
  float d = length(vQ);
  if (d >= 1.0) discard;
  float e = 1.0 - d;
  float w = e * e * e * (1.0 + 3.0 * d) * vA.x;      // Wendland C2, compact support
  o = vec4(w, w * vA.y, 0.0, 0.0) * uScale;
}`;
var QUAD_VERT = `#version 300 es
void main(){ vec2 p = vec2(float((gl_VertexID << 1) & 2), float(gl_VertexID & 2)); gl_Position = vec4(p * 2.0 - 1.0, 0.0, 1.0); }`;
var FILM_FRAG = `#version 300 es
precision highp float;
uniform vec2 uFieldRes;
uniform float uAspect;
uniform vec4 uFilm;   // x: t s, y: seed, z: waterline (G), w: scale
out vec4 o;
float h21(vec2 p){ p = fract(p * vec2(234.34, 435.345)); p += dot(p, p + 34.23); return fract(p.x * p.y); }
float vn(vec2 p){ vec2 i = floor(p), f = fract(p), u = f * f * (3.0 - 2.0 * f);
  return mix(mix(h21(i), h21(i + vec2(1, 0)), u.x), mix(h21(i + vec2(0, 1)), h21(i + vec2(1, 1)), u.x), u.y); }
float fbm(vec2 p){ return 0.5 * vn(p) + 0.3 * vn(p * 2.03 + 3.1) + 0.2 * vn(p * 4.11 + 7.7); }
void main(){
  vec2 G = gl_FragCoord.xy / uFieldRes * vec2(uAspect, 1.0);
  float t = uFilm.x, sd = uFilm.y * 37.0;
  float fing = 0.6 * vn(vec2(G.x * 9.0, sd)) + 0.4 * vn(vec2(G.x * 23.0, sd + 3.0));
  float front = 1.06 - pow(t, 1.2) * 1.3 - 0.13 * pow(fing, 2.2) * min(t * 3.0, 1.0)
              + 0.012 * (vn(vec2(G.x * 57.0, sd + 9.0)) - 0.5);
  float below = front - G.y;
  float inSheet = smoothstep(0.0, 0.02, below) * smoothstep(uFilm.z - 0.01, uFilm.z + 0.02, G.y);
  if (inSheet <= 0.0) { o = vec4(0.0); return; }
  vec2 fp = vec2(G.x * 6.5, G.y * 3.2 + t * 2.4);
  vec2 wq = vec2(fbm(fp + sd), fbm(fp.yx + sd + 5.0)) - 0.5;
  float n = fbm(fp + wq * 1.4 + sd * 0.5);
  float n2 = vn(G * vec2(29.0, 17.0) + vec2(0.0, t * 5.0) + sd);
  float level = 0.40 * (1.0 - smoothstep(0.0, 0.62, t)) * (0.8 + 0.4 * smoothstep(1.0, 0.0, G.y));
  float ridge = exp(-pow(below / 0.022 - 1.0, 2.0)) * 0.30 * (1.0 - smoothstep(0.25, ${FILM_END.toFixed(2)}, t)) * fing;
  float F = (level * (0.35 + 1.05 * n + 0.25 * n2) + ridge) * inSheet;
  float rad = mix(0.008, 0.016, smoothstep(0.0, 0.3, ridge));   // film thickness weight (x R_NORM)
  o = vec4(F, F * rad / 0.04, 0.0, 0.0) * uFilm.w;
}`;
var TRAIL_VERT = `#version 300 es
layout(location = 0) in vec4 aS;   // x0, y0, x1, y1 (G)
layout(location = 1) in vec4 aP;   // wipe radius, sheen radius, stamp time (norm), edge age (norm)
uniform float uAspect;
uniform float uMinR;               // 2 field texels in G: no texel-square stamps
out vec2 vG;
flat out vec4 vS;
flat out vec4 vP;
void main(){
  vec2 c = vec2(float(gl_VertexID & 1), float(gl_VertexID >> 1)) * 2.0 - 1.0;
  vec2 a = aS.xy, b = aS.zw, d = b - a;
  float l = length(d);
  vec2 u = l > 1e-6 ? d / l : vec2(0.0, -1.0), v = vec2(-u.y, u.x);
  vP = vec4(max(aP.x, uMinR), max(aP.y, uMinR * 0.5), aP.zw);
  float R = vP.x * 1.05 + 0.002;
  vG = (a + b) * 0.5 + u * c.x * (l * 0.5 + R) + v * c.y * R;
  vS = aS;
  gl_Position = vec4(vG.x / uAspect * 2.0 - 1.0, vG.y * 2.0 - 1.0, 0.0, 1.0);
}`;
var TRAIL_FRAG = `#version 300 es
precision highp float;
in vec2 vG;
flat in vec4 vS;
flat in vec4 vP;
out vec4 o;
void main(){
  vec2 a = vS.xy, ba = vS.zw - vS.xy, pa = vG - a;
  float k = clamp(dot(pa, ba) / max(dot(ba, ba), 1e-10), 0.0, 1.0);
  float d = length(pa - ba * k);
  if (d >= vP.x) discard;
  float wipe = vP.z - vP.w * pow(d / vP.x, 2.0);
  float sheen = d < vP.y ? vP.z - vP.w * 2.6 * pow(d / vP.y, 2.0) : 0.0;   // edge ~2.3 s "older": smooth film profile
  o = vec4(max(wipe, 1e-3), max(sheen, 0.0), 0.0, 0.0);
}`;
function build(gl, vs, fs) {
  const p = gl.createProgram();
  if (!p) throw new Error("lens water program allocation failed");
  try {
    for (const [type, src] of [[gl.VERTEX_SHADER, vs], [gl.FRAGMENT_SHADER, fs]]) {
      const s = gl.createShader(type);
      if (!s) throw new Error("lens water shader allocation failed");
      try {
        gl.shaderSource(s, src);
        gl.compileShader(s);
        if (!gl.getShaderParameter(s, gl.COMPILE_STATUS)) throw new Error(gl.getShaderInfoLog(s) ?? "lens water shader failed");
        gl.attachShader(p, s);
      } finally {
        gl.deleteShader(s);
      }
    }
    gl.linkProgram(p);
    if (!gl.getProgramParameter(p, gl.LINK_STATUS)) throw new Error(gl.getProgramInfoLog(p) ?? "lens water link failed");
    const u = {};
    const n = gl.getProgramParameter(p, gl.ACTIVE_UNIFORMS);
    for (let i = 0; i < n; i++) {
      const name = gl.getActiveUniform(p, i).name;
      u[name] = gl.getUniformLocation(p, name);
    }
    return { p, u };
  } catch (error) {
    gl.deleteProgram(p);
    throw error;
  }
}
function createLensWaterGL(gl) {
  const floatOk = !!(gl.getExtension("EXT_color_buffer_float") || gl.getExtension("EXT_color_buffer_half_float"));
  let half = floatOk;
  const field = { tex: null, fbo: null }, trail = { tex: null, fbo: null };
  let fw = 0, fh = 0, aspect = 1, drained = 0, lastW = 0, lastH = 0;
  const textures2 = [null, null];
  let progs = null;
  const infoData = [1, 1, half ? 1 : FIELD8_SCALE, TIME_NORM];
  const kernelData = new Float32Array(MAX_KERNELS * 6);
  let kBuf = null, sBuf = null;
  let kVao = null, sVao = null, quadVao = null;
  function alloc(t) {
    t.tex ??= gl.createTexture();
    t.fbo ??= gl.createFramebuffer();
    if (!t.tex || !t.fbo) throw new Error("Lens water target allocation failed");
    gl.bindTexture(gl.TEXTURE_2D, t.tex);
    if (half) gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA16F, fw, fh, 0, gl.RGBA, gl.HALF_FLOAT, null);
    else gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, fw, fh, 0, gl.RGBA, gl.UNSIGNED_BYTE, null);
    for (const [k, v] of [[gl.TEXTURE_MIN_FILTER, gl.LINEAR], [gl.TEXTURE_MAG_FILTER, gl.LINEAR], [gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE], [gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE]]) gl.texParameteri(gl.TEXTURE_2D, k, v);
    gl.bindTexture(gl.TEXTURE_2D, null);
    gl.bindFramebuffer(gl.FRAMEBUFFER, t.fbo);
    gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, t.tex, 0);
    const ok = gl.checkFramebufferStatus(gl.FRAMEBUFFER) === gl.FRAMEBUFFER_COMPLETE;
    if (ok) {
      gl.clearColor(0, 0, 0, 0);
      gl.clear(gl.COLOR_BUFFER_BIT);
    }
    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    return ok;
  }
  function ensure(w, h) {
    lastW = w;
    lastH = h;
    const s = Math.min(0.5, FIELD_MAX / Math.max(w, h));
    const nw = Math.max(8, Math.round(w * s)), nh = Math.max(8, Math.round(h * s));
    aspect = w / h;
    if (field.tex && nw === fw && nh === fh) return false;
    fw = nw;
    fh = nh;
    if (!(alloc(field) && alloc(trail))) {
      if (!half) throw new Error("Lens water targets incomplete");
      half = false;
      if (!(alloc(field) && alloc(trail))) throw new Error("Lens water fallback targets incomplete");
    }
    infoData[0] = 1 / fw;
    infoData[1] = 1 / fh;
    infoData[2] = half ? 1 : FIELD8_SCALE;
    drained = 0;
    if (!progs) init();
    return true;
  }
  function init() {
    const made = [];
    try {
      const splat = build(gl, SPLAT_VERT, SPLAT_FRAG);
      made.push(splat);
      const film = build(gl, QUAD_VERT, FILM_FRAG);
      made.push(film);
      const trail2 = build(gl, TRAIL_VERT, TRAIL_FRAG);
      made.push(trail2);
      progs = { splat, film, trail: trail2 };
    } catch (error) {
      for (const p of made) gl.deleteProgram(p.p);
      throw error;
    }
    kBuf = gl.createBuffer();
    sBuf = gl.createBuffer();
    kVao = gl.createVertexArray();
    if (!kBuf || !sBuf || !kVao) throw new Error("Lens water buffer allocation failed");
    gl.bindVertexArray(kVao);
    gl.bindBuffer(gl.ARRAY_BUFFER, kBuf);
    gl.bufferData(gl.ARRAY_BUFFER, kernelData.byteLength, gl.DYNAMIC_DRAW);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 4, gl.FLOAT, false, 24, 0);
    gl.vertexAttribDivisor(0, 1);
    gl.enableVertexAttribArray(1);
    gl.vertexAttribPointer(1, 2, gl.FLOAT, false, 24, 16);
    gl.vertexAttribDivisor(1, 1);
    sVao = gl.createVertexArray();
    if (!sVao) throw new Error("Lens water vertex array allocation failed");
    gl.bindVertexArray(sVao);
    gl.bindBuffer(gl.ARRAY_BUFFER, sBuf);
    gl.bufferData(gl.ARRAY_BUFFER, MAX_SEGS * 8 * Float32Array.BYTES_PER_ELEMENT, gl.STREAM_DRAW);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 4, gl.FLOAT, false, 32, 0);
    gl.vertexAttribDivisor(0, 1);
    gl.enableVertexAttribArray(1);
    gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 32, 16);
    gl.vertexAttribDivisor(1, 1);
    quadVao = gl.createVertexArray();
    if (!quadVao) throw new Error("Lens water quad allocation failed");
    gl.bindVertexArray(null);
    gl.bindBuffer(gl.ARRAY_BUFFER, null);
  }
  return {
    ensure,
    get textures() {
      textures2[0] = field.tex;
      textures2[1] = trail.tex;
      return textures2;
    },
    // Lens-composite uniforms: [1/fw, 1/fh, decode scale, TIME_NORM].
    info: () => infoData,
    restampAll() {
      drained = 0;
    },
    clearTrail() {
      if (!trail.fbo) return;
      gl.bindFramebuffer(gl.FRAMEBUFFER, trail.fbo);
      gl.clearColor(0, 0, 0, 0);
      gl.clear(gl.COLOR_BUFFER_BIT);
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      drained = 0;
    },
    // Render both targets for the current sim state; lineY = waterline (G).
    render(sim, lineY, counters) {
      if (!progs) init();
      const programs = progs;
      const scale = half ? 1 : FIELD8_SCALE;
      gl.disable(gl.DEPTH_TEST);
      gl.disable(gl.SCISSOR_TEST);
      gl.disable(gl.CULL_FACE);
      gl.viewport(0, 0, fw, fh);
      gl.enable(gl.BLEND);
      gl.bindFramebuffer(gl.FRAMEBUFFER, field.fbo);
      gl.clearColor(0, 0, 0, 0);
      gl.clear(gl.COLOR_BUFFER_BIT);
      gl.blendEquation(gl.FUNC_ADD);
      gl.blendFunc(gl.ONE, gl.ONE);
      if (sim.time < FILM_END) {
        const f = programs.film;
        gl.useProgram(f.p);
        gl.uniform2f(f.u.uFieldRes, fw, fh);
        gl.uniform1f(f.u.uAspect, aspect);
        gl.uniform4f(f.u.uFilm, sim.time, sim.seedUnit ?? 0, lineY, scale);
        gl.bindVertexArray(quadVao);
        gl.drawArrays(gl.TRIANGLES, 0, 3);
        if (counters) counters.drawCalls++;
      }
      const n = sim.kernels(kernelData);
      if (n) {
        const s = programs.splat;
        gl.useProgram(s.p);
        gl.uniform1f(s.u.uAspect, aspect);
        gl.uniform2f(s.u.uMinR, 2.2 / fh, 0);
        gl.uniform1f(s.u.uScale, scale);
        gl.bindBuffer(gl.ARRAY_BUFFER, kBuf);
        gl.bufferSubData(gl.ARRAY_BUFFER, 0, kernelData, 0, n * 6);
        if (counters) counters.waterUploads++;
        gl.bindVertexArray(kVao);
        gl.drawArraysInstanced(gl.TRIANGLE_STRIP, 0, 4, n);
        if (counters) counters.drawCalls++;
      }
      const total = sim.segCount;
      if (total < drained) drained = 0;
      if (total > drained) {
        const t = programs.trail;
        gl.bindFramebuffer(gl.FRAMEBUFFER, trail.fbo);
        if (drained === 0) {
          gl.clearColor(0, 0, 0, 0);
          gl.clear(gl.COLOR_BUFFER_BIT);
        }
        gl.blendEquation(gl.MAX);
        gl.useProgram(t.p);
        gl.uniform1f(t.u.uAspect, aspect);
        gl.uniform1f(t.u.uMinR, 2 / fh);
        gl.bindBuffer(gl.ARRAY_BUFFER, sBuf);
        gl.bufferSubData(gl.ARRAY_BUFFER, 0, sim.segments, drained * 8, (total - drained) * 8);
        if (counters) counters.waterUploads++;
        gl.bindVertexArray(sVao);
        gl.drawArraysInstanced(gl.TRIANGLE_STRIP, 0, 4, total - drained);
        if (counters) counters.drawCalls++;
        drained = total;
      }
      gl.blendEquation(gl.FUNC_ADD);
      gl.disable(gl.BLEND);
      gl.bindVertexArray(null);
      gl.bindBuffer(gl.ARRAY_BUFFER, null);
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    },
    onContextLost() {
      field.tex = trail.tex = null;
      field.fbo = trail.fbo = null;
      kBuf = sBuf = null;
      kVao = sVao = quadVao = null;
      progs = null;
      fw = fh = drained = 0;
    },
    onContextRestored() {
      half = !!(gl.getExtension("EXT_color_buffer_float") || gl.getExtension("EXT_color_buffer_half_float"));
      if (lastW && lastH) ensure(lastW, lastH);
    },
    estimateBytes(w, h) {
      return estimateLensWaterBytes(w, h, half ? "RGBA16F" : "RGBA8");
    },
    dispose() {
      for (const t of [field, trail]) {
        if (t.fbo) gl.deleteFramebuffer(t.fbo);
        if (t.tex) gl.deleteTexture(t.tex);
        t.fbo = null;
        t.tex = null;
      }
      if (progs) for (const k of Object.keys(progs)) gl.deleteProgram(progs[k].p);
      for (const b of [kBuf, sBuf]) if (b) gl.deleteBuffer(b);
      for (const v of [kVao, sVao, quadVao]) if (v) gl.deleteVertexArray(v);
      progs = null;
      fw = fh = 0;
    }
  };
}
function estimateLensWaterBytes(width, height, format = "RGBA16F") {
  const scale = Math.min(0.5, FIELD_MAX / Math.max(width, height));
  const w = Math.max(8, Math.round(width * scale)), h = Math.max(8, Math.round(height * scale));
  return w * h * (format === "RGBA16F" ? 8 : 4) * 2;
}

// src/shader-pack/targets.ts
var TARGET_BUDGET_BYTES = {
  low: 16 * 1024 * 1024,
  balanced: 24 * 1024 * 1024,
  high: 32 * 1024 * 1024
};
var SCALE = { full: 1, half: 0.5, quarter: 0.25 };
function pixels(value) {
  return Math.max(1, Math.floor(value));
}
function targetBytes(spec, format, w, h) {
  return Math.ceil(w * h * ((format === "rgba16f" ? 8 : format === "r16f" ? 2 : 4) * (spec.mipmap ? 4 / 3 : 1) + (spec.depth ? 4 : 0))) * (spec.pingPong ? 2 : 1);
}
function planTargets(manifest, options) {
  const width = pixels(options.width), height = pixels(options.height), budget = TARGET_BUDGET_BYTES[options.quality];
  let plan;
  for (const scale of ["full", "half", "quarter"]) {
    const simWidth = pixels(width * SCALE[scale]), simHeight = pixels(height * SCALE[scale]);
    const simBytes = options.simBytes?.(simWidth, simHeight) ?? 0;
    const targets = Object.entries(manifest.targets ?? {}).map(([name, spec]) => {
      const fixed = Array.isArray(spec.size);
      const w = fixed ? spec.size[0] : pixels(width * SCALE[spec.size] * SCALE[scale]);
      const h = fixed ? spec.size[1] : pixels(height * SCALE[spec.size] * SCALE[scale]);
      const format = options.targetFormats?.[name] ?? (options.floatColorSupported ? spec.format ?? "rgba8" : "rgba8");
      return { name, spec, width: Number(w), height: Number(h), format, bytes: targetBytes(spec, format, Number(w), Number(h)) };
    });
    const fixedBytes = targets.filter((t) => Array.isArray(t.spec.size)).reduce((sum, t) => sum + t.bytes, 0);
    const viewportBytes = targets.filter((t) => !Array.isArray(t.spec.size)).reduce((sum, t) => sum + t.bytes, 0);
    const bytes2 = fixedBytes + viewportBytes + simBytes;
    plan = {
      scale,
      width,
      height,
      simWidth,
      simHeight,
      bytes: bytes2,
      fixedBytes,
      viewportBytes,
      simBytes,
      budget,
      overBudget: bytes2 > budget,
      targets,
      manifest,
      options: { ...options }
    };
    if (bytes2 <= budget) return plan;
  }
  if (!options.running) plan.refused = `Pack VRAM at quarter scale: fixed ${plan.fixedBytes} + sim ${plan.simBytes} + viewport ${plan.viewportBytes} = ${plan.bytes} bytes exceeds budget ${budget}`;
  return plan;
}
var FloatTargetIncomplete = class extends Error {
};
function createTargetSet(context, initialPlan) {
  let gl = context, plan = initialPlan, disposed = false;
  const targets = /* @__PURE__ */ new Map();
  let floatSupported = plan.options.floatColorSupported && !!gl.getExtension("EXT_color_buffer_float");
  function remove(target) {
    for (const s of target.surfaces) {
      gl.deleteFramebuffer(s.framebuffer);
      gl.deleteTexture(s.texture);
      if (s.depth) gl.deleteRenderbuffer(s.depth);
    }
  }
  function allocate(p) {
    const surfaces = [];
    let index = 0, mipmap = false;
    const filter = p.spec.filter === "nearest" ? gl.NEAREST : gl.LINEAR;
    const mipFilter = p.spec.filter === "nearest" ? gl.NEAREST_MIPMAP_NEAREST : gl.LINEAR_MIPMAP_LINEAR;
    const target = {
      spec: p.spec,
      surfaces,
      get current() {
        return surfaces[index];
      },
      get previous() {
        return surfaces[surfaces.length === 2 ? 1 - index : 0];
      },
      swap() {
        if (surfaces.length === 2) index = 1 - index;
      },
      setMipmap(enabled) {
        if (mipmap === enabled) return;
        mipmap = enabled;
        for (const s of surfaces) {
          gl.bindTexture(gl.TEXTURE_2D, s.texture);
          if (enabled) gl.generateMipmap(gl.TEXTURE_2D);
          gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, enabled ? mipFilter : filter);
        }
      },
      regenerateMipmap() {
        if (!mipmap) return;
        gl.bindTexture(gl.TEXTURE_2D, target.current.texture);
        gl.generateMipmap(gl.TEXTURE_2D);
      }
    };
    try {
      for (let i = 0; i < (p.spec.pingPong ? 2 : 1); i++) {
        const texture = gl.createTexture();
        if (!texture) throw new Error("Target texture allocation failed");
        const framebuffer = gl.createFramebuffer();
        if (!framebuffer) {
          gl.deleteTexture(texture);
          throw new Error("Target framebuffer allocation failed");
        }
        const s = { texture, framebuffer, depth: null, width: p.width, height: p.height, format: p.format };
        surfaces.push(s);
        gl.bindTexture(gl.TEXTURE_2D, texture);
        gl.texImage2D(
          gl.TEXTURE_2D,
          0,
          p.format === "rgba16f" ? gl.RGBA16F : p.format === "r16f" ? gl.R16F : gl.RGBA8,
          p.width,
          p.height,
          0,
          p.format === "r16f" ? gl.RED : gl.RGBA,
          p.format === "rgba8" ? gl.UNSIGNED_BYTE : gl.HALF_FLOAT,
          null
        );
        gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, filter);
        gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, filter);
        for (const axis of [gl.TEXTURE_WRAP_S, gl.TEXTURE_WRAP_T]) {
          gl.texParameteri(gl.TEXTURE_2D, axis, p.spec.wrap === "repeat" ? gl.REPEAT : gl.CLAMP_TO_EDGE);
        }
        gl.bindFramebuffer(gl.FRAMEBUFFER, framebuffer);
        gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, texture, 0);
        if (p.spec.depth) {
          s.depth = gl.createRenderbuffer();
          if (!s.depth) throw new Error("Target depth allocation failed");
          gl.bindRenderbuffer(gl.RENDERBUFFER, s.depth);
          gl.renderbufferStorage(gl.RENDERBUFFER, gl.DEPTH_COMPONENT24, p.width, p.height);
          gl.framebufferRenderbuffer(gl.FRAMEBUFFER, gl.DEPTH_ATTACHMENT, gl.RENDERBUFFER, s.depth);
        }
        if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE) {
          if (p.format !== "rgba8" && !gl.isContextLost()) throw new FloatTargetIncomplete();
          throw new Error("Pack render target is incomplete");
        }
      }
      target.setMipmap(p.spec.mipmap === true);
      return target;
    } catch (error) {
      remove(target);
      throw error;
    }
  }
  function update(width, height) {
    if (disposed) throw new Error("Target set is disposed");
    for (; ; ) {
      const targetFormats = Object.fromEntries([...targets].filter(([, t]) => Array.isArray(t.spec.size)).map(([name, t]) => [name, t.current.format]));
      const next = planTargets(plan.manifest, { ...plan.options, width, height, floatColorSupported: floatSupported, targetFormats });
      if (next.overBudget) throw new Error(next.refused ?? "Running target plan exceeds the VRAM budget; retain existing targets");
      const made = /* @__PURE__ */ new Map();
      try {
        for (const p of next.targets) {
          const existing = targets.get(p.name);
          if (existing && (Array.isArray(p.spec.size) || existing.current.width === p.width && existing.current.height === p.height && existing.current.format === p.format)) continue;
          made.set(p.name, allocate(p));
        }
      } catch (error) {
        for (const t of made.values()) remove(t);
        if (error instanceof FloatTargetIncomplete && floatSupported) {
          floatSupported = false;
          continue;
        }
        throw error;
      }
      let bytes2 = next.simBytes;
      for (const p of next.targets) {
        const t = made.get(p.name) ?? targets.get(p.name);
        bytes2 += targetBytes(p.spec, t.current.format, p.width, p.height);
      }
      if (bytes2 > next.budget) {
        for (const t of made.values()) remove(t);
        throw new Error("Retained fixed targets exceed the VRAM budget");
      }
      for (const [name, t] of made) {
        const old = targets.get(name);
        if (old) remove(old);
        targets.set(name, t);
      }
      plan = { ...next, bytes: bytes2 };
      return plan;
    }
  }
  update(plan.width, plan.height);
  return {
    targets,
    get plan() {
      return plan;
    },
    get bytes() {
      return plan.bytes;
    },
    resize: update,
    reconfigure(next) {
      if (next.overBudget) return next;
      const previous = plan;
      plan = next;
      try {
        return update(next.width, next.height);
      } catch (error) {
        plan = previous;
        throw error;
      }
    },
    dispose() {
      if (disposed) return;
      for (const t of targets.values()) remove(t);
      targets.clear();
      disposed = true;
    },
    onContextLost() {
      targets.clear();
    },
    rebuild(restored = gl) {
      targets.clear();
      gl = restored;
      disposed = false;
      floatSupported = initialPlan.options.floatColorSupported && !!gl.getExtension("EXT_color_buffer_float");
      return update(plan.width, plan.height);
    }
  };
}

// src/shader-pack/expr.ts
var OP = {
  literal: 0,
  load: 1,
  neg: 2,
  not: 3,
  abs: 4,
  add: 5,
  sub: 6,
  mul: 7,
  div: 8,
  eq: 9,
  ne: 10,
  lt: 11,
  gt: 12,
  le: 13,
  ge: 14,
  and: 15,
  or: 16,
  min: 17,
  max: 18
};
var BINARY = {
  "+": OP.add,
  "-": OP.sub,
  "*": OP.mul,
  "/": OP.div,
  "==": OP.eq,
  "!=": OP.ne,
  "<": OP.lt,
  ">": OP.gt,
  "<=": OP.le,
  ">=": OP.ge,
  "&&": OP.and,
  "||": OP.or
};
var SPACE = /[\u0009-\u000d\u0020\u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]/u;
var letter = (c) => /^[A-Za-z_]$/.test(c);
var digit = (c) => /^[0-9]$/.test(c);
var Parser = class {
  source;
  pos = 0;
  token = "";
  kind = "";
  identifiers = [];
  instructions = [];
  constructor(source) {
    this.source = source;
  }
  fail(message) {
    const byte = new TextEncoder().encode(this.source.slice(0, this.pos)).length;
    throw new SyntaxError(message + " at byte " + byte);
  }
  next() {
    this.token = this.kind = "";
    while (this.pos < this.source.length && SPACE.test(this.source[this.pos])) this.pos++;
    if (this.pos === this.source.length) return;
    const start = this.pos, c = this.source[this.pos];
    if (letter(c)) {
      this.pos++;
      while (letter(this.source[this.pos] ?? "") || digit(this.source[this.pos] ?? "")) this.pos++;
      this.kind = "ident";
    } else if (digit(c) || c === ".") {
      let digits = 0;
      while (digit(this.source[this.pos] ?? "")) {
        this.pos++;
        digits++;
      }
      if (this.source[this.pos] === ".") {
        this.pos++;
        while (digit(this.source[this.pos] ?? "")) {
          this.pos++;
          digits++;
        }
      }
      if (!digits) this.fail("expected decimal number");
      if (this.source[this.pos] === "e" || this.source[this.pos] === "E") {
        this.pos++;
        if (this.source[this.pos] === "+" || this.source[this.pos] === "-") this.pos++;
        const exponent = this.pos;
        while (digit(this.source[this.pos] ?? "")) this.pos++;
        if (exponent === this.pos) this.fail("expected exponent");
      }
      this.kind = "number";
    } else {
      this.pos++;
      const two = this.source.slice(start, this.pos + 1);
      if (["||", "&&", "==", "!=", "<=", ">="].includes(two)) this.pos++;
      else if (!"()+-*/!,<>".includes(c)) this.fail("invalid character");
    }
    this.token = this.source.slice(start, this.pos);
  }
  take(token) {
    if (this.token !== token) return false;
    this.next();
    return true;
  }
  emit(op, operand = 0) {
    this.instructions.push(op, operand);
  }
  binary(level, operators) {
    this.level(level);
    while (operators.includes(this.token)) {
      const op = BINARY[this.token];
      this.next();
      this.level(level);
      this.emit(op);
    }
  }
  level(level) {
    switch (level) {
      case 0:
        this.binary(1, ["||"]);
        break;
      case 1:
        this.binary(2, ["&&"]);
        break;
      case 2:
        this.level(3);
        if (["==", "!=", "<", ">", "<=", ">="].includes(this.token)) {
          const op = BINARY[this.token];
          this.next();
          this.level(3);
          this.emit(op);
        }
        break;
      case 3:
        this.binary(4, ["+", "-"]);
        break;
      case 4:
        this.binary(5, ["*", "/"]);
        break;
      default:
        this.unary();
    }
  }
  unary() {
    if (this.token === "!" || this.token === "-") {
      const op = this.token === "!" ? OP.not : OP.neg;
      this.next();
      this.unary();
      this.emit(op);
      return;
    }
    if (this.take("(")) {
      this.level(0);
      if (!this.take(")")) this.fail("expected closing parenthesis");
      return;
    }
    if (this.kind === "number") {
      this.emit(OP.literal, Number(this.token));
      this.next();
      return;
    }
    if (this.kind !== "ident") this.fail("expected expression");
    const name = this.token;
    this.next();
    if (!this.take("(")) {
      this.emit(OP.load, this.identifiers.length);
      this.identifiers.push(name);
      return;
    }
    const arity = name === "abs" ? 1 : name === "min" || name === "max" ? 2 : 0;
    if (!arity) this.fail("unknown function " + name);
    let count = 1;
    this.level(0);
    while (this.take(",")) {
      count++;
      this.level(0);
    }
    if (!this.take(")")) this.fail("expected closing parenthesis");
    if (count !== arity) this.fail("wrong function argument count");
    this.emit(name === "abs" ? OP.abs : name === "min" ? OP.min : OP.max);
  }
};
function parseExpression(source, identifiers) {
  if ([...source].length > PACK_LIMITS.maxExprLength) {
    throw new SyntaxError("expression exceeds " + PACK_LIMITS.maxExprLength + " characters");
  }
  const parser = new Parser(source);
  parser.next();
  parser.level(0);
  if (parser.token !== "") parser.fail("unexpected token");
  if (identifiers) for (const name of parser.identifiers) {
    if (!identifiers.has(name)) throw new SyntaxError("unknown or unavailable identifier: " + name);
  }
  return { identifiers: parser.identifiers, instructions: parser.instructions };
}
function compileExpression(source, slots) {
  const parsed = parseExpression(source, new Set(slots.keys()));
  const instructions = new Float64Array(parsed.instructions);
  let slotCount = 0;
  for (let i = 0; i < instructions.length; i += 2) {
    if (instructions[i] !== OP.load) continue;
    const slot = slots.get(parsed.identifiers[instructions[i + 1]]);
    if (!Number.isSafeInteger(slot) || slot < 0) throw new RangeError("invalid expression slot");
    instructions[i + 1] = slot;
    slotCount = Math.max(slotCount, slot + 1);
  }
  return { instructions, stack: new Float64Array(instructions.length / 2), slotCount };
}
function evaluateExpression(program, values) {
  if (values.length < program.slotCount) throw new RangeError("expression slot table is too short");
  const code = program.instructions, stack = program.stack;
  let top = 0;
  for (let i = 0; i < code.length; i += 2) {
    const op = code[i], operand = code[i + 1];
    let result;
    if (op === OP.literal || op === OP.load) {
      result = op === OP.literal ? operand : values[operand];
    } else if (op <= OP.abs) {
      const a = stack[--top];
      result = op === OP.neg ? -a : op === OP.not ? Number(a === 0) : Math.abs(a);
    } else {
      const b = stack[--top], a = stack[--top];
      switch (op) {
        case OP.add:
          result = a + b;
          break;
        case OP.sub:
          result = a - b;
          break;
        case OP.mul:
          result = a * b;
          break;
        case OP.div:
          result = b === 0 ? 0 : a / b;
          break;
        case OP.eq:
          result = Number(a === b);
          break;
        case OP.ne:
          result = Number(a !== b);
          break;
        case OP.lt:
          result = Number(a < b);
          break;
        case OP.gt:
          result = Number(a > b);
          break;
        case OP.le:
          result = Number(a <= b);
          break;
        case OP.ge:
          result = Number(a >= b);
          break;
        case OP.and:
          result = Number(a !== 0 && b !== 0);
          break;
        case OP.or:
          result = Number(a !== 0 || b !== 0);
          break;
        case OP.min:
          result = Math.min(a, b);
          break;
        default:
          result = Math.max(a, b);
      }
    }
    stack[top++] = Number.isNaN(result) ? 0 : result;
  }
  return stack[0];
}

// src/shader-pack/validate-context.ts
var matches = (pattern, value) => pattern.exec(value)?.[0] === value;
var MANIFEST = "shader-pack.json";
var own = (o, key) => Object.hasOwn(o, key);
var string = (v) => typeof v === "string" ? v : "";
var object = (v) => v !== null && typeof v === "object" && !Array.isArray(v) ? v : null;
var fields = (v) => object(v) ?? {};
var array = (v) => Array.isArray(v) ? v : [];
var numeric = (v) => typeof v === "number" && Number.isFinite(v);
var range = (v, low, high, integral = false) => numeric(v) && v >= low && v <= high && (!integral || Number.isInteger(v));
var vector = (v, n, low = -Number.MAX_VALUE, high = Number.MAX_VALUE, integral = false) => Array.isArray(v) && v.length === n && v.every((x) => range(x, low, high, integral));
var keys = (o) => Object.keys(o).sort();
var extension = (name) => {
  const last = name.slice(name.lastIndexOf("/") + 1);
  const dot = last.lastIndexOf(".");
  return dot < 0 ? "" : last.slice(dot);
};
var encoder = new TextEncoder();
var bytes = (text) => encoder.encode(text).length;
function parseJSON(text) {
  return JSON.parse(text, (_key, value) => {
    if (typeof value === "number" && !Number.isFinite(value)) throw new SyntaxError("number overflows float64");
    return value;
  });
}
var ValidationContext = class {
  issues = [];
  files = /* @__PURE__ */ new Map();
  targets = {};
  textures = {};
  identifiers = /* @__PURE__ */ new Set();
  signals = /* @__PURE__ */ new Set();
  allSignals = /* @__PURE__ */ new Set();
  simOutputs = /* @__PURE__ */ new Set();
  budget = 0;
  issue(code, path, file, message) {
    this.issues.push({ code, path, file, message });
  }
  bad(code, path, message) {
    this.issue(code, path, MANIFEST, message);
  }
  object(value, code, path) {
    const obj = object(value);
    if (!obj) this.bad(code, path, "expected an object");
    return obj ?? {};
  }
  collection(root, key, code, cap) {
    if (!own(root, key)) return {};
    const obj = this.object(root[key], code, key);
    if (cap >= 0 && keys(obj).length > cap) this.bad(code, key, "collection exceeds " + cap + " entries");
    for (const name of keys(obj)) if (!matches(NAME_PATTERN, name)) this.bad("name", key + "." + name, "invalid member name");
    return obj;
  }
  optionalRange(obj, key, code, path, low, high, integral = false) {
    if (own(obj, key) && !range(obj[key], low, high, integral)) this.bad(code, path + "." + key, "number outside permitted range");
  }
  optionalBool(obj, key, code, path) {
    if (own(obj, key) && typeof obj[key] !== "boolean") this.bad(code, path + "." + key, "expected a boolean");
  }
  enum(obj, key, code, path, required, ...options) {
    if (!own(obj, key) && !required) return;
    if (!options.includes(string(obj[key]))) this.bad(code, path + "." + key, "unknown or missing enum value");
  }
  expression(value, path, earlierOnly = false) {
    if (typeof value !== "string") {
      this.bad("expr", path, "expected an expression string");
      return;
    }
    let names;
    try {
      names = parseExpression(value).identifiers;
    } catch (error) {
      this.bad("expr", path, error.message);
      return;
    }
    for (const name of names) if (!this.identifiers.has(name)) {
      this.bad(earlierOnly && this.allSignals.has(name) ? "signals" : "expr", path, "unknown or unavailable identifier: " + name);
      return;
    }
  }
  fileReference(value, path, ...extensions) {
    const name = string(value);
    if (!matches(FILE_NAME_PATTERN, name) || bytes(name) > MAX_FILE_NAME_LENGTH || !extensions.includes(extension(name))) {
      this.bad("file_name", path, "invalid file name or extension for this role");
      return "";
    }
    if (!this.files.has(name)) {
      this.issue("file_missing", path, name, "referenced file is missing");
      return "";
    }
    return name;
  }
  validateFiles(files, manifestText) {
    if (files.length > PACK_LIMITS.maxFiles) this.bad("file_count", "", "pack contains more than 64 files");
    let total = 0;
    for (const raw of files) {
      const file = raw.name === MANIFEST ? { ...raw, text: manifestText } : raw;
      if (!matches(FILE_NAME_PATTERN, file.name) || bytes(file.name) > MAX_FILE_NAME_LENGTH) this.issue("file_name", "", file.name, "invalid flat file name");
      if (this.files.has(file.name)) this.issue("file_name", "", file.name, "duplicate file name");
      this.files.set(file.name, file);
      let cap = 0;
      switch (extension(file.name)) {
        case ".glsl":
          cap = PACK_LIMITS.maxGlslBytes;
          break;
        case ".json":
          cap = file.name === MANIFEST ? PACK_LIMITS.maxManifestBytes : PACK_LIMITS.maxJsonDataBytes;
          if (file.name !== MANIFEST) {
            try {
              JSON.parse(file.text ?? "");
            } catch {
              this.issue("data_file", "", file.name, "data file must contain JSON");
            }
          }
          break;
        case ".png":
        case ".webp":
          cap = PACK_LIMITS.maxImageBytes;
          break;
        default:
          this.issue("file_type", "", file.name, "unsupported file type or directory");
      }
      const size = Math.max(file.size, bytes(file.text ?? ""));
      if (file.size < 0 || cap > 0 && size > cap) this.issue("file_size", "", file.name, "file exceeds its byte cap");
      total += Math.min(Math.max(size, 0), PACK_LIMITS.maxPackBytes + 1);
    }
    if (total > PACK_LIMITS.maxPackBytes) this.bad("pack_size", "", "pack exceeds 4 MiB");
  }
};

// src/shader-pack/validate-fields.ts
function validateParams(v, params, reserved) {
  for (const name of keys(params)) {
    const path = "params." + name, p = v.object(params[name], "params", path), typ = string(p.type);
    if (reserved.has(name)) v.bad("signals", path, "parameter collides with the engine or simulation namespace");
    let valid = false;
    switch (typ) {
      case "float":
      case "int":
        valid = range(p.default, -Number.MAX_VALUE, Number.MAX_VALUE, typ === "int");
        break;
      case "bool":
        valid = typeof p.default === "boolean";
        break;
      case "vec2":
      case "vec3":
      case "vec4":
        valid = vector(p.default, Number(typ[3]));
        break;
      case "color":
        valid = vector(p.default, 3, 0, 1);
        break;
      default:
        v.bad("params", path + ".type", "unknown parameter type");
    }
    if (!valid) v.bad("params", path + ".default", "default does not match parameter type");
    for (const key of ["min", "max", "step"]) v.optionalRange(p, key, "params", path, -Number.MAX_VALUE, Number.MAX_VALUE);
    if (own(p, "label") && typeof p.label !== "string") v.bad("params", path + ".label", "expected a string");
    if (["float", "int", "bool"].includes(typ)) v.identifiers.add(name);
  }
}
function knots(v, value, path) {
  if (!Array.isArray(value) || value.length < 2 || value.length > PACK_LIMITS.maxKnots) {
    v.bad("camera", path, "expected 2..16 knots");
    return;
  }
  let previous = -Infinity;
  for (const [i, knot] of value.entries()) {
    if (!vector(knot, 2)) {
      v.bad("camera", path + "[" + i + "]", "expected an [x, y] knot");
      continue;
    }
    const x = knot[0];
    if (x <= previous) v.bad("camera", path + "[" + i + "]", "knot x coordinates must strictly increase");
    previous = x;
  }
}
function validateCamera(v, root) {
  if (!own(root, "camera")) return;
  const camera = v.object(root.camera, "camera", "camera");
  if (own(camera, "companionStage")) {
    const path = "camera.companionStage", c = v.object(camera.companionStage, "camera", path);
    v.enum(c, "source", "camera", path, true, "screens", "progress");
    if (own(c, "clampMax") && (!numeric(c.clampMax) || c.clampMax <= 0)) v.bad("camera", path + ".clampMax", "clampMax must be positive");
    knots(v, c.altitudeKnots, path + ".altitudeKnots");
    if (own(c, "pitchKnots")) knots(v, c.pitchKnots, path + ".pitchKnots");
    v.optionalRange(c, "pointerYawDeg", "camera", path, 0, 30);
  }
  if (own(camera, "gallery")) {
    const path = "camera.gallery", c = v.object(camera.gallery, "camera", path);
    if (own(c, "eye") && !vector(c.eye, 3)) v.bad("camera", path + ".eye", "expected three coordinates");
    for (const key of ["yawDeg", "pitchDeg"]) v.optionalRange(c, key, "camera", path, -Number.MAX_VALUE, Number.MAX_VALUE);
    v.optionalRange(c, "fovYDeg", "camera", path, 10, 120);
    v.optionalRange(c, "pointerYawDeg", "camera", path, 0, 30);
    v.optionalRange(c, "pointerPitchDeg", "camera", path, 0, 30);
    v.optionalRange(c, "idleBobMeters", "camera", path, 0, 1);
  }
}
function validateTargets(v) {
  for (const name of keys(v.targets)) {
    const path = "targets." + name, t = v.object(v.targets[name], "targets", path);
    if (!["full", "half", "quarter"].includes(string(t.size)) && !vector(t.size, 2, 1, PACK_LIMITS.maxFixedTargetSize, true)) {
      v.bad("targets", path + ".size", "expected full/half/quarter or fixed integer dimensions 1..4096");
    }
    v.enum(t, "format", "targets", path, false, "rgba8", "rgba16f", "r16f");
    v.enum(t, "filter", "targets", path, false, "linear", "nearest");
    v.enum(t, "wrap", "targets", path, false, "clamp", "repeat");
    v.optionalBool(t, "depth", "targets", path);
    v.optionalBool(t, "pingPong", "targets", path);
    if (own(t, "mipmap") && typeof t.mipmap !== "boolean") v.expression(t.mipmap, path + ".mipmap");
    v.budget += t.pingPong === true ? 2 : 1;
  }
}
function validateTextures(v) {
  for (const name of keys(v.textures)) {
    const path = "textures." + name, t = v.object(v.textures[name], "textures", path);
    v.fileReference(t.file, path + ".file", ".png", ".webp");
    v.enum(t, "filter", "textures", path, false, "linear", "nearest");
    v.enum(t, "wrap", "textures", path, false, "clamp", "repeat");
    v.optionalBool(t, "mipmap", "textures", path);
  }
}
function validateSignals(v, root, params, reserved) {
  if (!own(root, "signals")) return;
  const signals = array(root.signals);
  if (!Array.isArray(root.signals) || signals.length > PACK_LIMITS.maxSignals) v.bad("signals", "signals", "expected an ordered array with at most 32 signals");
  for (const raw of signals) {
    const s = fields(raw), name = string(s.name);
    v.allSignals.add(name);
    if (s.type === "edge") v.allSignals.add(name + "_epoch");
  }
  const seen = /* @__PURE__ */ new Set();
  for (const [i, raw] of signals.entries()) {
    const path = "signals[" + i + "]", s = v.object(raw, "signals", path), name = string(s.name);
    if (!matches(NAME_PATTERN, name) || seen.has(name)) v.bad("name", path + ".name", "invalid or duplicate signal name");
    seen.add(name);
    const names = s.type === "edge" ? [name, name + "_epoch"] : [name];
    for (const n of names) if (reserved.has(n) || own(params, n) || v.signals.has(n)) {
      v.bad("signals", path + ".name", "signal collides with an existing identifier");
    }
    switch (s.type) {
      case "edge":
        v.expression(s.input, path + ".input", true);
        if (!numeric(s.threshold)) v.bad("signals", path + ".threshold", "expected a number");
        v.enum(s, "direction", "signals", path, false, "rising", "falling", "both");
        break;
      case "latch":
        v.expression(s.trigger, path + ".trigger", true);
        if (!numeric(s.durationMs) || s.durationMs <= 0 || s.durationMs > 6e5) v.bad("signals", path + ".durationMs", "duration must be positive and at most 600000 ms");
        break;
      case "spring":
        v.expression(s.target, path + ".target", true);
        if (!numeric(s.frequencyHz) || s.frequencyHz <= 0) v.bad("signals", path + ".frequencyHz", "frequency must be positive");
        v.optionalRange(s, "damping", "signals", path, 0, Number.MAX_VALUE);
        break;
      case "expr":
        v.expression(s.expr, path + ".expr", true);
        break;
      default:
        v.bad("signals", path + ".type", "unknown signal type");
    }
    for (const n of names) {
      v.signals.add(n);
      v.identifiers.add(n);
    }
  }
}
function validateCadence(v, root) {
  if (!own(root, "cadence")) return;
  const c = v.object(root.cadence, "cadence", "cadence");
  v.expression(c.activeWhen, "cadence.activeWhen");
  if (!range(c.activeFps, 1, 60)) v.bad("cadence", "cadence.activeFps", "active FPS must be 1..60");
  if (!range(c.idleFps, 1, numeric(c.activeFps) ? c.activeFps : 0)) v.bad("cadence", "cadence.idleFps", "idle FPS must be 1..activeFps");
}
function validateLifecycle(v, value, path) {
  const l = v.object(value, "lifecycle", path);
  v.enum(l, "mode", "lifecycle", path, false, "once", "on-change", "always", "interval");
  if (l.mode === "interval" && !range(l.intervalMs, 16, 6e5)) v.bad("lifecycle", path + ".intervalMs", "interval mode requires intervalMs in 16..600000");
  else v.optionalRange(l, "intervalMs", "lifecycle", path, 16, 6e5);
  v.optionalRange(l, "cooldownMs", "lifecycle", path, 0, 6e5);
  if (own(l, "when")) v.expression(l.when, path + ".when");
  const watch = array(l.watch), invalidate = array(l.invalidateOn);
  if (own(l, "watch") && !Array.isArray(l.watch)) v.bad("lifecycle", path + ".watch", "expected a watch array");
  for (const [i, raw] of watch.entries()) {
    const f = path + ".watch[" + i + "]", w = v.object(raw, "lifecycle", f);
    if (!v.identifiers.has(string(w.var))) v.bad("reference", f + ".var", "watch variable is not a declared identifier");
    v.optionalRange(w, "epsilon", "lifecycle", f, 0, Number.MAX_VALUE);
  }
  if (own(l, "invalidateOn") && !Array.isArray(l.invalidateOn)) v.bad("lifecycle", path + ".invalidateOn", "expected a signal-name array");
  for (const [i, name] of invalidate.entries()) if (!v.signals.has(string(name))) v.bad("reference", path + ".invalidateOn[" + i + "]", "invalidation requires a declared or simulation signal");
  if (l.mode === "on-change" && !watch.length && !invalidate.length) v.bad("lifecycle", path, "on-change mode requires watch or invalidateOn");
}

// src/shader-pack/validate-passes.ts
function passTarget(v, p, path, required, composite = false) {
  if (!own(p, "target")) {
    if (composite) return "screen";
    if (required) v.bad("passes", path + ".target", "target is required");
    return "";
  }
  const target = string(p.target);
  if (target === "" || composite && target !== "screen") {
    v.bad("passes", path + ".target", "invalid target (composite must write screen)");
    return "";
  }
  if (target !== "screen" && !own(v.targets, target)) v.bad("reference", path + ".target", "undeclared target");
  return target;
}
function requireDepth(v, target, path) {
  if (target === "screen" || fields(v.targets[target]).depth !== true) v.bad("reference", path, "depth requires a declared target with depth enabled");
}
function inputReference(v, value, path) {
  const parts = string(value).split(":"), name = parts[1] ?? "";
  let valid = false;
  if (parts.length === 2 || parts.length === 3 && parts[2] === "prev") {
    switch (parts[0]) {
      case "target":
        valid = own(v.targets, name) && (parts.length === 2 || fields(v.targets[name]).pingPong === true);
        break;
      case "texture":
        valid = own(v.textures, name) && parts.length === 2;
        break;
      case "sim":
        valid = v.simOutputs.has(name) && parts.length === 2;
        break;
    }
  }
  if (!valid) v.bad("reference", path, "invalid or undeclared sampler source");
}
function drawFields(v, p, path, typ) {
  const target = passTarget(v, p, path, typ !== "composite", typ === "composite");
  for (const key of ["vert", "frag"]) {
    if (!own(p, key)) {
      if (key === "frag" || typ === "mesh") v.bad("passes", path + "." + key, "shader file is required");
    } else v.fileReference(p[key], path + "." + key, ".glsl");
  }
  v.enum(p, "depth", "passes", path, false, "off", "always", "less", "lequal");
  v.enum(p, "blend", "passes", path, false, "none", "alpha", "additive", "max");
  v.enum(p, "cull", "passes", path, false, "none", "back", "front");
  v.optionalBool(p, "depthWrite", "passes", path);
  v.optionalBool(p, "colorWrite", "passes", path);
  if (own(p, "depth") && p.depth !== "off") requireDepth(v, target, path + ".depth");
  if (own(p, "clear")) {
    const c = v.object(p.clear, "passes", path + ".clear");
    if (own(c, "color") && !vector(c.color, 4)) v.bad("passes", path + ".clear.color", "expected four color components");
    v.optionalBool(c, "depth", "passes", path + ".clear");
    if (c.depth === true) requireDepth(v, target, path + ".clear.depth");
  }
  if (own(p, "inputs")) {
    const inputs = v.object(p.inputs, "passes", path + ".inputs");
    for (const uniform of keys(inputs)) {
      const f = path + ".inputs." + uniform;
      if (!matches(/^u[A-Z][A-Za-z0-9_]{0,31}$/, uniform) || uniform.startsWith("uWs") || uniform.startsWith("uParam_")) v.bad("passes", f, "invalid or reserved sampler uniform");
      inputReference(v, inputs[uniform], f);
    }
  }
  return target;
}
function meshData(v, name, geometry) {
  const bad = (path, message) => v.issue("data_file", path, name, message);
  let obj;
  try {
    obj = object(parseJSON(v.files.get(name).text ?? ""));
  } catch {
    obj = null;
  }
  if (!obj) {
    bad("", "mesh data must be a JSON object");
    return;
  }
  const widths = obj.widths;
  if (!Array.isArray(widths) || widths.length < 1 || widths.length > 8) {
    bad("widths", "expected 1..8 attribute widths");
    return;
  }
  let stride = 0;
  for (const width of widths) {
    if (!range(width, 1, 4, true)) {
      bad("widths", "attribute widths must be integers in 1..4");
      return;
    }
    stride += width;
  }
  const data = obj.data;
  if (!Array.isArray(data) || data.length % stride !== 0) {
    bad("data", "data length must be an integral number of records");
    return;
  }
  for (const component of data) if (!numeric(component)) {
    bad("data", "attribute data must contain finite numbers");
    break;
  }
  const count = data.length / stride, cap = geometry ? PACK_LIMITS.maxMeshVertices : PACK_LIMITS.maxMeshInstances;
  if (count > cap) v.issue("budget", "data", name, "mesh data exceeds its record budget");
  if (!geometry) {
    if (count === 0) bad("data", "instance data must contain at least one record");
    return;
  }
  const indices = obj.indices;
  if (!Array.isArray(indices) || indices.length % 3 !== 0) {
    bad("indices", "indices must be a triangle array");
    return;
  }
  for (const index of indices) if (!range(index, 0, Math.min(count - 1, 65535), true)) {
    bad("indices", "indices must be uint16 values below vertex count");
    break;
  }
}
function mesh(v, p, path) {
  const topology = string(p.topology);
  v.enum(p, "topology", "passes", path, true, "grid", "blade", "ribbon", "billboard", "box", "sphere", "cylinder", "points", "indexed");
  const params = own(p, "topologyParams") ? v.object(p.topologyParams, "passes", path + ".topologyParams") : {};
  const paramPath = path + ".topologyParams";
  let valid = true;
  switch (topology) {
    case "grid":
      valid = vector(params.cells, 2, 1, 255, true);
      break;
    case "blade":
    case "ribbon":
      v.optionalRange(params, "segments", "passes", paramPath, 1, 64, true);
      break;
    case "sphere": {
      const segments = array(params.segments);
      valid = segments.length === 2 && range(segments[0], 3, 128, true) && range(segments[1], 2, 64, true);
      break;
    }
    case "cylinder":
      valid = range(params.segments, 3, 128, true);
      v.optionalBool(params, "caps", "passes", paramPath);
      break;
    case "points":
      valid = range(params.count, 1, PACK_LIMITS.maxMeshInstances, true);
      break;
  }
  if (!valid) v.bad("passes", paramPath, "missing or out-of-range topology parameters");
  if (own(p, "instances")) {
    if (numeric(p.instances) && p.instances > PACK_LIMITS.maxMeshInstances) v.bad("budget", path + ".instances", "instance count exceeds 16384");
    else if (!range(p.instances, 1, PACK_LIMITS.maxMeshInstances, true)) v.bad("passes", path + ".instances", "instance count must be a positive integer");
  }
  for (const key of ["geometry", "instanceData"]) {
    if (topology !== "indexed") {
      if (own(p, key)) v.bad("passes", path + "." + key, "data files require indexed topology");
      continue;
    }
    if (!own(p, key)) {
      if (key === "geometry") v.bad("passes", path + ".geometry", "indexed topology requires geometry");
      continue;
    }
    const name = v.fileReference(p[key], path + "." + key, ".json");
    if (name !== "") meshData(v, name, key === "geometry");
  }
}
function validatePasses(v, value) {
  const passes = array(value);
  if (!Array.isArray(value) || !passes.length || passes.length > PACK_LIMITS.maxPasses) v.bad("passes", "passes", "expected 1..8 passes");
  const seen = /* @__PURE__ */ new Set();
  let simCount = 0, skyCount = 0, writesScreen = false;
  for (const [i, raw] of passes.entries()) {
    const path = "passes[" + i + "]", p = v.object(raw, "passes", path), id = string(p.id);
    if (!matches(PASS_ID_PATTERN, id) || seen.has(id)) v.bad("passes", path + ".id", "invalid or duplicate pass id");
    seen.add(id);
    if (own(p, "lifecycle")) validateLifecycle(v, p.lifecycle, path + ".lifecycle");
    const typ = string(p.type);
    switch (typ) {
      case "init":
      case "bake":
      case "tiled":
      case "buffer":
      case "mesh":
      case "composite": {
        const target = drawFields(v, p, path, typ);
        writesScreen ||= target === "screen";
        if (typ === "tiled") {
          if (!vector(p.tiles, 2, 1, 16, true)) v.bad("passes", path + ".tiles", "tiles must be two integers in 1..16");
          v.optionalRange(p, "budgetMs", "passes", path, 0.25, 8);
          v.optionalBool(p, "reproject", "passes", path);
          if (fields(v.targets[target]).pingPong !== true) v.bad("reference", path + ".target", "tiled passes require a ping-pong target");
        }
        if (typ === "mesh") mesh(v, p, path);
        break;
      }
      case "sim":
        if (++simCount > 1) v.bad("passes", path, "only one simulation pass is permitted");
        if (!Object.hasOwn(SIM_PRESETS, string(p.preset))) v.bad("sim_preset", path + ".preset", "unknown simulation preset");
        if (own(p, "params")) {
          const params = v.object(p.params, "passes", path + ".params");
          for (const key of keys(params)) if (!numeric(params[key])) v.bad("passes", path + ".params." + key, "simulation parameters must be numbers");
        }
        break;
      case "ws-sky":
        if (++skyCount > 1) v.bad("passes", path, "only one sky pass is permitted");
        v.enum(p, "profile", "passes", path, true, "rail-compact", "full");
        v.enum(p, "layers", "passes", path, true, "ground", "cirrus");
        v.optionalBool(p, "draw", "passes", path);
        if (p.draw === true || own(p, "target")) {
          const target = passTarget(v, p, path, true);
          writesScreen ||= p.draw === true && target === "screen";
        }
        break;
      case "ws-precip": {
        if (!skyCount) v.bad("passes", path, "precipitation requires an earlier sky pass");
        const target = passTarget(v, p, path, true);
        writesScreen ||= target === "screen";
        v.optionalBool(p, "depth", "passes", path);
        if (p.depth === true) requireDepth(v, target, path + ".depth");
        for (const key of ["camera", "lens"]) if (own(p, key)) {
          const items = p[key];
          if (!Array.isArray(items) || items.length !== 3) {
            v.bad("passes", path + "." + key, "expected three camera/lens values");
            continue;
          }
          for (const [j, item] of items.entries()) {
            if (numeric(item)) continue;
            const f = path + "." + key + "[" + j + "]";
            if (typeof item === "string" && (key === "camera" || j === 0)) v.expression(item, f);
            else v.bad("passes", f, "expected a number or permitted expression");
          }
        }
        break;
      }
      default:
        v.bad("pass_type", path + ".type", "unknown pass type");
    }
  }
  if (!writesScreen) v.bad("passes", "passes", "at least one pass must write screen");
}

// src/shader-pack/validate.ts
function validateShaderPack(input) {
  const v = new ValidationContext();
  const failed = () => ({ ok: false, manifest: null, issues: v.issues });
  v.validateFiles(input.files, input.manifestText);
  if (!v.files.has(MANIFEST)) {
    v.issue("file_missing", "", MANIFEST, "manifest is missing");
    return failed();
  }
  let root;
  try {
    root = object(parseJSON(input.manifestText));
  } catch {
    root = null;
  }
  if (!root) {
    v.bad("json", "", "manifest must be a JSON object");
    return failed();
  }
  if (root.schema !== SHADER_PACK_SCHEMA) v.bad("schema", "schema", "expected ws-shader-pack/v1");
  const id = string(root.id), name = string(root.name);
  if (!matches(PACK_ID_PATTERN, id)) v.bad("id", "id", "invalid pack id");
  else if (RESERVED_PACK_IDS.includes(id)) v.bad("reserved_id", "id", "pack id is reserved");
  if ([...name].length < 1 || [...name].length > 64) v.bad("name", "name", "name must have 1..64 characters");
  const slots = array(root.slots), seenSlots = /* @__PURE__ */ new Set();
  if (!Array.isArray(root.slots) || !slots.length) v.bad("slots", "slots", "expected a nonempty slot array");
  for (const [i, raw] of slots.entries()) {
    const slot = string(raw);
    if (!["companionStage", "gallery"].includes(slot) || seenSlots.has(slot)) v.bad("slots", "slots[" + i + "]", "unknown or repeated slot");
    seenSlots.add(slot);
  }
  for (const name2 of ENGINE_IDENTIFIERS) v.identifiers.add(name2);
  const reserved = new Set(ENGINE_IDENTIFIERS);
  for (const preset of Object.values(SIM_PRESETS)) for (const name2 of preset.signals) reserved.add(name2);
  for (const raw of array(root.passes)) {
    const pass = fields(raw), presetId = string(pass.preset);
    if (pass.type === "sim" && Object.hasOwn(SIM_PRESETS, presetId)) {
      const preset = SIM_PRESETS[presetId];
      v.budget += preset.persistentTargets;
      for (const name2 of preset.signals) {
        v.signals.add(name2);
        v.identifiers.add(name2);
      }
      for (const name2 of preset.outputs) v.simOutputs.add(name2);
    }
  }
  const params = v.collection(root, "params", "params", PACK_LIMITS.maxParams);
  validateParams(v, params, reserved);
  validateCamera(v, root);
  v.targets = v.collection(root, "targets", "targets", -1);
  v.textures = v.collection(root, "textures", "textures", PACK_LIMITS.maxTextures);
  validateSignals(v, root, params, reserved);
  validateTargets(v);
  validateTextures(v);
  validateCadence(v, root);
  validatePasses(v, root.passes);
  if (v.budget > PACK_LIMITS.maxPersistentTargets) v.bad("budget", "targets", "persistent target budget exceeds 4 (including ping-pong and simulation targets)");
  return v.issues.length ? failed() : { ok: true, manifest: root, issues: v.issues };
}

// src/shader-pack/engine-load.ts
var EngineLoadError = class extends Error {
  issues;
  constructor(issues) {
    super(issues[0]?.message);
    this.issues = issues;
  }
};
function makePlan(gl, source, quality, width, height, running = false) {
  const float = !!gl.getExtension("EXT_color_buffer_float");
  const sim = source.manifest.passes.some((p) => p.type === "sim");
  return planTargets(source.manifest, {
    width,
    height,
    quality,
    floatColorSupported: float,
    running,
    simBytes: sim ? (w, h) => estimateLensWaterBytes(w, h, float ? "RGBA16F" : "RGBA8") : void 0
  });
}
function prepareLoad(gl, input, quality, width, height, oldPrograms, parallel, slot) {
  const files = [{ name: "shader-pack.json", size: input.manifestText.length }];
  for (const [name, text] of Object.entries(input.text)) files.push({ name, text, size: text.length });
  for (const name of Object.keys(input.images)) files.push({ name, size: 1 });
  const result = validateShaderPack({ manifestText: input.manifestText, files });
  if (!result.ok) throw new EngineLoadError(result.issues.map((i) => ({ code: i.code === "budget" ? "budget" : "validation", file: i.file, message: i.message })));
  const source = { ...input, manifest: result.manifest, text: { ...input.text }, images: { ...input.images } };
  if (source.id !== source.manifest.id) throw new EngineLoadError([{ code: "validation", message: "Pack source id does not match manifest" }]);
  if (slot && !source.manifest.slots.includes(slot)) throw new EngineLoadError([{ code: "validation", message: "Pack does not declare this slot" }]);
  const sim = source.manifest.passes.find((p) => p.type === "sim");
  const layout = { params: source.manifest.params, simUniforms: sim ? SIM_PRESETS[sim.preset].uniforms : [] };
  const programs = /* @__PURE__ */ new Map(), units = [];
  for (const pass of source.manifest.passes) {
    if (!("frag" in pass) || passInputOverflow(gl, pass)) continue;
    const program = {};
    const vert = pass.vert ? resolveShader(pass.vert, source.text, { ...layout, stage: "vertex", program }) : void 0;
    if (vert && !("source" in vert)) throw new EngineLoadError([{ code: "include", pass: pass.id, ...vert }]);
    const frag = resolveShader(pass.frag, source.text, { ...layout, stage: "fragment", program });
    if (!("source" in frag)) throw new EngineLoadError([{ code: "include", pass: pass.id, ...frag }]);
    const signature = JSON.stringify([vert?.source ?? FS_QUAD_VERT, frag.source]);
    const samePass = oldPrograms?.get(pass.id);
    const previous = samePass?.signature === signature ? samePass : oldPrograms && [...oldPrograms.values()].find((p) => p.signature === signature);
    programs.set(pass.id, { key: pass.id, vert, frag, signature, handle: previous?.handle ?? null });
    if (!previous?.handle) units.push({ key: pass.id, vert, frag });
  }
  const plan = makePlan(gl, source, quality, width, height);
  if (plan.refused) throw new EngineLoadError([{ code: "budget", message: plan.refused }]);
  const extension2 = parallel ? gl.getExtension("KHR_parallel_shader_compile") : null;
  return { source, layout, programs, plan, transaction: compileRevision(gl, units, { parallel: extension2 }) };
}
function deletePrograms(gl, programs, keep = null) {
  const retained2 = new Set(keep ? [...keep.values()].map((p) => p.handle) : []);
  const bound = gl.getParameter(gl.CURRENT_PROGRAM);
  for (const p of programs.values()) {
    if (!p.handle || retained2.has(p.handle)) continue;
    if (p.handle === bound) gl.useProgram(null);
    gl.deleteProgram(p.handle);
    retained2.add(p.handle);
  }
}

// src/shader-pack/topology.ts
var MESH_BUDGETS = {
  low: { vertices: 16384, instances: 4096 },
  balanced: { vertices: 32768, instances: 8192 },
  high: { vertices: 65536, instances: 16384 }
};
function meshInstanceCount(vertexCount, requested, quality) {
  const budget = MESH_BUDGETS[quality];
  return Math.max(1, Math.min(Math.floor(requested), budget.instances, Math.floor(budget.vertices / vertexCount)));
}
function integer(value, min, max, name) {
  if (typeof value !== "number" || !Number.isInteger(value) || value < min || value > max) throw new Error("Invalid mesh " + name);
  return value;
}
function finish(vertices, widths, indices, vertexCount, options, mode = "triangles") {
  if (vertexCount > PACK_LIMITS.maxMeshVertices) throw new Error("Mesh exceeds the 65,536 vertex cap");
  const requestedInstances = integer(options.instances ?? 1, 1, Number.MAX_SAFE_INTEGER, "instances");
  return {
    vertices,
    widths,
    indices,
    vertexCount,
    count: indices?.length ?? vertexCount,
    requestedInstances,
    instances: meshInstanceCount(vertexCount, requestedInstances, options.quality ?? "balanced"),
    mode
  };
}
function elementData(indices) {
  return indices.some((index) => index === 65535) ? new Uint32Array(indices) : new Uint16Array(indices);
}
function buildTopology(topology, params = {}, options = {}) {
  const data = [], indices = [];
  const vertex = (x, y, z, nx, ny, nz, u, v) => {
    data.push(x, y, z, nx, ny, nz, u, v);
    return data.length / 8 - 1;
  };
  function patch(nx, ny, point, reverse = false) {
    for (let y = 0; y <= ny; y++) for (let x = 0; x <= nx; x++) {
      const u = x / nx, v = y / ny, p = point(u, v);
      vertex(p[0], p[1], p[2], p[3], p[4], p[5], u, v);
    }
    for (let y = 0; y < ny; y++) for (let x = 0; x < nx; x++) {
      const a = y * (nx + 1) + x, b = a + 1, c = a + nx + 1, d = c + 1;
      indices.push(...reverse ? [a, c, b, b, c, d] : [a, b, c, b, d, c]);
    }
  }
  if (topology === "points") {
    const count = integer(params.count, 1, PACK_LIMITS.maxMeshInstances, "point count");
    return finish(new Float32Array(), [], void 0, count, options, "points");
  }
  if (topology === "grid") {
    const cells = params.cells;
    if (!Array.isArray(cells) || cells.length !== 2) throw new Error("Invalid mesh grid cells");
    const x = integer(cells[0], 1, 255, "grid x"), y = integer(cells[1], 1, 255, "grid y");
    patch(x, y, (u, v) => [u - 0.5, 0, v - 0.5, 0, 1, 0], true);
  } else if (topology === "billboard" || topology === "blade" || topology === "ribbon") {
    const segments = topology === "billboard" ? 1 : integer(params.segments ?? 1, 1, 64, "segments");
    patch(1, segments, (u, v) => [u - 0.5, v - (topology === "billboard" ? 0.5 : 0), 0, 0, 0, 1]);
  } else if (topology === "sphere") {
    const segments = params.segments;
    if (!Array.isArray(segments) || segments.length !== 2) throw new Error("Invalid mesh sphere segments");
    const lon = integer(segments[0], 3, 128, "longitude"), lat = integer(segments[1], 2, 64, "latitude");
    patch(lon, lat, (u, v) => {
      const phi = u * Math.PI * 2, theta = v * Math.PI;
      const x = Math.sin(theta) * Math.cos(phi), y = Math.cos(theta), z = Math.sin(theta) * Math.sin(phi);
      return [x * 0.5, y * 0.5, z * 0.5, x, y, z];
    });
  } else if (topology === "cylinder") {
    const segments = integer(params.segments, 3, 128, "cylinder segments");
    patch(segments, 1, (u, v) => {
      const angle = u * Math.PI * 2, x = Math.cos(angle), z = Math.sin(angle);
      return [x * 0.5, v - 0.5, z * 0.5, x, 0, z];
    }, true);
    if (params.caps !== false) for (const sign of [-1, 1]) {
      const center = vertex(0, sign * 0.5, 0, 0, sign, 0, 0.5, 0.5);
      for (let i = 0; i <= segments; i++) {
        const angle = i / segments * Math.PI * 2, x = Math.cos(angle) * 0.5, z = Math.sin(angle) * 0.5;
        vertex(x, sign * 0.5, z, 0, sign, 0, x + 0.5, z + 0.5);
      }
      for (let i = 0; i < segments; i++) {
        const a = center + 1 + i, b = a + 1;
        indices.push(...sign > 0 ? [center, b, a] : [center, a, b]);
      }
    }
  } else if (topology === "box") {
    const faces = [
      [[1, 0, 0], [0, 0, -1], [0, 1, 0]],
      [[-1, 0, 0], [0, 0, 1], [0, 1, 0]],
      [[0, 1, 0], [1, 0, 0], [0, 0, -1]],
      [[0, -1, 0], [1, 0, 0], [0, 0, 1]],
      [[0, 0, 1], [1, 0, 0], [0, 1, 0]],
      [[0, 0, -1], [-1, 0, 0], [0, 1, 0]]
    ];
    for (const [normal, axisU, axisV] of faces) {
      const base = data.length / 8;
      for (const [u, v] of [[0, 0], [1, 0], [0, 1], [1, 1]]) {
        const p = normal.map((n, k) => n * 0.5 + axisU[k] * (u - 0.5) + axisV[k] * (v - 0.5));
        vertex(p[0], p[1], p[2], normal[0], normal[1], normal[2], u, v);
      }
      indices.push(base, base + 1, base + 2, base + 1, base + 3, base + 2);
    }
  } else throw new Error("Unknown mesh topology");
  return finish(new Float32Array(data), [3, 3, 2], elementData(indices), data.length / 8, options);
}
function checkData(file) {
  if (!file.widths.length || file.widths.length > 8 || file.widths.some((w) => !Number.isInteger(w) || w < 1 || w > 4)) throw new Error("Invalid mesh attribute widths");
  const stride = file.widths.reduce((sum, w) => sum + w, 0), count = file.data.length / stride;
  if (!Number.isInteger(count) || count < 1 || file.data.some((n) => !Number.isFinite(n))) throw new Error("Invalid mesh attribute data");
  return count;
}
function buildIndexedMesh(geometry, instances, options = {}) {
  const count = checkData(geometry);
  if (count > PACK_LIMITS.maxMeshVertices) throw new Error("Mesh exceeds the 65,536 vertex cap");
  if (!geometry.indices.length || geometry.indices.length % 3 !== 0 || geometry.indices.some((i) => !Number.isInteger(i) || i < 0 || i >= count || i > 65535)) throw new Error("Invalid uint16 mesh indices");
  const instanceCount = instances ? checkData(instances) : options.instances ?? 1;
  const built = finish(
    new Float32Array(geometry.data),
    [...geometry.widths],
    elementData(geometry.indices),
    count,
    { ...options, instances: instanceCount }
  );
  if (instances) {
    built.instanceData = new Float32Array(instances.data);
    built.instanceWidths = [...instances.widths];
  }
  return built;
}
function createMeshBuffers(context, built) {
  let gl = context, vao = null, instances = built.instances;
  const buffers = [];
  function dispose() {
    for (const b of buffers) gl.deleteBuffer(b);
    if (vao) gl.deleteVertexArray(vao);
    buffers.length = 0;
    vao = null;
  }
  function allocate() {
    vao = gl.createVertexArray();
    if (!vao) throw new Error("Mesh vertex array allocation failed");
    try {
      let upload2 = function(target, data) {
        const buffer = gl.createBuffer();
        if (!buffer) throw new Error("Mesh buffer allocation failed");
        buffers.push(buffer);
        gl.bindBuffer(target, buffer);
        gl.bufferData(target, data, gl.STATIC_DRAW);
      }, attributes2 = function(data, widths, divisor) {
        if (!widths.length) return;
        upload2(gl.ARRAY_BUFFER, data);
        const stride = widths.reduce((sum, w) => sum + w, 0) * 4;
        let offset = 0;
        for (const width of widths) {
          gl.enableVertexAttribArray(location);
          gl.vertexAttribPointer(location, width, gl.FLOAT, false, stride, offset);
          gl.vertexAttribDivisor(location, divisor);
          location++;
          offset += width * 4;
        }
      };
      var upload = upload2, attributes = attributes2;
      gl.bindVertexArray(vao);
      let location = 0;
      attributes2(built.vertices, built.widths, 0);
      if (built.instanceData) attributes2(built.instanceData, built.instanceWidths, 1);
      if (built.indices) upload2(gl.ELEMENT_ARRAY_BUFFER, built.indices);
    } catch (error) {
      dispose();
      throw error;
    } finally {
      gl.bindVertexArray(null);
      gl.bindBuffer(gl.ARRAY_BUFFER, null);
    }
  }
  allocate();
  return {
    get vao() {
      if (!vao) throw new Error("Mesh buffers are disposed");
      return vao;
    },
    buffers,
    get mode() {
      return built.mode === "points" ? gl.POINTS : gl.TRIANGLES;
    },
    count: built.count,
    get indexType() {
      return built.indices instanceof Uint32Array ? gl.UNSIGNED_INT : built.indices ? gl.UNSIGNED_SHORT : null;
    },
    get instances() {
      return instances;
    },
    setQuality(quality) {
      instances = meshInstanceCount(built.vertexCount, built.requestedInstances, quality);
    },
    dispose,
    onContextLost() {
      buffers.length = 0;
      vao = null;
    },
    rebuild(restored = gl) {
      buffers.length = 0;
      vao = null;
      gl = restored;
      allocate();
    }
  };
}

// src/shader-pack/sim/lens-water-state.ts
var LENS_R = 0.5;
var EMERGE_DECAY = 2.2;
var PLUNGE_DECAY = 1.8;
var ACTIVE_EPS = 1e-3;
var ZONES = Object.freeze({ underwater: [0, 0.08], meniscus: [0.08, 0.28], ocean: [0.3, 1] });
function zoneOf(camY) {
  return camY < -LENS_R ? "underwater" : camY <= LENS_R ? "meniscus" : "ocean";
}
var ss2 = (a, b, x) => {
  const t = Math.min(1, Math.max(0, (x - a) / (b - a)));
  return t * t * (3 - 2 * t);
};
function cameraInto(camY, out) {
  const deep = ss2(0, 1.6, -camY);
  const pitch = 0.42 * ss2(0.12, 1, deep);
  const fov = 1 + 0.25 * deep;
  const tilt = 0.14 * ss2(LENS_R, 5, camY);
  out[0] = pitch;
  out[1] = fov;
  out[2] = tilt;
  out[3] = LENS_R;
}
var envelope = (age, T) => 1 - ss2(0, T, age);
function createBreachState(options = {}) {
  const emergeDecay = options.emergeDecay ?? EMERGE_DECAY;
  const plungeDecay = options.plungeDecay ?? PLUNGE_DECAY;
  const s = {
    camY: -1.6,
    vel: 0,
    emergeAge: Infinity,
    emergeAmp: 0,
    emergeSeed: 0,
    plungeAge: Infinity,
    plungeAmp: 0,
    plungeSeed: 0,
    events: 0,
    primed: false
  };
  const out = { breach: [0, 0, 0, 0], timers: [0, 0, 0, 0], camera: [0, 1, 0, LENS_R], zone: "underwater", camY: 0 };
  const energy = (age, amp, T) => Number.isFinite(age) ? amp * envelope(age, T) : 0;
  const emergeEnergy = () => energy(s.emergeAge, s.emergeAmp, emergeDecay);
  const plungeEnergy = () => energy(s.plungeAge, s.plungeAmp, plungeDecay);
  const amplitude = (v) => Math.min(1, 0.62 + 0.38 * Math.min(1, Math.abs(v) / 4));
  function trigger(kind, v) {
    s.events++;
    if (kind === "emerge") {
      s.emergeAmp = Math.max(emergeEnergy(), amplitude(v));
      s.emergeAge = 0;
      s.emergeSeed = (s.emergeSeed + 0.618034) % 1;
      s.plungeAmp *= 0.35;
    } else {
      s.plungeAmp = Math.max(plungeEnergy(), amplitude(v));
      s.plungeAge = 0;
      s.plungeSeed = (s.plungeSeed + 0.381966) % 1;
      s.emergeAmp = 0;
    }
  }
  function snapshot() {
    const e = emergeEnergy(), p = plungeEnergy();
    out.breach[0] = s.camY;
    out.breach[1] = e;
    out.breach[2] = p;
    out.breach[3] = s.vel;
    out.timers[0] = Number.isFinite(s.emergeAge) ? s.emergeAge : 1e3;
    out.timers[1] = Number.isFinite(s.plungeAge) ? s.plungeAge : 1e3;
    out.timers[2] = s.emergeSeed;
    out.timers[3] = s.plungeSeed;
    cameraInto(s.camY, out.camera);
    out.zone = zoneOf(s.camY);
    out.camY = s.camY;
    return out;
  }
  return {
    // Advance by dt seconds toward the engine-derived camera height. Returns a reused object.
    update(camY, dt) {
      const step = Math.min(0.25, Math.max(0, Number(dt) || 0));
      const y = camY;
      if (s.primed && step > 0) {
        const v = (y - s.camY) / step;
        s.vel += (v - s.vel) * (1 - Math.exp(-step / 0.08));
        if (s.camY < 0 && y >= 0) trigger("emerge", v);
        else if (s.camY > 0 && y <= 0) trigger("plunge", v);
      } else if (s.primed && y !== s.camY) {
        if (s.camY < 0 && y >= 0) trigger("emerge", 0);
        else if (s.camY > 0 && y <= 0) trigger("plunge", 0);
      }
      if (Number.isFinite(s.emergeAge)) s.emergeAge += step;
      if (Number.isFinite(s.plungeAge)) s.plungeAge += step;
      if (step > 0 && Math.abs(y - s.camY) < 1e-9) s.vel *= Math.exp(-step / 0.08);
      s.camY = y;
      s.primed = true;
      return snapshot();
    },
    // Deterministic pose for captures and tests: place the camera and age the
    // last breach without replaying the scroll.
    pose({ camY = s.camY, emergeAge, plungeAge, emergeAmp = 1, plungeAmp = 1, vel = 0 } = {}) {
      s.camY = camY;
      s.emergeSeed = s.plungeSeed = 0;
      s.vel = vel;
      s.primed = true;
      s.emergeAge = emergeAge ?? Infinity;
      s.emergeAmp = emergeAge === void 0 ? 0 : emergeAmp;
      s.plungeAge = plungeAge ?? Infinity;
      s.plungeAmp = plungeAge === void 0 ? 0 : plungeAmp;
      return snapshot();
    },
    reset(camY = -1.6) {
      Object.assign(s, { camY, vel: 0, emergeAge: Infinity, emergeAmp: 0, plungeAge: Infinity, plungeAmp: 0, primed: false });
      return snapshot();
    },
    isActive: () => emergeEnergy() > ACTIVE_EPS || plungeEnergy() > ACTIVE_EPS,
    get events() {
      return s.events;
    },
    snapshot,
    save: () => ({ ...s }),
    restore(saved) {
      Object.assign(s, saved);
      return snapshot();
    }
  };
}

// src/shader-pack/sim/lens-water-v3.ts
var smoothstep2 = (a, b, x) => {
  const t = Math.min(1, Math.max(0, (x - a) / (b - a)));
  return t * t * (3 - 2 * t);
};
var lineOf = (camY) => 0.5 - 0.5 * camY / LENS_R;
function createLensWaterV3(gl) {
  const breach = createBreachState(), water = createLensWaterSim();
  const frameCounters = { drawCalls: 0, waterUploads: 0 };
  let waterGL = createLensWaterGL(gl), context = gl, lost = false;
  let width = 0, height = 0, emergeAge = 1e3, plungeAge = 1e3;
  let held = false, poseDirty = false, savedKey = null;
  let captureAge = 1e3, captureSeed = 0, captureAspect = 1, captureY = -1.6;
  let trailDirty = false;
  const uniforms = {
    uBreach: new Float32Array(4),
    uBreachT: new Float32Array(4),
    uWater: new Float32Array([0, 0, 0, 1]),
    uWaterTex: new Float32Array([1, 1, ISO, 1])
  };
  function key(age, seed, aspect, y) {
    return age < 100 && y > 0 ? `${age}|${seed}|${aspect.toFixed(4)}|${lineOf(y).toFixed(4)}` : "";
  }
  function appliedKey() {
    return savedKey ?? (held ? key(captureAge, captureSeed, captureAspect, captureY) : "");
  }
  function preparePose() {
    const u = breach.snapshot();
    poseDirty = key(u.timers[0], u.timers[2], width / height, u.camY) !== appliedKey();
  }
  function pack() {
    const u = breach.snapshot();
    uniforms.uBreach.set(u.breach);
    uniforms.uBreachT.set(u.timers);
    const wet = water.isWet(), w = uniforms.uWater, tex = uniforms.uWaterTex;
    if (wet) {
      const t = water.time, info = waterGL.info();
      w[0] = t;
      w[1] = 1;
      w[2] = 0.8 * (1 - smoothstep2(0.15, HAZE_T, t));
      w[3] = info[2];
      tex[0] = info[0];
      tex[1] = info[1];
      tex[2] = ISO;
      tex[3] = info[3];
    } else {
      w[0] = w[1] = w[2] = 0;
      w[3] = 1;
      tex[0] = tex[1] = tex[3] = 1;
      tex[2] = ISO;
    }
  }
  function render(line) {
    if (lost || !water.isWet()) return;
    if (trailDirty) {
      waterGL.clearTrail();
      waterGL.restampAll();
      trailDirty = false;
    }
    waterGL.render(water, line, frameCounters);
  }
  pack();
  return {
    id: "lens-water-v3",
    uniforms,
    frameCounters,
    ensure(w, h) {
      if (!(w > 0 && h > 0 && Number.isFinite(w) && Number.isFinite(h))) throw new RangeError("invalid lens water dimensions");
      width = w;
      height = h;
      water.prepare(w / h);
      if (!lost) waterGL.ensure(w, h);
      preparePose();
      pack();
    },
    step(input) {
      frameCounters.drawCalls = frameCounters.waterUploads = 0;
      if (input.width !== width || input.height !== height || !width || !height) {
        throw new Error("ensure lens water dimensions before step");
      }
      const u = input.hold ? breach.snapshot() : breach.update(input.camY, input.dtSeconds);
      const eAge = u.timers[0], pAge = u.timers[1], line = lineOf(u.camY), aspect = width / height;
      if (input.hold) {
        const on = eAge < 100 && u.camY > 0;
        if (held ? poseDirty : on) {
          if (on) water.advanceTo(eAge, u.timers[2], aspect, line, u.breach[1] > 0 ? 1 : 0);
          else water.clear();
          waterGL.restampAll();
        }
        held = true;
        poseDirty = false;
        savedKey = null;
        captureAge = eAge;
        captureSeed = u.timers[2];
        captureAspect = aspect;
        captureY = u.camY;
      } else {
        held = false;
        poseDirty = false;
        savedKey = null;
        if (pAge < plungeAge || u.camY < -0.05) water.clear();
        else if (eAge < emergeAge) {
          water.reset(u.timers[2], aspect, Math.max(0.62, u.breach[1]));
          if (!lost) waterGL.clearTrail();
          else trailDirty = true;
        } else if (water.isWet()) water.step(input.dtSeconds, line);
      }
      emergeAge = eAge;
      plungeAge = pAge;
      render(line);
      pack();
    },
    publish(bank) {
      const u = breach.snapshot();
      bank.set("breachActive", Number(breach.isActive()));
      bank.set("lensWet", Number(water.isWet()));
      bank.set("emergeEnergy", u.breach[1]);
      bank.set("plungeEnergy", u.breach[2]);
      bank.set("camTilt", u.camera[2]);
    },
    outputTexture(name) {
      return lost ? null : waterGL.textures[name === "field" ? 0 : 1];
    },
    isActive: () => breach.isActive() || water.isWet(),
    pose(input) {
      breach.pose(input);
      preparePose();
      pack();
    },
    advanceTo(age, seed, aspect, lineY, amp = 1) {
      water.advanceTo(age, seed, aspect, lineY, amp);
      trailDirty = true;
      render(lineY);
      pack();
    },
    snapshot() {
      return { id: "lens-water-v3", breach: breach.save(), water: water.snapshot(), emergeAge, plungeAge, poseKey: appliedKey() };
    },
    restore(saved) {
      breach.restore(saved.breach);
      water.restore(saved.water);
      emergeAge = saved.emergeAge;
      plungeAge = saved.plungeAge;
      savedKey = saved.poseKey;
      held = saved.poseKey !== "";
      preparePose();
      trailDirty = true;
      pack();
    },
    onContextLost() {
      lost = true;
      waterGL.onContextLost();
    },
    onContextRestored(next = context) {
      context = next;
      waterGL = createLensWaterGL(context);
      lost = false;
      if (width && height) waterGL.ensure(width, height);
      trailDirty = true;
      render(lineOf(breach.snapshot().camY));
      pack();
    },
    estimateBytes: (w, h) => waterGL.estimateBytes(w, h),
    dispose() {
      if (!lost) waterGL.dispose();
      water.clear();
      breach.reset();
      pack();
    }
  };
}

// src/shader-pack/engine-resources.ts
function targetSignature(plan) {
  return JSON.stringify([
    plan.scale,
    plan.simWidth,
    plan.simHeight,
    plan.targets.map((t) => [t.name, t.spec, t.width, t.height, t.format])
  ]);
}
function uploadPackTextures(gl, source, into) {
  for (const [name, spec] of Object.entries(source.manifest.textures ?? {})) {
    const texture = gl.createTexture();
    if (!texture) throw new Error("Pack texture allocation failed: " + spec.file);
    into.set(name, texture);
    const image = source.images[spec.file];
    if (!image) throw new Error("Decoded pack texture missing: " + spec.file);
    gl.bindTexture(gl.TEXTURE_2D, texture);
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, gl.RGBA, gl.UNSIGNED_BYTE, image);
    const nearest = spec.filter === "nearest";
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, spec.mipmap ? nearest ? gl.NEAREST_MIPMAP_NEAREST : gl.LINEAR_MIPMAP_LINEAR : nearest ? gl.NEAREST : gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, nearest ? gl.NEAREST : gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, spec.wrap === "repeat" ? gl.REPEAT : gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, spec.wrap === "repeat" ? gl.REPEAT : gl.CLAMP_TO_EDGE);
    if (spec.mipmap) gl.generateMipmap(gl.TEXTURE_2D);
    if (gl.getError() !== gl.NO_ERROR) throw new Error("Pack texture upload failed: " + spec.file);
  }
}
function fullscreen() {
  return {
    vertices: new Float32Array([-1, -1, 3, -1, -1, 3]),
    widths: [2],
    vertexCount: 3,
    count: 3,
    instances: 1,
    requestedInstances: 1,
    mode: "triangles"
  };
}
function allocateResources(gl, source, plan, quality, old) {
  let targets = null, quad = null, sim = null;
  const meshes = /* @__PURE__ */ new Map(), textures2 = /* @__PURE__ */ new Map();
  try {
    targets = old && targetSignature(old.targets.plan) === targetSignature(plan) ? old.targets : createTargetSet(gl, plan);
    quad = createMeshBuffers(gl, fullscreen());
    for (const p of source.manifest.passes) {
      if (p.type !== "mesh") continue;
      const built = p.topology === "indexed" ? buildIndexedMesh(
        JSON.parse(source.text[p.geometry]),
        p.instanceData ? JSON.parse(source.text[p.instanceData]) : void 0,
        { quality, instances: p.instances }
      ) : buildTopology(p.topology, p.topologyParams, { quality, instances: p.instances });
      meshes.set(p.id, createMeshBuffers(gl, built));
    }
    uploadPackTextures(gl, source, textures2);
    const preset = simId(source.manifest);
    if (preset) {
      sim = old?.sim?.id === preset ? old.sim : createLensWaterV3(gl);
      if (sim !== old?.sim) sim.ensure(targets.plan.simWidth, targets.plan.simHeight);
    }
    if (gl.getError() !== gl.NO_ERROR) throw new Error("Pack resource allocation failed");
    return { targets, meshes, quad, textures: textures2, sim };
  } catch (error) {
    for (const mesh2 of meshes.values()) mesh2.dispose();
    quad?.dispose();
    for (const texture of textures2.values()) gl.deleteTexture(texture);
    if (targets && targets !== old?.targets) targets.dispose();
    if (sim && sim !== old?.sim) sim.dispose();
    throw error;
  }
}
function simId(manifest) {
  return manifest.passes.find((p) => p.type === "sim")?.preset ?? null;
}
function disposeResources(gl, resources, keep = null) {
  for (const mesh2 of resources.meshes.values()) mesh2.dispose();
  resources.quad.dispose();
  for (const texture of resources.textures.values()) gl.deleteTexture(texture);
  if (resources.targets !== keep?.targets) resources.targets.dispose();
  if (resources.sim !== keep?.sim) resources.sim?.dispose();
}

// src/shader-pack/signals.ts
var SignalBank = class {
  slots;
  values;
  states = [];
  dtSlot;
  constructor(manifest, extraSimSignalNames = []) {
    const slots = /* @__PURE__ */ new Map();
    const defaults = [];
    const add = (name, value = 0) => {
      const existing = slots.get(name);
      if (existing !== void 0) return existing;
      const index = slots.size;
      slots.set(name, index);
      defaults.push(value);
      return index;
    };
    for (const name of ENGINE_IDENTIFIERS) add(name);
    for (const [name, param] of Object.entries(manifest.params ?? {})) {
      if (param.type === "float" || param.type === "int" || param.type === "bool") {
        add(name, Number(param.default));
      }
    }
    for (const pass of manifest.passes) {
      if (pass.type === "sim") for (const name of SIM_PRESETS[pass.preset].signals) add(name);
    }
    for (const name of extraSimSignalNames) add(name);
    for (const spec of manifest.signals ?? []) {
      const source = spec.type === "edge" ? spec.input : spec.type === "latch" ? spec.trigger : spec.type === "spring" ? spec.target : spec.expr;
      const program = compileExpression(source, slots);
      const slot = add(spec.name);
      const epochSlot = spec.type === "edge" ? add(spec.name + "_epoch") : -1;
      this.states.push({ spec, slot, epochSlot, program, previous: 0, primed: false, remaining: 0, velocity: 0 });
    }
    this.slots = slots;
    this.values = new Float64Array(defaults);
    this.dtSlot = this.slot("dt");
  }
  slot(name) {
    const slot = this.slots.get(name);
    if (slot === void 0) throw new RangeError("unknown signal identifier: " + name);
    return slot;
  }
  get(nameOrSlot) {
    return this.values[typeof nameOrSlot === "string" ? this.slot(nameOrSlot) : nameOrSlot];
  }
  /** Host inputs: engine identifiers, scalar params and sim-published values. */
  set(nameOrSlot, value) {
    const slot = typeof nameOrSlot === "string" ? this.slot(nameOrSlot) : nameOrSlot;
    if (!Number.isInteger(slot) || slot < 0 || slot >= this.values.length) throw new RangeError("invalid signal slot");
    this.values[slot] = Number.isFinite(value) ? value : 0;
  }
  compile(source) {
    return compileExpression(source, this.slots);
  }
  evaluate(program) {
    return evaluateExpression(program, this.values);
  }
  step(dtSeconds) {
    const dt = Number.isFinite(dtSeconds) ? Math.max(0, dtSeconds) : 0;
    this.values[this.dtSlot] = dt;
    for (const state of this.states) {
      const spec = state.spec, input = this.evaluate(state.program);
      let value = input;
      if (spec.type === "edge") {
        const rising = state.primed && state.previous < spec.threshold && input >= spec.threshold;
        const falling = state.primed && state.previous > spec.threshold && input <= spec.threshold;
        const direction = spec.direction ?? "rising";
        value = Number(direction === "both" ? rising || falling : direction === "rising" ? rising : falling);
        if (value) this.values[state.epochSlot] = this.values[state.epochSlot] + 1;
      } else if (spec.type === "latch") {
        if (input !== 0 && state.previous === 0) state.remaining = spec.durationMs / 1e3;
        else state.remaining = Math.max(0, state.remaining - dt);
        value = Number(state.remaining > 1e-12);
      } else if (spec.type === "spring" && dt === 0) {
        value = this.values[state.slot];
      } else if (spec.type === "spring") {
        const w = 2 * Math.PI * spec.frequencyHz, z = spec.damping ?? 1;
        const x = this.values[state.slot] - input, v = state.velocity;
        let next, velocity;
        if (z === 1) {
          const e = Math.exp(-w * dt), b = v + w * x;
          next = (x + b * dt) * e;
          velocity = (v - w * b * dt) * e;
        } else if (z < 1) {
          const a = z * w, b = w * Math.sqrt(1 - z * z);
          const e = Math.exp(-a * dt), c = Math.cos(b * dt), s = Math.sin(b * dt);
          next = e * (x * c + (v + a * x) * s / b);
          velocity = e * (v * c - (a * v + w * w * x) * s / b);
        } else {
          const root = Math.sqrt(z * z - 1), r1 = -w / (z + root), r2 = -w * (z + root);
          const c1 = (v - r2 * x) / (r1 - r2), c2 = x - c1;
          const e1 = Math.exp(r1 * dt), e2 = Math.exp(r2 * dt);
          next = c1 * e1 + c2 * e2;
          velocity = r1 * c1 * e1 + r2 * c2 * e2;
        }
        value = input + next;
        state.velocity = velocity;
      }
      this.values[state.slot] = value;
      state.previous = input;
      state.primed = true;
    }
  }
  /** Hot-reload operations allocate off the frame path. Engine/sim inputs stay host-owned. */
  snapshot() {
    return { signals: this.states.map((s) => ({
      name: s.spec.name,
      type: s.spec.type,
      value: this.values[s.slot],
      epoch: s.epochSlot < 0 ? 0 : this.values[s.epochSlot],
      previous: s.previous,
      primed: s.primed,
      remaining: s.remaining,
      velocity: s.velocity
    })) };
  }
  restore(snapshot) {
    for (const state of this.states) {
      const old = snapshot.signals.find((s) => s.name === state.spec.name && s.type === state.spec.type);
      if (!old) continue;
      this.values[state.slot] = old.value;
      if (state.epochSlot >= 0) this.values[state.epochSlot] = old.epoch;
      state.previous = old.previous;
      state.primed = old.primed;
      state.remaining = old.remaining;
      state.velocity = old.velocity;
    }
  }
};

// src/shader-pack/governor.ts
var GOVERNOR_SAMPLES = 8;
var GOVERNOR_PRESSURE_RATIO = 1.1;
var GOVERNOR_HEALTHY_RATIO = 0.65;
var GOVERNOR_HEALTHY_MS = 1e4;
var GOVERNOR_DOWN_COOLDOWN_MS = 1e3;
var LEVELS = ["low", "balanced", "high"];
function createQualityGovernor(hooks) {
  const samples = new Float64Array(GOVERNOR_SAMPLES);
  let cursor = 0, filled = 0, sum = 0, healthySince = null;
  let previous = null, lastDown = -Infinity;
  function reset() {
    samples.fill(0);
    cursor = filled = sum = 0;
    healthySince = previous = null;
  }
  function down(now, budgetPressure = false) {
    healthySince = null;
    const index = LEVELS.indexOf(hooks.quality());
    if (index > 0 && (budgetPressure || now - lastDown >= GOVERNOR_DOWN_COOLDOWN_MS)) {
      hooks.setQuality(LEVELS[index - 1]);
      lastDown = now;
      reset();
    }
  }
  return {
    reset() {
      reset();
      lastDown = -Infinity;
    },
    plan(plan, now) {
      if (plan.overBudget) down(now, true);
    },
    observe(milliseconds, budget, now) {
      const ratio = Math.max(0, milliseconds) / budget;
      sum -= samples[cursor];
      samples[cursor] = ratio;
      sum += ratio;
      cursor = (cursor + 1) % GOVERNOR_SAMPLES;
      filled = Math.min(GOVERNOR_SAMPLES, filled + 1);
      if (filled === GOVERNOR_SAMPLES && sum / filled > GOVERNOR_PRESSURE_RATIO) {
        down(now);
        return;
      }
      if (ratio > GOVERNOR_HEALTHY_RATIO || previous !== null && now - previous > Math.max(1e3, budget * 3)) healthySince = null;
      previous = now;
      if (ratio > GOVERNOR_HEALTHY_RATIO) return;
      healthySince ??= now;
      if (now - healthySince < GOVERNOR_HEALTHY_MS) return;
      const index = LEVELS.indexOf(hooks.quality()), higher = LEVELS[index + 1];
      if (higher && hooks.fits(higher)) {
        hooks.setQuality(higher);
        reset();
      }
    }
  };
}

// src/shader-pack/watchdog.ts
var WATCHDOG_SLOW_MS = 200;
var WATCHDOG_SLOW_FRAMES = 3;
var WATCHDOG_QUERY_COUNT = 4;
var WATCHDOG_RESTORE_WINDOW_MS = 6e4;
function createFrameWatchdog(gl, now, hooks) {
  let revision = null, lost = false, blocked = false, initialized = false;
  let extension2 = null, active = null;
  const pool = [];
  let slow = 0, serial = 0, lastMeasured = 0, restoreAt = null;
  function counters() {
    slow = serial = lastMeasured = 0;
    restoreAt = null;
  }
  function discard() {
    for (const sample of pool) sample.pending = false;
    active = null;
    slow = 0;
    lastMeasured = serial;
  }
  function stop() {
    if (blocked) return;
    if (!lost) for (const sample of pool) gl.deleteQuery(sample.query);
    pool.length = 0;
    active = null;
    extension2 = null;
    initialized = false;
    blocked = true;
  }
  function initialize() {
    if (initialized) return;
    initialized = true;
    extension2 = gl.getExtension("EXT_disjoint_timer_query_webgl2");
    if (!extension2) return;
    for (let i = 0; i < WATCHDOG_QUERY_COUNT; i++) {
      const query = gl.createQuery();
      if (!query) break;
      pool.push({ query, pending: false, extra: 0, budget: 0, serial: 0 });
    }
    if (!pool.length) extension2 = null;
  }
  function measure(ms, budget, sequence) {
    if (sequence !== lastMeasured + 1) slow = 0;
    lastMeasured = sequence;
    slow = ms > WATCHDOG_SLOW_MS ? slow + 1 : 0;
    if (slow >= WATCHDOG_SLOW_FRAMES) {
      stop();
      hooks.quarantine("slow-frames");
      return;
    }
    hooks.measured(ms, budget);
  }
  function poll() {
    if (!extension2) return true;
    if (gl.getParameter(extension2.GPU_DISJOINT_EXT)) {
      discard();
      return false;
    }
    for (; ; ) {
      let oldest = null;
      for (const sample of pool) if (sample.pending && (!oldest || sample.serial < oldest.serial)) oldest = sample;
      if (!oldest || !gl.getQueryParameter(oldest.query, gl.QUERY_RESULT_AVAILABLE)) return true;
      const ms = Number(gl.getQueryParameter(oldest.query, gl.QUERY_RESULT)) / 1e6 + oldest.extra;
      oldest.pending = false;
      measure(ms, oldest.budget, oldest.serial);
      if (blocked) return false;
    }
  }
  return {
    bind(identity) {
      if (identity === revision) return;
      revision = identity;
      counters();
      discard();
      if (revision && !lost && !blocked) initialize();
    },
    begin(budget) {
      if (!revision || lost || blocked) return;
      initialize();
      const valid = poll();
      if (blocked) return;
      serial++;
      if (!extension2 || !valid) return;
      active = null;
      for (const sample of pool) if (!sample.pending) {
        active = sample;
        break;
      }
      if (active) {
        active.serial = serial;
        active.budget = budget;
        gl.beginQuery(extension2.TIME_ELAPSED_EXT, active.query);
      }
    },
    end(wallMilliseconds, extra, budget) {
      if (!revision || lost || blocked) return;
      if (extension2) {
        if (active) {
          gl.endQuery(extension2.TIME_ELAPSED_EXT);
          active.extra = extra;
          active.pending = true;
          active = null;
        }
      } else measure(wallMilliseconds, budget, serial);
    },
    quarantine: stop,
    contextLost() {
      if (lost) return;
      lost = true;
      active = null;
      pool.length = 0;
      extension2 = null;
      initialized = false;
      slow = 0;
      if (revision && restoreAt !== null && now() - restoreAt <= WATCHDOG_RESTORE_WINDOW_MS) {
        stop();
        hooks.quarantine("context-loss");
      }
    },
    contextRestored() {
      if (!lost) return;
      lost = false;
      if (revision) {
        restoreAt = now();
        if (!blocked) initialize();
      }
    },
    reset() {
      blocked = false;
      counters();
      discard();
      if (revision && !lost) initialize();
    },
    dispose() {
      if (!lost && !blocked) for (const sample of pool) gl.deleteQuery(sample.query);
      pool.length = 0;
      active = null;
      revision = null;
    }
  };
}

// src/shader-pack/engine.ts
var internals = /* @__PURE__ */ new WeakMap();
function targetOf(pass) {
  const p = pass.spec;
  return "target" in p && p.target !== "screen" ? p.target ?? null : null;
}
function promotedMipmap(target) {
  if (target.spec.pingPong) target.swap();
  target.regenerateMipmap();
  if (target.spec.pingPong) target.swap();
}
function createShaderPackEngine(gl, options) {
  const now = options.now ?? (() => performance.now()), sky2 = options.sky ?? null;
  let active = null, pending = null;
  let quality = options.quality ?? "balanced", lost = false, quarantined = false, disposed = false;
  let width = 1, height = 1, lastTime = null, heldPose = null, heldTime = 0;
  let contextLosses = 0, skyNeedsRestore = false;
  const listeners = /* @__PURE__ */ new Set();
  const frameObservers = /* @__PURE__ */ new Set();
  const cameraFrame = cameraInput(), lighting = reusableLighting();
  const simInput = { camY: 0, dtSeconds: 0, timeSeconds: 0, width: 1, height: 1, hold: false };
  const pendingCadence = { active: true, fps: 30 };
  const stats = {
    id: null,
    layer: null,
    rev: null,
    quality,
    scale: null,
    bytes: 0,
    frames: 0,
    passesRun: 0,
    drawCalls: 0,
    simPasses: 0,
    waterUploads: 0,
    lastFrameMs: 0,
    pending: false,
    quarantined: false,
    issues: []
  };
  function emit(event) {
    for (const listener of listeners) {
      try {
        listener(event);
      } catch {
      }
    }
  }
  function cleanState() {
    gl.bindVertexArray(null);
    gl.bindBuffer(gl.ARRAY_BUFFER, null);
    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    gl.bindRenderbuffer(gl.RENDERBUFFER, null);
    gl.depthMask(true);
    gl.colorMask(true, true, true, true);
    gl.blendEquation(gl.FUNC_ADD);
    gl.disable(gl.BLEND);
    gl.disable(gl.CULL_FACE);
    gl.disable(gl.DEPTH_TEST);
    gl.disable(gl.SCISSOR_TEST);
    gl.activeTexture(gl.TEXTURE0);
  }
  function updateStats() {
    stats.id = active?.source.id ?? null;
    stats.layer = active?.source.layer ?? null;
    stats.rev = active?.source.rev ?? null;
    stats.quality = quality;
    stats.scale = active?.resources.targets.plan.scale ?? null;
    stats.bytes = active?.resources.targets.bytes ?? 0;
    stats.pending = !!pending;
    stats.quarantined = quarantined;
  }
  function report(source, issues) {
    stats.issues = issues;
    emit({ type: "error", id: source.id, layer: source.layer, rev: source.rev, issues });
    return { ok: false, id: source.id, layer: source.layer, rev: source.rev, issues };
  }
  function abortPending() {
    if (!pending) return;
    const old = pending;
    pending = null;
    if (!lost) old.load.transaction.abort();
    old.resolve({ ok: false, superseded: true });
    updateStats();
  }
  function passIssues(revision) {
    return revision.source.manifest.passes.flatMap((spec) => {
      const message = passInputOverflow(gl, spec);
      return message ? [{ code: "budget", pass: spec.id, message }] : [];
    });
  }
  function executors(revision) {
    return revision.source.manifest.passes.map((spec) => {
      const p = revision.programs.get(spec.id);
      return createPassExecutor(gl, spec, revision.bank, {
        program: p?.handle ?? void 0,
        frag: p?.frag,
        vert: p?.vert,
        layout: revision.layout,
        mesh: revision.resources.meshes.get(spec.id) ?? revision.resources.quad
      });
    });
  }
  function buildRevision(load, resources) {
    const manifest = load.source.manifest, bank = new SignalBank(manifest), camera = new PackCamera(options.slot, manifest.camera);
    const sameId = active?.source.id === load.source.id ? active : null;
    if (sameId) {
      bank.restore(sameId.bank.snapshot());
      camera.restore(sameId.camera.snapshot());
    }
    resources.sim?.publish(bank);
    if (heldPose) camera.setSourceOverride(heldPose.elevation);
    const data = {
      time: 0,
      dt: 0,
      frame: stats.frames,
      timeOfDay: 0,
      season: 0,
      environment: null,
      lighting,
      projection: [0, 0, 0, 0],
      width,
      height,
      dpr: 1,
      quality: QUALITY_VALUE[quality],
      camera: camera.uniforms,
      params: Object.fromEntries(Object.entries(manifest.params ?? {}).map(([n, p]) => [n, p.default])),
      simUniforms: resources.sim?.uniforms ?? {},
      sky: null
    };
    const skyPass = manifest.passes.find((p) => p.type === "ws-sky");
    const precip = manifest.passes.some((p) => p.type === "ws-precip");
    const skySpec = skyPass || precip ? { sky: skyPass ? { profile: skyPass.profile, layers: skyPass.layers } : null, precip } : null;
    if (sameId && JSON.stringify(sameId.skySpec) === JSON.stringify(skySpec)) data.sky = sameId.context.data.sky;
    const context = {
      frame: null,
      data,
      targets: resources.targets,
      textures: resources.textures,
      sim: resources.sim,
      sky: sky2,
      now,
      view: null
    };
    const revision = {
      source: load.source,
      programs: load.programs,
      layout: load.layout,
      resources,
      bank,
      camera,
      cadence: new PackCadence(bank, manifest.cadence),
      passes: [],
      simIndex: manifest.passes.findIndex((p) => p.type === "sim"),
      requestedWidth: width,
      requestedHeight: height,
      reads: [],
      gates: new Uint8Array(manifest.passes.length),
      mipmaps: [],
      context,
      skySpec
    };
    context.view = { frame: null, camera: camera.uniforms, environment: null };
    revision.passes = executors(revision);
    for (const [name, target] of Object.entries(manifest.targets ?? {})) {
      revision.mipmaps.push({ name, expression: typeof target.mipmap === "string" ? bank.compile(target.mipmap) : !!target.mipmap, dirty: false });
    }
    revision.reads = revision.passes.map((p) => {
      const refs = "inputs" in p.spec ? Object.values(p.spec.inputs ?? {}) : [];
      return revision.mipmaps.flatMap((mip, i) => refs.some((ref) => ref === "target:" + mip.name || ref === "target:" + mip.name + ":prev") ? [i] : []);
    });
    if (sameId) transferLifecycles(sameId, revision);
    return revision;
  }
  function transferLifecycles(old, next) {
    const changedTargets = /* @__PURE__ */ new Set();
    if (old.resources.targets !== next.resources.targets) for (const name of next.resources.targets.targets.keys()) changedTargets.add(name);
    const paramsChanged = JSON.stringify(old.source.manifest.params) !== JSON.stringify(next.source.manifest.params);
    const derivationChanged = JSON.stringify(old.source.manifest.camera) !== JSON.stringify(next.source.manifest.camera) || JSON.stringify(old.source.manifest.signals) !== JSON.stringify(next.source.manifest.signals);
    for (const pass of next.passes) {
      const prev = old.passes.find((p) => p.spec.id === pass.spec.id);
      let changed = !prev || paramsChanged || derivationChanged || JSON.stringify(prev.spec) !== JSON.stringify(pass.spec) || old.programs.get(pass.spec.id)?.signature !== next.programs.get(pass.spec.id)?.signature;
      if (pass.spec.type === "mesh") {
        for (const file of [pass.spec.geometry, pass.spec.instanceData]) {
          if (file && old.source.text[file] !== next.source.text[file]) changed = true;
        }
      }
      if ("inputs" in pass.spec) for (const ref of Object.values(pass.spec.inputs ?? {})) {
        const [kind, name] = ref.split(":");
        if (kind === "target" && changedTargets.has(name)) changed = true;
        if (kind === "sim" && old.resources.sim !== next.resources.sim) changed = true;
        if (kind === "texture") {
          const a = old.source.manifest.textures?.[name], b = next.source.manifest.textures?.[name];
          if (JSON.stringify(a) !== JSON.stringify(b) || a && b && old.source.images[a.file] !== next.source.images[b.file]) changed = true;
        }
      }
      if (!changed && prev) {
        pass.lifecycle.restore(prev.lifecycle.snapshot());
        if (old.resources.targets === next.resources.targets) pass.restoreState(prev.snapshotState());
      } else {
        const target = targetOf(pass);
        if (target) changedTargets.add(target);
      }
    }
  }
  function pollPending() {
    const p = pending;
    if (!p) return;
    const status = p.load.transaction.poll();
    if (status === "pending") return;
    if (typeof status === "object") {
      pending = null;
      p.resolve(report(p.load.source, [{ code: status.code ?? "compile", ...status.error }]));
      updateStats();
      return;
    }
    let resources = null;
    const samplerMarker = skySamplerCacheMarker(gl);
    try {
      p.load.plan = makePlan(gl, p.load.source, quality, width, height);
      if (p.load.plan.refused) throw new EngineLoadError([{ code: "budget", message: p.load.plan.refused }]);
      resources = allocateResources(
        gl,
        p.load.source,
        p.load.plan,
        quality,
        !p.rebuild && active?.source.id === p.load.source.id ? active.resources : null
      );
      const compiled = p.load.transaction.commit();
      for (const [key, program] of compiled) p.load.programs.get(key).handle = program;
      const next = buildRevision(p.load, resources), previous = active;
      if (p.rebuild) {
        for (const pass of next.passes) pass.reset();
        if (resources.sim && previous?.resources.sim?.id === resources.sim.id) resources.sim.restore(previous.resources.sim.snapshot());
      }
      resources.sim?.ensure(resources.targets.plan.simWidth, resources.targets.plan.simHeight);
      sky2?.select(next.skySpec);
      active = next;
      pending = null;
      stats.issues = passIssues(next);
      if (stats.issues.length) emit({ type: "error", id: next.source.id, layer: next.source.layer, rev: next.source.rev, issues: [...stats.issues] });
      watchdog.bind(`${next.source.id}\0${next.source.layer}\0${next.source.rev}`);
      governor.reset();
      applyPose(next);
      if (!previous || previous.source.id !== next.source.id) lastTime = null;
      if (previous) {
        deletePrograms(gl, previous.programs, next.programs);
        disposeResources(gl, previous.resources, next.resources);
      }
      cleanState();
      updateStats();
      p.resolve({ ok: true, id: next.source.id, layer: next.source.layer, rev: next.source.rev });
      emit({ type: "committed", id: next.source.id, layer: next.source.layer, rev: next.source.rev });
    } catch (error) {
      p.load.transaction.abort();
      deletePrograms(gl, p.load.programs, active?.programs);
      if (resources) disposeResources(gl, resources, active?.resources);
      releaseSkySamplerTexturesSince(gl, samplerMarker);
      if (active) {
        const plan = active.resources.targets.plan;
        active.resources.sim?.ensure(plan.simWidth, plan.simHeight);
        sky2?.select(active.skySpec);
      }
      pending = null;
      const issues = error instanceof EngineLoadError ? error.issues : [{ code: "texture", message: String(error) }];
      p.resolve(report(p.load.source, issues));
      updateStats();
    }
  }
  function replan(r, nextWidth, nextHeight) {
    const plan = makePlan(gl, r.source, quality, nextWidth, nextHeight, true);
    r.requestedWidth = nextWidth;
    r.requestedHeight = nextHeight;
    const previous = r.resources.targets.plan;
    r.resources.targets.reconfigure(plan);
    if (!plan.overBudget) {
      const applied = r.resources.targets.plan;
      r.resources.sim?.ensure(applied.simWidth, applied.simHeight);
      if (previous.width !== applied.width || previous.height !== applied.height || previous.scale !== applied.scale) {
        for (const pass of r.passes) {
          const name = targetOf(pass), spec = name ? r.source.manifest.targets?.[name] : null;
          if (spec && !Array.isArray(spec.size)) pass.reset();
        }
      }
    }
    updateStats();
    return plan;
  }
  function applyPose(r) {
    if (!heldPose) return;
    r.camera.setSourceOverride(heldPose.elevation);
    const dt = cameraFrame.dtSeconds;
    cameraFrame.dtSeconds = 0;
    r.camera.update(cameraFrame);
    cameraFrame.dtSeconds = dt;
    r.resources.sim?.pose({ camY: r.camera.uniforms.uAltitude, emergeAge: heldPose.emergeAge, plungeAge: heldPose.plungeAge });
  }
  const engine = {
    setShaderPack(source) {
      abortPending();
      if (source === null) {
        watchdog.bind(null);
        governor.reset();
        const previous = active;
        active = null;
        heldPose = null;
        lastTime = null;
        if (previous && !lost) {
          deletePrograms(gl, previous.programs);
          disposeResources(gl, previous.resources);
        }
        sky2?.select(null);
        updateStats();
        return Promise.resolve({ ok: true, id: previous?.source.id ?? "", layer: previous?.source.layer ?? "official", rev: previous?.source.rev ?? "" });
      }
      if (disposed || lost) return Promise.resolve(report(source, [{ code: "context", message: "Shader pack context is unavailable" }]));
      return new Promise((resolve) => {
        try {
          const load = prepareLoad(gl, source, quality, width, height, active?.programs ?? null, true, options.slot);
          pending = { load, resolve };
          updateStats();
          pollPending();
        } catch (error) {
          resolve(report(source, error instanceof EngineLoadError ? error.issues : [{ code: "validation", message: String(error) }]));
        }
      });
    },
    render(frame) {
      if (lost || quarantined || disposed) return false;
      const start = now();
      width = frame.width;
      height = frame.height;
      pollPending();
      const r = active;
      if (!r) return false;
      if (r.requestedWidth !== width || r.requestedHeight !== height) governor.plan(replan(r, width, height), start);
      const budget = 1e3 / (r.cadence.evaluate()?.fps ?? 30);
      watchdog.begin(budget);
      if (quarantined) return false;
      try {
        const time = heldPose ? heldTime : frame.time;
        const dt = lastTime === null ? 0 : Math.min(0.2, Math.max(0, time - lastTime));
        lastTime = time;
        const data = r.context.data;
        data.time = time;
        data.dt = dt;
        data.frame = stats.frames;
        data.timeOfDay = frame.timeOfDay;
        data.season = frame.season;
        data.width = width;
        data.height = height;
        data.dpr = frame.dpr;
        data.quality = QUALITY_VALUE[quality];
        data.projection = frame.projection;
        data.environment = r.skySpec ? sky2?.update(time) ?? null : null;
        if (data.environment) {
          updateLighting(lighting, data.environment);
          data.lighting = lighting;
        } else data.lighting = frame.fallbackLighting;
        Object.assign(cameraFrame, frame.camera);
        cameraFrame.pointerX = frame.camera.pointerX;
        cameraFrame.pointerY = frame.camera.pointerY;
        cameraFrame.pointerActive = frame.camera.pointerActive;
        cameraFrame.dragging = frame.camera.dragging;
        cameraFrame.reducedMotion = frame.camera.reducedMotion;
        cameraFrame.win = frame.camera.win;
        cameraFrame.dtSeconds = dt;
        cameraFrame.timeSeconds = time;
        cameraFrame.width = width;
        cameraFrame.height = height;
        r.camera.update(cameraFrame);
        publishFrame(r.bank, data, frame, r.skySpec ? sky2 : null);
        stats.passesRun = stats.drawCalls = stats.simPasses = stats.waterUploads = 0;
        const sim = r.resources.sim;
        const simIndex = r.simIndex;
        if (sim && simIndex >= 0) {
          const simPass = r.passes[simIndex];
          r.gates[simIndex] = Number(simPass.lifecycle.shouldRun(start));
          if (r.gates[simIndex]) {
            simInput.camY = data.camera.uAltitude;
            simInput.dtSeconds = dt;
            simInput.timeSeconds = time;
            simInput.width = r.resources.targets.plan.simWidth;
            simInput.height = r.resources.targets.plan.simHeight;
            simInput.hold = !!heldPose;
            sim.step(simInput);
            simPass.lifecycle.markRan(start);
            stats.simPasses = sim.frameCounters?.drawCalls ?? 0;
            stats.waterUploads = sim.frameCounters?.waterUploads ?? 0;
            stats.drawCalls = stats.simPasses;
          }
          sim.publish(r.bank);
        }
        r.bank.step(dt);
        for (const mip of r.mipmaps) mip.dirty = false;
        for (let i = 0; i < r.passes.length; i++) {
          const pass = r.passes[i];
          if (pass.spec.type !== "sim") r.gates[i] = Number(pass.lifecycle.shouldRun(start));
        }
        r.context.frame = frame;
        r.context.view.frame = frame;
        r.context.view.environment = data.environment;
        const view = r.context.view;
        if (!data.environment) r.context.view = null;
        let touched = stats.simPasses > 0;
        try {
          for (let i = 0; i < r.passes.length; i++) {
            const pass = r.passes[i];
            if (!r.gates[i]) continue;
            if (pass.spec.type === "sim") {
              stats.passesRun++;
              continue;
            }
            for (const index of r.reads[i]) {
              const mip = r.mipmaps[index];
              if (mip.dirty) {
                promotedMipmap(r.resources.targets.targets.get(mip.name));
                mip.dirty = false;
              }
            }
            for (const mip of r.mipmaps) if (mip.name === targetOf(pass)) {
              const enabled = typeof mip.expression === "boolean" ? mip.expression : r.bank.evaluate(mip.expression) !== 0;
              r.resources.targets.targets.get(mip.name).setMipmap(enabled);
            }
            touched ||= "frag" in pass.spec || pass.spec.type === "ws-sky" && !!pass.spec.draw && !!sky2 && !!r.context.view || pass.spec.type === "ws-precip" && !!sky2 && !!r.context.view;
            const result = pass.execute(r.context);
            stats.passesRun++;
            stats.drawCalls += result.drawCalls;
            touched ||= result.drawCalls > 0;
            if (result.complete) pass.lifecycle.markRan(start);
            if (result.complete && result.drawCalls) {
              for (const mip of r.mipmaps) if (mip.name === targetOf(pass)) mip.dirty = true;
            }
          }
          for (const mip of r.mipmaps) if (mip.dirty) promotedMipmap(r.resources.targets.targets.get(mip.name));
        } finally {
          if (touched) cleanState();
          r.context.view = view;
          r.context.frame = null;
          view.frame = null;
        }
        stats.frames++;
        return true;
      } finally {
        frameExtra = options.frameCostHook?.() ?? 0;
        frameBudget = budget;
        stats.lastFrameMs = Math.max(0, now() - start + frameExtra);
        for (const observer of frameObservers) observer(stats.lastFrameMs);
      }
    },
    cadence() {
      if (pending) {
        pendingCadence.fps = pending.load.source.manifest.cadence?.activeFps ?? 30;
        return pendingCadence;
      }
      return active?.cadence.evaluate() ?? null;
    },
    pose(pose) {
      heldPose = { ...pose };
      heldTime = pose.time ?? lastTime ?? 0;
      if (active) applyPose(active);
    },
    releasePose() {
      heldPose = null;
      active?.camera.setSourceOverride(null);
      lastTime = null;
    },
    onContextLost() {
      if (lost || disposed) return;
      lost = true;
      contextLosses++;
      skyNeedsRestore = true;
      watchdog.contextLost();
      governor.reset();
      if (pending) {
        const p = pending;
        pending = null;
        p.resolve(report(p.load.source, [{ code: "context", message: "Context lost while loading pack" }]));
      }
      active?.resources.sim?.onContextLost();
      sky2?.onContextLost?.();
      updateStats();
      forgetSkySamplerTextures(gl);
      if (active) {
        for (const program of active.programs.values()) program.handle = null;
        active.resources.targets.onContextLost();
        active.resources.quad.onContextLost();
        for (const mesh2 of active.resources.meshes.values()) mesh2.onContextLost();
        active.resources.textures.clear();
        active.context.data.sky = null;
      }
    },
    onContextRestored() {
      if (!lost || disposed) return;
      const r = active;
      lost = false;
      watchdog.contextRestored();
      if (quarantined) return;
      if (!r) {
        sky2?.onContextRestored?.();
        skyNeedsRestore = false;
        return;
      }
      try {
        const tx = compileRevision(gl, [...r.programs.values()].map((p) => ({ key: p.key, vert: p.vert, frag: p.frag })), { parallel: null });
        const status = tx.poll();
        if (status !== "ready") {
          tx.abort();
          throw new EngineLoadError([{ code: typeof status === "object" ? status.code ?? "compile" : "compile", ...typeof status === "object" ? status.error : { message: "Context restore compilation pending" } }]);
        }
        const handles = tx.commit();
        for (const [key, handle] of handles) r.programs.get(key).handle = handle;
        r.resources.targets.rebuild(gl);
        r.resources.quad.rebuild(gl);
        for (const mesh2 of r.resources.meshes.values()) mesh2.rebuild(gl);
        r.resources.textures.clear();
        uploadPackTextures(gl, r.source, r.resources.textures);
        r.resources.sim?.onContextRestored(gl);
        sky2?.onContextRestored?.();
        skyNeedsRestore = false;
        r.passes = executors(r);
        applyPose(r);
        lastTime = null;
        stats.issues = passIssues(r);
        cleanState();
        updateStats();
      } catch (error) {
        quarantined = true;
        deletePrograms(gl, r.programs);
        for (const p of r.programs.values()) p.handle = null;
        r.resources.targets.dispose();
        r.resources.quad.dispose();
        for (const mesh2 of r.resources.meshes.values()) mesh2.dispose();
        for (const texture of r.resources.textures.values()) gl.deleteTexture(texture);
        r.resources.textures.clear();
        report(r.source, error instanceof EngineLoadError ? error.issues : [{ code: "context", message: String(error) }]);
        updateStats();
      }
    },
    stats() {
      updateStats();
      return stats;
    },
    subscribe(listener) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    clearQuarantine() {
      quarantined = false;
      contextLosses = 0;
      watchdog.reset();
      governor.reset();
      if (active && !lost) {
        if (skyNeedsRestore) {
          sky2?.onContextRestored?.();
          skyNeedsRestore = false;
        }
        abortPending();
        try {
          const load = prepareLoad(gl, active.source, quality, width, height, null, false);
          pending = { load, resolve: () => {
          }, rebuild: true };
          pollPending();
          if (stats.issues.some((issue) => issue.code !== "budget" || !issue.pass)) quarantined = true;
        } catch (error) {
          quarantined = true;
          report(active.source, error instanceof EngineLoadError ? error.issues : [{ code: "context", message: String(error) }]);
        }
      }
      updateStats();
    },
    dispose() {
      if (disposed) return;
      abortPending();
      watchdog.dispose();
      if (active && !lost) {
        deletePrograms(gl, active.programs);
        disposeResources(gl, active.resources);
      }
      if (!lost) disposeSkySamplerTextures(gl);
      active = null;
      disposed = true;
      sky2?.select(null);
      listeners.clear();
      frameObservers.clear();
      updateStats();
    }
  };
  const hooks = {
    setQuality(level) {
      if (quality === level || lost || disposed) return active?.resources.targets.plan ?? null;
      quality = level;
      const plan = active ? replan(active, width, height) : null;
      if (active) {
        for (const mesh2 of active.resources.meshes.values()) mesh2.setQuality(level);
        active.bank.set("quality", QUALITY_VALUE[level]);
        active.context.data.quality = QUALITY_VALUE[level];
      }
      emit({ type: "quality", level });
      updateStats();
      if (plan) governor.plan(plan, now());
      return plan;
    },
    quarantine(reason) {
      if (quarantined) return;
      watchdog.quarantine();
      quarantined = true;
      updateStats();
      if (active) emit({ type: "quarantine", id: active.source.id, layer: active.source.layer, rev: active.source.rev, reason });
    },
    get contextLosses() {
      return contextLosses;
    },
    observeFrames(listener) {
      frameObservers.add(listener);
      return () => {
        frameObservers.delete(listener);
      };
    }
  };
  internals.set(engine, hooks);
  let frameExtra = 0, frameBudget = 1e3 / 30;
  const governor = createQualityGovernor({
    quality: () => quality,
    setQuality: hooks.setQuality,
    fits(level) {
      if (!active) return false;
      const plan = active.resources.targets.plan;
      return !planTargets(active.source.manifest, { ...plan.options, width, height, quality: level, running: true }).overBudget;
    }
  });
  const watchdog = createFrameWatchdog(gl, now, {
    quarantine: hooks.quarantine,
    measured: (milliseconds, budget) => governor.observe(milliseconds, budget, now())
  });
  hooks.observeFrames((milliseconds) => watchdog.end(milliseconds, frameExtra, frameBudget));
  return engine;
}

// src/shader-pack/sky-camera.ts
function createSkyCamera() {
  return {
    eye: [0, 0, 0],
    forward: [0, 0, -1],
    right: [1, 0, 0],
    up: [0, 1, 0],
    yaw: 0,
    pitch: 0,
    fovY: 0,
    aspect: 1,
    near: 0.35,
    far: 2e4,
    tanHalfY: 0,
    tanHalfX: 0,
    width: 1,
    height: 1,
    proj: new Float32Array(16),
    view: new Float32Array(16),
    viewProj: new Float32Array(16)
  };
}
function updateSkyCamera(out, view) {
  const c = view.camera, sy = Math.sin(c.uCamYaw), cy = Math.cos(c.uCamYaw);
  const sp = Math.sin(c.uCamPitch), cp = Math.cos(c.uCamPitch);
  for (let i = 0; i < 3; i++) {
    out.eye[i] = c.uCamPos[i];
    out.forward[i] = c.uCamForward[i];
  }
  out.right[0] = cy;
  out.right[1] = 0;
  out.right[2] = sy;
  out.up[0] = -sy * sp;
  out.up[1] = cp;
  out.up[2] = cy * sp;
  out.yaw = c.uCamYaw;
  out.pitch = c.uCamPitch;
  out.fovY = c.uFovY;
  out.width = view.frame.width;
  out.height = view.frame.height;
  out.aspect = out.width / Math.max(1, out.height);
  out.tanHalfY = Math.tan(out.fovY / 2);
  out.tanHalfX = out.tanHalfY * out.aspect;
  const v = out.view, p = out.proj, n = out.near, f = out.far;
  v.fill(0);
  p.fill(0);
  for (let i = 0; i < 3; i++) {
    v[i * 4] = out.right[i];
    v[i * 4 + 1] = out.up[i];
    v[i * 4 + 2] = -out.forward[i];
    v[12] = v[12] - out.right[i] * out.eye[i];
    v[13] = v[13] - out.up[i] * out.eye[i];
    v[14] = v[14] + out.forward[i] * out.eye[i];
  }
  v[15] = 1;
  p[0] = 1 / out.tanHalfX;
  p[5] = 1 / out.tanHalfY;
  p[10] = (f + n) / (n - f);
  p[11] = -1;
  p[14] = 2 * f * n / (n - f);
  out.viewProj.set(c.uViewProj);
  return out;
}

// src/shader-pack/sky-host-gallery.ts
function createGallerySkyHost(sky2, gl) {
  let selected = null;
  const camera = createSkyCamera();
  const binding = {
    bindSamplers: (program, firstUnit = 0, prevUnit) => sky2.bindSamplers(gl, program, firstUnit, prevUnit),
    getNoiseTexture: () => sky2.getPackNoiseTexture()
  };
  return {
    select(spec) {
      selected = spec;
    },
    update() {
      return selected ? sky2.getEnvironmentFrame() : null;
    },
    binding: () => selected ? binding : null,
    drawBackdrop(view) {
      if (selected?.sky) sky2.drawSkyBackdrop(updateSkyCamera(camera, view));
    },
    drawPrecipitation(view) {
      if (!selected?.precip || !precipitationActive(view.environment)) return false;
      return sky2.drawPrecipitation(updateSkyCamera(camera, view), true) > 0;
    },
    precipitationActive: () => !!selected?.precip && precipitationActive(sky2.getEnvironmentFrame()),
    busy: () => !!selected && sky2.isTransitioning()
  };
}

// src/scenery/ground-shader-pack.ts
var seasons = ["spring", "summer", "autumn", "winter"];
function createShaderPackGround(gl, sky2, source, frameCostHook) {
  const engine = createShaderPackEngine(gl, { slot: "gallery", sky: createGallerySkyHost(sky2, gl), frameCostHook });
  let requested = null, committed = null;
  let resizedWidth, resizedHeight;
  const frame = {
    width: 1,
    height: 1,
    dpr: 1,
    y: 0,
    rows: 1,
    time: 0,
    timeOfDay: 0.5,
    season: 0,
    projection: [0, 0, 0, 0],
    fallbackLighting: reusableLighting(),
    camera: { distancePx: 0, maxScrollPx: 0, frameHeightPx: 1, offsetPx: 0 }
  };
  const stats = { drawCalls: 0, grassInstances: 0 };
  engine.subscribe((event) => {
    if (event.type === "committed" && requested?.id === event.id && requested.layer === event.layer && requested.rev === event.rev) committed = requested;
  });
  function setShaderPack(next) {
    requested = next;
    if (!next) committed = null;
    return engine.setShaderPack(next);
  }
  const ground = {
    id: "shader-pack",
    getCameraDefaults() {
      const c = (committed ?? requested)?.manifest.camera?.gallery;
      return {
        eye: [...c?.eye ?? [0, 0, 0]],
        yaw: (c?.yawDeg ?? 0) * Math.PI / 180,
        pitch: (c?.pitchDeg ?? 0) * Math.PI / 180,
        fovYDeg: c?.fovYDeg ?? 50
      };
    },
    getGrassCount: () => 0,
    setQuality() {
    },
    render(camera, skyBase) {
      return ground.renderFrame(camera, skyBase);
    },
    renderFrame(camera, skyBase, input) {
      const env = skyBase.getEnvironmentFrame();
      frame.width = input?.width ?? resizedWidth ?? camera.width;
      frame.height = input?.height ?? resizedHeight ?? camera.height;
      frame.rows = frame.height;
      frame.time = input?.elapsed ?? env.time;
      frame.camera.frameHeightPx = frame.height;
      frame.camera.pointerX = input?.pointerX ?? 0.5;
      frame.camera.pointerY = input?.pointerY ?? 0.5;
      frame.camera.pointerActive = input?.pointerActive ?? false;
      frame.camera.dragging = input?.dragging ?? false;
      frame.camera.reducedMotion = input?.reducedMotion ?? false;
      frame.season = seasons.indexOf(env.season);
      updateLighting(frame.fallbackLighting, env);
      engine.render(frame);
      stats.drawCalls = engine.stats().drawCalls;
      return stats;
    },
    // Engine resources resize transactionally on the next render(frame).
    resize(width, height) {
      resizedWidth = width;
      resizedHeight = height;
    },
    onContextLost() {
      engine.onContextLost();
    },
    onContextRestored(_gl) {
      engine.onContextRestored();
    },
    setShaderPack,
    onShaderPackEvent: (listener) => engine.subscribe(listener),
    clearQuarantine: () => engine.clearQuarantine(),
    cadence: () => engine.cadence(),
    stats: () => engine.stats(),
    dispose: () => engine.dispose()
  };
  if (source) void setShaderPack(source);
  return ground;
}

// src/scenery/pack-host.ts
function createSceneryPackHost(changed, frameCostHook) {
  let ground = null, sky2 = null;
  let context = null;
  let requested = null;
  let committed = null;
  let queued = null;
  let disposed = false, restoring = false;
  const listeners = /* @__PURE__ */ new Set();
  const view = {
    getEnvironmentFrame: () => sky2.getEnvironmentFrame(),
    isTransitioning: () => sky2.isTransitioning(),
    bindSamplers: (...args) => sky2.bindSamplers(...args),
    getPackNoiseTexture: () => sky2.getPackNoiseTexture(),
    drawSkyBackdrop: (...args) => sky2.drawSkyBackdrop(...args),
    drawPrecipitation: (...args) => sky2.drawPrecipitation(...args)
  };
  function load(source) {
    requested = source;
    if (!source) committed = null;
    const result = ground.setShaderPack(source);
    changed();
    return result;
  }
  function ensureGround() {
    if (ground || restoring || !context || !sky2 || !requested) return;
    ground = createShaderPackGround(context, view, void 0, frameCostHook);
    ground.onShaderPackEvent((event) => {
      if (event.type === "committed") committed = { id: event.id, layer: event.layer, rev: event.rev };
      changed();
      for (const listener of listeners) listener(event);
    });
  }
  return {
    ensure(gl, nextSky) {
      sky2 = nextSky;
      context = gl;
      if (restoring) {
        restoring = false;
        ground?.onContextRestored(gl);
      }
      ensureGround();
      if (queued) {
        const q = queued;
        queued = null;
        load(q.source).then(q.resolve);
      }
    },
    setShaderPack(source) {
      if (disposed) return Promise.resolve(null);
      requested = source;
      if (!source) committed = null;
      ensureGround();
      if (!source && !ground) {
        queued?.resolve({ ok: false, superseded: true });
        queued = null;
        return Promise.resolve(null);
      }
      if (ground && !restoring) return load(source);
      queued?.resolve({ ok: false, superseded: true });
      requested = source;
      return new Promise((resolve) => {
        queued = { source, resolve };
      });
    },
    ground: () => requested && ground && !ground.stats().quarantined && (ground.stats().pending || committed) ? ground : null,
    pack: () => ground?.stats().quarantined ? null : committed,
    pending: () => ground?.stats().pending ?? false,
    cadence: () => ground?.stats().quarantined ? null : ground?.cadence() ?? null,
    subscribe(listener) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    clearQuarantine() {
      ground?.clearQuarantine();
      changed();
    },
    onContextLost() {
      restoring = true;
      ground?.onContextLost();
    },
    dispose() {
      disposed = true;
      queued?.resolve({ ok: false, superseded: true });
      queued = null;
      ground?.dispose();
      ground = null;
      sky2 = null;
      committed = null;
      listeners.clear();
    }
  };
}

// src/shader-pack/canvas-frame-cost.ts
function canvasFrameCost(canvas) {
  let cost = 0;
  Object.defineProperty(canvas, "__wsShaderPackFrameCost", {
    configurable: true,
    value: (milliseconds) => {
      cost = Number.isFinite(milliseconds) ? Math.max(0, milliseconds) : 0;
    }
  });
  return () => cost;
}

// src/scenery/scenery-host.ts
var mounts = /* @__PURE__ */ new Set();
var retained = null;
function applyWeatherState(payload) {
  retained = payload === null ? null : { ...payload };
  for (const host of mounts) host.applyWeatherState(retained);
}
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
  const setTimer = options.setTimeout ?? win?.setTimeout?.bind(win) ?? globalThis.setTimeout;
  const cancelTimer = options.clearTimeout ?? win?.clearTimeout?.bind(win) ?? globalThis.clearTimeout;
  const mql = win?.matchMedia?.("(prefers-reduced-motion: reduce)") ?? null;
  let reduced = options.reduced ?? mql?.matches ?? false;
  let yaw = 0, pitch = 0, targetYaw = 0, targetPitch = 0;
  const input = {
    dt: 0,
    elapsed: 0,
    width: 1,
    height: 1,
    pointerX: 0.5,
    pointerY: 0.5,
    pointerActive: false,
    dragging: false,
    reducedMotion: reduced
  };
  let pointerAttached = false;
  const center = () => {
    targetYaw = 0;
    targetPitch = 0;
    input.pointerX = 0.5;
    input.pointerY = 0.5;
    input.pointerActive = false;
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
    targetYaw = clamp(Number.isNaN(nx) ? 0 : nx, -1, 1) * 3 * DEG;
    targetPitch = clamp(Number.isNaN(ny) ? 0 : ny, -1, 1) * 1.8 * DEG;
    input.pointerX = clamp(Number.isNaN(nx) ? 0 : nx, -1, 1) * 0.5 + 0.5;
    input.pointerY = clamp(Number.isNaN(ny) ? 0 : ny, -1, 1) * 0.5 + 0.5;
    input.pointerActive = true;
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
  let rawW = rect?.width ?? 0, rawH = rect?.height ?? 0;
  let width = Math.max(1, rawW), height = Math.max(1, rawH);
  let hiResSupported = false, initialTierResolved = false;
  let tierTimer = null, pendingTier = null;
  function clearTierTimer() {
    if (tierTimer !== null) cancelTimer(tierTimer);
    tierTimer = null;
    pendingTier = null;
  }
  function initialTier() {
    initialTierResolved = rawW > 0 && rawH > 0;
    return selectInitialTier(rawW, rawH, win?.devicePixelRatio || 1, hiResSupported);
  }
  function scheduleTierCheck() {
    if (!sky2 || !ready || disposed || lost || rawW <= 0 || rawH <= 0) {
      clearTierTimer();
      return;
    }
    const current = sky2.getProfile().tier;
    if (!initialTierResolved) {
      const tier = initialTier();
      if (tier !== current) sky2.setTier(tier);
      return;
    }
    const candidate = evaluateTierCandidate(current, rawW, rawH, win?.devicePixelRatio || 1, hiResSupported);
    if (candidate === current) {
      clearTierTimer();
      return;
    }
    if (pendingTier === candidate) return;
    clearTierTimer();
    pendingTier = candidate;
    tierTimer = setTimer(() => {
      clearTierTimer();
      if (disposed || lost || !sky2 || !ready) return;
      const tier = sky2.getProfile().tier;
      if (rawW > 0 && rawH > 0 && candidate !== tier && evaluateTierCandidate(tier, rawW, rawH, win?.devicePixelRatio || 1, hiResSupported) === candidate) {
        sky2.setTier(candidate);
        if (visible()) wake(true);
      }
    }, TIER_HOLD_MS);
  }
  let intersecting = !rect || rect.width > 0 && rect.height > 0;
  let gl = null;
  try {
    const flags = { alpha: false, antialias: true, depth: true, stencil: false, powerPreference: "low-power", preserveDrawingBuffer: false };
    gl = options.glFactory ? options.glFactory(canvas, flags) : canvas.getContext("webgl2", flags);
  } catch {
  }
  let sky2;
  let ground;
  let packDirty = false;
  const frameCostHook = canvasFrameCost(canvas);
  const packs = createSceneryPackHost(() => {
    packDirty = true;
    lastSlot = -1;
    if (visible()) schedule();
  }, frameCostHook);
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
  function attributes(s = state()) {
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
      tier: sky2?.getProfile().tier ?? 1,
      transitioning: sky2?.isTransitioning() ?? false,
      frames,
      fpsMode: visible() && (!reduced || packs.pending() || !!sky2?.isTransitioning()) ? fpsMode() : 0,
      idle,
      seed: s.seed,
      archetype: resolveArchetype(s.seed, s.archetype, s.weatherState.weather ?? "partly_cloudy"),
      width,
      height,
      pack: packs.pack()
    };
  }
  function fpsMode() {
    const cadence = packs.cadence();
    return Math.max(reduced || idle ? 6 : 30, cadence?.active ? cadence.fps : 0);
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
    clearTierTimer();
    ground?.dispose();
    ground = void 0;
    sky2?.dispose();
    sky2 = void 0;
  }
  function fail(reason) {
    ready = false;
    stats.failed = true;
    handle.dispose();
    options.onFallback?.(reason);
  }
  function initialize(restoring = false) {
    if (!gl || disposed) return;
    hiResSupported = supportsHiResTier(gl);
    initialTierResolved = false;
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
    function finish2(nextSky, nextGround) {
      if (cancelled()) {
        nextGround.dispose();
        nextSky.dispose();
        return;
      }
      sky2 = nextSky;
      sky2.setReducedMotion(reduced);
      ground = nextGround;
      ground.setQuality("balanced");
      const s = state();
      sky2.applyWeatherState({ ...s.weatherState, seed: s.seed, archetype: s.archetype });
      sky2.setRuntimeBlend(s);
      appliedSeed = s.seed;
      weatherDirty = false;
      ready = true;
      current.ready = true;
      current.totalInitMs = performance.now() - startedAt;
      packs.ensure(context, sky2);
      scheduleTierCheck();
      attributes(s);
      if (restoring) options.onContextRestored?.(getInitStats());
      options.onReady?.(getInitStats());
      wake();
    }
    const skyOptions = () => ({
      tier: initialTier(),
      display: GALLERY_DISPLAY,
      // One 1024 × 64 strip per refinement frame on capable hardware.
      profile: hiResSupported ? { burstTiles: 16 } : void 0
    });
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
          nextSky = await createSkyBaseAsync(context, skyOptions(), tasks);
          if (cancelled()) throw new InitCancelled();
          nextGround = registry.createAsync ? await registry.createAsync(groundId, context, tasks) : await runInitAsync((function* () {
            return registry.create(groundId, context);
          })(), tasks);
          if (cancelled()) throw new InitCancelled();
          finish2(nextSky, nextGround);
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
        sky2 = createSkyBase(context, skyOptions(), tasks);
        const start = performance.now();
        ground = registry.create(groundId, context);
        tasks.onStage?.({ name: "ground adapter", ms: performance.now() - start });
        finish2(sky2, ground);
      } catch {
        current.totalInitMs = performance.now() - startedAt;
        if (!cancelled()) fail("webgl2-init-failed");
      }
    }
  }
  function render(dt) {
    if (!gl || !sky2 || !ground) return;
    packDirty = false;
    scheduleTierCheck();
    const profile = sky2.getProfile();
    const pack = packs.pack();
    const native = hiResSupported && !pack && ground.id === DEFAULT_GROUND_ID;
    const dpr = Math.min(
      win?.devicePixelRatio || 1,
      native ? 2 : profile.maxDpr,
      Math.sqrt(profile.maxBackingPixels / (width * height))
    );
    const w = Math.max(1, Math.floor(width * dpr)), h = Math.max(1, Math.floor(height * dpr));
    if (canvas.width !== w) canvas.width = w;
    if (canvas.height !== h) canvas.height = h;
    elapsed += dt;
    const s = state();
    if (weatherDirty || appliedSeed !== s.seed) {
      sky2.applyWeatherState({ ...s.weatherState, seed: s.seed, archetype: s.archetype });
      weatherDirty = false;
      appliedSeed = s.seed;
    }
    sky2.setRuntimeBlend(s);
    sky2.stepBake(dt, elapsed);
    if (dragging()) center();
    if (yaw !== targetYaw) yaw = dampAngle(yaw, targetYaw, dt);
    if (pitch !== targetPitch) pitch = dampAngle(pitch, targetPitch, dt);
    const renderer = packs.ground() ?? ground;
    const base = (pack ? renderer : ground).getCameraDefaults();
    const camera = buildCamera({ ...base, yaw: (base.yaw ?? 0) + yaw, pitch: (base.pitch ?? 0) + pitch, eye: [base.eye[0], base.eye[1] + (reduced ? 0 : Math.sin(elapsed * 0.42) * 0.025), base.eye[2]], width: canvas.width, height: canvas.height, near: 0.35, far: 2e4 });
    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    gl.viewport(0, 0, canvas.width, canvas.height);
    gl.clearColor(0.05, 0.07, 0.11, 1);
    gl.clearDepth(1);
    gl.depthMask(true);
    gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT);
    input.dt = dt;
    input.elapsed = elapsed;
    input.width = canvas.width;
    input.height = canvas.height;
    input.dragging = dragging();
    input.reducedMotion = reduced;
    renderer.resize?.(canvas.width, canvas.height);
    renderer.update?.(elapsed, dt, sky2.getEnvironmentState());
    if (renderer.renderFrame) {
      renderer.renderFrame(camera, sky2, input);
      if (renderer !== ground && !packs.pack()) {
        ground.resize?.(canvas.width, canvas.height);
        ground.update?.(elapsed, dt, sky2.getEnvironmentState());
        ground.render(camera, sky2);
        sky2.drawSkyBackdrop(camera);
        sky2.drawPrecipitation(camera, true);
      }
    } else {
      ground.render(camera, sky2);
      sky2.drawSkyBackdrop(camera);
      sky2.drawPrecipitation(camera, true);
    }
    frames++;
    attributes(s);
  }
  function tick(time) {
    pending = null;
    if (!visible() || reduced && !sky2?.isTransitioning() && !packs.pending() && !packDirty) {
      visibleBefore = visible();
      stop();
      return;
    }
    if (!started) {
      started = true;
      lastActivityMs = time;
    }
    clock = time;
    const env = sky2?.getEnvironmentFrame();
    const held = Math.abs(targetYaw - yaw) > 1e-4 || Math.abs(targetPitch - pitch) > 1e-4 || sky2?.isTransitioning() || !!(env?.precipEnabled && env.precipType > 0 && env.precipIntensity > 0.01);
    idle = !held && (options.isIdle ? options.isIdle() : time - lastActivityMs >= (options.idleAfterMs ?? 5e3));
    const mode = fpsMode(), slot = Math.floor(time * mode / 1e3 + 1e-7);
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
      render(reduced ? 0 : dt);
    } else {
      drewLastTick = false;
    }
    if (reduced && !sky2?.isTransitioning() && !packs.pending()) stop();
    else schedule();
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
      if (!visibleBefore || force || frames === 0) render(0);
      if (sky2?.isTransitioning() || packs.pending() || packDirty) schedule();
      else stop();
    } else if (pending === null) pending = raf?.(tick) ?? null;
    visibleBefore = v;
  }
  const handle = {
    setShaderPack: (source) => packs.setShaderPack(source),
    onShaderPackEvent: (listener) => packs.subscribe(listener),
    clearQuarantine: () => packs.clearQuarantine(),
    setPresentation(value) {
      if (disposed) return;
      const resized = value.width !== void 0 && value.width !== presentation.width || value.height !== void 0 && value.height !== presentation.height;
      const themed = value.theme !== void 0 && value.theme !== presentation.theme;
      presentationSet = true;
      presentation = { ...presentation, ...value };
      if (value.width !== void 0) {
        rawW = value.width;
        width = Math.max(1, rawW);
      }
      if (value.height !== void 0) {
        rawH = value.height;
        height = Math.max(1, rawH);
      }
      scheduleTierCheck();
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
      packs.dispose();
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
    clearTierTimer();
    e.preventDefault();
    lost = true;
    ready = false;
    initEpoch++;
    visibleBefore = false;
    restorePending = false;
    stop();
    flushInitWaiters();
    packs.onContextLost();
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
      sky2?.setReducedMotion(reduced);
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
        rawW = box?.inlineSize ?? entry.contentRect.width;
        width = Math.max(1, rawW);
        rawH = box?.blockSize ?? entry.contentRect.height;
        height = Math.max(1, rawH);
      }
      scheduleTierCheck();
      activity();
      wake(true);
    });
    observer.observe(host);
    cleanup.push(() => observer.disconnect());
  }
  if (!external && win) listen(win, "resize", () => {
    const r = host.getBoundingClientRect();
    rawW = r.width;
    rawH = r.height;
    width = Math.max(1, rawW);
    height = Math.max(1, rawH);
    scheduleTierCheck();
    activity();
    wake(true);
  });
  if (options.shaderPack) void packs.setShaderPack(options.shaderPack);
  initialize();
  return handle;
}
export {
  CONCRETE_ARCHETYPES,
  SKY_ARCHETYPES,
  applyWeatherState,
  createGroundRegistry,
  defaultDailySeed,
  defaultGroundRegistry,
  mount,
  resolveArchetype,
  wmoToWeatherState
};
