// Companion: a hand-modelled anime stand-in bust at a standing desk, toon
// shaded from the same shared sun / sky uniforms as the world (so it always
// matches the time of day), with SDF anime eyes, an "angel ring" hair sheen
// and inverted-hull outlines. Real local .vrm files load through the bundled
// companion runtime and are lit by matched three.js lights (MToon).
import { COMMON, NOISE } from './glsl.mjs';
import { mergeParts } from './geom.mjs';

export const AVATAR_LAYER = 2;

const TOON_VERT = /* glsl */ `
varying vec3 vLocal; varying vec3 vWorld; varying vec3 vNormal;
void main(){
  vLocal = position;
  vec4 wp = modelMatrix * vec4(position, 1.0);
  vWorld = wp.xyz;
  vNormal = normalize(mat3(modelMatrix) * normal);
  gl_Position = projectionMatrix * viewMatrix * wp;
}`;

const TOON_FRAG = COMMON + NOISE + /* glsl */ `
uniform vec3 uBase; uniform vec3 uShade; uniform float uKind;
uniform float uLit; uniform vec3 uScreenPos; uniform vec3 uScreenCol;
uniform vec3 uIntPos; uniform vec3 uIntCol; uniform vec3 uHeadFwd;
uniform float uBlink; uniform vec2 uLook; uniform vec3 uEyeCol; uniform vec3 uSheen;
varying vec3 vLocal; varying vec3 vWorld; varying vec3 vNormal;

float aaStep(float d, float aa){ return 1.0 - smoothstep(-aa, aa, d); }   // 1 inside (d<0)

// Anime eye in head-local XY. side = +1 / -1. Returns rgb in .xyz, coverage in .w
vec4 animeEye(vec2 p, float side, float aa){
  vec2 c = vec2(side * 0.037, -0.008);
  vec2 hs = vec2(0.0175, 0.0195);
  vec2 q = (p - c); q.x *= side;                 // +x = outer corner
  vec2 e = q / hs;
  float open = clamp(1.0 - uBlink, 0.0, 1.0);
  float a = aa / hs.x;
  vec4 outc = vec4(0.0);
  if (open < 0.18) {
    // closed: soft downward arc + lash flick
    float d = abs(length(e - vec2(0.0, 1.05)) - 1.4) - 0.09;
    float m = aaStep(d, a) * step(-1.05, e.x) * step(e.x, 1.15) * step(e.y, 0.2);
    return vec4(vec3(0.07, 0.04, 0.06), m);
  }
  vec2 eo = vec2(e.x, (e.y + 1.0) / open - 1.0);
  float shapeD = length(vec2(eo.x * (eo.y > 0.0 ? 1.0 : 1.08), eo.y)) - 1.0;
  float inside = aaStep(shapeD, a);
  // sclera with lid shadow
  vec3 col = mix(vec3(1.0, 0.99, 1.0), vec3(0.62, 0.66, 0.86), smoothstep(0.05, 0.85, eo.y));
  // iris
  vec2 ic = vec2(uLook.x * side * 0.38 - 0.04, -0.06 + uLook.y * 0.28);
  vec2 iq = (eo - ic) / vec2(0.74, 0.88);
  float ir = length(iq);
  float iris = aaStep(ir - 1.0, a * 1.4);
  vec3 icol = mix(uEyeCol * 1.35 + 0.06, uEyeCol * 0.22, smoothstep(-0.9, 0.7, iq.y));
  icol = mix(icol, uEyeCol * 0.12, smoothstep(0.78, 1.0, ir));            // limbal ring
  icol += uEyeCol * 0.5 * smoothstep(0.2, 0.9, -iq.y) * (1.0 - smoothstep(0.55, 0.95, ir)); // lower glow
  float pupil = aaStep(length(iq / vec2(0.36, 0.44)) - 1.0, a * 2.0);
  icol = mix(icol, uEyeCol * 0.06, pupil * 0.9);
  col = mix(col, icol, iris);
  // highlights (fixed upper-left in screen space, so un-mirror x)
  vec2 sq = e * vec2(side, 1.0);
  float h1 = aaStep(length((sq - vec2(-0.3, 0.32)) / vec2(0.27, 0.31)) - 1.0, a * 3.0);
  float h2 = aaStep(length((sq - vec2(0.28, -0.42)) / vec2(0.12, 0.12)) - 1.0, a * 6.0);
  col = mix(col, vec3(1.25), max(h1, h2 * 0.9) * iris);
  // upper lash line (thick at outer end, with a flick)
  float lashBand = smoothstep(-0.16, -0.02, shapeD) * aaStep(shapeD - mix(0.14, 0.28, smoothstep(-0.6, 1.0, eo.x)), a);
  float lash = lashBand * smoothstep(0.05, 0.3, eo.y);
  vec2 fl = e - vec2(1.08, 0.38);
  float flick = aaStep(abs(fl.y - fl.x * 0.55) - 0.08 * (1.0 - clamp(fl.x / 0.32, 0.0, 1.0)), a) * step(0.0, fl.x) * step(fl.x, 0.32);
  float lower = smoothstep(-0.05, 0.0, shapeD) * aaStep(shapeD - 0.07, a) * step(eo.y, -0.45) * step(0.05, eo.x);
  float dbl = aaStep(abs(length(e * vec2(0.95, 1.0) - vec2(0.0, -0.25)) - 1.48) - 0.035, a) * step(0.35, e.y) * step(abs(e.x), 0.9) * open;
  float lashM = max(max(lash, flick * open), lower * 0.7);
  vec3 lashCol = vec3(0.06, 0.035, 0.05);
  col = mix(col, lashCol, lashM);
  float cov = max(inside, max(lashM, dbl * 0.55));
  col = mix(col, lashCol * 1.6, dbl * (1.0 - inside) * 0.55 / max(cov, 1e-3));
  return vec4(col, cov);
}

vec3 faceDetail(vec3 skin, vec2 p, float aa){
  vec3 col = skin;
  // blush with hatch lines
  for (int i = 0; i < 2; i++){
    float s = i == 0 ? -1.0 : 1.0;
    vec2 b = (p - vec2(s * 0.051, -0.034)) / vec2(0.017, 0.0075);
    float bl = 1.0 - smoothstep(0.3, 1.0, length(b));
    float hatch = aaStep(abs(fract((b.x * 0.9 + b.y * 0.55) * 1.6) - 0.5) - 0.09, 0.08) * (1.0 - smoothstep(0.5, 0.9, length(b)));
    col = mix(col, vec3(1.0, 0.55, 0.55) * skin, bl * mix(0.42, 0.18, uStylize) + hatch * 0.25 * (1.0 - uStylize));
  }
  // nose hint + mouth
  float nose = aaStep(length((p - vec2(0.003, -0.037)) / vec2(0.0018, 0.0035)) - 1.0, aa * 120.0);
  col = mix(col, skin * vec3(0.78, 0.62, 0.6), nose * 0.7);
  vec2 m = p - vec2(0.0, -0.053);
  float ang = atan(m.y, m.x);
  float mouth = aaStep(abs(length(m) - 0.0105) - 0.0007, aa) * step(-2.55, ang) * step(ang, -0.6);
  col = mix(col, vec3(0.45, 0.17, 0.17), mouth);
  // eyebrows (mostly under the bangs)
  for (int i = 0; i < 2; i++){
    float s = i == 0 ? -1.0 : 1.0;
    vec2 bq = p - vec2(s * 0.039, 0.035); bq.x *= s;
    float br = aaStep(abs(length(bq - vec2(0.0, -0.03)) - 0.03) - 0.0009 * (1.2 - bq.x / 0.016), aa) * step(abs(bq.x), 0.015);
    col = mix(col, vec3(0.16, 0.12, 0.2), br);
  }
  for (int i = 0; i < 2; i++){
    vec4 eye = animeEye(p, i == 0 ? -1.0 : 1.0, aa);
    col = mix(col, eye.rgb, eye.w);
  }
  return col;
}

vec3 toon(vec3 base, vec3 shade, vec3 n, vec3 v, float soft){
  float ndl = dot(n, uSunDir);
  float t = smoothstep(-0.03 - soft, 0.07 + soft, ndl);
  t = mix(t, clamp(ndl * 0.5 + 0.5, 0.0, 1.0) * clamp(ndl * 4.0 + 0.6, 0.0, 1.0), uStylize * 0.6) * uLit;
  vec3 amb = mix(uAmbientGround, uAmbientSky, clamp(n.y * 0.5 + 0.5, 0.0, 1.0));
  vec3 alb = mix(mix(shade, base, uStylize * 0.5), base, t);
  vec3 col = alb * amb * mix(uShadowTint, vec3(1.0), 0.5 + 0.5 * uStylize) + base * uSunColor * t;
  // backlit rim (strong at golden hour) + sky rim
  float nv = clamp(dot(n, v), 0.0, 1.0);
  float back = clamp(dot(-v, uSunDir) * 0.8 + 0.3, 0.0, 1.0) * uLit;
  float rim = smoothstep(0.6, 0.78, 1.0 - nv);
  rim = mix(rim, pow(1.0 - nv, 3.0), uStylize);
  col += base * (uSunColor * back * 0.55 + uAmbientSky * 0.5) * rim * clamp(n.y + 0.6, 0.0, 1.0);
  // laptop screen glow + interior lamp
  vec3 ls = uScreenPos - vWorld; float ld = length(ls);
  col += base * uScreenCol * clamp(dot(n, ls / ld), 0.0, 1.0) / (1.0 + ld * ld * 60.0);
  vec3 li = uIntPos - vWorld; float lid = length(li);
  col += base * uIntCol * (0.3 + 0.7 * clamp(dot(n, li / lid), 0.0, 1.0)) / (1.0 + lid * lid * 0.8);
  return col;
}

void main(){
  vec2 fw2 = fwidth(vLocal.xy);
  float aa = max(fw2.x, fw2.y) * 0.75;
  vec3 n = normalize(vNormal); n = gl_FrontFacing ? n : -n;
  vec3 v = normalize(cameraPosition - vWorld);
  int k = int(uKind + 0.5);
  vec3 base = uBase, shade = uShade;
  vec3 col;
  if (k == 3) {
    // face: soften the normal toward head-forward so the face reads flat-lit
    vec3 fn = normalize(mix(n, uHeadFwd, 0.55));
    vec3 skin = faceDetail(base, vLocal.xy, aa);
    vec3 skinS = faceDetail(shade, vLocal.xy, aa);
    float front = smoothstep(0.035, 0.065, vLocal.z);
    col = toon(mix(base, skin, front), mix(shade, skinS, front), fn, v, 0.04);
  } else if (k == 1) {
    vec3 d = normalize(vLocal - vec3(0.0, 0.006, -0.008));
    float az = atan(d.x, d.z);
    float zig = abs(fract(az * 2.6) - 0.5) * 0.09;
    float band = 1.0 - smoothstep(0.022, 0.04, abs(d.y - 0.6 + zig));
    band *= smoothstep(-0.2, 0.5, dot(n, v)) * (1.0 - smoothstep(0.75, 0.95, abs(az) / 3.1416));
    col = toon(base, shade, n, v, 0.0);
    vec3 amb = mix(uAmbientGround, uAmbientSky, 0.7);
    // sheen is tinted by the hair colour so the ring reads as gloss, not a white stripe
    vec3 sheenTint = uSheen * mix(vec3(1.0), base * 2.2, 0.55);
    col += sheenTint * band * (uSunColor * 0.15 * uLit + amb * 0.3) * mix(1.0, 0.5, uStylize);
    // darker underside / nape
    col *= mix(0.72, 1.0, smoothstep(-0.25, 0.02, d.y));
  } else if (k == 2) {
    // knit cardigan with rib texture + V-neck shirt + buttons (anchor-local)
    float rib = 0.9 + 0.1 * smoothstep(0.3, 0.7, abs(fract(atan(vLocal.x, vLocal.z) * 30.0) - 0.5) * 2.0);
    rib = mix(rib, 1.0, smoothstep(0.0008, 0.003, aa));
    vec3 b = base * rib, s = shade * rib;
    float vneck = step(0.0, vLocal.z) * aaStep(abs(vLocal.x) - (vLocal.y - 1.16) * 0.42, aa) * step(1.16, vLocal.y);
    b = mix(b, vec3(0.95, 0.96, 1.0), vneck); s = mix(s, vec3(0.70, 0.73, 0.86), vneck);
    float btn = 0.0;
    for (int i = 0; i < 3; i++){ btn = max(btn, aaStep(length(vec2(vLocal.x, vLocal.y - 1.13 + float(i) * 0.06)) - 0.0055, aa)); }
    btn *= step(0.0, vLocal.z);
    b = mix(b, vec3(0.42, 0.30, 0.22), btn); s = mix(s, vec3(0.25, 0.18, 0.14), btn);
    col = toon(b, s, n, v, 0.02);
  } else if (k == 6) {
    // neck: anime chin shadow
    float sh = smoothstep(1.405, 1.385, vLocal.y + abs(vLocal.x) * 0.4);
    col = mix(toon(shade, shade, n, v, 0.02), toon(base, shade, n, v, 0.02), sh);
  } else if (k == 7) {
    // walnut desk top
    float g = fbm2(vec2(vLocal.x * 3.0, vLocal.z * 40.0));
    vec3 wood = base * (0.78 + 0.4 * g);
    col = toon(wood, wood * 0.62, n, v, 0.0);
    vec3 h = normalize(uSunDir + v);
    col += uSunColor * pow(clamp(dot(n, h), 0.0, 1.0), 60.0) * 0.25 * uLit;
  } else if (k == 8) {
    // anodised aluminium
    col = toon(base, shade, n, v, 0.0);
    vec3 r = reflect(-v, n);
    col += mix(uAmbientGround, uSkyHorizon, smoothstep(-0.2, 0.3, r.y)) * 0.18;
    vec3 h = normalize(uSunDir + v);
    col += uSunColor * smoothstep(0.92, 0.97, dot(n, h)) * 0.8 * uLit;
  } else {
    col = toon(base, shade, n, v, 0.02);
  }
  gl_FragColor = vec4(col, 1.0);
}`;

const OUTLINE_VERT = /* glsl */ `
uniform float uWidth; uniform float uStylize;
void main(){
  vec4 wp = modelMatrix * vec4(position, 1.0);
  vec3 n = normalize(mat3(modelMatrix) * normal);
  float dist = length(cameraPosition - wp.xyz);
  wp.xyz += n * uWidth * clamp(dist, 0.4, 8.0) * (1.0 - 0.65 * uStylize);
  gl_Position = projectionMatrix * viewMatrix * wp;
}`;
const OUTLINE_FRAG = /* glsl */ `
uniform vec3 uColor; uniform vec3 uAmbientSky; uniform vec3 uSunColor; uniform float uLit;
void main(){ gl_FragColor = vec4(uColor * (uAmbientSky * 0.8 + uSunColor * 0.12 * uLit + 0.02), 1.0); }`;

const SCREEN_VERT = /* glsl */ `
varying vec2 vUv;
void main(){ vUv = uv; gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0); }`;
const SCREEN_FRAG = /* glsl */ `
uniform sampler2D uMap; uniform float uMode; uniform float uNight; varying vec2 vUv;
void main(){
  if (uMode < 0.5) {
    vec3 c = pow(texture2D(uMap, vec2(vUv.x, mix(0.1667, 1.0, vUv.y))).rgb, vec3(2.2));
    gl_FragColor = vec4(c * (1.3 + 1.2 * uNight), 1.0);
  } else {
    float m = texture2D(uMap, vec2(mix(0.4375, 0.5625, vUv.x), mix(0.0, 0.1667, vUv.y))).r;
    if (m < 0.4) discard;
    gl_FragColor = vec4(vec3(0.75, 0.85, 1.0) * (0.8 + 2.5 * uNight), 1.0);
  }
}`;

function srgb(THREE, hex) {
  const c = new THREE.Color(hex); // three converts hex (sRGB) into linear working space
  return new THREE.Vector3(c.r, c.g, c.b);
}

// Tapered elliptical tube along a Catmull-Rom curve. Thickness runs along the
// direction away from `center` (so hair strands lie on the scalp), width across.
function taperTube(THREE, pts, { segs = 18, radial = 8, w0 = 0.01, w1 = 0.0006, t0 = 0.004, t1 = 0.0004, center = null, power = 1 } = {}) {
  const curve = new THREE.CatmullRomCurve3(pts);
  const P = [], N = [], I = [];
  const T = new THREE.Vector3(), A = new THREE.Vector3(), B = new THREE.Vector3(), q = new THREE.Vector3();
  for (let i = 0; i <= segs; i++) {
    const s = i / segs;
    const c = curve.getPoint(s);
    curve.getTangent(s, T);
    if (center) A.subVectors(c, center); else A.set(0, 0, 1);
    A.addScaledVector(T, -A.dot(T)).normalize();
    B.crossVectors(T, A).normalize();
    const f = Math.pow(1 - s, power);
    const w = w1 + (w0 - w1) * f, th = t1 + (t0 - t1) * f;
    for (let j = 0; j < radial; j++) {
      const a = (j / radial) * Math.PI * 2, ca = Math.cos(a), sa = Math.sin(a);
      q.copy(c).addScaledVector(A, ca * th).addScaledVector(B, sa * w);
      P.push(q.x, q.y, q.z);
      q.set(0, 0, 0).addScaledVector(A, ca / th).addScaledVector(B, sa / w).normalize();
      N.push(q.x, q.y, q.z);
    }
  }
  for (let i = 0; i < segs; i++) for (let j = 0; j < radial; j++) {
    const a = i * radial + j, b = i * radial + ((j + 1) % radial), c = a + radial, d = b + radial;
    I.push(a, b, c, b, d, c);
  }
  const g = new THREE.BufferGeometry();
  g.setAttribute('position', new THREE.Float32BufferAttribute(P, 3));
  g.setAttribute('normal', new THREE.Float32BufferAttribute(N, 3));
  g.setIndex(I);
  return g;
}

function between(THREE, geo, a, b) {
  const d = new THREE.Vector3().subVectors(b, a);
  const q = new THREE.Quaternion().setFromUnitVectors(new THREE.Vector3(0, 1, 0), d.clone().normalize());
  geo.applyMatrix4(new THREE.Matrix4().compose(a.clone().add(b).multiplyScalar(0.5), q, new THREE.Vector3(1, 1, 1)));
  return geo;
}

export function createAvatar(THREE, shared, runtime) {
  const V = (x, y, z) => new THREE.Vector3(x, y, z);
  const root = new THREE.Group(); root.name = 'companion';
  const standin = new THREE.Group(); standin.name = 'standin';
  root.add(standin);

  const au = {
    ...shared,
    uLit: { value: 1 }, uScreenPos: { value: V(0, 1.2, 0.3) }, uScreenCol: { value: V(0.3, 0.45, 0.8) },
    uIntPos: { value: V(0, 2.3, 0) }, uIntCol: { value: V(0, 0, 0) }, uHeadFwd: { value: V(0, 0, 1) },
    uBlink: { value: 0 }, uLook: { value: new THREE.Vector2() },
    uEyeCol: { value: srgb(THREE, '#f0a23a') }, uSheen: { value: srgb(THREE, '#9db4ff') },
  };
  const outlines = [];
  function toonMat(kind, baseHex, shadeHex, side = THREE.FrontSide) {
    return new THREE.ShaderMaterial({
      uniforms: { ...au, uBase: { value: srgb(THREE, baseHex) }, uShade: { value: srgb(THREE, shadeHex) }, uKind: { value: kind } },
      vertexShader: TOON_VERT, fragmentShader: TOON_FRAG, side,
    });
  }
  function outlineMat(hex, width = 0.0017) {
    return new THREE.ShaderMaterial({
      uniforms: { uWidth: { value: width }, uColor: { value: srgb(THREE, hex) }, uStylize: shared.uStylize, uAmbientSky: shared.uAmbientSky, uSunColor: shared.uSunColor, uLit: au.uLit },
      vertexShader: OUTLINE_VERT, fragmentShader: OUTLINE_FRAG, side: THREE.BackSide,
    });
  }
  function add(parent, geo, mat, outline) {
    const m = new THREE.Mesh(geo, mat);
    m.frustumCulled = false;
    parent.add(m);
    if (outline) {
      const o = new THREE.Mesh(geo, outline);
      o.frustumCulled = false;
      parent.add(o);
      outlines.push(o);
    }
    return m;
  }

  const M = {
    skin: toonMat(0, '#ffe5d6', '#eeb0a3'),
    face: toonMat(3, '#ffe5d6', '#f0b6a8'),
    neck: toonMat(6, '#ffe5d6', '#e7a89c'),
    hair: toonMat(1, '#2e3150', '#181a30', THREE.DoubleSide),
    cardigan: toonMat(2, '#efe5d3', '#c2b2b6'),
    shirt: toonMat(4, '#fbfbff', '#c4c8e0'),
    ribbon: toonMat(5, '#7aa2ff', '#4560c4'),
    wood: toonMat(7, '#6e4a31', '#3e281c'),
    alu: toonMat(8, '#c9cdd4', '#868b98'),
    graphite: toonMat(9, '#2a2d33', '#16181c'),
  };
  const O = { skin: outlineMat('#7a3f38'), hair: outlineMat('#0d0e1c', 0.002), cloth: outlineMat('#4a3a40'), dark: outlineMat('#101015') };

  // ------------------------------------------------------------ body
  const torsoPts = [[0.112, 0.95], [0.118, 1.02], [0.127, 1.1], [0.137, 1.17], [0.142, 1.225], [0.139, 1.27], [0.124, 1.305], [0.092, 1.338], [0.052, 1.356], [0.001, 1.362]]
    .map(([r, y]) => new THREE.Vector2(r, y));
  const torso = new THREE.LatheGeometry(torsoPts, 40);
  torso.scale(1.32, 1, 0.78);
  torso.computeVertexNormals();
  const body = new THREE.Group(); standin.add(body);
  add(body, torso, M.cardigan, O.cloth);
  add(body, new THREE.CylinderGeometry(0.035, 0.041, 0.12, 20).translate(0, 1.375, 0.004), M.neck, O.skin);
  const collar = new THREE.TorusGeometry(0.05, 0.011, 8, 28); collar.rotateX(Math.PI / 2); collar.scale(1.05, 1, 0.92); collar.translate(0, 1.345, 0.006);
  add(body, collar, M.shirt, O.cloth);
  for (const s of [-1, 1]) {
    const flap = new THREE.ConeGeometry(0.022, 0.05, 3); flap.scale(1, 1, 0.3);
    flap.applyMatrix4(new THREE.Matrix4().makeRotationZ(s * 2.6));
    flap.translate(s * 0.024, 1.322, 0.062);
    add(body, flap, M.shirt, O.cloth);
  }
  // ribbon bow
  for (const s of [-1, 1]) {
    const lobe = new THREE.SphereGeometry(0.016, 14, 10); lobe.scale(1.25, 0.75, 0.45);
    lobe.translate(s * 0.019, 1.318, 0.084);
    add(body, lobe, M.ribbon, O.cloth);
    const tail = new THREE.ConeGeometry(0.008, 0.04, 6); tail.scale(1.4, 1, 0.5); tail.rotateZ(Math.PI + s * 0.35);
    tail.translate(s * 0.009, 1.292, 0.083);
    add(body, tail, M.ribbon, O.cloth);
  }
  add(body, new THREE.SphereGeometry(0.008, 10, 8).scale(1, 1, 0.6).translate(0, 1.318, 0.089), M.ribbon, null);
  // arms resting on the laptop
  const hands = [];
  for (const s of [-1, 1]) {
    const sh = V(s * 0.17, 1.29, -0.005), el = V(s * 0.2, 1.085, 0.05), wr = V(s * 0.12, 1.08, 0.215);
    add(body, between(THREE, new THREE.CapsuleGeometry(0.037, sh.distanceTo(el), 6, 14), sh, el), M.cardigan, O.cloth);
    add(body, between(THREE, new THREE.CapsuleGeometry(0.032, el.distanceTo(wr), 6, 14), el, wr), M.cardigan, O.cloth);
    const hand = new THREE.Group(); body.add(hand);
    const hg = new THREE.SphereGeometry(0.03, 16, 12); hg.scale(0.85, 0.45, 1.25); hg.translate(s * 0.108, 1.077, 0.25);
    add(hand, hg, M.skin, O.skin);
    hands.push(hand);
  }

  // ------------------------------------------------------------ head
  const head = new THREE.Group(); head.position.set(0, 1.47, 0.006);
  standin.add(head);
  const hg = new THREE.SphereGeometry(0.1, 56, 40);
  {
    const p = hg.attributes.position;
    for (let i = 0; i < p.count; i++) {
      let x = p.getX(i), y = p.getY(i) * 1.08, z = p.getZ(i);
      if (y < 0) {
        const k = Math.pow(-y / 0.108, 1.6);
        x *= 1 - 0.34 * k; z *= 1 - 0.12 * k;
        if (z > 0) z += 0.012 * k * (z / 0.1);
      }
      if (z > 0.06) z = 0.06 + (z - 0.06) * 0.72;
      if (z < 0) z *= 1.06;
      p.setXYZ(i, x, y, z);
    }
    hg.computeVertexNormals();
  }
  add(head, hg, M.face, O.skin);

  const HC = V(0, 0.006, -0.008);
  const capR = V(0.107, 0.118, 0.112);
  const surf = (phi, y, k = 1, out = 0.004) => {
    const s = Math.sqrt(Math.max(0, 1 - ((y - HC.y) / capR.y) ** 2)) * k;
    const x = capR.x * s * Math.sin(phi), z = HC.z + capR.z * s * Math.cos(phi);
    const d = V(x, y - HC.y, z - HC.z).normalize().multiplyScalar(out);
    return V(x + d.x, y + d.y, z + d.z);
  };
  // hair cap (front opening for the face)
  {
    const sg = new THREE.SphereGeometry(1, 48, 32).toNonIndexed();
    const p = sg.attributes.position, n = sg.attributes.normal;
    const keepP = [], keepN = [];
    for (let i = 0; i < p.count; i += 3) {
      let cx = 0, cy = 0, cz = 0;
      for (let j = 0; j < 3; j++) { cx += p.getX(i + j); cy += p.getY(i + j); cz += p.getZ(i + j); }
      cx = cx / 3 * capR.x; cy = cy / 3 * capR.y + HC.y; cz = cz / 3 * capR.z + HC.z;
      if ((cz > -0.005 && cy < 0.045) || cy < -0.07) continue;
      for (let j = 0; j < 3; j++) {
        keepP.push(p.getX(i + j) * capR.x, p.getY(i + j) * capR.y + HC.y, p.getZ(i + j) * capR.z + HC.z);
        const nn = V(n.getX(i + j) / capR.x, n.getY(i + j) / capR.y, n.getZ(i + j) / capR.z).normalize();
        keepN.push(nn.x, nn.y, nn.z);
      }
    }
    const cap = new THREE.BufferGeometry();
    cap.setAttribute('position', new THREE.Float32BufferAttribute(keepP, 3));
    cap.setAttribute('normal', new THREE.Float32BufferAttribute(keepN, 3));
    add(head, cap, M.hair, O.hair);
  }
  // back hair falling behind the shoulders
  {
    const prof = [[0.105, 0.03], [0.113, -0.05], [0.121, -0.13], [0.13, -0.21], [0.137, -0.28], [0.14, -0.33]].map(([r, y]) => new THREE.Vector2(r, y));
    const bh = new THREE.LatheGeometry(prof, 56, Math.PI / 2 - 0.3, Math.PI + 0.6);
    const p = bh.attributes.position;
    for (let i = 0; i < p.count; i++) {
      let x = p.getX(i), y = p.getY(i), z = p.getZ(i);
      const phi = Math.atan2(x, z);
      if (y < -0.32) y += 0.03 * Math.abs(((phi * 3.2) % 1 + 1) % 1 - 0.5) * 2 - 0.012;
      const k = Math.max(0, -y - 0.1);
      z += HC.z - k * 0.42; x *= 1 - k * 0.55;
      p.setXYZ(i, x, y, z);
    }
    bh.computeVertexNormals();
    add(head, bh, M.hair, null);
  }
  // bangs + side locks
  const strands = [];
  const bangPhi = [-64, -48, -33, -18, -4, 10, 24, 39, 54, 66];
  bangPhi.forEach((deg, i) => {
    const phi = (deg * Math.PI) / 180;
    const tipY = [0.004, -0.004, 0.009, -0.002, 0.012, 0.0, 0.008, -0.004, 0.006, -0.002][i];
    const sw = phi * 0.08 + (i % 2 ? 0.06 : -0.04);
    strands.push(taperTube(THREE, [surf(phi * 0.8, 0.115, 1, 0.002), surf(phi * 0.95, 0.085, 1, 0.006), surf(phi + sw * 0.5, 0.045, 0.98, 0.006), surf(phi + sw, tipY, 0.88, 0.002)],
      { center: HC, w0: 0.019, t0: 0.0055, power: 0.75 }));
  });
  for (const s of [-1, 1]) {
    strands.push(taperTube(THREE, [surf(s * 1.3, 0.09, 1, 0.003), surf(s * 1.42, 0.03, 1.0, 0.006), surf(s * 1.46, -0.05, 0.97, 0.004), surf(s * 1.4, -0.125, 0.88, 0.002)],
      { center: HC, w0: 0.02, t0: 0.006, power: 0.7 }));
    strands.push(taperTube(THREE, [surf(s * 1.62, 0.08, 1, 0.003), surf(s * 1.72, 0.0, 1.02, 0.007), surf(s * 1.78, -0.1, 1.0, 0.006), surf(s * 1.74, -0.2, 0.95, 0.002)],
      { center: HC, w0: 0.026, t0: 0.007, power: 0.7 }));
    strands.push(taperTube(THREE, [surf(s * 1.95, 0.07, 1, 0.003), surf(s * 2.05, -0.02, 1.04, 0.008), surf(s * 2.1, -0.15, 1.0, 0.006), surf(s * 2.05, -0.26, 0.95, 0.002)],
      { center: HC, w0: 0.03, t0: 0.008, power: 0.7 }));
  }
  add(head, mergeParts(THREE, strands.map((geo) => ({ geo }))), M.hair, O.hair);
  // ahoge (separate so it can sway)
  const ahoge = new THREE.Group(); ahoge.position.set(0.004, 0.122, -0.012); head.add(ahoge);
  add(ahoge, taperTube(THREE, [V(0, 0, 0), V(0.006, 0.035, 0.008), V(0.018, 0.055, 0.035), V(0.03, 0.04, 0.058)], { w0: 0.007, t0: 0.0028, power: 0.8 }), M.hair, O.hair);
  // hairpin (two crossed bars in the accent blue)
  for (const r of [0.7, -0.7]) {
    const bar = new THREE.BoxGeometry(0.026, 0.005, 0.004); bar.rotateZ(r);
    bar.applyMatrix4(new THREE.Matrix4().makeRotationY(0.55));
    const pp = surf(0.62, 0.062, 1, 0.009);
    bar.translate(pp.x, pp.y, pp.z);
    add(head, bar, M.ribbon, O.dark);
  }

  // ------------------------------------------------------------ desk + laptop
  const desk = new THREE.Group(); standin.add(desk);
  add(desk, new THREE.BoxGeometry(0.62, 0.035, 0.42).translate(0, 1.0325, 0.2), M.wood, O.dark);
  add(desk, new THREE.BoxGeometry(0.075, 0.99, 0.075).translate(0, 0.5, 0.26), M.graphite, null);
  add(desk, new THREE.BoxGeometry(0.44, 0.025, 0.36).translate(0, 0.0125, 0.24), M.graphite, null);
  add(desk, new THREE.BoxGeometry(0.32, 0.016, 0.22).translate(0, 1.058, 0.215), M.alu, O.dark);
  const canvas = document.createElement('canvas'); canvas.width = 512; canvas.height = 384;
  const g2 = canvas.getContext('2d');
  const stex = new THREE.CanvasTexture(canvas);
  const scrU = { uMap: { value: stex }, uMode: { value: 0 }, uNight: shared.uNight };
  const lid = new THREE.Group(); lid.position.set(0, 1.066, 0.325); lid.rotation.x = 0.26; desk.add(lid);
  add(lid, new THREE.BoxGeometry(0.32, 0.21, 0.007).translate(0, 0.105, 0), M.alu, O.dark);
  const scr = new THREE.Mesh(new THREE.PlaneGeometry(0.296, 0.185), new THREE.ShaderMaterial({ uniforms: scrU, vertexShader: SCREEN_VERT, fragmentShader: SCREEN_FRAG }));
  scr.rotation.y = Math.PI; scr.position.set(0, 0.108, -0.0038); lid.add(scr);
  const logo = new THREE.Mesh(new THREE.PlaneGeometry(0.045, 0.045), new THREE.ShaderMaterial({ uniforms: { ...scrU, uMode: { value: 1 } }, vertexShader: SCREEN_VERT, fragmentShader: SCREEN_FRAG }));
  logo.position.set(0, 0.11, 0.0039); lid.add(logo);
  const screenLocal = V(0, 1.17, 0.3);

  const lines = Array.from({ length: 26 }, (_, i) => ({ ind: (i * 7) % 4, w: 60 + ((i * 97) % 220), c: ['#7aa2ff', '#e7e7e4', '#a2a6ad', '#9fe6c9', '#ffd38a'][(i * 3) % 5] }));
  function drawScreen(t) {
    g2.fillStyle = '#101216'; g2.fillRect(0, 0, 512, 320);
    g2.fillStyle = '#1e2024'; g2.fillRect(0, 0, 512, 28);
    ['#ff7a7a', '#ffd38a', '#9fe6c9'].forEach((c, i) => { g2.fillStyle = c; g2.beginPath(); g2.arc(16 + i * 16, 14, 5, 0, 7); g2.fill(); });
    g2.fillStyle = '#a2a6ad'; g2.font = '600 13px system-ui, sans-serif'; g2.textBaseline = 'middle'; g2.fillText('werkschaft — companion', 70, 14);
    g2.fillStyle = '#16181c'; g2.fillRect(0, 28, 44, 292);
    for (let i = 0; i < 5; i++) { g2.fillStyle = i === 1 ? '#7aa2ff' : '#2b2d32'; g2.fillRect(12, 44 + i * 34, 20, 20); }
    const scroll = Math.floor(t * 1.4);
    for (let i = 0; i < 13; i++) {
      const L = lines[(i + scroll) % lines.length];
      g2.fillStyle = '#3a3d44'; g2.fillRect(56, 42 + i * 16, 14, 8);
      g2.fillStyle = L.c; g2.fillRect(80 + L.ind * 18, 42 + i * 16, L.w, 8);
    }
    g2.fillStyle = '#1e2024'; g2.fillRect(300, 230, 196, 72);
    g2.fillStyle = '#7aa2ff'; g2.fillRect(300, 230, 4, 72);
    g2.fillStyle = '#e7e7e4'; g2.font = '500 14px system-ui, sans-serif'; g2.fillText('Ready when you are ✦', 314, 252);
    g2.fillStyle = '#a2a6ad'; g2.font = '12px system-ui, sans-serif'; g2.fillText('3 tickets · 1 review', 314, 278);
    if (Math.floor(t * 2) % 2 === 0) { g2.fillStyle = '#e7e7e4'; g2.fillRect(80 + 120, 42 + 12 * 16, 8, 10); }
    // logo strip (bottom 64 rows): white W mark on black
    g2.fillStyle = '#000'; g2.fillRect(0, 320, 512, 64);
    g2.strokeStyle = '#fff'; g2.lineWidth = 6; g2.lineJoin = 'round';
    g2.beginPath(); g2.arc(256, 352, 26, 0, 7); g2.stroke();
    g2.beginPath(); g2.moveTo(240, 340); g2.lineTo(248, 366); g2.lineTo(256, 348); g2.lineTo(264, 366); g2.lineTo(272, 340); g2.stroke();
    stex.needsUpdate = true;
  }
  drawScreen(0);

  // ------------------------------------------------------------ VRM-matched lights
  const sunLight = new THREE.DirectionalLight(0xffffff, 1);
  const hemi = new THREE.HemisphereLight(0xffffff, 0x444444, 1);
  const rim = new THREE.DirectionalLight(0xffffff, 0);
  const fill = new THREE.PointLight(0xffffff, 0, 4, 2);
  const lights = [sunLight, sunLight.target, hemi, rim, rim.target, fill];

  root.traverse((o) => o.layers.set(AVATAR_LAYER));

  // ------------------------------------------------------------ state
  let vrm = null, vrmName = '', anchor = null, scene = null;
  const lookTarget = new THREE.Object3D();
  let blinkT = 1.5, blinkPhase = -1, typing = 0, lastScreen = 0;
  const tmp = V(0, 0, 0), tmp2 = V(0, 0, 0), headW = V(0, 0, 0);
  const qInv = new THREE.Quaternion();

  function attach(world) {
    anchor = world.anchor; scene = world.scene;
    anchor.add(root);
    for (const l of lights) scene.add(l);
    scene.add(lookTarget);
  }
  function detach() {
    if (anchor) anchor.remove(root);
    if (scene) { for (const l of lights) scene.remove(l); scene.remove(lookTarget); }
    anchor = null; scene = null;
  }

  function setLighting({ sunDir, sunColor, lit, ambSky, ambGround, interiorPos, interiorColor, rimColor }) {
    au.uLit.value = lit;
    if (interiorPos) au.uIntPos.value.copy(interiorPos);
    au.uIntCol.value.copy(interiorColor || tmp.set(0, 0, 0));
    // VRM MToon divides by PI (BRDF_Lambert); world shaders do not.
    getHeadWorld(headW);
    sunLight.position.copy(headW).addScaledVector(sunDir, 6);
    sunLight.target.position.copy(headW);
    sunLight.color.setRGB(sunColor.x, sunColor.y, sunColor.z);
    sunLight.intensity = Math.PI * lit * (sunDir.y > -0.05 ? 1 : 0);
    hemi.color.setRGB(ambSky.x, ambSky.y, ambSky.z);
    hemi.groundColor.setRGB(ambGround.x, ambGround.y, ambGround.z);
    hemi.intensity = Math.PI;
    if (rimColor) { rim.color.setRGB(rimColor.x, rimColor.y, rimColor.z); rim.intensity = Math.PI * 0.6; }
    rim.position.copy(headW).addScaledVector(tmp2.set(-sunDir.x, 0.4, -sunDir.z).normalize(), -4);
    rim.target.position.copy(headW);
    if (interiorPos && interiorColor) { fill.position.copy(interiorPos); fill.color.setRGB(1, 1, 1); fill.intensity = Math.PI * (interiorColor.x + interiorColor.y + interiorColor.z) / 3 * 1.5; }
    else fill.intensity = 0;
    const night = shared.uNight.value;
    au.uScreenCol.value.set(0.35, 0.5, 0.95).multiplyScalar(0.25 + 1.4 * night);
  }

  function getHeadWorld(out) {
    if (vrm) {
      const h = vrm.humanoid?.getNormalizedBoneNode?.('head') || vrm.humanoid?.getRawBoneNode?.('head');
      if (h) return h.getWorldPosition(out);
    }
    return head.getWorldPosition(out);
  }
  function headHeightLocal() {
    if (!vrm) return 1.47;
    root.updateMatrixWorld(true);
    getHeadWorld(tmp);
    root.worldToLocal(tmp);
    return tmp.y;
  }

  async function loadVRM(buffer, name = 'model.vrm') {
    if (!runtime?.GLTFLoader || !runtime?.VRMLoaderPlugin) throw new Error('VRM runtime unavailable');
    const loader = new runtime.GLTFLoader();
    loader.register((parser) => new runtime.VRMLoaderPlugin(parser));
    const gltf = await loader.parseAsync(buffer, '');
    const next = gltf.userData.vrm;
    if (!next) throw new Error('File has no VRM extension');
    const U = runtime.VRMUtils;
    U?.removeUnnecessaryVertices?.(gltf.scene);
    if (U?.combineSkeletons) U.combineSkeletons(gltf.scene); else U?.removeUnnecessaryJoints?.(gltf.scene);
    U?.rotateVRM0?.(next);
    clearVRM();
    vrm = next; vrmName = name;
    vrm.scene.traverse((o) => { o.frustumCulled = false; o.layers.set(AVATAR_LAYER); });
    // normalise absurd model scales into a 1.2-1.9 m range
    const box = new THREE.Box3().setFromObject(vrm.scene);
    const h = box.max.y - box.min.y;
    if (h > 0 && (h < 1.2 || h > 1.9)) vrm.scene.scale.setScalar(1.6 / h);
    root.add(vrm.scene);
    const hum = vrm.humanoid;
    const la = hum?.getNormalizedBoneNode?.('leftUpperArm'), ra = hum?.getNormalizedBoneNode?.('rightUpperArm');
    if (la) la.rotation.z = -1.25;
    if (ra) ra.rotation.z = 1.25;
    if (vrm.lookAt) vrm.lookAt.target = lookTarget;
    standin.visible = false;
    return { name, height: h };
  }
  function clearVRM() {
    if (!vrm) return;
    root.remove(vrm.scene);
    try { runtime?.VRMUtils?.deepDispose?.(vrm.scene); } catch (_) { /* ignore */ }
    vrm = null; vrmName = '';
  }

  let wantStandin = true;
  function setStandinVisible(v) { wantStandin = v; standin.visible = v && !vrm; }
  function setVisible(v) { root.visible = v; }

  function update(dt, t, camera) {
    standin.visible = wantStandin && !vrm;
    camera.getWorldPosition(lookTarget.position);
    // blink scheduler (occasional double blink)
    blinkT -= dt;
    if (blinkT <= 0 && blinkPhase < 0) blinkPhase = 0;
    let blink = 0;
    if (blinkPhase >= 0) {
      blinkPhase += dt / 0.16;
      blink = Math.sin(Math.min(1, blinkPhase) * Math.PI);
      if (blinkPhase >= 1) { blinkPhase = -1; blinkT = Math.random() < 0.18 ? 0.12 : 2.2 + Math.random() * 3.5; }
    }
    if (vrm) {
      vrm.expressionManager?.setValue?.('blink', blink);
      const hum = vrm.humanoid;
      const chest = hum?.getNormalizedBoneNode?.('chest') || hum?.getNormalizedBoneNode?.('spine');
      if (chest) chest.rotation.x = Math.sin(t * 1.6) * 0.015;
      const neck = hum?.getNormalizedBoneNode?.('neck');
      if (neck) { neck.rotation.y = Math.sin(t * 0.37) * 0.08; neck.rotation.z = Math.sin(t * 0.23) * 0.04; }
      vrm.update(dt);
      return;
    }
    if (!standin.visible || !root.visible) return;
    au.uBlink.value = blink;
    // breathing + head idle, turning softly toward the camera
    body.scale.y = 1 + Math.sin(t * 1.6) * 0.004;
    body.position.y = Math.sin(t * 1.6) * 0.002;
    root.updateMatrixWorld(true);
    tmp.copy(lookTarget.position); root.worldToLocal(tmp);
    tmp.sub(head.position);
    const yaw = Math.max(-0.4, Math.min(0.4, Math.atan2(tmp.x, tmp.z))) * 0.6 + Math.sin(t * 0.31) * 0.06;
    const pitch = Math.max(-0.25, Math.min(0.25, -Math.atan2(tmp.y, Math.hypot(tmp.x, tmp.z)))) * 0.5 + Math.sin(t * 0.43) * 0.025;
    head.rotation.set(pitch, yaw, Math.sin(t * 0.21) * 0.07 + 0.05, 'YXZ');
    head.position.y = 1.47 + Math.sin(t * 1.6) * 0.002;
    ahoge.rotation.z = Math.sin(t * 2.1) * 0.12 + Math.sin(t * 5.3) * 0.03;
    ahoge.rotation.x = Math.sin(t * 1.7 + 1) * 0.08;
    // eyes track the camera relative to the head
    head.updateMatrixWorld(true);
    tmp.copy(lookTarget.position); head.worldToLocal(tmp);
    au.uLook.value.set(Math.max(-1, Math.min(1, tmp.x / Math.max(0.3, tmp.z) * 2.2)), Math.max(-1, Math.min(1, tmp.y / Math.max(0.3, tmp.z) * 2.2)));
    head.getWorldQuaternion(qInv);
    au.uHeadFwd.value.set(0, 0, 1).applyQuaternion(qInv);
    // typing bursts
    typing = (t % 9) < 3.2 ? Math.min(1, typing + dt * 4) : Math.max(0, typing - dt * 3);
    hands[0].position.y = typing * Math.max(0, Math.sin(t * 19)) * 0.006;
    hands[1].position.y = typing * Math.max(0, Math.sin(t * 19 + 1.9)) * 0.006;
    desk.localToWorld(au.uScreenPos.value.copy(screenLocal));
    if (t - lastScreen > 0.5) { drawScreen(t); lastScreen = t; }
  }

  return {
    root, standin, desk, lights, attach, detach, setLighting, getHeadWorld, headHeightLocal,
    loadVRM, clearVRM, hasVRM: () => !!vrm, vrmName: () => vrmName, setStandinVisible, setVisible, update,
  };
}
