import type { Three, PerspectiveCamera, Vector4 } from "./three-types.ts";
import type { SharedUniforms } from "./glsl.ts";
import { disposeObject } from "./resources.ts";
export interface ParticleStyle { petal?: string; tip?: string; petals?: number; motes?: number }
// Atmosphere FX that ride with the camera: additive sun-motes (anime bokeh
// rings toward the stylised end, brightest when back-lit) and tumbling,
// translucent petals. Everything is GPU-animated from per-particle seeds
// inside a wrap box centred on the camera; nothing is updated on the CPU.
import { COMMON } from './glsl.ts';
import { mulberry32 } from './sky.ts';

export const FX_LAYER = 3;

const WRAP = /* glsl */ `
uniform vec3 uBox; uniform vec3 uCam; uniform float uAmount; uniform vec4 uExclude;
vec3 wrapPos(vec3 p){ return mod(p - uCam + uBox * 0.5, uBox) - uBox * 0.5 + uCam; }
float boxFade(vec3 p){
  vec3 r = abs(p - uCam) / uBox;
  return 1.0 - smoothstep(0.36, 0.5, max(max(r.x, r.y), r.z));
}`;

const MOTE_VERT = COMMON + WRAP + /* glsl */ `
attribute vec4 aSeed;
uniform float uSize; uniform float uPx;
varying float vA; varying float vBack; varying float vTw;
void main(){
  float s = aSeed.w;
  vec3 drift = vec3(uWind.x, 0.1, uWind.y) * uTime * 0.22
    + vec3(sin(uTime * 0.31 + s * 6.28), sin(uTime * 0.23 + s * 9.0), cos(uTime * 0.27 + s * 4.0)) * 0.55;
  vec3 p = wrapPos(aSeed.xyz * uBox + drift);
  vec4 mv = viewMatrix * vec4(p, 1.0);
  float dist = -mv.z;
  vA = boxFade(p) * step(s, uAmount) * smoothstep(0.25, 1.0, dist);
  vec3 v = normalize(p - cameraPosition);
  vBack = pow(max(dot(v, uSunDir), 0.0), 5.0);
  vTw = 0.55 + 0.45 * sin(uTime * (1.3 + s * 3.0) + aSeed.x * 40.0);
  gl_PointSize = clamp(uSize * (0.45 + s) * uPx / max(dist, 0.1), 1.0, 56.0);
  gl_Position = projectionMatrix * mv;
}`;
const MOTE_FRAG = COMMON + /* glsl */ `
varying float vA; varying float vBack; varying float vTw;
void main(){
  vec2 q = gl_PointCoord * 2.0 - 1.0;
  float r = length(q);
  float disk = 1.0 - smoothstep(0.5, 1.0, r);
  float ring = smoothstep(0.62, 0.86, r) * (1.0 - smoothstep(0.86, 1.0, r));
  float a = mix(disk * 0.45 + ring * 0.7, disk, uStylize) * vA * vTw;
  if (a < 0.003) discard;
  vec3 col = uSunColor * (0.04 + 1.5 * vBack) * (1.0 - uNight) + uLampColor * uLamp * 0.3 + uAmbientSky * 0.12;
  gl_FragColor = vec4(col * a * 0.55, 0.0);
}`;

const PETAL_VERT = COMMON + WRAP + /* glsl */ `
attribute vec4 aSeed;
varying vec2 vUv; varying vec3 vN; varying vec3 vWorld; varying float vA;
mat3 rotAxis(vec3 a, float g){
  float c = cos(g), s = sin(g), t = 1.0 - c;
  return mat3(t*a.x*a.x + c, t*a.x*a.y + s*a.z, t*a.x*a.z - s*a.y,
              t*a.x*a.y - s*a.z, t*a.y*a.y + c, t*a.y*a.z + s*a.x,
              t*a.x*a.z + s*a.y, t*a.y*a.z - s*a.x, t*a.z*a.z + c);
}
void main(){
  float s = aSeed.w;
  vec3 fall = vec3(uWind.x * 0.8, -0.32 - s * 0.22, uWind.y * 0.8) * uTime;
  vec3 flutter = vec3(sin(uTime * 1.3 + s * 20.0), sin(uTime * 2.1 + s * 13.0) * 0.3, cos(uTime * 1.1 + s * 17.0)) * 0.35;
  vec3 c = wrapPos(aSeed.xyz * uBox + fall + flutter);
  vec3 axis = normalize(vec3(sin(s * 12.0), 0.6, cos(s * 7.0)));
  mat3 R = rotAxis(axis, uTime * (1.4 + s * 2.4) + s * 30.0);
  float size = 0.022 + 0.018 * fract(s * 7.3);
  vec3 lp = vec3(position.x * 0.62, position.y, position.x * position.x * 0.45) * size;
  vec3 wp = c + R * lp;
  vN = R * vec3(0.0, 0.0, 1.0);
  vUv = position.xy + 0.5; vWorld = wp;
  float ex = smoothstep(uExclude.w, uExclude.w + 0.4, length(c - uExclude.xyz));
  vA = boxFade(c) * ex * step(s, uAmount);
  gl_Position = projectionMatrix * viewMatrix * vec4(wp, 1.0);
  if (vA < 0.02) gl_Position = vec4(2.0, 2.0, 2.0, 1.0);
}`;
const PETAL_FRAG = COMMON + /* glsl */ `
uniform vec3 uPetal; uniform vec3 uPetalTip;
varying vec2 vUv; varying vec3 vN; varying vec3 vWorld; varying float vA;
void main(){
  vec2 q = vUv * 2.0 - 1.0;
  float y = q.y;
  float w = pow(max(0.0, sin(3.14159 * (y + 1.0) * 0.5)), 0.7) * (0.8 + 0.2 * y);
  float notch = (1.0 - smoothstep(0.08, 0.16, abs(q.x))) * smoothstep(0.72, 0.9, y);
  float d = abs(q.x) - w * (1.0 - notch);
  float fw = fwidth(d);
  float cov = (1.0 - smoothstep(-fw, fw, d)) * vA;
  if (cov < 0.02) discard;
  vec3 v = normalize(cameraPosition - vWorld);
  vec3 n = normalize(vN); if (dot(n, v) < 0.0) n = -n;
  vec3 alb = mix(uPetal, uPetalTip, smoothstep(-1.0, 0.8, y));
  float ndl = max(dot(n, uSunDir), 0.0);
  float trans = pow(max(dot(-v, uSunDir), 0.0), 3.0) * 0.9 + max(-dot(n, uSunDir), 0.0) * 0.35;
  vec3 col = alb * (uSunColor * (ndl * 0.8 + trans) * (1.0 - uNight * 0.9) + mix(uAmbientGround, uAmbientSky, 0.6) * 1.1 + uLampColor * uLamp * 0.2);
  gl_FragColor = vec4(col, cov);
}`;

export function createParticles(THREE: Three, shared: SharedUniforms, { motes = 520, petals = 180 } = {}) {
  const rnd = mulberry32(77);
  const group = new THREE.Group(); group.name = 'fx';
  const common = {
    uBox: { value: new THREE.Vector3(26, 12, 26) }, uCam: { value: new THREE.Vector3() },
    uAmount: { value: 1 }, uExclude: { value: new THREE.Vector4(0, -1e5, 0, 0) },
  };

  const mg = new THREE.BufferGeometry();
  const ms = new Float32Array(motes * 4);
  for (let i = 0; i < ms.length; i++) ms[i] = rnd();
  mg.setAttribute('position', new THREE.BufferAttribute(new Float32Array(motes * 3), 3));
  mg.setAttribute('aSeed', new THREE.BufferAttribute(ms, 4));
  const moteU = { ...shared, ...common, uAmount: { value: 1 }, uSize: { value: 0.035 }, uPx: { value: 600 } };
  const moteMat = new THREE.ShaderMaterial({
    uniforms: moteU, vertexShader: MOTE_VERT, fragmentShader: MOTE_FRAG,
    transparent: true, depthWrite: false, blending: THREE.CustomBlending,
  });
  moteMat.blendEquation = THREE.AddEquation;
  moteMat.blendSrc = THREE.OneFactor; moteMat.blendDst = THREE.OneFactor;
  moteMat.blendSrcAlpha = THREE.ZeroFactor; moteMat.blendDstAlpha = THREE.OneFactor;
  const points = new THREE.Points(mg, moteMat);
  points.frustumCulled = false;
  points.renderOrder = 5;
  group.add(points);

  const base = new THREE.PlaneGeometry(1, 1, 3, 3);
  const pg = new THREE.InstancedBufferGeometry();
  pg.index = base.index;
  pg.setAttribute('position', base.attributes.position!);
  base.dispose();
  const ps = new Float32Array(petals * 4);
  for (let i = 0; i < ps.length; i++) ps[i] = rnd();
  pg.setAttribute('aSeed', new THREE.InstancedBufferAttribute(ps, 4));
  pg.instanceCount = petals;
  const petalU = { ...shared, ...common, uAmount: { value: 0.8 }, uPetal: { value: new THREE.Vector3(1, 0.7, 0.8) }, uPetalTip: { value: new THREE.Vector3(1, 0.95, 0.97) } };
  const petalMat = new THREE.ShaderMaterial({
    uniforms: petalU, vertexShader: PETAL_VERT, fragmentShader: PETAL_FRAG, side: THREE.DoubleSide, alphaToCoverage: true,
  });
  const petalMesh = new THREE.Mesh(pg, petalMat);
  petalMesh.frustumCulled = false;
  group.add(petalMesh);

  group.traverse((o) => o.layers.set(FX_LAYER));

  function setStyle({ petal = '#ffd6e2', tip = '#fff7fa', petals: pa = 0.8, motes: ma = 1 }: ParticleStyle = {}) {
    const a = new THREE.Color(petal), b = new THREE.Color(tip);
    petalU.uPetal.value.set(a.r, a.g, a.b);
    petalU.uPetalTip.value.set(b.r, b.g, b.b);
    petalU.uAmount.value = pa; moteU.uAmount.value = ma;
  }
  function update(camera: PerspectiveCamera, pxHeight: number, exclude?: Vector4 | null) {
    camera.getWorldPosition(common.uCam.value);
    moteU.uPx.value = pxHeight / (2 * Math.tan((camera.fov * Math.PI) / 360));
    if (exclude) common.uExclude.value.copy(exclude); else common.uExclude.value.set(0, -1e5, 0, 0);
  }
  return { group, setStyle, update, dispose() { disposeObject(group); } };
}
