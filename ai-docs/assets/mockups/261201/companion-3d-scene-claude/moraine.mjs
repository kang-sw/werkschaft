// Scene 1: Moraine Lake from the Rockpile. Glacial-flour turquoise water with
// a real planar reflection, the Valley of the Ten Peaks wall across the far
// end, the dark quartzite Tower of Babel framing the left, subalpine fir and
// golden larch forest, a boulder-field outlook, driftwood at the outlet, red
// canoes at a dock and a small lodge whose windows glow at blue hour.
// Everything is procedural: a CPU ridged-multifractal heightfield sampled on
// a polar grid centred on the outlook (denser toward the view), built in
// yielded chunks so the default Colosseum keeps rendering while this prebuilds.
import { COMMON, NOISE, ATMOS, LIGHTING, makeWorldMaterial, attachDepth } from './glsl.mjs';
import { smoothstep as ss, lerp, clamp, createNoise2D, fbm, ridged } from './geom.mjs';
import { createSky, mulberry32 } from './sky.mjs';

const LK = { zc: -640, hl: 670, depth: 45 };            // lake superellipse (long axis -z)
const CENTER = { x: 8, z: 36 };                          // polar grid centre = companion slab
const ROCK = { x: 5, z: 62, rx: 52, rz: 40, h: 24 };     // Rockpile plateau
const EYE = { x: -4, z: 42 };                              // Rockpile outlook standpoint
const TEN = [[-1200, -2450], [-480, -2230], [220, -2120], [860, -1880], [1320, -1420], [1580, -800]];
const BABEL = [[-420, 400], [-450, 60], [-500, -500], [-590, -1100], [-780, -1700]];
const yieldUI = () => new Promise((r) => setTimeout(r, 0));

// ---------------------------------------------------------------- GLSL
const SS_GLSL = /* glsl */ `
float ssr(float a, float b, float x){ float t = clamp((x - a) / (b - a), 0.0, 1.0); return t * t * (3.0 - 2.0 * t); }
`;
// Mirrors lakeS() / the lake bed in makeTerrain() so water depth needs no texture.
const LAKE_GLSL = /* glsl */ `
float lakeS(vec2 p){
  float cx = -30.0 + 50.0 * sin(p.y * 0.0021);
  float hw = 150.0 + 70.0 * ssr(0.0, -500.0, p.y) - 40.0 * ssr(-900.0, -1300.0, p.y);
  float dx = abs(p.x - cx) / hw, dz = abs(p.y + 640.0) / 670.0;
  return pow(pow(dx, 2.4) + pow(dz, 2.4), 1.0 / 2.4);
}
float lakeDepth(vec2 p){ float s = lakeS(p); return s < 1.0 ? 45.0 * (1.0 - s * s) : 0.0; }
`;

const TERRAIN_VERT = /* glsl */ `
attribute float aAO;
varying vec3 vWorld; varying vec3 vNormal; varying float vAO;
void main(){
  vec4 wp = modelMatrix * vec4(position, 1.0);
  vWorld = wp.xyz; vNormal = normalize(mat3(modelMatrix) * normal); vAO = aAO;
  gl_Position = projectionMatrix * viewMatrix * wp;
}`;

const TERRAIN_FRAG = COMMON + NOISE + ATMOS + LIGHTING + SS_GLSL + /* glsl */ `
uniform vec4 uRock;
varying vec3 vWorld; varying vec3 vNormal; varying float vAO;
// derivative bump mapping (surface gradient) for strata / boulder relief
vec3 bumpN(vec3 n, vec3 p, float h){
  vec3 dpx = dFdx(p), dpy = dFdy(p);
  float dhx = dFdx(h), dhy = dFdy(h);
  vec3 r1 = cross(dpy, n), r2 = cross(n, dpx);
  float det = dot(dpx, r1);
  vec3 g = sign(det) * (dhx * r1 + dhy * r2);
  return normalize(abs(det) * n - g);
}
void main(){
  if (uClipReflect > 0.5 && vWorld.y < -0.02) discard;
#ifdef SHADOW_PASS
  gl_FragColor = vec4(1.0);
#else
  vec3 p = vWorld;
  vec3 ng = normalize(vNormal);
  vec2 fw2 = fwidth(p.xz); float fwm = max(max(fw2.x, fw2.y), 1e-4);
  float detail = 1.0 - ssr(0.5, 3.0, fwm);
  float y = p.y;
  float nA = fbm2(p.xz * 0.0021);
  float nB = fbm2lo(p.xz * 0.013);
  // quartzite rock with strata bands and varnish streaks
  float strata = sin(y * 0.11 + nA * 9.0 + fbm2lo(p.xz * 0.004) * 6.0) * (0.35 + 0.65 * nB);
  vec3 rock = mix(vec3(0.17, 0.165, 0.165), vec3(0.29, 0.235, 0.20), ssr(-0.2, 0.8, nA * 1.6 - 0.4 + strata * 0.15));
  rock *= 0.80 + 0.30 * vnoise(vec2(p.x * 0.045 + p.z * 0.03, y * 0.006));
  rock *= 0.93 + 0.07 * strata;
  float hb = (fbm2(p.xz * 0.09 + y * 0.05) * 1.3 + strata * 0.2) * detail;
  // snow: altitude + slope, gullies (low cavity AO) hold more
  float snowLine = 600.0 + 300.0 * (nA - 0.5) + 60.0 * (nB - 0.5);
  float hold = ssr(0.44, 0.64, ng.y + (1.0 - vAO) * 0.55);
  float snow = ssr(snowLine - 40.0, snowLine + 70.0, y) * hold;
  // montane forest canopy (crowns fade to average with pixel footprint)
  float treeLine = 320.0 + 220.0 * (nA - 0.5);
  float forest = (1.0 - ssr(treeLine - 50.0, treeLine + 30.0, y)) * ssr(0.64, 0.8, ng.y) * ssr(1.5, 6.0, y);
  vec2 vc = voronoi2(p.xz / 4.2);
  float crown = 1.0 - smoothstep(0.15, 0.62, vc.x);
  vec3 canopy = mix(vec3(0.018, 0.044, 0.030), vec3(0.050, 0.098, 0.046), mix(0.45, crown, detail));
  canopy *= mix(1.0, 0.8 + 0.4 * hash11(vc.y * 17.0), detail);
  canopy = mix(canopy, vec3(0.34, 0.22, 0.05), step(0.88, hash11(vc.y * 53.0)) * 0.5 * detail + 0.06 * (1.0 - detail));
  float meadow = ssr(0.6, 0.78, fbm2lo(p.xz * 0.006 + 3.0)) * ssr(0.72, 0.9, ng.y);
  vec3 grass = mix(vec3(0.15, 0.19, 0.07), vec3(0.32, 0.27, 0.10), nB);
  // scree fans below cliffs
  float scree = ssr(0.5, 0.82, ng.y) * (1.0 - forest) * ssr(60.0, 180.0, y) * (1.0 - ssr(snowLine, snowLine + 100.0, y));
  vec3 screeC = vec3(0.34, 0.32, 0.30) * (0.85 + 0.25 * vnoise(p.xz * 0.8) * detail);
  // shore gravel with a wet band
  float shore = 1.0 - ssr(1.2, 3.5, y + nB * 1.5);
  vec3 gravel = vec3(0.42, 0.40, 0.36) * (0.82 + 0.3 * vnoise(p.xz * 2.5) * detail);
  gravel *= mix(0.6, 1.0, ssr(0.0, 0.45, y));
  vec3 alb = rock;
  alb = mix(alb, screeC, scree * 0.8);
  // low, moderately steep banks: grassy scree instead of bare quartzite
  float bank = (1.0 - forest) * ssr(0.42, 0.62, ng.y) * (1.0 - ssr(90.0, 200.0, y)) * ssr(2.0, 8.0, y);
  alb = mix(alb, mix(screeC, grass, 0.35 + 0.4 * nB), bank * 0.85);
  alb = mix(alb, mix(canopy, grass, meadow * 0.7), forest);
  alb = mix(alb, gravel, shore);
  // Rockpile boulder field: blocky quartzite with dark joints and lichen
  vec2 rq = (p.xz - uRock.xy) / uRock.zw; float rpile = 1.0 - ssr(0.8, 1.3, dot(rq, rq));
  if (rpile > 0.001) {
    // fine quartzite rubble: small cells, gentle per-stone variation, lichen in noise patches
    // (large flat-coloured voronoi cells read as polygons right under the camera)
    vec2 bv = voronoi2(p.xz / 0.5 + 7.0);
    float joint = smoothstep(0.45, 0.8, bv.x) * detail;
    vec3 bc = vec3(0.28, 0.265, 0.25) * (0.9 + 0.16 * hash11(bv.y * 31.0) * detail) * (0.82 + 0.3 * vnoise(p.xz * 0.35));
    float lich = ssr(0.62, 0.74, vnoise(p.xz * 0.7 + 4.0)) * (0.7 + 0.3 * vnoise(p.xz * 5.0));
    bc = mix(bc, vec3(0.33, 0.29, 0.12), lich * 0.35);
    bc *= 1.0 - joint * 0.35;
    alb = mix(alb, bc, rpile * (1.0 - shore * 0.6));
    hb += (vnoise(p.xz * 2.3) * 0.3 + vnoise(p.xz * 6.1) * 0.1 - joint * 0.08) * rpile * detail;
  }
  alb = mix(alb, vec3(0.88, 0.91, 0.96), snow);
  alb = mix(alb, vec3(0.05, 0.30, 0.32), ssr(0.0, -3.0, y) * 0.7);
  vec3 n = bumpN(ng, p, hb * (1.0 - snow * 0.7));
  float sh = sunShadow(p, ng);
  float ao = mix(1.0, vAO, 0.85);
  vec3 col = lightSurface(alb, n, sh, ao);
  col += alb * uSunColor * snow * 0.10 * sh * max(dot(n, uSunDir), 0.0);
  vec3 V = normalize(cameraPosition - p);
  col += uSunColor * alb * forest * pow(1.0 - saturate(dot(n, V)), 3.0) * saturate(dot(n, uSunDir) + 0.3) * 0.6 * (1.0 - uStylize * 0.5) * sh;
  col = aerial(col, p);
  gl_FragColor = vec4(col, 1.0);
#endif
}`;

const WATER_VERT = /* glsl */ `
varying vec3 vWorld;
void main(){
  vec4 wp = modelMatrix * vec4(position, 1.0);
  vWorld = wp.xyz;
  gl_Position = projectionMatrix * viewMatrix * wp;
}`;

const WATER_FRAG = COMMON + NOISE + ATMOS + LIGHTING + SS_GLSL + LAKE_GLSL + /* glsl */ `
uniform sampler2D uRefl; uniform mat4 uReflMat; uniform float uReflOn;
varying vec3 vWorld;
vec2 waveGrad(vec2 q, float t){
  const vec2 D1 = vec2(0.8, -0.6), D2 = vec2(-0.45, -0.893), D3 = vec2(0.96, 0.28), D4 = vec2(-0.2, 0.98);
  vec2 g = D1 * cos(dot(D1, q) * 0.21 + t * 0.9) * 0.0105;
  g += D2 * cos(dot(D2, q) * 0.37 + t * 1.3) * 0.0111;
  g += D3 * cos(dot(D3, q) * 0.83 + t * 2.1) * 0.0100;
  g += D4 * cos(dot(D4, q) * 1.71 + t * 2.9) * 0.0086;
  return g;
}
void main(){
  vec3 p = vWorld;
  float d = lakeDepth(p.xz);
  vec3 toC = cameraPosition - p; float dist = length(toC); vec3 V = toC / dist;
  vec2 fw = fwidth(p.xz); float fwm = max(fw.x, fw.y);
  // cat's-paw gust patches roughen the surface and catch more sky
  float gust = ssr(0.42, 0.78, fbm2lo(p.xz * 0.0045 + uWind * uTime * 0.012));
  float amp = 0.55 + 1.7 * gust;
  vec2 g = waveGrad(p.xz, uTime) * amp / (1.0 + fwm * 0.35);
  vec2 mq = p.xz * 1.7 + uWind * uTime * 0.6;
  float m0 = vnoise(mq), mx = vnoise(mq + vec2(0.07, 0.0)), mz = vnoise(mq + vec2(0.0, 0.07));
  g += vec2(mx - m0, mz - m0) / 0.07 * 0.012 * (0.35 + gust) / (1.0 + fwm * 4.0);
  vec3 n = normalize(vec3(-g.x, 1.0, -g.y));
  float sh = sunShadow(p, vec3(0.0, 1.0, 0.0));
  float NdV = max(dot(n, V), 0.0);
  float F = 0.02 + 0.98 * pow(1.0 - NdV, 5.0);
  F = mix(min(F * 1.2 + 0.03, 1.0), F, uStylize);
  vec3 R = reflect(-V, n);
  vec3 refl = skyRadiance(normalize(vec3(R.x, abs(R.y), R.z)));
  if (uReflOn > 0.5) {
    vec4 rc = uReflMat * vec4(p, 1.0);
    vec2 uv = rc.xy / rc.w + g * 0.55 / (1.0 + dist * 0.004);
    vec2 e = min(uv, 1.0 - uv);
    float inb = ssr(-0.01, 0.02, min(e.x, e.y));
    refl = mix(refl, texture2D(uRefl, clamp(uv, 0.001, 0.999)).rgb, inb);
  }
  // rock-flour body: bright turquoise single scatter, deeper teal offshore
  vec3 Lb = uSunColor * max(uSunDir.y, 0.0) * sh * 0.55 + uAmbientSky * 0.85;
  vec3 body = mix(vec3(0.020, 0.36, 0.42), vec3(0.008, 0.15, 0.19), ssr(2.0, 34.0, d)) * Lb;
  vec3 bedAlb = vec3(0.42, 0.40, 0.36) * (0.8 + 0.3 * fbm2lo(p.xz * 0.35));
  vec3 bed = lightSurface(bedAlb, vec3(0.0, 1.0, 0.0), sh, 1.0) * vec3(0.55, 0.88, 0.86);
  body = mix(body, bed, exp(-d * 0.32) * 0.85);
  vec3 col = body * (1.0 - F) + refl * F;
  float sunUp = ssr(-0.02, 0.08, uSunDir.y);
  float rs = max(dot(R, uSunDir), 0.0);
  col += uSunColor * (pow(rs, 700.0) * 70.0 + pow(rs, 60.0) * 0.5) * sh * sunUp * (0.6 + gust);
  // a film of water over wet gravel at the very edge: matches the terrain's wet
  // band so the triangulated waterline disappears into a smooth analytic contour
  float nearW = 1.0 - ssr(40.0, 160.0, dist);
  float foam = (1.0 - ssr(0.0, 0.3, d)) * ssr(0.35, 0.75, vnoise(p.xz * 1.4 + uTime * 0.25)) * nearW;
  col = mix(col, Lb * 0.9, foam * 0.3);
  vec3 wetEdge = lightSurface(vec3(0.42, 0.40, 0.36) * 0.6, vec3(0.0, 1.0, 0.0), sh, 1.0);
  col = mix(col, wetEdge, (1.0 - ssr(0.05, 0.7, d)) * mix(0.55, 0.9, 1.0 - nearW));
  col = aerial(col, p);
  gl_FragColor = vec4(col, 1.0);
}`;

const TREE_VERT = /* glsl */ `
attribute vec2 aUv;
uniform float uTime;
varying vec2 vUv; varying vec3 vWorld; varying vec3 vNormal; varying float vSeed; varying float vH; varying float vR;
void main(){
  mat4 m = modelMatrix;
#ifdef USE_INSTANCING
  m = modelMatrix * instanceMatrix;
#endif
  vec3 ip = vec3(m[3][0], m[3][1], m[3][2]);
  float seed = fract(sin(dot(ip.xz, vec2(12.9898, 78.233))) * 43758.5453);
  vec3 pos = position;
  float sway = (sin(uTime * 0.9 + seed * 6.28) * 0.6 + sin(uTime * 2.1 + seed * 3.1) * 0.25) * 0.03 * pos.y * pos.y;
  pos.x += sway; pos.z += sway * 0.6;
  vec4 wp = m * vec4(pos, 1.0);
  vWorld = wp.xyz; vUv = aUv; vSeed = seed; vH = position.y;
  mat3 R = mat3(normalize(m[0].xyz), normalize(m[1].xyz), normalize(m[2].xyz));
  vec2 rad = position.xz * 2.0;
  vR = clamp(length(rad), 0.0, 1.0);
  vNormal = normalize(R * vec3(rad.x, 0.45, rad.y));
  gl_Position = projectionMatrix * viewMatrix * wp;
}`;

const TREE_FRAG = COMMON + NOISE + ATMOS + LIGHTING + /* glsl */ `
uniform sampler2D uTex;
varying vec2 vUv; varying vec3 vWorld; varying vec3 vNormal; varying float vSeed; varying float vH; varying float vR;
void main(){
  if (uClipReflect > 0.5 && vWorld.y < -0.02) discard;
  vec4 tx = texture2D(uTex, vUv);
  vec2 fwu = fwidth(vUv) * vec2(128.0, 256.0);
  float lod = log2(max(max(fwu.x, fwu.y), 1.0));
  float a = clamp(tx.a * (1.0 + lod * 0.32), 0.0, 1.0);   // keep coverage as mips thin out
#ifdef SHADOW_PASS
  if (a < 0.5) discard;
  gl_FragColor = vec4(1.0);
#else
  if (a < 0.28) discard;
  vec3 V = normalize(cameraPosition - vWorld);
  vec3 Vh = normalize(vec3(V.x, 0.0, V.z) + 1e-4);
  vec3 n = normalize(vNormal + Vh * (1.0 - vR) * 0.9);
  float larch = step(0.83, fract(vSeed * 7.13));
  vec3 lin = pow(tx.rgb, vec3(2.2));
  vec3 tint = mix(vec3(0.40, 0.62, 0.56), vec3(0.56, 0.70, 0.54), fract(vSeed * 3.7));
  vec3 alb = lin * tint;
  alb = mix(alb, vec3(luma(lin)) * vec3(2.6, 1.7, 0.42), larch);
  float sh = sunShadow(vWorld, n);
  vec3 col = lightSurface(alb, n, sh, mix(0.5, 1.0, vH));
  float back = pow(saturate(dot(-V, uSunDir)), 4.0);
  col += uSunColor * alb * back * (1.2 - a) * 1.6 * sh;
  col += uSunColor * alb * pow(vR, 2.0) * saturate(dot(n, uSunDir) + 0.2) * 0.35 * (1.0 - uStylize * 0.5) * sh;
  col = aerial(col, vWorld);
  gl_FragColor = vec4(col, smoothstep(0.28, 0.62, a));
#endif
}`;

const PROP_VERT = /* glsl */ `
varying vec3 vWorld; varying vec3 vNormal; varying vec3 vLocal; varying float vSeed;
void main(){
  mat4 m = modelMatrix;
#ifdef USE_INSTANCING
  m = modelMatrix * instanceMatrix;
#endif
  vec4 wp = m * vec4(position, 1.0);
  vec3 ip = vec3(m[3][0], m[3][1], m[3][2]);
  vSeed = fract(sin(dot(ip.xz, vec2(12.9898, 78.233))) * 43758.5453);
  vWorld = wp.xyz; vLocal = position; vNormal = normalize(mat3(m) * normal);
  gl_Position = projectionMatrix * viewMatrix * wp;
}`;

const PROP_FRAG = COMMON + NOISE + ATMOS + LIGHTING + /* glsl */ `
uniform float uKind;
varying vec3 vWorld; varying vec3 vNormal; varying vec3 vLocal; varying float vSeed;
void main(){
  if (uClipReflect > 0.5 && vWorld.y < -0.02) discard;
#ifdef SHADOW_PASS
  gl_FragColor = vec4(1.0);
#else
  vec3 n = normalize(vNormal);
  bool inside = !gl_FrontFacing;
  if (inside) n = -n;
  int k = int(uKind + 0.5);
  vec3 alb; vec3 emit = vec3(0.0); float ao = 1.0;
  if (k == 0) {            // quartzite boulder
    alb = mix(vec3(0.23, 0.22, 0.21), vec3(0.33, 0.29, 0.25), vSeed);
    alb *= 0.74 + 0.42 * fbm3(vLocal * 2.4 + vSeed * 9.0);
    float lichen = smoothstep(0.58, 0.74, vnoise3(vLocal * 7.0 + vSeed * 3.0)) * smoothstep(-0.2, 0.5, n.y) * (0.6 + 0.4 * vnoise3(vLocal * 23.0));
    alb = mix(alb, mix(vec3(0.34, 0.30, 0.17), vec3(0.24, 0.27, 0.17), step(0.5, fract(vSeed * 5.3))), lichen * 0.32);
    ao = mix(0.45, 1.0, smoothstep(-0.6, 0.4, vLocal.y));
  } else if (k == 1) {     // bleached driftwood
    float grain = vnoise(vec2(vLocal.x * 3.0, atan(vLocal.z, vLocal.y) * 4.0 + vSeed * 20.0));
    alb = mix(vec3(0.34, 0.31, 0.27), vec3(0.54, 0.51, 0.45), grain) * (0.85 + 0.3 * vSeed);
  } else if (k == 2) {     // lodge log walls + windows
    float course = fract(vWorld.y / 0.32);
    alb = vec3(0.34, 0.21, 0.12) * (0.72 + 0.35 * smoothstep(0.0, 0.4, course) * (1.0 - smoothstep(0.6, 1.0, course)));
    if (abs(n.y) < 0.5) {
      vec2 w = vec2(abs(vLocal.x) > 0.499 ? vLocal.z : vLocal.x, vLocal.y);
      float cell = floor(w.x * 3.0 + 0.5);
      float wx = fract(w.x * 3.0 + 0.5);
      float win = step(0.32, wx) * step(wx, 0.68) * step(0.34, w.y) * step(w.y, 0.66);
      alb = mix(alb, vec3(0.04), win * 0.85);
      emit = vec3(1.0, 0.64, 0.32) * win * (0.12 + 3.6 * uNight) * step(0.3, fract(vSeed * 7.0 + cell * 0.37));
    }
    ao = mix(0.6, 1.0, smoothstep(0.0, 0.3, vLocal.y));
  } else if (k == 3) {     // standing-seam roof
    alb = vec3(0.09, 0.16, 0.13) * (0.85 + 0.25 * step(0.5, fract(vLocal.x * 14.0)));
  } else if (k == 4) {     // red canoe
    alb = inside ? vec3(0.40, 0.27, 0.15) : vec3(0.66, 0.07, 0.035);
    if (inside) ao = 0.6;
  } else if (k == 5) {     // lantern
    alb = vec3(0.08);
    emit = vec3(1.0, 0.72, 0.42) * (0.6 + 9.0 * uNight) * smoothstep(-0.05, 0.05, vLocal.y + 0.06);
  } else {                 // dock planks
    alb = vec3(0.40, 0.29, 0.19) * (0.8 + 0.3 * vnoise(vWorld.xz * vec2(3.0, 0.4)));
    float pf = fract(vWorld.x * 4.0);                       // cross planks with dark seams
    alb *= mix(1.0, mix(0.45, 1.0, smoothstep(0.0, 0.08, pf) * smoothstep(1.0, 0.92, pf)), step(0.5, n.y));
  }
  alb *= mix(0.55, 1.0, smoothstep(0.0, 0.45, vWorld.y));   // wet at the waterline
  float sh = sunShadow(vWorld, n);
  vec3 col = lightSurface(alb, n, sh, ao) + emit;
  vec3 V = normalize(cameraPosition - vWorld);
  col += uSunColor * alb * pow(1.0 - saturate(dot(n, V)), 4.0) * saturate(dot(n, uSunDir) + 0.25) * 0.4 * (1.0 - uStylize * 0.5) * sh;
  col = aerial(col, vWorld);
  gl_FragColor = vec4(col, 1.0);
#endif
}`;

// ---------------------------------------------------------------- terrain
function mkPoly(pts) {
  const segs = []; let L = 0;
  for (let i = 0; i < pts.length - 1; i++) {
    const [ax, az] = pts[i]; const [bx, bz] = pts[i + 1];
    const dx = bx - ax, dz = bz - az; const l = Math.hypot(dx, dz);
    segs.push({ ax, az, dx, dz, l, l2: l * l, L0: L }); L += l;
  }
  return { segs, L };
}
function polyQ(poly, x, z, out) {
  let best = Infinity, bt = 0;
  for (const s of poly.segs) {
    const px = x - s.ax, pz = z - s.az;
    let h = (px * s.dx + pz * s.dz) / s.l2; h = h < 0 ? 0 : h > 1 ? 1 : h;
    const ex = px - s.dx * h, ez = pz - s.dz * h; const d2 = ex * ex + ez * ez;
    if (d2 < best) { best = d2; bt = (s.L0 + h * s.l) / poly.L; }
  }
  out.d = Math.sqrt(best); out.t = bt;
  return out;
}
function smax(a, b, k) { const h = clamp(0.5 + 0.5 * (a - b) / k, 0, 1); return lerp(b, a, h) + k * h * (1 - h); }
function terrace(h, step, k) { const f = h / step; const i = Math.floor(f); return lerp(h, (i + ss(0.55, 1, f - i)) * step, k); }

export function makeTerrain() {
  const nz = createNoise2D(4127), nz2 = createNoise2D(911), nz3 = createNoise2D(5303);
  const ten = mkPoly(TEN), babel = mkPoly(BABEL);
  const rp = mulberry32(31); const peakK = Array.from({ length: 10 }, () => 0.68 + rp() * 0.42);
  const q = { d: 0, t: 0 };
  const lakeCx = (z) => -30 + 50 * Math.sin(z * 0.0021);
  const lakeHw = (z) => 150 + 70 * ss(0, -500, z) - 40 * ss(-900, -1300, z);
  function lakeS(x, z) {
    const a = (Math.abs(x - lakeCx(z)) / lakeHw(z)) ** 2.4, b = (Math.abs(z - LK.zc) / LK.hl) ** 2.4;
    return (a + b) ** (1 / 2.4);
  }
  // shoreline x on one side (+1 right / -1 left) for a given z inside the lake's span
  function shoreX(z, side) {
    const az = Math.min(0.999, Math.abs(z - LK.zc) / LK.hl);
    return lakeCx(z) + side * lakeHw(z) * (1 - az ** 2.4) ** (1 / 2.4);
  }
  function H(x, z) {
    const hw = lakeHw(z);
    const a = (Math.abs(x - lakeCx(z)) / hw) ** 2.4, b = (Math.abs(z - LK.zc) / LK.hl) ** 2.4;
    const s = (a + b) ** (1 / 2.4);
    let h; let fade;
    if (s < 1) { h = -LK.depth * (1 - s * s); fade = 0.1; } else {
      const wz = b / (a + b);
      const dd = (s - 1) * (hw * (1 - wz) + LK.hl * wz);
      h = 2.5 * ss(0, 10, dd) + 300 * (1 - Math.exp(-Math.max(dd - 6, 0) / 480)) + 0.09 * dd;
      // behind the Rockpile the valley falls away toward the creek
      h *= 1 - 0.7 * ss(40, 520, z - 30) * (1 - ss(250, 700, Math.abs(x + 20)));
      fade = 0.1 + 0.9 * ss(0, 25, dd);
    }
    // mountains blend in only on land: smax would otherwise lift the lake bowl
    // (it adds up to k/4 even where the mountain term is zero)
    const land = ss(1.0, 1.3, s);
    const rq = ((x - ROCK.x) / ROCK.rx) ** 2 + ((z - ROCK.z) / ROCK.rz) ** 2;
    if (rq < 1) h = smax(h, ROCK.h * ss(1, 0.32, rq) + 1.2 * nz3(x * 0.08, z * 0.08), 4);
    polyQ(ten, x, z, q);
    if (q.d < 980) {
      const u = q.t * 10; const k = Math.min(9, Math.floor(u)); const tri = 1 - Math.abs(2 * (u - Math.floor(u)) - 1);
      const crest = 760 + 330 * Math.pow(tri, 1.3) * peakK[k];
      const m = 1 - q.d / 980;
      const rd = ridged(nz, x * 0.0012 + 3.3, z * 0.0012 - 1.1, 5);
      let mh = crest * Math.pow(m, 1.45) * (0.7 + 0.36 * rd) + 90 * Math.pow(m, 7);
      // wavy strata ledges: offset the terrace phase so the bands are not level contour lines
      const so = 18 * nz3(x * 0.003, z * 0.003);
      mh = terrace(mh + so, 46, 0.2 * ss(150, 400, mh) * (1 - ss(850, 1050, mh))) - so;
      if (land > 0) h = lerp(h, smax(h, mh, 60), land);
    }
    polyQ(babel, x, z, q);
    if (q.d < 300) {
      const m = 1 - q.d / 300;
      const crest = 450 + 90 * nz2(q.t * 3.1, 0.5);
      const rd = ridged(nz2, x * 0.0021 + 1.7, z * 0.0021 + 4.2, 5);
      let mh = crest * Math.pow(m, 1.2) * (0.74 + 0.36 * rd);
      mh = terrace(mh, 34, 0.45);
      if (land > 0) h = lerp(h, smax(h, mh, 40), land);
    }
    const rf = Math.hypot(x * 0.9, z + 1200);
    if (rf > 1500) h = smax(h, ridged(nz3, x * 0.00028 + 7.1, z * 0.00028 - 3.3, 6) * 1350 * ss(1500, 3900, rf) - 40, 120);
    const hp = Math.max(h, 0);
    h += (fbm(nz2, x * 0.011, z * 0.011, 4) * (1.2 + 0.05 * hp) + fbm(nz3, x * 0.045, z * 0.045, 3) * (0.45 + 0.012 * hp)) * fade;
    return h;
  }
  return { H, lakeS, shoreX, lakeCx, lakeHw };
}

async function buildTerrainGeometry(THREE, T) {
  const NA = 640, WARP = 0.28;
  const th = new Float64Array(NA + 1), sn = new Float64Array(NA + 1), cs = new Float64Array(NA + 1);
  for (let j = 0; j <= NA; j++) { const u = (j / NA) * 2 - 1; th[j] = Math.PI * (WARP * u + (1 - WARP) * u * u * u); sn[j] = Math.sin(th[j]); cs[j] = Math.cos(th[j]); }
  const radii = [0.6];
  while (radii[radii.length - 1] < 10000) { const r = radii[radii.length - 1]; radii.push(r + clamp(r * 0.0105, 0.5, 32)); }
  const NR = radii.length, NC = NA + 1, nv = NR * NC;
  const pos = new Float32Array(nv * 3); const hgt = new Float32Array(nv);
  let t0 = performance.now();
  for (let i = 0; i < NR; i++) {
    const r = radii[i];
    for (let j = 0; j < NC; j++) {
      const x = CENTER.x + r * sn[j], z = CENTER.z - r * cs[j];
      const h = T.H(x, z); const o = i * NC + j;
      pos[o * 3] = x; pos[o * 3 + 1] = h; pos[o * 3 + 2] = z; hgt[o] = h;
    }
    if (performance.now() - t0 > 10) { await yieldUI(); t0 = performance.now(); }
  }
  // normals from grid tangents (cross(T_theta, T_r) points up) + cavity AO
  const nor = new Float32Array(nv * 3); const ao = new Float32Array(nv);
  for (let i = 0; i < NR; i++) {
    const i0 = Math.max(0, i - 1), i1 = Math.min(NR - 1, i + 1);
    const ia = Math.max(0, i - 3), ib = Math.min(NR - 1, i + 3);
    for (let j = 0; j < NC; j++) {
      const jm = j === 0 ? NA - 1 : j - 1, jp = j === NA ? 1 : j + 1;
      const o = i * NC + j;
      const a = (i * NC + jm) * 3, b = (i * NC + jp) * 3, c = (i0 * NC + j) * 3, d = (i1 * NC + j) * 3;
      const tx = pos[b] - pos[a], ty = pos[b + 1] - pos[a + 1], tz = pos[b + 2] - pos[a + 2];
      const rx = pos[d] - pos[c], ry = pos[d + 1] - pos[c + 1], rz = pos[d + 2] - pos[c + 2];
      const nx = ty * rz - tz * ry, ny = tz * rx - tx * rz, nzv = tx * ry - ty * rx;
      const l = Math.hypot(nx, ny, nzv) || 1;
      nor[o * 3] = nx / l; nor[o * 3 + 1] = ny / l; nor[o * 3 + 2] = nzv / l;
      const ja = (j - 3 + NA) % NA, jb = (j + 3) % NA;
      let dth = Math.abs(th[jb] - th[ja]); if (dth > Math.PI) dth = 2 * Math.PI - dth;
      const sp = Math.max(radii[ib] - radii[ia], radii[i] * dth) * 0.5;
      const avg = (hgt[ia * NC + j] + hgt[ib * NC + j] + hgt[i * NC + ja] + hgt[i * NC + jb]) * 0.25;
      ao[o] = clamp(1 - ((avg - hgt[o]) / Math.max(sp, 0.5)) * 1.4, 0.4, 1);
    }
    if (performance.now() - t0 > 10) { await yieldUI(); t0 = performance.now(); }
  }
  const idx = new Uint32Array((NR - 1) * NA * 6); let k = 0;
  for (let i = 0; i < NR - 1; i++) {
    for (let j = 0; j < NA; j++) {
      const a = i * NC + j, b = a + 1, c = a + NC, d = c + 1;
      idx[k++] = a; idx[k++] = b; idx[k++] = c; idx[k++] = b; idx[k++] = d; idx[k++] = c;
    }
  }
  const g = new THREE.BufferGeometry();
  g.setAttribute('position', new THREE.BufferAttribute(pos, 3));
  g.setAttribute('normal', new THREE.BufferAttribute(nor, 3));
  g.setAttribute('aAO', new THREE.BufferAttribute(ao, 1));
  g.setIndex(new THREE.BufferAttribute(idx, 1));
  g.boundingSphere = new THREE.Sphere(new THREE.Vector3(CENTER.x, 0, CENTER.z), 12000);
  return g;
}

// ---------------------------------------------------------------- props
function treeTexture(THREE) {
  const W = 128, Hh = 256;
  const cv = document.createElement('canvas'); cv.width = W; cv.height = Hh;
  const g = cv.getContext('2d');
  const r = mulberry32(42);
  g.fillStyle = 'rgb(64,48,38)'; g.fillRect(W / 2 - 2, Hh * 0.5, 4, Hh * 0.5);
  const tiers = 30;
  for (let i = 0; i < tiers; i++) {
    const t = i / (tiers - 1);
    const y = Hh * (0.95 - t * 0.9);
    const w = W * 0.47 * Math.pow(1 - t, 0.9) + 2.5;
    for (let b = 0; b < 12; b++) {
      const side = b % 2 ? 1 : -1;
      const len = w * (0.55 + r() * 0.5);
      const x0 = W / 2 + side * r() * 2, y0 = y + (r() - 0.5) * 7;
      const x1 = W / 2 + side * len, y1 = y0 + 3 + r() * 9 * (1 - t);
      const sh = 70 + r() * 70 + t * 50 + (len / w) * 30;
      g.strokeStyle = `rgb(${(sh * 0.5) | 0},${sh | 0},${(sh * 0.62) | 0})`;
      g.lineWidth = 1.5 + r() * 2.5 * (1 - t * 0.7);
      g.beginPath(); g.moveTo(x0, y0); g.quadraticCurveTo((x0 + x1) / 2, y0 - 2, x1, y1); g.stroke();
      for (let q = 0; q < 5; q++) {
        const f = 0.25 + q * 0.17; const px = x0 + (x1 - x0) * f, py = y0 + (y1 - y0) * f * f;
        const s2 = sh * (0.75 + r() * 0.5);
        g.fillStyle = `rgba(${(s2 * 0.5) | 0},${s2 | 0},${(s2 * 0.6) | 0},0.9)`;
        g.beginPath(); g.ellipse(px, py + 1.5, 2.5 + r() * 4 * (1 - t * 0.6), 1.8 + r() * 2, 0, 0, Math.PI * 2); g.fill();
      }
    }
  }
  g.fillStyle = 'rgb(70,140,86)';
  g.beginPath(); g.moveTo(W / 2, 2); g.lineTo(W / 2 + 3, Hh * 0.08); g.lineTo(W / 2 - 3, Hh * 0.08); g.fill();
  const tex = new THREE.CanvasTexture(cv);
  tex.generateMipmaps = true; tex.minFilter = THREE.LinearMipmapLinearFilter; tex.magFilter = THREE.LinearFilter;
  tex.wrapS = tex.wrapT = THREE.ClampToEdgeWrapping; tex.anisotropy = 4;
  return tex;
}
function treeCardGeometry(THREE) {
  const pos = []; const uv = []; const idx = [];
  for (let q = 0; q < 3; q++) {
    const a = (q / 3) * Math.PI; const cx = Math.cos(a) * 0.5, cz = Math.sin(a) * 0.5; const b = q * 4;
    pos.push(-cx, 0, -cz, cx, 0, cz, cx, 1, cz, -cx, 1, -cz);
    uv.push(0, 0, 1, 0, 1, 1, 0, 1);
    idx.push(b, b + 1, b + 2, b, b + 2, b + 3);
  }
  const g = new THREE.BufferGeometry();
  g.setAttribute('position', new THREE.Float32BufferAttribute(pos, 3));
  g.setAttribute('aUv', new THREE.Float32BufferAttribute(uv, 2));
  g.setIndex(idx);
  g.boundingSphere = new THREE.Sphere(new THREE.Vector3(0, 0.5, 0), 1);
  return g;
}
function rockProto(THREE, seed, topCut = null) {
  const r = mulberry32(seed); const nz = createNoise2D(seed * 13 + 1);
  const g = new THREE.IcosahedronGeometry(1, 2);
  const p = g.attributes.position;
  const planes = [];
  for (let i = 0; i < 6; i++) { const t = r() * Math.PI * 2, ph = Math.acos(r() * 2 - 1); planes.push([Math.sin(ph) * Math.cos(t), Math.cos(ph), Math.sin(ph) * Math.sin(t), 0.6 + r() * 0.3]); }
  if (topCut !== null) planes.push([0, 1, 0, topCut]);
  planes.push([0, -1, 0, 0.55]);
  for (let v = 0; v < p.count; v++) {
    let x = p.getX(v), y = p.getY(v), z = p.getZ(v);
    const kk = 1 + 0.16 * nz(x * 1.3 + y * 0.7, z * 1.3 - y * 0.5);
    x *= kk; y *= kk; z *= kk;
    for (const [a, b, c, d] of planes) { const e = x * a + y * b + z * c - d; if (e > 0) { x -= a * e; y -= b * e; z -= c * e; } }
    p.setXYZ(v, x, y, z);
  }
  g.computeVertexNormals();
  return g;
}

// ---------------------------------------------------------------- world
export async function createMoraine(THREE, engine, shared) {
  const V3 = THREE.Vector3;
  const scene = new THREE.Scene();
  scene.name = 'moraine';
  const T = makeTerrain();
  const { H } = T;
  const rng = mulberry32(2024);
  const _y = new V3(0, 1, 0);
  const addMesh = (mesh, depthMat) => { attachDepth(mesh, depthMat); mesh.frustumCulled = false; scene.add(mesh); return mesh; };
  const mk = (kind, side) => makeWorldMaterial(THREE, { uniforms: { ...shared, uKind: { value: kind } }, vertexShader: PROP_VERT, fragmentShader: PROP_FRAG, side });
  const inst = (geo, matPair, mats) => {
    const m = new THREE.InstancedMesh(geo, matPair.mat, mats.length);
    mats.forEach((x, i) => m.setMatrixAt(i, x));
    m.instanceMatrix.needsUpdate = true;
    return addMesh(m, matPair.depthMat);
  };
  const quatY = (a) => new THREE.Quaternion().setFromAxisAngle(_y, a);

  // ---- terrain
  {
    const geo = await buildTerrainGeometry(THREE, T);
    const { mat, depthMat } = makeWorldMaterial(THREE, {
      uniforms: { ...shared, uRock: { value: new THREE.Vector4(ROCK.x, ROCK.z, ROCK.rx * 1.08, ROCK.rz * 1.08) } },
      vertexShader: TERRAIN_VERT, fragmentShader: TERRAIN_FRAG,
    });
    addMesh(new THREE.Mesh(geo, mat), depthMat);
  }
  await yieldUI();

  // ---- companion slab + anchor (avatar faces +z; the docked lens looks -z down the lake)
  const AX = 8, AZ = 36;
  let top = -Infinity;
  for (let a = 0; a < 12; a++) for (const rr of [0, 0.8, 1.6]) top = Math.max(top, H(AX + Math.cos(a) * rr * 1.2, AZ + Math.sin(a) * rr));
  const slabTop = top + 0.3;
  const anchor = new THREE.Object3D();
  anchor.position.set(AX, slabTop, AZ);
  scene.add(anchor);
  const rockMat = mk(0);
  {
    const slab = new THREE.Mesh(rockProto(THREE, 77, 0.3), rockMat.mat);
    slab.scale.set(2.5, 1.6, 2.1); slab.position.set(AX, slabTop - 0.48, AZ); slab.rotation.y = 0.2;
    addMesh(slab, rockMat.depthMat);
    const lantern = new THREE.Mesh(new THREE.CylinderGeometry(0.09, 0.11, 0.28, 10), mk(5).mat);
    lantern.position.set(-0.85, 0.14, 0.85);
    anchor.add(lantern); lantern.frustumCulled = false;
  }

  // ---- boulders: Rockpile field, shore stones, talus under Babel
  {
    const protos = [rockProto(THREE, 11), rockProto(THREE, 23), rockProto(THREE, 37, 0.45)];
    const sets = [[], [], []];
    const eye = { x: EYE.x, z: EYE.z };
    const place = (x, z, s, sink = 0.25) => {
      const sx = s * (0.9 + rng() * 0.4), sy = s * (0.55 + rng() * 0.35), sz = s * (0.8 + rng() * 0.4);
      const q = quatY(rng() * 6.28).multiply(new THREE.Quaternion().setFromAxisAngle(new V3(1, 0, 0), (rng() - 0.5) * 0.3));
      sets[Math.floor(rng() * 3)].push(new THREE.Matrix4().compose(new V3(x, H(x, z) - sy * sink, z), q, new V3(sx, sy, sz)));
    };
    let tries = 0; let n = 0;
    while (n < 340 && tries++ < 6000) {
      const a = rng() * Math.PI * 2, rr = Math.sqrt(rng()) * 1.12;
      const x = ROCK.x + Math.cos(a) * rr * ROCK.rx, z = ROCK.z + Math.sin(a) * rr * ROCK.rz;
      const de = Math.hypot(x - eye.x, z - eye.z);
      if (Math.hypot(x - AX, z - AZ) < 3.4 || de < 4.5) continue;
      if (Math.abs(x - AX) < 2.6 && z < AZ && z > AZ - 11) continue;           // keep the docked lens clear
      if (z < eye.z + 1 && Math.abs(x - eye.x) < (eye.z + 1 - z) * 1.1 + 1.5 && de < 30) continue; // and the outlook's sightline
      place(x, z, (0.45 + 2.2 * Math.pow(rng(), 2.2)) * (0.45 + 0.55 * ss(4, 22, de))); n++;
    }
    // fine rubble between the blocks (small enough to read as texture underfoot)
    tries = 0; n = 0;
    while (n < 420 && tries++ < 6000) {
      const a = rng() * Math.PI * 2, rr = Math.sqrt(rng()) * 1.05;
      const x = ROCK.x + Math.cos(a) * rr * ROCK.rx, z = ROCK.z + Math.sin(a) * rr * ROCK.rz;
      if (Math.hypot(x - AX, z - AZ) < 2.6 || Math.hypot(x - eye.x, z - eye.z) < 1.6) continue;
      if (Math.abs(x - AX) < 1.8 && z < AZ && z > AZ - 11) continue;
      place(x, z, 0.12 + 0.4 * Math.pow(rng(), 1.6), 0.35); n++;
    }
    // dense scatter right around the outlook so the foreground reads as a rock pile, not a slab;
    // stones stay low (<0.4 m) so they sit well under the eye line and never hide the lake
    tries = 0; n = 0;
    while (n < 300 && tries++ < 6000) {
      const a = rng() * Math.PI * 2, r = 2.2 + Math.pow(rng(), 1.4) * 26;
      const x = eye.x + Math.cos(a) * r * 1.2, z = eye.z + Math.sin(a) * r;
      if (H(x, z) < 0.3 || Math.hypot(x - AX, z - AZ) < 2.6) continue;
      if (Math.abs(x - AX) < 1.8 && z < AZ && z > AZ - 11) continue;
      place(x, z, (0.1 + 0.28 * Math.pow(rng(), 1.8)) * (0.7 + 0.3 * ss(3, 14, r)), 0.4); n++;
    }
    tries = 0; n = 0;
    while (n < 170 && tries++ < 8000) {
      const z = -40 - rng() * 900; const side = rng() < 0.5 ? -1 : 1;
      const x = T.shoreX(z, side) + side * (rng() * 14 - 4);
      const h = H(x, z); if (h < -0.6 || h > 6) continue;
      if (Math.abs(z + 150) < 7 && x > T.shoreX(-150, 1) - 26 && x < T.shoreX(-150, 1) + 8) continue; // keep the dock clear
      place(x, z, 0.4 + 1.6 * Math.pow(rng(), 2.5), 0.35); n++;
    }
    for (let i = 0; i < 70; i++) {
      const z = -150 - rng() * 1000; const x = T.shoreX(z, -1) - 6 - rng() * 60;
      if (H(x, z) < 0) continue;
      place(x, z, 2.5 + rng() * 6, 0.3);
    }
    protos.forEach((g, i) => { if (sets[i].length) inst(g, rockMat, sets[i]); });
  }

  // ---- conifers (subalpine fir) with ~17% golden larch, card impostors
  {
    const nzT = createNoise2D(77);
    const mats = [];
    let tries = 0;
    while (mats.length < 4200 && tries++ < 30000) {
      let x, z;
      if (rng() < 0.62) { x = -700 + rng() * 1300; z = -1000 + rng() * 1250; } else { x = -1400 + rng() * 3000; z = -2300 + rng() * 3000; }
      if (fbm(nzT, x * 0.008, z * 0.008, 2) < -0.12) continue;
      const rq = ((x - ROCK.x) / ROCK.rx) ** 2 + ((z - ROCK.z) / ROCK.rz) ** 2;
      if (rq < 1.3) continue;
      const h = H(x, z);
      if (h < 1.8 || h > 300 + 100 * nzT(x * 0.002, z * 0.002)) continue;
      const slope = Math.hypot(H(x + 3, z) - h, H(x, z + 3) - h) / 3;
      if (slope > 0.9) continue;
      const ht = 11 + rng() * 15 + (rng() < 0.1 ? 8 : 0);
      const w = ht * (0.3 + rng() * 0.1);
      mats.push(new THREE.Matrix4().compose(new V3(x, h - 0.6, z), quatY(rng() * 6.28), new V3(w, ht, w)));
    }
    const { mat, depthMat } = makeWorldMaterial(THREE, {
      uniforms: { ...shared, uTex: { value: treeTexture(THREE) } },
      vertexShader: TREE_VERT, fragmentShader: TREE_FRAG, side: THREE.DoubleSide, alphaToCoverage: true,
    });
    inst(treeCardGeometry(THREE), { mat, depthMat }, mats);
  }
  await yieldUI();

  // ---- driftwood logjam at the outlet end
  {
    const g = new THREE.CylinderGeometry(1, 1, 1, 8, 1); g.rotateZ(Math.PI / 2);
    const mats = [];
    for (let c = 0; c < 7; c++) {
      let cx = 0, cz = 0; let ok = false;
      for (let t = 0; t < 60 && !ok; t++) { cz = 10 - rng() * 70; cx = T.shoreX(cz, rng() < 0.65 ? 1 : -1) * (0.9 + rng() * 0.1); ok = H(cx, cz) < -0.2 && H(cx, cz) > -3; }
      if (!ok) continue;
      const dir = rng() * Math.PI;
      for (let i = 0; i < 10; i++) {
        const x = cx + (rng() - 0.5) * 14, z = cz + (rng() - 0.5) * 10;
        const r = 0.16 + rng() * 0.18; const len = 5 + rng() * 9;
        const h = H(x, z); const y = h > 0 ? h + r * 0.6 : 0.02 + r * 0.1;
        mats.push(new THREE.Matrix4().compose(new V3(x, y, z), quatY(dir + (rng() - 0.5) * 0.5), new V3(len, r, r)));
      }
    }
    if (mats.length) inst(g, mk(1), mats);
  }

  // ---- lodge cabins, dock and red canoes on the right shore
  {
    const walls = []; const roofs = [];
    const box = new THREE.BoxGeometry(1, 1, 1); box.translate(0, 0.5, 0);
    const prism = new THREE.CylinderGeometry(1, 1, 1, 3, 1); prism.rotateX(-Math.PI / 2);
    for (let i = 0; i < 7; i++) {
      const z = -175 - i * 27 + (rng() - 0.5) * 8;
      const x = T.shoreX(z, 1) + 26 + rng() * 26;
      const w = 6 + rng() * 2.5, l = 8 + rng() * 3, hw = 3.4 + rng() * 0.8;
      let lo = Infinity; for (const [dx, dz] of [[-1, -1], [1, -1], [1, 1], [-1, 1]]) lo = Math.min(lo, H(x + dx * w * 0.6, z + dz * l * 0.6));
      const ry = Math.PI / 2 + (rng() - 0.5) * 0.25; const q = quatY(ry);
      walls.push(new THREE.Matrix4().compose(new V3(x, lo - 0.4, z), q, new V3(w, hw + 0.4, l)));
      const rh = 2.4 + rng() * 0.6;
      roofs.push(new THREE.Matrix4().compose(new V3(x, lo + hw + rh * 0.5 / 1.5, z), q, new V3((w / 1.732) * 1.2, rh / 1.5, l * 1.1)));
    }
    inst(box, mk(2), walls);
    inst(prism, mk(3), roofs);
    const zd = -150; const xs = T.shoreX(zd, 1);
    const plank = mk(6);
    const dock = new THREE.Mesh(new THREE.BoxGeometry(1, 1, 1), plank.mat);
    dock.scale.set(24, 0.28, 2.2); dock.position.set(xs - 8, 0.5, zd);
    addMesh(dock, plank.depthMat);
    const posts = [];
    for (let i = 0; i < 7; i++) for (const s of [-1, 1]) posts.push(new THREE.Matrix4().compose(new V3(xs + 3 - i * 3.7, -0.3, zd + s * 1.02), quatY(0), new V3(1, 1, 1)));
    inst(new THREE.CylinderGeometry(0.11, 0.13, 1.8, 7), plank, posts);
    const hull = new THREE.SphereGeometry(1, 16, 8, 0, Math.PI * 2, Math.PI / 2, Math.PI / 2);
    const canoes = [];
    for (let i = 0; i < 6; i++) {
      const side = i % 2 ? 1 : -1;
      canoes.push(new THREE.Matrix4().compose(new V3(xs - 5 - Math.floor(i / 2) * 6.2 + rng(), 0.27, zd + side * (2.1 + rng() * 0.5)), quatY(Math.PI / 2 + (rng() - 0.5) * 0.2), new V3(0.46, 0.34, 2.6)));
    }
    inst(hull, mk(4, THREE.DoubleSide), canoes);
  }

  // ---- water: planar reflection (half-res HDR) + rock-flour body
  const reflRT = new THREE.WebGLRenderTarget(2, 2, { type: THREE.HalfFloatType, depthBuffer: true });
  const water = new THREE.Mesh(
    new THREE.PlaneGeometry(1000, 1700).rotateX(-Math.PI / 2).translate(-40, 0, -600),
    new THREE.ShaderMaterial({
      uniforms: { ...shared, uRefl: { value: reflRT.texture }, uReflMat: { value: new THREE.Matrix4() }, uReflOn: { value: 0 } },
      vertexShader: WATER_VERT, fragmentShader: WATER_FRAG,
    }),
  );
  water.frustumCulled = false;
  scene.add(water);
  const reflCam = new THREE.PerspectiveCamera();
  reflCam.layers.set(0);
  const _f = new V3(); const _u = new V3(); const _t = new V3();
  const texBias = new THREE.Matrix4().set(0.5, 0, 0, 0.5, 0, 0.5, 0, 0.5, 0, 0, 0.5, 0.5, 0, 0, 0, 1);
  function beforeRender({ camera }) {
    const U = water.material.uniforms;
    if (camera.position.y < 0.05) { U.uReflOn.value = 0; return; }
    const w = Math.max(2, Math.round(engine.size.W * 0.5)), h = Math.max(2, Math.round(engine.size.H * 0.5));
    if (reflRT.width !== w || reflRT.height !== h) reflRT.setSize(w, h);
    reflCam.projectionMatrix.copy(camera.projectionMatrix);
    reflCam.projectionMatrixInverse.copy(camera.projectionMatrixInverse);
    reflCam.near = camera.near; reflCam.far = camera.far;
    reflCam.position.set(camera.position.x, -camera.position.y, camera.position.z);
    _f.set(0, 0, -1).applyQuaternion(camera.quaternion); _f.y = -_f.y;
    _u.set(0, 1, 0).applyQuaternion(camera.quaternion); _u.y = -_u.y;
    reflCam.up.copy(_u);
    reflCam.lookAt(_t.copy(reflCam.position).add(_f));
    reflCam.updateMatrixWorld();
    water.visible = false; shared.uClipReflect.value = 1;
    engine.renderTo(reflRT, scene, reflCam, true);
    water.visible = true; shared.uClipReflect.value = 0;
    U.uReflMat.value.copy(texBias).multiply(reflCam.projectionMatrix).multiply(reflCam.matrixWorldInverse);
    U.uReflOn.value = 1;
  }

  // ---- sky: cumulus towers behind the Ten Peaks, a few flanking heaps
  const sky = createSky(THREE, shared, {
    seed: 23, cirrus: 0.55,
    clusters: [
      { x: -3400, y: 1500, z: -7600, size: 1300, height: 0.95, stretch: 1.8 },
      { x: 1200, y: 1700, z: -8600, size: 1500, height: 1.05, stretch: 1.7 },
      { x: 5200, y: 1450, z: -6600, size: 1150, height: 0.85, stretch: 1.9 },
      { x: -7000, y: 1800, z: -3000, size: 900, height: 0.8, stretch: 1.8 },
      { x: 7200, y: 1900, z: -2400, size: 950, height: 0.9, stretch: 1.7 },
      { x: -2400, y: 2300, z: 5200, size: 900, height: 0.9 },
      { x: 3400, y: 2100, z: 6200, size: 950, height: 1.0 },
      { x: 9000, y: 2200, z: 1500, size: 800, height: 0.85 },
    ],
  });
  scene.add(sky.group);

  // ---- shadows
  const cascades = [
    { c: engine.createShadowCascade(4096), center: new V3(0, 20, -70), radius: 260, range: 12000, bias: 0.4 },
    { c: engine.createShadowCascade(2048), center: new V3(250, 300, -1500), radius: 2500, range: 12000, bias: 5 },
  ];

  // ---- camera presets
  const eyeOut = new V3(EYE.x, H(EYE.x, EYE.z) + 1.7, EYE.z);
  // shoreline: standing on the canoe dock near its root, looking down the lake
  const eyeShore = new V3(T.shoreX(-150, 1) - 3, 0.64 + 1.6, -147.5);
  const cameraPresets = [
    { id: 'outlook', label: 'Rockpile', kind: 'eye' },
    { id: 'shore', label: 'Shoreline', kind: 'eye' },
    { id: 'valley', label: 'Valley', kind: 'orbit' },
  ];
  function getCameraBase(id, out) {
    if (id === 'valley') { out.target.set(-30, 200, -900); out.dist = 1700; out.yaw = 0.28; out.pitch = 0.17; out.fov = 44; return out; }
    if (id === 'shore') { out.pos.copy(eyeShore); out.yaw = -0.3; out.pitch = 0.03; out.fov = 60; return out; }
    out.pos.copy(eyeOut); out.yaw = 0.04; out.pitch = -0.03; out.fov = 60;
    return out;
  }
  const groundHeight = (x, z) => Math.max(H(x, z), 0.3);

  // soft terrain occlusion of the sun for the companion (cached per sun direction)
  const svc = { key: '', val: 1 };
  function sunVisibility(p, sunDir) {
    if (sunDir.y <= 0) return 0;
    const key = `${sunDir.x.toFixed(3)}|${sunDir.y.toFixed(3)}|${sunDir.z.toFixed(3)}|${p.x.toFixed(1)}|${p.y.toFixed(1)}|${p.z.toFixed(1)}`;
    if (key === svc.key) return svc.val;
    let vis = 1;
    for (let d = 3; d < 6000 && vis > 0; d *= 1.08) {
      const clear = p.y + sunDir.y * d - H(p.x + sunDir.x * d, p.z + sunDir.z * d);
      vis = Math.min(vis, clamp(clear / (0.6 + d * 0.012), 0, 1));
    }
    svc.key = key; svc.val = vis;
    return vis;
  }

  const tod = {
    day: {
      sunEl: 50, sunAz: -150, sunColor: [1.0, 0.96, 0.9], sunI: 1.95,
      zenith: [0.10, 0.36, 0.86], horizon: [0.62, 0.82, 0.97], glow: [1.0, 0.95, 0.88], glowI: 0.2,
      ambSky: [0.50, 0.68, 1.0], ambSkyI: 0.55, ambGround: [0.45, 0.50, 0.40], ambGroundI: 0.3, shadowTint: [0.78, 0.88, 1.2],
      haze: [0.68, 0.80, 0.96], hazeDensity: 0.00009, hazeFalloff: 0.0009,
      cloudLit: [1.0, 0.98, 0.95], cloudShadow: [0.50, 0.58, 0.78], cirrus: 0.5, stars: 0, night: 0, lamp: 0,
      exposure: 0.82, bloom: 0.045, threshold: 1.25, rays: 0.25, rayColor: [1.0, 0.95, 0.85], streak: 0.02, ghost: 0.008,
      sat: 1.1, contrast: 1.05, gradeShadow: [-0.01, 0.0, 0.025], gradeHigh: [0.015, 0.008, -0.02], gain: [1, 1, 1], vignette: 0.2,
    },
    golden: {
      sunEl: 10, sunAz: 140, sunColor: [1.0, 0.66, 0.42], sunI: 2.5,
      zenith: [0.16, 0.30, 0.62], horizon: [1.0, 0.78, 0.60], glow: [1.0, 0.58, 0.32], glowI: 0.8,
      ambSky: [0.52, 0.56, 0.78], ambSkyI: 0.5, ambGround: [0.62, 0.46, 0.34], ambGroundI: 0.36, shadowTint: [0.86, 0.88, 1.1],
      haze: [0.98, 0.76, 0.60], hazeDensity: 0.00011, hazeFalloff: 0.0009,
      cloudLit: [1.0, 0.80, 0.62], cloudShadow: [0.42, 0.42, 0.62], cirrus: 0.7, stars: 0, night: 0, lamp: 0,
      exposure: 0.95, bloom: 0.07, threshold: 1.1, rays: 0.6, rayColor: [1.0, 0.76, 0.5], streak: 0.05, ghost: 0.02,
      sat: 1.14, contrast: 1.06, gradeShadow: [0.0, -0.004, 0.04], gradeHigh: [0.03, 0.01, -0.03], gain: [1, 0.99, 0.97], vignette: 0.24,
    },
    blue: {
      sunEl: -5, sunAz: 100, sunColor: [1.0, 0.56, 0.55], sunI: 0.3,
      zenith: [0.05, 0.09, 0.28], horizon: [0.42, 0.42, 0.62], glow: [0.9, 0.5, 0.45], glowI: 0.55,
      ambSky: [0.38, 0.46, 0.82], ambSkyI: 0.45, ambGround: [0.25, 0.25, 0.32], ambGroundI: 0.22, shadowTint: [1, 1, 1],
      haze: [0.36, 0.40, 0.62], hazeDensity: 0.00012, hazeFalloff: 0.0009,
      cloudLit: [0.85, 0.62, 0.72], cloudShadow: [0.2, 0.22, 0.4], cirrus: 0.55, stars: 0.6, night: 1, lamp: 0,
      exposure: 1.25, bloom: 0.1, threshold: 0.9, rays: 0, rayColor: [0.8, 0.8, 1.0], streak: 0.06, ghost: 0.02,
      sat: 1.08, contrast: 1.04, gradeShadow: [-0.01, 0.0, 0.05], gradeHigh: [0.02, 0.0, -0.01], gain: [1, 1, 1], vignette: 0.26,
    },
  };

  return {
    id: 'moraine', label: 'Moraine Lake', scene, near: 0.3, far: 14000, sky, tod,
    cameraPresets, getCameraBase, anchor, cascades, update() {}, beforeRender, groundHeight,
    dock: { dist: 1.85, height: 1.38, fov: 26 },
    sunVisibility,
    // warm camp lantern on the slab: a faint fill by day, the key light at blue hour
    interiorLight: { parent: anchor, local: [-0.85, 0.55, 0.85], color: [1.0, 0.78, 0.55] },
    fx: { petal: '#e8b13a', tip: '#ffe07a', petals: 0.4, motes: 0.75 },
    hazeBase: 0,
  };
}
