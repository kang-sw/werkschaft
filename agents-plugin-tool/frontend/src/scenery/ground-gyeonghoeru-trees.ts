// Tree, shrub, grass and rock builders for the gallery "gyeonghoeru" ground.
//
// Crowns are built from lobed blobs rather than smooth ellipsoids: a sphere
// pushed out along a few random directions, flattened underneath, darker in
// its folds and below. Several blobs overlap per limb so a crown reads as
// sub-clumps with gaps; the leaf shader then cuts ragged edges into them.
//
// Foliage vertices use MAT.leaf and carry their species in the albedo slot:
//   albedo.r species id (see LEAF), albedo.g per-tree seed, albedo.b crown kind
//   (0 clump, 1 willow strand, 2 flat leaf or grass blade)
//   uv.x per-clump tone (kind 0), uv.y height within the crown, sway weight last.
//
// Worker-safe: no DOM, window or document access.
import { MAT, MeshBuilder, add, cross, lerp, normalize, scale, sub } from './ground-gyeonghoeru-mesh.ts';
import type { RGB, V3 } from './ground-gyeonghoeru-mesh.ts';

export const LEAF = { pine: 0, willow: 1, ginkgo: 2, maple: 3, zelkova: 4, cherry: 5, frame: 6, shrub: 7, grass: 8 } as const;

export type Rand = () => number;
export const leafCol = (species: number, seed: number, kind = 0): RGB => [species, seed, kind];

export const BARK: RGB = [0.24, 0.21, 0.18];
const BARK_PINE_LOW: RGB = [0.31, 0.29, 0.27];   // grey, plated foot
const BARK_PINE_HIGH: RGB = [0.72, 0.33, 0.16];  // orange-red upper trunk and limbs

const clamp01 = (x: number) => Math.min(1, Math.max(0, x));
const dot = (a: V3, b: V3) => a[0] * b[0] + a[1] * b[1] + a[2] * b[2];

/** Mesh resolution [segments, rings] of a foliage blob per level of detail. */
const BLOB_RES: readonly (readonly [number, number])[] = [[8, 5], [6, 4], [5, 3]];

export interface BlobOptions {
  lod?: number;
  yaw?: number;
  /** Height within the crown, 0 foot to 1 top. */
  h?: number;
  sway?: number;
  /** Per-clump tone, 0..1. */
  tone?: number;
  /** Occlusion scale (a dark core clump uses less than 1). */
  ao?: number;
  lobes?: number;
  /** Underside squash, 1 round to 0 flat. */
  flatBottom?: number;
}

/** A lobed foliage clump centred at c with radii rad. */
export function blob(m: MeshBuilder, c: V3, rad: V3, col: RGB, r: Rand, o: BlobOptions = {}) {
  const [seg, rings] = BLOB_RES[Math.min(2, Math.max(0, o.lod ?? 0))]!;
  const yaw = o.yaw ?? r() * Math.PI * 2, cs = Math.cos(yaw), sn = Math.sin(yaw);
  const lobes: [V3, number][] = [];
  for (let k = 0, n = o.lobes ?? 5; k < n; k++) {
    const th = r() * Math.PI * 2, y = r() * 1.3 - 0.4, q = Math.sqrt(Math.max(0, 1 - y * y));
    lobes.push([[Math.cos(th) * q, y, Math.sin(th) * q], 0.20 + r() * 0.34]);
  }
  const fb = o.flatBottom ?? 0.6;
  const shape = (u: V3) => {
    let s = 0.74;
    for (const [d, w] of lobes) { const k = Math.max(0, dot(u, d)); s += w * k * k * k * k; }
    return s;
  };
  const at = (th: number, ph: number): [V3, number] => {
    const sp = Math.sin(ph), u: V3 = [sp * Math.cos(th), Math.cos(ph), sp * Math.sin(th)];
    const s = shape(u);
    const lx = u[0] * rad[0] * s, lz = u[2] * rad[2] * s, ly = (u[1] < 0 ? u[1] * fb : u[1]) * rad[1] * s;
    return [[c[0] + lx * cs + lz * sn, c[1] + ly, c[2] - lx * sn + lz * cs], s];
  };
  const base = m.vertexCount, e = 0.06, h = o.h ?? 0.5, ao0 = o.ao ?? 1, tone = o.tone ?? r(), sway = o.sway ?? 0.3;
  for (let j = 0; j <= rings; j++) {
    const ph = (j / rings) * Math.PI, up = Math.cos(ph);
    for (let k = 0; k <= seg; k++) {
      const th = (k / seg) * Math.PI * 2;
      const [p, s] = at(th, ph);
      let n: V3;
      if (j === 0 || j === rings) n = [0, up, 0];
      else {
        // surface normal from neighbouring points, softened toward the radial direction
        const du = sub(at(th + e, ph)[0], at(th - e, ph)[0]), dv = sub(at(th, ph + e)[0], at(th, ph - e)[0]);
        const radial = normalize(sub(p, c));
        n = normalize(cross(dv, du));
        if (dot(n, radial) < 0) n = scale(n, -1);
        n = normalize(add(scale(n, 0.6), scale(radial, 0.4)));
      }
      const fold = clamp01((s - 0.74) / 0.3);
      const ao = ao0 * (0.48 + 0.26 * fold + 0.26 * clamp01(up * 0.8 + 0.5));
      m.vert(p, n, col, MAT.leaf, tone, clamp01(h + 0.08 * up), ao, sway);
    }
  }
  const row = seg + 1;
  for (let j = 0; j < rings; j++) {
    for (let k = 0; k < seg; k++) { const a = base + j * row + k; m.quad(a, a + row, a + row + 1, a + 1); }
  }
}

/** A polyline from start along dir, bending by `bend` over its length and wandering by `wobble`. */
function bough(start: V3, dir: V3, length: number, segs: number, r: Rand, bend: V3 = [0, 0, 0], wobble = 0.2): V3[] {
  const pts: V3[] = [start];
  let p = start, d = normalize(dir);
  for (let k = 0; k < segs; k++) {
    d = normalize(add(d, add(scale(bend, 1 / segs), [(r() - 0.5) * wobble, (r() - 0.5) * wobble * 0.4, (r() - 0.5) * wobble])));
    p = add(p, scale(d, length / segs));
    pts.push(p);
  }
  return pts;
}

function pointAt(pts: readonly V3[], t: number): V3 {
  const n = pts.length - 1, x = clamp01(t) * n, k = Math.min(n - 1, Math.floor(x)), f = x - k;
  const a = pts[k]!, b = pts[k + 1]!;
  return [lerp(a[0], b[0], f), lerp(a[1], b[1], f), lerp(a[2], b[2], f)];
}

function chain(m: MeshBuilder, pts: readonly V3[], r0: number, r1: number, sides: number, col: (t: number) => RGB,
  sway0 = 0, sway1 = 0, ao0 = 1) {
  const n = pts.length - 1;
  for (let k = 0; k < n; k++) {
    const t0 = k / n, t1 = (k + 1) / n;
    m.cylinder(pts[k]!, pts[k + 1]!, lerp(r0, r1, t0), lerp(r0, r1, t1), sides, col((t0 + t1) / 2), MAT.bark,
      { ao0: k === 0 ? ao0 : 1, sway0: lerp(sway0, sway1, t0), sway1: lerp(sway0, sway1, t1) });
  }
}

const pineBark = (t: number): RGB => {
  const k = clamp01((t - 0.15) / 0.6);
  return [lerp(BARK_PINE_LOW[0], BARK_PINE_HIGH[0], k), lerp(BARK_PINE_LOW[1], BARK_PINE_HIGH[1], k), lerp(BARK_PINE_LOW[2], BARK_PINE_HIGH[2], k)];
};

/** A cluster of two to four lumpy needle pads around c, each with its own tone. */
function padCluster(m: MeshBuilder, c: V3, w: number, r: Rand, seed: number, h: number, lod: number, tone: number) {
  const n = lod > 1 ? 2 : lod ? 2 + Math.floor(r() * 2) : 3 + Math.floor(r() * 2.4);
  const col = leafCol(LEAF.pine, seed, 0);
  for (let k = 0; k < n; k++) {
    const a = r() * Math.PI * 2, o = k === 0 ? 0 : w * (0.40 + 0.35 * r());
    const cc: V3 = [c[0] + Math.sin(a) * o, c[1] + (k === 0 ? 0.12 * w : (r() - 0.35) * 0.5 * w), c[2] + Math.cos(a) * o];
    // flat, layered pads: wide and thin, the shader frays them into needle tufts
    const s = w * (k === 0 ? 0.82 : 0.48 + 0.3 * r()), flat = 0.34 + r() * 0.14;
    blob(m, cc, [s, s * flat, s * (0.72 + 0.28 * r())], col, r, {
      lod: Math.min(2, lod + (k ? 1 : 0) + 1), h, sway: 0.55, tone: clamp01(tone + (r() - 0.5) * 0.35), lobes: 6, flatBottom: 0.35,
    });
  }
}

/** Korean red pine: an S-leaning trunk reddening upward, often forked, long limbs sweeping up to clumped needle pads. */
export function pine(m: MeshBuilder, base: V3, r: Rand, size = 1, lod = 0) {
  const H = (10 + r() * 5) * size, seed = r(), tone = r();
  const az = r() * Math.PI * 2, lean = 0.12 + r() * 0.34, sw = (r() - 0.5) * 0.5;
  const ld: V3 = [Math.sin(az), 0, Math.cos(az)], side: V3 = [Math.cos(az), 0, -Math.sin(az)];
  const segs = lod > 1 ? 3 : 6, pts: V3[] = [base];
  let p = base;
  for (let k = 0; k < segs; k++) {
    const t = (k + 0.5) / segs;
    // leans hard at the foot and swings back toward the top
    const off = lean * (1.3 - 1.5 * t), wob = sw * Math.sin(t * Math.PI * 1.7);
    const d = normalize([ld[0] * off + side[0] * wob, 1, ld[2] * off + side[2] * wob]);
    p = add(p, scale(d, H / segs));
    pts.push(p);
  }
  const sides = lod > 1 ? 4 : lod ? 5 : 6;
  chain(m, pts, 0.40 * size, 0.10 * size, sides, pineBark, 0, 0.2, 0.6);
  const leaders: { pts: V3[]; t0: number; limbs: number; rad: number }[] = [{ pts, t0: 0.45, limbs: lod > 1 ? 2 : lod ? 5 + Math.floor(r() * 2) : 6 + Math.floor(r() * 3), rad: 1 }];
  if (lod < 2 && r() < 0.55) {
    const tf = 0.5 + r() * 0.18, at = pointAt(pts, tf);
    const fa = az + Math.PI * (0.6 + r() * 0.8);
    const fork = bough(at, [Math.sin(fa) * 0.6, 1, Math.cos(fa) * 0.6], H * (1 - tf) * (0.75 + r() * 0.25), 3, r, [0, 0.3, 0], 0.25);
    chain(m, fork, 0.20 * size, 0.07 * size, sides - 1, t => pineBark(0.6 + 0.4 * t), 0.1, 0.3);
    leaders.push({ pts: fork, t0: 0.25, limbs: 3 + Math.floor(r() * 2), rad: 0.7 });
  }
  for (const L of leaders) {
    for (let k = 0; k < L.limbs; k++) {
      const t = lerp(L.t0, 0.93, (k + 0.3 + r() * 0.5) / L.limbs);
      const at = pointAt(L.pts, t);
      const ang = k * 2.39996 + r() * 1.2 + az, out: V3 = [Math.sin(ang), 0, Math.cos(ang)];
      const reach = Math.max(1.0, (1.8 + r() * 2.4) * size * (1.2 - 0.6 * t) * L.rad);
      const mid: V3 = add(at, [out[0] * reach * 0.55, (-0.25 + r() * 0.3) * reach * 0.3, out[2] * reach * 0.55]);
      const tip: V3 = add(mid, [out[0] * reach * 0.45 + (r() - 0.5) * 0.6, (0.25 + r() * 0.35) * reach * 0.5, out[2] * reach * 0.45 + (r() - 0.5) * 0.6]);
      if (lod < 2) {
        m.cylinder(at, mid, 0.12 * size * L.rad, 0.07 * size, 4, BARK_PINE_HIGH, MAT.bark, { sway0: 0.15, sway1: 0.3 });
        m.cylinder(mid, tip, 0.07 * size, 0.035 * size, 4, BARK_PINE_HIGH, MAT.bark, { sway0: 0.3, sway1: 0.45 });
      }
      const w = (1.5 + r() * 1.2) * size * (1.1 - 0.3 * t);
      padCluster(m, add(tip, [0, 0.15 * w, 0]), w, r, seed, t, lod, tone);
      if (lod < 2 && r() < (lod ? 0.3 : 0.6)) padCluster(m, add(mid, [0, 0.35 * size, 0]), w * 0.6, r, seed, t - 0.05, lod + 1, tone);
    }
    // the crown of each leader: a broad irregular umbrella
    const top = L.pts[L.pts.length - 1]!;
    padCluster(m, add(top, [0, 0.3 * size, 0]), (1.8 + r() * 1.0) * size * L.rad, r, seed, 1, lod, tone);
  }
}

/** Weeping willow: a crooked leaning trunk, a lobed crown and curtains of hanging strands. */
export function willow(m: MeshBuilder, base: V3, r: Rand, size = 1, lod = 0) {
  const seed = r(), H = (6.5 + r() * 2) * size, tone = r();
  const az = r() * Math.PI * 2, lean = 0.25 + r() * 0.25;
  const trunk = bough(base, [Math.sin(az) * lean, 1, Math.cos(az) * lean], H * 0.5, 3, r, [-Math.sin(az) * lean * 0.6, 0, -Math.cos(az) * lean * 0.6], 0.3);
  chain(m, trunk, 0.48 * size, 0.30 * size, lod ? 5 : 7, () => BARK, 0, 0.05, 0.6);
  const top = trunk[trunk.length - 1]!;
  const crown: V3 = [top[0], top[1] + H * 0.24, top[2]], R = 3.6 * size;
  const col = leafCol(LEAF.willow, seed, 0);
  for (let k = 0; k < 6; k++) {
    const a = k * 1.7 + r(), o = k === 0 ? 0 : (1.3 + r() * 1.2) * size;
    const tip: V3 = [crown[0] + Math.sin(a) * o, crown[1] + 0.1 + r() * 0.8, crown[2] + Math.cos(a) * o];
    if (k < 4) m.cylinder(top, tip, 0.2 * size, 0.08 * size, 5, BARK, MAT.bark);
    const s = R * (0.32 + 0.14 * r());
    blob(m, add(tip, [0, 0.3 * size, 0]), [s, s * 0.8, s], col, r,
      { lod: lod + 1, h: 0.85, sway: 0.3, tone: clamp01(tone + (r() - 0.5) * 0.4), lobes: 5 });
  }
  // strands: tangential ribbons hanging from the crown's shoulder, in loose curtains
  const N = Math.round((lod ? 140 : 230) * size), curtains = 7 + Math.floor(r() * 5), phase = r() * 6;
  for (let k = 0; k < N; k++) {
    const az2 = ((Math.floor(r() * curtains) + 0.5 + (r() - 0.5) * 0.7) / curtains) * Math.PI * 2 + phase;
    const rad = R * (0.4 + 0.7 * Math.sqrt(r()));
    const out: V3 = [Math.sin(az2), 0, Math.cos(az2)], sd: V3 = [Math.cos(az2), 0, -Math.sin(az2)];
    const start: V3 = [crown[0] + out[0] * rad, crown[1] + (1 - rad / R) * 1.4 * size + r() * 0.6, crown[2] + out[2] * rad];
    const L = (2.0 + r() * 3.8) * size * (0.6 + 0.5 * rad / R), wid = (0.07 + r() * 0.06) * size;
    const segs = 4, row = m.vertexCount;
    for (let j = 0; j <= segs; j++) {
      const t = j / segs, drop = L * t, flare = 0.55 * t * (1 - 0.4 * t) * size;
      const c: V3 = [start[0] + out[0] * flare, start[1] - drop, start[2] + out[2] * flare];
      const w = wid * (1 - 0.6 * t), n = normalize([out[0], 0.35 - 0.6 * t, out[2]]);
      for (const s of [-1, 1]) m.vert([c[0] + sd[0] * w * s, c[1], c[2] + sd[2] * w * s], n, leafCol(LEAF.willow, seed, 1), MAT.leaf, s, 0.9 - 0.6 * t, 0.85 - 0.25 * t, 0.3 + 1.1 * t);
    }
    for (let j = 0; j < segs; j++) { const a = row + j * 2; m.quad(a, a + 1, a + 3, a + 2); }
  }
}

type Shape = { height: number; spread: number; up: number };
const BROADLEAF_SHAPE: Record<number, Shape> = {
  [LEAF.ginkgo]: { height: 1.15, spread: 0.7, up: 1.9 },
  [LEAF.maple]: { height: 0.82, spread: 1.0, up: 1.1 },
  [LEAF.zelkova]: { height: 1.0, spread: 1.25, up: 1.0 },
  [LEAF.cherry]: { height: 0.8, spread: 1.15, up: 0.85 },
};

/** Broadleaf tree: a forked trunk, scaffold limbs that split again, and a clump at every twig end around a darker core. */
export function broadleaf(m: MeshBuilder, base: V3, r: Rand, species: number, size = 1, lod = 0) {
  const sh = BROADLEAF_SHAPE[species] ?? BROADLEAF_SHAPE[LEAF.zelkova]!;
  // low, wide crowns on a short trunk that forks early; a crown reaches down to hide most of it
  const H = (7 + r() * 4.5) * size * sh.height, seed = r(), tone = r();
  const R = (3.4 + r() * 1.8) * size * sh.spread;
  const az = r() * Math.PI * 2, lean = 0.05 + r() * 0.14;
  const forkY = H * (0.16 + r() * 0.10);
  const trunk = bough(base, [Math.sin(az) * lean, 1, Math.cos(az) * lean], forkY, lod > 1 ? 1 : 2, r, [0, 0, 0], 0.2);
  chain(m, trunk, 0.38 * size, 0.28 * size, lod > 1 ? 4 : lod ? 5 : 6, () => BARK, 0, 0.1, 0.6);
  const fork = trunk[trunk.length - 1]!, col = leafCol(species, seed, 0);
  const tn = () => clamp01(tone + (r() - 0.5) * 0.5);
  if (lod < 2 && r() < 0.45) {
    // a second stem from the foot, leaning away and lost in the crown
    const a2 = az + Math.PI * (0.7 + 0.6 * r());
    const stem = bough(base, [Math.sin(a2) * 0.45, 1, Math.cos(a2) * 0.45], H * 0.42, 2, r, [0, 0.2, 0], 0.2);
    chain(m, stem, 0.24 * size, 0.12 * size, lod ? 4 : 5, () => BARK, 0, 0.2, 0.6);
  }
  if (lod > 1) {
    const cy = base[1] + H * 0.56, n = 3 + Math.floor(r() * 2);
    for (let k = 0; k < n; k++) {
      const a = k * 2.39996 + r(), o = k === 0 ? 0 : R * (0.42 + 0.3 * r()), up = k === 0 ? 0.3 : r() * 0.6 - 0.2;
      const s = R * (0.58 + 0.25 * r()) * (k === 0 ? 1.1 : 1);
      blob(m, [fork[0] + Math.sin(a) * o, cy + up * R * 0.7, fork[2] + Math.cos(a) * o], [s, s * 0.8, s * 0.95], col, r,
        { lod: 2, h: 0.5 + up * 0.4, sway: 0.15, tone: tn(), lobes: 3 });
    }
    return;
  }
  blob(m, [fork[0], base[1] + H * 0.52, fork[2]], [R * 0.7, R * 0.52, R * 0.7], col, r, { lod: lod + 1, h: 0.4, ao: 0.62, sway: 0.2, tone: tn(), lobes: 3 });
  // a low skirt of clumps hanging out over the fork
  for (let k = 0; k < 2; k++) {
    const a = az + k * Math.PI + (r() - 0.5) * 1.2, s = R * (0.36 + 0.1 * r());
    blob(m, [fork[0] + Math.sin(a) * R * 0.62, base[1] + forkY + s * 0.55, fork[2] + Math.cos(a) * R * 0.62], [s, s * 0.7, s], col, r,
      { lod: Math.min(2, lod + 1), h: 0.3, ao: 0.8, sway: 0.3, tone: tn(), lobes: 4 });
  }
  const scaffolds = lod ? 3 : 3 + (r() < 0.5 ? 1 : 0);
  const L = (H - forkY) * (0.62 + r() * 0.2);
  for (let s0 = 0; s0 < scaffolds; s0++) {
    const a = (s0 / scaffolds) * Math.PI * 2 + az + (r() - 0.5) * 0.9;
    const sc = bough(fork, [Math.sin(a), sh.up * (0.55 + 0.35 * r()), Math.cos(a)], L * 0.6, lod ? 1 : 2, r, [0, 0.2, 0], 0.3);
    chain(m, sc, 0.2 * size, 0.12 * size, lod ? 4 : 5, () => BARK, 0.1, 0.3);
    const mid = sc[sc.length - 1]!;
    // a clump on the scaffold itself, then one at the middle and one at the end of each twig
    const s0b = R * (0.30 + 0.12 * r());
    blob(m, add(mid, [0, s0b * 0.3, 0]), [s0b, s0b * 0.8, s0b], col, r, { lod: lod + 1, h: clamp01((mid[1] - base[1]) / H), sway: 0.3, tone: tn(), ao: 0.8 });
    for (let c = 0; c < 2; c++) {
      const a2 = a + (c ? 0.5 : -0.5) + (r() - 0.5) * 0.5;
      const tip = add(mid, scale(normalize([Math.sin(a2), sh.up * (0.7 + 0.5 * r()), Math.cos(a2)]), L * (0.4 + 0.2 * r())));
      m.cylinder(mid, tip, 0.11 * size, 0.05 * size, 4, BARK, MAT.bark, { sway0: 0.3, sway1: 0.6 });
      const s = R * (0.34 + 0.14 * r());
      blob(m, add(tip, [0, s * 0.2, 0]), [s, s * (0.7 + 0.2 * r()), s * (0.85 + 0.2 * r())], col, r,
        { lod: lod + 1, h: clamp01((tip[1] - base[1]) / H), sway: 0.4, tone: tn() });
      const mt = pointAt([mid, tip], 0.5 + 0.2 * r()), sm = s * (0.6 + 0.25 * r());
      blob(m, add(mt, [(r() - 0.5) * s, sm * 0.3, (r() - 0.5) * s]), [sm, sm * 0.8, sm], col, r,
        { lod: lod + 1, h: clamp01((mt[1] - base[1]) / H), sway: 0.35, tone: tn() });
    }
  }
  const s = R * (0.45 + 0.12 * r());
  blob(m, [fork[0] + Math.sin(az) * R * 0.2, base[1] + H * 0.88, fork[2] + Math.cos(az) * R * 0.2], [s, s * 0.75, s], col, r,
    { lod, h: 1, sway: 0.4, tone: tn() });
}

/** A low shrub of two to four clumps (boxwood or azalea, by seed). */
export function shrub(m: MeshBuilder, base: V3, r: Rand, size = 1, lod = 0) {
  const seed = r(), tone = r(), n = 2 + Math.floor(r() * 3), col = leafCol(LEAF.shrub, seed, 0);
  for (let k = 0; k < n; k++) {
    const a = r() * Math.PI * 2, o = k === 0 ? 0 : (0.4 + 0.5 * r()) * size, s = (0.55 + 0.5 * r()) * size * (k === 0 ? 1.2 : 1);
    blob(m, [base[0] + Math.sin(a) * o, base[1] + s * 0.42, base[2] + Math.cos(a) * o], [s, s * (0.62 + 0.2 * r()), s * (0.85 + 0.2 * r())], col, r,
      { lod: Math.min(2, lod + 1), h: 0.25 + 0.3 * r(), sway: 0.1, tone: clamp01(tone + (r() - 0.5) * 0.3), lobes: 3, flatBottom: 0.3 });
  }
}

/** A grass tuft: a handful of leaning blades. */
export function tuft(m: MeshBuilder, base: V3, r: Rand, size = 1) {
  const seed = r(), col = leafCol(LEAF.grass, seed, 2);
  for (let k = 0; k < 8; k++) {
    const a = r() * Math.PI * 2, lean = 0.25 + 0.6 * r(), hgt = (0.3 + 0.5 * r()) * size, w = 0.06 * size;
    const root: V3 = [base[0] + Math.sin(a) * 0.09 * size, base[1] - 0.03, base[2] + Math.cos(a) * 0.09 * size];
    const sd: V3 = [Math.cos(a), 0, -Math.sin(a)];
    const tip: V3 = [root[0] + Math.sin(a) * lean * hgt, root[1] + hgt, root[2] + Math.cos(a) * lean * hgt];
    const n = normalize([Math.sin(a) * 0.4, 1, Math.cos(a) * 0.4]);
    const i0 = m.vert(add(root, scale(sd, w)), n, col, MAT.leaf, 0, 0, 0.55, 0);
    const i1 = m.vert(add(root, scale(sd, -w)), n, col, MAT.leaf, 0, 0, 0.55, 0);
    const i2 = m.vert(tip, n, col, MAT.leaf, 0, 1, 1, 0.5);
    m.tri(i0, i1, i2);
  }
}

/** A half-sunken grey boulder. */
export function rock(m: MeshBuilder, base: V3, r: Rand, size = 1) {
  const s = (0.35 + 0.6 * r()) * size, ph = r() * 40, g = 0.40 + 0.16 * r();
  m.ellipsoid([base[0], base[1] + s * 0.12, base[2]], [s * (0.9 + 0.4 * r()), s * (0.5 + 0.25 * r()), s * (0.8 + 0.3 * r())], 6, 4,
    [g * 1.03, g, g * 0.93], MAT.stone, {
      yaw: r() * Math.PI, ao: up => 0.5 + 0.5 * Math.max(0, up),
      jitter: (x, y, z) => 1 + 0.14 * Math.sin(3.1 * x + 2.3 * z + ph) + 0.08 * Math.sin(5.3 * y + 4.1 * x + ph * 1.7),
    });
}
