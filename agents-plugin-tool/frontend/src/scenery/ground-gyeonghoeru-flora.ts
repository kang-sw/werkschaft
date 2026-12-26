// Planting of the gallery "gyeonghoeru" ground: grouped groves of old red
// pines, willows and autumn broadleaves around the pond and on its islets,
// understory shrubs, grass tufts and rocks that soften the stone rims, dense
// near groves behind the palace walls over painted woodland bands, dry lotus stands in the water, and
// a near branch of yellow leaves that frames a view.
//
// Tree builders live in ground-gyeonghoeru-trees.ts; this file lays them out.
//
// Worker-safe: no DOM, window or document access.
import { MAT, MeshBuilder, add, lerp, normalize, rng, scale } from './ground-gyeonghoeru-mesh.ts';
import type { RGB, V3 } from './ground-gyeonghoeru-mesh.ts';
import { SITE } from './ground-gyeonghoeru-pavilion.ts';
import { BARK, LEAF, blob, broadleaf, leafCol, pine, rock, shrub, tuft, willow } from './ground-gyeonghoeru-trees.ts';
import type { Rand } from './ground-gyeonghoeru-trees.ts';
import { paintedWoods } from './ground-gyeonghoeru-woods.ts';

export { LEAF } from './ground-gyeonghoeru-trees.ts';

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
      const yaw = r() * Math.PI * 2, s = 0.10 + r() * 0.15;
      m.ellipsoid(add(tip, [Math.sin(bend) * s * 0.5, -s * 0.45, Math.cos(bend) * s * 0.5]), [s, s * 0.75, s * 0.6], 6, 3, [seed, 2, 0], MAT.lotus, {
        yaw, jitter: (x, yy, z) => 1 - 0.35 * Math.max(0, yy) + 0.2 * Math.sin(4 * Math.atan2(z, x) + seed * 9) });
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

type Islet = (typeof SITE.islets)[number];

/** Height of an islet's low lawn mound above the bank at (x, z); slightly negative at the rim so it sinks under the coping. */
export function isletMound(it: Islet, x: number, z: number) {
  const u = (x - it.x) / it.hx, v = (z - it.z) / it.hz;
  const dome = Math.max(0, 1 - u * u) * Math.max(0, 1 - v * v);
  const swell = 0.10 * Math.sin(1.7 * x + 0.6 * z) * Math.sin(1.1 * z - 0.4 * x);
  return 0.05 + 1.15 * Math.pow(dome, 0.7) * (1 + swell) - 0.16;
}

const ISLET_LAWN: RGB = [0.30, 0.42, 0.14];

function moundMesh(m: MeshBuilder, it: Islet) {
  const ax = it.x - it.hx + 0.35, bx = it.x + it.hx - 0.35, az = it.z - it.hz + 0.35, bz = it.z + it.hz - 0.35;
  m.patch(16, 12, (u, v) => { const x = lerp(ax, bx, u), z = lerp(az, bz, v); return [x, SITE.bank + isletMound(it, x, z), z]; }, ISLET_LAWN, MAT.ground, {
    flip: true, uv: (u, v) => [lerp(ax, bx, u), lerp(az, bz, v)],
  });
}

const SPECIES = [LEAF.ginkgo, LEAF.maple, LEAF.zelkova, LEAF.cherry] as const;

/** Every tree and plant of the scene, deterministic for a seed. */
export function buildFlora(m: MeshBuilder, keepOut: readonly V3[] = [], seed = 20261224) {
  const r = rng(seed), y = SITE.bank;
  // no trunk may stand where a camera does
  const clear = (x: number, z: number, pad = 6) => keepOut.every(c => Math.hypot(c[0] - x, c[2] - z) > pad);
  const gauss = () => (r() + r() + r() - 1.5) / 1.5;
  const pick = (mix: readonly number[]) => {
    const u = r();
    let acc = 0;
    for (let j = 0; j < mix.length; j++) { acc += mix[j]!; if (u < acc) return j; }
    return 0;
  };
  // kind 0 pine, 1 willow, 2.. broadleaf species
  const tree = (kind: number, at: V3, s: number, lod: number) => {
    if (kind === 0) pine(m, at, r, s, lod);
    else if (kind === 1) willow(m, at, r, s * 0.95, lod);
    else broadleaf(m, at, r, SPECIES[kind - 2]!, s, lod);
  };
  const age = () => (r() < 0.25 ? 0.55 + 0.25 * r() : 0.85 + 0.45 * r());
  const understory = (cx: number, cz: number, spread: number, n: number, baseY: (x: number, z: number) => number,
    ok: (x: number, z: number) => boolean, lod = 0) => {
    for (let k = 0; k < n; k++) {
      const x = cx + gauss() * spread, z = cz + gauss() * spread;
      if (!ok(x, z) || !clear(x, z, 3)) continue;
      const u = r(), at: V3 = [x, baseY(x, z), z];
      if (u < 0.55) tuft(m, at, r, 0.8 + 0.6 * r());
      else if (u < 0.85) shrub(m, at, r, 0.6 + 0.6 * r(), lod);
      else rock(m, at, r, 0.8 + 0.6 * r());
    }
  };

  // the two pine islets in the west of the pond: a low mound, an old pine group and a younger one, a willow at a corner
  SITE.islets.forEach((it, i) => {
    moundMesh(m, it);
    const onIslet = (x: number, z: number) => Math.abs(x - it.x) < it.hx - 1.0 && Math.abs(z - it.z) < it.hz - 1.0;
    const at = (x: number, z: number) => y + isletMound(it, x, z);
    const groups: [number, number, number][] = [[it.x - it.hx * 0.35, it.z + it.hz * (i ? -0.2 : 0.2), 4], [it.x + it.hx * 0.4, it.z - it.hz * (i ? -0.3 : 0.3), 3]];
    for (const [gx, gz, n] of groups) {
      for (let k = 0; k < n; k++) {
        const x = gx + gauss() * it.hx * 0.3, z = gz + gauss() * it.hz * 0.3;
        if (!onIslet(x, z) || !clear(x, z)) continue;
        const s = k === 0 ? 1.1 + 0.25 * r() : r() < 0.35 ? 0.55 + 0.2 * r() : 0.8 + 0.3 * r();
        pine(m, [x, at(x, z), z], r, s, 0);
      }
      understory(gx, gz, 3.0, 10, at, onIslet);
    }
    const wx = it.x + it.hx * 0.7, wz = it.z + (i ? it.hz : -it.hz) * 0.6;
    if (clear(wx, wz, 8)) willow(m, [wx, at(wx, wz), wz], r, 0.95);
    // a fringe of grass and a few stones inside the coping
    for (let k = 0; k < 60; k++) {
      const e = r() * 4, t = r() * 2 - 1, inset = 0.6 + r() * 1.0;
      const x = e < 2 ? it.x + t * (it.hx - inset) : it.x + (e < 3 ? 1 : -1) * (it.hx - inset);
      const z = e < 2 ? it.z + (e < 1 ? 1 : -1) * (it.hz - inset) : it.z + t * (it.hz - inset);
      const u = r();
      if (u < 0.75) tuft(m, [x, at(x, z), z], r, 0.9 + 0.8 * r());
      else if (u < 0.9) shrub(m, [x, at(x, z), z], r, 0.5 + 0.4 * r());
      else rock(m, [x, at(x, z), z], r, 0.7);
    }
  });

  // banks: groups of a dominant species with a few others mixed in, of every age, each with its own understory
  const shore = (x0: number, x1: number, z0: number, z1: number, groups: number, mix: readonly number[], lod: number) => {
    const long = x1 - x0 > z1 - z0;
    const okBank = (x: number, z: number) => !inPond(x, z) && x > x0 - 4 && x < x1 + 4 && z > z0 - 4 && z < z1 + 4;
    for (let g = 0; g < groups; g++) {
      const f = (g + 0.2 + 0.6 * r()) / groups;
      const gx = long ? lerp(x0, x1, f) : lerp(x0, x1, r()), gz = long ? lerp(z0, z1, r()) : lerp(z0, z1, f);
      const dominant = pick(mix), n = 2 + Math.floor(r() * 4), spread = 3 + r() * 6;
      for (let k = 0; k < n; k++) {
        const x = gx + gauss() * spread * 1.3, z = gz + gauss() * spread;
        if (!okBank(x, z) || !clear(x, z)) continue;
        tree(r() < 0.7 ? dominant : pick(mix), [x, y, z], age(), lod);
      }
      understory(gx, gz, spread * 1.2, 4 + Math.floor(r() * 5), () => y, okBank, lod);
    }
  };
  shore(-132, -110, -70, 74, 8, [0.45, 0.1, 0.2, 0.1, 0.1, 0.05], 1);
  shore(-110, 70, 58, 78, 10, [0.35, 0.08, 0.25, 0.12, 0.12, 0.08], 1);
  shore(46, 72, -40, -14, 2, [0.45, 0, 0.3, 0.15, 0.1, 0], 0);
  shore(46, 72, 16, 60, 2, [0.4, 0, 0.3, 0.2, 0.1, 0], 0);
  shore(-150, 20, -96, -80, 3, [0.5, 0.15, 0.2, 0.1, 0.05, 0], 0);

  // the pond rim: grass along the stone, and a ragged edge where the rim path meets the lawn
  const P = SITE.pond, per = 2 * ((P.x1 - P.x0) + (P.z1 - P.z0));
  for (let k = 0; k < 420; k++) {
    let d = r() * per;
    const edge = r() < 0.4 ? 0.8 + r() * 0.8 : 5.4 + r() * 2.2;
    let x: number, z: number;
    if (d < P.x1 - P.x0) { x = P.x0 + d; z = P.z0 - edge; }
    else if ((d -= P.x1 - P.x0) < P.z1 - P.z0) { x = P.x1 + edge; z = P.z0 + d; }
    else if ((d -= P.z1 - P.z0) < P.x1 - P.x0) { x = P.x1 - d; z = P.z1 + edge; }
    else { d -= P.x1 - P.x0; x = P.x0 - edge; z = P.z1 - d; }
    if (!clear(x, z, 3)) continue;
    const u = r();
    if (u < 0.78) tuft(m, [x, y, z], r, 0.8 + 0.7 * r());
    else if (u < 0.92 && edge > 3) shrub(m, [x, y, z], r, 0.5 + 0.4 * r(), 1);
    else rock(m, [x, y, z], r, 0.6 + 0.5 * r());
  }

  // groves behind the palace walls: clustered, overlapping and simpler, over a continuous canopy so no sky shows between crowns
  const grove = (x0: number, x1: number, z0: number, z1: number, n: number) => {
    const clusters = Math.max(1, Math.round(n / 6));
    for (let c = 0; c < clusters; c++) {
      const cx = lerp(x0, x1, (c + r()) / clusters), cz = lerp(z0, z1, r());
      for (let k = 0; k < 6; k++) {
        const x = Math.min(x1, Math.max(x0, cx + gauss() * 10)), z = Math.min(z1, Math.max(z0, cz + gauss() * 8));
        if (r() < 0.35) pine(m, [x, y, z], r, 1.15 + r() * 0.45, 2);
        else broadleaf(m, [x, y, z], r, [LEAF.ginkgo, LEAF.maple, LEAF.zelkova, LEAF.zelkova, LEAF.cherry][Math.floor(r() * 5)]!, 1.2 + r() * 0.6, 2);
      }
    }
  };
  // the near rows only: the painted woodland bands carry the mass beyond them
  grove(-180, 120, 92, 132, 96);
  grove(-205, -150, -110, 90, 40);
  grove(86, 148, -60, 90, 42);
  paintedWoods(m);
  // a canopy along a wall running north-south
  const filler2 = (x0: number, x1: number, z0: number, z1: number, step: number) => {
    for (let z = z0; z < z1; z += step * (0.7 + 0.6 * r())) {
      const x = lerp(x0, x1, r()), s = 4.5 + r() * 2.5;
      const sp = r() < 0.4 ? LEAF.pine : SPECIES[Math.floor(r() * 4)]!;
      blob(m, [x, y + 5 + r() * 3.5, z], [s * 0.8, s * (0.6 + 0.2 * r()), s], leafCol(sp, r(), 0), r, { lod: 2, h: 0.55, sway: 0.1, lobes: 3, ao: 0.85 });
    }
  };
  const filler = (x0: number, x1: number, z0: number, z1: number, step: number) => {
    for (let x = x0; x < x1; x += step * (0.7 + 0.6 * r())) {
      const z = lerp(z0, z1, r()), s = 4.5 + r() * 2.5;
      const sp = r() < 0.4 ? LEAF.pine : SPECIES[Math.floor(r() * 4)]!;
      blob(m, [x, y + 5 + r() * 3.5, z], [s, s * (0.6 + 0.2 * r()), s * 0.8], leafCol(sp, r(), 0), r, { lod: 2, h: 0.55, sway: 0.1, lobes: 3, ao: 0.85 });
    }
  };
  filler(-190, 150, 92, 104, 7);
  filler2(-150, -146, -110, 84, 7);
  filler2(82, 88, -50, 84, 7);
  // dry lotus in front of the island and along the west bank
  lotusStand(m, -2, -30, 14, 4.5, 150, r);
  lotusStand(m, 18, -27, 7, 3, 60, r);
  lotusStand(m, -40, -48, 9, 4, 70, r);
  lotusStand(m, -88, 4, 6, 10, 50, r);
}
