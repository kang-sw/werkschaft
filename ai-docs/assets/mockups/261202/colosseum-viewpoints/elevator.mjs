// Panoramic glass elevator. Static graphite steel shaft (casts into the static
// sun cascades) plus a D-plan glass cabin that rides it. The moving cabin
// cannot live in the static shadow map, so its interior gets an analytic
// roof / back-wall shadow instead, while still receiving the shaft's shadows.
import { COMMON, NOISE, ATMOS, LIGHTING, makeWorldMaterial, attachDepth } from './glsl.mjs';
import { mergeParts, boxPart, xform } from './geom.mjs';

const R = 1.3;      // glass radius (front half-disc)
const BACK = 1.05;  // back wall plane, cabin-local z
const CEIL = 2.42;  // ceiling underside
const BEAM = 3.625; // ring-beam pitch
// Rear-mast frame: the four columns sit behind the cabin (z 1.45..3.05) so
// the whole glass front is free of steel. The live tower put its front pair
// at z -1.55, which lands a column in the docked lens.
const MAST_Z0 = 1.45, MAST_Z1 = 3.05, MAST_ZC = (MAST_Z0 + MAST_Z1) / 2;
// Default mullions: sides + front centre; the docked lens looks 33 deg left
// of cabin forward, so the front-centre bar stays outside the 240x256 crop.
export const MULLIONS_OPEN = [Math.PI / 2, Math.PI, (3 * Math.PI) / 2];
export const MULLIONS_LIVE = [Math.PI / 2, (5 * Math.PI) / 6, (7 * Math.PI) / 6, (3 * Math.PI) / 2];
const P = { PAINT: 0, STEEL: 1, TRIM: 2, LED: 3, GRATE: 4, DECK: 5, CWT: 6, BEACON: 7, DOOR: 8, BUTTON: 9, CONCRETE: 10 };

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

const LEVEL_NAMES = ['ARENA', 'SECONDO ORDINE', 'TERRAZZA'];

function dShape(THREE, r, back) {
  const s = new THREE.Shape();
  s.moveTo(r, 0);
  s.absarc(0, 0, r, 0, Math.PI, false);
  s.lineTo(-r, -back);
  s.lineTo(r, -back);
  s.lineTo(r, 0);
  return s;
}

function rod(THREE, a, b, r, part, segs = 8) {
  const d = new THREE.Vector3().subVectors(b, a);
  const L = d.length();
  const q = new THREE.Quaternion().setFromUnitVectors(new THREE.Vector3(0, 1, 0), d.normalize());
  const m = new THREE.Matrix4().compose(a.clone().add(b).multiplyScalar(0.5), q, new THREE.Vector3(1, 1, 1));
  return { geo: new THREE.CylinderGeometry(r, r, L, segs, 1, false), matrix: m, part };
}

export function createElevator(THREE, shared, { x = 0, z = 0, heading = 0, baseY = 0, levels = [0, 10, 20], top, mullions = MULLIONS_OPEN, name = 'elevator' } = {}) {
  const V = (a, b, c) => new THREE.Vector3(a, b, c);
  const TOP = top ?? levels[levels.length - 1] + 6.0; // column top
  const HEAD = TOP - 0.1;                              // machine-room underside (cable anchor)
  const group = new THREE.Group();
  group.name = name;
  group.position.set(x, 0, z);
  group.rotation.y = heading;

  const u = { ...shared, uLevelSel: { value: 0 } };
  const frameM = makeWorldMaterial(THREE, { uniforms: u, vertexShader: ELEV_VERT, fragmentShader: STEEL_FRAG });
  const cabinM = makeWorldMaterial(THREE, { uniforms: u, vertexShader: ELEV_VERT, fragmentShader: STEEL_FRAG, defines: { CABIN: 1 }, side: THREE.DoubleSide, castShadow: false });
  const glassM = makeWorldMaterial(THREE, {
    uniforms: shared, vertexShader: ELEV_VERT, fragmentShader: GLASS_FRAG, side: THREE.DoubleSide,
    transparent: true, depthWrite: false, castShadow: false, extra: { premultipliedAlpha: true },
  });

  // ---------------------------------------------------------------- shaft
  const fp = [];
  fp.push(boxPart(THREE, 4.4, 2.5, 2.6, 0, baseY - 1.0, MAST_ZC, P.CONCRETE));
  const colH = TOP - baseY - 0.25, colY = (TOP + baseY + 0.25) / 2;
  for (const cz of [MAST_Z0, MAST_Z1]) {
    for (const cx of [-1.75, 1.75]) {
      fp.push({ geo: new THREE.CylinderGeometry(0.1, 0.1, colH, 14), matrix: xform(THREE, { x: cx, y: colY, z: cz }), part: P.PAINT });
      fp.push(boxPart(THREE, 0.42, 0.05, 0.42, cx, baseY + 0.275, cz, P.PAINT));
    }
  }
  const beamY = [baseY + 0.4];
  for (let k = 1; baseY + k * BEAM <= TOP - 0.5; k++) beamY.push(baseY + k * BEAM);
  for (const by of beamY) {
    for (const sx of [-1.75, 1.75]) fp.push(boxPart(THREE, 0.1, 0.15, MAST_Z1 - MAST_Z0, sx, by, MAST_ZC, P.PAINT));
    fp.push(boxPart(THREE, 3.5, 0.15, 0.1, 0, by, MAST_Z0, P.PAINT));
    // guide-rail and counterweight-rail brackets
    for (const rx of [-0.62, 0.62]) fp.push(boxPart(THREE, 0.05, 0.08, 0.1, rx, by, 1.405, P.TRIM));
    for (const rz of [1.9, 2.6]) fp.push(boxPart(THREE, 0.24, 0.06, 0.04, 1.91, by, rz, P.TRIM));
  }
  // diagonal bracing on the two side faces only (the front stays open)
  for (let k = 0; k < beamY.length - 1; k++) {
    const y0 = beamY[k] + 0.08, y1 = beamY[k + 1] - 0.08;
    for (const sx of [-1.75, 1.75]) {
      fp.push(rod(THREE, V(sx, y0, MAST_Z0 + 0.05), V(sx, y1, MAST_Z1 - 0.05), 0.022, P.PAINT, 6));
      fp.push(rod(THREE, V(sx, y0, MAST_Z1 - 0.05), V(sx, y1, MAST_Z0 + 0.05), 0.022, P.PAINT, 6));
    }
  }
  // cabin guide rails (T-section) and counterweight rails
  const railH = TOP - baseY - 0.3, railY = (TOP + baseY + 0.3) / 2;
  for (const rx of [-0.62, 0.62]) {
    fp.push(boxPart(THREE, 0.05, railH, 0.09, rx, railY, 1.36, P.STEEL));
    fp.push(boxPart(THREE, 0.12, railH, 0.012, rx, railY, 1.4, P.STEEL));
  }
  for (const rz of [1.9, 2.6]) fp.push(boxPart(THREE, 0.04, railH, 0.04, 2.02, railY, rz, P.STEEL));
  // machine room (over the mast and the cabin crosshead) + aviation beacon
  fp.push(boxPart(THREE, 4.3, 1.3, 2.9, 0, HEAD + 0.65, 1.6, P.PAINT));
  fp.push(boxPart(THREE, 4.6, 0.12, 3.2, 0, HEAD + 1.36, 1.6, P.PAINT));
  for (let i = 0; i < 6; i++) fp.push(boxPart(THREE, 0.42, 0.05, 0.02, -1.25 + i * 0.5, HEAD + 0.85, 0.14, P.TRIM));
  for (let i = 0; i < 6; i++) fp.push(boxPart(THREE, 0.42, 0.05, 0.02, -1.25 + i * 0.5, HEAD + 0.72, 0.14, P.TRIM));
  fp.push({ geo: new THREE.CylinderGeometry(0.05, 0.07, 0.3, 10), matrix: xform(THREE, { x: 1.6, y: HEAD + 1.57, z: 2.8 }), part: P.PAINT });
  fp.push({ geo: new THREE.SphereGeometry(0.11, 14, 10), matrix: xform(THREE, { x: 1.6, y: HEAD + 1.8, z: 2.8 }), part: P.BEACON });
  // landings behind the shaft at every stop
  for (const L of levels) {
    fp.push(boxPart(THREE, 3.3, 0.22, 2.4, 0, L - 0.11, 2.7, P.DECK));
    fp.push(boxPart(THREE, 0.96, 0.04, 0.2, 0, L - 0.02, 1.4, P.STEEL));
    fp.push(boxPart(THREE, 3.0, 0.03, 0.03, 0, L + 0.015, 1.62, P.LED));
    fp.push(boxPart(THREE, 3.32, 0.06, 0.05, 0, L - 0.19, 3.92, P.TRIM));
    for (const sx of [-1.6, 1.6]) {
      for (const pz of [1.7, 2.8, 3.85]) fp.push(rod(THREE, V(sx, L, pz), V(sx, L + 1.05, pz), 0.024, P.STEEL, 8));
      fp.push(rod(THREE, V(sx, L + 1.05, 1.62), V(sx, L + 1.05, 3.9), 0.03, P.STEEL, 10));
      fp.push(rod(THREE, V(sx, L + 0.55, 1.62), V(sx, L + 0.55, 3.9), 0.012, P.STEEL, 6));
      fp.push(rod(THREE, V(sx * 1.09, L - 1.6, 1.45), V(sx, L - 0.22, 3.6), 0.05, P.PAINT, 8));
    }
    // landing gate portal
    for (const px of [-0.55, 0.55]) fp.push(boxPart(THREE, 0.08, 2.3, 0.08, px, L + 1.15, 1.56, P.STEEL));
    fp.push(boxPart(THREE, 1.18, 0.12, 0.08, 0, L + 2.36, 1.56, P.STEEL));
  }
  const frame = new THREE.Mesh(mergeParts(THREE, fp), frameM.mat);
  attachDepth(frame, frameM.depthMat);
  frame.frustumCulled = false;
  group.add(frame);

  // ---------------------------------------------------------------- cabin
  const cabin = new THREE.Group();
  cabin.name = 'cabin';
  group.add(cabin);
  const D = dShape(THREE, R, BACK);
  const cp = [];
  const flatD = (shape, y, part) => {
    const g = new THREE.ShapeGeometry(shape, 48); g.rotateX(-Math.PI / 2); g.translate(0, y, 0);
    return { geo: g, part };
  };
  const slabD = (shape, y0, depth, part) => {
    const g = new THREE.ExtrudeGeometry(shape, { depth, bevelEnabled: false, curveSegments: 48, steps: 1 });
    g.rotateX(-Math.PI / 2); g.translate(0, y0, 0);
    return { geo: g, part };
  };
  cp.push(flatD(D, 0.0, P.GRATE));
  cp.push(slabD(D, -0.21, 0.2, P.STEEL));
  cp.push(slabD(dShape(THREE, 0.95, 0.95), -0.66, 0.03, P.PAINT));
  cp.push({ geo: new THREE.CylinderGeometry(R, 0.95, 0.45, 48, 1, true, Math.PI / 2, Math.PI), matrix: xform(THREE, { y: -0.435 }), part: P.STEEL });
  cp.push(boxPart(THREE, 2.3, 0.45, 1.0, 0, -0.435, 0.5, P.PAINT));
  // kick band + top band
  cp.push({ geo: new THREE.CylinderGeometry(R + 0.012, R + 0.012, 0.16, 64, 1, true, Math.PI / 2, Math.PI), matrix: xform(THREE, { y: 0.06 }), part: P.STEEL });
  for (const sx of [-1, 1]) cp.push(boxPart(THREE, 0.024, 0.16, BACK, sx * (R + 0.012), 0.06, BACK / 2, P.STEEL));
  cp.push(slabD(D, CEIL, 0.22, P.STEEL));
  cp.push(slabD(dShape(THREE, R + 0.08, BACK + 0.07), CEIL + 0.22, 0.06, P.PAINT));
  // ceiling LED ring + downlights
  const ring = new THREE.TorusGeometry(1.1, 0.016, 6, 72, Math.PI); ring.rotateX(-Math.PI / 2);
  cp.push({ geo: ring, matrix: xform(THREE, { y: CEIL - 0.015 }), part: P.LED });
  for (const sx of [-1.1, 1.1]) cp.push(rod(THREE, V(sx, CEIL - 0.015, 0), V(sx, CEIL - 0.015, 0.95), 0.016, P.LED, 6));
  for (const [dx, dz] of [[0, -0.55], [0, 0.1], [-0.55, 0.55], [0.55, 0.55]]) {
    const c = new THREE.CircleGeometry(0.065, 18); c.rotateX(Math.PI / 2);
    cp.push({ geo: c, matrix: xform(THREE, { x: dx, y: CEIL - 0.004, z: dz }), part: P.LED });
  }
  // mullions: keep the centre of the front glass clear
  for (const th of mullions) {
    cp.push({ geo: new THREE.BoxGeometry(0.045, 2.3, 0.07), matrix: xform(THREE, { x: R * Math.sin(th), y: 1.27, z: R * Math.cos(th), ry: th }), part: P.STEEL });
  }
  for (const sx of [-1, 1]) cp.push(boxPart(THREE, 0.06, 2.3, 0.06, sx * R, 1.27, BACK, P.STEEL));
  // handrail
  const rail = new THREE.TorusGeometry(1.17, 0.022, 8, 72, Math.PI); rail.rotateX(-Math.PI / 2);
  cp.push({ geo: rail, matrix: xform(THREE, { y: 1.0 }), part: P.STEEL });
  for (const sx of [-1.17, 1.17]) cp.push(rod(THREE, V(sx, 1.0, 0), V(sx, 1.0, 0.95), 0.022, P.STEEL, 10));
  for (let i = 0; i < 5; i++) {
    const th = Math.PI / 2 + (Math.PI * (i + 0.5)) / 5;
    const s = Math.sin(th), c = Math.cos(th);
    cp.push(rod(THREE, V(1.17 * s, 1.0, 1.17 * c), V(1.295 * s, 1.0, 1.295 * c), 0.011, P.STEEL, 6));
  }
  for (const sx of [-1, 1]) cp.push(rod(THREE, V(sx * 1.17, 1.0, 0.6), V(sx * 1.295, 1.0, 0.6), 0.011, P.STEEL, 6));
  // back wall, doors, console
  cp.push(boxPart(THREE, 2.6, CEIL, 0.06, 0, CEIL / 2, BACK + 0.03, P.STEEL));
  cp.push(boxPart(THREE, 0.96, 2.08, 0.02, 0, 1.06, BACK - 0.008, P.DOOR));
  for (const sx of [-0.505, 0.505]) cp.push(boxPart(THREE, 0.05, 2.12, 0.03, sx, 1.06, BACK - 0.012, P.TRIM));
  cp.push(boxPart(THREE, 1.06, 0.05, 0.03, 0, 2.12, BACK - 0.012, P.TRIM));
  cp.push(boxPart(THREE, 0.28, 0.6, 0.025, -0.88, 1.2, BACK - 0.0125, P.TRIM));
  for (let i = 0; i < 3; i++) {
    cp.push({ geo: new THREE.CylinderGeometry(0.026, 0.026, 0.014, 16), matrix: xform(THREE, { x: -0.88, y: 0.95 + i * 0.085, z: BACK - 0.03, rx: Math.PI / 2 }), part: P.BUTTON });
  }
  // sling, crosshead and guide shoes (outside, behind the back wall)
  for (const sx of [-0.62, 0.62]) {
    cp.push(boxPart(THREE, 0.1, 3.4, 0.1, sx, 1.15, 1.2, P.PAINT));
    for (const sy of [-0.45, 2.75]) cp.push(boxPart(THREE, 0.14, 0.22, 0.12, sx, sy, 1.31, P.TRIM));
  }
  cp.push(boxPart(THREE, 1.5, 0.2, 0.1, 0, 2.9, 1.2, P.PAINT));
  const cabinMesh = new THREE.Mesh(mergeParts(THREE, cp), cabinM.mat);
  cabinMesh.frustumCulled = false;
  cabin.add(cabinMesh);

  // glass: curved front + flat sides
  const gp = [];
  gp.push({ geo: new THREE.CylinderGeometry(R, R, CEIL - 0.12, 72, 1, true, Math.PI / 2, Math.PI), matrix: xform(THREE, { y: 0.12 + (CEIL - 0.12) / 2 }), part: 0 });
  for (const sx of [-1, 1]) {
    gp.push({ geo: new THREE.PlaneGeometry(BACK, CEIL - 0.12), matrix: xform(THREE, { x: sx * R, y: 0.12 + (CEIL - 0.12) / 2, z: BACK / 2, ry: sx * Math.PI / 2 }), part: 0 });
  }
  const glass = new THREE.Mesh(mergeParts(THREE, gp), glassM.mat);
  glass.renderOrder = 2;
  glass.frustumCulled = false;
  cabin.add(glass);

  // console display (CanvasTexture redrawn only when level / direction changes)
  const canvas = document.createElement('canvas');
  canvas.width = 256; canvas.height = 160;
  const g2 = canvas.getContext('2d');
  const tex = new THREE.CanvasTexture(canvas);
  const consoleMat = new THREE.ShaderMaterial({ uniforms: { uMap: { value: tex }, uNight: shared.uNight }, vertexShader: CONSOLE_VERT, fragmentShader: CONSOLE_FRAG });
  const disp = new THREE.Mesh(new THREE.PlaneGeometry(0.22, 0.1375), consoleMat);
  disp.rotation.y = Math.PI;
  disp.position.set(-0.88, 1.36, BACK - 0.026);
  cabin.add(disp);
  function drawConsole(level, dir) {
    g2.fillStyle = '#05080c'; g2.fillRect(0, 0, 256, 160);
    g2.fillStyle = '#0c1420'; g2.fillRect(8, 8, 240, 144);
    g2.fillStyle = '#7aa2ff'; g2.font = '600 17px system-ui, sans-serif'; g2.textBaseline = 'top';
    g2.fillText('COLOSSEO · LIFT', 20, 16);
    g2.fillStyle = '#ffd38a'; g2.font = '700 78px system-ui, sans-serif';
    g2.fillText(`L${level + 1}`, 20, 40);
    g2.fillStyle = dir ? '#9fe6c9' : '#3a4a5c';
    g2.beginPath();
    if (dir > 0) { g2.moveTo(200, 52); g2.lineTo(230, 100); g2.lineTo(170, 100); } else if (dir < 0) { g2.moveTo(200, 108); g2.lineTo(230, 60); g2.lineTo(170, 60); } else { g2.arc(200, 80, 12, 0, Math.PI * 2); }
    g2.fill();
    g2.fillStyle = '#a2a6ad'; g2.font = '600 15px system-ui, sans-serif';
    g2.fillText(LEVEL_NAMES[level] || '', 20, 124);
    for (let i = 0; i < 3; i++) { g2.fillStyle = i === level ? '#ffd38a' : '#26303c'; g2.fillRect(176 + i * 22, 128, 16, 8); }
    tex.needsUpdate = true;
  }

  // ---------------------------------------------------------------- moving rigging
  const unitCables = (pts, r) => {
    const parts = pts.map(([px, pz]) => rod(THREE, V(px, 0, pz), V(px, 1, pz), r, P.STEEL, 5));
    return new THREE.Mesh(mergeParts(THREE, parts), frameM.mat);
  };
  const cabinCables = unitCables([[-0.24, 1.2], [-0.08, 1.2], [0.08, 1.2], [0.24, 1.2]], 0.012);
  const cwCables = unitCables([[2.02, 2.2], [2.02, 2.3]], 0.011);
  const cw = new THREE.Mesh(mergeParts(THREE, [boxPart(THREE, 0.24, 2.2, 0.3, 0, 0, 0, P.CWT)]), frameM.mat);
  for (const m of [cabinCables, cwCables, cw]) { m.frustumCulled = false; group.add(m); }

  // Avatar anchor: front-left of the cabin, turned to face the cabin eye.
  const anchor = new THREE.Object3D();
  anchor.name = 'companion-anchor';
  anchor.position.set(-0.55, 0, -0.55);
  anchor.rotation.y = 0.58;
  cabin.add(anchor);
  const eyeLocal = new THREE.Vector3(0.15, 1.58, 0.72);

  // CPU twin of the shader's analytic cabin shadow (for avatar / VRM lights).
  const _p = new THREE.Vector3();
  function roofShade(worldPos, sunDir) {
    if (sunDir.y < 0.015) return 1;
    _p.copy(worldPos); cabin.worldToLocal(_p);
    if (_p.y > 2.4 || _p.y < -0.05) return 1;
    const t = (CEIL - _p.y) / sunDir.y;
    const qx = _p.x + sunDir.x * t, qz = _p.z + sunDir.z * t;
    const inRoof = (qz <= 0 && Math.hypot(qx, qz) < R + 0.06) || (qz > 0 && qz < BACK + 0.05 && Math.abs(qx) < R + 0.06);
    let s = inRoof ? 0 : 1;
    if (s && sunDir.z > 0.01) {
      const tw = (BACK - _p.z) / sunDir.z;
      const hy = _p.y + sunDir.y * tw, hx = _p.x + sunDir.x * tw;
      if (tw > 0 && hy < CEIL && Math.abs(hx) < R) s = 0;
    }
    return s;
  }

  const yMin = levels[0], yMax = levels[levels.length - 1];
  function setHeight(y) {
    y = Math.min(yMax, Math.max(yMin, y));
    cabin.position.y = y;
    const ct = y + 3.0;
    cabinCables.position.y = ct;
    cabinCables.scale.y = Math.max(0.01, HEAD - ct);
    const cwY = Math.min(HEAD - 1.5, Math.max(baseY + 1.5, yMin + yMax - y + 2));
    cw.position.set(2.02, cwY, 2.25);
    const cwTop = cwY + 1.1;
    cwCables.position.y = cwTop;
    cwCables.scale.y = Math.max(0.01, HEAD - cwTop);
  }

  let lastLevel = -1, lastDir = 99;
  function update(dt, t, ctx = {}) {
    if (ctx.elevY !== undefined) setHeight(ctx.elevY);
    const y = cabin.position.y;
    let li = 0, best = Infinity;
    levels.forEach((L, i) => { const d = Math.abs(L - y); if (d < best) { best = d; li = i; } });
    const dir = best > 0.06 ? Math.sign(ctx.dir || 0) : 0;
    if (li !== lastLevel || dir !== lastDir) { drawConsole(li, dir); lastLevel = li; lastDir = dir; }
    u.uLevelSel.value = ctx.targetLevel ?? li;
  }

  setHeight(levels[0]);
  update(0, 0, { elevY: levels[0], dir: 0 });
  return { group, cabin, anchor, eyeLocal, levels, setHeight, update, roofShade };
}
