// Generated from TypeScript sources. DO NOT EDIT.
var __defProp = Object.defineProperty;
var __getOwnPropNames = Object.getOwnPropertyNames;
var __esm = (fn, res, err) => function __init() {
  if (err) throw err[0];
  try {
    return fn && (res = (0, fn[__getOwnPropNames(fn)[0]])(fn = 0)), res;
  } catch (e) {
    throw err = [e], e;
  }
};
var __export = (target, all) => {
  for (var name in all)
    __defProp(target, name, { get: all[name], enumerable: true });
};

// worker-source:src/scenery/scenery-worker-main.ts
var scenery_worker_main_default;
var init_scenery_worker_main = __esm({
  "worker-source:src/scenery/scenery-worker-main.ts"() {
    scenery_worker_main_default = '"use strict";\n(() => {\n  // src/shader-pack/canvas-frame-cost.ts\n  function normalizeFrameCost(milliseconds) {\n    return Number.isFinite(milliseconds) ? Math.max(0, milliseconds) : 0;\n  }\n\n  // src/scenery/init-tasks.ts\n  var InitCancelled = class extends Error {\n    constructor() {\n      super("Scenery initialization cancelled");\n    }\n  };\n  function yieldInitTask() {\n    return new Promise((resolve) => {\n      if (typeof MessageChannel === "undefined") {\n        setTimeout(resolve, 0);\n        return;\n      }\n      const channel = new MessageChannel();\n      channel.port1.onmessage = () => {\n        channel.port1.close();\n        channel.port2.close();\n        resolve();\n      };\n      channel.port2.postMessage(null);\n    });\n  }\n  function advance(steps, tasks) {\n    const start = performance.now();\n    const result = steps.next();\n    tasks.onStage?.({ name: result.done ? "initialization finalize" : result.value, ms: performance.now() - start });\n    return result;\n  }\n  function runInitSync(steps, tasks = {}) {\n    try {\n      for (; ; ) {\n        if (tasks.cancelled?.()) throw new InitCancelled();\n        const result = advance(steps, tasks);\n        if (result.done) return result.value;\n      }\n    } finally {\n      steps.return(void 0);\n    }\n  }\n  async function runInitAsync(steps, tasks = {}) {\n    try {\n      for (; ; ) {\n        await (tasks.yieldTask ?? yieldInitTask)();\n        if (tasks.cancelled?.()) throw new InitCancelled();\n        const resumed = tasks.waitUntilResumed?.();\n        if (resumed) {\n          await resumed;\n          if (tasks.cancelled?.()) throw new InitCancelled();\n          continue;\n        }\n        const result = advance(steps, tasks);\n        if (result.done) return result.value;\n      }\n    } finally {\n      steps.return(void 0);\n    }\n  }\n  function trackInitResources(context) {\n    const deletes = /* @__PURE__ */ new Map();\n    const pairs = {\n      createBuffer: "deleteBuffer",\n      createVertexArray: "deleteVertexArray",\n      createTexture: "deleteTexture",\n      createFramebuffer: "deleteFramebuffer",\n      createProgram: "deleteProgram",\n      createShader: "deleteShader"\n    };\n    const methods = /* @__PURE__ */ new Map();\n    const gl = new Proxy(context, {\n      get(target, key) {\n        const value = Reflect.get(target, key, target);\n        if (typeof value !== "function") return value;\n        if (!methods.has(key)) methods.set(key, (...args) => {\n          const result = Reflect.apply(value, target, args);\n          const remove = pairs[String(key)];\n          if (remove && result) deletes.set(result, () => Reflect.apply(Reflect.get(target, remove), target, [result]));\n          if (String(key).startsWith("delete") && args[0]) deletes.delete(args[0]);\n          return result;\n        });\n        return methods.get(key);\n      }\n    });\n    return {\n      gl,\n      release() {\n        deletes.clear();\n      },\n      dispose() {\n        for (const remove of [...deletes.values()].reverse()) remove();\n        deletes.clear();\n      }\n    };\n  }\n\n  // src/scenery/math-utils.ts\n  var DEG = Math.PI / 180;\n  var TAU = Math.PI * 2;\n  var clamp = (x, lo, hi) => x < lo ? lo : x > hi ? hi : x;\n  function dampAngle(current, target, dt) {\n    const next = current + (target - current) * (1 - Math.exp(-5 * clamp(finite(dt, 0), 0, 0.1)));\n    return Math.abs(target - next) < 1e-5 ? target : next;\n  }\n  var lerp = (a, b, t) => a + (b - a) * t;\n  var mod = (x, m) => (x % m + m) % m;\n  var finite = (x, fb) => Number.isFinite(x) ? x : fb;\n  function smoothstep(e0, e1, x) {\n    const t = clamp((x - e0) / (e1 - e0), 0, 1);\n    return t * t * (3 - 2 * t);\n  }\n  function smax(a, b, k) {\n    const h = clamp(0.5 + 0.5 * (a - b) / k, 0, 1);\n    return lerp(b, a, h) + k * h * (1 - h);\n  }\n  function normalize3(v) {\n    const l = Math.hypot(v[0], v[1], v[2]) || 1;\n    return [v[0] / l, v[1] / l, v[2] / l];\n  }\n  function cross3(a, b) {\n    return [\n      a[1] * b[2] - a[2] * b[1],\n      a[2] * b[0] - a[0] * b[2],\n      a[0] * b[1] - a[1] * b[0]\n    ];\n  }\n  function dot3(a, b) {\n    return a[0] * b[0] + a[1] * b[1] + a[2] * b[2];\n  }\n  function sub3(a, b) {\n    return [a[0] - b[0], a[1] - b[1], a[2] - b[2]];\n  }\n  function mat4Perspective(fovYRad, aspect, near, far) {\n    const f = 1 / Math.tan(fovYRad * 0.5);\n    const nf = 1 / (near - far);\n    const out = new Float32Array(16);\n    out[0] = f / Math.max(aspect, 1e-4);\n    out[5] = f;\n    out[10] = (far + near) * nf;\n    out[11] = -1;\n    out[14] = 2 * far * near * nf;\n    return out;\n  }\n  function mat4LookAt(eye, target, worldUp = [0, 1, 0]) {\n    const f = normalize3(sub3(target, eye));\n    const r = normalize3(cross3(f, worldUp));\n    const u = cross3(r, f);\n    const out = new Float32Array(16);\n    out[0] = r[0];\n    out[4] = r[1];\n    out[8] = r[2];\n    out[12] = -dot3(r, eye);\n    out[1] = u[0];\n    out[5] = u[1];\n    out[9] = u[2];\n    out[13] = -dot3(u, eye);\n    out[2] = -f[0];\n    out[6] = -f[1];\n    out[10] = -f[2];\n    out[14] = dot3(f, eye);\n    out[15] = 1;\n    return { mat: out, forward: f, right: r, up: u };\n  }\n  function mat4Multiply(a, b) {\n    const out = new Float32Array(16);\n    for (let col = 0; col < 4; col++) {\n      const c = col * 4;\n      const b0 = b[c], b1 = b[c + 1], b2 = b[c + 2], b3 = b[c + 3];\n      out[c] = a[0] * b0 + a[4] * b1 + a[8] * b2 + a[12] * b3;\n      out[c + 1] = a[1] * b0 + a[5] * b1 + a[9] * b2 + a[13] * b3;\n      out[c + 2] = a[2] * b0 + a[6] * b1 + a[10] * b2 + a[14] * b3;\n      out[c + 3] = a[3] * b0 + a[7] * b1 + a[11] * b2 + a[15] * b3;\n    }\n    return out;\n  }\n  function buildCamera({ eye, yaw = 0, pitch = 0, fovYDeg = 50, width = 1280, height = 720, near = 0.35, far = 2e4 }) {\n    const aspect = width / Math.max(1, height);\n    const fovY = fovYDeg * DEG;\n    const cp = Math.cos(pitch), sp = Math.sin(pitch);\n    const sy = Math.sin(yaw), cy = Math.cos(yaw);\n    const forward = [sy * cp, sp, -cy * cp];\n    const target = [eye[0] + forward[0], eye[1] + forward[1], eye[2] + forward[2]];\n    const proj = mat4Perspective(fovY, aspect, near, far);\n    const look = mat4LookAt(eye, target);\n    const viewProj = mat4Multiply(proj, look.mat);\n    const tanHalfY = Math.tan(fovY * 0.5);\n    const tanHalfX = tanHalfY * aspect;\n    return {\n      eye: [eye[0], eye[1], eye[2]],\n      forward: look.forward,\n      right: look.right,\n      up: look.up,\n      yaw,\n      pitch,\n      fovY,\n      aspect,\n      near,\n      far,\n      tanHalfY,\n      tanHalfX,\n      width,\n      height,\n      proj,\n      view: look.mat,\n      viewProj\n    };\n  }\n  function mulberry32(seed) {\n    let a = seed >>> 0;\n    return () => {\n      a |= 0;\n      a = a + 1831565813 | 0;\n      let t = Math.imul(a ^ a >>> 15, 1 | a);\n      t = t + Math.imul(t ^ t >>> 7, 61 | t) ^ t;\n      return ((t ^ t >>> 14) >>> 0) / 4294967296;\n    };\n  }\n  function createNoise2D(seed) {\n    const s = seed * 1664525 + 1013904223 >>> 0;\n    function hash(ix, iz) {\n      let h = Math.imul(ix | 0, 374761393) + Math.imul(iz | 0, 668265263) + s | 0;\n      h = Math.imul(h ^ h >>> 13, 1274126177);\n      return ((h ^ h >>> 16) >>> 0) / 4294967296;\n    }\n    return function noise2(x, z) {\n      const ix = Math.floor(x), iz = Math.floor(z);\n      const fx = x - ix, fz = z - iz;\n      const ux = fx * fx * (3 - 2 * fx);\n      const uz = fz * fz * (3 - 2 * fz);\n      const a = hash(ix, iz);\n      const b = hash(ix + 1, iz);\n      const c = hash(ix, iz + 1);\n      const d = hash(ix + 1, iz + 1);\n      return a + (b - a) * ux + (c - a + (a - b - c + d) * ux) * uz;\n    };\n  }\n  function fbm2D(noise, x, z, octaves = 4) {\n    let sum = 0, amp = 0.5, freq = 1, norm = 0;\n    for (let i = 0; i < octaves; i++) {\n      sum += amp * (noise(x * freq, z * freq) * 2 - 1);\n      norm += amp;\n      amp *= 0.5;\n      freq *= 2.03;\n    }\n    return sum / norm;\n  }\n  function ridged2D(noise, x, z, octaves = 5) {\n    let sum = 0, amp = 0.5, freq = 1, weight = 1, norm = 0;\n    for (let i = 0; i < octaves; i++) {\n      let n = 1 - Math.abs(noise(x * freq, z * freq) * 2 - 1);\n      n = n * n * weight;\n      weight = clamp(n * 1.85, 0, 1);\n      sum += n * amp;\n      norm += amp;\n      amp *= 0.5;\n      freq *= 2.07;\n    }\n    return sum / norm;\n  }\n  function compileProgram(gl, vsSrc, fsSrc, label) {\n    return runInitSync(compileProgramSteps(gl, vsSrc, fsSrc, label));\n  }\n  function* compileProgramSteps(gl, vsSrc, fsSrc, label, parallel) {\n    const program = gl.createProgram();\n    const shaders = [];\n    let complete = false;\n    try {\n      for (const [type, src] of [[gl.VERTEX_SHADER, vsSrc], [gl.FRAGMENT_SHADER, fsSrc]]) {\n        const sh = gl.createShader(type);\n        shaders.push(sh);\n        gl.shaderSource(sh, src);\n        gl.compileShader(sh);\n        gl.attachShader(program, sh);\n      }\n      gl.linkProgram(program);\n      yield label + " compile";\n      if (parallel) {\n        while (!gl.getProgramParameter(program, parallel.COMPLETION_STATUS_KHR)) yield label + " wait";\n      }\n      for (const sh of shaders) {\n        if (!gl.getShaderParameter(sh, gl.COMPILE_STATUS) && !gl.isContextLost()) {\n          throw new Error(label + " compile error: " + gl.getShaderInfoLog(sh));\n        }\n      }\n      if (!gl.getProgramParameter(program, gl.LINK_STATUS) && !gl.isContextLost()) {\n        throw new Error(label + " link error: " + gl.getProgramInfoLog(program));\n      }\n      const u = {};\n      const count = gl.getProgramParameter(program, gl.ACTIVE_UNIFORMS) || 0;\n      for (let i = 0; i < count; i++) {\n        const info = gl.getActiveUniform(program, i);\n        if (!info) continue;\n        const name = info.name.replace(/\\[0\\]$/, "");\n        u[name] = gl.getUniformLocation(program, name);\n      }\n      yield label + " uniforms";\n      complete = true;\n      return { program, u };\n    } finally {\n      if (!complete) gl.deleteProgram(program);\n      for (const sh of shaders) gl.deleteShader(sh);\n    }\n  }\n\n  // src/scenery/sky-shaders-air.ts\n  var medium = `#version 300 es\nprecision highp float;\nprecision highp sampler2D;\nuniform vec3 uAir; // aerosol loading, overcast, night adaptation\nout vec4 outColor;\nconst float earth = 6360.0;\nconst float roof = 100.0;\nconst vec3 rayleigh = vec3(0.005802, 0.013558, 0.0331);\nconst vec3 ozone = vec3(0.00065, 0.001881, 0.000085);\n\nvec3 airAt(float h, out vec3 r, out float m) {\n  r = rayleigh * exp(-h / 8.0);\n  m = 0.003996 * uAir.x * exp(-h / 1.2);\n  return r + m * 1.11 + ozone * max(0.0, 1.0 - abs(h - 25.0) / 15.0);\n}\nfloat pathEnd(float h, float y) {\n  float b = (earth + h) * y;\n  float ground = b*b - h * (2.0*earth + h);\n  if (y < 0.0 && ground >= 0.0) return -b - sqrt(ground);\n  return sqrt(b*b + (roof-h)*(2.0*earth + h + roof)) - b;\n}\nfloat altitude(float h, float y, float t) {\n  float r = earth + h;\n  return max(0.0, sqrt(r*r + t*(2.0*r*y + t)) - earth);\n}\nvec2 airCoord(float h, float y) {\n  return vec2(sqrt(clamp((y+0.2)/1.2,0.0,1.0)), sqrt(h/roof));\n}\nfloat solarCos(float x) { return 1.2*x*x - 0.2; }\n`;\n  var TRANSMITTANCE_FRAGMENT = medium + `\nvoid main() {\n  vec2 uv = gl_FragCoord.xy / vec2(128,48);\n  float h = roof * uv.y*uv.y, y = solarCos(uv.x);\n  float end = pathEnd(h,y);\n  vec3 tau = vec3(0.0);\n  for (int i=0; i<40; ++i) {\n    vec3 r; float m;\n    tau += airAt(altitude(h,y,end*(float(i)+0.5)/40.0), r, m);\n  }\n  float lit = step(roof-0.1, altitude(h,y,end));\n  outColor = vec4(lit * exp(-tau * (end/40.0)), 1.0);\n}`;\n  var MULTIPLE_FRAGMENT = medium + `\nuniform sampler2D uTrans;\nvoid main() {\n  vec2 uv = gl_FragCoord.xy / vec2(32,16);\n  float h = roof*uv.y*uv.y, sunY = solarCos(uv.x);\n  vec3 source = vec3(0.0), feedback = vec3(0.0);\n  for (int j=0; j<12; ++j) {\n    float y = (float(j)+0.5)/6.0 - 1.0;\n    float mu = sunY*y + sqrt((1.0-y*y)*(1.0-sunY*sunY))*cos(float(j)*2.399963);\n    float ds = pathEnd(h,y)/16.0;\n    vec3 T = vec3(1.0);\n    for (int i=0; i<16; ++i) {\n      float t = ds*(float(i)+0.5);\n      float a = altitude(h,y,t);\n      vec3 r; float m;\n      vec3 k = airAt(a,r,m), tr = exp(-k*ds);\n      vec3 scatter = T * (r+m) * (1.0-tr) / max(k, vec3(1e-8));\n      float localSun = ((earth+h)*sunY + mu*t)/(earth+a);\n      source += scatter * textureLod(uTrans,airCoord(a,localSun),0.0).rgb;\n      feedback += scatter;\n      T *= tr;\n    }\n    if (altitude(h,y,16.0*ds) < 0.1)\n      source += T * 0.22 * max(sunY,0.0) * textureLod(uTrans,airCoord(0.0,sunY),0.0).rgb;\n  }\n  outColor = vec4(source / max(vec3(0.1),12.0-feedback),1.0);\n}`;\n  var VIEW_FRAGMENT = medium + `\nuniform sampler2D uTrans;\nuniform sampler2D uMulti;\nuniform float uSunY;\nuniform float uEncoded;\nvoid main() {\n  vec2 p = gl_FragCoord.xy - 0.5;\n  float x = p.x/191.0;\n  float night = smoothstep(0.08,1.0,uAir.z);\n  float twilight = 1.0 - smoothstep(0.12,0.48,uSunY);\n  // The presets keep a positive key elevation for terrain, even at night.\n  // Continue the atmospheric solar path through civil twilight.\n  float ySun = uSunY - twilight * (0.121 + 0.035*smoothstep(0.14,0.21,uSunY)) - night * (uSunY + 0.16);\n  if (p.y > 126.5) {\n    vec3 direct = textureLod(uTrans,airCoord(x*12.0,ySun),0.0).rgb;\n    outColor = vec4(mix(direct,vec3(0.023,0.036,0.068),night),1.0);\n    return;\n  }\n  bool aerial = p.y >= 96.0;\n  float v = aerial ? (p.y-96.0)/30.0 : p.y/95.0;\n  float y = v*v;\n  float mu = y*ySun + sqrt(max(0.0,(1.0-y*y)*(1.0-ySun*ySun))) * (2.0*x-1.0);\n  float pr = 0.75*(1.0+mu*mu);\n  float pm = 0.3916 / pow(max(0.001,1.6084-1.56*mu),1.5);\n  float end = aerial ? 48.0*x : pathEnd(0.0,y);\n  vec3 T = vec3(1.0), L = vec3(0.0);\n  for (int i=0;i<36;++i) {\n    float f = float(i)/36.0;\n    float ds = end*(2.0*f+1.0/36.0)/36.0;\n    float t = end*f*f + 0.5*ds;\n    float h = altitude(0.0,y,t);\n    vec3 r; float m;\n    vec3 k = airAt(h,r,m);\n    vec3 tr = exp(-ds*k);\n    if (!aerial) {\n      vec2 uv = airCoord(h,(earth*ySun + t*mu)/(earth+h));\n      vec3 single = textureLod(uTrans,uv,0.0).rgb * (pr*r + pm*m);\n      vec3 higher = textureLod(uMulti,uv,0.0).rgb * (r+m);\n      L += T * (single + higher) * (1.0-tr) / max(k,vec3(1e-8));\n    }\n    T *= tr;\n  }\n  if (aerial) { outColor = vec4(T,1.0); return; }\n  L *= vec3(1.14,1.43,1.86);\n  L *= mix(vec3(1.0),vec3(1.32,0.94,0.94),twilight);\n  L += (1.0-T) * vec3(0.018,0.035,0.095) * night;\n  L = mix(L,vec3(dot(L,vec3(0.23,0.68,0.09)))*vec3(0.82,0.91,1.04),uAir.y*0.92);\n  L *= 1.0 - uAir.y*0.36;\n  outColor = vec4(uEncoded > 0.5 ? sqrt(L/8.0) : L,1.0);\n}`;\n  var AIR_LOOKUP = `\nvec3 skyRadiance(sampler2D atlas, vec3 d, vec3 sun, float encoded) {\n  float az = dot(d.xz,sun.xz) * inversesqrt(max(1e-10,dot(d.xz,d.xz)*dot(sun.xz,sun.xz)));\n  vec2 p = vec2(95.5*(1.0+clamp(az,-1.0,1.0)),95.0*sqrt(max(0.0,d.y)));\n  vec3 L = textureLod(atlas,(p+0.5)/vec2(192,128),0.0).rgb;\n  return encoded > 0.5 ? L*L*8.0 : L;\n}\nvec3 directLight(sampler2D atlas, float km) {\n  return textureLod(atlas,vec2((0.5+191.0*clamp(km/12.0,0.0,1.0))/192.0,127.5/128.0),0.0).rgb;\n}\n`;\n\n  // src/scenery/sky-shaders-contract.ts\n  var SHADOW_TEX_SIZE = 256;\n  var SHADOW_EXTENT_M = 4e3;\n  var LAYER_COUNT = 4;\n  var MAX_HEROES = 8;\n  var MAX_LOBES = 64;\n  var NOISE_SIZE = 64;\n  var DEG2 = Math.PI / 180;\n  var LAYERS = [\n    { name: "cirrus", w: 1024, h: 256, periodDeg: 360, el: [0, Math.PI / 2], sweep: 0.14, phaseGain: 0.45, texelRad: 61e-4 },\n    { name: "hero", w: 2048, h: 512, periodDeg: 360, el: [-0.035, 1.14], sweep: 0.32, phaseGain: 1, texelRad: 31e-4 },\n    { name: "bank", w: 2048, h: 512, periodDeg: 360, el: [-0.03, 0.82], sweep: 0.72, phaseGain: 1, texelRad: 31e-4 },\n    { name: "near", w: 2048, h: 512, periodDeg: 360, el: [-0.03, Math.PI / 2], sweep: 1.22, phaseGain: 0.5, texelRad: 31e-4 }\n  ];\n  for (const L of LAYERS) L.period = L.periodDeg * DEG2;\n  var glf = (x) => {\n    const v = Number(x);\n    return Number.isInteger(v) ? v.toFixed(1) : String(Number(v.toFixed(7)));\n  };\n  var vec4Of = (pick) => `vec4(${LAYERS.map(pick).map(glf).join(", ")})`;\n  var SKY_BASE_GLSL = `\n// ---- sky-base.js: ground-agnostic layered cloud sky, shadows, haze & style grade ----\nprecision highp float;\nprecision highp sampler2D;\n\nuniform sampler2D uCloudLayer0;   // far cirrus\nuniform sampler2D uCloudLayer1;   // hero cumulonimbus\nuniform sampler2D uCloudLayer2;   // sky view and aerial perspective atlas\nuniform sampler2D uCloudLayer3;   // unified volumetric clouds\nuniform sampler2D uCloudShadowMap;\nuniform sampler2D uCloudPrev0;\nuniform sampler2D uCloudPrev1;\nuniform sampler2D uCloudPrev3;\nuniform sampler2D uCloudShadowPrev;\nuniform vec4 uCloudFade;\n\nuniform vec4 uLayerShift;         // per-layer u offset (frame-rate UV sweep)\nuniform vec3 uMoonDir;\nuniform vec3 uMoonColor;\nuniform vec3 uSunDir;             // normalized sun direction (+Y up, -Z forward)\nuniform vec4 uWindVec;            // xy: world XZ wind velocity (m/s), z: speed (m/s), w: sim time (s)\nuniform vec4 uGroundFog;          // rgb: linear fog/haze color, w: base aerial density\nuniform vec4 uSkyTint;            // rgb: sky ambient tint, w: exposure\nuniform float uHaze;              // atmospheric haze multiplier (0.2..2.2, default 1.0)\nuniform vec3 uStyleWeights;       // x: realistic, y: dramatic, z: painterly (sum = 1)\nuniform float uCloudsEnabled;     // 1.0 active, 0.0 hidden\nuniform float uCloudDeckEnabled;  // 1.0 ground low-cloud deck active, 0.0 cirrus-only above-cloud-sea\n\nuniform vec3 uCloudZenith;\nuniform vec3 uCloudMid;\nuniform vec3 uCloudHorizon;\nuniform vec3 uCloudHaze;\nuniform vec3 uCloudSunColor;\nuniform vec3 uCloudAmbTop;\nuniform vec3 uCloudAmbBottom;\nuniform vec3 uCloudBounce;\nuniform vec3 uCloudSunGlow;\nuniform vec4 uCloudLook;          // silver lining, sun shafts, horizon mist, sun disk\nuniform vec4 uWeatherEnv;         // x: wetness, y: snowCover, z: rainIntensity, w: lightning\nuniform vec4 uAtmosphereExt;      // x: fogBoost, y: overcast, z: nightFactor, w: precipType (0 dry, 1 rain, 2 snow)\nuniform vec4 uSeasonTint;         // rgb: seasonal meadow tint, w: seasonId (0 spring, 1 summer, 2 autumn, 3 winter)\nuniform vec4 uCloudMacro;         // x: coverage (0..1), y: archetype deckBoost (0..1), z: seedPhaseX, w: seedPhaseZ\n\nconst vec4 CLOUD_LAYER_PERIOD = ${vec4Of((L) => L.period)};\nconst vec4 CLOUD_LAYER_EL0 = ${vec4Of((L) => L.el[0])};\nconst vec4 CLOUD_LAYER_EL1 = ${vec4Of((L) => L.el[1])};\nconst vec4 CLOUD_LAYER_PHASE = ${vec4Of((L) => L.phaseGain)};\nconst vec3 SKY_LUMA = vec3(0.2126, 0.7152, 0.0722);\n\nuniform vec4 uPreviousShift;\nuniform vec4 uEncodedBanks; // cirrus, hero, sky view, near\nuniform vec4 uShadowRotation[4]; // cos, sin, projected offset in UV\nuniform float uShadowScale;\n${AIR_LOOKUP}\n\nfloat skyHash(vec3 p) {\n  p = fract(p*vec3(0.1031,0.11369,0.13787));\n  p += dot(p,p.yzx+19.19);\n  return fract((p.x+p.y)*p.z);\n}\nfloat starDust(vec3 v) {\n  vec3 cell = floor(v);\n  vec3 f = fract(v);\n  f = f*f*(3.0-2.0*f);\n  vec2 s = vec2(0.0);\n  for (int i=0; i<2; ++i) {\n    vec3 p = cell+vec3(0,0,i);\n    s[i] = mix(mix(skyHash(p),skyHash(p+vec3(1,0,0)),f.x),\n               mix(skyHash(p+vec3(0,1,0)),skyHash(p+vec3(1,1,0)),f.x),f.y);\n  }\n  return mix(s.x,s.y,f.z);\n}\n\nvec3 nightSky(vec3 d) {\n  // Integer longitude period so the star field also closes at the rear.\n  vec2 grid = vec2(atan(d.x,-d.z)*96.766205 + 304.0,asin(clamp(d.y,0.0,1.0))*97.0);\n  vec2 cell = floor(grid);\n  cell.x = mod(cell.x,608.0);\n  float h = skyHash(vec3(cell,0));\n  vec3 stars = vec3(0.0);\n  if (h > 0.924) {\n    vec2 jitter = vec2(skyHash(vec3(cell,1)),skyHash(vec3(cell,2)));\n    vec2 q = fract(grid)-0.15-0.7*jitter;\n    float r2 = dot(q,q);\n    float power = pow((h-0.924)/0.076,4.0);\n    stars = mix(vec3(0.69,0.84,1.0),vec3(1.0,0.85,0.68),jitter.x)\n      * (0.025+power) * (exp(-460.0*r2)+0.035*exp(-62.0*r2));\n  }\n  float dust = 0.53*starDust(d*9.0)+0.31*starDust(d*29.0)+0.16*starDust(d*101.0);\n  float b = dot(d,normalize(vec3(0.72,0.64,0.23)))+0.10*(dust-0.5);\n  float band = exp(-45.0*b*b)*(0.3+dust*dust)-0.20*exp(-540.0*b*b);\n  return (stars+vec3(0.012,0.015,0.026)*band)*smoothstep(0.04,0.29,d.y);\n}\n\nvec3 cloudSkyGradient(vec3 d, float mu) {\n  vec3 L = skyRadiance(uCloudLayer2,d,uSunDir,uEncodedBanks.z);\n  float night = smoothstep(0.08,1.0,uAtmosphereExt.z);\n  float clear = (1.0-uAtmosphereExt.y)*exp(-2.4*uAtmosphereExt.x);\n  float disk = 1.0-smoothstep(0.0039,0.0055,length(d-uSunDir));\n  L += directLight(uCloudLayer2,0.0)*clear*(1.0-night)\n     * (disk*uCloudLook.w+0.45*exp(1800.0*(mu-1.0)));\n  if (uAtmosphereExt.z > 0.05 && d.y > 0.0) {\n    float moonAng = length(d-uMoonDir);\n    float disc = 1.0-smoothstep(0.0058,0.0074,moonAng);\n    L += uMoonColor*clear*(disc*6.0+0.25*exp(-155.0*moonAng*moonAng));\n    if (night > 0.05) L += nightSky(d)*night*clear;\n  }\n  return L;\n}\n\nvec4 decodeCloud(vec4 s, int i) {\n  if (uEncodedBanks[i] > 0.5) s.rgb = 16.0*s.rgb*s.rgb;\n  return s;\n}\n// Both UVs are measured relative to the same canonical ray. Decode\n// before mixing so even the byte fallback crossfades in linear light.\nvec4 cloudLayerFetch(int i, vec2 uv) {\n  if (i == 2) return vec4(0,0,0,1);\n  float f = i == 0 ? uCloudFade.x : (i == 1 ? uCloudFade.y : uCloudFade.z);\n  vec2 b = uv + vec2(uLayerShift[i],0.0);\n  vec4 current = i == 0 ? textureLod(uCloudLayer0,b,0.0) :\n    (i == 1 ? textureLod(uCloudLayer1,b,0.0) : textureLod(uCloudLayer3,b,0.0));\n  current = decodeCloud(current,i);\n  if (f >= 1.0) return current;\n  vec2 a = uv + vec2(uPreviousShift[i],0.0);\n  vec4 previous = i == 0 ? textureLod(uCloudPrev0,a,0.0) :\n    (i == 1 ? textureLod(uCloudPrev1,a,0.0) : textureLod(uCloudPrev3,a,0.0));\n  previous = decodeCloud(previous,i);\n  return mix(previous, current, f);\n}\nvec4 cloudLayerSample(int i, float az, float el) {\n  float v = (el-CLOUD_LAYER_EL0[i])/(CLOUD_LAYER_EL1[i]-CLOUD_LAYER_EL0[i]);\n  if (v <= 0.0 || v > 1.0) return vec4(0,0,0,1);\n  return cloudLayerFetch(i,vec2(az/CLOUD_LAYER_PERIOD[i]+0.5,v));\n}\n\n// The public sample returns opacity. Internally A is transmittance.\nvec4 sampleBakedSkyRGBA(vec3 dir) {\n  vec3 d = dir*inversesqrt(max(dot(dir,dir),1e-12));\n  vec3 col = cloudSkyGradient(d,clamp(dot(d,uSunDir),-1.0,1.0));\n  float T = 1.0;\n  if (uCloudsEnabled > 0.5 && d.y > 0.0) {\n    float el = asin(min(1.0,d.y));\n    float az = dot(d.xz,d.xz) < 1e-10 ? 0.0 : atan(d.x,-d.z);\n    for (int i=0; i<4; ++i) {\n      if (i == 2 || (i != 0 && uCloudDeckEnabled < 0.5)) continue;\n      vec4 layer = cloudLayerSample(i,az,el);\n      col = layer.rgb + layer.a*col;\n      T *= layer.a;\n    }\n  }\n  col += vec3(0.49,0.63,0.96)*uWeatherEnv.w;\n  float fog = uAtmosphereExt.x;\n  col = mix(col,uGroundFog.rgb,clamp(fog*exp(-max(d.y,0.0)*(4.0-3.0*fog)),0.0,1.0));\n  return vec4(col,1.0-T);\n}\n\nvec3 sampleBakedSky(vec3 dir) { return sampleBakedSkyRGBA(dir).rgb; }\n\nvec2 shadowCoord(vec2 p, vec4 r) {\n  return mat2(r.x,r.y,-r.y,r.x)*p + r.zw + 0.5;\n}\nfloat shadowBank(sampler2D tex, vec2 p, int i) {\n  vec2 a = shadowCoord(p,uShadowRotation[i]);\n  vec2 b = shadowCoord(p,uShadowRotation[i+1]);\n  vec2 edge = max(abs(a-0.5),abs(b-0.5));\n  float tr = textureLod(tex,a,0.0).r * textureLod(tex,b,0.0).g;\n  return mix(tr,1.0,smoothstep(0.39,0.50,max(edge.x,edge.y)));\n}\nfloat sampleCloudShadow(vec2 worldXZ) {\n  if (uCloudsEnabled < 0.5) return 1.0;\n  vec2 p = worldXZ*uShadowScale;\n  float tr = shadowBank(uCloudShadowMap,p,0);\n  float f = uCloudFade.w;\n  if (f < 1.0) tr = mix(shadowBank(uCloudShadowPrev,p,2),tr,f);\n  // Dramatic mode deepens sweeping ground cloud shadows; overcast softens shadow contrast naturally.\n  float floorVal = 0.58 * uStyleWeights.x + 0.38 * uStyleWeights.y + 0.61 * uStyleWeights.z;\n  floorVal = mix(floorVal, 0.72, uAtmosphereExt.y * 0.85);\n  float gamma = 1.05 * uStyleWeights.x + 1.45 * uStyleWeights.y + 0.90 * uStyleWeights.z;\n  return mix(floorVal, 1.0, pow(tr, gamma));\n}\n\n// Unified Rayleigh/Mie aerial perspective & height-stratified valley mist for all ground modules.\nvec3 applyAerialPerspective(vec3 col, vec3 worldPos, vec3 camPos) {\n  vec3 toP = worldPos - camPos;\n  float dist = length(toP);\n  vec3 viewDir = toP / max(dist, 1e-4);\n  float fogBoost = uAtmosphereExt.x;\n  float baseDensity = uGroundFog.w * mix(uHaze, 1.0 + (uHaze - 1.0) * 0.45, uAtmosphereExt.y);\n  // Exponential height falloff: thicker mist in valley basin, thinner on high alpine crests so peaks stay sculpted!\n  float hAvg = max(0.5 * (camPos.y + worldPos.y), 0.0);\n  float heightScale = exp(-hAvg * mix(0.00075, 0.0022, fogBoost));\n  float opticalDepth = dist * baseDensity * (0.42 + 0.58 * heightScale);\n  // Dense height-stratified valley fog bank: blankets lake & lower slopes while letting mountain peaks loom softly through mist.\n  if (fogBoost > 0.01) {\n    float denseFog = smoothstep(0.35, 0.95, fogBoost);\n    float valleyBand = mix(0.18, 0.42, denseFog) + mix(0.82, 0.58, denseFog) * exp(-max(worldPos.y, 0.0) * mix(0.0052, 0.0030, denseFog));\n    float rate = mix(0.00028, 0.00145, denseFog) * fogBoost;\n    opticalDepth += max(dist - 16.0, 0.0) * rate * valleyBand;\n  }\n  float fog = 1.0 - exp(-opticalDepth);\n\n  // Directional Mie in-scattering warms haze looking toward the sun, cools looking away.\n  float mu = max(dot(viewDir, uSunDir), 0.0);\n  vec3 fogCol = uGroundFog.rgb;\n  fogCol = mix(fogCol, uCloudHorizon * 0.92, clamp(dist / 9000.0, 0.0, 0.55) * (1.0 - fogBoost * 0.75));\n  fogCol += uCloudSunGlow * (0.14 * pow(mu, 5.0) * clamp(uHaze, 0.4, 1.8) * (1.0 - uAtmosphereExt.y * 0.78));\n  fogCol += vec3(0.42, 0.52, 0.76) * (uWeatherEnv.w * 0.55);\n  fogCol *= (1.0 - 0.12 * uStyleWeights.y + 0.08 * uStyleWeights.z);\n  float maxFog = mix(0.86, 0.95, smoothstep(0.45, 0.95, fogBoost));\n  return mix(col, fogCol, clamp(fog, 0.0, maxFog));\n}\n\n// 0ms uniform-driven style tone mapping & grading (linear HDR -> sRGB display).\n// Soft highlight knee prevents sunset/bright cloud crests from clipping to flat #ffffff.\nvec3 softKneeHDR(vec3 x) {\n  float peak = max(max(x.r, x.g), x.b);\n  if (peak <= 1.25) return x;\n  float compressed = 1.25 + (peak - 1.25) / (1.0 + 0.26 * (peak - 1.25));\n  return x * (compressed / peak);\n}\n\nvec3 skyGrade(vec3 hdr) {\n  vec3 x = softKneeHDR(max(hdr * uSkyTint.w, vec3(0.0)));\n  float realW = uStyleWeights.x;\n  float dramW = uStyleWeights.y;\n  float paintW = uStyleWeights.z;\n\n  // ACES Filmic (Narkowicz fit) with subtle highlight roll-off preservation.\n  vec3 aces = (x * (2.51 * x + 0.03)) / (x * (2.43 * x + 0.59) + 0.14);\n  // Gently lift toe / preserve bright cream detail instead of hard clipping at 1.0.\n  aces = aces / (1.0 + 0.06 * max(x - vec3(1.6), vec3(0.0)));\n\n  // Hue-preserving luminous grade for painterly (clean warm cloud crowns, rich midtones).\n  float l = dot(x, SKY_LUMA);\n  float lm = (l * (2.51 * l + 0.03)) / (l * (2.43 * l + 0.59) + 0.14);\n  vec3 hue = x * (lm / max(l, 1e-5));\n  vec3 paintC = mix(hue, aces, smoothstep(0.45, 0.94, lm));\n  float over = max(max(paintC.r, paintC.g), paintC.b) - 1.0;\n  paintC += max(over, 0.0) * 0.24;\n\n  // Dramatic: crisp cinema curve with controlled sunlit cloud highlights.\n  vec3 dramX = x * 1.08;\n  vec3 dramC = (dramX * (2.62 * dramX + 0.02)) / (dramX * (2.46 * dramX + 0.58) + 0.16);\n\n  vec3 c = aces * realW + dramC * dramW + paintC * paintW;\n  c = pow(clamp(c, 0.0, 0.992), vec3(1.0 / 2.2));\n\n  // Style saturation & subtle micro-contrast polish in display space.\n  float g = dot(c, SKY_LUMA);\n  float sat = 1.03 * realW + 1.08 * dramW + 1.14 * paintW;\n  c = mix(vec3(g), c, sat);\n  vec3 sCurve = c * c * (3.0 - 2.0 * c);\n  c = mix(c, sCurve, 0.14 * dramW);\n  c = mix(c, c * vec3(1.025, 1.005, 0.965), 0.52 * paintW);\n\n  float dither = fract(sin(dot(gl_FragCoord.xy, vec2(12.9898, 78.233))) * 43758.5453) - 0.5;\n  return clamp(c + dither / 255.0, 0.0, 1.0);\n}\n// ---- end sky-base.js ----\n`;\n  var SNIPPET_UNIFORMS = [\n    "uCloudLayer0",\n    "uCloudLayer1",\n    "uCloudLayer2",\n    "uCloudLayer3",\n    "uCloudShadowMap",\n    "uCloudPrev0",\n    "uCloudPrev1",\n    "uCloudPrev3",\n    "uCloudShadowPrev",\n    "uCloudFade",\n    "uLayerShift",\n    "uSunDir",\n    "uMoonDir",\n    "uMoonColor",\n    "uWindVec",\n    "uGroundFog",\n    "uSkyTint",\n    "uHaze",\n    "uStyleWeights",\n    "uCloudsEnabled",\n    "uCloudDeckEnabled",\n    "uCloudZenith",\n    "uCloudMid",\n    "uCloudHorizon",\n    "uCloudHaze",\n    "uCloudSunColor",\n    "uCloudAmbTop",\n    "uCloudAmbBottom",\n    "uCloudBounce",\n    "uCloudSunGlow",\n    "uCloudLook",\n    "uShadowRotation",\n    "uShadowScale",\n    "uPreviousShift",\n    "uEncodedBanks",\n    "uWeatherEnv",\n    "uAtmosphereExt",\n    "uSeasonTint",\n    "uCloudMacro"\n  ];\n  var FULLSCREEN_VERTEX = `#version 300 es\nprecision highp float;\nout vec2 vNdc;\nvoid main() {\n  vec2 p = vec2(float((gl_VertexID << 1) & 2), float(gl_VertexID & 2));\n  vNdc = p * 2.0 - 1.0;\n  gl_Position = vec4(vNdc, 0.0, 1.0);\n}`;\n  var SKY_BACKDROP_VERTEX = `#version 300 es\nprecision highp float;\nout vec2 vNdc;\nvoid main() {\n  vec2 p = vec2(float((gl_VertexID << 1) & 2), float(gl_VertexID & 2));\n  vNdc = p * 2.0 - 1.0;\n  gl_Position = vec4(vNdc, 1.0, 1.0);\n}`;\n  var SKY_BACKDROP_FRAGMENT = `#version 300 es\nprecision highp float;\nprecision highp int;\nprecision highp sampler2D;\n${SKY_BASE_GLSL}\nin vec2 vNdc;\nout vec4 oFrag;\n\nuniform vec3 uCamForward;\nuniform vec3 uCamRight;\nuniform vec3 uCamUp;\nuniform vec2 uCamTan; // tanHalfX, tanHalfY\n\nvoid main() {\n  vec3 dir = normalize(uCamForward + uCamRight * (vNdc.x * uCamTan.x) + uCamUp * (vNdc.y * uCamTan.y));\n  vec3 hdr = sampleBakedSky(dir);\n  oFrag = vec4(skyGrade(hdr), 1.0);\n}`;\n  var DEBUG_LAYER_FRAGMENT = `#version 300 es\nprecision highp float;\nin vec2 vNdc;\nout vec4 oFrag;\nuniform sampler2D uDTex;\nuniform int uDMode;          // 0 cloud layer, 1 shadow map\nuniform float uDCursor;      // sweep cursor u in [0, 1)\nuniform float uDActive;      // 1 when this layer is currently morph-baking\nuniform float uDProgress;    // bake progress 0..1\nuniform vec3 uDTint;         // layer accent\nuniform vec2 uDSize;         // strip size in device pixels\nuniform float uDTime;\n\nvoid main() {\n  vec2 uv = vNdc * 0.5 + 0.5;\n  vec2 px = uv * uDSize;\n  vec4 s = texture(uDTex, uv);\n  vec3 c;\n  if (uDMode == 0) {\n    float a = 1.0 - clamp(s.a, 0.0, 1.0);\n    vec3 bg = mix(vec3(0.05, 0.11, 0.22), vec3(0.18, 0.34, 0.58), uv.y);\n    vec3 cloud = mix(vec3(0.72, 0.78, 0.88), vec3(0.98), smoothstep(0.2, 0.9, a));\n    c = mix(bg, cloud, a);\n    float dx = abs(px.x - fract(uDCursor) * uDSize.x);\n    dx = min(dx, uDSize.x - dx);\n    float pulse = 0.8 + 0.2 * sin(uDTime * 5.0);\n    c = mix(c, uDTint, (1.0 - smoothstep(0.6, 1.6, dx)) * pulse);\n    c += uDTint * exp(-dx * 0.35) * 0.35;\n    if (uDActive > 0.5) {\n      float bar = step(px.y, 3.0) * step(px.x, uDProgress * uDSize.x);\n      c = mix(c, vec3(1.0, 0.86, 0.42), bar);\n    }\n  } else {\n    vec3 tr = clamp(s.rgb, 0.0, 1.0);\n    float prod = tr.r * tr.g * tr.b;\n    c = mix(vec3(0.03, 0.05, 0.15), vec3(0.86, 0.94, 0.98), prod);\n    c = mix(c, tr * vec3(0.95, 0.9, 1.0), 0.35);\n  }\n  float edgeD = min(min(px.x, px.y), min(uDSize.x - px.x, uDSize.y - px.y));\n  vec3 frame = uDMode == 0 && uDActive > 0.5 ? vec3(1.0, 0.86, 0.42) : vec3(0.55, 0.60, 0.70);\n  c = mix(c, frame, 1.0 - smoothstep(0.5, 1.5, edgeD));\n  oFrag = vec4(c, 1.0);\n}`;\n  function precipitationVertex({ rainLength = 1, rainOpacity = 1, snowSize = 1 } = {}) {\n    return `#version 300 es\nprecision highp float;\n\nlayout(location = 0) in vec2 aCorner; // (-1..1, -1..1) quad corners\nlayout(location = 1) in vec4 aDrop;   // xyz: base [0..1] box coords, w: seed (0..1)\n\nuniform mat4 uViewProj;\nuniform vec3 uCamPos;\nuniform vec3 uCamRight;\nuniform vec3 uCamUp;\nuniform vec4 uWindVec;       // xy: wind m/s, z: speed, w: time\nuniform vec4 uPrecipParams;  // x: type (1 rain, 2 snow), y: intensity (0..1), z: lightning (0..1), w: night (0..1)\n\nout vec2 vUv;\nout float vFade;\nout float vSeed;\nout float vType;\n\nvoid main() {\n  float pType = uPrecipParams.x;\n  float intensity = uPrecipParams.y;\n  float seed = aDrop.w;\n\n  // Stochastic intensity culling so lighter rain/snow uses fewer visible particles seamlessly.\n  if (pType < 0.5 || seed > max(intensity, 0.01)) {\n    gl_Position = vec4(2.0, 2.0, 2.0, 1.0);\n    vUv = vec2(0.0);\n    vFade = 0.0;\n    vSeed = seed;\n    vType = 0.0;\n    return;\n  }\n\n  float t = uWindVec.w;\n  bool isSnow = pType > 1.5;\n\n  // Camera-centered 3D seamless wrapping volume sized for dense cinematic rain sheets & swirling snowfall.\n  vec3 box = isSnow ? vec3(30.0, 17.0, 30.0) : vec3(32.0, 19.0, 32.0);\n  vec3 halfBox = box * 0.5;\n  vec3 basePos = aDrop.xyz * box;\n\n  vec3 vel;\n  vec3 flutter = vec3(0.0);\n  if (isSnow) {\n    float fallSpd = 1.45 + 1.35 * fract(seed * 13.37);\n    vec2 windDrift = uWindVec.xy * (0.28 + 0.22 * fract(seed * 7.91));\n    vel = vec3(windDrift.x, -fallSpd, windDrift.y);\n    flutter = vec3(\n      sin(t * (1.2 + fract(seed * 5.1) * 0.9) + seed * 47.0) * 0.75,\n      cos(t * 0.9 + seed * 31.0) * 0.18,\n      cos(t * (1.1 + fract(seed * 8.3) * 0.8) + seed * 29.0) * 0.75\n    );\n  } else {\n    float fallSpd = 16.5 + 9.5 * fract(seed * 11.73);\n    vec2 windDrift = uWindVec.xy * (0.58 + 0.34 * fract(seed * 6.41));\n    vel = vec3(windDrift.x, -fallSpd, windDrift.y);\n  }\n\n  vec3 pos = basePos + vel * t + flutter;\n  vec3 rel = mod(pos - uCamPos + halfBox, box) - halfBox;\n  vec3 worldCenter = uCamPos + rel;\n\n  vec3 toCam = uCamPos - worldCenter;\n  float dist = length(toCam);\n  vec3 viewDir = toCam / max(dist, 1e-4);\n\n  // Smooth fade near camera lens (< 1.4m) and near box boundary.\n  float nearFade = smoothstep(1.3, 3.4, dist);\n  float farFade = 1.0 - smoothstep(isSnow ? 10.5 : 11.5, isSnow ? 15.0 : 16.0, dist);\n  float topFade = 1.0 - smoothstep(halfBox.y * 0.70, halfBox.y * 0.96, abs(rel.y));\n  vFade = nearFade * farFade * topFade * clamp(0.55 + 0.45 * intensity, 0.0, 1.0);\n\n  vec3 worldPos;\n  if (isSnow) {\n    float sz = (0.032 + 0.052 * fract(seed * 19.13)) * mix(0.85, 1.35, smoothstep(3.5, 14.0, dist));\n    float ang = t * (0.6 + fract(seed * 3.7)) + seed * 6.28318;\n    float ca = cos(ang), sa = sin(ang);\n    vec2 rCorner = vec2(aCorner.x * ca - aCorner.y * sa, aCorner.x * sa + aCorner.y * ca);\n    worldPos = worldCenter + (uCamRight * rCorner.x + uCamUp * rCorner.y) * sz * ${snowSize.toFixed(3)};\n  } else {\n    // Crisp fine wind-slanted velocity-aligned rain streak billboard.\n    vec3 streakAxis = normalize(-vel);\n    vec3 sideAxis = cross(streakAxis, viewDir);\n    float sLen = length(sideAxis);\n    sideAxis = sLen > 1e-4 ? sideAxis / sLen : uCamRight;\n    float halfW = max(0.0072 + 0.0045 * fract(seed * 9.3), dist * 0.00105);\n    float halfL = (0.30 + 0.34 * fract(seed * 17.1)) * (0.85 + 0.35 * intensity) * mix(0.85, 1.25, smoothstep(4.0, 15.0, dist));\n    worldPos = worldCenter + sideAxis * (aCorner.x * halfW) + streakAxis * (aCorner.y * halfL * ${rainLength.toFixed(3)});\n    vFade *= ${rainOpacity.toFixed(3)};\n  }\n\n  vUv = aCorner;\n  vSeed = seed;\n  vType = pType;\n  gl_Position = uViewProj * vec4(worldPos, 1.0);\n}`;\n  }\n  var PRECIP_VERTEX = precipitationVertex();\n  var PRECIP_FRAGMENT = `#version 300 es\nprecision highp float;\n\nuniform vec3 uSkyTintRGB;\nuniform vec3 uSunColor;\nuniform vec4 uPrecipParams; // x: type, y: intensity, z: lightning, w: night\n\nin vec2 vUv;\nin float vFade;\nin float vSeed;\nin float vType;\nout vec4 oFrag;\n\nvoid main() {\n  if (vFade <= 0.002) discard;\n\n  if (vType > 1.5) {\n    // Soft fluffy circular snowflake sprite.\n    float r2 = dot(vUv, vUv);\n    if (r2 > 1.0) discard;\n    float soft = exp(-r2 * 4.2) * (1.0 - r2);\n    float core = smoothstep(0.55, 0.0, sqrt(r2)) * 0.45;\n    float alpha = clamp((soft + core) * vFade * (0.68 + 0.28 * fract(vSeed * 23.1)), 0.0, 0.92);\n    vec3 tint = mix(vec3(0.88, 0.93, 0.99), vec3(0.98, 0.99, 1.0), 0.62);\n    tint *= mix(1.0, 0.52, uPrecipParams.w);\n    oFrag = vec4(tint, alpha);\n  } else {\n    // Crisp slanted rain streak: brighter droplet head at bottom (vUv.y = -1), soft tapered tail at top (+1).\n    float xProf = 1.0 - smoothstep(0.15, 1.0, abs(vUv.x));\n    float yProf = smoothstep(1.0, -0.35, vUv.y) * smoothstep(-1.0, -0.65, vUv.y);\n    float alpha = xProf * yProf * vFade * (0.30 + 0.24 * fract(vSeed * 31.7) + 0.14 * uPrecipParams.y);\n    if (alpha <= 0.004) discard;\n    vec3 baseCol = mix(vec3(0.72, 0.80, 0.88), vec3(0.90, 0.94, 0.98), clamp(length(uSkyTintRGB) * 0.7, 0.0, 1.0));\n    baseCol *= mix(1.0, 0.48, uPrecipParams.w);\n    baseCol += vec3(0.45, 0.55, 0.75) * (uPrecipParams.z * 0.85);\n    oFrag = vec4(clamp(baseCol, 0.0, 1.0), clamp(alpha, 0.0, 0.72));\n  }\n}`;\n\n  // src/scenery/sky-shaders-bake.ts\n  var NOISE_FRAGMENT = `#version 300 es\nprecision highp float;\nprecision highp int;\nuniform float uSlice;\nuniform float uSize;\nout vec4 outColor;\n\nuvec3 pcg3d(uvec3 v) {\n  v = v * 1664525u + 1013904223u;\n  v.x += v.y * v.z; v.y += v.z * v.x; v.z += v.x * v.y;\n  v ^= v >> 16u;\n  v.x += v.y * v.z; v.y += v.z * v.x; v.z += v.x * v.y;\n  return v;\n}\nvec3 rand3(vec3 cell, float period, uint seed) {\n  vec3 w = mod(cell, period);\n  uvec3 h = pcg3d(uvec3(ivec3(w + 0.5)) + uvec3(seed * 101u, seed * 7919u + 3u, seed * 3571u + 5u));\n  return vec3(h & uvec3(0xffffffu)) / 16777216.0;\n}\nfloat worley(vec3 p, float period, uint seed) {\n  vec3 x = p * period;\n  vec3 i = floor(x);\n  vec3 f = x - i;\n  float best = 8.0;\n  for (int dz = -1; dz <= 1; ++dz)\n  for (int dy = -1; dy <= 1; ++dy)\n  for (int dx = -1; dx <= 1; ++dx) {\n    vec3 o = vec3(float(dx), float(dy), float(dz));\n    vec3 v = o + 0.08 + rand3(i + o, period, seed) * 0.84 - f;\n    best = min(best, dot(v, v));\n  }\n  return sqrt(best);\n}\nfloat corner(vec3 i, vec3 f, vec3 o, float period, uint seed) {\n  vec3 g = rand3(i + o, period, seed) * 2.0 - 1.0;\n  return dot(normalize(g + vec3(1e-4)), f - o);\n}\nfloat gnoise(vec3 p, float period, uint seed) {\n  vec3 x = p * period;\n  vec3 i = floor(x);\n  vec3 f = x - i;\n  vec3 u = f * f * f * (f * (f * 6.0 - 15.0) + 10.0);\n  float a = corner(i, f, vec3(0, 0, 0), period, seed);\n  float b = corner(i, f, vec3(1, 0, 0), period, seed);\n  float c = corner(i, f, vec3(0, 1, 0), period, seed);\n  float d = corner(i, f, vec3(1, 1, 0), period, seed);\n  float e = corner(i, f, vec3(0, 0, 1), period, seed);\n  float g = corner(i, f, vec3(1, 0, 1), period, seed);\n  float h = corner(i, f, vec3(0, 1, 1), period, seed);\n  float k = corner(i, f, vec3(1, 1, 1), period, seed);\n  return mix(mix(mix(a, b, u.x), mix(c, d, u.x), u.y),\n             mix(mix(e, g, u.x), mix(h, k, u.x), u.y), u.z);\n}\nvoid main() {\n  vec3 p = vec3(gl_FragCoord.xy / uSize, uSlice);\n  float cells = 1.0 - worley(p,4.0,1u);\n  float fine = 1.0 - worley(p,8.0,2u);\n  float gradient = gnoise(p,2.0,5u) + 0.45*gnoise(p,4.0,6u);\n  // Horizontal curl of a periodic scalar potential, cached in BA.\n  vec3 e = vec3(1.0/uSize,0,0);\n  vec2 curl = vec2(gnoise(p+e.yyx,4.0,7u)-gnoise(p-e.yyx,4.0,7u),\n                   gnoise(p-e,4.0,7u)-gnoise(p+e,4.0,7u)) * uSize/12.0;\n  outColor = clamp(vec4(0.29 + 0.67*gradient + 0.45*cells,\n                        0.62*cells + 0.38*fine, 0.5+curl),0.0,1.0);\n}`;\n  var field = `#version 300 es\nprecision highp float;\nprecision highp int;\nprecision highp sampler3D;\nprecision highp sampler2D;\nuniform sampler3D uNoise;\nuniform vec2 uRes;\nuniform vec3 uLight;\nuniform float uBase;\nuniform float uScroll;\nuniform vec3 uSeedOffset;\nuniform vec4 uMacroParams; // coverage, deck, coalescence, cirrus\nuniform ivec3 uQuality;\nuniform float uSculpt;\nout vec4 outColor;\n\nvec2 rotateXZ(vec2 v, float a) {\n  float c = cos(a), s = sin(a);\n  return mat2(c,s,-s,c)*v;\n}\n\n// All passes (including sun rays and ground shadows) use these same\n// density functions. Only the sub-voxel erosion octaves drop out at distance.\nvec4 weatherNoise(vec3 p, float scale, float lod) {\n  return textureLod(uNoise, p*scale + uSeedOffset, lod);\n}\nfloat erosion(vec3 p, float lod) {\n  p.y -= uScroll;\n  vec4 warp = weatherNoise(p,1.0/4000.0,lod);\n  p.xz += (warp.ba-0.5)*295.0;\n  vec4 n = weatherNoise(p,1.0/2000.0,lod);\n  float billow = 0.42*warp.g + 0.35*n.g + 0.23*n.r;\n  if (uQuality.z > 0 && lod < 1.5) {\n    vec4 f = weatherNoise(p,1.0/500.0,lod+0.25);\n    billow += (0.16*f.g+0.08*f.r-0.115) * (1.0-smoothstep(0.5,1.5,lod));\n  }\n  return billow;\n}\nfloat mergeD(float a, float b, float radius) {\n  float h = max(0.0, radius-abs(a-b));\n  return min(a,b)-h*h*(0.25/radius);\n}\n`;\n  var towers = `\nuniform int uHeroCount;\nuniform vec4 uHeroA[${MAX_HEROES}]; // world xz, ceiling, bounding radius\nuniform vec4 uHeroB[${MAX_HEROES}]; // first lobe, count, turbulence, density\nuniform vec4 uHeroC[${MAX_HEROES}]; // anvil altitude, radius, half-thickness, enabled\nuniform vec4 uLobes[${MAX_LOBES}];\n\nfloat towerDensity(vec3 p, float lod) {\n  float bottom = p.y-uBase;\n  if (bottom < -190.0) return 0.0;\n  float best = -1.0;\n  for (int j=0; j<uHeroCount; ++j) {\n    vec4 bounds = uHeroA[j];\n    vec3 q = p - vec3(bounds.x,0.0,bounds.y);\n    if (p.y > bounds.z || dot(q.xz,q.xz) > bounds.w*bounds.w) continue;\n    vec4 shape = uHeroB[j];\n    float d = 1e6;\n    for (int k=int(shape.x); k<int(shape.x+shape.y); ++k) {\n      vec4 l = uLobes[k];\n      d = mergeD(d,length(q-l.xyz)-l.w,340.0);\n    }\n    vec4 cap = uHeroC[j];\n    if (cap.w > 0.5) {\n      vec2 e = vec2(length(q.xz)/cap.y,(p.y-cap.x)/cap.z);\n      d = mergeD(d,(length(e)-1.0)*cap.z,440.0);\n    }\n    float amp = shape.z;\n    if (d > amp*0.45+150.0) continue;\n    float noise = erosion(p,lod);\n    float edge = max(d + amp*(0.56-noise)*1.54, -bottom + (0.50-noise)*380.0);\n    best = max(best,shape.w*smoothstep(-110.0,215.0,-edge)*(0.44+noise));\n  }\n  return max(best,0.0)*smoothstep(0.14,0.34,uMacroParams.x);\n}\n`;\n  var billows = `\nfloat lowDensity(vec3 p, float lod) {\n  float h = (p.y-uBase)/2100.0;\n  if (h < -0.1 || h > 1.0) return 0.0;\n  vec4 cell = weatherNoise(vec3(p.x,0.0,p.z),1.0/16000.0,0.0);\n  vec3 q = p;\n  q.xz += 630.0*(cell.ba-0.5);\n  vec4 cluster = weatherNoise(q,1.0/8000.0,lod);\n  float cover = uMacroParams.x + 0.17*uMacroParams.y;\n  float shape = 0.48*cell.r + 0.28*cluster.r + 0.24*cluster.g\n              + 0.48*(cover-0.5) - 0.035*uSculpt;\n  float floorH = -0.05 + (cluster.r-0.5)*0.18;\n  float top = 0.18 + 0.74*cell.r + 0.15*uMacroParams.z;\n  float profile = smoothstep(floorH,floorH+0.14,h)*(1.0-smoothstep(top*0.35,top,h));\n  float core = shape - 0.615 - 0.34*(1.0-profile);\n  if (core < -0.22 || profile <= 0.0) return 0.0;\n  float edge = core + 0.58*(erosion(q,lod)-0.47);\n  float deck = smoothstep(0.72,1.0,cover)*smoothstep(-0.10,0.43,h)*profile;\n  return max(0.12*deck,smoothstep(-0.045,0.20,edge)*profile);\n}\n`;\n  var projection = `\nuniform float uPeriod;\nuniform float uBakedPhase;\nuniform vec2 uElRange;\nuniform float uRefAltitude;\nuniform float uTexelRad;\nuniform sampler2D uSkyView;\nuniform vec3 uSunW;\nuniform vec3 uAir;\nuniform float uEncoded;\nuniform float uAirEncoded;\n${AIR_LOOKUP}\nvec3 direction(out vec2 pixel) {\n  pixel = gl_FragCoord.xy;\n  pixel.x = mod(pixel.x + uBakedPhase*uRes.x,uRes.x);\n  vec2 uv = pixel/uRes;\n  float az = (uv.x-0.5)*uPeriod;\n  float el = mix(uElRange.x,uElRange.y,uv.y);\n  return vec3(sin(az)*cos(el),sin(el),-cos(az)*cos(el));\n}\nvec3 localLight(vec3 v) {\n  vec2 xz = rotateXZ(v.xz,uBakedPhase*uPeriod);\n  return vec3(xz.x,v.y,xz.y);\n}\nfloat grain(vec2 p) { return fract(52.982*fract(dot(p,vec2(0.06711,0.00584)))); }\nvec4 storeCloud(vec3 L, float T, vec2 pixel) {\n  if (uEncoded > 0.5) {\n    float dither = (grain(pixel)-0.5)/255.0;\n    return vec4(sqrt(max(L,vec3(0.0))/16.0)+dither,T+dither);\n  }\n  return vec4(L,T);\n}\nfloat hgLobe(float mu, float g) {\n  return (1.0-g*g)*pow(max(0.001,1.0+g*g-2.0*g*mu),-1.5);\n}\n`;\n  function volume(hero) {\n    return field + (hero ? towers : billows) + projection + `\n#define density ${hero ? "towerDensity" : "lowDensity"}\nconst bool tower = ${hero};\nfloat opticalDepth(vec3 p, vec3 light) {\n  float tau = 0.0;\n  float width = tower ? 85.0 : 52.0;\n  float t = 0.0;\n  for (int j=0; j<uQuality.y; ++j) {\n    tau += width*density(p+(t+0.5*width)*light,0.45+float(j)*0.25);\n    t += width;\n    width *= 1.58;\n    if (tau > 2850.0) break;\n  }\n  return min(tau,2850.0) * (tower ? 0.0038 : 0.0052);\n}\nvoid main() {\n  vec2 pixel;\n  vec3 dir = direction(pixel);\n  float y = max(0.001,dir.y);\n  float start = max(0.0,(uBase-210.0-uRefAltitude)/y);\n  float end = min(tower ? 39000.0 : 27000.0,(uBase+(tower ? 12500.0 : 2100.0)-uRefAltitude)/y);\n  ${hero ? `{\n    // Restrict to the union of the projected bounds. The fixed number of\n    // strata always covers the entire interval, even at grazing angles.\n    float first = end, last = start;\n    float a = max(dot(dir.xz,dir.xz),1e-6);\n    for (int j=0;j<uHeroCount;++j) {\n      vec4 b = uHeroA[j];\n      float mid = dot(dir.xz,b.xy)/a;\n      float delta = mid*mid+(b.w*b.w-dot(b.xy,b.xy))/a;\n      if (delta < 0.0) continue;\n      float halfSpan = sqrt(delta);\n      first = min(first,mid-halfSpan);\n      last = max(last,min(mid+halfSpan,(b.z-uRefAltitude)/y));\n    }\n    start = max(start,first);\n    end = min(end,last);\n  }` : ""}\n  if (start >= end || dir.y <= 0.0) { outColor = vec4(0,0,0,1); return; }\n  vec3 light = localLight(uLight);\n  float mu = clamp(dot(dir,light),-1.0,1.0);\n  float phase = 0.77*hgLobe(mu,0.72)+0.23*hgLobe(mu,-0.29);\n  float rim = hgLobe(mu,0.87);\n  float night = smoothstep(0.08,1.0,uAir.z);\n  vec3 air = skyRadiance(uSkyView,dir,localLight(uSunW),uAirEncoded);\n  vec3 zenith = skyRadiance(uSkyView,vec3(0,1,0),uSunW,uAirEncoded);\n  vec3 direct = directLight(uSkyView,uBase*0.001+1.2);\n  vec3 bounce = direct*vec3(0.13,0.092,0.056);\n  vec3 diffuse = (zenith*0.51 + vec3(0.12,0.17,0.24)*(1.0-0.93*night));\n  float jitter = (grain(pixel)-0.5)*0.29;\n  vec3 L = vec3(0.0);\n  float T = 1.0;\n  float count = float(uQuality.x);\n  for (int i=0; i<uQuality.x; ++i) {\n    float f = float(i)/count;\n    float s = tower ? f : f*(0.42+0.58*f);\n    float ds = (end-start)/count * (tower ? 1.0 : 0.42+1.16*f+0.58/count);\n    float t = mix(start,end,s) + (0.5+jitter)*ds;\n    vec3 p = dir*t + vec3(0,uRefAltitude,0);\n    float lod = max(0.0,log2(max(1.0,t*uTexelRad*0.032)));\n    float rho = density(p,lod);\n    if (rho <= 0.0001) continue;\n    float height = clamp((p.y-uBase)/(tower ? 5200.0 : 1350.0),0.0,1.0);\n    float tau = opticalDepth(p,light);\n    float beer = exp(-tau);\n    float powder = 1.0-exp(-rho*3.2);\n    float sun = beer*(0.74+0.41*phase+0.038*rim)*(1.0+0.55*powder)\n              + 0.58*exp(-0.28*tau)*(1.0+0.15*phase) + 0.22*exp(-0.08*tau);\n    vec3 ambient = diffuse*(0.46+1.25*height)*(0.63+0.37*beer) + bounce*(1.0-height);\n    // Thickness-dependent skylight keeps a storm ceiling sculpted even\n    // when the directional source is almost fully obscured.\n    float shelter = density(p + vec3(0,340,0),max(0.65,lod));\n    float ambientOcclusion = (0.68+0.64*exp(-2.4*shelter))\n      * mix(1.0,0.36+0.94*exp(-0.45*tau),uAir.y);\n    vec3 scatter = ambient*ambientOcclusion + direct*sun*(1.0-0.78*uAir.y);\n    scatter = mix(scatter,dot(scatter,vec3(0.21,0.72,0.07))*vec3(0.76,0.89,1.05),uAir.y*0.76);\n    vec2 coord = vec2(0.5+191.0*min(t/48000.0,1.0),96.5+30.0*sqrt(y));\n    vec3 tr = textureLod(uSkyView,coord/vec2(192,128),0.0).rgb;\n    float extinction = rho*(tower ? 0.0054 : 0.0075)*ds;\n    float a = 1.0-exp(-extinction);\n    L += T*a*mix(air,scatter,tr);\n    T *= 1.0-a;\n    if (T < 0.001) break;\n  }\n  float visible = smoothstep(0.025,0.105,dir.y);\n  if (tower) visible *= 1.0-smoothstep(uElRange.y-0.12,uElRange.y,asin(clamp(dir.y,0.0,1.0)));\n  outColor = storeCloud(L*visible,mix(1.0,T,visible),pixel);\n}`;\n  }\n  var HERO_FRAGMENT = volume(true);\n  var PUFF_FRAGMENT = volume(false);\n  var CIRRUS_FRAGMENT = field + projection + `\nuniform float uCirrus;\nvoid main() {\n  vec2 pixel;\n  vec3 d = direction(pixel);\n  vec2 plane = d.xz/max(d.y,0.045);\n  vec3 p = vec3(plane.x, -uScroll*0.000125, plane.y);\n  vec4 jet = weatherNoise(p*vec3(0.27,1.0,0.27),1.0,0.0);\n  // Sample along a sheared, curling wind field. Vary the noise slice\n  // across the jet to avoid repeating a single strip of the 3D volume.\n  p.xz = rotateXZ(p.xz,0.31) + (jet.ba-0.5)*0.24;\n  p.y += dot(p.xz,vec2(0.12,0.57));\n  p.z += 0.25*jet.r + 0.12*sin(1.8*p.x + jet.g);\n  vec4 veil = weatherNoise(p*vec3(0.41,1.0,2.1),1.0,0.0);\n  float fiber = weatherNoise(p*vec3(0.89,1.0,6.7),1.0,0.5).r;\n  float a = smoothstep(0.08,0.34,d.y)*smoothstep(0.28,0.73,jet.r)\n    * smoothstep(0.26,0.82,0.48*veil.r+0.52*fiber);\n  a *= 0.58*uCirrus*uMacroParams.w*(1.0-0.7*uAir.y)*smoothstep(0.0,0.25,uMacroParams.x);\n  vec3 L = directLight(uSkyView,10.0)*(0.68+0.19*hgLobe(dot(d,localLight(uLight)),0.67));\n  outColor = storeCloud(L*a,1.0-a,pixel);\n}`;\n  var SHADOW_FRAGMENT = field + towers + billows + `\nuniform float uShadowExtentM;\nuniform vec2 uShadowPhase;\nvoid main() {\n  vec2 uv = gl_FragCoord.xy/uRes - 0.5;\n  vec2 origin = uv * uShadowExtentM;\n  float y = max(uLight.y,0.035);\n  vec2 tau = vec2(0.0);\n  int count = uQuality.x;\n  for (int i=0; i<count; ++i) {\n    float f = (float(i)+0.5)/float(count);\n    float high = uBase-200.0+11500.0*f;\n    float low = uBase-210.0+2310.0*f;\n    vec2 h = rotateXZ(origin+uLight.xz*(high/y),6.2831853*uShadowPhase.x);\n    vec2 l = rotateXZ(origin+uLight.xz*(low/y),6.2831853*uShadowPhase.y);\n    tau.x += towerDensity(vec3(h.x,high,h.y),1.1)*11500.0*0.0054;\n    tau.y += lowDensity(vec3(l.x,low,l.y),1.1)*2310.0*0.0075;\n  }\n  outColor = vec4(exp(-tau/(float(count)*y)),1.0,1.0);\n}`;\n\n  // src/scenery/sky-gl.ts\n  function makeTarget(gl, w, h, wrapS, wrapT, halfFloat = false) {\n    const tex = gl.createTexture();\n    gl.bindTexture(gl.TEXTURE_2D, tex);\n    if (halfFloat) gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA16F, w, h, 0, gl.RGBA, gl.HALF_FLOAT, null);\n    else gl.texStorage2D(gl.TEXTURE_2D, 1, gl.RGBA8, w, h);\n    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);\n    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);\n    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, wrapS);\n    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, wrapT);\n    gl.bindTexture(gl.TEXTURE_2D, null);\n    const fbo = gl.createFramebuffer();\n    gl.bindFramebuffer(gl.FRAMEBUFFER, fbo);\n    gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, tex, 0);\n    if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE && (halfFloat || !gl.isContextLost())) {\n      gl.deleteFramebuffer(fbo);\n      gl.deleteTexture(tex);\n      throw new Error("sky-base: render target incomplete");\n    }\n    return { tex, fbo, w, h, halfFloat };\n  }\n  function makeSolid(gl, rgba, wrapT) {\n    const tex = gl.createTexture();\n    gl.bindTexture(gl.TEXTURE_2D, tex);\n    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, 1, 1, 0, gl.RGBA, gl.UNSIGNED_BYTE, new Uint8Array(rgba));\n    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);\n    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);\n    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.REPEAT);\n    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, wrapT);\n    gl.bindTexture(gl.TEXTURE_2D, null);\n    return tex;\n  }\n  function* buildNoiseSteps(gl, vao, parallel, noiseSize = NOISE_SIZE) {\n    const gen = yield* compileProgramSteps(gl, FULLSCREEN_VERTEX, NOISE_FRAGMENT, "sky noise", parallel);\n    const tex = gl.createTexture();\n    const fbo = gl.createFramebuffer();\n    let complete = false;\n    try {\n      const levels = Math.floor(Math.log2(noiseSize)) + 1;\n      gl.bindTexture(gl.TEXTURE_3D, tex);\n      gl.texStorage3D(gl.TEXTURE_3D, levels, gl.RGBA8, noiseSize, noiseSize, noiseSize);\n      gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_MIN_FILTER, gl.LINEAR_MIPMAP_LINEAR);\n      gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);\n      for (const axis of [gl.TEXTURE_WRAP_S, gl.TEXTURE_WRAP_T, gl.TEXTURE_WRAP_R]) {\n        gl.texParameteri(gl.TEXTURE_3D, axis, gl.REPEAT);\n      }\n      gl.bindTexture(gl.TEXTURE_3D, null);\n      yield "sky noise storage";\n      for (let first = 0; first < noiseSize; first += 8) {\n        gl.bindFramebuffer(gl.FRAMEBUFFER, fbo);\n        gl.useProgram(gen.program);\n        gl.bindVertexArray(vao);\n        gl.viewport(0, 0, noiseSize, noiseSize);\n        gl.uniform1f(gen.u.uSize, noiseSize);\n        for (let z = first; z < Math.min(first + 8, noiseSize); z++) {\n          gl.framebufferTextureLayer(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, tex, 0, z);\n          if (z === 0 && gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE && !gl.isContextLost()) {\n            throw new Error("sky-base: 3D noise layer not renderable");\n          }\n          gl.uniform1f(gen.u.uSlice, (z + 0.5) / noiseSize);\n          gl.drawArrays(gl.TRIANGLES, 0, 3);\n        }\n        gl.bindFramebuffer(gl.FRAMEBUFFER, null);\n        gl.bindVertexArray(null);\n        yield "sky noise slices";\n      }\n      gl.bindTexture(gl.TEXTURE_3D, tex);\n      gl.generateMipmap(gl.TEXTURE_3D);\n      gl.bindTexture(gl.TEXTURE_3D, null);\n      yield "sky noise mipmap";\n      complete = true;\n      return tex;\n    } finally {\n      if (!complete) gl.deleteTexture(tex);\n      gl.bindFramebuffer(gl.FRAMEBUFFER, null);\n      gl.deleteFramebuffer(fbo);\n      gl.deleteProgram(gen.program);\n    }\n  }\n  var SAVE_CAPS = [\n    "BLEND",\n    "DEPTH_TEST",\n    "CULL_FACE",\n    "STENCIL_TEST",\n    "SCISSOR_TEST",\n    "RASTERIZER_DISCARD",\n    "POLYGON_OFFSET_FILL",\n    "SAMPLE_ALPHA_TO_COVERAGE",\n    "SAMPLE_COVERAGE",\n    "DITHER"\n  ];\n  function saveGL(gl) {\n    const s = {\n      drawFb: gl.getParameter(gl.DRAW_FRAMEBUFFER_BINDING),\n      readFb: gl.getParameter(gl.READ_FRAMEBUFFER_BINDING),\n      viewport: gl.getParameter(gl.VIEWPORT),\n      scissor: gl.getParameter(gl.SCISSOR_BOX),\n      program: gl.getParameter(gl.CURRENT_PROGRAM),\n      vao: gl.getParameter(gl.VERTEX_ARRAY_BINDING),\n      active: gl.getParameter(gl.ACTIVE_TEXTURE),\n      colorMask: gl.getParameter(gl.COLOR_WRITEMASK),\n      depthMask: gl.getParameter(gl.DEPTH_WRITEMASK),\n      depthFunc: gl.getParameter(gl.DEPTH_FUNC),\n      caps: SAVE_CAPS.map((c) => gl.isEnabled(gl[c])),\n      tex: []\n    };\n    for (let unit = 0; unit < 2; unit++) {\n      gl.activeTexture(gl.TEXTURE0 + unit);\n      s.tex.push([gl.getParameter(gl.TEXTURE_BINDING_2D), gl.getParameter(gl.TEXTURE_BINDING_3D)]);\n    }\n    gl.activeTexture(s.active);\n    return s;\n  }\n  function restoreGL(gl, s) {\n    if (!s || gl.isContextLost()) return;\n    for (let unit = 0; unit < 2; unit++) {\n      gl.activeTexture(gl.TEXTURE0 + unit);\n      gl.bindTexture(gl.TEXTURE_2D, s.tex[unit][0]);\n      gl.bindTexture(gl.TEXTURE_3D, s.tex[unit][1]);\n    }\n    gl.activeTexture(s.active);\n    gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, s.drawFb);\n    gl.bindFramebuffer(gl.READ_FRAMEBUFFER, s.readFb);\n    if (s.viewport) gl.viewport(s.viewport[0], s.viewport[1], s.viewport[2], s.viewport[3]);\n    if (s.scissor) gl.scissor(s.scissor[0], s.scissor[1], s.scissor[2], s.scissor[3]);\n    gl.useProgram(s.program);\n    gl.bindVertexArray(s.vao);\n    if (s.colorMask) gl.colorMask(s.colorMask[0], s.colorMask[1], s.colorMask[2], s.colorMask[3]);\n    gl.depthMask(s.depthMask);\n    gl.depthFunc(s.depthFunc);\n    SAVE_CAPS.forEach((c, i) => s.caps[i] ? gl.enable(gl[c]) : gl.disable(gl[c]));\n  }\n  function dropDeletedTextureBindings(s, deleted) {\n    for (const pair of s.tex) {\n      if (pair[0] && deleted.has(pair[0])) pair[0] = null;\n      if (pair[1] && deleted.has(pair[1])) pair[1] = null;\n    }\n  }\n\n  // src/scenery/sky-profile.ts\n  var DEG3 = Math.PI / 180;\n  var TARGETS_PER_UNIT = 3;\n  var BYTES_PER_RGBA8 = 4;\n  var ALL_SKY_LAYERS = [\n    "cirrus",\n    "hero",\n    "bank",\n    "near",\n    "shadow"\n  ];\n  var GROUND_ENABLED_LAYERS = ALL_SKY_LAYERS;\n  function cloneLayer(layer, scale = 1) {\n    const w = Math.max(64, Math.round(layer.w * scale));\n    const h = Math.max(32, Math.round(layer.h * scale));\n    const texelRad = scale === 1 ? layer.texelRad : Number((layer.texelRad / scale).toFixed(7));\n    return {\n      name: layer.name,\n      w,\n      h,\n      periodDeg: layer.periodDeg,\n      el: [layer.el[0], layer.el[1]],\n      sweep: layer.sweep,\n      phaseGain: layer.phaseGain,\n      texelRad,\n      period: layer.periodDeg * DEG3\n    };\n  }\n  var FULL_SKY_PROFILE = {\n    id: "full",\n    tier: 1,\n    ambientTilesPerSec: { slow: 100, normal: 120 },\n    layers: LAYERS.map((layer) => cloneLayer(layer, 1)),\n    shadowSize: SHADOW_TEX_SIZE,\n    shadowExtentM: SHADOW_EXTENT_M,\n    noiseSize: NOISE_SIZE,\n    burstTiles: 4,\n    maxFadesPerFrame: 5,\n    amortizePreview: false,\n    precipCount: 2800,\n    maxDpr: 1.25,\n    maxBackingPixels: 21e5\n  };\n  var FULL_SKY_PROFILE_2X = {\n    ...FULL_SKY_PROFILE,\n    tier: 2,\n    ambientTilesPerSec: { slow: 224, normal: 272 },\n    burstTiles: 9,\n    layers: LAYERS.map((layer, i) => cloneLayer(layer, i === 1 || i === 2 ? 2 : 1)),\n    maxDpr: 1.5,\n    maxBackingPixels: 4e6\n  };\n  var RAIL_COMPACT_SKY_PROFILE = {\n    id: "rail-compact",\n    tier: 1,\n    ambientTilesPerSec: { slow: 25, normal: 30 },\n    layers: LAYERS.map((layer) => cloneLayer(layer, 0.5)),\n    shadowSize: Math.max(64, Math.round(SHADOW_TEX_SIZE * 0.5)),\n    shadowExtentM: SHADOW_EXTENT_M,\n    noiseSize: Math.max(16, Math.round(NOISE_SIZE * 0.5)),\n    burstTiles: 2,\n    maxFadesPerFrame: 5,\n    amortizePreview: true,\n    precipCount: 900,\n    maxDpr: 1.25,\n    maxBackingPixels: 45e4\n  };\n  var SKY_QUALITY_PROFILES = {\n    full: FULL_SKY_PROFILE,\n    "rail-compact": RAIL_COMPACT_SKY_PROFILE\n  };\n  function normalizeEnabledLayers(enabledLayers) {\n    const source = enabledLayers === void 0 ? GROUND_ENABLED_LAYERS : enabledLayers;\n    const set = new Set(source);\n    const canonical = [];\n    const mask = [false, false, false, false, false];\n    for (let i = 0; i < ALL_SKY_LAYERS.length; i++) {\n      const name = ALL_SKY_LAYERS[i];\n      if (set.has(name)) {\n        mask[i] = true;\n        canonical.push(name);\n      }\n    }\n    return { enabledLayers: canonical, enabledMask: mask };\n  }\n  function estimateNoise3DBytes(noiseSize) {\n    let dim = Math.max(1, Math.floor(noiseSize));\n    let bytes2 = 0;\n    while (dim >= 1) {\n      bytes2 += dim * dim * dim * BYTES_PER_RGBA8;\n      if (dim === 1) break;\n      dim = Math.max(1, Math.floor(dim / 2));\n    }\n    return bytes2;\n  }\n  function estimateSkyVramBytes(profile, enabledLayers, halfFloat = [true, true, false, true], airHalfFloat = true) {\n    const base = typeof profile === "string" ? SKY_QUALITY_PROFILES[profile] ?? FULL_SKY_PROFILE : profile;\n    const { enabledMask } = normalizeEnabledLayers(enabledLayers);\n    const layerBytes = [0, 0, 0, 0];\n    for (let i = 0; i < 4; i++) {\n      if (i === 2 || !enabledMask[i]) continue;\n      const L = base.layers[i];\n      if (!L) continue;\n      layerBytes[i] = L.w * L.h * (halfFloat[i] ? 8 : BYTES_PER_RGBA8) * TARGETS_PER_UNIT;\n    }\n    const shadowBytes = enabledMask[4] ? base.shadowSize * base.shadowSize * BYTES_PER_RGBA8 * TARGETS_PER_UNIT : 0;\n    const noiseBytes = estimateNoise3DBytes(base.noiseSize);\n    const atmosphereBytes = (128 * 48 + 32 * 16 + 2 * 192 * 128) * (airHalfFloat ? 8 : 4);\n    const totalBytes = atmosphereBytes + 8 + layerBytes[0] + layerBytes[1] + layerBytes[2] + layerBytes[3] + shadowBytes + noiseBytes;\n    return {\n      layerBytes,\n      shadowBytes,\n      noiseBytes,\n      atmosphereBytes,\n      totalBytes,\n      totalMiB: totalBytes / (1024 * 1024)\n    };\n  }\n  function resolveSkyProfile(profile, tierOrLayers = 1, enabledLayers) {\n    const tier = typeof tierOrLayers === "number" ? tierOrLayers : 1;\n    if (typeof tierOrLayers !== "number") enabledLayers = tierOrLayers;\n    const baseId = typeof profile === "string" ? profile === "rail-compact" ? "rail-compact" : "full" : profile?.id === "rail-compact" ? "rail-compact" : "full";\n    const base = baseId === "full" && tier === 2 ? FULL_SKY_PROFILE_2X : SKY_QUALITY_PROFILES[baseId];\n    const builtin = profile === FULL_SKY_PROFILE || profile === FULL_SKY_PROFILE_2X || profile === RAIL_COMPACT_SKY_PROFILE;\n    const overrides = typeof profile === "object" && profile && !builtin ? profile : void 0;\n    const layers = (overrides?.layers ?? base.layers).map((layer) => ({\n      ...layer,\n      el: [layer.el[0], layer.el[1]],\n      period: layer.period || layer.periodDeg * DEG3\n    }));\n    const merged = {\n      id: baseId,\n      tier: base.tier,\n      ambientTilesPerSec: overrides?.ambientTilesPerSec ?? base.ambientTilesPerSec,\n      layers,\n      shadowSize: Math.max(32, Math.floor(overrides?.shadowSize ?? base.shadowSize)),\n      shadowExtentM: Math.max(500, Number(overrides?.shadowExtentM ?? base.shadowExtentM)),\n      noiseSize: Math.max(16, Math.floor(overrides?.noiseSize ?? base.noiseSize)),\n      burstTiles: Math.max(1, Math.floor(overrides?.burstTiles ?? base.burstTiles)),\n      maxFadesPerFrame: Math.max(1, Math.floor(overrides?.maxFadesPerFrame ?? base.maxFadesPerFrame)),\n      amortizePreview: overrides?.amortizePreview ?? base.amortizePreview,\n      precipCount: Math.max(0, Math.floor(overrides?.precipCount ?? base.precipCount)),\n      maxDpr: Math.max(0.5, Number(overrides?.maxDpr ?? base.maxDpr)),\n      maxBackingPixels: Math.max(64e3, Math.floor(overrides?.maxBackingPixels ?? base.maxBackingPixels))\n    };\n    const { enabledLayers: canonicalLayers, enabledMask } = normalizeEnabledLayers(enabledLayers);\n    const vram = estimateSkyVramBytes(merged, canonicalLayers);\n    return {\n      ...merged,\n      enabledLayers: canonicalLayers,\n      enabledMask,\n      vram\n    };\n  }\n\n  // src/scenery/sky-presets.ts\n  var SKY_STYLES = Object.freeze({\n    realistic: { id: "realistic", label: "\\uC2E4\\uC0AC", weights: [1, 0, 0] },\n    dramatic: { id: "dramatic", label: "\\uB4DC\\uB77C\\uB9C8\\uD2F1", weights: [0, 1, 0] },\n    painterly: { id: "painterly", label: "\\uD68C\\uD654\\uD48D", weights: [0, 0, 1] }\n  });\n  var SKY_ARCHETYPES = Object.freeze({\n    auto: { id: "auto", label: "\\uC790\\uB3D9(\\uC2DC\\uB4DC)" },\n    close_overhang: { id: "close_overhang", label: "\\uADFC\\uACBD \\uBAA8\\uB8E8\\uC6B4" },\n    mid_sky_towers: { id: "mid_sky_towers", label: "\\uC911\\uC0C1\\uCE35 \\uBB49\\uAC8C\\uC6B4" },\n    mega_anvil: { id: "mega_anvil", label: "\\uAC70\\uB300 \\uBAA8\\uB8E8\\uC6B4" },\n    cumulus_street: { id: "cumulus_street", label: "\\uC911\\uC559 \\uAD6C\\uB984\\uAE38" },\n    billowing_wall: { id: "billowing_wall", label: "\\uAD11\\uD3ED \\uBB49\\uAC8C\\uBCBD" },\n    sky_sea_deck: { id: "sky_sea_deck", label: "\\uAD6C\\uB984 \\uBC14\\uB2E4" },\n    flanking_drama: { id: "flanking_drama", label: "\\uBE44\\uB300\\uCE6D \\uC801\\uB780\\uC6B4" },\n    high_cirrus_scattered: { id: "high_cirrus_scattered", label: "\\uC0C1\\uCE35 \\uAD8C\\uC6B4" },\n    alpine_lenticular: { id: "alpine_lenticular", label: "\\uC0B0\\uC545 \\uB80C\\uC988\\uC6B4" }\n  });\n  var CONCRETE_ARCHETYPES = Object.freeze([\n    "close_overhang",\n    "mid_sky_towers",\n    "mega_anvil",\n    "cumulus_street",\n    "billowing_wall",\n    "sky_sea_deck",\n    "flanking_drama",\n    "high_cirrus_scattered",\n    "alpine_lenticular"\n  ]);\n  var WEATHER_ARCHETYPE_POOLS = Object.freeze({\n    clear: ["mid_sky_towers", "high_cirrus_scattered", "alpine_lenticular", "cumulus_street", "flanking_drama"],\n    partly_cloudy: CONCRETE_ARCHETYPES,\n    overcast: ["close_overhang", "sky_sea_deck", "billowing_wall", "mega_anvil", "cumulus_street"],\n    fog: ["sky_sea_deck", "high_cirrus_scattered", "alpine_lenticular", "billowing_wall"],\n    rain: ["close_overhang", "billowing_wall", "sky_sea_deck", "mega_anvil", "flanking_drama"],\n    thunderstorm: ["close_overhang", "mega_anvil", "billowing_wall", "flanking_drama"],\n    snow: ["sky_sea_deck", "billowing_wall", "alpine_lenticular", "cumulus_street"]\n  });\n  function defaultDailySeed(date = /* @__PURE__ */ new Date()) {\n    const y = date.getFullYear();\n    const m = date.getMonth() + 1;\n    const d = date.getDate();\n    return y * 1e4 + m * 100 + d;\n  }\n  function normalizeSeed(value) {\n    const n = Math.trunc(Number(value));\n    if (!Number.isFinite(n)) return defaultDailySeed();\n    const u = (Math.abs(n) >>> 0) % 2147483647;\n    return u === 0 ? 1 : u;\n  }\n  function hashSeed(seed, salt = 0) {\n    let h = (seed >>> 0 ^ salt >>> 0 ^ 2654435769) >>> 0;\n    h = Math.imul(h ^ h >>> 16, 2246822507) >>> 0;\n    h = Math.imul(h ^ h >>> 13, 3266489909) >>> 0;\n    return (h ^ h >>> 16) >>> 0;\n  }\n  function weatherSalt(weather) {\n    let h = 2166136261 >>> 0;\n    const s = String(weather || "partly_cloudy");\n    for (let i = 0; i < s.length; i++) {\n      h ^= s.charCodeAt(i);\n      h = Math.imul(h, 16777619) >>> 0;\n    }\n    return h;\n  }\n  function resolveArchetype(seed, archetype, weather) {\n    if (typeof archetype === "string" && archetype !== "auto" && SKY_ARCHETYPES[archetype]) {\n      return archetype;\n    }\n    const pool = WEATHER_ARCHETYPE_POOLS[weather] || CONCRETE_ARCHETYPES;\n    const idx = hashSeed(seed, weatherSalt(weather)) % pool.length;\n    return pool[idx];\n  }\n  function seedOffsetsFor(seed) {\n    const rng = mulberry32(hashSeed(seed, 5370206));\n    return {\n      uv: [rng(), rng(), rng()],\n      azPhase: rng() * TAU,\n      macroPhase: [rng() * 14 - 7, rng() * 14 - 7],\n      puff2: [Math.round((rng() - 0.5) * 9e3), Math.round((rng() - 0.5) * 9e3)],\n      puff3: [Math.round((rng() - 0.5) * 9e3), Math.round((rng() - 0.5) * 9e3)]\n    };\n  }\n  function archetypeTraits(resolvedArch, coverage, weather) {\n    const cov = clamp(coverage, 0, 1);\n    let coalesce = smoothstep(0.4, 0.94, cov);\n    let deckBoost = 0;\n    let cirrusBoost = 1;\n    let bankScale = 1;\n    if (resolvedArch === "close_overhang") {\n      deckBoost = 0.1;\n      cirrusBoost = 1.12;\n      bankScale = 0.75;\n    } else if (resolvedArch === "mid_sky_towers") {\n      cirrusBoost = 1.25;\n      bankScale = 0.55;\n    } else if (resolvedArch === "sky_sea_deck") {\n      deckBoost = 0.72;\n      coalesce = clamp(coalesce + 0.24, 0, 1);\n      bankScale = 1.25;\n    } else if (resolvedArch === "billowing_wall") {\n      deckBoost = 0.34;\n      coalesce = clamp(coalesce + 0.16, 0, 1);\n      bankScale = 1.2;\n    } else if (resolvedArch === "mega_anvil") {\n      deckBoost = 0.14;\n      cirrusBoost = 1.15;\n      bankScale = 0.92;\n    } else if (resolvedArch === "cumulus_street") {\n      deckBoost = 0.12;\n      cirrusBoost = 0.95;\n      bankScale = 0.85;\n    } else if (resolvedArch === "flanking_drama") {\n      deckBoost = 0.08;\n      cirrusBoost = 1.05;\n      bankScale = 0.78;\n    } else if (resolvedArch === "high_cirrus_scattered") {\n      deckBoost = 0;\n      cirrusBoost = 2.15;\n      bankScale = 0.48;\n    } else if (resolvedArch === "alpine_lenticular") {\n      deckBoost = 0.06;\n      cirrusBoost = 1.32;\n      bankScale = 0.58;\n    }\n    if (weather === "overcast" || weather === "rain" || weather === "thunderstorm") {\n      coalesce = clamp(coalesce + 0.22, 0, 1);\n      deckBoost = Math.max(deckBoost, 0.42);\n    } else if (weather === "snow") {\n      coalesce = clamp(coalesce + 0.18, 0, 1);\n      deckBoost = Math.max(deckBoost, 0.38);\n    }\n    return { deckBoost, coalesce, cirrusBoost, bankScale };\n  }\n  var WEATHER_MODES = Object.freeze({\n    clear: {\n      id: "clear",\n      label: "\\uB9D1\\uC74C",\n      preset: "summer",\n      coverage: 0.16,\n      cloudBaseM: 1550,\n      windSpeed: 4.5,\n      windAngleDeg: 58,\n      haze: 0.78,\n      overcast: 0,\n      fogBoost: 0,\n      wetness: 0,\n      snowCover: 0,\n      precipType: 0,\n      precipIntensity: 0,\n      visibilityKm: 32\n    },\n    partly_cloudy: {\n      id: "partly_cloudy",\n      label: "\\uAD6C\\uB984 \\uC870\\uAE08",\n      preset: "summer",\n      coverage: 0.38,\n      cloudBaseM: 1250,\n      windSpeed: 7.5,\n      windAngleDeg: 64,\n      haze: 1,\n      overcast: 0,\n      fogBoost: 0,\n      wetness: 0,\n      snowCover: 0,\n      precipType: 0,\n      precipIntensity: 0,\n      visibilityKm: 20\n    },\n    overcast: {\n      id: "overcast",\n      label: "\\uD750\\uB9BC",\n      preset: "storm",\n      coverage: 0.88,\n      cloudBaseM: 940,\n      windSpeed: 8.5,\n      windAngleDeg: 52,\n      haze: 1.32,\n      overcast: 0.86,\n      fogBoost: 0.14,\n      wetness: 0.14,\n      snowCover: 0,\n      precipType: 0,\n      precipIntensity: 0,\n      visibilityKm: 9\n    },\n    fog: {\n      id: "fog",\n      label: "\\uC548\\uAC1C",\n      preset: "breeze",\n      coverage: 0.62,\n      cloudBaseM: 860,\n      windSpeed: 2.4,\n      windAngleDeg: 40,\n      haze: 1.85,\n      overcast: 0.62,\n      fogBoost: 0.92,\n      wetness: 0.36,\n      snowCover: 0,\n      precipType: 0,\n      precipIntensity: 0,\n      visibilityKm: 0.8\n    },\n    rain: {\n      id: "rain",\n      label: "\\uBE44",\n      preset: "storm",\n      coverage: 0.92,\n      cloudBaseM: 820,\n      windSpeed: 12.5,\n      windAngleDeg: 56,\n      haze: 1.3,\n      overcast: 0.9,\n      fogBoost: 0.16,\n      wetness: 0.92,\n      snowCover: 0,\n      precipType: 1,\n      precipIntensity: 0.86,\n      visibilityKm: 4.2\n    },\n    thunderstorm: {\n      id: "thunderstorm",\n      label: "\\uB1CC\\uC6B0",\n      preset: "storm",\n      coverage: 0.96,\n      cloudBaseM: 760,\n      windSpeed: 22,\n      windAngleDeg: 46,\n      haze: 1.42,\n      overcast: 0.96,\n      fogBoost: 0.22,\n      wetness: 1,\n      snowCover: 0,\n      precipType: 1,\n      precipIntensity: 1,\n      visibilityKm: 2.4\n    },\n    snow: {\n      id: "snow",\n      label: "\\uB208",\n      preset: "storm",\n      coverage: 0.88,\n      cloudBaseM: 880,\n      windSpeed: 6.2,\n      windAngleDeg: 62,\n      haze: 1.28,\n      overcast: 0.8,\n      fogBoost: 0.2,\n      wetness: 0.12,\n      snowCover: 0.82,\n      precipType: 2,\n      precipIntensity: 0.92,\n      visibilityKm: 3\n    }\n  });\n  var SEASONS = Object.freeze({\n    spring: { id: "spring", numId: 0, label: "\\uBD04", tint: [0.95, 1.13, 0.86], baseSnow: 0 },\n    summer: { id: "summer", numId: 1, label: "\\uC5EC\\uB984", tint: [1, 1, 1], baseSnow: 0 },\n    autumn: { id: "autumn", numId: 2, label: "\\uAC00\\uC744", tint: [1.26, 0.88, 0.58], baseSnow: 0 },\n    winter: { id: "winter", numId: 3, label: "\\uACA8\\uC6B8", tint: [0.88, 0.91, 0.95], baseSnow: 0.68 }\n  });\n  var TOD_MODES = Object.freeze({\n    dawn: { id: "dawn", label: "\\uC0C8\\uBCBD", basePreset: "alpine-dawn", sunElevationDeg: 11, sunAzimuthDeg: 62, nightFactor: 0.08 },\n    day: { id: "day", label: "\\uB0AE", basePreset: "summer", sunElevationDeg: 44, sunAzimuthDeg: -48, nightFactor: 0 },\n    golden: { id: "golden", label: "\\uB178\\uC744", basePreset: "sunset", sunElevationDeg: 8, sunAzimuthDeg: -22, nightFactor: 0.04 },\n    blue: { id: "blue", label: "\\uBC24", basePreset: "blue", sunElevationDeg: 24, sunAzimuthDeg: -26, nightFactor: 1 }\n  });\n  function wmoToWeatherState(wmoCode, overrides = {}) {\n    const code = Number(wmoCode);\n    let weather = "partly_cloudy";\n    let precipitationIntensity;\n    let coverage;\n    if (code === 0) {\n      weather = "clear";\n    } else if (code === 1 || code === 2) {\n      weather = "partly_cloudy";\n      coverage = code === 1 ? 0.24 : 0.42;\n    } else if (code === 3) {\n      weather = "overcast";\n    } else if (code === 45 || code === 48) {\n      weather = "fog";\n    } else if ([51, 53, 55, 56, 57].includes(code)) {\n      weather = "rain";\n      precipitationIntensity = code === 51 ? 0.38 : code === 53 ? 0.5 : 0.62;\n    } else if ([61, 63, 65, 66, 67, 80, 81, 82].includes(code)) {\n      weather = "rain";\n      precipitationIntensity = [61, 80].includes(code) ? 0.56 : [65, 67, 82].includes(code) ? 0.96 : 0.8;\n    } else if ([71, 73, 75, 77, 85, 86].includes(code)) {\n      weather = "snow";\n      precipitationIntensity = [71, 77, 85].includes(code) ? 0.58 : [75, 86].includes(code) ? 1 : 0.84;\n    } else if ([95, 96, 99].includes(code)) {\n      weather = "thunderstorm";\n      precipitationIntensity = code === 95 ? 0.92 : 1;\n    }\n    const out = { weather, wmoCode: Number.isFinite(code) ? code : 2 };\n    if (coverage !== void 0) out.coverage = coverage;\n    if (precipitationIntensity !== void 0) out.precipitationIntensity = precipitationIntensity;\n    if (overrides && typeof overrides === "object") Object.assign(out, overrides);\n    return out;\n  }\n  var PRESET_DATA = {\n    summer: {\n      label: "\\uC5EC\\uB984 \\uBB49\\uAC8C\\uAD6C\\uB984",\n      sunElev: 44,\n      sunAz: -48,\n      windSpeed: 7.5,\n      windAngle: 64,\n      coverage: 0.34,\n      base: 1250,\n      haze: 1,\n      exposure: 0.76,\n      fogDensity: 95e-6,\n      puffRadius: 700,\n      aspect: 0.95,\n      heroAmp: 900,\n      localAmp: 420,\n      viewSigma: 0.016,\n      lightSigma: 45e-4,\n      shadowSigma: 52e-4,\n      hazePerM: 1 / 52e3,\n      zenith: [0.012, 0.082, 0.44],\n      mid: [0.048, 0.26, 0.82],\n      horizon: [0.54, 0.76, 0.96],\n      hazeColor: [0.58, 0.77, 0.96],\n      cloudSun: [2.5, 2.38, 2.14],\n      ambTop: [0.4, 0.54, 0.94],\n      ambBottom: [0.15, 0.18, 0.42],\n      bounce: [0.07, 0.14, 0.18],\n      sunGlow: [1.55, 1.45, 1.25],\n      sunDisk: 24,\n      silver: 0.95,\n      shafts: 0,\n      cirrus: 0.48,\n      bank: 0.78,\n      mist: 0.16,\n      veil: 0.26,\n      nearSun: 0.85,\n      sunColor: [5.4, 5.1, 4.6],\n      ambientSky: [0.34, 0.49, 0.82]\n    },\n    sunset: {\n      label: "\\uB178\\uC744 \\uC11D\\uC591",\n      sunElev: 8,\n      sunAz: -22,\n      windSpeed: 5.5,\n      windAngle: 72,\n      coverage: 0.36,\n      base: 1300,\n      haze: 1.15,\n      exposure: 0.82,\n      fogDensity: 125e-6,\n      puffRadius: 680,\n      aspect: 0.95,\n      heroAmp: 850,\n      localAmp: 400,\n      viewSigma: 0.016,\n      lightSigma: 45e-4,\n      shadowSigma: 52e-4,\n      hazePerM: 1 / 4e4,\n      zenith: [0.022, 0.032, 0.13],\n      mid: [0.3, 0.11, 0.23],\n      horizon: [1.32, 0.55, 0.22],\n      hazeColor: [1.05, 0.52, 0.27],\n      cloudSun: [3.05, 1.44, 0.48],\n      ambTop: [0.34, 0.22, 0.46],\n      ambBottom: [0.18, 0.1, 0.26],\n      bounce: [0.16, 0.11, 0.16],\n      sunGlow: [2.5, 1.25, 0.44],\n      sunDisk: 22,\n      silver: 1.25,\n      shafts: 0.16,\n      cirrus: 0.58,\n      bank: 0.92,\n      mist: 0.26,\n      veil: 0.22,\n      nearSun: 0.44,\n      sunColor: [6.8, 3.3, 1.35],\n      ambientSky: [0.34, 0.25, 0.4]\n    },\n    breeze: {\n      label: "\\uC624\\uD6C4 \\uC0B0\\uB4E4\\uBC14\\uB78C",\n      sunElev: 54,\n      sunAz: 56,\n      windSpeed: 12.5,\n      windAngle: 76,\n      coverage: 0.48,\n      base: 1150,\n      haze: 0.9,\n      exposure: 0.78,\n      fogDensity: 85e-6,\n      puffRadius: 640,\n      aspect: 1,\n      heroAmp: 600,\n      localAmp: 400,\n      viewSigma: 0.016,\n      lightSigma: 45e-4,\n      shadowSigma: 52e-4,\n      hazePerM: 1 / 56e3,\n      zenith: [0.02, 0.13, 0.54],\n      mid: [0.07, 0.35, 0.9],\n      horizon: [0.58, 0.82, 0.98],\n      hazeColor: [0.62, 0.81, 0.98],\n      cloudSun: [2.58, 2.52, 2.4],\n      ambTop: [0.46, 0.6, 0.96],\n      ambBottom: [0.21, 0.27, 0.52],\n      bounce: [0.08, 0.15, 0.22],\n      sunGlow: [1.45, 1.4, 1.3],\n      sunDisk: 24,\n      silver: 0.9,\n      shafts: 0,\n      cirrus: 0.36,\n      bank: 0.55,\n      mist: 0.14,\n      veil: 0,\n      nearSun: 0.95,\n      sunColor: [5.5, 5.3, 4.9],\n      ambientSky: [0.38, 0.55, 0.86]\n    },\n    storm: {\n      label: "\\uC18C\\uB098\\uAE30 \\uC804",\n      sunElev: 26,\n      sunAz: -34,\n      windSpeed: 16,\n      windAngle: 44,\n      coverage: 0.58,\n      base: 960,\n      haze: 1.35,\n      exposure: 0.72,\n      fogDensity: 145e-6,\n      puffRadius: 760,\n      aspect: 1.05,\n      heroAmp: 1100,\n      localAmp: 440,\n      viewSigma: 0.018,\n      lightSigma: 68e-4,\n      shadowSigma: 6e-3,\n      hazePerM: 1 / 3e4,\n      zenith: [0.025, 0.042, 0.125],\n      mid: [0.08, 0.13, 0.26],\n      horizon: [0.35, 0.42, 0.54],\n      hazeColor: [0.32, 0.39, 0.51],\n      cloudSun: [1.52, 1.5, 1.5],\n      ambTop: [0.18, 0.24, 0.42],\n      ambBottom: [0.036, 0.052, 0.14],\n      bounce: [0.03, 0.05, 0.09],\n      sunGlow: [1.55, 1.48, 1.4],\n      sunDisk: 16,\n      silver: 0.78,\n      shafts: 0.22,\n      cirrus: 0.22,\n      bank: 0.95,\n      mist: 0.32,\n      veil: 0,\n      nearSun: 0.4,\n      sunColor: [4.2, 4.1, 3.9],\n      ambientSky: [0.19, 0.24, 0.38]\n    },\n    "alpine-dawn": {\n      label: "\\uC54C\\uD504\\uC2A4 \\uC5EC\\uBA85",\n      sunElev: 12,\n      sunAz: 62,\n      windSpeed: 4.5,\n      windAngle: -54,\n      coverage: 0.28,\n      base: 1450,\n      haze: 1.1,\n      exposure: 0.84,\n      fogDensity: 118e-6,\n      puffRadius: 650,\n      aspect: 0.88,\n      heroAmp: 760,\n      localAmp: 360,\n      viewSigma: 0.015,\n      lightSigma: 42e-4,\n      shadowSigma: 46e-4,\n      hazePerM: 1 / 44e3,\n      zenith: [0.018, 0.042, 0.17],\n      mid: [0.16, 0.15, 0.34],\n      horizon: [1.05, 0.62, 0.46],\n      hazeColor: [0.76, 0.58, 0.56],\n      cloudSun: [2.85, 1.82, 1.18],\n      ambTop: [0.3, 0.34, 0.62],\n      ambBottom: [0.14, 0.13, 0.3],\n      bounce: [0.11, 0.1, 0.16],\n      sunGlow: [2.25, 1.48, 0.92],\n      sunDisk: 20,\n      silver: 1.15,\n      shafts: 0.12,\n      cirrus: 0.72,\n      bank: 0.62,\n      mist: 0.24,\n      veil: 0.34,\n      nearSun: 0.55,\n      sunColor: [6.2, 4.1, 2.65],\n      ambientSky: [0.28, 0.33, 0.54]\n    },\n    blue: {\n      label: "\\uBE14\\uB8E8\\uC544\\uC6CC \\xB7 \\uBC24",\n      sunElev: 24,\n      sunAz: -26,\n      windSpeed: 4.5,\n      windAngle: 58,\n      coverage: 0.3,\n      base: 1400,\n      haze: 1.05,\n      exposure: 0.92,\n      fogDensity: 125e-6,\n      puffRadius: 680,\n      aspect: 0.92,\n      heroAmp: 820,\n      localAmp: 380,\n      viewSigma: 0.015,\n      lightSigma: 44e-4,\n      shadowSigma: 5e-3,\n      hazePerM: 1 / 46e3,\n      zenith: [35e-4, 0.01, 0.044],\n      mid: [0.012, 0.032, 0.105],\n      horizon: [0.055, 0.095, 0.215],\n      hazeColor: [0.052, 0.088, 0.185],\n      cloudSun: [0.22, 0.32, 0.56],\n      ambTop: [0.055, 0.09, 0.195],\n      ambBottom: [0.016, 0.026, 0.068],\n      bounce: [0.012, 0.022, 0.042],\n      sunGlow: [0.24, 0.34, 0.58],\n      sunDisk: 3.2,\n      silver: 0.68,\n      shafts: 0,\n      cirrus: 0.42,\n      bank: 0.58,\n      mist: 0.24,\n      veil: 0.18,\n      nearSun: 0.55,\n      sunColor: [0.68, 0.92, 1.48],\n      ambientSky: [0.075, 0.125, 0.255]\n    }\n  };\n  var SKY_PRESETS = Object.fromEntries(Object.entries(PRESET_DATA).filter(([id]) => id !== "blue").map(([id, P]) => [id, {\n    id,\n    label: P.label,\n    sunElevationDeg: P.sunElev,\n    sunAzimuthDeg: P.sunAz,\n    windSpeed: P.windSpeed,\n    windAngleDeg: P.windAngle,\n    coverage: P.coverage,\n    cloudBaseM: P.base,\n    haze: P.haze\n  }]));\n  var PUFF_LAYERS = {\n    2: {\n      fs: 1,\n      seed: [0, 0],\n      slice: 0.83,\n      cov: 1.05,\n      rings: [[4400, 11e3, 8e3, 2200], [11e3, 18e3, 14e3, 2400], [18e3, 29e3, 21500, 6200]]\n    },\n    3: {\n      fs: 2,\n      seed: [1700, 2900],\n      slice: 0.29,\n      cov: 0.72,\n      rings: [[1600, 3800, 2500, 900], [3800, 7400, 5e3, 1800]]\n    }\n  };\n  for (const [index, cfg] of Object.entries(PUFF_LAYERS)) {\n    const P = LAYERS[Number(index)].period;\n    cfg.ringData = new Float32Array(12);\n    cfg.rings.forEach(([r0, r1, rc, fade], j) => {\n      const cycles = Math.max(1, Math.round(cfg.fs * rc * P / 4e3));\n      cfg.ringData.set([r0, r1, cycles, fade], j * 4);\n    });\n  }\n  var QUALITY = { lite: [52, 5, 1], balanced: [68, 7, 1], high: [86, 8, 1] };\n  var PREVIEW_QUALITY = [28, 3, 0];\n  var MORPH_MODES = ["slow", "normal", "off"];\n  var TILE_W = 64;\n  var TILE_H = 64;\n  var SHADOW_UNIT = 4;\n  var BURST_ORDER = [3, 1, 2, 0, SHADOW_UNIT];\n  var ROUND_ROBIN = [1, SHADOW_UNIT, 2, 0, 3];\n  var MORPH_FADE = { slow: 1.6, normal: 1.2, off: 1.2 };\n  var BURST_FADE = 0.3;\n  var SWEEP_REF_M = 1e3;\n  var RISE_SPEED = 0.85;\n  var SUN_REBAKE_RAD = 4 * DEG;\n  var STATS_WINDOW = 180;\n  var LAYER_TINTS = [[0.35, 1, 0.95], [0.55, 0.8, 1], [0.85, 0.65, 1], [1, 0.62, 0.78]];\n  function computeMoonLighting(sunDir, sunColor, nightFactor, overcast, fogBoost) {\n    const x = 0.1 - sunDir[0] * 0.12, y = 0.36 + sunDir[1] * 0.06, z = -0.82;\n    const length = Math.hypot(x, y, z);\n    const moonDir = [x / length, y / length, z / length];\n    const radiance = smoothstep(0.05, 0.65, nightFactor) * (1 - 0.88 * clamp(overcast, 0, 1)) * Math.exp(-1.3 * Math.max(0, fogBoost));\n    const moonColor = [0.24 * radiance, 0.29 * radiance, 0.38 * radiance];\n    const blend = smoothstep(0.05, 0.5, nightFactor);\n    const keyDir = sunDir.map((v, i) => lerp(v, moonDir[i], blend));\n    const keyLength = Math.hypot(...keyDir);\n    for (let i = 0; i < 3; i++) keyDir[i] /= keyLength;\n    const keyCol = blend === 1 ? moonColor.slice() : sunColor.map((v, i) => lerp(v, moonColor[i], blend));\n    return { moonDir, moonColor, keyDir, keyCol };\n  }\n  function computeSunDirection(elevationDeg, azimuthDeg) {\n    const el = finite(Number(elevationDeg), 44) * DEG;\n    const az = finite(Number(azimuthDeg), -48) * DEG;\n    const ce = Math.cos(el);\n    return [ce * Math.sin(az), Math.sin(el), -ce * Math.cos(az)];\n  }\n  var GRADE_KEYS = [\n    "zenith",\n    "mid",\n    "horizon",\n    "hazeColor",\n    "cloudSun",\n    "ambTop",\n    "ambBottom",\n    "bounce",\n    "sunGlow",\n    "sunColor",\n    "ambientSky"\n  ];\n  var warmth = (e) => smoothstep(30, 3, e);\n  var daylight = (e) => lerp(0.09, 1, smoothstep(-7, 5, e));\n  function mixRGB(a, b, t) {\n    return [lerp(a[0], b[0], t), lerp(a[1], b[1], t), lerp(a[2], b[2], t)];\n  }\n  function scaleRGB(a, s) {\n    return [a[0] * s, a[1] * s, a[2] * s];\n  }\n  function lumaRGB(a) {\n    return a[0] * 0.2126 + a[1] * 0.7152 + a[2] * 0.0722;\n  }\n  function gradePalette(P, elevDeg, envMod) {\n    const isBlue = envMod && envMod.nightFactor > 0.5;\n    const dw = isBlue ? 0 : warmth(elevDeg) - warmth(P.sunElev);\n    const ref = dw >= 0 ? PRESET_DATA.sunset : PRESET_DATA.summer;\n    const w = Math.abs(dw) * 0.85;\n    const dim = isBlue ? 1 : daylight(elevDeg) / daylight(P.sunElev);\n    const out = {};\n    for (const k of GRADE_KEYS) {\n      out[k] = P[k].map((c, i) => Math.max(0, lerp(c, ref[k][i], w) * dim));\n    }\n    out.sunDisk = P.sunDisk * dim;\n    out.exposure = P.exposure;\n    out.fogDensity = P.fogDensity;\n    if (!envMod) return out;\n    const ovc = clamp(envMod.overcast || 0, 0, 1);\n    const fogB = clamp(envMod.fogBoost || 0, 0, 1);\n    const isStorm = envMod.weather === "thunderstorm";\n    const isRain = envMod.weather === "rain" || isStorm;\n    const isSnow = envMod.weather === "snow";\n    const night = clamp(envMod.nightFactor || 0, 0, 1);\n    if (ovc > 0.01) {\n      const dayScale = lerp(1, 0.24, night);\n      const stormDark = isStorm ? 0.58 : isRain ? 0.76 : isSnow ? 1.08 : 0.92;\n      const slateZen = scaleRGB(isSnow ? [0.16, 0.21, 0.3] : [0.1, 0.13, 0.19], dayScale * stormDark);\n      const slateMid = scaleRGB(isSnow ? [0.24, 0.3, 0.4] : [0.16, 0.2, 0.28], dayScale * stormDark);\n      const slateHor = scaleRGB(isSnow ? [0.44, 0.5, 0.6] : [0.3, 0.36, 0.45], dayScale * stormDark);\n      const slateAmbTop = scaleRGB(isSnow ? [0.4, 0.46, 0.56] : [0.22, 0.27, 0.36], dayScale * stormDark);\n      const slateAmbBot = scaleRGB(isSnow ? [0.18, 0.23, 0.32] : [0.075, 0.098, 0.145], dayScale * stormDark);\n      const slateSkyAmb = scaleRGB(isSnow ? [0.38, 0.44, 0.56] : [0.26, 0.32, 0.42], dayScale * (isStorm ? 0.66 : isRain ? 0.82 : 1));\n      out.zenith = mixRGB(out.zenith, slateZen, ovc * 0.88);\n      out.mid = mixRGB(out.mid, slateMid, ovc * 0.88);\n      out.horizon = mixRGB(out.horizon, slateHor, ovc * 0.84);\n      out.hazeColor = mixRGB(out.hazeColor, slateHor, ovc * 0.82);\n      out.ambTop = mixRGB(out.ambTop, slateAmbTop, ovc * 0.85);\n      out.ambBottom = mixRGB(out.ambBottom, slateAmbBot, ovc * 0.88);\n      out.ambientSky = mixRGB(out.ambientSky, slateSkyAmb, ovc * 0.82);\n      const sunMute = lerp(1, isStorm ? 0.14 : isRain ? 0.22 : isSnow ? 0.34 : 0.28, ovc);\n      const lSun = lumaRGB(out.sunColor);\n      const coolSun = [lSun * 0.92, lSun * 0.97, lSun * 1.08];\n      out.sunColor = scaleRGB(mixRGB(out.sunColor, coolSun, ovc * 0.62), sunMute);\n      out.cloudSun = scaleRGB(mixRGB(out.cloudSun, scaleRGB(slateAmbTop, 2.2), ovc * 0.7), lerp(1, isStorm ? 0.32 : 0.52, ovc));\n      out.sunGlow = scaleRGB(out.sunGlow, lerp(1, 0.24, ovc));\n      out.sunDisk *= lerp(1, 0.06, ovc);\n      out.fogDensity *= 1 + ovc * 0.22;\n    }\n    if (fogB > 0.01) {\n      const mistBase = night > 0.5 ? [0.11, 0.16, 0.27] : envMod.tod === "golden" ? [0.84, 0.58, 0.44] : envMod.tod === "dawn" ? [0.72, 0.62, 0.66] : isSnow ? [0.52, 0.58, 0.68] : [0.48, 0.55, 0.64];\n      out.hazeColor = mixRGB(out.hazeColor, mistBase, fogB * 0.76);\n      out.horizon = mixRGB(out.horizon, mistBase, fogB * 0.72);\n      out.ambientSky = mixRGB(out.ambientSky, scaleRGB(mistBase, 0.72), fogB * 0.52);\n      out.sunColor = scaleRGB(out.sunColor, lerp(1, 0.48, fogB));\n      out.sunDisk *= lerp(1, 0.14, fogB);\n      out.fogDensity *= 1 + fogB * 0.45;\n    }\n    if (isStorm) {\n      out.exposure = Math.max(0.64, out.exposure * 0.9);\n    } else if (isSnow) {\n      out.exposure = Math.min(0.84, out.exposure * 0.94);\n    }\n    return out;\n  }\n  function blendPalettes(a, b, t) {\n    const out = {};\n    for (const k of GRADE_KEYS) out[k] = mixRGB(a[k], b[k], t);\n    out.sunDisk = lerp(a.sunDisk, b.sunDisk, t);\n    out.exposure = lerp(a.exposure, b.exposure, t);\n    out.fogDensity = lerp(a.fogDensity, b.fogDensity, t);\n    return out;\n  }\n  function blendTodState(from, to, t, env = {}) {\n    const a = TOD_MODES[from], b = TOD_MODES[to];\n    const pa = gradePalette(PRESET_DATA[a.basePreset], a.sunElevationDeg, { ...env, tod: from, nightFactor: a.nightFactor });\n    const pb = gradePalette(PRESET_DATA[b.basePreset], b.sunElevationDeg, { ...env, tod: to, nightFactor: b.nightFactor });\n    const palette = blendPalettes(pa, pb, t);\n    return {\n      palette,\n      sunElevationDeg: lerp(a.sunElevationDeg, b.sunElevationDeg, t),\n      sunAzimuthDeg: a.sunAzimuthDeg + (((b.sunAzimuthDeg - a.sunAzimuthDeg) % 360 + 540) % 360 - 180) * t,\n      nightFactor: lerp(a.nightFactor, b.nightFactor, t),\n      exposure: palette.exposure,\n      fogDensity: palette.fogDensity,\n      starAmt: lerp(a.nightFactor, b.nightFactor, t),\n      bloom: lerp(pa.sunDisk, pb.sunDisk, t),\n      sunIntensity: lerp(lumaRGB(pa.sunColor), lumaRGB(pb.sunColor), t)\n    };\n  }\n\n  // src/scenery/sky-tier.ts\n  var TIER_PROMOTE_PIXELS = 29e5;\n  var TIER_DEMOTE_PIXELS = 24e5;\n  var TIER_HOLD_MS = 1500;\n  var TIER_MIN_GL_SIZE = 4096;\n  function supportsHiResTier(gl) {\n    const dims = gl.getParameter(gl.MAX_VIEWPORT_DIMS);\n    const size = Number(gl.getParameter(gl.MAX_TEXTURE_SIZE));\n    if (!dims || typeof dims !== "object" || !("0" in dims) || !("1" in dims)) return false;\n    return size >= TIER_MIN_GL_SIZE && Number(dims[0]) >= TIER_MIN_GL_SIZE && Number(dims[1]) >= TIER_MIN_GL_SIZE;\n  }\n  function selectInitialTier(cssW, cssH, dpr, supported) {\n    return supported && cssW * cssH * dpr * dpr >= TIER_PROMOTE_PIXELS ? 2 : 1;\n  }\n  function evaluateTierCandidate(currentTier, cssW, cssH, dpr, supported) {\n    if (!supported) return 1;\n    const pixels2 = cssW * cssH * dpr * dpr;\n    return currentTier === 1 ? pixels2 >= TIER_PROMOTE_PIXELS ? 2 : 1 : pixels2 <= TIER_DEMOTE_PIXELS ? 1 : 2;\n  }\n  function createUnitTargets(gl, profile, index) {\n    const shadow = index === SHADOW_UNIT;\n    const spec = shadow ? void 0 : profile.layers[index];\n    const w = shadow ? profile.shadowSize : spec.w, h = shadow ? profile.shadowSize : spec.h;\n    const cols = Math.ceil(w / TILE_W), rows = Math.ceil(h / TILE_H);\n    const targets = [];\n    try {\n      const allocate = (halfFloat2) => {\n        for (let i = 0; i < 3; i++) targets.push(makeTarget(gl, w, h, gl.REPEAT, shadow ? gl.REPEAT : gl.CLAMP_TO_EDGE, halfFloat2));\n      };\n      const halfFloat = !shadow && !!(gl.getExtension("EXT_color_buffer_float") || gl.getExtension("EXT_color_buffer_half_float"));\n      if (halfFloat) {\n        try {\n          allocate(true);\n        } catch {\n          for (const target of targets) {\n            gl.deleteFramebuffer(target.fbo);\n            gl.deleteTexture(target.tex);\n          }\n          targets.length = 0;\n        }\n      }\n      if (targets.length === 0) allocate(false);\n      return {\n        index,\n        spec,\n        w,\n        h,\n        cols,\n        rows,\n        totalTiles: cols * rows,\n        texelRad: spec?.texelRad ?? 0,\n        A: targets[0],\n        B: targets[1],\n        S: targets[2],\n        fade: 1,\n        fadeDur: 1,\n        stage: null,\n        snap: null,\n        pendingPromote: false,\n        pendingBurst: false,\n        burstFade: false,\n        pendingFadeDur: 0,\n        pendingSnap: null\n      };\n    } catch (error) {\n      for (const target of targets) {\n        gl.deleteFramebuffer(target.fbo);\n        gl.deleteTexture(target.tex);\n      }\n      throw error;\n    }\n  }\n  function reallocateUnitTargets(gl, res, profile) {\n    const replacements = [];\n    try {\n      for (const unit of res.units) if (unit) replacements.push(createUnitTargets(gl, profile, unit.index));\n    } catch (error) {\n      for (const unit of replacements) for (const t of [unit.A, unit.B, unit.S]) {\n        gl.deleteFramebuffer(t.fbo);\n        gl.deleteTexture(t.tex);\n      }\n      throw error;\n    }\n    for (const target of res.targets) {\n      gl.deleteFramebuffer(target.fbo);\n      gl.deleteTexture(target.tex);\n    }\n    res.targets = [];\n    for (const next of replacements) {\n      Object.assign(res.units[next.index], next);\n      res.targets.push(next.A, next.B, next.S);\n    }\n    res.profile = allocatedProfile(profile, res);\n  }\n  function allocatedProfile(profile, res) {\n    return { ...profile, vram: estimateSkyVramBytes(\n      profile,\n      profile.enabledLayers,\n      res.units.map((unit) => !!unit?.B.halfFloat),\n      res.air.view.halfFloat\n    ) };\n  }\n  function warmUpUnit(gl, unit, snap, setupUnit) {\n    const maxWidth = unit.index === SHADOW_UNIT ? 128 : unit.index === 0 ? 256 : 512;\n    const w = Math.min(unit.w, maxWidth);\n    const h = Math.max(1, Math.round(unit.h * w / unit.w));\n    const texelRad = unit.texelRad * unit.w / w;\n    unit.B.snapshot = snap;\n    const upscale = w !== unit.w || h !== unit.h;\n    setupUnit(unit, snap, PREVIEW_QUALITY, { w, h, texelRad });\n    gl.bindFramebuffer(gl.FRAMEBUFFER, upscale ? unit.S.fbo : unit.B.fbo);\n    gl.viewport(0, 0, w, h);\n    gl.enable(gl.SCISSOR_TEST);\n    try {\n      for (let y = 0; y < h; y += TILE_H) {\n        gl.scissor(0, y, w, Math.min(TILE_H, h - y));\n        gl.drawArrays(gl.TRIANGLES, 0, 3);\n      }\n      gl.disable(gl.SCISSOR_TEST);\n      if (upscale) {\n        gl.bindFramebuffer(gl.READ_FRAMEBUFFER, unit.S.fbo);\n        gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, unit.B.fbo);\n        gl.blitFramebuffer(0, 0, w, h, 0, 0, unit.w, unit.h, gl.COLOR_BUFFER_BIT, gl.LINEAR);\n      }\n    } finally {\n      gl.disable(gl.SCISSOR_TEST);\n      gl.bindFramebuffer(gl.READ_FRAMEBUFFER, null);\n      gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, null);\n    }\n    return w * h;\n  }\n\n  // src/scenery/gallery-atmosphere.ts\n  var GALLERY_NOISE = `\nfloat mHash(vec2 p) {\n  uvec2 q = uvec2(ivec2(floor(p)) + ivec2(16777216)) * uvec2(1597334673u, 3812015801u);\n  uint n = (q.x ^ q.y) * 1597334673u;\n  return float(n >> 8u) * (1.0 / 16777216.0);\n}\nfloat mVnoise(vec2 p) {\n  vec2 i = floor(p);\n  vec2 f = p - i;\n  vec2 u = f * f * (3.0 - 2.0 * f);\n  return mix(mix(mHash(i), mHash(i + vec2(1.0, 0.0)), u.x),\n             mix(mHash(i + vec2(0.0, 1.0)), mHash(i + vec2(1.0, 1.0)), u.x), u.y);\n}\n`;\n  var GALLERY_LIGHT = `\n${GALLERY_NOISE}\nvec3 galleryGrade(vec3 hdr) {\n  float night = uAtmosphereExt.z;\n  vec3 x = max(hdr, vec3(0.0)) * uSkyTint.w;\n  float l = dot(x, SKY_LUMA);\n  x = mix(vec3(l), x, 1.04 + 0.08 * uStyleWeights.y - 0.12 * night);\n  x = max(x, vec3(0.0)) * (1.0 + 0.08 * uStyleWeights.z);\n  // Monotonic shoulder, even for the brightest sun glints.\n  vec3 c = (x * (2.2 * x + 0.11)) / (x * (2.2 * x + 0.68) + 0.15);\n  c += vec3(0.002, 0.005, 0.011) / (1.0 + 8.0 * l);\n  float grain = fract(52.982 * fract(dot(gl_FragCoord.xy, vec2(0.06711, 0.00584))));\n  return clamp(sqrt(c) + (grain - 0.5) / 255.0, 0.0, 1.0);\n}\n\n`;\n  var GALLERY_BACKDROP = `#version 300 es\nprecision highp float;\nprecision highp int;\n${SKY_BASE_GLSL}\n${GALLERY_LIGHT}\n\nuniform vec3 uCamForward, uCamRight, uCamUp;\nuniform vec2 uCamTan;\nin vec2 vNdc;\nout vec4 oFrag;\n\nvoid main() {\n  vec3 d = normalize(uCamForward + uCamRight * vNdc.x * uCamTan.x + uCamUp * vNdc.y * uCamTan.y);\n  oFrag = vec4(galleryGrade(sampleBakedSky(d)), 1.0);\n}`;\n  var GALLERY_DISPLAY = {\n    backdropFragment: GALLERY_BACKDROP,\n    precipVertex: precipitationVertex({ rainLength: 0.37, rainOpacity: 0.68, snowSize: 0.81 })\n  };\n\n  // src/scenery/sky-atmosphere.ts\n  function makeAtmosphere(gl) {\n    function allocate(half) {\n      const targets = [];\n      function target(w, h) {\n        const t = makeTarget(gl, w, h, gl.CLAMP_TO_EDGE, gl.CLAMP_TO_EDGE, half);\n        targets.push(t);\n        return t;\n      }\n      try {\n        return { trans: target(128, 48), multi: target(32, 16), view: target(192, 128), staged: target(192, 128) };\n      } catch (error) {\n        for (const t of targets) {\n          gl.deleteFramebuffer(t.fbo);\n          gl.deleteTexture(t.tex);\n        }\n        if (!half) throw error;\n      }\n    }\n    if (gl.getExtension("EXT_color_buffer_float") || gl.getExtension("EXT_color_buffer_half_float")) {\n      const targets = allocate(true);\n      if (targets) return targets;\n    }\n    return allocate(false);\n  }\n  function matchesAtmosphere(t, sunY, haze, cover, night) {\n    const stored = t.snapshot;\n    return !!stored && Math.abs(stored.sunW[1] - sunY) < 1e-4 && stored.atmosphere[0] === haze && stored.atmosphere[1] === cover && stored.atmosphere[2] === night;\n  }\n  function updateAtmosphere(gl, res, snap, staged) {\n    const { trans, multi, view, staged: scratch } = res.air;\n    const [haze, cover, night] = snap.atmosphere;\n    if (matchesAtmosphere(view, snap.sunW[1], haze, cover, night)) return view;\n    if (staged && matchesAtmosphere(scratch, snap.sunW[1], haze, cover, night)) return scratch;\n    function pass(p, t) {\n      gl.useProgram(p.program);\n      gl.uniform3fv(p.u.uAir, snap.atmosphere);\n      if (p.u.uTrans) gl.uniform1i(p.u.uTrans, 0);\n      if (p.u.uMulti) gl.uniform1i(p.u.uMulti, 1);\n      if (p.u.uSunY) gl.uniform1f(p.u.uSunY, snap.sunW[1]);\n      if (p.u.uEncoded) gl.uniform1f(p.u.uEncoded, t.halfFloat ? 0 : 1);\n      gl.bindFramebuffer(gl.FRAMEBUFFER, t.fbo);\n      gl.viewport(0, 0, t.w, t.h);\n      gl.drawArrays(gl.TRIANGLES, 0, 3);\n      t.snapshot = snap;\n    }\n    gl.activeTexture(gl.TEXTURE0);\n    if (trans.snapshot?.atmosphere[0] !== haze) {\n      pass(res.transmittance, trans);\n      gl.bindTexture(gl.TEXTURE_2D, trans.tex);\n      pass(res.multiple, multi);\n    }\n    gl.bindTexture(gl.TEXTURE_2D, trans.tex);\n    gl.activeTexture(gl.TEXTURE1);\n    gl.bindTexture(gl.TEXTURE_2D, multi.tex);\n    const target = staged ? scratch : view;\n    pass(res.skyView, target);\n    gl.activeTexture(gl.TEXTURE0);\n    gl.bindTexture(gl.TEXTURE_2D, null);\n    return target;\n  }\n\n  // src/scenery/sky-resources.ts\n  function* buildSkyResources(context, profile, tasks, display) {\n    if (!context || typeof context.texStorage3D !== "function") {\n      throw new Error("sky-base.js requires a WebGL2 context");\n    }\n    const resources = trackInitResources(context), gl = resources.gl;\n    const saved = saveGL(gl);\n    const made = { targets: [], programs: [], units: [], profile, noiseSize: profile.noiseSize, precipCount: profile.precipCount };\n    let complete = false;\n    try {\n      gl.activeTexture(gl.TEXTURE0);\n      made.vao = gl.createVertexArray();\n      made.fallbackLayer = makeSolid(gl, [0, 0, 0, 255], gl.CLAMP_TO_EDGE);\n      made.fallbackShadow = makeSolid(gl, [255, 255, 255, 255], gl.REPEAT);\n      yield "sky context prep";\n      for (const [key, vs, fs] of [\n        ["transmittance", FULLSCREEN_VERTEX, TRANSMITTANCE_FRAGMENT],\n        ["multiple", FULLSCREEN_VERTEX, MULTIPLE_FRAGMENT],\n        ["skyView", FULLSCREEN_VERTEX, VIEW_FRAGMENT],\n        ["hero", FULLSCREEN_VERTEX, HERO_FRAGMENT],\n        ["puff", FULLSCREEN_VERTEX, PUFF_FRAGMENT],\n        ["cirrus", FULLSCREEN_VERTEX, CIRRUS_FRAGMENT],\n        ["shadow", FULLSCREEN_VERTEX, SHADOW_FRAGMENT],\n        ["backdrop", SKY_BACKDROP_VERTEX, display?.backdropFragment ?? SKY_BACKDROP_FRAGMENT],\n        ["debug", FULLSCREEN_VERTEX, DEBUG_LAYER_FRAGMENT],\n        ["precip", display?.precipVertex ?? PRECIP_VERTEX, PRECIP_FRAGMENT]\n      ]) {\n        made[key] = yield* compileProgramSteps(gl, vs, fs, "sky " + key, tasks.parallelCompile);\n        made.programs.push(made[key]);\n      }\n      made.noise = yield* buildNoiseSteps(gl, made.vao, tasks.parallelCompile, profile.noiseSize);\n      const quad = new Float32Array([\n        -1,\n        -1,\n        1,\n        -1,\n        1,\n        1,\n        -1,\n        -1,\n        1,\n        1,\n        -1,\n        1\n      ]);\n      const drops = new Float32Array(profile.precipCount * 4);\n      const prng = mulberry32(9021);\n      for (let i = 0; i < profile.precipCount; i++) {\n        drops[i * 4 + 0] = prng();\n        drops[i * 4 + 1] = prng();\n        drops[i * 4 + 2] = prng();\n        drops[i * 4 + 3] = (i + prng()) / profile.precipCount;\n      }\n      made.precipVao = gl.createVertexArray();\n      gl.bindVertexArray(made.precipVao);\n      made.precipQuadBuf = gl.createBuffer();\n      gl.bindBuffer(gl.ARRAY_BUFFER, made.precipQuadBuf);\n      gl.bufferData(gl.ARRAY_BUFFER, quad, gl.STATIC_DRAW);\n      gl.enableVertexAttribArray(0);\n      gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);\n      made.precipInstBuf = gl.createBuffer();\n      gl.bindBuffer(gl.ARRAY_BUFFER, made.precipInstBuf);\n      gl.bufferData(gl.ARRAY_BUFFER, drops, gl.STATIC_DRAW);\n      gl.enableVertexAttribArray(1);\n      gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 0, 0);\n      gl.vertexAttribDivisor(1, 1);\n      gl.bindVertexArray(null);\n      yield "sky precipitation geometry";\n      for (let i = 0; i <= SHADOW_UNIT; i++) {\n        if (i === 2 || !profile.enabledMask[i]) {\n          made.units.push(null);\n          continue;\n        }\n        const unit = createUnitTargets(gl, profile, i);\n        made.units.push(unit);\n        made.targets.push(unit.A, unit.B, unit.S);\n        yield "sky render targets";\n      }\n      made.air = makeAtmosphere(gl);\n      made.profile = allocatedProfile(profile, made);\n      complete = true;\n      return made;\n    } finally {\n      if (complete) resources.release();\n      else resources.dispose();\n      restoreGL(gl, saved);\n    }\n  }\n  function destroySkyResources(gl, res) {\n    for (const t of [...res.targets, ...Object.values(res.air)]) {\n      gl.deleteFramebuffer(t.fbo);\n      gl.deleteTexture(t.tex);\n    }\n    for (const p of res.programs) gl.deleteProgram(p.program);\n    for (const tex of [res.noise, res.fallbackLayer, res.fallbackShadow]) if (tex) gl.deleteTexture(tex);\n    for (const vao of [res.vao, res.precipVao]) if (vao) gl.deleteVertexArray(vao);\n    for (const buf of [res.precipQuadBuf, res.precipInstBuf]) if (buf) gl.deleteBuffer(buf);\n  }\n\n  // src/scenery/sky-composition.ts\n  function rngRange(rng, a, b) {\n    return a + (b - a) * rng();\n  }\n  function makeAnvilMonolithLobes(rng) {\n    const lean = rngRange(rng, -0.55, 0.55);\n    const spread = rngRange(rng, 0.88, 1.22);\n    const topH = rngRange(rng, 6.8, 8.1);\n    const lobes = [\n      [0, 2.05, 0, rngRange(rng, 2.15, 2.55)],\n      [-2.15 * spread, 1.92, rngRange(rng, -0.5, 0.6), rngRange(rng, 1.55, 1.88)],\n      [2.2 * spread, 1.96, rngRange(rng, -0.6, 0.5), rngRange(rng, 1.55, 1.92)],\n      [rngRange(rng, 0.4, 1.1), 2.25, rngRange(rng, 1.1, 1.7), rngRange(rng, 1.4, 1.7)],\n      [rngRange(rng, -1.2, -0.5), 2.15, rngRange(rng, -1.7, -1), rngRange(rng, 1.35, 1.65)],\n      [lean * 0.4, 3.65, rngRange(rng, -0.3, 0.4), rngRange(rng, 1.78, 2.15)],\n      [1.85 * spread + lean * 0.3, 3.45, rngRange(rng, -0.3, 0.6), rngRange(rng, 1.25, 1.55)],\n      [-1.8 * spread + lean * 0.3, 3.35, rngRange(rng, -0.4, 0.4), rngRange(rng, 1.2, 1.48)],\n      [lean * 0.75, 5.15, rngRange(rng, -0.2, 0.35), rngRange(rng, 1.5, 1.85)],\n      [lean * 0.9 - 1.25 * spread, 5.45, rngRange(rng, -0.2, 0.5), rngRange(rng, 1.02, 1.28)],\n      [lean * 0.9 + 1.18 * spread, 5.55, rngRange(rng, -0.3, 0.4), rngRange(rng, 1, 1.25)],\n      [lean * 1.15, topH - 1.05, rngRange(rng, -0.2, 0.3), rngRange(rng, 1.18, 1.45)],\n      [lean * 1.25 - 0.95, topH - 0.45, rngRange(rng, -0.2, 0.3), rngRange(rng, 0.88, 1.08)],\n      [lean * 1.25 + 0.88, topH - 0.38, rngRange(rng, -0.2, 0.3), rngRange(rng, 0.85, 1.05)],\n      [lean * 1.35, topH, rngRange(rng, -0.1, 0.4), rngRange(rng, 0.78, 0.98)]\n    ];\n    return lobes;\n  }\n  function makeTowerLobes(rng) {\n    const lean = rngRange(rng, -0.75, 0.75);\n    const w = rngRange(rng, 0.85, 1.22);\n    const h = rngRange(rng, 0.88, 1.18);\n    return [\n      [0, 1.92, 0, rngRange(rng, 1.45, 1.85)],\n      [-1.55 * w, 1.88, rngRange(rng, -0.35, 0.4), rngRange(rng, 1.02, 1.28)],\n      [1.52 * w, 1.94, rngRange(rng, -0.4, 0.35), rngRange(rng, 1.02, 1.25)],\n      [lean * 0.35, 3.18 * h, rngRange(rng, -0.25, 0.3), rngRange(rng, 1.18, 1.46)],\n      [lean * 0.5 + 1.05 * w, 2.95 * h, rngRange(rng, -0.2, 0.35), rngRange(rng, 0.82, 1.05)],\n      [lean * 0.55 - 0.95 * w, 2.85 * h, rngRange(rng, -0.3, 0.2), rngRange(rng, 0.78, 0.98)],\n      [lean * 0.85, 4.35 * h, rngRange(rng, -0.2, 0.25), rngRange(rng, 0.95, 1.18)],\n      [lean * 1.15 + rngRange(rng, -0.45, 0.45), 5.3 * h, rngRange(rng, -0.15, 0.25), rngRange(rng, 0.7, 0.9)],\n      [lean * 1.3 + rngRange(rng, -0.3, 0.3), 5.95 * h, rngRange(rng, -0.1, 0.2), rngRange(rng, 0.54, 0.72)]\n    ];\n  }\n  function makeBroadBankLobes(rng) {\n    const w = rngRange(rng, 0.95, 1.32);\n    const peakShift = rngRange(rng, -1.2, 1.2);\n    return [\n      [0, 1.85, 0, rngRange(rng, 1.55, 1.95)],\n      [-2.05 * w, 1.78, rngRange(rng, -0.4, 0.45), rngRange(rng, 1.32, 1.65)],\n      [2.05 * w, 1.82, rngRange(rng, -0.45, 0.4), rngRange(rng, 1.32, 1.68)],\n      [-3.55 * w, 1.68, rngRange(rng, -0.3, 0.5), rngRange(rng, 1.02, 1.32)],\n      [3.55 * w, 1.7, rngRange(rng, -0.5, 0.3), rngRange(rng, 1.02, 1.32)],\n      [peakShift - 0.85 * w, rngRange(rng, 2.85, 3.45), rngRange(rng, -0.25, 0.35), rngRange(rng, 1.12, 1.42)],\n      [peakShift + 1.05 * w, rngRange(rng, 2.75, 3.35), rngRange(rng, -0.3, 0.25), rngRange(rng, 1.08, 1.36)],\n      [peakShift, rngRange(rng, 3.55, 4.35), rngRange(rng, -0.2, 0.25), rngRange(rng, 0.88, 1.16)]\n    ];\n  }\n  function makeCumulusLobes(rng) {\n    const w = rngRange(rng, 0.88, 1.25);\n    const lean = rngRange(rng, -0.4, 0.4);\n    return [\n      [0, 1.72, 0, rngRange(rng, 0.95, 1.22)],\n      [-1.02 * w, 1.64, rngRange(rng, -0.25, 0.3), rngRange(rng, 0.72, 0.92)],\n      [1.04 * w, 1.68, rngRange(rng, -0.3, 0.25), rngRange(rng, 0.74, 0.95)],\n      [lean - 0.38 * w, rngRange(rng, 2.28, 2.68), rngRange(rng, -0.2, 0.2), rngRange(rng, 0.68, 0.86)],\n      [lean + 0.44 * w, rngRange(rng, 2.35, 2.78), rngRange(rng, -0.2, 0.2), rngRange(rng, 0.6, 0.78)],\n      [lean, rngRange(rng, 2.82, 3.35), rngRange(rng, -0.1, 0.15), rngRange(rng, 0.46, 0.64)]\n    ];\n  }\n  function makeLenticularLobes(rng, altBaseKm) {\n    const alt = altBaseKm;\n    return [\n      [0, alt + 0.14, 0, rngRange(rng, 0.42, 0.56)],\n      [rngRange(rng, -0.9, -0.5), alt + 0.04, 0, rngRange(rng, 0.34, 0.46)],\n      [rngRange(rng, 0.5, 0.9), alt + 0.04, 0, rngRange(rng, 0.34, 0.46)]\n    ];\n  }\n  function buildSeededComposition(seed, resolvedArch, baseM, coverage, preset) {\n    const rng = mulberry32(hashSeed(seed, weatherSalt(resolvedArch) ^ 608135816));\n    const cov = clamp(coverage, 0, 1);\n    const coalesce = smoothstep(0.42, 0.96, cov);\n    const lowSparse = smoothstep(0.08, 0.36, cov);\n    const side = rng() < 0.5 ? -1 : 1;\n    const specs = [];\n    if (resolvedArch === "close_overhang") {\n      specs.push({\n        t: makeAnvilMonolithLobes(rng),\n        az: rngRange(rng, -22, 22),\n        dist: rngRange(rng, 9500, 14500),\n        sx: 0.9,\n        sy: 0.9,\n        amp: rngRange(rng, 780, 960),\n        veil: true,\n        anvil: { y: rngRange(rng, 7.6, 8.3), r: rngRange(rng, 4.8, 6.2), half: 0.9 }\n      });\n      for (let i = 0; i < 2; i++) {\n        specs.push({\n          t: i === 0 ? makeTowerLobes(rng) : makeBroadBankLobes(rng),\n          az: (i === 0 ? side : -side) * rngRange(rng, 42, 78),\n          dist: rngRange(rng, 18e3, 36e3),\n          sx: rngRange(rng, 0.9, 1.3),\n          sy: rngRange(rng, 0.8, 1.1),\n          amp: 520\n        });\n      }\n    } else if (resolvedArch === "mid_sky_towers") {\n      for (let i = 0; i < 5; i++) {\n        const lift = rngRange(rng, 2.2, 2.8);\n        const t = makeCumulusLobes(rng).map(([x, y, z, r]) => [x * 0.65, lift + y * 0.65, z * 0.65, r * 0.65]);\n        specs.push({\n          t,\n          az: -64 + i * 32 + rngRange(rng, -8, 8),\n          dist: i === 2 ? rngRange(rng, 7500, 8500) : rngRange(rng, 9500, 16e3),\n          sx: 1,\n          sy: 1,\n          amp: rngRange(rng, 360, 500)\n        });\n      }\n    } else if (resolvedArch === "mega_anvil") {\n      const mainAz = rngRange(rng, -24, 24);\n      const mainDist = rngRange(rng, 11500, 25500);\n      const anvilY = rngRange(rng, 8, 9.4);\n      specs.push({\n        t: makeAnvilMonolithLobes(rng),\n        az: mainAz,\n        dist: mainDist,\n        sx: rngRange(rng, 1.18, 1.46),\n        sy: rngRange(rng, 1.02, 1.35),\n        amp: rngRange(rng, 880, 1080),\n        veil: true,\n        anvil: cov >= 0.28 ? { y: anvilY, r: rngRange(rng, 6.8, 9.4), half: rngRange(rng, 1.15, 1.48) } : void 0\n      });\n      const oppSign = mainAz >= 0 ? -1 : 1;\n      specs.push({\n        t: makeTowerLobes(rng),\n        az: oppSign * rngRange(rng, 34, 62),\n        dist: rngRange(rng, 22e3, 35e3),\n        sx: rngRange(rng, 1.05, 1.38),\n        sy: rngRange(rng, 0.85, 1.08),\n        amp: rngRange(rng, 580, 740)\n      });\n      specs.push({\n        t: makeBroadBankLobes(rng),\n        az: -oppSign * rngRange(rng, 44, 76),\n        dist: rngRange(rng, 26e3, 42e3),\n        sx: rngRange(rng, 1.25, 1.6),\n        sy: rngRange(rng, 0.78, 1.02),\n        amp: rngRange(rng, 460, 620)\n      });\n      specs.push({\n        t: makeCumulusLobes(rng),\n        az: oppSign * rngRange(rng, 68, 92),\n        dist: rngRange(rng, 28e3, 44e3),\n        sx: rngRange(rng, 1.25, 1.55),\n        sy: rngRange(rng, 0.82, 1.02),\n        amp: 440\n      });\n    } else if (resolvedArch === "cumulus_street") {\n      const count = cov < 0.24 ? 4 : 6;\n      const azStart = side * rngRange(rng, 40, 56);\n      const azEnd = -side * rngRange(rng, 32, 52);\n      for (let i = 0; i < count; i++) {\n        const f = count > 1 ? i / (count - 1) : 0.5;\n        const az = lerp(azStart, azEnd, f) + rngRange(rng, -5.5, 5.5);\n        const dist = lerp(9e3, 44e3, Math.pow(f, 0.92)) + rngRange(rng, -1500, 1500);\n        const isLead = i === 1 || i === 2;\n        specs.push({\n          t: isLead ? makeTowerLobes(rng) : makeCumulusLobes(rng),\n          az,\n          dist: clamp(dist, 7500, 48e3),\n          sx: rngRange(rng, 1.08, 1.48) * lerp(1.18, 0.94, f),\n          sy: rngRange(rng, 0.88, 1.15) * lerp(1.06, 0.86, f),\n          amp: isLead ? rngRange(rng, 560, 740) : rngRange(rng, 400, 540),\n          veil: i === 2 && rng() < 0.45\n        });\n      }\n      specs.push({\n        t: makeCumulusLobes(rng),\n        az: side * rngRange(rng, 72, 92),\n        dist: rngRange(rng, 22e3, 34e3),\n        sx: rngRange(rng, 1.25, 1.55),\n        sy: rngRange(rng, 0.82, 1),\n        amp: 460\n      });\n    } else if (resolvedArch === "billowing_wall") {\n      const slots = [-66, -38, -11, 16, 44, 72];\n      const tallSlot = 1 + Math.floor(rng() * 4);\n      for (let i = 0; i < slots.length; i++) {\n        const az = slots[i] + rngRange(rng, -8, 8);\n        const isTall = i === tallSlot || i === (tallSlot + 2) % slots.length && rng() < 0.6;\n        const dist = isTall ? rngRange(rng, 1e4, 26e3) : rngRange(rng, 15e3, 33e3);\n        specs.push({\n          t: isTall ? makeTowerLobes(rng) : makeBroadBankLobes(rng),\n          az,\n          dist,\n          sx: isTall ? rngRange(rng, 1.24, 1.56) : rngRange(rng, 1.38, 1.78),\n          sy: isTall ? rngRange(rng, 1.02, 1.28) : rngRange(rng, 0.84, 1.12),\n          amp: isTall ? rngRange(rng, 760, 960) : rngRange(rng, 520, 680),\n          veil: i === tallSlot\n        });\n      }\n    } else if (resolvedArch === "sky_sea_deck") {\n      const slots = [-74, -44, -14, 14, 46, 76];\n      for (let i = 0; i < slots.length; i++) {\n        const az = slots[i] + rngRange(rng, -9, 9);\n        const dist = rngRange(rng, 14500, 34e3);\n        specs.push({\n          t: i % 2 === 0 ? makeBroadBankLobes(rng) : makeCumulusLobes(rng),\n          az,\n          dist,\n          sx: rngRange(rng, 1.58, 2.15),\n          sy: rngRange(rng, 0.68, 0.96),\n          amp: rngRange(rng, 480, 660)\n        });\n      }\n    } else if (resolvedArch === "flanking_drama") {\n      const mainAz = side * rngRange(rng, 16, 36);\n      specs.push({\n        t: makeAnvilMonolithLobes(rng),\n        az: mainAz,\n        dist: rngRange(rng, 10500, 23500),\n        sx: rngRange(rng, 1.12, 1.42),\n        sy: rngRange(rng, 1.02, 1.32),\n        amp: rngRange(rng, 840, 1040),\n        veil: true,\n        anvil: cov >= 0.3 && rng() < 0.6 ? { y: rngRange(rng, 8, 9.3), r: rngRange(rng, 6.4, 8.8), half: rngRange(rng, 1.1, 1.38) } : void 0\n      });\n      specs.push({\n        t: makeTowerLobes(rng),\n        az: side * rngRange(rng, 50, 74),\n        dist: rngRange(rng, 21e3, 32e3),\n        sx: rngRange(rng, 1.05, 1.34),\n        sy: rngRange(rng, 0.88, 1.12),\n        amp: rngRange(rng, 580, 740)\n      });\n      specs.push({\n        t: makeBroadBankLobes(rng),\n        az: -side * rngRange(rng, 42, 72),\n        dist: rngRange(rng, 36e3, 48e3),\n        sx: rngRange(rng, 1.35, 1.72),\n        sy: rngRange(rng, 0.56, 0.74),\n        amp: 420\n      });\n      specs.push({\n        t: makeCumulusLobes(rng),\n        az: -side * rngRange(rng, 12, 34),\n        dist: rngRange(rng, 38e3, 48e3),\n        sx: rngRange(rng, 1.15, 1.45),\n        sy: rngRange(rng, 0.58, 0.76),\n        amp: 380\n      });\n    } else if (resolvedArch === "high_cirrus_scattered") {\n      const count = cov < 0.3 ? 3 : 4;\n      const baseAz = rngRange(rng, -55, -22);\n      for (let i = 0; i < count; i++) {\n        specs.push({\n          t: makeCumulusLobes(rng),\n          az: baseAz + i * rngRange(rng, 30, 44) + rngRange(rng, -8, 8),\n          dist: rngRange(rng, 26e3, 46e3),\n          sx: rngRange(rng, 1.05, 1.48),\n          sy: rngRange(rng, 0.62, 0.88),\n          amp: rngRange(rng, 360, 480)\n        });\n      }\n    } else {\n      const slots = [rngRange(rng, -48, -28), rngRange(rng, -12, 14), rngRange(rng, 26, 52), rngRange(rng, -80, -58)];\n      for (let i = 0; i < slots.length; i++) {\n        const altKm = rngRange(rng, 3.6, 6.2);\n        const rKm = rngRange(rng, 4.6, 7.6);\n        specs.push({\n          t: makeLenticularLobes(rng, altKm),\n          az: slots[i],\n          dist: rngRange(rng, 1e4, 34e3),\n          sx: 1,\n          sy: 1,\n          amp: rngRange(rng, 240, 340),\n          anvil: { y: altKm, r: rKm, half: rngRange(rng, 0.46, 0.72) }\n        });\n      }\n      specs.push({\n        t: makeCumulusLobes(rng),\n        az: rngRange(rng, 60, 86),\n        dist: rngRange(rng, 34e3, 46e3),\n        sx: rngRange(rng, 1.2, 1.5),\n        sy: 0.72,\n        amp: 400\n      });\n    }\n    if (cov > 0.55) {\n      const bridgeCount = cov > 0.8 ? 2 : 1;\n      for (let b = 0; b < bridgeCount && specs.length < MAX_HEROES; b++) {\n        const bAz = b === 0 ? rngRange(rng, -18, 18) : side * rngRange(rng, 22, 46);\n        specs.push({\n          t: makeBroadBankLobes(rng),\n          az: bAz,\n          dist: rngRange(rng, 14500, 23500),\n          sx: rngRange(rng, 1.55, 2.05),\n          sy: rngRange(rng, 0.92, 1.18),\n          amp: rngRange(rng, 580, 760)\n        });\n      }\n    }\n    const activeSpecs = cov < 0.24 ? specs.slice(0, Math.min(3, specs.length)) : specs;\n    const heroA = new Float32Array(MAX_HEROES * 4);\n    const heroB = new Float32Array(MAX_HEROES * 4);\n    const heroC = new Float32Array(MAX_HEROES * 4);\n    const lobes = new Float32Array(MAX_LOBES * 4);\n    const heroAz = [];\n    const veil = [0, 0, 1, 0];\n    let veilY = 9800;\n    let heroCount = 0, lobeCount = 0;\n    const breadthGain = lerp(0.76, 1, lowSparse) * lerp(1, 1.46, coalesce);\n    const heightGain = lerp(0.84, 1, lowSparse) * lerp(1, 1.16, coalesce);\n    const radiusGain = lerp(0.82, 1, lowSparse) * lerp(1, 1.28, coalesce);\n    for (const h of activeSpecs) {\n      if (heroCount >= MAX_HEROES || lobeCount + h.t.length > MAX_LOBES) break;\n      const az = h.az * DEG;\n      const fwd = [Math.sin(az), -Math.cos(az)];\n      const right = [Math.cos(az), Math.sin(az)];\n      const sx = (h.sx ?? 1) * breadthGain;\n      const sy = (h.sy ?? 1) * heightGain;\n      const sr = (sx + sy) * 0.5 * radiusGain / Math.max(0.5, (breadthGain + heightGain) * 0.5);\n      const first = lobeCount;\n      let bound = 0, top = baseM;\n      for (const [lat0, alt, depth, r0] of h.t) {\n        const lat = (h.mirror ? -lat0 : lat0) * 1e3 * sx;\n        const dep = depth * 1e3 * sx;\n        const r = r0 * 1e3 * sr;\n        const y = baseM + (alt - 1.2) * 1e3 * sy;\n        const x = right[0] * lat - fwd[0] * dep;\n        const z = right[1] * lat - fwd[1] * dep;\n        lobes.set([x, y, z, r], lobeCount * 4);\n        lobeCount++;\n        bound = Math.max(bound, Math.hypot(x, z) + r);\n        top = Math.max(top, y + r);\n      }\n      const push = h.amp * 0.47 + 250;\n      let anvil = [0, 1, 1, 0];\n      if (h.anvil) {\n        const ay = baseM + (h.anvil.y - 1.2) * 1e3 * lerp(1, 1.08, coalesce);\n        const ar = h.anvil.r * 1e3 * lerp(1, 1.22, coalesce);\n        const ah = h.anvil.half * 1e3;\n        anvil = [ay, ar, ah, 1];\n        bound = Math.max(bound, ar);\n        top = Math.max(top, ay + ah);\n      }\n      const maxBound = h.dist / 1.251;\n      if (bound + push > maxBound) {\n        const scale = Math.max(0, (maxBound - push) / bound);\n        for (let i = first; i < lobeCount; i++) {\n          lobes[i * 4] *= scale;\n          lobes[i * 4 + 2] *= scale;\n          lobes[i * 4 + 3] *= scale;\n        }\n        anvil[1] *= scale;\n        bound *= scale;\n      }\n      if (resolvedArch === "mid_sky_towers") {\n        let bottom = Infinity;\n        for (let i = first; i < lobeCount; i++) {\n          bottom = Math.min(bottom, lobes[i * 4 + 1] - lobes[i * 4 + 3]);\n        }\n        const lift = Math.max(0, 2800 - bottom);\n        for (let i = first; i < lobeCount; i++) lobes[i * 4 + 1] += lift;\n        top += lift;\n      }\n      const cx = fwd[0] * h.dist, cz = fwd[1] * h.dist;\n      heroA.set([cx, cz, top + push, bound + push], heroCount * 4);\n      heroB.set([first, h.t.length, h.amp, h.density ?? 1], heroCount * 4);\n      heroC.set(anvil, heroCount * 4);\n      heroAz.push(Math.atan2(cx, -cz));\n      if (h.veil && preset.veil > 0 && veil[3] === 0) {\n        veil[0] = cx;\n        veil[1] = cz;\n        veil[2] = bound * 1.9;\n        veil[3] = preset.veil;\n        veilY = top + 900;\n      }\n      heroCount++;\n    }\n    return { heroA, heroB, heroC, lobes, heroAz, heroCount, veil, veilY };\n  }\n\n  // src/scenery/sky-bake-setup.ts\n  function createSkySnapshots(ctx) {\n    const { params, theta, effectiveCloudBase, resolvedArchetype } = ctx;\n    const compCache = /* @__PURE__ */ new Map();\n    function compFor(snap) {\n      const covBucket = Math.round(clamp(snap.coverage, 0, 1) * 12);\n      const key = `${snap.seed}|${snap.resolvedArchetype}|${Math.round(snap.base / 50)}|${covBucket}|${snap.preset}`;\n      let c = compCache.get(key);\n      if (!c) {\n        c = buildSeededComposition(snap.seed, snap.resolvedArchetype, snap.base, snap.coverage, PRESET_DATA[snap.preset] || PRESET_DATA.summer);\n        compCache.set(key, c);\n        if (compCache.size > 48) {\n          const oldest = compCache.keys().next().value;\n          compCache.delete(oldest);\n        }\n      }\n      return c;\n    }\n    function makeSnap(index, quality, lead) {\n      function phase(i) {\n        const layer = ctx.profile.layers[i];\n        return Math.round(-theta[i] * layer.w / layer.period) / layer.w;\n      }\n      const rArch = resolvedArchetype();\n      return {\n        preset: params.preset,\n        weather: params.weather,\n        seed: params.seed,\n        archetype: params.archetype,\n        resolvedArchetype: rArch,\n        seedOff: seedOffsetsFor(params.seed),\n        traits: archetypeTraits(rArch, params.coverage, params.weather),\n        sunW: ctx.sunW.slice(),\n        coverage: params.coverage,\n        base: effectiveCloudBase(),\n        quality,\n        scroll: mod((ctx.evo + lead) * RISE_SPEED, 8e3),\n        bakedPhase: index < 4 ? phase(index) : 0,\n        shadowPhases: [phase(1), phase(3)],\n        timestamp: ctx.timestamp,\n        light: ctx.light,\n        atmosphere: [params.haze + 2 * params.fogBoost, params.overcast, params.nightFactor],\n        refAltitude: params.refAltitudeM\n      };\n    }\n    return { compFor, makeSnap };\n  }\n  function createSkyBakeSetup(gl, ctx) {\n    function setupUnit(unit, snap, q, size) {\n      const res = ctx.res;\n      const i = unit.index, layer = unit.spec;\n      const prog = i === 1 ? res.hero : i === 3 ? res.puff : i === 0 ? res.cirrus : res.shadow;\n      const u = prog.u;\n      const P = PRESET_DATA[snap.preset] ?? PRESET_DATA.summer;\n      if (i !== 4) {\n        const atlas = updateAtmosphere(gl, res, snap, true);\n        gl.activeTexture(gl.TEXTURE1);\n        gl.bindTexture(gl.TEXTURE_2D, atlas.tex);\n      }\n      gl.useProgram(prog.program);\n      const tr = snap.traits;\n      gl.uniform1i(u.uNoise ?? null, 0);\n      gl.uniform1i(u.uSkyView ?? null, 1);\n      gl.uniform1f(u.uEncoded ?? null, unit.B.halfFloat ? 0 : 1);\n      gl.uniform1f(u.uAirEncoded ?? null, res.air.view.halfFloat ? 0 : 1);\n      gl.uniform2f(u.uRes ?? null, size?.w ?? unit.w, size?.h ?? unit.h);\n      gl.uniform1f(u.uScroll ?? null, snap.scroll);\n      gl.uniform1f(u.uRefAltitude ?? null, snap.refAltitude);\n      gl.uniform3i(u.uQuality ?? null, q[0], q[1], q[2]);\n      gl.uniform3fv(u.uSunW ?? null, snap.sunW);\n      gl.uniform3fv(u.uLight ?? null, snap.light);\n      gl.uniform3fv(u.uAir ?? null, snap.atmosphere);\n      gl.uniform3fv(u.uSeedOffset ?? null, snap.seedOff.uv);\n      gl.uniform4f(u.uMacroParams ?? null, snap.coverage, tr.deckBoost, tr.coalesce, tr.cirrusBoost);\n      gl.uniform1f(u.uBase ?? null, snap.base);\n      gl.uniform1f(u.uCirrus ?? null, P.cirrus);\n      gl.uniform1f(u.uSculpt ?? null, clamp((snap.coverage - 0.5) / 0.45, 0, 1));\n      if (layer) {\n        gl.uniform1f(u.uBakedPhase, snap.bakedPhase);\n        gl.uniform1f(u.uPeriod, layer.period);\n        gl.uniform2f(u.uElRange, layer.el[0], layer.el[1]);\n        gl.uniform1f(u.uTexelRad ?? null, size?.texelRad ?? unit.texelRad);\n      } else {\n        gl.uniform1f(u.uShadowExtentM, res.profile.shadowExtentM);\n        gl.uniform2fv(u.uShadowPhase, snap.shadowPhases);\n      }\n      if (i === 1 || i === 4) {\n        const c = ctx.compFor(snap);\n        gl.uniform1i(u.uHeroCount, c.heroCount);\n        gl.uniform4fv(u.uHeroA, c.heroA);\n        gl.uniform4fv(u.uHeroB, c.heroB);\n        gl.uniform4fv(u.uHeroC, c.heroC);\n        gl.uniform4fv(u.uLobes, c.lobes);\n      }\n    }\n    function bindNoise() {\n      gl.activeTexture(gl.TEXTURE0);\n      gl.bindTexture(gl.TEXTURE_2D, null);\n      gl.bindTexture(gl.TEXTURE_3D, ctx.res.noise);\n    }\n    function bakeStage(unit, count) {\n      const stage = unit.stage;\n      const n = Math.min(count, unit.totalTiles - stage.done);\n      if (n <= 0) return 0;\n      setupUnit(unit, stage.snap, stage.q);\n      gl.bindFramebuffer(gl.FRAMEBUFFER, unit.S.fbo);\n      gl.viewport(0, 0, unit.w, unit.h);\n      gl.enable(gl.SCISSOR_TEST);\n      let pixels2 = 0;\n      const end = stage.done + n;\n      for (let k = stage.done; k < end; ) {\n        const column = k % unit.cols;\n        const run = Math.min(end - k, unit.cols - column);\n        const x = column * TILE_W, y = Math.floor(k / unit.cols) * TILE_H;\n        const w = Math.min(run * TILE_W, unit.w - x), h = Math.min(TILE_H, unit.h - y);\n        k += run;\n        gl.scissor(x, y, w, h);\n        gl.drawArrays(gl.TRIANGLES, 0, 3);\n        pixels2 += w * h;\n      }\n      gl.disable(gl.SCISSOR_TEST);\n      stage.done += n;\n      return pixels2;\n    }\n    return { setupUnit, bindNoise, bakeStage };\n  }\n\n  // src/scenery/sky-draw.ts\n  function phaseDelta(display, baked) {\n    const delta = display - baked;\n    return delta - Math.round(delta);\n  }\n  function createSkyDraw(gl, ctx) {\n    const shadowRotation = new Float32Array(16);\n    function displayTexture(index, previous = false) {\n      if (!ctx.res || ctx.contextDirty || ctx.disposed) return null;\n      if (!ctx.ready) return index === SHADOW_UNIT ? ctx.res.fallbackShadow : ctx.res.fallbackLayer;\n      if (index === 2) return ctx.res.air.view.tex;\n      const unit = ctx.res.units[index];\n      if (!unit) return index === SHADOW_UNIT ? ctx.res.fallbackShadow : ctx.res.fallbackLayer;\n      return previous ? unit.A.tex : unit.B.tex;\n    }\n    function bindSamplers(glArg, program, firstTextureUnit = 0, prevTextureUnit = firstTextureUnit + 5) {\n      const g = glArg || gl;\n      const prog = "program" in program ? program.program : program;\n      const first = Math.max(0, Math.floor(finite(Number(firstTextureUnit), 0)));\n      const prev = Math.max(0, Math.floor(finite(Number(prevTextureUnit), first + 5)));\n      const end = Math.max(first + 5, prev + 4);\n      if (!prog || !g || g.isContextLost()) return end;\n      let loc = ctx.locCache.get(prog);\n      if (!loc) {\n        loc = {};\n        for (const name of SNIPPET_UNIFORMS) loc[name] = g.getUniformLocation(prog, name);\n        ctx.locCache.set(prog, loc);\n      }\n      const active = g.getParameter(g.ACTIVE_TEXTURE);\n      g.useProgram(prog);\n      for (let k = 0; k < 5; k++) {\n        g.activeTexture(g.TEXTURE0 + first + k);\n        g.bindTexture(g.TEXTURE_2D, displayTexture(k));\n      }\n      const previousIndices = [0, 1, 3, SHADOW_UNIT];\n      for (let k = 0; k < previousIndices.length; k++) {\n        g.activeTexture(g.TEXTURE0 + prev + k);\n        g.bindTexture(g.TEXTURE_2D, displayTexture(previousIndices[k], true));\n      }\n      g.activeTexture(active);\n      ["uCloudPrev0", "uCloudPrev1", "uCloudPrev3", "uCloudShadowPrev"].forEach((name, k) => {\n        if (loc[name] != null) g.uniform1i(loc[name], prev + k);\n      });\n      if (loc.uCloudFade != null) {\n        const fade = (index) => ctx.ready && !ctx.contextDirty ? ctx.res?.units[index]?.fade ?? 1 : 1;\n        g.uniform4f(loc.uCloudFade, fade(0), fade(1), fade(3), fade(SHADOW_UNIT));\n      }\n      ["uCloudLayer0", "uCloudLayer1", "uCloudLayer2", "uCloudLayer3", "uCloudShadowMap"].forEach((name, k) => {\n        if (loc[name] != null) g.uniform1i(loc[name], first + k);\n      });\n      const P = PRESET_DATA[ctx.params.preset] || PRESET_DATA.summer;\n      const pal = ctx.currentPalette();\n      const seasonObj = ctx.resolvedSeason();\n      const snowCov = ctx.effectiveSnowCover();\n      const rainInt = ctx.params.precipType === 1 ? ctx.params.precipIntensity : 0;\n      const units = ctx.res?.units;\n      const shift = (i, bank) => phaseDelta(ctx.layerShift(i), units?.[i]?.[bank].snapshot?.bakedPhase ?? 0);\n      if (loc.uLayerShift) g.uniform4f(loc.uLayerShift, shift(0, "B"), shift(1, "B"), 0, shift(3, "B"));\n      if (loc.uPreviousShift) g.uniform4f(loc.uPreviousShift, shift(0, "A"), shift(1, "A"), 0, shift(3, "A"));\n      if (loc.uEncodedBanks) {\n        const encoded = (i) => units?.[i]?.B.halfFloat ? 0 : 1;\n        g.uniform4f(loc.uEncodedBanks, encoded(0), encoded(1), ctx.res?.air.view.halfFloat ? 0 : 1, encoded(3));\n      }\n      if (loc.uMoonDir != null) g.uniform3fv(loc.uMoonDir, ctx.moonDir);\n      if (loc.uMoonColor != null) g.uniform3fv(loc.uMoonColor, ctx.moonColor);\n      if (loc.uSunDir != null) g.uniform3fv(loc.uSunDir, ctx.sunW);\n      if (loc.uWindVec != null) g.uniform4f(loc.uWindVec, ctx.windVec[0], ctx.windVec[1], ctx.effectiveWindSpeed(), ctx.simTime);\n      if (loc.uGroundFog != null) g.uniform4f(loc.uGroundFog, pal.hazeColor[0], pal.hazeColor[1], pal.hazeColor[2], pal.fogDensity);\n      if (loc.uSkyTint != null) g.uniform4f(loc.uSkyTint, pal.ambientSky[0], pal.ambientSky[1], pal.ambientSky[2], pal.exposure);\n      if (loc.uHaze != null) g.uniform1f(loc.uHaze, ctx.params.haze);\n      if (loc.uStyleWeights != null) g.uniform3fv(loc.uStyleWeights, ctx.styleWeights);\n      if (loc.uCloudsEnabled != null) g.uniform1f(loc.uCloudsEnabled, ctx.params.cloudsEnabled ? 1 : 0);\n      const hasLowClouds = !!(ctx.profile.enabledMask[1] || ctx.profile.enabledMask[2] || ctx.profile.enabledMask[3]);\n      if (loc.uCloudDeckEnabled != null) g.uniform1f(loc.uCloudDeckEnabled, hasLowClouds ? 1 : 0);\n      if (loc.uWeatherEnv != null) g.uniform4f(loc.uWeatherEnv, ctx.params.wetness, snowCov, rainInt, ctx.lightning);\n      if (loc.uAtmosphereExt != null) g.uniform4f(loc.uAtmosphereExt, ctx.params.fogBoost, ctx.params.overcast, ctx.params.nightFactor, ctx.params.precipType);\n      if (loc.uSeasonTint != null) g.uniform4f(loc.uSeasonTint, seasonObj.tint[0], seasonObj.tint[1], seasonObj.tint[2], seasonObj.numId);\n      if (loc.uCloudMacro != null) {\n        const rArch = ctx.resolvedArchetype();\n        const tr = archetypeTraits(rArch, ctx.params.coverage, ctx.params.weather);\n        const sOff = seedOffsetsFor(ctx.params.seed);\n        g.uniform4f(loc.uCloudMacro, ctx.params.coverage, tr.deckBoost, sOff.macroPhase[0], sOff.macroPhase[1]);\n      }\n      for (const [name, value] of [\n        ["uCloudZenith", pal.zenith],\n        ["uCloudMid", pal.mid],\n        ["uCloudHorizon", pal.horizon],\n        ["uCloudHaze", pal.hazeColor],\n        ["uCloudSunColor", pal.cloudSun],\n        ["uCloudAmbTop", pal.ambTop],\n        ["uCloudAmbBottom", pal.ambBottom],\n        ["uCloudBounce", pal.bounce],\n        ["uCloudSunGlow", pal.sunGlow]\n      ]) {\n        if (loc[name] != null) g.uniform3fv(loc[name], value);\n      }\n      if (loc.uCloudLook != null) g.uniform4f(loc.uCloudLook, P.silver, P.shafts, P.mist, pal.sunDisk);\n      if (loc.uShadowRotation) {\n        const extent = ctx.profile.shadowExtentM;\n        for (let k = 0; k < 4; k++) {\n          const snap = units?.[SHADOW_UNIT]?.[k < 2 ? "B" : "A"].snapshot;\n          const near = k % 2 === 1;\n          const phase = phaseDelta(ctx.layerShift(near ? 3 : 1), snap?.shadowPhases[k % 2] ?? 0);\n          const c = Math.cos(phase * 2 * Math.PI), s = Math.sin(phase * 2 * Math.PI);\n          const h = snap ? (snap.base + (near ? 520 : 1800)) / (extent * Math.max(0.035, snap.light[1])) : 0;\n          const x = (snap?.light[0] ?? 0) * h, z = (snap?.light[2] ?? 0) * h;\n          shadowRotation[4 * k] = c;\n          shadowRotation[4 * k + 1] = s;\n          shadowRotation[4 * k + 2] = (c - 1) * x - s * z;\n          shadowRotation[4 * k + 3] = s * x + (c - 1) * z;\n        }\n        g.uniform4fv(loc.uShadowRotation, shadowRotation);\n        g.uniform1f(loc.uShadowScale, 1 / extent);\n      }\n      return end;\n    }\n    function drawSkyBackdrop(camera) {\n      if (!ctx.res || ctx.disposed || gl.isContextLost()) return 0;\n      const prog = ctx.res.backdrop;\n      gl.enable(gl.DEPTH_TEST);\n      gl.depthFunc(gl.LEQUAL);\n      gl.depthMask(false);\n      gl.disable(gl.CULL_FACE);\n      gl.disable(gl.BLEND);\n      gl.useProgram(prog.program);\n      gl.bindVertexArray(ctx.res.vao);\n      bindSamplers(gl, prog.program, 0);\n      gl.uniform3fv(prog.u.uCamForward, camera.forward);\n      gl.uniform3fv(prog.u.uCamRight, camera.right);\n      gl.uniform3fv(prog.u.uCamUp, camera.up);\n      gl.uniform2f(prog.u.uCamTan, camera.tanHalfX, camera.tanHalfY);\n      gl.drawArrays(gl.TRIANGLES, 0, 3);\n      gl.depthMask(true);\n      gl.depthFunc(gl.LESS);\n      return 1;\n    }\n    function drawPrecipitation(camera, enabled = ctx.params.precipEnabled) {\n      if (ctx.precipCount <= 0 || !enabled || !ctx.res || ctx.disposed || gl.isContextLost()) return 0;\n      if (ctx.params.precipType < 0.5 || ctx.params.precipIntensity <= 0.01) return 0;\n      const prog = ctx.res.precip;\n      const u = prog.u;\n      const pal = ctx.currentPalette();\n      gl.enable(gl.DEPTH_TEST);\n      gl.depthFunc(gl.LESS);\n      gl.depthMask(false);\n      gl.disable(gl.CULL_FACE);\n      gl.enable(gl.BLEND);\n      gl.blendFunc(gl.SRC_ALPHA, gl.ONE_MINUS_SRC_ALPHA);\n      gl.useProgram(prog.program);\n      gl.bindVertexArray(ctx.res.precipVao);\n      if (u.uViewProj) gl.uniformMatrix4fv(u.uViewProj, false, camera.viewProj);\n      if (u.uCamPos) gl.uniform3fv(u.uCamPos, camera.eye);\n      if (u.uCamRight) gl.uniform3fv(u.uCamRight, camera.right);\n      if (u.uCamUp) gl.uniform3fv(u.uCamUp, camera.up);\n      if (u.uWindVec) gl.uniform4f(u.uWindVec, ctx.windVec[0], ctx.windVec[1], ctx.effectiveWindSpeed(), ctx.simTime);\n      if (u.uPrecipParams) gl.uniform4f(u.uPrecipParams, ctx.params.precipType, ctx.params.precipIntensity, ctx.lightning, ctx.params.nightFactor);\n      if (u.uSkyTintRGB) gl.uniform3fv(u.uSkyTintRGB, pal.ambientSky);\n      if (u.uSunColor) gl.uniform3fv(u.uSunColor, pal.sunColor);\n      gl.drawArraysInstanced(gl.TRIANGLES, 0, 6, ctx.precipCount);\n      gl.disable(gl.BLEND);\n      gl.depthMask(true);\n      gl.bindVertexArray(null);\n      return 1;\n    }\n    function drawLayerMapsDebug(layout, timeSec = ctx.simTime) {\n      if (!ctx.res || ctx.disposed || gl.isContextLost() || !layout) return 0;\n      const prog = ctx.res.debug;\n      const du = prog.u;\n      const info = ctx.getDebugInfo();\n      const prevVp = gl.getParameter(gl.VIEWPORT);\n      let draws = 0;\n      gl.disable(gl.DEPTH_TEST);\n      gl.disable(gl.CULL_FACE);\n      gl.disable(gl.BLEND);\n      gl.useProgram(prog.program);\n      gl.bindVertexArray(ctx.res.vao);\n      gl.activeTexture(gl.TEXTURE0);\n      gl.uniform1i(du.uDTex, 0);\n      gl.uniform1f(du.uDTime, timeSec);\n      const textures2 = info.layerTextures || [];\n      const shifts = info.layerShifts || [];\n      const progress = info.tileCount ? Math.min(1, (info.tilesDone || 0) / info.tileCount) : 0;\n      for (let i = 0; i < Math.min(LAYER_COUNT, layout.layers.length); i++) {\n        if (i === 2) continue;\n        const tex = textures2[i];\n        if (!tex) continue;\n        const [x, y, w, h] = layout.layers[i];\n        gl.viewport(x, y, w, h);\n        gl.bindTexture(gl.TEXTURE_2D, tex);\n        gl.uniform1i(du.uDMode, 0);\n        gl.uniform2f(du.uDSize, w, h);\n        gl.uniform1f(du.uDCursor, Number(shifts[i]) || 0);\n        gl.uniform1f(du.uDActive, info.activeBakeLayer === i ? 1 : 0);\n        gl.uniform1f(du.uDProgress, progress);\n        gl.uniform3fv(du.uDTint, LAYER_TINTS[i % LAYER_TINTS.length]);\n        gl.drawArrays(gl.TRIANGLES, 0, 3);\n        draws++;\n      }\n      if (info.shadowTexture && layout.shadow) {\n        const [x, y, w, h] = layout.shadow;\n        gl.viewport(x, y, w, h);\n        gl.bindTexture(gl.TEXTURE_2D, info.shadowTexture);\n        gl.uniform1i(du.uDMode, 1);\n        gl.uniform2f(du.uDSize, w, h);\n        gl.uniform1f(du.uDActive, 0);\n        gl.drawArrays(gl.TRIANGLES, 0, 3);\n        draws++;\n      }\n      gl.bindTexture(gl.TEXTURE_2D, null);\n      if (prevVp) gl.viewport(prevVp[0], prevVp[1], prevVp[2], prevVp[3]);\n      return draws;\n    }\n    return { displayTexture, bindSamplers, drawSkyBackdrop, drawPrecipitation, drawLayerMapsDebug };\n  }\n\n  // src/scenery/sky-fade.ts\n  function createSkyFrameClock() {\n    let lastNow = null;\n    let frameDt = 1 / 60;\n    function frameDelta(dtSec, nowSec) {\n      const n = Number(nowSec);\n      let dt = Number(dtSec);\n      if (!Number.isFinite(dt)) dt = Number.isFinite(n) && lastNow !== null ? n - lastNow : 1 / 60;\n      if (Number.isFinite(n)) lastNow = n;\n      dt = clamp(Number.isFinite(dt) ? dt : 0, 0, 0.25);\n      if (dt > 0) frameDt += (clamp(dt, 1 / 144, 0.25) - frameDt) * 0.08;\n      return dt;\n    }\n    return { frameDelta, get frameDt() {\n      return frameDt;\n    } };\n  }\n  function stageLead(unit, profile, mode, frameDt, burst) {\n    const fade = burst ? BURST_FADE : MORPH_FADE[mode];\n    const rate = profile.ambientTilesPerSec[mode === "slow" ? "slow" : "normal"];\n    const bakeSec = burst ? Math.ceil(unit.totalTiles / profile.burstTiles) * frameDt : unit.totalTiles / rate;\n    const remainingFade = unit.fade < 1 ? (1 - unit.fade) * (burst ? Math.min(unit.fadeDur, BURST_FADE) : unit.fadeDur) : 0;\n    return Math.max(bakeSec, remainingFade) + fade / 2;\n  }\n  function createSkyFade(ctx) {\n    let ambientDebt = 0, rr = 0, morphCycleCount = 0;\n    let reducedMotion = false;\n    const morphOrder = () => ROUND_ROBIN.filter((i) => i !== 2 && ctx.profile.enabledMask[i]);\n    const modeFade = () => MORPH_FADE[ctx.params.morphTickMode];\n    function startStage(unit, burst) {\n      if (burst && unit.fade < 1) unit.fadeDur = Math.min(unit.fadeDur, BURST_FADE);\n      unit.pendingPromote = false;\n      unit.pendingBurst = false;\n      unit.pendingSnap = null;\n      const lead = stageLead(unit, ctx.profile, ctx.params.morphTickMode, ctx.frameDt, burst);\n      const q = QUALITY[ctx.params.quality] || QUALITY.balanced;\n      const snap = ctx.makeSnap(unit.index, ctx.params.quality, lead);\n      unit.S.snapshot = snap;\n      unit.stage = { snap, q, done: 0, burst, lead };\n    }\n    function promote(unit, snap = reducedMotion) {\n      const oldA = unit.A;\n      unit.A = unit.B;\n      unit.B = unit.S;\n      unit.S = oldA;\n      unit.snap = unit.pendingSnap;\n      unit.fadeDur = unit.pendingFadeDur;\n      unit.fade = snap ? 1 : 0;\n      unit.burstFade = !snap && unit.pendingBurst;\n      unit.pendingBurst = false;\n      unit.pendingPromote = false;\n      unit.pendingSnap = null;\n    }\n    function finishStage(unit, dur) {\n      if (unit.stage.burst && unit.fade < 1) unit.fadeDur = Math.min(unit.fadeDur, BURST_FADE);\n      unit.pendingBurst = unit.stage.burst;\n      unit.pendingSnap = unit.stage.snap;\n      unit.pendingFadeDur = dur;\n      unit.pendingPromote = true;\n      unit.stage = null;\n      if (unit.fade >= 1) promote(unit);\n    }\n    function scheduleChanges() {\n      for (const unit of ctx.units) {\n        if (!unit) continue;\n        const ref = unit.stage?.snap ?? unit.pendingSnap ?? unit.snap;\n        if (!ref || !ctx.differs(unit, ref)) continue;\n        if (!unit.stage?.burst) startStage(unit, true);\n      }\n    }\n    function hasChanges() {\n      return ctx.units.some((unit) => {\n        if (!unit) return false;\n        const ref = unit.stage?.snap ?? unit.pendingSnap ?? unit.snap;\n        return !!ref && ctx.differs(unit, ref);\n      });\n    }\n    function runBakes(dt) {\n      const profile = ctx.profile;\n      if (reducedMotion || ctx.params.morphTickMode === "off") {\n        for (const unit2 of ctx.units) if (unit2?.stage && !unit2.stage.burst) unit2.stage = null;\n      }\n      let budget = profile.burstTiles;\n      if (profile.tier === 2 && dt > 1 / 60) {\n        budget = Math.min(2 * budget, Math.round(budget * dt * 60));\n      }\n      let bursting = false;\n      for (const index of BURST_ORDER) {\n        const unit2 = ctx.units[index];\n        if (!unit2 || !unit2.stage?.burst) continue;\n        bursting = true;\n        if (budget <= 0) continue;\n        budget -= ctx.bakeStage(unit2, budget);\n        if (unit2.stage.done >= unit2.totalTiles) finishStage(unit2, BURST_FADE);\n      }\n      if (bursting) {\n        ambientDebt = Math.min(ambientDebt, profile.burstTiles);\n        return;\n      }\n      const order = morphOrder(), mode = ctx.params.morphTickMode;\n      if (reducedMotion || mode === "off" || !order.length) {\n        ambientDebt = Math.min(ambientDebt, profile.burstTiles);\n        return;\n      }\n      const unit = ctx.units[order[rr % order.length]];\n      if (unit.pendingPromote) {\n        ambientDebt = Math.min(ambientDebt, profile.burstTiles);\n        return;\n      }\n      if (dt <= 0) return;\n      if (!unit.stage) startStage(unit, false);\n      ambientDebt += profile.ambientTilesPerSec[mode === "slow" ? "slow" : "normal"] * dt;\n      const cap = Math.max(profile.burstTiles, Math.ceil(profile.ambientTilesPerSec.normal / 6));\n      const batch = Math.min(profile.burstTiles, Math.ceil(profile.ambientTilesPerSec.normal / 30));\n      ambientDebt = Math.min(ambientDebt, cap);\n      if (ambientDebt + 1e-9 < batch) return;\n      const count = Math.min(Math.floor(ambientDebt + 1e-9), dt < 1 / 12 ? batch * 2 : cap);\n      const consumed = ctx.bakeStage(unit, count);\n      ambientDebt -= consumed;\n      if (unit.stage.done >= unit.totalTiles) {\n        finishStage(unit, modeFade());\n        morphCycleCount++;\n        rr = (rr + 1) % order.length;\n        ambientDebt = Math.min(ambientDebt, profile.burstTiles);\n      }\n    }\n    function updateFades(dt) {\n      for (const unit of ctx.units) {\n        if (!unit) continue;\n        const snap = reducedMotion || dt <= 0 && (unit.burstFade || unit.pendingBurst);\n        if (unit.fade < 1) unit.fade = snap ? 1 : Math.min(1, unit.fade + dt / unit.fadeDur);\n        if (unit.fade >= 1) unit.burstFade = false;\n        if (unit.fade >= 1 && unit.pendingPromote) promote(unit, snap);\n      }\n    }\n    function setReducedMotion(enabled) {\n      reducedMotion = enabled;\n      if (enabled) {\n        for (const unit of ctx.units) {\n          if (!unit) continue;\n          unit.fade = 1;\n          if (unit.pendingPromote) promote(unit);\n          if (unit.stage && !unit.stage.burst) unit.stage = null;\n        }\n      }\n    }\n    function reset() {\n      ambientDebt = 0;\n      rr = 0;\n    }\n    function isTransitioning() {\n      return hasChanges() || ctx.units.some((unit) => unit && (unit.stage?.burst || unit.pendingPromote && unit.pendingBurst || unit.burstFade && unit.fade < 1));\n    }\n    return {\n      startStage,\n      scheduleChanges,\n      runBakes,\n      updateFades,\n      setReducedMotion,\n      isTransitioning,\n      reset,\n      get morphCycleCount() {\n        return morphCycleCount;\n      },\n      get currentMorphUnit() {\n        return morphOrder()[rr] ?? -1;\n      }\n    };\n  }\n\n  // src/scenery/sky-base.ts\n  var nowMs = () => performance.now();\n  function angleBetween(a, b) {\n    return Math.acos(clamp(a[0] * b[0] + a[1] * b[1] + a[2] * b[2], -1, 1));\n  }\n  function createSkyBase(gl, options = {}, tasks = {}) {\n    const profile = resolveSkyProfile(options.profile, options.tier ?? 1, options.enabledLayers);\n    return assembleSkyBase(gl, options, profile, runInitSync(buildSkyResources(gl, profile, tasks, options.display), tasks));\n  }\n  async function createSkyBaseAsync(gl, options = {}, tasks = {}) {\n    const profile = resolveSkyProfile(options.profile, options.tier ?? 1, options.enabledLayers);\n    return assembleSkyBase(gl, options, profile, await runInitAsync(buildSkyResources(gl, profile, tasks, options.display), tasks));\n  }\n  function assembleSkyBase(gl, options, profile, initialResources) {\n    let pendingPreviews = [];\n    let res = initialResources;\n    let contextDirty = false;\n    let disposed = false;\n    let cold = true;\n    let ready = false;\n    const locCache = /* @__PURE__ */ new WeakMap();\n    const params = {\n      preset: "summer",\n      weather: "partly_cloudy",\n      season: "summer",\n      tod: "day",\n      style: "realistic",\n      seed: defaultDailySeed(),\n      archetype: "auto",\n      sunElevationDeg: 44,\n      sunAzimuthDeg: -48,\n      windSpeed: 7.5,\n      windAngleDeg: 64,\n      coverage: 0.38,\n      cloudBaseM: 1250,\n      haze: 1,\n      overcast: 0,\n      fogBoost: 0,\n      wetness: 0,\n      snowCover: 0,\n      precipType: 0,\n      precipIntensity: 0,\n      visibilityKm: 20,\n      nightFactor: 0,\n      refAltitudeM: 0,\n      quality: "balanced",\n      morphTickMode: "slow",\n      cloudsEnabled: true,\n      precipEnabled: true\n    };\n    const defaults = { ...params };\n    let userSeed = options.seed !== void 0 ? normalizeSeed(options.seed) : params.seed;\n    let runtimeFrame;\n    let todOverride = false, seasonOverride = false;\n    function resolvedSeason() {\n      const fixed = SEASONS[params.season] || SEASONS.summer;\n      return runtimeFrame && !seasonOverride ? { tint: runtimeFrame.seasonTintRgb, numId: runtimeFrame.seasonNumId, baseSnow: runtimeFrame.baseSnow } : fixed;\n    }\n    const effectiveWindSpeed = () => Math.max(0, params.windSpeed + (runtimeFrame?.windSpeedDelta ?? 0));\n    const effectiveCloudBase = () => params.cloudBaseM + (runtimeFrame?.cloudBaseDeltaM ?? 0);\n    function setRuntimeBlend(frame) {\n      runtimeFrame = frame;\n      if (frame && !todOverride) {\n        sunW = computeSunDirection(frame.sunElevationDeg, frame.sunAzimuthDeg);\n        params.nightFactor = frame.nightFactor;\n      } else {\n        sunW = computeSunDirection(params.sunElevationDeg, params.sunAzimuthDeg);\n        params.nightFactor = TOD_MODES[params.tod].nightFactor;\n      }\n      palette = null;\n      updateWind();\n    }\n    let presetChanged = true;\n    let compositionDirty = true;\n    let sunW = computeSunDirection(params.sunElevationDeg, params.sunAzimuthDeg);\n    let palette = null;\n    const styleWeights = [1, 0, 0];\n    let targetStyleWeights = [1, 0, 0];\n    const theta = [0, 0, 0, 0];\n    const omega = [0, 0, 0, 0];\n    let windVec = [0, 0];\n    let evo = 0;\n    let simTime = 0;\n    let lightning = 0;\n    let nextLightningAt = 3.2;\n    let lightningAge = 99;\n    let lastDt = 1 / 60;\n    const frameClock = createSkyFrameClock();\n    let activeBakeLayer = -1;\n    let bakePxThisFrame = 0;\n    let compositePxThisFrame = 0;\n    let bakeMs = 0;\n    const pxHistory = new Float64Array(STATS_WINDOW);\n    let pxHead = 0, pxFilled = 0, pxSum = 0;\n    const canvas = gl.canvas;\n    const onLost = (event) => {\n      event.preventDefault();\n      contextDirty = true;\n    };\n    if (canvas && typeof canvas.addEventListener === "function") {\n      canvas.addEventListener("webglcontextlost", onLost);\n    }\n    function destroyResources() {\n      if (!res) return;\n      if (!contextDirty && !gl.isContextLost()) {\n        destroySkyResources(gl, res);\n      }\n      res = null;\n    }\n    function build2() {\n      res = runInitSync(buildSkyResources(gl, profile, {}, options.display));\n      contextDirty = false;\n      cold = true;\n      ready = false;\n      pendingPreviews = [];\n      fades.reset();\n    }\n    const num = (v) => v === null || v === void 0 || v === "" ? null : Number.isFinite(Number(v)) ? Number(v) : null;\n    function updateWind() {\n      const wa = params.windAngleDeg * DEG;\n      const wx = Math.sin(wa) * effectiveWindSpeed();\n      const wz = -Math.cos(wa) * effectiveWindSpeed();\n      windVec = [wx, wz];\n      const lateral = wx;\n      for (let i = 0; i < LAYER_COUNT; i++) {\n        omega[i] = lateral * profile.layers[i].sweep / SWEEP_REF_M;\n      }\n    }\n    function effectiveSnowCover() {\n      const S = resolvedSeason();\n      return clamp(Math.max(params.snowCover, S.baseSnow) + (params.season === "winter" && params.weather === "snow" ? 0.12 : 0), 0, 1);\n    }\n    function resolvedArchetype() {\n      return resolveArchetype(params.seed, params.archetype, params.weather);\n    }\n    function setSeed(nextSeed) {\n      const s = normalizeSeed(nextSeed);\n      userSeed = s;\n      if (s !== params.seed) {\n        params.seed = s;\n        compositionDirty = true;\n      }\n      return params.seed;\n    }\n    function randomizeSeed() {\n      const prevArch = resolvedArchetype();\n      const raw = (Math.floor(Date.now() % 1e8) ^ Math.imul(params.seed, 1664525) ^ Math.floor(Math.random() * 2147483647)) >>> 0;\n      let next = normalizeSeed(hashSeed(raw, params.seed));\n      if (params.archetype === "auto") {\n        for (let attempt = 0; attempt < 6; attempt++) {\n          if (resolveArchetype(next, "auto", params.weather) !== prevArch) break;\n          next = normalizeSeed(hashSeed(next, attempt + 17));\n        }\n      }\n      params.seed = next;\n      userSeed = next;\n      compositionDirty = true;\n      return params.seed;\n    }\n    function applyWeatherState(payload) {\n      const previousPreset = params.preset, previousWeather = params.weather, previousCoverage = params.coverage;\n      const previousSeed = params.seed, previousArchetype = resolvedArchetype();\n      const wasCompositionDirty = compositionDirty, wasPresetChanged = presetChanged;\n      const { quality, morphTickMode, cloudsEnabled, precipEnabled, refAltitudeM } = params;\n      Object.assign(params, defaults, { seed: userSeed, quality, morphTickMode, cloudsEnabled, precipEnabled, refAltitudeM });\n      palette = null;\n      lightning = 0;\n      lightningAge = 99;\n      todOverride = payload?.tod !== void 0;\n      seasonOverride = payload?.season !== void 0;\n      payload = payload ?? {};\n      const src = payload.wmoCode != null ? wmoToWeatherState(payload.wmoCode, payload) : payload;\n      const patch = {};\n      if (typeof src.weather === "string") {\n        const wid = src.weather.trim().toLowerCase();\n        const W = WEATHER_MODES[wid];\n        if (W) {\n          params.weather = W.id;\n          params.overcast = W.overcast;\n          params.fogBoost = W.fogBoost;\n          params.wetness = W.wetness;\n          params.snowCover = W.snowCover;\n          params.precipType = W.precipType;\n          params.precipIntensity = W.precipIntensity;\n          params.visibilityKm = W.visibilityKm;\n          patch.coverage = W.coverage;\n          patch.cloudBaseM = W.cloudBaseM;\n          patch.windSpeed = W.windSpeed;\n          patch.windAngleDeg = W.windAngleDeg;\n          patch.haze = W.haze;\n          if (W.id === "thunderstorm") {\n            nextLightningAt = simTime + 1.8;\n            lightningAge = 99;\n          } else {\n            lightning = 0;\n            lightningAge = 99;\n          }\n        }\n      }\n      if (typeof src.season === "string") {\n        const sid = src.season.trim().toLowerCase();\n        if (SEASONS[sid]) params.season = sid;\n      }\n      if (typeof src.tod === "string") {\n        const tid = src.tod.trim().toLowerCase();\n        const T = TOD_MODES[tid];\n        if (T) {\n          params.tod = T.id;\n          params.nightFactor = T.nightFactor;\n          patch.sunElevationDeg = T.sunElevationDeg;\n          patch.sunAzimuthDeg = T.sunAzimuthDeg;\n          if (PRESET_DATA[T.basePreset] && T.basePreset !== params.preset) {\n            params.preset = T.basePreset;\n          }\n        }\n      }\n      if (typeof src.style === "string") patch.style = src.style;\n      if (src.instantStyle) patch.instantStyle = true;\n      if (src.seed !== void 0) patch.seed = src.seed;\n      if (typeof src.archetype === "string") patch.archetype = src.archetype;\n      const vis = num(src.visibilityKm);\n      if (vis !== null) {\n        params.visibilityKm = clamp(vis, 0.2, 50);\n        params.fogBoost = clamp(smoothstep(10, 0.6, params.visibilityKm), 0, 1);\n        if (src.haze === void 0) patch.haze = clamp(lerp(0.85, 2.2, params.fogBoost), 0.2, 2.5);\n      }\n      const pi = num(src.precipitationIntensity ?? src.precipIntensity);\n      if (pi !== null) params.precipIntensity = clamp(pi, 0, 1);\n      const wet = num(src.wetness);\n      if (wet !== null) params.wetness = clamp(wet, 0, 1);\n      const snw = num(src.snowCover);\n      if (snw !== null) params.snowCover = clamp(snw, 0, 1);\n      const ovc = num(src.overcast);\n      if (ovc !== null) params.overcast = clamp(ovc, 0, 1);\n      const fb = num(src.fogBoost);\n      if (fb !== null) params.fogBoost = clamp(fb, 0, 1);\n      for (const key of ["sunElevationDeg", "sunAzimuthDeg", "windSpeed", "windAngleDeg", "coverage", "cloudBaseM", "haze"]) {\n        if (src[key] !== void 0) patch[key] = src[key];\n      }\n      if (src.precipType !== void 0) params.precipType = src.precipType;\n      setParams(patch);\n      setRuntimeBlend(runtimeFrame);\n      const compositionChanged = params.seed !== previousSeed || resolvedArchetype() !== previousArchetype;\n      compositionDirty = wasCompositionDirty || compositionChanged;\n      presetChanged = wasPresetChanged || compositionChanged || params.preset !== previousPreset || params.weather !== previousWeather && Math.abs(params.coverage - previousCoverage) > 0.15;\n      return getEnvironmentState();\n    }\n    function setParams(partial) {\n      if (!partial || typeof partial !== "object") return;\n      const p = partial;\n      if (typeof p.preset === "string") {\n        const id = p.preset.trim().toLowerCase();\n        if (PRESET_DATA[id] && id !== params.preset) {\n          const P = PRESET_DATA[id];\n          Object.assign(params, {\n            preset: id,\n            sunElevationDeg: P.sunElev,\n            sunAzimuthDeg: P.sunAz,\n            windSpeed: P.windSpeed,\n            windAngleDeg: P.windAngle,\n            coverage: P.coverage,\n            cloudBaseM: P.base,\n            haze: P.haze\n          });\n          if (id === "sunset") {\n            params.tod = "golden";\n            params.nightFactor = TOD_MODES.golden.nightFactor;\n          } else if (id === "alpine-dawn") {\n            params.tod = "dawn";\n            params.nightFactor = TOD_MODES.dawn.nightFactor;\n          } else if (id === "blue") {\n            params.tod = "blue";\n            params.nightFactor = 1;\n          } else {\n            params.tod = "day";\n            params.nightFactor = 0;\n          }\n          if (id === "storm") {\n            params.weather = "overcast";\n            params.overcast = 0.72;\n            params.fogBoost = 0.16;\n            params.wetness = 0.18;\n            params.precipType = 0;\n            params.precipIntensity = 0;\n          } else if (id === "summer" || id === "breeze" || id === "sunset" || id === "alpine-dawn") {\n            params.weather = "partly_cloudy";\n            params.overcast = 0;\n            params.fogBoost = 0;\n            params.wetness = 0;\n            params.snowCover = 0;\n            params.precipType = 0;\n            params.precipIntensity = 0;\n          }\n          presetChanged = true;\n        }\n      }\n      if (typeof p.style === "string") {\n        const sid = p.style.trim().toLowerCase();\n        if (SKY_STYLES[sid]) {\n          params.style = sid;\n          targetStyleWeights = SKY_STYLES[sid].weights.slice();\n          if (p.instantStyle) {\n            styleWeights[0] = targetStyleWeights[0];\n            styleWeights[1] = targetStyleWeights[1];\n            styleWeights[2] = targetStyleWeights[2];\n          }\n        }\n      }\n      if (p.seed !== void 0 && p.seed !== null && p.seed !== "") {\n        const nextSeed = normalizeSeed(p.seed);\n        if (nextSeed !== params.seed) {\n          params.seed = nextSeed;\n          compositionDirty = true;\n        }\n      }\n      if (typeof p.archetype === "string") {\n        const aid = p.archetype.trim().toLowerCase();\n        if (SKY_ARCHETYPES[aid] && aid !== params.archetype) {\n          params.archetype = aid;\n          compositionDirty = true;\n        }\n      }\n      const el = num(p.sunElevationDeg);\n      const az = num(p.sunAzimuthDeg);\n      if (el !== null) params.sunElevationDeg = clamp(el, 1, 80);\n      if (az !== null) params.sunAzimuthDeg = mod(az + 180, 360) - 180;\n      const ws = num(p.windSpeed);\n      if (ws !== null) params.windSpeed = clamp(ws, 0, 30);\n      const wa = num(p.windAngleDeg);\n      if (wa !== null) params.windAngleDeg = mod(wa + 180, 360) - 180;\n      let cov = num(p.coverage);\n      if (cov !== null) {\n        if (cov > 1.001) cov /= 100;\n        params.coverage = clamp(cov, 0, 1);\n      }\n      const base = num(p.cloudBaseM);\n      if (base !== null && base > 0) params.cloudBaseM = clamp(base, 600, 2800);\n      const hz = num(p.haze);\n      if (hz !== null) params.haze = clamp(hz, 0.2, 2.5);\n      const alt = num(p.refAltitudeM);\n      if (alt !== null) params.refAltitudeM = clamp(alt, -100, 3e3);\n      if (typeof p.quality === "string" && QUALITY[p.quality.toLowerCase()]) {\n        params.quality = p.quality.toLowerCase();\n      }\n      if (typeof p.morphTickMode === "string" && MORPH_MODES.includes(p.morphTickMode)) {\n        params.morphTickMode = p.morphTickMode;\n      }\n      if (typeof p.cloudsEnabled === "boolean") {\n        params.cloudsEnabled = p.cloudsEnabled;\n      }\n      if (typeof p.precipEnabled === "boolean") {\n        params.precipEnabled = p.precipEnabled;\n      }\n      sunW = computeSunDirection(params.sunElevationDeg, params.sunAzimuthDeg);\n      palette = null;\n      updateWind();\n    }\n    function currentPalette() {\n      if (runtimeFrame && !todOverride) return runtimeFrame.palette;\n      if (!palette) {\n        const todBase = TOD_MODES[params.tod]?.basePreset;\n        const baseKey = todBase && PRESET_DATA[todBase] ? todBase : params.preset;\n        palette = gradePalette(PRESET_DATA[baseKey] || PRESET_DATA.summer, params.sunElevationDeg, {\n          weather: params.weather,\n          season: params.season,\n          tod: params.tod,\n          overcast: params.overcast,\n          fogBoost: params.fogBoost,\n          nightFactor: params.nightFactor\n        });\n      }\n      return palette;\n    }\n    setParams({ ...options, instantStyle: true });\n    if (options.weather || options.season || options.tod || options.wmoCode !== void 0) {\n      const { seed: optionSeed, ...weatherOptions } = options;\n      applyWeatherState({ ...weatherOptions, ...optionSeed !== void 0 ? { seed: normalizeSeed(optionSeed) } : {}, instantStyle: true });\n    }\n    updateWind();\n    function advanceClocks(dt) {\n      lastDt = dt;\n      simTime += dt;\n      const blend = dt > 0 ? 1 - Math.exp(-dt * 12) : 1;\n      let sum = 0;\n      for (let i = 0; i < 3; i++) {\n        styleWeights[i] += (targetStyleWeights[i] - styleWeights[i]) * blend;\n        sum += styleWeights[i];\n      }\n      if (sum > 1e-6) {\n        styleWeights[0] /= sum;\n        styleWeights[1] /= sum;\n        styleWeights[2] /= sum;\n      }\n      for (let i = 0; i < LAYER_COUNT; i++) {\n        theta[i] = mod(theta[i] + omega[i] * dt, profile.layers[i].period);\n      }\n      evo = mod(evo + dt * (runtimeFrame?.evolutionRateScale ?? 1), 8e3 / RISE_SPEED);\n      if (params.weather === "thunderstorm") {\n        if (simTime >= nextLightningAt) {\n          lightningAge = 0;\n          const jitter = 4.2 + (Math.sin(simTime * 12.7) * 0.5 + 0.5) * 4.4;\n          nextLightningAt = simTime + jitter;\n        }\n        lightningAge += dt;\n        if (lightningAge < 0.72) {\n          const p1 = Math.exp(-Math.pow((lightningAge - 0.05) / 0.045, 2));\n          const p2 = 0.72 * Math.exp(-Math.pow((lightningAge - 0.2) / 0.075, 2));\n          const tail = 0.22 * Math.exp(-Math.max(0, lightningAge - 0.24) * 5.2);\n          lightning = clamp(p1 + p2 + tail, 0, 1);\n        } else {\n          lightning = 0;\n        }\n      } else {\n        lightning = 0;\n      }\n    }\n    const layerShift = (i) => mod(-theta[i] / profile.layers[i].period, 1);\n    const { compFor, makeSnap } = createSkySnapshots({\n      params,\n      theta,\n      get timestamp() {\n        return simTime;\n      },\n      get light() {\n        return moonLighting().keyDir;\n      },\n      get profile() {\n        return profile;\n      },\n      get sunW() {\n        return sunW;\n      },\n      get evo() {\n        return evo;\n      },\n      effectiveCloudBase,\n      resolvedArchetype\n    });\n    const bake = createSkyBakeSetup(gl, { get res() {\n      return res;\n    }, compFor });\n    const { setupUnit, bindNoise } = bake;\n    function bakeStage(unit, count) {\n      const before = unit.stage.done;\n      bakePxThisFrame += bake.bakeStage(unit, count);\n      if (unit.stage.done > before) activeBakeLayer = unit.index;\n      return unit.stage.done - before;\n    }\n    function previewUnit(unit) {\n      const snap = makeSnap(unit.index, params.quality, 0);\n      bakePxThisFrame += warmUpUnit(gl, unit, snap, setupUnit);\n      unit.snap = { ...snap, quality: "preview" };\n      unit.fade = 1;\n      unit.burstFade = false;\n      unit.stage = null;\n      unit.pendingBurst = false;\n      unit.pendingPromote = false;\n      unit.pendingSnap = null;\n      fades.startStage(unit, true);\n      activeBakeLayer = unit.index;\n    }\n    function previewAll() {\n      pendingPreviews = res.units.flatMap((unit) => unit ? [unit.index] : []);\n      if (cold || !profile.amortizePreview) {\n        for (const index of pendingPreviews) previewUnit(res.units[index]);\n        pendingPreviews = [];\n      } else if (pendingPreviews.length) {\n        previewUnit(res.units[pendingPreviews.shift()]);\n      }\n      ready = true;\n    }\n    function differs(unit, snap) {\n      if (snap.preset !== params.preset || snap.quality !== params.quality || snap.weather !== params.weather) return true;\n      if (snap.seed !== params.seed || snap.resolvedArchetype !== resolvedArchetype()) return true;\n      if (Math.abs(snap.coverage - params.coverage) > 0.02) return true;\n      if (Math.abs(snap.base - effectiveCloudBase()) > 25) return true;\n      return angleBetween(snap.sunW, sunW) > SUN_REBAKE_RAD || snap.refAltitude !== params.refAltitudeM || Math.abs(snap.atmosphere[2] - params.nightFactor) > 0.03 || Math.abs(snap.atmosphere[1] - params.overcast) > 0.02 || Math.abs(snap.atmosphere[0] - (params.haze + 2 * params.fogBoost)) > 0.02;\n    }\n    const fades = createSkyFade({\n      get profile() {\n        return profile;\n      },\n      get units() {\n        return res?.units ?? [];\n      },\n      params,\n      get frameDt() {\n        return frameClock.frameDt;\n      },\n      makeSnap,\n      differs,\n      bakeStage\n    });\n    function setTier(tier) {\n      if (disposed) return;\n      const next = resolveSkyProfile(options.profile, tier, options.enabledLayers);\n      if (next.tier === profile.tier) return;\n      if (res && !contextDirty && !gl.isContextLost()) {\n        const saved = saveGL(gl);\n        const doomed = new Set(res.targets.map((t) => t.tex));\n        try {\n          gl.activeTexture(gl.TEXTURE0);\n          reallocateUnitTargets(gl, res, next);\n          dropDeletedTextureBindings(saved, doomed);\n        } finally {\n          restoreGL(gl, saved);\n        }\n      }\n      profile = next;\n      cold = true;\n      ready = false;\n      pendingPreviews = [];\n      fades.reset();\n      updateWind();\n      stepBake(0, Number.NaN);\n    }\n    function recordStats() {\n      pxSum -= pxHistory[pxHead];\n      pxHistory[pxHead] = bakePxThisFrame;\n      pxSum += bakePxThisFrame;\n      pxHead = (pxHead + 1) % STATS_WINDOW;\n      pxFilled = Math.min(pxFilled + 1, STATS_WINDOW);\n    }\n    function stepBake(dtSec, nowSec) {\n      const started = nowMs();\n      bakePxThisFrame = 0;\n      compositePxThisFrame = 0;\n      activeBakeLayer = -1;\n      if (disposed) return;\n      if (gl.isContextLost()) {\n        contextDirty = true;\n        return;\n      }\n      if (contextDirty || !res) {\n        destroyResources();\n        try {\n          build2();\n        } catch (error) {\n          if (gl.isContextLost()) {\n            contextDirty = true;\n            return;\n          }\n          throw error;\n        }\n      }\n      const dt = frameClock.frameDelta(dtSec, nowSec);\n      advanceClocks(dt);\n      let saved = null;\n      try {\n        saved = saveGL(gl);\n        for (const c of SAVE_CAPS) gl.disable(gl[c]);\n        gl.colorMask(true, true, true, true);\n        gl.bindVertexArray(res.vao);\n        gl.activeTexture(gl.TEXTURE1);\n        gl.bindTexture(gl.TEXTURE_2D, null);\n        if (!matchesAtmosphere(res.air.view, sunW[1], params.haze + 2 * params.fogBoost, params.overcast, params.nightFactor)) {\n          updateAtmosphere(gl, res, makeSnap(0, params.quality, 0), false);\n        }\n        bindNoise();\n        if (cold || presetChanged || compositionDirty) {\n          previewAll();\n          cold = false;\n          presetChanged = false;\n          compositionDirty = false;\n        } else if (pendingPreviews.length) {\n          previewUnit(res.units[pendingPreviews.shift()]);\n        } else if (params.cloudsEnabled || fades.isTransitioning()) {\n          fades.updateFades(dt);\n          fades.scheduleChanges();\n          fades.runBakes(dt);\n        }\n      } finally {\n        restoreGL(gl, saved);\n      }\n      recordStats();\n      bakeMs = nowMs() - started;\n    }\n    const { displayTexture, bindSamplers, drawSkyBackdrop, drawPrecipitation, drawLayerMapsDebug } = createSkyDraw(gl, {\n      get res() {\n        return res;\n      },\n      get profile() {\n        return profile;\n      },\n      get moonDir() {\n        return moonLighting().moonDir;\n      },\n      get moonColor() {\n        return moonLighting().moonColor;\n      },\n      precipCount: profile.precipCount,\n      get disposed() {\n        return disposed;\n      },\n      get params() {\n        return params;\n      },\n      get styleWeights() {\n        return styleWeights;\n      },\n      get sunW() {\n        return sunW;\n      },\n      get simTime() {\n        return simTime;\n      },\n      get windVec() {\n        return windVec;\n      },\n      get lightning() {\n        return lightning;\n      },\n      get locCache() {\n        return locCache;\n      },\n      get currentPalette() {\n        return currentPalette;\n      },\n      get effectiveSnowCover() {\n        return effectiveSnowCover;\n      },\n      get resolvedArchetype() {\n        return resolvedArchetype;\n      },\n      get ready() {\n        return ready;\n      },\n      get contextDirty() {\n        return contextDirty;\n      },\n      get layerShift() {\n        return layerShift;\n      },\n      getDebugInfo,\n      resolvedSeason,\n      effectiveWindSpeed\n    });\n    function getSunDirection() {\n      return sunW.slice();\n    }\n    function getPaletteColors() {\n      const pal = currentPalette();\n      return {\n        zenith: pal.zenith.slice(),\n        mid: pal.mid.slice(),\n        horizon: pal.horizon.slice(),\n        fogColor: pal.hazeColor.slice(),\n        sunColor: pal.sunColor.slice(),\n        ambientColor: pal.ambientSky.slice(),\n        sunGlow: pal.sunGlow.slice(),\n        exposure: pal.exposure,\n        fogDensity: pal.fogDensity\n      };\n    }\n    function moonLighting() {\n      return computeMoonLighting(sunW, currentPalette().sunColor, params.nightFactor, params.overcast, params.fogBoost);\n    }\n    function getEnvironmentFrame() {\n      return getEnvironmentState();\n    }\n    function isTransitioning() {\n      return !disposed && (cold || presetChanged || compositionDirty || pendingPreviews.length > 0 || fades.isTransitioning() || styleWeights.some((weight, i) => Math.abs(weight - targetStyleWeights[i]) > 1e-4));\n    }\n    function getEnvironmentState() {\n      const pal = currentPalette();\n      const seasonObj = resolvedSeason();\n      return {\n        time: simTime,\n        dt: lastDt,\n        preset: params.preset,\n        weather: params.weather,\n        season: runtimeFrame && !seasonOverride ? runtimeFrame.seasonLabel : params.season,\n        tod: runtimeFrame && !todOverride ? runtimeFrame.todLabel : params.tod,\n        style: params.style,\n        seed: params.seed,\n        archetype: params.archetype,\n        resolvedArchetype: resolvedArchetype(),\n        styleWeights: styleWeights.slice(),\n        sunDir: sunW.slice(),\n        sunColor: pal.sunColor.slice(),\n        ...moonLighting(),\n        mid: pal.mid.slice(),\n        sunGlow: pal.sunGlow.slice(),\n        starAmt: runtimeFrame && !todOverride ? runtimeFrame.starAmt : params.nightFactor,\n        profileId: profile.id,\n        enabledLayers: profile.enabledLayers.slice(),\n        ambientColor: pal.ambientSky.slice(),\n        fogColor: pal.hazeColor.slice(),\n        fogDensity: pal.fogDensity,\n        zenith: pal.zenith.slice(),\n        horizon: pal.horizon.slice(),\n        haze: params.haze,\n        exposure: pal.exposure,\n        windVec: windVec.slice(),\n        windSpeed: effectiveWindSpeed(),\n        windAngleDeg: params.windAngleDeg,\n        coverage: params.coverage,\n        cloudBaseM: effectiveCloudBase(),\n        cloudsEnabled: params.cloudsEnabled,\n        precipEnabled: params.precipEnabled,\n        wetness: params.wetness,\n        snowCover: effectiveSnowCover(),\n        rainIntensity: params.precipType === 1 ? params.precipIntensity : 0,\n        precipType: params.precipType,\n        precipIntensity: params.precipIntensity,\n        overcast: params.overcast,\n        fogBoost: params.fogBoost,\n        nightFactor: params.nightFactor,\n        visibilityKm: params.visibilityKm,\n        lightning,\n        seasonTint: seasonObj.tint.slice()\n      };\n    }\n    function getDebugInfo() {\n      const unit = res ? res.units[activeBakeLayer >= 0 ? activeBakeLayer : fades.currentMorphUnit] : null;\n      const warming = cold || presetChanged || compositionDirty || !!res && res.units.some((u) => u?.stage?.burst);\n      return {\n        layerTextures: [0, 1, 2, 3].map((i) => displayTexture(i)),\n        shadowTexture: displayTexture(SHADOW_UNIT),\n        layerShifts: [0, 1, 2, 3].map(layerShift),\n        banks: res?.units.map((u) => u && {\n          fade: u.fade,\n          previous: u.A.snapshot?.bakedPhase,\n          current: u.B.snapshot?.bakedPhase,\n          timestamp: u.B.snapshot?.timestamp\n        }),\n        activeBakeLayer,\n        tilesDone: unit && unit.stage ? unit.stage.done : 0,\n        tileCount: unit ? unit.totalTiles : 0,\n        bakePxThisFrame,\n        avgBakePxPerFrame: pxFilled ? pxSum / pxFilled : 0,\n        isWarmingUp: warming,\n        morphCycleCount: fades.morphCycleCount,\n        morphTickMode: params.morphTickMode,\n        quality: params.quality,\n        style: params.style,\n        preset: params.preset,\n        seed: params.seed,\n        archetype: params.archetype,\n        resolvedArchetype: resolvedArchetype(),\n        skySize: [profile.layers[1].w, profile.layers[1].h],\n        shadowSize: profile.shadowSize,\n        compositePxThisFrame,\n        bakeMs\n      };\n    }\n    function dispose() {\n      if (disposed) return;\n      destroyResources();\n      if (canvas && typeof canvas.removeEventListener === "function") {\n        canvas.removeEventListener("webglcontextlost", onLost);\n      }\n      disposed = true;\n    }\n    return {\n      setRuntimeBlend,\n      setTier,\n      setReducedMotion: fades.setReducedMotion,\n      setParams,\n      applyWeatherState,\n      setSeed,\n      randomizeSeed,\n      stepBake,\n      bindSamplers,\n      // Read-only access to the existing bake volume for shared pack samplers.\n      getPackNoiseTexture: () => !disposed && !contextDirty && res ? res.noise : null,\n      drawSkyBackdrop,\n      drawPrecipitation,\n      drawLayerMapsDebug,\n      getEnvironmentState,\n      getEnvironmentFrame,\n      getProfile: () => res?.profile ?? profile,\n      isTransitioning,\n      getSunDirection,\n      getPaletteColors,\n      getDebugInfo,\n      dispose\n    };\n  }\n\n  // src/scenery/ground-meadow-terrain.ts\n  var MEADOW_EYE_HEIGHT = 2.18;\n  var GRASS_COUNTS = Object.freeze({\n    lite: 12e3,\n    balanced: 14200,\n    high: 4e4\n  });\n  var RIBBON_COUNTS = Object.freeze({\n    lite: 4e3,\n    balanced: 4600,\n    high: 8800\n  });\n  var LAKE_ZC = -520;\n  var LAKE_HL = 290;\n  var LAKE_DEPTH = 34;\n  function mkPoly(pts) {\n    const segs = [];\n    let L = 0;\n    for (let i = 0; i < pts.length - 1; i++) {\n      const [ax, az] = pts[i];\n      const [bx, bz] = pts[i + 1];\n      const dx = bx - ax, dz = bz - az;\n      const l = Math.hypot(dx, dz);\n      segs.push({ ax, az, dx, dz, l, l2: l * l, L0: L });\n      L += l;\n    }\n    return { segs, L };\n  }\n  function polyQuery(poly, x, z, out) {\n    let best = Infinity, bt = 0;\n    for (let i = 0; i < poly.segs.length; i++) {\n      const s = poly.segs[i];\n      const px = x - s.ax, pz = z - s.az;\n      let h = (px * s.dx + pz * s.dz) / s.l2;\n      if (h < 0) h = 0;\n      else if (h > 1) h = 1;\n      const ex = px - s.dx * h, ez = pz - s.dz * h;\n      const d2 = ex * ex + ez * ez;\n      if (d2 < best) {\n        best = d2;\n        bt = (s.L0 + h * s.l) / poly.L;\n      }\n    }\n    out.d = Math.sqrt(best);\n    out.t = bt;\n    return out;\n  }\n  function terrace(h, step, k) {\n    const f = h / step;\n    const i = Math.floor(f);\n    return lerp(h, (i + smoothstep(0.55, 1, f - i)) * step, k);\n  }\n  var RANGE_MAIN = [\n    [-6200, -2400],\n    [-4200, -3200],\n    [-2500, -3650],\n    [-1050, -3950],\n    [120, -4250],\n    [1350, -3850],\n    [2700, -3400],\n    [4400, -2850],\n    [6400, -2100]\n  ];\n  var RANGE_BACK = [\n    [-5600, -5600],\n    [-2900, -6400],\n    [-520, -6850],\n    [560, -7050],\n    [2300, -6400],\n    [4500, -5550],\n    [6500, -4700]\n  ];\n  var FLANK_WEST = [[-1380, -340], [-1120, -980], [-1380, -1850], [-1950, -2750]];\n  var FLANK_EAST = [[1340, -360], [1080, -1020], [1360, -1900], [1980, -2800]];\n  function createAlpineHeightfield() {\n    const nz1 = createNoise2D(4127);\n    const nz2 = createNoise2D(911);\n    const nz3 = createNoise2D(5303);\n    const mainPoly = mkPoly(RANGE_MAIN);\n    const backPoly = mkPoly(RANGE_BACK);\n    const westPoly = mkPoly(FLANK_WEST);\n    const eastPoly = mkPoly(FLANK_EAST);\n    const rp = mulberry32(47);\n    const peakK = Array.from({ length: 14 }, () => 0.72 + rp() * 0.44);\n    const q = { d: 0, t: 0 };\n    const lakeCx = (z) => -28 + 72 * Math.sin(z * 46e-4) + 28 * Math.cos(z * 92e-4 + 0.7);\n    const lakeHw = (z) => 245 + 95 * smoothstep(-230, -520, z) - 55 * smoothstep(-640, -840, z) + 24 * Math.sin(z * 0.013 + 1.1);\n    function lakeS(x, z) {\n      const hw = lakeHw(z);\n      const dx = (x - lakeCx(z)) / hw;\n      const dz = (z - LAKE_ZC) / LAKE_HL;\n      const base = Math.pow(Math.pow(Math.abs(dx), 2.4) + Math.pow(Math.abs(dz), 2.4), 1 / 2.4);\n      const cove = 0.036 * Math.sin(x * 0.014 + z * 0.011) + 0.022 * Math.cos(x * 0.027 - z * 0.019);\n      return base + cove;\n    }\n    function H(x, z) {\n      const hw = lakeHw(z);\n      const s = lakeS(x, z);\n      const dx = Math.abs(x - lakeCx(z)) / hw;\n      const dz = Math.abs(z - LAKE_ZC) / LAKE_HL;\n      const a = Math.pow(dx, 2.4), b = Math.pow(dz, 2.4);\n      let h = 0;\n      let detailFade = 1;\n      if (s < 1) {\n        h = -LAKE_DEPTH * (1 - s * s);\n        detailFade = 0.06;\n      } else {\n        const wz = b / (a + b + 1e-6);\n        const dd = (s - 1) * (hw * (1 - wz) + LAKE_HL * wz);\n        const frontMask = smoothstep(-360, -130, z) * (1 - smoothstep(220, 760, Math.abs(x)));\n        const slope = 1 - smax(1 - dd / 225, 0, 0.035);\n        const grade = lerp(\n          Math.pow(smoothstep(0, 225, dd), 1.42),\n          slope * (1 + 0.16 * (1 - slope)),\n          frontMask * smoothstep(18, 76, dd)\n        );\n        const meadowRise = 2.4 * smoothstep(0, 18, dd) + 23 * grade * (0.42 + 0.58 * frontMask) + 64 * (1 - Math.exp(-Math.max(dd - 190, 0) / 680)) * (1 - 0.72 * frontMask);\n        const shoulder = (1.6 * Math.sin(x * 0.024 - 0.5) + 0.9 * Math.cos(x * 0.052 + z * 0.018)) * smoothstep(4, 34, Math.hypot(x, z)) * frontMask;\n        const roll = (fbm2D(nz2, x * 85e-4 + 1.4, z * 85e-4 - 0.8, 3) * 2.2 + fbm2D(nz3, x * 0.028, z * 0.028, 2) * 0.45) * smoothstep(8, 52, dd);\n        h = meadowRise + roll + shoulder;\n        const camSpot = Math.exp(-(x * x / (44 * 44) + (z + 1) * (z + 1) / (36 * 36)));\n        h += camSpot * 1.6;\n        detailFade = 0.1 + 0.9 * smoothstep(0, 36, dd);\n      }\n      const land = smoothstep(1.04, 1.55, s);\n      polyQuery(westPoly, x, z, q);\n      if (q.d < 1100) {\n        const m = 1 - q.d / 1100;\n        const w = land * smoothstep(0, 0.22, m);\n        if (w > 0) {\n          const rd = ridged2D(nz2, x * 16e-4 + 2.3, z * 16e-4 - 1.7, 5);\n          const mh = (290 + 185 * smoothstep(0.1, 0.9, q.t)) * Math.pow(m, 1.85) * (0.64 + 0.48 * rd);\n          h = lerp(h, smax(h, mh, 75), w);\n        }\n      }\n      polyQuery(eastPoly, x, z, q);\n      if (q.d < 1100) {\n        const m = 1 - q.d / 1100;\n        const w = land * smoothstep(0, 0.22, m);\n        if (w > 0) {\n          const rd = ridged2D(nz2, x * 16e-4 - 3.1, z * 16e-4 + 2.4, 5);\n          const mh = (275 + 200 * smoothstep(0.1, 0.9, q.t)) * Math.pow(m, 1.85) * (0.64 + 0.48 * rd);\n          h = lerp(h, smax(h, mh, 75), w);\n        }\n      }\n      polyQuery(mainPoly, x, z, q);\n      if (q.d < 2450) {\n        const m = 1 - q.d / 2450;\n        const w = land * smoothstep(0, 0.16, m);\n        if (w > 0) {\n          const u = q.t * 12;\n          const k = Math.min(13, Math.floor(u));\n          const tri = 1 - Math.abs(2 * (u - Math.floor(u)) - 1);\n          const colDip = 1 - 0.36 * Math.exp(-Math.pow((q.t - 0.5) / 0.12, 2));\n          const crest = (470 + 320 * Math.pow(tri, 1.35) * peakK[k]) * colDip;\n          const rd1 = ridged2D(nz1, x * 95e-5 + 3.3, z * 95e-5 - 1.1, 5);\n          const rd2 = ridged2D(nz3, x * 24e-4 - 1.8, z * 24e-4 + 4.1, 4);\n          let mh = crest * Math.pow(m, 1.55) * (0.56 + 0.46 * rd1 + 0.22 * rd2) + 72 * Math.pow(m, 6);\n          const strataOff = 22 * nz3(x * 24e-4, z * 24e-4);\n          mh = terrace(mh + strataOff, 54, 0.24 * smoothstep(170, 410, mh) * (1 - smoothstep(720, 900, mh))) - strataOff;\n          h = lerp(h, smax(h, mh, 95), w);\n        }\n      }\n      polyQuery(backPoly, x, z, q);\n      if (q.d < 3100) {\n        const m = 1 - q.d / 3100;\n        const w = land * smoothstep(0, 0.16, m);\n        if (w > 0) {\n          const u = q.t * 9;\n          const k = Math.min(13, Math.floor(u));\n          const tri = 1 - Math.abs(2 * (u - Math.floor(u)) - 1);\n          const heroBoost = 1 + 0.26 * Math.exp(-Math.pow((q.t - 0.5) / 0.18, 2));\n          const crest = (780 + 465 * Math.pow(tri, 1.3) * peakK[k]) * heroBoost;\n          const rd1 = ridged2D(nz3, x * 68e-5 + 6.4, z * 68e-5 + 2.9, 6);\n          const rd2 = ridged2D(nz1, x * 19e-4 + 1.2, z * 19e-4 - 5.3, 4);\n          const mh = crest * Math.pow(m, 1.48) * (0.58 + 0.42 * rd1 + 0.2 * rd2);\n          h = lerp(h, smax(h, mh, 150), w);\n        }\n      }\n      const rf = Math.hypot(x * 0.85, z + 1400);\n      if (rf > 4200) {\n        const rim = ridged2D(nz1, x * 28e-5 + 7.1, z * 28e-5 - 3.3, 5) * 1050 * smoothstep(4200, 8200, rf) - 55;\n        h = smax(h, rim, 160);\n      }\n      const mtnRough = smoothstep(50, 190, h);\n      if (mtnRough > 1e-3) {\n        h += (ridged2D(nz2, x * 45e-4 + 1.7, z * 45e-4 - 2.3, 3) * (18 + 0.055 * h) + fbm2D(nz3, x * 0.016, z * 0.016, 3) * (4.5 + 0.015 * h)) * mtnRough * detailFade;\n      }\n      return h;\n    }\n    function normalAt(x, z, eps = 0.6) {\n      const hl = H(x - eps, z), hr = H(x + eps, z);\n      const hd = H(x, z - eps), hu = H(x, z + eps);\n      const nx = hl - hr, ny = 2 * eps, nz = hd - hu;\n      const len = Math.hypot(nx, ny, nz) || 1;\n      return [nx / len, ny / len, nz / len];\n    }\n    return { H, normalAt, lakeS, lakeCx, lakeHw };\n  }\n  function* buildTerrainMeshSteps(gl, hf) {\n    const NA = 448;\n    const extent = 100 * DEG;\n    const ridge = new Float32Array(NA + 1);\n    const eyeY = hf.H(0, 0) + MEADOW_EYE_HEIGHT;\n    const th = new Float64Array(NA + 1);\n    const sn = new Float64Array(NA + 1);\n    const cs = new Float64Array(NA + 1);\n    for (let j = 0; j <= NA; j++) {\n      const u = j / NA * 2 - 1;\n      th[j] = extent * u;\n      sn[j] = Math.sin(th[j]);\n      cs[j] = Math.cos(th[j]);\n    }\n    const radii = [0.6];\n    while (radii[radii.length - 1] < 11200) {\n      const r = radii[radii.length - 1];\n      radii.push(r + clamp(r * 0.025, 0.7, 68));\n    }\n    const NR = radii.length;\n    const NC = NA + 1;\n    const nv = NR * NC;\n    const pos = new Float32Array(nv * 3);\n    const hgt = new Float32Array(nv);\n    for (let i = 0; i < NR; i++) {\n      const r = radii[i];\n      for (let j = 0; j < NC; j++) {\n        const x = r * sn[j];\n        const z = -r * cs[j];\n        const h = hf.H(x, z);\n        const o = i * NC + j;\n        pos[o * 3] = x;\n        pos[o * 3 + 1] = h;\n        pos[o * 3 + 2] = z;\n        hgt[o] = h;\n        if (r > 820) ridge[j] = Math.max(ridge[j], (h + eyeY) / r);\n      }\n      if (i % 8 === 7 || i === NR - 1) yield "meadow terrain heights";\n    }\n    const nor = new Float32Array(nv * 3);\n    const ao = new Float32Array(nv);\n    for (let i = 0; i < NR; i++) {\n      const i0 = Math.max(0, i - 1), i1 = Math.min(NR - 1, i + 1);\n      const ia = Math.max(0, i - 2), ib = Math.min(NR - 1, i + 2);\n      for (let j = 0; j < NC; j++) {\n        const jm = Math.max(0, j - 1);\n        const jp = Math.min(NA, j + 1);\n        const o = i * NC + j;\n        const a = (i * NC + jm) * 3, b = (i * NC + jp) * 3;\n        const c = (i0 * NC + j) * 3, d = (i1 * NC + j) * 3;\n        const tx = pos[b] - pos[a], ty = pos[b + 1] - pos[a + 1], tz = pos[b + 2] - pos[a + 2];\n        const rx = pos[d] - pos[c], ry = pos[d + 1] - pos[c + 1], rz = pos[d + 2] - pos[c + 2];\n        const nx = ty * rz - tz * ry;\n        const ny = tz * rx - tx * rz;\n        const nz = tx * ry - ty * rx;\n        const l = Math.hypot(nx, ny, nz) || 1;\n        nor[o * 3] = nx / l;\n        nor[o * 3 + 1] = ny / l;\n        nor[o * 3 + 2] = nz / l;\n        const ja = Math.max(0, j - 2), jb = Math.min(NA, j + 2);\n        const dth = th[jb] - th[ja];\n        const sp = Math.max(radii[ib] - radii[ia], radii[i] * dth) * 0.5;\n        const avg = (hgt[ia * NC + j] + hgt[ib * NC + j] + hgt[i * NC + ja] + hgt[i * NC + jb]) * 0.25;\n        ao[o] = clamp(1 - (avg - hgt[o]) / Math.max(sp, 0.6) * 1.45, 0.36, 1);\n      }\n      if (i % 16 === 15 || i === NR - 1) yield "meadow terrain normals";\n    }\n    const idx = new Uint32Array((NR - 1) * NA * 6);\n    let k = 0;\n    for (let j = 0; j < NA; j++) {\n      for (let i = 0; i < NR - 1; i++) {\n        const a = i * NC + j, b = a + 1, c = a + NC, d = c + 1;\n        idx[k++] = a;\n        idx[k++] = b;\n        idx[k++] = c;\n        idx[k++] = b;\n        idx[k++] = d;\n        idx[k++] = c;\n      }\n    }\n    yield "meadow terrain indices";\n    const vao = gl.createVertexArray();\n    gl.bindVertexArray(vao);\n    const vboPos = gl.createBuffer();\n    gl.bindBuffer(gl.ARRAY_BUFFER, vboPos);\n    gl.bufferData(gl.ARRAY_BUFFER, pos, gl.STATIC_DRAW);\n    gl.enableVertexAttribArray(0);\n    gl.vertexAttribPointer(0, 3, gl.FLOAT, false, 0, 0);\n    const vboNor = gl.createBuffer();\n    gl.bindBuffer(gl.ARRAY_BUFFER, vboNor);\n    gl.bufferData(gl.ARRAY_BUFFER, nor, gl.STATIC_DRAW);\n    gl.enableVertexAttribArray(1);\n    gl.vertexAttribPointer(1, 3, gl.FLOAT, false, 0, 0);\n    const vboAO = gl.createBuffer();\n    gl.bindBuffer(gl.ARRAY_BUFFER, vboAO);\n    gl.bufferData(gl.ARRAY_BUFFER, ao, gl.STATIC_DRAW);\n    gl.enableVertexAttribArray(2);\n    gl.vertexAttribPointer(2, 1, gl.FLOAT, false, 0, 0);\n    const ibo = gl.createBuffer();\n    gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, ibo);\n    gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, idx, gl.STATIC_DRAW);\n    gl.bindVertexArray(null);\n    return {\n      vao,\n      count: idx.length,\n      buffers: [vboPos, vboNor, vboAO, ibo],\n      skyline: { ridge, sn, cs },\n      visibleRange(camera) {\n        const { pitch, yaw } = camera;\n        const half = Math.atan2(camera.tanHalfX, Math.cos(pitch) - Math.abs(Math.sin(pitch)) * camera.tanHalfY);\n        const first = clamp(Math.floor((yaw - half + extent) * NA / (2 * extent)) - 1, 0, NA);\n        const last = clamp(Math.ceil((yaw + half + extent) * NA / (2 * extent)) + 1, first, NA);\n        const stride = (NR - 1) * 6;\n        return { count: (last - first) * stride, offset: first * stride * Uint32Array.BYTES_PER_ELEMENT };\n      }\n    };\n  }\n  function buildBladeTemplate(gl, bladeCount) {\n    const verts = [];\n    const subs = [];\n    const indices = [];\n    const tall = [[0, 0], [0.34, 0.08], [0.68, 0.24]];\n    const short = [[0, 0], [0.58, 0.18]];\n    const subAngles = bladeCount === 3 ? [0, 1.05, 2.15] : [0];\n    const subHeights = bladeCount === 3 ? [1, 0.86, 0.72] : [1];\n    const subOffsets = bladeCount === 3 ? [-0.6, 0.55, 0.05] : [0];\n    const bendSigns = bladeCount === 3 ? [1, -0.82, 0.65] : [1];\n    for (let b = 0; b < bladeCount; b++) {\n      const baseV = verts.length / 4;\n      const subYaw = subAngles[b];\n      const subH = subHeights[b];\n      const subOff = subOffsets[b];\n      const bendSign = bendSigns[b];\n      for (const [height, bend] of b === 0 ? tall : short) {\n        const i = verts.length / 4;\n        const plume = 1.5 * Math.sin(clamp((height - 0.62) / 0.38, 0, 1) * Math.PI);\n        const taper = bladeCount === 1 ? lerp(1 - 0.65 * height, plume, smoothstep(0.62, 0.72, height)) : (1 - height) ** 0.74;\n        verts.push(-0.5 * taper, height, bend * bendSign, subYaw, 0.5 * taper, height, bend * bendSign, subYaw);\n        subs.push(subH, subOff, subH, subOff);\n        if (i > baseV) indices.push(i - 2, i - 1, i, i - 1, i + 1, i);\n      }\n      const tip = verts.length / 4;\n      verts.push(0, 1, 0.44 * bendSign, subYaw);\n      subs.push(subH, subOff);\n      indices.push(tip - 2, tip - 1, tip);\n    }\n    const vboVert = gl.createBuffer();\n    gl.bindBuffer(gl.ARRAY_BUFFER, vboVert);\n    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(verts), gl.STATIC_DRAW);\n    const vboSub = gl.createBuffer();\n    gl.bindBuffer(gl.ARRAY_BUFFER, vboSub);\n    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(subs), gl.STATIC_DRAW);\n    const ibo = gl.createBuffer();\n    gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, ibo);\n    gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, new Uint16Array(indices), gl.STATIC_DRAW);\n    return { vboVert, vboSub, ibo, indexCount: indices.length };\n  }\n  function buildGrassInstances(gl, hf, totalCount, mainTpl, accentTpl) {\n    const accentCount = Math.max(120, Math.round(totalCount * 0.05));\n    const mainCount = totalCount - accentCount;\n    const rng = mulberry32(8191);\n    function fillBatch(count) {\n      const posData = new Float32Array(count * 4);\n      const metaData = new Float32Array(count * 4);\n      let placed = 0;\n      for (let i = 0; i < count; ++i) {\n        const uR = (i + rng()) / count;\n        const r = 5.8 + 102.2 * uR / (1 + 5 * (1 - uR));\n        const uA = rng() * 2 - 1;\n        const az = (0.45 * uA + 0.55 * uA ** 9) * 90 * DEG;\n        const x = r * Math.sin(az);\n        const z = -r * Math.cos(az);\n        const y = hf.H(x, z);\n        if (y < 1.1) continue;\n        const n = hf.normalAt(x, z, 0.5);\n        if (n[1] < 0.7) continue;\n        const seed = rng();\n        const yaw = rng() * TAU;\n        const hScale = (0.32 + rng() * 0.36) * (1 + 0.3 * smoothstep(13, 42, r));\n        const o = placed * 4;\n        posData[o] = x;\n        posData[o + 1] = y;\n        posData[o + 2] = z;\n        posData[o + 3] = seed;\n        metaData[o] = n[0];\n        metaData[o + 1] = n[2];\n        metaData[o + 2] = yaw;\n        metaData[o + 3] = hScale;\n        placed++;\n      }\n      return { posData, metaData, count: placed };\n    }\n    function makeInstVao(tpl, batch) {\n      const vao = gl.createVertexArray();\n      gl.bindVertexArray(vao);\n      gl.bindBuffer(gl.ARRAY_BUFFER, tpl.vboVert);\n      gl.enableVertexAttribArray(0);\n      gl.vertexAttribPointer(0, 4, gl.FLOAT, false, 0, 0);\n      gl.bindBuffer(gl.ARRAY_BUFFER, tpl.vboSub);\n      gl.enableVertexAttribArray(1);\n      gl.vertexAttribPointer(1, 2, gl.FLOAT, false, 0, 0);\n      const vboPos = gl.createBuffer();\n      gl.bindBuffer(gl.ARRAY_BUFFER, vboPos);\n      gl.bufferData(gl.ARRAY_BUFFER, batch.posData, gl.STATIC_DRAW);\n      gl.enableVertexAttribArray(2);\n      gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 0, 0);\n      gl.vertexAttribDivisor(2, 1);\n      const vboMeta = gl.createBuffer();\n      gl.bindBuffer(gl.ARRAY_BUFFER, vboMeta);\n      gl.bufferData(gl.ARRAY_BUFFER, batch.metaData, gl.STATIC_DRAW);\n      gl.enableVertexAttribArray(3);\n      gl.vertexAttribPointer(3, 4, gl.FLOAT, false, 0, 0);\n      gl.vertexAttribDivisor(3, 1);\n      gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, tpl.ibo);\n      gl.bindVertexArray(null);\n      return { vao, count: batch.count, indexCount: tpl.indexCount, buffers: [vboPos, vboMeta] };\n    }\n    const mainBatch = fillBatch(mainCount);\n    const accentBatch = fillBatch(accentCount);\n    return {\n      main: makeInstVao(mainTpl, mainBatch),\n      accent: makeInstVao(accentTpl, accentBatch),\n      totalInstances: mainBatch.count + accentBatch.count\n    };\n  }\n  function buildMeadowRibbonTemplate(gl) {\n    const segs = 6;\n    const verts = [];\n    const indices = [];\n    const peakRaw = [0.67, 0.95, 0.84, 1.08, 0.89, 0.62];\n    const valleyRaw = [0, 0.18, 0.24, 0.3, 0.22, 0.18, 0];\n    for (let i = 0; i <= segs; i++) {\n      const u = i / segs;\n      const x = u - 0.5;\n      const arch = (1 - 4 * x * x) * 0.24;\n      verts.push(x, 0, arch, u);\n    }\n    for (let i = 0; i <= segs; i++) {\n      const u = i / segs;\n      const x = u - 0.5;\n      const env = Math.sin(u * Math.PI);\n      const arch = (1 - 4 * x * x) * 0.3;\n      verts.push(x, valleyRaw[i] * Math.pow(env, 0.45), arch, u);\n    }\n    const peakBase = 2 * (segs + 1);\n    for (let i = 0; i < segs; i++) {\n      const u = (i + 0.5 + (i % 2 === 0 ? -0.1 : 0.1)) / segs;\n      const x = u - 0.5;\n      const env = Math.pow(Math.sin(u * Math.PI), 0.35);\n      const arch = (1 - 4 * x * x) * 0.4;\n      verts.push(x, peakRaw[i] * env, arch, u);\n    }\n    for (let i = 0; i < segs; i++) {\n      const b0 = i, b1 = i + 1;\n      const m0 = segs + 1 + i, m1 = segs + 1 + i + 1;\n      const p = peakBase + i;\n      indices.push(b0, b1, m0, b1, m1, m0);\n      indices.push(m0, m1, p);\n    }\n    const vboVert = gl.createBuffer();\n    gl.bindBuffer(gl.ARRAY_BUFFER, vboVert);\n    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(verts), gl.STATIC_DRAW);\n    const ibo = gl.createBuffer();\n    gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, ibo);\n    gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, new Uint16Array(indices), gl.STATIC_DRAW);\n    return { vboVert, ibo, indexCount: indices.length };\n  }\n  function buildRibbonInstances(gl, hf, totalCount, tpl) {\n    const rng = mulberry32(4391);\n    const nzShore = createNoise2D(2903);\n    const posData = new Float32Array(totalCount * 4);\n    const metaData = new Float32Array(totalCount * 4);\n    const kindData = new Float32Array(totalCount);\n    const nearSlopeTarget = Math.floor(totalCount * 0.53);\n    const shoreReedTarget = Math.floor(totalCount * 0.18);\n    const farShoreTarget = totalCount - nearSlopeTarget - shoreReedTarget;\n    let placed = 0;\n    let attempts = 0;\n    let zonePlaced = 0;\n    while (zonePlaced < nearSlopeTarget && attempts < nearSlopeTarget * 8) {\n      attempts++;\n      const uR = rng();\n      const r = 22 + Math.pow(uR, 0.77) * 234;\n      const uA = rng() * 2 - 1;\n      const wideWing = rng() < 0.18;\n      const maxDeg = wideWing ? 94 : 64;\n      const az = (0.56 * uA + 0.44 * uA * uA * uA) * maxDeg * DEG;\n      const x = r * Math.sin(az);\n      const z = -r * Math.cos(az);\n      if (hf.lakeS(x, z) < 1.003) continue;\n      const y = hf.H(x, z);\n      if (y < 0.15 || y > 78) continue;\n      const n = hf.normalAt(x, z, 0.8);\n      if (n[1] < 0.64) continue;\n      const tDist = smoothstep(16, 220, r);\n      const w = lerp(1.31, 3.3, tDist) * (0.76 + rng() * 0.52);\n      const h = lerp(0.43, 0.78, tDist) * (0.76 + rng() * 0.52);\n      const o = placed * 4;\n      posData[o] = x;\n      posData[o + 1] = y;\n      posData[o + 2] = z;\n      posData[o + 3] = rng();\n      metaData[o] = n[0];\n      metaData[o + 1] = n[2];\n      metaData[o + 2] = w;\n      metaData[o + 3] = h;\n      kindData[placed] = 0;\n      placed++;\n      zonePlaced++;\n    }\n    attempts = 0;\n    zonePlaced = 0;\n    while (zonePlaced < shoreReedTarget && attempts < shoreReedTarget * 40) {\n      attempts++;\n      const x = (rng() * 2 - 1) * 390;\n      const z = -175 - rng() * 195;\n      const s = hf.lakeS(x, z);\n      if (s < 0.996 || s > 1.095) continue;\n      if (fbm2D(nzShore, x * 0.022, z * 0.022, 2) < -0.34 && rng() < 0.55) continue;\n      const y = hf.H(x, z);\n      if (y < -0.18 || y > 2.8) continue;\n      const n = hf.normalAt(x, z, 0.8);\n      if (n[1] < 0.62) continue;\n      const w = 2.8 + rng() * 2.8;\n      const h = 1.55 + rng() * 1.35;\n      const o = placed * 4;\n      posData[o] = x;\n      posData[o + 1] = Math.max(y, -0.05);\n      posData[o + 2] = z;\n      posData[o + 3] = rng();\n      metaData[o] = n[0];\n      metaData[o + 1] = n[2];\n      metaData[o + 2] = w;\n      metaData[o + 3] = h;\n      kindData[placed] = 1;\n      placed++;\n      zonePlaced++;\n    }\n    attempts = 0;\n    zonePlaced = 0;\n    while (zonePlaced < farShoreTarget && attempts < farShoreTarget * 24) {\n      attempts++;\n      const x = (rng() * 2 - 1) * 565;\n      const z = -375 - Math.pow(rng(), 0.75) * 600;\n      const s = hf.lakeS(x, z);\n      if (s < 1.004 || s > 1.24) continue;\n      const grove = fbm2D(nzShore, x * 0.017, z * 0.021, 2);\n      const fringe = grove < -0.23 || s - 1 > 0.12 + grove * 0.27;\n      if (fringe && s > 1.047) continue;\n      const y = hf.H(x, z);\n      if (y < 0.12 || y > 58) continue;\n      const n = hf.normalAt(x, z, 1.4);\n      if (n[1] < 0.6) continue;\n      const stand = smoothstep(-0.23, 0.56, grove);\n      const w = (fringe ? 10 : lerp(8, 16, stand)) * (0.7 + rng() * 0.6);\n      const h = (fringe ? 2.8 : lerp(5, 17, stand)) * (0.6 + rng() * 0.75);\n      const o = placed * 4;\n      posData[o] = x;\n      posData[o + 1] = y;\n      posData[o + 2] = z;\n      posData[o + 3] = rng();\n      metaData[o] = n[0];\n      metaData[o + 1] = n[2];\n      metaData[o + 2] = w;\n      metaData[o + 3] = h;\n      kindData[placed] = fringe ? 0 : 2;\n      placed++;\n      zonePlaced++;\n    }\n    const vao = gl.createVertexArray();\n    gl.bindVertexArray(vao);\n    gl.bindBuffer(gl.ARRAY_BUFFER, tpl.vboVert);\n    gl.enableVertexAttribArray(0);\n    gl.vertexAttribPointer(0, 4, gl.FLOAT, false, 0, 0);\n    const vboPos = gl.createBuffer();\n    gl.bindBuffer(gl.ARRAY_BUFFER, vboPos);\n    gl.bufferData(gl.ARRAY_BUFFER, posData.subarray(0, placed * 4), gl.STATIC_DRAW);\n    gl.enableVertexAttribArray(1);\n    gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 0, 0);\n    gl.vertexAttribDivisor(1, 1);\n    const vboMeta = gl.createBuffer();\n    gl.bindBuffer(gl.ARRAY_BUFFER, vboMeta);\n    gl.bufferData(gl.ARRAY_BUFFER, metaData.subarray(0, placed * 4), gl.STATIC_DRAW);\n    gl.enableVertexAttribArray(2);\n    gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 0, 0);\n    gl.vertexAttribDivisor(2, 1);\n    const vboKind = gl.createBuffer();\n    gl.bindBuffer(gl.ARRAY_BUFFER, vboKind);\n    gl.bufferData(gl.ARRAY_BUFFER, kindData.subarray(0, placed), gl.STATIC_DRAW);\n    gl.enableVertexAttribArray(3);\n    gl.vertexAttribPointer(3, 1, gl.FLOAT, false, 0, 0);\n    gl.vertexAttribDivisor(3, 1);\n    gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, tpl.ibo);\n    gl.bindVertexArray(null);\n    return { vao, count: placed, indexCount: tpl.indexCount, buffers: [vboPos, vboMeta, vboKind] };\n  }\n  function buildLakeMesh(gl, skyline) {\n    const { ridge, sn, cs } = skyline;\n    const first = Math.floor(ridge.length * 0.14);\n    const last = ridge.length - 1 - first;\n    const pos = new Float32Array((last - first + 1) * 6);\n    const idx = new Uint16Array((last - first) * 6);\n    for (let j = first; j <= last; j++) {\n      const i = j - first;\n      pos.set([160 * sn[j], -160 * cs[j], ridge[j], 980 * sn[j], -980 * cs[j], ridge[j]], i * 6);\n      const a = 2 * i;\n      if (j < last) idx.set([a, a + 1, a + 2, a + 2, a + 1, a + 3], i * 6);\n    }\n    const vao = gl.createVertexArray();\n    gl.bindVertexArray(vao);\n    const vbo = gl.createBuffer();\n    gl.bindBuffer(gl.ARRAY_BUFFER, vbo);\n    gl.bufferData(gl.ARRAY_BUFFER, pos, gl.STATIC_DRAW);\n    gl.enableVertexAttribArray(0);\n    gl.vertexAttribPointer(0, 3, gl.FLOAT, false, 0, 0);\n    const ibo = gl.createBuffer();\n    gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, ibo);\n    gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, idx, gl.STATIC_DRAW);\n    gl.bindVertexArray(null);\n    return { vao, count: idx.length, buffers: [vbo, ibo] };\n  }\n  function buildBirdFlock(gl, count = 28) {\n    const verts = new Float32Array([\n      0,\n      0,\n      0.34,\n      -0.52,\n      0.04,\n      0.06,\n      0,\n      0,\n      -0.22,\n      -0.52,\n      0.04,\n      0.06,\n      -1,\n      0,\n      -0.18,\n      -0.46,\n      0,\n      -0.14,\n      0,\n      0,\n      0.34,\n      0,\n      0,\n      -0.22,\n      0.52,\n      0.04,\n      0.06,\n      0.52,\n      0.04,\n      0.06,\n      0.46,\n      0,\n      -0.14,\n      1,\n      0,\n      -0.18\n    ]);\n    const rng = mulberry32(2026);\n    const orbitData = new Float32Array(count * 4);\n    const paramData = new Float32Array(count * 4);\n    for (let i = 0; i < count; i++) {\n      const cluster = i < count * 0.6 ? 0 : 1;\n      const cx = cluster === 0 ? -55 + (rng() - 0.5) * 140 : 145 + (rng() - 0.5) * 150;\n      const cz = cluster === 0 ? -420 + (rng() - 0.5) * 160 : -580 + (rng() - 0.5) * 180;\n      const alt = 58 + rng() * 72;\n      const rad = 52 + rng() * 95;\n      orbitData.set([cx, alt, cz, rad], i * 4);\n      const speed = (0.09 + rng() * 0.07) * (cluster === 0 ? 1 : -1);\n      const phase = rng() * TAU;\n      const flapRate = 6.2 + rng() * 3.4;\n      const scale = 1.45 + rng() * 1.15;\n      paramData.set([speed, phase, flapRate, scale], i * 4);\n    }\n    const vao = gl.createVertexArray();\n    gl.bindVertexArray(vao);\n    const vboMesh = gl.createBuffer();\n    gl.bindBuffer(gl.ARRAY_BUFFER, vboMesh);\n    gl.bufferData(gl.ARRAY_BUFFER, verts, gl.STATIC_DRAW);\n    gl.enableVertexAttribArray(0);\n    gl.vertexAttribPointer(0, 3, gl.FLOAT, false, 0, 0);\n    const vboOrbit = gl.createBuffer();\n    gl.bindBuffer(gl.ARRAY_BUFFER, vboOrbit);\n    gl.bufferData(gl.ARRAY_BUFFER, orbitData, gl.STATIC_DRAW);\n    gl.enableVertexAttribArray(1);\n    gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 0, 0);\n    gl.vertexAttribDivisor(1, 1);\n    const vboParam = gl.createBuffer();\n    gl.bindBuffer(gl.ARRAY_BUFFER, vboParam);\n    gl.bufferData(gl.ARRAY_BUFFER, paramData, gl.STATIC_DRAW);\n    gl.enableVertexAttribArray(2);\n    gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 0, 0);\n    gl.vertexAttribDivisor(2, 1);\n    gl.bindVertexArray(null);\n    return { vao, vertCount: 12, instanceCount: count, buffers: [vboMesh, vboOrbit, vboParam] };\n  }\n\n  // src/scenery/ground-meadow-shaders.ts\n  var MEADOW_WIND = `\n// Shared broad rolling wind-gust field driven directly by sky-base uWindVec.\nfloat meadowWindWave(vec2 xz, vec4 windVec) {\n  float spd = windVec.z;\n  float t = windVec.w;\n  vec2 wDir = spd > 0.05 ? windVec.xy / spd : vec2(0.85, -0.52);\n  vec2 perp = vec2(-wDir.y, wDir.x);\n  float along = dot(xz, wDir);\n  float across = dot(xz, perp);\n  float warp = mVnoise(xz * 0.035 - wDir * t * 0.08) * 3.4;\n  float w1 = sin(along * 0.145 - t * (0.85 + spd * 0.24) + warp);\n  float w2 = sin(along * 0.062 + across * 0.048 - t * (0.45 + spd * 0.13) + 1.7);\n  return clamp(0.5 + 0.34 * w1 + 0.22 * w2, 0.0, 1.0);\n}\n`;\n  var MEADOW_COMMON_GLSL = `\n${GALLERY_LIGHT}\nfloat mFbm2(vec2 p) {\n  float s = 0.0, a = 0.5;\n  for (int i = 0; i < 4; ++i) {\n    s += a * mVnoise(p);\n    p = mat2(0.80, -0.60, 0.60, 0.80) * p * 2.03 + vec2(17.1, 31.7);\n    a *= 0.5;\n  }\n  return s;\n}\nfloat mFbm2Lo(vec2 p) {\n  float s = 0.5 * mVnoise(p);\n  p = mat2(0.80, -0.60, 0.60, 0.80) * p * 2.05 + vec2(11.3, 23.1);\n  s += 0.25 * mVnoise(p);\n  return s / 0.75;\n}\nfloat lakeS(vec2 p) {\n  float cx = -28.0 + 72.0 * sin(p.y * 0.0046) + 28.0 * cos(p.y * 0.0092 + 0.7);\n  float hw = 245.0 + 95.0 * smoothstep(230.0, 520.0, -p.y) - 55.0 * smoothstep(640.0, 840.0, -p.y)\n           + 24.0 * sin(p.y * 0.013 + 1.1);\n  float dx = abs(p.x - cx) / hw;\n  float dz = abs(p.y + 520.0) / 290.0;\n  float base = pow(pow(dx, 2.4) + pow(dz, 2.4), 1.0 / 2.4);\n  float cove = 0.036 * sin(p.x * 0.014 + p.y * 0.011) + 0.022 * cos(p.x * 0.027 - p.y * 0.019);\n  return base + cove;\n}\nfloat lakeDepth(vec2 p) {\n  float s = lakeS(p);\n  return s < 1.0 ? 34.0 * (1.0 - s * s) : 0.0;\n}\n// Natural realistic alpine meadow palette (olive, emerald hollows, sunlit yellow-green, muted sage, ochre dry patches).\nvec3 meadowPatchColor(vec2 xz) {\n  float pMacro = mFbm2Lo(xz * 0.024 + vec2(4.2, -7.1));\n  float pMid = mFbm2Lo(xz * 0.095 + vec2(-13.4, 6.8));\n  float pDry = smoothstep(0.61, 0.79, pMacro * 0.72 + pMid * 0.28);\n  vec3 deepHollow = vec3(0.019, 0.060, 0.037);\n  vec3 highlandGreen = vec3(0.044, 0.124, 0.058);\n  vec3 sunlitOlive = vec3(0.113, 0.170, 0.063);\n  vec3 mutedSage = vec3(0.105, 0.136, 0.072);\n  vec3 ochreDry = vec3(0.225, 0.172, 0.062);\n  vec3 col = mix(deepHollow, highlandGreen, smoothstep(0.22, 0.72, pMacro));\n  col = mix(col, sunlitOlive, smoothstep(0.46, 0.86, pMid) * 0.58);\n  col = mix(col, mutedSage, smoothstep(0.56, 0.88, 1.0 - pMacro) * 0.36);\n  col = mix(col, ochreDry, pDry * 0.52);\n  return col;\n}\n// Seasonal alpine meadow transform driven by sky-base uSeasonTint (0 spring, 1 summer, 2 autumn, 3 winter).\nvec3 applySeasonMeadow(vec3 col, vec2 xz, float tipFactor) {\n  float sid = uSeasonTint.w;\n  vec3 c = col * uSeasonTint.rgb;\n  if (sid < 0.5) {\n    // Spring: fresh vibrant green + delicate wildflower flecks (buttercup yellow & alpine lavender-white).\n    float wf = mVnoise(xz * 0.72 + vec2(5.1, -3.7));\n    float wf2 = mVnoise(xz * 1.45 - vec2(9.2, 6.4));\n    float bloom = smoothstep(0.76, 0.90, wf * 0.62 + wf2 * 0.38) * smoothstep(0.35, 0.90, tipFactor);\n    vec3 flowerCol = mix(vec3(0.46, 0.39, 0.08), vec3(0.38, 0.34, 0.44), step(0.56, wf2));\n    c = mix(c, flowerCol, bloom * 0.65);\n  } else if (sid > 1.5 && sid < 2.5) {\n    // Autumn: warm golden ochre, amber sedge & russet heather sweeps.\n    float patchA = mFbm2Lo(xz * 0.022 + vec2(-6.3, 11.4));\n    vec3 goldOchre = vec3(0.265, 0.162, 0.042);\n    vec3 russet = vec3(0.205, 0.088, 0.032);\n    vec3 autTarget = mix(russet, goldOchre, smoothstep(0.25, 0.78, patchA));\n    c = mix(c, autTarget * (0.72 + 0.58 * tipFactor), 0.54 + 0.24 * tipFactor);\n  } else if (sid > 2.5) {\n    // Winter: dormant muted straw/sage under frost & snow cover.\n    float l = dot(c, vec3(0.2126, 0.7152, 0.0722));\n    c = mix(vec3(l) * vec3(0.95, 0.92, 0.84), c, 0.42);\n  }\n  return c;\n}\n${MEADOW_WIND}\n// Keep the outer ripple inside its cell, so a single lookup suffices.\nvec2 rainRipple(vec2 p, float t) {\n  vec2 cell = floor(p);\n  vec2 seed = vec2(mHash(cell), mHash(cell + 17.0));\n  float phase = fract(t * (1.25 + 0.75 * seed.x) + seed.y);\n  vec2 delta = fract(p) - 0.5 - (seed - 0.5) * 0.24;\n  float d = length(delta);\n  float ring = d - phase * 0.34;\n  float env = (1.0 - phase) * smoothstep(0.0, 0.13, phase) * (1.0 - smoothstep(0.30, 0.38, d));\n  return (delta / max(d, 0.015)) * (cos(ring * 36.0) * exp(-ring * ring * 122.0) * env);\n}\n`;\n  var TERRAIN_VS = `#version 300 es\nprecision highp float;\nlayout(location = 0) in vec3 aPos;\nlayout(location = 1) in vec3 aNor;\nlayout(location = 2) in float aAO;\nuniform mat4 uViewProj;\nout vec3 vWorld;\nout vec3 vNormal;\nout float vAO;\nvoid main() {\n  vWorld = aPos;\n  vNormal = aNor;\n  vAO = aAO;\n  gl_Position = uViewProj * vec4(aPos, 1.0);\n}`;\n  var TERRAIN_FS = `#version 300 es\nprecision highp float;\nprecision highp int;\nprecision highp sampler2D;\n${SKY_BASE_GLSL}\n${MEADOW_COMMON_GLSL}\n\nuniform vec3 uCamPos;\nuniform vec3 uSunColor;\nuniform vec3 uAmbientColor;\nin vec3 vWorld;\nin vec3 vNormal;\nin float vAO;\nout vec4 oFrag;\n\nfloat meadowFibres(vec2 field, float footprint, float nearGrass) {\n  // Group the strands into soft fans. Fade each octave as its cells\n  // shrink below one pixel. Only the lighting moves with the wind.\n  float fan = mVnoise(field * vec2(116.0, 63.0)) - 0.5;\n  field.x += 0.0036 * fan - 0.14 * field.y;\n  float tuft = mVnoise(field * vec2(455.0, 168.0)) - 0.5;\n  float fibre = mVnoise(field * vec2(958.0, 452.0) + 0.56 * tuft) - 0.5;\n  float fine = 1.0 - smoothstep(0.55, 1.25, 958.0 * footprint);\n  float medium = 1.0 - smoothstep(0.55, 1.25, 455.0 * footprint);\n  return 0.13 * fan + (0.24 + 0.15 * nearGrass) * medium * tuft + 0.64 * fine * fibre;\n}\n\nvec3 bumpN(vec3 n, vec3 p, float h) {\n  vec3 dpx = dFdx(p), dpy = dFdy(p);\n  float dhx = dFdx(h), dhy = dFdy(h);\n  vec3 r1 = cross(dpy, n), r2 = cross(n, dpx);\n  float det = dot(dpx, r1);\n  if (abs(det) < 1e-8) return n;\n  vec3 g = sign(det) * (dhx * r1 + dhy * r2);\n  return normalize(abs(det) * n - g);\n}\n\nvoid main() {\n  vec3 p = vWorld;\n  vec3 ng = normalize(vNormal);\n  float dist = length(p - uCamPos);\n  float wet = uWeatherEnv.x;\n  float winter = uWeatherEnv.y;\n  float night = uAtmosphereExt.z;\n  float storm = uAtmosphereExt.y;\n\n  // Slanted strata and gullies in metres. Use the same erosion field for\n  // the snow boundary, the cliff normals and the shadowed rock faces.\n  vec2 face = vec2(p.x + p.z * 0.39 + p.y * 0.46, p.y - p.z * 0.23);\n  // Skip six octaves under the meadow. Derivatives below stay outside\n  // this branch so neighbouring fragments agree along the timberline.\n  float erosion = 0.5, seam = 0.5;\n  if (p.y > 110.0) {\n    erosion = mFbm2(face * vec2(0.021, 0.009));\n    seam = mFbm2Lo(face * vec2(0.095, 0.031) + erosion * 4.0);\n  }\n  float mass = mFbm2Lo(p.xz * 0.003);\n  float crag = smoothstep(110.0, 315.0, p.y);\n  float relief = (erosion * 13.0 + seam * 2.3) * crag;\n  vec3 n = bumpN(ng, p, relief);\n  float line = mix(445.0, 95.0, winter) + 240.0 * (mass - 0.5) + 190.0 * (erosion - 0.5);\n  float hold = smoothstep(0.45, 0.90, n.y + 0.34 * (1.0 - vAO) + (seam - 0.5) * 0.64);\n  float snow = smoothstep(line - 74.0, line + 90.0, p.y) * hold;\n  vec3 alb = mix(vec3(0.046, 0.060, 0.092), vec3(0.204, 0.199, 0.191), erosion * 0.76 + seam * 0.24);\n  alb *= 0.65 + 0.64 * seam;\n  // Use angular coordinates about the fixed gallery eye. At grazing\n  // angles a metre of ground can project to a fraction of a pixel, while\n  // the upright fibres above it are still several pixels tall. The field\n  // stays anchored to the valley through camera pan and resize.\n  vec3 ray = (p - uCamPos) / dist;\n  vec2 field = vec2(2.0 * ray.x / max(1.0 - ray.z, 0.5), ray.y);\n  vec2 pixel = fwidth(field);\n  float footprint = max(pixel.x, pixel.y);\n  float groundSpan = length(fwidth(p.xz));\n  float pasture = (1.0 - crag) * smoothstep(0.5, 0.83, ng.y);\n  float nap = 0.0;\n  float nearGrass = 1.0 - smoothstep(20.0, 205.0, dist);\n  if (pasture > 0.0) {\n    float broad = mFbm2Lo(p.xz * 0.008 + 3.7);\n    float patchTone = (mVnoise(p.xz * vec2(0.102, 0.204)) - 0.5) * (1.0 - smoothstep(2.0, 6.0, groundSpan));\n    float gust = 0.0;\n    nap = meadowFibres(field, footprint, nearGrass);\n    vec3 hillside = mix(vec3(0.013, 0.059, 0.043), vec3(0.104, 0.166, 0.071),\n                        smoothstep(0.15, 0.84, broad + 0.24 * (mass - 0.5)));\n    if (nearGrass > 0.0) {\n      gust = (meadowWindWave(p.xz, uWindVec) - 0.5) * nearGrass * (1.0 - smoothstep(4.0, 16.0, groundSpan));\n      vec3 blades = mix(vec3(0.018, 0.064, 0.035), vec3(0.069, 0.139, 0.052), 0.5 + patchTone);\n      hillside = mix(hillside, blades * (0.46 + 0.32 * smoothstep(12.0, 147.0, dist)), nearGrass);\n    }\n    nap *= (0.44 + 0.60 * nearGrass) * (1.0 + 0.32 * gust);\n    hillside *= 0.94 + 0.34 * patchTone + 0.13 * mass + 0.22 * gust;\n    hillside = applySeasonMeadow(hillside, p.xz, 0.35);\n    float bank = smoothstep(0.04, 1.42, p.y + 0.55 * patchTone + 0.62 * nap);\n    alb = mix(alb, hillside * mix(0.54, 1.0, bank), pasture);\n    float drift = smoothstep(0.52 - winter * 0.45, 0.82 - winter * 0.56, broad + 0.15 * patchTone);\n    snow = max(snow, winter * drift * pasture) * (1.0 - 0.61 * nearGrass);\n  }\n\n  alb = mix(alb * (1.0 - 0.32 * wet), vec3(0.73, 0.81, 0.94), snow);\n  float sh = sampleCloudShadow(p.xz);\n  float key = max(dot(n, uSunDir), 0.0);\n  float ao = vAO * (0.52 + 0.48 * n.y);\n  float lowSun = 1.0 - smoothstep(0.16, 0.45, uSunDir.y);\n  float valley = 1.0 - smoothstep(65.0, 550.0, p.y);\n  // Cool open shade below the sun line. The highest snow catches the last\n  // direct light, even when the saddle is already in shadow.\n  float shelter = 1.0 - valley * lowSun * 0.69;\n  vec3 fill = mix(uAmbientColor, vec3(0.20, 0.26, 0.49), lowSun * 0.52 * (1.0 - night));\n  vec3 col = alb * (fill * (0.31 + 0.52 * ao) + uSunColor * (0.49 * key * sh * shelter));\n  col += uSunColor * (0.026 * snow * crag * sh * smoothstep(0.15, 0.84, n.y));\n  col += uAmbientColor * (0.034 * wet * (1.0 - snow) * smoothstep(10.0, 120.0, dist));\n  // Soft root shadow and a translucent, warm comb of backlit tips.\n  // Snow buries most of the pile, but preserves the relief underneath.\n  float grazing = 1.0 - abs(dot(ng, ray));\n  float velvet = pasture * (1.0 - 0.42 * snow);\n  col *= 1.0 + velvet * nap;\n  float back = max(dot(ray, uSunDir), 0.0);\n  float through = (0.38 + 0.62 * back * back * back) * nearGrass;\n  float tips = max(nap + 0.04, 0.0) * 0.105 * shelter\n             + through * max(0.0, 0.031 + 0.034 * lowSun + 0.14 * nap);\n  col += uSunColor * vec3(0.21, 0.30, 0.095) * uSeasonTint.rgb * sh\n       * (velvet * grazing * tips * (1.0 - snow));\n  col += vec3(0.55, 0.68, 0.96) * uWeatherEnv.w * alb;\n  col *= mix(vec3(1.0), vec3(0.55, 0.75, 1.06), night);\n\n  // Thin, broken inversion layer. Leave the upper rock facets clear.\n  float mist = smoothstep(570.0, 2050.0, dist) * exp(-max(p.y, 0.0) * 0.0055);\n  mist *= (0.09 + 0.12 * storm + 0.06 * lowSun) * (0.57 + mass);\n  col = mix(col, uGroundFog.rgb, mist);\n  vec3 air = applyAerialPerspective(col, p, uCamPos);\n  col = mix(air, col, (0.09 + 0.27 * crag) * (1.0 - uAtmosphereExt.x));\n  oFrag = vec4(galleryGrade(col), 1.0);\n}`;\n  var GRASS_VS = `#version 300 es\nprecision highp float;\n\nlayout(location = 0) in vec4 aVert;    // x: side (-0.5..0.5), y: height (0..1), z: base bend, w: sub-blade yaw\nlayout(location = 1) in vec2 aSub;     // x: sub-blade height scale, y: sub-blade radial offset\nlayout(location = 2) in vec4 aInstPos; // xyz: world root position, w: seed (0..1)\nlayout(location = 3) in vec4 aInstMeta;// x: terrain N.x, y: terrain N.z, z: yaw, w: height scale\n\nuniform mat4 uViewProj;\nuniform vec3 uCamPos;\nuniform vec4 uWindVec;     // xy: wind velocity m/s, z: speed, w: time\nuniform float uKind;       // 0.0 = main 3-blade tuft, 1.0 = taller golden dry seedhead accent\n\nout vec3 vWorld;\nout vec3 vNormal;\nflat out vec3 vTerrainN;\nout float vH;\nflat out float vSeed;\nflat out float vGust;\nflat out float vPatchTone;\n\n${GALLERY_NOISE}\n${MEADOW_WIND}\n\nvoid main() {\n  vec3 root = aInstPos.xyz;\n  float seed = aInstPos.w;\n  vec3 toCam = uCamPos - root;\n  float dist = length(toCam);\n\n  // Taper whole tufts into the fine pasture, staggering the last tips.\n  float fadeEnd = mix(53.0, 108.0, fract(seed * 17.31));\n  float farSink = 1.0 - smoothstep(15.0, fadeEnd, dist);\n  float widthBoost = (1.10 + 1.72 * smoothstep(12.0, 51.0, dist)) * sqrt(farSink);\n  float h = aVert.y;\n  float side = sign(aVert.x);\n\n  float baseH = aInstMeta.w * aSub.x * (uKind > 0.5 ? 1.36 : 1.0) * farSink;\n  float baseW = (uKind > 0.5 ? 0.025 : 0.048) * (0.84 + 0.34 * fract(seed * 7.13)) * widthBoost;\n\n  // Cylindrical-twist + subtle view-facing yaw bias (~34%) so blades never collapse paper-thin edge-on.\n  float rawYaw = aInstMeta.z + aVert.w;\n  vec2 axis = vec2(sin(rawYaw), cos(rawYaw));\n  vec2 facing = normalize(toCam.xz);\n  axis *= dot(axis, facing) < 0.0 ? -1.0 : 1.0;\n  vec2 dir = normalize(mix(axis, facing, 0.34));\n  vec3 right = vec3(dir.y, 0.0, -dir.x);\n  vec3 fwd = vec3(dir.x, 0.0, dir.y);\n\n  // Dual-frequency wind driven directly by sky-base.js uWindVec.\n  float spd = uWindVec.z;\n  float t = uWindVec.w;\n  vec2 wDir = spd > 0.05 ? uWindVec.xy / spd : vec2(0.85, -0.52);\n  vec2 wPerp = vec2(-wDir.y, wDir.x);\n  float along = dot(root.xz, wDir);\n  float gust = meadowWindWave(root.xz, uWindVec);\n\n  float flutter = sin(t * (2.6 + spd * 0.28) + seed * 43.0 + along * 0.85) * 0.55\n                + sin(t * (4.7 + spd * 0.35) + seed * 19.3) * 0.45;\n  float bendStrength = (0.04 + clamp(spd / 16.0, 0.0, 1.15) * 0.52) * (uKind > 0.5 ? 1.28 : 1.0);\n  float leanAmt = (0.14 + 0.86 * gust) * bendStrength + flutter * (0.025 + 0.045 * clamp(spd / 14.0, 0.0, 1.0));\n  float h2 = h * h;\n\n  float naturalArc = aVert.z * (0.75 + 0.5 * fract(seed * 3.7)) * baseH * h2;\n  vec2 windDisp = wDir * (leanAmt * baseH * h2) + wPerp * (flutter * 0.035 * baseH * h2);\n  float droop = (length(windDisp) + abs(naturalArc)) * 0.28 * h;\n\n  vec3 localPos = right * (aVert.x * baseW + aSub.y * 0.036)\n                + fwd * naturalArc\n                + vec3(windDisp.x, baseH * h - droop - 0.035, windDisp.y);\n  vec3 worldPos = root + localPos;\n\n  vec3 tN = vec3(aInstMeta.x, sqrt(max(1.0 - aInstMeta.x * aInstMeta.x - aInstMeta.y * aInstMeta.y, 0.05)), aInstMeta.y);\n  vec3 bladeN = normalize(fwd * 0.52 + right * (side * 0.68) + vec3(0.0, 0.56 + 0.34 * h, 0.0));\n\n  vWorld = worldPos;\n  vNormal = bladeN;\n  vTerrainN = tN;\n  vH = h;\n  vSeed = seed;\n  vGust = gust;\n  // Colour belongs to the root, so it stays still as the tips sway.\n  vPatchTone = mVnoise(root.xz * 0.43);\n  gl_Position = uViewProj * vec4(worldPos, 1.0);\n}`;\n  var GRASS_FS = `#version 300 es\nprecision highp float;\nprecision highp int;\nprecision highp sampler2D;\n${SKY_BASE_GLSL}\n${MEADOW_COMMON_GLSL}\n\nuniform vec3 uCamPos;\nuniform vec3 uSunColor;\nuniform vec3 uAmbientColor;\n\nin vec3 vWorld;\nin vec3 vNormal;\nflat in vec3 vTerrainN;\nin float vH;\nflat in float vSeed;\nflat in float vGust;\nflat in float vPatchTone;\nuniform float uKind;\nout vec4 oFrag;\n\nvoid main() {\n  // ZERO discard: 100% opaque hardware Early-Z geometry.\n  vec3 V = normalize(uCamPos - vWorld);\n  vec3 bN = normalize(vNormal);\n  if (!gl_FrontFacing) bN = -bN;\n  // Blend 65% terrain normal into blade normal so seams with rolling terrain vanish.\n  vec3 n = normalize(mix(bN, vTerrainN, 0.65));\n\n  // Root-to-tip AO (soft earthy shading at base, luminous tips).\n  float ao = mix(0.47, 0.89, vH * vH);\n  vec3 basePatch = mix(vec3(0.016, 0.054, 0.032), vec3(0.065, 0.13, 0.049), vPatchTone);\n  float bladeVar = 0.84 + 0.34 * fract(vSeed * 13.71);\n  vec3 tipTint = mix(vec3(0.085, 0.19, 0.079), vec3(0.21, 0.22, 0.089), fract(vSeed * 5.31));\n  vec3 alb = mix(basePatch * 0.72, mix(basePatch * 1.24, tipTint, 0.40), smoothstep(0.15, 0.95, vH)) * bladeVar;\n\n  if (uKind > 0.5) {\n    vec3 dryStalk = vec3(0.25, 0.19, 0.068);\n    vec3 goldenPlume = vec3(0.47, 0.35, 0.135);\n    alb = mix(dryStalk, goldenPlume, smoothstep(0.55, 0.88, vH)) * (0.86 + 0.28 * fract(vSeed * 9.7));\n  } else {\n    alb = applySeasonMeadow(alb, vWorld.xz, vH);\n  }\n\n  float wetness = uWeatherEnv.x;\n  float snowCov = uWeatherEnv.y;\n  float lightning = uWeatherEnv.w;\n\n  // Frost & powdery snow dusting on upper grass blades in snow/winter.\n  float frostMask = snowCov * mix(0.42, 1.0, smoothstep(0.01, 0.56, vH + (fract(vSeed * 19.3) - 0.5) * 0.35));\n  alb = mix(alb, vec3(0.74, 0.80, 0.88), frostMask * 0.84);\n  // Rain wetness deepens grass saturation & adds specular glossy sheen.\n  float dryWet = wetness * (1.0 - frostMask);\n  alb *= mix(1.0, 0.72, dryWet * 0.75);\n\n  float cloudSh = sampleCloudShadow(vWorld.xz);\n  float ndl = max(dot(n, uSunDir), 0.0);\n  float wrapDiff = clamp((dot(n, uSunDir) + 0.34) / 1.34, 0.0, 1.0);\n\n  // Warm backlit sun translucency (SSS) concentrated in upper blade & tips.\n  float backView = pow(clamp(dot(-V, uSunDir), 0.0, 1.0), 3.0);\n  float sssWeight = pow(clamp(vH, 0.0, 1.0), 1.45) * (0.38 + 0.62 * backView) * (1.0 - frostMask * 0.8);\n  vec3 sssCol = (uKind > 0.5 ? vec3(0.58, 0.42, 0.14) : vec3(0.21, 0.30, 0.095) * uSeasonTint.rgb) * uSunColor * sssWeight * cloudSh * 0.21;\n\n  float windSheen = (vGust - 0.45) * clamp(uWindVec.z / 14.0, 0.12, 1.0) * vH * 0.24;\n  float tipSpec = pow(clamp(dot(reflect(-uSunDir, bN), V), 0.0, 1.0), 14.0) * vH * 0.037 * cloudSh;\n  float wetSpec = pow(1.0 - clamp(dot(bN, V), 0.0, 1.0), 2.8) * dryWet * vH * 0.48;\n\n  vec3 skyAmb = mix(uAmbientColor * 0.46, uAmbientColor * 1.05, 0.5 + 0.5 * n.y);\n  vec3 col = alb * (uSunColor * (mix(ndl, wrapDiff, 0.45) * cloudSh * 0.46) + skyAmb * 0.78) * ao;\n  col += sssCol * ao;\n  col += alb * uSunColor * max(windSheen, 0.0) * cloudSh * 0.32;\n  col += uSunColor * tipSpec + uAmbientColor * wetSpec * ao;\n  if (lightning > 0.001) {\n    col += alb * vec3(0.52, 0.64, 0.92) * (lightning * 0.45 * ao);\n  }\n\n  // Keep the foreground quiet below the dock.\n  col *= mix(vec3(0.68, 0.82, 0.89), vec3(0.31, 0.59, 0.86), uAtmosphereExt.z);\n  col = mix(col, uGroundFog.rgb, uAtmosphereExt.x * smoothstep(4.0, 64.0, length(vWorld - uCamPos)) * 0.08);\n  oFrag = vec4(galleryGrade(col), 1.0);\n}`;\n\n  // src/scenery/ground-meadow-shaders-extra.ts\n  var RIBBON_VS = `#version 300 es\nprecision highp float;\n\nlayout(location = 0) in vec4 aVert;     // x: local X (-0.5..0.5), y: height (0..1.08), z: arch Z, w: peak phase (0..1)\nlayout(location = 1) in vec4 aInstPos;  // xyz: world root position, w: seed (0..1)\nlayout(location = 2) in vec4 aInstMeta; // x: terrain N.x, y: terrain N.z, z: width (m), w: height (m)\nlayout(location = 3) in float aInstKind;// 0.0: hillside meadow, 1.0: lakeside reed/sedge, 2.0: distant evergreens\n\nuniform mat4 uViewProj;\nuniform vec3 uCamPos;\nuniform vec4 uWindVec;\n\nout vec3 vWorld;\nout vec3 vNormal;\nout vec3 vTerrainN;\nout float vH;\nout float vU;\nout float vSeed;\nout float vGust;\nout float vKind;\n\n${GALLERY_NOISE}\n${MEADOW_WIND}\n\nvoid main() {\n  vec3 root = aInstPos.xyz;\n  float seed = aInstPos.w;\n  vec3 toCam = uCamPos - root;\n  float dist = length(toCam);\n\n  // Cylindrical Y-axis billboard with wide organic yaw variation so tuft clusters NEVER align into corduroy stripes!\n  vec2 fwdXZ = normalize(toCam.xz + vec2(1e-5, 0.0));\n  float yawJitter = (fract(seed * 23.71) - 0.5) * (aInstKind > 1.5 ? 0.95 : 1.32);\n  float cj = cos(yawJitter), sj = sin(yawJitter);\n  vec2 fRot = vec2(fwdXZ.x * cj - fwdXZ.y * sj, fwdXZ.x * sj + fwdXZ.y * cj);\n  vec3 right = vec3(fRot.y, 0.0, -fRot.x);\n  vec3 fwd = vec3(fRot.x, 0.0, fRot.y);\n\n  // Terrain-slope hugging along ribbon width so tuft clusters sit flush on rolling hills without floating ends.\n  vec3 tN = vec3(aInstMeta.x, sqrt(max(1.0 - aInstMeta.x * aInstMeta.x - aInstMeta.y * aInstMeta.y, 0.08)), aInstMeta.y);\n  float slopeRight = clamp(-(right.x * tN.x + right.z * tN.z) / max(tN.y, 0.30), -0.78, 0.78);\n\n  // Narrow peaks overlap the last blades, then blend into the bank.\n  float width = aInstMeta.z * mix(0.41, 1.0, smoothstep(50.0, 200.0, dist));\n  float height = aInstMeta.w;\n  if (aInstKind < 0.5) {\n    width *= mix(0.89, 0.56, smoothstep(85.0, 225.0, dist));\n    height *= smoothstep(14.0, 38.0, dist) * (1.79 - 0.97 * smoothstep(93.0, 251.0, dist));\n  }\n  float variation = mHash(vec2(seed * 4096.0, aVert.w * 36.0));\n  float h = aVert.y * (0.51 + 0.72 * variation);\n  float hNorm = clamp(h, 0.0, 1.0);\n  float h2 = hNorm * hNorm;\n\n  // Dual-wave wind driven by sky-base uWindVec + per-peak ripple along the serrated top edge.\n  float spd = uWindVec.z;\n  float t = uWindVec.w;\n  vec2 wDir = spd > 0.05 ? uWindVec.xy / spd : vec2(0.85, -0.52);\n  vec2 wPerp = vec2(-wDir.y, wDir.x);\n  float gust = meadowWindWave(root.xz, uWindVec);\n\n  float peakWave = sin(t * (2.2 + spd * 0.22) + seed * 37.0 + aVert.w * 7.5) * 0.65\n                 + sin(t * (3.9 + spd * 0.30) + aVert.w * 13.0) * 0.35;\n  float bendGain = (0.06 + clamp(spd / 16.0, 0.0, 1.1) * 0.44) * (aInstKind > 0.5 && aInstKind < 1.5 ? 1.20 : 1.0);\n  float lean = (0.15 + 0.85 * gust) * bendGain + peakWave * (0.03 + 0.04 * clamp(spd / 14.0, 0.0, 1.0));\n  vec2 windDisp = wDir * (lean * height * h2) + wPerp * (peakWave * 0.04 * height * h2);\n\n  if (aInstKind > 1.5) windDisp *= 0.035;\n  float xWorld = (aVert.x + (variation - 0.5) * 0.067) * width;\n  float archWorld = aVert.z * min(width * 0.22, 0.85);\n  // Break the common horizontal base of neighbouring peaks. Vary\n  // burial per root as well as per peak so the tufts taper into snow.\n  float burial = aInstKind < 0.5 ? 0.20 + 0.17 * variation + 0.11 * seed : 0.22;\n  float sinkBase = -burial * max(height, 0.4);\n  vec3 worldPos = root\n                + right * xWorld\n                + fwd * archWorld\n                + vec3(windDisp.x, height * h + xWorld * slopeRight + sinkBase - length(windDisp) * 0.22 * hNorm, windDisp.y);\n\n  vec3 cardN = normalize(fwd * 0.52 + right * (aVert.x * 0.55) + vec3(0.0, 0.62 + 0.28 * hNorm, 0.0));\n  vWorld = worldPos;\n  vNormal = cardN;\n  vTerrainN = tN;\n  vH = hNorm;\n  vU = aVert.x + 0.5;\n  vSeed = seed;\n  vGust = gust;\n  vKind = aInstKind;\n  gl_Position = uViewProj * vec4(worldPos, 1.0);\n}`;\n  var RIBBON_FS = `#version 300 es\nprecision highp float;\nprecision highp int;\nprecision highp sampler2D;\n${SKY_BASE_GLSL}\n${MEADOW_COMMON_GLSL}\n\nuniform vec3 uCamPos;\nuniform vec3 uSunColor;\nuniform vec3 uAmbientColor;\n\nin vec3 vWorld;\nin vec3 vNormal;\nin vec3 vTerrainN;\nin float vH;\nin float vU;\nin float vSeed;\nin float vGust;\nin float vKind;\nout vec4 oFrag;\n\nvoid main() {\n  vec3 V = normalize(uCamPos - vWorld);\n  vec3 bN = normalize(vNormal);\n  if (!gl_FrontFacing) bN = -bN;\n  // Blend 82% terrain normal so overlapping tuft clusters melt seamlessly into the hillside with zero horizontal bar edges!\n  vec3 n = normalize(mix(bN, normalize(vTerrainN), 0.82));\n\n  // Attenuate the internal ribs as their period approaches a pixel.\n  float phase = vU * 56.0 + vSeed * 29.0 + vH * 2.6;\n  float ribWeight = 1.0 - smoothstep(1.3, 3.1, fwidth(phase));\n  if (vKind > 1.5) {\n    // Distant evergreens share the sedge mesh. Keep their wind response\n    // small and pick up rim light only on the exposed crowns.\n    float light = smoothstep(0.15, 1.0, vH) * (0.45 + 0.55 * vSeed);\n    vec3 green = mix(vec3(0.012, 0.041, 0.038), vec3(0.045, 0.094, 0.052), light);\n    vec3 needles = mix(green, vec3(0.59, 0.70, 0.79), uWeatherEnv.y * (0.20 + 0.72 * light));\n    float key = (0.09 + 0.24 * light) * sampleCloudShadow(vWorld.xz) * smoothstep(0.04, 0.45, uSunDir.y);\n    vec3 trees = needles * (uAmbientColor * 0.77 + uSunColor * key);\n    trees += needles * vec3(0.55, 0.68, 0.96) * uWeatherEnv.w;\n    oFrag = vec4(galleryGrade(applyAerialPerspective(trees, vWorld, uCamPos)), 1.0);\n    return;\n  }\n\n  float bladeRib = 0.5 + 0.5 * sin(phase) * ribWeight;\n  float clumpVar = 0.90 + 0.20 * fract(vSeed * 11.37);\n  float ao = mix(0.74, 1.0, pow(clamp(vH, 0.0, 1.0), 1.15)) * (0.91 + 0.16 * bladeRib);\n\n  vec3 basePatch = meadowPatchColor(vWorld.xz);\n  vec3 canopyTip = vec3(0.168, 0.192, 0.056);\n  vec3 groundMatch = mix(basePatch * 0.96, canopyTip * 0.88, 0.16);\n  vec3 tipTint = mix(vec3(0.175, 0.218, 0.058), vec3(0.255, 0.215, 0.068), fract(vSeed * 6.73));\n  vec3 alb = mix(groundMatch * 0.98, mix(basePatch * 1.16, tipTint, 0.34), smoothstep(0.14, 0.94, vH)) * clumpVar;\n\n  if (vKind > 0.5) {\n    // Lakeside reed / sedge clusters: lush deep emerald-olive stalks with warm golden-ochre plumes hugging the water bank.\n    vec3 sedgeBase = mix(groundMatch * 0.85, vec3(0.036, 0.082, 0.034), 0.65);\n    vec3 sedgeTip = mix(vec3(0.21, 0.20, 0.068), vec3(0.32, 0.25, 0.085), fract(vSeed * 9.1));\n    alb = mix(sedgeBase, sedgeTip, smoothstep(0.20, 0.90, vH)) * clumpVar;\n  }\n  alb = applySeasonMeadow(alb, vWorld.xz, vH);\n\n  float wetness = uWeatherEnv.x;\n  float snowCov = uWeatherEnv.y;\n  float lightning = uWeatherEnv.w;\n\n  // Match terrain snowdrift + upper-tip frost dusting so mid-field ribbons melt seamlessly into snowy hillsides.\n  float driftNoise = snowCov > 0.0 ? mFbm2Lo(vWorld.xz * 0.016 + vec2(5.1, -3.4)) : 0.0;\n  float frostMask = snowCov * (0.65 + 0.20 * smoothstep(0.15, 0.81, vH) + 0.15 * driftNoise);\n  alb = mix(alb, vec3(0.76, 0.82, 0.89), frostMask * 0.86);\n  float dryWet = wetness * (1.0 - frostMask);\n  alb *= mix(1.0, 0.70, dryWet * 0.80);\n\n  float cloudSh = sampleCloudShadow(vWorld.xz);\n  float ndl = max(dot(n, uSunDir), 0.0);\n  float wrapDiff = clamp((dot(n, uSunDir) + 0.36) / 1.36, 0.0, 1.0);\n\n  float backView = pow(clamp(dot(-V, uSunDir), 0.0, 1.0), 2.8);\n  float sssWeight = pow(clamp(vH, 0.0, 1.0), 1.35) * (0.36 + 0.64 * backView) * (1.0 - frostMask * 0.85);\n  vec3 sssTint = ((vKind > 0.5) ? vec3(0.42, 0.36, 0.11) : vec3(0.28, 0.34, 0.072)) * uSeasonTint.rgb;\n  vec3 sssCol = sssTint * uSunColor * sssWeight * cloudSh * 0.068;\n\n  float windSheen = (vGust - 0.44) * clamp(uWindVec.z / 14.0, 0.15, 1.0) * vH * 0.28 * (1.0 - frostMask * 0.7);\n  float wetSheen = pow(1.0 - clamp(dot(n, V), 0.0, 1.0), 3.0) * dryWet * 0.12;\n  vec3 skyAmb = mix(uAmbientColor * 0.46, uAmbientColor * 1.05, 0.5 + 0.5 * n.y);\n  vec3 col = alb * (uSunColor * (mix(ndl, wrapDiff, 0.48) * cloudSh * 0.46) + skyAmb * 0.78) * ao;\n  col += sssCol * ao;\n  col += alb * uSunColor * max(windSheen, 0.0) * cloudSh * 0.36;\n  col += uAmbientColor * wetSheen * ao;\n  if (lightning > 0.001) {\n    col += alb * vec3(0.52, 0.65, 0.94) * (lightning * 0.42 * ao);\n  }\n\n  col *= mix(vec3(0.66, 0.77, 0.89), vec3(0.31, 0.59, 0.86), uAtmosphereExt.z);\n  if (vKind < 0.5) {\n    // Dust the same exposed tips as the snowfield beneath them.\n    float cover = smoothstep(42.0, 195.0, length(vWorld - uCamPos));\n    vec3 powder = vec3(0.73, 0.81, 0.94) * (0.83 * uAmbientColor + uSunColor * (0.49 * ndl * cloudSh));\n    col = mix(col, powder, snowCov * cover * 0.62);\n  }\n  col = applyAerialPerspective(col, vWorld, uCamPos);\n  oFrag = vec4(galleryGrade(col), 1.0);\n}`;\n  var LAKE_VS = `#version 300 es\nprecision highp float;\nlayout(location = 0) in vec3 aPos;\nuniform mat4 uViewProj;\nout vec3 vWorld;\nout float vRidge;\nvoid main() {\n  vWorld = vec3(aPos.x, 0.0, aPos.y);\n  vRidge = aPos.z;\n  gl_Position = uViewProj * vec4(vWorld, 1.0);\n}`;\n  var LAKE_FS = `#version 300 es\nprecision highp float;\nprecision highp int;\nprecision highp sampler2D;\n${SKY_BASE_GLSL}\n${MEADOW_COMMON_GLSL}\n\nuniform vec3 uCamPos;\nuniform vec3 uSunColor;\nuniform vec3 uAmbientColor;\n\nin vec3 vWorld;\nout vec4 oFrag;\n\nin float vRidge;\n\nvoid main() {\n  vec3 p = vWorld;\n  float depth = lakeDepth(p.xz);\n  vec3 V = normalize(uCamPos - p);\n  float snowCov = uWeatherEnv.y;\n  float rainInt = uWeatherEnv.z;\n  float lightning = uWeatherEnv.w;\n  float t = uWindVec.w;\n  vec2 drift = uWindVec.xy * t;\n  float gust = mVnoise(p.xz * 0.009 - drift * 0.004);\n  // Projected wave normals stretch across the line of sight. Attenuate\n  // subpixel ripples before they can sparkle against the far shore.\n  float pixel = length(fwidth(p.xz));\n  float swell = mVnoise(p.xz * vec2(0.15, 0.24) - drift * 0.024) - 0.5;\n  float ripple = mVnoise(p.xz * vec2(0.46, 0.82) - drift * 0.078) - 0.5;\n  float strength = (0.38 + 0.054 * uWindVec.z) * (0.64 + gust) * (1.0 - 0.58 * snowCov);\n  vec2 grad = vec2(ripple * 0.014, swell * 0.025 + ripple * 0.035 / (1.0 + pixel)) * strength;\n  if (rainInt > 0.01) {\n    grad += rainRipple(p.xz * 0.14, t) * (0.044 * rainInt / (1.0 + pixel));\n  }\n  vec3 n = normalize(vec3(-grad.x, 1.0, -grad.y));\n  vec3 R = reflect(-V, n);\n  float cloudSh = sampleCloudShadow(p.xz);\n  float F = clamp(0.83 - 2.2 * max(dot(n, V), 0.0), 0.28, 0.84);\n  F *= 1.0 - 0.27 * gust + 0.14 * swell;\n\n  float slope = abs(R.y) / max(length(R.xz), 0.001);\n  float mountain = 1.0 - smoothstep(vRidge - 0.016, vRidge + 0.016, slope);\n  float cap = smoothstep(0.66 - 0.26 * snowCov, 1.0, slope / max(vRidge, 0.001));\n  vec3 reflectedRock = mix(uAmbientColor * vec3(0.13, 0.22, 0.28), uGroundFog.rgb * 0.64, cap);\n  vec3 refl = reflectedRock;\n  if (mountain < 1.0) {\n    vec3 up = vec3(R.x, abs(R.y), R.z);\n    vec3 sky = sampleBakedSky(up);\n    refl = mix(sky, reflectedRock, mountain);\n  }\n\n  // Glacial turquoise-to-deep-slate water body tint (shifts cool silver-slate in overcast/rain, icy slate in snow).\n  vec3 lightBody = uSunColor * (max(uSunDir.y, 0.0) * cloudSh * 0.32) + uAmbientColor * 0.62;\n  vec3 shallowCol = mix(vec3(0.042, 0.245, 0.255), vec3(0.11, 0.17, 0.21), clamp(uAtmosphereExt.y * 0.65 + snowCov * 0.45, 0.0, 0.85));\n  vec3 deepCol = mix(vec3(0.012, 0.082, 0.122), vec3(0.032, 0.052, 0.078), clamp(uAtmosphereExt.y * 0.65 + snowCov * 0.45, 0.0, 0.85));\n  vec3 body = mix(shallowCol, deepCol, smoothstep(1.2, 24.0, depth)) * lightBody;\n\n  // Darken the reflection beneath the far bank. Break the shoreward\n  // gradient with the same ripples that distort the mountain skyline.\n  float bank = (1.0 - smoothstep(0.0, 9.0, depth + 1.8 * swell)) * smoothstep(395.0, 610.0, -p.z);\n  vec3 col = mix(body, refl, F) * (1.0 - 0.42 * bank);\n\n  // Broken path of light, narrow along the azimuth of the key.\n  vec3 key = normalize(mix(uSunDir, uMoonDir, smoothstep(0.05, 0.5, uAtmosphereExt.z)));\n  float rs = clamp(dot(R, key), 0.0, 1.0);\n  float alignment = dot(R.xz, key.xz) * inversesqrt(max(1e-6, dot(R.xz, R.xz) * dot(key.xz, key.xz)));\n  float path = exp(-145.0 * max(0.0, 1.0 - alignment));\n  float glints = smoothstep(0.10, 0.63, ripple + swell) / (1.0 + 0.18 * pixel);\n  float low = 1.0 - smoothstep(0.16, 0.48, key.y);\n  col += uSunColor * cloudSh * (1.0 - 0.88 * uAtmosphereExt.y)\n       * (pow(rs, 680.0) * (0.18 + glints) + path * (0.07 + glints) * (0.29 * low + 0.40 * uAtmosphereExt.z));\n  if (lightning > 0.001) {\n    col += vec3(0.42, 0.56, 0.88) * (lightning * (0.20 + 0.55 * F));\n  }\n\n  vec3 shoreTint = vec3(0.065, 0.105, 0.075) * uSeasonTint.rgb * (uSunColor * max(uSunDir.y, 0.1) * cloudSh * 0.32 + uAmbientColor * 0.62);\n  shoreTint = mix(shoreTint, vec3(0.60, 0.66, 0.74) * uAmbientColor * 0.8, snowCov * 0.65);\n  col = mix(col, shoreTint, (1.0 - smoothstep(0.02, 0.45, depth)) * 0.55);\n\n  col = applyAerialPerspective(col, p, uCamPos);\n  oFrag = vec4(galleryGrade(col), 1.0);\n}`;\n  var BIRDS_VS = `#version 300 es\nprecision highp float;\nlayout(location = 0) in vec3 aLocal;\nlayout(location = 1) in vec4 aOrbit;\nlayout(location = 2) in vec4 aParams;\n\nuniform mat4 uViewProj;\nuniform vec4 uWindVec;\n\nout vec3 vWorld;\nout float vWing;\n\nvoid main() {\n  float t = uWindVec.w;\n  float ang = aParams.y + t * aParams.x;\n  float rad = aOrbit.w;\n  vec2 drift = vec2(sin(t * 0.07 + aParams.y) * 28.0, cos(t * 0.055 + aParams.y * 1.3) * 22.0);\n  vec3 center = vec3(\n    aOrbit.x + drift.x + cos(ang) * rad,\n    aOrbit.y + sin(t * 0.35 + aParams.y * 2.1) * 5.5,\n    aOrbit.z + drift.y + sin(ang) * rad\n  );\n  float dirSign = sign(aParams.x);\n  vec3 fwd = normalize(vec3(-sin(ang) * dirSign, 0.0, cos(ang) * dirSign));\n  vec3 right = normalize(cross(fwd, vec3(0.0, 1.0, 0.0)));\n  vec3 up = cross(right, fwd);\n  float bank = 0.28 * dirSign;\n  float cb = cos(bank), sb = sin(bank);\n  vec3 rBank = right * cb + up * sb;\n  vec3 uBank = up * cb - right * sb;\n\n  float glideEnv = smoothstep(0.15, 0.65, sin(t * 0.55 + aParams.y * 3.7));\n  float flap = sin(t * aParams.z + aParams.y * 11.0) * (0.20 + 0.80 * glideEnv);\n  float span = abs(aLocal.x);\n  vec3 lp = aLocal * aParams.w;\n  lp.y += span * span * flap * 0.58 * aParams.w;\n  lp.y -= span * 0.10 * aParams.w;\n\n  vec3 worldPos = center + rBank * lp.x + uBank * lp.y + fwd * lp.z;\n  vWorld = worldPos;\n  vWing = span;\n  gl_Position = uViewProj * vec4(worldPos, 1.0);\n}`;\n  var BIRDS_FS = `#version 300 es\nprecision highp float;\nprecision highp int;\nprecision highp sampler2D;\n${SKY_BASE_GLSL}\n${GALLERY_LIGHT}\n\nuniform vec3 uCamPos;\nuniform vec3 uSunColor;\nuniform vec3 uAmbientColor;\n\nin vec3 vWorld;\nin float vWing;\nout vec4 oFrag;\n\nvoid main() {\n  vec3 base = mix(vec3(0.032, 0.036, 0.044), vec3(0.075, 0.078, 0.085), vWing);\n  float sh = sampleCloudShadow(vWorld.xz);\n  vec3 col = base * (uAmbientColor * 0.7 + uSunColor * 0.25 * sh);\n  col = applyAerialPerspective(col, vWorld, uCamPos);\n  oFrag = vec4(galleryGrade(col), 1.0);\n}`;\n\n  // src/scenery/ground-meadow.ts\n  function createMeadowGround(gl, options = {}) {\n    return runInitSync(createMeadowGroundSteps(gl, options));\n  }\n  function createMeadowGroundAsync(gl, options = {}, tasks = {}) {\n    return runInitAsync(createMeadowGroundSteps(gl, options, tasks), tasks);\n  }\n  function* createMeadowGroundSteps(gl, options, tasks = {}) {\n    const resources = trackInitResources(gl), buildGL = resources.gl;\n    let complete = false;\n    try {\n      let disposeFoliage2 = function() {\n        if (grass) {\n          gl.deleteVertexArray(grass.main.vao);\n          for (const b of grass.main.buffers) gl.deleteBuffer(b);\n          gl.deleteVertexArray(grass.accent.vao);\n          for (const b of grass.accent.buffers) gl.deleteBuffer(b);\n          grass = null;\n        }\n        if (ribbons) {\n          gl.deleteVertexArray(ribbons.vao);\n          for (const b of ribbons.buffers) gl.deleteBuffer(b);\n          ribbons = null;\n        }\n      }, setQuality2 = function(quality2) {\n        const q = GRASS_COUNTS[quality2] ? quality2 : "balanced";\n        if (q === currentQuality && grass && ribbons) return;\n        disposeFoliage2();\n        currentQuality = q;\n        grass = buildGrassInstances(gl, hf, GRASS_COUNTS[q], mainTpl, accentTpl);\n        ribbons = buildRibbonInstances(gl, hf, RIBBON_COUNTS[q], ribbonTpl);\n      }, getCameraDefaults2 = function() {\n        return {\n          eye: [0, eyeGroundY + MEADOW_EYE_HEIGHT, 0],\n          yaw: 0,\n          pitch: 0.122,\n          fovYDeg: 52\n        };\n      }, render2 = function(camera, skyBase, layers = {}) {\n        if (disposed || gl.isContextLost()) return { drawCalls: 0, grassInstances: 0, heroInstances: 0, ribbonInstances: 0 };\n        const env = skyBase.getEnvironmentState();\n        let drawCalls = 0;\n        let grassDrawn = 0;\n        let ribbonDrawn = 0;\n        gl.enable(gl.DEPTH_TEST);\n        gl.depthMask(true);\n        gl.depthFunc(gl.LESS);\n        gl.disable(gl.BLEND);\n        if (layers.terrain !== false) {\n          gl.enable(gl.CULL_FACE);\n          gl.cullFace(gl.BACK);\n          gl.useProgram(terrainProg.program);\n          skyBase.bindSamplers(gl, terrainProg.program, 0);\n          gl.uniformMatrix4fv(terrainProg.u.uViewProj ?? null, false, camera.viewProj);\n          gl.uniform3fv(terrainProg.u.uCamPos ?? null, camera.eye);\n          gl.uniform3fv(terrainProg.u.uSunColor ?? null, env.sunColor);\n          gl.uniform3fv(terrainProg.u.uAmbientColor ?? null, env.ambientColor);\n          gl.bindVertexArray(terrain.vao);\n          const range2 = terrain.visibleRange(camera);\n          gl.drawElements(gl.TRIANGLES, range2.count, gl.UNSIGNED_INT, range2.offset);\n          drawCalls++;\n        }\n        if (layers.grass !== false && grass) {\n          gl.disable(gl.CULL_FACE);\n          gl.useProgram(grassProg.program);\n          skyBase.bindSamplers(gl, grassProg.program, 0);\n          gl.uniformMatrix4fv(grassProg.u.uViewProj ?? null, false, camera.viewProj);\n          gl.uniform3fv(grassProg.u.uCamPos ?? null, camera.eye);\n          gl.uniform3fv(grassProg.u.uSunColor ?? null, env.sunColor);\n          gl.uniform3fv(grassProg.u.uAmbientColor ?? null, env.ambientColor);\n          gl.uniform1f(grassProg.u.uKind ?? null, 0);\n          gl.bindVertexArray(grass.main.vao);\n          gl.drawElementsInstanced(gl.TRIANGLES, grass.main.indexCount, gl.UNSIGNED_SHORT, 0, grass.main.count);\n          drawCalls++;\n          grassDrawn += grass.main.count;\n          gl.uniform1f(grassProg.u.uKind ?? null, 1);\n          gl.bindVertexArray(grass.accent.vao);\n          gl.drawElementsInstanced(gl.TRIANGLES, grass.accent.indexCount, gl.UNSIGNED_SHORT, 0, grass.accent.count);\n          drawCalls++;\n          grassDrawn += grass.accent.count;\n        }\n        if (layers.ribbons !== false && ribbons) {\n          gl.disable(gl.CULL_FACE);\n          gl.useProgram(ribbonProg.program);\n          skyBase.bindSamplers(gl, ribbonProg.program, 0);\n          gl.uniformMatrix4fv(ribbonProg.u.uViewProj ?? null, false, camera.viewProj);\n          gl.uniform3fv(ribbonProg.u.uCamPos ?? null, camera.eye);\n          gl.uniform3fv(ribbonProg.u.uSunColor ?? null, env.sunColor);\n          gl.uniform3fv(ribbonProg.u.uAmbientColor ?? null, env.ambientColor);\n          gl.bindVertexArray(ribbons.vao);\n          gl.drawElementsInstanced(gl.TRIANGLES, ribbons.indexCount, gl.UNSIGNED_SHORT, 0, ribbons.count);\n          drawCalls++;\n          ribbonDrawn = ribbons.count;\n        }\n        if (layers.lake !== false) {\n          gl.disable(gl.CULL_FACE);\n          gl.useProgram(lakeProg.program);\n          skyBase.bindSamplers(gl, lakeProg.program, 0);\n          gl.uniformMatrix4fv(lakeProg.u.uViewProj ?? null, false, camera.viewProj);\n          gl.uniform3fv(lakeProg.u.uCamPos ?? null, camera.eye);\n          gl.uniform3fv(lakeProg.u.uSunColor ?? null, env.sunColor);\n          gl.uniform3fv(lakeProg.u.uAmbientColor ?? null, env.ambientColor);\n          gl.bindVertexArray(lake.vao);\n          gl.drawElements(gl.TRIANGLES, lake.count, gl.UNSIGNED_SHORT, 0);\n          drawCalls++;\n        }\n        if (layers.birds !== false && env.nightFactor < 0.8 && env.precipIntensity < 0.5 && env.fogBoost < 0.65) {\n          gl.disable(gl.CULL_FACE);\n          gl.useProgram(birdProg.program);\n          skyBase.bindSamplers(gl, birdProg.program, 0);\n          gl.uniformMatrix4fv(birdProg.u.uViewProj ?? null, false, camera.viewProj);\n          gl.uniform3fv(birdProg.u.uCamPos ?? null, camera.eye);\n          gl.uniform3fv(birdProg.u.uSunColor ?? null, env.sunColor);\n          gl.uniform3fv(birdProg.u.uAmbientColor ?? null, env.ambientColor);\n          gl.bindVertexArray(birds.vao);\n          gl.drawArraysInstanced(gl.TRIANGLES, 0, birds.vertCount, birds.instanceCount);\n          drawCalls++;\n        }\n        gl.bindVertexArray(null);\n        return {\n          drawCalls,\n          grassInstances: grassDrawn + ribbonDrawn,\n          heroInstances: grassDrawn,\n          ribbonInstances: ribbonDrawn\n        };\n      }, dispose2 = function() {\n        if (disposed) return;\n        disposed = true;\n        if (!gl.isContextLost()) {\n          disposeFoliage2();\n          for (const b of [\n            mainTpl.vboVert,\n            mainTpl.vboSub,\n            mainTpl.ibo,\n            accentTpl.vboVert,\n            accentTpl.vboSub,\n            accentTpl.ibo,\n            ribbonTpl.vboVert,\n            ribbonTpl.ibo\n          ]) {\n            gl.deleteBuffer(b);\n          }\n          gl.deleteVertexArray(terrain.vao);\n          for (const b of terrain.buffers) gl.deleteBuffer(b);\n          gl.deleteVertexArray(lake.vao);\n          for (const b of lake.buffers) gl.deleteBuffer(b);\n          gl.deleteVertexArray(birds.vao);\n          for (const b of birds.buffers) gl.deleteBuffer(b);\n          for (const p of [terrainProg, grassProg, ribbonProg, lakeProg, birdProg]) gl.deleteProgram(p.program);\n        }\n      };\n      var disposeFoliage = disposeFoliage2, setQuality = setQuality2, getCameraDefaults = getCameraDefaults2, render = render2, dispose = dispose2;\n      const hf = createAlpineHeightfield();\n      const eyeGroundY = hf.H(0, 0);\n      yield "meadow heightfield";\n      const terrainProg = yield* compileProgramSteps(buildGL, TERRAIN_VS, TERRAIN_FS, "meadow-terrain", tasks.parallelCompile);\n      const grassProg = yield* compileProgramSteps(buildGL, GRASS_VS, GRASS_FS, "meadow-grass", tasks.parallelCompile);\n      const ribbonProg = yield* compileProgramSteps(buildGL, RIBBON_VS, RIBBON_FS, "meadow-ribbons", tasks.parallelCompile);\n      const lakeProg = yield* compileProgramSteps(buildGL, LAKE_VS, LAKE_FS, "meadow-lake", tasks.parallelCompile);\n      const birdProg = yield* compileProgramSteps(buildGL, BIRDS_VS, BIRDS_FS, "meadow-birds", tasks.parallelCompile);\n      const terrain = yield* buildTerrainMeshSteps(buildGL, hf);\n      yield "meadow terrain mesh";\n      const lake = buildLakeMesh(buildGL, terrain.skyline);\n      const birds = buildBirdFlock(buildGL, 28);\n      const mainTpl = buildBladeTemplate(buildGL, 3);\n      const accentTpl = buildBladeTemplate(buildGL, 1);\n      const ribbonTpl = buildMeadowRibbonTemplate(buildGL);\n      yield "meadow lake birds templates";\n      let currentQuality = null;\n      let grass = null;\n      let ribbons = null;\n      let disposed = false;\n      const quality = options.quality || "balanced";\n      currentQuality = GRASS_COUNTS[quality] ? quality : "balanced";\n      grass = buildGrassInstances(buildGL, hf, GRASS_COUNTS[currentQuality], mainTpl, accentTpl);\n      yield "meadow grass instances";\n      ribbons = buildRibbonInstances(buildGL, hf, RIBBON_COUNTS[currentQuality], ribbonTpl);\n      yield "meadow ribbon instances";\n      complete = true;\n      return {\n        id: "meadow",\n        label: "\\uACE0\\uC0B0 \\uCD08\\uC6D0",\n        setQuality: setQuality2,\n        getCameraDefaults: getCameraDefaults2,\n        getGrassCount: () => (grass ? grass.totalInstances : 0) + (ribbons ? ribbons.count : 0),\n        render: render2,\n        dispose: dispose2\n      };\n    } finally {\n      if (complete) resources.release();\n      else resources.dispose();\n    }\n  }\n\n  // src/scenery/ground-neutral.ts\n  var NEUTRAL_VS = `#version 300 es\nprecision highp float;\nlayout(location = 0) in vec3 aPos;\nuniform mat4 uViewProj;\nout vec3 vWorld;\nvoid main() {\n  vWorld = aPos;\n  gl_Position = uViewProj * vec4(aPos, 1.0);\n}`;\n  var NEUTRAL_FS = `#version 300 es\nprecision highp float;\nprecision highp int;\nprecision highp sampler2D;\n${SKY_BASE_GLSL}\n\nuniform vec3 uCamPos;\nuniform vec3 uSunColor;\nuniform vec3 uAmbientColor;\n\nin vec3 vWorld;\nout vec4 oFrag;\n\nfloat nHash(vec2 p) {\n  uvec2 q = uvec2(ivec2(floor(p)) + ivec2(16777216)) * uvec2(1597334673u, 3812015801u);\n  uint n = (q.x ^ q.y) * 1597334673u;\n  return float(n >> 8u) * (1.0 / 16777216.0);\n}\n\nfloat nNoise(vec2 p) {\n  vec2 i = floor(p);\n  vec2 f = p - i;\n  vec2 u = f * f * (3.0 - 2.0 * f);\n  return mix(mix(nHash(i), nHash(i + vec2(1.0, 0.0)), u.x),\n             mix(nHash(i + vec2(0.0, 1.0)), nHash(i + vec2(1.0, 1.0)), u.x), u.y);\n}\n\nvec2 neutralRainRipples(vec2 p, float scale, float t, float seedOff) {\n  vec2 gp = p * scale;\n  vec2 cell = floor(gp);\n  vec2 f = fract(gp);\n  vec2 acc = vec2(0.0);\n  for (int dy = -1; dy <= 1; ++dy) {\n    for (int dx = -1; dx <= 1; ++dx) {\n      vec2 nb = cell + vec2(float(dx), float(dy));\n      float h1 = nHash(nb + seedOff);\n      float h2 = nHash(nb * 1.41 + seedOff + 13.7);\n      float phase = fract(t * (1.35 + 0.7 * h1) + h2);\n      vec2 center = vec2(dx, dy) + vec2(0.22 + 0.56 * h1, 0.22 + 0.56 * h2);\n      vec2 dv = f - center;\n      float d = length(dv);\n      float ring = d - phase * 0.45;\n      float env = exp(-ring * ring * 135.0) * (1.0 - phase) * smoothstep(0.0, 0.10, phase);\n      acc += (dv / max(d, 0.015)) * (cos(ring * 36.0) * env);\n    }\n  }\n  return acc;\n}\n\nfloat ringLine(float r, float radius, float width) {\n  float d = abs(r - radius);\n  float fw = max(fwidth(r), 0.05);\n  return 1.0 - smoothstep(width, width + fw * 1.6, d);\n}\n\nvoid main() {\n  vec3 p = vWorld;\n  vec3 toC = uCamPos - p;\n  float dist = length(toC);\n  vec3 V = toC / max(dist, 1e-4);\n\n  float wetness = uWeatherEnv.x;\n  float snowCov = uWeatherEnv.y;\n  float rainInt = uWeatherEnv.z;\n  float lightning = uWeatherEnv.w;\n\n  // Center calibration pad sits directly ahead at (0, 0, -55) so distance rings & mirror disc read cleanly.\n  vec2 rel = p.xz - vec2(0.0, -55.0);\n  float r = length(rel);\n  float cloudSh = sampleCloudShadow(p.xz);\n\n  // Clean neutral matte slate-stone calibration surface.\n  float gridFade = 1.0 - smoothstep(600.0, 4800.0, dist);\n  vec2 g250 = abs(fract(rel / 250.0 - 0.5) - 0.5) / max(fwidth(rel / 250.0), vec2(1e-4));\n  float gridLine = (1.0 - smoothstep(0.6, 1.8, min(g250.x, g250.y))) * 0.16 * gridFade;\n\n  float rings = 0.0;\n  rings = max(rings, ringLine(r, 34.0, 0.25));\n  rings = max(rings, ringLine(r, 100.0, 0.45) * 0.85);\n  rings = max(rings, ringLine(r, 250.0, 0.85) * 0.72);\n  rings = max(rings, ringLine(r, 500.0, 1.5) * 0.62);\n  rings = max(rings, ringLine(r, 1000.0, 2.8) * 0.50);\n  rings = max(rings, ringLine(r, 2500.0, 6.0) * 0.36);\n\n  // Subtle cross-axis markers (N/S/E/W) outside the mirror disc.\n  float axisMask = smoothstep(34.0, 38.0, r) * (1.0 - smoothstep(900.0, 2600.0, r));\n  float axX = (1.0 - smoothstep(0.3, 0.3 + max(fwidth(rel.x), 0.05) * 1.5, abs(rel.x))) * 0.28 * axisMask;\n  float axZ = (1.0 - smoothstep(0.3, 0.3 + max(fwidth(rel.y), 0.05) * 1.5, abs(rel.y))) * 0.28 * axisMask;\n\n  // Neutral matte albedo that reveals live cloud shadows cleanly without color bias.\n  vec3 matteAlb = vec3(0.26, 0.27, 0.285);\n  vec3 markCol = vec3(0.56, 0.60, 0.68);\n  matteAlb = mix(matteAlb, markCol, clamp(rings * 0.65 + gridLine + max(axX, axZ), 0.0, 0.85));\n\n  // Soft powdery snow dusting on calibration floor in snow/winter (preserves distance markings).\n  float snowPatch = snowCov * smoothstep(0.35 - snowCov * 0.32, 0.86 - snowCov * 0.25, nNoise(p.xz * 0.025) * 0.6 + nNoise(p.xz * 0.09) * 0.4);\n  matteAlb = mix(matteAlb, vec3(0.76, 0.81, 0.88), snowPatch * 0.82);\n\n  // Rain wetness darkens porous slate and adds subtle reflective wet sheen.\n  float dryWet = wetness * (1.0 - snowPatch);\n  matteAlb *= mix(1.0, 0.62, dryWet * 0.85);\n\n  float ndl = max(uSunDir.y, 0.0);\n  vec3 matteLit = matteAlb * (uSunColor * (ndl * cloudSh * 0.42) + uAmbientColor * 0.74);\n\n  vec2 fw = fwidth(p.xz);\n  float fwm = max(fw.x, fw.y);\n  vec2 rippleG = vec2(0.0);\n  if (rainInt > 0.01) {\n    float rAtten = 1.0 / (1.0 + fwm * 0.45);\n    rippleG = (neutralRainRipples(p.xz, 0.28, uWindVec.w, 5.1) * 0.08\n             + neutralRainRipples(p.xz, 0.54, uWindVec.w * 1.22, 23.4) * 0.05) * rainInt * rAtten;\n  }\n  vec3 n = normalize(vec3(-rippleG.x, 1.0, -rippleG.y));\n  vec3 R = reflect(-V, n);\n  vec3 skyRefl = sampleBakedSkyRGBA(normalize(vec3(R.x, abs(R.y), R.z))).rgb;\n  float NdV = max(dot(n, V), 0.0);\n\n  if (dryWet > 0.01) {\n    float wetF = clamp(0.06 + 0.52 * pow(1.0 - NdV, 4.0), 0.0, 0.68) * dryWet;\n    matteLit = mix(matteLit, skyRefl * 0.72, wetF);\n  }\n  if (lightning > 0.001) {\n    matteLit += matteAlb * vec3(0.50, 0.62, 0.92) * (lightning * 0.48);\n  }\n\n  // Calm reflective center disc (radius 34m) reflecting sampleBakedSkyRGBA directly for sky/cloud tuning.\n  float discMask = 1.0 - smoothstep(33.2, 34.0, r);\n  vec3 col = matteLit;\n  if (discMask > 0.001) {\n    float F = clamp(0.18 + 0.82 * pow(1.0 - NdV, 4.0), 0.0, 1.0);\n    vec3 darkMirror = vec3(0.032, 0.036, 0.044) * (uSunColor * ndl * cloudSh * 0.3 + uAmbientColor * 0.6);\n    vec3 discCol = mix(darkMirror, skyRefl, F);\n    if (rainInt > 0.01) {\n      discCol += uAmbientColor * clamp(length(rippleG) * 14.0, 0.0, 1.0) * rainInt * 0.35;\n    }\n    if (snowCov > 0.25) {\n      float rimFrost = smoothstep(26.0, 33.8, r) * snowCov * 0.45;\n      discCol = mix(discCol, vec3(0.74, 0.80, 0.88) * uAmbientColor * 0.85, rimFrost);\n    }\n    // Crisp specular solar/moon glint on mirror disc.\n    float rs = max(dot(R, uSunDir), 0.0);\n    float glintScale = mix(1.0, 0.22, uAtmosphereExt.y * 0.85);\n    discCol += uSunColor * (pow(rs, 600.0) * 16.0 + pow(rs, 160.0) * 3.5 * uAtmosphereExt.z)\n             * cloudSh * smoothstep(0.0, 0.08, uSunDir.y) * glintScale;\n    if (lightning > 0.001) discCol += vec3(0.45, 0.58, 0.88) * (lightning * (0.22 + 0.48 * F));\n    col = mix(matteLit, discCol, discMask);\n  }\n\n  col = applyAerialPerspective(col, p, uCamPos);\n  oFrag = vec4(skyGrade(col), 1.0);\n}`;\n  function createNeutralGround(gl) {\n    const prog = compileProgram(gl, NEUTRAL_VS, NEUTRAL_FS, "neutral-ground");\n    const S = 14e3;\n    const verts = new Float32Array([\n      -S,\n      0,\n      -S,\n      S,\n      0,\n      -S,\n      S,\n      0,\n      S,\n      -S,\n      0,\n      -S,\n      S,\n      0,\n      S,\n      -S,\n      0,\n      S\n    ]);\n    const vao = gl.createVertexArray();\n    gl.bindVertexArray(vao);\n    const vbo = gl.createBuffer();\n    gl.bindBuffer(gl.ARRAY_BUFFER, vbo);\n    gl.bufferData(gl.ARRAY_BUFFER, verts, gl.STATIC_DRAW);\n    gl.enableVertexAttribArray(0);\n    gl.vertexAttribPointer(0, 3, gl.FLOAT, false, 0, 0);\n    gl.bindVertexArray(null);\n    let disposed = false;\n    function getCameraDefaults() {\n      return {\n        eye: [0, 14, 0],\n        yaw: 0,\n        pitch: -0.08,\n        // elevated gentle view showing calibration rings, mirror disc, and vast sky\n        fovYDeg: 50\n      };\n    }\n    function render(camera, skyBase) {\n      if (disposed || gl.isContextLost()) return { drawCalls: 0, grassInstances: 0 };\n      const env = skyBase.getEnvironmentState();\n      gl.enable(gl.DEPTH_TEST);\n      gl.depthMask(true);\n      gl.depthFunc(gl.LESS);\n      gl.disable(gl.CULL_FACE);\n      gl.disable(gl.BLEND);\n      gl.useProgram(prog.program);\n      skyBase.bindSamplers(gl, prog.program, 0);\n      gl.uniformMatrix4fv(prog.u.uViewProj ?? null, false, camera.viewProj);\n      gl.uniform3fv(prog.u.uCamPos ?? null, camera.eye);\n      gl.uniform3fv(prog.u.uSunColor ?? null, env.sunColor);\n      gl.uniform3fv(prog.u.uAmbientColor ?? null, env.ambientColor);\n      gl.bindVertexArray(vao);\n      gl.drawArrays(gl.TRIANGLES, 0, 6);\n      gl.bindVertexArray(null);\n      return { drawCalls: 1, grassInstances: 0 };\n    }\n    function dispose() {\n      if (disposed) return;\n      disposed = true;\n      if (!gl.isContextLost()) {\n        gl.deleteVertexArray(vao);\n        gl.deleteBuffer(vbo);\n        gl.deleteProgram(prog.program);\n      }\n    }\n    return {\n      id: "neutral",\n      label: "\\uAD6C\\uB984 \\uCE98\\uB9AC\\uBE0C\\uB808\\uC774\\uC158",\n      setQuality() {\n      },\n      getCameraDefaults,\n      getGrassCount: () => 0,\n      render,\n      dispose\n    };\n  }\n\n  // src/scenery/ground-registry.ts\n  function createGroundRegistry(initial = {}) {\n    const asyncFactories = /* @__PURE__ */ new Map();\n    const factories = /* @__PURE__ */ new Map();\n    const registry = {\n      register(id, factory, createAsync) {\n        if (typeof id !== "string" || !/^[a-z][a-z0-9-]*$/.test(id)) {\n          throw new Error("Invalid ground id: expected a lowercase letter followed by lowercase letters, digits or hyphens");\n        }\n        if (factories.has(id)) throw new Error(`Ground id already registered: ${id}`);\n        factories.set(id, factory);\n        if (createAsync) asyncFactories.set(id, createAsync);\n      },\n      createAsync(id, gl, tasks) {\n        const asyncFactory = asyncFactories.get(id);\n        if (asyncFactory) return asyncFactory(gl, tasks);\n        return runInitAsync((function* () {\n          return registry.create(id, gl);\n        })(), tasks);\n      },\n      has: (id) => factories.has(id),\n      list: () => Object.freeze([...factories.keys()]),\n      create(id, gl) {\n        const factory = factories.get(id);\n        if (!factory) throw new Error(`Unknown ground id: ${id}`);\n        return factory(gl);\n      }\n    };\n    for (const [id, factory] of Object.entries(initial)) registry.register(id, factory);\n    return registry;\n  }\n  var DEFAULT_GROUND_ID = "meadow";\n  function createDefaultGroundRegistry() {\n    const registry = createGroundRegistry();\n    registry.register("meadow", createMeadowGround, (gl, tasks) => createMeadowGroundAsync(gl, {}, tasks));\n    registry.register("neutral", createNeutralGround);\n    return registry;\n  }\n  var defaultGroundRegistry = createDefaultGroundRegistry();\n\n  // src/scenery/runtime-blend.ts\n  var TOD_ANCHORS = [\n    [0, "blue"],\n    [5, "blue"],\n    [6.5, "dawn"],\n    [8.5, "day"],\n    [17.5, "day"],\n    [19, "golden"],\n    [20.5, "blue"],\n    [24, "blue"]\n  ];\n  function buildTodAnchors(sunriseHour, sunsetHour) {\n    if (sunriseHour === void 0 || sunsetHour === void 0 || !Number.isFinite(sunriseHour) || !Number.isFinite(sunsetHour) || !(0 < sunriseHour && sunriseHour < sunsetHour && sunsetHour < 24)) return TOD_ANCHORS;\n    const midday = (sunriseHour + sunsetHour) / 2;\n    const anchors = [\n      [0, "blue"],\n      [Math.max(0, sunriseHour - 1.5), "blue"],\n      [sunriseHour, "dawn"],\n      [Math.min(midday, sunriseHour + 1.5), "day"],\n      [Math.max(midday, sunsetHour - 1.5), "day"],\n      [sunsetHour, "golden"],\n      [Math.min(24, sunsetHour + 1.5), "blue"],\n      [24, "blue"]\n    ];\n    return anchors.filter(([hour], i) => i === 0 || hour > anchors[i - 1][0]);\n  }\n  function evaluateTodBlend(dateOrHour, sunWindow) {\n    const anchors = buildTodAnchors(sunWindow?.sunriseHour, sunWindow?.sunsetHour);\n    const offsetMin = anchors !== TOD_ANCHORS && typeof sunWindow?.utcOffsetMin === "number" && Number.isFinite(sunWindow.utcOffsetMin) && Math.abs(sunWindow.utcOffsetMin) <= 840 ? sunWindow.utcOffsetMin : void 0;\n    const hour = mod(typeof dateOrHour === "number" ? dateOrHour : offsetMin !== void 0 ? dateOrHour.getUTCHours() + dateOrHour.getUTCMinutes() / 60 + dateOrHour.getUTCSeconds() / 3600 + dateOrHour.getUTCMilliseconds() / 36e5 + offsetMin / 60 : dateOrHour.getHours() + dateOrHour.getMinutes() / 60 + dateOrHour.getSeconds() / 3600 + dateOrHour.getMilliseconds() / 36e5, 24);\n    let i = 0;\n    while (i < anchors.length - 2 && hour >= anchors[i + 1][0]) i++;\n    const [start, from] = anchors[i], [end, to] = anchors[i + 1];\n    const t = smoothstep(start, end, hour);\n    return { ...blendTodState(from, to, t), from, to, t, todLabel: t < 0.5 ? from : to };\n  }\n  function evaluateSeasonBlend(date) {\n    const year = date.getFullYear();\n    const origin = Date.UTC(year, 0, 1);\n    const daysInYear = (Date.UTC(year + 1, 0, 1) - origin) / 864e5;\n    const dayOfYear = (Date.UTC(year, date.getMonth(), date.getDate()) - origin) / 864e5 + (date.getHours() + date.getMinutes() / 60 + date.getSeconds() / 3600 + date.getMilliseconds() / 36e5) / 24;\n    const center = (month) => (Date.UTC(year, month, 15) - origin) / 864e5;\n    const anchors = [\n      [center(0), "winter"],\n      [center(3), "spring"],\n      [center(6), "summer"],\n      [center(9), "autumn"]\n    ];\n    anchors.unshift([(Date.UTC(year - 1, 9, 15) - origin) / 864e5, "autumn"]);\n    anchors.push([(Date.UTC(year + 1, 0, 15) - origin) / 864e5, "winter"]);\n    let i = 0;\n    while (i < anchors.length - 2 && dayOfYear >= anchors[i + 1][0]) i++;\n    const [start, from] = anchors[i], [end, to] = anchors[i + 1];\n    const t = smoothstep(start, end, dayOfYear);\n    const a = SEASONS[from], b = SEASONS[to];\n    const seasonLabel = t < 0.5 ? from : to;\n    const seasonTintRgb = a.tint.map((c, j) => lerp(c, b.tint[j], t));\n    return {\n      dayOfYear: dayOfYear + 1,\n      daysInYear,\n      seasonTintRgb,\n      seasonTint: seasonTintRgb,\n      baseSnow: lerp(a.baseSnow, b.baseSnow, t),\n      seasonNumId: SEASONS[seasonLabel].numId,\n      seasonLabel\n    };\n  }\n  function evaluateRuntimeBlend(date, elapsedSec, override = null, userSeed) {\n    const src = override?.wmoCode != null ? wmoToWeatherState(override.wmoCode, override) : override;\n    const weather = src?.weather ?? "partly_cloudy";\n    const baseline = WEATHER_MODES[weather] ?? WEATHER_MODES.partly_cloudy;\n    const weatherState = { ...baseline, weather, ...src };\n    if (src?.visibilityKm !== void 0) {\n      weatherState.visibilityKm = clamp(src.visibilityKm, 0.2, 50);\n      weatherState.fogBoost = src.fogBoost ?? clamp(smoothstep(10, 0.6, weatherState.visibilityKm), 0, 1);\n      if (src.haze === void 0) weatherState.haze = clamp(lerp(0.85, 2.2, weatherState.fogBoost), 0.2, 2.5);\n    }\n    const precipIntensity = src?.precipitationIntensity ?? src?.precipIntensity;\n    if (precipIntensity !== void 0)\n      weatherState.precipIntensity = clamp(precipIntensity, 0, 1);\n    const rainIntensity = clamp(weatherState.precipIntensity ?? 0, 0, 1);\n    if (weatherState.precipType === 1 && rainIntensity > 0)\n      weatherState.coverage = Math.max(weatherState.coverage ?? 0, 0.84 + (0.98 - 0.84) * rainIntensity);\n    let tod = evaluateTodBlend(date, { sunriseHour: src?.sunriseHour, sunsetHour: src?.sunsetHour, utcOffsetMin: src?.utcOffsetMin });\n    const env = { weather, overcast: weatherState.overcast, fogBoost: weatherState.fogBoost };\n    const paletteState = src?.tod !== void 0 ? blendTodState(src.tod, src.tod, 0, env) : blendTodState(tod.from, tod.to, tod.t, env);\n    if (src?.tod !== void 0) tod = { ...tod, todLabel: src.tod };\n    const season = evaluateSeasonBlend(date);\n    const fixedSeason = src?.season !== void 0 ? SEASONS[src.season] : void 0;\n    const seed = src?.seed !== void 0 ? normalizeSeed(src.seed) : userSeed ?? defaultDailySeed(date);\n    return {\n      ...paletteState,\n      seasonTintRgb: fixedSeason ? [...fixedSeason.tint] : season.seasonTintRgb,\n      seasonNumId: fixedSeason?.numId ?? season.seasonNumId,\n      baseSnow: fixedSeason?.baseSnow ?? season.baseSnow,\n      seasonLabel: src?.season ?? season.seasonLabel,\n      todLabel: tod.todLabel,\n      cloudBaseDeltaM: 18 * Math.sin(TAU * elapsedSec / 241),\n      windSpeedDelta: 0.28 * Math.sin(TAU * elapsedSec / 173),\n      evolutionRateScale: 1 + 0.035 * Math.sin(TAU * elapsedSec / 307),\n      weatherState,\n      seed,\n      archetype: src?.archetype ?? "auto"\n    };\n  }\n\n  // src/shader-pack/camera.ts\n  var DEG4 = Math.PI / 180;\n  var finite2 = (x, fallback = 0) => Number.isFinite(x) ? x : fallback;\n  var clamp2 = (x, min, max) => Math.min(max, Math.max(min, x));\n  var MonotoneCubic = class {\n    x;\n    y;\n    slopes;\n    constructor(knots2) {\n      this.x = new Float64Array(knots2.map((k) => k[0]));\n      this.y = new Float64Array(knots2.map((k) => k[1]));\n      const n = knots2.length, d = new Float64Array(n - 1), m = new Float64Array(n);\n      for (let i = 0; i < n - 1; i++) d[i] = (this.y[i + 1] - this.y[i]) / (this.x[i + 1] - this.x[i]);\n      m[0] = d[0];\n      m[n - 1] = d[n - 2];\n      for (let i = 1; i < n - 1; i++) m[i] = d[i - 1] * d[i] <= 0 ? 0 : (d[i - 1] + d[i]) / 2;\n      for (let i = 0; i < n - 1; i++) {\n        if (d[i] === 0) {\n          m[i] = m[i + 1] = 0;\n          continue;\n        }\n        const a = m[i] / d[i], b = m[i + 1] / d[i], s = a * a + b * b;\n        if (s > 9) {\n          const t = 3 / Math.sqrt(s);\n          m[i] = t * a * d[i];\n          m[i + 1] = t * b * d[i];\n        }\n      }\n      this.slopes = m;\n    }\n    sample(input) {\n      const x = clamp2(finite2(input), this.x[0], this.x[this.x.length - 1]);\n      let i = 0;\n      while (i < this.x.length - 2 && x > this.x[i + 1]) i++;\n      const h = this.x[i + 1] - this.x[i], t = (x - this.x[i]) / h, t2 = t * t, t3 = t2 * t;\n      return (2 * t3 - 3 * t2 + 1) * this.y[i] + (t3 - 2 * t2 + t) * h * this.slopes[i] + (-2 * t3 + 3 * t2) * this.y[i + 1] + (t3 - t2) * h * this.slopes[i + 1];\n    }\n  };\n  var PackCamera = class {\n    uniforms = {\n      uScroll: new Float32Array(4),\n      uAltitude: 0,\n      uAltitudeVel: 0,\n      uCamPos: new Float32Array(3),\n      uCamForward: new Float32Array([0, 0, -1]),\n      uCamYaw: 0,\n      uCamPitch: 0,\n      uFovY: 50 * DEG4,\n      uViewProj: new Float32Array(16),\n      uInvViewProj: new Float32Array(16),\n      uWin: new Float32Array(4),\n      uPointer: new Float32Array([0.5, 0.5, 0, 0])\n    };\n    slot;\n    spec;\n    altitudeCurve;\n    pitchCurve;\n    view = new Float32Array(16);\n    projection = new Float32Array(16);\n    world = new Float32Array(16);\n    inverseProjection = new Float32Array(16);\n    primed = false;\n    screens = 0;\n    altitude = 0;\n    scrollVelocity = 0;\n    altitudeVelocity = 0;\n    pointerYaw = 0;\n    pointerPitch = 0;\n    sourceOverride = null;\n    constructor(slot, spec = {}) {\n      this.slot = slot;\n      this.spec = spec;\n      this.altitudeCurve = spec.companionStage ? new MonotoneCubic(spec.companionStage.altitudeKnots) : null;\n      this.pitchCurve = spec.companionStage?.pitchKnots ? new MonotoneCubic(spec.companionStage.pitchKnots) : null;\n    }\n    update(frame) {\n      const u = this.uniforms, dt = Math.max(0, finite2(frame.dtSeconds));\n      const distance = finite2(frame.distancePx), maxScroll = finite2(frame.maxScrollPx);\n      const progress = maxScroll > 0 ? clamp2(distance / maxScroll, 0, 1) : 0;\n      const screens = frame.frameHeightPx > 0 ? distance / frame.frameHeightPx : 0;\n      const stage = this.spec.companionStage, gallery = this.spec.gallery;\n      const input = clamp2(this.sourceOverride ?? (stage?.source === "progress" ? progress : screens), 0, stage?.clampMax ?? 1);\n      const altitude = this.slot === "companionStage" ? this.altitudeCurve?.sample(input) ?? 0 : 0;\n      if (this.primed && dt > 0) {\n        const blend2 = -Math.expm1(-dt / 0.08);\n        this.scrollVelocity += ((screens - this.screens) / dt - this.scrollVelocity) * blend2;\n        this.altitudeVelocity += ((altitude - this.altitude) / dt - this.altitudeVelocity) * blend2;\n      }\n      this.screens = screens;\n      this.altitude = altitude;\n      this.primed = true;\n      u.uScroll[0] = progress;\n      u.uScroll[1] = screens;\n      u.uScroll[2] = this.scrollVelocity;\n      u.uScroll[3] = finite2(frame.offsetPx);\n      u.uAltitude = altitude;\n      u.uAltitudeVel = this.altitudeVelocity;\n      const px = clamp2(finite2(frame.pointerX ?? 0.5, 0.5), 0, 1);\n      const py = clamp2(finite2(frame.pointerY ?? 0.5, 0.5), 0, 1);\n      const active = !!frame.pointerActive && !frame.dragging && !frame.reducedMotion;\n      const nx = active ? px * 2 - 1 : 0, ny = active ? py * 2 - 1 : 0;\n      const yawAmplitude = this.slot === "companionStage" ? stage?.pointerYawDeg ?? 0 : gallery?.pointerYawDeg ?? 3;\n      const pitchAmplitude = this.slot === "gallery" ? gallery?.pointerPitchDeg ?? 1.8 : 0;\n      const blend = -Math.expm1(-5 * dt);\n      this.pointerYaw += (nx * yawAmplitude * DEG4 - this.pointerYaw) * blend;\n      this.pointerPitch += (ny * pitchAmplitude * DEG4 - this.pointerPitch) * blend;\n      if (frame.reducedMotion) this.pointerYaw = this.pointerPitch = 0;\n      u.uPointer[0] = px;\n      u.uPointer[1] = py;\n      u.uPointer[2] = Number(!!frame.pointerActive);\n      u.uPointer[3] = Number(!!frame.dragging);\n      if (this.slot === "companionStage") {\n        u.uCamPos[0] = 0;\n        u.uCamPos[1] = altitude;\n        u.uCamPos[2] = 0;\n        u.uCamYaw = this.pointerYaw;\n        u.uCamPitch = (this.pitchCurve?.sample(input) ?? 0) * DEG4;\n        u.uFovY = 50 * DEG4;\n      } else {\n        const eye = gallery?.eye;\n        const bob = frame.reducedMotion || frame.dragging ? 0 : Math.sin(finite2(frame.timeSeconds) * 0.42) * (gallery?.idleBobMeters ?? 0.025);\n        u.uCamPos[0] = eye?.[0] ?? 0;\n        u.uCamPos[1] = (eye?.[1] ?? 0) + bob;\n        u.uCamPos[2] = eye?.[2] ?? 0;\n        u.uCamYaw = (gallery?.yawDeg ?? 0) * DEG4 + this.pointerYaw;\n        u.uCamPitch = (gallery?.pitchDeg ?? 0) * DEG4 + this.pointerPitch;\n        u.uFovY = (gallery?.fovYDeg ?? 50) * DEG4;\n      }\n      u.uWin[0] = frame.win?.[0] ?? 0;\n      u.uWin[1] = frame.win?.[1] ?? 0;\n      u.uWin[2] = 0;\n      u.uWin[3] = frame.win?.[3] ?? 0;\n      this.matrices(Math.max(1, finite2(frame.width, 1)) / Math.max(1, finite2(frame.height, 1)));\n      return u;\n    }\n    matrices(aspect) {\n      const u = this.uniforms, sy = Math.sin(u.uCamYaw), cy = Math.cos(u.uCamYaw);\n      const sp = Math.sin(u.uCamPitch), cp = Math.cos(u.uCamPitch);\n      const fx = sy * cp, fy = sp, fz = -cy * cp;\n      const rx = cy, rz = sy, ux = -sy * sp, uy = cp, uz = cy * sp;\n      const x = u.uCamPos[0], y = u.uCamPos[1], z = u.uCamPos[2];\n      u.uCamForward[0] = fx;\n      u.uCamForward[1] = fy;\n      u.uCamForward[2] = fz;\n      const v = this.view, w = this.world;\n      v[0] = rx;\n      v[4] = 0;\n      v[8] = rz;\n      v[12] = -(rx * x + rz * z);\n      v[1] = ux;\n      v[5] = uy;\n      v[9] = uz;\n      v[13] = -(ux * x + uy * y + uz * z);\n      v[2] = -fx;\n      v[6] = -fy;\n      v[10] = -fz;\n      v[14] = fx * x + fy * y + fz * z;\n      v[3] = v[7] = v[11] = 0;\n      v[15] = 1;\n      w[0] = rx;\n      w[1] = 0;\n      w[2] = rz;\n      w[3] = 0;\n      w[4] = ux;\n      w[5] = uy;\n      w[6] = uz;\n      w[7] = 0;\n      w[8] = -fx;\n      w[9] = -fy;\n      w[10] = -fz;\n      w[11] = 0;\n      w[12] = x;\n      w[13] = y;\n      w[14] = z;\n      w[15] = 1;\n      const p = this.projection, inv = this.inverseProjection;\n      const f = 1 / Math.tan(u.uFovY / 2), near = 0.35, far = 2e4;\n      const c = (far + near) / (near - far), d = 2 * far * near / (near - far);\n      p.fill(0);\n      p[0] = f / aspect;\n      p[5] = f;\n      p[10] = c;\n      p[11] = -1;\n      p[14] = d;\n      inv.fill(0);\n      inv[0] = aspect / f;\n      inv[5] = 1 / f;\n      inv[11] = 1 / d;\n      inv[14] = -1;\n      inv[15] = c / d;\n      multiply(u.uViewProj, p, v);\n      multiply(u.uInvViewProj, w, inv);\n    }\n    snapshot() {\n      return {\n        primed: this.primed,\n        screens: this.screens,\n        altitude: this.altitude,\n        scrollVelocity: this.scrollVelocity,\n        altitudeVelocity: this.altitudeVelocity,\n        pointerYaw: this.pointerYaw,\n        pointerPitch: this.pointerPitch\n      };\n    }\n    /** Capture altitude without replacing the live host\'s scroll ABI. */\n    setSourceOverride(source) {\n      const next = source === null ? null : finite2(source);\n      if (next === this.sourceOverride) return;\n      this.sourceOverride = next;\n      this.primed = false;\n      this.scrollVelocity = this.altitudeVelocity = 0;\n    }\n    restore(state) {\n      this.primed = state.primed;\n      this.screens = state.screens;\n      this.altitude = state.altitude;\n      this.scrollVelocity = state.scrollVelocity;\n      this.altitudeVelocity = state.altitudeVelocity;\n      this.pointerYaw = state.pointerYaw;\n      this.pointerPitch = state.pointerPitch;\n    }\n  };\n  function multiply(out, a, b) {\n    for (let col = 0; col < 4; col++) {\n      const c = col * 4, b0 = b[c], b1 = b[c + 1], b2 = b[c + 2], b3 = b[c + 3];\n      out[c] = a[0] * b0 + a[4] * b1 + a[8] * b2 + a[12] * b3;\n      out[c + 1] = a[1] * b0 + a[5] * b1 + a[9] * b2 + a[13] * b3;\n      out[c + 2] = a[2] * b0 + a[6] * b1 + a[10] * b2 + a[14] * b3;\n      out[c + 3] = a[3] * b0 + a[7] * b1 + a[11] * b2 + a[15] * b3;\n    }\n  }\n\n  // src/shader-pack/cadence.ts\n  var PackCadence = class {\n    bank;\n    spec;\n    program;\n    decision = { active: false, fps: 0 };\n    constructor(bank, spec) {\n      this.bank = bank;\n      this.spec = spec;\n      this.program = spec ? bank.compile(spec.activeWhen) : null;\n    }\n    /** Reuses its result object. null means the host chooses its usual cadence. */\n    evaluate() {\n      if (!this.spec || !this.program) return null;\n      const active = this.bank.evaluate(this.program) !== 0;\n      this.decision.active = active;\n      this.decision.fps = active ? this.spec.activeFps : this.spec.idleFps;\n      return this.decision;\n    }\n  };\n\n  // src/shader-pack/engine-types.ts\n  var QUALITY_VALUE = { low: 0, balanced: 1, high: 2 };\n\n  // src/shader-pack/engine-frame.ts\n  function cameraInput() {\n    return {\n      distancePx: 0,\n      maxScrollPx: 0,\n      frameHeightPx: 1,\n      offsetPx: 0,\n      dtSeconds: 0,\n      timeSeconds: 0,\n      width: 1,\n      height: 1\n    };\n  }\n  function reusableLighting() {\n    return {\n      sunDir: [0, 0, 0],\n      moonDir: [0, 0, 0],\n      keyDir: [0, 0, 0],\n      sunElDeg: 0,\n      sunCol: [0, 0, 0],\n      moonCol: [0, 0, 0],\n      keyCol: [0, 0, 0],\n      zen: [0, 0, 0],\n      hor: [0, 0, 0],\n      glow: [0, 0, 0],\n      amb: [0, 0, 0],\n      stars: 0,\n      night: 0,\n      mist: 0\n    };\n  }\n  function updateLighting(out, e) {\n    for (let i = 0; i < 3; i++) {\n      const sign = i === 2 ? -1 : 1;\n      out.sunDir[i] = e.sunDir[i] * sign;\n      out.moonDir[i] = e.moonDir[i] * sign;\n      out.keyDir[i] = e.keyDir[i] * sign;\n    }\n    out.sunElDeg = Math.asin(e.sunDir[1]) * 180 / Math.PI;\n    out.sunCol = e.sunColor;\n    out.moonCol = e.moonColor;\n    out.keyCol = e.keyCol;\n    out.zen = e.zenith;\n    out.hor = e.horizon;\n    out.glow = e.sunGlow;\n    out.amb = e.ambientColor;\n    out.stars = e.starAmt;\n    out.night = e.nightFactor;\n    out.mist = e.fogBoost + Math.max(0, e.haze - 0.85);\n  }\n  function publishFrame(bank, data, frame, sky2) {\n    const c = data.camera, e = data.environment, v = bank.values;\n    v[0] = data.time;\n    v[1] = data.dt;\n    v[2] = data.frame;\n    v[3] = data.timeOfDay;\n    v[4] = data.season;\n    v[5] = c.uAltitude;\n    v[6] = c.uAltitudeVel;\n    v[7] = c.uScroll[0];\n    v[8] = c.uScroll[1];\n    v[9] = c.uScroll[2];\n    v[10] = c.uScroll[3];\n    v[11] = data.quality;\n    v[12] = Number(sky2?.busy() ?? false);\n    v[13] = Number(sky2?.precipitationActive() ?? false);\n    v[14] = Number(!!frame.camera.reducedMotion);\n    v[15] = Number(!!frame.camera.dragging);\n    v[16] = e?.rainIntensity ?? 0;\n    v[17] = e?.precipType === 2 ? e.precipIntensity : 0;\n    v[18] = e?.wetness ?? 0;\n    v[19] = e?.lightning ?? 0;\n    v[20] = e?.coverage ?? 0;\n    v[21] = e?.fogBoost ?? 0;\n    v[22] = e?.visibilityKm ?? 50;\n    v[23] = e?.nightFactor ?? data.lighting.night;\n    v[24] = frame.width;\n    v[25] = frame.height;\n  }\n\n  // src/shader-pack/glsl-uniforms.ts\n  function paramDeclarations(params = {}) {\n    return Object.entries(params).map(([name, spec]) => `uniform ${spec.type === "color" ? "vec3" : spec.type} uParam_${name};`).join("\\n");\n  }\n  function createParamSimBinder(gl, program, layout) {\n    const params = Object.entries(layout.params ?? {}).map(([name, spec]) => ({ name, spec, location: gl.getUniformLocation(program, "uParam_" + name) }));\n    const sims = (layout.simUniforms ?? []).map((name) => ({ name, location: gl.getUniformLocation(program, name) }));\n    return (data) => {\n      for (const p of params) {\n        if (p.location === null) continue;\n        const v = data.params[p.name] ?? p.spec.default;\n        switch (p.spec.type) {\n          case "float":\n            gl.uniform1f(p.location, v);\n            break;\n          case "int":\n          case "bool":\n            gl.uniform1i(p.location, Number(v));\n            break;\n          case "vec2":\n            gl.uniform2fv(p.location, v);\n            break;\n          case "vec3":\n          case "color":\n            gl.uniform3fv(p.location, v);\n            break;\n          case "vec4":\n            gl.uniform4fv(p.location, v);\n            break;\n        }\n      }\n      for (const s of sims) {\n        if (s.location === null) continue;\n        const v = data.simUniforms[s.name];\n        if (!v) {\n          gl.uniform4f(s.location, 0, 0, 0, 0);\n          continue;\n        }\n        switch (v.length) {\n          case 1:\n            gl.uniform1fv(s.location, v);\n            break;\n          case 2:\n            gl.uniform2fv(s.location, v);\n            break;\n          case 3:\n            gl.uniform3fv(s.location, v);\n            break;\n          case 4:\n            gl.uniform4fv(s.location, v);\n            break;\n        }\n      }\n    };\n  }\n  function uniformLocations(gl, program, names) {\n    const locations = {};\n    for (const name of names) locations[name] = gl.getUniformLocation(program, name);\n    return locations;\n  }\n\n  // src/shader-pack/sky-samplers.ts\n  var WS_SKY_UNITS = { first: 0, atlas: 0, shadow: 4, blueNoise: 5, noise3D: 6, prevFirst: 7, count: 11 };\n  var SAMPLERS = [\n    "uCloudLayer0",\n    "uCloudLayer1",\n    "uCloudLayer2",\n    "uCloudLayer3",\n    "uCloudShadowMap",\n    "uWsBlueNoise",\n    "uWsNoise3D",\n    "uCloudPrev0",\n    "uCloudPrev1",\n    "uCloudPrev3",\n    "uCloudShadowPrev"\n  ];\n  var contexts = /* @__PURE__ */ new WeakMap();\n  function blueNoiseTile() {\n    const size = 16, count = size * size, tile = new Uint8Array(count);\n    const occupied = new Uint8Array(count), points = new Uint16Array(count);\n    let seed = 5370206;\n    const random = () => {\n      seed ^= seed << 13;\n      seed ^= seed >>> 17;\n      seed ^= seed << 5;\n      return seed >>> 0;\n    };\n    for (let rank = 0; rank < count; rank++) {\n      let best = -1, bestDistance = -1;\n      for (let candidate = 0; candidate < 24; candidate++) {\n        let p = random() % count;\n        while (occupied[p]) p = (p + 1) % count;\n        let distance = size * size;\n        for (let i = 0; i < rank; i++) {\n          const q = points[i];\n          const dx0 = Math.abs(p % size - q % size), dy0 = Math.abs((p >> 4) - (q >> 4));\n          const dx = Math.min(dx0, size - dx0), dy = Math.min(dy0, size - dy0);\n          distance = Math.min(distance, dx * dx + dy * dy);\n        }\n        if (distance > bestDistance) {\n          bestDistance = distance;\n          best = p;\n        }\n      }\n      occupied[best] = 1;\n      points[rank] = best;\n      tile[best] = rank;\n    }\n    return tile;\n  }\n  function textures(gl) {\n    const existing = contexts.get(gl);\n    if (existing && gl.isTexture(existing.dummy2D)) return existing;\n    const handles = [];\n    const make = () => {\n      const t = gl.createTexture();\n      if (!t) throw new Error("Sky sampler texture allocation failed");\n      handles.push(t);\n      return t;\n    };\n    const active = gl.getParameter(gl.ACTIVE_TEXTURE);\n    gl.activeTexture(gl.TEXTURE0 + WS_SKY_UNITS.noise3D);\n    const previous2D = gl.getParameter(gl.TEXTURE_BINDING_2D);\n    const previous3D = gl.getParameter(gl.TEXTURE_BINDING_3D);\n    try {\n      const made = { dummy2D: make(), dummy3D: make(), blueNoise: make() };\n      const setup = (target, texture) => {\n        gl.bindTexture(target, texture);\n        gl.texParameteri(target, gl.TEXTURE_MIN_FILTER, gl.NEAREST);\n        gl.texParameteri(target, gl.TEXTURE_MAG_FILTER, gl.NEAREST);\n        gl.texParameteri(target, gl.TEXTURE_WRAP_S, gl.REPEAT);\n        gl.texParameteri(target, gl.TEXTURE_WRAP_T, gl.REPEAT);\n      };\n      setup(gl.TEXTURE_2D, made.dummy2D);\n      gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, 1, 1, 0, gl.RGBA, gl.UNSIGNED_BYTE, new Uint8Array([0, 0, 0, 255]));\n      setup(gl.TEXTURE_3D, made.dummy3D);\n      gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_WRAP_R, gl.REPEAT);\n      gl.texImage3D(gl.TEXTURE_3D, 0, gl.RGBA8, 1, 1, 1, 0, gl.RGBA, gl.UNSIGNED_BYTE, new Uint8Array([0, 0, 0, 255]));\n      setup(gl.TEXTURE_2D, made.blueNoise);\n      gl.texImage2D(gl.TEXTURE_2D, 0, gl.R8, 16, 16, 0, gl.RED, gl.UNSIGNED_BYTE, blueNoiseTile());\n      contexts.set(gl, made);\n      return made;\n    } catch (error) {\n      for (const texture of handles) gl.deleteTexture(texture);\n      throw error;\n    } finally {\n      gl.bindTexture(gl.TEXTURE_2D, previous2D);\n      gl.bindTexture(gl.TEXTURE_3D, previous3D);\n      gl.activeTexture(active);\n    }\n  }\n  function skySamplerCacheMarker(gl) {\n    return contexts.get(gl) ?? null;\n  }\n  function releaseSkySamplerTexturesSince(gl, marker) {\n    if (contexts.has(gl) && contexts.get(gl) !== marker) disposeSkySamplerTextures(gl);\n  }\n  function forgetSkySamplerTextures(gl) {\n    contexts.delete(gl);\n  }\n  function disposeSkySamplerTextures(gl) {\n    const t = contexts.get(gl);\n    if (!t) return;\n    gl.deleteTexture(t.dummy2D);\n    gl.deleteTexture(t.dummy3D);\n    gl.deleteTexture(t.blueNoise);\n    contexts.delete(gl);\n  }\n  function createSkySamplerBinder(gl, program) {\n    const t = textures(gl);\n    const locations = uniformLocations(gl, program, SAMPLERS);\n    const enabled = gl.getUniformLocation(program, "uWsSkyEnabled");\n    const clouds = gl.getUniformLocation(program, "uCloudsEnabled");\n    const fade = gl.getUniformLocation(program, "uCloudFade");\n    return (sky2) => {\n      for (let unit = 0; unit < 5; unit++) {\n        gl.activeTexture(gl.TEXTURE0 + unit);\n        gl.bindTexture(gl.TEXTURE_2D, t.dummy2D);\n      }\n      for (let unit = WS_SKY_UNITS.prevFirst; unit < WS_SKY_UNITS.count; unit++) {\n        gl.activeTexture(gl.TEXTURE0 + unit);\n        gl.bindTexture(gl.TEXTURE_2D, t.dummy2D);\n      }\n      sky2?.bindSamplers(program, WS_SKY_UNITS.first, WS_SKY_UNITS.prevFirst);\n      if (!sky2 && fade !== null) gl.uniform4f(fade, 1, 1, 1, 1);\n      gl.activeTexture(gl.TEXTURE0 + WS_SKY_UNITS.blueNoise);\n      gl.bindTexture(gl.TEXTURE_2D, t.blueNoise);\n      gl.activeTexture(gl.TEXTURE0 + WS_SKY_UNITS.noise3D);\n      gl.bindTexture(gl.TEXTURE_3D, sky2?.getNoiseTexture() ?? t.dummy3D);\n      for (let i = 0; i < SAMPLERS.length; i++) {\n        const loc = locations[SAMPLERS[i]];\n        if (loc !== null) gl.uniform1i(loc, i);\n      }\n      if (enabled !== null) gl.uniform1f(enabled, sky2 ? 1 : 0);\n      if (!sky2 && clouds !== null) gl.uniform1f(clouds, 0);\n      gl.activeTexture(gl.TEXTURE0);\n    };\n  }\n\n  // src/shader-pack/glsl-env.ts\n  var sky = SKY_BASE_GLSL.replace("vec3 skyGrade(vec3 hdr) {", "#ifndef WS_VERTEX_SHADER\\nvec3 skyGrade(vec3 hdr) {").replace("// ---- end sky-base.js ----", "#endif\\n// ---- end sky-base.js ----");\n  var ENV_GLSL = `precision highp float;\n${sky}\nuniform float uTime, uDt, uFrame, uTimeOfDay, uSeason;\nuniform vec3 uSunColor, uKeyDir, uKeyColor;\nuniform vec4 uWeather, uAtmos;\nuniform vec2 uWind, uResolution;\nuniform float uDpr, uQuality;\nuniform vec4 uPointer, uScroll, uWin;\nuniform float uAltitude, uAltitudeVel;\nuniform vec3 uCamPos, uCamForward;\nuniform float uCamYaw, uCamPitch, uFovY;\nuniform mat4 uViewProj, uInvViewProj;\n#define uWsSkyAtlas uCloudLayer0\n#define uWsCloudShadow uCloudShadowMap\nuniform sampler2D uWsBlueNoise;\nuniform highp sampler3D uWsNoise3D;\nuniform float uWsSkyEnabled;\nvec3 sampleWsSky(vec3 dir) {\n  if (uWsSkyEnabled < 0.5) return vec3(0.0);\n  return sampleBakedSky(dir);\n}\n`;\n  function envGlsl(layout = {}, stage = "fragment") {\n    return (stage === "vertex" ? "#define WS_VERTEX_SHADER\\n" : "") + ENV_GLSL + paramDeclarations(layout.params);\n  }\n  var NAMES = [\n    "uTime",\n    "uDt",\n    "uFrame",\n    "uTimeOfDay",\n    "uSeason",\n    "uSunDir",\n    "uSunColor",\n    "uMoonDir",\n    "uMoonColor",\n    "uKeyDir",\n    "uKeyColor",\n    "uWeather",\n    "uAtmos",\n    "uWind",\n    "uResolution",\n    "uDpr",\n    "uQuality",\n    "uPointer",\n    "uScroll",\n    "uAltitude",\n    "uAltitudeVel",\n    "uCamPos",\n    "uCamForward",\n    "uCamYaw",\n    "uCamPitch",\n    "uFovY",\n    "uViewProj",\n    "uInvViewProj",\n    "uWin"\n  ];\n  function createEnvBinder(gl, program, layout = {}) {\n    const u = uniformLocations(gl, program, NAMES);\n    const extras = createParamSimBinder(gl, program, layout);\n    const samplers = createSkySamplerBinder(gl, program);\n    const scalar = (name, v) => {\n      if (u[name] != null) gl.uniform1f(u[name], v);\n    };\n    const vec3 = (name, v, flip = false) => {\n      if (u[name] != null) gl.uniform3f(u[name], v[0], v[1], flip ? -v[2] : v[2]);\n    };\n    return (data) => {\n      samplers(data.sky);\n      const e = data.environment, p = data.lighting, c = data.camera;\n      scalar("uTime", data.time);\n      scalar("uDt", data.dt);\n      scalar("uFrame", data.frame);\n      scalar("uTimeOfDay", data.timeOfDay);\n      scalar("uSeason", data.season);\n      vec3("uSunDir", e?.sunDir ?? p.sunDir, !e);\n      vec3("uSunColor", e?.sunColor ?? p.sunCol);\n      vec3("uMoonDir", e?.moonDir ?? p.moonDir, !e);\n      vec3("uMoonColor", e?.moonColor ?? p.moonCol);\n      vec3("uKeyDir", e?.keyDir ?? p.keyDir, !e);\n      vec3("uKeyColor", e?.keyCol ?? p.keyCol);\n      if (u.uWeather != null) gl.uniform4f(\n        u.uWeather,\n        e?.rainIntensity ?? 0,\n        e?.precipType === 2 ? e.precipIntensity : 0,\n        e?.wetness ?? 0,\n        e?.lightning ?? 0\n      );\n      if (u.uAtmos != null) gl.uniform4f(u.uAtmos, e?.coverage ?? 0, e?.fogBoost ?? 0, e?.visibilityKm ?? 50, e?.exposure ?? 1);\n      if (u.uWind != null) gl.uniform2f(u.uWind, e?.windVec[0] ?? 0, e?.windVec[1] ?? 0);\n      if (u.uResolution != null) gl.uniform2f(u.uResolution, data.width, data.height);\n      scalar("uDpr", data.dpr);\n      scalar("uQuality", data.quality);\n      if (u.uPointer != null) gl.uniform4fv(u.uPointer, c.uPointer);\n      if (u.uScroll != null) gl.uniform4fv(u.uScroll, c.uScroll);\n      scalar("uAltitude", c.uAltitude);\n      scalar("uAltitudeVel", c.uAltitudeVel);\n      vec3("uCamPos", c.uCamPos);\n      vec3("uCamForward", c.uCamForward);\n      scalar("uCamYaw", c.uCamYaw);\n      scalar("uCamPitch", c.uCamPitch);\n      scalar("uFovY", c.uFovY);\n      if (u.uViewProj != null) gl.uniformMatrix4fv(u.uViewProj, false, c.uViewProj);\n      if (u.uInvViewProj != null) gl.uniformMatrix4fv(u.uInvViewProj, false, c.uInvViewProj);\n      if (u.uWin != null) gl.uniform4f(u.uWin, c.uWin[0], c.uWin[1], 0, c.uWin[3]);\n      extras(data);\n    };\n  }\n\n  // src/companion-stage/window-geometry.ts\n  var focalLength = 1.2;\n  var horizon = 0.46;\n\n  // src/companion-stage/shader-common.ts\n  var GL3_COMMON_HEADER = [\n    "#version 300 es",\n    "precision highp float;",\n    "uniform vec2 uRes;",\n    "uniform float uDpr;",\n    "uniform float uTime;",\n    "uniform vec4 uWin;",\n    // x: apW, y: apH, z: D, w: elev\n    "uniform vec3 uSunDir;",\n    "uniform vec3 uMoonDir;",\n    "uniform vec3 uSunCol;",\n    "uniform vec3 uMoonCol;",\n    "uniform vec3 uKeyDir;",\n    "uniform vec3 uKeyCol;",\n    "uniform vec3 uZen;",\n    "uniform vec3 uHor;",\n    "uniform vec3 uGlow;",\n    "uniform vec3 uAmb;",\n    "uniform vec4 uMisc;",\n    // x: stars, y: night, z: hour, w: dawn mist\n    "uniform vec4 uProjection;",\n    `const float F = ${focalLength};`,\n    `const float HOR = ${horizon};`,\n    "float ss(float a, float b, float x){ float t = clamp((x - a) / (b - a), 0.0, 1.0); return t * t * (3.0 - 2.0 * t); }",\n    "float hash21(vec2 p){ p = fract(p * vec2(234.34, 435.345)); p += dot(p, p + 34.23); return fract(p.x * p.y); }",\n    "float vn(vec2 p){",\n    "  vec2 i = floor(p); vec2 f = fract(p); vec2 u = f * f * (3.0 - 2.0 * f);",\n    "  float a = hash21(i), b = hash21(i + vec2(1.0, 0.0)), c = hash21(i + vec2(0.0, 1.0)), d = hash21(i + vec2(1.0, 1.0));",\n    "  return mix(mix(a, b, u.x), mix(c, d, u.x), u.y);",\n    "}",\n    "const mat2 ROT = mat2(1.6, 1.2, -1.2, 1.6);",\n    "float fbm3(vec2 p){ float v = 0.0, a = 0.5; for (int i = 0; i < 3; i++) { v += a * vn(p); p = ROT * p + 3.1; a *= 0.5; } return v / 0.875; }",\n    "float fbm4(vec2 p){ float v = 0.0, a = 0.5; for (int i = 0; i < 4; i++) { v += a * vn(p); p = ROT * p + 3.1; a *= 0.5; } return v / 0.9375; }",\n    "// Exact rail-anchored asymmetric window projection matching viewQ() / viewRay()",\n    "vec4 projectWin(vec3 worldPos, vec3 ro, float tilt, float zNear, float zFar){",\n    "  vec3 v = worldPos - ro;",\n    "  float cx = uProjection.x * v.x + uProjection.z * v.z;",\n    "  float cy = uProjection.y * v.y + (uProjection.w + tilt * uProjection.y / F) * v.z;",\n    "  float cz = ((zFar + zNear) / (zFar - zNear)) * v.z - (2.0 * zFar * zNear / (zFar - zNear));",\n    "  return vec4(cx, cy, cz, v.z);",\n    "}",\n    "float depthFromVz(float vz, float zNear, float zFar){",\n    "  return clamp((zFar / (zFar - zNear)) * (1.0 - zNear / max(vz, zNear)), 0.0, 0.99999);",\n    "}",\n    ""\n  ].join("\\n");\n  var GL3_FRAG_HELPERS = [\n    "vec2 viewQ(){ vec2 fc = gl_FragCoord.xy / uDpr; return vec2((fc.x - 0.5 * uWin.x) / uWin.y, (fc.y - uWin.z) / uWin.y - HOR); }",\n    "vec3 viewRay(vec2 q, float tilt){ return normalize(vec3(q.x, q.y - tilt, F)); }",\n    "vec3 skyCol(vec3 rd){",\n    "  float y = max(rd.y, 0.0);",\n    "  vec3 c = mix(uHor, uZen, ss(-0.01, 0.45, sqrt(y) * 0.75 + y * 0.5));",\n    "  float sd = max(dot(rd, uSunDir), 0.0);",\n    "  c += uGlow * (0.32 * exp(-y * 8.0) + 0.6 * pow(sd, 6.0) * exp(-y * 2.5));",\n    "  return c;",\n    "}",\n    "vec3 haze(vec3 rd){ return skyCol(normalize(vec3(rd.x, 0.0, rd.z))); }",\n    "vec3 sunMoon(vec3 rd){",\n    "  float sd = dot(rd, uSunDir), md = dot(rd, uMoonDir);",\n    "  vec3 c = uSunCol * (ss(0.99955, 0.99972, sd) * 4.0 + pow(max(sd, 0.0), 900.0) * 1.5 + pow(max(sd, 0.0), 70.0) * 0.10);",\n    "  float disc = ss(0.99958, 0.99972, md);",\n    "  float maria = 0.82 + 0.18 * vn((rd.xy - uMoonDir.xy) * 260.0);",\n    "  c += uMoonCol * (disc * 2.4 * maria + pow(max(md, 0.0), 300.0) * 0.5 + pow(max(md, 0.0), 30.0) * 0.06);",\n    "  return c;",\n    "}",\n    "float starField(vec3 rd){",\n    "  vec2 p = rd.xy / max(rd.z, 0.2) * 64.0;",\n    "  vec2 c = floor(p); vec2 f = fract(p) - 0.5;",\n    "  float h = hash21(c);",\n    "  vec2 o = (vec2(hash21(c + 7.1), hash21(c + 3.7)) - 0.5) * 0.6;",\n    "  float d = length(f - o);",\n    "  float tw = 0.6 + 0.4 * sin(uTime * (0.7 + h * 1.8) + h * 50.0);",\n    "  return step(0.93, h) * max(0.0, 1.0 - d / 0.2) * tw * (0.35 + 0.65 * hash21(c + 1.3)) * ss(0.01, 0.15, rd.y);",\n    "}",\n    "vec4 skyClouds(vec3 ro, vec3 rd, float height, float cover){",\n    "  if (rd.y < 0.012) return vec4(0.0);",\n    "  float t = (height - ro.y) / rd.y;",\n    "  vec2 p = (ro.xz + rd.xz * t) * 0.035 + vec2(uTime * 0.010, uTime * 0.004);",\n    "  vec2 w = vec2(vn(p * 0.8 + 3.0), vn(p * 0.8 - 2.0)) - 0.5;",\n    "  float n = fbm3(p + w * 0.9);",\n    "  float a = ss(cover, cover + 0.30, n) * ss(0.012, 0.11, rd.y);",\n    "  float fwd = pow(max(dot(rd, uSunDir), 0.0), 4.0);",\n    "  vec3 c = uAmb * 0.78 + uKeyCol * (0.28 + 0.55 * fwd) * (1.15 - 0.6 * ss(0.5, 0.95, n)) + uGlow * 0.45 * exp(-rd.y * 5.0);",\n    "  return vec4(c, a * 0.9);",\n    "}",\n    "vec3 aces(vec3 x){ return clamp((x * (2.51 * x + 0.03)) / (x * (2.43 * x + 0.59) + 0.14), 0.0, 1.0); }",\n    "vec4 finish(vec3 col){",\n    "  col = aces(max(col, vec3(0.0)) * 0.95);",\n    "  col = pow(col, vec3(0.92)) * 0.9;",\n    "  vec2 g = gl_FragCoord.xy / uRes;",\n    "  col *= mix(0.80, 1.0, ss(0.86, 0.28, length((g - vec2(0.5, 0.52)) * vec2(1.0, 0.92))));",\n    "  col += (hash21(gl_FragCoord.xy + fract(uTime * 7.0)) - 0.5) / 255.0;",\n    "  return vec4(col, 1.0);",\n    "}",\n    ""\n  ].join("\\n");\n  var FS_QUAD_VERT = [\n    "#version 300 es",\n    "layout(location = 0) in vec2 aPos;",\n    "void main(){ gl_Position = vec4(aPos, 0.99999, 1.0); }"\n  ].join("\\n");\n\n  // src/companion-stage/sky-adapter.ts\n  var precipitationActive = (e) => !!e && e.precipEnabled && e.precipType > 0 && e.precipIntensity > 0.01;\n  var STAGE_WEATHER_HELPERS = `\nvec3 stageHaze(vec3 rd) { return uStageFog.rgb; }\nvec3 stageSurface(vec3 albedo, float up) {\n  vec3 tinted = albedo * uSeasonTint.rgb * (1.0 - 0.27 * uWeatherEnv.x);\n  return mix(tinted, vec3(0.76, 0.83, 0.88), clamp(uWeatherEnv.y * up, 0.0, 0.88));\n}\nvec3 stageWeather(vec3 col, float distanceToCamera) {\n  float fog = 1.0 - exp(-distanceToCamera * (uStageFog.w + 0.003 * max(uAtmosphereExt.x, 0.0)));\n  return mix(col, uStageFog.rgb, fog) + vec3(0.42, 0.52, 0.76) * uWeatherEnv.w * 0.55;\n}\n`;\n  var TERRESTRIAL_SKY_HEADER = GL3_COMMON_HEADER.replace("uniform vec3 uSunDir;\\n", "").replace("uniform vec3 uMoonDir;\\n", "") + SKY_BASE_GLSL + `\nuniform vec4 uStageFog;\nvec3 stageSunDir() { return vec3(uSunDir.x, uSunDir.y, -uSunDir.z); }\nvec3 stageMoonDir() { return vec3(uMoonDir.x, uMoonDir.y, -uMoonDir.z); }\nvec3 sampleStageSkyLinear(vec3 rd) {\n  vec4 s = sampleBakedSkyRGBA(vec3(rd.x, rd.y, -rd.z));\n  return max(s.rgb, vec3(0.0)) * max(uSkyTint.w, 0.25);\n}\n`;\n  var TERRESTRIAL_SKY_HELPERS = GL3_FRAG_HELPERS.replaceAll("uSunDir", "stageSunDir()").replaceAll("uMoonDir", "stageMoonDir()") + STAGE_WEATHER_HELPERS + `\nvec2 glassUv(){ return gl_FragCoord.xy / uDpr / uWin.y; }\nfloat pxWorld(float t){ return t / (F * uWin.y * uDpr); }\n`;\n  function stageWeatherBinder(gl, program) {\n    const fog = gl.getUniformLocation(program, "uStageFog");\n    const weather = gl.getUniformLocation(program, "uWeatherEnv");\n    const atmosphere = gl.getUniformLocation(program, "uAtmosphereExt");\n    const season = gl.getUniformLocation(program, "uSeasonTint");\n    return (e) => {\n      gl.uniform4f(fog, ...e.fogColor, e.fogDensity * 30);\n      gl.uniform4f(weather, e.wetness, e.snowCover, e.rainIntensity, e.lightning);\n      gl.uniform4f(atmosphere, e.fogBoost, e.overcast, e.nightFactor, e.precipType);\n      gl.uniform4f(season, ...e.seasonTint, e.season === "spring" ? 0 : e.season === "summer" ? 1 : e.season === "autumn" ? 2 : 3);\n    };\n  }\n\n  // src/shader-pack/glsl-stage-compat.ts\n  var stripVersion = (s) => s.replace(/^#version 300 es\\n/, "");\n  var ABI = `\nuniform vec4 uScroll;\nuniform float uAltitude, uAltitudeVel, uQuality, uFrame, uDt;\n`;\n  var STAGE_COMPAT = stripVersion(TERRESTRIAL_SKY_HEADER) + TERRESTRIAL_SKY_HELPERS + ABI;\n  function stageCompatGlsl(layout = {}, stage = "fragment", mode = "terrestrial") {\n    const base = stage === "vertex" ? stripVersion(GL3_COMMON_HEADER) + ABI : mode === "common" ? stripVersion(GL3_COMMON_HEADER) + GL3_FRAG_HELPERS + ABI : STAGE_COMPAT;\n    return base + paramDeclarations(layout.params);\n  }\n  var NAMES2 = [\n    "uRes",\n    "uDpr",\n    "uTime",\n    "uWin",\n    "uProjection",\n    "uSunDir",\n    "uSunCol",\n    "uMoonDir",\n    "uMoonCol",\n    "uKeyDir",\n    "uKeyCol",\n    "uZen",\n    "uHor",\n    "uGlow",\n    "uAmb",\n    "uMisc",\n    "uScroll",\n    "uAltitude",\n    "uAltitudeVel",\n    "uQuality",\n    "uFrame",\n    "uDt"\n  ];\n  function createStageCompatBinder(gl, program, layout = {}) {\n    const u = uniformLocations(gl, program, NAMES2);\n    const samplers = createSkySamplerBinder(gl, program);\n    const extras = createParamSimBinder(gl, program, layout);\n    const bakedSky = layout.bakedSky ?? true;\n    const weather = stageWeatherBinder({\n      getUniformLocation: (p, n) => gl.getUniformLocation(p, n),\n      uniform4f: (loc, x, y, z, w) => {\n        if (loc !== null) gl.uniform4f(loc, x, y, z, w);\n      }\n    }, program);\n    const scalar = (name, v) => {\n      if (u[name] != null) gl.uniform1f(u[name], v);\n    };\n    const vec3 = (name, v) => {\n      if (u[name] != null) gl.uniform3f(u[name], v[0], v[1], v[2]);\n    };\n    return (data) => {\n      samplers(bakedSky ? data.sky : null);\n      if (data.environment) weather(data.environment);\n      const tp = data.lighting, c = data.camera;\n      if (u.uRes != null) gl.uniform2f(u.uRes, data.width, data.height);\n      scalar("uDpr", data.dpr);\n      scalar("uTime", data.time);\n      if (u.uWin != null) gl.uniform4f(u.uWin, c.uWin[0], c.uWin[1], 0, c.uWin[3]);\n      if (u.uProjection != null) gl.uniform4f(u.uProjection, data.projection[0], data.projection[1], data.projection[2], data.projection[3]);\n      if (!bakedSky) {\n        vec3("uSunDir", tp.sunDir);\n        vec3("uMoonDir", tp.moonDir);\n      } else if (!data.sky) {\n        const e = data.environment;\n        if (u.uSunDir != null) gl.uniform3f(u.uSunDir, e?.sunDir[0] ?? tp.sunDir[0], e?.sunDir[1] ?? tp.sunDir[1], e?.sunDir[2] ?? -tp.sunDir[2]);\n        if (u.uMoonDir != null) gl.uniform3f(u.uMoonDir, e?.moonDir[0] ?? tp.moonDir[0], e?.moonDir[1] ?? tp.moonDir[1], e?.moonDir[2] ?? -tp.moonDir[2]);\n      }\n      vec3("uSunCol", tp.sunCol);\n      vec3("uMoonCol", tp.moonCol);\n      vec3("uKeyDir", tp.keyDir);\n      vec3("uKeyCol", tp.keyCol);\n      vec3("uZen", tp.zen);\n      vec3("uHor", tp.hor);\n      vec3("uGlow", tp.glow);\n      vec3("uAmb", tp.amb);\n      if (u.uMisc != null) gl.uniform4f(u.uMisc, tp.stars, tp.night, data.timeOfDay, tp.mist);\n      if (u.uScroll != null) gl.uniform4fv(u.uScroll, c.uScroll);\n      scalar("uAltitude", c.uAltitude);\n      scalar("uAltitudeVel", c.uAltitudeVel);\n      scalar("uQuality", data.quality);\n      scalar("uFrame", data.frame);\n      scalar("uDt", data.dt);\n      extras(data);\n    };\n  }\n\n  // src/shader-pack/lifecycle.ts\n  var PassLifecycle = class {\n    mode;\n    bank;\n    when;\n    watchSlots;\n    epsilons;\n    baseline;\n    invalidators;\n    intervalMs;\n    cooldownMs;\n    ran = false;\n    dirty = true;\n    lastRunMs = 0;\n    constructor(bank, passType, spec = {}) {\n      this.bank = bank;\n      this.mode = spec.mode ?? (passType === "init" || passType === "bake" || passType === "tiled" ? "once" : "always");\n      this.when = spec.when === void 0 ? null : bank.compile(spec.when);\n      this.watchSlots = (spec.watch ?? []).map((w) => bank.slot(w.var));\n      this.epsilons = new Float64Array((spec.watch ?? []).map((w) => w.epsilon ?? 0));\n      this.baseline = new Float64Array(this.watchSlots.length);\n      this.invalidators = (spec.invalidateOn ?? []).map((name) => bank.slot(name));\n      this.intervalMs = spec.intervalMs ?? 0;\n      this.cooldownMs = spec.cooldownMs ?? 0;\n    }\n    shouldRun(nowMs2) {\n      if (!Number.isFinite(nowMs2)) return false;\n      for (const slot of this.invalidators) if (this.bank.values[slot] !== 0) this.dirty = true;\n      if (this.when && this.bank.evaluate(this.when) === 0) return false;\n      if (this.mode === "always") return true;\n      if (!this.ran) return true;\n      if ((this.mode === "on-change" || this.mode === "interval") && nowMs2 - this.lastRunMs < this.cooldownMs) return false;\n      if (this.dirty) return true;\n      if (this.mode === "once") return false;\n      if (this.mode === "interval") return nowMs2 - this.lastRunMs >= this.intervalMs;\n      for (let i = 0; i < this.watchSlots.length; i++) {\n        if (Math.abs(this.bank.values[this.watchSlots[i]] - this.baseline[i]) > this.epsilons[i]) return true;\n      }\n      return false;\n    }\n    markRan(nowMs2) {\n      this.ran = true;\n      this.dirty = false;\n      this.lastRunMs = nowMs2;\n      for (let i = 0; i < this.watchSlots.length; i++) this.baseline[i] = this.bank.values[this.watchSlots[i]];\n    }\n    /** Host chooses affected passes: resize only viewport-relative writers;\n     * context restore / hot reload every rebuilt once or on-change pass. */\n    invalidate() {\n      this.dirty = true;\n    }\n    snapshot() {\n      return { ran: this.ran, dirty: this.dirty, lastRunMs: this.lastRunMs, baseline: this.baseline.slice() };\n    }\n    /** Only restore when pass configuration and watched identifier order match. */\n    restore(state) {\n      if (state.baseline.length !== this.baseline.length) throw new Error("Lifecycle watch shape changed");\n      this.ran = state.ran;\n      this.dirty = state.dirty;\n      this.lastRunMs = state.lastRunMs;\n      this.baseline.set(state.baseline);\n    }\n  };\n\n  // src/shader-pack/engine-passes.ts\n  function passInputOverflow(gl, spec) {\n    const reported = Number(gl.getParameter(gl.MAX_TEXTURE_IMAGE_UNITS));\n    const maxUnits = Number.isFinite(reported) && reported > 0 ? reported : 16;\n    const available = Math.max(0, maxUnits - WS_SKY_UNITS.count);\n    const count = "inputs" in spec ? Object.keys(spec.inputs ?? {}).length : 0;\n    return count > available ? `Pass ${spec.id} quarantined: ${count} inputs exceed ${available} available texture units` : null;\n  }\n  var partialBakes = /* @__PURE__ */ new WeakSet();\n  function createPassExecutor(gl, spec, bank, options) {\n    const lifecycle = new PassLifecycle(bank, spec.type, spec.lifecycle);\n    const result = { drawCalls: 0, complete: true };\n    const overflow = passInputOverflow(gl, spec);\n    if (overflow) {\n      const empty = new Float32Array(16);\n      return {\n        spec,\n        lifecycle,\n        inputSignature: JSON.stringify("inputs" in spec ? spec.inputs : {}),\n        execute: () => result,\n        reset() {\n          lifecycle.invalidate();\n        },\n        snapshotState: () => ({ tile: 0, previousMatrix: empty.slice(), bakingMatrix: empty.slice() }),\n        restoreState() {\n        }\n      };\n    }\n    const draw = "frag" in spec ? spec : null;\n    const program = options.program;\n    if (draw && !program) throw new Error("Drawing pass requires a program: " + spec.id);\n    if (spec.type === "mesh" && !options.mesh) throw new Error("Mesh pass requires buffers: " + spec.id);\n    const include = options.frag?.engineInclude ?? options.vert?.engineInclude;\n    const bind = !program ? null : include === "ws/env.glsl" ? createEnvBinder(gl, program, options.layout) : include === "ws/stage-compat.glsl" ? createStageCompatBinder(\n      gl,\n      program,\n      { ...options.layout, bakedSky: options.frag?.engineInclude === "ws/stage-compat.glsl" && options.frag.stageCompat === "terrestrial" }\n    ) : createParamSimBinder(gl, program, options.layout);\n    const entries = Object.entries(draw?.inputs ?? {}).sort(([a], [b]) => a.localeCompare(b));\n    const inputSignature = JSON.stringify(entries);\n    const inputs = entries.map(([uniform, ref], index) => {\n      const [kind, name, suffix] = ref.split(":");\n      return {\n        kind,\n        name,\n        previous: suffix === "prev",\n        unit: WS_SKY_UNITS.count + index,\n        location: gl.getUniformLocation(program, uniform)\n      };\n    });\n    const previousMatrix = new Float32Array(16), bakingMatrix = new Float32Array(16);\n    function identity(matrix) {\n      matrix.fill(0);\n      matrix[0] = matrix[5] = matrix[10] = matrix[15] = 1;\n    }\n    identity(previousMatrix);\n    let tile = 0;\n    const tiledLocation = spec.type === "tiled" && spec.reproject && program ? gl.getUniformLocation(program, "uTiledPrevViewProj") : null;\n    const camera = [0, 0, 0], lens = [0, 0.15, 90];\n    const precipOptions = { depth: spec.type === "ws-precip" && !!spec.depth, camera, lens };\n    const cameraExpressions = [null, null, null];\n    const lensExpressions = [null, null, null];\n    if (spec.type === "ws-precip") {\n      for (let i = 0; i < 3; i++) {\n        const c = spec.camera?.[i], l = spec.lens?.[i];\n        if (typeof c === "string") cameraExpressions[i] = bank.compile(c);\n        else if (c !== void 0) camera[i] = c;\n        if (typeof l === "string") lensExpressions[i] = bank.compile(l);\n        else if (l !== void 0) lens[i] = l;\n      }\n    }\n    function bindTarget(ctx) {\n      const name = spec.type === "composite" ? "screen" : "target" in spec ? spec.target ?? "screen" : "screen";\n      if (name === "screen") {\n        gl.bindFramebuffer(gl.FRAMEBUFFER, null);\n        gl.viewport(0, 0, ctx.frame.width, ctx.frame.height);\n        gl.enable(gl.SCISSOR_TEST);\n        gl.scissor(0, ctx.frame.y, ctx.frame.width, ctx.frame.rows);\n        return null;\n      }\n      const target = ctx.targets.targets.get(name);\n      if (!target) throw new Error("Pass target is unavailable: " + name);\n      const surface = target.spec.pingPong && (spec.type === "mesh" || spec.type === "ws-sky" || spec.type === "ws-precip") ? target.previous : target.current;\n      gl.bindFramebuffer(gl.FRAMEBUFFER, surface.framebuffer);\n      gl.viewport(0, 0, surface.width, surface.height);\n      gl.disable(gl.SCISSOR_TEST);\n      return target;\n    }\n    function state(fields2) {\n      const depth = fields2.depth ?? "off";\n      if (depth === "off") gl.disable(gl.DEPTH_TEST);\n      else {\n        gl.enable(gl.DEPTH_TEST);\n        gl.depthFunc(depth === "always" ? gl.ALWAYS : depth === "less" ? gl.LESS : gl.LEQUAL);\n      }\n      gl.depthMask(fields2.depthWrite ?? depth !== "off");\n      const color = fields2.colorWrite ?? true;\n      gl.colorMask(color, color, color, color);\n      if (!fields2.blend || fields2.blend === "none") gl.disable(gl.BLEND);\n      else {\n        gl.enable(gl.BLEND);\n        gl.blendEquation(fields2.blend === "max" ? gl.MAX : gl.FUNC_ADD);\n        gl.blendFunc(\n          fields2.blend === "alpha" ? gl.SRC_ALPHA : gl.ONE,\n          fields2.blend === "alpha" ? gl.ONE_MINUS_SRC_ALPHA : gl.ONE\n        );\n      }\n      if (!fields2.cull || fields2.cull === "none") gl.disable(gl.CULL_FACE);\n      else {\n        gl.enable(gl.CULL_FACE);\n        gl.cullFace(fields2.cull === "front" ? gl.FRONT : gl.BACK);\n      }\n    }\n    function clear() {\n      const value = draw?.clear;\n      if (!value) return;\n      let mask = 0;\n      if (value.color) {\n        gl.colorMask(true, true, true, true);\n        gl.clearColor(value.color[0], value.color[1], value.color[2], value.color[3]);\n        mask |= gl.COLOR_BUFFER_BIT;\n      }\n      if (value.depth) {\n        gl.depthMask(true);\n        mask |= gl.DEPTH_BUFFER_BIT;\n      }\n      if (mask) gl.clear(mask);\n    }\n    function bindProgram(ctx, target) {\n      gl.useProgram(program);\n      const width = ctx.data.width, height = ctx.data.height;\n      ctx.data.width = target?.current.width ?? ctx.frame.width;\n      ctx.data.height = target?.current.height ?? ctx.frame.height;\n      try {\n        bind(ctx.data);\n      } finally {\n        ctx.data.width = width;\n        ctx.data.height = height;\n      }\n      for (let i = 0; i < inputs.length; i++) {\n        const input = inputs[i];\n        if (input.location === null) continue;\n        const targetInput = input.kind === "target" ? ctx.targets.targets.get(input.name) : null;\n        let surface = targetInput?.current;\n        if (targetInput?.spec.pingPong) {\n          surface = input.previous && !partialBakes.has(targetInput) ? targetInput.current : targetInput.previous;\n          if (targetInput === target) {\n            surface = spec.type === "mesh" ? partialBakes.has(targetInput) ? void 0 : targetInput.current : targetInput.previous;\n          }\n        } else if (targetInput === target) surface = void 0;\n        const texture = targetInput ? surface?.texture : input.kind === "texture" ? ctx.textures.get(input.name) : input.kind === "sim" ? ctx.sim?.outputTexture(input.name) : null;\n        gl.activeTexture(gl.TEXTURE0 + input.unit);\n        gl.bindTexture(gl.TEXTURE_2D, texture ?? null);\n        gl.uniform1i(input.location, input.unit);\n      }\n      gl.activeTexture(gl.TEXTURE0);\n      gl.bindVertexArray(options.mesh?.vao ?? null);\n    }\n    function issueDraw() {\n      const mesh2 = options.mesh;\n      if (spec.type === "mesh" && mesh2) {\n        if (mesh2.indexType === null) gl.drawArraysInstanced(mesh2.mode, 0, mesh2.count, mesh2.instances);\n        else gl.drawElementsInstanced(mesh2.mode, mesh2.count, mesh2.indexType, 0, mesh2.instances);\n      } else gl.drawArrays(gl.TRIANGLES, 0, 3);\n      result.drawCalls++;\n    }\n    const skyState = {};\n    return {\n      spec,\n      lifecycle,\n      inputSignature,\n      execute(ctx) {\n        result.drawCalls = 0;\n        result.complete = true;\n        if (spec.type === "sim") return result;\n        if (spec.type === "ws-sky") {\n          ctx.data.sky = ctx.sky?.binding() ?? null;\n          if (spec.draw && ctx.sky && ctx.view) {\n            bindTarget(ctx);\n            state(skyState);\n            ctx.sky.drawBackdrop(ctx.view);\n            result.drawCalls = 1;\n          }\n          return result;\n        }\n        if (spec.type === "ws-precip") {\n          if (!ctx.sky || !ctx.view) return result;\n          for (let i = 0; i < 3; i++) {\n            if (cameraExpressions[i]) camera[i] = bank.evaluate(cameraExpressions[i]);\n            if (lensExpressions[i]) lens[i] = bank.evaluate(lensExpressions[i]);\n          }\n          bindTarget(ctx);\n          state(skyState);\n          if (ctx.sky.drawPrecipitation(ctx.view, precipOptions)) result.drawCalls = 1;\n          return result;\n        }\n        const target = bindTarget(ctx);\n        if (spec.type === "tiled") partialBakes.add(target);\n        if (spec.type !== "tiled" || tile === 0) clear();\n        state(draw);\n        bindProgram(ctx, target);\n        if (spec.type === "tiled") {\n          const start = ctx.now(), columns = spec.tiles[0], rows = spec.tiles[1], count = columns * rows;\n          if (tile === 0) bakingMatrix.set(ctx.data.camera.uViewProj);\n          if (tiledLocation !== null) gl.uniformMatrix4fv(tiledLocation, false, previousMatrix);\n          gl.enable(gl.SCISSOR_TEST);\n          const width = target.current.width, height = target.current.height;\n          do {\n            const x = tile % columns, y = Math.floor(tile / columns);\n            const left = Math.floor(x * width / columns), bottom = Math.floor(y * height / rows);\n            gl.scissor(\n              left,\n              bottom,\n              Math.floor((x + 1) * width / columns) - left,\n              Math.floor((y + 1) * height / rows) - bottom\n            );\n            issueDraw();\n            tile++;\n          } while (tile < count && ctx.now() - start < (spec.budgetMs ?? 2));\n          gl.disable(gl.SCISSOR_TEST);\n          result.complete = tile === count;\n          if (result.complete) {\n            partialBakes.delete(target);\n            target.swap();\n            previousMatrix.set(bakingMatrix);\n            tile = 0;\n          }\n        } else {\n          issueDraw();\n          if (spec.type !== "mesh") target?.swap();\n        }\n        return result;\n      },\n      reset() {\n        tile = 0;\n        identity(previousMatrix);\n        bakingMatrix.fill(0);\n        result.drawCalls = 0;\n        result.complete = true;\n        lifecycle.invalidate();\n      },\n      snapshotState() {\n        return { tile, previousMatrix: previousMatrix.slice(), bakingMatrix: bakingMatrix.slice() };\n      },\n      restoreState(state2) {\n        tile = state2.tile;\n        previousMatrix.set(state2.previousMatrix);\n        bakingMatrix.set(state2.bakingMatrix);\n      }\n    };\n  }\n\n  // src/shader-pack/manifest-types.ts\n  var SHADER_PACK_SCHEMA = "ws-shader-pack/v1";\n  var PACK_ID_PATTERN = /^[a-z][a-z0-9-]{0,47}$/;\n  var RESERVED_PACK_IDS = ["auto", "off", "default"];\n  var PASS_ID_PATTERN = /^[a-z][a-zA-Z0-9_]{0,31}$/;\n  var NAME_PATTERN = /^[a-zA-Z][a-zA-Z0-9_]{0,31}$/;\n  var FILE_NAME_PATTERN = /^[a-zA-Z0-9][a-zA-Z0-9_-]*(\\.[a-zA-Z0-9_-]+)*$/;\n  var MAX_FILE_NAME_LENGTH = 64;\n  var PACK_LIMITS = {\n    maxFiles: 64,\n    maxManifestBytes: 64 * 1024,\n    maxGlslBytes: 64 * 1024,\n    maxJsonDataBytes: 256 * 1024,\n    maxImageBytes: 1024 * 1024,\n    maxPackBytes: 4 * 1024 * 1024,\n    maxInstalledPacks: 32,\n    maxDevFolders: 8,\n    maxPasses: 8,\n    // Declared targets (pingPong counts 2) plus sim-owned targets.\n    maxPersistentTargets: 4,\n    maxSignals: 32,\n    maxParams: 32,\n    maxTextures: 8,\n    maxExprLength: 256,\n    maxKnots: 16,\n    maxFixedTargetSize: 4096,\n    maxMeshVertices: 65536,\n    maxMeshInstances: 16384\n  };\n  var ENGINE_IDENTIFIERS = [\n    "time",\n    "dt",\n    "frame",\n    "timeOfDay",\n    "season",\n    "uAltitude",\n    "uAltitudeVel",\n    "scrollProgress",\n    "scrollScreens",\n    "scrollVelocity",\n    "scrollOffsetPx",\n    "quality",\n    // 0 low, 1 balanced, 2 high (adaptive governor)\n    "skyBusy",\n    // sky core animating or rebaking\n    "precipActive",\n    // ws-precip slot has live particles\n    "reducedMotion",\n    "dragging",\n    "rain",\n    "snow",\n    "wetness",\n    "lightning",\n    "cloudCover",\n    "fog",\n    "visibility",\n    "night",\n    "width",\n    "height"\n    // backing-store pixels of the slot\n  ];\n  var SIM_PRESETS = {\n    "lens-water-v3": {\n      signals: ["breachActive", "lensWet", "emergeEnergy", "plungeEnergy", "camTilt"],\n      outputs: ["field", "trail"],\n      uniforms: ["uBreach", "uBreachT", "uWater", "uWaterTex"],\n      persistentTargets: 2\n    }\n  };\n\n  // src/shader-pack/glsl-include.ts\n  function resolveShader(entryFile, files, options = {}) {\n    const source = ["#version 300 es"];\n    const lineMap = [void 0, { file: "<ws/version>", line: 1 }];\n    const seen = /* @__PURE__ */ new Set();\n    let engineInclude = options.program?.engineInclude ?? null;\n    let usedEngine = null;\n    let mode = "terrestrial";\n    let stageExpanded = false;\n    let stageCompat = null;\n    const stage = options.stage ?? "fragment";\n    const emit = (text, file, line) => {\n      source.push(text);\n      lineMap.push({ file, line });\n    };\n    const fail = (file, line, message) => ({ file, line, message });\n    function expand(file, chain) {\n      if (!Object.hasOwn(files, file)) return fail(file, 1, "Shader file is missing: " + file);\n      seen.add(file);\n      let blockComment = false;\n      const lines = files[file].replace(/\\r\\n?/g, "\\n").split("\\n");\n      for (let i = 0; i < lines.length; i++) {\n        const raw = lines[i];\n        let directive = "";\n        for (let j = 0; j < raw.length; j++) {\n          if (blockComment) {\n            if (raw.slice(j, j + 2) === "*/") {\n              blockComment = false;\n              directive += " ";\n              j++;\n            }\n          } else if (raw.slice(j, j + 2) === "//") break;\n          else if (raw.slice(j, j + 2) === "/*") {\n            blockComment = true;\n            directive += " ";\n            j++;\n          } else directive += raw[j];\n        }\n        const line = i + 1;\n        if (/^\\s*#\\s*version\\b/.test(directive)) return fail(file, line, "Pack GLSL must not declare #version");\n        if (/^\\s*#\\s*pragma\\s+ws\\b/.test(directive)) {\n          const selector = /^\\s*#\\s*pragma\\s+ws\\s+stage_compat\\((common|terrestrial)\\)\\s*$/.exec(directive);\n          if (!selector) return fail(file, line, "Unknown ws pragma");\n          if (stageExpanded) return fail(file, line, "stage_compat selector must precede its include");\n          mode = selector[1];\n          emit("", file, line);\n          continue;\n        }\n        if (!/^\\s*#\\s*include\\b/.test(directive)) {\n          emit(directive, file, line);\n          continue;\n        }\n        const include = /^\\s*#\\s*include\\s+(?:<([^>]+)>|"([^"]+)")\\s*$/.exec(directive);\n        if (!include) return fail(file, line, "Malformed #include");\n        if (include[1]) {\n          const name = include[1];\n          if (name !== "ws/env.glsl" && name !== "ws/stage-compat.glsl") return fail(file, line, "Unknown engine include: <" + name + ">");\n          if (engineInclude && engineInclude !== name) return fail(file, line, "Engine includes <ws/env.glsl> and <ws/stage-compat.glsl> are mutually exclusive");\n          engineInclude = name;\n          usedEngine = name;\n          if (seen.has(name)) {\n            emit("", file, line);\n            continue;\n          }\n          seen.add(name);\n          if (name === "ws/stage-compat.glsl") {\n            stageExpanded = true;\n            stageCompat = stage === "vertex" ? "common" : mode;\n          }\n          const text = name === "ws/env.glsl" ? envGlsl(options, stage) : stageCompatGlsl(options, stage, mode);\n          const expanded = text.split("\\n");\n          for (let n = 0; n < expanded.length; n++) emit(expanded[n], "<" + name + ">", n + 1);\n        } else {\n          const name = include[2];\n          if (!FILE_NAME_PATTERN.test(name) || !name.endsWith(".glsl")) return fail(file, line, "Invalid pack include file: " + name);\n          if (chain.includes(name)) return fail(file, line, "Include cycle: " + [...chain, name].join(" -> "));\n          if (seen.has(name)) {\n            emit("", file, line);\n            continue;\n          }\n          if (chain.length > 4) return fail(file, line, "Include depth exceeds 4: " + [...chain, name].join(" -> "));\n          if (!Object.hasOwn(files, name)) return fail(file, line, "Include file is missing: " + name);\n          const error2 = expand(name, [...chain, name]);\n          if (error2) return error2;\n        }\n      }\n      return null;\n    }\n    const error = expand(entryFile, [entryFile]);\n    if (error) return error;\n    if (options.program && engineInclude) options.program.engineInclude = engineInclude;\n    return { source: source.join("\\n"), lineMap, engineInclude: usedEngine, stageCompat };\n  }\n  function mapCompileLog(log, lineMap) {\n    return log.split("\\n").map((line) => {\n      const match = /^(\\s*(?:(?:ERROR|WARNING)\\s*:\\s*)?)\\d+\\s*:\\s*(\\d+)(?:\\(\\d+\\)|:\\d+(?=:))?\\s*:\\s*/i.exec(line) ?? /^(\\s*(?:(?:ERROR|WARNING)\\s*:\\s*)?)\\d+\\((\\d+)\\)\\s*:\\s*/i.exec(line);\n      if (!match) return line;\n      const location = lineMap[Number(match[2])];\n      return location ? location.file + ":" + location.line + ": " + line.slice(match[0].length) : line;\n    }).join("\\n");\n  }\n\n  // src/shader-pack/programs.ts\n  var DEFAULT_VERTEX = {\n    source: FS_QUAD_VERT,\n    engineInclude: null,\n    stageCompat: null,\n    lineMap: [void 0, ...FS_QUAD_VERT.split("\\n").map((_, i) => ({ file: "<ws/fullscreen>", line: i + 1 }))]\n  };\n  function diagnostic(shader, log) {\n    const mapped = mapCompileLog(log, shader.lineMap);\n    const first = mapped.split("\\n").find((line) => /:\\d+:/.test(line));\n    const match = first && /^(.*?):(\\d+):\\s*(.*)$/.exec(first);\n    const mappedLocation = match && shader.lineMap.some((loc) => loc?.file === match[1]);\n    const location = shader.lineMap.find((loc) => loc && !loc.file.startsWith("<"));\n    return {\n      file: mappedLocation ? match[1] : location?.file ?? "<ws/program>",\n      line: mappedLocation ? Number(match[2]) : location?.line ?? 1,\n      message: mapped\n    };\n  }\n  function compileRevision(gl, units, options = { parallel: null }) {\n    const table = /* @__PURE__ */ new Map();\n    const programs = [];\n    const shaders = [];\n    let status = "pending", transferred = false, cleaned = false;\n    function cleanup() {\n      if (cleaned || transferred) return;\n      for (const { program } of programs) gl.deleteProgram(program);\n      for (const { shader } of shaders) gl.deleteShader(shader);\n      table.clear();\n      cleaned = true;\n    }\n    function fail(error, code = "compile") {\n      status = { error, code };\n      cleanup();\n      return status;\n    }\n    try {\n      for (const unit of units) {\n        if (table.has(unit.key)) throw new Error("Duplicate program key: " + unit.key);\n        const program = gl.createProgram();\n        if (!program) throw new Error("Shader program allocation failed");\n        table.set(unit.key, program);\n        programs.push({ program, unit });\n        for (const [type, source] of [[gl.VERTEX_SHADER, unit.vert ?? DEFAULT_VERTEX], [gl.FRAGMENT_SHADER, unit.frag]]) {\n          const shader = gl.createShader(type);\n          if (!shader) throw new Error("Shader allocation failed");\n          shaders.push({ shader, source });\n          gl.shaderSource(shader, source.source);\n          gl.compileShader(shader);\n          gl.attachShader(program, shader);\n        }\n        gl.linkProgram(program);\n      }\n    } catch (error) {\n      fail({ file: "<ws/program>", line: 1, message: String(error) });\n    }\n    return {\n      poll() {\n        if (status !== "pending") return status;\n        if (gl.isContextLost()) return fail({ file: "<ws/program>", line: 1, message: "WebGL context lost during compilation" }, "context");\n        if (options.parallel) {\n          const complete = programs.map(({ program }) => gl.getProgramParameter(program, options.parallel.COMPLETION_STATUS_KHR));\n          if (complete.some((value) => !value)) return "pending";\n        }\n        for (const { shader, source } of shaders) {\n          if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {\n            return fail(diagnostic(source, gl.getShaderInfoLog(shader) || "Shader compilation failed"));\n          }\n        }\n        for (const { program, unit } of programs) {\n          if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {\n            return fail(diagnostic(unit.frag, gl.getProgramInfoLog(program) || "Program link failed"), "link");\n          }\n        }\n        status = "ready";\n        return status;\n      },\n      commit() {\n        if (status !== "ready" || cleaned || transferred) throw new Error("Revision is not ready to commit");\n        for (const { shader } of shaders) gl.deleteShader(shader);\n        transferred = true;\n        return table;\n      },\n      abort() {\n        if (transferred || cleaned) return;\n        fail({ file: "<ws/program>", line: 1, message: "Revision compilation aborted" });\n      }\n    };\n  }\n\n  // src/shader-pack/sim/lens-water-sim.ts\n  var SIM_STEP = 0.016;\n  var KS = 1.4;\n  var ISO = (() => {\n    const d = 1 / KS;\n    return (1 - d) ** 3 * (1 + 3 * d);\n  })();\n  var R_NORM = 0.04;\n  var FILM_END = 0.7;\n  var TRAIL_T = 3.2;\n  var HAZE_T = 3.4;\n  var DRY_T = [3, 4.6];\n  var TIME_NORM = 10;\n  var MAX_DROPS = 340;\n  var MAX_KERNELS = MAX_DROPS * 6;\n  var MAX_SEGS = 4e4;\n  var HARD_END = 7;\n  var GRAV = 0.95;\n  var PIN = 12e-5 * GRAV;\n  var KINETIC = 0.58;\n  var VISC = 0.032;\n  var LATERAL = 0.022;\n  var EVAP = 3e-3;\n  var WET_CELL = 0.012;\n  var ss = (a, b, x) => {\n    const t = Math.min(1, Math.max(0, (x - a) / (b - a)));\n    return t * t * (3 - 2 * t);\n  };\n  function mulberry322(a) {\n    const rng = { state: a, next: () => {\n      a = rng.state;\n      a = a + 1831565813 | 0;\n      let t = Math.imul(a ^ a >>> 15, 1 | a);\n      t = t + Math.imul(t ^ t >>> 7, 61 | t) ^ t;\n      rng.state = a;\n      return ((t ^ t >>> 14) >>> 0) / 4294967296;\n    } };\n    return rng;\n  }\n  function makeFriction(seed) {\n    const h = (ix, iy, o) => {\n      let n = Math.imul(ix + o * 131, 374761393) ^ Math.imul(iy - o * 71, 668265263) ^ Math.imul(seed(), 2246822519);\n      n = Math.imul(n ^ n >>> 13, 1274126177);\n      return ((n ^ n >>> 16) >>> 0) / 4294967296;\n    };\n    const fade = (t) => t * t * t * (t * (t * 6 - 15) + 10);\n    const vn = (x, y, o) => {\n      const ix = Math.floor(x), iy = Math.floor(y), fx = fade(x - ix), fy = fade(y - iy);\n      const a = h(ix, iy, o), b = h(ix + 1, iy, o), c = h(ix, iy + 1, o), d = h(ix + 1, iy + 1, o);\n      return a + (b - a) * fx + (c - a) * fy + (a - b - c + d) * fx * fy;\n    };\n    return (x, y) => 0.45 + 1.1 * (0.55 * vn(x * 7, y * 4.5, 1) + 0.3 * vn(x * 19, y * 15, 2) + 0.15 * vn(x * 53, y * 47, 3));\n  }\n  function createLensWaterSim() {\n    const N = MAX_DROPS;\n    const x = new Float32Array(N), y = new Float32Array(N), vx = new Float32Array(N), vy = new Float32Array(N);\n    const r = new Float32Array(N), wob = new Float32Array(N), ph = new Float32Array(N), shed = new Float32Array(N);\n    const sx = new Float32Array(N), sy = new Float32Array(N), sh = new Float32Array(N);\n    const state = new Uint8Array(N);\n    const moving = new Uint8Array(N);\n    const segs = new Float32Array(MAX_SEGS * 8);\n    const S = { t: 0, acc: 0, aspect: 1.6, seed: 0, live: false, segCount: 0, lastSeg: -1e9, alive: 0, rng: Math.random, friction: (_x, _y) => 1, wet: new Float32Array(0), ww: 0, wh: 0, key: "" };\n    const rng = mulberry322(0);\n    S.rng = rng.next;\n    S.friction = makeFriction(() => S.seed | 0);\n    const used = new Uint8Array(1024), keys2 = new Float64Array(1024);\n    const heads = new Int32Array(1024), tails = new Int32Array(1024), next = new Int32Array(N);\n    function bucketSlot(key) {\n      let slot = Math.imul(key | 0, 2654435761) >>> 22;\n      while (used[slot] && keys2[slot] !== key) slot = slot + 1 & 1023;\n      return slot;\n    }\n    let spareWet = new Float32Array(0);\n    function prepare(aspect) {\n      const size = (Math.ceil(Math.max(0.2, aspect) / WET_CELL) + 1) * (Math.ceil(1 / WET_CELL) + 1);\n      if (S.wet.length !== size && spareWet.length !== size) spareWet = new Float32Array(size);\n    }\n    function alloc() {\n      for (let i = 0; i < N; i++) if (state[i] === 0) return i;\n      return -1;\n    }\n    function add(px, py, pr, st) {\n      const i = alloc();\n      if (i < 0) return -1;\n      x[i] = px;\n      y[i] = py;\n      vx[i] = vy[i] = 0;\n      r[i] = pr;\n      wob[i] = 0;\n      ph[i] = S.rng() * 6.283;\n      shed[i] = 0;\n      sh[i] = S.rng();\n      sx[i] = px;\n      sy[i] = py;\n      state[i] = st;\n      moving[i] = 0;\n      return i;\n    }\n    function seg(x0, y0, x1, y1, rad) {\n      if (S.segCount >= MAX_SEGS) return;\n      const o = S.segCount++ * 8;\n      segs[o] = x0;\n      segs[o + 1] = y0;\n      segs[o + 2] = x1;\n      segs[o + 3] = y1;\n      segs[o + 4] = rad * 1.05;\n      segs[o + 5] = rad * 0.42;\n      segs[o + 6] = (S.t + 0.05) / TIME_NORM;\n      segs[o + 7] = 0.9 / TIME_NORM;\n      S.lastSeg = S.t;\n    }\n    function flushSeg(i) {\n      const d = Math.hypot(x[i] - sx[i], y[i] - sy[i]);\n      if (d > 1e-4) seg(sx[i], sy[i], x[i], y[i], r[i]);\n      sx[i] = x[i];\n      sy[i] = y[i];\n    }\n    function kill(i) {\n      if (moving[i]) flushSeg(i);\n      state[i] = 0;\n      moving[i] = 0;\n    }\n    function clear() {\n      state.fill(0);\n      moving.fill(0);\n      S.live = false;\n      S.t = 0;\n      S.acc = 0;\n      S.segCount = 0;\n      S.lastSeg = -1e9;\n      S.alive = 0;\n      S.key = "";\n    }\n    function reset(seed, aspect, amp = 1) {\n      clear();\n      S.seed = Math.floor((Number(seed) || 0) * 4294967296) >>> 0;\n      rng.state = S.seed ^ 2654435769;\n      S.aspect = Math.max(0.2, aspect);\n      S.ww = Math.ceil(S.aspect / WET_CELL) + 1;\n      S.wh = Math.ceil(1 / WET_CELL) + 1;\n      if (S.wet.length !== S.ww * S.wh) {\n        const old = S.wet;\n        S.wet = spareWet.length === S.ww * S.wh ? spareWet : new Float32Array(S.ww * S.wh);\n        spareWet = old;\n      }\n      S.wet.fill(-1e9);\n      S.live = true;\n      const count = Math.round(Math.min(200, Math.max(44, 98 * S.aspect)) * (0.7 + 0.3 * Math.min(1, amp)));\n      const rMin = 28e-4, rMax = 0.031, a = 1 / rMin, b = 1 / rMax;\n      for (let k = 0; k < count; k++) {\n        const u = S.rng();\n        const pr = 1 / (a - u * (a - b));\n        let px = S.rng() * S.aspect, py = 0.03 + 0.99 * S.rng();\n        if (pr < 45e-4 && S.rng() < 0.35) px = S.rng() < 0.5 ? S.rng() * 0.12 : S.aspect - S.rng() * 0.12;\n        if (pr > 0.014) py = 0.25 + 0.8 * Math.sqrt(S.rng());\n        add(px, py, pr, 1);\n      }\n    }\n    const wetIdx = (px, py) => {\n      const cx = Math.floor(px / WET_CELL), cy = Math.floor(py / WET_CELL);\n      return cx < 0 || cy < 0 || cx >= S.ww || cy >= S.wh ? -1 : cy * S.ww + cx;\n    };\n    const filmFront = (t) => 1.06 - Math.pow(t, 1.2) * 1.3;\n    function substep(lineY) {\n      const h = SIM_STEP;\n      S.t += h;\n      const t = S.t, A = S.aspect, fr = S.friction;\n      let alive = 0;\n      for (let i = 0; i < N; i++) {\n        if (state[i] === 1) {\n          if (y[i] < lineY + 0.025) continue;\n          state[i] = 2;\n          sx[i] = x[i];\n          sy[i] = y[i];\n        }\n        if (state[i] !== 2) continue;\n        r[i] -= EVAP * (0.2 + (t / 3) ** 4) * h;\n        if (r[i] < 16e-4 || y[i] < lineY - 0.04 || t > HARD_END) {\n          kill(i);\n          continue;\n        }\n        const ri = r[i], ri2 = ri * ri;\n        wob[i] *= Math.exp(-h / 0.32);\n        ph[i] += h * 6.283 * (9 + 4e-3 / ri);\n        const f = fr(x[i], y[i]);\n        const e = 4e-3;\n        const gx = (fr(x[i] + e, y[i]) - fr(x[i] - e, y[i])) / (2 * e);\n        const wi = wetIdx(x[i], y[i]);\n        const wetLube = wi < 0 ? 0 : Math.exp(-(t - S.wet[wi]) / 1.4);\n        const filmLube = t < FILM_END && y[i] < filmFront(t) ? 1 - ss(0, FILM_END, t) : 0;\n        const pinS = PIN * f * (1 - 0.45 * wetLube) * (1 - 0.6 * filmLube) * (1 - 0.75 * Math.min(1, wob[i])) / ri2;\n        const dx = -LATERAL * gx * GRAV * Math.min(1, 0.012 / ri), dy = -GRAV;\n        const drive = Math.hypot(dx, dy);\n        const sp = Math.hypot(vx[i], vy[i]);\n        if (!moving[i]) {\n          if (drive <= pinS) continue;\n          moving[i] = 1;\n          sx[i] = x[i];\n          sy[i] = y[i];\n          shed[i] = 0;\n        }\n        const ux = sp > 1e-5 ? vx[i] / sp : 0, uy = sp > 1e-5 ? vy[i] / sp : -1;\n        const fk = pinS * KINETIC;\n        vx[i] += (dx - ux * fk - vx[i] * VISC / ri) * h;\n        vy[i] += (dy - uy * fk - vy[i] * VISC / ri) * h;\n        const sp2 = Math.hypot(vx[i], vy[i]);\n        if (sp2 < 0.012 && drive < pinS * 0.98) {\n          vx[i] = vy[i] = 0;\n          flushSeg(i);\n          moving[i] = 0;\n          continue;\n        }\n        x[i] += vx[i] * h;\n        y[i] += vy[i] * h;\n        if (wi >= 0) S.wet[wi] = t;\n        shed[i] += sp2 * h;\n        if (sp2 > 0.11 && ri > 75e-4 && shed[i] > ri * (3.2 + 2.8 * S.rng())) {\n          shed[i] = 0;\n          const rb = ri * (0.15 + 0.15 * S.rng());\n          const back = (ri + rb) * 1.05, lat = (S.rng() - 0.5) * ri * 0.8;\n          const j = add(x[i] - vx[i] / sp2 * back + -vy[i] / sp2 * lat, y[i] - vy[i] / sp2 * back + vx[i] / sp2 * lat, rb, 2);\n          if (j >= 0) r[i] = Math.cbrt(ri * ri * ri - rb * rb * rb);\n        }\n        if (Math.hypot(x[i] - sx[i], y[i] - sy[i]) > Math.max(0.35 * r[i], 3e-3)) flushSeg(i);\n        if (y[i] < -0.06 || x[i] < -0.06 || x[i] > A + 0.06) kill(i);\n      }\n      used.fill(0);\n      const cell = 0.07;\n      for (let i = 0; i < N; i++) {\n        if (state[i] !== 2) continue;\n        alive++;\n        const k = Math.floor(x[i] / cell) * 4096 + Math.floor(y[i] / cell);\n        const slot = bucketSlot(k);\n        next[i] = -1;\n        if (used[slot]) next[tails[slot]] = i;\n        else {\n          used[slot] = 1;\n          keys2[slot] = k;\n          heads[slot] = i;\n        }\n        tails[slot] = i;\n      }\n      for (let i = 0; i < N; i++) {\n        if (state[i] !== 2) continue;\n        const cx = Math.floor(x[i] / cell), cy = Math.floor(y[i] / cell);\n        for (let ox = -1; ox <= 1 && state[i] === 2; ox++) for (let oy = -1; oy <= 1 && state[i] === 2; oy++) {\n          const slot = bucketSlot((cx + ox) * 4096 + cy + oy);\n          if (!used[slot]) continue;\n          for (let j = heads[slot]; j >= 0; j = next[j]) {\n            if (j === i || state[j] !== 2) continue;\n            const d = Math.hypot(x[j] - x[i], y[j] - y[i]);\n            if (d >= (r[i] + r[j]) * 0.88) continue;\n            const p = r[i] >= r[j] ? i : j, q = p === i ? j : i;\n            const mp = r[p] ** 3, mq = r[q] ** 3, m = mp + mq;\n            if (moving[p]) flushSeg(p);\n            x[p] = (x[p] * mp + x[q] * mq) / m;\n            y[p] = (y[p] * mp + y[q] * mq) / m;\n            vx[p] = (vx[p] * mp + vx[q] * mq) / m;\n            vy[p] = (vy[p] * mp + vy[q] * mq) / m;\n            r[p] = Math.cbrt(m);\n            wob[p] = Math.min(1.2, wob[p] + 0.45 + 0.9 * mq / mp);\n            sx[p] = x[p];\n            sy[p] = y[p];\n            kill(q);\n            alive--;\n            if (p !== i) break;\n          }\n        }\n      }\n      S.alive = alive;\n    }\n    function hasPending() {\n      for (let i = 0; i < N; i++) if (state[i] === 1) return true;\n      return false;\n    }\n    function isWet() {\n      if (!S.live) return false;\n      const t = S.t;\n      if (t > HARD_END) return false;\n      return S.alive > 0 || t < DRY_T[1] && t - S.lastSeg < TRAIL_T || t < Math.max(FILM_END, HAZE_T) || t < 1.5 && hasPending();\n    }\n    let kernelCount = 0;\n    let kernelOut = new Float32Array(0);\n    const put = (px, py, pr, amp) => {\n      if (kernelCount >= MAX_KERNELS) return;\n      const o = kernelCount++ * 6;\n      kernelOut[o] = px;\n      kernelOut[o + 1] = py;\n      kernelOut[o + 2] = pr * KS;\n      kernelOut[o + 3] = amp;\n      kernelOut[o + 4] = pr / R_NORM;\n      kernelOut[o + 5] = 0;\n    };\n    return {\n      reset,\n      clear,\n      isWet,\n      prepare,\n      snapshot() {\n        return {\n          arrays: [x, y, vx, vy, r, wob, ph, shed, sx, sy, sh].map((a) => a.slice()),\n          state: state.slice(),\n          moving: moving.slice(),\n          segments: segs.slice(0, S.segCount * 8),\n          wet: S.wet.slice(),\n          scalar: {\n            t: S.t,\n            acc: S.acc,\n            aspect: S.aspect,\n            seed: S.seed,\n            live: S.live,\n            segCount: S.segCount,\n            lastSeg: S.lastSeg,\n            alive: S.alive,\n            ww: S.ww,\n            wh: S.wh,\n            key: S.key\n          },\n          rng: rng.state\n        };\n      },\n      restore(saved) {\n        [x, y, vx, vy, r, wob, ph, shed, sx, sy, sh].forEach((a, i) => a.set(saved.arrays[i]));\n        state.set(saved.state);\n        moving.set(saved.moving);\n        segs.set(saved.segments);\n        S.wet = saved.wet.slice();\n        Object.assign(S, saved.scalar);\n        rng.state = saved.rng;\n      },\n      get time() {\n        return S.t;\n      },\n      get alive() {\n        return S.alive;\n      },\n      get aspect() {\n        return S.aspect;\n      },\n      get seedUnit() {\n        return S.seed / 4294967296;\n      },\n      get key() {\n        return S.key;\n      },\n      set key(v) {\n        S.key = v;\n      },\n      // Advance by dt seconds in fixed SIM_STEP substeps; lineY = waterline (G).\n      step(dt, lineY) {\n        if (!S.live) return;\n        S.acc += Math.min(0.25, Math.max(0, dt));\n        while (S.acc >= SIM_STEP) {\n          S.acc -= SIM_STEP;\n          substep(lineY);\n        }\n        if (!isWet()) clear();\n      },\n      // Deterministic replay from the crossing to `age` (headless poses).\n      advanceTo(age, seed, aspect, lineY, amp = 1) {\n        reset(seed, aspect, amp);\n        const n = Math.round(Math.max(0, age) / SIM_STEP);\n        for (let k = 0; k < n; k++) substep(lineY);\n        if (!isWet()) {\n          clear();\n          return;\n        }\n      },\n      // Metaball kernels: [x, y, support, amp] + [thickness radius / R_NORM, 0].\n      // Real contact lines are never circles: drops above ~7 px carry two\n      // off-centre lobes (fixed per drop, from the pinning history), moving\n      // drops trail 2-4 closely spaced, slowly shrinking kernels along -v with a\n      // slight per-drop curl (an egg-shaped slug, rounded tail, no tip), and\n      // merged blobs wobble between round and elongated.\n      kernels(out) {\n        kernelCount = 0;\n        kernelOut = out;\n        for (let i = 0; i < N; i++) {\n          if (state[i] !== 2) continue;\n          const ri = r[i], sp = moving[i] ? Math.hypot(vx[i], vy[i]) : 0, q = sh[i];\n          const ux = sp > 1e-4 ? vx[i] / sp : 0, uy = sp > 1e-4 ? vy[i] / sp : -1;\n          const w = Math.min(1, wob[i]) * Math.sin(ph[i]);\n          const el = ri * 0.3 * w;\n          const big = ri > 7e-3;\n          put(x[i] + ux * el * 0.5, y[i] + uy * el * 0.5, ri * (big ? 0.9 : 1) * (1 - 0.05 * w), 1);\n          if (Math.abs(el) > ri * 0.04) put(x[i] - ux * el * 0.5, y[i] - uy * el * 0.5, ri * 0.84, 0.8);\n          if (big) {\n            for (let k = 0; k < 2; k++) {\n              const a = q * 6.283 + k * (2 + q) + (sp > 0 ? 0.6 * Math.sin(S.t * 1.7 + q * 9) : 0);\n              const d = ri * (0.26 + 0.12 * (q * (k + 3) * 7.13 % 1));\n              put(x[i] + Math.cos(a) * d, y[i] + Math.sin(a) * d, ri * (0.62 + 0.1 * k), 0.85);\n            }\n          }\n          if (sp > 0.03 && ri > 4e-3) {\n            const k = Math.min(1, sp / 0.55);\n            const gap = ri * (0.2 + 0.2 * k);\n            const tails2 = sp > 0.22 ? 4 : sp > 0.08 ? 3 : 2;\n            const curl = (q - 0.5) * 0.22 * ri;\n            for (let s = 1; s <= tails2; s++) {\n              const lat = curl * s * s * 0.5;\n              put(x[i] - ux * gap * s - uy * lat, y[i] - uy * gap * s + ux * lat, ri * (0.95 - 0.07 * s), 0.95 - 0.05 * s);\n            }\n          }\n        }\n        return kernelCount;\n      },\n      segments: segs,\n      get segCount() {\n        return S.segCount;\n      },\n      stats() {\n        let moving_ = 0, pending = 0, big = 0;\n        for (let i = 0; i < N; i++) {\n          if (state[i] === 2 && moving[i]) moving_++;\n          if (state[i] === 1) pending++;\n          if (state[i] === 2 && r[i] > 0.011) big++;\n        }\n        return { t: +S.t.toFixed(3), alive: S.alive, moving: moving_, pending, big, segs: S.segCount, wet: isWet() };\n      }\n    };\n  }\n\n  // src/shader-pack/sim/lens-water-gl.ts\n  var FIELD8_SCALE = 0.25;\n  var FIELD_MAX = 512;\n  var SPLAT_VERT = `#version 300 es\nlayout(location = 0) in vec4 aK;   // x, y (glass G), support radius (G), amplitude\nlayout(location = 1) in vec2 aR;   // x: drop radius / R_NORM\nuniform float uAspect;\nuniform vec2 uMinR;                // 2.2 field texels in G (micro-beads stay smooth domes)\nout vec2 vQ;\nout vec3 vA;\nvoid main(){\n  vec2 c = vec2(float(gl_VertexID & 1), float(gl_VertexID >> 1)) * 2.0 - 1.0;\n  float R = max(aK.z, uMinR.x);\n  vQ = c;\n  vA = vec3(aK.w * (aK.z * aK.z) / (R * R), aR.x, 0.0);   // widened specks keep their volume\n  vec2 G = aK.xy + c * R;\n  gl_Position = vec4(G.x / uAspect * 2.0 - 1.0, G.y * 2.0 - 1.0, 0.0, 1.0);\n}`;\n  var SPLAT_FRAG = `#version 300 es\nprecision highp float;\nin vec2 vQ;\nin vec3 vA;\nuniform float uScale;\nout vec4 o;\nvoid main(){\n  float d = length(vQ);\n  if (d >= 1.0) discard;\n  float e = 1.0 - d;\n  float w = e * e * e * (1.0 + 3.0 * d) * vA.x;      // Wendland C2, compact support\n  o = vec4(w, w * vA.y, 0.0, 0.0) * uScale;\n}`;\n  var QUAD_VERT = `#version 300 es\nvoid main(){ vec2 p = vec2(float((gl_VertexID << 1) & 2), float(gl_VertexID & 2)); gl_Position = vec4(p * 2.0 - 1.0, 0.0, 1.0); }`;\n  var FILM_FRAG = `#version 300 es\nprecision highp float;\nuniform vec2 uFieldRes;\nuniform float uAspect;\nuniform vec4 uFilm;   // x: t s, y: seed, z: waterline (G), w: scale\nout vec4 o;\nfloat h21(vec2 p){ p = fract(p * vec2(234.34, 435.345)); p += dot(p, p + 34.23); return fract(p.x * p.y); }\nfloat vn(vec2 p){ vec2 i = floor(p), f = fract(p), u = f * f * (3.0 - 2.0 * f);\n  return mix(mix(h21(i), h21(i + vec2(1, 0)), u.x), mix(h21(i + vec2(0, 1)), h21(i + vec2(1, 1)), u.x), u.y); }\nfloat fbm(vec2 p){ return 0.5 * vn(p) + 0.3 * vn(p * 2.03 + 3.1) + 0.2 * vn(p * 4.11 + 7.7); }\nvoid main(){\n  vec2 G = gl_FragCoord.xy / uFieldRes * vec2(uAspect, 1.0);\n  float t = uFilm.x, sd = uFilm.y * 37.0;\n  float fing = 0.6 * vn(vec2(G.x * 9.0, sd)) + 0.4 * vn(vec2(G.x * 23.0, sd + 3.0));\n  float front = 1.06 - pow(t, 1.2) * 1.3 - 0.13 * pow(fing, 2.2) * min(t * 3.0, 1.0)\n              + 0.012 * (vn(vec2(G.x * 57.0, sd + 9.0)) - 0.5);\n  float below = front - G.y;\n  float inSheet = smoothstep(0.0, 0.02, below) * smoothstep(uFilm.z - 0.01, uFilm.z + 0.02, G.y);\n  if (inSheet <= 0.0) { o = vec4(0.0); return; }\n  vec2 fp = vec2(G.x * 6.5, G.y * 3.2 + t * 2.4);\n  vec2 wq = vec2(fbm(fp + sd), fbm(fp.yx + sd + 5.0)) - 0.5;\n  float n = fbm(fp + wq * 1.4 + sd * 0.5);\n  float n2 = vn(G * vec2(29.0, 17.0) + vec2(0.0, t * 5.0) + sd);\n  float level = 0.40 * (1.0 - smoothstep(0.0, 0.62, t)) * (0.8 + 0.4 * smoothstep(1.0, 0.0, G.y));\n  float ridge = exp(-pow(below / 0.022 - 1.0, 2.0)) * 0.30 * (1.0 - smoothstep(0.25, ${FILM_END.toFixed(2)}, t)) * fing;\n  float F = (level * (0.35 + 1.05 * n + 0.25 * n2) + ridge) * inSheet;\n  float rad = mix(0.008, 0.016, smoothstep(0.0, 0.3, ridge));   // film thickness weight (x R_NORM)\n  o = vec4(F, F * rad / 0.04, 0.0, 0.0) * uFilm.w;\n}`;\n  var TRAIL_VERT = `#version 300 es\nlayout(location = 0) in vec4 aS;   // x0, y0, x1, y1 (G)\nlayout(location = 1) in vec4 aP;   // wipe radius, sheen radius, stamp time (norm), edge age (norm)\nuniform float uAspect;\nuniform float uMinR;               // 2 field texels in G: no texel-square stamps\nout vec2 vG;\nflat out vec4 vS;\nflat out vec4 vP;\nvoid main(){\n  vec2 c = vec2(float(gl_VertexID & 1), float(gl_VertexID >> 1)) * 2.0 - 1.0;\n  vec2 a = aS.xy, b = aS.zw, d = b - a;\n  float l = length(d);\n  vec2 u = l > 1e-6 ? d / l : vec2(0.0, -1.0), v = vec2(-u.y, u.x);\n  vP = vec4(max(aP.x, uMinR), max(aP.y, uMinR * 0.5), aP.zw);\n  float R = vP.x * 1.05 + 0.002;\n  vG = (a + b) * 0.5 + u * c.x * (l * 0.5 + R) + v * c.y * R;\n  vS = aS;\n  gl_Position = vec4(vG.x / uAspect * 2.0 - 1.0, vG.y * 2.0 - 1.0, 0.0, 1.0);\n}`;\n  var TRAIL_FRAG = `#version 300 es\nprecision highp float;\nin vec2 vG;\nflat in vec4 vS;\nflat in vec4 vP;\nout vec4 o;\nvoid main(){\n  vec2 a = vS.xy, ba = vS.zw - vS.xy, pa = vG - a;\n  float k = clamp(dot(pa, ba) / max(dot(ba, ba), 1e-10), 0.0, 1.0);\n  float d = length(pa - ba * k);\n  if (d >= vP.x) discard;\n  float wipe = vP.z - vP.w * pow(d / vP.x, 2.0);\n  float sheen = d < vP.y ? vP.z - vP.w * 2.6 * pow(d / vP.y, 2.0) : 0.0;   // edge ~2.3 s "older": smooth film profile\n  o = vec4(max(wipe, 1e-3), max(sheen, 0.0), 0.0, 0.0);\n}`;\n  function build(gl, vs, fs) {\n    const p = gl.createProgram();\n    if (!p) throw new Error("lens water program allocation failed");\n    try {\n      for (const [type, src] of [[gl.VERTEX_SHADER, vs], [gl.FRAGMENT_SHADER, fs]]) {\n        const s = gl.createShader(type);\n        if (!s) throw new Error("lens water shader allocation failed");\n        try {\n          gl.shaderSource(s, src);\n          gl.compileShader(s);\n          if (!gl.getShaderParameter(s, gl.COMPILE_STATUS)) throw new Error(gl.getShaderInfoLog(s) ?? "lens water shader failed");\n          gl.attachShader(p, s);\n        } finally {\n          gl.deleteShader(s);\n        }\n      }\n      gl.linkProgram(p);\n      if (!gl.getProgramParameter(p, gl.LINK_STATUS)) throw new Error(gl.getProgramInfoLog(p) ?? "lens water link failed");\n      const u = {};\n      const n = gl.getProgramParameter(p, gl.ACTIVE_UNIFORMS);\n      for (let i = 0; i < n; i++) {\n        const name = gl.getActiveUniform(p, i).name;\n        u[name] = gl.getUniformLocation(p, name);\n      }\n      return { p, u };\n    } catch (error) {\n      gl.deleteProgram(p);\n      throw error;\n    }\n  }\n  function createLensWaterGL(gl) {\n    const floatOk = !!(gl.getExtension("EXT_color_buffer_float") || gl.getExtension("EXT_color_buffer_half_float"));\n    let half = floatOk;\n    const field2 = { tex: null, fbo: null }, trail = { tex: null, fbo: null };\n    let fw = 0, fh = 0, aspect = 1, drained = 0, lastW = 0, lastH = 0;\n    const textures2 = [null, null];\n    let progs = null;\n    const infoData = [1, 1, half ? 1 : FIELD8_SCALE, TIME_NORM];\n    const kernelData = new Float32Array(MAX_KERNELS * 6);\n    let kBuf = null, sBuf = null;\n    let kVao = null, sVao = null, quadVao = null;\n    function alloc(t) {\n      t.tex ??= gl.createTexture();\n      t.fbo ??= gl.createFramebuffer();\n      if (!t.tex || !t.fbo) throw new Error("Lens water target allocation failed");\n      gl.bindTexture(gl.TEXTURE_2D, t.tex);\n      if (half) gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA16F, fw, fh, 0, gl.RGBA, gl.HALF_FLOAT, null);\n      else gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, fw, fh, 0, gl.RGBA, gl.UNSIGNED_BYTE, null);\n      for (const [k, v] of [[gl.TEXTURE_MIN_FILTER, gl.LINEAR], [gl.TEXTURE_MAG_FILTER, gl.LINEAR], [gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE], [gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE]]) gl.texParameteri(gl.TEXTURE_2D, k, v);\n      gl.bindTexture(gl.TEXTURE_2D, null);\n      gl.bindFramebuffer(gl.FRAMEBUFFER, t.fbo);\n      gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, t.tex, 0);\n      const ok = gl.checkFramebufferStatus(gl.FRAMEBUFFER) === gl.FRAMEBUFFER_COMPLETE;\n      if (ok) {\n        gl.clearColor(0, 0, 0, 0);\n        gl.clear(gl.COLOR_BUFFER_BIT);\n      }\n      gl.bindFramebuffer(gl.FRAMEBUFFER, null);\n      return ok;\n    }\n    function ensure(w, h) {\n      lastW = w;\n      lastH = h;\n      const s = Math.min(0.5, FIELD_MAX / Math.max(w, h));\n      const nw = Math.max(8, Math.round(w * s)), nh = Math.max(8, Math.round(h * s));\n      aspect = w / h;\n      if (field2.tex && nw === fw && nh === fh) return false;\n      fw = nw;\n      fh = nh;\n      if (!(alloc(field2) && alloc(trail))) {\n        if (!half) throw new Error("Lens water targets incomplete");\n        half = false;\n        if (!(alloc(field2) && alloc(trail))) throw new Error("Lens water fallback targets incomplete");\n      }\n      infoData[0] = 1 / fw;\n      infoData[1] = 1 / fh;\n      infoData[2] = half ? 1 : FIELD8_SCALE;\n      drained = 0;\n      if (!progs) init();\n      return true;\n    }\n    function init() {\n      const made = [];\n      try {\n        const splat = build(gl, SPLAT_VERT, SPLAT_FRAG);\n        made.push(splat);\n        const film = build(gl, QUAD_VERT, FILM_FRAG);\n        made.push(film);\n        const trail2 = build(gl, TRAIL_VERT, TRAIL_FRAG);\n        made.push(trail2);\n        progs = { splat, film, trail: trail2 };\n      } catch (error) {\n        for (const p of made) gl.deleteProgram(p.p);\n        throw error;\n      }\n      kBuf = gl.createBuffer();\n      sBuf = gl.createBuffer();\n      kVao = gl.createVertexArray();\n      if (!kBuf || !sBuf || !kVao) throw new Error("Lens water buffer allocation failed");\n      gl.bindVertexArray(kVao);\n      gl.bindBuffer(gl.ARRAY_BUFFER, kBuf);\n      gl.bufferData(gl.ARRAY_BUFFER, kernelData.byteLength, gl.DYNAMIC_DRAW);\n      gl.enableVertexAttribArray(0);\n      gl.vertexAttribPointer(0, 4, gl.FLOAT, false, 24, 0);\n      gl.vertexAttribDivisor(0, 1);\n      gl.enableVertexAttribArray(1);\n      gl.vertexAttribPointer(1, 2, gl.FLOAT, false, 24, 16);\n      gl.vertexAttribDivisor(1, 1);\n      sVao = gl.createVertexArray();\n      if (!sVao) throw new Error("Lens water vertex array allocation failed");\n      gl.bindVertexArray(sVao);\n      gl.bindBuffer(gl.ARRAY_BUFFER, sBuf);\n      gl.bufferData(gl.ARRAY_BUFFER, MAX_SEGS * 8 * Float32Array.BYTES_PER_ELEMENT, gl.STREAM_DRAW);\n      gl.enableVertexAttribArray(0);\n      gl.vertexAttribPointer(0, 4, gl.FLOAT, false, 32, 0);\n      gl.vertexAttribDivisor(0, 1);\n      gl.enableVertexAttribArray(1);\n      gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 32, 16);\n      gl.vertexAttribDivisor(1, 1);\n      quadVao = gl.createVertexArray();\n      if (!quadVao) throw new Error("Lens water quad allocation failed");\n      gl.bindVertexArray(null);\n      gl.bindBuffer(gl.ARRAY_BUFFER, null);\n    }\n    return {\n      ensure,\n      get textures() {\n        textures2[0] = field2.tex;\n        textures2[1] = trail.tex;\n        return textures2;\n      },\n      // Lens-composite uniforms: [1/fw, 1/fh, decode scale, TIME_NORM].\n      info: () => infoData,\n      restampAll() {\n        drained = 0;\n      },\n      clearTrail() {\n        if (!trail.fbo) return;\n        gl.bindFramebuffer(gl.FRAMEBUFFER, trail.fbo);\n        gl.clearColor(0, 0, 0, 0);\n        gl.clear(gl.COLOR_BUFFER_BIT);\n        gl.bindFramebuffer(gl.FRAMEBUFFER, null);\n        drained = 0;\n      },\n      // Render both targets for the current sim state; lineY = waterline (G).\n      render(sim, lineY, counters) {\n        if (!progs) init();\n        const programs = progs;\n        const scale = half ? 1 : FIELD8_SCALE;\n        gl.disable(gl.DEPTH_TEST);\n        gl.disable(gl.SCISSOR_TEST);\n        gl.disable(gl.CULL_FACE);\n        gl.viewport(0, 0, fw, fh);\n        gl.enable(gl.BLEND);\n        gl.bindFramebuffer(gl.FRAMEBUFFER, field2.fbo);\n        gl.clearColor(0, 0, 0, 0);\n        gl.clear(gl.COLOR_BUFFER_BIT);\n        gl.blendEquation(gl.FUNC_ADD);\n        gl.blendFunc(gl.ONE, gl.ONE);\n        if (sim.time < FILM_END) {\n          const f = programs.film;\n          gl.useProgram(f.p);\n          gl.uniform2f(f.u.uFieldRes, fw, fh);\n          gl.uniform1f(f.u.uAspect, aspect);\n          gl.uniform4f(f.u.uFilm, sim.time, sim.seedUnit ?? 0, lineY, scale);\n          gl.bindVertexArray(quadVao);\n          gl.drawArrays(gl.TRIANGLES, 0, 3);\n          if (counters) counters.drawCalls++;\n        }\n        const n = sim.kernels(kernelData);\n        if (n) {\n          const s = programs.splat;\n          gl.useProgram(s.p);\n          gl.uniform1f(s.u.uAspect, aspect);\n          gl.uniform2f(s.u.uMinR, 2.2 / fh, 0);\n          gl.uniform1f(s.u.uScale, scale);\n          gl.bindBuffer(gl.ARRAY_BUFFER, kBuf);\n          gl.bufferSubData(gl.ARRAY_BUFFER, 0, kernelData, 0, n * 6);\n          if (counters) counters.waterUploads++;\n          gl.bindVertexArray(kVao);\n          gl.drawArraysInstanced(gl.TRIANGLE_STRIP, 0, 4, n);\n          if (counters) counters.drawCalls++;\n        }\n        const total = sim.segCount;\n        if (total < drained) drained = 0;\n        if (total > drained) {\n          const t = programs.trail;\n          gl.bindFramebuffer(gl.FRAMEBUFFER, trail.fbo);\n          if (drained === 0) {\n            gl.clearColor(0, 0, 0, 0);\n            gl.clear(gl.COLOR_BUFFER_BIT);\n          }\n          gl.blendEquation(gl.MAX);\n          gl.useProgram(t.p);\n          gl.uniform1f(t.u.uAspect, aspect);\n          gl.uniform1f(t.u.uMinR, 2 / fh);\n          gl.bindBuffer(gl.ARRAY_BUFFER, sBuf);\n          gl.bufferSubData(gl.ARRAY_BUFFER, 0, sim.segments, drained * 8, (total - drained) * 8);\n          if (counters) counters.waterUploads++;\n          gl.bindVertexArray(sVao);\n          gl.drawArraysInstanced(gl.TRIANGLE_STRIP, 0, 4, total - drained);\n          if (counters) counters.drawCalls++;\n          drained = total;\n        }\n        gl.blendEquation(gl.FUNC_ADD);\n        gl.disable(gl.BLEND);\n        gl.bindVertexArray(null);\n        gl.bindBuffer(gl.ARRAY_BUFFER, null);\n        gl.bindFramebuffer(gl.FRAMEBUFFER, null);\n      },\n      onContextLost() {\n        field2.tex = trail.tex = null;\n        field2.fbo = trail.fbo = null;\n        kBuf = sBuf = null;\n        kVao = sVao = quadVao = null;\n        progs = null;\n        fw = fh = drained = 0;\n      },\n      onContextRestored() {\n        half = !!(gl.getExtension("EXT_color_buffer_float") || gl.getExtension("EXT_color_buffer_half_float"));\n        if (lastW && lastH) ensure(lastW, lastH);\n      },\n      estimateBytes(w, h) {\n        return estimateLensWaterBytes(w, h, half ? "RGBA16F" : "RGBA8");\n      },\n      dispose() {\n        for (const t of [field2, trail]) {\n          if (t.fbo) gl.deleteFramebuffer(t.fbo);\n          if (t.tex) gl.deleteTexture(t.tex);\n          t.fbo = null;\n          t.tex = null;\n        }\n        if (progs) for (const k of Object.keys(progs)) gl.deleteProgram(progs[k].p);\n        for (const b of [kBuf, sBuf]) if (b) gl.deleteBuffer(b);\n        for (const v of [kVao, sVao, quadVao]) if (v) gl.deleteVertexArray(v);\n        progs = null;\n        fw = fh = 0;\n      }\n    };\n  }\n  function estimateLensWaterBytes(width, height, format = "RGBA16F") {\n    const scale = Math.min(0.5, FIELD_MAX / Math.max(width, height));\n    const w = Math.max(8, Math.round(width * scale)), h = Math.max(8, Math.round(height * scale));\n    return w * h * (format === "RGBA16F" ? 8 : 4) * 2;\n  }\n\n  // src/shader-pack/targets.ts\n  var TARGET_BUDGET_BYTES = {\n    low: 16 * 1024 * 1024,\n    balanced: 24 * 1024 * 1024,\n    high: 32 * 1024 * 1024\n  };\n  var SCALE = { full: 1, half: 0.5, quarter: 0.25 };\n  function pixels(value) {\n    return Math.max(1, Math.floor(value));\n  }\n  function targetBytes(spec, format, w, h) {\n    return Math.ceil(w * h * ((format === "rgba16f" ? 8 : format === "r16f" ? 2 : 4) * (spec.mipmap ? 4 / 3 : 1) + (spec.depth ? 4 : 0))) * (spec.pingPong ? 2 : 1);\n  }\n  function planTargets(manifest, options) {\n    const width = pixels(options.width), height = pixels(options.height), budget = TARGET_BUDGET_BYTES[options.quality];\n    let plan;\n    for (const scale of ["full", "half", "quarter"]) {\n      const simWidth = pixels(width * SCALE[scale]), simHeight = pixels(height * SCALE[scale]);\n      const simBytes = options.simBytes?.(simWidth, simHeight) ?? 0;\n      const targets = Object.entries(manifest.targets ?? {}).map(([name, spec]) => {\n        const fixed = Array.isArray(spec.size);\n        const w = fixed ? spec.size[0] : pixels(width * SCALE[spec.size] * SCALE[scale]);\n        const h = fixed ? spec.size[1] : pixels(height * SCALE[spec.size] * SCALE[scale]);\n        const format = options.targetFormats?.[name] ?? (options.floatColorSupported ? spec.format ?? "rgba8" : "rgba8");\n        return { name, spec, width: Number(w), height: Number(h), format, bytes: targetBytes(spec, format, Number(w), Number(h)) };\n      });\n      const fixedBytes = targets.filter((t) => Array.isArray(t.spec.size)).reduce((sum, t) => sum + t.bytes, 0);\n      const viewportBytes = targets.filter((t) => !Array.isArray(t.spec.size)).reduce((sum, t) => sum + t.bytes, 0);\n      const bytes2 = fixedBytes + viewportBytes + simBytes;\n      plan = {\n        scale,\n        width,\n        height,\n        simWidth,\n        simHeight,\n        bytes: bytes2,\n        fixedBytes,\n        viewportBytes,\n        simBytes,\n        budget,\n        overBudget: bytes2 > budget,\n        targets,\n        manifest,\n        options: { ...options }\n      };\n      if (bytes2 <= budget) return plan;\n    }\n    if (!options.running) plan.refused = `Pack VRAM at quarter scale: fixed ${plan.fixedBytes} + sim ${plan.simBytes} + viewport ${plan.viewportBytes} = ${plan.bytes} bytes exceeds budget ${budget}`;\n    return plan;\n  }\n  var FloatTargetIncomplete = class extends Error {\n  };\n  function createTargetSet(context, initialPlan) {\n    let gl = context, plan = initialPlan, disposed = false;\n    const targets = /* @__PURE__ */ new Map();\n    let floatSupported = plan.options.floatColorSupported && !!gl.getExtension("EXT_color_buffer_float");\n    function remove(target) {\n      for (const s of target.surfaces) {\n        gl.deleteFramebuffer(s.framebuffer);\n        gl.deleteTexture(s.texture);\n        if (s.depth) gl.deleteRenderbuffer(s.depth);\n      }\n    }\n    function allocate(p) {\n      const surfaces = [];\n      let index = 0, mipmap = false;\n      const filter = p.spec.filter === "nearest" ? gl.NEAREST : gl.LINEAR;\n      const mipFilter = p.spec.filter === "nearest" ? gl.NEAREST_MIPMAP_NEAREST : gl.LINEAR_MIPMAP_LINEAR;\n      const target = {\n        spec: p.spec,\n        surfaces,\n        get current() {\n          return surfaces[index];\n        },\n        get previous() {\n          return surfaces[surfaces.length === 2 ? 1 - index : 0];\n        },\n        swap() {\n          if (surfaces.length === 2) index = 1 - index;\n        },\n        setMipmap(enabled) {\n          if (mipmap === enabled) return;\n          mipmap = enabled;\n          for (const s of surfaces) {\n            gl.bindTexture(gl.TEXTURE_2D, s.texture);\n            if (enabled) gl.generateMipmap(gl.TEXTURE_2D);\n            gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, enabled ? mipFilter : filter);\n          }\n        },\n        regenerateMipmap() {\n          if (!mipmap) return;\n          gl.bindTexture(gl.TEXTURE_2D, target.current.texture);\n          gl.generateMipmap(gl.TEXTURE_2D);\n        }\n      };\n      try {\n        for (let i = 0; i < (p.spec.pingPong ? 2 : 1); i++) {\n          const texture = gl.createTexture();\n          if (!texture) throw new Error("Target texture allocation failed");\n          const framebuffer = gl.createFramebuffer();\n          if (!framebuffer) {\n            gl.deleteTexture(texture);\n            throw new Error("Target framebuffer allocation failed");\n          }\n          const s = { texture, framebuffer, depth: null, width: p.width, height: p.height, format: p.format };\n          surfaces.push(s);\n          gl.bindTexture(gl.TEXTURE_2D, texture);\n          gl.texImage2D(\n            gl.TEXTURE_2D,\n            0,\n            p.format === "rgba16f" ? gl.RGBA16F : p.format === "r16f" ? gl.R16F : gl.RGBA8,\n            p.width,\n            p.height,\n            0,\n            p.format === "r16f" ? gl.RED : gl.RGBA,\n            p.format === "rgba8" ? gl.UNSIGNED_BYTE : gl.HALF_FLOAT,\n            null\n          );\n          gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, filter);\n          gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, filter);\n          for (const axis of [gl.TEXTURE_WRAP_S, gl.TEXTURE_WRAP_T]) {\n            gl.texParameteri(gl.TEXTURE_2D, axis, p.spec.wrap === "repeat" ? gl.REPEAT : gl.CLAMP_TO_EDGE);\n          }\n          gl.bindFramebuffer(gl.FRAMEBUFFER, framebuffer);\n          gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, texture, 0);\n          if (p.spec.depth) {\n            s.depth = gl.createRenderbuffer();\n            if (!s.depth) throw new Error("Target depth allocation failed");\n            gl.bindRenderbuffer(gl.RENDERBUFFER, s.depth);\n            gl.renderbufferStorage(gl.RENDERBUFFER, gl.DEPTH_COMPONENT24, p.width, p.height);\n            gl.framebufferRenderbuffer(gl.FRAMEBUFFER, gl.DEPTH_ATTACHMENT, gl.RENDERBUFFER, s.depth);\n          }\n          if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE) {\n            if (p.format !== "rgba8" && !gl.isContextLost()) throw new FloatTargetIncomplete();\n            throw new Error("Pack render target is incomplete");\n          }\n        }\n        target.setMipmap(p.spec.mipmap === true);\n        return target;\n      } catch (error) {\n        remove(target);\n        throw error;\n      }\n    }\n    function update(width, height) {\n      if (disposed) throw new Error("Target set is disposed");\n      for (; ; ) {\n        const targetFormats = Object.fromEntries([...targets].filter(([, t]) => Array.isArray(t.spec.size)).map(([name, t]) => [name, t.current.format]));\n        const next = planTargets(plan.manifest, { ...plan.options, width, height, floatColorSupported: floatSupported, targetFormats });\n        if (next.overBudget) throw new Error(next.refused ?? "Running target plan exceeds the VRAM budget; retain existing targets");\n        const made = /* @__PURE__ */ new Map();\n        try {\n          for (const p of next.targets) {\n            const existing = targets.get(p.name);\n            if (existing && (Array.isArray(p.spec.size) || existing.current.width === p.width && existing.current.height === p.height && existing.current.format === p.format)) continue;\n            made.set(p.name, allocate(p));\n          }\n        } catch (error) {\n          for (const t of made.values()) remove(t);\n          if (error instanceof FloatTargetIncomplete && floatSupported) {\n            floatSupported = false;\n            continue;\n          }\n          throw error;\n        }\n        let bytes2 = next.simBytes;\n        for (const p of next.targets) {\n          const t = made.get(p.name) ?? targets.get(p.name);\n          bytes2 += targetBytes(p.spec, t.current.format, p.width, p.height);\n        }\n        if (bytes2 > next.budget) {\n          for (const t of made.values()) remove(t);\n          throw new Error("Retained fixed targets exceed the VRAM budget");\n        }\n        for (const [name, t] of made) {\n          const old = targets.get(name);\n          if (old) remove(old);\n          targets.set(name, t);\n        }\n        plan = { ...next, bytes: bytes2 };\n        return plan;\n      }\n    }\n    update(plan.width, plan.height);\n    return {\n      targets,\n      get plan() {\n        return plan;\n      },\n      get bytes() {\n        return plan.bytes;\n      },\n      resize: update,\n      reconfigure(next) {\n        if (next.overBudget) return next;\n        const previous = plan;\n        plan = next;\n        try {\n          return update(next.width, next.height);\n        } catch (error) {\n          plan = previous;\n          throw error;\n        }\n      },\n      dispose() {\n        if (disposed) return;\n        for (const t of targets.values()) remove(t);\n        targets.clear();\n        disposed = true;\n      },\n      onContextLost() {\n        targets.clear();\n      },\n      rebuild(restored = gl) {\n        targets.clear();\n        gl = restored;\n        disposed = false;\n        floatSupported = initialPlan.options.floatColorSupported && !!gl.getExtension("EXT_color_buffer_float");\n        return update(plan.width, plan.height);\n      }\n    };\n  }\n\n  // src/shader-pack/expr.ts\n  var OP = {\n    literal: 0,\n    load: 1,\n    neg: 2,\n    not: 3,\n    abs: 4,\n    add: 5,\n    sub: 6,\n    mul: 7,\n    div: 8,\n    eq: 9,\n    ne: 10,\n    lt: 11,\n    gt: 12,\n    le: 13,\n    ge: 14,\n    and: 15,\n    or: 16,\n    min: 17,\n    max: 18\n  };\n  var BINARY = {\n    "+": OP.add,\n    "-": OP.sub,\n    "*": OP.mul,\n    "/": OP.div,\n    "==": OP.eq,\n    "!=": OP.ne,\n    "<": OP.lt,\n    ">": OP.gt,\n    "<=": OP.le,\n    ">=": OP.ge,\n    "&&": OP.and,\n    "||": OP.or\n  };\n  var SPACE = /[\\u0009-\\u000d\\u0020\\u0085\\u00a0\\u1680\\u2000-\\u200a\\u2028\\u2029\\u202f\\u205f\\u3000]/u;\n  var letter = (c) => /^[A-Za-z_]$/.test(c);\n  var digit = (c) => /^[0-9]$/.test(c);\n  var Parser = class {\n    source;\n    pos = 0;\n    token = "";\n    kind = "";\n    identifiers = [];\n    instructions = [];\n    constructor(source) {\n      this.source = source;\n    }\n    fail(message) {\n      const byte = new TextEncoder().encode(this.source.slice(0, this.pos)).length;\n      throw new SyntaxError(message + " at byte " + byte);\n    }\n    next() {\n      this.token = this.kind = "";\n      while (this.pos < this.source.length && SPACE.test(this.source[this.pos])) this.pos++;\n      if (this.pos === this.source.length) return;\n      const start = this.pos, c = this.source[this.pos];\n      if (letter(c)) {\n        this.pos++;\n        while (letter(this.source[this.pos] ?? "") || digit(this.source[this.pos] ?? "")) this.pos++;\n        this.kind = "ident";\n      } else if (digit(c) || c === ".") {\n        let digits = 0;\n        while (digit(this.source[this.pos] ?? "")) {\n          this.pos++;\n          digits++;\n        }\n        if (this.source[this.pos] === ".") {\n          this.pos++;\n          while (digit(this.source[this.pos] ?? "")) {\n            this.pos++;\n            digits++;\n          }\n        }\n        if (!digits) this.fail("expected decimal number");\n        if (this.source[this.pos] === "e" || this.source[this.pos] === "E") {\n          this.pos++;\n          if (this.source[this.pos] === "+" || this.source[this.pos] === "-") this.pos++;\n          const exponent = this.pos;\n          while (digit(this.source[this.pos] ?? "")) this.pos++;\n          if (exponent === this.pos) this.fail("expected exponent");\n        }\n        this.kind = "number";\n      } else {\n        this.pos++;\n        const two = this.source.slice(start, this.pos + 1);\n        if (["||", "&&", "==", "!=", "<=", ">="].includes(two)) this.pos++;\n        else if (!"()+-*/!,<>".includes(c)) this.fail("invalid character");\n      }\n      this.token = this.source.slice(start, this.pos);\n    }\n    take(token) {\n      if (this.token !== token) return false;\n      this.next();\n      return true;\n    }\n    emit(op, operand = 0) {\n      this.instructions.push(op, operand);\n    }\n    binary(level, operators) {\n      this.level(level);\n      while (operators.includes(this.token)) {\n        const op = BINARY[this.token];\n        this.next();\n        this.level(level);\n        this.emit(op);\n      }\n    }\n    level(level) {\n      switch (level) {\n        case 0:\n          this.binary(1, ["||"]);\n          break;\n        case 1:\n          this.binary(2, ["&&"]);\n          break;\n        case 2:\n          this.level(3);\n          if (["==", "!=", "<", ">", "<=", ">="].includes(this.token)) {\n            const op = BINARY[this.token];\n            this.next();\n            this.level(3);\n            this.emit(op);\n          }\n          break;\n        case 3:\n          this.binary(4, ["+", "-"]);\n          break;\n        case 4:\n          this.binary(5, ["*", "/"]);\n          break;\n        default:\n          this.unary();\n      }\n    }\n    unary() {\n      if (this.token === "!" || this.token === "-") {\n        const op = this.token === "!" ? OP.not : OP.neg;\n        this.next();\n        this.unary();\n        this.emit(op);\n        return;\n      }\n      if (this.take("(")) {\n        this.level(0);\n        if (!this.take(")")) this.fail("expected closing parenthesis");\n        return;\n      }\n      if (this.kind === "number") {\n        this.emit(OP.literal, Number(this.token));\n        this.next();\n        return;\n      }\n      if (this.kind !== "ident") this.fail("expected expression");\n      const name = this.token;\n      this.next();\n      if (!this.take("(")) {\n        this.emit(OP.load, this.identifiers.length);\n        this.identifiers.push(name);\n        return;\n      }\n      const arity = name === "abs" ? 1 : name === "min" || name === "max" ? 2 : 0;\n      if (!arity) this.fail("unknown function " + name);\n      let count = 1;\n      this.level(0);\n      while (this.take(",")) {\n        count++;\n        this.level(0);\n      }\n      if (!this.take(")")) this.fail("expected closing parenthesis");\n      if (count !== arity) this.fail("wrong function argument count");\n      this.emit(name === "abs" ? OP.abs : name === "min" ? OP.min : OP.max);\n    }\n  };\n  function parseExpression(source, identifiers) {\n    if ([...source].length > PACK_LIMITS.maxExprLength) {\n      throw new SyntaxError("expression exceeds " + PACK_LIMITS.maxExprLength + " characters");\n    }\n    const parser = new Parser(source);\n    parser.next();\n    parser.level(0);\n    if (parser.token !== "") parser.fail("unexpected token");\n    if (identifiers) for (const name of parser.identifiers) {\n      if (!identifiers.has(name)) throw new SyntaxError("unknown or unavailable identifier: " + name);\n    }\n    return { identifiers: parser.identifiers, instructions: parser.instructions };\n  }\n  function compileExpression(source, slots) {\n    const parsed = parseExpression(source, new Set(slots.keys()));\n    const instructions = new Float64Array(parsed.instructions);\n    let slotCount = 0;\n    for (let i = 0; i < instructions.length; i += 2) {\n      if (instructions[i] !== OP.load) continue;\n      const slot = slots.get(parsed.identifiers[instructions[i + 1]]);\n      if (!Number.isSafeInteger(slot) || slot < 0) throw new RangeError("invalid expression slot");\n      instructions[i + 1] = slot;\n      slotCount = Math.max(slotCount, slot + 1);\n    }\n    return { instructions, stack: new Float64Array(instructions.length / 2), slotCount };\n  }\n  function evaluateExpression(program, values) {\n    if (values.length < program.slotCount) throw new RangeError("expression slot table is too short");\n    const code = program.instructions, stack = program.stack;\n    let top = 0;\n    for (let i = 0; i < code.length; i += 2) {\n      const op = code[i], operand = code[i + 1];\n      let result;\n      if (op === OP.literal || op === OP.load) {\n        result = op === OP.literal ? operand : values[operand];\n      } else if (op <= OP.abs) {\n        const a = stack[--top];\n        result = op === OP.neg ? -a : op === OP.not ? Number(a === 0) : Math.abs(a);\n      } else {\n        const b = stack[--top], a = stack[--top];\n        switch (op) {\n          case OP.add:\n            result = a + b;\n            break;\n          case OP.sub:\n            result = a - b;\n            break;\n          case OP.mul:\n            result = a * b;\n            break;\n          case OP.div:\n            result = b === 0 ? 0 : a / b;\n            break;\n          case OP.eq:\n            result = Number(a === b);\n            break;\n          case OP.ne:\n            result = Number(a !== b);\n            break;\n          case OP.lt:\n            result = Number(a < b);\n            break;\n          case OP.gt:\n            result = Number(a > b);\n            break;\n          case OP.le:\n            result = Number(a <= b);\n            break;\n          case OP.ge:\n            result = Number(a >= b);\n            break;\n          case OP.and:\n            result = Number(a !== 0 && b !== 0);\n            break;\n          case OP.or:\n            result = Number(a !== 0 || b !== 0);\n            break;\n          case OP.min:\n            result = Math.min(a, b);\n            break;\n          default:\n            result = Math.max(a, b);\n        }\n      }\n      stack[top++] = Number.isNaN(result) ? 0 : result;\n    }\n    return stack[0];\n  }\n\n  // src/shader-pack/validate-context.ts\n  var matches = (pattern, value) => pattern.exec(value)?.[0] === value;\n  var MANIFEST = "shader-pack.json";\n  var own = (o, key) => Object.hasOwn(o, key);\n  var string = (v) => typeof v === "string" ? v : "";\n  var object = (v) => v !== null && typeof v === "object" && !Array.isArray(v) ? v : null;\n  var fields = (v) => object(v) ?? {};\n  var array = (v) => Array.isArray(v) ? v : [];\n  var numeric = (v) => typeof v === "number" && Number.isFinite(v);\n  var range = (v, low, high, integral = false) => numeric(v) && v >= low && v <= high && (!integral || Number.isInteger(v));\n  var vector = (v, n, low = -Number.MAX_VALUE, high = Number.MAX_VALUE, integral = false) => Array.isArray(v) && v.length === n && v.every((x) => range(x, low, high, integral));\n  var keys = (o) => Object.keys(o).sort();\n  var extension = (name) => {\n    const last = name.slice(name.lastIndexOf("/") + 1);\n    const dot = last.lastIndexOf(".");\n    return dot < 0 ? "" : last.slice(dot);\n  };\n  var encoder = new TextEncoder();\n  var bytes = (text) => encoder.encode(text).length;\n  function parseJSON(text) {\n    return JSON.parse(text, (_key, value) => {\n      if (typeof value === "number" && !Number.isFinite(value)) throw new SyntaxError("number overflows float64");\n      return value;\n    });\n  }\n  var ValidationContext = class {\n    issues = [];\n    files = /* @__PURE__ */ new Map();\n    targets = {};\n    textures = {};\n    identifiers = /* @__PURE__ */ new Set();\n    signals = /* @__PURE__ */ new Set();\n    allSignals = /* @__PURE__ */ new Set();\n    simOutputs = /* @__PURE__ */ new Set();\n    budget = 0;\n    issue(code, path, file, message) {\n      this.issues.push({ code, path, file, message });\n    }\n    bad(code, path, message) {\n      this.issue(code, path, MANIFEST, message);\n    }\n    object(value, code, path) {\n      const obj = object(value);\n      if (!obj) this.bad(code, path, "expected an object");\n      return obj ?? {};\n    }\n    collection(root, key, code, cap) {\n      if (!own(root, key)) return {};\n      const obj = this.object(root[key], code, key);\n      if (cap >= 0 && keys(obj).length > cap) this.bad(code, key, "collection exceeds " + cap + " entries");\n      for (const name of keys(obj)) if (!matches(NAME_PATTERN, name)) this.bad("name", key + "." + name, "invalid member name");\n      return obj;\n    }\n    optionalRange(obj, key, code, path, low, high, integral = false) {\n      if (own(obj, key) && !range(obj[key], low, high, integral)) this.bad(code, path + "." + key, "number outside permitted range");\n    }\n    optionalBool(obj, key, code, path) {\n      if (own(obj, key) && typeof obj[key] !== "boolean") this.bad(code, path + "." + key, "expected a boolean");\n    }\n    enum(obj, key, code, path, required, ...options) {\n      if (!own(obj, key) && !required) return;\n      if (!options.includes(string(obj[key]))) this.bad(code, path + "." + key, "unknown or missing enum value");\n    }\n    expression(value, path, earlierOnly = false) {\n      if (typeof value !== "string") {\n        this.bad("expr", path, "expected an expression string");\n        return;\n      }\n      let names;\n      try {\n        names = parseExpression(value).identifiers;\n      } catch (error) {\n        this.bad("expr", path, error.message);\n        return;\n      }\n      for (const name of names) if (!this.identifiers.has(name)) {\n        this.bad(earlierOnly && this.allSignals.has(name) ? "signals" : "expr", path, "unknown or unavailable identifier: " + name);\n        return;\n      }\n    }\n    fileReference(value, path, ...extensions) {\n      const name = string(value);\n      if (!matches(FILE_NAME_PATTERN, name) || bytes(name) > MAX_FILE_NAME_LENGTH || !extensions.includes(extension(name))) {\n        this.bad("file_name", path, "invalid file name or extension for this role");\n        return "";\n      }\n      if (!this.files.has(name)) {\n        this.issue("file_missing", path, name, "referenced file is missing");\n        return "";\n      }\n      return name;\n    }\n    validateFiles(files, manifestText) {\n      if (files.length > PACK_LIMITS.maxFiles) this.bad("file_count", "", "pack contains more than 64 files");\n      let total = 0;\n      for (const raw of files) {\n        const file = raw.name === MANIFEST ? { ...raw, text: manifestText } : raw;\n        if (!matches(FILE_NAME_PATTERN, file.name) || bytes(file.name) > MAX_FILE_NAME_LENGTH) this.issue("file_name", "", file.name, "invalid flat file name");\n        if (this.files.has(file.name)) this.issue("file_name", "", file.name, "duplicate file name");\n        this.files.set(file.name, file);\n        let cap = 0;\n        switch (extension(file.name)) {\n          case ".glsl":\n            cap = PACK_LIMITS.maxGlslBytes;\n            break;\n          case ".json":\n            cap = file.name === MANIFEST ? PACK_LIMITS.maxManifestBytes : PACK_LIMITS.maxJsonDataBytes;\n            if (file.name !== MANIFEST) {\n              try {\n                JSON.parse(file.text ?? "");\n              } catch {\n                this.issue("data_file", "", file.name, "data file must contain JSON");\n              }\n            }\n            break;\n          case ".png":\n          case ".webp":\n            cap = PACK_LIMITS.maxImageBytes;\n            break;\n          default:\n            this.issue("file_type", "", file.name, "unsupported file type or directory");\n        }\n        const size = Math.max(file.size, bytes(file.text ?? ""));\n        if (file.size < 0 || cap > 0 && size > cap) this.issue("file_size", "", file.name, "file exceeds its byte cap");\n        total += Math.min(Math.max(size, 0), PACK_LIMITS.maxPackBytes + 1);\n      }\n      if (total > PACK_LIMITS.maxPackBytes) this.bad("pack_size", "", "pack exceeds 4 MiB");\n    }\n  };\n\n  // src/shader-pack/validate-fields.ts\n  function validateParams(v, params, reserved) {\n    for (const name of keys(params)) {\n      const path = "params." + name, p = v.object(params[name], "params", path), typ = string(p.type);\n      if (reserved.has(name)) v.bad("signals", path, "parameter collides with the engine or simulation namespace");\n      let valid = false;\n      switch (typ) {\n        case "float":\n        case "int":\n          valid = range(p.default, -Number.MAX_VALUE, Number.MAX_VALUE, typ === "int");\n          break;\n        case "bool":\n          valid = typeof p.default === "boolean";\n          break;\n        case "vec2":\n        case "vec3":\n        case "vec4":\n          valid = vector(p.default, Number(typ[3]));\n          break;\n        case "color":\n          valid = vector(p.default, 3, 0, 1);\n          break;\n        default:\n          v.bad("params", path + ".type", "unknown parameter type");\n      }\n      if (!valid) v.bad("params", path + ".default", "default does not match parameter type");\n      for (const key of ["min", "max", "step"]) v.optionalRange(p, key, "params", path, -Number.MAX_VALUE, Number.MAX_VALUE);\n      if (own(p, "label") && typeof p.label !== "string") v.bad("params", path + ".label", "expected a string");\n      if (["float", "int", "bool"].includes(typ)) v.identifiers.add(name);\n    }\n  }\n  function knots(v, value, path) {\n    if (!Array.isArray(value) || value.length < 2 || value.length > PACK_LIMITS.maxKnots) {\n      v.bad("camera", path, "expected 2..16 knots");\n      return;\n    }\n    let previous = -Infinity;\n    for (const [i, knot] of value.entries()) {\n      if (!vector(knot, 2)) {\n        v.bad("camera", path + "[" + i + "]", "expected an [x, y] knot");\n        continue;\n      }\n      const x = knot[0];\n      if (x <= previous) v.bad("camera", path + "[" + i + "]", "knot x coordinates must strictly increase");\n      previous = x;\n    }\n  }\n  function validateCamera(v, root) {\n    if (!own(root, "camera")) return;\n    const camera = v.object(root.camera, "camera", "camera");\n    if (own(camera, "companionStage")) {\n      const path = "camera.companionStage", c = v.object(camera.companionStage, "camera", path);\n      v.enum(c, "source", "camera", path, true, "screens", "progress");\n      if (own(c, "clampMax") && (!numeric(c.clampMax) || c.clampMax <= 0)) v.bad("camera", path + ".clampMax", "clampMax must be positive");\n      knots(v, c.altitudeKnots, path + ".altitudeKnots");\n      if (own(c, "pitchKnots")) knots(v, c.pitchKnots, path + ".pitchKnots");\n      v.optionalRange(c, "pointerYawDeg", "camera", path, 0, 30);\n    }\n    if (own(camera, "gallery")) {\n      const path = "camera.gallery", c = v.object(camera.gallery, "camera", path);\n      if (own(c, "eye") && !vector(c.eye, 3)) v.bad("camera", path + ".eye", "expected three coordinates");\n      for (const key of ["yawDeg", "pitchDeg"]) v.optionalRange(c, key, "camera", path, -Number.MAX_VALUE, Number.MAX_VALUE);\n      v.optionalRange(c, "fovYDeg", "camera", path, 10, 120);\n      v.optionalRange(c, "pointerYawDeg", "camera", path, 0, 30);\n      v.optionalRange(c, "pointerPitchDeg", "camera", path, 0, 30);\n      v.optionalRange(c, "idleBobMeters", "camera", path, 0, 1);\n    }\n  }\n  function validateTargets(v) {\n    for (const name of keys(v.targets)) {\n      const path = "targets." + name, t = v.object(v.targets[name], "targets", path);\n      if (!["full", "half", "quarter"].includes(string(t.size)) && !vector(t.size, 2, 1, PACK_LIMITS.maxFixedTargetSize, true)) {\n        v.bad("targets", path + ".size", "expected full/half/quarter or fixed integer dimensions 1..4096");\n      }\n      v.enum(t, "format", "targets", path, false, "rgba8", "rgba16f", "r16f");\n      v.enum(t, "filter", "targets", path, false, "linear", "nearest");\n      v.enum(t, "wrap", "targets", path, false, "clamp", "repeat");\n      v.optionalBool(t, "depth", "targets", path);\n      v.optionalBool(t, "pingPong", "targets", path);\n      if (own(t, "mipmap") && typeof t.mipmap !== "boolean") v.expression(t.mipmap, path + ".mipmap");\n      v.budget += t.pingPong === true ? 2 : 1;\n    }\n  }\n  function validateTextures(v) {\n    for (const name of keys(v.textures)) {\n      const path = "textures." + name, t = v.object(v.textures[name], "textures", path);\n      v.fileReference(t.file, path + ".file", ".png", ".webp");\n      v.enum(t, "filter", "textures", path, false, "linear", "nearest");\n      v.enum(t, "wrap", "textures", path, false, "clamp", "repeat");\n      v.optionalBool(t, "mipmap", "textures", path);\n    }\n  }\n  function validateSignals(v, root, params, reserved) {\n    if (!own(root, "signals")) return;\n    const signals = array(root.signals);\n    if (!Array.isArray(root.signals) || signals.length > PACK_LIMITS.maxSignals) v.bad("signals", "signals", "expected an ordered array with at most 32 signals");\n    for (const raw of signals) {\n      const s = fields(raw), name = string(s.name);\n      v.allSignals.add(name);\n      if (s.type === "edge") v.allSignals.add(name + "_epoch");\n    }\n    const seen = /* @__PURE__ */ new Set();\n    for (const [i, raw] of signals.entries()) {\n      const path = "signals[" + i + "]", s = v.object(raw, "signals", path), name = string(s.name);\n      if (!matches(NAME_PATTERN, name) || seen.has(name)) v.bad("name", path + ".name", "invalid or duplicate signal name");\n      seen.add(name);\n      const names = s.type === "edge" ? [name, name + "_epoch"] : [name];\n      for (const n of names) if (reserved.has(n) || own(params, n) || v.signals.has(n)) {\n        v.bad("signals", path + ".name", "signal collides with an existing identifier");\n      }\n      switch (s.type) {\n        case "edge":\n          v.expression(s.input, path + ".input", true);\n          if (!numeric(s.threshold)) v.bad("signals", path + ".threshold", "expected a number");\n          v.enum(s, "direction", "signals", path, false, "rising", "falling", "both");\n          break;\n        case "latch":\n          v.expression(s.trigger, path + ".trigger", true);\n          if (!numeric(s.durationMs) || s.durationMs <= 0 || s.durationMs > 6e5) v.bad("signals", path + ".durationMs", "duration must be positive and at most 600000 ms");\n          break;\n        case "spring":\n          v.expression(s.target, path + ".target", true);\n          if (!numeric(s.frequencyHz) || s.frequencyHz <= 0) v.bad("signals", path + ".frequencyHz", "frequency must be positive");\n          v.optionalRange(s, "damping", "signals", path, 0, Number.MAX_VALUE);\n          break;\n        case "expr":\n          v.expression(s.expr, path + ".expr", true);\n          break;\n        default:\n          v.bad("signals", path + ".type", "unknown signal type");\n      }\n      for (const n of names) {\n        v.signals.add(n);\n        v.identifiers.add(n);\n      }\n    }\n  }\n  function validateCadence(v, root) {\n    if (!own(root, "cadence")) return;\n    const c = v.object(root.cadence, "cadence", "cadence");\n    v.expression(c.activeWhen, "cadence.activeWhen");\n    if (!range(c.activeFps, 1, 60)) v.bad("cadence", "cadence.activeFps", "active FPS must be 1..60");\n    if (!range(c.idleFps, 1, numeric(c.activeFps) ? c.activeFps : 0)) v.bad("cadence", "cadence.idleFps", "idle FPS must be 1..activeFps");\n  }\n  function validateLifecycle(v, value, path) {\n    const l = v.object(value, "lifecycle", path);\n    v.enum(l, "mode", "lifecycle", path, false, "once", "on-change", "always", "interval");\n    if (l.mode === "interval" && !range(l.intervalMs, 16, 6e5)) v.bad("lifecycle", path + ".intervalMs", "interval mode requires intervalMs in 16..600000");\n    else v.optionalRange(l, "intervalMs", "lifecycle", path, 16, 6e5);\n    v.optionalRange(l, "cooldownMs", "lifecycle", path, 0, 6e5);\n    if (own(l, "when")) v.expression(l.when, path + ".when");\n    const watch = array(l.watch), invalidate = array(l.invalidateOn);\n    if (own(l, "watch") && !Array.isArray(l.watch)) v.bad("lifecycle", path + ".watch", "expected a watch array");\n    for (const [i, raw] of watch.entries()) {\n      const f = path + ".watch[" + i + "]", w = v.object(raw, "lifecycle", f);\n      if (!v.identifiers.has(string(w.var))) v.bad("reference", f + ".var", "watch variable is not a declared identifier");\n      v.optionalRange(w, "epsilon", "lifecycle", f, 0, Number.MAX_VALUE);\n    }\n    if (own(l, "invalidateOn") && !Array.isArray(l.invalidateOn)) v.bad("lifecycle", path + ".invalidateOn", "expected a signal-name array");\n    for (const [i, name] of invalidate.entries()) if (!v.signals.has(string(name))) v.bad("reference", path + ".invalidateOn[" + i + "]", "invalidation requires a declared or simulation signal");\n    if (l.mode === "on-change" && !watch.length && !invalidate.length) v.bad("lifecycle", path, "on-change mode requires watch or invalidateOn");\n  }\n\n  // src/shader-pack/validate-passes.ts\n  function passTarget(v, p, path, required, composite = false) {\n    if (!own(p, "target")) {\n      if (composite) return "screen";\n      if (required) v.bad("passes", path + ".target", "target is required");\n      return "";\n    }\n    const target = string(p.target);\n    if (target === "" || composite && target !== "screen") {\n      v.bad("passes", path + ".target", "invalid target (composite must write screen)");\n      return "";\n    }\n    if (target !== "screen" && !own(v.targets, target)) v.bad("reference", path + ".target", "undeclared target");\n    return target;\n  }\n  function requireDepth(v, target, path) {\n    if (target === "screen" || fields(v.targets[target]).depth !== true) v.bad("reference", path, "depth requires a declared target with depth enabled");\n  }\n  function inputReference(v, value, path) {\n    const parts = string(value).split(":"), name = parts[1] ?? "";\n    let valid = false;\n    if (parts.length === 2 || parts.length === 3 && parts[2] === "prev") {\n      switch (parts[0]) {\n        case "target":\n          valid = own(v.targets, name) && (parts.length === 2 || fields(v.targets[name]).pingPong === true);\n          break;\n        case "texture":\n          valid = own(v.textures, name) && parts.length === 2;\n          break;\n        case "sim":\n          valid = v.simOutputs.has(name) && parts.length === 2;\n          break;\n      }\n    }\n    if (!valid) v.bad("reference", path, "invalid or undeclared sampler source");\n  }\n  function drawFields(v, p, path, typ) {\n    const target = passTarget(v, p, path, typ !== "composite", typ === "composite");\n    for (const key of ["vert", "frag"]) {\n      if (!own(p, key)) {\n        if (key === "frag" || typ === "mesh") v.bad("passes", path + "." + key, "shader file is required");\n      } else v.fileReference(p[key], path + "." + key, ".glsl");\n    }\n    v.enum(p, "depth", "passes", path, false, "off", "always", "less", "lequal");\n    v.enum(p, "blend", "passes", path, false, "none", "alpha", "additive", "max");\n    v.enum(p, "cull", "passes", path, false, "none", "back", "front");\n    v.optionalBool(p, "depthWrite", "passes", path);\n    v.optionalBool(p, "colorWrite", "passes", path);\n    if (own(p, "depth") && p.depth !== "off") requireDepth(v, target, path + ".depth");\n    if (own(p, "clear")) {\n      const c = v.object(p.clear, "passes", path + ".clear");\n      if (own(c, "color") && !vector(c.color, 4)) v.bad("passes", path + ".clear.color", "expected four color components");\n      v.optionalBool(c, "depth", "passes", path + ".clear");\n      if (c.depth === true) requireDepth(v, target, path + ".clear.depth");\n    }\n    if (own(p, "inputs")) {\n      const inputs = v.object(p.inputs, "passes", path + ".inputs");\n      for (const uniform of keys(inputs)) {\n        const f = path + ".inputs." + uniform;\n        if (!matches(/^u[A-Z][A-Za-z0-9_]{0,31}$/, uniform) || uniform.startsWith("uWs") || uniform.startsWith("uParam_")) v.bad("passes", f, "invalid or reserved sampler uniform");\n        inputReference(v, inputs[uniform], f);\n      }\n    }\n    return target;\n  }\n  function meshData(v, name, geometry) {\n    const bad = (path, message) => v.issue("data_file", path, name, message);\n    let obj;\n    try {\n      obj = object(parseJSON(v.files.get(name).text ?? ""));\n    } catch {\n      obj = null;\n    }\n    if (!obj) {\n      bad("", "mesh data must be a JSON object");\n      return;\n    }\n    const widths = obj.widths;\n    if (!Array.isArray(widths) || widths.length < 1 || widths.length > 8) {\n      bad("widths", "expected 1..8 attribute widths");\n      return;\n    }\n    let stride = 0;\n    for (const width of widths) {\n      if (!range(width, 1, 4, true)) {\n        bad("widths", "attribute widths must be integers in 1..4");\n        return;\n      }\n      stride += width;\n    }\n    const data = obj.data;\n    if (!Array.isArray(data) || data.length % stride !== 0) {\n      bad("data", "data length must be an integral number of records");\n      return;\n    }\n    for (const component of data) if (!numeric(component)) {\n      bad("data", "attribute data must contain finite numbers");\n      break;\n    }\n    const count = data.length / stride, cap = geometry ? PACK_LIMITS.maxMeshVertices : PACK_LIMITS.maxMeshInstances;\n    if (count > cap) v.issue("budget", "data", name, "mesh data exceeds its record budget");\n    if (!geometry) {\n      if (count === 0) bad("data", "instance data must contain at least one record");\n      return;\n    }\n    const indices = obj.indices;\n    if (!Array.isArray(indices) || indices.length % 3 !== 0) {\n      bad("indices", "indices must be a triangle array");\n      return;\n    }\n    for (const index of indices) if (!range(index, 0, Math.min(count - 1, 65535), true)) {\n      bad("indices", "indices must be uint16 values below vertex count");\n      break;\n    }\n  }\n  function mesh(v, p, path) {\n    const topology = string(p.topology);\n    v.enum(p, "topology", "passes", path, true, "grid", "blade", "ribbon", "billboard", "box", "sphere", "cylinder", "points", "indexed");\n    const params = own(p, "topologyParams") ? v.object(p.topologyParams, "passes", path + ".topologyParams") : {};\n    const paramPath = path + ".topologyParams";\n    let valid = true;\n    switch (topology) {\n      case "grid":\n        valid = vector(params.cells, 2, 1, 255, true);\n        break;\n      case "blade":\n      case "ribbon":\n        v.optionalRange(params, "segments", "passes", paramPath, 1, 64, true);\n        break;\n      case "sphere": {\n        const segments = array(params.segments);\n        valid = segments.length === 2 && range(segments[0], 3, 128, true) && range(segments[1], 2, 64, true);\n        break;\n      }\n      case "cylinder":\n        valid = range(params.segments, 3, 128, true);\n        v.optionalBool(params, "caps", "passes", paramPath);\n        break;\n      case "points":\n        valid = range(params.count, 1, PACK_LIMITS.maxMeshInstances, true);\n        break;\n    }\n    if (!valid) v.bad("passes", paramPath, "missing or out-of-range topology parameters");\n    if (own(p, "instances")) {\n      if (numeric(p.instances) && p.instances > PACK_LIMITS.maxMeshInstances) v.bad("budget", path + ".instances", "instance count exceeds 16384");\n      else if (!range(p.instances, 1, PACK_LIMITS.maxMeshInstances, true)) v.bad("passes", path + ".instances", "instance count must be a positive integer");\n    }\n    for (const key of ["geometry", "instanceData"]) {\n      if (topology !== "indexed") {\n        if (own(p, key)) v.bad("passes", path + "." + key, "data files require indexed topology");\n        continue;\n      }\n      if (!own(p, key)) {\n        if (key === "geometry") v.bad("passes", path + ".geometry", "indexed topology requires geometry");\n        continue;\n      }\n      const name = v.fileReference(p[key], path + "." + key, ".json");\n      if (name !== "") meshData(v, name, key === "geometry");\n    }\n  }\n  function validatePasses(v, value) {\n    const passes = array(value);\n    if (!Array.isArray(value) || !passes.length || passes.length > PACK_LIMITS.maxPasses) v.bad("passes", "passes", "expected 1..8 passes");\n    const seen = /* @__PURE__ */ new Set();\n    let simCount = 0, skyCount = 0, writesScreen = false;\n    for (const [i, raw] of passes.entries()) {\n      const path = "passes[" + i + "]", p = v.object(raw, "passes", path), id = string(p.id);\n      if (!matches(PASS_ID_PATTERN, id) || seen.has(id)) v.bad("passes", path + ".id", "invalid or duplicate pass id");\n      seen.add(id);\n      if (own(p, "lifecycle")) validateLifecycle(v, p.lifecycle, path + ".lifecycle");\n      const typ = string(p.type);\n      switch (typ) {\n        case "init":\n        case "bake":\n        case "tiled":\n        case "buffer":\n        case "mesh":\n        case "composite": {\n          const target = drawFields(v, p, path, typ);\n          writesScreen ||= target === "screen";\n          if (typ === "tiled") {\n            if (!vector(p.tiles, 2, 1, 16, true)) v.bad("passes", path + ".tiles", "tiles must be two integers in 1..16");\n            v.optionalRange(p, "budgetMs", "passes", path, 0.25, 8);\n            v.optionalBool(p, "reproject", "passes", path);\n            if (fields(v.targets[target]).pingPong !== true) v.bad("reference", path + ".target", "tiled passes require a ping-pong target");\n          }\n          if (typ === "mesh") mesh(v, p, path);\n          break;\n        }\n        case "sim":\n          if (++simCount > 1) v.bad("passes", path, "only one simulation pass is permitted");\n          if (!Object.hasOwn(SIM_PRESETS, string(p.preset))) v.bad("sim_preset", path + ".preset", "unknown simulation preset");\n          if (own(p, "params")) {\n            const params = v.object(p.params, "passes", path + ".params");\n            for (const key of keys(params)) if (!numeric(params[key])) v.bad("passes", path + ".params." + key, "simulation parameters must be numbers");\n          }\n          break;\n        case "ws-sky":\n          if (++skyCount > 1) v.bad("passes", path, "only one sky pass is permitted");\n          v.enum(p, "profile", "passes", path, true, "rail-compact", "full");\n          v.enum(p, "layers", "passes", path, true, "ground", "cirrus");\n          v.optionalBool(p, "draw", "passes", path);\n          if (p.draw === true || own(p, "target")) {\n            const target = passTarget(v, p, path, true);\n            writesScreen ||= p.draw === true && target === "screen";\n          }\n          break;\n        case "ws-precip": {\n          if (!skyCount) v.bad("passes", path, "precipitation requires an earlier sky pass");\n          const target = passTarget(v, p, path, true);\n          writesScreen ||= target === "screen";\n          v.optionalBool(p, "depth", "passes", path);\n          if (p.depth === true) requireDepth(v, target, path + ".depth");\n          for (const key of ["camera", "lens"]) if (own(p, key)) {\n            const items = p[key];\n            if (!Array.isArray(items) || items.length !== 3) {\n              v.bad("passes", path + "." + key, "expected three camera/lens values");\n              continue;\n            }\n            for (const [j, item] of items.entries()) {\n              if (numeric(item)) continue;\n              const f = path + "." + key + "[" + j + "]";\n              if (typeof item === "string" && (key === "camera" || j === 0)) v.expression(item, f);\n              else v.bad("passes", f, "expected a number or permitted expression");\n            }\n          }\n          break;\n        }\n        default:\n          v.bad("pass_type", path + ".type", "unknown pass type");\n      }\n    }\n    if (!writesScreen) v.bad("passes", "passes", "at least one pass must write screen");\n  }\n\n  // src/shader-pack/validate.ts\n  function validateShaderPack(input) {\n    const v = new ValidationContext();\n    const failed = () => ({ ok: false, manifest: null, issues: v.issues });\n    v.validateFiles(input.files, input.manifestText);\n    if (!v.files.has(MANIFEST)) {\n      v.issue("file_missing", "", MANIFEST, "manifest is missing");\n      return failed();\n    }\n    let root;\n    try {\n      root = object(parseJSON(input.manifestText));\n    } catch {\n      root = null;\n    }\n    if (!root) {\n      v.bad("json", "", "manifest must be a JSON object");\n      return failed();\n    }\n    if (root.schema !== SHADER_PACK_SCHEMA) v.bad("schema", "schema", "expected ws-shader-pack/v1");\n    const id = string(root.id), name = string(root.name);\n    if (!matches(PACK_ID_PATTERN, id)) v.bad("id", "id", "invalid pack id");\n    else if (RESERVED_PACK_IDS.includes(id)) v.bad("reserved_id", "id", "pack id is reserved");\n    if ([...name].length < 1 || [...name].length > 64) v.bad("name", "name", "name must have 1..64 characters");\n    const slots = array(root.slots), seenSlots = /* @__PURE__ */ new Set();\n    if (!Array.isArray(root.slots) || !slots.length) v.bad("slots", "slots", "expected a nonempty slot array");\n    for (const [i, raw] of slots.entries()) {\n      const slot = string(raw);\n      if (!["companionStage", "gallery"].includes(slot) || seenSlots.has(slot)) v.bad("slots", "slots[" + i + "]", "unknown or repeated slot");\n      seenSlots.add(slot);\n    }\n    for (const name2 of ENGINE_IDENTIFIERS) v.identifiers.add(name2);\n    const reserved = new Set(ENGINE_IDENTIFIERS);\n    for (const preset of Object.values(SIM_PRESETS)) for (const name2 of preset.signals) reserved.add(name2);\n    for (const raw of array(root.passes)) {\n      const pass = fields(raw), presetId = string(pass.preset);\n      if (pass.type === "sim" && Object.hasOwn(SIM_PRESETS, presetId)) {\n        const preset = SIM_PRESETS[presetId];\n        v.budget += preset.persistentTargets;\n        for (const name2 of preset.signals) {\n          v.signals.add(name2);\n          v.identifiers.add(name2);\n        }\n        for (const name2 of preset.outputs) v.simOutputs.add(name2);\n      }\n    }\n    const params = v.collection(root, "params", "params", PACK_LIMITS.maxParams);\n    validateParams(v, params, reserved);\n    validateCamera(v, root);\n    v.targets = v.collection(root, "targets", "targets", -1);\n    v.textures = v.collection(root, "textures", "textures", PACK_LIMITS.maxTextures);\n    validateSignals(v, root, params, reserved);\n    validateTargets(v);\n    validateTextures(v);\n    validateCadence(v, root);\n    validatePasses(v, root.passes);\n    if (v.budget > PACK_LIMITS.maxPersistentTargets) v.bad("budget", "targets", "persistent target budget exceeds 4 (including ping-pong and simulation targets)");\n    return v.issues.length ? failed() : { ok: true, manifest: root, issues: v.issues };\n  }\n\n  // src/shader-pack/engine-load.ts\n  var EngineLoadError = class extends Error {\n    issues;\n    constructor(issues) {\n      super(issues[0]?.message);\n      this.issues = issues;\n    }\n  };\n  function makePlan(gl, source, quality, width, height, running = false) {\n    const float = !!gl.getExtension("EXT_color_buffer_float");\n    const sim = source.manifest.passes.some((p) => p.type === "sim");\n    return planTargets(source.manifest, {\n      width,\n      height,\n      quality,\n      floatColorSupported: float,\n      running,\n      simBytes: sim ? (w, h) => estimateLensWaterBytes(w, h, float ? "RGBA16F" : "RGBA8") : void 0\n    });\n  }\n  function prepareLoad(gl, input, quality, width, height, oldPrograms, parallel, slot) {\n    const files = [{ name: "shader-pack.json", size: input.manifestText.length }];\n    for (const [name, text] of Object.entries(input.text)) files.push({ name, text, size: text.length });\n    for (const name of Object.keys(input.images)) files.push({ name, size: 1 });\n    const result = validateShaderPack({ manifestText: input.manifestText, files });\n    if (!result.ok) throw new EngineLoadError(result.issues.map((i) => ({ code: i.code === "budget" ? "budget" : "validation", file: i.file, message: i.message })));\n    const source = { ...input, manifest: result.manifest, text: { ...input.text }, images: { ...input.images } };\n    if (source.id !== source.manifest.id) throw new EngineLoadError([{ code: "validation", message: "Pack source id does not match manifest" }]);\n    if (slot && !source.manifest.slots.includes(slot)) throw new EngineLoadError([{ code: "validation", message: "Pack does not declare this slot" }]);\n    const sim = source.manifest.passes.find((p) => p.type === "sim");\n    const layout = { params: source.manifest.params, simUniforms: sim ? SIM_PRESETS[sim.preset].uniforms : [] };\n    const programs = /* @__PURE__ */ new Map(), units = [];\n    for (const pass of source.manifest.passes) {\n      if (!("frag" in pass) || passInputOverflow(gl, pass)) continue;\n      const program = {};\n      const vert = pass.vert ? resolveShader(pass.vert, source.text, { ...layout, stage: "vertex", program }) : void 0;\n      if (vert && !("source" in vert)) throw new EngineLoadError([{ code: "include", pass: pass.id, ...vert }]);\n      const frag = resolveShader(pass.frag, source.text, { ...layout, stage: "fragment", program });\n      if (!("source" in frag)) throw new EngineLoadError([{ code: "include", pass: pass.id, ...frag }]);\n      const signature = JSON.stringify([vert?.source ?? FS_QUAD_VERT, frag.source]);\n      const samePass = oldPrograms?.get(pass.id);\n      const previous = samePass?.signature === signature ? samePass : oldPrograms && [...oldPrograms.values()].find((p) => p.signature === signature);\n      programs.set(pass.id, { key: pass.id, vert, frag, signature, handle: previous?.handle ?? null });\n      if (!previous?.handle) units.push({ key: pass.id, vert, frag });\n    }\n    const plan = makePlan(gl, source, quality, width, height);\n    if (plan.refused) throw new EngineLoadError([{ code: "budget", message: plan.refused }]);\n    const extension2 = parallel ? gl.getExtension("KHR_parallel_shader_compile") : null;\n    return { source, layout, programs, plan, transaction: compileRevision(gl, units, { parallel: extension2 }) };\n  }\n  function deletePrograms(gl, programs, keep = null) {\n    const retained = new Set(keep ? [...keep.values()].map((p) => p.handle) : []);\n    const bound = gl.getParameter(gl.CURRENT_PROGRAM);\n    for (const p of programs.values()) {\n      if (!p.handle || retained.has(p.handle)) continue;\n      if (p.handle === bound) gl.useProgram(null);\n      gl.deleteProgram(p.handle);\n      retained.add(p.handle);\n    }\n  }\n\n  // src/shader-pack/topology.ts\n  var MESH_BUDGETS = {\n    low: { vertices: 16384, instances: 4096 },\n    balanced: { vertices: 32768, instances: 8192 },\n    high: { vertices: 65536, instances: 16384 }\n  };\n  function meshInstanceCount(vertexCount, requested, quality) {\n    const budget = MESH_BUDGETS[quality];\n    return Math.max(1, Math.min(Math.floor(requested), budget.instances, Math.floor(budget.vertices / vertexCount)));\n  }\n  function integer(value, min, max, name) {\n    if (typeof value !== "number" || !Number.isInteger(value) || value < min || value > max) throw new Error("Invalid mesh " + name);\n    return value;\n  }\n  function finish(vertices, widths, indices, vertexCount, options, mode = "triangles") {\n    if (vertexCount > PACK_LIMITS.maxMeshVertices) throw new Error("Mesh exceeds the 65,536 vertex cap");\n    const requestedInstances = integer(options.instances ?? 1, 1, Number.MAX_SAFE_INTEGER, "instances");\n    return {\n      vertices,\n      widths,\n      indices,\n      vertexCount,\n      count: indices?.length ?? vertexCount,\n      requestedInstances,\n      instances: meshInstanceCount(vertexCount, requestedInstances, options.quality ?? "balanced"),\n      mode\n    };\n  }\n  function elementData(indices) {\n    return indices.some((index) => index === 65535) ? new Uint32Array(indices) : new Uint16Array(indices);\n  }\n  function buildTopology(topology, params = {}, options = {}) {\n    const data = [], indices = [];\n    const vertex = (x, y, z, nx, ny, nz, u, v) => {\n      data.push(x, y, z, nx, ny, nz, u, v);\n      return data.length / 8 - 1;\n    };\n    function patch(nx, ny, point, reverse = false) {\n      for (let y = 0; y <= ny; y++) for (let x = 0; x <= nx; x++) {\n        const u = x / nx, v = y / ny, p = point(u, v);\n        vertex(p[0], p[1], p[2], p[3], p[4], p[5], u, v);\n      }\n      for (let y = 0; y < ny; y++) for (let x = 0; x < nx; x++) {\n        const a = y * (nx + 1) + x, b = a + 1, c = a + nx + 1, d = c + 1;\n        indices.push(...reverse ? [a, c, b, b, c, d] : [a, b, c, b, d, c]);\n      }\n    }\n    if (topology === "points") {\n      const count = integer(params.count, 1, PACK_LIMITS.maxMeshInstances, "point count");\n      return finish(new Float32Array(), [], void 0, count, options, "points");\n    }\n    if (topology === "grid") {\n      const cells = params.cells;\n      if (!Array.isArray(cells) || cells.length !== 2) throw new Error("Invalid mesh grid cells");\n      const x = integer(cells[0], 1, 255, "grid x"), y = integer(cells[1], 1, 255, "grid y");\n      patch(x, y, (u, v) => [u - 0.5, 0, v - 0.5, 0, 1, 0], true);\n    } else if (topology === "billboard" || topology === "blade" || topology === "ribbon") {\n      const segments = topology === "billboard" ? 1 : integer(params.segments ?? 1, 1, 64, "segments");\n      patch(1, segments, (u, v) => [u - 0.5, v - (topology === "billboard" ? 0.5 : 0), 0, 0, 0, 1]);\n    } else if (topology === "sphere") {\n      const segments = params.segments;\n      if (!Array.isArray(segments) || segments.length !== 2) throw new Error("Invalid mesh sphere segments");\n      const lon = integer(segments[0], 3, 128, "longitude"), lat = integer(segments[1], 2, 64, "latitude");\n      patch(lon, lat, (u, v) => {\n        const phi = u * Math.PI * 2, theta = v * Math.PI;\n        const x = Math.sin(theta) * Math.cos(phi), y = Math.cos(theta), z = Math.sin(theta) * Math.sin(phi);\n        return [x * 0.5, y * 0.5, z * 0.5, x, y, z];\n      });\n    } else if (topology === "cylinder") {\n      const segments = integer(params.segments, 3, 128, "cylinder segments");\n      patch(segments, 1, (u, v) => {\n        const angle = u * Math.PI * 2, x = Math.cos(angle), z = Math.sin(angle);\n        return [x * 0.5, v - 0.5, z * 0.5, x, 0, z];\n      }, true);\n      if (params.caps !== false) for (const sign of [-1, 1]) {\n        const center = vertex(0, sign * 0.5, 0, 0, sign, 0, 0.5, 0.5);\n        for (let i = 0; i <= segments; i++) {\n          const angle = i / segments * Math.PI * 2, x = Math.cos(angle) * 0.5, z = Math.sin(angle) * 0.5;\n          vertex(x, sign * 0.5, z, 0, sign, 0, x + 0.5, z + 0.5);\n        }\n        for (let i = 0; i < segments; i++) {\n          const a = center + 1 + i, b = a + 1;\n          indices.push(...sign > 0 ? [center, b, a] : [center, a, b]);\n        }\n      }\n    } else if (topology === "box") {\n      const faces = [\n        [[1, 0, 0], [0, 0, -1], [0, 1, 0]],\n        [[-1, 0, 0], [0, 0, 1], [0, 1, 0]],\n        [[0, 1, 0], [1, 0, 0], [0, 0, -1]],\n        [[0, -1, 0], [1, 0, 0], [0, 0, 1]],\n        [[0, 0, 1], [1, 0, 0], [0, 1, 0]],\n        [[0, 0, -1], [-1, 0, 0], [0, 1, 0]]\n      ];\n      for (const [normal, axisU, axisV] of faces) {\n        const base = data.length / 8;\n        for (const [u, v] of [[0, 0], [1, 0], [0, 1], [1, 1]]) {\n          const p = normal.map((n, k) => n * 0.5 + axisU[k] * (u - 0.5) + axisV[k] * (v - 0.5));\n          vertex(p[0], p[1], p[2], normal[0], normal[1], normal[2], u, v);\n        }\n        indices.push(base, base + 1, base + 2, base + 1, base + 3, base + 2);\n      }\n    } else throw new Error("Unknown mesh topology");\n    return finish(new Float32Array(data), [3, 3, 2], elementData(indices), data.length / 8, options);\n  }\n  function checkData(file) {\n    if (!file.widths.length || file.widths.length > 8 || file.widths.some((w) => !Number.isInteger(w) || w < 1 || w > 4)) throw new Error("Invalid mesh attribute widths");\n    const stride = file.widths.reduce((sum, w) => sum + w, 0), count = file.data.length / stride;\n    if (!Number.isInteger(count) || count < 1 || file.data.some((n) => !Number.isFinite(n))) throw new Error("Invalid mesh attribute data");\n    return count;\n  }\n  function buildIndexedMesh(geometry, instances, options = {}) {\n    const count = checkData(geometry);\n    if (count > PACK_LIMITS.maxMeshVertices) throw new Error("Mesh exceeds the 65,536 vertex cap");\n    if (!geometry.indices.length || geometry.indices.length % 3 !== 0 || geometry.indices.some((i) => !Number.isInteger(i) || i < 0 || i >= count || i > 65535)) throw new Error("Invalid uint16 mesh indices");\n    const instanceCount = instances ? checkData(instances) : options.instances ?? 1;\n    const built = finish(\n      new Float32Array(geometry.data),\n      [...geometry.widths],\n      elementData(geometry.indices),\n      count,\n      { ...options, instances: instanceCount }\n    );\n    if (instances) {\n      built.instanceData = new Float32Array(instances.data);\n      built.instanceWidths = [...instances.widths];\n    }\n    return built;\n  }\n  function createMeshBuffers(context, built) {\n    let gl = context, vao = null, instances = built.instances;\n    const buffers = [];\n    function dispose() {\n      for (const b of buffers) gl.deleteBuffer(b);\n      if (vao) gl.deleteVertexArray(vao);\n      buffers.length = 0;\n      vao = null;\n    }\n    function allocate() {\n      vao = gl.createVertexArray();\n      if (!vao) throw new Error("Mesh vertex array allocation failed");\n      try {\n        let upload2 = function(target, data) {\n          const buffer = gl.createBuffer();\n          if (!buffer) throw new Error("Mesh buffer allocation failed");\n          buffers.push(buffer);\n          gl.bindBuffer(target, buffer);\n          gl.bufferData(target, data, gl.STATIC_DRAW);\n        }, attributes2 = function(data, widths, divisor) {\n          if (!widths.length) return;\n          upload2(gl.ARRAY_BUFFER, data);\n          const stride = widths.reduce((sum, w) => sum + w, 0) * 4;\n          let offset = 0;\n          for (const width of widths) {\n            gl.enableVertexAttribArray(location);\n            gl.vertexAttribPointer(location, width, gl.FLOAT, false, stride, offset);\n            gl.vertexAttribDivisor(location, divisor);\n            location++;\n            offset += width * 4;\n          }\n        };\n        var upload = upload2, attributes = attributes2;\n        gl.bindVertexArray(vao);\n        let location = 0;\n        attributes2(built.vertices, built.widths, 0);\n        if (built.instanceData) attributes2(built.instanceData, built.instanceWidths, 1);\n        if (built.indices) upload2(gl.ELEMENT_ARRAY_BUFFER, built.indices);\n      } catch (error) {\n        dispose();\n        throw error;\n      } finally {\n        gl.bindVertexArray(null);\n        gl.bindBuffer(gl.ARRAY_BUFFER, null);\n      }\n    }\n    allocate();\n    return {\n      get vao() {\n        if (!vao) throw new Error("Mesh buffers are disposed");\n        return vao;\n      },\n      buffers,\n      get mode() {\n        return built.mode === "points" ? gl.POINTS : gl.TRIANGLES;\n      },\n      count: built.count,\n      get indexType() {\n        return built.indices instanceof Uint32Array ? gl.UNSIGNED_INT : built.indices ? gl.UNSIGNED_SHORT : null;\n      },\n      get instances() {\n        return instances;\n      },\n      setQuality(quality) {\n        instances = meshInstanceCount(built.vertexCount, built.requestedInstances, quality);\n      },\n      dispose,\n      onContextLost() {\n        buffers.length = 0;\n        vao = null;\n      },\n      rebuild(restored = gl) {\n        buffers.length = 0;\n        vao = null;\n        gl = restored;\n        allocate();\n      }\n    };\n  }\n\n  // src/shader-pack/sim/lens-water-state.ts\n  var LENS_R = 0.5;\n  var EMERGE_DECAY = 2.2;\n  var PLUNGE_DECAY = 1.8;\n  var ACTIVE_EPS = 1e-3;\n  var ZONES = Object.freeze({ underwater: [0, 0.08], meniscus: [0.08, 0.28], ocean: [0.3, 1] });\n  function zoneOf(camY) {\n    return camY < -LENS_R ? "underwater" : camY <= LENS_R ? "meniscus" : "ocean";\n  }\n  var ss2 = (a, b, x) => {\n    const t = Math.min(1, Math.max(0, (x - a) / (b - a)));\n    return t * t * (3 - 2 * t);\n  };\n  function cameraInto(camY, out) {\n    const deep = ss2(0, 1.6, -camY);\n    const pitch = 0.42 * ss2(0.12, 1, deep);\n    const fov = 1 + 0.25 * deep;\n    const tilt = 0.14 * ss2(LENS_R, 5, camY);\n    out[0] = pitch;\n    out[1] = fov;\n    out[2] = tilt;\n    out[3] = LENS_R;\n  }\n  var envelope = (age, T) => 1 - ss2(0, T, age);\n  function createBreachState(options = {}) {\n    const emergeDecay = options.emergeDecay ?? EMERGE_DECAY;\n    const plungeDecay = options.plungeDecay ?? PLUNGE_DECAY;\n    const s = {\n      camY: -1.6,\n      vel: 0,\n      emergeAge: Infinity,\n      emergeAmp: 0,\n      emergeSeed: 0,\n      plungeAge: Infinity,\n      plungeAmp: 0,\n      plungeSeed: 0,\n      events: 0,\n      primed: false\n    };\n    const out = { breach: [0, 0, 0, 0], timers: [0, 0, 0, 0], camera: [0, 1, 0, LENS_R], zone: "underwater", camY: 0 };\n    const energy = (age, amp, T) => Number.isFinite(age) ? amp * envelope(age, T) : 0;\n    const emergeEnergy = () => energy(s.emergeAge, s.emergeAmp, emergeDecay);\n    const plungeEnergy = () => energy(s.plungeAge, s.plungeAmp, plungeDecay);\n    const amplitude = (v) => Math.min(1, 0.62 + 0.38 * Math.min(1, Math.abs(v) / 4));\n    function trigger(kind, v) {\n      s.events++;\n      if (kind === "emerge") {\n        s.emergeAmp = Math.max(emergeEnergy(), amplitude(v));\n        s.emergeAge = 0;\n        s.emergeSeed = (s.emergeSeed + 0.618034) % 1;\n        s.plungeAmp *= 0.35;\n      } else {\n        s.plungeAmp = Math.max(plungeEnergy(), amplitude(v));\n        s.plungeAge = 0;\n        s.plungeSeed = (s.plungeSeed + 0.381966) % 1;\n        s.emergeAmp = 0;\n      }\n    }\n    function snapshot() {\n      const e = emergeEnergy(), p = plungeEnergy();\n      out.breach[0] = s.camY;\n      out.breach[1] = e;\n      out.breach[2] = p;\n      out.breach[3] = s.vel;\n      out.timers[0] = Number.isFinite(s.emergeAge) ? s.emergeAge : 1e3;\n      out.timers[1] = Number.isFinite(s.plungeAge) ? s.plungeAge : 1e3;\n      out.timers[2] = s.emergeSeed;\n      out.timers[3] = s.plungeSeed;\n      cameraInto(s.camY, out.camera);\n      out.zone = zoneOf(s.camY);\n      out.camY = s.camY;\n      return out;\n    }\n    return {\n      // Advance by dt seconds toward the engine-derived camera height. Returns a reused object.\n      update(camY, dt) {\n        const step = Math.min(0.25, Math.max(0, Number(dt) || 0));\n        const y = camY;\n        if (s.primed && step > 0) {\n          const v = (y - s.camY) / step;\n          s.vel += (v - s.vel) * (1 - Math.exp(-step / 0.08));\n          if (s.camY < 0 && y >= 0) trigger("emerge", v);\n          else if (s.camY > 0 && y <= 0) trigger("plunge", v);\n        } else if (s.primed && y !== s.camY) {\n          if (s.camY < 0 && y >= 0) trigger("emerge", 0);\n          else if (s.camY > 0 && y <= 0) trigger("plunge", 0);\n        }\n        if (Number.isFinite(s.emergeAge)) s.emergeAge += step;\n        if (Number.isFinite(s.plungeAge)) s.plungeAge += step;\n        if (step > 0 && Math.abs(y - s.camY) < 1e-9) s.vel *= Math.exp(-step / 0.08);\n        s.camY = y;\n        s.primed = true;\n        return snapshot();\n      },\n      // Deterministic pose for captures and tests: place the camera and age the\n      // last breach without replaying the scroll.\n      pose({ camY = s.camY, emergeAge, plungeAge, emergeAmp = 1, plungeAmp = 1, vel = 0 } = {}) {\n        s.camY = camY;\n        s.emergeSeed = s.plungeSeed = 0;\n        s.vel = vel;\n        s.primed = true;\n        s.emergeAge = emergeAge ?? Infinity;\n        s.emergeAmp = emergeAge === void 0 ? 0 : emergeAmp;\n        s.plungeAge = plungeAge ?? Infinity;\n        s.plungeAmp = plungeAge === void 0 ? 0 : plungeAmp;\n        return snapshot();\n      },\n      reset(camY = -1.6) {\n        Object.assign(s, { camY, vel: 0, emergeAge: Infinity, emergeAmp: 0, plungeAge: Infinity, plungeAmp: 0, primed: false });\n        return snapshot();\n      },\n      isActive: () => emergeEnergy() > ACTIVE_EPS || plungeEnergy() > ACTIVE_EPS,\n      get events() {\n        return s.events;\n      },\n      snapshot,\n      save: () => ({ ...s }),\n      restore(saved) {\n        Object.assign(s, saved);\n        return snapshot();\n      }\n    };\n  }\n\n  // src/shader-pack/sim/lens-water-v3.ts\n  var smoothstep2 = (a, b, x) => {\n    const t = Math.min(1, Math.max(0, (x - a) / (b - a)));\n    return t * t * (3 - 2 * t);\n  };\n  var lineOf = (camY) => 0.5 - 0.5 * camY / LENS_R;\n  function createLensWaterV3(gl) {\n    const breach = createBreachState(), water = createLensWaterSim();\n    const frameCounters = { drawCalls: 0, waterUploads: 0 };\n    let waterGL = createLensWaterGL(gl), context = gl, lost = false;\n    let width = 0, height = 0, emergeAge = 1e3, plungeAge = 1e3;\n    let held = false, poseDirty = false, savedKey = null;\n    let captureAge = 1e3, captureSeed = 0, captureAspect = 1, captureY = -1.6;\n    let trailDirty = false;\n    const uniforms = {\n      uBreach: new Float32Array(4),\n      uBreachT: new Float32Array(4),\n      uWater: new Float32Array([0, 0, 0, 1]),\n      uWaterTex: new Float32Array([1, 1, ISO, 1])\n    };\n    function key(age, seed, aspect, y) {\n      return age < 100 && y > 0 ? `${age}|${seed}|${aspect.toFixed(4)}|${lineOf(y).toFixed(4)}` : "";\n    }\n    function appliedKey() {\n      return savedKey ?? (held ? key(captureAge, captureSeed, captureAspect, captureY) : "");\n    }\n    function preparePose() {\n      const u = breach.snapshot();\n      poseDirty = key(u.timers[0], u.timers[2], width / height, u.camY) !== appliedKey();\n    }\n    function pack() {\n      const u = breach.snapshot();\n      uniforms.uBreach.set(u.breach);\n      uniforms.uBreachT.set(u.timers);\n      const wet = water.isWet(), w = uniforms.uWater, tex = uniforms.uWaterTex;\n      if (wet) {\n        const t = water.time, info = waterGL.info();\n        w[0] = t;\n        w[1] = 1;\n        w[2] = 0.8 * (1 - smoothstep2(0.15, HAZE_T, t));\n        w[3] = info[2];\n        tex[0] = info[0];\n        tex[1] = info[1];\n        tex[2] = ISO;\n        tex[3] = info[3];\n      } else {\n        w[0] = w[1] = w[2] = 0;\n        w[3] = 1;\n        tex[0] = tex[1] = tex[3] = 1;\n        tex[2] = ISO;\n      }\n    }\n    function render(line) {\n      if (lost || !water.isWet()) return;\n      if (trailDirty) {\n        waterGL.clearTrail();\n        waterGL.restampAll();\n        trailDirty = false;\n      }\n      waterGL.render(water, line, frameCounters);\n    }\n    pack();\n    return {\n      id: "lens-water-v3",\n      uniforms,\n      frameCounters,\n      ensure(w, h) {\n        if (!(w > 0 && h > 0 && Number.isFinite(w) && Number.isFinite(h))) throw new RangeError("invalid lens water dimensions");\n        width = w;\n        height = h;\n        water.prepare(w / h);\n        if (!lost) waterGL.ensure(w, h);\n        preparePose();\n        pack();\n      },\n      step(input) {\n        frameCounters.drawCalls = frameCounters.waterUploads = 0;\n        if (input.width !== width || input.height !== height || !width || !height) {\n          throw new Error("ensure lens water dimensions before step");\n        }\n        const u = input.hold ? breach.snapshot() : breach.update(input.camY, input.dtSeconds);\n        const eAge = u.timers[0], pAge = u.timers[1], line = lineOf(u.camY), aspect = width / height;\n        if (input.hold) {\n          const on = eAge < 100 && u.camY > 0;\n          if (held ? poseDirty : on) {\n            if (on) water.advanceTo(eAge, u.timers[2], aspect, line, u.breach[1] > 0 ? 1 : 0);\n            else water.clear();\n            waterGL.restampAll();\n          }\n          held = true;\n          poseDirty = false;\n          savedKey = null;\n          captureAge = eAge;\n          captureSeed = u.timers[2];\n          captureAspect = aspect;\n          captureY = u.camY;\n        } else {\n          held = false;\n          poseDirty = false;\n          savedKey = null;\n          if (pAge < plungeAge || u.camY < -0.05) water.clear();\n          else if (eAge < emergeAge) {\n            water.reset(u.timers[2], aspect, Math.max(0.62, u.breach[1]));\n            if (!lost) waterGL.clearTrail();\n            else trailDirty = true;\n          } else if (water.isWet()) water.step(input.dtSeconds, line);\n        }\n        emergeAge = eAge;\n        plungeAge = pAge;\n        render(line);\n        pack();\n      },\n      publish(bank) {\n        const u = breach.snapshot();\n        bank.set("breachActive", Number(breach.isActive()));\n        bank.set("lensWet", Number(water.isWet()));\n        bank.set("emergeEnergy", u.breach[1]);\n        bank.set("plungeEnergy", u.breach[2]);\n        bank.set("camTilt", u.camera[2]);\n      },\n      outputTexture(name) {\n        return lost ? null : waterGL.textures[name === "field" ? 0 : 1];\n      },\n      isActive: () => breach.isActive() || water.isWet(),\n      pose(input) {\n        breach.pose(input);\n        preparePose();\n        pack();\n      },\n      advanceTo(age, seed, aspect, lineY, amp = 1) {\n        water.advanceTo(age, seed, aspect, lineY, amp);\n        trailDirty = true;\n        render(lineY);\n        pack();\n      },\n      snapshot() {\n        return { id: "lens-water-v3", breach: breach.save(), water: water.snapshot(), emergeAge, plungeAge, poseKey: appliedKey() };\n      },\n      restore(saved) {\n        breach.restore(saved.breach);\n        water.restore(saved.water);\n        emergeAge = saved.emergeAge;\n        plungeAge = saved.plungeAge;\n        savedKey = saved.poseKey;\n        held = saved.poseKey !== "";\n        preparePose();\n        trailDirty = true;\n        pack();\n      },\n      onContextLost() {\n        lost = true;\n        waterGL.onContextLost();\n      },\n      onContextRestored(next = context) {\n        context = next;\n        waterGL = createLensWaterGL(context);\n        lost = false;\n        if (width && height) waterGL.ensure(width, height);\n        trailDirty = true;\n        render(lineOf(breach.snapshot().camY));\n        pack();\n      },\n      estimateBytes: (w, h) => waterGL.estimateBytes(w, h),\n      dispose() {\n        if (!lost) waterGL.dispose();\n        water.clear();\n        breach.reset();\n        pack();\n      }\n    };\n  }\n\n  // src/shader-pack/engine-resources.ts\n  function targetSignature(plan) {\n    return JSON.stringify([\n      plan.scale,\n      plan.simWidth,\n      plan.simHeight,\n      plan.targets.map((t) => [t.name, t.spec, t.width, t.height, t.format])\n    ]);\n  }\n  function uploadPackTextures(gl, source, into) {\n    for (const [name, spec] of Object.entries(source.manifest.textures ?? {})) {\n      const texture = gl.createTexture();\n      if (!texture) throw new Error("Pack texture allocation failed: " + spec.file);\n      into.set(name, texture);\n      const image = source.images[spec.file];\n      if (!image) throw new Error("Decoded pack texture missing: " + spec.file);\n      gl.bindTexture(gl.TEXTURE_2D, texture);\n      gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, gl.RGBA, gl.UNSIGNED_BYTE, image);\n      const nearest = spec.filter === "nearest";\n      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, spec.mipmap ? nearest ? gl.NEAREST_MIPMAP_NEAREST : gl.LINEAR_MIPMAP_LINEAR : nearest ? gl.NEAREST : gl.LINEAR);\n      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, nearest ? gl.NEAREST : gl.LINEAR);\n      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, spec.wrap === "repeat" ? gl.REPEAT : gl.CLAMP_TO_EDGE);\n      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, spec.wrap === "repeat" ? gl.REPEAT : gl.CLAMP_TO_EDGE);\n      if (spec.mipmap) gl.generateMipmap(gl.TEXTURE_2D);\n      if (gl.getError() !== gl.NO_ERROR) throw new Error("Pack texture upload failed: " + spec.file);\n    }\n  }\n  function fullscreen() {\n    return {\n      vertices: new Float32Array([-1, -1, 3, -1, -1, 3]),\n      widths: [2],\n      vertexCount: 3,\n      count: 3,\n      instances: 1,\n      requestedInstances: 1,\n      mode: "triangles"\n    };\n  }\n  function allocateResources(gl, source, plan, quality, old) {\n    let targets = null, quad = null, sim = null;\n    const meshes = /* @__PURE__ */ new Map(), textures2 = /* @__PURE__ */ new Map();\n    try {\n      targets = old && targetSignature(old.targets.plan) === targetSignature(plan) ? old.targets : createTargetSet(gl, plan);\n      quad = createMeshBuffers(gl, fullscreen());\n      for (const p of source.manifest.passes) {\n        if (p.type !== "mesh") continue;\n        const built = p.topology === "indexed" ? buildIndexedMesh(\n          JSON.parse(source.text[p.geometry]),\n          p.instanceData ? JSON.parse(source.text[p.instanceData]) : void 0,\n          { quality, instances: p.instances }\n        ) : buildTopology(p.topology, p.topologyParams, { quality, instances: p.instances });\n        meshes.set(p.id, createMeshBuffers(gl, built));\n      }\n      uploadPackTextures(gl, source, textures2);\n      const preset = simId(source.manifest);\n      if (preset) {\n        sim = old?.sim?.id === preset ? old.sim : createLensWaterV3(gl);\n        if (sim !== old?.sim) sim.ensure(targets.plan.simWidth, targets.plan.simHeight);\n      }\n      if (gl.getError() !== gl.NO_ERROR) throw new Error("Pack resource allocation failed");\n      return { targets, meshes, quad, textures: textures2, sim };\n    } catch (error) {\n      for (const mesh2 of meshes.values()) mesh2.dispose();\n      quad?.dispose();\n      for (const texture of textures2.values()) gl.deleteTexture(texture);\n      if (targets && targets !== old?.targets) targets.dispose();\n      if (sim && sim !== old?.sim) sim.dispose();\n      throw error;\n    }\n  }\n  function simId(manifest) {\n    return manifest.passes.find((p) => p.type === "sim")?.preset ?? null;\n  }\n  function disposeResources(gl, resources, keep = null) {\n    for (const mesh2 of resources.meshes.values()) mesh2.dispose();\n    resources.quad.dispose();\n    for (const texture of resources.textures.values()) gl.deleteTexture(texture);\n    if (resources.targets !== keep?.targets) resources.targets.dispose();\n    if (resources.sim !== keep?.sim) resources.sim?.dispose();\n  }\n\n  // src/shader-pack/signals.ts\n  var SignalBank = class {\n    slots;\n    values;\n    states = [];\n    dtSlot;\n    constructor(manifest, extraSimSignalNames = []) {\n      const slots = /* @__PURE__ */ new Map();\n      const defaults = [];\n      const add = (name, value = 0) => {\n        const existing = slots.get(name);\n        if (existing !== void 0) return existing;\n        const index = slots.size;\n        slots.set(name, index);\n        defaults.push(value);\n        return index;\n      };\n      for (const name of ENGINE_IDENTIFIERS) add(name);\n      for (const [name, param] of Object.entries(manifest.params ?? {})) {\n        if (param.type === "float" || param.type === "int" || param.type === "bool") {\n          add(name, Number(param.default));\n        }\n      }\n      for (const pass of manifest.passes) {\n        if (pass.type === "sim") for (const name of SIM_PRESETS[pass.preset].signals) add(name);\n      }\n      for (const name of extraSimSignalNames) add(name);\n      for (const spec of manifest.signals ?? []) {\n        const source = spec.type === "edge" ? spec.input : spec.type === "latch" ? spec.trigger : spec.type === "spring" ? spec.target : spec.expr;\n        const program = compileExpression(source, slots);\n        const slot = add(spec.name);\n        const epochSlot = spec.type === "edge" ? add(spec.name + "_epoch") : -1;\n        this.states.push({ spec, slot, epochSlot, program, previous: 0, primed: false, remaining: 0, velocity: 0 });\n      }\n      this.slots = slots;\n      this.values = new Float64Array(defaults);\n      this.dtSlot = this.slot("dt");\n    }\n    slot(name) {\n      const slot = this.slots.get(name);\n      if (slot === void 0) throw new RangeError("unknown signal identifier: " + name);\n      return slot;\n    }\n    get(nameOrSlot) {\n      return this.values[typeof nameOrSlot === "string" ? this.slot(nameOrSlot) : nameOrSlot];\n    }\n    /** Host inputs: engine identifiers, scalar params and sim-published values. */\n    set(nameOrSlot, value) {\n      const slot = typeof nameOrSlot === "string" ? this.slot(nameOrSlot) : nameOrSlot;\n      if (!Number.isInteger(slot) || slot < 0 || slot >= this.values.length) throw new RangeError("invalid signal slot");\n      this.values[slot] = Number.isFinite(value) ? value : 0;\n    }\n    compile(source) {\n      return compileExpression(source, this.slots);\n    }\n    evaluate(program) {\n      return evaluateExpression(program, this.values);\n    }\n    step(dtSeconds) {\n      const dt = Number.isFinite(dtSeconds) ? Math.max(0, dtSeconds) : 0;\n      this.values[this.dtSlot] = dt;\n      for (const state of this.states) {\n        const spec = state.spec, input = this.evaluate(state.program);\n        let value = input;\n        if (spec.type === "edge") {\n          const rising = state.primed && state.previous < spec.threshold && input >= spec.threshold;\n          const falling = state.primed && state.previous > spec.threshold && input <= spec.threshold;\n          const direction = spec.direction ?? "rising";\n          value = Number(direction === "both" ? rising || falling : direction === "rising" ? rising : falling);\n          if (value) this.values[state.epochSlot] = this.values[state.epochSlot] + 1;\n        } else if (spec.type === "latch") {\n          if (input !== 0 && state.previous === 0) state.remaining = spec.durationMs / 1e3;\n          else state.remaining = Math.max(0, state.remaining - dt);\n          value = Number(state.remaining > 1e-12);\n        } else if (spec.type === "spring" && dt === 0) {\n          value = this.values[state.slot];\n        } else if (spec.type === "spring") {\n          const w = 2 * Math.PI * spec.frequencyHz, z = spec.damping ?? 1;\n          const x = this.values[state.slot] - input, v = state.velocity;\n          let next, velocity;\n          if (z === 1) {\n            const e = Math.exp(-w * dt), b = v + w * x;\n            next = (x + b * dt) * e;\n            velocity = (v - w * b * dt) * e;\n          } else if (z < 1) {\n            const a = z * w, b = w * Math.sqrt(1 - z * z);\n            const e = Math.exp(-a * dt), c = Math.cos(b * dt), s = Math.sin(b * dt);\n            next = e * (x * c + (v + a * x) * s / b);\n            velocity = e * (v * c - (a * v + w * w * x) * s / b);\n          } else {\n            const root = Math.sqrt(z * z - 1), r1 = -w / (z + root), r2 = -w * (z + root);\n            const c1 = (v - r2 * x) / (r1 - r2), c2 = x - c1;\n            const e1 = Math.exp(r1 * dt), e2 = Math.exp(r2 * dt);\n            next = c1 * e1 + c2 * e2;\n            velocity = r1 * c1 * e1 + r2 * c2 * e2;\n          }\n          value = input + next;\n          state.velocity = velocity;\n        }\n        this.values[state.slot] = value;\n        state.previous = input;\n        state.primed = true;\n      }\n    }\n    /** Hot-reload operations allocate off the frame path. Engine/sim inputs stay host-owned. */\n    snapshot() {\n      return { signals: this.states.map((s) => ({\n        name: s.spec.name,\n        type: s.spec.type,\n        value: this.values[s.slot],\n        epoch: s.epochSlot < 0 ? 0 : this.values[s.epochSlot],\n        previous: s.previous,\n        primed: s.primed,\n        remaining: s.remaining,\n        velocity: s.velocity\n      })) };\n    }\n    restore(snapshot) {\n      for (const state of this.states) {\n        const old = snapshot.signals.find((s) => s.name === state.spec.name && s.type === state.spec.type);\n        if (!old) continue;\n        this.values[state.slot] = old.value;\n        if (state.epochSlot >= 0) this.values[state.epochSlot] = old.epoch;\n        state.previous = old.previous;\n        state.primed = old.primed;\n        state.remaining = old.remaining;\n        state.velocity = old.velocity;\n      }\n    }\n  };\n\n  // src/shader-pack/governor.ts\n  var GOVERNOR_SAMPLES = 8;\n  var GOVERNOR_PRESSURE_RATIO = 1.1;\n  var GOVERNOR_HEALTHY_RATIO = 0.65;\n  var GOVERNOR_HEALTHY_MS = 1e4;\n  var GOVERNOR_DOWN_COOLDOWN_MS = 1e3;\n  var LEVELS = ["low", "balanced", "high"];\n  function createQualityGovernor(hooks) {\n    const samples = new Float64Array(GOVERNOR_SAMPLES);\n    let cursor = 0, filled = 0, sum = 0, healthySince = null;\n    let previous = null, lastDown = -Infinity;\n    function reset() {\n      samples.fill(0);\n      cursor = filled = sum = 0;\n      healthySince = previous = null;\n    }\n    function down(now, budgetPressure = false) {\n      healthySince = null;\n      const index = LEVELS.indexOf(hooks.quality());\n      if (index > 0 && (budgetPressure || now - lastDown >= GOVERNOR_DOWN_COOLDOWN_MS)) {\n        hooks.setQuality(LEVELS[index - 1]);\n        lastDown = now;\n        reset();\n      }\n    }\n    return {\n      reset() {\n        reset();\n        lastDown = -Infinity;\n      },\n      plan(plan, now) {\n        if (plan.overBudget) down(now, true);\n      },\n      observe(milliseconds, budget, now) {\n        const ratio = Math.max(0, milliseconds) / budget;\n        sum -= samples[cursor];\n        samples[cursor] = ratio;\n        sum += ratio;\n        cursor = (cursor + 1) % GOVERNOR_SAMPLES;\n        filled = Math.min(GOVERNOR_SAMPLES, filled + 1);\n        if (filled === GOVERNOR_SAMPLES && sum / filled > GOVERNOR_PRESSURE_RATIO) {\n          down(now);\n          return;\n        }\n        if (ratio > GOVERNOR_HEALTHY_RATIO || previous !== null && now - previous > Math.max(1e3, budget * 3)) healthySince = null;\n        previous = now;\n        if (ratio > GOVERNOR_HEALTHY_RATIO) return;\n        healthySince ??= now;\n        if (now - healthySince < GOVERNOR_HEALTHY_MS) return;\n        const index = LEVELS.indexOf(hooks.quality()), higher = LEVELS[index + 1];\n        if (higher && hooks.fits(higher)) {\n          hooks.setQuality(higher);\n          reset();\n        }\n      }\n    };\n  }\n\n  // src/shader-pack/watchdog.ts\n  var WATCHDOG_SLOW_MS = 200;\n  var WATCHDOG_SLOW_FRAMES = 3;\n  var WATCHDOG_QUERY_COUNT = 4;\n  var WATCHDOG_RESTORE_WINDOW_MS = 6e4;\n  function createFrameWatchdog(gl, now, hooks) {\n    let revision = null, lost = false, blocked = false, initialized = false;\n    let extension2 = null, active = null;\n    const pool = [];\n    let slow = 0, serial = 0, lastMeasured = 0, restoreAt = null;\n    function counters() {\n      slow = serial = lastMeasured = 0;\n      restoreAt = null;\n    }\n    function discard() {\n      for (const sample of pool) sample.pending = false;\n      active = null;\n      slow = 0;\n      lastMeasured = serial;\n    }\n    function stop() {\n      if (blocked) return;\n      if (!lost) for (const sample of pool) gl.deleteQuery(sample.query);\n      pool.length = 0;\n      active = null;\n      extension2 = null;\n      initialized = false;\n      blocked = true;\n    }\n    function initialize() {\n      if (initialized) return;\n      initialized = true;\n      extension2 = gl.getExtension("EXT_disjoint_timer_query_webgl2");\n      if (!extension2) return;\n      for (let i = 0; i < WATCHDOG_QUERY_COUNT; i++) {\n        const query = gl.createQuery();\n        if (!query) break;\n        pool.push({ query, pending: false, extra: 0, budget: 0, serial: 0 });\n      }\n      if (!pool.length) extension2 = null;\n    }\n    function measure(ms, budget, sequence) {\n      if (sequence !== lastMeasured + 1) slow = 0;\n      lastMeasured = sequence;\n      slow = ms > WATCHDOG_SLOW_MS ? slow + 1 : 0;\n      if (slow >= WATCHDOG_SLOW_FRAMES) {\n        stop();\n        hooks.quarantine("slow-frames");\n        return;\n      }\n      hooks.measured(ms, budget);\n    }\n    function poll() {\n      if (!extension2) return true;\n      if (gl.getParameter(extension2.GPU_DISJOINT_EXT)) {\n        discard();\n        return false;\n      }\n      for (; ; ) {\n        let oldest = null;\n        for (const sample of pool) if (sample.pending && (!oldest || sample.serial < oldest.serial)) oldest = sample;\n        if (!oldest || !gl.getQueryParameter(oldest.query, gl.QUERY_RESULT_AVAILABLE)) return true;\n        const ms = Number(gl.getQueryParameter(oldest.query, gl.QUERY_RESULT)) / 1e6 + oldest.extra;\n        oldest.pending = false;\n        measure(ms, oldest.budget, oldest.serial);\n        if (blocked) return false;\n      }\n    }\n    return {\n      bind(identity) {\n        if (identity === revision) return;\n        revision = identity;\n        counters();\n        discard();\n        if (revision && !lost && !blocked) initialize();\n      },\n      begin(budget) {\n        if (!revision || lost || blocked) return;\n        initialize();\n        const valid = poll();\n        if (blocked) return;\n        serial++;\n        if (!extension2 || !valid) return;\n        active = null;\n        for (const sample of pool) if (!sample.pending) {\n          active = sample;\n          break;\n        }\n        if (active) {\n          active.serial = serial;\n          active.budget = budget;\n          gl.beginQuery(extension2.TIME_ELAPSED_EXT, active.query);\n        }\n      },\n      end(wallMilliseconds, extra, budget) {\n        if (!revision || lost || blocked) return;\n        if (extension2) {\n          if (active) {\n            gl.endQuery(extension2.TIME_ELAPSED_EXT);\n            active.extra = extra;\n            active.pending = true;\n            active = null;\n          }\n        } else measure(wallMilliseconds, budget, serial);\n      },\n      quarantine: stop,\n      contextLost() {\n        if (lost) return;\n        lost = true;\n        active = null;\n        pool.length = 0;\n        extension2 = null;\n        initialized = false;\n        slow = 0;\n        if (revision && restoreAt !== null && now() - restoreAt <= WATCHDOG_RESTORE_WINDOW_MS) {\n          stop();\n          hooks.quarantine("context-loss");\n        }\n      },\n      contextRestored() {\n        if (!lost) return;\n        lost = false;\n        if (revision) {\n          restoreAt = now();\n          if (!blocked) initialize();\n        }\n      },\n      reset() {\n        blocked = false;\n        counters();\n        discard();\n        if (revision && !lost) initialize();\n      },\n      dispose() {\n        if (!lost && !blocked) for (const sample of pool) gl.deleteQuery(sample.query);\n        pool.length = 0;\n        active = null;\n        revision = null;\n      }\n    };\n  }\n\n  // src/shader-pack/engine.ts\n  var internals = /* @__PURE__ */ new WeakMap();\n  function targetOf(pass) {\n    const p = pass.spec;\n    return "target" in p && p.target !== "screen" ? p.target ?? null : null;\n  }\n  function promotedMipmap(target) {\n    if (target.spec.pingPong) target.swap();\n    target.regenerateMipmap();\n    if (target.spec.pingPong) target.swap();\n  }\n  function createShaderPackEngine(gl, options) {\n    const now = options.now ?? (() => performance.now()), sky2 = options.sky ?? null;\n    let active = null, pending = null;\n    let quality = options.quality ?? "balanced", lost = false, quarantined = false, disposed = false;\n    let width = 1, height = 1, lastTime = null, heldPose = null, heldTime = 0;\n    let contextLosses = 0, skyNeedsRestore = false;\n    const listeners = /* @__PURE__ */ new Set();\n    const frameObservers = /* @__PURE__ */ new Set();\n    const cameraFrame = cameraInput(), lighting = reusableLighting();\n    const simInput = { camY: 0, dtSeconds: 0, timeSeconds: 0, width: 1, height: 1, hold: false };\n    const pendingCadence = { active: true, fps: 30 };\n    const stats = {\n      id: null,\n      layer: null,\n      rev: null,\n      quality,\n      scale: null,\n      bytes: 0,\n      frames: 0,\n      passesRun: 0,\n      drawCalls: 0,\n      simPasses: 0,\n      waterUploads: 0,\n      lastFrameMs: 0,\n      pending: false,\n      quarantined: false,\n      issues: []\n    };\n    function emit(event) {\n      for (const listener of listeners) {\n        try {\n          listener(event);\n        } catch {\n        }\n      }\n    }\n    function cleanState() {\n      gl.bindVertexArray(null);\n      gl.bindBuffer(gl.ARRAY_BUFFER, null);\n      gl.bindFramebuffer(gl.FRAMEBUFFER, null);\n      gl.bindRenderbuffer(gl.RENDERBUFFER, null);\n      gl.depthMask(true);\n      gl.colorMask(true, true, true, true);\n      gl.blendEquation(gl.FUNC_ADD);\n      gl.disable(gl.BLEND);\n      gl.disable(gl.CULL_FACE);\n      gl.disable(gl.DEPTH_TEST);\n      gl.disable(gl.SCISSOR_TEST);\n      gl.activeTexture(gl.TEXTURE0);\n    }\n    function updateStats() {\n      stats.id = active?.source.id ?? null;\n      stats.layer = active?.source.layer ?? null;\n      stats.rev = active?.source.rev ?? null;\n      stats.quality = quality;\n      stats.scale = active?.resources.targets.plan.scale ?? null;\n      stats.bytes = active?.resources.targets.bytes ?? 0;\n      stats.pending = !!pending;\n      stats.quarantined = quarantined;\n    }\n    function report(source, issues) {\n      stats.issues = issues;\n      emit({ type: "error", id: source.id, layer: source.layer, rev: source.rev, issues });\n      return { ok: false, id: source.id, layer: source.layer, rev: source.rev, issues };\n    }\n    function abortPending() {\n      if (!pending) return;\n      const old = pending;\n      pending = null;\n      if (!lost) old.load.transaction.abort();\n      old.resolve({ ok: false, superseded: true });\n      updateStats();\n    }\n    function passIssues(revision) {\n      return revision.source.manifest.passes.flatMap((spec) => {\n        const message = passInputOverflow(gl, spec);\n        return message ? [{ code: "budget", pass: spec.id, message }] : [];\n      });\n    }\n    function executors(revision) {\n      return revision.source.manifest.passes.map((spec) => {\n        const p = revision.programs.get(spec.id);\n        return createPassExecutor(gl, spec, revision.bank, {\n          program: p?.handle ?? void 0,\n          frag: p?.frag,\n          vert: p?.vert,\n          layout: revision.layout,\n          mesh: revision.resources.meshes.get(spec.id) ?? revision.resources.quad\n        });\n      });\n    }\n    function buildRevision(load, resources) {\n      const manifest = load.source.manifest, bank = new SignalBank(manifest), camera = new PackCamera(options.slot, manifest.camera);\n      const sameId = active?.source.id === load.source.id ? active : null;\n      if (sameId) {\n        bank.restore(sameId.bank.snapshot());\n        camera.restore(sameId.camera.snapshot());\n      }\n      resources.sim?.publish(bank);\n      if (heldPose) camera.setSourceOverride(heldPose.elevation);\n      const data = {\n        time: 0,\n        dt: 0,\n        frame: stats.frames,\n        timeOfDay: 0,\n        season: 0,\n        environment: null,\n        lighting,\n        projection: [0, 0, 0, 0],\n        width,\n        height,\n        dpr: 1,\n        quality: QUALITY_VALUE[quality],\n        camera: camera.uniforms,\n        params: Object.fromEntries(Object.entries(manifest.params ?? {}).map(([n, p]) => [n, p.default])),\n        simUniforms: resources.sim?.uniforms ?? {},\n        sky: null\n      };\n      const skyPass = manifest.passes.find((p) => p.type === "ws-sky");\n      const precip = manifest.passes.some((p) => p.type === "ws-precip");\n      const skySpec = skyPass || precip ? { sky: skyPass ? { profile: skyPass.profile, layers: skyPass.layers } : null, precip } : null;\n      if (sameId && JSON.stringify(sameId.skySpec) === JSON.stringify(skySpec)) data.sky = sameId.context.data.sky;\n      const context = {\n        frame: null,\n        data,\n        targets: resources.targets,\n        textures: resources.textures,\n        sim: resources.sim,\n        sky: sky2,\n        now,\n        view: null\n      };\n      const revision = {\n        source: load.source,\n        programs: load.programs,\n        layout: load.layout,\n        resources,\n        bank,\n        camera,\n        cadence: new PackCadence(bank, manifest.cadence),\n        passes: [],\n        simIndex: manifest.passes.findIndex((p) => p.type === "sim"),\n        requestedWidth: width,\n        requestedHeight: height,\n        reads: [],\n        gates: new Uint8Array(manifest.passes.length),\n        mipmaps: [],\n        context,\n        skySpec\n      };\n      context.view = { frame: null, camera: camera.uniforms, environment: null };\n      revision.passes = executors(revision);\n      for (const [name, target] of Object.entries(manifest.targets ?? {})) {\n        revision.mipmaps.push({ name, expression: typeof target.mipmap === "string" ? bank.compile(target.mipmap) : !!target.mipmap, dirty: false });\n      }\n      revision.reads = revision.passes.map((p) => {\n        const refs = "inputs" in p.spec ? Object.values(p.spec.inputs ?? {}) : [];\n        return revision.mipmaps.flatMap((mip, i) => refs.some((ref) => ref === "target:" + mip.name || ref === "target:" + mip.name + ":prev") ? [i] : []);\n      });\n      if (sameId) transferLifecycles(sameId, revision);\n      return revision;\n    }\n    function transferLifecycles(old, next) {\n      const changedTargets = /* @__PURE__ */ new Set();\n      if (old.resources.targets !== next.resources.targets) for (const name of next.resources.targets.targets.keys()) changedTargets.add(name);\n      const paramsChanged = JSON.stringify(old.source.manifest.params) !== JSON.stringify(next.source.manifest.params);\n      const derivationChanged = JSON.stringify(old.source.manifest.camera) !== JSON.stringify(next.source.manifest.camera) || JSON.stringify(old.source.manifest.signals) !== JSON.stringify(next.source.manifest.signals);\n      for (const pass of next.passes) {\n        const prev = old.passes.find((p) => p.spec.id === pass.spec.id);\n        let changed = !prev || paramsChanged || derivationChanged || JSON.stringify(prev.spec) !== JSON.stringify(pass.spec) || old.programs.get(pass.spec.id)?.signature !== next.programs.get(pass.spec.id)?.signature;\n        if (pass.spec.type === "mesh") {\n          for (const file of [pass.spec.geometry, pass.spec.instanceData]) {\n            if (file && old.source.text[file] !== next.source.text[file]) changed = true;\n          }\n        }\n        if ("inputs" in pass.spec) for (const ref of Object.values(pass.spec.inputs ?? {})) {\n          const [kind, name] = ref.split(":");\n          if (kind === "target" && changedTargets.has(name)) changed = true;\n          if (kind === "sim" && old.resources.sim !== next.resources.sim) changed = true;\n          if (kind === "texture") {\n            const a = old.source.manifest.textures?.[name], b = next.source.manifest.textures?.[name];\n            if (JSON.stringify(a) !== JSON.stringify(b) || a && b && old.source.images[a.file] !== next.source.images[b.file]) changed = true;\n          }\n        }\n        if (!changed && prev) {\n          pass.lifecycle.restore(prev.lifecycle.snapshot());\n          if (old.resources.targets === next.resources.targets) pass.restoreState(prev.snapshotState());\n        } else {\n          const target = targetOf(pass);\n          if (target) changedTargets.add(target);\n        }\n      }\n    }\n    function pollPending() {\n      const p = pending;\n      if (!p) return;\n      const status = p.load.transaction.poll();\n      if (status === "pending") return;\n      if (typeof status === "object") {\n        pending = null;\n        p.resolve(report(p.load.source, [{ code: status.code ?? "compile", ...status.error }]));\n        updateStats();\n        return;\n      }\n      let resources = null;\n      const samplerMarker = skySamplerCacheMarker(gl);\n      try {\n        p.load.plan = makePlan(gl, p.load.source, quality, width, height);\n        if (p.load.plan.refused) throw new EngineLoadError([{ code: "budget", message: p.load.plan.refused }]);\n        resources = allocateResources(\n          gl,\n          p.load.source,\n          p.load.plan,\n          quality,\n          !p.rebuild && active?.source.id === p.load.source.id ? active.resources : null\n        );\n        const compiled = p.load.transaction.commit();\n        for (const [key, program] of compiled) p.load.programs.get(key).handle = program;\n        const next = buildRevision(p.load, resources), previous = active;\n        if (p.rebuild) {\n          for (const pass of next.passes) pass.reset();\n          if (resources.sim && previous?.resources.sim?.id === resources.sim.id) resources.sim.restore(previous.resources.sim.snapshot());\n        }\n        resources.sim?.ensure(resources.targets.plan.simWidth, resources.targets.plan.simHeight);\n        sky2?.select(next.skySpec);\n        active = next;\n        pending = null;\n        stats.issues = passIssues(next);\n        if (stats.issues.length) emit({ type: "error", id: next.source.id, layer: next.source.layer, rev: next.source.rev, issues: [...stats.issues] });\n        watchdog.bind(`${next.source.id}\\0${next.source.layer}\\0${next.source.rev}`);\n        governor.reset();\n        applyPose(next);\n        if (!previous || previous.source.id !== next.source.id) lastTime = null;\n        if (previous) {\n          deletePrograms(gl, previous.programs, next.programs);\n          disposeResources(gl, previous.resources, next.resources);\n        }\n        cleanState();\n        updateStats();\n        p.resolve({ ok: true, id: next.source.id, layer: next.source.layer, rev: next.source.rev });\n        emit({ type: "committed", id: next.source.id, layer: next.source.layer, rev: next.source.rev });\n      } catch (error) {\n        p.load.transaction.abort();\n        deletePrograms(gl, p.load.programs, active?.programs);\n        if (resources) disposeResources(gl, resources, active?.resources);\n        releaseSkySamplerTexturesSince(gl, samplerMarker);\n        if (active) {\n          const plan = active.resources.targets.plan;\n          active.resources.sim?.ensure(plan.simWidth, plan.simHeight);\n          sky2?.select(active.skySpec);\n        }\n        pending = null;\n        const issues = error instanceof EngineLoadError ? error.issues : [{ code: "texture", message: String(error) }];\n        p.resolve(report(p.load.source, issues));\n        updateStats();\n      }\n    }\n    function replan(r, nextWidth, nextHeight) {\n      const plan = makePlan(gl, r.source, quality, nextWidth, nextHeight, true);\n      r.requestedWidth = nextWidth;\n      r.requestedHeight = nextHeight;\n      const previous = r.resources.targets.plan;\n      r.resources.targets.reconfigure(plan);\n      if (!plan.overBudget) {\n        const applied = r.resources.targets.plan;\n        r.resources.sim?.ensure(applied.simWidth, applied.simHeight);\n        if (previous.width !== applied.width || previous.height !== applied.height || previous.scale !== applied.scale) {\n          for (const pass of r.passes) {\n            const name = targetOf(pass), spec = name ? r.source.manifest.targets?.[name] : null;\n            if (spec && !Array.isArray(spec.size)) pass.reset();\n          }\n        }\n      }\n      updateStats();\n      return plan;\n    }\n    function applyPose(r) {\n      if (!heldPose) return;\n      r.camera.setSourceOverride(heldPose.elevation);\n      const dt = cameraFrame.dtSeconds;\n      cameraFrame.dtSeconds = 0;\n      r.camera.update(cameraFrame);\n      cameraFrame.dtSeconds = dt;\n      r.resources.sim?.pose({ camY: r.camera.uniforms.uAltitude, emergeAge: heldPose.emergeAge, plungeAge: heldPose.plungeAge });\n    }\n    const engine = {\n      setShaderPack(source) {\n        abortPending();\n        if (source === null) {\n          watchdog.bind(null);\n          governor.reset();\n          const previous = active;\n          active = null;\n          heldPose = null;\n          lastTime = null;\n          if (previous && !lost) {\n            deletePrograms(gl, previous.programs);\n            disposeResources(gl, previous.resources);\n          }\n          sky2?.select(null);\n          updateStats();\n          return Promise.resolve({ ok: true, id: previous?.source.id ?? "", layer: previous?.source.layer ?? "official", rev: previous?.source.rev ?? "" });\n        }\n        if (disposed || lost) return Promise.resolve(report(source, [{ code: "context", message: "Shader pack context is unavailable" }]));\n        return new Promise((resolve) => {\n          try {\n            const load = prepareLoad(gl, source, quality, width, height, active?.programs ?? null, true, options.slot);\n            pending = { load, resolve };\n            updateStats();\n            pollPending();\n          } catch (error) {\n            resolve(report(source, error instanceof EngineLoadError ? error.issues : [{ code: "validation", message: String(error) }]));\n          }\n        });\n      },\n      render(frame) {\n        if (lost || quarantined || disposed) return false;\n        const start = now();\n        width = frame.width;\n        height = frame.height;\n        pollPending();\n        const r = active;\n        if (!r) return false;\n        if (r.requestedWidth !== width || r.requestedHeight !== height) governor.plan(replan(r, width, height), start);\n        const budget = 1e3 / (r.cadence.evaluate()?.fps ?? 30);\n        watchdog.begin(budget);\n        if (quarantined) return false;\n        try {\n          const time = heldPose ? heldTime : frame.time;\n          const dt = lastTime === null ? 0 : Math.min(0.2, Math.max(0, time - lastTime));\n          lastTime = time;\n          const data = r.context.data;\n          data.time = time;\n          data.dt = dt;\n          data.frame = stats.frames;\n          data.timeOfDay = frame.timeOfDay;\n          data.season = frame.season;\n          data.width = width;\n          data.height = height;\n          data.dpr = frame.dpr;\n          data.quality = QUALITY_VALUE[quality];\n          data.projection = frame.projection;\n          data.environment = r.skySpec ? sky2?.update(time) ?? null : null;\n          if (data.environment) {\n            updateLighting(lighting, data.environment);\n            data.lighting = lighting;\n          } else data.lighting = frame.fallbackLighting;\n          Object.assign(cameraFrame, frame.camera);\n          cameraFrame.pointerX = frame.camera.pointerX;\n          cameraFrame.pointerY = frame.camera.pointerY;\n          cameraFrame.pointerActive = frame.camera.pointerActive;\n          cameraFrame.dragging = frame.camera.dragging;\n          cameraFrame.reducedMotion = frame.camera.reducedMotion;\n          cameraFrame.win = frame.camera.win;\n          cameraFrame.dtSeconds = dt;\n          cameraFrame.timeSeconds = time;\n          cameraFrame.width = width;\n          cameraFrame.height = height;\n          r.camera.update(cameraFrame);\n          publishFrame(r.bank, data, frame, r.skySpec ? sky2 : null);\n          stats.passesRun = stats.drawCalls = stats.simPasses = stats.waterUploads = 0;\n          const sim = r.resources.sim;\n          const simIndex = r.simIndex;\n          if (sim && simIndex >= 0) {\n            const simPass = r.passes[simIndex];\n            r.gates[simIndex] = Number(simPass.lifecycle.shouldRun(start));\n            if (r.gates[simIndex]) {\n              simInput.camY = data.camera.uAltitude;\n              simInput.dtSeconds = dt;\n              simInput.timeSeconds = time;\n              simInput.width = r.resources.targets.plan.simWidth;\n              simInput.height = r.resources.targets.plan.simHeight;\n              simInput.hold = !!heldPose;\n              sim.step(simInput);\n              simPass.lifecycle.markRan(start);\n              stats.simPasses = sim.frameCounters?.drawCalls ?? 0;\n              stats.waterUploads = sim.frameCounters?.waterUploads ?? 0;\n              stats.drawCalls = stats.simPasses;\n            }\n            sim.publish(r.bank);\n          }\n          r.bank.step(dt);\n          for (const mip of r.mipmaps) mip.dirty = false;\n          for (let i = 0; i < r.passes.length; i++) {\n            const pass = r.passes[i];\n            if (pass.spec.type !== "sim") r.gates[i] = Number(pass.lifecycle.shouldRun(start));\n          }\n          r.context.frame = frame;\n          r.context.view.frame = frame;\n          r.context.view.environment = data.environment;\n          const view = r.context.view;\n          if (!data.environment) r.context.view = null;\n          let touched = stats.simPasses > 0;\n          try {\n            for (let i = 0; i < r.passes.length; i++) {\n              const pass = r.passes[i];\n              if (!r.gates[i]) continue;\n              if (pass.spec.type === "sim") {\n                stats.passesRun++;\n                continue;\n              }\n              for (const index of r.reads[i]) {\n                const mip = r.mipmaps[index];\n                if (mip.dirty) {\n                  promotedMipmap(r.resources.targets.targets.get(mip.name));\n                  mip.dirty = false;\n                }\n              }\n              for (const mip of r.mipmaps) if (mip.name === targetOf(pass)) {\n                const enabled = typeof mip.expression === "boolean" ? mip.expression : r.bank.evaluate(mip.expression) !== 0;\n                r.resources.targets.targets.get(mip.name).setMipmap(enabled);\n              }\n              touched ||= "frag" in pass.spec || pass.spec.type === "ws-sky" && !!pass.spec.draw && !!sky2 && !!r.context.view || pass.spec.type === "ws-precip" && !!sky2 && !!r.context.view;\n              const result = pass.execute(r.context);\n              stats.passesRun++;\n              stats.drawCalls += result.drawCalls;\n              touched ||= result.drawCalls > 0;\n              if (result.complete) pass.lifecycle.markRan(start);\n              if (result.complete && result.drawCalls) {\n                for (const mip of r.mipmaps) if (mip.name === targetOf(pass)) mip.dirty = true;\n              }\n            }\n            for (const mip of r.mipmaps) if (mip.dirty) promotedMipmap(r.resources.targets.targets.get(mip.name));\n          } finally {\n            if (touched) cleanState();\n            r.context.view = view;\n            r.context.frame = null;\n            view.frame = null;\n          }\n          stats.frames++;\n          return true;\n        } finally {\n          frameExtra = options.frameCostHook?.() ?? 0;\n          frameBudget = budget;\n          stats.lastFrameMs = Math.max(0, now() - start + frameExtra);\n          for (const observer of frameObservers) observer(stats.lastFrameMs);\n        }\n      },\n      cadence() {\n        if (pending) {\n          pendingCadence.fps = pending.load.source.manifest.cadence?.activeFps ?? 30;\n          return pendingCadence;\n        }\n        return active?.cadence.evaluate() ?? null;\n      },\n      pose(pose) {\n        heldPose = { ...pose };\n        heldTime = pose.time ?? lastTime ?? 0;\n        if (active) applyPose(active);\n      },\n      releasePose() {\n        heldPose = null;\n        active?.camera.setSourceOverride(null);\n        lastTime = null;\n      },\n      onContextLost() {\n        if (lost || disposed) return;\n        lost = true;\n        contextLosses++;\n        skyNeedsRestore = true;\n        watchdog.contextLost();\n        governor.reset();\n        if (pending) {\n          const p = pending;\n          pending = null;\n          p.resolve(report(p.load.source, [{ code: "context", message: "Context lost while loading pack" }]));\n        }\n        active?.resources.sim?.onContextLost();\n        sky2?.onContextLost?.();\n        updateStats();\n        forgetSkySamplerTextures(gl);\n        if (active) {\n          for (const program of active.programs.values()) program.handle = null;\n          active.resources.targets.onContextLost();\n          active.resources.quad.onContextLost();\n          for (const mesh2 of active.resources.meshes.values()) mesh2.onContextLost();\n          active.resources.textures.clear();\n          active.context.data.sky = null;\n        }\n      },\n      onContextRestored() {\n        if (!lost || disposed) return;\n        const r = active;\n        lost = false;\n        watchdog.contextRestored();\n        if (quarantined) return;\n        if (!r) {\n          sky2?.onContextRestored?.();\n          skyNeedsRestore = false;\n          return;\n        }\n        try {\n          const tx = compileRevision(gl, [...r.programs.values()].map((p) => ({ key: p.key, vert: p.vert, frag: p.frag })), { parallel: null });\n          const status = tx.poll();\n          if (status !== "ready") {\n            tx.abort();\n            throw new EngineLoadError([{ code: typeof status === "object" ? status.code ?? "compile" : "compile", ...typeof status === "object" ? status.error : { message: "Context restore compilation pending" } }]);\n          }\n          const handles = tx.commit();\n          for (const [key, handle] of handles) r.programs.get(key).handle = handle;\n          r.resources.targets.rebuild(gl);\n          r.resources.quad.rebuild(gl);\n          for (const mesh2 of r.resources.meshes.values()) mesh2.rebuild(gl);\n          r.resources.textures.clear();\n          uploadPackTextures(gl, r.source, r.resources.textures);\n          r.resources.sim?.onContextRestored(gl);\n          sky2?.onContextRestored?.();\n          skyNeedsRestore = false;\n          r.passes = executors(r);\n          applyPose(r);\n          lastTime = null;\n          stats.issues = passIssues(r);\n          cleanState();\n          updateStats();\n        } catch (error) {\n          quarantined = true;\n          deletePrograms(gl, r.programs);\n          for (const p of r.programs.values()) p.handle = null;\n          r.resources.targets.dispose();\n          r.resources.quad.dispose();\n          for (const mesh2 of r.resources.meshes.values()) mesh2.dispose();\n          for (const texture of r.resources.textures.values()) gl.deleteTexture(texture);\n          r.resources.textures.clear();\n          report(r.source, error instanceof EngineLoadError ? error.issues : [{ code: "context", message: String(error) }]);\n          updateStats();\n        }\n      },\n      stats() {\n        updateStats();\n        return stats;\n      },\n      subscribe(listener) {\n        listeners.add(listener);\n        return () => {\n          listeners.delete(listener);\n        };\n      },\n      clearQuarantine() {\n        quarantined = false;\n        contextLosses = 0;\n        watchdog.reset();\n        governor.reset();\n        if (active && !lost) {\n          if (skyNeedsRestore) {\n            sky2?.onContextRestored?.();\n            skyNeedsRestore = false;\n          }\n          abortPending();\n          try {\n            const load = prepareLoad(gl, active.source, quality, width, height, null, false);\n            pending = { load, resolve: () => {\n            }, rebuild: true };\n            pollPending();\n            if (stats.issues.some((issue) => issue.code !== "budget" || !issue.pass)) quarantined = true;\n          } catch (error) {\n            quarantined = true;\n            report(active.source, error instanceof EngineLoadError ? error.issues : [{ code: "context", message: String(error) }]);\n          }\n        }\n        updateStats();\n      },\n      dispose() {\n        if (disposed) return;\n        abortPending();\n        watchdog.dispose();\n        if (active && !lost) {\n          deletePrograms(gl, active.programs);\n          disposeResources(gl, active.resources);\n        }\n        if (!lost) disposeSkySamplerTextures(gl);\n        active = null;\n        disposed = true;\n        sky2?.select(null);\n        listeners.clear();\n        frameObservers.clear();\n        updateStats();\n      }\n    };\n    const hooks = {\n      setQuality(level) {\n        if (quality === level || lost || disposed) return active?.resources.targets.plan ?? null;\n        quality = level;\n        const plan = active ? replan(active, width, height) : null;\n        if (active) {\n          for (const mesh2 of active.resources.meshes.values()) mesh2.setQuality(level);\n          active.bank.set("quality", QUALITY_VALUE[level]);\n          active.context.data.quality = QUALITY_VALUE[level];\n        }\n        emit({ type: "quality", level });\n        updateStats();\n        if (plan) governor.plan(plan, now());\n        return plan;\n      },\n      quarantine(reason) {\n        if (quarantined) return;\n        watchdog.quarantine();\n        quarantined = true;\n        updateStats();\n        if (active) emit({ type: "quarantine", id: active.source.id, layer: active.source.layer, rev: active.source.rev, reason });\n      },\n      get contextLosses() {\n        return contextLosses;\n      },\n      observeFrames(listener) {\n        frameObservers.add(listener);\n        return () => {\n          frameObservers.delete(listener);\n        };\n      }\n    };\n    internals.set(engine, hooks);\n    let frameExtra = 0, frameBudget = 1e3 / 30;\n    const governor = createQualityGovernor({\n      quality: () => quality,\n      setQuality: hooks.setQuality,\n      fits(level) {\n        if (!active) return false;\n        const plan = active.resources.targets.plan;\n        return !planTargets(active.source.manifest, { ...plan.options, width, height, quality: level, running: true }).overBudget;\n      }\n    });\n    const watchdog = createFrameWatchdog(gl, now, {\n      quarantine: hooks.quarantine,\n      measured: (milliseconds, budget) => governor.observe(milliseconds, budget, now())\n    });\n    hooks.observeFrames((milliseconds) => watchdog.end(milliseconds, frameExtra, frameBudget));\n    return engine;\n  }\n\n  // src/shader-pack/sky-camera.ts\n  function createSkyCamera() {\n    return {\n      eye: [0, 0, 0],\n      forward: [0, 0, -1],\n      right: [1, 0, 0],\n      up: [0, 1, 0],\n      yaw: 0,\n      pitch: 0,\n      fovY: 0,\n      aspect: 1,\n      near: 0.35,\n      far: 2e4,\n      tanHalfY: 0,\n      tanHalfX: 0,\n      width: 1,\n      height: 1,\n      proj: new Float32Array(16),\n      view: new Float32Array(16),\n      viewProj: new Float32Array(16)\n    };\n  }\n  function updateSkyCamera(out, view) {\n    const c = view.camera, sy = Math.sin(c.uCamYaw), cy = Math.cos(c.uCamYaw);\n    const sp = Math.sin(c.uCamPitch), cp = Math.cos(c.uCamPitch);\n    for (let i = 0; i < 3; i++) {\n      out.eye[i] = c.uCamPos[i];\n      out.forward[i] = c.uCamForward[i];\n    }\n    out.right[0] = cy;\n    out.right[1] = 0;\n    out.right[2] = sy;\n    out.up[0] = -sy * sp;\n    out.up[1] = cp;\n    out.up[2] = cy * sp;\n    out.yaw = c.uCamYaw;\n    out.pitch = c.uCamPitch;\n    out.fovY = c.uFovY;\n    out.width = view.frame.width;\n    out.height = view.frame.height;\n    out.aspect = out.width / Math.max(1, out.height);\n    out.tanHalfY = Math.tan(out.fovY / 2);\n    out.tanHalfX = out.tanHalfY * out.aspect;\n    const v = out.view, p = out.proj, n = out.near, f = out.far;\n    v.fill(0);\n    p.fill(0);\n    for (let i = 0; i < 3; i++) {\n      v[i * 4] = out.right[i];\n      v[i * 4 + 1] = out.up[i];\n      v[i * 4 + 2] = -out.forward[i];\n      v[12] = v[12] - out.right[i] * out.eye[i];\n      v[13] = v[13] - out.up[i] * out.eye[i];\n      v[14] = v[14] + out.forward[i] * out.eye[i];\n    }\n    v[15] = 1;\n    p[0] = 1 / out.tanHalfX;\n    p[5] = 1 / out.tanHalfY;\n    p[10] = (f + n) / (n - f);\n    p[11] = -1;\n    p[14] = 2 * f * n / (n - f);\n    out.viewProj.set(c.uViewProj);\n    return out;\n  }\n\n  // src/shader-pack/sky-host-gallery.ts\n  function createGallerySkyHost(sky2, gl) {\n    let selected = null;\n    const camera = createSkyCamera();\n    const binding = {\n      bindSamplers: (program, firstUnit = 0, prevUnit) => sky2.bindSamplers(gl, program, firstUnit, prevUnit),\n      getNoiseTexture: () => sky2.getPackNoiseTexture()\n    };\n    return {\n      select(spec) {\n        selected = spec;\n      },\n      update() {\n        return selected ? sky2.getEnvironmentFrame() : null;\n      },\n      binding: () => selected ? binding : null,\n      drawBackdrop(view) {\n        if (selected?.sky) sky2.drawSkyBackdrop(updateSkyCamera(camera, view));\n      },\n      drawPrecipitation(view) {\n        if (!selected?.precip || !precipitationActive(view.environment)) return false;\n        return sky2.drawPrecipitation(updateSkyCamera(camera, view), true) > 0;\n      },\n      precipitationActive: () => !!selected?.precip && precipitationActive(sky2.getEnvironmentFrame()),\n      busy: () => !!selected && sky2.isTransitioning()\n    };\n  }\n\n  // src/scenery/ground-shader-pack.ts\n  var seasons = ["spring", "summer", "autumn", "winter"];\n  function createShaderPackGround(gl, sky2, source, frameCostHook) {\n    const engine = createShaderPackEngine(gl, { slot: "gallery", sky: createGallerySkyHost(sky2, gl), frameCostHook });\n    let requested = null, committed = null;\n    let resizedWidth, resizedHeight;\n    const frame = {\n      width: 1,\n      height: 1,\n      dpr: 1,\n      y: 0,\n      rows: 1,\n      time: 0,\n      timeOfDay: 0.5,\n      season: 0,\n      projection: [0, 0, 0, 0],\n      fallbackLighting: reusableLighting(),\n      camera: { distancePx: 0, maxScrollPx: 0, frameHeightPx: 1, offsetPx: 0 }\n    };\n    const stats = { drawCalls: 0, grassInstances: 0 };\n    engine.subscribe((event) => {\n      if (event.type === "committed" && requested?.id === event.id && requested.layer === event.layer && requested.rev === event.rev) committed = requested;\n    });\n    function setShaderPack(next) {\n      requested = next;\n      if (!next) committed = null;\n      return engine.setShaderPack(next);\n    }\n    const ground = {\n      id: "shader-pack",\n      getCameraDefaults() {\n        const c = (committed ?? requested)?.manifest.camera?.gallery;\n        return {\n          eye: [...c?.eye ?? [0, 0, 0]],\n          yaw: (c?.yawDeg ?? 0) * Math.PI / 180,\n          pitch: (c?.pitchDeg ?? 0) * Math.PI / 180,\n          fovYDeg: c?.fovYDeg ?? 50\n        };\n      },\n      getGrassCount: () => 0,\n      setQuality() {\n      },\n      render(camera, skyBase) {\n        return ground.renderFrame(camera, skyBase);\n      },\n      renderFrame(camera, skyBase, input) {\n        const env = skyBase.getEnvironmentFrame();\n        frame.width = input?.width ?? resizedWidth ?? camera.width;\n        frame.height = input?.height ?? resizedHeight ?? camera.height;\n        frame.rows = frame.height;\n        frame.time = input?.elapsed ?? env.time;\n        frame.camera.frameHeightPx = frame.height;\n        frame.camera.pointerX = input?.pointerX ?? 0.5;\n        frame.camera.pointerY = input?.pointerY ?? 0.5;\n        frame.camera.pointerActive = input?.pointerActive ?? false;\n        frame.camera.dragging = input?.dragging ?? false;\n        frame.camera.reducedMotion = input?.reducedMotion ?? false;\n        frame.season = seasons.indexOf(env.season);\n        updateLighting(frame.fallbackLighting, env);\n        engine.render(frame);\n        stats.drawCalls = engine.stats().drawCalls;\n        return stats;\n      },\n      // Engine resources resize transactionally on the next render(frame).\n      resize(width, height) {\n        resizedWidth = width;\n        resizedHeight = height;\n      },\n      onContextLost() {\n        engine.onContextLost();\n      },\n      onContextRestored(_gl) {\n        engine.onContextRestored();\n      },\n      setShaderPack,\n      onShaderPackEvent: (listener) => engine.subscribe(listener),\n      clearQuarantine: () => engine.clearQuarantine(),\n      cadence: () => engine.cadence(),\n      stats: () => engine.stats(),\n      dispose: () => engine.dispose()\n    };\n    if (source) void setShaderPack(source);\n    return ground;\n  }\n\n  // src/scenery/pack-host.ts\n  function createSceneryPackHost(changed, frameCostHook) {\n    let ground = null, sky2 = null;\n    let context = null;\n    let requested = null;\n    let committed = null;\n    let queued = null;\n    let disposed = false, restoring = false;\n    const listeners = /* @__PURE__ */ new Set();\n    const view = {\n      getEnvironmentFrame: () => sky2.getEnvironmentFrame(),\n      isTransitioning: () => sky2.isTransitioning(),\n      bindSamplers: (...args) => sky2.bindSamplers(...args),\n      getPackNoiseTexture: () => sky2.getPackNoiseTexture(),\n      drawSkyBackdrop: (...args) => sky2.drawSkyBackdrop(...args),\n      drawPrecipitation: (...args) => sky2.drawPrecipitation(...args)\n    };\n    function load(source) {\n      requested = source;\n      if (!source) committed = null;\n      const result = ground.setShaderPack(source);\n      changed();\n      return result;\n    }\n    function ensureGround() {\n      if (ground || restoring || !context || !sky2 || !requested) return;\n      ground = createShaderPackGround(context, view, void 0, frameCostHook);\n      ground.onShaderPackEvent((event) => {\n        if (event.type === "committed") committed = { id: event.id, layer: event.layer, rev: event.rev };\n        changed();\n        for (const listener of listeners) listener(event);\n      });\n    }\n    return {\n      ensure(gl, nextSky) {\n        sky2 = nextSky;\n        context = gl;\n        if (restoring) {\n          restoring = false;\n          ground?.onContextRestored(gl);\n        }\n        ensureGround();\n        if (queued) {\n          const q = queued;\n          queued = null;\n          load(q.source).then(q.resolve);\n        }\n      },\n      setShaderPack(source) {\n        if (disposed) return Promise.resolve(null);\n        requested = source;\n        if (!source) committed = null;\n        ensureGround();\n        if (!source && !ground) {\n          queued?.resolve({ ok: false, superseded: true });\n          queued = null;\n          return Promise.resolve(null);\n        }\n        if (ground && !restoring) return load(source);\n        queued?.resolve({ ok: false, superseded: true });\n        requested = source;\n        return new Promise((resolve) => {\n          queued = { source, resolve };\n        });\n      },\n      ground: () => requested && ground && !ground.stats().quarantined && (ground.stats().pending || committed) ? ground : null,\n      pack: () => ground?.stats().quarantined ? null : committed,\n      pending: () => ground?.stats().pending ?? false,\n      cadence: () => ground?.stats().quarantined ? null : ground?.cadence() ?? null,\n      subscribe(listener) {\n        listeners.add(listener);\n        return () => {\n          listeners.delete(listener);\n        };\n      },\n      clearQuarantine() {\n        ground?.clearQuarantine();\n        changed();\n      },\n      onContextLost() {\n        restoring = true;\n        ground?.onContextLost();\n      },\n      dispose() {\n        disposed = true;\n        queued?.resolve({ ok: false, superseded: true });\n        queued = null;\n        ground?.dispose();\n        ground = null;\n        sky2 = null;\n        committed = null;\n        listeners.clear();\n      }\n    };\n  }\n\n  // src/scenery/scenery-renderer.ts\n  var SCENERY_GL_FLAGS = Object.freeze({\n    alpha: false,\n    antialias: true,\n    depth: true,\n    stencil: false,\n    powerPreference: "low-power",\n    preserveDrawingBuffer: false\n  });\n  function sceneryState(now, elapsed, override, userSeed) {\n    return evaluateRuntimeBlend(now, elapsed, override, userSeed);\n  }\n  function sceneryAttributes(state) {\n    return { seed: String(state.seed), archetype: resolveArchetype(state.seed, state.archetype, state.weatherState.weather ?? "partly_cloudy") };\n  }\n  function nextReseedSeed(state) {\n    const weather = state.weatherState.weather ?? "partly_cloudy";\n    const arch = resolveArchetype(state.seed, state.archetype, weather);\n    let next = state.seed;\n    do {\n      next = (next + 1) % 2147483647;\n    } while (next === state.seed || state.archetype === "auto" && resolveArchetype(next, "auto", weather) === arch);\n    return next;\n  }\n  function mountSceneryRenderer(surface, options) {\n    const canvas = surface.canvas, external = surface.external;\n    let presentationSet = false, restorePending = false;\n    let presentation = { visible: false, width: 0, height: 0 };\n    const now = options.now ?? (() => /* @__PURE__ */ new Date());\n    const raf = surface.raf, cancel = surface.cancelRaf;\n    const setTimer = surface.setTimeout, cancelTimer = surface.clearTimeout;\n    let reduced = surface.reducedMotion;\n    let yaw = 0, pitch = 0, targetYaw = 0, targetPitch = 0;\n    const input = {\n      dt: 0,\n      elapsed: 0,\n      width: 1,\n      height: 1,\n      pointerX: 0.5,\n      pointerY: 0.5,\n      pointerActive: false,\n      dragging: false,\n      reducedMotion: reduced\n    };\n    const center = () => {\n      targetYaw = 0;\n      targetPitch = 0;\n      input.pointerX = 0.5;\n      input.pointerY = 0.5;\n      input.pointerActive = false;\n    };\n    const dragging = () => external ? !!presentation.dragging : !!surface.domDragging?.();\n    function setPointer(nx, ny) {\n      if (reduced || dragging() || nx === null || ny === null) {\n        center();\n        return;\n      }\n      targetYaw = clamp(Number.isNaN(nx) ? 0 : nx, -1, 1) * 3 * DEG;\n      targetPitch = clamp(Number.isNaN(ny) ? 0 : ny, -1, 1) * 1.8 * DEG;\n      input.pointerX = clamp(Number.isNaN(nx) ? 0 : nx, -1, 1) * 0.5 + 0.5;\n      input.pointerY = clamp(Number.isNaN(ny) ? 0 : ny, -1, 1) * 0.5 + 0.5;\n      input.pointerActive = true;\n      lastActivityMs = clock;\n      idle = false;\n      precipOnly = false;\n      lastSlot = -1;\n    }\n    let started = false;\n    let clock = 0, lastActivityMs = 0, idle = false, precipOnly = false, lastSlot = -1, lastMode = 0;\n    let drewLastTick = false, lastDrawWallMs = 0;\n    const activity = () => {\n      lastActivityMs = clock;\n      idle = false;\n      precipOnly = false;\n      lastSlot = -1;\n      drewLastTick = false;\n      wake();\n    };\n    let active = true, disposed = false, lost = false, ready = false, initEpoch = 0, pending = null, looping = false;\n    let override = options.weather == null ? null : { ...options.weather }, userSeed = options.initialUserSeed;\n    let weatherDirty = true, appliedSeed;\n    let frames = 0, elapsed = 0, previous = null, visibleBefore = false;\n    let rawW = external ? 0 : surface.initialSize?.width ?? 0, rawH = external ? 0 : surface.initialSize?.height ?? 0;\n    let width = Math.max(1, rawW), height = Math.max(1, rawH);\n    let hiResSupported = false, initialTierResolved = false;\n    let tierTimer = null, pendingTier = null;\n    function clearTierTimer() {\n      if (tierTimer !== null) cancelTimer(tierTimer);\n      tierTimer = null;\n      pendingTier = null;\n    }\n    function initialTier() {\n      initialTierResolved = rawW > 0 && rawH > 0;\n      return selectInitialTier(rawW, rawH, surface.devicePixelRatio(), hiResSupported);\n    }\n    function scheduleTierCheck() {\n      if (!sky2 || !ready || disposed || lost || rawW <= 0 || rawH <= 0) {\n        clearTierTimer();\n        return;\n      }\n      const current = sky2.getProfile().tier;\n      if (!initialTierResolved) {\n        const tier = initialTier();\n        if (tier !== current) sky2.setTier(tier);\n        return;\n      }\n      const candidate = evaluateTierCandidate(current, rawW, rawH, surface.devicePixelRatio(), hiResSupported);\n      if (candidate === current) {\n        clearTierTimer();\n        return;\n      }\n      if (pendingTier === candidate) return;\n      clearTierTimer();\n      pendingTier = candidate;\n      tierTimer = setTimer(() => {\n        clearTierTimer();\n        if (disposed || lost || !sky2 || !ready) return;\n        const tier = sky2.getProfile().tier;\n        if (rawW > 0 && rawH > 0 && candidate !== tier && evaluateTierCandidate(tier, rawW, rawH, surface.devicePixelRatio(), hiResSupported) === candidate) {\n          sky2.setTier(candidate);\n          if (visible()) wake(true);\n        }\n      }, TIER_HOLD_MS);\n    }\n    let gl = surface.gl;\n    let sky2;\n    let ground;\n    let packDirty = false;\n    const packs = createSceneryPackHost(() => {\n      packDirty = true;\n      lastSlot = -1;\n      if (visible()) schedule();\n    }, surface.frameCost);\n    const cleanup = [];\n    function setLooping(value) {\n      if (looping === value) return;\n      looping = value;\n      surface.onLoopChange?.(value);\n    }\n    function stop() {\n      if (pending !== null) cancel?.(pending);\n      pending = null;\n      previous = null;\n      lastSlot = -1;\n      drewLastTick = false;\n      setLooping(false);\n    }\n    function schedule() {\n      if (pending !== null) return;\n      pending = raf?.(tick) ?? null;\n      if (pending !== null) setLooping(true);\n    }\n    function initAllowed() {\n      if (!active || disposed || lost || !gl || surface.documentHidden()) return false;\n      if (external) return !presentationSet || presentation.visible && !presentation.paused && (presentation.width ?? 0) > 0 && (presentation.height ?? 0) > 0;\n      return surface.domAllowed?.() ?? true;\n    }\n    function visible() {\n      return ready && initAllowed() && (!external || presentationSet);\n    }\n    const initWaiters = [];\n    function flushInitWaiters() {\n      const allowed = initAllowed();\n      for (let i = initWaiters.length - 1; i >= 0; i--) {\n        const waiter = initWaiters[i];\n        if (allowed || waiter.cancelled()) {\n          initWaiters.splice(i, 1);\n          waiter.resolve();\n        }\n      }\n    }\n    function state() {\n      return sceneryState(now(), elapsed, override, userSeed);\n    }\n    function attributes(s = state()) {\n      surface.setAttributes(sceneryAttributes(s));\n    }\n    function getStats() {\n      const s = state();\n      return {\n        tier: sky2?.getProfile().tier ?? 1,\n        transitioning: sky2?.isTransitioning() ?? false,\n        frames,\n        fpsMode: visible() && (!reduced || packs.pending() || !!sky2?.isTransitioning()) ? fpsMode() : 0,\n        idle,\n        seed: s.seed,\n        archetype: sceneryAttributes(s).archetype,\n        width,\n        height,\n        pack: packs.pack()\n      };\n    }\n    function fpsMode() {\n      const cadence = packs.cadence();\n      return Math.max(reduced || idle ? 6 : hiResSupported && !packs.pack() && !precipOnly ? 60 : 30, cadence?.active ? cadence.fps : 0);\n    }\n    let stats = emptyStats();\n    function emptyStats() {\n      return { ready: false, failed: false, contextLost: lost, parallelCompile: false, taskCount: 0, maxTaskMs: 0, totalInitMs: 0, stages: [] };\n    }\n    function getInitStats() {\n      return { ...stats, ready, contextLost: lost, stages: stats.stages.map((stage) => ({ ...stage })) };\n    }\n    function clearResources() {\n      clearTierTimer();\n      ground?.dispose();\n      ground = void 0;\n      sky2?.dispose();\n      sky2 = void 0;\n    }\n    function fail(reason) {\n      ready = false;\n      stats.failed = true;\n      handle.dispose();\n      options.onFallback?.(reason);\n    }\n    function initialize(restoring = false) {\n      if (!gl || disposed) return;\n      hiResSupported = supportsHiResTier(gl);\n      initialTierResolved = false;\n      const context = gl, epoch = ++initEpoch, startedAt = performance.now();\n      const current = stats = emptyStats();\n      ready = false;\n      weatherDirty = true;\n      visibleBefore = false;\n      stop();\n      const cancelled = () => disposed || lost || epoch !== initEpoch;\n      const tasks = {\n        yieldTask: options.yieldTask,\n        cancelled,\n        waitUntilResumed() {\n          return initAllowed() ? null : new Promise((resolve) => initWaiters.push({ cancelled, resolve }));\n        },\n        onStage(stage) {\n          if (cancelled()) return;\n          current.stages.push(stage);\n          current.taskCount++;\n          current.maxTaskMs = Math.max(current.maxTaskMs, stage.ms);\n          current.totalInitMs = performance.now() - startedAt;\n          options.onInitStage?.(stage.name, stage.ms);\n        }\n      };\n      function finish2(nextSky, nextGround) {\n        if (cancelled()) {\n          nextGround.dispose();\n          nextSky.dispose();\n          return;\n        }\n        sky2 = nextSky;\n        sky2.setReducedMotion(reduced);\n        ground = nextGround;\n        ground.setQuality("balanced");\n        const s = state();\n        sky2.applyWeatherState({ ...s.weatherState, seed: s.seed, archetype: s.archetype });\n        sky2.setRuntimeBlend(s);\n        appliedSeed = s.seed;\n        weatherDirty = false;\n        ready = true;\n        current.ready = true;\n        current.totalInitMs = performance.now() - startedAt;\n        packs.ensure(context, sky2);\n        scheduleTierCheck();\n        attributes(s);\n        if (restoring) options.onContextRestored?.(getInitStats());\n        options.onReady?.(getInitStats());\n        wake();\n      }\n      const skyOptions = () => ({\n        tier: initialTier(),\n        display: GALLERY_DISPLAY\n      });\n      const registry = options.registry ?? defaultGroundRegistry, groundId = options.groundId ?? DEFAULT_GROUND_ID;\n      if (options.asyncInit) {\n        void (async () => {\n          let nextSky;\n          let nextGround;\n          try {\n            await runInitAsync((function* () {\n              tasks.parallelCompile = context.getExtension("KHR_parallel_shader_compile");\n              current.parallelCompile = !!tasks.parallelCompile;\n              yield "parallel shader compile";\n            })(), tasks);\n            nextSky = await createSkyBaseAsync(context, skyOptions(), tasks);\n            if (cancelled()) throw new InitCancelled();\n            const initial = state();\n            nextSky.applyWeatherState({ ...initial.weatherState, seed: initial.seed, archetype: initial.archetype });\n            nextSky.setRuntimeBlend(initial);\n            const previewStart = performance.now();\n            nextSky.stepBake(0, 0);\n            tasks.onStage?.({ name: "sky preview", ms: performance.now() - previewStart });\n            nextGround = registry.createAsync ? await registry.createAsync(groundId, context, tasks) : await runInitAsync((function* () {\n              return registry.create(groundId, context);\n            })(), tasks);\n            if (cancelled()) throw new InitCancelled();\n            finish2(nextSky, nextGround);\n          } catch (error) {\n            nextGround?.dispose();\n            nextSky?.dispose();\n            if (cancelled() || error instanceof InitCancelled) return;\n            current.totalInitMs = performance.now() - startedAt;\n            fail("webgl2-init-failed");\n          }\n        })();\n      } else {\n        try {\n          sky2 = createSkyBase(context, skyOptions(), tasks);\n          const start = performance.now();\n          ground = registry.create(groundId, context);\n          tasks.onStage?.({ name: "ground adapter", ms: performance.now() - start });\n          finish2(sky2, ground);\n        } catch {\n          current.totalInitMs = performance.now() - startedAt;\n          if (!cancelled()) fail("webgl2-init-failed");\n        }\n      }\n    }\n    function render(dt) {\n      if (!gl || !sky2 || !ground) return;\n      packDirty = false;\n      scheduleTierCheck();\n      const profile = sky2.getProfile();\n      const pack = packs.pack();\n      const native = hiResSupported && !pack && ground.id === DEFAULT_GROUND_ID;\n      const dpr = Math.min(\n        surface.devicePixelRatio(),\n        native ? 2 : profile.maxDpr,\n        Math.sqrt(profile.maxBackingPixels / (width * height))\n      );\n      const w = Math.max(1, Math.floor(width * dpr)), h = Math.max(1, Math.floor(height * dpr));\n      if (canvas.width !== w) canvas.width = w;\n      if (canvas.height !== h) canvas.height = h;\n      elapsed += dt;\n      const s = state();\n      if (weatherDirty || appliedSeed !== s.seed) {\n        sky2.applyWeatherState({ ...s.weatherState, seed: s.seed, archetype: s.archetype });\n        weatherDirty = false;\n        appliedSeed = s.seed;\n      }\n      sky2.setRuntimeBlend(s);\n      sky2.stepBake(dt, elapsed);\n      if (dragging()) center();\n      if (yaw !== targetYaw) yaw = dampAngle(yaw, targetYaw, dt);\n      if (pitch !== targetPitch) pitch = dampAngle(pitch, targetPitch, dt);\n      const renderer = packs.ground() ?? ground;\n      const base = (pack ? renderer : ground).getCameraDefaults();\n      const camera = buildCamera({ ...base, yaw: (base.yaw ?? 0) + yaw, pitch: (base.pitch ?? 0) + pitch, eye: [base.eye[0], base.eye[1] + (reduced ? 0 : Math.sin(elapsed * 0.42) * 0.025), base.eye[2]], width: canvas.width, height: canvas.height, near: 0.35, far: 2e4 });\n      gl.bindFramebuffer(gl.FRAMEBUFFER, null);\n      gl.viewport(0, 0, canvas.width, canvas.height);\n      gl.clearColor(0.05, 0.07, 0.11, 1);\n      gl.clearDepth(1);\n      gl.depthMask(true);\n      gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT);\n      input.dt = dt;\n      input.elapsed = elapsed;\n      input.width = canvas.width;\n      input.height = canvas.height;\n      input.dragging = dragging();\n      input.reducedMotion = reduced;\n      renderer.resize?.(canvas.width, canvas.height);\n      renderer.update?.(elapsed, dt, sky2.getEnvironmentState());\n      if (renderer.renderFrame) {\n        renderer.renderFrame(camera, sky2, input);\n        if (renderer !== ground && !packs.pack()) {\n          ground.resize?.(canvas.width, canvas.height);\n          ground.update?.(elapsed, dt, sky2.getEnvironmentState());\n          ground.render(camera, sky2);\n          sky2.drawSkyBackdrop(camera);\n          sky2.drawPrecipitation(camera, true);\n        }\n      } else {\n        ground.render(camera, sky2);\n        sky2.drawSkyBackdrop(camera);\n        sky2.drawPrecipitation(camera, true);\n      }\n      frames++;\n      attributes(s);\n      surface.onFrame?.();\n    }\n    function tick(time) {\n      pending = null;\n      if (!visible() || reduced && !sky2?.isTransitioning() && !packs.pending() && !packDirty) {\n        visibleBefore = visible();\n        stop();\n        return;\n      }\n      if (!started) {\n        started = true;\n        lastActivityMs = time;\n      }\n      clock = time;\n      const env = sky2?.getEnvironmentFrame();\n      const motion = Math.abs(targetYaw - yaw) > 1e-4 || Math.abs(targetPitch - pitch) > 1e-4 || sky2?.isTransitioning();\n      const precip = !!(env?.precipEnabled && env.precipType > 0 && env.precipIntensity > 0.01);\n      const unattended = !motion && (options.isIdle ? options.isIdle() : time - lastActivityMs >= (options.idleAfterMs ?? 5e3));\n      precipOnly = unattended && precip;\n      idle = unattended && !precip;\n      const mode = fpsMode(), slot = Math.floor(time * mode / 1e3 + 1e-7);\n      const wall = performance.now();\n      if (drewLastTick && wall - lastDrawWallMs >= 50) {\n        drewLastTick = false;\n      } else if (mode !== lastMode || slot !== lastSlot) {\n        const dt = previous === null ? 0 : Math.min(0.2, Math.max(0, (time - previous) / 1e3));\n        previous = time;\n        lastMode = mode;\n        lastSlot = slot;\n        lastDrawWallMs = wall;\n        drewLastTick = true;\n        render(reduced ? 0 : dt);\n      } else {\n        drewLastTick = false;\n      }\n      if (reduced && !sky2?.isTransitioning() && !packs.pending()) stop();\n      else schedule();\n    }\n    function wake(force = false) {\n      flushInitWaiters();\n      if (restorePending && initAllowed()) {\n        restorePending = false;\n        initialize(true);\n        return;\n      }\n      const v = visible();\n      if (!v) stop();\n      else if (reduced) {\n        if (!visibleBefore || force || frames === 0) render(0);\n        if (sky2?.isTransitioning() || packs.pending() || packDirty) schedule();\n        else stop();\n      } else schedule();\n      visibleBefore = v;\n    }\n    function reseedTo(next) {\n      userSeed = next;\n      if (override?.seed !== void 0) override = { ...override, seed: next };\n      weatherDirty = true;\n      attributes();\n      activity();\n      wake(true);\n    }\n    const handle = {\n      setShaderPack: (source) => packs.setShaderPack(source),\n      onShaderPackEvent: (listener) => packs.subscribe(listener),\n      clearQuarantine: () => packs.clearQuarantine(),\n      setPresentation(value) {\n        if (disposed) return;\n        const resized = value.width !== void 0 && value.width !== presentation.width || value.height !== void 0 && value.height !== presentation.height;\n        const themed = value.theme !== void 0 && value.theme !== presentation.theme;\n        presentationSet = true;\n        presentation = { ...presentation, ...value };\n        if (value.width !== void 0) {\n          rawW = value.width;\n          width = Math.max(1, rawW);\n        }\n        if (value.height !== void 0) {\n          rawH = value.height;\n          height = Math.max(1, rawH);\n        }\n        scheduleTierCheck();\n        if (dragging()) center();\n        if (resized || themed) {\n          lastActivityMs = clock;\n          idle = false;\n          precipOnly = false;\n          lastSlot = -1;\n          drewLastTick = false;\n        }\n        wake(resized || themed);\n      },\n      setPointer,\n      getInitStats,\n      getStats,\n      isReady: () => ready,\n      isContextLost: () => lost,\n      setActive(value) {\n        active = value;\n        if (value) activity();\n        else wake();\n      },\n      reseed() {\n        const next = nextReseedSeed(state());\n        reseedTo(next);\n        return next;\n      },\n      reseedTo,\n      applyWeatherState(payload) {\n        if (disposed) return;\n        override = payload === null ? null : { ...payload };\n        weatherDirty = true;\n        attributes();\n        activity();\n        wake(true);\n      },\n      setReducedMotion(value) {\n        reduced = value;\n        sky2?.setReducedMotion(reduced);\n        if (external || reduced) {\n          center();\n          yaw = 0;\n          pitch = 0;\n        }\n        wake(true);\n      },\n      setSize(nextWidth, nextHeight) {\n        if (nextWidth !== void 0) {\n          rawW = nextWidth;\n          width = Math.max(1, rawW);\n        }\n        if (nextHeight !== void 0) {\n          rawH = nextHeight;\n          height = Math.max(1, rawH);\n        }\n        scheduleTierCheck();\n        activity();\n        wake(true);\n      },\n      activity,\n      wake,\n      acceptsPointer: () => !reduced && visible() && !dragging(),\n      centerPointer: center,\n      elapsedSeconds: () => elapsed,\n      isLooping: () => looping,\n      dispose() {\n        if (disposed) return;\n        disposed = true;\n        ready = false;\n        initEpoch++;\n        stop();\n        flushInitWaiters();\n        for (const fn of cleanup) fn();\n        cleanup.length = 0;\n        packs.dispose();\n        clearResources();\n        if (gl && !lost && !gl.isContextLost()) gl.getExtension("WEBGL_lose_context")?.loseContext();\n        gl = null;\n        surface.onDispose?.();\n      }\n    };\n    surface.attach?.(handle);\n    if (!gl) {\n      fail("webgl2-unavailable");\n      return handle;\n    }\n    function listen(name, fn) {\n      canvas.addEventListener(name, fn);\n      cleanup.push(() => canvas.removeEventListener(name, fn));\n    }\n    listen("webglcontextlost", (e) => {\n      clearTierTimer();\n      e.preventDefault();\n      lost = true;\n      ready = false;\n      initEpoch++;\n      visibleBefore = false;\n      restorePending = false;\n      stop();\n      flushInitWaiters();\n      packs.onContextLost();\n      ground?.onContextLost?.();\n      options.onContextLost?.();\n    });\n    listen("webglcontextrestored", () => {\n      if (disposed) return;\n      clearResources();\n      lost = false;\n      if (!options.asyncInit && !initAllowed()) restorePending = true;\n      else initialize(true);\n    });\n    if (options.shaderPack) void packs.setShaderPack(options.shaderPack);\n    initialize();\n    return handle;\n  }\n\n  // src/scenery/worker-protocol.ts\n  var SCENERY_WORKER_STATS_INTERVAL_MS = 250;\n\n  // src/scenery/scenery-worker-runtime.ts\n  function createSceneryWorkerRuntime(scope2, deps = {}) {\n    let renderer = null;\n    let started = false, closed = false;\n    let dpr = 1, hidden = false, frameCostMs = 0;\n    let looping = false, seed = "", archetype = "", lastSnapshotAt = Number.NEGATIVE_INFINITY;\n    let canvas = null;\n    let onRestoring = null;\n    function snapshot() {\n      const r = renderer;\n      lastSnapshotAt = scope2.now();\n      return {\n        stats: r.getStats(),\n        initStats: r.getInitStats(),\n        ready: r.isReady(),\n        contextLost: r.isContextLost(),\n        elapsed: r.elapsedSeconds(),\n        looping,\n        seed,\n        archetype\n      };\n    }\n    function postSnapshot() {\n      if (renderer && !closed) scope2.post({ type: "snapshot", snapshot: snapshot() });\n    }\n    function init(command) {\n      if (started) return;\n      started = true;\n      dpr = command.dpr || 1;\n      hidden = command.hidden;\n      const frames = scope2.frames;\n      if (!frames) {\n        scope2.post({ type: "unsupported", reason: "worker-raf-unavailable" });\n        return;\n      }\n      const target = command.canvas;\n      let gl = null;\n      try {\n        gl = target.getContext("webgl2", { ...SCENERY_GL_FLAGS });\n      } catch {\n      }\n      if (!gl) {\n        scope2.post({ type: "unsupported", reason: "webgl2-unavailable" });\n        return;\n      }\n      canvas = target;\n      onRestoring = () => {\n        if (renderer && !closed) scope2.post({ type: "context-restoring" });\n      };\n      target.addEventListener("webglcontextrestored", onRestoring);\n      const surface = {\n        canvas: target,\n        gl,\n        external: true,\n        raf: (callback) => frames.request(callback),\n        cancelRaf: (id) => frames.cancel(id),\n        setTimeout: (callback, delay) => scope2.setTimeout(callback, delay),\n        clearTimeout: (id) => scope2.clearTimeout(id),\n        devicePixelRatio: () => dpr,\n        documentHidden: () => hidden,\n        reducedMotion: command.options.reduced,\n        setAttributes(values) {\n          if (values.seed === seed && values.archetype === archetype) return;\n          seed = values.seed;\n          archetype = values.archetype;\n          if (renderer?.isReady()) postSnapshot();\n        },\n        frameCost: () => frameCostMs,\n        attach(handle2) {\n          renderer = handle2;\n          handle2.onShaderPackEvent((event) => {\n            if (!closed) scope2.post({ type: "pack-event", event, snapshot: snapshot() });\n          });\n        },\n        onLoopChange(value) {\n          looping = value;\n          postSnapshot();\n        },\n        onFrame() {\n          if (!looping || scope2.now() - lastSnapshotAt >= SCENERY_WORKER_STATS_INTERVAL_MS) postSnapshot();\n        }\n      };\n      const options = {\n        registry: deps.registry,\n        now: deps.now,\n        groundId: command.options.groundId,\n        idleAfterMs: command.options.idleAfterMs,\n        asyncInit: command.options.asyncInit,\n        shaderPack: command.options.shaderPack ?? null,\n        weather: command.weather,\n        onInitStage: (stage, ms) => {\n          if (!closed) scope2.post({ type: "init-stage", stage, ms });\n        },\n        onReady: () => {\n          if (!closed) scope2.post({ type: "ready", snapshot: snapshot() });\n        },\n        onContextLost: () => {\n          if (!closed) scope2.post({ type: "context-lost", snapshot: snapshot() });\n        },\n        onContextRestored: () => {\n          if (!closed) scope2.post({ type: "context-restored", snapshot: snapshot() });\n        },\n        onFallback: (reason) => {\n          if (!closed) scope2.post({ type: "failed", reason, snapshot: snapshot() });\n        }\n      };\n      const handle = mountSceneryRenderer(surface, options);\n      if (command.width > 0 && command.height > 0) handle.setSize(command.width, command.height);\n      if (!command.active) handle.setActive(false);\n      postSnapshot();\n    }\n    function dispose() {\n      if (closed) return;\n      closed = true;\n      renderer?.dispose();\n      if (canvas && onRestoring) canvas.removeEventListener("webglcontextrestored", onRestoring);\n      renderer = null;\n      canvas = null;\n      onRestoring = null;\n      scope2.post({ type: "disposed" });\n      scope2.close();\n    }\n    return {\n      receive(command) {\n        if (!command || typeof command !== "object" || closed) return;\n        if (command.type === "init") {\n          init(command);\n          return;\n        }\n        if (command.type === "dispose") {\n          dispose();\n          return;\n        }\n        const r = renderer;\n        switch (command.type) {\n          case "resize":\n            dpr = command.dpr || 1;\n            r?.setSize(command.width, command.height);\n            return;\n          case "presentation":\n            r?.setPresentation(command.presentation);\n            return;\n          case "visibility":\n            hidden = command.hidden;\n            r?.wake();\n            return;\n          case "reduced-motion":\n            r?.setReducedMotion(command.reduced);\n            return;\n          case "active":\n            r?.setActive(command.active);\n            return;\n          case "pointer":\n            r?.setPointer(command.nx, command.ny);\n            return;\n          case "weather":\n            r?.applyWeatherState(command.payload);\n            return;\n          case "reseed":\n            r?.reseedTo(command.seed);\n            return;\n          case "clear-quarantine":\n            r?.clearQuarantine();\n            return;\n          case "frame-cost":\n            frameCostMs = normalizeFrameCost(command.ms);\n            return;\n          case "shader-pack": {\n            if (!r) {\n              scope2.post({ type: "pack-result", id: command.id, outcome: null, snapshot: emptySnapshot() });\n              return;\n            }\n            const id = command.id;\n            r.setShaderPack(command.source).then((outcome) => outcome, () => null).then((outcome) => {\n              if (!closed && renderer) scope2.post({ type: "pack-result", id, outcome, snapshot: snapshot() });\n            });\n            return;\n          }\n          default:\n            return;\n        }\n      }\n    };\n  }\n  function emptySnapshot() {\n    return {\n      stats: { frames: 0, fpsMode: 0, idle: false, seed: 0, archetype: "", width: 0, height: 0, pack: null },\n      initStats: { ready: false, failed: false, contextLost: false, parallelCompile: false, taskCount: 0, maxTaskMs: 0, totalInitMs: 0, stages: [] },\n      ready: false,\n      contextLost: false,\n      elapsed: 0,\n      looping: false,\n      seed: "",\n      archetype: ""\n    };\n  }\n\n  // src/scenery/scenery-worker-main.ts\n  function sceneryWorkerFrames() {\n    if (typeof requestAnimationFrame !== "function" || typeof cancelAnimationFrame !== "function") return null;\n    return {\n      request: (callback) => requestAnimationFrame(callback),\n      cancel: (id) => cancelAnimationFrame(id)\n    };\n  }\n  var scope = globalThis;\n  var runtime = createSceneryWorkerRuntime({\n    post: (reply) => scope.postMessage(reply),\n    close: () => scope.close(),\n    frames: sceneryWorkerFrames(),\n    setTimeout: (callback, delay) => scope.setTimeout(callback, delay),\n    clearTimeout: (id) => scope.clearTimeout(id),\n    now: () => scope.performance.now()\n  });\n  scope.addEventListener("message", (event) => runtime.receive(event.data));\n})();\n';
  }
});

// src/scenery/scenery-worker-source.ts
var scenery_worker_source_exports = {};
__export(scenery_worker_source_exports, {
  default: () => scenery_worker_source_default
});
var scenery_worker_source_default;
var init_scenery_worker_source = __esm({
  "src/scenery/scenery-worker-source.ts"() {
    "use strict";
    init_scenery_worker_main();
    scenery_worker_source_default = scenery_worker_main_default;
  }
});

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
  { name: "cirrus", w: 1024, h: 256, periodDeg: 360, el: [0, Math.PI / 2], sweep: 0.14, phaseGain: 0.45, texelRad: 61e-4 },
  { name: "hero", w: 2048, h: 512, periodDeg: 360, el: [-0.035, 1.14], sweep: 0.32, phaseGain: 1, texelRad: 31e-4 },
  { name: "bank", w: 2048, h: 512, periodDeg: 360, el: [-0.03, 0.82], sweep: 0.72, phaseGain: 1, texelRad: 31e-4 },
  { name: "near", w: 2048, h: 512, periodDeg: 360, el: [-0.03, Math.PI / 2], sweep: 1.22, phaseGain: 0.5, texelRad: 31e-4 }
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

uniform sampler2D uCloudLayer0;   // far cirrus
uniform sampler2D uCloudLayer1;   // hero cumulonimbus
uniform sampler2D uCloudLayer2;   // sky view and aerial perspective atlas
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
uniform vec4 uWeatherEnv;         // x: wetness, y: snowCover, z: rainIntensity, w: lightning
uniform vec4 uAtmosphereExt;      // x: fogBoost, y: overcast, z: nightFactor, w: precipType (0 dry, 1 rain, 2 snow)
uniform vec4 uSeasonTint;         // rgb: seasonal meadow tint, w: seasonId (0 spring, 1 summer, 2 autumn, 3 winter)
uniform vec4 uCloudMacro;         // x: coverage (0..1), y: archetype deckBoost (0..1), z: seedPhaseX, w: seedPhaseZ

const vec4 CLOUD_LAYER_PERIOD = ${vec4Of((L) => L.period)};
const vec4 CLOUD_LAYER_EL0 = ${vec4Of((L) => L.el[0])};
const vec4 CLOUD_LAYER_EL1 = ${vec4Of((L) => L.el[1])};
const vec4 CLOUD_LAYER_PHASE = ${vec4Of((L) => L.phaseGain)};
const vec3 SKY_LUMA = vec3(0.2126, 0.7152, 0.0722);

uniform vec4 uPreviousShift;
uniform vec4 uEncodedBanks; // cirrus, hero, sky view, near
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
// Both UVs are measured relative to the same canonical ray. Decode
// before mixing so even the byte fallback crossfades in linear light.
vec4 cloudLayerFetch(int i, vec2 uv) {
  if (i == 2) return vec4(0,0,0,1);
  float f = i == 0 ? uCloudFade.x : (i == 1 ? uCloudFade.y : uCloudFade.z);
  vec2 b = uv + vec2(uLayerShift[i],0.0);
  vec4 current = i == 0 ? textureLod(uCloudLayer0,b,0.0) :
    (i == 1 ? textureLod(uCloudLayer1,b,0.0) : textureLod(uCloudLayer3,b,0.0));
  current = decodeCloud(current,i);
  if (f >= 1.0) return current;
  vec2 a = uv + vec2(uPreviousShift[i],0.0);
  vec4 previous = i == 0 ? textureLod(uCloudPrev0,a,0.0) :
    (i == 1 ? textureLod(uCloudPrev1,a,0.0) : textureLod(uCloudPrev3,a,0.0));
  previous = decodeCloud(previous,i);
  return mix(previous, current, f);
}
vec4 cloudLayerSample(int i, float az, float el) {
  float v = (el-CLOUD_LAYER_EL0[i])/(CLOUD_LAYER_EL1[i]-CLOUD_LAYER_EL0[i]);
  if (v <= 0.0 || v > 1.0) return vec4(0,0,0,1);
  return cloudLayerFetch(i,vec2(az/CLOUD_LAYER_PERIOD[i]+0.5,v));
}

// The public sample returns opacity. Internally A is transmittance.
vec4 sampleBakedSkyRGBA(vec3 dir) {
  vec3 d = dir*inversesqrt(max(dot(dir,dir),1e-12));
  vec3 col = cloudSkyGradient(d,clamp(dot(d,uSunDir),-1.0,1.0));
  float T = 1.0;
  if (uCloudsEnabled > 0.5 && d.y > 0.0) {
    float el = asin(min(1.0,d.y));
    float az = dot(d.xz,d.xz) < 1e-10 ? 0.0 : atan(d.x,-d.z);
    for (int i=0; i<4; ++i) {
      if (i == 2 || (i != 0 && uCloudDeckEnabled < 0.5)) continue;
      vec4 layer = cloudLayerSample(i,az,el);
      col = layer.rgb + layer.a*col;
      T *= layer.a;
    }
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
uniform vec4 uHeroB[${MAX_HEROES}]; // first lobe, count, turbulence, density
uniform vec4 uHeroC[${MAX_HEROES}]; // anvil altitude, radius, half-thickness, enabled
uniform vec4 uLobes[${MAX_LOBES}];

float towerDensity(vec3 p, float lod) {
  float bottom = p.y-uBase;
  if (bottom < -190.0) return 0.0;
  float best = -1.0;
  for (int j=0; j<uHeroCount; ++j) {
    vec4 bounds = uHeroA[j];
    vec3 q = p - vec3(bounds.x,0.0,bounds.y);
    if (p.y > bounds.z || dot(q.xz,q.xz) > bounds.w*bounds.w) continue;
    vec4 shape = uHeroB[j];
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
    best = max(best,shape.w*smoothstep(-110.0,215.0,-edge)*(0.44+noise));
  }
  return max(best,0.0)*smoothstep(0.14,0.34,uMacroParams.x);
}
`;
var billows = `
float lowDensity(vec3 p, float lod) {
  float h = (p.y-uBase)/2100.0;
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
  float edge = core + 0.58*(erosion(q,lod)-0.47);
  float deck = smoothstep(0.72,1.0,cover)*smoothstep(-0.10,0.43,h)*profile;
  return max(0.12*deck,smoothstep(-0.045,0.20,edge)*profile);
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
  vec2 uv = pixel/uRes;
  float az = (uv.x-0.5)*uPeriod;
  float el = mix(uElRange.x,uElRange.y,uv.y);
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
    tau += width*density(p+(t+0.5*width)*light,0.45+float(j)*0.25);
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
  float end = min(tower ? 39000.0 : 27000.0,(uBase+(tower ? 12500.0 : 2100.0)-uRefAltitude)/y);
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
      first = min(first,mid-halfSpan);
      last = max(last,min(mid+halfSpan,(b.z-uRefAltitude)/y));
    }
    start = max(start,first);
    end = min(end,last);
  }` : ""}
  if (start >= end || dir.y <= 0.0) { outColor = vec4(0,0,0,1); return; }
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
  float jitter = (grain(pixel)-0.5)*0.29;
  vec3 L = vec3(0.0);
  float T = 1.0;
  float count = float(uQuality.x);
  for (int i=0; i<uQuality.x; ++i) {
    float f = float(i)/count;
    float s = tower ? f : f*(0.42+0.58*f);
    float ds = (end-start)/count * (tower ? 1.0 : 0.42+1.16*f+0.58/count);
    float t = mix(start,end,s) + (0.5+jitter)*ds;
    vec3 p = dir*t + vec3(0,uRefAltitude,0);
    float lod = max(0.0,log2(max(1.0,t*uTexelRad*0.032)));
    float rho = density(p,lod);
    if (rho <= 0.0001) continue;
    float height = clamp((p.y-uBase)/(tower ? 5200.0 : 1350.0),0.0,1.0);
    float tau = opticalDepth(p,light);
    float beer = exp(-tau);
    float powder = 1.0-exp(-rho*3.2);
    float sun = beer*(0.74+0.41*phase+0.038*rim)*(1.0+0.55*powder)
              + 0.58*exp(-0.28*tau)*(1.0+0.15*phase) + 0.22*exp(-0.08*tau);
    vec3 ambient = diffuse*(0.46+1.25*height)*(0.63+0.37*beer) + bounce*(1.0-height);
    // Thickness-dependent skylight keeps a storm ceiling sculpted even
    // when the directional source is almost fully obscured.
    float shelter = density(p + vec3(0,340,0),max(0.65,lod));
    float ambientOcclusion = (0.68+0.64*exp(-2.4*shelter))
      * mix(1.0,0.36+0.94*exp(-0.45*tau),uAir.y);
    vec3 scatter = ambient*ambientOcclusion + direct*sun*(1.0-0.78*uAir.y);
    scatter = mix(scatter,dot(scatter,vec3(0.21,0.72,0.07))*vec3(0.76,0.89,1.05),uAir.y*0.76);
    vec2 coord = vec2(0.5+191.0*min(t/48000.0,1.0),96.5+30.0*sqrt(y));
    vec3 tr = textureLod(uSkyView,coord/vec2(192,128),0.0).rgb;
    float extinction = rho*(tower ? 0.0054 : 0.0075)*ds;
    float a = 1.0-exp(-extinction);
    L += T*a*mix(air,scatter,tr);
    T *= 1.0-a;
    if (T < 0.001) break;
  }
  float visible = smoothstep(0.025,0.105,dir.y);
  if (tower) visible *= 1.0-smoothstep(uElRange.y-0.12,uElRange.y,asin(clamp(dir.y,0.0,1.0)));
  outColor = storeCloud(L*visible,mix(1.0,T,visible),pixel);
}`;
}
var HERO_FRAGMENT = volume(true);
var PUFF_FRAGMENT = volume(false);
var CIRRUS_FRAGMENT = field + projection + `
uniform float uCirrus;
void main() {
  vec2 pixel;
  vec3 d = direction(pixel);
  vec2 plane = d.xz/max(d.y,0.045);
  vec3 p = vec3(plane.x, -uScroll*0.000125, plane.y);
  vec4 jet = weatherNoise(p*vec3(0.27,1.0,0.27),1.0,0.0);
  // Sample along a sheared, curling wind field. Vary the noise slice
  // across the jet to avoid repeating a single strip of the 3D volume.
  p.xz = rotateXZ(p.xz,0.31) + (jet.ba-0.5)*0.24;
  p.y += dot(p.xz,vec2(0.12,0.57));
  p.z += 0.25*jet.r + 0.12*sin(1.8*p.x + jet.g);
  vec4 veil = weatherNoise(p*vec3(0.41,1.0,2.1),1.0,0.0);
  float fiber = weatherNoise(p*vec3(0.89,1.0,6.7),1.0,0.5).r;
  float a = smoothstep(0.08,0.34,d.y)*smoothstep(0.28,0.73,jet.r)
    * smoothstep(0.26,0.82,0.48*veil.r+0.52*fiber);
  a *= 0.58*uCirrus*uMacroParams.w*(1.0-0.7*uAir.y)*smoothstep(0.0,0.25,uMacroParams.x);
  vec3 L = directLight(uSkyView,10.0)*(0.68+0.19*hgLobe(dot(d,localLight(uLight)),0.67));
  outColor = storeCloud(L*a,1.0-a,pixel);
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
    float low = uBase-210.0+2310.0*f;
    vec2 h = rotateXZ(origin+uLight.xz*(high/y),6.2831853*uShadowPhase.x);
    vec2 l = rotateXZ(origin+uLight.xz*(low/y),6.2831853*uShadowPhase.y);
    tau.x += towerDensity(vec3(h.x,high,h.y),1.1)*11500.0*0.0054;
    tau.y += lowDensity(vec3(l.x,low,l.y),1.1)*2310.0*0.0075;
  }
  outColor = vec4(exp(-tau/(float(count)*y)),1.0,1.0);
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
  return { tex, fbo, w, h, halfFloat };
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
  ambientTilesPerSec: { slow: 100, normal: 120 },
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
  ambientTilesPerSec: { slow: 224, normal: 272 },
  burstTiles: 9,
  layers: LAYERS.map((layer, i) => cloneLayer(layer, i === 1 || i === 2 ? 2 : 1)),
  maxDpr: 1.5,
  maxBackingPixels: 4e6
};
var RAIL_COMPACT_SKY_PROFILE = {
  id: "rail-compact",
  tier: 1,
  ambientTilesPerSec: { slow: 25, normal: 30 },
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
var MORPH_FADE = { slow: 1.6, normal: 1.2, off: 1.2 };
var BURST_FADE = 0.3;
var SWEEP_REF_M = 1e3;
var RISE_SPEED = 0.85;
var SUN_REBAKE_RAD = 4 * DEG;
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
  res.profile = allocatedProfile(profile, res);
}
function allocatedProfile(profile, res) {
  return { ...profile, vram: estimateSkyVramBytes(
    profile,
    profile.enabledLayers,
    res.units.map((unit) => !!unit?.B.halfFloat),
    res.air.view.halfFloat
  ) };
}
function warmUpUnit(gl, unit, snap, setupUnit) {
  const maxWidth = unit.index === SHADOW_UNIT ? 128 : unit.index === 0 ? 256 : 512;
  const w = Math.min(unit.w, maxWidth);
  const h = Math.max(1, Math.round(unit.h * w / unit.w));
  const texelRad = unit.texelRad * unit.w / w;
  unit.B.snapshot = snap;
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

void main() {
  vec3 d = normalize(uCamForward + uCamRight * vNdc.x * uCamTan.x + uCamUp * vNdc.y * uCamTan.y);
  oFrag = vec4(galleryGrade(sampleBakedSky(d)), 1.0);
}`;
var GALLERY_DISPLAY = {
  backdropFragment: GALLERY_BACKDROP,
  precipVertex: precipitationVertex({ rainLength: 0.37, rainOpacity: 0.68, snowSize: 0.81 })
};

// src/scenery/sky-atmosphere.ts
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
    gl.bindFramebuffer(gl.FRAMEBUFFER, t.fbo);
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
    made.fallbackLayer = makeSolid(gl, [0, 0, 0, 255], gl.CLAMP_TO_EDGE);
    made.fallbackShadow = makeSolid(gl, [255, 255, 255, 255], gl.REPEAT);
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
    made.air = makeAtmosphere(gl);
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
  const { params, theta, effectiveCloudBase, resolvedArchetype } = ctx;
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
    function phase(i) {
      const layer = ctx.profile.layers[i];
      return Math.round(-theta[i] * layer.w / layer.period) / layer.w;
    }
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
      bakedPhase: index < 4 ? phase(index) : 0,
      shadowPhases: [phase(1), phase(3)],
      timestamp: ctx.timestamp,
      light: ctx.light,
      atmosphere: [params.haze + 2 * params.fogBoost, params.overcast, params.nightFactor],
      refAltitude: params.refAltitudeM
    };
  }
  return { compFor, makeSnap };
}
function createSkyBakeSetup(gl, ctx) {
  function setupUnit(unit, snap, q, size) {
    const res = ctx.res;
    const i = unit.index, layer = unit.spec;
    const prog = i === 1 ? res.hero : i === 3 ? res.puff : i === 0 ? res.cirrus : res.shadow;
    const u = prog.u;
    const P = PRESET_DATA[snap.preset] ?? PRESET_DATA.summer;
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
function phaseDelta(display, baked) {
  const delta = display - baked;
  return delta - Math.round(delta);
}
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
    const units = ctx.res?.units;
    const shift = (i, bank) => phaseDelta(ctx.layerShift(i), units?.[i]?.[bank].snapshot?.bakedPhase ?? 0);
    if (loc.uLayerShift) g.uniform4f(loc.uLayerShift, shift(0, "B"), shift(1, "B"), 0, shift(3, "B"));
    if (loc.uPreviousShift) g.uniform4f(loc.uPreviousShift, shift(0, "A"), shift(1, "A"), 0, shift(3, "A"));
    if (loc.uEncodedBanks) {
      const encoded = (i) => units?.[i]?.B.halfFloat ? 0 : 1;
      g.uniform4f(loc.uEncodedBanks, encoded(0), encoded(1), ctx.res?.air.view.halfFloat ? 0 : 1, encoded(3));
    }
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
    if (loc.uShadowRotation) {
      const extent = ctx.profile.shadowExtentM;
      for (let k = 0; k < 4; k++) {
        const snap = units?.[SHADOW_UNIT]?.[k < 2 ? "B" : "A"].snapshot;
        const near = k % 2 === 1;
        const phase = phaseDelta(ctx.layerShift(near ? 3 : 1), snap?.shadowPhases[k % 2] ?? 0);
        const c = Math.cos(phase * 2 * Math.PI), s = Math.sin(phase * 2 * Math.PI);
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
function stageLead(unit, profile, mode, frameDt, burst) {
  const fade = burst ? BURST_FADE : MORPH_FADE[mode];
  const rate = profile.ambientTilesPerSec[mode === "slow" ? "slow" : "normal"];
  const bakeSec = burst ? Math.ceil(unit.totalTiles / profile.burstTiles) * frameDt : unit.totalTiles / rate;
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
    const snap = ctx.makeSnap(unit.index, ctx.params.quality, lead);
    unit.S.snapshot = snap;
    unit.stage = { snap, q, done: 0, burst, lead };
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
    if (profile.tier === 2 && dt > 1 / 60) {
      budget = Math.min(2 * budget, Math.round(budget * dt * 60));
    }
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
    if (dt <= 0) return;
    if (!unit.stage) startStage(unit, false);
    ambientDebt += profile.ambientTilesPerSec[mode === "slow" ? "slow" : "normal"] * dt;
    const cap = Math.max(profile.burstTiles, Math.ceil(profile.ambientTilesPerSec.normal / 6));
    const batch = Math.min(profile.burstTiles, Math.ceil(profile.ambientTilesPerSec.normal / 30));
    ambientDebt = Math.min(ambientDebt, cap);
    if (ambientDebt + 1e-9 < batch) return;
    const count = Math.min(Math.floor(ambientDebt + 1e-9), dt < 1 / 12 ? batch * 2 : cap);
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
    for (const unit of ctx.units) {
      if (!unit) continue;
      const snap = reducedMotion || dt <= 0 && (unit.burstFade || unit.pendingBurst);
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
  function applyWeatherState3(payload) {
    const previousPreset = params.preset, previousWeather = params.weather, previousCoverage = params.coverage;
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
    presetChanged = wasPresetChanged || compositionChanged || params.preset !== previousPreset || params.weather !== previousWeather && Math.abs(params.coverage - previousCoverage) > 0.15;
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
    applyWeatherState3({ ...weatherOptions, ...optionSeed !== void 0 ? { seed: normalizeSeed(optionSeed) } : {}, instantStyle: true });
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
  const layerShift = (i) => mod(-theta[i] / profile.layers[i].period, 1);
  const { compFor, makeSnap } = createSkySnapshots({
    params,
    theta,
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
  const { setupUnit, bindNoise } = bake;
  function bakeStage(unit, count) {
    const before = unit.stage.done;
    bakePxThisFrame += bake.bakeStage(unit, count);
    if (unit.stage.done > before) activeBakeLayer = unit.index;
    return unit.stage.done - before;
  }
  function previewUnit(unit) {
    const snap = makeSnap(unit.index, params.quality, 0);
    bakePxThisFrame += warmUpUnit(gl, unit, snap, setupUnit);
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
    return angleBetween(snap.sunW, sunW) > SUN_REBAKE_RAD || snap.refAltitude !== params.refAltitudeM || Math.abs(snap.atmosphere[2] - params.nightFactor) > 0.03 || Math.abs(snap.atmosphere[1] - params.overcast) > 0.02 || Math.abs(snap.atmosphere[0] - (params.haze + 2 * params.fogBoost)) > 0.02;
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
    let saved = null;
    try {
      saved = saveGL(gl);
      for (const c of SAVE_CAPS) gl.disable(gl[c]);
      gl.colorMask(true, true, true, true);
      gl.bindVertexArray(res.vao);
      gl.activeTexture(gl.TEXTURE1);
      gl.bindTexture(gl.TEXTURE_2D, null);
      if (!matchesAtmosphere(res.air.view, sunW[1], params.haze + 2 * params.fogBoost, params.overcast, params.nightFactor)) {
        updateAtmosphere(gl, res, makeSnap(0, params.quality, 0), false);
      }
      bindNoise();
      if (cold || presetChanged || compositionDirty) {
        previewAll();
        cold = false;
        presetChanged = false;
        compositionDirty = false;
      } else if (pendingPreviews.length) {
        previewUnit(res.units[pendingPreviews.shift()]);
      } else if (params.cloudsEnabled || fades.isTransitioning()) {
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
    setTier,
    setReducedMotion: fades.setReducedMotion,
    setParams,
    applyWeatherState: applyWeatherState3,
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
    getProfile: () => res?.profile ?? profile,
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
    vec3 sky = sampleBakedSky(up);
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
  vec3 key = normalize(mix(uSunDir, uMoonDir, smoothstep(0.05, 0.5, uAtmosphereExt.z)));
  float rs = clamp(dot(R, key), 0.0, 1.0);
  float alignment = dot(R.xz, key.xz) * inversesqrt(max(1e-6, dot(R.xz, R.xz) * dot(key.xz, key.xz)));
  float path = exp(-145.0 * max(0.0, 1.0 - alignment));
  float glints = smoothstep(0.10, 0.63, ripple + swell) / (1.0 + 0.18 * pixel);
  float low = 1.0 - smoothstep(0.16, 0.48, key.y);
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

// src/scenery/scenery-renderer.ts
var SCENERY_GL_FLAGS = Object.freeze({
  alpha: false,
  antialias: true,
  depth: true,
  stencil: false,
  powerPreference: "low-power",
  preserveDrawingBuffer: false
});
function sceneryState(now, elapsed, override, userSeed) {
  return evaluateRuntimeBlend(now, elapsed, override, userSeed);
}
function sceneryAttributes(state) {
  return { seed: String(state.seed), archetype: resolveArchetype(state.seed, state.archetype, state.weatherState.weather ?? "partly_cloudy") };
}
function nextReseedSeed(state) {
  const weather = state.weatherState.weather ?? "partly_cloudy";
  const arch = resolveArchetype(state.seed, state.archetype, weather);
  let next = state.seed;
  do {
    next = (next + 1) % 2147483647;
  } while (next === state.seed || state.archetype === "auto" && resolveArchetype(next, "auto", weather) === arch);
  return next;
}
function mountSceneryRenderer(surface, options) {
  const canvas = surface.canvas, external = surface.external;
  let presentationSet = false, restorePending = false;
  let presentation = { visible: false, width: 0, height: 0 };
  const now = options.now ?? (() => /* @__PURE__ */ new Date());
  const raf = surface.raf, cancel = surface.cancelRaf;
  const setTimer = surface.setTimeout, cancelTimer = surface.clearTimeout;
  let reduced = surface.reducedMotion;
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
  const center = () => {
    targetYaw = 0;
    targetPitch = 0;
    input.pointerX = 0.5;
    input.pointerY = 0.5;
    input.pointerActive = false;
  };
  const dragging = () => external ? !!presentation.dragging : !!surface.domDragging?.();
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
    precipOnly = false;
    lastSlot = -1;
  }
  let started = false;
  let clock = 0, lastActivityMs = 0, idle = false, precipOnly = false, lastSlot = -1, lastMode = 0;
  let drewLastTick = false, lastDrawWallMs = 0;
  const activity = () => {
    lastActivityMs = clock;
    idle = false;
    precipOnly = false;
    lastSlot = -1;
    drewLastTick = false;
    wake();
  };
  let active = true, disposed = false, lost = false, ready = false, initEpoch = 0, pending = null, looping = false;
  let override = options.weather == null ? null : { ...options.weather }, userSeed = options.initialUserSeed;
  let weatherDirty = true, appliedSeed;
  let frames = 0, elapsed = 0, previous = null, visibleBefore = false;
  let rawW = external ? 0 : surface.initialSize?.width ?? 0, rawH = external ? 0 : surface.initialSize?.height ?? 0;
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
    return selectInitialTier(rawW, rawH, surface.devicePixelRatio(), hiResSupported);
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
    const candidate = evaluateTierCandidate(current, rawW, rawH, surface.devicePixelRatio(), hiResSupported);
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
      if (rawW > 0 && rawH > 0 && candidate !== tier && evaluateTierCandidate(tier, rawW, rawH, surface.devicePixelRatio(), hiResSupported) === candidate) {
        sky2.setTier(candidate);
        if (visible()) wake(true);
      }
    }, TIER_HOLD_MS);
  }
  let gl = surface.gl;
  let sky2;
  let ground;
  let packDirty = false;
  const packs = createSceneryPackHost(() => {
    packDirty = true;
    lastSlot = -1;
    if (visible()) schedule();
  }, surface.frameCost);
  const cleanup = [];
  function setLooping(value) {
    if (looping === value) return;
    looping = value;
    surface.onLoopChange?.(value);
  }
  function stop() {
    if (pending !== null) cancel?.(pending);
    pending = null;
    previous = null;
    lastSlot = -1;
    drewLastTick = false;
    setLooping(false);
  }
  function schedule() {
    if (pending !== null) return;
    pending = raf?.(tick) ?? null;
    if (pending !== null) setLooping(true);
  }
  function initAllowed() {
    if (!active || disposed || lost || !gl || surface.documentHidden()) return false;
    if (external) return !presentationSet || presentation.visible && !presentation.paused && (presentation.width ?? 0) > 0 && (presentation.height ?? 0) > 0;
    return surface.domAllowed?.() ?? true;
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
    return sceneryState(now(), elapsed, override, userSeed);
  }
  function attributes(s = state()) {
    surface.setAttributes(sceneryAttributes(s));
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
      archetype: sceneryAttributes(s).archetype,
      width,
      height,
      pack: packs.pack()
    };
  }
  function fpsMode() {
    const cadence = packs.cadence();
    return Math.max(reduced || idle ? 6 : hiResSupported && !packs.pack() && !precipOnly ? 60 : 30, cadence?.active ? cadence.fps : 0);
  }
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
      display: GALLERY_DISPLAY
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
          const initial = state();
          nextSky.applyWeatherState({ ...initial.weatherState, seed: initial.seed, archetype: initial.archetype });
          nextSky.setRuntimeBlend(initial);
          const previewStart = performance.now();
          nextSky.stepBake(0, 0);
          tasks.onStage?.({ name: "sky preview", ms: performance.now() - previewStart });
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
      surface.devicePixelRatio(),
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
    surface.onFrame?.();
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
    const motion = Math.abs(targetYaw - yaw) > 1e-4 || Math.abs(targetPitch - pitch) > 1e-4 || sky2?.isTransitioning();
    const precip = !!(env?.precipEnabled && env.precipType > 0 && env.precipIntensity > 0.01);
    const unattended = !motion && (options.isIdle ? options.isIdle() : time - lastActivityMs >= (options.idleAfterMs ?? 5e3));
    precipOnly = unattended && precip;
    idle = unattended && !precip;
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
    } else schedule();
    visibleBefore = v;
  }
  function reseedTo(next) {
    userSeed = next;
    if (override?.seed !== void 0) override = { ...override, seed: next };
    weatherDirty = true;
    attributes();
    activity();
    wake(true);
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
        precipOnly = false;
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
      const next = nextReseedSeed(state());
      reseedTo(next);
      return next;
    },
    reseedTo,
    applyWeatherState(payload) {
      if (disposed) return;
      override = payload === null ? null : { ...payload };
      weatherDirty = true;
      attributes();
      activity();
      wake(true);
    },
    setReducedMotion(value) {
      reduced = value;
      sky2?.setReducedMotion(reduced);
      if (external || reduced) {
        center();
        yaw = 0;
        pitch = 0;
      }
      wake(true);
    },
    setSize(nextWidth, nextHeight) {
      if (nextWidth !== void 0) {
        rawW = nextWidth;
        width = Math.max(1, rawW);
      }
      if (nextHeight !== void 0) {
        rawH = nextHeight;
        height = Math.max(1, rawH);
      }
      scheduleTierCheck();
      activity();
      wake(true);
    },
    activity,
    wake,
    acceptsPointer: () => !reduced && visible() && !dragging(),
    centerPointer: center,
    elapsedSeconds: () => elapsed,
    isLooping: () => looping,
    dispose() {
      if (disposed) return;
      disposed = true;
      ready = false;
      initEpoch++;
      stop();
      flushInitWaiters();
      for (const fn of cleanup) fn();
      cleanup.length = 0;
      packs.dispose();
      clearResources();
      if (gl && !lost && !gl.isContextLost()) gl.getExtension("WEBGL_lose_context")?.loseContext();
      gl = null;
      surface.onDispose?.();
    }
  };
  surface.attach?.(handle);
  if (!gl) {
    fail("webgl2-unavailable");
    return handle;
  }
  function listen(name, fn) {
    canvas.addEventListener(name, fn);
    cleanup.push(() => canvas.removeEventListener(name, fn));
  }
  listen("webglcontextlost", (e) => {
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
  listen("webglcontextrestored", () => {
    if (disposed) return;
    clearResources();
    lost = false;
    if (!options.asyncInit && !initAllowed()) restorePending = true;
    else initialize(true);
  });
  if (options.shaderPack) void packs.setShaderPack(options.shaderPack);
  initialize();
  return handle;
}

// src/scenery/scenery-host.ts
var mounts = /* @__PURE__ */ new Set();
var retained = null;
function applyWeatherState(payload) {
  retained = payload === null ? null : { ...payload };
  for (const host of mounts) host.applyWeatherState(retained);
}
function retainedWeatherState() {
  return retained === null ? null : { ...retained };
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
  const page = external ? host : host.closest?.(".gal-plus") ?? host;
  const gallery = external ? null : page.closest?.("#bgal");
  const raf = options.raf ?? win?.requestAnimationFrame?.bind(win);
  const cancel = options.cancelRaf ?? win?.cancelAnimationFrame?.bind(win);
  const setTimer = options.setTimeout ?? win?.setTimeout?.bind(win) ?? globalThis.setTimeout;
  const cancelTimer = options.clearTimeout ?? win?.clearTimeout?.bind(win) ?? globalThis.clearTimeout;
  const mql = win?.matchMedia?.("(prefers-reduced-motion: reduce)") ?? null;
  let reduced = options.reduced ?? mql?.matches ?? false;
  let renderer;
  let pointerAttached = false;
  const center = () => renderer.centerPointer();
  const domDragging = () => doc.documentElement.hasAttribute("data-bdrag");
  const pointerMove = (event) => {
    if (!renderer.acceptsPointer()) {
      center();
      return;
    }
    const r = page.getBoundingClientRect(), e = event;
    if (r.width <= 0 || r.height <= 0) return;
    renderer.setPointer((e.clientX - r.left) / r.width * 2 - 1, 1 - (e.clientY - r.top) / r.height * 2);
  };
  function detachPointer() {
    if (!pointerAttached) return;
    page.removeEventListener("pointermove", pointerMove);
    page.removeEventListener("pointerleave", center);
    win?.removeEventListener?.("blur", center);
    pointerAttached = false;
  }
  function syncPointer() {
    if (external || reduced) detachPointer();
    else if (!pointerAttached) {
      page.addEventListener("pointermove", pointerMove);
      page.addEventListener("pointerleave", center);
      win?.addEventListener?.("blur", center);
      pointerAttached = true;
    }
  }
  const rect = external ? null : host.getBoundingClientRect?.();
  let intersecting = !rect || rect.width > 0 && rect.height > 0;
  let gl = null;
  try {
    const flags = { ...SCENERY_GL_FLAGS };
    gl = options.glFactory ? options.glFactory(canvas, flags) : canvas.getContext("webgl2", flags);
  } catch {
  }
  const frameCost = canvasFrameCost(canvas);
  Object.defineProperty(canvas, "__wsSceneryStats", { configurable: true, get: () => renderer.getStats() });
  const targets = host === canvas ? [canvas] : [host, canvas];
  function writeAttribute(target, key, value) {
    if (target.getAttribute?.(key) !== value) target.setAttribute?.(key, value);
  }
  function domAllowed() {
    const off = page.style?.getPropertyValue("--gal-off").trim();
    const inert = (el) => el.hasAttribute("inert") || el.inert;
    return !doc.documentElement?.hasAttribute("data-animation-paused") && intersecting && (!page.classList.contains("gal-plus") || page.hasAttribute("data-active") && !inert(page) && (!off || /^(0|0px|0%)$/.test(off))) && (!gallery || !inert(gallery) && !["hidden", "data-away", "data-session-hold"].some((a) => gallery.hasAttribute(a)));
  }
  const cleanup = [];
  function listen(target, name, fn) {
    target.addEventListener(name, fn);
    cleanup.push(() => target.removeEventListener(name, fn));
  }
  function attach(handle) {
    renderer = handle;
    if (!gl) return;
    mounts.add(handle);
    syncPointer();
    cleanup.push(detachPointer);
    if (!external) for (const target of /* @__PURE__ */ new Set([host, page])) for (const name of ["pointermove", "pointerdown", "wheel", "keydown"]) listen(target, name, handle.activity);
    listen(doc, "visibilitychange", () => handle.wake());
    listen(doc, "ws-page-visibility", () => handle.wake());
    if (mql) {
      const onMotion = (e) => {
        reduced = e ? !!e.matches : !!mql.matches;
        syncPointer();
        handle.setReducedMotion(reduced);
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
        if (domDragging()) center();
        handle.wake();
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
        handle.wake();
      });
      observer.observe(page);
      cleanup.push(() => observer.disconnect());
    }
    if (!external && typeof ResizeObserver !== "undefined") {
      const observer = new ResizeObserver((entries) => {
        let width, height;
        for (const entry of entries) if (entry.target === host) {
          const box = entry.borderBoxSize?.[0];
          width = box?.inlineSize ?? entry.contentRect.width;
          height = box?.blockSize ?? entry.contentRect.height;
        }
        handle.setSize(width, height);
      });
      observer.observe(host);
      cleanup.push(() => observer.disconnect());
    }
    if (!external && win) listen(win, "resize", () => {
      const r = host.getBoundingClientRect();
      handle.setSize(r.width, r.height);
    });
  }
  return mountSceneryRenderer({
    canvas,
    gl,
    external,
    raf,
    cancelRaf: cancel,
    setTimeout: setTimer,
    clearTimeout: cancelTimer,
    devicePixelRatio: () => win?.devicePixelRatio || 1,
    documentHidden: () => !!doc.hidden,
    reducedMotion: reduced,
    initialSize: rect ? { width: rect.width, height: rect.height } : void 0,
    domAllowed,
    domDragging,
    setAttributes(values) {
      for (const target of targets) {
        writeAttribute(target, "data-scenery-seed", values.seed);
        writeAttribute(target, "data-scenery-archetype", values.archetype);
      }
    },
    frameCost,
    attach,
    onDispose() {
      mounts.delete(renderer);
      for (const fn of cleanup) fn();
      cleanup.length = 0;
      if (created) canvas.remove();
    }
  }, {
    registry: options.registry,
    now: options.now,
    yieldTask: options.yieldTask,
    isIdle: options.isIdle,
    idleAfterMs: options.idleAfterMs,
    groundId: options.groundId,
    shaderPack: options.shaderPack,
    asyncInit: options.asyncInit,
    weather: retained,
    initialUserSeed: options.initialUserSeed,
    onReady: options.onReady,
    onContextLost: options.onContextLost,
    onContextRestored: options.onContextRestored,
    onInitStage: options.onInitStage,
    onFallback: options.onFallback
  });
}

// src/lib/offscreen-worker.ts
function startBlobWorker(win, source, name) {
  const host = win;
  let url = "";
  try {
    const WorkerCtor = host.Worker, BlobCtor = host.Blob, urls = host.URL;
    if (typeof WorkerCtor !== "function" || typeof BlobCtor !== "function" || typeof urls?.createObjectURL !== "function") return null;
    url = urls.createObjectURL(new BlobCtor([source], { type: "text/javascript" }));
    const worker = new WorkerCtor(url, { type: "classic", name });
    const blobUrl = url;
    let terminated = false;
    return {
      worker,
      url: blobUrl,
      get terminated() {
        return terminated;
      },
      terminate() {
        if (terminated) return;
        terminated = true;
        try {
          worker.terminate();
        } finally {
          revoke(host, blobUrl);
        }
      }
    };
  } catch {
    if (url) revoke(host, url);
    return null;
  }
}
function revoke(host, url) {
  try {
    host.URL?.revokeObjectURL?.(url);
  } catch {
  }
}
function supportsOffscreenTransfer(win) {
  try {
    const host = win;
    return !!host && typeof host.Worker === "function" && typeof host.Blob === "function" && typeof host.URL?.createObjectURL === "function" && typeof host.OffscreenCanvas === "function" && typeof host.HTMLCanvasElement?.prototype?.transferControlToOffscreen === "function";
  } catch {
    return false;
  }
}
function transferCanvas(canvas) {
  try {
    return canvas.transferControlToOffscreen();
  } catch {
    return null;
  }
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

// src/scenery/scenery-worker-proxy.ts
var SCENERY_WORKER_DISPOSE_GRACE_MS = 1e3;
var OWNER = "scenery-worker";
var proxySerial = 0;
function mountSceneryWorkerProxy(options, deps) {
  const host = options.host, doc = host.ownerDocument, win = doc.defaultView;
  const pointerKey = `pointer-${++proxySerial}`;
  const created = !host.querySelector("canvas");
  let canvas = host.querySelector("canvas") ?? doc.createElement("canvas");
  if (created) {
    canvas.className = "gl-scenery-canvas";
    canvas.setAttribute("aria-hidden", "true");
    host.appendChild(canvas);
  }
  let mode = "worker";
  let inner = null;
  let innerUnsubscribe = null;
  let worker = null;
  let snapshot = null;
  let override = deps.retainedWeather(), weatherTouched = false, userSeed;
  let presentation = { visible: false }, presentationSet = false;
  let active = true, awaitingRestore = false;
  const reducedQuery = win.matchMedia?.("(prefers-reduced-motion: reduce)") ?? null;
  let reduced = options.reduced ?? reducedQuery?.matches ?? false;
  let hidden = !!doc.hidden;
  let dpr = win.devicePixelRatio || 1;
  const sent = { active, hidden, dpr, presentation: null };
  let pointer = null;
  let pointerTicket = null, recenter = false;
  let stopResolution = () => {
  };
  let graceTimer = null;
  let packSerial = 0, lastPack = options.shaderPack ?? null;
  let quarantineHeld = false, reloadSerial = null;
  let innerQuarantineNotice = false;
  let quarantineReason = "slow-frames", workerReloadPending = false;
  const pendingPacks = /* @__PURE__ */ new Map();
  const packListeners = /* @__PURE__ */ new Set();
  const cleanup = [];
  let lease = null, leaseRaf = -1;
  function post(command, transfer) {
    if (mode !== "worker" || !worker) return false;
    try {
      if (transfer) worker.worker.postMessage(command, transfer);
      else worker.worker.postMessage(command);
      return true;
    } catch {
      return false;
    }
  }
  const targets = () => [host, canvas];
  function writeAttributes(values) {
    for (const target of targets()) {
      if (target.getAttribute("data-scenery-seed") !== values.seed) target.setAttribute("data-scenery-seed", values.seed);
      if (target.getAttribute("data-scenery-archetype") !== values.archetype) target.setAttribute("data-scenery-archetype", values.archetype);
    }
  }
  const elapsed = () => snapshot?.elapsed ?? 0;
  const mirroredState = () => sceneryState(/* @__PURE__ */ new Date(), elapsed(), override, userSeed);
  function visible(value) {
    return value.visible && !value.paused;
  }
  function engaged() {
    return active && !hidden && visible(presentation);
  }
  function leaseActive() {
    return mode === "worker" && engaged();
  }
  function apply(next) {
    snapshot = next;
    if (next.seed) writeAttributes({ seed: next.seed, archetype: next.archetype });
    const raf = next.looping ? 1 : 0;
    if (lease && raf !== leaseRaf) {
      leaseRaf = raf;
      lease.setResources({ raf });
    }
  }
  function emitPack(event) {
    for (const listener of [...packListeners]) listener(event);
  }
  function notifyRestoring() {
    awaitingRestore = false;
    const EventCtor = win.Event ?? Event;
    canvas.dispatchEvent(new EventCtor("webglcontextrestored"));
  }
  function receive(reply) {
    if (mode !== "worker" && !(mode === "disposed" && reply?.type === "disposed")) return;
    if (!reply || typeof reply !== "object") return;
    switch (reply.type) {
      case "snapshot":
        apply(reply.snapshot);
        return;
      case "init-stage":
        options.onInitStage?.(reply.stage, reply.ms);
        return;
      case "ready":
        apply(reply.snapshot);
        options.onReady?.(copyInitStats(reply.snapshot.initStats));
        return;
      case "context-lost":
        awaitingRestore = true;
        apply(reply.snapshot);
        options.onContextLost?.();
        return;
      case "context-restoring":
        notifyRestoring();
        return;
      case "context-restored":
        awaitingRestore = false;
        apply(reply.snapshot);
        options.onContextRestored?.(copyInitStats(reply.snapshot.initStats));
        return;
      case "failed":
        apply(reply.snapshot);
        options.onFallback?.(reply.reason);
        return;
      case "pack-event":
        apply(reply.snapshot);
        if (reply.event.type === "quarantine") {
          quarantineHeld = true;
          quarantineReason = reply.event.reason;
          workerReloadPending = false;
        } else if (reply.event.type === "committed") {
          if (reply.snapshot.stats.pack) quarantineHeld = false;
          workerReloadPending = false;
        } else if (reply.event.type === "error") {
          workerReloadPending = false;
        }
        emitPack(reply.event);
        return;
      case "pack-result": {
        apply(reply.snapshot);
        const resolve = pendingPacks.get(reply.id);
        pendingPacks.delete(reply.id);
        resolve?.(reply.outcome);
        return;
      }
      case "unsupported":
        fallback();
        return;
      case "disposed":
        stopWorker();
        return;
      default:
        return;
    }
  }
  function stopWorker() {
    if (graceTimer !== null) win.clearTimeout(graceTimer);
    graceTimer = null;
    worker?.terminate();
  }
  function releaseWorkerSide() {
    stopResolution();
    cancelPointer();
    lease?.dispose("scenery worker released");
    lease = null;
  }
  function fallback() {
    if (mode !== "worker") return;
    mode = "main";
    releaseWorkerSide();
    stopWorker();
    const fresh = canvas.cloneNode(false);
    if (canvas.parentNode) canvas.parentNode.replaceChild(fresh, canvas);
    else host.appendChild(fresh);
    canvas = fresh;
    if (awaitingRestore) notifyRestoring();
    if (mode === "main") mountInner();
  }
  function onInnerPack(event) {
    if (event.type === "quarantine") innerQuarantineNotice = true;
    if (!quarantineHeld && !innerQuarantineNotice || event.type !== "committed" || !inner?.getStats().pack) {
      emitPack(event);
      return;
    }
    innerQuarantineNotice = false;
    quarantineHeld = false;
    const serial = packSerial;
    const replaced = reloadSerial !== null && reloadSerial !== serial && (!lastPack || lastPack.id !== event.id || lastPack.layer !== event.layer || lastPack.rev !== event.rev);
    reloadSerial = null;
    emitPack(event);
    if (replaced && serial === packSerial && mode === "main") void inner.setShaderPack(lastPack);
  }
  function mountInner() {
    const main = { ...options, reduced };
    if (userSeed !== void 0) main.initialUserSeed = userSeed;
    if (quarantineHeld || packSerial) delete main.shaderPack;
    const handle2 = deps.mountMain(main);
    if (mode === "disposed") {
      handle2.dispose();
      return;
    }
    inner = handle2;
    innerUnsubscribe = handle2.onShaderPackEvent(onInnerPack);
    if (!active) handle2.setActive(false);
    if (weatherTouched) handle2.applyWeatherState(override);
    if (presentationSet) handle2.setPresentation({ ...presentation });
    syncPointer();
    const latest = pendingPacks.get(packSerial);
    pendingPacks.delete(packSerial);
    for (const resolve of pendingPacks.values()) resolve({ ok: false, superseded: true });
    pendingPacks.clear();
    const outcome = packSerial && !quarantineHeld ? handle2.setShaderPack(lastPack) : null;
    latest?.(outcome);
    const pendingReload = workerReloadPending && quarantineHeld && lastPack ? { id: lastPack.id, layer: lastPack.layer, rev: lastPack.rev, reason: quarantineReason } : null;
    workerReloadPending = false;
    if (pendingReload) emitPack({ type: "quarantine", ...pendingReload });
  }
  function acceptsPointer() {
    return engaged() && !reduced && !presentation.dragging && !doc.hidden;
  }
  function cancelPointer() {
    if (pointer && (pointer.nx === null || pointer.ny === null)) recenter = true;
    pointerTicket?.cancel();
    pointerTicket = null;
    pointer = null;
  }
  function syncPointer() {
    if (!acceptsPointer()) {
      cancelPointer();
      return;
    }
    if (recenter && (mode === "worker" || inner)) {
      recenter = false;
      handle.setPointer(null, null);
    }
  }
  function queuePointer() {
    if (pointerTicket) return;
    const ticket = layoutSchedulerFor(win)?.writePhase(() => {
      if (pointerTicket !== ticket) return;
      if (!acceptsPointer()) {
        cancelPointer();
        return;
      }
      pointerTicket = null;
      const value = pointer;
      pointer = null;
      if (value) post({ type: "pointer", ...value });
    }, { owner: OWNER, key: pointerKey });
    if (ticket?.queued) pointerTicket = ticket;
    else pointer = null;
  }
  function syncPresentation() {
    if (!presentationSet) return;
    const previous = sent.presentation;
    const initialSuspend = !previous && !visible(presentation);
    if (!initialSuspend && (!active || hidden)) return;
    if (previous && !visible(previous) && !visible(presentation)) return;
    if (visible(presentation) && dpr !== sent.dpr) {
      const { width = 0, height = 0 } = presentation;
      if (post({ type: "resize", width, height, dpr })) sent.dpr = dpr;
    }
    if (previous && presentation.visible === previous.visible && presentation.paused === previous.paused && presentation.width === previous.width && presentation.height === previous.height && presentation.theme === previous.theme && presentation.dragging === previous.dragging) return;
    if (post({ type: "presentation", presentation })) sent.presentation = presentation;
  }
  function syncState(reason) {
    if (mode === "worker") {
      const previous = sent.presentation;
      const lifecycleChanged = active !== sent.active || hidden !== sent.hidden;
      syncPresentation();
      if (active !== sent.active && post({ type: "active", active })) sent.active = active;
      if (hidden !== sent.hidden && post({ type: "visibility", hidden })) sent.hidden = hidden;
      if (lifecycleChanged || previous !== sent.presentation) lease?.sync(reason);
    }
    syncPointer();
  }
  function listen(target, name, fn) {
    target.addEventListener(name, fn);
    cleanup.push(() => target.removeEventListener(name, fn));
  }
  function watchMedia(query, fn) {
    if (!query || typeof query.addEventListener !== "function") return () => {
    };
    query.addEventListener("change", fn);
    return () => query.removeEventListener("change", fn);
  }
  function wireDom() {
    const onVisibility = () => {
      const next = !!doc.hidden;
      if (next === hidden) return;
      hidden = next;
      syncState("visibility");
    };
    listen(doc, "visibilitychange", onVisibility);
    listen(doc, "ws-page-visibility", onVisibility);
    const stopReduced = watchMedia(reducedQuery, () => {
      const next = !!reducedQuery?.matches;
      if (next === reduced) return;
      reduced = next;
      if (mode === "worker") post({ type: "reduced-motion", reduced });
      syncPointer();
    });
    cleanup.push(stopReduced);
  }
  function watchResolution() {
    const armResolution = () => {
      stopResolution();
      const query = win.matchMedia?.(`(resolution: ${dpr}dppx)`) ?? null;
      stopResolution = watchMedia(query, () => {
        dpr = win.devicePixelRatio || 1;
        armResolution();
        syncPresentation();
      });
    };
    armResolution();
  }
  const handle = {
    workerMode: () => mode === "worker",
    setShaderPack(source) {
      if (mode === "disposed") return Promise.resolve(null);
      lastPack = source;
      const id = ++packSerial;
      if (mode === "main") return inner && !quarantineHeld ? inner.setShaderPack(source) : Promise.resolve(null);
      if (!source) workerReloadPending = false;
      const result = new Promise((resolve) => pendingPacks.set(id, resolve));
      if (!post({ type: "shader-pack", id, source })) fallback();
      return result;
    },
    onShaderPackEvent(listener) {
      packListeners.add(listener);
      return () => {
        packListeners.delete(listener);
      };
    },
    clearQuarantine() {
      if (mode === "disposed") return;
      const noSource = !lastPack && (quarantineHeld || innerQuarantineNotice);
      if (noSource) {
        const cancelReload = reloadSerial !== null;
        quarantineHeld = false;
        innerQuarantineNotice = false;
        workerReloadPending = false;
        reloadSerial = null;
        if (cancelReload) void inner?.setShaderPack(null);
      }
      if (mode === "worker") {
        if (quarantineHeld) workerReloadPending = true;
        if (!post({ type: "clear-quarantine" })) fallback();
      } else if (inner) {
        inner.clearQuarantine();
        if (quarantineHeld && lastPack) {
          reloadSerial = packSerial;
          void inner.setShaderPack(lastPack);
        }
      }
      if (noSource) emitPack({ type: "reload-no-source" });
    },
    setPresentation(value) {
      if (mode === "disposed") return;
      presentation = { ...presentation, ...value };
      presentationSet = true;
      inner?.setPresentation(value);
      syncState("presentation");
    },
    setPointer(nx, ny) {
      if (mode === "disposed") return;
      if (!acceptsPointer()) {
        if (nx === null || ny === null) recenter = true;
        return;
      }
      if (mode === "main") {
        inner?.setPointer(nx, ny);
        return;
      }
      pointer = { nx, ny };
      queuePointer();
    },
    getInitStats() {
      if (mode === "main" && inner) return inner.getInitStats();
      return snapshot ? copyInitStats(snapshot.initStats) : emptyInitStats();
    },
    getStats() {
      if (mode === "main" && inner) return inner.getStats();
      if (snapshot) return { ...snapshot.stats };
      const state = mirroredState();
      return {
        frames: 0,
        fpsMode: 0,
        idle: false,
        seed: state.seed,
        archetype: sceneryAttributes(state).archetype,
        width: presentation.width ?? 0,
        height: presentation.height ?? 0,
        pack: null
      };
    },
    isReady() {
      if (mode === "main") return inner?.isReady() ?? false;
      return mode === "worker" && !!snapshot?.ready;
    },
    isContextLost() {
      if (mode === "main") return inner?.isContextLost() ?? false;
      return !!snapshot?.contextLost;
    },
    setActive(value) {
      if (mode === "disposed") return;
      active = value;
      inner?.setActive(value);
      syncState("active");
    },
    reseed() {
      if (mode === "main" && inner) return inner.reseed();
      const next = nextReseedSeed(mirroredState());
      userSeed = next;
      if (override?.seed !== void 0) {
        override = { ...override, seed: next };
        weatherTouched = true;
      }
      if (mode === "worker") {
        writeAttributes(sceneryAttributes(mirroredState()));
        post({ type: "reseed", seed: next });
      }
      return next;
    },
    applyWeatherState(payload) {
      if (mode === "disposed") return;
      override = payload === null ? null : { ...payload };
      weatherTouched = true;
      if (mode === "main") {
        inner?.applyWeatherState(payload);
        return;
      }
      writeAttributes(sceneryAttributes(mirroredState()));
      post({ type: "weather", payload: override });
    },
    dispose() {
      if (mode === "disposed") return;
      const previous = mode;
      mode = "disposed";
      for (const fn of cleanup) fn();
      cleanup.length = 0;
      if (previous === "worker") releaseWorkerSide();
      for (const resolve of pendingPacks.values()) resolve(null);
      pendingPacks.clear();
      packListeners.clear();
      workerReloadPending = false;
      if (previous === "worker" && worker) {
        const current2 = worker;
        try {
          current2.worker.postMessage({ type: "dispose" });
        } catch {
        }
        graceTimer = win.setTimeout(() => {
          graceTimer = null;
          current2.terminate();
        }, SCENERY_WORKER_DISPOSE_GRACE_MS);
      }
      innerUnsubscribe?.();
      innerUnsubscribe = null;
      inner?.dispose();
      inner = null;
      if (created) canvas.remove();
      deps.onDispose?.(handle);
    }
  };
  wireDom();
  worker = startBlobWorker(win, deps.source, "scenery");
  const offscreen = worker ? transferCanvas(canvas) : null;
  if (!worker || !offscreen) {
    worker?.terminate();
    worker = null;
    mode = "main";
    if (created) canvas.remove();
    mountInner();
    return handle;
  }
  const current = worker;
  current.worker.addEventListener("message", (event) => receive(event.data));
  current.worker.addEventListener("error", (event) => {
    event.preventDefault?.();
    if (worker === current) fallback();
  });
  Object.defineProperty(canvas, "__wsSceneryStats", { configurable: true, get: () => handle.getStats() });
  canvasFrameCost(canvas, (ms) => {
    post({ type: "frame-cost", ms });
  });
  watchResolution();
  lease = activityLeaseFor(win)?.register({
    owner: OWNER,
    surface: "scenery:worker",
    releaseCondition: "scenery hidden | paused | inactive | disposed",
    isActive: leaseActive
  }) ?? null;
  if (lease) {
    leaseRaf = 0;
    lease.setResources({ raf: 0 });
  }
  writeAttributes(sceneryAttributes(mirroredState()));
  const init = {
    type: "init",
    canvas: offscreen,
    width: 0,
    height: 0,
    dpr,
    hidden,
    active,
    weather: override === null ? null : { ...override },
    options: {
      groundId: options.groundId,
      idleAfterMs: options.idleAfterMs,
      asyncInit: options.asyncInit,
      shaderPack: options.shaderPack ?? null,
      reduced
    }
  };
  if (!post(init, [offscreen])) fallback();
  return handle;
}
function copyInitStats(stats) {
  return { ...stats, stages: stats.stages.map((stage) => ({ ...stage })) };
}
function emptyInitStats() {
  return { ready: false, failed: false, contextLost: false, parallelCompile: false, taskCount: 0, maxTaskMs: 0, totalInitMs: 0, stages: [] };
}

// src/scenery/scenery-mount.ts
var SCENERY_MAIN_THREAD_HOOKS = ["registry", "glFactory", "now", "raf", "cancelRaf", "setTimeout", "clearTimeout", "yieldTask", "isIdle"];
var bundledWorkerSource = null;
void Promise.resolve().then(() => (init_scenery_worker_source(), scenery_worker_source_exports)).then(
  (module) => {
    bundledWorkerSource = module.default;
  },
  () => {
  }
);
function sceneryWorkerEligible(options, source) {
  if (!source || options.externalPresentation !== true) return false;
  const host = options.host;
  if (!host || host.tagName === "CANVAS") return false;
  const hooks = options;
  if (SCENERY_MAIN_THREAD_HOOKS.some((key) => hooks[key] !== void 0)) return false;
  const win = host.ownerDocument?.defaultView;
  if (!win) return false;
  try {
    if (win.__wsSceneryRenderMode === "main") return false;
  } catch {
    return false;
  }
  return supportsOffscreenTransfer(win);
}
function createSceneryMount(deps) {
  const proxies = /* @__PURE__ */ new Set();
  return {
    mount(options) {
      const source = deps.workerSource();
      if (!sceneryWorkerEligible(options, source)) return deps.mountMain(options);
      const proxy = mountSceneryWorkerProxy(options, {
        source,
        mountMain: deps.mountMain,
        retainedWeather: deps.retainedWeather,
        onDispose: (disposed) => {
          proxies.delete(disposed);
        }
      });
      if (proxy.workerMode()) proxies.add(proxy);
      return proxy;
    },
    applyWeatherState(payload) {
      deps.broadcastMain(payload);
      const retained2 = deps.retainedWeather();
      for (const proxy of [...proxies]) {
        if (proxy.workerMode()) proxy.applyWeatherState(retained2);
        else proxies.delete(proxy);
      }
    }
  };
}
var defaultMounter = createSceneryMount({
  workerSource: () => bundledWorkerSource,
  mountMain: mount,
  broadcastMain: applyWeatherState,
  retainedWeather: retainedWeatherState
});
function mount2(options) {
  return defaultMounter.mount(options);
}
function applyWeatherState2(payload) {
  defaultMounter.applyWeatherState(payload);
}
export {
  CONCRETE_ARCHETYPES,
  SKY_ARCHETYPES,
  applyWeatherState2 as applyWeatherState,
  createGroundRegistry,
  defaultDailySeed,
  defaultGroundRegistry,
  mount2 as mount,
  resolveArchetype,
  wmoToWeatherState
};
