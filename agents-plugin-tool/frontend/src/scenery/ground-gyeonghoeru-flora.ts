// Trees and water plants for the gallery "gyeonghoeru" ground: old red pines
// with layered needle pads, weeping willows, autumn deciduous trees around the
// pond and behind the palace walls, dry lotus stands in the water, and a near
// branch of yellow leaves that frames the view.
//
// Foliage vertices use MAT.leaf and carry their species in the albedo slot:
//   albedo.r species id (see LEAF), albedo.g per-tree seed, albedo.b crown kind
//   uv.y height within the crown (0 foot, 1 top), sway weight in the last slot.
// The leaf shader colours them by season and cuts ragged silhouettes.
//
// Worker-safe: no DOM, window or document access.
import { MAT, MeshBuilder, add, lerp, normalize, rng, scale } from './ground-gyeonghoeru-mesh.ts';
import type { RGB, V3 } from './ground-gyeonghoeru-mesh.ts';
import { SITE } from './ground-gyeonghoeru-pavilion.ts';

export const LEAF = { pine: 0, willow: 1, ginkgo: 2, maple: 3, zelkova: 4, cherry: 5, frame: 6 } as const;

const BARK_PINE_LOW: RGB = [0.24, 0.20, 0.17];
const BARK_PINE_HIGH: RGB = [0.58, 0.30, 0.17];
const BARK: RGB = [0.24, 0.21, 0.18];

type Rand = () => number;
const leafCol = (species: number, seed: number, kind = 0): RGB => [species, seed, kind];

/** Korean red pine: a leaning, kinked trunk that reddens upward and flat needle pads on near-level limbs. */
export function pine(m: MeshBuilder, base: V3, r: Rand, size = 1) {
  const H = (9 + r() * 5) * size, seed = r();
  const lean = r() * Math.PI * 2, tilt = 0.10 + r() * 0.22;
  const pts: V3[] = [base];
  let p = base, dir = normalize([Math.sin(lean) * tilt, 1, Math.cos(lean) * tilt]);
  const segs = 5;
  for (let k = 0; k < segs; k++) {
    const kink = (r() - 0.5) * 0.5;
    dir = normalize([dir[0] + kink * Math.cos(lean), dir[1], dir[2] - kink * Math.sin(lean)]);
    p = add(p, scale(dir, H / segs));
    pts.push(p);
  }
  for (let k = 0; k < segs; k++) {
    const t = k / segs, rad0 = lerp(0.36, 0.12, t) * size, rad1 = lerp(0.36, 0.12, (k + 1) / segs) * size;
    const col: RGB = [lerp(BARK_PINE_LOW[0], BARK_PINE_HIGH[0], t), lerp(BARK_PINE_LOW[1], BARK_PINE_HIGH[1], t), lerp(BARK_PINE_LOW[2], BARK_PINE_HIGH[2], t)];
    m.cylinder(pts[k]!, pts[k + 1]!, rad0, rad1, 7, col, MAT.bark, { ao0: k === 0 ? 0.6 : 0.85, sway0: t * 0.2, sway1: (k + 1) / segs * 0.2 });
  }
  // limbs from the upper trunk, each ending in one or two pads
  const limbs = 4 + Math.floor(r() * 4);
  for (let k = 0; k < limbs; k++) {
    const t = 0.45 + 0.55 * (k / limbs) + (r() - 0.5) * 0.08;
    const seg = Math.min(segs - 1, Math.floor(t * segs)), f = t * segs - seg;
    const a = pts[seg]!, b = pts[seg + 1]!;
    const at: V3 = [lerp(a[0], b[0], f), lerp(a[1], b[1], f), lerp(a[2], b[2], f)];
    const ang = k * 2.4 + r() * 0.8, reach = (2.0 + r() * 2.6) * size * (1.1 - 0.5 * t);
    const tip: V3 = [at[0] + Math.sin(ang) * reach, at[1] + (r() * 0.6 - 0.1) * size, at[2] + Math.cos(ang) * reach];
    m.cylinder(at, tip, 0.11 * size, 0.05 * size, 5, BARK_PINE_HIGH, MAT.bark, { sway1: 0.4 });
    pad(m, tip, (1.5 + r() * 1.3) * size, r, seed, t);
    if (r() < 0.6) pad(m, [lerp(at[0], tip[0], 0.55), lerp(at[1], tip[1], 0.55) + 0.35 * size, lerp(at[2], tip[2], 0.55)], (1.0 + r() * 0.8) * size, r, seed, t);
  }
  pad(m, add(pts[segs]!, [0, 0.3 * size, 0]), (1.9 + r() * 1.0) * size, r, seed, 1);
}

function pad(m: MeshBuilder, c: V3, w: number, r: Rand, seed: number, height: number) {
  const yaw = r() * Math.PI, flat = 0.30 + r() * 0.12;
  m.ellipsoid(c, [w, w * flat, w * (0.7 + r() * 0.3)], 10, 5, leafCol(LEAF.pine, seed, 0), MAT.leaf, {
    yaw, w: height, sway: 0.6, ao: up => 0.55 + 0.45 * Math.max(0, up),
    jitter: (x, _y, z) => 1 + 0.10 * Math.sin(5 * Math.atan2(z, x) + seed * 20),
  });
}

/** Weeping willow: a short trunk, a crown and curtains of hanging strands. */
export function willow(m: MeshBuilder, base: V3, r: Rand, size = 1) {
  const seed = r(), H = (6.5 + r() * 2) * size;
  const top: V3 = [base[0] + (r() - 0.5) * 1.2, base[1] + H * 0.55, base[2] + (r() - 0.5) * 1.2];
  m.cylinder(base, top, 0.45 * size, 0.28 * size, 8, BARK, MAT.bark, { ao0: 0.6 });
  const crown: V3 = [top[0], base[1] + H * 0.78, top[2]], R = 3.6 * size;
  for (let k = 0; k < 4; k++) {
    const a = k * 1.7 + r(), o = k === 0 ? 0 : 1.6 * size;
    m.cylinder(top, [crown[0] + Math.sin(a) * o, crown[1] + 0.6, crown[2] + Math.cos(a) * o], 0.2 * size, 0.08 * size, 5, BARK, MAT.bark);
    m.ellipsoid([crown[0] + Math.sin(a) * o, crown[1] + 0.8 * size, crown[2] + Math.cos(a) * o], [R * 0.62, R * 0.42, R * 0.62], 9, 5,
      leafCol(LEAF.willow, seed, 0), MAT.leaf, { yaw: a, w: 0.9, sway: 0.3, ao: up => 0.6 + 0.4 * Math.max(0, up) });
  }
  // strands: tangential ribbons hanging from the crown's shoulder
  const N = Math.round(190 * size);
  for (let k = 0; k < N; k++) {
    const az = r() * Math.PI * 2, rad = R * (0.35 + 0.75 * Math.sqrt(r()));
    const out: V3 = [Math.sin(az), 0, Math.cos(az)], side: V3 = [Math.cos(az), 0, -Math.sin(az)];
    const start: V3 = [crown[0] + out[0] * rad, crown[1] + (1 - rad / R) * 1.6 * size + r() * 0.6, crown[2] + out[2] * rad];
    const L = (2.6 + r() * 3.2) * size * (0.6 + 0.5 * rad / R), wid = (0.13 + r() * 0.09) * size;
    const segs = 5, row = m.vertexCount;
    for (let j = 0; j <= segs; j++) {
      const t = j / segs, drop = L * t, flare = 0.55 * t * (1 - 0.4 * t) * size;
      const c: V3 = [start[0] + out[0] * flare, start[1] - drop, start[2] + out[2] * flare];
      const w = wid * (1 - 0.6 * t);
      const n = normalize([out[0], 0.35 - 0.6 * t, out[2]]);
      for (const s of [-1, 1]) m.vert([c[0] + side[0] * w * s, c[1], c[2] + side[2] * w * s], n, leafCol(LEAF.willow, seed, 1), MAT.leaf, s, 0.9 - 0.6 * t, 0.85 - 0.25 * t, 0.3 + 1.1 * t);
    }
    for (let j = 0; j < segs; j++) { const a = row + j * 2; m.quad(a, a + 1, a + 3, a + 2); }
  }
}

/** Broadleaf tree: forked trunk and a crown of overlapping rounded clumps. */
export function broadleaf(m: MeshBuilder, base: V3, r: Rand, species: number, size = 1, lod = 0) {
  const seed = r(), H = (8 + r() * 6) * size;
  const top: V3 = [base[0] + (r() - 0.5) * 1.5 * size, base[1] + H * 0.45, base[2] + (r() - 0.5) * 1.5 * size];
  m.cylinder(base, top, 0.38 * size, 0.24 * size, lod ? 5 : 7, BARK, MAT.bark, { ao0: 0.6 });
  const crown: V3 = [top[0], base[1] + H * 0.68, top[2]], R = (3.0 + r() * 1.6) * size;
  const clumps = lod ? 4 : 7;
  for (let k = 0; k < clumps; k++) {
    const a = k * 2.39996 + r(), up = k === 0 ? 0.6 : r() * 0.9 - 0.15, o = k === 0 ? 0 : R * (0.45 + 0.35 * r());
    const c: V3 = [crown[0] + Math.sin(a) * o, crown[1] + up * R * 0.8, crown[2] + Math.cos(a) * o];
    if (!lod && k > 0 && k < 5) m.cylinder(top, [lerp(top[0], c[0], 0.8), lerp(top[1], c[1], 0.8), lerp(top[2], c[2], 0.8)], 0.16 * size, 0.06 * size, 4, BARK, MAT.bark);
    const s = R * (0.55 + 0.3 * r()) * (k === 0 ? 1.15 : 1);
    m.ellipsoid(c, [s, s * (0.78 + 0.2 * r()), s * (0.9 + 0.2 * r())], lod ? 8 : 10, lod ? 4 : 6, leafCol(species, seed, 0), MAT.leaf, {
      yaw: a, w: 0.35 + 0.5 * (c[1] - base[1]) / H, sway: lod ? 0.15 : 0.35, ao: u => 0.5 + 0.5 * Math.max(0, u),
      jitter: (x, y, z) => 1 + 0.12 * Math.sin(4 * Math.atan2(z, x) + 3 * y + seed * 30),
    });
  }
}

/** Dry lotus: bent stems, seed heads and curled leaves standing out of the water. */
export function lotusStand(m: MeshBuilder, cx: number, cz: number, rx: number, rz: number, count: number, r: Rand) {
  for (let k = 0; k < count; k++) {
    const a = r() * Math.PI * 2, d = Math.sqrt(r());
    const x = cx + Math.cos(a) * rx * d, z = cz + Math.sin(a) * rz * d;
    const h = 0.4 + r() * 1.1, bend = r() * Math.PI * 2, lean = 0.12 + r() * 0.3;
    const mid: V3 = [x + Math.sin(bend) * lean * 0.3, h * 0.65, z + Math.cos(bend) * lean * 0.3];
    const tip: V3 = [x + Math.sin(bend) * lean, h, z + Math.cos(bend) * lean];
    const seed = r();
    const col: RGB = [seed, 0, 0];
    m.cylinder([x, -0.2, z], mid, 0.016, 0.014, 3, col, MAT.lotus, { uvU: 0 });
    m.cylinder(mid, tip, 0.014, 0.012, 3, col, MAT.lotus, { uvU: 0 });
    if (r() < 0.45) {
      // seed head: a small inverted cone
      m.cylinder(tip, add(tip, [Math.sin(bend) * 0.05, 0.07, Math.cos(bend) * 0.05]), 0.03, 0.075, 6, [seed, 1, 0], MAT.lotus, { cap: true });
    } else {
      // curled dry leaf drooping from the stem head
      const yaw = r() * Math.PI * 2, s = 0.16 + r() * 0.22;
      m.ellipsoid(add(tip, [Math.sin(bend) * s * 0.6, -s * 0.25, Math.cos(bend) * s * 0.6]), [s, s * 0.45, s * 0.8], 6, 3, [seed, 2, 0], MAT.lotus, { yaw });
    }
  }
}

/**
 * A short drooping branch of small yellow leaves reaching into the top corner of a view from `origin`
 * (just outside the frame) toward `out`; `size` is roughly its reach in metres.
 */
export function framingBranch(m: MeshBuilder, origin: V3, out: V3, r: Rand, size = 1) {
  const seed = r(), side = normalize([out[2], 0, -out[0]]);
  let p = origin, dir = normalize([out[0], 0.12, out[2]]);
  const main: V3[] = [p];
  const segs = 6;
  for (let k = 0; k < segs; k++) {
    dir = normalize([dir[0] + (r() - 0.5) * 0.35, dir[1] - 0.09, dir[2] + (r() - 0.5) * 0.35]);
    p = add(p, scale(dir, size / segs));
    main.push(p);
  }
  for (let k = 0; k < segs; k++) m.cylinder(main[k]!, main[k + 1]!, lerp(0.030, 0.008, k / segs) * size, lerp(0.030, 0.008, (k + 1) / segs) * size, 5, BARK, MAT.bark, { sway0: k / segs, sway1: (k + 1) / segs });
  // hanging twigs with leaves clustered toward their tips
  const twigs = 30;
  for (let k = 0; k < twigs; k++) {
    const t = 0.08 + 0.92 * (k / twigs), seg = Math.min(segs - 1, Math.floor(t * segs)), f = t * segs - seg;
    const a = main[seg]!, b = main[seg + 1]!;
    const q: V3 = [lerp(a[0], b[0], f), lerp(a[1], b[1], f), lerp(a[2], b[2], f)];
    const L = (0.08 + r() * 0.26) * size * (0.6 + 0.6 * t), sideOff = (r() - 0.5) * 0.55 * size, fwd = (r() - 0.3) * 0.25 * size;
    const end: V3 = [q[0] + side[0] * sideOff + out[0] * fwd, q[1] - L, q[2] + side[2] * sideOff + out[2] * fwd];
    m.cylinder(q, end, 0.004 * size, 0.002 * size, 3, BARK, MAT.bark, { sway0: t, sway1: 1 });
    const leaves = 10 + Math.floor(r() * 9);
    for (let j = 0; j < leaves; j++) {
      const u = Math.sqrt((j + r() * 0.7) / leaves);
      const at: V3 = [lerp(q[0], end[0], u) + (r() - 0.5) * 0.04 * size, lerp(q[1], end[1], u), lerp(q[2], end[2], u) + (r() - 0.5) * 0.04 * size];
      leaf(m, at, (0.011 + r() * 0.010) * size, r, seed, t);
    }
  }
}

function leaf(m: MeshBuilder, at: V3, s: number, r: Rand, seed: number, t: number) {
  const yaw = r() * Math.PI * 2, droop = 0.6 + r() * 0.8;
  const f: V3 = [Math.sin(yaw) * Math.cos(droop), -Math.sin(droop), Math.cos(yaw) * Math.cos(droop)];
  const w: V3 = [Math.cos(yaw), 0, -Math.sin(yaw)];
  const n = normalize([f[1] * w[2] - f[2] * w[1], f[2] * w[0] - f[0] * w[2], f[0] * w[1] - f[1] * w[0]]);
  const tip = add(at, scale(f, s * 2.2));
  const l = add(add(at, scale(f, s)), scale(w, s * 0.6)), rr = add(add(at, scale(f, s)), scale(w, -s * 0.6));
  const col = leafCol(LEAF.frame, seed, 2);
  const i0 = m.vert(at, n, col, MAT.leaf, 0, t, 1, 1), i1 = m.vert(l, n, col, MAT.leaf, 1, t, 1, 1);
  const i2 = m.vert(tip, n, col, MAT.leaf, 0.5, t, 1, 1), i3 = m.vert(rr, n, col, MAT.leaf, -1, t, 1, 1);
  m.quad(i0, i1, i2, i3);
}

const inPond = (x: number, z: number, pad = 2) => {
  const p = SITE.pond;
  return x > p.x0 - pad && x < p.x1 + pad && z > p.z0 - pad && z < p.z1 + pad;
};

/** Every tree and plant of the scene, deterministic for a seed. */
export function buildFlora(m: MeshBuilder, keepOut: readonly V3[] = [], seed = 20261224) {
  const r = rng(seed), y = SITE.bank;
  // no trunk may stand where a camera does
  const clear = (x: number, z: number, pad = 6) => keepOut.every(c => Math.hypot(c[0] - x, c[2] - z) > pad);
  // the two pine islets in the west of the pond, each with one willow at its corner
  SITE.islets.forEach((it, i) => {
    const n = 5;
    for (let k = 0; k < n; k++) {
      const x = it.x + (r() - 0.5) * it.hx * 1.5, z = it.z + (r() - 0.5) * it.hz * 1.5, s = 0.95 + r() * 0.25;
      if (clear(x, z)) pine(m, [x, y, z], r, s);
    }
    const wx = it.x + it.hx * 0.7, wz = it.z + (i ? it.hz : -it.hz) * 0.6;
    if (clear(wx, wz, 8)) willow(m, [wx, y, wz], r, 0.95);
  });
  // banks: pines and willows along the west and north shore, autumn broadleaves among them
  const shore = (x0: number, x1: number, z0: number, z1: number, n: number, mix: number[]) => {
    for (let k = 0; k < n; k++) {
      const x = lerp(x0, x1, r()), z = lerp(z0, z1, r());
      const pick = r();
      if (inPond(x, z) || !clear(x, z)) continue;
      let acc = 0, kind = 0;
      for (let j = 0; j < mix.length; j++) { acc += mix[j]!; if (pick < acc) { kind = j; break; } }
      if (kind === 0) pine(m, [x, y, z], r, 1.0 + r() * 0.3);
      else if (kind === 1) willow(m, [x, y, z], r, 1.0);
      else broadleaf(m, [x, y, z], r, [LEAF.ginkgo, LEAF.maple, LEAF.zelkova, LEAF.cherry][kind - 2]!, 1.0 + r() * 0.35);
    }
  };
  shore(-132, -110, -70, 74, 12, [0.45, 0.1, 0.2, 0.1, 0.1, 0.05]);
  shore(-110, 70, 58, 78, 22, [0.35, 0.08, 0.25, 0.12, 0.12, 0.08]);
  shore(46, 72, -40, -14, 4, [0.4, 0, 0.3, 0.2, 0.1, 0]);
  shore(46, 72, 16, 60, 5, [0.4, 0, 0.3, 0.2, 0.1, 0]);
  shore(-150, 20, -96, -80, 7, [0.5, 0.15, 0.2, 0.1, 0.05, 0]);
  // groves behind the palace walls, simpler crowns
  const grove = (x0: number, x1: number, z0: number, z1: number, n: number) => {
    for (let k = 0; k < n; k++) {
      const x = lerp(x0, x1, r()), z = lerp(z0, z1, r());
      const pick = r();
      if (pick < 0.35) pine(m, [x, y, z], r, 1.25 + r() * 0.4);
      else broadleaf(m, [x, y, z], r, [LEAF.ginkgo, LEAF.maple, LEAF.zelkova, LEAF.zelkova, LEAF.cherry][Math.floor(r() * 5)]!, 1.3 + r() * 0.6, 1);
    }
  };
  grove(-200, 160, 92, 170, 46);
  grove(-240, -150, -120, 90, 16);
  grove(86, 200, -60, 90, 16);
  // dry lotus in front of the island and along the west bank
  lotusStand(m, -2, -30, 14, 4.5, 150, r);
  lotusStand(m, 18, -27, 7, 3, 60, r);
  lotusStand(m, -40, -48, 9, 4, 70, r);
  lotusStand(m, -88, 4, 6, 10, 50, r);
}
