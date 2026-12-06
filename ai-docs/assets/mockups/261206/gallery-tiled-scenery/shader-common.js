// Shared GLSL for the tiled ray-march scenery grounds.
//
// PORT: lands as agents-plugin-tool/frontend/src/scenery/ground-tiled-common.ts.
// Every bake/composite program prepends the production SKY_BASE_GLSL contract,
// so terrain shading reuses applyAerialPerspective / sampleCloudShadow /
// skyGrade and the composite re-samples the live baked sky (sampleBakedSky).
import { SKY_BASE_GLSL } from "./engine/scenery/sky-shaders.js";

export const TILE_COLS = 4;
export const TILE_ROWS = 4;
export const OVERSCAN = 1.16; // +-8% of the half-extent on every side (tan space)

export const NOISE_GLSL = `
const mat2 M2 = mat2(0.8, -0.6, 0.6, 0.8);
float hash12(vec2 p) {
  uvec2 q = uvec2(ivec2(floor(p))) * uvec2(1597334673u, 3812015801u);
  uint n = (q.x ^ q.y) * 1597334673u;
  return float(n) * (1.0 / 4294967295.0);
}
float hash11(float p) { return hash12(vec2(p, p * 0.37 + 17.0)); }
// Quintic value noise with analytic derivatives: (value in [-1,1], d/dx, d/dy).
vec3 noised(vec2 x) {
  vec2 i = floor(x), f = x - i;
  vec2 u = f * f * f * (f * (f * 6.0 - 15.0) + 10.0);
  vec2 du = 30.0 * f * f * (f * (f - 2.0) + 1.0);
  float a = hash12(i), b = hash12(i + vec2(1.0, 0.0));
  float c = hash12(i + vec2(0.0, 1.0)), d = hash12(i + vec2(1.0, 1.0));
  float k1 = b - a, k2 = c - a, k4 = a - b - c + d;
  return vec3(-1.0 + 2.0 * (a + k1 * u.x + k2 * u.y + k4 * u.x * u.y),
              2.0 * du * vec2(k1 + k4 * u.y, k2 + k4 * u.x));
}
float vnoise(vec2 x) {
  vec2 i = floor(x), f = x - i;
  vec2 u = f * f * (3.0 - 2.0 * f);
  float a = hash12(i), b = hash12(i + vec2(1.0, 0.0));
  float c = hash12(i + vec2(0.0, 1.0)), d = hash12(i + vec2(1.0, 1.0));
  return -1.0 + 2.0 * mix(mix(a, b, u.x), mix(c, d, u.x), u.y);
}
float fbm(vec2 x, int oct) {
  float s = 0.0, a = 0.5;
  for (int i = 0; i < 10; i++) {
    if (i >= oct) break;
    s += a * vnoise(x);
    x = M2 * x * 2.03;
    a *= 0.5;
  }
  return s;
}
// Erosion-like fbm: derivative-attenuated octaves (sharp crests, smooth valleys).
float erodedFbm(vec2 x, int oct) {
  float a = 0.0, b = 1.0;
  vec2 d = vec2(0.0);
  for (int i = 0; i < 13; i++) {
    if (i >= oct) break;
    vec3 n = noised(x);
    d += n.yz;
    a += b * n.x / (1.0 + dot(d, d));
    b *= 0.5;
    x = M2 * x * 2.0;
  }
  return a;
}
// Octaves resolvable at distance t for a feature scale (pixel-footprint band limit).
int octFor(float scale, float t, float pix, int lo, int hi) {
  float o = log2(scale / max(t * pix * 1.5, 1e-3));
  return clamp(int(o), lo, hi);
}
// Linear view-z, log encoded into 16 bits across two RGBA8 channels.
const float ZLOG = 16.609640474;
vec2 packZ(float z) {
  float e = clamp(log2(max(z, 1.0)) / ZLOG, 0.0, 1.0);
  float v = floor(e * 65535.0 + 0.5);
  float hi = floor(v / 256.0);
  return vec2(hi, v - hi * 256.0) / 255.0;
}
float unpackZ(vec2 c) {
  float v = floor(c.x * 255.0 + 0.5) * 256.0 + floor(c.y * 255.0 + 0.5);
  return exp2(v / 65535.0 * ZLOG);
}
float sdBox(vec3 p, vec3 b) {
  vec3 q = abs(p) - b;
  return length(max(q, 0.0)) + min(max(q.x, max(q.y, q.z)), 0.0);
}
float sdCyl(vec3 p, float r, float h) {
  vec2 d = abs(vec2(length(p.xz), p.y)) - vec2(r, h);
  return min(max(d.x, d.y), 0.0) + length(max(d, 0.0));
}
`;

// ---------------------------------------------------------------- bake pass
export const BAKE_VS = `#version 300 es
precision highp float;
void main() {
  vec2 p = vec2(float((gl_VertexID << 1) & 2), float(gl_VertexID & 2));
  gl_Position = vec4(p * 2.0 - 1.0, 0.0, 1.0);
}`;

export const BAKE_HEADER = `#version 300 es
precision highp float;
precision highp int;
precision highp sampler2D;
${SKY_BASE_GLSL}
${NOISE_GLSL}
uniform vec3 uEye, uFwd, uRight, uUp;
uniform vec2 uTan;        // overscanned tanHalfX / tanHalfY
uniform vec2 uRes;        // back target size (px)
uniform float uPix;       // angular size of one bake texel (rad)
uniform vec3 uSunColor, uAmbientColor;
uniform vec4 uEnvB;       // x night, y wetness, z overcast, w snowCover (snapshot at bake start)
layout(location = 0) out vec4 oBgCol;
layout(location = 1) out vec4 oBgDep;
layout(location = 2) out vec4 oFgCol;
layout(location = 3) out vec4 oFgDep;
struct Surf { vec3 col; float cov; float t; float mat; float aux; };
Surf skySurf() { return Surf(vec3(0.0), 0.0, 1e5, 0.0, 0.0); }
float softShadowK(float h, float t, float k) { return clamp(k * h / max(t, 1e-3), 0.0, 1.0); }
vec3 skyAmbient(vec3 n) { return mix(uAmbientColor * 0.42, uAmbientColor * 1.04, 0.5 + 0.5 * n.y); }
vec3 finishSurface(vec3 hdr, vec3 p) { return skyGrade(applyAerialPerspective(hdr, p, uEye)); }
`;

export const BAKE_MAIN = `
void main() {
  vec2 ndc = gl_FragCoord.xy / uRes * 2.0 - 1.0;
  vec3 rd = normalize(uFwd + uRight * (ndc.x * uTan.x) + uUp * (ndc.y * uTan.y));
  float zf = dot(rd, uFwd);
  Surf b = traceLayer(uEye, rd, 0);
  Surf f = traceLayer(uEye, rd, 1);
  oBgCol = vec4(b.col * b.cov, b.cov);
  oBgDep = vec4(packZ(b.cov > 0.0 ? b.t * zf : 1e5), b.mat / 255.0, b.aux);
  oFgCol = vec4(f.col * f.cov, f.cov);
  oFgDep = vec4(packZ(f.cov > 0.0 ? f.t * zf : 1e5), f.mat / 255.0, f.aux);
}`;

// ------------------------------------------------------------ composite pass
export const COMPOSITE_VS = `#version 300 es
precision highp float;
out vec2 vNdc;
void main() {
  vec2 p = vec2(float((gl_VertexID << 1) & 2), float(gl_VertexID & 2));
  vNdc = p * 2.0 - 1.0;
  gl_Position = vec4(vNdc, 0.0, 1.0);
}`;

export const COMPOSITE_HEADER = `#version 300 es
precision highp float;
precision highp int;
precision highp sampler2D;
${SKY_BASE_GLSL}
${NOISE_GLSL}
in vec2 vNdc;
out vec4 oFrag;
uniform sampler2D uBgCol, uBgDep, uFgCol, uFgDep, uBkCol, uBkDep;
uniform vec3 uE0, uF0, uR0, uU0;  // bake camera of the bound Front target
uniform vec2 uT0, uTexel;
uniform vec3 uE1, uF1, uR1, uU1;  // live (pointer-parallax) camera
uniform vec2 uT1;
uniform vec2 uNearFar;            // host camera planes for gl_FragDepth
uniform vec2 uView;               // drawing buffer px
uniform float uTime, uAlpha, uSkyOnly, uHasFg;
uniform vec4 uLive;               // x night, y rain, z lightning, w overcast
uniform vec3 uSunColor, uAmbientColor;
uniform ivec2 uTileMask;          // x tiles done in Back, y tiles in flight this frame
uniform vec2 uVis;                // x bake-grid overlay on, y bake running
vec2 proj0(vec3 v) {
  float z = max(dot(v, uF0), 1e-3);
  return 0.5 + 0.5 * vec2(dot(v, uR0) / (z * uT0.x), dot(v, uU0) / (z * uT0.y));
}
vec2 proj1(vec3 v) {
  float z = max(dot(v, uF1), 1e-3);
  return vec2(dot(v, uR1) / (z * uT1.x), dot(v, uU1) / (z * uT1.y));
}
float depthAt(sampler2D s, vec2 uv) { return unpackZ(textureLod(s, uv, 0.0).rg); }
// Depth-aware inverse warp of the Front overscan into the live camera: fixed-point
// search along the live ray; on a disocclusion it keeps the farther surface.
vec2 reproject(sampler2D dep, vec3 d1, out float tOut) {
  float k = max(dot(d1, uF0), 1e-3), e = dot(uE1 - uE0, uF0);
  vec2 uv = proj0(d1), bestUv = uv;
  float bestZ = -1.0;
  for (int i = 0; i < 6; i++) {
    float z = depthAt(dep, uv);
    float t = max((z - e) / k, 0.5);
    vec2 nuv = proj0(uE1 + d1 * t - uE0);
    if (length((nuv - uv) / uTexel) < 0.7) { tOut = t; return nuv; }
    if (z > bestZ) { bestZ = z; bestUv = uv; }
    uv = nuv;
  }
  tOut = max((bestZ - e) / k, 0.5);
  return bestUv;
}
vec3 liveSky(vec3 d) { return skyGrade(sampleBakedSky(d)); }
float twinkle(vec2 cell, float rate) {
  float h = hash12(cell);
  return 0.5 + 0.5 * sin(uTime * rate * (0.6 + h) + h * 40.0);
}
`;

// Scene sources must define:
//   vec3 sceneLive(vec3 col, vec3 d1, inout float t, vec4 dep, vec2 uv, float cov)
//   vec3 scenePost(vec3 col, vec3 d1, float t, vec2 uvB)
export const COMPOSITE_MAIN = `
float fragDepth(float t, vec3 d1) {
  float z = max(t * dot(d1, uF1), uNearFar.x);
  float n = uNearFar.x, f = uNearFar.y;
  float ndc = (f + n) / (f - n) - 2.0 * f * n / ((f - n) * z);
  return clamp(0.5 * ndc + 0.5, 0.0, 0.99999);
}
vec3 bakeGrid(vec3 col, vec2 uvG, vec2 uvB) {
  vec2 g = uvG * vec2(${TILE_COLS}.0, ${TILE_ROWS}.0);
  ivec2 tile = ivec2(clamp(floor(g), vec2(0.0), vec2(${TILE_COLS - 1}.0, ${TILE_ROWS - 1}.0)));
  int idx = tile.y * ${TILE_COLS} + tile.x;
  bool done = ((uTileMask.x >> idx) & 1) == 1;
  bool live = ((uTileMask.y >> idx) & 1) == 1;
  if (uVis.y > 0.5) {
    if (done) {
      vec4 bk = texture(uBkCol, uvG);
      col = mix(col, bk.rgb + liveSky(normalize(uF0 + uR0 * ((uvG.x * 2.0 - 1.0) * uT0.x) + uU0 * ((uvG.y * 2.0 - 1.0) * uT0.y))) * (1.0 - bk.a), 0.94);
    } else {
      float l = dot(col, vec3(0.299, 0.587, 0.114));
      col = mix(col, vec3(l) * vec3(0.55, 0.62, 0.78), 0.62);
    }
    if (live) col = mix(col, vec3(1.0, 0.78, 0.36), 0.20 + 0.12 * sin(uTime * 18.0));
  }
  vec2 f = abs(fract(g) - 0.5);
  vec2 px = fwidth(g);
  float line = 1.0 - smoothstep(0.0, 1.2, min((0.5 - f.x) / px.x, (0.5 - f.y) / px.y));
  return mix(col, live ? vec3(1.0, 0.82, 0.42) : vec3(0.58, 0.72, 1.0), line * (live ? 0.95 : 0.55));
}
void main() {
  vec3 d1 = normalize(uF1 + uR1 * (vNdc.x * uT1.x) + uU1 * (vNdc.y * uT1.y));
  if (uSkyOnly > 0.5) { oFrag = vec4(liveSky(d1), 1.0); gl_FragDepth = 0.99999; return; }
  float tB;
  vec2 uvB = reproject(uBgDep, d1, tB);
  vec4 bg = texture(uBgCol, uvB);
  vec4 dep = textureLod(uBgDep, uvB, 0.0);
  vec3 col = bg.rgb;
  if (bg.a < 0.999) col += liveSky(d1) * (1.0 - bg.a);
  if (bg.a < 0.02) tB = 1e5;
  col = sceneLive(col, d1, tB, dep, uvB, bg.a);
  float tS = tB;
  if (uHasFg > 0.5) {
    float tF;
    vec2 uvF = reproject(uFgDep, d1, tF);
    vec4 fg = texture(uFgCol, uvF);
    if (fg.a > 0.004) {
      col = fg.rgb + col * (1.0 - fg.a);
      if (fg.a > 0.5) tS = min(tS, tF);
    }
  }
  // Lightning is live-only (a baked flash would freeze into the Front).
  if (uLive.z > 0.001 && tS < 9e4) col += col * vec3(0.55, 0.68, 0.96) * uLive.z * 0.9;
  col = scenePost(col, d1, tS, uvB);
  if (uVis.x > 0.5) col = bakeGrid(col, proj0(d1), uvB);
  oFrag = vec4(clamp(col, 0.0, 1.0), uAlpha);
  gl_FragDepth = fragDepth(tS, d1);
}`;
