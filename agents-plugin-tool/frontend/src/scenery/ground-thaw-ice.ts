import { mulberry32, smoothstep } from './math-utils.ts';
import type { SeasonId, SeasonPhase, Vec4 } from './types.ts';

/** Closure of the open leads, breakup, summer melt and new ice. March
 * opens before the last snow melts. Autumn ice grows thinner and rounder. */
export function iceState({ from, to, t }: SeasonPhase): Vec4 {
  const weight = (s: SeasonId) => (from === s ? 1 - t : 0) + (to === s ? t : 0);
  const winter = smoothstep(.32, .98, weight('winter'));
  const autumn = weight('autumn');
  return [winter, smoothstep(.0, .68, weight('spring')), weight('summer'), autumn];
}

type Point = [number, number];
type Polygon = Point[];

function area(p: Polygon) {
  let sum = 0, prev = p[p.length - 1]!;
  for (const v of p) {
    sum += prev[0] * v[1] - prev[1] * v[0];
    prev = v;
  }
  return Math.abs(sum) * .5;
}

function centre(p: Polygon): Point {
  let x = 0, z = 0;
  for (const v of p) { x += v[0]; z += v[1]; }
  return [x / p.length, z / p.length];
}

function fracture(p: Polygon, angle: number, shift: number) {
  const [x, z] = centre(p), a = Math.cos(angle), b = Math.sin(angle);
  const distance = ([u, v]: Point) => (u - x) * a + (v - z) * b - shift;
  const halves: [Polygon, Polygon] = [[], []];
  let prev = p[p.length - 1]!, h = distance(prev);
  for (const point of p) {
    const d = distance(point);
    if ((h > 0) !== (d > 0)) {
      const t = h / (h - d);
      const split: Point = [prev[0] + (point[0] - prev[0]) * t, prev[1] + (point[1] - prev[1]) * t];
      halves[0].push(split); halves[1].push(split);
    }
    halves[d > 0 ? 1 : 0].push(point);
    prev = point; h = d;
  }
  return halves;
}

// World metres. Each ring walks a chipped perimeter. The inward offset rolls
// the snow cap over the glass, leaving a narrower foot at the waterline.
// Layout: position, normal, centre/radius/seed, snow/depth/top/radial fraction.
export function buildIce() {
  const rng = mulberry32(99261), chip = mulberry32(55398);
  const vertices: number[] = [], indices: number[] = [];
  let plates = 0;
  function plate(p: Polygon, scale: number, snow: number, lift = 0, slope = .08) {
    const size = area(p);
    if (size < .00012) return;
    const [x, z] = centre(p);
    const radius = Math.sqrt(size / Math.PI) * scale;
    const seed = chip(), angle = (chip() - .5) * (1 - scale) * 1.04;
    const c = scale * Math.cos(angle), s = scale * Math.sin(angle);
    const top = Math.min(.052, .009 + radius * .088) * (.64 + .61 * chip() + .16 * snow)
      + lift * smoothstep(.0, .14, radius);
    const depth = Math.max(top + .022, Math.min(.24, radius * .63 + .026));
    const gradient = Math.min(slope, (top + .009) / radius);
    const dx = (chip() * 2 - 1) * gradient, dz = (chip() * 2 - 1) * gradient;
    const rough = Math.min(.019, radius * .055) * (.45 + 1.1 * chip()) * (.37 + .64 * snow);
    const bevel = Math.min(.24, (.009 + snow * .036) / radius);
    const far = z > 28;
    function vertex(u: number, y: number, v: number, nx: number, ny: number, nz: number,
      layer: number, cap: number, radial: number) {
      vertices.push(x + u, y + u * dx + v * dz, z + v, nx - ny * dx, ny, nz - ny * dz,
        x, z, radius, seed, snow, layer, cap, radial);
    }
    const start = vertices.length / 14;
    vertex(0, top + rough * .56, 0, 0, 1, 0, 1, 1, 0);
    const walk: Point[] = [];
    for (let i = 0; i < p.length; i++) {
      const [a, b] = p[i]!, [e, f] = p[(i + 1) % p.length]!;
      const length = Math.hypot(e - a, f - b) * scale;
      const n = far ? 1 : Math.min(64, Math.ceil(length / (z > 12 ? .092 : .023)) + 1);
      for (let j = 0; j < n; j++) {
        const t = far ? 0 : .5 + (j / (n - 1) - .5) * Math.max(.64, 1 - .034 / Math.max(length, .001));
        const u = a + (e - a) * t - x, v = b + (f - b) * t - z;
        walk.push([u * c - v * s, u * s + v * c]);
      }
    }
    const count = walk.length;
    const rings = far ? 3 : 8;
    for (let i = 0; i < count; i++) {
      const [a, b] = walk[i]!, [l, m] = walk[(i + count - 1) % count]!, [e, f] = walk[(i + 1) % count]!;
      const inv = 1 / Math.max(.00001, Math.hypot(f - m, e - l));
      const nx = (f - m) * inv, nz = (l - e) * inv;
      const scallop = Math.sin(7 * a + 14 * b + seed * 39) + .46 * Math.cos(26 * a - 18 * b);
      const cut = (chip() * .69 - .51 + .51 * scallop + .26 * Math.cos(56 * b - 44 * a)) * rough;
      const u = a + cut * nx, v = b + cut * nz;
      const high = top + (chip() - .59 + .45 * Math.sin(23 * a - 17 * b)) * rough * .61;
      const lip = bevel * (.93 + .27 * chip() + .29 * scallop);
      const edge = high - Math.min(.024, .007 + .09 * radius) * (.38 + .76 * snow + .26 * scallop);
      const col = start + 1 + rings * i, next = start + 1 + rings * ((i + 1) % count);
      indices.push(start, next, col);
      for (let k = 1; k < rings; k++) {
        indices.push(col + k - 1, next + k - 1, col + k, col + k, next + k - 1, next + k);
      }
      if (!far) {
        const r = 1 - 1.7 * lip;
        vertex(u * r, mix(top, high, .38), v * r, .02 * nx, 1, .02 * nz, 1, 1, r);
        vertex(u * (1 - lip), high, v * (1 - lip), .19 * nx, .98, .19 * nz, 1, .99, 1 - lip);
        vertex(u * (1 - lip * .31), mix(high, edge, .3), v * (1 - lip * .31),
          .56 * nx, .82, .56 * nz, .97, .92, 1 - lip * .31);
        vertex(u, edge, v, .94 * nx, .34, .94 * nz, .91, .68, 1);
        // Wave-cut ice under the wind-packed lip. Vary the indentation
        // along each face so the cut is broken even on a long straight edge.
        const cutback = Math.max(.004, lip * (.33 + .3 * scallop));
        const waist = 1 - cutback;
        const foot = waist + lip * (.13 - .36 * scallop);
        vertex(u * waist, edge - .013, v * waist, nx, -.14, nz, .86, .11, waist);
        vertex(u * foot, mix(edge, top - depth, .38), v * foot, nx, .1 - .33 * scallop, nz, .51, 0, foot);
        vertex(a * .95, top - depth, b * .95, nx, -.34, nz, 0, 0, .95);
      } else {
        vertex(u, high, v, 0, 1, 0, 1, 1, 1);
        vertex(u, edge, v, nx, .16, nz, .78, .25, 1);
      }
      vertex(a * .89, top - depth - .023, b * .89, nx, -.56, nz, 0, 0, .89);
    }
    for (let i = 1; i + 1 < count; i++) indices.push(start + rings, start + rings * (i + 1), start + rings * (i + 2));
    plates++;
  }

  function pack(p: Polygon, level: number) {
    if (!p.length) return;
    const size = area(p), [x, z] = centre(p);
    if (size < .013 || z < 1 || Math.abs(x) > .97 * z + 1.4) return;
    const target = (.09 + 1.51 * rng() ** 2) * (1 + .033 * z * z);
    if (level && size > target) {
      const xs = p.map(a => a[0]), zs = p.map(a => a[1]);
      const wide = Math.max(...xs) - Math.min(...xs) > Math.max(...zs) - Math.min(...zs);
      const angle = (wide ? 0 : Math.PI * .5) + (rng() - .5) * 1.49;
      const halves = fracture(p, angle, (rng() - .5) * .54 * Math.sqrt(size));
      for (const q of halves) pack(q, level - 1);
      return;
    }
    const right = smoothstep(.32, .7, x / z);
    if (rng() < .13 + .28 * right + .19 * smoothstep(7, 18, z)) return;
    const jostle = rng() ** 5;
    plate(p, .91 - .31 * rng() ** 3 - .09 * right + .13 * jostle, .46 + .54 * rng(),
      .052 * jostle, .043 + .14 * jostle);
  }
  function shard(x: number, z: number, radius: number, ratio: number, snow: number, lift: number, slope: number) {
    const count = 4 + Math.floor(4 * rng()), spin = rng() * Math.PI;
    const c = Math.cos(spin), s = Math.sin(spin);
    const p: Polygon = [];
    for (let i = 0; i < count; i++) {
      const a = (i + rng() * .49) * Math.PI * 2 / count;
      const u = Math.cos(a) * radius, v = Math.sin(a) * radius * ratio;
      p.push([x + u * c - v * s, z + u * s + v * c]);
    }
    plate(p, 1, snow, lift, slope);
  }
  // A lead opens along the pressure front. Large plates on the camera
  // side rode up against one another before breaking into small fragments.
  pack([[-.19, 4.99], [2.81, 4.66], [6, 5.67], [7, 6.8], [1.17, 6.25]], 8);
  pack([[.1, 5.68], [1.29, 6.78], [7, 7.38], [17, 19], [3, 20], [-1.87, 11]], 13);
  pack([[3.1, 20], [17, 19], [29, 34], [11, 33]], 8);
  plate([[-.04, 4.07], [.15, 3.77], [.37, 3.69], [.52, 3.78], [.69, 3.72], [1.11, 3.53],
    [1.36, 4.31], [.86, 4.76], [.27, 4.69]], 1, 1, .041, .061);
  plate([[1.37, 4.14], [1.64, 3.66], [2.22, 3.51], [2.64, 3.92], [2.47, 4.71],
    [1.92, 4.77]], .98, .84, .026, .046);
  plate([[.07, 2.49], [.31, 2.39], [1.16, 2.47], [.98, 3.13], [.58, 3.37], [.13, 3.08]],
    .96, .9, .012, .04);
  plate([[1.04, 3.29], [1.24, 2.69], [1.68, 2.76], [2.39, 3.02], [2.28, 3.25], [1.51, 3.63]], .88, .69, .019, .049);
  plate([[.16, 3.21], [.31, 3.14], [.83, 3.38], [.39, 3.72]], .99, .86, .089, .34);
  plate([[1.13, 3.52], [1.46, 3.44], [1.75, 3.73], [1.54, 4.02]], .93, .64, .091, .29);
  // Thin, wet plates have sheared off the left edge of the intact sheet.
  plate([[-2.08, 2.08], [-1.66, 2.31], [-1.39, 3.09], [-1.65, 3.27], [-2.21, 3.18]], .96, .14, .026, .028);
  plate([[-1.31, 2.55], [-1.07, 2.49], [-.72, 3.36], [-.93, 3.23], [-1.32, 3.08]], .92, .23, .014, .062);
  plate([[-.43, 2.39], [-.26, 2.1], [.07, 2.56], [-.09, 3.07], [-.34, 2.96]], 1, .19, .033, .057);
  plate([[-1.11, 4.44], [-.51, 4.67], [-.55, 5.21], [-1.19, 5.33]], .91, .71, .018, .08);
  plate([[-1.57, 3.29], [-1.19, 3.32], [-1.39, 3.64]], .92, .42, .025, .136);
  plate([[-.92, 4.01], [-.69, 3.83], [-.53, 4.12], [-.69, 4.31]], .92, .88, .026, .115);
  plate([[.36, 5.25], [.82, 4.79], [1.22, 5.13], [.77, 5.39]], .95, .8, .073, .175);
  plate([[2.81, 5.62], [3.46, 5.08], [3.79, 5.47], [3.48, 5.83]], .88, .61, .037, .062);
  // Chips thrown back over the clear sheet, with denser rubble at its edge.
  for (let i = 0; i < 18; i++) {
    const z = 2.25 + rng() * 9;
    const x = .33 - .22 * z + (rng() - .5) * 1.03;
    const r = .078 + rng() * .36;
    shard(x, z, r, .27 + .56 * rng(), rng(), .017 + .064 * rng(), .37);
    for (let k = 0; k < 11; k++) {
      const a = rng() * Math.PI * 2, t = r * (.86 + .56 * rng());
      shard(x + t * Math.cos(a), z + .62 * t * Math.sin(a), .013 + .087 * rng() ** 3,
        .33 + .62 * rng(), .52 + .48 * rng(), .022 + .036 * rng(), .82);
    }
  }
  // Scattered, detached islands. Decay faster on the windward side.
  for (let i = 0; i < 1950; i++) {
    const z = 10 + 480 * rng() ** 2;
    const x = z * (rng() * 1.78 - .89);
    const shore = .21 + .012 * Math.min(z - 10, 23);
    const belt = Math.exp(-((x / z - shore) ** 2) * 17);
    if (rng() > (.037 + .44 * belt) * (z > 100 ? .26 : 1)) continue;
    const radius = (.055 + .84 * rng() ** 3) * Math.min(5, z / 14);
    shard(x, z, radius, .28 + .68 * rng(), .49 + .51 * rng(), 0, .09);
  }
  // A thin ridge of brash along the distal break and small pressure
  // hummocks where neighbouring pieces have ground against the main slab.
  for (let i = 0; i < 84; i++) {
    const x = -8.6 + rng() * 7.1;
    shard(x, 11.9 + .37 * x + .44 * (rng() - .5), .024 + .17 * rng() ** 3,
      .32 + .54 * rng(), .27 + .69 * rng(), 0, .19);
  }
  for (const [x, z] of [[.05, 3.48], [.85, 3.27], [1.39, 4.18], [.1, 2.86], [1.51, 3.4],
    [1.13, 4.91], [-.68, 4.51], [1.42, 2.77]] as const) {
    for (let i = 0; i < 12; i++) {
      const r = .018 + .134 * rng() ** 2;
      shard(x + .46 * (rng() - .5), z + .31 * (rng() - .5), r,
        .36 + .57 * rng(), .38 + .62 * rng(), .032 + .048 * rng(), .55);
    }
  }
  plate([[.08, 4.55], [.27, 4.36], [.59, 4.73], [.1, 4.91]], .94, .82, .089, .16);
  plate([[-.72, 4.37], [-.35, 4.55], [-.42, 4.88], [-.82, 4.75]], .92, .93, .043, .07);
  plate([[1.32, 4.84], [1.66, 4.67], [2.18, 4.96], [1.38, 5.01]], .93, .67, .053, .095);
  for (let i = 0; i < 68; i++) {
    const z = 3.2 + 4.3 * rng();
    const x = .07 + 1.7 * (rng() - .48);
    const r = .014 + .084 * rng() ** 3;
    shard(x, z, r, .37 + .53 * rng(), .41 + .55 * rng(), .012 + .025 * rng(), .23);
  }
  return { vertices: new Float32Array(vertices), indices: new Uint32Array(indices), plates };
}

function mix(x: number, y: number, t: number) { return x + (y - x) * t; }
