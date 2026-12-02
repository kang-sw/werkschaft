import type { EngineApi } from "../types.ts";

export function createShaders(api: EngineApi) {
  const { COMMON, NOISE, ATMOS, LIGHTING } = api.glsl;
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

  return { TERRAIN_VERT, TERRAIN_FRAG, WATER_VERT, WATER_FRAG, TREE_VERT, TREE_FRAG, PROP_VERT, PROP_FRAG };
}
