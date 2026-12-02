// Scene 2 (default): the Flavian Amphitheatre with a panoramic glass
// elevator rising through the ruined south cavea. All architecture is
// procedural: four-storey outer ring (Doric / Ionic / Corinthian half
// columns, entablatures, attic with pilasters, corbels and windows), inner
// travertine and brick rings, raked radial walls, gallery floors, seating
// sweeps, the arena deck and the hypogeum. Ruin silhouettes are produced in
// the shader by per-bay jagged block-course clipping, so one prototype per
// storey serves all 80 bays through instancing.
import { COMMON, NOISE, ATMOS, LIGHTING, makeWorldMaterial, attachDepth } from './glsl.mjs';
import { mergeParts, boxPart, xform, arcadeShape, extrudeWall, archBand, halfColumn, smoothstep, clamp, createNoise2D, fbm, ridged } from './geom.mjs';
import { createSky, mulberry32 } from './sky.mjs';
import { createElevator } from './elevator.mjs';

const A = 94; const B = 78; const NB = 80; const INTACT = 9999;
const SHAFT = { x: 0, z: 46 };
const LEVELS = [3.0, 17.0, 31.5];

// ---------------------------------------------------------------- shaders
const MASONRY_VERT = /* glsl */ `
attribute float aPart;
attribute float aAO;
#ifdef USE_INSTANCING
attribute vec4 aBay;
#endif
uniform vec4 uBayDefault;
varying vec3 vLocal; varying vec3 vLocalN; varying vec3 vWorld; varying vec3 vNormal;
varying float vPart; varying float vAO; varying vec4 vBay;
void main(){
  mat4 m = modelMatrix;
#ifdef USE_INSTANCING
  m = modelMatrix * instanceMatrix;
  vBay = aBay;
#else
  vBay = uBayDefault;
#endif
  vec4 wp = m * vec4(position, 1.0);
  vWorld = wp.xyz; vLocal = position; vLocalN = normal;
  vNormal = normalize(mat3(m) * normal);
  vPart = aPart; vAO = aAO;
  gl_Position = projectionMatrix * viewMatrix * wp;
}`;

const MASONRY_FRAG = COMMON + NOISE + ATMOS + LIGHTING + /* glsl */ `
uniform vec4 uArch;      // arch half width, spring (story local), wall thickness, story base y
uniform float uWorldUV;  // 1 for non-instanced meshes (wall u from world tangent)
varying vec3 vLocal; varying vec3 vLocalN; varying vec3 vWorld; varying vec3 vNormal;
varying float vPart; varying float vAO; varying vec4 vBay;

float aaGrid(vec2 uv, vec2 cell, float stagger, float w, vec2 fw, out vec2 id){
  float row = floor(uv.y / cell.y);
  vec2 b = vec2(uv.x / cell.x + stagger * mod(row, 2.0), uv.y / cell.y);
  id = floor(b);
  vec2 e = (0.5 - abs(fract(b) - 0.5)) * cell;
  vec2 f = fw * 1.2 + 1e-4;
  vec2 m = 1.0 - smoothstep(vec2(w) - f, vec2(w) + f, e);
  return max(m.x, m.y) * (1.0 - smoothstep(w * 0.8, w * 3.5, max(fw.x, fw.y)));
}
vec3 travertine(vec2 uv, vec2 fw, float seed, float detail){
  vec2 id;
  float mortar = aaGrid(uv, vec2(1.45, 0.62), 0.5, 0.022, fw, id);
  float bh = hash12(id + seed * 3.7);
  float big = fbm2lo(uv * vec2(0.09, 0.14) + seed);
  vec3 c = mix(vec3(0.64, 0.55, 0.41), vec3(0.78, 0.70, 0.55), bh * 0.55 + big * 0.45);
  float fd = 1.0 - smoothstep(0.015, 0.1, max(fw.x, fw.y));
  float pits = smoothstep(0.66, 0.86, vnoise(uv * vec2(7.0, 12.0) + seed * 5.0)) * fd;
  c *= 1.0 - pits * 0.28 * detail;
  float streak = smoothstep(0.5, 0.92, vnoise(vec2(uv.x * 2.3 + seed * 1.3, uv.y * 0.11))) * (0.4 + 0.6 * vnoise(vec2(uv.x * 0.6, uv.y * 0.35)));
  c = mix(c, c * vec3(0.62, 0.60, 0.58), streak * 0.5 * detail);
  float blot = smoothstep(0.52, 0.8, fbm2lo(uv * 0.28 + seed * 1.9 + 7.0));
  c = mix(c, c * vec3(0.55, 0.53, 0.50), blot * 0.5 * detail);
  return mix(c, c * 0.62, mortar * 0.85 * detail);
}
vec3 rubble(vec3 wp){
  float n = fbm2(wp.xz * 1.3 + wp.y * 0.7);
  float speck = smoothstep(0.68, 0.74, vnoise(wp.xy * 7.0 + wp.z * 5.0));
  vec3 c = mix(vec3(0.30, 0.25, 0.20), vec3(0.46, 0.39, 0.31), n);
  return mix(c, vec3(0.46, 0.20, 0.11), speck * 0.45);
}
vec3 brick(vec2 uv, vec2 fw, float seed){
  vec2 id;
  float mortar = aaGrid(uv, vec2(0.42, 0.068), 0.5, 0.008, fw, id);
  vec3 b = mix(vec3(0.36, 0.13, 0.065), vec3(0.52, 0.24, 0.12), hash12(id + seed));
  float fd = 1.0 - smoothstep(0.006, 0.03, max(fw.x, fw.y));
  vec3 c = mix(vec3(0.43, 0.22, 0.12), mix(b, vec3(0.58, 0.52, 0.42), mortar), fd);
  vec2 tid; float tm = aaGrid(uv, vec2(0.95, 0.55), 0.5, 0.02, fw, tid);
  float tufa = smoothstep(0.6, 0.64, fbm2lo(uv * vec2(0.16, 0.26) + seed * 2.3));
  vec3 tc = mix(vec3(0.46, 0.41, 0.30), vec3(0.60, 0.54, 0.40), hash12(tid + 9.0));
  c = mix(c, mix(tc, tc * 0.62, tm), tufa);
  c *= 0.74 + 0.38 * fbm2lo(uv * vec2(0.7, 0.2) + seed * 4.0);
  c *= 1.0 - 0.28 * smoothstep(0.55, 0.95, vnoise(vec2(uv.x * 1.7 + seed, uv.y * 0.1)));
  return c;
}
vec3 marble(vec2 uv, vec2 fw, vec3 wp){
  float v = fbm2(wp.xz * 0.5 + wp.y * 0.3);
  float vein = 1.0 - smoothstep(0.0, 0.07, abs(sin(wp.x * 0.6 + wp.z * 0.4 + v * 5.0)));
  vec3 c = vec3(0.80, 0.77, 0.71) * (0.92 + 0.12 * v);
  c = mix(c, vec3(0.56, 0.54, 0.53), vein * 0.32 * (1.0 - smoothstep(0.02, 0.1, max(fw.x, fw.y))));
  vec2 id; float j = aaGrid(uv, vec2(1.8, 0.58), 0.5, 0.01, fw, id);
  c *= 0.94 + 0.08 * hash12(id);
  return mix(c, c * 0.7, j);
}
vec3 wood(vec2 p, vec2 fw){
  float plank = floor(p.y / 0.3);
  float off = hash11(plank) * 4.0;
  float seg = floor((p.x + off) / 4.0);
  vec3 c = mix(vec3(0.36, 0.23, 0.13), vec3(0.52, 0.37, 0.22), hash12(vec2(plank, seg)));
  float fd = 1.0 - smoothstep(0.01, 0.06, max(fw.x, fw.y));
  c *= mix(1.0, 0.85 + 0.3 * vnoise(vec2((p.x + off) * 0.6, p.y * 30.0)), fd);
  float e = min(fract(p.y / 0.3), 1.0 - fract(p.y / 0.3)) * 0.3;
  float gap = (1.0 - smoothstep(0.004, 0.012 + fw.y, e)) * (1.0 - smoothstep(0.01, 0.05, fw.y));
  c = mix(c, vec3(0.06, 0.04, 0.03), gap * 0.8);
  return mix(c, vec3(0.52, 0.46, 0.38), 0.25 * fbm2lo(p * 0.08));
}
vec3 earth(vec2 p){
  vec3 c = mix(vec3(0.30, 0.22, 0.15), vec3(0.46, 0.36, 0.25), fbm2(p * 0.18));
  c *= 0.85 + 0.3 * fbm2lo(p * 1.4);
  return mix(c, vec3(0.15, 0.22, 0.07), smoothstep(0.56, 0.72, fbm2lo(p * 0.07 + 11.0)) * 0.7);
}
vec3 hypo(vec2 uv, vec2 fw, vec3 wp){
  vec3 c = mix(brick(uv, fw, 5.0), travertine(uv * 1.3, fw, 9.0, 0.8) * vec3(0.86, 0.85, 0.76), step(0.5, fract(uv.y / 1.2)));
  return mix(c, c * vec3(0.55, 0.66, 0.45), smoothstep(-3.5, -6.0, wp.y) * 0.7);
}

void main(){
  // ---- ruin clipping: jagged staggered block courses (shared with shadow pass)
  float cut = vBay.x + vBay.y * vLocal.x;
  if (vBay.x < -100.0) cut = mix(-5.4, -0.5, smoothstep(0.25, 0.75, vnoise(vWorld.xz * 0.055 + 3.7)));
  if (cut < 500.0) {
    float ci = floor(vWorld.y / 0.62);
    float bx = uWorldUV > 0.5 ? vWorld.x + vWorld.z * 0.37 : vLocal.x;
    float col = floor(bx / 1.45 + 0.5 * mod(ci, 2.0));
    // column heights follow a smooth profile (neighbours correlated) so the
    // break reads as weathered stepped courses rather than salt-and-pepper
    float cc = cut + (vnoise(vec2(col * 0.38, vBay.z * 7.13 + 1.0)) - 0.5) * 3.2
                   + (hash12(vec2(col, vBay.z * 7.13 + 1.0)) - 0.5) * 0.7;
    float bc = cc + (hash12(vec2(col * 1.7 + vBay.z, ci + 0.5)) - 0.5) * 0.55;
    if (ci * 0.62 + 0.31 > bc) discard;
  }
#ifdef SHADOW_PASS
  gl_FragColor = vec4(1.0);
#else
  vec3 n = normalize(vNormal);
  vec2 tdir = normalize(vec2(-n.z, n.x) + 1e-5);
  float wu = uWorldUV > 0.5 ? dot(vWorld.xz, tdir) : vLocal.x;
  vec2 wallUV = vec2(wu, vWorld.y);
  vec2 fwWall = fwidth(vec2(vLocal.x + vWorld.x * uWorldUV, vWorld.y));
  vec2 fwFlat = fwidth(vWorld.xz);
  bool back = !gl_FrontFacing;
  if (back) n = -n;
  bool isFlat = abs(n.y) > 0.7;
  vec2 uv = isFlat ? vWorld.xz : wallUV;
  vec2 fw = isFlat ? fwFlat : fwWall;
  float part = floor(vPart + 0.5);
  float seed = vBay.z;
  float ao = vAO;
  vec3 alb;
  if (back) { alb = rubble(vWorld); ao *= 0.55; }
  else if (part < 0.5) alb = travertine(uv, fw, seed, 1.0);
  else if (part < 1.5) alb = travertine(uv, fw, seed + 3.0, 0.45) * 1.05;
  else if (part < 2.5) alb = brick(uv, fw, seed);
  else if (part < 3.5) alb = marble(uv, fw, vWorld);
  else if (part < 4.5) alb = wood(vWorld.xz, fwFlat);
  else if (part < 5.5) alb = earth(vWorld.xz);
  else if (part < 6.5) alb = hypo(uv, fw, vWorld);
  else alb = mix(rubble(vWorld) * 1.15, marble(uv, fw, vWorld) * 0.85, smoothstep(0.45, 0.6, fbm2lo(vWorld.xz * 0.3)) * 0.6);
  // recess occlusion inside arch reveals / soffits
  float depthIn = clamp(-vLocal.z / max(uArch.z, 0.01), 0.0, 1.0);
  float ly = vWorld.y - uArch.w;
  bool inArch = uArch.x > 0.0 && abs(vLocal.x) < uArch.x + 0.03 && ly < uArch.y + uArch.x + 0.06 && abs(vLocalN.z) < 0.5 && !back;
  if (inArch) ao *= mix(1.0, 0.5, sin(depthIn * 3.14159));
  if (vWorld.y > -0.5) ao *= mix(0.72, 1.0, smoothstep(0.0, 1.4, vWorld.y));
  else ao *= mix(0.6, 1.0, smoothstep(-6.0, -4.6, vWorld.y));
  float sh = sunShadow(vWorld, n);
  vec3 col = lightSurface(alb, n, sh, ao);
  vec3 V = normalize(cameraPosition - vWorld);
  float fres = pow(1.0 - saturate(dot(n, V)), 5.0);
  col += uSunColor * alb * fres * saturate(dot(n, uSunDir) + 0.3) * 0.32 * (1.0 - uStylize * 0.6) * sh;
  col += alb * uSunColor * 0.07 * saturate(0.5 - n.y * 0.5) * smoothstep(16.0, 0.0, vWorld.y) * saturate(uSunDir.y * 3.0);
  if (uLamp > 0.001 && vBay.w > 0.5 && !back) {
    float glow = inArch ? (0.55 + 0.45 * depthIn) : 0.0;
    float facing = vLocalN.z > 0.5 ? 1.0 : (vLocalN.z < -0.5 ? 0.55 : 0.3);
    float wash = facing * (exp(-max(ly, 0.0) * 0.2) * 0.55 + 0.08);
    col += alb * uLampColor * uLamp * (glow * 2.6 + wash * 1.3);
  }
  col = aerial(col, vWorld);
  gl_FragColor = vec4(col, 1.0);
#endif
}`;

const SIMPLE_VERT = /* glsl */ `
attribute float aS;
varying vec3 vWorld; varying vec3 vNormal; varying float vS;
void main(){
  vec4 wp = modelMatrix * vec4(position, 1.0);
  vWorld = wp.xyz; vNormal = normalize(mat3(modelMatrix) * normal); vS = aS;
  gl_Position = projectionMatrix * viewMatrix * wp;
}`;

const GROUND_FRAG = COMMON + NOISE + ATMOS + LIGHTING + /* glsl */ `
varying vec3 vWorld; varying vec3 vNormal; varying float vS;
float segDist(vec2 p, vec2 a, vec2 b){ vec2 pa = p - a, ba = b - a; float h = clamp(dot(pa, ba) / dot(ba, ba), 0.0, 1.0); return length(pa - ba * h); }
float roads(vec2 p){
  float d = segDist(p, vec2(-70.0, -100.0), vec2(-1500.0, -1750.0));
  d = min(d, segDist(p, vec2(-100.0, 70.0), vec2(-760.0, 1600.0)));
  d = min(d, segDist(p, vec2(120.0, 10.0), vec2(1800.0, 640.0)));
  d = min(d, segDist(p, vec2(60.0, -110.0), vec2(520.0, -1600.0)));
  d = min(d, segDist(p, vec2(-600.0, -1000.0), vec2(900.0, -1200.0)));
  return d;
}
void main(){
  vec3 n = normalize(vNormal);
  vec2 p = vWorld.xz;
  vec2 fw = fwidth(p); float fwm = max(fw.x, fw.y);
  float r = length(p); float d = vS;
  vec3 grass = mix(vec3(0.07, 0.17, 0.035), vec3(0.18, 0.31, 0.065), fbm2(p * 0.02));
  grass = mix(grass, vec3(0.34, 0.31, 0.13), smoothstep(0.58, 0.76, fbm2lo(p * 0.13)) * 0.55);
  grass *= 0.86 + 0.24 * vnoise(p * 0.9) * (1.0 - smoothstep(0.05, 0.3, fwm));
  float cobLine = (1.0 - smoothstep(0.08, 0.3, fwm)) * (1.0 - smoothstep(0.0, 0.012 + fwm, min(abs(fract(p.x / 0.13) - 0.5), abs(fract(p.y / 0.13) - 0.5)) * 0.13 - 0.05));
  vec3 cob = vec3(0.16, 0.15, 0.14) * (0.82 + 0.3 * fbm2lo(p * 0.45)) * (1.0 - cobLine * 0.35);
  vec3 pave = vec3(0.60, 0.54, 0.43) * (0.9 + 0.14 * fbm2lo(p * 0.4));
  vec3 inner = mix(vec3(0.38, 0.32, 0.24), vec3(0.52, 0.46, 0.35), fbm2(p * 0.12));
  float plaza = smoothstep(-80.0, -68.0, d);
  vec3 alb = mix(grass, cob, plaza);
  alb = mix(alb, pave, smoothstep(-10.0, -8.5, d) * (1.0 - smoothstep(-2.0, -0.5, d)));
  alb = mix(alb, inner, smoothstep(-0.3, 0.3, d));
  float rd = roads(p);
  float road = (1.0 - smoothstep(9.0, 10.0 + fwm, rd)) * (1.0 - smoothstep(-74.0, -64.0, d));
  vec3 asphalt = vec3(0.055, 0.055, 0.06) * (0.9 + 0.2 * fbm2lo(p * 0.3));
  asphalt = mix(asphalt, vec3(0.62), (1.0 - smoothstep(0.1, 0.2 + fwm, abs(rd - 8.0))) * (1.0 - smoothstep(0.05, 0.25, fwm)) * 0.6);
  alb = mix(alb, asphalt, road);
  float city = smoothstep(1300.0, 1900.0, r) * (1.0 - smoothstep(4300.0, 5400.0, r));
  vec2 vc = voronoi2(p / 26.0);
  vec3 roof = mix(vec3(0.36, 0.13, 0.07), vec3(0.62, 0.43, 0.27), hash11(vc.y * 91.0));
  roof *= 0.62 + 0.38 * smoothstep(0.08, 0.45, vc.x);
  roof = mix(roof, vec3(0.34, 0.22, 0.15), smoothstep(1.0, 6.0, fwm));
  alb = mix(alb, roof, city * (1.0 - road));
  float far = smoothstep(4400.0, 6200.0, r);
  alb = mix(alb, mix(vec3(0.10, 0.15, 0.07), vec3(0.22, 0.24, 0.14), fbm2lo(p * 0.0012)), far);
  float sh = sunShadow(vWorld, n);
  vec3 col = lightSurface(alb, n, sh, 1.0);
  if (uLamp > 0.001) {
    float pools = (road + plaza * 0.55) * (0.45 + 0.55 * smoothstep(0.3, 0.9, vnoise(p * 0.08)));
    col += alb * uLampColor * uLamp * pools * 1.1;
    float dots = step(0.8, hash11(vc.y * 37.0)) * (1.0 - smoothstep(0.08, 0.2, vc.x));
    float near = 1.0 - smoothstep(1.5, 6.0, fwm);
    col += uLampColor * uLamp * city * mix(0.05, dots * 0.9, near);
  }
  col = aerial(col, vWorld);
  gl_FragColor = vec4(col, 1.0);
}`;

const CITY_VERT = /* glsl */ `
attribute vec4 aB;
varying vec3 vWorld; varying vec3 vNormal; varying vec4 vB; varying float vY;
void main(){
  mat4 m = modelMatrix;
#ifdef USE_INSTANCING
  m = modelMatrix * instanceMatrix;
#endif
  vec4 wp = m * vec4(position, 1.0);
  vWorld = wp.xyz; vNormal = normalize(mat3(m) * normal); vB = aB; vY = position.y * aB.w;
  gl_Position = projectionMatrix * viewMatrix * wp;
}`;

const CITY_FRAG = COMMON + NOISE + ATMOS + LIGHTING + /* glsl */ `
varying vec3 vWorld; varying vec3 vNormal; varying vec4 vB; varying float vY;
void main(){
#ifdef SHADOW_PASS
  gl_FragColor = vec4(1.0);
#else
  vec3 n = normalize(vNormal);
  float h = vB.x;
  vec3 facade = h < 0.3 ? vec3(0.62, 0.36, 0.16) : h < 0.55 ? vec3(0.72, 0.52, 0.30) : h < 0.72 ? vec3(0.55, 0.25, 0.13) : h < 0.9 ? vec3(0.78, 0.68, 0.52) : vec3(0.48, 0.44, 0.38);
  vec3 alb = facade; vec3 emit = vec3(0.0);
  vec2 tdir = normalize(vec2(-n.z, n.x) + 1e-5);
  vec2 cuv = vec2(dot(vWorld.xz, tdir) / 3.2, vY / 3.4);
  vec2 cid = floor(cuv); vec2 f = fract(cuv);
  vec2 cfw = fwidth(cuv);
  float fade = 1.0 - smoothstep(0.12, 0.45, max(cfw.x, cfw.y));
  if (n.y > 0.5) {
    alb = vB.z > 0.5 ? vec3(0.44, 0.16, 0.08) * (0.85 + 0.3 * vnoise(vWorld.xz * 0.4)) : vec3(0.42, 0.40, 0.36);
  } else if (n.y > -0.5) {
    float wx = smoothstep(0.30, 0.34, f.x) * (1.0 - smoothstep(0.66, 0.70, f.x));
    float wy = smoothstep(0.28, 0.32, f.y) * (1.0 - smoothstep(0.82, 0.86, f.y));
    float win = wx * wy * step(4.2, vY) * step(vY, vB.w - 1.0);
    float sh = (step(0.17, f.x) * step(f.x, 0.29) + step(0.71, f.x) * step(f.x, 0.83)) * wy * step(0.45, hash12(cid + vB.y * 3.0)) * step(4.2, vY);
    alb = mix(alb, vec3(0.08, 0.18, 0.11), sh * fade * 0.9);
    alb = mix(alb, mix(alb * 0.72, vec3(0.05, 0.055, 0.065), fade), win * mix(0.35, 1.0, fade));
    alb *= mix(0.62, 1.0, step(4.2, vY));
    alb *= 1.0 - 0.3 * smoothstep(vB.w - 0.9, vB.w - 0.2, vY);
    float lit = step(0.58, hash12(cid + vB.y * 17.0));
    emit = vec3(1.0, 0.64, 0.34) * uNight * 2.2 * mix(0.22 * 0.42, win * lit, fade);
    emit += vec3(1.0, 0.7, 0.4) * uLamp * 0.9 * (1.0 - step(4.2, vY)) * step(0.5, hash12(cid * 0.37 + 3.0)) * mix(0.3, wx, fade);
  }
  float sh = sunShadow(vWorld, n);
  vec3 col = lightSurface(alb, n, sh, mix(0.7, 1.0, smoothstep(0.0, 6.0, vY))) + emit;
  col = aerial(col, vWorld);
  gl_FragColor = vec4(col, 1.0);
#endif
}`;

const PINE_VERT = /* glsl */ `
attribute float aPart; attribute float aAO;
varying vec3 vWorld; varying vec3 vNormal; varying vec3 vLocal; varying float vPart; varying float vAO; varying float vSeed;
uniform float uTime;
void main(){
  mat4 m = modelMatrix;
#ifdef USE_INSTANCING
  m = modelMatrix * instanceMatrix;
#endif
  vec3 ip = vec3(m[3][0], m[3][1], m[3][2]);
  float seed = fract(sin(dot(ip.xz, vec2(12.9898, 78.233))) * 43758.5453);
  vec3 p = position;
  if (aPart > 0.5) {
    float w = sin(uTime * 0.8 + seed * 6.28 + p.x * 0.3) * 0.6 + sin(uTime * 1.9 + seed * 3.0 + p.z * 0.5) * 0.25;
    p.x += w * 0.012 * p.y; p.z += w * 0.008 * p.y;
  }
  vec4 wp = m * vec4(p, 1.0);
  vWorld = wp.xyz; vNormal = normalize(mat3(m) * normal); vLocal = position; vPart = aPart; vAO = aAO; vSeed = seed;
  gl_Position = projectionMatrix * viewMatrix * wp;
}`;

const PINE_FRAG = COMMON + NOISE + ATMOS + LIGHTING + /* glsl */ `
varying vec3 vWorld; varying vec3 vNormal; varying vec3 vLocal; varying float vPart; varying float vAO; varying float vSeed;
void main(){
#ifdef SHADOW_PASS
  gl_FragColor = vec4(1.0);
#else
  vec3 n = normalize(vNormal);
  vec3 alb;
  if (vPart < 0.5) alb = vec3(0.24, 0.13, 0.08) * (0.8 + 0.3 * vnoise(vLocal.xy * vec2(4.0, 1.0)));
  else {
    float clump = fbm3(vLocal * 0.55 + vSeed * 10.0);
    alb = mix(vec3(0.03, 0.075, 0.028), vec3(0.10, 0.17, 0.05), smoothstep(0.3, 0.75, clump));
    alb *= 0.85 + 0.3 * vnoise(vLocal.xz * 2.2 + vSeed);
  }
  float sh = sunShadow(vWorld, n);
  vec3 col = lightSurface(alb, n, sh, vAO);
  vec3 V = normalize(cameraPosition - vWorld);
  float back = pow(saturate(dot(-V, uSunDir)), 3.0);
  col += uSunColor * vec3(0.30, 0.42, 0.10) * back * (1.0 - saturate(dot(n, V))) * 0.45 * vPart;
  col += uSunColor * alb * pow(1.0 - saturate(dot(n, V)), 4.0) * saturate(dot(n, uSunDir) + 0.4) * 0.5 * vPart * (1.0 - uStylize * 0.5);
  col = aerial(col, vWorld);
  gl_FragColor = vec4(col, 1.0);
#endif
}`;

// ---------------------------------------------------------------- ellipse
function makeEllipse() {
  const P = (t, d) => {
    const c = Math.cos(t), s = Math.sin(t);
    let nx = B * c, nz = A * s; const l = Math.hypot(nx, nz); nx /= l; nz /= l;
    return { x: A * c - nx * d, z: B * s - nz * d, nx, nz };
  };
  const NS = 8192; const t0 = Math.PI / 2; const cum = new Float64Array(NS + 1);
  let prev = P(t0, 0);
  for (let i = 1; i <= NS; i++) {
    const p = P(t0 + (i / NS) * Math.PI * 2, 0);
    cum[i] = cum[i - 1] + Math.hypot(p.x - prev.x, p.z - prev.z); prev = p;
  }
  const total = cum[NS];
  const tAt = (s) => {
    s = ((s % total) + total) % total;
    let lo = 0, hi = NS;
    while (hi - lo > 1) { const m = (lo + hi) >> 1; if (cum[m] <= s) lo = m; else hi = m; }
    const f = (s - cum[lo]) / Math.max(cum[hi] - cum[lo], 1e-9);
    return t0 + ((lo + f) / NS) * Math.PI * 2;
  };
  const T = [];
  for (let k = 0; k <= NB; k++) T.push(tAt(((k - 0.5) * total) / NB));
  return { P, T, total };
}

// ---------------------------------------------------------------- protos
function entab(THREE, Wx, y0, archH, friezeH, cornH, parts) {
  parts.push(boxPart(THREE, Wx + 0.06, archH, 0.75, 0, y0 + archH / 2, 0.1, 1, 0.8));
  parts.push(boxPart(THREE, Wx, friezeH, 0.6, 0, y0 + archH + friezeH / 2, 0.04, 1));
  const c0 = y0 + archH + friezeH;
  parts.push(boxPart(THREE, Wx + 0.1, cornH * 0.3, 0.9, 0, c0 + cornH * 0.15, 0.2, 1, 0.85));
  parts.push(boxPart(THREE, Wx + 0.16, cornH * 0.7, 1.15, 0, c0 + cornH * 0.65, 0.32, 1));
}
function archDress(THREE, W, aw, sp, parts, proud = 0.14) {
  const pw = (W - aw) / 2 + 0.13;
  parts.push(boxPart(THREE, pw, 0.32, proud, aw / 2 + pw / 2, sp, proud / 2, 1));
  parts.push(boxPart(THREE, pw, 0.32, proud, -(aw / 2 + pw / 2), sp, proud / 2, 1));
  parts.push({ geo: archBand(THREE, aw / 2, aw / 2 + 0.34, proud, 18), matrix: xform(THREE, { y: sp }), part: 1 });
  parts.push(boxPart(THREE, 0.48, 0.72, proud + 0.06, 0, sp + aw / 2 + 0.2, (proud + 0.06) / 2, 1));
}
function protoR0S1(THREE, W) {
  const T = 2.4, H = 10.5, aw = 4.2, sp = 4.9, Wx = W + 0.26, hx = W / 2;
  const parts = [{ geo: extrudeWall(THREE, arcadeShape(THREE, Wx, H, { w: aw, spring: sp }), T, 18), part: 0 }];
  parts.push({ geo: halfColumn(THREE, 0.46, 7.6, 18), matrix: xform(THREE, { x: hx, y: 1.0 + 3.8 }), part: 1 });
  parts.push(boxPart(THREE, 1.2, 1.0, 0.78, hx, 0.5, 0.2, 1, 0.8));
  parts.push(boxPart(THREE, 1.12, 0.22, 0.66, hx, 8.71, 0.2, 1));
  parts.push(boxPart(THREE, 1.22, 0.26, 0.72, hx, 8.95, 0.22, 1));
  archDress(THREE, W, aw, sp, parts);
  entab(THREE, Wx, 9.08, 0.6, 0.48, 0.94, parts);
  return { geo: mergeParts(THREE, parts), arch: [aw / 2, sp, T], H };
}
function protoR0Upper(THREE, W, { H, sp, colH, capH, archH, friezeH, cornH }) {
  const T = 2.4, aw = 4.2, Wx = W + 0.26, hx = W / 2, base = 1.15;
  const parts = [{ geo: extrudeWall(THREE, arcadeShape(THREE, Wx, H, null, [{ w: aw, y0: base, spring: sp }]), T, 18), part: 0 }];
  parts.push(boxPart(THREE, Wx, base, 0.55, 0, base / 2, 0.12, 1, 0.9));
  parts.push(boxPart(THREE, Wx + 0.04, 0.16, 0.72, 0, base + 0.02, 0.2, 1));
  parts.push(boxPart(THREE, 1.18, base, 0.82, hx, base / 2, 0.32, 1, 0.9));
  parts.push(boxPart(THREE, 1.05, 0.25, 0.72, hx, base + 0.125, 0.25, 1));
  parts.push({ geo: halfColumn(THREE, 0.42, colH, 18), matrix: xform(THREE, { x: hx, y: base + 0.25 + colH / 2 }), part: 1 });
  const c0 = base + 0.25 + colH;
  parts.push(boxPart(THREE, 1.0, capH * 0.7, 0.62, hx, c0 + capH * 0.35, 0.22, 1));
  parts.push(boxPart(THREE, 1.2, capH * 0.3, 0.72, hx, c0 + capH * 0.85, 0.24, 1));
  archDress(THREE, W, aw, sp, parts);
  entab(THREE, Wx, c0 + capH, archH, friezeH, cornH, parts);
  return { geo: mergeParts(THREE, parts), arch: [aw / 2, sp, T], H };
}
function protoAttic(THREE, W, windowed) {
  const T = 2.4, H = 14.6, Wx = W + 0.26, hx = W / 2;
  const holes = windowed ? [{ rect: true, w: 1.5, y0: 4.6, y1: 7.0 }] : [];
  const parts = [{ geo: extrudeWall(THREE, arcadeShape(THREE, Wx, H, null, holes), T, 4), part: 0 }];
  parts.push(boxPart(THREE, Wx, 1.3, 0.48, 0, 0.65, 0.1, 1, 0.9));
  parts.push(boxPart(THREE, 0.95, 11.1, 0.3, hx, 1.3 + 5.55, 0.15, 1));
  parts.push(boxPart(THREE, 1.15, 0.4, 0.42, hx, 1.5, 0.2, 1));
  parts.push(boxPart(THREE, 1.15, 0.6, 0.44, hx, 12.7, 0.2, 1));
  if (windowed) parts.push(boxPart(THREE, 2.0, 0.22, 0.3, 0, 4.5, 0.12, 1));
  for (const cx of [-W * 0.3, 0, W * 0.3]) parts.push(boxPart(THREE, 0.42, 0.55, 0.55, cx, 10.9, 0.27, 1, 0.85));
  parts.push(boxPart(THREE, Wx, 0.5, 0.6, 0, 13.25, 0.06, 1));
  parts.push(boxPart(THREE, Wx + 0.14, 1.1, 1.12, 0, 14.05, 0.3, 1));
  return { geo: mergeParts(THREE, parts), arch: [0, 0, T], H };
}
function protoRing(THREE, W, { T, H, ground, holes = [], part = 0, pilaster = false, band = 0, string = null, aw = 0, sp = 0 }) {
  const Wx = W + 0.2;
  const parts = [{ geo: extrudeWall(THREE, arcadeShape(THREE, Wx, H, ground, holes), T, 14), part }];
  if (pilaster) parts.push(boxPart(THREE, 0.75, H - band - 0.6, 0.2, W / 2, 0.6 + (H - band - 0.6) / 2, 0.1, part === 2 ? 1 : 1));
  if (band > 0) parts.push(boxPart(THREE, Wx + 0.06, band, 0.5, 0, H - band / 2, 0.1, 1, 0.9));
  if (string) parts.push(boxPart(THREE, Wx + 0.04, 0.35, 0.3, 0, string, 0.08, 1));
  if (ground && aw) archDress(THREE, W, ground.w, ground.spring, parts, 0.1);
  return { geo: mergeParts(THREE, parts), arch: ground ? [ground.w / 2, ground.spring, T] : (holes[0] && !holes[0].rect ? [holes[0].w / 2, holes[0].spring, T] : [0, 0, T]), H };
}
function radialShape(THREE, Lr) {
  const s = new THREE.Shape();
  const g = { cx: 9.2, w: 3.0, spring: 4.0 }; const a = g.w / 2;
  s.moveTo(0, 0); s.lineTo(g.cx - a, 0); s.lineTo(g.cx - a, g.spring);
  s.absarc(g.cx, g.spring, a, Math.PI, 0, true);
  s.lineTo(g.cx + a, 0); s.lineTo(Lr, 0); s.lineTo(Lr, 4.0); s.lineTo(0, 30); s.lineTo(0, 0);
  for (const u of [{ cx: 18.7, w: 2.4, y0: 0.35, sp: 3.2 }, { cx: 28.6, w: 1.8, y0: 0.35, sp: 2.3 }, { cx: 9.2, w: 2.4, y0: 11.0, sp: 12.8 }, { cx: 18.7, w: 2.0, y0: 8.6, sp: 10.2 }, { cx: 3.6, w: 1.6, y0: 16.5, sp: 18.0 }]) {
    const h = new THREE.Path(); const b = u.w / 2;
    h.moveTo(u.cx - b, u.y0); h.lineTo(u.cx + b, u.y0); h.lineTo(u.cx + b, u.sp);
    h.absarc(u.cx, u.sp, b, 0, Math.PI, false); h.lineTo(u.cx - b, u.y0);
    s.holes.push(h);
  }
  return s;
}

// ---------------------------------------------------------------- builder
// opts.lifts: [{ id, x, z, heading, levels, top, mullions, cascade: { center, radius } }]
// builds one hidden elevator per viewpoint candidate; setLift(id) swaps them.
export function createColosseum(THREE, engine, shared, { lifts = null } = {}) {
  const scene = new THREE.Scene();
  scene.name = 'colosseum';
  const E = makeEllipse();
  const { P, T } = E;
  const noise = createNoise2D(1771);
  const rng = mulberry32(80);
  const n1 = (x, z, f = 0.03) => clamp(fbm(noise, x * f, z * f, 3) * 1.5, -1, 1);
  const masonryMats = [];

  function masonryMaterial(arch, y0, worldUV = 0, bayDefault = [INTACT, 0, 0.37, 0]) {
    const uniforms = {
      ...shared,
      uArch: { value: new THREE.Vector4(arch[0], arch[1], arch[2], y0) },
      uBayDefault: { value: new THREE.Vector4(...bayDefault) },
      uWorldUV: { value: worldUV },
    };
    const m = makeWorldMaterial(THREE, { uniforms, vertexShader: MASONRY_VERT, fragmentShader: MASONRY_FRAG, side: THREE.DoubleSide });
    masonryMats.push(m);
    return m;
  }
  function addMesh(mesh, depthMat) {
    attachDepth(mesh, depthMat);
    mesh.frustumCulled = false;
    scene.add(mesh);
    return mesh;
  }

  // ---- ruin profiles (world clip height at a bay boundary)
  const zOut = (k) => P(T[k], 0).z;
  const ptAt = (k, d) => P(T[k], d);
  const slotBay = (k) => k === 79 || k === 0 || k === 1;
  const clipFns = {
    R0: (k) => { const z = zOut(k); if (z < 6) return INTACT; const p = ptAt(k, 0); return 0.5 + 1.6 * (0.5 + 0.5 * n1(p.x, p.z, 0.2)); },
    R1: (k) => { const z = zOut(k); if (z < 14) return INTACT; const p = ptAt(k, 6.9); return 22.3 + 2.6 * n1(p.x, p.z, 0.05); },
    R2: (k) => { const p = ptAt(k, 12.5); const v = 26 + 4.6 * n1(p.x + 50, p.z, 0.04); return v > 30 ? INTACT : v; },
    R3: (k) => { const p = ptAt(k, 19); return 20.2 + 5.5 * n1(p.x - 80, p.z + 20, 0.05); },
    R4: (k) => { const p = ptAt(k, 28); return 14.2 + 5.0 * n1(p.x + 10, p.z - 70, 0.06); },
    R5: (k) => { const p = ptAt(k, 38); return 9.0 + 3.2 * n1(p.x + 33, p.z + 9, 0.07); },
    RAD: (k) => { if (k === 79 || k === 2) return INTACT; const p = ptAt(k, 25); return 21 + 9.5 * n1(p.x - 7, p.z + 41, 0.045); },
  };

  // ---- ring instancing
  const _x = new THREE.Vector3(); const _y = new THREE.Vector3(0, 1, 0); const _z = new THREE.Vector3(); const _s = new THREE.Vector3();
  function bayMatrix(k, d, y0, W) {
    const p0 = P(T[k], d), p1 = P(T[k + 1], d);
    const cx = p1.x - p0.x, cz = p1.z - p0.z; const L = Math.hypot(cx, cz);
    _x.set(-cx / L, 0, -cz / L); _z.set(cz / L, 0, -cx / L);
    const m = new THREE.Matrix4().makeBasis(_x, _y, _z);
    m.scale(_s.set(L / W, 1, 1));
    m.setPosition((p0.x + p1.x) / 2, y0, (p0.z + p1.z) / 2);
    return m;
  }
  function ringWidth(d) { return (E.total - 2 * Math.PI * d) / NB; }
  function instanceRing({ proto, d, y0, W, clip, skip, lamp = 0, filter }) {
    const mats = []; const bays = [];
    for (let k = 0; k < NB; k++) {
      if (skip && skip(k)) continue;
      if (filter && !filter(k)) continue;
      let c0 = clip ? clip(k) : INTACT; let c1 = clip ? clip((k + 1) % NB) : INTACT;
      const top = y0 + proto.H;
      if (c0 >= INTACT && c1 >= INTACT) { bays.push(INTACT, 0); } else {
        if (c0 >= INTACT) c0 = top + 4; if (c1 >= INTACT) c1 = top + 4;
        if (Math.max(c0, c1) < y0 + 0.3) continue;
        if (Math.min(c0, c1) > top + 2) bays.push(INTACT, 0);
        else bays.push((c0 + c1) / 2, (c0 - c1) / W);
      }
      bays.push(rng() * 40, lamp);
      mats.push(bayMatrix(k, d, y0, W));
    }
    if (!mats.length) return null;
    const geo = proto.geo.clone();
    geo.setAttribute('aBay', new THREE.InstancedBufferAttribute(new Float32Array(bays), 4));
    const { mat, depthMat } = masonryMaterial(proto.arch, y0);
    const mesh = new THREE.InstancedMesh(geo, mat, mats.length);
    mats.forEach((m, i) => mesh.setMatrixAt(i, m));
    mesh.instanceMatrix.needsUpdate = true;
    return addMesh(mesh, depthMat);
  }

  // Outer ring R0 (4 storeys)
  const W0 = ringWidth(0);
  const s1 = protoR0S1(THREE, W0);
  const s2 = protoR0Upper(THREE, W0, { H: 11.8, sp: 5.3, colH: 7.0, capH: 0.4, archH: 0.6, friezeH: 1.4, cornH: 1.0 });
  const s3 = protoR0Upper(THREE, W0, { H: 11.6, sp: 5.2, colH: 6.7, capH: 0.8, archH: 0.55, friezeH: 1.2, cornH: 0.95 });
  const atA = protoAttic(THREE, W0, true); const atB = protoAttic(THREE, W0, false);
  instanceRing({ proto: s1, d: 0, y0: 0, W: W0, clip: clipFns.R0, lamp: 1 });
  instanceRing({ proto: s2, d: 0, y0: 10.5, W: W0, clip: clipFns.R0, lamp: 1 });
  instanceRing({ proto: s3, d: 0, y0: 22.3, W: W0, clip: clipFns.R0, lamp: 1 });
  instanceRing({ proto: atA, d: 0, y0: 33.9, W: W0, clip: clipFns.R0, filter: (k) => k % 2 === 0 });
  instanceRing({ proto: atB, d: 0, y0: 33.9, W: W0, clip: clipFns.R0, filter: (k) => k % 2 === 1 });

  // R1, R2: inner travertine arcades
  const W1 = ringWidth(6.9);
  instanceRing({ proto: protoRing(THREE, W1, { T: 2.0, H: 10.5, ground: { w: 3.9, spring: 4.6 }, pilaster: true, band: 1.3, aw: 1 }), d: 6.9, y0: 0, W: W1, clip: clipFns.R1, lamp: 1 });
  instanceRing({ proto: protoRing(THREE, W1, { T: 2.0, H: 11.8, holes: [{ w: 3.8, y0: 0.9, spring: 5.2 }], pilaster: true, band: 1.2 }), d: 6.9, y0: 10.5, W: W1, clip: clipFns.R1, lamp: 1 });
  instanceRing({ proto: protoRing(THREE, W1, { T: 2.0, H: 11.6, holes: [{ w: 3.6, y0: 0.9, spring: 5.0 }], pilaster: true, band: 1.1 }), d: 6.9, y0: 22.3, W: W1, clip: clipFns.R1 });
  const W2 = ringWidth(12.5);
  instanceRing({ proto: protoRing(THREE, W2, { T: 1.8, H: 10.5, ground: { w: 3.4, spring: 4.2 }, band: 0.6 }), d: 12.5, y0: 0, W: W2, clip: clipFns.R2 });
  instanceRing({ proto: protoRing(THREE, W2, { T: 1.8, H: 11.8, holes: [{ w: 3.2, y0: 0.4, spring: 5.0 }], band: 0.6 }), d: 12.5, y0: 10.5, W: W2, clip: clipFns.R2 });
  instanceRing({ proto: protoRing(THREE, W2, { T: 1.8, H: 7.7, holes: [{ w: 2.6, y0: 0.5, spring: 3.8 }], band: 0.5 }), d: 12.5, y0: 22.3, W: W2, clip: clipFns.R2 });
  // R3-R5: brick-faced radial-cavea rings (open slot for the elevator)
  const W3 = ringWidth(19), W4 = ringWidth(28), W5 = ringWidth(38);
  instanceRing({ proto: protoRing(THREE, W3, { T: 1.6, H: 25.5, ground: { w: 3.0, spring: 4.0 }, holes: [{ w: 2.4, y0: 10.5, spring: 13 }, { w: 1.5, y0: 18.5, spring: 20.3 }], part: 2, string: 9.9 }), d: 19, y0: 0, W: W3, clip: clipFns.R3, skip: slotBay });
  instanceRing({ proto: protoRing(THREE, W4, { T: 1.3, H: 19, ground: { w: 2.8, spring: 3.6 }, holes: [{ w: 2.2, y0: 9.6, spring: 11.6 }], part: 2, string: 9.0 }), d: 28, y0: 0, W: W4, clip: clipFns.R4, skip: slotBay });
  instanceRing({ proto: protoRing(THREE, W5, { T: 1.1, H: 12, ground: { w: 2.4, spring: 3.0 }, holes: [{ w: 1.6, y0: 7.0, spring: 8.6 }], part: 2 }), d: 38, y0: 0, W: W5, clip: clipFns.R5, skip: slotBay });
  // Podium (arena wall) with marble cap + veneer, and a buried hypogeum ring.
  const WP = ringWidth(49.5);
  {
    const Wx = WP + 0.12, Tp = 1.0;
    const parts = [{ geo: extrudeWall(THREE, arcadeShape(THREE, Wx, 10, null, [{ rect: true, w: 1.1, y0: 0.3, y1: 2.5 }]), Tp, 2), part: 2 }];
    parts.push(boxPart(THREE, Wx + 0.04, 0.32, 1.5, 0, 10.16, -0.45, 3));
    parts.push(boxPart(THREE, Wx + 0.02, 4.1, 0.08, 0, 7.95, -Tp - 0.04, 3));
    instanceRing({ proto: { geo: mergeParts(THREE, parts), arch: [0, 0, Tp], H: 10 }, d: 49.5, y0: -6, W: WP });
  }
  {
    const WH = ringWidth(53.5);
    const geo = mergeParts(THREE, [{ geo: extrudeWall(THREE, arcadeShape(THREE, WH + 0.12, 5.4, null, [{ w: 1.3, y0: 0.3, spring: 1.8 }]), 0.9, 8), part: 6 }]);
    const mesh = instanceRing({ proto: { geo, arch: [0, 0, 0.9], H: 5.4 }, d: 53.5, y0: -6, W: WH });
    if (mesh) { const a = mesh.geometry.attributes.aBay; for (let i = 0; i < a.count; i++) a.setX(i, -999); a.needsUpdate = true; }
  }

  // Radial walls with raked tops + corridor arches.
  {
    const Lr = 49.5 - 14.3, Tr = 1.2;
    const g = extrudeWall(THREE, radialShape(THREE, Lr), Tr, 12);
    const geo = mergeParts(THREE, [{ geo: g, part: 2 }]);
    const mats = []; const bays = [];
    for (let k = 0; k < NB; k++) {
      if (k === 0 || k === 1) continue;
      const p = P(T[k], 14.3);
      _x.set(-p.nx, 0, -p.nz); _z.set(p.nz, 0, -p.nx);
      const m = new THREE.Matrix4().makeBasis(_x, _y, _z);
      m.setPosition(p.x + _z.x * Tr / 2, 0, p.z + _z.z * Tr / 2);
      const c = clipFns.RAD(k);
      bays.push(c, c >= INTACT ? 0 : -0.25, rng() * 40, 0);
      mats.push(m);
    }
    geo.setAttribute('aBay', new THREE.InstancedBufferAttribute(new Float32Array(bays), 4));
    const { mat, depthMat } = masonryMaterial([0, 0, Tr], 0);
    const mesh = new THREE.InstancedMesh(geo, mat, mats.length);
    mats.forEach((m, i) => mesh.setMatrixAt(i, m));
    addMesh(mesh, depthMat);
  }

  // Terminal brick buttresses where the outer ring breaks off.
  {
    const parts = [];
    for (let k = 0; k < NB; k++) {
      const a = clipFns.R0(k) >= INTACT, b = clipFns.R0((k + 1) % NB) >= INTACT;
      if (a === b) continue;
      const kk = a ? k : (k + 1) % NB;               // last intact boundary
      const dir = a ? 1 : -1;                         // towards the ruined side in bay-index space
      const p = P(T[kk], 0); const q = P(T[(kk + dir + NB) % NB], 0);
      const tx = q.x - p.x, tz = q.z - p.z; const tl = Math.hypot(tx, tz);
      const xa = new THREE.Vector3(tx / tl, 0, tz / tl); const ya = new THREE.Vector3(0, 1, 0);
      const za = new THREE.Vector3().crossVectors(xa, ya);
      const inward = new THREE.Vector3(-p.nx, 0, -p.nz);
      const s = new THREE.Shape(); s.moveTo(0, 0); s.lineTo(11.5, 0); s.lineTo(9.5, 6); s.lineTo(4.5, 26); s.lineTo(1.2, 46); s.lineTo(0, 47.5); s.lineTo(0, 0);
      const g = new THREE.ExtrudeGeometry(s, { depth: 9.4, bevelEnabled: false, curveSegments: 2 });
      if (za.dot(inward) < 0) g.translate(0, 0, -9.4);
      const m = new THREE.Matrix4().makeBasis(xa, ya, za); m.setPosition(p.x - xa.x * 0.6, 0, p.z - xa.z * 0.6);
      parts.push({ geo: g, matrix: m, part: 2, ao: 0.95 });
    }
    if (parts.length) { const { mat, depthMat } = masonryMaterial([0, 0, 0], 0, 1); addMesh(new THREE.Mesh(mergeParts(THREE, parts), mat), depthMat); }
  }

  // Gallery floors between R0 and R2 where the walls survive.
  {
    const pos = []; const nor = [];
    const quad = (a, b, c, d, ny) => { for (const v of (ny > 0 ? [a, b, c, a, c, d] : [a, c, b, a, d, c])) { pos.push(v[0], v[1], v[2]); nor.push(0, ny, 0); } };
    for (const y of [10.5, 22.3]) {
      for (let k = 0; k < NB; k++) {
        const r0a = clipFns.R0(k), r0b = clipFns.R0((k + 1) % NB), r1a = clipFns.R1(k), r1b = clipFns.R1((k + 1) % NB);
        if (Math.min(r0a, r0b, r1a, r1b) < y + 1.5) continue;
        const a0 = P(T[k], 2.3), a1 = P(T[k + 1], 2.3), b0 = P(T[k], 12.6), b1 = P(T[k + 1], 12.6);
        const v = (p, yy) => [p.x, yy, p.z];
        quad(v(a0, y), v(b0, y), v(b1, y), v(a1, y), 1);
        quad(v(a0, y - 0.55), v(b0, y - 0.55), v(b1, y - 0.55), v(a1, y - 0.55), -1);
      }
    }
    const g = new THREE.BufferGeometry();
    g.setAttribute('position', new THREE.Float32BufferAttribute(pos, 3));
    g.setAttribute('normal', new THREE.Float32BufferAttribute(nor, 3));
    const geo = mergeParts(THREE, [{ geo: g, part: 0, ao: 0.9 }]);
    const { mat, depthMat } = masonryMaterial([0, 0, 0], 0, 1);
    addMesh(new THREE.Mesh(geo, mat), depthMat);
  }

  // Seating sweeps over the cavea rake: restored marble sector + ruined sector.
  {
    const pos = []; const nor = []; const partA = [];
    const pushTri = (a, b, c, n, part) => { for (const v of [a, b, c]) { pos.push(v[0], v[1], v[2]); nor.push(n[0], n[1], n[2]); partA.push(part); } };
    const sectors = [{ t0: 3.7, t1: 4.2, part: 3, ruined: false }, { t0: 4.6, t1: 5.6, part: 7, ruined: true }];
    for (const sc of sectors) {
      const segs = Math.round((sc.t1 - sc.t0) * 52);
      for (let i = 0; i < segs; i++) {
        const ta = sc.t0 + ((sc.t1 - sc.t0) * i) / segs, tb = sc.t0 + ((sc.t1 - sc.t0) * (i + 1)) / segs;
        const pm = P((ta + tb) / 2, 30);
        const lim = sc.ruined ? 6 + Math.floor(40 * (0.5 + 0.5 * n1(pm.x, pm.z, 0.06))) : 44;
        for (let j = 0; j < 44; j++) {
          if (j > lim) break;
          if (sc.ruined && noise(pm.x * 0.3 + j * 0.7, pm.z * 0.3) > 0.55) continue;
          const dF = 49.5 - 0.8 * j, dB = dF - 0.8;
          const yT = 4.6 + 0.58 * j, yB = yT - 0.58;
          const fa = P(ta, dF), fb = P(tb, dF), ba = P(ta, dB), bb = P(tb, dB);
          pushTri([fa.x, yT, fa.z], [bb.x, yT, bb.z], [fb.x, yT, fb.z], [0, 1, 0], sc.part);
          pushTri([fa.x, yT, fa.z], [ba.x, yT, ba.z], [bb.x, yT, bb.z], [0, 1, 0], sc.part);
          const nx = -(fa.nx + fb.nx) / 2, nz = -(fa.nz + fb.nz) / 2;
          pushTri([fa.x, yB, fa.z], [fb.x, yB, fb.z], [fb.x, yT, fb.z], [nx, 0, nz], sc.part);
          pushTri([fa.x, yB, fa.z], [fb.x, yT, fb.z], [fa.x, yT, fa.z], [nx, 0, nz], sc.part);
        }
      }
    }
    const g = new THREE.BufferGeometry();
    g.setAttribute('position', new THREE.Float32BufferAttribute(pos, 3));
    g.setAttribute('normal', new THREE.Float32BufferAttribute(nor, 3));
    g.setAttribute('aPart', new THREE.Float32BufferAttribute(partA, 1));
    g.setAttribute('aAO', new THREE.Float32BufferAttribute(new Array(partA.length).fill(1), 1));
    const { mat, depthMat } = masonryMaterial([0, 0, 0], 0, 1);
    addMesh(new THREE.Mesh(g, mat), depthMat);
  }

  // Arena: pit floor, plank deck over the east half, timber edge, hypogeum.
  {
    const ring = []; for (let i = 0; i < 256; i++) { const p = P((i / 256) * Math.PI * 2, 50.4); ring.push([p.x, p.z]); }
    const clipX = (pts, x0) => {
      const out = [];
      for (let i = 0; i < pts.length; i++) {
        const a = pts[i], b = pts[(i + 1) % pts.length]; const ia = a[0] >= x0, ib = b[0] >= x0;
        if (ia) out.push(a);
        if (ia !== ib) { const f = (x0 - a[0]) / (b[0] - a[0]); out.push([x0, a[1] + (b[1] - a[1]) * f]); }
      }
      return out;
    };
    const shapeGeo = (pts, y) => {
      const s = new THREE.Shape(pts.map(([x, z]) => new THREE.Vector2(x, -z)));
      const g = new THREE.ShapeGeometry(s, 1); g.rotateX(-Math.PI / 2); g.translate(0, y, 0); return g;
    };
    const parts = [{ geo: shapeGeo(ring, -6), part: 5 }, { geo: shapeGeo(clipX(ring, 3.5), 0), part: 4 }];
    const zMax = 27.3;
    parts.push(boxPart(THREE, 0.35, 0.5, zMax * 2, 3.68, -0.25, 0, 4, 0.8));
    for (let z = -24; z <= 24; z += 3) parts.push(boxPart(THREE, 0.3, 5.75, 0.3, 3.8, -3.1, z, 4, 0.7));
    for (let z = -21; z <= 21; z += 3) {
      if (Math.abs(z) < 2) continue;
      const xm = 39.0 * Math.sqrt(Math.max(0, 1 - (z / 23.6) ** 2)); if (xm < 4) continue;
      const L = xm * 2; const holes = [];
      for (let x = -L / 2 + 2.2; x < L / 2 - 1.8; x += 3.2) holes.push({ w: 1.5, y0: 0.3, spring: 1.9, cx: x });
      parts.push({ geo: extrudeWall(THREE, arcadeShape(THREE, L, 5.4, null, holes), 0.8, 6), matrix: xform(THREE, { y: -6, z: z + 0.4 }), part: 6 });
    }
    // Deck / pit stay intact; hypogeum walls get world-noise ruin clipping.
    const nDeck = 3 + 17;
    const hyp = masonryMaterial([0, 0, 0], 0, 1, [-999, 0, 0.21, 0]);
    const intact = masonryMaterial([0, 0, 0], 0, 1);
    addMesh(new THREE.Mesh(mergeParts(THREE, parts.slice(0, nDeck)), intact.mat), intact.depthMat);
    addMesh(new THREE.Mesh(mergeParts(THREE, parts.slice(nDeck)), hyp.mat), hyp.depthMat);
  }

  // ---- ground: polar sweep in ellipse-offset coordinates out to the horizon.
  function groundHeight(x, z) {
    const r = Math.hypot(x, z);
    if (r < 150) return 0;
    let h = 28 * Math.exp(-(((x + 300) ** 2 + (z - 280) ** 2) / (2 * 170 ** 2)));
    h += 22 * Math.exp(-(((x - 320) ** 2 + (z - 330) ** 2) / (2 * 190 ** 2)));
    h += 18 * Math.exp(-(((x - 260) ** 2 + (z + 330) ** 2) / (2 * 170 ** 2)));
    h += fbm(noise, x * 0.0012, z * 0.0012, 4) * 30 * smoothstep(400, 1800, r);
    h += ridged(noise, x * 0.00026 + 3.1, z * 0.00026 - 1.7, 6) * 430 * smoothstep(4300, 7200, r);
    return h * smoothstep(150, 270, r);
  }
  {
    const ds = [49.5, 44, 38, 30, 22, 14, 7, 2, 0, -3, -8, -9.5, -16, -28, -45, -66, -82, -110, -150, -210, -290, -400, -560, -780, -1080, -1500, -2100, -2900, -3800, -4700, -5600, -6600, -7600, -8600];
    const NT = 400; const rows = ds.length;
    const pos = new Float32Array(rows * (NT + 1) * 3); const aS = new Float32Array(rows * (NT + 1));
    for (let i = 0; i < rows; i++) {
      for (let j = 0; j <= NT; j++) {
        const p = P((j / NT) * Math.PI * 2, ds[i]); const o = i * (NT + 1) + j;
        pos[o * 3] = p.x; pos[o * 3 + 1] = groundHeight(p.x, p.z); pos[o * 3 + 2] = p.z; aS[o] = ds[i];
      }
    }
    const idx = [];
    for (let i = 0; i < rows - 1; i++) for (let j = 0; j < NT; j++) {
      const a = i * (NT + 1) + j, b = a + 1, c = a + NT + 1, d = c + 1;
      idx.push(a, c, b, b, c, d);
    }
    const g = new THREE.BufferGeometry();
    g.setAttribute('position', new THREE.BufferAttribute(pos, 3));
    g.setAttribute('aS', new THREE.BufferAttribute(aS, 1));
    g.setIndex(idx); g.computeVertexNormals();
    // Fix winding so normals face up.
    if (g.attributes.normal.getY(NT + 5) < 0) { const ix = g.index.array; for (let i = 0; i < ix.length; i += 3) { const t = ix[i + 1]; ix[i + 1] = ix[i + 2]; ix[i + 2] = t; } g.computeVertexNormals(); }
    const { mat } = makeWorldMaterial(THREE, { uniforms: shared, vertexShader: SIMPLE_VERT, fragmentShader: GROUND_FRAG, castShadow: false });
    const mesh = new THREE.Mesh(g, mat); mesh.frustumCulled = false; scene.add(mesh);
  }

  // ---- city blocks (Roman ochres, terracotta roofs, shutters, lit windows)
  // first three entries also seed the pine parks; the rest only clear the city
  // (Forum valley NW, Via di San Gregorio avenue SSE of the Arch)
  const parks = [[-300, 280, 230], [320, 330, 210], [260, -330, 190], [0, 0, 250], [-360, -130, 190], [-10, 360, 120], [70, 470, 110]];
  const roadSegs = [[-70, -100, -1500, -1750], [-100, 70, -760, 1600], [120, 10, 1800, 640], [60, -110, 520, -1600], [-600, -1000, 900, -1200]];
  const segD = (x, z, s) => { const [ax, az, bx, bz] = s; const px = x - ax, pz = z - az, vx = bx - ax, vz = bz - az; const h = clamp((px * vx + pz * vz) / (vx * vx + vz * vz), 0, 1); return Math.hypot(px - vx * h, pz - vz * h); };
  const nearRoad = (x, z, w) => roadSegs.some((s) => segD(x, z, s) < w);
  {
    const box = new THREE.BoxGeometry(1, 1, 1); box.translate(0, 0.5, 0);
    const mats = []; const aB = [];
    let tries = 0;
    while (mats.length < 1500 && tries++ < 20000) {
      const a = rng() * Math.PI * 2; const r = 270 + Math.pow(rng(), 0.8) * 1500;
      const x = Math.cos(a) * r, z = Math.sin(a) * r;
      if (parks.some(([px, pz, pr]) => Math.hypot(x - px, z - pz) < pr)) continue;
      if (nearRoad(x, z, 22)) continue;
      const w = 14 + rng() * 22, dpt = 12 + rng() * 20; const h = 11 + rng() * 15 + (rng() < 0.08 ? 10 : 0);
      const rot = Math.floor(noise(x * 0.002, z * 0.002) * 3) * 0.35 + 0.2;
      const base = groundHeight(x, z) - 1.5;
      const m = new THREE.Matrix4().compose(new THREE.Vector3(x, base, z), new THREE.Quaternion().setFromAxisAngle(_y, rot), new THREE.Vector3(w, h + 1.5, dpt));
      mats.push(m); aB.push(rng(), rng(), rng() < 0.75 ? 1 : 0, h + 1.5);
    }
    box.setAttribute('aB', new THREE.InstancedBufferAttribute(new Float32Array(aB), 4));
    const { mat, depthMat } = makeWorldMaterial(THREE, { uniforms: shared, vertexShader: CITY_VERT, fragmentShader: CITY_FRAG });
    const mesh = new THREE.InstancedMesh(box, mat, mats.length);
    mats.forEach((m, i) => mesh.setMatrixAt(i, m));
    addMesh(mesh, depthMat);
    // A few church domes on drums for the skyline.
    const dome = new THREE.SphereGeometry(1, 20, 10, 0, Math.PI * 2, 0, Math.PI / 2); dome.translate(0, 1.0, 0);
    const drum = new THREE.CylinderGeometry(1, 1, 1, 20, 1); drum.translate(0, 0.5, 0);
    const lant = new THREE.CylinderGeometry(0.16, 0.18, 0.5, 8); lant.translate(0, 2.2, 0);
    const dg = mergeParts(THREE, [{ geo: dome }, { geo: drum }, { geo: lant }]);
    const dMats = []; const dB = [];
    for (const [x, z, s] of [[-820, -620, 26], [-1350, -300, 40], [700, -900, 22], [-560, 1300, 24], [1200, 260, 20], [-1650, -1200, 30], [980, 1240, 18]]) {
      const base = groundHeight(x, z) + 18;
      dMats.push(new THREE.Matrix4().compose(new THREE.Vector3(x, base, z), new THREE.Quaternion(), new THREE.Vector3(s * 0.5, s * 0.55, s * 0.5)));
      dB.push(0.95, 0.1, 0, s * 0.55 * 2.4);
      const bm = new THREE.Matrix4().compose(new THREE.Vector3(x, base - 22, z), new THREE.Quaternion(), new THREE.Vector3(s * 1.4, 24, s * 1.9));
      mats.push(bm);
    }
    dg.setAttribute('aB', new THREE.InstancedBufferAttribute(new Float32Array(dB), 4));
    const dmesh = new THREE.InstancedMesh(dg, mat, dMats.length);
    dMats.forEach((m, i) => dmesh.setMatrixAt(i, m));
    addMesh(dmesh, depthMat);
  }

  // ---- landmarks: Arch of Constantine, Temple of Venus & Roma, Forum
  // fragments, Arch of Titus, cypress rows and pine avenues. Plain meshes on
  // the masonry shader in world-UV mode (no ruin clipping; ruins are modelled
  // as broken heights directly).
  const extraPines = []; const cypressPts = [];
  const plain = masonryMaterial([0, 0, 0], 0, 1);
  const fwdOf = (psi) => [Math.sin(psi * Math.PI / 180), -Math.cos(psi * Math.PI / 180)];
  // place a local-space part list so local +z faces view-yaw `face` (deg)
  function placeLandmark(parts, x, z, face, lift = 0) {
    const mesh = new THREE.Mesh(mergeParts(THREE, parts), plain.mat);
    mesh.position.set(x, groundHeight(x, z) - lift, z);
    mesh.rotation.y = Math.PI - face * Math.PI / 180;
    return addMesh(mesh, plain.depthMat);
  }
  const col = (r, h, x, y0, z, part = 3, segs = 14) => ({ geo: new THREE.CylinderGeometry(r * 0.9, r, h, segs), matrix: xform(THREE, { x, y: y0 + h / 2, z }), part });
  // Arch of Constantine: W 25.9, D 7.4, H 21; three passages; four columns
  // per face on pedestals, statues on the ressauts, inscription attic.
  const ARCH = { x: -125, z: 118, face: -30 };
  {
    const W = 25.9, Hb = 15.4, Dp = 7.4;
    const s = new THREE.Shape();
    s.moveTo(-W / 2, 0);
    for (const o of [{ cx: -8.28, w: 3.36, sp: 5.72 }, { cx: 0, w: 6.5, sp: 8.2 }, { cx: 8.28, w: 3.36, sp: 5.72 }]) {
      const a = o.w / 2; s.lineTo(o.cx - a, 0); s.lineTo(o.cx - a, o.sp); s.absarc(o.cx, o.sp, a, Math.PI, 0, true); s.lineTo(o.cx + a, 0);
    }
    s.lineTo(W / 2, 0); s.lineTo(W / 2, Hb); s.lineTo(-W / 2, Hb); s.lineTo(-W / 2, 0);
    const body = extrudeWall(THREE, s, Dp, 20); body.translate(0, 0, Dp / 2);
    const parts = [{ geo: body, part: 0 }];
    parts.push(boxPart(THREE, W + 0.7, 0.55, Dp + 0.9, 0, Hb - 0.25, 0, 1));
    parts.push(boxPart(THREE, W - 0.3, 5.3, Dp - 0.4, 0, Hb + 2.65, 0, 0));
    parts.push(boxPart(THREE, W + 0.2, 0.42, Dp + 0.1, 0, Hb + 5.5, 0, 1));
    parts.push(boxPart(THREE, W + 0.5, 0.6, Dp + 0.6, 0, 0.3, 0, 1));
    for (const fz of [-1, 1]) {
      const zc = fz * (Dp / 2 + 0.65);
      for (const cx of [-11.45, -4.93, 4.93, 11.45]) {
        parts.push(boxPart(THREE, 1.9, 3.4, 1.3, cx, 1.7, zc, 1));
        parts.push(col(0.45, 8.2, cx, 3.4, zc, 3));
        parts.push(boxPart(THREE, 1.2, 1.0, 1.2, cx, 12.1, zc, 1));
        parts.push(boxPart(THREE, 1.9, 2.8, 1.5, cx, 14.0, fz * (Dp / 2 + 0.6), 1));
        parts.push(col(0.42, 3.0, cx, Hb + 0.1, fz * (Dp / 2 + 0.55), 3, 10));
        parts.push({ geo: new THREE.SphereGeometry(0.32, 10, 8), matrix: xform(THREE, { x: cx, y: Hb + 3.45, z: fz * (Dp / 2 + 0.55) }), part: 3 });
      }
      parts.push(boxPart(THREE, 11, 3.9, 0.16, 0, Hb + 2.85, fz * (Dp / 2 - 0.12), 3));
      for (const cx of [-8.28, 8.28]) {
        parts.push(boxPart(THREE, 3.1, 3.4, 0.14, cx, Hb + 2.7, fz * (Dp / 2 - 0.13), 1));
        parts.push({ geo: new THREE.CylinderGeometry(1.2, 1.2, 0.18, 24), matrix: xform(THREE, { x: cx, y: 9.3, z: fz * (Dp / 2 + 0.05), rx: Math.PI / 2 }), part: 3 });
        parts.push(boxPart(THREE, 5.2, 0.35, 0.3, cx, 7.85, fz * (Dp / 2 + 0.1), 1));
      }
      parts.push(boxPart(THREE, 1.3, 1.1, 0.35, 0, 11.0, fz * (Dp / 2 + 0.12), 1)); // keystone
    }
    placeLandmark(parts, ARCH.x, ARCH.z, ARCH.face, 0.3);
    // Via di San Gregorio: umbrella pines + cypresses running SSE behind the arch
    const [fx, fzz] = fwdOf(ARCH.face + 180); const px = -fzz, pz = fx;
    for (let d = 38; d < 470; d += 21) for (const sd of [-1, 1]) {
      const j = (rng() - 0.5) * 4;
      const x = ARCH.x + fx * (d + j) + px * sd * (15 + rng() * 3), z = ARCH.z + fzz * (d + j) + pz * sd * (15 + rng() * 3);
      const sc = 0.85 + rng() * 0.35;
      extraPines.push(new THREE.Matrix4().compose(new THREE.Vector3(x, groundHeight(x, z) - 0.2, z), new THREE.Quaternion().setFromAxisAngle(_y, rng() * 6.28), new THREE.Vector3(sc, sc * (0.92 + rng() * 0.2), sc)));
    }
    for (let d = 16; d < 120; d += 8.5) for (const sd of [-1, 1]) cypressPts.push([ARCH.x + fx * d + px * sd * 9, ARCH.z + fzz * d + pz * sd * 9, 0.9 + rng() * 0.3]);
    // a few pines flanking the arch on the Colosseum side
    for (const [ox, oz] of [[-28, -14], [24, -20], [-40, 6], [36, -2]]) {
      const x = ARCH.x + ox, z = ARCH.z + oz;
      extraPines.push(new THREE.Matrix4().compose(new THREE.Vector3(x, groundHeight(x, z) - 0.2, z), new THREE.Quaternion().setFromAxisAngle(_y, rng() * 6.28), new THREE.Vector3(1.05, 1.1, 1.05)));
    }
  }
  // Temple of Venus & Roma: podium, peripteral column stubs, twin brick apses.
  const TEMPLE = { x: -168, z: -96, face: 120 };
  {
    const parts = [boxPart(THREE, 50, 3.0, 96, 0, 1.5, 0, 0), boxPart(THREE, 53, 0.5, 99, 0, 0.25, 0, 1)];
    const r2 = mulberry32(41);
    for (const sx of [-1, 1]) for (let k = 0; k < 15; k++) {
      const zc = -42 + k * 6, h = r2() < 0.3 ? 13.5 : 1.2 + r2() * 7.5;
      parts.push(col(0.85, h, sx * 22, 3.0, zc, 3, 16));
      if (h > 13) parts.push(boxPart(THREE, 2.2, 0.9, 2.2, sx * 22, 3 + h + 0.45, zc, 1));
    }
    for (let k = 0; k < 8; k++) { const h = r2() < 0.35 ? 13.5 : 1 + r2() * 6; parts.push(col(0.85, h, -21 + k * 6, 3.0, -46, 3, 16)); parts.push(col(0.85, h * 0.7, -21 + k * 6, 3.0, 46, 3, 16)); }
    // cella long walls (broken courses) and the two back-to-back apses
    for (const sx of [-1, 1]) for (let k = 0; k < 8; k++) { const h = 4 + r2() * 12; parts.push(boxPart(THREE, 2.4, h, 8.2, sx * 12.5, 3 + h / 2, -30 + k * 8.4, 2)); }
    for (const fz of [-1, 1]) {
      const ap = archBand(THREE, 8.2, 10.4, 19, 18); ap.rotateX(-Math.PI / 2);
      parts.push({ geo: ap, matrix: xform(THREE, { y: 3, z: fz * 11, ry: fz > 0 ? 0 : Math.PI }), part: 2 });
      const vault = new THREE.SphereGeometry(10.4, 18, 8, 0, Math.PI, 0, Math.PI / 2);
      parts.push({ geo: vault, matrix: xform(THREE, { y: 22, z: fz * 11, ry: fz > 0 ? Math.PI : 0, sy: 0.55 }), part: 2 });
    }
    placeLandmark(parts, TEMPLE.x, TEMPLE.z, TEMPLE.face, 0);
    // Via Sacra cypresses from the temple toward the Forum
    for (let k = 0; k < 18; k++) for (const sd of [-1, 1]) cypressPts.push([-205 - k * 10.5 + sd * 5, -112 - k * 3.4 + sd * 9, 0.95 + rng() * 0.3]);
  }
  // Forum valley: temple colonnade fragments with entablatures, Arch of Titus.
  {
    const groups = [
      { x: -330, z: -150, face: 110, n: 8, sp: 4.6, h: 11.5, r: 0.72, ent: true },
      { x: -372, z: -112, face: 95, n: 3, sp: 4.2, h: 12.5, r: 0.75, ent: true },
      { x: -300, z: -188, face: 130, n: 6, sp: 5.0, h: 9.5, r: 0.65, ent: false },
      { x: -405, z: -170, face: 80, n: 10, sp: 4.0, h: 8, r: 0.6, ent: false },
    ];
    const r3 = mulberry32(7);
    for (const g of groups) {
      const parts = [boxPart(THREE, g.n * g.sp + 4, 3.2, 12, 0, 1.6, 0, 0)];
      for (let i = 0; i < g.n; i++) {
        const h = g.ent ? g.h : g.h * (0.35 + 0.65 * r3());
        parts.push(col(g.r, h, -((g.n - 1) * g.sp) / 2 + i * g.sp, 3.2, 3.5, 3, 14));
        parts.push(boxPart(THREE, g.r * 2.5, 0.7, g.r * 2.5, -((g.n - 1) * g.sp) / 2 + i * g.sp, 3.2 + h + 0.35, 3.5, 1));
      }
      if (g.ent) parts.push(boxPart(THREE, g.n * g.sp + 0.6, 2.6, 2.4, 0, 3.2 + g.h + 2.0, 3.5, 1));
      placeLandmark(parts, g.x, g.z, g.face, 0.5);
    }
    // Arch of Titus (single bay) on the Via Sacra
    const s = new THREE.Shape(); const W = 13.5, H = 15.4;
    s.moveTo(-W / 2, 0); s.lineTo(-2.7, 0); s.lineTo(-2.7, 6.4); s.absarc(0, 6.4, 2.7, Math.PI, 0, true); s.lineTo(2.7, 0); s.lineTo(W / 2, 0); s.lineTo(W / 2, H); s.lineTo(-W / 2, H); s.lineTo(-W / 2, 0);
    const b = extrudeWall(THREE, s, 4.8, 18); b.translate(0, 0, 2.4);
    const parts = [{ geo: b, part: 0 }, boxPart(THREE, W + 0.6, 0.5, 5.6, 0, 10.6, 0, 1), boxPart(THREE, W + 0.4, 0.4, 5.4, 0, H + 0.2, 0, 1)];
    for (const fz of [-1, 1]) for (const cx of [-4.4, 4.4]) parts.push(col(0.4, 7.2, cx, 2.6, fz * 2.75, 3, 12));
    placeLandmark(parts, -262, -128, -70, 0.3);
  }
  // cypresses (Cupressus sempervirens): tall flame canopies on the pine shader
  {
    const parts = [];
    const trunk = new THREE.CylinderGeometry(0.12, 0.2, 2.4, 6, 1, true); trunk.translate(0, 1.2, 0);
    parts.push({ geo: trunk, part: 0, ao: 0.8 });
    const g = new THREE.IcosahedronGeometry(1, 3);
    const p = g.attributes.position;
    for (let v = 0; v < p.count; v++) {
      const x = p.getX(v), y = p.getY(v), z = p.getZ(v);
      const k = 1 + 0.12 * noise(x * 3.1 + y * 2.0, z * 3.1 - y * 1.7);
      const taper = y > 0 ? 1 - 0.55 * y * y : 1 - 0.25 * y * y;
      p.setXYZ(v, x * k * taper, y, z * k * taper);
    }
    g.applyMatrix4(xform(THREE, { y: 7.2, sx: 1.25, sy: 6.2, sz: 1.25 }));
    g.computeVertexNormals();
    const nn = g.attributes.normal; const pp = g.attributes.position;
    for (let v = 0; v < nn.count; v++) {
      const dx = pp.getX(v), dz = pp.getZ(v), dy = (pp.getY(v) - 7.2) * 0.12;
      const l = Math.hypot(dx, dy, dz) || 1;
      const mx = nn.getX(v) * 0.4 + (dx / l) * 0.6, my = nn.getY(v) * 0.4 + (dy / l) * 0.6, mz = nn.getZ(v) * 0.4 + (dz / l) * 0.6;
      const ml = Math.hypot(mx, my, mz) || 1; nn.setXYZ(v, mx / ml, my / ml, mz / ml);
    }
    parts.push({ geo: g, part: 1, ao: 1 });
    const geo = mergeParts(THREE, parts);
    const { mat, depthMat } = makeWorldMaterial(THREE, { uniforms: shared, vertexShader: PINE_VERT, fragmentShader: PINE_FRAG });
    const mesh = new THREE.InstancedMesh(geo, mat, cypressPts.length);
    cypressPts.forEach(([x, z, s], i) => mesh.setMatrixAt(i, new THREE.Matrix4().compose(new THREE.Vector3(x, groundHeight(x, z) - 0.2, z), new THREE.Quaternion().setFromAxisAngle(_y, i * 2.4), new THREE.Vector3(s, s * (0.9 + (i % 5) * 0.06), s))));
    addMesh(mesh, depthMat);
  }

  // ---- umbrella pines (Pinus pinea) in the parks and along the avenues
  {
    const parts = [];
    const trunk = new THREE.CylinderGeometry(0.22, 0.38, 11.5, 7, 3, true); trunk.translate(0, 5.75, 0);
    const tm = new THREE.Matrix4().makeRotationZ(0.06);
    parts.push({ geo: trunk, matrix: tm, part: 0, ao: 0.8 });
    const b1 = new THREE.CylinderGeometry(0.12, 0.2, 4.2, 5); b1.translate(0, 2.1, 0);
    parts.push({ geo: b1, matrix: xform(THREE, { x: 0.6, y: 10.2, rz: -0.7 }), part: 0, ao: 0.8 });
    parts.push({ geo: b1, matrix: xform(THREE, { x: 0.4, y: 10.6, rz: 0.6, ry: 1.9 }), part: 0, ao: 0.8 });
    const pr = mulberry32(5);
    const centre = new THREE.Vector3(0.8, 13.3, 0);
    for (let i = 0; i < 9; i++) {
      const g = new THREE.IcosahedronGeometry(1, 2);
      const p = g.attributes.position;
      for (let v = 0; v < p.count; v++) {
        const x = p.getX(v), y = p.getY(v), z = p.getZ(v);
        const k = 1 + 0.22 * noise(x * 1.7 + i * 3.1, z * 1.7 + y * 1.3);
        p.setXYZ(v, x * k, Math.max(y * k, -0.35), z * k);
      }
      const a = (i / 9) * Math.PI * 2 + pr() * 0.5; const rr = i === 0 ? 0 : 2.6 + pr() * 1.6;
      const s = i === 0 ? 3.4 : 2.4 + pr() * 1.0;
      g.applyMatrix4(xform(THREE, { x: centre.x + Math.cos(a) * rr, y: centre.y + (i === 0 ? 0.6 : pr() * 0.8 - 0.2), z: Math.sin(a) * rr, sx: s, sy: s * 0.5, sz: s }));
      g.computeVertexNormals();
      const nn = g.attributes.normal; const pp = g.attributes.position;
      for (let v = 0; v < nn.count; v++) {
        const dx = pp.getX(v) - centre.x, dy = (pp.getY(v) - centre.y) * 2.2, dz = pp.getZ(v);
        const l = Math.hypot(dx, dy, dz) || 1;
        const mx = nn.getX(v) * 0.35 + (dx / l) * 0.65, my = nn.getY(v) * 0.35 + (dy / l) * 0.65, mz = nn.getZ(v) * 0.35 + (dz / l) * 0.65;
        const ml = Math.hypot(mx, my, mz) || 1; nn.setXYZ(v, mx / ml, my / ml, mz / ml);
      }
      parts.push({ geo: g, part: 1, ao: 1 });
    }
    const geo = mergeParts(THREE, parts);
    const mats = [];
    let tries = 0;
    while (mats.length < 270 && tries++ < 8000) {
      let x, z;
      if (mats.length < 190) {
        const [px, pz, prr] = parks[Math.floor(rng() * 3)];
        const a = rng() * Math.PI * 2, r = Math.sqrt(rng()) * prr * 0.95; x = px + Math.cos(a) * r; z = pz + Math.sin(a) * r;
      } else {
        const s = roadSegs[Math.floor(rng() * roadSegs.length)]; const f = 0.08 + rng() * 0.5; const side = rng() < 0.5 ? -1 : 1;
        const vx = s[2] - s[0], vz = s[3] - s[1]; const l = Math.hypot(vx, vz);
        x = s[0] + vx * f + (-vz / l) * 14 * side; z = s[1] + vz * f + (vx / l) * 14 * side;
      }
      if (Math.hypot(x / 1.1, z) < 150) continue;
      const sc = 0.75 + rng() * 0.55;
      mats.push(new THREE.Matrix4().compose(new THREE.Vector3(x, groundHeight(x, z) - 0.2, z), new THREE.Quaternion().setFromAxisAngle(_y, rng() * 6.28), new THREE.Vector3(sc, sc * (0.9 + rng() * 0.25), sc)));
    }
    for (const m of extraPines) mats.push(m);
    const { mat, depthMat } = makeWorldMaterial(THREE, { uniforms: shared, vertexShader: PINE_VERT, fragmentShader: PINE_FRAG });
    const mesh = new THREE.InstancedMesh(geo, mat, mats.length);
    mats.forEach((m, i) => mesh.setMatrixAt(i, m));
    addMesh(mesh, depthMat);
  }

  // ---- elevator
  const liftDefs = lifts || [{ id: 'live', x: SHAFT.x, z: SHAFT.z, levels: LEVELS, top: 37 }];
  const liftMap = {};
  for (const d of liftDefs) {
    const e = createElevator(THREE, shared, { ...d, name: `elevator-${d.id}`, baseY: d.baseY ?? groundHeight(d.x, d.z) });
    e.group.visible = false;
    e.def = d;
    scene.add(e.group);
    liftMap[d.id] = e;
  }
  let elevator = liftMap[liftDefs[0].id];
  elevator.group.visible = true;

  // ---- sky (cumulus heaps arranged so golden hour back-lights them)
  const sky = createSky(THREE, shared, {
    seed: 11, cirrus: 0.6,
    clusters: [
      { x: -2700, y: 1250, z: -3500, size: 520, height: 1.25 },
      { x: -1000, y: 1450, z: -4300, size: 620, height: 1.4 },
      { x: 1700, y: 1350, z: -3900, size: 470, height: 1.1 },
      { x: 3600, y: 1200, z: -1700, size: 420 },
      { x: -4300, y: 1250, z: -1300, size: 500, height: 0.9 },
      { x: -3100, y: 1550, z: 2700, size: 560 },
      { x: 2500, y: 1400, z: 3400, size: 520, height: 1.2 },
      { x: 500, y: 1650, z: 5200, size: 680, height: 1.3 },
      { x: -5300, y: 1450, z: -4900, size: 680 },
      { x: 4900, y: 1400, z: -5200, size: 600, height: 1.1 },
      { x: -200, y: 1500, z: -6400, size: 760, height: 1.5 },
    ],
  });
  scene.add(sky.group);

  // ---- shadows
  const cascades = [
    { c: engine.createShadowCascade(4096), center: new THREE.Vector3(0, 8, 12), radius: 128, range: 1200, bias: 0.12 },
    { c: engine.createShadowCascade(2048), center: new THREE.Vector3(0, 0, 0), radius: 1500, range: 6000, bias: 2.5 },
  ];

  // ---- camera presets
  const _v = new THREE.Vector3();
  const cameraPresets = [
    { id: 'cabin', label: 'Cabin', kind: 'eye' },
    { id: 'down', label: 'Arena ↓', kind: 'eye' },
    { id: 'exterior', label: 'Exterior', kind: 'orbit' },
  ];
  function getCameraBase(id, out) {
    elevator.cabin.updateMatrixWorld(true);
    if (id === 'exterior') {
      elevator.cabin.getWorldPosition(_v);
      // Outside the shell, on the arena side and above the cavea rake, so the
      // orbit never starts inside masonry.
      out.target.set(_v.x, _v.y + 1.3, _v.z);
      out.dist = Math.hypot(22, 24, 62); out.yaw = Math.atan2(22, -62); out.pitch = Math.asin(24 / out.dist); out.fov = 45;
      return out;
    }
    out.pos.copy(elevator.eyeLocal).applyMatrix4(elevator.cabin.matrixWorld);
    out.yaw = id === 'down' ? 0.12 : 0.0;
    out.pitch = id === 'down' ? -0.61 : -0.05;
    out.fov = 62;
    return out;
  }

  const tod = {
    day: {
      sunEl: 55, sunAz: 160, sunColor: [1.0, 0.96, 0.88], sunI: 1.95,
      zenith: [0.09, 0.33, 0.84], horizon: [0.64, 0.84, 0.98], glow: [1.0, 0.95, 0.86], glowI: 0.25,
      ambSky: [0.55, 0.70, 0.98], ambSkyI: 0.55, ambGround: [0.62, 0.55, 0.45], ambGroundI: 0.34, shadowTint: [0.80, 0.86, 1.18],
      haze: [0.70, 0.80, 0.95], hazeDensity: 0.00024, hazeFalloff: 0.0012,
      cloudLit: [1.0, 0.98, 0.95], cloudShadow: [0.50, 0.58, 0.78], cirrus: 0.55, stars: 0, night: 0, lamp: 0,
      exposure: 0.82, bloom: 0.045, threshold: 1.25, rays: 0.3, rayColor: [1.0, 0.95, 0.85], streak: 0.025, ghost: 0.01,
      sat: 1.1, contrast: 1.05, gradeShadow: [-0.01, 0.0, 0.025], gradeHigh: [0.015, 0.008, -0.02], gain: [1, 1, 1], vignette: 0.2,
    },
    golden: {
      sunEl: 7, sunAz: -40, sunColor: [1.0, 0.70, 0.42], sunI: 2.6,
      zenith: [0.17, 0.30, 0.62], horizon: [1.0, 0.77, 0.54], glow: [1.0, 0.56, 0.26], glowI: 0.9,
      ambSky: [0.42, 0.58, 0.86], ambSkyI: 0.45, ambGround: [0.70, 0.46, 0.30], ambGroundI: 0.4, shadowTint: [0.80, 0.88, 1.22],
      haze: [1.0, 0.73, 0.52], hazeDensity: 0.0003, hazeFalloff: 0.001,
      cloudLit: [1.0, 0.82, 0.64], cloudShadow: [0.44, 0.41, 0.62], cirrus: 0.75, stars: 0, night: 0, lamp: 0,
      exposure: 1.0, bloom: 0.075, threshold: 1.1, rays: 1.0, rayColor: [1.0, 0.76, 0.46], streak: 0.055, ghost: 0.028,
      sat: 1.14, contrast: 1.06, gradeShadow: [0.0, -0.005, 0.04], gradeHigh: [0.03, 0.01, -0.03], gain: [1, 0.99, 0.97], vignette: 0.24,
    },
    blue: {
      sunEl: -5, sunAz: -60, sunColor: [1.0, 0.56, 0.52], sunI: 0.3,
      zenith: [0.06, 0.10, 0.31], horizon: [0.44, 0.42, 0.64], glow: [0.96, 0.52, 0.40], glowI: 0.65,
      ambSky: [0.40, 0.46, 0.80], ambSkyI: 0.42, ambGround: [0.32, 0.27, 0.32], ambGroundI: 0.24, shadowTint: [1, 1, 1],
      haze: [0.40, 0.42, 0.62], hazeDensity: 0.00034, hazeFalloff: 0.0011,
      cloudLit: [0.88, 0.62, 0.70], cloudShadow: [0.22, 0.24, 0.42], cirrus: 0.6, stars: 0.35, night: 1, lamp: 1,
      exposure: 1.2, bloom: 0.11, threshold: 0.9, rays: 0, rayColor: [0.8, 0.8, 1.0], streak: 0.07, ghost: 0.02,
      sat: 1.08, contrast: 1.04, gradeShadow: [-0.01, 0.0, 0.05], gradeHigh: [0.02, 0.0, -0.01], gain: [1, 1, 1], vignette: 0.26,
    },
  };

  function update(dt, t, ctx) {
    elevator.update(dt, t, ctx);
  }

  const cas0 = { center: cascades[0].center.clone(), radius: cascades[0].radius };
  function setLift(id) {
    const next = liftMap[id];
    if (!next || next === elevator) return false;
    elevator.group.visible = false;
    elevator = next;
    elevator.group.visible = true;
    const c = elevator.def.cascade;
    cascades[0].center.copy(c ? new THREE.Vector3(...c.center) : cas0.center);
    cascades[0].radius = c ? c.radius : cas0.radius;
    return true;
  }
  {
    const c = elevator.def.cascade;
    if (c) { cascades[0].center.set(...c.center); cascades[0].radius = c.radius; }
  }

  return {
    id: 'colosseum', label: 'Colosseum', scene, near: 0.1, far: 9000, sky, tod,
    cameraPresets, getCameraBase, cascades,
    get anchor() { return elevator.anchor; },
    get elevator() { return elevator; },
    lifts: liftMap, setLift, landmarks: { arch: ARCH, temple: TEMPLE },
    bounce: [0.66, 0.55, 0.42], update, beforeRender() {}, groundHeight,
    // Docked card lens (production: fov 26, cam 1.85 m out at y 1.38); the
    // cabin is tighter, so pull in to 1.7 m to stay inside the glass.
    dock: { dist: 1.7, height: 1.38, fov: 26 },
    sunVisibility: (p, sunDir) => elevator.roofShade(p, sunDir),
    get interiorLight() { return { parent: elevator.cabin, local: [0, 2.3, 0.1], color: [1.0, 0.86, 0.7] }; },
  };
}
