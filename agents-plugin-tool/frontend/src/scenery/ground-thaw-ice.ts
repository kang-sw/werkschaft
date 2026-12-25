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

function fracture(p: Polygon, a: number, b: number, offset: number) {
  const distance = ([u, v]: Point) => u * a + v * b - offset;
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

type Rim = {
  a: number; b: number; nx: number; nz: number; u: number; v: number;
  // Horizontal position after shear, and on a fully rounded autumn rim.
  x: number; roundX: number; roundZ: number;
  high: number; edge: number; lip: number; scallop: number;
};

// Closed Douglas-Peucker walk. Measure both the cut in plan and the
// undulation in the snow lip, including the rounded freeze-up shape.
// Retain tiny splinters if the whole outline fits under the tolerance.
function simplify(rim: Rim[], tolerance: number) {
  const kept: Rim[] = [];
  function span(first: number, end: number) {
    const l = rim[first]!, r = rim[end % rim.length]!;
    const dx = r.x - l.x, dz = r.v - l.v;
    const len = Math.max(1e-12, dx * dx + dz * dz);
    let best = tolerance * tolerance, split = 0;
    for (let i = first + 1; i < end; i++) {
      const p = rim[i]!;
      const x = p.x - l.x, z = p.v - l.v;
      const t = Math.max(0, Math.min(1, (x * dx + z * dz) / len));
      const cut = (x - t * dx) ** 2 + (z - t * dz) ** 2;
      const round = (p.roundX - mix(l.roundX, r.roundX, t)) ** 2 + (p.roundZ - mix(l.roundZ, r.roundZ, t)) ** 2;
      const err = Math.max(cut, round) + (p.high - mix(l.high, r.high, t)) ** 2;
      if (err > best) { split = i; best = err; }
    }
    if (split) {
      span(first, split);
      span(split, end);
    } else kept.push(l);
  }
  span(0, rim.length);
  return kept.length < 3 ? rim : kept;
}

// World metres. Each ring walks a chipped perimeter. The top two rings
// represent a film of snow, with a short, freshly cut lip over the glass.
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
    // As the pack loosens offshore, pieces can turn independently.
    const turn = smoothstep(4.8, 10, z) * .86 + smoothstep(.3, .68, x / z) * .37;
    const seed = chip(), angle = (chip() - .5) * ((1 - scale) * 1.04 + turn);
    const c = scale * Math.cos(angle), s = scale * Math.sin(angle);
    const top = Math.min(.052, .009 + radius * .088) * (.64 + .61 * chip() + .16 * snow)
      + lift * smoothstep(.0, .14, radius);
    const depth = Math.max(top + .022, Math.min(.24, radius * .63 + .026));
    const gradient = Math.min(slope, (top + .009) / radius);
    const dx = (chip() * 2 - 1) * gradient, dz = (chip() * 2 - 1) * gradient;
    const rough = Math.min(.017, radius * .055) * (.42 + .94 * chip()) * (.37 + .64 * snow);
    const bevel = Math.min(.18, (.004 + snow * (.005 + .012 * seed)) / radius);
    // Offshore fractures follow the long axis of the right-hand inlet.
    // Shear the outline and apply the inverse transpose to its normals.
    const shear = smoothstep(5.8, 11, z) * smoothstep(0, .28, x / z) * (.32 + .61 * seed);
    const far = z > 28;
    // Small chips thrown onto the raft shed their sharpest corners
    // on impact. Tighten their footprint without moving the contact.
    const crush = 1 - .1 * smoothstep(.04, .09, lift) * (1 - smoothstep(.045, .12, radius));
    function vertex(u: number, y: number, v: number, nx: number, ny: number, nz: number,
      layer: number, cap: number, radial: number) {
      const normalX = nx - ny * dx;
      vertices.push(x + (u + shear * v) * crush, y + (u * dx + v * dz) * crush, z + v * crush, normalX, ny, nz - ny * dz - shear * normalX,
        x, z, radius, seed, snow, layer, cap, radial);
    }
    const start = vertices.length / 14;
    vertex(0, top + rough * .17, 0, 0, 1, 0, 1, 1, 0);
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
    const rim: Rim[] = [];
    let reach = 0;
    for (let i = 0; i < count; i++) {
      const [a, b] = walk[i]!, [l, m] = walk[(i + count - 1) % count]!, [e, f] = walk[(i + 1) % count]!;
      const inv = 1 / Math.max(.00001, Math.hypot(f - m, e - l));
      const nx = (f - m) * inv, nz = (l - e) * inv;
      const scallop = Math.sin(7 * a + 14 * b + seed * 39) + .46 * Math.cos(26 * a - 18 * b);
      const cut = (chip() * .69 - .51 + .51 * scallop + .26 * Math.cos(56 * b - 44 * a)) * rough;
      const u = a + cut * nx, v = b + cut * nz;
      const high = top + (chip() - .59 + .45 * Math.sin(23 * a - 17 * b)) * rough * .61;
      const lip = bevel * (.93 + .27 * chip() + .29 * scallop);
      const edge = high - Math.min(.011, .003 + .073 * radius) * (.5 + .68 * snow + .27 * scallop);
      // Draw every random sample before reduction. The same fracture
      // seeds then feed later plates regardless of the retained detail.
      const sx = u + shear * v;
      const radial = radius / Math.max(.00001, Math.hypot(sx, v));
      rim.push({ a, b, nx, nz, u, v, high, edge, lip, scallop,
        x: sx, roundX: sx * radial, roundZ: v * radial });
      reach = Math.max(reach, Math.abs(v));
    }
    // Use the nearest rim across melt and refreeze. Pan shifts the eye
    // in XY only. The wider 480px view has the larger focal scale (576
    // vs 337px), so one mesh works for both poses and both views.
    const nearest = Math.max(1, z - Math.max(reach, radius * 1.3));
    const pixel = nearest / 576;
    const pixels = radius / pixel;
    const rings = far ? 3 : pixels > 28 ? 7 : pixels > 16 ? 6 : pixels > 7 ? 5 : pixels > 3.5 ? 4 : 3;
    const outline = far ? rim : simplify(rim, pixel * .65);
    const n = outline.length;
    for (let i = 0; i < n; i++) {
      const { a, b, nx, nz, u, v, high, edge, lip, scallop } = outline[i]!;
      const col = start + 1 + rings * i, next = start + 1 + rings * ((i + 1) % n);
      indices.push(start, next, col);
      for (let k = 1; k < rings; k++) {
        indices.push(col + k - 1, next + k - 1, col + k, col + k, next + k - 1, next + k);
      }
      if (rings > 3) {
        if (rings === 7) {
          const r = 1 - 1.7 * lip;
          vertex(u * r, mix(top, high, .38), v * r, .02 * nx, 1, .02 * nz, 1, 1, r);
        }
        if (rings >= 5) vertex(u * (1 - lip), high, v * (1 - lip), .08 * nx, .998, .08 * nz, 1, .99, 1 - lip);
        vertex(u * (1 - lip * .31), mix(high, edge, .3), v * (1 - lip * .31),
          .34 * nx, .94, .34 * nz, .97, .94, 1 - lip * .31);
        vertex(u, edge, v, .998 * nx, .08, .998 * nz, .91, .29, 1);
        // Wave-cut ice under the wind-packed lip. Vary the indentation
        // along each face so the cut is broken even on a long straight edge.
        const cutback = Math.max(.004, lip * (.48 + .47 * scallop));
        const waist = 1 - cutback;
        const foot = waist + lip * (.13 - .36 * scallop);
        if (rings >= 6) vertex(u * waist, edge - .013, v * waist, nx, -.14, nz, .86, .11, waist);
        vertex(u * foot, mix(edge, top - depth, .38), v * foot, nx, .1 - .33 * scallop, nz, .51, 0, foot);
      } else {
        vertex(u, high, v, 0, 1, 0, 1, 1, 1);
        vertex(u, edge, v, nx, .16, nz, .78, .25, 1);
      }
      vertex(a * .89, top - depth - .023, b * .89, nx, -.56, nz, 0, 0, .89);
    }
    for (let i = 1; i + 1 < n; i++) indices.push(start + rings, start + rings * (i + 1), start + rings * (i + 2));
    plates++;
  }

  // Clipping against the perpendicular bisectors of scattered fracture
  // centres keeps adjacent edges complementary without a common cut axis.
  // Allow longer runs down the lake, broken again where the ice has buckled.
  function pack() {
    const split = mulberry32(8051), brash = mulberry32(341);
    const sites: Point[] = [];
    for (let i = 0; i < 129; i++) {
      const z = 4.6 * Math.pow(7.25, split());
      const x = -.99 + .29 * Math.max(z - 10, 0) + split() * (.7 * z + .92);
      sites.push([x, z]);
    }
    for (const site of sites) {
      const [x, z] = site;
      let cell: Polygon = [[-1.56, 4.94], [3.98, 4.5], [30, 33], [6.7, 33], [-1.56, 11.7]];
      for (const other of sites) {
        if (other === site || cell.length === 0) continue;
        const [u, v] = other;
        const a = u - x, b = (v - z) * .53;
        cell = fracture(cell, a, b, .5 * ((x + u) * a + (z + v) * b))[0];
      }
      if (!cell.length) continue;
      const [cx, cz] = centre(cell);
      const far = smoothstep(9, 27, cz);
      if (cx > .94 * cz || split() < .014 + far * .7) continue;
      const size = area(cell);
      let pieces = [cell];
      if (size > .38 && split() < .36) {
        const angle = split() * Math.PI;
        const a = Math.cos(angle), b = Math.sin(angle);
        pieces = fracture(cell, a, b, a * cx + b * cz + (split() - .5) * .36 * Math.sqrt(size));
      }
      for (const p of pieces) {
        if (area(p) < .006) continue;
        const tilt = split() ** 5;
        const shear = Math.abs(cz + .43 * cx - 6.96 - .39 * Math.sin(cx * 2.1));
        const lead = .046 + .236 * (1 - smoothstep(.03, .63, shear))
          + split() ** 5 * (.17 + far * .28);
        // Keep the left-hand lead open where the two sheets are separating.
        const closing = smoothstep(-.94, -.21, cx + Math.max(0, cz - 6) * .35);
        plate(p, (.97 + .105 * tilt - lead - .124 * far) * (.18 + .82 * closing), .52 + .48 * split(),
          tilt * .075, .055 + .19 * tilt);
        if (cz > 11 || brash() > .52) continue;
        const i = Math.floor(p.length * brash());
        const [ax, az] = p[i]!, [bx, bz] = p[(i + 1) % p.length]!;
        const count = Math.ceil(11 * brash() * Math.hypot(bx - ax, bz - az));
        for (let j = 0; j < count; j++) {
          const t = brash();
          shard(mix(ax, bx, t) + .09 * (brash() - .5), mix(az, bz, t) + .09 * (brash() - .5),
            .019 + .077 * brash() ** 2, .33 + .53 * brash(), .42 + .54 * brash(), .043 + .075 * brash(), .38);
        }
      }
    }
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
  pack();
  plate([[-.04, 4.07], [.15, 3.77], [.37, 3.69], [.52, 3.78], [.69, 3.72], [1.11, 3.53],
    [1.36, 4.31], [.86, 4.76], [.27, 4.69]], .989, .88, .059, .053);
  plate([[1.37, 4.14], [1.64, 3.66], [2.22, 3.51], [2.64, 3.92], [2.47, 4.71],
    [1.92, 4.77]], .984, .76, .029, .047);
  plate([[.11, 2.49], [.31, 2.39], [1.22, 2.51], [.84, 3.04], [.79, 3.16], [.52, 3.22], [.28, 3.09], [.12, 3.11]],
    .978, .7, .011, .036);
  plate([[1.11, 3.27], [1.24, 2.76], [1.47, 2.81], [1.68, 2.77], [2.22, 2.94], [2.19, 3.2], [1.68, 3.51], [1.43, 3.48]], .935, .7, .019, .048);
  plate([[.06, 3.28], [.23, 3.09], [.46, 3.2], [.51, 3.36], [.39, 3.5], [.11, 3.51]], .97, .82, .063, .147);
  plate([[1.11, 3.55], [1.38, 3.35], [1.68, 3.73], [1.54, 3.94]], .94, .68, .051, .145);
  // Thin, wet plates have sheared off the left edge of the intact sheet.
  plate([[-2.08, 2.08], [-1.66, 2.31], [-1.39, 3.09], [-1.65, 3.27], [-2.21, 3.18]], .96, .14, .026, .028);
  plate([[-1.31, 2.55], [-1.07, 2.49], [-.85, 3.23], [-.94, 3.24], [-1.32, 3.08]], .92, .23, .014, .062);
  plate([[-.43, 2.39], [-.26, 2.1], [.07, 2.56], [-.09, 3.07], [-.34, 2.96]], 1, .19, .033, .057);
  plate([[-1.11, 4.44], [-.51, 4.67], [-.55, 5.21], [-1.19, 5.33]], .84, .78, .03, .108);
  plate([[-.92, 4.01], [-.69, 3.83], [-.53, 4.12], [-.69, 4.31]], .92, .88, .026, .115);
  plate([[.36, 5.25], [.82, 4.79], [1.22, 5.13], [.77, 5.39]], .95, .8, .073, .175);
  plate([[2.81, 5.62], [3.46, 5.08], [3.79, 5.47], [3.48, 5.83]], .88, .61, .037, .062);
  plate([[-.26, 3.56], [.06, 3.19], [.44, 3.62], [.23, 3.94], [-.18, 3.98]], .837, .63, .013, .065);
  plate([[-.57, 4.49], [-.23, 3.92], [.05, 4.24], [.22, 4.73], [-.04, 4.91]], .715, .66, .011, .071);
  plate([[.58, 3.26], [.8, 3.09], [1.09, 3.22], [.98, 3.42], [.68, 3.62]], .79, .49, .008, .093);
  // Chips thrown back over the clear sheet, with denser rubble at its edge.
  for (let i = 0; i < 18; i++) {
    const z = 2.25 + rng() * 9;
    const x = .33 - .22 * z + (rng() - .5) * .9;
    const r = .068 + rng() * .306;
    shard(x, z, r, .27 + .56 * rng(), rng(), .012 + .053 * rng(), .153);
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
    [1.13, 4.91], [-.68, 4.51], [1.42, 2.77], [.96, 3.46], [-.25, 3.18], [.09, 4.02], [1.39, 4.55], [1.99, 3.53]] as const) {
    for (let i = 0; i < 24; i++) {
      const r = .014 + .089 * rng() ** 2;
      shard(x + .46 * (rng() - .5), z + .31 * (rng() - .5), r,
        .36 + .57 * rng(), .38 + .62 * rng(), .049 + .085 * rng(), .53);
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
  // Compressed brash against the near edges of the two largest floes.
  for (const [x, z] of [[.09, 3.54], [.94, 3.37], [1.25, 3.19], [1.67, 3.67], [2.11, 3.56],
    [-.51, 3.96], [-.11, 3.02], [1.13, 2.76], [1.42, 4.27]] as const) {
    for (let i = 0; i < 11; i++) {
      const r = .022 + .111 * rng() ** 2;
      shard(x + .36 * (rng() - .5), z + .27 * (rng() - .5), r, .42 + .42 * rng(),
        .3 + .67 * rng(), .062 + .075 * rng(), .44);
    }
  }
  plate([[2.25, 3.32], [2.64, 3.04], [2.71, 3.66], [2.46, 3.53]], .84, .32, .014, .15);
  return { vertices: new Float32Array(vertices), indices: new Uint32Array(indices), plates };
}

function mix(x: number, y: number, t: number) { return x + (y - x) * t; }
