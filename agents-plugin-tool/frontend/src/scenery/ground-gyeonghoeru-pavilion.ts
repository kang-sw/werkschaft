// Architecture for the gallery "gyeonghoeru" ground: the two-storey pavilion on
// its stone island, the carved balustrade, the three bridges, the pond
// embankment, the lawn and the low palace walls.
//
// Scene frame (metres): +x east along the pavilion's long side, +y up, +z north
// away from the default camera. The water plane is y = 0 and the island centre
// is the origin. The shaders rotate the sky and the lights into this frame.
//
// Worker-safe: no DOM, window or document access.
import { MAT, MeshBuilder, lerp, rng, smooth } from './ground-gyeonghoeru-mesh.ts';
import type { RGB, V3 } from './ground-gyeonghoeru-mesh.ts';

/** Pavilion and site dimensions shared with the shaders' analytic shadows. */
export const SITE = {
  bank: 1.3,          // lawn height above the water
  islandTop: 1.5,
  island: [21.5, 18] as const,
  pond: { x0: -104, x1: 40, z0: -74, z1: 52 },
  hall: [17.2, 14.2] as const, // outer pillar line half extents
  stylobate: 1.95,
  lowerTop: 6.5,     // lower stone pillars end
  deck: 7.4,         // upper floor
  upperTop: 11.3,    // upper timber columns end
  eave: 12.35,       // eave line at mid-span
  roof: [21.6, 18.6] as const, // eave half extents
  hipDepth: 8.7,     // hip-and-gable: depth of the end hips
  roofRise: 9.4,
  bays: [7, 5] as const,
  islets: [
    { x: -66, z: -24, hx: 10, hz: 7.5 },
    { x: -64, z: 22, hx: 9, hz: 7 },
  ],
  walls: { north: 84, west: -142, east: 78 },
} as const;

const STONE: RGB = [0.70, 0.68, 0.63];
const STONE_PALE: RGB = [0.80, 0.78, 0.73];
const STONE_DARK: RGB = [0.46, 0.45, 0.42];
const RED: RGB = [0.62, 0.15, 0.06];
const RED_DEEP: RGB = [0.40, 0.09, 0.05];
const GREEN: RGB = [0.10, 0.36, 0.30];
const TILE: RGB = [0.17, 0.18, 0.20];
const PLASTER: RGB = [0.86, 0.85, 0.80];
const DARK: RGB = [0.22, 0.10, 0.07];
const WALL: RGB = [0.78, 0.72, 0.62];
const LAWN: RGB = [0.40, 0.42, 0.18];

/** Roof eave-to-ridge profile: concave, gentle at the eave and steep near the ridge. */
export function roofRise(v: number) {
  const B = SITE.roof[1];
  return SITE.roofRise * Math.pow(Math.min(Math.max(v, 0), B) / B, 1.55);
}

const corner = (d: number, reach: number) => { const t = Math.max(0, 1 - d / reach); return t * t; };

/** Roof surface over a plan point: hips on the short ends, long slopes up to the ridge, upturned corners. */
export function roofPoint(x: number, z: number, drop = 0): V3 {
  const [A, B] = SITE.roof, gx = SITE.hipDepth;
  const dx = A - Math.abs(x), dz = B - Math.abs(z);
  const m = dx >= gx ? dz : Math.min(dx, dz);
  const cx = corner(dx, gx * 1.15), cz = corner(dz, gx * 1.15), eaveZ = corner(dz, 5.5), eaveX = corner(dx, 5.5);
  // 앙곡: the eave rises toward each corner and keeps a slight sweep along its whole run
  const lift = 1.55 * cx * cz + 0.45 * (x / A) * (x / A) * eaveZ + 0.40 * (z / B) * (z / B) * eaveX;
  // 안허리: in plan the corners reach outward
  const bulge = 1.25 * cx * cz;
  return [x + Math.sign(x) * bulge * 0.8, SITE.eave + roofRise(m) + lift - drop, z + Math.sign(z) * bulge * 0.8];
}

function pillarGrid() {
  const [A0, B0] = SITE.hall, [nx, nz] = SITE.bays;
  const xs = Array.from({ length: nx + 1 }, (_, i) => -A0 + (2 * A0 * i) / nx);
  const zs = Array.from({ length: nz + 1 }, (_, j) => -B0 + (2 * B0 * j) / nz);
  return { xs, zs };
}

function roof(m: MeshBuilder) {
  const [A, B] = SITE.roof, gx = SITE.hipDepth;
  const NU = 56, NV = 18, NE = 26, NVE = 9;
  const vOf = (t: number, span: number) => span * (1 - Math.pow(1 - t, 1.35)); // finer rows at the eave
  for (const s of [-1, 1]) {
    // long slopes: from the eave (v = 0) to the ridge (v = B)
    const at = (u: number, t: number): V3 => {
      const v = vOf(t, B), half = A - Math.min(v, gx);
      return roofPoint(lerp(-half, half, u), s * (B - v));
    };
    m.patch(NU, NV, at, TILE, MAT.tile, {
      flip: s < 0,
      uv: (u, t) => { const v = vOf(t, B), half = A - Math.min(v, gx); return [lerp(-half, half, u), v]; },
      ao: (_u, t) => 0.9 + 0.1 * t,
    });
    // end hips: from the end eave (v = 0) up to the hip top (v = gx)
    const end = (u: number, t: number): V3 => {
      const v = vOf(t, gx), half = B - v;
      return roofPoint(s * (A - v), lerp(-half, half, u));
    };
    m.patch(NE, NVE, end, TILE, MAT.tile, {
      flip: s > 0,
      uv: (u, t) => { const v = vOf(t, gx), half = B - v; return [lerp(-half, half, u), v]; },
    });
    // gable boards between the hip top and the long slopes
    const gxLine = s * (A - gx), base = SITE.eave + roofRise(gx);
    const NG = 18;
    const top = (z: number) => roofPoint(gxLine - s * 0.05, z)[1] - 0.25;
    for (let k = 0; k < NG; k++) {
      const z0 = lerp(-(B - gx), B - gx, k / NG), z1 = lerp(-(B - gx), B - gx, (k + 1) / NG);
      const x = gxLine - s * 0.35;
      const a: V3 = [x, base, z0], b: V3 = [x, base, z1], c: V3 = [x, top(z1), z1], d: V3 = [x, top(z0), z0];
      if (s > 0) m.face(b, a, d, c, RED, MAT.gable); else m.face(a, b, c, d, RED, MAT.gable);
    }
  }
  // soffits and fascia: the underside runs from the eave back to the bracket band
  const OV = 4.6, TH = 0.55, NS = 5;
  for (const s of [-1, 1]) {
    const long = (u: number, t: number): V3 => {
      const v = t * OV, half = A - v;
      return roofPoint(lerp(-half, half, u), s * (B - v), TH + 0.12 * t);
    };
    m.patch(NU, NS, long, GREEN, MAT.dancheong, {
      flip: s > 0,
      uv: (u, t) => { const half = A - t * OV; return [lerp(-half, half, u), t * OV]; },
      ao: (_u, t) => 0.75 - 0.35 * t,
    });
    const end = (u: number, t: number): V3 => {
      const v = t * OV, half = B - v;
      return roofPoint(s * (A - v), lerp(-half, half, u), TH + 0.12 * t);
    };
    m.patch(NE, NS, end, GREEN, MAT.dancheong, {
      flip: s < 0,
      uv: (u, t) => { const half = B - t * OV; return [lerp(-half, half, u), t * OV]; },
      ao: (_u, t) => 0.75 - 0.35 * t,
    });
    // fascia strips (tile ends and rafter ends)
    m.patch(NU, 1, (u, t) => roofPoint(lerp(-A, A, u), s * B, t * TH), PLASTER, MAT.dancheong, {
      flip: s > 0, uv: (u, t) => [lerp(-A, A, u), -1 - t],
    });
    m.patch(NE, 1, (u, t) => roofPoint(s * A, lerp(-B, B, u), t * TH), PLASTER, MAT.dancheong, {
      flip: s < 0, uv: (u, t) => [lerp(-B, B, u), -1 - t],
    });
  }
  // ridges: white plastered flanks under a dark tile cap
  const crest = SITE.eave + roofRise(B);
  const ridge = (pts: V3[], w: number, h: number) => tube(m, pts, w, h);
  const span = A - gx + 0.9;
  ridge(Array.from({ length: 13 }, (_, k): V3 => {
    const x = lerp(-span, span, k / 12), end = smooth(0.72, 1, Math.abs(x) / span);
    return [x, crest - 0.15 + 0.55 * end, 0];
  }), 1.0, 1.25);
  for (const sx of [-1, 1]) {
    const gxLine = sx * (A - gx + 0.1);
    for (const sz of [-1, 1]) {
      // gable verge ridges from the crest down to the hip top
      ridge(Array.from({ length: 9 }, (_, k): V3 => {
        const z = sz * lerp(0.4, B - gx, k / 8);
        return [gxLine, roofPoint(gxLine - sx * 0.2, z)[1] - 0.1, z];
      }), 0.62, 0.62);
      // hip ridges from the hip top to the corner, sweeping up past the eave
      ridge(Array.from({ length: 11 }, (_, k): V3 => {
        const v = lerp(gx, -0.6, k / 10);
        const p = roofPoint(sx * (A - Math.max(v, 0)), sz * (B - Math.max(v, 0)));
        const over = Math.max(-v, 0);
        return [p[0] + sx * over * 0.8, p[1] - 0.12 + over * 0.9, p[2] + sz * over * 0.8];
      }), 0.6, 0.6);
    }
  }
}

/** Ridge or rail: rectangular section swept along a polyline (flanks and cap, open bottom). */
export function tube(m: MeshBuilder, pts: V3[], w: number, h: number, flank: RGB = PLASTER, cap: RGB = TILE, capMat: number = MAT.tile) {
  const frames = pts.map((p, k) => {
    const a = pts[Math.max(0, k - 1)]!, b = pts[Math.min(pts.length - 1, k + 1)]!;
    const tx = b[0] - a[0], tz = b[2] - a[2], l = Math.hypot(tx, tz) || 1;
    return { p, side: [tz / l, 0, -tx / l] as V3 };
  });
  for (let k = 0; k + 1 < frames.length; k++) {
    const f0 = frames[k]!, f1 = frames[k + 1]!;
    const P = (f: typeof f0, s: number, up: number): V3 => [f.p[0] + f.side[0] * s * w / 2, f.p[1] + up, f.p[2] + f.side[2] * s * w / 2];
    m.face(P(f0, 1, 0), P(f1, 1, 0), P(f1, 1, h * 0.8), P(f0, 1, h * 0.8), flank, MAT.plaster, [0.8, 0.8, 1, 1]);
    m.face(P(f1, -1, 0), P(f0, -1, 0), P(f0, -1, h * 0.8), P(f1, -1, h * 0.8), flank, MAT.plaster, [0.8, 0.8, 1, 1]);
    m.face(P(f0, 1.15, h * 0.8), P(f1, 1.15, h * 0.8), P(f1, 0, h), P(f0, 0, h), cap, capMat);
    m.face(P(f1, -1.15, h * 0.8), P(f0, -1.15, h * 0.8), P(f0, 0, h), P(f1, 0, h), cap, capMat);
  }
}

function hall(m: MeshBuilder) {
  const [A0, B0] = SITE.hall, { xs, zs } = pillarGrid();
  const y0 = SITE.stylobate, y1 = SITE.lowerTop, deck = SITE.deck, top = SITE.upperTop;
  // stylobate
  m.box([0, (SITE.islandTop + y0) / 2, 0], [A0 + 1.6, (y0 - SITE.islandTop) / 2, B0 + 1.6], STONE_PALE, MAT.stone);
  const outer = (i: number, j: number) => i === 0 || j === 0 || i === xs.length - 1 || j === zs.length - 1;
  xs.forEach((x, i) => zs.forEach((z, j) => {
    if (outer(i, j)) {
      // square granite pillars on the outer line
      m.box([x, (y0 + y1) / 2, z], [0.52, (y1 - y0) / 2, 0.52], STONE_PALE, MAT.stone, { aoBottom: 0.7 });
      m.cylinder([x, deck, z], [x, top, z], 0.34, 0.31, 10, RED, MAT.paint, { ao0: 0.8 });
    } else {
      m.cylinder([x, y0, z], [x, y1, z], 0.5, 0.46, 12, STONE_PALE, MAT.stone, { ao0: 0.6 });
      const inner = i === 1 || j === 1 || i === xs.length - 2 || j === zs.length - 2;
      if (inner) m.cylinder([x, deck, z], [x, top + 0.6, z], 0.33, 0.31, 8, RED, MAT.paint, { ao0: 0.55, ao1: 0.4 });
    }
  }));
  // floor beams (red with a painted band) and the dark underside of the upper floor
  const ex = A0 + 0.55, ez = B0 + 0.55;
  const ring = (y: number, h: number, d: number, col: RGB, mat: number, inset = 0) => {
    const x = ex - inset, z = ez - inset;
    m.beam([-x, y, -z], [x, y, -z], d, h, col, mat);
    m.beam([x, y, -z], [x, y, z], d, h, col, mat);
    m.beam([x, y, z], [-x, y, z], d, h, col, mat);
    m.beam([-x, y, z], [-x, y, -z], d, h, col, mat);
  };
  ring(y1, 0.42, 0.8, RED, MAT.paint);
  ring(y1 + 0.42, deck - y1 - 0.42, 0.9, GREEN, MAT.dancheong);
  m.face([-ex, y1 + 0.02, ez], [ex, y1 + 0.02, ez], [ex, y1 + 0.02, -ez], [-ex, y1 + 0.02, -ez], DARK, MAT.dark);
  // floor beams running across the lower hall
  for (const x of xs.slice(1, -1)) m.beam([x, y1 - 0.5, -B0], [x, y1 - 0.5, B0], 0.42, 0.52, RED_DEEP, MAT.paint);
  m.face([-ex, deck, -ez], [ex, deck, -ez], [ex, deck, ez], [-ex, deck, ez], DARK, MAT.dark);
  // upper railing on the balcony edge: posts, a top rail and a pierced lower panel
  const rx = ex - 0.2, rz = ez - 0.2;
  const side = (a: V3, b: V3) => {
    const n = Math.max(2, Math.round(Math.hypot(b[0] - a[0], b[2] - a[2]) / 1.6));
    for (let k = 0; k <= n; k++) {
      const t = k / n, p: V3 = [lerp(a[0], b[0], t), deck, lerp(a[2], b[2], t)];
      m.box([p[0], deck + 0.5, p[2]], [0.09, 0.5, 0.09], RED, MAT.paint);
    }
    m.beam([a[0], deck + 0.92, a[2]], [b[0], deck + 0.92, b[2]], 0.14, 0.1, RED, MAT.paint);
    m.beam([a[0], deck + 0.08, a[2]], [b[0], deck + 0.08, b[2]], 0.08, 0.55, RED_DEEP, MAT.dark, {});
  };
  side([-rx, 0, -rz], [rx, 0, -rz]); side([rx, 0, -rz], [rx, 0, rz]); side([rx, 0, rz], [-rx, 0, rz]); side([-rx, 0, rz], [-rx, 0, -rz]);
  // the hall within: dark lattice walls a bay inside the colonnade
  const bx = A0 - (2 * A0) / SITE.bays[0], bz = B0 - (2 * B0) / SITE.bays[1];
  const wy = (deck + top + 0.6) / 2, wh = (top + 0.6 - deck) / 2;
  m.box([0, wy, 0], [bx, wh, bz], DARK, MAT.dark, { top: false });
  // lintels and the bracket band under the eaves
  ring(top - 0.55, 0.55, 0.7, RED, MAT.paint, 0.55);
  ring(top, SITE.eave - top - 0.45, 1.1, GREEN, MAT.dancheong, 0.4);
  // ceiling of the upper hall
  m.face([-ex, SITE.eave - 0.4, ez], [ex, SITE.eave - 0.4, ez], [ex, SITE.eave - 0.4, -ez], [-ex, SITE.eave - 0.4, -ez], DARK, MAT.dark);
}

function balustrade(m: MeshBuilder, a: V3, b: V3, opts: { postEvery?: number; height?: number; skip?: (t: number) => boolean } = {}) {
  const l = Math.hypot(b[0] - a[0], b[2] - a[2]);
  const n = Math.max(1, Math.round(l / (opts.postEvery ?? 2.45)));
  const h = opts.height ?? 0.95, y = a[1];
  for (let k = 0; k <= n; k++) {
    const t = k / n;
    if (opts.skip?.(t)) continue;
    const p: V3 = [lerp(a[0], b[0], t), y, lerp(a[2], b[2], t)];
    m.box([p[0], y + h / 2 + 0.08, p[2]], [0.16, h / 2 + 0.08, 0.16], STONE_PALE, MAT.stone, { aoBottom: 0.7 });
    m.box([p[0], y + h + 0.28, p[2]], [0.2, 0.12, 0.2], STONE_PALE, MAT.stone);
    if (k < n && !opts.skip?.((k + 0.5) / n)) {
      const q: V3 = [lerp(a[0], b[0], (k + 1) / n), y, lerp(a[2], b[2], (k + 1) / n)];
      // top rail on short dwarf posts, and the carved panel below
      m.beam([p[0], y + h - 0.12, p[2]], [q[0], y + h - 0.12, q[2]], 0.16, 0.13, STONE_PALE, MAT.stone);
      m.beam([p[0], y + 0.06, p[2]], [q[0], y + 0.06, q[2]], 0.12, 0.42, STONE, MAT.stone);
      const mid: V3 = [(p[0] + q[0]) / 2, y, (p[2] + q[2]) / 2];
      m.box([mid[0], y + 0.66, mid[2]], [0.07, 0.2, 0.07], STONE_PALE, MAT.stone);
    }
  }
  // plinth under the posts
  m.beam([a[0], y, a[2]], [b[0], y, b[2]], 0.42, 0.08, STONE_DARK, MAT.stone);
}

function island(m: MeshBuilder) {
  const [IX, IZ] = SITE.island, top = SITE.islandTop;
  m.box([0, (top - 0.8) / 2, 0], [IX, (top + 0.8) / 2, IZ], STONE, MAT.masonry, { aoBottom: 0.55 });
  const y = top;
  const bridgeZ = BRIDGES.map(b => [b.z - b.w / 2, b.z + b.w / 2] as const);
  const east = (t: number) => { const z = lerp(-IZ + 0.2, IZ - 0.2, t); return bridgeZ.some(([z0, z1]) => z > z0 - 0.2 && z < z1 + 0.2); };
  balustrade(m, [-IX + 0.2, y, -IZ + 0.2], [IX - 0.2, y, -IZ + 0.2]);
  balustrade(m, [IX - 0.2, y, -IZ + 0.2], [IX - 0.2, y, IZ - 0.2], { skip: east });
  balustrade(m, [IX - 0.2, y, IZ - 0.2], [-IX + 0.2, y, IZ - 0.2]);
  balustrade(m, [-IX + 0.2, y, IZ - 0.2], [-IX + 0.2, y, -IZ + 0.2]);
}

const BRIDGES = [{ z: -10, w: 4.2 }, { z: 0, w: 7 }, { z: 10, w: 4.2 }] as const;

function bridges(m: MeshBuilder) {
  const x0 = SITE.island[0], x1 = SITE.pond.x1, y = SITE.islandTop;
  for (const b of BRIDGES) {
    const hz = b.w / 2;
    m.box([(x0 + x1) / 2, y - 0.35, b.z], [(x1 - x0) / 2 + 0.3, 0.35, hz], STONE, MAT.stone, { bottom: true });
    for (const x of [x0 + 5, x0 + 10, x1 - 4]) m.box([x, (y - 1) / 2 - 0.3, b.z], [0.6, (y + 0.4) / 2, hz - 0.3], STONE_DARK, MAT.masonry);
    balustrade(m, [x0, y, b.z - hz + 0.2], [x1, y, b.z - hz + 0.2], { postEvery: 2.2, height: 0.8 });
    balustrade(m, [x0, y, b.z + hz - 0.2], [x1, y, b.z + hz - 0.2], { postEvery: 2.2, height: 0.8 });
  }
}

function embankment(m: MeshBuilder, x0: number, x1: number, z0: number, z1: number, top: number, inward: boolean) {
  // vertical dressed-stone faces from below the water up to the lawn, facing the water
  const y0 = -0.8, col = STONE;
  const s = inward ? 1 : -1;
  const sides: [V3, V3][] = [[[x0, 0, z0], [x1, 0, z0]], [[x1, 0, z0], [x1, 0, z1]], [[x1, 0, z1], [x0, 0, z1]], [[x0, 0, z1], [x0, 0, z0]]];
  for (const [a, b] of sides) {
    const A: V3 = [a[0], y0, a[2]], B: V3 = [b[0], y0, b[2]], C: V3 = [b[0], top, b[2]], D: V3 = [a[0], top, a[2]];
    if (s > 0) m.face(A, B, C, D, col, MAT.masonry, [0.6, 0.6, 1, 1]); else m.face(B, A, D, C, col, MAT.masonry, [0.6, 0.6, 1, 1]);
    // coping course along the rim
    const nx = b[2] - a[2], nz = a[0] - b[0], l = Math.hypot(nx, nz) || 1;
    const o = 0.32 * s;
    const E: V3 = [a[0] + nx / l * o, top + 0.12, a[2] + nz / l * o], F: V3 = [b[0] + nx / l * o, top + 0.12, b[2] + nz / l * o];
    const G: V3 = [b[0] - nx / l * o * 2, top + 0.12, b[2] - nz / l * o * 2], H: V3 = [a[0] - nx / l * o * 2, top + 0.12, a[2] - nz / l * o * 2];
    if (s > 0) m.face(F, E, H, G, STONE_PALE, MAT.stone); else m.face(E, F, G, H, STONE_PALE, MAT.stone);
    // the coping's lip over the water
    const H0: V3 = [H[0], top - 0.2, H[2]], G0: V3 = [G[0], top - 0.2, G[2]];
    if (s > 0) m.face(H0, G0, G, H, STONE_PALE, MAT.stone); else m.face(G0, H0, H, G, STONE_PALE, MAT.stone);
  }
}

function lawn(m: MeshBuilder) {
  const { x0, x1, z0, z1 } = SITE.pond, y = SITE.bank + 0.02, R = 1400;
  // four slabs around the pond, subdivided near it so the lawn shading has vertices to vary
  const slab = (ax: number, bx: number, az: number, bz: number) => {
    const nu = Math.max(1, Math.round((bx - ax) / 60)), nv = Math.max(1, Math.round((bz - az) / 60));
    m.patch(Math.min(nu, 12), Math.min(nv, 12), (u, v) => [lerp(ax, bx, u), y, lerp(az, bz, v)], LAWN, MAT.ground, {
      flip: true, uv: (u, v) => [lerp(ax, bx, u), lerp(az, bz, v)],
    });
  };
  slab(-R, R, z1, R);
  slab(-R, R, -R, z0);
  slab(-R, x0, z0, z1);
  slab(x1, R, z0, z1);
  for (const it of SITE.islets) {
    m.box([it.x, (SITE.bank - 0.6) / 2, it.z], [it.hx, (SITE.bank + 0.6) / 2, it.hz], STONE, MAT.masonry, { aoBottom: 0.5, top: false });
    m.patch(4, 4, (u, v) => [lerp(it.x - it.hx, it.x + it.hx, u), SITE.bank + 0.05, lerp(it.z - it.hz, it.z + it.hz, v)], LAWN, MAT.ground, {
      flip: true, uv: (u, v) => [lerp(it.x - it.hx, it.x + it.hx, u), lerp(it.z - it.hz, it.z + it.hz, v)],
    });
  }
}

function palaceWall(m: MeshBuilder, a: V3, b: V3) {
  const h = 3.0, t = 0.9;
  m.beam(a, b, t + 0.2, 0.9, STONE, MAT.masonry);
  m.beam([a[0], 0.9 + a[1], a[2]], [b[0], 0.9 + b[1], b[2]], t, h - 0.9, WALL, MAT.wall);
  // tiled coping: two slopes and a ridge
  const dx = b[0] - a[0], dz = b[2] - a[2], l = Math.hypot(dx, dz), nx = dz / l, nz = -dx / l;
  const y = a[1] + h, eave = 1.0, rise = 0.55;
  for (const s of [-1, 1]) {
    const A: V3 = [a[0] + nx * s * eave, y, a[2] + nz * s * eave], B: V3 = [b[0] + nx * s * eave, y, b[2] + nz * s * eave];
    const C: V3 = [b[0], y + rise, b[2]], D: V3 = [a[0], y + rise, a[2]];
    if (s > 0) m.face(A, B, C, D, TILE, MAT.tile); else m.face(B, A, D, C, TILE, MAT.tile);
    const A0: V3 = [A[0], y - 0.18, A[2]], B0: V3 = [B[0], y - 0.18, B[2]];
    if (s > 0) m.face(A0, B0, B, A, DARK, MAT.dark); else m.face(B0, A0, A, B, DARK, MAT.dark);
  }
  tube(m, [[a[0], y + rise - 0.05, a[2]], [b[0], y + rise - 0.05, b[2]]], 0.36, 0.3, PLASTER);
}

function walls(m: MeshBuilder) {
  const { north, west, east } = SITE.walls, y = SITE.bank;
  palaceWall(m, [west, y, north], [east, y, north]);
  palaceWall(m, [west, y, -260], [west, y, north]);
  palaceWall(m, [east, y, -40], [east, y, north]);
  // a far gatehouse roof line beyond the east wall breaks its run
  const r = rng(77);
  for (let k = 0; k < 5; k++) {
    const x = east + 18 + 34 * k + r() * 8, z = -20 + r() * 120;
    hallRoof(m, x, z, 9 + r() * 4, 5 + r() * 2, 6.5 + r() * 2);
  }
}

/** Distant palace halls behind the walls: a body and a simple hipped roof. */
function hallRoof(m: MeshBuilder, x: number, z: number, hx: number, hz: number, y: number) {
  const base = SITE.bank;
  m.box([x, base + y / 2, z], [hx - 1.6, y / 2, hz - 1.4], RED_DEEP, MAT.paint);
  const ridgeY = base + y + 4.2, eaveY = base + y + 0.4;
  const P = (dx: number, dz: number, h: number): V3 => [x + dx, h, z + dz];
  const rx = hx * 0.45;
  m.face(P(-hx, -hz, eaveY), P(hx, -hz, eaveY), P(rx, 0, ridgeY), P(-rx, 0, ridgeY), TILE, MAT.tile);
  m.face(P(hx, hz, eaveY), P(-hx, hz, eaveY), P(-rx, 0, ridgeY), P(rx, 0, ridgeY), TILE, MAT.tile);
  m.face(P(hx, -hz, eaveY), P(hx, hz, eaveY), P(rx, 0, ridgeY), P(rx, 0, ridgeY), TILE, MAT.tile);
  m.face(P(-hx, hz, eaveY), P(-hx, -hz, eaveY), P(-rx, 0, ridgeY), P(-rx, 0, ridgeY), TILE, MAT.tile);
  tube(m, [P(-rx - 0.4, 0, ridgeY - 0.1), P(rx + 0.4, 0, ridgeY - 0.1)], 0.6, 0.7);
}

/** Everything built of stone, timber, tile and earth. */
export function buildArchitecture(m: MeshBuilder) {
  lawn(m);
  embankment(m, SITE.pond.x0, SITE.pond.x1, SITE.pond.z0, SITE.pond.z1, SITE.bank, true);
  for (const it of SITE.islets) embankment(m, it.x - it.hx, it.x + it.hx, it.z - it.hz, it.z + it.hz, SITE.bank, false);
  island(m);
  bridges(m);
  hall(m);
  roof(m);
  walls(m);
}
