import type { EngineApi } from "../types.ts";

export function masonryShaders({ COMMON, NOISE, ATMOS, LIGHTING }: EngineApi["glsl"]) {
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


  return { MASONRY_VERT, MASONRY_FRAG, SIMPLE_VERT, GROUND_FRAG, CITY_VERT, CITY_FRAG, PINE_VERT, PINE_FRAG };
}
