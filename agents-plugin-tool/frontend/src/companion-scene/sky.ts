import type { Three, Vector3, Camera } from "./three-types.ts";
import type { SharedUniforms } from "./glsl.ts";
import { disposeObject } from "./resources.ts";
export interface CloudCluster { x: number; y: number; z: number; size: number; height?: number; stretch?: number }
interface Puff { px: number; py: number; pz: number; r: number; base: number; seed: number; cx: number; cy: number; cz: number; h: number }
export interface SkyOptions { clusters?: readonly CloudCluster[]; cirrus?: number; seed?: number; density?: number }
// Sky: analytic Shinkai-graded atmosphere dome (sun disk, Mie halo, horizon
// glow, fibrous cirrus, stars) + sculpted cumulus built from thousands of
// sphere-lit, noise-eroded "puff" impostors with flat bases, self-shading,
// silver linings and aerial perspective. Puffs are depth-sorted per frame.
import { COMMON, NOISE, ATMOS } from './glsl.ts';

export function mulberry32(seed: number) {
  let a = seed >>> 0;
  return function rng() {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

const DOME_VERT = /* glsl */ `
varying vec3 vDir;
void main(){
  vDir = position;
  vec4 p = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
  gl_Position = p;
}`;

const DOME_FRAG = COMMON + NOISE + ATMOS + /* glsl */ `
uniform float uCirrus; uniform float uStars;
varying vec3 vDir;
void main(){
  vec3 dir = normalize(vDir);
  vec3 col = skyRadiance(dir);
  float mu = dot(dir, uSunDir);
  float sunUp = smoothstep(-0.04, 0.02, uSunDir.y);
  float disk = smoothstep(0.99962, 0.99984, mu);
  col += uSunColor * (disk * 16.0 + pow(max(mu, 0.0), 1400.0) * 2.5) * sunUp;
  if (dir.y > -0.02) {
    vec2 p = dir.xz / (max(dir.y, 0.0) + 0.12);
    vec2 w = normalize(uWind);
    vec2 q = vec2(dot(p, w), dot(p, vec2(-w.y, w.x)));
    q = vec2(q.x * 0.32, q.y * 1.5) + vec2(uTime * 0.005, 0.0);
    float warp = fbm2lo(q * 0.9 + 3.1);
    float c = fbm2(q * 1.05 + vec2(warp * 1.7, warp * 0.5));
    c = smoothstep(0.5, 0.86, c) * uCirrus * smoothstep(-0.02, 0.3, dir.y);
    c *= 0.55 + 0.45 * vnoise(vec2(q.x * 0.5, q.y * 10.0));
    vec3 cc = mix(uSkyHorizon * 1.05, vec3(luma(uSunColor) * 0.2), 0.45) * uCloudLit;
    cc += uSunColor * uCloudLit * pow(saturate(mu), 6.0) * 0.35;
    cc = mix(cc, uCloudShadow * 0.8, uNight * 0.6);
    col = mix(col, cc, c * 0.82);
  }
  if (uStars > 0.001) {
    vec3 sd = dir * 260.0; vec3 id = floor(sd); vec3 f = fract(sd) - 0.5;
    float h = hash13(id);
    float s = step(0.9962, h) * smoothstep(0.24, 0.0, length(f)) * (0.65 + 0.35 * sin(uTime * (2.0 + h * 5.0) + h * 40.0));
    col += vec3(0.85, 0.92, 1.1) * s * uStars * 3.0 * smoothstep(0.0, 0.25, dir.y);
  }
  gl_FragColor = vec4(col, 0.0);
}`;

const PUFF_VERT = /* glsl */ `
attribute vec4 aPuff;
attribute vec4 aCluster;
attribute vec2 aMisc;
varying vec2 vQ; varying vec3 vCenter; varying float vRadius; varying vec3 vCentroid; varying float vBase; varying float vH; varying float vSeed;
varying vec3 vRight; varying vec3 vUp; varying vec3 vFwd;
void main(){
  vec3 c = aPuff.xyz; float r = aPuff.w;
  vec3 toCam = cameraPosition - c; vec3 f = normalize(toCam);
  vec3 right = normalize(cross(vec3(0.0, 1.0, 0.0), f)); vec3 up = cross(f, right);
  vQ = position.xy * 1.2;
  vec3 wp = c + (right * vQ.x + up * vQ.y) * r;
  vCenter = c; vRadius = r; vCentroid = aCluster.xyz; vBase = aCluster.w; vH = aMisc.x; vSeed = aMisc.y;
  vRight = right; vUp = up; vFwd = f;
  gl_Position = projectionMatrix * viewMatrix * vec4(wp, 1.0);
}`;

const PUFF_FRAG = COMMON + NOISE + ATMOS + /* glsl */ `
varying vec2 vQ; varying vec3 vCenter; varying float vRadius; varying vec3 vCentroid; varying float vBase; varying float vH; varying float vSeed;
varying vec3 vRight; varying vec3 vUp; varying vec3 vFwd;
void main(){
  float r = length(vQ);
  if (r > 1.2) discard;
  float rc = min(r, 1.0);
  float z = sqrt(max(1.0 - rc * rc, 0.0));
  vec3 n = normalize(vRight * vQ.x + vUp * vQ.y + vFwd * (z + 0.05));
  vec3 sp = vCenter + n * vRadius;
  float ns = fbm3(sp / (vRadius * 0.5) + vSeed * 13.1 + vec3(uTime * 0.012, 0.0, 0.0));
  float edge = r + (ns - 0.5) * 0.6;
  float crisp = mix(0.08, 0.22, uStylize);
  float alpha = 1.0 - smoothstep(0.9 - crisp, 0.98, edge);
  alpha *= smoothstep(vBase - 0.04 * vRadius, vBase + 0.2 * vRadius, sp.y);
  if (alpha < 0.01) discard;
  float ndl = dot(n, uSunDir);
  vec3 outward = normalize(vCenter - vCentroid + vec3(0.0, 1e-3, 0.0));
  float expo = dot(outward, uSunDir) * 0.5 + 0.5;
  float light = clamp((ndl + 0.35) / 1.35, 0.0, 1.0) * mix(0.3, 1.0, expo);
  light *= mix(0.6, 1.0, vH);
  light *= 0.82 + 0.36 * ns;
  float band = mix(smoothstep(0.34, 0.47, light) * 0.82 + 0.18 * light, light, uStylize);
  vec3 skyAmb = mix(uSkyHorizon, uSkyZenith, 0.3 + 0.45 * saturate(n.y));
  vec3 shadowCol = mix(uCloudShadow, skyAmb, 0.22) * mix(0.72, 1.0, vH);
  vec3 litCol = uSunColor * uCloudLit * 0.2 + skyAmb * 0.38;
  vec3 col = mix(shadowCol, litCol, band);
  col += uAmbientGround * 0.22 * saturate(-n.y);
  vec3 V = -vFwd;
  float back = pow(saturate(dot(V, uSunDir)), 4.0);
  float rim = smoothstep(0.62, 1.04, edge);
  col += uSunColor * uCloudLit * back * rim * (0.9 + 1.3 * (1.0 - uStylize)) * 0.32;
  col += uSunColor * uCloudLit * pow(saturate(dot(V, uSunDir)), 14.0) * 0.1;
  col = aerial(col, vCenter);
  gl_FragColor = vec4(col * alpha, alpha);
}`;

// Procedural cumulus congestus heap -> puff list.
function buildCluster(rng: () => number, cl: CloudCluster, out: Puff[]) {
  const { x, y, z, size, height = 1, stretch = 1.25 } = cl;
  const start = out.length;
  const maxH = size * 1.6 * height;
  const push = (px: number, py: number, pz: number, r: number) => out.push({ px, py, pz, r, base: y, seed: rng(), cx: 0, cy: 0, cz: 0, h: 0 });
  const nBase = 12 + Math.floor(rng() * 6);
  for (let i = 0; i < nBase; i++) {
    const a = rng() * Math.PI * 2; const rr = Math.sqrt(rng());
    const r = size * (0.22 + rng() * 0.12);
    push(x + Math.cos(a) * rr * size * stretch, y + r * 0.5, z + Math.sin(a) * rr * size * 0.55, r);
  }
  const nT = 2 + Math.floor(rng() * 3);
  for (let t = 0; t < nT; t++) {
    const ox = (rng() - 0.5) * size * 1.2 * stretch; const oz = (rng() - 0.5) * size * 0.45;
    const th = size * (0.55 + rng() * 1.0) * height; const tr = size * (0.26 + rng() * 0.14);
    const steps = 3 + Math.floor(th / (tr * 0.8));
    for (let j = 0; j <= steps; j++) {
      const f = j / steps;
      const pr = tr * (1 - f * 0.5) * (0.85 + rng() * 0.3);
      const px = x + ox + (rng() - 0.5) * pr * 0.7; const pz = z + oz + (rng() - 0.5) * pr * 0.5;
      const py = y + f * th + tr * 0.55;
      push(px, py, pz, pr);
      const lobes = 2 + Math.floor(rng() * 2);
      for (let k = 0; k < lobes; k++) {
        const a = rng() * Math.PI * 2;
        push(px + Math.cos(a) * pr * 0.75, py + (rng() - 0.3) * pr * 0.4, pz + Math.sin(a) * pr * 0.45, pr * (0.5 + rng() * 0.2));
      }
    }
  }
  const bigEnd = out.length;
  for (let i = start; i < bigEnd; i++) {
    const p = out[i]!;
    if (p.py - y < p.r * 0.8) continue;
    const n = 2 + Math.floor(rng() * 2);
    for (let k = 0; k < n; k++) {
      let dx = rng() * 2 - 1, dy = rng() * 0.9 + 0.1, dz = (rng() * 2 - 1) * 0.6;
      const l = Math.hypot(dx, dy, dz); dx /= l; dy /= l; dz /= l;
      push(p.px + dx * p.r * 0.8, p.py + dy * p.r * 0.8, p.pz + dz * p.r * 0.8, p.r * (0.28 + rng() * 0.16));
    }
  }
  let cx = 0, cy = 0, cz = 0; const n = out.length - start;
  for (let i = start; i < out.length; i++) { cx += out[i]!.px; cy += out[i]!.py; cz += out[i]!.pz; }
  cx /= n; cy /= n; cz /= n;
  for (let i = start; i < out.length; i++) {
    const p = out[i]!; p.cx = cx; p.cy = cy; p.cz = cz; p.h = Math.min(1, Math.max(0, (p.py - y) / maxH));
  }
}

export function createSky(THREE: Three, shared: SharedUniforms, { clusters = [], cirrus = 0.7, seed = 7, density = 1 }: SkyOptions = {}) {
  const group = new THREE.Group();
  group.name = 'sky';
  const domeUniforms = { ...shared, uCirrus: { value: cirrus }, uStars: { value: 0 } };
  const dome = new THREE.Mesh(
    new THREE.SphereGeometry(1, 64, 32),
    new THREE.ShaderMaterial({ uniforms: domeUniforms, vertexShader: DOME_VERT, fragmentShader: DOME_FRAG, side: THREE.BackSide, depthWrite: false, depthTest: false }),
  );
  dome.renderOrder = -1000;
  dome.frustumCulled = false;
  group.add(dome);

  const rng = mulberry32(seed);
  const puffs: Puff[] = [];
  for (const cl of clusters) buildCluster(rng, cl, puffs);
  puffs.length = Math.floor(puffs.length * Math.max(0, Math.min(1, density)));
  const N = puffs.length;
  const geo = new THREE.InstancedBufferGeometry();
  geo.setAttribute('position', new THREE.BufferAttribute(new Float32Array([-1, -1, 0, 1, -1, 0, 1, 1, 0, -1, 1, 0]), 3));
  geo.setIndex([0, 1, 2, 0, 2, 3]);
  const aPuff = new THREE.InstancedBufferAttribute(new Float32Array(N * 4), 4);
  const aCluster = new THREE.InstancedBufferAttribute(new Float32Array(N * 4), 4);
  const aMisc = new THREE.InstancedBufferAttribute(new Float32Array(N * 2), 2);
  aPuff.setUsage(THREE.DynamicDrawUsage); aCluster.setUsage(THREE.DynamicDrawUsage); aMisc.setUsage(THREE.DynamicDrawUsage);
  geo.setAttribute('aPuff', aPuff); geo.setAttribute('aCluster', aCluster); geo.setAttribute('aMisc', aMisc);
  geo.instanceCount = N;
  const cloudMat = new THREE.ShaderMaterial({
    uniforms: shared, vertexShader: PUFF_VERT, fragmentShader: PUFF_FRAG,
    transparent: true, depthWrite: false, depthTest: true,
    blending: THREE.CustomBlending, blendEquation: THREE.AddEquation,
    blendSrc: THREE.OneFactor, blendDst: THREE.OneMinusSrcAlphaFactor,
    blendSrcAlpha: THREE.OneFactor, blendDstAlpha: THREE.OneMinusSrcAlphaFactor,
  });
  const clouds = new THREE.Mesh(geo, cloudMat);
  clouds.frustumCulled = false;
  clouds.renderOrder = -10;
  group.add(clouds);

  const order = new Array(N).fill(0).map((_, i) => i);
  const dist = new Float32Array(N);
  let lastSort: Vector3 | null = null;
  function sortPuffs(cam: Camera) {
    const p = cam.position;
    if (lastSort && lastSort.distanceToSquared(p) < 4) return;
    lastSort = (lastSort || new THREE.Vector3()).copy(p);
    for (let i = 0; i < N; i++) { const q = puffs[i]!; const dx = q.px - p.x, dy = q.py - p.y, dz = q.pz - p.z; dist[i] = dx * dx + dy * dy + dz * dz; }
    order.sort((a, b) => dist[b]! - dist[a]!);
    const A = aPuff.array, C = aCluster.array, Mi = aMisc.array;
    for (let k = 0; k < N; k++) {
      const q = puffs[order[k]!]!;
      A[k * 4] = q.px; A[k * 4 + 1] = q.py; A[k * 4 + 2] = q.pz; A[k * 4 + 3] = q.r;
      C[k * 4] = q.cx; C[k * 4 + 1] = q.cy; C[k * 4 + 2] = q.cz; C[k * 4 + 3] = q.base;
      Mi[k * 2] = q.h; Mi[k * 2 + 1] = q.seed;
    }
    aPuff.needsUpdate = true; aCluster.needsUpdate = true; aMisc.needsUpdate = true;
  }

  function update(cam: Camera) {
    dome.position.copy(cam.position);
    dome.scale.setScalar(cam.far * 0.9);
    dome.updateMatrixWorld();
    if (N) sortPuffs(cam);
  }

  return { group, dome, clouds, puffCount: N, update, uniforms: domeUniforms, dispose() { disposeObject(group); } };
}
