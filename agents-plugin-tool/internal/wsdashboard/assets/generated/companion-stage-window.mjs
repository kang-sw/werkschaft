// Generated from TypeScript sources. DO NOT EDIT.

// src/scenery/init-tasks.ts
var InitCancelled = class extends Error {
  constructor() {
    super("Scenery initialization cancelled");
  }
};
function recordStage(tasks, start, result) {
  tasks.onStage?.({ name: result.done ? "initialization finalize" : result.value, ms: performance.now() - start });
}
function runInitSync(steps2, tasks = {}) {
  try {
    for (; ; ) {
      if (tasks.cancelled?.()) throw new InitCancelled();
      const start = performance.now();
      const result = steps2.next();
      recordStage(tasks, start, result);
      if (result.done) return result.value;
    }
  } finally {
    steps2.return(void 0);
  }
}
function withInitGeometry(gl, staged, build2) {
  if (!staged) return build2();
  const vao = gl.getParameter(gl.VERTEX_ARRAY_BINDING);
  const buffer = gl.getParameter(gl.ARRAY_BUFFER_BINDING);
  try {
    return build2();
  } finally {
    if (!gl.isContextLost()) {
      gl.bindVertexArray(vao);
      gl.bindBuffer(gl.ARRAY_BUFFER, buffer);
    }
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
        const deleting = String(key).startsWith("delete");
        if (deleting && target.isContextLost()) return;
        const result = Reflect.apply(value, target, args);
        const remove = pairs[String(key)];
        if (remove) {
          if (!result) throw new Error("WebGL allocation failed: " + String(key));
          deletes.set(result, () => Reflect.apply(Reflect.get(target, remove), target, [result]));
        }
        if (deleting && args[0]) deletes.delete(args[0]);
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
      if (!context.isContextLost()) for (const remove of [...deletes.values()].reverse()) remove();
      deletes.clear();
    }
  };
}

// src/scenery/math-utils.ts
var DEG = Math.PI / 180;
var TAU = Math.PI * 2;
var clamp = (x, lo, hi) => x < lo ? lo : x > hi ? hi : x;
var lerp = (a, b, t) => a + (b - a) * t;
var mod = (x, m) => (x % m + m) % m;
var finite = (x, fb) => Number.isFinite(x) ? x : fb;
function smoothstep(e0, e1, x) {
  const t = clamp((x - e0) / (e1 - e0), 0, 1);
  return t * t * (3 - 2 * t);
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

// src/scenery/sky-shaders-air.ts
var medium = `#version 300 es
precision highp float;
precision highp sampler2D;
uniform vec3 uAir; // aerosol loading, overcast, night adaptation
out vec4 outColor;
const float earth = 6360.0;
const float roof = 100.0;
const vec3 rayleigh = vec3(0.005802, 0.013558, 0.0331);
const vec3 ozone = vec3(0.00065, 0.001881, 0.000085);

vec3 airAt(float h, out vec3 r, out float m) {
  r = rayleigh * exp(-h / 8.0);
  m = 0.003996 * uAir.x * exp(-h / 1.2);
  return r + m * 1.11 + ozone * max(0.0, 1.0 - abs(h - 25.0) / 15.0);
}
float pathEnd(float h, float y) {
  float b = (earth + h) * y;
  float ground = b*b - h * (2.0*earth + h);
  if (y < 0.0 && ground >= 0.0) return -b - sqrt(ground);
  return sqrt(b*b + (roof-h)*(2.0*earth + h + roof)) - b;
}
float altitude(float h, float y, float t) {
  float r = earth + h;
  return max(0.0, sqrt(r*r + t*(2.0*r*y + t)) - earth);
}
vec2 airCoord(float h, float y) {
  return vec2(sqrt(clamp((y+0.2)/1.2,0.0,1.0)), sqrt(h/roof));
}
float solarCos(float x) { return 1.2*x*x - 0.2; }
`;
var TRANSMITTANCE_FRAGMENT = medium + `
void main() {
  vec2 uv = gl_FragCoord.xy / vec2(128,48);
  float h = roof * uv.y*uv.y, y = solarCos(uv.x);
  float end = pathEnd(h,y);
  vec3 tau = vec3(0.0);
  for (int i=0; i<40; ++i) {
    vec3 r; float m;
    tau += airAt(altitude(h,y,end*(float(i)+0.5)/40.0), r, m);
  }
  float lit = step(roof-0.1, altitude(h,y,end));
  outColor = vec4(lit * exp(-tau * (end/40.0)), 1.0);
}`;
var MULTIPLE_FRAGMENT = medium + `
uniform sampler2D uTrans;
void main() {
  vec2 uv = gl_FragCoord.xy / vec2(32,16);
  float h = roof*uv.y*uv.y, sunY = solarCos(uv.x);
  vec3 source = vec3(0.0), feedback = vec3(0.0);
  for (int j=0; j<12; ++j) {
    float y = (float(j)+0.5)/6.0 - 1.0;
    float mu = sunY*y + sqrt((1.0-y*y)*(1.0-sunY*sunY))*cos(float(j)*2.399963);
    float ds = pathEnd(h,y)/16.0;
    vec3 T = vec3(1.0);
    for (int i=0; i<16; ++i) {
      float t = ds*(float(i)+0.5);
      float a = altitude(h,y,t);
      vec3 r; float m;
      vec3 k = airAt(a,r,m), tr = exp(-k*ds);
      vec3 scatter = T * (r+m) * (1.0-tr) / max(k, vec3(1e-8));
      float localSun = ((earth+h)*sunY + mu*t)/(earth+a);
      source += scatter * textureLod(uTrans,airCoord(a,localSun),0.0).rgb;
      feedback += scatter;
      T *= tr;
    }
    if (altitude(h,y,16.0*ds) < 0.1)
      source += T * 0.22 * max(sunY,0.0) * textureLod(uTrans,airCoord(0.0,sunY),0.0).rgb;
  }
  outColor = vec4(source / max(vec3(0.1),12.0-feedback),1.0);
}`;
var VIEW_FRAGMENT = medium + `
uniform sampler2D uTrans;
uniform sampler2D uMulti;
uniform float uSunY;
uniform float uEncoded;
void main() {
  vec2 p = gl_FragCoord.xy - 0.5;
  float x = p.x/191.0;
  float night = smoothstep(0.08,1.0,uAir.z);
  float twilight = 1.0 - smoothstep(0.12,0.48,uSunY);
  // The presets keep a positive key elevation for terrain, even at night.
  // Continue the atmospheric solar path through civil twilight.
  float ySun = uSunY - twilight * (0.121 + 0.035*smoothstep(0.14,0.21,uSunY)) - night * (uSunY + 0.16);
  if (p.y > 126.5) {
    vec3 direct = textureLod(uTrans,airCoord(x*12.0,ySun),0.0).rgb;
    outColor = vec4(mix(direct,vec3(0.023,0.036,0.068),night),1.0);
    return;
  }
  bool aerial = p.y >= 96.0;
  float v = aerial ? (p.y-96.0)/30.0 : p.y/95.0;
  float y = v*v;
  float mu = y*ySun + sqrt(max(0.0,(1.0-y*y)*(1.0-ySun*ySun))) * (2.0*x-1.0);
  float pr = 0.75*(1.0+mu*mu);
  float pm = 0.3916 / pow(max(0.001,1.6084-1.56*mu),1.5);
  float end = aerial ? 48.0*x : pathEnd(0.0,y);
  vec3 T = vec3(1.0), L = vec3(0.0);
  for (int i=0;i<36;++i) {
    float f = float(i)/36.0;
    float ds = end*(2.0*f+1.0/36.0)/36.0;
    float t = end*f*f + 0.5*ds;
    float h = altitude(0.0,y,t);
    vec3 r; float m;
    vec3 k = airAt(h,r,m);
    vec3 tr = exp(-ds*k);
    if (!aerial) {
      vec2 uv = airCoord(h,(earth*ySun + t*mu)/(earth+h));
      vec3 single = textureLod(uTrans,uv,0.0).rgb * (pr*r + pm*m);
      vec3 higher = textureLod(uMulti,uv,0.0).rgb * (r+m);
      L += T * (single + higher) * (1.0-tr) / max(k,vec3(1e-8));
    }
    T *= tr;
  }
  if (aerial) { outColor = vec4(T,1.0); return; }
  L *= vec3(1.14,1.43,1.86);
  L *= mix(vec3(1.0),vec3(1.32,0.94,0.94),twilight);
  L += (1.0-T) * vec3(0.018,0.035,0.095) * night;
  L = mix(L,vec3(dot(L,vec3(0.23,0.68,0.09)))*vec3(0.82,0.91,1.04),uAir.y*0.92);
  L *= 1.0 - uAir.y*0.36;
  outColor = vec4(uEncoded > 0.5 ? sqrt(L/8.0) : L,1.0);
}`;
var AIR_LOOKUP = `
vec3 skyRadiance(sampler2D atlas, vec3 d, vec3 sun, float encoded) {
  float az = dot(d.xz,sun.xz) * inversesqrt(max(1e-10,dot(d.xz,d.xz)*dot(sun.xz,sun.xz)));
  vec2 p = vec2(95.5*(1.0+clamp(az,-1.0,1.0)),95.0*sqrt(max(0.0,d.y)));
  vec3 L = textureLod(atlas,(p+0.5)/vec2(192,128),0.0).rgb;
  return encoded > 0.5 ? L*L*8.0 : L;
}
vec3 directLight(sampler2D atlas, float km) {
  return textureLod(atlas,vec2((0.5+191.0*clamp(km/12.0,0.0,1.0))/192.0,127.5/128.0),0.0).rgb;
}
`;

// src/scenery/sky-shaders-contract.ts
var SHADOW_TEX_SIZE = 256;
var SHADOW_EXTENT_M = 4e3;
var LAYER_COUNT = 4;
var MAX_HEROES = 8;
var MAX_LOBES = 64;
var NOISE_SIZE = 64;
var DEG2 = Math.PI / 180;
var LAYERS = [
  { name: "cirrus", w: 1024, h: 256, periodDeg: 180, el: [0, Math.PI / 2], sweep: 0.14, phaseGain: 0.45, texelRad: 31e-4 },
  { name: "hero", w: 2048, h: 512, periodDeg: 180, el: [-0.035, 1.14], sweep: 0.32, phaseGain: 1, texelRad: 15e-4 },
  { name: "bank", w: 2048, h: 512, periodDeg: 180, el: [-0.03, 0.82], sweep: 0.72, phaseGain: 1, texelRad: 15e-4 },
  { name: "near", w: 2048, h: 512, periodDeg: 180, el: [-0.03, Math.PI / 2], sweep: 1.22, phaseGain: 0.5, texelRad: 15e-4 }
];
for (const L of LAYERS) L.period = L.periodDeg * DEG2;
var glf = (x) => {
  const v = Number(x);
  return Number.isInteger(v) ? v.toFixed(1) : String(Number(v.toFixed(7)));
};
var vec4Of = (pick) => `vec4(${LAYERS.map(pick).map(glf).join(", ")})`;
var SKY_BASE_GLSL = `
// ---- sky-base.js: ground-agnostic layered cloud sky, shadows, haze & style grade ----
precision highp float;
precision highp sampler2D;

uniform sampler2D uCloudLayer0;   // far cirrus: strand fields, not colour, see cirrusVeil
uniform sampler2D uCloudLayer1;   // hero cloud formations
uniform sampler2D uCloudLayer2;   // sky view and aerial perspective atlas
uniform sampler2D uCloudLayer3;   // unified volumetric clouds
uniform sampler2D uCloudShadowMap;
uniform sampler2D uCloudPrev0;
uniform sampler2D uCloudPrev1;
uniform sampler2D uCloudPrev3;
uniform sampler2D uCloudShadowPrev;
uniform vec4 uCloudFade;

uniform vec4 uLayerShift;         // per-layer u offset (frame-rate UV sweep)
uniform vec4 uLayerPeriod;        // per-layer azimuth span of the atlas, mirrored past its edges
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
uniform vec4 uWeatherEnv;         // x: wetness, y: snowCover, z: rainIntensity, w: lightning
uniform vec4 uAtmosphereExt;      // x: fogBoost, y: overcast, z: nightFactor, w: precipType (0 dry, 1 rain, 2 snow)
uniform vec4 uSeasonTint;         // rgb: seasonal meadow tint, w: seasonId (0 spring, 1 summer, 2 autumn, 3 winter)
uniform vec4 uCloudMacro;         // x: coverage (0..1), y: archetype deckBoost (0..1), z: seedPhaseX, w: seedPhaseZ

const vec4 CLOUD_LAYER_EL0 = ${vec4Of((L) => L.el[0])};
const vec4 CLOUD_LAYER_EL1 = ${vec4Of((L) => L.el[1])};
const vec4 CLOUD_LAYER_PHASE = ${vec4Of((L) => L.phaseGain)};
const vec3 SKY_LUMA = vec3(0.2126, 0.7152, 0.0722);

uniform vec4 uPreviousShift;
uniform vec4 uEncodedBanks; // cirrus, hero, sky view, near
uniform float uPixelAngle;        // radians one backing pixel spans, about the same for every camera
uniform vec4 uShadowRotation[4]; // cos, sin, projected offset in UV
uniform float uShadowScale;
${AIR_LOOKUP}

float skyHash(vec3 p) {
  p = fract(p*vec3(0.1031,0.11369,0.13787));
  p += dot(p,p.yzx+19.19);
  return fract((p.x+p.y)*p.z);
}
float starDust(vec3 v) {
  vec3 cell = floor(v);
  vec3 f = fract(v);
  f = f*f*(3.0-2.0*f);
  vec2 s = vec2(0.0);
  for (int i=0; i<2; ++i) {
    vec3 p = cell+vec3(0,0,i);
    s[i] = mix(mix(skyHash(p),skyHash(p+vec3(1,0,0)),f.x),
               mix(skyHash(p+vec3(0,1,0)),skyHash(p+vec3(1,1,0)),f.x),f.y);
  }
  return mix(s.x,s.y,f.z);
}

vec3 nightSky(vec3 d) {
  // Integer longitude period so the star field also closes at the rear.
  vec2 grid = vec2(atan(d.x,-d.z)*96.766205 + 304.0,asin(clamp(d.y,0.0,1.0))*97.0);
  vec2 cell = floor(grid);
  cell.x = mod(cell.x,608.0);
  float h = skyHash(vec3(cell,0));
  vec3 stars = vec3(0.0);
  if (h > 0.924) {
    vec2 jitter = vec2(skyHash(vec3(cell,1)),skyHash(vec3(cell,2)));
    vec2 q = fract(grid)-0.15-0.7*jitter;
    float r2 = dot(q,q);
    float power = pow((h-0.924)/0.076,4.0);
    stars = mix(vec3(0.69,0.84,1.0),vec3(1.0,0.85,0.68),jitter.x)
      * (0.025+power) * (exp(-460.0*r2)+0.035*exp(-62.0*r2));
  }
  float dust = 0.53*starDust(d*9.0)+0.31*starDust(d*29.0)+0.16*starDust(d*101.0);
  float b = dot(d,normalize(vec3(0.72,0.64,0.23)))+0.10*(dust-0.5);
  float band = exp(-45.0*b*b)*(0.3+dust*dust)-0.20*exp(-540.0*b*b);
  return (stars+vec3(0.012,0.015,0.026)*band)*smoothstep(0.04,0.29,d.y);
}

vec3 cloudSkyGradient(vec3 d, float mu) {
  vec3 L = skyRadiance(uCloudLayer2,d,uSunDir,uEncodedBanks.z);
  float night = smoothstep(0.08,1.0,uAtmosphereExt.z);
  float clear = (1.0-uAtmosphereExt.y)*exp(-2.4*uAtmosphereExt.x);
  float disk = 1.0-smoothstep(0.0039,0.0055,length(d-uSunDir));
  L += directLight(uCloudLayer2,0.0)*clear*(1.0-night)
     * (disk*uCloudLook.w+0.45*exp(1800.0*(mu-1.0)));
  if (uAtmosphereExt.z > 0.05 && d.y > 0.0) {
    float moonAng = length(d-uMoonDir);
    float disc = 1.0-smoothstep(0.0058,0.0074,moonAng);
    L += uMoonColor*clear*(disc*6.0+0.25*exp(-155.0*moonAng*moonAng));
    if (night > 0.05) L += nightSky(d)*night*clear;
  }
  return L;
}

vec4 decodeCloud(vec4 s, int i) {
  if (uEncodedBanks[i] > 0.5) s.rgb = 16.0*s.rgb*s.rgb;
  return s;
}
vec4 strandHash(vec2 c) {
  vec4 x = vec4(c.x,c.x+1.0,c.x,c.x+1.0), y = vec4(c.y,c.y,c.y+1.0,c.y+1.0);
  vec4 a = fract(x*0.1031), b = fract(y*0.1030), e = fract(x*0.0973);
  vec4 s = a*(b+33.33)+b*(e+33.33)+e*(a+33.33);
  return fract((a+b+2.0*s)*(e+s));
}
// Cirrus strands at display resolution. Every octave is stretched along the one baked strand
// coordinate, so they cannot cross, and each fades to its mean before a pixel can alias it.
float cirrusVeil(vec4 s) {
  float thick = 1.0-s.a;
  if (thick < 0.03) return 0.0;
  if (uEncodedBanks.x > 0.5) s.rgb = vec3(s.r*8.0-4.0,s.g-0.5,s.b*16.0);
  // Eight-bit coordinates only carry the broader strands.
  float blur = s.b*uPixelAngle+0.004*uEncodedBanks.x;
  float n = 0.0, freq = 13.0;
  for (int k=0; k<4; ++k) {
    float keep = 1.0-smoothstep(0.20,0.50,blur*freq);
    if (keep <= 0.0) break;
    vec2 p = vec2(s.r*freq*0.075+0.31*s.g*freq+17.0*float(k),s.g*freq);
    vec2 c = floor(p), f = p-c;
    f = f*f*(3.0-2.0*f);
    vec4 h = strandHash(c);
    n += keep*(mix(mix(h.x,h.y,f.x),mix(h.z,h.w,f.x),f.y)-0.5);
    freq *= 2.6;
  }
  // Thinning ice loses its weaker strands first, which draws every end out into fine tips.
  float floorN = 0.24+0.36*(1.0-thick);
  return thick*smoothstep(floorN,floorN+0.36,0.5+0.25*n);
}
vec4 cirrusLayer(vec2 uv) {
  float f = uCloudFade.x;
  float a = cirrusVeil(textureLod(uCloudLayer0,uv+vec2(uLayerShift.x,0.0),0.0));
  if (f < 1.0) a = mix(cirrusVeil(textureLod(uCloudPrev0,uv+vec2(uPreviousShift.x,0.0),0.0)),a,f);
  if (a <= 0.0) return vec4(0,0,0,1);
  float az = (uv.x-0.5)*uLayerPeriod.x, el = uv.y/(2.0-uv.y)*CLOUD_LAYER_EL1.x;
  float mu = max(0.0,dot(vec3(sin(az)*cos(el),sin(el),-cos(az)*cos(el)),uSunDir));
  // Thin ice adds light to the sky behind it and hides little of it, so it never turns muddy.
  vec3 sun = directLight(uCloudLayer2,10.0);
  sun = mix(sun,vec3(dot(sun,vec3(0.30,0.55,0.15))),0.12);
  return vec4(sun*(a*(0.62+0.55*mu*mu*mu*mu)),1.0-0.30*a);
}
// Both UVs are measured relative to the same canonical ray. Decode
// before mixing so even the byte fallback crossfades in linear light.
vec4 cloudLayerFetch(int i, vec2 uv) {
  if (i == 2) return vec4(0,0,0,1);
  if (i == 0) return cirrusLayer(uv);
  float f = i == 1 ? uCloudFade.y : uCloudFade.z;
  vec2 b = uv + vec2(uLayerShift[i],0.0);
  vec4 current = i == 1 ? textureLod(uCloudLayer1,b,0.0) : textureLod(uCloudLayer3,b,0.0);
  current = decodeCloud(current,i);
  if (f >= 1.0) return current;
  vec2 a = uv + vec2(uPreviousShift[i],0.0);
  vec4 previous = i == 1 ? textureLod(uCloudPrev1,a,0.0) : textureLod(uCloudPrev3,a,0.0);
  previous = decodeCloud(previous,i);
  return mix(previous, current, f);
}
vec4 cloudLayerSample(int i, float az, float el) {
  float v = (el-CLOUD_LAYER_EL0[i])/(CLOUD_LAYER_EL1[i]-CLOUD_LAYER_EL0[i]);
  if (v <= 0.0 || v > 1.0) return vec4(0,0,0,1);
  // Inverse of the bake's row warp: twice the rows at the horizon, half at the top.
  return cloudLayerFetch(i,vec2(az/uLayerPeriod[i]+0.5,2.0*v/(1.0+v)));
}

// The public sample returns opacity. Internally A is transmittance.
vec4 sampleBakedSkyRGBA(vec3 dir) {
  vec3 d = dir*inversesqrt(max(dot(dir,dir),1e-12));
  bool clouds = uCloudsEnabled > 0.5 && d.y > 0.0;
  float el = 0.0, az = 0.0, T = 1.0;
  vec3 col = vec3(0.0);
  if (clouds) {
    el = asin(min(1.0,d.y));
    az = dot(d.xz,d.xz) < 1e-10 ? 0.0 : atan(d.x,-d.z);
    if (uCloudDeckEnabled > 0.5) {
      vec4 low = cloudLayerSample(3,az,el), hero = cloudLayerSample(1,az,el);
      col = low.rgb + low.a*hero.rgb;
      T = low.a*hero.a;
    }
  }
  // Nearest clouds first: behind a solid one neither the sky nor its cirrus is worth drawing.
  if (T > 0.0005) {
    vec3 far = cloudSkyGradient(d,clamp(dot(d,uSunDir),-1.0,1.0));
    float open = T;
    if (clouds) {
      vec4 ice = cloudLayerSample(0,az,el);
      far = ice.rgb + ice.a*far;
      T *= ice.a;
    }
    col += open*far;
  }
  col += vec3(0.49,0.63,0.96)*uWeatherEnv.w;
  float fog = uAtmosphereExt.x;
  col = mix(col,uGroundFog.rgb,clamp(fog*exp(-max(d.y,0.0)*(4.0-3.0*fog)),0.0,1.0));
  return vec4(col,1.0-T);
}

vec3 sampleBakedSky(vec3 dir) { return sampleBakedSkyRGBA(dir).rgb; }

vec2 shadowCoord(vec2 p, vec4 r) {
  return mat2(r.x,r.y,-r.y,r.x)*p + r.zw + 0.5;
}
float shadowBank(sampler2D tex, vec2 p, int i) {
  vec2 a = shadowCoord(p,uShadowRotation[i]);
  vec2 b = shadowCoord(p,uShadowRotation[i+1]);
  vec2 edge = max(abs(a-0.5),abs(b-0.5));
  float tr = textureLod(tex,a,0.0).r * textureLod(tex,b,0.0).g;
  return mix(tr,1.0,smoothstep(0.39,0.50,max(edge.x,edge.y)));
}
float sampleCloudShadow(vec2 worldXZ) {
  if (uCloudsEnabled < 0.5) return 1.0;
  vec2 p = worldXZ*uShadowScale;
  float tr = shadowBank(uCloudShadowMap,p,0);
  float f = uCloudFade.w;
  if (f < 1.0) tr = mix(shadowBank(uCloudShadowPrev,p,2),tr,f);
  // Dramatic mode deepens sweeping ground cloud shadows; overcast softens shadow contrast naturally.
  float floorVal = 0.58 * uStyleWeights.x + 0.38 * uStyleWeights.y + 0.61 * uStyleWeights.z;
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
  "uLayerPeriod",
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
  "uShadowRotation",
  "uShadowScale",
  "uPreviousShift",
  "uEncodedBanks",
  "uPixelAngle",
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
    float a = 1.0 - clamp(s.a, 0.0, 1.0);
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
  float cells = 1.0 - worley(p,4.0,1u);
  float fine = 1.0 - worley(p,8.0,2u);
  float gradient = gnoise(p,2.0,5u) + 0.45*gnoise(p,4.0,6u);
  // Horizontal curl of a periodic scalar potential, cached in BA.
  vec3 e = vec3(1.0/uSize,0,0);
  vec2 curl = vec2(gnoise(p+e.yyx,4.0,7u)-gnoise(p-e.yyx,4.0,7u),
                   gnoise(p-e,4.0,7u)-gnoise(p+e,4.0,7u)) * uSize/12.0;
  outColor = clamp(vec4(0.29 + 0.67*gradient + 0.45*cells,
                        0.62*cells + 0.38*fine, 0.5+curl),0.0,1.0);
}`;
var field = `#version 300 es
precision highp float;
precision highp int;
precision highp sampler3D;
precision highp sampler2D;
uniform sampler3D uNoise;
uniform vec2 uRes;
uniform vec3 uLight;
uniform float uBase;
uniform float uScroll;
uniform vec3 uSeedOffset;
uniform vec4 uMacroParams; // coverage, deck, coalescence, cirrus
uniform ivec3 uQuality;
uniform float uSculpt;
out vec4 outColor;

vec2 rotateXZ(vec2 v, float a) {
  float c = cos(a), s = sin(a);
  return mat2(c,s,-s,c)*v;
}

// All passes (including sun rays and ground shadows) use these same
// density functions. Only the sub-voxel erosion octaves drop out at distance.
vec4 weatherNoise(vec3 p, float scale, float lod) {
  return textureLod(uNoise, p*scale + uSeedOffset, lod);
}
float erosion(vec3 p, float lod) {
  p.y -= uScroll;
  vec4 warp = weatherNoise(p,1.0/4000.0,lod);
  p.xz += (warp.ba-0.5)*295.0;
  vec4 n = weatherNoise(p,1.0/2000.0,lod);
  float billow = 0.42*warp.g + 0.35*n.g + 0.23*n.r;
  if (uQuality.z > 0 && lod < 1.5) {
    vec4 f = weatherNoise(p,1.0/500.0,lod+0.25);
    billow += (0.16*f.g+0.08*f.r-0.115) * (1.0-smoothstep(0.5,1.5,lod));
  }
  return billow;
}
float mergeD(float a, float b, float radius) {
  float h = max(0.0, radius-abs(a-b));
  return min(a,b)-h*h*(0.25/radius);
}
`;
var towers = `
uniform int uHeroCount;
uniform vec4 uHeroA[${MAX_HEROES}]; // world xz, ceiling, bounding radius
uniform vec4 uHeroB[${MAX_HEROES}]; // first lobe, count, turbulence, flat base altitude
uniform vec4 uHeroC[${MAX_HEROES}]; // sheet altitude, radius, half-thickness, enabled
uniform vec4 uLobes[${MAX_LOBES}];

float towerDensity(vec3 p, float lod) {
  if (p.y < uBase-190.0) return 0.0;
  float best = -1.0;
  for (int j=0; j<uHeroCount; ++j) {
    vec4 bounds = uHeroA[j];
    vec3 q = p - vec3(bounds.x,0.0,bounds.y);
    if (p.y > bounds.z || dot(q.xz,q.xz) > bounds.w*bounds.w) continue;
    // Each cloud condenses at its own altitude: flat below, open sky beneath.
    vec4 shape = uHeroB[j];
    float bottom = p.y-shape.w;
    if (bottom < -190.0) continue;
    float d = 1e6;
    for (int k=int(shape.x); k<int(shape.x+shape.y); ++k) {
      vec4 l = uLobes[k];
      d = mergeD(d,length(q-l.xyz)-l.w,340.0);
    }
    vec4 cap = uHeroC[j];
    if (cap.w > 0.5) {
      vec2 e = vec2(length(q.xz)/cap.y,(p.y-cap.x)/cap.z);
      d = mergeD(d,(length(e)-1.0)*cap.z,440.0);
    }
    float amp = shape.z;
    if (d > amp*0.45+150.0) continue;
    float noise = erosion(p,lod);
    float edge = max(d + amp*(0.56-noise)*1.54, -bottom + (0.50-noise)*380.0);
    best = max(best,smoothstep(-40.0,90.0,-edge)*(0.44+noise));
  }
  return max(best,0.0)*smoothstep(0.14,0.34,uMacroParams.x);
}
`;
var LOW_DEPTH = "1400.0";
var billows = `
float lowDensity(vec3 p, float lod) {
  float h = (p.y-uBase)/${LOW_DEPTH};
  if (h < -0.1 || h > 1.0) return 0.0;
  vec4 cell = weatherNoise(vec3(p.x,0.0,p.z),1.0/16000.0,0.0);
  vec3 q = p;
  q.xz += 630.0*(cell.ba-0.5);
  vec4 cluster = weatherNoise(q,1.0/8000.0,lod);
  float cover = uMacroParams.x + 0.17*uMacroParams.y;
  float shape = 0.48*cell.r + 0.28*cluster.r + 0.24*cluster.g
              + 0.48*(cover-0.5) - 0.035*uSculpt;
  float floorH = -0.05 + (cluster.r-0.5)*0.18;
  float top = 0.18 + 0.74*cell.r + 0.15*uMacroParams.z;
  float profile = smoothstep(floorH,floorH+0.14,h)*(1.0-smoothstep(top*0.35,top,h));
  float core = shape - 0.615 - 0.34*(1.0-profile);
  if (core < -0.22 || profile <= 0.0) return 0.0;
  float relief = erosion(q,lod);
  float edge = core + 0.58*(relief-0.47);
  // Scalloped underside: a layered deck rolls instead of ending in a flat ceiling.
  profile *= smoothstep(floorH,floorH+0.20,h-0.62*(0.60-relief));
  float deck = smoothstep(0.72,1.0,cover)*smoothstep(-0.10,0.43,h)*profile;
  return max(0.12*deck,smoothstep(0.0,0.10,edge)*profile);
}
`;
var projection = `
uniform float uPeriod;
uniform float uBakedPhase;
uniform vec2 uElRange;
uniform float uRefAltitude;
uniform float uTexelRad;
uniform sampler2D uSkyView;
uniform vec3 uSunW;
uniform vec3 uAir;
uniform float uEncoded;
uniform float uAirEncoded;
${AIR_LOOKUP}
vec3 direction(out vec2 pixel) {
  pixel = gl_FragCoord.xy;
  pixel.x = mod(pixel.x + uBakedPhase*uRes.x,uRes.x);
  // Unwrapped: a forward window keeps following the drift past its own span.
  float az = (gl_FragCoord.x/uRes.x-0.5+uBakedPhase)*uPeriod;
  float row = pixel.y/uRes.y;
  float el = mix(uElRange.x,uElRange.y,row/(2.0-row));
  return vec3(sin(az)*cos(el),sin(el),-cos(az)*cos(el));
}
vec3 localLight(vec3 v) {
  vec2 xz = rotateXZ(v.xz,uBakedPhase*uPeriod);
  return vec3(xz.x,v.y,xz.y);
}
float grain(vec2 p) { return fract(52.982*fract(dot(p,vec2(0.06711,0.00584)))); }
vec4 storeCloud(vec3 L, float T, vec2 pixel) {
  if (uEncoded > 0.5) {
    float dither = (grain(pixel)-0.5)/255.0;
    return vec4(sqrt(max(L,vec3(0.0))/16.0)+dither,T+dither);
  }
  return vec4(L,T);
}
float hgLobe(float mu, float g) {
  return (1.0-g*g)*pow(max(0.001,1.0+g*g-2.0*g*mu),-1.5);
}
`;
function volume(hero) {
  return field + (hero ? towers : billows) + projection + `
#define density ${hero ? "towerDensity" : "lowDensity"}
const bool tower = ${hero};
float opticalDepth(vec3 p, vec3 light) {
  float tau = 0.0;
  float width = tower ? 85.0 : 52.0;
  float t = 0.0;
  for (int j=0; j<uQuality.y; ++j) {
    tau += width*density(p+(t+0.5*width)*light,0.45+float(j)*0.6);
    t += width;
    width *= 1.58;
    if (tau > 2850.0) break;
  }
  return min(tau,2850.0) * (tower ? 0.0038 : 0.0052);
}
void main() {
  vec2 pixel;
  vec3 dir = direction(pixel);
  float y = max(0.001,dir.y);
  float start = max(0.0,(uBase-210.0-uRefAltitude)/y);
  float end = min(tower ? 39000.0 : 27000.0,(uBase+(tower ? 12500.0 : ${LOW_DEPTH})-uRefAltitude)/y);
  ${hero ? `{
    // Restrict to the union of the projected bounds. The fixed number of
    // strata always covers the entire interval, even at grazing angles.
    float first = end, last = start;
    float a = max(dot(dir.xz,dir.xz),1e-6);
    for (int j=0;j<uHeroCount;++j) {
      vec4 b = uHeroA[j];
      float mid = dot(dir.xz,b.xy)/a;
      float delta = mid*mid+(b.w*b.w-dot(b.xy,b.xy))/a;
      if (delta < 0.0) continue;
      float halfSpan = sqrt(delta);
      float near = max(mid-halfSpan,(uHeroB[j].w-190.0-uRefAltitude)/y);
      float far = min(mid+halfSpan,(b.z-uRefAltitude)/y);
      if (near >= far) continue;
      first = min(first,near);
      last = max(last,far);
    }
    start = max(start,first);
    end = min(end,last);
  }` : ""}
  float visible = smoothstep(0.025,0.105,dir.y);
  if (tower) visible *= 1.0-smoothstep(uElRange.y-0.12,uElRange.y,asin(clamp(dir.y,0.0,1.0)));
  // A broken low field ends below the upper sky, where it is seen from underneath and smears
  // into upright streaks; formations and cirrus own that part. Closed decks stay whole.
  else visible *= 1.0-(1.0-smoothstep(0.50,0.74,uMacroParams.x+0.17*uMacroParams.y))*smoothstep(0.34,0.47,dir.y);
  if (start >= end || visible <= 0.0) { outColor = vec4(0,0,0,1); return; }
  vec3 light = localLight(uLight);
  float mu = clamp(dot(dir,light),-1.0,1.0);
  float phase = 0.77*hgLobe(mu,0.72)+0.23*hgLobe(mu,-0.29);
  float rim = hgLobe(mu,0.87);
  float night = smoothstep(0.08,1.0,uAir.z);
  vec3 air = skyRadiance(uSkyView,dir,localLight(uSunW),uAirEncoded);
  vec3 zenith = skyRadiance(uSkyView,vec3(0,1,0),uSunW,uAirEncoded);
  vec3 direct = directLight(uSkyView,uBase*0.001+1.2);
  vec3 bounce = direct*vec3(0.13,0.092,0.056);
  vec3 diffuse = (zenith*0.51 + vec3(0.12,0.17,0.24)*(1.0-0.93*night));
  // Texel jitter is baked in and magnified on a large display, so only the coarse preview uses it.
  int taps = uQuality.z > 0 ? (tower ? 2 : 4) : 1;
  float jitter = taps > 1 ? 0.0 : (grain(pixel)-0.5)*0.29;
  vec3 L = vec3(0.0), scatter = vec3(0.0);
  float T = 1.0, unlit = 1.0;
  float count = float(uQuality.x);
  for (int i=0; i<uQuality.x; ++i) {
    float f = float(i)/count;
    float s = tower ? f : f*(0.42+0.58*f);
    float ds = (end-start)/count * (tower ? 1.0 : 0.42+1.16*f+0.58/count);
    float t = mix(start,end,s), fine = ds/float(taps);
    // Average the stride and light it at its centre of mass. A single sample skips whole
    // billows on long rays and combs the thin edges into horizontal strata.
    float lod = max(0.0,log2(max(t*uTexelRad*0.032,fine*0.012)));
    float rho = 0.0, mass = 0.0;
    for (int k=0; k<taps; ++k) {
      float at = t + (float(k)+0.5+jitter)*fine;
      float r = density(dir*at + vec3(0,uRefAltitude,0),lod);
      rho += r;
      mass += r*at;
    }
    if (rho <= 0.0001) continue;
    t = mass/rho;
    rho /= float(taps);
    vec3 p = dir*t + vec3(0,uRefAltitude,0);
    float a = 1.0-exp(-rho*(tower ? 0.0054 : 0.0075)*ds);
    // Relight once enough new opacity has gathered to show. Thin strides share the last light.
    unlit += T*a;
    if (unlit > (tower ? 0.10 : 0.05)) {
      unlit = 0.0;
      float height = clamp((p.y-uBase)/(tower ? 5200.0 : 1000.0),0.0,1.0);
      float tau = opticalDepth(p,light);
      float beer = exp(-tau);
      float powder = 1.0-exp(-rho*3.2);
      float sun = beer*(0.74+0.41*phase+0.038*rim)*(1.0+0.55*powder)
                + 0.58*exp(-0.28*tau)*(1.0+0.15*phase) + 0.22*exp(-0.08*tau);
      vec3 ambient = diffuse*(0.68+0.98*height)*(0.74+0.26*beer) + bounce*(1.0-height);
      // Thickness-dependent skylight keeps a storm ceiling sculpted even
      // when the directional source is almost fully obscured.
      float shelter = density(p + vec3(0,340,0),max(1.5,lod));
      float ambientOcclusion = (0.75+0.58*exp(-2.4*shelter))
        * mix(1.0,0.62+0.72*exp(-0.14*tau),uAir.y);
      scatter = ambient*ambientOcclusion + direct*sun*(1.0-0.78*uAir.y);
      scatter = mix(scatter,dot(scatter,vec3(0.21,0.72,0.07))*vec3(0.84,0.93,1.06),uAir.y*0.52);
    }
    vec2 coord = vec2(0.5+191.0*min(t/48000.0,1.0),96.5+30.0*sqrt(y));
    vec3 tr = textureLod(uSkyView,coord/vec2(192,128),0.0).rgb;
    L += T*a*mix(air,scatter,tr);
    T *= 1.0-a;
    // The last percent is spread over what is already there, not left as a window to the sun.
    if (T < 0.01) { L /= 1.0-T; T = 0.0; break; }
  }
  outColor = storeCloud(L*visible,mix(1.0,T,visible),pixel);
}`;
}
var HERO_FRAGMENT = volume(true);
var PUFF_FRAGMENT = volume(false);
var CIRRUS_FRAGMENT = field + projection + `
uniform float uCirrus;
// Grid laid along the wind. At most one cell in five holds a sweep, and never two that touch,
// because strands of different sweeps would cross.
const vec2 CELL = vec2(0.95,0.37);
vec4 roll(vec2 c) {
  vec4 h = fract((c.xyxy+floor(uSeedOffset.xzxz*89.0)+61.0)*vec4(0.1031,0.1030,0.0973,0.1099));
  h += dot(h,h.wzxy+33.33);
  return fract((h.xxyz+h.yzzw)*h.zywx);
}
// Ice falling from a hooked head: strands fan out behind it, run downwind and draw together again.
// The sweep bends the strand coordinate itself, so detail always follows the local shear, and
// counts it from its own axis: near zero a half float still resolves the finest strands.
void sweep(vec2 p, vec4 h, inout float along, inout float strand, inout float thick) {
  float x = p.x/mix(1.15,1.85,h.x)+0.5, up = clamp(1.0-x,0.0,1.35);
  float girth = mix(0.15,0.30,h.y);
  float v = (p.y-(h.z < 0.5 ? -0.28 : 0.28)*up*up)
    /(girth*(0.30+0.70*smoothstep(0.0,0.42,x)-0.35*smoothstep(0.42,1.1,x)));
  float hold = (1.0-smoothstep(0.5,0.7,abs(x-0.5)))*(1.0-smoothstep(1.0,1.8,abs(v)));
  strand = mix(strand,v*girth,hold);
  along += hold*(2.0*h.w-1.0);
  if (x <= 0.0 || x >= 1.0 || abs(v) >= 1.0) return;
  vec4 ragged = weatherNoise(vec3(0.6*v,0.4*x,h.w+uScroll*0.000125),1.0,1.0);
  float body = (1.0-v*v)*(1.0-v*v)*smoothstep(0.0,0.28,x-0.22*ragged.g)
    *(1.0-smoothstep(0.30,1.0,x+0.45*(0.7-ragged.r)));
  thick = 1.0-(1.0-thick)*(1.0-min(0.96,1.35*body)*(0.6+0.4*smoothstep(0.35,0.7,ragged.r)));
}
void main() {
  vec2 pixel;
  vec3 d = direction(pixel);
  // A domed sheet. The flat one runs off as 1/y and stacks its streaks into scanlines.
  // The wind crosses the view: seen end on, a sweep would hang like a curtain.
  vec2 q = rotateXZ(d.xz/(d.y+0.32),0.42);
  q.y += 0.09*sin(1.9*q.x+6.2832*uSeedOffset.x);
  float along = q.x, strand = q.y, thick = 0.0;
  vec2 home = floor(q/CELL);
  for (int j=-1; j<=1; ++j)
  for (int i=-1; i<=1; ++i) {
    vec2 cell = home+vec2(i,j);
    if (mod(cell.x+2.0*cell.y+floor(5.0*uSeedOffset.y),5.0) > 0.5) continue;
    vec4 h = roll(cell);
    if (fract(7.0*h.w+h.y) > 0.95*uMacroParams.w) continue;
    sweep(q-(cell+0.5+0.3*(h.wx-0.5))*CELL,h,along,strand,thick);
  }
  thick *= min(1.0,1.5*uCirrus)*smoothstep(0.04,0.20,d.y)*(1.0-uAir.y)*(1.0-0.6*uAir.z)
    *smoothstep(0.05,0.30,uMacroParams.x);
  // Radians per texel, with the row warp of direction().
  float open = 2.0-gl_FragCoord.y/uRes.y;
  vec2 step = vec2(uPeriod*sqrt(max(1e-4,1.0-d.y*d.y))/uRes.x,
    2.0*(uElRange.y-uElRange.x)/(open*open*uRes.y));
  float slope = length(vec2(dFdx(strand),dFdy(strand))/step);
  vec4 fields = vec4(along,strand,slope,1.0-thick);
  outColor = uEncoded > 0.5 ? vec4(along/8.0+0.5,strand+0.5,slope/16.0,fields.w) : fields;
}`;
var SHADOW_FRAGMENT = field + towers + billows + `
uniform float uShadowExtentM;
uniform vec2 uShadowPhase;
void main() {
  vec2 uv = gl_FragCoord.xy/uRes - 0.5;
  vec2 origin = uv * uShadowExtentM;
  float y = max(uLight.y,0.035);
  vec2 tau = vec2(0.0);
  int count = uQuality.x;
  for (int i=0; i<count; ++i) {
    float f = (float(i)+0.5)/float(count);
    float high = uBase-200.0+11500.0*f;
    float low = uBase-210.0+(${LOW_DEPTH}+210.0)*f;
    vec2 h = rotateXZ(origin+uLight.xz*(high/y),6.2831853*uShadowPhase.x);
    vec2 l = rotateXZ(origin+uLight.xz*(low/y),6.2831853*uShadowPhase.y);
    tau.x += towerDensity(vec3(h.x,high,h.y),1.1)*11500.0*0.0054;
    tau.y += lowDensity(vec3(l.x,low,l.y),1.1)*(${LOW_DEPTH}+210.0)*0.0075;
  }
  outColor = vec4(exp(-tau/(float(count)*y)),1.0,1.0);
}`;

// src/scenery/sky-presets.ts
var SKY_STYLES = Object.freeze({
  realistic: { id: "realistic", label: "\uC2E4\uC0AC", weights: [1, 0, 0] },
  dramatic: { id: "dramatic", label: "\uB4DC\uB77C\uB9C8\uD2F1", weights: [0, 1, 0] },
  painterly: { id: "painterly", label: "\uD68C\uD654\uD48D", weights: [0, 0, 1] }
});
var SKY_ARCHETYPES = Object.freeze({
  auto: { id: "auto", label: "\uC790\uB3D9(\uC2DC\uB4DC)" },
  close_overhang: { id: "close_overhang", label: "\uBA38\uB9AC \uC704 \uAD6C\uB984\uC5B8\uB355" },
  mid_sky_towers: { id: "mid_sky_towers", label: "\uC911\uC0C1\uCE35 \uBB49\uAC8C\uC6B4" },
  mega_anvil: { id: "mega_anvil", label: "\uACB9\uACB9 \uAD6C\uB984\uCE35" },
  cumulus_street: { id: "cumulus_street", label: "\uC911\uC559 \uAD6C\uB984\uAE38" },
  billowing_wall: { id: "billowing_wall", label: "\uAD11\uD3ED \uBB49\uAC8C\uBCBD" },
  sky_sea_deck: { id: "sky_sea_deck", label: "\uAD6C\uB984 \uBC14\uB2E4" },
  flanking_drama: { id: "flanking_drama", label: "\uBE44\uB300\uCE6D \uAD6C\uB984\uB454\uB355" },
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
var QUALITY = { lite: [23, 5, 1], balanced: [29, 6, 1], high: [37, 7, 1] };
var PREVIEW_QUALITY = [28, 3, 0];
var MORPH_MODES = ["slow", "normal", "off"];
var TILE_W = 64;
var TILE_H = 64;
var SHADOW_UNIT = 4;
var BURST_ORDER = [3, 1, 2, 0, SHADOW_UNIT];
var ROUND_ROBIN = [1, SHADOW_UNIT, 2, 0, 3];
var MORPH_FADE = { slow: 3, normal: 2.4, off: 2.4 };
var BURST_FADE = 0.3;
var TRANSITION_FADE = 3;
var SWEEP_REF_M = 1e3;
var RISE_SPEED = 0.85;
var SUN_REBAKE_RAD = 4 * DEG;
var isForwardWindow = (layer) => layer.period < 3.14;
var WINDOW_LEAD_SEC = 9;
var WINDOW_DRIFT_RAD = 0.5;
var STATS_WINDOW = 180;
var LAYER_TINTS = [[0.35, 1, 0.95], [0.55, 0.8, 1], [0.85, 0.65, 1], [1, 0.62, 0.78]];
function computeMoonLighting(sunDir, sunColor, nightFactor, overcast, fogBoost) {
  const x = 0.1 - sunDir[0] * 0.12, y = 0.36 + sunDir[1] * 0.06, z = -0.82;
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
  const palette4 = blendPalettes(pa, pb, t);
  return {
    palette: palette4,
    sunElevationDeg: lerp(a.sunElevationDeg, b.sunElevationDeg, t),
    sunAzimuthDeg: a.sunAzimuthDeg + (((b.sunAzimuthDeg - a.sunAzimuthDeg) % 360 + 540) % 360 - 180) * t,
    nightFactor: lerp(a.nightFactor, b.nightFactor, t),
    exposure: palette4.exposure,
    fogDensity: palette4.fogDensity,
    starAmt: lerp(a.nightFactor, b.nightFactor, t),
    bloom: lerp(pa.sunDisk, pb.sunDisk, t),
    sunIntensity: lerp(lumaRGB(pa.sunColor), lumaRGB(pb.sunColor), t)
  };
}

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

// src/lib/activity-lease.ts
function activityLeaseFor(win) {
  let raw;
  try {
    raw = win?.wsActivityLease;
  } catch {
    return null;
  }
  if (!raw || typeof raw.register !== "function" || typeof raw.snapshot !== "function") return null;
  const g = raw;
  return {
    version: g.version,
    register: (spec) => g.register(spec),
    releaseOwner: (owner, reason) => g.releaseOwner(owner, reason),
    setDocumentActive: (active, reason) => g.setDocumentActive(active, reason),
    isDocumentActive: () => g.isDocumentActive(),
    syncVisibility: (reason) => g.syncVisibility(reason),
    resetSession: (reason) => g.resetSession(reason),
    snapshot: () => g.snapshot(),
    diagnostics: () => g.diagnostics()
  };
}

// src/lib/layout-scheduler.ts
function layoutSchedulerFor(win) {
  let raw;
  try {
    raw = win?.wsLayoutScheduler;
  } catch {
    return null;
  }
  if (!raw || typeof raw.readPhase !== "function" || typeof raw.writePhase !== "function") return null;
  const g = raw;
  return {
    readPhase: (fn, job) => g.readPhase(fn, job),
    writePhase: (fn, job) => g.writePhase(fn, job),
    cancelOwner: (owner) => g.cancelOwner(owner),
    phase: () => g.phase()
  };
}

// src/scenery/sky-gl.ts
var makeProgram = compileProgram;
function makeTarget(gl, w, h, wrapS, wrapT, halfFloat = false) {
  const tex = gl.createTexture();
  if (!tex) throw new Error("sky-base: target texture allocation failed");
  let fbo = null;
  try {
    gl.bindTexture(gl.TEXTURE_2D, tex);
    if (halfFloat) gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA16F, w, h, 0, gl.RGBA, gl.HALF_FLOAT, null);
    else gl.texStorage2D(gl.TEXTURE_2D, 1, gl.RGBA8, w, h);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, wrapS);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, wrapT);
    gl.bindTexture(gl.TEXTURE_2D, null);
    fbo = gl.createFramebuffer();
    if (!fbo) throw new Error("sky-base: framebuffer allocation failed");
    gl.bindFramebuffer(gl.FRAMEBUFFER, fbo);
    gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, tex, 0);
    if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE) {
      throw new Error("sky-base: render target incomplete");
    }
    return { tex, fbo, w, h, halfFloat };
  } catch (error) {
    if (!gl.isContextLost()) {
      if (fbo) gl.deleteFramebuffer(fbo);
      gl.deleteTexture(tex);
    }
    throw error;
  }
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
function withInitTexture(gl, staged, target, upload) {
  if (!staged) return upload();
  const texture = gl.getParameter(target === gl.TEXTURE_3D ? gl.TEXTURE_BINDING_3D : gl.TEXTURE_BINDING_2D);
  try {
    return upload();
  } finally {
    if (!gl.isContextLost()) gl.bindTexture(target, texture);
  }
}
function withInitTargets(gl, staged, allocate) {
  if (!staged) return allocate();
  const draw = gl.getParameter(gl.DRAW_FRAMEBUFFER_BINDING);
  const read = gl.getParameter(gl.READ_FRAMEBUFFER_BINDING);
  try {
    return withInitTexture(gl, staged, gl.TEXTURE_2D, allocate);
  } finally {
    if (!gl.isContextLost()) {
      gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, draw);
      gl.bindFramebuffer(gl.READ_FRAMEBUFFER, read);
    }
  }
}
function* buildNoiseSteps(gl, vao, parallel, noiseSize = NOISE_SIZE, staged = false) {
  const gen = yield* compileProgramSteps(gl, FULLSCREEN_VERTEX, NOISE_FRAGMENT, "sky noise", parallel);
  const tex = gl.createTexture();
  const fbo = gl.createFramebuffer();
  let complete = false;
  try {
    withInitTexture(gl, staged, gl.TEXTURE_3D, () => {
      const levels = Math.floor(Math.log2(noiseSize)) + 1;
      gl.bindTexture(gl.TEXTURE_3D, tex);
      gl.texStorage3D(gl.TEXTURE_3D, levels, gl.RGBA8, noiseSize, noiseSize, noiseSize);
      gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_MIN_FILTER, gl.LINEAR_MIPMAP_LINEAR);
      gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
      for (const axis of [gl.TEXTURE_WRAP_S, gl.TEXTURE_WRAP_T, gl.TEXTURE_WRAP_R]) {
        gl.texParameteri(gl.TEXTURE_3D, axis, gl.REPEAT);
      }
      gl.bindTexture(gl.TEXTURE_3D, null);
    });
    yield "sky noise storage";
    for (let first = 0; first < noiseSize; first += 8) {
      const target = staged ? gl.DRAW_FRAMEBUFFER : gl.FRAMEBUFFER;
      const saved = staged ? {
        draw: gl.getParameter(gl.DRAW_FRAMEBUFFER_BINDING),
        program: gl.getParameter(gl.CURRENT_PROGRAM),
        vao: gl.getParameter(gl.VERTEX_ARRAY_BINDING),
        viewport: gl.getParameter(gl.VIEWPORT)
      } : null;
      try {
        gl.bindFramebuffer(target, fbo);
        gl.useProgram(gen.program);
        gl.bindVertexArray(vao);
        gl.viewport(0, 0, noiseSize, noiseSize);
        gl.uniform1f(gen.u.uSize, noiseSize);
        for (let z = first; z < Math.min(first + 8, noiseSize); z++) {
          gl.framebufferTextureLayer(target, gl.COLOR_ATTACHMENT0, tex, 0, z);
          if (z === 0 && gl.checkFramebufferStatus(target) !== gl.FRAMEBUFFER_COMPLETE && !gl.isContextLost()) {
            throw new Error("sky-base: 3D noise layer not renderable");
          }
          gl.uniform1f(gen.u.uSlice, (z + 0.5) / noiseSize);
          gl.drawArrays(gl.TRIANGLES, 0, 3);
        }
      } finally {
        if (!gl.isContextLost()) {
          gl.bindFramebuffer(target, saved ? saved.draw : null);
          gl.bindVertexArray(saved ? saved.vao : null);
          if (saved) {
            gl.useProgram(saved.program);
            const v = saved.viewport;
            gl.viewport(v[0], v[1], v[2], v[3]);
          }
        }
      }
      yield "sky noise slices";
    }
    withInitTexture(gl, staged, gl.TEXTURE_3D, () => {
      gl.bindTexture(gl.TEXTURE_3D, tex);
      gl.generateMipmap(gl.TEXTURE_3D);
      gl.bindTexture(gl.TEXTURE_3D, null);
    });
    yield "sky noise mipmap";
    complete = true;
    return tex;
  } finally {
    if (!gl.isContextLost()) {
      if (!complete) gl.deleteTexture(tex);
      if (!staged) gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      gl.deleteFramebuffer(fbo);
      gl.deleteProgram(gen.program);
    }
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
var FULL_TEXTURE_BINDINGS = [
  { unit: 0, kind: "2d" },
  { unit: 0, kind: "3d" },
  { unit: 1, kind: "2d" },
  { unit: 1, kind: "3d" }
];
var DRAW_TEXTURE_BINDINGS = [
  { unit: 0, kind: "2d" },
  { unit: 0, kind: "3d" },
  { unit: 1, kind: "2d" }
];
function snapshotGL(gl, includeReadFb, bindings) {
  const s = {
    drawFb: gl.getParameter(gl.DRAW_FRAMEBUFFER_BINDING),
    viewport: gl.getParameter(gl.VIEWPORT),
    scissor: gl.getParameter(gl.SCISSOR_BOX),
    program: gl.getParameter(gl.CURRENT_PROGRAM),
    vao: gl.getParameter(gl.VERTEX_ARRAY_BINDING),
    active: gl.getParameter(gl.ACTIVE_TEXTURE),
    colorMask: gl.getParameter(gl.COLOR_WRITEMASK),
    caps: SAVE_CAPS.map((c) => gl.isEnabled(gl[c])),
    tex: []
  };
  if (includeReadFb) s.readFb = gl.getParameter(gl.READ_FRAMEBUFFER_BINDING);
  let activeUnit = -1;
  for (const binding of bindings) {
    if (binding.unit !== activeUnit) {
      gl.activeTexture(gl.TEXTURE0 + binding.unit);
      activeUnit = binding.unit;
    }
    const query = binding.kind === "3d" ? gl.TEXTURE_BINDING_3D : gl.TEXTURE_BINDING_2D;
    s.tex.push({ unit: binding.unit, kind: binding.kind, texture: gl.getParameter(query) });
  }
  gl.activeTexture(s.active);
  return s;
}
function saveGL(gl) {
  return snapshotGL(gl, true, FULL_TEXTURE_BINDINGS);
}
function saveDrawGL(gl) {
  return snapshotGL(gl, false, DRAW_TEXTURE_BINDINGS);
}
function restoreGL(gl, s) {
  if (!s || gl.isContextLost()) return;
  let activeUnit = -1;
  for (const entry of s.tex) {
    if (entry.unit !== activeUnit) {
      gl.activeTexture(gl.TEXTURE0 + entry.unit);
      activeUnit = entry.unit;
    }
    gl.bindTexture(entry.kind === "3d" ? gl.TEXTURE_3D : gl.TEXTURE_2D, entry.texture);
  }
  gl.activeTexture(s.active);
  gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, s.drawFb);
  if (s.readFb !== void 0) gl.bindFramebuffer(gl.READ_FRAMEBUFFER, s.readFb);
  if (s.viewport) gl.viewport(s.viewport[0], s.viewport[1], s.viewport[2], s.viewport[3]);
  if (s.scissor) gl.scissor(s.scissor[0], s.scissor[1], s.scissor[2], s.scissor[3]);
  gl.useProgram(s.program);
  gl.bindVertexArray(s.vao);
  if (s.colorMask) gl.colorMask(s.colorMask[0], s.colorMask[1], s.colorMask[2], s.colorMask[3]);
  SAVE_CAPS.forEach((c, i) => s.caps[i] ? gl.enable(gl[c]) : gl.disable(gl[c]));
}
function dropDeletedTextureBindings(s, deleted) {
  for (const entry of s.tex) {
    if (entry.texture && deleted.has(entry.texture)) entry.texture = null;
  }
}

// src/scenery/sky-atmosphere.ts
var DISPLAY_SCALARS = [
  "haze",
  "overcast",
  "fogBoost",
  "nightFactor",
  "wetness",
  "snowCover",
  "coverage",
  "deckBoost",
  "visibilityKm",
  "starAmt"
];
var DISPLAY_JUMP = {
  haze: 0.05,
  overcast: 0.03,
  fogBoost: 0.03,
  nightFactor: 0.03,
  wetness: 0.05,
  snowCover: 0.05,
  coverage: 0.05,
  precipIntensity: 0.05
};
var SUN_JUMP = Math.cos(1.5 * Math.PI / 180);
var LUT_STEPS = 32;
function mixVec(a, b, t) {
  return [lerp(a[0], b[0], t), lerp(a[1], b[1], t), lerp(a[2], b[2], t)];
}
function mixDisplay(a, b, t) {
  if (t <= 0) return a;
  if (t >= 1) return b;
  const sun = mixVec(a.sunW, b.sunW, t), length = Math.hypot(...sun) || 1;
  const out = {
    ...b,
    sunW: sun.map((v) => v / length),
    palette: blendPalettes(a.palette, b.palette, t),
    tint: mixVec(a.tint, b.tint, t),
    seasonNumId: t < 0.5 ? a.seasonNumId : b.seasonNumId
  };
  for (const key of DISPLAY_SCALARS) out[key] = lerp(a[key], b[key], t);
  if (a.precipType === b.precipType) out.precipIntensity = lerp(a.precipIntensity, b.precipIntensity, t);
  else {
    out.precipType = t < 0.5 ? a.precipType : b.precipType;
    out.precipIntensity = t < 0.5 ? a.precipIntensity * (1 - 2 * t) : b.precipIntensity * (2 * t - 1);
  }
  return out;
}
function jumped(a, b) {
  if (a.precipType !== b.precipType) return true;
  for (const key of Object.keys(DISPLAY_JUMP)) {
    if (Math.abs(a[key] - b[key]) > DISPLAY_JUMP[key]) return true;
  }
  return a.sunW[0] * b.sunW[0] + a.sunW[1] * b.sunW[1] + a.sunW[2] * b.sunW[2] < SUN_JUMP || a.tint.some((v, i) => Math.abs(v - b.tint[i]) > 0.04);
}
function createSkyDisplayEase(duration) {
  let last = null, from = null;
  let shown = null, lut = null;
  let w = 1, holding = false, heldScene = 0;
  function reset() {
    last = from = shown = lut = null;
    w = 1;
    holding = false;
  }
  function step(target, dt, busy, scene, instant) {
    if (last && shown && jumped(last, target)) {
      from = shown;
      w = 0;
      holding = true;
      heldScene = scene;
    }
    last = target;
    if (from && !(holding && busy && scene === heldScene)) {
      holding = false;
      w = instant || dt <= 0 ? 1 : Math.min(1, w + dt / duration);
      if (w >= 1) from = null;
    }
    if (!from) {
      shown = lut = target;
      return;
    }
    const eased = smoothstep(0, 1, w);
    shown = mixDisplay(from, target, eased);
    lut = mixDisplay(from, target, Math.round(eased * LUT_STEPS) / LUT_STEPS);
  }
  return { step, reset, get shown() {
    return shown;
  }, get lut() {
    return lut;
  }, get active() {
    return !!from;
  } };
}
function makeAtmosphere(gl) {
  function allocate(half) {
    const targets = [];
    function target(w, h) {
      const t = makeTarget(gl, w, h, gl.CLAMP_TO_EDGE, gl.CLAMP_TO_EDGE, half);
      targets.push(t);
      return t;
    }
    try {
      return { trans: target(128, 48), multi: target(32, 16), view: target(192, 128), staged: target(192, 128) };
    } catch (error) {
      for (const t of targets) {
        gl.deleteFramebuffer(t.fbo);
        gl.deleteTexture(t.tex);
      }
      if (!half) throw error;
    }
  }
  if (gl.getExtension("EXT_color_buffer_float") || gl.getExtension("EXT_color_buffer_half_float")) {
    const targets = allocate(true);
    if (targets) return targets;
  }
  return allocate(false);
}
function matchesAtmosphere(t, sunY, haze, cover, night) {
  const stored = t.snapshot;
  return !!stored && Math.abs(stored.sunW[1] - sunY) < 1e-4 && stored.atmosphere[0] === haze && stored.atmosphere[1] === cover && stored.atmosphere[2] === night;
}
function updateAtmosphere(gl, res, snap, staged) {
  const { trans, multi, view, staged: scratch } = res.air;
  const [haze, cover, night] = snap.atmosphere;
  if (matchesAtmosphere(view, snap.sunW[1], haze, cover, night)) return view;
  if (staged && matchesAtmosphere(scratch, snap.sunW[1], haze, cover, night)) return scratch;
  function pass(p, t) {
    gl.useProgram(p.program);
    gl.uniform3fv(p.u.uAir, snap.atmosphere);
    if (p.u.uTrans) gl.uniform1i(p.u.uTrans, 0);
    if (p.u.uMulti) gl.uniform1i(p.u.uMulti, 1);
    if (p.u.uSunY) gl.uniform1f(p.u.uSunY, snap.sunW[1]);
    if (p.u.uEncoded) gl.uniform1f(p.u.uEncoded, t.halfFloat ? 0 : 1);
    gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, t.fbo);
    gl.viewport(0, 0, t.w, t.h);
    gl.drawArrays(gl.TRIANGLES, 0, 3);
    t.snapshot = snap;
  }
  gl.activeTexture(gl.TEXTURE0);
  if (trans.snapshot?.atmosphere[0] !== haze) {
    pass(res.transmittance, trans);
    gl.bindTexture(gl.TEXTURE_2D, trans.tex);
    pass(res.multiple, multi);
  }
  gl.bindTexture(gl.TEXTURE_2D, trans.tex);
  gl.activeTexture(gl.TEXTURE1);
  gl.bindTexture(gl.TEXTURE_2D, multi.tex);
  const target = staged ? scratch : view;
  pass(res.skyView, target);
  gl.activeTexture(gl.TEXTURE0);
  gl.bindTexture(gl.TEXTURE_2D, null);
  return target;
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
var ABOVE_CLOUD_SEA_ENABLED_LAYERS = ["cirrus"];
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
var RAIL_WINDOW_DEG = 150;
var RAIL_ATLAS = { cirrus: [256, 192], hero: [640, 320], bank: [640, 320], near: [640, 320] };
function railLayer(layer) {
  const [w, h] = RAIL_ATLAS[layer.name], period = RAIL_WINDOW_DEG * DEG3;
  return { ...cloneLayer(layer), w, h, periodDeg: RAIL_WINDOW_DEG, period, texelRad: Number((period / w).toFixed(7)) };
}
var FULL_SKY_PROFILE = {
  id: "full",
  tier: 1,
  ambientTilesPerSec: { slow: 100, normal: 120 },
  layers: LAYERS.map((layer) => cloneLayer(layer, 1)),
  shadowSize: SHADOW_TEX_SIZE,
  shadowExtentM: SHADOW_EXTENT_M,
  noiseSize: NOISE_SIZE,
  burstTiles: 4,
  maxFadesPerFrame: 5,
  precipCount: 2800,
  maxDpr: 1.25,
  maxBackingPixels: 21e5
};
var FULL_SKY_PROFILE_2X = {
  ...FULL_SKY_PROFILE,
  tier: 2,
  ambientTilesPerSec: { slow: 224, normal: 272 },
  burstTiles: 9,
  layers: LAYERS.map((layer, i) => cloneLayer(layer, i === 1 || i === 2 ? 2 : 1)),
  maxDpr: 1.5,
  maxBackingPixels: 4e6
};
var RAIL_COMPACT_SKY_PROFILE = {
  id: "rail-compact",
  tier: 1,
  // Slower wind/phase-driven ambient morph: 6-7 tiles/s cap, batched into
  // coalesced strips instead of the old continuous 25/30 tiles/s treadmill.
  ambientTilesPerSec: { slow: 6, normal: 7 },
  layers: LAYERS.map(railLayer),
  shadowSize: Math.max(64, Math.round(SHADOW_TEX_SIZE * 0.5)),
  shadowExtentM: SHADOW_EXTENT_M,
  noiseSize: Math.max(16, Math.round(NOISE_SIZE * 0.5)),
  burstTiles: 2,
  maxFadesPerFrame: 5,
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
function estimateSkyVramBytes(profile, enabledLayers, halfFloat = [true, true, false, true], airHalfFloat = true) {
  const base = typeof profile === "string" ? SKY_QUALITY_PROFILES[profile] ?? FULL_SKY_PROFILE : profile;
  const { enabledMask } = normalizeEnabledLayers(enabledLayers);
  const layerBytes = [0, 0, 0, 0];
  for (let i = 0; i < 4; i++) {
    if (i === 2 || !enabledMask[i]) continue;
    const L = base.layers[i];
    if (!L) continue;
    layerBytes[i] = L.w * L.h * (halfFloat[i] ? 8 : BYTES_PER_RGBA8) * TARGETS_PER_UNIT;
  }
  const shadowBytes = enabledMask[4] ? base.shadowSize * base.shadowSize * BYTES_PER_RGBA8 * TARGETS_PER_UNIT : 0;
  const noiseBytes = estimateNoise3DBytes(base.noiseSize);
  const atmosphereBytes = (128 * 48 + 32 * 16 + 2 * 192 * 128) * (airHalfFloat ? 8 : 4);
  const totalBytes = atmosphereBytes + 8 + layerBytes[0] + layerBytes[1] + layerBytes[2] + layerBytes[3] + shadowBytes + noiseBytes;
  return {
    layerBytes,
    shadowBytes,
    noiseBytes,
    atmosphereBytes,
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

// src/scenery/sky-tier.ts
function supportsHalfFloatTargets(gl) {
  return !!(gl.getExtension("EXT_color_buffer_float") || gl.getExtension("EXT_color_buffer_half_float"));
}
function createUnitTargets(gl, profile, index, halfFloatSupported) {
  const shadow = index === SHADOW_UNIT;
  const spec = shadow ? void 0 : profile.layers[index];
  const w = shadow ? profile.shadowSize : spec.w, h = shadow ? profile.shadowSize : spec.h;
  const cols = Math.ceil(w / TILE_W), rows = Math.ceil(h / TILE_H);
  const targets = [];
  try {
    const allocate = (halfFloat2) => {
      const wrap = spec && spec.period < 6.28 ? gl.MIRRORED_REPEAT : gl.REPEAT;
      for (let i = 0; i < 3; i++) targets.push(makeTarget(gl, w, h, wrap, shadow ? gl.REPEAT : gl.CLAMP_TO_EDGE, halfFloat2));
    };
    const halfFloat = !shadow && (halfFloatSupported ?? supportsHalfFloatTargets(gl));
    if (halfFloat) {
      try {
        allocate(true);
      } catch (error) {
        if (gl.isContextLost()) throw error;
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
      pendingRefine: false,
      burstFade: false,
      pendingFadeDur: 0,
      pendingSnap: null
    };
  } catch (error) {
    if (gl.isContextLost()) throw error;
    for (const target of targets) {
      gl.deleteFramebuffer(target.fbo);
      gl.deleteTexture(target.tex);
    }
    throw error;
  }
}
function deleteUnitTargets(gl, targets) {
  if (gl.isContextLost()) return;
  for (const target of targets) {
    gl.deleteFramebuffer(target.fbo);
    gl.deleteTexture(target.tex);
  }
}
function createTierBank(gl, live, profile) {
  const bank = { ...live, profile, units: live.units.map(() => null), targets: [] };
  const halfFloat = supportsHalfFloatTargets(gl);
  function allocate(index, staged) {
    withInitTargets(gl, staged, () => {
      const unit = createUnitTargets(gl, profile, index, halfFloat);
      bank.units[index] = unit;
      bank.targets.push(unit.A, unit.B, unit.S);
    });
  }
  return { bank, allocate };
}
function carryUnit(gl, from, to) {
  if (from.B.halfFloat !== to.B.halfFloat || from.A.halfFloat !== to.A.halfFloat) return false;
  gl.disable(gl.SCISSOR_TEST);
  try {
    for (const bank of from.fade < 1 ? ["A", "B"] : ["B"]) {
      gl.bindFramebuffer(gl.READ_FRAMEBUFFER, from[bank].fbo);
      gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, to[bank].fbo);
      gl.blitFramebuffer(0, 0, from.w, from.h, 0, 0, to.w, to.h, gl.COLOR_BUFFER_BIT, gl.LINEAR);
      to[bank].snapshot = from[bank].snapshot;
    }
  } finally {
    if (!gl.isContextLost()) {
      gl.bindFramebuffer(gl.READ_FRAMEBUFFER, null);
      gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, null);
    }
  }
  to.fade = from.fade;
  to.fadeDur = from.fadeDur;
  to.burstFade = from.burstFade;
  to.snap = from.snap;
  return true;
}
function reallocateUnitTargets(gl, res, profile, carry) {
  const { bank, allocate } = createTierBank(gl, res, profile);
  try {
    for (const unit of res.units) if (unit) allocate(unit.index, false);
    bank.profile = allocatedProfile(profile, bank);
    carry?.(bank);
  } catch (error) {
    deleteUnitTargets(gl, bank.targets);
    throw error;
  }
  deleteUnitTargets(gl, res.targets);
  res.units = bank.units;
  res.targets = bank.targets;
  res.profile = bank.profile;
}
function allocatedProfile(profile, res) {
  return { ...profile, vram: estimateSkyVramBytes(
    profile,
    profile.enabledLayers,
    res.units.map((unit) => !!unit?.B.halfFloat),
    res.air.view.halfFloat
  ) };
}
function warmUpDimensions(unit) {
  const maxWidth = unit.index === SHADOW_UNIT ? 128 : unit.index === 0 ? 256 : 512;
  const w = unit.spec ? Math.min(unit.w / 2, maxWidth) : Math.min(unit.w, maxWidth);
  const h = Math.max(1, Math.round(unit.h * w / unit.w));
  return { w, h, texelRad: unit.texelRad * unit.w / w, upscale: w !== unit.w || h !== unit.h };
}
function warmUpUpscales(unit) {
  return warmUpDimensions(unit).upscale;
}
function warmUpUnit(gl, unit, snap, setupUnit) {
  const { w, h, texelRad, upscale } = warmUpDimensions(unit);
  unit.B.snapshot = snap;
  setupUnit(unit, snap, PREVIEW_QUALITY, { w, h, texelRad });
  gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, upscale ? unit.S.fbo : unit.B.fbo);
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
    if (!gl.isContextLost()) {
      gl.disable(gl.SCISSOR_TEST);
      if (upscale) gl.bindFramebuffer(gl.READ_FRAMEBUFFER, null);
      gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, null);
    }
  }
  return w * h;
}

// src/scenery/sky-resources.ts
function* buildSkyResources(context, profile, tasks, display) {
  if (!context || typeof context.texStorage3D !== "function") {
    throw new Error("sky-base.js requires a WebGL2 context");
  }
  const resources = trackInitResources(context), gl = resources.gl;
  const staged = !!tasks.signal;
  const saved = staged ? null : saveGL(gl);
  const made = { targets: [], programs: [], units: [], profile, noiseSize: profile.noiseSize, precipCount: profile.precipCount };
  let complete = false;
  try {
    const halfFloat = staged ? supportsHalfFloatTargets(gl) : void 0;
    if (!staged) gl.activeTexture(gl.TEXTURE0);
    made.vao = gl.createVertexArray();
    withInitTexture(gl, staged, gl.TEXTURE_2D, () => {
      made.fallbackLayer = makeSolid(gl, [0, 0, 0, 255], gl.CLAMP_TO_EDGE);
      made.fallbackShadow = makeSolid(gl, [255, 255, 255, 255], gl.REPEAT);
    });
    yield "sky context prep";
    for (const [key, vs, fs] of [
      ["transmittance", FULLSCREEN_VERTEX, TRANSMITTANCE_FRAGMENT],
      ["multiple", FULLSCREEN_VERTEX, MULTIPLE_FRAGMENT],
      ["skyView", FULLSCREEN_VERTEX, VIEW_FRAGMENT],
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
    made.noise = yield* buildNoiseSteps(gl, made.vao, tasks.parallelCompile, profile.noiseSize, staged);
    const quad2 = new Float32Array([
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
    withInitGeometry(gl, staged, () => {
      made.precipVao = gl.createVertexArray();
      gl.bindVertexArray(made.precipVao);
      made.precipQuadBuf = gl.createBuffer();
      gl.bindBuffer(gl.ARRAY_BUFFER, made.precipQuadBuf);
      gl.bufferData(gl.ARRAY_BUFFER, quad2, gl.STATIC_DRAW);
      gl.enableVertexAttribArray(0);
      gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);
      made.precipInstBuf = gl.createBuffer();
      gl.bindBuffer(gl.ARRAY_BUFFER, made.precipInstBuf);
      gl.bufferData(gl.ARRAY_BUFFER, drops, gl.STATIC_DRAW);
      gl.enableVertexAttribArray(1);
      gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 0, 0);
      gl.vertexAttribDivisor(1, 1);
      gl.bindVertexArray(null);
    });
    yield "sky precipitation geometry";
    for (let i = 0; i <= SHADOW_UNIT; i++) {
      if (i === 2 || !profile.enabledMask[i]) {
        made.units.push(null);
        continue;
      }
      const unit = withInitTargets(gl, staged, () => createUnitTargets(gl, profile, i, halfFloat));
      made.units.push(unit);
      made.targets.push(unit.A, unit.B, unit.S);
      yield "sky render targets";
    }
    made.air = withInitTargets(gl, staged, () => makeAtmosphere(gl));
    made.profile = allocatedProfile(profile, made);
    complete = true;
    return made;
  } finally {
    if (complete) resources.release();
    else resources.dispose();
    restoreGL(gl, saved);
  }
}
function destroySkyResources(gl, res) {
  for (const t of [...res.targets, ...Object.values(res.air)]) {
    gl.deleteFramebuffer(t.fbo);
    gl.deleteTexture(t.tex);
  }
  for (const p of res.programs) gl.deleteProgram(p.program);
  for (const tex of [res.noise, res.fallbackLayer, res.fallbackShadow]) if (tex) gl.deleteTexture(tex);
  for (const vao of [res.vao, res.precipVao]) if (vao) gl.deleteVertexArray(vao);
  for (const buf of [res.precipQuadBuf, res.precipInstBuf]) if (buf) gl.deleteBuffer(buf);
}

// src/scenery/sky-composition.ts
var MAX_FLOOR_M = 6800;
function rngRange(rng, a, b) {
  return a + (b - a) * rng();
}
function makePuffLobes(rng) {
  const w = rngRange(rng, 0.88, 1.24);
  const lean = rngRange(rng, -0.55, 0.55);
  const tail = rng() < 0.5 ? -1 : 1;
  return [
    [0, 0.4, 0, rngRange(rng, 0.7, 0.88)],
    [-1.02 * w, 0.3, rngRange(rng, -0.35, 0.35), rngRange(rng, 0.5, 0.68)],
    [1.04 * w, 0.32, rngRange(rng, -0.35, 0.35), rngRange(rng, 0.52, 0.7)],
    [lean, rngRange(rng, 0.92, 1.18), rngRange(rng, -0.2, 0.2), rngRange(rng, 0.46, 0.62)],
    [tail * rngRange(rng, 1.75, 2.1) * w, 0.22, rngRange(rng, -0.4, 0.4), rngRange(rng, 0.32, 0.44)]
  ];
}
function makeBankLobes(rng) {
  const w = rngRange(rng, 0.92, 1.22);
  const peak = rngRange(rng, -1.7, 1.7);
  const lobes = [];
  for (let i = 0; i < 6; i++) {
    const x = lerp(-3.7, 3.7, i / 5) + rngRange(rng, -0.3, 0.3);
    const swell = 1 - 0.42 * clamp(Math.abs(x - peak) / 4.2, 0, 1);
    lobes.push([x * w, 0.42 * swell, rngRange(rng, -0.8, 0.8), rngRange(rng, 0.98, 1.24) * swell]);
  }
  lobes.push([(peak - rngRange(rng, 0.5, 0.95)) * w, rngRange(rng, 1.05, 1.42), rngRange(rng, -0.3, 0.3), rngRange(rng, 0.68, 0.9)]);
  lobes.push([(peak + rngRange(rng, 0.6, 1.15)) * w, rngRange(rng, 0.88, 1.2), rngRange(rng, -0.3, 0.3), rngRange(rng, 0.62, 0.82)]);
  return lobes;
}
function makeDeckLobes(rng) {
  const lobes = [];
  for (let i = 0; i < 5; i++) {
    lobes.push([
      lerp(-3.8, 3.8, i / 4) + rngRange(rng, -0.6, 0.6),
      rngRange(rng, 0.24, 0.44),
      rngRange(rng, -1.5, 1.5),
      rngRange(rng, 0.5, 0.78)
    ]);
  }
  return lobes;
}
function makeFlockLobes(rng) {
  const lobes = [];
  const shear = rngRange(rng, -0.7, 0.7);
  for (let i = 0; i < 4; i++) {
    const x = lerp(-2, 2, i / 3) + rngRange(rng, -0.35, 0.35);
    lobes.push([x, 0.16, x * shear + (i % 2 ? 0.7 : -0.7) + rngRange(rng, -0.4, 0.4), rngRange(rng, 0.3, 0.42)]);
  }
  return lobes;
}
function makeLenticularLobes(rng) {
  return [
    [0, 0.52, 0, rngRange(rng, 0.42, 0.56)],
    [rngRange(rng, -0.9, -0.5), 0.42, 0, rngRange(rng, 0.34, 0.46)],
    [rngRange(rng, 0.5, 0.9), 0.42, 0, rngRange(rng, 0.34, 0.46)]
  ];
}
function buildSeededComposition(seed, resolvedArch, baseM, coverage, preset) {
  const rng = mulberry32(hashSeed(seed, weatherSalt(resolvedArch) ^ 608135816));
  const cov = clamp(coverage, 0, 1);
  const coalesce = smoothstep(0.42, 0.96, cov);
  const lowSparse = smoothstep(0.08, 0.36, cov);
  const side = rng() < 0.5 ? -1 : 1;
  const specs = [];
  const place = (t, az, dist, el, sx, amp) => {
    const spec = {
      t,
      az: rngRange(rng, ...az),
      dist: rngRange(rng, ...dist),
      sx: rngRange(rng, ...sx),
      sy: rngRange(rng, 0.9, 1.14),
      amp: rngRange(rng, ...amp)
    };
    if (el) spec.el = rngRange(rng, ...el);
    specs.push(spec);
    return spec;
  };
  const around = (center, spread) => [center - spread, center + spread];
  const shape = (t, amp, alt, radius, half) => (az, dist, el, sx = [0.95, 1.3]) => {
    const spec = place(t, az, dist, el, sx, amp);
    spec.sheet = [alt, rngRange(rng, ...radius) * spec.sx, rngRange(rng, ...half)];
    return spec;
  };
  const puff = (...at) => shape(makePuffLobes(rng), [560, 720], 0.42, [1.7, 2.2], [0.48, 0.62])(...at);
  const bank = (...at) => shape(makeBankLobes(rng), [600, 760], 0.45, [3.4, 4.2], [0.5, 0.68])(...at);
  const flock = (...at) => shape(makeFlockLobes(rng), [560, 680], 0.22, [2, 2.7], [0.24, 0.32])(...at);
  const deck = (...at) => shape(makeDeckLobes(rng), [480, 600], 0.28, [3.9, 5.2], [0.32, 0.44])(...at);
  if (resolvedArch === "close_overhang") {
    bank([-20, 20], [9500, 12500], [19, 24], [0.86, 1.02]).veil = true;
    puff(around(-side * 36, 7), [8500, 12e3], [9, 15]);
    bank(around(side * 52, 9), [16e3, 24e3], null);
    flock(around(side * 34, 8), [8e3, 10500], [30, 37]);
    puff(around(-side * 64, 8), [1e4, 15e3], [18, 26]);
    puff(around(-side * 14, 8), [17e3, 25e3], [3, 7]);
  } else if (resolvedArch === "mid_sky_towers") {
    const heights = [[15, 21], [24, 31], [23, 28], [13, 19], [25, 33]];
    for (let i = 0; i < 5; i++) {
      puff(around(-64 + i * 32, 8), i === 2 ? [7500, 8500] : [9e3, 14e3], heights[i], [0.82, 1.12]);
    }
  } else if (resolvedArch === "mega_anvil") {
    deck(around(-side * 7, 6), [10500, 14e3], [13, 17]).veil = true;
    bank(around(side * 22, 7), [15e3, 21e3], [2, 5], [1.05, 1.35]);
    puff(around(-side * 36, 6), [8500, 11500], [23, 30]);
    flock(around(side * 27, 5), [9e3, 11500], [28, 34]);
    bank(around(-side * 50, 9), [18e3, 27e3], null, [1.1, 1.45]);
    puff(around(side * 50, 8), [9e3, 13e3], [13, 19]);
    deck(around(side * 78, 8), [11e3, 16e3], [18, 25]);
  } else if (resolvedArch === "cumulus_street") {
    const count = cov < 0.24 ? 4 : 6;
    const azStart = side * rngRange(rng, 40, 54);
    const azEnd = -side * rngRange(rng, 30, 48);
    const streetAlt = rngRange(rng, 3300, 3900);
    for (let i = 0; i < count; i++) {
      const f3 = i / (count - 1);
      const dist = lerp(7600, 3e4, Math.pow(f3, 1.35)) + rngRange(rng, -600, 600);
      const el = Math.atan2(streetAlt - 1e3 * f3, dist) / DEG;
      const az = around(lerp(azStart, azEnd, f3), 5);
      const spec = i === 3 ? bank(az, [dist, dist], [el, el + 1], [0.9, 1.15]) : puff(az, [dist, dist], [el - 1, el + 2], [1, 1.35]);
      spec.veil = i === 2;
    }
    bank(around(side * 78, 9), [18e3, 28e3], [1, 4]);
  } else if (resolvedArch === "billowing_wall") {
    bank([-24, -8], [13500, 19e3], [2, 5], [1.05, 1.35]).veil = true;
    deck([10, 26], [9500, 13500], [17, 23]);
    bank([26, 42], [15e3, 22e3], [1, 4], [1.1, 1.4]);
    puff([-46, -32], [8500, 12e3], [16, 24]);
    bank([-72, -56], [14e3, 21e3], [3, 7], [1.05, 1.35]);
    puff([52, 68], [9e3, 13e3], [20, 28]);
    flock([-14, 4], [8e3, 1e4], [30, 37]);
  } else if (resolvedArch === "sky_sea_deck") {
    deck([-20, -6], [1e4, 14e3], [12, 17], [1.1, 1.45]);
    deck([14, 28], [9e3, 12e3], [23, 29], [1, 1.35]);
    bank([2, 18], [17e3, 25e3], [1, 4], [1.2, 1.55]);
    deck([-56, -42], [9500, 13e3], [21, 28], [1, 1.35]);
    bank([44, 58], [15e3, 23e3], [2, 6], [1.15, 1.5]);
    deck([64, 80], [1e4, 14e3], [14, 21], [1.1, 1.45]);
    bank([-86, -72], [17e3, 26e3], [1, 5], [1.15, 1.5]);
  } else if (resolvedArch === "flanking_drama") {
    bank(around(side * 22, 6), [10500, 14e3], [7, 11], [0.95, 1.2]).veil = true;
    bank(around(side * 48, 7), [12e3, 17e3], [15, 21], [0.9, 1.15]);
    flock(around(-side * 18, 8), [8e3, 10500], [27, 35]);
    puff(around(side * 6, 6), [8500, 11500], [21, 27], [0.85, 1.1]);
    bank(around(side * 72, 8), [17e3, 25e3], [1, 4]);
    puff(around(-side * 52, 9), [12e3, 18e3], [8, 14]);
    puff(around(-side * 26, 7), [2e4, 28e3], [2, 5], [1.1, 1.45]);
  } else if (resolvedArch === "high_cirrus_scattered") {
    puff(around(-side * 16, 8), [9500, 14e3], [10, 16], [0.8, 1.05]);
    flock(around(side * 14, 9), [8e3, 10500], [25, 33]);
    puff(around(side * 40, 8), [14e3, 21e3], [4, 9]);
    puff(around(-side * 54, 9), [11e3, 16e3], [15, 22], [0.8, 1.05]);
    if (cov >= 0.3) flock(around(side * 70, 8), [8500, 12e3], [20, 28]);
  } else {
    const slots = [[[-46, -30], [12, 19]], [[-10, 12], [20, 28]], [[28, 48], [9, 15]], [[-80, -60], [18, 26]]];
    for (const [az, el] of slots) {
      const spec = place(makeLenticularLobes(rng), az, [1e4, 19e3], el, [1, 1], [230, 330]);
      spec.sy = 1;
      spec.sheet = [0.38, rngRange(rng, 3.6, 5.6), rngRange(rng, 0.4, 0.58)];
    }
    bank(around(66, 10), [2e4, 3e4], null);
  }
  if (cov > 0.55) {
    const bridgeCount = cov > 0.8 ? 2 : 1;
    for (let b = 0; b < bridgeCount && specs.length < MAX_HEROES; b++) {
      deck(b === 0 ? [-18, 18] : around(side * 34, 12), [10500, 16e3], [9, 18], [1.25, 1.6]);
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
    let floor = h.el === void 0 ? baseM : clamp(h.dist * Math.tan(h.el * DEG), baseM, MAX_FLOOR_M);
    let bound = 0, top = floor;
    for (const [lat0, alt, depth, r0] of h.t) {
      const lat = lat0 * 1e3 * sx;
      const dep = depth * 1e3 * sx;
      const r = r0 * 1e3 * sr;
      const y = floor + alt * 1e3 * sy;
      const x = right[0] * lat - fwd[0] * dep;
      const z = right[1] * lat - fwd[1] * dep;
      lobes.set([x, y, z, r], lobeCount * 4);
      lobeCount++;
      bound = Math.max(bound, Math.hypot(x, z) + r);
      top = Math.max(top, y + r);
    }
    const push = h.amp * 0.47 + 250;
    const sheet2 = [0, 1, 1, 0];
    if (h.sheet) {
      const [alt, radius, half] = h.sheet;
      sheet2[0] = floor + alt * 1e3;
      sheet2[1] = radius * 1e3 * lerp(1, 1.22, coalesce);
      sheet2[2] = half * 1e3;
      sheet2[3] = 1;
      bound = Math.max(bound, sheet2[1]);
      top = Math.max(top, sheet2[0] + sheet2[2]);
    }
    const maxBound = h.dist / 1.251;
    if (bound + push > maxBound) {
      const scale = Math.max(0, (maxBound - push) / bound);
      for (let i = first; i < lobeCount; i++) {
        lobes[i * 4] *= scale;
        lobes[i * 4 + 2] *= scale;
        lobes[i * 4 + 3] *= scale;
      }
      sheet2[1] *= scale;
      bound *= scale;
    }
    if (resolvedArch === "mid_sky_towers") {
      let bottom = Infinity;
      for (let i = first; i < lobeCount; i++) {
        bottom = Math.min(bottom, lobes[i * 4 + 1] - lobes[i * 4 + 3]);
      }
      const lift = Math.max(0, 2800 - bottom);
      for (let i = first; i < lobeCount; i++) lobes[i * 4 + 1] += lift;
      floor += lift;
      sheet2[0] += lift;
      top += lift;
    }
    const cx = fwd[0] * h.dist, cz = fwd[1] * h.dist;
    heroA.set([cx, cz, top + push, bound + push], heroCount * 4);
    heroB.set([first, h.t.length, h.amp, floor], heroCount * 4);
    heroC.set(sheet2, heroCount * 4);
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
  function capture(profile) {
    const base = ctx.effectiveCloudBase(), archetype = ctx.resolvedArchetype();
    const params = { ...ctx.params };
    const makeSnap = snapshotMaker({
      profile,
      params,
      theta: ctx.theta.slice(),
      omega: ctx.omega?.slice(),
      sunW: ctx.sunW.slice(),
      evo: ctx.evo,
      timestamp: ctx.timestamp,
      light: ctx.light,
      effectiveCloudBase: () => base,
      resolvedArchetype: () => archetype
    });
    return { profile, params, makeSnap };
  }
  return { compFor, makeSnap: snapshotMaker(ctx), capture };
}
function snapshotMaker(ctx) {
  const { params, theta, effectiveCloudBase, resolvedArchetype } = ctx;
  return function makeSnap(index, quality, lead) {
    function phase(i, ahead2 = 0) {
      const layer = ctx.profile.layers[i];
      return Math.round(-(theta[i] + ahead2) * layer.w / layer.period) / layer.w;
    }
    const ahead = index < 4 && isForwardWindow(ctx.profile.layers[index]) ? (ctx.omega?.[index] ?? 0) * (lead + WINDOW_LEAD_SEC) : 0;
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
      bakedPhase: index < 4 ? phase(index, ahead) : 0,
      // Turns of the full circle, whatever span the layer atlas covers.
      shadowPhases: [1, 3].map((i) => phase(i) * ctx.profile.layers[i].period / (2 * Math.PI)),
      timestamp: ctx.timestamp,
      light: ctx.light,
      atmosphere: [params.haze + 2 * params.fogBoost, params.overcast, params.nightFactor],
      refAltitude: params.refAltitudeM
    };
  };
}
function withSkyBake(gl, res, draw, options) {
  const saved = options?.readFb ? saveGL(gl) : saveDrawGL(gl);
  try {
    for (const c of SAVE_CAPS) gl.disable(gl[c]);
    gl.colorMask(true, true, true, true);
    gl.bindVertexArray(res.vao);
    gl.activeTexture(gl.TEXTURE1);
    gl.bindTexture(gl.TEXTURE_2D, null);
    return draw();
  } finally {
    restoreGL(gl, saved);
  }
}
function createSkyBakeSetup(gl, ctx) {
  function setupUnit(unit, snap, q, size) {
    const res = ctx.res;
    const i = unit.index, layer = unit.spec;
    const prog = i === 1 ? res.hero : i === 3 ? res.puff : i === 0 ? res.cirrus : res.shadow;
    const u = prog.u;
    const P = PRESET_DATA[snap.preset] ?? PRESET_DATA.summer;
    bindNoise();
    if (i !== 4) {
      const atlas = updateAtmosphere(gl, res, snap, true);
      gl.activeTexture(gl.TEXTURE1);
      gl.bindTexture(gl.TEXTURE_2D, atlas.tex);
    }
    gl.useProgram(prog.program);
    const tr = snap.traits;
    gl.uniform1i(u.uNoise ?? null, 0);
    gl.uniform1i(u.uSkyView ?? null, 1);
    gl.uniform1f(u.uEncoded ?? null, unit.B.halfFloat ? 0 : 1);
    gl.uniform1f(u.uAirEncoded ?? null, res.air.view.halfFloat ? 0 : 1);
    gl.uniform2f(u.uRes ?? null, size?.w ?? unit.w, size?.h ?? unit.h);
    gl.uniform1f(u.uScroll ?? null, snap.scroll);
    gl.uniform1f(u.uRefAltitude ?? null, snap.refAltitude);
    gl.uniform3i(u.uQuality ?? null, q[0], q[1], q[2]);
    gl.uniform3fv(u.uSunW ?? null, snap.sunW);
    gl.uniform3fv(u.uLight ?? null, snap.light);
    gl.uniform3fv(u.uAir ?? null, snap.atmosphere);
    gl.uniform3fv(u.uSeedOffset ?? null, snap.seedOff.uv);
    gl.uniform4f(u.uMacroParams ?? null, snap.coverage, tr.deckBoost, tr.coalesce, tr.cirrusBoost);
    gl.uniform1f(u.uBase ?? null, snap.base);
    gl.uniform1f(u.uCirrus ?? null, P.cirrus);
    gl.uniform1f(u.uSculpt ?? null, clamp((snap.coverage - 0.5) / 0.45, 0, 1));
    if (layer) {
      gl.uniform1f(u.uBakedPhase, snap.bakedPhase);
      gl.uniform1f(u.uPeriod, layer.period);
      gl.uniform2f(u.uElRange, layer.el[0], layer.el[1]);
      gl.uniform1f(u.uTexelRad ?? null, size?.texelRad ?? unit.texelRad);
    } else {
      gl.uniform1f(u.uShadowExtentM, res.profile.shadowExtentM);
      gl.uniform2fv(u.uShadowPhase, snap.shadowPhases);
    }
    if (i === 1 || i === 4) {
      const c = ctx.compFor(snap);
      gl.uniform1i(u.uHeroCount, c.heroCount);
      gl.uniform4fv(u.uHeroA, c.heroA);
      gl.uniform4fv(u.uHeroB, c.heroB);
      gl.uniform4fv(u.uHeroC, c.heroC);
      gl.uniform4fv(u.uLobes, c.lobes);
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
    gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, unit.S.fbo);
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
function phaseDelta(display, baked, turn = 1) {
  const delta = display - baked;
  return delta - turn * Math.round(delta / turn);
}
var TURN = 2 * Math.PI;
function createSkyDraw(gl, ctx) {
  const shadowRotation = new Float32Array(16);
  function displayTexture(index, previous = false) {
    if (!ctx.res || ctx.contextDirty || ctx.disposed) return null;
    if (!ctx.ready) return index === SHADOW_UNIT ? ctx.res.fallbackShadow : ctx.res.fallbackLayer;
    if (index === 2) return ctx.res.air.view.tex;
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
      const fade = (index) => smoothstep(0, 1, ctx.ready && !ctx.contextDirty ? ctx.res?.units[index]?.fade ?? 1 : 1);
      g.uniform4f(loc.uCloudFade, fade(0), fade(1), fade(3), fade(SHADOW_UNIT));
    }
    ["uCloudLayer0", "uCloudLayer1", "uCloudLayer2", "uCloudLayer3", "uCloudShadowMap"].forEach((name, k) => {
      if (loc[name] != null) g.uniform1i(loc[name], first + k);
    });
    const P = PRESET_DATA[ctx.params.preset] || PRESET_DATA.summer;
    const env = ctx.shown, pal = env.palette;
    const rainInt = env.precipType === 1 ? env.precipIntensity : 0;
    const units = ctx.res?.units;
    const shift = (i, bank) => phaseDelta(ctx.layerShift(i), units?.[i]?.[bank].snapshot?.bakedPhase ?? 0, TURN / ctx.profile.layers[i].period);
    if (loc.uLayerShift) g.uniform4f(loc.uLayerShift, shift(0, "B"), shift(1, "B"), 0, shift(3, "B"));
    if (loc.uLayerPeriod) g.uniform4f(loc.uLayerPeriod, ...ctx.profile.layers.map((layer) => layer.period));
    if (loc.uPreviousShift) g.uniform4f(loc.uPreviousShift, shift(0, "A"), shift(1, "A"), 0, shift(3, "A"));
    if (loc.uEncodedBanks) {
      const encoded = (i) => units?.[i]?.B.halfFloat ? 0 : 1;
      g.uniform4f(loc.uEncodedBanks, encoded(0), encoded(1), ctx.res?.air.view.halfFloat ? 0 : 1, encoded(3));
    }
    if (loc.uPixelAngle) g.uniform1f(loc.uPixelAngle, 0.9 / Math.max(240, finite(g.drawingBufferHeight, 900)));
    if (loc.uMoonDir != null) g.uniform3fv(loc.uMoonDir, ctx.moonDir);
    if (loc.uMoonColor != null) g.uniform3fv(loc.uMoonColor, ctx.moonColor);
    if (loc.uSunDir != null) g.uniform3fv(loc.uSunDir, env.sunW);
    if (loc.uWindVec != null) g.uniform4f(loc.uWindVec, ctx.windVec[0], ctx.windVec[1], ctx.effectiveWindSpeed(), ctx.simTime);
    if (loc.uGroundFog != null) g.uniform4f(loc.uGroundFog, pal.hazeColor[0], pal.hazeColor[1], pal.hazeColor[2], pal.fogDensity);
    if (loc.uSkyTint != null) g.uniform4f(loc.uSkyTint, pal.ambientSky[0], pal.ambientSky[1], pal.ambientSky[2], pal.exposure);
    if (loc.uHaze != null) g.uniform1f(loc.uHaze, env.haze);
    if (loc.uStyleWeights != null) g.uniform3fv(loc.uStyleWeights, ctx.styleWeights);
    if (loc.uCloudsEnabled != null) g.uniform1f(loc.uCloudsEnabled, ctx.params.cloudsEnabled ? 1 : 0);
    const hasLowClouds = !!(ctx.profile.enabledMask[1] || ctx.profile.enabledMask[2] || ctx.profile.enabledMask[3]);
    if (loc.uCloudDeckEnabled != null) g.uniform1f(loc.uCloudDeckEnabled, hasLowClouds ? 1 : 0);
    if (loc.uWeatherEnv != null) g.uniform4f(loc.uWeatherEnv, env.wetness, env.snowCover, rainInt, ctx.lightning);
    if (loc.uAtmosphereExt != null) g.uniform4f(loc.uAtmosphereExt, env.fogBoost, env.overcast, env.nightFactor, env.precipType);
    if (loc.uSeasonTint != null) g.uniform4f(loc.uSeasonTint, env.tint[0], env.tint[1], env.tint[2], env.seasonNumId);
    if (loc.uCloudMacro != null) {
      const sOff = seedOffsetsFor(ctx.params.seed);
      g.uniform4f(loc.uCloudMacro, env.coverage, env.deckBoost, sOff.macroPhase[0], sOff.macroPhase[1]);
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
    if (loc.uShadowRotation) {
      const extent = ctx.profile.shadowExtentM;
      for (let k = 0; k < 4; k++) {
        const snap = units?.[SHADOW_UNIT]?.[k < 2 ? "B" : "A"].snapshot;
        const near = k % 2 === 1;
        const layer = near ? 3 : 1;
        const phase = phaseDelta(ctx.layerShift(layer) * ctx.profile.layers[layer].period / TURN, snap?.shadowPhases[k % 2] ?? 0);
        const c = Math.cos(phase * TURN), s = Math.sin(phase * TURN);
        const h = snap ? (snap.base + (near ? 520 : 1800)) / (extent * Math.max(0.035, snap.light[1])) : 0;
        const x = (snap?.light[0] ?? 0) * h, z = (snap?.light[2] ?? 0) * h;
        shadowRotation[4 * k] = c;
        shadowRotation[4 * k + 1] = s;
        shadowRotation[4 * k + 2] = (c - 1) * x - s * z;
        shadowRotation[4 * k + 3] = s * x + (c - 1) * z;
      }
      g.uniform4fv(loc.uShadowRotation, shadowRotation);
      g.uniform1f(loc.uShadowScale, 1 / extent);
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
    const env = ctx.shown;
    if (env.precipType < 0.5 || env.precipIntensity <= 0.01) return 0;
    const prog = ctx.res.precip;
    const u = prog.u;
    const pal = env.palette;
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
    if (u.uPrecipParams) gl.uniform4f(u.uPrecipParams, env.precipType, env.precipIntensity, ctx.lightning, env.nightFactor);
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
      if (i === 2) continue;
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
var burstFadeSec = (refine) => refine ? BURST_FADE : TRANSITION_FADE;
function stageLead(unit, profile, mode, frameDt, burst, refine = false, bakeTiles = unit.totalTiles) {
  const fade = burst ? burstFadeSec(refine) : MORPH_FADE[mode];
  const rate = profile.ambientTilesPerSec[mode === "slow" ? "slow" : "normal"];
  const bakeSec = burst ? Math.ceil(bakeTiles / profile.burstTiles) * frameDt : unit.totalTiles / rate;
  const remainingFade = unit.fade < 1 ? (1 - unit.fade) * unit.fadeDur : 0;
  return Math.max(bakeSec, remainingFade) + fade / 2;
}
function createSkyFade(ctx) {
  let ambientDebt = 0, rr = 0, morphCycleCount = 0;
  let reducedMotion = false, ambientPaused = false, sceneCount = 0;
  const morphOrder = () => ROUND_ROBIN.filter((i) => i !== 2 && ctx.profile.enabledMask[i]);
  const modeFade = () => MORPH_FADE[ctx.params.morphTickMode];
  const ambientMotion = () => {
    if (ctx.profile.id !== "rail-compact") return 1;
    const raw = Number(ctx.ambientMotionScale ?? 1);
    return Number.isFinite(raw) ? clamp(raw, 0, 1) : 1;
  };
  const ambientRate = (mode) => ctx.profile.ambientTilesPerSec[mode === "slow" ? "slow" : "normal"] * ambientMotion();
  const ambientCap = () => Math.max(ctx.profile.burstTiles, Math.ceil(ctx.profile.ambientTilesPerSec.normal / 6));
  const ambientBatch = () => Math.min(ctx.profile.burstTiles, Math.max(1, Math.ceil(ctx.profile.ambientTilesPerSec.normal / 4)));
  const cancelAmbientStages = () => {
    for (const unit of ctx.units) if (unit?.stage && !unit.stage.burst) unit.stage = null;
  };
  const hasBurstWork = () => BURST_ORDER.some((index) => !!ctx.units[index]?.stage?.burst);
  function ambientDecision(dt, order = morphOrder()) {
    const mode = ctx.params.morphTickMode;
    if (ambientPaused || reducedMotion || mode === "off" || ctx.params.cloudsEnabled === false || !order.length || ambientMotion() <= 0) return { kind: "blocked" };
    const unit = ctx.units[order[rr % order.length]];
    if (!unit) return { kind: "blocked" };
    if (unit.pendingPromote) return { kind: "clamp" };
    if (dt <= 0) return { kind: "zero" };
    const cap = ambientCap(), batch = ambientBatch();
    const debt = Math.min(ambientDebt + ambientRate(mode) * dt, cap);
    const count = debt + 1e-9 < batch ? 0 : Math.min(Math.floor(debt + 1e-9), dt < 1 / 12 ? batch * 2 : cap);
    const remaining = unit.stage ? Math.max(0, unit.totalTiles - unit.stage.done) : unit.totalTiles;
    return { kind: "run", unit, cap, batch, debt, count, remaining };
  }
  const superseded = (snap) => !!snap && !!ctx.supersedes?.(snap);
  function startStage(unit, burst, source = ctx, bakeTiles) {
    unit.pendingPromote = false;
    unit.pendingBurst = false;
    unit.pendingRefine = false;
    unit.pendingSnap = null;
    const refine = burst && unit.snap?.quality === "preview" && !superseded(unit.snap);
    const lead = stageLead(unit, source.profile, source.params.morphTickMode, source.frameDt, burst, refine, bakeTiles);
    const q = QUALITY[source.params.quality] || QUALITY.balanced;
    const snap = source.makeSnap(unit.index, source.params.quality, lead);
    unit.S.snapshot = snap;
    unit.stage = { snap, q, done: 0, burst, refine, lead };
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
    unit.pendingRefine = false;
    unit.pendingPromote = false;
    unit.pendingSnap = null;
  }
  function finishStage(unit, dur) {
    unit.pendingBurst = unit.stage.burst;
    unit.pendingRefine = unit.stage.refine;
    unit.pendingSnap = unit.stage.snap;
    unit.pendingFadeDur = dur;
    unit.pendingPromote = true;
    unit.stage = null;
    if (grouped(unit)) promoteGroup(reducedMotion);
    else if (unit.fade >= 1) promote(unit);
  }
  const grouped = (unit) => unit.pendingPromote && unit.pendingBurst && !unit.pendingRefine;
  function promoteGroup(snap) {
    if (ctx.units.some((unit) => unit && (unit.stage?.burst && !unit.stage.refine || grouped(unit) && unit.fade < 1))) return;
    let promoted = false;
    for (const unit of ctx.units) if (unit && grouped(unit)) {
      promote(unit, snap);
      promoted = true;
    }
    if (promoted) sceneCount++;
  }
  function scheduleChanges() {
    const start = ctx.units.filter((unit) => {
      const ref = unit && (unit.stage?.snap ?? unit.pendingSnap ?? unit.snap);
      if (!ref || !ctx.differs(unit, ref)) return false;
      return !(unit.stage?.burst || unit.pendingBurst) || superseded(ref);
    });
    if (!start.length) return;
    const tiles = ctx.units.reduce((sum, unit) => sum + (!unit ? 0 : start.includes(unit) ? unit.totalTiles : unit.stage?.burst ? unit.totalTiles - unit.stage.done : 0), 0);
    for (const unit of start) startStage(unit, true, ctx, tiles);
  }
  function rebakeAll() {
    const tiles = ctx.units.reduce((sum, unit) => sum + (unit?.totalTiles ?? 0), 0);
    for (const unit of ctx.units) if (unit) startStage(unit, true, ctx, tiles);
  }
  function isBaking() {
    return hasChanges() || ctx.units.some((unit) => !!unit && (!!unit.stage?.burst && !unit.stage.refine || grouped(unit)));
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
    const ambientFrozen = ambientMotion() <= 0;
    if (ambientPaused || ambientFrozen || reducedMotion || ctx.params.morphTickMode === "off") cancelAmbientStages();
    if (ambientFrozen) ambientDebt = 0;
    let budget = profile.burstTiles;
    if (profile.tier === 2 && dt > 1 / 60) {
      budget = Math.min(2 * budget, Math.round(budget * dt * 60));
    }
    let bursting = false;
    for (const index of BURST_ORDER) {
      const unit = ctx.units[index];
      if (!unit || !unit.stage?.burst) continue;
      bursting = true;
      if (budget <= 0) continue;
      budget -= ctx.bakeStage(unit, budget);
      if (unit.stage.done >= unit.totalTiles) finishStage(unit, burstFadeSec(unit.stage.refine));
    }
    if (bursting) {
      ambientDebt = Math.min(ambientDebt, profile.burstTiles);
      return;
    }
    if (ambientPaused || ambientFrozen) {
      ambientDebt = 0;
      return;
    }
    const order = morphOrder(), mode = ctx.params.morphTickMode;
    if (reducedMotion || mode === "off" || ctx.params.cloudsEnabled === false || !order.length) {
      ambientDebt = Math.min(ambientDebt, profile.burstTiles);
      return;
    }
    const decision = ambientDecision(dt, order);
    if (decision.kind !== "run") {
      if (decision.kind === "clamp" || decision.kind === "blocked") ambientDebt = Math.min(ambientDebt, profile.burstTiles);
      return;
    }
    if (!decision.unit.stage) startStage(decision.unit, false);
    ambientDebt = decision.debt;
    if (decision.count <= 0) return;
    const consumed = ctx.bakeStage(decision.unit, decision.count);
    ambientDebt -= consumed;
    if (decision.unit.stage.done >= decision.unit.totalTiles) {
      finishStage(decision.unit, modeFade());
      morphCycleCount++;
      rr = (rr + 1) % order.length;
      ambientDebt = Math.min(ambientDebt, profile.burstTiles);
    }
  }
  function hasAmbientWork(dt) {
    if (hasBurstWork()) return false;
    const decision = ambientDecision(dt);
    return decision.kind === "run" && decision.count > 0 && decision.remaining > 0;
  }
  function setAmbientPaused(paused) {
    ambientPaused = !!paused;
    if (!ambientPaused) return;
    ambientDebt = 0;
    cancelAmbientStages();
  }
  function updateFades(dt) {
    for (const unit of ctx.units) {
      if (!unit) continue;
      const snap = reducedMotion || dt <= 0 && (unit.burstFade || unit.pendingBurst);
      if (unit.fade < 1) unit.fade = snap ? 1 : Math.min(1, unit.fade + dt / unit.fadeDur);
      if (unit.fade >= 1) unit.burstFade = false;
      if (unit.fade >= 1 && unit.pendingPromote && !grouped(unit)) promote(unit, snap);
    }
    promoteGroup(reducedMotion || dt <= 0);
  }
  function setReducedMotion(enabled) {
    reducedMotion = enabled;
    if (enabled) {
      for (const unit of ctx.units) {
        if (!unit) continue;
        unit.fade = 1;
        unit.burstFade = false;
        if (unit.pendingPromote && !grouped(unit)) promote(unit);
        if (unit.stage && !unit.stage.burst) unit.stage = null;
      }
      promoteGroup(true);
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
    hasAmbientWork,
    hasBurstWork,
    setAmbientPaused,
    updateFades,
    setReducedMotion,
    isTransitioning,
    isBaking,
    rebakeAll,
    reset,
    get reducedMotion() {
      return reducedMotion;
    },
    /** Completed scene changes; increments when a fully baked group starts its crossfade. */
    get sceneCount() {
      return sceneCount;
    },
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
function assembleSkyBase(gl, options, profile, initialResources) {
  let pendingTier = null;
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
  const AMBIENT_NOMINAL_WIND = 7.5;
  function ambientMotionScale() {
    const wind = effectiveWindSpeed();
    const evolution = runtimeFrame?.evolutionRateScale ?? 1;
    if (!Number.isFinite(wind) || !Number.isFinite(evolution) || wind <= 0 || evolution <= 0) return 0;
    return clamp(Math.min(wind / AMBIENT_NOMINAL_WIND, 1) * Math.min(evolution, 1), 0, 1);
  }
  function setRuntimeBlend(frame) {
    runtimeFrame = frame;
    if (frame && !todOverride) {
      sunW = computeSunDirection(frame.sunElevationDeg, frame.sunAzimuthDeg);
      params.nightFactor = frame.nightFactor;
    } else {
      sunW = computeSunDirection(params.sunElevationDeg, params.sunAzimuthDeg);
      params.nightFactor = TOD_MODES[params.tod].nightFactor;
    }
    palette4 = null;
    updateWind();
  }
  let sunW = computeSunDirection(params.sunElevationDeg, params.sunAzimuthDeg);
  let palette4 = null;
  const styleWeights = [1, 0, 0];
  let targetStyleWeights = [1, 0, 0];
  const theta = [0, 0, 0, 0];
  const omega = [0, 0, 0, 0];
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
    destroyResources();
    contextDirty = true;
  };
  if (canvas && typeof canvas.addEventListener === "function") {
    canvas.addEventListener("webglcontextlost", onLost);
  }
  function discardTier() {
    if (pendingTier) deleteUnitTargets(gl, pendingTier.targets);
    pendingTier = null;
  }
  function destroyResources() {
    discardTier();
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
    fades.reset();
    ease.reset();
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
    const S2 = resolvedSeason();
    return clamp(Math.max(params.snowCover, S2.baseSnow) + (params.season === "winter" && params.weather === "snow" ? 0.12 : 0), 0, 1);
  }
  function resolvedArchetype() {
    return resolveArchetype(params.seed, params.archetype, params.weather);
  }
  function setSeed(nextSeed) {
    const s = normalizeSeed(nextSeed);
    userSeed = s;
    params.seed = s;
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
    return params.seed;
  }
  function applyWeatherState(payload) {
    const { quality, morphTickMode, cloudsEnabled, precipEnabled, refAltitudeM } = params;
    Object.assign(params, defaults, { seed: userSeed, quality, morphTickMode, cloudsEnabled, precipEnabled, refAltitudeM });
    palette4 = null;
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
    return targetEnvironment();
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
      params.seed = normalizeSeed(p.seed);
    }
    if (typeof p.archetype === "string") {
      const aid = p.archetype.trim().toLowerCase();
      if (SKY_ARCHETYPES[aid]) params.archetype = aid;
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
    palette4 = null;
    updateWind();
  }
  function currentPalette() {
    if (runtimeFrame && !todOverride) return runtimeFrame.palette;
    if (!palette4) {
      const todBase = TOD_MODES[params.tod]?.basePreset;
      const baseKey = todBase && PRESET_DATA[todBase] ? todBase : params.preset;
      palette4 = gradePalette(PRESET_DATA[baseKey] || PRESET_DATA.summer, params.sunElevationDeg, {
        weather: params.weather,
        season: params.season,
        tod: params.tod,
        overcast: params.overcast,
        fogBoost: params.fogBoost,
        nightFactor: params.nightFactor
      });
    }
    return palette4;
  }
  setParams({ ...options, instantStyle: true });
  if (options.weather || options.season || options.tod || options.wmoCode !== void 0) {
    const { seed: optionSeed, ...weatherOptions } = options;
    applyWeatherState({ ...weatherOptions, ...optionSeed !== void 0 ? { seed: normalizeSeed(optionSeed) } : {}, instantStyle: true });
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
      theta[i] = mod(theta[i] + omega[i] * dt, 2 * Math.PI);
    }
    evo = mod(evo + dt * (runtimeFrame?.evolutionRateScale ?? 1), 8e3 / RISE_SPEED);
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
  const layerShift = (i) => mod(-theta[i], 2 * Math.PI) / profile.layers[i].period;
  const { compFor, makeSnap, capture } = createSkySnapshots({
    params,
    theta,
    omega,
    get timestamp() {
      return simTime;
    },
    get light() {
      return moonLighting().keyDir;
    },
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
  }, compFor });
  const { setupUnit } = bake;
  function bakeStage(unit, count) {
    const before = unit.stage.done;
    bakePxThisFrame += bake.bakeStage(unit, count);
    if (unit.stage.done > before) activeBakeLayer = unit.index;
    return unit.stage.done - before;
  }
  const liveFrame = {
    get profile() {
      return profile;
    },
    get frameDt() {
      return frameClock.frameDt;
    },
    get ambientMotionScale() {
      return ambientMotionScale();
    },
    get units() {
      return res?.units ?? [];
    },
    params,
    makeSnap,
    differs,
    supersedes,
    bakeStage
  };
  function warmPreview(unit, source = liveFrame, setup = setupUnit) {
    const snap = source.makeSnap(unit.index, source.params.quality, 0);
    const pixels2 = warmUpUnit(gl, unit, snap, setup);
    unit.snap = { ...snap, quality: "preview" };
    unit.fade = 1;
    unit.burstFade = false;
    fades.startStage(unit, true, source);
    return pixels2;
  }
  function previewUnit(unit) {
    bakePxThisFrame += warmPreview(unit);
    activeBakeLayer = unit.index;
  }
  function previewAll() {
    for (const unit of res.units) if (unit) previewUnit(unit);
    markPreviewReady();
  }
  function markPreviewReady() {
    ready = true;
    cold = false;
  }
  function outran(i, snap) {
    const layer = profile.layers[i];
    if (!layer || !isForwardWindow(layer)) return false;
    const period = layer.period;
    const behind = -phaseDelta(layerShift(i), snap.bakedPhase, 2 * Math.PI / period) * period * Math.sign(omega[i]);
    return behind > WINDOW_DRIFT_RAD;
  }
  function differs(unit, snap) {
    if (outran(unit.index, snap)) return true;
    if (snap.preset !== params.preset || snap.quality !== params.quality || snap.weather !== params.weather) return true;
    if (snap.seed !== params.seed || snap.resolvedArchetype !== resolvedArchetype()) return true;
    if (Math.abs(snap.coverage - params.coverage) > 0.02) return true;
    if (Math.abs(snap.base - effectiveCloudBase()) > 45) return true;
    return angleBetween(snap.sunW, sunW) > SUN_REBAKE_RAD || snap.refAltitude !== params.refAltitudeM || Math.abs(snap.atmosphere[2] - params.nightFactor) > 0.03 || Math.abs(snap.atmosphere[1] - params.overcast) > 0.02 || Math.abs(snap.atmosphere[0] - (params.haze + 2 * params.fogBoost)) > 0.02;
  }
  function supersedes(snap) {
    return snap.preset !== params.preset || snap.weather !== params.weather || snap.seed !== params.seed || snap.resolvedArchetype !== resolvedArchetype() || Math.abs(snap.coverage - params.coverage) > 0.05 || Math.abs(snap.base - effectiveCloudBase()) > 90 || angleBetween(snap.sunW, sunW) > 1.5 * SUN_REBAKE_RAD || Math.abs(snap.atmosphere[2] - params.nightFactor) > 0.06 || Math.abs(snap.atmosphere[1] - params.overcast) > 0.04 || Math.abs(snap.atmosphere[0] - (params.haze + 2 * params.fogBoost)) > 0.06;
  }
  const fades = createSkyFade(liveFrame);
  const ease = createSkyDisplayEase(TRANSITION_FADE);
  function targetDisplay() {
    const season = resolvedSeason();
    return {
      sunW: sunW.slice(),
      palette: currentPalette(),
      tint: season.tint,
      seasonNumId: season.numId,
      haze: params.haze,
      overcast: params.overcast,
      fogBoost: params.fogBoost,
      nightFactor: params.nightFactor,
      wetness: params.wetness,
      snowCover: effectiveSnowCover(),
      precipType: params.precipType,
      precipIntensity: params.precipIntensity,
      coverage: params.coverage,
      deckBoost: archetypeTraits(resolvedArchetype(), params.coverage, params.weather).deckBoost,
      visibilityKm: params.visibilityKm,
      starAmt: runtimeFrame && !todOverride ? runtimeFrame.starAmt : params.nightFactor
    };
  }
  const shownDisplay = () => ease.shown ?? targetDisplay();
  function checkBank(bank) {
    if (disposed || contextDirty || bank !== res && bank !== pendingTier || gl.isContextLost()) {
      throw new InitCancelled();
    }
  }
  function* previewBank(bank) {
    checkBank(bank);
    const source = { ...capture(bank.profile), frameDt: frameClock.frameDt };
    const setup = createSkyBakeSetup(gl, { res: bank, compFor });
    let pixels2 = 0, lastLayer = -1, ms = 0;
    const air = source.makeSnap(0, source.params.quality, 0);
    {
      const start = nowMs();
      withSkyBake(gl, bank, () => updateAtmosphere(gl, bank, air, bank !== res && ready));
      ms += nowMs() - start;
    }
    yield "sky preview atmosphere";
    for (const unit of bank.units) {
      if (!unit) continue;
      checkBank(bank);
      const start = nowMs();
      pixels2 += withSkyBake(gl, bank, () => warmPreview(unit, source, setup.setupUnit), { readFb: warmUpUpscales(unit) });
      ms += nowMs() - start;
      lastLayer = unit.index;
      yield "sky preview unit " + unit.index;
    }
    checkBank(bank);
    return { pixels: pixels2, lastLayer, ms };
  }
  function finishPreview(stats) {
    fades.reset();
    ease.reset();
    ease.step(targetDisplay(), 0, false, fades.sceneCount, true);
    markPreviewReady();
    activeBakeLayer = stats.lastLayer;
    bakePxThisFrame = stats.pixels;
    compositePxThisFrame = 0;
    bakeMs = stats.ms;
    recordStats();
  }
  function* previewSteps() {
    if (!res) throw new InitCancelled();
    ready = false;
    cold = true;
    updateWind();
    advanceClocks(frameClock.frameDelta(0, 0));
    finishPreview(yield* previewBank(res));
  }
  function* tierSteps(tier) {
    if (!res || disposed) return;
    const next = resolveSkyProfile(options.profile, tier, options.enabledLayers);
    discardTier();
    if (next.tier === profile.tier) return;
    const live = res;
    checkBank(live);
    const { bank, allocate } = createTierBank(gl, live, next);
    pendingTier = bank;
    try {
      for (const unit of live.units) {
        if (!unit) continue;
        checkBank(bank);
        allocate(unit.index, true);
        yield "sky tier targets " + unit.index;
      }
      bank.profile = allocatedProfile(next, bank);
      checkBank(live);
      const first = cold;
      if (first) finishPreview(yield* previewBank(bank));
      else withSkyBake(gl, bank, () => carryBank(live, bank), { readFb: true });
      res = bank;
      profile = bank.profile;
      pendingTier = null;
      updateWind();
      if (!first) fades.rebakeAll();
      deleteUnitTargets(gl, live.targets);
    } finally {
      if (pendingTier === bank) discardTier();
    }
  }
  function carryBank(live, bank) {
    for (const unit of live.units) {
      const next = unit && bank.units[unit.index];
      if (!next || carryUnit(gl, unit, next)) continue;
      const setup = createSkyBakeSetup(gl, { res: bank, compFor });
      warmPreview(next, { ...capture(bank.profile), frameDt: frameClock.frameDt }, setup.setupUnit);
    }
  }
  function setTier(tier) {
    if (disposed) return;
    const next = resolveSkyProfile(options.profile, tier, options.enabledLayers);
    discardTier();
    if (next.tier === profile.tier) return;
    if (res && !contextDirty && !gl.isContextLost()) {
      const saved = saveGL(gl);
      const retired = res.targets;
      try {
        gl.activeTexture(gl.TEXTURE0);
        const live = res;
        reallocateUnitTargets(gl, res, next, (bank) => {
          if (!cold) carryBank(live, bank);
        });
        dropDeletedTextureBindings(saved, new Set(retired.map((t) => t.tex)));
        for (const target of retired) {
          if (saved.drawFb === target.fbo) saved.drawFb = null;
          if (saved.readFb === target.fbo) saved.readFb = null;
        }
      } finally {
        restoreGL(gl, saved);
      }
    }
    profile = next;
    updateWind();
    if (cold) stepBake(0, Number.NaN);
    else fades.rebakeAll();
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
    const previewing = cold;
    if (!previewing) {
      fades.updateFades(dt);
      fades.scheduleChanges();
    }
    ease.step(
      targetDisplay(),
      dt,
      !previewing && fades.isBaking(),
      fades.sceneCount,
      previewing || fades.reducedMotion || !res.units.some(Boolean)
    );
    const lit = ease.lut, litHaze = lit.haze + 2 * lit.fogBoost;
    const atmosphereDirty = !matchesAtmosphere(res.air.view, lit.sunW[1], litHaze, lit.overcast, lit.nightFactor);
    const burstWork = !previewing && fades.hasBurstWork();
    const ambientWork = !previewing && fades.hasAmbientWork(dt);
    const hasWork = previewing || atmosphereDirty || burstWork || ambientWork;
    if (hasWork) {
      const readFb = previewing && res.units.some((unit) => !!unit && warmUpUpscales(unit));
      withSkyBake(gl, res, () => {
        if (atmosphereDirty) {
          updateAtmosphere(gl, res, {
            ...makeSnap(0, params.quality, 0),
            sunW: lit.sunW,
            atmosphere: [litHaze, lit.overcast, lit.nightFactor]
          }, false);
        }
        if (previewing) previewAll();
        else fades.runBakes(dt);
      }, { readFb });
    } else if (!previewing) {
      fades.runBakes(dt);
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
      return moonLighting(shownDisplay()).moonDir;
    },
    get moonColor() {
      return moonLighting(shownDisplay()).moonColor;
    },
    get shown() {
      return shownDisplay();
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
    get simTime() {
      return simTime;
    },
    get windVec() {
      return windVec;
    },
    get lightning() {
      return lightning;
    },
    get locCache() {
      return locCache;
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
  function moonLighting(d) {
    return computeMoonLighting(
      d?.sunW ?? sunW,
      (d?.palette ?? currentPalette()).sunColor,
      d?.nightFactor ?? params.nightFactor,
      d?.overcast ?? params.overcast,
      d?.fogBoost ?? params.fogBoost
    );
  }
  function getEnvironmentState() {
    const state = targetEnvironment();
    if (!ease.active) return state;
    const d = ease.shown, pal = d.palette;
    return {
      ...state,
      ...moonLighting(d),
      sunDir: d.sunW.slice(),
      sunColor: pal.sunColor.slice(),
      mid: pal.mid.slice(),
      sunGlow: pal.sunGlow.slice(),
      starAmt: d.starAmt,
      ambientColor: pal.ambientSky.slice(),
      fogColor: pal.hazeColor.slice(),
      fogDensity: pal.fogDensity,
      zenith: pal.zenith.slice(),
      horizon: pal.horizon.slice(),
      haze: d.haze,
      exposure: pal.exposure,
      coverage: d.coverage,
      wetness: d.wetness,
      snowCover: d.snowCover,
      rainIntensity: d.precipType === 1 ? d.precipIntensity : 0,
      precipType: d.precipType,
      precipIntensity: d.precipIntensity,
      overcast: d.overcast,
      fogBoost: d.fogBoost,
      nightFactor: d.nightFactor,
      visibilityKm: d.visibilityKm,
      seasonTint: d.tint.slice()
    };
  }
  function isTransitioning() {
    return !disposed && (cold || fades.isTransitioning() || ease.active || styleWeights.some((weight, i) => Math.abs(weight - targetStyleWeights[i]) > 1e-4));
  }
  function targetEnvironment() {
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
    const warming = cold || !!res && res.units.some((u) => u?.stage?.burst);
    return {
      layerTextures: [0, 1, 2, 3].map((i) => displayTexture(i)),
      shadowTexture: displayTexture(SHADOW_UNIT),
      layerShifts: [0, 1, 2, 3].map(layerShift),
      banks: res?.units.map((u) => u && {
        fade: u.fade,
        previous: u.A.snapshot?.bakedPhase,
        current: u.B.snapshot?.bakedPhase,
        timestamp: u.B.snapshot?.timestamp
      }),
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
    previewSteps,
    tierSteps,
    setTier,
    setReducedMotion: fades.setReducedMotion,
    setAmbientPaused(paused) {
      fades.setAmbientPaused(paused);
    },
    setParams,
    applyWeatherState,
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
    getEnvironmentFrame: getEnvironmentState,
    getProfile: () => res?.profile ?? profile,
    isTransitioning,
    getSunDirection,
    getPaletteColors,
    getDebugInfo,
    dispose
  };
}

// src/companion-stage/window-geometry.ts
var focalLength = 1.2;
var horizon = 0.46;
var isFixedWindowMode = (m) => m === "scene-front" || m === "menu-slot" || m === "menu-full";
var toWindowMode = (m) => isFixedWindowMode(m) ? m : "bottom";
var PANORAMA_ASPECT = 1.25;
function frameHeight(width, height, fixed) {
  return fixed && width > 0 && height > 0 && width / height < PANORAMA_ASPECT ? width / PANORAMA_ASPECT : height;
}
function projection2(width, height, apertureWidth, apertureHeight, distance) {
  const scale = 2 * focalLength * apertureHeight;
  return [scale / width, scale / height, apertureWidth / width - 1, 2 * (horizon * apertureHeight + distance) / height - 1];
}
function scrollElevation(scrollHeight, clientHeight, scrollTop, apertureHeight, fullScroll, out = { distance: 0, offset: 0, elevation: 0 }) {
  const maxScroll = Math.max(0, scrollHeight - clientHeight);
  if (fullScroll) {
    const distance = Math.max(0, maxScroll - Math.min(maxScroll, Math.max(0, scrollTop)));
    out.distance = distance;
    out.offset = 0;
    out.elevation = maxScroll > 0 ? Math.min(1, Math.max(0, distance / maxScroll)) : 0;
  } else {
    const distance = Math.max(0, maxScroll - scrollTop);
    out.distance = distance;
    out.offset = distance;
    out.elevation = apertureHeight > 0 ? Math.min(1, distance / apertureHeight) : 0;
  }
  return out;
}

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
function skyProfileKey(preset) {
  return preset === "earth" ? null : preset === "cloud" ? "cirrus" : "ground";
}
var precipitationActive = (e) => !!e && e.precipEnabled && e.precipType > 0 && e.precipIntensity > 0.01;
function stageLighting(e) {
  const flip = (v) => [v[0], v[1], -v[2]];
  return {
    sunDir: flip(e.sunDir),
    moonDir: flip(e.moonDir),
    keyDir: flip(e.keyDir),
    sunElDeg: Math.asin(e.sunDir[1]) * 180 / Math.PI,
    sunCol: e.sunColor,
    moonCol: e.moonColor,
    keyCol: e.keyCol,
    zen: e.zenith,
    hor: e.horizon,
    glow: e.sunGlow,
    amb: e.ambientColor,
    stars: e.starAmt,
    night: e.nightFactor,
    mist: e.fogBoost + Math.max(0, e.haze - 0.85)
  };
}
function createStageSky(gl) {
  let sky2 = null;
  let profileKey = null;
  let qualityProfile = null;
  let payload = null;
  let runtime;
  let previousTime, ambientPaused = false;
  function restoreState() {
    sky2?.applyWeatherState(payload);
    sky2?.setRuntimeBlend(runtime);
    sky2?.setAmbientPaused(ambientPaused);
  }
  function selectProfile(spec) {
    const next = spec?.layers ?? null, profile = spec?.profile ?? null;
    if (next === profileKey && profile === qualityProfile) return sky2;
    sky2?.dispose();
    sky2 = null;
    profileKey = null;
    qualityProfile = null;
    previousTime = void 0;
    if (spec) {
      sky2 = createSkyBase(gl, {
        profile: spec.profile,
        enabledLayers: next === "cirrus" ? ABOVE_CLOUD_SEA_ENABLED_LAYERS : GROUND_ENABLED_LAYERS
      });
      profileKey = next;
      qualityProfile = profile;
      restoreState();
    }
    return sky2;
  }
  return {
    selectProfile,
    setPreset(preset) {
      const next = skyProfileKey(preset);
      selectProfile(next ? { profile: "rail-compact", layers: next } : null);
    },
    applyWeatherState(next) {
      payload = next === null ? null : { ...next };
      restoreState();
    },
    setRuntimeBlend(next) {
      runtime = next;
      sky2?.setRuntimeBlend(next);
    },
    setAmbientPaused(paused) {
      ambientPaused = !!paused;
      sky2?.setAmbientPaused(ambientPaused);
    },
    update(time) {
      if (!sky2) return null;
      const dt = previousTime === void 0 ? 0 : Math.min(0.2, Math.max(0, time - previousTime));
      previousTime = time;
      sky2.stepBake(dt, time);
      return sky2.getEnvironmentFrame();
    },
    bind(program) {
      sky2?.bindSamplers(gl, program, 0);
    },
    getProfileKey: () => profileKey,
    getPrecipCount: () => sky2?.getProfile().precipCount ?? 0,
    /** Bounded work only: a requested sky is baking or crossfading. */
    isTransitioning: () => !!sky2 && sky2.isTransitioning(),
    needsActiveCadence: () => !!sky2 && (sky2.isTransitioning() || profileKey === "ground" && precipitationActive(sky2.getEnvironmentFrame())),
    dispose() {
      sky2?.dispose();
      sky2 = null;
      profileKey = null;
      qualityProfile = null;
      previousTime = void 0;
    }
  };
}
var STAGE_WEATHER_UNIFORMS = `
uniform vec4 uStageFog;
uniform vec4 uWeatherEnv;
uniform vec4 uAtmosphereExt;
uniform vec4 uSeasonTint;
`;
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

// src/companion-stage/palette.ts
var NIGHT = [[0.01, 0.014, 0.035], [0.03, 0.04, 0.08], [0.02, 0.03, 0.06], [0.03, 0.04, 0.07], 1];
var KEYS = [
  [0, ...NIGHT],
  [4.8, ...NIGHT],
  [5.9, [0.05, 0.05, 0.12], [0.35, 0.2, 0.22], [0.6, 0.3, 0.25], [0.12, 0.09, 0.12], 0.5],
  [6.8, [0.15, 0.2, 0.38], [0.85, 0.55, 0.45], [1, 0.55, 0.35], [0.3, 0.25, 0.28], 0],
  [8.5, [0.1, 0.3, 0.65], [0.55, 0.7, 0.85], [0.5, 0.45, 0.35], [0.45, 0.5, 0.6], 0],
  [12.5, [0.06, 0.28, 0.7], [0.5, 0.72, 0.92], [0.4, 0.4, 0.35], [0.55, 0.62, 0.75], 0],
  [16.5, [0.08, 0.25, 0.6], [0.6, 0.65, 0.75], [0.7, 0.5, 0.3], [0.5, 0.5, 0.55], 0],
  [18, [0.12, 0.15, 0.35], [1, 0.55, 0.25], [1.3, 0.6, 0.2], [0.4, 0.3, 0.25], 0],
  [18.7, [0.08, 0.07, 0.2], [0.75, 0.3, 0.18], [1, 0.35, 0.12], [0.22, 0.15, 0.17], 0.1],
  [19.6, [0.03, 0.04, 0.11], [0.18, 0.12, 0.2], [0.25, 0.12, 0.15], [0.08, 0.07, 0.12], 0.6],
  [20.6, ...NIGHT],
  [24, ...NIGHT]
];
var DEG4 = Math.PI / 180;
function lerp3(a, b, t) {
  return [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t, a[2] + (b[2] - a[2]) * t];
}
function scale3(a, k) {
  return [a[0] * k, a[1] * k, a[2] * k];
}
function smooth01(x) {
  x = Math.min(1, Math.max(0, x));
  return x * x * (3 - 2 * x);
}
function dir(az, el) {
  return [Math.sin(az) * Math.cos(el), Math.sin(el), Math.cos(az) * Math.cos(el)];
}
function norm3(v) {
  var l = Math.hypot(v[0], v[1], v[2]) || 1;
  return [v[0] / l, v[1] / l, v[2] / l];
}
function palette(h) {
  h = (h % 24 + 24) % 24;
  var i = 0;
  while (i < KEYS.length - 2 && KEYS[i + 1][0] <= h) i++;
  var A = KEYS[i], B = KEYS[i + 1], t = smooth01((h - A[0]) / (B[0] - A[0] || 1));
  var df = (h - 6.1) / 12.6;
  var sunElDeg = Math.sin(Math.PI * df) * 62;
  var sunDir = dir(0.55 * (df - 0.5), sunElDeg * DEG4);
  var sunVis = smooth01((sunElDeg + 2) / 5);
  var low = smooth01((sunElDeg - 2) / 22);
  var sunCol = scale3(lerp3([1.6, 0.62, 0.26], [1.45, 1.38, 1.22], low), sunVis);
  var mf = ((h - 18.5) % 24 + 24) % 24 / 12;
  var moonElDeg = Math.sin(Math.PI * mf) * 20;
  var moonDir = dir(0.45 * (0.5 - mf), moonElDeg * DEG4);
  var moonVis = smooth01((moonElDeg + 1) / 4) * (1 - smooth01((sunElDeg + 4) / 6));
  var moonCol = scale3([0.36, 0.42, 0.55], moonVis);
  var w = sunVis;
  var keyDir = norm3([sunDir[0] * w + moonDir[0] * (1 - w), Math.max(0.06, sunDir[1] * w + moonDir[1] * (1 - w)), sunDir[2] * w + moonDir[2] * (1 - w)]);
  var keyCol = [sunCol[0] + moonCol[0] * 0.9, sunCol[1] + moonCol[1] * 0.9, sunCol[2] + moonCol[2] * 0.9];
  var mist = Math.exp(-Math.pow((h - 6.5) / 1.1, 2));
  return {
    zen: lerp3(A[1], B[1], t),
    hor: lerp3(A[2], B[2], t),
    glow: lerp3(A[3], B[3], t),
    amb: lerp3(A[4], B[4], t),
    stars: A[5] + (B[5] - A[5]) * t,
    night: 1 - smooth01((sunElDeg + 8) / 12),
    mist,
    sunDir,
    sunCol,
    sunElDeg,
    moonDir,
    moonCol,
    keyDir,
    keyCol
  };
}

// src/companion-stage/sky-precip.ts
var PRECIP_VERT = GL3_COMMON_HEADER + `
uniform vec4 uPrecip;
uniform vec2 uWind;
uniform vec3 uCam;
uniform vec3 uLens; // tilt, near, far
out vec2 vUv;
out float vAlpha;
void main() {
  vec2 corners[6] = vec2[6](vec2(-1,-1), vec2(1,-1), vec2(1,1),
    vec2(-1,-1), vec2(1,1), vec2(-1,1));
  vec2 q = corners[gl_VertexID];
  float seed = float(gl_InstanceID) + 1.0;
  // additive recurrence: the shared cell hash repeats every 50 integer seeds
  vec3 r3 = fract(seed * vec3(0.8191725, 0.6710436, 0.5497005));
  float a = r3.x, b = r3.y;
  float z = 1.5 + 40.0 * r3.z;
  bool snow = uPrecip.x > 1.5;
  float speed = snow ? 1.6 : 19.0;
  float fall = uTime * speed;
  vec3 pos = uCam + vec3((a - 0.5) * 35.0, mod(b * 24.0 - fall, 24.0) - 8.0, z);
  pos.x += sin(uTime * 0.6 + seed) * (snow ? 0.35 : 0.02);
  pos.xz += uWind * mod(b * 3.0 + uTime, 3.0) * 0.10;
  float radius = snow ? 0.025 + 0.018 * a : 0.009;
  vec3 side = vec3(radius, 0.0, 0.0);
  vec3 along = snow ? vec3(0.0, radius, 0.0) : vec3(-uWind.x * 0.003, 0.21, -uWind.y * 0.003);
  pos += side * q.x + along * q.y;
  gl_Position = projectWin(pos, uCam, uLens.x, uLens.y, uLens.z);
  vUv = q;
  vAlpha = uPrecip.y * (1.0 - ss(24.0, 42.0, z)) * (snow ? 0.8 : 0.48);
}
`;
var PRECIP_FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + `
uniform vec4 uPrecip; // type, intensity, lightning, night
in vec2 vUv;
in float vAlpha;
out vec4 outColor;
void main() {
  float shape = uPrecip.x > 1.5 ? 1.0 - ss(0.25, 1.0, length(vUv))
    : (1.0 - ss(0.2, 1.0, abs(vUv.x))) * (1.0 - abs(vUv.y) * 0.5);
  float alpha = shape * vAlpha;
  if (alpha < 0.005) discard;
  vec3 light = uAmb * 0.65 + uKeyCol * 0.4
    + mix(vec3(0.16), vec3(0.04, 0.06, 0.11), uPrecip.w) + uPrecip.z * vec3(0.6, 0.7, 1.0);
  outColor = vec4(finish(light).rgb, alpha);
}
`;
function createStagePrecip(gl) {
  const p = makeProgram(gl, PRECIP_VERT, PRECIP_FRAG, "left-precip");
  const vao = gl.createVertexArray();
  if (!vao) {
    gl.deleteProgram(p.program);
    throw new Error("Stage precipitation allocation failed");
  }
  const names = ["uRes", "uDpr", "uTime", "uWin", "uProjection", "uPrecip", "uWind", "uCam", "uLens", "uAmb", "uKeyCol"];
  const u = Object.fromEntries(names.map((name) => [name, gl.getUniformLocation(p.program, name)]));
  return {
    render(frame, e, count, depth, camera, lens) {
      if (!precipitationActive(e)) return;
      if (depth) gl.enable(gl.DEPTH_TEST);
      else gl.disable(gl.DEPTH_TEST);
      gl.depthFunc(gl.LEQUAL);
      gl.depthMask(false);
      gl.disable(gl.CULL_FACE);
      gl.enable(gl.BLEND);
      gl.blendFunc(gl.SRC_ALPHA, gl.ONE_MINUS_SRC_ALPHA);
      gl.useProgram(p.program);
      gl.bindVertexArray(vao);
      gl.uniform2f(u.uRes, frame.w, frame.h);
      gl.uniform1f(u.uDpr, frame.dpr);
      gl.uniform1f(u.uTime, frame.time);
      gl.uniform4f(u.uWin, ...frame.win);
      gl.uniform4f(u.uProjection, ...frame.projection);
      gl.uniform4f(u.uPrecip, e.precipType, e.precipIntensity, e.lightning, e.nightFactor);
      gl.uniform2f(u.uWind, e.windVec[0], -e.windVec[1]);
      gl.uniform3f(u.uCam, ...camera);
      gl.uniform3f(u.uLens, ...lens);
      gl.uniform3f(u.uAmb, ...e.ambientColor);
      gl.uniform3f(u.uKeyCol, ...e.keyCol);
      gl.drawArraysInstanced(gl.TRIANGLES, 0, 6, count);
      gl.disable(gl.BLEND);
      gl.depthMask(true);
    },
    dispose() {
      gl.deleteVertexArray(vao);
      gl.deleteProgram(p.program);
    }
  };
}

// src/companion-stage/geometry.ts
function mulberry322(seed) {
  var a = seed >>> 0;
  return function() {
    a = a + 1831565813 >>> 0;
    var t = Math.imul(a ^ a >>> 15, 1 | a);
    t = t + Math.imul(t ^ t >>> 7, 61 | t) ^ t;
    return ((t ^ t >>> 14) >>> 0) / 4294967296;
  };
}
function buildGrassBladeMesh() {
  var verts = new Float32Array([
    -1,
    0,
    0,
    1,
    0,
    0,
    -0.86,
    0.34,
    0.25,
    0.86,
    0.34,
    0.25,
    -0.46,
    0.68,
    0.4,
    0.46,
    0.68,
    0.4,
    0,
    1,
    0.2
  ]);
  var idx = new Uint16Array([
    0,
    1,
    2,
    1,
    3,
    2,
    2,
    3,
    4,
    3,
    5,
    4,
    4,
    5,
    6
  ]);
  return { verts, idx, triCount: 5 };
}
function buildFlowerMesh() {
  var verts = [0, 0.06, 0];
  var idx = [];
  var petals = 5;
  for (var i = 0; i < petals; i++) {
    var a0 = i / petals * Math.PI * 2;
    var a1 = (i + 0.5) / petals * Math.PI * 2;
    var a2 = (i + 1) / petals * Math.PI * 2;
    var b = verts.length / 3;
    verts.push(Math.cos(a0) * 0.45, 0.14, Math.sin(a0) * 0.45);
    verts.push(Math.cos(a1) * 1, 0.28, Math.sin(a1) * 1);
    verts.push(Math.cos(a2) * 0.45, 0.14, Math.sin(a2) * 0.45);
    idx.push(0, b, b + 1, 0, b + 1, b + 2);
  }
  return { verts: new Float32Array(verts), idx: new Uint16Array(idx), triCount: petals * 2 };
}
var MEADOW_CAMERA = { eye: 0.82, climb: 1.3, tilt: 0.09, pitch: 0.07, far: 400 };
var MEADOW_VALLEY = { drop: 12, rise: 7e-4 };
var MEADOW_LANE = { x: -29, z: 85, bend: 0.0936, twist: -1248e-6 };
var MEADOW_FOLDS = [
  [37, 0.34, 0.05, 0.4],
  [43, -0.22, 0.06, 2.3],
  [51, 0.3, 0.05, 4.4],
  [60, -0.16, 0.045, 1.2],
  [92, 0.42, 0.06, 3.3],
  [118, 0.3, 0.05, 5.2],
  [143, -0.2, 0.045, 0.9]
];
function foldAt(j, th) {
  var k = MEADOW_FOLDS[j];
  return k[0] * (1 + k[1] * th + k[2] * Math.sin(4.2 * th + k[3]));
}
function laneAt(z) {
  var d = z - MEADOW_LANE.z;
  return MEADOW_LANE.x + d * d * (MEADOW_LANE.bend + MEADOW_LANE.twist * d);
}
function buildCypressMesh() {
  var rings = [0, 0.09, 0.21, 0.34, 0.47, 0.6, 0.73, 0.86];
  var sides = 6, verts = [], idx = [];
  for (var r = 0; r < rings.length; r++) {
    for (var s = 0; s < sides; s++) {
      var a = (s + 0.5 * (r % 2)) / sides * Math.PI * 2;
      verts.push(Math.cos(a), rings[r], Math.sin(a));
    }
  }
  var tip = verts.length / 3;
  verts.push(0, 1, 0);
  for (var b = 0; b < rings.length; b++) {
    for (var k = 0; k < sides; k++) {
      var p = b * sides + k, q = b * sides + (k + 1) % sides;
      if (b === rings.length - 1) idx.push(p, q, tip);
      else idx.push(p, q, p + sides, q, q + sides, p + sides);
    }
  }
  return { verts: new Float32Array(verts), idx: new Uint16Array(idx), triCount: idx.length / 3 };
}
function generateMeadowInstances() {
  var rnd = mulberry322(2611301);
  var GRASS_N = 5760;
  var gPos = new Float32Array(GRASS_N * 4);
  var gVar = new Float32Array(GRASS_N * 4);
  for (var i = 0; i < GRASS_N; i++) {
    var u = (i + rnd()) / GRASS_N;
    var z = 0.75 + 13.25 * Math.pow(u, 1.5);
    var spread = z * 0.82 + 0.9;
    gPos[i * 4 + 0] = (rnd() * 2 - 1) * spread;
    gPos[i * 4 + 1] = z;
    gPos[i * 4 + 2] = 0.15 + 0.26 * Math.pow(rnd(), 0.75);
    gPos[i * 4 + 3] = 0.012 + 0.012 * rnd();
    gVar[i * 4 + 0] = rnd() * Math.PI * 2;
    gVar[i * 4 + 1] = 0.08 + 0.32 * rnd();
    gVar[i * 4 + 2] = rnd();
    gVar[i * 4 + 3] = rnd();
  }
  var FLOWER_N = 200;
  var fPos = new Float32Array(FLOWER_N * 4);
  var fVar = new Float32Array(FLOWER_N * 4);
  for (var j = 0; j < FLOWER_N; j++) {
    var zf = 1.5 + 8 * Math.pow(rnd(), 1.2);
    fPos[j * 4 + 0] = (rnd() * 2 - 1) * (zf * 0.72 + 0.5);
    fPos[j * 4 + 1] = zf;
    fPos[j * 4 + 2] = 0.2 + 0.18 * rnd();
    fPos[j * 4 + 3] = 0.013 + 0.01 * rnd();
    fVar[j * 4 + 0] = rnd() * Math.PI * 2;
    fVar[j * 4 + 1] = rnd();
    fVar[j * 4 + 2] = rnd();
  }
  var pos = [], vari = [];
  function tree(x, z2, h3, r, shrub) {
    pos.push(x, z2, h3, r);
    vari.push(rnd(), (rnd() - 0.5) * 0.05, shrub, 0);
  }
  var walked = 0, next = 0.8, grove = 3;
  for (var lz = 58; lz < 154; lz += 0.1) {
    var x0 = laneAt(lz), x1 = laneAt(lz + 0.1), dx = x1 - x0, len = Math.hypot(dx, 0.1);
    walked += len;
    if (walked < next) continue;
    var nx = -0.1 / len, nz = dx / len;
    var turn = lz > 72 && lz < 102, off = 2.9 + 0.8 * rnd();
    var h = 4.4 + 5 * rnd();
    tree(x0 + nx * off, lz + nz * off, h, 0.6 + 0.045 * h * (0.6 + 0.8 * rnd()), 0);
    if (turn || rnd() < 0.35) {
      var h2 = 4 + 4.6 * rnd(), off2 = 2.9 + 0.8 * rnd();
      tree(x0 - nx * off2, lz - nz * off2, h2, 0.58 + 0.045 * h2 * (0.6 + 0.8 * rnd()), 0);
    }
    for (var u = 0; u < 2; u++) {
      var side = off + 0.5 + 1.3 * rnd(), jog = (rnd() - 0.5) * 2.6;
      tree(x0 + nx * side - nz * jog, lz + nz * side + nx * jog, 0.9 + 1.5 * rnd(), 0.6 + 0.6 * rnd(), 1);
    }
    grove--;
    next = walked + (grove > 0 ? 2.1 + 1.2 * rnd() : 5 + 2.2 * rnd());
    if (grove <= 0) grove = 2 + Math.floor(3 * rnd());
  }
  var hedges = [[1, -0.62, -0.1, 46], [2, 0.08, 0.62, 50], [3, -0.6, -0.28, 18]];
  for (var m = 0; m < hedges.length; m++) {
    var hedge = hedges[m], n = hedge[3], swell = rnd() * 6;
    for (var e = 0; e < n; e++) {
      var t = (e + 1.6 * rnd() - 0.3) / n, th = hedge[1] + (hedge[2] - hedge[1]) * t;
      var front = e % 3 === 0, body = (0.3 + 0.7 * Math.sin(Math.PI * Math.min(1, Math.max(0, t)))) * (0.62 + 0.38 * Math.sin(17 * t + swell)) * (0.45 + 0.55 * rnd());
      var sz = foldAt(hedge[0], th) * (front ? 1.004 : 1.018 + 0.03 * rnd());
      tree(th * sz, sz, (front ? 0.7 : 1) + (front ? 0.8 : 2.4) * body, 0.55 + 0.8 * body + 0.3 * rnd(), 1);
    }
  }
  var MOTE_N = 90;
  var mPos = new Float32Array(MOTE_N * 4);
  var mVar = new Float32Array(MOTE_N * 4);
  for (var k = 0; k < MOTE_N; k++) {
    var zm = 1.8 + 14 * rnd();
    mPos[k * 4 + 0] = (rnd() * 2 - 1) * (zm * 0.65);
    mPos[k * 4 + 1] = -0.3 + 2.4 * rnd() - 0.12 * zm;
    mPos[k * 4 + 2] = zm;
    mPos[k * 4 + 3] = 0.024 + 0.028 * rnd();
    mVar[k * 4 + 0] = rnd();
    mVar[k * 4 + 1] = 0.4 + 0.8 * rnd();
    mVar[k * 4 + 2] = 0.25 + 0.45 * rnd();
    mVar[k * 4 + 3] = rnd();
  }
  return {
    grassN: GRASS_N,
    gPos,
    gVar,
    flowerN: FLOWER_N,
    fPos,
    fVar,
    moteN: MOTE_N,
    mPos,
    mVar,
    treeN: pos.length / 4,
    tPos: new Float32Array(pos),
    tVar: new Float32Array(vari)
  };
}
function generateEarthOrbitInstances() {
  var rnd = mulberry322(2611305);
  var N2 = 140;
  var pos = new Float32Array(N2 * 4);
  var v = new Float32Array(N2 * 4);
  for (var i = 0; i < N2; i++) {
    var z = 18 + rnd() * 60;
    pos[i * 4 + 0] = (rnd() * 2 - 1) * (z * 0.65);
    pos[i * 4 + 1] = 1.2 + rnd() * (z * 0.48);
    pos[i * 4 + 2] = z;
    pos[i * 4 + 3] = 0.06 + rnd() * 0.14;
    v[i * 4 + 0] = rnd();
    v[i * 4 + 1] = 0.15 + rnd() * 0.35;
    v[i * 4 + 2] = rnd();
    v[i * 4 + 3] = 0;
  }
  return { count: N2, pos, v };
}

// src/companion-stage/geometry-forest.ts
var FOREST_CAMERA = { eye: 1.7, climb: 3.2, tilt: 0.05, pitch: 0.15, near: 0.18, far: 260, floor: 27.5 };
var FOREST_TRAIL = { lean: 0.015, swing: 0.11, turns: 2.5, phase: 1.9 };
function trailX(z) {
  return z * (FOREST_TRAIL.lean + FOREST_TRAIL.swing * Math.sin(FOREST_TRAIL.turns * Math.log(z) + FOREST_TRAIL.phase));
}
var FOREST_STANDS = [[27.5, 5.6], [35, 6.2], [46, 7], [62, 7.8], [86, 9.2], [124, 11.5]];
function sheet(rows, columns) {
  const verts = rows.flatMap((y) => columns.flatMap((x) => [x, y])), idx = [], n = columns.length;
  for (let r = 0; r + 1 < rows.length; r++) for (let c = 0; c + 1 < n; c++) {
    const p = r * n + c, q = p + n;
    idx.push(p, p + 1, q, p + 1, q + 1, q);
  }
  return { verts: new Float32Array(verts), idx: new Uint16Array(idx), triCount: idx.length / 3 };
}
var steps = (n, lo = 0, hi = 1) => Array.from({ length: n + 1 }, (_, i) => lo + (hi - lo) * i / n);
var buildFloorMesh = () => sheet(steps(10), steps(28, -1));
var buildBarkMesh = () => sheet([0, 0.1, 0.18, 0.26, 0.35, 0.45, 0.57, 0.7, 0.84, 1], steps(14, -1));
var buildFrondMesh = () => sheet(steps(6), [-1, 0, 1]);
function generateForestInstances() {
  const rnd = mulberry322(2612236);
  const solids = [];
  const fronds = [];
  const stems = [];
  const GOLDEN = 2.399963;
  function frond(x, y, z, length, yaw, rise, droop, kind, width, light, phase) {
    const mx = x + 0.55 * length * Math.sin(yaw), mz = z + 0.55 * length * Math.cos(yaw);
    fronds.push({ depth: Math.hypot(mx, mz), at: [x, y, z, length], shape: [yaw, rise, droop, rnd()], look: [kind, width, light, phase] });
  }
  function tree(x, z, height, radius, reach, skirt, every = 0.62) {
    const seed = rnd(), phase = rnd(), lean = (rnd() - 0.5) * 0.025 * height;
    stems.push([x, z, radius]);
    solids.push({ at: [x, z, height, radius], look: [seed, lean, 0, 0.55 + 0.45 * rnd()] });
    const top = Math.min(height, 1.28 * Math.hypot(x, z) + 3.5);
    let yaw = rnd() * 6.28, y = skirt;
    while (y < top) {
      const up = (y - skirt) / (height - skirt);
      const crown = reach * (0.66 + 0.34 * Math.min(1, up * 5)) * Math.pow(1 - up, 0.5);
      const taper = radius * (1 - 0.7 * y / height);
      for (let k = 0; k < 4; k++) {
        yaw += GOLDEN + (rnd() - 0.5) * 0.7;
        const length = crown * (0.58 + 0.5 * rnd()), bx = x + lean * (y / height) ** 2 + 0.7 * taper * Math.sin(yaw), bz = z + 0.7 * taper * Math.cos(yaw);
        if (length < 0.4 || Math.abs(bx + 0.6 * length * Math.sin(yaw)) > 0.8 * bz + 0.5 * length) continue;
        frond(
          bx,
          y + (rnd() - 0.5) * 0.8,
          bz,
          length,
          yaw,
          0.04 + 0.16 * rnd() + 0.22 * up,
          0.4 + 0.3 * rnd(),
          0,
          0.36 + 0.14 * rnd(),
          0.35 + 0.65 * Math.min(1, up * 1.6),
          phase
        );
      }
      y += (every + 0.04 * z) * (0.75 + 0.5 * rnd());
    }
  }
  function rock(x, z, height, radius, seed) {
    solids.push({ at: [x, z, height, radius], look: [seed, 0, 1, 1] });
  }
  tree(-2.95, 6.7, 46, 0.82, 2.35, 5.7, 0.16);
  tree(4.05, 7.9, 50, 0.98, 2.7, 6.4, 0.18);
  tree(-3.55, 12.8, 44, 0.7, 3, 7.2, 0.24);
  tree(3.75, 15.2, 47, 0.8, 3.4, 8, 0.3);
  tree(-2.35, 20.5, 45, 0.66, 4.3, 9.4);
  tree(-7.9, 9.8, 48, 0.92, 3.9, 6.8);
  tree(9.1, 10.6, 46, 0.86, 3.8, 7.4);
  for (let tries = 0, n = 0; n < 15 && tries < 4e3; tries++) {
    const z = 14 + 12 * Math.pow((n + rnd()) / 15, 0.8), x = (2 * rnd() - 1) * (z * 0.8 + 1);
    if (Math.abs(x - trailX(z)) < 1.7 + 0.035 * z) continue;
    if (stems.some((s) => Math.hypot(s[0] - x, s[1] - z) < 2.5 + 0.03 * z)) continue;
    tree(x, z, 34 + 16 * rnd(), 0.4 + 0.38 * rnd(), 3.4 + 1.5 * rnd(), 8 + 4 * rnd());
    n++;
  }
  const young = [[-5.6, 13.6, 4.8], [6.6, 15, 5.6], [-6.9, 19.5, 6.6], [9.5, 19, 6.2]];
  for (const [x, z, h] of young) tree(x, z, h, 0.07, 1.5, 0.5, 0.05);
  const rocks = [
    [-1.75, 5.6, 0.8, 0.72],
    [2.35, 6, 1.15, 0.96],
    [-1.15, 8.9, 0.42, 0.5],
    [2.9, 10.4, 0.92, 1.02],
    [-2.3, 11, 0.9, 0.98],
    [2.05, 17, 1.05, 1.15],
    [-4.7, 8.2, 1.05, 0.95],
    [6.3, 9, 0.9, 1.25],
    [-1.6, 16, 0.62, 0.9],
    [-8.2, 13.5, 1.3, 1.3],
    [8.8, 14, 0.95, 1.4],
    [-1.9, 23.5, 1.15, 1.2]
  ];
  for (const [x, z, h, r] of rocks) rock(x, z, h, r, rnd());
  const stones = [
    [-1.08, 6.2, 0.17, 0.23],
    [1.6, 5.5, 0.22, 0.29],
    [2.05, 9.6, 0.26, 0.34],
    [-1.5, 10.1, 0.34, 0.38],
    [-3.35, 10.4, 0.28, 0.42],
    [-0.05, 16.8, 0.36, 0.42],
    [-2.75, 15.3, 0.4, 0.5],
    [3.3, 17.4, 0.44, 0.55]
  ];
  stones.forEach(([x, z, h, r], i) => rock(x, z, h, r, (0.41 + 0.618 * i) % 1));
  function fern(x, z, size) {
    const phase = rnd(), blades = z < 8 ? 10 : z < 12 ? 8 : 6;
    let yaw = rnd() * 6.28;
    for (let k = 0; k < blades; k++) {
      yaw += 6.283 / blades + (rnd() - 0.5) * 0.35;
      const length = size * (0.72 + 0.42 * rnd());
      frond(x + 0.05 * Math.sin(yaw), 0, z + 0.05 * Math.cos(yaw), length, yaw, 1.15 + 0.55 * rnd(), 0.95 + 0.45 * rnd(), 1, 0.15 + 0.03 * rnd(), 0.55 + 0.45 * rnd(), phase);
    }
  }
  const front = [[-1.3, 3.7, 0.8], [1.5, 3.6, 0.9], [-1.95, 4, 1.05], [2.25, 4.3, 1.1], [-0.95, 4.5, 0.62], [1.15, 5, 0.66]];
  for (const [x, z, s] of front) fern(x, z, s);
  for (const [x, z, r] of [...stems]) if (r > 0.3 && Math.abs(x) < 0.76 * z + 0.6) for (const side of [-1, 0.15, 1]) {
    if (rnd() < 0.8) fern(x + side * r * (1.15 + 0.4 * rnd()), z - r * (1.75 - 0.8 * Math.abs(side)), 0.55 + 0.4 * rnd());
  }
  for (let n = 0, tries = 0; n < 40 && tries < 4e3; tries++) {
    const z = 4.4 + 14 * Math.pow((n + rnd()) / 40, 1.2), x = (2 * rnd() - 1) * (z * 0.76 + 0.6);
    if (Math.abs(x - trailX(z)) < 0.95 + 0.02 * z) continue;
    if (stems.some((s) => Math.hypot(s[0] - x, s[1] - z) < s[2] * 1.5 + 0.15)) continue;
    fern(x, z, 0.68 + 0.5 * rnd());
    n++;
  }
  fronds.sort((a, b) => b.depth - a.depth);
  solids.sort((a, b) => a.at[1] - b.at[1]);
  const MOTE_N = 84;
  const mPos = new Float32Array(MOTE_N * 4), mVar = new Float32Array(MOTE_N * 4);
  for (let m = 0; m < MOTE_N; m++) {
    const z = 3.2 + 15 * Math.pow(rnd(), 1.2);
    mPos.set([(rnd() * 2 - 1) * (z * 0.5 + 0.5), 0.25 + 2.3 * Math.pow(rnd(), 1.6), z, 0.6 + 0.6 * rnd()], m * 4);
    mVar.set([rnd(), rnd(), rnd(), rnd()], m * 4);
  }
  return {
    trunkN: solids.length,
    tPos: new Float32Array(solids.flatMap((t) => t.at)),
    tVar: new Float32Array(solids.flatMap((t) => t.look)),
    frondN: fronds.length,
    fPos: new Float32Array(fronds.flatMap((f3) => f3.at)),
    fShape: new Float32Array(fronds.flatMap((f3) => f3.shape)),
    fLook: new Float32Array(fronds.flatMap((f3) => f3.look)),
    moteN: MOTE_N,
    mPos,
    mVar
  };
}

// src/companion-stage/shader-cloud.ts
var DECK_STEPS = 32;
var PEAK_STEPS = 20;
var DECK_SUM = 2.46;
var DECK_CREST = 0.62;
var DECK_RELIEF = [1.3, 1.45];
var PEAKS = [
  [5, 24, 8.9, 1.85],
  [6.2, 24.7, 7.7, 1.5],
  [10.6, 27, 5.6, 1.1],
  [-12.2, 44, 9.2, 1.25],
  [-18.8, 42, 6.6, 1.05],
  [-7.6, 47, 5.6, 0.95],
  [-7.4, 10.5, 3.3, 0.95]
];
var eachPeak = (line) => PEAKS.map((peak, i) => {
  const turn = i * 1.3 - 0.26, list = (v) => v.map((n) => n.toFixed(4)).join(", ");
  return "  " + line(`vec4(${list(peak)}), vec2(${list([Math.cos(turn), Math.sin(turn)])})`);
}).join("\n");
var FRAG_CLOUD = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS + `
out vec4 fragColor;
const float SUM = ${DECK_SUM.toFixed(2)};
const float CREST = ${DECK_CREST.toFixed(2)};
const float CRAG_MAX = 0.90;
// value noise with its analytic gradient
vec3 vnd(vec2 p){
  vec2 i = floor(p), f = p - i;
  vec2 u = f * f * (3.0 - 2.0 * f), du = 6.0 * f * (1.0 - f);
  float a = hash21(i), b = hash21(i + vec2(1.0, 0.0)), c = hash21(i + vec2(0.0, 1.0)), d = hash21(i + vec2(1.0, 1.0));
  float k = a - b - c + d;
  return vec3(a + (b - a) * u.x + (c - a) * u.y + k * u.x * u.y, du * (vec2(b - a, c - a) + k * u.yx));
}
const mat2 R1 = mat2(0.80, 0.60, -0.60, 0.80);
const mat2 R2 = mat2(0.28, 0.96, -0.96, 0.28);
float relief, floor0;   // height scale, lowest trough
const float HEAD = 1.35, LOBE = 4.3, CURL = 12.5;
// wind carries the whole deck; the lobes slide a little faster, so billows evolve
vec2 drift(){ return vec2(uTime * 0.055, uTime * 0.018); }

// Crossed waves bent into full, round-topped tufts, 0..1. Smooth to every order and
// free of hashing, so neighbouring tufts meet in a saddle, never in a line, and the
// march can afford the many short strides that soft vapour needs.
vec3 tuft(vec2 p){
  vec2 w = sin(p);
  float n = 0.5 + 0.25 * (w.x + w.y);
  return vec3(n * (2.0 - n), (0.5 - 0.5 * n) * cos(p));   // height, slope
}
vec3 swell(vec2 p){
  vec2 u = vec2(0.50 * p.x + 0.18 * p.y + 1.1, 0.43 * p.y - 0.23 * p.x + 0.4), w = sin(u);
  return vec3(0.5 + 0.25 * (w.x + w.y), cos(u));
}
// Cloud-top height seen from height y. Every octave is pushed along the slope of the
// one above it, which rolls the tufts over each other the way convection does, and
// slides with y so that flanks bulge instead of dropping as columns.
float deck(vec2 q, float y, float mid, float fine){
  vec2 p = q + drift();
  vec3 s = swell(p);
  vec3 a = tuft(R2 * p * HEAD + s.yz * 1.3);
  vec2 l = R1 * p * LOBE + a.yz * 2.6 + vec2(1.1, -2.5) * y + uTime * 0.03;
  vec3 b = tuft(l + 1.3 * sin(l.yx * 0.47 + 0.7));   // bent, so lobes never line up in rows
  float h = 0.45 * s.x + (0.30 + 0.85 * s.x) * a.x + mid * (0.16 + 0.46 * a.x) * b.x;
  if (fine > 0.0) h += fine * (0.06 + 0.18 * b.x) * tuft(R2 * p * CURL + b.yz * 4.0 + a.yz * 6.0 + vec2(-4.5, 6.5) * y - uTime * 0.05).x;
  return h * relief + floor0;
}
// the two largest scales only: enough to cast a shadow
float deckBulk(vec2 q){
  vec2 p = q + drift();
  vec3 s = swell(p);
  return (0.45 * s.x + (0.30 + 0.85 * s.x) * tuft(R2 * p * HEAD + s.yz * 1.3).x + 0.25) * relief + floor0;
}
// the shadow of the next billow toward the sun
vec3 Ls;
float shade(vec3 p){ return 1.0 - 0.60 * ss(-0.2, 0.9, deckBulk(p.xz + Ls.xz * 1.7) - (p.y + Ls.y * 1.7)); }
// density against depth: empty above 0, thickening to solid at 1; its integral; the inverse
float rhoOf(float u){ float c = clamp(u, 0.0, 1.0); return c * c; }
float gather(float u){ float c = clamp(u, 0.0, 1.0); return c * c * c * 0.3333 + max(u - 1.0, 0.0); }
float ungather(float g){ return g < 0.3333 ? pow(3.0 * g, 0.3333) : g + 0.6667; }

// Faceted pyramid distance: sharp arete lines, softened toward a cone. One side of
// each axis falls away more gently, so no summit is a symmetric pyramid.
vec2 lean(vec2 l){ return vec2(l.x > 0.0 ? 1.0 : 0.66, l.y > 0.0 ? 0.74 : 1.0); }
// summit envelope: height, gradient; also the face's own frame for the fall-line ribs
vec3 env;
vec4 face;   // x: across the face, y: distance from the summit, zw: across axis
void envelope(vec2 p, vec4 k, vec2 e1){
  vec2 d = p - k.xy, e2 = vec2(-e1.y, e1.x);
  vec2 l = vec2(dot(d, e1), dot(d, e2)), sk = lean(l), al = abs(l) * sk;
  bool x = al.x > al.y;
  float len = length(d) + 1e-3;
  float h = k.z - k.w * (0.65 * max(al.x, al.y) + 0.45 * len);
  if (h > env.x) {
    env = vec3(h, -k.w * (0.65 * (x ? e1 * sign(l.x) * sk.x : e2 * sign(l.y) * sk.y) + 0.45 * d / len));
    face = x ? vec4(l.y, len, e2) : vec4(l.x + 9.0, len, e1);
  }
}
vec3 peakEnv(vec2 p){
  env = vec3(-40.0, 0.0, 0.0);
${eachPeak((args) => `envelope(p, ${args});`)}
  return env;
}
// x: height of y above the envelope, y: safe travel before any crag can be touched.
// A summit the ray is already leaving must not hold back the stride to the next one.
vec2 heading;
vec2 gapTo(vec2 p, float y, vec4 k, vec2 e1){
  vec2 d = p - k.xy, l = vec2(dot(d, e1), dot(d, vec2(-e1.y, e1.x))), al = abs(l) * lean(l);
  float g = y - k.z + k.w * (0.65 * max(al.x, al.y) + 0.45 * length(d));
  return vec2(g, (g - CRAG_MAX) / (1.1 * k.w + 0.12) * (dot(d, heading) > 0.0 ? 4.0 : 1.0));
}
vec2 peakGap(vec2 p, float y){
  vec2 r = vec2(1e3);
${eachPeak((args) => `r = min(r, gapTo(p, y, ${args}));`)}
  return r;
}
// Every crag lies inside a cone round its summit, so the ray's crossings of the seven
// cones bracket all the rock it can meet; most rays meet none and never march.
vec2 span;
void bracket(vec3 rd, float eye, vec4 k){
  float s2 = 0.593 * k.w * k.w, c = k.z + CRAG_MAX + 0.20 - eye;   // 0.77 k.w is the gentlest flank
  float a = s2 * dot(rd.xz, rd.xz) - rd.y * rd.y, b = c * rd.y - s2 * dot(k.xy, rd.xz), d = b * b - a * (s2 * dot(k.xy, k.xy) - c * c);
  if (d > 0.0 && a > 0.0) {
    float r = sqrt(d), near = (-b - r) / a;
    if (c > rd.y * near) span = vec2(min(span.x, near), max(span.y, (r - b) / a));
  }
}
void reach(vec3 rd, float eye){
  span = vec2(1e3, 0.0);
${eachPeak((args) => `bracket(rd, eye, ${args.slice(0, args.indexOf(")") + 1)});`)}
}
// ridged octaves carve ribs and gullies into the envelope; octaves finer than the
// pixel footprint fade out instead of sparkling
vec2 broad;   // gradient of the three largest octaves: what snow settles on
vec3 crag(vec2 p, int oct, float fp){
  vec3 r = vec3(0.0);
  float a = 1.35, f = 0.46;
  mat2 m = mat2(1.0, 0.0, 0.0, 1.0);
  for (int i = 0; i < oct; i++) {
    vec3 n = vnd(m * p * f + float(i) * 7.3);
    float s = 2.0 * n.x - 1.0, w = a * (1.0 - ss(0.16, 0.55, f * fp));
    float e = sqrt(s * s + 0.012);
    r.x += w * (0.5 - e);
    r.yz += w * -2.0 * s / e * f * (n.yz * m);
    a *= 0.46; f *= 2.07; m = R1 * m;
    if (i == 2) broad = r.yz;
  }
  return r;
}

// The shared sky without its cirrus: this is also the colour the haze takes, and wisps
// must not print through onto rock and cloud.
vec3 clearSky(vec3 rd){
  vec3 d = normalize(vec3(rd.x, rd.y, -rd.z));
  vec3 c = cloudSkyGradient(d, clamp(dot(d, uSunDir), -1.0, 1.0)) + vec3(0.49, 0.63, 0.96) * uWeatherEnv.w;
  float fog = uAtmosphereExt.x;
  c = mix(c, uGroundFog.rgb, clamp(fog * exp(-max(d.y, 0.0) * (4.0 - 3.0 * fog)), 0.0, 1.0));
  return max(c, vec3(0.0)) * max(uSkyTint.w, 0.25);
}
// The shared high cirrus, drawn over whatever sky lies behind it.
vec3 highCirrus(vec3 rd, vec3 behind){
  if (uCloudsEnabled < 0.5 || rd.y <= 0.0) return behind;
  vec4 ice = cloudLayerSample(0, atan(rd.x, rd.z), asin(min(rd.y, 1.0)));
  return ice.rgb * max(uSkyTint.w, 0.25) + ice.a * behind;
}

vec3 cloudLight(vec3 key, float direct, float ao){
  return uAmb * mix(0.60, 0.92, ao) + uZen * 0.35 + key * (direct + 0.10);
}

void main(){
  vec2 q = viewQ();
  float elev = uWin.w, night = uMisc.y, gloom = uAtmosphereExt.y;
  vec3 rd = viewRay(q, mix(0.09, 0.23, elev));
  float lift = 0.38 * gloom + 0.18 * clamp(uAtmosphereExt.x, 0.0, 1.0);         // storms swell the deck up the flanks
  vec3 ro = vec3(0.0, mix(1.25, 3.3, elev) - lift, 0.0);
  relief = mix(${DECK_RELIEF.map((n) => n.toFixed(2)).join(", ")}, gloom);
  floor0 = CREST - SUM * relief;
  heading = rd.xz;
  float px = pxWorld(1.0), down = max(-rd.y, 1e-4);
  vec3 sun = stageSunDir(), L = uKeyDir;
  vec3 key = uKeyCol * vec3(0.350, 0.340, 0.320) * mix(1.0, 2.7, night);
  float lowSun = ss(-0.06, 0.04, sun.y) * (1.0 - ss(0.18, 0.45, sun.y)) * (1.0 - gloom) * (1.0 - night);
  // above the haze a low sun still lights the whole vault: peach low down, mauve overhead
  float rise = max(rd.y, 0.0);
  vec3 sky = clearSky(vec3(rd.x, rise, rd.z)) + lowSun * mix(vec3(0.26, 0.130, 0.080), vec3(0.078, 0.072, 0.132), ss(0.0, 0.55, rise));
  vec3 bg = highCirrus(rd, sky);

  if (lowSun > 0.01) {
    float sdot = max(dot(rd, sun), 0.0);
    vec2 sv = rd.xy - sun.xy;
    vec2 sd = sv / (length(sv) + 1e-4);
    float rays = vn(sd * 3.0 + uTime * 0.02) * 0.6 + vn(sd * 7.0 + 3.0 - uTime * 0.015) * 0.4;
    bg += uSunCol * (ss(0.35, 0.85, rays) * pow(sdot, 14.0) * 0.032 + pow(sdot, 90.0) * 0.07) * lowSun;
  }
  // two thin aurora ribbons: soft hem, fine rays, long fade upward
  float auroraAmt = night * uMisc.x * (1.0 - gloom * 0.9);
  if (auroraAmt > 0.01 && rd.y > 0.1) {
    vec3 glow = vec3(0.0);
    for (int i = 0; i < 2; i++) {
      float k = float(i), x = rd.x / rd.z * (1.0 + 0.4 * k) + 1.7 * k;
      float hem = rd.y / rd.z - (0.34 + 0.22 * k + 0.10 * sin(x * 3.1 + uTime * 0.03) + 0.16 * (vn(vec2(x * 4.3, uTime * 0.02 + 9.0 * k)) - 0.5));
      float rays = 0.30 + 0.70 * vn(vec2(x * 52.0 + hem * 4.0, uTime * 0.07 + 5.0 * k));
      float patchy = ss(0.20, 0.85, vn(vec2(x * 3.4 + 3.0, uTime * 0.025 + 3.0 * k)));
      float cur = (ss(-0.09, 0.05, hem) * exp(-max(hem, 0.0) * (6.0 - 1.5 * k)) * rays + 0.13 * exp(-abs(hem) * 5.0)) * patchy;
      glow += mix(vec3(0.05, 0.30, 0.22), vec3(0.15, 0.12, 0.34), ss(0.0, 0.28, hem)) * cur * (1.0 - 0.45 * k);
    }
    bg += glow * 0.95 * auroraAmt * ss(0.1, 0.22, rd.y);
  }

  // ---- massif: long safe strides over the envelope, short ones among the crags ----
  float tM = 1e5, cover = 0.0; vec3 pm = vec3(0.0);
  float tEnd = min(54.0, rd.y < 0.0 ? (ro.y + 1.7) / down : 54.0);
  if (rd.y < 0.36) reach(rd, ro.y + lift); else span = vec2(1e3, 0.0);
  tEnd = min(tEnd, span.y);
  if (max(span.x, 7.0) < tEnd) {
    float t = max(span.x, 7.0), best = 1e5, tBest = 0.0, gp = 1e3;
    for (int i = 0; i < ${PEAK_STEPS}; i++) {
      vec3 p = ro + rd * t;
      vec2 b = peakGap(p.xz, p.y + lift);
      float d = max(b.y, 0.30);
      if (b.x < CRAG_MAX + 0.20) {
        float g = b.x - crag(p.xz, 3, 0.0).x, c = g / t;
        if (c < best) { best = c; tBest = t; }
        if (g < 0.002 * t) { best = 0.0; tBest = t + min(g, 0.0) * 0.5; break; }
        d = g < gp ? max(g * 0.52, (0.004 + 0.0010 * float(i)) * t) : max(g * 2.2, 0.025 * t);
        gp = g;
      }
      t += d;
      if (t > tEnd) break;
    }
    cover = ss(2.5 * px, 0.8 * px, best);
    if (cover > 0.0) { tM = tBest; pm = ro + rd * tM; }
  }

  // ---- cloud deck: light gathered through soft vapour ----
  // The deck is a density, never a surface: nothing here tests for a hit. Each stride,
  // density and weight is a continuous function of the ray, so there is no silhouette
  // for a pixel to pop across and no step count to draw a contour.
  float T = 1.0; vec3 seen = vec3(0.0);   // of the visible vapour: depth, openness, sunlight
  Ls = normalize(vec3(L.x, max(L.y * 0.75, 0.24), L.z));
  vec2 sunward = normalize(L.xz + vec2(1e-3, 0.0));
  float t0 = (ro.y - CREST) / down;
  bool under = rd.y < -1e-3 && (t0 < tM || cover < 1.0);
  if (under) {
    float t = min(t0, 150.0), end = max(min(tM, (ro.y - floor0) / down), t), tp = t;
    float up = -9.0, gp = 0.0, mp = 0.0, thin = 0.0;
    vec3 last = vec3(t, 1.0, 0.5);
    for (int i = 0; i < ${DECK_STEPS}; i++) {
      // the march follows only the scales its strides can resolve; light keeps the rest
      float mid = clamp(1.35 - 0.016 * t, 0.3, 1.0), fine = clamp(1.3 - 0.10 * t, 0.0, 1.0);
      float y = ro.y + rd.y * t, h = deck(rd.xz * t, y, mid, fine);
      float s = h - y, soft = 0.10 + 0.012 * t, u = s / soft + 0.35, du = u - up, dt = t - tp;
      float m = exp(min(s, 0.0) * 2.2);
      // depth is taken as linear across the stride, which makes its optical depth exact
      float gu = gather(u), tb = 6.0 * dt * (abs(du) > 1e-3 ? (gu - gp) / du : rhoOf(u));
      float mist = 0.03 * (m + mp) * dt, a = exp(-tb - mist), w = T * (1.0 - a), wb = w * tb / (tb + mist + 1e-6);
      seen += (w - wb) * vec3(0.5 * (t + tp), 1.0, 0.62);
      thin += wb;
      if (thin > 0.04) {
        // where in the stride the eye's share of light comes from, by inverting that integral
        float deep = 1.0 / max(tb, 1e-4) - a / max(1.0 - a, 1e-4), uc = ungather(mix(gp, gu, clamp(deep, 0.0, 1.0)));
        float tc = mix(tp, t, abs(du) > 1e-3 ? clamp((uc - up) / du, 0.0, 1.0) : 0.5);
        // one tap toward the sun: vapour rising above this point there shades it here
        float yc = ro.y + rd.y * tc, e = 0.14 + 0.010 * tc, curl = clamp(1.5 - 0.045 * tc, 0.0, 1.0);
        float hc = deck(rd.xz * tc, yc, mid, curl), rise = (deck(rd.xz * tc + sunward * e, yc, mid, curl) - hc + 0.35 * max(hc - yc, 0.0)) / e;
        last = vec3(tc, ss(floor0 * 0.8, 0.1, hc), ss(1.4, -0.9, rise));
        seen += thin * last; thin = 0.0;
      }
      gp = gu;
      T *= a; tp = t; up = u; mp = m;
      if (T < 0.04 || t >= end) break;
      t = min(t + max(-(s + 0.35 * soft) * 0.75, (0.012 + 0.0015 * float(i)) * t + 0.03), end);
    }
    // whatever is left is the rock behind, or more cloud beside its silhouette and over
    // any foot of it that stands inside the deck
    float more = T * (1.0 - cover * ss(1.2, 0.1, up));
    seen += (more + thin) * last; T -= more;
  }

  // ---- far glacier range, a hazed silhouette on the horizon ----
  if (cover < 1.0 && rd.y > -0.03 && rd.y < 0.16) {
    float ax = rd.x / rd.z, ey = rd.y / rd.z;
    vec3 r1 = vnd(vec2(ax * 5.5 + 2.6, 1.7)), r2 = vnd(vec2(ax * 13.0 + 9.0, 4.1)), r3 = vnd(vec2(ax * 31.0, 8.3));
    float me = (0.30 + 7.5 * r1.x * (0.45 + 0.75 * (1.0 - abs(2.0 * r2.x - 1.0))) + 0.8 * (1.0 - abs(2.0 * r3.x - 1.0)) - ro.y * 0.55 - lift) / 62.0;
    float m = ss(me + px, me - px, ey);
    if (m > 0.0) {
      float facing = clamp(0.5 - 0.5 * sign(L.x + 1e-3) * (r2.y * sign(0.5 - r2.x) * 0.6 + r3.y * sign(0.5 - r3.x) * 0.5 + r1.y * 0.6), 0.0, 1.0);
      vec3 fc = uAmb * 0.62 + key * (0.10 + 0.75 * facing);
      fc = mix(fc, sky, 0.62 + 0.38 * ss(0.035, -0.005, ey));
      bg = mix(bg, fc, m);
    }
  }

  vec3 col = bg;
  if (cover > 0.0) {
    vec3 e = peakEnv(pm.xz), c = crag(pm.xz, 6, tM * px);
    // ribs and couloirs running down the fall line of each face
    vec3 fl = vnd(vec2(face.x * 1.5 + c.x * 0.5, face.y * 0.30 + 4.0));
    float fs = 2.0 * fl.x - 1.0, fe = sqrt(fs * fs + 0.02);
    vec2 rib = face.zw * (-2.0 * fs / fe * fl.y * 1.5) * 0.42;
    vec2 g = e.yz + c.yz * 0.80 + rib, gs = e.yz * 0.85 + broad * 0.70 + c.yz * 0.16 + rib;
    vec3 n = normalize(vec3(-g.x, 1.0, -g.y));
    // bring the key round to the viewer's side so faces model instead of silhouetting
    vec3 Lm = normalize(vec3(L.x * 1.5, L.y * 0.8 + 0.12, L.z * 0.15 - 0.22));
    float snow = ss(0.47, 0.57, inversesqrt(1.0 + dot(gs, gs)) + 0.16 * (fe - 0.5) - 0.05 * c.x + 0.014 * pm.y + uWeatherEnv.y * 0.25);
    vec3 alb = mix(vec3(0.112, 0.102, 0.098) * uSeasonTint.rgb, vec3(0.86, 0.90, 0.96), snow);
    float ao = 0.55 + 0.45 * ss(-0.9, 0.5, c.x);
    vec3 m = alb * (uAmb * 0.85 * ao + uZen * 0.3 + key * 0.95 * max(dot(n, Lm), 0.0));
    m = mix(m, mix(sky, uStageFog.rgb, 0.5), 1.0 - exp(-max(tM - 9.0, 0.0) * 0.0135));
    // collar: vapour banked against the flank, thinning upward in wisps
    if (pm.y < 5.0) {
      float top = deck(pm.xz, pm.y, 1.0, 0.0), hc = pm.y - top, open = ss(floor0 * 0.8, 0.1, top);
      float wisp = vn(vec2(pm.x * 0.8 + uTime * 0.04, pm.y * 1.6)) * 0.6 + vn(vec2(pm.x * 2.1 + uTime * 0.07, pm.y * 3.7)) * 0.4;
      vec3 fogC = mix(cloudLight(key, (0.25 + 0.45 * open) * shade(vec3(pm.x, min(pm.y, top), pm.z)), 0.25 + 0.65 * open), sky, 1.0 - exp(-tM * 0.020));
      m = mix(m, fogC, exp(-max(hc, 0.0) * mix(2.6, 0.55, wisp)) * ss(5.0, 3.5, pm.y));
    }
    col = mix(col, m, cover);
  }
  if (under && T < 0.999) {
    seen /= 1.0 - T;
    float t = seen.x, ao = seen.y, fwd = pow(max(dot(rd, L), 0.0), 5.0);
    vec3 p = ro + rd * t;
    vec3 c = cloudLight(key, (1.10 * seen.z + 0.35 * fwd * ao) * shade(p), ao) + uGlow * 0.05;
    c = mix(c, sky, 1.0 - exp(-t * 0.020));
    col = mix(c, col, T);
  }
  fragColor = finish(stageWeather(col, 0.0));
}
`;

// src/companion-stage/shader-ocean.ts
var OCEAN_WAVES = [
  { length: 8.6, steepness: 0.27, heading: 0.4 },
  { length: 5.5, steepness: 0.27, heading: -0.26 },
  { length: 3.5, steepness: 0.23, heading: 0.86 },
  { length: 2.3, steepness: 0.19, heading: 0.08 },
  { length: 1.5, steepness: 0.16, heading: -0.74 },
  { length: 0.98, steepness: 0.15, heading: 1.22 },
  { length: 0.64, steepness: 0.14, heading: 0.22 },
  { length: 0.42, steepness: 0.13, heading: -1.1 },
  { length: 0.27, steepness: 0.12, heading: 0.78 },
  { length: 0.18, steepness: 0.11, heading: -0.38 },
  { length: 0.12, steepness: 0.1, heading: 1.3 }
];
var OCEAN_SWELLS = 5;
var OCEAN_MARCH_STEPS = 18;
var OCEAN_CREST_MEAN = 0.4658;
var OCEAN_SWELL_GAIN = [0.92, 1.7];
var glf2 = (n) => {
  const s = n.toFixed(5);
  return s.includes(".") ? s : `${s}.0`;
};
var vec4s = (rows) => rows.map((r) => `vec4(${r.map(glf2).join(", ")})`).join(", ");
var trains = OCEAN_WAVES.map(({ length, steepness, heading }, i) => {
  const k = 2 * Math.PI / length, kx = k * Math.sin(heading), kz = k * Math.cos(heading);
  const omega = 0.5 * Math.sqrt(9.8 * k);
  return {
    wave: [kx, kz, omega, i * 2.399963],
    group: [0.11 * kx + 0.23 * kz, 0.11 * kz - 0.23 * kx, 0.055 * omega, steepness / k]
  };
});
var N = OCEAN_WAVES.length;
var FRAG_OCEAN = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS + `
out vec4 fragColor;
const vec4 WAVE[${N}] = vec4[${N}](${vec4s(trains.map((t) => t.wave))});   // kx, kz, omega, phase
const vec4 GROUP[${N}] = vec4[${N}](${vec4s(trains.map((t) => t.group))});  // envelope kx, kz, omega; amplitude
const float CREST_MEAN = ${glf2(OCEAN_CREST_MEAN)};

// Integer hash: stays exact at any coordinate, so hours of drift never break the noise.
float ih(ivec2 c){
  uint h = uint(c.x) * 1597334677u ^ uint(c.y) * 3812015801u;
  h = (h ^ (h >> 15)) * 2246822519u; h ^= h >> 13;
  return float(h & 0xffffffu) / 16777215.0;
}
float on(vec2 p){
  ivec2 i = ivec2(floor(p)); vec2 f = fract(p); f = f * f * (3.0 - 2.0 * f);
  return mix(mix(ih(i), ih(i + ivec2(1, 0)), f.x), mix(ih(i + ivec2(0, 1)), ih(i + ivec2(1, 1)), f.x), f.y);
}

// Share of a wave train a pixel can still resolve; x is wavenumber times footprint (Nyquist at pi).
float resolved(float x){ return 1.0 - ss(0.7, 2.2, x); }
float groupGain(int i, vec2 p){ return 0.62 + 0.38 * sin(dot(GROUP[i].xy, p) + GROUP[i].z * uTime + WAVE[i].w * 1.7); }

float swell(vec2 p, float amp[${OCEAN_SWELLS}]){
  float h = 0.0;
  for (int i = 0; i < ${OCEAN_SWELLS}; i++) {
    float w = exp(sin(dot(WAVE[i].xy, p) + WAVE[i].z * uTime + WAVE[i].w) - 1.0);
    h += amp[i] * groupGain(i, p) * (w - CREST_MEAN);
  }
  return h;
}

// The shared sky as water sees it: no stars and no sun or moon disc. Those are
// smaller than a wave facet and would strobe; the glitter lobe carries the discs.
// Clouds are read twice, spread by the facet roughness, and stay part of the
// water's tone: broken cloud at full strength would paint over the relief.
vec3 reflectedSky(vec3 rd, vec3 across, float smear){
  vec3 d = normalize(rd + vec3(0.0, smear * 0.5, 0.0));
  d.z = -d.z;
  vec3 col = skyRadiance(uCloudLayer2, d, uSunDir, uEncodedBanks.z);
  if (uCloudsEnabled > 0.5) {
    vec3 sum = vec3(0.0);
    for (int j = 0; j < 2; j++) {
      float s = j == 0 ? smear : -smear;
      vec3 e = normalize(rd + across * (s * 0.5) + vec3(0.0, smear * 0.5 + s * 0.4, 0.0)), c = col;
      float el = asin(clamp(e.y, 0.0, 1.0)), az = atan(e.x, e.z);
      for (int i = 0; i < 4; i++) {
        if (i == 2 || (i != 0 && uCloudDeckEnabled < 0.5)) continue;
        vec4 layer = cloudLayerSample(i, az, el);
        c = layer.rgb + layer.a * c;
      }
      sum += c;
    }
    col = mix(col, sum * 0.5, mix(0.42, 1.0, uAtmosphereExt.y));
  }
  float fog = uAtmosphereExt.x;
  col = mix(col, uGroundFog.rgb, clamp(fog * exp(-d.y * (4.0 - 3.0 * fog)), 0.0, 1.0));
  return max(col, vec3(0.0)) * max(uSkyTint.w, 0.25);
}

// Slope-space sun or moon glitter. Variance a pixel cannot resolve widens the
// lobe instead of flickering, so the far path is a sheen and the near one sparkles.
// The soft shoulder keeps the light's own colour at any intensity.
float glitter(vec3 rd, vec3 l, vec2 slope, float var, float cosV){
  vec3 hv = normalize(l - rd);
  if (hv.y < 0.02) return 0.0;
  vec2 d = -hv.xz / hv.y - slope;
  float e = dot(d, d) / (2.0 * var);
  float f = 0.02 + 0.98 * pow(1.0 - max(dot(hv, l), 0.0), 5.0);
  float g = f * (exp(-e) + 0.10 / (1.0 + e * e * 0.3)) / (var * max(cosV, 0.12)) * 0.0013;
  return g / (1.0 + g);
}

// Colour of the water where the ray meets it at distance t.
vec3 surface(vec3 ro, vec3 rd, float t, float wind, float swellGain){
  float ry = min(rd.y, -1e-4), px = pxWorld(1.0);
  vec2 along = normalize(rd.xz), across = vec2(-along.y, along.x);
  vec2 p = rd.xz * t, q = p, foot = vec2(t * px / -ry, t * px);
  float h = ro.y + ry * t;

  // Gust patches roughen and slacken the chop far out to sea.
  vec2 gp = p * vec2(0.055, 0.11) + uTime * vec2(0.010, 0.022);
  float gust = mix(on(gp) * 0.65 + on(gp * 2.7 + 5.0) * 0.35, 0.5, ss(2.0, 9.0, foot.x));
  float chop = sqrt(0.07 + 0.93 * wind) * 1.75 * mix(0.55, 1.45, gust);

  // Slope, crest convergence and unresolved variance in one pass over the trains.
  vec2 slope = vec2(0.0), broad = vec2(0.0);
  vec2 warp = vec2(on(p * 1.3), on(p * 1.3 + 9.0)) - 0.5;
  // The base variance stands in for capillaries too short to draw at any range.
  float var = 0.0016 + 0.0004 * chop * chop + 0.006 * uWeatherEnv.z, crest = 0.0, cosV = -ry;
  for (int i = 0; i < ${N}; i++) {
    if (i == ${OCEAN_SWELLS}) {
      // A face tilted to the eye shows finer detail than flat water at this range.
      cosV = max((-ry + dot(rd.xz, slope)) * inversesqrt(1.0 + dot(slope, slope)), 0.35 * -ry);
      foot.x = t * px / cosV;
      q += warp * 0.8;
    }
    vec2 k = WAVE[i].xy;
    float x = length(vec2(dot(k, along), dot(k, across)) * foot);
    float a = GROUP[i].w * (i < ${OCEAN_SWELLS} ? swellGain : chop);
    float s2 = a * a * dot(k, k), fade = resolved(x);
    var += s2 * (0.045 * (1.0 - fade * fade) + 0.012 * min(x * x, 4.0) * fade);
    if (fade <= 0.0) continue;
    float ph = dot(k, q) + WAVE[i].z * uTime + WAVE[i].w;
    float s = sin(ph), c = cos(ph), w = exp(s - 1.0) * groupGain(i, p) * fade;
    vec2 g = k * (a * w * c);
    slope += g;
    broad += g * (resolved(x * 2.6) * (i < ${OCEAN_SWELLS} ? 1.0 : 0.3));
    if (i < 7) crest += sqrt(s2) * w * (s - c * c);
    if (i >= ${OCEAN_SWELLS - 1}) q -= g * 0.35 / length(k);   // ripples bunch up on the crests that carry them
  }
  vec3 n = normalize(vec3(-slope.x, 1.0, -slope.y));
  cosV = max(dot(-rd, n), 0.0);
  float rough = sqrt(var);
  float lift = clamp(h / (0.55 * swellGain) + 0.35, 0.0, 1.0);   // 0 in the troughs, 1 on the crests

  float night = uMisc.y, sun = 1.0 - night, dull = uAtmosphereExt.y, clear = 1.0 - dull * 0.85;
  float shade = mix(1.0, sampleCloudShadow(vec2(p.x, -p.y) * 24.0), 0.8);
  vec3 key = uKeyCol * shade;

  // Fresnel reflection of the shared sky, seen through the longer waves and
  // smeared by the ones below pixel size, so cloud edges stay soft on the water.
  vec3 r = reflect(rd, normalize(vec3(-broad.x, 1.0, -broad.y)));
  float open = mix(0.40, 1.0, ss(-0.20, 0.10, r.y)) * mix(0.74, 1.06, lift);   // troughs see less sky
  r.y = max(abs(r.y), 0.01);
  vec3 refl = reflectedSky(r, vec3(across.x, 0.0, across.y), rough + 0.07);
  float fres = 0.02 + 0.98 * pow(1.0 - cosV, 5.0 * exp(-2.69 * rough)) / (1.0 + 22.7 * pow(rough, 1.5));

  // Water body: indigo depth, blue upwelling light, and light carried through thin crests.
  float high = sun * ss(0.10, 0.60, uKeyDir.y);   // low light would drown in the tone curve's toe
  vec3 light = uAmb * (mix(4.6, 2.5, high) + 3.0 * night) + key * (0.02 + 0.16 * max(uKeyDir.y, 0.0));
  float face = clamp(1.0 - dot(slope, uKeyDir.xz) / max(uKeyDir.y, 0.35), 0.25, 2.2);
  vec3 deep = mix(vec3(0.003, 0.018, 0.052), vec3(0.014, 0.042, 0.056), dull);
  vec3 blue = mix(vec3(0.007, 0.092, 0.172), vec3(0.044, 0.152, 0.166), dull);
  vec3 body = mix(deep, blue, clamp(lift * 0.6 + 0.4 * cosV, 0.0, 1.0)) * light * mix(1.0, face, 0.85) * mix(0.62, 1.12, lift);
  float toward = ss(-0.3, 0.95, dot(along, normalize(uKeyDir.xz + vec2(1e-4))));
  float thin = lift * lift * (0.2 + 0.8 * ss(0.0, 0.30, dot(slope, along)));
  body += vec3(0.012, 0.290, 0.215) * thin * mix(0.35, 1.0, max(high, dull)) * (uAmb * 1.1 + key * (0.07 + 0.42 * toward));
  body *= uSeasonTint.rgb;
  body = mix(body, vec3(dot(body, vec3(0.2, 0.5, 0.3))), 0.35 * night);   // moonlight carries little colour
  vec3 col = mix(body, refl * open, fres);

  col += uSunCol * (sun * clear * shade * 0.55 * glitter(rd, stageSunDir(), slope, var, cosV));
  // A low sun also fills the faces beside its path, which would read as black humps against it.
  col += uSunCol * (sun * clear * shade * (1.0 - high) * 1.6 * glitter(rd, stageSunDir(), slope * 0.4, var + 0.045, cosV));
  col += mix(uMoonCol, vec3(dot(uMoonCol, vec3(0.34))), 0.55) * (night * clear * 6.0 * glitter(rd, stageMoonDir(), slope, var + 0.0015, cosV));

  // Whitecaps: only where trains converge into a steep crest, torn into lace.
  // Windrows: old foam drawn out along the wind in thin parallel lines.
  float cap = ss(0.0, 0.85, crest - mix(0.52, 0.0, pow(wind, 0.75)) + (gust - 0.5) * 0.4);
  vec2 lane = vec2(p.x * 0.85 - p.y * 0.53, p.x * 0.53 + p.y * 0.85);
  float row = ss(0.60, 0.95, on(vec2(lane.x * 1.7 + warp.x * 0.8, lane.y * 0.11 + uTime * 0.008)));
  row *= (0.16 + 0.6 * wind) * (1.0 - 0.6 * lift) * (1.0 - ss(0.25, 1.0, foot.x));
  if (cap + row > 0.01) {
    vec2 fpv = p + uTime * vec2(0.03, -0.05);
    float web = 1.0 - abs(on(fpv * vec2(5.0, 7.0) + warp * 2.6) * 2.0 - 1.0);
    float fine = 1.0 - abs(on(fpv * vec2(13.0, 18.0) - warp * 4.0) * 2.0 - 1.0);
    float lace = mix(web * 0.85 + fine * 0.15, 0.5, ss(0.02, 0.10, foot.x));
    float foam = ss(0.34, 1.66, lace + cap * 1.05) * ss(0.0, 0.25, cap);
    row *= ss(0.30, 0.85, lace) * ss(0.35, 0.75, on(p * 0.17 + 3.0));
    vec3 white = vec3(0.86, 0.93, 0.96) * (uAmb * mix(0.8, 1.15, dull) + key * (0.08 + 0.17 * max(dot(n, uKeyDir), 0.0)));
    col = mix(col, white * (0.72 + 0.5 * lace), clamp(foam + row, 0.0, 0.92));
  }

  // Marine aerial perspective. Clear air keeps a crisp darker sea line; fog closes it.
  float murk = uAtmosphereExt.x;
  float air = 1.0 - exp(-t * pow(2.2 / ro.y, 0.7) * (0.0042 + 0.045 * murk));
  return mix(col, stageHaze(rd) + uGlow * 0.08, air * mix(0.80, 1.0, ss(0.0, 0.6, murk)));
}

vec3 sea(vec3 ro, vec3 rd, float wind){
  float ry = min(rd.y, -1e-4), px = pxWorld(1.0);
  vec2 along = normalize(rd.xz), across = vec2(-along.y, along.x);
  // Swells settle towards the horizon, so far crests melt into the mist instead of standing out as humps.
  float swellGain = mix(${glf2(OCEAN_SWELL_GAIN[0])}, ${glf2(OCEAN_SWELL_GAIN[1])}, wind) * mix(0.40, 1.0, ss(0.02, 0.22, -ry));

  // Relief: march the swell slab. Trains the pixel cannot resolve are flattened
  // first, so the slab thins out and the bounded step count holds to the horizon.
  float t = ro.y / -ry, amp[${OCEAN_SWELLS}], total = 0.0;
  vec2 foot = vec2(t * px / -ry, t * px);
  for (int i = 0; i < ${OCEAN_SWELLS}; i++) {
    vec2 k = WAVE[i].xy;
    amp[i] = GROUP[i].w * swellGain * resolved(length(vec2(dot(k, along), dot(k, across)) * foot));
    total += amp[i];
  }
  if (total > 0.004) {
    float t0 = (ro.y - total * (1.0 - CREST_MEAN)) / -ry;
    float dt = total * 0.87 / -ry / 30.0;
    float g0 = 1e3, g1 = 1e3, ta = t0, tb = t0;
    for (int i = 0; i < ${OCEAN_MARCH_STEPS}; i++) {
      g1 = ro.y + ry * tb - swell(rd.xz * tb, amp);
      if (g1 < 0.0) break;
      ta = tb; g0 = g1;
      tb += max(g1 / (0.55 - ry), dt);
    }
    if (g1 < 0.0) for (int i = 0; i < 3; i++) {
      float tm = mix(ta, tb, clamp(g0 / max(g0 - g1, 1e-6), 0.04, 0.96));
      float gm = ro.y + ry * tm - swell(rd.xz * tm, amp);
      if (gm < 0.0) { tb = tm; g1 = gm; } else { ta = tm; g0 = gm; }
    }
    t = mix(ta, tb, clamp(g0 / max(g0 - g1, 1e-6), 0.0, 1.0));
  }
  return surface(ro, rd, t, wind, swellGain);
}

void main(){
  float elev = uWin.w;
  vec3 rd = viewRay(viewQ(), mix(0.02, 0.14, elev));
  vec3 ro = vec3(0.0, mix(2.2, 5.6, elev), 0.0);
  float wind = clamp((uWindVec.z - 2.0) / 20.0, 0.0, 1.0);
  // One pixel of coverage across the horizon keeps it steady while it scrolls.
  float cover = clamp(0.5 - rd.y / pxWorld(1.0), 0.0, 1.0);
  vec3 col = vec3(0.0);
  if (cover < 1.0) {
    vec3 up = vec3(rd.x, max(rd.y, 0.0), rd.z);
    col = sampleStageSkyLinear(up);
    col = mix(col, stageHaze(rd) + uGlow * 0.08, exp(-up.y * 60.0) * 0.65);
  }
  if (cover > 0.0) col = mix(col, sea(ro, rd, wind), cover);
  fragColor = finish(stageWeather(col, 0.0));
}
`;

// src/companion-stage/shader-sky.ts
var SKY_HEADER = [
  "#version 300 es",
  "#ifdef GL_FRAGMENT_PRECISION_HIGH",
  "precision highp float;",
  "#else",
  "precision mediump float;",
  "#endif",
  "out vec4 fragColor;",
  "uniform vec2 uRes;",
  // canvas size in device px
  "uniform float uDpr;",
  "uniform float uTime;",
  "uniform vec4 uWin;",
  // x: pane width, y: pane height (css px), z: px below rest (1:1 with scrollTop), w: elev 0..1 (1:1 with scroll)
  "uniform vec3 uSunDir;",
  "uniform vec3 uMoonDir;",
  "uniform vec3 uSunCol;",
  // includes visibility
  "uniform vec3 uMoonCol;",
  "uniform vec3 uKeyDir;",
  // dominant light (sun by day, moon by night)
  "uniform vec3 uKeyCol;",
  "uniform vec3 uZen;",
  "uniform vec3 uHor;",
  "uniform vec3 uGlow;",
  "uniform vec3 uAmb;",
  "uniform vec4 uMisc;",
  // x: stars, y: night 0..1, z: hour, w: dawn mist
  "",
  "const float F = 1.2;",
  // focal length (vertical fov ~ 45 deg)
  "const float HOR = 0.46;",
  // rest horizon height in pane heights
  "",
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
  "vec2 viewQ(){ vec2 fc = gl_FragCoord.xy / uDpr; return vec2((fc.x - 0.5 * uWin.x) / uWin.y, (fc.y - uWin.z) / uWin.y - HOR); }",
  "vec2 glassUv(){ return gl_FragCoord.xy / uDpr / uWin.y; }",
  // glued to the pane
  "vec3 viewRay(vec2 q, float tilt){ return normalize(vec3(q.x, q.y - tilt, F)); }",
  "float pxWorld(float t){ return t / (F * uWin.y * uDpr); }",
  // world size of one device px at distance t
  "",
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
  "// perspective cloud plane overhead (shared by ocean and meadow)",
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
  "// tinted glass, dark-UI exposure: tonemap, a quiet vignette glued to the pane, dither. Opaque.",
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

// src/companion-stage/shader-meadow.ts
var f = (n) => {
  const s = String(n);
  return /[.e]/.test(s) ? s : s + ".0";
};
var MEADOW_TERR_GLSL = `
const float ZNEAR = 0.15;
const float ZFAR = ${f(MEADOW_CAMERA.far)};
const float EYE = ${f(MEADOW_CAMERA.eye)};
const float CLIMB = ${f(MEADOW_CAMERA.climb)};
const float DROP = ${f(MEADOW_VALLEY.drop)};
const float RISE = ${f(MEADOW_VALLEY.rise)};
float meadowEye(float elev){ return EYE + CLIMB * elev; }
float meadowTilt(float elev){ return ${f(MEADOW_CAMERA.tilt)} + ${f(MEADOW_CAMERA.pitch)} * elev; }
vec3 meadowCam(float elev){ return vec3(0.0, meadowEye(elev), 0.0); }
vec2 knoll(float th){
  return vec2(0.128 + 0.040 * sin(2.7 * th + 0.5) + 0.012 * sin(6.1 * th + 2.0), 0.0115);
}
float meadowH(vec2 p){
  float z = max(p.y, 0.05);
  vec2 k = knoll(p.x / z);
  return -(k.x + k.y * z) * z;
}
float valleyB(float th){ return 0.014 * sin(2.4 * th + 0.7) + 0.005 * sin(5.7 * th + 2.1); }
float valleyH(vec2 p){ return p.y * (valleyB(p.x / p.y) + RISE * p.y) - DROP + EYE; }
`;
var MEADOW_WIND_GLSL = `
const vec2 WIND = vec2(0.8, -0.6);
float windAlong(vec2 p){ return dot(p, WIND); }
float windAcross(vec2 p){ return p.x * 0.6 + p.y * 0.8; }
// gusts combing the standing grass, 11 m apart
float gustAt(float along, float x){ return ss(-0.2, 1.0, sin(along * 0.55 - uTime * 1.75 + 1.4 * sin(x * 0.31))); }
// broad fronts rolling over the hills: bent by the land, stronger here and weaker there
float sweepAt(float along, float across){
  float front = sin(along * 0.170 - uTime * 1.36 + 1.5 * sin(across * 0.070 + 0.9) + 0.7 * sin(across * 0.023 - along * 0.041));
  return ss(-0.35, 1.0, front) * (0.62 + 0.38 * sin(across * 0.052 + along * 0.019 - uTime * 0.31 + 2.0));
}
`;
var VERTEX_HEADER = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + STAGE_WEATHER_HELPERS + MEADOW_WIND_GLSL;
var PALETTE = ["pDeep", "pMid", "pCrest", "pGold", "pSnow", "pLane", "pKey", "pSky", "pMist", "pSlate"];
var palette2 = (qualifier) => PALETTE.map((name) => `${qualifier}vec3 ${name};
`).join("") + `${qualifier}vec4 pSeason;
`;
var MEADOW_PALETTE_GLSL = `
// pSeason: x winter dormancy, y settled snow, z autumn, w low raking sun
void meadowPalette(){
  float tint = uSeasonTint.r / max(uSeasonTint.g, 0.01);
  float cold = ss(0.0, 0.50, uWeatherEnv.y);
  float fall = ss(1.05, 1.36, tint) * (1.0 - cold);
  float fresh = ss(1.04, 0.86, tint) * (1.0 - cold);
  pSeason = vec4(cold, ss(0.70, 0.80, uWeatherEnv.y), fall, 1.0 - ss(0.14, 0.50, uKeyDir.y));
  pDeep  = mix(vec3(0.050, 0.190, 0.120), vec3(0.055, 0.230, 0.110), fresh);
  pMid   = mix(vec3(0.125, 0.315, 0.080), vec3(0.160, 0.430, 0.085), fresh);
  pCrest = mix(vec3(0.480, 0.590, 0.080), vec3(0.480, 0.680, 0.095), fresh);
  pGold  = mix(vec3(0.780, 0.640, 0.055), vec3(0.860, 0.730, 0.060), fresh);
  pDeep  = mix(mix(pDeep,  vec3(0.095, 0.150, 0.085), fall), vec3(0.060, 0.135, 0.120), cold);
  pMid   = mix(mix(pMid,   vec3(0.300, 0.245, 0.080), fall), vec3(0.145, 0.245, 0.135), cold);
  pCrest = mix(mix(pCrest, vec3(0.760, 0.480, 0.115), fall), vec3(0.560, 0.530, 0.260), cold);
  pGold  = mix(mix(pGold,  vec3(0.880, 0.500, 0.085), fall), vec3(0.680, 0.540, 0.250), cold);
  float wet = 1.0 - 0.27 * uWeatherEnv.x;
  pDeep *= wet; pMid *= wet; pCrest *= wet; pGold *= wet;
  pSnow = mix(vec3(0.70, 0.76, 0.86), vec3(0.84, 0.88, 0.94), pSeason.y);
  pLane = mix(vec3(0.64, 0.57, 0.46), mix(vec3(0.70, 0.74, 0.82), vec3(0.42, 0.43, 0.47), pSeason.y), 0.75 * cold) * wet;
  float lum = dot(uAmb, vec3(0.30, 0.59, 0.11));
  pKey = mix(uKeyCol, vec3(dot(uKeyCol, vec3(0.30, 0.59, 0.11))), 0.30 + 0.24 * pSeason.w) * 0.25;
  pSky = mix(uAmb, lum * vec3(0.62, 1.02, 1.30), 0.6) * (0.62 + 0.55 * uMisc.y);
  vec3 chill = mix(vec3(1.0), vec3(1.14, 0.98, 1.06), cold);
  pMist = mix(uStageFog.rgb, lum * vec3(0.60, 1.06, 1.46), 0.58 + 0.34 * pSeason.w) * chill * (1.0 - 0.22 * pSeason.w);
  pSlate = lum * vec3(0.15, 0.50, 0.80) * chill;
}
// cool mist with distance, thicker under a low sun and in foggy weather
vec3 air(vec3 col, vec3 mist, float z){
  float k = 0.0010 + 0.0010 * pSeason.w + 0.5 * max(uStageFog.w - 0.004, 0.0) + 0.0015 * max(uAtmosphereExt.x, 0.0);
  return mix(col, mist, 1.0 - exp(-z * k)) + vec3(0.23, 0.29, 0.42) * uWeatherEnv.w;
}
vec3 turf(float L){ return mix(mix(pDeep, pMid, ss(0.02, 0.52, L)), pCrest, ss(0.46, 1.0, L)); }
vec3 groundLight(float L, float sh){ return pKey * (0.10 + 0.96 * L) * sh + pSky * mix(0.62 + 0.38 * L, 0.52 + 1.08 * L, uAtmosphereExt.y); }
// near knoll, evaluated by the terrain per pixel and by each blade once at its root
vec3 knollCol(vec2 p){
  float z = p.y, th = p.x / max(z, 0.05);
  float tuft = vn(p * 0.62);
  float L = 0.18 + 0.50 * ss(2.2, 8.6, z) + 0.10 * sin(3.6 * th + 0.42 * z + 0.8) - 0.22 * ss(0.50, 0.86, tuft);
  vec3 alb = turf(L);
  // patches thin out toward the brow, where the slope would flatten them into a line
  float frost = 0.40 * pSeason.x * ss(0.55, 0.15, tuft) * (1.0 - 0.8 * ss(4.0, 9.0, z)) + pSeason.y * mix(0.66, 0.96, ss(0.75, 0.30, tuft));
  return mix(alb, pSnow, min(frost, 0.95)) * groundLight(max(L, 0.10 + 0.24 * frost), 0.86);
}
`;
var MEADOW_BASE_VERT = VERTEX_HEADER + palette2("flat out ") + MEADOW_TERR_GLSL + MEADOW_PALETTE_GLSL + `
layout(location = 0) in vec2 aPos;
flat out vec4 pView; // eye height, tilt, one pixel in tangent units, elevation gain
void main(){
  meadowPalette();
  pView = vec4(meadowEye(uWin.w), meadowTilt(uWin.w), 1.0 / (F * uWin.y * uDpr), CLIMB * uWin.w);
  gl_Position = vec4(aPos, 0.99999, 1.0);
}
`;
var MEADOW_BASE_FRAG = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS + palette2("flat in ") + MEADOW_WIND_GLSL + MEADOW_TERR_GLSL + MEADOW_PALETTE_GLSL.replace(/void meadowPalette\(\)\{[\s\S]*?\n\}\n/, "") + `
flat in vec4 pView;
out vec4 outColor;
// sweeping folds of the valley: depth, diagonal lean, wave, phase
const vec4 FOLD[${MEADOW_FOLDS.length}] = vec4[${MEADOW_FOLDS.length}](${MEADOW_FOLDS.map((k) => `vec4(${k.map(f).join(", ")})`).join(", ")});
// blade width and row spacing in tangent units, never finer than the pixels can draw
vec2 bladeCell(float px){ return max(vec2(0.0060, 0.0125), vec2(2.8, 6.2) * px); }
float edge(float d, float px){ return clamp(d / px + 0.5, 0.0, 1.0); }

// Grass tufts: value noise with cells of a chosen size, blended between
// neighbouring octaves so its scale follows the distance without a seam.
float grain(vec2 p, float cell){
  float lod = log2(cell), o = floor(lod);
  vec2 q = p * exp2(-o);
  return mix(vn(q), vn(q * 0.5), lod - o);
}
// view angle and log distance, turned so that no noise lattice lines up with the screen
vec2 turfAt(float th, float z, float pitch){ float s = pitch * log(z); return vec2(0.80 * th + 0.60 * s, 0.80 * s - 0.60 * th); }

// Standing grass drawn on the slope: rows of pointed blades, each row hiding the
// foot of the one behind it. p is view angle and row height, cell is blade width
// and row spacing, all in tangent units.
// Wind shears a blade by sway cells per row of height, so roots stay put and tips swing.
// Returns the height along the visible blade (0 root, 1 tip) and its own tone.
vec2 sward(vec2 p, vec2 cell, float tall, float sway, float px){
  vec2 q = p / cell, blade = vec2(0.0, 0.5);
  float row = floor(q.y), up = q.y - row;
  for (int k = 0; k < 2; k++) {
    float n = row - float(k), h = up + float(k);
    float x = q.x + 0.618 * n - h * (0.10 + 0.80 * fract(0.381 * n) + sway * (0.70 + 0.60 * fract(0.727 * n))); // each row leans downwind by its own amount
    float a = hash21(vec2(floor(x) + 0.5, n)), t = h / (tall * (0.50 + 0.50 * a));
    float b = fract(a * 57.31), off = fract(x) - 0.5 + 0.44 * (fract(a * 23.7) - 0.5);
    float inside = edge((1.0 - t * t - 2.0 * abs(off)) * 0.5 * cell.x, px);
    blade = mix(blade, vec2(min(t, 1.0), b), inside);
  }
  return blade;
}

// Uneven blade tips along an outline, most of them short; up is the height above it.
float fringe(float th, float up, float lean, vec2 cell){
  float comb = 0.80 * th / cell.x - lean * up / cell.y, a = hash21(vec2(floor(comb), 3.5));
  return a * (0.25 + 0.75 * a) * (1.0 - abs(2.0 * fract(comb) - 1.0));
}

// One belt of woodland standing on the line base: two staggered rows of crowns,
// each with its own height and outline, gathered into stands and clearings.
vec3 woods(vec3 col, float th, float y, float base, float crowns, float tall, float clearing, float seed, vec3 lit, vec3 dark, float px){
  if (y > base + tall * 1.15 || y < base - tall * 0.5) return col;
  float stand = ss(clearing, clearing + 0.34, vn(vec2(th * 6.5 + seed, seed)));
  float x = th * crowns + seed, h = 0.0;
  for (int k = 0; k < 2; k++) {
    float u = x + 0.5 * float(k), a = hash21(vec2(floor(u) + 0.5, seed + float(k))), b = fract(a * 57.31);
    float s = 2.0 * abs(fract(u) - 0.5);
    h = max(h, (0.42 + 0.58 * a) * sqrt(max(1.0 - pow(s, mix(1.1, 2.6, b)), 0.0)));
  }
  float leaf = vn(vec2(x * 4.3, y * crowns * 4.3));
  float top = tall * (h * (0.35 + 0.65 * stand) + 0.34 * (leaf - 0.5)) * ss(0.0, 0.25, stand);
  float d = base + top - y;
  vec3 crown = mix(lit, dark, clamp(1.7 * d / tall + 0.9 * (0.5 - leaf), 0.0, 1.0));
  return mix(col, crown, edge(d, px) * ss(-0.45, -0.10, (y - base) / tall));
}

// the mist glows where the low sun stands behind it
vec3 aerial(vec3 col, float th, float z){
  float toSun = th - uKeyDir.x / max(uKeyDir.z, 0.2);
  vec3 mist = pMist + uGlow * 0.085 * pSeason.w * exp(-5.0 * toSun * toSun);
  return air(col, mist, z);
}

vec3 valley(float th, float z, float dzdy, float px, float zc){
  float X = th * z, d0 = z - ${f(MEADOW_LANE.z)};
  float xp = ${f(MEADOW_LANE.x)} + d0 * d0 * (${f(MEADOW_LANE.bend)} + ${f(MEADOW_LANE.twist)} * d0);
  float dxp = d0 * (${f(2 * MEADOW_LANE.bend)} + ${f(3 * MEADOW_LANE.twist)} * d0);
  float inv = inversesqrt(1.0 + dxp * dxp);
  float d = (X - xp) * inv, ad = abs(d); // metres from the lane, positive inside the bend
  float ppm = 1.0 / (inv * length(vec2(z, (th - dxp) * dzdy)) * px); // pixels per metre across it
  // Tufts, clumps and patches live in view angle and log distance, so they shrink
  // with depth yet never smear along the perspective lines.
  vec2 at = turfAt(th, z, 0.30);
  float g = grain(at, 2.0 * px), tuft = grain(at * vec2(0.6, 1.4), 0.50 / z), patchy = vn(at * vec2(13.0, 26.0) + 7.0);
  float foot = dzdy * px / z; // one pixel up the slope, relative to its distance
  // single blades stand out on the near folds and merge into the tufts beyond them
  float close = ss(88.0, 46.0, z);
  vec2 cell = bladeCell(px), at2 = vec2(th, cell.y * (1.3 * tuft + 1.6 * patchy) - DROP / z);
  // broad fronts cross every field; the near folds also show the gusts that comb the foreground
  float along = windAlong(vec2(X, z)), sweep = sweepAt(along, windAcross(vec2(X, z)));
  float gust = mix(sweep, 0.45 * sweep + 0.60 * gustAt(along, X), close);
  float sway = 0.80 * gust + 0.10 * sin(uTime * 3.8 + along * 1.8 + 28.0 * patchy) * close;
  vec2 blade = sward(at2, cell, 1.05 + 0.9 * patchy, sway, px);
  float buried = 1.0 - 0.6 * pSeason.y; // fresh snow smooths the sward over
  float tip = (blade.x - 0.45) * close * buried, tone = (blade.y - 0.5) * close * buried;
  float spike = fringe(th, at2.y, 0.55, cell) * ss(0.25, 0.75, tuft) * (1.0 - 0.25 * gust);
  float rag = foot * (2.0 * (g - 0.5) + 1.8 * (tuft - 0.5) - 6.0 * close * spike) + 0.020 * (patchy - 0.5);
  // each fold is a luminous crest seen against the cool trough behind it, and dissolves along its length
  float L = 0.42 + 0.10 * sin(0.045 * X + 0.030 * z + 1.0) + 0.18 * (patchy - 0.5) + 0.34 * exp((z / zc - 1.0) * 9.0), hollow = 0.0;
  for (int j = 0; j < ${MEADOW_FOLDS.length}; j++) {
    vec4 k = FOLD[j];
    float zj = k.x * (1.0 + k.y * th + k.z * sin(4.2 * th + k.w));
    float r = z / zj - 1.0 + rag;
    float A = ss(-0.80, 0.55, sin(3.1 * th + 1.9 * k.w));
    float e = edge(r * zj, dzdy * px), fold = A * exp(-abs(r) * (5.0 + 5.0 * patchy));
    L += mix(0.46, -0.40, e) * fold;
    hollow = max(hollow, fold * ss(0.0, 0.055, r)); // drifts settle inside the crease, never on its lip
  }
  float field = ss(0.8, 7.0, d) * ss(146.0, 122.0, z);
  L = mix(L, 0.74 + 0.30 * (L - 0.42), 0.80 * field);
  float furrow = sin(1.15 * d + 0.6 * sin(0.05 * X));
  furrow = mix(furrow, clamp(2.4 * furrow + 0.5, -1.0, 1.0), ss(5.0, 12.0, 5.4 * ppm)) * ss(2.4, 6.5, 5.4 * ppm); // narrow troughs between broad ridges
  L += furrow * (0.030 + 0.050 * field) + sin(4.4 * d + 1.2 * patchy) * 0.075 * field * ss(2.6, 5.5, 1.43 * ppm);
  L -= 0.22 * exp(-(ad - 2.9) * (ad - 2.9) * 0.7);
  L = clamp(mix(L, 0.22 + 0.62 * L, 0.7 * uAtmosphereExt.y), 0.0, 1.15);
  float sh = 1.0 - 0.34 * ss(0.05, 0.85, sin(0.030 * X - 0.050 * uTime + 1.4) * sin(0.036 * z + 0.012 * X + 0.030 * uTime)) * (1.0 - uMisc.y);
  // fine contour lines run along each fold, crowding toward its crest
  float contour = sin(64.0 * log(z) + 7.0 * L + 5.0 * th) * (1.0 - field) * ss(0.030, 0.012, dzdy * px / z);
  L += 0.050 * contour * (0.4 + 1.2 * tuft) + 0.17 * (g - 0.5) * (1.0 - 0.7 * close) + 0.20 * (tuft - 0.5) * (1.0 - 0.4 * field)
    + 0.34 * tip + 0.16 * tone;
  float pocket = ss(0.52, 0.22, tuft) * (1.0 - blade.x) * close; // dark gaps between the tussocks
  L -= 0.16 * pocket;
  float hue = sin(0.061 * X + 2.0) * sin(0.052 * z + 0.02 * X);
  vec3 alb = turf(L) * (1.0 + vec3(0.16, 0.0, -0.12) * hue + vec3(0.30, 0.04, -0.26) * tone);
  alb = mix(alb, pGold, 0.80 * field * ss(0.45, 0.95, L));
  alb = mix(alb, pDeep * 1.25, 0.45 * pocket);
  alb = mix(alb, mix(pMid, pGold, blade.x), 0.42 * close * ss(0.50, 0.80, vn(at * vec2(31.0, 47.0)))); // straw standing in the moss
  float petal = fract(blade.y * 41.3), bloom = (1.0 - pSeason.x) * (1.0 - 0.8 * pSeason.z) * close;
  alb = mix(alb, mix(vec3(0.62, 0.42, 0.86), vec3(0.92, 0.88, 0.74), step(0.5, fract(blade.y * 17.7))),
    0.85 * bloom * step(0.945, petal) * ss(0.48, 0.66, blade.x) * ss(0.42, 0.62, patchy));
  // scrub gathers in the damp creases and breaks their shadow into leafy clumps
  float scrub = ss(0.42, 0.62, hollow * (0.45 + 0.9 * patchy) + 0.5 * (g - 0.5)) * (1.0 - field);
  alb = mix(alb, pDeep * (0.35 + 0.75 * g), 0.62 * scrub);
  // frost ribbons rest in the shaded folds and along the verge; snowfall fills everything but the crests
  float drift = hollow + 0.60 * (patchy - 0.5) + 0.42 * (tuft - 0.5) + 0.30 * (g - 0.5) + 0.05 * contour - 0.45 * tip;
  float snow = pSeason.x * max(0.86 * ss(0.46, 0.80, drift), 0.62 * ss(0.30, 0.62, exp(-(ad - 4.0) * (ad - 4.0) * 0.4) * (0.5 + patchy) + 0.4 * (g - 0.5)));
  snow = max(snow, pSeason.y * (0.95 - 0.34 * ss(0.62, 1.05, L)));
  alb = mix(alb, pSnow, snow);
  L = max(L, 0.62 * snow * (1.0 - 0.75 * pSeason.y)); // snow scatters light into its own shade
  float lane = edge(1.55 - ad + 0.55 * (g - 0.5) - 0.55 * blade.x * close, 1.0 / ppm) * min(1.0, 3.1 * ppm);
  alb = mix(alb, pLane * (0.86 + 0.28 * g), lane);
  vec3 col = alb * groundLight(mix(L, 0.72, lane), sh);
  col += alb * uGlow * 0.10 * pSeason.w * ss(0.70, 1.10, L) * sh; // low sun skims the crests
  col += alb * pKey * 0.9 * close * blade.x * blade.x * ss(0.62, 1.0, blade.y) * (0.55 + 0.90 * gust) * L * sh; // blades leaning into the light
  // The wind turns the grass over: a pale warm sheen rides each front, a cooler shade follows it.
  // Only standing grass answers; snow, gravel and scrub lie still, and dull light mutes it.
  float breeze = (gust - 0.36) * (1.0 - snow) * (1.0 - lane) * (1.0 - 0.7 * scrub)
    * (1.0 - 0.55 * uAtmosphereExt.y) * (1.0 - 0.60 * uMisc.y) * ss(0.10, 0.50, L);
  col *= 1.0 + mix(vec3(0.72, 0.60, 0.30), vec3(0.42, 0.35, 0.17), close) * breeze;
  return aerial(col, th, z);
}

void main(){
  vec2 q = viewQ();
  vec3 rd = viewRay(q, pView.y);
  float th = rd.x / rd.z, y = rd.y / rd.z, px = pView.z;
  vec2 k = knoll(th);
  float eye = pView.x, bm = y + k.x, disc = bm * bm - 4.0 * k.y * eye;
  float yKnoll = -k.x - 2.0 * sqrt(k.y * eye);
  float b = valleyB(th), drop = DROP + pView.w;
  float zc = 158.0 + 14.0 * sin(2.9 * th + 1.0);
  float yCrest = b + RISE * zc - drop / zc;
  float lift = pView.w * 0.0020;
  float r0 = 0.112 + 0.024 * sin(2.3 * th - 1.2) + 0.005 * sin(8.3 * th + 0.4) - lift;
  float r1 = 0.096 + 0.030 * sin(2.6 * th + 0.8) + 0.004 * sin(7.1 * th + 2.0) - lift;
  float r2 = 0.058 + 0.013 * sin(3.4 * th + 2.6) + 0.003 * sin(12.0 * th) - 2.0 * lift;
  vec3 col = pMist;
  gl_FragDepth = 0.99999;

  if (y > min(r0, r1) - px) {
    col = sampleStageSkyLinear(rd);
    float hw = 1.0 - smoothstep(0.004, mix(0.085, 0.13, clamp(uHaze * 0.5, 0.0, 1.0)), rd.y);
    vec3 horizonFog = mix(uGroundFog.rgb, stageHaze(rd) + uGlow * 0.06, hw);
    col = mix(col, horizonFog, hw);
  }
  if (y < max(r0, r1) + 0.032 && y > yCrest - px) {
    // wooded slate hills: deepest along the crest, dissolving into the mist at their foot
    float weave = vn(vec2(th * 34.0 + 60.0 * y, y * 210.0)), leafy = vn(vec2(th * 150.0, y * 330.0));
    vec3 far = aerial(mix(pMist, pSlate, 0.62 * exp((y - r0) * 14.0)), th, 260.0);
    vec3 pine = aerial(pSlate * 0.62, th, 230.0);
    col = woods(col, th, y, r0 - 0.002, 88.0, 0.014, 0.18, 3.0, mix(far, pine, 0.45), pine, px);
    col = mix(col, far, edge(r0 - y, px));
    float field = ss(0.40, 0.60, weave), deep = 0.42 + 0.58 * exp((y - r1) * 17.0);
    vec3 hill = aerial(mix(pMist, pSlate, (0.74 + 0.20 * field + 0.16 * (leafy - 0.5)) * deep), th, 170.0);
    vec3 oak = aerial(mix(pSlate, pDeep * groundLight(0.3, 1.0), 0.25) * 0.50, th, 150.0);
    col = woods(col, th, y, r1 - 0.003, 58.0, 0.024, 0.10, 11.0, mix(hill, oak, 0.40), oak, px);
    col = mix(col, hill, edge(r1 - y, px));
    // copses step down the hillside into the haze
    float slope = r1 - r2;
    col = woods(col, th, y, r1 - 0.34 * slope + 0.006 * sin(9.0 * th + 1.0), 50.0, 0.017, 0.42, 23.0, mix(hill, oak, 0.34), mix(hill, oak, 0.80), px);
    col = woods(col, th, y, r1 - 0.70 * slope + 0.005 * sin(7.0 * th + 4.0), 44.0, 0.019, 0.46, 37.0, mix(hill, oak, 0.28), mix(hill, oak, 0.70), px);
    vec3 low = mix(mix(pMist, pSlate, 0.80), turf(0.25) * groundLight(0.3, 1.0), 0.42) * (0.90 + 0.20 * leafy);
    vec3 grove = mix(pDeep * 0.40 * groundLight(0.3, 1.0), pSlate * 0.6, 0.45);
    col = woods(col, th, y, r2 - 0.003, 40.0, 0.021, 0.30, 51.0, mix(low, grove, 0.45), mix(grove, pMist, 0.16), px);
    col = mix(col, mix(low, pMist, 0.55 * ss(0.0, 0.035, r2 - y)), edge(r2 - y, px));
    // a leafy belt in the crease between the sunlit hill and the mist
    vec3 belt = pDeep * 0.55 * groundLight(0.30, 1.0);
    col = woods(col, th, y, yCrest - 0.002, 40.0, 0.021, 0.34, 67.0, mix(belt * 2.0, pMist, 0.16), mix(belt, pMist, 0.18), px);
  }
  if (y < yCrest + px && y > yKnoll - px) {
    float bv = b - y;
    float z = (sqrt(bv * bv + 4.0 * RISE * drop) - bv) / (2.0 * RISE);
    col = mix(col, valley(th, min(z, zc), 1.0 / (RISE + drop / (z * z)), px, zc), edge(yCrest - y, px));
    gl_FragDepth = depthFromVz(z * 1.012 + 0.3, ZNEAR, ZFAR);
  }
  if (y < yKnoll + 9.0 * px) {
    float z = 2.0 * eye / (sqrt(max(disc, 0.0)) - bm);
    vec2 cell = bladeCell(px), at = vec2(th * z, z);
    float along = windAlong(at), gust = gustAt(along, at.x), sway = 0.75 * gust + 0.10 * sin(uTime * 3.8 + along * 1.8 + 9.0 * th);
    float cov = edge(yKnoll + (9.0 * fringe(th, y - yKnoll, 0.35 + 0.80 * gust, cell) - 0.5) * px - y, px);
    float g = grain(turfAt(th, z, 0.35), 2.0 * px);
    vec2 blade = sward(vec2(th, -EYE / z), vec2(1.1, 1.4) * cell, 1.3 + 0.6 * g, sway, px);
    float close = ss(0.10, 0.40, 1.0 - k.y * z * z / eye);
    vec3 turfCol = knollCol(at) * (0.76 + 0.48 * g) * mix(0.70, 1.0, close) * (1.0 + close * (1.0 - 0.6 * pSeason.y) * (1.10 * (blade.x - 0.42) + 0.35 * (blade.y - 0.5)));
    col = mix(col, air(turfCol, pMist, z), cov);
    if (cov > 0.5) gl_FragDepth = depthFromVz(z * 1.004 + 0.02, ZNEAR, ZFAR);
  }
  outColor = finish(col);
}
`;
var MEADOW_GRASS_VERT = VERTEX_HEADER + palette2("") + MEADOW_TERR_GLSL + MEADOW_PALETTE_GLSL + `
layout(location = 0) in vec3 aVert;      // x: side (-1..1), y: height t (0..1), z: spine fold
layout(location = 1) in vec4 aInstPos;   // x: worldX, y: worldZ, z: height, w: width
layout(location = 2) in vec4 aInstVar;   // x: yaw, y: lean, z: hueSeed, w: phase
out vec3 vColor;
void main(){
  meadowPalette();
  float elev = uWin.w, t = aVert.y, hue = aInstVar.z;
  vec2 xz = aInstPos.xy;
  vec3 ro = meadowCam(elev);
  float dist = xz.y;
  // blades sink into the knoll and take its colour long before they become sub-pixel teeth
  // while a few straw stems linger, so the standing grass thins out instead of ending
  float melt = ss(2.8, 8.0, dist - 4.2 * elev + 2.4 * (hue - 0.5) - 5.2 * ss(0.80, 0.98, hue));
  float bladeH = aInstPos.z * (1.0 + 0.5 * elev) * (1.0 - melt) * (1.0 - 0.45 * pSeason.y);
  float bladeW = aInstPos.w * (1.0 + 0.12 * dist) * (1.0 - 0.45 * melt);
  float along = windAlong(xz), gust = gustAt(along, xz.x);
  float flutter = sin(uTime * 3.8 + aInstVar.w * 28.0 + along * 1.8) * 0.28;
  float bend = (aInstVar.y + 0.22 + 0.24 * pSeason.x + 0.52 * gust + 0.14 * flutter) * t * t;
  vec2 right = vec2(cos(aInstVar.x), -sin(aInstVar.x));
  vec2 face = vec2(-right.y, right.x);
  float halfW = bladeW * (1.0 - t * sqrt(t));
  vec3 wp = vec3(xz.x, meadowH(xz) - 0.03 + bladeH * t * max(0.45, 1.0 - 0.32 * bend * bend), xz.y);
  wp.xz += right * (aVert.x * halfW) + face * (aVert.z * halfW * 0.42 + bend * bladeH * 0.35) + WIND * (bend * bladeH * 0.72);
  // painterly gradient: shaded emerald root, velvety body, sunlit translucent tip
  vec3 root = knollCol(xz);
  vec3 alb = mix(pDeep * mix(0.62, 1.10, pSeason.x), mix(pMid, pCrest, 0.35 * hue), ss(0.05, 0.70, t));
  alb = mix(alb, mix(pCrest, pGold, 0.5 * hue), 0.62 * ss(0.55, 1.0, t));
  float frost = max(pSeason.x * 0.34 * ss(0.30, 1.0, t), pSeason.y * (0.62 + 0.30 * t));
  alb = mix(alb, pSnow, frost);
  float side = 0.5 + 0.5 * dot(normalize(vec3(face.x, 0.9, face.y)), uKeyDir);
  vec3 col = alb * groundLight(t * (0.30 + 0.62 * side) + 0.26 * ss(2.0, 8.0, dist) + 0.10 * pSeason.x, 0.92);
  vec3 view = normalize(wp - ro);
  float back = max(dot(view, uKeyDir), 0.0);
  col += pKey * alb * t * t * (0.25 + 1.5 * back * back * back) * (1.0 - 0.7 * pSeason.y);
  vColor = air(mix(col, root, max(melt, 0.85 * ss(0.36, 0.0, t))), pMist, dist);
  gl_Position = projectWin(wp, ro, meadowTilt(elev), ZNEAR, ZFAR);
}
`;
var MEADOW_GRASS_FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + `
in vec3 vColor;
out vec4 outColor;
void main(){ outColor = finish(vColor); }
`;
var MEADOW_FLOWER_VERT = VERTEX_HEADER + palette2("") + MEADOW_TERR_GLSL + MEADOW_PALETTE_GLSL + `
layout(location = 0) in vec3 aVert;      // 3D flower cup vertex
layout(location = 1) in vec4 aInstPos;   // x: worldX, y: worldZ, z: stemH, w: scale
layout(location = 2) in vec4 aInstVar;   // x: yaw, y: colorIdx, z: phase, w: unused
out vec3 vColor;
void main(){
  meadowPalette();
  float elev = uWin.w;
  vec2 xz = aInstPos.xy;
  float gust = gustAt(windAlong(xz), xz.x);
  float sway = (0.14 + 0.34 * gust + 0.06 * sin(uTime * 3.1 + aInstVar.z * 20.0)) * aInstPos.z;
  float c = cos(aInstVar.x), s = sin(aInstVar.x);
  // blossoms sleep through autumn and winter and shrink away before they turn into sub-pixel dots
  float bloom = (1.0 - pSeason.x) * (1.0 - 0.75 * pSeason.z) * (1.0 - ss(4.5, 8.0, xz.y - 2.5 * elev));
  vec3 p = vec3(aVert.x * c - aVert.z * s, aVert.y, aVert.x * s + aVert.z * c) * aInstPos.w * bloom;
  vec3 wp = vec3(xz.x + WIND.x * sway + p.x, meadowH(xz) + aInstPos.z + p.y, xz.y + WIND.y * sway + p.z);
  float k = aInstVar.y;
  vec3 petal = k < 0.48 ? vec3(0.42, 0.30, 0.72) : k < 0.80 ? vec3(0.86, 0.66, 0.12) : vec3(0.80, 0.78, 0.72);
  petal = mix(vec3(0.80, 0.60, 0.12), petal, ss(0.18, 0.45, length(aVert.xz)));
  vColor = petal * (0.65 + 0.35 * clamp(aVert.y * 2.5 + 0.5, 0.0, 1.0)) * groundLight(0.62, 0.9);
  gl_Position = projectWin(wp, meadowCam(elev), meadowTilt(elev), ZNEAR, ZFAR);
}
`;
var MEADOW_FLOWER_FRAG = MEADOW_GRASS_FRAG;
var MEADOW_CYPRESS_VERT = VERTEX_HEADER + palette2("") + MEADOW_TERR_GLSL + MEADOW_PALETTE_GLSL + `
layout(location = 0) in vec3 aVert;      // lathe point: x/z on the unit circle, y: height t
layout(location = 1) in vec4 aInst;      // x: worldX, y: worldZ, z: height, w: radius
layout(location = 2) in vec4 aVar;       // x: hueSeed, y: lean, z: shrub, w: unused
out vec3 vColor;
void main(){
  meadowPalette();
  float elev = uWin.w, t = aVert.y;
  // every tier of every plant swells, shrinks and shifts on its own
  float tier = hash21(vec2(float(gl_VertexID) + 0.5, floor(aVar.x * 977.0)));
  float flame = (0.42 + 1.55 * sqrt(t)) * (1.0 - 0.94 * t * sqrt(t)), bush = sqrt(max(1.0 - t * t, 0.0)) * (0.80 + 0.20 * ss(0.0, 0.3, t));
  float wide = aInst.w * mix(flame * 0.74, bush, aVar.z) * mix(0.70, 1.30, tier) * (1.0 + aVar.z * (0.9 * tier - 0.35));
  float tall = t + (tier - 0.5) * mix(0.07, 0.62, aVar.z) * ss(0.0, 0.2, t) * step(t, 0.99);
  vec3 wp = vec3(aInst.x, valleyH(aInst.xy) - 0.15 - 0.22 * aVar.z * aInst.z, aInst.y);
  // crowns bow as the same fronts pass, rooted at the foot, then rock on their own
  float along = windAlong(aInst.xy), gust = sweepAt(along, windAcross(aInst.xy));
  float bow = mix(0.045, 0.110, aVar.z) * gust + mix(0.008, 0.022, aVar.z) * sin(uTime * 2.3 + aVar.x * 17.0 - along * 0.4);
  wp += vec3(aVert.x * wide + aVar.y * t * t * aInst.z, tall * aInst.z, aVert.z * wide);
  wp.xz += WIND * (bow * t * t * aInst.z);
  vec3 n = normalize(vec3(aVert.x, 0.18 + mix(0.5, 1.3, aVar.z) * t * t + 0.5 * (tier - 0.5), aVert.z));
  float sun = max(dot(n, normalize(uKeyDir + vec3(0.0, 0.0, -0.35))), 0.0);
  // evergreens stay the dark anchor of every season
  vec3 alb = mix(vec3(0.016, 0.058, 0.036), vec3(0.030, 0.080, 0.042), aVar.x);
  alb = mix(alb, mix(pDeep, pMid, (0.25 + 0.75 * t) * aVar.x) * 0.80, aVar.z);
  alb *= mix(0.62, 0.40, aVar.z) + mix(0.76, 1.20, aVar.z) * tier; // needles catch and lose the light tier by tier
  alb = mix(alb, pSnow, (0.12 * pSeason.x + 0.22 * pSeason.y) * ss(0.35, 0.95, n.y + 0.5 * aVert.x + 0.3 * t));
  vec3 col = alb * (pKey * (0.07 + 1.70 * sun * sun) + pSky * (0.45 + 0.75 * t)) * mix(1.0, ss(-0.15, 0.75, t), 0.75 * aVar.z);
  vColor = air(col, pMist, aInst.y);
  gl_Position = projectWin(wp, meadowCam(elev), meadowTilt(elev), ZNEAR, ZFAR);
}
`;
var MEADOW_CYPRESS_FRAG = MEADOW_GRASS_FRAG;
var MEADOW_SHADOW_VERT = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + MEADOW_TERR_GLSL + `
layout(location = 0) in vec2 aQuad;
layout(location = 1) in vec4 aInst;
layout(location = 2) in vec4 aVar;
out vec2 vUv;
out float vFade;
void main(){
  float elev = uWin.w, along = 0.5 + 0.5 * aQuad.y;
  vec2 away = -normalize(uKeyDir.xz + vec2(0.0, 1e-4));
  float reach = aInst.z * min(length(uKeyDir.xz) / max(uKeyDir.y, 0.05), 3.4);
  vec2 xz = aInst.xy + away * (along * reach - 0.2) + vec2(-away.y, away.x) * aQuad.x * max(1.35 * aInst.w, 0.0055 * aInst.y);
  vec3 wp = vec3(xz.x, valleyH(xz) + 0.03, xz.y);
  vUv = vec2(aQuad.x, along);
  vFade = 0.62 * (1.0 - 0.75 * ss(80.0, 135.0, aInst.y)) * (1.0 - 0.85 * uAtmosphereExt.y) * (1.0 - 0.7 * uMisc.y);
  gl_Position = projectWin(wp, meadowCam(elev), meadowTilt(elev), ZNEAR, ZFAR);
}
`;
var MEADOW_SHADOW_FRAG = GL3_COMMON_HEADER + `
in vec2 vUv;
in float vFade;
out vec4 outColor;
void main(){
  float w = 0.30 + 0.70 * ss(1.0, 0.25, vUv.y);
  float a = vFade * ss(1.0, 0.45, abs(vUv.x) / w) * ss(1.0, 0.35, vUv.y);
  outColor = vec4(mix(vec3(1.0), vec3(0.42, 0.52, 0.62), a), 1.0);
}
`;
var MOTE_VERT = GL3_COMMON_HEADER + [
  "layout(location = 0) in vec2 aQuad;",
  // -1..1 billboard quad
  "layout(location = 1) in vec4 aInstPos;",
  // x, baseY, z, size
  "layout(location = 2) in vec4 aInstVar;",
  // x: phase, y: speed, z: amp, w: tint
  "uniform vec3 uCamPos;",
  "uniform float uTilt;",
  "uniform float uZFar;",
  "out vec2 vUv;",
  "out float vBlink;",
  "out float vTint;",
  "void main(){",
  "  float ph = aInstVar.x * 40.0 + uTime * aInstVar.y;",
  "  vec3 wp = vec3(",
  "    aInstPos.x + sin(ph * 0.7) * aInstVar.z,",
  "    aInstPos.y + cos(ph * 0.9) * (aInstVar.z * 0.55),",
  "    aInstPos.z + sin(ph * 0.5 + 1.3) * aInstVar.z",
  "  );",
  "  vec4 clip = projectWin(wp, uCamPos, uTilt, 0.15, uZFar);",
  "  float pxScale = aInstPos.w * (1.0 + 0.6 * uMisc.y);",
  "  float wCss = max(1.0, uRes.x / uDpr);",
  "  float hCss = max(1.0, uRes.y / uDpr);",
  "  clip.xy += aQuad * vec2(2.0 * F * uWin.y / wCss, 2.0 * F * uWin.y / hCss) * pxScale;",
  "  gl_Position = clip;",
  "  vUv = aQuad;",
  "  vBlink = ss(0.05, 1.0, sin(uTime * (0.9 + aInstVar.y * 1.4) + aInstVar.x * 55.0));",
  "  vTint = aInstVar.w;",
  "}"
].join("\n");
var MOTE_FRAG = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + [
  "in vec2 vUv;",
  "in float vBlink;",
  "in float vTint;",
  "out vec4 outColor;",
  "void main(){",
  "  float r2 = dot(vUv, vUv);",
  "  if (r2 > 1.0) discard;",
  "  float glow = exp(-r2 * 4.8);",
  "  float night = uMisc.y;",
  "  // fireflies sleep through winter; only faint drifting glints remain over snow",
  "  float awake = 1.0 - 0.94 * ss(0.20, 0.55, uWeatherEnv.y);",
  "  vec3 firefly = mix(vec3(1.0, 0.84, 0.28), vec3(0.75, 1.0, 0.35), vTint) * glow * (0.35 + 0.85 * vBlink) * night * 1.35 * awake;",
  "  vec3 pollen = vec3(1.0, 0.96, 0.82) * exp(-r2 * 9.0) * (0.2 + 0.4 * vBlink) * (1.0 - night) * 0.42;",
  "  outColor = vec4(firefly + pollen, 1.0);",
  "}"
].join("\n");

// src/companion-stage/geometry-city.ts
var CITY_CAMERA = { eye: 21, climb: 8, gaze: 0.35, lift: 0.045, near: 0.4, far: 260 };
var CITY_AVENUE = { x: -5.2, lean: 0.06, sway: 4, rate: 0.035, phase: 0.3, half: 1.75 };
var CITY_SHORE = 126;
var CITY_DOME = { x: 8.2, z: 18.9, base: 3.45, rim: 2.55, height: 2.15 };
var CITY_PLUMES = [[5.4, 1.3, 27, 0.95], [-7, 1.6, 28.6, 0.6], [-5.6, 5.3, 20.8, 0.5]];
var CITY_STYLE = { glass: 0, fins: 1, ribbon: 2, punched: 3, plant: 4, pavement: 5, mast: 6, unit: 7, retail: 8 };
function avenueX(z) {
  return CITY_AVENUE.x + CITY_AVENUE.lean * z + CITY_AVENUE.sway * Math.sin(CITY_AVENUE.rate * z + CITY_AVENUE.phase);
}
function mulberry323(seed) {
  let a = seed >>> 0;
  return () => {
    a = a + 1831565813 >>> 0;
    let t = Math.imul(a ^ a >>> 15, 1 | a);
    t = t + Math.imul(t ^ t >>> 7, 61 | t) ^ t;
    return ((t ^ t >>> 14) >>> 0) / 4294967296;
  };
}
function buildCityBlockMesh() {
  const ring = [
    [-1, -1, 0],
    [1, -1, 0],
    [1, -1, 1],
    [1, 1, 1],
    [1, 1, 0],
    [-1, 1, 0],
    [-1, 1, 1],
    [-1, -1, 1]
  ];
  const k = Math.SQRT1_2;
  const normals = [[0, -1], [k, -k], [1, 0], [k, k], [0, 1], [-k, k], [-1, 0], [-k, -k]];
  const data = [], idx = [];
  ring.forEach((from, i) => {
    const to = ring[(i + 1) % 8], [nx, nz] = normals[i], b = i * 4;
    for (const [corner, y] of [[from, 0], [to, 0], [to, 1], [from, 1]]) data.push(corner[0], y, corner[1], corner[2], nx, 0, nz);
    idx.push(b, b + 1, b + 2, b, b + 2, b + 3);
  });
  for (const [x, z, axis] of ring) data.push(x, 1, z, axis, 0, 1, 0);
  for (let i = 1; i < 7; i++) idx.push(32, 32 + i, 33 + i);
  return { data: new Float32Array(data), idx: new Uint16Array(idx), triCount: idx.length / 3 };
}
function buildCityDomeMesh() {
  const { base, rim, height } = CITY_DOME, sides = 48;
  const bands = [
    [base * 1.16, 0.1, base * 1.02, 0.34, 1],
    [base * 1.02, 0.34, (base + rim) * 0.52, height * 0.62, 0],
    [(base + rim) * 0.52, height * 0.62, rim, height, 0],
    [rim, height, rim * 0.9, height, 1],
    [rim * 0.9, height, rim * 0.88, height - 0.34, 2],
    [rim * 0.88, height - 0.34, rim * 0.5, height - 0.16, 3],
    [rim * 0.5, height - 0.16, 1e-3, height - 0.06, 3]
  ];
  const data = [], idx = [];
  for (const [r0, y0, r1, y1, part] of bands) {
    const first = data.length / 7, len = Math.hypot(r1 - r0, y1 - y0), nr = (y1 - y0) / len, ny = (r0 - r1) / len;
    for (let i = 0; i <= sides; i++) {
      const a = i / sides * Math.PI * 2, c = Math.cos(a), s = Math.sin(a);
      const tag = 2 * part + i / sides;
      data.push(c * r0, y0, s * r0, tag, c * nr, ny, s * nr, c * r1, y1, s * r1, tag, c * nr, ny, s * nr);
    }
    for (let i = 0; i < sides; i++) {
      const p = first + i * 2;
      idx.push(p, p + 2, p + 1, p + 1, p + 2, p + 3);
    }
  }
  return { data: new Float32Array(data), idx: new Uint16Array(idx), triCount: idx.length / 3 };
}
var S = CITY_STYLE;
var HEROES = {
  "-1,0,0": [
    { at: [0.4, 0.4], tower: { w: 6.4, d: 6, h: 5.4, style: S.ribbon } }
  ],
  "1,0,0": [
    { at: [0.36, 0.52], tower: { w: 5.6, d: 5.6, h: 3.4, style: S.punched } },
    { at: [0.86, 0.3], tower: { w: 3, d: 4.4, h: 6.4, style: S.glass, chamfer: 0.4 } }
  ],
  "-1,1,0": [
    { at: [0.26, 0.42], tower: { w: 3.6, d: 6.2, h: 4.6, style: S.punched } },
    { at: [0.86, 0.46], tower: { w: 5.6, d: 6.6, h: 14.6, style: S.fins } }
  ],
  "1,1,0": [
    { at: [0.13, 0.62], tower: { w: 2, d: 5, h: 2.6, style: S.retail } }
  ],
  "-1,2,0": [
    { at: [0.34, 0.5], tower: { w: 5.4, d: 5.6, h: 13.2, style: S.ribbon, chamfer: 1.35, podium: 1.6 } },
    { at: [0.86, 0.24], tower: { w: 3, d: 4, h: 5.2, style: S.punched } },
    { at: [0.84, 0.74], tower: { w: 3.2, d: 4.2, h: 8, style: S.glass, steps: [[0.7, 0.7]] } }
  ],
  "1,2,0": [
    { at: [0.42, 0.44], tower: { w: 7, d: 6.2, h: 11.4, style: S.ribbon, chamfer: 1.5, podium: 1.3 } },
    { at: [0.95, 0.5], tower: { w: 2.2, d: 7.6, h: 4, style: S.fins } }
  ],
  "-1,3,0": [
    { at: [0.24, 0.4], tower: { w: 4.4, d: 5.2, h: 9, style: S.punched } },
    { at: [0.86, 0.6], tower: { w: 5, d: 5.2, h: 21.6, style: S.glass, steps: [[0.72, 0.86]] } }
  ],
  "1,3,0": [
    { at: [0.18, 0.42], tower: { w: 3.8, d: 5, h: 7.8, style: S.fins } },
    { at: [0.88, 0.56], tower: { w: 5.2, d: 5, h: 23.4, style: S.glass, slant: 1.5, podium: 2, yaw: 0.1 } }
  ]
};
var CITY_ROWS = [
  [4, 12.6],
  [14.6, 24.8],
  [26.6, 36.6],
  [38.6, 48.6],
  [50.2, 60.6],
  [62.4, 72],
  [74.2, 84],
  [85.8, 95.2],
  [97.2, 107],
  [108.8, 119.6]
];
var foregroundRows = 6;
var blockPitch = 9;
var firstStreet = CITY_ROWS[0][0] - 1;
var approach = Array.from({ length: foregroundRows }, (_, i) => firstStreet - i * blockPitch);
var CITY_STREETS = [
  ...CITY_ROWS.slice(0, -1).map(([, end], i) => (end + CITY_ROWS[i + 1][0]) / 2),
  ...approach
];
function generateCityLayout() {
  const rnd = mulberry323(2612231);
  const parts = [], volumes = [];
  const vents = [];
  const beacons = [];
  let owner = 0;
  const toWorld = (a, b) => [avenueX(b) + a, b - CITY_AVENUE.lean * a];
  function part(x, y, z, w, h, d, yaw, style, seed, chamfer = 0, slant = 0) {
    const p = { x, y, z, w, d, h, yaw, style, seed, chamfer, slant, plant: [0, 0, 0, 0], canopy: owner, shade: [0, 0, 0, 0] };
    parts.push(p);
    return p;
  }
  function roof(host, detail) {
    const top = host.y + host.h, c = Math.cos(host.yaw), s = Math.sin(host.yaw);
    const place = (lx, lz) => [host.x + lx * c + lz * s, host.z - lx * s + lz * c];
    const span = Math.min(host.w, host.d);
    if (span < 1.6 || host.slant) return;
    const pw = host.w * (0.3 + 0.22 * rnd()), pd = host.d * (0.28 + 0.22 * rnd());
    const ox = (host.w - pw) * (rnd() - 0.5) * 0.46, oz = (host.d - pd) * (rnd() - 0.5) * 0.46;
    host.plant = [ox, oz, pw / 2, pd / 2];
    const [px, pz] = place(ox, oz);
    part(px, top - 0.16, pz, pw, 0.86, pd, host.yaw, S.plant, rnd(), Math.min(host.chamfer * 0.3, pw * 0.2));
    if (detail < 1) return;
    const coolers = Math.floor(3 + (detail > 2 ? 6 : 0) + 5 * rnd() * detail);
    const inRow = Math.min(coolers - 2, Math.floor(host.w * 0.56 / 0.72)), row = rnd() < 0.5 ? 1 : -1;
    for (let i = 0; i < coolers; i++) {
      const tidy = i < inRow;
      const lx = tidy ? (i + 0.5) / inRow * host.w * 0.56 - host.w * 0.28 : (rnd() - 0.5) * (host.w - 1.4);
      const lz = tidy ? row * (host.d / 2 - 0.62) : (rnd() - 0.5) * (host.d - 1.4);
      const size = tidy ? 0.38 : 0.26 + 0.26 * rnd();
      if (Math.abs(lx - ox) < pw / 2 + size * 0.7 && Math.abs(lz - oz) < pd / 2 + size * 0.7) continue;
      const [ux, uz] = place(lx, lz);
      part(ux, top - 0.18, uz, size * (1 + (tidy ? 0.25 : 0.7) * rnd()), tidy ? 0.42 : 0.3 + 0.22 * rnd(), size, host.yaw, S.unit, rnd());
      if (rnd() < 0.3) vents.push([ux, top + 0.2, uz, size]);
    }
  }
  function tower(x, z, yaw, t, detail) {
    owner++;
    const seed = rnd(), turn = yaw + (t.yaw ?? 0), r = (t.w + t.d) / 4;
    volumes.push({ x, z, r, h: t.h, owner });
    const kerb = 2 * (Math.abs(x - avenueX(z)) - CITY_AVENUE.half - 0.15);
    if (t.podium) part(x, 0, z, Math.min(t.w * 1.22, kerb), t.podium, t.d * 1.2, yaw, S.retail, rnd());
    let y = 0, w = t.w, d = t.d, cut = t.chamfer ?? 0;
    const steps2 = t.steps ?? [];
    for (let i = 0; i <= steps2.length; i++) {
      const end = i < steps2.length ? t.h * steps2[i][1] : t.h;
      const body = part(x, y, z, w, end - y, d, turn, t.style, seed, cut, i === steps2.length ? t.slant ?? 0 : 0);
      if (body.slant) body.plant = [0, 0, 0, -1];
      if (i === steps2.length) roof(body, detail);
      if (i < steps2.length) {
        y = end;
        w *= steps2[i][0];
        d *= steps2[i][0];
        cut *= steps2[i][0];
      }
    }
    if (t.mast) {
      part(x, t.h, z, 0.16, t.mast, 0.16, turn, S.mast, seed);
      beacons.push([x, t.h + t.mast + 0.1, z, 0.22]);
    } else if (t.h > 16) beacons.push([x + w * 0.3, t.h + 0.75, z, 0.17]);
  }
  function height(x, b, side) {
    const core = Math.exp(-(((b - 58) / 30) ** 2)), quay = b > 94 ? 0.45 : 1;
    const spire = rnd() ** 2.6;
    const vista = Math.exp(-(((x - avenueX(b)) / 9) ** 2)) * (b > 60 ? 0.52 : 0.16);
    const near = b < 26 ? 0.42 : b < 38 ? 0.62 : 1;
    return (4 + 5 * rnd() + core * (4.5 + 13.5 * spire) + 3.2 * spire * (side > 0 ? 1.2 : 0.9)) * (1 - vista) * quay * near;
  }
  function fill(block, b, side, yaw, detail) {
    const width = block.a1 - block.a0, depth = block.b1 - block.b0;
    const cols = width > 8.6 ? 2 : 1 + (rnd() < 0.5 ? 1 : 0), rows = rnd() < 0.72 ? 2 : 1;
    let ca = block.a0;
    for (let i = 0; i < cols; i++) {
      const cw = i === cols - 1 ? block.a1 - ca : width * (0.38 + 0.24 * rnd());
      let cb = block.b0;
      const lots = cols === 1 && rows === 1 ? 1 : rnd() < 0.2 ? 1 : rows;
      for (let j = 0; j < lots; j++) {
        const cd = j === lots - 1 ? block.b1 - cb : depth * (0.36 + 0.28 * rnd());
        const [x, z] = toWorld(ca + cw / 2, cb + cd / 2);
        const h = height(x, b, side), lot = Math.min(cw, cd);
        const slim = h > 15 ? 0.74 : 0.86;
        const w = Math.min(cw * (slim + 0.08 * rnd()), h > 15 ? 5.4 : 9), d = Math.min(cd * (slim + 0.08 * rnd()), h > 15 ? 5.4 : 9);
        const pick = rnd();
        const style = h > 13 ? pick < 0.52 ? S.glass : pick < 0.8 ? S.ribbon : S.fins : pick < 0.26 ? S.glass : pick < 0.52 ? S.ribbon : pick < 0.7 ? S.fins : S.punched;
        const spec = { w, d, h, style };
        if (h > 8 && rnd() < 0.34) spec.chamfer = lot * (0.08 + 0.14 * rnd());
        if (h > 10 && rnd() < 0.55) spec.steps = rnd() < 0.4 ? [[0.8, 0.52 + 0.1 * rnd()], [0.72, 0.84]] : [[0.62 + 0.2 * rnd(), 0.66 + 0.2 * rnd()]];
        else if (h > 16 && style === S.glass && rnd() < 0.5) spec.slant = 0.6 + 0.8 * rnd();
        if (h > 9 && rnd() < 0.5) spec.podium = 1.2 + 1.2 * rnd();
        if (h > 19 && rnd() < 0.5) spec.mast = 2 + 2.6 * rnd();
        tower(x, z, yaw + (rnd() - 0.5) * 0.05, spec, detail);
        cb += cd;
      }
      ca += cw;
    }
  }
  CITY_ROWS.forEach(([b0, b1], row) => {
    const b = (b0 + b1) / 2, slope = CITY_AVENUE.lean + CITY_AVENUE.sway * CITY_AVENUE.rate * Math.cos(CITY_AVENUE.rate * b + CITY_AVENUE.phase);
    for (const side of [-1, 1]) {
      let edge = CITY_AVENUE.half + 0.1;
      for (let col = 0; col < 14; col++) {
        const width = col === 0 ? 10.4 : 7.4 + 4.4 * rnd();
        const near = side * edge, far = side * (edge + width);
        const block = { a0: Math.min(near, far), a1: Math.max(near, far), b0, b1 };
        edge += width + 1.9;
        const [x, z] = toWorld((block.a0 + block.a1) / 2, b);
        if (Math.abs(x) - width / 2 > 1.05 * z + 11) break;
        const yaw = Math.atan(slope) + (col ? (rnd() - 0.5) * 0.07 : 0);
        owner++;
        part(x, 0, z, width, 0.09, b1 - b0, yaw, S.pavement, rnd(), 0.5);
        const hero = HEROES[`${side},${row},${col}`];
        const detail = z < 34 ? 1.4 : z < 62 ? 1 : 0;
        if (hero) {
          for (const { at, tower: spec } of hero) {
            const across = side > 0 ? block.a0 + at[0] * width : block.a1 - at[0] * width;
            const [hx, hz] = toWorld(across, b0 + at[1] * (b1 - b0));
            tower(hx, hz, yaw, spec, detail * 1.5);
          }
        } else fill(block, b, side, yaw, detail);
      }
    }
  });
  for (const [x, z, w, h, style] of [
    [-8.5, 88, 3.4, 26.5, S.glass],
    [12.5, 96, 3.2, 29.5, S.glass],
    [17.5, 90, 3.6, 24.5, S.fins],
    [23, 104, 3.2, 27, S.glass],
    [-13, 99, 3.4, 23.5, S.ribbon],
    [-22, 92, 3.8, 28, S.glass],
    [30, 88, 4, 25, S.ribbon],
    [-33, 100, 3.6, 25.5, S.glass],
    [41, 98, 3.8, 28.5, S.glass]
  ]) tower(x, z, 0.12 + (rnd() - 0.5) * 0.3, { w, d: w * (0.9 + 0.3 * rnd()), h, style, slant: rnd() < 0.4 ? 0.9 : 0, mast: rnd() < 0.35 ? 2.4 : 0 }, 0);
  for (const [row, street] of approach.entries()) {
    const b = street - blockPitch / 2, yaw = Math.atan(CITY_AVENUE.lean);
    for (const side of [-1, 1]) {
      const width = side < 0 ? 8 : 16;
      const edge = CITY_AVENUE.half + 0.12;
      const [x, z] = toWorld(side * (edge + width / 2), b);
      owner++;
      part(x, 0, z, width, 0.09, blockPitch - 2, yaw, S.pavement, rnd(), 0.42);
      for (let lot = 0; lot < width / 4; lot++) {
        const split = (lot + row) % 3 === 1;
        const across = side * (edge + 2 + lot * 4);
        for (const offset of split ? [-1.65, 1.65] : [0]) {
          const [tx, tz] = toWorld(across, b + offset + (rnd() - 0.5) * 0.28);
          const style = rnd() < 0.35 ? S.retail : rnd() < 0.5 ? S.glass : S.ribbon;
          tower(tx, tz, yaw, {
            w: 2.7 + 0.65 * rnd(),
            d: split ? 2.7 : 4.6 + 1.4 * rnd(),
            h: 1.6 + 5.4 * rnd(),
            style,
            chamfer: 0.13 + 0.35 * rnd(),
            steps: rnd() < 0.45 ? [[0.75, 0.58]] : []
          }, 1);
        }
      }
    }
  }
  return { parts, volumes, vents, beacons, owner };
}
var SUN_HEADINGS = [[-0.744, 0.669], [-0.375, 0.927]];
function occluder(p, volumes) {
  let best = 0, found = [0, 1e4, 0, 0];
  const mid = p.y + p.h * 0.55;
  for (const v of volumes) {
    if (v.owner === p.canopy || v.h < p.y + 1.5) continue;
    const dx = v.x - p.x, dz = v.z - p.z;
    let score = 0;
    for (const [sx, sz] of SUN_HEADINGS) {
      const along = dx * sx + dz * sz, off = Math.abs(dx * sz - dz * sx), reach = v.r + (p.w + p.d) / 4;
      if (along <= v.r || off > reach) continue;
      score += Math.max(0, v.h - mid - along * 0.45) * (1 - off / reach);
    }
    if (score > best) {
      best = score;
      found = [v.x, v.z, v.r, v.h];
    }
  }
  return found;
}
function generateCityInstances() {
  const { parts, volumes, vents, beacons, owner } = generateCityLayout();
  for (const p of parts) {
    p.shade = occluder(p, volumes);
    let sum = 0, weight = 0;
    for (const v of volumes) {
      if (v.owner === p.canopy) continue;
      const k = Math.exp(-((v.x - p.x) ** 2 + (v.z - p.z) ** 2) / 90);
      sum += v.h * k;
      weight += k;
    }
    p.canopy = weight > 0.05 ? sum / weight : 0;
  }
  const { eye } = CITY_CAMERA;
  const range2 = (p) => Math.hypot(p.x, eye - p.y - p.h, p.z) - 0.5 * Math.max(p.w, p.d);
  parts.sort((p, q) => range2(p) - range2(q));
  const pack = (pick) => new Float32Array(parts.flatMap(pick));
  const rnd = mulberry323(2612232);
  const lPos = [], lVar = [];
  const light = (pos, ...v) => {
    lPos.push(...pos);
    lVar.push(...v);
  };
  for (const b of beacons) light(b, 0, 0, rnd(), rnd());
  const start = firstStreet - foregroundRows * blockPitch, run = 121 - start;
  for (let i = 0; i < Math.ceil(run * 1.12); i++) {
    const away = i % 2, lane = (away ? 1 : -1) * (0.38 + 0.52 * (i % 3) + 0.08 * (rnd() - 0.5));
    light([lane, 0.1, start, 0.085 + 0.03 * rnd()], away ? 2 : 1, 1.1 + 1.1 * rnd(), rnd(), run);
  }
  CITY_STREETS.forEach((street, row) => {
    const span = street <= firstStreet ? 32 : 40 + row * 14, cars = Math.round(9 + 4 * rnd());
    for (let i = 0; i < cars; i++) {
      const away = i % 2;
      light([street + (away ? 0.36 : -0.36), 0.1, -span / 2, 0.08 + 0.02 * rnd()], away ? 4 : 3, 0.8 + 0.9 * rnd(), rnd(), span);
    }
  });
  const breathing = [...CITY_PLUMES, ...vents.filter((v) => v[2] > 9).sort((p, q) => p[2] - q[2]).filter((_, i) => i % 4 === 0).slice(0, 7)];
  for (const [x, y, z, size] of breathing) for (let i = 0; i < 6; i++) light([x, y, z, 0.3 + size], 5, 0.075 + 0.01 * rnd(), i / 6 + 0.05 * rnd(), rnd());
  return {
    blockN: parts.length,
    towers: owner,
    pos: pack((p) => [p.x, p.y, p.z, p.h]),
    dims: pack((p) => [p.w, p.d, p.seed, p.style]),
    form: pack((p) => [p.yaw, p.chamfer, p.slant, p.canopy]),
    plant: pack((p) => p.plant),
    shade: pack((p) => p.shade),
    domePos: new Float32Array([CITY_DOME.x, 0, CITY_DOME.z, 1]),
    lightN: lPos.length / 4,
    lPos: new Float32Array(lPos),
    lVar: new Float32Array(lVar)
  };
}

// src/companion-stage/shader-city.ts
var float = (n) => Number.isInteger(n) ? `${n}.0` : String(n);
var CITY_CAM_GLSL = `
const vec2 CITY_CLIP = vec2(${float(CITY_CAMERA.near)}, ${float(CITY_CAMERA.far)});
vec3 cityEye(){ return vec3(0.0, ${float(CITY_CAMERA.eye)} + ${float(CITY_CAMERA.climb)} * uWin.w, 0.0); }
// Lens centre, then sine and cosine of the pitch. The horizon keeps its place in a frame of any shape.
vec3 cityLens(){
  float tall = uRes.y / uDpr / uWin.y;
  return vec3(0.5 * tall - HOR, normalize(vec2((${float(CITY_CAMERA.gaze)} + ${float(CITY_CAMERA.lift)} * uWin.w) * tall, F)));
}
vec4 cityProject(vec3 p){
  vec3 v = p - cityEye(), lens = cityLens();
  return projectWin(vec3(v.x, lens.z * v.y + lens.y * v.z, lens.z * v.z - lens.y * v.y), vec3(0.0), lens.x, CITY_CLIP.x, CITY_CLIP.y);
}
vec3 cityRay(vec2 q){
  vec3 lens = cityLens(); float y = q.y - lens.x;
  return normalize(vec3(q.x, y * lens.z - F * lens.y, y * lens.y + F * lens.z));
}
float avenueX(float z){ return ${float(CITY_AVENUE.x)} + ${float(CITY_AVENUE.lean)} * z + ${float(CITY_AVENUE.sway)} * sin(${float(CITY_AVENUE.rate)} * z + ${float(CITY_AVENUE.phase)}); }
`;
function cityPrecipView(frame) {
  const elev = frame.win[3], tall = frame.h / frame.dpr / frame.win[1];
  return {
    camera: [0, CITY_CAMERA.eye + CITY_CAMERA.climb * elev, 0],
    lens: [(0.5 + CITY_CAMERA.gaze + CITY_CAMERA.lift * elev) * tall - horizon, CITY_CAMERA.near, CITY_CAMERA.far]
  };
}
var CITY_LIGHT_GLSL = `
const vec3 LUMA = vec3(0.2126, 0.7152, 0.0722);
vec3 cityTone(vec3 c){ float over = max(c.b - c.g, 0.0); return vec3(c.r * 0.97, c.g + 0.08 * over, c.b - 0.60 * over); }
// 1 while the sun is near the horizon, read from how much redder than blue the haze is.
float cityLow(){ return ss(0.15, 0.60, 1.0 - uStageFog.b / max(uStageFog.r, 1e-3)); }
// 1 in the blue hour, once that sun has set: the air cools while the horizon still glows.
float cityBlue(){ return cityLow() * ss(0.10, 0.45, uMisc.y); }
vec3 cityHaze(){
  vec3 c = cityTone(uStageFog.rgb); float l = dot(c, LUMA);
  c = mix(c, l * mix(vec3(1.02, 0.94, 0.78), vec3(1.42, 1.80, 1.86), cityBlue()), 0.96 * cityLow());
  return c + vec3(0.034, 0.048, 0.046) * uMisc.y * (1.0 - cityLow());
}
// Mist glows warm towards a low sun and turns slate away from it.
vec3 cityHaze(vec2 way, vec2 sun){
  float k = ss(0.84, 1.0, dot(normalize(way), normalize(sun + vec2(1e-4))));
  return cityHaze() * mix(vec3(1.0), mix(vec3(0.76, 0.96, 1.06), mix(vec3(1.16, 1.0, 0.82), vec3(1.28, 1.0, 0.88), cityBlue()), k), cityLow());
}
vec3 cityAmbient(){
  vec3 c = cityTone(uAmb);
  return mix(c, dot(c, LUMA) * vec3(0.74, 1.05, 1.10), 0.78) * (1.0 + 0.35 * uAtmosphereExt.y + 0.70 * cityLow() + 0.45 * uMisc.y);
}
vec3 cityKey(){ return uKeyCol * (1.0 - 0.55 * uAtmosphereExt.y); }
// How much of the city has its lights on.
float cityLamps(){ return clamp(max(max(uMisc.y, 0.42 * cityLow() + 0.50 * cityBlue()), max(0.44 * uAtmosphereExt.y, 0.66 * uWeatherEnv.z)) + 0.12, 0.0, 1.0); }
vec3 cityAir(vec3 col, vec3 haze, float dist, float y){
  float k = dist * 0.0086 * (1.0 + 0.36 * uAtmosphereExt.y + 1.6 * uAtmosphereExt.x) * mix(1.12, 0.84, ss(0.0, 30.0, y));
  return mix(col, haze, 1.0 - exp(-k * k)) + vec3(0.42, 0.52, 0.76) * uWeatherEnv.w * 0.55;
}
`;
var STRIPE_GLSL = `
float stripeSum(float x, float gap){ return floor(x) * (1.0 - gap) + clamp(fract(x) - 0.5 * gap, 0.0, 1.0 - gap); }
float stripe(float x, float w, float gap){ return clamp((stripeSum(x + 0.5 * w, gap) - stripeSum(x - 0.5 * w, gap)) / w, 0.0, 1.0); }
`;
var SNOW_GLSL = `
const vec3 SNOW = vec3(0.52, 0.60, 0.645);
// Lit snow: fuller where the drift is deep, and it carries the glow of a low sun that dark roofs swallow.
vec3 snowTone(float deep){ return SNOW * (0.76 + 0.40 * deep) * (1.0 + 0.22 * cityLow()); }
// Drifts combed by one wind, 0..1 around a half, in ground coordinates. Detail finer than a pixel fades to its mean.
float drift(vec2 p, float px){
  if (uWeatherEnv.y < 0.01) return 0.0;
  vec2 q = vec2(0.82 * p.x + 0.57 * p.y, 0.82 * p.y - 0.57 * p.x);
  float broad = vn(q * vec2(0.55, 1.8)), comb = mix(0.5, vn(q * vec2(1.7, 5.4) + 7.3), ss(0.22, 0.06, px)), grain = mix(0.5, vn(q * vec2(7.0, 15.0) + 3.1), ss(0.08, 0.02, px));
  return 0.5 + 1.30 * (0.50 * broad + 0.32 * comb + 0.18 * grain - 0.5);
}
// Share of a spot lying white. hold: 0 blown bare, 1 sheltered. Deeper snow lowers the bar, and edges thin out to a dusting.
float lying(float hold, float px){
  float bar = mix(0.86, 0.44, uWeatherEnv.y), soft = 0.17 + 0.5 * min(px, 0.4);
  return ss(0.01, 0.15, uWeatherEnv.y) * mix(0.16 * uWeatherEnv.y, 0.92, ss(bar - soft, bar + soft, hold));
}
`;
var CITY_BASE_FRAG = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS + CITY_CAM_GLSL + CITY_LIGHT_GLSL + STRIPE_GLSL + SNOW_GLSL + `
out vec4 outColor;
const float SHORE = ${float(CITY_SHORE)};
const vec3 LAMP = vec3(1.0, 0.56, 0.20);
vec3 citySky(vec3 rd, vec3 haze){
  vec3 sky = sampleStageSkyLinear(vec3(rd.x, max(rd.y, 0.002), rd.z));
  // The mist bank the skyline stands in: thick at the waterline, gone above the towers.
  float bank = exp(-max(rd.y, 0.0) * mix(9.0, 6.0, uAtmosphereExt.y)), blue = cityBlue();
  sky = mix(sky, cityTone(sky), 0.7 * bank);
  sky = mix(sky, dot(sky, LUMA) * mix(vec3(1.10, 1.0, 0.86), vec3(0.74, 1.10, 1.34), blue), cityLow() * mix(0.35, 0.88, blue));
  return mix(sky, haze, 0.90 * bank * bank + 0.10 * bank);
}
float crossStreet(float b){
  float d = 1e3;
${CITY_STREETS.map((b) => `  d = min(d, abs(b - ${float(+b.toFixed(2))}));`).join("\n")}
  return d;
}
void main(){
  vec3 rd = cityRay(viewQ()), ro = cityEye(), sun = stageSunDir(), haze = cityHaze(rd.xz, sun.xz);
  float night = uMisc.y, lamps = cityLamps(), low = cityLow();
  // Light pooled over the roofs, and the sun's own warmth in the mist.
  haze += LAMP * 0.05 * lamps * night + uGlow * low * (1.0 - cityBlue()) * 0.16 * pow(max(dot(rd, sun), 0.0), 6.0);
  vec3 col;
  if (rd.y >= 0.0) {
    col = citySky(rd, haze);
    float az = rd.x / rd.z;
    // The far shore: a low peninsula that thins out to open water.
    float land = 0.050 * (fbm3(vec2(az * 6.5 + 1.7, 8.1)) - 0.40);
    col = mix(col, haze * vec3(0.60, 0.72, 0.75), 0.60 * ss(land + 0.0016, land - 0.0016, rd.y));
  } else {
    float t = ro.y / max(-rd.y, 1e-4);
    vec3 p = ro + rd * t;
    float px = pxWorld(t);
    float shore = SHORE - ${float(CITY_AVENUE.lean)} * p.x + 2.5 * sin(p.x * 0.07) + 1.5 * sin(p.x * 0.19 + 1.0);
    if (p.z > shore) {
      float fade = 1.0 / (1.0 + 40.0 * px * px / max(-rd.y, 0.02));
      vec2 ripple = (vec2(vn(p.xz * vec2(0.9, 2.2) + uTime * vec2(0.10, 0.22)), vn(p.xz * vec2(1.3, 3.1) - uTime * vec2(0.16, 0.12))) - 0.5) * fade;
      vec3 r = normalize(vec3(rd.x + 0.05 * ripple.x, -rd.y + 0.10 * abs(ripple.y) + 0.02, rd.z));
      float fres = 0.08 + 0.88 * pow(1.0 - max(-rd.y, 0.0), 5.0);
      col = mix(cityAmbient() * vec3(0.10, 0.22, 0.23), citySky(vec3(r.x, 0.55 * r.y, r.z), haze) * vec3(0.94, 1.02, 1.02), min(fres + 0.42, 1.0));
      // Wind lanes and a wake or two keep the sheet from reading as more mist.
      col *= 0.80 + 0.34 * vn(vec2(p.x * 0.018 + 3.0, p.z * 0.085)) + 0.10 * (ripple.x + ripple.y);
      // Broad glitter under a low sun, and quay lights drawn out on night water.
      float path = pow(max(dot(r, sun), 0.0), 60.0);
      col += uSunCol * path * 0.5 * (0.5 + ripple.x + ripple.y);
      col += LAMP * max(night, 0.6 * low) * 0.34 * ss(30.0, 0.0, p.z - shore) * ss(0.45, 0.95, vn(vec2(p.x * 0.42, 3.0 + p.z * 0.02)));
      outColor = finish(mix(cityAir(col, haze, 0.42 * t, 0.0), haze, ss(260.0, 1500.0, t)));
      return;
    } else {
      float a = p.x - avenueX(p.z), b = p.z + ${float(CITY_AVENUE.lean)} * a;
      a = p.x - avenueX(b);
      float way = abs(a), cross = crossStreet(b), snow = uWeatherEnv.y, wet = uWeatherEnv.x * (1.0 - snow), bank = 0.0;
      float inAvenue = 1.0 - ss(${float(CITY_AVENUE.half - 0.1)}, ${float(CITY_AVENUE.half + 0.3)}, way);
      float grime = fbm3(p.xz * 0.9);
      vec3 road = stageSurface(vec3(0.088, 0.098, 0.100) * (0.7 + 0.6 * grime), 0.0);
      // Dashed lanes, a double centre line and zebra crossings, each filtered to its own pixels.
      float lane = 1.0 - stripe(a / 0.58 + 0.5, px / 0.58, 0.10);
      float dash = stripe(b / 0.9, px / 0.9 * 1.6, 0.55);
      float paint = lane * mix(dash, 1.0, step(way, 0.2)) * inAvenue * step(way, 1.5) * ss(0.9, 1.1, cross);
      float zebra = stripe(a / 0.24, px / 0.24, 0.5) * inAvenue * ss(0.98, 1.06, cross) * ss(1.36, 1.28, cross);
      road = mix(road, vec3(0.42, 0.46, 0.45), (0.32 * paint + 0.40 * zebra) * (1.0 - 0.30 * snow));
      if (snow > 0.01) {
        // Ploughed: wheels keep two dark wet strips in every lane, slush greys the rest, and the blade leaves banks at the kerbs.
        bool avenue = way < ${float(CITY_AVENUE.half + 0.1)};
        // Seen this flat, a pixel covers more street away from the eye than across it.
        float pxDeep = px / max(-rd.y, 0.10), u = avenue ? a : cross, v = avenue ? b : a, pxU = avenue ? px : pxDeep;
        float wheel = stripe(u / 0.29, pxU / 0.29, 0.44) * (avenue ? 1.0 : ss(1.0, 0.9, cross));
        float slush = ss(0.28, 0.80, mix(0.5, vn(vec2(u * 3.4, v * 0.55)), ss(0.30, 0.10, pxU)) + 0.35 * (grime - 0.4)) * (1.0 - 0.82 * wheel);
        road = mix(road, vec3(0.20, 0.225, 0.235), 0.62 * snow * slush * (1.0 - 0.6 * zebra));
        float ragged = mix(0.5, vn(vec2(v * 1.9, 5.0)), ss(0.50, 0.18, avenue ? pxDeep : px)), size = 0.07 + 0.17 * ragged * snow, width = size + 0.7 * pxU;
        float kerbside = avenue ? (way - ${float(CITY_AVENUE.half + 0.02)}) / width : (cross - 0.96) / width;
        bank = exp(-kerbside * kerbside) * size / width * (avenue ? ss(0.95, 1.25, cross) : ss(${float(CITY_AVENUE.half + 0.1)}, ${float(CITY_AVENUE.half + 0.5)}, way)) * ss(0.12, 0.35, ragged + 0.3 * snow) * ss(0.01, 0.3, snow);
        if (!avenue && cross > 1.0) bank = max(bank, 0.55 * lying(drift(p.xz, pxDeep), pxDeep));
        road = mix(road, SNOW * (0.56 + 0.70 * grime), 0.90 * bank);
        wet = max(wet, 0.50 * snow * (0.35 + 0.65 * wheel) * (1.0 - bank));
      }
      float open = mix(0.42, 0.62, inAvenue) + 0.4 * ss(100.0, SHORE, p.z);
      col = road * (cityAmbient() * open + cityKey() * 0.10 * (1.0 - low));
      // Shop fronts and street lamps: warm spill that beads along the kerbs and pools at the junctions.
      float bead = 0.5 + 0.5 * sin(b * 2.4 + 1.7 * sin(b * 0.31));
      float kerb = exp(-2.2 * abs(way - ${float(CITY_AVENUE.half)})) * mix(0.35 + 0.9 * bead * bead, 0.65, ss(0.35, 1.2, px * 2.4));
      float pool = vn(vec2(b * 0.55, 4.0 + 0.3 * a));
      float spill = inAvenue * (0.10 + 0.26 * pool) + 0.44 * kerb + 0.40 * exp(-1.1 * cross) * (0.3 + 1.1 * vn(vec2(a * 0.5, 7.0)));
      col += LAMP * spill * lamps * lamps * (0.08 + 0.24 * lamps) * (0.65 + 0.7 * grime + 0.8 * bank);
      // Pools from paired street lights bring the markings out below the eye.
      float near = ss(33.0, 10.0, b) * lamps * lamps;
      col += near * vec3(0.12, 0.14, 0.15) * (0.14 + 0.45 * paint + 0.52 * zebra) * (0.55 + pool);
      float along = mod(b + 0.8 * sign(a) + 1.5, 3.0) - 1.5;
      vec2 toLamp = vec2(way - ${float(CITY_AVENUE.half - 0.05)}, along);
      float radius = dot(toLamp, toLamp);
      col += near * LAMP * ss(0.78, 1.12, cross) * (0.10 / (0.13 + radius * 5.0) + 1.3 * exp(-240.0 * radius));
      // Wet asphalt mirrors the strip of sky and smears every lamp towards the eye.
      float sheen = wet * (0.30 + 0.70 * ss(0.25, 0.75, grime));
      col = mix(col, haze * 0.80, sheen * (0.14 + 0.6 * pow(1.0 + rd.y, 3.0)));
      float smear = vn(vec2(a * 2.3 + 0.8 * grime, b * 0.42)) * (0.35 + 0.65 * vn(vec2(a * 0.7 + 9.0, b * 0.9)));
      col += LAMP * sheen * lamps * (inAvenue * 0.75 * smear * smear + 0.16 * kerb);
    }
    col = cityAir(col, haze, t, 0.0);
  }
  outColor = finish(col);
}
`;
var CITY_BLDG_VERT = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + CITY_CAM_GLSL + CITY_LIGHT_GLSL + `
layout(location = 0) in vec4 aCorner;  // corner x, height share, corner z, axis the chamfer cuts along
layout(location = 1) in vec3 aNorm;
layout(location = 2) in vec4 aInstPos;   // x, base y, z, height
layout(location = 3) in vec4 aInstDims;  // width, depth, seed, style
layout(location = 4) in vec4 aInstForm;  // yaw, chamfer, roof slant, mean height around it
layout(location = 5) in vec4 aInstPlant; // rooftop plant: centre and half size in the roof's frame
layout(location = 6) in vec4 aInstShade; // largest neighbour towards the sun: x, z, half width, height
out vec3 vWorld;
out vec4 vFace;        // along the wall, up the wall, roof-frame x and z
flat out vec3 vN;
// Slots cost more here than arithmetic does, so walls and roofs share theirs.
flat out vec4 vBox;    // walls: window pattern level along and up, half length; roofs: half width, half depth, chamfer; base y
flat out vec4 vGrid;   // walls: bay width, floor height, pier share, spandrel share; roofs: rooftop plant
flat out vec4 vInfo;   // seed, style, canopy, share of rooms lit
flat out vec4 vShade;
flat out vec4 vWall;   // albedo; walls: gloss, roofs: yaw
// The whole block lies past the left or right edge of the frame. A narrow rail shows a third of the
// layout, so this is worth testing before any of the shading set-up below.
bool offstage(){
  vec3 v = aInstPos.xyz - cityEye(), lens = cityLens();
  float foot = lens.z * v.z - lens.y * v.y, side = uProjection.x * v.x, reach = 0.75 * (aInstDims.x + aInstDims.y) * (uProjection.x + 1.0);
  vec2 w = vec2(foot, foot - lens.y * (aInstPos.w + abs(aInstForm.z))), cx = side + uProjection.z * w;
  vec2 right = cx - w, left = -cx - w;
  return min(right.x, right.y) > reach || min(left.x, left.y) > reach;
}
void main(){
  gl_Position = vec4(2.0, 2.0, 2.0, 1.0);
  if (offstage()) return;
  vec2 halfSize = 0.5 * aInstDims.xy;
  float cut = aInstForm.y, seed = aInstDims.z, style = floor(aInstDims.w + 0.5);
  vec2 local = aCorner.xz * (halfSize - cut * vec2(1.0 - aCorner.w, aCorner.w));
  float h = aInstPos.w, y = aCorner.y * (h + aInstForm.z * local.y / halfSize.y);
  float s = sin(aInstForm.x), c = cos(aInstForm.x);
  vWorld = vec3(aInstPos.x + local.x * c + local.y * s, aInstPos.y + y, aInstPos.z - local.x * s + local.y * c);
  vN = vec3(aNorm.x * c + aNorm.z * s, aNorm.y, aNorm.z * c - aNorm.x * s);
  if (aNorm.y < 0.5 && dot(vWorld - cityEye(), vN) > 0.0) return;
  // Walls are measured from their own centre line, so bays always meet the corners evenly.
  vec2 right = vec2(-aNorm.z, aNorm.x), centre = sign(aNorm.xz) * (halfSize - 0.5 * cut);
  float reach = abs(aNorm.x * aNorm.z) > 0.1 ? 0.7071 * cut : abs(dot(halfSize, right)) - cut;
  vFace = vec4(dot(local - centre, right), y, local);
  vShade = aInstShade;

  float tint = fract(seed * 13.7), kind = fract(seed * 71.3);
  vec4 grid = vec4(0.30, 0.36, 0.10, 0.30);
  vec4 wall = vec4(mix(vec3(0.030, 0.046, 0.050), vec3(0.060, 0.080, 0.084), tint), 0.85);
  if (style > 0.5) { grid = vec4(0.36, 0.38, 0.46, 0.20); wall = vec4(mix(vec3(0.27, 0.31, 0.31), vec3(0.42, 0.44, 0.42), tint), 0.0); }
  if (style > 1.5) { grid = vec4(0.46, 0.37, 0.07, 0.50); wall = vec4(mix(vec3(0.075, 0.095, 0.098), vec3(0.24, 0.27, 0.27), tint * tint), 0.12); }
  if (style > 2.5) { grid = vec4(0.40, 0.42, 0.46, 0.44); wall = vec4(mix(vec3(0.15, 0.17, 0.17), vec3(0.36, 0.34, 0.30), tint), 0.0); }
  if (style > 3.5) wall = vec4(mix(vec3(0.13, 0.15, 0.155), vec3(0.32, 0.34, 0.335), tint), 0.0);
  if (style > 4.5) wall = vec4(0.13, 0.145, 0.145, 0.0);
  if (style > 5.5) wall = vec4(0.30, 0.32, 0.33, 0.0);
  if (style > 6.5) wall = vec4(mix(vec3(0.15, 0.174, 0.178), vec3(0.34, 0.37, 0.37), tint), 0.0);
  if (style > 7.5) { grid = vec4(0.62, 0.60, 0.12, 0.30); wall = vec4(0.10, 0.115, 0.118, 0.3); }
  grid.xy *= 0.88 + 0.26 * kind;
  grid.x = 2.0 * reach / max(1.0, floor(2.0 * reach / grid.x + 0.5));
  grid.y = h / max(1.0, floor(h / grid.y + 0.5));

  // Offices empty floor by floor: some towers glow, others are nearly dark.
  // Masonry blocks stay calm beside the glass ones.
  float busy = mix(0.12, 0.56, fract(seed * 37.9)) * (style > 7.5 ? 1.5 : style > 2.5 ? 0.62 : style > 0.5 && style < 1.5 ? 0.38 : 1.0);
  vInfo = vec4(seed, style, aInstForm.w, busy * mix(0.45, 1.0, cityLamps()));
  // Pattern level per wall: once a window is smaller than a pixel, groups of windows switch together.
  vec3 mid = vec3(aInstPos.x, aInstPos.y + 0.6 * h, aInstPos.z) - cityEye();
  float far = length(mid), facing = max(abs(dot(mid, vN)) / far, 0.08), px = far / (F * uWin.y * uDpr);
  vec2 level = max(vec2(0.0), log2(px * vec2(1.1 / facing, 1.5) / grid.xy));
  bool roof = aNorm.y > 0.5;
  vBox = vec4(roof ? vec3(halfSize, cut) : vec3(level, reach), aInstPos.y);
  vGrid = roof ? aInstPlant : grid;
  vWall = vec4(wall.rgb, roof ? aInstForm.x : wall.a);
  gl_Position = cityProject(vWorld);
}
`;
var CITY_BLDG_FRAG = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + GL3_FRAG_HELPERS + STAGE_WEATHER_HELPERS + CITY_CAM_GLSL + CITY_LIGHT_GLSL + STRIPE_GLSL + SNOW_GLSL + `
in vec3 vWorld;
in vec4 vFace;
flat in vec3 vN;
flat in vec4 vBox;
flat in vec4 vGrid;
flat in vec4 vInfo;
flat in vec4 vShade;
flat in vec4 vWall;
out vec4 outColor;
vec3 ambient, air;  // sky light and mist for this frame, set once in main
float lamps;

// Shadow of one upright box along the light: where the ray to the sun crosses it below its top.
float boxShadow(vec2 from, float y, vec2 dir, float rise, vec4 box, float top, float soft){
  vec2 inv = 1.0 / (dir + vec2(1e-4)), n = (box.xy - from) * inv, k = abs(inv) * box.zw;
  float enter = max(n.x - k.x, n.y - k.y), leave = min(n.x + k.x, n.y + k.y);
  return ss(0.0, soft, leave - max(enter, 0.0)) * ss(0.0, soft, top - y - rise * max(enter, 0.0));
}
// Direct light: the one big neighbour casts its real outline, the rest of the block a soft line.
float sunlight(vec3 p){
  float clear = vInfo.z - 6.5 * uKeyDir.y / length(uKeyDir.xz) + 1.6 * (fract(vInfo.x * 5.3) - 0.5);
  float open = ss(clear - 1.6, clear + 1.6, p.y);
  return open * (1.0 - 0.94 * boxShadow(p.xz, p.y, uKeyDir.xz, uKeyDir.y, vShade.xyzz, vShade.w, 0.35));
}
// Whether a run of windows is lit, at one pattern level. Whole floors switch, broken into tenancies.
float tenancy(vec2 cell, vec2 level){
  vec2 step2 = exp2(level);
  float row = floor(cell.y / step2.y);
  float rowHash = hash21(vec2(row + 0.37, vInfo.x * 91.0 + 7.0 * level.y));
  float run = (3.0 + floor(6.0 * fract(rowHash * 7.9))) * step2.x;
  float part = floor((cell.x + floor(rowHash * 23.0)) / run);
  float roll = hash21(vec2(part * 1.31 + row * 0.173, vInfo.x * 53.0 + vN.x * 3.1 + row * 0.71));
  return step(roll, vInfo.w * (0.25 + 1.9 * rowHash * rowHash));
}
float edgeDistance(vec2 p){
  vec2 q = vBox.xy - abs(p);
  return min(min(q.x, q.y), (q.x + q.y - vBox.z) * 0.7071);
}

vec3 wallColour(vec3 rd, float dist, float sun, float open){
  vec3 n = vN;
  float style = vInfo.y, ndv = max(-dot(rd, n), 0.0), ndl = max(dot(n, uKeyDir), 0.0);
  vec3 light = ambient * open + cityKey() * ndl * sun;
  vec2 st = vec2((vFace.x + vBox.z) / vGrid.x, vFace.y / vGrid.y);
  vec2 w = clamp(fwidth(st), 1e-3, 24.0);
  if (style > 3.5 && style < 7.5) {
    // Plant rooms, coolers and masts: louvres, nothing behind them.
    float slat = style < 4.5 ? stripe(vFace.y / 0.11, clamp(fwidth(vFace.y) / 0.11, 1e-3, 24.0), 0.45) : 0.6;
    return stageSurface(vWall.rgb, 0.0) * mix(0.55, 1.12, slat) * light;
  }
  float glassX = stripe(st.x, w.x, vGrid.z), glassY = stripe(st.y, w.y, vGrid.w);
  // Solid crown under the roof line and a dark joint where a setback begins.
  float lid = ss(0.0, max(0.10, dist * 0.004), vFace.y - 0.0) ;
  float pane = glassX * glassY * lid;
  vec2 cell = floor(st), in2 = fract(st);
  float sharp = 1.0 - ss(0.45, 1.1, max(w.x, w.y));
  float room = hash21(cell + vec2(vInfo.x * 43.0, vN.x * 17.0));

  // Glass: every pane hangs a little out of true, so what it mirrors breaks up from pane to pane.
  vec3 along = vec3(-n.z, 0.0, n.x);
  vec2 tilt = (vec2(room, fract(room * 57.3)) - 0.5) * 0.055 * sharp;
  vec3 r = reflect(rd, normalize(n + along * tilt.x + vec3(0.0, tilt.y, 0.0)));
  float across = max(dot(r, n), 0.08), gap = 7.0 + 3.0 * fract(vInfo.x * 3.7);
  vec3 hit = vWorld + r * (gap / across);
  float lane = dot(hit, along) / 4.6 + vInfo.x * 31.0;
  float ridge = vInfo.z * (0.55 + 1.0 * hash21(vec2(floor(lane), vInfo.x * 11.0)));
  float sky = ss(-0.4, 0.4, (hit.y - ridge) / (0.35 + 0.02 * dist));
  vec3 above = mix(air, cityTone(uZen) * 1.4 + air * 0.35, ss(-0.05, 0.6, r.y));
  vec3 town = (ambient * vec3(0.20, 0.27, 0.28) + cityKey() * vec3(0.018, 0.028, 0.030) * (1.0 - cityLow())) * (0.6 + 0.8 * fract(floor(lane) * 0.37)) + air * 0.07;
  town += vec3(1.0, 0.50, 0.17) * lamps * 0.10 * stripe(hit.y / 0.42, 0.4 + dist * 0.02, 0.5) * step(0.45, hash21(vec2(floor(lane * 2.0), floor(hit.y * 0.7))));
  vec3 mirror = mix(town, above, sky) * vec3(0.74, 1.0, 1.05);
  float fres = 0.13 + 0.80 * pow(1.0 - ndv, 4.0);
  float glint = pow(max(dot(r, uKeyDir), 0.0), 48.0) * sun;
  // Low sun rakes along the canyon and gilds every wall that is turned towards it.
  vec2 way = normalize(uKeyDir.xz + vec2(1e-4));
  float graze = cityLow() * sun * ss(0.0, 0.30, ndl) * (0.35 + 0.65 * pow(max(dot(normalize(rd.xz), way), 0.0), 3.0));
  vec3 gloss = mirror * fres + cityKey() * (glint * 0.55 + graze * 0.085);

  vec3 body = stageSurface(vWall.rgb, 0.0) * light * (1.0 - 0.25 * uWeatherEnv.x) + gloss * vWall.a * 0.75;
  vec3 glass = vec3(0.018, 0.034, 0.038) * light + gloss;

  // Rooms: the ceiling lights catch the back wall, and the floor in front of it falls darker.
  vec2 level = floor(vBox.xy), blend = fract(vBox.xy);
  float lit = tenancy(cell, level);
  if (max(blend.x, blend.y) > 0.01 && max(vBox.x, vBox.y) > 0.0) lit = mix(lit, tenancy(cell, level + ceil(blend)), max(blend.x, blend.y));
  float mood = fract(room * 29.7), vacancy = mix(0.78, step(0.14, fract(room * 13.1)) * (0.28 + 1.25 * mood * mood), sharp);
  float depth = clamp(-rd.y / max(ndv, 0.05) * 0.9, 0.0, 0.85);
  float inside = mix(0.80, mix(0.42, 1.12, ss(depth - 0.12, depth + 0.12, in2.y)), 1.0 - ss(0.12, 0.40, w.y));
  float hue = hash21(vec2(floor(cell.y / 3.0), vInfo.x * 19.0));
  vec3 amber = mix(vec3(1.0, 0.45, 0.13), vec3(1.0, 0.72, 0.40), hue * hue);
  // Whole floors dim together: cleaners, night shifts, half-drawn blinds.
  float floorMood = hash21(vec2(floor(cell.y / exp2(level.y)) * 1.7, vInfo.x * 29.0));
  float gain = lamps * (0.55 + 0.75 * lamps) * (style > 7.5 ? 1.4 : mix(0.55, 1.30, floorMood));
  body += amber * lit * gain * 0.055;
  vec3 col = mix(body, glass * (1.0 - 0.6 * lit * lamps) + amber * lit * vacancy * inside * gain, pane);
  // Lobbies and shops light the pavement and the lowest floors.
  float street = exp(-1.3 * vWorld.y) * (0.5 + 0.8 * hash21(vec2(floor(vFace.x * 0.8), vInfo.x * 7.0)));
  return col + vec3(1.0, 0.50, 0.17) * street * lamps * lamps * 0.32;
}

vec3 roofColour(vec3 rd, float dist, float sun, float open){
  float style = vInfo.y, seed = vInfo.x;
  vec2 p = vFace.zw;
  float px = dist / (F * uWin.y * uDpr) / max(-rd.y, 0.12);
  // Tar, gravel and grimy coping scatter a high sun rather than glare like a clean slab.
  vec3 direct = cityKey() * uKeyDir.y * sun * 0.70;
  // Nearer roofs pick up the cool sky and the amber light of neighbouring windows.
  float near = ss(36.0, 12.0, vWorld.z) * uMisc.y;
  vec3 skyFill = ambient * open + near * vec3(0.082, 0.185, 0.215);
  vec3 light = skyFill + direct;
  float wet = uWeatherEnv.x * (1.0 - uWeatherEnv.y);
  if (style > 5.5 && style < 7.5) {
    // Coolers: a dark fan behind a pale shroud.
    float reach = min(vBox.x, vBox.y), away = length(p) / reach, soft = px / reach;
    float fan = ss(0.78 + soft, 0.78 - soft, away) * step(6.5, style) * ss(1.2, 0.5, soft);
    float hub = ss(0.24 + soft, 0.24 - soft, away);
    // Running fans blow themselves clear; the shroud keeps a cap of snow on its sheltered side.
    float capped = lying(drift(vWorld.xz * 1.6, px) + 0.5 * (fract(seed * 9.7) - 0.45), px) * (1.0 - 0.94 * ss(1.0 + soft, 0.80, away) * step(6.5, style));
    return mix(stageSurface(vWall.rgb * mix(1.08, mix(0.22, 0.75, hub), fan), 0.0), snowTone(0.6), 0.85 * capped) * light;
  }
  if (style > 4.5 && style < 5.5) {
    // Pavement: slabs, a planted strip, and light from the shop fronts it surrounds.
    float edge = edgeDistance(p), joint = stripe(p.x / 0.3, px / 0.3, 0.14) * stripe(p.y / 0.3, px / 0.3, 0.14);
    vec3 slab = stageSurface(vWall.rgb * (0.70 + 0.2 * joint) * (0.7 + 0.6 * vn(p * 0.6 + seed * 31.0)), 0.0);
    if (uWeatherEnv.y > 0.01) {
      // Feet keep a path along the kerb and around the rotunda; drifts lie between, thin enough for the joints to show.
      float ring = distance(vWorld.xz, vec2(${float(CITY_DOME.x)}, ${float(CITY_DOME.z)})) - ${float(+(CITY_DOME.base * 1.16).toFixed(3))};
      float path = max(ss(0.26, 0.36, edge) * ss(0.86, 0.70, edge), ss(0.80, 0.62, ring)), blown = drift(vWorld.xz, px);
      float heap = exp(-7.0 * edge) + 0.8 * exp(-abs(ring - 0.95) * 4.0) * step(0.0, ring);
      float lie = lying(blown + 0.38 * heap - 0.34 * path, px);
      slab = mix(slab, snowTone(blown) * mix(0.70, 1.0, joint), 0.90 * lie);
    }
    float bead = vn(p * 0.75 + seed * 60.0);
    vec3 col = slab * light * 0.70;
    col = mix(col, air * 0.5, wet * 0.16);
    return col + vec3(1.0, 0.54, 0.19) * lamps * lamps * 0.30 * (0.22 + 0.78 * exp(-1.6 * edge)) * (0.25 + 0.75 * bead);
  }
  if (vGrid.w < -0.5) {
    // A raked glass crown: framed panes that catch the open sky.
    float edge = edgeDistance(p), rim = 1.0 - ss(0.13 - px, 0.13 + px, edge);
    float pane = stripe(p.x / 0.44, clamp(px / 0.44, 1e-3, 24.0), 0.14) * stripe(p.y / 0.60, clamp(px / 0.60, 1e-3, 24.0), 0.12);
    float cell = hash21(floor(p / vec2(0.44, 0.60)) + seed * 7.0);
    vec3 glass = vec3(0.020, 0.036, 0.040) * light + mix(air, cityTone(uZen) * 1.5 + air * 0.3, 0.55) * (0.13 + 0.05 * cell);
    // Raked glass sheds its snow: a dusting on the bars, a trace of frost on the panes.
    vec3 frame = mix(stageSurface(vec3(0.17, 0.198, 0.203), 0.0), SNOW, 0.34 * uWeatherEnv.y) * light;
    glass = mix(glass, SNOW * light, 0.10 * uWeatherEnv.y);
    return mix(mix(frame * 0.6, glass, pane), frame * 1.1, rim);
  }
  // The deck lies below its parapet: follow the ray down and see whether the rim or its inner face is in the way.
  const float RIM = 0.17, DEEP = 0.24;
  float s = sin(vWall.a), c0 = cos(vWall.a);
  mat2 turn = mat2(c0, s, -s, c0);
  vec2 look = turn * rd.xz, toSun = turn * uKeyDir.xz;
  float edge = edgeDistance(p), rim = 1.0 - ss(RIM - px, RIM + px, edge);
  vec2 deck = p + look * (DEEP / max(-rd.y, 0.10));
  float inner = edgeDistance(deck), face = 1.0 - ss(RIM - px, RIM + px, inner);
  float shaded = 1.0 - ss(RIM - 0.05, RIM + 0.05, edgeDistance(deck + toSun * (DEEP / max(uKeyDir.y, 0.08))));
  shaded = max(shaded, step(0.01, vGrid.z) * boxShadow(deck, 0.0, toSun, uKeyDir.y, vGrid, 0.86, 0.12));
  vec2 off = abs(deck - vGrid.xy) - vGrid.zw;
  float crease = min(ss(0.0, 0.55, inner - RIM), mix(1.0, ss(-0.05, 0.75, length(max(off, 0.0))), step(0.01, vGrid.z)));

  // Weathered membrane: broad stains, welded seams, a few skylights.
  float stain = vn(deck * 0.75 + seed * 40.0), fine = vn(deck * 4.3 + seed * 17.0);
    // Tar and gravel, darkest where water stands; every membrane sheet has aged a little differently.
  vec3 base = mix(vec3(0.062, 0.077, 0.081), vec3(0.150, 0.171, 0.172), sqrt(fract(seed * 23.1)));
  float sheet = hash21(floor(vec2(deck.x / 0.9 + seed * 5.0, deck.y / 2.3 + seed * 9.0)) + seed * 13.0);
  float gravel = vn(deck * 15.0) - 0.5, bleached = ss(0.55, 0.80, vn(deck * vec2(1.5, 0.45) + seed * 71.0));
  base *= (0.46 + 0.92 * stain) * (0.80 + 0.40 * fine) * (0.86 + 0.26 * sheet) * (1.0 + 0.55 * gravel * ss(0.06, 0.02, px)) * (1.0 + 0.40 * bleached);
  float seam = stripe(deck.x / 0.9 + seed * 5.0, px / 0.9, 0.05);
  base *= mix(0.72, 1.0, seam);
  float swept = 0.0;
  if (vGrid.z > 0.01 && style < 3.5) {
    // Paler walkway pads around the plant room and a duct run to the edge.
    float walk = length(max(off, 0.0));
    float pads = ss(0.30 - px, 0.30 + px, walk) * ss(0.62 + px, 0.62 - px, walk);
    base = mix(base, base * 1.30 + 0.012, pads * 0.7);
    float line = deck.y - vGrid.y - 0.45 * vGrid.w, side = step(0.0, off.x);
    base = mix(base, base * 0.55, side * ss(0.19 + px, 0.19 - px, abs(line + 0.10)));
    float duct = side * ss(0.10 + px, 0.10 - px, abs(line));
    base = mix(base, vec3(0.21, 0.238, 0.243), duct);
    swept = 0.20 * pads + 0.30 * duct;
  }
  float ponding = wet * ss(0.42, 0.60, stain + 0.15 * fine);
  // Drifts gather in the corners, along the parapet and against the plant room; open gravel is blown bare.
  float blown = drift(vWorld.xz + rd.xz * (DEEP / max(-rd.y, 0.10)), px);
  vec2 nook = max(vBox.xy - abs(deck) - RIM, 0.0);
  float hold = blown + 0.30 * exp(-1.9 * (nook.x + nook.y)) + 0.20 * exp(-3.2 * max(inner - RIM, 0.0)) + 0.16 * (1.0 - crease) + 0.16 * (fine - 0.5) - swept;
  float lie = lying(hold - 0.04, px) * (style > 3.5 && style < 4.5 ? 0.14 : 1.0);
  vec3 floorCol = mix(stageSurface(base, 0.0), snowTone(blown), lie) * (skyFill * mix(0.50, 1.0, crease) + direct * (1.0 - 0.9 * shaded));
  floorCol = mix(floorCol, air * 0.75, ponding * (0.25 + 0.6 * pow(1.0 + rd.y, 2.0)));
  if (style > 3.5 && style < 4.5) {
    // The plant room is open to the sky: a louvred deck with a row of large extract fans along it.
    vec2 g = vec2(deck.x / 0.78, deck.y / 0.78), c = vec2(fract(g.x) - 0.5, g.y);
    float w = px / 0.78, away = length(c), row = ss(0.62, 0.50, abs(g.y)), whole = step(abs(floor(g.x) + 0.5) * 0.78 + 0.33 + RIM, vBox.x);
    floorCol *= mix(0.62 + 0.5 * stripe(deck.y / 0.17, clamp(px / 0.17, 1e-3, 24.0), 0.4), 0.9, row);
    floorCol *= mix(1.0, 0.36 + 0.10 * abs(sin(3.0 * atan(c.y, c.x))) + 0.35 * ss(0.10 + w, 0.10 - w, away), ss(0.38 + w, 0.38 - w, away) * ss(1.0, 0.4, w) * whole);
  } else if (fract(seed * 61.7) > 0.62) {
    vec2 g = (deck - vGrid.xy * -0.8) / vec2(0.62, 0.40);
    vec2 c = floor(g);
    float grid = step(abs(c.x + 0.5), 2.0) * step(abs(c.y + 0.5), 1.0) * ss(0.2, 0.3, inner - RIM);
    float light2 = stripe(g.x, px / 0.62, 0.42) * stripe(g.y, px / 0.40, 0.42) * grid;
    // A dark upstand frames each skylight, and the warm glass keeps itself clear of snow.
    floorCol = mix(floorCol, vec3(0.035, 0.042, 0.045) * light, 0.85 * stripe(g.x, px / 0.62, 0.24) * stripe(g.y, px / 0.40, 0.16) * grid);
    floorCol = mix(floorCol, air * 0.22 + vec3(1.0, 0.62, 0.28) * lamps * lamps * 1.1, light2 * 0.9);
  }
  // Recessed service lights cast a short wash across the gravel.
  vec2 fixture = abs(deck) - vec2(vBox.x - 0.29, vBox.y * 0.55);
  float pool = dot(fixture, fixture);
  floorCol += near * mix(vec3(1.0, 0.53, 0.20), vec3(0.34, 0.75, 0.85), step(0.57, fract(seed * 17.3)))
    * step(0.44, fract(seed * 11.6)) * (0.15 * exp(-6.0 * pool) + 0.62 * exp(-185.0 * pool));
  // Wind scours the coping: it stays dark, with a broken line of snow where a drift runs over it.
  vec3 cap = mix(stageSurface(mix(vWall.rgb, vec3(0.170, 0.196, 0.200), 0.76), 0.0), snowTone(blown), 0.62 * lying(blown - 0.06, px)) * light;
  vec3 liner = stageSurface(vWall.rgb * 0.7 + 0.06, 0.0) * (skyFill * 0.75 + cityKey() * sun * 0.18);
  vec3 col = mix(floorCol, liner, face);
  // A few towers wash their parapet with light.
  col += vec3(1.0, 0.58, 0.24) * step(0.70, fract(seed * 47.3)) * lamps * lamps * 0.42 * exp(-4.5 * max(inner - RIM, 0.0)) * (1.0 - rim);
  return mix(col, cap, rim);
}

void main(){
  vec3 rel = vWorld - cityEye();
  float dist = length(rel);
  vec3 rd = rel / dist;
  ambient = cityAmbient(); lamps = cityLamps();
  air = cityHaze(rel.xz, uSunDir.xz) + vec3(1.0, 0.56, 0.20) * 0.05 * lamps * uMisc.y;
  // Sky seen from inside the canyon, then the crease where a part meets the roof it stands on.
  float open = mix(0.26, 1.0, ss(-1.0, vInfo.z * 1.15 + 1.5, vWorld.y));
  float sun = sunlight(vWorld);
  vec3 col;
  if (vN.y > 0.5) col = roofColour(rd, dist, sun, mix(open, 1.0, 0.35));
  else col = wallColour(rd, dist, sun, open * (vBox.w > 0.2 ? mix(0.55, 1.0, ss(0.0, 0.5, vFace.y)) : 1.0));
  outColor = finish(cityAir(col, air + uGlow * cityLow() * (1.0 - cityBlue()) * 0.16 * pow(max(dot(rd, uSunDir), 0.0), 6.0), dist, vWorld.y));
}
`;
var CITY_DOME_VERT = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + CITY_CAM_GLSL + CITY_LIGHT_GLSL + `
layout(location = 0) in vec4 aRing;  // local position, part + share of a turn
layout(location = 1) in vec3 aNorm;
layout(location = 2) in vec4 aInstPos;
out vec3 vLocal;
out vec3 vNorm;
out float vTurn;
flat out float vPart;
flat out vec4 vAmb;
flat out vec3 vAir;
flat out vec3 vRel;
void main(){
  vPart = floor(aRing.w * 0.5);
  vTurn = aRing.w - 2.0 * vPart;
  vLocal = aRing.xyz; vNorm = aNorm;
  vAmb = vec4(cityAmbient(), cityLamps());
  vAir = cityHaze(aInstPos.xz, uSunDir.xz);
  vRel = aInstPos.xyz - cityEye();
  gl_Position = cityProject(aInstPos.xyz + aRing.xyz * aInstPos.w);
}
`;
var CITY_DOME_FRAG = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + GL3_FRAG_HELPERS + STAGE_WEATHER_HELPERS + CITY_CAM_GLSL + CITY_LIGHT_GLSL + STRIPE_GLSL + SNOW_GLSL + `
in vec3 vLocal;
in vec3 vNorm;
in float vTurn;
flat in float vPart;
flat in vec4 vAmb;
flat in vec3 vAir;
flat in vec3 vRel;
out vec4 outColor;
const vec3 LAMP = vec3(1.0, 0.52, 0.18);
vec3 mirror(vec3 r){
  float ridge = 0.34 + 0.30 * vn(vec2(atan(r.x, r.z) * 4.0, 1.7));
  vec3 above = mix(vAir, cityTone(uZen) * 1.6 + vAir * 0.45, ss(0.2, 0.95, r.y));
  return mix(vAmb.rgb * vec3(0.16, 0.21, 0.22) + LAMP * vAmb.a * 0.05, above * vec3(0.76, 1.0, 1.05), ss(ridge - 0.05, ridge + 0.05, r.y));
}
void main(){
  vec3 rel = vRel + vLocal, n = normalize(vNorm);
  float dist = length(rel), radius = length(vLocal.xz);
  vec3 rd = rel / dist;
  float fres = 0.10 + 0.80 * pow(1.0 - max(-dot(rd, n), 0.0), 4.0);
  float sun = 0.55 * (1.0 - cityLow()), ndl = max(dot(n, uKeyDir), 0.0);
  vec3 light = vAmb.rgb * 0.80 + cityKey() * ndl * sun, col;
  float blown = drift(vLocal.xz * 1.3 + 11.0, dist / (F * uWin.y * uDpr));
  if (vPart < 0.5) {
    // Diagrid: two families of leaning struts over dark glass, lobby light behind the lowest panes.
    float up = vLocal.y / ${float(CITY_DOME.height)};
    vec2 g = vec2(vTurn * 44.0 + up * 3.0, vTurn * 44.0 - up * 3.0), w = clamp(fwidth(g), 1e-3, 24.0);
    float glass = stripe(g.x, w.x, 0.20) * stripe(g.y, w.y, 0.20);
    float cell = hash21(floor(g) + 0.5);
    vec3 pane = vec3(0.016, 0.030, 0.034) * light + mirror(reflect(rd, normalize(n + 0.10 * (vec3(cell, fract(cell * 31.0), fract(cell * 77.0)) - 0.5)))) * (fres + 0.10);
    pane += LAMP * vAmb.a * (0.20 + 0.7 * vAmb.a) * (exp(-4.5 * up) * (0.35 + 0.75 * cell) + 0.10 * step(0.66, cell));
    col = mix(stageSurface(vec3(0.150, 0.180, 0.185), 0.0) * light, pane, glass);
  } else if (vPart < 1.5) {
    col = mix(stageSurface(vLocal.y < 0.5 ? vec3(0.17, 0.19, 0.19) : vec3(0.25, 0.28, 0.283), 0.0), snowTone(blown), 0.75 * lying(blown + (vLocal.y < 0.5 ? 0.08 : -0.06), 0.02)) * light;
    if (vLocal.y < 0.5) col += LAMP * vAmb.a * vAmb.a * 0.15;
  } else if (vPart < 2.5) {
    col = vec3(0.10, 0.115, 0.12) * light + LAMP * vAmb.a * vAmb.a * 0.20;
  } else {
    // Dome: concentric steps and ribs in dark glass, an oculus lit from below.
    float px = max(fwidth(radius), 1e-3), ring = radius / 0.36;
    float groove = stripe(ring, px / 0.36, 0.16);
    float rib = stripe(vTurn * 24.0, clamp(fwidth(vTurn) * 24.0, 1e-3, 24.0), 0.07);
    vec3 step2 = normalize(n + vec3(vLocal.x, 0.0, vLocal.z) / max(radius, 0.05) * 0.20 * (fract(ring) - 0.5));
    vec3 pane = stageSurface(vec3(0.030, 0.044, 0.048), 0.0) * light + mirror(reflect(rd, step2)) * (0.10 + 0.85 * fres);
    float bars = 1.0 - groove * mix(1.0, rib, ss(0.35, 0.7, radius));
    col = mix(pane, stageSurface(vec3(0.17, 0.20, 0.205), 0.0) * light, bars);
    // Smooth warm glass sheds; a crescent stays in the lee of the rim and thin lines along the steps.
    float lee = dot(vLocal.xz, vec2(-0.57, 0.82)) / ${float(CITY_DOME.rim)};
    float lie = lying(blown + 0.34 * lee + 0.18 * bars + 0.30 * exp(-3.5 * (${float(+(CITY_DOME.rim * 0.88).toFixed(3))} - radius)) - 0.20, px) * ss(0.40, 1.0, radius);
    col = mix(col, snowTone(blown) * light, 0.88 * lie);
    col += LAMP * vAmb.a * vAmb.a * (0.75 * ss(0.30 + px, 0.30 - px, radius) + 0.22 * exp(-3.0 * radius));
    col *= 0.62 + 0.38 * ss(0.0, 0.5, ${float(CITY_DOME.rim * 0.88)} - radius);
  }
  outColor = finish(cityAir(col, vAir, dist, vLocal.y));
}
`;
var CITY_LIGHT_VERT = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + CITY_CAM_GLSL + CITY_LIGHT_GLSL + `
layout(location = 0) in vec2 aQuad;      // -1..1 quad
layout(location = 1) in vec4 aInstPos;   // beacon and steam: x, y, z, size; traffic: lane, height, start, width
layout(location = 2) in vec4 aInstVar;   // kind (0 beacon, 1 and 2 avenue, 3 and 4 cross street, 5 steam), speed, phase, span
out vec2 vUv;
flat out vec4 vCol;                      // colour, kind
flat out float vSeed;
vec3 street(float a, float b, float y){ return vec3(avenueX(b) + a, y, b - ${float(CITY_AVENUE.lean)} * a); }
void main(){
  float kind = aInstVar.x, night = uMisc.y, lamps = cityLamps(), focal = F * uWin.y;
  vec3 at = aInstPos.xyz, eye = cityEye();
  float size = aInstPos.w;
  vUv = aQuad; vSeed = aInstVar.w;
  if (kind > 0.5 && kind < 4.5) {
    bool avenue = kind < 2.5, away = kind < 1.5 ? false : kind < 2.5 ? true : kind > 3.5;
    float dir = away ? 1.0 : -1.0, span = aInstVar.w;
    float s = fract(aInstVar.z + dir * uTime * aInstVar.y / span), run = aInstPos.z + s * span;
    float stretch = mix(0.30, 0.95, max(night, 0.7 * lamps));
    float reach = run + dir * (aQuad.y - 1.0) * stretch;
    vec3 p = avenue ? street(aInstPos.x, reach, aInstPos.y) : street(reach, aInstPos.x, aInstPos.y);
    float px = distance(p, eye) / (focal * uDpr), wide = max(size, 0.75 * px);
    p += (avenue ? vec3(1.0, 0.0, -${float(CITY_AVENUE.lean)}) : vec3(${float(CITY_AVENUE.lean)}, 0.0, 1.0)) * aQuad.x * wide;
    // Ends of the run fade out, so a car never pops when its lap restarts.
    float fade = ss(0.0, 0.05, s) * ss(1.0, 0.95, s) * exp(-distance(p, eye) * 0.011) * (size / wide);
    vCol = vec4((away ? vec3(1.0, 0.13, 0.07) : vec3(1.0, 0.86, 0.64)) * fade * mix(0.35, 1.25, lamps), kind);
    gl_Position = cityProject(p);
    return;
  }
  float glow;
  if (kind < 0.5) {
    float pulse = fract(uTime * 0.36 + aInstVar.z);
    glow = (ss(0.0, 0.10, pulse) * ss(0.42, 0.14, pulse) * 0.85 + 0.10) * lamps * exp(-distance(at, eye) * 0.006);
    vCol = vec4(vec3(1.0, 0.16, 0.10) * glow, kind);
  } else {
    // Each puff rises, leans with the breeze, swells and thins to nothing before it starts again.
    float t = fract(aInstVar.z + uTime * aInstVar.y);
    float draught = 0.45 + size;
    at += draught * vec3(1.5 * t * t + 0.16 * sin(5.0 * t + 6.0 * aInstVar.w), 4.2 * t - 0.9 * t * t, -0.1 * t);
    size *= 0.50 + 1.7 * t;
    glow = ss(0.0, 0.16, t) * pow(1.0 - t, 1.5);
    vCol = vec4((dot(cityHaze(), LUMA) * vec3(0.84, 0.95, 0.96) * 0.42 + vec3(1.0, 0.62, 0.30) * 0.05 * lamps * night + 0.02) * glow, kind);
  }
  vec4 clip = cityProject(at);
  clip.xy += aQuad * size * 2.0 * focal / (uRes / uDpr);
  gl_Position = clip;
}
`;
var CITY_LIGHT_FRAG = GL3_COMMON_HEADER + `
in vec2 vUv;
flat in vec4 vCol;
flat in float vSeed;
out vec4 outColor;
void main(){
  float r2 = dot(vUv, vUv), shape;
  if (vCol.a > 4.5) {
    float body = max(0.0, 1.0 - r2);
    float wisp = 0.6 * vn(vUv * vec2(1.9, 1.3) + vSeed * 37.0) + 0.4 * vn(vUv * vec2(4.2, 2.8) - vSeed * 19.0);
    shape = body * ss(0.28, 0.80, wisp + 0.18 * body);
  } else if (vCol.a > 0.5) {
    // A lamp at the front of the quad and the streak it leaves behind.
    float lane = max(0.0, 1.0 - vUv.x * vUv.x), back = 0.5 + 0.5 * vUv.y;
    shape = lane * (0.55 * back * back * back + 0.9 * ss(0.62, 0.86, vUv.y) * ss(1.0, 0.90, vUv.y));
  } else {
    if (r2 > 1.0) discard;
    shape = exp(-r2 * 9.0) + 0.30 * (1.0 - r2) * exp(-r2 * 2.5);
  }
  outColor = vec4(vCol.rgb * shape, 1.0);
}
`;

// src/companion-stage/shader-forest.ts
var f2 = (n) => {
  const s = String(n);
  return /[.e]/.test(s) ? s : s + ".0";
};
var FOREST_TERR_GLSL = `
const float ZNEAR = ${f2(FOREST_CAMERA.near)};
const float ZFAR = ${f2(FOREST_CAMERA.far)};
const float BOWL = 0.0006;
float forestEye(float elev){ return ${f2(FOREST_CAMERA.eye)} + ${f2(FOREST_CAMERA.climb)} * elev; }
float forestTilt(float elev){ return ${f2(FOREST_CAMERA.tilt)} + ${f2(FOREST_CAMERA.pitch)} * elev; }
vec3 forestCam(float elev){ return vec3(0.0, forestEye(elev), 0.0); }
float bank(float th){ return -0.012 + 0.085 * th * th / (1.0 + 0.6 * th * th) + 0.011 * sin(5.3 * th + 0.6) + 0.006 * sin(11.0 * th + 2.0); }
float forestH(vec2 p){ float z = max(p.y, 0.05); return (bank(p.x / z) + BOWL * z) * z; }
float trailTh(float z){ return ${f2(FOREST_TRAIL.lean)} + ${f2(FOREST_TRAIL.swing)} * sin(${f2(FOREST_TRAIL.turns)} * log(z) + ${f2(FOREST_TRAIL.phase)}); }
`;
var FOREST_WIND_GLSL = `
const vec2 WIND = vec2(0.86, -0.51);
float breezeAt(vec2 p){
  float along = dot(p, WIND), across = p.x * 0.51 + p.y * 0.86;
  return 0.5 + 0.32 * sin(along * 0.21 - uTime * 0.83 + 1.1 * sin(across * 0.13)) + 0.18 * sin(along * 0.47 - uTime * 1.37 + across * 0.19);
}
`;
var PALETTE2 = { pKey: "vec3", pSky: "vec3", pMist: "vec3", pGlow: "vec3", pMoss: "vec3", pLeaf: "vec3", pSun: "vec4", pAir: "vec4" };
var palette3 = (qualifier) => Object.entries(PALETTE2).map(([name, type]) => `${qualifier}${type} ${name};
`).join("");
var FOREST_PALETTE_GLSL = `
// pSun: xy where the light stands in tangent units, z shaft strength, w low raking sun
// pAir: x mist per metre, y snow, z wetness, w dull light
void forestPalette(){
  const vec3 LUMA = vec3(0.30, 0.59, 0.11);
  float tint = uSeasonTint.r / max(uSeasonTint.g, 0.01), night = uMisc.y, dull = uAtmosphereExt.y;
  float cold = ss(0.1, 0.6, uWeatherEnv.y);
  float fall = ss(1.05, 1.36, tint) * (1.0 - cold), fresh = ss(1.04, 0.86, tint) * (1.0 - cold);
  float low = 1.0 - ss(0.14, 0.50, uKeyDir.y), lum = dot(uAmb, LUMA);
  pKey = mix(uKeyCol, vec3(dot(uKeyCol, LUMA)), 0.15) * mix(0.34, 1.15, night);
  pSky = lum * mix(mix(vec3(0.62, 1.04, 0.92), vec3(0.72, 0.98, 1.02), dull), vec3(0.44, 0.96, 1.30), night) * (1.0 + 0.25 * dull + 0.9 * night);
  pMist = mix(lum * mix(vec3(0.42, 0.90, 0.84), vec3(0.62, 0.98, 1.00), dull), uStageFog.rgb, mix(0.20 + 0.12 * low, 0.35, night)) * (1.0 + 0.10 * dull + 0.35 * night + 0.35 * uWeatherEnv.x * dull);
  pGlow = mix(pKey * mix(vec3(0.62, 0.70, 0.56), vec3(0.62, 0.62, 0.62), low), uStageFog.rgb * 1.05, dull);
  pMoss = mix(mix(vec3(0.128, 0.200, 0.046), vec3(0.138, 0.245, 0.050), fresh), vec3(0.190, 0.190, 0.045), fall);
  pLeaf = mix(mix(vec3(0.070, 0.190, 0.070), vec3(0.090, 0.250, 0.070), fresh), vec3(0.120, 0.165, 0.055), fall);
  float wet = 1.0 - 0.24 * uWeatherEnv.x;
  pMoss = mix(pMoss, dot(pMoss, LUMA) * vec3(0.80, 1.08, 0.72), 0.45 * max(dull, cold));
  pMoss *= wet; pLeaf *= wet;
  float ahead = max(uKeyDir.z, 0.25);
  pSun = vec4(uKeyDir.xy / ahead, (1.0 - 0.80 * dull) * (1.0 - 0.45 * night), low);
  pAir = vec4(0.021 + 0.006 * low + 0.011 * dull + 0.022 * uWeatherEnv.x * dull + 0.030 * max(uAtmosphereExt.x, 0.0) + 0.010 * uMisc.w * (1.0 - dull) + 0.006 * night, uWeatherEnv.y, uWeatherEnv.x, dull);
}
`;
var FOREST_AIR_GLSL = `
// colour of deep mist along a view direction s = rd.xy / rd.z: dusky between the
// trunks, luminous where the trail opens into the glade and around the light
vec3 mistAt(vec2 s){
  vec2 v = s - vec2(0.02, 0.24), d = s - pSun.xy;
  float glade = exp(-dot(v * v, vec2(7.0, 5.0))), light = exp(-1.25 * dot(d, d));
  return pMist * (0.50 + 0.42 * ss(-0.05, 0.75, s.y)) + pGlow * (0.34 * glade + 0.42 * light);
}
// share of mist in front of a point z away and h above the floor: it pools low
float mistBy(float z, float h){ return 1.0 - exp(-max(z - 3.0, 0.0) * pAir.x * (1.0 + 0.7 * exp(-0.35 * max(h, 0.0)))); }
// Komorebi: gaps in the canopy projected along the light, so one patch of sun
// falls across floor, roots and ferns alike and rocks gently with the crowns.
float dapple(vec3 p){
  vec2 q = p.xz - uKeyDir.xz / max(uKeyDir.y, 0.42) * p.y + 0.16 * vec2(sin(uTime * 0.47 + p.z * 0.2), cos(uTime * 0.39 + p.x * 0.2));
  float n = 0.62 * vn(q * 0.52 + 3.7) + 0.38 * vn(q * 1.45 + 11.0);
  return mix(ss(0.47, 0.66, n), 0.42, 0.85 * pAir.w);
}
vec3 flashLight(){ return vec3(0.20, 0.26, 0.38) * uWeatherEnv.w; }
`;
var VERTEX_HEADER2 = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + palette3("flat out ") + FOREST_TERR_GLSL + FOREST_WIND_GLSL + FOREST_PALETTE_GLSL;
var FRAGMENT_HEADER = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + GL3_FRAG_HELPERS + palette3("flat in ") + FOREST_AIR_GLSL;
var FOREST_BASE_VERT = VERTEX_HEADER2 + `
layout(location = 0) in vec2 aPos;
flat out vec4 pView; // eye height, tilt, one pixel in tangent units
void main(){
  forestPalette();
  pView = vec4(forestEye(uWin.w), forestTilt(uWin.w), 1.0 / (F * uWin.y * uDpr), 0.0);
  gl_Position = vec4(aPos, 0.99999, 1.0);
}
`;
var FOREST_FLOOR_GLSL = `
// value noise whose cells follow the pixel footprint, blended between octaves
float grain(vec2 p, float cell){
  float lod = log2(cell), o = floor(lod);
  vec2 q = p * exp2(-o);
  return mix(vn(q), vn(q * 0.5), lod - o);
}

vec3 floorAt(vec2 s, float z, float px, float eye){
  float th = s.x;
  vec2 p = vec2(th * z, z), lit = normalize(uKeyDir.xz + vec2(1e-4)) * 0.30;
  // features shrink with the logarithm of the distance, so none turns to dust at the far end
  vec2 at = vec2(th, 0.36 * log(z));
  float foot = z * z * px / eye; // metres of floor under one pixel, front to back
  float near = ss(1.1, 0.25, foot);
  float hump = vn(p * vec2(1.05, 0.80)), relief = hump - vn(p * vec2(1.05, 0.80) + lit);
  float tuft = grain(at, 2.2 * px), clump = grain(at * vec2(1.0, 1.3) + 3.0, 7.0 * px);
  float broad = vn(at * vec2(8.0, 13.0) + 5.0);
  // needle trail: soft worn edges, moss creeping in from both sides
  float d = p.x - z * trailTh(z), half_ = 0.50 + 0.012 * z;
  float trail = ss(0.32, -0.30, abs(d) - half_ + 0.55 * (hump - 0.5) + 0.40 * (clump - 0.5));
  float L = 0.34 + 1.15 * relief * near + 0.42 * (clump - 0.5) + 0.60 * (tuft - 0.5) + 0.35 * (broad - 0.5);
  vec3 moss = mix(pMoss * vec3(0.34, 0.42, 0.55), pMoss * vec3(1.45, 1.30, 1.0), clamp(L, 0.0, 1.0));
  moss = mix(moss, pLeaf * (0.45 + 1.0 * tuft), 0.70 * ss(0.50, 0.72, broad) * (1.0 - trail)); // low ferns and sorrel
  vec3 needles = mix(vec3(0.085, 0.055, 0.032), vec3(0.250, 0.158, 0.085), 0.55 * tuft + 0.45 * clump) * (1.0 - 0.32 * pAir.z);
  vec3 alb = mix(moss, needles, 0.90 * trail);
  // snow rests in the hollows and along the open trail, and thins out under the boughs
  float lie = 0.55 * (1.0 - hump) + 0.35 * broad + 0.22 * trail + 0.25 * (clump - 0.5);
  float snow = ss(0.0, 0.26, lie - 1.02 + 0.80 * pAir.y) * ss(0.2, 0.6, pAir.y);
  alb = mix(alb, vec3(0.74, 0.80, 0.88), 0.92 * snow);
  float sun = dapple(vec3(p.x, 0.0, p.y));
  float slope = clamp(0.62 + 1.7 * relief * near, 0.10, 1.3);
  vec3 col = alb * (pKey * sun * slope * (0.72 + 0.35 * uKeyDir.y) + pSky * (0.50 + 0.40 * clamp(L + 0.5 * snow, 0.0, 1.0)));
  // rain leaves the trail glistening with the pale light behind the trees
  col += mistAt(vec2(s.x, 0.25)) * pAir.z * (0.10 + 0.34 * trail) * ss(0.40, 0.75, 0.6 * clump + 0.4 * (1.0 - hump)) * ss(-0.5, -0.05, s.y);
  return col;
}

`;
var FOREST_FLOOR_VERT = VERTEX_HEADER2 + `
layout(location = 0) in vec2 aPos;       // x: across the view (-1..1), y: near to far (0..1)
out vec3 vRel;
void main(){
  forestPalette();
  float z = 0.9 * exp(aPos.y * ${f2(Math.log(FOREST_CAMERA.floor / 0.9))}), th = aPos.x * 0.52 * uWin.x / (uWin.y * F);
  vec3 p = vec3(th * z, forestH(vec2(th * z, z)), z), ro = forestCam(uWin.w);
  vRel = p - ro;
  gl_Position = projectWin(p, ro, forestTilt(uWin.w), ZNEAR, ZFAR);
}
`;
var FOREST_FLOOR_FRAG = FRAGMENT_HEADER + FOREST_TERR_GLSL + FOREST_FLOOR_GLSL + `
in vec3 vRel;
out vec4 outColor;
void main(){
  vec2 s = vRel.xy / vRel.z;
  vec3 col = floorAt(s, vRel.z, 1.0 / (F * uWin.y * uDpr), forestEye(uWin.w));
  outColor = finish(mix(col, mistAt(s), mistBy(vRel.z, 0.0)) + flashLight());
}
`;
var FOREST_BASE_FRAG = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS + palette3("flat in ") + FOREST_TERR_GLSL + FOREST_AIR_GLSL + FOREST_FLOOR_GLSL + `
flat in vec4 pView;
out vec4 outColor;
const vec2 STAND[${FOREST_STANDS.length}] = vec2[${FOREST_STANDS.length}](${FOREST_STANDS.map((s) => `vec2(${s.map(f2).join(", ")})`).join(", ")});
float edge(float d, float px){ return clamp(d / px + 0.5, 0.0, 1.0); }
// One stand of old conifers: X across it, h above its floor, px metres per pixel.
// Returns how much of the pixel it hides and how much sky light that part catches.
vec2 stand(float X, float h, float gap, float seed, float px){
  vec2 r = vec2(0.0);
  float at = floor(X / gap - 0.5), fine = ss(0.34, 0.09, px);
  for (int k = 0; k < 2; k++) {
    float n = at + float(k), a = hash21(vec2(n + 0.5, seed)), b = fract(a * 57.31), c = fract(a * 23.71);
    float tall = 30.0 + 20.0 * b, t = h / tall;
    float x = X - (n + 0.75 + 0.5 * a) * gap - 0.10 * t * t * sin(uTime * 0.6 + a * 30.0), ax = abs(x);
    float girth = (0.28 + 0.36 * c) * (1.0 - 0.72 * t) * (1.0 + 0.9 * exp(-1.2 * h));
    float trunk = edge(girth - ax, px);
    // boughs hang in shelves: each droops outward, ends round and has its own reach
    float half1 = x < 0.0 ? 0.5 : 0.0, tier = (h + 0.42 * ax + 0.09 * ax * ax) / 1.9 + 7.0 * c + half1 + 0.16 * fine * abs(2.0 * fract(1.7 * ax + 0.4 * h + a) - 1.0), row = floor(tier), up = tier - row;
    float reach = fract(sin(row * 12.7 + a * 91.0 + 6.2 * half1) * 437.5);
    float crown = ss(0.12 + 0.16 * c, 0.34 + 0.10 * c, t) * (1.0 - 0.55 * ss(0.55, 1.05, t));
    float half_ = gap * 0.70 * crown * (0.30 + 0.70 * reach) * ss(-0.16, 0.30, up) * (1.0 - 0.72 * up);
    half_ *= 1.0 + fine * (0.09 * sin(6.1 * h + 40.0 * a) + 0.07 * sin(14.3 * h + 9.0 * ax));
    float leaf = edge(half_ - ax, max(px, 0.24 * half_));
    r = mix(r, vec2(1.0, 0.10 + 0.26 * ss(-1.0, 1.0, x / girth)), trunk);
    r = mix(r, vec2(1.0, 0.24 + 0.70 * ss(0.0, 1.0, up) * (0.5 + 0.5 * min(ax / max(half_, 0.1), 1.0))), leaf);
  }
  return r;
}

void main(){
  vec2 q = viewQ();
  vec3 rd = viewRay(q, pView.y);
  vec2 s = rd.xy / rd.z;
  float px = pView.z, eye = pView.x, m = s.y - bank(s.x);
  float z = 2.0 * eye / (sqrt(m * m + 4.0 * BOWL * eye) - m);
  vec3 air = mistAt(s), col = vec3(0.0);
  float through = 1.0;
  // nearest first; stands hidden behind nearer ones cost nothing
  for (int j = 0; j < ${FOREST_STANDS.length}; j++) {
    float Z = STAND[j].x;
    if (Z > z || through < 0.02) break;
    float h = eye + s.y * Z - forestH(vec2(s.x * Z, Z));
    vec2 tree = stand(s.x * Z + 3.7 * float(j), h, STAND[j].y, 3.0 + 11.0 * float(j), px * Z);
    vec3 body = pLeaf * pSky * (0.25 + 0.95 * tree.y) + pGlow * pLeaf * 0.6 * tree.y;
    col += through * tree.x * mix(body, air, mistBy(Z, h));
    through *= 1.0 - tree.x;
  }
  if (through > 0.02) {
    // the open sky survives only as a pale veil high between the crowns
    float veil = ss(0.34, 1.15, s.y) * (0.40 - 0.22 * pAir.w);
    vec3 back = veil > 0.0 ? mix(air, sampleStageSkyLinear(rd), veil) : air;
    if (z < 150.0) back = mix(mix(floorAt(s, z, px, eye), air, mistBy(z, 0.0)), back, ss(60.0, 150.0, z));
    col += through * back;
  }
  outColor = finish(col + flashLight());
}
`;
var FOREST_TRUNK_VERT = VERTEX_HEADER2 + `
layout(location = 0) in vec3 aVert;      // x: around the trunk (-1..1), y: root to top (0..1)
layout(location = 1) in vec4 aInst;      // x: worldX, y: worldZ, z: height, w: radius
layout(location = 2) in vec4 aVar;       // x: seed, y: lean, z: boulder, w: moss
out vec3 vPos;
out vec3 vNormal;
out vec4 vBark;                          // around (m), height above the floor (m), seed, moss
flat out float vRock;
// A boulder is a ball cut by leaning planes, |x|^8 + sum (x.m)^8 = 1: ridges, faces and normals are all
// closed-form. No plane comes near level, so no boulder ends in a table top.
vec3 boulder(vec3 d, float seed, out vec3 n){
  float sum = 1.0;
  n = d;
  for (int i = 0; i < 7; i++) {
    float a = hash21(vec2(float(i) + 0.5, 61.0 * seed)), b = fract(a * 57.31), az = 2.4 * float(i) + 1.6 * a, up = mix(-0.10, 0.88, b);
    vec3 m = vec3(cos(az) * cos(up), sin(up), sin(az) * cos(up)) / mix(0.54, 0.82, fract(a * 23.71));
    float t = max(dot(d, m), 0.0), t2 = t * t, t4 = t2 * t2;
    sum += t4 * t4;
    n += t4 * t2 * t * m;
  }
  return d * pow(sum, -0.125);
}
void main(){
  forestPalette();
  vec2 face = -normalize(aInst.xy), side = vec2(face.y, -face.x);
  float rock = aVar.z, tall = min(aInst.z, 1.35 * length(aInst.xy) + 4.5);
  float phi = aVert.x * mix(1.80, 3.1416, rock), w = phi + 40.0 * aVar.x, R = aInst.w;
  float h = aVert.y * aVert.y * mix(tall, aInst.z, rock);
  // buttressed roots spread into the floor and die away into shallow flutes
  float lobe = 0.5 + 0.5 * sin(5.0 * w), fine = sin(9.0 * w + 30.0 * aVar.x);
  float foot = exp(-h / (0.62 * R + 0.15)), root = 0.22 + 0.95 * lobe * lobe;
  float r = R * (1.0 - 0.7 * h / aInst.z + foot * root + 0.055 * (2.0 * lobe - 1.0) + 0.025 * fine);
  float dr = R * (foot * 0.95 * 2.0 * lobe * 2.5 * cos(5.0 * w) + 0.275 * cos(5.0 * w) + 0.225 * cos(9.0 * w + 30.0 * aVar.x));
  float dh = -R * foot * root / (0.62 * R + 0.15) - 0.7 * R / aInst.z;
  vec2 out_ = face * cos(phi) + side * sin(phi), tang = -face * sin(phi) + side * cos(phi);
  vec2 xz = aInst.xy + out_ * r;
  vec3 n = vec3(out_ - tang * dr / max(r, 0.05), -dh).xzy;
  if (rock > 0.5) {
    float up = 1.5708 * aVert.y, H = aInst.z;
    vec3 p = boulder(vec3(out_.x * cos(up), sin(up), out_.y * cos(up)), aVar.x, n);
    // each is longer one way and leans; its moss runs out over the floor, so it never ends in a hard line
    vec2 span = R * vec2(1.28 - 0.40 * aVar.x, 0.88 + 0.40 * aVar.x), lean = 0.34 * R * vec2(cos(40.0 * aVar.x), sin(40.0 * aVar.x));
    float skirt = exp(-p.y / 0.16);
    h = p.y * H;
    xz = aInst.xy + p.xz * span * (1.18 - 0.34 * p.y + 0.24 * skirt) + lean * p.y;
    n.xz /= span;
    n = normalize(vec3(n.x, (n.y - dot(lean, n.xz)) / H, n.z));
    n.y += 0.9 * skirt;
  }
  float t = h / aInst.z;
  xz += WIND * (0.10 * t * t * aInst.z * 0.05 * breezeAt(aInst.xy)) * (1.0 - rock);
  xz.x += aVar.y * t * t;
  vPos = vec3(xz.x, mix(forestH(xz), forestH(aInst.xy), ss(0.0, 2.0, h)) - mix(0.10, 0.03 + 0.05 * aInst.z, rock) + h, xz.y);
  vNormal = normalize(n);
  vBark = vec4(mix(w * R, xz.x + 0.7 * xz.y, rock), h, aVar.x, aVar.w);
  vRock = rock;
  gl_Position = projectWin(vPos, forestCam(uWin.w), forestTilt(uWin.w), ZNEAR, ZFAR);
}
`;
var FOREST_TRUNK_FRAG = FRAGMENT_HEADER + `
in vec3 vPos;
in vec3 vNormal;
in vec4 vBark;
flat in float vRock;
out vec4 outColor;
void main(){
  vec3 rel = vPos - vec3(0.0, ${f2(FOREST_CAMERA.eye)} + ${f2(FOREST_CAMERA.climb)} * uWin.w, 0.0);
  float z = rel.z, px = z / (F * uWin.y * uDpr), h = vBark.y;
  vec2 s = rel.xy / z;
  vec3 n = normalize(vNormal), rd = normalize(rel);
  // fibrous bark: long strips that lean, split and rejoin; relief fades before it could shimmer
  vec2 b = vec2(vBark.x, h) + 13.0 * vBark.z;
  float warp = vn(b * vec2(2.3, 0.55));
  float strip = vn(vec2(b.x * 8.5 + 2.6 * warp, b.y * 0.62)), fibre = vn(vec2(b.x * 24.0 + 5.0 * warp, b.y * 1.9));
  float coarse = ss(0.085, 0.030, px), fineK = ss(0.030, 0.010, px);
  float groove = mix(0.55, ss(0.16, 0.62, abs(2.0 * strip - 1.0)), coarse), thread = mix(0.5, fibre, fineK);
  float bark = groove * (0.70 + 0.60 * thread);
  vec3 alb = mix(vec3(0.072, 0.053, 0.042), mix(vec3(0.245, 0.176, 0.128), vec3(0.212, 0.200, 0.176), warp), bark);
  // moss climbs from the roots, thickest in the flutes and on the weather side
  float patchy = vn(b * vec2(0.9, 0.42) + 21.0);
  float creep = vBark.w * (1.20 * exp(-0.50 * h) + 0.16) + 0.55 * (patchy - 0.45) + 0.25 * (warp - 0.5) + 0.24 * (1.0 - groove) + 0.30 * n.y + 0.14 * n.x;
  float moss = ss(0.34, 0.72, creep);
  float cushion = fineK > 0.0 ? mix(0.55, 0.55 * vn(ROT * b * 4.3) + 0.45 * vn(ROT * ROT * b * 3.7 + 5.0), fineK) : 0.55;
  float snow = ss(0.25, 0.70, n.y + 0.35 * (cushion - 0.5) - 0.28 + 0.35 * pAir.y);
  vec3 green = pMoss * (0.34 + 0.92 * cushion) * (0.72 + 0.40 * groove);
  if (vRock > 0.5) {
    // weathered stone: lumps bend the faces, clefts split them, moss fills both and leaves the steep sides bare
    vec2 c = vec2(b.x, 1.5 * b.y + 0.5 * vPos.z);
    float lump = vn(c * 3.1), rift = abs(2.0 * vn(ROT * c * vec2(1.5, 2.1) + 1.3 * warp) - 1.0);
    patchy = 0.4 * patchy + 0.6 * vn(c * 2.3 + 21.0);
    float whole = mix(0.80, ss(-0.02 - 5.0 * px, 0.24 + 9.0 * px, rift), coarse), frost = ss(0.1, 0.6, pAir.y);
    n = normalize(n + 1.5 * coarse * vec3(lump - vn(c * 3.1 + vec2(0.45, 0.0)), 0.6 * (lump - vn(c * 3.1 + vec2(0.0, 0.45))), 0.0));
    alb = mix(vec3(0.070, 0.078, 0.080), vec3(0.200, 0.205, 0.190), 0.55 * lump + 0.45 * thread) * mix(0.50, 1.0, whole) * (1.0 - 0.22 * frost);
    groove = lump;
    moss = ss(0.36, 0.74, n.y + 0.75 * (patchy - 0.5) + 0.35 * (lump - 0.5) + 0.30 * (1.0 - whole) + 0.35 * exp(-5.0 * max(h, 0.0)));
    green = mix(pMoss, vec3(0.045, 0.135, 0.050), 0.6 * frost) * (0.40 + 0.95 * cushion) * mix(0.62, 1.0, whole);
    // snow holds only on the crowns and ledges, in patches that end in the clefts
    snow = 0.94 * ss(0.62, 1.02, n.y + 0.85 * (patchy - 0.5) + 0.30 * (cushion - 0.5) + 0.25 * (whole - 0.8) + 0.12 * (pAir.y - 0.5));
  }
  alb = mix(alb, green, 0.90 * moss);
  alb *= 1.0 - 0.30 * pAir.z * (1.0 - moss);
  snow *= ss(0.3, 0.7, pAir.y);
  alb = mix(alb, vec3(0.74, 0.80, 0.88), 0.9 * snow);
  float side = dot(n, uKeyDir), sun = dapple(vPos) * mix(1.0, 0.75, ss(2.0, 14.0, h));
  float relief = 0.78 + 0.42 * groove * (1.0 - moss);
  float ao = mix(0.48, 1.0, ss(-0.1, 1.4, h)) * (0.66 + 0.34 * max(-dot(n, rd), 0.0));
  vec3 col = alb * (pKey * ss(-0.10, 0.85, side) * sun * relief * 1.35 + (pSky * (0.66 + 0.30 * n.y + 0.20 * n.x) + pMoss * pKey * 0.9 * exp(-0.6 * max(h, 0.0))) * ao * relief);
  // the bright glade lights whichever flank is turned toward it
  col += alb * pMist * 1.5 * ao * relief * max(n.x * -sign(rel.x) * 0.9 + 0.15 * n.y, 0.0) * ss(0.1, 1.2, abs(rel.x));
  // mist light wraps around the silhouette; rain leaves a cold sheen on it
  float rim = 1.0 - max(-dot(n, rd), 0.0);
  rim *= rim * rim;
  vec3 air = mistAt(s);
  col += air * rim * (0.16 + 0.50 * pAir.z * (0.4 + 0.6 * thread));
  outColor = finish(mix(col, air, mistBy(z, h)) + flashLight());
}
`;
var FOREST_FROND_VERT = VERTEX_HEADER2 + FOREST_AIR_GLSL + `
layout(location = 0) in vec2 aVert;      // x: across the rib (-1..1), y: along it (0..1)
layout(location = 1) in vec4 aRoot;      // x: worldX, y: height above the floor, z: worldZ, w: length
layout(location = 2) in vec4 aShape;     // x: yaw, y: rise, z: droop, w: seed
layout(location = 3) in vec4 aLook;      // x: fern, y: half width / length, z: open sky, w: tree phase
out vec2 vUv;                            // along, across
flat out vec2 vKind;                     // seed, fern: hashed per twig, so they must reach every pixel exactly
out vec3 vDeep;
out vec3 vTip;
out vec4 vSnow;
void main(){
  forestPalette();
  float u = aVert.y, v = aVert.x, a = abs(v), fern = aLook.x, seed = aShape.w, L = aRoot.w;
  vec2 dir = vec2(sin(aShape.x), cos(aShape.x)), across = vec2(dir.y, -dir.x);
  float breeze = breezeAt(aRoot.xz + 0.35 * L * dir);
  float bob = sin(uTime * mix(0.80, 1.25, fern) + 17.0 * seed + 6.28 * aLook.w);
  // the rib leaves the stem nearly level, bows under its own weight, and its tip lifts again
  float rise = aShape.y, droop = aShape.z + mix(0.016, 0.045, fern) * bob + mix(0.05, 0.10, fern) * (breeze - 0.5) + 0.12 * pAir.y * (1.0 - fern);
  float lift = mix(0.20, 0.0, fern);
  float run = u * (1.0 - 0.18 * droop * u), y = rise * u - droop * u * u + lift * u * u * u;
  float dy = rise - 2.0 * droop * u + 3.0 * lift * u * u;
  float hang = mix(0.52, -0.30, fern) + 0.35 * (seed - 0.5); // conifer sprays sag from the rib, fern leaflets spread
  float w = aLook.y * L;
  vec3 wp = vec3(aRoot.x, aRoot.y + forestH(aRoot.xz) - 0.03 * fern, aRoot.z);
  wp += vec3(dir.x * run, y, dir.y * run) * L;
  // no fern rib grows straight: each sweeps to one side, most toward its tip
  wp.xz += across * (v * w * cos(hang) + fern * (sin(29.0 * seed) * 0.24) * L * u * u) + WIND * (L * u * u * (mix(0.022, 0.085, fern) * (breeze - 0.5) + 0.006 * bob));
  wp.y -= a * w * sin(hang);
  vec3 T = normalize(vec3(dir.x, dy, dir.y)), S = vec3(across.x * cos(hang), -sin(hang), across.y * cos(hang));
  if (v < 0.0) S = vec3(-across.x * cos(hang), -sin(hang), -across.y * cos(hang));
  vec3 n = normalize(cross(T, S)) * (v < 0.0 ? -1.0 : 1.0);
  if (a < 0.5) n = normalize(vec3(-dir.x * dy, 1.0, -dir.y * dy));
  if (n.y < 0.0) n = -n;
  vec3 ro = forestCam(uWin.w), rel = wp - ro, rd = normalize(rel);
  float h = wp.y - forestH(wp.xz);
  float sun = mix(dapple(wp), 0.55, mix(0.55, 0.10, fern) * (1.0 - pAir.w));
  float lit = 0.25 + 0.75 * max(dot(n, uKeyDir), 0.0), back = max(dot(rd, uKeyDir), 0.0);
  back *= back;
  float open = aLook.z, inner = mix(0.42, 1.0, ss(0.0, 0.55, u));
  vec3 leaf = mix(pLeaf * mix(vec3(0.92, 0.96, 1.10), vec3(1.15, 1.04, 0.80), seed), pMoss * vec3(0.80, 1.05, 0.95), mix(0.20, 0.35 + 0.4 * seed, fern));
  vec3 light = pKey * sun * (0.55 * lit + 0.95 * back * mix(0.8, 1.0, fern)) * mix(0.45 + 0.55 * open, 1.0, fern) + pSky * (0.36 + 0.44 * open * (0.4 + 0.6 * n.y));
  light *= mix(1.0, 0.30 + 0.70 * ss(2.8, 6.2, rel.z), fern);
  float base = mix(1.0, ss(-0.05, 0.45, h), fern); // fronds rise out of their own shade
  vDeep = leaf * vec3(0.36, 0.42, 0.48) * light * inner * mix(0.5, 1.0, base);
  vTip = leaf * vec3(1.40, 1.36, 1.08) * light * mix(0.62, 1.0, inner) * base;
  float rim = pAir.z * (0.05 + 0.10 * fern);
  vec3 air = mistAt(rel.xy / rel.z);
  vTip += air * rim;
  float haze = mistBy(rel.z, h);
  vDeep = mix(vDeep, air, haze) + flashLight();
  vTip = mix(vTip, air, haze) + flashLight();
  vSnow = vec4(mix(vec3(0.74, 0.80, 0.88) * (pKey * sun * (0.35 + 0.4 * lit) + pSky * 0.85), air, haze) + flashLight(), ss(0.3, 0.85, pAir.y) * (0.35 + 0.65 * n.y) * mix(0.62 + 0.30 * open, 0.42, fern));
  vUv = vec2(u, v);
  vKind = vec2(seed, fern);
  gl_Position = projectWin(wp, ro, forestTilt(uWin.w), ZNEAR, ZFAR);
}
`;
var FOREST_FROND_FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + `
in vec2 vUv;
flat in vec2 vKind;
in vec3 vDeep;
in vec3 vTip;
in vec4 vSnow;
out vec4 outColor;
void main(){
  float u = vUv.x, a = abs(vUv.y), fern = vKind.y, left = vUv.y < 0.0 ? 0.5 : 0.0;
  float du = max(fwidth(u), 1e-4), dv = max(fwidth(vUv.y), 1e-4);
  // conifer twigs sweep well forward and differ in length; fern leaflets stand close, straight and even
  float count = mix(14.0, 25.0, fern), sweep = mix(0.52, 0.14, fern);
  float bent = u - sweep * a * (1.0 - 0.25 * a);
  bent += (1.0 - fern) * 0.030 * sin(17.0 * bent + 40.0 * vKind.x);
  float s = bent * count + left + 7.0 * vKind.x, id = floor(s), t = 2.0 * abs(s - id - 0.5);
  float own = hash21(vec2(id + 0.5, 61.0 * vKind.x + left));
  float outline = mix(ss(-0.12, 0.34, u) * pow(max(1.0 - u, 0.0), 0.62) * 1.22, ss(-0.05, 0.22, u) * pow(max(1.0 - u, 0.0), 0.80) * (1.16 + 0.12 * sin(19.0 * u + 50.0 * vKind.x)), fern);
  float reach = min(outline, 1.0) * mix(0.42 + 0.58 * own, 0.78 + 0.22 * own, fern);
  float k = a / max(reach, 0.02);
  // each twig is feathered in turn while there are pixels to show it, and melts into its neighbours when there are not
  float run = count * (du + sweep * dv), pxTwig = 1.0 / run, clear = ss(2.0, 5.5, pxTwig), feather = ss(4.0, 9.0, pxTwig) * (1.0 - fern);
  float barb = abs(2.0 * fract(a * 15.0 - 1.2 * t + own) - 1.0);
  float width = mix(1.24 - 0.10 * feather, 1.05, fern) * pow(max(1.0 - k, 0.0), mix(0.62, 0.45, fern)) - 0.62 * barb * feather;
  // every cut is as soft as it is steep on screen, needles included
  float twig = mix(0.86 - 0.40 * k * k, clamp((width - t) / (2.0 * run + 18.6 * dv * feather) + 0.5, 0.0, 1.0), clear);
  float body = clamp((reach - a) / dv + 0.5, 0.0, 1.0);
  // needles also comb the back of the bough, or its fold would stand against the light as a ruled edge
  float comb = (0.10 + 0.07 * sin(23.0 * u + 40.0 * vKind.x)) * abs(2.0 * fract(2.5 * count * u + 9.0 * vKind.x + left) - 1.0);
  body *= mix(1.0, clamp((a - comb) / (dv + 0.85 * count * du) + 0.5, 0.0, 1.0), feather);
  float rib = clamp((mix(0.018, 0.022, fern) * (1.2 - u) - a) / dv + 0.5, 0.0, 1.0) * (1.0 - 0.6 * feather * ss(0.1, 0.5, u));
  float cover = max(body * twig, rib) * ss(0.0, 1.5 * du, 1.0 - u);
  if (cover < 0.004) discard;
  // what differs from twig to twig fades out where two of them touch, so no colour steps from pixel to pixel
  float apart = clamp((1.0 - t) * 0.4 * pxTwig, 0.0, 1.0), tint = (own - 0.5) * apart;
  barb = mix(0.5, barb, apart) * feather;
  float shade = clamp(0.10 + 0.62 * mix(a, k, apart) + 0.34 * (1.0 - t) * clear - 0.22 * barb + 0.30 * tint, 0.0, 1.0);
  vec3 col = mix(vDeep, vTip, shade);
  col = mix(col, vDeep * 0.8 + vTip * 0.2, rib * 0.6);
  // snow lies in clumps along the twigs and leaves the green showing between and below them
  if (vSnow.a > 0.0) {
    float clump = vn(vec2(u * 9.0, vUv.y * 5.0) + 40.0 * vKind.x);
    col = mix(col, vSnow.rgb * (0.80 + 0.35 * clump), vSnow.a * ss(0.28, 0.82, 0.27 + 0.62 * clump + 0.40 * tint - 0.40 * t * clear - 0.22 * barb));
  }
  outColor = vec4(finish(col).rgb * cover, cover);
}
`;
var FOREST_SHADE_VERT = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + FOREST_TERR_GLSL + `
layout(location = 0) in vec2 aQuad;
layout(location = 1) in vec4 aInst;
layout(location = 2) in vec4 aVar;
out vec3 vShade;
void main(){
  float size = aInst.w * mix(3.4, 1.9, aVar.z) + 0.25;
  vec2 xz = aInst.xy + aQuad * size;
  vec3 wp = vec3(xz.x, forestH(xz), xz.y), ro = forestCam(uWin.w);
  vShade = vec3(aQuad, 0.72 * exp(-0.035 * aInst.y));
  gl_Position = projectWin(wp, ro, forestTilt(uWin.w), ZNEAR, ZFAR);
}
`;
var FOREST_SHADE_FRAG = GL3_COMMON_HEADER + `
in vec3 vShade;
out vec4 outColor;
void main(){
  float a = vShade.z * ss(1.0, 0.20, length(vShade.xy));
  outColor = vec4(mix(vec3(1.0), vec3(0.22, 0.30, 0.34), a), 1.0);
}
`;
var FOREST_SHAFT_VERT = VERTEX_HEADER2 + `
layout(location = 0) in vec2 aPos;
flat out vec2 pLens; // tilt, noise radius: shafts keep their width whether the light stands near or far
void main(){
  forestPalette();
  pLens = vec2(forestTilt(uWin.w), 7.0 + 5.5 * length(pSun.xy - vec2(0.0, 0.3)));
  gl_Position = vec4(aPos, 2.0 * depthFromVz(10.0, ZNEAR, ZFAR) - 1.0, 1.0);
}
`;
var FOREST_SHAFT_FRAG = FRAGMENT_HEADER + `
flat in vec2 pLens;
out vec4 outColor;
void main(){
  vec2 q = viewQ(), s = vec2(q.x, q.y - pLens.x) / F, d = s - pSun.xy;
  float r = length(d);
  vec2 dir = d / max(r, 1e-3);
  float wide = vn(dir * pLens.y + vec2(3.1, uTime * 0.020)), slim = vn(dir * pLens.y * 2.6 + vec2(uTime * 0.026, 9.0));
  float shaft = ss(0.34, 0.98, wide) * (0.62 + 0.38 * slim);
  float airy = 0.55 + 0.45 * vn(vec2(1.7 * r - 0.03 * uTime, 5.0 * wide));
  // the source itself is only a soft bloom: beams appear some way out, where gaps have parted them
  float reach = exp(-0.50 * r) * ss(0.10, 0.85, r) * ss(-0.24, 0.10, s.y);
  outColor = vec4(min(pGlow, vec3(1.6)) * (pSun.z * (mix(0.56, 0.27, pSun.w) * shaft * airy * reach + 0.10 * exp(-5.0 * r * r))), 1.0);
}
`;
var FOREST_MOTE_VERT = VERTEX_HEADER2 + `
layout(location = 0) in vec2 aQuad;
layout(location = 1) in vec4 aInst;      // x: worldX, y: height above the floor, z: worldZ, w: size
layout(location = 2) in vec4 aVar;       // four independent seeds
out vec3 vMote;                          // quad position, glow
flat out vec3 pHue;
void main(){
  forestPalette();
  float night = uMisc.y, t = uTime * (0.55 + 0.35 * aVar.y);
  vec3 home = vec3(aInst.x, forestH(aInst.xz) + aInst.y, aInst.z);
  // incommensurate slow turns: a wandering path that never visibly repeats
  vec3 p = home + vec3(sin(t * 0.61 + 40.0 * aVar.x) + 0.55 * sin(t * 1.07 + 23.0 * aVar.z), 0.42 * sin(t * 0.83 + 31.0 * aVar.y) + 0.24 * sin(t * 1.49 + 12.0 * aVar.w),
    cos(t * 0.53 + 17.0 * aVar.w) + 0.5 * sin(t * 0.91 + 29.0 * aVar.x)) * vec3(0.55, 0.60, 0.55);
  float pulse = 0.5 + 0.5 * sin(uTime * (0.75 + 0.55 * aVar.z) + 50.0 * aVar.w);
  float awake = (1.0 - ss(0.15, 0.5, uWeatherEnv.y)) * (1.0 - 0.85 * ss(0.2, 0.7, uWeatherEnv.z));
  float glow = mix(0.20 * pSun.z * (0.35 + 0.65 * pulse) * step(aVar.y, 0.6), (0.16 + 0.84 * pulse * pulse) * awake, night);
  pHue = mix(vec3(1.0, 0.95, 0.78) * min(pGlow, vec3(1.0)), mix(vec3(1.0, 0.74, 0.24), vec3(0.82, 0.98, 0.34), aVar.x * aVar.x), night);
  float size = aInst.w * mix(0.020, 0.21, night);
  vMote = vec3(aQuad, glow);
  vec4 clip = projectWin(p, forestCam(uWin.w), forestTilt(uWin.w), ZNEAR, ZFAR);
  clip.xy += aQuad * uProjection.xy * clamp(size, 0.0022 * p.z, 0.032 * p.z);
  gl_Position = glow < 0.004 ? vec4(2.0, 2.0, 2.0, 1.0) : clip;
}
`;
var FOREST_MOTE_FRAG = GL3_COMMON_HEADER + `
in vec3 vMote;
flat in vec3 pHue;
out vec4 outColor;
void main(){
  float r2 = dot(vMote.xy, vMote.xy);
  float halo = exp(-5.0 * r2) * ss(1.0, 0.6, r2), core = exp(-70.0 * r2);
  outColor = vec4((pHue * mix(halo, 0.42 * halo, uMisc.y) + (pHue * 0.7 + 0.3) * core * uMisc.y) * vMote.z, 1.0);
}
`;

// src/companion-stage/shader-earth.ts
var EARTH_FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + [
  "out vec4 outColor;",
  "// 3D value noise for seamless spherical continents & clouds (zero pole pinching)",
  "float hash31(vec3 p){ p = fract(p * vec3(443.897, 441.423, 437.195)); p += dot(p, p.yzx + 19.19); return fract((p.x + p.y) * p.z); }",
  "float vn3(vec3 p){",
  "  vec3 i = floor(p); vec3 f = fract(p); f = f * f * (3.0 - 2.0 * f);",
  "  float n000 = hash31(i), n100 = hash31(i + vec3(1,0,0)), n010 = hash31(i + vec3(0,1,0)), n110 = hash31(i + vec3(1,1,0));",
  "  float n001 = hash31(i + vec3(0,0,1)), n101 = hash31(i + vec3(1,0,1)), n011 = hash31(i + vec3(0,1,1)), n111 = hash31(i + vec3(1,1,1));",
  "  return mix(mix(mix(n000, n100, f.x), mix(n010, n110, f.x), f.y),",
  "             mix(mix(n001, n101, f.x), mix(n011, n111, f.x), f.y), f.z);",
  "}",
  "float fbm3d(vec3 p){",
  "  float v = 0.0, a = 0.52;",
  "  for (int i = 0; i < 4; i++) {",
  "    v += a * vn3(p);",
  "    p = p * 2.04 + vec3(1.7, 3.1, 2.3);",
  "    a *= 0.48;",
  "  }",
  "  return v;",
  "}",
  "float fbm3d5(vec3 p){",
  "  float v = 0.0, a = 0.50;",
  "  for (int i = 0; i < 5; i++) {",
  "    v += a * vn3(p);",
  "    p = p * 2.07 + vec3(2.1, 1.3, 3.7);",
  "    a *= 0.48;",
  "  }",
  "  return v;",
  "}",
  "vec2 sphHit(vec3 ro, vec3 rd, vec3 c, float r){",
  "  vec3 oc = ro - c;",
  "  float b = dot(oc, rd);",
  "  float h = b * b - (dot(oc, oc) - r * r);",
  "  if (h < 0.0) return vec2(-1.0);",
  "  h = sqrt(h);",
  "  return vec2(-b - h, -b + h);",
  "}",
  "mat2 rot2(float a){ float c = cos(a), s = sin(a); return mat2(c, -s, s, c); }",
  "float continentH(vec3 sp){",
  "  vec3 w = vec3(vn3(sp * 2.4 + 1.4), vn3(sp * 2.4 + 5.7), vn3(sp * 2.4 - 3.2)) - 0.5;",
  "  float base = fbm3d5(sp * 2.55 + w * 0.72);",
  "  float fine = (vn3(sp * 28.0 + w) - 0.5) * 0.055;",
  "  float ridge = 1.0 - abs(vn3(sp * 8.2 + w * 0.5) * 2.0 - 1.0);",
  "  return base + fine + ridge * ridge * 0.15;",
  "}",
  "float cloudDensity(vec3 sp, float t){",
  "  vec3 p = sp;",
  "  p.xz = rot2(t * 0.010) * p.xz;",
  "  vec3 sw = vec3(vn3(p * 3.8 + 2.0), vn3(p * 3.8 - 4.0), vn3(p * 3.8 + 7.0)) - 0.5;",
  "  float n = fbm3d5(p * 5.2 + sw * 1.25);",
  "  float band = 0.065 * sin(p.y * 14.0 + sw.x * 3.2);",
  "  return ss(0.51, 0.76, n + band);",
  "}",
  "vec3 deepSpace(vec3 rd, vec3 sunDir){",
  "  vec3 col = vec3(0.0025, 0.0038, 0.0095);",
  "  // faint tilted Milky Way nebula dust band",
  "  vec3 mw = normalize(vec3(rd.x * 0.8 + rd.y * 0.6, -rd.x * 0.6 + rd.y * 0.8, rd.z));",
  "  float band = exp(-mw.y * mw.y * 14.0);",
  "  float dust = fbm3d(mw * 5.2 + 3.0);",
  "  float rift = ss(0.40, 0.70, vn3(mw * 11.0 + 1.0));",
  "  col += mix(vec3(0.04, 0.06, 0.13), vec3(0.11, 0.08, 0.16), dust) * band * dust * (1.0 - 0.55 * rift);",
  "  // crisp multi-scale deep-space starfield with color temperature variation",
  "  for (int i = 0; i < 2; i++) {",
  "    float sc = i == 0 ? 110.0 : 210.0;",
  "    vec3 p = rd * sc;",
  "    vec3 id = floor(p); vec3 f = fract(p) - 0.5;",
  "    float h = hash31(id + float(i) * 31.0);",
  "    vec3 o = (vec3(hash31(id + 1.3), hash31(id + 2.7), hash31(id + 4.1)) - 0.5) * 0.55;",
  "    float d = length(f - o);",
  "    float tw = 0.72 + 0.28 * sin(uTime * (1.2 + h * 2.5) + h * 60.0);",
  "    float st = step(i == 0 ? 0.992 : 0.994, h) * ss(0.24, 0.02, d) * tw * (i == 0 ? 1.35 : 0.75);",
  "    vec3 scCol = h > 0.9975 ? vec3(0.76, 0.86, 1.0) : h > 0.995 ? vec3(1.0, 0.96, 0.88) : vec3(1.0, 0.82, 0.64);",
  "    col += scCol * st;",
  "  }",
  "  // distant solar glare when sun is in frame (tight realistic disc + subtle corona)",
  "  float sd = max(dot(rd, sunDir), 0.0);",
  "  col += vec3(1.0, 0.95, 0.86) * (pow(sd, 2400.0) * 5.0 + pow(sd, 260.0) * 0.14);",
  "  return col;",
  "}",
  "void main(){",
  "  vec2 q = viewQ();",
  "  float elev = uWin.w;",
  "  // orbital cupola rises higher above Earth limb and tilts downward as elev 0 -> 1",
  "  float tilt = mix(0.02, 0.24, elev);",
  "  vec3 rd = viewRay(q, tilt);",
  "  float R = 6.37;",
  "  float RAtm = 6.72;",
  "  float RCloud = 6.415;",
  "  vec3 ro = vec3(0.0, mix(0.66, 2.45, elev), 0.0);",
  "  vec3 center = vec3(0.0, -R + 0.32, mix(3.35, 4.95, elev));",
  "  // 24h solar illumination rotates around Earth: 12h sunlit day, 6h dawn, 18h dusk, 22-03h night city lights",
  "  float hr = uMisc.z;",
  "  float sunAng = (hr - 12.0) * 0.2617993878;",
  "  vec3 sunDir = normalize(vec3(sin(sunAng) * 0.94, 0.26 * cos(sunAng) + 0.14, -cos(sunAng) * 0.94));",
  "  vec3 col = deepSpace(rd, sunDir);",
  "  vec2 hitAtm = sphHit(ro, rd, center, RAtm);",
  "  vec2 hitEarth = sphHit(ro, rd, center, R);",
  "  float spin = uTime * 0.016 + 0.65;",
  "  if (hitEarth.x > 0.0) {",
  "    vec3 p = ro + rd * hitEarth.x;",
  "    vec3 n = normalize(p - center);",
  "    // planet-fixed rotated coordinates",
  "    vec3 sp = n;",
  "    sp.xz = rot2(spin) * sp.xz;",
  "    float h0 = continentH(sp);",
  "    float seaLevel = 0.575;",
  "    float landMask = ss(seaLevel - 0.010, seaLevel + 0.012, h0);",
  "    float coast = ss(seaLevel - 0.065, seaLevel + 0.005, h0) * (1.0 - landMask);",
  "    float lat = abs(sp.y);",
  "    float polar = ss(0.75, 0.87, lat + 0.09 * vn3(sp * 6.0));",
  "    // topographic relief normal perturbation on continents",
  "    float eps = 0.012;",
  "    vec3 t1 = normalize(cross(abs(n.y) < 0.9 ? vec3(0,1,0) : vec3(1,0,0), n));",
  "    vec3 t2 = cross(n, t1);",
  "    vec3 sp1 = n + t1 * eps; sp1.xz = rot2(spin) * sp1.xz;",
  "    vec3 sp2 = n + t2 * eps; sp2.xz = rot2(spin) * sp2.xz;",
  "    float dh1 = (continentH(normalize(sp1)) - h0) / eps;",
  "    float dh2 = (continentH(normalize(sp2)) - h0) / eps;",
  "    vec3 surfN = normalize(n - (t1 * dh1 + t2 * dh2) * 0.30 * landMask);",
  "    // bathymetry & biome albedo",
  "    vec3 deepSea = vec3(0.008, 0.036, 0.115);",
  "    vec3 shallowSea = vec3(0.025, 0.165, 0.255);",
  "    vec3 oceanCol = mix(deepSea, shallowSea, coast);",
  "    float arid = ss(0.42, 0.72, vn3(sp * 3.4 + 4.2)) * (1.0 - ss(0.38, 0.65, lat));",
  "    float mtn = ss(seaLevel + 0.10, seaLevel + 0.24, h0);",
  "    vec3 lush = vec3(0.055, 0.165, 0.065);",
  "    vec3 desert = vec3(0.36, 0.29, 0.18);",
  "    vec3 alpine = vec3(0.30, 0.28, 0.26);",
  "    vec3 landCol = mix(lush, desert, arid * 0.85);",
  "    landCol = mix(landCol, alpine, mtn * 0.8);",
  "    landCol = mix(landCol, vec3(0.86, 0.90, 0.95), ss(seaLevel + 0.21, seaLevel + 0.29, h0) * 0.85);",
  "    vec3 surfAlb = mix(oceanCol, landCol, landMask);",
  "    surfAlb = mix(surfAlb, vec3(0.82, 0.88, 0.94), polar);",
  "    // illumination + warm sunset terminator band",
  "    float ndl = dot(n, sunDir);",
  "    float reliefNdl = max(dot(surfN, sunDir), 0.0);",
  "    float dayMask = ss(-0.10, 0.14, ndl);",
  "    float termBand = exp(-pow((ndl - 0.01) / 0.11, 2.0));",
  "    vec3 sunTint = mix(vec3(1.0, 0.42, 0.16), vec3(1.15, 1.12, 1.05), ss(-0.04, 0.25, ndl));",
  "    // cloud deck shadow onto surface",
  "    vec3 cloudShP = normalize(sp + vec3(sunDir.x, sunDir.y, sunDir.z) * 0.018);",
  "    float cShadow = cloudDensity(cloudShP, uTime);",
  "    float sh = 1.0 - 0.58 * cShadow * dayMask;",
  "    vec3 surface = surfAlb * (sunTint * reliefNdl * sh * 1.48 + vec3(0.014, 0.024, 0.050));",
  "    // ocean specular sun-glint",
  "    vec3 hVec = normalize(sunDir - rd);",
  "    float spec = pow(max(dot(n, hVec), 0.0), 55.0) * (1.0 - landMask) * (1.0 - polar) * dayMask * sh;",
  "    surface += sunTint * spec * 0.95;",
  "    // crisp NASA-style golden metropolitan city light clusters & coastal webs on the dark night hemisphere",
  "    float nightMask = ss(0.10, -0.08, ndl);",
  "    if (nightMask > 0.005 && landMask > 0.10) {",
  "      float urbanRegion = ss(0.32, 0.66, vn3(sp * 8.5 + 9.1)) * (1.0 - polar) * (1.0 - mtn * 0.75);",
  "      float coastalBoost = ss(seaLevel + 0.14, seaLevel + 0.002, h0) * 0.85 + 0.35;",
  "      float metroHubs = pow(vn3(sp * 48.0 + 3.2), 3.6) * 4.5;",
  "      float pinpoint = pow(vn3(sp * 130.0 - 2.4), 3.2) * 5.8;",
  "      float web = pow(1.0 - abs(vn3(sp * 36.0 + 1.1) * 2.0 - 1.0), 8.0) * ss(0.36, 0.72, vn3(sp * 22.0 + 6.0)) * 2.2;",
  "      float cities = (metroHubs + pinpoint + web) * (0.28 + 0.95 * urbanRegion) * coastalBoost * landMask;",
  "      vec3 cityCol = mix(vec3(1.0, 0.62, 0.18), vec3(1.0, 0.90, 0.60), vn3(sp * 90.0));",
  "      surface += cityCol * cities * nightMask * 3.2;",
  "    }",
  "    // elevated drifting multi-layer cloud deck",
  "    vec2 hitCloud = sphHit(ro, rd, center, RCloud);",
  "    float cAlpha = 0.0;",
  "    if (hitCloud.x > 0.0) {",
  "      vec3 cp = normalize(ro + rd * hitCloud.x - center);",
  "      vec3 csp = cp; csp.xz = rot2(spin) * csp.xz;",
  "      cAlpha = cloudDensity(csp, uTime);",
  "      float cNdl = max(dot(cp, sunDir), 0.0);",
  "      vec3 cLit = sunTint * (cNdl * 1.38 + termBand * 0.36) + vec3(0.015, 0.025, 0.055);",
  "      // clouds veil day surface strongly, while letting bright nocturnal city glow diffuse gently through",
  "      surface = mix(surface, cLit * 0.86, cAlpha * mix(0.88, 0.45, nightMask));",
  "    }",
  "    // Fresnel Rayleigh blue atmospheric scatter over the globe + sunset terminator",
  "    float limb = pow(1.0 - max(dot(n, -rd), 0.0), 3.2);",
  "    vec3 rayleigh = vec3(0.20, 0.55, 1.05);",
  "    vec3 sunset = vec3(1.0, 0.38, 0.14);",
  "    vec3 atmoOver = mix(rayleigh, sunset, termBand * 0.78) * limb * (0.20 + 1.45 * dayMask + 0.55 * termBand);",
  "    // subtle polar aurora arc on the dark side",
  "    float aurLat = exp(-pow((lat - 0.66) / 0.08, 2.0));",
  "    float aurWave = ss(0.45, 0.85, vn3(sp * 14.0 + vec3(uTime * 0.18, 0.0, 0.0)));",
  "    atmoOver += mix(vec3(0.10, 0.95, 0.55), vec3(0.40, 0.25, 0.95), aurWave) * aurLat * aurWave * nightMask * 0.42;",
  "    col = surface + atmoOver;",
  "    gl_FragDepth = depthFromVz(rd.z * hitEarth.x, 0.2, 120.0);",
  "  } else {",
  "    gl_FragDepth = 0.99999;",
  "  }",
  "  // Outer atmospheric halo beyond Earth's horizon limb (glowing Rayleigh/Mie shell)",
  "  if (hitAtm.y > 0.0) {",
  "    float t0 = max(0.0, hitAtm.x);",
  "    float t1 = hitEarth.x > 0.0 ? min(hitAtm.y, hitEarth.x) : hitAtm.y;",
  "    if (t1 > t0) {",
  "      vec3 haloAcc = vec3(0.0);",
  "      float seg = (t1 - t0) / 6.0;",
  "      for (int i = 0; i < 6; i++) {",
  "        float ts = t0 + (float(i) + 0.5) * seg;",
  "        vec3 sp = ro + rd * ts;",
  "        vec3 sn = normalize(sp - center);",
  "        float altN = clamp((length(sp - center) - R) / (RAtm - R), 0.0, 1.0);",
  "        float dens = exp(-altN * 5.2);",
  "        float ndl = dot(sn, sunDir);",
  "        float lit = ss(-0.24, 0.20, ndl);",
  "        float term = exp(-pow((ndl + 0.02) / 0.16, 2.0));",
  "        float fwd = pow(max(dot(rd, sunDir), 0.0), 5.0);",
  "        vec3 sc = mix(vec3(0.22, 0.58, 1.08), vec3(1.0, 0.40, 0.15), term * 0.72) * (0.14 + 1.15 * lit + 0.65 * term + 0.45 * fwd * lit);",
  "        haloAcc += sc * dens * seg * 0.42;",
  "      }",
  "      col += haloAcc * (hitEarth.x > 0.0 ? 0.45 : 1.05);",
  "    }",
  "  }",
  "  outColor = finish(col);",
  "}"
].join("\n");
var EARTH_ORBIT_VERT = GL3_COMMON_HEADER + [
  "layout(location = 0) in vec2 aQuad;",
  "layout(location = 1) in vec4 aInstPos;",
  // x, y, z, size
  "layout(location = 2) in vec4 aInstVar;",
  // x: phase, y: speed, z: temp, w: unused
  "out vec2 vUv;",
  "out vec3 vCol;",
  "out float vAlpha;",
  "void main(){",
  "  float elev = uWin.w;",
  "  float tilt = mix(0.03, 0.24, elev);",
  "  vec3 ro = vec3(0.0, mix(0.76, 2.55, elev), 0.0);",
  "  float ph = aInstVar.x * 24.0 + uTime * aInstVar.y;",
  "  vec3 wp = aInstPos.xyz + vec3(sin(ph) * 0.22, cos(ph * 0.8) * 0.14, 0.0);",
  "  vec4 clip = projectWin(wp, ro, tilt, 0.2, 120.0);",
  "  float wCss = max(1.0, uRes.x / uDpr);",
  "  float hCss = max(1.0, uRes.y / uDpr);",
  "  clip.xy += aQuad * vec2(2.0 * F * uWin.y / wCss, 2.0 * F * uWin.y / hCss) * aInstPos.w;",
  "  gl_Position = clip;",
  "  vUv = aQuad;",
  "  vCol = mix(vec3(0.76, 0.88, 1.0), vec3(1.0, 0.88, 0.72), aInstVar.z);",
  "  vAlpha = 0.45 + 0.55 * sin(uTime * (1.2 + aInstVar.y * 2.0) + aInstVar.x * 50.0);",
  "}"
].join("\n");
var EARTH_ORBIT_FRAG = GL3_COMMON_HEADER + [
  "in vec2 vUv;",
  "in vec3 vCol;",
  "in float vAlpha;",
  "out vec4 outColor;",
  "void main(){",
  "  float r2 = dot(vUv, vUv);",
  "  if (r2 > 1.0) discard;",
  "  float core = exp(-r2 * 14.0);",
  "  float crossStar = (exp(-abs(vUv.y) * 18.0) * exp(-abs(vUv.x) * 3.5) + exp(-abs(vUv.x) * 18.0) * exp(-abs(vUv.y) * 3.5)) * 0.35;",
  "  outColor = vec4(vCol * (core + crossStar) * vAlpha * 0.85, 1.0);",
  "}"
].join("\n");

// src/companion-stage/renderer.ts
function compile(gl, type, source) {
  const shader = gl.createShader(type);
  if (!shader) throw new Error("Stage shader allocation failed");
  gl.shaderSource(shader, source);
  gl.compileShader(shader);
  if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
    const log = gl.getShaderInfoLog(shader);
    gl.deleteShader(shader);
    throw new Error(log ?? "Stage shader compilation failed");
  }
  return shader;
}
var triangle = new Float32Array([-1, -1, 3, -1, -1, 3]);
var quad = new Float32Array([-1, -1, 1, -1, 1, 1, -1, -1, 1, 1, -1, 1]);
function createRenderer(gl) {
  const buffers = /* @__PURE__ */ new Map();
  const arrays = [];
  const programs = [];
  const scenes = /* @__PURE__ */ new Map();
  const sky2 = createStageSky(gl);
  let environment = null;
  let lighting = null;
  let precip = null;
  function bind(target, data) {
    const existing = buffers.get(data);
    if (existing) {
      gl.bindBuffer(target, existing);
      return;
    }
    const buffer = gl.createBuffer();
    if (!buffer) throw new Error("Stage buffer allocation failed");
    buffers.set(data, buffer);
    gl.bindBuffer(target, buffer);
    gl.bufferData(target, data, gl.STATIC_DRAW);
  }
  function program(vertex, fragment) {
    const p = gl.createProgram();
    if (!p) throw new Error("Stage program allocation failed");
    programs.push(p);
    const vs = compile(gl, gl.VERTEX_SHADER, vertex);
    try {
      const fs = compile(gl, gl.FRAGMENT_SHADER, fragment);
      gl.attachShader(p, vs);
      gl.attachShader(p, fs);
      gl.deleteShader(fs);
      gl.linkProgram(p);
    } finally {
      gl.deleteShader(vs);
    }
    if (!gl.getProgramParameter(p, gl.LINK_STATUS)) {
      throw new Error(gl.getProgramInfoLog(p) ?? "Stage program link failed");
    }
    return p;
  }
  function pass(vertex, fragment, attributes, count, instances = 0, indices, moteCamera) {
    const p = program(vertex, fragment);
    const vao = gl.createVertexArray();
    if (!vao) throw new Error("Stage vertex array allocation failed");
    arrays.push(vao);
    gl.bindVertexArray(vao);
    let index = 0;
    for (const [data, widths, divisor = 0] of attributes) {
      bind(gl.ARRAY_BUFFER, data);
      const stride = widths.reduce((sum, width) => sum + width, 0) * 4;
      let offset = 0;
      for (const width of widths) {
        gl.enableVertexAttribArray(index);
        gl.vertexAttribPointer(index, width, gl.FLOAT, false, stride, offset);
        gl.vertexAttribDivisor(index, divisor);
        index++;
        offset += width * 4;
      }
    }
    if (indices) bind(gl.ELEMENT_ARRAY_BUFFER, indices);
    gl.bindVertexArray(null);
    const bakedSky = fragment.includes("vec4 sampleBakedSkyRGBA");
    const weather = stageWeatherBinder(gl, p);
    const uniform = (name) => gl.getUniformLocation(p, name);
    const res = uniform("uRes"), dpr = uniform("uDpr"), time = uniform("uTime"), win = uniform("uWin");
    const proj = uniform("uProjection");
    const sunDir = uniform("uSunDir"), sunCol = uniform("uSunCol"), moonDir = uniform("uMoonDir"), moonCol = uniform("uMoonCol");
    const keyDir = uniform("uKeyDir"), keyCol = uniform("uKeyCol"), zen = uniform("uZen"), hor = uniform("uHor");
    const glow = uniform("uGlow"), amb = uniform("uAmb"), misc = uniform("uMisc");
    const camera = uniform("uCamPos"), tilt = uniform("uTilt"), far = uniform("uZFar");
    return (frame) => {
      const tp = lighting ?? frame.tp;
      gl.useProgram(p);
      if (bakedSky) sky2.bind(p);
      if (environment) weather(environment);
      gl.uniform2f(res, frame.w, frame.h);
      gl.uniform1f(dpr, frame.dpr);
      gl.uniform1f(time, frame.time);
      gl.uniform4f(win, ...frame.win);
      gl.uniform4f(proj, ...frame.projection);
      if (!bakedSky) gl.uniform3f(sunDir, tp.sunDir[0], tp.sunDir[1], tp.sunDir[2]);
      gl.uniform3f(sunCol, tp.sunCol[0], tp.sunCol[1], tp.sunCol[2]);
      if (!bakedSky) gl.uniform3f(moonDir, tp.moonDir[0], tp.moonDir[1], tp.moonDir[2]);
      gl.uniform3f(moonCol, tp.moonCol[0], tp.moonCol[1], tp.moonCol[2]);
      gl.uniform3f(keyDir, tp.keyDir[0], tp.keyDir[1], tp.keyDir[2]);
      gl.uniform3f(keyCol, tp.keyCol[0], tp.keyCol[1], tp.keyCol[2]);
      gl.uniform3f(zen, tp.zen[0], tp.zen[1], tp.zen[2]);
      gl.uniform3f(hor, tp.hor[0], tp.hor[1], tp.hor[2]);
      gl.uniform3f(glow, tp.glow[0], tp.glow[1], tp.glow[2]);
      gl.uniform3f(amb, tp.amb[0], tp.amb[1], tp.amb[2]);
      gl.uniform4f(misc, tp.stars, tp.night, frame.timeOfDay, tp.mist);
      if (moteCamera) {
        const [x, y, rise, pitch, zFar, level = 0.02] = moteCamera;
        gl.uniform3f(camera, x, y + rise * frame.win[3], 0);
        gl.uniform1f(tilt, level + pitch * frame.win[3]);
        gl.uniform1f(far, zFar);
      }
      gl.bindVertexArray(vao);
      if (indices) gl.drawElementsInstanced(gl.TRIANGLES, indices.length, gl.UNSIGNED_SHORT, 0, instances);
      else if (instances) gl.drawArraysInstanced(gl.TRIANGLES, 0, count, instances);
      else gl.drawArrays(gl.TRIANGLES, 0, count);
    };
  }
  const base = (fragment) => pass(FS_QUAD_VERT, fragment, [[triangle, [2]]], 3);
  const billboard = (vs, fs, pos, vars, count, camera) => pass(vs, fs, [[quad, [2]], [pos, [4], 1], [vars, [4], 1]], 6, count, void 0, camera);
  const mesh2 = (vs, fs, data, widths, idx, count, ...instanceData) => pass(vs, fs, [[data, widths], ...instanceData.map((a) => [a, [4], 1])], 0, count, idx);
  function layered(background, solids, particles, cull = false, shadows) {
    return (frame) => {
      background(frame);
      gl.depthFunc(gl.LEQUAL);
      if (shadows) {
        gl.depthMask(false);
        gl.enable(gl.BLEND);
        gl.blendFunc(gl.ZERO, gl.SRC_COLOR);
        shadows(frame);
        gl.disable(gl.BLEND);
        gl.depthMask(true);
      }
      if (cull) gl.enable(gl.CULL_FACE);
      for (const draw of solids) draw(frame);
      gl.disable(gl.CULL_FACE);
      if (particles) {
        gl.depthMask(false);
        gl.enable(gl.BLEND);
        gl.blendFunc(gl.ONE, gl.ONE);
        particles(frame);
        gl.disable(gl.BLEND);
      }
    };
  }
  function build2(preset) {
    switch (preset) {
      case "ocean":
        return base(FRAG_OCEAN);
      case "cloud":
        return base(FRAG_CLOUD);
      case "meadow": {
        const d = generateMeadowInstances(), view = MEADOW_CAMERA;
        const grass = buildGrassBladeMesh(), flower = buildFlowerMesh(), cypress = buildCypressMesh();
        return layered(
          pass(MEADOW_BASE_VERT, MEADOW_BASE_FRAG, [[triangle, [2]]], 3),
          [
            mesh2(MEADOW_GRASS_VERT, MEADOW_GRASS_FRAG, grass.verts, [3], grass.idx, d.grassN, d.gPos, d.gVar),
            mesh2(MEADOW_CYPRESS_VERT, MEADOW_CYPRESS_FRAG, cypress.verts, [3], cypress.idx, d.treeN, d.tPos, d.tVar),
            mesh2(MEADOW_FLOWER_VERT, MEADOW_FLOWER_FRAG, flower.verts, [3], flower.idx, d.flowerN, d.fPos, d.fVar)
          ],
          billboard(MOTE_VERT, MOTE_FRAG, d.mPos, d.mVar, d.moteN, [0, view.eye, view.climb, view.pitch, view.far, view.tilt]),
          false,
          billboard(MEADOW_SHADOW_VERT, MEADOW_SHADOW_FRAG, d.tPos, d.tVar, d.treeN)
        );
      }
      case "city": {
        const d = generateCityInstances(), block = buildCityBlockMesh(), dome = buildCityDomeMesh();
        return layered(() => {
        }, [
          mesh2(CITY_BLDG_VERT, CITY_BLDG_FRAG, block.data, [4, 3], block.idx, d.blockN, d.pos, d.dims, d.form, d.plant, d.shade),
          mesh2(CITY_DOME_VERT, CITY_DOME_FRAG, dome.data, [4, 3], dome.idx, 1, d.domePos),
          base(CITY_BASE_FRAG)
        ], billboard(CITY_LIGHT_VERT, CITY_LIGHT_FRAG, d.lPos, d.lVar, d.lightN), true);
      }
      case "forest": {
        const d = generateForestInstances(), ground = buildFloorMesh(), bark = buildBarkMesh(), frond = buildFrondMesh();
        const screen = (vs, fs) => pass(vs, fs, [[triangle, [2]]], 3);
        const trunks = mesh2(FOREST_TRUNK_VERT, FOREST_TRUNK_FRAG, bark.verts, [2], bark.idx, d.trunkN, d.tPos, d.tVar);
        const floor = mesh2(FOREST_FLOOR_VERT, FOREST_FLOOR_FRAG, ground.verts, [2], ground.idx, 1);
        const shade = billboard(FOREST_SHADE_VERT, FOREST_SHADE_FRAG, d.tPos, d.tVar, d.trunkN);
        const beyond = screen(FOREST_BASE_VERT, FOREST_BASE_FRAG);
        const foliage = mesh2(FOREST_FROND_VERT, FOREST_FROND_FRAG, frond.verts, [2], frond.idx, d.frondN, d.fPos, d.fShape, d.fLook);
        const shafts = screen(FOREST_SHAFT_VERT, FOREST_SHAFT_FRAG);
        const motes = billboard(FOREST_MOTE_VERT, FOREST_MOTE_FRAG, d.mPos, d.mVar, d.moteN);
        return (frame) => {
          floor(frame);
          gl.depthMask(false);
          gl.enable(gl.BLEND);
          gl.blendFunc(gl.ZERO, gl.SRC_COLOR);
          shade(frame);
          gl.disable(gl.BLEND);
          gl.depthMask(true);
          gl.depthFunc(gl.LEQUAL);
          trunks(frame);
          gl.depthMask(false);
          beyond(frame);
          gl.enable(gl.BLEND);
          gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
          foliage(frame);
          gl.blendFunc(gl.ONE, gl.ONE);
          shafts(frame);
          motes(frame);
          gl.disable(gl.BLEND);
        };
      }
      case "earth": {
        const d = generateEarthOrbitInstances();
        return layered(base(EARTH_FRAG), [], billboard(EARTH_ORBIT_VERT, EARTH_ORBIT_FRAG, d.pos, d.v, d.count));
      }
    }
  }
  return {
    setPreset: sky2.setPreset,
    applyWeatherState: sky2.applyWeatherState,
    setRuntimeBlend: sky2.setRuntimeBlend,
    setAmbientPaused: sky2.setAmbientPaused,
    needsActiveCadence: sky2.needsActiveCadence,
    isTransitioning: sky2.isTransitioning,
    getProfileKey: sky2.getProfileKey,
    render(preset, frame) {
      sky2.setPreset(preset);
      environment = sky2.update(frame.time);
      lighting = environment ? stageLighting(environment) : null;
      let draw = scenes.get(preset);
      if (!draw) {
        draw = build2(preset);
        scenes.set(preset, draw);
      }
      if (environment) {
        gl.bindFramebuffer(gl.FRAMEBUFFER, null);
        gl.disable(gl.BLEND);
        gl.disable(gl.CULL_FACE);
      }
      gl.enable(gl.SCISSOR_TEST);
      gl.viewport(0, 0, frame.w, frame.h);
      gl.scissor(0, frame.y, frame.w, frame.rows);
      gl.enable(gl.DEPTH_TEST);
      gl.depthMask(true);
      gl.depthFunc(gl.ALWAYS);
      gl.clear(gl.DEPTH_BUFFER_BIT);
      draw(frame);
      if (sky2.getProfileKey() === "ground" && precipitationActive(environment)) {
        precip ??= createStagePrecip(gl);
        const elev = frame.win[3];
        let camera = [0, 1.3 + 3.7 * elev, 0];
        let lens = [0.02 + 0.12 * elev, 0.15, 90];
        if (preset === "meadow") {
          const view = MEADOW_CAMERA;
          camera = [0, view.eye + view.climb * elev, 0];
          lens = [view.tilt + view.pitch * elev, 0.15, view.far];
        } else if (preset === "city") {
          ({ camera, lens } = cityPrecipView(frame));
        } else if (preset === "forest") {
          const view = FOREST_CAMERA;
          camera = [0, view.eye + view.climb * elev, 0];
          lens = [view.tilt + view.pitch * elev, view.near, view.far];
        }
        precip.render(frame, environment, sky2.getPrecipCount(), preset !== "ocean", camera, lens);
      }
      gl.bindVertexArray(null);
      gl.depthMask(true);
      gl.disable(gl.DEPTH_TEST);
      gl.disable(gl.SCISSOR_TEST);
    },
    dispose() {
      sky2.dispose();
      precip?.dispose();
      precip = null;
      gl.useProgram(null);
      for (const vao of arrays) gl.deleteVertexArray(vao);
      for (const buffer of buffers.values()) gl.deleteBuffer(buffer);
      for (const p of programs) gl.deleteProgram(p);
      scenes.clear();
      arrays.length = programs.length = 0;
      buffers.clear();
    }
  };
}

// src/shader-pack/camera.ts
var DEG5 = Math.PI / 180;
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
    uFovY: 50 * DEG5,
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
    this.pointerYaw += (nx * yawAmplitude * DEG5 - this.pointerYaw) * blend;
    this.pointerPitch += (ny * pitchAmplitude * DEG5 - this.pointerPitch) * blend;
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
      u.uCamPitch = (this.pitchCurve?.sample(input) ?? 0) * DEG5;
      u.uFovY = 50 * DEG5;
    } else {
      const eye = gallery?.eye;
      const bob = frame.reducedMotion || frame.dragging ? 0 : Math.sin(finite2(frame.timeSeconds) * 0.42) * (gallery?.idleBobMeters ?? 0.025);
      u.uCamPos[0] = eye?.[0] ?? 0;
      u.uCamPos[1] = (eye?.[1] ?? 0) + bob;
      u.uCamPos[2] = eye?.[2] ?? 0;
      u.uCamYaw = (gallery?.yawDeg ?? 0) * DEG5 + this.pointerYaw;
      u.uCamPitch = (gallery?.pitchDeg ?? 0) * DEG5 + this.pointerPitch;
      u.uFovY = (gallery?.fovYDeg ?? 50) * DEG5;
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
    const f3 = 1 / Math.tan(u.uFovY / 2), near = 0.35, far = 2e4;
    const c = (far + near) / (near - far), d = 2 * far * near / (near - far);
    p.fill(0);
    p[0] = f3 / aspect;
    p[5] = f3;
    p[10] = c;
    p[11] = -1;
    p[14] = d;
    inv.fill(0);
    inv[0] = aspect / f3;
    inv[5] = 1 / f3;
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
function mulberry324(a) {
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
  const N2 = MAX_DROPS;
  const x = new Float32Array(N2), y = new Float32Array(N2), vx = new Float32Array(N2), vy = new Float32Array(N2);
  const r = new Float32Array(N2), wob = new Float32Array(N2), ph = new Float32Array(N2), shed = new Float32Array(N2);
  const sx = new Float32Array(N2), sy = new Float32Array(N2), sh = new Float32Array(N2);
  const state = new Uint8Array(N2);
  const moving = new Uint8Array(N2);
  const segs = new Float32Array(MAX_SEGS * 8);
  const S2 = { t: 0, acc: 0, aspect: 1.6, seed: 0, live: false, segCount: 0, lastSeg: -1e9, alive: 0, rng: Math.random, friction: (_x, _y) => 1, wet: new Float32Array(0), ww: 0, wh: 0, key: "" };
  const rng = mulberry324(0);
  S2.rng = rng.next;
  S2.friction = makeFriction(() => S2.seed | 0);
  const used = new Uint8Array(1024), keys2 = new Float64Array(1024);
  const heads = new Int32Array(1024), tails = new Int32Array(1024), next = new Int32Array(N2);
  function bucketSlot(key) {
    let slot = Math.imul(key | 0, 2654435761) >>> 22;
    while (used[slot] && keys2[slot] !== key) slot = slot + 1 & 1023;
    return slot;
  }
  let spareWet = new Float32Array(0);
  function prepare(aspect) {
    const size = (Math.ceil(Math.max(0.2, aspect) / WET_CELL) + 1) * (Math.ceil(1 / WET_CELL) + 1);
    if (S2.wet.length !== size && spareWet.length !== size) spareWet = new Float32Array(size);
  }
  function alloc() {
    for (let i = 0; i < N2; i++) if (state[i] === 0) return i;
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
    ph[i] = S2.rng() * 6.283;
    shed[i] = 0;
    sh[i] = S2.rng();
    sx[i] = px;
    sy[i] = py;
    state[i] = st;
    moving[i] = 0;
    return i;
  }
  function seg(x0, y0, x1, y1, rad) {
    if (S2.segCount >= MAX_SEGS) return;
    const o = S2.segCount++ * 8;
    segs[o] = x0;
    segs[o + 1] = y0;
    segs[o + 2] = x1;
    segs[o + 3] = y1;
    segs[o + 4] = rad * 1.05;
    segs[o + 5] = rad * 0.42;
    segs[o + 6] = (S2.t + 0.05) / TIME_NORM;
    segs[o + 7] = 0.9 / TIME_NORM;
    S2.lastSeg = S2.t;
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
    S2.live = false;
    S2.t = 0;
    S2.acc = 0;
    S2.segCount = 0;
    S2.lastSeg = -1e9;
    S2.alive = 0;
    S2.key = "";
  }
  function reset(seed, aspect, amp = 1) {
    clear();
    S2.seed = Math.floor((Number(seed) || 0) * 4294967296) >>> 0;
    rng.state = S2.seed ^ 2654435769;
    S2.aspect = Math.max(0.2, aspect);
    S2.ww = Math.ceil(S2.aspect / WET_CELL) + 1;
    S2.wh = Math.ceil(1 / WET_CELL) + 1;
    if (S2.wet.length !== S2.ww * S2.wh) {
      const old = S2.wet;
      S2.wet = spareWet.length === S2.ww * S2.wh ? spareWet : new Float32Array(S2.ww * S2.wh);
      spareWet = old;
    }
    S2.wet.fill(-1e9);
    S2.live = true;
    const count = Math.round(Math.min(200, Math.max(44, 98 * S2.aspect)) * (0.7 + 0.3 * Math.min(1, amp)));
    const rMin = 28e-4, rMax = 0.031, a = 1 / rMin, b = 1 / rMax;
    for (let k = 0; k < count; k++) {
      const u = S2.rng();
      const pr = 1 / (a - u * (a - b));
      let px = S2.rng() * S2.aspect, py = 0.03 + 0.99 * S2.rng();
      if (pr < 45e-4 && S2.rng() < 0.35) px = S2.rng() < 0.5 ? S2.rng() * 0.12 : S2.aspect - S2.rng() * 0.12;
      if (pr > 0.014) py = 0.25 + 0.8 * Math.sqrt(S2.rng());
      add(px, py, pr, 1);
    }
  }
  const wetIdx = (px, py) => {
    const cx = Math.floor(px / WET_CELL), cy = Math.floor(py / WET_CELL);
    return cx < 0 || cy < 0 || cx >= S2.ww || cy >= S2.wh ? -1 : cy * S2.ww + cx;
  };
  const filmFront = (t) => 1.06 - Math.pow(t, 1.2) * 1.3;
  function substep(lineY) {
    const h = SIM_STEP;
    S2.t += h;
    const t = S2.t, A = S2.aspect, fr = S2.friction;
    let alive = 0;
    for (let i = 0; i < N2; i++) {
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
      const f3 = fr(x[i], y[i]);
      const e = 4e-3;
      const gx = (fr(x[i] + e, y[i]) - fr(x[i] - e, y[i])) / (2 * e);
      const wi = wetIdx(x[i], y[i]);
      const wetLube = wi < 0 ? 0 : Math.exp(-(t - S2.wet[wi]) / 1.4);
      const filmLube = t < FILM_END && y[i] < filmFront(t) ? 1 - ss(0, FILM_END, t) : 0;
      const pinS = PIN * f3 * (1 - 0.45 * wetLube) * (1 - 0.6 * filmLube) * (1 - 0.75 * Math.min(1, wob[i])) / ri2;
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
      if (wi >= 0) S2.wet[wi] = t;
      shed[i] += sp2 * h;
      if (sp2 > 0.11 && ri > 75e-4 && shed[i] > ri * (3.2 + 2.8 * S2.rng())) {
        shed[i] = 0;
        const rb = ri * (0.15 + 0.15 * S2.rng());
        const back = (ri + rb) * 1.05, lat = (S2.rng() - 0.5) * ri * 0.8;
        const j = add(x[i] - vx[i] / sp2 * back + -vy[i] / sp2 * lat, y[i] - vy[i] / sp2 * back + vx[i] / sp2 * lat, rb, 2);
        if (j >= 0) r[i] = Math.cbrt(ri * ri * ri - rb * rb * rb);
      }
      if (Math.hypot(x[i] - sx[i], y[i] - sy[i]) > Math.max(0.35 * r[i], 3e-3)) flushSeg(i);
      if (y[i] < -0.06 || x[i] < -0.06 || x[i] > A + 0.06) kill(i);
    }
    used.fill(0);
    const cell = 0.07;
    for (let i = 0; i < N2; i++) {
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
    for (let i = 0; i < N2; i++) {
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
    S2.alive = alive;
  }
  function hasPending() {
    for (let i = 0; i < N2; i++) if (state[i] === 1) return true;
    return false;
  }
  function isWet() {
    if (!S2.live) return false;
    const t = S2.t;
    if (t > HARD_END) return false;
    return S2.alive > 0 || t < DRY_T[1] && t - S2.lastSeg < TRAIL_T || t < Math.max(FILM_END, HAZE_T) || t < 1.5 && hasPending();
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
        segments: segs.slice(0, S2.segCount * 8),
        wet: S2.wet.slice(),
        scalar: {
          t: S2.t,
          acc: S2.acc,
          aspect: S2.aspect,
          seed: S2.seed,
          live: S2.live,
          segCount: S2.segCount,
          lastSeg: S2.lastSeg,
          alive: S2.alive,
          ww: S2.ww,
          wh: S2.wh,
          key: S2.key
        },
        rng: rng.state
      };
    },
    restore(saved) {
      [x, y, vx, vy, r, wob, ph, shed, sx, sy, sh].forEach((a, i) => a.set(saved.arrays[i]));
      state.set(saved.state);
      moving.set(saved.moving);
      segs.set(saved.segments);
      S2.wet = saved.wet.slice();
      Object.assign(S2, saved.scalar);
      rng.state = saved.rng;
    },
    get time() {
      return S2.t;
    },
    get alive() {
      return S2.alive;
    },
    get aspect() {
      return S2.aspect;
    },
    get seedUnit() {
      return S2.seed / 4294967296;
    },
    get key() {
      return S2.key;
    },
    set key(v) {
      S2.key = v;
    },
    // Advance by dt seconds in fixed SIM_STEP substeps; lineY = waterline (G).
    step(dt, lineY) {
      if (!S2.live) return;
      S2.acc += Math.min(0.25, Math.max(0, dt));
      while (S2.acc >= SIM_STEP) {
        S2.acc -= SIM_STEP;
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
      for (let i = 0; i < N2; i++) {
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
            const a = q * 6.283 + k * (2 + q) + (sp > 0 ? 0.6 * Math.sin(S2.t * 1.7 + q * 9) : 0);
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
      return S2.segCount;
    },
    stats() {
      let moving_ = 0, pending = 0, big = 0;
      for (let i = 0; i < N2; i++) {
        if (state[i] === 2 && moving[i]) moving_++;
        if (state[i] === 1) pending++;
        if (state[i] === 2 && r[i] > 0.011) big++;
      }
      return { t: +S2.t.toFixed(3), alive: S2.alive, moving: moving_, pending, big, segs: S2.segCount, wet: isWet() };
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
  const field2 = { tex: null, fbo: null }, trail = { tex: null, fbo: null };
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
    if (field2.tex && nw === fw && nh === fh) return false;
    fw = nw;
    fh = nh;
    if (!(alloc(field2) && alloc(trail))) {
      if (!half) throw new Error("Lens water targets incomplete");
      half = false;
      if (!(alloc(field2) && alloc(trail))) throw new Error("Lens water fallback targets incomplete");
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
      textures2[0] = field2.tex;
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
      gl.bindFramebuffer(gl.FRAMEBUFFER, field2.fbo);
      gl.clearColor(0, 0, 0, 0);
      gl.clear(gl.COLOR_BUFFER_BIT);
      gl.blendEquation(gl.FUNC_ADD);
      gl.blendFunc(gl.ONE, gl.ONE);
      if (sim.time < FILM_END) {
        const f3 = programs.film;
        gl.useProgram(f3.p);
        gl.uniform2f(f3.u.uFieldRes, fw, fh);
        gl.uniform1f(f3.u.uAspect, aspect);
        gl.uniform4f(f3.u.uFilm, sim.time, sim.seedUnit ?? 0, lineY, scale);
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
      field2.tex = trail.tex = null;
      field2.fbo = trail.fbo = null;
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
      for (const t of [field2, trail]) {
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
    const f3 = path + ".watch[" + i + "]", w = v.object(raw, "lifecycle", f3);
    if (!v.identifiers.has(string(w.var))) v.bad("reference", f3 + ".var", "watch variable is not a declared identifier");
    v.optionalRange(w, "epsilon", "lifecycle", f3, 0, Number.MAX_VALUE);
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
      const f3 = path + ".inputs." + uniform;
      if (!matches(/^u[A-Z][A-Za-z0-9_]{0,31}$/, uniform) || uniform.startsWith("uWs") || uniform.startsWith("uParam_")) v.bad("passes", f3, "invalid or reserved sampler uniform");
      inputReference(v, inputs[uniform], f3);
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
            const f3 = path + "." + key + "[" + j + "]";
            if (typeof item === "string" && (key === "camera" || j === 0)) v.expression(item, f3);
            else v.bad("passes", f3, "expected a number or permitted expression");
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
  const float2 = !!gl.getExtension("EXT_color_buffer_float");
  const sim = source.manifest.passes.some((p) => p.type === "sim");
  return planTargets(source.manifest, {
    width,
    height,
    quality,
    floatColorSupported: float2,
    running,
    simBytes: sim ? (w, h) => estimateLensWaterBytes(w, h, float2 ? "RGBA16F" : "RGBA8") : void 0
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
  const retained = new Set(keep ? [...keep.values()].map((p) => p.handle) : []);
  const bound = gl.getParameter(gl.CURRENT_PROGRAM);
  for (const p of programs.values()) {
    if (!p.handle || retained.has(p.handle)) continue;
    if (p.handle === bound) gl.useProgram(null);
    gl.deleteProgram(p.handle);
    retained.add(p.handle);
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
  let targets = null, quad2 = null, sim = null;
  const meshes = /* @__PURE__ */ new Map(), textures2 = /* @__PURE__ */ new Map();
  try {
    targets = old && targetSignature(old.targets.plan) === targetSignature(plan) ? old.targets : createTargetSet(gl, plan);
    quad2 = createMeshBuffers(gl, fullscreen());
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
    return { targets, meshes, quad: quad2, textures: textures2, sim };
  } catch (error) {
    for (const mesh2 of meshes.values()) mesh2.dispose();
    quad2?.dispose();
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
  const v = out.view, p = out.proj, n = out.near, f3 = out.far;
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
  p[10] = (f3 + n) / (n - f3);
  p[11] = -1;
  p[14] = 2 * f3 * n / (n - f3);
  out.viewProj.set(c.uViewProj);
  return out;
}

// src/shader-pack/sky-host-stage.ts
function createStageSkyHost(gl) {
  const stage = createStageSky(gl), camera = createSkyCamera(), lighting = reusableLighting();
  let core = null, precip = null;
  let selected = null, environment = null, lost = false;
  const frame = {
    w: 1,
    h: 1,
    dpr: 1,
    y: 0,
    rows: 1,
    win: [0, 0, 0, 0],
    projection: [0, 0, 0, 0],
    time: 0,
    timeOfDay: 0,
    tp: lighting
  };
  const eye = [0, 0, 0], lens = [0, 0, 0];
  const binding = {
    bindSamplers: (program, firstUnit = 0, prevUnit) => core?.bindSamplers(gl, program, firstUnit, prevUnit),
    getNoiseTexture: () => core?.getPackNoiseTexture() ?? null
  };
  return {
    select(spec) {
      selected = spec;
      core = stage.selectProfile(spec?.sky ?? (spec?.precip ? { profile: "rail-compact", layers: "ground" } : null));
      if (!core) environment = null;
      if (!spec?.precip && precip) {
        if (!lost) precip.dispose();
        precip = null;
      }
    },
    update(time) {
      environment = lost ? null : stage.update(time);
      return environment;
    },
    binding: () => core && !lost ? binding : null,
    drawBackdrop(view) {
      if (selected?.sky && !lost) core?.drawSkyBackdrop(updateSkyCamera(camera, view));
    },
    drawPrecipitation(view, options) {
      if (lost || !selected?.precip || !core || !precipitationActive(view.environment)) return false;
      precip ??= createStagePrecip(gl);
      const f3 = view.frame;
      frame.w = f3.width;
      frame.h = f3.height;
      frame.dpr = f3.dpr;
      frame.y = f3.y;
      frame.rows = f3.rows;
      frame.time = f3.time;
      frame.timeOfDay = f3.timeOfDay;
      for (let i = 0; i < 4; i++) {
        frame.win[i] = view.camera.uWin[i];
        frame.projection[i] = f3.projection[i];
      }
      frame.win[2] = 0;
      for (let i = 0; i < 3; i++) {
        eye[i] = options.camera[i];
        lens[i] = options.lens[i];
      }
      updateLighting(lighting, view.environment);
      precip.render(frame, view.environment, stage.getPrecipCount(), options.depth, eye, lens);
      return true;
    },
    precipitationActive: () => !lost && !!selected?.precip && precipitationActive(environment),
    // needsActiveCadence also includes ground precipitation. Keep only its
    // transition/rebake branch here; precipitation has its own engine signal.
    busy: () => !lost && !!core && core.isTransitioning(),
    applyWeatherState: stage.applyWeatherState,
    setRuntimeBlend: stage.setRuntimeBlend,
    setAmbientPaused: stage.setAmbientPaused,
    // SkyBase listens for loss itself and lazily rebuilds at the next update.
    onContextLost() {
      lost = true;
      precip = null;
      environment = null;
    },
    onContextRestored() {
      lost = false;
    },
    dispose() {
      stage.dispose();
      if (!lost) precip?.dispose();
      precip = null;
      core = null;
      selected = null;
      environment = null;
    }
  };
}

// src/companion-stage/pack-host.ts
function createPackHost(state, fallback, changed, frameCostHook) {
  let engine = null;
  let sky2 = null;
  let source = null, committed = null;
  let queued = null;
  let pose = null, disposed = false;
  const listeners = /* @__PURE__ */ new Set();
  const frame = {
    width: 1,
    height: 1,
    dpr: 1,
    y: 0,
    rows: 0,
    time: 0,
    timeOfDay: 0,
    season: 0,
    projection: state.projection,
    fallbackLighting: state.tp,
    camera: { distancePx: 0, maxScrollPx: 0, frameHeightPx: 1, offsetPx: 0, reducedMotion: false, win: state.win }
  };
  function receive(event) {
    if (event.type === "committed") {
      if (source?.id === event.id && source.layer === event.layer && source.rev === event.rev) committed = source;
      if (!engine?.stats().quarantined) fallback(false);
    } else if (event.type === "quarantine" || event.type === "error" && !committed) fallback(true);
    changed(event);
    for (const listener of listeners) listener(event);
  }
  function load(next) {
    source = next;
    if (next === null) committed = null;
    return engine.setShaderPack(next);
  }
  return {
    frame,
    ensure(gl) {
      if (engine) return;
      sky2 = createStageSkyHost(gl);
      engine = createShaderPackEngine(gl, { slot: "companionStage", sky: sky2, frameCostHook });
      engine.subscribe(receive);
      if (queued) {
        const pending = queued;
        queued = null;
        load(pending.source).then(pending.resolve);
      }
      if (pose) engine.pose(pose);
    },
    setShaderPack(next) {
      if (disposed) return Promise.resolve(null);
      if (engine) return load(next);
      queued?.resolve({ ok: false, superseded: true });
      return new Promise((resolve) => {
        queued = { source: next, resolve };
      });
    },
    subscribe(listener) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    usesWeather: () => !!committed?.manifest.passes.some((p) => p.type === "ws-sky" || p.type === "ws-precip"),
    sky: () => sky2,
    cadence: () => engine?.cadence() ?? null,
    quarantined: () => engine?.stats().quarantined ?? false,
    stats: () => engine?.stats() ?? null,
    pack: () => committed ? { id: committed.id, layer: committed.layer, rev: committed.rev } : null,
    render() {
      frame.width = state.w;
      frame.height = state.h;
      frame.dpr = state.dpr;
      frame.y = state.y;
      frame.rows = state.rows;
      frame.time = state.time;
      frame.timeOfDay = state.timeOfDay;
      frame.projection = state.projection;
      frame.fallbackLighting = state.tp;
      return engine.render(frame);
    },
    pose(next) {
      pose = next;
      if (next) engine?.pose(next);
      else engine?.releasePose();
    },
    // The rebuild is synchronous: success emits committed (which clears the fallback); a
    // failure re-quarantines and only reports an error, so the fallback must stay.
    clearQuarantine() {
      engine?.clearQuarantine();
    },
    onContextLost() {
      engine?.onContextLost();
    },
    onContextRestored() {
      engine?.onContextRestored();
    },
    dispose() {
      disposed = true;
      queued?.resolve({ ok: false, superseded: true });
      queued = null;
      engine?.dispose();
      sky2?.dispose();
      engine = null;
      sky2 = null;
      committed = null;
      listeners.clear();
    }
  };
}

// src/shader-pack/canvas-frame-cost.ts
function normalizeFrameCost(milliseconds) {
  return Number.isFinite(milliseconds) ? Math.max(0, milliseconds) : 0;
}
function canvasFrameCost(canvas, onChange) {
  let cost = 0;
  Object.defineProperty(canvas, "__wsShaderPackFrameCost", {
    configurable: true,
    value: (milliseconds) => {
      cost = normalizeFrameCost(milliseconds);
      onChange?.(cost);
    }
  });
  return () => cost;
}

// src/companion-stage/cadence.ts
function dueSlot(slot, now, interval) {
  if (!Number.isFinite(now) || !(interval > 0) || !Number.isFinite(interval)) return null;
  if (!Number.isFinite(slot)) return now;
  if (now - slot + 0.01 < interval) return null;
  return slot + Math.max(1, Math.floor((now - slot + 0.01) / interval)) * interval;
}

// src/companion-stage-window.ts
function mount({ bay, canvas, fallback, isIdle, activity, mode: initialMode, onVisibility }, initial) {
  const doc = bay.ownerDocument;
  const win = doc.defaultView ?? (typeof window !== "undefined" ? window : null);
  const leaseRegistry = activityLeaseFor(win);
  const layoutScheduler = layoutSchedulerFor(win);
  const LEASE_OWNER = "companion-stage-window";
  const motion = matchMedia("(prefers-reduced-motion: reduce)");
  const wide = matchMedia("(min-width: 1600px)");
  const lifetime = new AbortController();
  const options = { signal: lifetime.signal };
  let preset = initial;
  let weatherPayload = null;
  let weatherDirty = true, appliedSeed;
  let captureTime = null;
  let frames = 0;
  let wakeLease = null;
  let stageLease = null;
  let syncingInternal = false;
  let wakeReadTicket = null;
  let wakeWriteTicket = null;
  let listScrollOff = null;
  let listResizeOff = null;
  let listIntersectOff = null;
  const activeFPS = () => {
    if (!pack) return renderer?.needsActiveCadence?.() ? 30 : isIdle() ? 6 : 30;
    const c = pack.cadence();
    return c?.active ? c.fps : isIdle() ? c ? c.fps : 6 : 30;
  };
  const holdsStill = () => motion.matches && !pack?.stats()?.pending && !(pack ? pack.usesWeather() && pack.sky()?.busy() : renderer?.isTransitioning?.());
  Object.defineProperty(canvas, "__wsCompanionStageStats", {
    configurable: true,
    get: () => ({
      frames,
      fpsMode: !lifetime.signal.aborted && visible && !overlayYielded && !lost && !unavailable && !pack?.quarantined() && !motion.matches ? activeFPS() : 0,
      idle: isIdle(),
      ambientPaused,
      preset,
      profileKey: renderer?.getProfileKey() ?? null,
      weatherActive: (pack ? pack.usesWeather() : skyProfileKey(preset) !== null) && weatherPayload !== null,
      width: state.w,
      height: state.h,
      pack: pack?.pack() ?? null,
      shaderPack: pack?.stats() ?? null
    })
  });
  let list = null;
  let listListeners = null;
  let intersection = null;
  let gl = null;
  let renderer = null;
  let unavailable = false;
  let lost = false;
  let frame = 0;
  let timer = 0;
  let visible = false;
  let reportedVisible = false;
  let overlayYielded = false, pendingRebind = false;
  let updating = false;
  const AMBIENT_RESUME_MS = 180;
  let ambientPaused = false, ambientTimer = 0;
  function clearAmbientTimer() {
    if (ambientTimer) clearTimeout(ambientTimer);
    ambientTimer = 0;
  }
  function setAmbientPaused(paused) {
    paused = !!paused;
    if (paused === ambientPaused) return;
    ambientPaused = paused;
    renderer?.setAmbientPaused?.(paused);
    pack?.sky()?.setAmbientPaused?.(paused);
    accountFrames();
  }
  function resetAmbientPause() {
    clearAmbientTimer();
    setAmbientPaused(false);
  }
  function pulseAmbientPause() {
    if (lifetime.signal.aborted || overlayYielded) return;
    if (!ambientPaused) setAmbientPaused(true);
    clearAmbientTimer();
    ambientTimer = window.setTimeout(() => {
      ambientTimer = 0;
      if (!lifetime.signal.aborted && !overlayYielded) setAmbientPaused(false);
      else accountFrames();
    }, AMBIENT_RESUME_MS);
    accountFrames();
  }
  function reportVisibility(next) {
    if (next === reportedVisible) return;
    reportedVisible = next;
    onVisibility?.(next);
  }
  let lastD = -1, lastElev = -1, lastScrollTop = 0;
  let lastDraw = -Infinity, slot = -Infinity, lastTimeBucket = -1, time = 0;
  let mode = toWindowMode(initialMode), fixed = isFixedWindowMode(mode);
  const scroll = { distance: 0, offset: 0, elevation: 0 };
  const state = {
    w: 1,
    h: 1,
    dpr: 1,
    y: 0,
    rows: 0,
    win: [1, 1, 0, 0],
    projection: [0, 0, 0, 0],
    time: 0,
    timeOfDay: 0,
    tp: palette(0)
  };
  const frameCostHook = canvasFrameCost(canvas);
  const pack = initial === null ? createPackHost(state, fallback, (event) => {
    if (event.type === "quarantine") {
      stop();
      cancelWakeJobs();
      visible = false;
      reportVisibility(false);
      syncLeases();
    }
    if (event.type === "committed") {
      weatherDirty = true;
      updateEnvironment();
    }
  }, frameCostHook) : null;
  Object.defineProperty(canvas, "__wsShaderPackPose", {
    configurable: true,
    value: (pose) => {
      if (!pack || lifetime.signal.aborted) return;
      captureTime = pose ? Number.isFinite(pose.time) ? pose.time : state.time : null;
      weatherDirty = true;
      pack.pose(pose);
      stop();
      refresh(true);
    }
  });
  function clipHost(current) {
    return fixed ? bay.parentElement ?? current : current;
  }
  function accountFrames() {
    stageLease?.setResources({
      raf: (frame ? 1 : 0) + (scrollFrame ? 1 : 0),
      timers: (timer ? 1 : 0) + (ambientTimer ? 1 : 0)
    });
  }
  function cancelWakeJobs() {
    wakeReadTicket?.cancel();
    wakeReadTicket = null;
    wakeWriteTicket?.cancel();
    wakeWriteTicket = null;
  }
  function syncLeases() {
    if (!wakeLease && !stageLease) return;
    syncingInternal = true;
    try {
      wakeLease?.sync("internal");
      stageLease?.sync("internal");
    } finally {
      syncingInternal = false;
    }
  }
  function stop() {
    if (frame) cancelAnimationFrame(frame);
    if (timer) clearTimeout(timer);
    if (scrollFrame) cancelAnimationFrame(scrollFrame);
    scrollFrame = 0;
    scrollWake = false;
    frame = timer = 0;
    lastDraw = slot = -Infinity;
    accountFrames();
  }
  function measureGeometry() {
    let nextVisible = false;
    let changed = false;
    if (!lifetime.signal.aborted && list && !doc.hidden && (wide.matches || doc.documentElement.classList.contains("rail-open"))) {
      const pane = bay.getBoundingClientRect(), viewport = clipHost(list).getBoundingClientRect();
      if (pane.width && pane.height && viewport.height) {
        let dpr = Math.min(devicePixelRatio || 1, 1.25);
        dpr *= Math.min(1, Math.sqrt(21e5 / (pane.width * pane.height * dpr * dpr)));
        const w = Math.max(1, Math.round(pane.width * dpr)), h = Math.max(1, Math.round(pane.height * dpr));
        const bottom = Math.min(pane.bottom, fixed ? viewport.bottom : viewport.top + list.clientHeight);
        const top = Math.max(pane.top, viewport.top);
        if (bottom > top) {
          const y = Math.max(0, Math.ceil((pane.bottom - bottom) * dpr));
          const rows = Math.min(h, Math.floor((pane.bottom - top) * dpr + 1e-3)) - y;
          nextVisible = rows > 0;
          if (nextVisible) {
            const scrollHeight = list.scrollHeight, clientHeight = list.clientHeight;
            const { offset: distance, elevation } = scrollElevation(scrollHeight, clientHeight, list.scrollTop, pane.height, fixed, scroll);
            changed = w !== state.w || h !== state.h || y !== state.y || rows !== state.rows || Math.abs(distance - lastD) > 0.05 || Math.abs(elevation - lastElev) > 1e-4;
            state.w = w;
            state.h = h;
            state.dpr = dpr;
            state.y = y;
            state.rows = rows;
            state.win[0] = pane.width;
            const scale = frameHeight(pane.width, pane.height, fixed);
            state.win[1] = scale;
            state.win[2] = distance;
            state.win[3] = elevation;
            state.projection = projection2(w / dpr, h / dpr, pane.width, scale, pack ? 0 : distance);
            if (pack) {
              const camera = pack.frame.camera;
              camera.distancePx = scroll.distance;
              camera.maxScrollPx = Math.max(0, scrollHeight - clientHeight);
              camera.frameHeightPx = state.win[1];
              camera.offsetPx = scroll.offset;
              camera.reducedMotion = motion.matches;
            }
          }
        }
      }
    }
    visible = nextVisible;
    return changed;
  }
  function measure() {
    const changed = measureGeometry();
    reportVisibility(visible);
    return changed;
  }
  function updateEnvironment() {
    const interval = motion.matches ? 6e4 : 1e3;
    const bucket = Math.floor(Date.now() / interval) * interval;
    if (bucket !== lastTimeBucket || weatherDirty) {
      const local = new Date(bucket);
      state.timeOfDay = local.getHours() + local.getMinutes() / 60 + local.getSeconds() / 3600;
      if (pack) {
        const season = weatherPayload?.season;
        pack.frame.season = season ? ["spring", "summer", "autumn", "winter"].indexOf(season) : Math.floor((local.getMonth() + 10) % 12 / 3);
      }
      if (pack || skyProfileKey(preset) === null) state.tp = palette(state.timeOfDay);
      const weather = pack ? pack.usesWeather() ? pack.sky() : null : skyProfileKey(preset) !== null ? renderer : null;
      if (weather) {
        const blend = evaluateRuntimeBlend(local, captureTime ?? time, weatherPayload);
        if (weatherDirty || appliedSeed !== blend.seed) {
          weather.applyWeatherState({ ...blend.weatherState, seed: blend.seed, archetype: blend.archetype });
          appliedSeed = blend.seed;
        }
        weather.setRuntimeBlend(blend);
      }
      weatherDirty = false;
      lastTimeBucket = bucket;
    }
  }
  function render(now) {
    if (!visible || overlayYielded || lost || unavailable || pack?.quarantined()) return;
    try {
      if (pack) {
        gl ??= canvas.getContext("webgl2", { alpha: false, antialias: true, depth: true });
        if (!gl) throw new Error("WebGL2 unavailable");
        pack.ensure(gl);
        pack.sky()?.setAmbientPaused?.(ambientPaused);
      } else if (!renderer) {
        gl ??= canvas.getContext("webgl2", { alpha: false, antialias: true, depth: true });
        if (!gl) throw new Error("WebGL2 unavailable");
        renderer = createRenderer(gl);
        renderer.setAmbientPaused?.(ambientPaused);
        lastTimeBucket = -1;
        weatherDirty = true;
        fallback(false);
      }
      if (canvas.width !== state.w) canvas.width = state.w;
      if (canvas.height !== state.h) canvas.height = state.h;
      updateEnvironment();
      if (Number.isFinite(lastDraw)) time += Math.min(200, Math.max(0, now - lastDraw)) / 1e3;
      state.time = captureTime ?? (motion.matches ? 0 : time);
      if (pack) pack.render();
      else renderer.render(preset, state);
      frames++;
      lastDraw = now;
      lastD = state.win[2];
      lastElev = state.win[3];
    } catch (error) {
      unavailable = !gl?.isContextLost();
      renderer?.dispose();
      renderer = null;
      pack?.dispose();
      if (unavailable && gl) console.warn("Companion stage rendering failed", error);
      fallback(true);
    }
  }
  function tick(now) {
    frame = 0;
    accountFrames();
    const due = dueSlot(slot, now, 1e3 / activeFPS());
    if (due !== null) {
      slot = due;
      render(now);
    }
    schedule();
  }
  function schedule() {
    if (lifetime.signal.aborted || !visible || overlayYielded || lost || unavailable || pack?.quarantined() || frame || timer) return;
    if (holdsStill()) {
      timer = window.setTimeout(() => {
        timer = 0;
        accountFrames();
        render(performance.now());
        schedule();
      }, 6e4 - Date.now() % 6e4);
    } else {
      const remaining = 1e3 / activeFPS() - (performance.now() - slot);
      if (remaining <= 0) frame = requestAnimationFrame(tick);
      else timer = window.setTimeout(() => {
        timer = 0;
        accountFrames();
        frame = requestAnimationFrame(tick);
        accountFrames();
      }, remaining);
    }
    accountFrames();
  }
  function refresh(force = false) {
    if (lifetime.signal.aborted) return;
    updating = true;
    try {
      if (overlayYielded) {
        stop();
        syncLeases();
        return;
      }
      const changed = measure();
      if (!visible) {
        stop();
        syncLeases();
        return;
      }
      syncLeases();
      if (changed || force || lastDraw === -Infinity) {
        render(performance.now());
        slot = lastDraw;
        if (unavailable || lost || pack?.quarantined()) {
          stop();
          visible = false;
          reportVisibility(false);
          syncLeases();
          return;
        }
      }
      schedule();
    } finally {
      updating = false;
    }
  }
  function scheduleWakeMeasure() {
    if (lifetime.signal.aborted || overlayYielded) return;
    if (!layoutScheduler) {
      refresh(true);
      return;
    }
    wakeReadTicket?.cancel();
    wakeReadTicket = layoutScheduler.readPhase(() => {
      wakeReadTicket = null;
      if (lifetime.signal.aborted || overlayYielded || doc.hidden || !list || lost || unavailable || pack?.quarantined()) return;
      const changed = measureGeometry();
      wakeWriteTicket?.cancel();
      wakeWriteTicket = layoutScheduler.writePhase(() => {
        wakeWriteTicket = null;
        if (lifetime.signal.aborted || overlayYielded) return;
        updating = true;
        try {
          reportVisibility(visible);
          syncLeases();
          if (!visible) {
            stop();
            return;
          }
          if (changed || lastDraw === -Infinity) {
            render(performance.now());
            slot = lastDraw;
            if (unavailable || lost || pack?.quarantined()) {
              stop();
              visible = false;
              reportVisibility(false);
              syncLeases();
              return;
            }
          }
          schedule();
        } finally {
          updating = false;
        }
      }, { owner: LEASE_OWNER, key: "wake-apply" });
    }, { owner: LEASE_OWNER, key: "wake-measure" });
  }
  const MIN_SCROLL_DRAW_MS = 14;
  let scrollFrame = 0, scrollWake = false;
  function scrollTick(now) {
    scrollFrame = 0;
    accountFrames();
    if (lifetime.signal.aborted) return;
    if (Number.isFinite(lastDraw) && now - lastDraw < MIN_SCROLL_DRAW_MS) {
      scrollFrame = requestAnimationFrame(scrollTick);
      accountFrames();
      return;
    }
    const wake = scrollWake;
    scrollWake = false;
    if (wake) stop();
    refresh(wake);
  }
  function onScroll() {
    if (lifetime.signal.aborted || overlayYielded || doc.hidden || lost || unavailable || pack?.quarantined()) return;
    if (list && list.scrollTop !== lastScrollTop) {
      lastScrollTop = list.scrollTop;
      if (isIdle()) scrollWake = true;
      activity();
      pulseAmbientPause();
    }
    if (!scrollFrame) {
      scrollFrame = requestAnimationFrame(scrollTick);
      accountFrames();
    }
  }
  const INPUT_EVENTS = ["pointermove", "pointerdown", "keydown", "wheel", "touchstart"];
  function onUserInput() {
    if (lifetime.signal.aborted || overlayYielded || doc.hidden || lost || unavailable || pack?.quarantined()) return;
    activity();
    if (visible) pulseAmbientPause();
  }
  const size = new ResizeObserver(() => refresh());
  let drawerOpen = doc.documentElement.classList.contains("rail-open");
  const railClass = new MutationObserver(() => {
    const open = doc.documentElement.classList.contains("rail-open");
    if (open === drawerOpen) return;
    drawerOpen = open;
    refresh();
  });
  if (leaseRegistry) {
    wakeLease = leaseRegistry.register({
      owner: LEASE_OWNER,
      surface: "wake",
      releaseCondition: "hidden, unbound, lost, unavailable, quarantined, or disposed",
      deferSync: true,
      cancelScheduler: true,
      isActive: () => !lifetime.signal.aborted && !!list && !overlayYielded && !lost && !unavailable && !pack?.quarantined(),
      onSuspend() {
        cancelWakeJobs();
        stop();
        resetAmbientPause();
      },
      onActive() {
        if (syncingInternal) return;
        stop();
        scheduleWakeMeasure();
      }
    });
    stageLease = leaseRegistry.register({
      owner: LEASE_OWNER,
      surface: "stage",
      releaseCondition: "hidden, inactive, lost, unavailable, quarantined, or disposed",
      deferSync: true,
      cancelScheduler: true,
      isActive: () => !lifetime.signal.aborted && visible && !overlayYielded && !lost && !unavailable && !pack?.quarantined(),
      onSuspend() {
        cancelWakeJobs();
        visible = false;
        reportVisibility(false);
        stop();
        resetAmbientPause();
      }
    });
    wakeLease.observe(size, bay);
    wakeLease.observe(railClass, doc.documentElement, { attributes: true, attributeFilter: ["class"] });
    wakeLease.addListener(wide, "change", () => refresh());
    stageLease.addListener(motion, "change", () => {
      stop();
      refresh(true);
    });
    for (const type of INPUT_EVENTS) wakeLease.addListener(doc, type, onUserInput, { capture: true, passive: true });
  } else {
    size.observe(bay);
    railClass.observe(doc.documentElement, { attributes: true, attributeFilter: ["class"] });
    doc.addEventListener("visibilitychange", () => refresh(true), options);
    wide.addEventListener("change", () => refresh(), options);
    motion.addEventListener("change", () => {
      stop();
      refresh(true);
    }, options);
    for (const type of INPUT_EVENTS) doc.addEventListener(type, onUserInput, { ...options, capture: true, passive: true });
  }
  canvas.addEventListener("webglcontextlost", (event) => {
    event.preventDefault();
    resetAmbientPause();
    lost = true;
    visible = false;
    reportVisibility(false);
    pack?.onContextLost();
    renderer?.dispose();
    renderer = null;
    stop();
    cancelWakeJobs();
    syncLeases();
    fallback(true);
  }, options);
  canvas.addEventListener("webglcontextrestored", () => {
    lost = false;
    unavailable = false;
    pack?.onContextRestored();
    if (pack && !pack.quarantined() && pack.stats()?.rev) fallback(false);
    stop();
    syncLeases();
    scheduleWakeMeasure();
  }, options);
  function bind(next) {
    if (next === list) return;
    stop();
    cancelWakeJobs();
    listScrollOff?.();
    listScrollOff = null;
    listResizeOff?.();
    listResizeOff = null;
    listIntersectOff?.();
    listIntersectOff = null;
    intersection?.disconnect();
    intersection = null;
    listListeners?.abort();
    listListeners = null;
    if (list && !wakeLease) size.unobserve(list);
    list = next;
    if (list) {
      const current = list;
      listListeners = new AbortController();
      lastScrollTop = current.scrollTop;
      if (wakeLease) {
        listScrollOff = wakeLease.addListener(current, "scroll", onScroll, { passive: true });
        listResizeOff = wakeLease.observe(size, current);
      } else {
        current.addEventListener("scroll", onScroll, { passive: true, signal: listListeners.signal });
        size.observe(current);
      }
      intersection = new IntersectionObserver(() => {
        if (list === current) refresh();
      }, { root: clipHost(current) });
      if (wakeLease) listIntersectOff = wakeLease.observe(intersection, bay);
      else intersection.observe(bay);
    }
    syncLeases();
    refresh(true);
  }
  function setOptions(options2) {
    if (lifetime.signal.aborted || options2.mode === void 0) return;
    const next = toWindowMode(options2.mode);
    if (next === mode) return;
    const crossed = isFixedWindowMode(next) !== fixed;
    mode = next;
    fixed = isFixedWindowMode(next);
    if (overlayYielded) {
      if (crossed && list) pendingRebind = true;
      return;
    }
    if (crossed && list) {
      const current = list;
      bind(null);
      bind(current);
    } else refresh(true);
  }
  return {
    bind,
    refresh,
    setOptions,
    isVisible: () => visible,
    setShaderPack(source) {
      if (!pack || lifetime.signal.aborted) return Promise.resolve(null);
      const outcome = pack.setShaderPack(source);
      stop();
      refresh(true);
      return outcome;
    },
    onShaderPackEvent(listener) {
      return pack?.subscribe(listener) ?? (() => {
      });
    },
    clearQuarantine() {
      if (!pack || lifetime.signal.aborted) return;
      pack.clearQuarantine();
      syncLeases();
      refresh(true);
    },
    wake() {
      if (!visible || overlayYielded || motion.matches || lost || unavailable) return;
      pulseAmbientPause();
      stop();
      refresh(true);
    },
    applyWeatherState(payload) {
      if (lifetime.signal.aborted) return;
      weatherPayload = payload === null ? null : { ...payload };
      weatherDirty = true;
      stop();
      if (updating) return;
      refresh(true);
    },
    setPreset(next) {
      if (lifetime.signal.aborted || pack || next === preset) return;
      preset = next;
      weatherDirty = true;
      lastTimeBucket = -1;
      stop();
      if (overlayYielded) return;
      renderer?.setPreset(next);
      refresh(true);
    },
    setOverlayYield(next) {
      next = !!next;
      if (lifetime.signal.aborted || next === overlayYielded) return;
      overlayYielded = next;
      if (overlayYielded) {
        resetAmbientPause();
        stop();
        cancelWakeJobs();
        visible = false;
        reportVisibility(false);
        syncLeases();
      } else {
        syncLeases();
        if (pendingRebind && list) {
          pendingRebind = false;
          const current = list;
          bind(null);
          bind(current);
        } else refresh(true);
      }
    },
    dispose() {
      visible = false;
      reportVisibility(false);
      resetAmbientPause();
      stop();
      cancelWakeJobs();
      lifetime.abort();
      wakeLease?.dispose("dispose");
      stageLease?.dispose("dispose");
      layoutScheduler?.cancelOwner(LEASE_OWNER);
      listListeners?.abort();
      intersection?.disconnect();
      size.disconnect();
      railClass.disconnect();
      renderer?.dispose();
      pack?.dispose();
      gl?.getExtension("WEBGL_lose_context")?.loseContext();
    }
  };
}
export {
  mount
};
