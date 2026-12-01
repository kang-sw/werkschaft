import type { Three, BufferGeometry, Matrix4, Shape } from "./three-types.ts";
export interface Part { geo: BufferGeometry; matrix?: Matrix4; part?: number; ao?: number }
export interface Arch { w: number; cx?: number; spring: number; y0: number; y1?: number; rect?: boolean }
export interface Transform { x?: number; y?: number; z?: number; rx?: number; ry?: number; rz?: number; sx?: number; sy?: number; sz?: number }
export type Noise2D = (x: number, y: number) => number;
// Geometry utilities: part-tagged merging (the runtime bundle ships core
// THREE only, no BufferGeometryUtils), primitive helpers and arch shapes.

export function mergeParts(THREE: Three, parts: readonly Part[]) {
  const prepped: [BufferGeometry, Part][] = [];
  let total = 0;
  for (const p of parts) {
    let g = p.geo.index ? p.geo.toNonIndexed() : p.geo.clone();
    if (p.matrix) g.applyMatrix4(p.matrix);
    if (!g.attributes.normal!) g.computeVertexNormals();
    prepped.push([g, p]);
    total += g.attributes.position!.count;
  }
  const pos = new Float32Array(total * 3);
  const nor = new Float32Array(total * 3);
  const part = new Float32Array(total);
  const ao = new Float32Array(total);
  let o = 0;
  for (const [g, p] of prepped) {
    const n = g.attributes.position!.count;
    pos.set(g.attributes.position!.array.subarray(0, n * 3), o * 3);
    nor.set(g.attributes.normal!.array.subarray(0, n * 3), o * 3);
    part.fill(p.part ?? 0, o, o + n);
    if (g.attributes.aAO!) ao.set(g.attributes.aAO!.array.subarray(0, n), o);
    else ao.fill(p.ao ?? 1, o, o + n);
    o += n;
    if (g !== p.geo) g.dispose();
  }
  const out = new THREE.BufferGeometry();
  out.setAttribute('position', new THREE.BufferAttribute(pos, 3));
  out.setAttribute('normal', new THREE.BufferAttribute(nor, 3));
  out.setAttribute('aPart', new THREE.BufferAttribute(part, 1));
  out.setAttribute('aAO', new THREE.BufferAttribute(ao, 1));
  out.computeBoundingSphere();
  return out;
}

export function boxPart(THREE: Three, w: number, h: number, d: number, x: number, y: number, z: number, part = 0, ao = 1) {
  const m = new THREE.Matrix4().makeTranslation(x, y, z);
  return { geo: new THREE.BoxGeometry(w, h, d), matrix: m, part, ao };
}

export function xform(THREE: Three, { x = 0, y = 0, z = 0, rx = 0, ry = 0, rz = 0, sx = 1, sy = 1, sz = 1 }: Transform = {}) {
  const m = new THREE.Matrix4();
  m.compose(new THREE.Vector3(x, y, z), new THREE.Quaternion().setFromEuler(new THREE.Euler(rx, ry, rz, 'YXZ')), new THREE.Vector3(sx, sy, sz));
  return m;
}

// Wall outline (local XY, x centred) with an optional ground-level arched
// notch and any number of arched / rectangular holes higher up.
export function arcadeShape(THREE: Three, W: number, H: number, ground: Arch | null, holes: readonly Arch[] = []) {
  const s = new THREE.Shape();
  s.moveTo(-W / 2, 0);
  if (ground) {
    const a = ground.w / 2;
    const cx = ground.cx || 0;
    s.lineTo(cx - a, 0);
    s.lineTo(cx - a, ground.spring);
    s.absarc(cx, ground.spring, a, Math.PI, 0, true);
    s.lineTo(cx + a, 0);
  }
  s.lineTo(W / 2, 0);
  s.lineTo(W / 2, H);
  s.lineTo(-W / 2, H);
  s.lineTo(-W / 2, 0);
  for (const u of holes) {
    const h = new THREE.Path();
    const a = u.w / 2; const cx = u.cx || 0;
    h.moveTo(cx - a, u.y0);
    h.lineTo(cx + a, u.y0);
    if (u.rect) {
      h.lineTo(cx + a, u.y1 ?? u.spring);
      h.lineTo(cx - a, u.y1 ?? u.spring);
    } else {
      h.lineTo(cx + a, u.spring);
      h.absarc(cx, u.spring, a, 0, Math.PI, false);
    }
    h.lineTo(cx - a, u.y0);
    s.holes.push(h);
  }
  return s;
}

export function extrudeWall(THREE: Three, shape: Shape, T: number, segs = 10) {
  const g = new THREE.ExtrudeGeometry(shape, { depth: T, bevelEnabled: false, curveSegments: segs, steps: 1 });
  g.translate(0, 0, -T);
  return g;
}

export function archBand(THREE: Three, r0: number, r1: number, depth: number, segs = 14) {
  const s = new THREE.Shape();
  s.moveTo(r1, 0);
  s.absarc(0, 0, r1, 0, Math.PI, false);
  s.lineTo(-r0, 0);
  s.absarc(0, 0, r0, Math.PI, 0, true);
  s.lineTo(r1, 0);
  return new THREE.ExtrudeGeometry(s, { depth, bevelEnabled: false, curveSegments: segs, steps: 1 });
}

export function halfColumn(THREE: Three, r: number, h: number, segs = 12) {
  return new THREE.CylinderGeometry(r, r * 1.04, h, segs, 1, true, -Math.PI / 2, Math.PI);
}

// Smooth normals across coincident vertices of a non-indexed geometry.
export function smoothNormals(geo: BufferGeometry) {
  const pos = geo.attributes.position!.array;
  geo.computeVertexNormals();
  const nor = geo.attributes.normal!.array;
  const map = new Map<string, [number, number, number]>();
  const key = (i: number) => `${Math.round(pos[i]! * 1e4)},${Math.round(pos[i + 1]! * 1e4)},${Math.round(pos[i + 2]! * 1e4)}`;
  for (let i = 0; i < pos.length; i += 3) {
    const k = key(i);
    const a = map.get(k);
    if (a) { a[0] += nor[i]!; a[1] += nor[i + 1]!; a[2] += nor[i + 2]!; } else map.set(k, [nor[i]!, nor[i + 1]!, nor[i + 2]!]);
  }
  for (let i = 0; i < pos.length; i += 3) {
    const a = map.get(key(i))!; const l = Math.hypot(a[0], a[1], a[2]) || 1;
    nor[i] = a[0] / l; nor[i + 1] = a[1] / l; nor[i + 2] = a[2] / l;
  }
  geo.attributes.normal!.needsUpdate = true;
  return geo;
}

export const smoothstep = (a: number, b: number, x: number) => { const t = Math.min(1, Math.max(0, (x - a) / (b - a))); return t * t * (3 - 2 * t); };
export const lerp = (a: number, b: number, t: number) => a + (b - a) * t;
export const clamp = (x: number, a: number, b: number) => Math.min(b, Math.max(a, x));

// Seeded 2D simplex noise (Gustavson) for CPU-side terrain / placement.
export function createNoise2D(seed = 1) {
  const perm = new Uint8Array(512);
  const p = new Uint8Array(256);
  for (let i = 0; i < 256; i++) p[i] = i;
  let s = seed >>> 0;
  for (let i = 255; i > 0; i--) {
    s = (Math.imul(s ^ (s >>> 15), 2246822519) + 0x9e3779b9) >>> 0;
    const j = s % (i + 1);
    const t = p[i]!; p[i] = p[j]!; p[j] = t;
  }
  for (let i = 0; i < 512; i++) perm[i] = p[i & 255]!;
  const G = [1, 1, -1, 1, 1, -1, -1, -1, 1, 0, -1, 0, 0, 1, 0, -1];
  const F2 = 0.5 * (Math.sqrt(3) - 1), G2 = (3 - Math.sqrt(3)) / 6;
  return function noise(xin: number, yin: number) {
    const sk = (xin + yin) * F2;
    const i = Math.floor(xin + sk), j = Math.floor(yin + sk);
    const t = (i + j) * G2;
    const x0 = xin - (i - t), y0 = yin - (j - t);
    const i1 = x0 > y0 ? 1 : 0, j1 = x0 > y0 ? 0 : 1;
    const x1 = x0 - i1 + G2, y1 = y0 - j1 + G2, x2 = x0 - 1 + 2 * G2, y2 = y0 - 1 + 2 * G2;
    const ii = i & 255, jj = j & 255;
    let n0 = 0, n1 = 0, n2 = 0;
    let t0 = 0.5 - x0 * x0 - y0 * y0;
    if (t0 > 0) { const g = (perm[ii + perm[jj]!]! & 7) * 2; t0 *= t0; n0 = t0 * t0 * (G[g]! * x0 + G[g + 1]! * y0); }
    let t1 = 0.5 - x1 * x1 - y1 * y1;
    if (t1 > 0) { const g = (perm[ii + i1 + perm[jj + j1]!]! & 7) * 2; t1 *= t1; n1 = t1 * t1 * (G[g]! * x1 + G[g + 1]! * y1); }
    let t2 = 0.5 - x2 * x2 - y2 * y2;
    if (t2 > 0) { const g = (perm[ii + 1 + perm[jj + 1]!]! & 7) * 2; t2 *= t2; n2 = t2 * t2 * (G[g]! * x2 + G[g + 1]! * y2); }
    return 70 * (n0 + n1 + n2);
  };
}

export function fbm(noise: Noise2D, x: number, y: number, oct = 4, lac = 2.0, gain = 0.5) {
  let s = 0, a = 0.5, f = 1, n = 0;
  for (let i = 0; i < oct; i++) { s += a * noise(x * f, y * f); n += a; f *= lac; a *= gain; }
  return s / n;
}

// Musgrave ridged multifractal, returns ~[0, 1.2].
export function ridged(noise: Noise2D, x: number, y: number, oct = 6, lac = 2.07, gain = 2.1) {
  let sum = 0, freq = 1, amp = 0.5, w = 1;
  for (let i = 0; i < oct; i++) {
    let n = 1 - Math.abs(noise(x * freq, y * freq));
    n *= n; n *= w;
    w = clamp(n * gain, 0, 1);
    sum += n * amp;
    freq *= lac; amp *= 0.5;
  }
  return sum;
}
