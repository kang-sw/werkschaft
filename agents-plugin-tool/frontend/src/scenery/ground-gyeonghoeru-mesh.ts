// CPU mesh builder for the gallery "gyeonghoeru" ground. Every surface of the
// scene (pavilion, island, banks, trees, lotus) is emitted into one of a few
// interleaved static meshes of 14 floats per vertex:
//   position(3) normal(3) albedo(3) material(1) uv(2) occlusion(1) sway(1)
// Materials are resolved by the shaders in ground-gyeonghoeru-shaders.ts.
//
// Worker-safe: no DOM, window or document access.

export type V3 = [number, number, number];
export type RGB = [number, number, number];

export const VERTEX_FLOATS = 14;

/** Material ids, mirrored as MAT_* constants in the shaders. */
export const MAT = {
  stone: 0,
  paint: 1,     // vermilion-painted timber
  dancheong: 2, // painted bracket and beam bands
  tile: 3,      // dark clay roof tiles
  plaster: 4,   // white ridge plaster
  ground: 5,    // lawn and earth
  bark: 6,
  dark: 7,      // shaded interior timber, lattice
  wall: 8,      // palace wall plaster
  lotus: 9,
  gable: 10,    // red gable boards
  leaf: 11,     // foliage (drawn by the cut-out program)
  masonry: 12,  // coursed embankment and island stone
} as const;

export interface MeshData {
  verts: Float32Array;
  /** Solid triangles first, then foliage triangles. */
  idx: Uint32Array;
  solidCount: number;
  leafCount: number;
  triangles: number;
}

/** The index ranges of a mesh after culling. */
export interface CulledIndices {
  idx: Uint32Array;
  solidCount: number;
  leafCount: number;
}

/**
 * Keeps the triangles that can reach a vertical wedge (apex in xz, heading in radians as in
 * camera space: forward = [sin, 0, cos], half-angle in radians). A triangle is dropped only when
 * all three corners lie outside the same side plane, so long cards crossing the view stay. The
 * planes are vertical: a point and its water-mirrored image always agree, so the reflection pass
 * shares the culled set.
 */
export function cullToWedge(mesh: MeshData, apex: V3, heading: number, half: number): CulledIndices {
  if (half >= Math.PI / 2 - 1e-3) return { idx: mesh.idx, solidCount: mesh.solidCount, leafCount: mesh.leafCount };
  // inward normals of the right and left planes, in xz
  const rx = -Math.cos(heading + half), rz = Math.sin(heading + half);
  const lx = Math.cos(heading - half), lz = -Math.sin(heading - half);
  const v = mesh.verts, n = v.length / VERTEX_FLOATS, side = new Uint8Array(n);
  for (let k = 0; k < n; k++) {
    const x = v[k * VERTEX_FLOATS]! - apex[0], z = v[k * VERTEX_FLOATS + 2]! - apex[2];
    side[k] = (x * rx + z * rz < 0 ? 1 : 0) | (x * lx + z * lz < 0 ? 2 : 0);
  }
  const src = mesh.idx, out = new Uint32Array(src.length);
  let o = 0, solidCount = 0;
  for (let t = 0; t < src.length; t += 3) {
    if (t === mesh.solidCount) solidCount = o;
    const a = src[t]!, b = src[t + 1]!, c = src[t + 2]!;
    if (side[a]! & side[b]! & side[c]!) continue;
    out[o++] = a; out[o++] = b; out[o++] = c;
  }
  if (mesh.solidCount >= src.length) solidCount = o;
  return { idx: out.slice(0, o), solidCount, leafCount: o - solidCount };
}

export class MeshBuilder {
  v: number[] = [];
  i: number[] = [];

  get vertexCount() { return this.v.length / VERTEX_FLOATS; }
  get triangleCount() { return this.i.length / 3; }

  vert(p: V3, n: V3, c: RGB, mat: number, u = 0, w = 0, ao = 1, sway = 0) {
    this.v.push(p[0], p[1], p[2], n[0], n[1], n[2], c[0], c[1], c[2], mat, u, w, ao, sway);
    return this.vertexCount - 1;
  }

  tri(a: number, b: number, c: number) { this.i.push(a, b, c); }
  quad(a: number, b: number, c: number, d: number) { this.i.push(a, b, c, a, c, d); }

  /** Flat quad from four corners in order, with a face normal and metre uvs. */
  face(a: V3, b: V3, c: V3, d: V3, col: RGB, mat: number, ao: [number, number, number, number] = [1, 1, 1, 1], uvScale = 1) {
    const n = normalize(cross(sub(b, a), sub(d, a)));
    const wu = len(sub(b, a)) * uvScale, wv = len(sub(d, a)) * uvScale;
    const i0 = this.vert(a, n, col, mat, 0, 0, ao[0]);
    const i1 = this.vert(b, n, col, mat, wu, 0, ao[1]);
    const i2 = this.vert(c, n, col, mat, wu, wv, ao[2]);
    const i3 = this.vert(d, n, col, mat, 0, wv, ao[3]);
    this.quad(i0, i1, i2, i3);
  }

  /** Axis box turned by yaw about +y; bottom face skipped unless asked. */
  box(c: V3, h: V3, col: RGB, mat: number, opts: { yaw?: number; bottom?: boolean; aoBottom?: number; top?: boolean } = {}) {
    const yaw = opts.yaw ?? 0, cs = Math.cos(yaw), sn = Math.sin(yaw);
    const P = (x: number, y: number, z: number): V3 => [c[0] + x * cs + z * sn, c[1] + y, c[2] - x * sn + z * cs];
    const [hx, hy, hz] = h;
    const lo = opts.aoBottom ?? 1;
    const side: [number, number, number, number] = [lo, lo, 1, 1];
    // +z, -z, +x, -x sides wound outward; corners go bottom-left, bottom-right, top-right, top-left.
    this.face(P(-hx, -hy, hz), P(hx, -hy, hz), P(hx, hy, hz), P(-hx, hy, hz), col, mat, side);
    this.face(P(hx, -hy, -hz), P(-hx, -hy, -hz), P(-hx, hy, -hz), P(hx, hy, -hz), col, mat, side);
    this.face(P(hx, -hy, hz), P(hx, -hy, -hz), P(hx, hy, -hz), P(hx, hy, hz), col, mat, side);
    this.face(P(-hx, -hy, -hz), P(-hx, -hy, hz), P(-hx, hy, hz), P(-hx, hy, -hz), col, mat, side);
    if (opts.top !== false) this.face(P(-hx, hy, hz), P(hx, hy, hz), P(hx, hy, -hz), P(-hx, hy, -hz), col, mat);
    if (opts.bottom) this.face(P(-hx, -hy, -hz), P(hx, -hy, -hz), P(hx, -hy, hz), P(-hx, -hy, hz), col, mat);
  }

  /** Box spanning p0..p1 horizontally, w wide and h tall (p0/p1 are the bottom centre line). */
  beam(p0: V3, p1: V3, w: number, h: number, col: RGB, mat: number, opts: { bottom?: boolean } = {}) {
    const dx = p1[0] - p0[0], dz = p1[2] - p0[2], l = Math.hypot(dx, dz);
    const yaw = Math.atan2(dx, dz);
    this.box([(p0[0] + p1[0]) / 2, (p0[1] + p1[1]) / 2 + h / 2, (p0[2] + p1[2]) / 2], [w / 2, h / 2, l / 2], col, mat,
      { yaw, bottom: opts.bottom });
  }

  /** Tapered tube from p0 to p1. */
  cylinder(p0: V3, p1: V3, r0: number, r1: number, seg: number, col: RGB, mat: number,
    opts: { cap?: boolean; ao0?: number; ao1?: number; sway0?: number; sway1?: number; uvU?: number } = {}) {
    const axis = sub(p1, p0), l = len(axis), a = normalize(axis);
    const ref: V3 = Math.abs(a[1]) < 0.9 ? [0, 1, 0] : [1, 0, 0];
    const t1 = normalize(cross(a, ref)), t2 = cross(t1, a);
    const slope = (r0 - r1) / Math.max(l, 1e-6);
    const base = this.vertexCount;
    for (let k = 0; k <= seg; k++) {
      const ang = (k / seg) * Math.PI * 2, ca = Math.cos(ang), sa = Math.sin(ang);
      const radial: V3 = [t1[0] * ca + t2[0] * sa, t1[1] * ca + t2[1] * sa, t1[2] * ca + t2[2] * sa];
      const n = normalize([radial[0] + a[0] * slope, radial[1] + a[1] * slope, radial[2] + a[2] * slope]);
      const u = (k / seg) * (opts.uvU ?? 2 * Math.PI * (r0 + r1) / 2);
      this.vert(add(p0, scale(radial, r0)), n, col, mat, u, 0, opts.ao0 ?? 1, opts.sway0 ?? 0);
      this.vert(add(p1, scale(radial, r1)), n, col, mat, u, l, opts.ao1 ?? 1, opts.sway1 ?? 0);
    }
    for (let k = 0; k < seg; k++) {
      const s0 = base + k * 2, s1 = s0 + 2;
      this.quad(s0, s1, s1 + 1, s0 + 1);
    }
    if (opts.cap) {
      const centre = this.vert(p1, a, col, mat, 0, 0, opts.ao1 ?? 1, opts.sway1 ?? 0);
      const ring = this.vertexCount;
      for (let k = 0; k <= seg; k++) {
        const ang = (k / seg) * Math.PI * 2;
        const radial: V3 = [t1[0] * Math.cos(ang) + t2[0] * Math.sin(ang), t1[1] * Math.cos(ang) + t2[1] * Math.sin(ang), t1[2] * Math.cos(ang) + t2[2] * Math.sin(ang)];
        this.vert(add(p1, scale(radial, r1)), a, col, mat, radial[0] * r1, radial[2] * r1, opts.ao1 ?? 1, opts.sway1 ?? 0);
      }
      for (let k = 0; k < seg; k++) this.tri(centre, ring + k, ring + k + 1);
    }
  }

  /** Smooth parametric patch; normals by central differences, flipped to face `outward` when given. */
  patch(nu: number, nv: number, at: (u: number, v: number) => V3, col: RGB | ((u: number, v: number) => RGB), mat: number,
    opts: { uv?: (u: number, v: number) => [number, number]; ao?: (u: number, v: number) => number; flip?: boolean; sway?: (u: number, v: number) => number } = {}) {
    const base = this.vertexCount, e = 1e-3;
    for (let j = 0; j <= nv; j++) {
      for (let k = 0; k <= nu; k++) {
        const u = k / nu, v = j / nv;
        const p = at(u, v);
        const du = sub(at(Math.min(1, u + e), v), at(Math.max(0, u - e), v));
        const dv = sub(at(u, Math.min(1, v + e)), at(u, Math.max(0, v - e)));
        let n = normalize(cross(du, dv));
        if (opts.flip) n = scale(n, -1);
        const uv = opts.uv ? opts.uv(u, v) : [u, v];
        const c = typeof col === 'function' ? col(u, v) : col;
        this.vert(p, n, c, mat, uv[0], uv[1], opts.ao ? opts.ao(u, v) : 1, opts.sway ? opts.sway(u, v) : 0);
      }
    }
    const row = nu + 1;
    for (let j = 0; j < nv; j++) {
      for (let k = 0; k < nu; k++) {
        const a = base + j * row + k, b = a + 1, c = a + row + 1, d = a + row;
        if (opts.flip) this.quad(a, d, c, b); else this.quad(a, b, c, d);
      }
    }
  }

  /** Ellipsoid with radii r turned by yaw; normals are the true ellipsoid normals. */
  ellipsoid(c: V3, r: V3, seg: number, rings: number, col: RGB, mat: number,
    opts: { yaw?: number; ao?: (up: number) => number; sway?: number; u?: number; w?: number; jitter?: (x: number, y: number, z: number) => number } = {}) {
    const yaw = opts.yaw ?? 0, cs = Math.cos(yaw), sn = Math.sin(yaw);
    const base = this.vertexCount;
    for (let j = 0; j <= rings; j++) {
      const phi = (j / rings) * Math.PI, sp = Math.sin(phi), cp = Math.cos(phi);
      for (let k = 0; k <= seg; k++) {
        const th = (k / seg) * Math.PI * 2;
        const ux = sp * Math.cos(th), uy = cp, uz = sp * Math.sin(th);
        const bump = opts.jitter ? opts.jitter(ux, uy, uz) : 1;
        const lx = ux * r[0] * bump, ly = uy * r[1] * bump, lz = uz * r[2] * bump;
        const nx0 = ux / r[0], ny0 = uy / r[1], nz0 = uz / r[2];
        const p: V3 = [c[0] + lx * cs + lz * sn, c[1] + ly, c[2] - lx * sn + lz * cs];
        const n = normalize([nx0 * cs + nz0 * sn, ny0, -nx0 * sn + nz0 * cs]);
        this.vert(p, n, col, mat, opts.u ?? 0, opts.w ?? uy, opts.ao ? opts.ao(uy) : 1, opts.sway ?? 0);
      }
    }
    const row = seg + 1;
    for (let j = 0; j < rings; j++) {
      for (let k = 0; k < seg; k++) {
        const a = base + j * row + k;
        this.quad(a, a + row, a + row + 1, a + 1);
      }
    }
  }

  /** Splits triangles into the solid and the foliage range by the material of their first vertex. */
  build(): MeshData {
    const solid: number[] = [], leaf: number[] = [];
    for (let t = 0; t < this.i.length; t += 3) {
      const a = this.i[t]!, target = this.v[a * VERTEX_FLOATS + 9] === MAT.leaf ? leaf : solid;
      target.push(a, this.i[t + 1]!, this.i[t + 2]!);
    }
    const idx = new Uint32Array(solid.length + leaf.length);
    idx.set(solid, 0);
    idx.set(leaf, solid.length);
    return { verts: new Float32Array(this.v), idx, solidCount: solid.length, leafCount: leaf.length, triangles: this.triangleCount };
  }
}

export function sub(a: V3, b: V3): V3 { return [a[0] - b[0], a[1] - b[1], a[2] - b[2]]; }
export function add(a: V3, b: V3): V3 { return [a[0] + b[0], a[1] + b[1], a[2] + b[2]]; }
export function scale(a: V3, k: number): V3 { return [a[0] * k, a[1] * k, a[2] * k]; }
export function cross(a: V3, b: V3): V3 { return [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]]; }
export function len(a: V3) { return Math.hypot(a[0], a[1], a[2]); }
export function normalize(a: V3): V3 { const l = len(a) || 1; return [a[0] / l, a[1] / l, a[2] / l]; }
export function lerp(a: number, b: number, t: number) { return a + (b - a) * t; }
export function smooth(a: number, b: number, x: number) { const t = Math.min(1, Math.max(0, (x - a) / (b - a))); return t * t * (3 - 2 * t); }

/** Deterministic PRNG (Mulberry32), duplicated from math-utils so the scene owns its seed stream. */
export function rng(seed: number): () => number {
  let a = seed >>> 0;
  return () => {
    a |= 0; a = (a + 0x6D2B79F5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}
