// HDR render engine: MSAA half-float scene target -> physically-based bloom
// mip chain, crepuscular sun-shaft radial blur, anamorphic streak, lens
// ghosts -> composite with Anime/AgX blended filmic tone mapping and
// anime-film colour grading. Also owns static shadow cascades.
import { FS_VERT } from './glsl.mjs';

const POST_COMMON = /* glsl */ `
varying vec2 vUv;
float hash12(vec2 p){ vec3 p3 = fract(vec3(p.xyx) * 0.1031); p3 += dot(p3, p3.yzx + 33.33); return fract((p3.x + p3.y) * p3.z); }
float luma(vec3 c){ return dot(c, vec3(0.2126, 0.7152, 0.0722)); }
`;

const PREFILTER = POST_COMMON + /* glsl */ `
uniform sampler2D tSrc; uniform vec2 uTexel; uniform float uThreshold; uniform float uKnee;
vec3 s(vec2 o){ return min(texture2D(tSrc, vUv + o * uTexel).rgb, vec3(300.0)); }
float kw(vec3 c){ return 1.0 / (1.0 + luma(c) * 0.3); }
void main(){
  vec3 a = s(vec2(-2.0, 2.0)), b = s(vec2(0.0, 2.0)), c = s(vec2(2.0, 2.0));
  vec3 d = s(vec2(-2.0, 0.0)), e = s(vec2(0.0, 0.0)), f = s(vec2(2.0, 0.0));
  vec3 g = s(vec2(-2.0, -2.0)), h = s(vec2(0.0, -2.0)), i = s(vec2(2.0, -2.0));
  vec3 j = s(vec2(-1.0, 1.0)), k = s(vec2(1.0, 1.0)), l = s(vec2(-1.0, -1.0)), m = s(vec2(1.0, -1.0));
  vec3 g0 = (j + k + l + m) * 0.25, g1 = (a + b + d + e) * 0.25, g2 = (b + c + e + f) * 0.25, g3 = (d + e + g + h) * 0.25, g4 = (e + f + h + i) * 0.25;
  float w0 = 0.5 * kw(g0), w1 = 0.125 * kw(g1), w2 = 0.125 * kw(g2), w3 = 0.125 * kw(g3), w4 = 0.125 * kw(g4);
  vec3 col = (g0 * w0 + g1 * w1 + g2 * w2 + g3 * w3 + g4 * w4) / (w0 + w1 + w2 + w3 + w4);
  float br = max(col.r, max(col.g, col.b));
  float rq = clamp(br - uThreshold + uKnee, 0.0, 2.0 * uKnee); rq = rq * rq / (4.0 * uKnee + 1e-4);
  float w = max(rq, br - uThreshold) / max(br, 1e-4);
  gl_FragColor = vec4(col * w, 1.0);
}`;

const DOWN = POST_COMMON + /* glsl */ `
uniform sampler2D tSrc; uniform vec2 uTexel;
vec3 s(vec2 o){ return texture2D(tSrc, vUv + o * uTexel).rgb; }
void main(){
  vec3 a = s(vec2(-2.0, 2.0)), b = s(vec2(0.0, 2.0)), c = s(vec2(2.0, 2.0));
  vec3 d = s(vec2(-2.0, 0.0)), e = s(vec2(0.0, 0.0)), f = s(vec2(2.0, 0.0));
  vec3 g = s(vec2(-2.0, -2.0)), h = s(vec2(0.0, -2.0)), i = s(vec2(2.0, -2.0));
  vec3 j = s(vec2(-1.0, 1.0)), k = s(vec2(1.0, 1.0)), l = s(vec2(-1.0, -1.0)), m = s(vec2(1.0, -1.0));
  vec3 col = e * 0.125 + (a + c + g + i) * 0.03125 + (b + d + f + h) * 0.0625 + (j + k + l + m) * 0.125;
  gl_FragColor = vec4(col, 1.0);
}`;

const UP = POST_COMMON + /* glsl */ `
uniform sampler2D tLow; uniform sampler2D tCur; uniform vec2 uTexel; uniform float uRadius;
vec3 s(vec2 o){ return texture2D(tLow, vUv + o * uTexel * uRadius).rgb; }
void main(){
  vec3 t = s(vec2(-1.0, 1.0)) + s(vec2(1.0, 1.0)) + s(vec2(-1.0, -1.0)) + s(vec2(1.0, -1.0));
  t += 2.0 * (s(vec2(0.0, 1.0)) + s(vec2(0.0, -1.0)) + s(vec2(-1.0, 0.0)) + s(vec2(1.0, 0.0)));
  t += 4.0 * s(vec2(0.0));
  gl_FragColor = vec4(texture2D(tCur, vUv).rgb + t / 16.0, 1.0);
}`;

const RAY_SRC = POST_COMMON + /* glsl */ `
uniform sampler2D tSrc; uniform vec2 uSun; uniform float uAspect; uniform vec2 uTexel;
void main(){
  vec4 c = vec4(0.0);
  c += texture2D(tSrc, vUv + vec2(-1.0, -1.0) * uTexel);
  c += texture2D(tSrc, vUv + vec2(1.0, -1.0) * uTexel);
  c += texture2D(tSrc, vUv + vec2(-1.0, 1.0) * uTexel);
  c += texture2D(tSrc, vUv + vec2(1.0, 1.0) * uTexel);
  c *= 0.25;
  float sky = 1.0 - clamp(c.a, 0.0, 1.0);
  vec2 d = vUv - uSun; d.x *= uAspect;
  float w = pow(clamp(1.0 - length(d) / 0.85, 0.0, 1.0), 1.6);
  vec3 col = min(c.rgb, vec3(16.0)) * sky * w;
  col *= smoothstep(0.35, 1.8, luma(col));
  gl_FragColor = vec4(col, 1.0);
}`;

const RAY_BLUR = POST_COMMON + /* glsl */ `
uniform sampler2D tSrc; uniform vec2 uSun; uniform float uDensity; uniform float uDecay; uniform float uWeight;
void main(){
  vec2 delta = (vUv - uSun) * uDensity / 40.0;
  vec2 uv = vUv - delta * hash12(gl_FragCoord.xy);
  float dec = 1.0; vec3 acc = vec3(0.0);
  for (int i = 0; i < 40; i++){ acc += texture2D(tSrc, uv).rgb * dec; dec *= uDecay; uv -= delta; }
  gl_FragColor = vec4(acc * uWeight / 40.0, 1.0);
}`;

const STREAK = POST_COMMON + /* glsl */ `
uniform sampler2D tSrc; uniform vec2 uTexel; uniform float uStep; uniform float uThreshold;
void main(){
  vec3 acc = vec3(0.0); float ws = 0.0;
  for (int i = -7; i <= 7; i++){
    float w = exp(-abs(float(i)) * 0.32);
    acc += texture2D(tSrc, vUv + vec2(float(i) * uStep * uTexel.x, 0.0)).rgb * w; ws += w;
  }
  vec3 r = acc / ws;
  if (uThreshold > 0.0) r = max(r - vec3(uThreshold), vec3(0.0));
  gl_FragColor = vec4(r, 1.0);
}`;

const COMPOSITE = POST_COMMON + /* glsl */ `
uniform sampler2D tScene; uniform sampler2D tBloom; uniform sampler2D tRays; uniform sampler2D tStreak; uniform sampler2D tGhost;
uniform float uExposure; uniform float uBloomStr; uniform float uRayStr; uniform float uStreakStr; uniform float uGhostStr;
uniform float uStylize; uniform float uTime; uniform float uVignette; uniform float uGrain; uniform float uSat; uniform float uFade; uniform float uCA;
uniform vec3 uRayColor; uniform vec3 uGradeShadow; uniform vec3 uGradeHigh; uniform vec3 uGradeGain; uniform float uContrast;
uniform vec2 uSun; uniform float uSunVis; uniform float uAspect;
vec3 linToSrgb(vec3 c){ c = max(c, vec3(0.0)); return mix(c * 12.92, 1.055 * pow(c, vec3(1.0 / 2.4)) - 0.055, step(vec3(0.0031308), c)); }
// Anime: hue-preserving linear toe up to 0.62 (keeps MToon / cel albedo intact)
// with an exponential shoulder and white bleach for hot highlights.
vec3 animeTone(vec3 c){
  float L = luma(c); float k = 0.62;
  float Lt = L < k ? L : k + (1.0 - k) * (1.0 - exp(-(L - k) / (1.0 - k)));
  vec3 t = c * (Lt / max(L, 1e-5));
  float m = max(t.r, max(t.g, t.b));
  if (m > 1.0) t = mix(t / m, vec3(1.0), clamp((m - 1.0) / (m * 1.2), 0.0, 1.0));
  return linToSrgb(clamp(t, 0.0, 1.0));
}
// Minimal AgX (Troy Sobotka / Benjamin Wrensch fit) with a punchy look.
vec3 agxContrast(vec3 x){ vec3 x2 = x * x; vec3 x4 = x2 * x2;
  return 15.5 * x4 * x2 - 40.14 * x4 * x + 31.96 * x4 - 6.868 * x2 * x + 0.4298 * x2 + 0.1191 * x - 0.00232; }
vec3 agxDisplay(vec3 v){
  const mat3 m = mat3(0.842479062253094, 0.0423282422610123, 0.0423756549057051, 0.0784335999999992, 0.878468636469772, 0.0784336, 0.0792237451477643, 0.0791661274605434, 0.879142973793104);
  const mat3 mi = mat3(1.19687900512017, -0.0528968517574562, -0.0529716355144438, -0.0980208811401368, 1.15190312990417, -0.0980434501171241, -0.0990297440797205, -0.0989611768448433, 1.15107367264116);
  const float lo = -12.47393; const float hi = 4.026069;
  v = m * max(v, vec3(1e-10));
  v = clamp(log2(v), lo, hi); v = (v - lo) / (hi - lo);
  v = agxContrast(v);
  float l = luma(v); v = pow(max(v, vec3(0.0)), vec3(1.25)); v = l + 1.25 * (v - l);
  v = mi * v;
  return clamp(v, 0.0, 1.0);
}
void main(){
  vec2 c = vUv - 0.5; float r2 = dot(c, c);
  vec2 ca = c * r2 * uCA;
  vec3 col = vec3(texture2D(tScene, vUv - ca).r, texture2D(tScene, vUv).g, texture2D(tScene, vUv + ca).b);
  col += texture2D(tBloom, vUv).rgb * uBloomStr;
  col += texture2D(tRays, vUv).rgb * uRayStr * uRayColor * uSunVis;
  col += texture2D(tStreak, vUv).rgb * uStreakStr * vec3(0.72, 0.86, 1.0);
  vec2 gd = vec2(0.5) - vUv; vec3 gh = vec3(0.0);
  for (int i = 0; i < 4; i++){
    float fi = float(i);
    vec2 guv = vUv + gd * (0.55 + fi * 0.42);
    float fall = pow(max(1.0 - length(guv - 0.5) / 0.7071, 0.0), 3.0);
    vec3 tint = mix(vec3(0.5, 0.75, 1.0), vec3(1.0, 0.65, 0.4), fract(fi * 0.37 + 0.2));
    gh += texture2D(tGhost, guv).rgb * fall * tint;
  }
  vec2 hv = normalize(gd + 1e-5) * 0.42; // halo ring
  gh += texture2D(tGhost, vUv + hv).rgb * pow(max(1.0 - length(vUv + hv - 0.5) / 0.7071, 0.0), 4.0) * vec3(0.7, 0.85, 1.0) * 0.6;
  col += gh * uGhostStr;
  col *= uExposure;
  vec3 d = mix(animeTone(col), agxDisplay(col), uStylize);
  float l = luma(d);
  d = mix(vec3(l), d, uSat);
  d += uGradeShadow * (1.0 - smoothstep(0.0, 0.55, l)) + uGradeHigh * smoothstep(0.45, 1.0, l);
  d = (d - 0.5) * uContrast + 0.5;
  d *= uGradeGain;
  vec2 vc = c * vec2(uAspect, 1.0) / max(uAspect, 1.0);
  d *= 1.0 - uVignette * smoothstep(0.18, 0.75, length(vc) * 1.15);
  d *= uFade;
  d += (hash12(gl_FragCoord.xy + fract(uTime * 7.31) * 113.0) - 0.5) * uGrain;
  d += (hash12(gl_FragCoord.xy * 1.37 + 17.0) - 0.5) / 255.0;
  gl_FragColor = vec4(clamp(d, 0.0, 1.0), 1.0);
}`;

export function createEngine(THREE, canvas) {
  const renderer = new THREE.WebGLRenderer({
    canvas, antialias: false, alpha: false, depth: true, stencil: false,
    powerPreference: 'high-performance', preserveDrawingBuffer: false,
  });
  renderer.outputColorSpace = THREE.LinearSRGBColorSpace;
  renderer.toneMapping = THREE.NoToneMapping;
  renderer.setClearColor(0x000000, 0);
  renderer.shadowMap.enabled = false;
  const gl = renderer.getContext();
  const samples = Math.max(0, Math.min(4, gl.getParameter(gl.MAX_SAMPLES) || 0));

  const quadGeo = new THREE.BufferGeometry();
  quadGeo.setAttribute('position', new THREE.BufferAttribute(new Float32Array([-1, -1, 0, 3, -1, 0, -1, 3, 0]), 3));
  const quad = new THREE.Mesh(quadGeo);
  quad.frustumCulled = false;
  const quadScene = new THREE.Scene();
  quadScene.add(quad);
  const quadCam = new THREE.OrthographicCamera(-1, 1, 1, -1, 0, 1);

  const passMat = (fragmentShader, uniforms) => new THREE.ShaderMaterial({
    vertexShader: FS_VERT, fragmentShader, uniforms, depthTest: false, depthWrite: false,
  });
  const v2 = () => ({ value: new THREE.Vector2() });
  const M = {
    prefilter: passMat(PREFILTER, { tSrc: { value: null }, uTexel: v2(), uThreshold: { value: 1.1 }, uKnee: { value: 0.6 } }),
    down: passMat(DOWN, { tSrc: { value: null }, uTexel: v2() }),
    up: passMat(UP, { tLow: { value: null }, tCur: { value: null }, uTexel: v2(), uRadius: { value: 1.0 } }),
    raySrc: passMat(RAY_SRC, { tSrc: { value: null }, uSun: v2(), uAspect: { value: 1 }, uTexel: v2() }),
    rayBlur: passMat(RAY_BLUR, { tSrc: { value: null }, uSun: v2(), uDensity: { value: 0.9 }, uDecay: { value: 0.965 }, uWeight: { value: 1.0 } }),
    streak: passMat(STREAK, { tSrc: { value: null }, uTexel: v2(), uStep: { value: 1 }, uThreshold: { value: 0 } }),
    composite: passMat(COMPOSITE, {
      tScene: { value: null }, tBloom: { value: null }, tRays: { value: null }, tStreak: { value: null }, tGhost: { value: null },
      uExposure: { value: 1 }, uBloomStr: { value: 0.06 }, uRayStr: { value: 0.6 }, uStreakStr: { value: 0.05 }, uGhostStr: { value: 0.02 },
      uStylize: { value: 0.3 }, uTime: { value: 0 }, uVignette: { value: 0.22 }, uGrain: { value: 0.018 }, uSat: { value: 1.1 }, uFade: { value: 1 }, uCA: { value: 0.006 },
      uRayColor: { value: new THREE.Vector3(1, 0.9, 0.75) }, uGradeShadow: { value: new THREE.Vector3(-0.01, 0.0, 0.03) },
      uGradeHigh: { value: new THREE.Vector3(0.02, 0.01, -0.02) }, uGradeGain: { value: new THREE.Vector3(1, 1, 1) }, uContrast: { value: 1.04 },
      uSun: v2(), uSunVis: { value: 0 }, uAspect: { value: 1 },
    }),
  };

  const rtOpts = (extra = {}) => ({
    type: THREE.HalfFloatType, format: THREE.RGBAFormat, minFilter: THREE.LinearFilter, magFilter: THREE.LinearFilter,
    depthBuffer: false, stencilBuffer: false, generateMipmaps: false, ...extra,
  });
  const BLOOM_LEVELS = 6;
  let hdr = null; let down = []; let up = []; let rayA = null; let rayB = null; let stA = null; let stB = null;
  const size = { w: 1, h: 1, pr: 1, W: 1, H: 1 };

  function disposeTargets() {
    [hdr, rayA, rayB, stA, stB, ...down, ...up].forEach((t) => t && t.dispose());
    down = []; up = [];
  }
  function allocTargets() {
    disposeTargets();
    const { W, H } = size;
    hdr = new THREE.WebGLRenderTarget(W, H, rtOpts({ depthBuffer: true, samples }));
    let w = W, h = H;
    for (let i = 0; i < BLOOM_LEVELS; i++) {
      w = Math.max(1, w >> 1); h = Math.max(1, h >> 1);
      down.push(new THREE.WebGLRenderTarget(w, h, rtOpts()));
      if (i < BLOOM_LEVELS - 1) up.push(new THREE.WebGLRenderTarget(w, h, rtOpts()));
    }
    const qw = Math.max(1, W >> 2), qh = Math.max(1, H >> 2);
    rayA = new THREE.WebGLRenderTarget(qw, qh, rtOpts());
    rayB = new THREE.WebGLRenderTarget(qw, qh, rtOpts());
    stA = new THREE.WebGLRenderTarget(qw, qh, rtOpts());
    stB = new THREE.WebGLRenderTarget(qw, qh, rtOpts());
  }

  function setSize(cssW, cssH, pr) {
    const W = Math.max(2, Math.round(cssW * pr)); const H = Math.max(2, Math.round(cssH * pr));
    if (W === size.W && H === size.H && hdr) return;
    Object.assign(size, { w: cssW, h: cssH, pr, W, H });
    renderer.setPixelRatio(pr);
    renderer.setSize(cssW, cssH, false);
    allocTargets();
  }

  function pass(mat, target) {
    quad.material = mat;
    renderer.setRenderTarget(target);
    renderer.render(quadScene, quadCam);
  }

  const post = {
    exposure: 1, bloom: 0.06, threshold: 1.1, rays: 0.6, streak: 0.05, ghost: 0.02, stylize: 0.3,
    vignette: 0.22, grain: 0.018, sat: 1.1, ca: 0.006, fade: 1, contrast: 1.04,
    rayColor: [1, 0.9, 0.75], gradeShadow: [-0.01, 0, 0.03], gradeHigh: [0.02, 0.01, -0.02], gradeGain: [1, 1, 1],
    sunUV: [0.5, 0.5], sunVis: 0,
  };

  function render(scene, camera, time) {
    renderer.setRenderTarget(hdr);
    renderer.setClearColor(0x000000, 0);
    renderer.clear(true, true, false);
    renderer.render(scene, camera);

    // Bloom chain.
    M.prefilter.uniforms.tSrc.value = hdr.texture;
    M.prefilter.uniforms.uTexel.value.set(1 / size.W, 1 / size.H);
    M.prefilter.uniforms.uThreshold.value = post.threshold;
    pass(M.prefilter, down[0]);
    for (let i = 1; i < down.length; i++) {
      M.down.uniforms.tSrc.value = down[i - 1].texture;
      M.down.uniforms.uTexel.value.set(1 / down[i - 1].width, 1 / down[i - 1].height);
      pass(M.down, down[i]);
    }
    let low = down[down.length - 1];
    for (let i = up.length - 1; i >= 0; i--) {
      M.up.uniforms.tLow.value = low.texture;
      M.up.uniforms.tCur.value = down[i].texture;
      M.up.uniforms.uTexel.value.set(1 / low.width, 1 / low.height);
      pass(M.up, up[i]);
      low = up[i];
    }
    const bloomTex = up[0].texture;

    // Sun shafts.
    const aspect = size.W / size.H;
    if (post.sunVis > 0.001 && post.rays > 0.001) {
      M.raySrc.uniforms.tSrc.value = hdr.texture;
      M.raySrc.uniforms.uSun.value.set(post.sunUV[0], post.sunUV[1]);
      M.raySrc.uniforms.uAspect.value = aspect;
      M.raySrc.uniforms.uTexel.value.set(1 / size.W, 1 / size.H);
      pass(M.raySrc, rayA);
      M.rayBlur.uniforms.uSun.value.set(post.sunUV[0], post.sunUV[1]);
      M.rayBlur.uniforms.tSrc.value = rayA.texture; M.rayBlur.uniforms.uDensity.value = 0.55; M.rayBlur.uniforms.uDecay.value = 0.975; M.rayBlur.uniforms.uWeight.value = 1.6;
      pass(M.rayBlur, rayB);
      M.rayBlur.uniforms.tSrc.value = rayB.texture; M.rayBlur.uniforms.uDensity.value = 0.95; M.rayBlur.uniforms.uDecay.value = 0.968; M.rayBlur.uniforms.uWeight.value = 1.5;
      pass(M.rayBlur, rayA);
    } else {
      renderer.setRenderTarget(rayA); renderer.clear(true, false, false);
    }

    // Anamorphic streak from the quarter-res bloom level.
    M.streak.uniforms.uTexel.value.set(1 / stA.width, 1 / stA.height);
    M.streak.uniforms.tSrc.value = down[1].texture; M.streak.uniforms.uStep.value = 1.0; M.streak.uniforms.uThreshold.value = 1.4;
    pass(M.streak, stA);
    M.streak.uniforms.uThreshold.value = 0;
    M.streak.uniforms.tSrc.value = stA.texture; M.streak.uniforms.uStep.value = 3.5;
    pass(M.streak, stB);
    M.streak.uniforms.tSrc.value = stB.texture; M.streak.uniforms.uStep.value = 11.0;
    pass(M.streak, stA);

    const cu = M.composite.uniforms;
    cu.tScene.value = hdr.texture; cu.tBloom.value = bloomTex; cu.tRays.value = rayA.texture; cu.tStreak.value = stA.texture; cu.tGhost.value = down[2].texture;
    cu.uExposure.value = post.exposure; cu.uBloomStr.value = post.bloom; cu.uRayStr.value = post.rays; cu.uStreakStr.value = post.streak; cu.uGhostStr.value = post.ghost;
    cu.uStylize.value = post.stylize; cu.uTime.value = time; cu.uVignette.value = post.vignette; cu.uGrain.value = post.grain; cu.uSat.value = post.sat;
    cu.uFade.value = post.fade; cu.uCA.value = post.ca; cu.uContrast.value = post.contrast;
    cu.uRayColor.value.fromArray(post.rayColor); cu.uGradeShadow.value.fromArray(post.gradeShadow); cu.uGradeHigh.value.fromArray(post.gradeHigh); cu.uGradeGain.value.fromArray(post.gradeGain);
    cu.uSun.value.set(post.sunUV[0], post.sunUV[1]); cu.uSunVis.value = post.sunVis; cu.uAspect.value = aspect;
    pass(M.composite, null);
  }

  // ---- static shadow cascades (re-rendered only when the sun moves) ----
  const BIAS = new THREE.Matrix4().set(0.5, 0, 0, 0.5, 0, 0.5, 0, 0.5, 0, 0, 0.5, 0.5, 0, 0, 0, 1);
  function createShadowCascade(sizePx) {
    const depthTexture = new THREE.DepthTexture(sizePx, sizePx);
    depthTexture.type = THREE.FloatType;
    depthTexture.minFilter = THREE.NearestFilter; depthTexture.magFilter = THREE.NearestFilter;
    const rt = new THREE.WebGLRenderTarget(sizePx, sizePx, {
      depthTexture, depthBuffer: true, stencilBuffer: false, type: THREE.UnsignedByteType, format: THREE.RedFormat,
      minFilter: THREE.NearestFilter, magFilter: THREE.NearestFilter, generateMipmaps: false,
    });
    const cam = new THREE.OrthographicCamera(-1, 1, 1, -1, 0.5, 100);
    const matrix = new THREE.Matrix4();
    const c = { rt, cam, matrix, size: sizePx, texel: 1 / sizePx, worldTexel: 1, radius: 1, range: 1 };
    c.setup = (center, radius, sunDir, range) => {
      cam.left = -radius; cam.right = radius; cam.top = radius; cam.bottom = -radius;
      cam.near = 1; cam.far = range;
      cam.position.copy(center).addScaledVector(sunDir, range * 0.5);
      cam.up.set(0, 1, 0);
      if (Math.abs(sunDir.y) > 0.98) cam.up.set(0, 0, 1);
      cam.lookAt(center);
      cam.updateProjectionMatrix(); cam.updateMatrixWorld(true);
      matrix.multiplyMatrices(BIAS, cam.projectionMatrix).multiply(cam.matrixWorldInverse);
      c.worldTexel = (2 * radius) / sizePx; c.radius = radius; c.range = range;
    };
    return c;
  }
  function renderShadow(scene, cascade) {
    const swapped = []; const hidden = [];
    scene.traverse((o) => {
      if (!(o.isMesh || o.isPoints || o.isLine || o.isSprite) || !o.visible) return;
      const dm = o.userData.depthMat;
      if (dm && o.userData.castShadow !== false) { swapped.push([o, o.material]); o.material = dm; } else { hidden.push(o); o.visible = false; }
    });
    renderer.setRenderTarget(cascade.rt);
    renderer.setClearColor(0xffffff, 1);
    renderer.clear(true, true, false);
    renderer.render(scene, cascade.cam);
    renderer.setClearColor(0x000000, 0);
    for (const [o, m] of swapped) o.material = m;
    for (const o of hidden) o.visible = true;
  }
  // 1x1 "fully lit" placeholder so shadow samplers are always bound.
  const blank = createShadowCascade(4);
  blank.setup(new THREE.Vector3(), 1, new THREE.Vector3(0, 1, 0), 10);
  renderer.setRenderTarget(blank.rt); renderer.setClearColor(0xffffff, 1); renderer.clear(true, true, false); renderer.setClearColor(0x000000, 0);
  renderer.setRenderTarget(null);

  function renderTo(target, scene, camera, clear = true) {
    renderer.setRenderTarget(target);
    if (clear) { renderer.setClearColor(0x000000, 0); renderer.clear(true, true, false); }
    renderer.render(scene, camera);
  }

  return { THREE, renderer, gl, samples, size, post, setSize, render, renderTo, createShadowCascade, renderShadow, blankShadow: blank };
}
