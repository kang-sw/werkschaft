import type { EngineApi } from "../types.ts";

export function elevatorShaders({ COMMON, NOISE, ATMOS, LIGHTING }: EngineApi["glsl"]) {
  const ELEV_VERT = /* glsl */ `
attribute float aPart;
attribute float aAO;
varying vec3 vLocal; varying vec3 vLocalN; varying vec3 vWorld; varying vec3 vNormal;
varying float vPart; varying float vAO;
void main(){
  vLocal = position; vLocalN = normal;
  vec4 wp = modelMatrix * vec4(position, 1.0);
  vWorld = wp.xyz; vNormal = normalize(mat3(modelMatrix) * normal);
  vPart = aPart; vAO = aAO;
  gl_Position = projectionMatrix * viewMatrix * wp;
}`;

  const SHARED_FNS = /* glsl */ `
float sdD(vec2 q, float r, float back){
  float c = max(length(q) - r, q.y);
  vec2 b = abs(vec2(q.x, q.y - back * 0.5)) - vec2(r, back * 0.5);
  float rr = length(max(b, 0.0)) + min(max(b.x, b.y), 0.0);
  return min(c, rr);
}
vec3 envRefl(vec3 r, float rough){
  vec3 e = skyRadiance(r);
  vec3 ground = (uAmbientGround * 1.25 + uSunColor * 0.09 * max(uSunDir.y, 0.0)) * vec3(1.0, 0.91, 0.78);
  e = mix(e, ground, smoothstep(0.05, -0.25, r.y));
  return mix(e, hemiAmbient(r) * 1.4, clamp(rough * rough, 0.0, 1.0));
}
`;

  const STEEL_FRAG = COMMON + NOISE + ATMOS + LIGHTING + SHARED_FNS + /* glsl */ `
uniform float uLevelSel;
varying vec3 vLocal; varying vec3 vLocalN; varying vec3 vWorld; varying vec3 vNormal;
varying float vPart; varying float vAO;

#ifdef CABIN
// Interior points only: march to the ceiling plane / back wall toward the sun.
float cabinShadow(vec3 p){
  if (uSunDir.y < 0.015) return 1.0;
  if (p.y > 2.4 || p.y < -0.05 || sdD(p.xz, 1.31, 1.06) > 0.02) return 1.0;
  float t = (2.42 - p.y) / uSunDir.y;
  vec2 q = p.xz + uSunDir.xz * t;
  float pen = 0.012 + t * 0.012;
  float s = smoothstep(-pen, pen, sdD(q, 1.36, 1.1));
  if (uSunDir.z > 0.01) {
    float tw = (1.05 - p.z) / uSunDir.z;
    vec3 h = p + uSunDir * tw;
    float wall = (1.0 - smoothstep(2.36, 2.46, h.y)) * (1.0 - smoothstep(1.27, 1.35, abs(h.x)));
    s *= 1.0 - wall * step(0.0, tw);
  }
  return s;
}
#endif

float ward(vec3 n, vec3 v, vec3 l, vec3 T, float ax, float ay){
  float nl = dot(n, l), nv = dot(n, v);
  if (nl <= 0.0 || nv <= 0.0) return 0.0;
  vec3 h = normalize(l + v);
  vec3 B = cross(n, T);
  float th = dot(h, T) / ax, bh = dot(h, B) / ay, nh = dot(n, h);
  return exp(-2.0 * (th * th + bh * bh) / (1.0 + nh)) / (12.566 * ax * ay * sqrt(nl * nv)) * nl;
}
vec3 shadeMetal(vec3 F0, float ax, float ay, vec3 n, vec3 v, vec3 T, float sh, float ao, float brush){
  vec3 r = reflect(-v, n);
  vec3 env = envRefl(r, (ax + ay));
  // anime end: a clean bright sky band over a darker ground band
  vec3 envAnime = env * mix(0.42, 1.38, smoothstep(-0.03, 0.05, r.y));
  env = mix(envAnime, env, uStylize);
  float nv = clamp(dot(n, v), 0.0, 1.0);
  vec3 F = F0 + (1.0 - F0) * pow(1.0 - nv, 5.0);
  float sp = ward(n, v, uSunDir, T, ax, ay);
  sp = mix(smoothstep(0.35, 1.1, sp) * 3.2 + sp * 0.25, sp, uStylize);
  vec3 c = F * env * ao * (0.8 + 0.4 * brush) + F * uSunColor * sp * sh;
  c += F0 * 0.06 * lightSurface(vec3(1.0), n, sh, ao);
  return c;
}
vec3 shadePaint(vec3 alb, float gloss, vec3 n, vec3 v, float sh, float ao){
  vec3 c = lightSurface(alb, n, sh, ao);
  vec3 r = reflect(-v, n);
  float nv = clamp(dot(n, v), 0.0, 1.0);
  float F = 0.04 + 0.96 * pow(1.0 - nv, 5.0);
  c += envRefl(r, 1.0 - gloss) * F * gloss * ao;
  vec3 h = normalize(uSunDir + v);
  float sp = pow(clamp(dot(n, h), 0.0, 1.0), mix(20.0, 160.0, gloss)) * gloss * 1.2;
  sp = mix(step(0.35, sp) * 0.9, sp, uStylize);
  c += uSunColor * sp * sh * step(0.0, dot(n, uSunDir));
  return c;
}

void main(){
  vec2 fwq = fwidth(vLocal.xz);
  float fwg = max(fwq.x, fwq.y);
  float fwy = fwidth(vLocal.y);
  int part = int(vPart + 0.5);
  vec3 n = normalize(vNormal);
  n = gl_FrontFacing ? n : -n;
#ifdef SHADOW_PASS
  gl_FragColor = vec4(1.0);
#else
  vec3 v = normalize(cameraPosition - vWorld);
  float sh = sunShadow(vWorld, n);
#ifdef CABIN
  sh *= cabinShadow(vLocal);
#endif
  float ao = vAO;
  vec3 up = abs(n.y) > 0.9 ? vec3(1.0, 0.0, 0.0) : vec3(0.0, 1.0, 0.0);
  vec3 T = normalize(cross(up, n));
  vec3 col;
  if (part == 0) {
    col = shadePaint(vec3(0.055, 0.063, 0.077), 0.55, n, v, sh, ao);
  } else if (part == 1 || part == 8) {
    // brushed grain: moderate across-grain frequency and an early fade with
    // pixel footprint, so thin mullions never alias into a barcode
    float b = vnoise(vec2(dot(vLocal, T) * 2.0, dot(vLocal, cross(n, T)) * 60.0));
    b = mix(b, 0.5, smoothstep(0.001, 0.008, (fwg + fwy) * 4.0));
    col = shadeMetal(vec3(0.62, 0.63, 0.645), 0.09, 0.34, n, v, T, sh, ao, b);
    if (part == 8) {
      float seam = 1.0 - smoothstep(0.003, 0.003 + fwq.x * 1.5, abs(vLocal.x));
      col *= 1.0 - 0.85 * seam;
    }
  } else if (part == 2) {
    col = shadePaint(vec3(0.018, 0.019, 0.022), 0.3, n, v, sh, ao);
  } else if (part == 3) {
    col = vec3(1.0, 0.88, 0.74) * (1.1 + 3.5 * uNight);
  } else if (part == 4) {
    vec2 q = vLocal.xz;
    vec2 g = abs(fract(q / 0.034) - 0.5);
    float fwc = fwg / 0.034;
    float bars = smoothstep(0.34 - fwc, 0.34 + fwc, max(g.x, g.y));
    bars = mix(bars, 0.45, smoothstep(0.15, 0.45, fwc));
    vec3 hole = hemiAmbient(vec3(0.0, -1.0, 0.0)) * 0.05;
    vec3 bar = shadeMetal(vec3(0.42, 0.43, 0.45), 0.25, 0.25, n, v, vec3(1.0, 0.0, 0.0), sh, ao, 0.5);
    col = mix(hole, bar, bars);
    float trim = smoothstep(-0.075 - fwg, -0.075 + fwg, sdD(q, 1.3, 1.05));
    col = mix(col, shadeMetal(vec3(0.62, 0.63, 0.645), 0.07, 0.2, n, v, vec3(1.0, 0.0, 0.0), sh, ao, 0.5), trim);
    col *= 0.9 + 0.1 * fbm2lo(q * 3.0);
  } else if (part == 5) {
    float bd = vLocal.z / 0.15; float id = floor(bd);
    vec3 alb = mix(vec3(0.20, 0.11, 0.055), vec3(0.31, 0.175, 0.085), hash11(id * 7.31));
    alb *= 0.85 + 0.25 * vnoise(vec2(vLocal.x * 1.5 + id * 13.0, bd * 8.0));
    float fb = fwq.y / 0.15;
    alb *= 1.0 - 0.6 * smoothstep(0.46 - fb, 0.5, abs(fract(bd) - 0.5));
    col = shadePaint(alb, 0.25, n, v, sh, ao);
  } else if (part == 6) {
    vec3 alb = vec3(0.045, 0.045, 0.05) * (0.8 + 0.4 * vnoise(vLocal.xy * 9.0));
    float endZone = step(0.82, abs(vLocal.y));
    float stripe = step(0.5, fract((vLocal.x + vLocal.z + vLocal.y) * 4.0));
    alb = mix(alb, mix(vec3(0.02), vec3(0.75, 0.52, 0.04), stripe), endZone);
    col = shadePaint(alb, 0.35, n, v, sh, ao);
  } else if (part == 7) {
    float pulse = pow(0.5 + 0.5 * sin(uTime * 2.6), 6.0);
    col = vec3(1.0, 0.08, 0.04) * (0.6 + (1.0 + 12.0 * uNight) * pulse);
  } else if (part == 9) {
    float ySel = 0.95 + uLevelSel * 0.085;
    float on = 1.0 - smoothstep(0.02, 0.03, abs(vLocal.y - ySel));
    col = shadePaint(vec3(0.03), 0.6, n, v, sh, ao) + vec3(1.0, 0.72, 0.36) * on * (2.5 + 3.0 * uNight);
  } else {
    vec3 alb = vec3(0.40, 0.38, 0.35) * (0.8 + 0.3 * fbm2lo(vLocal.xz * 2.0 + vLocal.y));
    col = lightSurface(alb, n, sh, ao);
  }
#ifdef CABIN
  if (part != 3 && part != 7) {
    float inside = (1.0 - smoothstep(-0.02, 0.06, sdD(vLocal.xz, 1.3, 1.05))) * step(vLocal.y, 2.41) * step(-0.05, vLocal.y);
    vec3 lv = vec3(0.0, 2.4, 0.1) - vLocal; float ld = length(lv); lv /= ld;
    float wash = (0.25 + 0.75 * clamp(dot(n, lv), 0.0, 1.0)) / (1.0 + ld * ld * 0.35);
    col += vec3(0.3) * vec3(1.0, 0.86, 0.7) * wash * (0.1 + 1.1 * uNight) * inside;
  }
#endif
  col = aerial(col, vWorld);
  gl_FragColor = vec4(col, 1.0);
#endif
}`;

  const GLASS_FRAG = COMMON + NOISE + ATMOS + LIGHTING + SHARED_FNS + /* glsl */ `
varying vec3 vLocal; varying vec3 vLocalN; varying vec3 vWorld; varying vec3 vNormal;
varying float vPart; varying float vAO;
void main(){
  vec3 n = normalize(vNormal); n = gl_FrontFacing ? n : -n;
  vec3 v = normalize(cameraPosition - vWorld);
  float nv = clamp(dot(n, v), 0.0, 1.0);
  float F = 0.04 + 0.96 * pow(1.0 - nv, 5.0);
  vec3 r = reflect(-v, n);
  vec3 env = envRefl(r, 0.0);
  float sh = sunShadow(vWorld, n);
  vec3 h = normalize(uSunDir + v);
  float nh = clamp(dot(n, h), 0.0, 1.0);
  float glint = pow(nh, 900.0) * 60.0 + pow(nh, 90.0) * 0.5;
  // Front-lit docked views put the sun behind the lens: the curved front pane
  // then mirrors it as a full-height vertical smear across the vista. Keep the
  // glint for side/back light, fade it (and the sun-side sky reflection) when
  // the sun sits behind the viewer.
  float retro = smoothstep(0.05, 0.6, dot(uSunDir, v));
  glint *= 1.0 - retro;
  // the reflected ray then points back into the HDR sun glow: cap its luminance
  float eL = dot(env, vec3(0.2126, 0.7152, 0.0722));
  env *= mix(1.0, min(1.0, 0.35 / max(eL, 1e-3)), retro);
  vec3 c = env * F * (1.0 - 0.5 * retro) + uSunColor * glint * sh * (1.0 - uNight * 0.8);
  // anime shine streaks; the view term makes them slide as the camera moves
  float s = (vLocal.x * 0.8 + vLocal.z * 0.6) + vLocal.y * 0.55 + dot(v, vec3(0.35, 0.12, 0.3));
  float b = fract(s / 2.4);
  float wide = 1.0 - smoothstep(0.035, 0.06, abs(b - 0.32));
  float thin = 1.0 - smoothstep(0.006, 0.016, abs(b - 0.405));
  float vmask = smoothstep(0.15, 0.6, vLocal.y) * (1.0 - smoothstep(1.9, 2.35, vLocal.y));
  float streak = (wide * 0.45 + thin) * vmask * mix(1.0, 0.22, uStylize);
  vec3 sCol = mix(uSkyHorizon, vec3(1.0), 0.6) * (0.4 + 0.6 * (1.0 - uNight));
  // faint dust / smudges near the sill, stronger toward the realism end
  float dust = fbm2(vLocal.xy * 4.0 + vLocal.z * 3.0) * (1.0 - smoothstep(0.1, 0.9, vLocal.y)) * mix(0.3, 1.0, uStylize);
  float body = 0.05;
  float a = clamp(body + F * 0.85 + streak * 0.045 + dust * 0.05, 0.0, 0.92);
  c += sCol * streak * 0.055;
  c += (uAmbientSky * 0.6 + uSunColor * 0.12 * sh) * dust * 0.05;
  c += vec3(0.55, 0.72, 0.72) * body * hemiAmbient(n) * 0.5;
  gl_FragColor = vec4(c, a);
}`;

  const CONSOLE_VERT = /* glsl */ `
varying vec2 vUv;
void main(){ vUv = uv; gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0); }`;
  const CONSOLE_FRAG = /* glsl */ `
uniform sampler2D uMap; uniform float uNight; varying vec2 vUv;
void main(){ vec3 c = pow(texture2D(uMap, vUv).rgb, vec3(2.2)); gl_FragColor = vec4(c * (1.4 + 1.6 * uNight), 1.0); }`;


  return { ELEV_VERT, STEEL_FRAG, GLASS_FRAG, CONSOLE_VERT, CONSOLE_FRAG };
}
